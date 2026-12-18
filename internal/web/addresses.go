package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"watchdog-wallet/internal/account"
	"watchdog-wallet/internal/corerpc"
	"watchdog-wallet/internal/store"
	"watchdog-wallet/internal/syncer"
)

const (
	msgBranchBad    = "주소 체인은 0(입금 주소)이나 1(잔돈 주소)로 넣는다."
	msgNotMyNetwork = "이 네트워크의 주소가 아니다"
	msgExtendIndex  = "번호가 넓힐 수 있는 범위 밖이다. 주소 검색으로 다시 찾는다."
	msgExtendAddr   = "그 번호의 주소가 아니다. 주소 검색으로 다시 찾는다."

	maxSearchRunes = 100
	searchSpan     = 20000 // 6.5.10절: keep_end + 1 ~ keep_end + 20000
	searchChunk    = 1000
)

// addrPage는 주소 목록과 주소 검색 화면이 함께 쓰는 값이다.
type addrPage struct {
	ID     int64
	Branch int
	Rows   []addrRow
	Next   string // 다음 쪽 링크. 마지막 쪽이면 빈 값
	Q      string // 검색 칸에 다시 채울 검색어(비밀값 검사를 통과한 값만)
}

// searchView는 주소 검색 결과다.
type searchView struct {
	NotMine   bool
	Branch    int
	Index     int
	Address   string
	OutOfKeep bool
	Text      string
}

func branchName(b int) string {
	if b == 0 {
		return "입금 주소"
	}
	return "잔돈 주소"
}

// parseBranch는 "0"과 "1"만 받는다.
func parseBranch(v string) (int, bool) {
	switch v {
	case "0":
		return 0, true
	case "1":
		return 1, true
	}
	return 0, false
}

func (s *server) renderAddrError(w http.ResponseWriter, status int, id int64, msg string) {
	s.renderAddrErrorQ(w, status, id, msg, "")
}

// renderAddrErrorQ는 검색어 q를 검색 칸에 다시 채워 오류를 그린다.
func (s *server) renderAddrErrorQ(w http.ResponseWriter, status int, id int64, msg, q string) {
	s.render(w, status, "address_search", pageData{LoggedIn: true, Error: msg, Addr: &addrPage{ID: id, Q: q}})
}

// renderAddrList는 주소 목록 화면을 그린다. msg가 있으면 #form-error에 넣는다(5.2절). 오류 화면은 행이 없다.
func (s *server) renderAddrList(w http.ResponseWriter, status int, ap *addrPage, msg string) {
	s.render(w, status, "addresses", pageData{LoggedIn: true, Addr: ap, Error: msg})
}

// addressesGet은 GET /accounts/{id}/addresses?branch=0|1&page=N이다(PRD 5.4절).
func (s *server) addressesGet(w http.ResponseWriter, r *http.Request) {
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
	branch := 0
	if q.Has("branch") {
		var ok bool
		if branch, ok = parseBranch(q.Get("branch")); !ok {
			s.renderAddrList(w, http.StatusBadRequest, &addrPage{ID: a.ID}, msgBranchBad)
			return
		}
	}
	page, ok := parsePage(q)
	if !ok {
		s.renderAddrList(w, http.StatusBadRequest, &addrPage{ID: a.ID, Branch: branch}, msgPageBad)
		return
	}
	keepEnd := a.KeepEnd0
	if branch == 1 {
		keepEnd = a.KeepEnd1
	}
	total, err := store.CountAddresses(r.Context(), s.opts.DB, a.ID, branch, keepEnd)
	if err != nil {
		s.serverError(w, "주소를 읽지 못했다", err)
		return
	}
	rows := []addrRow{}
	if pageOffset(page) < total {
		list, err := store.ListAddressesPage(r.Context(), s.opts.DB, a.ID, branch, keepEnd, pageSize, pageOffset(page))
		if err != nil {
			s.serverError(w, "주소를 읽지 못했다", err)
			return
		}
		for _, x := range list {
			rows = append(rows, addrRow{Index: x.Index, Address: x.Address, Used: x.Used})
		}
	}
	s.renderAddrList(w, http.StatusOK, &addrPage{
		ID: a.ID, Branch: branch, Rows: rows, Next: nextPageLink(r, page, total),
	}, "")
}

// nodeClient는 저장한 RPC 설정으로 클라이언트를 만든다. 쓸 수 없으면 상태 코드와 문구를 돌려준다.
func (s *server) nodeClient(ctx context.Context) (cl *corerpc.Client, status int, msg string, err error) {
	rs, ok, err := store.GetRPCSettings(ctx, s.opts.DB)
	if err != nil {
		return nil, 0, "", err
	}
	if !ok {
		return nil, http.StatusBadRequest, msgNoRPC, nil
	}
	cfg, kind, detail := rpcConfig(s.opts.Secrets, rs)
	if kind != "" {
		return nil, http.StatusBadGateway, detail, nil
	}
	return corerpc.New(cfg), 0, "", nil
}

// addrRPCFail은 주소 화면의 RPC 실패를 502 문구로 만든다. hideCore이면 코어 문구를 싣지 않는다(5.2절 예외).
// 코어 문구는 로그에도 남기지 않는다.
func (s *server) addrRPCFail(w http.ResponseWriter, id int64, err error, hideCore bool) {
	var ce *corerpc.Error
	if !errors.As(err, &ce) {
		s.serverError(w, "주소 화면의 RPC가 실패했다", err)
		return
	}
	s.log.Warn("주소 화면의 RPC가 실패했다", "method", ce.Method, "kind", ce.Kind.String(), "code", ce.Code)
	text := ce.Error()
	if hideCore {
		text = rpcFailText(ce)
	}
	s.renderAddrError(w, http.StatusBadGateway, id, text)
}

// addressSearchGet은 GET /accounts/{id}/addresses/search?q=...이다(PRD 6.5.10절). 상태를 바꾸지 않는다.
// 오류 문구에는 검색어를 되풀이하지 않는다. 비밀값 검사를 통과한 검색어는 검색 칸에 다시 채운다.
func (s *server) addressSearchGet(w http.ResponseWriter, r *http.Request) {
	a, found, err := s.loadAccount(r)
	if err != nil {
		s.serverError(w, "계정을 읽지 못했다", err)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if account.LooksSecret(q) {
		s.renderAddrError(w, http.StatusBadRequest, a.ID, account.SecretMessage)
		return
	}
	qIn := keepField(q, maxSearchRunes*4)
	if q == "" || utf8.RuneCountInString(q) > maxSearchRunes {
		s.renderAddrErrorQ(w, http.StatusBadRequest, a.ID, msgNotMyNetwork, qIn)
		return
	}
	cl, status, msg, err := s.nodeClient(ctx)
	if err != nil {
		s.serverError(w, "RPC 설정을 읽지 못했다", err)
		return
	}
	if cl == nil {
		s.renderAddrErrorQ(w, status, a.ID, msg, qIn)
		return
	}
	// 검색 한 번의 RPC가 기한 하나를 함께 쓴다. 기한이 끝나면 502로 그린다(6.1.2절).
	rctx, cancel := context.WithTimeout(ctx, s.rpcCheck)
	defer cancel()
	valid, norm, err := cl.ValidateAddress(rctx, q)
	if err != nil {
		s.addrRPCFail(w, a.ID, err, true)
		return
	}
	if !valid {
		s.renderAddrErrorQ(w, http.StatusBadRequest, a.ID, msgNotMyNetwork, qIn)
		return
	}
	if norm != "" {
		q = norm // 코어가 정규화한 주소(대문자 bech32 등)로 표를 찾고 견준다
	}

	view := func(sv *searchView) {
		s.render(w, http.StatusOK, "address_search", pageData{LoggedIn: true, Addr: &addrPage{ID: a.ID, Q: qIn}, Search: sv})
	}
	info, inTable, err := store.FindAddress(ctx, s.opts.DB, a.ID, q)
	if err != nil {
		s.serverError(w, "주소를 읽지 못했다", err)
		return
	}
	if inTable {
		used := "아직 쓰지 않았다"
		if info.Used {
			used = "썼다"
		}
		view(&searchView{Branch: info.Branch, Index: info.Index, Address: q, Text: fmt.Sprintf(
			"%s #%d. %s. 아직 쓰지 않은 출력 %d개, 합 %s.",
			branchName(info.Branch), info.Index, used, info.UnspentCount, formatSats(info.UnspentSats))})
		return
	}

	keep := [2]int{a.KeepEnd0, a.KeepEnd1}
	descs := [2]string{a.DescExternal, a.DescInternal}
	for b := 0; b < 2; b++ {
		for start := keep[b] + 1; start <= keep[b]+searchSpan; start += searchChunk {
			end := start + searchChunk - 1
			list, err := cl.DeriveAddresses(rctx, descs[b], start, end)
			if err != nil {
				s.addrRPCFail(w, a.ID, err, false)
				return
			}
			if len(list) != end-start+1 {
				s.renderAddrErrorQ(w, http.StatusBadGateway, a.ID, msgDeriveCount, qIn)
				return
			}
			for i, got := range list {
				if got == q {
					view(&searchView{Branch: b, Index: start + i, Address: q, OutOfKeep: true, Text: fmt.Sprintf(
						"%s #%d. 보관 범위 밖이라 아직 거래를 모으지 않았다.", branchName(b), start+i)})
					return
				}
			}
		}
	}
	text := fmt.Sprintf("이 계정의 주소가 아니다(입금 주소와 잔돈 주소를 각각 #%d번까지 찾아봤다)", keep[0]+searchSpan)
	if keep[0] != keep[1] {
		text = fmt.Sprintf("이 계정의 주소가 아니다(입금 주소는 #%d번, 잔돈 주소는 #%d번까지 찾아봤다)", keep[0]+searchSpan, keep[1]+searchSpan)
	}
	view(&searchView{NotMine: true, Text: text})
}

// addressExtendPost는 POST /accounts/{id}/addresses/extend다(PRD 6.5.10절).
func (s *server) addressExtendPost(w http.ResponseWriter, r *http.Request) {
	a, found, err := s.loadAccount(r)
	if err != nil {
		s.serverError(w, "계정을 읽지 못했다", err)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	if !s.parseForm(w, r, defaultBodyLimit, "address_search", true) {
		return
	}
	for _, vs := range r.PostForm {
		for _, v := range vs {
			if account.LooksSecret(v) {
				s.renderAddrError(w, http.StatusBadRequest, a.ID, account.SecretMessage)
				return
			}
		}
	}
	bad := func(msg string) { s.renderAddrError(w, http.StatusBadRequest, a.ID, msg) }
	branch, ok := parseBranch(r.PostForm.Get("branch"))
	if !ok {
		bad(msgBranchBad)
		return
	}
	keepEnd, desc := a.KeepEnd0, a.DescExternal
	if branch == 1 {
		keepEnd, desc = a.KeepEnd1, a.DescInternal
	}
	index, ok := parseIndex(r.PostForm.Get("index"))
	if !ok || index < keepEnd+1 || index > keepEnd+searchSpan {
		bad(msgExtendIndex)
		return
	}
	address := r.PostForm.Get("address")
	if address == "" || utf8.RuneCountInString(address) > maxSearchRunes {
		bad(msgExtendAddr)
		return
	}
	ctx := r.Context()
	cl, status, msg, err := s.nodeClient(ctx)
	if err != nil {
		s.serverError(w, "RPC 설정을 읽지 못했다", err)
		return
	}
	if cl == nil {
		s.renderAddrError(w, status, a.ID, msg)
		return
	}
	rctx, cancel := context.WithTimeout(ctx, s.rpcCheck)
	defer cancel()
	// 보낸 주소를 코어가 정규화한 값으로 바꿔 견준다(대소문자만 다른 bech32는 같은 주소다).
	valid, norm, err := cl.ValidateAddress(rctx, address)
	if err != nil {
		s.addrRPCFail(w, a.ID, err, true)
		return
	}
	if !valid {
		bad(msgExtendAddr)
		return
	}
	if norm != "" {
		address = norm
	}
	list, err := cl.DeriveAddresses(rctx, desc, index, index)
	if err != nil {
		s.addrRPCFail(w, a.ID, err, false)
		return
	}
	if len(list) != 1 {
		s.renderAddrError(w, http.StatusBadGateway, a.ID, msgDeriveCount)
		return
	}
	if list[0] != address {
		bad(msgExtendAddr)
		return
	}
	// 저장을 먼저 한다. 요청이 먼저 나가면 일꾼이 아직 없는 pending_keep을 못 보고 지나갈 수 있다.
	if err := store.SetPendingKeep(ctx, s.opts.DB, a.ID, branch, index); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		s.serverError(w, "보관 범위 요청을 저장하지 못했다", err)
		return
	}
	if s.afterPendingSaved != nil {
		s.afterPendingSaved()
	}
	if s.sync.Request(a.ID, "search") == syncer.Rejected {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "/accounts/"+strconv.FormatInt(a.ID, 10)+"/addresses?branch="+strconv.Itoa(branch), http.StatusSeeOther)
}

// parseIndex는 숫자만으로 된 번호를 받는다(부호, 공백, 소수 제외).
func parseIndex(v string) (int, bool) {
	if v == "" || len(v) > 9 {
		return 0, false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(v)
	return n, err == nil
}
