package main

import (
	"bytes"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"mime/multipart"
	"net/url"
	"strconv"
	"strings"
)

// 7.5절 IO 표: AT-IO-01~06. 내보내기(파일, 단일 QR, BBQr)와 서명본 들여오기.
//
// 시험용 서명 지갑에는 walletprocesspsbt 말고 다른 호출을 하지 않는다. 개인 키가 나오는 호출과
// testmempoolaccept, sendrawtransaction은 부르지 않는다(서명본을 전파하지 않는다).
// 앞 단계의 응답이 기대와 다르면 그 자리에서 FAIL로 돌아가고 뒤 단계와 정리용 지우기는 하지 않는다.
// 실패 문구와 출력에는 RPC 비밀번호, PSBT와 서명본 전체, 원시 거래 hex를 넣지 않는다.

func init() {
	register(Test{"AT-IO-01", "IO", "A1 전송 초안 S의 PSBT 파일 내려받기", atIo01})
	register(Test{"AT-IO-02", "IO", "S의 단일 QR과 큰 전송 초안 L(0.001 BTC UTXO 30개)은 단일 QR이 없다", atIo02})
	register(Test{"AT-IO-03", "IO", "S와 L의 BBQr 조각과 조각 그림", atIo03})
	register(Test{"AT-IO-04", "IO", "서명본을 글자(S)와 파일(S2)로 들여온다", atIo04})
	register(Test{"AT-IO-05", "IO", "서명본을 완결한 원시 거래 16진수(S3)를 들여온다", atIo05})
	register(Test{"AT-IO-06", "IO", "맞지 않는 들여오기 셋은 400이고 S, S2, S3, L을 지운다", atIo06})
}

const (
	// 수용 테스트 값(PRD 7.5절 AT-IO-02): L은 0.001 BTC UTXO 30개, 2,900,000 sats, 수수료율 2.
	atIoLAmount = 2900000
	atIoLCount  = 30
	atIoLValue  = 100000
	atIoRate    = "2"

	// S, S2, S3은 자동 선택(6.7.3절: 확인 수, 금액이 큰 순)이 입력 하나로 끝나는 금액이다.
	// 0.01 BTC 남짓이라 0.2 BTC 이상의 큰 UTXO 하나로 채워지고 0.001 BTC UTXO까지 내려가지 않는다.
	atIoSAmount  = 1000000
	atIoS2Amount = 1100000
	atIoS3Amount = 1200000
)

// 앞 테스트가 뒤 테스트에게 넘기는 상태. 0이나 빈 값이면 없다.
var atIo struct {
	S, S2, S3, L int64
	S2SignedB64  string // AT-IO-04가 S2를 서명한 PSBT(base64). AT-IO-06이 쓴다.
	S3Unsigned   string // S3의 unsigned_psbt. AT-IO-06이 쓴다.
}

var (
	atIoPNGSig = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	b32NoPad   = base32.StdEncoding.WithPadding(base32.NoPadding)
)

// ---- 순수 함수 ----

// atIoIsPNG는 본문 앞 8바이트가 PNG 서명인지 본다.
func atIoIsPNG(b []byte) bool { return len(b) >= 8 && bytes.Equal(b[:8], atIoPNGSig) }

// atIoBase36은 «0-9A-Z» 두 글자 base36 수를 읽는다. 소문자나 다른 글자, 길이가 2가 아니면 오류다.
func atIoBase36(s string) (int, error) {
	if len(s) != 2 {
		return 0, fmt.Errorf("길이가 2가 아니다")
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'Z') {
			return 0, fmt.Errorf("base36 대문자가 아니다")
		}
	}
	n, err := strconv.ParseInt(s, 36, 32)
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// atIoCheckBBQr는 6.7.6절의 BBQr 조각 판정이다. 조각이 없으면 오류다.
func atIoCheckBBQr(parts []string, psbt []byte) error {
	if len(parts) == 0 {
		return fmt.Errorf("조각이 없다")
	}
	var body strings.Builder
	for i, p := range parts {
		if len(p) > 376 {
			return fmt.Errorf("%d번 조각의 길이 %d가 376자를 넘는다", i, len(p))
		}
		if len(p) < 8 || p[:4] != "B$2P" {
			return fmt.Errorf("%d번 조각의 머리가 B$2P로 시작하지 않는다", i)
		}
		total, err := atIoBase36(p[4:6])
		if err != nil {
			return fmt.Errorf("%d번 조각의 전체 수: %v", i, err)
		}
		if total != len(parts) {
			return fmt.Errorf("%d번 조각의 전체 수 %d, %d를 기대함", i, total, len(parts))
		}
		n, err := atIoBase36(p[6:8])
		if err != nil {
			return fmt.Errorf("%d번 조각의 번호: %v", i, err)
		}
		if n != i {
			return fmt.Errorf("%d번째 조각의 번호가 %d다", i, n)
		}
		for _, c := range p[8:] {
			if !(c >= 'A' && c <= 'Z' || c >= '2' && c <= '7') {
				return fmt.Errorf("%d번 조각의 본문에 base32 대문자(A-Z, 2-7)가 아닌 글자가 있다", i)
			}
		}
		body.WriteString(p[8:])
	}
	got, err := b32NoPad.DecodeString(body.String())
	if err != nil {
		return fmt.Errorf("본문을 base32로 풀지 못했다: %v", err)
	}
	if !bytes.Equal(got, psbt) {
		return fmt.Errorf("본문을 이어 푼 바이트(%d)가 unsigned_psbt의 바이트(%d)와 다르다", len(got), len(psbt))
	}
	return nil
}

// atIoMultipart는 field 하나를 파일로 담은 multipart/form-data 본문을 메모리에서 만든다.
func atIoMultipart(field, filename string, data []byte) (string, []byte, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile(field, filename)
	if err != nil {
		return "", nil, err
	}
	if _, err := fw.Write(data); err != nil {
		return "", nil, err
	}
	if err := w.Close(); err != nil {
		return "", nil, err
	}
	return w.FormDataContentType(), buf.Bytes(), nil
}

// atIoOutpointSet은 입력 목록을 (txid:vout) 집합으로 바꾼다. 같은 입력이 두 번 있으면 오류다.
func atIoOutpointSet(ins []atDraftDraftIn) (map[string]bool, error) {
	m := map[string]bool{}
	for _, in := range ins {
		op := in.Txid + ":" + strconv.FormatInt(in.Vout, 10)
		if m[op] {
			return nil, fmt.Errorf("같은 입력 %s이 두 번 있다", op)
		}
		m[op] = true
	}
	return m, nil
}

// atIoPickL은 L의 입력 30개를 고른다. 후보는 금액이 atIoLValue이고 확정이며 잠기지 않은 UTXO 가운데
// 이번 실행의 7.4절 3 거래(tx3)의 출력이다. tx3가 비었거나 정확히 30개가 아니면 오류다.
func atIoPickL(us []atDraftUtxo, tx3 string) ([]atDraftUtxo, error) {
	if tx3 == "" {
		return nil, fmt.Errorf("이번 실행의 7.4절 3 거래 ID가 없다(AT-ENV-03이 먼저 통과해야 한다)")
	}
	var c []atDraftUtxo
	for _, u := range us {
		if u.Txid == tx3 && u.Value == atIoLValue && u.confirmed() && u.unlocked() {
			c = append(c, u)
		}
	}
	if len(c) != atIoLCount {
		return nil, fmt.Errorf("7.4절 3의 출력 가운데 금액 %d이고 확정이며 잠기지 않은 UTXO가 %d개다, %d개를 기대함", atIoLValue, len(c), atIoLCount)
	}
	return c, nil
}

// ---- 앱 응답 읽기 ----

type atIoDraft struct {
	Status      string           `json:"status"`
	Inputs      []atDraftDraftIn `json:"inputs"`
	UnsignedRaw json.RawMessage  `json:"unsigned_psbt"`
	SingleQR    json.RawMessage  `json:"single_qr"`
	BBQr        *struct {
		Parts []string `json:"parts"`
	} `json:"bbqr"`
	Txid json.RawMessage `json:"txid"`
}

func atIoGetDraft(e *Env, id int64) (*atIoDraft, error) {
	var d atIoDraft
	if err := e.HTTP.GetJSON(fmt.Sprintf("/api/drafts/%d", id), &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// atIoPSBT는 초안의 unsigned_psbt와 그것을 base64로 푼 바이트를 돌려준다. null이나 빈 문자열이면 오류다.
func atIoPSBT(d *atIoDraft) (string, []byte, error) {
	s, err := atPsbtPSBTString(d.UnsignedRaw)
	if err != nil {
		return "", nil, err
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return "", nil, fmt.Errorf("unsigned_psbt를 base64로 풀지 못했다")
	}
	return s, b, nil
}

// atIoStatus는 초안 화면의 data-draft-status 값을 읽는다.
func atIoStatus(e *Env, id int64) (string, error) {
	page := fmt.Sprintf("/send/drafts/%d", id)
	r, err := e.HTTP.Get(page)
	if err != nil {
		return "", fmt.Errorf("GET %s: %v", page, err)
	}
	if r.Status != 200 {
		return "", fmt.Errorf("GET %s 응답 상태 %d, 200을 기대함", page, r.Status)
	}
	for _, m := range startTagsWithAttr(r.Text(), "data-draft-status") {
		return m["data-draft-status"], nil
	}
	return "", fmt.Errorf("GET %s의 HTML에 data-draft-status가 없다", page)
}

func atIoWantStatus(e *Env, what string, id int64, want string) error {
	got, err := atIoStatus(e, id)
	if err != nil {
		return fmt.Errorf("%s: %v", what, err)
	}
	if got != want {
		return fmt.Errorf("%s: data-draft-status=%q, %q를 기대함", what, got, want)
	}
	return nil
}

// atIoCreate는 A1에서 채굴 지갑의 새 주소로 자동 선택 초안을 만든다.
func atIoCreate(e *Env, what string, amount int64) (int64, *atIoDraft, error) {
	ids, _, err := atDraftAccounts(e)
	if err != nil {
		return 0, nil, err
	}
	to, err := atDraftMinerAddr(e)
	if err != nil {
		return 0, nil, err
	}
	id, err := atDraftCreate303(e, what, atDraftForm(ids[A1], to, amount, atIoRate))
	if err != nil {
		return 0, nil, err
	}
	d, err := atIoGetDraft(e, id)
	if err != nil {
		return 0, nil, fmt.Errorf("%s: %v", what, err)
	}
	return id, d, nil
}

// ---- 코어 호출 ----

func atIoCli(err error, psbt string) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s", atPsbtScrub(err.Error(), psbt))
}

// atIoSign은 시험용 서명 지갑으로 서명한 PSBT(base64)를 돌려준다.
func atIoSign(e *Env, psbt string) (string, error) {
	out, err := e.CLI.WalletCall(WalletSigner, "walletprocesspsbt", psbt, "true", "ALL", "true", "false")
	if err != nil {
		return "", fmt.Errorf("walletprocesspsbt: %v", atIoCli(err, psbt))
	}
	var res struct {
		Psbt string `json:"psbt"`
	}
	if err := DecodeJSON(out, &res); err != nil || res.Psbt == "" {
		return "", fmt.Errorf("walletprocesspsbt 결과를 읽지 못했다")
	}
	return res.Psbt, nil
}

// atIoFinalize는 서명본을 완결한 원시 거래 hex와 그 거래 ID를 돌려준다. complete가 거짓이면 오류다.
func atIoFinalize(e *Env, signed string) (string, string, error) {
	out, err := e.CLI.Call("finalizepsbt", signed)
	if err != nil {
		return "", "", fmt.Errorf("finalizepsbt: %v", atIoCli(err, signed))
	}
	var fin struct {
		Hex      string `json:"hex"`
		Complete bool   `json:"complete"`
	}
	if err := DecodeJSON(out, &fin); err != nil {
		return "", "", fmt.Errorf("finalizepsbt 결과를 읽지 못했다")
	}
	if !fin.Complete || fin.Hex == "" {
		return "", "", fmt.Errorf("finalizepsbt가 끝나지 않았다(complete=%v). 서명 지갑이 입력을 서명하지 못했다", fin.Complete)
	}
	out, err = e.CLI.Call("decoderawtransaction", fin.Hex)
	if err != nil {
		return "", "", fmt.Errorf("decoderawtransaction: %v", atIoCli(err, fin.Hex))
	}
	var dec struct {
		Txid string `json:"txid"`
	}
	if err := DecodeJSON(out, &dec); err != nil || dec.Txid == "" {
		return "", "", fmt.Errorf("decoderawtransaction 결과를 읽지 못했다")
	}
	return fin.Hex, dec.Txid, nil
}

// ---- 앱 요청 ----

// atIoPostSigned는 payload 글자로 POST /send/drafts/{id}/signed를 보내고 상태를 돌려준다.
func atIoPostSigned(e *Env, id int64, payload string) (int, error) {
	r, err := atDraftPost(e, fmt.Sprintf("/send/drafts/%d/signed", id), url.Values{"payload": {payload}})
	if err != nil {
		return 0, fmt.Errorf("POST signed: %v", err)
	}
	return r.Status, nil
}

// atIoPostSignedFile은 file 필드(multipart/form-data)로 보낸다. 파일은 디스크에 쓰지 않는다.
func atIoPostSignedFile(e *Env, id int64, data []byte) (int, error) {
	ctype, body, err := atIoMultipart("file", "signed.psbt", data)
	if err != nil {
		return 0, err
	}
	origin, err := originOf(e.Cfg.URL)
	if err != nil {
		return 0, fmt.Errorf("-url에서 출처를 계산하지 못했다")
	}
	r, err := e.HTTP.Do("POST", fmt.Sprintf("/send/drafts/%d/signed", id), bytes.NewReader(body),
		map[string]string{"Content-Type": ctype, "Origin": origin, "Sec-Fetch-Site": "same-origin"}, true)
	if err != nil {
		return 0, fmt.Errorf("POST signed(file): %v", err)
	}
	return r.Status, nil
}

// atIoSigned는 서명본 들여오기의 303, signed, txid를 판정한다. wantTxid가 비어 있으면 txid는 보지 않는다.
func atIoSigned(e *Env, what string, id int64, status int, wantTxid string) error {
	if status != 303 {
		return fmt.Errorf("%s: POST signed 응답 상태 %d, 303을 기대함", what, status)
	}
	if err := atIoWantStatus(e, what, id, "signed"); err != nil {
		return err
	}
	if wantTxid == "" {
		return nil
	}
	d, err := atIoGetDraft(e, id)
	if err != nil {
		return fmt.Errorf("%s: %v", what, err)
	}
	var got string
	if err := json.Unmarshal(d.Txid, &got); err != nil || got == "" {
		return fmt.Errorf("%s: 초안 객체의 txid가 문자열이 아니다(%s)", what, strings.TrimSpace(string(d.Txid)))
	}
	if got != wantTxid {
		return fmt.Errorf("%s: 초안 객체의 txid %s, 서명본을 완결한 거래의 ID %s를 기대함", what, got, wantTxid)
	}
	return nil
}

func atIoNeed(id int64, what, from string) error {
	if id == 0 {
		return fmt.Errorf("%s가 없다(%s가 먼저 통과해야 한다)", what, from)
	}
	return nil
}

// ---- AT-IO-01 ----

func atIo01(e *Env) Result {
	atIo.S, atIo.S2, atIo.S3, atIo.L = 0, 0, 0, 0
	atIo.S2SignedB64, atIo.S3Unsigned = "", ""
	id, d, err := atIoCreate(e, "S", atIoSAmount)
	if err != nil {
		return Fail("%v", err)
	}
	atIo.S = id
	_, want, err := atIoPSBT(d)
	if err != nil {
		return Fail("S: %v", err)
	}
	path := fmt.Sprintf("/send/drafts/%d/psbt", id)
	r, err := e.HTTP.Get(path)
	if err != nil {
		return Fail("GET %s: %v", path, err)
	}
	if r.Status != 200 {
		return Fail("GET %s 응답 상태 %d, 200을 기대함", path, r.Status)
	}
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/octet-stream" {
		return Fail("Content-Type %q, application/octet-stream을 기대함", r.Header.Get("Content-Type"))
	}
	if disp, _, err := mime.ParseMediaType(r.Header.Get("Content-Disposition")); err != nil || disp != "attachment" {
		return Fail("Content-Disposition %q에 attachment가 없다", r.Header.Get("Content-Disposition"))
	}
	if !atPwaCacheDirectives(r.Header.Values("Cache-Control"))["no-store"] {
		return Fail("Cache-Control %q에 no-store 지시어가 없다", r.Header.Values("Cache-Control"))
	}
	if !bytes.Equal(r.Body, want) {
		return Fail("본문(%d바이트)이 unsigned_psbt를 base64로 푼 바이트(%d바이트)와 다르다", len(r.Body), len(want))
	}
	return Pass()
}

// ---- AT-IO-02 ----

func atIo02(e *Env) Result {
	if err := atIoNeed(atIo.S, "S", "AT-IO-01"); err != nil {
		return Fail("%v", err)
	}
	path := fmt.Sprintf("/send/drafts/%d/qr.png", atIo.S)
	r, err := e.HTTP.Get(path)
	if err != nil {
		return Fail("GET %s: %v", path, err)
	}
	if r.Status != 200 {
		return Fail("S: GET %s 응답 상태 %d, 200을 기대함", path, r.Status)
	}
	if !atIoIsPNG(r.Body) {
		return Fail("S: %s의 본문이 PNG가 아니다", path)
	}

	ids, _, err := atDraftAccounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	us, err := atDraftUtxos(e, ids[A1])
	if err != nil {
		return Fail("%v", err)
	}
	tx3 := ""
	if e.Scenario != nil {
		tx3 = e.Scenario.Tx3
	}
	picked, err := atIoPickL(us, tx3)
	if err != nil {
		return Fail("L: %v", err)
	}
	to, err := atDraftMinerAddr(e)
	if err != nil {
		return Fail("%v", err)
	}
	f := atDraftForm(ids[A1], to, atIoLAmount, atIoRate)
	want := map[string]bool{}
	for _, u := range picked {
		f.Add("utxo", u.outpoint())
		want[u.outpoint()] = true
	}
	id, err := atDraftCreate303(e, "L", f)
	if err != nil {
		return Fail("%v", err)
	}
	atIo.L = id
	d, err := atIoGetDraft(e, id)
	if err != nil {
		return Fail("L: %v", err)
	}
	got, err := atIoOutpointSet(d.Inputs)
	if err != nil {
		return Fail("L: %v", err)
	}
	if len(got) != len(want) {
		return Fail("L의 입력이 %d개다, 고른 %d개를 기대함", len(got), len(want))
	}
	for op := range want {
		if !got[op] {
			return Fail("L의 입력에 고른 %s이 없다", op)
		}
	}
	if strings.TrimSpace(string(d.SingleQR)) != "false" {
		return Fail("L의 single_qr %s, false를 기대함", strings.TrimSpace(string(d.SingleQR)))
	}
	page := fmt.Sprintf("/send/drafts/%d", id)
	pr, err := e.HTTP.Get(page)
	if err != nil {
		return Fail("GET %s: %v", page, err)
	}
	if pr.Status != 200 {
		return Fail("GET %s 응답 상태 %d, 200을 기대함", page, pr.Status)
	}
	okAttr := false
	for _, m := range startTagsWithAttr(pr.Text(), "data-single-qr") {
		if m["data-single-qr"] == "false" {
			okAttr = true
		}
	}
	if !okAttr {
		return Fail("L의 초안 화면에 data-single-qr=\"false\"가 없다")
	}
	qp := fmt.Sprintf("/send/drafts/%d/qr.png", id)
	qr, err := e.HTTP.Get(qp)
	if err != nil {
		return Fail("GET %s: %v", qp, err)
	}
	if qr.Status != 409 {
		return Fail("L: GET %s 응답 상태 %d, 409를 기대함", qp, qr.Status)
	}
	return Pass()
}

// ---- AT-IO-03 ----

// atIoCheckBBQrDraft는 초안 하나의 BBQr 조각과 조각 그림을 판정하고 조각 수를 돌려준다.
func atIoCheckBBQrDraft(e *Env, what string, id int64) (int, error) {
	d, err := atIoGetDraft(e, id)
	if err != nil {
		return 0, fmt.Errorf("%s: %v", what, err)
	}
	_, want, err := atIoPSBT(d)
	if err != nil {
		return 0, fmt.Errorf("%s: %v", what, err)
	}
	if d.BBQr == nil || len(d.BBQr.Parts) == 0 {
		return 0, fmt.Errorf("%s: bbqr.parts가 null이거나 비었다", what)
	}
	parts := d.BBQr.Parts
	if err := atIoCheckBBQr(parts, want); err != nil {
		return 0, fmt.Errorf("%s: %v", what, err)
	}
	for n := 0; n < len(parts); n++ {
		p := fmt.Sprintf("/send/drafts/%d/bbqr/%d.png", id, n)
		r, err := e.HTTP.Get(p)
		if err != nil {
			return 0, fmt.Errorf("%s: GET %s: %v", what, p, err)
		}
		if r.Status != 200 {
			return 0, fmt.Errorf("%s: GET %s 응답 상태 %d, 200을 기대함", what, p, r.Status)
		}
		if !atIoIsPNG(r.Body) {
			return 0, fmt.Errorf("%s: %s의 본문이 PNG가 아니다", what, p)
		}
	}
	p := fmt.Sprintf("/send/drafts/%d/bbqr/%d.png", id, len(parts))
	r, err := e.HTTP.Get(p)
	if err != nil {
		return 0, fmt.Errorf("%s: GET %s: %v", what, p, err)
	}
	if r.Status != 404 {
		return 0, fmt.Errorf("%s: GET %s 응답 상태 %d, 404를 기대함", what, p, r.Status)
	}
	return len(parts), nil
}

func atIo03(e *Env) Result {
	if err := atIoNeed(atIo.S, "S", "AT-IO-01"); err != nil {
		return Fail("%v", err)
	}
	if err := atIoNeed(atIo.L, "L", "AT-IO-02"); err != nil {
		return Fail("%v", err)
	}
	if _, err := atIoCheckBBQrDraft(e, "S", atIo.S); err != nil {
		return Fail("%v", err)
	}
	nl, err := atIoCheckBBQrDraft(e, "L", atIo.L)
	if err != nil {
		return Fail("%v", err)
	}
	if nl < 2 {
		return Fail("L의 조각이 %d개다, 둘 이상을 기대함", nl)
	}
	return Pass()
}

// ---- AT-IO-04 ----

func atIo04(e *Env) Result {
	if err := atIoNeed(atIo.S, "S", "AT-IO-01"); err != nil {
		return Fail("%v", err)
	}
	d, err := atIoGetDraft(e, atIo.S)
	if err != nil {
		return Fail("S: %v", err)
	}
	psbt, _, err := atIoPSBT(d)
	if err != nil {
		return Fail("S: %v", err)
	}
	signed, err := atIoSign(e, psbt)
	if err != nil {
		return Fail("S: %v", err)
	}
	_, txid, err := atIoFinalize(e, signed)
	if err != nil {
		return Fail("S: %v", err)
	}
	st, err := atIoPostSigned(e, atIo.S, signed)
	if err != nil {
		return Fail("S: %v", err)
	}
	if err := atIoSigned(e, "S(payload)", atIo.S, st, txid); err != nil {
		return Fail("%v", err)
	}

	id, d2, err := atIoCreate(e, "S2", atIoS2Amount)
	if err != nil {
		return Fail("%v", err)
	}
	atIo.S2 = id
	psbt2, _, err := atIoPSBT(d2)
	if err != nil {
		return Fail("S2: %v", err)
	}
	signed2, err := atIoSign(e, psbt2)
	if err != nil {
		return Fail("S2: %v", err)
	}
	atIo.S2SignedB64 = signed2
	_, txid2, err := atIoFinalize(e, signed2)
	if err != nil {
		return Fail("S2: %v", err)
	}
	bin, err := base64.StdEncoding.DecodeString(signed2)
	if err != nil {
		return Fail("S2: 서명본을 base64로 풀지 못했다")
	}
	st, err = atIoPostSignedFile(e, id, bin)
	if err != nil {
		return Fail("S2: %v", err)
	}
	if err := atIoSigned(e, "S2(file)", id, st, txid2); err != nil {
		return Fail("%v", err)
	}
	return Pass()
}

// ---- AT-IO-05 ----

func atIo05(e *Env) Result {
	id, d, err := atIoCreate(e, "S3", atIoS3Amount)
	if err != nil {
		return Fail("%v", err)
	}
	atIo.S3 = id
	psbt, _, err := atIoPSBT(d)
	if err != nil {
		return Fail("S3: %v", err)
	}
	atIo.S3Unsigned = psbt
	signed, err := atIoSign(e, psbt)
	if err != nil {
		return Fail("S3: %v", err)
	}
	hex, _, err := atIoFinalize(e, signed)
	if err != nil {
		return Fail("S3: %v", err)
	}
	st, err := atIoPostSigned(e, id, hex)
	if err != nil {
		return Fail("S3: %v", err)
	}
	if err := atIoSigned(e, "S3(원시 거래 hex)", id, st, ""); err != nil {
		return Fail("%v", err)
	}
	return Pass()
}

// ---- AT-IO-06 ----

func atIo06(e *Env) Result {
	if err := atIoNeed(atIo.S, "S", "AT-IO-01"); err != nil {
		return Fail("%v", err)
	}
	if err := atIoNeed(atIo.S2, "S2", "AT-IO-04"); err != nil {
		return Fail("%v", err)
	}
	if err := atIoNeed(atIo.S3, "S3", "AT-IO-05"); err != nil {
		return Fail("%v", err)
	}
	if err := atIoNeed(atIo.L, "L", "AT-IO-02"); err != nil {
		return Fail("%v", err)
	}
	if atIo.S2SignedB64 == "" || atIo.S3Unsigned == "" {
		return Fail("AT-IO-04, AT-IO-05가 적어 둔 PSBT가 없다")
	}
	if err := atIoWantStatus(e, "S3(시작 전)", atIo.S3, "signed"); err != nil {
		return Fail("%v", err)
	}
	steps := []struct{ name, payload string }{
		{"서명하지 않은 PSBT", atIo.S3Unsigned},
		{"S2의 서명본", atIo.S2SignedB64},
		{"hello", "hello"},
	}
	for _, s := range steps {
		st, err := atIoPostSigned(e, atIo.S3, s.payload)
		if err != nil {
			return Fail("%s: %v", s.name, err)
		}
		if st != 400 {
			return Fail("%s: POST signed 응답 상태 %d, 400을 기대함", s.name, st)
		}
		if err := atIoWantStatus(e, s.name+" 뒤 S3", atIo.S3, "signed"); err != nil {
			return Fail("%v", err)
		}
	}
	for _, x := range []struct {
		name string
		id   int64
	}{{"S", atIo.S}, {"S2", atIo.S2}, {"S3", atIo.S3}, {"L", atIo.L}} {
		if err := atDraftDelete(e, x.name, x.id); err != nil {
			return Fail("%v", err)
		}
	}
	atIo.S, atIo.S2, atIo.S3, atIo.L = 0, 0, 0, 0
	atIo.S2SignedB64, atIo.S3Unsigned = "", ""
	return Pass()
}
