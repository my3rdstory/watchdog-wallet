package main

import (
	"encoding/json"
	"fmt"
)

// 7.5절 MEMPOOL 표: 미확인 거래.
//
// MEMPOOL 영역부터는 블록을 만들어 멤풀을 비우지 않고 멤풀이 있는 그대로 대조한다(7.3절).
// 실패 문구에는 RPC 비밀번호를 넣지 않는다. 개인 키가 나오는 호출은 하지 않는다.

func init() {
	register(Test{"AT-MEMPOOL-01", "MEMPOOL", "채굴 지갑이 A2 입금 주소 3번에 0.02 BTC, 서명 지갑이 채굴 지갑으로 0.03 BTC를 보내고 블록 없이 W", atMempool01})
	register(Test{"AT-MEMPOOL-02", "MEMPOOL", "블록 하나를 만들고 W", atMempool02})
	register(Test{"AT-MEMPOOL-03", "MEMPOOL", "교체 가능한 T1을 만들고 W, bumpfee로 T2를 만들고 W, 블록 하나를 만들고 W", atMempool03})
	register(Test{"AT-MEMPOOL-04", "MEMPOOL", "교체 가능한 T1을 만들고 W, bumpfee로 T2를 만든 뒤 W 없이 블록 하나를 만들고 W", atMempool04})
	register(Test{"AT-MEMPOOL-05", "MEMPOOL", "거래 T를 블록 B에 넣고 W, invalidateblock B와 빈 블록 둘 뒤 W, 블록 하나를 만들고 W", atMempool05})
}

// c1c3At는 영역 area로 C1~C3을 모두 돌려 어긋난 것을 bad로 모은다. W는 부른 쪽이 먼저 한다.
func c1c3At(e *Env, area string, ids []int) []string {
	var bad []string
	if err := e.CheckUTXOs(ids); err != nil {
		bad = append(bad, err.Error())
	}
	if err := e.CheckBalance(ids); err != nil {
		bad = append(bad, err.Error())
	}
	if err := e.CheckTransactions(area, ids); err != nil {
		bad = append(bad, err.Error())
	}
	return bad
}

// judgeUnconfirmed는 «미확인으로 있다»: 적어도 한 계정에 거래 객체가 있고 모든 객체의 block_height가 null이다.
func judgeUnconfirmed(refs []txRef) error {
	if len(refs) == 0 {
		return fmt.Errorf("어느 계정의 거래 객체에도 없다, block_height null로 있어야 한다")
	}
	return judgeNotConfirmed(refs)
}

// judgeAbsent는 «어느 계정에도 없다»: block_height가 null이든 아니든 거래 객체가 하나도 없다.
func judgeAbsent(refs []txRef) error {
	for _, r := range refs {
		if r.Height == nil {
			return fmt.Errorf("계정 %d의 거래 객체에 있다(block_height null), 어느 계정에도 없어야 한다", r.Account)
		}
		return fmt.Errorf("계정 %d의 거래 객체에 있다(block_height %d), 어느 계정에도 없어야 한다", r.Account, *r.Height)
	}
	return nil
}

// checkTxState는 거래 하나의 상태를 본다. absent면 어느 계정에도 없음, height가 nil이면 미확인, 아니면 그 높이로 확인.
func checkTxState(e *Env, ids []int, label, txid string, height *int64, absent bool) string {
	refs, err := txRefs(e, ids, txid)
	if err != nil {
		return fmt.Sprintf("%s %s: %v", label, txid, err)
	}
	switch {
	case absent:
		err = judgeAbsent(refs)
	case height == nil:
		err = judgeUnconfirmed(refs)
	default:
		err = judgeTxAt(refs, *height)
	}
	if err != nil {
		return fmt.Sprintf("%s %s: %v", label, txid, err)
	}
	return ""
}

func addBad(bad []string, s string) []string {
	if s != "" {
		bad = append(bad, s)
	}
	return bad
}

// signerSendReplaceable은 SignerSend와 같은 꼴(7.2절 UTXO 지정 규칙, fee_rate=2)에 "replaceable": true를 더해 보낸다.
func (p *Prep) signerSendReplaceable(c *CLI, addr string, sats int64) (string, error) {
	u, err := p.PickA1Utxo(c)
	if err != nil {
		return "", err
	}
	qa, _ := json.Marshal(addr)
	outputs := fmt.Sprintf(`outputs={%s:%s}`, qa, formatBTC(sats))
	options := fmt.Sprintf(`options={"inputs":[{"txid":%q,"vout":%d}],"add_inputs":false,"change_type":"bech32","replaceable":true}`, u.Txid, u.Vout)
	var res struct {
		Complete bool   `json:"complete"`
		Txid     string `json:"txid"`
	}
	if err := c.JSON(CallOpts{Wallet: WalletSigner, Named: true}, &res, "send", outputs, "fee_rate="+feeRate, options); err != nil {
		return "", err
	}
	if !res.Complete || res.Txid == "" {
		return "", fmt.Errorf("send가 끝나지 않았다(complete=%v, txid=%q)", res.Complete, res.Txid)
	}
	return res.Txid, nil
}

// bumpFee는 7.2절대로 signer에서 bumpfee <t1> '{"fee_rate": 4}'(위치 인자)를 부르고 T2를 돌려준다.
func bumpFee(c *CLI, t1 string) (string, error) {
	var res struct {
		Txid string `json:"txid"`
	}
	if err := c.JSON(CallOpts{Wallet: WalletSigner}, &res, "bumpfee", t1, `{"fee_rate": 4}`); err != nil {
		return "", err
	}
	if res.Txid == "" {
		return "", fmt.Errorf("bumpfee 결과에 txid가 없다")
	}
	return res.Txid, nil
}

// replaceableT1은 AT-MEMPOOL-03, AT-MEMPOOL-04의 앞부분이다: 교체 가능한 T1을 보낸다.
func replaceableT1(e *Env, p *Prep, ids []int) (t1 string, res *Result) {
	minerAddr, err := e.CLI.WalletCall(WalletMiner, "getnewaddress")
	if err != nil {
		r := Fail("채굴 지갑 새 주소: %v", err)
		return "", &r
	}
	t1, err = p.signerSendReplaceable(e.CLI, minerAddr, 4_000_000)
	if err != nil {
		r := Fail("시험용 서명 지갑에서 교체 가능한 T1 보내기: %v", err)
		return "", &r
	}
	return t1, nil
}

func inMempool(e *Env, txid string) bool {
	_, err := e.CLI.Call("getmempoolentry", txid)
	return err == nil
}

// ---- AT-MEMPOOL-01 ----

func atMempool01(e *Env) Result {
	e.MempoolTxids = nil
	_, ids, err := accountIDList(e)
	if err != nil {
		return Fail("%v", err)
	}
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	a2Addr, err := p.Addr(e.CLI, A2, ChainExternal, 3)
	if err != nil {
		return Fail("A2 입금 주소 3번: %v", err)
	}
	minerAddr, err := e.CLI.WalletCall(WalletMiner, "getnewaddress")
	if err != nil {
		return Fail("채굴 지갑 새 주소: %v", err)
	}
	deposit, err := MinerSendToAddress(e.CLI, a2Addr, 2_000_000)
	if err != nil {
		return Fail("채굴 지갑에서 A2 입금 주소 3번으로 0.02 BTC 보내기: %v", err)
	}
	spend, _, err := p.SignerSend(e.CLI, minerAddr, 3_000_000, nil)
	if err != nil {
		return Fail("시험용 서명 지갑에서 채굴 지갑으로 0.03 BTC 보내기: %v", err)
	}
	e.MempoolTxids = []string{deposit, spend}
	var bad []string
	for _, t := range e.MempoolTxids {
		if !inMempool(e, t) {
			bad = append(bad, fmt.Sprintf("거래 %s가 멤풀에 없다", t))
		}
	}
	if err := e.WaitSync(ids); err != nil {
		bad = append(bad, fmt.Sprintf("W: %v", err))
		return failIf(bad)
	}
	for i, t := range e.MempoolTxids {
		bad = addBad(bad, checkTxState(e, ids, []string{"입금 거래", "지출 거래"}[i], t, nil, false))
	}
	bad = append(bad, c1c3At(e, "MEMPOOL", ids)...)
	return failIf(bad)
}

// ---- AT-MEMPOOL-02 ----

func atMempool02(e *Env) Result {
	if len(e.MempoolTxids) != 2 {
		return Fail("AT-MEMPOOL-01의 거래 ID가 없다(AT-MEMPOOL-01이 먼저 통과해야 한다)")
	}
	_, ids, err := accountIDList(e)
	if err != nil {
		return Fail("%v", err)
	}
	hashes, err := GenerateBlockHashes(e.CLI, 1)
	if err != nil || len(hashes) != 1 {
		return Fail("블록 만들기: %v", err)
	}
	h, txs, err := blockOf(e, hashes[0])
	if err != nil {
		return Fail("블록 읽기: %v", err)
	}
	var bad []string
	for _, t := range e.MempoolTxids {
		if !containsStr(txs, t) {
			bad = append(bad, fmt.Sprintf("거래 %s가 새 블록(높이 %d)에 들지 않았다", t, h))
		}
	}
	if err := e.WaitSync(ids); err != nil {
		bad = append(bad, fmt.Sprintf("W: %v", err))
		return failIf(bad)
	}
	for i, t := range e.MempoolTxids {
		hh := h
		bad = addBad(bad, checkTxState(e, ids, []string{"입금 거래", "지출 거래"}[i], t, &hh, false))
	}
	bad = append(bad, c1c3At(e, "MEMPOOL", ids)...)
	return failIf(bad)
}

// ---- AT-MEMPOOL-03 ----

func atMempool03(e *Env) Result {
	_, ids, err := accountIDList(e)
	if err != nil {
		return Fail("%v", err)
	}
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	t1, r := replaceableT1(e, p, ids)
	if r != nil {
		return *r
	}
	var bad []string
	if !inMempool(e, t1) {
		bad = append(bad, fmt.Sprintf("T1 %s가 멤풀에 없다", t1))
	}
	if err := e.WaitSync(ids); err != nil {
		bad = append(bad, fmt.Sprintf("첫 W: %v", err))
		return failIf(bad)
	}
	bad = addBad(bad, checkTxState(e, ids, "첫 W 뒤 T1", t1, nil, false))

	t2, err := bumpFee(e.CLI, t1)
	if err != nil {
		bad = append(bad, fmt.Sprintf("bumpfee: %v", err))
		return failIf(bad)
	}
	if !inMempool(e, t2) {
		bad = append(bad, fmt.Sprintf("T2 %s가 멤풀에 없다", t2))
	}
	if err := e.WaitSync(ids); err != nil {
		bad = append(bad, fmt.Sprintf("둘째 W: %v", err))
		return failIf(bad)
	}
	bad = addBad(bad, checkTxState(e, ids, "둘째 W 뒤 T2", t2, nil, false))
	bad = addBad(bad, checkTxState(e, ids, "둘째 W 뒤 T1", t1, nil, true))
	bad = append(bad, c1c3At(e, "MEMPOOL", ids)...)

	hashes, err := GenerateBlockHashes(e.CLI, 1)
	if err != nil || len(hashes) != 1 {
		bad = append(bad, fmt.Sprintf("블록 만들기: %v", err))
		return failIf(bad)
	}
	h, txs, err := blockOf(e, hashes[0])
	if err != nil {
		bad = append(bad, fmt.Sprintf("블록 읽기: %v", err))
		return failIf(bad)
	}
	if !containsStr(txs, t2) {
		bad = append(bad, fmt.Sprintf("T2 %s가 새 블록(높이 %d)에 들지 않았다", t2, h))
	}
	if err := e.WaitSync(ids); err != nil {
		bad = append(bad, fmt.Sprintf("셋째 W: %v", err))
		return failIf(bad)
	}
	bad = addBad(bad, checkTxState(e, ids, "셋째 W 뒤 T2", t2, &h, false))
	bad = append(bad, c1c3At(e, "MEMPOOL", ids)...)
	return failIf(bad)
}

// ---- AT-MEMPOOL-04 ----

func atMempool04(e *Env) Result {
	_, ids, err := accountIDList(e)
	if err != nil {
		return Fail("%v", err)
	}
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	t1, r := replaceableT1(e, p, ids)
	if r != nil {
		return *r
	}
	var bad []string
	if err := e.WaitSync(ids); err != nil {
		return Fail("첫 W: %v", err)
	}
	t2, err := bumpFee(e.CLI, t1)
	if err != nil {
		return Fail("bumpfee: %v", err)
	}
	if !inMempool(e, t2) {
		bad = append(bad, fmt.Sprintf("T2 %s가 멤풀에 없다", t2))
	}
	// W 없이 블록 하나를 만든다.
	hashes, err := GenerateBlockHashes(e.CLI, 1)
	if err != nil || len(hashes) != 1 {
		bad = append(bad, fmt.Sprintf("블록 만들기: %v", err))
		return failIf(bad)
	}
	h, txs, err := blockOf(e, hashes[0])
	if err != nil {
		bad = append(bad, fmt.Sprintf("블록 읽기: %v", err))
		return failIf(bad)
	}
	if !containsStr(txs, t2) {
		bad = append(bad, fmt.Sprintf("T2 %s가 새 블록(높이 %d)에 들지 않았다", t2, h))
	}
	if err := e.WaitSync(ids); err != nil {
		bad = append(bad, fmt.Sprintf("둘째 W: %v", err))
		return failIf(bad)
	}
	bad = addBad(bad, checkTxState(e, ids, "T2", t2, &h, false))
	bad = addBad(bad, checkTxState(e, ids, "T1", t1, nil, true))
	bad = append(bad, c1c3At(e, "MEMPOOL", ids)...)
	return failIf(bad)
}

// ---- AT-MEMPOOL-05 ----

func atMempool05(e *Env) Result {
	_, ids, err := accountIDList(e)
	if err != nil {
		return Fail("%v", err)
	}
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	minerAddr, err := e.CLI.WalletCall(WalletMiner, "getnewaddress")
	if err != nil {
		return Fail("채굴 지갑 새 주소: %v", err)
	}
	txid, _, err := p.SignerSend(e.CLI, minerAddr, 3_000_000, nil)
	if err != nil {
		return Fail("시험용 서명 지갑에서 채굴 지갑으로 0.03 BTC 보내기: %v", err)
	}
	hashes, err := GenerateBlockHashes(e.CLI, 1)
	if err != nil || len(hashes) != 1 {
		return Fail("블록 만들기: %v", err)
	}
	blockB := hashes[0]
	hB, txs, err := blockOf(e, blockB)
	if err != nil {
		return Fail("블록 B 읽기: %v", err)
	}
	if !containsStr(txs, txid) {
		return Fail("거래 %s가 블록 B(높이 %d)에 들지 않았다", txid, hB)
	}
	if err := e.WaitSync(ids); err != nil {
		return Fail("첫 W: %v", err)
	}
	if _, err := e.CLI.Call("invalidateblock", blockB); err != nil {
		return Fail("invalidateblock B: %v", err)
	}
	for i := 0; i < 2; i++ {
		addr, err := e.CLI.WalletCall(WalletMiner, "getnewaddress")
		if err != nil {
			return Fail("채굴 지갑 새 주소: %v", err)
		}
		if _, err := e.CLI.Call("generateblock", addr, "[]"); err != nil {
			return Fail("generateblock %d번째: %v", i+1, err)
		}
	}
	var bad []string
	if !inMempool(e, txid) {
		bad = append(bad, fmt.Sprintf("거래 %s가 invalidateblock 뒤 멤풀에 없다", txid))
	}
	if err := e.WaitSync(ids); err != nil {
		bad = append(bad, fmt.Sprintf("둘째 W: %v", err))
		return failIf(bad)
	}
	bad = addBad(bad, checkTxState(e, ids, "둘째 W 뒤 T", txid, nil, false))
	bad = append(bad, c1c3At(e, "MEMPOOL", ids)...)

	hashes, err = GenerateBlockHashes(e.CLI, 1)
	if err != nil || len(hashes) != 1 {
		bad = append(bad, fmt.Sprintf("마지막 블록 만들기: %v", err))
		return failIf(bad)
	}
	newH, txs, err := blockOf(e, hashes[0])
	if err != nil {
		bad = append(bad, fmt.Sprintf("마지막 블록 읽기: %v", err))
		return failIf(bad)
	}
	if !containsStr(txs, txid) {
		bad = append(bad, fmt.Sprintf("거래 %s가 마지막 블록(높이 %d)에 들지 않았다", txid, newH))
	}
	if err := e.WaitSync(ids); err != nil {
		bad = append(bad, fmt.Sprintf("셋째 W: %v", err))
		return failIf(bad)
	}
	bad = addBad(bad, checkTxState(e, ids, "셋째 W 뒤 T", txid, &newH, false))
	bad = append(bad, c1c3At(e, "MEMPOOL", ids)...)
	return failIf(bad)
}
