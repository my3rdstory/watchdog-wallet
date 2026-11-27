package syncer

import (
	"context"
	"sync"
	"time"

	"watchdog-wallet/internal/store"
)

// RequestResult는 Request의 결과다.
type RequestResult string

const (
	Queued   RequestResult = "queued"
	Already  RequestResult = "already"
	Rejected RequestResult = "rejected"
)

// QueueItem은 대기 줄의 항목이다.
type QueueItem struct {
	AccountID int64
	Trigger   string
}

// Running은 돌고 있는 실행이다. RunID는 실행 행이 생긴 뒤 채운다.
type Running struct {
	AccountID, RunID           int64
	CursorHeight, TargetHeight int64
	// 값이 정해졌는지. 정해지기 전의 0은 값이 아니다.
	HasRunID, HasCursor, HasTarget bool
}

// Status는 한 번의 잠금 안에서 찍은 사본이다.
type Status struct {
	Running *Running
	Queue   []QueueItem
	// NextAuto는 다음 자동 실행 시각이다. 자동 주기가 아직 시작 전이면 zero다.
	NextAuto time.Time
}

// Worker는 동기화 일꾼이다. 고루틴 하나가 대기 줄에서 하나씩 꺼내 돌린다.
type Worker struct {
	o Options

	mu       sync.Mutex
	queue    []QueueItem
	again    map[int64]string // 끝난 뒤 한 번 더
	blocked  map[int64]bool   // 지우는 중이라 요청을 받지 않는 계정(6.5.7절)
	running  *Running
	nextAuto time.Time     // 다음 자동 실행 시각. 시작 전이면 zero
	changed  chan struct{} // 상태가 바뀔 때마다 닫고 새로 만든다
	started  bool
	cancel   context.CancelFunc

	wake     chan struct{}
	done     chan struct{}
	tickDone chan struct{}
}

// New는 일꾼을 만든다. Start를 불러야 돈다.
func New(o Options) *Worker {
	o.normalize()
	return &Worker{
		o:        o,
		again:    map[int64]string{},
		blocked:  map[int64]bool{},
		changed:  make(chan struct{}),
		wake:     make(chan struct{}, 1),
		done:     make(chan struct{}),
		tickDone: make(chan struct{}),
	}
}

func isAutoTrigger(t string) bool { return t == "auto" || t == "startup" }

// notify는 mu를 잡은 채 부른다.
func (w *Worker) notify() {
	close(w.changed)
	w.changed = make(chan struct{})
}

// Request는 동기화를 요청한다. 잠금만 잡고 바로 돌아온다(규격 6.5.7절).
func (w *Worker) Request(accountID int64, trigger string) RequestResult {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.blocked[accountID] {
		return Rejected
	}
	for i := range w.queue {
		if w.queue[i].AccountID == accountID {
			if isAutoTrigger(w.queue[i].Trigger) && !isAutoTrigger(trigger) {
				w.queue[i].Trigger = trigger
			}
			return Already
		}
	}
	if w.running != nil && w.running.AccountID == accountID {
		if t, ok := w.again[accountID]; ok {
			if isAutoTrigger(t) && !isAutoTrigger(trigger) {
				w.again[accountID] = trigger
			}
			return Already
		}
		w.again[accountID] = trigger
		return Already
	}
	w.queue = append(w.queue, QueueItem{AccountID: accountID, Trigger: trigger})
	w.notify()
	select {
	case w.wake <- struct{}{}:
	default:
	}
	return Queued
}

// Unblock은 Remove가 막은 계정의 요청을 다시 받는다. 삭제가 실패해 되돌릴 때 부른다.
func (w *Worker) Unblock(accountID int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.blocked, accountID)
}

// Remove는 그 계정의 요청을 막고 대기 줄과 «끝난 뒤 한 번 더» 표시에서 뺀다.
// 돌고 있는 실행은 취소하지 않는다. 삭제가 실패하면 Unblock을 부른다.
func (w *Worker) Remove(accountID int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.blocked[accountID] = true
	q := w.queue[:0]
	for _, it := range w.queue {
		if it.AccountID != accountID {
			q = append(q, it)
		}
	}
	w.queue = q
	delete(w.again, accountID)
	w.notify()
}

// WaitNotRunning은 그 계정이 돌고 있지 않을 때까지 기다린다. 시간이 넘으면 false다.
func (w *Worker) WaitNotRunning(ctx context.Context, accountID int64, timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		w.mu.Lock()
		if w.running == nil || w.running.AccountID != accountID {
			w.mu.Unlock()
			return true
		}
		ch := w.changed
		w.mu.Unlock()
		select {
		case <-ch:
		case <-timer.C:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

// Status는 일관된 사본을 돌려준다.
func (w *Worker) Status() Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	st := Status{Queue: append([]QueueItem{}, w.queue...), NextAuto: w.nextAuto}
	if w.running != nil {
		r := *w.running
		st.Running = &r
	}
	return st
}

// State는 계정 상태다. queued, running, idle, error, cancelled.
func (w *Worker) State(accountID int64) string {
	w.mu.Lock()
	if w.running != nil && w.running.AccountID == accountID {
		w.mu.Unlock()
		return "running"
	}
	for _, it := range w.queue {
		if it.AccountID == accountID {
			w.mu.Unlock()
			return "queued"
		}
	}
	w.mu.Unlock()
	return w.lastState(accountID)
}

// Snapshot은 한 번의 잠금 안에서 Status와, 주어진 계정마다 queued/running 판정을 함께 돌려준다.
// 그 밖의 계정은 잠금을 푼 뒤 마지막 실행 결과로 idle, error, cancelled를 정한다.
func (w *Worker) Snapshot(ids []int64) (Status, map[int64]string) {
	w.mu.Lock()
	st := Status{Queue: append([]QueueItem{}, w.queue...), NextAuto: w.nextAuto}
	if w.running != nil {
		r := *w.running
		st.Running = &r
	}
	w.mu.Unlock()
	states := make(map[int64]string, len(ids))
	queued := map[int64]bool{}
	for _, it := range st.Queue {
		queued[it.AccountID] = true
	}
	for _, id := range ids {
		switch {
		case st.Running != nil && st.Running.AccountID == id:
			states[id] = "running"
		case queued[id]:
			states[id] = "queued"
		default:
			states[id] = w.lastState(id)
		}
	}
	return st, states
}

func (w *Worker) lastState(accountID int64) string {
	res, err := store.LastRunResult(context.Background(), w.o.DB, accountID)
	if err != nil || res == nil {
		return "idle"
	}
	switch *res {
	case "error":
		return "error"
	case "cancelled":
		return "cancelled"
	}
	return "idle"
}

// Start는 고루틴 하나를 띄운다. 두 번째부터는 아무것도 하지 않는다.
func (w *Worker) Start(ctx context.Context) {
	w.mu.Lock()
	if w.started {
		w.mu.Unlock()
		return
	}
	w.started = true
	ctx, w.cancel = context.WithCancel(ctx)
	interval := w.o.SyncInterval
	var tk *time.Ticker
	if interval > 0 {
		now := time.Now()
		w.nextAuto = now.Add(interval)
		tk = time.NewTicker(interval)
	}
	w.mu.Unlock()
	go w.loop(ctx)
	if interval > 0 {
		go w.autoLoop(ctx, interval, tk)
	} else {
		close(w.tickDone)
	}
}

// autoLoop는 자동 주기다(규격 6.5.7절). 틱마다 지우는 중이 아닌 모든 계정을 ID 순서로 auto 요청한다.
// Request만 부르고 동기화는 일꾼 고루틴이 돌린다. 수동 요청은 Ticker에 손대지 않는다.
func (w *Worker) autoLoop(ctx context.Context, interval time.Duration, tk *time.Ticker) {
	defer close(w.tickDone)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			w.mu.Lock()
			w.nextAuto = time.Now().Add(interval) // 틱이 밀려도 지난 시각을 내보내지 않는다
			w.mu.Unlock()
			list, err := store.ListAccounts(ctx, w.o.DB) // deleting=0만, id 오름차순
			if err != nil {
				if ctx.Err() == nil {
					w.o.Log.Error("자동 동기화: 계정 목록을 읽지 못했다", "error", err)
				}
				continue
			}
			for _, a := range list {
				w.Request(a.ID, "auto") // 지우는 중이면 Rejected
			}
		}
	}
}

// Stop은 ctx를 취소하고 고루틴이 끝날 때까지 기다린다.
func (w *Worker) Stop() {
	w.mu.Lock()
	started, cancel := w.started, w.cancel
	w.mu.Unlock()
	if !started {
		return
	}
	cancel()
	<-w.done
	<-w.tickDone
}

func (w *Worker) next() (QueueItem, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.queue) == 0 {
		return QueueItem{}, false
	}
	it := w.queue[0]
	w.queue = w.queue[1:]
	w.running = &Running{AccountID: it.AccountID}
	w.notify()
	return it, true
}

func (w *Worker) loop(ctx context.Context) {
	defer close(w.done)
	for {
		if ctx.Err() != nil {
			return
		}
		it, ok := w.next()
		if !ok {
			select {
			case <-w.wake:
			case <-ctx.Done():
				return
			}
			continue
		}
		w.o.runAccount(ctx, it.AccountID, it.Trigger, hooks{
			runID: func(id int64) {
				w.mu.Lock()
				w.running.RunID, w.running.HasRunID = id, true
				w.mu.Unlock()
			},
			start: func(cursor int64) {
				w.mu.Lock()
				w.running.CursorHeight, w.running.HasCursor = cursor, true
				w.mu.Unlock()
			},
			height: func(cursor, target int64) {
				w.mu.Lock()
				w.running.CursorHeight, w.running.TargetHeight = cursor, target
				w.running.HasCursor, w.running.HasTarget = true, true
				w.mu.Unlock()
			},
		})
		w.mu.Lock()
		w.running = nil
		if t, ok := w.again[it.AccountID]; ok {
			delete(w.again, it.AccountID)
			if ctx.Err() == nil {
				w.queue = append(w.queue, QueueItem{AccountID: it.AccountID, Trigger: t})
			}
		}
		w.notify()
		w.mu.Unlock()
	}
}
