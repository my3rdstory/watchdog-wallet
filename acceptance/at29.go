package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// 7.5절 29장 표: AT-29-01, 프록시 뒤의 접속.
//
// 앱 주소(-url)로 연결하되 Host 헤더만 바꿔 tailscale serve가 넘기는 모양을 흉내 낸다.
// 쿠키 저장소와 리디렉션 따라가기를 쓰지 않는다(7.1.1절).
// 실패 문구에는 세션 토큰, 비밀번호, Set-Cookie 줄, 응답 본문을 넣지 않는다.

const (
	at29ProxyHost = "node.tail0000.ts.net"
	at29EvilHost  = "evil.example"
)

func init() {
	register(Test{"AT-29-01", 29, "tailscale serve 모양의 로그인은 303과 Secure, 교차 출처 POST는 403, 허용 목록 밖 Host는 421", at2901})
}

// at29Request는 base(-url)에 보내는 요청이다. host가 비어 있지 않으면 http.Request.Host로 Host 헤더를 바꾼다.
// URL의 호스트는 바꾸지 않으므로 연결은 늘 base로 간다.
type at29Request struct {
	method  string
	path    string
	host    string
	headers map[string]string
	body    string
	cookie  string // 세션 쿠키 값. 비어 있으면 Cookie 헤더를 붙이지 않는다.
}

// at29Build는 http.Request를 만든다(네트워크를 쓰지 않는다).
func at29Build(base string, r at29Request) (*http.Request, error) {
	var body io.Reader
	if r.body != "" {
		body = strings.NewReader(r.body)
	}
	req, err := http.NewRequest(r.method, strings.TrimRight(base, "/")+r.path, body)
	if err != nil {
		return nil, err
	}
	if r.host != "" {
		req.Host = r.host // req.Header.Set("Host")는 무시되므로 필드를 쓴다
	}
	for k, v := range r.headers {
		req.Header.Set(k, v)
	}
	if r.cookie != "" {
		req.Header.Set("Cookie", SessionCookieName+"="+r.cookie)
	}
	return req, nil
}

// at29Loopback은 base의 호스트가 루프백 주소인지 본다.
func at29Loopback(base string) error {
	u, err := url.Parse(base)
	if err != nil {
		return fmt.Errorf("-url 해석 실패")
	}
	h := u.Hostname()
	if h == "localhost" {
		return nil
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("-url의 호스트가 루프백이 아니다")
}

// at29Send는 요청을 보내 상태와 헤더만 돌려준다(본문은 읽어 버린다).
func at29Send(base string, r at29Request) (int, http.Header, error) {
	req, err := at29Build(base, r)
	if err != nil {
		return 0, nil, err
	}
	hc := &http.Client{
		Jar:     nil,
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	res, err := hc.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	return res.StatusCode, res.Header, nil
}

// at29Session은 원문 Set-Cookie 줄(Header.Values)에서 이름이 SessionCookieName인 줄을 직접 골라
// 마지막 줄의 값과 Secure 속성을 읽는다. Go의 Cookies()는 틀렸다고 보는 줄을 말없이 버려
// 판정이 "마지막으로 해석된 줄"이 되므로 쓰지 않는다. 속성 이름은 대소문자를 무시하고 정확히 맞춘다.
// Secure 말고 다른 속성은 판정하지 않는다. found가 거짓이면 그 이름의 줄이 없다.
func at29Session(h http.Header) (value string, secure, found bool) {
	for _, raw := range h.Values("Set-Cookie") {
		ps := strings.Split(raw, ";")
		name, val, ok := strings.Cut(strings.TrimSpace(ps[0]), "=")
		if !ok || strings.TrimSpace(name) != SessionCookieName {
			continue
		}
		found = true
		value = strings.TrimSpace(val)
		secure = false
		for _, p := range ps[1:] {
			k, _, _ := strings.Cut(strings.TrimSpace(p), "=")
			if strings.EqualFold(strings.TrimSpace(k), "secure") {
				secure = true
			}
		}
	}
	return
}

// at29ConnMsg는 요청 오류를 실패 문구로 줄인다. 서버가 보낸 줄 원문이 나가지 않게 describeNetErr를 쓴다.
func at29ConnMsg(step string, err error) string {
	return fmt.Sprintf("(%s) 요청 실패: %s", step, describeNetErr(err))
}

func at29Fail(step, what string, got, want int) string {
	return fmt.Sprintf("(%s) %s 상태 %d, %d을 기대함", step, what, got, want)
}

func at2901(e *Env) Result {
	base := e.Cfg.URL
	if err := at29Loopback(base); err != nil {
		return Fail("%v", err)
	}
	var bad []string
	conn := func(step string, err error) {
		bad = append(bad, at29ConnMsg(step, err))
	}

	// 1) tailscale serve 모양의 로그인
	token := ""
	st, h, err := at29Send(base, at29Request{
		method: "POST", path: "/login", host: at29ProxyHost,
		headers: map[string]string{
			"X-Forwarded-Proto": "https",
			"Origin":            "https://" + at29ProxyHost,
			"Sec-Fetch-Site":    "same-origin",
			"Content-Type":      "application/x-www-form-urlencoded",
		},
		body: url.Values{"password": {e.AppPassword}}.Encode(),
	})
	if err != nil {
		conn("1", err)
	} else {
		if st != 303 {
			bad = append(bad, at29Fail("1", "Host: "+at29ProxyHost+" POST /login", st, 303))
		}
		val, secure, found := at29Session(h)
		switch {
		case !found:
			bad = append(bad, "(1) Set-Cookie에 "+SessionCookieName+" 쿠키가 없다")
		case val == "":
			bad = append(bad, "(1) "+SessionCookieName+" 쿠키 값이 비어 있다")
		default:
			if !secure {
				bad = append(bad, "(1) "+SessionCookieName+" 쿠키에 Secure 속성이 없다")
			}
			if st == 303 {
				token = val
			}
		}
	}

	// 2) 교차 출처 POST: 세션을 붙여 403이 세션 없음이 아니라 교차 출처 보호에서 나왔음을 가른다
	if token == "" {
		bad = append(bad, "(2) 로그인이 실패해 판정할 수 없다")
	} else {
		st, _, err := at29Send(base, at29Request{
			method: "POST", path: "/sync/all", host: at29ProxyHost, cookie: token,
			headers: map[string]string{
				"Origin":         "https://" + at29EvilHost,
				"Sec-Fetch-Site": "cross-site",
				"Content-Type":   "application/x-www-form-urlencoded",
			},
		})
		if err != nil {
			conn("2", err)
		} else if st != 403 {
			bad = append(bad, at29Fail("2", "Host: "+at29ProxyHost+" 교차 출처 POST /sync/all", st, 403))
		}
	}

	// 3) 허용 목록 밖 Host
	st, _, err = at29Send(base, at29Request{method: "GET", path: "/login", host: at29EvilHost})
	if err != nil {
		conn("3", err)
	} else if st != 421 {
		bad = append(bad, at29Fail("3", "Host: "+at29EvilHost+" GET /login", st, 421))
	}

	return failIf(bad)
}
