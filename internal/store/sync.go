package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"strconv"
	"time"
)

// nowNano는 소수 초를 담은 고정 폭 UTC RFC 3339 시각이다.
func nowNano() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z07:00") }

// execOne은 UPDATE가 정확히 한 행을 바꿨는지 확인한다.
func execOne(ctx context.Context, tx *sql.Tx, q string, args ...any) error {
	res, err := tx.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("바뀐 행이 %d개다(1개여야 한다)", n)
	}
	return nil
}

// AnchorKeep은 계정마다 남기는 기준점 수다(PRD 6.5.4절).
const AnchorKeep = 200

// Backfill은 진행 중인 되짚기 상태다(PRD 6.5.5절).
type Backfill struct {
	From, To     [2]*int // 주소 체인마다 되짚기 번호 범위, 해당 없으면 nil
	CursorHeight int64
	TargetHeight int64
}

// SyncState는 sync_state 한 행이다.
type SyncState struct {
	AccountID     int64
	CursorHeight  int64
	CursorHash    *string
	KeepEnd       [2]int
	WindowEnd     [2]int
	Backfill      *Backfill
	PendingKeep   [2]*int // 주소 검색이 요청한 보관 범위 끝(6.5.10절). 없으면 nil
	FirstSyncedAt *string
	LastError     *string
}

// GetSyncState는 계정의 동기화 상태를 읽는다. 행이 없으면 ErrNotFound.
func GetSyncState(ctx context.Context, db *sql.DB, accountID int64) (SyncState, error) {
	s := SyncState{AccountID: accountID}
	var from, to [2]sql.NullInt64
	var bfc, bft sql.NullInt64
	var pend [2]sql.NullInt64
	var hash, first, lastErr sql.NullString
	err := db.QueryRowContext(ctx, `SELECT cursor_height, cursor_hash, keep_end_0, keep_end_1,
  window_end_0, window_end_1, bf_from_0, bf_to_0, bf_from_1, bf_to_1, bf_cursor_height, bf_target_height,
  pending_keep_0, pending_keep_1, first_synced_at, last_error FROM sync_state WHERE account_id = ?`, accountID).Scan(
		&s.CursorHeight, &hash, &s.KeepEnd[0], &s.KeepEnd[1], &s.WindowEnd[0], &s.WindowEnd[1],
		&from[0], &to[0], &from[1], &to[1], &bfc, &bft, &pend[0], &pend[1], &first, &lastErr)
	if errors.Is(err, sql.ErrNoRows) {
		return SyncState{}, ErrNotFound
	}
	if err != nil {
		return SyncState{}, fmt.Errorf("동기화 상태를 읽지 못했다: %w", err)
	}
	if hash.Valid {
		s.CursorHash = &hash.String
	}
	for b := 0; b < 2; b++ {
		if pend[b].Valid {
			v := int(pend[b].Int64)
			s.PendingKeep[b] = &v
		}
	}
	if first.Valid {
		s.FirstSyncedAt = &first.String
	}
	if lastErr.Valid {
		s.LastError = &lastErr.String
	}
	if from[0].Valid || to[0].Valid || from[1].Valid || to[1].Valid || bfc.Valid || bft.Valid {
		bf := &Backfill{CursorHeight: bfc.Int64, TargetHeight: bft.Int64}
		for b := 0; b < 2; b++ {
			if from[b].Valid && to[b].Valid {
				f, t := int(from[b].Int64), int(to[b].Int64)
				bf.From[b], bf.To[b] = &f, &t
			}
		}
		s.Backfill = bf
	}
	return s, nil
}

// LastUsed는 주소 체인마다 마지막 사용 번호를 돌려준다(PRD 6.5.2절). 없으면 nil.
func LastUsed(ctx context.Context, db *sql.DB, accountID int64) ([2]*int, error) {
	var out [2]*int
	queries := []string{
		`SELECT branch, MAX(idx) FROM utxos WHERE account_id = ? GROUP BY branch`,
		`SELECT a.branch, MAX(a.idx) FROM spends s JOIN addresses a
  ON a.account_id = s.account_id AND a.address = s.address
  WHERE s.account_id = ? GROUP BY a.branch`,
	}
	for _, q := range queries {
		rows, err := db.QueryContext(ctx, q, accountID)
		if err != nil {
			return out, fmt.Errorf("마지막 사용 번호를 읽지 못했다: %w", err)
		}
		for rows.Next() {
			var b, i int
			if err := rows.Scan(&b, &i); err != nil {
				rows.Close()
				return out, fmt.Errorf("마지막 사용 번호를 읽지 못했다: %w", err)
			}
			if b < 0 || b > 1 {
				continue
			}
			if out[b] == nil || *out[b] < i {
				v := i
				out[b] = &v
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return out, fmt.Errorf("마지막 사용 번호를 읽지 못했다: %w", err)
		}
	}
	return out, nil
}

// ReceiveEvent는 계정 주소로 들어온 출력 하나다.
type ReceiveEvent struct {
	TxID        string
	Vout        int
	ValueSats   int64
	Address     string
	Branch      int
	Index       int
	BlockHeight int64
	BlockHash   string
}

// SpendEvent는 계정 출력을 쓴 기록 하나다.
type SpendEvent struct {
	PrevTxID    string
	PrevVout    int
	SpendTxID   string
	SpendVin    int
	ValueSats   int64
	Address     string
	BlockHeight int64
	BlockHash   string
}

// NewAddress는 주소 표에 더할 행이다.
type NewAddress struct {
	Branch  int
	Index   int
	Address string
}

// Pass는 실행 기록 passes의 항목이다(PRD 6.5.9절).
type Pass struct {
	Kind       string // "scan" 또는 "backfill"
	External   *[2]int
	Internal   *[2]int
	FromHeight int64
	ToHeight   int64
}

type passScanJSON struct {
	Kind       string `json:"kind"`
	FromHeight int64  `json:"from_height"`
	ToHeight   int64  `json:"to_height"`
}

type passBackfillJSON struct {
	Kind       string  `json:"kind"`
	External   *[2]int `json:"external"`
	Internal   *[2]int `json:"internal"`
	FromHeight int64   `json:"from_height"`
	ToHeight   int64   `json:"to_height"`
}

// MarshalJSON은 scan에는 external, internal 키를 쓰지 않는다.
func (p Pass) MarshalJSON() ([]byte, error) {
	if p.Kind == "backfill" {
		return json.Marshal(passBackfillJSON{p.Kind, p.External, p.Internal, p.FromHeight, p.ToHeight})
	}
	return json.Marshal(passScanJSON{p.Kind, p.FromHeight, p.ToHeight})
}

// UnmarshalJSON은 MarshalJSON의 꼴을 읽는다.
func (p *Pass) UnmarshalJSON(data []byte) error {
	var v passBackfillJSON
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*p = Pass{Kind: v.Kind, External: v.External, Internal: v.Internal, FromHeight: v.FromHeight, ToHeight: v.ToHeight}
	return nil
}

func sameRange(a, b *[2]int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// AppendPass는 6.5.9절 규칙으로 p를 더한다. 이어지는 항목이면 마지막 항목의 to_height를 늘린다.
func AppendPass(passes []Pass, p Pass) []Pass {
	if n := len(passes); n > 0 {
		last := passes[n-1]
		if last.Kind == p.Kind && p.FromHeight == last.ToHeight+1 &&
			(p.Kind != "backfill" || (sameRange(last.External, p.External) && sameRange(last.Internal, p.Internal))) {
			out := append([]Pass(nil), passes...)
			out[n-1].ToHeight = p.ToHeight
			return out
		}
	}
	out := make([]Pass, len(passes), len(passes)+1)
	copy(out, passes)
	return append(out, p)
}

// BatchResult는 묶음 하나의 결과다(PRD 6.5.4절 6단계).
type BatchResult struct {
	AccountID, RunID int64
	Receives         []ReceiveEvent
	Spends           []SpendEvent
	BlockTimes       map[string]int64
	NewAddresses     []NewAddress
	KeepEnd          [2]int
	WindowEnd        [2]int
	SetCursor        bool
	CursorHeight     int64
	CursorHash       string
	Backfill         *Backfill
	Passes           []Pass
}

func nullInt(p *int) any {
	if p == nil {
		return nil
	}
	return int64(*p)
}

// ApplyBatch는 묶음 결과를 한 트랜잭션으로 저장한다.
func ApplyBatch(ctx context.Context, db *sql.DB, b BatchResult) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("묶음을 저장하지 못했다: %w", err)
	}
	defer tx.Rollback()
	if err := applyBatchTx(ctx, tx, b); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("묶음을 저장하지 못했다: %w", err)
	}
	return nil
}

func applyBatchTx(ctx context.Context, tx *sql.Tx, b BatchResult) error {
	now := nowUTC()
	wrap := func(err error) error { return fmt.Errorf("묶음을 저장하지 못했다: %w", err) }

	if err := insertNewAddresses(ctx, tx, b.AccountID, b.NewAddresses, now); err != nil {
		return err
	}

	var order []string
	seen := map[string]bool{}
	add := func(txid string) {
		if !seen[txid] {
			seen[txid] = true
			order = append(order, txid)
		}
	}

	for _, r := range b.Receives {
		if _, err := tx.ExecContext(ctx, `INSERT INTO utxos(account_id, txid, vout, value_sats, address, branch, idx, block_height, block_hash)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(account_id, txid, vout) DO UPDATE SET block_height = excluded.block_height, block_hash = excluded.block_hash`,
			b.AccountID, r.TxID, r.Vout, r.ValueSats, r.Address, r.Branch, r.Index, r.BlockHeight, r.BlockHash); err != nil {
			return wrap(err)
		}
		add(r.TxID)
	}

	for _, s := range b.Spends {
		var old string
		err := tx.QueryRowContext(ctx, `SELECT spend_txid FROM spends WHERE account_id = ? AND prev_txid = ? AND prev_vout = ?`,
			b.AccountID, s.PrevTxID, s.PrevVout).Scan(&old)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return wrap(err)
		}
		if err == nil && old != s.SpendTxID {
			add(old)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO spends(account_id, prev_txid, prev_vout, spend_txid, spend_vin, value_sats, address, block_height, block_hash)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(account_id, prev_txid, prev_vout) DO UPDATE SET spend_txid = excluded.spend_txid,
  spend_vin = excluded.spend_vin, block_height = excluded.block_height, block_hash = excluded.block_hash`,
			b.AccountID, s.PrevTxID, s.PrevVout, s.SpendTxID, s.SpendVin, s.ValueSats, s.Address, s.BlockHeight, s.BlockHash); err != nil {
			return wrap(err)
		}
		add(s.SpendTxID)
	}

	for _, txid := range order {
		if err := RecomputeTx(ctx, tx, b.AccountID, txid, b.BlockTimes); err != nil {
			return err
		}
	}

	for _, r := range b.Receives {
		if _, err := tx.ExecContext(ctx, `UPDATE addresses SET used = 1 WHERE account_id = ? AND address = ?`,
			b.AccountID, r.Address); err != nil {
			return wrap(err)
		}
	}

	if err := execOne(ctx, tx, `UPDATE sync_state SET
  keep_end_0 = max(keep_end_0, ?), keep_end_1 = max(keep_end_1, ?),
  window_end_0 = max(window_end_0, ?), window_end_1 = max(window_end_1, ?),
  updated_at = ? WHERE account_id = ?`,
		b.KeepEnd[0], b.KeepEnd[1], b.WindowEnd[0], b.WindowEnd[1], now, b.AccountID); err != nil {
		return wrap(err)
	}
	if b.SetCursor {
		if err := execOne(ctx, tx, `UPDATE sync_state SET cursor_height = ?, cursor_hash = ? WHERE account_id = ?`,
			b.CursorHeight, b.CursorHash, b.AccountID); err != nil {
			return wrap(err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO sync_anchors(account_id, height, block_hash) VALUES(?, ?, ?)
ON CONFLICT(account_id, height) DO UPDATE SET block_hash = excluded.block_hash`,
			b.AccountID, b.CursorHeight, b.CursorHash); err != nil {
			return wrap(err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM sync_anchors WHERE account_id = ? AND height NOT IN
  (SELECT height FROM sync_anchors WHERE account_id = ? ORDER BY height DESC LIMIT ?)`,
			b.AccountID, b.AccountID, AnchorKeep); err != nil {
			return wrap(err)
		}
	}
	if bf := b.Backfill; bf != nil {
		if err := execOne(ctx, tx, `UPDATE sync_state SET bf_from_0 = ?, bf_to_0 = ?, bf_from_1 = ?, bf_to_1 = ?,
  bf_cursor_height = ?, bf_target_height = ? WHERE account_id = ?`,
			nullInt(bf.From[0]), nullInt(bf.To[0]), nullInt(bf.From[1]), nullInt(bf.To[1]),
			bf.CursorHeight, bf.TargetHeight, b.AccountID); err != nil {
			return wrap(err)
		}
	} else if err := execOne(ctx, tx, `UPDATE sync_state SET bf_from_0 = NULL, bf_to_0 = NULL, bf_from_1 = NULL,
  bf_to_1 = NULL, bf_cursor_height = NULL, bf_target_height = NULL WHERE account_id = ?`, b.AccountID); err != nil {
		return wrap(err)
	}

	if b.Passes != nil {
		pj, err := json.Marshal(b.Passes)
		if err != nil {
			return wrap(err)
		}
		if err := execOne(ctx, tx, `UPDATE sync_runs SET passes = ? WHERE id = ? AND account_id = ?`,
			string(pj), b.RunID, b.AccountID); err != nil {
			return wrap(err)
		}
	}
	return nil
}

// insertNewAddresses는 주소 표에 행을 더한다. 이미 있으면 주소가 같은지 확인한다.
func insertNewAddresses(ctx context.Context, tx *sql.Tx, accountID int64, addrs []NewAddress, now string) error {
	wrap := func(err error) error { return fmt.Errorf("묶음을 저장하지 못했다: %w", err) }
	for _, a := range addrs {
		res, err := tx.ExecContext(ctx, `INSERT INTO addresses(account_id, branch, idx, address, used, created_at)
VALUES(?, ?, ?, ?, 0, ?) ON CONFLICT(account_id, branch, idx) DO NOTHING`, accountID, a.Branch, a.Index, a.Address, now)
		if err != nil {
			return wrap(err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return wrap(err)
		} else if n == 0 {
			var have string
			if err := tx.QueryRowContext(ctx, `SELECT address FROM addresses WHERE account_id = ? AND branch = ? AND idx = ?`,
				accountID, a.Branch, a.Index).Scan(&have); err != nil {
				return wrap(err)
			}
			if have != a.Address {
				return wrap(fmt.Errorf("주소 표의 %d/%d번 주소가 넘어온 값과 다르다", a.Branch, a.Index))
			}
		}
	}
	return nil
}

// MempoolResult는 멤풀 반영 한 번의 결과다(PRD 6.5.11절).
// 이벤트의 BlockHeight와 BlockHash는 무시한다. 멤풀 행은 둘 다 NULL로 들어간다.
type MempoolResult struct {
	AccountID, RunID int64
	Receives         []ReceiveEvent
	Spends           []SpendEvent
	NewAddresses     []NewAddress
	KeepEnd          [2]int
	WindowEnd        [2]int
	Backfill         *Backfill // nil이면 bf_*를 건드리지 않는다
}

// ApplyMempool은 그 계정의 미확인(block_height IS NULL) 행을 지우고 받은 멤풀 이벤트로 다시 채운다.
// 한 트랜잭션이다. 확정 행과 같은 열쇠의 이벤트는 넣지 않는다. 체크포인트, 기준점, passes는 건드리지 않는다.
func ApplyMempool(ctx context.Context, db *sql.DB, m MempoolResult) error {
	wrap := func(err error) error { return fmt.Errorf("멤풀을 저장하지 못했다: %w", err) }
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return wrap(err)
	}
	defer tx.Rollback()

	// 지우기 전에 다시 계산할 거래 ID를 모은다. transactions의 미확인 행은 지우지 않고
	// 다시 계산에 맡긴다(행이 남으면 fee_sats, fee_attempts, first_seen_at을 이어받고, 없으면 지워진다).
	var order []string
	seen := map[string]bool{}
	add := func(txid string) {
		if !seen[txid] {
			seen[txid] = true
			order = append(order, txid)
		}
	}
	for _, q := range []string{
		`SELECT txid FROM utxos WHERE account_id = ? AND block_height IS NULL`,
		`SELECT spend_txid FROM spends WHERE account_id = ? AND block_height IS NULL`,
		`SELECT txid FROM transactions WHERE account_id = ? AND block_height IS NULL`,
	} {
		rows, err := tx.QueryContext(ctx, q, m.AccountID)
		if err != nil {
			return wrap(err)
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return wrap(err)
			}
			add(id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return wrap(err)
		}
	}
	for _, tb := range []string{"utxos", "spends"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+tb+` WHERE account_id = ? AND block_height IS NULL`, m.AccountID); err != nil {
			return wrap(err)
		}
	}

	now := nowUTC()
	if err := insertNewAddresses(ctx, tx, m.AccountID, m.NewAddresses, now); err != nil {
		return err
	}
	for _, r := range m.Receives {
		if _, err := tx.ExecContext(ctx, `INSERT INTO utxos(account_id, txid, vout, value_sats, address, branch, idx, block_height, block_hash)
VALUES(?, ?, ?, ?, ?, ?, ?, NULL, NULL) ON CONFLICT(account_id, txid, vout) DO NOTHING`,
			m.AccountID, r.TxID, r.Vout, r.ValueSats, r.Address, r.Branch, r.Index); err != nil {
			return wrap(err)
		}
		add(r.TxID)
	}
	for _, s := range m.Spends {
		if _, err := tx.ExecContext(ctx, `INSERT INTO spends(account_id, prev_txid, prev_vout, spend_txid, spend_vin, value_sats, address, block_height, block_hash)
VALUES(?, ?, ?, ?, ?, ?, ?, NULL, NULL) ON CONFLICT(account_id, prev_txid, prev_vout) DO NOTHING`,
			m.AccountID, s.PrevTxID, s.PrevVout, s.SpendTxID, s.SpendVin, s.ValueSats, s.Address); err != nil {
			return wrap(err)
		}
		add(s.SpendTxID)
	}
	for _, txid := range order {
		if err := RecomputeTx(ctx, tx, m.AccountID, txid, nil); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE addresses SET used = CASE WHEN EXISTS
  (SELECT 1 FROM utxos u WHERE u.account_id = addresses.account_id AND u.address = addresses.address) THEN 1 ELSE 0 END
WHERE account_id = ?`, m.AccountID); err != nil {
		return wrap(err)
	}
	if err := execOne(ctx, tx, `UPDATE sync_state SET
  keep_end_0 = max(keep_end_0, ?), keep_end_1 = max(keep_end_1, ?),
  window_end_0 = max(window_end_0, ?), window_end_1 = max(window_end_1, ?),
  updated_at = ? WHERE account_id = ?`,
		m.KeepEnd[0], m.KeepEnd[1], m.WindowEnd[0], m.WindowEnd[1], now, m.AccountID); err != nil {
		return wrap(err)
	}
	if bf := m.Backfill; bf != nil {
		if err := execOne(ctx, tx, `UPDATE sync_state SET bf_from_0 = ?, bf_to_0 = ?, bf_from_1 = ?, bf_to_1 = ?,
  bf_cursor_height = ?, bf_target_height = ? WHERE account_id = ?`,
			nullInt(bf.From[0]), nullInt(bf.To[0]), nullInt(bf.From[1]), nullInt(bf.To[1]),
			bf.CursorHeight, bf.TargetHeight, m.AccountID); err != nil {
			return wrap(err)
		}
	}
	if err := tx.Commit(); err != nil {
		return wrap(err)
	}
	return nil
}

// RecomputeTx는 거래 ID 하나의 transactions 행을 utxos와 spends에서 다시 계산한다(PRD 4.3절).
// fee_sats, fee_attempts, first_seen_at은 건드리지 않는다.
func RecomputeTx(ctx context.Context, tx *sql.Tx, accountID int64, txid string, blockTimes map[string]int64) error {
	wrap := func(err error) error { return fmt.Errorf("거래를 다시 계산하지 못했다: %w", err) }
	var recv, recvN, sent, sentN int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(value_sats), 0), COUNT(*) FROM utxos WHERE account_id = ? AND txid = ?`,
		accountID, txid).Scan(&recv, &recvN); err != nil {
		return wrap(err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(value_sats), 0), COUNT(*) FROM spends WHERE account_id = ? AND spend_txid = ?`,
		accountID, txid).Scan(&sent, &sentN); err != nil {
		return wrap(err)
	}
	if recvN == 0 && sentN == 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM transactions WHERE account_id = ? AND txid = ?`, accountID, txid); err != nil {
			return wrap(err)
		}
		return nil
	}

	var height sql.NullInt64
	var hash sql.NullString
	for _, q := range []string{
		`SELECT block_height, block_hash FROM utxos WHERE account_id = ? AND txid = ? AND block_height IS NOT NULL LIMIT 1`,
		`SELECT block_height, block_hash FROM spends WHERE account_id = ? AND spend_txid = ? AND block_height IS NOT NULL LIMIT 1`,
	} {
		err := tx.QueryRowContext(ctx, q, accountID, txid).Scan(&height, &hash)
		if err == nil {
			break
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return wrap(err)
		}
		height, hash = sql.NullInt64{}, sql.NullString{}
	}

	var oldHash sql.NullString
	var oldTime sql.NullInt64
	exists := true
	err := tx.QueryRowContext(ctx, `SELECT block_hash, block_time FROM transactions WHERE account_id = ? AND txid = ?`,
		accountID, txid).Scan(&oldHash, &oldTime)
	if errors.Is(err, sql.ErrNoRows) {
		exists = false
	} else if err != nil {
		return wrap(err)
	}

	var btime any
	if hash.Valid {
		if t, ok := blockTimes[hash.String]; ok {
			btime = t
		} else if exists && oldHash.Valid && oldHash.String == hash.String && oldTime.Valid {
			btime = oldTime.Int64
		}
	}
	var h, hh any
	if height.Valid {
		h = height.Int64
	}
	if hash.Valid {
		hh = hash.String
	}

	if exists {
		_, err = tx.ExecContext(ctx, `UPDATE transactions SET block_height = ?, block_hash = ?, block_time = ?,
  received_sats = ?, sent_sats = ?, net_sats = ? WHERE account_id = ? AND txid = ?`,
			h, hh, btime, recv, sent, recv-sent, accountID, txid)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO transactions(account_id, txid, block_height, block_hash, block_time,
  received_sats, sent_sats, net_sats, fee_sats, fee_attempts, first_seen_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, NULL, 0, ?)`,
			accountID, txid, h, hh, btime, recv, sent, recv-sent, nowUTC())
	}
	if err != nil {
		return wrap(err)
	}
	return nil
}

// CreateRun은 실행 행을 만들고 ID를 돌려준다.
func CreateRun(ctx context.Context, db *sql.DB, accountID int64, trigger string, startHeight int64, resumed bool) (int64, error) {
	r := 0
	if resumed {
		r = 1
	}
	res, err := db.ExecContext(ctx, `INSERT INTO sync_runs(account_id, trigger, started_at, start_height, resumed, passes)
VALUES(?, ?, ?, ?, ?, '[]')`, accountID, trigger, nowNano(), startHeight, r)
	if err != nil {
		return 0, fmt.Errorf("실행 기록을 만들지 못했다: %w", err)
	}
	return res.LastInsertId()
}

// FinishRunOK는 실행을 성공으로 마친다.
// errText가 비어 있지 않으면 실행 행의 error 칸에 적는다(PRD 6.5.11절). 결과는 그래도 ok이고 last_error는 비운다.
func FinishRunOK(ctx context.Context, db *sql.DB, accountID, runID, endHeight int64, errText string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("실행 기록을 마치지 못했다: %w", err)
	}
	defer tx.Rollback()
	now := nowNano()
	var e any
	if errText != "" {
		e = errText
	}
	if err := execOne(ctx, tx, `UPDATE sync_runs SET finished_at = ?, result = 'ok', end_height = ?, error = ? WHERE id = ? AND account_id = ?`,
		now, endHeight, e, runID, accountID); err != nil {
		return fmt.Errorf("실행 기록을 마치지 못했다: %w", err)
	}
	if err := execOne(ctx, tx, `UPDATE sync_state SET last_synced_at = ?, first_synced_at = COALESCE(first_synced_at, ?),
  last_error = NULL, updated_at = ? WHERE account_id = ?`, now, now, nowUTC(), accountID); err != nil {
		return fmt.Errorf("실행 기록을 마치지 못했다: %w", err)
	}
	return tx.Commit()
}

// FinishRunFailed는 실행을 'error' 또는 'cancelled'로 마친다.
func FinishRunFailed(ctx context.Context, db *sql.DB, accountID, runID int64, result string, endHeight int64, errText string) error {
	if result != "error" && result != "cancelled" {
		return fmt.Errorf("실행 결과가 올바르지 않다: %s", result)
	}
	if result == "error" && errText == "" {
		return errors.New("실행 오류 문구가 비어 있다")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("실행 기록을 마치지 못했다: %w", err)
	}
	defer tx.Rollback()
	now := nowNano()
	var e any
	if errText != "" {
		e = errText
	}
	if err := execOne(ctx, tx, `UPDATE sync_runs SET finished_at = ?, result = ?, end_height = ?, error = ? WHERE id = ? AND account_id = ?`,
		now, result, endHeight, e, runID, accountID); err != nil {
		return fmt.Errorf("실행 기록을 마치지 못했다: %w", err)
	}
	if result == "error" {
		if err := execOne(ctx, tx, `UPDATE sync_state SET last_error = ?, updated_at = ? WHERE account_id = ?`,
			errText, nowUTC(), accountID); err != nil { // updated_at은 4.1절 예외가 아니라 초 단위
			return fmt.Errorf("실행 기록을 마치지 못했다: %w", err)
		}
	}
	return tx.Commit()
}

// InterruptOpenRuns는 finished_at이 빈 실행 행을 모두 result = 'interrupted'로 고친다(PRD 6.5.9절, 6.5.12절).
// end_height에는 그 계정의 지금 cursor_height를 적는다. 한 트랜잭션이고, 고친 행 수를 돌려준다.
// 프로세스를 시작할 때 일꾼을 띄우기 전에 한 번 부른다.
func InterruptOpenRuns(ctx context.Context, db *sql.DB) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("끝나지 않은 실행을 고치지 못했다: %w", err)
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE sync_runs SET finished_at = ?, result = 'interrupted',
  end_height = (SELECT s.cursor_height FROM sync_state s WHERE s.account_id = sync_runs.account_id)
WHERE finished_at IS NULL`, nowNano())
	if err != nil {
		return 0, fmt.Errorf("끝나지 않은 실행을 고치지 못했다: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("끝나지 않은 실행을 고치지 못했다: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("끝나지 않은 실행을 고치지 못했다: %w", err)
	}
	return n, nil
}

// Run은 sync_runs 한 행이다.
type Run struct {
	ID, AccountID   int64
	Trigger         string
	StartedAt       string
	FinishedAt      *string
	Result          *string
	StartHeight     int64
	EndHeight       *int64
	Resumed         bool // DB는 INTEGER 0/1. API는 정수로 내보낸다
	ReorgRollbackTo *int64
	Passes          []Pass
	Error           *string
}

// ListRuns는 실행 기록을 새것부터 돌려준다. accountID가 nil이면 모든 계정.
func ListRuns(ctx context.Context, db *sql.DB, accountID *int64, limit int) ([]Run, error) {
	q := `SELECT r.id, r.account_id, r.trigger, r.started_at, r.finished_at, r.result, r.start_height,
  r.end_height, r.resumed, r.reorg_rollback_to, r.passes, r.error
FROM sync_runs r JOIN accounts a ON a.id = r.account_id WHERE a.deleting = 0`
	var args []any
	if accountID != nil {
		q += ` AND r.account_id = ?`
		args = append(args, *accountID)
	}
	q += ` ORDER BY r.id DESC`
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("실행 기록을 읽지 못했다: %w", err)
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var r Run
		var fin, res, errT sql.NullString
		var end, rb sql.NullInt64
		var resumed int
		var passes string
		if err := rows.Scan(&r.ID, &r.AccountID, &r.Trigger, &r.StartedAt, &fin, &res, &r.StartHeight,
			&end, &resumed, &rb, &passes, &errT); err != nil {
			return nil, fmt.Errorf("실행 기록을 읽지 못했다: %w", err)
		}
		if fin.Valid {
			r.FinishedAt = &fin.String
		}
		if res.Valid {
			r.Result = &res.String
		}
		if end.Valid {
			r.EndHeight = &end.Int64
		}
		if rb.Valid {
			r.ReorgRollbackTo = &rb.Int64
		}
		if errT.Valid {
			r.Error = &errT.String
		}
		r.Resumed = resumed != 0
		r.Passes = []Pass{}
		if err := json.Unmarshal([]byte(passes), &r.Passes); err != nil {
			return nil, fmt.Errorf("실행 기록의 passes를 읽지 못했다: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("실행 기록을 읽지 못했다: %w", err)
	}
	return out, nil
}

// LastRunResult는 계정의 가장 최근 실행의 result를 돌려준다. 끝나지 않았거나 실행이 없으면 nil.
func LastRunResult(ctx context.Context, db *sql.DB, accountID int64) (*string, error) {
	var res sql.NullString
	err := db.QueryRowContext(ctx, `SELECT result FROM sync_runs WHERE account_id = ? ORDER BY id DESC LIMIT 1`, accountID).Scan(&res)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("실행 기록을 읽지 못했다: %w", err)
	}
	if !res.Valid {
		return nil, nil
	}
	return &res.String, nil
}

// Recollecting은 재조직으로 r = -1이 돼 높이 0부터 다시 수집하는 중인지 돌려준다(PRD 6.5.6절).
// first_synced_at이 있고, reorg_rollback_to = -1인 가장 최근 실행이 있고,
// 그 실행의 id 이상인 실행 가운데 result = 'ok'인 것이 없으면 true다.
func Recollecting(ctx context.Context, db *sql.DB, accountID int64) (bool, error) {
	var yes bool
	err := db.QueryRowContext(ctx, `
SELECT EXISTS (SELECT 1 FROM sync_state WHERE account_id = ? AND first_synced_at IS NOT NULL)
  AND (SELECT m.id FROM (SELECT MAX(id) AS id FROM sync_runs WHERE account_id = ? AND reorg_rollback_to = -1) m) IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM sync_runs
      WHERE account_id = ? AND result = 'ok'
        AND id >= (SELECT MAX(id) FROM sync_runs WHERE account_id = ? AND reorg_rollback_to = -1))`,
		accountID, accountID, accountID, accountID).Scan(&yes)
	if err != nil {
		return false, fmt.Errorf("다시 수집 여부를 읽지 못했다: %w", err)
	}
	return yes, nil
}

// UTXO는 UTXO 목록의 한 행이다.
type UTXO struct {
	TxID               string
	Vout               int
	ValueSats          int64
	Address            string
	Branch, Index      int
	BlockHeight        *int64
	SpentByMempoolTxID *string
	LockedByDraftID    *int64 // draft_inputs의 active = 1 행이 있으면 그 초안 번호
}

// ListUTXOs는 아직 쓰지 않은 출력과 멤풀이 쓰는 중인 출력을 돌려준다(PRD 5.4절 순서).
func ListUTXOs(ctx context.Context, db *sql.DB, accountID int64) ([]UTXO, error) {
	return listUTXOs(ctx, db, accountID)
}

// queryer는 *sql.DB와 *sql.Tx가 함께 만족한다.
type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// utxoSelect는 UTXO 행을 읽는 SELECT와 FROM이다. 초안이 잡은 출력(active = 1)은 부분 유일 색인 덕에 많아야 한 행이다.
const utxoSelect = `SELECT u.txid, u.vout, u.value_sats, u.address, u.branch, u.idx, u.block_height, s.spend_txid,
  (SELECT di.draft_id FROM draft_inputs di WHERE di.account_id = u.account_id AND di.txid = u.txid AND di.vout = u.vout AND di.active = 1)
FROM utxos u LEFT JOIN spends s ON s.account_id = u.account_id AND s.prev_txid = u.txid AND s.prev_vout = u.vout
`

func scanUTXOs(rows *sql.Rows) ([]UTXO, error) {
	defer rows.Close()
	out := []UTXO{}
	for rows.Next() {
		var u UTXO
		var h, lock sql.NullInt64
		var sp sql.NullString
		if err := rows.Scan(&u.TxID, &u.Vout, &u.ValueSats, &u.Address, &u.Branch, &u.Index, &h, &sp, &lock); err != nil {
			return nil, fmt.Errorf("UTXO를 읽지 못했다: %w", err)
		}
		if h.Valid {
			u.BlockHeight = &h.Int64
		}
		if sp.Valid {
			u.SpentByMempoolTxID = &sp.String
		}
		if lock.Valid {
			u.LockedByDraftID = &lock.Int64
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("UTXO를 읽지 못했다: %w", err)
	}
	return out, nil
}

func listUTXOs(ctx context.Context, db queryer, accountID int64) ([]UTXO, error) {
	rows, err := db.QueryContext(ctx, utxoSelect+`WHERE u.account_id = ? AND (s.prev_txid IS NULL OR s.block_height IS NULL)
ORDER BY (u.block_height IS NOT NULL), u.block_height DESC, u.txid, u.vout`, accountID)
	if err != nil {
		return nil, fmt.Errorf("UTXO를 읽지 못했다: %w", err)
	}
	return scanUTXOs(rows)
}

// ListBelowAtCursor는 아직 쓰지 않은 출력(spends 행이 없는 것, 4.3절) 가운데 value_sats가 limit 미만인 것을
// 금액이 큰 순, 같으면 txid, vout 오름차순으로 돌려준다. cursor_height와 같은 시점이다.
func ListBelowAtCursor(ctx context.Context, db *sql.DB, accountID, limit int64) (int64, []UTXO, error) {
	return readAtCursor(ctx, db, accountID, func(ctx context.Context, q queryer, id int64) ([]UTXO, error) {
		rows, err := q.QueryContext(ctx, utxoSelect+`WHERE u.account_id = ? AND s.prev_txid IS NULL AND u.value_sats < ?
ORDER BY u.value_sats DESC, u.txid, u.vout`, id, limit)
		if err != nil {
			return nil, fmt.Errorf("UTXO를 읽지 못했다: %w", err)
		}
		return scanUTXOs(rows)
	})
}

// ListReusedAtCursor는 utxos 행이 (쓴 것 포함) 둘 이상인 주소의 아직 쓰지 않은 출력을 돌려준다. 주소별로
// 모으는 일과 순서는 부르는 쪽 몫이다. 순서는 주소, 금액이 큰 순, txid, vout이다.
func ListReusedAtCursor(ctx context.Context, db *sql.DB, accountID int64) (int64, []UTXO, error) {
	return readAtCursor(ctx, db, accountID, func(ctx context.Context, q queryer, id int64) ([]UTXO, error) {
		rows, err := q.QueryContext(ctx, utxoSelect+`WHERE u.account_id = ? AND s.prev_txid IS NULL
  AND (SELECT count(*) FROM utxos x WHERE x.account_id = u.account_id AND x.address = u.address) >= 2
ORDER BY u.address, u.value_sats DESC, u.txid, u.vout`, id)
		if err != nil {
			return nil, fmt.Errorf("UTXO를 읽지 못했다: %w", err)
		}
		return scanUTXOs(rows)
	})
}

// TxRow는 거래 목록의 한 행이다.
type TxRow struct {
	TxID                            string
	TxTime                          int64 // 거래 시각(유닉스 초). txTimeExpr을 보라
	BlockHeight                     *int64
	BlockHash                       *string
	BlockTime                       *int64
	ReceivedSats, SentSats, NetSats int64
	FeeSats                         *int64
}

// Category는 sent==0이면 "incoming", 아니면 "outgoing"이다.
func (t TxRow) Category() string {
	if t.SentSats == 0 {
		return "incoming"
	}
	return "outgoing"
}

// InternalMove는 출금이고 수수료를 알며 net이 -fee인 거래다.
func (t TxRow) InternalMove() bool {
	return t.Category() == "outgoing" && t.FeeSats != nil && t.NetSats == -*t.FeeSats
}

// FeePaidBySender는 sent==0인 거래다.
func (t TxRow) FeePaidBySender() bool { return t.SentSats == 0 }

// txTimeExpr은 transactions t 한 행의 «거래 시각»(유닉스 초)이다(PRD 5.4절).
// 거래를 요청한 시점에 가장 가까운 값으로, 이 앱이 전파한 시각, 처음 본 시각(first_seen_at),
// 블록 시각 가운데 가장 이른 것이다. 멤풀에서 먼저 본 거래는 처음 본 시각이,
// 동기화로 뒤늦게 받은 옛 거래는 블록 시각이 된다.
const txTimeExpr = `MIN(COALESCE(t.block_time, 9223372036854775807),
  COALESCE(CAST(strftime('%s', t.first_seen_at) AS INTEGER), 9223372036854775807),
  COALESCE((SELECT MIN(CAST(strftime('%s', d.broadcast_at) AS INTEGER)) FROM drafts d
    WHERE d.account_id = t.account_id AND d.txid = t.txid AND d.broadcast_at IS NOT NULL), 9223372036854775807))`

// txOrder는 거래 시각이 늦은 순, 같으면 미확인 먼저, 높이 큰 순, 거래 ID 순이다.
const txOrder = `tx_time DESC, (t.block_height IS NOT NULL), t.block_height DESC, t.txid`

// ListTransactions는 거래 묶음을 5.4절 순서로 돌려준다.
func ListTransactions(ctx context.Context, db *sql.DB, accountID int64) ([]TxRow, error) {
	return listTransactions(ctx, db, accountID)
}

func listTransactions(ctx context.Context, db queryer, accountID int64) ([]TxRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT t.txid, t.block_height, t.block_hash, t.block_time, t.received_sats, t.sent_sats, t.net_sats, t.fee_sats,
  `+txTimeExpr+` AS tx_time
FROM transactions t WHERE t.account_id = ?
ORDER BY `+txOrder, accountID)
	if err != nil {
		return nil, fmt.Errorf("거래를 읽지 못했다: %w", err)
	}
	defer rows.Close()
	out := []TxRow{}
	for rows.Next() {
		var t TxRow
		var h, bt, fee sql.NullInt64
		var bh sql.NullString
		if err := rows.Scan(&t.TxID, &h, &bh, &bt, &t.ReceivedSats, &t.SentSats, &t.NetSats, &fee, &t.TxTime); err != nil {
			return nil, fmt.Errorf("거래를 읽지 못했다: %w", err)
		}
		if h.Valid {
			t.BlockHeight = &h.Int64
		}
		if bh.Valid {
			t.BlockHash = &bh.String
		}
		if bt.Valid {
			t.BlockTime = &bt.Int64
		}
		if fee.Valid {
			t.FeeSats = &fee.Int64
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("거래를 읽지 못했다: %w", err)
	}
	return out, nil
}

// readAtCursor는 읽기 트랜잭션 하나에서 계정의 cursor_height와 행을 함께 읽는다.
// 계정이 없으면 ErrNotFound다.
func readAtCursor[T any](ctx context.Context, db *sql.DB, accountID int64,
	list func(context.Context, queryer, int64) ([]T, error)) (int64, []T, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, nil, fmt.Errorf("읽기를 시작하지 못했다: %w", err)
	}
	defer tx.Rollback()
	var cursor int64
	err = tx.QueryRowContext(ctx, `SELECT s.cursor_height FROM sync_state s JOIN accounts a ON a.id = s.account_id
WHERE s.account_id = ? AND a.deleting = 0`, accountID).Scan(&cursor)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil, ErrNotFound
	}
	if err != nil {
		return 0, nil, fmt.Errorf("체크포인트를 읽지 못했다: %w", err)
	}
	rows, err := list(ctx, tx, accountID)
	if err != nil {
		return 0, nil, err
	}
	return cursor, rows, nil
}

// ListUTXOsAtCursor는 ListUTXOs의 행과 같은 시점의 cursor_height를 함께 돌려준다.
func ListUTXOsAtCursor(ctx context.Context, db *sql.DB, accountID int64) (int64, []UTXO, error) {
	return readAtCursor(ctx, db, accountID, listUTXOs)
}

// ListTransactionsAtCursor는 ListTransactions의 행과 같은 시점의 cursor_height를 함께 돌려준다.
func ListTransactionsAtCursor(ctx context.Context, db *sql.DB, accountID int64) (int64, []TxRow, error) {
	return readAtCursor(ctx, db, accountID, listTransactions)
}

// Anchor는 sync_anchors 한 행이다.
type Anchor struct {
	Height int64
	Hash   string
}

// ListAnchors는 계정의 기준점을 높이가 높은 것부터 돌려준다(PRD 6.5.6절).
func ListAnchors(ctx context.Context, db *sql.DB, accountID int64) ([]Anchor, error) {
	rows, err := db.QueryContext(ctx, `SELECT height, block_hash FROM sync_anchors WHERE account_id = ? ORDER BY height DESC`, accountID)
	if err != nil {
		return nil, fmt.Errorf("기준점을 읽지 못했다: %w", err)
	}
	defer rows.Close()
	out := []Anchor{}
	for rows.Next() {
		var a Anchor
		if err := rows.Scan(&a.Height, &a.Hash); err != nil {
			return nil, fmt.Errorf("기준점을 읽지 못했다: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("기준점을 읽지 못했다: %w", err)
	}
	return out, nil
}

// Rollback은 재조직으로 높이 r까지 되돌린다(PRD 6.5.6절). 한 트랜잭션이다.
// r이 -1이면 그 계정의 출력, 지출, 거래, 기준점을 모두 지우고 hash는 쓰지 않는다.
// keep_end, window_end, pending_keep, first_synced_at은 건드리지 않는다.
func Rollback(ctx context.Context, db *sql.DB, accountID, runID, r int64, hash string) error {
	wrap := func(err error) error { return fmt.Errorf("되돌리지 못했다: %w", err) }
	if r < -1 || (r >= 0 && hash == "") {
		return wrap(errors.New("되돌릴 높이나 해시가 올바르지 않다"))
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return wrap(err)
	}
	defer tx.Rollback()

	// 지우기 전에 다시 계산할 거래 ID를 모은다.
	cond := `account_id = ? AND (block_height > ? OR block_height IS NULL)`
	var txids []string
	seen := map[string]bool{}
	for _, q := range []string{
		`SELECT txid FROM utxos WHERE ` + cond,
		`SELECT spend_txid FROM spends WHERE ` + cond,
		`SELECT txid FROM transactions WHERE ` + cond,
	} {
		rows, err := tx.QueryContext(ctx, q, accountID, r)
		if err != nil {
			return wrap(err)
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return wrap(err)
			}
			if !seen[id] {
				seen[id] = true
				txids = append(txids, id)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return wrap(err)
		}
	}

	for _, tb := range []string{"utxos", "spends"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+tb+` WHERE `+cond, accountID, r); err != nil {
			return wrap(err)
		}
	}
	if r < 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM transactions WHERE account_id = ?`, accountID); err != nil {
			return wrap(err)
		}
	} else if _, err := tx.ExecContext(ctx, `DELETE FROM transactions WHERE `+cond, accountID, r); err != nil {
		return wrap(err)
	}
	for _, id := range txids {
		if err := RecomputeTx(ctx, tx, accountID, id, nil); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE addresses SET used = CASE WHEN EXISTS
  (SELECT 1 FROM utxos u WHERE u.account_id = addresses.account_id AND u.address = addresses.address) THEN 1 ELSE 0 END
WHERE account_id = ?`, accountID); err != nil {
		return wrap(err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sync_anchors WHERE account_id = ? AND height > ?`, accountID, r); err != nil {
		return wrap(err)
	}

	var h any
	if r >= 0 {
		h = hash
	}
	now := nowUTC()
	if err := execOne(ctx, tx, `UPDATE sync_state SET cursor_height = ?, cursor_hash = ?,
  bf_target_height = CASE WHEN bf_target_height IS NULL THEN NULL ELSE min(bf_target_height, ?) END,
  bf_cursor_height = CASE WHEN bf_cursor_height IS NULL THEN NULL ELSE min(bf_cursor_height, ?) END,
  updated_at = ? WHERE account_id = ?`, r, h, r, r, now, accountID); err != nil {
		return wrap(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sync_state SET bf_from_0 = NULL, bf_to_0 = NULL, bf_from_1 = NULL,
  bf_to_1 = NULL, bf_cursor_height = NULL, bf_target_height = NULL
WHERE account_id = ? AND bf_target_height IS NOT NULL AND COALESCE(bf_cursor_height, -1) >= bf_target_height`, accountID); err != nil {
		return wrap(err)
	}
	if err := execOne(ctx, tx, `UPDATE sync_runs SET reorg_rollback_to = CASE WHEN reorg_rollback_to IS NULL THEN ? ELSE MIN(reorg_rollback_to, ?) END
  WHERE id = ? AND account_id = ?`, r, r, runID, accountID); err != nil {
		return wrap(err)
	}
	if err := tx.Commit(); err != nil {
		return wrap(err)
	}
	return nil
}

// RecentTx는 대시보드의 최근 거래 한 줄이다(PRD 5.4절). 계정의 거래 묶음 하나가 한 줄이다.
type RecentTx struct {
	AccountID    int64
	AccountLabel string
	TxID         string
	BlockHeight  *int64
	NetSats      int64
	TxTime       int64 // 거래 시각(유닉스 초). txTimeExpr을 보라
}

// ListRecentTransactions는 deleting=0인 모든 계정의 거래 묶음을 거래 시각이 늦은 순(같으면 미확인 먼저,
// 높이 큰 순, 거래 ID 오름차순, 계정 ID 오름차순)으로 줄 세운 앞의 limit개를 돌려준다.
func ListRecentTransactions(ctx context.Context, db *sql.DB, limit int) ([]RecentTx, error) {
	rows, err := db.QueryContext(ctx, `SELECT t.account_id, a.label, t.txid, t.block_height, t.net_sats, `+txTimeExpr+` AS tx_time
FROM transactions t JOIN accounts a ON a.id = t.account_id
WHERE a.deleting = 0
ORDER BY `+txOrder+`, t.account_id
LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("최근 거래를 읽지 못했다: %w", err)
	}
	defer rows.Close()
	out := []RecentTx{}
	for rows.Next() {
		var r RecentTx
		var h sql.NullInt64
		if err := rows.Scan(&r.AccountID, &r.AccountLabel, &r.TxID, &h, &r.NetSats, &r.TxTime); err != nil {
			return nil, fmt.Errorf("최근 거래를 읽지 못했다: %w", err)
		}
		if h.Valid {
			r.BlockHeight = &h.Int64
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("최근 거래를 읽지 못했다: %w", err)
	}
	return out, nil
}

// SetPendingKeep은 pending_keep_b = max(COALESCE(pending_keep_b, -1), index)를 한 문장으로 저장한다(PRD 6.5.10절).
// 주소 체인 b는 0 또는 1이다. 계정의 sync_state 행이 없으면 ErrNotFound.
func SetPendingKeep(ctx context.Context, db *sql.DB, accountID int64, branch, index int) error {
	var q string
	switch branch {
	case 0:
		q = `UPDATE sync_state SET pending_keep_0 = max(COALESCE(pending_keep_0, -1), ?), updated_at = ? WHERE account_id = ?`
	case 1:
		q = `UPDATE sync_state SET pending_keep_1 = max(COALESCE(pending_keep_1, -1), ?), updated_at = ? WHERE account_id = ?`
	default:
		return fmt.Errorf("주소 체인이 0이나 1이 아니다")
	}
	res, err := db.ExecContext(ctx, q, index, nowUTC(), accountID)
	if err != nil {
		return fmt.Errorf("보관 범위 요청을 저장하지 못했다: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("보관 범위 요청을 저장하지 못했다: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// PendingKeepResult는 6.5.3절 3단계를 적용하는 입력이다.
type PendingKeepResult struct {
	AccountID    int64
	Seen         [2]*int // 실행 시작 때 읽은 pending_keep. 이 값과 같을 때만 비운다
	KeepEnd      [2]int
	WindowEnd    [2]int
	NewAddresses []NewAddress
	Backfill     *Backfill // nil이면 bf_*를 건드리지 않는다
}

// ApplyPendingKeep은 한 트랜잭션으로 keep_end와 window_end를 늘리고, 늘어난 번호의 주소를 주소 표에 더하고
// (used는 지금 utxos 기준), 되짚기 상태를 적고, pending_keep_b를 «읽은 값과 같을 때만» NULL로 비운다.
// 그사이 SetPendingKeep이 더 큰 값을 넣었으면 남아 다음 실행이 반영한다.
func ApplyPendingKeep(ctx context.Context, db *sql.DB, p PendingKeepResult) error {
	wrap := func(err error) error { return fmt.Errorf("보관 범위 요청을 반영하지 못했다: %w", err) }
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return wrap(err)
	}
	defer tx.Rollback()
	now := nowUTC()
	if err := insertNewAddresses(ctx, tx, p.AccountID, p.NewAddresses, now); err != nil {
		return err
	}
	for _, a := range p.NewAddresses {
		if _, err := tx.ExecContext(ctx, `UPDATE addresses SET used = CASE WHEN EXISTS
  (SELECT 1 FROM utxos u WHERE u.account_id = addresses.account_id AND u.address = addresses.address) THEN 1 ELSE 0 END
WHERE account_id = ? AND branch = ? AND idx = ?`, p.AccountID, a.Branch, a.Index); err != nil {
			return wrap(err)
		}
	}
	if err := execOne(ctx, tx, `UPDATE sync_state SET
  keep_end_0 = max(keep_end_0, ?), keep_end_1 = max(keep_end_1, ?),
  window_end_0 = max(window_end_0, ?), window_end_1 = max(window_end_1, ?),
  updated_at = ? WHERE account_id = ?`,
		p.KeepEnd[0], p.KeepEnd[1], p.WindowEnd[0], p.WindowEnd[1], now, p.AccountID); err != nil {
		return wrap(err)
	}
	if bf := p.Backfill; bf != nil {
		if err := execOne(ctx, tx, `UPDATE sync_state SET bf_from_0 = ?, bf_to_0 = ?, bf_from_1 = ?, bf_to_1 = ?,
  bf_cursor_height = ?, bf_target_height = ? WHERE account_id = ?`,
			nullInt(bf.From[0]), nullInt(bf.To[0]), nullInt(bf.From[1]), nullInt(bf.To[1]),
			bf.CursorHeight, bf.TargetHeight, p.AccountID); err != nil {
			return wrap(err)
		}
	}
	clear := [2]string{
		`UPDATE sync_state SET pending_keep_0 = NULL WHERE account_id = ? AND pending_keep_0 = ?`,
		`UPDATE sync_state SET pending_keep_1 = NULL WHERE account_id = ? AND pending_keep_1 = ?`,
	}
	for b := 0; b < 2; b++ {
		if p.Seen[b] == nil {
			continue
		}
		if _, err := tx.ExecContext(ctx, clear[b], p.AccountID, *p.Seen[b]); err != nil {
			return wrap(err)
		}
	}
	if err := tx.Commit(); err != nil {
		return wrap(err)
	}
	return nil
}

// DataStamp는 화면에 보이는 동기화 결과(출력, 지출, 거래 묶음, 수수료, 주소 사용, 초안 상태)가 바뀌었는지
// 알아보는 짧은 지문이다. 값 자체는 뜻이 없고 바뀌었는지만 본다. 금액과 거래 ID는 담지 않는다.
func DataStamp(ctx context.Context, db *sql.DB) (string, error) {
	var s string
	err := db.QueryRowContext(ctx, `SELECT
  (SELECT count(*) || ':' || total(COALESCE(block_height, -1)) FROM utxos) || '/' ||
  (SELECT count(*) || ':' || total(COALESCE(block_height, -1)) FROM spends) || '/' ||
  (SELECT count(*) || ':' || total(COALESCE(block_height, -1)) || ':' || count(fee_sats) FROM transactions) || '/' ||
  (SELECT count(*) FROM addresses WHERE used = 1) || '/' ||
  (SELECT count(*) || ':' || total(id) || ':' || COALESCE(group_concat(status, ''), '') FROM drafts)`).Scan(&s)
	if err != nil {
		return "", fmt.Errorf("데이터 지문을 읽지 못했다: %w", err)
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return strconv.FormatUint(h.Sum64(), 36), nil
}
