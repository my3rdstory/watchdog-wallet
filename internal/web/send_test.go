package web

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"watchdog-wallet/internal/corerpc"
	"watchdog-wallet/internal/store"
)

// sendCore는 전송 화면이 부르는 RPC를 흉내 내는 가짜 코어다. 나머지는 acctCore가 받는다.
type sendCore struct {
	*acctCore
	srv2 *httptest.Server

	mu3        sync.Mutex
	failMethod string // 이 메서드는 RPC 오류를 돌려준다(문구에 받은 주소를 담는다)
	failCode   int
	minFee     string // mempoolminfee(BTC/kvB)
	feerate    string // 비어 있지 않으면 estimatesmartfee가 이 feerate를 돌려준다
	onDerive   func() // deriveaddresses를 받을 때 부른다

	db        *sql.DB // 가짜 decodepsbt가 키 출처를 채울 때 읽는다
	psbtMode  string  // "noderivs"면 decodepsbt가 bip32_derivs를 빼고, "badfee"면 수수료를 틀리게 한다
	psbtCalls []string
	rpcLog    []string          // 받은 RPC 이름 전부
	updParams []json.RawMessage // utxoupdatepsbt가 받은 마지막 인자

	// testmempoolaccept와 sendrawtransaction
	mpReject   string   // 비어 있지 않으면 testmempoolaccept가 allowed 거짓과 이 reject-reason을 돌려준다
	mpParams   []string // testmempoolaccept가 받은 params 전체(JSON 글자)
	sendParams []string // sendrawtransaction이 받은 params 전체
	onSend     func()   // sendrawtransaction을 받았을 때 응답 전에 부른다
	sendTxID   string   // 비어 있지 않으면 sendrawtransaction이 이 거래 ID를 돌려준다
}

type fakePSBT struct {
	Version int `json:"version"` // 0이면 PSBT 버전 0, 2이면 인자를 빠뜨려 코어 기본값이 된 버전 2
	Ins     []struct {
		TxID string
		Vout int
	} `json:"ins"`
	Outs []struct {
		Addr string
		Sats int64
	} `json:"outs"`
}

// psbtReply는 createpsbt, utxoupdatepsbt, decodepsbt를 흉내 낸다. «PSBT»는 입력과 출력을 담은 JSON의 base64다.
func (c *sendCore) psbtReply(method string, params []json.RawMessage, mode string) (any, bool) {
	c.mu3.Lock()
	c.psbtCalls = append(c.psbtCalls, method)
	c.mu3.Unlock()
	switch method {
	case "createpsbt":
		// 코어 32.1의 기본은 PSBT 버전 2다. 와치독 월렛은 `0 true 2 0`을 꼭 넘겨야 한다.
		var ins []struct {
			TxID string `json:"txid"`
			Vout int    `json:"vout"`
		}
		var outs []map[string]json.Number
		_ = json.Unmarshal(params[0], &ins)
		_ = json.Unmarshal(params[1], &outs)
		var f fakePSBT
		if !createPSBTArgsOK(params) {
			f.Version = 2
		}
		for _, i := range ins {
			f.Ins = append(f.Ins, struct {
				TxID string
				Vout int
			}{i.TxID, i.Vout})
		}
		for _, o := range outs {
			for k, v := range o {
				n, _ := corerpc.ParseBTC(v)
				f.Outs = append(f.Outs, struct {
					Addr string
					Sats int64
				}{k, n})
			}
		}
		b, _ := json.Marshal(f)
		return base64.StdEncoding.EncodeToString(b), true
	case "utxoupdatepsbt":
		c.mu3.Lock()
		c.updParams = params
		c.mu3.Unlock()
		var s string
		_ = json.Unmarshal(params[0], &s)
		return s, true
	case "decodepsbt":
		var s string
		_ = json.Unmarshal(params[0], &s)
		raw, _ := base64.StdEncoding.DecodeString(s)
		var f fakePSBT
		_ = json.Unmarshal(raw, &f)
		return c.decoded(f, mode), true
	}
	return nil, false
}

func createPSBTArgsOK(params []json.RawMessage) bool {
	return len(params) == 6 && string(params[2]) == "0" && string(params[3]) == "true" &&
		string(params[4]) == "2" && string(params[5]) == "0"
}

func (c *sendCore) decoded(f fakePSBT, mode string) map[string]any {
	if f.Version == 2 {
		// 버전 2 꼴: 최상위 tx가 없다.
		return map[string]any{"psbt_version": 2, "tx_version": 2, "fallback_locktime": 0,
			"input_count": len(f.Ins), "output_count": len(f.Outs), "inputs": []any{}, "outputs": []any{}}
	}
	type spk = map[string]any
	deriv := func(fp, path string) []any {
		if mode == "noderivs" {
			return nil
		}
		return []any{map[string]any{"pubkey": "02" + strings.Repeat("11", 32), "master_fingerprint": fp, "path": path}}
	}
	var vin, vout, inputs, outputs []any
	var sum int64
	nested := false
	for _, i := range f.Ins {
		var sats int64
		var addr, st, fp, ap string
		var br, ix int
		err := c.db.QueryRow(`SELECT u.value_sats, u.address, u.branch, u.idx, a.script_type, a.master_fingerprint, a.account_path
FROM utxos u JOIN accounts a ON a.id = u.account_id WHERE u.txid = ? AND u.vout = ?`, i.TxID, i.Vout).Scan(&sats, &addr, &br, &ix, &st, &fp, &ap)
		if err != nil {
			continue
		}
		nested = st == "nested_segwit"
		sum += sats
		vin = append(vin, map[string]any{"txid": i.TxID, "vout": i.Vout, "sequence": 4294967293})
		in := map[string]any{"witness_utxo": map[string]any{"amount": json.Number(corerpc.FormatBTC(sats)),
			"scriptPubKey": spk{"hex": "0014" + strings.Repeat("ab", 20), "address": addr}},
			"bip32_derivs": deriv(fp, fmt.Sprintf("m/%s/%d/%d", ap, br, ix))}
		if nested {
			in["redeem_script"] = spk{"hex": "0014" + strings.Repeat("cd", 20)}
		}
		inputs = append(inputs, in)
	}
	var out int64
	for n, o := range f.Outs {
		out += o.Sats
		vout = append(vout, map[string]any{"value": json.Number(corerpc.FormatBTC(o.Sats)), "n": n,
			"scriptPubKey": spk{"hex": "0014" + strings.Repeat("ab", 20), "address": o.Addr}})
		po := map[string]any{}
		var br, ix int
		var fp, ap string
		if err := c.db.QueryRow(`SELECT d.branch, d.idx, a.master_fingerprint, a.account_path FROM addresses d JOIN accounts a ON a.id = d.account_id
WHERE d.address = ?`, o.Addr).Scan(&br, &ix, &fp, &ap); err == nil {
			if dv := deriv(fp, fmt.Sprintf("m/%s/%d/%d", ap, br, ix)); dv != nil {
				po["bip32_derivs"] = dv
			}
			if nested {
				po["redeem_script"] = spk{"hex": "0014" + strings.Repeat("cd", 20)}
			}
		}
		outputs = append(outputs, po)
	}
	fee := sum - out
	if mode == "badfee" {
		fee++
	}
	return map[string]any{"psbt_version": 0, "tx": map[string]any{"version": 2, "locktime": 0, "vin": vin, "vout": vout}, "inputs": inputs, "outputs": outputs,
		"fee": json.Number(corerpc.FormatBTC(fee))}
}

func newSendCore(t *testing.T, base *acctCore) *sendCore {
	c := &sendCore{acctCore: base, minFee: "0.00000100", failCode: -5}
	c.srv2 = httptest.NewServer(http.HandlerFunc(c.serve3))
	t.Cleanup(c.srv2.Close)
	return c
}

func (c *sendCore) port2() int {
	u, _ := url.Parse(c.srv2.URL)
	n, _ := strconv.Atoi(u.Port())
	return n
}

func (c *sendCore) serve3(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var q struct {
		Method string            `json:"method"`
		Params []json.RawMessage `json:"params"`
	}
	_ = json.Unmarshal(body, &q)
	var arg string
	if len(q.Params) > 0 {
		_ = json.Unmarshal(q.Params[0], &arg)
	}
	c.mu3.Lock()
	c.rpcLog = append(c.rpcLog, q.Method)
	failM, code, minFee, feerate, hook, mode := c.failMethod, c.failCode, c.minFee, c.feerate, c.onDerive, c.psbtMode
	c.mu3.Unlock()
	out := func(format string, a ...any) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, format, a...)
	}
	switch {
	case q.Method == failM:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		msg, _ := json.Marshal("fake core failure: " + arg + string(body))
		_, _ = fmt.Fprintf(w, `{"result":null,"error":{"code":%d,"message":%s},"id":1}`, code, msg)
	case q.Method == "createpsbt" || q.Method == "utxoupdatepsbt" || q.Method == "decodepsbt":
		res, _ := c.psbtReply(q.Method, q.Params, mode)
		b, _ := json.Marshal(res)
		out(`{"result":%s,"error":null,"id":1}`, b)
	case q.Method == "finalizepsbt" || q.Method == "decoderawtransaction":
		res := c.signedReply(q.Method, arg)
		b, _ := json.Marshal(res)
		out(`{"result":%s,"error":null,"id":1}`, b)
	case q.Method == "testmempoolaccept" || q.Method == "sendrawtransaction":
		c.mu3.Lock()
		raw, _ := json.Marshal(q.Params)
		reject, badID, onSend := c.mpReject, c.sendTxID, c.onSend
		if q.Method == "testmempoolaccept" {
			c.mpParams = append(c.mpParams, string(raw))
		} else {
			c.sendParams = append(c.sendParams, string(raw))
		}
		c.mu3.Unlock()
		if q.Method == "sendrawtransaction" {
			if onSend != nil {
				onSend()
			}
			id := badID
			if id == "" {
				sum := sha256.Sum256([]byte(arg))
				id = hex.EncodeToString(sum[:])
			}
			out(`{"result":%q,"error":null,"id":1}`, id)
			break
		}
		if reject != "" {
			b, _ := json.Marshal(reject)
			out(`{"result":[{"txid":"x","allowed":false,"reject-reason":%s}],"error":null,"id":1}`, b)
			break
		}
		out(`{"result":[{"txid":"x","allowed":true,"vsize_bip141":141,"vsize":999,"fees":{"base":0.00000353}}],"error":null,"id":1}`)
	case q.Method == "validateaddress":
		ok := strings.HasPrefix(strings.ToLower(arg), "fake")
		norm := strings.ToLower(arg) // 코어는 대문자 bech32를 소문자 주소로 돌려준다
		spk := ""
		if ok {
			spk = `,"scriptPubKey":"0014` + strings.Repeat("ab", 20) + `"`
		}
		out(`{"result":{"isvalid":%t,"address":%q%s},"error":null,"id":1}`, ok, norm, spk)
	case q.Method == "estimatesmartfee":
		if feerate != "" {
			out(`{"result":{"feerate":%s,"blocks":3},"error":null,"id":1}`, feerate)
		} else {
			out(`{"result":{"errors":["Insufficient data or no feerate found"],"blocks":3},"error":null,"id":1}`)
		}
	case q.Method == "getmempoolinfo":
		out(`{"result":{"loaded":true,"size":0,"mempoolminfee":%s,"minrelaytxfee":0.00000100},"error":null,"id":1}`, minFee)
	default:
		if q.Method == "deriveaddresses" && hook != nil {
			hook()
		}
		r2 := httptest.NewRequest("POST", "/", bytes.NewReader(body))
		r2.Host = testHost
		r2.Header = r.Header.Clone()
		c.acctCore.serve2(w, r2)
	}
}

func (c *sendCore) set(f func(*sendCore)) {
	c.mu3.Lock()
	defer c.mu3.Unlock()
	f(c)
}

type sendEnv struct {
	*acctEnv
	sc     *sendCore
	native int64
	nested int64
	legacy int64
	desc1  string // 네이티브 계정의 잔돈 descriptor
	dest   string
}

func tx64(n int) string { return fmt.Sprintf("%064x", n) }

func newSendEnv(t *testing.T) *sendEnv {
	t.Helper()
	e := newAcctEnv(t, false)
	sc := newSendCore(t, e.core)
	r := e.post(rpcValues("127.0.0.1", sc.port2(), fakeUser, fakePass))
	wantLocation(t, "RPC 저장", r, 303, "/settings")
	se := &sendEnv{acctEnv: e, sc: sc, dest: "fakedestination00"}
	sc.db = e.s.opts.DB
	se.native = syncAcct(t, e, 0)
	se.nested = syncAcct(t, e, 1)
	se.legacy = syncAcct(t, e, 2)
	if err := e.s.opts.DB.QueryRow(`SELECT desc_internal FROM accounts WHERE id = ?`, se.native).Scan(&se.desc1); err != nil {
		t.Fatal(err)
	}
	return se
}

// utxo는 입금 주소 0번의 출력 하나를 넣는다. height가 0이면 미확인이다.
func (e *sendEnv) utxo(t *testing.T, acct int64, n int, vout int, sats int64, height int) string {
	t.Helper()
	var addr string
	if err := e.s.opts.DB.QueryRow(`SELECT address FROM addresses WHERE account_id = ? AND branch = 0 AND idx = 0`, acct).Scan(&addr); err != nil {
		t.Fatal(err)
	}
	var h any
	if height > 0 {
		h = height
	}
	if _, err := e.s.opts.DB.Exec(`INSERT INTO utxos (account_id, txid, vout, value_sats, address, branch, idx, block_height) VALUES (?, ?, ?, ?, ?, 0, 0, ?)`,
		acct, tx64(n), vout, sats, addr, h); err != nil {
		t.Fatal(err)
	}
	return tx64(n) + ":" + strconv.Itoa(vout)
}

func (e *sendEnv) form(acct int64, amount, rate string) url.Values {
	return url.Values{"account_id": {strconv.FormatInt(acct, 10)}, "to_address": {e.dest},
		"amount_sats": {amount}, "fee_rate_sat_vb": {rate}}
}

func (e *sendEnv) postDraft(f url.Values) (*http.Response, string) {
	r := e.do(req{method: "POST", path: "/send/drafts", token: e.tok, form: f})
	return r, bodyOf(r)
}

func (e *sendEnv) getp(p string) (*http.Response, string) {
	r := e.do(req{method: "GET", path: p, token: e.tok})
	return r, bodyOf(r)
}

func (e *sendEnv) draftCount(t *testing.T) int {
	t.Helper()
	var n int
	if err := e.s.opts.DB.QueryRow(`SELECT count(*) FROM drafts`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

var draftLocRe = regexp.MustCompile(`^/send/drafts/([1-9][0-9]*)$`)

func (e *sendEnv) mustCreate(t *testing.T, f url.Values) int64 {
	t.Helper()
	r, body := e.postDraft(f)
	if r.StatusCode != 303 {
		t.Fatalf("초안 만들기 %d %s", r.StatusCode, body)
	}
	m := draftLocRe.FindStringSubmatch(r.Header.Get("Location"))
	if m == nil {
		t.Fatalf("Location %q", r.Header.Get("Location"))
	}
	id, _ := strconv.ParseInt(m[1], 10, 64)
	return id
}

type apiDraftT struct {
	ID            int64           `json:"id"`
	AccountID     int64           `json:"account_id"`
	Kind          string          `json:"kind"`
	Status        string          `json:"status"`
	FeeRate       json.RawMessage `json:"fee_rate_sat_vb"`
	VsizeEstimate int64           `json:"vsize_estimate"`
	FeeSats       int64           `json:"fee_sats"`
	Inputs        []apiDraftIn    `json:"inputs"`
	Outputs       []apiDraftOut   `json:"outputs"`
	UnsignedPSBT  *string         `json:"unsigned_psbt"`
	SingleQR      *bool           `json:"single_qr"`
	BBQr          json.RawMessage `json:"bbqr"`
	TxID          *string         `json:"txid"`
	BroadcastAt   *string         `json:"broadcast_at"`
}

func (e *sendEnv) apiDraft(t *testing.T, id int64) (apiDraftT, string) {
	t.Helper()
	r, body := e.getp("/api/drafts/" + strconv.FormatInt(id, 10))
	wantStatus(t, "api 초안", r, 200)
	if ct := r.Header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type %q", ct)
	}
	if cc := r.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control %q", cc)
	}
	var d apiDraftT
	if err := json.Unmarshal([]byte(body), &d); err != nil {
		t.Fatal(err)
	}
	return d, body
}

func TestSendLegacyRejected(t *testing.T) {
	e := newSendEnv(t)
	r, body := e.getp("/send?account=" + strconv.FormatInt(e.legacy, 10))
	wantStatus(t, "레거시 GET", r, 400)
	wantErrDiv(t, "레거시 GET", body, "레거시 계정은 전송을 지원하지 않는다")
	if strings.Contains(body, `name="to_address"`) {
		t.Fatal("레거시 화면에 폼이 있다")
	}
	r, body = e.postDraft(e.form(e.legacy, "1000", "2.5"))
	wantStatus(t, "레거시 POST", r, 400)
	wantErrDiv(t, "레거시 POST", body, "레거시 계정은 전송을 지원하지 않는다")
	if e.draftCount(t) != 0 {
		t.Fatal("초안이 생겼다")
	}
}

func TestSendLinkOnAccountPage(t *testing.T) {
	e := newSendEnv(t)
	for _, c := range []struct {
		id   int64
		want bool
	}{{e.native, true}, {e.nested, true}, {e.legacy, false}} {
		_, body := e.getp("/accounts/" + strconv.FormatInt(c.id, 10))
		has := strings.Contains(body, `<a href="/send?account=`+strconv.FormatInt(c.id, 10)+`"`)
		if has != c.want {
			t.Fatalf("계정 %d: 보내기 링크 %v, 기대 %v", c.id, has, c.want)
		}
	}
}

func TestSendGetAccountErrors(t *testing.T) {
	e := newSendEnv(t)
	for _, p := range []string{"/send", "/send?account=x", "/send?account=1.5", "/send?account=-1"} {
		r, body := e.getp(p)
		wantStatus(t, p, r, 400)
		wantErrDiv(t, p, body, "")
	}
	r, _ := e.getp("/send?account=999")
	wantStatus(t, "없는 계정", r, 404)
	id := strconv.FormatInt(e.native, 10)
	for _, p := range []string{
		"/send?account=" + id + "&utxo=zz",
		"/send?account=" + id + "&utxo=" + strings.ToUpper(tx64(10)) + ":0",
		"/send?account=" + id + "&utxo=" + tx64(10) + ":-1",
		"/send?account=" + id + "&utxo=" + tx64(10) + ":0&utxo=" + tx64(10) + ":0",
	} {
		r, body := e.getp(p)
		wantStatus(t, p, r, 400)
		wantErrDiv(t, p, body, "")
	}
}

var feeValueRe = regexp.MustCompile(`name="fee_rate_sat_vb" value="([^"]*)"`)

func TestSendGetFormAndSuggestion(t *testing.T) {
	e := newSendEnv(t)
	id := strconv.FormatInt(e.native, 10)
	u := e.utxo(t, e.native, 1, 0, 1000000, 10)
	r, body := e.getp("/send?account=" + id + "&utxo=" + u)
	wantStatus(t, "전송 화면", r, 200)
	m := feeValueRe.FindStringSubmatch(body)
	if m == nil || m[1] != "0.1" {
		t.Fatalf("수수료율 칸 %v", m)
	}
	if !strings.Contains(body, "추정값이 없어 노드의 최소 수수료율을 채웠다") {
		t.Fatal("출처 문구가 없다")
	}
	if !strings.Contains(body, `<input type="hidden" name="utxo" value="`+u+`">`) || !strings.Contains(body, `<input type="hidden" name="account_id" value="`+id+`">`) {
		t.Fatal("hidden 입력이 없다")
	}
	// 추정값이 있으면 mempoolminfee로 올린다
	e.sc.set(func(c *sendCore) { c.feerate = "0.00003000"; c.minFee = "0.00001000" })
	_, body = e.getp("/send?account=" + id)
	if m := feeValueRe.FindStringSubmatch(body); m == nil || m[1] != "3" {
		t.Fatalf("추정값 %v", m)
	}
	_, js := e.getp("/api/fee-rate?account=" + id)
	var fr struct {
		Rate   json.RawMessage `json:"fee_rate_sat_vb"`
		Source string          `json:"source"`
		Min    json.RawMessage `json:"mempoolminfee_sat_vb"`
		Conf   int             `json:"conf_target"`
	}
	if err := json.Unmarshal([]byte(js), &fr); err != nil {
		t.Fatal(err)
	}
	if string(fr.Rate) != "3" || fr.Source != "estimatesmartfee" || string(fr.Min) != "1" || fr.Conf != 3 {
		t.Fatalf("fee-rate %s", js)
	}
	// 오류
	r, _ = e.getp("/api/fee-rate")
	wantStatus(t, "account 없음", r, 400)
	r, _ = e.getp("/api/fee-rate?account=abc")
	wantStatus(t, "account 글자", r, 400)
	r, _ = e.getp("/api/fee-rate?account=999")
	wantStatus(t, "없는 계정", r, 404)
}

func TestSendNoRPCSettings(t *testing.T) {
	e := newSendEnv(t)
	id := strconv.FormatInt(e.native, 10)
	e.utxo(t, e.native, 1, 0, 1000000, 10)
	if _, err := e.s.opts.DB.Exec(`DELETE FROM rpc_settings`); err != nil {
		t.Fatal(err)
	}
	r, body := e.getp("/send?account=" + id)
	wantStatus(t, "RPC 없음 화면", r, 200)
	if m := feeValueRe.FindStringSubmatch(body); m == nil || m[1] != "" {
		t.Fatalf("수수료율 칸 %v", m)
	}
	if !strings.Contains(body, "노드에서 수수료율을 받지 못했다") {
		t.Fatal("none 문구가 없다")
	}
	_, js := e.getp("/api/fee-rate?account=" + id)
	if !strings.Contains(js, `"source":"none"`) || !strings.Contains(js, `"fee_rate_sat_vb":null`) {
		t.Fatalf("fee-rate %s", js)
	}
	r, body = e.postDraft(e.form(e.native, "1000", "2.5"))
	wantStatus(t, "RPC 없음 POST", r, 400)
	wantErrDiv(t, "RPC 없음", body, msgNoRPC)
	if e.draftCount(t) != 0 {
		t.Fatal("초안이 생겼다")
	}
}

func TestSendNodeDownStillRenders(t *testing.T) {
	e := newSendEnv(t)
	e.sc.srv2.Close()
	r, body := e.getp("/send?account=" + strconv.FormatInt(e.native, 10))
	wantStatus(t, "노드 끊김", r, 200)
	if m := feeValueRe.FindStringSubmatch(body); m == nil || m[1] != "" {
		t.Fatalf("수수료율 칸 %v", m)
	}
	r, body = e.postDraft(e.form(e.native, "1000", "2.5"))
	wantStatus(t, "노드 끊김 POST", r, 502)
	wantErrDiv(t, "노드 끊김", body, "validateaddress: 연결 실패")
}

func TestSendSecretRejected(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	secret := extKey(verTprvHex, 3, hard)
	f := e.form(e.native, "1000", "2.5")
	f.Set("to_address", secret)
	r, body := e.postDraft(f)
	wantStatus(t, "받는 주소 비밀값", r, 400)
	wantErrDiv(t, "비밀값", body, "니모닉이나 개인 키로 보이는 값은 받지 않는다")
	if strings.Contains(body, secret) || strings.Contains(e.logs.String(), secret) {
		t.Fatal("비밀값이 응답이나 로그에 남았다")
	}
	if strings.Contains(body, e.dest) {
		t.Fatal("다른 칸을 되풀이했다")
	}
	f = e.form(e.native, "1000", "2.5")
	f.Set("utxo", "["+secret+"]")
	r, body = e.postDraft(f)
	wantStatus(t, "utxo 비밀값", r, 400)
	wantErrDiv(t, "utxo 비밀값", body, "니모닉이나 개인 키로 보이는 값은 받지 않는다")
	if strings.Contains(body, secret) {
		t.Fatal("비밀값이 남았다")
	}
	f = e.form(e.native, "1000", "2.5")
	f.Set("account_id", secret)
	r, body = e.postDraft(f)
	wantStatus(t, "계정 칸 비밀값", r, 400)
	if strings.Contains(body, secret) || e.draftCount(t) != 0 {
		t.Fatal("남았다")
	}
}

func TestSendValidateAddressFailureHidesCore(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	for _, c := range []struct {
		code int
		want string
	}{{-5, "validateaddress: RPC 오류(코드 -5)"}, {-28, "validateaddress: 노드가 시작 중(코드 -28)"}} {
		e.sc.set(func(s *sendCore) { s.failMethod, s.failCode = "validateaddress", c.code })
		r, body := e.postDraft(e.form(e.native, "1000", "2.5"))
		wantStatus(t, "validateaddress 실패", r, 502)
		wantErrDiv(t, "validateaddress", body, c.want)
		if strings.Contains(body, "fake core failure") || !echoOnlyInField(body, e.dest) {
			t.Fatal("코어 문구나 주소가 본문에 있다")
		}
		if strings.Contains(e.logs.String(), "fake core failure") || strings.Contains(e.logs.String(), e.dest) {
			t.Fatal("로그에 코어 문구나 주소가 있다")
		}
	}
	if e.draftCount(t) != 0 {
		t.Fatal("초안이 생겼다")
	}
}

func TestSendBadInputs400(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	e.sc.set(func(c *sendCore) { c.minFee = "0.00002000" }) // 2 sat/vB
	cases := []struct {
		name string
		mod  func(url.Values)
		want string
	}{
		{"주소 아님", func(f url.Values) { f.Set("to_address", "notanaddress") }, "이 네트워크의 주소가 아니다"},
		{"주소 비움", func(f url.Values) { f.Set("to_address", "") }, "이 네트워크의 주소가 아니다"},
		{"금액 545", func(f url.Values) { f.Set("amount_sats", "545") }, ""},
		{"금액 글자", func(f url.Values) { f.Set("amount_sats", "1e3") }, ""},
		{"금액 비움", func(f url.Values) { f.Del("amount_sats") }, ""},
		{"수수료율 0.05", func(f url.Values) { f.Set("fee_rate_sat_vb", "0.05") }, ""},
		{"수수료율 2.55", func(f url.Values) { f.Set("fee_rate_sat_vb", "2.55") }, ""},
		{"수수료율 비움", func(f url.Values) { f.Set("fee_rate_sat_vb", "") }, ""},
		{"mempoolminfee보다 낮음", func(f url.Values) { f.Set("fee_rate_sat_vb", "1.5") }, "노드의 최소 수수료율(2 sat/vB)보다 낮다"},
		{"잔액 초과", func(f url.Values) { f.Set("amount_sats", "100000001") }, "쓸 수 있는 잔액이 모자란다"},
		{"utxo 꼴", func(f url.Values) { f.Set("utxo", "nope") }, ""},
		{"utxo 중복", func(f url.Values) { f["utxo"] = []string{tx64(1) + ":0", tx64(1) + ":0"} }, ""},
		{"없는 utxo", func(f url.Values) { f.Set("utxo", tx64(77)+":0") }, "고른 UTXO 가운데 쓸 수 없는 것이 있다(남이 보낸 미확인 출력, 쓰는 중, 다른 초안이 잡음)"},
		{"계정 칸 글자", func(f url.Values) { f.Set("account_id", "abc") }, ""},
	}
	for _, c := range cases {
		f := e.form(e.native, "1000000", "2.5")
		c.mod(f)
		r, body := e.postDraft(f)
		wantStatus(t, c.name, r, 400)
		wantErrDiv(t, c.name, body, c.want)
		if !echoOnlyInField(body, "notanaddress") {
			t.Fatalf("%s: 거부한 값을 되풀이했다", c.name)
		}
	}
	if e.draftCount(t) != 0 {
		t.Fatal("초안이 생겼다")
	}
	f := e.form(e.native, "1000", "2.5")
	f.Set("account_id", "999")
	r, _ := e.postDraft(f)
	wantStatus(t, "없는 계정", r, 404)
}

func TestSendUnusableUTXOsRejected(t *testing.T) {
	e := newSendEnv(t)
	good := e.utxo(t, e.native, 1, 0, 100000000, 10)
	unconf := e.utxo(t, e.native, 2, 0, 100000000, 0)
	spent := e.utxo(t, e.native, 3, 0, 100000000, 10)
	if _, err := e.s.opts.DB.Exec(`INSERT INTO spends (account_id, prev_txid, prev_vout, spend_txid, spend_vin, value_sats, address, block_height) VALUES (?, ?, 0, 'sp', 0, 1, 'x', NULL)`,
		e.native, tx64(3)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{unconf, spent} {
		f := e.form(e.native, "1000000", "2.5")
		f["utxo"] = []string{good, bad}
		r, body := e.postDraft(f)
		wantStatus(t, bad, r, 400)
		wantErrDiv(t, bad, body, "고른 UTXO 가운데 쓸 수 없는 것이 있다(남이 보낸 미확인 출력, 쓰는 중, 다른 초안이 잡음)")
	}
	if e.draftCount(t) != 0 {
		t.Fatal("초안이 생겼다")
	}
}

func TestSendDraftCreated(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	id := e.mustCreate(t, e.form(e.native, "30000000", "2.5"))
	d, body := e.apiDraft(t, id)
	if !strings.Contains(body, `"fee_rate_sat_vb":2.5`) || !strings.Contains(body, `"single_qr":true`) ||
		d.UnsignedPSBT == nil || *d.UnsignedPSBT == "" || !strings.Contains(body, `"bbqr":{"parts":["B$2P0100`) || !strings.Contains(body, `"frame_ms":300}`) ||
		!strings.Contains(body, `"txid":null`) || !strings.Contains(body, `"broadcast_at":null`) {
		t.Fatalf("초안 객체 %s", body)
	}
	if d.Kind != "send" || d.Status != "draft" || d.AccountID != e.native || d.VsizeEstimate != 141 || d.FeeSats != 353 {
		t.Fatalf("초안 %+v", d)
	}
	if len(d.Inputs) != 1 || d.Inputs[0].TxID != tx64(1) || d.Inputs[0].ValueSats != 100000000 {
		t.Fatalf("입력 %+v", d.Inputs)
	}
	if len(d.Outputs) != 2 {
		t.Fatalf("출력 %+v", d.Outputs)
	}
	var recip, change *apiDraftOut
	for i := range d.Outputs {
		switch d.Outputs[i].Role {
		case "recipient":
			recip = &d.Outputs[i]
		case "change":
			change = &d.Outputs[i]
		}
	}
	if recip == nil || change == nil || recip.N+change.N != 1 {
		t.Fatalf("출력 %+v", d.Outputs)
	}
	if recip.Address != e.dest || recip.ValueSats != 30000000 || recip.Branch != nil || recip.Index != nil {
		t.Fatalf("받는 출력 %+v", recip)
	}
	if change.ValueSats != 100000000-30000000-353 || change.Branch == nil || *change.Branch != 1 || change.Index == nil || *change.Index != 0 ||
		change.Address != fakeAddrOf(e.desc1, 0) {
		t.Fatalf("잔돈 출력 %+v", change)
	}
	// 입력을 잡는다
	_, js := e.getp("/api/accounts/" + strconv.FormatInt(e.native, 10) + "/utxos")
	if !strings.Contains(js, `"locked_by_draft_id":`+strconv.FormatInt(id, 10)) {
		t.Fatalf("UTXO를 잡지 않았다 %s", js)
	}
	// 초안 화면
	r, page := e.getp("/send/drafts/" + strconv.FormatInt(id, 10))
	wantStatus(t, "초안 화면", r, 200)
	for _, w := range []string{`data-draft-id="` + strconv.FormatInt(id, 10) + `"`, `data-draft-status="draft"`, "2.5 sat/vB", "141 vB", recip.Address} {
		if !strings.Contains(page, w) {
			t.Fatalf("초안 화면에 %q가 없다", w)
		}
	}
	if strings.Contains(page, "data-single-qr") {
		t.Fatal("단일 QR에 담기는 초안 화면에 data-single-qr가 있다(PRD 5.6절)")
	}
	// 전송 화면의 초안 목록
	_, sp := e.getp("/send?account=" + strconv.FormatInt(e.native, 10))
	if !strings.Contains(sp, `href="/send/drafts/`+strconv.FormatInt(id, 10)+`"`) {
		t.Fatal("초안 목록에 링크가 없다")
	}
	// 계정 초안 목록
	_, lj := e.getp("/api/accounts/" + strconv.FormatInt(e.native, 10) + "/drafts")
	var list struct {
		Drafts []apiDraftT `json:"drafts"`
	}
	if err := json.Unmarshal([]byte(lj), &list); err != nil || len(list.Drafts) != 1 || list.Drafts[0].ID != id {
		t.Fatalf("계정 초안 목록 %s", lj)
	}
	if strings.Contains(e.logs.String(), e.dest) || strings.Contains(e.logs.String(), tx64(1)) {
		t.Fatal("로그에 주소나 거래 ID가 있다")
	}
}

func TestSendNoChangeAndSendMax(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 10000, 10)
	// 잔돈이 546에 못 미치면 잔돈 출력이 없다
	id := e.mustCreate(t, e.form(e.native, "9500", "2.5"))
	d, _ := e.apiDraft(t, id)
	if len(d.Outputs) != 1 || d.Outputs[0].N != 0 || d.Outputs[0].Role != "recipient" || d.FeeSats != 500 {
		t.Fatalf("잔돈 없는 초안 %+v", d)
	}
	r, _ := e.postDraftDelete(id)
	wantStatus(t, "지우기", r, 303)
	f := e.form(e.native, "", "2.5")
	f.Del("amount_sats")
	f.Set("send_max", "1")
	id = e.mustCreate(t, f)
	d, _ = e.apiDraft(t, id)
	// vsize = 11 + 68 + 31 = 110, fee = 275
	if len(d.Outputs) != 1 || d.Outputs[0].ValueSats != 10000-275 || d.FeeSats != 275 || d.VsizeEstimate != 110 {
		t.Fatalf("send_max 초안 %+v", d)
	}
}

func (e *sendEnv) postDraftDelete(id int64) (*http.Response, string) {
	r := e.do(req{method: "POST", path: "/send/drafts/" + strconv.FormatInt(id, 10) + "/delete", token: e.tok})
	return r, bodyOf(r)
}

func TestSendChangeAddressRules(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	e.utxo(t, e.native, 2, 0, 100000000, 11)
	changeOf := func(id int64) int {
		d, _ := e.apiDraft(t, id)
		for _, o := range d.Outputs {
			if o.Role == "change" {
				if o.Address != fakeAddrOf(e.desc1, *o.Index) {
					t.Fatalf("잔돈 주소가 주소 표의 것이 아니다 %+v", o)
				}
				return *o.Index
			}
		}
		t.Fatal("잔돈 출력이 없다")
		return -1
	}
	d1 := e.mustCreate(t, e.form(e.native, "30000000", "2.5"))
	d2 := e.mustCreate(t, e.form(e.native, "30000000", "2.5"))
	if a, b := changeOf(d1), changeOf(d2); a != 0 || b != 1 {
		t.Fatalf("잔돈 번호 %d, %d", a, b)
	}
	// 지우면 풀려 가장 작은 번호를 다시 쓴다
	r, _ := e.postDraftDelete(d1)
	wantStatus(t, "지우기", r, 303)
	e.utxo(t, e.native, 3, 0, 100000000, 12)
	d3 := e.mustCreate(t, e.form(e.native, "30000000", "2.5"))
	if c := changeOf(d3); c != 0 {
		t.Fatalf("풀린 번호를 다시 쓰지 않았다 %d", c)
	}
}

func TestSendChangeAddressDerivesNext(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	if _, err := e.s.opts.DB.Exec(`UPDATE addresses SET used = 1 WHERE account_id = ? AND branch = 1`, e.native); err != nil {
		t.Fatal(err)
	}
	var maxIdx int
	if err := e.s.opts.DB.QueryRow(`SELECT max(idx) FROM addresses WHERE account_id = ? AND branch = 1`, e.native).Scan(&maxIdx); err != nil {
		t.Fatal(err)
	}
	id := e.mustCreate(t, e.form(e.native, "30000000", "2.5"))
	d, _ := e.apiDraft(t, id)
	for _, o := range d.Outputs {
		if o.Role == "change" {
			if *o.Index != maxIdx+1 || o.Address != fakeAddrOf(e.desc1, maxIdx+1) {
				t.Fatalf("파생한 잔돈 %+v", o)
			}
			var got string
			if err := e.s.opts.DB.QueryRow(`SELECT address FROM addresses WHERE account_id = ? AND branch = 1 AND idx = ?`, e.native, maxIdx+1).Scan(&got); err != nil || got != o.Address {
				t.Fatalf("주소 표에 없다 %v", err)
			}
			return
		}
	}
	t.Fatal("잔돈 출력이 없다")
}

func TestSendSameUTXOConflict(t *testing.T) {
	e := newSendEnv(t)
	u := e.utxo(t, e.native, 1, 0, 100000000, 10)
	// 이미 잡혔으면 400
	e.mustCreate(t, e.form(e.native, "30000000", "2.5"))
	f := e.form(e.native, "30000000", "2.5")
	f.Set("utxo", u)
	r, body := e.postDraft(f)
	wantStatus(t, "이미 잡힘", r, 400)
	wantErrDiv(t, "이미 잡힘", body, "쓸 수 없는 것이 있다")

	// 요청이 잔돈 주소를 파생하는 사이 다른 초안이 같은 UTXO를 잡으면 409
	e2 := newSendEnv(t)
	e2.utxo(t, e2.native, 1, 0, 100000000, 10)
	if _, err := e2.s.opts.DB.Exec(`UPDATE addresses SET used = 1 WHERE account_id = ? AND branch = 1`, e2.native); err != nil {
		t.Fatal(err)
	}
	e2.sc.set(func(c *sendCore) {
		c.onDerive = func() {
			c.mu3.Lock()
			c.onDerive = nil
			c.mu3.Unlock()
			b, i := 1, 0
			_, err := store.CreateDraft(t.Context(), e2.s.opts.DB, store.NewDraft{AccountID: e2.native, Kind: store.DraftKindSend,
				FeeRateX10: 25, VsizeEstimate: 110, FeeSats: 275, UnsignedPSBT: "cHNidP8BAAA=",
				Inputs:  []store.DraftInput{{TxID: tx64(1), Vout: 0, ValueSats: 100000000}},
				Outputs: []store.DraftOutput{{N: 0, Address: "other", ValueSats: 1000, Role: store.RoleRecipient}, {N: 1, Address: "c", ValueSats: 99000000, Role: store.RoleChange, Branch: &b, Index: &i}}})
			if err != nil {
				t.Error(err)
			}
		}
	})
	r, body = e2.postDraft(e2.form(e2.native, "30000000", "2.5"))
	wantStatus(t, "경쟁", r, 409)
	wantErrDiv(t, "경쟁", body, "다른 초안이 같은 UTXO를 잡았다. 다시 만든다")
	if e2.draftCount(t) != 1 {
		t.Fatalf("초안 수 %d", e2.draftCount(t))
	}
}

func TestSendDeleteDraft(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	id := e.mustCreate(t, e.form(e.native, "30000000", "2.5"))
	r, _ := e.postDraftDelete(999)
	wantStatus(t, "없는 초안", r, 404)
	r, _ = e.getp("/send/drafts/999")
	wantStatus(t, "없는 초안 화면", r, 404)
	r, _ = e.getp("/api/drafts/999")
	wantStatus(t, "없는 초안 API", r, 404)

	// 동기화가 아직 잡지 못한 전파 초안은 409
	if _, err := e.s.opts.DB.Exec(`UPDATE drafts SET status = 'broadcast', txid = ?, broadcast_at = '2026-01-01T00:00:00Z' WHERE id = ?`, tx64(9), id); err != nil {
		t.Fatal(err)
	}
	r, body := e.postDraftDelete(id)
	wantStatus(t, "전파한 초안", r, 409)
	wantErrDiv(t, "전파한 초안", body, "전파한 초안은 동기화가 그 거래를 거래 목록에 잡은 뒤에 지울 수 있다")
	if strings.Contains(body, `id="draft-delete"`) {
		t.Fatal("잡지 못한 전파 초안에 지우기 단추가 있다")
	}
	if e.draftCount(t) != 1 {
		t.Fatal("전파한 초안이 지워졌다")
	}
	if _, err := e.s.opts.DB.Exec(`UPDATE drafts SET status = 'draft' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	r, _ = e.postDraftDelete(id)
	wantLocation(t, "지우기", r, 303, "/send?account="+strconv.FormatInt(e.native, 10))
	if e.draftCount(t) != 0 {
		t.Fatal("지우지 않았다")
	}
	// 풀린 UTXO는 다시 쓸 수 있다
	e.mustCreate(t, e.form(e.native, "30000000", "2.5"))
}

func TestSendAccountDraftsEmptyArray(t *testing.T) {
	e := newSendEnv(t)
	r, body := e.getp("/api/accounts/" + strconv.FormatInt(e.native, 10) + "/drafts")
	wantStatus(t, "빈 목록", r, 200)
	if strings.TrimSpace(body) != `{"drafts":[]}` {
		t.Fatalf("본문 %q", body)
	}
	r, _ = e.getp("/api/accounts/999/drafts")
	wantStatus(t, "없는 계정", r, 404)
}

func TestSendPostBodyLimits(t *testing.T) {
	e := newSendEnv(t)
	big := strings.Repeat("a", 1<<20+1)
	r := e.do(req{method: "POST", path: "/send/drafts", token: e.tok, body: "to_address=" + big,
		header: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}})
	wantStatus(t, "초안 만들기 큰 본문", r, 413)
	r = e.do(req{method: "POST", path: "/send/drafts/1/delete", token: e.tok, body: big,
		header: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}})
	wantStatus(t, "지우기 큰 본문", r, 413)
}

func TestSendRoutesNeedLoginAndOrigin(t *testing.T) {
	e := newSendEnv(t)
	for _, p := range []string{"/send?account=1", "/send/drafts/1", "/api/fee-rate?account=1", "/api/drafts/1", "/api/accounts/1/drafts"} {
		r := e.do(req{method: "GET", path: p})
		if r.StatusCode != 303 && r.StatusCode != 401 {
			t.Fatalf("%s: 세션 없이 %d", p, r.StatusCode)
		}
	}
	r := e.do(req{method: "POST", path: "/send/drafts", token: e.tok, form: e.form(e.native, "1000", "2.5"),
		header: map[string]string{"Sec-Fetch-Site": "cross-site"}})
	wantStatus(t, "교차 출처", r, 403)
	// 만들지 않은 경로
	for _, p := range []string{"/send/drafts/1/psbt", "/send/drafts/1/qr.png"} {
		r := e.do(req{method: "GET", path: p, token: e.tok})
		wantStatus(t, p, r, 404)
	}
}

func TestSendPSBTBuiltAndStored(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	id := e.mustCreate(t, e.form(e.native, "30000000", "2.5"))
	d, _ := e.apiDraft(t, id)
	raw, err := base64.StdEncoding.DecodeString(*d.UnsignedPSBT)
	if err != nil {
		t.Fatal(err)
	}
	var f fakePSBT
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Outs) != len(d.Outputs) {
		t.Fatalf("출력 수 %d %d", len(f.Outs), len(d.Outputs))
	}
	for i, o := range d.Outputs {
		if f.Outs[i].Addr != o.Address || f.Outs[i].Sats != o.ValueSats {
			t.Fatalf("PSBT 출력 순서가 초안과 다르다: %d", i)
		}
	}
	var scan []struct {
		Desc  string `json:"desc"`
		Range [2]int `json:"range"`
	}
	e.sc.mu3.Lock()
	params := e.sc.updParams
	e.sc.mu3.Unlock()
	if len(params) != 2 {
		t.Fatalf("utxoupdatepsbt 인자 %d", len(params))
	}
	if err := json.Unmarshal(params[1], &scan); err != nil || len(scan) != 2 || scan[0].Range[0] != 0 || scan[1].Range[0] != 0 ||
		scan[0].Range[1] < 0 || scan[1].Range[1] < 0 || scan[0].Desc == scan[1].Desc {
		t.Fatalf("범위 %s %v", params[1], err)
	}
	// 지우면 같은 UTXO로 다시 만들 수 있다.
	r, _ := e.postDraftDelete(id)
	wantStatus(t, "지우기", r, 303)
	e.mustCreate(t, e.form(e.native, "30000000", "2.5"))
}

func TestSendPSBTMismatch502NoDraft(t *testing.T) {
	for _, mode := range []string{"noderivs", "badfee"} {
		e := newSendEnv(t)
		e.utxo(t, e.native, 1, 0, 100000000, 10)
		e.sc.set(func(c *sendCore) { c.psbtMode = mode })
		r, body := e.postDraft(e.form(e.native, "30000000", "2.5"))
		wantStatus(t, mode, r, 502)
		wantErrDiv(t, mode, body, msgPSBTMismatch)
		if n := e.draftCount(t); n != 0 {
			t.Fatalf("%s: 초안 %d개가 저장됐다", mode, n)
		}
		if strings.Contains(e.logs.String(), tx64(1)) || strings.Contains(e.logs.String(), e.dest) {
			t.Fatal("로그에 거래 ID나 주소가 있다")
		}
	}
}

func TestSendPSBTRPCFailure502(t *testing.T) {
	for _, m := range []string{"createpsbt", "utxoupdatepsbt", "decodepsbt"} {
		e := newSendEnv(t)
		e.utxo(t, e.native, 1, 0, 100000000, 10)
		e.sc.set(func(c *sendCore) { c.failMethod = m })
		r, body := e.postDraft(e.form(e.native, "30000000", "2.5"))
		wantStatus(t, m, r, 502)
		wantErrDiv(t, m, body, m)
		if n := e.draftCount(t); n != 0 {
			t.Fatalf("%s: 초안이 저장됐다", m)
		}
	}
}

func TestSendNestedPSBT(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.nested, 1, 0, 100000000, 10)
	id := e.mustCreate(t, e.form(e.nested, "30000000", "2.5"))
	if d, _ := e.apiDraft(t, id); d.UnsignedPSBT == nil {
		t.Fatal("PSBT가 없다")
	}
}

func TestDraftNullPSBTScreen(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	id := e.mustCreate(t, e.form(e.native, "30000000", "2.5"))
	if _, err := e.s.opts.DB.Exec(`UPDATE drafts SET unsigned_psbt = NULL, single_qr = 0 WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	r, body := e.getp("/send/drafts/" + strconv.FormatInt(id, 10))
	wantStatus(t, "화면", r, 200)
	if !strings.Contains(body, "서명 전 PSBT가 없는 초안이다. 지우고 다시 만든다") || !strings.Contains(body, e.dest) {
		t.Fatalf("문구나 내역이 없다")
	}
	d, js := e.apiDraft(t, id)
	if d.UnsignedPSBT != nil || !strings.Contains(js, `"unsigned_psbt":null`) || !strings.Contains(js, `"bbqr":null`) || !strings.Contains(js, `"single_qr":false`) {
		t.Fatalf("API %s", js)
	}
	if !strings.Contains(body, `data-single-qr="false"`) {
		t.Fatal("PSBT 없는 초안 화면에 data-single-qr=false가 없다")
	}
	// PSBT가 있는 초안 화면에는 그 문구가 없다.
	e.postDraftDelete(id)
	id2 := e.mustCreate(t, e.form(e.native, "30000000", "2.5"))
	_, body = e.getp("/send/drafts/" + strconv.FormatInt(id2, 10))
	if strings.Contains(body, "서명 전 PSBT가 없는 초안이다") {
		t.Fatal("PSBT가 있는 초안에 문구가 나왔다")
	}
	if strings.Contains(body, "data-single-qr") {
		t.Fatal("단일 QR이 담기는 초안 화면에 data-single-qr가 있다")
	}
}
