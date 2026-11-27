package main

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

const goodCookie = "watchdog_session_regtest=tok123; Path=/; Max-Age=1209600; HttpOnly; Secure; SameSite=Strict"

func TestParseSessionCookie(t *testing.T) {
	v, p := parseSessionCookie([]string{"other=1; Path=/", goodCookie})
	if v != "tok123" || len(p) != 0 {
		t.Fatalf("v=%q p=%v", v, p)
	}
	v, p = parseSessionCookie([]string{"watchdog_session_regtest=tok; path=/; max-age=1209600; httponly; secure; samesite=strict"})
	if v != "tok" || len(p) != 0 {
		t.Fatalf("case: v=%q p=%v", v, p)
	}
	v, p = parseSessionCookie([]string{"watchdog_session_regtest=tok; Path=/x; Max-Age=60; SameSite=Lax"})
	want := []string{"HttpOnly", "Secure", "SameSite=Strict", "Path=/", "Max-Age=1209600"}
	if v != "tok" || !reflect.DeepEqual(p, want) {
		t.Fatalf("bad: v=%q p=%v", v, p)
	}
	v, p = parseSessionCookie([]string{"watchdog_session_regtest=; Path=/; Max-Age=1209600; HttpOnly; Secure; SameSite=Strict"})
	if v != "" || !reflect.DeepEqual(p, []string{"값"}) {
		t.Fatalf("empty: v=%q p=%v", v, p)
	}
	v, p = parseSessionCookie([]string{"watchdog_session_mainnet=x; Path=/"})
	if v != "" || len(p) != 1 {
		t.Fatalf("absent: v=%q p=%v", v, p)
	}
}

func TestParseSessionCookieLastLine(t *testing.T) {
	del := "watchdog_session_regtest=; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Strict"
	v, p := parseSessionCookie([]string{del, goodCookie})
	if v != "tok123" || len(p) != 0 {
		t.Fatalf("삭제 줄 다음 새 줄: v=%q p=%v", v, p)
	}
	v, p = parseSessionCookie([]string{goodCookie, del})
	if v != "" || len(p) == 0 {
		t.Fatalf("새 줄 다음 삭제 줄은 실패여야 한다: v=%q p=%v", v, p)
	}
	v, p = parseSessionCookie([]string{"watchdog_session_regtest=t; Path=/x; Path=/; Max-Age=1; Max-Age=1209600; HttpOnly; Secure; SameSite=Lax; SameSite=Strict"})
	if v != "t" || len(p) != 0 {
		t.Fatalf("겹친 속성 마지막 값: v=%q p=%v", v, p)
	}
	_, p = parseSessionCookie([]string{"watchdog_session_regtest=t; Path=/; Path=/x; Max-Age=1209600; HttpOnly; Secure; SameSite=Strict"})
	if !reflect.DeepEqual(p, []string{"Path=/"}) {
		t.Fatalf("p=%v", p)
	}
}

func TestDescribeNetErr(t *testing.T) {
	d := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	if s := describeNetErr(&url.Error{Op: "Get", URL: "http://x", Err: d}); !strings.HasPrefix(s, "앱에 연결하지 못했다: ") {
		t.Fatal(s)
	}
	secret := "malformed MIME header line: Set-Cookie: watchdog_session_regtest=SECRET"
	for _, err := range []error{errors.New(secret), &url.Error{Op: "Get", URL: "http://x", Err: errors.New(secret)},
		&net.OpError{Op: "read", Err: errors.New(secret)}} {
		if s := describeNetErr(err); strings.Contains(s, "SECRET") {
			t.Fatalf("원문이 샌다: %s", s)
		}
	}
}

func TestMissingCSPDirectives(t *testing.T) {
	csp := "default-src   'self'; script-src 'self';frame-ancestors 'none' ;"
	if m := missingCSPDirectives(csp, "default-src 'self'", "frame-ancestors 'none'"); len(m) != 0 {
		t.Fatalf("m=%v", m)
	}
	m := missingCSPDirectives("default-src 'self' data:; frame-ancestors 'self'", "default-src 'self'", "frame-ancestors 'none'")
	if len(m) != 2 {
		t.Fatalf("m=%v", m)
	}
}

func TestJudgeSecurityHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Permissions-Policy", "camera=(self)")
	h.Set("Cache-Control", " No-Store ")
	if bad := judgeSecurityHeaders(h); len(bad) != 0 {
		t.Fatalf("bad=%v", bad)
	}
	h.Set("Cache-Control", "no-store, max-age=0")
	h.Del("Referrer-Policy")
	if bad := judgeSecurityHeaders(h); len(bad) != 2 {
		t.Fatalf("bad=%v", bad)
	}
}

func TestJudgeStatusJSON(t *testing.T) {
	if b := judgeStatusJSON([]byte(`{"network":"regtest","node":{"configured":false}}`)); len(b) != 0 {
		t.Fatal(b)
	}
	for _, s := range []string{`{"network":"regtest","node":{"configured":"false"}}`, `{"network":"regtest","node":{}}`,
		`{"network":"main","node":{"configured":false}}`, `[]`, `{"network":"regtest"}`} {
		if b := judgeStatusJSON([]byte(s)); len(b) == 0 {
			t.Errorf("통과하면 안 된다: %s", s)
		}
	}
}

func TestJudgeAPIUnauthorized(t *testing.T) {
	if m := judgeAPIUnauthorized(401, "application/json; charset=utf-8", []byte(`{"error":"로그인이 필요하다"}`)); m != "" {
		t.Fatal(m)
	}
	if judgeAPIUnauthorized(401, "text/plain", []byte(`{"error":"로그인이 필요하다"}`)) == "" ||
		judgeAPIUnauthorized(401, "application/json", []byte(`{"error":"x"}`)) == "" ||
		judgeAPIUnauthorized(200, "application/json", []byte(`{"error":"로그인이 필요하다"}`)) == "" ||
		judgeAPIUnauthorized(401, "application/json", []byte(`"x"`)) == "" {
		t.Fatal("틀린 응답을 통과시켰다")
	}
}

func TestJudgeRetryAfter(t *testing.T) {
	for _, v := range []string{"1", " 15 "} {
		if judgeRetryAfter([]string{v}) != "" {
			t.Errorf("%q", v)
		}
	}
	for _, v := range []string{"0", "-1", "abc", "1.5", ""} {
		if judgeRetryAfter([]string{v}) == "" {
			t.Errorf("%q", v)
		}
	}
	if judgeRetryAfter(nil) == "" {
		t.Error("없음")
	}
}

func TestHasElemID(t *testing.T) {
	if !hasElemID(`<form><div id="form-error" role="alert">x</div></form>`, "form-error") {
		t.Error("있어야 한다")
	}
	if hasElemID(`<div class="form-error" data-id="form-error">`, "form-error") {
		t.Error("없어야 한다")
	}
}

func TestRawBodyAndPick(t *testing.T) {
	b := rawBody(17 * 1024)
	if len(b) != 17408 || string(b[:4]) != "pad=" {
		t.Fatal("rawBody")
	}
	if pickDistinct("a", "a", "a-0") != "a-1" {
		t.Fatal("pickDistinct")
	}
}
