package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// NotifySettings는 notify_settings 표의 한 행이다(PRD 4.2절). 행이 없으면 기본값이다.
// BotTokenEnc는 암호문 그대로다(AAD "telegram_token"). 비어 있으면 없는 것이다.
type NotifySettings struct {
	Enabled     bool
	BotTokenEnc string
	ChatID      string
	Times       string
	LastSlot    string
}

// DefaultNotifyTimes는 알림 시각의 기본값이다.
const DefaultNotifyTimes = "07:00"

// GetNotifySettings는 알림 설정을 읽는다. 행이 없으면 꺼짐, 토큰과 채팅 ID 없음, 07:00이다.
func GetNotifySettings(ctx context.Context, db *sql.DB) (NotifySettings, error) {
	var (
		s           NotifySettings
		enabled     int
		token, chat sql.NullString
		lastSlot    sql.NullString
	)
	err := db.QueryRowContext(ctx,
		`SELECT enabled, bot_token_enc, chat_id, times, last_slot FROM notify_settings WHERE id = 1`).
		Scan(&enabled, &token, &chat, &s.Times, &lastSlot)
	if errors.Is(err, sql.ErrNoRows) {
		return NotifySettings{Times: DefaultNotifyTimes}, nil
	}
	if err != nil {
		return NotifySettings{}, fmt.Errorf("알림 설정을 읽지 못했다: %w", err)
	}
	s.Enabled = enabled == 1
	s.BotTokenEnc = token.String
	s.ChatID = chat.String
	s.LastSlot = lastSlot.String
	return s, nil
}

// SaveNotifySettings는 알림 설정을 저장한다(id=1). botTokenEnc와 chatID가 빈 값이면 기존 값을 그대로 둔다.
// last_slot은 건드리지 않는다.
func SaveNotifySettings(ctx context.Context, db *sql.DB, enabled bool, botTokenEnc, chatID, times string) error {
	en := 0
	if enabled {
		en = 1
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := db.ExecContext(ctx, `INSERT INTO notify_settings (id, enabled, bot_token_enc, chat_id, times, updated_at)
VALUES (1, ?, NULLIF(?, ''), NULLIF(?, ''), ?, ?)
ON CONFLICT(id) DO UPDATE SET
  enabled = excluded.enabled,
  bot_token_enc = COALESCE(excluded.bot_token_enc, notify_settings.bot_token_enc),
  chat_id = COALESCE(excluded.chat_id, notify_settings.chat_id),
  times = excluded.times,
  updated_at = excluded.updated_at`, en, botTokenEnc, chatID, times, now)
	if err != nil {
		return fmt.Errorf("알림 설정을 저장하지 못했다: %w", err)
	}
	return nil
}

// SetNotifyLastSlot은 마지막으로 처리한 회차를 적는다. 설정 행이 없으면 아무것도 하지 않는다.
func SetNotifyLastSlot(ctx context.Context, db *sql.DB, slot string) error {
	if _, err := db.ExecContext(ctx, `UPDATE notify_settings SET last_slot = ? WHERE id = 1`, slot); err != nil {
		return fmt.Errorf("알림 회차를 적지 못했다: %w", err)
	}
	return nil
}

// NotifyLog는 notify_log 표의 한 행이다. Slot이 빈 값이면 NULL, ErrorKind가 빈 값이면 NULL,
// HTTPStatus가 0이면 NULL로 쓴다. 읽을 때는 NULL이 같은 영값이 된다.
type NotifyLog struct {
	ID         int64
	CreatedAt  string
	Kind       string
	Slot       string
	Attempts   int
	Result     string
	ErrorKind  string
	HTTPStatus int
}

// InsertNotifyLog는 기록을 한 행 넣는다. CreatedAt이 비어 있으면 지금(UTC RFC 3339)을 쓴다.
func InsertNotifyLog(ctx context.Context, db *sql.DB, l NotifyLog) error {
	if l.CreatedAt == "" {
		l.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	_, err := db.ExecContext(ctx, `INSERT INTO notify_log (created_at, kind, slot, attempts, result, error_kind, http_status)
VALUES (?, ?, NULLIF(?, ''), ?, ?, NULLIF(?, ''), NULLIF(?, 0))`,
		l.CreatedAt, l.Kind, l.Slot, l.Attempts, l.Result, l.ErrorKind, l.HTTPStatus)
	if err != nil {
		return fmt.Errorf("알림 기록을 넣지 못했다: %w", err)
	}
	return nil
}

// ListNotifyLog는 알림 기록을 새것부터 n개 돌려준다.
func ListNotifyLog(ctx context.Context, db *sql.DB, n int) ([]NotifyLog, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, created_at, kind, slot, attempts, result, error_kind, http_status
FROM notify_log ORDER BY id DESC LIMIT ?`, n)
	if err != nil {
		return nil, fmt.Errorf("알림 기록을 읽지 못했다: %w", err)
	}
	defer rows.Close()
	out := []NotifyLog{}
	for rows.Next() {
		var (
			l            NotifyLog
			slot, errKnd sql.NullString
			status       sql.NullInt64
		)
		if err := rows.Scan(&l.ID, &l.CreatedAt, &l.Kind, &slot, &l.Attempts, &l.Result, &errKnd, &status); err != nil {
			return nil, fmt.Errorf("알림 기록을 읽지 못했다: %w", err)
		}
		l.Slot, l.ErrorKind, l.HTTPStatus = slot.String, errKnd.String, int(status.Int64)
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("알림 기록을 읽지 못했다: %w", err)
	}
	return out, nil
}

// ConfirmedTotal은 지우는 중이 아닌 모든 계정의 확정 잔액 합과 계정 수를 돌려준다.
// 확정 잔액의 정의는 AccountBalance와 같다(PRD 4.3절).
func ConfirmedTotal(ctx context.Context, db *sql.DB) (sats int64, accounts int, err error) {
	err = db.QueryRowContext(ctx, `SELECT
  COALESCE((SELECT SUM(u.value_sats) FROM utxos u
    JOIN accounts a ON a.id = u.account_id AND a.deleting = 0
    WHERE u.block_height IS NOT NULL AND NOT EXISTS (
      SELECT 1 FROM spends p WHERE p.account_id = u.account_id AND p.prev_txid = u.txid AND p.prev_vout = u.vout)), 0),
  (SELECT count(*) FROM accounts WHERE deleting = 0)`).Scan(&sats, &accounts)
	if err != nil {
		return 0, 0, fmt.Errorf("확정 잔액 합을 계산하지 못했다: %w", err)
	}
	return sats, accounts, nil
}
