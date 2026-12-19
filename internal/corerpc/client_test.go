package corerpc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func newTestClient(t *testing.T, h http.HandlerFunc, user, pass string) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	host, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	p, _ := strconv.Atoi(port)
	return New(Config{Host: host, Port: p, AuthMode: AuthUserPass, Username: user, Password: pass}), srv
}

func asErr(t *testing.T, err error) *Error {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("*Error가 아니다: %v", err)
	}
	return e
}

func TestRequestShapeAndAuth(t *testing.T) {
	var got map[string]any
	var auth string
	var path, method string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		path, method = r.URL.Path, r.Method
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"result":{"chain":"testnet4","blocks":9007199254740993,"headers":5,"verificationprogress":0.12345678901234567,"initialblockdownload":false,"pruned":false},"error":null,"id":1}`))
	}, "alice", "s3cret")
	info, err := c.GetBlockchainInfo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if method != "POST" || path != "/" {
		t.Fatalf("method=%s path=%s", method, path)
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:s3cret"))
	if auth != want {
		t.Fatalf("auth=%q", auth)
	}
	if got["jsonrpc"] != "1.0" || got["method"] != "getblockchaininfo" {
		t.Fatalf("body=%v", got)
	}
	if p, ok := got["params"].([]any); !ok || len(p) != 0 {
		t.Fatalf("params=%v", got["params"])
	}
	if got["id"] == nil {
		t.Fatal("id 없음")
	}
	if info.Blocks != 9007199254740993 {
		t.Fatalf("큰 정수가 깨졌다: %d", info.Blocks)
	}
	if info.VerificationProgress.String() != "0.12345678901234567" {
		t.Fatalf("소수 보존 실패: %s", info.VerificationProgress)
	}
}

func TestIDIncrements(t *testing.T) {
	var ids []float64
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		ids = append(ids, b["id"].(float64))
		w.Write([]byte(`{"result":1,"error":null,"id":1}`))
	}, "u", "p")
	for i := 0; i < 2; i++ {
		if err := c.Call(context.Background(), "getblockcount", nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if len(ids) != 2 || ids[1] <= ids[0] {
		t.Fatalf("ids=%v", ids)
	}
}

func TestConnectRefused(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	c := New(Config{Host: "127.0.0.1", Port: port, AuthMode: AuthUserPass, Username: "u", Password: "pw-secret"})
	err := c.Call(context.Background(), "getblockchaininfo", nil, nil)
	e := asErr(t, err)
	if e.Kind != KindConnect || !strings.Contains(err.Error(), "연결 실패") || !strings.Contains(err.Error(), "getblockchaininfo") {
		t.Fatalf("err=%v", err)
	}
	if strings.Contains(err.Error(), "pw-secret") || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("오류 문구에 새는 값: %v", err)
	}
}

func TestUnauthorized(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
	}, "alice", "pw-secret")
	err := c.Call(context.Background(), "getblockchaininfo", nil, nil)
	e := asErr(t, err)
	if e.Kind != KindAuth || !strings.Contains(err.Error(), "인증 실패") {
		t.Fatalf("err=%v", err)
	}
	for _, s := range []string{"pw-secret", "alice"} {
		if strings.Contains(err.Error(), s) {
			t.Fatalf("오류 문구에 %q", s)
		}
	}
}

func TestRPCErrorOn500(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		w.Write([]byte(`{"result":null,"error":{"code":-8,"message":"Block is not in main chain"},"id":1}`))
	}, "u", "p")
	err := c.Call(context.Background(), "getdescriptoractivity", []any{}, nil)
	e := asErr(t, err)
	if e.Kind != KindRPC || e.Code != -8 || e.Message != "Block is not in main chain" {
		t.Fatalf("e=%+v", e)
	}
	if err.Error() != "getdescriptoractivity: RPC 오류 -8: Block is not in main chain" {
		t.Fatalf("문구=%q", err.Error())
	}
}

func TestStarting(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		w.Write([]byte(`{"result":null,"error":{"code":-28,"message":"Loading block index..."},"id":1}`))
	}, "u", "p")
	err := c.Call(context.Background(), "getblockchaininfo", nil, nil)
	e := asErr(t, err)
	if e.Kind != KindStarting || e.Code != -28 || !strings.Contains(err.Error(), "노드가 시작 중") || !strings.Contains(err.Error(), "Loading block index...") {
		t.Fatalf("err=%v", err)
	}
}

func TestBadResponse(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<html>nope</html>`))
	}, "u", "p")
	if e := asErr(t, c.Call(context.Background(), "getblockcount", nil, nil)); e.Kind != KindBadResponse {
		t.Fatalf("kind=%v", e.Kind)
	}
}

func TestTimeoutIsConnectFailure(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}, "u", "p")
	c.shortTimeout = 50 * time.Millisecond
	err := c.Call(context.Background(), "getblockcount", nil, nil)
	if e := asErr(t, err); e.Kind != KindConnect {
		t.Fatalf("err=%v", err)
	}
}

func TestLongTimeoutMethods(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		w.Write([]byte(`{"result":null,"error":null,"id":1}`))
	}, "u", "p")
	c.shortTimeout = 30 * time.Millisecond
	c.longTimeout = 2 * time.Second
	if err := c.Call(context.Background(), "scanblocks", []any{"abort"}, nil); err != nil {
		t.Fatalf("scanblocks는 긴 제한을 써야 한다: %v", err)
	}
	if err := c.Call(context.Background(), "getblockcount", nil, nil); err == nil {
		t.Fatal("짧은 제한에 걸려야 한다")
	}
}

func TestCallerCancelReturnsCtxError(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}, "u", "p")
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	err := c.Call(ctx, "getblockcount", nil, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
}

func TestCookieReadEachRequest(t *testing.T) {
	var auths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auths = append(auths, r.Header.Get("Authorization"))
		w.Write([]byte(`{"result":1,"error":null,"id":1}`))
	}))
	defer srv.Close()
	host, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	p, _ := strconv.Atoi(port)
	f := filepath.Join(t.TempDir(), ".cookie")
	c := New(Config{Host: host, Port: p, AuthMode: AuthCookie, CookieFile: f})
	os.WriteFile(f, []byte("__cookie__:abc:def\n"), 0o600)
	if err := c.Call(context.Background(), "getblockcount", nil, nil); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(f, []byte("__cookie__:xyz\r\n"), 0o600)
	if err := c.Call(context.Background(), "getblockcount", nil, nil); err != nil {
		t.Fatal(err)
	}
	enc := func(s string) string { return "Basic " + base64.StdEncoding.EncodeToString([]byte(s)) }
	if len(auths) != 2 || auths[0] != enc("__cookie__:abc:def") || auths[1] != enc("__cookie__:xyz") {
		t.Fatalf("auths=%v", auths)
	}
	// 파일이 없으면 요청 없이 실패하고 경로나 내용이 문구에 없다.
	os.Remove(f)
	err := c.Call(context.Background(), "getblockcount", nil, nil)
	if err == nil || strings.Contains(err.Error(), f) {
		t.Fatalf("err=%v", err)
	}
	if len(auths) != 2 {
		t.Fatal("쿠키를 못 읽으면 요청하지 않아야 한다")
	}
}

func TestRejectsDisallowedMethodAndHost(t *testing.T) {
	hit := false
	c, srv := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { hit = true }, "u", "p")
	for _, m := range []string{"getwalletinfo", "listunspent", "stop", ""} {
		if err := c.Call(context.Background(), m, nil, nil); err == nil {
			t.Fatalf("%q가 허용됐다", m)
		}
	}
	_ = srv
	for _, h := range []string{"192.168.0.5", "example.com", "0.0.0.0", "127.0.0.2", ""} {
		bad := New(Config{Host: h, Port: 8332, AuthMode: AuthUserPass, Username: "u", Password: "p"})
		if err := bad.Call(context.Background(), "getblockcount", nil, nil); err == nil {
			t.Fatalf("host %q가 허용됐다", h)
		}
	}
	if hit {
		t.Fatal("거부해야 할 호출이 서버로 나갔다")
	}
}

func TestGetNetworkAndIndexInfo(t *testing.T) {
	var resp string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(resp)) }, "u", "p")
	resp = `{"result":{"version":290000,"subversion":"/Satoshi:29.0.0/","x":1},"error":null,"id":1}`
	ni, err := c.GetNetworkInfo(context.Background())
	if err != nil || ni.Version != 290000 || ni.Subversion != "/Satoshi:29.0.0/" {
		t.Fatalf("%+v %v", ni, err)
	}
	resp = `{"result":{"basic block filter index":{"synced":true,"best_block_height":321}},"error":null,"id":1}`
	ii, err := c.GetIndexInfo(context.Background())
	if err != nil || !ii.Present || !ii.Synced || ii.BestBlockHeight != 321 {
		t.Fatalf("%+v %v", ii, err)
	}
	resp = `{"result":{},"error":null,"id":1}`
	ii, err = c.GetIndexInfo(context.Background())
	if err != nil || ii.Present {
		t.Fatalf("%+v %v", ii, err)
	}
}

func TestParseBTC(t *testing.T) {
	ok := map[string]int64{
		"0": 0, "0.0": 0, "1": 100000000, "0.30000000": 30000000, "0.3": 30000000,
		"0.00000001": 1, "-0.00000001": -1, "-1.5": -150000000, "-0": 0,
		"21000000.00000000":    2100000000000000,
		"92233720368.54775807": 9223372036854775807,
	}
	for in, want := range ok {
		got, err := ParseBTC(in)
		if err != nil || got != want {
			t.Errorf("%q: got %d err %v, want %d", in, got, err, want)
		}
		got, err = ParseBTC(json.Number(in))
		if err != nil || got != want {
			t.Errorf("json.Number %q: got %d err %v", in, got, err)
		}
	}
	for _, in := range []string{"", "-", ".5", "1.", "0.123456789", "1e-8", "1E3", "+1", "1,5", "abc", "--1", "1.-1", " 1",
		"92233720368.54775808", "99999999999999999999"} {
		if _, err := ParseBTC(in); err == nil {
			t.Errorf("%q가 받아들여졌다", in)
		}
	}
	if _, err := ParseBTC(1.5); err == nil {
		t.Error("float64를 받으면 안 된다")
	}
}

func TestFormatBTC(t *testing.T) {
	cases := map[int64]string{
		0: "0.00000000", 1: "0.00000001", 30000000: "0.30000000", 100000000: "1.00000000",
		-1: "-0.00000001", -150000000: "-1.50000000", 2100000000000000: "21000000.00000000",
		9223372036854775807: "92233720368.54775807", -9223372036854775808: "-92233720368.54775808",
	}
	for in, want := range cases {
		if got := FormatBTC(in); got != want {
			t.Errorf("%d: %q != %q", in, got, want)
		}
	}
}

func TestFeeRateDeciSatVB(t *testing.T) {
	cases := map[string]int64{
		"0.00000100": 1, "0.00001000": 10, "0.00000199": 1, "0.00000099": 0,
		"0.00001234": 12, "0.00100000": 1000, "0": 0,
	}
	for in, want := range cases {
		got, err := FeeRateDeciSatVB(json.Number(in))
		if err != nil || got != want {
			t.Errorf("%s: %d %v want %d", in, got, err, want)
		}
	}
	if _, err := FeeRateDeciSatVB("0.123456789"); err == nil {
		t.Error("9자리가 받아들여졌다")
	}
}

func cookieClient(t *testing.T, file string) *Client {
	t.Helper()
	return New(Config{Host: "127.0.0.1", Port: 1, AuthMode: AuthCookie, CookieFile: file})
}

func TestCookieProblemsAreAuthFailures(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "none")
	bad := filepath.Join(dir, "bad")
	os.WriteFile(bad, []byte("nocolon\n"), 0o600)
	big := filepath.Join(dir, "big")
	os.WriteFile(big, []byte("a:"+strings.Repeat("x", 5000)), 0o600)
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		missing:     "쿠키 파일을 읽지 못했다",
		bad:         "쿠키 파일의 꼴이 틀렸다",
		big:         "쿠키 파일의 꼴이 틀렸다",
		fifo:        "쿠키 파일을 읽지 못했다",
		"/dev/zero": "쿠키 파일을 읽지 못했다",
		"relative":  "쿠키 파일의 꼴이 틀렸다",
	}
	for f, reason := range cases {
		done := make(chan error, 1)
		go func() { done <- cookieClient(t, f).Call(context.Background(), "getblockchaininfo", nil, nil) }()
		var err error
		select {
		case err = <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: 막혔다", f)
		}
		e := asErr(t, err)
		want := "getblockchaininfo: 인증 실패(" + reason + ")"
		if e.Kind != KindAuth || err.Error() != want {
			t.Errorf("%s: %v", f, err)
		}
		if strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "nocolon") {
			t.Errorf("경로나 내용이 샌다: %v", err)
		}
	}
}

func TestCallerDeadlineIsConnectFailure(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}, "u", "p")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := c.Call(ctx, "getblockcount", nil, nil)
	e := asErr(t, err)
	if e.Kind != KindConnect || !strings.Contains(err.Error(), "getblockcount: 연결 실패") || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err=%v", err)
	}
}

func TestLocalhostDialsLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"result":1,"error":null,"id":1}`))
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	p, _ := strconv.Atoi(port)
	c := New(Config{Host: "localhost", Port: p, AuthMode: AuthUserPass, Username: "u", Password: "p"})
	if err := c.Call(context.Background(), "getblockcount", nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestLoopbackDialRefusesOthers(t *testing.T) {
	for _, a := range []string{"192.0.2.1:80", "8.8.8.8:80", "example.com:80", "0.0.0.0:80", "[2001:db8::1]:80"} {
		if conn, err := loopbackDial(context.Background(), "tcp", a); err == nil {
			conn.Close()
			t.Errorf("%s에 연결됐다", a)
		}
	}
}
