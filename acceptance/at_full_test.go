package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func atFullKeyed(t *testing.T, js string, keyOf func(map[string]any) (string, error)) aFullKeyed {
	t.Helper()
	var list []map[string]any
	dec := json.NewDecoder(strings.NewReader(js))
	dec.UseNumber()
	if err := dec.Decode(&list); err != nil {
		t.Fatal(err)
	}
	k, err := aFullBuildKeyed(list, keyOf)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestFullDiffKeyedOrderAndFields(t *testing.T) {
	a := atFullKeyed(t, `[{"txid":"aa","confirmations":3,"net_sats":5},{"txid":"bb","confirmations":1,"net_sats":-2}]`, aFullTxKey)
	b := atFullKeyed(t, `[{"net_sats":-2,"txid":"bb","confirmations":1},{"txid":"aa","net_sats":5,"confirmations":3}]`, aFullTxKey)
	if bad := aFullDiffKeyed("x", a, b); len(bad) != 0 {
		t.Fatal(bad)
	}
	c := atFullKeyed(t, `[{"txid":"aa","confirmations":4,"net_sats":5},{"txid":"cc","confirmations":1,"net_sats":-2}]`, aFullTxKey)
	bad := aFullDiffKeyed("x", a, c)
	if len(bad) != 3 {
		t.Fatal(bad)
	}
	if !strings.Contains(strings.Join(bad, ";"), "aa(confirmations)") {
		t.Fatal(bad)
	}
	// 한쪽에만 있는 필드
	d := atFullKeyed(t, `[{"txid":"aa","confirmations":3,"net_sats":5,"extra":null},{"txid":"bb","confirmations":1,"net_sats":-2}]`, aFullTxKey)
	if bad := aFullDiffKeyed("x", a, d); len(bad) != 1 || !strings.Contains(bad[0], "aa(extra)") {
		t.Fatal(bad)
	}
}

func TestFullUtxoKey(t *testing.T) {
	k := atFullKeyed(t, `[{"txid":"aa","vout":0},{"txid":"aa","vout":1}]`, aFullUtxoKey)
	if len(k) != 2 {
		t.Fatal(k)
	}
	var list []map[string]any
	_ = json.Unmarshal([]byte(`[{"txid":"aa","vout":0},{"txid":"aa","vout":0}]`), &list)
	dec := json.NewDecoder(strings.NewReader(`[{"txid":"aa","vout":0},{"txid":"aa","vout":0}]`))
	dec.UseNumber()
	list = nil
	_ = dec.Decode(&list)
	if _, err := aFullBuildKeyed(list, aFullUtxoKey); err == nil {
		t.Fatal("열쇠 겹침은 오류여야 한다")
	}
}

func TestFullAddrEnd(t *testing.T) {
	v := func(n int64) *int64 { return &n }
	for _, c := range []struct {
		in   *int64
		want int
		err  bool
	}{{v(9), 9, false}, {v(19), 19, false}, {v(1510), 19, false}, {v(0), 0, false}, {v(-1), 0, true}, {nil, 0, true}} {
		got, err := aFullAddrEnd(c.in)
		if (err != nil) != c.err || got != c.want {
			t.Fatal(c, got, err)
		}
	}
}

func TestFullCheckAddrs(t *testing.T) {
	want := []string{"a", "b", "c"}
	if bad := aFullCheckAddrs(want, map[int64]string{0: "a", 1: "b", 2: "c", 3: "z"}); len(bad) != 0 {
		t.Fatal(bad)
	}
	bad := aFullCheckAddrs(want, map[int64]string{0: "a", 2: "x"})
	if len(bad) != 2 {
		t.Fatal(bad)
	}
}

func TestFullJudgeDrafts(t *testing.T) {
	if bad := aFullJudgeDrafts([]byte(`{"drafts":[]}`)); len(bad) != 0 {
		t.Fatal(bad)
	}
	if bad := aFullJudgeDrafts([]byte(`{"drafts":[{"id":3,"kind":"send","status":"broadcast"},{"id":2,"kind":"split","status":"discarded"}]}`)); len(bad) != 0 {
		t.Fatal(bad)
	}
	bad := aFullJudgeDrafts([]byte(`{"drafts":[{"id":3,"kind":"merge","status":"signed"},{"id":2,"kind":"send","status":"draft"}]}`))
	if len(bad) != 2 || !strings.Contains(bad[0], "id=3 kind=merge status=signed") {
		t.Fatal(bad)
	}
	for _, s := range []string{`{}`, `{"drafts":null}`, `{"drafts":{}}`, `[]`, `{"drafts":[{"id":1,"kind":"send"}]}`, `nope`} {
		if bad := aFullJudgeDrafts([]byte(s)); len(bad) == 0 {
			t.Fatal(s)
		}
	}
}

func TestFullClassify(t *testing.T) {
	mk := func(types ...string) []aFullAcct {
		var l []aFullAcct
		for i, ty := range types {
			l = append(l, aFullAcct{ID: int64(i + 1), ScriptType: ty})
		}
		return l
	}
	got, err := aFullClassify(mk("legacy", "native_segwit", "nested_segwit"))
	if err != nil || got[A1].ID != 2 || got[A2].ID != 3 || got[A3].ID != 1 {
		t.Fatal(got, err)
	}
	if _, err := aFullClassify(mk("native_segwit", "nested_segwit")); err == nil {
		t.Fatal("없음")
	}
	if _, err := aFullClassify(mk("native_segwit", "native_segwit", "nested_segwit", "legacy")); err == nil {
		t.Fatal("중복")
	}
}

func TestFullDiffAccounts(t *testing.T) {
	v := func(n int64) *int64 { return &n }
	a := []aFullAcct{{ID: 1, Confirmed: v(5), Unconf: v(0), Total: v(5), KeepExt: v(9), KeepInt: v(9), DescExt: "d0", DescInt: "d1"}}
	b := []aFullAcct{a[0]}
	if bad := aFullDiffAccounts(a, b); len(bad) != 0 {
		t.Fatal(bad)
	}
	b[0].Total = v(6)
	b[0].DescInt = "x"
	if bad := aFullDiffAccounts(a, b); len(bad) != 2 {
		t.Fatal(bad)
	}
	if bad := aFullDiffAccounts(a, []aFullAcct{{ID: 2}}); len(bad) != 2 {
		t.Fatal(bad)
	}
}

func TestFullStartupMissing(t *testing.T) {
	runs := []aFullRun{{ID: 5, Account: 1, Trigger: "startup"}, {ID: 9, Account: 1, Trigger: "startup"}, {ID: 10, Account: 2, Trigger: "manual"}, {ID: 11, Account: 3, Trigger: "startup"}}
	miss := aFullStartupMissing(runs, []int64{1, 2, 3}, 8)
	if len(miss) != 1 || miss[0] != 2 {
		t.Fatal(miss)
	}
	if miss := aFullStartupMissing(runs, []int64{1}, 9); len(miss) != 1 {
		t.Fatal(miss)
	}
}

func TestFullValidateAccounts(t *testing.T) {
	v := func(n int64) *int64 { return &n }
	ok := aFullAcct{ID: 1, Confirmed: v(0), Unconf: v(0), Total: v(0), KeepExt: v(9), KeepInt: v(9), DescExt: "d0", DescInt: "d1"}
	if bad := aFullValidateAccounts([]aFullAcct{ok}); len(bad) != 0 {
		t.Fatal(bad)
	}
	x := ok
	x.Total, x.KeepInt, x.DescExt = nil, nil, ""
	bad := aFullValidateAccounts([]aFullAcct{x})
	if len(bad) != 3 {
		t.Fatal(bad)
	}
}
