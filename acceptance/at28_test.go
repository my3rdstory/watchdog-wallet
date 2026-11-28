package main

import "testing"

func TestRequireCategoryAll(t *testing.T) {
	ok := []string{"/accounts/1/transactions?category=all&page=2", "/accounts/1/transactions?page=2&category=all"}
	bad := []string{"/accounts/1/transactions?page=2", "/accounts/1/transactions?category=incoming&page=2", "/accounts/1/transactions?category=all&category=all&page=2"}
	for _, p := range ok {
		if err := requireCategoryAll(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	for _, p := range bad {
		if err := requireCategoryAll(p); err == nil {
			t.Errorf("%s: 오류를 기대함", p)
		}
	}
}

func TestCollectTxRowsDup(t *testing.T) {
	row := `<tr data-txid="aa" data-net-sats="5" data-category="incoming" data-fee-sats="" data-fee-paid-by-sender="true">`
	if _, err := collectTxRows([]string{row, row}); err == nil {
		t.Error("중복 행을 잡지 못했다")
	}
	m, err := collectTxRows([]string{row})
	if err != nil || m["aa"].Net != 5 || m["aa"].PaidBy != "true" {
		t.Errorf("%v %v", m, err)
	}
}

func apiOf(net, sent int64, cat string) apiTx {
	t := apiTx{Category: cat}
	t.NetSats = optInt{Set: true, V: net}
	t.SentSats = optInt{Set: true, V: sent}
	return t
}

func TestCompareTxRows(t *testing.T) {
	api := map[string]apiTx{"aa": apiOf(5, 0, "incoming"), "bb": apiOf(-3, 10, "outgoing")}
	rows := map[string]txRow{"aa": {Txid: "aa", Net: 5, Category: "incoming"}, "bb": {Txid: "bb", Net: -3, Category: "outgoing"}}
	if bad := compareTxRows(rows, api); len(bad) != 0 {
		t.Errorf("%v", bad)
	}
	rows["bb"] = txRow{Txid: "bb", Net: -4, Category: "incoming"}
	if bad := compareTxRows(rows, api); len(bad) < 2 {
		t.Errorf("어긋남을 못 잡았다: %v", bad)
	}
	delete(rows, "aa")
	if bad := compareTxRows(rows, api); len(bad) == 0 {
		t.Error("집합 차이를 못 잡았다")
	}
}

func TestJudgeTxFeeRow(t *testing.T) {
	if err := judgeTxFeeRow(txRow{PaidBy: "true", FeeSats: "282"}, 282); err != nil {
		t.Error(err)
	}
	for _, r := range []txRow{{PaidBy: "false", FeeSats: "282"}, {PaidBy: "true", FeeSats: "283"}, {PaidBy: "true", FeeSats: ""}} {
		if err := judgeTxFeeRow(r, 282); err == nil {
			t.Errorf("%+v: 오류를 기대함", r)
		}
	}
}

func TestJudgeFeeSats(t *testing.T) {
	ok := apiTx{FeeSats: optInt{Set: true, V: 10}}
	if err := judgeFeeSats(ok, 10); err != nil {
		t.Error(err)
	}
	if judgeFeeSats(ok, 11) == nil || judgeFeeSats(apiTx{FeeSats: optInt{Set: true, Null: true}}, 10) == nil || judgeFeeSats(apiTx{}, 10) == nil {
		t.Error("오류를 기대함")
	}
}
