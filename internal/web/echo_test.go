package web

import (
	"html/template"
	"regexp"
	"strings"
	"testing"
)

var fieldValueRe = regexp.MustCompile(`(?s)(value="[^"]*"|<textarea[^>]*>[^<]*</textarea>)`)

// echoOnlyInField는 v가 입력 칸(value 속성, 글상자) 밖 어디에도 없는지 본다.
// 오류로 다시 그린 폼은 넣은 값을 칸에 채우지만, 오류 문구나 다른 곳에는 되풀이하지 않는다.
func echoOnlyInField(body, v string) bool {
	rest := fieldValueRe.ReplaceAllString(body, "")
	return !strings.Contains(rest, v) && !strings.Contains(rest, template.HTMLEscapeString(v))
}

// 전송 폼은 오류 뒤에도 넣은 받는 주소, 금액, 수수료율, 전부 보내기를 그대로 채운다.
func TestSendFormKeepsInputOnError(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	f := e.form(e.native, "12", "3.5")
	r, body := e.postDraft(f)
	wantStatus(t, "금액 작음", r, 400)
	for _, w := range []string{`name="to_address" value="` + e.dest + `"`, `name="amount_sats" value="12"`, `name="fee_rate_sat_vb" value="3.5"`} {
		if !strings.Contains(body, w) {
			t.Errorf("다시 그린 폼에 %q가 없다", w)
		}
	}
	f = e.form(e.native, "", "abc")
	f.Set("send_max", "1")
	_, body = e.postDraft(f)
	if !strings.Contains(body, `name="send_max" value="1" checked`) || !strings.Contains(body, `name="fee_rate_sat_vb" value="abc"`) {
		t.Error("전부 보내기나 수수료율이 다시 채워지지 않았다")
	}
	// 비밀값이면 모든 칸을 비운다.
	f = e.form(e.native, "1000", "2")
	f.Set("to_address", "xprv9s21ZrQH143K3QTDL4LXw2F7HEK3wJUD2nW2nRk4stbPy6cq3jPPqjiChkVvvNKmPGJxWUtg6LnF5kejMRNNU3TGtRBeJgk33yuGBxrMPHi")
	_, body = e.postDraft(f)
	if strings.Contains(body, `name="amount_sats" value="1000"`) || strings.Contains(body, "xprv9s21") {
		t.Error("비밀값이 들어왔는데 칸을 비우지 않았다")
	}
}
