package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"watchdog-wallet/internal/store"
)

// draftsListLimit은 초안 목록 화면에 보이는 초안의 최대 수다.
const draftsListLimit = 200

// draftsPage는 초안 목록 화면(GET /send/drafts)의 값이다.
type draftsPage struct {
	Account int64 // 고른 계정. 0이면 모든 계정
	Filters []draftsFilter
	Rows    []draftRow
}

type draftsFilter struct {
	ID      int64
	Label   string
	Current bool
}

// toDraftRow는 목록 한 줄을 만든다. 전파한 초안은 동기화가 그 거래를 잡은 뒤에만 지울 수 있다.
func toDraftRow(d store.Draft, label string) draftRow {
	return draftRow{ID: d.ID, AccountID: d.AccountID, Label: label, Kind: kindText(d.Kind), Status: d.Status,
		StatusText: statusText(d.Status), Fee: btcAndSats(d.FeeSats), Created: localTime(&d.CreatedAt),
		CanDelete: draftDeletable(d), UnconfInputs: d.UnconfInputs}
}

func draftDeletable(d store.Draft) bool {
	return d.Status != store.DraftStatusBroadcast || d.TxSeen
}

// draftsGet은 GET /send/drafts?account={id}다. account를 주지 않으면 모든 계정의 초안을 새것부터 보인다.
func (s *server) draftsGet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	accts, err := store.ListAccounts(ctx, s.opts.DB)
	if err != nil {
		s.serverError(w, "계정을 읽지 못했다", err)
		return
	}
	p := &draftsPage{Rows: []draftRow{}}
	labels := make(map[int64]string, len(accts))
	for _, a := range accts {
		labels[a.ID] = a.Label
	}
	if q := r.URL.Query().Get("account"); q != "" {
		id, ok := parseAccountID(q)
		if !ok || !hasAccount(accts, id) {
			http.NotFound(w, r)
			return
		}
		p.Account = id
	}
	for _, a := range accts {
		p.Filters = append(p.Filters, draftsFilter{ID: a.ID, Label: a.Label, Current: a.ID == p.Account})
	}
	list, err := s.listDrafts(ctx, p.Account)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		s.serverError(w, "초안을 읽지 못했다", err)
		return
	}
	for _, d := range list {
		p.Rows = append(p.Rows, toDraftRow(d, labels[d.AccountID]))
	}
	s.render(w, http.StatusOK, "drafts", pageData{LoggedIn: true, Drafts: p})
}

func hasAccount(accts []store.Account, id int64) bool {
	for _, a := range accts {
		if a.ID == id {
			return true
		}
	}
	return false
}

func (s *server) listDrafts(ctx context.Context, account int64) ([]store.Draft, error) {
	if account == 0 {
		return store.ListAllDrafts(ctx, s.opts.DB, draftsListLimit)
	}
	return store.ListDrafts(ctx, s.opts.DB, account, draftsListLimit)
}

// draftDeleteNext는 지운 뒤 돌아갈 곳이다. 폼의 next가 list면 초안 목록(계정을 골랐으면 그 계정),
// 아니면 전송 화면이다. 정해진 값 밖은 무시한다(열린 리디렉트를 막는다).
func draftDeleteNext(r *http.Request, acct int64) string {
	switch r.PostFormValue("next") {
	case "list":
		return "/send/drafts"
	case "list-account":
		return "/send/drafts?account=" + strconv.FormatInt(acct, 10)
	}
	return "/send?account=" + strconv.FormatInt(acct, 10)
}
