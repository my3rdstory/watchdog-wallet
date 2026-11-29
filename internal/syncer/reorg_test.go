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

func rpcErr(m string, code int, msg string) error {
	return &corerpc.Error{Method: m, Kind: corerpc.KindRPC, Code: code, Message: msg}
}

func syncState(t *testing.T, e *env) store.SyncState {
	t.Helper()
	st, err := store.GetSyncState(context.Background(), e.st.DB(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func anchorHeights(t *testing.T, e *env) []int64 {
	t.Helper()
	as, err := store.ListAnchors(context.Background(), e.st.DB(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	var out []int64
	for _, a := range as {
		out = append(out, a.Height)
	}
	return out
}

func mustRollbackTo(t *testing.T, r store.Run, want int64) {
	t.Helper()
	if r.ReorgRollbackTo == nil || *r.ReorgRollbackTo != want {
		t.Fatalf("reorg_rollback_to = %v, 기대 %d", r.ReorgRollbackTo, want)
	}
}

func TestReorgRollbackToAnchor(t *testing.T) {
	f := newFake(29)
	f.recv(5, 0, 0, "tx-a", 0, 100000)
	f.recv(25, 0, 3, "tx-b", 0, 4000)
	f.spend(27, 0, 0, "tx-a", 0, "tx-c", 100000)
	f.recv(27, 1, 2, "tx-c", 0, 90000)
	e := newEnv(t, f, 10)
	mustOK(t, e.run(t))
	before := syncState(t, e)
	if before.KeepEnd != [2]int{13, 12} {
		t.Fatalf("keep %v", before.KeepEnd)
	}
	// 멤풀 행
	for _, q := range []string{
		`INSERT INTO utxos(account_id,txid,vout,value_sats,address,branch,idx) VALUES(?, 'tx-m', 0, 5, 'addr-0-4', 0, 4)`,
		`INSERT INTO transactions(account_id,txid,received_sats,sent_sats,net_sats,fee_attempts,first_seen_at) VALUES(?, 'tx-m', 5, 0, 5, 0, '2020-01-01T00:00:00Z')`,
	} {
		if _, err := e.st.DB().Exec(q, e.id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.st.DB().Exec(`UPDATE addresses SET used=1 WHERE address='addr-0-4'`); err != nil {
		t.Fatal(err)
	}

	f.reorgFrom(20, 31)
	f.recv(22, 0, 5, "tx-d", 0, 777)
	r := e.run(t)
	mustOK(t, r)
	mustRollbackTo(t, r, 19)
	if r.StartHeight != 30 || r.EndHeight == nil || *r.EndHeight != 31 {
		t.Fatalf("실행 행: %+v", r)
	}
	// r+1(20)부터 다시 훑었다
	last := f.scans[len(f.scans)-2:]
	if last[0].start != 20 || last[0].end != 29 || last[1].start != 30 || last[1].end != 31 {
		t.Fatalf("scans %+v", last)
	}
	if want := []store.Pass{{Kind: "scan", FromHeight: 20, ToHeight: 31}}; !reflect.DeepEqual(r.Passes, want) {
		t.Fatalf("passes %+v", r.Passes)
	}
	for _, tx := range []string{"tx-b", "tx-c", "tx-m"} {
		if n := e.n(t, `SELECT count(*) FROM transactions WHERE txid=?`, tx); n != 0 {
			t.Fatalf("%s 거래가 남았다", tx)
		}
	}
	if n := e.n(t, `SELECT count(*) FROM utxos WHERE txid IN ('tx-b','tx-c','tx-m')`); n != 0 {
		t.Fatal("utxos가 남았다")
	}
	if n := e.n(t, `SELECT count(*) FROM spends`); n != 0 {
		t.Fatal("spends가 남았다")
	}
	if n := e.n(t, `SELECT count(*) FROM transactions WHERE txid='tx-a' AND sent_sats=0 AND received_sats=100000`); n != 1 {
		t.Fatal("tx-a를 다시 계산하지 못했다")
	}
	if n := e.n(t, `SELECT count(*) FROM transactions WHERE txid='tx-d' AND block_height=22 AND block_time=1022`); n != 1 {
		t.Fatal("재조직 뒤 거래가 없다")
	}
	// 주소 사용 여부: 0/3(사라짐)과 0/4(멤풀)는 0, 0/5(새 거래)는 1
	for a, want := range map[string]int{"addr-0-3": 0, "addr-0-4": 0, "addr-0-5": 1, "addr-0-0": 1} {
		if n := e.n(t, `SELECT used FROM addresses WHERE address=?`, a); n != want {
			t.Fatalf("%s used = %d", a, n)
		}
	}
	st := syncState(t, e)
	if st.CursorHeight != 31 || *st.CursorHash != "alt-31" {
		t.Fatalf("cursor %d %s", st.CursorHeight, strs(st.CursorHash))
	}
	if st.KeepEnd[0] < before.KeepEnd[0] || st.KeepEnd[1] != before.KeepEnd[1] || st.WindowEnd != before.WindowEnd {
		t.Fatalf("keep/window가 줄었다: %v %v", st.KeepEnd, st.WindowEnd)
	}
	if st.FirstSyncedAt == nil || before.FirstSyncedAt == nil || *st.FirstSyncedAt != *before.FirstSyncedAt {
		t.Fatal("first_synced_at")
	}
	if got := anchorHeights(t, e); !reflect.DeepEqual(got, []int64{31, 29, 19, 9}) {
		t.Fatalf("anchors %v", got)
	}
	if n := e.n(t, `SELECT count(*) FROM sync_anchors WHERE height=29 AND block_hash='alt-29'`); n != 1 {
		t.Fatal("기준점 29가 새 해시가 아니다")
	}
}

func TestReorgNoAnchorMatchesRestartsFromZero(t *testing.T) {
	f := newFake(24)
	f.recv(3, 0, 0, "tx-a", 0, 10)
	f.recv(15, 1, 0, "tx-b", 0, 20)
	e := newEnv(t, f, 10)
	mustOK(t, e.run(t))
	first := *syncState(t, e).FirstSyncedAt

	f.reorgFrom(0, 25)
	f.recv(4, 0, 1, "tx-n", 0, 30)
	r := e.run(t)
	mustOK(t, r)
	mustRollbackTo(t, r, -1)
	f.mu.Lock()
	scans := append([]scanReq(nil), f.scans[len(f.scans)-3:]...)
	f.mu.Unlock()
	if scans[0].start != 0 || scans[2].end != 25 {
		t.Fatalf("0부터 다시 훑지 않았다 %+v", scans)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos`); n != 1 {
		t.Fatalf("utxos %d", n)
	}
	if n := e.n(t, `SELECT count(*) FROM transactions WHERE txid='tx-n'`); n != 1 {
		t.Fatal("tx-n이 없다")
	}
	st := syncState(t, e)
	if st.FirstSyncedAt == nil || *st.FirstSyncedAt != first || st.CursorHeight != 25 {
		t.Fatalf("상태 %+v", st)
	}
	if got := anchorHeights(t, e); !reflect.DeepEqual(got, []int64{25, 19, 9}) {
		t.Fatalf("anchors %v", got)
	}
	if want := []store.Pass{{Kind: "scan", FromHeight: 0, ToHeight: 25}}; !reflect.DeepEqual(r.Passes, want) {
		t.Fatalf("passes %+v", r.Passes)
	}
}

func TestReorgShorterChainOutOfRangeIsDifferent(t *testing.T) {
	f := newFake(9)
	f.recv(8, 0, 0, "tx-a", 0, 1)
	f.recv(2, 0, 1, "tx-b", 0, 1)
	e := newEnv(t, f, 4) // 기준점 3, 7, 9
	mustOK(t, e.run(t))
	f.reorgFrom(5, 4) // 끝 높이 4: 9와 7은 높이 범위 밖
	f.hashes = f.hashes[:5]
	r := e.run(t)
	mustOK(t, r)
	mustRollbackTo(t, r, 3)
	if *r.EndHeight != 4 {
		t.Fatalf("end %d", *r.EndHeight)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos WHERE txid='tx-a'`); n != 0 {
		t.Fatal("tx-a가 남았다")
	}
	if n := e.n(t, `SELECT count(*) FROM utxos WHERE txid='tx-b'`); n != 1 {
		t.Fatal("tx-b가 사라졌다")
	}
}

func TestReorgAnchorRPCErrorFails(t *testing.T) {
	f := newFake(9)
	e := newEnv(t, f, 4)
	mustOK(t, e.run(t))
	f.hashes[9] = "other"
	f.failHash = map[int64]error{7: rpcErr("getblockhash", -1, "boom")}
	mustErr(t, e, e.run(t), "getblockhash 실패: 코드 -1, boom")
	if st := syncState(t, e); st.CursorHeight != 9 {
		t.Fatalf("cursor %d", st.CursorHeight)
	}
}

// 묶음 중에 블록이 바뀐 경우: 묶음을 버리고 4단계로 돌아가 다시 훑는다.
func TestReorgDuringBatchDiscardsBatch(t *testing.T) {
	once := func(fn func(f *fakeNode)) func(f *fakeNode) {
		done := false
		return func(f *fakeNode) {
			if !done {
				done = true
				fn(f)
			}
		}
	}
	cases := map[string]func(f *fakeNode){
		"hash after": func(f *fakeNode) {
			f.onScan = once(func(f *fakeNode) { f.reorgFrom(7, 10) })
		},
		"header confirmations": func(f *fakeNode) {
			f.onHeader = once(func(f *fakeNode) { f.reorgFrom(7, 10) })
		},
		"activity -8": func(f *fakeNode) {
			done := false
			f.onActivity = func(f *fakeNode) error {
				if done {
					return nil
				}
				done = true
				f.reorgFrom(7, 10)
				return rpcErr("getdescriptoractivity", -8, "Block is not in main chain")
			}
		},
	}
	for name, set := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFake(9)
			f.recv(3, 0, 0, "tx-a", 0, 1)
			f.recv(8, 0, 1, "tx-old", 0, 2)
			var logs bytes.Buffer
			e := newEnv(t, f, 100)
			e.o.Log = slog.New(slog.NewTextHandler(&logs, nil))
			set(f)
			r := e.run(t)
			mustOK(t, r)
			if r.ReorgRollbackTo != nil {
				t.Fatalf("되돌리기가 없었는데 rollback_to = %d", *r.ReorgRollbackTo)
			}
			if *r.EndHeight != 10 || f.counts["scanblocks"] != 2 {
				t.Fatalf("end %d, scan %d번", *r.EndHeight, f.counts["scanblocks"])
			}
			if n := e.n(t, `SELECT count(*) FROM utxos`); n != 1 {
				t.Fatalf("버린 묶음의 이벤트가 저장됐다: utxos %d", n)
			}
			if want := []store.Pass{{Kind: "scan", FromHeight: 0, ToHeight: 10}}; !reflect.DeepEqual(r.Passes, want) {
				t.Fatalf("passes %+v", r.Passes)
			}
			out := logs.String()
			switch name {
			case "header confirmations":
				if !strings.Contains(out, "rpc_method=getblockheader") || !strings.Contains(out, "confirmations=-1") {
					t.Fatalf("판정 근거 로그가 없다:\n%s", out)
				}
			case "activity -8":
				if !strings.Contains(out, "rpc_method=getdescriptoractivity") || !strings.Contains(out, "rpc_code=-8") ||
					strings.Contains(out, "rpc_message") {
					t.Fatalf("판정 근거 로그가 없다:\n%s", out)
				}
			}
			for _, bad := range []string{"hash-", "alt-", "tx-", "addr-", "tpub"} {
				if strings.Contains(out, bad) {
					t.Fatalf("로그에 %q가 있다:\n%s", bad, out)
				}
			}
		})
	}
}

// 묶음을 버린 뒤 4단계에서 체크포인트가 어긋나 되돌리는 경우.
func TestReorgDiscardThenRollback(t *testing.T) {
	f := newFake(9)
	f.recv(3, 0, 0, "tx-a", 0, 1)
	e := newEnv(t, f, 100)
	mustOK(t, e.run(t))
	f.extend(10) // 끝 19
	done := false
	f.onScan = func(f *fakeNode) {
		if !done {
			done = true
			f.reorgFrom(5, 20)
			f.recv(6, 0, 2, "tx-new", 0, 5)
		}
	}
	r := e.run(t)
	mustOK(t, r)
	mustRollbackTo(t, r, -1)
	if *r.EndHeight != 20 {
		t.Fatalf("end %d", *r.EndHeight)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos`); n != 2 || e.n(t, `SELECT count(*) FROM utxos WHERE txid='tx-new'`) != 1 {
		t.Fatal("재조직 뒤 상태가 틀리다")
	}
}

// 8단계에서 끝 블록이 바뀐 것을 알아채고 4로 돌아간다.
func TestReorgAtStep8(t *testing.T) {
	f := newFake(19)
	f.recv(15, 0, 0, "tx-a", 0, 1)
	f.recv(5, 0, 1, "tx-b", 0, 1)
	e := newEnv(t, f, 10) // 기준점 9, 19
	f.onCount = func(f *fakeNode, n int) {
		// 첫 sweep: 1번째(훑기 전), 2번째(묶음을 다 돈 뒤, 7단계)
		if n == 2 {
			f.reorgFrom(19, 19)
		}
	}
	r := e.run(t)
	mustOK(t, r)
	mustRollbackTo(t, r, 9)
	if n := e.n(t, `SELECT count(*) FROM utxos`); n != 2 {
		t.Fatalf("utxos %d", n)
	}
	if st := syncState(t, e); st.CursorHeight != 19 || *st.CursorHash != "alt-19" {
		t.Fatalf("cursor %+v", st)
	}
}

// 4로 세 번 돌아가도 맞지 않으면 error.
func TestReorgReturnLimit(t *testing.T) {
	f := newFake(9)
	f.recv(3, 0, 0, "tx-a", 0, 1)
	e := newEnv(t, f, 100)
	n := 0
	f.onScan = func(f *fakeNode) {
		n++
		f.reorgFrom(8, 9+n) // 스캔마다 끝 블록이 바뀐다
	}
	r := e.run(t)
	mustErr(t, e, r, msgReorgLimit)
	if f.counts["scanblocks"] != 4 {
		t.Fatalf("처음 한 번과 돌아간 세 번, 모두 4번이어야 한다: %d", f.counts["scanblocks"])
	}
	if st := syncState(t, e); st.CursorHeight != -1 || *r.EndHeight != -1 {
		t.Fatalf("묶음을 버리지 못했다 %d", st.CursorHeight)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos`); n != 0 {
		t.Fatal("저장되면 안 된다")
	}
}

// 세 번 돌아간 뒤 맞으면 ok다(처음 4단계는 세지 않는다).
func TestReorgThreeReturnsStillOK(t *testing.T) {
	f := newFake(9)
	e := newEnv(t, f, 100)
	n := 0
	f.onScan = func(f *fakeNode) {
		n++
		if n <= 3 {
			f.reorgFrom(8, 9+n)
		}
	}
	mustOK(t, e.run(t))
	if f.counts["scanblocks"] != 4 {
		t.Fatalf("scan %d", f.counts["scanblocks"])
	}
}

// 되짚기 상태가 있을 때 되돌리면 상태를 줄이고, 더 훑을 높이가 없으면 비운다.
func TestReorgShrinksBackfill(t *testing.T) {
	f := newFake(20)
	f.recv(3, 0, 995, "tx-1", 0, 1000)
	f.recv(7, 0, 1500, "tx-2", 0, 2000)
	e := newEnv(t, f, 4)
	f.scanErrs = []error{nil, rpcErr("scanblocks", -1, "boom")}
	mustErr(t, e, e.run(t), "boom")
	st := syncState(t, e)
	if st.Backfill == nil || st.CursorHeight != 3 {
		t.Fatalf("중간 상태 %+v", st)
	}
	f.reorgFrom(2, 20)
	f.recv(7, 0, 1500, "tx-2", 0, 2000)
	r := e.run(t)
	mustOK(t, r)
	mustRollbackTo(t, r, -1)
	st = syncState(t, e)
	if st.Backfill != nil || st.CursorHeight != 20 || st.KeepEnd[0] != 1510 || st.WindowEnd[0] != 2500 {
		t.Fatalf("끝 상태 %+v", st)
	}
	if n := e.n(t, `SELECT count(*) FROM utxos`); n != 1 {
		t.Fatalf("utxos %d", n)
	}
}

func TestBatchErrMapping(t *testing.T) {
	var logs bytes.Buffer
	r := &run{o: &Options{Log: slog.New(slog.NewTextHandler(&logs, nil))}}
	r.o.normalize()
	same := func(err error) {
		t.Helper()
		if got := r.batchErr(err); got != err {
			t.Fatalf("원래 오류를 돌려주지 않았다: %v -> %v", err, got)
		}
	}
	reorg := func(err error) {
		t.Helper()
		if got := r.batchErr(err); !errors.Is(got, errReorg) {
			t.Fatalf("재조직 신호가 아니다: %v", err)
		}
	}
	same(rpcErr("getdescriptoractivity", -8, "Invalid descriptor"))
	same(rpcErr("getdescriptoractivity", -5, "Invalid descriptor xpub-secret"))
	same(rpcErr("getdescriptoractivity", -8, "Block not found"))
	same(errors.New("x"))
	same(rpcErr("getblockheader", -8, "parameter 1 must be of length 64"))
	same(rpcErr("getblockheader", -1, "boom"))
	reorg(rpcErr("getblockheader", -5, "Block not found"))
	reorg(rpcErr("getblockheader", -8, "Block is not in main chain"))
	reorg(rpcErr("getblockhash", -8, "Block height out of range"))
	logs.Reset()
	reorg(rpcErr("getdescriptoractivity", -5, "Block not found"))
	reorg(rpcErr("getdescriptoractivity", -8, "Block is not in main chain"))
	if out := logs.String(); !strings.Contains(out, "rpc_method=getdescriptoractivity") || !strings.Contains(out, "rpc_code=-5") ||
		strings.Contains(out, "rpc_message") {
		t.Fatalf("로그:\n%s", out)
	}
	logs.Reset()
	reorg(rpcErr("getblockheader", -5, "Block not found"))
	if out := logs.String(); !strings.Contains(out, "rpc_method=getblockheader") || !strings.Contains(out, "rpc_code=-5") ||
		strings.Contains(out, "rpc_message") || strings.Contains(out, "Block not found") { // 6.2.9절: 코어 문구는 남기지 않는다
		t.Fatalf("getblockheader 로그:\n%s", out)
	}
}

// PRD 6.5.9절: 팁이 체크포인트보다 높게 남은 채 멤풀 단계에 들어서도 진행률은 100%다.
// 한 실행 안에서 높은 팁(9)까지 훑다가 체인이 기준점 높이(7)에서 끝나게 줄면, 되돌린 뒤 sweep이 바로 돌아와 r.tip이 9로 남는다.
func TestMempoolProgressTipAboveCursor(t *testing.T) {
	f := newFake(9)
	f.recv(2, 0, 0, "tx-a", 0, 1)
	e := newEnv(t, f, 4) // 기준점 3, 7, 9
	f.beforeHashCall(9, 1, func(f *fakeNode) { f.hashes = f.hashes[:8] })
	var last [2]int64
	var enter *[2]int64
	var atMempool [][2]int64
	active := false
	hk := hooks{
		height: func(c, t int64) {
			last = [2]int64{c, t}
			if active {
				atMempool = append(atMempool, last)
			}
		},
		mempool: func(a bool) {
			if a && !active {
				v := last // 진입 progress()가 mempool(true)보다 먼저 온다
				enter = &v
			}
			active = a
		},
	}
	r := e.runCtx2(t, hk)
	mustOK(t, r)
	if enter == nil {
		t.Fatal("멤풀 단계에 들어서지 않았다")
	}
	for _, p := range append([][2]int64{*enter}, atMempool...) {
		if p[0] != p[1] {
			t.Fatalf("멤풀 단계 cursor %d, tip %d", p[0], p[1])
		}
	}
}
