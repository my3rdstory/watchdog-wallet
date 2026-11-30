package main

import (
	"fmt"
	"sort"
	"strings"
)

// 7.5절 ENV 표: 수용 테스트 실행 환경.

func init() {
	register(Test{"AT-ENV-01", "ENV", "regtest 노드를 점검한다", atEnv01})
	register(Test{"AT-ENV-02", "ENV", "지갑 셋을 준비한다(없으면 만들고, 안 열려 있으면 연다). 정답 지갑에 descriptor 여섯 개를 넣는다(7.2절)", atEnv02})
	register(Test{"AT-ENV-03", "ENV", "시나리오 거래를 만든다(7.4절)", atEnv03})
}

func atEnv01(e *Env) Result {
	c := e.CLI
	var bc struct {
		Chain string `json:"chain"`
	}
	if err := c.JSON(CallOpts{}, &bc, "getblockchaininfo"); err != nil {
		return Fail("%v", err)
	}
	if bc.Chain != "regtest" {
		return Fail("getblockchaininfo.chain이 %q, \"regtest\"를 기대함", bc.Chain)
	}
	var ni struct {
		Version int64 `json:"version"`
	}
	if err := c.JSON(CallOpts{}, &ni, "getnetworkinfo"); err != nil {
		return Fail("%v", err)
	}
	if ni.Version < 290000 {
		return Fail("getnetworkinfo.version이 %d, 290000 이상을 기대함", ni.Version)
	}
	var idx map[string]struct {
		Synced *bool `json:"synced"`
	}
	if err := c.JSON(CallOpts{}, &idx, "getindexinfo"); err != nil {
		return Fail("%v", err)
	}
	b, ok := idx["basic block filter index"]
	if !ok {
		return Fail("getindexinfo에 \"basic block filter index\"가 없다")
	}
	if b.Synced == nil || !*b.Synced {
		return Fail("basic block filter index의 synced가 true가 아니다")
	}
	return Pass()
}

func atEnv02(e *Env) Result {
	c := e.CLI
	if err := EnsureWallets(c); err != nil {
		return Fail("지갑 준비: %v", err)
	}
	p, err := e.Prep()
	if err != nil {
		return Fail("시험용 서명 지갑 descriptor: %v", err)
	}
	if err := ImportAnswerDescriptors(c, p.Accounts); err != nil {
		return Fail("정답 지갑에 descriptor 넣기: %v", err)
	}
	// (a)
	var loaded []string
	if err := c.JSON(CallOpts{}, &loaded, "listwallets"); err != nil {
		return Fail("%v", err)
	}
	for _, w := range []string{WalletMiner, WalletSigner, WalletAnswer} {
		found := false
		for _, l := range loaded {
			if l == w {
				found = true
			}
		}
		if !found {
			return Fail("listwallets에 %s가 없다: %v", w, loaded)
		}
	}
	// (b)
	ds, err := c.listDescriptors(WalletAnswer)
	if err != nil {
		return Fail("%v", err)
	}
	have := map[string]int64{}
	for _, d := range ds {
		have[d.Desc] = d.rangeEnd()
	}
	for _, a := range p.Accounts {
		for _, ch := range []int{ChainExternal, ChainInternal} {
			d := a.Desc(ch)
			end, ok := have[d]
			if !ok {
				return Fail("정답 지갑에 %s 주소 체인 %d descriptor가 없다", a.Name, ch)
			}
			if end < answerRangeEnd {
				return Fail("정답 지갑의 %s 주소 체인 %d descriptor 범위 끝이 %d, %d 이상을 기대함", a.Name, ch, end, answerRangeEnd)
			}
		}
	}
	// (c)
	if err := compareAnswerSigner(c); err != nil {
		return Fail("%v", err)
	}
	return Pass()
}

func utxoKey(u UTXO) string {
	return fmt.Sprintf("%s:%d %s %d", u.Txid, u.Vout, u.Address, u.Sats)
}

func utxoSet(list []UTXO) map[string]int {
	m := map[string]int{}
	for _, u := range list {
		m[utxoKey(u)]++
	}
	return m
}

// compareAnswerSigner는 정답 지갑 listunspent 집합이 서명 지갑 listunspent 가운데
// desc가 wpkh(, sh(wpkh(, pkh(로 시작하는 것의 집합과 같은지 본다(AT-ENV-02 (c)).
func compareAnswerSigner(c *CLI) error {
	ans, err := ListUnspent(c, WalletAnswer)
	if err != nil {
		return err
	}
	sig, err := ListUnspent(c, WalletSigner)
	if err != nil {
		return err
	}
	var filtered []UTXO
	for _, u := range sig {
		for _, pre := range []string{"wpkh(", "sh(wpkh(", "pkh("} {
			if strings.HasPrefix(u.Desc, pre) {
				filtered = append(filtered, u)
				break
			}
		}
	}
	a, s := utxoSet(ans), utxoSet(filtered)
	if len(a) != len(ans) || len(s) != len(filtered) {
		return fmt.Errorf("listunspent에 같은 (txid, vout)가 두 번 나온다")
	}
	if !sameKeys(a, s) {
		return fmt.Errorf("정답 지갑과 서명 지갑의 listunspent 집합이 다르다(정답 %d개, 서명 %d개): %s",
			len(a), len(s), diffSets(a, s, "정답 지갑", "서명 지갑"))
	}
	return nil
}

func atEnv03(e *Env) Result {
	c := e.CLI
	sc, err := e.RunScenario()
	if err != nil {
		return Fail("%v", err)
	}
	e.Scenario = sc
	// (a)
	for _, t := range []struct{ wallet, txid, name string }{
		{WalletMiner, sc.Tx1, "1"}, {WalletMiner, sc.Tx2, "2"}, {WalletMiner, sc.Tx3, "3"}, {WalletSigner, sc.Tx5, "5"},
	} {
		var g struct {
			Confirmations int64  `json:"confirmations"`
			Blockhash     string `json:"blockhash"`
		}
		if err := c.JSON(CallOpts{Wallet: t.wallet}, &g, "gettransaction", t.txid); err != nil {
			return Fail("거래 %s: %v", t.name, err)
		}
		if g.Confirmations < 1 || g.Blockhash == "" {
			return Fail("거래 %s(%s)가 블록에 들어가지 않았다(confirmations %d, blockhash %q)", t.name, t.txid, g.Confirmations, g.Blockhash)
		}
	}
	// (b)
	ans, err := ListUnspent(c, WalletAnswer)
	if err != nil {
		return Fail("%v", err)
	}
	set := utxoSet(ans)
	var missing []string
	for _, o := range sc.Outputs1 {
		if sc.Tx1 == sc.Spent5.Txid && o.Vout == sc.Spent5.Vout {
			continue
		}
		u := UTXO{Txid: sc.Tx1, Vout: o.Vout, Address: o.Addr, Sats: o.Sats}
		if _, ok := set[utxoKey(u)]; !ok {
			missing = append(missing, utxoKey(u))
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		if len(missing) > 5 {
			missing = append(missing[:5], fmt.Sprintf("외 %d개", len(missing)-5))
		}
		return Fail("정답 지갑 listunspent에 1의 출력이 없다: %s", strings.Join(missing, "; "))
	}
	// (c)
	if err := compareAnswerSigner(c); err != nil {
		return Fail("%v", err)
	}
	return Pass()
}
