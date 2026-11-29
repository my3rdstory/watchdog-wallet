package store

import (
	"context"
	"testing"
)

func TestNotifySettingsDefaultsAndKeep(t *testing.T) {
	s := open(t, t.TempDir(), "regtest")
	defer s.Close()
	ctx := context.Background()
	got, err := GetNotifySettings(ctx, s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if got != (NotifySettings{Times: "07:00"}) {
		t.Fatalf("기본값이 아니다: %+v", got)
	}
	if err := SaveNotifySettings(ctx, s.DB(), true, "v1:tok", "123", "07:00,19:30"); err != nil {
		t.Fatal(err)
	}
	if err := SetNotifyLastSlot(ctx, s.DB(), "2026-01-02 07:00"); err != nil {
		t.Fatal(err)
	}
	// 빈 토큰과 빈 채팅 ID는 기존 값을 둔다. last_slot도 그대로다.
	if err := SaveNotifySettings(ctx, s.DB(), false, "", "", "08:00"); err != nil {
		t.Fatal(err)
	}
	got, _ = GetNotifySettings(ctx, s.DB())
	want := NotifySettings{Enabled: false, BotTokenEnc: "v1:tok", ChatID: "123", Times: "08:00", LastSlot: "2026-01-02 07:00"}
	if got != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
	if err := SaveNotifySettings(ctx, s.DB(), true, "v1:new", "-9", "08:00"); err != nil {
		t.Fatal(err)
	}
	got, _ = GetNotifySettings(ctx, s.DB())
	if got.BotTokenEnc != "v1:new" || got.ChatID != "-9" || !got.Enabled {
		t.Fatalf("새 값이 안 들어갔다: %+v", got)
	}
}

func TestNotifyLogOrder(t *testing.T) {
	s := open(t, t.TempDir(), "regtest")
	defer s.Close()
	ctx := context.Background()
	for _, l := range []NotifyLog{
		{Kind: "test", Attempts: 1, Result: "sent", HTTPStatus: 200},
		{Kind: "scheduled", Slot: "2026-01-02 07:00", Attempts: 3, Result: "failed", ErrorKind: "http", HTTPStatus: 500},
	} {
		if err := InsertNotifyLog(ctx, s.DB(), l); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ListNotifyLog(ctx, s.DB(), 10)
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	if got[0].Kind != "scheduled" || got[0].Slot == "" || got[0].ErrorKind != "http" || got[0].HTTPStatus != 500 {
		t.Fatalf("첫 행: %+v", got[0])
	}
	if got[1].Slot != "" || got[1].ErrorKind != "" || got[1].HTTPStatus != 200 {
		t.Fatalf("둘째 행: %+v", got[1])
	}
	if one, _ := ListNotifyLog(ctx, s.DB(), 1); len(one) != 1 {
		t.Fatal("n개 제한")
	}
}

func TestConfirmedTotal(t *testing.T) {
	s := open(t, t.TempDir(), "regtest")
	defer s.Close()
	ctx := context.Background()
	if sats, n, err := ConfirmedTotal(ctx, s.DB()); err != nil || sats != 0 || n != 0 {
		t.Fatalf("빈 DB: %d %d %v", sats, n, err)
	}
	a, err := InsertAccount(ctx, s.DB(), newAcct("tpub-n-1", "native_segwit"), addrs("e", 10), addrs("i", 10))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := InsertAccount(ctx, s.DB(), newAcct("tpub-n-2", "native_segwit"), addrs("f", 10), addrs("j", 10))
	d, _ := InsertAccount(ctx, s.DB(), newAcct("tpub-n-3", "native_segwit"), addrs("g", 10), addrs("k", 10))
	ins := func(acc int64, txid string, v int64, h any) {
		t.Helper()
		if _, err := s.DB().Exec(`INSERT INTO utxos(account_id, txid, vout, value_sats, address, branch, idx, block_height) VALUES(?,?,0,?, 'x', 0, 0, ?)`, acc, txid, v, h); err != nil {
			t.Fatal(err)
		}
	}
	ins(a, "t1", 1000, 5)
	ins(a, "t2", 200, nil) // 미확인은 뺀다
	ins(a, "t3", 50, 6)    // 아래에서 쓴다
	ins(b, "t4", 7, 7)
	ins(d, "t5", 9999, 7) // 지우는 중
	if _, err := s.DB().Exec(`INSERT INTO spends(account_id, prev_txid, prev_vout, spend_txid, spend_vin, value_sats, address, block_height) VALUES(?, 't3', 0, 's', 0, 50, 'x', NULL)`, a); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE accounts SET deleting = 1 WHERE id = ?`, d); err != nil {
		t.Fatal(err)
	}
	sats, n, err := ConfirmedTotal(ctx, s.DB())
	if err != nil || sats != 1007 || n != 2 {
		t.Fatalf("sats=%d n=%d err=%v", sats, n, err)
	}
	ba, _ := AccountBalance(ctx, s.DB(), a)
	bb, _ := AccountBalance(ctx, s.DB(), b)
	if ba.ConfirmedSats+bb.ConfirmedSats != sats {
		t.Fatal("AccountBalance 합과 다르다")
	}
}
