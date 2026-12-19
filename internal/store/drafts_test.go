package store

import (
	"context"
	"errors"
	"testing"
)

func draftFixture(t *testing.T) (*Store, int64) {
	t.Helper()
	s := open(t, t.TempDir(), "testnet4")
	t.Cleanup(func() { s.Close() })
	id, err := InsertAccount(context.Background(), s.DB(), newAcct("tpub-draft", "native_segwit"), addrs("e", 10), addrs("i", 10))
	if err != nil {
		t.Fatal(err)
	}
	return s, id
}

func addUTXO(t *testing.T, s *Store, acct int64, txid string, vout int, value int64, height *int64) {
	t.Helper()
	if _, err := s.DB().Exec(`INSERT INTO utxos(account_id, txid, vout, value_sats, address, branch, idx, block_height)
VALUES(?, ?, ?, ?, 'e-0', 0, 0, ?)`, acct, txid, vout, value, height); err != nil {
		t.Fatal(err)
	}
}

func h(n int64) *int64 { return &n }

func op(txid string, vout int) Outpoint { return Outpoint{txid, vout} }

func spendableSet(t *testing.T, s *Store, acct int64) map[Outpoint]bool {
	t.Helper()
	list, err := SpendableUTXOs(context.Background(), s.DB(), acct)
	if err != nil {
		t.Fatal(err)
	}
	m := map[Outpoint]bool{}
	for _, u := range list {
		m[op(u.TxID, u.Vout)] = true
	}
	return m
}

func sendDraft(acct int64, ins ...DraftInput) NewDraft {
	b, i := 1, 0
	return NewDraft{AccountID: acct, Kind: DraftKindSend, FeeRateX10: 25, VsizeEstimate: 141, FeeSats: 353,
		UnsignedPSBT: "cHNidP8BAAA=", SingleQR: true,
		Inputs: ins,
		Outputs: []DraftOutput{
			{N: 0, Address: "dest", ValueSats: 1000, Role: RoleRecipient},
			{N: 1, Address: "i-0", ValueSats: 500, Role: RoleChange, Branch: &b, Index: &i},
		}}
}

func din(txid string, vout int, v int64) DraftInput {
	return DraftInput{TxID: txid, Vout: vout, ValueSats: v, Branch: 0, Index: 0}
}

func TestSpendableRules(t *testing.T) {
	s, acct := draftFixture(t)
	ctx := context.Background()
	addUTXO(t, s, acct, "ok", 0, 5000, h(10))
	addUTXO(t, s, acct, "spent", 0, 5000, h(10))
	addUTXO(t, s, acct, "mempoolspent", 0, 5000, h(10))
	addUTXO(t, s, acct, "unconf", 0, 5000, nil)
	addUTXO(t, s, acct, "locked", 0, 5000, h(10))
	addUTXO(t, s, acct, "bcast", 0, 5000, h(10))
	addUTXO(t, s, acct, "bcastdone", 0, 5000, h(10))
	addUTXO(t, s, acct, "unlockedinactive", 0, 5000, h(10))
	if _, err := CreateDraft(ctx, s.DB(), sendDraft(acct, din("locked", 0, 5000))); err != nil {
		t.Fatal(err)
	}
	// 전파한 초안 둘: 하나는 spends가 아직 없고, 하나는 spends에 잡혔다.
	for _, b := range []struct{ in, txid string }{{"bcast", "pendingtx"}, {"bcastdone", "bcasttx"}} {
		id, err := CreateDraft(ctx, s.DB(), sendDraft(acct, din(b.in, 0, 5000)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB().Exec(`UPDATE drafts SET status='broadcast', txid=? WHERE id=?`, b.txid, id); err != nil {
			t.Fatal(err)
		}
	}
	for _, sp := range []struct {
		prev string
		hgt  *int64
		tx   string
	}{{"spent", h(11), "x1"}, {"mempoolspent", nil, "x2"}, {"bcastdone", h(12), "bcasttx"}} {
		if _, err := s.DB().Exec(`INSERT INTO spends(account_id, prev_txid, prev_vout, spend_txid, spend_vin, value_sats, address, block_height)
VALUES(?, ?, 0, ?, 0, 5000, 'e-0', ?)`, acct, sp.prev, sp.tx, sp.hgt); err != nil {
			t.Fatal(err)
		}
	}
	// 전파한 초안의 입력은 active=0이어도(전파하면 0) 동기화가 지출을 잡기 전에는 쓸 수 없다.
	if _, err := s.DB().Exec(`UPDATE draft_inputs SET active = 0 WHERE txid IN ('bcast','bcastdone')`); err != nil {
		t.Fatal(err)
	}
	// active=0이고 초안이 draft인 입력은 잠그지 않는다.
	id, err := CreateDraft(ctx, s.DB(), sendDraft(acct, din("unlockedinactive", 0, 5000)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE draft_inputs SET active = 0 WHERE draft_id = ?`, id); err != nil {
		t.Fatal(err)
	}

	got := spendableSet(t, s, acct)
	want := map[Outpoint]bool{op("ok", 0): true, op("unlockedinactive", 0): true}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for k := range want {
		if !got[k] {
			t.Fatalf("%v 가 빠졌다: %v", k, got)
		}
	}
	// bcastdone: spends 행이 있으므로 이미 쓴 출력이라 빠진다(위 규칙 1). 규칙 5만 따로 보려면 spends를 지운다.
	if _, err := s.DB().Exec(`DELETE FROM spends WHERE prev_txid = 'bcastdone'`); err != nil {
		t.Fatal(err)
	}
	if spendableSet(t, s, acct)[op("bcastdone", 0)] {
		t.Fatal("txid가 spends에 없는 전파 초안의 입력은 못 쓴다")
	}
	// 그 거래가 spend_txid로 나타나면(다른 출력의 지출) 초안의 입력은 풀린다(utxo 자체는 spends가 없는 상태).
	if _, err := s.DB().Exec(`INSERT INTO spends(account_id, prev_txid, prev_vout, spend_txid, spend_vin, value_sats, address, block_height)
VALUES(?, 'other', 0, 'bcasttx', 1, 1, 'e-0', 12)`, acct); err != nil {
		t.Fatal(err)
	}
	if !spendableSet(t, s, acct)[op("bcastdone", 0)] {
		t.Fatal("지출을 잡은 뒤에는 풀려야 한다")
	}
}

func TestSpendableOrderAndAllSpendable(t *testing.T) {
	s, acct := draftFixture(t)
	ctx := context.Background()
	addUTXO(t, s, acct, "b", 1, 100, h(5))
	addUTXO(t, s, acct, "b", 0, 100, h(5))
	addUTXO(t, s, acct, "a", 0, 300, h(7))
	addUTXO(t, s, acct, "c", 0, 50, h(5))
	addUTXO(t, s, acct, "m", 0, 900, nil)
	list, err := SpendableUTXOs(ctx, s.DB(), acct)
	if err != nil {
		t.Fatal(err)
	}
	var order []Outpoint
	for _, u := range list {
		order = append(order, op(u.TxID, u.Vout))
	}
	want := []Outpoint{op("b", 0), op("b", 1), op("c", 0), op("a", 0)}
	if len(order) != len(want) {
		t.Fatalf("%v", order)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("순서 %v, 기대 %v", order, want)
		}
	}
	if list[0].BlockHeight != 5 || list[0].Address != "e-0" {
		t.Fatalf("필드 %+v", list[0])
	}
	for _, c := range []struct {
		ops []Outpoint
		ok  bool
	}{
		{nil, true},
		{[]Outpoint{op("a", 0), op("b", 0)}, true},
		{[]Outpoint{op("a", 0), op("m", 0)}, false},    // 미확인
		{[]Outpoint{op("a", 0), op("nope", 0)}, false}, // 없음
		{[]Outpoint{op("a", 0), op("a", 0)}, false},    // 겹침
	} {
		ok, err := AllSpendable(ctx, s.DB(), acct, c.ops)
		if err != nil || ok != c.ok {
			t.Fatalf("%v: ok=%v err=%v", c.ops, ok, err)
		}
	}
	if ok, _ := AllSpendable(ctx, s.DB(), acct+1, []Outpoint{op("a", 0)}); ok {
		t.Fatal("다른 계정의 UTXO는 쓸 수 없다")
	}
}

func TestChangeAddress(t *testing.T) {
	s, acct := draftFixture(t)
	ctx := context.Background()
	addUTXO(t, s, acct, "f", 0, 5000, h(1))
	pick := func() ChangePick {
		p, err := FindChangeAddress(ctx, s.DB(), acct)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := pick(); !p.Found || p.Index != 0 || p.Address != "i-0" {
		t.Fatalf("%+v", p)
	}
	// 사용한 주소는 건너뛴다.
	if _, err := s.DB().Exec(`UPDATE addresses SET used = 1 WHERE account_id = ? AND branch = 1 AND idx = 0`, acct); err != nil {
		t.Fatal(err)
	}
	if p := pick(); !p.Found || p.Index != 1 {
		t.Fatalf("%+v", p)
	}
	// 초안이 잡은 주소(change)도 건너뛴다. 입금 주소 체인의 own 출력은 주소 체인 1 주소와 겹치지 않는다.
	b, i := 1, 1
	d := sendDraft(acct, din("f", 0, 5000))
	d.Outputs[1] = DraftOutput{N: 1, Address: "i-1", ValueSats: 500, Role: RoleChange, Branch: &b, Index: &i}
	draftID, err := CreateDraft(ctx, s.DB(), d)
	if err != nil {
		t.Fatal(err)
	}
	if p := pick(); p.Index != 2 {
		t.Fatalf("%+v", p)
	}
	// own 역할도 잡는다.
	b2, i2 := 1, 2
	d2 := sendDraft(acct, din("f", 0, 5000))
	addUTXO(t, s, acct, "g", 0, 5000, h(1))
	d2.Inputs = []DraftInput{din("g", 0, 5000)}
	d2.Kind = DraftKindSplit
	d2.Outputs = []DraftOutput{{N: 0, Address: "i-2", ValueSats: 1, Role: RoleOwn, Branch: &b2, Index: &i2}}
	if _, err := CreateDraft(ctx, s.DB(), d2); err != nil {
		t.Fatal(err)
	}
	if p := pick(); p.Index != 3 {
		t.Fatalf("%+v", p)
	}
	// 지우면 풀린다.
	if acctID, err := DeleteDraft(ctx, s.DB(), draftID); err != nil || acctID != acct {
		t.Fatal(acctID, err)
	}
	if p := pick(); p.Index != 1 {
		t.Fatalf("지운 뒤 %+v", p)
	}
	// 전파한 초안(broadcast)의 change 주소도 used=0이면 잡힌 것으로 본다.
	if _, err := s.DB().Exec(`UPDATE drafts SET status='broadcast', txid='t' WHERE status='draft' AND id <> ?`, 0); err != nil {
		t.Fatal(err)
	}
	if p := pick(); p.Index != 1 {
		t.Fatalf("broadcast: %+v", p)
	}
	// 주소가 used=1이 되면 초안이 잡았어도 건너뛰는 쪽이 아니라 used 때문에 건너뛴다.
	if _, err := s.DB().Exec(`UPDATE addresses SET used = 1 WHERE account_id = ? AND branch = 1`, acct); err != nil {
		t.Fatal(err)
	}
	p := pick()
	if p.Found || p.NextIndex != 10 {
		t.Fatalf("표에 없으면 다음 번호: %+v", p)
	}
	if err := AddChangeAddress(ctx, s.DB(), acct, p.NextIndex, "i-10"); err != nil {
		t.Fatal(err)
	}
	if p := pick(); !p.Found || p.Index != 10 || p.Address != "i-10" {
		t.Fatalf("%+v", p)
	}
	st, _ := GetSyncState(ctx, s.DB(), acct)
	if st.PendingKeep[1] != nil {
		t.Fatalf("창 안이면 pending_keep_1을 건드리지 않는다: %v", *st.PendingKeep[1])
	}
	if st.KeepEnd[1] != 9 {
		t.Fatalf("keep_end 불변: %d", st.KeepEnd[1])
	}
	// 같은 번호, 같은 주소는 통과하고 다른 주소는 거부한다.
	if err := AddChangeAddress(ctx, s.DB(), acct, 10, "i-10"); err != nil {
		t.Fatal(err)
	}
	if err := AddChangeAddress(ctx, s.DB(), acct, 10, "other"); err == nil {
		t.Fatal("다른 주소는 거부해야 한다")
	}
	if err := AddChangeAddress(ctx, s.DB(), 999, 1, "z"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestChangeAddressBeyondWindow(t *testing.T) {
	s, acct := draftFixture(t)
	ctx := context.Background()
	if _, err := s.DB().Exec(`UPDATE sync_state SET window_end_1 = 10 WHERE account_id = ?`, acct); err != nil {
		t.Fatal(err)
	}
	if err := AddChangeAddress(ctx, s.DB(), acct, 10, "i-10"); err != nil { // 창 끝과 같으면 안
		t.Fatal(err)
	}
	st, _ := GetSyncState(ctx, s.DB(), acct)
	if st.PendingKeep[1] != nil {
		t.Fatal("창 끝과 같은 번호는 창 안이다")
	}
	if err := AddChangeAddress(ctx, s.DB(), acct, 11, "i-11"); err != nil {
		t.Fatal(err)
	}
	if err := AddChangeAddress(ctx, s.DB(), acct, 12, "i-12"); err != nil {
		t.Fatal(err)
	}
	if err := AddChangeAddress(ctx, s.DB(), acct, 11, "i-11"); err != nil { // 줄이지 않는다
		t.Fatal(err)
	}
	st, _ = GetSyncState(ctx, s.DB(), acct)
	if st.PendingKeep[1] == nil || *st.PendingKeep[1] != 12 || st.PendingKeep[0] != nil {
		t.Fatalf("%+v", st.PendingKeep)
	}
	if st.KeepEnd[1] != 9 || st.WindowEnd[1] != 10 {
		t.Fatalf("keep/window 불변: %+v %+v", st.KeepEnd, st.WindowEnd)
	}
}

func TestCreateDraftConflictAndAtomic(t *testing.T) {
	s, acct := draftFixture(t)
	ctx := context.Background()
	addUTXO(t, s, acct, "a", 0, 1000, h(1))
	addUTXO(t, s, acct, "b", 0, 2000, h(1))
	id1, err := CreateDraft(ctx, s.DB(), sendDraft(acct, din("a", 0, 1000)))
	if err != nil {
		t.Fatal(err)
	}
	// b를 먼저 넣고 a에서 충돌한다. 반쯤 남으면 안 된다.
	_, err = CreateDraft(ctx, s.DB(), sendDraft(acct, din("b", 0, 2000), din("a", 0, 1000)))
	if !errors.Is(err, ErrDraftConflict) {
		t.Fatalf("err = %v", err)
	}
	for table, want := range map[string]int{"drafts": 1, "draft_inputs": 1, "draft_outputs": 2} {
		if n := count(t, s, `SELECT count(*) FROM `+table); n != want {
			t.Fatalf("%s %d행, 기대 %d", table, n, want)
		}
	}
	if !spendableSet(t, s, acct)[op("b", 0)] {
		t.Fatal("b는 잡히지 않아야 한다")
	}
	// 풀리면 다시 만들 수 있다.
	if _, err := DeleteDraft(ctx, s.DB(), id1); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateDraft(ctx, s.DB(), sendDraft(acct, din("b", 0, 2000), din("a", 0, 1000))); err != nil {
		t.Fatal(err)
	}
}

func TestCreateDraftRejects(t *testing.T) {
	s, acct := draftFixture(t)
	ctx := context.Background()
	addUTXO(t, s, acct, "unconf", 0, 1000, nil)
	addUTXO(t, s, acct, "spent", 0, 1000, h(1))
	addUTXO(t, s, acct, "good", 0, 1000, h(1))
	if _, err := s.DB().Exec(`INSERT INTO spends(account_id, prev_txid, prev_vout, spend_txid, spend_vin, value_sats, address, block_height)
VALUES(?, 'spent', 0, 'x', 0, 1000, 'e-0', NULL)`, acct); err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string]DraftInput{
		"미확인":    din("unconf", 0, 1000),
		"멤풀이 씀":  din("spent", 0, 1000),
		"없는 출력":  din("nope", 0, 1000),
		"금액이 다름": din("good", 0, 999),
	} {
		if _, err := CreateDraft(ctx, s.DB(), sendDraft(acct, in)); !errors.Is(err, ErrUTXONotSpendable) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if n := count(t, s, `SELECT count(*) FROM drafts`) + count(t, s, `SELECT count(*) FROM draft_inputs`) + count(t, s, `SELECT count(*) FROM draft_outputs`); n != 0 {
		t.Fatalf("남은 행 %d", n)
	}
	// 전파한 초안의 입력.
	id, err := CreateDraft(ctx, s.DB(), sendDraft(acct, din("good", 0, 1000)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE drafts SET status='broadcast', txid='t' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE draft_inputs SET active=0 WHERE draft_id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateDraft(ctx, s.DB(), sendDraft(acct, din("good", 0, 1000))); !errors.Is(err, ErrUTXONotSpendable) {
		t.Fatal(err)
	}
	// 지우는 중인 계정, 없는 계정.
	if _, err := CreateDraft(ctx, s.DB(), sendDraft(999, din("good", 0, 1000))); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := MarkDeleting(ctx, s.DB(), acct); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateDraft(ctx, s.DB(), sendDraft(acct, din("good", 0, 1000))); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := GetDraft(ctx, s.DB(), id); !errors.Is(err, ErrDraftNotFound) {
		t.Fatal(err)
	}
	if _, err := ListDrafts(ctx, s.DB(), acct, 0); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := DeleteDraft(ctx, s.DB(), id); !errors.Is(err, ErrDraftNotFound) {
		t.Fatal(err)
	}
}

func TestCreateDraftValidation(t *testing.T) {
	s, acct := draftFixture(t)
	ctx := context.Background()
	addUTXO(t, s, acct, "a", 0, 1000, h(1))
	bad := sendDraft(acct, din("a", 0, 1000))
	bad.Kind = "x"
	if _, err := CreateDraft(ctx, s.DB(), bad); err == nil {
		t.Fatal("종류")
	}
	bad = sendDraft(acct, din("a", 0, 1000))
	bad.Outputs[0].Branch = new(int)
	if _, err := CreateDraft(ctx, s.DB(), bad); err == nil {
		t.Fatal("recipient에 주소 체인")
	}
	bad = sendDraft(acct, din("a", 0, 1000), din("a", 0, 1000))
	if _, err := CreateDraft(ctx, s.DB(), bad); err == nil || errors.Is(err, ErrDraftConflict) {
		t.Fatalf("겹친 입력 %v", err)
	}
	if _, err := CreateDraft(ctx, s.DB(), sendDraft(acct)); err == nil {
		t.Fatal("입력 없음")
	}
}

func TestGetListDeleteDrafts(t *testing.T) {
	s, acct := draftFixture(t)
	ctx := context.Background()
	for _, id := range []string{"a", "b", "c"} {
		addUTXO(t, s, acct, id, 0, 1000, h(1))
	}
	if list, err := ListDrafts(ctx, s.DB(), acct, 0); err != nil || list == nil || len(list) != 0 {
		t.Fatalf("빈 목록 %v %v", list, err)
	}
	var ids []int64
	for _, id := range []string{"c", "a", "b"} {
		d := sendDraft(acct, din(id, 0, 1000))
		if id == "b" {
			d.Inputs = []DraftInput{din("b", 0, 1000)}
		}
		n, err := CreateDraft(ctx, s.DB(), d)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, n)
	}
	list, err := ListDrafts(ctx, s.DB(), acct, 0)
	if err != nil || len(list) != 3 {
		t.Fatal(list, err)
	}
	for i, d := range list {
		if d.ID != ids[2-i] {
			t.Fatalf("순서 %d: %d", i, d.ID)
		}
		if len(d.Inputs) != 1 || len(d.Outputs) != 2 {
			t.Fatalf("입출력 %+v", d)
		}
	}
	if l, _ := ListDrafts(ctx, s.DB(), acct, 2); len(l) != 2 || l[0].ID != ids[2] || l[1].ID != ids[1] {
		t.Fatalf("limit %+v", l)
	}
	if l, _ := ListDrafts(ctx, s.DB(), acct, -1); len(l) != 3 {
		t.Fatal("limit<=0은 전부")
	}
	d, err := GetDraft(ctx, s.DB(), ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if d.AccountID != acct || d.Kind != "send" || d.Status != "draft" || d.FeeRateX10 != 25 || d.VsizeEstimate != 141 ||
		d.FeeSats != 353 || d.UnsignedPSBT == nil || *d.UnsignedPSBT != "cHNidP8BAAA=" || !d.SingleQR || d.TxID != nil || d.BroadcastAt != nil || d.SignedTxHex != nil {
		t.Fatalf("%+v", d)
	}
	if len(d.CreatedAt) != len("2006-01-02T15:04:05Z") || d.CreatedAt != d.UpdatedAt {
		t.Fatalf("시각 %q %q", d.CreatedAt, d.UpdatedAt)
	}
	if d.Inputs[0] != (DraftInput{TxID: "c", Vout: 0, ValueSats: 1000, Active: true}) {
		t.Fatalf("%+v", d.Inputs[0])
	}
	o := d.Outputs
	if o[0].N != 0 || o[0].Role != RoleRecipient || o[0].Branch != nil || o[0].Index != nil ||
		o[1].N != 1 || o[1].Role != RoleChange || o[1].Branch == nil || *o[1].Branch != 1 || *o[1].Index != 0 {
		t.Fatalf("%+v", o)
	}
	if _, err := GetDraft(ctx, s.DB(), 999); !errors.Is(err, ErrDraftNotFound) {
		t.Fatal(err)
	}
	// 입력 저장 순서(PK 순서가 아니다).
	addUTXO(t, s, acct, "z", 0, 10, h(1))
	addUTXO(t, s, acct, "y", 0, 10, h(1))
	n, err := CreateDraft(ctx, s.DB(), NewDraft{AccountID: acct, Kind: DraftKindMerge, UnsignedPSBT: "cHNidP8BAAA=", Inputs: []DraftInput{din("z", 0, 10), din("y", 0, 10)},
		Outputs: []DraftOutput{{N: 0, Address: "e-1", ValueSats: 5, Role: RoleOwn, Branch: new(int), Index: ip(1)}}})
	if err != nil {
		t.Fatal(err)
	}
	if g, _ := GetDraft(ctx, s.DB(), n); g.Inputs[0].TxID != "z" || g.Inputs[1].TxID != "y" {
		t.Fatalf("%+v", g.Inputs)
	}
}

func TestDeleteDraft(t *testing.T) {
	s, acct := draftFixture(t)
	ctx := context.Background()
	addUTXO(t, s, acct, "a", 0, 1000, h(1))
	id, err := CreateDraft(ctx, s.DB(), sendDraft(acct, din("a", 0, 1000)))
	if err != nil {
		t.Fatal(err)
	}
	if spendableSet(t, s, acct)[op("a", 0)] {
		t.Fatal("잡혔어야 한다")
	}
	utxos, _ := ListUTXOs(ctx, s.DB(), acct)
	if len(utxos) != 1 || utxos[0].LockedByDraftID == nil || *utxos[0].LockedByDraftID != id {
		t.Fatalf("locked_by_draft_id %+v", utxos)
	}
	// 전파한 초안은 지울 수 없다.
	if _, err := s.DB().Exec(`UPDATE drafts SET status='broadcast', txid='t' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := DeleteDraft(ctx, s.DB(), id); !errors.Is(err, ErrDraftBroadcast) {
		t.Fatal(err)
	}
	if count(t, s, `SELECT count(*) FROM drafts`) != 1 || count(t, s, `SELECT count(*) FROM draft_inputs`) != 1 {
		t.Fatal("지워지면 안 된다")
	}
	if _, err := s.DB().Exec(`UPDATE drafts SET status='signed' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	got, err := DeleteDraft(ctx, s.DB(), id)
	if err != nil || got != acct {
		t.Fatal(got, err)
	}
	for _, tbl := range []string{"drafts", "draft_inputs", "draft_outputs"} {
		if n := count(t, s, `SELECT count(*) FROM `+tbl); n != 0 {
			t.Fatalf("%s %d행이 남았다", tbl, n)
		}
	}
	if !spendableSet(t, s, acct)[op("a", 0)] {
		t.Fatal("풀렸어야 한다")
	}
	if _, err := DeleteDraft(ctx, s.DB(), id); !errors.Is(err, ErrDraftNotFound) {
		t.Fatal(err)
	}
}

func TestCreateDraftStoresPSBTAndSingleQR(t *testing.T) {
	s, acct := draftFixture(t)
	ctx := context.Background()
	addUTXO(t, s, acct, "p1", 0, 1000, h(5))
	addUTXO(t, s, acct, "p2", 0, 1000, h(5))
	d := sendDraft(acct, din("p1", 0, 1000))
	d.SingleQR = false
	id, err := CreateDraft(ctx, s.DB(), d)
	if err != nil {
		t.Fatal(err)
	}
	got, err := GetDraft(ctx, s.DB(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got.UnsignedPSBT == nil || *got.UnsignedPSBT != d.UnsignedPSBT || got.SingleQR {
		t.Fatalf("저장값이 다르다: %v %v", got.UnsignedPSBT, got.SingleQR)
	}
	d2 := sendDraft(acct, din("p2", 0, 1000))
	id2, err := CreateDraft(ctx, s.DB(), d2)
	if err != nil {
		t.Fatal(err)
	}
	got2, _ := GetDraft(ctx, s.DB(), id2)
	if !got2.SingleQR {
		t.Fatal("single_qr가 저장되지 않았다")
	}
}

func TestCreateDraftRejectsEmptyPSBT(t *testing.T) {
	s, acct := draftFixture(t)
	d := sendDraft(acct, din("e1", 0, 1000))
	d.UnsignedPSBT = ""
	if _, err := CreateDraft(context.Background(), s.DB(), d); err == nil {
		t.Fatal("빈 PSBT를 받았다")
	}
	var n int
	if err := s.DB().QueryRow(`SELECT count(*) FROM drafts`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("초안이 저장됐다 %d %v", n, err)
	}
}

func TestSaveSignedDraft(t *testing.T) {
	s, acct := draftFixture(t)
	ctx := context.Background()
	addUTXO(t, s, acct, "s1", 0, 1000, h(1))
	id, err := CreateDraft(ctx, s.DB(), sendDraft(acct, din("s1", 0, 1000)))
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveSignedDraft(ctx, s.DB(), id, "aa", "tx1"); err != nil {
		t.Fatal(err)
	}
	d, _ := GetDraft(ctx, s.DB(), id)
	if d.Status != DraftStatusSigned || d.SignedTxHex == nil || *d.SignedTxHex != "aa" || d.TxID == nil || *d.TxID != "tx1" {
		t.Fatalf("저장 결과 %+v", d)
	}
	// signed면 새 서명본으로 바꾼다.
	if err := SaveSignedDraft(ctx, s.DB(), id, "bb", "tx2"); err != nil {
		t.Fatal(err)
	}
	d, _ = GetDraft(ctx, s.DB(), id)
	if d.Status != DraftStatusSigned || *d.SignedTxHex != "bb" || *d.TxID != "tx2" {
		t.Fatalf("바꾸기 결과 %+v", d)
	}
	// 전파한 초안은 바꾸지 않는다.
	if _, err := s.DB().Exec(`UPDATE drafts SET status='broadcast' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if err := SaveSignedDraft(ctx, s.DB(), id, "cc", "tx3"); !errors.Is(err, ErrDraftBroadcast) {
		t.Fatal(err)
	}
	d, _ = GetDraft(ctx, s.DB(), id)
	if *d.SignedTxHex != "bb" || d.Status != DraftStatusBroadcast {
		t.Fatalf("전파한 초안이 바뀌었다 %+v", d)
	}
	// 없는 초안
	if err := SaveSignedDraft(ctx, s.DB(), id+99, "cc", "tx3"); !errors.Is(err, ErrDraftNotFound) {
		t.Fatal(err)
	}
	// PSBT가 없는 초안
	if _, err := s.DB().Exec(`UPDATE drafts SET status='draft', unsigned_psbt=NULL WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if err := SaveSignedDraft(ctx, s.DB(), id, "cc", "tx3"); !errors.Is(err, ErrDraftNoPSBT) {
		t.Fatal(err)
	}
	// 계정이 지우는 중이면 없는 초안이다.
	if _, err := s.DB().Exec(`UPDATE drafts SET unsigned_psbt='AAAA' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE accounts SET deleting=1 WHERE id=?`, acct); err != nil {
		t.Fatal(err)
	}
	if err := SaveSignedDraft(ctx, s.DB(), id, "cc", "tx3"); !errors.Is(err, ErrDraftNotFound) {
		t.Fatal(err)
	}
}

func TestMarkDraftBroadcast(t *testing.T) {
	s, acct := draftFixture(t)
	ctx := context.Background()
	addUTXO(t, s, acct, "b1", 0, 1000, h(1))
	addUTXO(t, s, acct, "b2", 0, 2000, h(1))
	id, err := CreateDraft(ctx, s.DB(), sendDraft(acct, din("b1", 0, 1000), din("b2", 0, 2000)))
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveSignedDraft(ctx, s.DB(), id, "aa", "tx1"); err != nil {
		t.Fatal(err)
	}
	if err := MarkDraftBroadcast(ctx, s.DB(), id, "aa", "tx1"); err != nil {
		t.Fatal(err)
	}
	d, _ := GetDraft(ctx, s.DB(), id)
	if d.Status != DraftStatusBroadcast || d.BroadcastAt == nil || *d.BroadcastAt == "" ||
		*d.SignedTxHex != "aa" || *d.TxID != "tx1" || d.UpdatedAt != *d.BroadcastAt {
		t.Fatalf("%+v", d)
	}
	for _, in := range d.Inputs {
		if in.Active {
			t.Fatalf("active가 남았다 %+v", in)
		}
	}
	// 이미 전파됨: 구분 오류, broadcast_at 그대로
	first := *d.BroadcastAt
	if err := MarkDraftBroadcast(ctx, s.DB(), id, "bb", "tx9"); !errors.Is(err, ErrDraftBroadcast) {
		t.Fatal(err)
	}
	d, _ = GetDraft(ctx, s.DB(), id)
	if *d.BroadcastAt != first || *d.TxID != "tx1" || *d.SignedTxHex != "aa" {
		t.Fatalf("바뀌었다 %+v", d)
	}
	// 회귀: 잠금에는 안 걸리지만 spends에 없는 동안 쓸 수 없다.
	if m := spendableSet(t, s, acct); len(m) != 0 {
		t.Fatalf("전파한 초안의 입력이 나온다 %v", m)
	}
	ok, err := AllSpendable(ctx, s.DB(), acct, []Outpoint{op("b1", 0)})
	if err != nil || ok {
		t.Fatalf("%v %v", ok, err)
	}
	var lock int
	if err := s.DB().QueryRow(`SELECT count(*) FROM draft_inputs WHERE draft_id = ? AND active = 1`, id).Scan(&lock); err != nil || lock != 0 {
		t.Fatalf("%d %v", lock, err)
	}
	if _, err := DeleteDraft(ctx, s.DB(), id); !errors.Is(err, ErrDraftBroadcast) {
		t.Fatal(err)
	}
}

func TestMarkDraftBroadcastFromDraftAndErrors(t *testing.T) {
	s, acct := draftFixture(t)
	ctx := context.Background()
	addUTXO(t, s, acct, "c1", 0, 1000, h(1))
	id, err := CreateDraft(ctx, s.DB(), sendDraft(acct, din("c1", 0, 1000)))
	if err != nil {
		t.Fatal(err)
	}
	// 예외 경로: draft에서 바로
	if err := MarkDraftBroadcast(ctx, s.DB(), id, "dd", "tx5"); err != nil {
		t.Fatal(err)
	}
	d, _ := GetDraft(ctx, s.DB(), id)
	if d.Status != DraftStatusBroadcast || *d.SignedTxHex != "dd" || *d.TxID != "tx5" || d.BroadcastAt == nil || d.Inputs[0].Active {
		t.Fatalf("%+v", d)
	}
	if err := MarkDraftBroadcast(ctx, s.DB(), id+99, "dd", "tx5"); !errors.Is(err, ErrDraftNotFound) {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE drafts SET status='draft', unsigned_psbt=NULL, broadcast_at=NULL WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if err := MarkDraftBroadcast(ctx, s.DB(), id, "dd", "tx5"); !errors.Is(err, ErrDraftNoPSBT) {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE drafts SET unsigned_psbt='AAAA' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE accounts SET deleting=1 WHERE id=?`, acct); err != nil {
		t.Fatal(err)
	}
	if err := MarkDraftBroadcast(ctx, s.DB(), id, "dd", "tx5"); !errors.Is(err, ErrDraftNotFound) {
		t.Fatal(err)
	}
}
