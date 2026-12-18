package main

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 7.3절 정답 대조. 앱 HTTP(로그인된 세션 쿠키가 있는 클라이언트)와 bitcoin-cli만 쓴다.

// optInt는 JSON 정수를 엄격하게 받는다. 문자열과 소수는 디코드 오류다.
// 필드가 없으면 Set이 거짓이고, null이면 Null이 참이다.
type optInt struct {
	Set, Null bool
	V         int64
}

func (o *optInt) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Null = true
		return nil
	}
	var v int64
	if err := json.Unmarshal(b, &v); err != nil {
		return fmt.Errorf("정수가 아니다: %s", b)
	}
	o.V = v
	return nil
}

// req는 반드시 있어야 하고 null이 아니어야 하는 필드의 값을 돌려준다.
func (o optInt) req(name string) (int64, error) {
	if !o.Set {
		return 0, fmt.Errorf("%s 필드가 없다", name)
	}
	if o.Null {
		return 0, fmt.Errorf("%s가 null이다", name)
	}
	return o.V, nil
}

// nullable은 null이 될 수 있는 필드를 읽는다. 필드가 없으면 오류다.
func (o optInt) nullable(name string) (*int64, error) {
	if !o.Set {
		return nil, fmt.Errorf("%s 필드가 없다", name)
	}
	if o.Null {
		return nil, nil
	}
	v := o.V
	return &v, nil
}

// optStr는 null이 될 수 있는 문자열이다. 필드가 없으면 Set이 거짓이다.
type optStr struct {
	Set, Null bool
	V         string
}

func (o *optStr) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Null = true
		return nil
	}
	return json.Unmarshal(b, &o.V)
}

func (o optStr) nullable(name string) (*string, error) {
	if !o.Set {
		return nil, fmt.Errorf("%s 필드가 없다", name)
	}
	if o.Null {
		return nil, nil
	}
	v := o.V
	return &v, nil
}

type syncRun struct {
	FinishedAt optStr `json:"finished_at"`
	Result     optStr `json:"result"`
	EndHeight  optInt `json:"end_height"`
}

func (e *Env) blockCount() (int64, error) {
	out, err := e.CLI.Call("getblockcount")
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(out, 10, 64)
}

// WaitSync는 7.3절 «동기화 기다리기 W»다. /api/accounts의 모든 계정을 기다린다. 모든 조건이 한 번의 확인에서 함께 맞아야 끝난다.
func (e *Env) WaitSync(want []int) error {
	t := time.Now()
	r, err := e.HTTP.PostForm("/sync/all", nil)
	if err != nil {
		return fmt.Errorf("POST /sync/all: %v", err)
	}
	if r.Status != 303 || r.Location() != "/sync" {
		return fmt.Errorf("POST /sync/all: 응답 상태 %d, Location %q, 303 /sync를 기대함", r.Status, r.Location())
	}
	deadline := time.Now().Add(e.Cfg.Timeout)
	last := "아직 확인하지 않음"
	for {
		ok, state, err := e.syncDone(t, want)
		if err != nil {
			last = "확인 오류: " + err.Error()
		} else {
			last = state
			if ok {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("동기화를 %s 안에 마치지 못했다. 마지막 상태: %s", e.Cfg.Timeout, last)
		}
		time.Sleep(time.Second)
	}
}

// accountIDs는 /api/accounts의 모든 계정 ID다. accounts 필드가 없거나 배열이 아니거나
// 계정 객체에 정수 id가 없으면 오류다.
func (e *Env) accountIDs() ([]int, error) {
	var res struct {
		Accounts *[]struct {
			ID optInt `json:"id"`
		} `json:"accounts"`
	}
	if err := e.HTTP.GetJSON("/api/accounts", &res); err != nil {
		return nil, err
	}
	if res.Accounts == nil {
		return nil, fmt.Errorf("/api/accounts: accounts 필드가 없거나 null이다")
	}
	ids := []int{}
	for _, a := range *res.Accounts {
		id, err := a.ID.req("id")
		if err != nil {
			return nil, fmt.Errorf("/api/accounts: %v", err)
		}
		ids = append(ids, int(id))
	}
	return ids, nil
}

// waitTargets는 기다릴 계정(/api/accounts의 모든 계정)을 돌려준다.
// want의 계정이 그 목록에 하나라도 없으면 오류다(그 차례는 미충족).
func (e *Env) waitTargets(want []int) ([]int, error) {
	ids, err := e.accountIDs()
	if err != nil {
		return nil, err
	}
	have := map[int]bool{}
	for _, id := range ids {
		have[id] = true
	}
	for _, w := range want {
		if !have[w] {
			return nil, fmt.Errorf("/api/accounts 목록에 계정 %d가 없다(목록 %v)", w, ids)
		}
	}
	return ids, nil
}

func (e *Env) syncDone(t time.Time, want []int) (bool, string, error) {
	height, err := e.blockCount()
	if err != nil {
		return false, "", err
	}
	ids, err := e.waitTargets(want)
	if err != nil {
		return false, "", err
	}
	var parts []string
	ok := true
	for _, id := range ids {
		var res struct {
			Runs []syncRun `json:"runs"`
		}
		if err := e.HTTP.GetJSON(fmt.Sprintf("/api/sync/runs?account=%d", id), &res); err != nil {
			return false, "", err
		}
		found := false
		for _, run := range res.Runs {
			fa, err := run.FinishedAt.nullable("finished_at")
			if err != nil {
				return false, "", err
			}
			rs, err := run.Result.nullable("result")
			if err != nil {
				return false, "", err
			}
			eh, err := run.EndHeight.nullable("end_height")
			if err != nil {
				return false, "", err
			}
			if fa == nil || rs == nil || eh == nil {
				continue
			}
			fin, err := time.Parse(time.RFC3339Nano, *fa)
			if err != nil || !fin.After(t) || *rs != "ok" {
				continue
			}
			if *eh == height {
				found = true
				break
			}
		}
		if !found {
			ok = false
		}
		parts = append(parts, fmt.Sprintf("계정 %d 조건 충족=%v", id, found))
	}
	var st map[string]json.RawMessage
	if err := e.HTTP.GetJSON("/api/sync/status", &st); err != nil {
		return false, "", err
	}
	runRaw, hasRun := st["running"]
	queueRaw, hasQueue := st["queue"]
	idle := hasRun && strings.TrimSpace(string(runRaw)) == "null"
	var q []json.RawMessage
	emptyQueue := hasQueue && strings.HasPrefix(strings.TrimSpace(string(queueRaw)), "[") &&
		json.Unmarshal(queueRaw, &q) == nil && len(q) == 0
	if !idle || !emptyQueue {
		ok = false
	}
	parts = append(parts, fmt.Sprintf("getblockcount=%d running 있음=%v null=%v, queue 있음=%v 빈 배열=%v",
		height, hasRun, idle, hasQueue, emptyQueue))
	return ok, strings.Join(parts, ", "), nil
}

type appUTXO struct {
	Txid       string `json:"txid"`
	Vout       optInt `json:"vout"`
	ValueSats  optInt `json:"value_sats"`
	Address    string `json:"address"`
	BlockH     optInt `json:"block_height"`
	SpentByMem optStr `json:"spent_by_mempool_txid"`
}

func diffSets(a, b map[string]int, an, bn string) string {
	var onlyA, onlyB []string
	for k := range a {
		if _, ok := b[k]; !ok {
			onlyA = append(onlyA, k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			onlyB = append(onlyB, k)
		}
	}
	sort.Strings(onlyA)
	sort.Strings(onlyB)
	show := func(l []string) string {
		if len(l) > 5 {
			return strings.Join(l[:5], "; ") + fmt.Sprintf("; 외 %d개", len(l)-5)
		}
		return strings.Join(l, "; ")
	}
	return fmt.Sprintf("%s에만 %d개 [%s], %s에만 %d개 [%s]", an, len(onlyA), show(onlyA), bn, len(onlyB), show(onlyB))
}

func sameKeys(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}

// CheckUTXOs는 C1이다.
func (e *Env) CheckUTXOs(ids []int) error {
	var raw []struct {
		Txid          string      `json:"txid"`
		Vout          int         `json:"vout"`
		Address       string      `json:"address"`
		Amount        json.Number `json:"amount"`
		Confirmations int64       `json:"confirmations"`
	}
	if err := e.CLI.JSON(CallOpts{Wallet: WalletAnswer}, &raw, "listunspent", "0", "9999999", "[]", "true"); err != nil {
		return err
	}
	want := map[string]int{}
	for _, u := range raw {
		s, err := parseBTC(u.Amount.String())
		if err != nil {
			return err
		}
		want[fmt.Sprintf("%s:%d %s %d conf=%v", u.Txid, u.Vout, u.Address, s, u.Confirmations > 0)]++
	}
	got := map[string]int{}
	for _, id := range ids {
		var res struct {
			UTXOs []appUTXO `json:"utxos"`
		}
		if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d/utxos", id), &res); err != nil {
			return err
		}
		for _, u := range res.UTXOs {
			spent, err := u.SpentByMem.nullable("spent_by_mempool_txid")
			if err != nil {
				return fmt.Errorf("C1: 계정 %d: %v", id, err)
			}
			vout, err := u.Vout.req("vout")
			if err != nil {
				return fmt.Errorf("C1: 계정 %d: %v", id, err)
			}
			val, err := u.ValueSats.req("value_sats")
			if err != nil {
				return fmt.Errorf("C1: 계정 %d: %v", id, err)
			}
			bh, err := u.BlockH.nullable("block_height")
			if err != nil {
				return fmt.Errorf("C1: 계정 %d: %v", id, err)
			}
			if spent != nil {
				continue
			}
			got[fmt.Sprintf("%s:%d %s %d conf=%v", u.Txid, vout, u.Address, val, bh != nil)]++
		}
	}
	for k, n := range got {
		if n > 1 {
			return fmt.Errorf("C1: 앱 UTXO가 %d번 나온다: %s", n, k)
		}
	}
	for k, n := range want {
		if n > 1 {
			return fmt.Errorf("C1: 정답 지갑 UTXO가 %d번 나온다: %s", n, k)
		}
	}
	if !sameKeys(want, got) {
		return fmt.Errorf("C1: UTXO 집합이 다르다(정답 %d개, 앱 %d개): %s", len(want), len(got), diffSets(want, got, "정답", "앱"))
	}
	return nil
}

// CheckBalance는 C2다.
func (e *Env) CheckBalance(ids []int) error {
	var b struct {
		Mine struct {
			Trusted          json.Number `json:"trusted"`
			UntrustedPending json.Number `json:"untrusted_pending"`
			Immature         json.Number `json:"immature"`
		} `json:"mine"`
	}
	if err := e.CLI.JSON(CallOpts{Wallet: WalletAnswer}, &b, "getbalances"); err != nil {
		return err
	}
	var want int64
	for _, n := range []json.Number{b.Mine.Trusted, b.Mine.UntrustedPending, b.Mine.Immature} {
		s, err := parseBTC(n.String())
		if err != nil {
			return err
		}
		want += s
	}
	var got int64
	for _, id := range ids {
		var a struct {
			Balance struct {
				Total optInt `json:"total_sats"`
			} `json:"balance"`
		}
		if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d", id), &a); err != nil {
			return err
		}
		v, err := a.Balance.Total.req("total_sats")
		if err != nil {
			return fmt.Errorf("C2: 계정 %d: %v", id, err)
		}
		got += v
	}
	if got != want {
		return fmt.Errorf("C2: 잔액 합 %d sats, 정답 %d sats", got, want)
	}
	return nil
}

type appTx struct {
	Txid    string `json:"txid"`
	BlockH  optInt `json:"block_height"`
	TxTime  string `json:"tx_time"`
	NetSats optInt `json:"net_sats"`
	FeeSats optInt `json:"fee_sats"`
}

// compareFee는 부른 테스트의 영역이 TX 영역이거나 그 뒤일 때만 수수료도 견준다(7.3절).
func compareFee(area string) (bool, error) {
	i := areaIndex(area)
	if i < 0 {
		return false, fmt.Errorf("모르는 영역 %q", area)
	}
	return i >= areaIndex("TX"), nil
}

// clearMempoolFirst는 부른 테스트의 영역이 MEMPOOL 영역보다 앞이면 먼저 멤풀을 비운다(7.3절).
func clearMempoolFirst(area string) (bool, error) {
	i := areaIndex(area)
	if i < 0 {
		return false, fmt.Errorf("모르는 영역 %q", area)
	}
	return i < areaIndex("MEMPOOL"), nil
}

// CheckTransactions는 C3이다. area는 부른 테스트의 영역이다(TX 영역이거나 그 뒤이면 수수료도 견준다).
func (e *Env) CheckTransactions(area string, ids []int) error {
	withFee, err := compareFee(area)
	if err != nil {
		return err
	}
	var list []struct {
		Txid          string `json:"txid"`
		Confirmations int64  `json:"confirmations"`
	}
	if err := e.CLI.JSON(CallOpts{Wallet: WalletAnswer}, &list, "listtransactions", "*", "100000", "0", "true"); err != nil {
		return err
	}
	type ansTx struct {
		net  int64
		fee  *int64
		conf bool
	}
	ans := map[string]*ansTx{}
	seen := map[string]bool{}
	for _, l := range list {
		if seen[l.Txid] {
			continue
		}
		seen[l.Txid] = true
		if l.Confirmations < 0 {
			continue
		}
		if l.Confirmations == 0 {
			if _, err := e.CLI.Call("getmempoolentry", l.Txid); err != nil {
				continue
			}
		}
		var g struct {
			Amount        json.Number  `json:"amount"`
			Fee           *json.Number `json:"fee"`
			Confirmations int64        `json:"confirmations"`
		}
		if err := e.CLI.JSON(CallOpts{Wallet: WalletAnswer}, &g, "gettransaction", l.Txid, "true"); err != nil {
			return err
		}
		amt, err := parseBTC(g.Amount.String())
		if err != nil {
			return err
		}
		a := &ansTx{net: amt, conf: g.Confirmations > 0}
		if g.Fee != nil {
			f, err := parseBTC(g.Fee.String())
			if err != nil {
				return err
			}
			a.net += f
			a.fee = &f
		}
		ans[l.Txid] = a
	}
	app := map[string][]appTx{}
	for _, id := range ids {
		var res struct {
			Txs []appTx `json:"transactions"`
		}
		if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d/transactions", id), &res); err != nil {
			return err
		}
		for _, t := range res.Txs {
			app[t.Txid] = append(app[t.Txid], t)
		}
	}
	wantSet, gotSet := map[string]int{}, map[string]int{}
	for k := range ans {
		wantSet[k]++
	}
	for k := range app {
		gotSet[k]++
	}
	if !sameKeys(wantSet, gotSet) {
		return fmt.Errorf("C3: 거래 ID 집합이 다르다(정답 %d개, 앱 %d개): %s", len(wantSet), len(gotSet), diffSets(wantSet, gotSet, "정답", "앱"))
	}
	txids := make([]string, 0, len(ans))
	for k := range ans {
		txids = append(txids, k)
	}
	sort.Strings(txids)
	for _, txid := range txids {
		a := ans[txid]
		var sum int64
		for _, t := range app[txid] {
			n, err := t.NetSats.req("net_sats")
			if err != nil {
				return fmt.Errorf("C3: %s: %v", txid, err)
			}
			bh, err := t.BlockH.nullable("block_height")
			if err != nil {
				return fmt.Errorf("C3: %s: %v", txid, err)
			}
			fee, err := t.FeeSats.nullable("fee_sats")
			if err != nil {
				return fmt.Errorf("C3: %s: %v", txid, err)
			}
			sum += n
			if (bh != nil) != a.conf {
				return fmt.Errorf("C3: %s의 확인 여부가 다르다(정답 %v, 앱 block_height!=null %v)", txid, a.conf, bh != nil)
			}
			if withFee && a.fee != nil {
				if fee == nil {
					return fmt.Errorf("C3: %s의 fee_sats가 null이다(정답 수수료 %d sats)", txid, -*a.fee)
				}
				if *fee != -*a.fee {
					return fmt.Errorf("C3: %s의 fee_sats %d, %d를 기대함", txid, *fee, -*a.fee)
				}
			}
		}
		if sum != a.net {
			return fmt.Errorf("C3: %s의 net_sats 합 %d, 정답 %d", txid, sum, a.net)
		}
	}
	return nil
}

// ClearMempool은 멤풀이 비어 있지 않으면 블록 하나를 만들어 비운다.
func ClearMempool(c *CLI) error {
	var mi struct {
		Size int `json:"size"`
	}
	if err := c.JSON(CallOpts{}, &mi, "getmempoolinfo"); err != nil {
		return err
	}
	if mi.Size != 0 {
		return GenerateBlocks(c, 1)
	}
	return nil
}

// Reconcile은 영역이 MEMPOOL 영역보다 앞이면 멤풀을 비우고(비었는지 다시 확인), W, C1, C2, C3를 차례로 부른다.
// 동기화는 모든 계정을 기다리고, 대조는 ids 계정만 쓴다.
func (e *Env) Reconcile(area string, ids []int) error {
	clear, err := clearMempoolFirst(area)
	if err != nil {
		return err
	}
	if clear {
		if err := ClearMempool(e.CLI); err != nil {
			return err
		}
		var mi struct {
			Size int `json:"size"`
		}
		if err := e.CLI.JSON(CallOpts{}, &mi, "getmempoolinfo"); err != nil {
			return err
		}
		if mi.Size != 0 {
			return fmt.Errorf("블록을 만든 뒤에도 멤풀에 거래가 %d개 남아 있다", mi.Size)
		}
	}
	if err := e.WaitSync(ids); err != nil {
		return err
	}
	if err := e.CheckUTXOs(ids); err != nil {
		return err
	}
	if err := e.CheckBalance(ids); err != nil {
		return err
	}
	return e.CheckTransactions(area, ids)
}
