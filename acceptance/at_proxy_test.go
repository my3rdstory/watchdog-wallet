package main

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestProxyBuildHost(t *testing.T) {
	req, err := atProxyBuild("http://127.0.0.1:18781/", atProxyRequest{
		method: "GET", path: "/login", host: "evil.example",
		headers: map[string]string{"Origin": "https://evil.example"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if req.Host != "evil.example" || req.URL.Host != "127.0.0.1:18781" || req.URL.Path != "/login" {
		t.Errorf("host=%q url.host=%q path=%q", req.Host, req.URL.Host, req.URL.Path)
	}
	if req.Header.Get("Cookie") != "" {
		t.Error("쿠키를 붙이지 않아야 한다")
	}
	req, _ = atProxyBuild("http://127.0.0.1:18781", atProxyRequest{method: "POST", path: "/sync/all", host: "h.ts.net", cookie: "tok"})
	if req.Header.Get("Cookie") != SessionCookieName+"=tok" {
		t.Errorf("Cookie 헤더 %q", req.Header.Get("Cookie"))
	}
}

func TestProxySession(t *testing.T) {
	mk := func(lines ...string) http.Header {
		h := http.Header{}
		for _, l := range lines {
			h.Add("Set-Cookie", l)
		}
		return h
	}
	n := SessionCookieName
	cases := []struct {
		name       string
		h          http.Header
		val        string
		secure, ok bool
	}{
		{"secure", mk(n + "=v1; Path=/; HttpOnly; SECURE; SameSite=Strict"), "v1", true, true},
		{"no secure", mk(n + "=v1; Path=/; HttpOnly"), "v1", false, true},
		{"값 안의 글자", mk(n + "=Secure; Path=/"), "Secure", false, true},
		{"다른 쿠키의 Secure", mk("other=x; Secure", n+"=v1; Path=/"), "v1", false, true},
		{"없음", mk("other=x; Secure"), "", false, false},
		{"마지막 줄", mk(n+"=a; Secure", n+"=b; Path=/"), "b", false, true},
		{"Go가 버리는 뒷줄", mk(n+"=v1; Path=/; Secure", n+"=v 2\x01; Path=/"), "v 2\x01", false, true},
		{"빈 값", mk(n + "=; Secure"), "", true, true},
		{"비슷한 속성", mk(n + "=v1; Secured; xsecure=1"), "v1", false, true},
	}
	for _, c := range cases {
		v, s, ok := atProxySession(c.h)
		if v != c.val || s != c.secure || ok != c.ok {
			t.Errorf("%s: %q %v %v", c.name, v, s, ok)
		}
	}
}

func TestProxyLoopback(t *testing.T) {
	for _, u := range []string{"http://127.0.0.1:18781", "http://localhost:1", "http://[::1]:1"} {
		if err := atProxyLoopback(u); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	for _, u := range []string{"http://192.168.0.5:18781", "https://node.tail0000.ts.net"} {
		if err := atProxyLoopback(u); err == nil {
			t.Errorf("%s: 오류를 기대함", u)
		}
	}
}

func TestProxyFail(t *testing.T) {
	if got := atProxyFail("3", "Host: evil.example GET /login", 200, 421); got != "(3) Host: evil.example GET /login 상태 200, 421을 기대함" {
		t.Error(got)
	}
}

type atProxyRawErr struct{}

func (atProxyRawErr) Error() string {
	return "malformed MIME header line: Set-Cookie: " + SessionCookieName + "=SECRETTOKEN"
}

func TestProxyConnMsgNoRaw(t *testing.T) {
	for _, err := range []error{atProxyRawErr{}, errors.New("x SECRETTOKEN"), errors.Join(atProxyRawErr{})} {
		if m := atProxyConnMsg("1", err); strings.Contains(m, "SECRETTOKEN") || strings.Contains(m, "Set-Cookie") {
			t.Errorf("원문이 섞였다: %q", m)
		}
	}
}
