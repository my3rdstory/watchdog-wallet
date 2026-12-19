package web

import (
	"net/url"
	"strings"
	"testing"

	"watchdog-wallet/internal/account"
	"watchdog-wallet/internal/store"
)

func torOnion(c string) string { return strings.Repeat(c, 56) + ".onion" }

func (e *env) torPost(tok string, f url.Values) (int, string, string) {
	r := e.do(req{method: "POST", path: "/settings/tor", token: tok, form: f})
	return r.StatusCode, r.Header.Get("Location"), bodyOf(r)
}

func TestTorSettingsPost(t *testing.T) {
	e := newSeeded(t, nil)
	tok := e.session()
	ctx := t.Context()
	host := torOnion("a")

	if r := e.do(req{method: "POST", path: "/settings/tor", form: url.Values{"enabled": {"on"}}}); r.StatusCode != 303 || r.Header.Get("Location") != "/login" {
		t.Fatalf("세션 없음: %d", r.StatusCode)
	}

	code, loc, _ := e.torPost(tok, url.Values{"enabled": {"on"}, "onion_host": {" " + host + " "}})
	if code != 303 || loc != "/settings" {
		t.Fatalf("켜기: %d %q", code, loc)
	}
	ts, err := store.GetTorSettings(ctx, e.s.opts.DB)
	if err != nil || !ts.Enabled || ts.OnionHost != host {
		t.Fatalf("저장값: %+v %v", ts, err)
	}

	bads := map[string]url.Values{
		"빈 주소로 켜기":      {"enabled": {"on"}, "onion_host": {""}},
		"주소 없이 켜기":      {"enabled": {"on"}},
		"형식 틀림":         {"enabled": {"on"}, "onion_host": {"not-an-onion"}},
		"길이 55":         {"enabled": {"on"}, "onion_host": {strings.Repeat("c", 55) + ".onion"}},
		"숫자 1 포함":       {"enabled": {"on"}, "onion_host": {strings.Repeat("c", 55) + "1.onion"}},
		"대문자":           {"enabled": {"on"}, "onion_host": {strings.ToUpper(host)}},
		"끌 때 틀린 형식":     {"onion_host": {"xpub-like-" + strings.Repeat("z", 20)}},
		"enabled 이상한 값": {"enabled": {"yes"}, "onion_host": {host}},
		"enabled 둘":     {"enabled": {"on", "on"}, "onion_host": {host}},
	}
	for name, f := range bads {
		code, _, body := e.torPost(tok, f)
		if code != 400 || !strings.Contains(body, `<div id="form-error" role="alert">`) {
			t.Errorf("%s: %d", name, code)
		}
		if strings.Count(body, `id="form-error"`) != 1 {
			t.Errorf("%s: form-error 개수", name)
		}
		for _, v := range f["onion_host"] {
			if v != "" && v != host && !echoOnlyInField(body, v) {
				t.Errorf("%s: 넣은 값이 onion 칸 밖에 있다", name)
			}
		}
	}
	// 400은 저장값을 바꾸지 않고, 다시 그린 폼에는 넣었던 값을 채운다(오류 문구에는 되풀이하지 않는다).
	ts, _ = store.GetTorSettings(ctx, e.s.opts.DB)
	if !ts.Enabled || ts.OnionHost != host {
		t.Fatalf("400 뒤 저장값이 바뀌었다: %+v", ts)
	}
	_, _, body := e.torPost(tok, url.Values{"enabled": {"on"}, "onion_host": {strings.Repeat("q", 60)}})
	if !strings.Contains(body, `value="`+strings.Repeat("q", 60)+`"`) || !echoOnlyInField(body, strings.Repeat("q", 60)) {
		t.Error("다시 그린 폼의 onion 칸")
	}

	// 끌 때는 빈 주소도 받고 NULL로 저장한다.
	code, loc, _ = e.torPost(tok, url.Values{"onion_host": {""}})
	if code != 303 || loc != "/settings" {
		t.Fatalf("빈 주소로 끄기: %d %q", code, loc)
	}
	ts, _ = store.GetTorSettings(ctx, e.s.opts.DB)
	if ts.Enabled || ts.OnionHost != "" {
		t.Fatalf("끄기 저장값: %+v", ts)
	}
	var isNull bool
	if err := e.s.opts.DB.QueryRow(`SELECT onion_host IS NULL FROM tor_settings WHERE id = 1`).Scan(&isNull); err != nil || !isNull {
		t.Fatalf("NULL이 아니다: %v", err)
	}
	// 끌 때 올바른 주소는 받아 둔다.
	if code, _, _ := e.torPost(tok, url.Values{"onion_host": {host}}); code != 303 {
		t.Fatalf("끄고 주소 저장: %d", code)
	}
	if ts, _ = store.GetTorSettings(ctx, e.s.opts.DB); ts.Enabled || ts.OnionHost != host {
		t.Fatalf("끄고 주소 저장값: %+v", ts)
	}
}

func TestTorSettingsRejectsSecrets(t *testing.T) {
	e := newSeeded(t, nil)
	tok := e.session()
	host := torOnion("a")
	if code, _, _ := e.torPost(tok, url.Values{"enabled": {"on"}, "onion_host": {host}}); code != 303 {
		t.Fatalf("준비: %d", code)
	}
	// 확장 개인 키는 실행 중에 만든다. 낱말은 BIP39 낱말이 아닌 NATO 낱말을 쓴다(저장소에 니모닉을 쓰지 않는다).
	words := "alpha bravo charlie delta echo foxtrot golf hotel india juliet kilo lima"
	cases := map[string]url.Values{
		"확장 개인 키": {"enabled": {"on"}, "onion_host": {extKey(verXprvHex, 0, 0)}},
		"영문 12낱말": {"enabled": {"on"}, "onion_host": {words}},
		"enabled": {"enabled": {extKey(verXprvHex, 0, 0)}, "onion_host": {host}},
	}
	for name, f := range cases {
		code, _, body := e.torPost(tok, f)
		if code != 400 || !strings.Contains(body, account.SecretMessage) {
			t.Errorf("%s: %d", name, code)
		}
		if strings.Count(body, `id="form-error"`) != 1 {
			t.Errorf("%s: form-error 개수", name)
		}
		for _, vs := range f {
			for _, v := range vs {
				if v != "on" && v != host && strings.Contains(body, v) {
					t.Errorf("%s: 넣은 값이 응답에 있다", name)
				}
			}
		}
		if strings.Contains(body, host) || strings.Contains(body, `name="enabled" value="on" checked`) {
			t.Errorf("%s: Tor 칸이 비어 있지 않다", name)
		}
		if !strings.Contains(body, `name="onion_host" value=""`) {
			t.Errorf("%s: onion 칸이 비어 있지 않다", name)
		}
		ts, err := store.GetTorSettings(t.Context(), e.s.opts.DB)
		if err != nil || !ts.Enabled || ts.OnionHost != host {
			t.Fatalf("%s: 저장값이 바뀌었다: %+v %v", name, ts, err)
		}
	}
}

func TestTorAPIStatusAndSettingsPage(t *testing.T) {
	e := newSeeded(t, func(o *Options) { o.Network = "testnet4"; o.Port = 14780 })
	tok := e.session()
	st := func() string {
		return bodyOf(e.do(req{method: "GET", path: "/api/status", token: tok}))
	}
	if b := st(); !strings.Contains(b, `"tor":{"enabled":false,"onion_host":null}`) {
		t.Fatalf("기본 tor: %s", b)
	}
	host := torOnion("b")
	if code, _, _ := e.torPost(tok, url.Values{"enabled": {"on"}, "onion_host": {host}}); code != 303 {
		t.Fatal(code)
	}
	if b := st(); !strings.Contains(b, `"tor":{"enabled":true,"onion_host":"`+host+`"}`) {
		t.Fatalf("켠 tor: %s", b)
	}
	page := bodyOf(e.do(req{method: "GET", path: "/settings", token: tok}))
	for _, want := range []string{
		"HiddenServiceDir /var/lib/tor/watchdog-wallet-testnet4/",
		"HiddenServicePort 80 127.0.0.1:14781",
		"Tor 브라우저에서는 PWA 설치와 카메라 QR 스캔이 되지 않을 수 있다. 서명본은 파일이나 글자로 들여온다",
		`name="enabled" value="on" checked`,
		`name="onion_host"`, `value="` + host + `"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("설정 화면에 없다: %s", want)
		}
	}
	if strings.Contains(page, "style=") || strings.Contains(page, "<script>") {
		t.Error("인라인 스타일이나 스크립트")
	}
	// 기본 포트와 testnet4 이름
	e2 := newSeeded(t, nil)
	p2 := bodyOf(e2.do(req{method: "GET", path: "/settings", token: e2.session()}))
	if !strings.Contains(p2, "HiddenServiceDir /var/lib/tor/watchdog-wallet-testnet4/") || !strings.Contains(p2, "HiddenServicePort 80 127.0.0.1:48781") {
		t.Error("testnet4 두 줄 안내")
	}
}
