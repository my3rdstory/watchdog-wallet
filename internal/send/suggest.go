package send

import (
	"context"
	"encoding/json"

	"watchdog-wallet/internal/corerpc"
)

// ConfTarget은 estimatesmartfee에 넘기는 확인 블록 수다.
const ConfTarget = 3

// Suggestion은 전송 수수료율 제안이다(PRD 6.6.3절). RateX10이 nil이면 값이 없다.
type Suggestion struct {
	RateX10    *int64
	Source     string // estimatesmartfee, mempoolminfee, none
	MinFeeX10  *int64
	Message    string
	ConfTarget int
}

// SuggestFeeRate는 6.6.3절 1~3단계를 한다. 로그를 남기지 않는다.
func SuggestFeeRate(ctx context.Context, cl *corerpc.Client) Suggestion {
	s := Suggestion{ConfTarget: ConfTarget}
	est, estErr := cl.EstimateSmartFee(ctx, ConfTarget)
	minv, minErr := cl.GetMempoolMinFee(ctx)
	if minErr == nil {
		m := minv
		s.MinFeeX10 = &m
	}
	switch {
	case estErr == nil && est.HasRate:
		r := est.RateX10
		if minErr == nil && r < minv {
			r = minv
		}
		s.RateX10 = &r
		s.Source = "estimatesmartfee"
		s.Message = "노드의 추정값(약 3블록 안)"
	case minErr == nil:
		r := minv
		s.RateX10 = &r
		s.Source = "mempoolminfee"
		s.Message = "추정값이 없어 노드의 최소 수수료율을 채웠다. 필요하면 고친다"
	default:
		s.Source = "none"
		s.Message = "노드에서 수수료율을 받지 못했다. 직접 넣는다"
	}
	return s
}

func numOrNull(v *int64) any {
	if v == nil {
		return nil
	}
	return json.Number(FormatRate(*v))
}

// MarshalJSON은 /api/fee-rate 응답을 만든다. 값이 없으면 null이다.
func (s Suggestion) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		FeeRate    any    `json:"fee_rate_sat_vb"`
		Source     string `json:"source"`
		MinFee     any    `json:"mempoolminfee_sat_vb"`
		ConfTarget int    `json:"conf_target"`
		Message    string `json:"message"`
	}{numOrNull(s.RateX10), s.Source, numOrNull(s.MinFeeX10), s.ConfTarget, s.Message})
}

// RateString은 수수료율 칸에 미리 넣을 글자다. 값이 없으면 빈 문자열이다.
func (s Suggestion) RateString() string {
	if s.RateX10 == nil {
		return ""
	}
	return FormatRate(*s.RateX10)
}
