package syncer

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"watchdog-wallet/internal/corerpc"
	"watchdog-wallet/internal/store"
)

func TestCancelQueued(t *testing.T) {
	e := newEnv(t, newFake(3), 10)
	w := New(e.o) // 시작하지 않아 대기 줄에 그대로 남는다
	if w.Request(e.id, "manual") != Queued {
		t.Fatal("queued가 아니다")
	}
	w.Cancel(e.id)
	if q := w.Status().Queue; len(q) != 0 {
		t.Fatalf("queue %+v", q)
	}
	if s := w.State(e.id); s != "cancelled" {
		t.Fatalf("상태 %s", s)
	}
	if _, m := w.Snapshot([]int64{e.id}); m[e.id] != "cancelled" {
		t.Fatalf("snapshot %v", m)
	}
	if n := e.n(t, `SELECT count(*) FROM sync_runs`); n != 0 {
		t.Fatal("실행 행이 생겼다")
	}
	if w.Request(e.id, "manual") != Queued {
		t.Fatal("다시 요청하면 queued여야 한다")
	}
	if s := w.State(e.id); s != "queued" {
		t.Fatalf("상태 %s", s)
	}
	w.Cancel(e.id)
	w.Remove(e.id) // 지우는 중이면 표시도 지운다
	if s := w.State(e.id); s != "idle" {
		t.Fatalf("상태 %s", s)
	}
}

func TestCancelNothing(t *testing.T) {
	e := newEnv(t, newFake(3), 10)
	w := New(e.o)
	w.Cancel(e.id)
	if w.State(e.id) != "idle" || len(w.Status().Queue) != 0 {
		t.Fatal("아무 일도 없어야 한다")
	}
}

func TestCancelClearsAgainQueued(t *testing.T) {
	f := newFake(3)
	f.gate = make(chan struct{})
	f.entered = make(chan struct{}, 4)
	e := newEnv(t, f, 10)
	w := New(e.o)
	w.Start(context.Background())
	defer w.Stop()
	w.Request(e.id, "manual")
	<-f.entered
	w.Request(e.id, "manual") // 끝난 뒤 한 번 더
	w.Cancel(e.id)
	waitFor(t, "cancelled", func() bool { return w.Status().Running == nil })
	time.Sleep(50 * time.Millisecond)
	if n := len(runTriggers(t, e)[e.id]); n != 1 || len(w.Status().Queue) != 0 {
		t.Fatalf("다시 세워졌다: %d", n)
	}
	r := lastRun(t, e)
	if r.Result == nil || *r.Result != "cancelled" || r.FinishedAt == nil || r.Error != nil || r.EndHeight == nil || *r.EndHeight != -1 {
		t.Fatalf("실행 행 %+v", r)
	}
	if st, _ := store.GetSyncState(context.Background(), e.st.DB(), e.id); st.LastError != nil {
		t.Fatal("last_error를 건드렸다")
	}
	if w.State(e.id) != "cancelled" {
		t.Fatal(w.State(e.id))
	}
	f.mu.Lock()
	ab := f.aborts
	f.mu.Unlock()
	if ab != 0 {
		t.Fatalf("스캔 중이 아닌데 abort를 보냈다: %d", ab)
	}
	// 취소 뒤의 새 요청은 다시 돈다
	close(f.gate)
	if w.Request(e.id, "manual") != Queued {
		t.Fatal("queued가 아니다")
	}
	waitFor(t, "새 실행", func() bool {
		r := lastRun(t, e)
		return r.Result != nil && *r.Result == "ok" && w.Status().Running == nil
	})
	if w.State(e.id) != "idle" {
		t.Fatal(w.State(e.id))
	}
}

func lastRun(t *testing.T, e *env) store.Run {
	t.Helper()
	runs, err := store.ListRuns(context.Background(), e.st.DB(), &e.id, 1)
	if err != nil || len(runs) == 0 {
		t.Fatalf("실행 기록이 없다: %v", err)
	}
	return runs[0]
}

// 둘째 묶음의 scanblocks가 노드에 걸린 동안 취소한다. 노드는 abort를 받고도 completed:true로 끝낸다(실측).
func TestCancelDuringScanSendsAbortOnce(t *testing.T) {
	f := newFake(14)
	f.recv(3, 0, 0, "tx-a", 0, 1000) // 첫 묶음(0~4)
	f.recv(8, 0, 1, "tx-b", 0, 2000) // 둘째 묶음(5~9), 저장돼서는 안 된다
	inScan := make(chan struct{}, 4)
	aborted := make(chan struct{})
	var once sync.Once
	scans := 0
	f.scanHook = func(ctx context.Context) {
		f.mu.Lock()
		scans++
		n := scans
		f.mu.Unlock()
		if n != 2 {
			return
		}
		inScan <- struct{}{}
		select {
		case <-aborted:
		case <-time.After(5 * time.Second):
		}
	}
	f.onAbort = func(f *fakeNode) bool { once.Do(func() { close(aborted) }); return true }
	e := newEnv(t, f, 5)
	w := New(e.o)
	w.Start(context.Background())
	defer w.Stop()
	w.Request(e.id, "manual")
	<-inScan
	f.mu.Lock()
	if f.aborts != 0 {
		t.Fatal("취소 전에 abort를 보냈다")
	}
	f.mu.Unlock()
	t0 := time.Now()
	w.Cancel(e.id)
	if time.Since(t0) > 500*time.Millisecond {
		t.Fatal("Cancel이 RPC를 기다렸다")
	}
	waitFor(t, "run end", func() bool { return w.Status().Running == nil && lastRun(t, e).FinishedAt != nil })

	r := lastRun(t, e)
	if r.Result == nil || *r.Result != "cancelled" || r.Error != nil || r.EndHeight == nil || *r.EndHeight != 4 {
		t.Fatalf("실행 행 %+v end=%v", r, r.EndHeight)
	}
	st, _ := store.GetSyncState(context.Background(), e.st.DB(), e.id)
	if st.CursorHeight != 4 || st.CursorHash == nil || *st.CursorHash != "hash-4" || st.LastError != nil {
		t.Fatalf("체크포인트 %+v", st)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos`); n != 1 {
		t.Fatalf("첫 묶음만 남아야 한다: %d", n)
	}
	f.mu.Lock()
	ab, sc := f.aborts, len(f.scans)
	f.mu.Unlock()
	if ab != 1 || sc != 2 {
		t.Fatalf("abort %d, scan %d", ab, sc)
	}
	if w.State(e.id) != "cancelled" {
		t.Fatal(w.State(e.id))
	}
	if len(w.Status().Queue) != 0 {
		t.Fatal("다시 세워졌다")
	}
}

// 스캔이 끝난 뒤에 취소하면 abort를 보내지 않는다. 묶음 사이의 확인에서 멈춘다.
func TestCancelAfterScanNoAbort(t *testing.T) {
	f := newFake(14)
	e := newEnv(t, f, 5)
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	// 첫 묶음의 ApplyBatch 뒤, 둘째 묶음의 getblockhash(end)에서 취소한다.
	hook := func() {
		calls++
		if calls == 3 { // 첫 묶음: hash(before)=1, hash(after)=2, 둘째 묶음 hash(before)=3
			cancel()
		}
	}
	e.o.Node = func(ctx context.Context) (Node, error) { return &hashHookNode{fakeNode: f, hook: hook}, nil }
	e.o.runAccount(ctx, e.id, "manual", hooks{})
	r := lastRun(t, e)
	if r.Result == nil || *r.Result != "cancelled" || r.EndHeight == nil || *r.EndHeight != 4 {
		t.Fatalf("실행 행 %+v", r)
	}
	f.mu.Lock()
	ab, sc := f.aborts, len(f.scans)
	f.mu.Unlock()
	if ab != 0 || sc != 1 {
		t.Fatalf("abort %d, scan %d", ab, sc)
	}
}

type hashHookNode struct {
	*fakeNode
	hook func()
}

func (n *hashHookNode) GetBlockHash(ctx context.Context, h int64) (string, error) {
	// 체크포인트 확인(높이 -1 이전)은 세지 않는다. 묶음의 getblockhash만 센다.
	if h > 0 && h%5 == 4 || h == int64(len(n.fakeNode.hashes)-1) {
		n.hook()
	}
	return n.fakeNode.GetBlockHash(ctx, h)
}

// start가 completed:false로 돌아와도 취소된 실행이면 오류가 아니라 취소다.
func TestCancelWithNotCompletedIsCancel(t *testing.T) {
	f := newFake(9)
	f.notCompleted = true
	aborted := make(chan struct{})
	var once sync.Once
	in := make(chan struct{}, 1)
	f.scanHook = func(ctx context.Context) {
		in <- struct{}{}
		<-aborted
	}
	f.onAbort = func(f *fakeNode) bool { once.Do(func() { close(aborted) }); return true }
	e := newEnv(t, f, 5)
	w := New(e.o)
	w.Start(context.Background())
	defer w.Stop()
	w.Request(e.id, "manual")
	<-in
	w.Cancel(e.id)
	waitFor(t, "end", func() bool { return w.Status().Running == nil && lastRun(t, e).FinishedAt != nil })
	r := lastRun(t, e)
	if r.Result == nil || *r.Result != "cancelled" || r.Error != nil || r.EndHeight == nil || *r.EndHeight != -1 {
		t.Fatalf("실행 행 %+v", r)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos`); n != 0 {
		t.Fatalf("저장한 행이 있다: %d", n)
	}
}

// 막 시작한 실행(실행 행을 만드는 사이)에 취소가 와도 실행 행이 생기고 cancelled로 닫힌다.
func TestCancelAtRunStart(t *testing.T) {
	f := newFake(9)
	e := newEnv(t, f, 5)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // GetAccount 전에 이미 취소됐다
	e.o.runAccount(ctx, e.id, "manual", hooks{})
	r := lastRun(t, e)
	if r.Result == nil || *r.Result != "cancelled" || r.FinishedAt == nil || r.Error != nil || r.EndHeight == nil || *r.EndHeight != -1 {
		t.Fatalf("실행 행 %+v", r)
	}

	ctx2, cancel2 := context.WithCancel(context.Background())
	e.o.runAccount(ctx2, e.id, "manual", hooks{begin: func(int64, int64) { cancel2() }}) // 실행 행을 만든 직후
	runs, _ := store.ListRuns(context.Background(), e.st.DB(), &e.id, 0)
	if len(runs) != 2 || runs[0].Result == nil || *runs[0].Result != "cancelled" {
		t.Fatalf("실행 행 %+v", runs)
	}
	f.mu.Lock()
	n := len(f.scans)
	f.mu.Unlock()
	if n != 0 {
		t.Fatalf("취소했는데 스캔했다: %d", n)
	}
}

func TestCancelBeforeNodeViaWorker(t *testing.T) {
	f := newFake(9)
	e := newEnv(t, f, 5)
	var w *Worker
	e.o.Node = func(ctx context.Context) (Node, error) {
		w.Cancel(e.id) // 실행 행을 만든 뒤, 노드를 부르기 전
		return f, nil
	}
	w = New(e.o)
	w.Start(context.Background())
	defer w.Stop()
	w.Request(e.id, "manual")
	waitFor(t, "end", func() bool { return w.Status().Running == nil && len(w.Status().Queue) == 0 && lastRunExists(e) })
	if r := lastRun(t, e); r.Result == nil || *r.Result != "cancelled" {
		t.Fatalf("실행 행 %+v", r)
	}
	if w.State(e.id) != "cancelled" {
		t.Fatal(w.State(e.id))
	}
	// 노드 팩토리 뒤의 ctx 확인이 getblockchaininfo보다 앞이다
	if n := f.counts["getblockchaininfo"]; n != 0 {
		t.Fatalf("노드를 부르기 전에 끝나야 한다: getblockchaininfo %d번", n)
	}
}

func lastRunExists(e *env) bool {
	var n int
	_ = e.st.DB().QueryRow(`SELECT count(*) FROM sync_runs WHERE finished_at IS NOT NULL`).Scan(&n)
	return n > 0
}

// 취소 뒤, 실행이 끝나기 전에 온 요청은 그 뒤에 시작하는 실행을 하나 만든다(6.5.7절).
func TestRequestAfterCancelRunsAgain(t *testing.T) {
	f := newFake(9)
	abortSeen := make(chan struct{})
	release := make(chan struct{})
	in := make(chan struct{}, 4)
	var once sync.Once
	f.scanHook = func(ctx context.Context) {
		in <- struct{}{}
		<-release
	}
	f.onAbort = func(f *fakeNode) bool { once.Do(func() { close(abortSeen) }); return true }
	e := newEnv(t, f, 5)
	w := New(e.o)
	w.Start(context.Background())
	defer w.Stop()
	w.Request(e.id, "manual")
	<-in
	w.Cancel(e.id)
	<-abortSeen // 실행은 아직 start에 걸려 있다
	if r := w.Request(e.id, "manual"); r != Already {
		t.Fatalf("결과 %v", r)
	}
	close(release)
	waitFor(t, "새 실행", func() bool {
		runs, _ := store.ListRuns(context.Background(), e.st.DB(), &e.id, 0)
		return len(runs) == 2 && runs[0].Result != nil && *runs[0].Result == "ok"
	})
	runs, _ := store.ListRuns(context.Background(), e.st.DB(), &e.id, 0)
	if runs[1].Result == nil || *runs[1].Result != "cancelled" {
		t.Fatalf("첫 실행 %+v", runs[1])
	}
}

// abort를 보내도 start가 돌아오지 않으면 AbortGrace 뒤 start 호출을 끊고 cancelled로 닫는다.
func TestCancelAbortGraceCutsStart(t *testing.T) {
	f := newFake(9)
	in := make(chan struct{}, 1)
	f.scanHook = func(ctx context.Context) {
		in <- struct{}{}
		<-ctx.Done() // 호출 ctx가 끊길 때만 돌아온다
	}
	e := newEnv(t, f, 5)
	e.o.AbortGrace = 50 * time.Millisecond
	w := New(e.o)
	w.Start(context.Background())
	defer w.Stop()
	w.Request(e.id, "manual")
	<-in
	t0 := time.Now()
	w.Cancel(e.id)
	waitFor(t, "end", func() bool { return w.Status().Running == nil && lastRun(t, e).FinishedAt != nil })
	if time.Since(t0) > 3*time.Second {
		t.Fatal("너무 오래 걸렸다")
	}
	r := lastRun(t, e)
	if r.Result == nil || *r.Result != "cancelled" || r.Error != nil {
		t.Fatalf("실행 행 %+v", r)
	}
	f.mu.Lock()
	ab := f.aborts
	f.mu.Unlock()
	if ab != 1 {
		t.Fatalf("abort %d", ab)
	}
}

// A가 scanblocks 중일 때 B를 취소해도 abort는 가지 않고 A는 ok로 끝난다.
func TestCancelOtherAccountNoAbort(t *testing.T) {
	f := newFake(9)
	in := make(chan struct{}, 4)
	release := make(chan struct{})
	var once sync.Once
	f.scanHook = func(ctx context.Context) {
		once.Do(func() { in <- struct{}{} })
		<-release
	}
	e := newEnv(t, f, 20)
	b := e.addAccount(t, "tpub-2")
	w := New(e.o)
	w.Start(context.Background())
	defer w.Stop()
	w.Request(e.id, "manual")
	<-in
	w.Request(b, "manual") // 대기 줄의 B
	w.Cancel(b)
	w.Cancel(b + 100) // 없는 계정
	time.Sleep(50 * time.Millisecond)
	f.mu.Lock()
	ab := f.aborts
	f.mu.Unlock()
	if ab != 0 {
		t.Fatalf("다른 계정 취소가 abort를 보냈다: %d", ab)
	}
	close(release)
	waitFor(t, "A ok", func() bool { r := lastRun(t, e); return r.Result != nil && *r.Result == "ok" })
	f.mu.Lock()
	ab = f.aborts
	f.mu.Unlock()
	if ab != 0 || w.State(b) != "cancelled" {
		t.Fatalf("abort %d, B %s", ab, w.State(b))
	}
}

// 취소된 실행이 끝날 때 남은 «끝난 뒤 한 번 더» 표시가 auto면 버리고, 계정은 cancelled로 보인다.
func TestAutoRequestAfterCancelDropped(t *testing.T) {
	f := newFake(9)
	abortSeen := make(chan struct{})
	release := make(chan struct{})
	in := make(chan struct{}, 4)
	var once sync.Once
	f.scanHook = func(ctx context.Context) {
		in <- struct{}{}
		<-release
	}
	f.onAbort = func(f *fakeNode) bool { once.Do(func() { close(abortSeen) }); return true }
	e := newEnv(t, f, 5)
	w := New(e.o)
	w.Start(context.Background())
	defer w.Stop()
	w.Request(e.id, "manual")
	<-in
	w.Cancel(e.id)
	<-abortSeen
	if r := w.Request(e.id, "auto"); r != Already {
		t.Fatalf("결과 %v", r)
	}
	close(release)
	waitFor(t, "end", func() bool { return w.Status().Running == nil && lastRunExists(e) })
	if st := w.Status(); len(st.Queue) != 0 {
		t.Fatalf("auto 표시가 다시 세워졌다: %+v", st.Queue)
	}
	if got := w.State(e.id); got != "cancelled" {
		t.Fatalf("state %s", got)
	}
	runs, _ := store.ListRuns(context.Background(), e.st.DB(), &e.id, 0)
	if len(runs) != 1 || runs[0].Result == nil || *runs[0].Result != "cancelled" {
		t.Fatalf("runs %+v", runs)
	}
}

// PRD 6.5.8절: 5초(여기서는 AbortGrace)는 취소를 본 순간부터 흐르고 abort 호출과 함께 흐른다.
// abort에 늦게 답해도 start 호출은 취소 뒤 AbortGrace 안에 끊긴다(abort 뒤에 grace를 이어 붙이면 둘의 합이 된다).
func TestCancelGraceStartsAtCancel(t *testing.T) {
	f := newFake(9)
	in := make(chan struct{}, 1)
	cut := make(chan time.Time, 1)
	f.scanHook = func(ctx context.Context) {
		in <- struct{}{}
		<-ctx.Done()
		cut <- time.Now()
	}
	f.onAbort = func(f *fakeNode) bool { time.Sleep(400 * time.Millisecond); return true }
	e := newEnv(t, f, 5)
	e.o.AbortGrace = 200 * time.Millisecond
	w := New(e.o)
	w.Start(context.Background())
	defer w.Stop()
	w.Request(e.id, "manual")
	<-in
	t0 := time.Now()
	w.Cancel(e.id)
	select {
	case at := <-cut:
		d := at.Sub(t0)
		if d < 150*time.Millisecond || d > 350*time.Millisecond {
			t.Fatalf("start 호출이 취소 %v 뒤에 끊겼다, 기대 약 200ms", d)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("start 호출이 끊기지 않았다")
	}
	waitFor(t, "end", func() bool { return w.Status().Running == nil && lastRun(t, e).FinishedAt != nil })
	r := lastRun(t, e)
	if r.Result == nil || *r.Result != "cancelled" || r.Error != nil {
		t.Fatalf("실행 행 %+v", r)
	}
}

// PRD 6.5.8절: 취소를 본 뒤에는 새 start를 보내지 않는다. 이미 취소된 ctx로 startScan을 부르면 노드에 아무것도 가지 않는다.
func TestStartScanAlreadyCancelledSendsNothing(t *testing.T) {
	f := newFake(9)
	e := newEnv(t, f, 5)
	r := &run{o: &e.o, node: f}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.startScan(ctx, nil, 0, 4); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	f.mu.Lock()
	sc, ab := len(f.scans), f.aborts
	f.mu.Unlock()
	if sc != 0 || ab != 0 {
		t.Fatalf("scan %d, abort %d", sc, ab)
	}
}

// PRD 6.5.8절: «다른 scanblocks가 도는 중» 오류로 돌아온 start 뒤 ScanBusyRetry를 기다리는 동안 취소하면 두 번째 start도 abort도 나가지 않는다.
// 기다림이 끝나 다시 부르기 직전의 확인(scan의 ctx.Err())만 걸리는 경우는 타이머와 취소가 같은 순간이어야 해서
// 결정적으로 만들 수 없다. 그 확인 뒤의 startScan 머리 확인은 TestStartScanAlreadyCancelledSendsNothing이 따로 본다.
func TestCancelDuringBusyRetryWaitSendsNoSecondStart(t *testing.T) {
	f := newFake(9)
	f.scanErrs = []error{&corerpc.Error{Method: "scanblocks", Kind: corerpc.KindRPC, Code: -8, Message: scanBusyMarker}}
	first := make(chan struct{}, 4)
	f.onScan = func(*fakeNode) { first <- struct{}{} }
	e := newEnv(t, f, 5)
	e.o.ScanBusyRetry = 300 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { e.o.runAccount(ctx, e.id, "manual", hooks{}); close(done) }()
	<-first // 첫 start가 busy 오류로 돌아왔다(기다림이 시작된다)
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("실행이 끝나지 않았다")
	}
	time.Sleep(400 * time.Millisecond) // 기다림이 끝났을 시각을 지난 뒤에도 start가 나가지 않는지 본다
	f.mu.Lock()
	sc, ab := len(f.scans), f.aborts
	f.mu.Unlock()
	if sc != 1 || ab != 0 {
		t.Fatalf("scan %d, abort %d, 기대 1, 0", sc, ab)
	}
	if r := lastRun(t, e); r.Result == nil || *r.Result != "cancelled" {
		t.Fatalf("실행 행 %+v", r)
	}
}
