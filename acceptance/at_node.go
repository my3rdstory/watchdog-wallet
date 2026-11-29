package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// 7.5절 NODE 표: RPC 설정과 노드 상태.
//
// 출력 규칙: ACCEPTANCE_RPC_PASS 값, AT-NODE-03의 틀린 비밀번호, 폼 본문, 응답 본문 원문을 실패 문구에
// 찍지 않는다. 상태 코드와 속성 이름, 고정 문구만 쓴다.
//
// 앞 영역(AT-AUTH-10)이 남긴 로그인 세션 쿠키로 POST /settings/rpc를 보낸다.

const (
	// 7.5절: 노드 상태 캐시는 15초다(6.3.4절). 15초가 확실히 "지난 뒤"가 되도록 16초를 기다린다.
	nodeCacheWait = 16 * time.Second

	// AT-NODE-01, 02, 04, 05에는 진짜 RPC 비밀번호를 보내지 않는다.
	dummyRPCUser = "acceptance-dummy"
	dummyRPCPass = "acceptance-dummy-pass"
)

func init() {
	register(Test{"AT-NODE-01", "NODE", "POST /settings/rpc에 host=192.168.1.10", atNode01})
	register(Test{"AT-NODE-02", "NODE", "닫힌 포트(127.0.0.1:1)로 저장", atNode02})
	register(Test{"AT-NODE-03", "NODE", "진짜 노드에 틀린 비밀번호로 저장", atNode03})
	register(Test{"AT-NODE-04", "NODE", "가짜 코어 RPC 서버(getblockchaininfo가 chain: main)로 저장", atNode04})
	register(Test{"AT-NODE-05", "NODE", "가짜 서버가 chain: regtest를 돌려줄 때 저장한 뒤 가짜 서버를 끈다", atNode05})
	register(Test{"AT-NODE-06", "NODE", "진짜 노드의 올바른 정보(-rpc-*)로 저장", atNode06})
}

// ---- 가짜 코어 RPC 서버(7.1.1절의 예외) ----

// FakeRPC는 127.0.0.1에만 묶이는 가짜 코어 JSON-RPC 서버다. 인증 헤더는 검사하지 않는다.
type FakeRPC struct {
	ln  net.Listener
	srv *http.Server
	// Chain은 getblockchaininfo가 돌려줄 chain이다.
	Chain string
}

// fakeRPCAddr는 가짜 서버가 묶는 주소다. 호스트는 늘 127.0.0.1이다.
func fakeRPCAddr(port int) string { return "127.0.0.1:" + strconv.Itoa(port) }

// StartFakeRPC는 127.0.0.1:<port>에 가짜 서버를 띄운다.
func StartFakeRPC(port int, chain string) (*FakeRPC, error) {
	ln, err := net.Listen("tcp", fakeRPCAddr(port))
	if err != nil {
		return nil, fmt.Errorf("가짜 코어 RPC 서버를 띄우지 못했다: %v", err)
	}
	f := &FakeRPC{ln: ln, Chain: chain}
	f.srv = &http.Server{Handler: f, ReadHeaderTimeout: 10 * time.Second}
	go f.srv.Serve(ln)
	return f, nil
}

// Addr는 실제로 묶인 주소다.
func (f *FakeRPC) Addr() string { return f.ln.Addr().String() }

// Close는 리스너와 열려 있는 연결을 모두 닫는다. 여러 번 불러도 된다.
func (f *FakeRPC) Close() { f.srv.Close() }

func (f *FakeRPC) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if len(req.ID) == 0 {
		req.ID = json.RawMessage("null")
	}
	resp := map[string]any{"id": req.ID}
	switch req.Method {
	case "getblockchaininfo":
		resp["result"] = map[string]any{
			"chain":                f.Chain,
			"blocks":               250,
			"headers":              250,
			"bestblockhash":        strings.Repeat("0", 63) + "1",
			"verificationprogress": 1.0,
			"initialblockdownload": false,
			"pruned":               false,
			"warnings":             []string{},
		}
		resp["error"] = nil
	case "getnetworkinfo":
		resp["result"] = map[string]any{"version": 290000, "subversion": "/Satoshi:29.0.0/"}
		resp["error"] = nil
	case "getindexinfo":
		resp["result"] = map[string]any{
			"basic block filter index": map[string]any{"synced": true, "best_block_height": 250},
		}
		resp["error"] = nil
	default:
		resp["result"] = nil
		resp["error"] = map[string]any{"code": -32601, "message": "Method not found"}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

// ---- 도우미 ----

// postRPC는 로그인 세션 쿠키와 같은 출처 헤더(AT-AUTH-05의 올바른 쪽)로 POST /settings/rpc를 보낸다.
func postRPC(e *Env, host string, port int, user, pass string) (*Response, error) {
	origin, err := originOf(e.Cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("-url에서 출처를 계산하지 못했다")
	}
	form := url.Values{
		"host":      {host},
		"port":      {strconv.Itoa(port)},
		"auth_mode": {"userpass"},
		"username":  {user},
		"password":  {pass},
	}
	return e.HTTP.PostFormWith("/settings/rpc", form, map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"})
}

// nodeStatus는 /api/status의 node 객체를 읽는다.
func nodeStatus(e *Env) (map[string]any, error) {
	var st struct {
		Node map[string]any `json:"node"`
	}
	if err := e.HTTP.GetJSON("/api/status", &st); err != nil {
		return nil, fmt.Errorf("GET /api/status 실패")
	}
	if st.Node == nil {
		return nil, fmt.Errorf("/api/status에 node 객체가 없다")
	}
	return st.Node, nil
}

// notConfigured는 node.configured가 불린 false인지 본다. 아니면 실패 문구를 돌려준다.
func notConfigured(e *Env) string {
	n, err := nodeStatus(e)
	if err != nil {
		return err.Error()
	}
	if c, ok := n["configured"].(bool); !ok {
		return "node.configured가 불린이 아니다"
	} else if c {
		return "저장되지 않아야 하는데 node.configured가 true다"
	}
	return ""
}

// hasFormError는 <div id="form-error" role="alert">가 있는지 본다.
func hasFormError(doc string) bool {
	for _, t := range findTags(doc, "div") {
		a := tagAttrs(t)
		if a["id"] == "form-error" {
			_, ok := a["role"]
			return ok && a["role"] == "alert"
		}
	}
	return false
}

// docAttr는 이름이 attr인 속성이 있는 첫 시작 태그의 값이다.
func docAttr(doc, attr string) (string, bool) {
	for _, t := range anyTagRe.FindAllString(doc, -1) {
		if v, ok := tagAttrs(t)[attr]; ok {
			return v, true
		}
	}
	return "", false
}

// expectRejected는 POST 응답이 want 상태인지, 저장되지 않았는지 판정한다.
func expectRejected(e *Env, r *Response, want int) []string {
	var bad []string
	if r.Status != want {
		bad = append(bad, fmt.Sprintf("응답 상태 %d, %d를 기대함", r.Status, want))
	}
	if m := notConfigured(e); m != "" {
		bad = append(bad, m)
	}
	return bad
}

// ---- AT-NODE-01 ----

func atNode01(e *Env) Result {
	r, err := postRPC(e, "192.168.1.10", 18443, dummyRPCUser, dummyRPCPass)
	if err != nil {
		return Fail("%s", describeAny(err))
	}
	var bad []string
	if r.Status != 400 {
		bad = append(bad, fmt.Sprintf("응답 상태 %d, 400을 기대함", r.Status))
	}
	if !hasFormError(r.Text()) {
		bad = append(bad, `본문에 <div id="form-error" role="alert">가 없다`)
	}
	if m := notConfigured(e); m != "" {
		bad = append(bad, m)
	}
	return failIf(bad)
}

// describeAny는 네트워크 오류면 describeNetErr로, 아니면 우리가 만든 고정 문구로 줄인다.
func describeAny(err error) string {
	if strings.HasPrefix(err.Error(), "-url") {
		return err.Error()
	}
	return describeNetErr(err)
}

// ---- AT-NODE-02 ----

func atNode02(e *Env) Result {
	r, err := postRPC(e, "127.0.0.1", 1, dummyRPCUser, dummyRPCPass)
	if err != nil {
		return Fail("%s", describeAny(err))
	}
	return failIf(expectRejected(e, r, 502))
}

// ---- AT-NODE-03 ----

// randomWrongPassword는 crypto/rand로 만든 임의 문자열이고 real과 다르다.
func randomWrongPassword(real string) (string, error) {
	for i := 0; i < 8; i++ {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		s := hex.EncodeToString(b)
		if s != real {
			return s, nil
		}
	}
	return "", fmt.Errorf("틀린 비밀번호를 만들지 못했다")
}

func atNode03(e *Env) Result {
	if e.Cfg.RPCUser == "" || e.Cfg.RPCPass == "" {
		return Fail("-rpc-user와 ACCEPTANCE_RPC_PASS가 필요하다")
	}
	wrong, err := randomWrongPassword(e.Cfg.RPCPass)
	if err != nil {
		return Fail("%v", err)
	}
	r, err := postRPC(e, e.Cfg.RPCHost, e.Cfg.RPCPort, e.Cfg.RPCUser, wrong)
	if err != nil {
		return Fail("%s", describeAny(err))
	}
	bad := expectRejected(e, r, 502)
	if !strings.Contains(r.Text(), "인증 실패") {
		bad = append(bad, "본문에 «인증 실패»가 없다")
	}
	return failIf(bad)
}

// ---- AT-NODE-04 ----

func atNode04(e *Env) Result {
	f, err := StartFakeRPC(e.Cfg.FakeRPCPort, "main")
	if err != nil {
		return Fail("%v", err)
	}
	defer f.Close()
	r, err := postRPC(e, "127.0.0.1", e.Cfg.FakeRPCPort, dummyRPCUser, dummyRPCPass)
	if err != nil {
		return Fail("%s", describeAny(err))
	}
	return failIf(expectRejected(e, r, 400))
}

// ---- AT-NODE-05 ----

func atNode05(e *Env) Result {
	f, err := StartFakeRPC(e.Cfg.FakeRPCPort, "regtest")
	if err != nil {
		return Fail("%v", err)
	}
	defer f.Close()
	r, err := postRPC(e, "127.0.0.1", e.Cfg.FakeRPCPort, dummyRPCUser, dummyRPCPass)
	if err != nil {
		return Fail("%s", describeAny(err))
	}
	if r.Status != 303 || r.Location() != "/settings" {
		return Fail("저장 응답이 %d(Location %q), 303 /settings를 기대함", r.Status, r.Location())
	}
	// 노드 상태 캐시를 채운다(판정하지 않는다). 끈 뒤에도 캐시가 15초 지나야 새로 조회된다.
	if _, err := e.HTTP.Get("/node"); err != nil {
		return Fail("%s", describeNetErr(err))
	}
	f.Close()
	// 끝났는지 확인한다: 같은 주소로 연결이 거부돼야 한다.
	if c, err := net.DialTimeout("tcp", fakeRPCAddr(e.Cfg.FakeRPCPort), 2*time.Second); err == nil {
		c.Close()
		return Fail("가짜 서버를 껐는데 아직 연결이 된다")
	}
	closedAt := time.Now()
	time.Sleep(time.Until(closedAt.Add(nodeCacheWait)))

	var bad []string
	g, err := e.HTTP.Get("/node")
	if err != nil {
		return Fail("%s", describeNetErr(err))
	}
	if g.Status != 200 {
		bad = append(bad, fmt.Sprintf("GET /node 상태 %d, 200을 기대함", g.Status))
	} else if _, ok := docAttr(g.Text(), "data-node-error"); !ok {
		bad = append(bad, "GET /node에 data-node-error가 없다")
	}
	n, err := nodeStatus(e)
	if err != nil {
		bad = append(bad, err.Error())
	} else if rc, ok := n["reachable"].(bool); !ok {
		bad = append(bad, "node.reachable이 불린이 아니다")
	} else if rc {
		bad = append(bad, "node.reachable이 true다, false를 기대함")
	}
	return failIf(bad)
}

// ---- AT-NODE-06 ----

func atNode06(e *Env) Result {
	if e.Cfg.RPCUser == "" || e.Cfg.RPCPass == "" {
		return Fail("-rpc-user와 ACCEPTANCE_RPC_PASS가 필요하다")
	}
	r, err := postRPC(e, e.Cfg.RPCHost, e.Cfg.RPCPort, e.Cfg.RPCUser, e.Cfg.RPCPass)
	if err != nil {
		return Fail("%s", describeAny(err))
	}
	if r.Status != 303 || r.Location() != "/settings" {
		if containsSecret(r.Location(), e.Cfg.RPCPass) || containsSecret(queryUnescaped(r.Location()), e.Cfg.RPCPass) {
			return Fail("저장 응답이 %d, Location에 ACCEPTANCE_RPC_PASS가 들어 있다. 303 /settings를 기대함", r.Status)
		}
		return Fail("저장 응답이 %d(Location %q), 303 /settings를 기대함", r.Status, r.Location())
	}
	// 이 테스트는 블록을 만들지 않는다. GET /node 직후 getblockcount를 부른다.
	g, err := e.HTTP.Get("/node")
	if err != nil {
		return Fail("%s", describeNetErr(err))
	}
	var bad []string
	if g.Status != 200 {
		bad = append(bad, fmt.Sprintf("GET /node 상태 %d, 200을 기대함", g.Status))
	}
	doc := g.Text()
	chain, ok := docAttr(doc, "data-node-chain")
	if !ok || chain != "regtest" {
		bad = append(bad, `data-node-chain이 없거나 "regtest"가 아니다`)
	}
	blocks, hasBlocks := docAttr(doc, "data-node-blocks")
	sub, hasSub := docAttr(doc, "data-node-subversion")

	count, err := e.CLI.Call("getblockcount")
	if err != nil {
		bad = append(bad, "bitcoin-cli getblockcount 실패")
	} else if !hasBlocks || blocks != strings.TrimSpace(count) {
		bad = append(bad, "data-node-blocks가 getblockcount와 다르거나 없다")
	}
	var ni struct {
		Subversion string `json:"subversion"`
	}
	if err := e.CLI.JSON(CallOpts{}, &ni, "getnetworkinfo"); err != nil {
		bad = append(bad, "bitcoin-cli getnetworkinfo 실패")
	} else if !hasSub || sub != ni.Subversion {
		bad = append(bad, "data-node-subversion이 getnetworkinfo의 subversion과 다르거나 없다")
	}

	for _, c := range []struct{ path, ctype string }{{"/settings", "text/html"}, {"/api/status", "application/json"}} {
		g, err := e.HTTP.Get(c.path)
		if err != nil {
			return Fail("%s", describeNetErr(err))
		}
		if g.Status != 200 {
			bad = append(bad, fmt.Sprintf("GET %s 상태가 %d, 200을 기대함", c.path, g.Status))
			continue
		}
		if mediaType(g.Header.Get("Content-Type")) != c.ctype {
			bad = append(bad, fmt.Sprintf("GET %s의 Content-Type이 %s가 아니다", c.path, c.ctype))
		}
		if containsSecret(g.Text(), e.Cfg.RPCPass) {
			bad = append(bad, fmt.Sprintf("GET %s 본문에 ACCEPTANCE_RPC_PASS 문자열이 있다(원문 또는 이스케이프한 꼴)", c.path))
		}
	}
	return failIf(bad)
}

// queryUnescaped는 퍼센트 인코딩을 푼 값이다. 풀지 못하면 원문 그대로다.
func queryUnescaped(s string) string {
	if u, err := url.QueryUnescape(s); err == nil {
		return u
	}
	return s
}

// containsSecret는 본문에 pass의 원문, HTML 이스케이프 꼴, JSON 이스케이프 꼴이 있는지 본다.
// html/template의 엔티티(&#43; 등)도 잡도록 html.UnescapeString(body) 안에서도 원문을 찾는다.
func containsSecret(body, pass string) bool {
	forms := []string{pass, html.EscapeString(pass)}
	if j, err := json.Marshal(pass); err == nil && len(j) >= 2 {
		forms = append(forms, string(j[1:len(j)-1]))
	}
	if pass != "" && strings.Contains(html.UnescapeString(body), pass) {
		return true
	}
	for _, f := range forms {
		if f != "" && strings.Contains(body, f) {
			return true
		}
	}
	return false
}
