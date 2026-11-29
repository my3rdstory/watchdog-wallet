package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// SessionDuration은 세션 유효 기간이다. 만든 때부터 고정이다(PRD 6.2.3절).
const (
	SessionDuration   = 14 * 24 * time.Hour
	SessionMaxAgeSecs = 1209600
	tokenBytes        = 32
	tokenChars        = 43 // 32바이트의 RawURLEncoding 길이
)

// CookieName은 네트워크별 세션 쿠키 이름이다.
func CookieName(network string) string { return "watchdog_session_" + network }

func fmtTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func validTokenShape(token string) bool {
	if len(token) != tokenChars {
		return false
	}
	for i := 0; i < len(token); i++ {
		c := token[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

func newToken() (string, error) {
	b := make([]byte, tokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("무작위 토큰을 만들지 못했다: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

const insertSessionSQL = `INSERT INTO sessions (token_hash, created_at, expires_at) VALUES (?, ?, ?)`

// Sessions는 sessions 표의 저장소다.
type Sessions struct{ db *sql.DB }

// NewSessions는 저장소를 만든다.
func NewSessions(db *sql.DB) *Sessions { return &Sessions{db: db} }

// Create는 새 세션을 만들고 쿠키에 넣을 토큰을 돌려준다. DB에는 SHA-256만 둔다.
func (s *Sessions) Create(ctx context.Context, now time.Time) (string, error) {
	tok, err := newToken()
	if err != nil {
		return "", err
	}
	if _, err := s.db.ExecContext(ctx, insertSessionSQL, hashToken(tok), fmtTime(now), fmtTime(now.Add(SessionDuration))); err != nil {
		return "", fmt.Errorf("세션을 저장하지 못했다: %w", err)
	}
	return tok, nil
}

// Valid는 토큰이 유효한 세션인지 본다. 만료된 행은 지운다.
// 모양이 틀린 토큰은 DB를 묻지 않고 무효로 본다.
func (s *Sessions) Valid(ctx context.Context, token string, now time.Time) (bool, error) {
	if !validTokenShape(token) {
		return false, nil
	}
	h := hashToken(token)
	var exp string
	err := s.db.QueryRowContext(ctx, `SELECT expires_at FROM sessions WHERE token_hash = ?`, h).Scan(&exp)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("세션을 읽지 못했다: %w", err)
	}
	if exp > fmtTime(now) {
		return true, nil
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, h); err != nil {
		return false, fmt.Errorf("만료된 세션을 지우지 못했다: %w", err)
	}
	return false, nil
}

// Delete는 세션 하나를 지운다(로그아웃).
func (s *Sessions) Delete(ctx context.Context, token string) error {
	if !validTokenShape(token) {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(token)); err != nil {
		return fmt.Errorf("세션을 지우지 못했다: %w", err)
	}
	return nil
}

// DeleteAll은 모든 세션을 지운다.
func (s *Sessions) DeleteAll(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions`); err != nil {
		return fmt.Errorf("세션을 모두 지우지 못했다: %w", err)
	}
	return nil
}

// DeleteExpired는 만료된 세션 행을 지우고 지운 수를 돌려준다.
func (s *Sessions) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, fmtTime(now))
	if err != nil {
		return 0, fmt.Errorf("만료된 세션을 지우지 못했다: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}
