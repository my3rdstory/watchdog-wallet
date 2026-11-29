package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
)

// 7.5절 TX 표: AT-TX-01~05, 거래 목록과 수수료.
//
// 실패 문구에는 RPC 비밀번호, 세션 쿠키, HTML 본문 전체를 넣지 않는다(속성 값만).

func init() {
	register(Test{"AT-TX-01", "TX", "계정마다 거래 목록의 모든 쪽을 API 거래 객체에 견주고 C3(수수료 포함)를 본다", atTx01})
	register(Test{"AT-TX-02", "TX", "7.4절 5의 거래 fee_sats가 정답 지갑 gettransaction의 -fee와 같다", atTx02})
	register(Test{"AT-TX-03", "TX", "서명 지갑이 채굴 지갑으로 0.02 BTC를 보내고 멤풀 수수료를 견준 뒤 블록 뒤에도 같은 값", atTx03})
	register(Test{"AT-TX-04", "TX", "7.4절 1의 거래 행의 보낸 쪽 부담과 수수료를 getrawtransaction에 견준다", atTx04})
	register(Test{"AT-TX-05", "TX", "A1의 거래를 11개 이상으로 만들고 거래 목록의 쪽 나누기와 전체 수를 본다", atTx05})
}

// ---- 공통: API 거래 객체 ----

type apiTx struct {
	Txid     string `json:"txid"`
	Category string `json:"category"`
	BlockH   optInt `json:"block_height"`
	NetSats  optInt `json:"net_sats"`
	SentSats optInt `json:"sent_sats"`
	FeeSats  optInt `json:"fee_sats"`
}

func apiTxList(e *Env, id int64) ([]apiTx, error) {
	var res struct {
		Txs []apiTx `json:"transactions"`
	}
	if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d/transactions", id), &res); err != nil {
		return nil, err
	}
	return res.Txs, nil
}

// ---- 공통: 거래 목록 화면 ----

// requireCategoryAll은 요청 경로의 쿼리에 category=all이 있는지 본다.
func requireCategoryAll(path string) error {
	u, err := url.Parse(path)
	if err != nil {
		return fmt.Errorf("경로 해석 실패: %v", err)
	}
	if c := u.Query()["category"]; len(c) != 1 || c[0] != "all" {
		return fmt.Errorf("요청 %s에 category=all이 없다", path)
	}
	return nil
}

// crawlTxList는 거래 목록을 category=all, page=1부터 data-page-next를 따라 모든 쪽을 모은다.
// 따라가는 링크에 category=all이 없으면 붙이지 않고 실패한다.
func crawlTxList(e *Env, id int64) ([]string, error) {
	return crawlPages(func(p string) (int, string, error) {
		if err := requireCategoryAll(p); err != nil {
			return 0, "", err
		}
		r, err := e.HTTP.Get(p)
		if err != nil {
			return 0, "", err
		}
		return r.Status, r.Text(), nil
	}, fmt.Sprintf("/accounts/%d/transactions?category=all&page=1", id), maxPages)
}

type txRow struct {
	Txid     string
	Net      int64
	Category string
	FeeSats  string // data-fee-sats 원문(모르면 빈 값)
	PaidBy   string // data-fee-paid-by-sender 원문
}

// parseTxRows는 한 쪽에서 data-txid가 붙은 시작 태그를 문서 순서로 읽는다.
func parseTxRows(doc string) ([]txRow, error) {
	var rows []txRow
	for _, m := range startTagsWithAttr(doc, "data-txid") {
		n, err := attrInt(m, "data-net-sats")
		if err != nil {
			return nil, fmt.Errorf("행 %q: %v", m["data-txid"], err)
		}
		cat, ok := m["data-category"]
		if !ok {
			return nil, fmt.Errorf("행 %q: data-category가 없다", m["data-txid"])
		}
		rows = append(rows, txRow{Txid: m["data-txid"], Net: n, Category: cat, FeeSats: m["data-fee-sats"], PaidBy: m["data-fee-paid-by-sender"]})
	}
	return rows, nil
}

// collectTxRows는 모든 쪽의 행을 txid로 모은다. 같은 거래 ID가 두 번 나오면 오류다.
func collectTxRows(pages []string) (map[string]txRow, error) {
	out := map[string]txRow{}
	for pi, p := range pages {
		rows, err := parseTxRows(p)
		if err != nil {
			return nil, fmt.Errorf("%d쪽: %v", pi+1, err)
		}
		for _, r := range rows {
			if _, dup := out[r.Txid]; dup {
				return nil, fmt.Errorf("거래 %s가 두 번 나온다(%d쪽에서 다시)", r.Txid, pi+1)
			}
			out[r.Txid] = r
		}
	}
	return out, nil
}

func txidSet(l []apiTx) (map[string]apiTx, error) {
	out := map[string]apiTx{}
	for _, t := range l {
		if _, dup := out[t.Txid]; dup {
			return nil, fmt.Errorf("API 거래 목록에 %s가 두 번 나온다", t.Txid)
		}
		out[t.Txid] = t
	}
	return out, nil
}

// diffTxidSets는 행 집합과 API 집합의 거래 ID 차이를 돌려준다(같으면 nil).
func diffTxidSets(rows map[string]txRow, api map[string]apiTx) []string {
	g := map[string]int64{}
	w := map[string]int64{}
	for k := range rows {
		g[k] = 0
	}
	for k := range api {
		w[k] = 0
	}
	return diffValueMaps(g, w, "화면", "API")
}

// compareTxRows는 행마다 net, category를 API 객체와 견준다. 집합이 다르면 그 차이도 돌려준다.
func compareTxRows(rows map[string]txRow, api map[string]apiTx) []string {
	bad := diffTxidSets(rows, api)
	keys := make([]string, 0, len(rows))
	for k := range rows {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	n := 0
	add := func(s string) {
		if n++; n <= maxShown {
			bad = append(bad, s)
		}
	}
	for _, k := range keys {
		r := rows[k]
		a, ok := api[k]
		if !ok {
			continue
		}
		net, err := a.NetSats.req("net_sats")
		if err != nil {
			add(fmt.Sprintf("%s: %v", k, err))
			continue
		}
		if r.Net != net {
			add(fmt.Sprintf("%s의 data-net-sats %d, API net_sats %d", k, r.Net, net))
		}
		if a.Category != "incoming" && a.Category != "outgoing" {
			add(fmt.Sprintf("%s의 API category %q", k, a.Category))
		} else if r.Category != a.Category {
			add(fmt.Sprintf("%s의 data-category %q, API category %q", k, r.Category, a.Category))
		}
		sent, err := a.SentSats.req("sent_sats")
		if err != nil {
			add(fmt.Sprintf("%s: %v", k, err))
			continue
		}
		if (r.Category == "incoming") != (sent == 0) {
			add(fmt.Sprintf("%s의 data-category %q, API sent_sats %d(sent_sats가 0인 것만 incoming)", k, r.Category, sent))
		}
	}
	if n > maxShown {
		bad = append(bad, fmt.Sprintf("행 어긋남이 모두 %d개", n))
	}
	return bad
}

// accountTx는 거래 ID가 든 계정 하나와 그 API 거래 객체다.
type accountTx struct {
	ID int64
	Tx apiTx
}

// findTxInAccounts는 txid가 든 모든 계정의 API 거래 객체를 모은다. 하나도 없으면 오류다.
func findTxInAccounts(e *Env, ids64 []int64, txid string) ([]accountTx, error) {
	var out []accountTx
	for _, id := range ids64 {
		l, err := apiTxList(e, id)
		if err != nil {
			return nil, fmt.Errorf("계정 %d 거래 API: %v", id, err)
		}
		for _, t := range l {
			if t.Txid == txid {
				out = append(out, accountTx{id, t})
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("거래 %s가 어느 계정의 API 거래 목록에도 없다", txid)
	}
	return out, nil
}

// judgeFeeSats는 객체의 fee_sats가 null이 아니고 want와 같은지 본다(1 sat 차이도 실패).
func judgeFeeSats(t apiTx, want int64) error {
	f, err := t.FeeSats.nullable("fee_sats")
	if err != nil {
		return err
	}
	if f == nil {
		return fmt.Errorf("fee_sats가 null이다(기대 %d)", want)
	}
	if *f != want {
		return fmt.Errorf("fee_sats %d, 기대 %d", *f, want)
	}
	return nil
}

// ---- AT-TX-01 ----

func atTx01(e *Env) Result {
	ids64, ids, err := currentAccountIDs(e)
	if err != nil {
		return Fail("%v", err)
	}
	if err := e.WaitSync(ids); err != nil {
		return Fail("W: %v", err)
	}
	var bad []string
	for i, id := range ids64 {
		who := fmt.Sprintf("A%d(계정 %d)", i+1, id)
		l, err := apiTxList(e, id)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s 거래 API: %v", who, err))
			continue
		}
		api, err := txidSet(l)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: %v", who, err))
			continue
		}
		pages, err := crawlTxList(e, id)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: %v", who, err))
			continue
		}
		rows, err := collectTxRows(pages)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: %v", who, err))
			continue
		}
		for _, m := range compareTxRows(rows, api) {
			bad = append(bad, fmt.Sprintf("%s: %s", who, m))
		}
	}
	if err := e.CheckTransactions("TX", ids); err != nil {
		bad = append(bad, err.Error())
	}
	return failIf(bad)
}

// ---- AT-TX-02 ----

// answerFeeSats는 정답 지갑 gettransaction <txid>의 fee(음수 BTC)를 sats로 바꿔 돌려준다. fee가 없으면 오류다.
func answerFeeSats(e *Env, txid string) (int64, error) {
	var g struct {
		Fee *json.Number `json:"fee"`
	}
	if err := e.CLI.JSON(CallOpts{Wallet: WalletAnswer}, &g, "gettransaction", txid); err != nil {
		return 0, fmt.Errorf("정답 지갑 gettransaction %s: %v", txid, err)
	}
	if g.Fee == nil {
		return 0, fmt.Errorf("정답 지갑 gettransaction %s에 fee가 없다", txid)
	}
	f, err := parseBTC(g.Fee.String())
	if err != nil {
		return 0, fmt.Errorf("정답 지갑 fee: %v", err)
	}
	return f, nil
}

func atTx02(e *Env) Result {
	ids64, ids, err := currentAccountIDs(e)
	if err != nil {
		return Fail("%v", err)
	}
	if e.Scenario == nil {
		return Fail("시나리오 결과(e.Scenario)가 없다(AT-ENV-03이 먼저 통과해야 한다)")
	}
	txid := e.Scenario.Tx5
	if err := e.WaitSync(ids); err != nil {
		return Fail("W: %v", err)
	}
	fee, err := answerFeeSats(e, txid)
	if err != nil {
		return Fail("%v", err)
	}
	want := -fee
	found, err := findTxInAccounts(e, ids64, txid)
	if err != nil {
		return Fail("%v", err)
	}
	var bad []string
	for _, f := range found {
		if err := judgeFeeSats(f.Tx, want); err != nil {
			bad = append(bad, fmt.Sprintf("계정 %d의 거래 %s: %v(정답 지갑 -fee)", f.ID, txid, err))
		}
	}
	return failIf(bad)
}

// ---- AT-TX-03 ----

const atTx03Sats = 2_000_000 // 0.02 BTC

func atTx03(e *Env) Result {
	ids64, ids, err := currentAccountIDs(e)
	if err != nil {
		return Fail("%v", err)
	}
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	minerAddr, err := e.CLI.WalletCall(WalletMiner, "getnewaddress")
	if err != nil {
		return Fail("채굴 지갑 새 주소: %v", err)
	}
	txid, _, err := p.SignerSend(e.CLI, minerAddr, atTx03Sats, nil)
	if err != nil {
		return Fail("서명 지갑이 채굴 지갑으로 0.02 BTC 보내기: %v", err)
	}
	var me struct {
		Fees struct {
			Base json.Number `json:"base"`
		} `json:"fees"`
	}
	if err := e.CLI.JSON(CallOpts{}, &me, "getmempoolentry", txid); err != nil {
		return Fail("getmempoolentry %s: %v", txid, err)
	}
	want, err := parseBTC(me.Fees.Base.String())
	if err != nil {
		return Fail("getmempoolentry fees.base: %v", err)
	}
	if err := e.WaitSync(ids); err != nil {
		return Fail("W(블록 없음): %v", err)
	}
	found, err := findTxInAccounts(e, ids64, txid)
	if err != nil {
		return Fail("블록 전: %v", err)
	}
	var bad []string
	for _, f := range found {
		bh, err := f.Tx.BlockH.nullable("block_height")
		if err != nil {
			bad = append(bad, fmt.Sprintf("블록 전 계정 %d: %v", f.ID, err))
		} else if bh != nil {
			bad = append(bad, fmt.Sprintf("블록 전 계정 %d의 block_height %d, null을 기대함", f.ID, *bh))
		}
		if err := judgeFeeSats(f.Tx, want); err != nil {
			bad = append(bad, fmt.Sprintf("블록 전 계정 %d: %v(getmempoolentry fees.base)", f.ID, err))
		}
	}
	if len(bad) > 0 {
		return failIf(bad)
	}
	if err := GenerateBlocks(e.CLI, 1); err != nil {
		return Fail("블록 만들기: %v", err)
	}
	if err := e.WaitSync(ids); err != nil {
		return Fail("W(블록 뒤): %v", err)
	}
	found, err = findTxInAccounts(e, ids64, txid)
	if err != nil {
		return Fail("블록 뒤: %v", err)
	}
	for _, f := range found {
		bh, err := f.Tx.BlockH.nullable("block_height")
		if err != nil {
			bad = append(bad, fmt.Sprintf("블록 뒤 계정 %d: %v", f.ID, err))
		} else if bh == nil {
			bad = append(bad, fmt.Sprintf("블록 뒤 계정 %d의 block_height가 null이다", f.ID))
		}
		if err := judgeFeeSats(f.Tx, want); err != nil {
			bad = append(bad, fmt.Sprintf("블록 뒤 계정 %d: %v(getmempoolentry fees.base)", f.ID, err))
		}
	}
	return failIf(bad)
}

// ---- AT-TX-04 ----

func atTx04(e *Env) Result {
	ids64, ids, err := currentAccountIDs(e)
	if err != nil {
		return Fail("%v", err)
	}
	if e.Scenario == nil {
		return Fail("시나리오 결과(e.Scenario)가 없다(AT-ENV-03이 먼저 통과해야 한다)")
	}
	txid := e.Scenario.Tx1
	if err := e.WaitSync(ids); err != nil {
		return Fail("W: %v", err)
	}
	var g struct {
		Blockhash string `json:"blockhash"`
	}
	if err := e.CLI.JSON(CallOpts{Wallet: WalletAnswer}, &g, "gettransaction", txid); err != nil {
		return Fail("정답 지갑 gettransaction %s: %v", txid, err)
	}
	if g.Blockhash == "" {
		return Fail("정답 지갑 gettransaction %s에 blockhash가 없다", txid)
	}
	var raw struct {
		Fee *json.Number `json:"fee"`
	}
	if err := e.CLI.JSON(CallOpts{}, &raw, "getrawtransaction", txid, "2", g.Blockhash); err != nil {
		return Fail("getrawtransaction %s 2 <blockhash>: %v", txid, err)
	}
	if raw.Fee == nil {
		return Fail("getrawtransaction %s에 fee가 없다", txid)
	}
	want, err := parseBTC(raw.Fee.String())
	if err != nil {
		return Fail("getrawtransaction fee: %v", err)
	}
	found, err := findTxInAccounts(e, ids64, txid)
	if err != nil {
		return Fail("%v", err)
	}
	var bad []string
	for _, f := range found {
		who := fmt.Sprintf("계정 %d", f.ID)
		pages, err := crawlTxList(e, f.ID)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: %v", who, err))
			continue
		}
		rows, err := collectTxRows(pages)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: %v", who, err))
			continue
		}
		r, ok := rows[txid]
		if !ok {
			bad = append(bad, fmt.Sprintf("%s의 거래 목록에 data-txid가 %s인 행이 없다", who, txid))
			continue
		}
		if err := judgeTxFeeRow(r, want); err != nil {
			bad = append(bad, fmt.Sprintf("%s의 거래 %s 행: %v", who, txid, err))
		}
	}
	return failIf(bad)
}

// judgeTxFeeRow는 행의 data-fee-paid-by-sender가 "true"이고 data-fee-sats가 want와 같은지 본다.
func judgeTxFeeRow(r txRow, want int64) error {
	if r.PaidBy != "true" {
		return fmt.Errorf("data-fee-paid-by-sender %q, \"true\"를 기대함", r.PaidBy)
	}
	n, err := strconv.ParseInt(r.FeeSats, 10, 64)
	if err != nil {
		return fmt.Errorf("data-fee-sats %q가 정수가 아니다(기대 %d)", r.FeeSats, want)
	}
	if n != want {
		return fmt.Errorf("data-fee-sats %d, 기대 %d", n, want)
	}
	return nil
}

// ---- AT-TX-05 ----

const (
	atTx05MinTxs  = 11
	atTx05MaxLoop = 20
	atTx05Index   = 9
	atTx05Sats    = 100_000 // 0.001 BTC
)

func atTx05(e *Env) Result {
	ids64, ids, err := currentAccountIDs(e)
	if err != nil {
		return Fail("%v", err)
	}
	a1 := ids64[A1]
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	if err := e.WaitSync(ids); err != nil {
		return Fail("W: %v", err)
	}
	l, err := apiTxList(e, a1)
	if err != nil {
		return Fail("A1 거래 API: %v", err)
	}
	if len(l) < atTx05MinTxs {
		addr, err := p.Addr(e.CLI, A1, ChainExternal, atTx05Index)
		if err != nil {
			return Fail("addr(wpkh,0,%d): %v", atTx05Index, err)
		}
		for i := 0; len(l) < atTx05MinTxs; i++ {
			if i >= atTx05MaxLoop {
				return Fail("거래를 %d번 더해도 A1의 API 거래가 %d개(%d개 이상을 기대함)", atTx05MaxLoop, len(l), atTx05MinTxs)
			}
			if _, err := MinerSendToAddress(e.CLI, addr, atTx05Sats); err != nil {
				return Fail("채굴 지갑에서 A1 입금 주소 %d번으로 보내기: %v", atTx05Index, err)
			}
			if err := GenerateBlocks(e.CLI, 1); err != nil {
				return Fail("블록 만들기: %v", err)
			}
			if err := e.WaitSync(ids); err != nil {
				return Fail("W: %v", err)
			}
			if l, err = apiTxList(e, a1); err != nil {
				return Fail("A1 거래 API: %v", err)
			}
		}
	}
	api, err := txidSet(l)
	if err != nil {
		return Fail("%v", err)
	}
	pages, err := crawlTxList(e, a1)
	if err != nil {
		return Fail("%v", err)
	}
	var bad []string
	first, err := parseTxRows(pages[0])
	if err != nil {
		return Fail("1쪽: %v", err)
	}
	if len(first) != 10 {
		bad = append(bad, fmt.Sprintf("첫 쪽 행이 %d개, 10개를 기대함", len(first)))
	}
	totals := startTagsWithAttr(pages[0], "data-tx-total-count")
	if len(totals) == 0 {
		bad = append(bad, "첫 쪽에 data-tx-total-count가 없다")
	}
	for _, m := range totals {
		n, err := attrInt(m, "data-tx-total-count")
		if err != nil {
			bad = append(bad, err.Error())
		} else if n != int64(len(l)) {
			bad = append(bad, fmt.Sprintf("첫 쪽 data-tx-total-count %d, API 거래 수 %d", n, len(l)))
		}
	}
	rows, err := collectTxRows(pages)
	if err != nil {
		bad = append(bad, err.Error())
		return failIf(bad)
	}
	bad = append(bad, diffTxidSets(rows, api)...)
	return failIf(bad)
}
