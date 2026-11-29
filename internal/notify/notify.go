// Package notify는 텔레그램 잔액 알림을 보낸다(PRD 6.10절).
//
// 토큰은 요청 주소에 들어가므로 net/http가 돌려준 오류 값은 문자열로 만들지 않는다.
// 오류는 error_kind 같은 고정된 종류 값으로만 다룬다. 토큰, 채팅 ID, 응답 본문,
// 보낸 글은 로그와 notify_log에 남기지 않는다(PRD 6.2.9절).
package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"watchdog-wallet/internal/corerpc"
	"watchdog-wallet/internal/secret"
	"watchdog-wallet/internal/store"
)

// 시도 하나의 시간 제한, 시계 주기, 정해진 시각 뒤에 보내도 되는 기간, 응답 본문 상한.
const (
	attemptTimeout = 10 * time.Second
	tickInterval   = 20 * time.Second
	slotWindow     = 10 * time.Minute
	maxBody        = 1 << 20
	maxAttempts    = 3
	maxWait        = 10 * time.Minute // 이보다 오래 기다려야 하면 기다리지 않고 회차를 끝낸다
	retryAfterCap  = time.Hour        // retry_after 값을 시간으로 바꿀 때 넘침을 막는 상한
	tokenAAD       = "telegram_token"
)

// kind, result, error_kind 값이다(PRD 4.2절).
const (
	KindScheduled = "scheduled"
	KindTest      = "test"

	ResultSent      = "sent"
	ResultFailed    = "failed"
	ResultCancelled = "cancelled"

	ErrNetwork  = "network"
	ErrTimeout  = "timeout"
	ErrHTTP     = "http"
	ErrAPI      = "api"
	ErrResponse = "response"
)

// ErrCannotSend는 저장한 토큰이나 채팅 ID가 없어 시험 보내기를 시작하지 못했다는 뜻이다.
var ErrCannotSend = errors.New("알림을 보낼 수 없다")

// ErrClosing은 프로세스가 끝나는 중이라 시험 보내기를 받지 않는다는 뜻이다.
var ErrClosing = errors.New("알림이 멈추는 중이다")

// Options는 Notifier를 만드는 값이다.
type Options struct {
	DB          *sql.DB
	Box         *secret.Box
	APIBase     string          // config.TelegramAPIBase
	RetryDelays []time.Duration // config.NotifyRetryDelays
	Logger      *slog.Logger
	Now         func() time.Time // 시험용. 없으면 time.Now
	HTTPClient  *http.Client     // 시험용. 없으면 newClient()
}

// Notifier는 정해진 시각 시계와 시험 보내기를 맡는다.
type Notifier struct {
	db      *sql.DB
	box     *secret.Box
	base    string
	delays  []time.Duration
	log     *slog.Logger
	now     func() time.Time
	client  *http.Client
	timeout time.Duration
	maxWait time.Duration

	mu      sync.Mutex
	started bool
	closing bool
	ctx     context.Context
	wg      sync.WaitGroup
}

// New는 Notifier를 만든다. Start를 부르기 전에는 아무것도 하지 않는다.
func New(o Options) *Notifier {
	n := &Notifier{db: o.DB, box: o.Box, base: strings.TrimRight(o.APIBase, "/"), delays: o.RetryDelays,
		log: o.Logger, now: o.Now, client: o.HTTPClient, timeout: attemptTimeout, maxWait: maxWait}
	if n.log == nil {
		n.log = slog.Default()
	}
	if n.now == nil {
		n.now = time.Now
	}
	if n.client == nil {
		n.client = newClient()
	}
	return n
}

// newClient는 환경 변수 프록시와 리디렉션을 따르지 않는 전용 클라이언트를 만든다.
func newClient() *http.Client {
	return &http.Client{
		Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Start는 시계 고루틴을 띄운다. ctx가 끝나면 시계는 멈추고 기다리던 회차는 cancelled로 끝난다.
// 두 번째 부름은 아무것도 하지 않는다.
func (n *Notifier) Start(ctx context.Context) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.started || n.closing {
		return
	}
	n.started = true
	n.ctx = ctx
	n.wg.Add(1)
	go n.clock(ctx)
}

// Wait는 시계와 돌던 회차가 모두 끝날 때까지 기다린다. main은 DB를 닫기 전에 부른다.
// 부른 뒤에는 새 회차(시험 보내기)를 받지 않는다.
func (n *Notifier) Wait() {
	n.mu.Lock()
	n.closing = true
	n.mu.Unlock()
	n.wg.Wait()
}

func (n *Notifier) clock(ctx context.Context) {
	defer n.wg.Done()
	n.Tick(ctx, n.now())
	t := time.NewTicker(tickInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n.Tick(ctx, n.now())
		}
	}
}

// Tick은 시계를 한 번 본다. 지금이 어느 회차의 시각 이상이고 10분 안이며 last_slot이 그 회차보다 앞이면
// 그 회차를 동기로 보내고 last_slot을 적는다. 오늘(time.Local) 날짜만 본다.
func (n *Notifier) Tick(ctx context.Context, now time.Time) {
	s, err := store.GetNotifySettings(context.Background(), n.db)
	if err != nil {
		n.log.Error("알림 설정을 읽지 못했다")
		return
	}
	if !s.Enabled || s.BotTokenEnc == "" || s.ChatID == "" {
		return
	}
	now = now.In(time.Local)
	slots := dueSlots(s.Times, now)
	last := s.LastSlot
	for _, sl := range slots {
		if ctx.Err() != nil {
			return
		}
		if last != "" && last >= sl.label {
			continue
		}
		n.round(ctx, KindScheduled, sl.label)
		if err := store.SetNotifyLastSlot(context.Background(), n.db, sl.label); err != nil {
			n.log.Error("알림 회차를 적지 못했다")
		}
		last = sl.label
	}
}

type slot struct {
	label string
}

// dueSlots는 now가 시각 이상 10분 미만인 오늘의 회차를 이른 순서로 돌려준다.
func dueSlots(times string, now time.Time) []slot {
	var out []slot
	for _, hm := range strings.Split(times, ",") {
		t, err := time.ParseInLocation("15:04", strings.TrimSpace(hm), time.Local)
		if err != nil {
			continue
		}
		at := time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, time.Local)
		if now.Before(at) || !now.Before(at.Add(slotWindow)) {
			continue
		}
		out = append(out, slot{label: at.Format("2006-01-02 15:04")})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].label < out[j].label })
	return out
}

// SendTest는 저장한 토큰과 채팅 ID로 시험 회차 하나를 백그라운드에서 시작하고 바로 돌아온다.
// 알림이 꺼져 있어도 보낸다. 토큰이나 채팅 ID가 없거나 시작 전이면 ErrCannotSend, 종료 중이면 ErrClosing이다.
func (n *Notifier) SendTest() error {
	s, err := store.GetNotifySettings(context.Background(), n.db)
	if err != nil {
		return err
	}
	if s.BotTokenEnc == "" || s.ChatID == "" {
		return ErrCannotSend
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closing || (n.started && n.ctx.Err() != nil) {
		return ErrClosing
	}
	if !n.started {
		return ErrCannotSend
	}
	n.wg.Add(1)
	ctx := n.ctx
	go func() {
		defer n.wg.Done()
		n.round(ctx, KindTest, "")
	}()
	return nil
}

// Message는 보내는 글 네 줄을 만든다(PRD 6.10.2절).
func Message(sats int64, accounts int, at time.Time) string {
	return strings.Join([]string{
		"와치독 월렛 잔액 요약",
		"잔액 합계: " + corerpc.FormatBTC(sats) + " BTC (" + commas(sats) + " sats)",
		"계정 수: " + strconv.Itoa(accounts),
		"기준 시각: " + at.In(time.Local).Format("2006-01-02 15:04 MST"),
	}, "\n")
}

func commas(sats int64) string {
	u := uint64(sats)
	neg := sats < 0
	if neg {
		u = -u
	}
	d := strconv.FormatUint(u, 10)
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	for i := 0; i < len(d); i++ {
		if i > 0 && (len(d)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(d[i])
	}
	return b.String()
}

// outcome은 시도 하나의 결과다.
type outcome struct {
	ok         bool
	errKind    string
	status     int
	retry      bool
	retryAfter time.Duration
}

// attempt는 보내기를 한 번 시도한다. 오류 값을 문자열로 만들지 않는다.
func (n *Notifier) attempt(token, chatID, text string) outcome {
	ctx, cancel := context.WithTimeout(context.Background(), n.timeout)
	defer cancel()
	// PRD 6.10.2절: 링크 미리보기는 link_preview_options로 끈다.
	form := url.Values{"chat_id": {chatID}, "text": {text}, "link_preview_options": {`{"is_disabled":true}`}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.base+"/bot"+token+"/sendMessage", strings.NewReader(form.Encode()))
	if err != nil {
		return outcome{errKind: ErrNetwork, retry: true}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := n.client.Do(req)
	if err != nil {
		return failure(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return failure(err)
	}
	st := resp.StatusCode
	if st != http.StatusOK {
		o := outcome{errKind: ErrHTTP, status: st, retry: st >= 500 || st == http.StatusTooManyRequests}
		if st == http.StatusTooManyRequests {
			var r struct {
				Parameters struct {
					RetryAfter *int64 `json:"retry_after"`
				} `json:"parameters"`
			}
			if json.Unmarshal(body, &r) == nil && r.Parameters.RetryAfter != nil && *r.Parameters.RetryAfter > 0 {
				d := retryAfterCap
				if *r.Parameters.RetryAfter < int64(retryAfterCap/time.Second) {
					d = time.Duration(*r.Parameters.RetryAfter) * time.Second
				}
				o.retryAfter = d
			}
		}
		return o
	}
	var r struct {
		OK any `json:"ok"`
	}
	if json.Unmarshal(body, &r) != nil {
		return outcome{errKind: ErrResponse, status: st}
	}
	if r.OK != true {
		return outcome{errKind: ErrAPI, status: st}
	}
	return outcome{ok: true, status: st}
}

func failure(err error) outcome {
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return outcome{errKind: ErrTimeout, retry: true}
	}
	return outcome{errKind: ErrNetwork, retry: true}
}

func (n *Notifier) delay(i int) time.Duration {
	if len(n.delays) == 0 {
		return 0
	}
	if i >= len(n.delays) {
		i = len(n.delays) - 1
	}
	return n.delays[i]
}

// round는 회차 하나를 끝까지 돌리고 notify_log에 한 행을 넣는다. 종료 ctx는 기다리는 동안에만 본다.
func (n *Notifier) round(ctx context.Context, kind, slotLabel string) {
	bg := context.Background()
	s, err := store.GetNotifySettings(bg, n.db)
	if err != nil || s.BotTokenEnc == "" || s.ChatID == "" {
		n.log.Error("알림 설정을 쓸 수 없다", "kind", kind)
		return
	}
	plain, err := n.box.Decrypt(tokenAAD, s.BotTokenEnc)
	if err != nil {
		n.log.Error("저장한 텔레그램 토큰을 풀지 못했다", "kind", kind)
		return
	}
	token := string(plain)

	// 잔액 합과 계정 수는 회차 시작 때 한 번만 구한다. 여기서 실패해도 아직 아무것도 보내지 않았다.
	sats, accounts, err := store.ConfirmedTotal(bg, n.db)
	if err != nil {
		n.log.Error("잔액 합을 계산하지 못했다", "kind", kind)
		return
	}

	var last outcome
	result, attempts := ResultFailed, 0
	var waited time.Duration // 이 회차에서 기다린 합
	for attempts < maxAttempts {
		last = n.attempt(token, s.ChatID, Message(sats, accounts, n.now()))
		attempts++
		if last.ok {
			result = ResultSent
			break
		}
		if !last.retry || attempts == maxAttempts {
			break
		}
		wait := n.delay(attempts - 1)
		if last.retryAfter > wait {
			wait = last.retryAfter
		}
		if waited+wait > n.maxWait {
			break // 한 회차의 기다림 합이 상한을 넘는다. 시계를 붙잡지 않고 실패로 끝낸다.
		}
		waited += wait
		if !sleep(ctx, wait) {
			result = ResultCancelled
			break
		}
		// 기다리는 동안 설정이 바뀌었을 수 있다. 다음 시도 직전에 다시 읽는다.
		cur, err := store.GetNotifySettings(bg, n.db)
		if err != nil || (kind == KindScheduled && !cur.Enabled) || cur.BotTokenEnc == "" || cur.ChatID == "" {
			result = ResultCancelled
			break
		}
		plain, err := n.box.Decrypt(tokenAAD, cur.BotTokenEnc)
		if err != nil {
			result = ResultCancelled
			break
		}
		token, s.ChatID = string(plain), cur.ChatID
	}

	row := store.NotifyLog{Kind: kind, Slot: slotLabel, Attempts: attempts, Result: result}
	if result == ResultSent {
		row.HTTPStatus = http.StatusOK
	} else {
		row.ErrorKind, row.HTTPStatus = last.errKind, last.status
	}
	if err := store.InsertNotifyLog(bg, n.db, row); err != nil {
		n.log.Error("알림 기록을 넣지 못했다", "kind", kind)
	}
	attrs := []any{"kind", kind, "slot", slotLabel, "attempts", attempts, "result", result,
		"error_kind", row.ErrorKind, "http_status", row.HTTPStatus}
	if result == ResultSent {
		n.log.Info("알림 회차", attrs...)
	} else {
		n.log.Warn("알림 회차", attrs...)
	}
}

// sleep은 d만큼 기다린다. ctx가 먼저 끝나면 false다.
func sleep(ctx context.Context, d time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
