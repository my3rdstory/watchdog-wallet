package web

import (
	"strconv"
	"strings"
	"testing"
)

// 계정 요약과 그 아래 화면은 같은 위쪽 영역(계정 이름, 확정·미확인·합계, 계정 메뉴)을 보인다.
func TestAccountHeadOnSubPages(t *testing.T) {
	e := newUTXOEnv(t, 2)
	e.add(t, "p1", 0, 1000, "r1", 50)
	id := strconv.FormatInt(e.id, 10)
	pages := map[string]string{
		"/accounts/" + id:                         `<a href="/accounts/` + id + `" aria-current="page">요약</a>`,
		e.txPath(""):                              `<a href="/accounts/` + id + `/transactions" aria-current="page">거래 목록</a>`,
		e.listPath(""):                            `<a href="/accounts/` + id + `/utxos" aria-current="page">UTXO 목록</a>`,
		e.checkPath("?kind=reused"):               `<a href="/accounts/` + id + `/utxos/check?kind=reused" aria-current="page">UTXO 점검</a>`,
		"/accounts/" + id + "/addresses?branch=0": `<a href="/accounts/` + id + `/addresses?branch=0" aria-current="page">입금 주소 목록</a>`,
		"/accounts/" + id + "/addresses?branch=1": `<a href="/accounts/` + id + `/addresses?branch=1" aria-current="page">잔돈 주소 목록</a>`,
	}
	for path, tab := range pages {
		r, b := e.getPath(path)
		if r.StatusCode != 200 {
			t.Fatalf("%s: 상태 %d", path, r.StatusCode)
		}
		for _, w := range []string{`class="acct-head"`, `<th scope="row">확정</th>`, `<th scope="row">미확인</th>`, `<th scope="row">합계</th>`,
			`action="/accounts/` + id + `/sync"`, tab} {
			if !strings.Contains(b, w) {
				t.Errorf("%s: %q가 없다", path, w)
			}
		}
		if strings.Count(b, `class="acct-head"`) != 1 || strings.Count(b, "<h1") != 1 {
			t.Errorf("%s: 위쪽 영역이나 h1이 하나가 아니다", path)
		}
	}
}
