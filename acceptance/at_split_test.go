package main

import (
	"encoding/json"
	"fmt"
	"testing"
)

func atSplitU(txid string, vout, val int64, br, idx int64, conf, locked, spent bool) atSplitUtxo {
	b, i := br, idx
	u := atSplitUtxo{Txid: txid, Vout: vout, Value: val, Branch: &b, Index: &i}
	u.BlockHeight = json.RawMessage("null")
	if conf {
		u.BlockHeight = json.RawMessage("100")
	}
	u.Locked = json.RawMessage("null")
	if locked {
		u.Locked = json.RawMessage("3")
	}
	u.SpentMem = json.RawMessage("null")
	if spent {
		u.SpentMem = json.RawMessage(`"aa"`)
	}
	return u
}

func TestSplitPickSplit(t *testing.T) {
	us := []atSplitUtxo{
		atSplitU("b", 0, 40_000_000, 0, 5, true, false, false),
		atSplitU("a", 0, 40_000_000, 0, 6, true, false, false),
		atSplitU("c", 0, 30_000_000, 0, 7, false, false, false), // 미확정
		atSplitU("d", 0, 30_000_000, 0, 8, true, true, false),   // 잠김
		atSplitU("e", 0, 30_000_000, 0, 9, true, false, true),   // 멤풀 지출
		atSplitU("f", 0, 29_999_999, 0, 9, true, false, false),  // 작다
		atSplitU("g", 0, 90_000_000, 0, 1, true, false, false),
	}
	u, ok := atSplitPickSplit(us, atSplitMinSplitValue)
	if !ok || u.Txid != "a" {
		t.Fatal(u, ok)
	}
	if _, ok := atSplitPickSplit(us[2:6], atSplitMinSplitValue); ok {
		t.Fatal("없어야 한다")
	}
}

func TestSplitPickMerge(t *testing.T) {
	us := []atSplitUtxo{
		atSplitU("a", 0, 1, 0, 0, true, false, false), // 입금 0번: 제외
		atSplitU("b", 0, 2, 0, 1, true, false, false), // 입금 1번: 제외
		atSplitU("c", 0, 3, 1, 4, true, false, false), // 잔돈: 제외
		atSplitU("d", 0, 500, 0, 3, true, false, false),
		atSplitU("e", 1, 400, 0, 4, true, false, false),
		atSplitU("e", 0, 400, 0, 5, true, false, false),
		atSplitU("f", 0, 100, 0, 6, false, false, false), // 미확정
		atSplitU("g", 0, 450, 0, 7, true, false, false),
	}
	got, ok := atSplitPickMerge(us, 3)
	if !ok || len(got) != 3 {
		t.Fatal(got, ok)
	}
	want := []string{"e:0", "e:1", "g:0"}
	for i, u := range got {
		if u.outpoint() != want[i] {
			t.Fatalf("%d: %s, %s를 기대함", i, u.outpoint(), want[i])
		}
	}
	if _, ok := atSplitPickMerge(us[:5], 3); ok {
		t.Fatal("후보가 둘뿐이다")
	}
}

func TestSplitMergeOutput(t *testing.T) {
	fee, out := atSplitMergeOutput(1000, 3, 2)
	if fee != 492 || out != 508 { // vsize = 11 + 204 + 31 = 246
		t.Fatal(fee, out)
	}
}

func TestSplitDerivIndex(t *testing.T) {
	ok := json.RawMessage(`[{"pubkey":"02","master_fingerprint":"aabbccdd","path":"m/49'/1'/0'/0/1501"}]`)
	// '는 h와 같다.
	if n, err := atSplitDerivIndex(ok, "aabbccdd", "m/49h/1h/0h/0/"); err != nil || n != 1501 {
		t.Fatal(n, err)
	}
	for name, raw := range map[string]string{
		"지문":      `[{"master_fingerprint":"00000000","path":"m/49h/1h/0h/0/1"}]`,
		"주소 체인 1": `[{"master_fingerprint":"aabbccdd","path":"m/49h/1h/0h/1/1"}]`,
		"계정":      `[{"master_fingerprint":"aabbccdd","path":"m/84h/1h/0h/0/1"}]`,
		"더 깊음":    `[{"master_fingerprint":"aabbccdd","path":"m/49h/1h/0h/0/1/2"}]`,
		"번호 없음":   `[{"master_fingerprint":"aabbccdd","path":"m/49h/1h/0h/0/"}]`,
		"빈 배열":    `[]`,
		"null":    `null`,
		"없음":      ``,
		"번호 다름":   `[{"master_fingerprint":"aabbccdd","path":"m/49h/1h/0h/0/1"},{"master_fingerprint":"aabbccdd","path":"m/49h/1h/0h/0/2"}]`,
	} {
		if _, err := atSplitDerivIndex(json.RawMessage(raw), "aabbccdd", "m/49h/1h/0h/0/"); err == nil {
			t.Fatalf("%s: 통과하면 안 된다", name)
		}
	}
}

// atSplitFakeSplit은 출력 n개짜리 decodepsbt 결과를 만든다. 번호는 first부터 1씩 늘고 금액은 vals다.
func atSplitFakeSplit(txid string, vals []string, first int64) *atPsbtDec {
	d := &atPsbtDec{}
	d.Tx.Vin = []atPsbtDecVin{{Txid: txid, Vout: 0}}
	for i, v := range vals {
		n := first + int64(i)
		d.Tx.Vout = append(d.Tx.Vout, atPsbtDecVout{Value: json.Number(v), N: int64(i), SPK: struct {
			Address string `json:"address"`
		}{Address: fmt.Sprintf("addr%d", n)}})
		d.Outputs = append(d.Outputs, atPsbtDecOut{Derivs: json.RawMessage(
			fmt.Sprintf(`[{"master_fingerprint":"aabbccdd","path":"m/49h/1h/0h/0/%d"}]`, n))})
	}
	return d
}

func atSplitVals(n int, last string) []string {
	var v []string
	for i := 0; i < n; i++ {
		v = append(v, "0.01000000")
	}
	if last != "" {
		v = append(v, last)
	}
	return v
}

func TestSplitJudgeSplit(t *testing.T) {
	u := atSplitU("tx", 0, 40_000_000, 0, 5, true, false, false)
	f := false
	tr := true
	rows := map[int64]atSplitAddr{}
	for i := int64(0); i <= 1510; i++ {
		rows[i] = atSplitAddr{Address: fmt.Sprintf("addr%d", i), Used: &f}
	}
	last := int64(1500)
	// 번호 1500~1519(20개), 보관 범위 끝 1510. 1511 이상은 목록에 없음.
	d := atSplitFakeSplit("tx", atSplitVals(20, ""), 1500)
	if err := atSplitJudgeSplit(d, u, "aabbccdd", 1510, &last, rows); err != nil {
		t.Fatal(err)
	}
	// 21개(나머지 하나)
	d = atSplitFakeSplit("tx", atSplitVals(20, "0.00500000"), 1500)
	if err := atSplitJudgeSplit(d, u, "aabbccdd", 1510, &last, rows); err != nil {
		t.Fatal(err)
	}
	// 입력이 다른 UTXO
	if err := atSplitJudgeSplit(atSplitFakeSplit("other", atSplitVals(20, ""), 1500), u, "aabbccdd", 1510, &last, rows); err == nil {
		t.Fatal("다른 입력")
	}
	// 출력 수
	if err := atSplitJudgeSplit(atSplitFakeSplit("tx", atSplitVals(19, ""), 1500), u, "aabbccdd", 1510, &last, rows); err == nil {
		t.Fatal("19개")
	}
	// 20개인데 금액 하나가 다름
	v := atSplitVals(20, "")
	v[3] = "0.00999999"
	if err := atSplitJudgeSplit(atSplitFakeSplit("tx", v, 1500), u, "aabbccdd", 1510, &last, rows); err == nil {
		t.Fatal("금액")
	}
	// 21개인데 1,000,000 sats가 19개뿐
	v = atSplitVals(19, "0.00500000")
	v = append(v, "0.00500000")
	if err := atSplitJudgeSplit(atSplitFakeSplit("tx", v, 1500), u, "aabbccdd", 1510, &last, rows); err == nil {
		t.Fatal("조각 수")
	}
	// 지문
	if err := atSplitJudgeSplit(atSplitFakeSplit("tx", atSplitVals(20, ""), 1500), u, "00000000", 1510, &last, rows); err == nil {
		t.Fatal("지문")
	}
	// 모든 번호가 keep_end 이하
	if err := atSplitJudgeSplit(atSplitFakeSplit("tx", atSplitVals(20, ""), 1400), u, "aabbccdd", 1510, &last, rows); err == nil {
		t.Fatal("keep_end보다 큰 번호 없음")
	}
	// 목록에서 used = true
	rows2 := map[int64]atSplitAddr{}
	for k, v := range rows {
		rows2[k] = v
	}
	rows2[1505] = atSplitAddr{Address: "addr1505", Used: &tr}
	if err := atSplitJudgeSplit(atSplitFakeSplit("tx", atSplitVals(20, ""), 1500), u, "aabbccdd", 1510, &last, rows2); err == nil {
		t.Fatal("used")
	}
	// 목록의 주소가 다름
	rows2[1505] = atSplitAddr{Address: "zzz", Used: &f}
	if err := atSplitJudgeSplit(atSplitFakeSplit("tx", atSplitVals(20, ""), 1500), u, "aabbccdd", 1510, &last, rows2); err == nil {
		t.Fatal("주소")
	}
	// 주소가 겹침
	d = atSplitFakeSplit("tx", atSplitVals(20, ""), 1500)
	d.Tx.Vout[1].SPK.Address = d.Tx.Vout[0].SPK.Address
	if err := atSplitJudgeSplit(d, u, "aabbccdd", 1510, &last, rows); err == nil {
		t.Fatal("주소 겹침")
	}
}

func TestSplitJudgeUsedOutside(t *testing.T) {
	f := false
	rows := map[int64]atSplitAddr{0: {Address: "addr0", Used: &f}}
	d := atSplitFakeSplit("tx", atSplitVals(2, ""), 0)
	// 번호 1은 목록에 없고 keep_end(0)보다 크다. last_used가 null이면 통과.
	if err := atSplitJudgeUsed(d, []int64{0, 1}, rows, 0, nil); err != nil {
		t.Fatal(err)
	}
	// last_used가 1이면 번호 1은 이미 사용된 번호 범위다.
	one := int64(1)
	if err := atSplitJudgeUsed(d, []int64{0, 1}, rows, 0, &one); err == nil {
		t.Fatal("last_used 이하")
	}
	// 목록이 0..keep_end를 덮지 못함
	if err := atSplitJudgeUsed(d, []int64{0, 1}, rows, 5, nil); err == nil {
		t.Fatal("목록이 덮지 못함")
	}
	// used 필드 없음
	rows[0] = atSplitAddr{Address: "addr0"}
	if err := atSplitJudgeUsed(d, []int64{0, 1}, rows, 0, nil); err == nil {
		t.Fatal("used 없음")
	}
}

func TestSplitSortDesc(t *testing.T) {
	us := []atSplitUtxo{
		atSplitU("b", 0, 5, 0, 1, true, false, false),
		atSplitU("a", 0, 5, 0, 2, true, false, false),
		atSplitU("c", 0, 9, 0, 3, true, false, false),
	}
	d := atSplitSortDesc(us)
	if d[0].Txid != "c" || d[1].Txid != "a" || d[2].Txid != "b" {
		t.Fatal(d)
	}
}
