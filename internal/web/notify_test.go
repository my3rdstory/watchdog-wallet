package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"watchdog-wallet/internal/account"
	"watchdog-wallet/internal/notify"
	"watchdog-wallet/internal/secret"
	"watchdog-wallet/internal/store"
)

const (
	ntToken = "123456:TESTTOKENabcdef"
	ntChat  = "-1004242"
)

// newNotifyEnv는 암호화 상자와 진짜 Notifier를 단 서버를 만든다. 가짜 텔레그램은 httptest 서버다.
// 시계는 정해진 시각(12:00)이 오지 않는 새벽 3시로 고정한다.
func newNotifyEnv(t *testing.T) (*env, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(fake.Close)
	box, err := secret.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := newSeeded(t, func(o *Options) {
		o.Secrets = box
		n := notify.New(notify.Options{DB: o.DB, Box: box, APIBase: fake.URL,
			RetryDelays: []time.Duration{time.Millisecond},
			Now:         func() time.Time { return time.Date(2026, 1, 2, 3, 0, 0, 0, time.Local) }})
		ctx, cancel := context.WithCancel(context.Background())
		n.Start(ctx)
		t.Cleanup(func() { cancel(); n.Wait() }) // newEnv의 DB 닫기보다 먼저 돈다
		o.Notifier = n
	})
	return e, &hits
}

func (e *env) notifyPost(tok string, f url.Values) (int, string, string) {
	r := e.do(req{method: "POST", path: "/settings/notify", token: tok, form: f})
	return r.StatusCode, r.Header.Get("Location"), bodyOf(r)
}

func (e *env) getBody(tok, path string) (*http.Response, string) {
	r := e.do(req{method: "GET", path: path, token: tok})
	return r, bodyOf(r)
}

func ntForm(token, chat, times string, on bool) url.Values {
	f := url.Values{"bot_token": {token}, "chat_id": {chat}, "times": {times}}
	if on {
		f.Set("enabled", "on")
	}
	return f
}

func TestNotifySaveEncryptsAndKeeps(t *testing.T) {
	e, _ := newNotifyEnv(t)
	tok := e.session()
	if code, loc, _ := e.notifyPost("", ntForm(ntToken, ntChat, "12:00", true)); code != 303 || loc != "/login" {
		t.Fatalf("세션 없음: %d %q", code, loc)
	}
	code, loc, body := e.notifyPost(tok, ntForm(" "+ntToken+" ", ntChat, "12:00, 18:30", true))
	if code != 303 || loc != "/settings" {
		t.Fatalf("저장: %d %q %s", code, loc, body)
	}
	s, err := store.GetNotifySettings(t.Context(), e.s.opts.DB)
	if err != nil || !s.Enabled || s.ChatID != ntChat || s.Times != "12:00,18:30" {
		t.Fatalf("저장값: %+v %v", s, err)
	}
	if !strings.HasPrefix(s.BotTokenEnc, "v1:") || strings.Contains(s.BotTokenEnc, ntToken) {
		t.Fatal("토큰이 v1: 암호문이 아니다")
	}
	plain, err := e.s.opts.Secrets.Decrypt("telegram_token", s.BotTokenEnc)
	if err != nil || string(plain) != ntToken {
		t.Fatalf("복호화: %v", err)
	}
	// 비운 토큰과 채팅 ID는 기존 값을 둔다. 끄기도 된다.
	if code, _, _ := e.notifyPost(tok, ntForm("", "", "09:15", false)); code != 303 {
		t.Fatalf("비운 저장: %d", code)
	}
	s2, _ := store.GetNotifySettings(t.Context(), e.s.opts.DB)
	if s2.Enabled || s2.BotTokenEnc != s.BotTokenEnc || s2.ChatID != ntChat || s2.Times != "09:15" {
		t.Fatalf("기존 값이 바뀌었다: %+v", s2)
	}
	// 어느 응답에도 토큰과 채팅 ID가 없다.
	for _, p := range []string{"/settings", "/api/notify/log", "/api/status"} {
		_, b := e.getBody(tok, p)
		if strings.Contains(b, ntToken) || strings.Contains(b, "TESTTOKEN") || strings.Contains(b, ntChat) || strings.Contains(b, "4242") {
			t.Fatalf("%s에 토큰이나 채팅 ID가 있다", p)
		}
	}
	_, b := e.getBody(tok, "/settings")
	for _, want := range []string{`name="bot_token" value=""`, `name="chat_id" value=""`, `name="times" value="09:15"`,
		`type="password" name="bot_token"`, "바꿀 때만 입력", "저장됨"} {
		if !strings.Contains(b, want) {
			t.Errorf("설정 화면에 %q가 없다", want)
		}
	}
	if strings.Contains(b, `name="enabled" value="on" checked`) {
		t.Error("꺼진 알림이 체크돼 있다")
	}
}

func TestNotifyEnableNeedsTokenAndChat(t *testing.T) {
	e, _ := newNotifyEnv(t)
	tok := e.session()
	for name, f := range map[string]url.Values{
		"둘 다 없음": ntForm("", "", "12:00", true),
		"토큰만":    ntForm(ntToken, "", "12:00", true),
		"채팅 ID만": ntForm("", ntChat, "12:00", true),
	} {
		code, _, body := e.notifyPost(tok, f)
		if code != 400 || strings.Count(body, `id="form-error"`) != 1 || !strings.Contains(body, msgNotifyNeedBoth) {
			t.Errorf("%s: %d", name, code)
		}
		if strings.Contains(body, ntToken) || strings.Contains(body, ntChat) {
			t.Errorf("%s: 넣은 값이 응답에 있다", name)
		}
		s, _ := store.GetNotifySettings(t.Context(), e.s.opts.DB)
		if s.Enabled || s.BotTokenEnc != "" || s.ChatID != "" {
			t.Errorf("%s: 저장됐다 %+v", name, s)
		}
	}
	// 저장해 둔 값이 있으면 비워도 켤 수 있다.
	if code, _, _ := e.notifyPost(tok, ntForm(ntToken, ntChat, "12:00", false)); code != 303 {
		t.Fatal(code)
	}
	if code, _, _ := e.notifyPost(tok, ntForm("", "", "12:00", true)); code != 303 {
		t.Fatalf("기존 값으로 켜기: %d", code)
	}
}

func TestNotifyFormatErrors(t *testing.T) {
	e, _ := newNotifyEnv(t)
	tok := e.session()
	if code, _, _ := e.notifyPost(tok, ntForm(ntToken, ntChat, "13:00", true)); code != 303 {
		t.Fatal(code)
	}
	long := strings.Repeat("9", 101)
	cases := map[string]url.Values{
		"토큰 콜론 없음": ntForm("abcdef", ntChat, "12:00", false),
		"토큰 글자":    ntForm("12:ab c", ntChat, "12:00", false),
		"토큰 길이":    ntForm("1:"+long, ntChat, "12:00", false),
		"채팅 글자":    ntForm("", "12a", "12:00", false),
		"채팅 길이":    ntForm("", strings.Repeat("1", 33), "12:00", false),
		"시각 빈 값":   ntForm("", "", "", false),
		"시각 25시":   ntForm("", "", "25:00", false),
		"시각 60분":   ntForm("", "", "12:60", false),
		"시각 꼴":     ntForm("", "", "7:00x", false),
		"시각 다섯":    ntForm("", "", "01:00,02:00,03:00,04:00,05:00", false),
		"시각 빈 칸":   ntForm("", "", "01:00,,02:00", false),
		"켜기 값":     {"enabled": {"yes"}, "times": {"12:00"}},
	}
	for name, f := range cases {
		code, _, body := e.notifyPost(tok, f)
		if code != 400 || strings.Count(body, `<div id="form-error" role="alert">`) != 1 {
			t.Errorf("%s: %d", name, code)
			continue
		}
		for _, vs := range f {
			for _, v := range vs {
				if len(v) > 3 && strings.Contains(body, v) {
					t.Errorf("%s: 넣은 값이 응답에 있다", name)
				}
			}
		}
		// 폼은 저장된 값으로 그린다.
		if !strings.Contains(body, `name="times" value="13:00"`) || !strings.Contains(body, `name="enabled" value="on" checked`) {
			t.Errorf("%s: 저장된 값으로 그리지 않았다", name)
		}
		if strings.Contains(body, ntToken) || strings.Contains(body, ntChat) {
			t.Errorf("%s: 저장한 토큰이나 채팅 ID가 보인다", name)
		}
	}
	s, _ := store.GetNotifySettings(t.Context(), e.s.opts.DB)
	if !s.Enabled || s.Times != "13:00" || s.ChatID != ntChat {
		t.Fatalf("오류가 저장을 바꿨다: %+v", s)
	}
}

func TestNotifyRejectsSecrets(t *testing.T) {
	e, _ := newNotifyEnv(t)
	tok := e.session()
	if code, _, _ := e.notifyPost(tok, ntForm(ntToken, ntChat, "13:00", true)); code != 303 {
		t.Fatal(code)
	}
	before, _ := store.GetNotifySettings(t.Context(), e.s.opts.DB)
	// 확장 개인 키는 실행 중에 만들고, 낱말은 BIP39 낱말이 아닌 NATO 낱말과 한글 낱말을 쓴다.
	secrets := map[string]string{
		"확장 개인 키": extKey(verXprvHex, 0, 0),
		"영문 12낱말": "alpha bravo charlie delta echo foxtrot golf hotel india juliet kilo lima",
		"한글 12낱말": "가방 나무 다리 라면 마을 바다 사과 아침 자전거 차표 카페 하늘",
	}
	if !account.LooksSecret(secrets["한글 12낱말"]) {
		t.Fatal("검사 함수가 이 한글 낱말을 비밀값으로 보지 않는다")
	}
	for name, sec := range secrets {
		for _, field := range []string{"bot_token", "chat_id", "times"} {
			f := ntForm("", "", "13:00", true)
			f.Set(field, sec)
			code, _, body := e.notifyPost(tok, f)
			if code != 400 || !strings.Contains(body, account.SecretMessage) || strings.Count(body, `id="form-error"`) != 1 {
				t.Errorf("%s/%s: %d", name, field, code)
			}
			for _, part := range strings.Fields(sec) {
				if strings.Contains(body, part) {
					t.Errorf("%s/%s: 넣은 값이 응답에 있다", name, field)
					break
				}
			}
			if strings.Contains(body, `name="enabled" value="on" checked`) || strings.Contains(body, `name="times" value="13:00"`) {
				t.Errorf("%s/%s: 알림 칸이 비어 있지 않다", name, field)
			}
			after, _ := store.GetNotifySettings(t.Context(), e.s.opts.DB)
			if after != before {
				t.Errorf("%s/%s: 저장이 바뀌었다", name, field)
			}
		}
	}
}

func TestNotifyAPILog(t *testing.T) {
	e, _ := newNotifyEnv(t)
	tok := e.session()
	if r := e.do(req{method: "GET", path: "/api/notify/log"}); r.StatusCode != 401 {
		t.Fatalf("세션 없음: %d", r.StatusCode)
	}
	r, body := e.getBody(tok, "/api/notify/log")
	if r.StatusCode != 200 || r.Header.Get("Content-Type") != "application/json; charset=utf-8" || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("헤더: %d %v", r.StatusCode, r.Header)
	}
	if strings.TrimSpace(body) != `{"log":[]}` {
		t.Fatalf("빈 기록: %s", body)
	}
	ctx := t.Context()
	for i := 1; i <= 25; i++ {
		l := store.NotifyLog{CreatedAt: time.Date(2026, 1, 2, 3, 0, i, 0, time.UTC).Format(time.RFC3339),
			Kind: "scheduled", Slot: "2026-01-02 07:00", Attempts: 1, Result: "sent", HTTPStatus: 200}
		if i == 25 {
			l = store.NotifyLog{Kind: "test", Attempts: 3, Result: "failed", ErrorKind: "network"}
			l.CreatedAt = "2026-01-02T03:00:25Z"
		}
		if err := store.InsertNotifyLog(ctx, e.s.opts.DB, l); err != nil {
			t.Fatal(err)
		}
	}
	_, body = e.getBody(tok, "/api/notify/log")
	var got struct {
		Log []map[string]any `json:"log"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil || len(got.Log) != 20 {
		t.Fatalf("20개 상한: %v %d", err, len(got.Log))
	}
	first := got.Log[0]
	if first["id"] != float64(25) || first["created_at"] != "2026-01-02T03:00:25Z" || first["kind"] != "test" || first["slot"] != nil ||
		first["attempts"] != float64(3) || first["result"] != "failed" || first["error_kind"] != "network" || first["http_status"] != nil {
		t.Fatalf("첫 기록: %v", first)
	}
	second := got.Log[1]
	if second["id"] != float64(24) || second["slot"] != "2026-01-02 07:00" || second["error_kind"] != nil || second["http_status"] != float64(200) {
		t.Fatalf("둘째 기록: %v", second)
	}
	if got.Log[19]["id"] != float64(6) {
		t.Fatalf("스무 번째: %v", got.Log[19]["id"])
	}
	if len(first) != 8 {
		t.Fatalf("필드 수: %v", first)
	}
}

func TestNotifySettingsScreen(t *testing.T) {
	e, _ := newNotifyEnv(t)
	tok := e.session()
	_, b := e.getBody(tok, "/settings")
	for _, want := range []string{
		"켜면 정해진 시각마다 잔액 합계, 계정 수, 기준 시각이 텔레그램 서버로 나간다. 주소, xpub, 거래, 계정 이름은 보내지 않는다. 텔레그램은 이 서버의 IP 주소와 보낸 시각도 알게 된다. 시험 보내기는 알림이 꺼져 있어도 한 번 보낸다.",
		"응답을 잃은 채 다시 보내면 같은 알림이 두 번 갈 수 있다.",
		`action="/settings/notify/test"`, `name="times" value="07:00"`, "없음",
	} {
		if !strings.Contains(b, want) {
			t.Errorf("설정 화면에 %q가 없다", want)
		}
	}
	if strings.Contains(b, "<script") && strings.Contains(b, "onclick=") || strings.Contains(b, ` style="`) {
		t.Error("인라인 스크립트나 스타일")
	}
	for _, m := range regexp.MustCompile(`<(?:input|textarea)[^>]*name="([^"]+)"`).FindAllStringSubmatch(b, -1) {
		for _, bad := range []string{"mnemonic", "seed", "xprv", "private", "passphrase"} {
			if strings.Contains(m[1], bad) {
				t.Errorf("칸 이름 %q", m[1])
			}
		}
	}
	for i := 1; i <= 12; i++ {
		l := store.NotifyLog{CreatedAt: time.Date(2026, 1, 2, 3, 0, i, 0, time.UTC).Format(time.RFC3339),
			Kind: "test", Attempts: i, Result: "failed", ErrorKind: "http", HTTPStatus: 500}
		if err := store.InsertNotifyLog(t.Context(), e.s.opts.DB, l); err != nil {
			t.Fatal(err)
		}
	}
	_, b = e.getBody(tok, "/settings")
	rows := regexp.MustCompile(`<tr><td>`).FindAllString(b, -1)
	if len(rows) != 10 {
		t.Fatalf("최근 기록 %d줄", len(rows))
	}
	want := time.Date(2026, 1, 2, 3, 0, 12, 0, time.UTC).In(time.Local).Format(localTimeLayout)
	if !strings.Contains(b, "<tr><td>"+want+"</td><td>test</td><td>없음</td><td>12</td><td>failed</td><td>http</td><td>500</td></tr>") {
		t.Errorf("가장 새 기록 줄이 없다(%s)", want)
	}
	if strings.Contains(b, "<td>2</td><td>failed") && !strings.Contains(b, "<td>3</td><td>failed") {
		t.Error("오래된 기록이 보인다")
	}
}

func TestNotifyTestSend(t *testing.T) {
	e, hits := newNotifyEnv(t)
	tok := e.session()
	post := func() *http.Response {
		return e.do(req{method: "POST", path: "/settings/notify/test", token: tok, form: url.Values{}})
	}
	r := post()
	b := bodyOf(r)
	if r.StatusCode != 400 || !strings.Contains(b, `<div id="form-error" role="alert">`+msgNotifyNoTest) {
		t.Fatalf("토큰 없음: %d", r.StatusCode)
	}
	if hits.Load() != 0 {
		t.Fatal("토큰이 없는데 요청이 갔다")
	}
	if code, _, _ := e.notifyPost(tok, ntForm(ntToken, ntChat, "12:00", false)); code != 303 {
		t.Fatal(code)
	}
	wantLocation(t, "시험 보내기", post(), 303, "/settings")
	for i := 0; i < 250 && hits.Load() == 0; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if hits.Load() != 1 {
		t.Fatalf("받은 수 %d", hits.Load())
	}
	var rows []store.NotifyLog
	for i := 0; i < 250 && len(rows) == 0; i++ {
		time.Sleep(20 * time.Millisecond)
		rows, _ = store.ListNotifyLog(t.Context(), e.s.opts.DB, 5)
	}
	if len(rows) != 1 || rows[0].Kind != "test" || rows[0].Result != "sent" || rows[0].Attempts != 1 {
		t.Fatalf("기록: %+v", rows)
	}
	if r := e.do(req{method: "POST", path: "/settings/notify/test", form: url.Values{}}); r.StatusCode != 303 || r.Header.Get("Location") != "/login" {
		t.Fatalf("세션 없음: %d", r.StatusCode)
	}
}

type closingNotifier struct{}

func (closingNotifier) SendTest() error { return notify.ErrClosing }

func TestNotifyTestSendClosing(t *testing.T) {
	e := newSeeded(t, func(o *Options) { o.Notifier = closingNotifier{} })
	tok := e.session()
	r := e.do(req{method: "POST", path: "/settings/notify/test", token: tok, form: url.Values{}})
	b := bodyOf(r)
	if r.StatusCode != 503 || strings.Count(b, `id="form-error"`) != 1 || !strings.Contains(b, msgNotifyClosing) ||
		strings.Contains(b, msgNotifyNoTest) {
		t.Fatalf("종료 중: %d", r.StatusCode)
	}
}
