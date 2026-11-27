package main

import "testing"

func TestCheckCover(t *testing.T) {
	cases := []struct {
		name  string
		spans []span
		end   int64
		ok    bool
	}{
		{"정상 한 항목", []span{{0, 250}}, 250, true},
		{"정상 여러 항목(순서 뒤섞임)", []span{{100, 199}, {0, 99}, {200, 250}}, 250, true},
		{"빈틈", []span{{0, 99}, {101, 250}}, 250, false},
		{"겹침", []span{{0, 100}, {100, 250}}, 250, false},
		{"같은 구간 두 번", []span{{0, 250}, {0, 250}}, 250, false},
		{"끝 높이 부족", []span{{0, 99}, {100, 200}}, 250, false},
		{"끝 높이 넘침", []span{{0, 300}}, 250, false},
		{"0에서 시작하지 않음", []span{{1, 250}}, 250, false},
		{"항목 없음", nil, 250, false},
		{"from이 to보다 큼", []span{{0, 10}, {20, 11}}, 20, false},
	}
	for _, c := range cases {
		err := checkCover(c.spans, c.end)
		if (err == nil) != c.ok {
			t.Errorf("%s: 오류 %v, 통과 %v를 기대함", c.name, err, c.ok)
		}
	}
}

func TestScanSpansAndFirstOK(t *testing.T) {
	runs := []runInfo{
		{ID: 1, Result: "error", Passes: []passItem{{Kind: "scan", FromHeight: optInt{Set: true, V: 0}, ToHeight: optInt{Set: true, V: 9}}}},
		{ID: 2, Result: "ok", Passes: []passItem{
			{Kind: "backfill", FromHeight: optInt{Set: true, V: 0}, ToHeight: optInt{Set: true, V: 99}},
			{Kind: "scan", FromHeight: optInt{Set: true, V: 10}, ToHeight: optInt{Set: true, V: 20}}}},
		{ID: 3, Result: "ok"},
	}
	upto, ok := untilFirstOK(runs)
	if !ok || len(upto) != 2 {
		t.Fatalf("첫 ok까지 %d개, 2개를 기대함", len(upto))
	}
	sp, err := scanSpans(upto)
	if err != nil || len(sp) != 2 || checkCover(sp, 20) != nil {
		t.Fatalf("scan 합치기 실패: %v %v", sp, err)
	}
	if _, ok := untilFirstOK(runs[:1]); ok {
		t.Fatal("ok 실행이 없는데 ok를 돌려줌")
	}
	bad := []runInfo{{ID: 9, Passes: []passItem{{Kind: "mempool"}}}}
	if _, err := scanSpans(bad); err == nil {
		t.Fatal("알 수 없는 kind를 받아들임")
	}
}

func TestHasBackfillFrom(t *testing.T) {
	mk := func(kind, ext string) passItem { return passItem{Kind: kind, External: []byte(ext)} }
	if !hasBackfillFrom([]passItem{mk("scan", "null"), mk("backfill", "[1000,1995]")}, 1000) {
		t.Error("정상 경우를 못 찾음")
	}
	for _, p := range []passItem{mk("scan", "[1000,1995]"), mk("backfill", "null"), mk("backfill", `["1000","1995"]`), mk("backfill", "[1000]"), mk("backfill", "[999,1995]"), mk("backfill", "")} {
		if hasBackfillFrom([]passItem{p}, 1000) {
			t.Errorf("잘못된 항목을 받아들임: %s %s", p.Kind, p.External)
		}
	}
}
