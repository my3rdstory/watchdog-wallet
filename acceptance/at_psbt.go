package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// 7.5절 PSBT 표: AT-PSBT-01~04. 서명 전 PSBT.
//
// 초안의 PSBT를 bitcoin-cli decodepsbt로 읽어 6.7.4절 5단계의 검증을 시험이 따로 되풀이한다.
// BTC 금액은 모두 json.Number 글자에서 정수 연산(parseBTC)으로 sats로 바꾼다. 부동소수점 비교를 쓰지 않는다.
// 앞 단계의 응답이 기대와 다르면 그 자리에서 FAIL로 돌아간다.
// 실패 문구에는 RPC 비밀번호와 PSBT 전체 문자열을 넣지 않는다.

func init() {
	register(Test{"AT-PSBT-01", "PSBT", "A1 전송 초안의 decodepsbt: 금액, 키 출처, 잔돈 경로, 수수료", atPsbt01})
	register(Test{"AT-PSBT-02", "PSBT", "A2(네스티드) 전송 초안으로 같은 시험과 redeem_script", atPsbt02})
	register(Test{"AT-PSBT-03", "PSBT", "AT-PSBT-01의 초안을 다시 열고 지운다", atPsbt03})
	register(Test{"AT-PSBT-04", "PSBT", "AT-PSBT-02의 초안 출력이 decodepsbt와 같다", atPsbt04})
}

const (
	// 금액 12,345,678 sats는 어느 시나리오 UTXO 금액과도 같지 않아(7.4절) 잔돈 출력이 생긴다.
	// 수수료율 2는 소수가 아니라 vsize × 2가 정수로 떨어진다.
	atPsbtAmount = 12345678
	atPsbtRate   = "2"
)

// 앞 테스트가 뒤 테스트에게 넘기는 상태. 0이면 초안이 없다.
var (
	atPsbtD1, atPsbtD2 int64  // AT-PSBT-01, AT-PSBT-02가 만든 초안 ID
	atPsbtP1, atPsbtP2 string // 그때 적어 둔 unsigned_psbt
)

// ---- 순수 함수 ----

// atPsbtNormPath는 경로의 '를 h로 바꾼다(6.7.4절 5단계). 그 밖의 차이는 그대로 둔다.
func atPsbtNormPath(p string) string { return strings.ReplaceAll(p, "'", "h") }

// atPsbtSats는 BTC JSON 숫자 글자를 정수 연산으로 sats로 바꾼다.
func atPsbtSats(n json.Number) (int64, error) {
	if n == "" {
		return 0, fmt.Errorf("금액이 없다")
	}
	return parseBTC(string(n))
}

type atPsbtDeriv struct {
	Pubkey string `json:"pubkey"`
	FP     string `json:"master_fingerprint"`
	Path   string `json:"path"`
}

type atPsbtDecIn struct {
	Witness *struct {
		Amount json.Number `json:"amount"`
	} `json:"witness_utxo"`
	Derivs []atPsbtDeriv   `json:"bip32_derivs"`
	Redeem json.RawMessage `json:"redeem_script"`
}

type atPsbtDecOut struct {
	Derivs json.RawMessage `json:"bip32_derivs"`
}

type atPsbtDecVin struct {
	Txid string `json:"txid"`
	Vout int64  `json:"vout"`
}

type atPsbtDecVout struct {
	Value json.Number `json:"value"`
	N     int64       `json:"n"`
	SPK   struct {
		Address string `json:"address"`
	} `json:"scriptPubKey"`
}

type atPsbtDec struct {
	Tx struct {
		Vin  []atPsbtDecVin  `json:"vin"`
		Vout []atPsbtDecVout `json:"vout"`
	} `json:"tx"`
	Inputs  []atPsbtDecIn  `json:"inputs"`
	Outputs []atPsbtDecOut `json:"outputs"`
	Fee     *json.Number   `json:"fee"`
}

type atPsbtDraftIn struct {
	Txid   string `json:"txid"`
	Vout   int64  `json:"vout"`
	Value  int64  `json:"value_sats"`
	Branch *int64 `json:"branch"`
	Index  *int64 `json:"index"`
}

type atPsbtDraftOut struct {
	N       *int64 `json:"n"`
	Address string `json:"address"`
	Value   int64  `json:"value_sats"`
	Role    string `json:"role"`
	Branch  *int64 `json:"branch"`
	Index   *int64 `json:"index"`
}

type atPsbtDraft struct {
	Inputs  []atPsbtDraftIn  `json:"inputs"`
	Outputs []atPsbtDraftOut `json:"outputs"`
	Fee     *int64           `json:"fee_sats"`
	PSBT    json.RawMessage  `json:"unsigned_psbt"`
}

func atPsbtOp(txid string, vout int64) string { return txid + ":" + strconv.FormatInt(vout, 10) }

// atPsbtPSBTString은 unsigned_psbt JSON 값을 글자로 읽는다. 없거나 null이거나 빈 문자열이면 오류다.
func atPsbtPSBTString(raw json.RawMessage) (string, error) {
	t := strings.TrimSpace(string(raw))
	if t == "" {
		return "", fmt.Errorf("unsigned_psbt가 없다")
	}
	if t == "null" {
		return "", fmt.Errorf("unsigned_psbt가 null이다")
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", fmt.Errorf("unsigned_psbt가 문자열이 아니다")
	}
	if s == "" {
		return "", fmt.Errorf("unsigned_psbt가 빈 문자열이다")
	}
	return s, nil
}

// atPsbtCheckDerivs는 bip32_derivs 항목이 하나 이상 있고 모두 지문과 경로가 기대와 같은지 본다.
func atPsbtCheckDerivs(ds []atPsbtDeriv, fp, wantPath string) error {
	if len(ds) == 0 {
		return fmt.Errorf("bip32_derivs가 없다")
	}
	for _, d := range ds {
		if d.FP != fp {
			return fmt.Errorf("master_fingerprint %q, %q를 기대함", d.FP, fp)
		}
		if atPsbtNormPath(d.Path) != atPsbtNormPath(wantPath) {
			return fmt.Errorf("path %q, %q를 기대함", d.Path, wantPath)
		}
	}
	return nil
}

// atPsbtJudge는 AT-PSBT-01, AT-PSBT-02의 판정이다. utxos는 outpoint -> value_sats(앱 UTXO 목록),
// to는 시험이 보낸 받는 주소, fp는 계정 지문, acctPath는 계정 객체의 account_path, wantPrefix는 표의 접두(예: 84h/1h/0h)다.
func atPsbtJudge(dec *atPsbtDec, d *atPsbtDraft, utxos map[string]int64, to, fp, acctPath, wantPrefix string, nested bool) error {
	if atPsbtNormPath(acctPath) != wantPrefix {
		return fmt.Errorf("계정 객체의 account_path %q, %q를 기대함", acctPath, wantPrefix)
	}
	base := "m/" + acctPath
	if len(d.Inputs) == 0 {
		return fmt.Errorf("초안에 입력이 없다")
	}
	if len(dec.Tx.Vin) != len(d.Inputs) {
		return fmt.Errorf("tx.vin %d개, 초안 inputs %d개", len(dec.Tx.Vin), len(d.Inputs))
	}
	if len(dec.Inputs) != len(dec.Tx.Vin) {
		return fmt.Errorf("decodepsbt inputs %d개, tx.vin %d개", len(dec.Inputs), len(dec.Tx.Vin))
	}
	byOp := map[string]atPsbtDraftIn{}
	for _, in := range d.Inputs {
		op := atPsbtOp(in.Txid, in.Vout)
		if _, dup := byOp[op]; dup {
			return fmt.Errorf("초안 inputs에 같은 입력 %s이 두 번 있다", op)
		}
		byOp[op] = in
	}
	seen := map[string]bool{}
	for i, vin := range dec.Tx.Vin {
		op := atPsbtOp(vin.Txid, vin.Vout)
		in, ok := byOp[op]
		if !ok {
			return fmt.Errorf("tx.vin[%d] %s이 초안 inputs에 없다", i, op)
		}
		if seen[op] {
			return fmt.Errorf("tx.vin에 같은 입력 %s이 두 번 있다", op)
		}
		seen[op] = true
		pin := dec.Inputs[i]
		if pin.Witness == nil {
			return fmt.Errorf("입력 %s에 witness_utxo가 없다", op)
		}
		amt, err := atPsbtSats(pin.Witness.Amount)
		if err != nil {
			return fmt.Errorf("입력 %s의 witness_utxo.amount: %v", op, err)
		}
		uv, ok := utxos[op]
		if !ok {
			return fmt.Errorf("입력 %s이 A 계정 UTXO 목록에 없다", op)
		}
		if amt != uv {
			return fmt.Errorf("입력 %s의 witness_utxo.amount %d sats, UTXO 목록 %d sats", op, amt, uv)
		}
		if in.Value != uv {
			return fmt.Errorf("입력 %s의 초안 value_sats %d, UTXO 목록 %d", op, in.Value, uv)
		}
		if in.Branch == nil || in.Index == nil {
			return fmt.Errorf("초안 입력 %s에 branch나 index가 없다", op)
		}
		want := fmt.Sprintf("%s/%d/%d", base, *in.Branch, *in.Index)
		if err := atPsbtCheckDerivs(pin.Derivs, fp, want); err != nil {
			return fmt.Errorf("입력 %s: %v", op, err)
		}
		if nested {
			if err := atPsbtHasRedeem(pin.Redeem); err != nil {
				return fmt.Errorf("입력 %s: %v", op, err)
			}
		}
	}
	if len(d.Outputs) != len(dec.Outputs) || len(dec.Outputs) != len(dec.Tx.Vout) {
		return fmt.Errorf("출력 수가 다르다: 초안 %d개, decodepsbt outputs %d개, tx.vout %d개", len(d.Outputs), len(dec.Outputs), len(dec.Tx.Vout))
	}
	nSeen := map[int64]bool{}
	for _, o := range d.Outputs {
		if o.N == nil || *o.N < 0 || int(*o.N) >= len(dec.Outputs) {
			return fmt.Errorf("초안 출력의 n이 없거나 범위 밖이다")
		}
		if nSeen[*o.N] {
			return fmt.Errorf("초안 출력의 n=%d이 두 번 있다", *o.N)
		}
		nSeen[*o.N] = true
	}
	// 받는 주소가 to인 tx.vout이 정확히 하나이고 그 n이 role recipient 출력의 n과 같다.
	var toN []int64
	for _, v := range dec.Tx.Vout {
		if v.SPK.Address == to {
			toN = append(toN, v.N)
		}
	}
	if len(toN) != 1 {
		return fmt.Errorf("tx.vout에서 받는 주소 출력이 %d개다, 1개를 기대함", len(toN))
	}
	if int(toN[0]) >= len(dec.Outputs) || toN[0] < 0 {
		return fmt.Errorf("받는 주소 출력의 n이 범위 밖이다")
	}
	noDerivs := func(raw json.RawMessage) bool {
		t := strings.TrimSpace(string(raw))
		return t == "" || t == "null" || t == "[]"
	}
	if !noDerivs(dec.Outputs[toN[0]].Derivs) {
		return fmt.Errorf("받는 출력(n=%d)에 bip32_derivs가 있다", toN[0])
	}
	var changes, recips int
	for _, o := range d.Outputs {
		po := dec.Outputs[*o.N]
		switch o.Role {
		case "change":
			changes++
			if o.Branch == nil || o.Index == nil {
				return fmt.Errorf("잔돈 출력에 branch나 index가 없다")
			}
			if *o.Branch != 1 {
				return fmt.Errorf("잔돈 출력의 branch %d, 1을 기대함", *o.Branch)
			}
			var ds []atPsbtDeriv
			if !noDerivs(po.Derivs) {
				if err := json.Unmarshal(po.Derivs, &ds); err != nil {
					return fmt.Errorf("잔돈 출력의 bip32_derivs를 읽지 못했다")
				}
			}
			if err := atPsbtCheckDerivs(ds, fp, fmt.Sprintf("%s/1/%d", base, *o.Index)); err != nil {
				return fmt.Errorf("잔돈 출력: %v", err)
			}
		case "recipient":
			recips++
			if *o.N != toN[0] {
				return fmt.Errorf("role recipient 출력의 n=%d, 받는 주소 출력의 n=%d", *o.N, toN[0])
			}
			if !noDerivs(po.Derivs) {
				return fmt.Errorf("받는 출력(n=%d)에 bip32_derivs가 있다", *o.N)
			}
		default:
			return fmt.Errorf("모르는 role %q 출력이 있다", o.Role)
		}
	}
	if recips != 1 {
		return fmt.Errorf("role recipient 출력이 %d개다, 1개를 기대함", recips)
	}
	if changes != 1 {
		return fmt.Errorf("role change 출력이 %d개다, 1개를 기대함(시험 조건 불충족)", changes)
	}
	if dec.Fee == nil {
		return fmt.Errorf("decodepsbt에 fee가 없다")
	}
	fee, err := atPsbtSats(*dec.Fee)
	if err != nil {
		return fmt.Errorf("decodepsbt fee: %v", err)
	}
	if d.Fee == nil {
		return fmt.Errorf("초안에 fee_sats가 없다")
	}
	if fee != *d.Fee {
		return fmt.Errorf("decodepsbt fee %d sats, 초안 fee_sats %d", fee, *d.Fee)
	}
	return nil
}

func atPsbtHasRedeem(raw json.RawMessage) error {
	t := strings.TrimSpace(string(raw))
	if t == "" || t == "null" {
		return fmt.Errorf("redeem_script가 없다")
	}
	var r struct {
		Hex string `json:"hex"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.Hex == "" {
		return fmt.Errorf("redeem_script의 hex가 없거나 비었다")
	}
	return nil
}

// atPsbtCompareOutputs는 초안 outputs의 (n, address, value_sats) 집합이 tx.vout의 집합과 같은지 본다.
func atPsbtCompareOutputs(dec *atPsbtDec, d *atPsbtDraft) error {
	key := func(n int64, addr string, v int64) string {
		return fmt.Sprintf("%d|%s|%d", n, addr, v)
	}
	var want, got []string
	for _, o := range d.Outputs {
		if o.N == nil {
			return fmt.Errorf("초안 출력에 n이 없다")
		}
		want = append(want, key(*o.N, o.Address, o.Value))
	}
	for _, o := range dec.Tx.Vout {
		v, err := atPsbtSats(o.Value)
		if err != nil {
			return fmt.Errorf("tx.vout[%d]의 value: %v", o.N, err)
		}
		got = append(got, key(o.N, o.SPK.Address, v))
	}
	if len(want) != len(got) {
		return fmt.Errorf("초안 outputs %d개, tx.vout %d개", len(want), len(got))
	}
	sort.Strings(want)
	sort.Strings(got)
	for i := range want {
		if want[i] != got[i] {
			return fmt.Errorf("초안 outputs와 tx.vout의 (n, address, value)가 다르다")
		}
	}
	return nil
}

var atPsbtLongTokenRe = regexp.MustCompile(`[A-Za-z0-9+/=]{40,}`)

// atPsbtScrub는 오류 글에서 PSBT로 보일 수 있는 긴 토큰을 지우고 길이를 줄인다.
func atPsbtScrub(msg, psbt string) string {
	if psbt != "" {
		msg = strings.ReplaceAll(msg, psbt, "<psbt>")
	}
	msg = atPsbtLongTokenRe.ReplaceAllString(msg, "<긴 값>")
	if r := []rune(msg); len(r) > 200 {
		msg = string(r[:200]) + "…"
	}
	return msg
}

// ---- 앱, 코어 호출 ----

func atPsbtDecode(e *Env, psbt string) (*atPsbtDec, error) {
	out, err := e.CLI.Call("decodepsbt", psbt)
	if err != nil {
		return nil, fmt.Errorf("decodepsbt 실패: %s", atPsbtScrub(err.Error(), psbt))
	}
	var dec atPsbtDec
	if err := DecodeJSON(out, &dec); err != nil {
		return nil, fmt.Errorf("decodepsbt 결과를 읽지 못했다")
	}
	return &dec, nil
}

func atPsbtGetDraft(e *Env, id int64) (*atPsbtDraft, error) {
	var d atPsbtDraft
	if err := e.HTTP.GetJSON(fmt.Sprintf("/api/drafts/%d", id), &d); err != nil {
		return nil, err
	}
	return &d, nil
}

func atPsbtUtxoMap(e *Env, acct int64) (map[string]int64, error) {
	us, err := atDraftUtxos(e, acct)
	if err != nil {
		return nil, err
	}
	m := map[string]int64{}
	for _, u := range us {
		m[u.outpoint()] = u.Value
	}
	return m, nil
}

// atPsbtRun은 AT-PSBT-01, AT-PSBT-02의 공통 몸이다. 초안 ID와 PSBT를 idOut, psbtOut에 남긴다.
func atPsbtRun(e *Env, acctIdx int, wantPrefix string, nested bool, idOut *int64, psbtOut *string) Result {
	*idOut, *psbtOut = 0, ""
	ids, _, err := atDraftAccounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	acct := ids[acctIdx]
	ao, err := getAccount(e, acct)
	if err != nil {
		return Fail("계정 객체: %v", err)
	}
	if ao.MasterFingerprint == "" || ao.AccountPath == "" {
		return Fail("계정 객체에 master_fingerprint나 account_path가 없다")
	}
	utxos, err := atPsbtUtxoMap(e, acct)
	if err != nil {
		return Fail("%v", err)
	}
	to, err := atDraftMinerAddr(e)
	if err != nil {
		return Fail("%v", err)
	}
	id, err := atDraftCreate303(e, "초안", atDraftForm(acct, to, atPsbtAmount, atPsbtRate))
	if err != nil {
		return Fail("%v", err)
	}
	*idOut = id
	var raw struct {
		PSBT json.RawMessage `json:"unsigned_psbt"`
	}
	if err := e.HTTP.GetJSON(fmt.Sprintf("/api/drafts/%d", id), &raw); err != nil {
		return Fail("%v", err)
	}
	psbt, err := atPsbtPSBTString(raw.PSBT)
	if err != nil {
		return Fail("%v", err)
	}
	*psbtOut = psbt
	d, err := atPsbtGetDraft(e, id)
	if err != nil {
		return Fail("%v", err)
	}
	dec, err := atPsbtDecode(e, psbt)
	if err != nil {
		return Fail("%v", err)
	}
	if err := atPsbtJudge(dec, d, utxos, to, ao.MasterFingerprint, ao.AccountPath, wantPrefix, nested); err != nil {
		return Fail("%v", err)
	}
	return Pass()
}

func atPsbt01(e *Env) Result {
	atPsbtD1, atPsbtP1 = 0, ""
	return atPsbtRun(e, A1, "84h/1h/0h", false, &atPsbtD1, &atPsbtP1)
}

func atPsbt02(e *Env) Result {
	atPsbtD2, atPsbtP2 = 0, ""
	return atPsbtRun(e, A2, "49h/1h/0h", true, &atPsbtD2, &atPsbtP2)
}

func atPsbt03(e *Env) (res Result) {
	if atPsbtD1 == 0 {
		return Fail("AT-PSBT-01의 초안이 없다")
	}
	if atPsbtP1 == "" {
		return Fail("AT-PSBT-01이 적어 둔 unsigned_psbt가 없다")
	}
	ids, _, err := atDraftAccounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	a1 := ids[A1]
	id := atPsbtD1
	deleted := false
	var extra int64 // 새로 만든 초안
	defer func() {
		if res.Status != StatusPass {
			if !deleted {
				_ = atDraftDelete(e, "정리", id)
			}
			if extra != 0 {
				_ = atDraftDelete(e, "정리", extra)
			}
		}
	}()

	page := fmt.Sprintf("/send/drafts/%d", id)
	r, err := e.HTTP.Get(page)
	if err != nil {
		return Fail("GET %s: %v", page, err)
	}
	if r.Status != 200 {
		return Fail("GET %s 응답 상태 %d, 200을 기대함", page, r.Status)
	}
	okStatus := false
	for _, m := range startTagsWithAttr(r.Text(), "data-draft-status") {
		if m["data-draft-status"] == "draft" {
			okStatus = true
		}
	}
	if !okStatus {
		return Fail("GET %s의 HTML에 data-draft-status=\"draft\"가 없다", page)
	}

	var raw struct {
		PSBT json.RawMessage `json:"unsigned_psbt"`
	}
	if err := e.HTTP.GetJSON(fmt.Sprintf("/api/drafts/%d", id), &raw); err != nil {
		return Fail("%v", err)
	}
	again, err := atPsbtPSBTString(raw.PSBT)
	if err != nil {
		return Fail("다시 받은 값: %v", err)
	}
	if again != atPsbtP1 {
		return Fail("다시 받은 unsigned_psbt(길이 %d)가 만들 때 적어 둔 값(길이 %d)과 다르다", len(again), len(atPsbtP1))
	}
	d, err := atPsbtGetDraft(e, id)
	if err != nil {
		return Fail("%v", err)
	}

	lp := "/send?account=" + strconv.FormatInt(a1, 10)
	lr, err := e.HTTP.Get(lp)
	if err != nil {
		return Fail("GET %s: %v", lp, err)
	}
	if lr.Status != 200 {
		return Fail("GET %s 응답 상태 %d, 200을 기대함", lp, lr.Status)
	}
	found := false
	for _, m := range startTagsWithAttr(lr.Text(), "href") {
		if m["href"] == page {
			found = true
		}
	}
	if !found {
		return Fail("GET %s의 HTML에 %s로 가는 링크(href)가 없다", lp, page)
	}

	if len(d.Inputs) == 0 {
		return Fail("초안에 입력이 없다")
	}
	if err := atDraftDelete(e, "초안", id); err != nil {
		return Fail("%v", err)
	}
	deleted = true

	to, err := atDraftMinerAddr(e)
	if err != nil {
		return Fail("%v", err)
	}
	form := atDraftForm(a1, to, atPsbtAmount, atPsbtRate)
	for _, in := range d.Inputs {
		form.Add("utxo", atPsbtOp(in.Txid, in.Vout))
	}
	extra, err = atDraftCreate303(e, "입력을 utxo=로 고른 새 초안", form)
	if err != nil {
		return Fail("%v", err)
	}
	nd, err := atPsbtGetDraft(e, extra)
	if err != nil {
		return Fail("%v", err)
	}
	want := map[string]bool{}
	for _, in := range d.Inputs {
		want[atPsbtOp(in.Txid, in.Vout)] = true
	}
	if len(nd.Inputs) != len(want) {
		return Fail("새 초안의 입력 %d개, 고른 %d개", len(nd.Inputs), len(want))
	}
	for _, in := range nd.Inputs {
		if !want[atPsbtOp(in.Txid, in.Vout)] {
			return Fail("새 초안에 고르지 않은 입력 %s이 있다", atPsbtOp(in.Txid, in.Vout))
		}
	}
	nid := extra
	if err := atDraftDelete(e, "새 초안", nid); err != nil {
		return Fail("%v", err)
	}
	extra = 0
	return Pass()
}

func atPsbt04(e *Env) (res Result) {
	if atPsbtD2 == 0 {
		return Fail("AT-PSBT-02의 초안이 없다")
	}
	id := atPsbtD2
	deleted := false
	defer func() {
		if res.Status != StatusPass && !deleted {
			_ = atDraftDelete(e, "정리", id)
		}
	}()
	psbt := atPsbtP2
	if psbt == "" {
		return Fail("AT-PSBT-02가 적어 둔 unsigned_psbt가 없다")
	}
	d, err := atPsbtGetDraft(e, id)
	if err != nil {
		return Fail("%v", err)
	}
	dec, err := atPsbtDecode(e, psbt)
	if err != nil {
		return Fail("%v", err)
	}
	if err := atPsbtCompareOutputs(dec, d); err != nil {
		return Fail("%v", err)
	}
	if err := atDraftDelete(e, "초안", id); err != nil {
		return Fail("%v", err)
	}
	deleted = true
	return Pass()
}
