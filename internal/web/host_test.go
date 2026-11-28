package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// originOf는 시험용 출처 문자열을 url.URL로 조립한다(규격 3.8절 6번).
func originOf(scheme, host string) string {
	return (&url.URL{Scheme: scheme, Host: host}).String()
}

func TestHostAllowList(t *testing.T) {
	e := newSeeded(t, func(o *Options) {
		o.TrustedOrigins = []string{originOf("https", "Trusted.Example:8443"), originOf("https", "[fd7a::1]")}
	})
	allow := []string{
		"127.0.0.1", "127.0.0.1:18780", "localhost:18780", "LOCALHOST",
		"node.tail0000.ts.net", "NODE.TAIL0000.TS.NET:443",
		"trusted.example", "trusted.example:8443", "TRUSTED.example",
		"[fd7a::1]", "[fd7a::1]:443", "[FD7A::1]:1",
	}
	deny := []string{
		"evil.example", "ts.net", "xts.net", ".ts.net", "node.ts.net.evil.example", "",
		"[::1]:18780", "[::1]", "192.168.0.10:18780", "100.64.0.1:18780",
		strings.Repeat("a", 56) + ".onion", "localhost.evil.example",
		"[127.0.0.1]:80", "[localhost]:1", "[fd7a::2]", "[fd7a::1", "[fd7a::1]x", "a:b:c", "127.0.0.1:1:2",
		"node.tail0000.ts.net.", "localhost.",
	}
	for _, h := range allow {
		if !e.s.hostAllowed(h) {
			t.Errorf("허용해야 한다: %q", h)
		}
	}
	for _, h := range deny {
		if e.s.hostAllowed(h) {
			t.Errorf("막아야 한다: %q", h)
		}
	}
}

func TestHostCheckOnRegisteredPathsOnly(t *testing.T) {
	e := newSeeded(t, nil)
	do := func(method, path string) *http.Response {
		r := e.doHost(method, path, "evil.example")
		return r
	}
	for _, c := range [][2]string{{"GET", "/healthz"}, {"GET", "/login"}, {"POST", "/login"}, {"GET", "/static/js/app.js"}, {"GET", "/settings"}, {"POST", "/sync/all"}} {
		r := do(c[0], c[1])
		wantStatus(t, c[0]+" "+c[1], r, 421)
		if r.Header.Get("Cache-Control") != "no-store" || r.Header.Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s %s: 421 헤더가 없다", c[0], c[1])
		}
		if b := bodyOf(r); strings.Contains(b, "evil") || !strings.Contains(b, "이 주소(Host)로 온 요청은 받지 않는다. 127.0.0.1 주소나 tailnet의 HTTPS 주소로 연다.") {
			t.Errorf("%s %s: 421 문구가 이상하다", c[0], c[1])
		}
	}
	wantStatus(t, "등록하지 않은 경로", do("GET", "/nope"), 404)
	wantStatus(t, "등록하지 않은 /api/", do("GET", "/api/nope"), 404)
	wantStatus(t, "경로 정리 리디렉션", do("GET", "//login"), 421)
	wantStatus(t, "끝 / 리디렉션", do("GET", "/static"), 421)
	wantStatus(t, "등록하지 않은 경로 POST", do("POST", "/nope"), 404)
	// 첫 실행 상태에서도 Host 검사가 먼저다
	e0 := newEnv(t, nil)
	wantStatus(t, "첫 실행 GET /", e0.doHost("GET", "/", "evil.example"), 421)
}

func TestProxyShape(t *testing.T) {
	e := newSeeded(t, nil)
	const host = "node.tail0000.ts.net"
	own := originOf("https", host)
	for _, xfp := range []string{"https", "http"} {
		r := e.do(req{method: "POST", path: "/login", form: url.Values{"password": {testPassword}},
			header: map[string]string{"X-Forwarded-Proto": xfp, "Origin": own, "Sec-Fetch-Site": "same-origin"},
			host:   host})
		wantStatus(t, "로그인 xfp="+xfp, r, 303)
		c := cookieOf(r)
		if c == nil || !c.Secure || c.Value == "" {
			t.Fatalf("xfp=%s: 쿠키에 Secure가 없다", xfp)
		}
		r2 := e.do(req{method: "POST", path: "/sync/all", token: c.Value, host: host,
			header: map[string]string{"Origin": originOf("https", "evil.example"), "Sec-Fetch-Site": "cross-site"}})
		wantStatus(t, "교차 출처", r2, 403)
	}
}

func TestSettingsAccessGuide(t *testing.T) {
	cases := []struct {
		net  string
		port int
		cmd  string
		url  string
	}{
		{"regtest", 0, "tailscale serve --bg --https=443 " + originOf("http", "127.0.0.1:18780"), originOf("http", "127.0.0.1:18780")},
		{"regtest", 18791, "tailscale serve --bg --https=443 " + originOf("http", "127.0.0.1:18791"), originOf("http", "127.0.0.1:18791")},
		{"testnet4", 0, "tailscale serve --bg --https=8443 " + originOf("http", "127.0.0.1:48780"), originOf("http", "127.0.0.1:48780")},
		{"mainnet", 0, "tailscale serve --bg --https=443 " + originOf("http", "127.0.0.1:8780"), originOf("http", "127.0.0.1:8780")},
	}
	for _, c := range cases {
		e := newSeeded(t, func(o *Options) { o.Network = c.net; o.Port = c.port })
		r := e.do(req{method: "GET", path: "/settings", token: e.session()})
		wantStatus(t, c.net, r, 200)
		b := bodyOf(r)
		if !strings.Contains(b, "접속 안내") || !strings.Contains(b, c.cmd) || !strings.Contains(b, c.url) {
			t.Errorf("%s port=%d: 접속 안내가 맞지 않다", c.net, c.port)
		}
		if strings.Contains(b, ".ts.net") {
			t.Errorf("%s: 화면에 .ts.net이 있다", c.net)
		}
	}
}

func TestTrustedOriginHostMustFitAllowList(t *testing.T) {
	e := newSeeded(t, nil)
	for _, h := range []string{"[::ffff:1.2.3.4]", "[fe80::1%25eth0]"} {
		o := originOf("https", h)
		if _, err := newServer(Options{DB: e.s.opts.DB, SchemaVersion: "1", Network: "regtest", TrustedOrigins: []string{o}}); err == nil {
			t.Errorf("Host 허용 목록에 못 넣는 신뢰 출처를 받았다: %s", h)
		}
	}
	for _, h := range []string{"node.example", "node.example:8443", "[fd7a::1]"} {
		if _, err := newServer(Options{DB: e.s.opts.DB, SchemaVersion: "1", Network: "regtest", TrustedOrigins: []string{originOf("https", h)}}); err != nil {
			t.Errorf("일반 출처를 거부했다: %s: %v", h, err)
		}
	}
}
