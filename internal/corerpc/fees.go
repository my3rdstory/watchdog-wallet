package corerpc

import (
	"context"
	"encoding/json"
	"errors"
)

// 이 파일의 함수는 수수료 채우기(PRD 6.6절)가 쓰는 RPC 래퍼다. 금액은 부동소수점을 거치지 않는다.

// GetRawTransactionFee는 getrawtransaction <txid> 2 <blockhash>의 fee(BTC)를 sats로 돌려준다(PRD 6.6.1절).
// 블록 해시 없이 부르는 길은 없다(txindex가 없다). 응답에 fee가 없으면(채굴 보상 거래) found는 false이고 오류는 아니다.
func (c *Client) GetRawTransactionFee(ctx context.Context, txid, blockHash string) (sats int64, found bool, err error) {
	var r struct {
		Fee *json.Number `json:"fee"`
	}
	if err := c.Call(ctx, "getrawtransaction", []any{txid, 2, blockHash}, &r); err != nil {
		return 0, false, err
	}
	if r.Fee == nil {
		return 0, false, nil
	}
	s, err := ParseBTC(*r.Fee)
	if err != nil {
		return 0, false, &Error{Method: "getrawtransaction", Kind: KindBadResponse, Err: err}
	}
	return s, true, nil
}

// GetMempoolEntryFee는 getmempoolentry <txid>의 fees.base(BTC)를 sats로 돌려준다(PRD 6.6.2절).
func (c *Client) GetMempoolEntryFee(ctx context.Context, txid string) (int64, error) {
	var r struct {
		Fees struct {
			Base *json.Number `json:"base"`
		} `json:"fees"`
	}
	if err := c.Call(ctx, "getmempoolentry", []any{txid}, &r); err != nil {
		return 0, err
	}
	if r.Fees.Base == nil {
		return 0, &Error{Method: "getmempoolentry", Kind: KindBadResponse, Err: errors.New("fees.base가 없다")}
	}
	s, err := ParseBTC(*r.Fees.Base)
	if err != nil {
		return 0, &Error{Method: "getmempoolentry", Kind: KindBadResponse, Err: err}
	}
	return s, nil
}
