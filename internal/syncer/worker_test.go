package syncer

import (
	"context"
	"reflect"
	"testing"
	"time"

	"watchdog-wallet/internal/store"
)

func TestQueueRules(t *testing.T) {
	w := New(Options{})
	if r := w.Request(1, "auto"); r != Queued {
		t.Fatal(r)
	}
	if r := w.Request(2, "manual"); r != Queued {
		t.Fatal(r)
	}
	if r := w.Request(1, "manual"); r != Already {
		t.Fatal(r)
	}
	if r := w.Request(1, "auto"); r != Already {
		t.Fatal(r)
	}
	if r := w.Request(2, "register"); r != Already { // manual은 auto가 아니므로 그대로
		t.Fatal(r)
	}
	want := []QueueItem{{1, "manual"}, {2, "manual"}}
	if got := w.Status().Queue; !reflect.DeepEqual(got, want) {
		t.Fatalf("queue %+v", got)
	}
	if w.State(1) != "queued" {
		t.Fatal(w.State(1))
	}
	w.Remove(1)
	if got := w.Status().Queue; !reflect.DeepEqual(got, []QueueItem{{2, "manual"}}) {
		t.Fatalf("queue %+v", got)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	dl := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(dl) {
			t.Fatal("시간 초과: " + what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func runTriggers(t *testing.T, e *env) map[int64][]string {
	t.Helper()
	runs, err := store.ListRuns(context.Background(), e.st.DB(), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	m := map[int64][]string{}
	for i := len(runs) - 1; i >= 0; i-- { // 오래된 것부터
		m[runs[i].AccountID] = append(m[runs[i].AccountID], runs[i].Trigger)
	}
	return m
}

func TestWorkerRunningAndAgain(t *testing.T) {
	f := newFake(3)
	f.gate = make(chan struct{})
	f.entered = make(chan struct{}, 4)
	e := newEnv(t, f, 10)
	id2 := e.addAccount(t, "tpub-2")
	w := New(e.o)
	w.Start(context.Background())
	defer w.Stop()

	if r := w.Request(e.id, "auto"); r != Queued {
		t.Fatal(r)
	}
	<-f.entered
	waitFor(t, "running", func() bool { s := w.Status(); return s.Running != nil && s.Running.RunID != 0 })
	if w.State(e.id) != "running" {
		t.Fatal(w.State(e.id))
	}

	t0 := time.Now()
	if r := w.Request(id2, "manual"); r != Queued {
		t.Fatal(r)
	}
	if r := w.Request(e.id, "auto"); r != Already { // 표시 하나
		t.Fatal(r)
	}
	if r := w.Request(e.id, "manual"); r != Already { // auto 표시를 manual로 바꾼다
		t.Fatal(r)
	}
	if r := w.Request(e.id, "broadcast"); r != Already { // manual 표시는 그대로
		t.Fatal(r)
	}
	if time.Since(t0) > 500*time.Millisecond {
		t.Fatal("Request가 실행 중에 막혔다")
	}
	st := w.Status()
	if st.Running == nil || st.Running.AccountID != e.id || !reflect.DeepEqual(st.Queue, []QueueItem{{id2, "manual"}}) {
		t.Fatalf("status %+v %+v", st.Running, st.Queue)
	}
	if w.State(id2) != "queued" {
		t.Fatal(w.State(id2))
	}
	f.mu.Lock()
	started := f.counts["getblockchaininfo"]
	f.mu.Unlock()
	if started != 1 {
		t.Fatalf("동시에 둘이 시작했다: %d", started)
	}

	if w.WaitNotRunning(context.Background(), e.id, 50*time.Millisecond) {
		t.Fatal("돌고 있는데 true")
	}
	if !w.WaitNotRunning(context.Background(), id2, 50*time.Millisecond) {
		t.Fatal("돌지 않는데 false")
	}
	waited := make(chan bool, 1)
	go func() { waited <- w.WaitNotRunning(context.Background(), e.id, 5*time.Second) }()

	close(f.gate)
	if !<-waited {
		t.Fatal("WaitNotRunning 시간 초과")
	}
	waitFor(t, "idle", func() bool {
		s := w.Status()
		return s.Running == nil && len(s.Queue) == 0 && len(runTriggers(t, e)[e.id]) == 2 && len(runTriggers(t, e)[id2]) == 1
	})
	got := runTriggers(t, e)
	if !reflect.DeepEqual(got[e.id], []string{"auto", "manual"}) || !reflect.DeepEqual(got[id2], []string{"manual"}) {
		t.Fatalf("실행 기록 %+v", got)
	}
	if w.State(e.id) != "idle" {
		t.Fatal(w.State(e.id))
	}
}

func TestWorkerRemoveClearsAgain(t *testing.T) {
	f := newFake(3)
	f.gate = make(chan struct{})
	f.entered = make(chan struct{}, 4)
	e := newEnv(t, f, 10)
	w := New(e.o)
	w.Start(context.Background())
	defer w.Stop()
	w.Request(e.id, "manual")
	<-f.entered
	w.Request(e.id, "manual")
	w.Remove(e.id)
	close(f.gate)
	waitFor(t, "run end", func() bool { return len(runTriggers(t, e)[e.id]) == 1 && w.Status().Running == nil })
	time.Sleep(50 * time.Millisecond)
	if n := len(runTriggers(t, e)[e.id]); n != 1 || len(w.Status().Queue) != 0 {
		t.Fatalf("다시 세워졌다: %d", n)
	}
}

func TestWorkerSkipsDeletedAccount(t *testing.T) {
	f := newFake(3)
	e := newEnv(t, f, 10)
	w := New(e.o)
	w.Start(context.Background())
	defer w.Stop()
	w.Request(12345, "manual")
	waitFor(t, "skip", func() bool { s := w.Status(); return s.Running == nil && len(s.Queue) == 0 })
	if n := e.n(t, `SELECT count(*) FROM sync_runs`); n != 0 {
		t.Fatal("실행 행이 생겼다")
	}
}

func TestWorkerStopCancelsRun(t *testing.T) {
	f := newFake(3)
	f.gate = make(chan struct{})
	f.entered = make(chan struct{}, 1)
	e := newEnv(t, f, 10)
	w := New(e.o)
	w.Start(context.Background())
	w.Request(e.id, "manual")
	<-f.entered
	w.Request(e.id, "manual") // 끝난 뒤 한 번 더: 멈출 때는 다시 세우지 않는다
	done := make(chan struct{})
	go func() { w.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop이 끝나지 않는다")
	}
	runs, _ := store.ListRuns(context.Background(), e.st.DB(), &e.id, 0)
	if len(runs) != 1 || runs[0].Result == nil || *runs[0].Result != "cancelled" || runs[0].FinishedAt == nil || runs[0].Error != nil {
		t.Fatalf("실행 행이 cancelled로 끝나야 한다: %+v", runs)
	}
	if st, _ := store.GetSyncState(context.Background(), e.st.DB(), e.id); st.LastError != nil {
		t.Fatal("last_error를 건드렸다")
	}
	if w.State(e.id) != "cancelled" {
		t.Fatal(w.State(e.id))
	}
}

func TestWaitNotRunningTimeoutAndCtx(t *testing.T) {
	w := New(Options{})
	w.mu.Lock()
	w.running = &Running{AccountID: 7}
	w.mu.Unlock()
	if w.WaitNotRunning(context.Background(), 7, 20*time.Millisecond) {
		t.Fatal("시간 초과여야 한다")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if w.WaitNotRunning(ctx, 7, time.Second) {
		t.Fatal("ctx 취소여야 한다")
	}
}

func TestRemoveBlocksUntilUnblock(t *testing.T) {
	w := New(Options{})
	w.Request(1, "manual")
	w.Remove(1)
	if r := w.Request(1, "manual"); r != Rejected {
		t.Fatal(r)
	}
	if len(w.Status().Queue) != 0 {
		t.Fatal("막힌 계정이 대기 줄에 섰다")
	}
	w.Unblock(1)
	if r := w.Request(1, "manual"); r != Queued {
		t.Fatal(r)
	}
}

func TestSnapshotConsistent(t *testing.T) {
	e := newEnv(t, newFake(3), 10)
	w := New(e.o)
	w.Request(e.id, "manual")
	w.Request(99, "manual")
	st, states := w.Snapshot([]int64{e.id, 99, 5})
	if len(st.Queue) != 2 || states[e.id] != "queued" || states[99] != "queued" || states[5] != "idle" {
		t.Fatalf("%+v %v", st, states)
	}
	w.mu.Lock()
	w.running = &Running{AccountID: e.id}
	w.queue = w.queue[1:]
	w.mu.Unlock()
	// 실행 행이 아직 없으면 running은 null이고 그 계정이 대기 줄 맨 앞에 queued로 보인다.
	st, states = w.Snapshot([]int64{e.id, 99})
	if st.Running != nil || len(st.Queue) != 2 || st.Queue[0].AccountID != e.id ||
		states[e.id] != "queued" || states[99] != "queued" {
		t.Fatalf("%+v %v", st, states)
	}
	w.mu.Lock()
	w.running.RunID, w.running.HasRunID = 4, true
	w.running.CursorHeight, w.running.HasCursor = -1, true
	w.mu.Unlock()
	st, states = w.Snapshot([]int64{e.id, 99})
	if st.Running == nil || st.Running.HasTarget || len(st.Queue) != 1 ||
		states[e.id] != "running" || states[99] != "queued" {
		t.Fatalf("%+v %v", st, states)
	}
}

func TestQueueManualNotOverwrittenByAuto(t *testing.T) {
	w := New(Options{})
	if r := w.Request(1, "manual"); r != Queued {
		t.Fatal(r)
	}
	if r := w.Request(1, "auto"); r != Already {
		t.Fatal(r)
	}
	if r := w.Request(2, "startup"); r != Queued {
		t.Fatal(r)
	}
	if r := w.Request(2, "manual"); r != Already {
		t.Fatal(r)
	}
	if r := w.Request(2, "auto"); r != Already {
		t.Fatal(r)
	}
	want := []QueueItem{{1, "manual"}, {2, "manual"}}
	if got := w.Status().Queue; !reflect.DeepEqual(got, want) {
		t.Fatalf("queue %+v", got)
	}
}

func TestAutoTicker(t *testing.T) {
	f := newFake(3)
	// 첫 실행(ID가 가장 작은 계정)을 getblockchaininfo에서 막아 둔다. Stop의 ctx 취소로 풀린다.
	f.gate = make(chan struct{})
	f.entered = make(chan struct{}, 8)
	e := newEnv(t, f, 10)
	id2 := e.addAccount(t, "tpub-2")
	id3 := e.addAccount(t, "tpub-3")
	if err := store.MarkDeleting(context.Background(), e.st.DB(), id2); err != nil {
		t.Fatal(err)
	}
	e.o.SyncInterval = 40 * time.Millisecond
	w := New(e.o)
	if !w.Status().NextAuto.IsZero() {
		t.Fatal("시작 전인데 nextAuto가 있다")
	}
	before := time.Now()
	w.Start(context.Background())
	nx := w.Status().NextAuto
	if nx.Before(before.Add(40*time.Millisecond)) || nx.After(time.Now().Add(40*time.Millisecond)) {
		t.Fatalf("nextAuto %v", nx)
	}
	// 첫 틱이 e.id와 id3을 요청한다. 틱 뒤 e.id는 막힌 채 돌고, id3은 줄에 선다.
	waitFor(t, "첫 실행이 getblockchaininfo에서 막힘", func() bool { return len(f.entered) > 0 })
	want := []QueueItem{{AccountID: id3, Trigger: "auto"}}
	waitFor(t, "id3 auto 대기", func() bool { return len(w.Status().Queue) > 0 })
	check := func(when string) Status {
		t.Helper()
		st := w.Status()
		if st.Running == nil || st.Running.AccountID != e.id || st.Running.Trigger != "auto" {
			t.Fatalf("%s: 돌고 있는 실행 %+v", when, st.Running)
		}
		if !reflect.DeepEqual(st.Queue, want) {
			t.Fatalf("%s: 대기 줄 %+v, 기대 %+v (지우는 중 계정 %d는 없어야 한다)", when, st.Queue, want, id2)
		}
		return st
	}
	check("첫 틱 뒤")
	// 더 틱이 와도 줄은 그대로다: id3은 이미 줄에 있고(already), e.id는 «끝난 뒤 한 번 더»로 남는다.
	waitFor(t, "틱 뒤 nextAuto 전진", func() bool { return w.Status().NextAuto.After(nx) })
	nx2 := w.Status().NextAuto
	waitFor(t, "틱 한 번 더", func() bool { return w.Status().NextAuto.After(nx2) })
	// autoLoop는 한 고루틴에서 «nextAuto 갱신, ListAccounts, Request들» 순서로 돌고 다음 틱은 그 뒤에야 받는다.
	// 그래서 틱 n+1이 nextAuto를 바꿨다면 틱 n의 Request는 모두 끝났다. 위 대기는 틱 2가 시작됐다는 뜻이라
	// 틱 2의 요청이 끝났다는 보장은 없다. 한 번 더 기다려 틱 3이 시작되면 틱 2의 요청이 끝난 것이 보장된다.
	nx3 := w.Status().NextAuto
	waitFor(t, "틱 또 한 번 더", func() bool { return w.Status().NextAuto.After(nx3) })
	check("여러 틱 뒤")
	// 실행 행은 지금 e.id 하나뿐이고 trigger는 auto다. 첫 실행은 ID 순서상 e.id다.
	m := runTriggers(t, e)
	if len(m) != 1 || !reflect.DeepEqual(m[e.id], []string{"auto"}) {
		t.Fatalf("실행 행 %v", m)
	}

	w.Stop()
	st := w.Status()
	time.Sleep(150 * time.Millisecond)
	st2 := w.Status()
	if !st2.NextAuto.Equal(st.NextAuto) {
		t.Fatalf("Stop 뒤에 nextAuto가 움직였다 %v -> %v", st.NextAuto, st2.NextAuto)
	}
	if !reflect.DeepEqual(st2.Queue, st.Queue) {
		t.Fatalf("Stop 뒤에 대기 줄이 바뀌었다 %+v -> %+v", st.Queue, st2.Queue)
	}
}

func TestAutoOffWhenIntervalZero(t *testing.T) {
	e := newEnv(t, newFake(3), 10)
	w := New(e.o)
	w.Start(context.Background())
	if !w.Status().NextAuto.IsZero() {
		t.Fatal("간격 0인데 nextAuto가 있다")
	}
	w.Stop()
}

func TestManualDoesNotMoveNextAuto(t *testing.T) {
	e := newEnv(t, newFake(3), 10)
	e.o.SyncInterval = time.Hour
	w := New(e.o)
	w.Start(context.Background())
	defer w.Stop()
	nx := w.Status().NextAuto
	if nx.IsZero() {
		t.Fatal("nextAuto가 없다")
	}
	if r := w.Request(e.id, "manual"); r != Queued {
		t.Fatal(r)
	}
	waitFor(t, "manual 실행 끝", func() bool {
		s := w.Status()
		return s.Running == nil && len(s.Queue) == 0 && len(runTriggers(t, e)[e.id]) == 1
	})
	if got := w.Status().NextAuto; !got.Equal(nx) {
		t.Fatalf("nextAuto가 바뀌었다 %v -> %v", nx, got)
	}
	if tr := runTriggers(t, e)[e.id]; !reflect.DeepEqual(tr, []string{"manual"}) {
		t.Fatalf("trigger %v", tr)
	}
}
