package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// DepositAddr은 입금 주소 체인(0)의 주소 하나다.
type DepositAddr struct {
	Index   int
	Address string
}

// DepositPick은 나누기와 합치기용 입금 주소 찾기의 결과다. Free는 번호가 작은 것부터 많아야 n개이고,
// NextIndex는 모자랄 때 파생을 시작할 번호(입금 주소 체인 주소 표의 최대 번호 + 1, 행이 없으면 0)다.
type DepositPick struct {
	Free      []DepositAddr
	NextIndex int
}

// FindDepositAddresses는 입금 주소 체인(0)에서 used = 0이고 다른 초안이 잡지 않은 주소를 번호가 작은 것부터
// 최대 n개 돌려준다(PRD 6.8.1절). «잡았다»는 FindChangeAddress와 같다. 계정이 없거나 지우는 중이면 ErrNotFound다.
func FindDepositAddresses(ctx context.Context, db *sql.DB, accountID int64, n int) (DepositPick, error) {
	wrap := func(err error) error { return fmt.Errorf("입금 주소를 찾지 못했다: %w", err) }
	if n < 1 {
		return DepositPick{}, wrap(errors.New("개수가 올바르지 않다"))
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return DepositPick{}, wrap(err)
	}
	defer tx.Rollback()
	if err := requireLiveAccount(ctx, tx, accountID); err != nil {
		return DepositPick{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.idx, a.address FROM addresses a
WHERE a.account_id = ? AND a.branch = 0 AND a.used = 0
AND NOT EXISTS (SELECT 1 FROM draft_outputs o JOIN drafts d ON d.id = o.draft_id
  WHERE d.account_id = a.account_id AND o.address = a.address AND o.role IN ('change', 'own')
    AND d.status IN ('draft', 'signed', 'broadcast'))
ORDER BY a.idx LIMIT ?`, accountID, n)
	if err != nil {
		return DepositPick{}, wrap(err)
	}
	var p DepositPick
	for rows.Next() {
		var d DepositAddr
		if err := rows.Scan(&d.Index, &d.Address); err != nil {
			rows.Close()
			return DepositPick{}, wrap(err)
		}
		p.Free = append(p.Free, d)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return DepositPick{}, wrap(err)
	}
	rows.Close()
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(idx) + 1, 0) FROM addresses WHERE account_id = ? AND branch = 0`,
		accountID).Scan(&p.NextIndex); err != nil {
		return DepositPick{}, wrap(err)
	}
	return p, nil
}

// AddDepositAddresses는 호출자가 deriveaddresses로 파생한 입금 주소 체인(0)의 start번부터 이어지는 주소를 주소 표에 넣는다.
// 같은 번호의 행이 이미 있으면 주소가 같을 때만 통과한다. 가장 큰 번호가 window_end_0보다 크면 같은 트랜잭션에서
// pending_keep_0 = max(pending_keep_0, 그 번호)를 적는다. keep_end_0은 건드리지 않는다(PRD 6.8.1절).
// 계정이 없거나 지우는 중이면 ErrNotFound다.
func AddDepositAddresses(ctx context.Context, db *sql.DB, accountID int64, start int, addrs []string) error {
	wrap := func(err error) error { return fmt.Errorf("입금 주소를 저장하지 못했다: %w", err) }
	if start < 0 || len(addrs) == 0 {
		return wrap(errors.New("번호나 주소가 올바르지 않다"))
	}
	for _, a := range addrs {
		if a == "" {
			return wrap(errors.New("번호나 주소가 올바르지 않다"))
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return wrap(err)
	}
	defer tx.Rollback()
	if err := requireLiveAccount(ctx, tx, accountID); err != nil {
		return err
	}
	now := nowUTC()
	for i, address := range addrs {
		index := start + i
		res, err := tx.ExecContext(ctx, `INSERT INTO addresses(account_id, branch, idx, address, used, created_at)
VALUES(?, 0, ?, ?, 0, ?) ON CONFLICT(account_id, branch, idx) DO NOTHING`, accountID, index, address, now)
		if err != nil {
			return wrap(err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return wrap(err)
		}
		if n == 0 {
			var have string
			if err := tx.QueryRowContext(ctx, `SELECT address FROM addresses WHERE account_id = ? AND branch = 0 AND idx = ?`,
				accountID, index).Scan(&have); err != nil {
				return wrap(err)
			}
			if have != address {
				return wrap(fmt.Errorf("주소 표의 0/%d번 주소가 넘어온 값과 다르다", index))
			}
		}
	}
	last := start + len(addrs) - 1
	var windowEnd int
	if err := tx.QueryRowContext(ctx, `SELECT window_end_0 FROM sync_state WHERE account_id = ?`, accountID).Scan(&windowEnd); err != nil {
		return wrap(err)
	}
	if last > windowEnd {
		if err := execOne(ctx, tx, `UPDATE sync_state SET pending_keep_0 = max(COALESCE(pending_keep_0, -1), ?), updated_at = ? WHERE account_id = ?`,
			last, now, accountID); err != nil {
			return wrap(err)
		}
	}
	if err := tx.Commit(); err != nil {
		return wrap(err)
	}
	return nil
}
