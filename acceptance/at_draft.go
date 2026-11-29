package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// 7.5절 DRAFT 표: AT-DRAFT-01~05. 전송 화면, 수수료율 제안, 코인 선택, 잔돈 주소.
//
// 금액과 수수료율 비교는 모두 정수다(수수료율은 10배 정수). 부동소수점 비교를 쓰지 않는다.
// 앞 단계의 응답이 기대와 다르면 그 자리에서 FAIL로 돌아가고 뒤 단계와 정리용 지우기는 하지 않는다.
// 실패 문구에는 RPC 비밀번호, 세션 쿠키, 응답 본문 전체를 넣지 않는다.

func init() {
	register(Test{"AT-DRAFT-01", "DRAFT", "수수료율 제안이 노드 값과 같고 전송 화면의 입력값도 같다", atDraft01})
	register(Test{"AT-DRAFT-02", "DRAFT", "A1에서 채굴 지갑 새 주소로 30,000,000 sats 초안 D1(수수료율 2.5, 자동 선택)", atDraft02})
	register(Test{"AT-DRAFT-03", "DRAFT", "D2는 D1과 입력이 겹치지 않고, 쓸 수 없는 UTXO를 고른 초안 요청은 400", atDraft03})
	register(Test{"AT-DRAFT-04", "DRAFT", "잘못된 입력 다섯은 400이고 UTXO 잠금이 그대로다", atDraft04})
	register(Test{"AT-DRAFT-05", "DRAFT", "초안 둘의 잔돈 주소가 서로 다르고 첫 초안은 가장 작은 쓰지 않은 잔돈 주소다", atDraft05})
}

// atDraftD1은 AT-DRAFT-02가 만든 초안 D1의 ID다. 0이면 아직 없다. AT-DRAFT-03이 쓴다.
var atDraftD1 int64

const (
	atDraftAmount   = 30000000 // AT-DRAFT-02, AT-DRAFT-03의 금액
	atDraftDust     = 546
	atDraftRate25   = 25 // 수수료율 2.5의 10배 정수
	atDraftSmall    = 10000
	atDraftMinSmall = 10899 // 10000 + ceil((11+68+31+31)*2.5) + 546
)

var atDraftLocRe = regexp.MustCompile(`^/send/drafts/([1-9][0-9]*)$`)

// ---- 순수 계산 ----

// atDraftParseRate10은 «정수부.소수 한 자리 이하» 십진 글자를 10배 정수로 바꾼다.
// 소수 둘째 자리 이하가 0이 아니거나 꼴이 다르면 오류다.
func atDraftParseRate10(s string) (int64, error) {
	if s == "" {
		return 0, fmt.Errorf("수수료율 값이 비었다")
	}
	ip, fp, hasDot := strings.Cut(s, ".")
	if ip == "" || !allDigits(ip) || len(ip) > 12 {
		return 0, fmt.Errorf("수수료율 꼴이 아니다")
	}
	whole, err := strconv.ParseInt(ip, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("수수료율 꼴이 아니다")
	}
	var tenth int64
	if hasDot {
		if fp == "" || !allDigits(fp) {
			return 0, fmt.Errorf("수수료율 꼴이 아니다")
		}
		tenth = int64(fp[0] - '0')
		if strings.Trim(fp[1:], "0") != "" {
			return 0, fmt.Errorf("수수료율이 소수 첫째 자리를 넘는다")
		}
	}
	return whole*10 + tenth, nil
}

// atDraftJSONRate는 JSON 숫자로 온 수수료율을 10배 정수로 바꾼다(5.5절).
// 없음, null, 문자열("2.5")이면 오류다.
func atDraftJSONRate(raw json.RawMessage) (int64, error) {
	t := strings.TrimSpace(string(raw))
	if t == "" || t == "null" {
		return 0, fmt.Errorf("값이 없거나 null이다(JSON 숫자여야 함)")
	}
	if t[0] == '"' {
		return 0, fmt.Errorf("JSON 문자열이다(JSON 숫자여야 함)")
	}
	return atDraftParseRate10(t)
}

// atDraftKvbToX10은 코어의 BTC/kvB 글자를 sat/vB의 10배 정수로 바꾼다(6.1.1절).
// sats/kvB × 100000 / 100000000 = sats/kvB / 1000이고, 10배 값은 sats/kvB / 100(내림)이다.
func atDraftKvbToX10(btc string) (int64, error) {
	sats, err := parseBTC(btc)
	if err != nil {
		return 0, err
	}
	if sats < 0 {
		return 0, fmt.Errorf("수수료율이 음수다")
	}
	return sats / 100, nil
}

// atDraftCeilFee는 ceil(vsize × rate)를 정수로 센다. rateX10은 수수료율의 10배 정수다.
func atDraftCeilFee(vsize, rateX10 int64) int64 { return (vsize*rateX10 + 9) / 10 }

// atDraftVsize는 6.7.3절 공식이다(네이티브 세그윗 입력 68바이트, 잔돈은 P2WPKH 22바이트 scriptPubKey).
func atDraftVsize(nIn int, recipientSpk int, hasChange bool) int64 {
	v := int64(11 + nIn*68 + 9 + recipientSpk)
	if hasChange {
		v += 9 + 22
	}
	return v
}

// atDraftJudgeAmounts는 AT-DRAFT-02의 금액 판정이다.
func atDraftJudgeAmounts(vsize, fee, inSum, amount int64, hasChange bool, change int64) error {
	need := atDraftCeilFee(vsize, atDraftRate25)
	if hasChange {
		if fee != need {
			return fmt.Errorf("fee_sats %d, ceil(vsize × 2.5) = %d를 기대함", fee, need)
		}
		if inSum != amount+fee+change {
			return fmt.Errorf("입력 합계 %d, 금액 + 수수료 + 잔돈 = %d를 기대함", inSum, amount+fee+change)
		}
		if change < atDraftDust {
			return fmt.Errorf("잔돈 %d가 546보다 작다", change)
		}
		return nil
	}
	if inSum != amount+fee {
		return fmt.Errorf("입력 합계 %d, 금액 + 수수료 = %d를 기대함", inSum, amount+fee)
	}
	if fee < need {
		return fmt.Errorf("fee_sats %d가 ceil(vsize × 2.5) = %d보다 작다", fee, need)
	}
	if rest := inSum - amount - atDraftCeilFee(vsize+31, atDraftRate25); rest >= atDraftDust {
		return fmt.Errorf("잔돈 출력이 없는데 잔돈 출력을 더하면 잔돈이 %d로 546 이상이다", rest)
	}
	return nil
}

// ---- 앱 응답 읽기 ----

type atDraftUtxo struct {
	Txid        string          `json:"txid"`
	Vout        int64           `json:"vout"`
	Value       int64           `json:"value_sats"`
	Branch      *int64          `json:"branch"`
	Index       *int64          `json:"index"`
	BlockHeight json.RawMessage `json:"block_height"`
	Locked      json.RawMessage `json:"locked_by_draft_id"`
}

func (u atDraftUtxo) confirmed() bool  { return !atDraftIsNull(u.BlockHeight) }
func (u atDraftUtxo) unlocked() bool   { return atDraftIsNull(u.Locked) }
func (u atDraftUtxo) outpoint() string { return u.Txid + ":" + strconv.FormatInt(u.Vout, 10) }

func atDraftIsNull(r json.RawMessage) bool { return strings.TrimSpace(string(r)) == "null" }

func atDraftUtxos(e *Env, id int64) ([]atDraftUtxo, error) {
	var res struct {
		Utxos []atDraftUtxo `json:"utxos"`
	}
	path := fmt.Sprintf("/api/accounts/%d/utxos", id)
	if err := e.HTTP.GetJSON(path, &res); err != nil {
		return nil, err
	}
	for _, u := range res.Utxos {
		if len(u.BlockHeight) == 0 || len(u.Locked) == 0 {
			return nil, fmt.Errorf("GET %s: UTXO 객체에 block_height나 locked_by_draft_id가 없다", path)
		}
	}
	return res.Utxos, nil
}

type atDraftDraftIn struct {
	Txid  string `json:"txid"`
	Vout  int64  `json:"vout"`
	Value int64  `json:"value_sats"`
}

type atDraftDraftOut struct {
	Address string `json:"address"`
	Value   int64  `json:"value_sats"`
	Role    string `json:"role"`
}

type atDraftDraft struct {
	FeeRate json.RawMessage   `json:"fee_rate_sat_vb"`
	Vsize   *int64            `json:"vsize_estimate"`
	Fee     *int64            `json:"fee_sats"`
	Inputs  []atDraftDraftIn  `json:"inputs"`
	Outputs []atDraftDraftOut `json:"outputs"`
}

func atDraftGetDraft(e *Env, id int64) (*atDraftDraft, error) {
	var d atDraftDraft
	if err := e.HTTP.GetJSON(fmt.Sprintf("/api/drafts/%d", id), &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// atDraftAccounts는 A1, A2, A3의 ID를 앞 영역 테스트가 남긴 상태에서 읽는다.
func atDraftAccounts(e *Env) ([3]int64, []int, error) {
	_, ids, err := accountIDList(e)
	if err != nil {
		return [3]int64{}, nil, err
	}
	if e.HTTP.Cookie() == "" {
		return [3]int64{}, nil, fmt.Errorf("앞 영역 테스트가 남긴 세션이 없다")
	}
	return e.AccountIDs, ids, nil
}

func atDraftPost(e *Env, path string, form url.Values) (*Response, error) {
	origin, err := originOf(e.Cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("-url에서 출처를 계산하지 못했다")
	}
	return e.HTTP.PostFormWith(path, form, map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"})
}

// atDraftCreate는 POST /send/drafts를 보낸다. 상태와, 303이면 Location에서 읽은 초안 ID를 돌려준다.
func atDraftCreate(e *Env, form url.Values) (int, int64, error) {
	r, err := atDraftPost(e, "/send/drafts", form)
	if err != nil {
		return 0, 0, fmt.Errorf("POST /send/drafts: %v", err)
	}
	if r.Status != 303 {
		return r.Status, 0, nil
	}
	m := atDraftLocRe.FindStringSubmatch(r.Location())
	if m == nil {
		return r.Status, 0, fmt.Errorf("POST /send/drafts: Location %q가 /send/drafts/{id} 꼴이 아니다", r.Location())
	}
	id, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return r.Status, 0, fmt.Errorf("POST /send/drafts: Location의 ID를 읽지 못했다")
	}
	return r.Status, id, nil
}

// atDraftCreate303은 303으로 만들어져야 하는 초안을 만든다.
func atDraftCreate303(e *Env, what string, form url.Values) (int64, error) {
	st, id, err := atDraftCreate(e, form)
	if err != nil {
		return 0, fmt.Errorf("%s: %v", what, err)
	}
	if st != 303 {
		return 0, fmt.Errorf("%s: POST /send/drafts 응답 상태 %d, 303을 기대함", what, st)
	}
	return id, nil
}

func atDraftExpect400(e *Env, what string, form url.Values) error {
	st, _, err := atDraftCreate(e, form)
	if err != nil {
		return fmt.Errorf("%s: %v", what, err)
	}
	if st != 400 {
		return fmt.Errorf("%s: POST /send/drafts 응답 상태 %d, 400을 기대함", what, st)
	}
	return nil
}

func atDraftDelete(e *Env, what string, id int64) error {
	r, err := atDraftPost(e, fmt.Sprintf("/send/drafts/%d/delete", id), url.Values{})
	if err != nil {
		return fmt.Errorf("%s 지우기: %v", what, err)
	}
	if r.Status != 303 {
		return fmt.Errorf("%s 지우기: 응답 상태 %d, 303을 기대함", what, r.Status)
	}
	return nil
}

func atDraftMinerAddr(e *Env) (string, error) {
	a, err := e.CLI.WalletCall(WalletMiner, "getnewaddress")
	if err != nil {
		return "", err
	}
	if a == "" {
		return "", fmt.Errorf("getnewaddress가 빈 값을 돌려줬다")
	}
	return a, nil
}

func atDraftForm(acct int64, to string, amount int64, rate string) url.Values {
	return url.Values{
		"account_id":      {strconv.FormatInt(acct, 10)},
		"to_address":      {to},
		"amount_sats":     {strconv.FormatInt(amount, 10)},
		"fee_rate_sat_vb": {rate},
	}
}

// ---- AT-DRAFT-01 ----

func atDraft01(e *Env) Result {
	ids, _, err := atDraftAccounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	a1 := ids[0]

	var sm struct {
		Feerate *json.Number `json:"feerate"`
	}
	if err := e.CLI.JSON(CallOpts{}, &sm, "estimatesmartfee", "3"); err != nil {
		return Fail("%v", err)
	}
	var mi struct {
		Minfee json.Number `json:"mempoolminfee"`
	}
	if err := e.CLI.JSON(CallOpts{}, &mi, "getmempoolinfo"); err != nil {
		return Fail("%v", err)
	}
	mmf, err := atDraftKvbToX10(mi.Minfee.String())
	if err != nil {
		return Fail("mempoolminfee: %v", err)
	}
	wantSrc, want, how := "mempoolminfee", mmf, "추정값 없음"
	if sm.Feerate != nil {
		fr, err := atDraftKvbToX10(sm.Feerate.String())
		if err != nil {
			return Fail("estimatesmartfee feerate: %v", err)
		}
		wantSrc, want, how = "estimatesmartfee", fr, "추정값 있음"
		if mmf > fr {
			want = mmf
		}
	}

	var fee struct {
		Rate   json.RawMessage `json:"fee_rate_sat_vb"`
		Source string          `json:"source"`
	}
	if err := e.HTTP.GetJSON(fmt.Sprintf("/api/fee-rate?account=%d", a1), &fee); err != nil {
		return Fail("%v", err)
	}
	got, err := atDraftJSONRate(fee.Rate)
	if err != nil {
		return Fail("/api/fee-rate의 fee_rate_sat_vb %q: %v", string(fee.Rate), err)
	}
	if fee.Source != wantSrc || got != want {
		return Fail("/api/fee-rate: source %q 값(10배) %d, source %q 값(10배) %d를 기대함(%s)", fee.Source, got, wantSrc, want, how)
	}

	r, err := e.HTTP.Get(fmt.Sprintf("/send?account=%d", a1))
	if err != nil {
		return Fail("GET /send: %v", err)
	}
	if r.Status != 200 {
		return Fail("GET /send?account=%d: 응답 상태 %d, 200을 기대함", a1, r.Status)
	}
	n := 0
	for _, t := range startTagsWithAttr(r.Text(), "name") {
		if !strings.EqualFold(t["name"], "fee_rate_sat_vb") {
			continue
		}
		v, ok := t["value"]
		if !ok {
			return Fail("name=\"fee_rate_sat_vb\" 요소에 value가 없다")
		}
		x, err := atDraftParseRate10(v)
		if err != nil {
			return Fail("화면의 fee_rate_sat_vb value %q: %v", v, err)
		}
		if x != want {
			return Fail("화면의 fee_rate_sat_vb 값(10배) %d, %d를 기대함(%s)", x, want, how)
		}
		n++
	}
	if n == 0 {
		return Fail("name=\"fee_rate_sat_vb\"인 요소가 없다")
	}
	return Pass()
}

// ---- AT-DRAFT-02 ----

func atDraft02(e *Env) Result {
	atDraftD1 = 0
	ids, _, err := atDraftAccounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	a1 := ids[0]
	to, err := atDraftMinerAddr(e)
	if err != nil {
		return Fail("%v", err)
	}
	var va struct {
		SPK string `json:"scriptPubKey"`
	}
	if err := e.CLI.JSON(CallOpts{}, &va, "validateaddress", to); err != nil {
		return Fail("%v", err)
	}
	if va.SPK == "" || len(va.SPK)%2 != 0 {
		return Fail("validateaddress의 scriptPubKey를 읽지 못했다")
	}
	spk := len(va.SPK) / 2

	id, err := atDraftCreate303(e, "D1", atDraftForm(a1, to, atDraftAmount, "2.5"))
	if err != nil {
		return Fail("%v", err)
	}
	atDraftD1 = id
	d, err := atDraftGetDraft(e, id)
	if err != nil {
		return Fail("%v", err)
	}
	rate, err := atDraftJSONRate(d.FeeRate)
	if err != nil {
		return Fail("초안의 fee_rate_sat_vb %q: %v", string(d.FeeRate), err)
	}
	if rate != atDraftRate25 {
		return Fail("초안의 fee_rate_sat_vb(10배) %d, 25를 기대함", rate)
	}
	if d.Vsize == nil || d.Fee == nil {
		return Fail("초안에 vsize_estimate나 fee_sats가 없다")
	}
	var recips, changes int
	var change int64
	for _, o := range d.Outputs {
		switch o.Role {
		case "recipient":
			recips++
			if o.Address != to || o.Value != atDraftAmount {
				return Fail("받는 출력이 기대와 다르다(주소 일치 %v, 금액 %d)", o.Address == to, o.Value)
			}
		case "change":
			changes++
			change = o.Value
		default:
			return Fail("role %q 출력이 있다", o.Role)
		}
	}
	if recips != 1 {
		return Fail("role recipient 출력이 %d개다, 1개를 기대함", recips)
	}
	if changes > 1 {
		return Fail("role change 출력이 %d개다, 0개나 1개를 기대함", changes)
	}
	if len(d.Inputs) == 0 {
		return Fail("초안에 입력이 없다")
	}
	if want := atDraftVsize(len(d.Inputs), spk, changes == 1); *d.Vsize != want {
		return Fail("vsize_estimate %d, %d를 기대함(입력 %d, 잔돈 출력 %d)", *d.Vsize, want, len(d.Inputs), changes)
	}
	us, err := atDraftUtxos(e, a1)
	if err != nil {
		return Fail("%v", err)
	}
	byOp := map[string]atDraftUtxo{}
	for _, u := range us {
		byOp[u.outpoint()] = u
	}
	seen := map[string]bool{}
	var sum int64
	for _, in := range d.Inputs {
		op := in.Txid + ":" + strconv.FormatInt(in.Vout, 10)
		if seen[op] {
			return Fail("초안에 같은 입력 %s이 두 번 있다", op)
		}
		seen[op] = true
		u, ok := byOp[op]
		if !ok {
			return Fail("입력 %s이 A1 UTXO 목록에 없다", op)
		}
		if !u.confirmed() {
			return Fail("입력 %s이 미확인이다", op)
		}
		if in.Value != u.Value {
			return Fail("입력 %s의 초안 value_sats %d가 UTXO 목록의 value_sats %d와 다르다", op, in.Value, u.Value)
		}
		sum += u.Value
	}
	if err := atDraftJudgeAmounts(*d.Vsize, *d.Fee, sum, atDraftAmount, changes == 1, change); err != nil {
		return Fail("%v", err)
	}
	return Pass()
}

// ---- AT-DRAFT-03 ----

// atDraftPickU는 AT-DRAFT-03의 U를 고른다: 입금 0, 1번이나 잔돈 주소의 확정, 잠기지 않은 UTXO 가운데 금액이 가장 큰 것.
func atDraftPickU(us []atDraftUtxo) (atDraftUtxo, bool) {
	var c []atDraftUtxo
	for _, u := range us {
		if u.Branch == nil || u.Index == nil || !u.confirmed() || !u.unlocked() {
			continue
		}
		if (*u.Branch == 0 && (*u.Index == 0 || *u.Index == 1)) || *u.Branch == 1 {
			c = append(c, u)
		}
	}
	if len(c) == 0 {
		return atDraftUtxo{}, false
	}
	sort.Slice(c, func(i, j int) bool {
		a, b := c[i], c[j]
		if a.Value != b.Value {
			return a.Value > b.Value
		}
		if a.Txid != b.Txid {
			return a.Txid < b.Txid
		}
		return a.Vout < b.Vout
	})
	return c[0], true
}

// atDraftSignerSpend는 시험용 서명 지갑이 U 하나만 입력으로 addr에 U 금액의 절반을 보낸다.
func atDraftSignerSpend(e *Env, u atDraftUtxo, addr string) error {
	c := e.CLI
	qa, _ := json.Marshal(addr)
	inputs := fmt.Sprintf(`inputs=[{"txid":%q,"vout":%d}]`, u.Txid, u.Vout)
	outputs := fmt.Sprintf(`outputs={%s:%s}`, qa, formatBTC(u.Value/2))
	options := `options={"add_inputs":false,"change_type":"bech32","fee_rate":2}`
	var cf struct {
		Psbt string `json:"psbt"`
	}
	if err := c.JSON(CallOpts{Wallet: WalletSigner, Named: true}, &cf, "walletcreatefundedpsbt", inputs, outputs, options); err != nil {
		return err
	}
	if cf.Psbt == "" {
		return fmt.Errorf("walletcreatefundedpsbt가 psbt를 돌려주지 않았다")
	}
	var pp struct {
		Psbt     string `json:"psbt"`
		Complete bool   `json:"complete"`
	}
	if err := c.JSON(CallOpts{Wallet: WalletSigner, Named: true}, &pp, "walletprocesspsbt", "psbt="+cf.Psbt); err != nil {
		return err
	}
	if pp.Psbt == "" {
		return fmt.Errorf("walletprocesspsbt가 psbt를 돌려주지 않았다")
	}
	var fin struct {
		Hex      string `json:"hex"`
		Complete bool   `json:"complete"`
	}
	if err := c.JSON(CallOpts{Named: true}, &fin, "finalizepsbt", "psbt="+pp.Psbt); err != nil {
		return err
	}
	if !fin.Complete || fin.Hex == "" {
		return fmt.Errorf("finalizepsbt가 끝나지 않았다(complete=%v)", fin.Complete)
	}
	if _, err := c.Call("sendrawtransaction", fin.Hex); err != nil {
		return err
	}
	return nil
}

func atDraft03(e *Env) Result {
	ids, wids, err := atDraftAccounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	a1 := ids[0]
	if atDraftD1 == 0 {
		return Fail("D1이 없다(AT-DRAFT-02가 먼저 통과해야 한다)")
	}
	to, err := atDraftMinerAddr(e)
	if err != nil {
		return Fail("%v", err)
	}
	d2, err := atDraftCreate303(e, "D2", atDraftForm(a1, to, atDraftAmount, "2.5"))
	if err != nil {
		return Fail("%v", err)
	}
	dr1, err := atDraftGetDraft(e, atDraftD1)
	if err != nil {
		return Fail("D1: %v", err)
	}
	dr2, err := atDraftGetDraft(e, d2)
	if err != nil {
		return Fail("D2: %v", err)
	}
	if len(dr1.Inputs) == 0 {
		return Fail("D1에 입력이 없다")
	}
	if len(dr2.Inputs) == 0 {
		return Fail("D2에 입력이 없다")
	}
	d1set := map[string]bool{}
	for _, in := range dr1.Inputs {
		d1set[in.Txid+":"+strconv.FormatInt(in.Vout, 10)] = true
	}
	for _, in := range dr2.Inputs {
		if op := in.Txid + ":" + strconv.FormatInt(in.Vout, 10); d1set[op] {
			return Fail("D2의 입력 %s이 D1의 입력과 겹친다", op)
		}
	}

	us, err := atDraftUtxos(e, a1)
	if err != nil {
		return Fail("%v", err)
	}
	u, ok := atDraftPickU(us)
	if !ok {
		return Fail("쓸 UTXO 후보 가운데 확정이고 locked_by_draft_id가 null인 것이 없다")
	}
	if u.Value < atDraftMinSmall {
		return Fail("U 금액 %d가 %d보다 작아 시험 조건이 맞지 않는다", u.Value, atDraftMinSmall)
	}
	spendTo, err := atDraftMinerAddr(e)
	if err != nil {
		return Fail("%v", err)
	}
	if err := atDraftSignerSpend(e, u, spendTo); err != nil {
		return Fail("시험용 서명 지갑이 U를 쓰는 거래: %v", err)
	}
	if err := e.WaitSync(wids); err != nil {
		return Fail("W: %v", err)
	}

	small := func(utxo string) url.Values {
		f := atDraftForm(a1, to, atDraftSmall, "2.5")
		f.Add("utxo", utxo)
		return f
	}
	if err := atDraftExpect400(e, "utxo=U", small(u.outpoint())); err != nil {
		return Fail("%v", err)
	}
	first := dr1.Inputs[0]
	if first.Value < atDraftMinSmall {
		return Fail("D1의 첫 입력 금액 %d가 %d보다 작아 시험 조건이 맞지 않는다", first.Value, atDraftMinSmall)
	}
	if err := atDraftExpect400(e, "utxo=D1의 입력", small(first.Txid+":"+strconv.FormatInt(first.Vout, 10))); err != nil {
		return Fail("%v", err)
	}
	us, err = atDraftUtxos(e, a1)
	if err != nil {
		return Fail("%v", err)
	}
	var unconf []atDraftUtxo
	for _, x := range us {
		if !x.confirmed() {
			unconf = append(unconf, x)
		}
	}
	sort.Slice(unconf, func(i, j int) bool {
		if unconf[i].Txid != unconf[j].Txid {
			return unconf[i].Txid < unconf[j].Txid
		}
		return unconf[i].Vout < unconf[j].Vout
	})
	if len(unconf) > 0 {
		x := unconf[0]
		if x.Value < atDraftMinSmall {
			return Fail("미확인 UTXO 금액 %d가 %d보다 작아 시험 조건이 맞지 않는다", x.Value, atDraftMinSmall)
		}
		if err := atDraftExpect400(e, "utxo=미확인 UTXO", small(x.outpoint())); err != nil {
			return Fail("%v", err)
		}
	}
	if err := atDraftDelete(e, "D1", atDraftD1); err != nil {
		return Fail("%v", err)
	}
	if err := atDraftDelete(e, "D2", d2); err != nil {
		return Fail("%v", err)
	}
	atDraftD1 = 0
	if err := GenerateBlocks(e.CLI, 1); err != nil {
		return Fail("블록 만들기: %v", err)
	}
	if err := e.WaitSync(wids); err != nil {
		return Fail("W: %v", err)
	}
	return Pass()
}

// ---- AT-DRAFT-04 ----

// atDraftLockMap은 UTXO 목록을 outpoint -> locked_by_draft_id 글자로 바꾼다.
func atDraftLockMap(us []atDraftUtxo) map[string]string {
	m := map[string]string{}
	for _, u := range us {
		m[u.outpoint()] = strings.TrimSpace(string(u.Locked))
	}
	return m
}

// atDraftDiffLocks는 두 목록의 outpoint 집합과 잠금 값이 같은지 본다. 다르면 설명을 돌려준다.
func atDraftDiffLocks(before, after map[string]string) string {
	for op, b := range before {
		a, ok := after[op]
		if !ok {
			return "요청 뒤 목록에 " + op + "이 없다"
		}
		if a != b {
			return fmt.Sprintf("%s의 locked_by_draft_id가 %s에서 %s로 바뀌었다", op, b, a)
		}
	}
	for op := range after {
		if _, ok := before[op]; !ok {
			return "요청 뒤 목록에 새 " + op + "이 있다"
		}
	}
	return ""
}

func atDraft04(e *Env) Result {
	ids, _, err := atDraftAccounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	a1, a3 := ids[0], ids[2]
	to, err := atDraftMinerAddr(e)
	if err != nil {
		return Fail("%v", err)
	}
	steps := []struct {
		name string
		acct int64
		mod  func(url.Values) error
	}{
		{"받는 주소 notanaddress", a1, func(f url.Values) error { f.Set("to_address", "notanaddress"); return nil }},
		{"금액 545", a1, func(f url.Values) error { f.Set("amount_sats", "545"); return nil }},
		{"수수료율 0.05", a1, func(f url.Values) error { f.Set("fee_rate_sat_vb", "0.05"); return nil }},
		{"잔액보다 1 큰 금액", a1, func(f url.Values) error {
			var acct struct {
				Balance struct {
					Total *int64 `json:"total_sats"`
				} `json:"balance"`
			}
			if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d", a1), &acct); err != nil {
				return err
			}
			if acct.Balance.Total == nil {
				return fmt.Errorf("balance.total_sats가 없다")
			}
			f.Set("amount_sats", strconv.FormatInt(*acct.Balance.Total+1, 10))
			return nil
		}},
		{"A3(레거시) 전송", a3, func(f url.Values) error { f.Set("account_id", strconv.FormatInt(a3, 10)); return nil }},
	}
	for _, s := range steps {
		before, err := atDraftUtxos(e, s.acct)
		if err != nil {
			return Fail("%s: 요청 전: %v", s.name, err)
		}
		f := atDraftForm(a1, to, 1000000, "2.5")
		if err := s.mod(f); err != nil {
			return Fail("%s: %v", s.name, err)
		}
		if err := atDraftExpect400(e, s.name, f); err != nil {
			return Fail("%v", err)
		}
		after, err := atDraftUtxos(e, s.acct)
		if err != nil {
			return Fail("%s: 요청 뒤: %v", s.name, err)
		}
		if d := atDraftDiffLocks(atDraftLockMap(before), atDraftLockMap(after)); d != "" {
			return Fail("%s: %s", s.name, d)
		}
	}
	return Pass()
}

// ---- AT-DRAFT-05 ----

func atDraft05(e *Env) Result {
	ids, _, err := atDraftAccounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	a1 := ids[0]
	var dl struct {
		Drafts []json.RawMessage `json:"drafts"`
	}
	if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d/drafts", a1), &dl); err != nil {
		return Fail("%v", err)
	}
	if dl.Drafts == nil {
		return Fail("drafts가 빈 배열이 아니다(null이거나 없음)")
	}
	if len(dl.Drafts) != 0 {
		return Fail("첫 초안 전에 A1 초안이 %d개 있다(지우지 않은 초안이 남음)", len(dl.Drafts))
	}
	var al struct {
		Addresses []struct {
			Index   int64  `json:"index"`
			Address string `json:"address"`
			Used    bool   `json:"used"`
		} `json:"addresses"`
	}
	if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d/addresses?branch=1", a1), &al); err != nil {
		return Fail("%v", err)
	}
	want, found, best := "", false, int64(0)
	for _, a := range al.Addresses {
		if !a.Used && (!found || a.Index < best) {
			want, found, best = a.Address, true, a.Index
		}
	}
	if !found || want == "" {
		return Fail("잔돈 주소 목록에 쓰지 않은 주소가 없다")
	}
	to, err := atDraftMinerAddr(e)
	if err != nil {
		return Fail("%v", err)
	}
	var made []int64
	var changeAddr []string
	for i := 1; i <= 2; i++ {
		what := fmt.Sprintf("초안 %d", i)
		id, err := atDraftCreate303(e, what, atDraftForm(a1, to, 1000000, "2.5"))
		if err != nil {
			return Fail("%v", err)
		}
		made = append(made, id)
		d, err := atDraftGetDraft(e, id)
		if err != nil {
			return Fail("%s: %v", what, err)
		}
		n := 0
		for _, o := range d.Outputs {
			if o.Role == "change" {
				n++
				changeAddr = append(changeAddr, o.Address)
			}
		}
		if n != 1 {
			return Fail("%s: role change 출력이 %d개다, 1개를 기대함", what, n)
		}
	}
	if changeAddr[0] == changeAddr[1] {
		return Fail("두 초안의 잔돈 주소가 같다")
	}
	if changeAddr[0] != want {
		return Fail("첫 초안의 잔돈 주소가 쓰지 않은 가장 작은 번호(%d번)의 잔돈 주소가 아니다", best)
	}
	for i, id := range made {
		if err := atDraftDelete(e, fmt.Sprintf("초안 %d", i+1), id); err != nil {
			return Fail("%v", err)
		}
	}
	return Pass()
}
