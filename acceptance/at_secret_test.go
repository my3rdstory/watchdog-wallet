package main

import (
	"html"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestSecretFieldNames(t *testing.T) {
	cases := []struct {
		name, doc string
		want      []string
	}{
		{"큰따옴표", `<input type="text" name="label">`, []string{"label"}},
		{"작은따옴표", `<input name='label'>`, []string{"label"}},
		{"따옴표 없음", `<input name=label>`, []string{"label"}},
		{"대문자 태그와 속성", `<INPUT TYPE="text" NAME="Seed">`, []string{"Seed"}},
		{"혼합 대소문자", `<Input Name="x">`, []string{"x"}},
		{"텍스트 영역", `<textarea name="payload" rows="3"></textarea>`, []string{"payload"}},
		{"대문자 텍스트 영역", `<TEXTAREA NAME=payload></TEXTAREA>`, []string{"payload"}},
		{"등호 둘레 공백", `<input name = "a">`, []string{"a"}},
		{"줄바꿈과 탭", "<input\n\ttype=\"text\"\n\tname\n\t=\n\t\"a\"\n\t>", []string{"a"}},
		{"자기 닫힘", `<input name="a"/>`, []string{"a"}},
		{"자기 닫힘 공백", `<input name="a" />`, []string{"a"}},
		{"따옴표 안의 꺾쇠", `<input title="a>b" name="c">`, []string{"c"}},
		{"작은따옴표 안의 꺾쇠", `<input title='a>b' name='c'>`, []string{"c"}},
		{"이름이 더 긴 태그", `<inputx name="seed">`, nil},
		{"input이 아닌 태그", `<select name="seed"></select><div name="mnemonic">`, nil},
		{"data-name은 아님", `<input data-name="seed" name="ok">`, []string{"ok"}},
		{"문자 참조", `<input name="&#115;eed">`, []string{"seed"}},
		{"16진 문자 참조", `<input name="&#x73;eed">`, []string{"seed"}},
		{"이름 없음", `<input type="hidden" value="seed">`, nil},
		{"따옴표 바로 뒤 속성", `<input type="text"name="a">`, []string{"a"}},
		{"슬래시로 나뉜 속성", `<input/name="a">`, []string{"a"}},
		{"주석 안 가짜 태그 뒤 input", `<!-- <input name="x" title="a --><input name="real">`, []string{"real"}},
		{"주석 안 input은 지운다", `<!-- <input name="seed"> --><input name="a">`, []string{"a"}},
		{"script 안 짝 없는 따옴표 뒤 input", `<script>var s = '<div title="';</script><input name="seed">`, []string{"seed"}},
		{"대문자 SCRIPT", "<SCRIPT type=x>\nvar a = \"<input name='\";\n</SCRIPT ><input name=b>", []string{"b"}},
		{"style 안 꼴", `<style>a[title="x] { color: red }</style><textarea name="mnemonic"></textarea>`, []string{"mnemonic"}},
		{"같은 이름 속성 두 번", `<input name="a" name="seed">`, []string{"a", "seed"}},
		{"같은 이름 속성 대소문자", `<input NAME=a name='private_key'>`, []string{"a", "private_key"}},
		{"script 안 주석 시작", `<script>var s="<!--";</script><input name="seed">`, []string{"seed"}},
		{"주석 안 script 시작", `<!-- <script> --><input name="a"><script>x</script>`, []string{"a"}},
		{"사용자 정의 요소 script-x", `<script-x><input name="seed">`, []string{"seed"}},
		{"사용자 정의 요소 style-x", `<style-x><textarea name="private"></textarea>`, []string{"private"}},
		{"여러 개", `<form><input name=a><textarea name=b></textarea><input name=c></form>`, []string{"a", "c", "b"}},
	}
	for _, c := range cases {
		got, ok := atSecretFieldNames(c.doc)
		if !ok {
			t.Errorf("%s: 태그 수 교차 검사가 어긋났다", c.name)
		}
		if len(got) == 0 && len(c.want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %q, %q를 기대함", c.name, got, c.want)
		}
	}
}

func TestSecretBadName(t *testing.T) {
	for _, n := range []string{"mnemonic", "SEED", "my_xprv", "Private_key", "PassPhrase", "wallet_seed_words"} {
		if atSecretBadName(n) == "" {
			t.Errorf("%q를 걸러야 한다", n)
		}
	}
	for _, n := range []string{"label", "xpub", "fingerprint", "path", "password", "csrf", "to_address", "q", "cookie_file"} {
		if b := atSecretBadName(n); b != "" {
			t.Errorf("%q는 걸리면 안 된다(%s)", n, b)
		}
	}
	// 문자 참조를 푼 뒤에 견주는 흐름
	names, _ := atSecretFieldNames(`<input NAME = '&#112;assphrase'>`)
	for _, n := range names {
		if atSecretBadName(n) == "" {
			t.Errorf("문자 참조를 푼 이름을 걸러야 한다")
		}
	}
}

func TestSecretPaths(t *testing.T) {
	accts := []atSecretAcct{
		{ID: 1, FirstAddr: "bcrt1qaaa", Utxos: []string{"t1:0", "t2:1"}, Drafts: []int64{7}},
		{ID: 3, Legacy: true, FirstAddr: "mxyz", Utxos: []string{"t3:0"}},
	}
	screens := atSecretPaths(accts, false)
	all := atSecretPaths(accts, true)
	// 화면 목록은 API 목록 안에 그대로 있다
	var fromAll []string
	for _, en := range all {
		if !en.API {
			fromAll = append(fromAll, en.Path)
		}
	}
	var s []string
	for _, en := range screens {
		if en.API {
			t.Fatalf("화면 목록에 API가 있다: %s", en.Path)
		}
		s = append(s, en.Path)
	}
	if !reflect.DeepEqual(s, fromAll) {
		t.Errorf("두 목록의 화면이 어긋났다")
	}
	has := func(p string, want []int) {
		for _, en := range all {
			if en.Path == p {
				if !reflect.DeepEqual(en.Want, want) {
					t.Errorf("%s: 받는 상태 %v, %v를 기대함", p, en.Want, want)
				}
				return
			}
		}
		t.Errorf("%s가 목록에 없다", p)
	}
	has("/", []int{200})
	has("/sync?notice=already", []int{200})
	has("/accounts/1/addresses/search?q=bcrt1qaaa", []int{200})
	has("/send/split?account=1&utxo=t1%3A0", []int{200})
	has("/send/merge?account=1&utxo=t1%3A0&utxo=t2%3A1", []int{200})
	has("/send/drafts/7", []int{200})
	has("/api/drafts/7", []int{200})
	has("/api/fee-rate?account=1", []int{200})
	has("/send?account=3", []int{400})
	has("/send/split?account=3&utxo=t3%3A0", []int{400})
	has("/send/merge?account=3&utxo=t3%3A0", []int{400})
	has("/send?account=1&utxo=t1%3A0", []int{200})
	for _, en := range all {
		if en.Path == "/send?account=3&utxo=t3%3A0" {
			t.Errorf("레거시에는 utxo를 고른 전송 화면을 넣지 않는다")
		}
	}
	// 레거시는 UTXO가 없어도 split, merge를 연다
	for _, en := range atSecretPaths([]atSecretAcct{{ID: 9, Legacy: true, FirstAddr: "m"}}, false) {
		if en.Path == "/send/split?account=9" || en.Path == "/send/merge?account=9" {
			if !reflect.DeepEqual(en.Want, []int{400}) {
				t.Errorf("%s: %v", en.Path, en.Want)
			}
		}
	}
	has("/api/fee-rate?account=3", []int{200, 400})
	has("/api/sync/runs?account=3", []int{200})
	has("/api/sync/status", []int{200})
	for _, en := range all {
		if strings.Contains(en.Path, "notify") {
			t.Errorf("NOTIFY 경로가 들어 있다: %s", en.Path)
		}
	}
}

func TestSecretPickCandidate(t *testing.T) {
	tpub := "tpub-not-real"
	if _, ok := atSecretPickCandidate([]atSecretCandidate{{Tpub: tpub, ScriptType: "native_segwit"}}, map[string]bool{}); ok {
		t.Errorf("확장 키 꼴이 아닌 후보는 고르지 않는다")
	}
	if _, ok := atSecretPickCandidate(nil, nil); ok {
		t.Errorf("후보가 없으면 못 고른다")
	}
}

func TestSecretDiff(t *testing.T) {
	a := atSecretSnapshot{3, `{"x":1}`, "true", `{"enabled":false}`}
	if d := atSecretDiff(a, a); len(d) != 0 {
		t.Errorf("같은 상태인데 %v", d)
	}
	b := a
	b.Accounts, b.Tor = 4, `{"enabled":true}`
	if d := atSecretDiff(a, b); !reflect.DeepEqual(d, []string{"계정 수", "tor"}) {
		t.Errorf("차이 %v", d)
	}
	if atSecretCanon([]byte(`{"b":1, "a":2}`)) != `{"a":2,"b":1}` {
		t.Errorf("정규화가 키를 정렬하지 않았다")
	}
}

func TestSecretValue(t *testing.T) {
	v := atSecretValue{"x", "short", "long", []string{"key"}}
	if v.For("label") != "short" || v.For("username") != "short" || v.For("path") != "long" {
		t.Errorf("칸별 값이 틀렸다")
	}
	if !reflect.DeepEqual(v.secretsFor("path"), []string{"long", "key"}) {
		t.Errorf("비밀 목록이 틀렸다")
	}
}

func TestSecretLeaks(t *testing.T) {
	pass := `p&<>"\x'y`
	mk := func(body string) *Response { return &Response{Header: http.Header{}, Body: []byte(body)} }
	for _, b := range []string{
		pass,
		`{"p":"p\u0026\u003c\u003e\"\\x'y"}`,
		`{"p":"p&<>\"\\x'y"}`,
		html.EscapeString(pass),
		url.QueryEscape(pass),
	} {
		if !atSecretLeaks(mk(b), pass) {
			t.Errorf("%q를 놓쳤다", b)
		}
	}
	r := mk("ok")
	r.Header.Set("X-Test", pass)
	if !atSecretLeaks(r, pass) {
		t.Errorf("헤더의 값을 놓쳤다")
	}
	if atSecretLeaks(mk("nothing"), pass) || atSecretLeaks(mk(pass), "") {
		t.Errorf("없는 값을 있다고 했다")
	}
}

func TestSecretCrossCheckFails(t *testing.T) {
	// 따옴표가 닫히지 않아 태그로 읽히지 않는 input이 있으면 찾은 수와 센 수가 어긋난다.
	if _, ok := atSecretFieldNames(`<input name="seed>`); ok {
		t.Errorf("교차 검사가 어긋남을 알아채지 못했다")
	}
	if _, ok := atSecretFieldNames(`<input name="a"><p>`); !ok {
		t.Errorf("멀쩡한 문서가 어긋났다고 나왔다")
	}
}
