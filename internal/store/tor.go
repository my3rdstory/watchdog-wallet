package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// TorSettings는 tor_settings 표의 한 행이다(PRD 4.2절). OnionHost가 비면 NULL이다.
type TorSettings struct {
	Enabled   bool
	OnionHost string
	UpdatedAt string
}

// GetTorSettings는 저장한 Tor 설정을 읽는다. 행이 없으면 꺼짐, 주소 없음이다.
func GetTorSettings(ctx context.Context, db *sql.DB) (TorSettings, error) {
	var t TorSettings
	var en int
	var host sql.NullString
	err := db.QueryRowContext(ctx, `SELECT enabled, onion_host, updated_at FROM tor_settings WHERE id = 1`).
		Scan(&en, &host, &t.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return TorSettings{}, nil
	}
	if err != nil {
		return TorSettings{}, fmt.Errorf("Tor 설정을 읽지 못했다: %w", err)
	}
	t.Enabled, t.OnionHost = en == 1, host.String
	return t, nil
}

// SaveTorSettings는 id=1 행을 넣거나 바꾼다. UpdatedAt은 지금(UTC)으로 쓴다.
func SaveTorSettings(ctx context.Context, db *sql.DB, t TorSettings) error {
	en := 0
	if t.Enabled {
		en = 1
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := db.ExecContext(ctx, `INSERT INTO tor_settings(id, enabled, onion_host, updated_at) VALUES(1, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET enabled=excluded.enabled, onion_host=excluded.onion_host, updated_at=excluded.updated_at`,
		en, nullable(t.OnionHost), now)
	if err != nil {
		return fmt.Errorf("Tor 설정을 저장하지 못했다: %w", err)
	}
	return nil
}
