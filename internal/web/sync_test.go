package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"watchdog-wallet/internal/corerpc"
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
	if err := store.FinishRunOK(ctx, db, id, run, 20, ""); err != nil {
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
		r0["end_height"] != float64(20) || r0["resumed"] != float64(0) || r0["error"] != nil || r0["reorg_rollback_to"] != nil {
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

// 취소에 응하지 않는 실행이 도는 동안 지우면 취소하고 30초(시험에서는 짧게) 기다리다 500으로 끝나고 deleting이 되돌려진다(6.4.7절).
func TestDeleteWaitTimeoutRestores(t *testing.T) {
	e := newAcctEnv(t, true)
	id := syncAcct(t, e, 0)
	ids := strconv.FormatInt(id, 10)
	release := make(chan struct{})
	w := syncer.New(syncer.Options{DB: e.s.opts.DB, Chain: "testnet4",
		Node: func(ctx context.Context) (syncer.Node, error) {
			<-release // 취소에 응하지 않는 실행이다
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
	w := syncer.New(syncer.Options{DB: e.s.opts.DB, Chain: "testnet4", SyncInterval: time.Hour,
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
	_, body := e.get("/sync")
	m := regexp.MustCompile(`다음 자동 동기화: <time datetime="([^"]+)">([^<]+)</time>`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("/sync 화면 %s", body)
	}
	if !regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d (\p{L}+|[+-]\d{2}(\d{2})?)$`).MatchString(m[2]) {
		t.Fatalf("화면 표기 %q", m[2])
	}
	shown, err := time.ParseInLocation("2006-01-02 15:04:05 MST", m[2], time.Local)
	if err != nil || !shown.Truncate(time.Second).Equal(at.Truncate(time.Second)) {
		t.Fatalf("화면 시각 %q, API %q (%v)", m[2], s, err)
	}
	if m[1] != s {
		t.Fatalf("datetime %q, API %q", m[1], s)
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

// 도는 실행을 지우면 취소하고 끝나기를 기다린 뒤 계정을 지운다(6.4.7절 2단계).
func TestDeleteCancelsRunningSync(t *testing.T) {
	e := newAcctEnv(t, true)
	id := syncAcct(t, e, 0)
	ids := strconv.FormatInt(id, 10)
	entered := make(chan struct{}, 1)
	w := syncer.New(syncer.Options{DB: e.s.opts.DB, Chain: "testnet4",
		Node: func(ctx context.Context) (syncer.Node, error) {
			entered <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		}})
	w.Start(context.Background())
	t.Cleanup(w.Stop)
	e.s.sync = w
	e.s.deleteWait = 5 * time.Second
	w.Request(id, "manual")
	<-entered
	wantLocation(t, "삭제", e.postPath("/accounts/"+ids+"/delete"), 303, "/")
	if code, _ := e.get("/accounts/" + ids); code != 404 {
		t.Fatalf("계정이 남았다 %d", code)
	}
	if st := w.Status(); st.Running != nil {
		t.Fatal("실행이 남았다")
	}
}

func TestSyncCancelRoute(t *testing.T) {
	e := newAcctEnv(t, true)
	id := syncAcct(t, e, 0)
	ids := strconv.FormatInt(id, 10)
	p := "/accounts/" + ids + "/sync/cancel"

	// 로그인 없이는 /sync로 가지 않는다
	if r := e.do(req{method: "POST", path: p}); r.Header.Get("Location") == "/sync" {
		t.Fatal("로그인 없이 취소가 받아들여졌다")
	}
	// 서 있지 않으면 아무 일도 없이 303
	wantLocation(t, "대기 아님", e.postPath(p), 303, "/sync")
	if s := e.s.sync.State(id); s != "idle" {
		t.Fatalf("상태 %s", s)
	}
	// 대기 줄에 있으면 빼고 cancelled
	e.s.sync.Request(id, "manual")
	wantLocation(t, "대기 중", e.postPath(p), 303, "/sync")
	if q := e.s.sync.Status().Queue; len(q) != 0 {
		t.Fatalf("queue %v", q)
	}
	st := e.apiJSON(t, "/api/sync/status", 200)
	if s := st["accounts"].([]any)[0].(map[string]any)["state"]; s != "cancelled" {
		t.Fatalf("state %v", s)
	}
	// 없는 계정, 잘못된 ID, 지우는 중인 계정은 404
	wantStatus(t, "없는 계정", e.postPath("/accounts/999/sync/cancel"), 404)
	wantStatus(t, "잘못된 ID", e.postPath("/accounts/abc/sync/cancel"), 404)
	if err := store.MarkDeleting(context.Background(), e.s.opts.DB, id); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, "지우는 중", e.postPath(p), 404)
}

// resumed는 JSON에 정수 0 또는 1로 나간다(PRD 4.2절, AT-RESUME-02, AT-RESUME-03).
func TestAPIRunsResumedInteger(t *testing.T) {
	e := newAcctEnv(t, true)
	id := syncAcct(t, e, 0)
	ctx := context.Background()
	if _, err := store.CreateRun(ctx, e.s.opts.DB, id, "startup", 5, true); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateRun(ctx, e.s.opts.DB, id, "manual", 5, false); err != nil {
		t.Fatal(err)
	}
	resp := e.do(req{method: "GET", path: "/api/sync/runs?account=" + strconv.FormatInt(id, 10), token: e.tok})
	var raw struct {
		Runs []map[string]json.RawMessage `json:"runs"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(raw.Runs) != 2 {
		t.Fatalf("runs %d", len(raw.Runs))
	}
	// 새것부터: manual(0), startup(1)
	if got := string(raw.Runs[0]["resumed"]); got != "0" {
		t.Errorf("manual resumed = %s", got)
	}
	if got := string(raw.Runs[1]["resumed"]); got != "1" {
		t.Errorf("startup resumed = %s", got)
	}
}

func TestNewAPIRunning(t *testing.T) {
	if newAPIRunning(nil) != nil {
		t.Fatal("running이 없으면 nil")
	}
	// 실행 행이 생기기 전의 계정은 일꾼이 running으로 내보내지 않는다(syncer.Status). 목표 높이를 아직 모르면 percent 0
	o := newAPIRunning(&syncer.Running{AccountID: 3, RunID: 5, CursorHeight: 9, HasRunID: true, HasCursor: true})
	b, _ := json.Marshal(o)
	if string(b) != `{"account_id":3,"run_id":5,"phase":"scan","cursor_height":9,"target_height":null,"percent":0,"backfill":null}` {
		t.Errorf("목표 모름: %s", b)
	}
	// 본 훑기
	o = newAPIRunning(&syncer.Running{AccountID: 1, RunID: 7, CursorHeight: 120, TargetHeight: 300,
		HasRunID: true, HasCursor: true, HasTarget: true})
	b, _ = json.Marshal(o)
	if string(b) != `{"account_id":1,"run_id":7,"phase":"scan","cursor_height":120,"target_height":300,"percent":40.2,"backfill":null}` {
		t.Errorf("본 훑기: %s", b)
	}
	// 되짚기 중에도 cursor_height, target_height는 본 훑기 값
	o = newAPIRunning(&syncer.Running{AccountID: 1, RunID: 7, CursorHeight: 120, TargetHeight: 300,
		HasRunID: true, HasCursor: true, HasTarget: true, InBackfill: true, BfCursor: 40, BfTarget: 120})
	b, _ = json.Marshal(o)
	if string(b) != `{"account_id":1,"run_id":7,"phase":"backfill","cursor_height":120,"target_height":300,"percent":33.9,"backfill":{"from_height":0,"cursor_height":40,"target_height":120}}` {
		t.Errorf("되짚기: %s", b)
	}
	// 멤풀 단계
	o = newAPIRunning(&syncer.Running{AccountID: 1, RunID: 7, CursorHeight: 300, TargetHeight: 300,
		HasRunID: true, HasCursor: true, HasTarget: true, InMempool: true})
	b, _ = json.Marshal(o)
	if string(b) != `{"account_id":1,"run_id":7,"phase":"mempool","cursor_height":300,"target_height":300,"percent":100,"backfill":null}` {
		t.Errorf("멤풀: %s", b)
	}
}

func TestProgressText(t *testing.T) {
	cases := []struct {
		r    syncer.Running
		want string
	}{
		{syncer.Running{CursorHeight: 120, TargetHeight: 300, HasCursor: true, HasTarget: true}, "본 훑기 120 / 300 (40.2%)"},
		{syncer.Running{CursorHeight: 299, TargetHeight: 299, HasCursor: true, HasTarget: true}, "본 훑기 299 / 299 (100.0%)"},
		{syncer.Running{HasCursor: true, CursorHeight: 5}, "본 훑기 준비 중"},
		{syncer.Running{HasCursor: true, CursorHeight: -1, TargetHeight: 300, HasTarget: true}, "본 훑기 없음 / 300 (0.0%)"},
		{syncer.Running{TargetHeight: 300, HasTarget: true}, "본 훑기 없음 / 300 (0.0%)"},
		{syncer.Running{}, "본 훑기 준비 중"},
		{syncer.Running{CursorHeight: 120, TargetHeight: 300, HasCursor: true, HasTarget: true,
			InBackfill: true, BfCursor: 40, BfTarget: 120}, "되짚기 40 / 120 (33.9%)"},
		{syncer.Running{CursorHeight: 300, TargetHeight: 300, HasCursor: true, HasTarget: true, InMempool: true}, "멤풀 반영 300 / 300 (100.0%)"},
		{syncer.Running{CursorHeight: 120, TargetHeight: 300, HasCursor: true, HasTarget: true, InMempool: true}, "멤풀 반영 120 / 300 (40.2%)"},
		{syncer.Running{CursorHeight: 120, TargetHeight: 300, HasCursor: true, HasTarget: true, InMempool: true,
			InBackfill: true, BfCursor: 40, BfTarget: 120}, "되짚기 40 / 120 (33.9%)"},
		{syncer.Running{InMempool: true}, "멤풀 반영 중"},
		{syncer.Running{CursorHeight: 300, TargetHeight: 300, HasCursor: true, HasTarget: true, InFees: true}, "수수료 채우기 300 / 300 (100.0%)"},
		{syncer.Running{CursorHeight: 120, TargetHeight: 300, HasCursor: true, HasTarget: true, InFees: true}, "수수료 채우기 120 / 300 (40.2%)"},
		{syncer.Running{InFees: true}, "수수료 채우기 중"},
		{syncer.Running{CursorHeight: 120, TargetHeight: 300, HasCursor: true, HasTarget: true, InFees: true,
			InBackfill: true, BfCursor: 40, BfTarget: 120}, "되짚기 40 / 120 (33.9%)"},
	}
	for _, c := range cases {
		if got := progressText(&c.r); got != c.want {
			t.Errorf("got %q want %q", got, c.want)
		}
	}
}

func renderFragment(t *testing.T, e *acctEnv, v *syncView) string {
	t.Helper()
	var sb strings.Builder
	if err := e.s.fragments["sync_fragment"].ExecuteTemplate(&sb, "sync_fragment", v); err != nil {
		t.Fatal(err)
	}
	return sb.String()
}

func TestSyncFragmentTemplate(t *testing.T) {
	e := newAcctEnv(t, true)
	out := renderFragment(t, e, &syncView{Running: "a: 본 훑기 120 / 300 (40.2%)", Every: "2s",
		Accounts: []syncAcctRow{{ID: 4, Label: "a", State: "running"}}})
	for _, want := range []string{`hx-get="/fragments/sync"`, `hx-trigger="every 2s"`, `hx-swap="outerHTML"`,
		"본 훑기 120 / 300 (40.2%)", `action="/accounts/4/sync/cancel"`} {
		if !strings.Contains(out, want) {
			t.Errorf("조각에 %q 없음", want)
		}
	}
	if strings.Contains(out, "<script") || strings.Contains(out, " onclick") {
		t.Error("인라인 스크립트")
	}
	if !strings.Contains(renderFragment(t, e, &syncView{Every: "10s"}), `hx-trigger="every 10s"`) {
		t.Error("10s 없음")
	}
}

func TestSyncFragmentRoute(t *testing.T) {
	e := newAcctEnv(t, true)
	id := syncAcct(t, e, 0)
	ids := strconv.FormatInt(id, 10)
	// 로그인 필요
	wantLocation(t, "로그인 없음", e.do(req{method: "GET", path: "/fragments/sync"}), 303, "/login")
	r := e.do(req{method: "GET", path: "/fragments/sync", header: map[string]string{"HX-Request": "true"}})
	wantStatus(t, "htmx", r, 401)
	if r.Header.Get("HX-Redirect") != "/login" {
		t.Errorf("HX-Redirect %q", r.Header.Get("HX-Redirect"))
	}

	// 쉴 때
	code, frag := e.get("/fragments/sync")
	if code != 200 {
		t.Fatalf("status %d", code)
	}
	if strings.Contains(frag, "<html") || strings.Contains(frag, "<script") || strings.Contains(frag, "<head") {
		t.Fatal("layout이나 스크립트가 들어갔다")
	}
	for _, want := range []string{`hx-trigger="every 10s"`, `hx-get="/fragments/sync"`, `hx-swap="outerHTML"`,
		`id="sync-running"`, "없음", `action="/accounts/` + ids + `/sync/cancel"`} {
		if !strings.Contains(frag, want) {
			t.Errorf("쉴 때 조각에 %q 없음", want)
		}
	}

	// 일꾼이 바쁠 때(대기 줄에 있다)
	e.s.sync.Request(id, "manual")
	_, frag = e.get("/fragments/sync")
	if !strings.Contains(frag, `hx-trigger="every 2s"`) || !strings.Contains(frag, `id="sync-queue"`) {
		t.Errorf("바쁠 때 조각: %s", frag)
	}

	// 보안 헤더는 다른 화면과 같다
	a := e.do(req{method: "GET", path: "/fragments/sync", token: e.tok})
	b := e.do(req{method: "GET", path: "/sync", token: e.tok})
	for _, h := range []string{"Content-Security-Policy", "X-Content-Type-Options", "Referrer-Policy", "Cache-Control"} {
		if a.Header.Get(h) != b.Header.Get(h) {
			t.Errorf("%s 다름: %q %q", h, a.Header.Get(h), b.Header.Get(h))
		}
	}
	if a.Header.Get("Content-Security-Policy") == "" {
		t.Error("CSP 없음")
	}
}

func TestSyncPageIncludesFragment(t *testing.T) {
	e := newAcctEnv(t, true)
	id := syncAcct(t, e, 0)
	ids := strconv.FormatInt(id, 10)
	_, body := e.get("/sync?notice=queued")
	for _, want := range []string{`id="sync-notice"`, "대기 줄에 세웠다", `hx-get="/fragments/sync"`, `hx-trigger="every 10s"`,
		`id="sync-running"`, `action="/accounts/` + ids + `/sync/cancel"`, "<html"} {
		if !strings.Contains(body, want) {
			t.Errorf("/sync에 %q 없음", want)
		}
	}
	if strings.Index(body, "sync-notice") > strings.Index(body, "sync-fragment") {
		t.Error("notice가 조각 밖 맨 위에 있지 않다")
	}
	if strings.Contains(body, "<script>") || strings.Contains(body, " onclick") {
		t.Error("인라인 스크립트")
	}
	// 계정 요약의 취소 단추
	_, body = e.get("/accounts/" + ids)
	if !strings.Contains(body, `action="/accounts/`+ids+`/sync/cancel"`) {
		t.Error("계정 요약에 취소 폼 없음")
	}
}

// blockNode는 본 훑기의 첫 묶음에서 멈추는 노드다. 높이 20만 해시를 곧바로 돌려준다.
type blockNode struct{ tip int64 }

func (n blockNode) GetBlockchainInfo(context.Context) (*corerpc.BlockchainInfo, error) {
	return &corerpc.BlockchainInfo{Chain: "testnet4", Blocks: n.tip}, nil
}
func (n blockNode) GetNetworkInfo(context.Context) (*corerpc.NetworkInfo, error) {
	return &corerpc.NetworkInfo{Version: 999999999}, nil
}
func (n blockNode) GetIndexInfo(context.Context) (*corerpc.IndexInfo, error) {
	return &corerpc.IndexInfo{Present: true, Synced: true, BestBlockHeight: n.tip}, nil
}
func (n blockNode) GetBlockCount(context.Context) (int64, error) { return n.tip, nil }
func (n blockNode) GetBlockHash(ctx context.Context, h int64) (string, error) {
	if h == 20 {
		return "h20", nil
	}
	<-ctx.Done()
	return "", ctx.Err()
}
func (n blockNode) GetBlockHeader(ctx context.Context, _ string) (*corerpc.BlockHeader, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (n blockNode) GetRawTransactionFee(ctx context.Context, _, _ string) (int64, bool, error) {
	<-ctx.Done()
	return 0, false, ctx.Err()
}
func (n blockNode) GetMempoolEntryFee(ctx context.Context, _ string) (int64, error) {
	<-ctx.Done()
	return 0, ctx.Err()
}
func (n blockNode) DeriveAddresses(_ context.Context, d string, start, end int) ([]string, error) {
	out := []string{}
	for i := start; i <= end; i++ {
		out = append(out, fmt.Sprintf("fake-%s-%d", d, i))
	}
	return out, nil
}
func (n blockNode) ScanBlocksStart(ctx context.Context, _ []corerpc.ScanObject, _, _ int64) (*corerpc.ScanBlocksResult, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (n blockNode) ScanBlocksAbort(context.Context) (bool, error) { return false, nil }
func (n blockNode) GetDescriptorActivity(ctx context.Context, _ []string, _ []corerpc.ScanObject, _ bool) ([]corerpc.ActivityEvent, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// runBlocked는 blockNode로 일꾼을 돌려 계정 id의 실행이 단계 조건에 이를 때까지 기다린다.
func runBlocked(t *testing.T, e *acctEnv, id int64, ready func(*syncer.Running) bool) {
	t.Helper()
	runBlockedTip(t, e, id, 300, ready)
}

// runBlockedTip은 노드의 끝 높이를 정한다. 끝 높이가 체크포인트(20)와 같으면 본 훑기를 건너뛰고 멤풀 호출에서 멈춘다.
func runBlockedTip(t *testing.T, e *acctEnv, id, tip int64, ready func(*syncer.Running) bool) {
	t.Helper()
	w := syncer.New(syncer.Options{DB: e.s.opts.DB, Chain: "testnet4",
		Node: func(context.Context) (syncer.Node, error) { return blockNode{tip: tip}, nil }})
	w.Start(context.Background())
	t.Cleanup(w.Stop)
	e.s.sync = w
	w.Request(id, "manual")
	deadline := time.Now().Add(10 * time.Second)
	for {
		if r := w.Status().Running; r != nil && ready(r) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("실행이 기다리는 단계에 이르지 않았다")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// fragRunning은 조각의 #sync-running 문단 글을 돌려준다.
func fragRunning(t *testing.T, e *acctEnv) string {
	t.Helper()
	_, frag := e.get("/fragments/sync")
	const open = `<p id="sync-running">`
	i := strings.Index(frag, open)
	j := strings.Index(frag[i+1:], "</p>")
	if i < 0 || j < 0 {
		t.Fatalf("sync-running 없음: %s", frag)
	}
	return frag[i+len(open) : i+1+j]
}

func apiRunningOf(t *testing.T, e *acctEnv) map[string]any {
	t.Helper()
	m, ok := e.apiJSON(t, "/api/sync/status", 200)["running"].(map[string]any)
	if !ok {
		t.Fatal("running이 없다")
	}
	return m
}

func TestFragmentMatchesAPIRunning(t *testing.T) {
	// 체크포인트가 없을 때(cursor -1)
	e := newAcctEnv(t, true)
	id := syncAcct(t, e, 0)
	runBlocked(t, e, id, func(r *syncer.Running) bool { return r.HasTarget })
	api := apiRunningOf(t, e)
	if api["cursor_height"].(float64) != -1 || api["target_height"].(float64) != 300 || api["percent"].(float64) != 0 {
		t.Fatalf("api %v", api)
	}
	var label string
	if err := e.s.opts.DB.QueryRow(`SELECT label FROM accounts WHERE id=?`, id).Scan(&label); err != nil {
		t.Fatal(err)
	}
	if got := fragRunning(t, e); got != label+": 본 훑기 없음 / 300 (0.0%)" {
		t.Fatalf("조각 %q", got)
	}

	// 체크포인트 20에서 본 훑기
	e = newAcctEnv(t, true)
	id = syncAcct(t, e, 0)
	seedChain(t, e, id)
	runBlocked(t, e, id, func(r *syncer.Running) bool { return r.HasTarget })
	api = apiRunningOf(t, e)
	want := fmt.Sprintf("%s: 본 훑기 %d / %d (%.1f%%)", label, int(api["cursor_height"].(float64)),
		int(api["target_height"].(float64)), api["percent"].(float64))
	if api["phase"] != "scan" || api["cursor_height"].(float64) != 20 || api["target_height"].(float64) != 300 {
		t.Fatalf("api %v", api)
	}
	if got := fragRunning(t, e); got != want || !strings.Contains(got, "본 훑기 20 / 300 (7.0%)") {
		t.Fatalf("조각 %q, 기대 %q", got, want)
	}

	// 되짚기
	e = newAcctEnv(t, true)
	id = syncAcct(t, e, 0)
	seedChain(t, e, id)
	if _, err := e.s.opts.DB.Exec(`UPDATE sync_state SET bf_from_0=0, bf_to_0=5, bf_from_1=0, bf_to_1=5,
  bf_cursor_height=40, bf_target_height=120 WHERE account_id=?`, id); err != nil {
		t.Fatal(err)
	}
	runBlocked(t, e, id, func(r *syncer.Running) bool { return r.InBackfill })
	api = apiRunningOf(t, e)
	bf := api["backfill"].(map[string]any)
	want = fmt.Sprintf("%s: 되짚기 %d / %d (%.1f%%)", label, int(bf["cursor_height"].(float64)),
		int(bf["target_height"].(float64)), api["percent"].(float64))
	if api["phase"] != "backfill" || want != label+": 되짚기 40 / 120 (33.9%)" {
		t.Fatalf("api %v, want %q", api, want)
	}
	if got := fragRunning(t, e); got != want {
		t.Fatalf("조각 %q, 기대 %q", got, want)
	}

	// 멤풀 단계: 체크포인트(20)가 노드의 끝과 같아 본 훑기를 건너뛰고 멤풀 호출에서 멈춘다.
	e = newAcctEnv(t, true)
	id = syncAcct(t, e, 0)
	seedChain(t, e, id)
	runBlockedTip(t, e, id, 20, func(r *syncer.Running) bool { return r.InMempool })
	api = apiRunningOf(t, e)
	want = fmt.Sprintf("%s: 멤풀 반영 %d / %d (%.1f%%)", label, int(api["cursor_height"].(float64)),
		int(api["target_height"].(float64)), api["percent"].(float64))
	if api["phase"] != "mempool" || api["backfill"] != nil || want != label+": 멤풀 반영 20 / 20 (100.0%)" {
		t.Fatalf("api %v, want %q", api, want)
	}
	if got := fragRunning(t, e); got != want {
		t.Fatalf("조각 %q, 기대 %q", got, want)
	}
}

// 멤풀 행(block_height NULL)이 있을 때 5.5절의 API 값과 계정 요약 화면.
func TestMempoolRowsInAPIsAndSummary(t *testing.T) {
	e := newAcctEnv(t, true)
	id := syncAcct(t, e, 0)
	ids := strconv.FormatInt(id, 10)
	seedChain(t, e, id)
	ctx := context.Background()
	db := e.s.opts.DB
	var a0, a1 string
	_ = db.QueryRow(`SELECT address FROM addresses WHERE account_id=? AND branch=0 AND idx=3`, id).Scan(&a0)
	_ = db.QueryRow(`SELECT address FROM addresses WHERE account_id=? AND branch=1 AND idx=1`, id).Scan(&a1)
	run, err := store.CreateRun(ctx, db, id, "manual", 21, false)
	if err != nil {
		t.Fatal(err)
	}
	// 확정 출력 tx1:0(5000)을 멤풀 거래 mt가 쓰고 잔돈 4000을 받는다.
	err = store.ApplyMempool(ctx, db, store.MempoolResult{AccountID: id, RunID: run,
		Receives:  []store.ReceiveEvent{{TxID: "mt", Vout: 0, ValueSats: 4000, Address: a1, Branch: 1, Index: 1}},
		Spends:    []store.SpendEvent{{PrevTxID: "tx1", PrevVout: 0, SpendTxID: "mt", ValueSats: 5000, Address: a0}},
		KeepEnd:   [2]int{13, 11},
		WindowEnd: [2]int{999, 999}})
	if err != nil {
		t.Fatal(err)
	}

	byTx := map[string]map[string]any{}
	for _, x := range e.apiJSON(t, "/api/accounts/"+ids+"/utxos", 200)["utxos"].([]any) {
		m := x.(map[string]any)
		byTx[m["txid"].(string)] = m
	}
	if len(byTx) != 3 {
		t.Fatalf("utxos %v", byTx)
	}
	if m := byTx["mt"]; m == nil || m["block_height"] != nil || m["confirmations"] != float64(0) || m["value_sats"] != float64(4000) ||
		m["spent_by_mempool_txid"] != nil {
		t.Fatalf("멤풀 출력 %v", m)
	}
	if m := byTx["tx1"]; m == nil || m["spent_by_mempool_txid"] != "mt" || m["block_height"] != float64(10) {
		t.Fatalf("쓰는 중인 출력 %v", m)
	}
	if m := byTx["tx2"]; m == nil || m["spent_by_mempool_txid"] != nil {
		t.Fatalf("tx2 %v", m)
	}

	var mt map[string]any
	for _, x := range e.apiJSON(t, "/api/accounts/"+ids+"/transactions", 200)["transactions"].([]any) {
		if m := x.(map[string]any); m["txid"] == "mt" {
			mt = m
		}
	}
	if mt == nil {
		t.Fatal("멤풀 거래가 목록에 없다")
	}
	if v, ok := mt["block_height"]; !ok || v != nil || mt["confirmations"] != float64(0) {
		t.Fatalf("멤풀 거래 %v", mt)
	}

	bal := e.apiJSON(t, "/api/accounts/"+ids, 200)["balance"].(map[string]any)
	if bal["confirmed_sats"] != float64(3000) || bal["unconfirmed_sats"] != float64(4000) || bal["total_sats"] != float64(7000) {
		t.Fatalf("balance %v", bal)
	}
	_, page := e.get("/accounts/" + ids)
	want := `<th scope="row">미확인</th><td>` + amountHTML(4000) + `</td>`
	if !strings.Contains(page, want) {
		t.Fatalf("요약 화면에 %q 없음", want)
	}
}

func TestStateText(t *testing.T) {
	cases := []struct {
		state string
		recol bool
		want  string
	}{
		{"queued", false, "대기 중"}, {"running", false, "동기화 중"}, {"running", true, "다시 수집 중"},
		{"idle", false, "쉬는 중"}, {"idle", true, "쉬는 중"}, {"error", false, "오류"},
		{"cancelled", false, "취소됨"}, {"weird", false, "weird"},
	}
	for _, c := range cases {
		if got := stateText(c.state, c.recol); got != c.want {
			t.Errorf("stateText(%q,%v) = %q, want %q", c.state, c.recol, got, c.want)
		}
	}
}

func TestRollbackColumn(t *testing.T) {
	n, h := int64(-1), int64(120)
	if rollbackText(nil) != "" || rollbackText(&n) != "처음부터" || rollbackText(&h) != "120" {
		t.Fatalf("rollbackText: %q %q %q", rollbackText(nil), rollbackText(&n), rollbackText(&h))
	}
	body := renderFragment(t, newAcctEnv(t, true), &syncView{Every: "10s", Runs: []syncRunRow{
		{Label: "a", Rollback: ""}, {Label: "b", Rollback: "처음부터"}, {Label: "c", Rollback: "120"},
	}})
	if !strings.Contains(body, "<th>끝 높이</th><th>되돌린 높이</th><th>오류</th>") {
		t.Errorf("머리 순서가 다르다: %s", body)
	}
	for _, w := range []string{"<td></td><td></td><td></td></tr>", "<td>처음부터</td><td></td></tr>", "<td>120</td><td></td></tr>"} {
		if !strings.Contains(body, w) {
			t.Errorf("%q 없음: %s", w, body)
		}
	}
}

func TestDashboardMarkers(t *testing.T) {
	e := newAcctEnv(t, true)
	id1 := syncAcct(t, e, 0)
	id2 := syncAcct(t, e, 1)
	seedChain(t, e, id1)
	db := e.s.opts.DB
	var addr string
	if err := db.QueryRow(`SELECT address FROM addresses WHERE account_id=? AND branch=0 AND idx=0`, id2).Scan(&addr); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO utxos(account_id,txid,vout,value_sats,address,branch,idx) VALUES(?,'tx0',0,1234,?,0,0)`, id2, addr); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO transactions(account_id,txid,received_sats,sent_sats,net_sats,first_seen_at) VALUES(?,'tx0',1234,0,1234,'2024-01-01T00:00:00Z')`, id2); err != nil {
		t.Fatal(err)
	}
	// 계정 1은 첫 동기화를 마쳤고, 계정 2는 아직이다.
	if _, err := db.Exec(`UPDATE sync_state SET first_synced_at='2020-01-01T00:00:00.000000000Z', last_synced_at='2020-01-01T00:00:00.000000000Z' WHERE account_id=?`, id1); err != nil {
		t.Fatal(err)
	}
	_, body := e.get("/")
	row := func(id int64) string {
		m := regexp.MustCompile(fmt.Sprintf(`<tr data-account-id="%d"[^>]*>.*`, id)).FindString(body)
		if m == "" {
			t.Fatalf("계정 %d 줄 없음\n%s", id, body)
		}
		return m
	}
	r1, r2 := row(id1), row(id2)
	for _, w := range []string{`data-total-sats="8000"`, `data-confirmed-sats="8000"`, amountHTML(8000),
		amountHTML(0)} {
		if !strings.Contains(r1, w) {
			t.Errorf("계정 1 줄에 %q 없음: %s", w, r1)
		}
	}
	for _, w := range []string{`data-total-sats="1234"`, `data-confirmed-sats="0"`, amountHTML(1234)} {
		if !strings.Contains(r2, w) {
			t.Errorf("계정 2 줄에 %q 없음: %s", w, r2)
		}
	}
	if strings.Contains(r1, "첫 동기화 중") || strings.Contains(r1, "다시 수집 중") || !strings.Contains(r2, "첫 동기화 중, 잔액이 아직 모자랄 수 있다") {
		t.Errorf("안내 문구가 조건과 다르다\n%s\n%s", r1, r2)
	}
	if strings.Contains(r1, "없음") || !strings.Contains(r2, "없음") {
		t.Errorf("마지막 동기화 시각 표기\n%s\n%s", r1, r2)
	}
	if !strings.Contains(body, `data-dashboard-total-sats="9234"`) || !strings.Contains(body, amountHTML(9234)) {
		t.Errorf("합계 없음\n%s", body)
	}
	// 최근 거래: 거래 시각이 늦은 순. 2024년에 처음 본 미확인 tx0, 그다음 2023년 블록의 높이 11, 10.
	var txids []string
	for _, m := range regexp.MustCompile(`data-txid="([^"]*)"`).FindAllStringSubmatch(body, -1) {
		txids = append(txids, m[1])
	}
	if strings.Join(txids, ",") != "tx0,tx2,tx1" {
		t.Errorf("data-txid = %v", txids)
	}
	if strings.Contains(body, "http:") || strings.Contains(body, "https:") {
		t.Error("바깥 주소")
	}

	// 다시 수집 중: 계정 1만 문구가 바뀐다.
	if _, err := db.Exec(`INSERT INTO sync_runs(account_id, trigger, started_at, start_height, reorg_rollback_to) VALUES(?, 'auto', '2020-01-02T00:00:00Z', 0, -1)`, id1); err != nil {
		t.Fatal(err)
	}
	_, body = e.get("/")
	if !strings.Contains(row(id1), "다시 수집 중, 잔액이 아직 모자랄 수 있다") || strings.Contains(row(id2), "다시 수집 중") {
		t.Errorf("다시 수집 문구\n%s", body)
	}
}

func TestDashboardEmpty(t *testing.T) {
	e := newAcctEnv(t, false)
	_, body := e.get("/")
	if !strings.Contains(body, "거래가 없다") || !strings.Contains(body, `data-dashboard-total-sats="0"`) || strings.Contains(body, "data-txid") {
		t.Errorf("빈 대시보드\n%s", body)
	}
}

// amountHTML은 "amount" 템플릿이 그리는 금액 한 값이다. BTC 줄과 sats 줄 사이는 <br>이다(5.1절).
func amountHTML(sats int64) string {
	return `<span class="amount"><span class="amount__btc">` + formatBTC(sats) + `</span><br><span class="amount__sats">` + formatSats(sats) + `</span></span>`
}
