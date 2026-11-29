package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPsbtNormPath(t *testing.T) {
	if g := atPsbtNormPath("m/84'/1'/0'/0/3"); g != "m/84h/1h/0h/0/3" {
		t.Error(g)
	}
	if atPsbtNormPath("M/84h") == atPsbtNormPath("m/84h") {
		t.Error("대소문자 차이를 같게 봤다")
	}
}

func TestPsbtPSBTString(t *testing.T) {
	for _, bad := range []string{``, `null`, `""`, `5`} {
		if _, err := atPsbtPSBTString(json.RawMessage(bad)); err == nil {
			t.Errorf("%q를 받아들였다", bad)
		}
	}
	if s, err := atPsbtPSBTString(json.RawMessage(`"cHNidP8B"`)); err != nil || s != "cHNidP8B" {
		t.Error(s, err)
	}
}

const (
	atPsbtFp = "aabbccdd"
	atPsbtTo = "bcrt1recv"
)

func atPsbtFixture() (*atPsbtDec, *atPsbtDraft, map[string]int64) {
	var dec atPsbtDec
	err := DecodeJSON(`{"tx":{"vin":[{"txid":"aa","vout":1},{"txid":"bb","vout":0}],
"vout":[{"value":0.12345678,"n":0,"scriptPubKey":{"address":"bcrt1recv"}},{"value":0.87654000,"n":1,"scriptPubKey":{"address":"bcrt1chg"}}]},
"inputs":[{"witness_utxo":{"amount":1.0},"bip32_derivs":[{"pubkey":"x","master_fingerprint":"aabbccdd","path":"m/49'/1'/0'/0/0"}],"redeem_script":{"hex":"0014ab"}},
{"witness_utxo":{"amount":0.00000001},"bip32_derivs":[{"pubkey":"x","master_fingerprint":"aabbccdd","path":"m/49h/1h/0h/0/2"}],"redeem_script":{"hex":"0014ac"}}],
"outputs":[{},{"bip32_derivs":[{"pubkey":"x","master_fingerprint":"aabbccdd","path":"m/49h/1h/0h/1/7"}]}],
"fee":0.00000323}`, &dec)
	if err != nil {
		panic(err)
	}
	var d atPsbtDraft
	if err := json.Unmarshal([]byte(`{"inputs":[{"txid":"aa","vout":1,"value_sats":100000000,"branch":0,"index":0},{"txid":"bb","vout":0,"value_sats":1,"branch":0,"index":2}],
"outputs":[{"n":0,"address":"bcrt1recv","value_sats":12345678,"role":"recipient","branch":null,"index":null},{"n":1,"address":"bcrt1chg","value_sats":87654000,"role":"change","branch":1,"index":7}],
"fee_sats":323}`), &d); err != nil {
		panic(err)
	}
	return &dec, &d, map[string]int64{"aa:1": 100000000, "bb:0": 1}
}

func TestPsbtJudgeOK(t *testing.T) {
	dec, d, u := atPsbtFixture()
	if err := atPsbtJudge(dec, d, u, atPsbtTo, atPsbtFp, "49'/1'/0'", "49h/1h/0h", true); err != nil {
		t.Fatal(err)
	}
	if err := atPsbtCompareOutputs(dec, d); err != nil {
		t.Fatal(err)
	}
}

func TestPsbtJudgeFail(t *testing.T) {
	cases := map[string]func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64){
		"금액":    func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) { u["bb:0"] = 2 },
		"초안 금액": func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) { d.Inputs[0].Value++ },
		"입력 수":  func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) { d.Inputs = d.Inputs[:1] },
		"입력 집합": func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) { dec.Tx.Vin[0].Vout = 9 },
		"경로": func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) {
			dec.Inputs[0].Derivs[0].Path = "m/49h/1h/0h/0/1"
		},
		"지문":        func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) { dec.Inputs[1].Derivs[0].FP = "00000000" },
		"derivs 없음": func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) { dec.Inputs[1].Derivs = nil },
		"redeem 없음": func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) { dec.Inputs[0].Redeem = nil },
		"redeem 빈 hex": func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) {
			dec.Inputs[0].Redeem = json.RawMessage(`{"hex":""}`)
		},
		"잔돈 경로":     func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) { *d.Outputs[1].Index = 8 },
		"잔돈 갈래":     func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) { *d.Outputs[1].Branch = 0 },
		"잔돈 derivs": func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) { dec.Outputs[1].Derivs = nil },
		"받는 출력 derivs": func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) {
			dec.Outputs[0].Derivs = json.RawMessage(`[{"pubkey":"x","master_fingerprint":"aabbccdd","path":"m/0"}]`)
		},
		"fee 없음":   func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) { dec.Fee = nil },
		"fee 다름":   func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) { *d.Fee = 324 },
		"모르는 role": func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) { d.Outputs[0].Role = "own" },
		"초안 출력 누락": func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) { d.Outputs = d.Outputs[:1] },
		"n 중복": func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) {
			n := int64(0)
			d.Outputs[1].N = &n
		},
		"받는 주소가 to가 아님": func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) { dec.Tx.Vout[0].SPK.Address = "bcrt1other" },
		"받는 출력 n 바뀜": func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) {
			a, b := int64(1), int64(0)
			d.Outputs[0].N, d.Outputs[1].N = &a, &b
		},
		"잔돈 없음": func(dec *atPsbtDec, d *atPsbtDraft, u map[string]int64) {
			d.Outputs[1].Role = "recipient"
			dec.Outputs[1].Derivs = nil
		},
	}
	for name, mut := range cases {
		dec, d, u := atPsbtFixture()
		mut(dec, d, u)
		if err := atPsbtJudge(dec, d, u, atPsbtTo, atPsbtFp, "49'/1'/0'", "49h/1h/0h", true); err == nil {
			t.Errorf("%s: 통과했다", name)
		}
	}
	dec, d, u := atPsbtFixture()
	if err := atPsbtJudge(dec, d, u, atPsbtTo, atPsbtFp, "84h/1h/0h", "49h/1h/0h", true); err == nil {
		t.Error("account_path 접두가 달라도 통과했다")
	}
}

func TestPsbtCompareOutputs(t *testing.T) {
	dec, d, _ := atPsbtFixture()
	d.Outputs[0].Value++
	if err := atPsbtCompareOutputs(dec, d); err == nil {
		t.Error("금액 차이를 놓쳤다")
	}
	dec, d, _ = atPsbtFixture()
	d.Outputs = d.Outputs[:1]
	if err := atPsbtCompareOutputs(dec, d); err == nil {
		t.Error("개수 차이를 놓쳤다")
	}
	dec, d, _ = atPsbtFixture()
	d.Outputs[0].Address = "x"
	if err := atPsbtCompareOutputs(dec, d); err == nil {
		t.Error("주소 차이를 놓쳤다")
	}
	dec, d, _ = atPsbtFixture()
	d.Outputs[0], d.Outputs[1] = d.Outputs[1], d.Outputs[0]
	if err := atPsbtCompareOutputs(dec, d); err != nil {
		t.Error("순서만 다른데 실패", err)
	}
}

func TestPsbtScrub(t *testing.T) {
	psbt := "cHNidP8B" + strings.Repeat("A", 300)
	got := atPsbtScrub("fail: "+psbt+" tail "+psbt[:100], psbt)
	if strings.Contains(got, "AAAAAAAAAA") {
		t.Errorf("PSBT 조각이 남았다: %s", got)
	}
}
