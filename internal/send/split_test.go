package send

import (
	"errors"
	"testing"
)

const (
	wpkh = "native_segwit"
	shw  = "nested_segwit"
)

// 손셈(수수료율 1 sat/vB = x10 10):
// wpkh 출력 n개: 11+68+31n = 79+31n. n=2 141, n=3 172, n=4 203, n=11 420, n=12 451
// sh(wpkh): 11+91+32n = 102+32n. n=2 166, n=3 198
func TestPlanSplitRest(t *testing.T) {
	// 3조각 × 10,000, 출력 4개 수수료 203. 나머지 = U - 30000 - 203.
	for _, c := range []struct {
		u       int64
		hasRest bool
		fee, v  int64
		lastOut int64
	}{
		{30203 + 546, true, 203, 203, 546},
		{30203 + 545, false, 30748 - 30000, 172, 0}, // 3단계: 출력 3개 수수료 172 <= 748
	} {
		p, err := PlanSplit(wpkh, c.u, 10000, 3, 10)
		if err != nil {
			t.Fatal(err)
		}
		if p.HasRest != c.hasRest || p.FeeSats != c.fee || p.VsizeEst != c.v || p.Count != 3 {
			t.Fatalf("%d: %+v", c.u, p)
		}
		if c.hasRest {
			if len(p.Outputs) != 4 || p.Outputs[3] != c.lastOut || p.Outputs[0] != 10000 {
				t.Fatalf("%+v", p.Outputs)
			}
		} else if len(p.Outputs) != 3 {
			t.Fatalf("%+v", p.Outputs)
		}
	}
}

func TestPlanSplitStep3Boundary(t *testing.T) {
	// 출력 3개 수수료 172. U = 30172면 남는 0 -> 통과, 30171이면 -1 -> 오류.
	p, err := PlanSplit(wpkh, 30172, 10000, 3, 10)
	if err != nil || p.HasRest || p.FeeSats != 172 || p.VsizeEst != 172 {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := PlanSplit(wpkh, 30171, 10000, 3, 10); !errors.Is(err, ErrSplitTooBig) {
		t.Fatal(err)
	}
	if _, err := PlanSplit(wpkh, 1, 10000, 3, 10); !errors.Is(err, ErrSplitTooBig) {
		t.Fatal(err)
	}
}

// count가 비었으면 n × unit + 출력 n개짜리 수수료 <= U인 가장 큰 n(100까지)이다(PRD 6.8.2절 1단계).
// 손셈(1 sat/vB): 출력 n개 수수료 79+31n. n=2 141, n=3 172, n=4 203.
func TestPlanSplitAuto(t *testing.T) {
	// 딱 맞는 n: U=30172 = 30000 + 172 -> 3조각. 나머지 음수, 3단계 남는 0, 수수료 172.
	p, err := PlanSplit(wpkh, 30172, 10000, 0, 10)
	if err != nil || p.Count != 3 || p.HasRest || p.FeeSats != 172 || p.VsizeEst != 172 {
		t.Fatalf("%+v %v", p, err)
	}
	// 1 sat 모자라면 n-1: U=30171 -> 2조각. 나머지 = 30171-20000-172 = 9999 >= 546.
	p, err = PlanSplit(wpkh, 30171, 10000, 0, 10)
	if err != nil || p.Count != 2 || !p.HasRest || len(p.Outputs) != 3 || p.Outputs[2] != 9999 || p.FeeSats != 172 {
		t.Fatalf("%+v %v", p, err)
	}
	// 예전 셈(출력 2개 수수료)이면 3조각이 되어 3단계에서 400이 나던 U=30141도 2조각이다.
	p, err = PlanSplit(wpkh, 30141, 10000, 0, 10)
	if err != nil || p.Count != 2 || p.Outputs[0] != 10000 {
		t.Fatalf("%+v %v", p, err)
	}
	// 하한: U=20141 = 20000 + 141 -> 2조각, 수수료 141. U=20140은 두 조각도 안 된다.
	p, err = PlanSplit(wpkh, 20141, 10000, 0, 10)
	if err != nil || p.Count != 2 || p.HasRest || p.FeeSats != 141 || p.VsizeEst != 141 {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := PlanSplit(wpkh, 20140, 10000, 0, 10); !errors.Is(err, ErrNoTwoPieces) {
		t.Fatal(err)
	}
	// 수수료보다 작은 UTXO도 패닉 없이 같은 오류
	if _, err := PlanSplit(wpkh, 100, 10000, 0, 10); !errors.Is(err, ErrNoTwoPieces) {
		t.Fatal(err)
	}
	// 100 상한 경계: 출력 100개 수수료 79+3100=3179. U=1,003,179면 100조각, 1 sat 모자라면 99조각.
	p, err = PlanSplit(wpkh, 1_003_179, 10000, 0, 10)
	if err != nil || p.Count != 100 || p.HasRest || p.FeeSats != 3179 {
		t.Fatalf("%+v %v", p, err)
	}
	p, err = PlanSplit(wpkh, 1_003_178, 10000, 0, 10)
	if err != nil || p.Count != 99 || !p.HasRest || p.FeeSats != 79+31*100 {
		t.Fatalf("%+v %v", p, err)
	}
	// 100 상한: U가 커도 100. 출력 101개 수수료 79+31*101=3210, 나머지 = U-1,000,000-3210
	p, err = PlanSplit(wpkh, 5_000_000, 10000, 0, 10)
	if err != nil || p.Count != 100 || !p.HasRest || len(p.Outputs) != 101 ||
		p.Outputs[100] != 5_000_000-1_000_000-3210 || p.FeeSats != 3210 || p.VsizeEst != 3210 {
		t.Fatalf("%+v %v", p, err)
	}
	// 비움으로 얻은 n은 3단계를 늘 통과한다: 여러 U와 수수료율에서 오류가 없다.
	for u := int64(20_000); u < 120_000; u += 37 {
		for _, rate := range []int64{10, 25, 333} {
			p, err := PlanSplit(wpkh, u, 10000, 0, rate)
			if errors.Is(err, ErrNoTwoPieces) {
				continue
			}
			if err != nil || p.Count < 2 {
				t.Fatalf("u=%d rate=%d: %+v %v", u, rate, p, err)
			}
		}
	}
}

func TestPlanSplitBadInput(t *testing.T) {
	if _, err := PlanSplit(wpkh, 1e6, 9999, 3, 10); !errors.Is(err, ErrBadUnit) {
		t.Fatal(err)
	}
	if _, err := PlanSplit(wpkh, 1e6, 10000, 3, 10); err != nil {
		t.Fatal(err)
	}
	for _, c := range []int{1, 101, -1} {
		if _, err := PlanSplit(wpkh, 1e9, 10000, c, 10); !errors.Is(err, ErrBadCount) {
			t.Fatal(c, err)
		}
	}
	if _, err := PlanSplit(wpkh, 1e9, 10000, 100, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := PlanSplit(wpkh, 1e9, 10000, 2, 10); err != nil {
		t.Fatal(err)
	}
	// 넘침: unit 상한, 그 위는 오류
	if _, err := PlanSplit(wpkh, MaxAmountSats, MaxAmountSats+1, 100, 10); !errors.Is(err, ErrBadUnit) {
		t.Fatal(err)
	}
	if _, err := PlanSplit(wpkh, MaxAmountSats, MaxAmountSats, 100, 10); !errors.Is(err, ErrSplitTooBig) {
		t.Fatal(err)
	}
	if _, err := PlanSplit("legacy", 1e6, 10000, 3, 10); !errors.Is(err, ErrUnsupportedAcc) {
		t.Fatal(err)
	}
	if _, err := PlanSplit(wpkh, 1e6, 10000, 3, 0); !errors.Is(err, ErrBadFeeRate) {
		t.Fatal(err)
	}
}

func TestPlanSplitScriptTypeAndRate(t *testing.T) {
	// sh(wpkh), 출력 4개: 102+128=230. 나머지 = 100000-30000-230
	p, err := PlanSplit(shw, 100000, 10000, 3, 10)
	if err != nil || p.VsizeEst != 230 || p.FeeSats != 230 || p.Outputs[3] != 69770 {
		t.Fatalf("%+v %v", p, err)
	}
	// wpkh 같은 조건: 203, 나머지 69797
	p, _ = PlanSplit(wpkh, 100000, 10000, 3, 10)
	if p.VsizeEst != 203 || p.Outputs[3] != 69797 {
		t.Fatalf("%+v", p)
	}
	// 수수료율 2.5(x10=25), 203 vB -> ceil(507.5)=508
	p, _ = PlanSplit(wpkh, 100000, 10000, 3, 25)
	if p.FeeSats != 508 || p.Outputs[3] != 100000-30000-508 {
		t.Fatalf("%+v", p)
	}
	// 합계 보존
	var s int64
	for _, o := range p.Outputs {
		s += o
	}
	if s+p.FeeSats != 100000 {
		t.Fatal(s)
	}
}

func TestPlanMerge(t *testing.T) {
	if _, err := PlanMerge(wpkh, []int64{50000}, 10); !errors.Is(err, ErrMergeTwoUTXOs) {
		t.Fatal(err)
	}
	if _, err := PlanMerge(wpkh, nil, 10); !errors.Is(err, ErrMergeTwoUTXOs) {
		t.Fatal(err)
	}
	// 2입력 1출력 wpkh: 11+136+31=178. 수수료 178.
	p, err := PlanMerge(wpkh, []int64{30000, 20000}, 10)
	if err != nil || p.VsizeEst != 178 || p.FeeSats != 178 || p.OutputSats != 50000-178 {
		t.Fatalf("%+v %v", p, err)
	}
	// sh(wpkh): 11+182+32=225
	p, err = PlanMerge(shw, []int64{30000, 20000}, 10)
	if err != nil || p.VsizeEst != 225 || p.OutputSats != 50000-225 {
		t.Fatalf("%+v %v", p, err)
	}
	// 546 경계: 합계 178+546=724면 출력 546, 723이면 545 -> 오류
	p, err = PlanMerge(wpkh, []int64{400, 324}, 10)
	if err != nil || p.OutputSats != 546 {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := PlanMerge(wpkh, []int64{400, 323}, 10); !errors.Is(err, ErrMergeBelowDust) {
		t.Fatal(err)
	}
	// 200개: 11+200*68+31=13642 vB. 200 x 100000
	in := make([]int64, 200)
	for i := range in {
		in[i] = 100000
	}
	p, err = PlanMerge(wpkh, in, 10)
	if err != nil || p.VsizeEst != 13642 || p.OutputSats != 20_000_000-13642 {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := PlanMerge(wpkh, append(in, 1), 10); !errors.Is(err, ErrTooManyInputs) {
		t.Fatal(err)
	}
	// 수수료율 2.5, 178 vB -> ceil(445)=445
	p, _ = PlanMerge(wpkh, []int64{30000, 20000}, 25)
	if p.FeeSats != 445 {
		t.Fatalf("%+v", p)
	}
	if _, err := PlanMerge("legacy", []int64{1, 2}, 10); !errors.Is(err, ErrUnsupportedAcc) {
		t.Fatal(err)
	}
}
