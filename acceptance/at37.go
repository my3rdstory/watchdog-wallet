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

// 7.5절 37장 표: AT-37-01~04. UTXO 나누기와 합치기.
//
// 서명, 들여오기, 전파는 36장 테스트와 같은 방법(at36SignImport, at36Broadcast)이다.
// BTC 금액은 json.Number 글자에서 정수 연산(at34Sats)으로 sats로 바꾼다. 부동소수점 비교를 쓰지 않는다.
// 앞 단계의 응답이 기대와 다르면 그 자리에서 FAIL로 돌아가고 뒤 단계(서명, 전파, 블록 만들기)는 하지 않는다.
// 실패 문구에는 RPC 비밀번호, PSBT와 서명본 전체를 넣지 않는다(at34Scrub).
// 개인 키가 나오는 호출은 쓰지 않는다.

func init() {
	register(Test{"AT-37-01", 37, "A2의 확정 UTXO 하나를 20조각으로 나누는 초안: 출력마다 키 경로 정보, 주소는 모두 다르고 미사용", at3701})
	register(Test{"AT-37-02", 37, "나누기 초안을 서명, 들여오기, 전파, 블록 하나, W, C1~C3, internal_move", at3702})
	register(Test{"AT-37-03", 37, "A1의 확정 UTXO 셋을 합치는 초안, 서명, 전파, 블록 하나, W, C1~C3, internal_move", at3703})
	register(Test{"AT-37-04", 37, "나누기에 UTXO 둘, 조각 합이 UTXO보다 큼, 합치기에 UTXO 하나, A3 나누기는 모두 400", at3704})
}

const (
	// 표가 정하지 않은 값: 수수료율은 7.2절의 수용 테스트 기본값 2(at35Rate)와 같다.
	at37Rate = "2"

	at37MinSplitValue = 30_000_000 // 표: 0.3 BTC 이상
	at37Unit          = 1_000_000
	at37Count         = 20
	at37MinUnit       = 10_000 // 6.8.2절 unit_sats 하한
	at37Dust          = 546

	// 6.7.3절 공식: 11 + 입력 수 × 68 + (9 + 22). AT-37-03의 출력 하나짜리 수수료 계산에 쓴다.
	at37NativeIn  = 68
	at37P2WPKHOut = 22
)

// 앞 테스트가 뒤 테스트에게 넘기는 상태. 0이면 초안이 없다.
var at37 struct {
	Split int64 // AT-37-01이 만든 나누기 초안 ID
}

// ---- 순수 함수 ----

// at37Utxo는 UTXO 객체에서 37장이 보는 필드다.
type at37Utxo struct {
	Txid        string          `json:"txid"`
	Vout        int64           `json:"vout"`
	Value       int64           `json:"value_sats"`
	Branch      *int64          `json:"branch"`
	Index       *int64          `json:"index"`
	BlockHeight json.RawMessage `json:"block_height"`
	Locked      json.RawMessage `json:"locked_by_draft_id"`
	SpentMem    json.RawMessage `json:"spent_by_mempool_txid"`
}

func (u at37Utxo) outpoint() string { return at34Op(u.Txid, u.Vout) }

// free는 확정이고, 잠기지 않고, 멤풀 지출이 없는 UTXO인지 본다.
func (u at37Utxo) free() bool {
	return !at33IsNull(u.BlockHeight) && at33IsNull(u.Locked) && at33IsNull(u.SpentMem)
}

// at37Less는 금액 오름차순, 같으면 txid:vout 사전순이다.
func at37Less(a, b at37Utxo) bool {
	if a.Value != b.Value {
		return a.Value < b.Value
	}
	return a.outpoint() < b.outpoint()
}

// at37SortAsc, at37SortDesc는 UTXO를 금액 순으로 늘어놓는다. 같으면 txid:vout 사전순(둘 다 오름차순)이다.
func at37SortAsc(us []at37Utxo) []at37Utxo {
	c := append([]at37Utxo(nil), us...)
	sort.Slice(c, func(i, j int) bool { return at37Less(c[i], c[j]) })
	return c
}

func at37SortDesc(us []at37Utxo) []at37Utxo {
	c := append([]at37Utxo(nil), us...)
	sort.Slice(c, func(i, j int) bool {
		a, b := c[i], c[j]
		if a.Value != b.Value {
			return a.Value > b.Value
		}
		return a.outpoint() < b.outpoint()
	})
	return c
}

// at37PickSplit은 AT-37-01의 UTXO를 고른다: free이고 금액이 min 이상인 것 가운데 금액이 가장 작은 것.
func at37PickSplit(us []at37Utxo, min int64) (at37Utxo, bool) {
	var c []at37Utxo
	for _, u := range us {
		if u.free() && u.Value >= min {
			c = append(c, u)
		}
	}
	if len(c) == 0 {
		return at37Utxo{}, false
	}
	return at37SortAsc(c)[0], true
}

// at37IsA1Default는 7.2절의 A1 기본 UTXO 후보인지 본다: 입금 갈래 0번, 1번과 잔돈 갈래(1)의 UTXO.
func at37IsA1Default(u at37Utxo) bool {
	if u.Branch == nil || u.Index == nil {
		return false
	}
	return (*u.Branch == 0 && (*u.Index == 0 || *u.Index == 1)) || *u.Branch == 1
}

// at37PickMerge는 AT-37-03의 UTXO 셋을 고른다: free이고 7.2절 기본 후보가 아닌 것 가운데 금액이 가장 작은 것부터 n개.
func at37PickMerge(us []at37Utxo, n int) ([]at37Utxo, bool) {
	var c []at37Utxo
	for _, u := range us {
		if u.free() && !at37IsA1Default(u) {
			c = append(c, u)
		}
	}
	if len(c) < n {
		return nil, false
	}
	return at37SortAsc(c)[:n], true
}

// at37MergeOutput은 출력 하나짜리 합치기의 수수료와 출력 금액(합계 - 수수료)이다. 수수료율은 정수 sats/vB다.
func at37MergeOutput(sum int64, nIn int, rate int64) (fee, out int64) {
	vsize := int64(11 + nIn*at37NativeIn + 9 + at37P2WPKHOut)
	fee = vsize * rate
	return fee, sum - fee
}

var at37PathRe = regexp.MustCompile(`^(.*/)([0-9]+)$`)

// at37DerivIndex는 출력의 bip32_derivs 값에서 번호를 읽는다. 항목이 하나 이상 있어야 하고,
// 모든 항목의 지문이 fp, 경로가 prefix(예: "m/49h/1h/0h/0/") 뒤에 번호 하나여야 하며 번호가 서로 같아야 한다.
// 경로의 '와 h는 같은 것으로 본다.
func at37DerivIndex(raw json.RawMessage, fp, prefix string) (int64, error) {
	t := strings.TrimSpace(string(raw))
	if t == "" || t == "null" {
		return 0, fmt.Errorf("bip32_derivs가 없다")
	}
	var ds []at34Deriv
	if err := json.Unmarshal(raw, &ds); err != nil {
		return 0, fmt.Errorf("bip32_derivs를 읽지 못했다")
	}
	if len(ds) == 0 {
		return 0, fmt.Errorf("bip32_derivs가 비어 있다")
	}
	idx := int64(-1)
	for _, d := range ds {
		if d.FP != fp {
			return 0, fmt.Errorf("master_fingerprint %q, %q를 기대함", d.FP, fp)
		}
		p := at34NormPath(d.Path)
		m := at37PathRe.FindStringSubmatch(p)
		if m == nil || m[1] != prefix {
			return 0, fmt.Errorf("path %q, %s<번호> 꼴을 기대함", d.Path, prefix)
		}
		n, err := strconv.ParseInt(m[2], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("path %q의 번호를 읽지 못했다", d.Path)
		}
		if idx >= 0 && n != idx {
			return 0, fmt.Errorf("한 출력의 bip32_derivs 항목들의 번호가 서로 다르다(%d, %d)", idx, n)
		}
		idx = n
	}
	return idx, nil
}

// at37Addr는 주소 목록의 한 줄이다. used는 없을 수 있어 포인터다.
type at37Addr struct {
	Address string
	Used    *bool
}

// at37OutputIndexes는 decodepsbt 결과의 출력마다 번호를 읽는다. 출력 수가 tx.vout 수와 같아야 한다.
func at37OutputIndexes(dec *at34Dec, fp, prefix string) ([]int64, error) {
	if len(dec.Outputs) != len(dec.Tx.Vout) {
		return nil, fmt.Errorf("decodepsbt의 outputs가 %d개, tx.vout이 %d개다", len(dec.Outputs), len(dec.Tx.Vout))
	}
	out := make([]int64, len(dec.Outputs))
	for i, o := range dec.Outputs {
		n, err := at37DerivIndex(o.Derivs, fp, prefix)
		if err != nil {
			return nil, fmt.Errorf("출력 %d: %v", i, err)
		}
		out[i] = n
	}
	return out, nil
}

// at37JudgeOutputs는 AT-37-01, AT-37-03이 같이 쓰는 출력 판정이다: 모든 출력의 키 경로 정보(지문, 경로), 주소가 모두 다름.
// 출력 번호들을 돌려준다.
func at37JudgeOutputs(dec *at34Dec, fp, prefix string) ([]int64, error) {
	idxs, err := at37OutputIndexes(dec, fp, prefix)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for i, v := range dec.Tx.Vout {
		a := v.SPK.Address
		if a == "" {
			return nil, fmt.Errorf("출력 %d에 주소가 없다", i)
		}
		if seen[a] {
			return nil, fmt.Errorf("출력 주소 %s가 둘 이상이다", a)
		}
		seen[a] = true
	}
	return idxs, nil
}

// at37JudgeUsed는 «만들 때 used = false였다»와 «보관 범위 밖 번호»를 판정한다.
// rows는 만들기 직전 입금 주소 목록(번호 -> 주소, used), keepEnd와 lastUsed는 그때의 sync.keep_end.external, sync.last_used.external이다.
// 목록에 있는 번호: used가 false이고 주소가 출력 주소와 같아야 한다.
// 목록에 없는 번호: keepEnd보다 커야 하고(아니면 목록이 0..keepEnd를 덮지 못한 것), lastUsed(null이 아니면)보다 커야 한다.
func at37JudgeUsed(dec *at34Dec, idxs []int64, rows map[int64]at37Addr, keepEnd int64, lastUsed *int64) error {
	for i, n := range idxs {
		addr := dec.Tx.Vout[i].SPK.Address
		row, ok := rows[n]
		if ok {
			if row.Used == nil {
				return fmt.Errorf("출력 %d(번호 %d): 주소 목록의 used가 없다", i, n)
			}
			if *row.Used {
				return fmt.Errorf("출력 %d(번호 %d): 만들기 직전 주소 목록의 used가 true였다", i, n)
			}
			if row.Address != addr {
				return fmt.Errorf("출력 %d(번호 %d): 출력 주소 %s가 주소 목록의 %s와 다르다", i, n, addr, row.Address)
			}
			continue
		}
		if n <= keepEnd {
			return fmt.Errorf("출력 %d(번호 %d): 주소 목록에 없는데 keep_end.external %d 이하다(목록이 0..keep_end를 덮지 못했다)", i, n, keepEnd)
		}
		if lastUsed != nil && n <= *lastUsed {
			return fmt.Errorf("출력 %d(번호 %d): 주소 목록에 없는데 last_used.external %d 이하다", i, n, *lastUsed)
		}
	}
	return nil
}

// at37JudgeSplit은 AT-37-01의 decodepsbt 판정이다(입력, 출력 수, 금액, 키 경로, 주소, 번호, used).
func at37JudgeSplit(dec *at34Dec, utxo at37Utxo, fp string, keepEnd int64, lastUsed *int64, rows map[int64]at37Addr) error {
	if len(dec.Tx.Vin) != 1 {
		return fmt.Errorf("입력이 %d개다, 1개를 기대함", len(dec.Tx.Vin))
	}
	if got := at34Op(dec.Tx.Vin[0].Txid, dec.Tx.Vin[0].Vout); got != utxo.outpoint() {
		return fmt.Errorf("입력 %s, 고른 UTXO %s를 기대함", got, utxo.outpoint())
	}
	n := len(dec.Tx.Vout)
	if n != at37Count && n != at37Count+1 {
		return fmt.Errorf("출력이 %d개다, %d개 또는 %d개를 기대함", n, at37Count, at37Count+1)
	}
	// 금액: 20개 출력은 정확히 unit_sats(6.8.2절 계획). 21개면 나머지 하나가 더 있다.
	units := 0
	for i, v := range dec.Tx.Vout {
		s, err := at34Sats(v.Value)
		if err != nil {
			return fmt.Errorf("출력 %d 금액: %v", i, err)
		}
		if s == at37Unit {
			units++
		} else if n == at37Count {
			return fmt.Errorf("출력 %d의 금액이 %d sats다, %d개 출력은 모두 %d sats를 기대함", i, s, at37Count, at37Unit)
		}
	}
	if units < at37Count {
		return fmt.Errorf("%d sats인 출력이 %d개다, %d개 이상을 기대함", at37Unit, units, at37Count)
	}
	idxs, err := at37JudgeOutputs(dec, fp, "m/49h/1h/0h/0/")
	if err != nil {
		return err
	}
	beyond := false
	for _, k := range idxs {
		if k > keepEnd {
			beyond = true
		}
	}
	if !beyond {
		return fmt.Errorf("적어 둔 keep_end.external %d보다 큰 번호의 출력이 없다(출력 번호 %v)", keepEnd, idxs)
	}
	return at37JudgeUsed(dec, idxs, rows, keepEnd, lastUsed)
}

// ---- 앱, 코어 호출 ----

func at37Utxos(e *Env, acct int64) ([]at37Utxo, error) {
	var res struct {
		Utxos []at37Utxo `json:"utxos"`
	}
	path := fmt.Sprintf("/api/accounts/%d/utxos", acct)
	if err := e.HTTP.GetJSON(path, &res); err != nil {
		return nil, err
	}
	for _, u := range res.Utxos {
		if len(u.BlockHeight) == 0 || len(u.Locked) == 0 || len(u.SpentMem) == 0 {
			return nil, fmt.Errorf("GET %s: UTXO 객체에 block_height, locked_by_draft_id, spent_by_mempool_txid가 없다", path)
		}
	}
	return res.Utxos, nil
}

// at37Addrs는 입금 주소 목록 전체를 번호 -> (주소, used)로 읽는다.
func at37Addrs(e *Env, acct int64) (map[int64]at37Addr, error) {
	var res struct {
		Branch    int `json:"branch"`
		Addresses []struct {
			Index   *int64 `json:"index"`
			Address string `json:"address"`
			Used    *bool  `json:"used"`
		} `json:"addresses"`
	}
	path := fmt.Sprintf("/api/accounts/%d/addresses?branch=0", acct)
	if err := e.HTTP.GetJSON(path, &res); err != nil {
		return nil, err
	}
	if res.Branch != 0 {
		return nil, fmt.Errorf("GET %s: 응답의 branch가 %d, 0을 기대함", path, res.Branch)
	}
	m := map[int64]at37Addr{}
	for _, a := range res.Addresses {
		if a.Index == nil {
			return nil, fmt.Errorf("GET %s: 주소 항목에 index가 없다", path)
		}
		m[*a.Index] = at37Addr{Address: a.Address, Used: a.Used}
	}
	return m, nil
}

// at37Post는 POST path를 보내 상태와, 303이면 Location에서 읽은 초안 ID를 돌려준다. 리디렉션은 따라가지 않는다.
func at37Post(e *Env, path string, form url.Values) (int, int64, error) {
	r, err := at33Post(e, path, form)
	if err != nil {
		return 0, 0, fmt.Errorf("POST %s: %v", path, err)
	}
	if r.Status != 303 {
		return r.Status, 0, nil
	}
	m := at33LocRe.FindStringSubmatch(r.Location())
	if m == nil {
		return r.Status, 0, fmt.Errorf("POST %s: Location %q가 /send/drafts/{id} 꼴이 아니다", path, r.Location())
	}
	id, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return r.Status, 0, fmt.Errorf("POST %s: Location의 ID를 읽지 못했다", path)
	}
	return r.Status, id, nil
}

func at37SplitForm(acct int64, utxos []string, unit, count int64) url.Values {
	f := url.Values{
		"account_id":      {strconv.FormatInt(acct, 10)},
		"unit_sats":       {strconv.FormatInt(unit, 10)},
		"count":           {strconv.FormatInt(count, 10)},
		"fee_rate_sat_vb": {at37Rate},
	}
	for _, u := range utxos {
		f.Add("utxo", u)
	}
	return f
}

func at37MergeForm(acct int64, utxos []string) url.Values {
	f := url.Values{
		"account_id":      {strconv.FormatInt(acct, 10)},
		"fee_rate_sat_vb": {at37Rate},
	}
	for _, u := range utxos {
		f.Add("utxo", u)
	}
	return f
}

// at37Create는 나누기나 합치기 POST가 303이어야 하는 초안을 만든다.
func at37Create(e *Env, what, path string, form url.Values) (int64, error) {
	st, id, err := at37Post(e, path, form)
	if err != nil {
		return 0, fmt.Errorf("%s: %v", what, err)
	}
	if st != 303 {
		return 0, fmt.Errorf("%s: POST %s 응답 상태 %d, 303을 기대함", what, path, st)
	}
	return id, nil
}

// at37Decoded는 초안 객체를 읽고 unsigned_psbt를 decodepsbt한다.
func at37Decoded(e *Env, what string, id int64) (*at34Dec, error) {
	d, err := at34GetDraft(e, id)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", what, err)
	}
	psbt, err := at34PSBTString(d.PSBT)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", what, err)
	}
	dec, err := at34Decode(e, psbt)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", what, err)
	}
	return dec, nil
}

// at37Finish는 서명 → 들여오기 → 전파 → 블록 하나 → W → C1~C3(장 37)이다. 거래 ID를 돌려준다.
func at37Finish(e *Env, what string, id int64, wids []int) (string, error) {
	txid, err := at36SignImport(e, what, id)
	if err != nil {
		return "", err
	}
	if err := at36Broadcast(e, what, id); err != nil {
		return "", err
	}
	if err := at35WantStatus(e, "전파 뒤 "+what, id, "broadcast"); err != nil {
		return "", err
	}
	got, err := at36DraftTxid(e, id)
	if err != nil {
		return "", fmt.Errorf("전파 뒤 %s: %v", what, err)
	}
	if got != txid {
		return "", fmt.Errorf("전파 뒤 %s의 txid %s, 서명본을 완결한 거래의 ID %s를 기대함", what, got, txid)
	}
	if err := GenerateBlocks(e.CLI, 1); err != nil {
		return "", fmt.Errorf("블록 만들기: %v", err)
	}
	if err := e.Reconcile(37, wids); err != nil {
		return "", fmt.Errorf("W, C1~C3: %v", err)
	}
	return txid, nil
}

// at37CheckInternal은 계정의 거래 목록에서 txid의 거래를 찾아 internal_move가 true인지 본다.
// wantNetFee가 참이면 fee_sats가 null이 아니고 net_sats = -fee_sats인지도 본다.
func at37CheckInternal(e *Env, acct int64, what, txid string, wantNetFee bool) error {
	var res struct {
		Transactions []struct {
			Txid         string `json:"txid"`
			InternalMove *bool  `json:"internal_move"`
			NetSats      optInt `json:"net_sats"`
			FeeSats      optInt `json:"fee_sats"`
		} `json:"transactions"`
	}
	path := fmt.Sprintf("/api/accounts/%d/transactions", acct)
	if err := e.HTTP.GetJSON(path, &res); err != nil {
		return err
	}
	for _, t := range res.Transactions {
		if t.Txid != txid {
			continue
		}
		if t.InternalMove == nil {
			return fmt.Errorf("%s의 거래 %s에 internal_move가 없다", what, txid)
		}
		if !*t.InternalMove {
			return fmt.Errorf("%s의 거래 %s의 internal_move가 false다, true를 기대함", what, txid)
		}
		if !wantNetFee {
			return nil
		}
		fee, err := t.FeeSats.nullable("fee_sats")
		if err != nil {
			return fmt.Errorf("%s의 거래 %s: %v", what, txid, err)
		}
		if fee == nil {
			return fmt.Errorf("%s의 거래 %s의 fee_sats가 null이다", what, txid)
		}
		net, err := t.NetSats.req("net_sats")
		if err != nil {
			return fmt.Errorf("%s의 거래 %s: %v", what, txid, err)
		}
		if net != -*fee {
			return fmt.Errorf("%s의 거래 %s의 net_sats %d, -fee_sats = %d를 기대함", what, txid, net, -*fee)
		}
		return nil
	}
	return fmt.Errorf("계정 거래 목록에 %s의 거래 %s가 없다", what, txid)
}

// ---- AT-37-01 ----

func at3701(e *Env) Result {
	at37.Split = 0
	ids, _, err := at33Accounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	a2 := ids[A2]
	us, err := at37Utxos(e, a2)
	if err != nil {
		return Fail("%v", err)
	}
	u, ok := at37PickSplit(us, at37MinSplitValue)
	if !ok {
		return Fail("A2에 확정, 잠기지 않음, 멤풀 지출 없음, value_sats %d 이상인 UTXO가 없다", at37MinSplitValue)
	}
	ao, err := getAccount(e, a2)
	if err != nil {
		return Fail("A2 계정 객체: %v", err)
	}
	if ao.MasterFingerprint == "" {
		return Fail("A2 계정 객체에 master_fingerprint가 없다")
	}
	if at34NormPath(ao.AccountPath) != "49h/1h/0h" {
		return Fail("A2 계정 객체의 account_path %q, 49h/1h/0h를 기대함", ao.AccountPath)
	}
	// 만들기 직전 상태를 적어 둔다.
	acctSync, err := getAccountSync(e, a2)
	if err != nil {
		return Fail("A2 계정 객체: %v", err)
	}
	keepEnd, lastUsed, err := branchNumbers(acctSync, 0)
	if err != nil {
		return Fail("A2: %v", err)
	}
	rows, err := at37Addrs(e, a2)
	if err != nil {
		return Fail("%v", err)
	}
	id, err := at37Create(e, "A2 나누기", "/send/split", at37SplitForm(a2, []string{u.outpoint()}, at37Unit, at37Count))
	if err != nil {
		return Fail("%v", err)
	}
	dec, err := at37Decoded(e, "A2 나누기 초안", id)
	if err != nil {
		return Fail("%v", err)
	}
	if err := at37JudgeSplit(dec, u, ao.MasterFingerprint, keepEnd, lastUsed, rows); err != nil {
		return Fail("A2 나누기 초안(UTXO %s, keep_end.external %d): %v", u.outpoint(), keepEnd, err)
	}
	at37.Split = id
	return Pass()
}

// ---- AT-37-02 ----

func at3702(e *Env) Result {
	if err := at35Need(at37.Split, "AT-37-01의 나누기 초안", "AT-37-01"); err != nil {
		return Fail("%v", err)
	}
	ids, wids, err := at33Accounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	txid, err := at37Finish(e, "나누기 초안", at37.Split, wids)
	if err != nil {
		return Fail("%v", err)
	}
	if err := at37CheckInternal(e, ids[A2], "A2", txid, true); err != nil {
		return Fail("%v", err)
	}
	return Pass()
}

// ---- AT-37-03 ----

func at3703(e *Env) Result {
	ids, wids, err := at33Accounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	a1 := ids[A1]
	us, err := at37Utxos(e, a1)
	if err != nil {
		return Fail("%v", err)
	}
	picked, ok := at37PickMerge(us, 3)
	if !ok {
		return Fail("A1에 확정, 잠기지 않음, 멤풀 지출 없음이고 7.2절 기본 UTXO 후보가 아닌 UTXO가 셋이 안 된다")
	}
	var sum int64
	var ops []string
	want := map[string]bool{}
	for _, u := range picked {
		sum += u.Value
		ops = append(ops, u.outpoint())
		want[u.outpoint()] = true
	}
	if _, out := at37MergeOutput(sum, len(picked), 2); out < at37Dust {
		return Fail("고른 UTXO 셋의 합 %d sats에서 출력 하나짜리 수수료를 뺀 값 %d가 %d 미만이다(시험 조건이 맞지 않는다)", sum, out, at37Dust)
	}
	ao, err := getAccount(e, a1)
	if err != nil {
		return Fail("A1 계정 객체: %v", err)
	}
	if ao.MasterFingerprint == "" {
		return Fail("A1 계정 객체에 master_fingerprint가 없다")
	}
	id, err := at37Create(e, "A1 합치기", "/send/merge", at37MergeForm(a1, ops))
	if err != nil {
		return Fail("%v", err)
	}
	dec, err := at37Decoded(e, "A1 합치기 초안", id)
	if err != nil {
		return Fail("%v", err)
	}
	if len(dec.Tx.Vin) != len(picked) {
		return Fail("합치기 초안의 입력이 %d개다, %d개를 기대함", len(dec.Tx.Vin), len(picked))
	}
	got := map[string]bool{}
	for _, in := range dec.Tx.Vin {
		got[at34Op(in.Txid, in.Vout)] = true
	}
	if len(got) != len(want) {
		return Fail("합치기 초안의 입력에 같은 UTXO가 겹친다")
	}
	for op := range want {
		if !got[op] {
			return Fail("합치기 초안의 입력에 고른 UTXO %s가 없다", op)
		}
	}
	if len(dec.Tx.Vout) != 1 {
		return Fail("합치기 초안의 출력이 %d개다, 1개를 기대함", len(dec.Tx.Vout))
	}
	if _, err := at37JudgeOutputs(dec, ao.MasterFingerprint, "m/84h/1h/0h/0/"); err != nil {
		return Fail("합치기 초안: %v", err)
	}
	txid, err := at37Finish(e, "합치기 초안", id, wids)
	if err != nil {
		return Fail("%v", err)
	}
	if err := at37CheckInternal(e, a1, "A1", txid, false); err != nil {
		return Fail("%v", err)
	}
	return Pass()
}

// ---- AT-37-04 ----

// at37Free는 free인 UTXO만 남긴다.
func at37Free(us []at37Utxo) []at37Utxo {
	var c []at37Utxo
	for _, u := range us {
		if u.free() {
			c = append(c, u)
		}
	}
	return c
}

func at3704(e *Env) Result {
	ids, _, err := at33Accounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	a1, a3 := ids[A1], ids[A3]
	us1, err := at37Utxos(e, a1)
	if err != nil {
		return Fail("%v", err)
	}
	us3, err := at37Utxos(e, a3)
	if err != nil {
		return Fail("%v", err)
	}
	desc1 := at37SortDesc(at37Free(us1))
	desc3 := at37SortDesc(at37Free(us3))
	if len(desc1) < 2 {
		return Fail("A1에 확정, 잠기지 않음, 멤풀 지출 없음인 UTXO가 둘이 안 된다(%d개)", len(desc1))
	}
	if len(desc3) == 0 {
		return Fail("A3에 확정, 잠기지 않음, 멤풀 지출 없음인 UTXO가 없다")
	}
	first, second := desc1[0], desc1[1]
	// b: unit_sats ≥ 10000이어야 하므로 금액이 가장 큰 것부터 10000 이상인 첫 UTXO를 고른다.
	var big *at37Utxo
	for i := range desc1 {
		if desc1[i].Value >= at37MinUnit {
			big = &desc1[i]
			break
		}
	}
	if big == nil {
		return Fail("A1에 value_sats가 %d 이상인 UTXO가 없다(시험 조건이 맞지 않는다)", at37MinUnit)
	}
	cases := []struct {
		name, path string
		form       url.Values
	}{
		{"a 나누기에 UTXO 둘", "/send/split", at37SplitForm(a1, []string{first.outpoint(), second.outpoint()}, at37MinUnit, 2)},
		{"b 나누기 count × unit_sats > UTXO 금액", "/send/split", at37SplitForm(a1, []string{big.outpoint()}, big.Value, 2)},
		{"c 합치기에 UTXO 하나", "/send/merge", at37MergeForm(a1, []string{first.outpoint()})},
		{"d A3(레거시) 나누기", "/send/split", at37SplitForm(a3, []string{desc3[0].outpoint()}, at37MinUnit, 2)},
	}
	var bad []string
	for _, c := range cases {
		st, _, err := at37Post(e, c.path, c.form)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: %v", c.name, err))
			continue
		}
		if st != 400 {
			bad = append(bad, fmt.Sprintf("%s: POST %s 응답 상태 %d, 400을 기대함", c.name, c.path, st))
		}
	}
	if len(bad) > 0 {
		return Fail("%s", strings.Join(bad, "; "))
	}
	return Pass()
}
