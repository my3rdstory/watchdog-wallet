package corerpc

import (
	"context"
	"errors"
	"testing"
)

func TestGetRawTransactionFee(t *testing.T) {
	var resp string
	var body map[string]any
	c := syncServer(t, &resp, &body)
	ctx := context.Background()

	resp = `{"result":{"txid":"aa","fee":0.00000141,"vin":[]},"error":null,"id":1}`
	sats, found, err := c.GetRawTransactionFee(ctx, "aa", "bb")
	if err != nil || !found || sats != 141 {
		t.Fatalf("%d %v %v", sats, found, err)
	}
	if body["method"] != "getrawtransaction" || rawParams(t, body) != `["aa",2,"bb"]` {
		t.Fatalf("호출 %v %s", body["method"], rawParams(t, body))
	}

	// 채굴 보상 거래는 fee가 없다. 오류가 아니다.
	resp = `{"result":{"txid":"aa","vin":[{"coinbase":"03"}]},"error":null,"id":1}`
	sats, found, err = c.GetRawTransactionFee(ctx, "aa", "bb")
	if err != nil || found || sats != 0 {
		t.Fatalf("fee 없음 %d %v %v", sats, found, err)
	}

	// 0.1 같은 float로 틀어지기 쉬운 값과 소수 8자리 초과.
	resp = `{"result":{"fee":0.29999999},"error":null,"id":1}`
	if sats, found, err = c.GetRawTransactionFee(ctx, "aa", "bb"); err != nil || !found || sats != 29999999 {
		t.Fatalf("%d %v %v", sats, found, err)
	}
	resp = `{"result":{"fee":0.123456789},"error":null,"id":1}`
	if _, _, err = c.GetRawTransactionFee(ctx, "aa", "bb"); err == nil {
		t.Fatal("소수점 아래 9자리는 오류여야 한다")
	}

	resp = `{"result":null,"error":{"code":-5,"message":"No such transaction"},"id":1}`
	_, _, err = c.GetRawTransactionFee(ctx, "aa", "bb")
	var ce *Error
	if !errors.As(err, &ce) || ce.Kind != KindRPC || ce.Code != -5 {
		t.Fatalf("RPC 오류 %v", err)
	}
}

func TestGetMempoolEntryFee(t *testing.T) {
	var resp string
	var body map[string]any
	c := syncServer(t, &resp, &body)
	ctx := context.Background()

	resp = `{"result":{"vsize":141,"fees":{"base":0.00000141,"modified":0.00000141}},"error":null,"id":1}`
	sats, err := c.GetMempoolEntryFee(ctx, "aa")
	if err != nil || sats != 141 {
		t.Fatalf("%d %v", sats, err)
	}
	if body["method"] != "getmempoolentry" || rawParams(t, body) != `["aa"]` {
		t.Fatalf("호출 %v %s", body["method"], rawParams(t, body))
	}

	resp = `{"result":{"vsize":141},"error":null,"id":1}`
	if _, err = c.GetMempoolEntryFee(ctx, "aa"); err == nil {
		t.Fatal("fees.base가 없으면 오류여야 한다")
	}
	resp = `{"result":null,"error":{"code":-5,"message":"Transaction not in mempool"},"id":1}`
	if _, err = c.GetMempoolEntryFee(ctx, "aa"); err == nil {
		t.Fatal("RPC 오류가 와야 한다")
	}
}
