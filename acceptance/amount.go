package main

import (
	"fmt"
	"strings"
)

const satsPerBTC = 100_000_000

// parseBTC는 BTC 금액 문자열(예: 1.00000000, -0.00000141)을 float 없이 sats로 바꾼다.
// 소수점 아래가 8자리를 넘거나 지수 표기면 오류다.
func parseBTC(s string) (int64, error) {
	orig := s
	neg := false
	if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	}
	if s == "" {
		return 0, fmt.Errorf("금액이 비었다: %q", orig)
	}
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" || !allDigits(whole) || (strings.Contains(s, ".") && (frac == "" || !allDigits(frac))) {
		return 0, fmt.Errorf("금액 형식이 아니다: %q", orig)
	}
	if len(frac) > 8 {
		return 0, fmt.Errorf("소수점 아래가 8자리를 넘는다: %q", orig)
	}
	if len(whole) > 11 {
		return 0, fmt.Errorf("금액이 너무 크다: %q", orig)
	}
	frac += strings.Repeat("0", 8-len(frac))
	var w, f int64
	for _, ch := range whole {
		w = w*10 + int64(ch-'0')
	}
	for _, ch := range frac {
		f = f*10 + int64(ch-'0')
	}
	v := w*satsPerBTC + f
	if neg {
		v = -v
	}
	return v, nil
}

func allDigits(s string) bool {
	for _, ch := range s {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return s != ""
}

// formatBTC는 sats를 `%d.%08d` 꼴 BTC 문자열로 바꾼다.
func formatBTC(sats int64) string {
	sign := ""
	u := sats
	if sats < 0 {
		sign = "-"
		u = -sats
	}
	return fmt.Sprintf("%s%d.%08d", sign, u/satsPerBTC, u%satsPerBTC)
}
