package main

import (
	"strings"
	"testing"
)

func TestLabelWords12En(t *testing.T) {
	if n := len(labelWords12En); n > 60 {
		t.Fatalf("길이 %d, 60 이하를 기대함", n)
	}
	if labelWords12En != strings.TrimSpace(labelWords12En) {
		t.Fatal("앞뒤 공백이 있다")
	}
	w := strings.Split(labelWords12En, " ")
	if len(w) != 12 {
		t.Fatalf("낱말 %d개, 12개를 기대함", len(w))
	}
	for i, x := range w {
		if len(x) < 1 || len(x) > 8 {
			t.Fatalf("%d번째 낱말의 길이 %d, 1~8을 기대함", i+1, len(x))
		}
		for _, c := range x {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
				t.Fatalf("%d번째 낱말에 영문자가 아닌 글자가 있다", i+1)
			}
		}
	}
}
