package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	// ErrNotFound는 계정이 없거나 지우는 중(deleting=1)일 때 돌려준다.
	ErrNotFound = errors.New("계정이 없다")
	// ErrDuplicate는 (network, xpub, script_type)이 같은 계정이 이미 있을 때 돌려준다.
	ErrDuplicate = errors.New("이미 등록한 계정이다")
)

// FirstAddressCount는 등록할 때 주소 체인마다 넣는 주소 수다(PRD 6.4.2절 8단계).
const FirstAddressCount = 10

func nowUTC() string { return time.Now().UTC().Format(time.RFC3339) }

// NewAccount는 등록할 계정의 값이다.
type NewAccount struct {
	Network           string
	Label             string
	ScriptType        string
	Xpub              string
	MasterFingerprint string
	AccountPath       string
	DescExternal      string
	DescInternal      string
}

// InsertAccount는 한 트랜잭션으로 accounts 1행, addresses 20행, sync_state 1행을 넣고 새 ID를 돌려준다.
// external과 internal은 0~9번 주소 10개씩이다.
func InsertAccount(ctx context.Context, db *sql.DB, a NewAccount, external, internal []string) (int64, error) {
	if len(external) != FirstAddressCount || len(internal) != FirstAddressCount {
		return 0, fmt.Errorf("첫 주소는 주소 체인마다 %d개여야 한다", FirstAddressCount)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("계정을 저장하지 못했다: %w", err)
	}
	defer tx.Rollback()
	now := nowUTC()
	res, err := tx.ExecContext(ctx, `INSERT INTO accounts(label, network, script_type, xpub, master_fingerprint,
  account_path, desc_external, desc_internal, deleting, created_at, updated_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
		a.Label, a.Network, a.ScriptType, a.Xpub, a.MasterFingerprint, a.AccountPath,
		a.DescExternal, a.DescInternal, now, now)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed: accounts.") {
			return 0, ErrDuplicate
		}
		return 0, fmt.Errorf("계정을 저장하지 못했다: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("계정을 저장하지 못했다: %w", err)
	}
	for branch, list := range [][]string{external, internal} {
		for idx, addr := range list {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO addresses(account_id, branch, idx, address, used, created_at) VALUES(?, ?, ?, ?, 0, ?)`,
				id, branch, idx, addr, now); err != nil {
				return 0, fmt.Errorf("주소를 저장하지 못했다: %w", err)
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sync_state(account_id, updated_at) VALUES(?, ?)`, id, now); err != nil {
		return 0, fmt.Errorf("동기화 상태를 저장하지 못했다: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("계정을 저장하지 못했다: %w", err)
	}
	return id, nil
}

// FindAccountByKey는 (network, xpub, script_type)이 같은 계정을 찾는다. deleting=1인 행도 찾는다.
func FindAccountByKey(ctx context.Context, db *sql.DB, network, xpub, scriptType string) (id int64, label string, deleting bool, found bool, err error) {
	var d int
	err = db.QueryRowContext(ctx,
		`SELECT id, label, deleting FROM accounts WHERE network = ? AND xpub = ? AND script_type = ?`,
		network, xpub, scriptType).Scan(&id, &label, &d)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, false, nil
	}
	if err != nil {
		return 0, "", false, false, fmt.Errorf("계정을 찾지 못했다: %w", err)
	}
	return id, label, d == 1, true, nil
}

// Balance는 4.3절대로 계산한 잔액이다(sats).
type Balance struct {
	ConfirmedSats   int64
	UnconfirmedSats int64
	TotalSats       int64
}

// Account는 계정 객체(PRD 5.5절)를 만드는 데 필요한 값이다.
// LastUsed*는 사용한 주소가 없으면 nil이다. 시각과 해시 열이 NULL이면 nil이다.
type Account struct {
	ID                int64
	Label             string
	Network           string
	ScriptType        string
	Xpub              string
	MasterFingerprint string
	AccountPath       string
	DescExternal      string
	DescInternal      string
	CreatedAt         string
	UpdatedAt         string

	CursorHeight  int64
	CursorHash    *string
	KeepEnd0      int
	KeepEnd1      int
	WindowEnd0    int
	WindowEnd1    int
	FirstSyncedAt *string
	LastSyncedAt  *string
	LastError     *string

	LastUsed0 *int
	LastUsed1 *int

	Balance Balance
}

const accountSelect = `SELECT a.id, a.label, a.network, a.script_type, a.xpub, a.master_fingerprint, a.account_path,
  a.desc_external, a.desc_internal, a.created_at, a.updated_at,
  s.cursor_height, s.cursor_hash, s.keep_end_0, s.keep_end_1, s.window_end_0, s.window_end_1,
  s.first_synced_at, s.last_synced_at, s.last_error,
  (SELECT max(i) FROM (SELECT u.idx AS i FROM utxos u WHERE u.account_id = a.id AND u.branch = 0
    UNION ALL SELECT ad.idx FROM spends sp JOIN addresses ad ON ad.account_id = sp.account_id AND ad.address = sp.address
    WHERE sp.account_id = a.id AND ad.branch = 0)),
  (SELECT max(i) FROM (SELECT u.idx AS i FROM utxos u WHERE u.account_id = a.id AND u.branch = 1
    UNION ALL SELECT ad.idx FROM spends sp JOIN addresses ad ON ad.account_id = sp.account_id AND ad.address = sp.address
    WHERE sp.account_id = a.id AND ad.branch = 1))
FROM accounts a JOIN sync_state s ON s.account_id = a.id`

type rowScanner interface{ Scan(dest ...any) error }

func scanAccount(r rowScanner) (Account, error) {
	var a Account
	var hash, first, last, lerr sql.NullString
	var u0, u1 sql.NullInt64
	err := r.Scan(&a.ID, &a.Label, &a.Network, &a.ScriptType, &a.Xpub, &a.MasterFingerprint, &a.AccountPath,
		&a.DescExternal, &a.DescInternal, &a.CreatedAt, &a.UpdatedAt,
		&a.CursorHeight, &hash, &a.KeepEnd0, &a.KeepEnd1, &a.WindowEnd0, &a.WindowEnd1,
		&first, &last, &lerr, &u0, &u1)
	if err != nil {
		return Account{}, err
	}
	strp := func(n sql.NullString) *string {
		if !n.Valid {
			return nil
		}
		v := n.String
		return &v
	}
	intp := func(n sql.NullInt64) *int {
		if !n.Valid {
			return nil
		}
		v := int(n.Int64)
		return &v
	}
	a.CursorHash, a.FirstSyncedAt, a.LastSyncedAt, a.LastError = strp(hash), strp(first), strp(last), strp(lerr)
	a.LastUsed0, a.LastUsed1 = intp(u0), intp(u1)
	return a, nil
}

// ListAccounts는 deleting=0인 계정을 id 오름차순으로 돌려준다.
func ListAccounts(ctx context.Context, db *sql.DB) ([]Account, error) {
	rows, err := db.QueryContext(ctx, accountSelect+` WHERE a.deleting = 0 ORDER BY a.id`)
	if err != nil {
		return nil, fmt.Errorf("계정 목록을 읽지 못했다: %w", err)
	}
	defer rows.Close()
	list := []Account{}
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, fmt.Errorf("계정 목록을 읽지 못했다: %w", err)
		}
		list = append(list, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("계정 목록을 읽지 못했다: %w", err)
	}
	rows.Close() // 연결이 하나뿐이라 잔액 조회 전에 닫는다.
	for i := range list {
		if list[i].Balance, err = AccountBalance(ctx, db, list[i].ID); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// GetAccount는 계정 하나를 읽는다. 없거나 deleting=1이면 ErrNotFound다.
func GetAccount(ctx context.Context, db *sql.DB, id int64) (Account, error) {
	a, err := scanAccount(db.QueryRowContext(ctx, accountSelect+` WHERE a.id = ? AND a.deleting = 0`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	if err != nil {
		return Account{}, fmt.Errorf("계정을 읽지 못했다: %w", err)
	}
	if a.Balance, err = AccountBalance(ctx, db, id); err != nil {
		return Account{}, err
	}
	return a, nil
}

// AccountBalance는 utxos와 spends에서 잔액을 계산한다(PRD 4.3절).
// 쓴 출력(멤풀이 쓰는 중인 것 포함)은 뺀다. 확정은 block_height가 있는 것, 미확인은 NULL인 것이다.
func AccountBalance(ctx context.Context, db *sql.DB, accountID int64) (Balance, error) {
	var b Balance
	err := db.QueryRowContext(ctx, `SELECT
  COALESCE(SUM(CASE WHEN u.block_height IS NOT NULL THEN u.value_sats END), 0),
  COALESCE(SUM(CASE WHEN u.block_height IS NULL THEN u.value_sats END), 0)
FROM utxos u
WHERE u.account_id = ? AND NOT EXISTS (
  SELECT 1 FROM spends p WHERE p.account_id = u.account_id AND p.prev_txid = u.txid AND p.prev_vout = u.vout)`,
		accountID).Scan(&b.ConfirmedSats, &b.UnconfirmedSats)
	if err != nil {
		return Balance{}, fmt.Errorf("잔액을 계산하지 못했다: %w", err)
	}
	b.TotalSats = b.ConfirmedSats + b.UnconfirmedSats
	return b, nil
}

// AddressRow는 addresses 표의 한 행(5.5절 주소 API)이다.
type AddressRow struct {
	Index   int
	Address string
	Used    bool
}

// ListAddresses는 계정의 branch(0 입금, 1 잔돈) 주소를 번호 오름차순으로 돌려준다.
func ListAddresses(ctx context.Context, db *sql.DB, accountID int64, branch int) ([]AddressRow, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT idx, address, used FROM addresses WHERE account_id = ? AND branch = ? ORDER BY idx`, accountID, branch)
	if err != nil {
		return nil, fmt.Errorf("주소를 읽지 못했다: %w", err)
	}
	defer rows.Close()
	list := []AddressRow{}
	for rows.Next() {
		var r AddressRow
		var used int
		if err := rows.Scan(&r.Index, &r.Address, &used); err != nil {
			return nil, fmt.Errorf("주소를 읽지 못했다: %w", err)
		}
		r.Used = used == 1
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("주소를 읽지 못했다: %w", err)
	}
	return list, nil
}

// MarkDeleting은 deleting=0인 계정을 1로 표시한다(6.4.7절 1단계). 없거나 이미 1이면 ErrNotFound다.
func MarkDeleting(ctx context.Context, db *sql.DB, id int64) error {
	return setDeleting(ctx, db, id, 1)
}

// UnmarkDeleting은 deleting=1인 계정을 0으로 되돌린다(삭제 실패 때).
func UnmarkDeleting(ctx context.Context, db *sql.DB, id int64) error {
	return setDeleting(ctx, db, id, 0)
}

func setDeleting(ctx context.Context, db *sql.DB, id int64, to int) error {
	res, err := db.ExecContext(ctx, `UPDATE accounts SET deleting = ?, updated_at = ? WHERE id = ? AND deleting = ?`,
		to, nowUTC(), id, 1-to)
	if err != nil {
		return fmt.Errorf("계정 표시를 바꾸지 못했다: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("계정 표시를 바꾸지 못했다: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteAccount는 한 트랜잭션으로 accounts 행을 지운다(6.4.7절 3단계). 관련 행은 ON DELETE CASCADE로 지워진다.
// 없으면 ErrNotFound다.
func DeleteAccount(ctx context.Context, db *sql.DB, id int64) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("계정을 지우지 못했다: %w", err)
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM accounts WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("계정을 지우지 못했다: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("계정을 지우지 못했다: %w", err)
	} else if n == 0 {
		return ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("계정을 지우지 못했다: %w", err)
	}
	return nil
}

// CountAddresses는 주소 체인의 0번부터 keepEnd번까지 주소 표의 행 수다.
func CountAddresses(ctx context.Context, db *sql.DB, accountID int64, branch, keepEnd int) (int, error) {
	var n int
	err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM addresses WHERE account_id = ? AND branch = ? AND idx <= ?`, accountID, branch, keepEnd).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("주소를 읽지 못했다: %w", err)
	}
	return n, nil
}

// ListAddressesPage는 주소 체인의 0번부터 keepEnd번까지 가운데 offset번째부터 limit개를 번호 오름차순으로 돌려준다.
func ListAddressesPage(ctx context.Context, db *sql.DB, accountID int64, branch, keepEnd, limit, offset int) ([]AddressRow, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT idx, address, used FROM addresses WHERE account_id = ? AND branch = ? AND idx <= ? ORDER BY idx LIMIT ? OFFSET ?`,
		accountID, branch, keepEnd, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("주소를 읽지 못했다: %w", err)
	}
	defer rows.Close()
	list := []AddressRow{}
	for rows.Next() {
		var r AddressRow
		var used int
		if err := rows.Scan(&r.Index, &r.Address, &used); err != nil {
			return nil, fmt.Errorf("주소를 읽지 못했다: %w", err)
		}
		r.Used = used == 1
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("주소를 읽지 못했다: %w", err)
	}
	return list, nil
}

// AddressInfo는 주소 표에서 찾은 주소 하나와 그 주소의 아직 쓰지 않은 출력(4.3절)의 수와 합이다.
type AddressInfo struct {
	Branch, Index int
	Used          bool
	UnspentCount  int
	UnspentSats   int64
}

// FindAddress는 계정의 주소 표에서 주소를 찾는다. 없으면 found가 false다.
func FindAddress(ctx context.Context, db *sql.DB, accountID int64, address string) (info AddressInfo, found bool, err error) {
	var used int
	err = db.QueryRowContext(ctx,
		`SELECT branch, idx, used FROM addresses WHERE account_id = ? AND address = ?`, accountID, address).
		Scan(&info.Branch, &info.Index, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return AddressInfo{}, false, nil
	}
	if err != nil {
		return AddressInfo{}, false, fmt.Errorf("주소를 읽지 못했다: %w", err)
	}
	info.Used = used == 1
	err = db.QueryRowContext(ctx,
		`SELECT count(*), COALESCE(sum(u.value_sats), 0) FROM utxos u
		 WHERE u.account_id = ? AND u.address = ?
		   AND NOT EXISTS (SELECT 1 FROM spends s WHERE s.account_id = u.account_id AND s.prev_txid = u.txid AND s.prev_vout = u.vout)`,
		accountID, address).Scan(&info.UnspentCount, &info.UnspentSats)
	if err != nil {
		return AddressInfo{}, false, fmt.Errorf("주소의 출력을 읽지 못했다: %w", err)
	}
	return info, true, nil
}

// VacuumInto는 DB의 일관된 사본을 dest에 만든다(PRD 6.12.2절). dest는 없는 파일이어야 한다.
func VacuumInto(ctx context.Context, db *sql.DB, dest string) error {
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, dest); err != nil {
		return fmt.Errorf("DB 사본을 만들지 못했다: %w", err)
	}
	return nil
}
