package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"watchdog-wallet/internal/store"
	"watchdog-wallet/internal/syncer"
)

// syncAcct는 계정 하나를 등록하고 등록 요청을 대기 줄에서 뺀 상태로 돌려준다.
func syncAcct(t *testing.T, e *acctEnv, n uint32) int64 {
	t.Helper()
	f := acctForm(extKey(verTpubHex, 3, hard))
	switch n { // 같은 키를 다른 주소 종류로 등록하는 것은 받는다(6.4.7절)
	case 1:
		f.Set("script_type", "nested_segwit")
		f.Set("path", "49h/1h/0h")
	case 2:
		f.Set("script_type", "legacy")
		f.Set("path", "44h/1h/0h")
	}
	r, _ := e.reg(f)
	id, err := strconv.ParseInt(idFrom(t, r), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	e.s.sync.Remove(id)
	e.s.sync.Unblock(id)
	return id
}

func (e *acctEnv) postPath(p string) *http.Response {
	return e.do(req{method: "POST", path: p, token: e.tok})
}

func TestSyncRegisterQueues(t *testing.T) {
	e := newAcctEnv(t, true)
	r, _ := e.reg(acctForm(extKey(verTpubHex, 3, hard)))
	id := idFrom(t, r)
	st := e.s.sync.Status()
	if len(st.Queue) != 1 || strconv.FormatInt(st.Queue[0].AccountID, 10) != id || st.Queue[0].Trigger != "register" {
		t.Fatalf("대기 줄 %+v", st.Queue)
	}
}

func TestSyncPostQueuedThenAlready(t *testing.T) {
	e := newAcctEnv(t, true)
	id := syncAcct(t, e, 0)
	p := "/accounts/" + strconv.FormatInt(id, 10) + "/sync"
	wantLocation(t, "처음", e.postPath(p), 303, "/sync?notice=queued")
	wantLocation(t, "두 번째", e.postPath(p), 303, "/sync?notice=already")
	wantStatus(t, "없는 계정", e.postPath("/accounts/999/sync"), 404)
	wantStatus(t, "이상한 ID", e.postPath("/accounts/abc/sync"), 404)
	wantStatus(t, "로그인 없음", e.do(req{method: "POST", path: p}), 303)
	if q := e.s.sync.Status().Queue; len(q) != 1 || q[0].Trigger != "manual" {
		t.Fatalf("대기 줄 %+v", q)
	}
}

func TestSyncAllAndDeleteRemovesFromQueue(t *testing.T) {
	e := newAcctEnv(t, true)
	a := syncAcct(t, e, 0)
	b := syncAcct(t, e, 1)
	wantLocation(t, "전체", e.postPath("/sync/all"), 303, "/sync")
	q := e.s.sync.Status().Queue
	if len(q) != 2 || q[0].AccountID != a || q[1].AccountID != b {
		t.Fatalf("대기 줄 %+v", q)
	}
	wantLocation(t, "삭제", e.postPath("/accounts/"+strconv.FormatInt(a, 10)+"/delete"), 303, "/")
	q = e.s.sync.Status().Queue
	if len(q) != 1 || q[0].AccountID != b {
		t.Fatalf("삭제 뒤 대기 줄 %+v", q)
	}
	wantStatus(t, "지운 계정", e.postPath("/accounts/"+strconv.FormatInt(a, 10)+"/sync"), 404)
}

func TestSyncRPCSaveQueuesAll(t *testing.T) {
	e := newAcctEnv(t, true)
	syncAcct(t, e, 0)
	syncAcct(t, e, 1)
	e.saveRPC(t)
	if q := e.s.sync.Status().Queue; len(q) != 2 || q[0].Trigger != "manual" {
		t.Fatalf("대기 줄 %+v", q)
	}
}

func TestSyncPage(t *testing.T) {
	e := newAcctEnv(t, true)
	syncAcct(t, e, 0)
	_, body := e.get("/sync?notice=queued")
	if !strings.Contains(body, "대기 줄에 세웠다") || !strings.Contains(body, "없음") {
		t.Fatalf("queued 화면 %s", body)
	}
	_, body = e.get("/sync?notice=already")
	if !strings.Contains(body, "이미 대기 중이거나 동기화 중이다") {
		t.Fatal("already 문구가 없다")
	}
	for _, q := range []string{"/sync?notice=zzz", "/sync?notice=%3Cb%3E", "/sync"} {
		_, body = e.get(q)
		if strings.Contains(body, "대기 줄에 세웠다") || strings.Contains(body, "이미 대기 중이거나") || strings.Contains(body, "<b>") {
			t.Fatalf("%s: 문구가 나왔다", q)
		}
	}
	wantStatus(t, "로그인 없음", e.do(req{method: "GET", path: "/sync"}), 303)
	// 계정 화면의 동기화 단추
	_, body = e.get("/accounts/1")
	if !strings.Contains(body, `action="/accounts/1/sync"`) || !strings.Contains(body, "첫 동기화 중, 잔액이 아직 모자랄 수 있다") {
		t.Fatal("계정 화면에 동기화 단추나 안내가 없다")
	}
}

func seedChain(t *testing.T, e *acctEnv, id int64) {
	t.Helper()
	ctx := context.Background()
	db := e.s.opts.DB
	var a0, a1 string
	_ = db.QueryRow(`SELECT address FROM addresses WHERE account_id=? AND branch=0 AND idx=3`, id).Scan(&a0)
	_ = db.QueryRow(`SELECT address FROM addresses WHERE account_id=? AND branch=1 AND idx=1`, id).Scan(&a1)
	run, err := store.CreateRun(ctx, db, id, "register", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	err = store.ApplyBatch(ctx, db, store.BatchResult{AccountID: id, RunID: run,
		Receives: []store.ReceiveEvent{
			{TxID: "tx1", Vout: 0, ValueSats: 5000, Address: a0, Branch: 0, Index: 3, BlockHeight: 10, BlockHash: "h10"},
			{TxID: "tx2", Vout: 1, ValueSats: 3000, Address: a1, Branch: 1, Index: 1, BlockHeight: 11, BlockHash: "h11"},
		},
		BlockTimes: map[string]int64{"h10": 1700000000, "h11": 1700000600},
		KeepEnd:    [2]int{13, 11}, WindowEnd: [2]int{999, 999},
		SetCursor: true, CursorHeight: 20, CursorHash: "h20",
		Passes: []store.Pass{{Kind: "scan", FromHeight: 0, ToHeight: 20}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRunOK(ctx, db, id, run, 20); err != nil {
		t.Fatal(err)
	}
}

func TestSyncAPIs(t *testing.T) {
	e := newAcctEnv(t, true)
	id := syncAcct(t, e, 0)
	ids := strconv.FormatInt(id, 10)
	seedChain(t, e, id)

	u := e.apiJSON(t, "/api/accounts/"+ids+"/utxos", 200)["utxos"].([]any)
	if len(u) != 2 {
		t.Fatalf("utxos %v", u)
	}
	first := u[0].(map[string]any) // 높이가 높은 순
	if first["txid"] != "tx2" || first["confirmations"] != float64(10) || first["branch"] != float64(1) ||
		first["index"] != float64(1) || first["value_sats"] != float64(3000) || first["block_height"] != float64(11) {
		t.Fatalf("utxo %v", first)
	}
	if v, ok := first["locked_by_draft_id"]; !ok || v != nil {
		t.Fatalf("locked_by_draft_id %v", first)
	}
	if v, ok := first["spent_by_mempool_txid"]; !ok || v != nil {
		t.Fatalf("spent_by_mempool_txid %v", first)
	}

	txs := e.apiJSON(t, "/api/accounts/"+ids+"/transactions", 200)["transactions"].([]any)
	if len(txs) != 2 {
		t.Fatalf("transactions %v", txs)
	}
	t0 := txs[0].(map[string]any)
	if t0["txid"] != "tx2" || t0["category"] != "incoming" || t0["received_sats"] != float64(3000) ||
		t0["sent_sats"] != float64(0) || t0["net_sats"] != float64(3000) || t0["confirmations"] != float64(10) ||
		t0["block_time"] != "2023-11-14T22:23:20Z" && t0["block_time"] != "2023-11-14T22:33:20Z" ||
		t0["fee_paid_by_sender"] != true || t0["internal_move"] != false {
		t.Fatalf("tx %v", t0)
	}
	if v, ok := t0["fee_sats"]; !ok || v != nil {
		t.Fatalf("fee_sats %v", t0)
	}

	runs := e.apiJSON(t, "/api/sync/runs?account="+ids, 200)["runs"].([]any)
	if len(runs) != 1 {
		t.Fatalf("runs %v", runs)
	}
	r0 := runs[0].(map[string]any)
	if r0["account_id"] != float64(id) || r0["trigger"] != "register" || r0["result"] != "ok" ||
		r0["end_height"] != float64(20) || r0["resumed"] != false || r0["error"] != nil || r0["reorg_rollback_to"] != nil {
		t.Fatalf("run %v", r0)
	}
	ps := r0["passes"].([]any)
	if len(ps) != 1 || ps[0].(map[string]any)["kind"] != "scan" {
		t.Fatalf("passes %v", r0["passes"])
	}
	if all := e.apiJSON(t, "/api/sync/runs", 200)["runs"].([]any); len(all) != 1 {
		t.Fatalf("전체 runs %v", all)
	}
	e.apiJSON(t, "/api/sync/runs?account=abc", 400)
	e.apiJSON(t, "/api/sync/runs?account=999", 404)
	e.apiJSON(t, "/api/accounts/999/utxos", 404)
	e.apiJSON(t, "/api/accounts/999/transactions", 404)

	// 계정 객체
	acct := e.apiJSON(t, "/api/accounts/"+ids, 200)
	bal := acct["balance"].(map[string]any)
	if bal["confirmed_sats"] != float64(8000) || bal["unconfirmed_sats"] != float64(0) || bal["total_sats"] != float64(8000) {
		t.Fatalf("balance %v", bal)
	}
	sy := acct["sync"].(map[string]any)
	lu := sy["last_used"].(map[string]any)
	ke := sy["keep_end"].(map[string]any)
	if sy["state"] != "idle" || sy["checkpoint_height"] != float64(20) || sy["checkpoint_hash"] != "h20" ||
		lu["external"] != float64(3) || lu["internal"] != float64(1) ||
		ke["external"] != float64(13) || ke["internal"] != float64(11) {
		t.Fatalf("sync %v", sy)
	}

	// 상태
	st := e.apiJSON(t, "/api/sync/status", 200)
	if v, ok := st["running"]; !ok || v != nil {
		t.Fatalf("running %v", st)
	}
	if q, ok := st["queue"].([]any); !ok || len(q) != 0 {
		t.Fatalf("queue %v", st["queue"])
	}
	if v, ok := st["next_auto_sync_at"]; !ok || v != nil {
		t.Fatalf("next_auto_sync_at %v", st)
	}
	as := st["accounts"].([]any)
	a0 := as[0].(map[string]any)
	if len(as) != 1 || a0["id"] != float64(id) || a0["state"] != "idle" || a0["checkpoint_height"] != float64(20) {
		t.Fatalf("accounts %v", as)
	}
	wantLocation(t, "요청", e.postPath("/accounts/"+ids+"/sync"), 303, "/sync?notice=queued")
	st = e.apiJSON(t, "/api/sync/status", 200)
	if q := st["queue"].([]any); len(q) != 1 || q[0] != float64(id) {
		t.Fatalf("queue %v", st["queue"])
	}
	if s := st["accounts"].([]any)[0].(map[string]any)["state"]; s != "queued" {
		t.Fatalf("state %v", s)
	}
	_, body := e.get("/sync")
	if !strings.Contains(body, "시험 계정") || !strings.Contains(body, "manual") || !strings.Contains(body, "register") {
		t.Fatalf("/sync 화면 %s", body)
	}
}

func TestSyncAPIAuth(t *testing.T) {
	e := newAcctEnv(t, true)
	for _, p := range []string{"/api/accounts/1/utxos", "/api/accounts/1/transactions", "/api/sync/status", "/api/sync/runs"} {
		r := e.do(req{method: "GET", path: p})
		wantStatus(t, p, r, 401)
		var v map[string]string
		if err := json.Unmarshal([]byte(bodyOf(r)), &v); err != nil || v["error"] != "로그인이 필요하다" {
			t.Fatalf("%s: %v", p, err)
		}
	}
}

// 일꾼이 도는 동안 지우면 기다리다 500으로 끝나고 deleting이 되돌려진다(6.4.7절).
func TestDeleteWaitTimeoutRestores(t *testing.T) {
	e := newAcctEnv(t, true)
	id := syncAcct(t, e, 0)
	ids := strconv.FormatInt(id, 10)
	release := make(chan struct{})
	w := syncer.New(syncer.Options{DB: e.s.opts.DB, Chain: "regtest",
		Node: func(ctx context.Context) (syncer.Node, error) {
			select {
			case <-release:
			case <-ctx.Done():
			}
			return nil, syncer.ErrNoRPC
		}})
	w.Start(context.Background())
	t.Cleanup(func() { close(release); w.Stop() })
	e.s.sync = w
	e.s.deleteWait = 100 * time.Millisecond
	w.Request(id, "manual")
	deadline := time.Now().Add(5 * time.Second)
	for w.Status().Running == nil {
		if time.Now().After(deadline) {
			t.Fatal("일꾼이 돌지 않는다")
		}
		time.Sleep(5 * time.Millisecond)
	}
	r := e.postPath("/accounts/" + ids + "/delete")
	b := bodyOf(r)
	wantStatus(t, "삭제", r, 500)
	if !strings.Contains(b, "동기화를 멈추지 못했다. 잠시 뒤 다시 지운다") {
		t.Fatalf("본문 %q", b)
	}
	if code, _ := e.get("/accounts/" + ids); code != 200 {
		t.Fatalf("deleting이 되돌려지지 않았다 %d", code)
	}
	if res := w.Request(id, "manual"); res == syncer.Rejected {
		t.Fatal("되돌린 뒤에도 요청을 막는다")
	}
}

func TestSyncRejectedWhileDeleting(t *testing.T) {
	e := newAcctEnv(t, true)
	id := syncAcct(t, e, 0)
	e.s.sync.Remove(id)
	wantStatus(t, "막힌 계정", e.postPath("/accounts/"+strconv.FormatInt(id, 10)+"/sync"), 404)
}

func TestSyncStatusNextAutoAndRecollecting(t *testing.T) {
	e := newAcctEnv(t, true)
	id := syncAcct(t, e, 0)
	ids := strconv.FormatInt(id, 10)
	w := syncer.New(syncer.Options{DB: e.s.opts.DB, Chain: "regtest", SyncInterval: time.Hour,
		Node: func(ctx context.Context) (syncer.Node, error) { return nil, syncer.ErrNoRPC }})
	e.s.sync = w
	st := e.apiJSON(t, "/api/sync/status", 200)
	if v, ok := st["next_auto_sync_at"]; !ok || v != nil {
		t.Fatalf("시작 전 %v", st)
	}
	w.Start(context.Background())
	t.Cleanup(w.Stop)
	st = e.apiJSON(t, "/api/sync/status", 200)
	s, ok := st["next_auto_sync_at"].(string)
	if !ok {
		t.Fatalf("next_auto_sync_at %v", st["next_auto_sync_at"])
	}
	at, err := time.Parse(time.RFC3339, s)
	if err != nil || !strings.HasSuffix(s, "Z") || at.Before(time.Now().Add(59*time.Minute)) {
		t.Fatalf("시각 %q %v", s, err)
	}
	if _, body := e.get("/sync"); !strings.Contains(body, "다음 자동 동기화: "+s) {
		t.Fatalf("/sync 화면 %s", body)
	}

	// 다시 수집 중
	db := e.s.opts.DB
	if _, err := db.Exec(`UPDATE sync_state SET first_synced_at='2020-01-01T00:00:00Z' WHERE account_id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, body := e.get("/accounts/" + ids); strings.Contains(body, "다시 수집 중") || strings.Contains(body, "첫 동기화 중") {
		t.Fatalf("평소 화면 %s", body)
	}
	if _, err := db.Exec(`INSERT INTO sync_runs(account_id, trigger, started_at, start_height, reorg_rollback_to) VALUES(?, 'auto', '2020-01-02T00:00:00Z', 0, -1)`, id); err != nil {
		t.Fatal(err)
	}
	if _, body := e.get("/accounts/" + ids); !strings.Contains(body, "다시 수집 중") || strings.Contains(body, "첫 동기화 중") {
		t.Fatalf("다시 수집 화면 %s", body)
	}
}
