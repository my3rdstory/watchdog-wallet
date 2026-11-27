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
