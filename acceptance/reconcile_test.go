package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOptIntStrict(t *testing.T) {
	var ok struct {
		A optInt `json:"a"`
		B optInt `json:"b"`
	}
	if err := json.Unmarshal([]byte(`{"a":5,"b":null}`), &ok); err != nil {
		t.Fatal(err)
	}
	if v, err := ok.A.req("a"); err != nil || v != 5 {
		t.Fatal(v, err)
	}
	if p, err := ok.B.nullable("b"); err != nil || p != nil {
		t.Fatal(p, err)
	}
	var missing struct {
		A optInt `json:"a"`
	}
	json.Unmarshal([]byte(`{}`), &missing)
	if _, err := missing.A.req("a"); err == nil {
		t.Fatal("없는 필드를 통과시켰다")
	}
	if _, err := missing.A.nullable("a"); err == nil {
		t.Fatal("없는 필드를 통과시켰다")
	}
	for _, bad := range []string{`{"a":"100"}`, `{"a":1.5}`, `{"a":1e2}`} {
		var x struct {
			A optInt `json:"a"`
		}
		if err := json.Unmarshal([]byte(bad), &x); err == nil {
			t.Fatalf("%s를 받아들였다", bad)
		}
	}
}

func envForBody(t *testing.T, body string) *Env {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return NewEnv(Config{URL: srv.URL})
}

func TestWaitTargets(t *testing.T) {
	e := envForBody(t, `{"accounts":[{"id":1},{"id":2},{"id":3}]}`)
	ids, err := e.waitTargets([]int{1, 3})
	if err != nil || len(ids) != 3 {
		t.Fatal(ids, err)
	}
	if _, err := e.waitTargets([]int{4}); err == nil {
		t.Fatal("목록에 없는 계정을 통과시켰다")
	}
	for _, body := range []string{`{}`, `{"accounts":null}`, `{"accounts":{}}`, `{"accounts":[{}]}`, `{"accounts":[{"id":"1"}]}`, `{"accounts":[{"id":null}]}`} {
		if _, err := envForBody(t, body).waitTargets(nil); err == nil {
			t.Fatalf("%s를 통과시켰다", body)
		}
	}
	if ids, err := envForBody(t, `{"accounts":[]}`).waitTargets(nil); err != nil || len(ids) != 0 {
		t.Fatal(ids, err)
	}
}

// 영역 조건은 옛 번호 조건(수수료는 28 이상, 멤풀 비우기는 25 미만)과 같아야 한다.
func TestAreaConditionsMatchOldNumbers(t *testing.T) {
	old := map[string]int{
		"ENV": 17, "BASE": 18, "AUTH": 19, "NODE": 20, "ACCT": 21, "SYNC": 22, "INCR": 23, "RESUME": 24,
		"MEMPOOL": 25, "DASH": 26, "ADDR": 27, "TX": 28, "PROXY": 29, "PWA": 30, "TOR": 32, "DRAFT": 33,
		"PSBT": 34, "IO": 35, "BCAST": 36, "SPLIT": 37, "NOTIFY": 41, "FULL": 38, "SECRET": 39,
	}
	if len(old) != len(areaOrder) {
		t.Fatalf("표 %d개, 영역 %d개", len(old), len(areaOrder))
	}
	for _, a := range areaOrder {
		ch, ok := old[a]
		if !ok {
			t.Fatalf("%s가 표에 없다", a)
		}
		fee, err := compareFee(a)
		if err != nil || fee != (ch >= 28) {
			t.Errorf("%s 수수료 견줌 %v %v, 옛 조건 %v", a, fee, err, ch >= 28)
		}
		clr, err := clearMempoolFirst(a)
		if err != nil || clr != (ch < 25) {
			t.Errorf("%s 멤풀 비움 %v %v, 옛 조건 %v", a, clr, err, ch < 25)
		}
	}
}

func TestAreaConditionsUnknown(t *testing.T) {
	for _, a := range []string{"", "NOPE", "env"} {
		if _, err := compareFee(a); err == nil {
			t.Errorf("compareFee(%q)가 오류가 아니다", a)
		}
		if _, err := clearMempoolFirst(a); err == nil {
			t.Errorf("clearMempoolFirst(%q)가 오류가 아니다", a)
		}
	}
	e := &Env{}
	if err := e.Reconcile("NOPE", nil); err == nil {
		t.Error("Reconcile이 모르는 영역에서 오류가 아니다")
	}
	if err := e.CheckTransactions("NOPE", nil); err == nil {
		t.Error("CheckTransactions가 모르는 영역에서 오류가 아니다")
	}
}
