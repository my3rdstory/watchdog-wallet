package main

import (
	"encoding/json"
	"fmt"
)

// ScenarioOutput은 7.4절 1의 출력 하나다.
type ScenarioOutput struct {
	Acct  int // A1, A2, A3
	Chain int
	Index int
	Addr  string
	Sats  int64
	Vout  int
}

// Scenario는 7.4절 시나리오 거래의 결과다.
type Scenario struct {
	Tx1, Tx2, Tx3, Tx5 string
	Block4             string // 4의 블록 해시
	Block5             string // 5 뒤에 만든 블록 해시
	Outputs1           []ScenarioOutput
	Spent5             UTXO // 5가 쓴 UTXO(Txid, Vout, ...)
}

type scenarioOut struct {
	acct, index int
	sats        int64
}

// 7.4절 1의 출력(입금 주소, 순서 그대로).
var scenario1 = []scenarioOut{
	{A1, 0, 100_000_000}, {A1, 1, 50_000_000}, {A1, 3, 20_000_000}, {A1, 4, 400_000},
	{A1, 5, 700_000}, {A1, 15, 25_000_000}, {A1, 995, 1_000_000}, {A1, 1500, 2_000_000},
	{A2, 0, 80_000_000}, {A2, 2, 30_000_000}, {A3, 0, 60_000_000},
}

const (
	scenario2Sats = 30_000_000
	scenario3Sats = 100_000
	scenario5Sats = 10_000_000
)

// RunScenario는 7.4절을 한 번 실행한다. 이미 있는지 보지 않고 매번 새로 보낸다.
func (e *Env) RunScenario() (*Scenario, error) {
	c := e.CLI
	p, err := e.Prep()
	if err != nil {
		return nil, err
	}
	if err := EnsureMinerBalance(c); err != nil {
		return nil, err
	}
	if err := ClearMempool(c); err != nil {
		return nil, err
	}
	s := &Scenario{}

	// 1
	var pays []Payment
	for _, o := range scenario1 {
		addr, err := p.Addr(c, o.acct, ChainExternal, o.index)
		if err != nil {
			return nil, err
		}
		pays = append(pays, Payment{addr, o.sats})
		s.Outputs1 = append(s.Outputs1, ScenarioOutput{Acct: o.acct, Chain: ChainExternal, Index: o.index, Addr: addr, Sats: o.sats})
	}
	if s.Tx1, err = MinerSendMany(c, pays); err != nil {
		return nil, fmt.Errorf("7.4절 1: %v", err)
	}
	if err := e.findVouts(s.Tx1, s.Outputs1); err != nil {
		return nil, err
	}

	// 2
	a3, err := p.Addr(c, A1, ChainExternal, 3)
	if err != nil {
		return nil, err
	}
	if s.Tx2, err = MinerSendToAddress(c, a3, scenario2Sats); err != nil {
		return nil, fmt.Errorf("7.4절 2: %v", err)
	}

	// 3
	list, err := p.Addrs(c, A1, ChainExternal, 40, 69)
	if err != nil {
		return nil, err
	}
	pays = nil
	for _, a := range list {
		pays = append(pays, Payment{a, scenario3Sats})
	}
	if s.Tx3, err = MinerSendMany(c, pays); err != nil {
		return nil, fmt.Errorf("7.4절 3: %v", err)
	}

	// 4
	h, err := GenerateBlockHashes(c, 1)
	if err != nil || len(h) != 1 {
		return nil, fmt.Errorf("7.4절 4: 블록을 만들지 못했다: %v", err)
	}
	s.Block4 = h[0]

	// 5
	dest, err := c.WalletCall(WalletMiner, "getnewaddress")
	if err != nil {
		return nil, err
	}
	txid, used, err := p.SignerSend(c, dest, scenario5Sats, nil)
	if err != nil {
		return nil, fmt.Errorf("7.4절 5: %v", err)
	}
	s.Tx5, s.Spent5 = txid, used
	h, err = GenerateBlockHashes(c, 1)
	if err != nil || len(h) != 1 {
		return nil, fmt.Errorf("7.4절 5: 블록을 만들지 못했다: %v", err)
	}
	s.Block5 = h[0]
	return s, nil
}

// findVouts는 miner의 gettransaction(verbose)의 decoded 출력에서 주소로 vout을 찾는다.
func (e *Env) findVouts(txid string, outs []ScenarioOutput) error {
	var g struct {
		Decoded struct {
			Vout []struct {
				N            int         `json:"n"`
				Value        json.Number `json:"value"`
				ScriptPubKey struct {
					Address string `json:"address"`
				} `json:"scriptPubKey"`
			} `json:"vout"`
		} `json:"decoded"`
	}
	if err := e.CLI.JSON(CallOpts{Wallet: WalletMiner}, &g, "gettransaction", txid, "true", "true"); err != nil {
		return err
	}
	for i := range outs {
		found := false
		for _, v := range g.Decoded.Vout {
			if v.ScriptPubKey.Address != outs[i].Addr {
				continue
			}
			sats, err := parseBTC(v.Value.String())
			if err != nil {
				return err
			}
			if sats != outs[i].Sats {
				return fmt.Errorf("%s의 vout %d 금액 %d sats, %d를 기대함", txid, v.N, sats, outs[i].Sats)
			}
			outs[i].Vout = v.N
			found = true
			break
		}
		if !found {
			return fmt.Errorf("%s에서 주소 %s의 출력을 찾지 못했다", txid, outs[i].Addr)
		}
	}
	return nil
}
