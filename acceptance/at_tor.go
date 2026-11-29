package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// 7.5절 TOR 표: AT-TOR-01, Tor 접속을 끄면 그 주소로 열리지 않는다.
//
// 앱 주소(-url)로만 연결하고 Host 헤더만 바꾼다. 127.0.0.1 밖이나 Tor 네트워크에 연결하지 않는다.
// 쿠키 저장소와 리디렉션 따라가기를 쓰지 않는다(7.1.1절).
// 실패 문구에는 세션 토큰, 쿠키 값, Set-Cookie 줄, 응답 본문을 넣지 않는다.

// atTorAlphabet은 base32 알파벳 32자(영문 소문자와 2~7)다.
const atTorAlphabet = "abcdefghijklmnopqrstuvwxyz234567"

func init() {
	register(Test{"AT-TOR-01", "TOR", "Tor 접속을 켜면 X는 200, Y는 403, 끄면 X는 403, 127.0.0.1 Host는 늘 200", atTor01})
}

// atTorOnion은 실행마다 무작위인 onion 주소(56자 + ".onion")를 만든다.
func atTorOnion() (string, error) {
	const n = 56
	b := make([]byte, 0, n)
	buf := make([]byte, n)
	for len(b) < n {
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		for _, c := range buf {
			if len(b) < n {
				b = append(b, atTorAlphabet[c&31]) // 32로 나누어 떨어져 치우침이 없다
			}
		}
	}
	return string(b) + ".onion", nil
}

// atTorPair는 서로 다른 onion 주소 둘을 만든다.
func atTorPair() (string, string, error) {
	x, err := atTorOnion()
	if err != nil {
		return "", "", err
	}
	for {
		y, err := atTorOnion()
		if err != nil {
			return "", "", err
		}
		if y != x {
			return x, y, nil
		}
	}
}

func atTor01(e *Env) Result {
	base := e.Cfg.URL
	if err := atProxyLoopback(base); err != nil {
		return Fail("%v", err)
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return Fail("-url 해석 실패")
	}
	if u.Port() == "" {
		return Fail("-url에 포트가 없다")
	}
	h0 := net.JoinHostPort("127.0.0.1", u.Port())
	x, y, err := atTorPair()
	if err != nil {
		return Fail("무작위 값을 만들지 못했다")
	}
	session := e.HTTP.Cookie()
	if session == "" {
		return Fail("앞 영역 테스트가 남긴 세션이 없다")
	}

	var bad []string
	get := func(step, name, host string, want int) {
		st, _, err := atProxySend(base, atProxyRequest{method: "GET", path: "/login", host: host})
		if err != nil {
			bad = append(bad, atProxyConnMsg(step, err))
			return
		}
		if st != want {
			bad = append(bad, atProxyFail(step, "Host: "+name+" GET /login", st, want))
		}
	}
	// 표의 '다섯 번'과 시나리오의 .onion GET 네 번이 어긋나 두 읽기를 모두 덮도록
	// .onion GET 네 번 뒤와 POST 두 번 뒤에 쿠키 없는 Host: H0 GET /login이 200인지 확인한다(모두 여섯 번).
	// 쿠키 없이 Host로 GET /login을 보내고, 바로 이어 Host: H0로 200을 확인한다.
	pair := func(step, name, host string, want int) {
		get(step, name, host, want)
		get(step, "H0", h0, 200)
	}
	post := func(form url.Values) (int, string, error) {
		st, h, err := atProxySend(base, atProxyRequest{
			method: "POST", path: "/settings/tor", host: h0, cookie: session,
			headers: map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
			body:    form.Encode(),
		})
		if err != nil {
			return 0, "", err
		}
		return st, h.Get("Location"), nil
	}
	postStep := func(step, what string, form url.Values) (string, bool) {
		st, loc, err := post(form)
		if err != nil {
			return atProxyConnMsg(step, err), false
		}
		if st != 303 {
			return atProxyFail(step, what, st, 303), false
		}
		if loc != "/settings" {
			return fmt.Sprintf("(%s) %s Location이 /settings가 아님", step, what), false
		}
		return "", true
	}
	off := url.Values{"onion_host": {x}}
	on := url.Values{"enabled": {"on"}, "onion_host": {x}}

	// a) 켜기 전
	pair("a", "X", x, 403)

	// b) 켜기. 끄기 POST를 정상으로 보내기 전에 끝나면 defer가 한 번 더 꺼서 정리한다.
	offDone := false
	onSent := false
	defer func() {
		if onSent && !offDone {
			_, _, _ = post(off) // 정리용이라 결과를 판정하지 않는다
		}
	}()
	onSent = true
	if msg, ok := postStep("b", "켜기 POST /settings/tor", on); !ok {
		return Fail("%s", strings.Join(append(bad, msg), "; "))
	}

	get("b", "H0", h0, 200)

	// c) 켠 뒤: X는 200, d) Y는 403
	pair("c", "X", x, 200)
	pair("d", "Y", y, 403)

	// e) 끄기
	if msg, ok := postStep("e", "끄기 POST /settings/tor", off); !ok {
		return Fail("%s", strings.Join(append(bad, msg), "; "))
	}
	offDone = true
	get("e", "H0", h0, 200)

	// f) 끈 뒤: X는 403
	pair("f", "X", x, 403)

	// g) 끝난 뒤 Tor 접속이 꺼져 있다: /api/status의 tor.enabled가 false
	bad = append(bad, atTorCheckStatus(base, h0, session)...)

	return failIf(bad)
}

// atTorStatus는 세션을 붙여 Host: host로 GET /api/status를 보내 상태와 본문을 돌려준다.
// atProxySend는 본문을 버리므로 따로 둔다. 본문은 호출한 쪽에서만 해석하고 출력하지 않는다.
func atTorStatus(base, host, session string) (int, []byte, error) {
	req, err := atProxyBuild(base, atProxyRequest{method: "GET", path: "/api/status", host: host, cookie: session})
	if err != nil {
		return 0, nil, err
	}
	hc := &http.Client{
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := hc.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	return res.StatusCode, b, err
}

func atTorCheckStatus(base, host, session string) []string {
	st, body, err := atTorStatus(base, host, session)
	if err != nil {
		return []string{atProxyConnMsg("g", err)}
	}
	if st != 200 {
		return []string{atProxyFail("g", "GET /api/status", st, 200)}
	}
	if msg := atTorTorOff(body); msg != "" {
		return []string{msg}
	}
	return nil
}

// atTorTorOff는 /api/status 본문의 tor.enabled가 JSON 불리언 false인지 본다. 맞으면 빈 문자열이다.
// 문구에 본문을 넣지 않는다.
func atTorTorOff(body []byte) string {
	var v struct {
		Tor *struct {
			Enabled any `json:"enabled"`
		} `json:"tor"`
	}
	if err := json.Unmarshal(body, &v); err != nil || v.Tor == nil {
		return "(g) GET /api/status에 tor.enabled 불리언이 없다"
	}
	b, ok := v.Tor.Enabled.(bool)
	if !ok {
		return "(g) GET /api/status에 tor.enabled 불리언이 없다"
	}
	if b {
		return "(g) GET /api/status의 tor.enabled가 false가 아니다"
	}
	return ""
}
