package main

import "testing"

func fp(f float64) *float64 { return &f }
func ip(i int64) *int64     { return &i }

func sm(acct, run int64, phase string, cur *int64, pct *float64) aResumeSample {
	return aResumeSample{Account: acct, RunID: run, Phase: phase, Cursor: cur, Percent: pct}
}

func TestJudgeSamples(t *testing.T) {
	ok := []aResumeSample{
		sm(7, 1, "scan", ip(9), fp(10)),
		sm(7, 1, "scan", ip(19), fp(20)),
		sm(7, 1, "backfill", ip(0), fp(5)),
		sm(7, 1, "fees", ip(30), fp(100)),
	}
	if bad := judgeSamples(ok, 7); len(bad) != 0 {
		t.Errorf("정상 표본이 어긋남: %v", bad)
	}
	s1, s2 := sm(7, 1, "scan", ip(9), fp(10)), sm(7, 1, "scan", ip(19), fp(20))
	cases := map[string][]aResumeSample{
		"표본 없음":               nil,
		"scan 표본 없음":          {sm(7, 1, "mempool", nil, fp(50)), sm(7, 1, "fees", nil, fp(60))},
		"scan 표본 1개":          {s1, sm(7, 1, "fees", nil, fp(90))},
		"새 A3 아닌 scan만 둘":     {sm(8, 2, "scan", ip(9), fp(10)), sm(8, 2, "scan", ip(19), fp(20))},
		"새 A3 두 실행에 scan 하나씩": {sm(7, 1, "scan", ip(9), fp(10)), sm(7, 2, "scan", ip(19), fp(20))},
		"scan 중 cursor null":  {s1, s2, sm(7, 1, "scan", nil, fp(30))},
		"scan 중 percent null": {s1, s2, sm(7, 1, "scan", ip(29), nil)},
		"phase 틀림":            {s1, s2, sm(7, 1, "x", ip(1), fp(1))},
		"다른 계정 phase 틀림":      {s1, s2, sm(8, 2, "x", ip(1), fp(1))},
		"다른 계정 percent 초과":    {s1, s2, sm(8, 2, "fees", nil, fp(100.1))},
		"percent 초과":          {s1, s2, sm(7, 1, "fees", nil, fp(100.1))},
		"percent 음수":          {s1, s2, sm(7, 1, "fees", nil, fp(-1))},
		"cursor 감소":           {sm(7, 1, "scan", ip(20), fp(5)), sm(7, 1, "scan", ip(10), fp(6))},
		"percent 감소":          {sm(7, 1, "scan", ip(10), fp(6)), sm(7, 1, "scan", ip(20), fp(5))},
	}
	for name, s := range cases {
		if bad := judgeSamples(s, 7); len(bad) == 0 {
			t.Errorf("%s: 어긋남을 잡지 못함", name)
		}
	}
	// 다른 실행끼리는 줄어도 된다.
	two := []aResumeSample{sm(7, 1, "scan", ip(20), fp(50)), sm(7, 2, "scan", ip(5), fp(1)), sm(7, 2, "scan", ip(6), fp(2))}
	if bad := judgeSamples(two, 7); len(bad) != 0 {
		t.Errorf("다른 실행 표본이 어긋남: %v", bad)
	}
}
