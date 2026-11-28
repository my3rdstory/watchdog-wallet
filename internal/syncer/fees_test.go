package syncer

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"watchdog-wallet/internal/corerpc"
	"watchdog-wallet/internal/store"
)

func feeOf(t *testing.T, e *env, txid string) (fee *int64, attempts int) {
	t.Helper()
	var v *int64
	if err := e.st.DB().QueryRow(`SELECT fee_sats, fee_attempts FROM transactions WHERE txid = ?`, txid).Scan(&v, &attempts); err != nil {
		t.Fatalf("%s: %v", txid, err)
	}
	return v, attempts
}

func wantFee(t *testing.T, e *env, txid string, want int64, attempts int) {
	t.Helper()
	fee, att := feeOf(t, e, txid)
	if fee == nil || *fee != want || att != attempts {
		t.Fatalf("%s fee %v attempts %d, 기대 %d, %d", txid, fee, att, want, attempts)
	}
}

func wantNoFee(t *testing.T, e *env, txid string, attempts int) {
	t.Helper()
	fee, att := feeOf(t, e, txid)
	if fee != nil || att != attempts {
		t.Fatalf("%s fee %v attempts %d, 기대 NULL, %d", txid, fee, att, attempts)
	}
}

// 확정 거래(입금과 출금 모두)의 수수료를 채우고, 블록 해시는 행의 값을 그대로 넘기며, 거래마다 한 번만 부른다.
func TestFeesConfirmedFilled(t *testing.T) {
	f := newFake(9)
	f.recv(5, 0, 0, "tx-a", 0, 100000)
	f.recv(6, 0, 1, "tx-b", 0, 50000)
	f.spend(7, 0, 0, "tx-a", 0, "tx-c", 100000)
	f.rawFees = map[string]int64{"tx-a": 141, "tx-b": 1, "tx-c": 29999999}
	e := newEnv(t, f, 5)
	mustOK(t, e.run(t))
	wantFee(t, e, "tx-a", 141, 0)
	wantFee(t, e, "tx-b", 1, 0)
	wantFee(t, e, "tx-c", 29999999, 0)
	if e.n(t, `SELECT sent_sats FROM transactions WHERE txid='tx-b'`) != 0 {
		t.Fatal("tx-b는 남이 보낸 입금이어야 한다")
	}
	got := map[string]string{}
	for _, c := range f.rawCalls {
		if _, dup := got[c.txid]; dup {
			t.Fatalf("%s를 두 번 불렀다", c.txid)
		}
		got[c.txid] = c.blockHash
	}
	if len(got) != 3 || got["tx-a"] != "hash-5" || got["tx-b"] != "hash-6" || got["tx-c"] != "hash-7" {
		t.Fatalf("getrawtransaction 인자 %v", f.rawCalls)
	}
	// 채운 수수료는 다시 조회하지 않는다.
	mustOK(t, e.run(t))
	if len(f.rawCalls) != 3 {
		t.Fatalf("다시 불렀다: %v", f.rawCalls)
	}
}

// 오류와 fee 없음은 fee_attempts를 1씩 늘리고 3에서 멈춘다. 실행 네 번에 호출 세 번.
func TestFeesAttemptsStopAtThree(t *testing.T) {
	f := newFake(9)
	f.recv(5, 0, 0, "tx-err", 0, 1000)
	f.recv(6, 0, 1, "tx-cb", 0, 2000)
	f.rawErrs = map[string]error{"tx-err": &corerpc.Error{Method: "getrawtransaction", Kind: corerpc.KindRPC, Code: -5, Message: "x"}}
	f.noFee = map[string]bool{"tx-cb": true}
	e := newEnv(t, f, 5)
	for i := 1; i <= 4; i++ {
		mustOK(t, e.run(t))
		want := i
		if want > 3 {
			want = 3
		}
		wantNoFee(t, e, "tx-err", want)
		wantNoFee(t, e, "tx-cb", want)
	}
	if len(f.rawCalls) != 6 {
		t.Fatalf("두 거래 x 세 번 = 6번이어야 한다: %v", f.rawCalls)
	}
	// 세 번째 시도에서 성공하면 채운다(앞선 실패는 attempts에 남는다).
	f2 := newFake(9)
	f2.recv(5, 0, 0, "tx-late", 0, 1000)
	e2 := newEnv(t, f2, 5)
	mustOK(t, e2.run(t))
	mustOK(t, e2.run(t))
	wantNoFee(t, e2, "tx-late", 2)
	f2.rawFees = map[string]int64{"tx-late": 77}
	mustOK(t, e2.run(t))
	wantFee(t, e2, "tx-late", 77, 2)
}

// 미확인 거래는 fees.base를 저장한다. 실패해도 fee_attempts는 그대로이고 다음 실행에 다시 조회한다.
func TestFeesUnconfirmed(t *testing.T) {
	f := newFake(9)
	f.recv(5, 0, 0, "tx-a", 0, 100000)
	f.mrecv(1, 0, "tx-m", 0, 40000)
	f.mspend(0, 0, "tx-a", 0, "tx-m", 100000)
	f.mrecv(0, 1, "tx-n", 0, 7000)
	f.mempoolFees = map[string]int64{"tx-m": 2500}
	f.rawFees = map[string]int64{"tx-a": 10}
	e := newEnv(t, f, 5)
	mustOK(t, e.run(t))
	wantFee(t, e, "tx-m", 2500, 0)
	wantNoFee(t, e, "tx-n", 0)
	if len(f.memCalls) != 2 {
		t.Fatalf("getmempoolentry %v", f.memCalls)
	}
	f.mempoolFees["tx-n"] = 300
	mustOK(t, e.run(t))
	wantFee(t, e, "tx-n", 300, 0)
	wantFee(t, e, "tx-m", 2500, 0)
	if len(f.memCalls) != 3 || f.memCalls[2] != "tx-n" {
		t.Fatalf("채운 거래를 다시 불렀다: %v", f.memCalls)
	}
}

// 멤풀에서 채운 수수료는 블록에 들어간 뒤에도 그대로이고 getrawtransaction을 부르지 않는다.
func TestFeesMempoolValueSurvivesConfirmation(t *testing.T) {
	f := newFake(9)
	f.recv(5, 0, 0, "tx-a", 0, 100000)
	f.mrecv(1, 0, "tx-m", 0, 40000)
	f.mspend(0, 0, "tx-a", 0, "tx-m", 100000)
	f.mempoolFees = map[string]int64{"tx-m": 2500}
	f.rawFees = map[string]int64{"tx-a": 10}
	e := newEnv(t, f, 5)
	mustOK(t, e.run(t))
	f.mu.Lock()
	f.extend(1)
	f.confirmMempool(10)
	f.rawFees["tx-m"] = 99999 // 불렀다면 이 값이 들어간다
	f.mu.Unlock()
	mustOK(t, e.run(t))
	if e.n(t, `SELECT count(*) FROM transactions WHERE txid='tx-m' AND block_height=10`) != 1 {
		t.Fatal("tx-m이 확정되지 않았다")
	}
	wantFee(t, e, "tx-m", 2500, 0)
	for _, c := range f.rawCalls {
		if c.txid == "tx-m" {
			t.Fatalf("확정된 tx-m의 수수료를 다시 조회했다: %v", f.rawCalls)
		}
	}
}

// 10단계는 9단계(멤풀 반영) 뒤, 마감 확인(getblockhash) 앞이고, 그동안 phase는 fees다.
func TestFeesStepOrderAndPhase(t *testing.T) {
	f := newFake(9)
	f.recv(5, 0, 0, "tx-a", 0, 100000)
	f.mrecv(1, 0, "tx-m", 0, 40000)
	f.rawFees = map[string]int64{"tx-a": 10}
	f.mempoolFees = map[string]int64{"tx-m": 20}
	e := newEnv(t, f, 5)
	w := New(e.o)
	var mu sync.Mutex
	var phases []string
	rec := func(ctx context.Context) {
		if r := w.Status().Running; r != nil {
			mu.Lock()
			phases = append(phases, r.Progress().Phase)
			mu.Unlock()
		}
	}
	f.onRawFee, f.onMemFee = rec, rec
	w.Start(context.Background())
	defer w.Stop()
	w.Request(e.id, "manual")
	waitFor(t, "end", func() bool { return w.Status().Running == nil && lastRunExists(e) })

	mu.Lock()
	if len(phases) != 2 || phases[0] != PhaseFees || phases[1] != PhaseFees {
		t.Fatalf("phase %v", phases)
	}
	mu.Unlock()

	f.mu.Lock()
	defer f.mu.Unlock()
	lastMempool, firstFee, lastFee := -1, -1, -1
	for i, o := range f.order {
		switch o {
		case "mempool":
			lastMempool = i
		case "rawtx", "memfee":
			if firstFee < 0 {
				firstFee = i
			}
			lastFee = i
		}
	}
	if lastMempool < 0 || firstFee <= lastMempool {
		t.Fatalf("10단계가 9단계 뒤가 아니다: %v", f.order)
	}
	if n := len(f.order); n == lastFee+1 || f.order[n-1] != "hash:9" {
		t.Fatalf("마감 확인이 수수료 뒤에 없다: %v", f.order)
	}
}

// 취소로 끝난 RPC는 실패로 세지 않는다. 실행은 cancelled로 끝난다.
func TestFeesCancelDoesNotCountAttempt(t *testing.T) {
	f := newFake(9)
	f.recv(5, 0, 0, "tx-a", 0, 100000)
	e := newEnv(t, f, 5)
	ctx, cancel := context.WithCancel(context.Background())
	f.onRawFee = func(context.Context) { cancel() }
	r := e.runCtx(t, ctx, e.id)
	if r.Result == nil || *r.Result != "cancelled" {
		t.Fatalf("결과 %s / %s", strs(r.Result), strs(r.Error))
	}
	wantNoFee(t, e, "tx-a", 0)
	// 미확인 거래의 getmempoolentry에서 취소해도 실패로 세지 않고, 채운 확정 거래의 값은 그대로다.
	n := len(f.rawCalls)
	f.onRawFee = nil
	ctx2, cancel2 := context.WithCancel(context.Background())
	f.mrecv(1, 0, "tx-m", 0, 5)
	f.onMemFee = func(context.Context) { cancel2() }
	f.rawFees = map[string]int64{"tx-a": 1}
	r = e.runCtx(t, ctx2, e.id)
	if r.Result == nil || *r.Result != "cancelled" {
		t.Fatalf("결과 %s / %s", strs(r.Result), strs(r.Error))
	}
	wantFee(t, e, "tx-a", 1, 0)
	wantNoFee(t, e, "tx-m", 0)
	if len(f.rawCalls) != n+1 {
		t.Fatalf("raw 호출 %d", len(f.rawCalls))
	}
}

// 코어 오류 문구, 거래 ID, 블록 해시는 로그에 남지 않는다(6.2.9절). 오류가 나도 실행은 ok다.
func TestFeesLogHasNoSecrets(t *testing.T) {
	const marker = "MARKER-fee-9c1"
	f := newFake(9)
	f.recv(5, 0, 0, "tx-secret-a", 0, 100000)
	f.mrecv(1, 0, "tx-secret-m", 0, 40000)
	f.rawErrs = map[string]error{"tx-secret-a": &corerpc.Error{Method: "getrawtransaction", Kind: corerpc.KindRPC, Code: -5, Message: marker}}
	f.memErrs = map[string]error{"tx-secret-m": &corerpc.Error{Method: "getmempoolentry", Kind: corerpc.KindRPC, Code: -5, Message: marker}}
	e := newEnv(t, f, 5)
	var buf bytes.Buffer
	e.o.Log = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	r := e.run(t)
	mustOK(t, r)
	if r.Error != nil {
		t.Fatalf("error 칸: %s", *r.Error)
	}
	out := buf.String()
	for _, bad := range []string{marker, "tx-secret", "hash-5", "100000", "40000"} {
		if strings.Contains(out, bad) {
			t.Fatalf("로그에 %q가 있다:\n%s", bad, out)
		}
	}
	if !strings.Contains(out, "getrawtransaction") {
		t.Fatalf("RPC 이름이 로그에 없다:\n%s", out)
	}
}

// 마감 확인이 실패해 4로 돌아가 10단계가 한 실행에서 두 번 돌아도, 같은 거래의 getrawtransaction은 한 번만 불리고
// fee_attempts는 1만 는다(6.6.1절 «거래마다 한 번»).
func TestFeesRawCalledOncePerRunAcrossFinalCheckReturn(t *testing.T) {
	f := newFake(9)
	f.recv(2, 0, 0, "tx-a", 0, 100000) // 높이 2. 재조직은 9에서만 일어나 기준점 4 아래의 이 거래는 남는다
	f.mrecv(1, 0, "tx-m", 0, 40000)
	f.mempoolFees = map[string]int64{"tx-m": 20}
	// tx-a는 fee를 얻지 못한다(rawFees에 없음 -> RPC -5).
	e := newEnv(t, f, 5)
	flipped := false
	f.onRawFee = func(context.Context) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if !flipped {
			flipped = true
			f.reorgFrom(9, 9) // 마감 확인의 getblockhash(9)가 달라진다
		}
	}
	mustOK(t, e.run(t))
	if !flipped {
		t.Fatal("재조직이 일어나지 않았다")
	}
	if len(f.rawCalls) != 1 {
		t.Fatalf("getrawtransaction %v", f.rawCalls)
	}
	wantNoFee(t, e, "tx-a", 1)
	wantFee(t, e, "tx-m", 20, 0)
	if n := f.counts["getmempoolentry"]; n != 2 { // 10단계가 두 번 돌았다
		t.Fatalf("getmempoolentry %d번", n)
	}
	if rb := lastRollback(t, e); rb == nil || *rb != 4 {
		t.Fatalf("reorg_rollback_to %v, 기대 4", rb)
	}
}

func lastRollback(t *testing.T, e *env) *int64 {
	t.Helper()
	var rb *int64
	if err := e.st.DB().QueryRow(`SELECT reorg_rollback_to FROM sync_runs ORDER BY id DESC LIMIT 1`).Scan(&rb); err != nil {
		t.Fatal(err)
	}
	return rb
}

// 첫 회차에 채운 거래가 되돌리기로 지워졌다가 같은 블록 해시로 다시 생기면 같은 실행에서 다시 채운다.
func TestFeesRefilledAfterRollbackRecreatesRow(t *testing.T) {
	f := newFake(9)
	f.recv(7, 0, 0, "tx-a", 0, 100000) // 높이 7은 기준점 4 위라 되돌리기가 지운다. 해시는 hash-7 그대로다
	f.rawFees = map[string]int64{"tx-a": 141}
	e := newEnv(t, f, 5)
	flipped := false
	f.onRawFee = func(context.Context) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if !flipped {
			flipped = true
			f.reorgFrom(9, 9)
		}
	}
	mustOK(t, e.run(t))
	if !flipped {
		t.Fatal("재조직이 일어나지 않았다")
	}
	if rb := lastRollback(t, e); rb == nil || *rb != 4 {
		t.Fatalf("reorg_rollback_to %v, 기대 4", rb)
	}
	if len(f.rawCalls) != 2 || f.rawCalls[0] != f.rawCalls[1] || f.rawCalls[0].blockHash != "hash-7" {
		t.Fatalf("getrawtransaction %v", f.rawCalls)
	}
	wantFee(t, e, "tx-a", 141, 0)
}

// 되돌리기 뒤 같은 거래가 다른 block_hash로 다시 생기면 같은 실행에서 그 해시로 다시 부른다.
func TestFeesCalledAgainWithNewBlockHashAfterRollback(t *testing.T) {
	f := newFake(9)
	f.recv(7, 0, 0, "tx-a", 0, 100000)
	e := newEnv(t, f, 5) // tx-a는 처음에 fee를 얻지 못한다(rawFees에 없음)
	flipped := false
	f.onRawFee = func(context.Context) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if !flipped {
			flipped = true
			f.reorgFrom(6, 9)
			f.recv(7, 0, 0, "tx-a", 0, 100000) // 새 체인(alt-7)에 같은 거래가 든다
			f.rawFees = map[string]int64{"tx-a": 55}
		}
	}
	mustOK(t, e.run(t))
	if rb := lastRollback(t, e); rb == nil || *rb != 4 {
		t.Fatalf("reorg_rollback_to %v, 기대 4", rb)
	}
	if len(f.rawCalls) != 2 || f.rawCalls[0].blockHash != "hash-7" || f.rawCalls[1].blockHash != "alt-7" {
		t.Fatalf("getrawtransaction %v", f.rawCalls)
	}
	wantFee(t, e, "tx-a", 55, 0)
}

// 취소로 끝난 getrawtransaction은 rawTried에 기록되지 않고 fee_attempts도 늘지 않는다.
func TestFeesCancelledRawCallNotRecorded(t *testing.T) {
	f := newFake(9)
	f.recv(5, 0, 0, "tx-a", 0, 100000)
	e := newEnv(t, f, 5)
	mustOK(t, e.run(t)) // fee를 얻지 못해 attempts 1
	wantNoFee(t, e, "tx-a", 1)

	ctx, cancel := context.WithCancel(context.Background())
	f.onRawFee = func(context.Context) { cancel() }
	acct, err := store.GetAccount(context.Background(), e.st.DB(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	r := &run{o: &e.o, node: f, acct: acct}
	if err := r.fillFees(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("fillFees %v", err)
	}
	if len(r.rawTried) != 0 {
		t.Fatalf("rawTried %v", r.rawTried)
	}
	wantNoFee(t, e, "tx-a", 1)
}
