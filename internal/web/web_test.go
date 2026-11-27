package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func get(t *testing.T, h http.Handler, method, p string) *http.Response {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, p, nil))
	return rec.Result()
}

func newHandler(t *testing.T) http.Handler {
	t.Helper()
	h, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return h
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
	h := newHandler(t)
	r := get(t, h, "GET", "/")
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
