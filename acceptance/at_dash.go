package main

import (
	"fmt"
	"sort"
	"strconv"
	"time"
)

// 7.5절 DASH 표: 대시보드.
//
// 실패 문구에는 RPC 비밀번호, 세션 쿠키, HTML 본문 전체를 넣지 않는다(속성 값만).

func init() {
	register(Test{"AT-DASH-01", "DASH", "W 뒤, 마지막으로 블록을 만든 때부터 16초가 지난 다음 GET /", atDash01})
	register(Test{"AT-DASH-02", "DASH", "같은 화면의 최근 거래, 노드 블록 수, 동기화 표지", atDash02})
}

// dashCacheWait는 노드 상태 캐시 15초(6.3.4절)를 넘기는 기다림이다.
const dashCacheWait = 16 * time.Second

// remainingWait는 마지막으로 블록을 만든 때 last부터 dashCacheWait가 지나기까지 남은 시간이다.
// last가 영이면(이번 실행에서 블록을 만들지 않음) 0이다.
func remainingWait(last, now time.Time) time.Duration {
	if last.IsZero() {
		return 0
	}
	d := dashCacheWait - now.Sub(last)
	if d < 0 {
		return 0
	}
	return d
}

// dashTx는 대시보드 최근 거래의 한 줄(계정의 거래 묶음 하나)이다.
type dashTx struct {
	Account int
	Txid    string
	Height  *int64 // nil이면 미확인
	Time    string // API의 tx_time(UTC RFC 3339라 글자 순이 시각 순이다)
}

// sortDashTx는 5.4절의 순서로 줄 세운 새 목록을 돌려준다: 거래 시각이 늦은 순, 같으면 미확인 먼저, 높이 큰 순,
// 같은 높이는 거래 ID 오름차순, 같은 거래 ID는 계정 ID 오름차순.
func sortDashTx(in []dashTx) []dashTx {
	out := append([]dashTx(nil), in...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Time != b.Time {
			return a.Time > b.Time
		}
		if (a.Height == nil) != (b.Height == nil) {
			return a.Height == nil
		}
		if a.Height != nil && *a.Height != *b.Height {
			return *a.Height > *b.Height
		}
		if a.Txid != b.Txid {
			return a.Txid < b.Txid
		}
		return a.Account < b.Account
	})
	return out
}

func attrInt(m map[string]string, name string) (int64, error) {
	v, ok := m[name]
	if !ok {
		return 0, fmt.Errorf("%s가 없다", name)
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s 값 %q가 정수가 아니다", name, v)
	}
	return n, nil
}

// ---- AT-DASH-01 ----

func atDash01(e *Env) Result {
	e.DashDashboard = ""
	_, ids, err := accountIDList(e)
	if err != nil {
		return Fail("%v", err)
	}
	if err := e.WaitSync(ids); err != nil {
		return Fail("W: %v", err)
	}
	if d := remainingWait(e.CLI.LastTipChange(), time.Now()); d > 0 {
		time.Sleep(d)
	}
	r, err := e.HTTP.Get("/")
	if err != nil {
		return Fail("GET /: %v", err)
	}
	if r.Status != 200 {
		return Fail("GET /: 응답 상태 %d, Location %q, 200을 기대함", r.Status, r.Location())
	}
	doc := r.Text()
	e.DashDashboard = doc

	var api struct {
		Accounts []struct {
			ID      optInt `json:"id"`
			Balance struct {
				Total     optInt `json:"total_sats"`
				Confirmed optInt `json:"confirmed_sats"`
			} `json:"balance"`
		} `json:"accounts"`
	}
	if err := e.HTTP.GetJSON("/api/accounts", &api); err != nil {
		return Fail("/api/accounts: %v", err)
	}
	var bad []string
	type bal struct{ total, confirmed int64 }
	byID := map[int64]bal{}
	for _, a := range api.Accounts {
		id, err := a.ID.req("id")
		if err != nil {
			bad = append(bad, fmt.Sprintf("/api/accounts: %v", err))
			continue
		}
		t, err1 := a.Balance.Total.req("balance.total_sats")
		c, err2 := a.Balance.Confirmed.req("balance.confirmed_sats")
		if err1 != nil || err2 != nil {
			bad = append(bad, fmt.Sprintf("계정 %d의 계정 객체: %v %v", id, err1, err2))
			continue
		}
		byID[id] = bal{t, c}
	}
	var sum int64
	for i, id := range e.AccountIDs {
		b, ok := byID[id]
		if !ok {
			bad = append(bad, fmt.Sprintf("/api/accounts에 A%d(계정 %d)가 없다", i+1, id))
			continue
		}
		sum += b.total
	}

	tags := startTagsWithAttr(doc, "data-account-id")
	for _, a := range api.Accounts {
		id, err := a.ID.req("id")
		if err != nil {
			continue
		}
		b, ok := byID[id]
		if !ok {
			continue
		}
		seen, withSats := false, 0
		for _, m := range tags {
			if m["data-account-id"] != strconv.FormatInt(id, 10) {
				continue
			}
			seen = true
			_, hasT := m["data-total-sats"]
			_, hasC := m["data-confirmed-sats"]
			if !hasT && !hasC {
				continue
			}
			withSats++
			if !hasT {
				bad = append(bad, fmt.Sprintf("계정 %d의 data-total-sats가 없다", id))
			} else if v, err := attrInt(m, "data-total-sats"); err != nil {
				bad = append(bad, fmt.Sprintf("계정 %d의 %v", id, err))
			} else if v != b.total {
				bad = append(bad, fmt.Sprintf("계정 %d의 data-total-sats %d, 계정 객체 %d", id, v, b.total))
			}
			if !hasC {
				bad = append(bad, fmt.Sprintf("계정 %d의 data-confirmed-sats가 없다", id))
			} else if v, err := attrInt(m, "data-confirmed-sats"); err != nil {
				bad = append(bad, fmt.Sprintf("계정 %d의 %v", id, err))
			} else if v != b.confirmed {
				bad = append(bad, fmt.Sprintf("계정 %d의 data-confirmed-sats %d, 계정 객체 %d", id, v, b.confirmed))
			}
		}
		switch {
		case !seen:
			bad = append(bad, fmt.Sprintf("화면에 data-account-id=%d 요소가 없다", id))
		case withSats == 0:
			bad = append(bad, fmt.Sprintf("계정 %d의 data-total-sats가 없다(data-total-sats, data-confirmed-sats를 가진 요소가 없다)", id))
		}
	}

	totals := startTagsWithAttr(doc, "data-dashboard-total-sats")
	if len(totals) == 0 {
		bad = append(bad, "data-dashboard-total-sats가 없다")
	}
	for _, m := range totals {
		v, err := attrInt(m, "data-dashboard-total-sats")
		if err != nil {
			bad = append(bad, err.Error())
		} else if v != sum {
			bad = append(bad, fmt.Sprintf("data-dashboard-total-sats %d, 세 계정 total_sats 합 %d", v, sum))
		}
	}

	if err := e.CheckBalance(ids); err != nil {
		bad = append(bad, err.Error())
	}
	return failIf(bad)
}

// ---- AT-DASH-02 ----

func atDash02(e *Env) Result {
	if e.DashDashboard == "" {
		return Fail("AT-DASH-01이 대시보드를 받지 못했다")
	}
	doc := e.DashDashboard
	_, ids, err := accountIDList(e)
	if err != nil {
		return Fail("%v", err)
	}
	var all []dashTx
	for _, id := range ids {
		var res struct {
			Txs []appTx `json:"transactions"`
		}
		if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d/transactions", id), &res); err != nil {
			return Fail("계정 %d의 거래 목록: %v", id, err)
		}
		for _, t := range res.Txs {
			h, err := t.BlockH.nullable("block_height")
			if err != nil {
				return Fail("계정 %d의 거래 %s: %v", id, t.Txid, err)
			}
			all = append(all, dashTx{id, t.Txid, h, t.TxTime})
		}
	}
	var bad []string
	if len(all) < 5 {
		bad = append(bad, fmt.Sprintf("세 계정의 API 거래 항목이 %d개, 5개 이상이어야 한다", len(all)))
	}
	want := sortDashTx(all)
	if len(want) > 5 {
		want = want[:5]
	}
	var got []string
	for _, m := range startTagsWithAttr(doc, "data-txid") {
		got = append(got, m["data-txid"])
	}
	if len(got) != 5 {
		bad = append(bad, fmt.Sprintf("화면의 data-txid가 %d개, 5개여야 한다", len(got)))
	}
	for i := 0; i < len(got) && i < len(want); i++ {
		if got[i] != want[i].Txid {
			bad = append(bad, fmt.Sprintf("최근 거래 %d번째 data-txid %s, 기대 %s(계정 %d)", i+1, got[i], want[i].Txid, want[i].Account))
		}
	}
	if len(got) != 5 || len(want) != 5 {
		bad = append(bad, fmt.Sprintf("화면 %v, 기대 %v", got, wantTxids(want)))
	}

	nodes := startTagsWithAttr(doc, "data-node-blocks")
	if len(nodes) == 0 {
		bad = append(bad, "data-node-blocks가 없다")
	} else {
		bc, err := e.blockCount()
		if err != nil {
			bad = append(bad, fmt.Sprintf("getblockcount: %v", err))
		} else {
			for _, m := range nodes {
				v, err := attrInt(m, "data-node-blocks")
				if err != nil {
					bad = append(bad, err.Error())
				} else if v != bc {
					bad = append(bad, fmt.Sprintf("data-node-blocks %d, getblockcount %d", v, bc))
				}
			}
		}
	}
	if len(startTagsWithAttr(doc, "data-sync-running")) == 0 {
		bad = append(bad, "data-sync-running 속성이 없다")
	}
	return failIf(bad)
}

func wantTxids(l []dashTx) []string {
	var out []string
	for _, t := range l {
		out = append(out, t.Txid)
	}
	return out
}
