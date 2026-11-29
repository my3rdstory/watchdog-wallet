package send

import "errors"

// UTXO 나누기와 합치기의 순수 계산이다(PRD 6.8.2, 6.8.3절). 모든 셈은 int64 정수다.

const (
	MinUnitSats int64 = 10_000
	MinSplit          = 2
	MaxSplit          = 100
	MinMerge          = 2
)

var (
	ErrSplitOneUTXO   = errors.New("나누기는 UTXO 하나만 고른다")
	ErrMergeTwoUTXOs  = errors.New("합치기는 UTXO를 둘 이상 고른다")
	ErrBadUnit        = errors.New("조각 금액은 10,000 sats 이상 2,100,000,000,000,000 sats 이하의 정수여야 한다")
	ErrBadCount       = errors.New("조각 수는 2 이상 100 이하여야 한다")
	ErrNoTwoPieces    = errors.New("이 UTXO로는 두 조각도 만들 수 없다")
	ErrSplitTooBig    = errors.New("조각 금액과 수가 UTXO 금액보다 크다")
	ErrMergeBelowDust = errors.New("합친 금액에서 수수료를 빼면 546 sats보다 작다")
)

// SplitPlan은 나누기 계획이다. Outputs는 조각 Count개의 unit_sats와, 있으면 마지막에 나머지다.
type SplitPlan struct {
	Count    int
	Outputs  []int64
	HasRest  bool
	FeeSats  int64
	VsizeEst int64
}

// MergePlan은 합치기 계획이다. 출력은 하나다.
type MergePlan struct {
	OutputSats int64
	FeeSats    int64
	VsizeEst   int64
}

func feeFor(scriptType string, nIn, nOut int, rateX10 int64) (vsize, fee int64, err error) {
	spk, err := ChangeSPKLen(scriptType)
	if err != nil {
		return 0, 0, err
	}
	lens := make([]int, nOut)
	for i := range lens {
		lens[i] = spk
	}
	vsize, err = Vsize(scriptType, nIn, lens)
	if err != nil {
		return 0, 0, err
	}
	return vsize, Fee(vsize, rateX10), nil
}

// PlanSplit은 UTXO 하나를 나누는 계획이다. count가 0이면 «비었음»이고 가능한 최대를 쓴다.
// 입력은 1개, 출력은 모두 그 계정의 입금 주소 종류다.
func PlanSplit(scriptType string, utxoSats, unitSats int64, count int, rateX10 int64) (*SplitPlan, error) {
	if _, err := ChangeSPKLen(scriptType); err != nil {
		return nil, err
	}
	if rateX10 < MinRateX10 || rateX10 > MaxRateX10 {
		return nil, ErrBadFeeRate
	}
	if unitSats < MinUnitSats || unitSats > MaxAmountSats {
		return nil, ErrBadUnit
	}
	if count != 0 && (count < MinSplit || count > MaxSplit) {
		return nil, ErrBadCount
	}
	if count == 0 {
		// n × unit_sats + 출력 n개짜리 수수료 ≤ UTXO 금액을 만족하는 가장 큰 n을 100까지에서 쓴다(PRD 6.8.2절 1단계).
		// 수수료는 n에 따라 늘기만 하므로 위에서부터 처음 맞는 n이 가장 크다. n × unit_sats는 100 × 2.1e15라 넘치지 않는다.
		for n := int64(MaxSplit); n >= MinSplit; n-- {
			_, feeN, err := feeFor(scriptType, 1, int(n), rateX10)
			if err != nil {
				return nil, err
			}
			if n*unitSats+feeN <= utxoSats {
				count = int(n)
				break
			}
		}
		if count == 0 {
			return nil, ErrNoTwoPieces
		}
	}
	pieces := int64(count) * unitSats // count <= 100, unit <= 2.1e15라 넘치지 않는다
	vRest, feeRest, err := feeFor(scriptType, 1, count+1, rateX10)
	if err != nil {
		return nil, err
	}
	out := make([]int64, 0, count+1)
	for i := 0; i < count; i++ {
		out = append(out, unitSats)
	}
	if rest := utxoSats - pieces - feeRest; rest >= DustSats {
		return &SplitPlan{Count: count, Outputs: append(out, rest), HasRest: true,
			FeeSats: feeRest, VsizeEst: vRest}, nil
	}
	vNo, feeNo, err := feeFor(scriptType, 1, count, rateX10)
	if err != nil {
		return nil, err
	}
	if utxoSats-pieces-feeNo < 0 {
		return nil, ErrSplitTooBig
	}
	return &SplitPlan{Count: count, Outputs: out, FeeSats: utxoSats - pieces, VsizeEst: vNo}, nil
}

// PlanMerge는 고른 UTXO들을 출력 하나로 합치는 계획이다.
func PlanMerge(scriptType string, utxoSats []int64, rateX10 int64) (*MergePlan, error) {
	if _, err := ChangeSPKLen(scriptType); err != nil {
		return nil, err
	}
	if rateX10 < MinRateX10 || rateX10 > MaxRateX10 {
		return nil, ErrBadFeeRate
	}
	if len(utxoSats) < MinMerge {
		return nil, ErrMergeTwoUTXOs
	}
	if len(utxoSats) > MaxInputs {
		return nil, ErrTooManyInputs
	}
	var total int64
	for _, v := range utxoSats {
		total += v
	}
	v, fee, err := feeFor(scriptType, len(utxoSats), 1, rateX10)
	if err != nil {
		return nil, err
	}
	out := total - fee
	if out < DustSats {
		return nil, ErrMergeBelowDust
	}
	return &MergePlan{OutputSats: out, FeeSats: fee, VsizeEst: v}, nil
}
