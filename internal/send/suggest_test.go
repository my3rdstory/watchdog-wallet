package send

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"watchdog-wallet/internal/corerpc"
)

// fake는 estimatesmartfee와 getmempoolinfo의 응답 본문(result)을 정한다. 빈 문자열이면 RPC 오류를 돌려준다.
func fake(t *testing.T, est, mp string) *corerpc.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 512)
		n, _ := r.Body.Read(b)
		body := string(b[:n])
		res := ""
		if strings.Contains(body, "estimatesmartfee") {
			res = est
		} else if strings.Contains(body, "getmempoolinfo") {
			res = mp
		}
		if res == "" {
			w.Write([]byte(`{"result":null,"error":{"code":-32603,"message":"x"},"id":1}`))
			return
		}
		w.Write([]byte(`{"result":` + res + `,"error":null,"id":1}`))
	}))
	t.Cleanup(srv.Close)
	host, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	p, _ := strconv.Atoi(port)
	return corerpc.New(corerpc.Config{Host: host, Port: p, AuthMode: corerpc.AuthUserPass, Username: "u", Password: "p"})
}

func jsonOf(t *testing.T, s Suggestion) map[string]any {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	json.Unmarshal(b, &m)
	return m
}

func TestSuggestEstimate(t *testing.T) {
	s := SuggestFeeRate(context.Background(), fake(t, `{"feerate":0.00002500,"blocks":3}`, `{"mempoolminfee":0.00000100}`))
	if s.Source != "estimatesmartfee" || *s.RateX10 != 25 || *s.MinFeeX10 != 1 || s.Message != "노드의 추정값(약 3블록 안)" {
		t.Fatalf("%+v", s)
	}
	b, _ := json.Marshal(s)
	if !strings.Contains(string(b), `"fee_rate_sat_vb":2.5,`) {
		t.Fatal(string(b))
	}
}

func TestSuggestEstimateRaisedToMin(t *testing.T) {
	s := SuggestFeeRate(context.Background(), fake(t, `{"feerate":0.00000100,"blocks":3}`, `{"mempoolminfee":0.00002000}`))
	if s.Source != "estimatesmartfee" || *s.RateX10 != 20 {
		t.Fatalf("%+v", s)
	}
}

func TestSuggestEstimateMinFails(t *testing.T) {
	s := SuggestFeeRate(context.Background(), fake(t, `{"feerate":0.00002500,"blocks":3}`, ``))
	if s.Source != "estimatesmartfee" || *s.RateX10 != 25 || s.MinFeeX10 != nil {
		t.Fatalf("%+v", s)
	}
	if m := jsonOf(t, s); m["mempoolminfee_sat_vb"] != nil {
		t.Fatal(m)
	}
}

func TestSuggestNoEstimate(t *testing.T) {
	for _, est := range []string{`{"errors":["Insufficient data or no feerate found"],"blocks":3}`, ``} {
		s := SuggestFeeRate(context.Background(), fake(t, est, `{"mempoolminfee":0.00000100}`))
		if s.Source != "mempoolminfee" || *s.RateX10 != 1 || s.Message != "추정값이 없어 노드의 최소 수수료율을 채웠다. 필요하면 고친다" {
			t.Fatalf("%+v", s)
		}
		m := jsonOf(t, s)
		if m["fee_rate_sat_vb"] != 0.1 || m["mempoolminfee_sat_vb"] != 0.1 || m["conf_target"] != float64(3) || m["source"] != "mempoolminfee" {
			t.Fatal(m)
		}
	}
}

func TestSuggestNone(t *testing.T) {
	s := SuggestFeeRate(context.Background(), fake(t, ``, ``))
	if s.Source != "none" || s.RateX10 != nil || s.Message != "노드에서 수수료율을 받지 못했다. 직접 넣는다" || s.RateString() != "" {
		t.Fatalf("%+v", s)
	}
	m := jsonOf(t, s)
	if v, has := m["fee_rate_sat_vb"]; !has || v != nil {
		t.Fatal(m)
	}
}

// mempoolminfee가 0.1 sat/vB보다 작으면 제안값은 소수 첫째 아래를 버린 0이다(하한 보정 없음, PRD 6.6.3절).
func TestSuggestBelowTenthNoFloor(t *testing.T) {
	s := SuggestFeeRate(context.Background(), fake(t, ``, `{"mempoolminfee":0.00000050}`))
	if s.Source != "mempoolminfee" || s.RateX10 == nil || *s.RateX10 != 0 || *s.MinFeeX10 != 0 {
		t.Fatalf("2단계 %+v", s)
	}
	s = SuggestFeeRate(context.Background(), fake(t, `{"feerate":0.00000030,"blocks":3}`, `{"mempoolminfee":0.00000050}`))
	if s.Source != "estimatesmartfee" || s.RateX10 == nil || *s.RateX10 != 0 {
		t.Fatalf("1단계 낮은 추정값 %+v", s)
	}
	s = SuggestFeeRate(context.Background(), fake(t, `{"feerate":0.00000300,"blocks":3}`, `{"mempoolminfee":0.00000050}`))
	if s.RateX10 == nil || *s.RateX10 != 3 {
		t.Fatalf("1단계 높은 추정값 %+v", s)
	}
}
