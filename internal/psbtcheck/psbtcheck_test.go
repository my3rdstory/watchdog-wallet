package psbtcheck

import (
	"errors"
	"strings"
	"testing"

	"watchdog-wallet/internal/corerpc"
)

const fp = "0f056943"

func derivs(path string) []corerpc.PSBTDeriv {
	return []corerpc.PSBTDeriv{{PubKey: "02aa", MasterFingerprint: fp, Path: path}}
}

// base는 입력 둘, 출력 둘(받는 쪽, 잔돈)의 일치하는 쌍을 만든다.
func base(nested bool) (*corerpc.DecodedPSBT, Expect) {
	exp := Expect{
		Fingerprint: "0F056943", AccountPath: "84h/1h/0h", Nested: nested, FeeSats: 142,
		Inputs: []Input{
			{TxID: "aa", Vout: 0, Sats: 60000000, Address: "addrA", Branch: 0, Idx: 4},
			{TxID: "bb", Vout: 2, Sats: 40000000, Address: "addrB", Branch: 1, Idx: 0},
		},
		Outputs: []Output{
			{N: 0, Address: "addrR", SPKHex: "0014AA", Sats: 30000000, Role: "recipient"},
			{N: 1, Address: "addrC", Sats: 69999858, Role: "change", Branch: 1, Idx: 7},
		},
	}
	rs := func() (bool, string) { return nested, "0014dd" }
	hr0, rh0 := rs()
	dec := &corerpc.DecodedPSBT{
		HasTx: true,
		Vin:   []corerpc.DecodedVin{{TxID: "aa", Vout: 0}, {TxID: "bb", Vout: 2}},
		Vout: []corerpc.DecodedVout{
			{N: 0, Sats: 30000000, Address: "addrR", SPKHex: "0014aa"},
			{N: 1, Sats: 69999858, Address: "addrC"},
		},
		Inputs: []corerpc.DecodedPSBTInput{
			{HasWitnessUTXO: true, WitnessSats: 60000000, WitnessScript: corerpc.PSBTScript{Address: "addrA"},
				Derivs: derivs("m/84h/1h/0h/0/4"), HasRedeemScript: hr0, RedeemScriptHex: rh0},
			{HasWitnessUTXO: true, WitnessSats: 40000000, WitnessScript: corerpc.PSBTScript{Address: "addrB"},
				Derivs: derivs("m/84'/1'/0'/1/0"), HasRedeemScript: hr0, RedeemScriptHex: rh0},
		},
		Outputs: []corerpc.DecodedPSBTOutput{
			{},
			{Derivs: derivs("m/84h/1h/0h/1/7"), HasRedeemScript: hr0, RedeemScriptHex: rh0},
		},
		HasFee: true, FeeSats: 142,
	}
	return dec, exp
}

func TestVerifyOK(t *testing.T) {
	for _, nested := range []bool{false, true} {
		dec, exp := base(nested)
		if err := VerifyUnsignedPSBT(dec, exp); err != nil {
			t.Fatalf("nested=%v: %v", nested, err)
		}
	}
	// 계정 경로를 '로 적어도, 지문을 소문자로 적어도 같다.
	dec, exp := base(false)
	exp.AccountPath = "84'/1'/0'"
	exp.Fingerprint = "0f056943"
	dec.Inputs[0].Derivs[0].MasterFingerprint = "0F056943"
	if err := VerifyUnsignedPSBT(dec, exp); err != nil {
		t.Fatal(err)
	}
	// own 출력은 redeem_script가 없어도 키 출처만 있으면 된다(PRD는 잔돈 출력에 redeem_script를 요구).
	dec, exp = base(true)
	exp.Outputs[0].Role, exp.Outputs[0].Branch, exp.Outputs[0].Idx = "own", 0, 2
	dec.Outputs[0].Derivs = derivs("m/84h/1h/0h/0/2")
	if err := VerifyUnsignedPSBT(dec, exp); err != nil {
		t.Fatal(err)
	}
}

// 받는 출력이 내 입금 주소라 코어가 키 출처(와 네스티드면 redeem_script)를 채워도 대조는 통과한다(6.7.4절 4단계).
func TestVerifyRecipientIsOwnDeposit(t *testing.T) {
	for _, nested := range []bool{false, true} {
		dec, exp := base(nested)
		dec.Outputs[0].Derivs = derivs("m/84h/1h/0h/0/9")
		dec.Outputs[0].HasRedeemScript = nested
		if nested {
			dec.Outputs[0].RedeemScriptHex = "0014dd"
		}
		if err := VerifyUnsignedPSBT(dec, exp); err != nil {
			t.Fatalf("nested=%v: %v", nested, err)
		}
	}
}

func TestVerifyMismatches(t *testing.T) {
	cases := []struct {
		name   string
		nested bool
		mut    func(*corerpc.DecodedPSBT, *Expect)
	}{
		{"지문", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.Inputs[1].Derivs[0].MasterFingerprint = "deadbeef" }},
		{"경로 번호", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.Inputs[0].Derivs[0].Path = "m/84h/1h/0h/0/5" }},
		{"경로 계정", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.Inputs[0].Derivs[0].Path = "m/84h/1h/1h/0/4" }},
		{"derivs 없음", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.Inputs[0].Derivs = nil }},
		{"잔돈 derivs 없음", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.Outputs[1].Derivs = nil }},
		{"잔돈 경로 틀림", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.Outputs[1].Derivs[0].Path = "m/84h/1h/0h/1/8" }},
		{"입력 redeem_script 없음", true, func(d *corerpc.DecodedPSBT, e *Expect) { d.Inputs[1].HasRedeemScript = false }},
		{"입력 redeem_script 빈 값", true, func(d *corerpc.DecodedPSBT, e *Expect) { d.Inputs[0].RedeemScriptHex = "" }},
		{"잔돈 redeem_script 없음", true, func(d *corerpc.DecodedPSBT, e *Expect) { d.Outputs[1].HasRedeemScript = false }},
		{"fee 다름", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.FeeSats = 143 }},
		{"fee 없음", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.HasFee = false }},
		{"입력 순서", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.Vin[0], d.Vin[1] = d.Vin[1], d.Vin[0] }},
		{"입력 수", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.Vin = d.Vin[:1]; d.Inputs = d.Inputs[:1] }},
		{"non_witness_utxo", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.Inputs[0].HasNonWitnessUTXO = true }},
		{"witness_utxo 없음", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.Inputs[0].HasWitnessUTXO = false }},
		{"witness_utxo 금액", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.Inputs[0].WitnessSats++ }},
		{"witness_utxo 주소", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.Inputs[0].WitnessScript.Address = "addrX" }},
		{"출력 순서", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.Vout[0], d.Vout[1] = d.Vout[1], d.Vout[0] }},
		{"출력 금액", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.Vout[0].Sats-- }},
		{"출력 주소", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.Vout[0].Address = "addrX" }},
		{"받는 출력 scriptPubKey", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.Vout[0].SPKHex = "0014bb" }},
		{"받는 출력 scriptPubKey 기대 없음", false, func(d *corerpc.DecodedPSBT, e *Expect) { e.Outputs[0].SPKHex = "" }},
		{"출력 수", false, func(d *corerpc.DecodedPSBT, e *Expect) { d.Vout = d.Vout[:1]; d.Outputs = d.Outputs[:1] }},
	}
	for _, c := range cases {
		dec, exp := base(c.nested)
		c.mut(dec, &exp)
		err := VerifyUnsignedPSBT(dec, exp)
		if !errors.Is(err, ErrMismatch) {
			t.Errorf("%s: 어긋나야 한다 (%v)", c.name, err)
		}
	}
	if err := VerifyUnsignedPSBT(nil, Expect{}); !errors.Is(err, ErrMismatch) {
		t.Fatal("nil은 어긋남이다")
	}
}

// PSBT 버전 2 꼴(최상위 tx 없음)이거나 psbt_version이 0이 아니면 가장 먼저 «PSBT 버전 0이 아니다»로 실패한다.
func TestVerifyRejectsNonV0(t *testing.T) {
	cases := map[string]func(*corerpc.DecodedPSBT){
		"tx 없음(버전 2)":          func(d *corerpc.DecodedPSBT) { d.HasTx = false; d.PSBTVersion = 2; d.Vin = nil; d.Vout = nil },
		"tx 없음, 버전 필드 없음":      func(d *corerpc.DecodedPSBT) { d.HasTx = false },
		"tx 있고 psbt_version 2": func(d *corerpc.DecodedPSBT) { d.PSBTVersion = 2 },
	}
	for name, mut := range cases {
		dec, exp := base(false)
		mut(dec)
		err := VerifyUnsignedPSBT(dec, exp)
		if !errors.Is(err, ErrMismatch) || !strings.Contains(err.Error(), "PSBT 버전 0이 아니다") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestErrorTextHasNoSecrets(t *testing.T) {
	dec, exp := base(false)
	dec.Vout[0].Address = "addrLEAK"
	dec.Vout[0].Sats = 123456789
	err := VerifyUnsignedPSBT(dec, exp)
	for _, s := range []string{"addrR", "addrLEAK", "123456789", "30000000", "aa", "bb"} {
		if err != nil && contains(err.Error(), s) {
			t.Fatalf("오류 문구에 %q가 있다: %v", s, err)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestScanRanges(t *testing.T) {
	cases := []struct {
		w0, w1, r0, r1 int
		refs           []Ref
	}{
		{20, 10, 20, 10, nil},
		{20, 10, 25, 10, []Ref{{0, 25}, {0, 3}}},
		{20, 10, 20, 12, []Ref{{1, 12}, {1, 2}}},
		{20, 10, 30, 40, []Ref{{0, 30}, {1, 40}, {0, 1}}},
		{20, 10, 20, 10, []Ref{{0, 20}, {1, 10}}},
	}
	for i, c := range cases {
		r0, r1 := ScanRanges(c.w0, c.w1, c.refs)
		if r0 != c.r0 || r1 != c.r1 {
			t.Errorf("%d: %d %d, 기대 %d %d", i, r0, r1, c.r0, c.r1)
		}
	}
}

// 미확인 앞 거래는 코어가 non_witness_utxo(앞 거래 전체)를 함께 넣는다. 앞 거래가 이 입력의 것이고
// 그 출력이 witness_utxo와 같으면 받아들이고, 하나라도 다르면 어긋남이다.
func TestVerifyNonWitnessUTXO(t *testing.T) {
	withPrev := func() (*corerpc.DecodedPSBT, Expect) {
		dec, exp := base(false)
		dec.Inputs[0].WitnessScript.Hex = "0014a1"
		dec.Inputs[0].HasNonWitnessUTXO = true
		dec.Inputs[0].NonWitnessTx = &corerpc.DecodedTx{TxID: "aa", Vout: []corerpc.DecodedVout{
			{N: 0, Sats: 60000000, Address: "addrA", SPKHex: "0014A1"},
			{N: 1, Sats: 5, Address: "addrZ", SPKHex: "0014ff"},
		}}
		return dec, exp
	}
	dec, exp := withPrev()
	if err := VerifyUnsignedPSBT(dec, exp); err != nil {
		t.Fatalf("맞는 앞 거래를 거부했다: %v", err)
	}
	for name, mut := range map[string]func(*corerpc.DecodedPSBT){
		"해석 못함":           func(d *corerpc.DecodedPSBT) { d.Inputs[0].NonWitnessTx = nil },
		"다른 거래":           func(d *corerpc.DecodedPSBT) { d.Inputs[0].NonWitnessTx.TxID = "cc" },
		"금액 다름":           func(d *corerpc.DecodedPSBT) { d.Inputs[0].NonWitnessTx.Vout[0].Sats++ },
		"scriptPubKey 다름": func(d *corerpc.DecodedPSBT) { d.Inputs[0].NonWitnessTx.Vout[0].SPKHex = "0014a2" },
		"주소 다름":           func(d *corerpc.DecodedPSBT) { d.Inputs[0].NonWitnessTx.Vout[0].Address = "addrX" },
		"출력 번호 없음":        func(d *corerpc.DecodedPSBT) { d.Inputs[0].NonWitnessTx.Vout = d.Inputs[0].NonWitnessTx.Vout[1:] },
		"spk 빈 값": func(d *corerpc.DecodedPSBT) {
			d.Inputs[0].NonWitnessTx.Vout[0].SPKHex = ""
			d.Inputs[0].WitnessScript.Hex = ""
		},
	} {
		dec, exp := withPrev()
		mut(dec)
		if err := VerifyUnsignedPSBT(dec, exp); !errors.Is(err, ErrMismatch) || !strings.Contains(err.Error(), "non_witness_utxo") {
			t.Errorf("%s: 어긋나야 한다 (%v)", name, err)
		}
	}
}
