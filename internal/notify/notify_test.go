package notify

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"watchdog-wallet/internal/secret"
	"watchdog-wallet/internal/store"
)

const testToken = "123456:ABCdef_ghi-JKL"
const testChat = "-100777"

type env struct {
	n   *Notifier
	s   *store.Store
	log *bytes.Buffer
}

func setup(t *testing.T, base string, enabled bool, delays ...time.Duration) *env {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(dir+"/"+store.DBFileName, "regtest")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	box, err := secret.Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := box.Encrypt("telegram_token", []byte(testToken))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveNotifySettings(context.Background(), s.DB(), enabled, enc, testChat, "07:00"); err != nil {
		t.Fatal(err)
	}
	buf := &bytes.Buffer{}
	// 시계 고루틴이 실제 시각에 기대지 않게 07:00 회차가 오지 않는 새벽 3시로 고정한다.
	fixed := time.Date(2026, 1, 2, 3, 0, 0, 0, time.Local)
	n := New(Options{DB: s.DB(), Box: box, APIBase: base, RetryDelays: delays, Now: func() time.Time { return fixed },
		Logger: slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))})
	return &env{n: n, s: s, log: buf}
}

func (e *env) rows(t *testing.T) []store.NotifyLog {
	t.Helper()
	r, err := store.ListNotifyLog(context.Background(), e.s.DB(), 20)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// fake는 상태 코드와 본문을 차례로 돌려주는 가짜 서버다.
type reply struct {
	status int
	body   string
}

// calls는 가짜 서버가 받은 요청을 잠금 아래에서 모은다.
type calls struct {
	mu    sync.Mutex
	reqs  []*http.Request
	forms []url.Values
}

func (c *calls) Reqs() []*http.Request {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]*http.Request(nil), c.reqs...)
}

func (c *calls) Forms() []url.Values {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]url.Values(nil), c.forms...)
}

func fake(t *testing.T, replies ...reply) (*httptest.Server, *calls, *calls) {
	t.Helper()
	c := &calls{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f, _ := url.ParseQuery(string(b))
		c.mu.Lock()
		i := len(c.reqs)
		c.reqs = append(c.reqs, r)
		c.forms = append(c.forms, f)
		c.mu.Unlock()
		if i >= len(replies) {
			i = len(replies) - 1
		}
		w.WriteHeader(replies[i].status)
		io.WriteString(w, replies[i].body)
	}))
	t.Cleanup(srv.Close)
	return srv, c, c
}

const okBody = `{"ok":true,"result":{}}`

func TestSentFirstAttempt(t *testing.T) {
	srv, reqs, forms := fake(t, reply{200, okBody})
	e := setup(t, srv.URL, true, time.Millisecond)
	e.n.round(context.Background(), KindScheduled, "2026-01-02 07:00")
	r := e.rows(t)
	if len(r) != 1 || r[0].Result != "sent" || r[0].Attempts != 1 || r[0].ErrorKind != "" || r[0].HTTPStatus != 200 ||
		r[0].Kind != "scheduled" || r[0].Slot != "2026-01-02 07:00" {
		t.Fatalf("%+v", r)
	}
	req, f := reqs.Reqs()[0], forms.Forms()[0]
	if req.Method != "POST" || req.URL.Path != "/bot"+testToken+"/sendMessage" {
		t.Fatalf("%s %s", req.Method, req.URL.Path)
	}
	if !strings.HasPrefix(req.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		t.Fatal(req.Header.Get("Content-Type"))
	}
	if len(f) != 3 || !f.Has("chat_id") || !f.Has("text") || !f.Has("link_preview_options") ||
		f.Get("chat_id") != testChat || f.Get("link_preview_options") != `{"is_disabled":true}` {
		t.Fatalf("%v", f)
	}
	lines := strings.Split(f.Get("text"), "\n")
	if len(lines) != 4 || lines[0] != "와치독 월렛 잔액 요약" || lines[1] != "잔액 합계: 0.00000000 BTC (0 sats)" ||
		lines[2] != "계정 수: 0" || !strings.HasPrefix(lines[3], "기준 시각: ") {
		t.Fatalf("%q", f.Get("text"))
	}
}

func TestMessageFormat(t *testing.T) {
	at := time.Date(2026, 11, 28, 7, 0, 0, 0, time.Local)
	got := Message(12345678, 3, at)
	want := "와치독 월렛 잔액 요약\n잔액 합계: 0.12345678 BTC (12,345,678 sats)\n계정 수: 3\n기준 시각: 2026-11-28 07:00 " + at.Format("MST")
	if got != want {
		t.Fatalf("%q", got)
	}
}

func TestRetryThenSent(t *testing.T) {
	srv, reqs, _ := fake(t, reply{500, "x"}, reply{200, okBody})
	e := setup(t, srv.URL, true, time.Millisecond)
	e.n.round(context.Background(), KindTest, "")
	r := e.rows(t)
	if len(r) != 1 || r[0].Result != "sent" || r[0].Attempts != 2 || len(reqs.Reqs()) != 2 || r[0].Slot != "" {
		t.Fatalf("%+v", r)
	}
}

func TestRetryAfterLonger(t *testing.T) {
	srv, _, _ := fake(t, reply{429, `{"ok":false,"parameters":{"retry_after":1}}`}, reply{200, okBody})
	e := setup(t, srv.URL, true, time.Millisecond)
	start := time.Now()
	e.n.round(context.Background(), KindTest, "")
	if d := time.Since(start); d < time.Second {
		t.Fatalf("retry_after만큼 기다리지 않았다: %v", d)
	}
	if r := e.rows(t); r[0].Result != "sent" || r[0].Attempts != 2 {
		t.Fatalf("%+v", r)
	}
}

func TestNoRetryKinds(t *testing.T) {
	cases := []struct {
		name   string
		rep    reply
		kind   string
		status int
	}{
		{"400", reply{400, `{"ok":false}`}, "http", 400},
		{"api", reply{200, `{"ok":false,"description":"x"}`}, "api", 200},
		{"nonjson", reply{200, `<html>`}, "response", 200},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv, reqs, _ := fake(t, c.rep, reply{200, okBody})
			e := setup(t, srv.URL, true, time.Millisecond)
			e.n.round(context.Background(), KindTest, "")
			r := e.rows(t)
			if len(r) != 1 || r[0].Result != "failed" || r[0].Attempts != 1 || r[0].ErrorKind != c.kind ||
				r[0].HTTPStatus != c.status || len(reqs.Reqs()) != 1 {
				t.Fatalf("%+v", r)
			}
		})
	}
}

func TestAllFailThree(t *testing.T) {
	srv, reqs, _ := fake(t, reply{503, ""})
	e := setup(t, srv.URL, true, time.Millisecond, time.Millisecond)
	e.n.round(context.Background(), KindTest, "")
	r := e.rows(t)
	if len(r) != 1 || r[0].Result != "failed" || r[0].Attempts != 3 || r[0].ErrorKind != "http" ||
		r[0].HTTPStatus != 503 || len(reqs.Reqs()) != 3 {
		t.Fatalf("%+v", r)
	}
}

func TestNetworkErrorAndNoLeak(t *testing.T) {
	srv, _, _ := fake(t, reply{200, okBody})
	base := srv.URL
	srv.Close()
	e := setup(t, base, true, time.Millisecond)
	e.n.round(context.Background(), KindTest, "")
	r := e.rows(t)
	if len(r) != 1 || r[0].Result != "failed" || r[0].Attempts != 3 || r[0].ErrorKind != "network" || r[0].HTTPStatus != 0 {
		t.Fatalf("%+v", r)
	}
	host := strings.TrimPrefix(base, base[:strings.Index(base, "//")+2])
	for _, bad := range []string{testToken, "ABCdef", testChat, host, "sendMessage"} {
		if strings.Contains(e.log.String(), bad) {
			t.Fatalf("로그에 %q가 있다: %s", bad, e.log.String())
		}
	}
	if !strings.Contains(e.log.String(), "error_kind=network") {
		t.Fatal(e.log.String())
	}
}

func TestTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	e := setup(t, srv.URL, true, time.Millisecond)
	e.n.timeout = 50 * time.Millisecond
	e.n.round(context.Background(), KindTest, "")
	r := e.rows(t)
	if len(r) != 1 || r[0].ErrorKind != "timeout" || r[0].Attempts != 3 || r[0].Result != "failed" {
		t.Fatalf("%+v", r)
	}
}

func TestCancelWhileWaiting(t *testing.T) {
	var hits atomic.Int32
	first := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(500)
		select {
		case first <- struct{}{}:
		default:
		}
	}))
	defer srv.Close()
	e := setup(t, srv.URL, true, 9*time.Minute) // 10분 상한 안
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.n.round(ctx, KindScheduled, "2026-01-02 07:00"); close(done) }()
	<-first
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("취소 뒤에도 끝나지 않았다")
	}
	r := e.rows(t)
	if len(r) != 1 || r[0].Result != "cancelled" || r[0].Attempts != 1 || r[0].ErrorKind != "http" ||
		r[0].HTTPStatus != 500 || hits.Load() != 1 {
		t.Fatalf("%+v hits=%d", r, hits.Load())
	}
}

func at(h, m, s int) time.Time {
	return time.Date(2026, 3, 4, h, m, s, 0, time.Local)
}

func TestTickSlots(t *testing.T) {
	cases := []struct {
		name     string
		now      time.Time
		last     string
		enabled  bool
		wantReqs int
	}{
		{"시각 직후", at(7, 0, 5), "", true, 1},
		{"10분 안", at(7, 9, 59), "2026-03-03 07:00", true, 1},
		{"10분 넘음", at(7, 10, 0), "", true, 0},
		{"시각 전", at(6, 59, 59), "", true, 0},
		{"last_slot 같음", at(7, 1, 0), "2026-03-04 07:00", true, 0},
		{"꺼짐", at(7, 1, 0), "", false, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv, reqs, _ := fake(t, reply{200, okBody})
			e := setup(t, srv.URL, c.enabled, time.Millisecond)
			if c.last != "" {
				if err := store.SetNotifyLastSlot(context.Background(), e.s.DB(), c.last); err != nil {
					t.Fatal(err)
				}
			}
			e.n.Tick(context.Background(), c.now)
			if len(reqs.Reqs()) != c.wantReqs {
				t.Fatalf("요청 %d개, 기대 %d", len(reqs.Reqs()), c.wantReqs)
			}
			s, _ := store.GetNotifySettings(context.Background(), e.s.DB())
			if c.wantReqs == 1 {
				if s.LastSlot != "2026-03-04 07:00" {
					t.Fatalf("last_slot %q", s.LastSlot)
				}
				// 같은 회차는 다시 보내지 않는다.
				e.n.Tick(context.Background(), c.now.Add(20*time.Second))
				if len(reqs.Reqs()) != 1 {
					t.Fatal("같은 회차를 두 번 보냈다")
				}
			} else if s.LastSlot != c.last {
				t.Fatalf("last_slot이 바뀌었다: %q", s.LastSlot)
			}
		})
	}
}

func TestTickNoTokenNoRequest(t *testing.T) {
	srv, reqs, _ := fake(t, reply{200, okBody})
	e := setup(t, srv.URL, true, time.Millisecond)
	if _, err := e.s.DB().Exec(`UPDATE notify_settings SET chat_id = NULL`); err != nil {
		t.Fatal(err)
	}
	e.n.Tick(context.Background(), at(7, 0, 5))
	if len(reqs.Reqs()) != 0 {
		t.Fatal("채팅 ID가 없는데 보냈다")
	}
}

func TestSendTestAndWait(t *testing.T) {
	srv, reqs, _ := fake(t, reply{200, okBody})
	e := setup(t, srv.URL, false, time.Millisecond) // 꺼져 있어도 보낸다
	if err := e.n.SendTest(); err != ErrCannotSend {
		t.Fatalf("시작 전: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.n.Start(ctx)
	if err := e.n.SendTest(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200 && len(e.rows(t)) == 0; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	e.n.Wait()
	r := e.rows(t)
	if len(r) != 1 || r[0].Kind != "test" || r[0].Result != "sent" || len(reqs.Reqs()) != 1 {
		t.Fatalf("%+v", r)
	}
	if err := e.n.SendTest(); err != ErrClosing {
		t.Fatal("종료 뒤에도 받았다")
	}
}

func TestSendTestNoToken(t *testing.T) {
	srv, reqs, _ := fake(t, reply{200, okBody})
	e := setup(t, srv.URL, true, time.Millisecond)
	if _, err := e.s.DB().Exec(`UPDATE notify_settings SET bot_token_enc = NULL`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.n.Start(ctx)
	if err := e.n.SendTest(); err != ErrCannotSend {
		t.Fatal(err)
	}
	cancel()
	e.n.Wait()
	if len(reqs.Reqs()) != 0 {
		t.Fatal("요청이 갔다")
	}
}

func TestRetryAfterTooLongFails(t *testing.T) {
	srv, reqs, _ := fake(t, reply{429, `{"ok":false,"parameters":{"retry_after":5}}`}, reply{200, okBody})
	e := setup(t, srv.URL, true, time.Millisecond)
	e.n.maxWait = time.Second // 짧은 시험용 상한. 5초는 이보다 길다.
	start := time.Now()
	e.n.round(context.Background(), KindScheduled, "2026-01-02 07:00")
	if d := time.Since(start); d >= time.Second {
		t.Fatalf("기다렸다: %v", d)
	}
	r := e.rows(t)
	if len(r) != 1 || r[0].Result != "failed" || r[0].Attempts != 1 || r[0].ErrorKind != "http" ||
		r[0].HTTPStatus != 429 || len(reqs.Reqs()) != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestMaxWaitIsSumPerRound(t *testing.T) {
	srv, reqs, _ := fake(t, reply{429, `{"ok":false,"parameters":{"retry_after":1}}`}, reply{429, `{"ok":false,"parameters":{"retry_after":1}}`}, reply{200, okBody})
	e := setup(t, srv.URL, true, time.Millisecond)
	e.n.maxWait = 1500 * time.Millisecond // 한 번(1초)은 되지만 두 번 합(2초)은 넘는다.
	start := time.Now()
	e.n.round(context.Background(), KindScheduled, "2026-01-02 07:00")
	if d := time.Since(start); d >= 2*time.Second {
		t.Fatalf("합이 상한을 넘는데 기다렸다: %v", d)
	}
	r := e.rows(t)
	if len(r) != 1 || r[0].Result != "failed" || r[0].Attempts != 2 || r[0].ErrorKind != "http" ||
		r[0].HTTPStatus != 429 || len(reqs.Reqs()) != 2 {
		t.Fatalf("%+v", r)
	}
}

func TestCancelWhenDisabledBeforeRetry(t *testing.T) {
	srv, reqs, _ := fake(t, reply{500, ""}, reply{200, okBody})
	e := setup(t, srv.URL, true, 300*time.Millisecond)
	done := make(chan struct{})
	go func() { e.n.round(context.Background(), KindScheduled, "2026-01-02 07:00"); close(done) }()
	for i := 0; i < 200 && len(reqs.Reqs()) == 0; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := e.s.DB().Exec(`UPDATE notify_settings SET enabled = 0`); err != nil {
		t.Fatal(err)
	}
	<-done
	r := e.rows(t)
	if len(r) != 1 || r[0].Result != "cancelled" || r[0].Attempts != 1 || r[0].ErrorKind != "http" ||
		r[0].HTTPStatus != 500 || len(reqs.Reqs()) != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestTestKindIgnoresDisabledOnRetry(t *testing.T) {
	srv, reqs, _ := fake(t, reply{500, ""}, reply{200, okBody})
	e := setup(t, srv.URL, false, time.Millisecond)
	e.n.round(context.Background(), KindTest, "")
	r := e.rows(t)
	if len(r) != 1 || r[0].Result != "sent" || r[0].Attempts != 2 || len(reqs.Reqs()) != 2 {
		t.Fatalf("%+v", r)
	}
}
