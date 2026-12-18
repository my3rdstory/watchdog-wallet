package corerpc

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func rawServer(t *testing.T, resp *string, raw *string) *Client {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		*raw = string(b)
		w.Write([]byte(*resp))
	}, "u", "p")
	return c
}

func TestCreatePSBTBody(t *testing.T) {
	var resp, raw string
	c := rawServer(t, &resp, &raw)
	resp = `{"result":"cHNidP8B","error":null,"id":1}`
	got, err := c.CreatePSBT(context.Background(),
		[]PSBTInput{{"aa", 0}, {"bb", 3}},
		[]PSBTOutput{{"bcrt1qrecipient", 30000000}, {"bcrt1qchange", 100000000}, {"bcrt1qother", 546}})
	if err != nil || got != "cHNidP8B" {
		t.Fatalf("%q %v", got, err)
	}
	want := `"params":[[{"txid":"aa","vout":0},{"txid":"bb","vout":3}],` +
		`[{"bcrt1qrecipient":0.30000000},{"bcrt1qchange":1.00000000},{"bcrt1qother":0.00000546}],0,true,2,0]`
	if !strings.Contains(raw, `"method":"createpsbt"`) || !strings.Contains(raw, want) {
		t.Fatalf("본문 %s", raw)
	}
	var req struct {
		Params []json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatal(err)
	}
	if len(req.Params) != 6 || string(req.Params[2]) != "0" || string(req.Params[3]) != "true" ||
		string(req.Params[4]) != "2" || string(req.Params[5]) != "0" {
		t.Fatalf("params가 [입력, 출력, 0, true, 2, 0]이 아니다: %s", raw)
	}
	if _, err := c.CreatePSBT(context.Background(), nil, []PSBTOutput{{"a", 1}}); err == nil {
		t.Fatal("입력이 없으면 오류여야 한다")
	}
}

func TestUTXOUpdatePSBTBody(t *testing.T) {
	var resp, raw string
	c := rawServer(t, &resp, &raw)
	resp = `{"result":"cHNidP8C","error":null,"id":1}`
	got, err := c.UTXOUpdatePSBT(context.Background(), "cHNidP8B", "wpkh(ext)", 5, "wpkh(int)", 2)
	if err != nil || got != "cHNidP8C" {
		t.Fatalf("%q %v", got, err)
	}
	want := `"params":["cHNidP8B",[{"desc":"wpkh(ext)","range":[0,5]},{"desc":"wpkh(int)","range":[0,2]}]]`
	if !strings.Contains(raw, `"method":"utxoupdatepsbt"`) || !strings.Contains(raw, want) {
		t.Fatalf("본문 %s", raw)
	}
}

const decodedFixture = `{"result":{
 "tx":{"txid":"t0","vin":[{"txid":"aa","vout":1,"sequence":4294967293}],
  "vout":[{"value":0.29999999,"n":0,"scriptPubKey":{"hex":"0014aa","address":"bcrt1qrecipient"}},
          {"value":0.69999859,"n":1,"scriptPubKey":{"hex":"0014bb","address":"bcrt1qchange"}}]},
 "inputs":[{"witness_utxo":{"amount":1.00000000,"scriptPubKey":{"hex":"0014cc","address":"bcrt1qinput"}},
  "bip32_derivs":[{"pubkey":"02aa","master_fingerprint":"0f056943","path":"m/84h/1h/0h/0/4"}]}],
 "outputs":[{},{"bip32_derivs":[{"pubkey":"03bb","master_fingerprint":"0f056943","path":"m/84'/1'/0'/1/2"}],
  "redeem_script":{"asm":"0 aa","hex":"0014dd","type":"witness_v0_keyhash"}}],
 "fee":0.00000142},"error":null,"id":1}`

func TestDecodePSBT(t *testing.T) {
	var resp, raw string
	c := rawServer(t, &resp, &raw)
	resp = decodedFixture
	d, err := c.DecodePSBT(context.Background(), "cHNidP8B")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(raw, `"method":"decodepsbt"`) || !strings.Contains(raw, `"params":["cHNidP8B"]`) {
		t.Fatalf("본문 %s", raw)
	}
	if len(d.Vin) != 1 || d.Vin[0].TxID != "aa" || d.Vin[0].Vout != 1 {
		t.Fatalf("vin %+v", d.Vin)
	}
	if len(d.Vout) != 2 || d.Vout[0].Sats != 29999999 || d.Vout[1].Sats != 69999859 || d.Vout[1].N != 1 || d.Vout[1].Address != "bcrt1qchange" ||
		d.Vout[0].SPKHex != "0014aa" || d.Vout[1].SPKHex != "0014bb" {
		t.Fatalf("vout %+v", d.Vout)
	}
	in := d.Inputs[0]
	if !in.HasWitnessUTXO || in.WitnessSats != 100000000 || in.WitnessScript.Address != "bcrt1qinput" || in.WitnessScript.Hex != "0014cc" ||
		in.HasNonWitnessUTXO || in.HasRedeemScript || len(in.Derivs) != 1 || in.Derivs[0].Path != "m/84h/1h/0h/0/4" {
		t.Fatalf("input %+v", in)
	}
	if len(d.Outputs) != 2 || len(d.Outputs[0].Derivs) != 0 || d.Outputs[0].HasRedeemScript ||
		!d.Outputs[1].HasRedeemScript || d.Outputs[1].RedeemScriptHex != "0014dd" || d.Outputs[1].Derivs[0].MasterFingerprint != "0f056943" {
		t.Fatalf("outputs %+v", d.Outputs)
	}
	if !d.HasFee || d.FeeSats != 142 {
		t.Fatalf("fee %v %d", d.HasFee, d.FeeSats)
	}
	if !d.HasTx || d.PSBTVersion != 0 {
		t.Fatalf("버전 0 꼴: HasTx=%v psbt_version=%d", d.HasTx, d.PSBTVersion)
	}
}

// 코어 32.1의 PSBT 버전 2 응답에는 최상위 tx가 없다.
func TestDecodePSBTVersion2Shape(t *testing.T) {
	var resp, raw string
	c := rawServer(t, &resp, &raw)
	resp = `{"result":{"psbt_version":2,"tx_version":2,"fallback_locktime":0,"input_count":1,"output_count":1,
 "inputs":[{"previous_txid":"aa","previous_vout":1,"sequence":4294967293}],
 "outputs":[{"amount":0.29999999,"script":{"hex":"0014aa"}}],"fee":0.00000142},"error":null,"id":1}`
	d, err := c.DecodePSBT(context.Background(), "p")
	if err != nil {
		t.Fatal(err)
	}
	if d.HasTx || d.PSBTVersion != 2 || len(d.Vin) != 0 || len(d.Vout) != 0 {
		t.Fatalf("버전 2 꼴: %+v", d)
	}
}

func TestDecodePSBTEdgeCases(t *testing.T) {
	var resp, raw string
	c := rawServer(t, &resp, &raw)
	// fee가 없고 non_witness_utxo가 있는 경우.
	resp = `{"result":{"tx":{"vin":[],"vout":[]},"inputs":[{"non_witness_utxo":{"txid":"x"}}],"outputs":[]},"error":null,"id":1}`
	d, err := c.DecodePSBT(context.Background(), "p")
	if err != nil || d.HasFee || !d.Inputs[0].HasNonWitnessUTXO || d.Inputs[0].HasWitnessUTXO {
		t.Fatalf("%+v %v", d, err)
	}
	if tx := d.Inputs[0].NonWitnessTx; tx == nil || tx.TxID != "x" || len(tx.Vout) != 0 {
		t.Fatalf("앞 거래 해석: %+v", tx)
	}
	// 앞 거래의 출력도 sats로 읽는다.
	resp = `{"result":{"tx":{"vin":[],"vout":[]},"inputs":[{"non_witness_utxo":{"txid":"y","vout":[{"value":0.0005,"n":1,"scriptPubKey":{"hex":"0014ab","address":"tb1q"}}]}}],"outputs":[]},"error":null,"id":1}`
	d, err = c.DecodePSBT(context.Background(), "p")
	if err != nil || d.Inputs[0].NonWitnessTx == nil || d.Inputs[0].NonWitnessTx.Vout[0].Sats != 50000 || d.Inputs[0].NonWitnessTx.Vout[0].N != 1 ||
		d.Inputs[0].NonWitnessTx.Vout[0].SPKHex != "0014ab" {
		t.Fatalf("앞 거래 출력: %+v %v", d.Inputs[0].NonWitnessTx, err)
	}
	// 꼴이 틀린 앞 거래는 nil로 두어 대조에서 걸리게 한다.
	resp = `{"result":{"tx":{"vin":[],"vout":[]},"inputs":[{"non_witness_utxo":"bad"}],"outputs":[]},"error":null,"id":1}`
	d, err = c.DecodePSBT(context.Background(), "p")
	if err != nil || !d.Inputs[0].HasNonWitnessUTXO || d.Inputs[0].NonWitnessTx != nil {
		t.Fatalf("꼴 틀림: %+v %v", d, err)
	}
	// 소수점 아래 9자리는 오류이고 PSBT가 오류 문구에 들어가지 않는다.
	resp = `{"result":{"tx":{"vin":[],"vout":[]},"inputs":[],"outputs":[],"fee":0.123456789},"error":null,"id":1}`
	_, err = c.DecodePSBT(context.Background(), "SECRETPSBT")
	if err == nil || strings.Contains(err.Error(), "SECRETPSBT") {
		t.Fatalf("오류 %v", err)
	}
}
