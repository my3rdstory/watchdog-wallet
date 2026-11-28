package web

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"watchdog-wallet/internal/store"
)

var txRowRe = regexp.MustCompile(`<tr data-txid="([^"]*)" data-net-sats="(-?\d+)" data-fee-sats="(-?\d*)" data-fee-paid-by-sender="(true|false)" data-category="(incoming|outgoing)">`)

func TestFormatBTC(t *testing.T) {
	for _, c := range []struct {
		in   int64
		want string
	}{
		{-3000282, "-0.03000282 BTC"},
		{0, "0.00000000 BTC"},
		{1, "0.00000001 BTC"},
		{-1, "-0.00000001 BTC"},
		{12345678, "0.12345678 BTC"},
		{2100000000000000, "21000000.00000000 BTC"},
		{-2100000000000000, "-21000000.00000000 BTC"},
		{math.MaxInt64, "92233720368.54775807 BTC"},
		{math.MinInt64, "-92233720368.54775808 BTC"},
	} {
		if got := formatBTC(c.in); got != c.want {
			t.Errorf("formatBTC(%d) = %q, 기대 %q", c.in, got, c.want)
		}
	}
}

func (e *utxoEnv) addTx(t *testing.T, txid string, height int, recv, sent, net int64, fee any) {
	t.Helper()
	var h, bt any
	if height > 0 {
		h, bt = height, 1700000000+height
	}
	e.exec(t, `INSERT INTO transactions(account_id,txid,block_height,block_time,received_sats,sent_sats,net_sats,fee_sats,first_seen_at) VALUES(?,?,?,?,?,?,?,?,'2020-01-01T00:00:00Z')`,
		e.id, txid, h, bt, recv, sent, net, fee)
}

func (e *utxoEnv) txPath(extra string) string {
	return "/accounts/" + strconv.FormatInt(e.id, 10) + "/transactions" + extra
}

func txids(body string) []string {
	var out []string
	for _, m := range txRowRe.FindAllStringSubmatch(body, -1) {
		out = append(out, m[1])
	}
	return out
}

func TestTxListOrderAndAttributes(t *testing.T) {
	e := newUTXOEnv(t, 0)
	e.addTx(t, "bb", 90, 5000, 0, 5000, nil)           // 입금, 수수료 모름
	e.addTx(t, "aa", 90, 100, 5000, -3000282, 3000282) // 출금, 내 계정 안에서 옮김
	e.addTx(t, "mz", 0, 800, 0, 800, nil)              // 미확인(거래 ID 역순으로 넣는다)
	e.addTx(t, "mm", 0, 700, 0, 700, nil)              // 미확인
	e.addTx(t, "hi", 95, 100, 2000, -1900, 300)        // 출금
	_, body := e.getPath(e.txPath(""))
	if got := strings.Join(txids(body), ","); got != "mm,mz,hi,aa,bb" {
		t.Fatalf("순서 %s", got)
	}
	rows := map[string][]string{}
	for _, m := range txRowRe.FindAllStringSubmatch(body, -1) {
		rows[m[1]] = m[2:]
	}
	if r := rows["bb"]; r[0] != "5000" || r[1] != "" || r[2] != "true" || r[3] != "incoming" {
		t.Fatalf("bb %v", r)
	}
	if r := rows["aa"]; r[0] != "-3000282" || r[1] != "3000282" || r[2] != "false" || r[3] != "outgoing" {
		t.Fatalf("aa %v", r)
	}
	for _, w := range []string{"-0.03000282 BTC", "-3,000,282 sats", "내 계정 안에서 옮김", "수수료 모름", "보낸 쪽 부담", "미확인", `data-tx-total-count="5"`, "<td>11</td>"} {
		if !strings.Contains(body, w) {
			t.Fatalf("%q가 없다", w)
		}
	}
	if strings.Count(body, "내 계정 안에서 옮김") != 1 {
		t.Fatal("옮김 표시가 한 번이 아니다")
	}
	if strings.Contains(body, "onclick") || strings.Contains(body, "<script>") {
		t.Fatal("스크립트")
	}
}

func TestTxListPagingAndCategory(t *testing.T) {
	e := newUTXOEnv(t, 0)
	for i := 0; i < 25; i++ {
		if i%5 == 0 {
			e.addTx(t, fmt.Sprintf("t%02d", i), 10+i, 100, 600, -500, 500)
		} else {
			e.addTx(t, fmt.Sprintf("t%02d", i), 10+i, 100, 0, 100, nil)
		}
	}
	var all []string
	p := e.txPath("?category=all")
	for n := 1; p != ""; n++ {
		r, body := e.getPath(p)
		wantStatus(t, p, r, 200)
		rows := txids(body)
		if (n < 3 && len(rows) != 10) || (n == 3 && len(rows) != 5) {
			t.Fatalf("%d쪽 행 %d", n, len(rows))
		}
		if !strings.Contains(body, `data-tx-total-count="25"`) {
			t.Fatal("전체 수")
		}
		all = append(all, rows...)
		p = ""
		if m := nextRe.FindStringSubmatch(body); m != nil {
			p = strings.ReplaceAll(m[1], "&amp;", "&")
			if !strings.Contains(p, "category=all") {
				t.Fatalf("다음 쪽에 category가 없다: %s", p)
			}
		} else if n != 3 {
			t.Fatalf("%d쪽에 다음 쪽 링크가 없다", n)
		}
	}
	if len(all) != 25 || all[0] != "t24" || all[24] != "t00" {
		t.Fatalf("%v", all)
	}
	_, body := e.getPath(e.txPath("?category=outgoing"))
	if got := strings.Join(txids(body), ","); got != "t20,t15,t10,t05,t00" || !strings.Contains(body, `data-tx-total-count="5"`) || nextRe.MatchString(body) {
		t.Fatalf("outgoing %s", got)
	}
	_, body = e.getPath(e.txPath("?category=incoming"))
	if len(txids(body)) != 10 || !strings.Contains(body, `data-tx-total-count="20"`) {
		t.Fatal("incoming")
	}
	if m := nextRe.FindStringSubmatch(body); m == nil || !strings.Contains(m[1], "category=incoming") {
		t.Fatal("incoming 다음 쪽")
	}
	// 마지막 쪽 뒤, 10개 경계
	r, body := e.getPath(e.txPath("?page=4"))
	wantStatus(t, "마지막 넘음", r, 200)
	if len(txids(body)) != 0 || nextRe.MatchString(body) || strings.Contains(body, `id="form-error"`) {
		t.Fatal("마지막 쪽 뒤")
	}
	e.exec(t, `DELETE FROM transactions WHERE txid >= 't10'`)
	_, body = e.getPath(e.txPath(""))
	if len(txids(body)) != 10 || nextRe.MatchString(body) {
		t.Fatal("10개 경계")
	}
}

func TestTxListBadQuery(t *testing.T) {
	e := newUTXOEnv(t, 0)
	e.addTx(t, "a0", 50, 100, 0, 100, nil)
	for _, c := range []struct{ q, msg string }{
		{"?page=0", msgPageBad}, {"?page=x", msgPageBad}, {"?page=", msgPageBad}, {"?page=-1", msgPageBad},
		{"?category=", msgCategoryBad}, {"?category=NOPE-cat", msgCategoryBad}, {"?category=Incoming", msgCategoryBad},
	} {
		r, body := e.getPath(e.txPath(c.q))
		wantStatus(t, c.q, r, 400)
		wantErrDiv(t, c.q, body, c.msg)
		if len(txids(body)) != 0 || strings.Contains(body, "NOPE-cat") {
			t.Fatalf("%s: 행이나 넣은 값이 있다", c.q)
		}
	}
}

func TestTxRoutes404AndLinks(t *testing.T) {
	e := newUTXOEnv(t, 0)
	r, _ := e.getPath("/accounts/9999/transactions")
	wantStatus(t, "없는 계정", r, 404)
	_, body := e.getPath("/accounts/" + strconv.FormatInt(e.id, 10))
	if !strings.Contains(body, `href="/accounts/`+strconv.FormatInt(e.id, 10)+`/transactions"`) {
		t.Fatal("계정 요약에 거래 목록 링크가 없다")
	}
	rr := e.do(req{method: "GET", path: e.txPath("")})
	wantLocation(t, "세션 없음", rr, 303, "/login")
	r, _ = e.getPath(e.txPath(""))
	if r.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("no-store가 없다")
	}
	if err := store.MarkDeleting(t.Context(), e.s.opts.DB, e.id); err != nil {
		t.Fatal(err)
	}
	r, _ = e.getPath(e.txPath(""))
	wantStatus(t, "지우는 중", r, 404)
}

func TestTxListMatchesAPI(t *testing.T) {
	e := newUTXOEnv(t, 0)
	e.addTx(t, "aa", 90, 100, 5000, -3000282, 3000282)
	e.addTx(t, "bb", 91, 5000, 0, 5000, nil)
	e.addTx(t, "cc", 0, 100, 900, -800, 800)
	_, body := e.getPath(e.txPath(""))
	api := e.apiJSON(t, "/api/accounts/"+strconv.FormatInt(e.id, 10)+"/transactions", 200)["transactions"].([]any)
	html := txRowRe.FindAllStringSubmatch(body, -1)
	if len(api) != 3 || len(html) != 3 {
		t.Fatalf("행 %d, %d", len(api), len(html))
	}
	for i, a := range api {
		o := a.(map[string]any)
		h := html[i]
		fee := ""
		if o["fee_sats"] != nil {
			fee = strconv.FormatInt(int64(o["fee_sats"].(float64)), 10)
		}
		if o["txid"] != h[1] || strconv.FormatInt(int64(o["net_sats"].(float64)), 10) != h[2] || fee != h[3] ||
			strconv.FormatBool(o["fee_paid_by_sender"].(bool)) != h[4] || o["category"] != h[5] {
			t.Fatalf("행 %d가 다르다: %v %v", i, o, h)
		}
	}
}
