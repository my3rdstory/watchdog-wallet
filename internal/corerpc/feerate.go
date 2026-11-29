package corerpc

import (
	"context"
	"encoding/json"
	"errors"
)

// SmartFee는 estimatesmartfee의 응답이다. 추정값이 없으면 HasRate는 false다.
type SmartFee struct {
	HasRate bool
	// RateX10은 sat/vB의 0.1 단위 정수다(PRD 6.1.1절). HasRate일 때만 뜻이 있다.
	RateX10 int64
	Errors  []string
}

// EstimateSmartFee는 estimatesmartfee confTarget을 부른다.
// feerate(BTC/kvB)는 부동소수점 없이 0.1 sat/vB 단위 정수로 바꾼다.
func (c *Client) EstimateSmartFee(ctx context.Context, confTarget int) (*SmartFee, error) {
	var r struct {
		FeeRate *json.Number `json:"feerate"`
		Errors  []string     `json:"errors"`
	}
	if err := c.Call(ctx, "estimatesmartfee", []any{confTarget}, &r); err != nil {
		return nil, err
	}
	out := &SmartFee{Errors: r.Errors}
	if r.FeeRate != nil {
		v, err := FeeRateDeciSatVB(*r.FeeRate)
		if err != nil {
			return nil, &Error{Method: "estimatesmartfee", Kind: KindBadResponse, Err: err}
		}
		out.HasRate = true
		out.RateX10 = v
	}
	return out, nil
}

// GetMempoolMinFee는 getmempoolinfo의 mempoolminfee를 0.1 sat/vB 단위 정수로 돌려준다.
func (c *Client) GetMempoolMinFee(ctx context.Context) (int64, error) {
	var r struct {
		MinFee *json.Number `json:"mempoolminfee"`
	}
	if err := c.Call(ctx, "getmempoolinfo", nil, &r); err != nil {
		return 0, err
	}
	if r.MinFee == nil {
		return 0, &Error{Method: "getmempoolinfo", Kind: KindBadResponse, Err: errors.New("mempoolminfee가 없다")}
	}
	v, err := FeeRateDeciSatVB(*r.MinFee)
	if err != nil {
		return 0, &Error{Method: "getmempoolinfo", Kind: KindBadResponse, Err: err}
	}
	return v, nil
}

// ValidateAddressSPK는 validateaddress의 isvalid, 코어가 정규화한 address, scriptPubKey(16진수)를 돌려준다.
// 대문자 bech32는 코어가 소문자 주소로 돌려준다. 응답에 address가 없으면 normalized는 빈 문자열이다.
// 주소는 사용자 값이라 호출자는 오류 문구를 화면에 싣지 않고 RPC 이름과 실패 종류만 쓴다(PRD 5.2절).
// 이 메서드는 로그를 남기지 않는다. isvalid가 거짓이면 spkHex는 빈 문자열이다.
func (c *Client) ValidateAddressSPK(ctx context.Context, address string) (valid bool, normalized, spkHex string, err error) {
	var r struct {
		IsValid      bool   `json:"isvalid"`
		Address      string `json:"address"`
		ScriptPubKey string `json:"scriptPubKey"`
	}
	if err := c.Call(ctx, "validateaddress", []any{address}, &r); err != nil {
		return false, "", "", err
	}
	if !r.IsValid {
		return false, "", "", nil
	}
	return true, r.Address, r.ScriptPubKey, nil
}
