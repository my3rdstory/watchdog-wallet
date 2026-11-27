package syncer

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"watchdog-wallet/internal/corerpc"
	"watchdog-wallet/internal/store"
)

func nullRows(t *testing.T, e *env) (utxos, spends int) {
	t.Helper()
	return e.n(t, `SELECT count(*) FROM utxos WHERE block_height IS NULL`),
		e.n(t, `SELECT count(*) FROM spends WHERE block_height IS NULL`)
}

func txCount(t *testing.T, e *env, txid string) int {
	t.Helper()
	return e.n(t, `SELECT (SELECT count(*) FROM utxos WHERE txid=?1) + (SELECT count(*) FROM spends WHERE spend_txid=?1)
 + (SELECT count(*) FROM transactions WHERE txid=?1)`, txid)
}

// 멤풀 receive와 확정 출력을 쓰는 멤풀 spend가 NULL 행으로 들어가고 잔액과 목록이 맞는다.
func TestMempoolReceiveAndSpend(t *testing.T) {
	f := newFake(9)
	f.recv(5, 0, 0, "tx-a", 0, 100000)
	f.mrecv(1, 0, "tx-m", 0, 40000)
	f.mspend(0, 0, "tx-a", 0, "tx-m", 100000)
	f.mrecv(0, 1, "tx-n", 0, 7000)
	h := int64(3)
	f.mempool = append(f.mempool, corerpc.ActivityEvent{Type: "receive", AmountSats: 1, Height: &h, BlockHash: "x",
		Address: addr(0, 2), TxID: "tx-stray"}) // 블록 해시가 있는 이벤트는 쓰지 않는다
	e := newEnv(t, f, 5)
	r := e.run(t)
	mustOK(t, r)
	if r.Error != nil {
		t.Fatalf("error 칸: %s", *r.Error)
	}
	if u, s := nullRows(t, e); u != 2 || s != 1 {
		t.Fatalf("NULL 행 utxos %d, spends %d", u, s)
	}
	if txCount(t, e, "tx-stray") != 0 {
		t.Fatal("블록 해시가 있는 멤풀 이벤트가 들어갔다")
	}
	b, err := store.AccountBalance(context.Background(), e.st.DB(), e.id)
	if err != nil || b.ConfirmedSats != 0 || b.UnconfirmedSats != 47000 {
		t.Fatalf("잔액 %+v %v", b, err)
	}
	us, err := store.ListUTXOs(context.Background(), e.st.DB(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, u := range us {
		if u.TxID == "tx-a" && u.SpentByMempoolTxID != nil && *u.SpentByMempoolTxID == "tx-m" {
			found = true
		}
	}
	if !found {
		t.Fatalf("쓰는 중인 출력이 없다: %+v", us)
	}
	want := mempoolReq{hashes: []string{}, objs: []corerpc.ScanObject{{Desc: "desc-0", Range: [2]int{0, 999}}, {Desc: "desc-1", Range: [2]int{0, 999}}}}
	if len(f.mreqs) != 1 || !reflect.DeepEqual(f.mreqs[0], want) {
		t.Fatalf("멤풀 호출 %+v", f.mreqs)
	}
	st, _ := store.GetSyncState(context.Background(), e.st.DB(), e.id)
	if st.KeepEnd != [2]int{11, 10} { // 입금 1번, 잔돈 0번 사용
		t.Fatalf("keep_end %+v", st.KeepEnd)
	}
	if calls, batches := f.counts["getblockhash"], len(f.scans); calls > 3*batches+3 {
		t.Fatalf("getblockhash %d번, 묶음 %d개", calls, batches)
	}
}

// 다음 실행에서 멤풀 이벤트가 블록으로 옮겨가면 확정 행이 된다.
func TestMempoolMovesToBlock(t *testing.T) {
	f := newFake(9)
	f.recv(5, 0, 0, "tx-a", 0, 100000)
	f.mrecv(1, 0, "tx-m", 0, 40000)
	f.mspend(0, 0, "tx-a", 0, "tx-m", 100000)
	e := newEnv(t, f, 5)
	mustOK(t, e.run(t))
	f.mu.Lock()
	f.extend(1)
	f.confirmMempool(10)
	f.mu.Unlock()
	mustOK(t, e.run(t))
	if u, s := nullRows(t, e); u != 0 || s != 0 {
		t.Fatalf("NULL 행 utxos %d, spends %d", u, s)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos WHERE txid='tx-m' AND block_height=10 AND block_hash='hash-10'`); n != 1 {
		t.Fatal("tx-m 출력이 확정으로 바뀌지 않았다")
	}
	if n := e.n(t, `SELECT count(*) FROM spends WHERE spend_txid='tx-m' AND block_height=10`); n != 1 {
		t.Fatal("지출이 확정으로 바뀌지 않았다")
	}
	if n := e.n(t, `SELECT count(*) FROM transactions WHERE block_height IS NULL`); n != 0 {
		t.Fatalf("미확인 거래 묶음 %d", n)
	}
}

// RBF: 멤풀의 T1이 T2로 바뀌면 T1은 어느 표에도 없다. T1을 본 뒤 T2가 바로 블록에 들어가도 같다.
func TestMempoolRBF(t *testing.T) {
	t.Run("T2 in mempool", func(t *testing.T) {
		f := newFake(9)
		f.mrecv(0, 2, "t1", 0, 5000)
		e := newEnv(t, f, 5)
		mustOK(t, e.run(t))
		if txCount(t, e, "t1") == 0 {
			t.Fatal("t1이 들어가지 않았다")
		}
		f.mu.Lock()
		f.mempool = nil
		f.mrecv(0, 2, "t2", 0, 4900)
		f.mu.Unlock()
		mustOK(t, e.run(t))
		if txCount(t, e, "t1") != 0 || txCount(t, e, "t2") == 0 {
			t.Fatalf("t1 %d, t2 %d", txCount(t, e, "t1"), txCount(t, e, "t2"))
		}
	})
	// 6.5.4절 6단계: 멤풀의 T1이 쓰던 출력 P를 T2가 새 블록에서 쓴다. 멤풀에서 본 T1은 남지 않는다.
	t.Run("T2 in block", func(t *testing.T) {
		f := newFake(9)
		f.recv(5, 0, 0, "tx-a", 0, 100000)
		f.mspend(0, 0, "tx-a", 0, "t1", 100000)
		f.mrecv(1, 0, "t1", 0, 40000)
		e := newEnv(t, f, 5)
		mustOK(t, e.run(t))
		if n := e.n(t, `SELECT count(*) FROM spends WHERE prev_txid='tx-a' AND spend_txid='t1' AND block_height IS NULL`); n != 1 {
			t.Fatal("멤풀 지출이 없다")
		}
		f.mu.Lock()
		f.mempool = nil
		f.extend(1)
		f.spend(10, 0, 0, "tx-a", 0, "t2", 100000)
		f.recv(10, 1, 1, "t2", 0, 30000)
		f.mu.Unlock()
		mustOK(t, e.run(t))
		if n := e.n(t, `SELECT count(*) FROM spends WHERE prev_txid='tx-a' AND prev_vout=0 AND spend_txid='t2' AND block_height=10`); n != 1 {
			t.Fatal("(tx-a,0) 지출이 t2의 확정 행이 아니다")
		}
		if n := e.n(t, `SELECT count(*) FROM spends WHERE prev_txid='tx-a'`); n != 1 {
			t.Fatalf("(tx-a,0) 지출 행 %d개", n)
		}
		if txCount(t, e, "t1") != 0 || txCount(t, e, "t2") == 0 {
			t.Fatalf("t1 %d, t2 %d", txCount(t, e, "t1"), txCount(t, e, "t2"))
		}
		b, err := store.AccountBalance(context.Background(), e.st.DB(), e.id)
		if err != nil || b.ConfirmedSats != 30000 || b.UnconfirmedSats != 0 {
			t.Fatalf("잔액 %+v %v", b, err)
		}
	})
}

// 재조직으로 블록의 거래가 멤풀로 돌아가면 되돌린 뒤 NULL 행으로 있다.
func TestMempoolAfterReorgReturnsTx(t *testing.T) {
	f := newFake(9)
	f.recv(9, 0, 0, "tx-r", 0, 1000)
	e := newEnv(t, f, 5)
	mustOK(t, e.run(t))
	f.mu.Lock()
	f.hashes = f.hashes[:9] // 끝 블록을 무효로 한다
	delete(f.events, 9)
	f.mrecv(0, 0, "tx-r", 0, 1000)
	f.mu.Unlock()
	r := e.run(t)
	mustOK(t, r)
	if r.ReorgRollbackTo == nil || *r.ReorgRollbackTo != 4 {
		t.Fatalf("reorg_rollback_to %v", r.ReorgRollbackTo)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos WHERE txid='tx-r' AND block_height IS NULL`); n != 1 {
		t.Fatal("tx-r이 NULL 행으로 없다")
	}
	if n := e.n(t, `SELECT count(*) FROM transactions WHERE txid='tx-r' AND block_height IS NULL`); n != 1 {
		t.Fatal("tx-r 거래 묶음이 미확인이 아니다")
	}
}

// 멤풀 이벤트를 받은 뒤 새 블록이 보이면 반영하지 않고 본 훑기로 돌아간다. 세 번 돌아간 뒤에는 그대로 반영한다.
func TestMempoolTipReturns(t *testing.T) {
	t.Run("once", func(t *testing.T) {
		f := newFake(9)
		f.mrecv(0, 0, "tx-m", 0, 1000)
		calls := 0
		f.onMempool = func(f *fakeNode, ctx context.Context) {
			calls++
			if calls == 1 {
				f.extend(1)
				f.recv(10, 0, 1, "tx-new", 0, 2000)
			}
		}
		e := newEnv(t, f, 5)
		r := e.run(t)
		mustOK(t, r)
		if len(f.mreqs) != 2 {
			t.Fatalf("멤풀 호출 %d번", len(f.mreqs))
		}
		st, _ := store.GetSyncState(context.Background(), e.st.DB(), e.id)
		if st.CursorHeight != 10 || txCount(t, e, "tx-new") == 0 || txCount(t, e, "tx-m") == 0 {
			t.Fatalf("cursor %d", st.CursorHeight)
		}
		if r.ReorgRollbackTo != nil {
			t.Fatal("6으로 돌아가는 것이 되돌리기를 일으켰다")
		}
		// 첫 멤풀 호출과 둘째 사이: 4단계의 getblockhash(9)가 없고, 새 블록 묶음(끝 해시, scan, 끝 해시, 기준 확인) 뒤 8단계 getblockhash(10)이 있다.
		var seg []string
		in := false
		for _, o := range f.order {
			if o == "mempool" {
				if in {
					break
				}
				in = true
				continue
			}
			if in {
				seg = append(seg, o)
			}
		}
		if want := []string{"hash:10", "scan", "hash:10", "hash:9", "hash:10"}; !reflect.DeepEqual(seg, want) {
			t.Fatalf("멤풀 호출 사이의 호출 순서 %v, 기대 %v", seg, want)
		}
	})
	t.Run("always", func(t *testing.T) {
		f := newFake(9)
		f.mrecv(0, 0, "tx-m", 0, 1000)
		f.onMempool = func(f *fakeNode, ctx context.Context) { f.extend(1) }
		e := newEnv(t, f, 5)
		r := e.run(t)
		mustOK(t, r)
		if len(f.mreqs) != 4 {
			t.Fatalf("멤풀 호출 %d번", len(f.mreqs))
		}
		st, _ := store.GetSyncState(context.Background(), e.st.DB(), e.id)
		if st.CursorHeight != 12 || txCount(t, e, "tx-m") == 0 {
			t.Fatalf("cursor %d", st.CursorHeight)
		}
		if r.Error != nil || r.ReorgRollbackTo != nil {
			t.Fatalf("error %v rollback %v", r.Error, r.ReorgRollbackTo)
		}
	})
}

// 멤풀 호출이 실패하면 이전 멤풀 행을 두고 ok로 마치며 error 칸에 적는다. 코어 문구는 로그에 없다.
func TestMempoolCallFailure(t *testing.T) {
	const marker = "MARKER-9c1d"
	f := newFake(9)
	f.mrecv(0, 0, "tx-m", 0, 1000)
	var logs bytes.Buffer
	e := newEnv(t, f, 5)
	e.o.Log = slog.New(slog.NewTextHandler(&logs, nil))
	mustOK(t, e.run(t))
	f.mu.Lock()
	f.mempool = nil
	f.mempoolErrs = []error{rpcErr("getdescriptoractivity", -5, "bad scanobjects "+marker)}
	f.mu.Unlock()
	r := e.run(t)
	mustOK(t, r)
	if r.Error == nil || *r.Error != "멤풀을 반영하지 못했다" {
		t.Fatalf("error 칸 %s", strs(r.Error))
	}
	if txCount(t, e, "tx-m") == 0 {
		t.Fatal("이전 멤풀 행이 지워졌다")
	}
	st, _ := store.GetSyncState(context.Background(), e.st.DB(), e.id)
	if st.LastError != nil {
		t.Fatalf("last_error %s", *st.LastError)
	}
	out := logs.String()
	if strings.Contains(out, marker) || !strings.Contains(out, "rpc_method=getdescriptoractivity") || !strings.Contains(out, "rpc_code=-5") {
		t.Fatalf("로그:\n%s", out)
	}
}

// 멤풀 이벤트로 탐색 창이 넓어지면 되짚기를 마친 뒤 멤풀을 다시 반영한다.
func TestMempoolWidensWindow(t *testing.T) {
	f := newFake(9)
	f.mrecv(0, 995, "tx-m", 0, 1000)
	e := newEnv(t, f, 5)
	r := e.run(t)
	mustOK(t, r)
	st, _ := store.GetSyncState(context.Background(), e.st.DB(), e.id)
	if st.KeepEnd[0] != 1005 || st.WindowEnd != [2]int{1995, 999} || st.Backfill != nil || st.CursorHeight != 9 {
		t.Fatalf("상태 %+v", st)
	}
	if n := e.n(t, `SELECT count(*) FROM addresses WHERE branch=0`); n != 1006 {
		t.Fatalf("주소 %d개", n)
	}
	wantPasses := []store.Pass{{Kind: "scan", FromHeight: 0, ToHeight: 9},
		{Kind: "backfill", External: &[2]int{1000, 1995}, FromHeight: 0, ToHeight: 9}}
	if !reflect.DeepEqual(r.Passes, wantPasses) {
		t.Fatalf("passes %+v", r.Passes)
	}
	if len(f.scans) != 4 || f.scans[2].start != 0 || f.scans[3].end != 9 ||
		!reflect.DeepEqual(f.scans[2].objs, []corerpc.ScanObject{{Desc: "desc-0", Range: [2]int{1000, 1995}}}) {
		t.Fatalf("scans %+v", f.scans)
	}
	if len(f.mreqs) != 2 || !reflect.DeepEqual(f.mreqs[1].objs[0], corerpc.ScanObject{Desc: "desc-0", Range: [2]int{0, 1995}}) {
		t.Fatalf("멤풀 호출 %+v", f.mreqs)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos WHERE txid='tx-m' AND block_height IS NULL`); n != 1 {
		t.Fatal("멤풀 행이 없다")
	}
}

// 멤풀 반영 뒤 마감 확인에서 해시가 다르면 4로 돌아가 되돌리고 다시 훑은 뒤 멤풀을 다시 반영한다.
func TestMempoolFinalCheckMismatch(t *testing.T) {
	for _, failFirst := range []bool{false, true} {
		name := "plain"
		if failFirst {
			name = "first call failed"
		}
		t.Run(name, func(t *testing.T) {
			f := newFake(9)
			f.recv(3, 0, 0, "tx-a", 0, 1000)
			f.recv(8, 0, 1, "tx-old", 0, 2000)
			f.mrecv(0, 2, "tx-m", 0, 500)
			if failFirst {
				f.mempoolErrs = []error{rpcErr("getdescriptoractivity", -1, "x")}
			}
			e := newEnv(t, f, 5)
			calls := 0
			f.onMempool = func(f *fakeNode, ctx context.Context) {
				calls++
				if calls == 1 {
					f.reorgFrom(7, 9) // 체크포인트(9)의 해시가 바뀐다. 7 이상의 이벤트는 사라진다
				}
			}
			r := e.run(t)
			mustOK(t, r)
			if len(f.mreqs) != 2 {
				t.Fatalf("멤풀 호출 %d번", len(f.mreqs))
			}
			if r.ReorgRollbackTo == nil || *r.ReorgRollbackTo != 4 {
				t.Fatalf("reorg_rollback_to %v", r.ReorgRollbackTo)
			}
			if r.Error != nil {
				t.Fatalf("뒤의 반영이 성공했으니 error 칸이 비어야 한다: %s", *r.Error)
			}
			if txCount(t, e, "tx-m") == 0 || txCount(t, e, "tx-old") != 0 {
				t.Fatal("멤풀 행 또는 되돌린 행이 맞지 않다")
			}
			st, _ := store.GetSyncState(context.Background(), e.st.DB(), e.id)
			if st.CursorHash == nil || *st.CursorHash != "alt-9" {
				t.Fatalf("cursor_hash %s", strs(st.CursorHash))
			}
		})
	}
}

// 멤풀 단계 동안 진행 단계는 mempool이다.
func TestMempoolPhase(t *testing.T) {
	f := newFake(9)
	f.mrecv(0, 0, "tx-m", 0, 1000)
	e := newEnv(t, f, 5)
	w := New(e.o)
	var phases []string
	var pcts []float64
	f.onMempool = func(f *fakeNode, ctx context.Context) {
		if r := w.Status().Running; r != nil {
			p := r.Progress()
			phases, pcts = append(phases, p.Phase), append(pcts, p.Percent)
			if p.Backfill != nil {
				phases = append(phases, "backfill-set")
			}
		}
	}
	w.Start(context.Background())
	defer w.Stop()
	w.Request(e.id, "manual")
	waitFor(t, "end", func() bool { return w.Status().Running == nil && lastRunExists(e) })
	if len(phases) != 1 || phases[0] != PhaseMempool || pcts[0] != 100 {
		t.Fatalf("phases %v %v", phases, pcts)
	}
	var run Running
	run.InMempool, run.InBackfill = true, true
	if run.Progress().Phase != PhaseBackfill {
		t.Fatal("되짚기가 앞서야 한다")
	}
}

// 멤풀 단계에서 취소하면 cancelled로 끝나고 멤풀 행은 저장하지 않는다.
func TestMempoolCancel(t *testing.T) {
	t.Run("during call", func(t *testing.T) {
		f := newFake(9)
		f.mrecv(0, 0, "tx-m", 0, 1000)
		ctx, cancel := context.WithCancel(context.Background())
		f.onMempool = func(f *fakeNode, ctx context.Context) { cancel() }
		e := newEnv(t, f, 5)
		r := e.runCtx(t, ctx, e.id)
		if r.Result == nil || *r.Result != "cancelled" || r.Error != nil {
			t.Fatalf("%s / %s", strs(r.Result), strs(r.Error))
		}
		if txCount(t, e, "tx-m") != 0 {
			t.Fatal("멤풀 행이 저장됐다")
		}
	})
	// 멤풀 호출이 취소 뒤에도 성공으로 돌아와도 getblockcount를 부르지 않는다.
	t.Run("before getblockcount", func(t *testing.T) {
		f := newFake(9)
		f.mrecv(0, 0, "tx-m", 0, 1000)
		f.mempoolIgnoresCtx = true
		ctx, cancel := context.WithCancel(context.Background())
		f.onMempool = func(f *fakeNode, ctx context.Context) { cancel() }
		e := newEnv(t, f, 5)
		r := e.runCtx(t, ctx, e.id)
		if r.Result == nil || *r.Result != "cancelled" || r.Error != nil {
			t.Fatalf("%s / %s", strs(r.Result), strs(r.Error))
		}
		if f.blockCalls != 2 { // 본 훑기의 둘뿐이다
			t.Fatalf("getblockcount %d번", f.blockCalls)
		}
		if txCount(t, e, "tx-m") != 0 {
			t.Fatal("멤풀 행이 저장됐다")
		}
	})
	// 창을 넓히는 이벤트: 취소 뒤에는 deriveaddresses를 부르지 않는다.
	t.Run("before deriveaddresses", func(t *testing.T) {
		f := newFake(9)
		f.mrecv(0, 995, "tx-m", 0, 1000)
		ctx, cancel := context.WithCancel(context.Background())
		derived := -1
		f.onCount = func(f *fakeNode, n int) {
			if n == 3 { // 본 훑기가 둘, 멤풀 뒤의 getblockcount가 셋째다
				derived = f.counts["deriveaddresses"]
				cancel()
			}
		}
		e := newEnv(t, f, 5)
		r := e.runCtx(t, ctx, e.id)
		if r.Result == nil || *r.Result != "cancelled" || r.Error != nil {
			t.Fatalf("%s / %s", strs(r.Result), strs(r.Error))
		}
		if derived < 0 || f.counts["deriveaddresses"] != derived {
			t.Fatalf("취소 뒤 deriveaddresses %d번(취소 때 %d번)", f.counts["deriveaddresses"], derived)
		}
		if txCount(t, e, "tx-m") != 0 {
			t.Fatal("멤풀 행이 저장됐다")
		}
	})
}

// ensureDerived는 취소된 ctx로는 deriveaddresses를 부르지 않는다.
func TestEnsureDerivedChecksCancel(t *testing.T) {
	f := newFake(1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := &run{node: f, desc: [2]string{"desc-0", "desc-1"}, idx: map[string][2]int{}}
	if err := r.ensureDerived(ctx, 0, 5); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	if f.counts["deriveaddresses"] != 0 {
		t.Fatal("deriveaddresses를 불렀다")
	}
}

// 표에 없는 주소의 멤풀 이벤트는 실행을 error로 끝낸다.
func TestMempoolUnknownAddress(t *testing.T) {
	f := newFake(9)
	f.mempool = append(f.mempool, corerpc.ActivityEvent{Type: "receive", AmountSats: 1, Address: "stranger", TxID: "tx-x"})
	e := newEnv(t, f, 5)
	mustErr(t, e, e.run(t), "주소 표에 없는 주소")
}

// 마감 확인이 계속 실패하면 4로 돌아가는 세 번을 넘어 error로 끝난다. 멤풀 호출은 네 번이다.
func TestMempoolFinalCheckReturnLimit(t *testing.T) {
	f := newFake(9)
	f.recv(3, 0, 0, "tx-a", 0, 1000)
	f.mrecv(0, 2, "tx-m", 0, 500)
	f.onMempool = func(f *fakeNode, ctx context.Context) { f.reorgFrom(7, 9) } // 호출마다 체크포인트 해시가 바뀐다
	e := newEnv(t, f, 5)
	mustErr(t, e, e.run(t), msgReorgLimit)
	if len(f.mreqs) != 4 {
		t.Fatalf("멤풀 호출 %d번", len(f.mreqs))
	}
}

// 멤풀 이벤트로 넓어진 탐색 창의 되짚기 중 체크포인트 이하 재조직이 오면 4로 돌아가 되돌리고 멤풀을 다시 반영한다.
func TestMempoolBackfillReorg(t *testing.T) {
	f := newFake(9)
	f.mrecv(0, 995, "tx-m", 0, 1000)
	f.onScan = func(f *fakeNode) {
		if len(f.scans) == 3 { // 되짚기 첫 묶음(0~4)을 훑은 직후
			f.reorgFrom(7, 9)
		}
	}
	e := newEnv(t, f, 5)
	r := e.run(t)
	mustOK(t, r)
	if r.ReorgRollbackTo == nil || *r.ReorgRollbackTo != 4 {
		t.Fatalf("reorg_rollback_to %v", r.ReorgRollbackTo)
	}
	if len(f.mreqs) != 2 {
		t.Fatalf("멤풀 호출 %d번", len(f.mreqs))
	}
	if n := e.n(t, `SELECT count(*) FROM utxos WHERE txid='tx-m' AND block_height IS NULL`); n != 1 {
		t.Fatal("마지막 상태에 멤풀 행이 없다")
	}
	st, _ := store.GetSyncState(context.Background(), e.st.DB(), e.id)
	if st.Backfill != nil || st.WindowEnd[0] != 1995 || st.CursorHeight != 9 || st.CursorHash == nil || *st.CursorHash != "alt-9" {
		t.Fatalf("상태 %+v hash %s", st, strs(st.CursorHash))
	}
}
