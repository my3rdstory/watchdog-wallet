package main

import (
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// 7.5절 BCAST 표: AT-BCAST-01~05. 서명본 검증(testmempoolaccept)과 전파.
//
// 서명과 들여오기는 IO 영역 테스트와 같은 방법(시험용 서명 지갑 walletprocesspsbt, payload 글자)이다.
// 앞 단계의 응답이 기대와 다르면 그 자리에서 FAIL로 돌아가고 뒤 단계(블록 만들기, 지우기)는 하지 않는다.
// 실패 문구와 출력에는 RPC 비밀번호, PSBT와 서명본 전체, 원시 거래 hex를 넣지 않는다.
// 개인 키가 나오는 호출은 쓰지 않는다.

func init() {
	register(Test{"AT-BCAST-01", "BCAST", "다른 거래가 입력을 먼저 쓴 서명본은 들여오기가 400이고 초안은 draft 그대로다", atBcast01})
	register(Test{"AT-BCAST-02", "BCAST", "A1 초안 Y를 서명, 들여오기, 전파하면 broadcast이고 멤풀과 미확인 거래 목록에 있다", atBcast02})
	register(Test{"AT-BCAST-03", "BCAST", "블록 하나를 만들고 W, C1~C3, 채굴 지갑 gettransaction에 받는 금액이 같은 receive 항목이 있다", atBcast03})
	register(Test{"AT-BCAST-04", "BCAST", "Y에 전파를 한 번 더 요청하면 303이고 broadcast, txid 그대로, 오류 없음", atBcast04})
	register(Test{"AT-BCAST-05", "BCAST", "A2(네스티드)로 초안을 서명, 들여오기, 전파하고 블록 하나, W, C1~C3", atBcast05})
}

const (
	// 표가 정하지 않은 값. Y는 1,000,000 sats 안팎, A2 초안은 100,000 sats로 작게 잡아 입력 하나만 쓰이게 한다.
	// 둘 다 자동 선택(일반 흐름), 수수료율 2(atIoRate).
	atBcastYAmount  = 1000000
	atBcastA2Amount = 100000
	// AT-BCAST-01의 X는 표대로 1,000,000 sats를 수수료율 1로 보낸다.
	atBcastXAmount = 1000000
	atBcastXRate   = "1"
)

// 앞 테스트가 뒤 테스트에게 넘기는 상태. 0이나 빈 값이면 없다.
var atBcast struct {
	Y         int64    // AT-BCAST-02가 만든 초안 ID
	Txid      string   // Y의 txid. AT-BCAST-02가 전파한 뒤 적는다.
	RecipSats int64    // Y의 받는 출력(role recipient) value_sats
	Inputs    []string // Y의 입력 outpoint
}

// ---- 순수 함수 ----

var atBcastFormErrRe = regexp.MustCompile(`(?s)<div\b[^>]*\bid="form-error"[^>]*>(.*?)</div>`)

// atBcastFormErrorText는 #form-error 요소 안의 글자를 HTML 이스케이프를 풀어 돌려준다. 요소가 없으면 false다.
func atBcastFormErrorText(doc string) (string, bool) {
	if !hasFormError(doc) {
		return "", false
	}
	m := atBcastFormErrRe.FindStringSubmatch(doc)
	if m == nil {
		return "", false
	}
	return html.UnescapeString(m[1]), true
}

// atBcastParseTMA는 testmempoolaccept 결과 한 건을 읽는다. allowed가 JSON false이고
// reject-reason이 비어 있지 않은 문자열일 때만 그 문구를 돌려준다.
func atBcastParseTMA(out string) (string, error) {
	var arr []struct {
		Allowed *bool   `json:"allowed"`
		Reason  *string `json:"reject-reason"`
	}
	if err := json.Unmarshal([]byte(out), &arr); err != nil {
		return "", fmt.Errorf("testmempoolaccept 결과를 읽지 못했다")
	}
	if len(arr) != 1 {
		return "", fmt.Errorf("testmempoolaccept 결과가 %d건이다, 1건을 기대함", len(arr))
	}
	r := arr[0]
	if r.Allowed == nil || *r.Allowed {
		return "", fmt.Errorf("testmempoolaccept의 allowed가 false가 아니다(시험 조건이 맞지 않는다)")
	}
	if r.Reason == nil || strings.TrimSpace(*r.Reason) == "" {
		return "", fmt.Errorf("testmempoolaccept의 reject-reason이 비어 있다")
	}
	return *r.Reason, nil
}

// atBcastHasReceive는 gettransaction 결과의 details에 category가 receive이고 금액이 wantSats인 항목이 있는지 본다.
// 금액은 BTC 소수 글자를 정수 연산(sats)으로 바꿔 견준다.
func atBcastHasReceive(out string, wantSats int64) (bool, error) {
	var res struct {
		Details []struct {
			Category string      `json:"category"`
			Amount   json.Number `json:"amount"`
		} `json:"details"`
	}
	if err := DecodeJSON(out, &res); err != nil {
		return false, fmt.Errorf("gettransaction 결과를 읽지 못했다")
	}
	var seen []string
	for _, d := range res.Details {
		if d.Category != "receive" {
			continue
		}
		v, err := parseBTC(d.Amount.String())
		if err != nil {
			return false, fmt.Errorf("receive 항목의 금액: %v", err)
		}
		if v == wantSats {
			return true, nil
		}
		seen = append(seen, strconv.FormatInt(v, 10))
	}
	return false, fmt.Errorf("details에 금액 %d sats의 receive 항목이 없다(receive 금액: %v)", wantSats, seen)
}

// atBcastRecipientSats는 초안의 받는 출력(role recipient) 금액이다. 정확히 하나여야 한다.
func atBcastRecipientSats(d *atDraftDraft) (int64, error) {
	var n int
	var v int64
	for _, o := range d.Outputs {
		if o.Role == "recipient" {
			n++
			v = o.Value
		}
	}
	if n != 1 {
		return 0, fmt.Errorf("role이 recipient인 출력이 %d개다, 1개를 기대함", n)
	}
	return v, nil
}

// ---- 앱, 코어 호출 ----

func atBcastOutpoints(ins []atDraftDraftIn) []string {
	var s []string
	for _, in := range ins {
		s = append(s, in.Txid+":"+strconv.FormatInt(in.Vout, 10))
	}
	return s
}

// atBcastCreate는 계정(A1, A2 번호)에서 채굴 지갑의 새 주소로 자동 선택 초안을 만든다. utxo가 비어 있지 않으면 utxo=로 고른다.
func atBcastCreate(e *Env, what string, acct int, amount int64, rate, utxo string) (int64, error) {
	ids, _, err := atDraftAccounts(e)
	if err != nil {
		return 0, err
	}
	to, err := atDraftMinerAddr(e)
	if err != nil {
		return 0, err
	}
	f := atDraftForm(ids[acct], to, amount, rate)
	if utxo != "" {
		f.Add("utxo", utxo)
	}
	return atDraftCreate303(e, what, f)
}

// atBcastSignImport는 초안을 서명하고 들여와 303, signed, txid를 판정한다. 완결된 거래의 txid를 돌려준다.
func atBcastSignImport(e *Env, what string, id int64) (string, error) {
	d, err := atIoGetDraft(e, id)
	if err != nil {
		return "", fmt.Errorf("%s: %v", what, err)
	}
	psbt, _, err := atIoPSBT(d)
	if err != nil {
		return "", fmt.Errorf("%s: %v", what, err)
	}
	signed, err := atIoSign(e, psbt)
	if err != nil {
		return "", fmt.Errorf("%s: %v", what, err)
	}
	_, txid, err := atIoFinalize(e, signed)
	if err != nil {
		return "", fmt.Errorf("%s: %v", what, err)
	}
	st, err := atIoPostSigned(e, id, signed)
	if err != nil {
		return "", fmt.Errorf("%s: %v", what, err)
	}
	if err := atIoSigned(e, what, id, st, txid); err != nil {
		return "", err
	}
	return txid, nil
}

// atBcastBroadcast는 POST /send/drafts/{id}/broadcast를 보내 303과 Location을 판정한다.
func atBcastBroadcast(e *Env, what string, id int64) error {
	path := fmt.Sprintf("/send/drafts/%d/broadcast", id)
	r, err := atDraftPost(e, path, url.Values{})
	if err != nil {
		return fmt.Errorf("%s: POST broadcast: %v", what, err)
	}
	if r.Status != 303 {
		return fmt.Errorf("%s: POST broadcast 응답 상태 %d, 303을 기대함", what, r.Status)
	}
	if want := fmt.Sprintf("/send/drafts/%d", id); r.Location() != want {
		return fmt.Errorf("%s: POST broadcast의 Location %q, %q를 기대함", what, r.Location(), want)
	}
	return nil
}

// atBcastDraftTxid는 초안 객체의 txid 글자를 읽는다.
func atBcastDraftTxid(e *Env, id int64) (string, error) {
	d, err := atIoGetDraft(e, id)
	if err != nil {
		return "", err
	}
	var s string
	if err := json.Unmarshal(d.Txid, &s); err != nil || s == "" {
		return "", fmt.Errorf("초안 객체의 txid가 문자열이 아니다(%s)", strings.TrimSpace(string(d.Txid)))
	}
	return s, nil
}

// atBcastWantAPIStatus는 /api/drafts/{id}의 status를 견준다.
func atBcastWantAPIStatus(e *Env, what string, id int64, want string) error {
	d, err := atIoGetDraft(e, id)
	if err != nil {
		return fmt.Errorf("%s: %v", what, err)
	}
	if d.Status != want {
		return fmt.Errorf("%s: /api/drafts/%d의 status=%q, %q를 기대함", what, id, d.Status, want)
	}
	return nil
}

func atBcastInMempool(e *Env, txid string) (bool, error) {
	var pool []string
	if err := e.CLI.JSON(CallOpts{}, &pool, "getrawmempool"); err != nil {
		return false, err
	}
	for _, t := range pool {
		if t == txid {
			return true, nil
		}
	}
	return false, nil
}

// ---- AT-BCAST-01 ----

func atBcast01(e *Env) Result {
	atBcast.Y, atBcast.Txid, atBcast.RecipSats, atBcast.Inputs = 0, "", 0, nil
	ids, wids, err := atDraftAccounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	us, err := atDraftUtxos(e, ids[A1])
	if err != nil {
		return Fail("%v", err)
	}
	u, ok := atDraftPickU(us)
	if !ok {
		return Fail("쓸 UTXO 후보 가운데 확정이고 locked_by_draft_id가 null인 것이 없다")
	}
	x, err := atBcastCreate(e, "X", A1, atBcastXAmount, atBcastXRate, u.outpoint())
	if err != nil {
		return Fail("%v", err)
	}
	d, err := atIoGetDraft(e, x)
	if err != nil {
		return Fail("X: %v", err)
	}
	if ops := atBcastOutpoints(d.Inputs); len(ops) != 1 || ops[0] != u.outpoint() {
		return Fail("X의 입력이 utxo=로 고른 UTXO 하나(%s)가 아니다(입력 %d개)", u.outpoint(), len(ops))
	}
	psbt, _, err := atIoPSBT(d)
	if err != nil {
		return Fail("X: %v", err)
	}
	signed, err := atIoSign(e, psbt)
	if err != nil {
		return Fail("X: %v", err)
	}
	hex, _, err := atIoFinalize(e, signed)
	if err != nil {
		return Fail("X: %v", err)
	}
	// 들여오기 전에 시험용 서명 지갑이 같은 입력을 먼저 쓴다(충돌 거래, 수수료율 2).
	spendTo, err := atDraftMinerAddr(e)
	if err != nil {
		return Fail("%v", err)
	}
	if err := atDraftSignerSpend(e, u, spendTo); err != nil {
		return Fail("시험용 서명 지갑이 X의 입력을 쓰는 거래: %v", atIoCli(err, ""))
	}
	out, err := e.CLI.Call("testmempoolaccept", `["`+hex+`"]`)
	if err != nil {
		return Fail("testmempoolaccept: %v", atIoCli(err, hex))
	}
	reason, err := atBcastParseTMA(out)
	if err != nil {
		return Fail("%v", err)
	}
	r, err := atDraftPost(e, fmt.Sprintf("/send/drafts/%d/signed", x), url.Values{"payload": {signed}})
	if err != nil {
		return Fail("X: %v", err)
	}
	if r.Status != 400 {
		return Fail("X: POST signed 응답 상태 %d, 400을 기대함(reject-reason: %q)", r.Status, reason)
	}
	text, found := atBcastFormErrorText(r.Text())
	if !found {
		return Fail(`X: 400 응답에 <div id="form-error" role="alert">가 없다(testmempoolaccept의 reject-reason: %q)`, reason)
	}
	if !strings.Contains(text, reason) {
		return Fail("X: #form-error에 testmempoolaccept의 reject-reason %q가 없다", reason)
	}
	if err := atBcastWantAPIStatus(e, "들여오기 거절 뒤 X", x, "draft"); err != nil {
		return Fail("%v", err)
	}
	if err := atIoWantStatus(e, "들여오기 거절 뒤 X", x, "draft"); err != nil {
		return Fail("%v", err)
	}
	if err := atDraftDelete(e, "X", x); err != nil {
		return Fail("%v", err)
	}
	if err := GenerateBlocks(e.CLI, 1); err != nil {
		return Fail("블록 만들기: %v", err)
	}
	if err := e.WaitSync(wids); err != nil {
		return Fail("W: %v", err)
	}
	return Pass()
}

// ---- AT-BCAST-02 ----

func atBcast02(e *Env) Result {
	atBcast.Y, atBcast.Txid, atBcast.RecipSats, atBcast.Inputs = 0, "", 0, nil
	ids, wids, err := atDraftAccounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	y, err := atBcastCreate(e, "Y", A1, atBcastYAmount, atIoRate, "")
	if err != nil {
		return Fail("%v", err)
	}
	dr, err := atDraftGetDraft(e, y)
	if err != nil {
		return Fail("Y: %v", err)
	}
	recip, err := atBcastRecipientSats(dr)
	if err != nil {
		return Fail("Y: %v", err)
	}
	if len(dr.Inputs) == 0 {
		return Fail("Y에 입력이 없다")
	}
	txid, err := atBcastSignImport(e, "Y", y)
	if err != nil {
		return Fail("%v", err)
	}
	if err := atBcastBroadcast(e, "Y", y); err != nil {
		return Fail("%v", err)
	}
	if err := atIoWantStatus(e, "전파 뒤 Y", y, "broadcast"); err != nil {
		return Fail("%v", err)
	}
	got, err := atBcastDraftTxid(e, y)
	if err != nil {
		return Fail("전파 뒤 Y: %v", err)
	}
	if got != txid {
		return Fail("전파 뒤 Y의 txid %s, 서명본을 완결한 거래의 ID %s를 기대함", got, txid)
	}
	in, err := atBcastInMempool(e, txid)
	if err != nil {
		return Fail("getrawmempool: %v", err)
	}
	if !in {
		return Fail("Y의 txid %s가 getrawmempool에 없다", txid)
	}
	if err := e.WaitSync(wids); err != nil {
		return Fail("W: %v", err)
	}
	var txs struct {
		Transactions []appTx `json:"transactions"`
	}
	if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d/transactions", ids[A1]), &txs); err != nil {
		return Fail("%v", err)
	}
	found := false
	for _, t := range txs.Transactions {
		if t.Txid != txid {
			continue
		}
		found = true
		h, err := t.BlockH.nullable("block_height")
		if err != nil {
			return Fail("A1 거래 목록의 Y 거래: %v", err)
		}
		if h != nil {
			return Fail("A1 거래 목록의 Y 거래 block_height가 %d, null(미확인)을 기대함", *h)
		}
	}
	if !found {
		return Fail("A1 거래 목록에 Y의 거래 %s가 없다", txid)
	}
	var ul struct {
		Utxos []appUTXO `json:"utxos"`
	}
	if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d/utxos", ids[A1]), &ul); err != nil {
		return Fail("%v", err)
	}
	inputs := atBcastOutpoints(dr.Inputs)
	spent := map[string]bool{}
	for _, op := range inputs {
		spent[op] = true
	}
	for _, u := range ul.Utxos {
		if u.Vout.Null || !u.Vout.Set {
			return Fail("UTXO 객체의 vout이 없다")
		}
		op := u.Txid + ":" + strconv.FormatInt(u.Vout.V, 10)
		if !spent[op] {
			continue
		}
		s, err := u.SpentByMem.nullable("spent_by_mempool_txid")
		if err != nil {
			return Fail("Y의 입력 %s: %v", op, err)
		}
		if s == nil || *s != txid {
			return Fail("Y의 입력 %s가 UTXO 목록에 있고 spent_by_mempool_txid가 Y의 거래 %s가 아니다", op, txid)
		}
	}
	atBcast.Y, atBcast.Txid, atBcast.RecipSats, atBcast.Inputs = y, txid, recip, inputs
	return Pass()
}

// ---- AT-BCAST-03 ----

func atBcast03(e *Env) Result {
	if err := atIoNeed(atBcast.Y, "Y", "AT-BCAST-02"); err != nil {
		return Fail("%v", err)
	}
	if atBcast.Txid == "" || atBcast.RecipSats == 0 {
		return Fail("Y의 txid나 받는 출력 금액이 없다(AT-BCAST-02가 먼저 통과해야 한다)")
	}
	_, wids, err := atDraftAccounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	if err := GenerateBlocks(e.CLI, 1); err != nil {
		return Fail("블록 만들기: %v", err)
	}
	if err := e.Reconcile("BCAST", wids); err != nil {
		return Fail("W, C1~C3: %v", err)
	}
	out, err := e.CLI.WalletCall(WalletMiner, "gettransaction", atBcast.Txid)
	if err != nil {
		return Fail("gettransaction: %v", atIoCli(err, ""))
	}
	ok, err := atBcastHasReceive(out, atBcast.RecipSats)
	if err != nil {
		return Fail("채굴 지갑 gettransaction %s: %v", atBcast.Txid, err)
	}
	if !ok {
		return Fail("채굴 지갑 gettransaction %s에 받는 금액이 맞는 receive 항목이 없다", atBcast.Txid)
	}
	return Pass()
}

// ---- AT-BCAST-04 ----

func atBcast04(e *Env) Result {
	if err := atIoNeed(atBcast.Y, "Y", "AT-BCAST-02"); err != nil {
		return Fail("%v", err)
	}
	if atBcast.Txid == "" {
		return Fail("Y의 txid가 없다(AT-BCAST-02가 먼저 통과해야 한다)")
	}
	y := atBcast.Y
	path := fmt.Sprintf("/send/drafts/%d/broadcast", y)
	r, err := atDraftPost(e, path, url.Values{})
	if err != nil {
		return Fail("POST %s: %v", path, err)
	}
	if r.Status != 303 {
		return Fail("POST %s 응답 상태 %d, 303을 기대함", path, r.Status)
	}
	if want := fmt.Sprintf("/send/drafts/%d", y); r.Location() != want {
		return Fail("POST %s의 Location %q, %q를 기대함", path, r.Location(), want)
	}
	if err := atBcastWantAPIStatus(e, "다시 전파한 뒤 Y", y, "broadcast"); err != nil {
		return Fail("%v", err)
	}
	if err := atIoWantStatus(e, "다시 전파한 뒤 Y", y, "broadcast"); err != nil {
		return Fail("%v", err)
	}
	got, err := atBcastDraftTxid(e, y)
	if err != nil {
		return Fail("다시 전파한 뒤 Y: %v", err)
	}
	if got != atBcast.Txid {
		return Fail("다시 전파한 뒤 Y의 txid %s, AT-BCAST-02의 값 %s를 기대함", got, atBcast.Txid)
	}
	page := fmt.Sprintf("/send/drafts/%d", y)
	pr, err := e.HTTP.Get(page)
	if err != nil {
		return Fail("GET %s: %v", page, err)
	}
	if pr.Status != 200 {
		return Fail("GET %s 응답 상태 %d, 200을 기대함", page, pr.Status)
	}
	if hasFormError(pr.Text()) {
		return Fail("GET %s에 #form-error가 있다", page)
	}
	return Pass()
}

// ---- AT-BCAST-05 ----

func atBcast05(e *Env) Result {
	_, wids, err := atDraftAccounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	id, err := atBcastCreate(e, "A2 초안", A2, atBcastA2Amount, atIoRate, "")
	if err != nil {
		return Fail("%v", err)
	}
	txid, err := atBcastSignImport(e, "A2 초안", id)
	if err != nil {
		return Fail("%v", err)
	}
	if err := atBcastBroadcast(e, "A2 초안", id); err != nil {
		return Fail("%v", err)
	}
	if err := atIoWantStatus(e, "전파 뒤 A2 초안", id, "broadcast"); err != nil {
		return Fail("%v", err)
	}
	got, err := atBcastDraftTxid(e, id)
	if err != nil {
		return Fail("전파 뒤 A2 초안: %v", err)
	}
	if got != txid {
		return Fail("전파 뒤 A2 초안의 txid %s, 서명본을 완결한 거래의 ID %s를 기대함", got, txid)
	}
	if err := GenerateBlocks(e.CLI, 1); err != nil {
		return Fail("블록 만들기: %v", err)
	}
	if err := e.Reconcile("BCAST", wids); err != nil {
		return Fail("W, C1~C3: %v", err)
	}
	return Pass()
}
