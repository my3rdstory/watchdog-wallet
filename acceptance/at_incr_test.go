package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func i64(v int64) *int64 { return &v }

func tm(sec int) time.Time {
	return time.Date(2026, 1, 1, 0, 0, sec, 0, time.UTC)
}

func tp(sec int) *time.Time { t := tm(sec); return &t }

func mkRun(id, acct int64, trig string, start, end *time.Time, sh, eh *int64, spans ...span) runFull {
	r := runFull{AccountID: acct, Finished: end, StartHeight: sh}
	if start != nil {
		r.Started = *start
	}
	r.ID = id
	r.Trigger = trig
	r.EndHeight = eh
	for _, s := range spans {
		from, to := s.From, s.To
		r.Passes = append(r.Passes, passItem{Kind: "scan", FromHeight: optInt{Set: true, V: from}, ToHeight: optInt{Set: true, V: to}})
	}
	return r
}

func TestCheckCoverFrom(t *testing.T) {
	cases := []struct {
		name     string
		spans    []span
		from, to int64
		ok       bool
	}{
		{"정상 한 항목", []span{{101, 103}}, 101, 103, true},
		{"정상 여러 항목(순서 뒤섞임)", []span{{103, 104}, {101, 102}}, 101, 104, true},
		{"한 높이", []span{{101, 101}}, 101, 101, true},
		{"c 이하를 다시 훑음", []span{{100, 103}}, 101, 103, false},
		{"빈틈", []span{{101, 101}, {103, 104}}, 101, 104, false},
		{"겹침", []span{{101, 103}, {103, 104}}, 101, 104, false},
		{"끝 부족", []span{{101, 102}}, 101, 103, false},
		{"끝 넘침", []span{{101, 105}}, 101, 103, false},
		{"항목 없음", nil, 101, 103, false},
		{"from이 to보다 큼", []span{{105, 101}}, 105, 101, false},
	}
	for _, c := range cases {
		err := checkCoverFrom(c.spans, c.from, c.to)
		if (err == nil) != c.ok {
			t.Errorf("%s: 오류 %v, 통과 %v를 기대함", c.name, err, c.ok)
		}
	}
	// from이 0이면 checkCover와 같다.
	if err := checkCoverFrom([]span{{0, 99}, {100, 250}}, 0, 250); err != nil {
		t.Errorf("from 0: %v", err)
	}
}

func TestCheckIncremental(t *testing.T) {
	good := []runFull{
		mkRun(5, 1, "auto", tp(1), tp(2), i64(101), i64(101), span{101, 101}),
		mkRun(6, 1, "manual", tp(3), tp(4), i64(102), i64(102), span{102, 102}),
	}
	if err := checkIncremental(good, 100); err != nil {
		t.Errorf("정상: %v", err)
	}
	// 끝난 실행들 뒤에 아직 도는 실행(finished_at, end_height가 null)이 있어도 통과한다.
	withOpen := append(append([]runFull(nil), good...), mkRun(7, 1, "auto", tp(5), nil, i64(103), nil))
	if err := checkIncremental(withOpen, 100); err != nil {
		t.Errorf("도는 실행이 하나 더 있는 경우: %v", err)
	}
	// 도는 실행만 있으면 끝난 실행이 없으므로 실패한다.
	if checkIncremental([]runFull{mkRun(7, 1, "auto", tp(5), nil, i64(101), nil)}, 100) == nil {
		t.Error("도는 실행만 있는데 통과시켰다")
	}
	// 한 실행이 전부
	if err := checkIncremental([]runFull{mkRun(5, 1, "auto", tp(1), tp(2), i64(101), i64(102), span{101, 102})}, 100); err != nil {
		t.Errorf("한 실행: %v", err)
	}
	// 첫 실행의 start_height가 c + 1이 아님
	bad := []runFull{mkRun(5, 1, "auto", tp(1), tp(2), i64(100), i64(101), span{100, 101})}
	if checkIncremental(bad, 100) == nil {
		t.Error("c 이하를 다시 훑는 첫 실행을 통과시켰다")
	}
	// 실행 사이 빈틈
	gap := []runFull{
		mkRun(5, 1, "auto", tp(1), tp(2), i64(101), i64(101), span{101, 101}),
		mkRun(6, 1, "auto", tp(3), tp(4), i64(103), i64(103), span{103, 103}),
	}
	if checkIncremental(gap, 100) == nil {
		t.Error("빈틈을 통과시켰다")
	}
	// 실행 사이 겹침
	over := []runFull{
		mkRun(5, 1, "auto", tp(1), tp(2), i64(101), i64(102), span{101, 102}),
		mkRun(6, 1, "auto", tp(3), tp(4), i64(102), i64(103), span{102, 103}),
	}
	if checkIncremental(over, 100) == nil {
		t.Error("겹침을 통과시켰다")
	}
	// 덮을 구간이 없음(scan 없음, end_height == c)은 실패
	empty := []runFull{mkRun(5, 1, "auto", tp(1), tp(2), i64(101), i64(100))}
	if checkIncremental(empty, 100) == nil {
		t.Error("end_height가 c인 실행을 통과시켰다")
	}
	// end_height는 커졌는데 scan 항목이 없음
	noScan := []runFull{mkRun(5, 1, "auto", tp(1), tp(2), i64(101), i64(101))}
	if checkIncremental(noScan, 100) == nil {
		t.Error("scan 항목 없는 실행을 통과시켰다")
	}
	if checkIncremental(nil, 100) == nil {
		t.Error("실행이 없는데 통과시켰다")
	}
	// id 순서가 아니라 id로 첫/마지막을 고른다
	shuffled := []runFull{good[1], good[0]}
	if err := checkIncremental(shuffled, 100); err != nil {
		t.Errorf("순서 뒤섞임: %v", err)
	}
	// 알 수 없는 kind
	weird := mkRun(5, 1, "auto", tp(1), tp(2), i64(101), i64(101), span{101, 101})
	weird.Passes = append(weird.Passes, passItem{Kind: "other"})
	if checkIncremental([]runFull{weird}, 100) == nil {
		t.Error("알 수 없는 kind를 통과시켰다")
	}
}

func TestSnapshotSelect(t *testing.T) {
	runs := []runFull{
		mkRun(3, 1, "auto", tp(1), tp(2), nil, nil),
		mkRun(4, 2, "auto", tp(2), nil, nil, nil), // 찍을 때 돌고 있음
	}
	s := makeSnapshot(runs)
	if s.MaxID != 4 || !s.Open[4] || s.Open[3] {
		t.Fatalf("스냅샷 %+v", s)
	}
	if s.startedAfter(runs[1]) || s.startedAfter(runs[0]) {
		t.Error("스냅샷에 있던 실행을 뒤에 시작한 것으로 봤다")
	}
	if !s.endedAfter(runs[1]) || s.endedAfter(runs[0]) {
		t.Error("돌던 실행은 뒤에 끝난 것, 끝나 있던 실행은 아니다")
	}
	next := mkRun(5, 1, "manual", tp(3), tp(4), nil, nil)
	if !s.startedAfter(next) || !s.endedAfter(next) {
		t.Error("새 실행은 뒤에 시작하고 뒤에 끝난 것이다")
	}
	if got := makeSnapshot(nil); got.MaxID != 0 || len(got.Open) != 0 {
		t.Errorf("빈 목록 %+v", got)
	}
}

func TestOverlapPairs(t *testing.T) {
	// 끝점이 같으면 겹침이 아니다.
	touch := []runFull{
		mkRun(1, 1, "manual", tp(10), tp(12), nil, nil),
		mkRun(2, 2, "manual", tp(12), tp(12), nil, nil),
		mkRun(3, 3, "manual", tp(12), tp(15), nil, nil),
	}
	if got := overlapPairs(touch); len(got) != 0 {
		t.Errorf("끝점이 같은 것을 겹침으로 봤다: %v", got)
	}
	// 진짜 겹침
	over := []runFull{
		mkRun(1, 1, "manual", tp(10), tp(13), nil, nil),
		mkRun(2, 2, "manual", tp(12), tp(15), nil, nil),
	}
	if got := overlapPairs(over); len(got) != 1 {
		t.Errorf("겹침 %v", got)
	}
	// 포함
	nested := []runFull{
		mkRun(1, 1, "manual", tp(10), tp(20), nil, nil),
		mkRun(2, 2, "manual", tp(12), tp(15), nil, nil),
	}
	if got := overlapPairs(nested); len(got) != 1 {
		t.Errorf("포함 %v", got)
	}
	// 끝나지 않은 실행 뒤에 시작한 실행은 겹친다.
	open := []runFull{
		mkRun(1, 1, "manual", tp(10), nil, nil, nil),
		mkRun(2, 2, "manual", tp(30), tp(31), nil, nil),
	}
	if got := overlapPairs(open); len(got) != 1 {
		t.Errorf("끝나지 않은 실행 %v", got)
	}
	// 같은 초 안의 짧은 실행이 큰 실행 안에 든 경우(id 순서로 잡는다).
	same := []runFull{
		mkRun(1, 1, "manual", tp(10), tp(11), nil, nil),
		mkRun(2, 2, "manual", tp(10), tp(10), nil, nil),
	}
	if got := overlapPairs(same); len(got) != 1 {
		t.Errorf("id 순서 겹침 %v", got)
	}
	// 정상 연속
	seq := []runFull{
		mkRun(2, 2, "manual", tp(12), tp(14), nil, nil),
		mkRun(1, 1, "manual", tp(10), tp(12), nil, nil),
	}
	if got := overlapPairs(seq); len(got) != 0 {
		t.Errorf("정상 연속 %v", got)
	}
}

func TestRunningShapeErr(t *testing.T) {
	ok := []string{`null`, ` null `, `{"account_id":1}`, `{}`}
	for _, s := range ok {
		if err := runningShapeErr(json.RawMessage(s)); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	bad := []string{``, `[]`, `[{"account_id":1},{"account_id":2}]`, `1`, `"x"`, `true`}
	for _, s := range bad {
		if runningShapeErr(json.RawMessage(s)) == nil {
			t.Errorf("%q를 통과시켰다", s)
		}
	}
}

func TestSyncNotice(t *testing.T) {
	mk := func(status int, loc string) *Response {
		r := &Response{Status: status, Header: map[string][]string{}}
		if loc != "" {
			r.Header["Location"] = []string{loc}
		}
		return r
	}
	for _, c := range []struct {
		status int
		loc    string
		want   string
		ok     bool
	}{
		{303, "/sync?notice=queued", "queued", true},
		{303, "/sync?notice=already", "already", true},
		{303, "/sync", "", false},
		{303, "/sync?notice=other", "", false},
		{302, "/sync?notice=queued", "", false},
		{200, "", "", false},
	} {
		got, err := syncNotice(mk(c.status, c.loc))
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("%d %q: %q, %v", c.status, c.loc, got, err)
		}
	}
}

func TestJudgeTx(t *testing.T) {
	if judgeTxAt(nil, 100) == nil {
		t.Error("거래 객체가 없는데 통과시켰다")
	}
	if err := judgeTxAt([]txRef{{1, i64(100)}, {2, i64(100)}}, 100); err != nil {
		t.Error(err)
	}
	if judgeTxAt([]txRef{{1, i64(100)}, {2, i64(101)}}, 100) == nil {
		t.Error("높이가 다른 객체를 통과시켰다")
	}
	if judgeTxAt([]txRef{{1, nil}}, 100) == nil {
		t.Error("미확인 객체를 통과시켰다")
	}
	if judgeNotConfirmed(nil) != nil || judgeNotConfirmed([]txRef{{1, nil}}) != nil {
		t.Error("없거나 미확인이면 통과여야 한다")
	}
	if judgeNotConfirmed([]txRef{{1, nil}, {2, i64(100)}}) == nil {
		t.Error("확정 행을 통과시켰다")
	}
}

func TestHasRollback(t *testing.T) {
	r := mkRun(1, 1, "auto", tp(1), tp(2), nil, nil)
	if hasRollback([]runFull{r}, 99) {
		t.Error("null을 롤백으로 봤다")
	}
	r.RollbackTo = i64(99)
	if !hasRollback([]runFull{r}, 99) {
		t.Error("99 <= 99")
	}
	if hasRollback([]runFull{r}, 98) {
		t.Error("99 > 98")
	}
	r.RollbackTo = i64(-1)
	if !hasRollback([]runFull{r}, 98) {
		t.Error("-1 <= 98")
	}
}

func TestJudgeAutoRuns(t *testing.T) {
	snap := makeSnapshot([]runFull{mkRun(10, 1, "manual", tp(1), tp(2), nil, nil)})
	accounts := []int64{1, 2}
	good := []runFull{
		mkRun(10, 1, "manual", tp(1), tp(2), nil, i64(50)),
		mkRun(11, 1, "auto", tp(10), tp(11), nil, i64(51)),
		mkRun(12, 2, "auto", tp(11), tp(12), nil, i64(51)),
	}
	if bad := judgeAutoRuns(good, snap, accounts, 51); len(bad) != 0 {
		t.Errorf("정상: %v", bad)
	}
	// 새 실행에 manual
	manual := append(append([]runFull(nil), good...), mkRun(13, 2, "manual", tp(13), tp(14), nil, i64(51)))
	if bad := judgeAutoRuns(manual, snap, accounts, 51); len(bad) < 2 {
		t.Errorf("manual을 놓쳤다: %v", bad)
	}
	// 한 계정은 새 높이에 이른 실행이 없다
	missing := good[:2]
	bad := judgeAutoRuns(missing, snap, accounts, 51)
	if len(bad) != 1 || !strings.Contains(bad[0], "계정 2") {
		t.Errorf("계정 2의 누락: %v", bad)
	}
	// 기준 때 돌던 실행이 새 높이에 올렸고 trigger가 auto면 통과
	open := makeSnapshot([]runFull{mkRun(10, 1, "auto", tp(1), nil, nil, nil)})
	run := []runFull{
		mkRun(10, 1, "auto", tp(1), tp(5), nil, i64(51)),
		mkRun(11, 2, "auto", tp(5), tp(6), nil, i64(51)),
	}
	if bad := judgeAutoRuns(run, open, accounts, 51); len(bad) != 0 {
		t.Errorf("돌던 실행: %v", bad)
	}
	// 돌던 실행이 새 높이에 올렸는데 manual이면 실패
	run[0].Trigger = "manual"
	if bad := judgeAutoRuns(run, open, accounts, 51); len(bad) == 0 {
		t.Error("돌던 manual 실행을 놓쳤다")
	}
	// 체크포인트를 올린 실행이 아직 돈다(finished_at null, trigger auto): 통과
	running := []runFull{
		mkRun(11, 1, "auto", tp(10), tp(11), nil, i64(51)),
		mkRun(12, 2, "auto", tp(11), nil, nil, nil),
	}
	if bad := judgeAutoRuns(running, snap, accounts, 51); len(bad) != 0 {
		t.Errorf("도는 auto 실행: %v", bad)
	}
	// 그 도는 실행의 trigger가 manual: 실패
	running[1].Trigger = "manual"
	if bad := judgeAutoRuns(running, snap, accounts, 51); len(bad) < 2 {
		t.Errorf("도는 manual 실행을 놓쳤다: %v", bad)
	}
	// 기준 전에 끝난 실행의 end_height는 세지 않는다
	old := []runFull{
		mkRun(10, 1, "auto", tp(1), tp(2), nil, i64(51)),
		mkRun(11, 2, "auto", tp(5), tp(6), nil, i64(51)),
	}
	if bad := judgeAutoRuns(old, snap, accounts, 51); len(bad) != 1 {
		t.Errorf("기준 전 실행: %v", bad)
	}
}

func TestDecodeRunFull(t *testing.T) {
	body := `{"id":7,"account_id":2,"trigger":"auto","started_at":"2026-01-01T00:00:01Z","finished_at":null,"result":null,"start_height":5,"end_height":null,"resumed":false,"reorg_rollback_to":null,"passes":[{"kind":"scan","from_height":5,"to_height":6}],"error":null}`
	var o runFullObj
	if err := json.Unmarshal([]byte(body), &o); err != nil {
		t.Fatal(err)
	}
	r, err := decodeRunFull(o)
	if err != nil {
		t.Fatal(err)
	}
	if r.ID != 7 || r.AccountID != 2 || r.Finished != nil || r.RollbackTo != nil || *r.StartHeight != 5 || len(r.Passes) != 1 {
		t.Errorf("%+v", r)
	}
	// 필드 빠짐은 오류
	for _, cut := range []string{`"reorg_rollback_to":null,`, `"start_height":5,`, `"account_id":2,`} {
		var o2 runFullObj
		if err := json.Unmarshal([]byte(strings.Replace(body, cut, "", 1)), &o2); err != nil {
			t.Fatal(err)
		}
		if _, err := decodeRunFull(o2); err == nil {
			t.Errorf("%s 없이 통과했다", cut)
		}
	}
}

func TestOpenRuns(t *testing.T) {
	snap := makeSnapshot([]runFull{
		mkRun(1, 1, "auto", tp(1), tp(2), nil, nil),
		mkRun(2, 2, "auto", tp(2), nil, nil, nil), // 기준 때 돌고 있었다
	})
	// 기준 전에 끝난 실행은 세지 않는다. 도는 실행 하나는 통과.
	one := []runFull{
		mkRun(1, 1, "auto", tp(1), tp(2), nil, nil),
		mkRun(2, 2, "auto", tp(2), tp(3), nil, nil),
		mkRun(3, 3, "manual", tp(3), nil, nil, nil),
	}
	if got := openRuns(one, snap); len(got) != 1 || got[0].ID != 3 {
		t.Errorf("하나: %v", got)
	}
	// 기준 때 돌던 실행과 새 실행이 함께 끝나지 않았다: 둘.
	two := []runFull{
		mkRun(2, 2, "auto", tp(2), nil, nil, nil),
		mkRun(3, 3, "manual", tp(3), nil, nil, nil),
	}
	got := openRuns(two, snap)
	if len(got) != 2 || !strings.Contains(describeOpen(got, tm(0)), "2개") {
		t.Errorf("둘: %v", got)
	}
	// 기준 전에 시작했고 이미 끝난 실행이 목록에 있어도 세지 않는다.
	if got := openRuns(one[:1], snap); len(got) != 0 {
		t.Errorf("끝난 옛 실행: %v", got)
	}
	// 기준 전에 시작했고 기준 때도 끝나 있던 실행이 (있을 수 없지만) 다시 null이어도 새 실행이 아니면 세지 않는다.
	old := []runFull{mkRun(1, 1, "auto", tp(1), nil, nil, nil), mkRun(3, 3, "manual", tp(3), nil, nil, nil)}
	if got := openRuns(old, snap); len(got) != 1 {
		t.Errorf("기준 전 실행: %v", got)
	}
}
