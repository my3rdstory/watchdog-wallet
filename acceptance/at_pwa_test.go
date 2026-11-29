package main

import (
	"encoding/binary"
	"errors"
	"net"
	"net/url"
	"strings"
	"testing"
)

func atPwaPNG(w, h uint32) []byte {
	b := append([]byte(nil), atPwaPNGSig...)
	b = binary.BigEndian.AppendUint32(b, 13)
	b = append(b, "IHDR"...)
	b = binary.BigEndian.AppendUint32(b, w)
	b = binary.BigEndian.AppendUint32(b, h)
	return append(b, 8, 6, 0, 0, 0)
}

func TestPwaPNGSize(t *testing.T) {
	w, h, err := atPwaPNGSize(atPwaPNG(192, 192))
	if err != nil || w != 192 || h != 192 {
		t.Errorf("맞는 PNG: %d %d %v", w, h, err)
	}
	w, h, err = atPwaPNGSize(atPwaPNG(512, 256))
	if err != nil || w != 512 || h != 256 {
		t.Errorf("크기가 다른 PNG: %d %d %v", w, h, err)
	}
	bad := atPwaPNG(192, 192)
	bad[1] = 'X'
	if _, _, err := atPwaPNGSize(bad); err == nil {
		t.Error("서명이 틀린 것을 받았다")
	}
	notIHDR := atPwaPNG(192, 192)
	copy(notIHDR[12:16], "IDAT")
	if _, _, err := atPwaPNGSize(notIHDR); err == nil {
		t.Error("IHDR이 아닌 것을 받았다")
	}
	badLen := atPwaPNG(192, 192)
	badLen[11] = 12
	if _, _, err := atPwaPNGSize(badLen); err == nil {
		t.Error("길이가 13이 아닌 것을 받았다")
	}
	for _, n := range []int{0, 8, 23} {
		if _, _, err := atPwaPNGSize(atPwaPNG(192, 192)[:n]); err == nil {
			t.Errorf("짧은 본문(%d)을 받았다", n)
		}
	}
}

func TestPwaCacheDirectives(t *testing.T) {
	cases := []struct {
		in   []string
		key  string
		want bool
	}{
		{[]string{"No-Store , private"}, "no-store", true},
		{[]string{"No-Store , private"}, "private", true},
		{[]string{"private, no-store"}, "no-store", true},
		{[]string{"NO-STORE"}, "no-store", true},
		{[]string{"no-cache"}, "no-cache", true},
		{[]string{"private", "no-store"}, "no-store", true},
		{[]string{`no-cache="x"`}, "no-cache", false},
		{[]string{`no-cache="Set-Cookie"`}, "no-cache", false},
		{[]string{"no-store=1"}, "no-store", false},
		{[]string{`foo="a, no-store"`}, "no-store", false},
		{[]string{`foo="a, no-store", no-store`}, "no-store", true},
		{[]string{`foo="a\", no-store"`}, "no-store", false},
		{[]string{`no-store, foo="abc`}, "no-store", false},
		{[]string{"no-store-ish"}, "no-store", false},
		{[]string{"x-no-cache"}, "no-cache", false},
		{nil, "no-store", false},
	}
	for _, c := range cases {
		if got := atPwaCacheDirectives(c.in)[c.key]; got != c.want {
			t.Errorf("%q의 %s: %v, %v를 기대함", c.in, c.key, got, c.want)
		}
	}
}

func TestPwaErr(t *testing.T) {
	const q = "bcrt1qsecretaddr"
	u := "http://127.0.0.1:1/accounts/1/addresses/search?q=" + q
	errs := []error{
		&url.Error{Op: "Get", URL: u, Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("refused " + u)}},
		&url.Error{Op: "Get", URL: u, Err: &net.OpError{Op: "read", Net: "tcp", Err: errors.New("reset " + u)}},
		&url.Error{Op: "Get", URL: u, Err: errors.New("x " + u)},
		errors.New("plain " + u),
	}
	for _, err := range errs {
		m := atPwaErr(err)
		if m == "" || strings.Contains(m, q) || strings.Contains(m, "127.0.0.1") || strings.Contains(m, "search") {
			t.Errorf("URL이 섞였거나 비었다: %q", m)
		}
	}
	if m := atPwaErr(errs[0]); !strings.Contains(m, "dial") {
		t.Errorf("연결 실패 문구: %q", m)
	}
}

func TestPwaMediaType(t *testing.T) {
	if mt, err := atPwaMediaType("text/javascript; charset=utf-8"); err != nil || mt != "text/javascript" {
		t.Error(mt, err)
	}
	if _, err := atPwaMediaType("///"); err == nil {
		t.Error("해석 실패를 기대함")
	}
}

func TestPwaPaths(t *testing.T) {
	ps := atPwaPaths([3]int{7, 8, 9}, "bcrt1qaddr/x")
	if len(ps) != 54 {
		t.Fatalf("경로 %d개, 54개를 기대함", len(ps))
	}
	seen := map[string]bool{}
	for _, p := range ps {
		if seen[p.Path] {
			t.Errorf("중복 %s", p.Path)
		}
		seen[p.Path] = true
		if strings.Contains(p.Label, "bcrt1q") {
			t.Errorf("문구에 주소가 남았다: %s", p.Label)
		}
	}
	for _, want := range []string{
		"/", "/accounts/new", "/accounts/7", "/accounts/8/addresses?branch=1", "/accounts/9/addresses?branch=0",
		"/accounts/7/addresses/search?q=bcrt1qaddr%2Fx", "/accounts/9/utxos", "/accounts/8/utxos/check?kind=reused",
		"/accounts/8/utxos/check?kind=below-1000000", "/accounts/8/utxos/check?kind=below-500000",
		"/accounts/7/transactions", "/sync", "/node", "/settings", "/fragments/sync", "/fragments/node",
		"/api/status", "/api/accounts", "/api/accounts/9", "/api/accounts/7/addresses?branch=0",
		"/api/accounts/7/addresses?branch=1", "/api/accounts/8/utxos", "/api/accounts/9/transactions",
		"/api/sync/status", "/api/sync/runs", "/api/sync/runs?account=7", "/api/sync/runs?account=9",
	} {
		if !seen[want] {
			t.Errorf("없다: %s", want)
		}
	}
	for p := range seen {
		if strings.HasPrefix(p, "/send") || strings.Contains(p, "fee-rate") || strings.Contains(p, "drafts") || strings.Contains(p, "notify") {
			t.Errorf("넣지 않을 경로: %s", p)
		}
		if strings.Contains(p, "/addresses/search") && !strings.HasPrefix(p, "/accounts/7/") {
			t.Errorf("검색은 A1에만: %s", p)
		}
	}
	if ps[0].Path != "/" {
		t.Error("첫 경로")
	}
}
