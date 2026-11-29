package main

import (
	"regexp"
	"strings"
	"testing"
)

func TestTorOnion(t *testing.T) {
	re := regexp.MustCompile(`^[a-z2-7]{56}\.onion$`)
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		s, err := atTorOnion()
		if err != nil {
			t.Fatal(err)
		}
		if !re.MatchString(s) {
			t.Fatalf("형식이 틀림 (길이 %d)", len(s))
		}
		seen[s] = true
	}
	if len(seen) < 2 {
		t.Error("무작위가 아니다")
	}
}

func TestTorPair(t *testing.T) {
	for i := 0; i < 20; i++ {
		x, y, err := atTorPair()
		if err != nil {
			t.Fatal(err)
		}
		if x == y {
			t.Fatal("X와 Y가 같다")
		}
	}
}

func TestTorTorOff(t *testing.T) {
	o, err := atTorOnion()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, body string
		ok         bool
	}{
		{"꺼짐 null", `{"tor":{"enabled":false,"onion_host":null}}`, true},
		{"꺼짐 주소", `{"tor":{"enabled":false,"onion_host":"` + o + `"}}`, true},
		{"켜짐", `{"tor":{"enabled":true,"onion_host":"` + o + `"}}`, false},
		{"tor 없음", `{"network":"regtest"}`, false},
		{"enabled 없음", `{"tor":{"onion_host":null}}`, false},
		{"enabled 정수", `{"tor":{"enabled":0}}`, false},
		{"enabled 글자", `{"tor":{"enabled":"false"}}`, false},
		{"tor null", `{"tor":null}`, false},
		{"JSON 아님", `<html>`, false},
	}
	for _, c := range cases {
		msg := atTorTorOff([]byte(c.body))
		if (msg == "") != c.ok {
			t.Errorf("%s: msg=%q", c.name, msg)
		}
		if strings.Contains(msg, o) {
			t.Errorf("%s: 문구에 값이 들어감", c.name)
		}
	}
}
