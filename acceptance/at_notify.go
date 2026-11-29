package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 7.5절 NOTIFY 표: AT-NOTIFY-01~06. 텔레그램 잔액 알림.
//
// 가짜 텔레그램 서버(7.1.1절의 예외)는 127.0.0.1:<-telegram-port>에만 묶이고 테스트마다 띄워 테스트가 끝나면 닫는다.
// 진짜 api.telegram.org는 어디서도 부르지 않는다.
//
// 출력 규칙: 실패 문구에는 줄 번호, 칸 이름, 상태 코드, 종류 이름만 쓴다. 받은 text, 토큰, 경로, 응답 본문,
// 세션 토큰, RPC 비밀번호, 확장 개인 키를 찍지 않는다. 확장 개인 키는 A1의 tpub 버전 바이트를 바꿔 실행 중에 만든다.
//
// PRD가 정하지 않아 고른 것:
//   - 저장(POST /settings/notify)은 303만 판정하고 Location은 보지 않는다(6.10.1절에 적혀 있지 않다).
//     시험 보내기(POST /settings/notify/test)는 6.10.4절의 «303 /settings»대로 Location도 본다.
//     저장이나 시험 보내기 응답이 기대 상태가 아니면 그 자리에서 그 테스트를 FAIL로 끝낸다(404로 «받은 게 없다»가 PASS가 되지 않게).
//   - 알림 기록 객체의 필드는 5.5절에 따로 없어 4.2절 notify_log의 열 이름(id, created_at, kind, slot, attempts, result, error_kind, http_status)을 쓴다.
//     «새 기록»은 보내기 전 log[0]의 (id, created_at)와 다른 log[0]이 생긴 것으로 가린다.
//   - 가짜 서버의 응답 큐가 비면 200 {"ok":true}를 돌려준다.
//   - 12시간 뒤 시각은 time.Local의 지금 + 12시간을 HH:MM으로 쓴다.
//   - 받은 text는 줄바꿈(\n)으로 나눈다. 끝에 줄바꿈 하나가 붙어도 넷째 줄 뒤의 빈 줄은 줄로 세지 않는다.
//   - 기준 시각 줄은 «기준 시각: YYYY-MM-DD HH:MM <약칭>» 꼴이고, 그 시각이 time.Local로 시험 보내기 직전의 분 이상 받은 시각의 분 이하이며,
//     약칭이 그 시각의 time.Local Format("MST")와 같아야 한다.
//   - AT-NOTIFY-06의 다른 칸: chat_id 4242, times 12시간 뒤, bot_token은 빈 칸(기존 값 유지). enabled는 빼서 혹시 받아들여져도 정해진 알림이 나가지 않게 한다.

func init() {
	register(Test{"AT-NOTIFY-01", "NOTIFY", "토큰과 채팅 ID를 켬으로 저장하고 시험 보내기: 가짜 서버가 네 줄 요약을 한 번 받는다", atNotify01})
	register(Test{"AT-NOTIFY-02", "NOTIFY", "가짜 서버가 500 다음 200을 돌려주면 기록이 sent, 시도 2", atNotify02})
	register(Test{"AT-NOTIFY-03", "NOTIFY", "400, 200 ok:false를 돌려주면 기록이 failed, 시도 1이고 5초 뒤에도 한 번만 받는다", atNotify03})
	register(Test{"AT-NOTIFY-04", "NOTIFY", "시각을 1분 뒤로 저장하면 그 시각부터 90초 안에 정해진 알림이 간다", atNotify04})
	register(Test{"AT-NOTIFY-05", "NOTIFY", "알림을 끄고 시각을 1분 뒤로 저장하면 90초 동안 아무것도 받지 않는다", atNotify05})
	register(Test{"AT-NOTIFY-06", "NOTIFY", "알림 설정 칸에 확장 개인 키와 12낱말을 넣으면 400, 저장한 토큰은 어느 응답에도 없다", atNotify06})
}

const (
	atNotifyToken = "123456:TESTTOKENabcdef"
	atNotifyChat  = "4242"
)

// ---- 가짜 텔레그램 서버 ----

// tgReply는 가짜 서버가 돌려줄 응답 하나다.
type tgReply struct {
	Status int
	Body   string
}

var (
	tgOK       = tgReply{200, `{"ok":true}`}
	tgErr500   = tgReply{500, `{"ok":false,"error_code":500,"description":"Internal Server Error"}`}
	tgErr400   = tgReply{400, `{"ok":false,"error_code":400,"description":"Bad Request"}`}
	tgOKFalse  = tgReply{200, `{"ok":false}`}
	tgReplyDef = tgOK
)

// tgRecv는 가짜 서버가 받은 요청 하나다. Send는 POST /bot<토큰>/sendMessage였는지다.
type tgRecv struct {
	Send   bool
	Token  string
	ChatID string
	Text   string
	At     time.Time
}

var tgPathRe = regexp.MustCompile(`^/bot([^/]+)/sendMessage$`)

// FakeTelegram은 127.0.0.1에만 묶이는 가짜 텔레그램 서버다.
type FakeTelegram struct {
	ln  net.Listener
	srv *http.Server

	mu    sync.Mutex
	queue []tgReply
	recs  []tgRecv
}

// StartFakeTelegram은 127.0.0.1:<port>에 가짜 서버를 띄운다.
func StartFakeTelegram(port int) (*FakeTelegram, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return nil, fmt.Errorf("가짜 텔레그램 서버를 띄우지 못했다(포트 %d): %v", port, err)
	}
	f := &FakeTelegram{ln: ln}
	f.srv = &http.Server{Handler: f, ReadHeaderTimeout: 10 * time.Second}
	go f.srv.Serve(ln)
	return f, nil
}

// Addr는 실제로 묶인 주소다.
func (f *FakeTelegram) Addr() string { return f.ln.Addr().String() }

// Close는 리스너와 열려 있는 연결을 닫는다. 여러 번 불러도 된다.
func (f *FakeTelegram) Close() { f.srv.Close() }

// SetReplies는 앞으로 돌려줄 응답 순서를 정한다. 큐가 비면 tgReplyDef를 돌려준다.
func (f *FakeTelegram) SetReplies(r ...tgReply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queue = append([]tgReply(nil), r...)
}

// Count는 받은 요청의 수다(경로와 상관없이 모두).
func (f *FakeTelegram) Count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.recs)
}

// Recs는 받은 요청의 사본이다.
func (f *FakeTelegram) Recs() []tgRecv {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]tgRecv(nil), f.recs...)
}

func (f *FakeTelegram) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m := tgPathRe.FindStringSubmatch(r.URL.Path)
	if r.Method != http.MethodPost || m == nil {
		f.mu.Lock()
		f.recs = append(f.recs, tgRecv{At: time.Now()})
		f.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	_ = r.ParseForm()
	rec := tgRecv{Send: true, Token: m[1], ChatID: r.PostForm.Get("chat_id"), Text: r.PostForm.Get("text"), At: time.Now()}
	f.mu.Lock()
	f.recs = append(f.recs, rec)
	rep := tgReplyDef
	if len(f.queue) > 0 {
		rep = f.queue[0]
		f.queue = f.queue[1:]
	}
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(rep.Status)
	_, _ = w.Write([]byte(rep.Body))
}

// ---- 도우미 ----

// atNotifyStart는 가짜 서버를 띄운다. 실패하면 FAIL 결과를 돌려준다.
func atNotifyStart(e *Env, replies ...tgReply) (*FakeTelegram, *Result) {
	f, err := StartFakeTelegram(e.Cfg.TelegramPort)
	if err != nil {
		r := Fail("%v", err)
		return nil, &r
	}
	f.SetReplies(replies...)
	return f, nil
}

// atNotifyClock은 time.Local 기준 HH:MM이다.
func atNotifyClock(t time.Time) string { return t.In(time.Local).Format("15:04") }

// atNotifyTarget은 지금에서 1분 뒤(초가 50을 넘었으면 2분 뒤)의 분 시작(00초)을 돌려준다.
func atNotifyTarget(now time.Time) time.Time {
	n := now.In(time.Local)
	add := 1
	if n.Second() > 50 {
		add = 2
	}
	return time.Date(n.Year(), n.Month(), n.Day(), n.Hour(), n.Minute(), 0, 0, time.Local).Add(time.Duration(add) * time.Minute)
}

func atNotifyFloorMinute(t time.Time) time.Time {
	n := t.In(time.Local)
	return time.Date(n.Year(), n.Month(), n.Day(), n.Hour(), n.Minute(), 0, 0, time.Local)
}

// atNotifySettingsForm은 POST /settings/notify의 폼이다(6.10.1절).
func atNotifySettingsForm(enabled bool, token, chat, times string) url.Values {
	f := url.Values{"bot_token": {token}, "chat_id": {chat}, "times": {times}}
	if enabled {
		f.Set("enabled", "on")
	}
	return f
}

// atNotifySave는 알림 설정을 저장하고 303이 아니면 문구를 돌려준다(Location은 보지 않는다).
func atNotifySave(e *Env, form url.Values) string {
	r, err := atDraftPost(e, "/settings/notify", form)
	if err != nil {
		return "POST /settings/notify: " + describeNetErr(err)
	}
	if r.Status != 303 {
		return fmt.Sprintf("POST /settings/notify: 응답 상태 %d, 303을 기대함", r.Status)
	}
	return ""
}

// atNotifySendTest는 시험 보내기를 요청하고 303 /settings가 아니면 문구를 돌려준다.
func atNotifySendTest(e *Env) string {
	r, err := atDraftPost(e, "/settings/notify/test", url.Values{})
	if err != nil {
		return "POST /settings/notify/test: " + describeNetErr(err)
	}
	if r.Status != 303 {
		return fmt.Sprintf("POST /settings/notify/test: 응답 상태 %d, 303을 기대함", r.Status)
	}
	loc := r.Location()
	if loc != "/settings" && !strings.HasPrefix(loc, "/settings?") && !strings.HasPrefix(loc, "/settings#") {
		return "POST /settings/notify/test: Location이 /settings가 아니다"
	}
	return ""
}

// atNotifyLog는 /api/notify/log의 기록 하나다(4.2절 notify_log의 열 이름).
type atNotifyLog struct {
	ID        json.RawMessage `json:"id"`
	CreatedAt string          `json:"created_at"`
	Kind      *string         `json:"kind"`
	Attempts  *int            `json:"attempts"`
	Result    *string         `json:"result"`
}

func (l atNotifyLog) key() string { return string(l.ID) + "|" + l.CreatedAt }

// atNotifyReadLog는 /api/notify/log의 log를 읽는다.
func atNotifyReadLog(e *Env) ([]atNotifyLog, error) {
	var res struct {
		Log []atNotifyLog `json:"log"`
	}
	if err := e.HTTP.GetJSON("/api/notify/log", &res); err != nil {
		return nil, err
	}
	return res.Log, nil
}

// atNotifyBase는 보내기 전 log[0]의 키다(기록이 없으면 빈 문자열).
func atNotifyBase(e *Env) (string, error) {
	l, err := atNotifyReadLog(e)
	if err != nil {
		return "", err
	}
	if len(l) == 0 {
		return "", nil
	}
	return l[0].key(), nil
}

// atNotifyWaitNew는 d 안에 base와 다른 log[0]이 생기기를 기다린다. 없으면 nil.
// 읽기를 시작한 시각이 기한 이내일 때 읽은 값만 «찾음»으로 친다. 기한을 넘겨 시작한 읽기는 찾음이 아니다.
func atNotifyWaitNew(e *Env, base string, d time.Duration) (*atNotifyLog, error) {
	end := time.Now().Add(d)
	for {
		start := time.Now()
		l, err := atNotifyReadLog(e)
		if err != nil {
			return nil, err
		}
		if start.After(end) {
			return nil, nil
		}
		if len(l) > 0 && l[0].key() != base {
			return &l[0], nil
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// atNotifyWaitLog는 deadline까지 새 log[0](base와 다른 것)을 계속 읽어 기대 값(kind, result, attempts)에 이르기를 기다린다.
// 기대 값에 이르면 빈 문구를 돌려준다. 기한이 지나면 마지막에 본 값으로 만든 어긋남 문구를 돌려준다.
// 시도마다 기록을 고치는 구현도 PRD 안이라 처음 보인 값으로 바로 판정하지 않는다.
// 읽기를 시작한 시각이 기한 이내일 때 읽은 값만 PASS로 친다. 기한을 넘겨 시작한 읽기는 마지막 값을 알리는 데만 쓴다.
func atNotifyWaitLog(e *Env, base string, deadline time.Time, kind, result string, attempts int) (string, error) {
	last := "새 알림 기록이 나오지 않았다"
	for {
		start := time.Now()
		l, err := atNotifyReadLog(e)
		if err != nil {
			return "", err
		}
		inTime := !start.After(deadline)
		if len(l) > 0 && l[0].key() != base {
			m := atNotifyJudgeLog(&l[0], kind, result, attempts)
			if m == "" && inTime {
				return "", nil
			}
			if m != "" {
				last = m
			} else {
				last = "기대한 값에 이르렀으나 기한을 넘겼다"
			}
		}
		if !inTime {
			return last, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// atNotifyJudgeLog는 기록의 kind, result, attempts를 견준다. attempts가 음수면 보지 않는다.
func atNotifyJudgeLog(l *atNotifyLog, kind, result string, attempts int) string {
	if l.Kind == nil || l.Result == nil || l.Attempts == nil {
		return "알림 기록에 kind, result, attempts 가운데 없는 필드가 있다"
	}
	var bad []string
	if *l.Kind != kind {
		bad = append(bad, fmt.Sprintf("kind %q, %q를 기대함", *l.Kind, kind))
	}
	if *l.Result != result {
		bad = append(bad, fmt.Sprintf("result %q, %q를 기대함", *l.Result, result))
	}
	if attempts >= 0 && *l.Attempts != attempts {
		bad = append(bad, fmt.Sprintf("attempts %d, %d를 기대함", *l.Attempts, attempts))
	}
	return strings.Join(bad, ", ")
}

// atNotifyAccounts는 /api/accounts에서 계정 ID와 확정 잔액 합을 읽는다.
func atNotifyAccounts(e *Env) (ids []int64, sum int64, xpubs []string, err error) {
	var res struct {
		Accounts []struct {
			ID      int64  `json:"id"`
			Xpub    string `json:"xpub"`
			Balance struct {
				Confirmed int64 `json:"confirmed_sats"`
			} `json:"balance"`
		} `json:"accounts"`
	}
	if err = e.HTTP.GetJSON("/api/accounts", &res); err != nil {
		return
	}
	for _, a := range res.Accounts {
		ids = append(ids, a.ID)
		sum += a.Balance.Confirmed
		xpubs = append(xpubs, a.Xpub)
	}
	return
}

func atNotifyFmtBTC(sats int64) string {
	return fmt.Sprintf("%d.%08d", sats/100_000_000, sats%100_000_000)
}

func atNotifyCommas(n int64) string {
	s := strconv.FormatInt(n, 10)
	var out []byte
	for i := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, s[i])
	}
	return string(out)
}

var atNotifyTimeLineRe = regexp.MustCompile(`^기준 시각: (\d{4}-\d{2}-\d{2} \d{2}:\d{2}) (\S+)$`)

// atNotifyJudgeText는 6.10.2절의 네 줄을 견주고 어긋남을 줄 번호로 돌려준다(text는 찍지 않는다).
// 기준 시각은 [lo, hi](분 단위) 안에 들어야 한다.
func atNotifyJudgeText(text string, sats int64, accounts int, lo, hi time.Time) string {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) != 4 {
		return fmt.Sprintf("본문이 %d줄이다, 4줄을 기대함", len(lines))
	}
	if lines[0] != "와치독 월렛 잔액 요약" {
		return "1번째 줄이 기대와 다르다"
	}
	if want := fmt.Sprintf("잔액 합계: %s BTC (%s sats)", atNotifyFmtBTC(sats), atNotifyCommas(sats)); lines[1] != want {
		return "2번째 줄이 기대와 다르다(잔액 합계 꼴이나 sats)"
	}
	if lines[2] != fmt.Sprintf("계정 수: %d", accounts) {
		return "3번째 줄이 기대와 다르다"
	}
	m := atNotifyTimeLineRe.FindStringSubmatch(lines[3])
	if m == nil {
		return "4번째 줄이 «기준 시각: YYYY-MM-DD HH:MM 약칭» 꼴이 아니다"
	}
	t, err := time.ParseInLocation("2006-01-02 15:04", m[1], time.Local)
	if err != nil {
		return "4번째 줄의 시각을 읽지 못했다"
	}
	if t.Before(lo) || t.After(hi) {
		return "4번째 줄의 시각이 시험 보내기 직전부터 받은 시각 사이(분 단위)에 들지 않는다"
	}
	if m[2] != t.Format("MST") {
		return "4번째 줄의 시간대 약칭이 서버 현지 시간대의 약칭과 다르다"
	}
	return ""
}

// ---- AT-NOTIFY-01 ----

func atNotify01(e *Env) Result {
	if e.HTTP.Cookie() == "" {
		return Fail("앞 영역 테스트가 남긴 세션이 없다")
	}
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	f, fr := atNotifyStart(e)
	if fr != nil {
		return *fr
	}
	defer f.Close()

	ids, sumBefore, xpubs, err := atNotifyAccounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	if len(ids) != 3 {
		return Fail("GET /api/accounts: 계정 %d개, 3개를 기대함", len(ids))
	}
	base, err := atNotifyBase(e)
	if err != nil {
		return Fail("%v", err)
	}
	times := atNotifyClock(time.Now().Add(12 * time.Hour))
	if m := atNotifySave(e, atNotifySettingsForm(true, atNotifyToken, atNotifyChat, times)); m != "" {
		return Fail("%s", m)
	}
	before := time.Now()
	if m := atNotifySendTest(e); m != "" {
		return Fail("%s", m)
	}
	time.Sleep(10 * time.Second)
	recs := f.Recs()
	if len(recs) != 1 {
		return Fail("가짜 서버가 요청을 %d번 받았다, 1번을 기대함", len(recs))
	}
	rc := recs[0]
	if !rc.Send {
		return Fail("받은 요청이 POST /bot<토큰>/sendMessage가 아니다")
	}
	if rc.Token != atNotifyToken {
		return Fail("경로의 토큰이 저장한 토큰과 다르다")
	}
	if rc.ChatID != atNotifyChat {
		return Fail("chat_id가 %s가 아니다", atNotifyChat)
	}
	_, sumAfter, _, err := atNotifyAccounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	if sumBefore != sumAfter {
		return Fail("보내는 동안 확정 잔액 합이 바뀌어 판정할 수 없다")
	}
	if msg := atNotifyJudgeText(rc.Text, sumAfter, 3, atNotifyFloorMinute(before), atNotifyFloorMinute(rc.At)); msg != "" {
		return Fail("%s", msg)
	}

	// 본문에 계정의 주소, xpub, 거래 ID가 없다.
	type secret struct{ kind, val string }
	var secrets []secret
	for _, x := range xpubs {
		secrets = append(secrets, secret{"xpub", x})
	}
	for _, a := range p.Accounts {
		secrets = append(secrets, secret{"xpub", a.Tpub}, secret{"xpub", a.RegKey})
	}
	for _, id := range ids {
		for br := 0; br <= 1; br++ {
			var al struct {
				Addresses []struct {
					Address string `json:"address"`
				} `json:"addresses"`
			}
			if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d/addresses?branch=%d", id, br), &al); err != nil {
				return Fail("%v", err)
			}
			for _, a := range al.Addresses {
				secrets = append(secrets, secret{"주소", a.Address})
			}
		}
		var tl struct {
			Transactions []struct {
				Txid string `json:"txid"`
			} `json:"transactions"`
		}
		if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d/transactions", id), &tl); err != nil {
			return Fail("%v", err)
		}
		for _, t := range tl.Transactions {
			secrets = append(secrets, secret{"거래 ID", t.Txid})
		}
	}
	for _, s := range secrets {
		if s.val != "" && strings.Contains(rc.Text, s.val) {
			return Fail("본문에 계정의 %s가 들어 있다", s.kind)
		}
	}

	l, err := atNotifyReadLog(e)
	if err != nil {
		return Fail("%v", err)
	}
	if len(l) == 0 || l[0].key() == base {
		return Fail("GET /api/notify/log에 이번 시험 보내기의 기록이 없다")
	}
	if m := atNotifyJudgeLog(&l[0], "test", "sent", 1); m != "" {
		return Fail("최신 기록: %s", m)
	}
	return Pass()
}

// ---- AT-NOTIFY-02 ----

func atNotify02(e *Env) Result {
	if e.HTTP.Cookie() == "" {
		return Fail("앞 영역 테스트가 남긴 세션이 없다")
	}
	f, fr := atNotifyStart(e, tgErr500, tgOK)
	if fr != nil {
		return *fr
	}
	defer f.Close()
	base, err := atNotifyBase(e)
	if err != nil {
		return Fail("%v", err)
	}
	if m := atNotifySendTest(e); m != "" {
		return Fail("%s", m)
	}
	deadline := time.Now().Add(10 * time.Second)
	m, err := atNotifyWaitLog(e, base, deadline, "test", "sent", 2)
	if err != nil {
		return Fail("%v", err)
	}
	if m != "" {
		return Fail("10초 안에 기대한 기록에 이르지 못했다. 마지막에 본 최신 기록: %s", m)
	}
	return Pass()
}

// ---- AT-NOTIFY-03 ----

func atNotify03(e *Env) Result {
	if e.HTTP.Cookie() == "" {
		return Fail("앞 영역 테스트가 남긴 세션이 없다")
	}
	f, fr := atNotifyStart(e)
	if fr != nil {
		return *fr
	}
	defer f.Close()
	for _, c := range []struct {
		name string
		rep  tgReply
	}{{"HTTP 400", tgErr400}, {"200 ok:false", tgOKFalse}} {
		f.SetReplies(c.rep)
		c0 := f.Count()
		base, err := atNotifyBase(e)
		if err != nil {
			return Fail("%v", err)
		}
		if m := atNotifySendTest(e); m != "" {
			return Fail("%s: %s", c.name, m)
		}
		l, err := atNotifyWaitNew(e, base, 10*time.Second)
		if err != nil {
			return Fail("%s: %v", c.name, err)
		}
		if l == nil {
			return Fail("%s: 10초 안에 새 알림 기록이 나오지 않았다", c.name)
		}
		if m := atNotifyJudgeLog(l, "test", "failed", 1); m != "" {
			return Fail("%s: 최신 기록: %s", c.name, m)
		}
		time.Sleep(5 * time.Second)
		if n := f.Count() - c0; n != 1 {
			return Fail("%s: 가짜 서버가 요청을 %d번 받았다, 1번을 기대함", c.name, n)
		}
	}
	return Pass()
}

// ---- AT-NOTIFY-04, 05 ----

func atNotify04(e *Env) Result {
	if e.HTTP.Cookie() == "" {
		return Fail("앞 영역 테스트가 남긴 세션이 없다")
	}
	f, fr := atNotifyStart(e)
	if fr != nil {
		return *fr
	}
	defer f.Close()
	base, err := atNotifyBase(e)
	if err != nil {
		return Fail("%v", err)
	}
	c0 := f.Count()
	target := atNotifyTarget(time.Now())
	if m := atNotifySave(e, atNotifySettingsForm(true, "", atNotifyChat, atNotifyClock(target))); m != "" {
		return Fail("%s", m)
	}
	end := target.Add(90 * time.Second)
	// 정한 시각부터 90초 안에 받은 첫 sendMessage를 고른다. 먼저 받았거나 90초를 넘겨 받았으면 PASS가 아니다.
	var rec *tgRecv
	for {
		if rec == nil {
			for _, r := range f.Recs()[c0:] {
				if r.Send {
					r := r
					rec = &r
					break
				}
			}
			if rec != nil {
				if rec.At.Before(target) {
					return Fail("정한 시각보다 먼저 받았다")
				}
				if rec.At.After(end) {
					return Fail("정한 시각부터 90초가 지난 뒤에 받았다")
				}
			}
		}
		last := "새 알림 기록이 나오지 않았다"
		l, err := atNotifyReadLog(e)
		if err != nil {
			return Fail("%v", err)
		}
		if len(l) > 0 && l[0].key() != base {
			m := atNotifyJudgeLog(&l[0], "scheduled", "sent", -1)
			if m == "" && rec != nil && !time.Now().After(end) {
				return Pass()
			}
			if m != "" {
				last = m
			}
		}
		if time.Now().After(end) {
			if rec == nil {
				return Fail("정한 시각부터 90초 안에 가짜 서버가 받지 못했다")
			}
			return Fail("가짜 서버는 받았으나 90초 안에 기대한 기록에 이르지 못했다. 마지막에 본 최신 기록: %s", last)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func atNotify05(e *Env) Result {
	if e.HTTP.Cookie() == "" {
		return Fail("앞 영역 테스트가 남긴 세션이 없다")
	}
	f, fr := atNotifyStart(e)
	if fr != nil {
		return *fr
	}
	defer f.Close()
	target := atNotifyTarget(time.Now())
	if m := atNotifySave(e, atNotifySettingsForm(false, "", atNotifyChat, atNotifyClock(target))); m != "" {
		return Fail("%s", m)
	}
	c0 := f.Count()
	if d := time.Until(target.Add(90 * time.Second)); d > 0 {
		time.Sleep(d)
	}
	if n := f.Count() - c0; n != 0 {
		return Fail("알림을 껐는데 가짜 서버가 요청을 %d번 받았다", n)
	}
	return Pass()
}

// ---- AT-NOTIFY-06 ----

func atNotify06(e *Env) Result {
	if e.HTTP.Cookie() == "" {
		return Fail("앞 영역 테스트가 남긴 세션이 없다")
	}
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	tprv, err := setExtKeyVersion(p.Accounts[A1].Tpub, verTprv)
	if err != nil {
		return Fail("tprv 꼴을 만들지 못했다")
	}
	values := []struct{ kind, val string }{
		{"tprv", tprv}, {"영문 12낱말", words12En}, {"한글 12낱말", words12Ko},
	}
	times := atNotifyClock(time.Now().Add(12 * time.Hour))
	for _, field := range []string{"chat_id", "times", "bot_token"} {
		for _, v := range values {
			form := atNotifySettingsForm(false, "", atNotifyChat, times)
			form.Set(field, v.val)
			r, err := atDraftPost(e, "/settings/notify", form)
			if err != nil {
				return Fail("%s 칸, %s: 요청 실패: %s", field, v.kind, describeNetErr(err))
			}
			if r.Status != 400 {
				return Fail("%s 칸, %s: 응답 상태 %d, 400을 기대함(남은 요청은 보내지 않았다)", field, v.kind, r.Status)
			}
			if leaks(r, v.val) {
				return Fail("%s 칸, %s: 응답에 넣은 문자열이 남아 있다", field, v.kind)
			}
			if v.kind != "tprv" && leaks(r, tprv) {
				return Fail("%s 칸, %s: 응답에 확장 개인 키가 있다", field, v.kind)
			}
		}
	}
	if m := atNotifySave(e, atNotifySettingsForm(false, atNotifyToken, atNotifyChat, times)); m != "" {
		return Fail("토큰 저장: %s", m)
	}
	accts, err := atSecretLoadAccts(e)
	if err != nil {
		return Fail("%v", err)
	}
	entries := atSecretPaths(accts, true)
	entries = append(entries, atSecretEntry{Path: "/api/notify/log", API: true, Want: []int{200}})
	return atSecretOpen(e, entries, func(en atSecretEntry, r *Response) string {
		if atSecretLeaks(r, atNotifyToken) || leaks(r, atNotifyToken) {
			return fmt.Sprintf("GET %s: 응답에 토큰 문자열이 들어 있다", en.Path)
		}
		return ""
	})
}
