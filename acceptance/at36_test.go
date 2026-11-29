package main

import "testing"

func TestAt36FormErrorText(t *testing.T) {
	doc := `<div id="form-error" role="alert">mempool: a &amp; b &lt;x&gt;</div>`
	s, ok := at36FormErrorText(doc)
	if !ok || s != "mempool: a & b <x>" {
		t.Fatalf("%q %v", s, ok)
	}
	if _, ok := at36FormErrorText(`<div id="form-error">x</div>`); ok {
		t.Fatal("role 없음")
	}
	if _, ok := at36FormErrorText(`<p>x</p>`); ok {
		t.Fatal("없음")
	}
}

func TestAt36ParseTMA(t *testing.T) {
	r, err := at36ParseTMA(`[{"txid":"aa","allowed":false,"reject-reason":"txn-mempool-conflict"}]`)
	if err != nil || r != "txn-mempool-conflict" {
		t.Fatal(r, err)
	}
	for _, bad := range []string{
		`[{"txid":"aa","allowed":true,"vsize":110}]`,
		`[{"txid":"aa","reject-reason":"x"}]`,
		`[{"txid":"aa","allowed":false}]`,
		`[{"allowed":false,"reject-reason":""}]`,
		`[]`, `x`,
	} {
		if _, err := at36ParseTMA(bad); err == nil {
			t.Fatalf("통과하면 안 된다: %s", bad)
		}
	}
}

func TestAt36HasReceive(t *testing.T) {
	out := `{"details":[{"category":"send","amount":-0.01000000},{"category":"receive","amount":0.01000000}]}`
	if ok, err := at36HasReceive(out, 1000000); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, _ := at36HasReceive(out, 999999); ok {
		t.Fatal("금액이 다르다")
	}
	if ok, _ := at36HasReceive(`{"details":[{"category":"send","amount":-0.01}]}`, 1000000); ok {
		t.Fatal("receive 없음")
	}
}

func TestAt36RecipientSats(t *testing.T) {
	d := &at33Draft{Outputs: []at33DraftOut{{Role: "change", Value: 5}, {Role: "recipient", Value: 7}}}
	if v, err := at36RecipientSats(d); err != nil || v != 7 {
		t.Fatal(v, err)
	}
	if _, err := at36RecipientSats(&at33Draft{}); err == nil {
		t.Fatal("없음")
	}
}
