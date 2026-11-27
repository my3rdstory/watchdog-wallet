package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// PasswordStore는 auth_password 표(id=1)의 저장소다.
type PasswordStore struct{ db *sql.DB }

// NewPasswordStore는 저장소를 만든다.
func NewPasswordStore(db *sql.DB) *PasswordStore { return &PasswordStore{db: db} }

// Get은 저장된 해시를 읽는다. 행이 없으면(첫 실행) exists는 false다.
func (p *PasswordStore) Get(ctx context.Context) (hash string, exists bool, err error) {
	err = p.db.QueryRowContext(ctx, `SELECT password_hash FROM auth_password WHERE id = 1`).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("비밀번호 행을 읽지 못했다: %w", err)
	}
	return hash, true, nil
}

// Create는 비밀번호 행을 처음 만든다. 이미 있으면 아무것도 바꾸지 않고 created=false를 돌려준다.
func (p *PasswordStore) Create(ctx context.Context, hash string, now time.Time) (created bool, err error) {
	t := fmtTime(now)
	res, err := p.db.ExecContext(ctx,
		`INSERT INTO auth_password (id, password_hash, created_at, updated_at) VALUES (1, ?, ?, ?) ON CONFLICT(id) DO NOTHING`,
		hash, t, t)
	if err != nil {
		return false, fmt.Errorf("비밀번호를 저장하지 못했다: %w", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// ChangeWithSession은 한 트랜잭션에서 해시를 바꾸고, 모든 세션을 지우고, 새 세션 하나를 넣는다.
// 새 세션의 토큰을 돌려준다.
func (p *PasswordStore) ChangeWithSession(ctx context.Context, hash string, now time.Time) (string, error) {
	tok, err := newToken()
	if err != nil {
		return "", err
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("트랜잭션을 시작하지 못했다: %w", err)
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE auth_password SET password_hash = ?, updated_at = ? WHERE id = 1`, hash, fmtTime(now))
	if err != nil {
		return "", fmt.Errorf("비밀번호를 바꾸지 못했다: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return "", errors.New("바꿀 비밀번호 행이 없다")
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions`); err != nil {
		return "", fmt.Errorf("세션을 지우지 못했다: %w", err)
	}
	if _, err := tx.ExecContext(ctx, insertSessionSQL, hashToken(tok), fmtTime(now), fmtTime(now.Add(SessionDuration))); err != nil {
		return "", fmt.Errorf("세션을 저장하지 못했다: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("트랜잭션을 마치지 못했다: %w", err)
	}
	return tok, nil
}
