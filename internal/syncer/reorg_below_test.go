package syncer

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"watchdog-wallet/internal/store"
)

// 6.5.6절 «체크포인트 아래에서 갈라지는 재조직»을 가짜 코어로 만든다.
// 옛 체인 해시는 "hash-<높이>", 바뀐 체인의 해시는 "alt-<높이>"다.

// belowFork는 갈림점 f 이상의 높이에서 옛 체인의 행이 남지 않았고 바뀐 체인의 이벤트가 들어 있는지 본다(6.5.6절 판정).
func belowFork(t *testing.T, e *env, r store.Run, f int64, oldTx []string, newTx map[string]string) {
	t.Helper()
	mustOK(t, r)
	oldHash := func(col string) string { // 열의 값이 옛 체인의 높이 f 이상 블록 해시
		return fmt.Sprintf(`%s LIKE 'hash-%%' AND CAST(substr(%s, 6) AS INTEGER) >= %d`, col, col, f)
	}
	for _, tb := range []string{"utxos", "spends", "transactions"} {
		if n := e.n(t, `SELECT count(*) FROM `+tb+` WHERE `+oldHash("block_hash")); n != 0 {
			t.Fatalf("%s에 옛 체인 해시가 %d건 남았다", tb, n)
		}
	}
	if n := e.n(t, `SELECT count(*) FROM sync_anchors WHERE `+oldHash("block_hash")); n != 0 {
		t.Fatalf("sync_anchors에 옛 체인 해시가 %d건 남았다", n)
	}
	for _, tx := range oldTx {
		if n := e.n(t, `SELECT count(*) FROM utxos WHERE txid=?`, tx) +
			e.n(t, `SELECT count(*) FROM spends WHERE prev_txid=? OR spend_txid=?`, tx, tx) +
			e.n(t, `SELECT count(*) FROM transactions WHERE txid=?`, tx); n != 0 {
			t.Fatalf("옛 체인 거래 %s가 남았다", tx)
		}
	}
	for tx, hash := range newTx {
		if n := e.n(t, `SELECT count(*) FROM transactions WHERE txid=? AND block_hash=?`, tx, hash); n != 1 {
			t.Fatalf("바뀐 체인의 거래 %s(%s)가 없다", tx, hash)
		}
		if n := e.n(t, `SELECT count(*) FROM utxos WHERE txid=? AND block_hash=?`, tx, hash); n != 1 {
			t.Fatalf("바뀐 체인의 출력 %s(%s)가 없다", tx, hash)
		}
	}
	if r.ReorgRollbackTo == nil || *r.ReorgRollbackTo > f-1 {
		t.Fatalf("reorg_rollback_to = %v, f-1 = %d 이하여야 한다", r.ReorgRollbackTo, f-1)
	}
}

// belowChain은 끝 49의 옛 체인을 만든다. 옛 체인의 높이 8, 9, 15에 이벤트를 둔다(2는 갈림점 앞이라 남는다).
func belowChain() *fakeNode {
	f := newFake(49)
	f.recv(2, 0, 0, "tx-keep", 0, 100)
	f.recv(8, 0, 1, "tx-old", 0, 200)
	f.spend(9, 0, 1, "tx-old", 0, "tx-sp", 200)
	f.recv(15, 0, 2, "tx-old2", 0, 300)
	return f
}

// belowReorg는 높이 7에서 갈라져 끝이 55인 체인으로 바꾸고 새 이벤트를 둔다. 체크포인트 9 이하에서 갈라진다.
func belowReorg(f *fakeNode) {
	f.reorgFrom(7, 55)
	f.recv(8, 0, 1, "tx-new", 0, 500)
	f.recv(9, 0, 2, "tx-new2", 0, 600)
}

var (
	belowOld = []string{"tx-old", "tx-sp", "tx-old2"}
	belowNew = map[string]string{"tx-new": "alt-8", "tx-new2": "alt-9"}
)

// 호출 순서(묶음 10, 첫 실행): hash:9, scan, hash:9 [묶음 1 저장, 체크포인트 9]
// → (재조직) → hash:19, scan, hash:19, hash:29, scan, hash:29, ...
// 재조직은 묶음 2의 첫 getblockhash(19) 전에 일어난다.
func TestReorgBelowCheckpointBeforeNextBatch(t *testing.T) {
	f := belowChain()
	e := newEnv(t, f, 10)
	f.beforeHashCall(19, 1, belowReorg)
	r := e.run(t)
	belowFork(t, e, r, 7, belowOld, belowNew)
}

// 호출 순서(묶음 10, 첫 실행): hash:9, scan, hash:9 [묶음 1 저장] → hash:19, scan, hash:19 [묶음 2의 끝 블록 비교]
// → (재조직) → 다음 getblockhash(기준 확인 뒤에는 hash:9, 그 전에는 묶음 3의 hash:29) ...
// 묶음 3~5가 남아 있다. 갈림점 7은 묶음 2를 저장하기 전의 체크포인트 9 이하다.
func TestReorgBelowCheckpointAfterTipCompare(t *testing.T) {
	f := belowChain()
	e := newEnv(t, f, 10)
	f.afterHashCall(19, 2, belowReorg)
	r := e.run(t)
	belowFork(t, e, r, 7, belowOld, belowNew)
}

// 묶음 4, 끝 40. 기준 확인이 있는 지금 순서(첫 실행): 본 묶음 0~3 [hash:3, scan, hash:3], 4~7 [hash:7, scan, hash:7, 기준 확인 hash:3],
// 8~11 [hash:11, scan, hash:11, 기준 확인 hash:7, 입금 주소 995가 보여 되짚기가 생긴다, 체크포인트 11],
// 되짚기 0~3 [hash:3, scan, hash:3, 기준 확인 hash:11] → (재조직) → 되짚기 4~7의 첫 getblockhash(hash:7) ...
// 재조직 때는 호출 차례 번호가 아니라 구조로 정한다: 마지막 scan이 되짚기 0~3이고 그다음 getblockhash가 7인 첫 호출.
// 갈림점 9는 되짚기 묶음 0~3의 끝(3)보다 높고 체크포인트 11 이하이며, 새 끝 30은 체크포인트보다 높다.
// 되짚기 4~7은 e=7 < f=9라 끝 블록 비교를 지나치고, 되짚기의 기준 확인(hash:11 → alt-11)이 버려야 한다.
func TestReorgBelowCheckpointBetweenBackfillBatches(t *testing.T) {
	f := newFake(40)
	f.recv(2, 0, 1200, "tx-bf", 0, 50) // 되짚기 범위(1000번 이상)의 이벤트. 갈림점 앞이라 남는다
	f.recv(10, 0, 1, "tx-old", 0, 200)
	f.recv(11, 0, 995, "tx-995", 0, 1000)
	f.recv(14, 0, 2, "tx-old2", 0, 300)
	e := newEnv(t, f, 4)
	fired, firedScans, firedOrder := false, 0, 0
	f.beforeHash = func(f *fakeNode, h int64) {
		if fired || h != 7 || len(f.scans) == 0 {
			return
		}
		last := f.scans[len(f.scans)-1]
		if last.start != 0 || last.end != 3 || len(last.objs) == 0 || last.objs[0].Range[0] == 0 {
			return // 되짚기 묶음 0~3(범위가 0에서 시작하지 않는 scan)이 아니다
		}
		var cursor int64
		err := e.st.DB().QueryRow(`SELECT cursor_height FROM sync_state WHERE account_id=?`, e.id).Scan(&cursor)
		if err != nil {
			t.Errorf("체크포인트를 읽지 못했다: %v", err)
		}
		const fork = 9
		if cursor != 11 || fork <= last.end || fork > cursor {
			t.Errorf("재조직 때가 PRD 6.5.6절의 3번 경우가 아니다: 체크포인트 %d, 되짚기 끝 %d, 갈림점 %d", cursor, last.end, fork)
		}
		fired, firedScans, firedOrder = true, len(f.scans), len(f.order)
		f.reorgFrom(fork, 30)
		f.recv(10, 0, 1, "tx-new", 0, 500)
		f.recv(11, 0, 995, "tx-995", 0, 1000)
	}
	r := e.run(t)
	if !fired {
		t.Fatal("재조직 훅이 불리지 않았다(되짚기 묶음 0~3 저장 뒤의 hash:7이 없다)")
	}
	f.mu.Lock()
	after := append([]scanReq(nil), f.scans[firedScans:]...)
	orderAfter := append([]string(nil), f.order[firedOrder:]...)
	f.mu.Unlock()
	// 단언이 실패해도 아래 belowFork의 판정(옛 체인 해시 잔존)까지 보이도록 Errorf로 모은다.
	// 재조직 직후의 호출: 되짚기 4~7의 hash:7(h_before, 훅이 불린 호출), scan, hash:7(끝 블록 비교, f=9 > 7이라 같다),
	// 되짚기의 기준 확인 hash:11(alt-11이라 다르다) → 묶음을 저장하지 않고 버린다. 그 사이에 본 묶음 12~15의 scan은 없다.
	wantHead := []string{"scan", "hash:7", "hash:11"}
	if len(orderAfter) < len(wantHead) || strings.Join(orderAfter[:len(wantHead)], " ") != strings.Join(wantHead, " ") {
		t.Errorf("재조직 뒤 호출 순서가 [scan hash:7 hash:11]로 시작하지 않는다(되짚기 기준 확인이 잡지 않았다): %v", orderAfter)
	}
	isBF := func(s scanReq) bool { return len(s.objs) > 0 && s.objs[0].Range[0] > 0 }
	// scan 순서: 되짚기 4~7(버려진다), 되돌린 뒤(r=7, 되짚기 상태는 목표 7로 줄고 커서 3은 그대로) 되짚기 4~7을 다시, 그다음 본 묶음 8~11.
	// 버려지지 않고 저장됐다면 4~7을 다시 훑지 않는다.
	want := []struct {
		start, end int64
		bf         bool
	}{{4, 7, true}, {4, 7, true}, {8, 11, false}, {12, 15, false}}
	if len(after) < len(want) {
		t.Errorf("재조직 뒤 scan이 %d번뿐이다: %+v", len(after), after)
	} else {
		for i, w := range want {
			if g := after[i]; g.start != w.start || g.end != w.end || isBF(g) != w.bf {
				t.Errorf("재조직 뒤 %d번째 scan이 %d~%d(되짚기 %v)여야 하는데 %d~%d(되짚기 %v)다", i+1, w.start, w.end, w.bf, g.start, g.end, isBF(g))
			}
		}
	}
	belowFork(t, e, r, 9, []string{"tx-old", "tx-old2"}, map[string]string{"tx-new": "alt-10", "tx-995": "alt-11"})
	if n := e.n(t, `SELECT count(*) FROM utxos WHERE txid='tx-bf' AND block_hash='hash-2'`); n != 1 {
		t.Fatal("갈림점 앞의 되짚기 이벤트가 사라졌다")
	}
}

// 호출 순서: 첫 실행이 ok로 끝난다(체크포인트 49) → (재조직) → 둘째 실행의 hash:49(4단계), ...
// 갈림점 7은 체크포인트 이하이고 새 끝 55는 체크포인트보다 높다.
func TestReorgBelowCheckpointAfterOKRun(t *testing.T) {
	f := belowChain()
	e := newEnv(t, f, 10)
	mustOK(t, e.run(t))
	f.mu.Lock()
	belowReorg(f)
	f.mu.Unlock()
	r := e.run(t)
	belowFork(t, e, r, 7, belowOld, belowNew)
}

// 호출 순서(재조직 없음, 묶음 10): 4단계 hash:c(증분일 때), 묶음마다 hash:끝 x2, 8단계 hash:c, (마감 확인 hash:c).
// 구현이 기준 확인을 더하면 묶음마다 하나가 늘어 3 x 묶음 수 + 3 이하가 된다.
func TestGetBlockHashCallBudget(t *testing.T) {
	t.Run("first run", func(t *testing.T) {
		f := newFake(49)
		f.recv(5, 0, 0, "tx-a", 0, 1)
		e := newEnv(t, f, 10)
		mustOK(t, e.run(t))
		if calls, batches := f.counts["getblockhash"], len(f.scans); calls > 3*batches+3 {
			t.Fatalf("getblockhash %d번, 묶음 %d개", calls, batches)
		}
	})
	t.Run("incremental run", func(t *testing.T) {
		f := newFake(49)
		f.recv(5, 0, 0, "tx-a", 0, 1)
		e := newEnv(t, f, 10)
		mustOK(t, e.run(t))
		f.mu.Lock()
		f.extend(15)
		callsBefore, scansBefore := f.counts["getblockhash"], len(f.scans)
		f.mu.Unlock()
		mustOK(t, e.run(t))
		if calls, batches := f.counts["getblockhash"]-callsBefore, len(f.scans)-scansBefore; batches != 2 || calls > 3*batches+3 {
			t.Fatalf("getblockhash %d번, 묶음 %d개", calls, batches)
		}
	})
	t.Run("backfill", func(t *testing.T) {
		f := newFake(20)
		f.recv(3, 0, 995, "tx-1", 0, 1000)
		f.recv(7, 0, 1500, "tx-2", 0, 2000)
		e := newEnv(t, f, 4)
		mustOK(t, e.run(t))
		if calls, batches := f.counts["getblockhash"], len(f.scans); batches < 8 || calls > 3*batches+3 {
			t.Fatalf("getblockhash %d번, 묶음 %d개(본 훑기와 되짚기 모두)", calls, batches)
		}
	})
}

// 코어 오류 문구에 표식을 넣고, 묶음을 버릴 때의 로그에 문구가 없는지 본다(6.2.9절).
// 호출 순서: getblockhash(끝), scan, getblockheader 또는 getdescriptoractivity가 재조직 신호 오류 → 묶음 버림 → 다시 훑는다.
// getblockhash -8은 첫 getblockhash(끝)가 오류 → scan 전에 묶음 버림 → 다시 getblockhash(끝), scan, ... ok.
func TestBatchDiscardLogHasNoCoreMessage(t *testing.T) {
	const marker = "MARKER-7f3a"
	type sig struct {
		method string
		code   int
		msg    string
	}
	sigs := []sig{
		{"getblockheader", -5, "Block not found " + marker},
		{"getblockheader", -8, "Block is not in main chain " + marker},
		{"getdescriptoractivity", -5, "Block not found " + marker},
		{"getdescriptoractivity", -8, "Block is not in main chain " + marker},
		{"getblockhash", -8, "Block height out of range " + marker},
	}
	check := func(t *testing.T, out string, s sig) {
		t.Helper()
		if strings.Contains(out, marker) || strings.Contains(out, "rpc_message") {
			t.Fatalf("로그에 코어 오류 문구가 있다:\n%s", out)
		}
		if !strings.Contains(out, "rpc_method="+s.method) || !strings.Contains(out, fmt.Sprintf("rpc_code=%d", s.code)) {
			t.Fatalf("로그에 rpc_method, rpc_code가 없다:\n%s", out)
		}
	}
	for _, s := range sigs {
		name := fmt.Sprintf("%s %d", s.method, s.code)
		t.Run("direct "+name, func(t *testing.T) {
			var logs bytes.Buffer
			r := &run{o: &Options{Log: slog.New(slog.NewTextHandler(&logs, nil))}}
			r.o.normalize()
			if got := r.batchErr(rpcErr(s.method, s.code, s.msg)); got != errReorg {
				t.Fatalf("재조직 신호가 아니다: %v", got)
			}
			check(t, logs.String(), s)
		})
		t.Run("run "+name, func(t *testing.T) {
			f := newFake(9)
			f.recv(3, 0, 0, "tx-a", 0, 1)
			var logs bytes.Buffer
			e := newEnv(t, f, 100)
			e.o.Log = slog.New(slog.NewTextHandler(&logs, nil))
			err := rpcErr(s.method, s.code, s.msg)
			n := 0
			if s.method == "getblockhash" {
				// 묶음의 끝 높이(9)를 묻는 첫 getblockhash만 실패하게 한다(failHash는 이 훅 다음에 본다). 묶음을 버리고 다시 돌아 ok로 끝나야 한다.
				f.beforeHash = func(f *fakeNode, h int64) {
					if h != 9 {
						return
					}
					if n++; n == 1 {
						f.failHash = map[int64]error{9: err}
					} else {
						f.failHash = nil
					}
				}
			} else if s.method == "getblockheader" {
				f.failHeader = err
				f.onHeader = func(f *fakeNode) { // 첫 호출만 실패하게 한다(failHeader는 이 훅 다음에 본다)
					if n++; n > 1 {
						f.failHeader = nil
					}
				}
			} else {
				f.failActivity = err
				f.onActivity = func(f *fakeNode) error {
					if n++; n > 1 {
						f.failActivity = nil
					}
					return nil
				}
			}
			mustOK(t, e.run(t))
			// getblockhash 오류는 h_before를 받을 때 나서 scan 전에 묶음을 버린다. 나머지는 scan 뒤에 버린다.
			want := 2
			if s.method == "getblockhash" {
				want = 1
			}
			if f.counts["scanblocks"] != want {
				t.Fatalf("묶음을 버리고 다시 돌지 않았다: scan %d번(기대 %d)", f.counts["scanblocks"], want)
			}
			if s.method == "getblockhash" && n < 2 {
				t.Fatalf("끝 높이 getblockhash가 다시 불리지 않았다: %d번", n)
			}
			check(t, logs.String(), s)
		})
	}
}
