package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// 7.5절 38장 표: AT-38-01~02. 앱 전체 검증.
//
// 출력 규칙: 실패 문구에는 상태 코드, 계정 이름과 ID, 초안 ID, 필드 이름, 숫자, 짧은 값만 쓴다.
// 응답 본문 전체, 세션 쿠키, RPC 비밀번호, regtest.env 내용은 붙이지 않는다.
// 금액은 정수(sats)로만 견준다. 개인 키가 나오는 호출은 하지 않는다.
//
// 규격이 정하지 않아 고른 것:
//   - 계정 객체의 sync.keep_end가 없거나 null이거나 음수면 AT-38-01은 FAIL이다.
//   - 목록 원소의 «모든 필드»는 원소를 JSON 객체로 읽어 필드마다 정규화한 글자(키를 정렬해 다시 쓴 JSON)로 견준다.
//     한쪽에만 있는 필드도 어긋남이다.
//   - kill 전 마지막 실행 ID는 /api/sync/runs(account 없음)의 가장 큰 id다. 실행이 없으면 0이다.
//   - AT-38-02의 healthz와 startup 기다림은 AT-24-03과 같은 0.2초 간격, 상한 -timeout이다.
//   - 38장은 25장 이상이므로 W 앞에 멤풀을 비우지 않는다(7.3절).

func init() {
	register(Test{"AT-38-01", 38, "모든 시나리오 뒤 W, C1~C3, 두 갈래 0~min(19, keep_end)번 주소를 deriveaddresses와 견주고, 세 계정의 초안 목록에 draft/signed가 없다", at3801})
	register(Test{"AT-38-02", 38, "계정 객체의 balance, descriptors, sync.keep_end와 거래, UTXO 목록을 저장하고 -kill-cmd, -start-cmd 뒤 같은 값, startup 실행, W, C1~C3", at3802})
}

// ---- 계정 읽기 ----

type a38Acct struct {
	ID         int64
	Label      string
	ScriptType string
	Confirmed  *int64
	Unconf     *int64
	Total      *int64
	DescExt    string
	DescInt    string
	KeepExt    *int64
	KeepInt    *int64
}

func a38Ptr(o optInt) *int64 {
	if !o.Set || o.Null {
		return nil
	}
	v := o.V
	return &v
}

// a38ParseAccounts는 /api/accounts 본문에서 계정 객체의 필요한 값을 읽는다.
func a38ParseAccounts(body []byte) ([]a38Acct, error) {
	var res struct {
		Accounts *[]struct {
			ID          optInt `json:"id"`
			Label       string `json:"label"`
			ScriptType  string `json:"script_type"`
			Descriptors struct {
				External string `json:"external"`
				Internal string `json:"internal"`
			} `json:"descriptors"`
			Balance struct {
				Confirmed optInt `json:"confirmed_sats"`
				Unconf    optInt `json:"unconfirmed_sats"`
				Total     optInt `json:"total_sats"`
			} `json:"balance"`
			Sync struct {
				KeepEnd struct {
					External optInt `json:"external"`
					Internal optInt `json:"internal"`
				} `json:"keep_end"`
			} `json:"sync"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("/api/accounts JSON 해석 실패: %v", err)
	}
	if res.Accounts == nil {
		return nil, fmt.Errorf("/api/accounts: accounts 필드가 없거나 null이다")
	}
	var out []a38Acct
	for _, a := range *res.Accounts {
		id, err := a.ID.req("id")
		if err != nil {
			return nil, fmt.Errorf("/api/accounts: %v", err)
		}
		out = append(out, a38Acct{
			ID: id, Label: a.Label, ScriptType: a.ScriptType,
			Confirmed: a38Ptr(a.Balance.Confirmed), Unconf: a38Ptr(a.Balance.Unconf), Total: a38Ptr(a.Balance.Total),
			DescExt: a.Descriptors.External, DescInt: a.Descriptors.Internal,
			KeepExt: a38Ptr(a.Sync.KeepEnd.External), KeepInt: a38Ptr(a.Sync.KeepEnd.Internal),
		})
	}
	return out, nil
}

// a38FetchAccounts는 GET /api/accounts를 보내 상태와 계정 객체를 돌려준다. 200이 아니면 계정은 nil이다.
func a38FetchAccounts(e *Env) (int, []a38Acct, error) {
	r, err := e.HTTP.Get("/api/accounts")
	if err != nil {
		return 0, nil, fmt.Errorf("GET /api/accounts: %s", describeNetErr(err))
	}
	if r.Status != http.StatusOK {
		return r.Status, nil, nil
	}
	accts, err := a38ParseAccounts(r.Body)
	return r.Status, accts, err
}

// a38Classify는 script_type으로 A1(native_segwit), A2(nested_segwit), A3(legacy)을 가린다.
// 하나가 없거나 같은 종류가 둘이면 오류다. 다른 종류의 계정은 무시한다.
func a38Classify(accts []a38Acct) ([3]a38Acct, error) {
	var out [3]a38Acct
	var found [3]int
	for _, a := range accts {
		for i, k := range kindSpecs {
			if a.ScriptType == k.scriptType {
				out[i] = a
				found[i]++
			}
		}
	}
	for i, k := range kindSpecs {
		if found[i] != 1 {
			return out, fmt.Errorf("script_type %s인 계정이 %d개(%s, 1개여야 한다)", k.scriptType, found[i], k.name)
		}
	}
	return out, nil
}

func a38Name(i int) string { return kindSpecs[i].name }

// a38DiffAccounts는 저장한 계정 값과 다시 읽은 값의 어긋남을 모은다(계정 집합, balance, descriptors, keep_end).
func a38DiffAccounts(old, cur []a38Acct) []string {
	var bad []string
	om := map[int64]a38Acct{}
	for _, a := range old {
		om[a.ID] = a
	}
	cm := map[int64]a38Acct{}
	for _, a := range cur {
		cm[a.ID] = a
	}
	for id := range om {
		if _, ok := cm[id]; !ok {
			bad = append(bad, fmt.Sprintf("계정 %d가 다시 띄운 뒤 목록에 없다", id))
		}
	}
	for id := range cm {
		if _, ok := om[id]; !ok {
			bad = append(bad, fmt.Sprintf("계정 %d가 다시 띄운 뒤 새로 생겼다", id))
		}
	}
	eq := func(a, b *int64) bool {
		if a == nil || b == nil {
			return a == b
		}
		return *a == *b
	}
	ids := make([]int64, 0, len(om))
	for id := range om {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		o, ok := om[id]
		if !ok {
			continue
		}
		c, ok := cm[id]
		if !ok {
			continue
		}
		chk := func(name string, a, b *int64) {
			if !eq(a, b) {
				bad = append(bad, fmt.Sprintf("계정 %d의 %s가 %s에서 %s로 바뀌었다", id, name, ptrStr(a), ptrStr(b)))
			}
		}
		chk("balance.confirmed_sats", o.Confirmed, c.Confirmed)
		chk("balance.unconfirmed_sats", o.Unconf, c.Unconf)
		chk("balance.total_sats", o.Total, c.Total)
		chk("sync.keep_end.external", o.KeepExt, c.KeepExt)
		chk("sync.keep_end.internal", o.KeepInt, c.KeepInt)
		if o.DescExt != c.DescExt {
			bad = append(bad, fmt.Sprintf("계정 %d의 descriptors.external이 바뀌었다", id))
		}
		if o.DescInt != c.DescInt {
			bad = append(bad, fmt.Sprintf("계정 %d의 descriptors.internal이 바뀌었다", id))
		}
	}
	return bad
}

// a38ValidateAccounts는 AT-38-02가 저장하고 견줄 값이 모두 있는지 본다. balance 셋과 sync.keep_end 둘은
// 없거나 null이면, descriptors 둘은 없거나 빈 글자면 어긋남이다. 문구에는 계정 ID와 필드 이름만 쓴다.
func a38ValidateAccounts(accts []a38Acct) []string {
	var bad []string
	for _, a := range accts {
		ints := []struct {
			name string
			v    *int64
		}{
			{"balance.confirmed_sats", a.Confirmed}, {"balance.unconfirmed_sats", a.Unconf}, {"balance.total_sats", a.Total},
			{"sync.keep_end.external", a.KeepExt}, {"sync.keep_end.internal", a.KeepInt},
		}
		for _, f := range ints {
			if f.v == nil {
				bad = append(bad, fmt.Sprintf("계정 %d의 %s가 없거나 null이다", a.ID, f.name))
			}
		}
		if a.DescExt == "" {
			bad = append(bad, fmt.Sprintf("계정 %d의 descriptors.external이 없거나 비었다", a.ID))
		}
		if a.DescInt == "" {
			bad = append(bad, fmt.Sprintf("계정 %d의 descriptors.internal이 없거나 비었다", a.ID))
		}
	}
	return bad
}

// ---- 목록 견주기(순수 함수) ----

// a38Keyed는 열쇠 -> 필드 이름 -> 정규화한 값 글자다.
type a38Keyed map[string]map[string]string

// a38BuildKeyed는 목록 원소(JSON 객체)를 열쇠로 묶는다. 열쇠가 겹치거나 만들 수 없으면 오류다.
func a38BuildKeyed(list []map[string]any, keyOf func(map[string]any) (string, error)) (a38Keyed, error) {
	out := a38Keyed{}
	for i, el := range list {
		k, err := keyOf(el)
		if err != nil {
			return nil, fmt.Errorf("원소 %d: %v", i, err)
		}
		if _, dup := out[k]; dup {
			return nil, fmt.Errorf("열쇠 %s가 둘 이상이다", k)
		}
		fields := map[string]string{}
		for name, v := range el {
			b, err := json.Marshal(v)
			if err != nil {
				return nil, fmt.Errorf("원소 %d의 %s를 다시 쓰지 못했다", i, name)
			}
			fields[name] = string(b)
		}
		out[k] = fields
	}
	return out, nil
}

func a38TxKey(el map[string]any) (string, error) {
	s, ok := el["txid"].(string)
	if !ok || s == "" {
		return "", fmt.Errorf("txid가 없다")
	}
	return s, nil
}

func a38UtxoKey(el map[string]any) (string, error) {
	s, ok := el["txid"].(string)
	if !ok || s == "" {
		return "", fmt.Errorf("txid가 없다")
	}
	n, ok := el["vout"].(json.Number)
	if !ok {
		return "", fmt.Errorf("vout이 정수가 아니다")
	}
	return s + ":" + n.String(), nil
}

// a38DiffKeyed는 두 목록을 열쇠로 견줘 어긋남을 모은다. 순서는 보지 않는다.
// 열쇠가 길어도 짧게 보이도록 앞 12글자만 쓰고, 한 종류마다 5개까지만 적는다.
func a38DiffKeyed(what string, old, cur a38Keyed) []string {
	short := func(k string) string {
		if len(k) > 12 {
			return k[:12] + "…"
		}
		return k
	}
	var missing, extra, differ []string
	for k, of := range old {
		cf, ok := cur[k]
		if !ok {
			missing = append(missing, short(k))
			continue
		}
		var names []string
		seen := map[string]bool{}
		for n, v := range of {
			seen[n] = true
			if cv, ok := cf[n]; !ok || cv != v {
				names = append(names, n)
			}
		}
		for n := range cf {
			if !seen[n] {
				names = append(names, n)
			}
		}
		if len(names) > 0 {
			sort.Strings(names)
			differ = append(differ, fmt.Sprintf("%s(%s)", short(k), strings.Join(names, ",")))
		}
	}
	for k := range cur {
		if _, ok := old[k]; !ok {
			extra = append(extra, short(k))
		}
	}
	list := func(xs []string) string {
		sort.Strings(xs)
		if len(xs) > 5 {
			return strings.Join(xs[:5], " ") + fmt.Sprintf(" 외 %d개", len(xs)-5)
		}
		return strings.Join(xs, " ")
	}
	var bad []string
	if len(missing) > 0 {
		bad = append(bad, fmt.Sprintf("%s: 저장한 %d개가 없다: %s", what, len(missing), list(missing)))
	}
	if len(extra) > 0 {
		bad = append(bad, fmt.Sprintf("%s: 새로 생긴 %d개: %s", what, len(extra), list(extra)))
	}
	if len(differ) > 0 {
		bad = append(bad, fmt.Sprintf("%s: 필드가 다른 %d개: %s", what, len(differ), list(differ)))
	}
	return bad
}

// a38ListObjects는 GET path의 key 배열을 JSON 객체 목록으로 읽는다(숫자는 json.Number).
func a38ListObjects(e *Env, path, key string) ([]map[string]any, error) {
	var res map[string]json.RawMessage
	if err := e.HTTP.GetJSON(path, &res); err != nil {
		return nil, err
	}
	raw, ok := res[key]
	if !ok || strings.TrimSpace(string(raw)) == "null" {
		return nil, fmt.Errorf("GET %s: %s 필드가 없거나 null이다", path, key)
	}
	var list []map[string]any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&list); err != nil {
		return nil, fmt.Errorf("GET %s: %s가 객체 배열이 아니다", path, key)
	}
	return list, nil
}

// a38Snap은 AT-38-02가 저장하는 값이다.
type a38Snap struct {
	Accounts []a38Acct
	Txs      map[int64]a38Keyed
	Utxos    map[int64]a38Keyed
}

// a38Lists는 계정마다 거래와 UTXO 전체를 읽는다.
func a38Lists(e *Env, accts []a38Acct) (*a38Snap, error) {
	s := &a38Snap{Accounts: accts, Txs: map[int64]a38Keyed{}, Utxos: map[int64]a38Keyed{}}
	for _, a := range accts {
		tp := fmt.Sprintf("/api/accounts/%d/transactions", a.ID)
		txs, err := a38ListObjects(e, tp, "transactions")
		if err != nil {
			return nil, err
		}
		if s.Txs[a.ID], err = a38BuildKeyed(txs, a38TxKey); err != nil {
			return nil, fmt.Errorf("계정 %d 거래 목록: %v", a.ID, err)
		}
		up := fmt.Sprintf("/api/accounts/%d/utxos", a.ID)
		us, err := a38ListObjects(e, up, "utxos")
		if err != nil {
			return nil, err
		}
		if s.Utxos[a.ID], err = a38BuildKeyed(us, a38UtxoKey); err != nil {
			return nil, fmt.Errorf("계정 %d UTXO 목록: %v", a.ID, err)
		}
	}
	return s, nil
}

func a38DiffSnaps(old, cur *a38Snap) []string {
	bad := a38DiffAccounts(old.Accounts, cur.Accounts)
	ids := make([]int64, 0, len(old.Txs))
	for id := range old.Txs {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		if _, ok := cur.Txs[id]; !ok {
			continue
		}
		bad = append(bad, a38DiffKeyed(fmt.Sprintf("계정 %d 거래 목록", id), old.Txs[id], cur.Txs[id])...)
		bad = append(bad, a38DiffKeyed(fmt.Sprintf("계정 %d UTXO 목록", id), old.Utxos[id], cur.Utxos[id])...)
	}
	return bad
}

// ---- 주소와 초안 판정(순수 함수) ----

// a38AddrEnd는 대조할 번호의 끝 n = min(19, keep_end)다. keep_end가 없거나 음수면 오류다.
func a38AddrEnd(keep *int64) (int, error) {
	if keep == nil {
		return 0, fmt.Errorf("sync.keep_end가 없다")
	}
	if *keep < 0 {
		return 0, fmt.Errorf("sync.keep_end가 %d로 음수다", *keep)
	}
	if *keep < 19 {
		return int(*keep), nil
	}
	return 19, nil
}

// a38CheckAddrs는 want[i](번호 i)가 got에 빠짐없이 있고 같은지 본다.
func a38CheckAddrs(want []string, got map[int64]string) []string {
	var missing, differ []int
	for i, w := range want {
		g, ok := got[int64(i)]
		if !ok {
			missing = append(missing, i)
		} else if g != w {
			differ = append(differ, i)
		}
	}
	var bad []string
	if len(missing) > 0 {
		bad = append(bad, fmt.Sprintf("주소 목록에 없는 번호 %v", missing))
	}
	if len(differ) > 0 {
		bad = append(bad, fmt.Sprintf("deriveaddresses와 다른 주소의 번호 %v", differ))
	}
	return bad
}

// a38JudgeDrafts는 /api/accounts/{id}/drafts 본문이 {"drafts":[...]} 꼴이고 각 원소에 id, kind, status가 있으며
// status가 draft나 signed인 초안이 없는지 본다. 남은 초안은 id, kind, status를 모두 적는다.
func a38JudgeDrafts(body []byte) []string {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return []string{"응답이 JSON 객체가 아니다"}
	}
	raw, ok := top["drafts"]
	if !ok {
		return []string{"drafts 키가 없다"}
	}
	var list []map[string]any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&list); err != nil || list == nil {
		return []string{"drafts가 객체 배열이 아니다"}
	}
	var bad []string
	for i, el := range list {
		idv, idOK := el["id"].(json.Number)
		kind, kindOK := el["kind"].(string)
		status, stOK := el["status"].(string)
		if !idOK || !kindOK || !stOK {
			bad = append(bad, fmt.Sprintf("drafts[%d]에 id, kind, status가 모두 있지 않다", i))
			continue
		}
		if status == "draft" || status == "signed" {
			bad = append(bad, fmt.Sprintf("남은 초안 id=%s kind=%s status=%s", idv.String(), kind, status))
		}
	}
	return bad
}

// ---- W와 C1~C3 ----

// a38Reconcile은 W 뒤에 C1~C3(장 번호 38)을 돌려 어긋난 것을 모은다. 대상은 /api/accounts의 모든 계정이다.
func a38Reconcile(e *Env) []string {
	ids, err := e.accountIDs()
	if err != nil {
		return []string{err.Error()}
	}
	if err := e.WaitSync(ids); err != nil {
		return []string{"W: " + err.Error()}
	}
	var bad []string
	if err := e.CheckUTXOs(ids); err != nil {
		bad = append(bad, err.Error())
	}
	if err := e.CheckBalance(ids); err != nil {
		bad = append(bad, err.Error())
	}
	if err := e.CheckTransactions(38, ids); err != nil {
		bad = append(bad, err.Error())
	}
	return bad
}

// ---- AT-38-01 ----

func at3801(e *Env) Result {
	var bad []string
	bad = append(bad, a38Reconcile(e)...)

	status, accts, err := a38FetchAccounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	if status != http.StatusOK {
		return Fail("GET /api/accounts 응답 상태 %d, 200을 기대함", status)
	}
	three, err := a38Classify(accts)
	if err != nil {
		return Fail("%v", err)
	}
	p, err := e.Prep()
	if err != nil {
		return Fail("시험용 서명 지갑의 descriptor를 읽지 못했다: %v", err)
	}
	for i, a := range three {
		name := a38Name(i)
		for b := 0; b <= 1; b++ {
			keep := a.KeepExt
			if b == ChainInternal {
				keep = a.KeepInt
			}
			n, err := a38AddrEnd(keep)
			if err != nil {
				bad = append(bad, fmt.Sprintf("%s 갈래 %d: %v", name, b, err))
				continue
			}
			var want []string
			rng := fmt.Sprintf("[0,%d]", n)
			if err := e.CLI.JSON(CallOpts{}, &want, "deriveaddresses", p.Accounts[i].Desc(b), rng); err != nil {
				bad = append(bad, fmt.Sprintf("%s 갈래 %d: deriveaddresses %s 실패: %v", name, b, rng, err))
				continue
			}
			if len(want) != n+1 {
				bad = append(bad, fmt.Sprintf("%s 갈래 %d: deriveaddresses가 %d개를 돌려줬다, %d개를 기대함", name, b, len(want), n+1))
				continue
			}
			path := fmt.Sprintf("/api/accounts/%d/addresses?branch=%d", a.ID, b)
			var res struct {
				Branch    optInt `json:"branch"`
				Addresses []struct {
					Index   optInt `json:"index"`
					Address string `json:"address"`
				} `json:"addresses"`
			}
			if err := e.HTTP.GetJSON(path, &res); err != nil {
				bad = append(bad, fmt.Sprintf("%s 갈래 %d: %v", name, b, err))
				continue
			}
			if br, err := res.Branch.req("branch"); err != nil || br != int64(b) {
				bad = append(bad, fmt.Sprintf("%s 갈래 %d: 응답의 branch가 %s, %d를 기대함", name, b, ptrStr(a38Ptr(res.Branch)), b))
			}
			got := map[int64]string{}
			var dups []int64
			badIdx := false
			for _, ad := range res.Addresses {
				idx, err := ad.Index.req("index")
				if err != nil {
					badIdx = true
					break
				}
				if _, dup := got[idx]; dup && idx >= 0 && idx <= int64(n) {
					dups = append(dups, idx)
				}
				got[idx] = ad.Address
			}
			if badIdx {
				bad = append(bad, fmt.Sprintf("%s 갈래 %d: 주소 항목에 index가 없다", name, b))
				continue
			}
			if len(dups) > 0 {
				bad = append(bad, fmt.Sprintf("%s 갈래 %d(0~%d번): 같은 번호가 두 번 이상 나온다 %v", name, b, n, dups))
			}
			for _, m := range a38CheckAddrs(want, got) {
				bad = append(bad, fmt.Sprintf("%s 갈래 %d(0~%d번): %s", name, b, n, m))
			}
		}
		path := fmt.Sprintf("/api/accounts/%d/drafts", a.ID)
		r, err := e.HTTP.Get(path)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: GET %s: %s", name, path, describeNetErr(err)))
			continue
		}
		if r.Status != http.StatusOK {
			bad = append(bad, fmt.Sprintf("%s: GET %s 응답 상태 %d, 200을 기대함", name, path, r.Status))
			continue
		}
		for _, m := range a38JudgeDrafts(r.Body) {
			bad = append(bad, fmt.Sprintf("%s(계정 %d) 초안 목록: %s", name, a.ID, m))
		}
	}
	return failIf(bad)
}

// ---- AT-38-02 ----

// a38LastRunID는 /api/sync/runs(account 없음)의 가장 큰 실행 id다. 실행이 없으면 0이다.
func a38LastRunID(e *Env) (int64, error) {
	runs, err := a38AllRuns(e)
	if err != nil {
		return 0, err
	}
	var max int64
	for _, r := range runs {
		if r.ID > max {
			max = r.ID
		}
	}
	return max, nil
}

type a38Run struct {
	ID      int64
	Account int64
	Trigger string
}

func a38AllRuns(e *Env) ([]a38Run, error) {
	var res struct {
		Runs *[]struct {
			ID      optInt `json:"id"`
			Account optInt `json:"account_id"`
			Trigger string `json:"trigger"`
		} `json:"runs"`
	}
	if err := e.HTTP.GetJSON("/api/sync/runs", &res); err != nil {
		return nil, err
	}
	if res.Runs == nil {
		return nil, fmt.Errorf("GET /api/sync/runs: runs 필드가 없거나 null이다")
	}
	var out []a38Run
	for _, r := range *res.Runs {
		id, err := r.ID.req("id")
		if err != nil {
			return nil, err
		}
		acc, err := r.Account.req("account_id")
		if err != nil {
			return nil, err
		}
		out = append(out, a38Run{ID: id, Account: acc, Trigger: r.Trigger})
	}
	return out, nil
}

// a38StartupMissing은 ids 가운데 trigger가 startup이고 id가 after보다 큰 실행이 없는 계정을 돌려준다.
func a38StartupMissing(runs []a38Run, ids []int64, after int64) []int64 {
	have := map[int64]bool{}
	for _, r := range runs {
		if r.Trigger == "startup" && r.ID > after {
			have[r.Account] = true
		}
	}
	var miss []int64
	for _, id := range ids {
		if !have[id] {
			miss = append(miss, id)
		}
	}
	return miss
}

func at3802(e *Env) Result {
	if e.Cfg.KillCmd == "" {
		return Skip("-kill-cmd가 없다")
	}
	if e.Cfg.StartCmd == "" {
		return Skip("-start-cmd가 없다")
	}
	status, accts, err := a38FetchAccounts(e)
	if err != nil {
		return Fail("%v", err)
	}
	if status != http.StatusOK {
		return Fail("저장 단계: GET /api/accounts 응답 상태 %d, 200을 기대함", status)
	}
	if _, err := a38Classify(accts); err != nil {
		return Fail("%v", err)
	}
	if bad := a38ValidateAccounts(accts); len(bad) > 0 {
		return Fail("저장 단계: %s", strings.Join(bad, "; "))
	}
	before, err := a38Lists(e, accts)
	if err != nil {
		return Fail("저장 단계: %v", err)
	}
	lastRun, err := a38LastRunID(e)
	if err != nil {
		return Fail("저장 단계: %v", err)
	}
	if err := a24Shell(e.Cfg.KillCmd); err != nil {
		return Fail("-kill-cmd 실행 실패: %v", err)
	}
	if err := a24Shell(e.Cfg.StartCmd); err != nil {
		return Fail("-start-cmd 실행 실패: %v", err)
	}
	deadline := time.Now().Add(e.Cfg.Timeout)
	last := "아직 확인하지 않음"
	for {
		r, err := e.HTTP.Get("/healthz")
		if err != nil {
			last = "연결하지 못했다"
		} else if r.Status == http.StatusOK {
			break
		} else {
			last = fmt.Sprintf("응답 상태 %d", r.Status)
		}
		if time.Now().After(deadline) {
			return Fail("-start-cmd 뒤 /healthz가 %s 안에 200을 돌려주지 않았다(%s)", e.Cfg.Timeout, last)
		}
		time.Sleep(200 * time.Millisecond)
	}
	// 같은 세션 쿠키로 계속한다(다시 로그인하지 않는다). W보다 먼저 저장한 값과 견준다.
	status, accts2, err := a38FetchAccounts(e)
	if err != nil {
		return Fail("다시 띄운 직후: %v", err)
	}
	if status != http.StatusOK {
		return Fail("같은 세션 쿠키로 계속되지 않는다: 다시 띄운 직후 GET /api/accounts 응답 상태 %d, 200을 기대함", status)
	}
	if bad := a38ValidateAccounts(accts2); len(bad) > 0 {
		return Fail("다시 띄운 직후: %s", strings.Join(bad, "; "))
	}
	after, err := a38Lists(e, accts2)
	if err != nil {
		return Fail("다시 띄운 직후: %v", err)
	}
	bad := a38DiffSnaps(before, after)

	// 모든 계정의 startup 실행을 GET만 하며 기다린다.
	ids := make([]int64, 0, len(accts))
	for _, a := range accts {
		ids = append(ids, a.ID)
	}
	deadline = time.Now().Add(e.Cfg.Timeout)
	last = "아직 확인하지 않음"
	for {
		runs, err := a38AllRuns(e)
		if err != nil {
			last = "확인 오류: " + err.Error()
		} else {
			miss := a38StartupMissing(runs, ids, lastRun)
			if len(miss) == 0 {
				break
			}
			last = fmt.Sprintf("startup 실행이 없는 계정 %v", miss)
		}
		if time.Now().After(deadline) {
			bad = append(bad, fmt.Sprintf("강제 종료 뒤 모든 계정의 trigger가 startup인 새 실행이 %s 안에 나타나지 않았다(%s)", e.Cfg.Timeout, last))
			return failIf(bad)
		}
		time.Sleep(200 * time.Millisecond)
	}
	bad = append(bad, a38Reconcile(e)...)
	return failIf(bad)
}
