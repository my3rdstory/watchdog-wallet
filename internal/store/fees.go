package store

import (
	"context"
	"database/sql"
	"fmt"
)

// 이 파일은 수수료 채우기(PRD 6.6절)가 쓰는 함수다. 수수료는 잔액 계산에 넣지 않는다.

// MaxFeeAttempts는 확정 거래의 수수료 조회를 포기하는 실패 횟수다(PRD 6.6.1절).
const MaxFeeAttempts = 3

// FeeTx는 수수료를 채울 확정 거래다. BlockHash는 그 행의 값이다.
type FeeTx struct {
	TxID      string
	BlockHash string
}

// ConfirmedFeeTargets는 fee_sats가 NULL이고 fee_attempts < 3인 확정 거래를 돌려준다.
func ConfirmedFeeTargets(ctx context.Context, db *sql.DB, accountID int64) ([]FeeTx, error) {
	rows, err := db.QueryContext(ctx, `SELECT txid, block_hash FROM transactions
WHERE account_id = ? AND fee_sats IS NULL AND fee_attempts < ? AND block_height IS NOT NULL AND block_hash IS NOT NULL
ORDER BY block_height, txid`, accountID, MaxFeeAttempts)
	if err != nil {
		return nil, fmt.Errorf("수수료 대상을 읽지 못했다: %w", err)
	}
	defer rows.Close()
	var out []FeeTx
	for rows.Next() {
		var t FeeTx
		if err := rows.Scan(&t.TxID, &t.BlockHash); err != nil {
			return nil, fmt.Errorf("수수료 대상을 읽지 못했다: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("수수료 대상을 읽지 못했다: %w", err)
	}
	return out, nil
}

// UnconfirmedFeeTargets는 fee_sats가 NULL인 미확인 거래의 txid를 돌려준다.
func UnconfirmedFeeTargets(ctx context.Context, db *sql.DB, accountID int64) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT txid FROM transactions
WHERE account_id = ? AND fee_sats IS NULL AND block_height IS NULL ORDER BY txid`, accountID)
	if err != nil {
		return nil, fmt.Errorf("수수료 대상을 읽지 못했다: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("수수료 대상을 읽지 못했다: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("수수료 대상을 읽지 못했다: %w", err)
	}
	return out, nil
}

// SetFee는 fee_sats가 NULL인 행에만 수수료를 쓴다. 이미 채운 값은 덮지 않는다.
func SetFee(ctx context.Context, db *sql.DB, accountID int64, txid string, feeSats int64) error {
	if _, err := db.ExecContext(ctx, `UPDATE transactions SET fee_sats = ? WHERE account_id = ? AND txid = ? AND fee_sats IS NULL`,
		feeSats, accountID, txid); err != nil {
		return fmt.Errorf("수수료를 저장하지 못했다: %w", err)
	}
	return nil
}

// BumpFeeAttempts는 확정 거래의 fee_attempts를 1 늘린다. fee_sats가 NULL이고 확정인 행에만 쓴다.
func BumpFeeAttempts(ctx context.Context, db *sql.DB, accountID int64, txid string) error {
	if _, err := db.ExecContext(ctx, `UPDATE transactions SET fee_attempts = fee_attempts + 1
WHERE account_id = ? AND txid = ? AND fee_sats IS NULL AND block_height IS NOT NULL`, accountID, txid); err != nil {
		return fmt.Errorf("수수료 시도 횟수를 늘리지 못했다: %w", err)
	}
	return nil
}
