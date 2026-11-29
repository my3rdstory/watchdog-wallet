package main

import (
	"encoding/json"
	"testing"
)

func TestDraftParseRate10(t *testing.T) {
	ok := map[string]int64{"2": 20, "2.0": 20, "2.5": 25, "0.1": 1, "1000": 10000, "2.50": 25, "0.10": 1, "10.0": 100}
	for s, w := range ok {
		got, err := atDraftParseRate10(s)
		if err != nil || got != w {
			t.Errorf("%q: %d, %v, %d를 기대함", s, got, err, w)
		}
	}
	for _, s := range []string{"", "0.05", "2.55", "-1", "+1", ".5", "2.", "1e1", "abc", "2.5.1", " 2"} {
		if _, err := atDraftParseRate10(s); err == nil {
			t.Errorf("%q를 받아들였다", s)
		}
	}
}

func TestDraftKvbToX10(t *testing.T) {
	cases := map[string]int64{"0.00000100": 1, "0.00001000": 10, "0.00002500": 25, "0.00000199": 1, "0.00000099": 0, "0.00001": 10}
	for s, w := range cases {
		got, err := atDraftKvbToX10(s)
		if err != nil || got != w {
			t.Errorf("%q: %d, %v, %d를 기대함", s, got, err, w)
		}
	}
	if _, err := atDraftKvbToX10("x"); err == nil {
		t.Error("잘못된 값을 받아들였다")
	}
}

func TestDraftCeilFee(t *testing.T) {
	cases := []struct{ v, r, w int64 }{{141, 25, 353}, {140, 25, 350}, {1, 25, 3}, {110, 20, 220}, {0, 25, 0}}
	for _, c := range cases {
		if g := atDraftCeilFee(c.v, c.r); g != c.w {
			t.Errorf("ceil(%d×%d/10) = %d, %d를 기대함", c.v, c.r, g, c.w)
		}
	}
}

func TestDraftVsize(t *testing.T) {
	if g := atDraftVsize(1, 22, true); g != 11+68+31+31 {
		t.Errorf("1입력 잔돈 있음: %d", g)
	}
	if g := atDraftVsize(2, 34, false); g != 11+136+43 {
		t.Errorf("2입력 잔돈 없음: %d", g)
	}
}

func TestDraftJudgeAmounts(t *testing.T) {
	// 잔돈 있음: vsize 141, fee 353
	if err := atDraftJudgeAmounts(141, 353, 30000353+1000, 30000000, true, 1000); err != nil {
		t.Error(err)
	}
	if err := atDraftJudgeAmounts(141, 354, 30000354+1000, 30000000, true, 1000); err == nil {
		t.Error("수수료가 다른데 통과")
	}
	if err := atDraftJudgeAmounts(141, 353, 30000353+1000, 30000000, true, 545); err == nil {
		t.Error("합계가 안 맞는데 통과")
	}
	if err := atDraftJudgeAmounts(141, 353, 30000353+545, 30000000, true, 545); err == nil {
		t.Error("잔돈이 546 미만인데 통과")
	}
	// 잔돈 없음: vsize 110, 필요 275, (110+31)*2.5 올림 353
	if err := atDraftJudgeAmounts(110, 400, 30000400, 30000000, false, 0); err != nil {
		t.Error(err)
	}
	if err := atDraftJudgeAmounts(110, 274, 30000274, 30000000, false, 0); err == nil {
		t.Error("수수료가 모자란데 통과")
	}
	if err := atDraftJudgeAmounts(110, 275+900, 30000000+275+900, 30000000, false, 0); err == nil {
		t.Error("잔돈을 만들 수 있는데 통과")
	}
}

func TestDraftDiffLocks(t *testing.T) {
	a := map[string]string{"x:0": "null", "y:1": "null"}
	if d := atDraftDiffLocks(a, map[string]string{"x:0": "null", "y:1": "null"}); d != "" {
		t.Error(d)
	}
	if atDraftDiffLocks(a, map[string]string{"x:0": "5", "y:1": "null"}) == "" {
		t.Error("잠금 변화를 놓쳤다")
	}
	if atDraftDiffLocks(a, map[string]string{"x:0": "null"}) == "" {
		t.Error("사라진 outpoint를 놓쳤다")
	}
	if atDraftDiffLocks(a, map[string]string{"x:0": "null", "y:1": "null", "z:2": "null"}) == "" {
		t.Error("새 outpoint를 놓쳤다")
	}
}

func TestDraftJSONRate(t *testing.T) {
	ok := map[string]int64{"2.5": 25, " 2 ": 20, "10": 100, "0.1": 1}
	for s, w := range ok {
		got, err := atDraftJSONRate(json.RawMessage(s))
		if err != nil || got != w {
			t.Errorf("%q: %d, %v, %d를 기대함", s, got, err, w)
		}
	}
	for _, s := range []string{`"2.5"`, ` "2"`, `null`, ``, ` `, `2.55`, `1e1`} {
		if _, err := atDraftJSONRate(json.RawMessage(s)); err == nil {
			t.Errorf("%q를 받아들였다", s)
		}
	}
}
