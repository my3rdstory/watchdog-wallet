// Package send는 전송 화면의 순수 계산을 모은다(PRD 6.6.3, 6.6.4, 6.7.1, 6.7.3절).
// DB와 HTTP는 다루지 않는다. 모든 셈은 int64 정수다.
package send

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const (
	DustSats      int64 = 546
	MaxAmountSats int64 = 2_100_000_000_000_000
	MaxInputs           = 200
	MinRateX10    int64 = 1     // 0.1 sat/vB
	MaxRateX10    int64 = 10000 // 1,000 sat/vB
)

var (
	ErrInsufficient   = errors.New("쓸 수 있는 잔액이 모자란다")
	ErrTooManyInputs  = errors.New("입력이 200개를 넘는다. 먼저 UTXO 합치기로 줄인다")
	ErrBadAmount      = errors.New("금액은 546 sats 이상 2,100,000,000,000,000 sats 이하의 정수여야 한다")
	ErrBadFeeRate     = errors.New("수수료율은 소수 첫째 자리까지의 숫자이고 0.1 이상 1,000 이하여야 한다")
	ErrUnsupportedAcc = errors.New("레거시 계정은 전송을 지원하지 않는다")
)

// ParseAmount는 amount_sats 글자를 정수로 바꾼다. 부호, 공백, 소수, 지수를 거부한다.
func ParseAmount(s string) (int64, error) {
	if s == "" || len(s) > 16 || !allDigits(s) {
		return 0, ErrBadAmount
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < DustSats || v > MaxAmountSats {
		return 0, ErrBadAmount
	}
	return v, nil
}

// ParseFeeRate는 수수료율 글자(sat/vB)를 10배 정수로 바꾼다(PRD 6.6.4절).
// 소수 첫째 자리까지만 받고, 0.1 이상 1,000 이하여야 한다.
func ParseFeeRate(s string) (int64, error) {
	ip, frac, hasDot := strings.Cut(s, ".")
	if ip == "" || len(ip) > 4 || !allDigits(ip) {
		return 0, ErrBadFeeRate
	}
	var f int64
	if hasDot {
		if len(frac) != 1 || !allDigits(frac) {
			return 0, ErrBadFeeRate
		}
		f = int64(frac[0] - '0')
	}
	n, _ := strconv.ParseInt(ip, 10, 64)
	x10 := n*10 + f
	if x10 < MinRateX10 || x10 > MaxRateX10 {
		return 0, ErrBadFeeRate
	}
	return x10, nil
}

// FormatRate는 10배 정수를 화면 입력값과 JSON 숫자 리터럴 글자로 쓴다. 25는 "2.5", 20은 "2"다.
func FormatRate(x10 int64) string {
	sign := ""
	if x10 < 0 {
		sign = "-"
		x10 = -x10
	}
	if x10%10 == 0 {
		return sign + strconv.FormatInt(x10/10, 10)
	}
	return sign + strconv.FormatInt(x10/10, 10) + "." + strconv.FormatInt(x10%10, 10)
}

// BelowMempoolMin은 수수료율이 노드의 mempoolminfee(10배 정수)보다 낮은지 본다.
func BelowMempoolMin(rateX10, minX10 int64) bool { return rateX10 < minX10 }

// BelowMempoolMinMessage는 400에 쓰는 문구다. 괄호 안은 실제 mempoolminfee 값이다.
func BelowMempoolMinMessage(minX10 int64) string {
	return "노드의 최소 수수료율(" + FormatRate(minX10) + " sat/vB)보다 낮다"
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// InputSize는 입력 하나의 가상 크기다.
func InputSize(scriptType string) (int64, error) {
	switch scriptType {
	case "native_segwit":
		return 68, nil
	case "nested_segwit":
		return 91, nil
	}
	return 0, ErrUnsupportedAcc
}

// ChangeSPKLen은 잔돈 출력의 scriptPubKey 바이트 수다(P2WPKH 22, P2SH 23).
func ChangeSPKLen(scriptType string) (int, error) {
	switch scriptType {
	case "native_segwit":
		return 22, nil
	case "nested_segwit":
		return 23, nil
	}
	return 0, ErrUnsupportedAcc
}

// Vsize는 11 + 입력 수 × 입력 크기 + Σ(9 + scriptPubKey 바이트 수)다.
func Vsize(scriptType string, nIn int, outSpkLens []int) (int64, error) {
	in, err := InputSize(scriptType)
	if err != nil {
		return 0, err
	}
	v := 11 + int64(nIn)*in
	for _, l := range outSpkLens {
		v += 9 + int64(l)
	}
	return v, nil
}

// Fee는 ceil(vsize × 수수료율)이다. 수수료율은 10배 정수다.
func Fee(vsize, rateX10 int64) int64 { return (vsize*rateX10 + 9) / 10 }

// UTXO는 코인 선택에 넘기는 쓸 수 있는 출력이다. 거르는 일은 호출자가 한다(PRD 6.7.2절).
type UTXO struct {
	Txid        string
	Vout        int
	Value       int64
	Branch      int
	Idx         int
	BlockHeight int64
}

// Params는 코인 선택의 입력이다.
type Params struct {
	UTXOs      []UTXO // 쓸 수 있는 UTXO. Manual이면 고른 UTXO
	AmountSats int64  // SendMax면 무시한다
	SendMax    bool
	RateX10    int64
	ScriptType string
	ToSPKLen   int
	Manual     bool
}

// Result는 코인 선택의 결과다.
type Result struct {
	Inputs        []UTXO // 선택 순서
	VsizeEstimate int64  // 실제 모양(잔돈 유무 반영)
	FeeSats       int64
	AmountSats    int64
	ChangeSats    int64 // 잔돈이 없으면 0
	HasChange     bool
}

func sortAuto(us []UTXO) []UTXO {
	out := append([]UTXO(nil), us...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.BlockHeight != b.BlockHeight {
			return a.BlockHeight < b.BlockHeight
		}
		if a.Value != b.Value {
			return a.Value > b.Value
		}
		if a.Txid != b.Txid {
			return a.Txid < b.Txid
		}
		return a.Vout < b.Vout
	})
	return out
}

func sum(us []UTXO) int64 {
	var t int64
	for _, u := range us {
		t += u.Value
	}
	return t
}

// Select는 PRD 6.7.3절의 코인 선택을 한다.
func Select(p Params) (*Result, error) {
	if p.RateX10 < MinRateX10 || p.RateX10 > MaxRateX10 {
		return nil, ErrBadFeeRate
	}
	chSPK, err := ChangeSPKLen(p.ScriptType)
	if err != nil {
		return nil, err
	}
	if !p.SendMax && (p.AmountSats < DustSats || p.AmountSats > MaxAmountSats) {
		return nil, ErrBadAmount
	}
	noChange := []int{p.ToSPKLen}
	withChange := []int{p.ToSPKLen, chSPK}

	evalAt := func(in []UTXO, amount int64) (*Result, bool, error) {
		total := sum(in)
		v2, err := Vsize(p.ScriptType, len(in), withChange)
		if err != nil {
			return nil, false, err
		}
		if change := total - amount - Fee(v2, p.RateX10); change >= DustSats {
			return &Result{Inputs: in, VsizeEstimate: v2, FeeSats: Fee(v2, p.RateX10),
				AmountSats: amount, ChangeSats: change, HasChange: true}, true, nil
		}
		v1, _ := Vsize(p.ScriptType, len(in), noChange)
		if total-amount-Fee(v1, p.RateX10) >= 0 {
			return &Result{Inputs: in, VsizeEstimate: v1, FeeSats: total - amount,
				AmountSats: amount}, true, nil
		}
		return nil, false, nil
	}

	if p.SendMax {
		in := p.UTXOs
		if !p.Manual {
			in = sortAuto(in)
		} else {
			in = append([]UTXO(nil), in...)
		}
		if len(in) > MaxInputs {
			return nil, ErrTooManyInputs
		}
		if len(in) == 0 {
			return nil, ErrInsufficient
		}
		v1, err := Vsize(p.ScriptType, len(in), noChange)
		if err != nil {
			return nil, err
		}
		fee := Fee(v1, p.RateX10)
		amount := sum(in) - fee
		if amount < DustSats {
			return nil, ErrInsufficient
		}
		return &Result{Inputs: in, VsizeEstimate: v1, FeeSats: fee, AmountSats: amount}, nil
	}

	if p.Manual {
		if len(p.UTXOs) > MaxInputs {
			return nil, ErrTooManyInputs
		}
		in := append([]UTXO(nil), p.UTXOs...)
		r, ok, err := evalAt(in, p.AmountSats)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, ErrInsufficient
		}
		return r, nil
	}

	sorted := sortAuto(p.UTXOs)
	for i := range sorted {
		if i >= MaxInputs {
			return nil, ErrTooManyInputs
		}
		in := append([]UTXO(nil), sorted[:i+1]...)
		r, ok, err := evalAt(in, p.AmountSats)
		if err != nil {
			return nil, err
		}
		if ok {
			return r, nil
		}
	}
	return nil, ErrInsufficient
}

// SPKLenFromHex는 scriptPubKey 16진수의 바이트 수다. 홀수 길이나 비16진수는 오류다.
func SPKLenFromHex(h string) (int, error) {
	if h == "" || len(h)%2 != 0 {
		return 0, fmt.Errorf("scriptPubKey 꼴이 맞지 않는다")
	}
	for i := 0; i < len(h); i++ {
		c := h[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return 0, fmt.Errorf("scriptPubKey 꼴이 맞지 않는다")
		}
	}
	return len(h) / 2, nil
}
