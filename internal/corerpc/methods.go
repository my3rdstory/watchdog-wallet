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

// DescriptorInfo는 getdescriptorinfo의 응답이다. Descriptor는 체크섬이 붙은 문자열이다.
type DescriptorInfo struct {
	Descriptor     string `json:"descriptor"`
	Checksum       string `json:"checksum"`
	IsRange        bool   `json:"isrange"`
	IsSolvable     bool   `json:"issolvable"`
	HasPrivateKeys bool   `json:"hasprivatekeys"`
}

// GetDescriptorInfo는 descriptor에 체크섬을 붙이고 성질을 돌려준다.
func (c *Client) GetDescriptorInfo(ctx context.Context, desc string) (*DescriptorInfo, error) {
	var r DescriptorInfo
	if err := c.Call(ctx, "getdescriptorinfo", []any{desc}, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// DeriveAddresses는 desc의 start~end번(양 끝 포함) 주소를 돌려준다.
func (c *Client) DeriveAddresses(ctx context.Context, desc string, start, end int) ([]string, error) {
	var r []string
	if err := c.Call(ctx, "deriveaddresses", []any{desc, []int{start, end}}, &r); err != nil {
		return nil, err
	}
	return r, nil
}
