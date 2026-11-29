package web

import (
	"net/http"
	"sort"
	"strconv"

	"watchdog-wallet/internal/store"
)

const (
	checkReused = "reused"
	check1M     = "below-1000000"
	check500K   = "below-500000"

	msgCheckKindBad = "kind는 reused, below-1000000, below-500000 가운데 하나로 넣는다."
)

// utxoRow는 UTXO 목록과 점검이 함께 쓰는 행이다.
type utxoRow struct {
	TxID          string
	Vout          int
	Outpoint      string // txid:vout
	BTC           string
	Sats          string // 쉼표를 넣은 글자
	SatsRaw       int64
	Address       string
	BranchName    string
	Index         int
	Confirmations int64
	SpentByMem    bool
	DraftID       string // 다른 초안이 잡았으면 초안 번호, 아니면 빈 칸
}

type checkGroupView struct {
	Address string
	Rows    []utxoRow
}

// utxoPage는 UTXO 목록과 점검 화면이 함께 쓰는 값이다.
type utxoPage struct {
	ID      int64
	CanSend bool
	Kind    string // 점검 화면의 kind. 잘못된 kind이면 빈 값
	Rows    []utxoRow
	Groups  []checkGroupView
	Next    string
}

func toUTXORow(cursor int64, u store.UTXO) utxoRow {
	r := utxoRow{
		TxID: u.TxID, Vout: u.Vout, Outpoint: u.TxID + ":" + strconv.Itoa(u.Vout),
		BTC: formatBTC(u.ValueSats), Sats: formatSats(u.ValueSats), SatsRaw: u.ValueSats,
		Address: u.Address, BranchName: branchName(u.Branch), Index: u.Index,
		Confirmations: confirmations(cursor, u.BlockHeight), SpentByMem: u.SpentByMempoolTxID != nil,
	}
	if u.LockedByDraftID != nil {
		r.DraftID = strconv.FormatInt(*u.LockedByDraftID, 10)
	}
	return r
}

// pageSlice는 page쪽의 [from, to) 범위다. 마지막 쪽을 넘으면 빈 범위다.
func pageSlice(page, total int) (int, int) {
	from := pageOffset(page)
	if from >= total {
		return 0, 0
	}
	return from, min(from+pageSize, total)
}

func (s *server) renderUTXOs(w http.ResponseWriter, status int, up *utxoPage, msg string) {
	s.render(w, status, "utxos", pageData{LoggedIn: true, Utxo: up, Error: msg})
}

func (s *server) renderCheck(w http.ResponseWriter, status int, up *utxoPage, msg string) {
	s.render(w, status, "utxo_check", pageData{LoggedIn: true, Utxo: up, Error: msg})
}

// utxosGet은 GET /accounts/{id}/utxos?page=N이다(PRD 5.4절). /api/accounts/{id}/utxos와 같은 조회를 쓴다.
func (s *server) utxosGet(w http.ResponseWriter, r *http.Request) {
	a, found, err := s.loadAccount(r)
	if err != nil {
		s.serverError(w, "계정을 읽지 못했다", err)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	up := &utxoPage{ID: a.ID, CanSend: canSend(a)}
	page, ok := parsePage(r.URL.Query())
	if !ok {
		s.renderUTXOs(w, http.StatusBadRequest, up, msgPageBad)
		return
	}
	cursor, list, err := store.ListUTXOsAtCursor(r.Context(), s.opts.DB, a.ID)
	if err != nil {
		if err == store.ErrNotFound {
			http.NotFound(w, r)
			return
		}
		s.serverError(w, "UTXO를 읽지 못했다", err)
		return
	}
	from, to := pageSlice(page, len(list))
	up.Rows = []utxoRow{}
	for _, u := range list[from:to] {
		up.Rows = append(up.Rows, toUTXORow(cursor, u))
	}
	up.Next = nextPageLink(r, page, len(list))
	s.renderUTXOs(w, http.StatusOK, up, "")
}

// utxoCheckGet은 GET /accounts/{id}/utxos/check?kind=...&page=N이다(PRD 5.4절).
// 잘못된 kind와 page는 같은 화면을 행 없이 400으로 그린다. 넣은 값은 되풀이하지 않는다.
func (s *server) utxoCheckGet(w http.ResponseWriter, r *http.Request) {
	a, found, err := s.loadAccount(r)
	if err != nil {
		s.serverError(w, "계정을 읽지 못했다", err)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	kind := q.Get("kind")
	var limit int64
	switch kind {
	case checkReused:
	case check1M:
		limit = 1_000_000
	case check500K:
		limit = 500_000
	default:
		s.renderCheck(w, http.StatusBadRequest, &utxoPage{ID: a.ID}, msgCheckKindBad)
		return
	}
	up := &utxoPage{ID: a.ID, Kind: kind}
	page, ok := parsePage(q)
	if !ok {
		s.renderCheck(w, http.StatusBadRequest, up, msgPageBad)
		return
	}
	ctx := r.Context()
	if kind != checkReused {
		cursor, list, err := store.ListBelowAtCursor(ctx, s.opts.DB, a.ID, limit)
		if err != nil {
			if err == store.ErrNotFound {
				http.NotFound(w, r)
				return
			}
			s.serverError(w, "UTXO를 읽지 못했다", err)
			return
		}
		from, to := pageSlice(page, len(list))
		up.Rows = []utxoRow{}
		for _, u := range list[from:to] {
			up.Rows = append(up.Rows, toUTXORow(cursor, u))
		}
		up.Next = nextPageLink(r, page, len(list))
		s.renderCheck(w, http.StatusOK, up, "")
		return
	}

	cursor, list, err := store.ListReusedAtCursor(ctx, s.opts.DB, a.ID)
	if err != nil {
		if err == store.ErrNotFound {
			http.NotFound(w, r)
			return
		}
		s.serverError(w, "UTXO를 읽지 못했다", err)
		return
	}
	// 조회는 주소별로, 주소 안에서 금액이 큰 순으로 온다. 묶음을 합이 큰 순(같으면 주소 오름차순)으로 늘어놓는다.
	type group struct {
		v   checkGroupView
		sum int64
	}
	var groups []group
	for _, u := range list {
		if n := len(groups); n == 0 || groups[n-1].v.Address != u.Address {
			groups = append(groups, group{v: checkGroupView{Address: u.Address}})
		}
		g := &groups[len(groups)-1]
		g.v.Rows = append(g.v.Rows, toUTXORow(cursor, u))
		g.sum += u.ValueSats
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if groups[i].sum != groups[j].sum {
			return groups[i].sum > groups[j].sum
		}
		return groups[i].v.Address < groups[j].v.Address
	})
	from, to := pageSlice(page, len(groups))
	up.Groups = []checkGroupView{}
	for _, g := range groups[from:to] {
		up.Groups = append(up.Groups, g.v)
	}
	up.Next = nextPageLink(r, page, len(groups))
	s.renderCheck(w, http.StatusOK, up, "")
}
