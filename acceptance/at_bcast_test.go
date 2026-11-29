package main

import "testing"

func TestBcastFormErrorText(t *testing.T) {
	doc := `<div id="form-error" role="alert">mempool: a &amp; b &lt;x&gt;</div>`
	s, ok := atBcastFormErrorText(doc)
	if !ok || s != "mempool: a & b <x>" {
		t.Fatalf("%q %v", s, ok)
	}
	if _, ok := atBcastFormErrorText(`<div id="form-error">x</div>`); ok {
		t.Fatal("role 없음")
	}
	if _, ok := atBcastFormErrorText(`<p>x</p>`); ok {
		t.Fatal("없음")
	}
}

func TestBcastParseTMA(t *testing.T) {
	r, err := atBcastParseTMA(`[{"txid":"aa","allowed":false,"reject-reason":"txn-mempool-conflict"}]`)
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
		if _, err := atBcastParseTMA(bad); err == nil {
			t.Fatalf("통과하면 안 된다: %s", bad)
		}
	}
}

func TestBcastHasReceive(t *testing.T) {
	out := `{"details":[{"category":"send","amount":-0.01000000},{"category":"receive","amount":0.01000000}]}`
	if ok, err := atBcastHasReceive(out, 1000000); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, _ := atBcastHasReceive(out, 999999); ok {
		t.Fatal("금액이 다르다")
	}
	if ok, _ := atBcastHasReceive(`{"details":[{"category":"send","amount":-0.01}]}`, 1000000); ok {
		t.Fatal("receive 없음")
	}
}

func TestBcastRecipientSats(t *testing.T) {
	d := &atDraftDraft{Outputs: []atDraftDraftOut{{Role: "change", Value: 5}, {Role: "recipient", Value: 7}}}
	if v, err := atBcastRecipientSats(d); err != nil || v != 7 {
		t.Fatal(v, err)
	}
	if _, err := atBcastRecipientSats(&atDraftDraft{}); err == nil {
		t.Fatal("없음")
	}
}
