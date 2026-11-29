package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
)

// 7.5절 ADDR 표 가운데 AT-ADDR-01~03: 주소 목록과 주소 검색. AT-ADDR-04~06은 아래쪽.
//
// 실패 문구에는 RPC 비밀번호, 세션 쿠키, HTML 본문 전체를 넣지 않는다(속성 값만).

func init() {
	register(Test{"AT-ADDR-01", "ADDR", "계정마다 입금 주소 목록의 모든 쪽을 넘겨 파생 결과, 사용 여부와 견준다", atAddr01})
	register(Test{"AT-ADDR-02", "ADDR", "계정마다 잔돈 주소 목록으로 같은 시험", atAddr02})
	register(Test{"AT-ADDR-03", "ADDR", "A1 주소 검색 다섯 가지, 다른 주소 POST 400, 범위 넓히기 303과 되짚기", atAddr03})
	register(Test{"AT-ADDR-04", "ADDR", "계정마다 UTXO 목록의 모든 쪽을 C1 집합과 정답 지갑 확인 수에 견준다", atAddr04})
	register(Test{"AT-ADDR-05", "ADDR", "A1 입금 주소 8번에 0.03, 0.04 BTC를 따로 보낸 뒤 재사용 점검", atAddr05})
	register(Test{"AT-ADDR-06", "ADDR", "A1의 500,000, 1,000,000 sats 미만 점검 목록을 UTXO 집합에 견준다", atAddr06})
}

// ---- 쪽 넘기기 공통 도우미(AT-ADDR-04~06도 쓴다) ----

// maxPages는 쪽 넘기기의 쪽 수 상한이다(무한 루프 방지).
const maxPages = 5000

// fetchFn은 경로+쿼리를 GET해 상태와 본문을 돌려준다.
type fetchFn func(path string) (status int, body string, err error)

// nextPageHref는 data-page-next가 붙은 요소의 href를 돌려준다. 요소가 없으면 found가 거짓이다.
// 요소가 둘 이상이면 href가 모두 같아야 하고, href가 없는 요소가 있으면 오류다.
func nextPageHref(doc string) (href string, found bool, err error) {
	tags := startTagsWithAttr(doc, "data-page-next")
	if len(tags) == 0 {
		return "", false, nil
	}
	for i, m := range tags {
		h, ok := m["href"]
		if !ok || h == "" {
			return "", true, fmt.Errorf("data-page-next 요소에 href가 없다")
		}
		if i == 0 {
			href = h
		} else if h != href {
			return "", true, fmt.Errorf("data-page-next 요소의 href가 서로 다르다: %q, %q", href, h)
		}
	}
	return href, true, nil
}

// resolvePageHref는 지금 요청 경로 cur 기준으로 href를 풀어 경로와 쿼리만 돌려준다.
func resolvePageHref(cur, href string) (string, error) {
	base, err := url.Parse(cur)
	if err != nil {
		return "", fmt.Errorf("지금 경로 해석 실패: %v", err)
	}
	ref, err := url.Parse(href)
	if err != nil {
		return "", fmt.Errorf("href %q 해석 실패: %v", href, err)
	}
	u := base.ResolveReference(ref)
	if u.EscapedPath() == "" {
		return "", fmt.Errorf("href %q의 경로가 비었다", href)
	}
	out := u.EscapedPath()
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	return out, nil
}

// crawlPages는 first(page=1을 붙인 경로)부터 data-page-next 링크를 따라 모든 쪽의 본문을 모은다.
// 쪽마다 응답은 200이어야 하고, data-page-next 요소가 없는 쪽에서 멈춘다.
func crawlPages(fetch fetchFn, first string, limit int) ([]string, error) {
	var pages []string
	seen := map[string]bool{}
	cur := first
	for {
		if seen[cur] {
			return pages, fmt.Errorf("쪽 링크가 되돌아온다: %s", cur)
		}
		seen[cur] = true
		if len(pages) >= limit {
			return pages, fmt.Errorf("쪽이 %d개를 넘는다(마지막 쪽이 끝나지 않는다)", limit)
		}
		st, body, err := fetch(cur)
		if err != nil {
			return pages, fmt.Errorf("GET %s: %v", cur, err)
		}
		if st != 200 {
			return pages, fmt.Errorf("GET %s: 응답 상태 %d, 200을 기대함", cur, st)
		}
		pages = append(pages, body)
		href, found, err := nextPageHref(body)
		if err != nil {
			return pages, fmt.Errorf("%d쪽(%s): %v", len(pages), cur, err)
		}
		if !found {
			return pages, nil
		}
		next, err := resolvePageHref(cur, href)
		if err != nil {
			return pages, fmt.Errorf("%d쪽(%s): %v", len(pages), cur, err)
		}
		cur = next
	}
}

// crawlApp은 e.HTTP(앞 영역 테스트가 남긴 세션)로 crawlPages를 돌린다.
func crawlApp(e *Env, first string) ([]string, error) {
	return crawlPages(func(p string) (int, string, error) {
		r, err := e.HTTP.Get(p)
		if err != nil {
			return 0, "", err
		}
		return r.Status, r.Text(), nil
	}, first, maxPages)
}

// ---- 주소 목록 판정 ----

type addrRow struct {
	Index   int64
	Address string
	Used    string // "true" 또는 "false"
}

// parseAddrRows는 한 쪽에서 data-address를 가진 행을 문서 순서로 읽는다.
func parseAddrRows(doc string) ([]addrRow, error) {
	var rows []addrRow
	for _, m := range startTagsWithAttr(doc, "data-address") {
		idx, err := attrInt(m, "data-index")
		if err != nil {
			return nil, fmt.Errorf("행 %q: %v", m["data-address"], err)
		}
		used, ok := m["data-used"]
		if !ok {
			return nil, fmt.Errorf("행 %q: data-used가 없다", m["data-address"])
		}
		rows = append(rows, addrRow{Index: idx, Address: m["data-address"], Used: used})
	}
	return rows, nil
}

// judgePageShape는 쪽마다 행 수를 본다: 마지막 쪽 전까지 10개, 마지막 쪽은 1~10개.
// (마지막 쪽 전까지 data-page-next가 있고 마지막 쪽에는 없다는 것은 crawlPages가 쪽 넘기기로 보장한다.)
func judgePageShape(counts []int) error {
	if len(counts) == 0 {
		return fmt.Errorf("쪽이 하나도 없다")
	}
	for i, n := range counts {
		last := i == len(counts)-1
		if !last && n != 10 {
			return fmt.Errorf("%d쪽(마지막 쪽 아님)의 행이 %d개, 10개를 기대함", i+1, n)
		}
		if last && (n < 1 || n > 10) {
			return fmt.Errorf("마지막 쪽(%d쪽)의 행이 %d개, 1~10개를 기대함", i+1, n)
		}
	}
	return nil
}

const maxShown = 5

// compareAddrRows는 목록(번호 순서대로)을 기대 주소 목록과 견주고 처음 몇 개의 어긋남을 돌려준다.
// want[i]는 번호 i의 주소다. used가 nil이 아니면 data-used도 (주소 ∈ used)와 견준다.
func compareAddrRows(rows []addrRow, want []string, used map[string]bool) []string {
	var bad []string
	if len(rows) != len(want) {
		bad = append(bad, fmt.Sprintf("행 수 %d, 기대 %d", len(rows), len(want)))
	}
	n := len(rows)
	if len(want) < n {
		n = len(want)
	}
	idxBad, addrBad, usedBad := 0, 0, 0
	for i := 0; i < n; i++ {
		r := rows[i]
		if r.Index != int64(i) {
			if idxBad++; idxBad <= maxShown {
				bad = append(bad, fmt.Sprintf("%d번째 행의 번호 %d, 기대 %d", i, r.Index, i))
			}
		}
		if r.Address != want[i] {
			if addrBad++; addrBad <= maxShown {
				bad = append(bad, fmt.Sprintf("번호 %d의 주소 %q, 기대 %q", i, r.Address, want[i]))
			}
		}
	}
	if used != nil {
		for _, r := range rows {
			if r.Used != "true" && r.Used != "false" {
				if usedBad++; usedBad <= maxShown {
					bad = append(bad, fmt.Sprintf("번호 %d의 data-used %q, true 또는 false를 기대함", r.Index, r.Used))
				}
				continue
			}
			if (r.Used == "true") != used[r.Address] {
				if usedBad++; usedBad <= maxShown {
					bad = append(bad, fmt.Sprintf("번호 %d의 data-used %s, 기대 %t", r.Index, r.Used, used[r.Address]))
				}
			}
		}
	}
	for _, c := range []struct {
		name string
		n    int
	}{{"번호", idxBad}, {"주소", addrBad}, {"data-used", usedBad}} {
		if c.n > maxShown {
			bad = append(bad, fmt.Sprintf("%s 어긋남이 모두 %d개", c.name, c.n))
		}
	}
	return bad
}

// addrsFromDecoded는 gettransaction <txid> true true 결과의 decoded.vout[].scriptPubKey.address를 모은다.
// 주소가 없는 출력(OP_RETURN 등)은 건너뛴다. 금액은 읽지 않는다.
func addrsFromDecoded(js string) ([]string, error) {
	var tx struct {
		Decoded *struct {
			Vout []struct {
				ScriptPubKey struct {
					Address string `json:"address"`
				} `json:"scriptPubKey"`
			} `json:"vout"`
		} `json:"decoded"`
	}
	if err := DecodeJSON(js, &tx); err != nil {
		return nil, err
	}
	if tx.Decoded == nil {
		return nil, fmt.Errorf("decoded가 없다")
	}
	var out []string
	for _, v := range tx.Decoded.Vout {
		if v.ScriptPubKey.Address != "" {
			out = append(out, v.ScriptPubKey.Address)
		}
	}
	return out, nil
}

// uniqueTxids는 listtransactions 결과에서 거래 ID를 중복 없이, 처음 나온 순서로 모은다.
func uniqueTxids(js string) ([]string, error) {
	var list []struct {
		Txid string `json:"txid"`
	}
	if err := DecodeJSON(js, &list); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, t := range list {
		if t.Txid == "" {
			return nil, fmt.Errorf("txid가 없는 항목이 있다")
		}
		if !seen[t.Txid] {
			seen[t.Txid] = true
			out = append(out, t.Txid)
		}
	}
	return out, nil
}

// answerUsedSet은 7.5절 AT-ADDR-01의 집합 U다: 정답 지갑 listtransactions "*" 100000 0 true의 거래 ID마다
// gettransaction <txid> true true의 decoded.vout 주소를 모은다. listreceivedbyaddress는 쓰지 않는다.
// 01과 02가 각자 한 번씩 만든다(같은 상태이면 결과가 같다).
func answerUsedSet(c *CLI) (map[string]bool, error) {
	out, err := c.WalletCall(WalletAnswer, "listtransactions", "*", "100000", "0", "true")
	if err != nil {
		return nil, err
	}
	txids, err := uniqueTxids(out)
	if err != nil {
		return nil, fmt.Errorf("listtransactions 결과: %v", err)
	}
	set := map[string]bool{}
	for _, id := range txids {
		g, err := c.WalletCall(WalletAnswer, "gettransaction", id, "true", "true")
		if err != nil {
			return nil, err
		}
		addrs, err := addrsFromDecoded(g)
		if err != nil {
			return nil, fmt.Errorf("gettransaction %s: %v", id, err)
		}
		for _, a := range addrs {
			set[a] = true
		}
	}
	return set, nil
}

// currentAccountIDs는 e.AccountIDs(A1~A3의 지금 ID)가 /api/accounts에 모두 있는지 대조하고 ID 목록을 돌려준다.
func currentAccountIDs(e *Env) ([]int64, []int, error) {
	ids64, ids, err := accountIDList(e)
	if err != nil {
		return nil, nil, err
	}
	live, err := e.accountIDs()
	if err != nil {
		return nil, nil, err
	}
	have := map[int]bool{}
	for _, id := range live {
		have[id] = true
	}
	for i, id := range ids {
		if !have[id] {
			return nil, nil, fmt.Errorf("/api/accounts에 A%d(계정 %d)가 없다", i+1, id)
		}
	}
	return ids64, ids, nil
}

// acctDescs는 계정 객체에서 descriptor 문자열과 keep_end를 읽는다.
type acctDescs struct {
	Descriptors struct {
		External string `json:"external"`
		Internal string `json:"internal"`
	} `json:"descriptors"`
	Sync struct {
		KeepEnd syncBranches `json:"keep_end"`
	} `json:"sync"`
}

func getAcctDescs(e *Env, id int64) (*acctDescs, error) {
	var a acctDescs
	if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d", id), &a); err != nil {
		return nil, err
	}
	return &a, nil
}

func (a *acctDescs) desc(branch int) string {
	if branch == 0 {
		return a.Descriptors.External
	}
	return a.Descriptors.Internal
}

func branchName(b int) string { return []string{"입금", "잔돈"}[b] }

// ---- AT-ADDR-01, AT-ADDR-02 ----

func atAddr01(e *Env) Result { return addressListTest(e, 0) }
func atAddr02(e *Env) Result { return addressListTest(e, 1) }

func addressListTest(e *Env, branch int) Result {
	ids64, ids, err := currentAccountIDs(e)
	if err != nil {
		return Fail("%v", err)
	}
	if err := e.WaitSync(ids); err != nil {
		return Fail("W: %v", err)
	}
	used, err := answerUsedSet(e.CLI)
	if err != nil {
		return Fail("정답 지갑 주소 집합: %v", err)
	}
	var bad []string
	for i, id := range ids64 {
		who := fmt.Sprintf("A%d(계정 %d) %s 주소", i+1, id, branchName(branch))
		acct, err := getAcctDescs(e, id)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: %v", who, err))
			continue
		}
		keepEnd, err := acct.Sync.KeepEnd.branch(branch).req("sync.keep_end." + []string{"external", "internal"}[branch])
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: %v", who, err))
			continue
		}
		var want []string
		if err := e.CLI.JSON(CallOpts{}, &want, "deriveaddresses", acct.desc(branch), fmt.Sprintf("[0,%d]", keepEnd)); err != nil {
			bad = append(bad, fmt.Sprintf("%s: deriveaddresses: %v", who, err))
			continue
		}
		pages, err := crawlApp(e, fmt.Sprintf("/accounts/%d/addresses?branch=%d&page=1", id, branch))
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: %v", who, err))
			continue
		}
		var rows []addrRow
		var counts []int
		parseErr := false
		for pi, p := range pages {
			r, err := parseAddrRows(p)
			if err != nil {
				bad = append(bad, fmt.Sprintf("%s %d쪽: %v", who, pi+1, err))
				parseErr = true
				break
			}
			counts = append(counts, len(r))
			rows = append(rows, r...)
		}
		if parseErr {
			continue
		}
		if err := judgePageShape(counts); err != nil {
			bad = append(bad, fmt.Sprintf("%s: %v", who, err))
		}
		for _, m := range compareAddrRows(rows, want, used) {
			bad = append(bad, fmt.Sprintf("%s: %s", who, m))
		}
	}
	return failIf(bad)
}

// ---- AT-ADDR-03 ----

const searchIndex = 2600

// judgeSearchHit은 검색 결과 쪽에서 data-search-result 요소가 있고 모두 data-branch, data-index가 맞는지 본다.
func judgeSearchHit(doc string, branch, index int64) error {
	tags := startTagsWithAttr(doc, "data-search-result")
	if len(tags) == 0 {
		return fmt.Errorf("data-search-result 요소가 없다")
	}
	for _, m := range tags {
		b, err := attrInt(m, "data-branch")
		if err != nil {
			return err
		}
		i, err := attrInt(m, "data-index")
		if err != nil {
			return err
		}
		if b != branch || i != index {
			return fmt.Errorf("(data-branch, data-index) = (%d, %d), 기대 (%d, %d)", b, i, branch, index)
		}
	}
	return nil
}

// judgeSearchNotMine은 data-search-result 요소가 있고 모두 data-not-mine="true"인지 본다.
func judgeSearchNotMine(doc string) error {
	tags := startTagsWithAttr(doc, "data-search-result")
	if len(tags) == 0 {
		return fmt.Errorf("data-search-result 요소가 없다")
	}
	for _, m := range tags {
		if m["data-not-mine"] != "true" {
			return fmt.Errorf("data-not-mine이 %q, \"true\"를 기대함", m["data-not-mine"])
		}
	}
	return nil
}

// passesCoverBackfill은 passes에 kind가 backfill이고 external이 [a,b]이며 a ≤ n ≤ b인 항목이 있는지다.
// external이 null이거나 두 정수 배열이 아니면 해당 없음이다(internal은 보지 않는다).
func passesCoverBackfill(passes []passItem, n int64) bool {
	for _, p := range passes {
		if p.Kind != "backfill" {
			continue
		}
		var ext []int64
		if err := json.Unmarshal(p.External, &ext); err != nil || len(ext) != 2 {
			continue
		}
		if ext[0] <= n && n <= ext[1] {
			return true
		}
	}
	return false
}

// searchRunsCover는 trigger가 search인 실행이 하나 이상 있는지(hasSearch), 그 가운데 n을 덮는 backfill이 있는지(covers) 돌려준다.
func searchRunsCover(runs []runInfo, n int64) (hasSearch, covers bool) {
	for _, r := range runs {
		if r.Trigger != "search" {
			continue
		}
		hasSearch = true
		if passesCoverBackfill(r.Passes, n) {
			covers = true
		}
	}
	return hasSearch, covers
}

func searchPath(id int64, addr string) string {
	return fmt.Sprintf("/accounts/%d/addresses/search?q=%s", id, url.QueryEscape(addr))
}

func atAddr03(e *Env) Result {
	ids64, ids, err := currentAccountIDs(e)
	if err != nil {
		return Fail("%v", err)
	}
	a1 := ids64[A1]
	if err := e.WaitSync(ids); err != nil {
		return Fail("W: %v", err)
	}
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	var bad []string
	addr := func(chain, n int) string {
		a, err := p.Addr(e.CLI, A1, chain, n)
		if err != nil {
			bad = append(bad, fmt.Sprintf("addr(wpkh,%d,%d): %v", chain, n, err))
		}
		return a
	}
	a05, a10, a2600, a2601 := addr(0, 5), addr(1, 0), addr(0, searchIndex), addr(0, searchIndex+1)
	minerAddr, err := e.CLI.WalletCall(WalletMiner, "getnewaddress")
	if err != nil {
		bad = append(bad, fmt.Sprintf("채굴 지갑 새 주소: %v", err))
	}
	if a05 == "" || a10 == "" || a2600 == "" || a2601 == "" {
		return failIf(bad)
	}

	// 2. 검색 다섯 개. 검색은 상태를 바꾸지 않는다.
	search := func(label, q string) (*Response, bool) {
		r, err := e.HTTP.Get(searchPath(a1, q))
		if err != nil {
			bad = append(bad, fmt.Sprintf("검색 %s: %v", label, err))
			return nil, false
		}
		return r, true
	}
	hit := func(label, q string, branch, index int64) {
		r, ok := search(label, q)
		if !ok {
			return
		}
		if r.Status != 200 {
			bad = append(bad, fmt.Sprintf("검색 %s: 응답 상태 %d, 200을 기대함", label, r.Status))
			return
		}
		if err := judgeSearchHit(r.Text(), branch, index); err != nil {
			bad = append(bad, fmt.Sprintf("검색 %s: %v", label, err))
		}
	}
	hit("addr(wpkh,0,5)", a05, 0, 5)
	hit("addr(wpkh,1,0)", a10, 1, 0)

	// 2600번: 검색 바로 전과 바로 뒤의 keep_end.external이 같아야 한다.
	keepNow := func(when string) (int64, bool) {
		a, err := getAccountSync(e, a1)
		if err != nil {
			bad = append(bad, fmt.Sprintf("검색 %s의 A1 계정 객체: %v", when, err))
			return 0, false
		}
		k, _, err := branchNumbers(a, 0)
		if err != nil {
			bad = append(bad, fmt.Sprintf("검색 %s의 A1 계정 객체: %v", when, err))
			return 0, false
		}
		return k, true
	}
	before, okB := keepNow("전")
	hit("addr(wpkh,0,2600)", a2600, 0, searchIndex)
	after, okA := keepNow("뒤")
	if okB && okA && before != after {
		bad = append(bad, fmt.Sprintf("2600번 검색만으로 A1의 keep_end.external이 %d에서 %d로 바뀌었다", before, after))
	}

	if minerAddr != "" {
		if r, ok := search("채굴 지갑 주소", minerAddr); ok {
			if r.Status != 200 {
				bad = append(bad, fmt.Sprintf("검색 채굴 지갑 주소: 응답 상태 %d, 200을 기대함", r.Status))
			} else if err := judgeSearchNotMine(r.Text()); err != nil {
				bad = append(bad, fmt.Sprintf("검색 채굴 지갑 주소: %v", err))
			}
		}
	}
	if r, ok := search("notanaddress", "notanaddress"); ok && r.Status != 400 {
		bad = append(bad, fmt.Sprintf("검색 notanaddress: 응답 상태 %d, 400을 기대함", r.Status))
	}

	// 3. 다른 주소를 넣은 POST를 먼저 보낸다.
	// 까닭: 올바른 POST가 먼저 가면 보관 범위가 2600 넘게 넓어져 index=2600이 6.5.10절 1단계의
	// 범위 검사(keep_end+1 이상)에서 먼저 400이 되어, 2단계 주소 대조를 시험하지 못한다.
	extend := fmt.Sprintf("/accounts/%d/addresses/extend", a1)
	post := func(address string) (*Response, error) {
		return e.HTTP.PostForm(extend, url.Values{
			"branch": {"0"}, "index": {strconv.Itoa(searchIndex)}, "address": {address},
		})
	}
	if r, err := post(a2601); err != nil {
		bad = append(bad, fmt.Sprintf("POST extend(다른 주소): %v", err))
	} else if r.Status != 400 {
		bad = append(bad, fmt.Sprintf("POST extend(index=2600에 addr(wpkh,0,2601)): 응답 상태 %d, 400을 기대함", r.Status))
	}

	// 4. 올바른 POST. Location은 판정하지 않는다.
	if r, err := post(a2600); err != nil {
		bad = append(bad, fmt.Sprintf("POST extend: %v", err))
	} else if r.Status != 303 {
		bad = append(bad, fmt.Sprintf("POST extend(addr(wpkh,0,2600)): 응답 상태 %d, 303을 기대함", r.Status))
	}

	// 5. W
	if err := e.WaitSync(ids); err != nil {
		bad = append(bad, fmt.Sprintf("W: %v", err))
		return failIf(bad)
	}

	// 6. 판정
	if a, err := getAccountSync(e, a1); err != nil {
		bad = append(bad, fmt.Sprintf("W 뒤 A1 계정 객체: %v", err))
	} else if k, _, err := branchNumbers(a, 0); err != nil {
		bad = append(bad, fmt.Sprintf("W 뒤 A1 계정 객체: %v", err))
	} else if k < searchIndex {
		bad = append(bad, fmt.Sprintf("W 뒤 A1의 keep_end.external %d, %d 이상을 기대함", k, searchIndex))
	}
	if runs, err := getRuns(e, a1); err != nil {
		bad = append(bad, fmt.Sprintf("A1 실행 기록: %v", err))
	} else {
		hasSearch, covers := searchRunsCover(runs, searchIndex)
		if !hasSearch {
			bad = append(bad, "A1의 실행 중 trigger가 search인 것이 없다")
		} else if !covers {
			bad = append(bad, fmt.Sprintf("trigger가 search인 실행의 passes에 %d을 포함하는 external backfill 범위가 없다", searchIndex))
		}
	}
	return failIf(bad)
}

// ---- AT-ADDR-04~06 공통: UTXO 행과 점검 묶음 ----

// utxoRow는 UTXO 목록과 점검의 행 하나다. Conf는 needConf일 때만 채운다.
type utxoRow struct {
	Outpoint string
	Sats     int64
	Conf     int64
}

// parseUTXORows는 한 쪽에서 data-outpoint를 가진 시작 태그를 문서 순서로 읽는다.
// needVal이면 data-value-sats가, needConf이면 data-confirmations가 정수여야 한다.
func parseUTXORows(doc string, needVal, needConf bool) ([]utxoRow, error) {
	var rows []utxoRow
	for _, m := range startTagsWithAttr(doc, "data-outpoint") {
		r := utxoRow{Outpoint: m["data-outpoint"]}
		var err error
		if needVal {
			if r.Sats, err = attrInt(m, "data-value-sats"); err != nil {
				return nil, fmt.Errorf("행 %q: %v", r.Outpoint, err)
			}
		}
		if needConf {
			if r.Conf, err = attrInt(m, "data-confirmations"); err != nil {
				return nil, fmt.Errorf("행 %q: %v", r.Outpoint, err)
			}
		}
		rows = append(rows, r)
	}
	return rows, nil
}

// collectUTXORows는 모든 쪽의 행을 outpoint로 모은다. 같은 outpoint가 두 번 나오면 오류다.
func collectUTXORows(pages []string, needVal, needConf bool) (map[string]utxoRow, error) {
	out := map[string]utxoRow{}
	for pi, p := range pages {
		rows, err := parseUTXORows(p, needVal, needConf)
		if err != nil {
			return nil, fmt.Errorf("%d쪽: %v", pi+1, err)
		}
		for _, r := range rows {
			if _, dup := out[r.Outpoint]; dup {
				return nil, fmt.Errorf("outpoint %s가 두 번 나온다(%d쪽에서 다시)", r.Outpoint, pi+1)
			}
			out[r.Outpoint] = r
		}
	}
	return out, nil
}

// diffValueMaps는 got와 want(outpoint -> sats)를 견주고 처음 몇 개의 어긋남을 돌려준다. 같으면 nil이다.
func diffValueMaps(got, want map[string]int64, gotName, wantName string) []string {
	var bad []string
	var onlyGot, onlyWant, valBad []string
	for k, v := range got {
		w, ok := want[k]
		if !ok {
			onlyGot = append(onlyGot, k)
		} else if v != w {
			valBad = append(valBad, fmt.Sprintf("%s 금액 %d, 기대 %d", k, v, w))
		}
	}
	for k := range want {
		if _, ok := got[k]; !ok {
			onlyWant = append(onlyWant, k)
		}
	}
	add := func(label string, l []string) {
		if len(l) == 0 {
			return
		}
		sort.Strings(l)
		shown := l
		if len(shown) > maxShown {
			shown = shown[:maxShown]
		}
		msg := fmt.Sprintf("%s %d개 %v", label, len(l), shown)
		bad = append(bad, msg)
	}
	add(gotName+"에만 있음", onlyGot)
	add(wantName+"에만 있음", onlyWant)
	add("금액 어긋남", valBad)
	return bad
}

// keySetDiff는 두 outpoint 집합이 다르면 어긋남을 돌려준다.
func keySetDiff(got, want map[string]bool, gotName, wantName string) []string {
	g := map[string]int64{}
	w := map[string]int64{}
	for k := range got {
		g[k] = 0
	}
	for k := range want {
		w[k] = 0
	}
	return diffValueMaps(g, w, gotName, wantName)
}

// checkGroup은 점검의 주소 묶음 하나다. Count는 data-utxo-count 원문이다.
type checkGroup struct {
	Addr  string
	Count string
}

func parseCheckGroups(doc string) []checkGroup {
	var out []checkGroup
	for _, m := range startTagsWithAttr(doc, "data-check-address") {
		out = append(out, checkGroup{Addr: m["data-check-address"], Count: m["data-utxo-count"]})
	}
	return out
}

// judgeReusedGroup은 묶음 가운데 data-check-address가 addr인 것이 있고, 그 data-utxo-count가 정수이며 min 이상인지 본다.
func judgeReusedGroup(groups []checkGroup, addr string, min int64) error {
	found := 0
	for _, g := range groups {
		if g.Addr != addr {
			continue
		}
		found++
		n, err := strconv.ParseInt(g.Count, 10, 64)
		if err != nil {
			return fmt.Errorf("묶음 %s의 data-utxo-count %q가 정수가 아니다", addr, g.Count)
		}
		if n < min {
			return fmt.Errorf("묶음 %s의 data-utxo-count %d, %d 이상을 기대함", addr, n, min)
		}
	}
	if found == 0 {
		return fmt.Errorf("data-check-address가 %s인 묶음이 없다(묶음 %d개)", addr, len(groups))
	}
	return nil
}

// appUnspent는 /api/accounts/{id}/utxos 가운데 spent_by_mempool_txid가 null인 것을 outpoint -> value_sats로 돌려준다.
func appUnspent(e *Env, id int64) (map[string]int64, error) {
	var res struct {
		UTXOs []appUTXO `json:"utxos"`
	}
	if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d/utxos", id), &res); err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, u := range res.UTXOs {
		spent, err := u.SpentByMem.nullable("spent_by_mempool_txid")
		if err != nil {
			return nil, err
		}
		if spent != nil {
			continue
		}
		vout, err := u.Vout.req("vout")
		if err != nil {
			return nil, err
		}
		val, err := u.ValueSats.req("value_sats")
		if err != nil {
			return nil, err
		}
		out[fmt.Sprintf("%s:%d", u.Txid, vout)] = val
	}
	return out, nil
}

// answerConfirmations는 정답 지갑 listunspent 0 9999999 [] true의 outpoint -> confirmations다.
func answerConfirmations(c *CLI) (map[string]int64, error) {
	var raw []struct {
		Txid          string `json:"txid"`
		Vout          int    `json:"vout"`
		Confirmations int64  `json:"confirmations"`
	}
	if err := c.JSON(CallOpts{Wallet: WalletAnswer}, &raw, "listunspent", "0", "9999999", "[]", "true"); err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, u := range raw {
		out[fmt.Sprintf("%s:%d", u.Txid, u.Vout)] = u.Confirmations
	}
	return out, nil
}

// ---- AT-ADDR-04 ----

func atAddr04(e *Env) Result {
	ids64, ids, err := currentAccountIDs(e)
	if err != nil {
		return Fail("%v", err)
	}
	if err := e.WaitSync(ids); err != nil {
		return Fail("W: %v", err)
	}
	var bad []string
	if err := e.CheckUTXOs(ids); err != nil {
		bad = append(bad, err.Error())
	}
	conf, err := answerConfirmations(e.CLI)
	if err != nil {
		bad = append(bad, fmt.Sprintf("정답 지갑 listunspent: %v", err))
		return failIf(bad)
	}
	for i, id := range ids64 {
		who := fmt.Sprintf("A%d(계정 %d)", i+1, id)
		want, err := appUnspent(e, id)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s /api UTXO: %v", who, err))
			continue
		}
		pages, err := crawlApp(e, fmt.Sprintf("/accounts/%d/utxos?page=1", id))
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: %v", who, err))
			continue
		}
		rows, err := collectUTXORows(pages, true, true)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: %v", who, err))
			continue
		}
		got := map[string]int64{}
		for k, r := range rows {
			got[k] = r.Sats
		}
		for _, m := range diffValueMaps(got, want, "화면", "C1 집합") {
			bad = append(bad, fmt.Sprintf("%s: %s", who, m))
		}
		confBad := 0
		for _, k := range sortedRowKeys(rows) {
			r := rows[k]
			c, ok := conf[k]
			var msg string
			if !ok {
				msg = fmt.Sprintf("%s가 정답 지갑 listunspent에 없다", k)
			} else if c != r.Conf {
				msg = fmt.Sprintf("%s의 data-confirmations %d, 정답 지갑 %d", k, r.Conf, c)
			}
			if msg != "" {
				if confBad++; confBad <= maxShown {
					bad = append(bad, fmt.Sprintf("%s: %s", who, msg))
				}
			}
		}
		if confBad > maxShown {
			bad = append(bad, fmt.Sprintf("%s: 확인 수 어긋남이 모두 %d개", who, confBad))
		}
	}
	return failIf(bad)
}

func sortedRowKeys(m map[string]utxoRow) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ---- AT-ADDR-05 ----

const reusedIndex = 8

func atAddr05(e *Env) Result {
	ids64, ids, err := currentAccountIDs(e)
	if err != nil {
		return Fail("%v", err)
	}
	a1 := ids64[A1]
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	addr, err := p.Addr(e.CLI, A1, ChainExternal, reusedIndex)
	if err != nil {
		return Fail("addr(wpkh,0,%d): %v", reusedIndex, err)
	}
	for _, sats := range []int64{3_000_000, 4_000_000} {
		if _, err := MinerSendToAddress(e.CLI, addr, sats); err != nil {
			return Fail("채굴 지갑에서 A1 입금 주소 %d번으로 %d sats 보내기: %v", reusedIndex, sats, err)
		}
	}
	if err := GenerateBlocks(e.CLI, 1); err != nil {
		return Fail("블록 만들기: %v", err)
	}
	// 블록을 더 만들지 않는다. 멤풀이 비었는지만 본다.
	var mi struct {
		Size json.Number `json:"size"`
	}
	if err := e.CLI.JSON(CallOpts{}, &mi, "getmempoolinfo"); err != nil {
		return Fail("getmempoolinfo: %v", err)
	}
	if mi.Size.String() != "0" {
		return Fail("블록을 만든 직후 멤풀 크기가 %s(기대 0)", mi.Size.String())
	}
	if err := e.WaitSync(ids); err != nil {
		return Fail("W: %v", err)
	}
	pages, err := crawlApp(e, fmt.Sprintf("/accounts/%d/utxos/check?kind=reused&page=1", a1))
	if err != nil {
		return Fail("%v", err)
	}
	var groups []checkGroup
	for _, pg := range pages {
		groups = append(groups, parseCheckGroups(pg)...)
	}
	if err := judgeReusedGroup(groups, addr, 2); err != nil {
		return Fail("kind=reused: %v", err)
	}
	return Pass()
}

// ---- AT-ADDR-06 ----

// belowSet은 unspent 가운데 value_sats가 limit 미만인 outpoint 집합이다(엄격한 미만).
func belowSet(unspent map[string]int64, limit int64) map[string]bool {
	out := map[string]bool{}
	for k, v := range unspent {
		if v < limit {
			out[k] = true
		}
	}
	return out
}

func atAddr06(e *Env) Result {
	ids64, ids, err := currentAccountIDs(e)
	if err != nil {
		return Fail("%v", err)
	}
	a1 := ids64[A1]
	if err := e.WaitSync(ids); err != nil {
		return Fail("W: %v", err)
	}
	unspent, err := appUnspent(e, a1)
	if err != nil {
		return Fail("A1 /api UTXO: %v", err)
	}
	var bad []string
	lists := map[int64]map[string]bool{}
	for _, limit := range []int64{500_000, 1_000_000} {
		kind := fmt.Sprintf("below-%d", limit)
		pages, err := crawlApp(e, fmt.Sprintf("/accounts/%d/utxos/check?kind=%s&page=1", a1, kind))
		if err != nil {
			bad = append(bad, fmt.Sprintf("kind=%s: %v", kind, err))
			continue
		}
		rows, err := collectUTXORows(pages, false, false)
		if err != nil {
			bad = append(bad, fmt.Sprintf("kind=%s: %v", kind, err))
			continue
		}
		got := map[string]bool{}
		for k := range rows {
			got[k] = true
		}
		lists[limit] = got
		for _, m := range keySetDiff(got, belowSet(unspent, limit), "화면", fmt.Sprintf("A1 UTXO 가운데 %d 미만", limit)) {
			bad = append(bad, fmt.Sprintf("kind=%s: %s", kind, m))
		}
	}

	// 추가 확인: 7.4절 시나리오의 A1 입금 주소 4번 400,000 출력과 5번 700,000 출력(7.2절이 쓰지 못하게 막아 두었으므로 남아 있어야 한다).
	sc := e.Scenario
	if sc == nil {
		bad = append(bad, "시나리오 결과(e.Scenario)가 없다")
		return failIf(bad)
	}
	for _, w := range []struct {
		index int
		sats  int64
	}{{4, 400_000}, {5, 700_000}} {
		var found *ScenarioOutput
		for i := range sc.Outputs1 {
			o := &sc.Outputs1[i]
			if o.Acct == A1 && o.Chain == ChainExternal && o.Index == w.index && o.Sats == w.sats {
				found = o
				break
			}
		}
		if found == nil {
			bad = append(bad, fmt.Sprintf("시나리오 Outputs1에 A1 입금 주소 %d번 %d sats 출력이 없다", w.index, w.sats))
			continue
		}
		key := fmt.Sprintf("%s:%d", sc.Tx1, found.Vout)
		v, ok := unspent[key]
		if !ok {
			bad = append(bad, fmt.Sprintf("시나리오 출력 %s(%d sats)가 A1의 /api 미사용 목록에 없다", key, w.sats))
			continue
		}
		if v != w.sats {
			bad = append(bad, fmt.Sprintf("시나리오 출력 %s의 /api value_sats %d(기대 %d)", key, v, w.sats))
			continue
		}
		if lists[500_000] == nil || lists[1_000_000] == nil {
			continue // 목록을 못 읽은 사유는 위에서 이미 실패로 적었다
		}
		in500, in1m := lists[500_000][key], lists[1_000_000][key]
		wantIn500 := w.sats < 500_000
		if in500 != wantIn500 || !in1m {
			bad = append(bad, fmt.Sprintf("시나리오 출력 %s(%d sats): below-500000에 %t(기대 %t), below-1000000에 %t(기대 true)", key, w.sats, in500, wantIn500, in1m))
		}
	}
	return failIf(bad)
}
