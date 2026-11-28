package web

import (
	"strings"
	"testing"
	"time"
)

func TestDashboardNodeAndSyncSummary(t *testing.T) {
	f := newFakeCore(t)
	e := newRPCEnv(t)
	wantLocation(t, "저장", e.post(rpcValues("127.0.0.1", f.port(), fakeUser, fakePass)), 303, "/settings")
	base := f.count("getblockchaininfo")
	code, page := e.get("/")
	if code != 200 {
		t.Fatalf("상태 %d", code)
	}
	for _, want := range []string{`data-node-blocks="250"`, `data-sync-running=""`, `hx-get="/fragments/node"`, `hx-trigger="every 30s"`, `id="sync-fragment"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("%s 없음: %s", want, page)
		}
	}
	if strings.Count(page, "data-node-blocks") != 1 || strings.Contains(page, "data-node-error") || strings.Contains(page, "data-txid") {
		t.Fatal("있어서는 안 되는 표지")
	}
	e.now = e.now.Add(10 * time.Second)
	e.get("/")
	e.get("/fragments/node")
	if got := f.count("getblockchaininfo") - base; got != 1 {
		t.Fatalf("15초 안에 RPC를 %d번 불렀다", got)
	}
}

func TestDashboardNodeNoRPCAndFailure(t *testing.T) {
	e := newRPCEnv(t)
	_, page := e.get("/")
	if !strings.Contains(page, "RPC 설정이 없다") || !strings.Contains(page, `href="/settings"`) || strings.Count(page, "data-node-blocks") != 1 || strings.Count(page, `data-node-blocks=""`) != 1 {
		t.Fatalf("RPC 설정 없음 표시가 틀리다: %s", page)
	}
	f := newFakeCore(t)
	wantLocation(t, "저장", e.post(rpcValues("127.0.0.1", f.port(), fakeUser, fakePass)), 303, "/settings")
	f.srv.Close()
	e.now = e.now.Add(16 * time.Second)
	at := "2026-01-02T03:04:21Z"
	wantLocal := localTime(&at)
	_, page = e.get("/")
	if !strings.Contains(page, `data-node-error="연결 실패"`) || strings.Count(page, "data-node-blocks") != 1 || strings.Count(page, `data-node-blocks=""`) != 1 ||
		!strings.Contains(page, `href="/node"`) || !strings.Contains(page, `datetime="2026-01-02T03:04:21Z">`+wantLocal) ||
		!strings.Contains(page, "노드에 연결하지 못해 최신이 아닐 수 있다") {
		t.Fatalf("연결 실패 표시가 틀리다: %s", page)
	}
	i := strings.Index(page, `id="node-summary"`)
	j := strings.Index(page[i:], "</section>")
	if i < 0 || j < 0 || !strings.Contains(page[i:i+j], "노드에 연결하지 못해 최신이 아닐 수 있다") {
		t.Fatal("Stale 문구가 조각 안에 없다")
	}
	_, frag := e.get("/fragments/node")
	if !strings.Contains(frag, "노드에 연결하지 못해 최신이 아닐 수 있다") || !strings.Contains(frag, `datetime="`+at+`">`+wantLocal) ||
		strings.Count(frag, `data-node-blocks=""`) != 1 || strings.Count(frag, "data-node-blocks") != 1 {
		t.Fatalf("조각의 연결 실패 표시가 틀리다: %s", frag)
	}
}

func TestNodeFragment(t *testing.T) {
	f := newFakeCore(t)
	e := newRPCEnv(t)
	wantLocation(t, "저장", e.post(rpcValues("127.0.0.1", f.port(), fakeUser, fakePass)), 303, "/settings")
	r := e.do(req{method: "GET", path: "/fragments/node", token: e.tok})
	body := bodyOf(r)
	if r.StatusCode != 200 || r.Header.Get("Cache-Control") != "no-store" ||
		!strings.Contains(body, `data-node-blocks="250"`) || strings.Contains(body, "<html") || strings.Contains(body, "<h1") {
		t.Fatalf("조각이 틀리다: %d %s", r.StatusCode, body)
	}
	r = e.do(req{method: "GET", path: "/fragments/node"})
	if r.StatusCode != 303 || r.Header.Get("Location") != "/login" {
		t.Fatalf("로그인 없는 HTML 요청: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	r = e.do(req{method: "GET", path: "/fragments/node", header: map[string]string{"HX-Request": "true"}})
	if r.StatusCode != 401 || r.Header.Get("HX-Redirect") != "/login" {
		t.Fatalf("HTMX 요청: %d", r.StatusCode)
	}
}

// 대시보드와 /fragments/node의 «chain이 다름» 갈래: data-node-blocks는 정확히 하나이고 빈 값이다.
func TestDashboardNodeChainChanged(t *testing.T) {
	f := newFakeCore(t)
	e := newRPCEnv(t)
	wantLocation(t, "저장", e.post(rpcValues("127.0.0.1", f.port(), fakeUser, fakePass)), 303, "/settings")
	f.mu.Lock()
	f.chain = "main"
	f.mu.Unlock()
	e.now = e.now.Add(16 * time.Second)
	for _, path := range []string{"/", "/fragments/node"} {
		_, page := e.get(path)
		if !strings.Contains(page, `data-node-error="chain이 다름"`) ||
			strings.Count(page, "data-node-blocks") != 1 || strings.Count(page, `data-node-blocks=""`) != 1 {
			t.Errorf("%s: 표지가 다르다\n%s", path, page)
		}
	}
}
