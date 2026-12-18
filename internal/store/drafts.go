package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
)

var (
	// ErrDraftConflict는 다른 초안이 같은 UTXO를 이미 잡았을 때 돌려준다(PRD 6.7.4절 7단계, 호출자는 409).
	ErrDraftConflict = errors.New("다른 초안이 같은 UTXO를 잡았다")
	// ErrUTXONotSpendable은 저장하는 순간 입력이 6.7.2절 조건(쓰지 않음, 확정, 멤풀이 쓰는 중이 아님,
	// 전파한 초안의 입력이 아님)을 더는 만족하지 않을 때 돌려준다(동기화가 그사이 지출을 반영한 경우 등).
	ErrUTXONotSpendable = errors.New("쓸 수 없는 UTXO가 있다")
	// ErrDraftNotFound는 초안이 없거나 계정이 지우는 중(deleting=1)일 때 돌려준다.
	ErrDraftNotFound = errors.New("초안이 없다")
	// ErrDraftBroadcast는 전파한 초안을 지우려 할 때 돌려준다(호출자는 409).
	ErrDraftBroadcast = errors.New("전파한 초안이다")
)

// Outpoint는 UTXO 하나를 가리킨다.
type Outpoint struct {
	TxID string
	Vout int
}

// UnconfirmedHeight는 미확인 출력의 BlockHeight 자리에 두는 값이다. 높이 오름차순으로 줄 세우면 맨 뒤로 간다.
const UnconfirmedHeight = math.MaxInt64

// SpendableUTXO는 6.7.2절을 만족하는 출력이다. 미확인(내 거래가 돌려준 잔돈)이면 Unconfirmed가 참이고
// BlockHeight는 UnconfirmedHeight다.
type SpendableUTXO struct {
	TxID          string
	Vout          int
	ValueSats     int64
	Address       string
	Branch, Index int
	BlockHeight   int64
	Unconfirmed   bool
}

// spendableCond는 utxos u에 붙이는 6.7.2절 조건이다. 인자는 없다.
// draftLock이 참이면 «active = 1인 draft_inputs 행이 없다» 조건을 포함한다.
func spendableCond(draftLock bool) string {
	// 확정 출력이거나, 이 계정의 출력을 쓴 거래(내 거래)가 만든 미확인 출력이다.
	// 남이 보낸 미확인 출력은 보낸 쪽이 바꿔치기할 수 있어 쓰지 않는다.
	c := `(u.block_height IS NOT NULL
  OR EXISTS (SELECT 1 FROM spends os WHERE os.account_id = u.account_id AND os.spend_txid = u.txid))
AND NOT EXISTS (SELECT 1 FROM spends s WHERE s.account_id = u.account_id AND s.prev_txid = u.txid AND s.prev_vout = u.vout)
AND NOT EXISTS (SELECT 1 FROM draft_inputs bi JOIN drafts bd ON bd.id = bi.draft_id
  WHERE bd.status = 'broadcast' AND bi.account_id = u.account_id AND bi.txid = u.txid AND bi.vout = u.vout
    AND NOT EXISTS (SELECT 1 FROM spends bs WHERE bs.account_id = bd.account_id AND bs.spend_txid = bd.txid))`
	if draftLock {
		c += `
AND NOT EXISTS (SELECT 1 FROM draft_inputs li WHERE li.account_id = u.account_id AND li.txid = u.txid AND li.vout = u.vout AND li.active = 1)`
	}
	return c
}

// SpendableUTXOs는 계정의 쓸 수 있는 UTXO를 자동 선택 순서(확정 먼저, block_height 오름차순, 금액 내림차순,
// txid, vout 오름차순. 미확인은 맨 뒤)로 돌려준다(PRD 6.7.2, 6.7.3절).
func SpendableUTXOs(ctx context.Context, db *sql.DB, accountID int64) ([]SpendableUTXO, error) {
	return spendableUTXOs(ctx, db, accountID)
}

func spendableUTXOs(ctx context.Context, q queryer, accountID int64) ([]SpendableUTXO, error) {
	rows, err := q.QueryContext(ctx, `SELECT u.txid, u.vout, u.value_sats, u.address, u.branch, u.idx, u.block_height
FROM utxos u WHERE u.account_id = ? AND `+spendableCond(true)+`
ORDER BY (u.block_height IS NULL), u.block_height, u.value_sats DESC, u.txid, u.vout`, accountID)
	if err != nil {
		return nil, fmt.Errorf("쓸 수 있는 UTXO를 읽지 못했다: %w", err)
	}
	defer rows.Close()
	out := []SpendableUTXO{}
	for rows.Next() {
		var u SpendableUTXO
		var h sql.NullInt64
		if err := rows.Scan(&u.TxID, &u.Vout, &u.ValueSats, &u.Address, &u.Branch, &u.Index, &h); err != nil {
			return nil, fmt.Errorf("쓸 수 있는 UTXO를 읽지 못했다: %w", err)
		}
		u.BlockHeight, u.Unconfirmed = h.Int64, !h.Valid
		if u.Unconfirmed {
			u.BlockHeight = UnconfirmedHeight
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("쓸 수 있는 UTXO를 읽지 못했다: %w", err)
	}
	return out, nil
}

// AllSpendable은 outpoints가 모두 쓸 수 있는 UTXO인지 판정한다. 없는 outpoint가 하나라도 있으면 거짓이다.
// 같은 outpoint가 두 번 오면 거짓이다. 빈 목록은 참이다.
func AllSpendable(ctx context.Context, db *sql.DB, accountID int64, outpoints []Outpoint) (bool, error) {
	return allSpendable(ctx, db, accountID, outpoints)
}

type rowQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func allSpendable(ctx context.Context, q rowQueryer, accountID int64, outpoints []Outpoint) (bool, error) {
	seen := map[Outpoint]bool{}
	for _, o := range outpoints {
		if seen[o] {
			return false, nil
		}
		seen[o] = true
		var n int
		err := q.QueryRowContext(ctx, `SELECT count(*) FROM utxos u WHERE u.account_id = ? AND u.txid = ? AND u.vout = ? AND `+
			spendableCond(true), accountID, o.TxID, o.Vout).Scan(&n)
		if err != nil {
			return false, fmt.Errorf("쓸 수 있는 UTXO를 확인하지 못했다: %w", err)
		}
		if n != 1 {
			return false, nil
		}
	}
	return true, nil
}

// ChangePick은 잔돈 주소 찾기의 결과다. Found가 참이면 Index와 Address가 맞는 주소다.
// 거짓이면 NextIndex(잔돈 주소 체인 주소 표의 최대 번호 + 1, 행이 없으면 0)를 파생해 AddChangeAddress로 넣는다.
type ChangePick struct {
	Found     bool
	Index     int
	Address   string
	NextIndex int
}

// FindChangeAddress는 잔돈 주소 체인(1)에서 used = 0이고 초안이 잡지 않은 가장 작은 번호의 주소를 찾는다(PRD 6.7.4절 1단계).
// «잡았다»는 draft_outputs의 role이 change나 own이고 그 초안의 상태가 draft, signed, broadcast 가운데 하나인 경우다.
// 계정이 없거나 지우는 중이면 ErrNotFound다.
func FindChangeAddress(ctx context.Context, db *sql.DB, accountID int64) (ChangePick, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ChangePick{}, fmt.Errorf("잔돈 주소를 찾지 못했다: %w", err)
	}
	defer tx.Rollback()
	wrap := func(err error) error { return fmt.Errorf("잔돈 주소를 찾지 못했다: %w", err) }
	if err := requireLiveAccount(ctx, tx, accountID); err != nil {
		return ChangePick{}, err
	}
	var p ChangePick
	err = tx.QueryRowContext(ctx, `SELECT a.idx, a.address FROM addresses a
WHERE a.account_id = ? AND a.branch = 1 AND a.used = 0
AND NOT EXISTS (SELECT 1 FROM draft_outputs o JOIN drafts d ON d.id = o.draft_id
  WHERE d.account_id = a.account_id AND o.address = a.address AND o.role IN ('change', 'own')
    AND d.status IN ('draft', 'signed', 'broadcast'))
ORDER BY a.idx LIMIT 1`, accountID).Scan(&p.Index, &p.Address)
	if err == nil {
		p.Found = true
		return p, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return ChangePick{}, wrap(err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(idx) + 1, 0) FROM addresses WHERE account_id = ? AND branch = 1`,
		accountID).Scan(&p.NextIndex); err != nil {
		return ChangePick{}, wrap(err)
	}
	return p, nil
}

// requireLiveAccount는 계정이 있고 지우는 중이 아닌지 확인한다. 아니면 ErrNotFound다.
func requireLiveAccount(ctx context.Context, q rowQueryer, accountID int64) error {
	var one int
	err := q.QueryRowContext(ctx, `SELECT 1 FROM accounts WHERE id = ? AND deleting = 0`, accountID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("계정을 읽지 못했다: %w", err)
	}
	return nil
}

// AddChangeAddress는 호출자가 deriveaddresses로 파생한 잔돈 주소 체인(1)의 index번 주소를 주소 표에 넣는다.
// 같은 번호의 행이 이미 있으면 주소가 같을 때만 통과한다. index가 window_end_1보다 크면 같은 트랜잭션에서
// pending_keep_1 = max(pending_keep_1, index)를 적는다(PRD 6.7.4절 1단계, 6.5.10절의 규칙).
// keep_end_1은 건드리지 않는다. 계정이 없거나 지우는 중이면 ErrNotFound다.
func AddChangeAddress(ctx context.Context, db *sql.DB, accountID int64, index int, address string) error {
	wrap := func(err error) error { return fmt.Errorf("잔돈 주소를 저장하지 못했다: %w", err) }
	if index < 0 || address == "" {
		return wrap(errors.New("번호나 주소가 올바르지 않다"))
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
	res, err := tx.ExecContext(ctx, `INSERT INTO addresses(account_id, branch, idx, address, used, created_at)
VALUES(?, 1, ?, ?, 0, ?) ON CONFLICT(account_id, branch, idx) DO NOTHING`, accountID, index, address, now)
	if err != nil {
		return wrap(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return wrap(err)
	}
	if n == 0 {
		var have string
		if err := tx.QueryRowContext(ctx, `SELECT address FROM addresses WHERE account_id = ? AND branch = 1 AND idx = ?`,
			accountID, index).Scan(&have); err != nil {
			return wrap(err)
		}
		if have != address {
			return wrap(fmt.Errorf("주소 표의 1/%d번 주소가 넘어온 값과 다르다", index))
		}
	}
	var windowEnd int
	if err := tx.QueryRowContext(ctx, `SELECT window_end_1 FROM sync_state WHERE account_id = ?`, accountID).Scan(&windowEnd); err != nil {
		return wrap(err)
	}
	if index > windowEnd {
		if err := execOne(ctx, tx, `UPDATE sync_state SET pending_keep_1 = max(COALESCE(pending_keep_1, -1), ?), updated_at = ? WHERE account_id = ?`,
			index, now, accountID); err != nil {
			return wrap(err)
		}
	}
	if err := tx.Commit(); err != nil {
		return wrap(err)
	}
	return nil
}

// 초안의 종류, 상태, 출력 역할 값(PRD 4.2절).
const (
	DraftKindSend  = "send"
	DraftKindSplit = "split"
	DraftKindMerge = "merge"

	DraftStatusDraft     = "draft"
	DraftStatusSigned    = "signed"
	DraftStatusBroadcast = "broadcast"

	RoleRecipient = "recipient"
	RoleChange    = "change"
	RoleOwn       = "own"
)

// DraftInput은 초안의 입력 하나다.
type DraftInput struct {
	TxID          string
	Vout          int
	ValueSats     int64
	Branch, Index int
	Active        bool // 읽을 때만 쓴다. 저장할 때는 늘 참이다
}

// DraftOutput은 초안의 출력 하나다. 받는 출력(recipient)은 Branch와 Index가 nil이다.
type DraftOutput struct {
	N             int
	Address       string
	ValueSats     int64
	Role          string
	Branch, Index *int
}

// NewDraft는 CreateDraft의 입력이다. Inputs와 Outputs는 이 순서대로 저장한다.
type NewDraft struct {
	AccountID     int64
	Kind          string
	FeeRateX10    int64
	VsizeEstimate int64
	FeeSats       int64
	Inputs        []DraftInput
	Outputs       []DraftOutput
	// UnsignedPSBT는 검증을 마친 서명 전 PSBT(base64)다. 새 초안은 늘 비어 있지 않아야 한다(서명 전 PSBT가 없는 옛 초안은 NULL).
	UnsignedPSBT string
	// SingleQR는 PSBT를 단일 QR(오류 정정 Medium)에 담을 수 있으면 참이다(PRD 6.7.4절 6단계).
	SingleQR bool
}

// Draft는 초안 객체(PRD 5.5절)를 만드는 데 필요한 값이다. 서명 전 PSBT가 없는 옛 초안은
// UnsignedPSBT가 nil이고 SingleQR가 거짓이다. 그 값은 뒤늦게 채우지 않는다(PRD 6.7.5절).
type Draft struct {
	ID            int64
	AccountID     int64
	Kind          string
	Status        string
	FeeRateX10    int64
	VsizeEstimate int64
	FeeSats       int64
	UnsignedPSBT  *string
	SingleQR      bool
	SignedTxHex   *string
	TxID          *string
	CreatedAt     string
	UpdatedAt     string
	BroadcastAt   *string
	TxSeen        bool // 동기화가 txid를 그 계정의 거래 묶음으로 잡았다
	UnconfInputs  int  // 입력 가운데 아직 미확인인 출력(내 잔돈)의 수
	Inputs        []DraftInput
	Outputs       []DraftOutput
}

func validateNewDraft(d NewDraft) error {
	switch d.Kind {
	case DraftKindSend, DraftKindSplit, DraftKindMerge:
	default:
		return fmt.Errorf("초안 종류가 올바르지 않다")
	}
	if len(d.Inputs) == 0 || len(d.Outputs) == 0 {
		return errors.New("초안에 입력과 출력이 있어야 한다")
	}
	if d.UnsignedPSBT == "" {
		return errors.New("서명 전 PSBT가 비어 있다")
	}
	seenIn := map[Outpoint]bool{}
	for _, in := range d.Inputs {
		o := Outpoint{in.TxID, in.Vout}
		if seenIn[o] {
			return errors.New("초안의 입력이 겹친다")
		}
		seenIn[o] = true
		if in.Branch != 0 && in.Branch != 1 {
			return errors.New("입력의 주소 체인이 0이나 1이 아니다")
		}
	}
	seenN := map[int]bool{}
	for _, o := range d.Outputs {
		if seenN[o.N] {
			return errors.New("초안의 출력 번호가 겹친다")
		}
		seenN[o.N] = true
		switch o.Role {
		case RoleRecipient:
			if o.Branch != nil || o.Index != nil {
				return errors.New("받는 출력에는 주소 체인과 번호가 없어야 한다")
			}
		case RoleChange, RoleOwn:
			if o.Branch == nil || o.Index == nil || (*o.Branch != 0 && *o.Branch != 1) {
				return errors.New("내 주소 출력에는 주소 체인과 번호가 있어야 한다")
			}
		default:
			return errors.New("출력 역할이 올바르지 않다")
		}
	}
	return nil
}

// CreateDraft는 한 트랜잭션으로 drafts(status = draft, unsigned_psbt, single_qr),
// draft_inputs(active = 1), draft_outputs를 저장하고 새 초안 번호를 돌려준다(PRD 6.7.4절 7단계).
//
// 계정이 없거나 지우는 중이면 ErrNotFound다. 다른 초안이 같은 UTXO를 잡아 고유 색인
// idx_draft_inputs_lock에 걸리면 ErrDraftConflict다. 색인에는 걸리지 않지만 저장하는 순간
// 입력이 6.7.2절 조건(없음, 미확인, 쓰는 중, 전파한 초안의 입력)에 어긋나거나 금액, 주소 체인, 번호가
// utxos 행과 다르면(동기화가 그사이 지출을 반영한 경우) ErrUTXONotSpendable이다.
// 어느 오류든 아무것도 저장하지 않는다.
func CreateDraft(ctx context.Context, db *sql.DB, d NewDraft) (int64, error) {
	wrap := func(err error) error { return fmt.Errorf("초안을 저장하지 못했다: %w", err) }
	if err := validateNewDraft(d); err != nil {
		return 0, wrap(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, wrap(err)
	}
	defer tx.Rollback()
	if err := requireLiveAccount(ctx, tx, d.AccountID); err != nil {
		return 0, err
	}
	now := nowUTC()
	res, err := tx.ExecContext(ctx, `INSERT INTO drafts(account_id, kind, status, fee_rate_x10, vsize_estimate, fee_sats,
  unsigned_psbt, single_qr, created_at, updated_at) VALUES(?, ?, 'draft', ?, ?, ?, ?, ?, ?, ?)`,
		d.AccountID, d.Kind, d.FeeRateX10, d.VsizeEstimate, d.FeeSats, d.UnsignedPSBT, boolInt(d.SingleQR), now, now)
	if err != nil {
		return 0, wrap(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, wrap(err)
	}
	for _, in := range d.Inputs {
		_, err := tx.ExecContext(ctx, `INSERT INTO draft_inputs(draft_id, account_id, txid, vout, value_sats, branch, idx, active)
VALUES(?, ?, ?, ?, ?, ?, ?, 1)`, id, d.AccountID, in.TxID, in.Vout, in.ValueSats, in.Branch, in.Index)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE constraint failed: draft_inputs.account_id") {
				return 0, ErrDraftConflict
			}
			return 0, wrap(err)
		}
		// 잠금은 방금 넣은 행이 잡았다. 나머지 6.7.2절 조건과 값이 utxos와 같은지 다시 확인한다.
		var n int
		err = tx.QueryRowContext(ctx, `SELECT count(*) FROM utxos u WHERE u.account_id = ? AND u.txid = ? AND u.vout = ?
AND u.value_sats = ? AND u.branch = ? AND u.idx = ? AND `+spendableCond(false),
			d.AccountID, in.TxID, in.Vout, in.ValueSats, in.Branch, in.Index).Scan(&n)
		if err != nil {
			return 0, wrap(err)
		}
		if n != 1 {
			return 0, ErrUTXONotSpendable
		}
	}
	for _, o := range d.Outputs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO draft_outputs(draft_id, n, address, value_sats, role, branch, idx)
VALUES(?, ?, ?, ?, ?, ?, ?)`, id, o.N, o.Address, o.ValueSats, o.Role, nullInt(o.Branch), nullInt(o.Index)); err != nil {
			return 0, wrap(err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, wrap(err)
	}
	return id, nil
}

const draftSelect = `SELECT d.id, d.account_id, d.kind, d.status, d.fee_rate_x10, d.vsize_estimate, d.fee_sats,
  d.unsigned_psbt, d.single_qr, d.signed_tx_hex, d.txid, d.created_at, d.updated_at, d.broadcast_at,
  EXISTS (SELECT 1 FROM transactions tt WHERE tt.account_id = d.account_id AND tt.txid = d.txid),
  (SELECT count(*) FROM draft_inputs ui JOIN utxos uu ON uu.account_id = ui.account_id AND uu.txid = ui.txid AND uu.vout = ui.vout
    WHERE ui.draft_id = d.id AND uu.block_height IS NULL)
FROM drafts d JOIN accounts a ON a.id = d.account_id AND a.deleting = 0
`

func scanDraft(rows *sql.Rows) ([]Draft, error) {
	defer rows.Close()
	out := []Draft{}
	for rows.Next() {
		var d Draft
		var psbt, hex, txid, bat sql.NullString
		var sq int
		if err := rows.Scan(&d.ID, &d.AccountID, &d.Kind, &d.Status, &d.FeeRateX10, &d.VsizeEstimate, &d.FeeSats,
			&psbt, &sq, &hex, &txid, &d.CreatedAt, &d.UpdatedAt, &bat, &d.TxSeen, &d.UnconfInputs); err != nil {
			return nil, fmt.Errorf("초안을 읽지 못했다: %w", err)
		}
		d.SingleQR = sq == 1
		for p, v := range map[**string]sql.NullString{&d.UnsignedPSBT: psbt, &d.SignedTxHex: hex, &d.TxID: txid, &d.BroadcastAt: bat} {
			if v.Valid {
				s := v.String
				*p = &s
			}
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("초안을 읽지 못했다: %w", err)
	}
	return out, nil
}

// fillDraft는 입력(저장 순서)과 출력(n 순서)을 채운다.
func fillDraft(ctx context.Context, q queryer, d *Draft) error {
	rows, err := q.QueryContext(ctx, `SELECT txid, vout, value_sats, branch, idx, active FROM draft_inputs WHERE draft_id = ? ORDER BY rowid`, d.ID)
	if err != nil {
		return fmt.Errorf("초안 입력을 읽지 못했다: %w", err)
	}
	d.Inputs = []DraftInput{}
	for rows.Next() {
		var in DraftInput
		var act int
		if err := rows.Scan(&in.TxID, &in.Vout, &in.ValueSats, &in.Branch, &in.Index, &act); err != nil {
			rows.Close()
			return fmt.Errorf("초안 입력을 읽지 못했다: %w", err)
		}
		in.Active = act == 1
		d.Inputs = append(d.Inputs, in)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return fmt.Errorf("초안 입력을 읽지 못했다: %w", err)
	}
	rows, err = q.QueryContext(ctx, `SELECT n, address, value_sats, role, branch, idx FROM draft_outputs WHERE draft_id = ? ORDER BY n`, d.ID)
	if err != nil {
		return fmt.Errorf("초안 출력을 읽지 못했다: %w", err)
	}
	defer rows.Close()
	d.Outputs = []DraftOutput{}
	for rows.Next() {
		var o DraftOutput
		var br, ix sql.NullInt64
		if err := rows.Scan(&o.N, &o.Address, &o.ValueSats, &o.Role, &br, &ix); err != nil {
			return fmt.Errorf("초안 출력을 읽지 못했다: %w", err)
		}
		if br.Valid {
			v := int(br.Int64)
			o.Branch = &v
		}
		if ix.Valid {
			v := int(ix.Int64)
			o.Index = &v
		}
		d.Outputs = append(d.Outputs, o)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("초안 출력을 읽지 못했다: %w", err)
	}
	return nil
}

func readDrafts(ctx context.Context, db *sql.DB, query string, args ...any) ([]Draft, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("초안을 읽지 못했다: %w", err)
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("초안을 읽지 못했다: %w", err)
	}
	list, err := scanDraft(rows)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if err := fillDraft(ctx, tx, &list[i]); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// GetDraft는 초안 하나를 입력과 출력까지 읽는다. 없거나 계정이 지우는 중이면 ErrDraftNotFound다.
func GetDraft(ctx context.Context, db *sql.DB, id int64) (Draft, error) {
	list, err := readDrafts(ctx, db, draftSelect+`WHERE d.id = ?`, id)
	if err != nil {
		return Draft{}, err
	}
	if len(list) == 0 {
		return Draft{}, ErrDraftNotFound
	}
	return list[0], nil
}

// ListDrafts는 계정의 초안을 새것부터(id 내림차순) 입력과 출력까지 돌려준다. limit <= 0이면 전부다.
// 초안이 없으면 빈 목록이다. 계정이 없거나 지우는 중이면 ErrNotFound다.
func ListDrafts(ctx context.Context, db *sql.DB, accountID int64, limit int) ([]Draft, error) {
	if err := requireLiveAccount(ctx, db, accountID); err != nil {
		return nil, err
	}
	q := draftSelect + `WHERE d.account_id = ? ORDER BY d.id DESC`
	args := []any{accountID}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	return readDrafts(ctx, db, q, args...)
}

// ListAllDrafts는 지우는 중이 아닌 모든 계정의 초안을 새것부터 limit개(<= 0이면 전부) 돌려준다.
func ListAllDrafts(ctx context.Context, db *sql.DB, limit int) ([]Draft, error) {
	q := draftSelect + `ORDER BY d.id DESC`
	args := []any{}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	return readDrafts(ctx, db, q, args...)
}

// DeleteDraft는 초안을 지우고 그 계정 번호를 돌려준다(PRD 6.7.5절). draft_inputs와 draft_outputs는
// ON DELETE CASCADE로 함께 지워져 잡았던 UTXO와 잔돈 주소가 풀린다.
// 전파한 초안은 동기화가 그 거래를 거래 묶음으로 잡은 뒤에만 지운다(기록만 지운다. 거래는 이미 퍼졌다).
// 없거나 계정이 지우는 중이면 ErrDraftNotFound, 아직 잡지 못한 전파 초안이면 ErrDraftBroadcast다.
func DeleteDraft(ctx context.Context, db *sql.DB, id int64) (int64, error) {
	wrap := func(err error) error { return fmt.Errorf("초안을 지우지 못했다: %w", err) }
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, wrap(err)
	}
	defer tx.Rollback()
	var accountID int64
	var status string
	var seen bool
	err = tx.QueryRowContext(ctx, `SELECT d.account_id, d.status,
  EXISTS (SELECT 1 FROM transactions t WHERE t.account_id = d.account_id AND t.txid = d.txid)
FROM drafts d JOIN accounts a ON a.id = d.account_id AND a.deleting = 0
WHERE d.id = ?`, id).Scan(&accountID, &status, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrDraftNotFound
	}
	if err != nil {
		return 0, wrap(err)
	}
	if status == DraftStatusBroadcast && !seen {
		return 0, ErrDraftBroadcast
	}
	if err := execOne(ctx, tx, `DELETE FROM drafts WHERE id = ?`, id); err != nil {
		return 0, wrap(err)
	}
	if err := tx.Commit(); err != nil {
		return 0, wrap(err)
	}
	return accountID, nil
}

// ErrDraftNoPSBT는 서명 전 PSBT가 없는 초안에 서명본을 저장하려 할 때 돌려준다(호출자는 409).
var ErrDraftNoPSBT = errors.New("서명 전 PSBT가 없는 초안이다")

// SaveSignedDraft는 서명본을 저장한다(PRD 6.7.8절 6단계). 한 문장의 UPDATE로 status를 signed로,
// signed_tx_hex와 txid를 쓴다. 조건은 status가 draft나 signed, unsigned_psbt가 있음, 계정이 지우는 중이 아님이다.
// 이미 signed면 새 서명본으로 바꾼다. 영향 행이 0이면 다시 읽어 전파한 초안이면 ErrDraftBroadcast,
// PSBT가 없으면 ErrDraftNoPSBT, 없거나 계정이 지우는 중이면 ErrDraftNotFound다.
func SaveSignedDraft(ctx context.Context, db *sql.DB, id int64, signedHex, txid string) error {
	res, err := db.ExecContext(ctx, `UPDATE drafts SET status = 'signed', signed_tx_hex = ?, txid = ?, updated_at = ?
WHERE id = ? AND status IN ('draft', 'signed') AND unsigned_psbt IS NOT NULL
  AND EXISTS (SELECT 1 FROM accounts a WHERE a.id = drafts.account_id AND a.deleting = 0)`,
		signedHex, txid, nowUTC(), id)
	if err != nil {
		return fmt.Errorf("서명본을 저장하지 못했다: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("서명본을 저장하지 못했다: %w", err)
	}
	if n == 1 {
		return nil
	}
	d, err := GetDraft(ctx, db, id)
	if err != nil {
		return err
	}
	if d.Status == DraftStatusBroadcast {
		return ErrDraftBroadcast
	}
	if d.UnsignedPSBT == nil {
		return ErrDraftNoPSBT
	}
	return fmt.Errorf("서명본을 저장하지 못했다: 바뀐 행이 없다")
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// MarkDraftBroadcast는 초안을 전파한 것으로 바꾼다(PRD 6.7.9절 3단계, 6.7.8절 5단계 예외).
// 한 트랜잭션에서 status를 broadcast로, signed_tx_hex, txid, broadcast_at, updated_at을 쓰고
// 그 초안의 draft_inputs.active를 0으로 바꾼다. 조건은 status가 draft나 signed, unsigned_psbt가 있음,
// 계정이 지우는 중이 아님이다.
//
// 호출자는 signedHex와 txid가 맞는 값임을 먼저 확인한다. 전파 경로(6.7.9절)는 저장된 signed_tx_hex와 txid를
// 그대로 넘기고, sendrawtransaction이 돌려준 거래 ID가 저장된 txid와 같은지 먼저 견준다.
// 예외 경로(6.7.8절 5단계)는 방금 검증한 hex와 txid를 넘긴다.
//
// 영향 행이 0이면 다시 읽어 이미 broadcast면 ErrDraftBroadcast(호출자는 303), PSBT가 없으면 ErrDraftNoPSBT,
// 없거나 계정이 지우는 중이면 ErrDraftNotFound다. 이 경우 아무것도 바꾸지 않는다.
func MarkDraftBroadcast(ctx context.Context, db *sql.DB, id int64, signedHex, txid string) error {
	wrap := func(err error) error { return fmt.Errorf("전파한 초안으로 바꾸지 못했다: %w", err) }
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return wrap(err)
	}
	defer tx.Rollback()
	now := nowUTC()
	res, err := tx.ExecContext(ctx, `UPDATE drafts SET status = 'broadcast', signed_tx_hex = ?, txid = ?, broadcast_at = ?, updated_at = ?
WHERE id = ? AND status IN ('draft', 'signed') AND unsigned_psbt IS NOT NULL
  AND EXISTS (SELECT 1 FROM accounts a WHERE a.id = drafts.account_id AND a.deleting = 0)`,
		signedHex, txid, now, now, id)
	if err != nil {
		return wrap(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return wrap(err)
	}
	if n == 1 {
		if _, err := tx.ExecContext(ctx, `UPDATE draft_inputs SET active = 0 WHERE draft_id = ?`, id); err != nil {
			return wrap(err)
		}
		if err := tx.Commit(); err != nil {
			return wrap(err)
		}
		return nil
	}
	tx.Rollback()
	d, err := GetDraft(ctx, db, id)
	if err != nil {
		return err
	}
	if d.Status == DraftStatusBroadcast {
		return ErrDraftBroadcast
	}
	if d.UnsignedPSBT == nil {
		return ErrDraftNoPSBT
	}
	return wrap(errors.New("바뀐 행이 없다"))
}
