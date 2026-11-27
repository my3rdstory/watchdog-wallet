package store

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func syncFixture(t *testing.T) (*Store, int64, int64) {
	t.Helper()
	s := open(t, t.TempDir(), "regtest")
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()
	id, err := InsertAccount(ctx, s.DB(), newAcct("tpub-sync", "native_segwit"), addrs("e", 10), addrs("i", 10))
	if err != nil {
		t.Fatal(err)
	}
	run, err := CreateRun(ctx, s.DB(), id, "register", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	return s, id, run
}

func ip(i int) *int { return &i }

func txMap(t *testing.T, s *Store, id int64) map[string]TxRow {
	t.Helper()
	rows, err := ListTransactions(context.Background(), s.DB(), id)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]TxRow{}
	for _, r := range rows {
		m[r.TxID] = r
	}
	return m
}

func TestApplyBatchIdempotentAndMixed(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	b := BatchResult{AccountID: id, RunID: run,
		Receives: []ReceiveEvent{
			{"tx1", 0, 5000, "e-0", 0, 0, 10, "h10"},
			{"tx2", 1, 3000, "i-1", 1, 1, 11, "h11"},
		},
		Spends:       []SpendEvent{{"tx1", 0, "tx2", 0, 5000, "e-0", 11, "h11"}},
		BlockTimes:   map[string]int64{"h10": 100, "h11": 110},
		NewAddresses: []NewAddress{{0, 10, "e-10"}},
		KeepEnd:      [2]int{9, 9}, WindowEnd: [2]int{999, 999},
	}
	for i := 0; i < 2; i++ {
		if err := ApplyBatch(ctx, s.DB(), b); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, s, `SELECT count(*) FROM utxos`); n != 2 {
		t.Errorf("utxos = %d", n)
	}
	if n := count(t, s, `SELECT count(*) FROM spends`); n != 1 {
		t.Errorf("spends = %d", n)
	}
	if n := count(t, s, `SELECT count(*) FROM addresses WHERE account_id=?`, id); n != 21 {
		t.Errorf("addresses = %d", n)
	}
	m := txMap(t, s, id)
	if r := m["tx2"]; r.ReceivedSats != 3000 || r.SentSats != 5000 || r.NetSats != -2000 || r.BlockTime == nil || *r.BlockTime != 110 {
		t.Errorf("tx2 = %+v", r)
	}
	if r := m["tx1"]; r.ReceivedSats != 5000 || r.SentSats != 0 || r.Category() != "incoming" || !r.FeePaidBySender() {
		t.Errorf("tx1 = %+v", r)
	}
	if n := count(t, s, `SELECT used FROM addresses WHERE account_id=? AND address='e-0'`, id); n != 1 {
		t.Errorf("used = %d", n)
	}
	lu, err := LastUsed(ctx, s.DB(), id)
	if err != nil || lu[0] == nil || *lu[0] != 0 || lu[1] == nil || *lu[1] != 1 {
		t.Errorf("LastUsed = %v %v", lu, err)
	}
}

func TestSpendTxChangeRecomputesOld(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	base := BatchResult{AccountID: id, RunID: run,
		Receives: []ReceiveEvent{{"tx1", 0, 5000, "e-0", 0, 0, 10, "h10"}},
		Spends:   []SpendEvent{{"tx1", 0, "old", 0, 5000, "e-0", 0, ""}}}
	// 멤풀 지출: 높이 없음으로 넣으려면 직접 넣는다.
	if err := ApplyBatch(ctx, s.DB(), BatchResult{AccountID: id, RunID: run, Receives: base.Receives}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO spends(account_id,prev_txid,prev_vout,spend_txid,spend_vin,value_sats,address) VALUES(?, 'tx1',0,'old',0,5000,'e-0')`, id); err != nil {
		t.Fatal(err)
	}
	tx, err := s.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := RecomputeTx(ctx, tx, id, "old", nil); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, ok := txMap(t, s, id)["old"]; !ok {
		t.Fatal("old 거래가 없다")
	}
	if err := ApplyBatch(ctx, s.DB(), BatchResult{AccountID: id, RunID: run,
		Spends: []SpendEvent{{"tx1", 0, "new", 2, 5000, "e-0", 12, "h12"}}}); err != nil {
		t.Fatal(err)
	}
	m := txMap(t, s, id)
	if _, ok := m["old"]; ok {
		t.Error("옛 거래가 남았다")
	}
	if r := m["new"]; r.SentSats != 5000 || r.BlockHeight == nil || *r.BlockHeight != 12 {
		t.Errorf("new = %+v", r)
	}
}

func TestRecomputeKeepsFeeAndFirstSeen(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	if err := ApplyBatch(ctx, s.DB(), BatchResult{AccountID: id, RunID: run,
		Receives: []ReceiveEvent{{"tx1", 0, 5000, "e-0", 0, 0, 10, "h10"}}, BlockTimes: map[string]int64{"h10": 7}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE transactions SET fee_sats=123, fee_attempts=2, first_seen_at='2020-01-01T00:00:00Z' WHERE txid='tx1'`); err != nil {
		t.Fatal(err)
	}
	if err := ApplyBatch(ctx, s.DB(), BatchResult{AccountID: id, RunID: run,
		Receives: []ReceiveEvent{{"tx1", 0, 5000, "e-0", 0, 0, 10, "h10"}}}); err != nil {
		t.Fatal(err)
	}
	var fee, att int
	var fs string
	var bt int
	if err := s.DB().QueryRow(`SELECT fee_sats, fee_attempts, first_seen_at, block_time FROM transactions WHERE txid='tx1'`).Scan(&fee, &att, &fs, &bt); err != nil {
		t.Fatal(err)
	}
	if fee != 123 || att != 2 || fs != "2020-01-01T00:00:00Z" || bt != 7 {
		t.Errorf("fee=%d att=%d first=%s time=%d", fee, att, fs, bt)
	}
}

func TestStateMonotonicAnchorsBackfill(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	if err := ApplyBatch(ctx, s.DB(), BatchResult{AccountID: id, RunID: run, KeepEnd: [2]int{20, 30}, WindowEnd: [2]int{1100, 1200}}); err != nil {
		t.Fatal(err)
	}
	if err := ApplyBatch(ctx, s.DB(), BatchResult{AccountID: id, RunID: run, KeepEnd: [2]int{5, 5}, WindowEnd: [2]int{5, 5},
		Backfill: &Backfill{From: [2]*int{ip(10), nil}, To: [2]*int{ip(19), nil}, CursorHeight: 3, TargetHeight: 9}}); err != nil {
		t.Fatal(err)
	}
	st, err := GetSyncState(ctx, s.DB(), id)
	if err != nil {
		t.Fatal(err)
	}
	if st.KeepEnd != [2]int{20, 30} || st.WindowEnd != [2]int{1100, 1200} {
		t.Errorf("줄었다: %+v", st)
	}
	bf := st.Backfill
	if bf == nil || *bf.From[0] != 10 || *bf.To[0] != 19 || bf.From[1] != nil || bf.CursorHeight != 3 || bf.TargetHeight != 9 {
		t.Errorf("backfill = %+v", bf)
	}
	if st.CursorHeight != -1 || st.FirstSyncedAt != nil {
		t.Errorf("state = %+v", st)
	}
	for h := int64(0); h < 250; h++ {
		if err := ApplyBatch(ctx, s.DB(), BatchResult{AccountID: id, RunID: run, SetCursor: true, CursorHeight: h, CursorHash: fmt.Sprintf("h%d", h)}); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, s, `SELECT count(*) FROM sync_anchors WHERE account_id=?`, id); n != 200 {
		t.Errorf("anchors = %d", n)
	}
	if n := count(t, s, `SELECT min(height) FROM sync_anchors WHERE account_id=?`, id); n != 50 {
		t.Errorf("min anchor = %d", n)
	}
	st, err = GetSyncState(ctx, s.DB(), id)
	if err != nil {
		t.Fatal(err)
	}
	if st.CursorHeight != 249 || st.CursorHash == nil || *st.CursorHash != "h249" || st.Backfill != nil {
		t.Errorf("state = %+v", st)
	}
}

func TestPassAppendAndJSON(t *testing.T) {
	p := AppendPass(nil, Pass{Kind: "scan", FromHeight: 0, ToHeight: 99})
	p = AppendPass(p, Pass{Kind: "scan", FromHeight: 100, ToHeight: 199})
	if len(p) != 1 || p[0].ToHeight != 199 {
		t.Fatalf("p = %+v", p)
	}
	p = AppendPass(p, Pass{Kind: "scan", FromHeight: 300, ToHeight: 310})
	if len(p) != 2 {
		t.Fatalf("p = %+v", p)
	}
	bf := Pass{Kind: "backfill", External: &[2]int{10, 19}, FromHeight: 0, ToHeight: 5}
	p = AppendPass(p, bf)
	bf2 := Pass{Kind: "backfill", External: &[2]int{10, 19}, FromHeight: 6, ToHeight: 9}
	p = AppendPass(p, bf2)
	if len(p) != 3 || p[2].ToHeight != 9 {
		t.Fatalf("p = %+v", p)
	}
	p = AppendPass(p, Pass{Kind: "backfill", External: &[2]int{20, 29}, FromHeight: 10, ToHeight: 12})
	if len(p) != 4 {
		t.Fatalf("p = %+v", p)
	}
	j, err := json.Marshal(Pass{Kind: "scan", FromHeight: 1, ToHeight: 2})
	if err != nil {
		t.Fatal(err)
	}
	if string(j) != `{"kind":"scan","from_height":1,"to_height":2}` {
		t.Errorf("scan = %s", j)
	}
	j, err = json.Marshal(bf)
	if err != nil {
		t.Fatal(err)
	}
	if string(j) != `{"kind":"backfill","external":[10,19],"internal":null,"from_height":0,"to_height":5}` {
		t.Errorf("backfill = %s", j)
	}
	var back Pass
	if err := json.Unmarshal(j, &back); err != nil || !reflect.DeepEqual(back, bf) {
		t.Errorf("back = %+v %v", back, err)
	}
}

func TestListUTXOsAndOrder(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	if err := ApplyBatch(ctx, s.DB(), BatchResult{AccountID: id, RunID: run,
		Receives: []ReceiveEvent{
			{"a", 0, 1, "e-0", 0, 0, 5, "h5"},
			{"b", 0, 2, "e-1", 0, 1, 7, "h7"},
			{"c", 0, 3, "e-2", 0, 2, 7, "h7"},
			{"d", 0, 4, "e-3", 0, 3, 9, "h9"},
		},
		Spends: []SpendEvent{{"a", 0, "sp", 0, 1, "e-0", 8, "h8"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO utxos(account_id,txid,vout,value_sats,address,branch,idx) VALUES(?, 'm',0,6,'e-4',0,4)`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`INSERT INTO spends(account_id,prev_txid,prev_vout,spend_txid,spend_vin,value_sats,address) VALUES(?, 'd',0,'mp',0,4,'e-3')`, id); err != nil {
		t.Fatal(err)
	}
	us, err := ListUTXOs(ctx, s.DB(), id)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, u := range us {
		got = append(got, u.TxID)
	}
	if !reflect.DeepEqual(got, []string{"m", "d", "b", "c"}) {
		t.Fatalf("order = %v", got)
	}
	if us[1].SpentByMempoolTxID == nil || *us[1].SpentByMempoolTxID != "mp" || us[0].SpentByMempoolTxID != nil {
		t.Errorf("spent_by = %+v", us)
	}
	e, err := ListUTXOs(ctx, s.DB(), id+99)
	if err != nil || e == nil || len(e) != 0 {
		t.Errorf("empty = %v %v", e, err)
	}
}

func TestTxRowCategory(t *testing.T) {
	fee := int64(100)
	in := TxRow{ReceivedSats: 5, NetSats: 5}
	mv := TxRow{ReceivedSats: 900, SentSats: 1000, NetSats: -100, FeeSats: &fee}
	out := TxRow{ReceivedSats: 0, SentSats: 1000, NetSats: -1000, FeeSats: &fee}
	if in.Category() != "incoming" || in.InternalMove() || !in.FeePaidBySender() {
		t.Error("in")
	}
	if mv.Category() != "outgoing" || !mv.InternalMove() || mv.FeePaidBySender() {
		t.Error("mv")
	}
	if out.InternalMove() || (TxRow{SentSats: 1, NetSats: -100}).InternalMove() {
		t.Error("out")
	}
}

func TestRunsAndCascade(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	db := s.DB()
	if r, err := LastRunResult(ctx, db, id); err != nil || r != nil {
		t.Fatalf("r = %v %v", r, err)
	}
	if err := ApplyBatch(ctx, db, BatchResult{AccountID: id, RunID: run,
		Receives: []ReceiveEvent{{"a", 0, 1, "e-0", 0, 0, 5, "h5"}}, SetCursor: true, CursorHeight: 5, CursorHash: "h5",
		Passes: []Pass{{Kind: "scan", FromHeight: 0, ToHeight: 5}}}); err != nil {
		t.Fatal(err)
	}
	if err := FinishRunOK(ctx, db, id, run, 5); err != nil {
		t.Fatal(err)
	}
	st, err := GetSyncState(ctx, db, id)
	if err != nil {
		t.Fatal(err)
	}
	if st.FirstSyncedAt == nil {
		t.Fatal("first_synced_at 없음")
	}
	first := *st.FirstSyncedAt
	if _, err := db.Exec(`UPDATE sync_state SET first_synced_at='2020-01-01T00:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	run2, err := CreateRun(ctx, db, id, "manual", 6, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := FinishRunOK(ctx, db, id, run2, 5); err != nil {
		t.Fatal(err)
	}
	st, err = GetSyncState(ctx, db, id)
	if err != nil {
		t.Fatal(err)
	}
	if *st.FirstSyncedAt != "2020-01-01T00:00:00Z" || first == "" {
		t.Errorf("first = %s", *st.FirstSyncedAt)
	}
	run3, err := CreateRun(ctx, db, id, "auto", 6, false)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := LastRunResult(ctx, db, id); err != nil || r != nil {
		t.Errorf("진행 중 result = %v, err = %v", r, err)
	}
	if err := FinishRunFailed(ctx, db, id, run3, "error", 5, "boom"); err != nil {
		t.Fatal(err)
	}
	if err := FinishRunFailed(ctx, db, id, run3, "ok", 5, ""); err == nil {
		t.Error("잘못된 result를 받았다")
	}
	st, err = GetSyncState(ctx, db, id)
	if err != nil {
		t.Fatal(err)
	}
	if st.LastError == nil || *st.LastError != "boom" {
		t.Errorf("last_error = %v", st.LastError)
	}
	runs, err := ListRuns(ctx, db, &id, 0)
	if err != nil || len(runs) != 3 || runs[0].ID != run3 || runs[0].Result == nil || *runs[0].Result != "error" {
		t.Fatalf("runs = %+v %v", runs, err)
	}
	if len(runs[2].Passes) != 1 || runs[2].Passes[0].ToHeight != 5 {
		t.Errorf("passes = %+v", runs[2].Passes)
	}
	if two, err := ListRuns(ctx, db, nil, 2); err != nil || len(two) != 2 {
		t.Errorf("limit = %d", len(two))
	}
	if err := DeleteAccount(ctx, db, id); err != nil {
		t.Fatal(err)
	}
	for _, tb := range []string{"utxos", "transactions", "sync_runs", "sync_anchors", "sync_state"} {
		if n := count(t, s, `SELECT count(*) FROM `+tb); n != 0 {
			t.Errorf("%s에 %d행이 남았다", tb, n)
		}
	}
}

func TestMempoolRowGetsBlockEvent(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	if _, err := s.DB().Exec(`INSERT INTO utxos(account_id,txid,vout,value_sats,address,branch,idx) VALUES(?, 'm',0,6,'e-4',0,4)`, id); err != nil {
		t.Fatal(err)
	}
	if err := ApplyBatch(ctx, s.DB(), BatchResult{AccountID: id, RunID: run,
		Receives: []ReceiveEvent{{"m", 0, 999, "other", 1, 7, 20, "h20"}}}); err != nil {
		t.Fatal(err)
	}
	var v, h int64
	var a, bh string
	var br, ix int
	if err := s.DB().QueryRow(`SELECT value_sats,address,branch,idx,block_height,block_hash FROM utxos WHERE txid='m'`).Scan(&v, &a, &br, &ix, &h, &bh); err != nil {
		t.Fatal(err)
	}
	if v != 6 || a != "e-4" || br != 0 || ix != 4 || h != 20 || bh != "h20" {
		t.Errorf("row = %d %s %d %d %d %s", v, a, br, ix, h, bh)
	}
}

func TestSpendConflictUpdatesRowAndOldTxKept(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	if err := ApplyBatch(ctx, s.DB(), BatchResult{AccountID: id, RunID: run,
		Receives: []ReceiveEvent{{"tx1", 0, 5000, "e-0", 0, 0, 10, "h10"}, {"old", 0, 700, "e-1", 0, 1, 11, "h11"}},
		Spends:   []SpendEvent{{"tx1", 0, "old", 0, 5000, "e-0", 11, "h11"}}}); err != nil {
		t.Fatal(err)
	}
	if err := ApplyBatch(ctx, s.DB(), BatchResult{AccountID: id, RunID: run,
		Spends: []SpendEvent{{"tx1", 0, "new", 3, 5000, "e-0", 12, "h12"}}}); err != nil {
		t.Fatal(err)
	}
	var vin int
	var tid, bh string
	if err := s.DB().QueryRow(`SELECT spend_txid, spend_vin, block_hash FROM spends WHERE prev_txid='tx1'`).Scan(&tid, &vin, &bh); err != nil {
		t.Fatal(err)
	}
	if tid != "new" || vin != 3 || bh != "h12" {
		t.Errorf("spend = %s %d %s", tid, vin, bh)
	}
	m := txMap(t, s, id)
	if r, ok := m["old"]; !ok || r.SentSats != 0 || r.ReceivedSats != 700 || r.NetSats != 700 {
		t.Errorf("old = %+v %v", r, ok)
	}
}

func TestApplyBatchPassesNilKept(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	if err := ApplyBatch(ctx, s.DB(), BatchResult{AccountID: id, RunID: run, Passes: []Pass{{Kind: "scan", FromHeight: 0, ToHeight: 1}}}); err != nil {
		t.Fatal(err)
	}
	if err := ApplyBatch(ctx, s.DB(), BatchResult{AccountID: id, RunID: run}); err != nil {
		t.Fatal(err)
	}
	runs, err := ListRuns(ctx, s.DB(), &id, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs[0].Passes) != 1 {
		t.Errorf("passes = %+v", runs[0].Passes)
	}
	if err := ApplyBatch(ctx, s.DB(), BatchResult{AccountID: id, RunID: run, Passes: []Pass{}}); err != nil {
		t.Fatal(err)
	}
	runs, err = ListRuns(ctx, s.DB(), &id, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs[0].Passes) != 0 {
		t.Errorf("passes = %+v", runs[0].Passes)
	}
}

func TestRowsAffectedErrorsRollBack(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	db := s.DB()
	// 없는 실행 ID: 오류, 같은 묶음의 utxos도 되돌려진다.
	err := ApplyBatch(ctx, db, BatchResult{AccountID: id, RunID: run + 50, Passes: []Pass{},
		Receives: []ReceiveEvent{{"a", 0, 1, "e-0", 0, 0, 5, "h5"}}})
	if err == nil {
		t.Fatal("오류 없음")
	}
	if n := count(t, s, `SELECT count(*) FROM utxos`); n != 0 {
		t.Errorf("되돌려지지 않았다: %d", n)
	}
	// 없는 계정
	if err := ApplyBatch(ctx, db, BatchResult{AccountID: id + 50, RunID: run}); err == nil {
		t.Error("없는 계정이 통과했다")
	}
	if err := FinishRunOK(ctx, db, id, run+50, 1); err == nil {
		t.Error("FinishRunOK 없는 실행")
	}
	if err := FinishRunFailed(ctx, db, id, run+50, "cancelled", 1, ""); err == nil {
		t.Error("FinishRunFailed 없는 실행")
	}
	if err := FinishRunOK(ctx, db, id+50, run, 1); err == nil {
		t.Error("FinishRunOK 없는 계정")
	}
	if n := count(t, s, `SELECT count(*) FROM sync_runs WHERE finished_at IS NOT NULL`); n != 0 {
		t.Errorf("실행 행이 되돌려지지 않았다: %d", n)
	}
}

func TestNewAddressConflicts(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	db := s.DB()
	if err := ApplyBatch(ctx, db, BatchResult{AccountID: id, RunID: run, NewAddresses: []NewAddress{{0, 3, "e-3"}, {0, 10, "e-10"}}}); err != nil {
		t.Fatal(err)
	}
	if err := ApplyBatch(ctx, db, BatchResult{AccountID: id, RunID: run, NewAddresses: []NewAddress{{0, 10, "e-11"}}}); err == nil {
		t.Error("다른 주소가 통과했다")
	}
	if err := ApplyBatch(ctx, db, BatchResult{AccountID: id, RunID: run, NewAddresses: []NewAddress{{0, 12, "e-12"}, {1, 12, "e-3"}}}); err == nil {
		t.Error("같은 주소 다른 번호가 통과했다")
	}
	if n := count(t, s, `SELECT count(*) FROM addresses WHERE idx = 12`); n != 0 {
		t.Errorf("되돌려지지 않았다: %d", n)
	}
}

func TestFinishFailedEmptyErrorAndTimeFormat(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	db := s.DB()
	if err := FinishRunFailed(ctx, db, id, run, "error", 1, ""); err == nil {
		t.Fatal("빈 오류 문구가 통과했다")
	}
	if err := FinishRunFailed(ctx, db, id, run, "error", 1, "x"); err != nil {
		t.Fatal(err)
	}
	var re, le string
	if err := db.QueryRow(`SELECT error FROM sync_runs WHERE id=?`, run).Scan(&re); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT last_error FROM sync_state WHERE account_id=?`, id).Scan(&le); err != nil {
		t.Fatal(err)
	}
	if re != "x" || le != "x" {
		t.Errorf("error = %q %q", re, le)
	}
	run2, err := CreateRun(ctx, db, id, "manual", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := FinishRunOK(ctx, db, id, run2, 0); err != nil {
		t.Fatal(err)
	}
	var started, fin, last, first string
	if err := db.QueryRow(`SELECT started_at, finished_at FROM sync_runs WHERE id=?`, run2).Scan(&started, &fin); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT last_synced_at, first_synced_at FROM sync_state WHERE account_id=?`, id).Scan(&last, &first); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{started, fin, last, first} {
		if len(v) != len("2006-01-02T15:04:05.000000000Z") || v[len(v)-1] != 'Z' {
			t.Errorf("형식 = %q", v)
		}
		if _, err := time.Parse(time.RFC3339Nano, v); err != nil {
			t.Errorf("%q: %v", v, err)
		}
	}
}

func TestClosedDBBeginErrors(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	db := s.DB()
	s.Close()
	if err := ApplyBatch(ctx, db, BatchResult{AccountID: id, RunID: run}); err == nil {
		t.Error("ApplyBatch")
	}
	if err := FinishRunOK(ctx, db, id, run, 0); err == nil {
		t.Error("FinishRunOK")
	}
	if err := FinishRunFailed(ctx, db, id, run, "cancelled", 0, ""); err == nil {
		t.Error("FinishRunFailed")
	}
}
