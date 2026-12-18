package store

import (
	"context"
	"testing"
)

// 거래 목록과 대시보드 최근 거래는 «거래 시각»(전파 시각, 처음 본 시각, 블록 시각 가운데 가장 이른 것)이 늦은 순이다.
func TestTransactionsOrderByTxTime(t *testing.T) {
	s, id, _ := syncFixture(t)
	ctx := context.Background()
	db := s.DB()
	ins := func(txid string, height, btime any, seen string) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO transactions (account_id, txid, block_height, block_hash, block_time,
received_sats, sent_sats, net_sats, first_seen_at) VALUES (?, ?, ?, NULL, ?, 1000, 0, 1000, ?)`, id, txid, height, btime, seen); err != nil {
			t.Fatal(err)
		}
	}
	// old: 동기화로 뒤늦게 받은 옛 거래라 블록 시각(1970년대 값)이 거래 시각이다.
	ins("old", 10, 1000, "2026-01-05T00:00:00Z")
	// mined: 멤풀에서 1월 2일에 먼저 보고 1월 3일 블록에 들어갔다. 거래 시각은 1월 2일이다.
	ins("mined", 11, 1767398400, "2026-01-02T00:00:00Z")
	// stuck: 1월 1일부터 미확인이다. 미확인이어도 시각대로 아래에 선다.
	ins("stuck", nil, nil, "2026-01-01T00:00:00Z")
	// sent: 이 앱이 1월 4일 00시에 전파했고 동기화는 그 뒤에 봤다. 거래 시각은 전파 시각이다.
	ins("sent", nil, nil, "2026-01-04T00:05:00Z")
	if _, err := db.Exec(`INSERT INTO drafts (account_id, kind, status, fee_rate_x10, vsize_estimate, fee_sats, single_qr, txid,
created_at, updated_at, broadcast_at) VALUES (?, 'send', 'broadcast', 10, 141, 141, 1, 'sent', 'x', 'x', '2026-01-04T00:00:00Z')`, id); err != nil {
		t.Fatal(err)
	}
	// late: 1월 4일 00시 01분에 처음 본 받은 거래.
	ins("late", nil, nil, "2026-01-04T00:01:00Z")

	rows, err := ListTransactions(ctx, db, id)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rows {
		got = append(got, r.TxID)
	}
	want := []string{"late", "sent", "mined", "stuck", "old"}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("순서 %v, 바라는 값 %v", got, want)
		}
	}
	if rows[1].TxTime != 1767484800 || rows[2].TxTime != 1767312000 || rows[4].TxTime != 1000 {
		t.Fatalf("거래 시각 %d %d %d", rows[1].TxTime, rows[2].TxTime, rows[4].TxTime)
	}
	recent, err := ListRecentTransactions(ctx, db, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 3 || recent[0].TxID != "late" || recent[1].TxID != "sent" || recent[2].TxID != "mined" || recent[1].TxTime != 1767484800 {
		t.Fatalf("최근 거래 %+v", recent)
	}
}

// DataStamp는 동기화 결과가 바뀔 때만 바뀐다.
func TestDataStamp(t *testing.T) {
	s, id, _ := syncFixture(t)
	ctx := context.Background()
	db := s.DB()
	get := func() string {
		t.Helper()
		v, err := DataStamp(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	a := get()
	if a == "" || get() != a {
		t.Fatal("바뀐 것이 없으면 같아야 한다")
	}
	if _, err := db.Exec(`INSERT INTO utxos (account_id, txid, vout, value_sats, address, branch, idx, block_height) VALUES (?, 'u1', 0, 1000, 'e-0', 0, 0, NULL)`, id); err != nil {
		t.Fatal(err)
	}
	b := get()
	if b == a {
		t.Fatal("새 출력에 바뀌어야 한다")
	}
	if _, err := db.Exec(`UPDATE utxos SET block_height = 5 WHERE txid = 'u1'`); err != nil {
		t.Fatal(err)
	}
	if c := get(); c == b {
		t.Fatal("확정되면 바뀌어야 한다")
	}
}
