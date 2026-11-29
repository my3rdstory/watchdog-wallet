package main

import (
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// 7.5절 INCR 표: 증분 동기화와 재조직.
//
// 출력 규칙(at_sync.go와 같다): 실패 문구에는 상태 코드, Location, 계정 ID, 실행 ID, 높이, 거래 ID만 쓰고
// 응답 본문 전체와 RPC 비밀번호를 붙이지 않는다. 개인 키가 나오는 호출은 하지 않는다.
//
// 시각 비교 방법(PRD가 정밀도를 정하지 않아 고른 것): 앱의 started_at/finished_at이 초 단위일 수 있으므로
// «요청 뒤에 시작», «t 뒤에 끝남»을 시각이 아니라 실행 목록 스냅샷으로 가른다.
//   - 기준 직전에 GET /api/sync/runs(account 없이)를 찍는다. 가장 큰 실행 id를 MaxID, finished_at이 null인
//     실행의 id를 Open에 둔다.
//   - «그 뒤에 시작한 실행» = id가 MaxID보다 크다(sync_runs.id는 늘어나기만 한다).
//   - «그 뒤에 끝난 실행» = id가 MaxID보다 크거나 Open에 있다.
//   - 겹침은 끝점이 같은 것(앞 finished_at == 뒤 started_at)을 겹침으로 보지 않는다(엄격 부등호).

func init() {
	register(Test{"AT-INCR-01", "INCR", "보내기 직전에 A1의 checkpoint_height를 c, 그 시각을 t로 적는다. 채굴 지갑이 A1의 입금 주소 7번에 0.05 BTC를 보내고 블록 하나를 만든 뒤 W", atIncr01})
	register(Test{"AT-INCR-02", "INCR", "시험용 서명 지갑이 채굴 지갑으로 0.05 BTC를 보낸 거래 T를 블록 B(높이 H)에 넣고 W. 그다음 invalidateblock B, generateblock <채굴 지갑 주소> '[]'를 두 번 하고 W. 마지막으로 블록 하나를 만들고 W", atIncr02})
	register(Test{"AT-INCR-03", "INCR", "세 계정에 POST /accounts/{id}/sync를 연달아 보낸다", atIncr03})
	register(Test{"AT-INCR-04", "INCR", "A3을 지우고 다시 등록해 첫 동기화를 돌린다. /api/sync/status의 running.account_id가 새 A3임을 확인한 직후 A1에 POST /accounts/{id}/sync를 0.1초 간격으로 세 번 보내고, 곧바로 /api/sync/status를 한 번 본다. 그다음 running이 null이고 queue가 빌 때까지 0.2초마다 /api/sync/status를 본다(-timeout까지). 마지막으로 GET /sync?notice=already", atIncr04})
	register(Test{"AT-INCR-05", "INCR", "블록 하나를 만들고 아무 요청도 보내지 않는다", atIncr05})
}

// ---- 실행 목록(계정 구분 없이)과 스냅샷 ----

// runFull은 5.5절 실행 객체에서 INCR 영역이 보는 값이다. runInfo(at_sync.go)를 품어 scanSpans를 그대로 쓴다.
type runFull struct {
	runInfo
	AccountID   int64
	Started     time.Time
	Finished    *time.Time // null이면 nil
	StartHeight *int64
	RollbackTo  *int64
}

type runFullObj struct {
	ID          optInt          `json:"id"`
	AccountID   optInt          `json:"account_id"`
	Trigger     string          `json:"trigger"`
	StartedAt   optStr          `json:"started_at"`
	FinishedAt  optStr          `json:"finished_at"`
	Result      optStr          `json:"result"`
	StartHeight optInt          `json:"start_height"`
	EndHeight   optInt          `json:"end_height"`
	Rollback    optInt          `json:"reorg_rollback_to"`
	Passes      json.RawMessage `json:"passes"`
}

func parseRunTime(o optStr, name string) (*time.Time, error) {
	p, err := o.nullable(name)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339Nano, *p)
	if err != nil {
		return nil, fmt.Errorf("%s가 RFC 3339 시각이 아니다", name)
	}
	return &t, nil
}

func decodeRunFull(r runFullObj) (runFull, error) {
	var out runFull
	id, err := r.ID.req("id")
	if err != nil {
		return out, err
	}
	out.ID = id
	if out.AccountID, err = r.AccountID.req("account_id"); err != nil {
		return out, fmt.Errorf("실행 %d: %v", id, err)
	}
	out.Trigger = r.Trigger
	st, err := parseRunTime(r.StartedAt, "started_at")
	if err != nil {
		return out, fmt.Errorf("실행 %d: %v", id, err)
	}
	if st == nil {
		return out, fmt.Errorf("실행 %d: started_at이 null이다", id)
	}
	out.Started = *st
	if out.Finished, err = parseRunTime(r.FinishedAt, "finished_at"); err != nil {
		return out, fmt.Errorf("실행 %d: %v", id, err)
	}
	rs, err := r.Result.nullable("result")
	if err != nil {
		return out, fmt.Errorf("실행 %d: %v", id, err)
	}
	if rs != nil {
		out.Result = *rs
	}
	if out.StartHeight, err = r.StartHeight.nullable("start_height"); err != nil {
		return out, fmt.Errorf("실행 %d: %v", id, err)
	}
	if out.EndHeight, err = r.EndHeight.nullable("end_height"); err != nil {
		return out, fmt.Errorf("실행 %d: %v", id, err)
	}
	if out.RollbackTo, err = r.Rollback.nullable("reorg_rollback_to"); err != nil {
		return out, fmt.Errorf("실행 %d: %v", id, err)
	}
	if !strings.HasPrefix(strings.TrimSpace(string(r.Passes)), "[") {
		return out, fmt.Errorf("실행 %d: passes가 JSON 배열이 아니다", id)
	}
	if err := json.Unmarshal(r.Passes, &out.Passes); err != nil {
		return out, fmt.Errorf("실행 %d: passes 해석 실패", id)
	}
	return out, nil
}

// getAllRuns는 GET /api/sync/runs(account 없이)를 읽어 id가 작은(오래된) 것부터 돌려준다.
func getAllRuns(e *Env) ([]runFull, error) {
	var res struct {
		Runs *[]runFullObj `json:"runs"`
	}
	if err := e.HTTP.GetJSON("/api/sync/runs", &res); err != nil {
		return nil, err
	}
	if res.Runs == nil {
		return nil, fmt.Errorf("GET /api/sync/runs: runs 필드가 없거나 null이다")
	}
	var out []runFull
	for _, o := range *res.Runs {
		r, err := decodeRunFull(o)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// runsOf는 한 계정의 실행만 id 순서로 돌려준다.
func runsOf(runs []runFull, account int64) []runFull {
	var out []runFull
	for _, r := range runs {
		if r.AccountID == account {
			out = append(out, r)
		}
	}
	return out
}

// snapshot은 기준 시각 직전의 실행 목록에서 뽑은 값이다.
type snapshot struct {
	MaxID int64
	Open  map[int64]bool // 찍을 때 finished_at이 null이던 실행
}

func makeSnapshot(runs []runFull) snapshot {
	s := snapshot{Open: map[int64]bool{}}
	for _, r := range runs {
		if r.ID > s.MaxID {
			s.MaxID = r.ID
		}
		if r.Finished == nil {
			s.Open[r.ID] = true
		}
	}
	return s
}

func takeSnapshot(e *Env) (snapshot, error) {
	runs, err := getAllRuns(e)
	if err != nil {
		return snapshot{}, err
	}
	return makeSnapshot(runs), nil
}

// startedAfter는 기준 뒤에 시작한 실행이다.
func (s snapshot) startedAfter(r runFull) bool { return r.ID > s.MaxID }

// endedAfter는 기준 뒤에 끝난 실행이다(기준 뒤에 시작했거나 기준 때 돌고 있었다).
func (s snapshot) endedAfter(r runFull) bool { return r.ID > s.MaxID || s.Open[r.ID] }

func filterRuns(runs []runFull, keep func(runFull) bool) []runFull {
	var out []runFull
	for _, r := range runs {
		if keep(r) {
			out = append(out, r)
		}
	}
	return out
}

// ---- 구간 덮기 ----

// checkCoverFrom은 구간들이 높이 from부터 end까지 빈틈과 겹침 없이 한 번씩 덮는지 본다.
// checkCover(at_sync.go)는 from이 0인 경우다. 항목이 없으면 오류다.
func checkCoverFrom(spans []span, from, end int64) error {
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
	if s[0].From != from {
		return fmt.Errorf("첫 scan 항목이 높이 %d에서 시작한다, %d를 기대함", s[0].From, from)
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
		return fmt.Errorf("마지막 scan 항목이 높이 %d에서 끝난다, 마지막 실행의 end_height %d를 기대함", last, end)
	}
	return nil
}

// checkIncremental은 AT-INCR-01의 실행 판정이다. runs는 t 뒤에 끝난 한 계정의 실행이다.
// 가장 먼저 시작한 실행(id가 가장 작다)의 start_height가 c + 1이고, scan 항목을 합치면
// c + 1부터 마지막 실행의 end_height까지 빈틈과 겹침 없이 한 번씩 덮는다. 마지막 end_height는 c보다 커야 한다
// (블록을 만든 뒤라 덮을 구간이 비어 있을 수 없다).
func checkIncremental(runs []runFull, c int64) error {
	if len(runs) == 0 {
		return fmt.Errorf("t 뒤에 끝난 실행이 없다")
	}
	// 표는 finished_at이 t 뒤인 실행만 본다. 아직 도는 실행(finished_at이 null)은 넣지 않는다.
	var sorted []runFull
	for _, r := range runs {
		if r.Finished != nil {
			sorted = append(sorted, r)
		}
	}
	if len(sorted) == 0 {
		return fmt.Errorf("t 뒤에 끝난 실행이 없다")
	}
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	first, last := sorted[0], sorted[len(sorted)-1]
	if first.StartHeight == nil {
		return fmt.Errorf("가장 먼저 시작한 실행 %d의 start_height가 null이다", first.ID)
	}
	if *first.StartHeight != c+1 {
		return fmt.Errorf("가장 먼저 시작한 실행 %d의 start_height가 %d, c + 1 = %d를 기대함", first.ID, *first.StartHeight, c+1)
	}
	if last.EndHeight == nil {
		return fmt.Errorf("마지막 실행 %d의 end_height가 null이다(result %q)", last.ID, last.Result)
	}
	if *last.EndHeight <= c {
		return fmt.Errorf("마지막 실행 %d의 end_height가 %d, c = %d보다 커야 한다(블록을 만든 뒤다)", last.ID, *last.EndHeight, c)
	}
	var infos []runInfo
	for _, r := range sorted {
		infos = append(infos, r.runInfo)
	}
	spans, err := scanSpans(infos)
	if err != nil {
		return err
	}
	if err := checkCoverFrom(spans, c+1, *last.EndHeight); err != nil {
		return fmt.Errorf("%v(실행 %d개, c = %d)", err, len(sorted), c)
	}
	return nil
}

// ---- 겹침과 상태 모양 ----

// overlapPairs는 겹치는 실행 쌍을 설명하는 문구를 돌려준다. finished_at이 null이면 끝나지 않은 것으로 본다.
// 끝점이 같은 것(앞 finished_at == 뒤 started_at)은 겹침이 아니다. 같은 id 순서가 시작 순서라는 점도 쓴다:
// 큰 id의 started_at이 작은 id의 finished_at보다 앞서면 겹친다.
func overlapPairs(runs []runFull) []string {
	s := append([]runFull(nil), runs...)
	sort.SliceStable(s, func(i, j int) bool { return s[i].ID < s[j].ID })
	before := func(a time.Time, b *time.Time) bool { return b == nil || a.Before(*b) } // a < b (b가 nil이면 +무한)
	var out []string
	for i := 0; i < len(s); i++ {
		for j := i + 1; j < len(s); j++ {
			a, b := s[i], s[j]
			// 엄격 부등호: a.started < b.finished 이고 b.started < a.finished
			sym := before(a.Started, b.Finished) && before(b.Started, a.Finished)
			// id 순서: b가 a보다 나중에 시작했으니 a.finished <= b.started여야 한다
			ord := a.Finished == nil || a.Finished.After(b.Started)
			if sym || ord {
				out = append(out, fmt.Sprintf("실행 %d(계정 %d)와 실행 %d(계정 %d)의 [started_at, finished_at]가 겹친다", a.ID, a.AccountID, b.ID, b.AccountID))
			}
		}
	}
	return out
}

// openRuns는 기준 뒤에 시작했거나 기준 때 돌고 있었고 지금 finished_at이 null인 실행이다.
// 둘 이상이 한꺼번에 있으면 시작했지만 끝나지 않은 실행이 둘이므로 겹친다(시각 정밀도와 무관하다).
func openRuns(runs []runFull, snap snapshot) []runFull {
	return filterRuns(runs, func(r runFull) bool { return snap.endedAfter(r) && r.Finished == nil })
}

func describeOpen(open []runFull, at time.Time) string {
	var parts []string
	for _, r := range open {
		parts = append(parts, fmt.Sprintf("실행 %d(계정 %d)", r.ID, r.AccountID))
	}
	return fmt.Sprintf("%s 폴링에서 끝나지 않은 실행이 %d개 동시에 있다(%s)", at.Format("15:04:05.000"), len(open), strings.Join(parts, ", "))
}

// runningShapeErr는 /api/sync/status의 running이 null 또는 객체 하나인지 본다.
func runningShapeErr(raw json.RawMessage) error {
	t := strings.TrimSpace(string(raw))
	switch {
	case t == "":
		return fmt.Errorf("running 필드가 없다")
	case t == "null":
		return nil
	case strings.HasPrefix(t, "{"):
		return nil
	case strings.HasPrefix(t, "["):
		return fmt.Errorf("running이 배열이다, null 또는 객체 하나를 기대함")
	}
	return fmt.Errorf("running이 null도 객체도 아니다")
}

// statusRaw는 /api/sync/status를 running 모양까지 보존해 읽은 값이다.
type statusRaw struct {
	ShapeErr  error
	RunningID *int64
	Queue     []int64
}

func (s *statusRaw) idle() bool { return s.ShapeErr == nil && s.RunningID == nil && len(s.Queue) == 0 }

func getStatusRaw(e *Env) (*statusRaw, error) {
	var st struct {
		Running json.RawMessage `json:"running"`
		Queue   *[]optInt       `json:"queue"`
	}
	if err := e.HTTP.GetJSON("/api/sync/status", &st); err != nil {
		return nil, err
	}
	v := &statusRaw{ShapeErr: runningShapeErr(st.Running)}
	if v.ShapeErr == nil && strings.TrimSpace(string(st.Running)) != "null" {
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
	return v, nil
}

// ---- 공통 도우미 ----

const syncPollEvery = 200 * time.Millisecond

var syncLocRe = regexp.MustCompile(`^/sync\?notice=(queued|already)$`)

// postAccountSync는 POST /accounts/{id}/sync를 보낸다. 리디렉션은 따라가지 않는다.
func postAccountSync(e *Env, id int64) (*Response, error) {
	origin, err := originOf(e.Cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("-url에서 출처를 계산하지 못했다")
	}
	r, err := e.HTTP.PostFormWith(fmt.Sprintf("/accounts/%d/sync", id), url.Values{}, map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"})
	if err != nil {
		return nil, fmt.Errorf("계정 %d 동기화 요청 실패: %s", id, describeNetErr(err))
	}
	return r, nil
}

// syncNotice는 동기화 요청의 응답이 303이고 Location이 /sync?notice=queued|already인지 보고 notice를 돌려준다.
func syncNotice(r *Response) (string, error) {
	if r.Status != 303 {
		return "", fmt.Errorf("응답 상태 %d, 303을 기대함", r.Status)
	}
	m := syncLocRe.FindStringSubmatch(r.Location())
	if m == nil {
		return "", fmt.Errorf("Location이 %q, /sync?notice=queued 또는 /sync?notice=already를 기대함", r.Location())
	}
	return m[1], nil
}

func (e *Env) checkpointOf(id int64) (int64, error) {
	var a struct {
		Sync struct {
			Checkpoint optInt `json:"checkpoint_height"`
		} `json:"sync"`
	}
	if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d", id), &a); err != nil {
		return 0, err
	}
	return a.Sync.Checkpoint.req(fmt.Sprintf("계정 %d의 sync.checkpoint_height", id))
}

// c1c3는 C1~C3를 모두 돌려 어긋난 것을 bad로 모은다. W는 부른 쪽이 먼저 한다.
func c1c3(e *Env, ids []int) []string {
	var bad []string
	if err := e.CheckUTXOs(ids); err != nil {
		bad = append(bad, err.Error())
	}
	if err := e.CheckBalance(ids); err != nil {
		bad = append(bad, err.Error())
	}
	if err := e.CheckTransactions("INCR", ids); err != nil {
		bad = append(bad, err.Error())
	}
	return bad
}

// ---- AT-INCR-01 ----

func atIncr01(e *Env) Result {
	_, ids, err := accountIDList(e)
	if err != nil {
		return Fail("%v", err)
	}
	a1 := int64(ids[A1])
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	addr, err := p.Addr(e.CLI, A1, ChainExternal, 7)
	if err != nil {
		return Fail("A1 입금 주소 7번: %v", err)
	}
	// 보내기 직전: c와 실행 목록 스냅샷(t).
	c, err := e.checkpointOf(a1)
	if err != nil {
		return Fail("%v", err)
	}
	snap, err := takeSnapshot(e)
	if err != nil {
		return Fail("%v", err)
	}
	if _, err := MinerSendToAddress(e.CLI, addr, 5_000_000); err != nil {
		return Fail("채굴 지갑에서 A1 입금 주소 7번으로 보내기: %v", err)
	}
	if err := GenerateBlocks(e.CLI, 1); err != nil {
		return Fail("블록 만들기: %v", err)
	}
	if err := clearMempoolChecked(e); err != nil {
		return Fail("%v", err)
	}
	if err := e.WaitSync(ids); err != nil {
		return Fail("W: %v", err)
	}
	bad := c1c3(e, ids)
	all, err := getAllRuns(e)
	if err != nil {
		bad = append(bad, err.Error())
		return failIf(bad)
	}
	after := filterRuns(runsOf(all, a1), snap.endedAfter)
	if err := checkIncremental(after, c); err != nil {
		bad = append(bad, fmt.Sprintf("A1(계정 %d): %v", a1, err))
	}
	return failIf(bad)
}

// ---- AT-INCR-02 ----

type txRef struct {
	Account int
	Height  *int64
}

// txRefs는 세 계정의 거래 객체 가운데 txid인 것을 모은다.
func txRefs(e *Env, ids []int, txid string) ([]txRef, error) {
	var out []txRef
	for _, id := range ids {
		var res struct {
			Txs []appTx `json:"transactions"`
		}
		if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d/transactions", id), &res); err != nil {
			return nil, err
		}
		for _, t := range res.Txs {
			if t.Txid != txid {
				continue
			}
			h, err := t.BlockH.nullable("block_height")
			if err != nil {
				return nil, fmt.Errorf("계정 %d의 거래 %s: %v", id, txid, err)
			}
			out = append(out, txRef{id, h})
		}
	}
	return out, nil
}

// judgeTxAt는 txid가 적어도 한 계정의 거래 객체로 있고 그 모든 객체의 block_height가 height인지 본다.
func judgeTxAt(refs []txRef, height int64) error {
	if len(refs) == 0 {
		return fmt.Errorf("어느 계정의 거래 객체에도 없다, 높이 %d를 기대함", height)
	}
	for _, r := range refs {
		if r.Height == nil {
			return fmt.Errorf("계정 %d의 거래 객체 block_height가 null이다, %d를 기대함", r.Account, height)
		}
		if *r.Height != height {
			return fmt.Errorf("계정 %d의 거래 객체 block_height가 %d, %d를 기대함", r.Account, *r.Height, height)
		}
	}
	return nil
}

// judgeNotConfirmed는 txid가 block_height가 null이 아닌 거래 객체로 어느 계정에도 없는지 본다.
func judgeNotConfirmed(refs []txRef) error {
	for _, r := range refs {
		if r.Height != nil {
			return fmt.Errorf("계정 %d의 거래 객체 block_height가 %d다, 확정 행이 없어야 한다", r.Account, *r.Height)
		}
	}
	return nil
}

// hasRollback은 실행들 가운데 reorg_rollback_to가 null이 아니고 max 이하인 것이 있는지다.
func hasRollback(runs []runFull, max int64) bool {
	for _, r := range runs {
		if r.RollbackTo != nil && *r.RollbackTo <= max {
			return true
		}
	}
	return false
}

// blockOf는 getblock <hash> 1에서 높이와 거래 ID 목록을 읽는다.
func blockOf(e *Env, hash string) (int64, []string, error) {
	var g struct {
		Height int64    `json:"height"`
		Tx     []string `json:"tx"`
	}
	if err := e.CLI.JSON(CallOpts{}, &g, "getblock", hash, "1"); err != nil {
		return 0, nil, err
	}
	return g.Height, g.Tx, nil
}

func containsStr(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func atIncr02(e *Env) Result {
	_, ids, err := accountIDList(e)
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
	// 거래 T: 7.2절의 UTXO 지정 규칙(PickA1Utxo + SignerSend).
	txid, _, err := p.SignerSend(e.CLI, minerAddr, 5_000_000, nil)
	if err != nil {
		return Fail("시험용 서명 지갑에서 채굴 지갑으로 보내기: %v", err)
	}
	// 블록 B에 넣는다.
	hashes, err := GenerateBlockHashes(e.CLI, 1)
	if err != nil || len(hashes) != 1 {
		return Fail("블록 만들기: %v", err)
	}
	blockB := hashes[0]
	h, txs, err := blockOf(e, blockB)
	if err != nil {
		return Fail("블록 B 읽기: %v", err)
	}
	if !containsStr(txs, txid) {
		return Fail("거래 %s가 블록 B(높이 %d)에 들지 않았다", txid, h)
	}
	if err := e.WaitSync(ids); err != nil {
		return Fail("첫 W: %v", err)
	}
	var bad []string
	refs, err := txRefs(e, ids, txid)
	if err != nil {
		return Fail("%v", err)
	}
	if err := judgeTxAt(refs, h); err != nil {
		bad = append(bad, fmt.Sprintf("첫 W 뒤 거래 %s: %v", txid, err))
	}

	// invalidateblock B 직전 스냅샷. 되돌리기 실행은 이 뒤에 끝난 실행에서 찾는다.
	snap, err := takeSnapshot(e)
	if err != nil {
		return Fail("%v", err)
	}
	if _, err := e.CLI.Call("invalidateblock", blockB); err != nil {
		return Fail("invalidateblock B: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := e.CLI.Call("generateblock", minerAddr, "[]"); err != nil {
			return Fail("generateblock %d번째: %v", i+1, err)
		}
	}
	if _, err := e.CLI.Call("getmempoolentry", txid); err != nil {
		return Fail("거래 %s가 invalidateblock 뒤 멤풀에 없다(7.5절: generateblock 빈 배열은 T를 멤풀에 남긴다)", txid)
	}
	if err := e.WaitSync(ids); err != nil {
		return Fail("둘째 W: %v", err)
	}
	refs, err = txRefs(e, ids, txid)
	if err != nil {
		return Fail("%v", err)
	}
	if err := judgeNotConfirmed(refs); err != nil {
		bad = append(bad, fmt.Sprintf("둘째 W 뒤 거래 %s: %v", txid, err))
	}
	all, err := getAllRuns(e)
	if err != nil {
		return Fail("%v", err)
	}
	for i, id := range ids {
		after := filterRuns(runsOf(all, int64(id)), snap.endedAfter)
		if !hasRollback(after, h-1) {
			bad = append(bad, fmt.Sprintf("A%d(계정 %d): invalidateblock 뒤에 끝난 실행 %d개 가운데 reorg_rollback_to가 null이 아니고 %d 이하인 것이 없다", i+1, id, len(after), h-1))
		}
	}

	// 마지막: 블록 하나를 만들어 T를 새 높이에 넣는다.
	hashes, err = GenerateBlockHashes(e.CLI, 1)
	if err != nil || len(hashes) != 1 {
		return Fail("마지막 블록 만들기: %v", err)
	}
	newH, txs, err := blockOf(e, hashes[0])
	if err != nil {
		return Fail("마지막 블록 읽기: %v", err)
	}
	if !containsStr(txs, txid) {
		bad = append(bad, fmt.Sprintf("거래 %s가 마지막 블록(높이 %d)에 들지 않았다", txid, newH))
	}
	if err := clearMempoolChecked(e); err != nil {
		return Fail("%v", err)
	}
	if err := e.WaitSync(ids); err != nil {
		bad = append(bad, fmt.Sprintf("셋째 W: %v", err))
		return failIf(bad)
	}
	refs, err = txRefs(e, ids, txid)
	if err != nil {
		bad = append(bad, err.Error())
		return failIf(bad)
	}
	if err := judgeTxAt(refs, newH); err != nil {
		bad = append(bad, fmt.Sprintf("셋째 W 뒤 거래 %s: %v", txid, err))
	}
	bad = append(bad, c1c3(e, ids)...)
	return failIf(bad)
}

// ---- AT-INCR-03 ----

// manualRuns는 기준 뒤에 시작했고 trigger가 manual인 한 계정의 실행이다.
func manualRuns(runs []runFull, snap snapshot, account int64) []runFull {
	return filterRuns(runsOf(runs, account), func(r runFull) bool { return snap.startedAfter(r) && r.Trigger == "manual" })
}

func atIncr03(e *Env) Result {
	ids64, _, err := accountIDList(e)
	if err != nil {
		return Fail("%v", err)
	}
	snap, err := takeSnapshot(e)
	if err != nil {
		return Fail("%v", err)
	}
	var bad []string
	for i, id := range ids64 {
		r, err := postAccountSync(e, id)
		if err != nil {
			return Fail("%v", err)
		}
		if _, err := syncNotice(r); err != nil {
			bad = append(bad, fmt.Sprintf("A%d(계정 %d) 동기화 요청: %v", i+1, id, err))
		}
	}
	// 기다린다: 세 계정의 manual 실행이 모두 끝나고 상태가 비어 있을 때까지 0.2초마다 본다.
	deadline := time.Now().Add(e.Cfg.Timeout)
	shapeBad := map[string]bool{}
	var concurrent []string // 같은 순간에 끝나지 않은 실행이 둘 이상이던 때(시각 정밀도와 무관한 겹침 판정)
	last := "아직 확인하지 않음"
	var all []runFull
	for {
		st, serr := getStatusRaw(e)
		runs, rerr := getAllRuns(e)
		switch {
		case serr != nil:
			last = "상태 확인 오류: " + serr.Error()
		case rerr != nil:
			last = "실행 목록 확인 오류: " + rerr.Error()
		default:
			if st.ShapeErr != nil && len(shapeBad) < 3 {
				shapeBad[st.ShapeErr.Error()] = true
			}
			all = runs
			if open := openRuns(runs, snap); len(open) >= 2 && len(concurrent) < 3 {
				concurrent = append(concurrent, describeOpen(open, time.Now()))
			}
			done := st.idle()
			var parts []string
			for i, id := range ids64 {
				fin := false
				for _, r := range manualRuns(runs, snap, id) {
					if r.Finished != nil {
						fin = true
					}
				}
				parts = append(parts, fmt.Sprintf("A%d manual 실행 끝남=%v", i+1, fin))
				if !fin {
					done = false
				}
			}
			last = strings.Join(parts, ", ")
			if done {
				goto waited
			}
		}
		if time.Now().After(deadline) {
			return Fail("동기화 요청 뒤 실행이 %s 안에 끝나지 않았다. 마지막 상태: %s", e.Cfg.Timeout, last)
		}
		time.Sleep(syncPollEvery)
	}
waited:
	for _, msg := range concurrent {
		bad = append(bad, msg)
	}
	for msg := range shapeBad {
		bad = append(bad, "/api/sync/status: "+msg)
	}
	for i, id := range ids64 {
		if n := len(manualRuns(all, snap, id)); n != 1 {
			bad = append(bad, fmt.Sprintf("A%d(계정 %d): 요청 뒤에 시작해 trigger가 manual인 실행이 %d개, 1개를 기대함", i+1, id, n))
		}
	}
	// 겹침: 요청 뒤에 시작한 모든 실행과 기준 때 돌던 실행.
	set := filterRuns(all, snap.endedAfter)
	bad = append(bad, overlapPairs(set)...)
	return failIf(bad)
}

// ---- AT-INCR-04 ----

const alreadyNoticeText = "이미 대기 중이거나 동기화 중"

func atIncr04(e *Env) Result {
	_, _, err := accountIDList(e)
	if err != nil {
		return Fail("%v", err)
	}
	a1, oldA3 := e.AccountIDs[A1], e.AccountIDs[A3]
	// 확인과 POST 사이에 다른 요청을 끼우지 않도록 스냅샷은 A3을 지우기 전에 찍는다.
	snap, err := takeSnapshot(e)
	if err != nil {
		return Fail("%v", err)
	}
	if err := deleteAccountByID(e, oldA3); err != nil {
		return Fail("%v", err)
	}
	e.AccountIDs[A3] = 0
	newA3, err := registerAccount(e, A3)
	if err != nil {
		return Fail("A3 다시 등록: %v", err)
	}
	if err := waitRunning(e, newA3); err != nil {
		return Fail("%v", err)
	}
	// 확인 직후 A1에 0.1초 간격으로 세 번, 곧바로 상태를 한 번 본다.
	var resp [3]*Response
	for i := 0; i < 3; i++ {
		if i > 0 {
			time.Sleep(100 * time.Millisecond)
		}
		r, err := postAccountSync(e, a1)
		if err != nil {
			return Fail("%d번째 요청: %v", i+1, err)
		}
		resp[i] = r
	}
	st, stErr := getSyncStatus(e)

	var bad []string
	for i, r := range resp {
		notice, err := syncNotice(r)
		if err != nil {
			bad = append(bad, fmt.Sprintf("%d번째 응답: %v", i+1, err))
			continue
		}
		if i > 0 && notice != "already" {
			bad = append(bad, fmt.Sprintf("%d번째 응답의 Location이 /sync?notice=%s, /sync?notice=already를 기대함", i+1, notice))
		}
	}
	if stErr != nil {
		bad = append(bad, fmt.Sprintf("곧바로 본 /api/sync/status: %v", stErr))
	} else {
		if st.RunningID == nil || *st.RunningID != newA3 {
			bad = append(bad, fmt.Sprintf("곧바로 본 상태에서 running.account_id가 새 A3(%d)가 아니다(%s)", newA3, st.describe()))
		}
		n := 0
		for _, q := range st.Queue {
			if q == a1 {
				n++
			}
		}
		if n != 1 {
			bad = append(bad, fmt.Sprintf("곧바로 본 상태에서 queue에 A1(%d)이 %d번 있다, 한 번을 기대함(%s)", a1, n, st.describe()))
		}
	}
	// 그다음 running이 null이고 queue가 빌 때까지 0.2초마다.
	deadline := time.Now().Add(e.Cfg.Timeout)
	last := "아직 확인하지 않음"
	for {
		v, err := getSyncStatus(e)
		if err != nil {
			last = "확인 오류: " + err.Error()
		} else {
			last = v.describe()
			if v.RunningID == nil && len(v.Queue) == 0 {
				break
			}
		}
		if time.Now().After(deadline) {
			bad = append(bad, fmt.Sprintf("running이 null이고 queue가 빌 때까지 %s 안에 기다리지 못했다. 마지막 상태: %s", e.Cfg.Timeout, last))
			break
		}
		time.Sleep(syncPollEvery)
	}
	// 첫 요청 뒤에 시작했고 trigger가 manual인 A1 실행이 하나.
	all, err := getAllRuns(e)
	if err != nil {
		bad = append(bad, err.Error())
	} else if n := len(manualRuns(all, snap, a1)); n != 1 {
		bad = append(bad, fmt.Sprintf("A1(계정 %d)의 실행 가운데 첫 요청 뒤에 시작했고 trigger가 manual인 것이 %d개, 1개를 기대함", a1, n))
	}
	// GET /sync?notice=already.
	r, err := e.HTTP.Get("/sync?notice=already")
	if err != nil {
		bad = append(bad, fmt.Sprintf("GET /sync?notice=already: %s", describeNetErr(err)))
	} else {
		if r.Status != 200 {
			bad = append(bad, fmt.Sprintf("GET /sync?notice=already 상태 %d, 200을 기대함", r.Status))
		}
		body := r.Text()
		if !strings.Contains(body, alreadyNoticeText) && !strings.Contains(html.UnescapeString(body), alreadyNoticeText) {
			bad = append(bad, fmt.Sprintf("GET /sync?notice=already 본문에 «%s» 문구가 없다", alreadyNoticeText))
		}
	}
	return failIf(bad)
}

// ---- AT-INCR-05 ----

// syncIntervalSec는 /api/status의 config.sync_interval_sec를 엄격하게 읽는다(정수 필수, 1 이상).
func syncIntervalSec(e *Env) (int64, error) {
	var st struct {
		Config *struct {
			Interval optInt `json:"sync_interval_sec"`
		} `json:"config"`
	}
	if err := e.HTTP.GetJSON("/api/status", &st); err != nil {
		return 0, err
	}
	if st.Config == nil {
		return 0, fmt.Errorf("/api/status에 config 객체가 없다")
	}
	v, err := st.Config.Interval.req("config.sync_interval_sec")
	if err != nil {
		return 0, err
	}
	if v < 1 {
		return 0, fmt.Errorf("config.sync_interval_sec가 %d, 1 이상의 정수를 기대함", v)
	}
	return v, nil
}

// accountCheckpoints는 /api/accounts의 모든 계정의 sync.checkpoint_height를 읽는다.
func accountCheckpoints(e *Env) (map[int64]int64, []int64, error) {
	var res struct {
		Accounts *[]struct {
			ID   optInt `json:"id"`
			Sync struct {
				Checkpoint optInt `json:"checkpoint_height"`
			} `json:"sync"`
		} `json:"accounts"`
	}
	if err := e.HTTP.GetJSON("/api/accounts", &res); err != nil {
		return nil, nil, err
	}
	if res.Accounts == nil {
		return nil, nil, fmt.Errorf("/api/accounts: accounts 필드가 없거나 null이다")
	}
	m := map[int64]int64{}
	var order []int64
	for _, a := range *res.Accounts {
		id, err := a.ID.req("id")
		if err != nil {
			return nil, nil, err
		}
		cp, err := a.Sync.Checkpoint.req(fmt.Sprintf("계정 %d의 sync.checkpoint_height", id))
		if err != nil {
			return nil, nil, err
		}
		m[id] = cp
		order = append(order, id)
	}
	return m, order, nil
}

// judgeAutoRuns는 AT-INCR-05의 trigger 판정이다.
//   - 기준 뒤에 시작한 실행에 auto가 아닌 trigger가 있으면 실패다(아무 요청도 보내지 않았다).
//   - 계정마다 «checkpoint를 올린 실행» 후보는 기준 뒤에 끝난 실행(기준 뒤에 생겼거나 그때 돌던) 가운데
//     finished_at이 null이거나 end_height가 newH인 것이다. checkpoint는 묶음 저장 때 오르고 finished_at과
//     end_height는 6.5.3절 11단계에서 적히므로, 실행이 아직 돌고 있을 수 있다. trigger는 시작할 때 정해진다.
//     후보가 하나 이상 있어야 하고 trigger가 모두 auto여야 한다.
func judgeAutoRuns(runs []runFull, snap snapshot, accounts []int64, newH int64) []string {
	var bad []string
	for _, r := range runs {
		if snap.startedAfter(r) && r.Trigger != "auto" {
			bad = append(bad, fmt.Sprintf("블록을 만든 뒤 생긴 실행 %d(계정 %d)의 trigger가 %q, auto를 기대함(아무 요청도 보내지 않았다)", r.ID, r.AccountID, r.Trigger))
		}
	}
	for _, id := range accounts {
		n := 0
		for _, r := range runsOf(runs, id) {
			if !snap.endedAfter(r) {
				continue
			}
			if r.Finished != nil && (r.EndHeight == nil || *r.EndHeight != newH) {
				continue
			}
			n++
			if r.Trigger != "auto" {
				bad = append(bad, fmt.Sprintf("계정 %d의 checkpoint를 %d로 올린 실행 %d의 trigger가 %q, auto를 기대함", id, newH, r.ID, r.Trigger))
			}
		}
		if n == 0 {
			bad = append(bad, fmt.Sprintf("계정 %d: 블록을 만든 뒤 생겼거나 그때 돌던 실행 가운데 아직 도는 것이나 end_height가 %d인 것이 없다", id, newH))
		}
	}
	return bad
}

func atIncr05(e *Env) Result {
	if _, _, err := accountIDList(e); err != nil {
		return Fail("%v", err)
	}
	interval, err := syncIntervalSec(e)
	if err != nil {
		return Fail("%v", err)
	}
	snap, err := takeSnapshot(e)
	if err != nil {
		return Fail("%v", err)
	}
	// 블록을 만든 때부터 센다. 명령을 부르기 전 시각을 써서 기한이 느슨해지지 않게 한다.
	madeAt := time.Now()
	if err := GenerateBlocks(e.CLI, 1); err != nil {
		return Fail("블록 만들기: %v", err)
	}
	newH, err := e.blockCount()
	if err != nil {
		return Fail("getblockcount: %v", err)
	}
	limit := time.Duration(interval)*time.Second + 30*time.Second
	deadline := madeAt.Add(limit)
	last := "아직 확인하지 않음"
	var accounts []int64
	for {
		cps, order, err := accountCheckpoints(e)
		if err != nil {
			last = "확인 오류: " + err.Error()
		} else {
			ok := len(order) > 0
			var parts []string
			for _, id := range order {
				parts = append(parts, fmt.Sprintf("계정 %d=%d", id, cps[id]))
				if cps[id] != newH {
					ok = false
				}
			}
			last = "checkpoint_height " + strings.Join(parts, ", ")
			if ok {
				accounts = order
				break
			}
		}
		if time.Now().After(deadline) {
			return Fail("블록을 만든 뒤 %s(sync_interval_sec %d + 30초) 안에 모든 계정의 checkpoint_height가 새 높이 %d가 되지 않았다. 마지막 상태: %s", limit, interval, newH, last)
		}
		time.Sleep(syncPollEvery)
	}
	all, err := getAllRuns(e)
	if err != nil {
		return Fail("%v", err)
	}
	return failIf(judgeAutoRuns(all, snap, accounts, newH))
}
