package web

import (
	"bytes"
	"html/template"
	"strings"
	"testing"

	appweb "watchdog-wallet/web"
)

func TestExplorerTxURL(t *testing.T) {
	id := strings.Repeat("ab", 32)
	for _, c := range []struct{ net, txid, want string }{
		{"mainnet", id, "https://mempool.space/tx/" + id},
		{"testnet4", id, "https://mempool.space/testnet4/tx/" + id},
		{"signet", id, ""},
		{"mainnet", "tx1", ""},
		{"mainnet", strings.ToUpper(id), ""},
		{"mainnet", id + `"><script>`, ""},
	} {
		if got := explorerTxURL(c.net, c.txid); got != c.want {
			t.Errorf("%s %q: %q, 바라는 값 %q", c.net, c.txid, got, c.want)
		}
	}
}

// 거래 ID 조각은 메인넷과 testnet4에서 새 탭 링크이고, 그 밖의 네트워크 이름에서는 글자만이다.
func TestTxidPartial(t *testing.T) {
	id := strings.Repeat("0f", 32)
	render := func(network string) string {
		s := &server{opts: Options{Network: network}}
		tp := template.Must(template.New("layout.html").Funcs(s.pageFuncs()).ParseFS(appweb.FS, "templates/layout.html"))
		var b bytes.Buffer
		if err := tp.ExecuteTemplate(&b, "txid", id); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	got := render("testnet4")
	for _, w := range []string{`href="https://mempool.space/testnet4/tx/` + id + `"`, `target="_blank"`, `rel="noopener noreferrer"`, `referrerpolicy="no-referrer"`, `<code>` + id + `</code>`} {
		if !strings.Contains(got, w) {
			t.Errorf("testnet4 링크에 %q가 없다: %s", w, got)
		}
	}
	if !strings.Contains(render("mainnet"), `href="https://mempool.space/tx/`+id+`"`) {
		t.Error("메인넷 링크가 틀리다")
	}
	if got := render("signet"); got != `<code>`+id+`</code>` {
		t.Errorf("그 밖의 네트워크는 글자만: %s", got)
	}
}
