package web

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"watchdog-wallet/internal/store"
)

var (
	outRowRe = regexp.MustCompile(`<tr data-outpoint="([^"]*)" data-value-sats="(\d+)" data-confirmations="(-?\d+)">`)
	groupRe  = regexp.MustCompile(`<section data-check-address="([^"]*)" data-utxo-count="(\d+)">`)
)

type utxoEnv struct {
	*addrEnv
}

// newUTXOEnv는 계정 하나를 만들고 cursor_height를 100으로 둔다.
func newUTXOEnv(t *testing.T, n uint32) *utxoEnv {
	t.Helper()
	e := newAcctEnv(t, true)
	id := syncAcct(t, e, n)
	if _, err := e.s.opts.DB.Exec(`UPDATE sync_state SET cursor_height = 100 WHERE account_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	return &utxoEnv{&addrEnv{acctEnv: e, id: id}}
}

func (e *utxoEnv) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.s.opts.DB.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

// add는 출력 하나를 넣는다. height가 0이면 멤풀이다.
func (e *utxoEnv) add(t *testing.T, txid string, vout int, sats int64, addr string, height int) {
	t.Helper()
	var h any
	if height > 0 {
		h = height
	}
	e.exec(t, `INSERT INTO utxos (account_id, txid, vout, value_sats, address, branch, idx, block_height) VALUES (?, ?, ?, ?, ?, 0, 3, ?)`,
		e.id, txid, vout, sats, addr, h)
}

// spend는 출력을 쓴 기록을 넣는다. height가 0이면 멤풀이 쓰는 중이다.
func (e *utxoEnv) spend(t *testing.T, txid string, vout int, height int) {
	t.Helper()
	var h any
	if height > 0 {
		h = height
	}
	e.exec(t, `INSERT INTO spends (account_id, prev_txid, prev_vout, spend_txid, spend_vin, value_sats, address, block_height) VALUES (?, ?, ?, 'sp', 0, 1, 'x', ?)`,
		e.id, txid, vout, h)
}

func (e *utxoEnv) listPath(extra string) string {
	return "/accounts/" + strconv.FormatInt(e.id, 10) + "/utxos" + extra
}

func (e *utxoEnv) checkPath(extra string) string {
	return "/accounts/" + strconv.FormatInt(e.id, 10) + "/utxos/check" + extra
}

func outpoints(body string) []string {
	var out []string
	for _, m := range outRowRe.FindAllStringSubmatch(body, -1) {
		out = append(out, m[1])
	}
	return out
}

func eqStrs(a, b []string) bool { return strings.Join(a, ",") == strings.Join(b, ",") }

func TestUTXOListOrderConfirmationsAndMempoolSpend(t *testing.T) {
	e := newUTXOEnv(t, 0)
	e.add(t, "bb", 0, 1000, "a1", 90)
	e.add(t, "aa", 1, 2000, "a2", 90)
	e.add(t, "aa", 0, 3000, "a3", 90)
	e.add(t, "cc", 0, 4000, "a4", 95)
	e.add(t, "zz", 0, 5000, "a5", 0) // 미확인
	e.add(t, "yy", 0, 6000, "a6", 0)
	e.add(t, "mm", 0, 7000, "a7", 80) // 멤풀이 쓰는 중
	e.add(t, "nn", 0, 8000, "a8", 70) // 블록에서 쓴 출력: 빠진다
	e.spend(t, "mm", 0, 0)
	e.spend(t, "nn", 0, 99)
	r, body := e.getPath(e.listPath(""))
	wantStatus(t, "목록", r, 200)
	want := []string{"yy:0", "zz:0", "cc:0", "aa:0", "aa:1", "bb:0", "mm:0"}
	if got := outpoints(body); !eqStrs(got, want) {
		t.Fatalf("순서 %v, 기대 %v", got, want)
	}
	rows := map[string][]string{}
	for _, m := range outRowRe.FindAllStringSubmatch(body, -1) {
		rows[m[1]] = m
	}
	for op, conf := range map[string]string{"yy:0": "0", "cc:0": "6", "aa:0": "11", "mm:0": "21"} {
		if rows[op][3] != conf {
			t.Fatalf("%s 확인 수 %s, 기대 %s", op, rows[op][3], conf)
		}
	}
	if rows["cc:0"][2] != "4000" {
		t.Fatalf("금액 %s", rows["cc:0"][2])
	}
	if n := strings.Count(body, "미확인 거래가 쓰는 중"); n != 1 {
		t.Fatalf("쓰는 중 표시 %d개", n)
	}
	if !strings.Contains(body, "0.00004000 BTC") || !strings.Contains(body, "4,000 sats") {
		t.Fatal("금액 표기가 없다")
	}
	// API와 같은 집합
	api := e.apiJSON(t, "/api/accounts/"+strconv.FormatInt(e.id, 10)+"/utxos", 200)["utxos"].([]any)
	if len(api) != len(want) {
		t.Fatalf("API %d행", len(api))
	}
	for i, u := range api {
		m := u.(map[string]any)
		if op := fmt.Sprintf("%s:%v", m["txid"], m["vout"]); op != want[i] {
			t.Fatalf("API 순서 %d: %s", i, op)
		}
	}
}

func TestUTXOListDraftLock(t *testing.T) {
	e := newUTXOEnv(t, 0)
	e.add(t, "aa", 0, 1000, "a1", 90)
	e.add(t, "bb", 0, 1000, "a1", 91)
	apiLock := func() map[string]any {
		t.Helper()
		out := map[string]any{}
		list := e.apiJSON(t, "/api/accounts/"+strconv.FormatInt(e.id, 10)+"/utxos", 200)["utxos"].([]any)
		for _, u := range list {
			m := u.(map[string]any)
			out[fmt.Sprintf("%s:%v", m["txid"], m["vout"])] = m["locked_by_draft_id"]
		}
		return out
	}
	e.exec(t, `INSERT INTO drafts (id, account_id, kind, status, fee_rate_x10, vsize_estimate, fee_sats, single_qr, created_at, updated_at) VALUES (7, ?, 'send', 'draft', 10, 100, 100, 1, 'x', 'x')`, e.id)
	e.exec(t, `INSERT INTO draft_inputs (draft_id, account_id, txid, vout, value_sats, branch, idx, active) VALUES (7, ?, 'aa', 0, 1000, 0, 3, 1)`, e.id)
	_, body := e.getPath(e.listPath(""))
	if n := strings.Count(body, "초안 7"); n != 1 {
		t.Fatalf("초안 표시 %d개", n)
	}
	if l := apiLock(); l["aa:0"] != float64(7) || l["bb:0"] != nil {
		t.Fatalf("API locked_by_draft_id %v", l)
	}

	// 전파해 active = 0이 되면 잡은 것이 아니다.
	e.exec(t, `UPDATE draft_inputs SET active = 0`)
	_, body = e.getPath(e.listPath(""))
	if strings.Contains(body, "초안 ") {
		t.Fatal("전파한 초안이 잡은 것으로 보인다")
	}
	if l := apiLock(); l["aa:0"] != nil {
		t.Fatalf("active=0인데 API가 %v", l["aa:0"])
	}

	// 다른 계정의 초안이 같은 outpoint를 잡아도 이 계정에는 보이지 않는다.
	other := syncAcct(t, e.acctEnv, 1)
	e.exec(t, `INSERT INTO drafts (id, account_id, kind, status, fee_rate_x10, vsize_estimate, fee_sats, single_qr, created_at, updated_at) VALUES (8, ?, 'send', 'draft', 10, 100, 100, 1, 'x', 'x')`, other)
	e.exec(t, `INSERT INTO draft_inputs (draft_id, account_id, txid, vout, value_sats, branch, idx, active) VALUES (8, ?, 'aa', 0, 1000, 0, 3, 1)`, other)
	_, body = e.getPath(e.listPath(""))
	if strings.Contains(body, "초안 ") {
		t.Fatal("다른 계정의 초안이 화면에 보인다")
	}
	if l := apiLock(); l["aa:0"] != nil || l["bb:0"] != nil {
		t.Fatalf("다른 계정의 초안이 API에 보인다: %v", l)
	}
}

func TestUTXOListPaging(t *testing.T) {
	e := newUTXOEnv(t, 0)
	for i := 0; i < 25; i++ {
		e.add(t, fmt.Sprintf("t%02d", i), 0, 1000, "a1", 10+i)
	}
	var all []string
	p := e.listPath("")
	pages := 0
	for p != "" {
		r, body := e.getPath(p)
		wantStatus(t, p, r, 200)
		rows := outpoints(body)
		pages++
		if (pages < 3 && len(rows) != 10) || (pages == 3 && len(rows) != 5) {
			t.Fatalf("%d쪽 행 %d", pages, len(rows))
		}
		all = append(all, rows...)
		p = ""
		if m := nextRe.FindStringSubmatch(body); m != nil {
			p = strings.ReplaceAll(m[1], "&amp;", "&")
		} else if pages != 3 {
			t.Fatalf("%d쪽에 다음 쪽 링크가 없다", pages)
		}
	}
	if pages != 3 || len(all) != 25 || all[0] != "t24:0" || all[24] != "t00:0" {
		t.Fatalf("쪽 %d, 행 %d, %v", pages, len(all), all)
	}
	// 정확히 10개면 다음 쪽이 없다.
	e.exec(t, `DELETE FROM utxos WHERE txid >= 't10'`)
	_, body := e.getPath(e.listPath(""))
	if nextRe.MatchString(body) || len(outpoints(body)) != 10 {
		t.Fatal("10개 경계")
	}
	r, body := e.getPath(e.listPath("?page=2"))
	wantStatus(t, "마지막 넘음", r, 200)
	if len(outpoints(body)) != 0 || nextRe.MatchString(body) || strings.Contains(body, `id="form-error"`) {
		t.Fatal("마지막 쪽을 넘은 화면")
	}
	for _, q := range []string{"?page=0", "?page=-1", "?page=x", "?page=", "?page=1.5"} {
		r, body := e.getPath(e.listPath(q))
		wantStatus(t, q, r, 400)
		wantErrDiv(t, q, body, msgPageBad)
		if len(outpoints(body)) != 0 {
			t.Fatalf("%s: 오류 화면에 행이 있다", q)
		}
	}
}

func TestUTXOListSendButtons(t *testing.T) {
	seg := newUTXOEnv(t, 0)
	seg.add(t, "aa", 0, 1000, "a1", 90)
	_, body := seg.getPath(seg.listPath(""))
	for _, w := range []string{`name="utxo" value="aa:0"`, `formaction="/send"`, `formaction="/send/split"`, `formaction="/send/merge"`,
		`<form method="get"`, `name="account" value="` + strconv.FormatInt(seg.id, 10) + `"`} {
		if !strings.Contains(body, w) {
			t.Fatalf("세그윗 계정에 %q가 없다", w)
		}
	}
	leg := newUTXOEnv(t, 2)
	leg.add(t, "aa", 0, 1000, "a1", 90)
	_, body = leg.getPath(leg.listPath(""))
	if strings.Contains(body, "formaction=") || strings.Contains(body, `name="utxo"`) {
		t.Fatal("레거시 계정에 보내기 단추가 있다")
	}
	if len(outpoints(body)) != 1 {
		t.Fatal("레거시 계정도 목록은 보인다")
	}
}

func TestUTXOCheckReused(t *testing.T) {
	e := newUTXOEnv(t, 0)
	// r1: 쓴 출력 1 + 안 쓴 출력 1 -> 포함(행 1)
	e.add(t, "p1", 0, 1000, "r1", 50)
	e.add(t, "p2", 0, 2000, "r1", 51)
	e.spend(t, "p1", 0, 60)
	// r2: 안 쓴 출력 둘, 하나는 멤풀이 쓰는 중 -> 포함(행 1)
	e.add(t, "q1", 0, 9000, "r2", 50)
	e.add(t, "q2", 0, 500, "r2", 0)
	e.spend(t, "q1", 0, 0)
	// r3: 모두 씀 -> 제외
	e.add(t, "s1", 0, 100, "r3", 50)
	e.add(t, "s2", 0, 100, "r3", 50)
	e.spend(t, "s1", 0, 60)
	e.spend(t, "s2", 0, 60)
	// r4: 출력 하나 -> 제외
	e.add(t, "u1", 0, 99999, "r4", 50)
	// r5: 합 3000, 행 둘 (금액 같으면 txid 순)
	e.add(t, "w2", 0, 1500, "r5", 50)
	e.add(t, "w1", 1, 1500, "r5", 50)
	_, body := e.getPath(e.checkPath("?kind=reused"))
	var gs []string
	for _, m := range groupRe.FindAllStringSubmatch(body, -1) {
		gs = append(gs, m[1]+"="+m[2])
	}
	if want := []string{"r5=2", "r1=1", "r2=1"}; !eqStrs(gs, want) { // 합: r5 3000, r1 2000, r2 500
		t.Fatalf("묶음 %v, 기대 %v", gs, want)
	}
	if want := []string{"w1:1", "w2:0", "p2:0", "q2:0"}; !eqStrs(outpoints(body), want) {
		t.Fatalf("행 %v, 기대 %v", outpoints(body), want)
	}
	if strings.Contains(body, "미확인 거래가 쓰는 중") {
		t.Fatal("멤풀이 쓰는 중인 출력이 점검에 있다")
	}
}

func TestUTXOCheckReusedPaging(t *testing.T) {
	e := newUTXOEnv(t, 0)
	for i := 0; i < 12; i++ {
		a := fmt.Sprintf("g%02d", i)
		e.add(t, fmt.Sprintf("x%02d", i), 0, int64(1000+i), a, 50)
		e.add(t, fmt.Sprintf("y%02d", i), 0, 10, a, 50)
	}
	_, body := e.getPath(e.checkPath("?kind=reused"))
	gs := groupRe.FindAllStringSubmatch(body, -1)
	if len(gs) != 10 || gs[0][1] != "g11" || !nextRe.MatchString(body) {
		t.Fatalf("1쪽 묶음 %d", len(gs))
	}
	if m := nextRe.FindStringSubmatch(body); !strings.Contains(m[1], "kind=reused") || !strings.Contains(m[1], "page=2") {
		t.Fatalf("다음 쪽 링크 %q", m[1])
	}
	_, body = e.getPath(e.checkPath("?kind=reused&page=2"))
	if gs = groupRe.FindAllStringSubmatch(body, -1); len(gs) != 2 || nextRe.MatchString(body) {
		t.Fatalf("2쪽 묶음 %d", len(gs))
	}
	r, body := e.getPath(e.checkPath("?kind=reused&page=3"))
	wantStatus(t, "넘음", r, 200)
	if len(groupRe.FindAllString(body, -1)) != 0 {
		t.Fatal("넘은 쪽에 묶음이 있다")
	}
	r, body = e.getPath(e.checkPath("?kind=reused&page=0"))
	wantStatus(t, "page=0", r, 400)
	wantErrDiv(t, "page=0", body, msgPageBad)
}

func TestUTXOCheckBelow(t *testing.T) {
	e := newUTXOEnv(t, 0)
	e.add(t, "a0", 0, 500_000, "a1", 50)
	e.add(t, "a1", 0, 499_999, "a2", 50)
	e.add(t, "a2", 0, 1_000_000, "a3", 50)
	e.add(t, "a3", 0, 999_999, "a4", 0)
	e.add(t, "a4", 0, 100, "a5", 50)
	e.add(t, "a5", 0, 200, "a6", 50) // 멤풀이 쓰는 중: 빠진다
	e.spend(t, "a5", 0, 0)
	e.add(t, "a6", 0, 300, "a7", 50) // 쓴 출력
	e.spend(t, "a6", 0, 60)
	_, body := e.getPath(e.checkPath("?kind=below-500000"))
	if want := []string{"a1:0", "a4:0"}; !eqStrs(outpoints(body), want) {
		t.Fatalf("500000 미만 %v", outpoints(body))
	}
	_, body = e.getPath(e.checkPath("?kind=below-1000000"))
	if want := []string{"a3:0", "a0:0", "a1:0", "a4:0"}; !eqStrs(outpoints(body), want) {
		t.Fatalf("1000000 미만 %v", outpoints(body))
	}
	for _, k := range []string{"reused", "below-1000000", "below-500000"} {
		if !strings.Contains(body, "kind="+k) {
			t.Fatalf("kind=%s 링크가 없다", k)
		}
	}
	// 쪽 나누기
	for i := 0; i < 11; i++ {
		e.add(t, fmt.Sprintf("b%02d", i), 0, int64(10+i), "z", 50)
	}
	_, body = e.getPath(e.checkPath("?kind=below-500000"))
	if len(outpoints(body)) != 10 || !nextRe.MatchString(body) {
		t.Fatal("1쪽")
	}
	_, body = e.getPath(e.checkPath("?kind=below-500000&page=2"))
	if len(outpoints(body)) != 3 || nextRe.MatchString(body) {
		t.Fatalf("2쪽 %d", len(outpoints(body)))
	}
}

func TestUTXOCheckBadKind(t *testing.T) {
	e := newUTXOEnv(t, 0)
	e.add(t, "a0", 0, 100, "a1", 50)
	for _, q := range []string{"", "?kind=", "?kind=below-1", "?kind=Reused", "?kind=NOPE-kind"} {
		r, body := e.getPath(e.checkPath(q))
		wantStatus(t, q, r, 400)
		wantErrDiv(t, q, body, msgCheckKindBad)
		if len(outpoints(body)) != 0 || strings.Contains(body, "NOPE-kind") {
			t.Fatalf("%s: 행이나 넣은 값이 있다", q)
		}
		if !strings.Contains(body, "kind=below-500000") {
			t.Fatal("오가는 링크가 없다")
		}
	}
}

func TestUTXORoutes404AndLinks(t *testing.T) {
	e := newUTXOEnv(t, 0)
	for _, p := range []string{"/accounts/9999/utxos", "/accounts/9999/utxos/check?kind=reused"} {
		r, _ := e.getPath(p)
		wantStatus(t, p, r, 404)
	}
	_, body := e.getPath("/accounts/" + strconv.FormatInt(e.id, 10))
	for _, w := range []string{"/utxos\"", "kind=reused", "kind=below-1000000", "kind=below-500000"} {
		if !strings.Contains(body, w) {
			t.Fatalf("계정 요약에 %q 링크가 없다", w)
		}
	}
	rr := e.do(req{method: "GET", path: e.listPath("")})
	wantLocation(t, "세션 없음", rr, 303, "/login")
	r, _ := e.getPath(e.listPath(""))
	if r.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("no-store가 없다")
	}
	if err := store.MarkDeleting(t.Context(), e.s.opts.DB, e.id); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{e.listPath(""), e.checkPath("?kind=reused"), e.checkPath("?kind=bad")} {
		r, _ := e.getPath(p)
		wantStatus(t, "지우는 중 "+p, r, 404)
	}
	_ = url.Values{}
}
