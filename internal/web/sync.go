package web

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"

	"watchdog-wallet/internal/corerpc"
	"watchdog-wallet/internal/secret"
	"watchdog-wallet/internal/store"
	"watchdog-wallet/internal/syncer"
)

const (
	defaultDeleteWait = 30 * time.Second // 6.4.7절 2단계
	recentRunsShown   = 20               // 5.4절
	msgNoticeQueued   = "대기 줄에 세웠다"
	msgNoticeAlready  = "이미 대기 중이거나 동기화 중이다"
)

// SyncNodeFactory는 저장한 RPC 설정으로 동기화가 쓸 노드 클라이언트를 만든다.
// 설정이 없으면 syncer.ErrNoRPC를 돌려준다. 비밀번호는 메모리에서만 푼다.
func SyncNodeFactory(db *sql.DB, box *secret.Box) syncer.NodeFactory {
	return func(ctx context.Context) (syncer.Node, error) {
		rs, ok, err := store.GetRPCSettings(ctx, db)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, syncer.ErrNoRPC
		}
		cfg, kind, detail := rpcConfig(box, rs)
		if kind != "" {
			return nil, errors.New(detail)
		}
		return corerpc.New(cfg), nil
	}
}

// requestAll은 지우는 중이 아닌 모든 계정을 ID 순서로 요청한다. 요청한 계정 수를 돌려준다.
func (s *server) requestAll(ctx context.Context, trigger string) (int, error) {
	list, err := store.ListAccounts(ctx, s.opts.DB)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, a := range list {
		if s.sync.Request(a.ID, trigger) != syncer.Rejected {
			n++
		}
	}
	return n, nil
}

func (s *server) accountSyncPost(w http.ResponseWriter, r *http.Request) {
	if !limitBody(w, r, defaultBodyLimit) {
		return
	}
	a, found, err := s.loadAccount(r)
	if err != nil {
		s.serverError(w, "계정을 읽지 못했다", err)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	loc := "/sync?notice=already"
	switch s.sync.Request(a.ID, "manual") {
	case syncer.Rejected:
		http.NotFound(w, r)
		return
	case syncer.Queued:
		loc = "/sync?notice=queued"
	}
	http.Redirect(w, r, loc, http.StatusSeeOther)
}

func (s *server) syncAllPost(w http.ResponseWriter, r *http.Request) {
	if !limitBody(w, r, defaultBodyLimit) {
		return
	}
	n, err := s.requestAll(r.Context(), "manual")
	if err != nil {
		s.serverError(w, "계정 목록을 읽지 못했다", err)
		return
	}
	s.log.Info("전체 동기화를 요청했다", "accounts", n)
	http.Redirect(w, r, "/sync", http.StatusSeeOther)
}

// ---- 화면 ----

type syncQueueRow struct {
	Label   string
	Trigger string
}

type syncRunRow struct {
	Label       string
	Trigger     string
	StartedAt   string
	FinishedAt  string
	Result      string
	StartHeight int64
	EndHeight   string
	Error       string
}

type syncView struct {
	Notice   string
	Running  string // 계정 이름, 없으면 "없음"
	NextAuto string // 다음 자동 동기화 시각(UTC), 시작 전이면 빈 문자열
	Queue    []syncQueueRow
	Runs     []syncRunRow
}

func (s *server) syncGet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list, err := store.ListAccounts(ctx, s.opts.DB)
	if err != nil {
		s.serverError(w, "계정 목록을 읽지 못했다", err)
		return
	}
	labels := make(map[int64]string, len(list))
	for _, a := range list {
		labels[a.ID] = a.Label
	}
	v := &syncView{Running: "없음", Queue: []syncQueueRow{}, Runs: []syncRunRow{}}
	switch r.URL.Query().Get("notice") {
	case "queued":
		v.Notice = msgNoticeQueued
	case "already":
		v.Notice = msgNoticeAlready
	}
	st := s.sync.Status()
	if st.Running != nil {
		if l, ok := labels[st.Running.AccountID]; ok {
			v.Running = l
		}
	}
	if !st.NextAuto.IsZero() {
		v.NextAuto = st.NextAuto.UTC().Format(time.RFC3339)
	}
	for _, it := range st.Queue {
		if l, ok := labels[it.AccountID]; ok {
			v.Queue = append(v.Queue, syncQueueRow{Label: l, Trigger: it.Trigger})
		}
	}
	runs, err := store.ListRuns(ctx, s.opts.DB, nil, recentRunsShown)
	if err != nil {
		s.serverError(w, "실행 기록을 읽지 못했다", err)
		return
	}
	for _, ru := range runs {
		row := syncRunRow{Label: labels[ru.AccountID], Trigger: ru.Trigger, StartedAt: ru.StartedAt,
			StartHeight: ru.StartHeight, Result: "진행 중"}
		if ru.FinishedAt != nil {
			row.FinishedAt = *ru.FinishedAt
		}
		if ru.Result != nil {
			row.Result = *ru.Result
		}
		if ru.EndHeight != nil {
			row.EndHeight = strconv.FormatInt(*ru.EndHeight, 10)
		}
		if ru.Error != nil {
			row.Error = *ru.Error
		}
		v.Runs = append(v.Runs, row)
	}
	s.render(w, http.StatusOK, "sync", pageData{LoggedIn: true, Sync: v, Stale: s.nodeUnreachable()})
}

// ---- JSON API ----

type apiUTXO struct {
	TxID               string  `json:"txid"`
	Vout               int     `json:"vout"`
	ValueSats          int64   `json:"value_sats"`
	Address            string  `json:"address"`
	Branch             int     `json:"branch"`
	Index              int     `json:"index"`
	BlockHeight        *int64  `json:"block_height"`
	Confirmations      int64   `json:"confirmations"`
	SpentByMempoolTxID *string `json:"spent_by_mempool_txid"`
	LockedByDraftID    *int64  `json:"locked_by_draft_id"`
}

// confirmations는 4.3절: 블록에 든 것은 cursor_height - block_height + 1, 멤풀은 0.
func confirmations(cursor int64, height *int64) int64 {
	if height == nil {
		return 0
	}
	return cursor - *height + 1
}

func (s *server) apiUTXOs(w http.ResponseWriter, r *http.Request) {
	id, ok := parseAccountID(r.PathValue("id"))
	if !ok {
		apiNotFound(w)
		return
	}
	cursor, rows, err := store.ListUTXOsAtCursor(r.Context(), s.opts.DB, id)
	if errors.Is(err, store.ErrNotFound) {
		apiNotFound(w)
		return
	}
	if err != nil {
		s.serverError(w, "UTXO를 읽지 못했다", err)
		return
	}
	out := make([]apiUTXO, 0, len(rows))
	for _, u := range rows {
		out = append(out, apiUTXO{TxID: u.TxID, Vout: u.Vout, ValueSats: u.ValueSats, Address: u.Address,
			Branch: u.Branch, Index: u.Index, BlockHeight: u.BlockHeight,
			Confirmations: confirmations(cursor, u.BlockHeight), SpentByMempoolTxID: u.SpentByMempoolTxID})
	}
	writeJSON(w, http.StatusOK, map[string]any{"utxos": out})
}

type apiTx struct {
	TxID            string  `json:"txid"`
	BlockHeight     *int64  `json:"block_height"`
	BlockHash       *string `json:"block_hash"`
	BlockTime       *string `json:"block_time"`
	Confirmations   int64   `json:"confirmations"`
	ReceivedSats    int64   `json:"received_sats"`
	SentSats        int64   `json:"sent_sats"`
	NetSats         int64   `json:"net_sats"`
	FeeSats         *int64  `json:"fee_sats"`
	FeePaidBySender bool    `json:"fee_paid_by_sender"`
	Category        string  `json:"category"`
	InternalMove    bool    `json:"internal_move"`
}

func (s *server) apiTransactions(w http.ResponseWriter, r *http.Request) {
	id, ok := parseAccountID(r.PathValue("id"))
	if !ok {
		apiNotFound(w)
		return
	}
	cursor, rows, err := store.ListTransactionsAtCursor(r.Context(), s.opts.DB, id)
	if errors.Is(err, store.ErrNotFound) {
		apiNotFound(w)
		return
	}
	if err != nil {
		s.serverError(w, "거래를 읽지 못했다", err)
		return
	}
	out := make([]apiTx, 0, len(rows))
	for _, t := range rows {
		o := apiTx{TxID: t.TxID, BlockHeight: t.BlockHeight, BlockHash: t.BlockHash,
			Confirmations: confirmations(cursor, t.BlockHeight),
			ReceivedSats:  t.ReceivedSats, SentSats: t.SentSats, NetSats: t.NetSats, FeeSats: t.FeeSats,
			FeePaidBySender: t.FeePaidBySender(), Category: t.Category(), InternalMove: t.InternalMove()}
		if t.BlockTime != nil {
			ts := time.Unix(*t.BlockTime, 0).UTC().Format(time.RFC3339)
			o.BlockTime = &ts
		}
		out = append(out, o)
	}
	writeJSON(w, http.StatusOK, map[string]any{"transactions": out})
}

type apiRunning struct {
	AccountID    int64  `json:"account_id"`
	RunID        *int64 `json:"run_id"`
	CursorHeight *int64 `json:"cursor_height"`
	TargetHeight *int64 `json:"target_height"`
}

type apiSyncAccount struct {
	ID               int64   `json:"id"`
	State            string  `json:"state"`
	CheckpointHeight *int64  `json:"checkpoint_height"`
	FirstSyncDone    bool    `json:"first_sync_done"`
	LastError        *string `json:"last_error"`
}

func (s *server) apiSyncStatus(w http.ResponseWriter, r *http.Request) {
	list, err := store.ListAccounts(r.Context(), s.opts.DB)
	if err != nil {
		s.serverError(w, "계정 목록을 읽지 못했다", err)
		return
	}
	ids := make([]int64, 0, len(list))
	for _, a := range list {
		ids = append(ids, a.ID)
	}
	st, states := s.sync.Snapshot(ids) // running, queue, state는 한 시점의 값이다
	var running *apiRunning
	if r := st.Running; r != nil {
		running = &apiRunning{AccountID: r.AccountID}
		if r.HasRunID {
			v := r.RunID
			running.RunID = &v
		}
		if r.HasCursor {
			v := r.CursorHeight
			running.CursorHeight = &v
		}
		if r.HasTarget {
			v := r.TargetHeight
			running.TargetHeight = &v
		}
	}
	queue := make([]int64, 0, len(st.Queue))
	for _, it := range st.Queue {
		queue = append(queue, it.AccountID)
	}
	accts := make([]apiSyncAccount, 0, len(list))
	for _, a := range list {
		o := apiSyncAccount{ID: a.ID, State: states[a.ID], FirstSyncDone: a.FirstSyncedAt != nil, LastError: a.LastError}
		if a.CursorHeight >= 0 {
			h := a.CursorHeight
			o.CheckpointHeight = &h
		}
		accts = append(accts, o)
	}
	var nextAuto *string
	if !st.NextAuto.IsZero() {
		v := st.NextAuto.UTC().Format(time.RFC3339)
		nextAuto = &v
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"running":           running,
		"queue":             queue,
		"next_auto_sync_at": nextAuto,
		"accounts":          accts,
	})
}

type apiRun struct {
	ID              int64        `json:"id"`
	AccountID       int64        `json:"account_id"`
	Trigger         string       `json:"trigger"`
	StartedAt       string       `json:"started_at"`
	FinishedAt      *string      `json:"finished_at"`
	Result          *string      `json:"result"`
	StartHeight     int64        `json:"start_height"`
	EndHeight       *int64       `json:"end_height"`
	Resumed         bool         `json:"resumed"`
	ReorgRollbackTo *int64       `json:"reorg_rollback_to"`
	Passes          []store.Pass `json:"passes"`
	Error           *string      `json:"error"`
}

func (s *server) apiSyncRuns(w http.ResponseWriter, r *http.Request) {
	var acct *int64
	if q, ok := r.URL.Query()["account"]; ok {
		id, ok := int64(0), false
		if len(q) > 0 {
			if n, err := strconv.ParseInt(q[0], 10, 64); err == nil {
				id, ok = n, true
			}
		}
		if !ok {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "account는 정수여야 한다"})
			return
		}
		if _, err := store.GetAccount(r.Context(), s.opts.DB, id); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				apiNotFound(w)
				return
			}
			s.serverError(w, "계정을 읽지 못했다", err)
			return
		}
		acct = &id
	}
	runs, err := store.ListRuns(r.Context(), s.opts.DB, acct, 0)
	if err != nil {
		s.serverError(w, "실행 기록을 읽지 못했다", err)
		return
	}
	out := make([]apiRun, 0, len(runs))
	for _, ru := range runs {
		passes := ru.Passes
		if passes == nil {
			passes = []store.Pass{}
		}
		out = append(out, apiRun{ID: ru.ID, AccountID: ru.AccountID, Trigger: ru.Trigger, StartedAt: ru.StartedAt,
			FinishedAt: ru.FinishedAt, Result: ru.Result, StartHeight: ru.StartHeight, EndHeight: ru.EndHeight,
			Resumed: ru.Resumed, ReorgRollbackTo: ru.ReorgRollbackTo, Passes: passes, Error: ru.Error})
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": out})
}
