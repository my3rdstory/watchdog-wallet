package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"testing"
	"time"
)

func syncFixture(t *testing.T) (*Store, int64, int64) {
	t.Helper()
	s := open(t, t.TempDir(), "testnet4")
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
	if err := FinishRunOK(ctx, db, id, run, 5, ""); err != nil {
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
	if err := FinishRunOK(ctx, db, id, run2, 5, ""); err != nil {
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
	if err := FinishRunOK(ctx, db, id, run+50, 1, ""); err == nil {
		t.Error("FinishRunOK 없는 실행")
	}
	if err := FinishRunFailed(ctx, db, id, run+50, "cancelled", 1, ""); err == nil {
		t.Error("FinishRunFailed 없는 실행")
	}
	if err := FinishRunOK(ctx, db, id+50, run, 1, ""); err == nil {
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
	if err := FinishRunOK(ctx, db, id, run2, 0, ""); err != nil {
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
	if err := FinishRunOK(ctx, db, id, run, 0, ""); err == nil {
		t.Error("FinishRunOK")
	}
	if err := FinishRunFailed(ctx, db, id, run, "cancelled", 0, ""); err == nil {
		t.Error("FinishRunFailed")
	}
}

func seedChain(t *testing.T, s *Store, id, run int64) {
	t.Helper()
	ctx := context.Background()
	for _, b := range []BatchResult{
		{AccountID: id, RunID: run,
			Receives:   []ReceiveEvent{{"tx1", 0, 5000, "e-0", 0, 0, 5, "h5"}},
			BlockTimes: map[string]int64{"h5": 50},
			KeepEnd:    [2]int{9, 9}, WindowEnd: [2]int{999, 999},
			SetCursor: true, CursorHeight: 9, CursorHash: "h9"},
		{AccountID: id, RunID: run,
			Receives:   []ReceiveEvent{{"tx2", 0, 3000, "i-1", 1, 1, 12, "h12"}, {"tx3", 0, 700, "e-2", 0, 2, 15, "h15"}},
			Spends:     []SpendEvent{{"tx1", 0, "tx2", 0, 5000, "e-0", 12, "h12"}},
			BlockTimes: map[string]int64{"h12": 120, "h15": 150},
			KeepEnd:    [2]int{12, 11}, WindowEnd: [2]int{999, 999},
			SetCursor: true, CursorHeight: 19, CursorHash: "h19"},
	} {
		if err := ApplyBatch(ctx, s.DB(), b); err != nil {
			t.Fatal(err)
		}
	}
	// 멤풀 행
	for _, q := range []string{
		`INSERT INTO utxos(account_id,txid,vout,value_sats,address,branch,idx) VALUES(?, 'txm', 0, 9, 'e-3', 0, 3)`,
		`INSERT INTO transactions(account_id,txid,received_sats,sent_sats,net_sats,fee_attempts,first_seen_at) VALUES(?, 'txm', 9, 0, 9, 0, 'x')`,
	} {
		if _, err := s.DB().Exec(q, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB().Exec(`UPDATE addresses SET used = 1 WHERE address = 'e-3'`); err != nil {
		t.Fatal(err)
	}
}

func TestRollbackToHeight(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	seedChain(t, s, id, run)
	if _, err := s.DB().Exec(`UPDATE sync_state SET first_synced_at='2020-01-01T00:00:00Z', pending_keep_0=40 WHERE account_id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE transactions SET fee_sats=11, fee_attempts=1 WHERE txid='tx1'`); err != nil {
		t.Fatal(err)
	}
	as, err := ListAnchors(ctx, s.DB(), id)
	if err != nil || len(as) != 2 || as[0] != (Anchor{19, "h19"}) || as[1] != (Anchor{9, "h9"}) {
		t.Fatalf("anchors %v %v", as, err)
	}
	if err := Rollback(ctx, s.DB(), id, run, 9, "h9"); err != nil {
		t.Fatal(err)
	}
	m := txMap(t, s, id)
	if len(m) != 1 {
		t.Fatalf("거래 %v", m)
	}
	if r := m["tx1"]; r.SentSats != 0 || r.ReceivedSats != 5000 || r.FeeSats == nil || *r.FeeSats != 11 {
		t.Errorf("tx1 = %+v", r)
	}
	if n := count(t, s, `SELECT count(*) FROM utxos WHERE account_id=?`, id); n != 1 {
		t.Errorf("utxos %d", n)
	}
	if n := count(t, s, `SELECT count(*) FROM spends WHERE account_id=?`, id); n != 0 {
		t.Errorf("spends %d", n)
	}
	for a, want := range map[string]int{"e-0": 1, "e-2": 0, "e-3": 0, "i-1": 0} {
		if n := count(t, s, `SELECT used FROM addresses WHERE account_id=? AND address=?`, id, a); n != want {
			t.Errorf("%s used = %d", a, n)
		}
	}
	if n := count(t, s, `SELECT count(*) FROM sync_anchors WHERE account_id=?`, id); n != 1 {
		t.Errorf("anchors %d", n)
	}
	st, err := GetSyncState(ctx, s.DB(), id)
	if err != nil {
		t.Fatal(err)
	}
	if st.CursorHeight != 9 || *st.CursorHash != "h9" || st.KeepEnd != [2]int{12, 11} || st.FirstSyncedAt == nil {
		t.Errorf("state %+v", st)
	}
	if n := count(t, s, `SELECT pending_keep_0 FROM sync_state WHERE account_id=?`, id); n != 40 {
		t.Errorf("pending_keep_0 = %d", n)
	}
	runs, _ := ListRuns(ctx, s.DB(), &id, 1)
	if runs[0].ReorgRollbackTo == nil || *runs[0].ReorgRollbackTo != 9 {
		t.Errorf("run %+v", runs[0])
	}
}

func TestRollbackAll(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	seedChain(t, s, id, run)
	if _, err := s.DB().Exec(`UPDATE sync_state SET first_synced_at='2020-01-01T00:00:00Z' WHERE account_id=?`, id); err != nil {
		t.Fatal(err)
	}
	if err := Rollback(ctx, s.DB(), id, run, -1, ""); err != nil {
		t.Fatal(err)
	}
	for _, tb := range []string{"utxos", "spends", "transactions", "sync_anchors"} {
		if n := count(t, s, `SELECT count(*) FROM `+tb+` WHERE account_id=?`, id); n != 0 {
			t.Errorf("%s %d", tb, n)
		}
	}
	st, _ := GetSyncState(ctx, s.DB(), id)
	if st.CursorHeight != -1 || st.CursorHash != nil || st.FirstSyncedAt == nil || st.KeepEnd != [2]int{12, 11} {
		t.Errorf("state %+v", st)
	}
	if n := count(t, s, `SELECT count(*) FROM addresses WHERE account_id=? AND used=1`, id); n != 0 {
		t.Errorf("used %d", n)
	}
	if err := Rollback(ctx, s.DB(), id, run, 5, ""); err == nil {
		t.Error("해시 없는 r >= 0을 받았다")
	}
}

func TestRollbackBackfillState(t *testing.T) {
	cases := []struct {
		name             string
		cur, target, r   int64
		wantCur, wantTgt int64
		wantCleared      bool
		hashFor          string
	}{
		{"both above", 13, 19, 9, 9, 9, true, "h9"},
		{"cursor below", 3, 19, 9, 3, 9, false, "h9"},
		{"fresh backfill", -1, 19, 9, -1, 9, false, "h9"},
		{"equal after min", 9, 19, 9, 9, 9, true, "h9"},
		{"all gone", -1, 19, -1, 0, 0, true, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, id, run := syncFixture(t)
			ctx := context.Background()
			seedChain(t, s, id, run)
			if err := ApplyBatch(ctx, s.DB(), BatchResult{AccountID: id, RunID: run, KeepEnd: [2]int{12, 11}, WindowEnd: [2]int{1500, 999},
				Backfill: &Backfill{From: [2]*int{ip(1000), nil}, To: [2]*int{ip(1500), nil}, CursorHeight: c.cur, TargetHeight: c.target}}); err != nil {
				t.Fatal(err)
			}
			if err := Rollback(ctx, s.DB(), id, run, c.r, c.hashFor); err != nil {
				t.Fatal(err)
			}
			st, _ := GetSyncState(ctx, s.DB(), id)
			if c.wantCleared {
				if st.Backfill != nil {
					t.Fatalf("비워야 한다: %+v", st.Backfill)
				}
				if n := count(t, s, `SELECT count(*) FROM sync_state WHERE account_id=? AND bf_from_0 IS NULL AND bf_to_0 IS NULL AND bf_cursor_height IS NULL AND bf_target_height IS NULL`, id); n != 1 {
					t.Fatal("bf_*가 남았다")
				}
				return
			}
			if st.Backfill == nil || st.Backfill.CursorHeight != c.wantCur || st.Backfill.TargetHeight != c.wantTgt ||
				st.Backfill.From[0] == nil || *st.Backfill.From[0] != 1000 || st.WindowEnd[0] != 1500 {
				t.Fatalf("backfill %+v", st.Backfill)
			}
		})
	}
}

func TestRollbackErrorLeavesData(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	seedChain(t, s, id, run)
	if err := Rollback(ctx, s.DB(), id, run+99, 9, "h9"); err == nil {
		t.Fatal("없는 실행 행인데 성공했다")
	}
	if n := count(t, s, `SELECT count(*) FROM utxos WHERE account_id=?`, id); n != 4 {
		t.Fatalf("트랜잭션이 되돌려지지 않았다: utxos %d", n)
	}
	if st, _ := GetSyncState(ctx, s.DB(), id); st.CursorHeight != 19 {
		t.Fatalf("cursor %d", st.CursorHeight)
	}
}

func TestRecollecting(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	check := func(what string, want bool) {
		t.Helper()
		got, err := Recollecting(ctx, s.DB(), id)
		if err != nil || got != want {
			t.Fatalf("%s: %v %v, 기대 %v", what, got, err, want)
		}
	}
	check("실행만 있다", false)
	if err := FinishRunOK(ctx, s.DB(), id, run, 5, ""); err != nil {
		t.Fatal(err)
	}
	check("첫 동기화 끝", false)
	r2, err := CreateRun(ctx, s.DB(), id, "auto", 6, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := Rollback(ctx, s.DB(), id, r2, -1, ""); err != nil {
		t.Fatal(err)
	}
	check("r=-1 직후", true)
	if err := FinishRunFailed(ctx, s.DB(), id, r2, "error", -1, "x"); err != nil {
		t.Fatal(err)
	}
	check("실패해도 이어 수집", true)
	r3, err := CreateRun(ctx, s.DB(), id, "manual", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	check("다음 실행이 돌고 있다", true)
	if err := FinishRunOK(ctx, s.DB(), id, r3, 20, ""); err != nil {
		t.Fatal(err)
	}
	check("ok로 끝", false)
	// 되돌린 r이 -1이 아니면 해당 없다.
	r4, _ := CreateRun(ctx, s.DB(), id, "auto", 21, false)
	if _, err := s.DB().Exec(`UPDATE sync_runs SET reorg_rollback_to = 7 WHERE id = ?`, r4); err != nil {
		t.Fatal(err)
	}
	check("r=7", false)
	// first_synced_at이 NULL이면 «다시 수집 중»이 아니다.
	if _, err := s.DB().Exec(`UPDATE sync_runs SET reorg_rollback_to = -1 WHERE id = ?`, r4); err != nil {
		t.Fatal(err)
	}
	check("진행 중 -1", true)
	if _, err := s.DB().Exec(`UPDATE sync_state SET first_synced_at = NULL WHERE account_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	check("first_synced_at 없음", false)
}

func TestRollbackKeepsLowestInRun(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	seedChain(t, s, id, run)
	to := func() int64 {
		t.Helper()
		var v int64
		if err := s.DB().QueryRow(`SELECT reorg_rollback_to FROM sync_runs WHERE id = ?`, run).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if err := Rollback(ctx, s.DB(), id, run, 10, "h9"); err != nil {
		t.Fatal(err)
	}
	if to() != 10 {
		t.Fatal(to())
	}
	if err := Rollback(ctx, s.DB(), id, run, 5, "h5"); err != nil {
		t.Fatal(err)
	}
	if to() != 5 {
		t.Fatal(to())
	}
	if err := Rollback(ctx, s.DB(), id, run, -1, ""); err != nil {
		t.Fatal(err)
	}
	if err := Rollback(ctx, s.DB(), id, run, 7, "h7"); err != nil {
		t.Fatal(err)
	}
	if to() != -1 {
		t.Fatal("-1이 덮어써졌다", to())
	}
	if _, err := s.DB().Exec(`UPDATE sync_state SET first_synced_at='2020-01-01T00:00:00Z' WHERE account_id=?`, id); err != nil {
		t.Fatal(err)
	}
	if ok, err := Recollecting(ctx, s.DB(), id); err != nil || !ok {
		t.Fatalf("Recollecting %v %v", ok, err)
	}
}

func TestInterruptOpenRuns(t *testing.T) {
	s := open(t, t.TempDir(), "testnet4")
	defer s.Close()
	ctx := context.Background()
	a, err := InsertAccount(ctx, s.DB(), newAcct("tpub-int-a", "native_segwit"), addrs("ae", 10), addrs("ai", 10))
	if err != nil {
		t.Fatal(err)
	}
	b, err := InsertAccount(ctx, s.DB(), newAcct("tpub-int-b", "native_segwit"), addrs("be", 10), addrs("bi", 10))
	if err != nil {
		t.Fatal(err)
	}
	// a: 닫힌 실행 하나와 열린 실행 하나. b: 열린 실행 둘(비정상이지만 모두 고친다)
	done, _ := CreateRun(ctx, s.DB(), a, "register", 0, false)
	if err := FinishRunOK(ctx, s.DB(), a, done, 5, ""); err != nil {
		t.Fatal(err)
	}
	var before string
	if err := s.DB().QueryRow(`SELECT finished_at FROM sync_runs WHERE id = ?`, done).Scan(&before); err != nil {
		t.Fatal(err)
	}
	openA, _ := CreateRun(ctx, s.DB(), a, "startup", 6, true)
	openB1, _ := CreateRun(ctx, s.DB(), b, "manual", 0, false)
	openB2, _ := CreateRun(ctx, s.DB(), b, "auto", 0, false)
	if _, err := s.DB().Exec(`UPDATE sync_state SET cursor_height = 17 WHERE account_id = ?`, a); err != nil {
		t.Fatal(err)
	}
	// b의 cursor_height는 기본값(-1)

	n, err := InterruptOpenRuns(ctx, s.DB())
	if err != nil || n != 3 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	type row struct {
		fin, res sql.NullString
		end      sql.NullInt64
	}
	read := func(id int64) row {
		var r row
		if err := s.DB().QueryRow(`SELECT finished_at, result, end_height FROM sync_runs WHERE id = ?`, id).Scan(&r.fin, &r.res, &r.end); err != nil {
			t.Fatal(err)
		}
		return r
	}
	for _, c := range []struct {
		id  int64
		end int64
	}{{openA, 17}, {openB1, -1}, {openB2, -1}} {
		r := read(c.id)
		if !r.fin.Valid || r.fin.String == "" || r.res.String != "interrupted" || !r.end.Valid || r.end.Int64 != c.end {
			t.Errorf("run %d: %+v, end_height %d를 기대", c.id, r, c.end)
		}
	}
	// 이미 닫힌 행은 그대로
	if r := read(done); r.fin.String != before || r.res.String != "ok" || r.end.Int64 != 5 {
		t.Errorf("닫힌 행이 바뀌었다: %+v", r)
	}
	// 다시 부르면 고칠 것이 없다
	if n, err := InterruptOpenRuns(ctx, s.DB()); err != nil || n != 0 {
		t.Fatalf("두 번째 n=%d err=%v", n, err)
	}
	// interrupted 행은 계정 상태에 오류로 번지지 않는다
	if res, err := LastRunResult(ctx, s.DB(), a); err != nil || res == nil || *res != "interrupted" {
		t.Fatalf("마지막 결과 %v %v", res, err)
	}
}

// PRD 4.1절: 시각은 초 단위 UTC이고, 예외 넷(started_at, finished_at, first_synced_at, last_synced_at)만 나노초 고정 폭이다.
func TestFinishRunTimeFormats(t *testing.T) {
	secRE := regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`)
	nanoRE := regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{9}Z$`)
	for _, how := range []string{"ok", "error", "cancelled"} {
		t.Run(how, func(t *testing.T) {
			s, id, run := syncFixture(t)
			ctx := context.Background()
			db := s.DB()
			var err error
			switch how {
			case "ok":
				err = FinishRunOK(ctx, db, id, run, 3, "")
			case "error":
				err = FinishRunFailed(ctx, db, id, run, "error", 3, "boom")
			default:
				err = FinishRunFailed(ctx, db, id, run, "cancelled", 3, "")
			}
			if err != nil {
				t.Fatal(err)
			}
			var started, fin string
			var first, last, upd sql.NullString
			if err := db.QueryRow(`SELECT started_at, finished_at FROM sync_runs WHERE id=?`, run).Scan(&started, &fin); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRow(`SELECT first_synced_at, last_synced_at, updated_at FROM sync_state WHERE account_id=?`, id).
				Scan(&first, &last, &upd); err != nil {
				t.Fatal(err)
			}
			if !secRE.MatchString(upd.String) {
				t.Errorf("sync_state.updated_at = %q, 초 단위가 아니다", upd.String)
			}
			if !nanoRE.MatchString(started) || !nanoRE.MatchString(fin) {
				t.Errorf("sync_runs started_at/finished_at = %q %q", started, fin)
			}
			if how == "ok" {
				if !nanoRE.MatchString(first.String) || !nanoRE.MatchString(last.String) {
					t.Errorf("first/last_synced_at = %q %q", first.String, last.String)
				}
			} else if first.Valid || last.Valid {
				t.Errorf("실패 마침인데 first/last_synced_at이 찼다 %v %v", first, last)
			}
		})
	}
}

func TestListRecentTransactions(t *testing.T) {
	s := open(t, t.TempDir(), "testnet4")
	defer s.Close()
	ctx := context.Background()
	db := s.DB()
	var ids [3]int64
	for i, x := range []string{"tpub-r1", "tpub-r2", "tpub-r3"} {
		id, err := InsertAccount(ctx, db, newAcct(x, "native_segwit"), addrs("e", 10), addrs("i", 10))
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id
	}
	ins := func(acct int64, txid string, h any, net int64) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO transactions(account_id,txid,block_height,received_sats,sent_sats,net_sats,first_seen_at)
VALUES(?,?,?,?,0,?,'2020-01-01T00:00:00Z')`, acct, txid, h, net, net); err != nil {
			t.Fatal(err)
		}
	}
	ins(ids[0], "bb", nil, 1)
	ins(ids[0], "aa", nil, 2)
	ins(ids[0], "dd", 10, 3)
	ins(ids[1], "cc", 10, 4)
	ins(ids[0], "same", 20, 5)
	ins(ids[1], "same", 20, 6)
	ins(ids[0], "old", 5, 7)
	ins(ids[2], "gone", nil, 8) // deleting=1 계정
	if _, err := db.Exec(`UPDATE accounts SET deleting = 1 WHERE id = ?`, ids[2]); err != nil {
		t.Fatal(err)
	}
	key := func(rs []RecentTx) []string {
		var o []string
		for _, r := range rs {
			o = append(o, fmt.Sprintf("%s/%d", r.TxID, r.AccountID))
		}
		return o
	}
	got, err := ListRecentTransactions(ctx, db, 100)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		fmt.Sprintf("aa/%d", ids[0]), fmt.Sprintf("bb/%d", ids[0]),
		fmt.Sprintf("same/%d", ids[0]), fmt.Sprintf("same/%d", ids[1]),
		fmt.Sprintf("cc/%d", ids[1]), fmt.Sprintf("dd/%d", ids[0]),
		fmt.Sprintf("old/%d", ids[0]),
	}
	if !reflect.DeepEqual(key(got), want) {
		t.Fatalf("order = %v\nwant    %v", key(got), want)
	}
	if got[0].BlockHeight != nil || got[2].BlockHeight == nil || *got[2].BlockHeight != 20 || got[0].NetSats != 2 || got[0].AccountLabel == "" {
		t.Errorf("fields = %+v", got)
	}
	five, err := ListRecentTransactions(ctx, db, 5)
	if err != nil || !reflect.DeepEqual(key(five), want[:5]) {
		t.Fatalf("limit 5 = %v %v", key(five), err)
	}
}

func TestSetPendingKeepMax(t *testing.T) {
	s, id, _ := syncFixture(t)
	ctx := context.Background()
	for _, idx := range []int{50, 30, 80, 80} {
		if err := SetPendingKeep(ctx, s.DB(), id, 0, idx); err != nil {
			t.Fatal(err)
		}
	}
	st, _ := GetSyncState(ctx, s.DB(), id)
	if st.PendingKeep[0] == nil || *st.PendingKeep[0] != 80 || st.PendingKeep[1] != nil {
		t.Fatalf("pending %v %v", st.PendingKeep[0], st.PendingKeep[1])
	}
	if err := SetPendingKeep(ctx, s.DB(), id, 1, 0); err != nil {
		t.Fatal(err)
	}
	st, _ = GetSyncState(ctx, s.DB(), id)
	if st.PendingKeep[1] == nil || *st.PendingKeep[1] != 0 {
		t.Fatal("0도 저장해야 한다")
	}
	if err := SetPendingKeep(ctx, s.DB(), 9999, 0, 5); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if err := SetPendingKeep(ctx, s.DB(), id, 2, 5); err == nil {
		t.Fatal("주소 체인 2를 받았다")
	}
}

func TestApplyPendingKeepCompareAndClear(t *testing.T) {
	s, id, _ := syncFixture(t)
	ctx := context.Background()
	seen := 40
	if err := SetPendingKeep(ctx, s.DB(), id, 0, seen); err != nil {
		t.Fatal(err)
	}
	if err := SetPendingKeep(ctx, s.DB(), id, 0, 70); err != nil { // 스냅숏 뒤에 들어온 더 큰 값
		t.Fatal(err)
	}
	added := []NewAddress{{Branch: 0, Index: 10, Address: "addr-x-10"}}
	err := ApplyPendingKeep(ctx, s.DB(), PendingKeepResult{AccountID: id, Seen: [2]*int{&seen, nil},
		KeepEnd: [2]int{10, 9}, WindowEnd: [2]int{999, 999}, NewAddresses: added})
	if err != nil {
		t.Fatal(err)
	}
	st, _ := GetSyncState(ctx, s.DB(), id)
	if st.PendingKeep[0] == nil || *st.PendingKeep[0] != 70 || st.KeepEnd[0] != 10 {
		t.Fatalf("상태 %+v", st)
	}
	if n := count(t, s, `SELECT count(*) FROM addresses WHERE account_id=? AND branch=0 AND idx=10`, id); n != 1 {
		t.Fatal("주소가 없다")
	}
	seen = 70
	err = ApplyPendingKeep(ctx, s.DB(), PendingKeepResult{AccountID: id, Seen: [2]*int{&seen, nil},
		KeepEnd: [2]int{10, 9}, WindowEnd: [2]int{999, 999}})
	if err != nil {
		t.Fatal(err)
	}
	st, _ = GetSyncState(ctx, s.DB(), id)
	if st.PendingKeep[0] != nil {
		t.Fatal("같은 값이면 비워야 한다")
	}
}
