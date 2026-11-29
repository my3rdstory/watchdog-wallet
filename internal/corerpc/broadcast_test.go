package corerpc

import (
	"context"
	"strings"
	"testing"
)

const txidFixture = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"

func TestTestMempoolAccept(t *testing.T) {
	var resp, raw string
	c := rawServer(t, &resp, &raw)
	resp = `{"result":[{"txid":"` + txidFixture + `","wtxid":"w","allowed":true,"vsize_bip141":141,"vsize":999,"fees":{"base":0.00000353,"effective-feerate":0.00002,"effective-includes":["w"]}}],"error":null,"id":1}`
	got, err := c.TestMempoolAccept(context.Background(), "0200aa")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Allowed || got.TxID != txidFixture || got.Vsize != 141 || got.FeeSats != 353 || got.RejectReason != "" {
		t.Fatalf("%+v", got)
	}
	if !strings.Contains(raw, `"method":"testmempoolaccept"`) || !strings.Contains(raw, `"params":[["0200aa"]]`) {
		t.Fatalf("본문 %s", raw)
	}

	resp = `{"result":[{"txid":"` + txidFixture + `","allowed":false,"reject-reason":"txn-already-in-mempool"}],"error":null,"id":1}`
	got, err = c.TestMempoolAccept(context.Background(), "0200aa")
	if err != nil || got.Allowed || got.RejectReason != "txn-already-in-mempool" || got.Vsize != 0 || got.FeeSats != 0 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestTestMempoolAcceptBad(t *testing.T) {
	var resp, raw string
	c := rawServer(t, &resp, &raw)
	for _, r := range []string{
		`{"result":[],"error":null,"id":1}`,
		`{"result":{"allowed":true},"error":null,"id":1}`,
		`{"result":[{"txid":"a"}],"error":null,"id":1}`,
		`{"result":[{"txid":"a","allowed":true}],"error":null,"id":1}`,
		`{"result":[{"txid":"a","allowed":true,"vsize_bip141":1.5,"fees":{"base":0.00000001}}],"error":null,"id":1}`,
		`{"result":[{"txid":"a","allowed":true,"vsize_bip141":1,"fees":{"base":"x"}}],"error":null,"id":1}`,
		`{"result":[{"txid":"a","allowed":true,"vsize":141,"fees":{"base":0.00000353}}],"error":null,"id":1}`,
	} {
		resp = r
		_, err := c.TestMempoolAccept(context.Background(), "0200aa")
		if e := asErr(t, err); e.Kind != KindBadResponse {
			t.Fatalf("%s: kind=%v", r, e.Kind)
		}
		if strings.Contains(err.Error(), "0200aa") {
			t.Fatal("오류 문구에 hex")
		}
	}
}

func TestSendRawTransaction(t *testing.T) {
	var resp, raw string
	c := rawServer(t, &resp, &raw)
	resp = `{"result":"` + txidFixture + `","error":null,"id":1}`
	got, err := c.SendRawTransaction(context.Background(), "0200aa")
	if err != nil || got != txidFixture {
		t.Fatalf("%q %v", got, err)
	}
	if !strings.Contains(raw, `"method":"sendrawtransaction"`) || !strings.Contains(raw, `"params":["0200aa"]`) {
		t.Fatalf("본문 %s", raw)
	}
	for _, r := range []string{
		`{"result":"abc","error":null,"id":1}`,
		`{"result":"` + strings.Repeat("g", 64) + `","error":null,"id":1}`,
		`{"result":5,"error":null,"id":1}`,
	} {
		resp = r
		if _, err := c.SendRawTransaction(context.Background(), "0200aa"); asErr(t, err).Kind != KindBadResponse {
			t.Fatalf("%s", r)
		}
	}
}

func TestBroadcastRPCErrors(t *testing.T) {
	var resp, raw string
	c := rawServer(t, &resp, &raw)
	resp = `{"result":null,"error":{"code":-26,"message":"bad-txns-inputs-missingorspent"},"id":1}`
	_, err := c.SendRawTransaction(context.Background(), "0200aa")
	if e := asErr(t, err); e.Kind != KindRPC || e.Code != -26 {
		t.Fatalf("%+v", e)
	}
	resp = `{"result":null,"error":{"code":-25,"message":"Input not found or already spent"},"id":1}`
	_, err = c.TestMempoolAccept(context.Background(), "0200aa")
	if e := asErr(t, err); e.Kind != KindRPC || e.Code != -25 {
		t.Fatalf("%+v", e)
	}
}
