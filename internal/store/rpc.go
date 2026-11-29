package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// RPCSettings는 rpc_settings 표의 한 행이다(PRD 4.2절). 빈 문자열은 NULL이다.
type RPCSettings struct {
	Host        string
	Port        int
	AuthMode    string // userpass 또는 cookie
	Username    string
	PasswordEnc string
	CookieFile  string
	UpdatedAt   string
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// GetRPCSettings는 저장한 RPC 설정을 읽는다. 없으면 두 번째 값이 false다.
func GetRPCSettings(ctx context.Context, db *sql.DB) (RPCSettings, bool, error) {
	var s RPCSettings
	var user, pw, cookie sql.NullString
	err := db.QueryRowContext(ctx,
		`SELECT host, port, auth_mode, username, password_enc, cookie_file, updated_at FROM rpc_settings WHERE id = 1`).
		Scan(&s.Host, &s.Port, &s.AuthMode, &user, &pw, &cookie, &s.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return RPCSettings{}, false, nil
	}
	if err != nil {
		return RPCSettings{}, false, fmt.Errorf("RPC 설정을 읽지 못했다: %w", err)
	}
	s.Username, s.PasswordEnc, s.CookieFile = user.String, pw.String, cookie.String
	return s, true, nil
}

// SaveRPCSettings는 id=1 행을 넣거나 바꾼다. UpdatedAt은 지금(UTC)으로 쓴다.
func SaveRPCSettings(ctx context.Context, db *sql.DB, s RPCSettings) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := db.ExecContext(ctx, `INSERT INTO rpc_settings(id, host, port, auth_mode, username, password_enc, cookie_file, updated_at)
VALUES(1, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET host=excluded.host, port=excluded.port, auth_mode=excluded.auth_mode,
  username=excluded.username, password_enc=excluded.password_enc, cookie_file=excluded.cookie_file, updated_at=excluded.updated_at`,
		s.Host, s.Port, s.AuthMode, nullable(s.Username), nullable(s.PasswordEnc), nullable(s.CookieFile), now)
	if err != nil {
		return fmt.Errorf("RPC 설정을 저장하지 못했다: %w", err)
	}
	return nil
}
