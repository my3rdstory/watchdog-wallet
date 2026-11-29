package store

import (
	"context"
	"testing"
)

func TestDepositAddresses(t *testing.T) {
	s, acct := draftFixture(t)
	ctx := context.Background()
	db := s.DB()
	p, err := FindDepositAddresses(ctx, db, acct, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Free) != 3 || p.Free[0].Index != 0 || p.Free[2].Index != 2 || p.Free[0].Address != "e-0" || p.NextIndex != 10 {
		t.Fatalf("%+v", p)
	}
	// 0번은 쓴 주소, 1번은 초안이 잡음, 2번은 own 출력의 취소된 초안은 없음
	if _, err := db.Exec(`UPDATE addresses SET used = 1 WHERE account_id = ? AND branch = 0 AND idx = 0`, acct); err != nil {
		t.Fatal(err)
	}
	addUTXO(t, s, acct, tx64s("a"), 0, 100000, h(5))
	nd := sendDraft(acct, din(tx64s("a"), 0, 100000))
	b, i := 0, 1
	nd.Outputs = []DraftOutput{{N: 0, Address: "e-1", ValueSats: 99000, Role: RoleOwn, Branch: &b, Index: &i}}
	if _, err := CreateDraft(ctx, db, nd); err != nil {
		t.Fatal(err)
	}
	p, err = FindDepositAddresses(ctx, db, acct, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Free) != 2 || p.Free[0].Index != 2 || p.Free[1].Index != 3 {
		t.Fatalf("%+v", p.Free)
	}
	p, _ = FindDepositAddresses(ctx, db, acct, 100)
	if len(p.Free) != 8 {
		t.Fatalf("미사용 %d개", len(p.Free))
	}
	if _, err := FindDepositAddresses(ctx, db, acct+99, 1); err != ErrNotFound {
		t.Fatalf("err = %v", err)
	}
}

func tx64s(c string) string {
	s := ""
	for len(s) < 64 {
		s += c
	}
	return s
}

func TestAddDepositAddressesPendingKeep(t *testing.T) {
	s, acct := draftFixture(t)
	ctx := context.Background()
	if _, err := s.DB().Exec(`UPDATE sync_state SET window_end_0 = 10 WHERE account_id = ?`, acct); err != nil {
		t.Fatal(err)
	}
	if err := AddDepositAddresses(ctx, s.DB(), acct, 10, []string{"e-10"}); err != nil { // 창 끝과 같으면 안
		t.Fatal(err)
	}
	st, _ := GetSyncState(ctx, s.DB(), acct)
	if st.PendingKeep[0] != nil {
		t.Fatal("창 끝과 같은 번호는 창 안이다")
	}
	if err := AddDepositAddresses(ctx, s.DB(), acct, 11, []string{"e-11", "e-12", "e-13"}); err != nil {
		t.Fatal(err)
	}
	if err := AddDepositAddresses(ctx, s.DB(), acct, 11, []string{"e-11"}); err != nil { // 줄이지 않는다
		t.Fatal(err)
	}
	st, _ = GetSyncState(ctx, s.DB(), acct)
	if st.PendingKeep[0] == nil || *st.PendingKeep[0] != 13 || st.PendingKeep[1] != nil {
		t.Fatalf("%+v", st.PendingKeep)
	}
	if st.KeepEnd[0] != 9 || st.WindowEnd[0] != 10 {
		t.Fatalf("keep/window 불변: %+v %+v", st.KeepEnd, st.WindowEnd)
	}
	if err := AddDepositAddresses(ctx, s.DB(), acct, 11, []string{"다른 주소"}); err == nil {
		t.Fatal("같은 번호에 다른 주소는 거부해야 한다")
	}
	p, _ := FindDepositAddresses(ctx, s.DB(), acct, 1)
	if p.NextIndex != 14 {
		t.Fatalf("NextIndex %d", p.NextIndex)
	}
}
