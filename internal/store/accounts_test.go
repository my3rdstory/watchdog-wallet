package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func addrs(prefix string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s-%d", prefix, i)
	}
	return out
}

func newAcct(xpub, typ string) NewAccount {
	return NewAccount{Network: "testnet4", Label: "시험 " + xpub, ScriptType: typ, Xpub: xpub,
		MasterFingerprint: "d34db33f", AccountPath: "84h/1h/0h", DescExternal: "desc-ext#aaaaaaaa", DescInternal: "desc-int#bbbbbbbb"}
}

func count(t *testing.T, s *Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestInsertAndRead(t *testing.T) {
	s := open(t, t.TempDir(), "testnet4")
	defer s.Close()
	ctx := context.Background()
	id, err := InsertAccount(ctx, s.DB(), newAcct("tpub-test-1", "native_segwit"), addrs("e", 10), addrs("i", 10))
	if err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT count(*) FROM addresses WHERE account_id=?`, id); n != 20 {
		t.Fatalf("addresses = %d", n)
	}
	if n := count(t, s, `SELECT count(*) FROM sync_state WHERE account_id=?`, id); n != 1 {
		t.Fatalf("sync_state = %d", n)
	}
	a, err := GetAccount(ctx, s.DB(), id)
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != id || a.Xpub != "tpub-test-1" || a.DescExternal != "desc-ext#aaaaaaaa" || a.Network != "testnet4" ||
		a.CreatedAt != a.UpdatedAt || len(a.CreatedAt) != len("2026-11-28T07:00:00Z") {
		t.Fatalf("a = %+v", a)
	}
	if a.CursorHeight != -1 || a.CursorHash != nil || a.KeepEnd0 != 9 || a.KeepEnd1 != 9 || a.WindowEnd0 != 999 ||
		a.WindowEnd1 != 999 || a.FirstSyncedAt != nil || a.LastSyncedAt != nil || a.LastError != nil {
		t.Fatalf("sync = %+v", a)
	}
	if a.LastUsed0 != nil || a.LastUsed1 != nil || a.Balance != (Balance{}) {
		t.Fatalf("used/balance = %+v", a)
	}
	list, err := ListAddresses(ctx, s.DB(), id, 1)
	if err != nil || len(list) != 10 || list[0] != (AddressRow{0, "i-0", false}) || list[9].Index != 9 {
		t.Fatalf("list=%v err=%v", list, err)
	}
	if list, _ := ListAddresses(ctx, s.DB(), id, 0); list[3].Address != "e-3" {
		t.Fatalf("list=%v", list)
	}

	// last_used와 잔액
	db := s.DB()
	db.Exec(`UPDATE addresses SET used=1 WHERE account_id=? AND branch=0 AND idx IN (2,5)`, id)
	db.Exec(`INSERT INTO utxos(account_id,txid,vout,value_sats,address,branch,idx,block_height) VALUES(?, 't1',0,1000,'e-2',0,2,10),(?, 't2',0,500,'e-5',0,5,NULL),(?, 't3',1,70,'e-5',0,5,11)`, id, id, id)
	db.Exec(`INSERT INTO spends(account_id,prev_txid,prev_vout,spend_txid,spend_vin,value_sats,address) VALUES(?, 't3',1,'t4',0,70,'e-5')`, id)
	a, _ = GetAccount(ctx, db, id)
	if a.LastUsed0 == nil || *a.LastUsed0 != 5 || a.LastUsed1 != nil {
		t.Fatalf("last_used = %v %v", a.LastUsed0, a.LastUsed1)
	}
	if a.Balance != (Balance{1000, 500, 1500}) {
		t.Fatalf("balance = %+v", a.Balance)
	}
}

func TestInsertValidationAndDuplicate(t *testing.T) {
	s := open(t, t.TempDir(), "testnet4")
	defer s.Close()
	ctx := context.Background()
	if _, err := InsertAccount(ctx, s.DB(), newAcct("tpub-test-1", "native_segwit"), addrs("e", 9), addrs("i", 10)); err == nil {
		t.Fatal("주소 9개를 받았다")
	}
	if n := count(t, s, `SELECT count(*) FROM accounts`); n != 0 {
		t.Fatalf("accounts = %d", n)
	}
	if _, err := InsertAccount(ctx, s.DB(), newAcct("tpub-test-1", "native_segwit"), addrs("e", 10), addrs("i", 10)); err != nil {
		t.Fatal(err)
	}
	_, err := InsertAccount(ctx, s.DB(), newAcct("tpub-test-1", "native_segwit"), addrs("x", 10), addrs("y", 10))
	if !errors.Is(err, ErrDuplicate) {
		t.Fatalf("err = %v", err)
	}
	// 실패한 시도가 행을 남기지 않는다. 다른 주소 종류는 받는다.
	if n := count(t, s, `SELECT count(*) FROM addresses`); n != 20 {
		t.Fatalf("addresses = %d", n)
	}
	if _, err := InsertAccount(ctx, s.DB(), newAcct("tpub-test-1", "legacy"), addrs("l", 10), addrs("m", 10)); err != nil {
		t.Fatal(err)
	}
	id, label, del, found, err := FindAccountByKey(ctx, s.DB(), "testnet4", "tpub-test-1", "native_segwit")
	if err != nil || !found || del || id != 1 || label != "시험 tpub-test-1" {
		t.Fatalf("%v %v %v %v %v", id, label, del, found, err)
	}
	if _, _, _, found, _ := FindAccountByKey(ctx, s.DB(), "testnet4", "tpub-none", "native_segwit"); found {
		t.Fatal("없는 키를 찾았다")
	}
	MarkDeleting(ctx, s.DB(), 1)
	if _, _, del, found, _ := FindAccountByKey(ctx, s.DB(), "testnet4", "tpub-test-1", "native_segwit"); !found || !del {
		t.Fatalf("deleting 행을 못 찾았다")
	}
}

func TestAutoincrementNotReused(t *testing.T) {
	s := open(t, t.TempDir(), "testnet4")
	defer s.Close()
	ctx := context.Background()
	id1, err := InsertAccount(ctx, s.DB(), newAcct("tpub-test-1", "native_segwit"), addrs("e", 10), addrs("i", 10))
	if err != nil {
		t.Fatal(err)
	}
	if err := DeleteAccount(ctx, s.DB(), id1); err != nil {
		t.Fatal(err)
	}
	id2, err := InsertAccount(ctx, s.DB(), newAcct("tpub-test-1", "native_segwit"), addrs("e", 10), addrs("i", 10))
	if err != nil {
		t.Fatal(err)
	}
	if id2 <= id1 {
		t.Fatalf("id2=%d id1=%d: 지운 ID를 다시 썼다", id2, id1)
	}
}

func TestDeletingHidden(t *testing.T) {
	s := open(t, t.TempDir(), "testnet4")
	defer s.Close()
	ctx := context.Background()
	db := s.DB()
	var ids []int64
	for i := 1; i <= 3; i++ {
		id, err := InsertAccount(ctx, db, newAcct(fmt.Sprintf("tpub-test-%d", i), "native_segwit"), addrs(fmt.Sprintf("e%d", i), 10), addrs(fmt.Sprintf("i%d", i), 10))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	list, err := ListAccounts(ctx, db)
	if err != nil || len(list) != 3 || list[0].ID != ids[0] || list[2].ID != ids[2] {
		t.Fatalf("list=%v err=%v", list, err)
	}
	if err := MarkDeleting(ctx, db, ids[1]); err != nil {
		t.Fatal(err)
	}
	if err := MarkDeleting(ctx, db, ids[1]); !errors.Is(err, ErrNotFound) {
		t.Fatalf("두 번째 표시 err = %v", err)
	}
	if err := MarkDeleting(ctx, db, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("없는 계정 err = %v", err)
	}
	list, _ = ListAccounts(ctx, db)
	if len(list) != 2 || list[0].ID != ids[0] || list[1].ID != ids[2] {
		t.Fatalf("list = %v", list)
	}
	if _, err := GetAccount(ctx, db, ids[1]); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetAccount err = %v", err)
	}
	if _, err := GetAccount(ctx, db, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetAccount err = %v", err)
	}
	if err := UnmarkDeleting(ctx, db, ids[1]); err != nil {
		t.Fatal(err)
	}
	if _, err := GetAccount(ctx, db, ids[1]); err != nil {
		t.Fatalf("되돌린 뒤 err = %v", err)
	}
	if err := UnmarkDeleting(ctx, db, ids[1]); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestDeleteCascade(t *testing.T) {
	s := open(t, t.TempDir(), "testnet4")
	defer s.Close()
	ctx := context.Background()
	db := s.DB()
	var fk int
	db.QueryRow(`PRAGMA foreign_keys`).Scan(&fk)
	if fk != 1 {
		t.Fatalf("foreign_keys = %d", fk)
	}
	id1, _ := InsertAccount(ctx, db, newAcct("tpub-test-1", "native_segwit"), addrs("e", 10), addrs("i", 10))
	id2, _ := InsertAccount(ctx, db, newAcct("tpub-test-2", "native_segwit"), addrs("f", 10), addrs("j", 10))
	db.Exec(`INSERT INTO utxos(account_id,txid,vout,value_sats,address,branch,idx) VALUES(?, 't',0,1,'e-0',0,0)`, id1)
	if err := DeleteAccount(ctx, db, id1); err != nil {
		t.Fatal(err)
	}
	for _, tb := range []string{"addresses", "sync_state", "utxos"} {
		if n := count(t, s, `SELECT count(*) FROM `+tb+` WHERE account_id=?`, id1); n != 0 {
			t.Errorf("%s에 %d행이 남았다", tb, n)
		}
	}
	if n := count(t, s, `SELECT count(*) FROM addresses WHERE account_id=?`, id2); n != 20 {
		t.Errorf("다른 계정의 주소 = %d", n)
	}
	if n := count(t, s, `SELECT count(*) FROM sync_state WHERE account_id=?`, id2); n != 1 {
		t.Errorf("다른 계정의 sync_state = %d", n)
	}
	if err := DeleteAccount(ctx, db, id1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestListAccountsEmptyNotNil(t *testing.T) {
	s := open(t, t.TempDir(), "testnet4")
	defer s.Close()
	list, err := ListAccounts(context.Background(), s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if list == nil || len(list) != 0 {
		t.Fatalf("list = %#v", list)
	}
}

func TestInsertRollsBackAfterAccountRow(t *testing.T) {
	s := open(t, t.TempDir(), "testnet4")
	defer s.Close()
	ext := addrs("e", 10)
	ext[7] = ext[3] // UNIQUE(account_id, address) 위반
	_, err := InsertAccount(context.Background(), s.DB(), newAcct("tpub-test-1", "native_segwit"), ext, addrs("i", 10))
	if err == nil {
		t.Fatal("같은 주소를 두 번 넣었는데 오류가 없다")
	}
	if errors.Is(err, ErrDuplicate) {
		t.Fatalf("주소 중복이 계정 중복으로 읽혔다: %v", err)
	}
	for _, tb := range []string{"accounts", "addresses", "sync_state"} {
		if n := count(t, s, `SELECT count(*) FROM `+tb); n != 0 {
			t.Errorf("%s에 %d행이 남았다", tb, n)
		}
	}
}
