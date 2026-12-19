package web

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"watchdog-wallet/internal/auth"
	"watchdog-wallet/internal/store"
)

var (
	evilOrigin    = originOf("https", "evil.example")
	sameOrigin    = originOf("http", testHost)
	trustedOrigin = originOf("https", "trusted.example")
)

// testHost는 시험 요청의 기본 Host다(httptest의 기본값 example.com은 허용 목록 밖이다).
const testHost = "127.0.0.1:18780"

const testPassword = "correct-horse-battery"

var (
	hashOnce sync.Once
	testHash string
)

// seedHash는 argon2id를 테스트 바이너리에서 한 번만 돌린다.
func seedHash(t *testing.T) string {
	t.Helper()
	hashOnce.Do(func() {
		h, err := auth.NewHasher().Hash(context.Background(), testPassword)
		if err != nil {
			t.Fatal(err)
		}
		testHash = h
	})
	return testHash
}

type env struct {
	t *testing.T
	s *server
	h http.Handler
}

// newEnv는 빈 DB(첫 실행 상태)로 서버를 만든다.
func newEnv(t *testing.T, mod func(*Options)) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"), "testnet4")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	o := Options{
		Network: "testnet4", CookieSecure: true,
		ScanBatchBlocks: 5000, ScanBatchPauseMs: 0, SyncIntervalSec: 300,
		DB: st.DB(), SchemaVersion: st.SchemaVersion(), AppVersion: "test-1",
	}
	if mod != nil {
		mod(&o)
	}
	s, err := newServer(o)
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, s: s, h: s.handler}
}

// seeded는 비밀번호가 이미 있는 서버를 만든다.
func newSeeded(t *testing.T, mod func(*Options)) *env {
	e := newEnv(t, mod)
	if _, err := e.s.pw.Create(context.Background(), seedHash(t), time.Now()); err != nil {
		t.Fatal(err)
	}
	return e
}

// session은 argon2id 없이 세션을 만들어 쿠키 값을 돌려준다.
func (e *env) session() string {
	tok, err := e.s.sessions.Create(context.Background(), time.Now())
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

type req struct {
	method, path, body string
	header             map[string]string
	token              string
	form               url.Values
	host               string // 비우면 testHost
}

func (e *env) do(q req) *http.Response {
	e.t.Helper()
	body := q.body
	if q.form != nil {
		body = q.form.Encode()
	}
	r := httptest.NewRequest(q.method, q.path, strings.NewReader(body))
	r.Host = testHost
	if q.host != "" {
		r.Host = q.host
	}
	if q.method == "POST" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range q.header {
		r.Header.Set(k, v)
	}
	if q.token != "" {
		r.AddCookie(&http.Cookie{Name: e.s.cookie, Value: q.token})
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	return rec.Result()
}

func bodyOf(r *http.Response) string {
	b, _ := io.ReadAll(r.Body)
	return string(b)
}

func get(t *testing.T, h http.Handler, method, p string) *http.Response {
	t.Helper()
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(method, p, nil)
	r.Host = testHost
	h.ServeHTTP(rec, r)
	return rec.Result()
}

func newHandler(t *testing.T) http.Handler {
	t.Helper()
	return newSeeded(t, nil).h
}

func wantStatus(t *testing.T, what string, r *http.Response, code int) {
	t.Helper()
	if r.StatusCode != code {
		t.Fatalf("%s: 상태 %d, 기대 %d", what, r.StatusCode, code)
	}
}

func wantLocation(t *testing.T, what string, r *http.Response, code int, loc string) {
	t.Helper()
	wantStatus(t, what, r, code)
	if got := r.Header.Get("Location"); got != loc {
		t.Fatalf("%s: Location %q, 기대 %q", what, got, loc)
	}
}

func TestHealthz(t *testing.T) {
	h := newHandler(t)
	r := get(t, h, "GET", "/healthz")
	b, _ := io.ReadAll(r.Body)
	if r.StatusCode != 200 || string(b) != "ok" {
		t.Fatalf("%d %q", r.StatusCode, b)
	}
	if ct := r.Header.Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("content-type %q", ct)
	}
	if c := get(t, h, "GET", "/no-such-path").StatusCode; c != 404 {
		t.Fatalf("no-such-path %d", c)
	}
	if c := get(t, h, "POST", "/healthz").StatusCode; c != 405 {
		t.Fatalf("POST healthz %d", c)
	}
}

func TestIndex(t *testing.T) {
	e := newSeeded(t, nil)
	h := e.h
	r := e.do(req{method: "GET", path: "/", token: e.session()})
	b, _ := io.ReadAll(r.Body)
	page := string(b)
	if r.StatusCode != 200 {
		t.Fatalf("status %d", r.StatusCode)
	}
	if ct := r.Header.Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("content-type %q", ct)
	}
	if cc := r.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("cache-control %q", cc)
	}
	for _, want := range []string{`<html lang="ko">`, `href="/static/vendor/pico.min.css"`, `src="/static/vendor/htmx.min.js"`} {
		if !strings.Contains(page, want) {
			t.Errorf("%s 없음", want)
		}
	}
	if regexp.MustCompile(`(?s)<script[^>]*>\s*[^<\s]`).MatchString(page) {
		t.Error("script 본문이 있다")
	}
	if regexp.MustCompile(`(?i)\son[a-z]+=`).MatchString(page) {
		t.Error("on* 속성이 있다")
	}
	if regexp.MustCompile(`(?i)\s(src|href)\s*=\s*["']?https?:`).MatchString(page) {
		t.Error("외부 주소")
	}
	if strings.Contains(page, "style=") || strings.Contains(page, "<style") {
		t.Error("인라인 스타일")
	}
	if !strings.Contains(page, `<meta name="htmx-config" content='{"includeIndicatorStyles":false,"allowEval":false}'>`) {
		t.Error("htmx-config meta가 그대로 렌더되지 않았다")
	}
	if !strings.Contains(page, `action="/logout"`) || !strings.Contains(page, `href="/settings"`) {
		t.Error("nav에 로그아웃과 설정이 없다")
	}
	if c := get(t, h, "GET", "/index.html").StatusCode; c != 404 {
		t.Errorf("/index.html %d", c)
	}
}

func TestStatic(t *testing.T) {
	h := newHandler(t)
	for p, ct := range map[string]string{
		"/static/vendor/pico.min.css": "text/css; charset=utf-8",
		"/static/vendor/htmx.min.js":  "text/javascript; charset=utf-8",
		"/static/css/app.css":         "text/css; charset=utf-8",
		"/static/vendor/VERSIONS.txt": "text/plain; charset=utf-8",
	} {
		r := get(t, h, "GET", p)
		if r.StatusCode != 200 || r.Header.Get("Content-Type") != ct {
			t.Errorf("%s: %d %q", p, r.StatusCode, r.Header.Get("Content-Type"))
		}
	}
	for _, p := range []string{"/static/", "/static/css/", "/static/css", "/static/vendor/", "/static/nope.css"} {
		if c := get(t, h, "GET", p).StatusCode; c != 404 && c != 301 {
			t.Errorf("%s: %d", p, c)
		}
	}
	if c := get(t, h, "GET", "/static/css").StatusCode; c != 404 {
		t.Errorf("/static/css: %d", c)
	}
}

func TestFirstRunRedirects(t *testing.T) {
	e := newEnv(t, nil)
	wantLocation(t, "GET /", e.do(req{method: "GET", path: "/"}), 303, "/setup")
	wantLocation(t, "GET /login", e.do(req{method: "GET", path: "/login"}), 303, "/setup")
	wantLocation(t, "POST /login", e.do(req{method: "POST", path: "/login", form: url.Values{"password": {"x"}}}), 303, "/setup")
	wantLocation(t, "GET /settings", e.do(req{method: "GET", path: "/settings"}), 303, "/setup")
	wantLocation(t, "POST /logout", e.do(req{method: "POST", path: "/logout"}), 303, "/setup")
	r := e.do(req{method: "GET", path: "/api/status"})
	wantStatus(t, "api/status", r, 401)
	if b := bodyOf(r); strings.TrimSpace(b) != `{"error":"로그인이 필요하다"}` {
		t.Fatalf("본문 %q", b)
	}
	wantStatus(t, "GET /setup", e.do(req{method: "GET", path: "/setup"}), 200)
	wantStatus(t, "healthz", e.do(req{method: "GET", path: "/healthz"}), 200)
	wantStatus(t, "static", e.do(req{method: "GET", path: "/static/css/app.css"}), 200)
	for _, p := range []string{"/nope", "/accounts/1/nope", "/api/nope"} {
		wantStatus(t, p, e.do(req{method: "GET", path: p}), 404)
	}
	// 계정 화면의 경로(/accounts/...)도 등록한 경로라 첫 실행 리디렉션을 거친다(PRD 5.1절).
	for _, p := range []string{"/accounts/new", "/accounts/1", "/accounts/1/utxos", "/accounts/1/utxos/check", "/accounts/1/transactions"} {
		wantLocation(t, p, e.do(req{method: "GET", path: p}), 303, "/setup")
	}
	wantStatus(t, "api/accounts", e.do(req{method: "GET", path: "/api/accounts"}), 401)
	wantStatus(t, "api/accounts/1/utxos", e.do(req{method: "GET", path: "/api/accounts/1/utxos"}), 401)
	wantStatus(t, "POST /nope", e.do(req{method: "POST", path: "/nope", header: map[string]string{"Origin": evilOrigin}}), 404)
}

func TestSetup(t *testing.T) {
	e := newEnv(t, nil)
	post := func(p, c string) *http.Response {
		return e.do(req{method: "POST", path: "/setup", form: url.Values{"password": {p}, "password_confirm": {c}}})
	}
	for name, v := range map[string][2]string{
		"11자":   {"abcdefghijk", "abcdefghijk"},
		"불일치":   {"abcdefghijkl", "abcdefghijkm"},
		"129자":  {strings.Repeat("a", 129), strings.Repeat("a", 129)},
		"공백 포함": {"   short   ", "   short   "},
	} {
		r := post(v[0], v[1])
		b := bodyOf(r)
		if r.StatusCode != 400 || !strings.Contains(b, `<div id="form-error" role="alert">`) {
			t.Fatalf("%s: %d", name, r.StatusCode)
		}
		if strings.Contains(b, v[0]) && len(v[0]) > 12 {
			t.Fatalf("%s: 입력값이 되풀이됐다", name)
		}
	}
	if _, exists, _ := e.s.pw.Get(context.Background()); exists {
		t.Fatal("거부했는데 저장됐다")
	}
	wantLocation(t, "성공", post(testPassword, testPassword), 303, "/login")
	if r := e.do(req{method: "GET", path: "/login"}); r.StatusCode != 200 {
		t.Fatalf("GET /login %d", r.StatusCode)
	}
	hash1, _, _ := e.s.pw.Get(context.Background())
	wantLocation(t, "GET /setup", e.do(req{method: "GET", path: "/setup"}), 303, "/login")
	wantLocation(t, "POST /setup 재시도", post("another-password-1", "another-password-1"), 303, "/login")
	if hash2, _, _ := e.s.pw.Get(context.Background()); hash1 != hash2 {
		t.Fatal("이미 있는데 비밀번호가 바뀌었다")
	}
}

func cookieOf(r *http.Response) *http.Cookie {
	for _, c := range r.Cookies() {
		if c.Name == "watchdog_session_testnet4" {
			return c
		}
	}
	return nil
}

func TestLogin(t *testing.T) {
	e := newSeeded(t, nil)
	r := e.do(req{method: "POST", path: "/login", form: url.Values{"password": {"wrong-password-1"}}})
	b := bodyOf(r)
	if r.StatusCode != 401 || !strings.Contains(b, `<div id="form-error" role="alert">비밀번호가 맞지 않다</div>`) {
		t.Fatalf("틀린 비밀번호: %d", r.StatusCode)
	}
	if cookieOf(r) != nil {
		t.Fatal("실패에 쿠키가 붙었다")
	}
	r = e.do(req{method: "POST", path: "/login", form: url.Values{"password": {testPassword}}})
	wantLocation(t, "로그인", r, 303, "/")
	raw := r.Header.Get("Set-Cookie")
	for _, want := range []string{"watchdog_session_testnet4=", "Path=/", "HttpOnly", "SameSite=Strict", "Max-Age=1209600", "Secure"} {
		if !strings.Contains(raw, want) {
			t.Errorf("Set-Cookie에 %q 없음: %s", want, raw)
		}
	}
	c := cookieOf(r)
	wantStatus(t, "쿠키로 GET /", e.do(req{method: "GET", path: "/", token: c.Value}), 200)

	// 128자 초과는 해시하지 않고 401
	r = e.do(req{method: "POST", path: "/login", form: url.Values{"password": {strings.Repeat("a", 129)}}})
	wantStatus(t, "129자", r, 401)
}

func TestCookieSecureOff(t *testing.T) {
	e := newSeeded(t, func(o *Options) { o.CookieSecure = false })
	r := e.do(req{method: "POST", path: "/login", form: url.Values{"password": {testPassword}}})
	wantStatus(t, "로그인", r, 303)
	raw := r.Header.Get("Set-Cookie")
	if strings.Contains(raw, "Secure") || !strings.Contains(raw, "HttpOnly") {
		t.Fatalf("Set-Cookie %s", raw)
	}
}

func TestLoginRateLimit(t *testing.T) {
	e := newSeeded(t, nil)
	for i := 0; i < 5; i++ {
		e.s.limiter.Fail(time.Now())
	}
	r := e.do(req{method: "POST", path: "/login", form: url.Values{"password": {testPassword}}})
	wantStatus(t, "대기 중", r, 429)
	if ra := r.Header.Get("Retry-After"); ra != "1" {
		t.Fatalf("Retry-After %q", ra)
	}
	if !strings.Contains(bodyOf(r), "잠시 뒤 다시 시도한다") {
		t.Fatal("문구 없음")
	}
	time.Sleep(1100 * time.Millisecond)
	wantStatus(t, "대기 뒤", e.do(req{method: "POST", path: "/login", form: url.Values{"password": {testPassword}}}), 303)
	if _, ok := e.s.limiter.Check(time.Now()); !ok {
		t.Fatal("성공했는데 대기가 남았다")
	}
}

func TestNoSession(t *testing.T) {
	e := newSeeded(t, nil)
	wantLocation(t, "GET /settings", e.do(req{method: "GET", path: "/settings"}), 303, "/login")
	wantLocation(t, "GET /", e.do(req{method: "GET", path: "/"}), 303, "/login")
	r := e.do(req{method: "GET", path: "/api/status"})
	wantStatus(t, "api", r, 401)
	if ct := r.Header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("content-type %q", ct)
	}
	if strings.TrimSpace(bodyOf(r)) != `{"error":"로그인이 필요하다"}` {
		t.Fatal("본문")
	}
	r = e.do(req{method: "GET", path: "/settings", header: map[string]string{"HX-Request": "true"}})
	wantStatus(t, "htmx", r, 401)
	if r.Header.Get("HX-Redirect") != "/login" {
		t.Fatal("HX-Redirect 없음")
	}
	// 무효한 토큰
	wantLocation(t, "무효", e.do(req{method: "GET", path: "/", token: strings.Repeat("A", 43)}), 303, "/login")
	// 세션 없는 POST는 본문을 읽기 전에 응답한다
	wantLocation(t, "POST 세션 없음", e.do(req{method: "POST", path: "/settings/password", body: strings.Repeat("x", 2<<20)}), 303, "/login")
	wantLocation(t, "POST /logout", e.do(req{method: "POST", path: "/logout"}), 303, "/login")
}

func TestCrossOrigin(t *testing.T) {
	e := newSeeded(t, nil)
	tok := e.session()
	for name, h := range map[string]map[string]string{
		"Origin":         {"Origin": evilOrigin},
		"Sec-Fetch-Site": {"Sec-Fetch-Site": "cross-site"},
	} {
		r := e.do(req{method: "POST", path: "/settings/password", token: tok, header: h})
		wantStatus(t, name, r, 403)
		if r.Header.Get("Cache-Control") != "no-store" || r.Header.Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s: 403에 헤더가 없다", name)
		}
	}
	r := e.do(req{method: "POST", path: "/settings/password", token: tok,
		header: map[string]string{"Origin": sameOrigin, "Sec-Fetch-Site": "same-origin"}})
	wantStatus(t, "같은 출처", r, 400)
	if !strings.Contains(bodyOf(r), `id="form-error"`) {
		t.Fatal("form-error 없음")
	}
	// 출처 헤더가 없는 요청도 받는다
	wantStatus(t, "헤더 없음", e.do(req{method: "POST", path: "/settings/password", token: tok}), 400)
	wantStatus(t, "교차 출처 /login", e.do(req{method: "POST", path: "/login", header: map[string]string{"Origin": evilOrigin}}), 403)

	e2 := newSeeded(t, func(o *Options) { o.TrustedOrigins = []string{trustedOrigin} })
	wantStatus(t, "신뢰 출처", e2.do(req{method: "POST", path: "/settings/password", token: e2.session(),
		header: map[string]string{"Origin": trustedOrigin}}), 400)
	if _, err := newServer(Options{DB: e.s.opts.DB, SchemaVersion: "1", Network: "testnet4", TrustedOrigins: []string{"not an origin"}}); err == nil {
		t.Error("잘못된 신뢰 출처를 받았다")
	}
}

func TestBodyLimit(t *testing.T) {
	e := newSeeded(t, nil)
	big := strings.Repeat("a", 17<<10)
	wantStatus(t, "login CL", e.do(req{method: "POST", path: "/login", body: "password=" + big}), 413)
	tok := e.session()
	huge := "new_password=" + strings.Repeat("a", 1<<20+10)
	wantStatus(t, "settings CL", e.do(req{method: "POST", path: "/settings/password", token: tok, body: huge}), 413)

	// Content-Length 없이(chunked) 보낸다
	for _, c := range []struct {
		path, body, tok string
	}{{"/login", "password=" + big, ""}, {"/settings/password", huge, tok}} {
		r := httptest.NewRequest("POST", c.path, io.NopCloser(strings.NewReader(c.body)))
		r.Host = testHost
		r.ContentLength = -1
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if c.tok != "" {
			r.AddCookie(&http.Cookie{Name: "watchdog_session_testnet4", Value: c.tok})
		}
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		if rec.Code != 413 {
			t.Fatalf("%s chunked: %d", c.path, rec.Code)
		}
		if rec.Header().Get("Content-Security-Policy") == "" {
			t.Fatalf("%s: 413에 보안 헤더가 없다", c.path)
		}
	}
	// 상한 안의 본문은 413이 아니다
	wantStatus(t, "작은 본문", e.do(req{method: "POST", path: "/login", form: url.Values{"password": {"x"}}}), 401)
}

func TestSecurityHeaders(t *testing.T) {
	e := newSeeded(t, nil)
	tok := e.session()
	want := map[string]string{
		"Content-Security-Policy": "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; connect-src 'self'; worker-src 'self'; manifest-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'",
		"X-Frame-Options":         "DENY",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
		"Permissions-Policy":      "camera=(self), microphone=(), geolocation=(), usb=(), hid=(), serial=()",
	}
	for _, q := range []req{
		{method: "GET", path: "/", token: tok}, {method: "GET", path: "/api/status", token: tok},
		{method: "GET", path: "/settings", token: tok}, {method: "GET", path: "/login"}, {method: "GET", path: "/setup"},
		{method: "GET", path: "/healthz"}, {method: "GET", path: "/static/css/app.css"}, {method: "GET", path: "/nope"},
		{method: "GET", path: "/settings"}, {method: "GET", path: "/api/status"}, {method: "POST", path: "/logout"},
	} {
		r := e.do(q)
		for k, v := range want {
			if got := r.Header.Get(k); got != v {
				t.Errorf("%s %s: %s = %q", q.method, q.path, k, got)
			}
		}
		html := q.path == "/" || q.path == "/settings" || q.path == "/login" || q.path == "/setup"
		if (html || strings.HasPrefix(q.path, "/api/")) && r.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s: Cache-Control %q", q.method, q.path, r.Header.Get("Cache-Control"))
		}
	}
}

func TestAPIStatus(t *testing.T) {
	e := newSeeded(t, func(o *Options) { o.ScanBatchBlocks = 10; o.ScanBatchPauseMs = 200; o.SyncIntervalSec = 10 })
	r := e.do(req{method: "GET", path: "/api/status", token: e.session()})
	wantStatus(t, "status", r, 200)
	if ct := r.Header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("content-type %q", ct)
	}
	var v struct {
		Network       string `json:"network"`
		AppVersion    string `json:"app_version"`
		SchemaVersion int    `json:"schema_version"`
		Config        struct {
			Blocks int  `json:"scan_batch_blocks"`
			Pause  int  `json:"scan_batch_pause_ms"`
			Sync   int  `json:"sync_interval_sec"`
			Secure bool `json:"cookie_secure"`
		} `json:"config"`
		Node struct {
			Configured *bool `json:"configured"`
		} `json:"node"`
	}
	if err := json.Unmarshal([]byte(bodyOf(r)), &v); err != nil {
		t.Fatal(err)
	}
	if v.Network != "testnet4" || v.AppVersion != "test-1" || v.SchemaVersion != 1 ||
		v.Config.Blocks != 10 || v.Config.Pause != 200 || v.Config.Sync != 10 || !v.Config.Secure ||
		v.Node.Configured == nil || *v.Node.Configured {
		t.Fatalf("%+v", v)
	}
}

func TestChangePasswordAndLogout(t *testing.T) {
	e := newSeeded(t, nil)
	old := e.session()
	other := e.session()
	const newPass = "acceptance-pass-0002"
	form := func(cur, n, c string) url.Values {
		return url.Values{"current_password": {cur}, "new_password": {n}, "new_password_confirm": {c}}
	}
	// 입력 오류는 해시 전에 400
	r := e.do(req{method: "POST", path: "/settings/password", token: old, form: form(testPassword, newPass, "다른 값")})
	wantStatus(t, "불일치", r, 400)
	r = e.do(req{method: "POST", path: "/settings/password", token: old, form: form(testPassword, "short", "short")})
	wantStatus(t, "짧음", r, 400)
	r = e.do(req{method: "POST", path: "/settings/password", token: old, form: form("", newPass, newPass)})
	wantStatus(t, "현재 비밀번호 빔", r, 400)
	r = e.do(req{method: "POST", path: "/settings/password", token: old, form: form("wrong-password-1", newPass, newPass)})
	wantStatus(t, "틀린 현재 비밀번호", r, 400)
	if b := bodyOf(r); !strings.Contains(b, `id="form-error"`) || strings.Contains(b, newPass) || strings.Contains(b, "wrong-password-1") {
		t.Fatal("오류 화면")
	}
	wantStatus(t, "여전히 유효", e.do(req{method: "GET", path: "/", token: old}), 200)

	r = e.do(req{method: "POST", path: "/settings/password", token: old, form: form(testPassword, newPass, newPass)})
	wantLocation(t, "바꾸기", r, 303, "/settings")
	c := cookieOf(r)
	if c == nil || c.Value == old || !c.Secure || !c.HttpOnly || c.MaxAge != 1209600 {
		t.Fatalf("새 쿠키 %+v", c)
	}
	wantLocation(t, "옛 쿠키", e.do(req{method: "GET", path: "/", token: old}), 303, "/login")
	wantLocation(t, "다른 기기", e.do(req{method: "GET", path: "/", token: other}), 303, "/login")
	wantStatus(t, "새 쿠키", e.do(req{method: "GET", path: "/", token: c.Value}), 200)
	wantStatus(t, "옛 비밀번호", e.do(req{method: "POST", path: "/login", form: url.Values{"password": {testPassword}}}), 401)
	wantLocation(t, "새 비밀번호", e.do(req{method: "POST", path: "/login", form: url.Values{"password": {newPass}}}), 303, "/")

	// 로그아웃
	r = e.do(req{method: "POST", path: "/logout", token: c.Value})
	wantLocation(t, "로그아웃", r, 303, "/login")
	lc := cookieOf(r)
	raw := r.Header.Get("Set-Cookie")
	if lc == nil || lc.MaxAge != -1 || !strings.Contains(raw, "Max-Age=0") || !strings.Contains(raw, "Path=/") ||
		!strings.Contains(raw, "HttpOnly") || !strings.Contains(raw, "SameSite=Strict") || !strings.Contains(raw, "Secure") {
		t.Fatalf("지우는 쿠키 %s", raw)
	}
	wantLocation(t, "로그아웃 뒤", e.do(req{method: "GET", path: "/", token: c.Value}), 303, "/login")
}

func TestNoSecretsInResponsesOrLogs(t *testing.T) {
	var buf strings.Builder
	e := newSeeded(t, func(o *Options) {
		o.Log = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	tok := e.session()
	e.do(req{method: "POST", path: "/login", form: url.Values{"password": {"secret-value-xyz-123"}}})
	e.do(req{method: "GET", path: "/settings?token=abc", token: tok})
	if out := buf.String(); strings.Contains(out, "secret-value-xyz") || strings.Contains(out, tok) || strings.Contains(out, "token=abc") {
		t.Fatalf("로그에 비밀이 남았다: %s", out)
	}
	if !strings.Contains(buf.String(), "/settings") {
		t.Fatal("요청 로그가 없다")
	}
}

func TestSessionCleanup(t *testing.T) {
	e := newSeeded(t, nil)
	db := e.s.opts.DB
	if _, err := db.Exec(`INSERT INTO sessions (token_hash, created_at, expires_at) VALUES ('old', '2000-01-01T00:00:00Z', '2000-01-02T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { SessionCleanup(ctx, db, nil2()); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var n int
		db.QueryRow(`SELECT count(*) FROM sessions WHERE token_hash = 'old'`).Scan(&n)
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("만료 행이 안 지워졌다")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
}

func nil2() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestOversizeBeforeRateLimit(t *testing.T) {
	e := newSeeded(t, nil)
	for i := 0; i < 5; i++ {
		e.s.limiter.Fail(time.Now())
	}
	wantStatus(t, "대기 중 큰 본문", e.do(req{method: "POST", path: "/login", body: "password=" + strings.Repeat("a", 17<<10)}), 413)
	wantStatus(t, "대기 중 작은 본문", e.do(req{method: "POST", path: "/login", form: url.Values{"password": {"x"}}}), 429)
}

func TestAPIUnregisteredNoStore(t *testing.T) {
	e := newSeeded(t, nil)
	for _, q := range []req{
		{method: "GET", path: "/api/nope"}, {method: "POST", path: "/api/status"}, {method: "GET", path: "/api/nope", token: e.session()},
	} {
		r := e.do(q)
		if r.StatusCode != 404 && r.StatusCode != 405 {
			t.Fatalf("%s %s: %d", q.method, q.path, r.StatusCode)
		}
		if r.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s: Cache-Control %q", q.method, q.path, r.Header.Get("Cache-Control"))
		}
	}
	if c := e.do(req{method: "GET", path: "/nope"}).StatusCode; c != 404 {
		t.Fatalf("/nope %d", c)
	}
}

func TestBadFormEncoding(t *testing.T) {
	e := newSeeded(t, nil)
	badBody := "password=%zz&x=secret-leftover"
	for _, c := range []struct {
		path  string
		token string
	}{{"/login", ""}, {"/settings/password", e.session()}} {
		r := e.do(req{method: "POST", path: c.path, token: c.token, body: badBody})
		b := bodyOf(r)
		if r.StatusCode != 400 || !strings.Contains(b, `<div id="form-error" role="alert">`) || strings.Contains(b, "secret-leftover") {
			t.Fatalf("%s: %d", c.path, r.StatusCode)
		}
	}
	e2 := newEnv(t, nil)
	r := e2.do(req{method: "POST", path: "/setup", body: badBody})
	if r.StatusCode != 400 || !strings.Contains(bodyOf(r), `id="form-error"`) {
		t.Fatalf("/setup: %d", r.StatusCode)
	}
}

// doHost는 Host만 바꿔 보낸다.
func (e *env) doHost(method, path, host string) *http.Response {
	e.t.Helper()
	return e.do(req{method: method, path: path, host: host})
}
