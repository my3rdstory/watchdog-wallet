package corerpc

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
)

func TestGetDescriptorInfo(t *testing.T) {
	var got struct {
		Method string `json:"method"`
		Params []any  `json:"params"`
	}
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"result":{"descriptor":"wpkh(x/0/*)#abcd1234","checksum":"abcd1234","isrange":true,"issolvable":true,"hasprivatekeys":false},"error":null,"id":1}`))
	}, "u", "p")
	r, err := c.GetDescriptorInfo(context.Background(), "wpkh(x/0/*)")
	if err != nil {
		t.Fatal(err)
	}
	if got.Method != "getdescriptorinfo" || !reflect.DeepEqual(got.Params, []any{"wpkh(x/0/*)"}) {
		t.Fatalf("요청 = %+v", got)
	}
	want := DescriptorInfo{Descriptor: "wpkh(x/0/*)#abcd1234", Checksum: "abcd1234", IsRange: true, IsSolvable: true}
	if *r != want {
		t.Fatalf("응답 = %+v", *r)
	}
}

func TestGetDescriptorInfoPrivateKeysFlag(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"result":{"descriptor":"d#x","checksum":"x","isrange":false,"issolvable":true,"hasprivatekeys":true},"error":null,"id":1}`))
	}, "u", "p")
	r, err := c.GetDescriptorInfo(context.Background(), "d")
	if err != nil || !r.HasPrivateKeys {
		t.Fatalf("r=%+v err=%v", r, err)
	}
}

func TestDeriveAddresses(t *testing.T) {
	var got struct {
		Method string `json:"method"`
		Params []any  `json:"params"`
	}
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"result":["a0","a1","a2"],"error":null,"id":1}`))
	}, "u", "p")
	r, err := c.DeriveAddresses(context.Background(), "desc#sum", 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got.Method != "deriveaddresses" || !reflect.DeepEqual(got.Params, []any{"desc#sum", []any{float64(0), float64(2)}}) {
		t.Fatalf("요청 = %+v", got)
	}
	if !reflect.DeepEqual(r, []string{"a0", "a1", "a2"}) {
		t.Fatalf("응답 = %v", r)
	}
}

func TestDescriptorRPCErrors(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		w.Write([]byte(`{"result":null,"error":{"code":-5,"message":"Invalid descriptor"},"id":1}`))
	}, "u", "p")
	_, err := c.GetDescriptorInfo(context.Background(), "bad")
	e := asErr(t, err)
	if e.Kind != KindRPC || e.Code != -5 || e.Message != "Invalid descriptor" || e.Method != "getdescriptorinfo" {
		t.Fatalf("err = %+v", e)
	}
	_, err = c.DeriveAddresses(context.Background(), "bad", 0, 9)
	if e := asErr(t, err); e.Kind != KindRPC || e.Code != -5 {
		t.Fatalf("err = %+v", e)
	}
}

func TestDeriveAddressesBadResponse(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"result":{"x":1},"error":null,"id":1}`))
	}, "u", "p")
	_, err := c.DeriveAddresses(context.Background(), "d", 0, 9)
	if e := asErr(t, err); e.Kind != KindBadResponse {
		t.Fatalf("err = %+v", e)
	}
}
