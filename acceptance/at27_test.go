package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestResolvePageHref(t *testing.T) {
	cases := []struct{ cur, href, want string }{
		{"/accounts/1/addresses?branch=0&page=1", "/accounts/1/addresses?branch=0&page=2", "/accounts/1/addresses?branch=0&page=2"},
		{"/accounts/1/addresses?branch=0&page=1", "?branch=0&page=2", "/accounts/1/addresses?branch=0&page=2"},
		{"/accounts/1/addresses?branch=0&page=1", "addresses?page=2", "/accounts/1/addresses?page=2"},
		{"/accounts/1/utxos?page=1", "http://127.0.0.1:9/accounts/1/utxos?kind=a%20b&page=2", "/accounts/1/utxos?kind=a%20b&page=2"},
	}
	for _, c := range cases {
		got, err := resolvePageHref(c.cur, c.href)
		if err != nil || got != c.want {
			t.Errorf("%q + %q = %q, %v; 기대 %q", c.cur, c.href, got, err, c.want)
		}
	}
	if _, err := resolvePageHref("/a?page=1", "/a%zz?page=2"); err == nil {
		t.Error("잘못된 href는 오류여야 한다")
	}
}

func TestNextPageHref(t *testing.T) {
	if _, found, err := nextPageHref(`<a href="/x">x</a>`); found || err != nil {
		t.Fatal("요소가 없으면 found가 거짓")
	}
	h, found, err := nextPageHref(`<a data-page-next href="/a?x=1&amp;page=2">다음</a>`)
	if !found || err != nil || h != "/a?x=1&page=2" {
		t.Fatalf("&amp;를 풀어야 한다: %q %v %v", h, found, err)
	}
	_, _, err = nextPageHref(`<a data-page-next href="/a?page=2">1</a><a data-page-next href="/a?page=2">2</a>`)
	if err != nil {
		t.Fatalf("같은 href 둘은 허용: %v", err)
	}
	if _, _, err = nextPageHref(`<a data-page-next href="/a?page=2">1</a><a data-page-next href="/a?page=3">2</a>`); err == nil {
		t.Fatal("다른 href 둘은 실패여야 한다")
	}
	if _, found, err = nextPageHref(`<a data-page-next>1</a>`); !found || err == nil {
		t.Fatal("href 없는 요소는 실패여야 한다")
	}
}

func fakeSite(pages int) fetchFn {
	return func(path string) (int, string, error) {
		var n int
		fmt.Sscanf(path[strings.Index(path, "page=")+5:], "%d", &n)
		if n < 1 || n > pages {
			return 404, "", nil
		}
		if n == pages {
			return 200, "<p>끝</p>", nil
		}
		return 200, fmt.Sprintf(`<a data-page-next href="?page=%d">다음</a>`, n+1), nil
	}
}

func TestCrawlPages(t *testing.T) {
	pages, err := crawlPages(fakeSite(4), "/l?page=1", 100)
	if err != nil || len(pages) != 4 {
		t.Fatalf("네 쪽이어야 한다: %d %v", len(pages), err)
	}
	if _, err := crawlPages(fakeSite(4), "/l?page=1", 3); err == nil {
		t.Fatal("상한을 넘으면 실패")
	}
	loop := func(string) (int, string, error) { return 200, `<a data-page-next href="/l?page=1">x</a>`, nil }
	if _, err := crawlPages(loop, "/l?page=1", 100); err == nil {
		t.Fatal("되돌아오는 링크는 실패")
	}
	bad := func(string) (int, string, error) { return 500, "", nil }
	if _, err := crawlPages(bad, "/l?page=1", 100); err == nil {
		t.Fatal("200이 아니면 실패")
	}
}

func TestJudgePageShape(t *testing.T) {
	if err := judgePageShape([]int{10, 10, 3}); err != nil {
		t.Fatal(err)
	}
	if err := judgePageShape([]int{10}); err != nil {
		t.Fatal(err)
	}
	if err := judgePageShape([]int{10, 9, 3}); err == nil {
		t.Fatal("가운데 쪽이 10개가 아니면 실패")
	}
	if err := judgePageShape([]int{10, 0}); err == nil {
		t.Fatal("빈 마지막 쪽은 실패")
	}
	if err := judgePageShape([]int{11}); err == nil {
		t.Fatal("11행은 실패")
	}
	if err := judgePageShape(nil); err == nil {
		t.Fatal("쪽이 없으면 실패")
	}
}

func TestParseAddrRows(t *testing.T) {
	doc := `<tr data-index="0" data-address="a0" data-used="true"></tr><tr data-address="a1" data-index="1" data-used="false"></tr>`
	rows, err := parseAddrRows(doc)
	if err != nil || len(rows) != 2 || rows[1].Address != "a1" || rows[1].Index != 1 || rows[0].Used != "true" {
		t.Fatalf("%+v %v", rows, err)
	}
	if _, err := parseAddrRows(`<tr data-address="a0" data-used="true"></tr>`); err == nil {
		t.Fatal("data-index가 없으면 오류")
	}
	if _, err := parseAddrRows(`<tr data-address="a0" data-index="0"></tr>`); err == nil {
		t.Fatal("data-used가 없으면 오류")
	}
}

func TestCompareAddrRows(t *testing.T) {
	want := []string{"a0", "a1", "a2"}
	used := map[string]bool{"a1": true}
	good := []addrRow{{0, "a0", "false"}, {1, "a1", "true"}, {2, "a2", "false"}}
	if bad := compareAddrRows(good, want, used); len(bad) != 0 {
		t.Fatalf("어긋남이 없어야 한다: %v", bad)
	}
	if bad := compareAddrRows(good[:2], want, used); len(bad) == 0 {
		t.Fatal("길이가 다르면 어긋남")
	}
	swapped := []addrRow{{0, "a0", "false"}, {2, "a2", "true"}, {1, "a1", "false"}}
	if bad := compareAddrRows(swapped, want, used); len(bad) < 3 {
		t.Fatalf("번호, 주소, 사용 여부 어긋남이 나와야 한다: %v", bad)
	}
	weird := []addrRow{{0, "a0", "false"}, {1, "a1", "1"}, {2, "a2", "false"}}
	if bad := compareAddrRows(weird, want, used); len(bad) != 1 {
		t.Fatalf("true/false 밖의 값은 어긋남: %v", bad)
	}
	if bad := compareAddrRows(good, want, nil); len(bad) != 0 {
		t.Fatalf("used가 nil이면 사용 여부를 보지 않는다: %v", bad)
	}
	many := make([]addrRow, 20)
	w := make([]string, 20)
	for i := range many {
		many[i] = addrRow{int64(i), "x", "false"}
		w[i] = fmt.Sprintf("w%d", i)
	}
	if bad := compareAddrRows(many, w, nil); len(bad) > maxShown+2 {
		t.Fatalf("처음 몇 개만 보여야 한다: %d", len(bad))
	}
}

func TestAddrsFromDecoded(t *testing.T) {
	js := `{"amount":-0.1,"decoded":{"vout":[{"value":0.5,"scriptPubKey":{"address":"x1"}},{"value":0,"scriptPubKey":{"type":"nulldata"}},{"value":1,"scriptPubKey":{"address":"x2"}}]}}`
	got, err := addrsFromDecoded(js)
	if err != nil || len(got) != 2 || got[0] != "x1" || got[1] != "x2" {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := addrsFromDecoded(`{"amount":1}`); err == nil {
		t.Fatal("decoded가 없으면 오류")
	}
}

func TestUniqueTxids(t *testing.T) {
	got, err := uniqueTxids(`[{"txid":"a","vout":0},{"txid":"b"},{"txid":"a","vout":1}]`)
	if err != nil || len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := uniqueTxids(`[{"vout":0}]`); err == nil {
		t.Fatal("txid가 없으면 오류")
	}
}

func TestJudgeSearch(t *testing.T) {
	ok := `<div data-search-result data-branch="0" data-index="2600"></div>`
	if err := judgeSearchHit(ok, 0, 2600); err != nil {
		t.Fatal(err)
	}
	if err := judgeSearchHit(ok, 1, 2600); err == nil {
		t.Fatal("갈래가 다르면 실패")
	}
	if err := judgeSearchHit(ok, 0, 2601); err == nil {
		t.Fatal("번호가 다르면 실패")
	}
	if err := judgeSearchHit(`<div data-search-result></div>`, 0, 0); err == nil {
		t.Fatal("속성이 없으면 실패")
	}
	if err := judgeSearchHit(`<p>없음</p>`, 0, 0); err == nil {
		t.Fatal("요소가 없으면 실패")
	}
	if err := judgeSearchNotMine(`<div data-search-result data-not-mine="true"></div>`); err != nil {
		t.Fatal(err)
	}
	if err := judgeSearchNotMine(`<div data-search-result data-not-mine="false"></div>`); err == nil {
		t.Fatal("true가 아니면 실패")
	}
	if err := judgeSearchNotMine(`<div data-search-result></div>`); err == nil {
		t.Fatal("표지가 없으면 실패")
	}
}

func passes27(t *testing.T, js string) []passItem {
	t.Helper()
	var p []passItem
	if err := json.Unmarshal([]byte(js), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPassesCoverBackfill(t *testing.T) {
	p := passes27(t, `[{"kind":"scan","from_height":0,"to_height":9},
		{"kind":"backfill","external":[2500,3100],"internal":null,"from_height":0,"to_height":9}]`)
	if !passesCoverBackfill(p, 2600) || !passesCoverBackfill(p, 2500) || !passesCoverBackfill(p, 3100) {
		t.Fatal("경계를 포함해야 한다")
	}
	if passesCoverBackfill(p, 2499) || passesCoverBackfill(p, 3101) {
		t.Fatal("범위 밖은 아니다")
	}
	for _, js := range []string{
		`[{"kind":"backfill","external":null,"internal":[0,5000]}]`,
		`[{"kind":"scan","external":[0,5000]}]`,
		`[{"kind":"backfill","external":[1,2,3]}]`,
		`[{"kind":"backfill"}]`,
	} {
		if passesCoverBackfill(passes27(t, js), 2600) {
			t.Errorf("해당 없음이어야 한다: %s", js)
		}
	}
}

func TestSearchRunsCover(t *testing.T) {
	cover := passes27(t, `[{"kind":"backfill","external":[2000,3000]}]`)
	runs := []runInfo{{ID: 1, Trigger: "manual", Passes: cover}}
	if has, cov := searchRunsCover(runs, 2600); has || cov {
		t.Fatal("search 실행이 없으면 둘 다 거짓(다른 trigger의 backfill은 세지 않는다)")
	}
	runs = append(runs, runInfo{ID: 2, Trigger: "search"})
	if has, cov := searchRunsCover(runs, 2600); !has || cov {
		t.Fatal("search 실행은 있으나 backfill이 없다")
	}
	runs = append(runs, runInfo{ID: 3, Trigger: "search", Passes: cover})
	if has, cov := searchRunsCover(runs, 2600); !has || !cov {
		t.Fatal("search 실행의 backfill이 2600을 덮는다")
	}
}

func TestCollectUTXORows(t *testing.T) {
	doc := `<tr data-outpoint="aa:0" data-value-sats="400000" data-confirmations="3"><td>x</td></tr>
<tr data-outpoint="bb:1" data-value-sats="700000" data-confirmations="0"></tr>`
	m, err := collectUTXORows([]string{doc}, true, true)
	if err != nil || len(m) != 2 || m["aa:0"].Sats != 400000 || m["bb:1"].Conf != 0 {
		t.Fatalf("%v %v", m, err)
	}
	if _, err := collectUTXORows([]string{doc, doc}, true, true); err == nil {
		t.Error("쪽을 넘나드는 중복은 실패여야 한다")
	}
	if _, err := collectUTXORows([]string{`<tr data-outpoint="a:0" data-value-sats="1.5" data-confirmations="1">`}, true, true); err == nil {
		t.Error("정수가 아닌 금액은 실패여야 한다")
	}
	if _, err := collectUTXORows([]string{`<tr data-outpoint="a:0" data-value-sats="1">`}, true, true); err == nil {
		t.Error("data-confirmations 없음은 실패여야 한다")
	}
	if m, err := collectUTXORows([]string{`<tr data-outpoint="a:0">`}, false, false); err != nil || len(m) != 1 {
		t.Errorf("금액을 요구하지 않으면 통과: %v %v", m, err)
	}
}

func TestDiffValueMaps(t *testing.T) {
	a := map[string]int64{"x:0": 1, "y:1": 2}
	if d := diffValueMaps(a, map[string]int64{"x:0": 1, "y:1": 2}, "가", "나"); len(d) != 0 {
		t.Errorf("같으면 어긋남이 없어야 한다: %v", d)
	}
	if d := diffValueMaps(a, map[string]int64{"x:0": 1}, "가", "나"); len(d) != 1 {
		t.Errorf("가에만 있음 하나: %v", d)
	}
	if d := diffValueMaps(a, map[string]int64{"x:0": 1, "y:1": 3, "z:2": 1}, "가", "나"); len(d) != 2 {
		t.Errorf("나에만 있음과 금액 어긋남: %v", d)
	}
	if d := keySetDiff(map[string]bool{"a": true}, map[string]bool{"a": true, "b": true}, "가", "나"); len(d) != 1 {
		t.Errorf("집합 차이: %v", d)
	}
}

func TestJudgeReusedGroup(t *testing.T) {
	doc := `<section data-check-address="addrA" data-utxo-count="2"></section><section data-check-address="addrB" data-utxo-count="x"></section><section data-check-address="addrC" data-utxo-count="1"></section>`
	g := parseCheckGroups(doc)
	if len(g) != 3 {
		t.Fatalf("묶음 3개: %v", g)
	}
	if err := judgeReusedGroup(g, "addrA", 2); err != nil {
		t.Error(err)
	}
	for _, a := range []string{"addrB", "addrC", "addrZ"} {
		if err := judgeReusedGroup(g, a, 2); err == nil {
			t.Errorf("%s는 실패여야 한다", a)
		}
	}
}

func TestBelowSet(t *testing.T) {
	u := map[string]int64{"a:0": 499_999, "b:0": 500_000, "c:0": 999_999, "d:0": 1_000_000}
	if s := belowSet(u, 500_000); len(s) != 1 || !s["a:0"] {
		t.Errorf("500000 미만: %v", s)
	}
	if s := belowSet(u, 1_000_000); len(s) != 3 || s["d:0"] {
		t.Errorf("1000000 미만: %v", s)
	}
}
