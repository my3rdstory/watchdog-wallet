package web

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"watchdog-wallet/internal/auth"
)

func deviceCookieOf(r *http.Response) *http.Cookie {
	for _, c := range r.Cookies() {
		if c.Name == "watchdog_device_testnet4" {
			return c
		}
	}
	return nil
}

func lockLimiter(l *auth.Limiter) {
	for i := 0; i < 8; i++ {
		l.Fail(time.Now())
	}
}

// 6.2.2절: 로그인에 성공한 브라우저는 기기 쿠키를 받고, 모르는 쪽이 건 대기에 막히지 않는다.
func TestDeviceCookieBypassesLockout(t *testing.T) {
	e := newSeeded(t, nil)
	login := func(dev string) *http.Response {
		q := req{method: "POST", path: "/login", form: url.Values{"password": {testPassword}}}
		r := httptestReq(e, q, dev)
		return r
	}
	r := login("")
	wantLocation(t, "첫 로그인", r, 303, "/")
	dc := deviceCookieOf(r)
	if dc == nil {
		t.Fatal("기기 쿠키가 없다")
	}
	var raw string
	for _, v := range r.Header.Values("Set-Cookie") {
		if strings.HasPrefix(v, "watchdog_device_testnet4=") {
			raw = v
		}
	}
	for _, want := range []string{"Path=/login", "HttpOnly", "Secure", "SameSite=Strict", "Max-Age=34560000"} {
		if !strings.Contains(raw, want) {
			t.Errorf("기기 쿠키에 %q 없음: %s", want, raw)
		}
	}

	// 모르는 쪽이 실패 제한을 걸었다.
	lockLimiter(e.s.limiter)
	wantStatus(t, "기기 쿠키 없음", login(""), 429)
	wantStatus(t, "고친 기기 쿠키", login(dc.Value+"x"), 429)
	wantStatus(t, "다른 모양", login("abc.def"), 429)
	wantLocation(t, "기기 쿠키 있음", login(dc.Value), 303, "/")
	if _, ok := e.s.limiter.Check(time.Now()); ok {
		t.Fatal("기기 로그인이 모르는 쪽의 대기를 풀었다")
	}
	// 기기 쪽도 따로 센다: 기기 쿠키로 틀리면 기기 쪽 대기가 걸린다.
	lockLimiter(e.s.devLimiter)
	wantStatus(t, "기기 쪽 대기", login(dc.Value), 429)
}

// httptestReq는 기기 쿠키를 붙여 보낸다.
func httptestReq(e *env, q req, dev string) *http.Response {
	if dev == "" {
		return e.do(q)
	}
	if q.header == nil {
		q.header = map[string]string{}
	}
	q.header["Cookie"] = "watchdog_device_testnet4=" + dev
	return e.do(q)
}

func TestDeviceTokenFollowsPassword(t *testing.T) {
	h1 := seedHash(t)
	tok, err := auth.NewDeviceToken(h1, "testnet4")
	if err != nil {
		t.Fatal(err)
	}
	if !auth.DeviceTokenValid(tok, h1, "testnet4") {
		t.Fatal("만든 토큰이 맞지 않다")
	}
	if auth.DeviceTokenValid(tok, h1+"x", "testnet4") {
		t.Fatal("비밀번호를 바꿨는데 예전 기기 쿠키가 맞다")
	}
	if auth.DeviceTokenValid(tok, h1, "mainnet") {
		t.Fatal("다른 네트워크의 기기 쿠키가 맞다")
	}
	for _, bad := range []string{"", ".", "a.b", strings.Repeat("A", 200), tok[:10]} {
		if auth.DeviceTokenValid(bad, h1, "testnet4") {
			t.Fatalf("잘못된 값이 맞다: %q", bad)
		}
	}
}

// 6.2.4절: 현재 비밀번호 확인에 실패 제한을 걸고, 로그인과 따로 센다.
func TestPasswordChangeLimited(t *testing.T) {
	e := newSeeded(t, nil)
	tok := e.session()
	form := url.Values{"current_password": {testPassword}, "new_password": {"another-password-1"}, "new_password_confirm": {"another-password-1"}}
	lockLimiter(e.s.pwLimiter)
	r := e.do(req{method: "POST", path: "/settings/password", token: tok, form: form})
	wantStatus(t, "대기 중", r, 429)
	if r.Header.Get("Retry-After") == "" {
		t.Fatal("Retry-After 없음")
	}
	if h, _, _ := e.s.pw.Get(context.Background()); h != seedHash(t) {
		t.Fatal("대기 중에 비밀번호가 바뀌었다")
	}
	// 로그인은 막히지 않는다.
	if _, ok := e.s.limiter.Check(time.Now()); !ok {
		t.Fatal("비밀번호 바꾸기 실패가 로그인을 막았다")
	}
	// 틀린 현재 비밀번호는 실패로 센다.
	e2 := newSeeded(t, nil)
	tok2 := e2.session()
	bad := url.Values{"current_password": {"wrong-password-9"}, "new_password": {"another-password-1"}, "new_password_confirm": {"another-password-1"}}
	wantStatus(t, "틀림", e2.do(req{method: "POST", path: "/settings/password", token: tok2, form: bad}), 400)
	e2.s.pwLimiter.Fail(time.Now())
	e2.s.pwLimiter.Fail(time.Now())
	e2.s.pwLimiter.Fail(time.Now())
	wantStatus(t, "다섯 번째 틀림", e2.do(req{method: "POST", path: "/settings/password", token: tok2, form: bad}), 400)
	wantStatus(t, "여섯 번째는 대기", e2.do(req{method: "POST", path: "/settings/password", token: tok2, form: bad}), 429)
}

// 6.2.1절: 첫 실행 토큰 파일이 있어야 비밀번호를 만든다.
func TestSetupToken(t *testing.T) {
	dir := t.TempDir()
	e := newEnv(t, nil)
	path, err := PrepareSetupToken(context.Background(), e.s.opts.DB, dir)
	if err != nil || path != filepath.Join(dir, SetupTokenFileName) {
		t.Fatalf("PrepareSetupToken %q %v", path, err)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("토큰 파일 권한: %v %v", fi, err)
	}
	b, _ := os.ReadFile(path)
	token := strings.TrimSpace(string(b))
	if len(token) != 24 {
		t.Fatalf("토큰 길이 %d", len(token))
	}
	// 다시 시작해도 같은 토큰을 쓴다.
	if p2, _ := PrepareSetupToken(context.Background(), e.s.opts.DB, dir); p2 != path {
		t.Fatal("두 번째 준비")
	}
	if b2, _ := os.ReadFile(path); strings.TrimSpace(string(b2)) != token {
		t.Fatal("다시 시작했는데 토큰이 바뀌었다")
	}
	e.s.opts.SetupTokenFile = path

	page := bodyOf(e.do(req{method: "GET", path: "/setup"}))
	if !strings.Contains(page, `name="setup_token"`) || strings.Contains(page, token) {
		t.Fatal("토큰 칸이 없거나 토큰이 화면에 나왔다")
	}
	post := func(tk string) *http.Response {
		return e.do(req{method: "POST", path: "/setup", form: url.Values{"setup_token": {tk}, "password": {testPassword}, "password_confirm": {testPassword}}})
	}
	for name, tk := range map[string]string{"없음": "", "틀림": "0123456789abcdef01234567", "앞부분": token[:12]} {
		r := post(tk)
		wantStatus(t, name, r, 403)
		if b := bodyOf(r); !strings.Contains(b, "첫 실행 토큰이 맞지 않다") || strings.Contains(b, token) {
			t.Errorf("%s: 문구", name)
		}
	}
	if _, exists, _ := e.s.pw.Get(context.Background()); exists {
		t.Fatal("토큰 없이 비밀번호가 생겼다")
	}
	wantLocation(t, "맞는 토큰", post(" "+token+" "), 303, "/login")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("비밀번호를 만들었는데 토큰 파일이 남았다")
	}
	// 비밀번호가 있으면 준비는 파일을 만들지 않는다.
	if p3, err := PrepareSetupToken(context.Background(), e.s.opts.DB, dir); err != nil || p3 != "" {
		t.Fatalf("비밀번호가 있을 때 %q %v", p3, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("비밀번호가 있는데 토큰 파일을 만들었다")
	}

	// 파일이 사라진 첫 실행은 거부하고 다시 시작하라고 알린다.
	e2 := newEnv(t, func(o *Options) { o.SetupTokenFile = filepath.Join(t.TempDir(), SetupTokenFileName) })
	r := e2.do(req{method: "POST", path: "/setup", form: url.Values{"setup_token": {"x"}, "password": {testPassword}, "password_confirm": {testPassword}}})
	wantStatus(t, "파일 없음", r, 403)
	if !strings.Contains(bodyOf(r), "다시 시작하면") {
		t.Fatal("파일 없음 문구")
	}
}
