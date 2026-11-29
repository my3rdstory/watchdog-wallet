package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// HasEncryptedSecrets는 DB에 암호화한 비밀값이 있는지 돌려준다(PRD 6.2.8절).
func HasEncryptedSecrets(ctx context.Context, db *sql.DB) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT
  (SELECT count(*) FROM rpc_settings WHERE password_enc IS NOT NULL AND password_enc <> '') +
  (SELECT count(*) FROM notify_settings WHERE bot_token_enc IS NOT NULL AND bot_token_enc <> '')`).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("암호화한 비밀값을 확인하지 못했다: %w", err)
	}
	return n > 0, nil
}

// ResetSecrets는 저장한 RPC 비밀번호와 텔레그램 토큰을 지우고 알림을 끈다(PRD 6.12.1절).
func ResetSecrets(ctx context.Context, db *sql.DB) error {
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("트랜잭션을 시작하지 못했다: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE rpc_settings SET password_enc = NULL, updated_at = ?`, now); err != nil {
		return fmt.Errorf("RPC 비밀번호를 지우지 못했다: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE notify_settings SET bot_token_enc = NULL, enabled = 0, updated_at = ?`, now); err != nil {
		return fmt.Errorf("텔레그램 토큰을 지우지 못했다: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("비밀값 지우기를 확정하지 못했다: %w", err)
	}
	return nil
}
