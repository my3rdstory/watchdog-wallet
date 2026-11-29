package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// 7.5절 AUTH 표: 로그인과 보안 기본 설정.
//
// 출력 규칙: 앱 비밀번호, 세션 토큰(쿠키 값), Set-Cookie 원문, 응답 본문 원문을
// 실패 문구에 찍지 않는다. 상태 코드, Location, HX-Redirect, 헤더 이름, 속성 이름만 쓴다.

const newAppPassword = "acceptance-pass-0002"

func init() {
	register(Test{"AT-AUTH-01", "AUTH", "새 인스턴스에서 GET /, GET /setup, GET /api/status", atAuth01})
	register(Test{"AT-AUTH-02", "AUTH", "POST /setup에 11자 비밀번호, 서로 다른 두 값, 그다음 올바른 값(-password)", atAuth02})
	register(Test{"AT-AUTH-03", "AUTH", "틀린 비밀번호와 맞는 비밀번호로 POST /login", atAuth03})
	register(Test{"AT-AUTH-04", "AUTH", "세션 쿠키로, 그리고 쿠키 없이 보호된 경로를 연다", atAuth04})
	register(Test{"AT-AUTH-05", "AUTH", "세션 쿠키를 붙여 본문 없는 POST /settings/password를 세 가지 헤더로 보낸다", atAuth05})
	register(Test{"AT-AUTH-06", "AUTH", "로그인한 HTML 응답과 /api/status(AUTH 영역의 최소 꼴)의 헤더", atAuth06})
	register(Test{"AT-AUTH-07", "AUTH", "POST /login에 17KiB 본문, 세션을 붙여 POST /settings/password에 1MiB를 넘는 본문", atAuth07})
	register(Test{"AT-AUTH-08", "AUTH", "비밀번호 바꾸기: 틀린 현재 비밀번호, 그다음 올바른 값으로 새 비밀번호 acceptance-pass-0002", atAuth08})
	register(Test{"AT-AUTH-09", "AUTH", "POST /logout 뒤 같은 쿠키로 GET /", atAuth09})
	register(Test{"AT-AUTH-10", "AUTH", "틀린 비밀번호로 POST /login을 다섯 번, 곧바로 여섯 번째. 1.5초 기다린 뒤 맞는 비밀번호로 로그인", atAuth10})
}

func connFail(err error) Result { return Fail("%s", describeNetErr(err)) }

// describeNetErr는 오류를 실패 문구용으로 줄인다. net/http와 http.ReadResponse의 오류 문자열에는
// 서버가 보낸 줄 원문(Set-Cookie의 세션 토큰 등)이 들어갈 수 있으므로, 연결 단계(dial)의 오류만
// 그대로 쓰고 나머지는 원문 없는 고정 문구나 오류 종류만 쓴다.
func describeNetErr(err error) string {
	var op *net.OpError
	if errors.As(err, &op) {
		if op.Op == "dial" {
			return fmt.Sprintf("앱에 연결하지 못했다: %v", err)
		}
		return fmt.Sprintf("앱과 통신하지 못했다(%s 오류)", op.Op)
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "앱 응답을 기다리다 시간이 지났다"
	}
	return "앱 응답을 해석하지 못했다"
}

// ---- Env 도우미 ----

// keepCookie는 fn을 돌리고 HTTPClient가 들고 있는 지금 세션 쿠키를 원래대로 되돌린다.
// 확인용 요청의 응답(Max-Age=0 등)이 지금 세션 상태를 바꾸지 않게 한다.
func (e *Env) keepCookie(fn func() (*Response, error)) (*Response, error) {
	cur := e.HTTP.Cookie()
	defer e.HTTP.SetCookie(cur)
	return fn()
}

// withCookie는 쿠키 값 v를 Cookie 헤더로 명시해 요청한다. 지금 세션은 바뀌지 않는다.
func (e *Env) withCookie(method, path, v string, form url.Values, extra map[string]string) (*Response, error) {
	return e.keepCookie(func() (*Response, error) {
		h := map[string]string{"Cookie": SessionCookieName + "=" + v}
		var body *strings.Reader
		if form != nil {
			h["Content-Type"] = "application/x-www-form-urlencoded"
			body = strings.NewReader(form.Encode())
		}
		for k, x := range extra {
			h[k] = x
		}
		if body == nil {
			return e.HTTP.Do(method, path, nil, h, false)
		}
		return e.HTTP.Do(method, path, body, h, false)
	})
}

// noCookie는 쿠키 없이 요청한다. 지금 세션은 바뀌지 않는다.
func (e *Env) noCookie(method, path string, extra map[string]string) (*Response, error) {
	return e.keepCookie(func() (*Response, error) {
		return e.HTTP.Do(method, path, nil, extra, false)
	})
}

// postLogin은 쿠키 없이 POST /login을 보낸다. 지금 세션은 바뀌지 않는다.
func (e *Env) postLogin(password string) (*Response, error) {
	return e.keepCookie(func() (*Response, error) {
		return e.HTTP.PostFormNoCookie("/login", url.Values{"password": {password}})
	})
}

// loginResult는 로그인 응답이 303 /와 세션 쿠키인지 판정한다. 맞으면 쿠키 값을 돌려준다.
func loginResult(r *Response) (string, string) {
	var bad []string
	if r.Status != 303 {
		bad = append(bad, fmt.Sprintf("상태가 %d, 303을 기대함", r.Status))
	} else if r.Location() != "/" {
		bad = append(bad, fmt.Sprintf("Location이 %q, \"/\"를 기대함", r.Location()))
	}
	v, _ := parseSessionCookie(r.SetCookies())
	if v == "" {
		bad = append(bad, "Set-Cookie에 값이 있는 "+SessionCookieName+"이 없다")
	}
	if len(bad) > 0 {
		return "", strings.Join(bad, ", ")
	}
	return v, ""
}

// Login은 지금 앱 비밀번호로 POST /login을 보내 303 /와 세션 쿠키를 확인하고,
// 그 쿠키를 지금 세션으로 든다. 뒤 영역의 테스트가 쓴다.
func (e *Env) Login() error {
	r, err := e.postLogin(e.AppPassword)
	if err != nil {
		return errors.New(describeNetErr(err))
	}
	v, msg := loginResult(r)
	if msg != "" {
		return fmt.Errorf("로그인: %s", msg)
	}
	e.HTTP.SetCookie(v)
	return nil
}

// pickDistinct는 base가 avoid 어디에도 같지 않도록 고른 값이다.
func pickDistinct(base string, avoid ...string) string {
	v := base
	for i := 0; ; i++ {
		clash := false
		for _, a := range avoid {
			if v == a {
				clash = true
			}
		}
		if !clash {
			return v
		}
		v = fmt.Sprintf("%s-%d", base, i)
	}
}

// wrongPassword는 12자 이상이고 앱 비밀번호와 새 비밀번호와 다른 시험용 틀린 비밀번호다.
func wrongPassword(e *Env) string {
	return pickDistinct("acceptance-wrong-pw-9999", e.Cfg.Password, e.AppPassword, newAppPassword)
}

func originOf(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	if u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("출처를 계산하지 못했다")
	}
	return u.Scheme + "://" + u.Host, nil
}

// ---- AT-AUTH-01 ----

func atAuth01(e *Env) Result {
	var bad []string
	r, err := e.noCookie("GET", "/", nil)
	if err != nil {
		return connFail(err)
	}
	if r.Status != 303 || r.Location() != "/setup" {
		bad = append(bad, fmt.Sprintf("GET / 가 %d(Location %q), 303 /setup을 기대함", r.Status, r.Location()))
	}
	r, err = e.noCookie("GET", "/setup", nil)
	if err != nil {
		return connFail(err)
	}
	if r.Status != 200 {
		bad = append(bad, fmt.Sprintf("GET /setup 상태가 %d, 200을 기대함", r.Status))
	}
	r, err = e.noCookie("GET", "/api/status", nil)
	if err != nil {
		return connFail(err)
	}
	if r.Status != 401 {
		bad = append(bad, fmt.Sprintf("GET /api/status 상태가 %d, 401을 기대함", r.Status))
	}
	return failIf(bad)
}

func failIf(bad []string) Result {
	if len(bad) > 0 {
		return Fail("%s", strings.Join(bad, "; "))
	}
	return Pass()
}

// ---- AT-AUTH-02 ----

func postSetup(e *Env, pw, confirm string) (*Response, error) {
	return e.keepCookie(func() (*Response, error) {
		return e.HTTP.PostFormNoCookie("/setup", url.Values{"password": {pw}, "password_confirm": {confirm}})
	})
}

func atAuth02(e *Env) Result {
	if e.AppPassword == newAppPassword {
		return Fail("-password가 AT-AUTH-08이 바꿀 새 비밀번호와 같아 AT-AUTH-08을 판정할 수 없다. 다른 값을 쓴다")
	}
	var bad []string
	if n := len([]rune(strings.TrimSpace(e.AppPassword))); n < 12 || n > 128 {
		bad = append(bad, "-password의 길이가 12자 이상 128자 이하가 아니다")
	}

	// (a) 11자
	short := strings.Repeat("a", 11)
	r, err := postSetup(e, short, short)
	if err != nil {
		return connFail(err)
	}
	if r.Status != 400 {
		bad = append(bad, fmt.Sprintf("(a) 11자 비밀번호 POST /setup 상태가 %d, 400을 기대함", r.Status))
	} else if !hasElemID(r.Text(), "form-error") {
		bad = append(bad, `(a) 400 응답에 id="form-error" 요소가 없다`)
	}

	// (b) 서로 다른 두 값
	r, err = postSetup(e, "acceptance-mismatch-1", "acceptance-mismatch-2")
	if err != nil {
		return connFail(err)
	}
	if r.Status != 400 {
		bad = append(bad, fmt.Sprintf("(b) 서로 다른 두 값 POST /setup 상태가 %d, 400을 기대함", r.Status))
	} else if !hasElemID(r.Text(), "form-error") {
		bad = append(bad, `(b) 400 응답에 id="form-error" 요소가 없다`)
	}

	// (c) 올바른 값
	r, err = postSetup(e, e.AppPassword, e.AppPassword)
	if err != nil {
		return connFail(err)
	}
	if r.Status != 303 || r.Location() != "/login" {
		bad = append(bad, fmt.Sprintf("(c) 올바른 값 POST /setup이 %d(Location %q), 303 /login을 기대함", r.Status, r.Location()))
		return failIf(bad) // 뒤 판정이 이 결과에 기댄다
	}

	// (d)
	r, err = e.noCookie("GET", "/setup", nil)
	if err != nil {
		return connFail(err)
	}
	if r.Status != 303 || r.Location() != "/login" {
		bad = append(bad, fmt.Sprintf("(d) 설정 뒤 GET /setup이 %d(Location %q), 303 /login을 기대함", r.Status, r.Location()))
	}

	// (e) 다른 비밀번호로 다시 POST /setup
	other := pickDistinct("acceptance-other-pass-77", e.AppPassword, newAppPassword)
	r, err = postSetup(e, other, other)
	if err != nil {
		return connFail(err)
	}
	if r.Status != 303 || r.Location() != "/login" {
		bad = append(bad, fmt.Sprintf("(e) 다른 비밀번호 POST /setup이 %d(Location %q), 303 /login을 기대함", r.Status, r.Location()))
	}

	// (f) 옛 비밀번호로 로그인되어야 한다
	r, err = e.postLogin(e.AppPassword)
	if err != nil {
		return connFail(err)
	}
	if _, msg := loginResult(r); msg != "" {
		bad = append(bad, "(f) 첫 비밀번호로 로그인이 안 된다(비밀번호가 바뀐 듯하다): "+msg)
	}
	return failIf(bad)
}

// ---- AT-AUTH-03 ----

// parseSessionCookie는 Set-Cookie 원문 목록에서 이름이 SessionCookieName인 줄을 직접 읽어
// 값과, 빠지거나 틀린 속성의 이름 목록을 돌려준다. 속성 이름은 대소문자를 무시한다.
// 그 이름의 줄이 없으면 값은 빈 문자열이고 problems에 그 사실이 담긴다.
func parseSessionCookie(raws []string) (value string, problems []string) {
	// 같은 이름의 줄이 여럿이면 마지막 줄로 판정한다(RFC 6265: 뒤의 줄이 앞의 줄을 덮어쓴다).
	var parts []string
	for _, raw := range raws {
		ps := strings.Split(raw, ";")
		name, _, ok := strings.Cut(strings.TrimSpace(ps[0]), "=")
		if ok && strings.TrimSpace(name) == SessionCookieName {
			parts = ps
		}
	}
	if parts == nil {
		return "", []string{"Set-Cookie에 " + SessionCookieName + " 줄"}
	}
	_, val, _ := strings.Cut(strings.TrimSpace(parts[0]), "=")
	value = strings.TrimSpace(val)
	attrs := map[string]string{}
	for _, p := range parts[1:] {
		k, v, _ := strings.Cut(strings.TrimSpace(p), "=")
		attrs[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v) // 겹치면 마지막 값
	}
	if value == "" {
		problems = append(problems, "값")
	}
	if _, ok := attrs["httponly"]; !ok {
		problems = append(problems, "HttpOnly")
	}
	if _, ok := attrs["secure"]; !ok {
		problems = append(problems, "Secure")
	}
	if v, ok := attrs["samesite"]; !ok || !strings.EqualFold(v, "Strict") {
		problems = append(problems, "SameSite=Strict")
	}
	if v, ok := attrs["path"]; !ok || v != "/" {
		problems = append(problems, "Path=/")
	}
	if v, ok := attrs["max-age"]; !ok || v != "1209600" {
		problems = append(problems, "Max-Age=1209600")
	}
	return value, problems
}

func atAuth03(e *Env) Result {
	var bad []string
	r, err := e.postLogin(wrongPassword(e))
	if err != nil {
		return connFail(err)
	}
	if r.Status != 401 {
		bad = append(bad, fmt.Sprintf("틀린 비밀번호 POST /login 상태가 %d, 401을 기대함", r.Status))
	}
	r, err = e.postLogin(e.AppPassword)
	if err != nil {
		return connFail(err)
	}
	if r.Status != 303 {
		bad = append(bad, fmt.Sprintf("맞는 비밀번호 POST /login 상태가 %d, 303을 기대함", r.Status))
	} else if r.Location() != "/" {
		bad = append(bad, fmt.Sprintf("맞는 비밀번호 로그인 Location이 %q, \"/\"를 기대함", r.Location()))
	}
	v, problems := parseSessionCookie(r.SetCookies())
	if len(problems) > 0 {
		bad = append(bad, "세션 쿠키에서 빠지거나 틀린 것: "+strings.Join(problems, ", "))
	}
	if v != "" {
		e.HTTP.SetCookie(v)
	}
	return failIf(bad)
}

// ---- AT-AUTH-04 ----

func atAuth04(e *Env) Result {
	var bad []string
	if e.HTTP.Cookie() == "" {
		return Fail("지금 세션 쿠키가 없다(AT-AUTH-03이 로그인하지 못했다)")
	}
	r, err := e.HTTP.Get("/")
	if err != nil {
		return connFail(err)
	}
	if r.Status != 200 {
		bad = append(bad, fmt.Sprintf("세션 쿠키로 GET / 상태가 %d, 200을 기대함", r.Status))
	}

	r, err = e.noCookie("GET", "/settings", nil)
	if err != nil {
		return connFail(err)
	}
	if r.Status != 303 || r.Location() != "/login" {
		bad = append(bad, fmt.Sprintf("쿠키 없이 GET /settings가 %d(Location %q), 303 /login을 기대함", r.Status, r.Location()))
	}

	r, err = e.noCookie("GET", "/api/status", nil)
	if err != nil {
		return connFail(err)
	}
	if msg := judgeAPIUnauthorized(r.Status, r.Header.Get("Content-Type"), r.Body); msg != "" {
		bad = append(bad, "쿠키 없이 GET /api/status: "+msg)
	}

	r, err = e.noCookie("GET", "/settings", map[string]string{"HX-Request": "true"})
	if err != nil {
		return connFail(err)
	}
	if r.Status != 401 || r.Header.Get("HX-Redirect") != "/login" {
		bad = append(bad, fmt.Sprintf("HX-Request GET /settings가 %d(HX-Redirect %q), 401과 /login을 기대함", r.Status, r.Header.Get("HX-Redirect")))
	}
	return failIf(bad)
}

// judgeAPIUnauthorized는 /api/ 로그인 필요 응답(5.1절)을 판정한다. 통과면 빈 문자열.
func judgeAPIUnauthorized(status int, contentType string, body []byte) string {
	var bad []string
	if status != 401 {
		bad = append(bad, fmt.Sprintf("상태가 %d, 401을 기대함", status))
	}
	if mt := mediaType(contentType); mt != "application/json" {
		bad = append(bad, fmt.Sprintf("Content-Type이 %q, application/json을 기대함", contentType))
	}
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil || obj == nil {
		bad = append(bad, "본문이 JSON 객체가 아니다")
	} else if s, ok := obj["error"].(string); !ok || s != "로그인이 필요하다" {
		bad = append(bad, `"error"가 "로그인이 필요하다"가 아니다`)
	}
	return strings.Join(bad, ", ")
}

// ---- AT-AUTH-05 ----

func atAuth05(e *Env) Result {
	if e.HTTP.Cookie() == "" {
		return Fail("지금 세션 쿠키가 없다")
	}
	origin, err := originOf(e.Cfg.URL)
	if err != nil {
		return Fail("-url에서 출처를 계산하지 못했다: %v", err)
	}
	cases := []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"Origin: https://evil.example", map[string]string{"Origin": "https://evil.example"}, 403},
		{"Sec-Fetch-Site: cross-site", map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{"Origin: <-url의 출처>와 Sec-Fetch-Site: same-origin", map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"}, 400},
	}
	var bad []string
	for _, c := range cases {
		h := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
		for k, v := range c.headers {
			h[k] = v
		}
		r, err := e.keepCookie(func() (*Response, error) {
			return e.HTTP.Do("POST", "/settings/password", nil, h, true)
		})
		if err != nil {
			return connFail(err)
		}
		if r.Status != c.want {
			bad = append(bad, fmt.Sprintf("%s: 상태가 %d, %d를 기대함", c.name, r.Status, c.want))
		}
	}
	return failIf(bad)
}

// ---- AT-AUTH-06 ----

var securityHeaders = []string{"Content-Security-Policy", "X-Frame-Options", "X-Content-Type-Options", "Referrer-Policy", "Permissions-Policy"}

// missingCSPDirectives는 CSP를 ";"로 나눈 지시문(공백 정규화) 가운데 want에 없는 것을 돌려준다.
func missingCSPDirectives(csp string, want ...string) []string {
	have := map[string]bool{}
	for _, d := range strings.Split(csp, ";") {
		have[strings.Join(strings.Fields(d), " ")] = true
	}
	var missing []string
	for _, w := range want {
		if !have[strings.Join(strings.Fields(w), " ")] {
			missing = append(missing, w)
		}
	}
	return missing
}

// judgeSecurityHeaders는 6.2.6절 다섯 헤더와 Cache-Control: no-store를 판정한다.
func judgeSecurityHeaders(h http.Header) []string {
	var bad []string
	for _, name := range securityHeaders {
		if strings.TrimSpace(h.Get(name)) == "" {
			bad = append(bad, name+" 헤더가 없다")
		}
	}
	if csp := h.Get("Content-Security-Policy"); strings.TrimSpace(csp) != "" {
		for _, m := range missingCSPDirectives(csp, "default-src 'self'", "frame-ancestors 'none'") {
			bad = append(bad, "CSP에 "+m+" 지시문이 없다")
		}
	}
	cc := h.Values("Cache-Control")
	if len(cc) != 1 || strings.ToLower(strings.TrimSpace(cc[0])) != "no-store" {
		bad = append(bad, fmt.Sprintf("Cache-Control이 %q, no-store 하나를 기대함", strings.Join(cc, " | ")))
	}
	return bad
}

// judgeStatusJSON은 /api/status 본문의 network와 node.configured를 판정한다.
func judgeStatusJSON(body []byte) []string {
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil || obj == nil {
		return []string{"본문이 JSON 객체가 아니다"}
	}
	var bad []string
	if n, ok := obj["network"].(string); !ok || n != "regtest" {
		bad = append(bad, `"network"가 "regtest"가 아니다`)
	}
	node, ok := obj["node"].(map[string]any)
	if !ok {
		bad = append(bad, `"node" 객체가 없다`)
	} else if c, ok := node["configured"].(bool); !ok || c {
		bad = append(bad, `"node.configured"가 JSON 불리언 false가 아니다`)
	}
	return bad
}

func atAuth06(e *Env) Result {
	if e.HTTP.Cookie() == "" {
		return Fail("지금 세션 쿠키가 없다")
	}
	var bad []string
	r, err := e.HTTP.Get("/")
	if err != nil {
		return connFail(err)
	}
	if r.Status != 200 || mediaType(r.Header.Get("Content-Type")) != "text/html" {
		bad = append(bad, fmt.Sprintf("GET / 가 %d(Content-Type %q), 200 text/html을 기대함", r.Status, r.Header.Get("Content-Type")))
	}
	for _, m := range judgeSecurityHeaders(r.Header) {
		bad = append(bad, "GET /: "+m)
	}
	r, err = e.HTTP.Get("/api/status")
	if err != nil {
		return connFail(err)
	}
	if r.Status != 200 {
		bad = append(bad, fmt.Sprintf("GET /api/status 상태가 %d, 200을 기대함", r.Status))
	}
	for _, m := range judgeSecurityHeaders(r.Header) {
		bad = append(bad, "GET /api/status: "+m)
	}
	if r.Status == 200 {
		for _, m := range judgeStatusJSON(r.Body) {
			bad = append(bad, "GET /api/status: "+m)
		}
	}
	return failIf(bad)
}

// ---- AT-AUTH-07 ----

// rawPost는 raw TCP로 POST 하나를 보내고 응답 상태를 돌려준다. 서버가 본문을 다 받기 전에
// 413으로 답하고 연결을 닫아도 응답을 읽을 수 있게, 본문은 고루틴에서 쓰면서 동시에 응답을 읽는다.
// 쓰기 오류는 응답을 읽었으면 무시한다. Set-Cookie로 세션을 바꾸지 않는다.
func rawPost(baseURL, path, cookie string, bodyLen int) (int, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return 0, err
	}
	if u.Scheme != "http" {
		return 0, fmt.Errorf("raw 요청은 http 주소만 지원한다")
	}
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "80")
	}
	conn, err := net.DialTimeout("tcp", host, 10*time.Second)
	if err != nil {
		return 0, errors.New(describeNetErr(err))
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(30 * time.Second))

	var hdr strings.Builder
	fmt.Fprintf(&hdr, "POST %s HTTP/1.1\r\nHost: %s\r\nContent-Type: application/x-www-form-urlencoded\r\nContent-Length: %d\r\n", path, u.Host, bodyLen)
	if cookie != "" {
		fmt.Fprintf(&hdr, "Cookie: %s=%s\r\n", SessionCookieName, cookie)
	}
	hdr.WriteString("Connection: close\r\n\r\n")

	writeErr := make(chan error, 1)
	go func() {
		if _, err := conn.Write([]byte(hdr.String())); err != nil {
			writeErr <- err
			return
		}
		body := rawBody(bodyLen)
		for off := 0; off < len(body); off += 32 * 1024 {
			end := off + 32*1024
			if end > len(body) {
				end = len(body)
			}
			if _, err := conn.Write(body[off:end]); err != nil {
				writeErr <- err
				return
			}
		}
		writeErr <- nil
	}()

	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		select {
		case we := <-writeErr:
			if we != nil {
				return 0, fmt.Errorf("응답을 읽지 못했다(%s; 쓰기 오류 종류: %s)", describeNetErr(err), describeNetErr(we))
			}
		default:
		}
		return 0, fmt.Errorf("응답을 읽지 못했다(%s)", describeNetErr(err))
	}
	res.Body.Close()
	return res.StatusCode, nil
}

// rawBody는 "pad=" + 'a' 반복으로 정확히 n바이트인 form 본문이다.
func rawBody(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'a'
	}
	copy(b, "pad=")
	return b
}

func atAuth07(e *Env) Result {
	if e.HTTP.Cookie() == "" {
		return Fail("지금 세션 쿠키가 없다")
	}
	var bad []string
	st, err := rawPost(e.Cfg.URL, "/login", "", 17*1024)
	if err != nil {
		bad = append(bad, "(1) POST /login 17KiB: "+err.Error())
	} else if st != 413 {
		bad = append(bad, fmt.Sprintf("(1) POST /login 17KiB 본문 상태가 %d, 413을 기대함", st))
	}
	st, err = rawPost(e.Cfg.URL, "/settings/password", e.HTTP.Cookie(), 1024*1024+1)
	if err != nil {
		bad = append(bad, "(2) POST /settings/password 1MiB 초과: "+err.Error())
	} else if st != 413 {
		bad = append(bad, fmt.Sprintf("(2) POST /settings/password 1MiB 초과 본문 상태가 %d, 413을 기대함", st))
	}
	return failIf(bad)
}

// ---- AT-AUTH-08 ----

func atAuth08(e *Env) Result {
	if e.AppPassword == newAppPassword {
		return Fail("지금 앱 비밀번호가 이미 새 비밀번호와 같아 판정할 수 없다(-password를 바꾼다)")
	}
	old := e.HTTP.Cookie()
	if old == "" {
		return Fail("지금 세션 쿠키가 없다")
	}
	oldPW := e.AppPassword
	var bad []string

	// (a) 틀린 현재 비밀번호
	r, err := e.keepCookie(func() (*Response, error) {
		return e.HTTP.PostForm("/settings/password", url.Values{
			"current_password": {wrongPassword(e)}, "new_password": {newAppPassword}, "new_password_confirm": {newAppPassword}})
	})
	if err != nil {
		return connFail(err)
	}
	if r.Status != 400 {
		bad = append(bad, fmt.Sprintf("(a) 틀린 현재 비밀번호 상태가 %d, 400을 기대함", r.Status))
	}

	// (b) 올바른 현재 비밀번호
	r, err = e.keepCookie(func() (*Response, error) {
		return e.HTTP.PostForm("/settings/password", url.Values{
			"current_password": {oldPW}, "new_password": {newAppPassword}, "new_password_confirm": {newAppPassword}})
	})
	if err != nil {
		return connFail(err)
	}
	if r.Status != 303 {
		bad = append(bad, fmt.Sprintf("(b) 올바른 현재 비밀번호 상태가 %d, 303을 기대함", r.Status))
		return failIf(bad) // 뒤 판정이 이 결과에 기댄다
	}
	e.AppPassword = newAppPassword
	nv, _ := parseSessionCookie(r.SetCookies())
	switch {
	case nv == "":
		bad = append(bad, "(b) 응답에 새 세션 쿠키가 없다")
	case nv == old:
		bad = append(bad, "(b) 새 세션 쿠키 값이 바꾸기 전 값과 같다")
	}
	if nv != "" {
		e.HTTP.SetCookie(nv)
	} else {
		e.HTTP.ClearCookie()
	}

	// (c) 바꾸기 전 쿠키
	r, err = e.withCookie("GET", "/", old, nil, nil)
	if err != nil {
		return connFail(err)
	}
	if r.Status != 303 || r.Location() != "/login" {
		bad = append(bad, fmt.Sprintf("(c) 바꾸기 전 쿠키로 GET / 가 %d(Location %q), 303 /login을 기대함", r.Status, r.Location()))
	}

	// (d) 새 비밀번호 로그인. (e)보다 먼저 한다.
	r, err = e.postLogin(newAppPassword)
	if err != nil {
		return connFail(err)
	}
	v, msg := loginResult(r)
	if msg != "" {
		bad = append(bad, "(d) 새 비밀번호 로그인: "+msg)
	} else {
		e.HTTP.SetCookie(v)
	}

	// (e) 옛 비밀번호
	r, err = e.postLogin(oldPW)
	if err != nil {
		return connFail(err)
	}
	if r.Status != 401 {
		bad = append(bad, fmt.Sprintf("(e) 옛 비밀번호 POST /login 상태가 %d, 401을 기대함", r.Status))
	}
	return failIf(bad)
}

// ---- AT-AUTH-09 ----

func atAuth09(e *Env) Result {
	c := e.HTTP.Cookie()
	if c == "" {
		return Fail("지금 세션 쿠키가 없다")
	}
	var bad []string
	r, err := e.withCookie("POST", "/logout", c, url.Values{}, nil)
	if err != nil {
		return connFail(err)
	}
	if r.Status != 303 || r.Location() != "/login" {
		bad = append(bad, fmt.Sprintf("POST /logout이 %d(Location %q), 303 /login을 기대함", r.Status, r.Location()))
	}
	e.HTTP.ClearCookie()
	r, err = e.withCookie("GET", "/", c, nil, nil)
	if err != nil {
		return connFail(err)
	}
	if r.Status != 303 || r.Location() != "/login" {
		bad = append(bad, fmt.Sprintf("로그아웃한 쿠키로 GET / 가 %d(Location %q), 303 /login을 기대함", r.Status, r.Location()))
	}
	// 이 로그인은 AT-AUTH-10 직전의 마지막 로그인 시도다. 맞는 로그인은 실패 횟수를 0으로
	// 되돌리므로(6.2.2절) AT-AUTH-08 (e)의 실패 한 번이 여기서 지워지고, AT-AUTH-10은
	// 실패 횟수 0에서 시작해 «다섯 번은 401, 여섯 번째는 429»를 정확히 판정한다.
	if err := e.Login(); err != nil {
		bad = append(bad, "다시 로그인: "+err.Error())
	}
	return failIf(bad)
}

// ---- AT-AUTH-10 ----

// judgeRetryAfter는 Retry-After 값이 1 이상의 정수(초)인지 본다. 통과면 빈 문자열.
func judgeRetryAfter(vals []string) string {
	if len(vals) == 0 {
		return "Retry-After 헤더가 없다"
	}
	n, err := strconv.Atoi(strings.TrimSpace(vals[0]))
	if err != nil || n < 1 {
		return "Retry-After 값이 1 이상의 정수가 아니다"
	}
	return ""
}

func atAuth10(e *Env) Result {
	var bad []string
	wrong := wrongPassword(e)
	for i := 1; i <= 5; i++ {
		r, err := e.postLogin(wrong)
		if err != nil {
			return connFail(err)
		}
		if r.Status != 401 {
			bad = append(bad, fmt.Sprintf("틀린 비밀번호 %d번째 상태가 %d, 401을 기대함", i, r.Status))
		}
	}
	r, err := e.postLogin(wrong)
	if err != nil {
		return connFail(err)
	}
	if r.Status != 429 {
		bad = append(bad, fmt.Sprintf("틀린 비밀번호 6번째 상태가 %d, 429를 기대함", r.Status))
	} else if msg := judgeRetryAfter(r.Header.Values("Retry-After")); msg != "" {
		bad = append(bad, "6번째 429: "+msg)
	}
	time.Sleep(1500 * time.Millisecond)
	r, err = e.postLogin(e.AppPassword)
	if err != nil {
		return connFail(err)
	}
	v, msg := loginResult(r)
	if msg != "" {
		bad = append(bad, "1.5초 뒤 맞는 비밀번호 로그인: "+msg)
	} else {
		e.HTTP.SetCookie(v)
	}
	return failIf(bad)
}

// ---- 순수 함수 ----

// hasElemID는 id 속성이 id인 시작 태그가 있는지 본다.
func hasElemID(doc, id string) bool {
	for _, t := range anyTagRe.FindAllString(doc, -1) {
		if v, ok := tagAttrs(t)["id"]; ok && v == id {
			return true
		}
	}
	return false
}
