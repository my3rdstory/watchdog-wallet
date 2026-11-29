package store

import (
	"context"
	"testing"
)

func TestFeeTargetsAndSetters(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	seedP(t, s, id, run) // tx1 확정(h10)
	if err := ApplyMempool(ctx, s.DB(), mp(id, run, []ReceiveEvent{{"m1", 0, 3000, "i-0", 1, 0, 0, ""}}, nil)); err != nil {
		t.Fatal(err)
	}
	conf, err := ConfirmedFeeTargets(ctx, s.DB(), id)
	if err != nil || len(conf) != 1 || conf[0] != (FeeTx{"tx1", "h10"}) {
		t.Fatalf("확정 대상 %v %v", conf, err)
	}
	un, err := UnconfirmedFeeTargets(ctx, s.DB(), id)
	if err != nil || len(un) != 1 || un[0] != "m1" {
		t.Fatalf("미확인 대상 %v %v", un, err)
	}
	// 미확인 행은 fee_attempts를 늘리지 않는다.
	if err := BumpFeeAttempts(ctx, s.DB(), id, "m1"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT fee_attempts FROM transactions WHERE txid='m1'`); n != 0 {
		t.Fatalf("미확인 attempts %d", n)
	}
	for i := 0; i < 4; i++ {
		if err := BumpFeeAttempts(ctx, s.DB(), id, "tx1"); err != nil {
			t.Fatal(err)
		}
	}
	if conf, _ = ConfirmedFeeTargets(ctx, s.DB(), id); len(conf) != 0 {
		t.Fatalf("세 번 실패한 거래가 대상이다: %v", conf)
	}
	// 이미 채운 값은 덮지 않는다.
	if err := SetFee(ctx, s.DB(), id, "m1", 500); err != nil {
		t.Fatal(err)
	}
	if err := SetFee(ctx, s.DB(), id, "m1", 900); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT fee_sats FROM transactions WHERE txid='m1'`); n != 500 {
		t.Fatalf("fee_sats %d", n)
	}
	if un, _ = UnconfirmedFeeTargets(ctx, s.DB(), id); len(un) != 0 {
		t.Fatalf("채운 거래가 대상이다: %v", un)
	}
}

// 멤풀에서 채운 수수료는 ApplyMempool 재반영 뒤에도, 블록에 들어가 묶음 저장으로 확정된 뒤에도 남는다(PRD 4.3절, 6.6.2절).
func TestMempoolFeeSurvivesReapplyAndConfirm(t *testing.T) {
	s, id, run := syncFixture(t)
	ctx := context.Background()
	seedP(t, s, id, run)
	recv := []ReceiveEvent{{"m1", 0, 3000, "i-0", 1, 0, 0, ""}}
	if err := ApplyMempool(ctx, s.DB(), mp(id, run, recv, nil)); err != nil {
		t.Fatal(err)
	}
	if err := SetFee(ctx, s.DB(), id, "m1", 141); err != nil {
		t.Fatal(err)
	}
	if err := ApplyMempool(ctx, s.DB(), mp(id, run, recv, nil)); err != nil {
		t.Fatal(err)
	}
	if r := txMap(t, s, id)["m1"]; r.FeeSats == nil || *r.FeeSats != 141 {
		t.Fatalf("재반영 뒤 %+v", r)
	}
	if err := ApplyBatch(ctx, s.DB(), BatchResult{AccountID: id, RunID: run,
		Receives:   []ReceiveEvent{{"m1", 0, 3000, "i-0", 1, 0, 11, "h11"}},
		BlockTimes: map[string]int64{"h11": 200}, KeepEnd: keep9, WindowEnd: bigWin,
		SetCursor: true, CursorHeight: 11, CursorHash: "h11"}); err != nil {
		t.Fatal(err)
	}
	r := txMap(t, s, id)["m1"]
	if r.BlockHeight == nil || *r.BlockHeight != 11 || r.FeeSats == nil || *r.FeeSats != 141 {
		t.Fatalf("확정 뒤 %+v", r)
	}
	if n := count(t, s, `SELECT count(*) FROM transactions WHERE txid='m1'`); n != 1 {
		t.Fatalf("행 %d", n)
	}
	if conf, _ := ConfirmedFeeTargets(ctx, s.DB(), id); len(conf) != 1 || conf[0].TxID != "tx1" {
		t.Fatalf("채운 m1이 대상이다: %v", conf)
	}
}
