package corerpc

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
)

// ParseBTC는 코어 RPC의 BTC 금액(JSON 숫자 문자열)을 부동소수점 없이 sats로 바꾼다.
// 소수점 아래 8자리를 넘거나, 지수 표기이거나, 비었거나, int64를 넘으면 오류다.
func ParseBTC(v any) (int64, error) {
	var s string
	switch t := v.(type) {
	case json.Number:
		s = string(t)
	case string:
		s = t
	default:
		return 0, errors.New("금액은 json.Number나 문자열이어야 한다")
	}
	return parseBTCString(s)
}

func parseBTCString(s string) (int64, error) {
	if s == "" {
		return 0, errors.New("금액이 비었다")
	}
	neg := false
	if s[0] == '-' {
		neg = true
		s = s[1:]
	}
	intPart, frac, hasDot := strings.Cut(s, ".")
	if intPart == "" || !allDigits(intPart) {
		return 0, errors.New("금액 꼴이 맞지 않는다")
	}
	if hasDot {
		if frac == "" || !allDigits(frac) {
			return 0, errors.New("금액 꼴이 맞지 않는다")
		}
		if len(frac) > 8 {
			return 0, errors.New("금액의 소수점 아래가 8자리를 넘는다")
		}
	}
	frac += strings.Repeat("0", 8-len(frac))
	ip, err := strconv.ParseUint(intPart, 10, 64)
	if err != nil {
		return 0, errors.New("금액이 너무 크다")
	}
	fp, _ := strconv.ParseUint(frac, 10, 64)
	if ip > (math.MaxInt64-fp)/100000000 {
		return 0, errors.New("금액이 너무 크다")
	}
	total := int64(ip*100000000 + fp)
	if neg {
		total = -total
	}
	return total, nil
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// FormatBTC는 sats를 "정수부.소수8자리" 꼴로 쓴다. 30000000은 "0.30000000"이다.
func FormatBTC(sats int64) string {
	sign := ""
	u := uint64(sats)
	if sats < 0 {
		sign = "-"
		u = -u
	}
	frac := strconv.FormatUint(u%100000000, 10)
	frac = strings.Repeat("0", 8-len(frac)) + frac
	return sign + strconv.FormatUint(u/100000000, 10) + "." + frac
}

// FeeRateDeciSatVB는 코어의 수수료율(BTC/kvB)을 sat/vB의 0.1 단위 정수로 바꾼다.
// 소수 첫째 자리 아래는 버린다. 0.00000100 BTC/kvB는 1(0.1 sat/vB)이다.
func FeeRateDeciSatVB(v any) (int64, error) {
	sats, err := ParseBTC(v)
	if err != nil {
		return 0, err
	}
	return sats / 100, nil
}
