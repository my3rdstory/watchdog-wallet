package corerpc

import (
	"context"
	"encoding/json"
	"errors"
)

// PSBTInput은 createpsbt의 입력 하나다.
type PSBTInput struct {
	TxID string
	Vout int
}

// PSBTOutput은 createpsbt의 출력 하나다. Sats는 정수 sats이고 코어에는 "정수부.소수8자리" 숫자로 나간다.
type PSBTOutput struct {
	Address string
	Sats    int64
}

// CreatePSBT는 `createpsbt <입력> <출력> 0 true 2 0`을 부른다(locktime 0, 교체 가능, 거래 버전 2, PSBT 버전 0).
// 코어 32.1의 기본값은 PSBT 버전 2(BIP370)이고 그 decodepsbt 응답에는 최상위 tx가 없다.
// 와치독 월렛은 PSBT 버전 0만 만들고 읽으므로 여섯째 인자 0을 꼭 넘긴다(PRD 6.7.4절 3단계).
// 출력 배열은 주어진 순서 그대로이고 객체마다 키가 하나다. 금액은 따옴표 없는 JSON 숫자 리터럴이다(PRD 6.1.1절).
func (c *Client) CreatePSBT(ctx context.Context, inputs []PSBTInput, outputs []PSBTOutput) (string, error) {
	if len(inputs) == 0 || len(outputs) == 0 {
		return "", errors.New("createpsbt: 입력과 출력이 있어야 한다")
	}
	type in struct {
		TxID string `json:"txid"`
		Vout int    `json:"vout"`
	}
	ins := make([]in, len(inputs))
	for i, v := range inputs {
		ins[i] = in{v.TxID, v.Vout}
	}
	outs := make([]map[string]json.Number, len(outputs))
	for i, o := range outputs {
		if o.Sats < 0 {
			return "", errors.New("createpsbt: 금액이 음수다")
		}
		outs[i] = map[string]json.Number{o.Address: json.Number(FormatBTC(o.Sats))}
	}
	var r string
	if err := c.Call(ctx, "createpsbt", []any{ins, outs, 0, true, 2, 0}, &r); err != nil {
		return "", err
	}
	return r, nil
}

// UTXOUpdatePSBT는 두 주소 체인 descriptor와 범위 끝(r0, r1)으로 `utxoupdatepsbt`를 부른다.
func (c *Client) UTXOUpdatePSBT(ctx context.Context, psbt, descExt string, r0 int, descInt string, r1 int) (string, error) {
	objs := []ScanObject{{Desc: descExt, Range: [2]int{0, r0}}, {Desc: descInt, Range: [2]int{0, r1}}}
	var r string
	if err := c.Call(ctx, "utxoupdatepsbt", []any{psbt, objs}, &r); err != nil {
		return "", err
	}
	return r, nil
}

// PSBTDeriv는 bip32_derivs 항목 하나다.
type PSBTDeriv struct {
	PubKey            string
	MasterFingerprint string
	Path              string
}

// PSBTScript는 scriptPubKey의 16진수와 주소다. 주소가 없으면 빈 문자열이다.
type PSBTScript struct {
	Hex     string
	Address string
}

// DecodedVin은 tx.vin 항목이다.
type DecodedVin struct {
	TxID     string
	Vout     int64
	Sequence int64
}

// DecodedVout은 tx.vout 항목이다. 금액은 sats다.
type DecodedVout struct {
	N       int64
	Sats    int64
	Address string
	SPKHex  string
}

// DecodedPSBTInput은 inputs 항목이다.
type DecodedPSBTInput struct {
	HasWitnessUTXO    bool
	WitnessSats       int64
	WitnessScript     PSBTScript
	HasNonWitnessUTXO bool
	NonWitnessTx      *DecodedTx // non_witness_utxo를 해석한 앞 거래. 없거나 해석하지 못하면 nil
	Derivs            []PSBTDeriv
	HasRedeemScript   bool
	RedeemScriptHex   string
}

// DecodedPSBTOutput은 outputs 항목이다.
type DecodedPSBTOutput struct {
	Derivs          []PSBTDeriv
	HasRedeemScript bool
	RedeemScriptHex string
}

// DecodedPSBT는 decodepsbt의 응답에서 쓰는 필드다. 금액은 모두 sats다.
type DecodedPSBT struct {
	Vin     []DecodedVin
	Vout    []DecodedVout
	Inputs  []DecodedPSBTInput
	Outputs []DecodedPSBTOutput
	HasFee  bool
	FeeSats int64
	// HasTx는 응답에 최상위 tx가 있는지다. PSBT 버전 0이면 있고 버전 2이면 없다.
	HasTx bool
	// TxVersion과 LockTime은 최상위 tx의 version과 locktime이다(6.7.8절 4단계의 대조용).
	TxVersion int64
	LockTime  int64
	// PSBTVersion은 응답의 psbt_version이다. 필드가 없으면 0이다.
	PSBTVersion int64
}

type rawDeriv struct {
	PubKey            string `json:"pubkey"`
	MasterFingerprint string `json:"master_fingerprint"`
	Path              string `json:"path"`
}

type rawScript struct {
	Hex     string `json:"hex"`
	Address string `json:"address"`
}

type rawTx struct {
	TxID     string      `json:"txid"`
	Version  json.Number `json:"version"`
	LockTime json.Number `json:"locktime"`
	Vin      []struct {
		TxID     string      `json:"txid"`
		Vout     json.Number `json:"vout"`
		Sequence json.Number `json:"sequence"`
	} `json:"vin"`
	Vout []struct {
		Value        json.Number `json:"value"`
		N            json.Number `json:"n"`
		ScriptPubKey rawScript   `json:"scriptPubKey"`
	} `json:"vout"`
}

type rawDecoded struct {
	PSBTVersion json.Number `json:"psbt_version"`
	Tx          *rawTx      `json:"tx"`
	Inputs      []struct {
		WitnessUTXO *struct {
			Amount       json.Number `json:"amount"`
			ScriptPubKey rawScript   `json:"scriptPubKey"`
		} `json:"witness_utxo"`
		NonWitnessUTXO json.RawMessage `json:"non_witness_utxo"`
		Derivs         []rawDeriv      `json:"bip32_derivs"`
		RedeemScript   *rawScript      `json:"redeem_script"`
	} `json:"inputs"`
	Outputs []struct {
		Derivs       []rawDeriv `json:"bip32_derivs"`
		RedeemScript *rawScript `json:"redeem_script"`
	} `json:"outputs"`
	Fee *json.Number `json:"fee"`
}

func convDerivs(in []rawDeriv) []PSBTDeriv {
	out := make([]PSBTDeriv, len(in))
	for i, d := range in {
		out[i] = PSBTDeriv{d.PubKey, d.MasterFingerprint, d.Path}
	}
	return out
}

func hasRaw(m json.RawMessage) bool {
	return len(m) > 0 && string(m) != "null"
}

// convTx는 tx 객체의 숫자를 정수로 바꾼다. version, locktime, sequence가 없으면 0이다.
func convTx(t *rawTx) (*DecodedTx, error) {
	num := func(n json.Number, what string) (int64, error) {
		if n == "" {
			return 0, nil
		}
		v, err := n.Int64()
		if err != nil {
			return 0, errors.New(what + " 꼴이 맞지 않는다")
		}
		return v, nil
	}
	out := &DecodedTx{TxID: t.TxID}
	var err error
	if out.Version, err = num(t.Version, "version"); err != nil {
		return nil, err
	}
	if out.LockTime, err = num(t.LockTime, "locktime"); err != nil {
		return nil, err
	}
	for _, v := range t.Vin {
		n, err := v.Vout.Int64()
		if err != nil {
			return nil, errors.New("vout 번호 꼴이 맞지 않는다")
		}
		seq, err := num(v.Sequence, "sequence")
		if err != nil {
			return nil, err
		}
		out.Vin = append(out.Vin, DecodedVin{TxID: v.TxID, Vout: n, Sequence: seq})
	}
	for _, v := range t.Vout {
		sats, err := ParseBTC(v.Value)
		if err != nil {
			return nil, err
		}
		n, err := v.N.Int64()
		if err != nil {
			return nil, errors.New("출력 번호 꼴이 맞지 않는다")
		}
		out.Vout = append(out.Vout, DecodedVout{N: n, Sats: sats, Address: v.ScriptPubKey.Address, SPKHex: v.ScriptPubKey.Hex})
	}
	return out, nil
}

// DecodedTx는 decoderawtransaction의 응답에서 쓰는 필드다. 금액은 sats다.
type DecodedTx struct {
	TxID     string
	Version  int64
	LockTime int64
	Vin      []DecodedVin
	Vout     []DecodedVout
}

// DecodeRawTransaction은 `decoderawtransaction <hex>`를 부른다. 오류 값에 hex를 넣지 않는다.
func (c *Client) DecodeRawTransaction(ctx context.Context, hex string) (*DecodedTx, error) {
	var raw rawTx
	if err := c.Call(ctx, "decoderawtransaction", []any{hex}, &raw); err != nil {
		return nil, err
	}
	tx, err := convTx(&raw)
	if err != nil {
		return nil, &Error{Method: "decoderawtransaction", Kind: KindBadResponse, Err: err}
	}
	if tx.TxID == "" {
		return nil, &Error{Method: "decoderawtransaction", Kind: KindBadResponse, Err: errors.New("txid가 없다")}
	}
	return tx, nil
}

// FinalizePSBT는 `finalizepsbt <base64> true`를 부른다. 오류 값에 PSBT와 hex를 넣지 않는다.
// complete가 거짓이면 hex는 비어 있을 수 있다.
func (c *Client) FinalizePSBT(ctx context.Context, psbtBase64 string) (hex string, complete bool, err error) {
	var r struct {
		Hex      string `json:"hex"`
		Complete *bool  `json:"complete"`
	}
	if err := c.Call(ctx, "finalizepsbt", []any{psbtBase64, true}, &r); err != nil {
		return "", false, err
	}
	if r.Complete == nil {
		return "", false, &Error{Method: "finalizepsbt", Kind: KindBadResponse, Err: errors.New("complete가 없다")}
	}
	if *r.Complete && r.Hex == "" {
		return "", false, &Error{Method: "finalizepsbt", Kind: KindBadResponse, Err: errors.New("hex가 없다")}
	}
	return r.Hex, *r.Complete, nil
}

// DecodePSBT는 decodepsbt를 부르고 금액을 정수 연산으로 sats로 바꾼다. 오류 값에 PSBT를 넣지 않는다.
func (c *Client) DecodePSBT(ctx context.Context, psbt string) (*DecodedPSBT, error) {
	var raw rawDecoded
	if err := c.Call(ctx, "decodepsbt", []any{psbt}, &raw); err != nil {
		return nil, err
	}
	bad := func(err error) error {
		return &Error{Method: "decodepsbt", Kind: KindBadResponse, Err: err}
	}
	d := &DecodedPSBT{HasTx: raw.Tx != nil}
	if raw.PSBTVersion != "" {
		v, err := raw.PSBTVersion.Int64()
		if err != nil {
			return nil, bad(errors.New("psbt_version 꼴이 맞지 않는다"))
		}
		d.PSBTVersion = v
	}
	if raw.Tx == nil {
		raw.Tx = &rawTx{}
	}
	tx, err := convTx(raw.Tx)
	if err != nil {
		return nil, bad(err)
	}
	d.Vin, d.Vout, d.TxVersion, d.LockTime = tx.Vin, tx.Vout, tx.Version, tx.LockTime
	for _, in := range raw.Inputs {
		x := DecodedPSBTInput{
			HasNonWitnessUTXO: hasRaw(in.NonWitnessUTXO),
			Derivs:            convDerivs(in.Derivs),
		}
		if x.HasNonWitnessUTXO {
			// 앞 거래 전체다(미확인 앞 거래는 코어가 멤풀에서 찾아 넣는다). 꼴이 틀리면 nil로 두어 대조에서 걸리게 한다.
			var prev rawTx
			if json.Unmarshal(in.NonWitnessUTXO, &prev) == nil {
				if t, err := convTx(&prev); err == nil {
					x.NonWitnessTx = t
				}
			}
		}
		if in.WitnessUTXO != nil {
			sats, err := ParseBTC(in.WitnessUTXO.Amount)
			if err != nil {
				return nil, bad(err)
			}
			x.HasWitnessUTXO = true
			x.WitnessSats = sats
			x.WitnessScript = PSBTScript{in.WitnessUTXO.ScriptPubKey.Hex, in.WitnessUTXO.ScriptPubKey.Address}
		}
		if in.RedeemScript != nil {
			x.HasRedeemScript = true
			x.RedeemScriptHex = in.RedeemScript.Hex
		}
		d.Inputs = append(d.Inputs, x)
	}
	for _, o := range raw.Outputs {
		x := DecodedPSBTOutput{Derivs: convDerivs(o.Derivs)}
		if o.RedeemScript != nil {
			x.HasRedeemScript = true
			x.RedeemScriptHex = o.RedeemScript.Hex
		}
		d.Outputs = append(d.Outputs, x)
	}
	if raw.Fee != nil {
		sats, err := ParseBTC(*raw.Fee)
		if err != nil {
			return nil, bad(err)
		}
		d.HasFee = true
		d.FeeSats = sats
	}
	return d, nil
}

// MempoolAccept는 testmempoolaccept 결과의 첫 항목이다. Vsize와 FeeSats는 Allowed일 때만 뜻이 있다.
type MempoolAccept struct {
	TxID         string
	Allowed      bool
	Vsize        int64
	FeeSats      int64
	RejectReason string
}

// TestMempoolAccept는 `testmempoolaccept ["<hex>"]`를 부른다. maxfeerate 인자는 넘기지 않는다(PRD 6.7.8절).
// 오류 값에 hex를 넣지 않는다.
func (c *Client) TestMempoolAccept(ctx context.Context, rawHex string) (*MempoolAccept, error) {
	var r []struct {
		TxID    string       `json:"txid"`
		Allowed *bool        `json:"allowed"`
		Vsize   *json.Number `json:"vsize_bip141"`
		Fees    *struct {
			Base json.Number `json:"base"`
		} `json:"fees"`
		RejectReason string `json:"reject-reason"`
	}
	if err := c.Call(ctx, "testmempoolaccept", []any{[]string{rawHex}}, &r); err != nil {
		return nil, err
	}
	bad := func(msg string) error {
		return &Error{Method: "testmempoolaccept", Kind: KindBadResponse, Err: errors.New(msg)}
	}
	if len(r) == 0 {
		return nil, bad("결과 배열이 비었다")
	}
	x := r[0]
	if x.Allowed == nil {
		return nil, bad("allowed가 없다")
	}
	out := &MempoolAccept{TxID: x.TxID, Allowed: *x.Allowed, RejectReason: x.RejectReason}
	if *x.Allowed {
		if x.Vsize == nil || x.Fees == nil {
			return nil, bad("vsize_bip141이나 fees가 없다")
		}
		v, err := x.Vsize.Int64()
		if err != nil {
			return nil, bad("vsize_bip141 꼴이 맞지 않는다")
		}
		fee, err := ParseBTC(x.Fees.Base)
		if err != nil {
			return nil, bad("fees.base 꼴이 맞지 않는다")
		}
		out.Vsize, out.FeeSats = v, fee
	}
	return out, nil
}

// SendRawTransaction은 `sendrawtransaction <hex>`를 부른다. maxfeerate와 maxburnamount 인자는 넘기지 않는다.
// 결과가 64자 16진수 문자열이 아니면 KindBadResponse다. 오류 값에 hex를 넣지 않는다.
func (c *Client) SendRawTransaction(ctx context.Context, rawHex string) (string, error) {
	var txid string
	if err := c.Call(ctx, "sendrawtransaction", []any{rawHex}, &txid); err != nil {
		return "", err
	}
	if len(txid) != 64 {
		return "", &Error{Method: "sendrawtransaction", Kind: KindBadResponse, Err: errors.New("거래 ID 꼴이 맞지 않는다")}
	}
	for i := 0; i < len(txid); i++ {
		ch := txid[i]
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f' || ch >= 'A' && ch <= 'F') {
			return "", &Error{Method: "sendrawtransaction", Kind: KindBadResponse, Err: errors.New("거래 ID 꼴이 맞지 않는다")}
		}
	}
	return txid, nil
}
