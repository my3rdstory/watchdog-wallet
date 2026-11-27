package main

import "testing"

func ptr25(n int64) *int64 { return &n }

func TestJudgeUnconfirmed(t *testing.T) {
	if judgeUnconfirmed(nil) == nil {
		t.Fatal("없으면 오류")
	}
	if judgeUnconfirmed([]txRef{{1, nil}, {2, nil}}) != nil {
		t.Fatal("모두 null이면 통과")
	}
	if judgeUnconfirmed([]txRef{{1, nil}, {2, ptr25(5)}}) == nil {
		t.Fatal("하나라도 확정이면 오류")
	}
}

func TestJudgeAbsent(t *testing.T) {
	if judgeAbsent(nil) != nil {
		t.Fatal("없으면 통과")
	}
	if judgeAbsent([]txRef{{1, nil}}) == nil || judgeAbsent([]txRef{{1, ptr25(3)}}) == nil {
		t.Fatal("있으면 오류")
	}
}
