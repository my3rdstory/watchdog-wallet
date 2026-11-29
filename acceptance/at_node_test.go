package main

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"testing"
)

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func rpcCall(t *testing.T, addr, body string) map[string]any {
	t.Helper()
	res, err := http.Post("http://"+addr+"/", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var m map[string]any
	if err := json.NewDecoder(res.Body).Decode(&m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestFakeRPC(t *testing.T) {
	f, err := StartFakeRPC(freePort(t), "main")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if !strings.HasPrefix(f.Addr(), "127.0.0.1:") {
		t.Fatalf("addr %s", f.Addr())
	}
	m := rpcCall(t, f.Addr(), `{"jsonrpc":"1.0","id":7,"method":"getblockchaininfo","params":[]}`)
	if m["id"] != float64(7) || m["error"] != nil {
		t.Fatalf("%v", m)
	}
	if m["result"].(map[string]any)["chain"] != "main" {
		t.Fatalf("%v", m)
	}
	m = rpcCall(t, f.Addr(), `{"id":"x","method":"nope"}`)
	e := m["error"].(map[string]any)
	if m["id"] != "x" || m["result"] != nil || e["code"] != float64(-32601) {
		t.Fatalf("%v", m)
	}
	f.Close()
	if c, err := net.Dial("tcp", f.Addr()); err == nil {
		c.Close()
		t.Fatal("닫은 뒤에도 연결된다")
	}
}

func TestFakeRPCAddr(t *testing.T) {
	if fakeRPCAddr(18798) != "127.0.0.1:18798" {
		t.Fatal(fakeRPCAddr(18798))
	}
}

func TestDocAttrAndFormError(t *testing.T) {
	doc := `<p data-node-subversion="/Satoshi:29.0.0/" data-node-blocks='12'><div id="form-error" role="alert">x</div>`
	if v, ok := docAttr(doc, "data-node-subversion"); !ok || v != "/Satoshi:29.0.0/" {
		t.Fatal(v, ok)
	}
	if v, _ := docAttr(`<i data-a="a&amp;b">`, "data-a"); v != "a&b" {
		t.Fatal(v)
	}
	if _, ok := docAttr(doc, "data-nope"); ok {
		t.Fatal("없는 속성")
	}
	if !hasFormError(doc) || hasFormError(`<div id="form-error">`) {
		t.Fatal("form-error")
	}
}

func TestRandomWrongPassword(t *testing.T) {
	a, err := randomWrongPassword("x")
	b, _ := randomWrongPassword("x")
	if err != nil || a == "x" || a == b || len(a) != 32 {
		t.Fatal(a, b)
	}
}

func TestContainsSecret(t *testing.T) {
	pass := `p<w>&"q`
	for _, body := range []string{`x p<w>&"q y`, `x p&lt;w&gt;&amp;&#34;q y`, `{"a":"p` + "\\u003c" + `w` + "\\u003e\\u0026" + `\"q"}`} {
		if !containsSecret(body, pass) {
			t.Fatalf("못 찾음: %s", body)
		}
	}
	if containsSecret("nothing here", pass) || containsSecret("x", "") {
		t.Fatal("오탐")
	}
}

func TestContainsSecretEntities(t *testing.T) {
	pass := `a+b"c`
	for _, body := range []string{`<i>a&#43;b&#34;c</i>`, `<i>a&#43;b&quot;c</i>`, `a+b&#34;c`} {
		if !containsSecret(body, pass) {
			t.Fatalf("못 찾음: %s", body)
		}
	}
	if containsSecret(`a&#43;b`, pass) {
		t.Fatal("오탐")
	}
}
