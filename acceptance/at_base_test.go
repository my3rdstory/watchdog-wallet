package main

import (
	"net/url"
	"reflect"
	"testing"
)

func TestTagAttrs(t *testing.T) {
	tags := findTags(`<!doctype html><HTML data-x="a lang=en" LANG='ko'><body>`, "html")
	if len(tags) != 1 {
		t.Fatalf("tags=%v", tags)
	}
	a := tagAttrs(tags[0])
	if a["lang"] != "ko" || a["data-x"] != "a lang=en" {
		t.Fatalf("attrs=%v", a)
	}
	a = tagAttrs(`<link rel=stylesheet href = /static/x.css?v=1 >`)
	if a["href"] != "/static/x.css?v=1" || a["rel"] != "stylesheet" {
		t.Fatalf("attrs=%v", a)
	}
}

func TestHasTagAttrPath(t *testing.T) {
	doc := `<link rel="stylesheet" href="/static/vendor/pico.min.css?v=2"><script src='/static/vendor/htmx.min.js' defer></script><linkx href="/a">`
	if !hasTagAttrPath(doc, "link", "href", "/static/vendor/pico.min.css") {
		t.Error("pico")
	}
	if !hasTagAttrPath(doc, "script", "src", "/static/vendor/htmx.min.js") {
		t.Error("htmx")
	}
	if hasTagAttrPath(doc, "link", "href", "/a") {
		t.Error("linkx는 link가 아니다")
	}
	if hasTagAttrPath(`<link href="/static/vendor/pico.min.css.map">`, "link", "href", "/static/vendor/pico.min.css") {
		t.Error("정확히 같아야 한다")
	}
}

func TestExternalRefs(t *testing.T) {
	doc := `<a href=" HTTP://x.example/a">x</a><img src='https://y'><script src=https://z></script>
<a href="/ok" title="http://not-attr">k</a><a href="&#104;ttp://e">e</a><a href="//cdn">p</a>`
	got := externalRefs(doc)
	want := []string{"HTTP://x.example/a", "https://y", "https://z", "http://e"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if len(externalRefs(`<a href="/x"><link href="/static/a.css">`)) != 0 {
		t.Error("내부 값은 걸리면 안 된다")
	}
}

func TestResolveLocation(t *testing.T) {
	req, _ := url.Parse("http://127.0.0.1:18781/")
	for in, want := range map[string]string{
		"/setup":                       "http://127.0.0.1:18781/setup",
		"login":                        "http://127.0.0.1:18781/login",
		"http://127.0.0.1:18781/login": "http://127.0.0.1:18781/login",
		"http://evil.example/login":    "http://evil.example/login",
		"/login?next=%2F":              "http://127.0.0.1:18781/login?next=%2F",
	} {
		got, err := resolveLocation(req, in)
		if err != nil || got.String() != want {
			t.Errorf("%q -> %v, %v; want %s", in, got, err, want)
		}
	}
	if _, err := resolveLocation(req, ""); err == nil {
		t.Error("빈 Location은 오류")
	}
}

func TestMediaType(t *testing.T) {
	for in, want := range map[string]string{
		"text/css; charset=utf-8":               "text/css",
		"Text/JavaScript":                       "text/javascript",
		"application/javascript; charset=utf-8": "application/javascript",
		"":                                      "",
	} {
		if got := mediaType(in); got != want {
			t.Errorf("%q -> %q want %q", in, got, want)
		}
	}
}

func TestJudgeLoginRedirect(t *testing.T) {
	for _, loc := range []string{"/setup", "/login"} {
		if m := judgeLoginRedirect(303, loc, ""); m != "" {
			t.Errorf("%q: %s", loc, m)
		}
	}
	for _, loc := range []string{"login", "./login", "http://127.0.0.1:18781/login", "//127.0.0.1:18781/login", "/login?next=%2F", "/login#x", "", "/other"} {
		if judgeLoginRedirect(303, loc, "") == "" {
			t.Errorf("%q는 FAIL이어야 한다", loc)
		}
	}
	for _, st := range []int{302, 307, 301, 404, 500} {
		if judgeLoginRedirect(st, "/login", "text/html") == "" {
			t.Errorf("%d는 FAIL이어야 한다", st)
		}
	}
	if judgeLoginRedirect(200, "", "text/html; charset=utf-8") != "" {
		t.Error("200 text/html은 PASS")
	}
	if judgeLoginRedirect(200, "", "application/json") == "" {
		t.Error("200 json은 FAIL")
	}
}
