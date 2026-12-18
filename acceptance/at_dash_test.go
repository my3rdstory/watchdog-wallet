package main

import (
	"reflect"
	"testing"
	"time"
)

func h(n int64) *int64 { return &n }

func TestSortDashTx(t *testing.T) {
	in := []dashTx{
		{1, "bb", h(10), ""},
		{2, "aa", h(10), ""},
		{1, "cc", h(12), ""},
		{3, "zz", nil, ""},
		{2, "dd", nil, ""},
		{2, "aa", h(10), ""},
		{1, "aa", h(10), ""},
		{1, "ee", h(3), ""},
	}
	got := sortDashTx(in)
	want := []dashTx{
		{2, "dd", nil, ""},
		{3, "zz", nil, ""},
		{1, "cc", h(12), ""},
		{1, "aa", h(10), ""},
		{2, "aa", h(10), ""},
		{2, "aa", h(10), ""},
		{1, "bb", h(10), ""},
		{1, "ee", h(3), ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("정렬 결과가 다르다: %+v", got)
	}
	if in[0].Txid != "bb" {
		t.Fatal("입력을 바꾸면 안 된다")
	}
}

func TestSortDashTxByTime(t *testing.T) {
	got := sortDashTx([]dashTx{
		{1, "aa", h(10), "2026-01-01T00:00:00Z"},
		{1, "bb", nil, "2025-12-31T00:00:00Z"},
		{2, "cc", h(9), "2026-01-02T00:00:00Z"},
	})
	if got[0].Txid != "cc" || got[1].Txid != "aa" || got[2].Txid != "bb" {
		t.Fatalf("거래 시각이 늦은 순이어야 한다(오래 걸린 미확인 거래도 시각대로): %+v", got)
	}
}

func TestSortDashTxSameTxidTwoAccounts(t *testing.T) {
	got := sortDashTx([]dashTx{{2, "aa", h(5), ""}, {1, "aa", h(5), ""}})
	if len(got) != 2 || got[0].Account != 1 || got[1].Account != 2 {
		t.Fatalf("두 줄이 계정 ID 순으로 남아야 한다: %+v", got)
	}
}

func TestSortDashTxUnconfirmedSameTxid(t *testing.T) {
	got := sortDashTx([]dashTx{{3, "aa", nil, ""}, {1, "ab", nil, ""}, {2, "aa", nil, ""}})
	if got[0].Account != 2 || got[1].Account != 3 || got[2].Txid != "ab" {
		t.Fatalf("미확인끼리도 거래 ID, 계정 ID 순: %+v", got)
	}
}

func TestStartTagsWithAttr(t *testing.T) {
	doc := `<div data-sync-running="" class="x"><li data-txid="a1" data-net-sats="5"></li>` +
		`<li class="r" data-txid="b2"><span data-txid="c3"></span></li><p data-other="1"></p></div>`
	got := startTagsWithAttr(doc, "data-txid")
	if len(got) != 3 || got[0]["data-txid"] != "a1" || got[1]["data-txid"] != "b2" || got[2]["data-txid"] != "c3" {
		t.Fatalf("문서 순서로 셋: %+v", got)
	}
	if got[0]["data-net-sats"] != "5" || got[1]["class"] != "r" {
		t.Fatalf("한 태그의 다른 속성도 있어야 한다: %+v", got)
	}
	run := startTagsWithAttr(doc, "data-sync-running")
	if len(run) != 1 || run[0]["data-sync-running"] != "" {
		t.Fatalf("빈 값 속성도 있는 것: %+v", run)
	}
	if len(startTagsWithAttr(doc, "data-none")) != 0 {
		t.Fatal("없는 속성은 빈 목록")
	}
}

func TestRemainingWait(t *testing.T) {
	now := time.Unix(1000, 0)
	if remainingWait(time.Time{}, now) != 0 {
		t.Fatal("블록을 만들지 않았으면 기다리지 않는다")
	}
	if d := remainingWait(now.Add(-4*time.Second), now); d != 12*time.Second {
		t.Fatalf("12초여야 한다: %v", d)
	}
	if remainingWait(now.Add(-16*time.Second), now) != 0 || remainingWait(now.Add(-30*time.Second), now) != 0 {
		t.Fatal("16초가 지났으면 0")
	}
	if d := remainingWait(now, now); d != 16*time.Second {
		t.Fatalf("방금이면 16초: %v", d)
	}
}
