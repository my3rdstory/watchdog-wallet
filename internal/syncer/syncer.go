// Package syncer는 동기화(PRD 6.5절)를 돌린다. 한 번의 실행(run.go)과 대기 줄 일꾼(worker.go)이 있다.
package syncer

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"time"

	"watchdog-wallet/internal/corerpc"
)

// Node는 동기화가 쓰는 코어 RPC다. 단위 테스트는 가짜를 넣는다.
type Node interface {
	GetBlockchainInfo(ctx context.Context) (*corerpc.BlockchainInfo, error)
	GetNetworkInfo(ctx context.Context) (*corerpc.NetworkInfo, error)
	GetIndexInfo(ctx context.Context) (*corerpc.IndexInfo, error)
	GetBlockCount(ctx context.Context) (int64, error)
	GetBlockHash(ctx context.Context, height int64) (string, error)
	GetBlockHeader(ctx context.Context, hash string) (*corerpc.BlockHeader, error)
	DeriveAddresses(ctx context.Context, desc string, start, end int) ([]string, error)
	ScanBlocksStart(ctx context.Context, objs []corerpc.ScanObject, start, end int64) (*corerpc.ScanBlocksResult, error)
	ScanBlocksAbort(ctx context.Context) (bool, error)
	GetDescriptorActivity(ctx context.Context, hashes []string, objs []corerpc.ScanObject, includeMempool bool) ([]corerpc.ActivityEvent, error)
	// GetRawTransactionFee는 확정 거래의 수수료(sats)다. fee 필드가 없으면 found가 거짓이다(PRD 6.6.1절).
	GetRawTransactionFee(ctx context.Context, txid, blockHash string) (sats int64, found bool, err error)
	// GetMempoolEntryFee는 미확인 거래의 fees.base(sats)다(PRD 6.6.2절).
	GetMempoolEntryFee(ctx context.Context, txid string) (int64, error)
}

var _ Node = (*corerpc.Client)(nil)

// NodeFactory는 실행마다 부른다. RPC 설정이 없으면 ErrNoRPC를 돌려준다.
type NodeFactory func(ctx context.Context) (Node, error)

// ErrNoRPC는 RPC 설정이 없을 때의 오류다.
var ErrNoRPC = errors.New("먼저 설정에서 RPC를 저장한다")

// Options는 일꾼의 설정이다.
type Options struct {
	DB            *sql.DB
	Log           *slog.Logger
	Chain         string        // 이 인스턴스의 코어 chain 값(regtest, main 등)
	BatchBlocks   int           // WATCHDOG_SCAN_BATCH_BLOCKS
	BatchPause    time.Duration // WATCHDOG_SCAN_BATCH_PAUSE_MS
	Node          NodeFactory
	ScanBusyRetry time.Duration // 기본 30초
	AbortGrace    time.Duration // 취소를 본 순간부터 start 호출을 끊기까지의 시간(abort 호출과 함께 흐른다, PRD 6.5.8절). 기본 5초
	SyncInterval  time.Duration // WATCHDOG_SYNC_INTERVAL. 0이면 자동 주기를 돌리지 않는다
}

func (o *Options) normalize() {
	if o.Log == nil {
		o.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if o.BatchBlocks < 1 {
		o.BatchBlocks = 1000
	}
	if o.AbortGrace <= 0 {
		o.AbortGrace = 5 * time.Second
	}
	if o.ScanBusyRetry <= 0 {
		o.ScanBusyRetry = 30 * time.Second
	}
}
