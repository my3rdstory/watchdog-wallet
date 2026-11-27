package corerpc

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// syncServer는 받은 요청 본문을 body에 담고 resp를 돌려준다.
func syncServer(t *testing.T, resp *string, body *map[string]any) *Client {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		*body = nil
		_ = json.Unmarshal(b, body)
		w.Write([]byte(*resp))
	}, "u", "p")
	return c
}

func rawParams(t *testing.T, body map[string]any) string {
	t.Helper()
	b, _ := json.Marshal(body["params"])
	return string(b)
}

func TestSimpleSyncCalls(t *testing.T) {
	var resp string
	var body map[string]any
	c := syncServer(t, &resp, &body)
	ctx := context.Background()

	resp = `{"result":812345,"error":null,"id":1}`
	n, err := c.GetBlockCount(ctx)
	if err != nil || n != 812345 {
		t.Fatalf("%d %v", n, err)
	}
	resp = `{"result":"00ab","error":null,"id":1}`
	h, err := c.GetBlockHash(ctx, 7)
	if err != nil || h != "00ab" || rawParams(t, body) != `[7]` || body["method"] != "getblockhash" {
		t.Fatalf("%q %v %v", h, err, body)
	}
	resp = `{"result":{"hash":"00ab","height":7,"time":1700000000,"confirmations":3,"x":1},"error":null,"id":1}`
	bh, err := c.GetBlockHeader(ctx, "00ab")
	if err != nil || bh.Hash != "00ab" || bh.Height != 7 || bh.Time != 1700000000 || bh.Confirmations != 3 {
		t.Fatalf("%+v %v", bh, err)
	}
	if rawParams(t, body) != `["00ab",true]` {
		t.Fatalf("params %s", rawParams(t, body))
	}
}

func TestScanBlocksStart(t *testing.T) {
	var resp string
	var body map[string]any
	c := syncServer(t, &resp, &body)
	ctx := context.Background()
	objs := []ScanObject{{Desc: "wpkh(x/0/*)#abc", Range: [2]int{0, 999}}, {Desc: "wpkh(x/1/*)#def", Range: [2]int{0, 999}}}

	resp = `{"result":{"from_height":1,"to_height":10,"relevant_blocks":["aa","bb"],"completed":true},"error":null,"id":1}`
	r, err := c.ScanBlocksStart(ctx, objs, 1, 10)
	if err != nil || !r.Completed || r.FromHeight != 1 || r.ToHeight != 10 || len(r.RelevantBlocks) != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	want := `["start",[{"desc":"wpkh(x/0/*)#abc","range":[0,999]},{"desc":"wpkh(x/1/*)#def","range":[0,999]}],1,10]`
	if rawParams(t, body) != want || body["method"] != "scanblocks" {
		t.Fatalf("params %s", rawParams(t, body))
	}

	resp = `{"result":{"from_height":1,"to_height":10,"relevant_blocks":null},"error":null,"id":1}`
	r, err = c.ScanBlocksStart(ctx, objs, 1, 10)
	if err != nil || r.Completed || r.RelevantBlocks == nil || len(r.RelevantBlocks) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestScanBlocksAbort(t *testing.T) {
	var resp string
	var body map[string]any
	c := syncServer(t, &resp, &body)
	resp = `{"result":true,"error":null,"id":1}`
	ok, err := c.ScanBlocksAbort(context.Background())
	if err != nil || !ok || body["method"] != "scanblocks" || rawParams(t, body) != `["abort"]` {
		t.Fatalf("%v %v %s", ok, err, rawParams(t, body))
	}
	resp = `{"result":false,"error":null,"id":1}`
	if ok, err := c.ScanBlocksAbort(context.Background()); err != nil || ok {
		t.Fatalf("%v %v", ok, err)
	}
}

func TestGetDescriptorActivity(t *testing.T) {
	var resp string
	var body map[string]any
	c := syncServer(t, &resp, &body)
	ctx := context.Background()
	objs := []ScanObject{{Desc: "d", Range: [2]int{0, 9}}}

	resp = `{"result":{"activity":[
	 {"type":"receive","amount":0.00100000,"blockhash":"bb","height":105,"txid":"t1","vout":2,"output_spk":{"address":"bcrt1qa","hex":"00"}},
	 {"type":"spend","amount":1.5,"blockhash":"cc","height":106,"prevout_txid":"t1","prevout_vout":2,"spend_txid":"t2","spend_vin":1,"prevout_spk":{"address":"bcrt1qa"}},
	 {"type":"receive","amount":0.00000001,"txid":"t3","vout":0,"output_spk":{"address":"bcrt1qb"}}
	]},"error":null,"id":1}`
	evs, err := c.GetDescriptorActivity(ctx, nil, objs, true)
	if err != nil || len(evs) != 3 {
		t.Fatalf("%+v %v", evs, err)
	}
	if rawParams(t, body) != `[[],[{"desc":"d","range":[0,9]}],true]` || body["method"] != "getdescriptoractivity" {
		t.Fatalf("params %s", rawParams(t, body))
	}
	r := evs[0]
	if r.Type != "receive" || r.AmountSats != 100000 || r.BlockHash != "bb" || r.Height == nil || *r.Height != 105 ||
		r.TxID != "t1" || r.Vout != 2 || r.Address != "bcrt1qa" {
		t.Fatalf("%+v", r)
	}
	s := evs[1]
	if s.Type != "spend" || s.AmountSats != 150000000 || *s.Height != 106 || s.PrevTxID != "t1" || s.PrevVout != 2 ||
		s.SpendTxID != "t2" || s.SpendVin != 1 || s.Address != "bcrt1qa" {
		t.Fatalf("%+v", s)
	}
	m := evs[2]
	if m.Height != nil || m.AmountSats != 1 || m.BlockHash != "" {
		t.Fatalf("%+v", m)
	}

	if _, err = c.GetDescriptorActivity(ctx, []string{"bb"}, objs, false); err == nil {
		t.Fatal("멤풀 이벤트가 섞이면 오류여야 한다")
	}
	if rawParams(t, body) != `[["bb"],[{"desc":"d","range":[0,9]}],false]` {
		t.Fatalf("params %s", rawParams(t, body))
	}
}

func TestGetDescriptorActivityBadEvents(t *testing.T) {
	var resp string
	var body map[string]any
	c := syncServer(t, &resp, &body)
	bad := []string{
		`{"type":"burn","amount":1,"txid":"t","vout":0,"output_spk":{"address":"a"}}`,
		`{"type":"receive","amount":0.123456789,"txid":"t","vout":0,"output_spk":{"address":"a"}}`,
		`{"type":"receive","txid":"t","vout":0,"output_spk":{"address":"a"}}`,
		`{"type":"receive","amount":1,"vout":0,"output_spk":{"address":"a"}}`,
		`{"type":"receive","amount":1,"txid":"t","vout":0,"output_spk":{}}`,
		`{"type":"spend","amount":1,"prevout_txid":"t","prevout_vout":0,"spend_vin":0,"prevout_spk":{"address":"a"}}`,
		`{"type":"spend","amount":1,"prevout_txid":"t","prevout_vout":0,"spend_txid":"s","spend_vin":0}`,
		`{"type":"receive","amount":-0.001,"blockhash":"bb","height":5,"txid":"t","vout":0,"output_spk":{"address":"a"}}`,
		`{"type":"receive","amount":1,"blockhash":"bb","height":5,"txid":"t","vout":-1,"output_spk":{"address":"a"}}`,
		`{"type":"spend","amount":1,"blockhash":"bb","height":5,"prevout_txid":"t","prevout_vout":-1,"spend_txid":"s","spend_vin":0,"prevout_spk":{"address":"a"}}`,
		`{"type":"spend","amount":1,"blockhash":"bb","height":5,"prevout_txid":"t","prevout_vout":0,"spend_txid":"s","spend_vin":-2,"prevout_spk":{"address":"a"}}`,
		`{"type":"receive","amount":1,"height":5,"txid":"t","vout":0,"output_spk":{"address":"a"}}`,
		`{"type":"receive","amount":1,"blockhash":"bb","txid":"t","vout":0,"output_spk":{"address":"a"}}`,
		`{"type":"receive","amount":1,"blockhash":"bb","height":-1,"txid":"t","vout":0,"output_spk":{"address":"a"}}`,
	}
	for _, ev := range bad {
		resp = `{"result":{"activity":[` + ev + `]},"error":null,"id":1}`
		_, err := c.GetDescriptorActivity(context.Background(), nil, nil, false)
		if err == nil || asErr(t, err).Kind != KindBadResponse {
			t.Fatalf("%s: %v", ev, err)
		}
	}
}

func TestSyncRPCErrorPreserved(t *testing.T) {
	var resp string
	var body map[string]any
	c := syncServer(t, &resp, &body)
	resp = `{"result":null,"error":{"code":-8,"message":"Block is not in main chain"},"id":1}`
	_, err := c.GetDescriptorActivity(context.Background(), []string{"aa"}, nil, false)
	e := asErr(t, err)
	if e.Kind != KindRPC || e.Code != -8 || !strings.Contains(e.Message, "not in main chain") {
		t.Fatalf("%+v", e)
	}
	_, err = c.ScanBlocksStart(context.Background(), nil, 1, 2)
	if e := asErr(t, err); e.Code != -8 {
		t.Fatalf("%+v", e)
	}
}

func TestConfirmedOnlyRejectsMempoolEvent(t *testing.T) {
	var resp string
	var body map[string]any
	c := syncServer(t, &resp, &body)
	resp = `{"result":{"activity":[{"type":"receive","amount":1,"txid":"t","vout":0,"output_spk":{"address":"a"}}]},"error":null,"id":1}`
	_, err := c.GetDescriptorActivity(context.Background(), nil, nil, false)
	if err == nil || asErr(t, err).Kind != KindBadResponse {
		t.Fatalf("%v", err)
	}
	evs, err := c.GetDescriptorActivity(context.Background(), nil, nil, true)
	if err != nil || len(evs) != 1 || evs[0].Height != nil {
		t.Fatalf("%+v %v", evs, err)
	}
}
