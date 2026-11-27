package syncer

import (
	"context"
	"sync"
	"testing"
)

func TestProgressScan(t *testing.T) {
	cases := []struct {
		name string
		r    Running
		want float64
	}{
		{"목표 모름", Running{HasCursor: true, CursorHeight: 50}, 0},
		{"아무것도 모름", Running{}, 0},
		{"40.2", Running{HasCursor: true, HasTarget: true, CursorHeight: 120, TargetHeight: 300}, 40.2},
		{"반올림", Running{HasCursor: true, HasTarget: true, CursorHeight: 0, TargetHeight: 2}, 33.3},
		{"체크포인트 없음", Running{HasCursor: true, HasTarget: true, CursorHeight: -1, TargetHeight: 300}, 0},
		{"끝", Running{HasCursor: true, HasTarget: true, CursorHeight: 300, TargetHeight: 300}, 100},
		{"넘침은 100", Running{HasCursor: true, HasTarget: true, CursorHeight: 400, TargetHeight: 300}, 100},
	}
	for _, c := range cases {
		p := c.r.Progress()
		if p.Phase != PhaseScan || p.Percent != c.want || p.Backfill != nil {
			t.Errorf("%s: %+v, 기대 scan %v", c.name, p, c.want)
		}
	}
}

func TestProgressBackfill(t *testing.T) {
	r := Running{HasCursor: true, HasTarget: true, CursorHeight: 120, TargetHeight: 300,
		InBackfill: true, BfCursor: 40, BfTarget: 120}
	p := r.Progress()
	if p.Phase != PhaseBackfill || p.Percent != 33.9 {
		t.Fatalf("%+v", p)
	}
	if p.Backfill == nil || *p.Backfill != (BackfillProgress{FromHeight: 0, CursorHeight: 40, TargetHeight: 120}) {
		t.Fatalf("backfill %+v", p.Backfill)
	}
	r.BfCursor = -1
	if p := r.Progress(); p.Percent != 0 {
		t.Fatalf("시작 전 %v", p.Percent)
	}
}

// 일꾼이 되짚기 묶음마다 진행을 Running에 싣는다. 되짚기가 끝나면 scan으로 돌아간다.
func TestWorkerReportsBackfillPhase(t *testing.T) {
	f := newFake(20)
	f.recv(3, 0, 995, "tx-1", 0, 1000)
	e := newEnv(t, f, 2)
	in := make(chan struct{}, 16)
	release := make(chan struct{})
	release2 := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	f.scanHook = func(ctx context.Context) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 4 || n == 5 { // 본 훑기 0~1, 2~3(창이 넓어짐), 되짚기 0~1, 되짚기 2~3, 그 뒤 본 훑기 4~5
			in <- struct{}{}
			if n == 4 {
				<-release
			} else {
				<-release2
			}
		}
	}
	w := New(e.o)
	w.Start(context.Background())
	defer w.Stop()
	w.Request(e.id, "manual")
	<-in
	r := w.Status().Running
	if r == nil {
		t.Fatal("running이 없다")
	}
	p := r.Progress()
	if p.Phase != PhaseBackfill || p.Backfill == nil || *p.Backfill != (BackfillProgress{0, 1, 3}) || p.Percent != 50 {
		t.Fatalf("되짚기 중 %+v %+v", p, p.Backfill)
	}
	if !r.HasCursor || r.CursorHeight != 3 {
		t.Fatalf("본 훑기 cursor는 그대로여야 한다: %+v", r)
	}
	close(release)
	<-in // 되짚기가 끝난 뒤의 본 훑기 묶음
	r = w.Status().Running
	if r == nil {
		t.Fatal("running이 없다")
	}
	if p := r.Progress(); p.Phase != PhaseScan || p.Backfill != nil || r.InBackfill {
		t.Fatalf("되짚기 뒤 본 훑기 %+v %+v", p, p.Backfill)
	}
	close(release2)
	waitFor(t, "end", func() bool { return w.Status().Running == nil && lastRunExists(e) })
}

// 실행 행이 아직 없는 계정은 running이 아니라 대기 줄 맨 앞의 queued로 보인다(Status, Snapshot, State가 같은 값).
func TestStatusBeforeRunRow(t *testing.T) {
	e := newEnv(t, newFake(3), 5)
	w := New(e.o)
	w.mu.Lock()
	w.running = &Running{AccountID: e.id, Trigger: "auto"}
	w.queue = []QueueItem{{AccountID: e.id + 100, Trigger: "manual"}}
	w.mu.Unlock()

	st := w.Status()
	if st.Running != nil || len(st.Queue) != 2 || st.Queue[0] != (QueueItem{AccountID: e.id, Trigger: "auto"}) || st.Queue[1].AccountID != e.id+100 {
		t.Fatalf("Status %+v", st)
	}
	st, states := w.Snapshot([]int64{e.id})
	if st.Running != nil || states[e.id] != "queued" || len(st.Queue) != 2 {
		t.Fatalf("Snapshot %+v %v", st, states)
	}
	if got := w.State(e.id); got != "queued" {
		t.Fatalf("State %s", got)
	}

	// run_id와 시작 체크포인트는 한 번에 정해진다.
	w.mu.Lock()
	w.running.RunID, w.running.HasRunID = 7, true
	w.running.CursorHeight, w.running.HasCursor = -1, true
	w.mu.Unlock()
	st, states = w.Snapshot([]int64{e.id})
	if st.Running == nil || !st.Running.HasRunID || !st.Running.HasCursor || len(st.Queue) != 1 || states[e.id] != "running" {
		t.Fatalf("행 뒤 %+v %v", st, states)
	}
}

// 실행이 도는 내내 표본을 뜨면 running이 보일 때는 늘 run_id와 cursor_height가 함께 있다.
func TestStatusRunningAlwaysComplete(t *testing.T) {
	f := newFake(30)
	e := newEnv(t, f, 3)
	w := New(e.o)
	w.Start(context.Background())
	defer w.Stop()
	stop := make(chan struct{})
	done := make(chan string, 1)
	go func() {
		for {
			select {
			case <-stop:
				done <- ""
				return
			default:
			}
			st, states := w.Snapshot([]int64{e.id})
			if r := st.Running; r != nil && (!r.HasRunID || !r.HasCursor) {
				done <- "running에 run_id나 cursor_height가 빠졌다"
				return
			}
			if st.Running == nil && states[e.id] == "running" {
				done <- "state는 running인데 running이 null이다"
				return
			}
		}
	}()
	for i := 0; i < 20; i++ {
		w.Request(e.id, "manual")
		waitFor(t, "end", func() bool { return w.Status().Running == nil && len(w.Status().Queue) == 0 })
	}
	close(stop)
	if msg := <-done; msg != "" {
		t.Fatal(msg)
	}
}
