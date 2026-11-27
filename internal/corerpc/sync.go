package corerpc

import (
	"context"
	"encoding/json"
	"errors"
)

// 이 파일의 함수는 동기화(6.5절)가 쓰는 RPC 래퍼다. 로그를 남기지 않는다.

// GetBlockCount는 최신 블록 높이를 돌려준다.
func (c *Client) GetBlockCount(ctx context.Context) (int64, error) {
	var r int64
	if err := c.Call(ctx, "getblockcount", nil, &r); err != nil {
		return 0, err
	}
	return r, nil
}

// GetBlockHash는 높이의 블록 해시를 돌려준다.
func (c *Client) GetBlockHash(ctx context.Context, height int64) (string, error) {
	var r string
	if err := c.Call(ctx, "getblockhash", []any{height}, &r); err != nil {
		return "", err
	}
	return r, nil
}

// BlockHeader는 getblockheader(상세)에서 쓰는 필드다.
type BlockHeader struct {
	Hash          string `json:"hash"`
	Height        int64  `json:"height"`
	Time          int64  `json:"time"`
	Confirmations int64  `json:"confirmations"`
}

// GetBlockHeader는 블록 헤더를 돌려준다.
func (c *Client) GetBlockHeader(ctx context.Context, hash string) (*BlockHeader, error) {
	var r BlockHeader
	if err := c.Call(ctx, "getblockheader", []any{hash, true}, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// ScanObject는 scanblocks와 getdescriptoractivity에 넘기는 scanobject다.
type ScanObject struct {
	Desc  string `json:"desc"`
	Range [2]int `json:"range"`
}

// ScanBlocksResult는 scanblocks "start"의 결과다.
type ScanBlocksResult struct {
	FromHeight     int64    `json:"from_height"`
	ToHeight       int64    `json:"to_height"`
	RelevantBlocks []string `json:"relevant_blocks"`
	Completed      bool     `json:"completed"`
}

// ScanBlocksStart는 scanblocks "start"를 부른다. 응답에 completed가 없으면 Completed는 false다.
func (c *Client) ScanBlocksStart(ctx context.Context, objs []ScanObject, start, end int64) (*ScanBlocksResult, error) {
	if objs == nil {
		objs = []ScanObject{}
	}
	var r ScanBlocksResult
	if err := c.Call(ctx, "scanblocks", []any{"start", objs, start, end}, &r); err != nil {
		return nil, err
	}
	if r.RelevantBlocks == nil {
		r.RelevantBlocks = []string{}
	}
	return &r, nil
}

// ScanBlocksAbort는 scanblocks "abort"를 부른다. 진행 중인 스캔이 있어 멈추라고 했으면 true다.
func (c *Client) ScanBlocksAbort(ctx context.Context) (bool, error) {
	var ok bool
	if err := c.Call(ctx, "scanblocks", []any{"abort"}, &ok); err != nil {
		return false, err
	}
	return ok, nil
}

// ActivityEvent는 getdescriptoractivity 이벤트 하나다. Type은 "receive"나 "spend"다.
// Height가 nil이면 멤풀 이벤트다. Address는 receive면 output_spk, spend면 prevout_spk의 주소다.
type ActivityEvent struct {
	Type       string
	AmountSats int64
	BlockHash  string
	Height     *int64
	Address    string

	// receive
	TxID string
	Vout int

	// spend
	PrevTxID  string
	PrevVout  int
	SpendTxID string
	SpendVin  int
}

type rawSPK struct {
	Address *string `json:"address"`
}

type rawActivity struct {
	Type        string      `json:"type"`
	Amount      json.Number `json:"amount"`
	BlockHash   string      `json:"blockhash"`
	Height      *int64      `json:"height"`
	TxID        *string     `json:"txid"`
	Vout        *int        `json:"vout"`
	OutputSPK   *rawSPK     `json:"output_spk"`
	PrevoutTxID *string     `json:"prevout_txid"`
	PrevoutVout *int        `json:"prevout_vout"`
	SpendTxID   *string     `json:"spend_txid"`
	SpendVin    *int        `json:"spend_vin"`
	PrevoutSPK  *rawSPK     `json:"prevout_spk"`
}

func spkAddr(s *rawSPK) (string, bool) {
	if s == nil || s.Address == nil || *s.Address == "" {
		return "", false
	}
	return *s.Address, true
}

func (r *rawActivity) convert() (ActivityEvent, error) {
	bad := errors.New("이벤트 형식이 맞지 않는다")
	if r.Amount == "" {
		return ActivityEvent{}, bad
	}
	sats, err := ParseBTC(r.Amount)
	if err != nil {
		return ActivityEvent{}, bad
	}
	if sats < 0 {
		return ActivityEvent{}, bad
	}
	if (r.Height != nil) != (r.BlockHash != "") || (r.Height != nil && *r.Height < 0) {
		return ActivityEvent{}, bad
	}
	ev := ActivityEvent{Type: r.Type, AmountSats: sats, BlockHash: r.BlockHash, Height: r.Height}
	var ok3 bool
	switch r.Type {
	case "receive":
		if r.TxID == nil || r.Vout == nil {
			return ActivityEvent{}, bad
		}
		ev.TxID, ev.Vout = *r.TxID, *r.Vout
		if ev.Vout < 0 {
			return ActivityEvent{}, bad
		}
		ev.Address, ok3 = spkAddr(r.OutputSPK)
		if !ok3 || ev.TxID == "" {
			return ActivityEvent{}, bad
		}
	case "spend":
		if r.PrevoutTxID == nil || r.PrevoutVout == nil || r.SpendTxID == nil || r.SpendVin == nil {
			return ActivityEvent{}, bad
		}
		ev.PrevTxID, ev.PrevVout = *r.PrevoutTxID, *r.PrevoutVout
		ev.SpendTxID, ev.SpendVin = *r.SpendTxID, *r.SpendVin
		if ev.PrevVout < 0 || ev.SpendVin < 0 {
			return ActivityEvent{}, bad
		}
		ev.Address, ok3 = spkAddr(r.PrevoutSPK)
		if !ok3 || ev.PrevTxID == "" || ev.SpendTxID == "" {
			return ActivityEvent{}, bad
		}
	default:
		return ActivityEvent{}, errors.New("알 수 없는 이벤트 종류다")
	}
	return ev, nil
}

// GetDescriptorActivity는 getdescriptoractivity를 부른다. 셋째 인자는 늘 명시해서 보낸다.
// blockHashes가 nil이어도 빈 배열로 보낸다. 해석할 수 없는 이벤트는 KindBadResponse 오류다.
func (c *Client) GetDescriptorActivity(ctx context.Context, blockHashes []string, objs []ScanObject, includeMempool bool) ([]ActivityEvent, error) {
	if blockHashes == nil {
		blockHashes = []string{}
	}
	if objs == nil {
		objs = []ScanObject{}
	}
	var r struct {
		Activity []rawActivity `json:"activity"`
	}
	if err := c.Call(ctx, "getdescriptoractivity", []any{blockHashes, objs, includeMempool}, &r); err != nil {
		return nil, err
	}
	out := make([]ActivityEvent, 0, len(r.Activity))
	for i := range r.Activity {
		ev, err := r.Activity[i].convert()
		if err != nil {
			return nil, &Error{Method: "getdescriptoractivity", Kind: KindBadResponse, Err: err}
		}
		if !includeMempool && ev.Height == nil {
			return nil, &Error{Method: "getdescriptoractivity", Kind: KindBadResponse, Err: errors.New("확정 이벤트만 요청했는데 멤풀 이벤트가 왔다")}
		}
		out = append(out, ev)
	}
	return out, nil
}
