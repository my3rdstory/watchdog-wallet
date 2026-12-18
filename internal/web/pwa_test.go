package web

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var pwaPaths = []struct{ path, ct, cc string }{
	{"/manifest.webmanifest", "application/manifest+json", "no-cache"},
	{"/sw.js", "text/javascript; charset=utf-8", "no-cache"},
	{"/offline.html", "text/html; charset=utf-8", "no-cache"},
}

func TestPWAPathsOpenWithoutLogin(t *testing.T) {
	for name, e := range map[string]*env{"첫 실행": newEnv(t, nil), "비밀번호 있음": newSeeded(t, nil)} {
		for _, c := range pwaPaths {
			r := e.do(req{method: "GET", path: c.path})
			wantStatus(t, name+" "+c.path, r, 200)
			if got := r.Header.Get("Content-Type"); got != c.ct {
				t.Errorf("%s %s: Content-Type %q", name, c.path, got)
			}
			if got := r.Header.Get("Cache-Control"); got != c.cc {
				t.Errorf("%s %s: Cache-Control %q", name, c.path, got)
			}
			if r.Header.Get("Content-Security-Policy") == "" || r.Header.Get("X-Frame-Options") != "DENY" {
				t.Errorf("%s %s: 보안 헤더가 없다", name, c.path)
			}
		}
	}
}

func TestPWAPathsHostGuard(t *testing.T) {
	e := newSeeded(t, nil)
	for _, c := range pwaPaths {
		wantStatus(t, c.path, e.doHost("GET", c.path, "evil.example"), 421)
	}
}

func TestManifestMatchesSpec(t *testing.T) {
	e := newSeeded(t, nil)
	var got map[string]any
	if err := json.Unmarshal([]byte(bodyOf(e.do(req{method: "GET", path: "/manifest.webmanifest"}))), &got); err != nil {
		t.Fatal(err)
	}
	const want = `{
  "name": "와치독 월렛", "short_name": "와치독 월렛", "start_url": "/", "scope": "/",
  "display": "standalone", "lang": "ko", "background_color": "#ffffff", "theme_color": "#1d2733",
  "icons": [
    {"src": "/static/icons/icon-192.png", "sizes": "192x192", "type": "image/png", "purpose": "any"},
    {"src": "/static/icons/icon-512.png", "sizes": "512x512", "type": "image/png", "purpose": "any"},
    {"src": "/static/icons/icon-maskable-512.png", "sizes": "512x512", "type": "image/png", "purpose": "maskable"}
  ]
}`
	var w map[string]any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(w)
	if string(a) != string(b) {
		t.Errorf("manifest가 6.11.1절과 다르다:\n%s\n%s", a, b)
	}
}

// 미리 캐시하는 목록의 모든 경로가 200이어야 cache.addAll이 성공한다.
func TestServiceWorkerPrecacheListServes(t *testing.T) {
	e := newSeeded(t, nil)
	sw := bodyOf(e.do(req{method: "GET", path: "/sw.js"}))
	m := regexp.MustCompile(`(?s)const PRECACHE = \[(.*?)\];`).FindStringSubmatch(sw)
	if m == nil {
		t.Fatal("sw.js에서 PRECACHE 목록을 찾지 못했다")
	}
	paths := regexp.MustCompile(`"(/[^"]*)"`).FindAllStringSubmatch(m[1], -1)
	want := []string{"/offline.html", "/manifest.webmanifest", "/static/css/app.css", "/static/js/app.js", "/static/js/unit.js",
		"/static/js/qr-scan.js", "/static/js/bbqr-player.js", "/static/vendor/qr-decode.min.js",
		"/static/vendor/htmx.min.js", "/static/vendor/pico.min.css", "/static/icons/icon-192.png",
		"/static/icons/icon-512.png", "/static/icons/icon-maskable-512.png", "/static/icons/apple-touch-icon-180.png",
		"/static/icons/watchdog.svg"}
	var have []string
	for _, p := range paths {
		have = append(have, p[1])
	}
	sort.Strings(want)
	sort.Strings(have)
	if strings.Join(have, " ") != strings.Join(want, " ") {
		t.Errorf("미리 캐시 목록이 다르다: %v", have)
	}
	for _, s := range []string{`const CACHE = "watchdog-static-v10";`, "caches.delete(", "n !== CACHE"} {
		if !strings.Contains(sw, s) {
			t.Errorf("sw.js에 %q가 없다", s)
		}
	}
	for _, p := range paths {
		r := e.do(req{method: "GET", path: p[1]})
		if r.StatusCode != 200 {
			t.Errorf("미리 캐시 경로 %s: 상태 %d", p[1], r.StatusCode)
		}
	}
}

func TestOfflineHTMLHasNoAccountData(t *testing.T) {
	e := newSeeded(t, nil)
	b := bodyOf(e.do(req{method: "GET", path: "/offline.html"}))
	for _, a := range []string{"data-account-id", "data-txid", "data-address", "<script", "<style", "style="} {
		if strings.Contains(b, a) {
			t.Errorf("offline.html에 %s가 있다", a)
		}
	}
	for _, s := range []string{`lang="ko"`, "와치독 월렛 서버에 연결하지 못했다. 잔액과 거래는 서버에 연결된 뒤에만 보인다. Tailscale 연결과 서버 상태를 확인한다.", `<a href="/">다시 시도</a>`} {
		if !strings.Contains(b, s) {
			t.Errorf("offline.html에 %q가 없다", s)
		}
	}
}

func TestLayoutHasPWAHead(t *testing.T) {
	e := newSeeded(t, nil)
	pages := map[string]string{
		"GET /":      bodyOf(e.do(req{method: "GET", path: "/", token: e.session()})),
		"GET /login": bodyOf(e.do(req{method: "GET", path: "/login"})),
	}
	e0 := newEnv(t, nil)
	pages["GET /setup"] = bodyOf(e0.do(req{method: "GET", path: "/setup"}))
	for name, b := range pages {
		for _, s := range []string{`<link rel="manifest" href="/manifest.webmanifest">`, `<meta name="theme-color" content="#1d2733">`, `<link rel="apple-touch-icon" href="/static/icons/apple-touch-icon-180.png">`, `<link rel="icon" href="/static/icons/watchdog.svg" type="image/svg+xml">`} {
			if !strings.Contains(b, s) {
				t.Errorf("%s: %s가 없다", name, s)
			}
		}
	}
}

func TestRootOnlyFilesNotUnderStatic(t *testing.T) {
	e := newSeeded(t, nil)
	for _, p := range []string{"/static/offline.html", "/static/sw.js", "/static/manifest.webmanifest"} {
		wantStatus(t, p, e.do(req{method: "GET", path: p}), 404)
	}
}

func TestAppJSRegistersServiceWorker(t *testing.T) {
	e := newSeeded(t, nil)
	b := bodyOf(e.do(req{method: "GET", path: "/static/js/app.js"}))
	if !strings.Contains(b, `navigator.serviceWorker.register("/sw.js", {scope: "/"})`) {
		t.Error("app.js에 서비스 워커 등록이 없다")
	}
}
