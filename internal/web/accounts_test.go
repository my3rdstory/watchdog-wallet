package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/btcsuite/btcd/btcutil/base58"

	"watchdog-wallet/internal/account"
	"watchdog-wallet/internal/corerpc"
	"watchdog-wallet/internal/secret"
)

// 시험용 확장 키는 실행 중에 바이트로 조립한다. 저장소에는 키 문자열을 쓰지 않는다.
func extKey(version string, depth byte, child uint32) string {
	v, _ := hex.DecodeString(version)
	p := append([]byte{}, v...)
	p = append(p, depth, 0xaa, 0xbb, 0xcc, 0xdd)
	p = binary.BigEndian.AppendUint32(p, child)
	for i := 0; i < 32; i++ {
		p = append(p, byte(i+1))
	}
	p = append(p, 0x02)
	for i := 0; i < 32; i++ {
		p = append(p, byte(i+50))
	}
	return b58check(p)
}

func b58check(p []byte) string {
	h1 := sha256.Sum256(p)
	h2 := sha256.Sum256(h1[:])
	return base58.Encode(append(append([]byte{}, p...), h2[:4]...))
}

const hard = uint32(1) << 31

const (
	verTpubHex = "043587cf"
	verVpubHex = "045f1cf6"
	verUpubHex = "044a5262"
	verXpubHex = "0488b21e"
	verTprvHex = "04358394"
	verXprvHex = "0488ade4"
)

// acctCore는 계정 등록이 부르는 RPC를 흉내 내는 가짜 코어다.
type acctCore struct {
	*fakeCore
	mu2      sync.Mutex
	hasPriv  bool
	fail     string // 이 메서드는 RPC 오류를 돌려준다
	short    bool   // deriveaddresses가 9개만 돌려준다
	failCode int    // fail일 때 돌려줄 코어 오류 코드(0이면 -5)
	descs    []string
	delay    time.Duration // deriveaddresses마다 기다린다
}

func newAcctCore(t *testing.T) *acctCore {
	c := &acctCore{}
	c.fakeCore = &fakeCore{calls: map[string]int{}, chain: "testnet4", blocks: 250, version: 320100,
		index: `{"basic block filter index":{"synced":true,"best_block_height":250}}`}
	c.srv = httptest.NewServer(http.HandlerFunc(c.serve2))
	t.Cleanup(c.srv.Close)
	return c
}

func (c *acctCore) serve2(w http.ResponseWriter, r *http.Request) {
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r.Body)
	var q struct {
		Method string            `json:"method"`
		Params []json.RawMessage `json:"params"`
	}
	_ = json.Unmarshal(buf.Bytes(), &q)
	c.mu2.Lock()
	hasPriv, fail, short, failCode, delay := c.hasPriv, c.fail, c.short, c.failCode, c.delay
	var desc string
	if len(q.Params) > 0 {
		_ = json.Unmarshal(q.Params[0], &desc)
	}
	if q.Method == "getdescriptorinfo" || q.Method == "deriveaddresses" {
		c.descs = append(c.descs, q.Method+" "+desc)
	}
	c.mu2.Unlock()
	switch {
	case q.Method == fail:
		c.mu.Lock()
		c.calls[q.Method]++
		c.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		if failCode == 0 {
			failCode = -5
		}
		// 실제 코어처럼 문구에 넘겨받은 descriptor(키)를 담는다.
		msg, _ := json.Marshal("fake core failure: key '" + desc + "' is not valid")
		_, _ = fmt.Fprintf(w, `{"result":null,"error":{"code":%d,"message":%s},"id":1}`, failCode, msg)
	case q.Method == "validateaddress":
		c.mu.Lock()
		c.calls[q.Method]++
		c.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"result":{"isvalid":%t,"address":%q},"error":null,"id":1}`,
			strings.HasPrefix(strings.ToLower(desc), "fake"), strings.ToLower(desc))
	case q.Method == "getdescriptorinfo":
		c.mu.Lock()
		c.calls[q.Method]++
		c.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"result":{"descriptor":%q,"checksum":"abcdefgh","isrange":true,"issolvable":true,"hasprivatekeys":%t},"error":null,"id":1}`,
			desc+"#abcdefgh", hasPriv)
	case q.Method == "deriveaddresses":
		time.Sleep(delay)
		c.mu.Lock()
		c.calls[q.Method]++
		c.mu.Unlock()
		var rng [2]int
		_ = json.Unmarshal(q.Params[1], &rng)
		sum := sha256.Sum256([]byte(desc))
		var out []string
		for i := rng[0]; i <= rng[1]; i++ {
			out = append(out, fmt.Sprintf("fake%s%02d", hex.EncodeToString(sum[:4]), i))
		}
		if short {
			out = out[:len(out)-1]
		}
		b, _ := json.Marshal(out)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"result":%s,"error":null,"id":1}`, b)
	default:
		r2 := httptest.NewRequest("POST", "/", bytes.NewReader(buf.Bytes()))
		r2.Host = testHost
		r2.Header = r.Header.Clone()
		c.fakeCore.serve(w, r2)
	}
}

type acctEnv struct {
	*rpcEnv
	core *acctCore
	logs *bytes.Buffer
}

func newAcctEnv(t *testing.T, withRPC bool) *acctEnv {
	box, err := secret.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	e := newSeeded(t, func(o *Options) {
		o.Secrets = box
		o.Log = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	re := &rpcEnv{env: e, tok: e.session()}
	ae := &acctEnv{rpcEnv: re, core: newAcctCore(t), logs: logs}
	if withRPC {
		ae.saveRPC(t)
	}
	return ae
}

func (e *acctEnv) saveRPC(t *testing.T) {
	r := e.post(rpcValues("127.0.0.1", e.core.port(), fakeUser, fakePass))
	wantLocation(t, "RPC 저장", r, 303, "/settings")
}

func (e *acctEnv) reg(f url.Values) (*http.Response, string) {
	r := e.do(req{method: "POST", path: "/accounts", token: e.tok, form: f})
	return r, bodyOf(r)
}

func (e *acctEnv) count(t *testing.T) int {
	var n int
	if err := e.s.opts.DB.QueryRow(`SELECT count(*) FROM accounts`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func acctForm(key string) url.Values {
	return url.Values{"label": {"시험 계정"}, "script_type": {"native_segwit"}, "xpub": {key},
		"fingerprint": {"d34db33f"}, "path": {"84h/1h/0h"}}
}

func idFrom(t *testing.T, r *http.Response) string {
	t.Helper()
	m := regexp.MustCompile(`^/accounts/([1-9][0-9]*)$`).FindStringSubmatch(r.Header.Get("Location"))
	if r.StatusCode != 303 || m == nil {
		t.Fatalf("등록 응답 %d %q", r.StatusCode, r.Header.Get("Location"))
	}
	return m[1]
}

func wantErrDiv(t *testing.T, what, body, contains string) {
	t.Helper()
	if !strings.Contains(body, `<div id="form-error" role="alert">`) {
		t.Fatalf("%s: form-error가 없다", what)
	}
	if contains != "" && !strings.Contains(body, contains) {
		t.Fatalf("%s: %q가 없다", what, contains)
	}
}

func TestAccountRegisterSuccess(t *testing.T) {
	e := newAcctEnv(t, true)
	tpub := extKey(verTpubHex, 3, hard)
	f := acctForm(tpub)
	f.Set("fingerprint", "D34DB33F")
	f.Set("path", "m/84'/1'/0'")
	f.Set("label", "  시험 계정  ")
	r, _ := e.reg(f)
	id := idFrom(t, r)

	var label, xpub, fp, path, de, di string
	if err := e.s.opts.DB.QueryRow(`SELECT label, xpub, master_fingerprint, account_path, desc_external, desc_internal FROM accounts WHERE id = ?`, id).
		Scan(&label, &xpub, &fp, &path, &de, &di); err != nil {
		t.Fatal(err)
	}
	if label != "시험 계정" || xpub != tpub || fp != "d34db33f" || path != "84h/1h/0h" {
		t.Fatalf("행 %q %q %q", label, fp, path)
	}
	wantDe := "wpkh([d34db33f/84h/1h/0h]" + tpub + "/0/*)#abcdefgh"
	wantDi := "wpkh([d34db33f/84h/1h/0h]" + tpub + "/1/*)#abcdefgh"
	if de != wantDe || di != wantDi {
		t.Fatalf("descriptor %q %q", de, di)
	}
	// deriveaddresses에도 돌려받은 descriptor를 썼다.
	var gotDerive []string
	for _, d := range e.core.descs {
		if strings.HasPrefix(d, "deriveaddresses ") {
			gotDerive = append(gotDerive, strings.TrimPrefix(d, "deriveaddresses "))
		}
	}
	if len(gotDerive) != 2 || gotDerive[0] != wantDe || gotDerive[1] != wantDi {
		t.Fatalf("deriveaddresses 입력 %v", gotDerive)
	}
	var n, s int
	_ = e.s.opts.DB.QueryRow(`SELECT count(*) FROM addresses WHERE account_id = ?`, id).Scan(&n)
	_ = e.s.opts.DB.QueryRow(`SELECT count(*) FROM sync_state WHERE account_id = ?`, id).Scan(&s)
	if n != 20 || s != 1 {
		t.Fatalf("addresses %d, sync_state %d", n, s)
	}
	if strings.Contains(e.logs.String(), tpub) || strings.Contains(e.logs.String(), "fake") {
		t.Fatal("로그에 키나 주소가 있다")
	}

	// 키 출처를 xpub 칸에 붙이고 vpub 겉모양으로 넣는다(다른 주소 종류라 중복이 아니다).
	vpub := extKey(verVpubHex, 3, hard)
	f2 := acctForm("[d34db33f/84h/1h/0h]" + vpub)
	f2.Set("script_type", "native_segwit")
	f2.Del("fingerprint")
	f2.Del("path")
	r2, b2 := e.reg(f2)
	wantStatus(t, "vpub 같은 키", r2, 400)
	wantErrDiv(t, "중복", b2, "이미 등록한 계정이다(시험 계정)")

	f3 := acctForm("[d34db33f/84h/1h/0h]" + tpub)
	f3.Set("script_type", "legacy")
	f3.Set("label", "레거시")
	f3.Del("fingerprint")
	f3.Del("path")
	idFrom(t, func() *http.Response { r, _ := e.reg(f3); return r }())
	if e.count(t) != 2 {
		t.Fatalf("계정 수 %d", e.count(t))
	}
}

func TestAccountNoRPC(t *testing.T) {
	e := newAcctEnv(t, false)
	code, body := e.get("/accounts/new")
	if code != 200 || !strings.Contains(body, "먼저 설정에서 RPC를 저장한다") || !strings.Contains(body, `href="/settings"`) {
		t.Fatalf("GET /accounts/new %d", code)
	}
	r, b := e.reg(acctForm(extKey(verTpubHex, 3, hard)))
	wantStatus(t, "RPC 없음", r, 400)
	wantErrDiv(t, "RPC 없음", b, "먼저 설정에서 RPC를 저장한다")
	if !strings.Contains(b, `href="/settings"`) || e.count(t) != 0 {
		t.Fatal("링크나 계정 수")
	}
}

func TestAccountNewForm(t *testing.T) {
	e := newAcctEnv(t, true)
	_, b := e.get("/accounts/new")
	for _, w := range []string{`name="label"`, `name="script_type"`, `name="xpub"`, `name="fingerprint"`, `name="path"`,
		`autocomplete="off"`, `spellcheck="false"`, "네이티브 세그윗(wpkh)", "네스티드 세그윗(sh-wpkh)", "레거시(pkh)",
		"니모닉이나 개인 키를 넣지 않는다", "[지문/경로]", `src="/static/js/app.js"`} {
		if !strings.Contains(b, w) {
			t.Errorf("등록 폼에 %q 없음", w)
		}
	}
	if strings.Contains(b, `id="form-error"`) {
		t.Error("오류가 없는데 form-error가 있다")
	}
	// 파생 경로 칸은 0번 계정 기본값으로 시작한다(testnet4 코인 번호 1).
	if !strings.Contains(b, `name="path" value="84h/1h/0h"`) || !strings.Contains(b, `data-coin="1"`) {
		t.Error("파생 경로 기본값이 없다")
	}
}

func TestDefaultPath(t *testing.T) {
	for _, c := range []struct{ st, net, want string }{
		{account.NativeSegwit, "mainnet", "84h/0h/0h"},
		{account.NestedSegwit, "mainnet", "49h/0h/0h"},
		{account.Legacy, "mainnet", "44h/0h/0h"},
		{account.NativeSegwit, "testnet4", "84h/1h/0h"},
		{account.Legacy, "testnet4", "44h/1h/0h"},
		{account.NativeSegwit, "testnet4", "84h/1h/0h"},
	} {
		if got := defaultPath(c.st, c.net); got != c.want {
			t.Errorf("defaultPath(%s, %s) = %s, 기대 %s", c.st, c.net, got, c.want)
		}
	}
}

func TestAccountSecretRejected(t *testing.T) {
	e := newAcctEnv(t, true)
	tpub := extKey(verTpubHex, 3, hard)
	secrets := []string{
		extKey(verTprvHex, 3, hard),
		extKey(verXprvHex, 3, hard),
		"[d34db33f/84h/1h/0h]" + extKey(verTprvHex, 3, hard),
		"alpha bravo charlie delta echo foxtrot golf hotel india juliet kilo lima",
		"사과 바다 하늘 구름 나무 바람 강물 들판 노을 별빛 햇살 이슬",
		"c" + strings.Repeat("1", 51),
		strings.Repeat("0123456789abcdef", 4),
	}
	for i, sec := range secrets {
		r, b := e.reg(acctForm(sec))
		wantStatus(t, fmt.Sprintf("xpub 칸 %d", i), r, 400)
		wantErrDiv(t, "비밀값", b, account.SecretMessage)
		if strings.Contains(b, sec) || strings.Contains(b, url.QueryEscape(sec)) {
			t.Fatalf("응답에 입력이 남았다(%d)", i)
		}
		if !strings.Contains(b, `name="label" value=""`) || strings.Contains(b, "시험 계정") || strings.Contains(b, " selected") {
			t.Fatalf("폼이 비지 않았다(%d)", i)
		}
		if strings.Contains(e.logs.String(), sec) {
			t.Fatalf("로그에 입력이 있다(%d)", i)
		}
	}
	// 다른 칸에도 같은 검사를 한다.
	f := acctForm(tpub)
	f.Set("label", "ant bee cat dog elk fox gnu hen ibis jay kiwi lynx")
	r, b := e.reg(f)
	wantStatus(t, "label 니모닉", r, 400)
	wantErrDiv(t, "label", b, account.SecretMessage)
	f = acctForm(tpub)
	f.Set("path", extKey(verTprvHex, 3, hard))
	f.Set("extra", extKey(verXprvHex, 3, hard))
	r, b = e.reg(f)
	wantStatus(t, "path 비밀값", r, 400)
	wantErrDiv(t, "path", b, account.SecretMessage)
	if strings.Contains(b, "시험 계정") {
		t.Fatal("폼이 비지 않았다")
	}
	if e.count(t) != 0 {
		t.Fatal("계정이 저장됐다")
	}
	if e.core.count("getdescriptorinfo") != 0 {
		t.Fatal("비밀값 거부 전에 RPC를 불렀다")
	}
}

func TestAccountRejections(t *testing.T) {
	e := newAcctEnv(t, true)
	tpub := extKey(verTpubHex, 3, hard)
	type c struct {
		name string
		mod  func(url.Values)
		want string
	}
	for _, x := range []c{
		{"xpub 네트워크", func(f url.Values) { f.Set("xpub", extKey(verXpubHex, 3, hard)) }, "이 네트워크(testnet4)의 확장 공개 키가 아니다"},
		{"vpub를 legacy로", func(f url.Values) { f.Set("xpub", extKey(verVpubHex, 3, hard)); f.Set("script_type", "legacy") }, "vpub는 네이티브 세그윗 계정에만 쓴다"},
		{"upub를 native로", func(f url.Values) { f.Set("xpub", extKey(verUpubHex, 3, hard)) }, "upub는 네스티드 세그윗 계정에만 쓴다"},
		{"형식 아님", func(f url.Values) { f.Set("xpub", "tpubnotakey") }, "확장 공개 키 형식이 아니다"},
		{"키 출처 없음", func(f url.Values) { f.Del("fingerprint"); f.Del("path") }, "마스터 지문과 파생 경로를 넣는다"},
		{"지문 형식", func(f url.Values) { f.Set("fingerprint", "xyz12345") }, ""},
		{"경로 단계 부족", func(f url.Values) { f.Set("path", "84h/1h") }, "파생 경로의 단계 수(2)가 xpub의 깊이(3)와 다르다"},
		{"마지막 단계 다름", func(f url.Values) { f.Set("path", "84h/1h/1h") }, ""},
		{"xpub 칸과 지문 칸 다름", func(f url.Values) {
			f.Set("xpub", "[aaaaaaaa/84h/1h/0h]"+tpub)
		}, "xpub 칸의 키 출처와 마스터 지문, 파생 경로 칸의 값이 다르다"},
		{"label 빔", func(f url.Values) { f.Set("label", "   ") }, ""},
		{"label 제어 문자", func(f url.Values) { f.Set("label", "a\x07b") }, ""},
		{"label 61자", func(f url.Values) { f.Set("label", strings.Repeat("가", 61)) }, ""},
		{"script_type", func(f url.Values) { f.Set("script_type", "taproot") }, ""},
	} {
		f := acctForm(tpub)
		x.mod(f)
		r, b := e.reg(f)
		wantStatus(t, x.name, r, 400)
		wantErrDiv(t, x.name, b, x.want)
		if m := regexp.MustCompile(`(?s)<div id="form-error" role="alert">(.*?)</div>`).FindStringSubmatch(b); m == nil ||
			strings.Contains(m[1], tpub) || strings.Contains(m[1], "d34db33f") {
			t.Fatalf("%s: 오류 문구에 xpub나 지문을 되풀이했다", x.name)
		}
		// 키 칸은 넣은 값 그대로 다시 채운다.
		for _, k := range []string{"xpub", "fingerprint", "path"} {
			if v := strings.TrimSpace(f.Get(k)); !strings.Contains(b, `name="`+k+`" value="`+template.HTMLEscapeString(v)+`"`) {
				t.Errorf("%s: %s 칸이 다시 채워지지 않았다", x.name, k)
			}
		}
	}
	if e.count(t) != 0 || e.core.count("getdescriptorinfo") != 0 {
		t.Fatal("입력 오류인데 저장하거나 RPC를 불렀다")
	}
	// label이 틀리면 label을 비우고 script_type은 남긴다. label이 맞으면 label과 script_type을 남긴다.
	f := acctForm(tpub)
	f.Set("label", "   ")
	f.Set("script_type", "legacy")
	_, b := e.reg(f)
	if !strings.Contains(b, `name="label" value=""`) || !strings.Contains(b, `value="legacy" selected`) {
		t.Fatal("label 오류 때 다시 그린 폼")
	}
	f = acctForm(extKey(verXpubHex, 3, hard))
	_, b = e.reg(f)
	if !strings.Contains(b, `value="시험 계정"`) || !strings.Contains(b, `value="native_segwit" selected`) {
		t.Fatal("다른 오류 때 label과 script_type이 남지 않았다")
	}
}

func TestAccountRPCFailures(t *testing.T) {
	e := newAcctEnv(t, true)
	tpub := extKey(verTpubHex, 3, hard)

	e.core.mu2.Lock()
	e.core.hasPriv = true
	e.core.mu2.Unlock()
	r, b := e.reg(acctForm(tpub))
	wantStatus(t, "hasprivatekeys", r, 400)
	wantErrDiv(t, "hasprivatekeys", b, account.SecretMessage)
	if strings.Contains(b, "시험 계정") || strings.Contains(b, tpub) || strings.Contains(b, "d34db33f") || e.count(t) != 0 {
		t.Fatal("폼이 비지 않았거나 저장됐다")
	}

	for _, c := range []struct {
		method string
		code   int
		kind   corerpc.Kind
		want   string
	}{
		{"deriveaddresses", 0, corerpc.KindRPC, "deriveaddresses: RPC 오류(코드 -5)"},
		{"getdescriptorinfo", 0, corerpc.KindRPC, "getdescriptorinfo: RPC 오류(코드 -5)"},
		{"getdescriptorinfo", -28, corerpc.KindStarting, "getdescriptorinfo: 노드가 시작 중(코드 -28)"},
		{"deriveaddresses", -28, corerpc.KindStarting, "deriveaddresses: 노드가 시작 중(코드 -28)"},
	} {
		e.core.mu2.Lock()
		e.core.hasPriv, e.core.fail, e.core.failCode = false, c.method, c.code
		e.core.mu2.Unlock()
		logStart := len(e.logs.String())
		r, b = e.reg(acctForm(tpub))
		e.core.mu2.Lock()
		last := ""
		if n := len(e.core.descs); n > 0 {
			last = e.core.descs[n-1]
		}
		e.core.mu2.Unlock()
		if !strings.HasPrefix(last, c.method+" ") || !strings.Contains(last, tpub) {
			t.Fatalf("%s: 가짜 코어가 받은 마지막 입력에 키가 없다: %q", c.want, last)
		}
		wantStatus(t, c.want, r, 502)
		wantErrDiv(t, c.want, b, c.want)
		errText := regexp.MustCompile(`(?s)<div id="form-error" role="alert">(.*?)</div>`).FindStringSubmatch(b)
		if strings.Contains(b, "fake core failure") || strings.Contains(b, "is not valid") || errText == nil || strings.Contains(errText[1], tpub) ||
			strings.Count(b, tpub) != 1 || !strings.Contains(b, `name="xpub" value="`+tpub+`"`) || e.count(t) != 0 {
			t.Fatalf("%s: 코어 문구나 키가 응답에 있거나 저장됐다", c.want)
		}
		code := -5
		if c.code != 0 {
			code = c.code
		}
		newLog := e.logs.String()[logStart:]
		if !strings.Contains(newLog, "method="+c.method) || !strings.Contains(newLog, fmt.Sprintf("code=%d", code)) ||
			!strings.Contains(newLog, "kind="+strconv.Quote(c.kind.String())) ||
			strings.Contains(newLog, "fake core failure") || strings.Contains(newLog, "is not valid") || strings.Contains(newLog, tpub) {
			t.Fatalf("%s: RPC 실패 로그: %q", c.want, newLog)
		}
	}
	e.core.mu2.Lock()
	e.core.failCode = 0
	e.core.mu2.Unlock()

	e.core.mu2.Lock()
	e.core.fail, e.core.short = "", true
	e.core.mu2.Unlock()
	r, _ = e.reg(acctForm(tpub))
	wantStatus(t, "주소 9개", r, 502)

	// 노드가 죽어 있으면 같은 502다.
	e.core.srv.Close()
	r, b = e.reg(acctForm(tpub))
	wantStatus(t, "연결 실패", r, 502)
	wantErrDiv(t, "연결 실패", b, "연결 실패")
	if e.count(t) != 0 {
		t.Fatal("저장됐다")
	}
}

func (e *acctEnv) apiJSON(t *testing.T, path string, want int) map[string]any {
	t.Helper()
	r := e.do(req{method: "GET", path: path, token: e.tok})
	b := bodyOf(r)
	wantStatus(t, path, r, want)
	if ct := r.Header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("%s Content-Type %q", path, ct)
	}
	if r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("%s Cache-Control", path)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(b), &v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return v
}

func TestAccountPagesAndAPI(t *testing.T) {
	e := newAcctEnv(t, true)
	tpub := extKey(verTpubHex, 3, hard)

	// 계정이 없을 때
	v := e.apiJSON(t, "/api/accounts", 200)
	if list, ok := v["accounts"].([]any); !ok || len(list) != 0 {
		t.Fatalf("빈 목록 %v", v)
	}
	for _, p := range []string{"/accounts/1", "/accounts/0", "/accounts/-1", "/accounts/abc", "/accounts/01", "/accounts/+1"} {
		if code, _ := e.get(p); code != 404 {
			t.Errorf("GET %s %d", p, code)
		}
	}
	e.apiJSON(t, "/api/accounts/1", 404)
	e.apiJSON(t, "/api/accounts/x/addresses?branch=0", 404)

	r, _ := e.reg(acctForm(tpub))
	id := idFrom(t, r)

	code, page := e.get("/accounts/" + id)
	if code != 200 {
		t.Fatalf("계정 화면 %d", code)
	}
	for _, w := range []string{"시험 계정", tpub, "d34db33f", "84h/1h/0h", "#abcdefgh", "0.00000000 BTC", "0 sats", "첫 동기화 전",
		`data-index="9"`, `data-used="false"`, `action="/accounts/` + id + `/delete"`, `data-confirm="`} {
		if !strings.Contains(page, w) {
			t.Errorf("계정 화면에 %q 없음", w)
		}
	}
	if n := strings.Count(page, "data-address="); n != 20 {
		t.Errorf("주소 행 %d", n)
	}
	// 세그윗 계정(이 계정은 네이티브)의 요약에 «보내기» 링크가 있다(5.4절)
	if !strings.Contains(page, `<a href="/send?account=`+id+`"`) {
		t.Error("보내기 링크가 없다")
	}
	if strings.Contains(page, "/send/split") || strings.Contains(page, "/send/merge") {
		t.Error("뒤 장의 단추가 있다")
	}

	a := e.apiJSON(t, "/api/accounts/"+id, 200)
	for _, k := range []string{"id", "label", "script_type", "xpub", "master_fingerprint", "account_path", "descriptors", "balance", "sync", "can_send", "created_at"} {
		if _, ok := a[k]; !ok {
			t.Errorf("계정 객체에 %s 없음", k)
		}
	}
	sy := a["sync"].(map[string]any)
	if sy["state"] != "queued" || sy["first_sync_done"] != false || sy["checkpoint_height"] != nil || sy["checkpoint_hash"] != nil ||
		sy["last_synced_at"] != nil || sy["last_error"] != nil || a["can_send"] != true {
		t.Fatalf("sync %v", sy)
	}
	if lu := sy["last_used"].(map[string]any); lu["external"] != nil || lu["internal"] != nil {
		t.Fatalf("last_used %v", lu)
	}
	if ke := sy["keep_end"].(map[string]any); ke["external"] != float64(9) || ke["internal"] != float64(9) {
		t.Fatalf("keep_end %v", ke)
	}
	if we := sy["window_end"].(map[string]any); we["external"] != float64(999) {
		t.Fatalf("window_end %v", we)
	}
	if b := a["balance"].(map[string]any); b["total_sats"] != float64(0) {
		t.Fatalf("balance %v", b)
	}
	if d := a["descriptors"].(map[string]any); !strings.HasSuffix(d["external"].(string), "#abcdefgh") {
		t.Fatalf("descriptors %v", d)
	}
	if lst := e.apiJSON(t, "/api/accounts", 200)["accounts"].([]any); len(lst) != 1 {
		t.Fatal("목록")
	}

	// last_used: 한쪽만 있으면 다른 쪽은 null
	if _, err := e.s.opts.DB.Exec(`INSERT INTO utxos(account_id, txid, vout, value_sats, address, branch, idx, block_height) VALUES(?, 'tx', 0, 1, 'x', 1, 3, 5)`, id); err != nil {
		t.Fatal(err)
	}
	lu := e.apiJSON(t, "/api/accounts/"+id, 200)["sync"].(map[string]any)["last_used"].(map[string]any)
	if lu["external"] != nil || lu["internal"] != float64(3) {
		t.Fatalf("last_used %v", lu)
	}

	for br := 0; br <= 1; br++ {
		ad := e.apiJSON(t, fmt.Sprintf("/api/accounts/%s/addresses?branch=%d", id, br), 200)
		list := ad["addresses"].([]any)
		if ad["branch"] != float64(br) || len(list) != 10 {
			t.Fatalf("주소 응답 %v", ad)
		}
		first := list[0].(map[string]any)
		if first["index"] != float64(0) || first["used"] != false || first["address"] == "" {
			t.Fatalf("주소 행 %v", first)
		}
	}
	for _, q := range []string{"", "?branch=2", "?branch=", "?branch=x", "?branch=01"} {
		bad := e.apiJSON(t, "/api/accounts/"+id+"/addresses"+q, 400)
		if bad["error"] != "branch는 0 또는 1이다" {
			t.Errorf("branch %q: %v", q, bad)
		}
	}
	e.apiJSON(t, "/api/accounts/999/addresses?branch=0", 404)

	// 대시보드
	_, dash := e.get("/")
	if !strings.Contains(dash, `href="/accounts/`+id+`"`) || !strings.Contains(dash, "네이티브 세그윗(wpkh)") || !strings.Contains(dash, `href="/accounts/new"`) {
		t.Fatal("대시보드")
	}

	// 삭제: 새 ID는 더 크다
	dr := e.do(req{method: "POST", path: "/accounts/" + id + "/delete", token: e.tok})
	wantLocation(t, "삭제", dr, 303, "/")
	if code, _ := e.get("/accounts/" + id); code != 404 {
		t.Fatal("삭제 뒤 화면")
	}
	e.apiJSON(t, "/api/accounts/"+id, 404)
	wantStatus(t, "다시 삭제", e.do(req{method: "POST", path: "/accounts/" + id + "/delete", token: e.tok}), 404)
	var n int
	_ = e.s.opts.DB.QueryRow(`SELECT count(*) FROM addresses`).Scan(&n)
	if n != 0 {
		t.Fatalf("주소가 남았다 %d", n)
	}
	r, _ = e.reg(acctForm(tpub))
	id2 := idFrom(t, r)
	var a1, a2 int
	fmt.Sscan(id, &a1)
	fmt.Sscan(id2, &a2)
	if a2 <= a1 {
		t.Fatalf("새 ID %d가 %d보다 크지 않다", a2, a1)
	}
	if lst := e.apiJSON(t, "/api/accounts", 200)["accounts"].([]any); len(lst) != 1 {
		t.Fatal("목록")
	}

	// 세션 없음
	for _, p := range []string{"/accounts/new", "/accounts/1", "/api/accounts"} {
		r := e.do(req{method: "GET", path: p})
		if r.StatusCode != 303 && r.StatusCode != 401 {
			t.Errorf("세션 없이 %s %d", p, r.StatusCode)
		}
	}
	// 지우는 중인 계정은 404
	if _, err := e.s.opts.DB.Exec(`UPDATE accounts SET deleting = 1`); err != nil {
		t.Fatal(err)
	}
	e.apiJSON(t, "/api/accounts/"+id2, 404)
	r, b := e.reg(acctForm(tpub))
	wantStatus(t, "지우는 중 같은 키", r, 400)
	wantErrDiv(t, "지우는 중", b, "이미 등록한 계정이다(시험 계정)")
}

func TestStaticAppJS(t *testing.T) {
	e := newAcctEnv(t, false)
	r := e.do(req{method: "GET", path: "/static/js/app.js"})
	b := bodyOf(r)
	if r.StatusCode != 200 || !strings.Contains(r.Header.Get("Content-Type"), "javascript") ||
		!strings.Contains(b, "data-confirm") || !strings.Contains(b, "window.confirm") {
		t.Fatalf("app.js %d %q", r.StatusCode, r.Header.Get("Content-Type"))
	}
}

func TestRPCFormSecretRejected(t *testing.T) {
	f := newFakeCore(t)
	e := newRPCEnv(t)
	for i, sec := range []string{
		extKey(verTprvHex, 3, hard),
		"alpha bravo charlie delta echo foxtrot golf hotel india juliet kilo lima",
		"c" + strings.Repeat("1", 51),
	} {
		for _, field := range []string{"username", "cookie_file", "port", "x_other"} {
			v := rpcValues("127.0.0.1", f.port(), fakeUser, fakePass)
			v.Set(field, sec)
			r := e.post(v)
			b := bodyOf(r)
			wantStatus(t, fmt.Sprintf("%s %d", field, i), r, 400)
			wantErrDiv(t, field, b, account.SecretMessage)
			if strings.Contains(b, sec) || strings.Contains(b, fakeUser) || strings.Contains(b, fakePass) {
				t.Fatalf("응답에 입력이 남았다(%s %d)", field, i)
			}
			if !regexp.MustCompile(`name="username" value=""`).MatchString(b) || !strings.Contains(b, `name="port" inputmode="numeric" value=""`) {
				t.Fatalf("RPC 폼이 비지 않았다(%s %d)", field, i)
			}
			e.wantNotSaved(t)
		}
	}
	if f.count("getblockchaininfo") != 0 {
		t.Fatal("비밀값 거부 전에 RPC를 불렀다")
	}
	// 비밀번호 칸은 검사하지 않는다.
	v := rpcValues("127.0.0.1", f.port(), fakeUser, fakePass)
	v.Set("password", fakePass)
	wantLocation(t, "정상 저장", e.post(v), 303, "/settings")
}

func TestFormatSats(t *testing.T) {
	for in, want := range map[int64]string{
		0: "0 sats", 999: "999 sats", 1000: "1,000 sats", 12345678: "12,345,678 sats",
		100000000: "100,000,000 sats", -1: "-1 sats", -999: "-999 sats", -1000: "-1,000 sats", -12345678: "-12,345,678 sats",
		9223372036854775807: "9,223,372,036,854,775,807 sats", -9223372036854775808: "-9,223,372,036,854,775,808 sats",
	} {
		if got := formatSats(in); got != want {
			t.Errorf("formatSats(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestBodyLimitDeleteAndLogout(t *testing.T) {
	e := newAcctEnv(t, true)
	r, _ := e.reg(acctForm(extKey(verTpubHex, 3, hard)))
	id := idFrom(t, r)
	big := strings.Repeat("a", defaultBodyLimit+1)
	// Content-Length가 상한을 넘는다.
	wantStatus(t, "삭제 413", e.do(req{method: "POST", path: "/accounts/" + id + "/delete", token: e.tok, body: big}), 413)
	if e.count(t) != 1 {
		t.Fatal("413인데 계정이 지워졌다")
	}
	// Content-Length 없이(chunked) 읽은 바이트가 상한을 넘는다.
	rq := httptest.NewRequest("POST", "/accounts/"+id+"/delete", io.NopCloser(strings.NewReader(big)))
	rq.Host = testHost
	rq.ContentLength = -1
	rq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rq.AddCookie(&http.Cookie{Name: "watchdog_session_testnet4", Value: e.tok})
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, rq)
	if rec.Code != 413 || e.count(t) != 1 {
		t.Fatalf("길이 없는 삭제 %d", rec.Code)
	}
	wantStatus(t, "로그아웃 413", e.do(req{method: "POST", path: "/logout", token: e.tok, body: big}), 413)
	if code, _ := e.get("/accounts/" + id); code != 200 {
		t.Fatalf("세션이 지워졌다 %d", code)
	}
	wantLocation(t, "정상 삭제", e.do(req{method: "POST", path: "/accounts/" + id + "/delete", token: e.tok}), 303, "/")
}
