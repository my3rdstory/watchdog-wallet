package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

// 7.5절 SYNC 표: 첫 동기화.
//
// 출력 규칙(at_acct.go와 같다): 실패 문구에는 상태 코드, Location, 계정 ID, 숫자만 쓰고
// 응답 본문 전체와 RPC 비밀번호를 붙이지 않는다. 개인 키가 나오는 호출은 하지 않는다.

func init() {
	register(Test{"AT-SYNC-01", "SYNC", "세 계정의 첫 동기화가 끝날 때까지 W", atSync01})
	register(Test{"AT-SYNC-02", "SYNC", "같은 상태", atSync02})
	register(Test{"AT-SYNC-03", "SYNC", "같은 상태", atSync03})
	register(Test{"AT-SYNC-04", "SYNC", "A1의 탐색 창 넓히기", atSync04})
	register(Test{"AT-SYNC-05", "SYNC", "계정마다 실행을 오래된 것부터 보아 result가 ok인 첫 실행(첫 동기화를 마친 실행)까지의 실행들(그 사이의 error, cancelled, interrupted 실행 포함)", atSync05})
	register(Test{"AT-SYNC-06", "SYNC", "계정마다 두 주소 체인의 여유분", atSync06})
	register(Test{"AT-SYNC-07", "SYNC", "A3을 지우고 다시 등록해 첫 동기화를 돌린다. 0.2초마다 본 /api/sync/status의 running.account_id가 새 A3임을 확인한 직후 A2를 지우고 다시 등록한다. 그다음 W", atSync07})
}

// firstSyncDone은 AT-SYNC-01의 W가 성공했는지다. AT-SYNC-02~06은 이 상태를 쓴다.
var firstSyncDone bool

const notFirstSyncMsg = "AT-SYNC-01의 W가 끝나지 않아 첫 동기화를 마친 상태가 아니다"

// accountIDList는 A1, A2, A3의 ID를 돌려준다. 0이 있으면 오류다.
func accountIDList(e *Env) ([]int64, []int, error) {
	var ids64 []int64
	var ids []int
	for i, id := range e.AccountIDs {
		if id <= 0 {
			return nil, nil, fmt.Errorf("A%d의 ID가 없다(AT-ACCT-0%d가 먼저 통과해야 한다)", i+1, map[bool]int{true: 1, false: 2}[i == 0])
		}
		ids64 = append(ids64, id)
		ids = append(ids, int(id))
	}
	return ids64, ids, nil
}

// clearMempoolChecked는 Reconcile과 같은 멤풀 비우기와 «비었는지 다시 확인»이다(7.3절).
func clearMempoolChecked(e *Env) error {
	if err := ClearMempool(e.CLI); err != nil {
		return err
	}
	var mi struct {
		Size int `json:"size"`
	}
	if err := e.CLI.JSON(CallOpts{}, &mi, "getmempoolinfo"); err != nil {
		return err
	}
	if mi.Size != 0 {
		return fmt.Errorf("블록을 만든 뒤에도 멤풀에 거래가 %d개 남아 있다", mi.Size)
	}
	return nil
}

func atSync01(e *Env) Result {
	firstSyncDone = false
	_, ids, err := accountIDList(e)
	if err != nil {
		return Fail("%v", err)
	}
	if err := clearMempoolChecked(e); err != nil {
		return Fail("%v", err)
	}
	if err := e.WaitSync(ids); err != nil {
		return Fail("W: %v", err)
	}
	firstSyncDone = true
	if err := e.CheckUTXOs(ids); err != nil {
		return Fail("%v", err)
	}
	return Pass()
}

// firstSyncIDs는 AT-SYNC-02~06이 쓰는 계정 ID를 돌려준다.
func firstSyncIDs(e *Env) ([]int64, []int, error) {
	if !firstSyncDone {
		return nil, nil, fmt.Errorf(notFirstSyncMsg)
	}
	return accountIDList(e)
}

func atSync02(e *Env) Result {
	_, ids, err := firstSyncIDs(e)
	if err != nil {
		return Fail("%v", err)
	}
	if err := e.CheckBalance(ids); err != nil {
		return Fail("%v", err)
	}
	return Pass()
}

func atSync03(e *Env) Result {
	_, ids, err := firstSyncIDs(e)
	if err != nil {
		return Fail("%v", err)
	}
	if err := e.CheckTransactions("SYNC", ids); err != nil {
		return Fail("%v", err)
	}
	return Pass()
}

// ---- 계정 sync 객체와 실행 기록 읽기 ----

type syncBranches struct {
	External optInt `json:"external"`
	Internal optInt `json:"internal"`
}

func (s *syncBranches) branch(b int) optInt {
	if b == 0 {
		return s.External
	}
	return s.Internal
}

type accountSync struct {
	Sync struct {
		KeepEnd  syncBranches `json:"keep_end"`
		LastUsed syncBranches `json:"last_used"`
	} `json:"sync"`
}

func getAccountSync(e *Env, id int64) (*accountSync, error) {
	var a accountSync
	if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d", id), &a); err != nil {
		return nil, err
	}
	return &a, nil
}

// branchNumbers는 한 주소 체인의 keep_end(필수)와 last_used(null 가능)를 엄격하게 읽는다.
func branchNumbers(a *accountSync, b int) (keepEnd int64, lastUsed *int64, err error) {
	name := []string{"external", "internal"}[b]
	keepEnd, err = a.Sync.KeepEnd.branch(b).req("sync.keep_end." + name)
	if err != nil {
		return 0, nil, err
	}
	lastUsed, err = a.Sync.LastUsed.branch(b).nullable("sync.last_used." + name)
	if err != nil {
		return 0, nil, err
	}
	return keepEnd, lastUsed, nil
}

type passItem struct {
	Kind       string          `json:"kind"`
	External   json.RawMessage `json:"external"`
	Internal   json.RawMessage `json:"internal"`
	FromHeight optInt          `json:"from_height"`
	ToHeight   optInt          `json:"to_height"`
}

type runObj struct {
	ID        optInt          `json:"id"`
	Trigger   string          `json:"trigger"`
	Result    optStr          `json:"result"`
	EndHeight optInt          `json:"end_height"`
	Passes    json.RawMessage `json:"passes"`
}

// runInfo는 해석을 마친 실행이다.
type runInfo struct {
	ID        int64
	Trigger   string
	Result    string // null이면 ""
	EndHeight *int64
	Passes    []passItem
}

// getRuns는 /api/sync/runs?account={id}를 읽어 id가 작은(오래된) 것부터 돌려준다.
func getRuns(e *Env, id int64) ([]runInfo, error) {
	var res struct {
		Runs *[]runObj `json:"runs"`
	}
	path := fmt.Sprintf("/api/sync/runs?account=%d", id)
	if err := e.HTTP.GetJSON(path, &res); err != nil {
		return nil, err
	}
	if res.Runs == nil {
		return nil, fmt.Errorf("GET %s: runs 필드가 없거나 null이다", path)
	}
	var out []runInfo
	for _, r := range *res.Runs {
		rid, err := r.ID.req("id")
		if err != nil {
			return nil, fmt.Errorf("계정 %d의 실행: %v", id, err)
		}
		ri := runInfo{ID: rid, Trigger: r.Trigger}
		rs, err := r.Result.nullable("result")
		if err != nil {
			return nil, fmt.Errorf("계정 %d 실행 %d: %v", id, rid, err)
		}
		if rs != nil {
			ri.Result = *rs
		}
		ri.EndHeight, err = r.EndHeight.nullable("end_height")
		if err != nil {
			return nil, fmt.Errorf("계정 %d 실행 %d: %v", id, rid, err)
		}
		if strings.HasPrefix(strings.TrimSpace(string(r.Passes)), "[") {
			if err := json.Unmarshal(r.Passes, &ri.Passes); err != nil {
				return nil, fmt.Errorf("계정 %d 실행 %d: passes 해석 실패", id, rid)
			}
		} else {
			return nil, fmt.Errorf("계정 %d 실행 %d: passes가 JSON 배열이 아니다", id, rid)
		}
		out = append(out, ri)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// ---- AT-SYNC-04 ----

func atSync04(e *Env) Result {
	ids, _, err := firstSyncIDs(e)
	if err != nil {
		return Fail("%v", err)
	}
	a1 := ids[A1]
	acct, err := getAccountSync(e, a1)
	if err != nil {
		return Fail("%v", err)
	}
	keepEnd, lastUsed, err := branchNumbers(acct, 0)
	if err != nil {
		return Fail("A1: %v", err)
	}
	var bad []string
	if lastUsed == nil {
		bad = append(bad, "A1의 sync.last_used.external이 null이다, 1500 이상을 기대함")
	} else {
		if *lastUsed < 1500 {
			bad = append(bad, fmt.Sprintf("A1의 sync.last_used.external이 %d, 1500 이상을 기대함", *lastUsed))
		}
		if keepEnd != *lastUsed+10 {
			bad = append(bad, fmt.Sprintf("A1의 sync.keep_end.external이 %d, last_used + 10 = %d를 기대함", keepEnd, *lastUsed+10))
		}
	}
	rows, err := accountAddresses(e, a1, 0)
	if err != nil {
		return Fail("%v", err)
	}
	if int64(len(rows)) != keepEnd+1 {
		bad = append(bad, fmt.Sprintf("A1 입금 주소 목록 수가 %d, keep_end.external + 1 = %d를 기대함", len(rows), keepEnd+1))
	}
	runs, err := getRuns(e, a1)
	if err != nil {
		return Fail("%v", err)
	}
	if len(runs) == 0 {
		bad = append(bad, "A1의 실행이 없다")
		return failIf(bad)
	}
	first := runs[0]
	if !hasBackfillFrom(first.Passes, 1000) {
		bad = append(bad, fmt.Sprintf("A1 첫 실행(id %d, trigger %q)의 passes에 external 범위가 1000에서 시작하는 backfill 항목이 없다(항목 %d개)", first.ID, first.Trigger, len(first.Passes)))
	}
	return failIf(bad)
}

// hasBackfillFrom은 kind가 backfill이고 external이 두 정수 배열이며 external[0]이 from인 항목이 있는지다.
func hasBackfillFrom(passes []passItem, from int64) bool {
	for _, p := range passes {
		if p.Kind != "backfill" {
			continue
		}
		var ext []int64
		if err := json.Unmarshal(p.External, &ext); err != nil || len(ext) != 2 {
			continue
		}
		if ext[0] == from {
			return true
		}
	}
	return false
}

// ---- AT-SYNC-05 ----

type span struct{ From, To int64 }

// checkCover는 구간들이 높이 0부터 end까지 빈틈과 겹침 없이 한 번씩 덮는지 본다.
func checkCover(spans []span, end int64) error {
	if len(spans) == 0 {
		return fmt.Errorf("scan 항목이 없다")
	}
	s := append([]span(nil), spans...)
	for _, x := range s {
		if x.From > x.To {
			return fmt.Errorf("scan 항목 [%d, %d]의 from_height가 to_height보다 크다", x.From, x.To)
		}
	}
	sort.SliceStable(s, func(i, j int) bool {
		if s[i].From != s[j].From {
			return s[i].From < s[j].From
		}
		return s[i].To < s[j].To
	})
	if s[0].From != 0 {
		return fmt.Errorf("첫 scan 항목이 높이 %d에서 시작한다, 0을 기대함", s[0].From)
	}
	for i := 1; i < len(s); i++ {
		prev, cur := s[i-1], s[i]
		if cur.From <= prev.To {
			return fmt.Errorf("scan 항목 [%d, %d]와 [%d, %d]가 겹친다", prev.From, prev.To, cur.From, cur.To)
		}
		if cur.From != prev.To+1 {
			return fmt.Errorf("높이 %d부터 %d까지 빈틈이 있다", prev.To+1, cur.From-1)
		}
	}
	if last := s[len(s)-1].To; last != end {
		return fmt.Errorf("마지막 scan 항목이 높이 %d에서 끝난다, ok 실행의 end_height %d를 기대함", last, end)
	}
	return nil
}

// scanSpans는 실행들의 passes에서 scan 항목만 모은다. scan, backfill이 아닌 kind는 오류다.
func scanSpans(runs []runInfo) ([]span, error) {
	var out []span
	for _, r := range runs {
		for _, p := range r.Passes {
			switch p.Kind {
			case "backfill":
			case "scan":
				from, err := p.FromHeight.req("from_height")
				if err != nil {
					return nil, fmt.Errorf("실행 %d: %v", r.ID, err)
				}
				to, err := p.ToHeight.req("to_height")
				if err != nil {
					return nil, fmt.Errorf("실행 %d: %v", r.ID, err)
				}
				out = append(out, span{from, to})
			default:
				return nil, fmt.Errorf("실행 %d의 passes 항목 kind가 %q, scan 또는 backfill을 기대함(6.5.9절)", r.ID, p.Kind)
			}
		}
	}
	return out, nil
}

// untilFirstOK는 오래된 것부터 정렬된 실행에서 result가 ok인 첫 실행까지를 돌려준다. 없으면 ok가 false다.
func untilFirstOK(runs []runInfo) ([]runInfo, bool) {
	for i, r := range runs {
		if r.Result == "ok" {
			return runs[:i+1], true
		}
	}
	return nil, false
}

func atSync05(e *Env) Result {
	ids, _, err := firstSyncIDs(e)
	if err != nil {
		return Fail("%v", err)
	}
	var bad []string
	for i, id := range ids {
		name := fmt.Sprintf("A%d(계정 %d)", i+1, id)
		runs, err := getRuns(e, id)
		if err != nil {
			return Fail("%s: %v", name, err)
		}
		upto, ok := untilFirstOK(runs)
		if !ok {
			bad = append(bad, fmt.Sprintf("%s: result가 ok인 실행이 없다(실행 %d개)", name, len(runs)))
			continue
		}
		okRun := upto[len(upto)-1]
		if okRun.EndHeight == nil {
			bad = append(bad, fmt.Sprintf("%s: ok 실행 %d의 end_height가 null이다", name, okRun.ID))
			continue
		}
		spans, err := scanSpans(upto)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		if err := checkCover(spans, *okRun.EndHeight); err != nil {
			bad = append(bad, fmt.Sprintf("%s: %v(실행 %d개)", name, err, len(upto)))
		}
	}
	return failIf(bad)
}

// ---- AT-SYNC-06 ----

func atSync06(e *Env) Result {
	ids, _, err := firstSyncIDs(e)
	if err != nil {
		return Fail("%v", err)
	}
	var bad []string
	for i, id := range ids {
		name := fmt.Sprintf("A%d(계정 %d)", i+1, id)
		acct, err := getAccountSync(e, id)
		if err != nil {
			return Fail("%s: %v", name, err)
		}
		for b, bn := range []string{"external", "internal"} {
			keepEnd, lastUsed, err := branchNumbers(acct, b)
			if err != nil {
				bad = append(bad, fmt.Sprintf("%s: %v", name, err))
				continue
			}
			want := int64(9)
			if lastUsed != nil {
				want = *lastUsed + 10
			}
			if keepEnd != want {
				if lastUsed != nil {
					bad = append(bad, fmt.Sprintf("%s: keep_end.%s가 %d, last_used %d + 10 = %d를 기대함", name, bn, keepEnd, *lastUsed, want))
				} else {
					bad = append(bad, fmt.Sprintf("%s: last_used.%s가 null이고 keep_end.%s가 %d, 9를 기대함", name, bn, bn, keepEnd))
				}
			}
			rows, err := accountAddresses(e, id, b)
			if err != nil {
				return Fail("%s: %v", name, err)
			}
			if int64(len(rows)) != keepEnd+1 {
				bad = append(bad, fmt.Sprintf("%s: branch=%d 주소 목록 수가 %d, keep_end + 1 = %d를 기대함", name, b, len(rows), keepEnd+1))
			}
		}
	}
	return failIf(bad)
}

// ---- AT-SYNC-07 ----

// deleteAccountByID는 POST /accounts/{id}/delete를 보내 303 /인지 본다.
func deleteAccountByID(e *Env, id int64) error {
	origin, err := originOf(e.Cfg.URL)
	if err != nil {
		return fmt.Errorf("-url에서 출처를 계산하지 못했다")
	}
	r, err := e.HTTP.PostFormWith(fmt.Sprintf("/accounts/%d/delete", id), url.Values{}, map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"})
	if err != nil {
		return fmt.Errorf("계정 %d 지우기 요청 실패: %s", id, describeNetErr(err))
	}
	if r.Status != 303 {
		return fmt.Errorf("계정 %d 지우기: 응답 상태 %d, 303을 기대함", id, r.Status)
	}
	if r.Location() != "/" {
		return fmt.Errorf("계정 %d 지우기: Location이 %q, /를 기대함", id, r.Location())
	}
	return nil
}

// statusView는 /api/sync/status에서 SYNC 영역이 보는 값이다.
type statusView struct {
	RunningID *int64
	Queue     []int64
	States    map[int64]string
}

func getSyncStatus(e *Env) (*statusView, error) {
	var st struct {
		Running  json.RawMessage `json:"running"`
		Queue    *[]optInt       `json:"queue"`
		Accounts *[]struct {
			ID    optInt `json:"id"`
			State string `json:"state"`
		} `json:"accounts"`
	}
	if err := e.HTTP.GetJSON("/api/sync/status", &st); err != nil {
		return nil, err
	}
	v := &statusView{States: map[int64]string{}}
	rr := strings.TrimSpace(string(st.Running))
	if rr == "" {
		return nil, fmt.Errorf("running 필드가 없다")
	}
	if rr != "null" {
		var run struct {
			AccountID optInt `json:"account_id"`
		}
		if err := json.Unmarshal(st.Running, &run); err != nil {
			return nil, fmt.Errorf("running 해석 실패")
		}
		id, err := run.AccountID.req("running.account_id")
		if err != nil {
			return nil, err
		}
		v.RunningID = &id
	}
	if st.Queue == nil {
		return nil, fmt.Errorf("queue가 없거나 null이다")
	}
	for _, q := range *st.Queue {
		id, err := q.req("queue 항목")
		if err != nil {
			return nil, err
		}
		v.Queue = append(v.Queue, id)
	}
	if st.Accounts == nil {
		return nil, fmt.Errorf("accounts가 없거나 null이다")
	}
	for _, a := range *st.Accounts {
		id, err := a.ID.req("accounts[].id")
		if err != nil {
			return nil, err
		}
		v.States[id] = a.State
	}
	return v, nil
}

func (v *statusView) describe() string {
	run := "null"
	if v.RunningID != nil {
		run = fmt.Sprint(*v.RunningID)
	}
	return fmt.Sprintf("running.account_id=%s, queue=%v, accounts 상태=%v", run, v.Queue, v.States)
}

func containsID(l []int64, id int64) bool {
	for _, x := range l {
		if x == id {
			return true
		}
	}
	return false
}

// waitRunning은 0.2초마다 /api/sync/status만 보아 running.account_id가 id가 될 때까지 기다린다.
func waitRunning(e *Env, id int64) error {
	deadline := time.Now().Add(e.Cfg.Timeout)
	last := "아직 확인하지 않음"
	for {
		v, err := getSyncStatus(e)
		if err != nil {
			last = "확인 오류: " + err.Error()
		} else {
			last = v.describe()
			if v.RunningID != nil && *v.RunningID == id {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("새 A3(계정 %d)가 %s 안에 running이 되지 않았다. 마지막 상태: %s", id, e.Cfg.Timeout, last)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func atSync07(e *Env) Result {
	oldA3, oldA2 := e.AccountIDs[A3], e.AccountIDs[A2]
	if oldA3 <= 0 || oldA2 <= 0 || e.AccountIDs[A1] <= 0 {
		return Fail("계정 ID가 없다(AT-ACCT-01, AT-ACCT-02, AT-ACCT-08이 먼저 통과해야 한다)")
	}
	// a. A3을 지우고 다시 등록한다.
	if err := deleteAccountByID(e, oldA3); err != nil {
		return Fail("%v", err)
	}
	e.AccountIDs[A3] = 0
	newA3, err := registerAccount(e, A3)
	if err != nil {
		return Fail("A3 다시 등록: %v", err)
	}
	// b. 새 A3이 running이 될 때까지.
	if err := waitRunning(e, newA3); err != nil {
		return Fail("%v", err)
	}
	// c. 확인 직후 A2를 지우고 다시 등록한다. 사이에 다른 요청을 넣지 않는다.
	if err := deleteAccountByID(e, oldA2); err != nil {
		return Fail("%v", err)
	}
	e.AccountIDs[A2] = 0
	newA2, err := registerAccount(e, A2)
	if err != nil {
		return Fail("A2 다시 등록: %v", err)
	}
	// d. 등록 직후 상태.
	var bad []string
	v, err := getSyncStatus(e)
	if err != nil {
		bad = append(bad, fmt.Sprintf("등록 직후 /api/sync/status: %v", err))
	} else {
		if v.RunningID == nil || *v.RunningID != newA3 {
			bad = append(bad, fmt.Sprintf("등록 직후 running.account_id가 새 A3(%d)가 아니다(%s)", newA3, v.describe()))
		}
		if !containsID(v.Queue, newA2) {
			bad = append(bad, fmt.Sprintf("등록 직후 queue에 새 A2(%d)가 없다(%s)", newA2, v.describe()))
		}
		if s := v.States[newA3]; s != "running" {
			bad = append(bad, fmt.Sprintf("등록 직후 새 A3(%d)의 state가 %q, running을 기대함", newA3, s))
		}
		if s := v.States[newA2]; s != "queued" {
			bad = append(bad, fmt.Sprintf("등록 직후 새 A2(%d)의 state가 %q, queued를 기대함", newA2, s))
		}
	}
	// e. 어긋나도 돌린다.
	_, ids, err := accountIDList(e)
	if err != nil {
		return Fail("%v", err)
	}
	if err := e.Reconcile("SYNC", ids); err != nil {
		bad = append(bad, fmt.Sprintf("W 뒤 대조: %v", err))
	}
	return failIf(bad)
}
