package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"watchdog-wallet/internal/secret"
	"watchdog-wallet/internal/store"
)

const (
	fakeUser = "rpcuser"
	fakePass = "Zq9-unit-test-rpc-secret"
)

// fakeCore는 httptest로 띄우는 가짜 코어 RPC 서버다(127.0.0.1의 임의 포트).
type fakeCore struct {
	srv *httptest.Server

	mu         sync.Mutex
	calls      map[string]int
	chain      string
	blocks     int64
	version    int64
	pruned     bool
	ibd        bool
	index      string // getindexinfo의 result JSON
	rejectAuth bool
}

func newFakeCore(t *testing.T) *fakeCore {
	f := &fakeCore{
		calls: map[string]int{}, chain: "testnet4", blocks: 250, version: 320100,
		index: `{"basic block filter index":{"synced":true,"best_block_height":250}}`,
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeCore) port() int {
	_, p, _ := net.SplitHostPort(f.srv.Listener.Addr().String())
	n, _ := strconv.Atoi(p)
	return n
}

func (f *fakeCore) count(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[method]
}

func (f *fakeCore) serve(w http.ResponseWriter, r *http.Request) {
	u, p, ok := r.BasicAuth()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rejectAuth || !ok || u != fakeUser || p != fakePass {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var q struct {
		Method string `json:"method"`
	}
	_ = json.NewDecoder(r.Body).Decode(&q)
	f.calls[q.Method]++
	var res string
	switch q.Method {
	case "getblockchaininfo":
		res = fmt.Sprintf(`{"chain":%q,"blocks":%d,"headers":%d,"verificationprogress":0.99991,"initialblockdownload":%t,"pruned":%t}`,
			f.chain, f.blocks, f.blocks, f.ibd, f.pruned)
	case "getnetworkinfo":
		res = fmt.Sprintf(`{"version":%d,"subversion":"/Satoshi:32.1.0/"}`, f.version)
	case "getindexinfo":
		res = f.index
	default:
		res = `null`
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"result":%s,"error":null,"id":1}`, res)
}

func deadPort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, p, _ := net.SplitHostPort(l.Addr().String())
	l.Close()
	n, _ := strconv.Atoi(p)
	return n
}

type rpcEnv struct {
	*env
	tok string
	now time.Time
}

func newRPCEnv(t *testing.T) *rpcEnv {
	box, err := secret.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := newSeeded(t, func(o *Options) { o.Secrets = box })
	re := &rpcEnv{env: e, tok: e.session(), now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	e.s.now = func() time.Time { return re.now }
	return re
}

func (e *rpcEnv) post(v url.Values) *http.Response {
	return e.do(req{method: "POST", path: "/settings/rpc", token: e.tok, form: v})
}

func (e *rpcEnv) get(p string) (int, string) {
	r := e.do(req{method: "GET", path: p, token: e.tok})
	return r.StatusCode, bodyOf(r)
}

func (e *rpcEnv) apiNode(t *testing.T) map[string]any {
	t.Helper()
	_, b := e.get("/api/status")
	var v struct {
		Node map[string]any `json:"node"`
	}
	if err := json.Unmarshal([]byte(b), &v); err != nil {
		t.Fatal(err)
	}
	return v.Node
}

func rpcValues(host string, port int, user, pass string) url.Values {
	v := url.Values{"host": {host}, "auth_mode": {"userpass"}, "username": {user}, "password": {pass}}
	if port > 0 {
		v.Set("port", strconv.Itoa(port))
	}
	return v
}

func (e *rpcEnv) saved(t *testing.T) (store.RPCSettings, bool) {
	t.Helper()
	rs, ok, err := store.GetRPCSettings(t.Context(), e.s.opts.DB)
	if err != nil {
		t.Fatal(err)
	}
	return rs, ok
}

func (e *rpcEnv) wantNotSaved(t *testing.T) {
	t.Helper()
	if _, ok := e.saved(t); ok {
		t.Fatal("저장되면 안 되는데 저장됐다")
	}
	if n := e.apiNode(t); n["configured"] != false {
		t.Fatalf("configured %v", n["configured"])
	}
}

func TestRPCPostRejections(t *testing.T) {
	f := newFakeCore(t)
	e := newRPCEnv(t)

	r := e.post(rpcValues("192.168.1.10", f.port(), fakeUser, fakePass))
	b := bodyOf(r)
	wantStatus(t, "다른 host", r, 400)
	if !strings.Contains(b, `<div id="form-error" role="alert">RPC는 이 서버 안(127.0.0.1)의 노드에만 연결한다</div>`) {
		t.Fatal("form-error 문구가 없다")
	}
	if strings.Count(b, `id="form-error"`) != 1 {
		t.Fatal("form-error가 하나가 아니다")
	}
	if strings.Contains(b, "192.168.1.10") {
		t.Fatal("거부한 host를 되풀이했다")
	}
	e.wantNotSaved(t)

	r = e.post(rpcValues("127.0.0.1", deadPort(t), fakeUser, fakePass))
	b = bodyOf(r)
	wantStatus(t, "닫힌 포트", r, 502)
	if !strings.Contains(b, `id="form-error"`) || !strings.Contains(b, "getblockchaininfo") || !strings.Contains(b, "연결 실패") {
		t.Fatalf("502 문구: %s", b)
	}
	e.wantNotSaved(t)

	r = e.post(rpcValues("127.0.0.1", f.port(), fakeUser, "wrong-password"))
	b = bodyOf(r)
	wantStatus(t, "틀린 비밀번호", r, 502)
	if !strings.Contains(b, "인증 실패") || strings.Contains(b, "wrong-password") {
		t.Fatalf("401 문구: %s", b)
	}
	e.wantNotSaved(t)

	f.mu.Lock()
	f.chain = "main"
	f.mu.Unlock()
	r = e.post(rpcValues("127.0.0.1", f.port(), fakeUser, fakePass))
	b = bodyOf(r)
	wantStatus(t, "chain main", r, 400)
	if !strings.Contains(b, "노드의 chain이 main이다. 이 인스턴스는 testnet4다") {
		t.Fatalf("chain 문구: %s", b)
	}
	e.wantNotSaved(t)

	f.mu.Lock()
	f.chain = "testnet4"
	f.mu.Unlock()
	for name, v := range map[string]url.Values{
		"비밀번호 없음":   rpcValues("127.0.0.1", f.port(), fakeUser, ""),
		"사용자 이름 없음": rpcValues("127.0.0.1", f.port(), "", fakePass),
		"콜론":        rpcValues("127.0.0.1", f.port(), "a:b", fakePass),
		"포트 0":      rpcValues("127.0.0.1", 0, fakeUser, fakePass),
		"긴 비밀번호":    rpcValues("127.0.0.1", f.port(), fakeUser, strings.Repeat("x", 1025)),
		"auth_mode": {"host": {"127.0.0.1"}, "auth_mode": {"x"}},
		"쿠키 상대 경로":  {"host": {"127.0.0.1"}, "auth_mode": {"cookie"}, "cookie_file": {"rel/.cookie"}},
	} {
		if name == "포트 0" {
			v.Set("port", "0")
		}
		wantStatus(t, name, e.post(v), 400)
	}
	e.wantNotSaved(t)
	if f.count("getblockchaininfo") != 1 { // chain main 시험의 한 번뿐이다(인증 실패는 세지 않는다)
		t.Fatalf("입력 오류에서 RPC를 불렀다: %d", f.count("getblockchaininfo"))
	}
}

func TestRPCSaveAndSecrets(t *testing.T) {
	f := newFakeCore(t)
	e := newRPCEnv(t)

	r := e.post(rpcValues("127.0.0.1", f.port(), fakeUser, fakePass))
	wantLocation(t, "저장", r, 303, "/settings")
	rs, ok := e.saved(t)
	if !ok || !strings.HasPrefix(rs.PasswordEnc, "v1:") || strings.Contains(rs.PasswordEnc, fakePass) {
		t.Fatalf("password_enc %q", rs.PasswordEnc)
	}
	if rs.Host != "127.0.0.1" || rs.Port != f.port() || rs.Username != fakeUser || rs.AuthMode != "userpass" {
		t.Fatalf("%+v", rs)
	}
	var raw string
	if err := e.s.opts.DB.QueryRow(`SELECT COALESCE(group_concat(host||port||auth_mode||COALESCE(username,'')||COALESCE(password_enc,'')||COALESCE(cookie_file,'')),'') FROM rpc_settings`).Scan(&raw); err != nil || strings.Contains(raw, fakePass) {
		t.Fatalf("DB에 평문: %v", err)
	}

	code, settings := e.get("/settings")
	if code != 200 || strings.Contains(settings, fakePass) {
		t.Fatal("설정 화면")
	}
	for _, want := range []string{fmt.Sprintf(`value="%d"`, f.port()), `value="` + fakeUser + `"`, `autocomplete="new-password"`, "바꿀 때만 입력"} {
		if !strings.Contains(settings, want) {
			t.Errorf("설정 화면에 %s 없음", want)
		}
	}
	if !regexp.MustCompile(`type="password" name="password" value=""`).MatchString(settings) {
		t.Error("비밀번호 칸이 비어 있지 않다")
	}
	_, status := e.get("/api/status")
	_, nodePage := e.get("/node")
	if strings.Contains(status, fakePass) || strings.Contains(nodePage, fakePass) {
		t.Fatal("평문이 화면에 있다")
	}

	// 비밀번호를 비운 재저장은 기존 값을 유지한다.
	before := rs.PasswordEnc
	wantLocation(t, "재저장", e.post(rpcValues("localhost", f.port(), fakeUser, "")), 303, "/settings")
	rs2, _ := e.saved(t)
	if rs2.PasswordEnc != before || rs2.Host != "localhost" {
		t.Fatalf("재저장 %+v", rs2)
	}
}

func TestRPCPasswordRequiredAfterReset(t *testing.T) {
	f := newFakeCore(t)
	e := newRPCEnv(t)
	// 쿠키 방식으로 저장하려면 파일이 필요하다. 쿠키 방식 저장은 password_enc를 비운다.
	dir := t.TempDir()
	cookie := dir + "/.cookie"
	if err := writeFile(cookie, fakeUser+":"+fakePass+"\n"); err != nil {
		t.Fatal(err)
	}
	v := url.Values{"host": {"127.0.0.1"}, "port": {strconv.Itoa(f.port())}, "auth_mode": {"cookie"}, "cookie_file": {cookie}, "username": {"ignored"}, "password": {"ignored"}}
	wantLocation(t, "쿠키 저장", e.post(v), 303, "/settings")
	rs, _ := e.saved(t)
	if rs.Username != "" || rs.PasswordEnc != "" || rs.CookieFile != cookie {
		t.Fatalf("%+v", rs)
	}
	// 쿠키에서 userpass로 바꿀 때 비밀번호가 없으면 400
	wantStatus(t, "비밀번호 없음", e.post(rpcValues("127.0.0.1", f.port(), fakeUser, "")), 400)
	wantLocation(t, "userpass", e.post(rpcValues("127.0.0.1", f.port(), fakeUser, fakePass)), 303, "/settings")

	// reset-secrets처럼 password_enc를 지운 뒤: 노드 상태는 비밀값 없이 실패, 비운 재저장은 400
	if _, err := e.s.opts.DB.Exec(`UPDATE rpc_settings SET password_enc = NULL`); err != nil {
		t.Fatal(err)
	}
	e.s.invalidateNode()
	n := e.apiNode(t)
	if n["configured"] != true || n["reachable"] != false || n["error"] != kindNoPassword {
		t.Fatalf("%v", n)
	}
	_, page := e.get("/node")
	if !strings.Contains(page, "RPC 비밀번호가 없다") {
		t.Fatal("문구 없음")
	}
	wantStatus(t, "reset 뒤 비운 저장", e.post(rpcValues("127.0.0.1", f.port(), fakeUser, "")), 400)
}

func TestNodeMarkersAndAPI(t *testing.T) {
	f := newFakeCore(t)
	e := newRPCEnv(t)

	// 설정이 없다.
	_, page := e.get("/node")
	if !strings.Contains(page, "RPC 설정이 없다") || !strings.Contains(page, `href="/settings"`) {
		t.Fatal("설정 없음 문구")
	}
	if strings.Count(page, "data-node-blocks") != 1 || strings.Count(page, `data-node-blocks=""`) != 1 {
		t.Fatalf("설정 없음의 data-node-blocks: %s", page)
	}
	n := e.apiNode(t)
	for _, k := range []string{"chain", "blocks", "headers", "initial_block_download", "version", "subversion", "pruned", "blockfilterindex", "error"} {
		if v, ok := n[k]; !ok || v != nil {
			t.Fatalf("%s = %v, ok=%v", k, v, ok)
		}
	}
	if w, ok := n["warnings"].([]any); !ok || len(w) != 0 || n["configured"] != false || n["reachable"] != false {
		t.Fatalf("%v", n)
	}

	wantLocation(t, "저장", e.post(rpcValues("127.0.0.1", f.port(), fakeUser, fakePass)), 303, "/settings")
	_, page = e.get("/node")
	for _, want := range []string{`data-node-chain="testnet4"`, `data-node-blocks="250"`, `data-node-subversion="/Satoshi:32.1.0/"`} {
		if !strings.Contains(page, want) {
			t.Errorf("%s 없음", want)
		}
	}
	if strings.Count(page, "data-node-blocks") != 1 {
		t.Errorf("data-node-blocks가 하나가 아니다")
	}
	n = e.apiNode(t)
	bf, _ := n["blockfilterindex"].(map[string]any)
	if n["configured"] != true || n["reachable"] != true || n["chain"] != "testnet4" || n["blocks"] != float64(250) ||
		n["headers"] != float64(250) || n["initial_block_download"] != false || n["version"] != float64(320100) ||
		n["subversion"] != "/Satoshi:32.1.0/" || n["pruned"] != false || n["error"] != nil ||
		bf["present"] != true || bf["synced"] != true || bf["best_block_height"] != float64(250) {
		t.Fatalf("%v", n)
	}
	if w, ok := n["warnings"].([]any); !ok || len(w) != 0 {
		t.Fatalf("warnings %v", n["warnings"])
	}
}

func TestNodeWarnings(t *testing.T) {
	cases := []struct {
		name string
		st   nodeStatus
		want []string
	}{
		{"정상", nodeStatus{Version: 290000, Filter: blockFilterInfo{Present: true, Synced: true}}, nil},
		{"인덱스 없음", nodeStatus{Version: 320100}, []string{"동기화할 수 없다. bitcoin.conf에 blockfilterindex=1을 넣는다"}},
		{"따라오는 중", nodeStatus{Version: 320100, Filter: blockFilterInfo{Present: true}}, []string{"따라오는 중"}},
		{"낮은 버전", nodeStatus{Version: 289999, Filter: blockFilterInfo{Present: true, Synced: true}}, []string{"getdescriptoractivity가 없다"}},
		{"프루닝", nodeStatus{Version: 320100, Pruned: true, Filter: blockFilterInfo{Present: true, Synced: true}}, []string{"거래 이력을 모두 모으지 못한다"}},
		{"IBD", nodeStatus{Version: 320100, IBD: true, Filter: blockFilterInfo{Present: true, Synced: true}}, []string{"초기 블록 다운로드"}},
	}
	for _, c := range cases {
		got := nodeWarnings(c.st)
		if got == nil || len(got) != len(c.want) {
			t.Fatalf("%s: %v", c.name, got)
		}
		for i := range got {
			if !strings.Contains(got[i], c.want[i]) {
				t.Errorf("%s: %q에 %q 없음", c.name, got[i], c.want[i])
			}
		}
	}
}

func TestNodeWarningsViaAPI(t *testing.T) {
	f := newFakeCore(t)
	f.index = `{}`
	f.version = 280000
	f.pruned = true
	f.ibd = true
	e := newRPCEnv(t)
	wantLocation(t, "저장", e.post(rpcValues("127.0.0.1", f.port(), fakeUser, fakePass)), 303, "/settings")
	w, _ := e.apiNode(t)["warnings"].([]any)
	if len(w) != 4 {
		t.Fatalf("warnings %v", w)
	}
	_, page := e.get("/node")
	if !strings.Contains(page, "blockfilterindex=1") {
		t.Fatal("화면에 경고 없음")
	}
}

func TestNodeCache(t *testing.T) {
	f := newFakeCore(t)
	e := newRPCEnv(t)
	wantLocation(t, "저장", e.post(rpcValues("127.0.0.1", f.port(), fakeUser, fakePass)), 303, "/settings")
	base := f.count("getblockchaininfo") // 저장 확인 호출

	e.get("/node") // 조회 1
	if f.count("getblockchaininfo") != base+1 {
		t.Fatal("첫 조회가 RPC를 부르지 않았다")
	}
	e.now = e.now.Add(14 * time.Second)
	e.get("/node")
	e.apiNode(t)
	if f.count("getblockchaininfo") != base+1 {
		t.Fatal("15초 안에 RPC를 다시 불렀다")
	}
	e.now = e.now.Add(2 * time.Second)
	e.get("/node")
	if f.count("getblockchaininfo") != base+2 {
		t.Fatal("15초 뒤에 RPC를 부르지 않았다")
	}
	// 저장하면 캐시가 빈다.
	wantLocation(t, "재저장", e.post(rpcValues("127.0.0.1", f.port(), fakeUser, "")), 303, "/settings")
	n := f.count("getblockchaininfo")
	e.get("/node")
	if f.count("getblockchaininfo") != n+1 {
		t.Fatal("저장 뒤 캐시가 비지 않았다")
	}
}

func TestNodeSingleFlight(t *testing.T) {
	f := newFakeCore(t)
	e := newRPCEnv(t)
	wantLocation(t, "저장", e.post(rpcValues("127.0.0.1", f.port(), fakeUser, fakePass)), 303, "/settings")
	base := f.count("getnetworkinfo")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.get("/node")
		}()
	}
	wg.Wait()
	if got := f.count("getnetworkinfo") - base; got != 1 {
		t.Fatalf("조회가 %d번 돌았다", got)
	}
}

func TestNodeUnreachableAfterSave(t *testing.T) {
	f := newFakeCore(t)
	e := newRPCEnv(t)
	wantLocation(t, "저장", e.post(rpcValues("127.0.0.1", f.port(), fakeUser, fakePass)), 303, "/settings")
	e.get("/node")
	f.srv.Close()
	e.now = e.now.Add(16 * time.Second)
	_, page := e.get("/node")
	if !strings.Contains(page, `data-node-error="연결 실패"`) || !strings.Contains(page, "2026-01-02T03:04:21Z") ||
		strings.Count(page, "data-node-blocks") != 1 || strings.Count(page, `data-node-blocks=""`) != 1 {
		t.Fatalf("data-node-error 또는 시각 없음: %s", page)
	}
	n := e.apiNode(t)
	if n["configured"] != true || n["reachable"] != false || n["error"] != "연결 실패" || n["chain"] != nil {
		t.Fatalf("%v", n)
	}
}

func TestNodeChainChangedAfterSave(t *testing.T) {
	f := newFakeCore(t)
	e := newRPCEnv(t)
	wantLocation(t, "저장", e.post(rpcValues("127.0.0.1", f.port(), fakeUser, fakePass)), 303, "/settings")
	f.mu.Lock()
	f.chain = "main"
	f.mu.Unlock()
	e.now = e.now.Add(16 * time.Second)
	n := e.apiNode(t)
	if n["reachable"] != false || n["error"] != kindChainMismatch {
		t.Fatalf("%v", n)
	}
	_, page := e.get("/node")
	if !strings.Contains(page, `data-node-error="chain이 다름"`) ||
		strings.Count(page, "data-node-blocks") != 1 || strings.Count(page, `data-node-blocks=""`) != 1 {
		t.Fatal("표지 없음")
	}
}

func TestRPCPostRequiresLogin(t *testing.T) {
	e := newRPCEnv(t)
	r := e.do(req{method: "POST", path: "/settings/rpc", form: rpcValues("127.0.0.1", 1, fakeUser, fakePass)})
	wantLocation(t, "세션 없음", r, 303, "/login")
	wantLocation(t, "GET /node 세션 없음", e.do(req{method: "GET", path: "/node"}), 303, "/login")
}

func TestRPCNoLogLeak(t *testing.T) {
	f := newFakeCore(t)
	var buf bytes.Buffer
	box, err := secret.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := newSeeded(t, func(o *Options) {
		o.Secrets = box
		o.Log = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	re := &rpcEnv{env: e, tok: e.session(), now: time.Now()}
	re.post(rpcValues("127.0.0.1", f.port(), fakeUser, "wrong-password-xyz"))
	re.post(rpcValues("127.0.0.1", deadPort(t), fakeUser, fakePass))
	re.post(rpcValues("127.0.0.1", f.port(), fakeUser, fakePass))
	re.get("/node")
	logs := buf.String()
	for _, bad := range []string{fakePass, "wrong-password-xyz", fakeUser, "RPC 오류", "사용자 이름이나 비밀번호"} {
		if strings.Contains(logs, bad) {
			t.Fatalf("로그에 %q가 있다:\n%s", bad, logs)
		}
	}
	if !strings.Contains(logs, "method=getblockchaininfo") {
		t.Fatalf("메서드 이름이 없다:\n%s", logs)
	}
}

func writeFile(p, s string) error { return os.WriteFile(p, []byte(s), 0o600) }

func TestRPCPostTimeoutIs502(t *testing.T) {
	// 연결은 받고 응답하지 않는 가짜 서버
	done := make(chan struct{})
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-done }))
	t.Cleanup(func() { close(done); hang.Close() })
	_, p, _ := net.SplitHostPort(hang.Listener.Addr().String())
	port, _ := strconv.Atoi(p)

	e := newRPCEnv(t)
	if e.s.rpcCheck <= 0 || e.s.rpcCheck >= 60*time.Second {
		t.Fatalf("기본 확인 상한 %v이 서버 WriteTimeout(60초)보다 짧지 않다", e.s.rpcCheck)
	}
	e.s.rpcCheck = 200 * time.Millisecond
	start := time.Now()
	r := e.post(rpcValues("127.0.0.1", port, fakeUser, fakePass))
	b := bodyOf(r)
	wantStatus(t, "응답 없는 노드", r, 502)
	if !strings.Contains(b, "getblockchaininfo") || !strings.Contains(b, "연결 실패") || !strings.Contains(b, `id="form-error"`) {
		t.Fatalf("문구: %s", b)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("상한이 듣지 않았다")
	}
	e.wantNotSaved(t)
}

func TestNodeAPINoIndexHeightNull(t *testing.T) {
	f := newFakeCore(t)
	f.index = `{}`
	e := newRPCEnv(t)
	wantLocation(t, "저장", e.post(rpcValues("127.0.0.1", f.port(), fakeUser, fakePass)), 303, "/settings")
	bf, _ := e.apiNode(t)["blockfilterindex"].(map[string]any)
	if v, ok := bf["best_block_height"]; !ok || v != nil || bf["present"] != false || bf["synced"] != false {
		t.Fatalf("%v", bf)
	}
}

func TestNodeAPINotConfiguredReachableFalse(t *testing.T) {
	e := newRPCEnv(t)
	n := e.apiNode(t)
	if v, ok := n["reachable"]; !ok || v != false || n["configured"] != false {
		t.Fatalf("%v", n)
	}
}
