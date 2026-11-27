package corerpc

import (
	"context"
	"encoding/json"
)

// BlockchainInfo는 getblockchaininfo에서 쓰는 필드다.
type BlockchainInfo struct {
	Chain                string      `json:"chain"`
	Blocks               int64       `json:"blocks"`
	Headers              int64       `json:"headers"`
	VerificationProgress json.Number `json:"verificationprogress"`
	InitialBlockDownload bool        `json:"initialblockdownload"`
	Pruned               bool        `json:"pruned"`
}

func (c *Client) GetBlockchainInfo(ctx context.Context) (*BlockchainInfo, error) {
	var r BlockchainInfo
	if err := c.Call(ctx, "getblockchaininfo", nil, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// NetworkInfo는 getnetworkinfo에서 쓰는 필드다.
type NetworkInfo struct {
	Version    int64  `json:"version"`
	Subversion string `json:"subversion"`
}

func (c *Client) GetNetworkInfo(ctx context.Context) (*NetworkInfo, error) {
	var r NetworkInfo
	if err := c.Call(ctx, "getnetworkinfo", nil, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// IndexInfo는 "basic block filter index"의 상태다. 키가 없으면 Present는 false다.
type IndexInfo struct {
	Present         bool
	Synced          bool
	BestBlockHeight int64
}

func (c *Client) GetIndexInfo(ctx context.Context) (*IndexInfo, error) {
	var r map[string]struct {
		Synced          bool  `json:"synced"`
		BestBlockHeight int64 `json:"best_block_height"`
	}
	if err := c.Call(ctx, "getindexinfo", nil, &r); err != nil {
		return nil, err
	}
	v, ok := r["basic block filter index"]
	if !ok {
		return &IndexInfo{}, nil
	}
	return &IndexInfo{Present: true, Synced: v.Synced, BestBlockHeight: v.BestBlockHeight}, nil
}
