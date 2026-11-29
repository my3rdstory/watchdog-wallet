package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 7.5절 RESUME 표: 진행 상황, 취소, 이어받기.
//
// 출력 규칙(at_sync.go와 같다): 실패 문구에는 상태 코드, 계정 ID, 실행 ID, 높이, 숫자만 쓴다.
// 응답 본문 전체, RPC 비밀번호, regtest.env 내용은 붙이지 않는다. 개인 키가 나오는 호출은 하지 않는다.
//
// PRD가 정하지 않아 고른 것:
//   - 표에 시간이 없는 기다림의 상한은 -timeout이다. AT-RESUME-02의 10초는 취소 POST를 보내기 직전부터 잰다.
//   - 체크포인트가 9 이상이 된 표본에서 새 A3의 실행을 가리킬 수 없으면(running이 새 A3이 아니고 runs에도
//     끝나지 않은 새 A3 실행이 없다) 취소/종료를 하지 않고 다음 표본을 본다.
//   - 첫 동기화가 끝난 뒤(first_sync_done)에도 그런 표본을 못 잡았으면 실패로 둔다.

func init() {
	register(Test{"AT-RESUME-01", "RESUME", "A3을 지우고 다시 등록해 첫 동기화를 처음부터 돌리며 끝날 때까지 0.2초마다 /api/sync/status를 본다", atResume01})
	register(Test{"AT-RESUME-02", "RESUME", "A3을 다시 지우고 등록한 뒤 새 A3 checkpoint_height가 9 이상이 되면 POST /accounts/{id}/sync/cancel, 그다음 POST /accounts/{id}/sync", atResume02})
	register(Test{"AT-RESUME-03", "RESUME", "A3을 다시 지우고 등록한 뒤 checkpoint_height가 9 이상이 되면 -kill-cmd, -start-cmd, /healthz 200 뒤 startup 실행을 기다린다", atResume03})
}

// ---- 상태와 실행 읽기 ----

type aResumeSample struct {
	At      time.Time
	Account int64
	RunID   int64
	Phase   string
	Cursor  *int64
	Percent *float64
}

type aResumeAccount struct {
	State      string
	Checkpoint *int64
	FirstDone  bool
}

type aResumeStatus struct {
	Running  *aResumeSample // running이 null이 아니면 그 표본(계정은 Account)
	RunningA *int64         // running.account_id (running이 null이면 nil)
	Account  *aResumeAccount
}

// getResumeStatus는 /api/sync/status에서 계정 id의 줄과, 새 id가 도는 중이면 그 표본을 읽는다.
func getResumeStatus(e *Env, id int64) (*aResumeStatus, error) {
	var st struct {
		Running  json.RawMessage `json:"running"`
		Accounts *[]struct {
			ID         optInt `json:"id"`
			State      string `json:"state"`
			Checkpoint optInt `json:"checkpoint_height"`
			FirstDone  *bool  `json:"first_sync_done"`
		} `json:"accounts"`
	}
	if err := e.HTTP.GetJSON("/api/sync/status", &st); err != nil {
		return nil, err
	}
	out := &aResumeStatus{}
	now := time.Now()
	rr := strings.TrimSpace(string(st.Running))
	if rr == "" {
		return nil, fmt.Errorf("running 필드가 없다")
	}
	if rr != "null" {
		var run struct {
			AccountID optInt      `json:"account_id"`
			RunID     optInt      `json:"run_id"`
			Phase     string      `json:"phase"`
			Cursor    optInt      `json:"cursor_height"`
			Percent   json.Number `json:"percent"`
		}
		if err := json.Unmarshal(st.Running, &run); err != nil {
			return nil, fmt.Errorf("running 해석 실패")
		}
		aid, err := run.AccountID.req("running.account_id")
		if err != nil {
			return nil, err
		}
		out.RunningA = &aid
		{
			s := &aResumeSample{At: now, Account: aid, Phase: run.Phase}
			if s.RunID, err = run.RunID.req("running.run_id"); err != nil {
				return nil, err
			}
			if s.Cursor, err = run.Cursor.nullable("running.cursor_height"); err != nil {
				return nil, err
			}
			if run.Percent != "" {
				f, err := strconv.ParseFloat(run.Percent.String(), 64)
				if err != nil {
					return nil, fmt.Errorf("running.percent가 숫자가 아니다")
				}
				s.Percent = &f
			}
			out.Running = s
		}
	}
	if st.Accounts == nil {
		return nil, fmt.Errorf("accounts가 없거나 null이다")
	}
	for _, a := range *st.Accounts {
		aid, err := a.ID.req("accounts[].id")
		if err != nil {
			return nil, err
		}
		if aid != id {
			continue
		}
		cp, err := a.Checkpoint.nullable("accounts[].checkpoint_height")
		if err != nil {
			return nil, err
		}
		acc := &aResumeAccount{State: a.State, Checkpoint: cp}
		if a.FirstDone != nil {
			acc.FirstDone = *a.FirstDone
		}
		out.Account = acc
	}
	return out, nil
}

type aResumeRun struct {
	ID          int64
	Trigger     string
	Finished    bool
	Result      string
	StartHeight *int64
	EndHeight   *int64
	Resumed     *int64
}

// getResumeRuns는 GET /api/sync/runs?account=id를 id가 작은 것부터 돌려준다.
func getResumeRuns(e *Env, id int64) ([]aResumeRun, error) {
	var res struct {
		Runs *[]struct {
			ID          optInt `json:"id"`
			Trigger     string `json:"trigger"`
			FinishedAt  optStr `json:"finished_at"`
			Result      optStr `json:"result"`
			StartHeight optInt `json:"start_height"`
			EndHeight   optInt `json:"end_height"`
			Resumed     optInt `json:"resumed"`
		} `json:"runs"`
	}
	path := fmt.Sprintf("/api/sync/runs?account=%d", id)
	if err := e.HTTP.GetJSON(path, &res); err != nil {
		return nil, err
	}
	if res.Runs == nil {
		return nil, fmt.Errorf("GET %s: runs 필드가 없거나 null이다", path)
	}
	var out []aResumeRun
	for _, r := range *res.Runs {
		var x aResumeRun
		var err error
		if x.ID, err = r.ID.req("id"); err != nil {
			return nil, err
		}
		x.Trigger = r.Trigger
		fin, err := r.FinishedAt.nullable("finished_at")
		if err != nil {
			return nil, fmt.Errorf("실행 %d: %v", x.ID, err)
		}
		x.Finished = fin != nil
		rs, err := r.Result.nullable("result")
		if err != nil {
			return nil, fmt.Errorf("실행 %d: %v", x.ID, err)
		}
		if rs != nil {
			x.Result = *rs
		}
		if x.StartHeight, err = r.StartHeight.nullable("start_height"); err != nil {
			return nil, fmt.Errorf("실행 %d: %v", x.ID, err)
		}
		if x.EndHeight, err = r.EndHeight.nullable("end_height"); err != nil {
			return nil, fmt.Errorf("실행 %d: %v", x.ID, err)
		}
		if x.Resumed, err = r.Resumed.nullable("resumed"); err != nil {
			return nil, fmt.Errorf("실행 %d: %v", x.ID, err)
		}
		out = append(out, x)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func findResumeRun(runs []aResumeRun, id int64) *aResumeRun {
	for i := range runs {
		if runs[i].ID == id {
			return &runs[i]
		}
	}
	return nil
}

func ptrStr(p *int64) string {
	if p == nil {
		return "null"
	}
	return strconv.FormatInt(*p, 10)
}

// ---- 공통 도우미 ----

// aResumeReplace는 A3을 지우고 다시 등록한다. 새 ID는 e.AccountIDs[A3]에 들어 있다.
func aResumeReplace(e *Env) (int64, error) {
	if e.AccountIDs[A1] <= 0 || e.AccountIDs[A2] <= 0 || e.AccountIDs[A3] <= 0 {
		return 0, fmt.Errorf("계정 ID가 없다(AT-ACCT-01, AT-ACCT-02, AT-ACCT-08이 먼저 통과해야 한다)")
	}
	old := e.AccountIDs[A3]
	if err := deleteAccountByID(e, old); err != nil {
		return 0, err
	}
	e.AccountIDs[A3] = 0
	id, err := registerAccount(e, A3)
	if err != nil {
		return 0, fmt.Errorf("A3 다시 등록: %v", err)
	}
	e.AccountIDs[A3] = id
	return id, nil
}

// aResumeWaitCheckpoint는 0.2초마다 /api/sync/status에서 새 A3의 checkpoint_height를 보다가 9 이상이 되고
// 그때 돌던 새 A3 실행을 가리킬 수 있으면 그 실행 ID를 돌려준다. 상한은 -timeout이다.
func aResumeWaitCheckpoint(e *Env, id int64) (int64, error) {
	deadline := time.Now().Add(e.Cfg.Timeout)
	last := "아직 확인하지 않음"
	for {
		v, err := getResumeStatus(e, id)
		if err != nil {
			last = "확인 오류: " + err.Error()
		} else if v.Account == nil {
			last = "accounts에 새 A3이 없다"
		} else {
			last = fmt.Sprintf("state=%s, checkpoint_height=%s, first_sync_done=%v", v.Account.State, ptrStr(v.Account.Checkpoint), v.Account.FirstDone)
			if v.Account.Checkpoint != nil && *v.Account.Checkpoint >= 9 {
				if v.Running != nil && v.Running.Account == id {
					return v.Running.RunID, nil
				}
				runs, err := getResumeRuns(e, id)
				if err != nil {
					last = "확인 오류: " + err.Error()
				} else {
					for _, r := range runs {
						if !r.Finished {
							return r.ID, nil
						}
					}
				}
			}
			if v.Account.FirstDone {
				return 0, fmt.Errorf("새 A3(계정 %d)의 첫 동기화가 끝날 때까지 checkpoint_height ≥ 9인 채로 도는 실행을 잡지 못했다(%s)", id, last)
			}
		}
		if time.Now().After(deadline) {
			return 0, fmt.Errorf("새 A3(계정 %d)의 checkpoint_height가 %s 안에 9 이상이 되지 않았다. 마지막 상태: %s", id, e.Cfg.Timeout, last)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// aResumeReconcile은 W 뒤에 C1~C3(RESUME 영역)을 돌려 어긋난 것을 모은다.
func aResumeReconcile(e *Env) []string {
	_, ids, err := accountIDList(e)
	if err != nil {
		return []string{err.Error()}
	}
	var bad []string
	// MEMPOOL 영역보다 앞선 테스트는 블록을 만들어 멤풀을 비운 뒤에만 대조한다(7.3절).
	if err := clearMempoolChecked(e); err != nil {
		bad = append(bad, err.Error())
	}
	if err := e.WaitSync(ids); err != nil {
		return append(bad, "W: "+err.Error())
	}
	if err := e.CheckUTXOs(ids); err != nil {
		bad = append(bad, err.Error())
	}
	if err := e.CheckBalance(ids); err != nil {
		bad = append(bad, err.Error())
	}
	if err := e.CheckTransactions("RESUME", ids); err != nil {
		bad = append(bad, err.Error())
	}
	return bad
}

// ---- AT-RESUME-01 ----

// judgeSamples는 AT-RESUME-01의 표본 판정이다. phase와 percent 범위는 계정을 가리지 않고 모든 표본에 건다.
// scan 동안 cursor_height와 percent가 줄지 않는지는 run_id별로 보고, 새 A3(id) 실행의 scan 표본이
// 둘 이상이어야 한다. scan 표본의 cursor_height나 percent가 null이면 실패다.
func judgeSamples(samples []aResumeSample, id int64) []string {
	if len(samples) == 0 {
		return []string{"새 A3이 running인 표본을 한 번도 보지 못했다"}
	}
	var bad []string
	type scanPrev struct {
		cursor  int64
		percent float64
	}
	prev := map[int64]scanPrev{}
	newScan := map[int64]int{} // 새 A3의 run_id별 유효한 scan 표본 수
	for i, s := range samples {
		switch s.Phase {
		case "scan", "backfill", "mempool", "fees":
		default:
			bad = append(bad, fmt.Sprintf("표본 %d(계정 %d, 실행 %d): phase가 %q, scan, backfill, mempool, fees 가운데 하나를 기대함", i+1, s.Account, s.RunID, s.Phase))
		}
		if s.Percent == nil {
			bad = append(bad, fmt.Sprintf("표본 %d(계정 %d, 실행 %d): percent가 없다", i+1, s.Account, s.RunID))
		} else if *s.Percent < 0 || *s.Percent > 100 {
			bad = append(bad, fmt.Sprintf("표본 %d(계정 %d, 실행 %d): percent가 %v, 0 이상 100 이하를 기대함", i+1, s.Account, s.RunID, *s.Percent))
		}
		if s.Phase != "scan" {
			continue
		}
		if s.Cursor == nil || s.Percent == nil {
			bad = append(bad, fmt.Sprintf("표본 %d(계정 %d, 실행 %d): scan 중 cursor_height 또는 percent가 null이다", i+1, s.Account, s.RunID))
			continue
		}
		if s.Account == id {
			newScan[s.RunID]++
		}
		if p, ok := prev[s.RunID]; ok {
			if *s.Cursor < p.cursor {
				bad = append(bad, fmt.Sprintf("실행 %d: scan 중 cursor_height가 %d에서 %d로 줄었다", s.RunID, p.cursor, *s.Cursor))
			}
			if *s.Percent < p.percent {
				bad = append(bad, fmt.Sprintf("실행 %d: scan 중 percent가 %v에서 %v로 줄었다", s.RunID, p.percent, *s.Percent))
			}
		}
		prev[s.RunID] = scanPrev{*s.Cursor, *s.Percent}
	}
	enough := false
	for _, n := range newScan {
		if n >= 2 {
			enough = true
		}
	}
	if !enough {
		bad = append(bad, fmt.Sprintf("새 A3(계정 %d)의 한 실행에서 scan 표본이 둘 이상인 것이 없다(실행 수 %d)", id, len(newScan)))
	}
	return bad
}

func atResume01(e *Env) Result {
	id, err := aResumeReplace(e)
	if err != nil {
		return Fail("%v", err)
	}
	var samples []aResumeSample
	deadline := time.Now().Add(e.Cfg.Timeout)
	last := "아직 확인하지 않음"
	for {
		v, err := getResumeStatus(e, id)
		if err != nil {
			last = "확인 오류: " + err.Error()
		} else {
			if v.Running != nil {
				samples = append(samples, *v.Running)
			}
			if v.Account != nil {
				last = fmt.Sprintf("state=%s, first_sync_done=%v", v.Account.State, v.Account.FirstDone)
				if v.Account.FirstDone && v.Account.State == "error" {
					return Fail("새 A3(계정 %d)의 첫 동기화가 error로 끝났다", id)
				}
				if v.Account.FirstDone {
					done := v.Account.State == "idle"
					if !done {
						if runs, err := getResumeRuns(e, id); err == nil {
							for _, r := range runs {
								if r.Finished && r.Result == "ok" {
									done = true
								}
							}
						}
					}
					if done {
						break
					}
				}
			}
		}
		if time.Now().After(deadline) {
			return Fail("새 A3(계정 %d)의 첫 동기화가 %s 안에 끝나지 않았다. 마지막 상태: %s", id, e.Cfg.Timeout, last)
		}
		time.Sleep(200 * time.Millisecond)
	}
	bad := judgeSamples(samples, id)
	bad = append(bad, aResumeReconcile(e)...)
	return failIf(bad)
}

// ---- AT-RESUME-02 ----

func postAccountCancel(e *Env, id int64) (*Response, error) {
	origin, err := originOf(e.Cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("-url에서 출처를 계산하지 못했다")
	}
	r, err := e.HTTP.PostFormWith(fmt.Sprintf("/accounts/%d/sync/cancel", id), map[string][]string{}, map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"})
	if err != nil {
		return nil, fmt.Errorf("계정 %d 취소 요청 실패: %s", id, describeNetErr(err))
	}
	return r, nil
}

func atResume02(e *Env) Result {
	id, err := aResumeReplace(e)
	if err != nil {
		return Fail("%v", err)
	}
	runID, err := aResumeWaitCheckpoint(e, id)
	if err != nil {
		return Fail("%v", err)
	}
	cancelAt := time.Now()
	r, err := postAccountCancel(e, id)
	if err != nil {
		return Fail("%v", err)
	}
	// 응답 상태는 판정하지 않고 실패 문구의 원인 단서로만 붙인다.
	cancelNote := fmt.Sprintf(" (취소 응답 상태 %d)", r.Status)
	var bad []string
	deadline := cancelAt.Add(10 * time.Second)
	var kept *int64
	finished := false
	last := "아직 확인하지 않음"
	for {
		t0 := time.Now() // 이 관찰을 보내기 직전 시각
		if t0.After(deadline) {
			break
		}
		runs, err := getResumeRuns(e, id)
		if err != nil {
			last = "확인 오류: " + err.Error()
		} else if run := findResumeRun(runs, runID); run == nil {
			last = fmt.Sprintf("실행 %d가 목록에 없다", runID)
		} else if run.Finished {
			// 마감(취소 POST 뒤 10초) 이하에서 보낸 관찰이므로 10초 안에 끝난 것이다.
			// 끝난 것을 본 직후의 같은 관찰에서 계정 상태와 체크포인트를 읽는다.
			v, serr := getResumeStatus(e, id)
			finished = true
			if run.Result != "cancelled" {
				bad = append(bad, fmt.Sprintf("실행 %d의 result가 %q, cancelled를 기대함%s", runID, run.Result, cancelNote))
			}
			if serr != nil {
				bad = append(bad, fmt.Sprintf("취소 뒤 /api/sync/status: %v", serr))
			} else if v.Account == nil {
				bad = append(bad, "취소 뒤 accounts에 새 A3이 없다")
			} else {
				if v.Account.State != "cancelled" {
					bad = append(bad, fmt.Sprintf("취소 뒤 계정 상태가 %q, cancelled를 기대함%s", v.Account.State, cancelNote))
				}
				if v.Account.Checkpoint == nil || *v.Account.Checkpoint < 9 {
					bad = append(bad, fmt.Sprintf("취소 뒤 checkpoint_height가 %s, 9 이상을 기대함", ptrStr(v.Account.Checkpoint)))
				} else {
					kept = v.Account.Checkpoint
				}
			}
			break
		} else {
			last = fmt.Sprintf("실행 %d가 아직 끝나지 않았다", runID)
		}
		// 마지막 관찰이 마감 직전(이하)에 놓이도록 잠잔다.
		rem := time.Until(deadline)
		if rem <= time.Millisecond {
			break
		}
		d := 200 * time.Millisecond
		if rem-time.Millisecond < d {
			d = rem - time.Millisecond
		}
		time.Sleep(d)
	}
	if !finished {
		bad = append(bad, fmt.Sprintf("취소 요청 뒤 10초 안에 실행 %d가 끝나지 않았다(%s)%s", runID, last, cancelNote))
	}
	// 그다음 POST /accounts/{id}/sync, 다음 실행(실행 runID 뒤에 시작한 첫 실행)을 기다린다.
	syncNote := ""
	sr, err := postAccountSync(e, id)
	if err != nil {
		bad = append(bad, err.Error())
	} else {
		syncNote = fmt.Sprintf(" (동기화 응답 상태 %d)", sr.Status)
	}
	var next *aResumeRun
	nd := time.Now().Add(e.Cfg.Timeout)
	for next == nil {
		runs, err := getResumeRuns(e, id)
		if err == nil {
			for i := range runs {
				if runs[i].ID > runID {
					next = &runs[i]
					break
				}
			}
		}
		if next != nil {
			break
		}
		if time.Now().After(nd) {
			bad = append(bad, fmt.Sprintf("실행 %d 뒤에 시작한 새 A3 실행이 %s 안에 나타나지 않았다%s", runID, e.Cfg.Timeout, syncNote))
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if next != nil {
		if kept != nil {
			if next.StartHeight == nil || *next.StartHeight != *kept+1 {
				bad = append(bad, fmt.Sprintf("다음 실행 %d의 start_height가 %s, 남은 체크포인트 + 1 = %d를 기대함%s", next.ID, ptrStr(next.StartHeight), *kept+1, syncNote))
			}
		}
		if next.Resumed == nil || *next.Resumed != 1 {
			bad = append(bad, fmt.Sprintf("다음 실행 %d의 resumed가 %s, 1을 기대함%s", next.ID, ptrStr(next.Resumed), syncNote))
		}
	}
	bad = append(bad, aResumeReconcile(e)...)
	return failIf(bad)
}

// ---- AT-RESUME-03 ----

// aResumeShell은 명령을 sh -c로 실행한다. 출력은 버린다(명령이 비밀을 찍더라도 시험 출력에 남지 않는다).
func aResumeShell(cmd string) error {
	return exec.Command("sh", "-c", cmd).Run()
}

func atResume03(e *Env) Result {
	if e.Cfg.KillCmd == "" {
		return Skip("-kill-cmd가 없다")
	}
	if e.Cfg.StartCmd == "" {
		return Skip("-start-cmd가 없다")
	}
	id, err := aResumeReplace(e)
	if err != nil {
		return Fail("%v", err)
	}
	killedID, err := aResumeWaitCheckpoint(e, id)
	if err != nil {
		return Fail("%v", err)
	}
	if err := aResumeShell(e.Cfg.KillCmd); err != nil {
		return Fail("-kill-cmd 실행 실패: %v", err)
	}
	if err := aResumeShell(e.Cfg.StartCmd); err != nil {
		return Fail("-start-cmd 실행 실패: %v", err)
	}
	// /healthz가 200이 될 때까지. 같은 세션 쿠키로 계속한다(다시 로그인하지 않는다).
	deadline := time.Now().Add(e.Cfg.Timeout)
	last := "아직 확인하지 않음"
	for {
		r, err := e.HTTP.Get("/healthz")
		if err != nil {
			last = "연결하지 못했다"
		} else if r.Status == http.StatusOK {
			break
		} else {
			last = fmt.Sprintf("응답 상태 %d", r.Status)
		}
		if time.Now().After(deadline) {
			return Fail("-start-cmd 뒤 /healthz가 %s 안에 200을 돌려주지 않았다(%s)", e.Cfg.Timeout, last)
		}
		time.Sleep(200 * time.Millisecond)
	}
	// trigger가 startup인 새 A3 실행이 나타날 때까지 GET만 한다.
	var startup *aResumeRun
	var killed *aResumeRun
	deadline = time.Now().Add(e.Cfg.Timeout)
	last = "아직 확인하지 않음"
	for {
		runs, err := getResumeRuns(e, id)
		if err != nil {
			last = "확인 오류: " + err.Error()
		} else {
			last = fmt.Sprintf("A3 실행 %d개", len(runs))
			killed = findResumeRun(runs, killedID)
			for i := range runs {
				if runs[i].ID > killedID && runs[i].Trigger == "startup" {
					startup = &runs[i]
					break
				}
			}
			if startup != nil {
				break
			}
		}
		if time.Now().After(deadline) {
			return Fail("강제 종료 뒤 trigger가 startup인 새 A3 실행이 %s 안에 나타나지 않았다(%s)", e.Cfg.Timeout, last)
		}
		time.Sleep(200 * time.Millisecond)
	}
	var bad []string
	var endH *int64
	if killed == nil {
		bad = append(bad, fmt.Sprintf("강제 종료된 실행 %d가 목록에 없다", killedID))
	} else {
		if killed.Result != "interrupted" {
			bad = append(bad, fmt.Sprintf("강제 종료된 실행 %d의 result가 %q, interrupted를 기대함", killedID, killed.Result))
		}
		if killed.EndHeight == nil || *killed.EndHeight < 9 {
			bad = append(bad, fmt.Sprintf("강제 종료된 실행 %d의 end_height가 %s, 9 이상을 기대함", killedID, ptrStr(killed.EndHeight)))
		} else {
			endH = killed.EndHeight
		}
	}
	if endH != nil && (startup.StartHeight == nil || *startup.StartHeight != *endH+1) {
		bad = append(bad, fmt.Sprintf("startup 실행 %d의 start_height가 %s, end_height + 1 = %d를 기대함", startup.ID, ptrStr(startup.StartHeight), *endH+1))
	}
	if startup.Resumed == nil || *startup.Resumed != 1 {
		bad = append(bad, fmt.Sprintf("startup 실행 %d의 resumed가 %s, 1을 기대함", startup.ID, ptrStr(startup.Resumed)))
	}
	bad = append(bad, aResumeReconcile(e)...)
	return failIf(bad)
}
