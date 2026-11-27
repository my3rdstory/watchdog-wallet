package store

import (
	"context"
	"testing"
)

var bigWin = [2]int{999, 999}
var keep9 = [2]int{9, 9}

func mp(id, run int64, r []ReceiveEvent, s []SpendEvent) MempoolResult {
	return MempoolResult{AccountID: id, RunID: run, Receives: r, Spends: s, KeepEnd: keep9, WindowEnd: bigWin}
}

// 확정 출력 P(tx1:0, 5000, e-0)를 만든다.
func seedP(t *testing.T, s *Store, id, run int64) {
	t.Helper()
	err := ApplyBatch(context.Background(), s.DB(), BatchResult{AccountID: id, RunID: run,
		Receives:   []ReceiveEvent{{"tx1", 0, 5000, "e-0", 0, 0, 10, "h10"}},
		BlockTimes: map[string]int64{"h10": 100}, KeepEnd: keep9, WindowEnd: bigWin,
		SetCursor: true, CursorHeight: 10, CursorHash: "h10"})
	if err != nil {
		t.Fatal(err)
	}
}

func balance(t *testing.T, s *Store, id int64) Balance {
	t.Helper()
	b, err := AccountBalance(context.Background(), s.DB(), id)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMempoolBalanceAndSpentBy(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	seedP(t, s, id, run)
	// 확정 P를 쓰고 잔돈 3000을 i-0에 만드는 멤풀 거래, 그리고 별개의 멤풀 입금 700.
	err := ApplyMempool(ctx, s.DB(), mp(id, run,
		[]ReceiveEvent{{"m1", 0, 3000, "i-0", 1, 0, 0, ""}, {"m2", 0, 700, "e-1", 0, 1, 0, ""}},
		[]SpendEvent{{"tx1", 0, "m1", 0, 5000, "e-0", 0, ""}}))
	if err != nil {
		t.Fatal(err)
	}
	if b := balance(t, s, id); b.ConfirmedSats != 0 || b.UnconfirmedSats != 3700 || b.TotalSats != 3700 {
		t.Errorf("balance = %+v", b)
	}
	us, err := ListUTXOs(ctx, s.DB(), id)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, u := range us {
		if u.TxID == "tx1" {
			found = true
			if u.SpentByMempoolTxID == nil || *u.SpentByMempoolTxID != "m1" {
				t.Errorf("spent_by = %v", u.SpentByMempoolTxID)
			}
		}
	}
	if !found || len(us) != 3 {
		t.Errorf("utxos = %+v", us)
	}
	m := txMap(t, s, id)
	if r := m["m1"]; r.BlockHeight != nil || r.ReceivedSats != 3000 || r.SentSats != 5000 || r.NetSats != -2000 {
		t.Errorf("m1 = %+v", r)
	}
	if r := m["m2"]; r.BlockHeight != nil || r.ReceivedSats != 700 || r.NetSats != 700 {
		t.Errorf("m2 = %+v", r)
	}
	if n := count(t, s, `SELECT count(*) FROM utxos WHERE account_id=? AND block_hash IS NULL AND block_height IS NULL`, id); n != 2 {
		t.Errorf("null utxos = %d", n)
	}
	if n := count(t, s, `SELECT used FROM addresses WHERE account_id=? AND address='e-1'`, id); n != 1 {
		t.Errorf("used = %d", n)
	}
}

func TestMempoolReplaceRBFAndUsedReset(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	seedP(t, s, id, run)
	if err := ApplyMempool(ctx, s.DB(), mp(id, run,
		[]ReceiveEvent{{"t1", 0, 4000, "i-0", 1, 0, 0, ""}},
		[]SpendEvent{{"tx1", 0, "t1", 0, 5000, "e-0", 0, ""}})); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT used FROM addresses WHERE account_id=? AND address='i-0'`, id); n != 1 {
		t.Fatalf("used i-0 = %d", n)
	}
	if err := ApplyMempool(ctx, s.DB(), mp(id, run,
		[]ReceiveEvent{{"t2", 0, 3900, "i-1", 1, 1, 0, ""}},
		[]SpendEvent{{"tx1", 0, "t2", 0, 5000, "e-0", 0, ""}})); err != nil {
		t.Fatal(err)
	}
	m := txMap(t, s, id)
	if _, ok := m["t1"]; ok {
		t.Error("t1 transactions 행이 남았다")
	}
	if r, ok := m["t2"]; !ok || r.NetSats != -1100 {
		t.Errorf("t2 = %+v", r)
	}
	for _, q := range []string{
		`SELECT count(*) FROM utxos WHERE txid='t1'`,
		`SELECT count(*) FROM spends WHERE spend_txid='t1'`,
		`SELECT used FROM addresses WHERE account_id=` + "1" + ` AND address='i-0'`,
	} {
		if n := count(t, s, q); n != 0 {
			t.Errorf("%s = %d", q, n)
		}
	}
	if n := count(t, s, `SELECT used FROM addresses WHERE address='i-1'`); n != 1 {
		t.Errorf("used i-1 = %d", n)
	}
	// 빈 이벤트면 멤풀 행이 모두 사라지고 확정 P가 다시 잔액에 든다.
	if err := ApplyMempool(ctx, s.DB(), mp(id, run, nil, nil)); err != nil {
		t.Fatal(err)
	}
	if b := balance(t, s, id); b.ConfirmedSats != 5000 || b.UnconfirmedSats != 0 {
		t.Errorf("balance = %+v", b)
	}
	if n := count(t, s, `SELECT count(*) FROM transactions WHERE block_height IS NULL`); n != 0 {
		t.Errorf("NULL transactions = %d", n)
	}
}

func TestMempoolIdempotentKeepsFee(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	seedP(t, s, id, run)
	r := []ReceiveEvent{{"m1", 0, 3000, "i-0", 1, 0, 0, ""}}
	sp := []SpendEvent{{"tx1", 0, "m1", 0, 5000, "e-0", 0, ""}}
	if err := ApplyMempool(ctx, s.DB(), mp(id, run, r, sp)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE transactions SET fee_sats = 2000, fee_attempts = 2, first_seen_at = 'FIRST' WHERE txid = 'm1'`); err != nil {
		t.Fatal(err)
	}
	if err := ApplyMempool(ctx, s.DB(), mp(id, run, r, sp)); err != nil {
		t.Fatal(err)
	}
	if b := balance(t, s, id); b.ConfirmedSats != 0 || b.UnconfirmedSats != 3000 || b.TotalSats != 3000 {
		t.Errorf("balance = %+v", b)
	}
	row := txMap(t, s, id)["m1"]
	var att int
	var first string
	if err := s.DB().QueryRow(`SELECT fee_attempts, first_seen_at FROM transactions WHERE txid='m1'`).Scan(&att, &first); err != nil {
		t.Fatal(err)
	}
	if row.FeeSats == nil || *row.FeeSats != 2000 || att != 2 || first != "FIRST" {
		t.Errorf("m1 = %+v %d %s", row, att, first)
	}
	if n := count(t, s, `SELECT count(*) FROM transactions WHERE txid='m1'`); n != 1 {
		t.Errorf("rows = %d", n)
	}
}

func TestMempoolDoesNotTouchConfirmed(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	seedChain(t, s, id, run)
	// tx3:0은 확정(e-2), tx1:0은 tx2가 확정으로 씀. 같은 열쇠로 멤풀 이벤트를 보낸다.
	if err := ApplyMempool(ctx, s.DB(), mp(id, run,
		[]ReceiveEvent{{"tx3", 0, 1, "e-2", 0, 2, 0, ""}},
		[]SpendEvent{{"tx1", 0, "zz", 0, 5000, "e-0", 0, ""}})); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT count(*) FROM utxos WHERE txid='tx3' AND value_sats=700 AND block_height=15 AND block_hash='h15'`); n != 1 {
		t.Error("확정 utxo가 바뀌었다")
	}
	if n := count(t, s, `SELECT count(*) FROM spends WHERE prev_txid='tx1' AND spend_txid='tx2' AND block_height=12`); n != 1 {
		t.Error("확정 spend가 바뀌었다")
	}
	if n := count(t, s, `SELECT count(*) FROM transactions WHERE txid='zz'`); n != 0 {
		t.Error("zz 거래 행이 생겼다")
	}
	for txid, want := range map[string]struct {
		h         int64
		hash      string
		time      int64
		recv, snt int64
	}{"tx2": {12, "h12", 120, 3000, 5000}, "tx3": {15, "h15", 150, 700, 0}} {
		var h, bt, rc, sn int64
		var bh string
		if err := s.DB().QueryRow(`SELECT block_height, block_hash, block_time, received_sats, sent_sats FROM transactions WHERE account_id=? AND txid=?`,
			id, txid).Scan(&h, &bh, &bt, &rc, &sn); err != nil {
			t.Fatalf("%s: %v", txid, err)
		}
		if h != want.h || bh != want.hash || bt != want.time || rc != want.recv || sn != want.snt {
			t.Errorf("%s 행이 바뀌었다: %d %s %d %d %d", txid, h, bh, bt, rc, sn)
		}
	}
	// 같은 거래 ID에 확정 행(vout 0)과 미확인 행(vout 1)이 섞이면 블록 열은 확정 쪽이다.
	if err := ApplyMempool(ctx, s.DB(), mp(id, run,
		[]ReceiveEvent{{"tx3", 1, 50, "e-4", 0, 4, 0, ""}}, nil)); err != nil {
		t.Fatal(err)
	}
	{
		var h, bt, rc int64
		var bh string
		if err := s.DB().QueryRow(`SELECT block_height, block_hash, block_time, received_sats FROM transactions WHERE account_id=? AND txid='tx3'`,
			id).Scan(&h, &bh, &bt, &rc); err != nil {
			t.Fatal(err)
		}
		if h != 15 || bh != "h15" || bt != 150 || rc != 750 {
			t.Errorf("섞인 tx3 = %d %s %d %d", h, bh, bt, rc)
		}
	}
	// seedChain의 txm 멤풀 행은 지워진다.
	if n := count(t, s, `SELECT count(*) FROM utxos WHERE txid='txm'`); n != 0 {
		t.Error("txm이 남았다")
	}
	if n := count(t, s, `SELECT count(*) FROM transactions WHERE txid='txm'`); n != 0 {
		t.Error("txm 거래 행이 남았다")
	}
}

func TestMempoolRBFConfirmedReplacement(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	seedP(t, s, id, run)
	if err := ApplyMempool(ctx, s.DB(), mp(id, run,
		[]ReceiveEvent{{"c1", 0, 4000, "i-0", 1, 0, 0, ""}},
		[]SpendEvent{{"tx1", 0, "t1", 0, 5000, "e-0", 0, ""}})); err != nil {
		t.Fatal(err)
	}
	// t1은 spend 쪽에만 거래 행이 있다. 잔돈 출력은 t1 거래의 것이라 txid를 t1으로 맞춘다.
	if err := ApplyMempool(ctx, s.DB(), mp(id, run,
		[]ReceiveEvent{{"t1", 0, 4000, "i-0", 1, 0, 0, ""}},
		[]SpendEvent{{"tx1", 0, "t1", 0, 5000, "e-0", 0, ""}})); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT count(*) FROM transactions WHERE account_id=? AND txid='c1'`, id); n != 0 {
		t.Errorf("c1 거래 행이 남았다: %d", n)
	}
	if err := ApplyBatch(ctx, s.DB(), BatchResult{AccountID: id, RunID: run,
		Receives:   []ReceiveEvent{{"t2", 0, 3800, "i-1", 1, 1, 12, "h12"}},
		Spends:     []SpendEvent{{"tx1", 0, "t2", 0, 5000, "e-0", 12, "h12"}},
		BlockTimes: map[string]int64{"h12": 120}, KeepEnd: keep9, WindowEnd: bigWin,
		SetCursor: true, CursorHeight: 12, CursorHash: "h12"}); err != nil {
		t.Fatal(err)
	}
	var spender string
	var h *int64
	if err := s.DB().QueryRow(`SELECT spend_txid, block_height FROM spends WHERE prev_txid='tx1'`).Scan(&spender, &h); err != nil {
		t.Fatal(err)
	}
	if spender != "t2" || h == nil || *h != 12 {
		t.Errorf("spend = %s %v", spender, h)
	}
	if err := ApplyMempool(ctx, s.DB(), mp(id, run, nil, nil)); err != nil {
		t.Fatal(err)
	}
	m := txMap(t, s, id)
	if _, ok := m["t1"]; ok {
		t.Error("t1 행이 남았다")
	}
	if _, ok := m["c1"]; ok {
		t.Error("c1 행이 남았다")
	}
	if n := count(t, s, `SELECT count(*) FROM utxos WHERE txid IN ('t1','c1')`); n != 0 {
		t.Errorf("t1/c1 utxos = %d", n)
	}
	if r := m["t2"]; r.BlockHeight == nil || *r.BlockHeight != 12 || r.NetSats != -1200 {
		t.Errorf("t2 = %+v", r)
	}
	if b := balance(t, s, id); b.ConfirmedSats != 3800 || b.UnconfirmedSats != 0 || b.TotalSats != 3800 {
		t.Errorf("balance = %+v", b)
	}
	if n := count(t, s, `SELECT used FROM addresses WHERE address='i-0'`); n != 0 {
		t.Errorf("used i-0 = %d", n)
	}
}

func TestMempoolThenRollbackClearsNull(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	seedP(t, s, id, run)
	if err := ApplyMempool(ctx, s.DB(), mp(id, run,
		[]ReceiveEvent{{"m1", 0, 3000, "i-0", 1, 0, 0, ""}},
		[]SpendEvent{{"tx1", 0, "m1", 0, 5000, "e-0", 0, ""}})); err != nil {
		t.Fatal(err)
	}
	if err := Rollback(ctx, s.DB(), id, run, 10, "h10"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`SELECT count(*) FROM utxos WHERE block_height IS NULL`,
		`SELECT count(*) FROM spends WHERE block_height IS NULL`,
		`SELECT count(*) FROM transactions WHERE block_height IS NULL`,
	} {
		if n := count(t, s, q); n != 0 {
			t.Errorf("%s = %d", q, n)
		}
	}
	if b := balance(t, s, id); b.ConfirmedSats != 5000 {
		t.Errorf("balance = %+v", b)
	}
}

func TestMempoolStateAndBackfill(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	seedP(t, s, id, run)
	bf := &Backfill{From: [2]*int{ip(10), nil}, To: [2]*int{ip(20), nil}, CursorHeight: 7, TargetHeight: 10}
	if err := ApplyBatch(ctx, s.DB(), BatchResult{AccountID: id, RunID: run, KeepEnd: keep9, WindowEnd: bigWin, Backfill: bf}); err != nil {
		t.Fatal(err)
	}
	type snap struct {
		bf      [6]*int64
		anchors int
		passes  string
		hash    string
	}
	take := func() snap {
		var x snap
		var v [6]*int64
		if err := s.DB().QueryRow(`SELECT bf_from_0, bf_to_0, bf_from_1, bf_to_1, bf_cursor_height, bf_target_height FROM sync_state WHERE account_id=?`,
			id).Scan(&v[0], &v[1], &v[2], &v[3], &v[4], &v[5]); err != nil {
			t.Fatal(err)
		}
		x.bf = v
		x.anchors = count(t, s, `SELECT count(*) FROM sync_anchors WHERE account_id=?`, id)
		if err := s.DB().QueryRow(`SELECT passes FROM sync_runs WHERE id=?`, run).Scan(&x.passes); err != nil {
			t.Fatal(err)
		}
		if err := s.DB().QueryRow(`SELECT group_concat(height || ':' || block_hash) FROM sync_anchors WHERE account_id=?`, id).Scan(&x.hash); err != nil {
			t.Fatal(err)
		}
		return x
	}
	deref := func(x snap) [6]int64 {
		var o [6]int64
		for i, p := range x.bf {
			if p == nil {
				o[i] = -999
			} else {
				o[i] = *p
			}
		}
		return o
	}
	before := take()
	m := mp(id, run, []ReceiveEvent{{"m1", 0, 10, "e-10", 0, 10, 0, ""}}, nil)
	m.NewAddresses = []NewAddress{{0, 10, "e-10"}}
	m.KeepEnd, m.WindowEnd = [2]int{12, 5}, [2]int{1010, 5}
	if err := ApplyMempool(ctx, s.DB(), m); err != nil {
		t.Fatal(err)
	}
	after := take()
	if deref(before) != deref(after) || before.anchors != after.anchors || before.passes != after.passes || before.hash != after.hash {
		t.Errorf("bf_*, 기준점, passes가 바뀌었다: %+v -> %+v", before, after)
	}
	st, err := GetSyncState(ctx, s.DB(), id)
	if err != nil {
		t.Fatal(err)
	}
	if st.KeepEnd != [2]int{12, 9} || st.WindowEnd != [2]int{1010, 999} {
		t.Errorf("state = %+v", st)
	}
	if st.CursorHeight != 10 || st.CursorHash == nil || *st.CursorHash != "h10" {
		t.Errorf("cursor = %d", st.CursorHeight)
	}
	if st.Backfill == nil || st.Backfill.CursorHeight != 7 || st.Backfill.TargetHeight != 10 {
		t.Errorf("Backfill nil일 때 바뀌었다: %+v", st.Backfill)
	}
	if n := count(t, s, `SELECT count(*) FROM addresses WHERE account_id=? AND address='e-10'`, id); n != 1 {
		t.Errorf("새 주소 = %d", n)
	}
	// Backfill을 주면 적는다.
	m2 := mp(id, run, nil, nil)
	m2.Backfill = &Backfill{From: [2]*int{nil, ip(3)}, To: [2]*int{nil, ip(9)}, CursorHeight: 4, TargetHeight: 8}
	if err := ApplyMempool(ctx, s.DB(), m2); err != nil {
		t.Fatal(err)
	}
	st, _ = GetSyncState(ctx, s.DB(), id)
	if st.Backfill == nil || st.Backfill.CursorHeight != 4 || st.Backfill.TargetHeight != 8 ||
		st.Backfill.From[0] != nil || st.Backfill.From[1] == nil || *st.Backfill.From[1] != 3 {
		t.Errorf("backfill = %+v", st.Backfill)
	}
	// 주소가 어긋나면 오류.
	bad := mp(id, run, nil, nil)
	bad.NewAddresses = []NewAddress{{0, 10, "other"}}
	if err := ApplyMempool(ctx, s.DB(), bad); err == nil {
		t.Error("어긋난 주소를 받았다")
	}
}

func TestFinishRunOKWithError(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	if _, err := s.DB().Exec(`UPDATE sync_state SET last_error = '이전 오류' WHERE account_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if err := FinishRunOK(ctx, s.DB(), id, run, 5, "멤풀을 반영하지 못했다"); err != nil {
		t.Fatal(err)
	}
	rs, err := ListRuns(ctx, s.DB(), &id, 5)
	if err != nil || len(rs) != 1 {
		t.Fatal(err, rs)
	}
	r := rs[0]
	if r.Result == nil || *r.Result != "ok" || r.Error == nil || *r.Error != "멤풀을 반영하지 못했다" {
		t.Errorf("run = %+v", r)
	}
	st, _ := GetSyncState(ctx, s.DB(), id)
	if st.LastError != nil || st.FirstSyncedAt == nil {
		t.Errorf("state = %+v", st)
	}
	if n := count(t, s, `SELECT count(*) FROM sync_state WHERE account_id=? AND last_synced_at IS NOT NULL`, id); n != 1 {
		t.Error("last_synced_at이 비었다")
	}
}

func TestMempoolOrphanNullTransactionRowRemoved(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	if _, err := s.DB().Exec(`INSERT INTO transactions(account_id,txid,received_sats,sent_sats,net_sats,fee_attempts,first_seen_at)
VALUES(?, 'orph', 5, 0, 5, 0, 'x')`, id); err != nil {
		t.Fatal(err)
	}
	if err := ApplyMempool(ctx, s.DB(), mp(id, run, nil, nil)); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT count(*) FROM transactions WHERE account_id=? AND txid='orph'`, id); n != 0 {
		t.Errorf("고아 미확인 거래 행 = %d", n)
	}
}
