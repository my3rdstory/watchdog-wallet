package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strconv"
	"strings"
	"testing"

	"watchdog-wallet/internal/corerpc"
)

// 가짜 «서명본 PSBT»는 psbt\xff 뒤에 입력과 출력을 담은 JSON을 붙인 것이다. "incomplete":true면 finalizepsbt가 완결하지 못한다.
// 가짜 «원시 거래»는 그 JSON의 16진수다. decoderawtransaction이 다시 풀어 코어 꼴로 돌려준다.
func (c *sendCore) signedReply(method, arg string) any {
	var body []byte
	switch method {
	case "finalizepsbt":
		raw, _ := base64.StdEncoding.DecodeString(arg)
		body = bytes.TrimPrefix(raw, []byte{0x70, 0x73, 0x62, 0x74, 0xff})
		var m map[string]any
		_ = json.Unmarshal(body, &m)
		if inc, _ := m["incomplete"].(bool); inc {
			return map[string]any{"psbt": arg, "complete": false}
		}
		return map[string]any{"hex": hex.EncodeToString(body), "complete": true}
	}
	body, _ = hex.DecodeString(arg)
	var m struct {
		fakePSBT
		TxVersion *int `json:"tx_version"`
		LockTime  int  `json:"locktime"`
	}
	_ = json.Unmarshal(body, &m)
	ver := 2
	if m.TxVersion != nil {
		ver = *m.TxVersion
	}
	var vin, vout []any
	for _, i := range m.Ins {
		vin = append(vin, map[string]any{"txid": i.TxID, "vout": i.Vout, "sequence": 4294967293})
	}
	for n, o := range m.Outs {
		vout = append(vout, map[string]any{"value": json.Number(corerpc.FormatBTC(o.Sats)), "n": n,
			"scriptPubKey": map[string]any{"hex": "0014" + strings.Repeat("ab", 20)}})
	}
	sum := sha256.Sum256([]byte(arg))
	return map[string]any{"txid": hex.EncodeToString(sum[:]), "version": ver, "locktime": m.LockTime, "vin": vin, "vout": vout}
}

// signedFrom은 초안의 PSBT에서 가짜 서명본 JSON을 만든다. mutate로 필드를 바꾼다.
func signedJSON(t *testing.T, draftPSBT string, mutate func(m map[string]any)) []byte {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(draftPSBT)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if mutate != nil {
		mutate(m)
	}
	b, _ := json.Marshal(m)
	return b
}

func signedBinary(t *testing.T, draftPSBT string, mutate func(m map[string]any)) []byte {
	return append([]byte{0x70, 0x73, 0x62, 0x74, 0xff}, signedJSON(t, draftPSBT, mutate)...)
}

func signedB64(t *testing.T, draftPSBT string, mutate func(m map[string]any)) string {
	return base64.StdEncoding.EncodeToString(signedBinary(t, draftPSBT, mutate))
}

func (e *sendEnv) postSigned(id int64, payload string) (*http.Response, string) {
	r := e.do(req{method: "POST", path: draftPath(id, "/signed"), token: e.tok, form: map[string][]string{"payload": {payload}}})
	return r, bodyOf(r)
}

func (e *sendEnv) postSignedMultipart(t *testing.T, id int64, payload string, file []byte) (*http.Response, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if payload != "" {
		_ = mw.WriteField("payload", payload)
	}
	if file != nil {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", `form-data; name="file"; filename="signed.psbt"`)
		h.Set("Content-Type", "application/octet-stream")
		pw, _ := mw.CreatePart(h)
		_, _ = pw.Write(file)
	}
	_ = mw.Close()
	r := e.do(req{method: "POST", path: draftPath(id, "/signed"), token: e.tok, body: buf.String(),
		header: map[string]string{"Content-Type": mw.FormDataContentType()}})
	return r, bodyOf(r)
}

func (e *sendEnv) rpcCalls() []string {
	e.sc.mu3.Lock()
	defer e.sc.mu3.Unlock()
	return append([]string(nil), e.sc.rpcLog...)
}

func (e *sendEnv) clearRPCLog() {
	e.sc.set(func(c *sendCore) { c.rpcLog = nil })
}

func (e *sendEnv) countCalls(m string) int {
	n := 0
	for _, c := range e.rpcCalls() {
		if c == m {
			n++
		}
	}
	return n
}

func (e *sendEnv) wantSaved(t *testing.T, id int64, what string) {
	t.Helper()
	d, _ := e.apiDraft(t, id)
	if d.Status != "signed" || d.TxID == nil || len(*d.TxID) != 64 {
		t.Fatalf("%s: 저장 결과 %s %v", what, d.Status, d.TxID)
	}
	var h *string
	if err := e.s.opts.DB.QueryRow(`SELECT signed_tx_hex FROM drafts WHERE id = ?`, id).Scan(&h); err != nil || h == nil || *h == "" {
		t.Fatalf("%s: signed_tx_hex %v %v", what, h, err)
	}
}

func (e *sendEnv) wantUnchanged(t *testing.T, id int64, what string) {
	t.Helper()
	d, _ := e.apiDraft(t, id)
	if d.Status != "draft" || d.TxID != nil {
		t.Fatalf("%s: 초안이 바뀌었다 %s %v", what, d.Status, d.TxID)
	}
}

func TestSignedPayloadPSBTSuccess(t *testing.T) {
	e := newSendEnv(t)
	id, psbt := e.newDraft(t)
	r, body := e.postSigned(id, "  "+signedB64(t, psbt, nil)+"\n")
	wantLocation(t, "payload PSBT", r, 303, draftPath(id, ""))
	_ = body
	e.wantSaved(t, id, "payload PSBT")
	if e.countCalls("finalizepsbt") != 1 || e.countCalls("decoderawtransaction") != 1 {
		t.Fatalf("RPC %v", e.rpcCalls())
	}
	if e.countCalls("testmempoolaccept") != 1 || e.countCalls("sendrawtransaction") != 0 {
		t.Fatalf("RPC %v", e.rpcCalls())
	}
	r, page := e.getp(draftPath(id, ""))
	wantStatus(t, "초안 화면", r, 200)
	if !strings.Contains(page, `data-draft-status="signed"`) || !strings.Contains(page, "검증을 마쳤다. 전파하기 전에 받는 주소와 금액을 다시 확인한다") {
		t.Fatal("signed 화면이 아니다")
	}
	// /api/drafts/{id}의 txid는 decoderawtransaction의 txid다.
	d, _ := e.apiDraft(t, id)
	var hx string
	_ = e.s.opts.DB.QueryRow(`SELECT signed_tx_hex FROM drafts WHERE id = ?`, id).Scan(&hx)
	sum := sha256.Sum256([]byte(hx))
	if *d.TxID != hex.EncodeToString(sum[:]) {
		t.Fatalf("txid %s", *d.TxID)
	}
}

func TestSignedFileBinaryPSBTSuccess(t *testing.T) {
	e := newSendEnv(t)
	id, psbt := e.newDraft(t)
	r, _ := e.postSignedMultipart(t, id, "", signedBinary(t, psbt, nil))
	wantLocation(t, "이진 파일", r, 303, draftPath(id, ""))
	e.wantSaved(t, id, "이진 파일")
	if e.countCalls("finalizepsbt") != 1 {
		t.Fatal("finalizepsbt를 부르지 않았다")
	}
}

func TestSignedFileTextAndFileOverPayload(t *testing.T) {
	e := newSendEnv(t)
	id, psbt := e.newDraft(t)
	r, _ := e.postSignedMultipart(t, id, "hello", []byte(signedB64(t, psbt, nil)+"\n"))
	wantLocation(t, "글자 파일", r, 303, draftPath(id, ""))
	e.wantSaved(t, id, "글자 파일")
}

func TestSignedRawTxHexSkipsFinalize(t *testing.T) {
	e := newSendEnv(t)
	id, psbt := e.newDraft(t)
	rawHex := hex.EncodeToString(signedJSON(t, psbt, nil))
	r, _ := e.postSigned(id, strings.ToUpper(rawHex))
	wantLocation(t, "원시 거래", r, 303, draftPath(id, ""))
	e.wantSaved(t, id, "원시 거래")
	if e.countCalls("finalizepsbt") != 0 || e.countCalls("decoderawtransaction") != 1 {
		t.Fatalf("RPC %v", e.rpcCalls())
	}
	var stored string
	_ = e.s.opts.DB.QueryRow(`SELECT signed_tx_hex FROM drafts WHERE id = ?`, id).Scan(&stored)
	if stored != rawHex {
		t.Fatal("소문자 hex로 저장하지 않았다")
	}
}

func TestSignedIncomplete400(t *testing.T) {
	e := newSendEnv(t)
	id, psbt := e.newDraft(t)
	payload := signedB64(t, psbt, func(m map[string]any) { m["incomplete"] = true })
	r, body := e.postSigned(id, payload)
	wantStatus(t, "미완결", r, 400)
	wantErrDiv(t, "미완결", body, "서명이 완결되지 않았다. 하드월렛에서 서명을 마쳤는지 확인한다")
	e.wantUnchanged(t, id, "미완결")
	if e.countCalls("decoderawtransaction") != 0 {
		t.Fatal("미완결인데 decoderawtransaction을 불렀다")
	}
	if !echoOnlyInField(body, payload) || !strings.Contains(body, payload) {
		t.Fatal("넣은 글이 서명본 칸 밖에 있거나 칸에 다시 채워지지 않았다")
	}
}

func TestSignedDifferentTx400(t *testing.T) {
	e := newSendEnv(t)
	id, psbt := e.newDraft(t)
	for name, mut := range map[string]func(m map[string]any){
		"금액":       func(m map[string]any) { m["outs"].([]any)[0].(map[string]any)["Sats"] = 1 },
		"버전":       func(m map[string]any) { m["tx_version"] = 1 },
		"locktime": func(m map[string]any) { m["locktime"] = 7 },
		"입력":       func(m map[string]any) { m["ins"].([]any)[0].(map[string]any)["Vout"] = 9 },
		"출력 수":     func(m map[string]any) { m["outs"] = m["outs"].([]any)[:1] },
	} {
		payload := signedB64(t, psbt, mut)
		r, body := e.postSigned(id, payload)
		wantStatus(t, name, r, 400)
		wantErrDiv(t, name, body, "서명본이 이 초안과 다른 거래다")
		e.wantUnchanged(t, id, name)
		if !echoOnlyInField(body, payload) {
			t.Fatal("넣은 글을 서명본 칸 밖에 되풀이했다")
		}
	}
}

func TestSignedBadFormat400AndNoEcho(t *testing.T) {
	e := newSendEnv(t)
	id, _ := e.newDraft(t)
	r, body := e.postSigned(id, "hello-unique-marker")
	wantStatus(t, "hello", r, 400)
	wantErrDiv(t, "hello", body, "PSBT나 원시 거래 형식이 아니다")
	if !echoOnlyInField(body, "hello-unique-marker") || strings.Contains(e.logs.String(), "hello-unique-marker") {
		t.Fatal("넣은 글이 서명본 칸 밖이나 로그에 남았다")
	}
	if !strings.Contains(body, "<textarea name=\"payload\" id=\"signed-payload\" class=\"psbt-text\" rows=\"6\">hello-unique-marker</textarea>") {
		t.Fatal("payload 글상자에 넣은 글이 다시 채워지지 않았다")
	}
	r, body = e.postSigned(id, "")
	wantStatus(t, "빈 입력", r, 400)
	wantErrDiv(t, "빈 입력", body, "PSBT나 원시 거래 형식이 아니다")
	r, body = e.postSignedMultipart(t, id, "", []byte{0xff, 0xfe, 0x01})
	wantStatus(t, "UTF-8 아닌 파일", r, 400)
	wantErrDiv(t, "UTF-8 아닌 파일", body, "PSBT나 원시 거래 형식이 아니다")
	if n := len(e.rpcCalls()); n != 0 && e.countCalls("finalizepsbt")+e.countCalls("decoderawtransaction") != 0 {
		t.Fatal("형식 오류인데 RPC를 불렀다")
	}
}

func TestSignedSecret400(t *testing.T) {
	e := newSendEnv(t)
	id, _ := e.newDraft(t)
	secret := extKey(verTprvHex, 3, hard)
	for name, run := range map[string]func() (*http.Response, string){
		"payload": func() (*http.Response, string) { return e.postSigned(id, secret) },
		"글자 파일":   func() (*http.Response, string) { return e.postSignedMultipart(t, id, "", []byte("["+secret+"]")) },
	} {
		r, body := run()
		wantStatus(t, name, r, 400)
		wantErrDiv(t, name, body, "니모닉이나 개인 키로 보이는 값은 받지 않는다. 와치독 월렛에는 xpub만 넣는다. 넣은 값은 저장하지 않았다.")
		if strings.Contains(body, secret) || strings.Contains(e.logs.String(), secret) {
			t.Fatalf("%s: 비밀값이 남았다", name)
		}
	}
	e.wantUnchanged(t, id, "비밀값")
	if e.countCalls("finalizepsbt")+e.countCalls("decoderawtransaction") != 0 {
		t.Fatal("비밀값인데 RPC를 불렀다")
	}
	var n int
	_ = e.s.opts.DB.QueryRow(`SELECT count(*) FROM drafts WHERE signed_tx_hex LIKE '%' || ? || '%'`, secret).Scan(&n)
	if n != 0 {
		t.Fatal("DB에 남았다")
	}
}

func TestSignedStateConflicts(t *testing.T) {
	e := newSendEnv(t)
	id, psbt := e.newDraft(t)
	e.setDraft(t, id, `status='broadcast', txid='t'`)
	r, body := e.postSigned(id, signedB64(t, psbt, nil))
	wantStatus(t, "broadcast", r, 409)
	wantErrDiv(t, "broadcast", body, "")
	if e.countCalls("finalizepsbt") != 0 {
		t.Fatal("RPC를 불렀다")
	}
	e.setDraft(t, id, `status='draft', txid=NULL, unsigned_psbt=NULL`)
	r, body = e.postSigned(id, signedB64(t, psbt, nil))
	wantStatus(t, "PSBT 없음", r, 409)
	wantErrDiv(t, "PSBT 없음", body, "서명 전 PSBT가 없는 초안이다. 지우고 다시 만든다")
	r, _ = e.postSigned(9999, "x")
	wantStatus(t, "없는 초안", r, 404)
}

func TestSignedReimportReplaces(t *testing.T) {
	e := newSendEnv(t)
	id, psbt := e.newDraft(t)
	r, _ := e.postSigned(id, signedB64(t, psbt, nil))
	wantStatus(t, "첫 서명본", r, 303)
	var first string
	_ = e.s.opts.DB.QueryRow(`SELECT txid FROM drafts WHERE id = ?`, id).Scan(&first)
	// 비교하지 않는 필드만 다른 서명본으로 다시 들여온다. 가짜 txid는 입력 글자의 해시라 달라진다.
	r, _ = e.postSigned(id, hex.EncodeToString(signedJSON(t, psbt, func(m map[string]any) { m["witness_noise"] = 1 })))
	wantStatus(t, "다시 들여오기", r, 303)
	var second string
	_ = e.s.opts.DB.QueryRow(`SELECT txid FROM drafts WHERE id = ?`, id).Scan(&second)
	if first == second {
		t.Fatal("서명본이 바뀌지 않았다")
	}
	e.wantSaved(t, id, "다시 들여오기")
}

func TestSignedBodyLimit413(t *testing.T) {
	e := newSendEnv(t)
	id, _ := e.newDraft(t)
	r := e.do(req{method: "POST", path: draftPath(id, "/signed"), token: e.tok, body: "payload=" + strings.Repeat("a", 1<<20+1)})
	wantStatus(t, "urlencoded 큰 본문", r, 413)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	pw, _ := mw.CreateFormFile("file", "big.bin")
	_, _ = pw.Write(bytes.Repeat([]byte("a"), 1<<20+10))
	_ = mw.Close()
	r = e.do(req{method: "POST", path: draftPath(id, "/signed"), token: e.tok, body: buf.String(),
		header: map[string]string{"Content-Type": mw.FormDataContentType()}})
	wantStatus(t, "multipart 큰 본문", r, 413)
	// Content-Length 없이(chunked) 보내면 ParseMultipartForm 안의 MaxBytesError가 413이 된다.
	r2 := httptest.NewRequest("POST", draftPath(id, "/signed"), io.NopCloser(strings.NewReader(buf.String())))
	r2.Host = testHost
	r2.ContentLength = -1
	r2.Header.Set("Content-Type", mw.FormDataContentType())
	r2.AddCookie(&http.Cookie{Name: e.s.cookie, Value: e.tok})
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r2)
	if rec.Code != 413 {
		t.Fatalf("multipart chunked: %d", rec.Code)
	}
	e.wantUnchanged(t, id, "큰 본문")
}

func TestSignedNeedsSessionBeforeBody(t *testing.T) {
	e := newSendEnv(t)
	id, _ := e.newDraft(t)
	r := e.do(req{method: "POST", path: draftPath(id, "/signed"), body: "payload=" + strings.Repeat("a", 1<<20+1)})
	wantStatus(t, "세션 없음", r, 303)
	if loc := r.Header.Get("Location"); loc != "/login" {
		t.Fatalf("Location %q", loc)
	}
}

func TestSignedRPCFailure502HidesCore(t *testing.T) {
	e := newSendEnv(t)
	id, psbt := e.newDraft(t)
	payload := signedB64(t, psbt, nil)
	// finalizepsbt의 -22는 400이므로(PRD 6.7.8절 3단계) 다른 코드로 502를 본다.
	for _, tc := range []struct {
		m    string
		code int
	}{{"finalizepsbt", -26}, {"decoderawtransaction", -22}} {
		m := tc.m
		e.sc.set(func(c *sendCore) { c.failMethod, c.failCode = m, tc.code })
		r, body := e.postSigned(id, payload)
		wantStatus(t, m, r, 502)
		wantErrDiv(t, m, body, fmt.Sprintf("%s: RPC 오류(코드 %d)", m, tc.code))
		if strings.Contains(body, "fake core failure") || strings.Contains(e.logs.String(), "fake core failure") {
			t.Fatalf("%s: 코어 문구가 남았다", m)
		}
		if strings.Contains(body, payload) || strings.Contains(e.logs.String(), payload) {
			t.Fatalf("%s: 넣은 글이 남았다", m)
		}
		e.wantUnchanged(t, id, m)
	}
	// 초안 자신의 PSBT를 푸는 decodepsbt 실패는 일반 노드 요청 실패 문구(코어 문구 포함)다.
	e.sc.set(func(c *sendCore) { c.failMethod, c.failCode = "decodepsbt", -22 })
	r, body := e.postSigned(id, payload)
	wantStatus(t, "decodepsbt", r, 502)
	wantErrDiv(t, "decodepsbt", body, "decodepsbt: RPC 오류 -22")
	if strings.Contains(body, payload) {
		t.Fatal("넣은 글이 남았다")
	}
	e.wantUnchanged(t, id, "decodepsbt")
}

func TestSignedNoRPCSettings(t *testing.T) {
	e := newSendEnv(t)
	id, psbt := e.newDraft(t)
	if _, err := e.s.opts.DB.Exec(`DELETE FROM rpc_settings`); err != nil {
		t.Fatal(err)
	}
	r, body := e.postSigned(id, signedB64(t, psbt, nil))
	wantStatus(t, "RPC 설정 없음", r, 400)
	wantErrDiv(t, "RPC 설정 없음", body, msgNoRPC)
}

// finalizepsbt가 RPC 오류 -22면 400 «PSBT나 원시 거래 형식이 아니다», 다른 오류 코드면 502다(PRD 6.7.8절 3단계).
func TestSignedFinalizeRPCErrorCodes(t *testing.T) {
	for _, tc := range []struct {
		code   int
		status int
	}{{-22, 400}, {-26, 502}, {-5, 502}} {
		e := newSendEnv(t)
		id, psbt := e.newDraft(t)
		e.sc.set(func(c *sendCore) { c.failMethod, c.failCode = "finalizepsbt", tc.code })
		r, body := e.postSigned(id, signedB64(t, psbt, nil))
		wantStatus(t, "finalizepsbt 오류 "+strconv.Itoa(tc.code), r, tc.status)
		if tc.status == 400 {
			wantErrDiv(t, "-22", body, "PSBT나 원시 거래 형식이 아니다")
		} else if strings.Contains(body, "PSBT나 원시 거래 형식이 아니다") {
			t.Fatalf("코드 %d: 형식 문구가 있다", tc.code)
		}
		if strings.Contains(body, "fake core failure") {
			t.Fatalf("코드 %d: 코어 문구가 본문에 있다", tc.code)
		}
		if e.countCalls("decoderawtransaction") != 0 || e.countCalls("testmempoolaccept") != 0 {
			t.Fatalf("코드 %d: 뒤 단계를 불렀다 %v", tc.code, e.rpcCalls())
		}
		d, _ := e.apiDraft(t, id)
		if d.Status != "draft" {
			t.Fatalf("코드 %d: 상태 %s", tc.code, d.Status)
		}
	}
}
