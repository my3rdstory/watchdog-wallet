package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func at38Keyed(t *testing.T, js string, keyOf func(map[string]any) (string, error)) a38Keyed {
	t.Helper()
	var list []map[string]any
	dec := json.NewDecoder(strings.NewReader(js))
	dec.UseNumber()
	if err := dec.Decode(&list); err != nil {
		t.Fatal(err)
	}
	k, err := a38BuildKeyed(list, keyOf)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestA38DiffKeyedOrderAndFields(t *testing.T) {
	a := at38Keyed(t, `[{"txid":"aa","confirmations":3,"net_sats":5},{"txid":"bb","confirmations":1,"net_sats":-2}]`, a38TxKey)
	b := at38Keyed(t, `[{"net_sats":-2,"txid":"bb","confirmations":1},{"txid":"aa","net_sats":5,"confirmations":3}]`, a38TxKey)
	if bad := a38DiffKeyed("x", a, b); len(bad) != 0 {
		t.Fatal(bad)
	}
	c := at38Keyed(t, `[{"txid":"aa","confirmations":4,"net_sats":5},{"txid":"cc","confirmations":1,"net_sats":-2}]`, a38TxKey)
	bad := a38DiffKeyed("x", a, c)
	if len(bad) != 3 {
		t.Fatal(bad)
	}
	if !strings.Contains(strings.Join(bad, ";"), "aa(confirmations)") {
		t.Fatal(bad)
	}
	// 한쪽에만 있는 필드
	d := at38Keyed(t, `[{"txid":"aa","confirmations":3,"net_sats":5,"extra":null},{"txid":"bb","confirmations":1,"net_sats":-2}]`, a38TxKey)
	if bad := a38DiffKeyed("x", a, d); len(bad) != 1 || !strings.Contains(bad[0], "aa(extra)") {
		t.Fatal(bad)
	}
}

func TestA38UtxoKey(t *testing.T) {
	k := at38Keyed(t, `[{"txid":"aa","vout":0},{"txid":"aa","vout":1}]`, a38UtxoKey)
	if len(k) != 2 {
		t.Fatal(k)
	}
	var list []map[string]any
	_ = json.Unmarshal([]byte(`[{"txid":"aa","vout":0},{"txid":"aa","vout":0}]`), &list)
	dec := json.NewDecoder(strings.NewReader(`[{"txid":"aa","vout":0},{"txid":"aa","vout":0}]`))
	dec.UseNumber()
	list = nil
	_ = dec.Decode(&list)
	if _, err := a38BuildKeyed(list, a38UtxoKey); err == nil {
		t.Fatal("열쇠 겹침은 오류여야 한다")
	}
}

func TestA38AddrEnd(t *testing.T) {
	v := func(n int64) *int64 { return &n }
	for _, c := range []struct {
		in   *int64
		want int
		err  bool
	}{{v(9), 9, false}, {v(19), 19, false}, {v(1510), 19, false}, {v(0), 0, false}, {v(-1), 0, true}, {nil, 0, true}} {
		got, err := a38AddrEnd(c.in)
		if (err != nil) != c.err || got != c.want {
			t.Fatal(c, got, err)
		}
	}
}

func TestA38CheckAddrs(t *testing.T) {
	want := []string{"a", "b", "c"}
	if bad := a38CheckAddrs(want, map[int64]string{0: "a", 1: "b", 2: "c", 3: "z"}); len(bad) != 0 {
		t.Fatal(bad)
	}
	bad := a38CheckAddrs(want, map[int64]string{0: "a", 2: "x"})
	if len(bad) != 2 {
		t.Fatal(bad)
	}
}

func TestA38JudgeDrafts(t *testing.T) {
	if bad := a38JudgeDrafts([]byte(`{"drafts":[]}`)); len(bad) != 0 {
		t.Fatal(bad)
	}
	if bad := a38JudgeDrafts([]byte(`{"drafts":[{"id":3,"kind":"send","status":"broadcast"},{"id":2,"kind":"split","status":"discarded"}]}`)); len(bad) != 0 {
		t.Fatal(bad)
	}
	bad := a38JudgeDrafts([]byte(`{"drafts":[{"id":3,"kind":"merge","status":"signed"},{"id":2,"kind":"send","status":"draft"}]}`))
	if len(bad) != 2 || !strings.Contains(bad[0], "id=3 kind=merge status=signed") {
		t.Fatal(bad)
	}
	for _, s := range []string{`{}`, `{"drafts":null}`, `{"drafts":{}}`, `[]`, `{"drafts":[{"id":1,"kind":"send"}]}`, `nope`} {
		if bad := a38JudgeDrafts([]byte(s)); len(bad) == 0 {
			t.Fatal(s)
		}
	}
}

func TestA38Classify(t *testing.T) {
	mk := func(types ...string) []a38Acct {
		var l []a38Acct
		for i, ty := range types {
			l = append(l, a38Acct{ID: int64(i + 1), ScriptType: ty})
		}
		return l
	}
	got, err := a38Classify(mk("legacy", "native_segwit", "nested_segwit"))
	if err != nil || got[A1].ID != 2 || got[A2].ID != 3 || got[A3].ID != 1 {
		t.Fatal(got, err)
	}
	if _, err := a38Classify(mk("native_segwit", "nested_segwit")); err == nil {
		t.Fatal("없음")
	}
	if _, err := a38Classify(mk("native_segwit", "native_segwit", "nested_segwit", "legacy")); err == nil {
		t.Fatal("중복")
	}
}

func TestA38DiffAccounts(t *testing.T) {
	v := func(n int64) *int64 { return &n }
	a := []a38Acct{{ID: 1, Confirmed: v(5), Unconf: v(0), Total: v(5), KeepExt: v(9), KeepInt: v(9), DescExt: "d0", DescInt: "d1"}}
	b := []a38Acct{a[0]}
	if bad := a38DiffAccounts(a, b); len(bad) != 0 {
		t.Fatal(bad)
	}
	b[0].Total = v(6)
	b[0].DescInt = "x"
	if bad := a38DiffAccounts(a, b); len(bad) != 2 {
		t.Fatal(bad)
	}
	if bad := a38DiffAccounts(a, []a38Acct{{ID: 2}}); len(bad) != 2 {
		t.Fatal(bad)
	}
}

func TestA38StartupMissing(t *testing.T) {
	runs := []a38Run{{ID: 5, Account: 1, Trigger: "startup"}, {ID: 9, Account: 1, Trigger: "startup"}, {ID: 10, Account: 2, Trigger: "manual"}, {ID: 11, Account: 3, Trigger: "startup"}}
	miss := a38StartupMissing(runs, []int64{1, 2, 3}, 8)
	if len(miss) != 1 || miss[0] != 2 {
		t.Fatal(miss)
	}
	if miss := a38StartupMissing(runs, []int64{1}, 9); len(miss) != 1 {
		t.Fatal(miss)
	}
}

func TestA38ValidateAccounts(t *testing.T) {
	v := func(n int64) *int64 { return &n }
	ok := a38Acct{ID: 1, Confirmed: v(0), Unconf: v(0), Total: v(0), KeepExt: v(9), KeepInt: v(9), DescExt: "d0", DescInt: "d1"}
	if bad := a38ValidateAccounts([]a38Acct{ok}); len(bad) != 0 {
		t.Fatal(bad)
	}
	x := ok
	x.Total, x.KeepInt, x.DescExt = nil, nil, ""
	bad := a38ValidateAccounts([]a38Acct{x})
	if len(bad) != 3 {
		t.Fatal(bad)
	}
}
