package web

import (
	"regexp"
	"strings"
	"testing"
)

// 로그인한 화면 아래에 동기화 띠 자리가 있고, 조각은 로그인한 사람에게만 열린다(PRD 5.1절, 6.5.9절).
func TestSyncBar(t *testing.T) {
	e := newSeeded(t, nil)
	page := bodyOf(e.do(req{method: "GET", path: "/", token: e.session()}))
	if !strings.Contains(page, `<div id="sync-bar" class="sync-bar" hx-get="/fragments/sync-bar" hx-trigger="load" hx-swap="outerHTML"></div>`) {
		t.Fatal("대시보드에 동기화 띠 자리가 없다")
	}
	if login := bodyOf(e.do(req{method: "GET", path: "/login"})); strings.Contains(login, "sync-bar") {
		t.Fatal("로그인 화면에 동기화 띠가 있다")
	}
	r := e.do(req{method: "GET", path: "/fragments/sync-bar", token: e.session()})
	b := bodyOf(r)
	if r.StatusCode != 200 {
		t.Fatalf("조각 상태 %d", r.StatusCode)
	}
	for _, w := range []string{`id="sync-bar"`, `data-mode="idle"`, `hx-get="/fragments/sync-bar"`, `hx-trigger="every 10s"`, `href="/sync"`} {
		if !strings.Contains(b, w) {
			t.Errorf("조각에 %q가 없다: %s", w, b)
		}
	}
	if r := e.do(req{method: "GET", path: "/fragments/sync-bar"}); r.StatusCode == 200 {
		t.Fatal("로그인 없이 조각이 열렸다")
	}
	if !regexp.MustCompile(`data-stamp="[0-9a-z]+"`).MatchString(b) {
		t.Errorf("조각에 데이터 지문이 없다: %s", b)
	}
	// 200으로 그린 화면만 동기화 뒤 스스로 다시 읽는다(오류로 다시 그린 POST 응답은 다시 읽지 않는다).
	if !strings.Contains(page, `<body data-reloadable>`) {
		t.Error("대시보드(200)에 data-reloadable이 없다")
	}
	bad := bodyOf(e.do(req{method: "GET", path: "/accounts/1/transactions?category=zzz", token: e.session()}))
	if strings.Contains(bad, "data-reloadable") {
		t.Error("400 화면에 data-reloadable이 있다")
	}
}
