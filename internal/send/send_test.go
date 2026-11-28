package send

import (
	"errors"
	"fmt"
	"testing"
)

func TestParseFeeRate(t *testing.T) {
	ok := map[string]int64{"0.1": 1, "1000": 10000, "2": 20, "2.5": 25, "999.9": 9999, "10": 100}
	for in, want := range ok {
		got, err := ParseFeeRate(in)
		if err != nil || got != want {
			t.Errorf("%q: %d %v", in, got, err)
		}
	}
	for _, in := range []string{"0.05", "1000.1", "0", "2.50", "-1", "1e1", "", " 2", "2 ", "+2", ".5", "2.", "0.0", "1001", "99999"} {
		if _, err := ParseFeeRate(in); err == nil {
			t.Errorf("%q가 통과했다", in)
		}
	}
}

func TestFormatRate(t *testing.T) {
	for in, want := range map[int64]string{1: "0.1", 25: "2.5", 20: "2", 10000: "1000"} {
		if got := FormatRate(in); got != want {
			t.Errorf("%d: %s", in, got)
		}
	}
	if BelowMempoolMinMessage(1) != "노드의 최소 수수료율(0.1 sat/vB)보다 낮다" || !BelowMempoolMin(1, 2) || BelowMempoolMin(2, 2) {
		t.Error("최소 수수료율 도우미")
	}
}

func TestParseAmount(t *testing.T) {
	for in, want := range map[string]int64{"546": 546, "2100000000000000": MaxAmountSats} {
		if got, err := ParseAmount(in); err != nil || got != want {
			t.Errorf("%q: %d %v", in, got, err)
		}
	}
	for _, in := range []string{"545", "2100000000000001", "-546", " 546", "546.0", "1e3", "", "99999999999999999999"} {
		if _, err := ParseAmount(in); err == nil {
			t.Errorf("%q가 통과했다", in)
		}
	}
}

func TestVsizeFee(t *testing.T) {
	v, _ := Vsize("native_segwit", 1, []int{22, 22})
	if v != 11+68+31+31 {
		t.Fatal(v)
	}
	v, _ = Vsize("nested_segwit", 2, []int{23})
	if v != 11+182+32 {
		t.Fatal(v)
	}
	if _, err := Vsize("legacy", 1, nil); err == nil {
		t.Fatal("legacy")
	}
	if Fee(141, 10) != 141 || Fee(141, 25) != 353 || Fee(141, 1) != 15 {
		t.Fatal(Fee(141, 25), Fee(141, 1))
	}
}

func u(txid string, vout int, val, h int64) UTXO {
	return UTXO{Txid: txid, Vout: vout, Value: val, BlockHeight: h}
}

func base(us ...UTXO) Params {
	return Params{UTXOs: us, AmountSats: 50000, RateX10: 10, ScriptType: "native_segwit", ToSPKLen: 22}
}

func TestSelectAutoChange(t *testing.T) {
	r, err := Select(base(u("a", 0, 100000, 5)))
	if err != nil {
		t.Fatal(err)
	}
	// vsize = 11+68+31+31 = 141, fee 141
	if !r.HasChange || r.VsizeEstimate != 141 || r.FeeSats != 141 || r.ChangeSats != 100000-50000-141 || r.AmountSats != 50000 {
		t.Fatalf("%+v", r)
	}
}

func TestSelectAutoNoChange(t *testing.T) {
	// 합계-금액 = 300: 잔돈 있는 수수료 141이면 잔돈 159 < 546, 잔돈 없는 수수료 110 이하 -> 남는 금액을 수수료에 얹는다.
	r, err := Select(base(u("a", 0, 50300, 5)))
	if err != nil {
		t.Fatal(err)
	}
	if r.HasChange || r.ChangeSats != 0 || r.FeeSats != 300 || r.VsizeEstimate != 11+68+31 {
		t.Fatalf("%+v", r)
	}
	// 수수료 110 미만이면 모자란다.
	if _, err := Select(base(u("a", 0, 50109, 5))); !errors.Is(err, ErrInsufficient) {
		t.Fatal(err)
	}
}

func TestSelectAutoOrder(t *testing.T) {
	p := base(u("c", 0, 30000, 9), u("b", 1, 30000, 3), u("a", 0, 30000, 3), u("d", 0, 90000, 3), u("e", 0, 1000, 1))
	p.AmountSats = 60000
	r, err := Select(p)
	if err != nil {
		t.Fatal(err)
	}
	// 높이 1(e) 먼저, 높이 3은 금액 큰 순(d), 그다음 a:0, b:1
	got := ""
	for _, in := range r.Inputs {
		got += fmt.Sprintf("%s%d ", in.Txid, in.Vout)
	}
	if got != "e0 d0 " {
		t.Fatalf("%q", got)
	}
	p.AmountSats = 150000
	r, err = Select(p)
	if err != nil {
		t.Fatal(err)
	}
	got = ""
	for _, in := range r.Inputs {
		got += fmt.Sprintf("%s%d ", in.Txid, in.Vout)
	}
	if got != "e0 d0 a0 b1 " {
		t.Fatalf("%q", got)
	}
}

func TestSelectInsufficient(t *testing.T) {
	p := base(u("a", 0, 10000, 1), u("b", 0, 20000, 2))
	if _, err := Select(p); !errors.Is(err, ErrInsufficient) {
		t.Fatal(err)
	}
	if _, err := Select(base()); !errors.Is(err, ErrInsufficient) {
		t.Fatal(err)
	}
}

func TestSelectManual(t *testing.T) {
	p := base(u("z", 0, 40000, 9), u("y", 0, 40000, 1))
	p.Manual = true
	r, err := Select(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Inputs) != 2 || r.Inputs[0].Txid != "z" || !r.HasChange {
		t.Fatalf("%+v", r)
	}
	p.AmountSats = 90000
	if _, err := Select(p); !errors.Is(err, ErrInsufficient) {
		t.Fatal(err)
	}
}

func TestSelectSendMax(t *testing.T) {
	p := base(u("a", 0, 60000, 1), u("b", 0, 40000, 2))
	p.SendMax = true
	p.AmountSats = 0
	r, err := Select(p)
	if err != nil {
		t.Fatal(err)
	}
	// vsize 11+136+31 = 178
	if r.HasChange || r.FeeSats != 178 || r.AmountSats != 100000-178 || r.VsizeEstimate != 178 {
		t.Fatalf("%+v", r)
	}
	p = base(u("a", 0, 600, 1))
	p.SendMax = true
	if _, err := Select(p); !errors.Is(err, ErrInsufficient) {
		t.Fatal(err)
	}
	p = base(u("a", 0, 100000, 1), u("b", 0, 100000, 1))
	p.SendMax, p.Manual = true, true
	p.UTXOs = p.UTXOs[:1]
	if r, err := Select(p); err != nil || len(r.Inputs) != 1 {
		t.Fatal(err)
	}
}

func many(n int, val int64) []UTXO {
	var us []UTXO
	for i := 0; i < n; i++ {
		us = append(us, UTXO{Txid: fmt.Sprintf("t%04d", i), Value: val, BlockHeight: int64(i + 1)})
	}
	return us
}

func TestSelectTooMany(t *testing.T) {
	p := base(many(201, 1000)...)
	p.Manual = true
	if _, err := Select(p); !errors.Is(err, ErrTooManyInputs) {
		t.Fatal(err)
	}
	p.Manual, p.SendMax = false, true
	if _, err := Select(p); !errors.Is(err, ErrTooManyInputs) {
		t.Fatal(err)
	}
	// 자동: 201개째가 필요하다.
	p = base(many(250, 1000)...)
	p.SendMax = false
	p.AmountSats = 200000
	if _, err := Select(p); !errors.Is(err, ErrTooManyInputs) {
		t.Fatal(err)
	}
	// 200개로 끝난다.
	p.AmountSats = 150000
	if r, err := Select(p); err != nil || len(r.Inputs) > 200 {
		t.Fatal(err)
	}
}

func TestSelectNested(t *testing.T) {
	p := base(u("a", 0, 100000, 1))
	p.ScriptType = "nested_segwit"
	p.ToSPKLen = 23
	r, err := Select(p)
	if err != nil || r.VsizeEstimate != 11+91+32+32 {
		t.Fatalf("%+v %v", r, err)
	}
	p.ScriptType = "legacy"
	if _, err := Select(p); err == nil {
		t.Fatal("legacy")
	}
}
