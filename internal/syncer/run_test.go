package syncer

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"watchdog-wallet/internal/corerpc"
	"watchdog-wallet/internal/store"
)

func mustOK(t *testing.T, r store.Run) {
	t.Helper()
	if r.Result == nil || *r.Result != "ok" {
		t.Fatalf("실행 결과가 ok가 아니다: %s / %s", strs(r.Result), strs(r.Error))
	}
}

func mustErr(t *testing.T, e *env, r store.Run, want string) {
	t.Helper()
	if r.Result == nil || *r.Result != "error" || r.Error == nil || !strings.Contains(*r.Error, want) {
		t.Fatalf("error와 %q를 기대했다: %s / %s", want, strs(r.Result), strs(r.Error))
	}
	st, err := store.GetSyncState(context.Background(), e.st.DB(), e.id)
	if err != nil || st.LastError == nil || *st.LastError != *r.Error {
		t.Fatalf("last_error가 채워지지 않았다: %v %v", st.LastError, err)
	}
}

func TestFirstSync(t *testing.T) {
	f := newFake(24)
	f.recv(5, 0, 0, "tx-a", 0, 100000)
	f.spend(12, 0, 0, "tx-a", 0, "tx-b", 100000)
	f.recv(12, 1, 2, "tx-b", 1, 60000)
	e := newEnv(t, f, 10)
	r := e.run(t)
	mustOK(t, r)
	if want := []store.Pass{{Kind: "scan", FromHeight: 0, ToHeight: 24}}; !reflect.DeepEqual(r.Passes, want) {
		t.Fatalf("passes = %+v", r.Passes)
	}
	if r.StartHeight != 0 || r.EndHeight == nil || *r.EndHeight != 24 || r.Resumed {
		t.Fatalf("실행 행: %+v", r)
	}
	st, _ := store.GetSyncState(context.Background(), e.st.DB(), e.id)
	if st.CursorHeight != 24 || st.CursorHash == nil || *st.CursorHash != "hash-24" || st.FirstSyncedAt == nil || st.LastError != nil {
		t.Fatalf("상태: %+v", st)
	}
	if st.KeepEnd != [2]int{10, 12} || st.WindowEnd != [2]int{999, 999} || st.Backfill != nil {
		t.Fatalf("keep/window: %+v", st)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos`); n != 2 {
		t.Fatalf("utxos %d", n)
	}
	if n := e.n(t, `SELECT count(*) FROM spends`); n != 1 {
		t.Fatalf("spends %d", n)
	}
	if n := e.n(t, `SELECT count(*) FROM transactions`); n != 2 {
		t.Fatalf("transactions %d", n)
	}
	if n := e.n(t, `SELECT count(*) FROM transactions WHERE txid='tx-b' AND received_sats=60000 AND sent_sats=100000 AND block_height=12 AND block_time=1012`); n != 1 {
		t.Fatal("tx-b 거래 묶음이 틀리다")
	}
	if n := e.n(t, `SELECT count(*) FROM sync_anchors`); n != 3 { // 9, 19, 24
		t.Fatalf("anchors %d", n)
	}
	if n := e.n(t, `SELECT count(*) FROM addresses WHERE branch=0`); n != 11 {
		t.Fatalf("addresses 0: %d", n)
	}
	if n := e.n(t, `SELECT count(*) FROM addresses WHERE branch=1`); n != 13 {
		t.Fatalf("addresses 1: %d", n)
	}
}

func TestKeepEndNoUsage(t *testing.T) {
	f := newFake(3)
	e := newEnv(t, f, 10)
	mustOK(t, e.run(t))
	st, _ := store.GetSyncState(context.Background(), e.st.DB(), e.id)
	if st.KeepEnd != [2]int{9, 9} {
		t.Fatalf("keep %v", st.KeepEnd)
	}
	if n := e.n(t, `SELECT count(*) FROM addresses`); n != 20 {
		t.Fatalf("addresses %d", n)
	}
}

// 어떤 (주소 체인, 번호, 높이)도 두 번 훑지 않았는지 본다.
func assertNoDoubleScan(t *testing.T, scans []scanReq) {
	t.Helper()
	for i := range scans {
		for j := i + 1; j < len(scans); j++ {
			if scans[i].start > scans[j].end || scans[j].start > scans[i].end {
				continue
			}
			for _, a := range scans[i].objs {
				for _, b := range scans[j].objs {
					if a.Desc == b.Desc && a.Range[0] <= b.Range[1] && b.Range[0] <= a.Range[1] {
						t.Fatalf("두 번 훑었다: %+v / %+v", scans[i], scans[j])
					}
				}
			}
		}
	}
}

func TestWindowWidenAndBackfill(t *testing.T) {
	for _, batch := range []int{10, 4, 1} {
		t.Run(fmt.Sprint("batch", batch), func(t *testing.T) {
			f := newFake(20)
			f.recv(3, 0, 995, "tx-1", 0, 1000)
			f.recv(7, 0, 1500, "tx-2", 0, 2000)
			e := newEnv(t, f, batch)
			r := e.run(t)
			mustOK(t, r)
			st, _ := store.GetSyncState(context.Background(), e.st.DB(), e.id)
			if st.KeepEnd != [2]int{1510, 9} || st.WindowEnd != [2]int{2500, 999} || st.Backfill != nil {
				t.Fatalf("상태 %+v", st)
			}
			if n := e.n(t, `SELECT count(*) FROM utxos`); n != 2 {
				t.Fatalf("utxos %d", n)
			}
			if n := e.n(t, `SELECT count(*) FROM addresses WHERE branch=0`); n != 1511 {
				t.Fatalf("addresses %d", n)
			}
			if n := e.n(t, `SELECT count(*) FROM sync_anchors`); n == 0 || st.CursorHeight != 20 {
				t.Fatalf("cursor %d", st.CursorHeight)
			}
			assertNoDoubleScan(t, f.scans)
			if batch == 10 {
				ext1 := [2]int{1000, 1995}
				ext2 := [2]int{1996, 2500}
				want := []store.Pass{
					{Kind: "scan", FromHeight: 0, ToHeight: 9},
					{Kind: "backfill", External: &ext1, FromHeight: 0, ToHeight: 9},
					{Kind: "backfill", External: &ext2, FromHeight: 0, ToHeight: 9},
					{Kind: "scan", FromHeight: 10, ToHeight: 20},
				}
				if !reflect.DeepEqual(r.Passes, want) {
					t.Fatalf("passes = %+v", r.Passes)
				}
			}
			// 모든 높이를 모든 주소 번호로 한 번씩 덮었는지: 0..20 x 주소 체인 0 0..2500
			covered := make([]int, 21)
			for _, s := range f.scans {
				for _, o := range s.objs {
					if o.Desc != "desc-0" {
						continue
					}
					for h := s.start; h <= s.end; h++ {
						covered[h] += o.Range[1] - o.Range[0] + 1
					}
				}
			}
			for h, c := range covered {
				if c != 2501 {
					t.Fatalf("높이 %d의 덮은 번호 수 %d", h, c)
				}
			}
		})
	}
}

func TestBackfillResumeAfterInterrupt(t *testing.T) {
	f := newFake(20)
	f.recv(3, 0, 995, "tx-1", 0, 1000)
	f.recv(7, 0, 1500, "tx-2", 0, 2000)
	e := newEnv(t, f, 4)
	// 두 번째 scanblocks(되짚기 첫 묶음) 직전에 실패시킨다.
	f.scanErrs = []error{nil, &corerpc.Error{Method: "scanblocks", Kind: corerpc.KindRPC, Code: -1, Message: "boom"}}
	r := e.run(t)
	mustErr(t, e, r, "scanblocks 실패: 코드 -1, boom")
	st, _ := store.GetSyncState(context.Background(), e.st.DB(), e.id)
	if st.Backfill == nil || st.WindowEnd[0] != 1995 || st.CursorHeight != 3 {
		t.Fatalf("중간 상태 %+v", st)
	}
	f.mu.Lock()
	first := len(f.scans)
	f.mu.Unlock()
	r = e.run(t)
	mustOK(t, r)
	if !r.Resumed || r.StartHeight != 4 {
		t.Fatalf("시작 높이 %d", r.StartHeight)
	}
	// 실패한 요청은 처리되지 않았으니 빼고 본다
	assertNoDoubleScan(t, append(append([]scanReq(nil), f.scans[:first-1]...), f.scans[first:]...))
	st, _ = store.GetSyncState(context.Background(), e.st.DB(), e.id)
	if st.KeepEnd[0] != 1510 || st.WindowEnd[0] != 2500 || st.Backfill != nil {
		t.Fatalf("끝 상태 %+v", st)
	}
}

func TestSecondRunStartsAfterCursor(t *testing.T) {
	f := newFake(9)
	f.recv(2, 0, 0, "tx-1", 0, 5)
	e := newEnv(t, f, 100)
	mustOK(t, e.run(t))
	n := len(f.scans)
	r := e.run(t)
	mustOK(t, r)
	if len(f.scans) != n || len(r.Passes) != 0 || r.StartHeight != 10 {
		t.Fatalf("새 블록이 없는데 훑었다: %d %+v %d", len(f.scans)-n, r.Passes, r.StartHeight)
	}
	f.extend(3)
	f.recv(11, 0, 1, "tx-2", 0, 7)
	r = e.run(t)
	mustOK(t, r)
	last := f.scans[len(f.scans)-1]
	if len(f.scans) != n+1 || last.start != 10 || last.end != 12 {
		t.Fatalf("scan 요청 %+v", f.scans[n:])
	}
	if want := []store.Pass{{Kind: "scan", FromHeight: 10, ToHeight: 12}}; !reflect.DeepEqual(r.Passes, want) {
		t.Fatalf("passes %+v", r.Passes)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos`); n != 2 {
		t.Fatalf("utxos %d", n)
	}
}

func TestUnknownAddressEvent(t *testing.T) {
	f := newFake(5)
	h := int64(2)
	f.events[2] = []corerpc.ActivityEvent{{Type: "receive", AmountSats: 1, BlockHash: f.hashes[2], Height: &h, Address: "stranger", TxID: "t", Vout: 0}}
	e := newEnv(t, f, 100)
	r := e.run(t)
	mustErr(t, e, r, "주소 표에 없는")
	if strings.Contains(*r.Error, "stranger") {
		t.Fatal("오류 문구에 주소가 들어 있다")
	}
	if n := e.n(t, `SELECT count(*) FROM utxos`); n != 0 {
		t.Fatal("저장되면 안 된다")
	}
}

func TestScanFailures(t *testing.T) {
	f := newFake(5)
	f.notCompleted = true
	e := newEnv(t, f, 100)
	mustErr(t, e, e.run(t), "scanblocks")

	busy := &corerpc.Error{Method: "scanblocks", Kind: corerpc.KindRPC, Code: -8, Message: "Scan already in progress, use action \"abort\" or \"status\""}
	f = newFake(5)
	f.scanErrs = []error{busy}
	e = newEnv(t, f, 100)
	mustOK(t, e.run(t))
	if len(f.scans) != 2 {
		t.Fatalf("재시도 수 %d", len(f.scans))
	}

	f = newFake(5)
	f.scanErrs = []error{busy, busy}
	e = newEnv(t, f, 100)
	mustErr(t, e, e.run(t), "Scan already in progress")
	if len(f.scans) != 2 {
		t.Fatalf("한 번만 다시 불러야 한다: %d", len(f.scans))
	}
}

func TestNodeChecks(t *testing.T) {
	f := newFake(2)
	f.chain = "main"
	e := newEnv(t, f, 10)
	mustErr(t, e, e.run(t), "chain이 main")

	f = newFake(2)
	f.index = false
	e = newEnv(t, f, 10)
	mustErr(t, e, e.run(t), "blockfilterindex=1")

	f = newFake(2)
	f.version = 280000
	e = newEnv(t, f, 10)
	mustErr(t, e, e.run(t), "getdescriptoractivity가 없다")

	f = newFake(2)
	e = newEnv(t, f, 10)
	e.o.Node = func(context.Context) (Node, error) { return nil, ErrNoRPC }
	mustErr(t, e, e.run(t), "먼저 설정에서 RPC를 저장한다")
}

func TestMissingAccountSkipped(t *testing.T) {
	f := newFake(2)
	e := newEnv(t, f, 10)
	e.o.runAccount(context.Background(), 999, "manual", hooks{})
	if n := e.n(t, `SELECT count(*) FROM sync_runs`); n != 0 {
		t.Fatal("실행 행이 생겼다")
	}
}

func TestContextCancel(t *testing.T) {
	f := newFake(2)
	f.gate = make(chan struct{})
	f.entered = make(chan struct{}, 1)
	e := newEnv(t, f, 10)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan store.Run, 1)
	go func() { done <- e.runCtx(t, ctx, e.id) }()
	<-f.entered
	cancel()
	r := <-done
	if r.Result == nil || *r.Result != "cancelled" || r.FinishedAt == nil || r.Error != nil {
		t.Fatalf("실행 행이 cancelled로 끝나야 한다: %+v", r)
	}
	if st, _ := store.GetSyncState(context.Background(), e.st.DB(), e.id); st.LastError != nil {
		t.Fatal("last_error를 건드렸다")
	}
}

func TestDescribeErr(t *testing.T) {
	got := describeErr(fmt.Errorf("x: %w", &corerpc.Error{Method: "scanblocks", Kind: corerpc.KindRPC, Code: -8, Message: "m"}))
	if got != "scanblocks 실패: 코드 -8, m" {
		t.Fatal(got)
	}
	if !errors.Is(ErrNoRPC, ErrNoRPC) {
		t.Fatal()
	}
}

func TestBatchBlockGoneIsReorg(t *testing.T) {
	rpc := func(m string, code int, msg string) error {
		return &corerpc.Error{Method: m, Kind: corerpc.KindRPC, Code: code, Message: msg}
	}
	cases := map[string]func(f *fakeNode){
		"hash before": func(f *fakeNode) {
			f.failHash = map[int64]error{5: rpc("getblockhash", -8, "Block height out of range")}
		},
		"header":     func(f *fakeNode) { f.failHeader = rpc("getblockheader", -5, "Block not found") },
		"activity":   func(f *fakeNode) { f.failActivity = rpc("getdescriptoractivity", -8, "Block is not in main chain") },
		"hash after": func(f *fakeNode) { f.failHashAfterScan = rpc("getblockhash", -8, "Block height out of range") },
	}
	for name, set := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFake(5)
			f.recv(2, 0, 0, "tx", 0, 1)
			set(f)
			e := newEnv(t, f, 100)
			r := e.run(t)
			mustErr(t, e, r, msgReorgLimit)
			if n := e.n(t, `SELECT count(*) FROM utxos`); n != 0 {
				t.Fatal("버린 묶음이 저장됐다")
			}
		})
	}
}

// 묶음을 다 돈 뒤 getblockcount를 다시 조회해 늘었으면 이어 훑는다(6.5.3절 7단계).
func TestTipGrowsDuringRun(t *testing.T) {
	f := newFake(9)
	e := newEnv(t, f, 5)
	f.onCount = func(f *fakeNode, n int) {
		if n == 2 {
			f.extend(4)
			f.recv(12, 0, 0, "tx-a", 0, 5)
		}
	}
	r := e.run(t)
	mustOK(t, r)
	if *r.EndHeight != 13 || r.ReorgRollbackTo != nil {
		t.Fatalf("end %d", *r.EndHeight)
	}
	if want := []store.Pass{{Kind: "scan", FromHeight: 0, ToHeight: 13}}; !reflect.DeepEqual(r.Passes, want) {
		t.Fatalf("passes %+v", r.Passes)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos`); n != 1 {
		t.Fatalf("utxos %d", n)
	}
}

// 되짚기 도중 끊긴 첫 동기화는 저장된 cursor_height와 bf_*에서 이어 간다(PRD 6.5.12절).
// 남은 되짚기부터 마치고, 이미 훑은 구간을 다시 훑지 않으며, resumed가 1이다.
func TestResumeMidBackfill(t *testing.T) {
	f := newFake(20)
	f.recv(3, 0, 995, "tx-1", 0, 1000)
	f.recv(7, 0, 1500, "tx-2", 0, 2000)
	e := newEnv(t, f, 2)
	// 본 훑기 0~1, 2~3(탐색 창이 넓어짐), 되짚기 0~1은 성공, 되짚기 2~3에서 끊긴다.
	boom := &corerpc.Error{Method: "scanblocks", Kind: corerpc.KindRPC, Code: -1, Message: "boom"}
	f.scanErrs = []error{nil, nil, nil, boom}
	mustErr(t, e, e.run(t), "scanblocks 실패")
	st, _ := store.GetSyncState(context.Background(), e.st.DB(), e.id)
	if st.Backfill == nil || st.Backfill.CursorHeight != 1 || st.Backfill.TargetHeight != 3 || st.CursorHeight != 3 || st.FirstSyncedAt != nil {
		t.Fatalf("끊긴 상태 %+v bf %+v", st, st.Backfill)
	}
	f.mu.Lock()
	first := len(f.scans)
	orderBefore := len(f.order)
	f.mu.Unlock()

	r := e.run(t)
	mustOK(t, r)
	if !r.Resumed || r.StartHeight != 4 {
		t.Fatalf("resumed %v, 시작 높이 %d", r.Resumed, r.StartHeight)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	// 이어 가는 실행의 첫 scanblocks보다 앞서 getblockhash(체크포인트 높이 3)를 불러야 한다(6.5.3절 4).
	hashAt, scanAt := -1, -1
	for i, c := range f.order[orderBefore:] {
		if c == "hash:3" && hashAt < 0 {
			hashAt = i
		}
		if c == "scan" && scanAt < 0 {
			scanAt = i
		}
	}
	if hashAt < 0 || scanAt < 0 || hashAt > scanAt {
		t.Fatalf("체크포인트 해시 확인이 첫 scanblocks보다 앞서야 한다: hash %d, scan %d, 순서 %v", hashAt, scanAt, f.order[orderBefore:])
	}
	got := f.scans[first]
	if got.start != 2 || got.end != 3 || len(got.objs) != 1 || got.objs[0].Range != [2]int{1000, 1995} {
		t.Fatalf("이어 가는 첫 요청은 남은 되짚기 2~3이어야 한다: %+v", got)
	}
	assertNoDoubleScan(t, append(append([]scanReq(nil), f.scans[:first-1]...), f.scans[first:]...))
}
