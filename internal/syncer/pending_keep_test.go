package syncer

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"watchdog-wallet/internal/corerpc"

	"watchdog-wallet/internal/store"
)

func (e *env) state(t *testing.T) store.SyncState {
	t.Helper()
	st, err := store.GetSyncState(context.Background(), e.st.DB(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func setPending(t *testing.T, e *env, b, idx int) {
	t.Helper()
	if err := store.SetPendingKeep(context.Background(), e.st.DB(), e.id, b, idx); err != nil {
		t.Fatal(err)
	}
}

// pending_keep이 보관 범위를 넓히고, 늘어난 탐색 창을 0~cursor로 되짚어 새 범위의 이벤트를 찾는다.
func TestPendingKeepWidensAndBackfills(t *testing.T) {
	f := newFake(20)
	f.recv(4, 0, 2000, "tx-far", 0, 7000)
	e := newEnv(t, f, 10)
	mustOK(t, e.run(t))
	if n := e.n(t, `SELECT count(*) FROM utxos`); n != 0 {
		t.Fatalf("범위 밖 이벤트를 찾았다: %d", n)
	}
	setPending(t, e, 0, 2600)
	r := e.run(t)
	mustOK(t, r)
	st := e.state(t)
	if st.KeepEnd[0] != 2600 || st.WindowEnd[0] != 3590 || st.PendingKeep[0] != nil || st.Backfill != nil {
		t.Fatalf("상태 %+v", st)
	}
	ext := [2]int{1000, 3590}
	if want := []store.Pass{{Kind: "backfill", External: &ext, FromHeight: 0, ToHeight: 20}}; !reflect.DeepEqual(r.Passes, want) {
		t.Fatalf("passes = %+v", r.Passes)
	}
	if n := e.n(t, `SELECT count(*) FROM addresses WHERE branch=0`); n != 2601 {
		t.Fatalf("addresses %d", n)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos WHERE idx=2000 AND value_sats=7000`); n != 1 {
		t.Fatal("되짚기가 새 범위의 이벤트를 찾지 못했다")
	}
	if n := e.n(t, `SELECT used FROM addresses WHERE branch=0 AND idx=2000`); n != 1 {
		t.Fatal("used가 맞지 않다")
	}
}

func TestPendingKeepNotAboveKeepEnd(t *testing.T) {
	f := newFake(5)
	e := newEnv(t, f, 10)
	mustOK(t, e.run(t))
	setPending(t, e, 0, 5)
	setPending(t, e, 1, 9)
	r := e.run(t)
	mustOK(t, r)
	st := e.state(t)
	if st.KeepEnd != [2]int{9, 9} || st.WindowEnd != [2]int{999, 999} || st.PendingKeep != [2]*int{} || st.Backfill != nil {
		t.Fatalf("상태 %+v", st)
	}
	if len(r.Passes) != 0 {
		t.Fatalf("passes = %+v", r.Passes)
	}
}

// 아직 아무것도 훑지 않았으면 창만 넓히고 되짚기는 적지 않는다. 본 훑기가 넓어진 창으로 훑는다.
func TestPendingKeepNoCursorNoBackfill(t *testing.T) {
	f := newFake(5)
	f.recv(2, 0, 1200, "tx-x", 0, 10)
	e := newEnv(t, f, 10)
	setPending(t, e, 0, 700)
	r := e.run(t)
	mustOK(t, r)
	st := e.state(t)
	if st.PendingKeep[0] != nil || st.Backfill != nil || st.WindowEnd[0] < 1690 {
		t.Fatalf("상태 %+v", st)
	}
	for _, p := range r.Passes {
		if p.Kind == "backfill" && p.FromHeight == 0 && p.External != nil && p.External[0] == 1000 && p.External[1] == 1690 {
			t.Fatalf("되짚기가 적혔다: %+v", r.Passes)
		}
	}
	if n := e.n(t, `SELECT count(*) FROM utxos WHERE idx=1200`); n != 1 {
		t.Fatal("넓어진 창으로 훑지 않았다")
	}
}

// 실행이 시작된 뒤 들어온 더 큰 값은 이 실행이 가져가지 않고 남긴다.
func TestPendingKeepNewerValueSurvives(t *testing.T) {
	f := newFake(20)
	e := newEnv(t, f, 10)
	mustOK(t, e.run(t))
	setPending(t, e, 0, 1200)
	f.onScan = func(f *fakeNode) {
		if err := store.SetPendingKeep(context.Background(), e.st.DB(), e.id, 0, 3000); err != nil {
			t.Error(err)
		}
	}
	mustOK(t, e.run(t))
	f.onScan = nil
	st := e.state(t)
	if st.KeepEnd[0] != 1200 || st.PendingKeep[0] == nil || *st.PendingKeep[0] != 3000 {
		t.Fatalf("상태 %+v pending %v", st, st.PendingKeep[0])
	}
	mustOK(t, e.run(t))
	st = e.state(t)
	if st.KeepEnd[0] != 3000 || st.PendingKeep[0] != nil {
		t.Fatalf("상태 %+v", st)
	}
}

// 진행 중인 되짚기가 있으면 범위를 이어 합치고 처음부터 다시 훑는다.
// 되짚기를 한 묶음 진행시킨 뒤(bf_cursor_height >= 0) 멈추고, 새 범위의 이벤트를 그 진행 높이 이하에 둔다.
func TestPendingKeepMergesInterruptedBackfill(t *testing.T) {
	f := newFake(20)
	f.recv(3, 0, 995, "tx-1", 0, 1000)
	f.recv(7, 0, 1500, "tx-2", 0, 2000)
	f.recv(2, 0, 3000, "tx-3", 0, 3000) // 합친 범위(1996~3990)에만 들어오는 번호, 되짚기 진행 높이(3) 이하
	e := newEnv(t, f, 4)
	// scanblocks 호출: 본 훑기 0~3, 되짚기 0~3, 본 훑기 4~7, 되짚기 0~3(넷째), 되짚기 4~7(다섯째 = 실패)
	f.scanErrs = []error{nil, nil, nil, nil, &corerpcErr}
	mustErr(t, e, e.run(t), "boom")
	st := e.state(t)
	if st.Backfill == nil || st.WindowEnd[0] != 2500 || st.Backfill.CursorHeight != 3 || st.Backfill.TargetHeight != 7 {
		t.Fatalf("중간 상태 %+v bf %+v", st, st.Backfill)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos WHERE idx=3000`); n != 0 {
		t.Fatal("넓히기 전에 찾았다")
	}
	setPending(t, e, 0, 3000)
	r := e.run(t)
	mustOK(t, r)
	st = e.state(t)
	if st.Backfill != nil || st.KeepEnd[0] != 3010 || st.WindowEnd[0] != 3990 || st.PendingKeep[0] != nil {
		t.Fatalf("끝 상태 %+v", st)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos`); n != 3 {
		t.Fatalf("utxos %d (되짚기를 처음부터 다시 훑지 않았다)", n)
	}
	var sawMerged bool
	for _, p := range r.Passes {
		if p.Kind == "backfill" && p.External != nil && *p.External == [2]int{1996, 3990} && p.FromHeight == 0 {
			sawMerged = true
		}
	}
	if !sawMerged {
		t.Fatalf("합친 범위가 높이 0부터 훑지 않았다: %+v", r.Passes)
	}
}

// 3단계에서 넓힌 되짚기가 있을 때 4단계가 재조직으로 되돌린다.
func TestPendingKeepThenReorgRollback(t *testing.T) {
	f := newFake(20)
	e := newEnv(t, f, 10)
	mustOK(t, e.run(t)) // 기준점 9, 19, 20
	f.recv(5, 0, 2000, "tx-old", 0, 7000)
	setPending(t, e, 0, 2600)
	f.reorgFrom(15, 25) // 해시 20, 19가 바뀌고 9는 그대로 -> r = 9
	f.recv(22, 0, 2100, "tx-new", 0, 8000)
	// 되돌린 직후 첫 되짚기 묶음을 실패시켜 DB를 들여다본다.
	f.scanErrs = []error{&corerpcErr}
	failed := e.run(t)
	mustErr(t, e, failed, "boom")
	if failed.ReorgRollbackTo == nil || *failed.ReorgRollbackTo != 9 {
		t.Fatalf("재조직으로 되돌린 높이 = %v, 9를 기대함", failed.ReorgRollbackTo)
	}
	st := e.state(t)
	if st.KeepEnd[0] != 2600 || st.WindowEnd[0] != 3590 || st.PendingKeep[0] != nil || st.CursorHeight != 9 ||
		st.Backfill == nil || st.Backfill.TargetHeight > 9 || st.Backfill.CursorHeight != -1 {
		t.Fatalf("되돌린 직후 상태 %+v bf %+v", st, st.Backfill)
	}
	r := e.run(t)
	mustOK(t, r)
	st = e.state(t)
	if st.KeepEnd[0] < 2600 || st.WindowEnd[0] != 3590 || st.CursorHeight != 25 || st.Backfill != nil || st.PendingKeep[0] != nil {
		t.Fatalf("상태 %+v", st)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos WHERE (idx=2000 AND value_sats=7000) OR (idx=2100 AND value_sats=8000)`); n != 2 {
		t.Fatalf("새 범위 이벤트를 찾지 못했다: %d", n)
	}
	var back bool
	for _, p := range r.Passes {
		if p.Kind == "backfill" && p.External != nil && *p.External == [2]int{1000, 3590} {
			back = true
			if p.ToHeight > 9 {
				t.Fatalf("되짚기 목표가 r 이하로 줄지 않았다: %+v", r.Passes)
			}
		}
	}
	if !back {
		t.Fatalf("되짚기 항목이 없다: %+v", r.Passes)
	}
}

// 2단계 뒤, 3단계가 저장하기 전에 취소된다(탐색 창 밖 주소를 파생하는 호출에서). 마지막 파생(end 3590)에서 취소하는
// 경우는 저장 직전의 취소 확인만 막을 수 있다.
func TestPendingKeepCancelledBeforeStep3(t *testing.T) {
	for _, at := range []int{2600, 3590} {
		t.Run(fmt.Sprint("end", at), func(t *testing.T) {
			f := newFake(20)
			e := newEnv(t, f, 10)
			mustOK(t, e.run(t))
			setPending(t, e, 0, 2600)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f.onDerive = func(start, end int) {
				if start >= 1000 && end == at {
					cancel()
				}
			}
			r := e.runCtx(t, ctx, e.id)
			f.onDerive = nil
			if r.Result == nil || *r.Result != "cancelled" {
				t.Fatalf("결과 %s", strs(r.Result))
			}
			st := e.state(t)
			if st.PendingKeep[0] == nil || *st.PendingKeep[0] != 2600 || st.KeepEnd[0] != 9 || st.WindowEnd[0] != 999 || st.Backfill != nil {
				t.Fatalf("상태 %+v", st)
			}
			if n := e.n(t, `SELECT count(*) FROM addresses WHERE branch=0`); n != 10 {
				t.Fatalf("addresses %d", n)
			}
			mustOK(t, e.run(t))
			if st = e.state(t); st.KeepEnd[0] != 2600 || st.PendingKeep[0] != nil {
				t.Fatalf("다음 실행 뒤 %+v", st)
			}
		})
	}
}

// 넓히지 않은 주소 체인의 진행 중 되짚기는 그대로 옮겨 담고 처음부터 다시 훑는다.
func TestPendingKeepKeepsOtherBranchBackfill(t *testing.T) {
	f := newFake(20)
	f.recv(5, 0, 995, "tx-1", 0, 1000)
	f.recv(6, 0, 1400, "tx-2", 0, 2000) // 되짚기 범위 안, 진행 높이(3)보다 높다
	e := newEnv(t, f, 4)
	// scanblocks: 본 훑기 0~3, 본 훑기 4~7, 되짚기 0~3, 되짚기 4~7(넷째 = 실패)
	f.scanErrs = []error{nil, nil, nil, &corerpcErr}
	mustErr(t, e, e.run(t), "boom")
	st := e.state(t)
	if st.Backfill == nil || st.Backfill.CursorHeight != 3 || st.Backfill.From[0] == nil || st.Backfill.From[1] != nil {
		t.Fatalf("중간 상태 %+v bf %+v", st, st.Backfill)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos WHERE idx=1400`); n != 0 {
		t.Fatal("미리 찾았다")
	}
	setPending(t, e, 1, 1200)
	r := e.run(t)
	mustOK(t, r)
	if n := e.n(t, `SELECT count(*) FROM utxos WHERE idx=1400`); n != 1 {
		t.Fatal("옮겨 담은 주소 체인 0 되짚기가 이벤트를 찾지 못했다")
	}
	var both bool
	for _, p := range r.Passes {
		if p.Kind == "backfill" && p.FromHeight == 0 && p.External != nil && *p.External == [2]int{1000, 1995} &&
			p.Internal != nil && *p.Internal == [2]int{1000, 2190} {
			both = true
		}
	}
	if !both {
		t.Fatalf("external과 internal이 함께 있는 항목이 없다: %+v", r.Passes)
	}
	if st = e.state(t); st.Backfill != nil || st.KeepEnd[1] != 1200 || st.PendingKeep[1] != nil {
		t.Fatalf("끝 상태 %+v", st)
	}
}

// 잔돈 주소 체인의 pending이 창을 넓히고 internal 되짚기를 일으킨다.
func TestPendingKeepInternalBranch(t *testing.T) {
	f := newFake(20)
	f.recv(3, 1, 1100, "tx-int", 0, 5000)
	e := newEnv(t, f, 10)
	mustOK(t, e.run(t))
	setPending(t, e, 1, 1200)
	r := e.run(t)
	mustOK(t, r)
	st := e.state(t)
	if st.KeepEnd != [2]int{9, 1200} || st.WindowEnd != [2]int{999, 2190} || st.PendingKeep != [2]*int{} || st.Backfill != nil {
		t.Fatalf("상태 %+v", st)
	}
	in := [2]int{1000, 2190}
	if want := []store.Pass{{Kind: "backfill", Internal: &in, FromHeight: 0, ToHeight: 20}}; !reflect.DeepEqual(r.Passes, want) {
		t.Fatalf("passes = %+v", r.Passes)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos WHERE branch=1 AND idx=1100`); n != 1 {
		t.Fatal("잔돈 이벤트를 찾지 못했다")
	}
	if n := e.n(t, `SELECT count(*) FROM addresses WHERE branch=1`); n != 1201 {
		t.Fatalf("addresses %d", n)
	}
}

var corerpcErr = corerpc.Error{Method: "scanblocks", Kind: corerpc.KindRPC, Code: -1, Message: "boom"}

// PRD 6.5.3절 3단계: keep_end가 늘지 않은 주소 체인은 되짚기 도중 끝난 실행이 남긴 keep_end > window_end - 500 상태여도
// 이 단계에서 넓히지 않는다. 남은 되짚기를 마칠 때 넓힌다.
func TestPendingKeepDoesNotWidenUnchangedBranch(t *testing.T) {
	f := newFake(20)
	f.recv(5, 0, 995, "tx-1", 0, 1000)  // 본 훑기가 창을 1995로 넓힌다(되짚기 목표 7)
	f.recv(2, 0, 1500, "tx-2", 0, 2000) // 되짚기 첫 묶음이 keep_end_0을 1510으로 올린다(> 1995 - 500)
	e := newEnv(t, f, 4)
	// scanblocks: 본 훑기 0~3, 본 훑기 4~7, 되짚기 0~3, 되짚기 4~7(넷째 = 실패)
	f.scanErrs = []error{nil, nil, nil, &corerpcErr}
	mustErr(t, e, e.run(t), "boom")
	st := e.state(t)
	if st.Backfill == nil || st.Backfill.CursorHeight != 3 || st.KeepEnd[0] != 1510 || st.WindowEnd[0] != 1995 {
		t.Fatalf("중간 상태 %+v bf %+v", st, st.Backfill)
	}
	setPending(t, e, 1, 1200)
	// 3단계 뒤 첫 scanblocks를 실패시켜 3단계가 저장한 상태를 본다.
	f.scanErrs = []error{&corerpcErr}
	mustErr(t, e, e.run(t), "boom")
	st = e.state(t)
	if st.KeepEnd != [2]int{1510, 1200} || st.WindowEnd != [2]int{1995, 2190} || st.PendingKeep[1] != nil {
		t.Fatalf("keep_end가 늘지 않은 주소 체인을 넓혔다: 상태 %+v", st)
	}
	if st.Backfill == nil || st.Backfill.From[0] == nil || *st.Backfill.To[0] != 1995 || st.Backfill.To[1] == nil || *st.Backfill.To[1] != 2190 {
		t.Fatalf("되짚기 범위 %+v", st.Backfill)
	}
	// 남은 되짚기를 마칠 때 주소 체인 0이 넓어진다.
	mustOK(t, e.run(t))
	st = e.state(t)
	if st.Backfill != nil || st.WindowEnd[0] != 2500 || st.WindowEnd[1] != 2190 {
		t.Fatalf("끝 상태 %+v", st)
	}
}
