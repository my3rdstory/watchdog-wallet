package corerpc

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestEstimateSmartFeeAndMinFee(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 512)
		n, _ := r.Body.Read(b)
		switch {
		case strings.Contains(string(b[:n]), "estimatesmartfee"):
			w.Write([]byte(`{"result":{"feerate":0.00012345,"blocks":3},"error":null,"id":1}`))
		case strings.Contains(string(b[:n]), "getmempoolinfo"):
			w.Write([]byte(`{"result":{"mempoolminfee":0.00000100},"error":null,"id":1}`))
		default:
			w.Write([]byte(`{"result":{"isvalid":true,"address":"x","scriptPubKey":"0014aabb"},"error":null,"id":1}`))
		}
	}, "u", "p")
	sf, err := c.EstimateSmartFee(context.Background(), 3)
	if err != nil || !sf.HasRate || sf.RateX10 != 123 {
		t.Fatalf("%+v %v", sf, err)
	}
	m, err := c.GetMempoolMinFee(context.Background())
	if err != nil || m != 1 {
		t.Fatalf("%d %v", m, err)
	}
	ok, norm, spk, err := c.ValidateAddressSPK(context.Background(), "X")
	if err != nil || !ok || spk != "0014aabb" || norm != "x" {
		t.Fatalf("%v %q %q %v", ok, norm, spk, err)
	}
}

func TestEstimateSmartFeeNoRate(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"result":{"errors":["Insufficient data or no feerate found"],"blocks":3},"error":null,"id":1}`))
	}, "u", "p")
	sf, err := c.EstimateSmartFee(context.Background(), 3)
	if err != nil || sf.HasRate || len(sf.Errors) != 1 {
		t.Fatalf("%+v %v", sf, err)
	}
}
