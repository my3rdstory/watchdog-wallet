package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"watchdog-wallet/internal/account"
	"watchdog-wallet/internal/corerpc"
	"watchdog-wallet/internal/store"
)

const (
	msgNoRPC       = "먼저 설정에서 RPC를 저장한다"
	msgStale       = "노드에 연결하지 못해 최신이 아닐 수 있다"
	maxLabelRunes  = 60
	msgLabelBad    = "이름은 앞뒤 공백을 뺀 1자에서 60자로 넣는다. 제어 문자는 쓰지 않는다."
	msgScriptBad   = "주소 종류는 네이티브 세그윗, 네스티드 세그윗, 레거시 가운데 하나를 고른다."
	msgDeriveCount = "deriveaddresses: 잘못된 응답"
	msgDeleteBusy  = "동기화를 멈추지 못했다. 잠시 뒤 다시 지운다"
)

// accountForm은 등록 화면에 다시 채우는 값이다. xpub, 지문, 경로는 담지 않는다(5.2절).
type accountForm struct {
	Label       string
	ScriptType  string
	XPub        string
	Fingerprint string
	Path        string
	Coin        string // BIP44 코인 번호: 메인넷 0, 그 밖 1. 파생 경로 기본값에 쓴다.
}

// coinType은 네트워크의 BIP44 코인 번호다.
func coinType(network string) string {
	if network == "mainnet" {
		return "0"
	}
	return "1"
}

// defaultPath는 주소 종류와 네트워크에 맞춘 0번 계정의 파생 경로다(예: 84h/1h/0h).
func defaultPath(scriptType, network string) string {
	purpose := "84"
	switch scriptType {
	case account.NestedSegwit:
		purpose = "49"
	case account.Legacy:
		purpose = "44"
	}
	return purpose + "h/" + coinType(network) + "h/0h"
}

// keepField는 비밀값 검사를 통과한 키 칸 값을 다시 그린 폼에 남길지 정한다. 너무 길거나 제어 문자가 있으면 비운다.
func keepField(v string, max int) string {
	v = strings.TrimSpace(v)
	if len(v) > max || hasControl(v) {
		return ""
	}
	return v
}

// dashAccount는 대시보드 계정 표의 한 줄이다. 잔액은 API와 같은 toAPIAccount 객체에서 온다.
type dashAccount struct {
	ID            int64
	Label         string
	ScriptName    string
	ConfirmedSats int64
	TotalSats     int64
	Confirmed     amount
	Unconfirmed   amount
	FirstSynced   bool
	LastSynced    string
	Note          string // 잔액 옆 안내
}

// dashTx는 최근 거래 한 줄이다.
type dashTx struct {
	TxID      string
	Account   string
	Time      string // 거래 시각(현지 시각)
	Unconfirm bool
	Net       amount
}

// dashView는 대시보드가 그리는 값이다.
type dashView struct {
	Accounts  []dashAccount
	TotalSats int64
	Total     amount
	Recent    []dashTx
}

const (
	noteFirstSync    = "첫 동기화 중, 잔액이 아직 모자랄 수 있다"
	noteRecollecting = "다시 수집 중, 잔액이 아직 모자랄 수 있다"
)

// amount는 화면의 금액 한 값이다. BTC 줄과 sats 줄 두 줄로 그린다(5.1절, "amount" 템플릿).
type amount struct{ BTC, Sats string }

func btcAndSats(sats int64) amount { return amount{BTC: formatBTC(sats), Sats: formatSats(sats)} }

// localTimeLayout은 화면에 보이는 시각의 꼴이다(4.1절).
const localTimeLayout = "2006-01-02 15:04:05 MST"

// formatLocal은 화면의 모든 시각이 거치는 함수다. 서버의 현지 시간대로 보인다(4.1절).
func formatLocal(t time.Time) string { return t.In(time.Local).Format(localTimeLayout) }

// recollecting은 «다시 수집 중» 조건(5.4절)이다. 첫 동기화를 마친 계정만 DB를 읽는다.
// 대시보드, 계정 요약, 동기화 조각이 모두 이 판정을 쓴다.
func (s *server) recollecting(ctx context.Context, a store.Account) (bool, error) {
	if a.FirstSyncedAt == nil {
		return false, nil
	}
	return store.Recollecting(ctx, s.opts.DB, a.ID)
}

// utcAttr은 저장한 시각을 <time>의 datetime 속성(UTC RFC 3339)으로 바꾼다. 파싱하지 못하면 빈 값이다.
func utcAttr(p string) string {
	t, err := time.Parse(time.RFC3339Nano, p)
	if err != nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// localTime은 저장한 UTC 시각 문자열(4.1절)을 서버 현지 시간대로 바꿔 보인다. 파싱하지 못하면 «없음»이다.
func localTime(p *string) string {
	if p == nil {
		return "없음"
	}
	t, err := time.Parse(time.RFC3339Nano, *p)
	if err != nil {
		return "없음"
	}
	return formatLocal(t)
}

// buildDashboard는 대시보드의 값을 만든다. 계정 목록과 최근 거래를 읽는다.
func (s *server) buildDashboard(ctx context.Context) (*dashView, error) {
	list, err := store.ListAccounts(ctx, s.opts.DB)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(list))
	for _, a := range list {
		ids = append(ids, a.ID)
	}
	_, states := s.sync.Snapshot(ids)
	v := &dashView{Accounts: []dashAccount{}}
	for _, a := range list {
		api := toAPIAccount(a, states[a.ID])
		d := dashAccount{ID: a.ID, Label: a.Label, ScriptName: scriptName(a.ScriptType),
			ConfirmedSats: api.Balance.Confirmed, TotalSats: api.Balance.Total,
			Confirmed:   btcAndSats(api.Balance.Confirmed),
			Unconfirmed: btcAndSats(api.Balance.Unconfirmed),
			FirstSynced: api.Sync.FirstSyncDone, LastSynced: localTime(api.Sync.LastSyncedAt)}
		rc, err := s.recollecting(ctx, a)
		if err != nil {
			return nil, err
		}
		if !d.FirstSynced {
			d.Note = noteFirstSync
		} else if rc {
			d.Note = noteRecollecting
		}
		v.TotalSats += api.Balance.Total
		v.Accounts = append(v.Accounts, d)
	}
	v.Total = btcAndSats(v.TotalSats)
	recent, err := store.ListRecentTransactions(ctx, s.opts.DB, 5)
	if err != nil {
		return nil, err
	}
	v.Recent = []dashTx{}
	for _, r := range recent {
		v.Recent = append(v.Recent, dashTx{TxID: r.TxID, Account: r.AccountLabel, Time: formatLocal(time.Unix(r.TxTime, 0)),
			Unconfirm: r.BlockHeight == nil, Net: btcAndSats(r.NetSats)})
	}
	return v, nil
}

type addrRow struct {
	Index   int
	Address string
	Used    bool
}

// accountView는 계정 요약 화면의 값이다.
type accountView struct {
	ID           int64
	CanSend      bool // 세그윗 계정만 «보내기» 링크를 둔다(2.1절)
	Label        string
	ScriptName   string
	Xpub         string
	Fingerprint  string
	Path         string
	DescExt      string
	DescInt      string
	Confirmed    amount
	Unconfirmed  amount
	Total        amount
	FirstSynced  bool
	Recollecting bool // 재조직으로 높이 0부터 다시 수집하는 중(6.5.6절)
	Checkpoint   string
	CheckHash    string
	KeepEnd0     int
	KeepEnd1     int
	WindowEnd0   int
	WindowEnd1   int
	LastSynced   string
	LastError    string
	State        string
	StateText    string // 화면 글자(5.4절). State는 API와 같은 영어 값
	External     []addrRow
	Internal     []addrRow
}

func scriptName(t string) string {
	switch t {
	case account.NativeSegwit:
		return "네이티브 세그윗(wpkh)"
	case account.NestedSegwit:
		return "네스티드 세그윗(sh-wpkh)"
	case account.Legacy:
		return "레거시(pkh)"
	}
	return t
}

// parseAccountID는 경로의 ID가 양의 정수(앞에 0이 없는 십진수)일 때만 받는다.
func parseAccountID(s string) (int64, bool) {
	if s == "" || s[0] == '0' {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// formatBTC는 «정수부.소수8자리 BTC»로 쓴다. 음수는 부호를 앞에 붙이고, math.MinInt64도 넘치지 않는다.
func formatBTC(sats int64) string {
	return corerpc.FormatBTC(sats) + " BTC"
}

// formatSats는 세 자리마다 쉼표를 넣는다(6.1.1절). 음수도 받는다.
func formatSats(sats int64) string {
	neg := sats < 0
	u := uint64(sats)
	if neg {
		u = -u
	}
	d := strconv.FormatUint(u, 10)
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	for i, c := range d {
		if i > 0 && (len(d)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String() + " sats"
}

// limitBody는 6.2.7절의 본문 상한을 건다. 상한을 넘으면 413을 쓰고 false를 돌려준다.
func limitBody(w http.ResponseWriter, r *http.Request, limit int64) bool {
	if r.ContentLength > limit {
		tooLarge(w)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if _, err := io.Copy(io.Discard, r.Body); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			tooLarge(w)
			return false
		}
	}
	return true
}

// nodeUnreachable은 노드 상태 캐시만 본다. RPC를 새로 부르지 않는다(6.3.4절).
func (s *server) nodeUnreachable() bool {
	c := &s.nodeCache
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.valid && c.val.Configured && !c.val.Reachable
}

func (s *server) renderAcctNew(w http.ResponseWriter, status int, d pageData) {
	d.LoggedIn = true
	if d.AcctForm == nil {
		d.AcctForm = &accountForm{Path: defaultPath(account.NativeSegwit, s.opts.Network)}
	}
	d.AcctForm.Coin = coinType(s.opts.Network)
	s.render(w, status, "account_new", d)
}

func (s *server) accountNewGet(w http.ResponseWriter, r *http.Request) {
	_, ok, err := store.GetRPCSettings(r.Context(), s.opts.DB)
	if err != nil {
		s.serverError(w, "RPC 설정을 읽지 못했다", err)
		return
	}
	s.renderAcctNew(w, http.StatusOK, pageData{NoRPC: !ok})
}

func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func (s *server) accountPost(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rs, hasRPC, err := store.GetRPCSettings(ctx, s.opts.DB)
	if err != nil {
		s.serverError(w, "RPC 설정을 읽지 못했다", err)
		return
	}
	if !hasRPC {
		s.renderAcctNew(w, http.StatusBadRequest, pageData{Error: msgNoRPC, NoRPC: true})
		return
	}
	if !s.parseForm(w, r, defaultBodyLimit, "account_new", true) {
		return
	}
	// 비밀값 검사는 다른 검사보다 먼저, 모든 필드에 한다(6.4.4절). 값은 어디에도 남기지 않는다.
	for k, vs := range r.PostForm {
		for _, v := range vs {
			secret := account.LooksSecret(v)
			if k == "xpub" {
				secret = account.LooksSecretXpubField(v)
			}
			if secret {
				s.renderAcctNew(w, http.StatusBadRequest, pageData{Error: account.SecretMessage})
				return
			}
		}
	}

	// 비밀값 검사를 통과했으니 넣은 공개 값은 다시 그린 폼에 남긴다(오류 문구에는 되풀이하지 않는다).
	// label과 script_type은 검사를 통과했을 때만 남긴다.
	form := &accountForm{
		XPub:        keepField(r.PostForm.Get("xpub"), 1024),
		Fingerprint: keepField(r.PostForm.Get("fingerprint"), 64),
		Path:        keepField(r.PostForm.Get("path"), 256),
	}
	label := strings.TrimSpace(r.PostForm.Get("label"))
	labelOK := false
	if n := utf8.RuneCountInString(label); n >= 1 && n <= maxLabelRunes && !hasControl(label) {
		labelOK, form.Label = true, label
	}
	scriptType := r.PostForm.Get("script_type")
	scriptOK := scriptType == account.NativeSegwit || scriptType == account.NestedSegwit || scriptType == account.Legacy
	if scriptOK {
		form.ScriptType = scriptType
	}
	reject := func(status int, msg string) {
		s.renderAcctNew(w, status, pageData{Error: msg, AcctForm: form})
	}
	bad := func(msg string) { reject(http.StatusBadRequest, msg) }
	if !labelOK {
		bad(msgLabelBad)
		return
	}
	if !scriptOK {
		bad(msgScriptBad)
		return
	}

	origin, keyText, err := account.SplitXpubField(r.PostForm.Get("xpub"))
	if err == nil {
		var key *account.ExtKey
		var org *account.Origin
		if key, err = account.ParseExtendedKey(keyText, s.opts.Network); err == nil {
			if err = key.CheckScriptType(scriptType); err == nil {
				if org, err = account.ResolveOrigin(origin, r.PostForm.Get("fingerprint"), r.PostForm.Get("path")); err == nil {
					if err = account.CheckOrigin(key, org); err == nil {
						s.registerAccount(w, r, rs, form, label, scriptType, key, org)
						return
					}
				}
			}
		}
	}
	var ie *account.InputError
	if errors.As(err, &ie) {
		bad(ie.Msg)
		return
	}
	s.serverError(w, "계정 입력을 해석하지 못했다", err)
}

// registerAccount는 6.4.2절 6단계부터 끝까지 한다.
func (s *server) registerAccount(w http.ResponseWriter, r *http.Request, rs store.RPCSettings, form *accountForm,
	label, scriptType string, key *account.ExtKey, org *account.Origin) {
	ctx := r.Context()
	reject := func(status int, msg string) {
		s.renderAcctNew(w, status, pageData{Error: msg, AcctForm: form})
	}
	dup := func(name string) {
		reject(http.StatusBadRequest, "이미 등록한 계정이다("+name+")")
	}

	if name, found, err := findDup(ctx, s, key.Normalized, scriptType); err != nil {
		s.serverError(w, "계정을 찾지 못했다", err)
		return
	} else if found {
		dup(name)
		return
	}

	descExt, descInt, err := account.Descriptors(scriptType, org, key)
	if err != nil {
		s.serverError(w, "descriptor를 만들지 못했다", err)
		return
	}
	cfg, kind, detail := rpcConfig(s.opts.Secrets, rs)
	if kind != "" {
		reject(http.StatusBadGateway, detail)
		return
	}
	cl := corerpc.New(cfg)
	qctx, cancel := context.WithTimeout(ctx, s.rpcCheck)
	defer cancel()
	rpcFail := func(err error) {
		var ce *corerpc.Error
		if errors.As(err, &ce) {
			s.log.Warn("계정 등록의 RPC가 실패했다", "method", ce.Method, "kind", ce.Kind.String(), "code", ce.Code)
			reject(http.StatusBadGateway, rpcFailText(ce))
			return
		}
		s.serverError(w, "계정 등록의 RPC가 실패했다", err)
	}

	var descs [2]string
	for i, d := range []string{descExt, descInt} {
		info, err := cl.GetDescriptorInfo(qctx, d)
		if err != nil {
			rpcFail(err)
			return
		}
		if info.HasPrivateKeys {
			s.renderAcctNew(w, http.StatusBadRequest, pageData{Error: account.SecretMessage})
			return
		}
		if info.Descriptor == "" {
			reject(http.StatusBadGateway, "getdescriptorinfo: 잘못된 응답")
			return
		}
		descs[i] = info.Descriptor
	}
	var addrs [2][]string
	for i, d := range descs {
		list, err := cl.DeriveAddresses(qctx, d, 0, store.FirstAddressCount-1)
		if err != nil {
			rpcFail(err)
			return
		}
		if len(list) != store.FirstAddressCount {
			reject(http.StatusBadGateway, msgDeriveCount)
			return
		}
		addrs[i] = list
	}

	id, err := store.InsertAccount(ctx, s.opts.DB, store.NewAccount{
		Network: s.opts.Network, Label: label, ScriptType: scriptType, Xpub: key.Normalized,
		MasterFingerprint: org.Fingerprint, AccountPath: org.Path, DescExternal: descs[0], DescInternal: descs[1],
	}, addrs[0], addrs[1])
	if errors.Is(err, store.ErrDuplicate) {
		if name, found, ferr := findDup(ctx, s, key.Normalized, scriptType); ferr == nil && found {
			dup(name)
		} else {
			reject(http.StatusBadRequest, "이미 등록한 계정이다")
		}
		return
	}
	if err != nil {
		s.serverError(w, "계정을 저장하지 못했다", err)
		return
	}
	// 6.4.2절 10단계: 다른 계정의 동기화를 기다리지 않는다.
	s.sync.Request(id, "register")
	http.Redirect(w, r, "/accounts/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

func findDup(ctx context.Context, s *server, xpub, scriptType string) (name string, found bool, err error) {
	_, name, _, found, err = store.FindAccountByKey(ctx, s.opts.DB, s.opts.Network, xpub, scriptType)
	return
}

// stateText는 5.4절 «동기화 상태의 글자»다. 모르는 값은 그대로 돌려준다.
func stateText(state string, recollecting bool) string {
	switch state {
	case "queued":
		return "대기 중"
	case "running":
		if recollecting {
			return "다시 수집 중"
		}
		return "동기화 중"
	case "idle":
		return "쉬는 중"
	case "error":
		return "오류"
	case "cancelled":
		return "취소됨"
	}
	return state
}

func (s *server) viewAccount(ctx context.Context, a store.Account) (*accountView, error) {
	v := &accountView{
		ID: a.ID, CanSend: canSend(a), Label: a.Label, ScriptName: scriptName(a.ScriptType), Xpub: a.Xpub,
		Fingerprint: a.MasterFingerprint, Path: a.AccountPath, DescExt: a.DescExternal, DescInt: a.DescInternal,
		Confirmed:   btcAndSats(a.Balance.ConfirmedSats),
		Unconfirmed: btcAndSats(a.Balance.UnconfirmedSats),
		Total:       btcAndSats(a.Balance.TotalSats),
		FirstSynced: a.FirstSyncedAt != nil, Checkpoint: "없음", State: s.sync.State(a.ID),
		KeepEnd0: a.KeepEnd0, KeepEnd1: a.KeepEnd1, WindowEnd0: a.WindowEnd0, WindowEnd1: a.WindowEnd1,
	}
	rc, err := s.recollecting(ctx, a)
	if err != nil {
		return nil, err
	}
	v.Recollecting = rc
	v.StateText = stateText(v.State, v.Recollecting)
	if a.CursorHeight >= 0 {
		v.Checkpoint = strconv.FormatInt(a.CursorHeight, 10)
	}
	if a.CursorHash != nil {
		v.CheckHash = *a.CursorHash
	}
	if a.LastSyncedAt != nil {
		v.LastSynced = localTime(a.LastSyncedAt)
	}
	if a.LastError != nil {
		v.LastError = *a.LastError
	}
	for branch, dst := range []*[]addrRow{&v.External, &v.Internal} {
		rows, err := store.ListAddresses(ctx, s.opts.DB, a.ID, branch)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			*dst = append(*dst, addrRow{Index: r.Index, Address: r.Address, Used: r.Used})
		}
	}
	return v, nil
}

// loadAccount는 경로의 ID로 계정을 읽는다. 없으면 found가 false다.
func (s *server) loadAccount(r *http.Request) (store.Account, bool, error) {
	id, ok := parseAccountID(r.PathValue("id"))
	if !ok {
		return store.Account{}, false, nil
	}
	a, err := store.GetAccount(r.Context(), s.opts.DB, id)
	if errors.Is(err, store.ErrNotFound) {
		return store.Account{}, false, nil
	}
	if err != nil {
		return store.Account{}, false, err
	}
	return a, true, nil
}

func (s *server) accountGet(w http.ResponseWriter, r *http.Request) {
	a, found, err := s.loadAccount(r)
	if err != nil {
		s.serverError(w, "계정을 읽지 못했다", err)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	v, err := s.viewAccount(r.Context(), a)
	if err != nil {
		s.serverError(w, "주소를 읽지 못했다", err)
		return
	}
	s.render(w, http.StatusOK, "account", pageData{LoggedIn: true, Acct: v, Stale: s.nodeUnreachable()})
}

func (s *server) accountDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := parseAccountID(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !limitBody(w, r, defaultBodyLimit) {
		return
	}
	ctx := r.Context()
	if err := store.MarkDeleting(ctx, s.opts.DB, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		s.serverError(w, "계정을 지우는 중으로 표시하지 못했다", err)
		return
	}
	// 6.4.7절 1단계의 대기 줄 정리, 2단계의 취소(6.5.8절)와 기다림. Remove가 대기 줄을 비운 뒤라
	// Cancel은 돌고 있는 실행만 취소하고, 도는 실행이 없으면 아무것도 하지 않는다.
	s.sync.Remove(id)
	s.sync.Cancel(id)
	if !s.sync.WaitNotRunning(ctx, id, s.deleteWait) {
		s.sync.Unblock(id)
		if uerr := store.UnmarkDeleting(context.WithoutCancel(ctx), s.opts.DB, id); uerr != nil {
			s.log.Error("지우는 중 표시를 되돌리지 못했다", "account", id, "error", uerr)
		}
		if ctx.Err() != nil {
			s.log.Debug("계정 삭제: 요청이 끝났다")
			return
		}
		s.log.Error("동기화를 멈추지 못했다", "account", id)
		http.Error(w, msgDeleteBusy, http.StatusInternalServerError)
		return
	}
	if err := store.DeleteAccount(ctx, s.opts.DB, id); err != nil {
		s.sync.Unblock(id)
		if uerr := store.UnmarkDeleting(context.WithoutCancel(ctx), s.opts.DB, id); uerr != nil {
			s.log.Error("지우는 중 표시를 되돌리지 못했다", "account", id, "error", uerr)
		}
		s.serverError(w, "계정을 지우지 못했다", err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// ---- JSON API ----

type apiPair[T any] struct {
	External T `json:"external"`
	Internal T `json:"internal"`
}

type apiAccount struct {
	ID                int64           `json:"id"`
	Label             string          `json:"label"`
	ScriptType        string          `json:"script_type"`
	Xpub              string          `json:"xpub"`
	MasterFingerprint string          `json:"master_fingerprint"`
	AccountPath       string          `json:"account_path"`
	Descriptors       apiPair[string] `json:"descriptors"`
	Balance           struct {
		Confirmed   int64 `json:"confirmed_sats"`
		Unconfirmed int64 `json:"unconfirmed_sats"`
		Total       int64 `json:"total_sats"`
	} `json:"balance"`
	Sync struct {
		State            string        `json:"state"`
		FirstSyncDone    bool          `json:"first_sync_done"`
		CheckpointHeight *int64        `json:"checkpoint_height"`
		CheckpointHash   *string       `json:"checkpoint_hash"`
		KeepEnd          apiPair[int]  `json:"keep_end"`
		WindowEnd        apiPair[int]  `json:"window_end"`
		LastUsed         apiPair[*int] `json:"last_used"`
		LastSyncedAt     *string       `json:"last_synced_at"`
		LastError        *string       `json:"last_error"`
	} `json:"sync"`
	CanSend   bool   `json:"can_send"`
	CreatedAt string `json:"created_at"`
}

// canSend는 계정 객체의 can_send다. 레거시 계정은 보내지 못한다(2.1절).
func canSend(a store.Account) bool { return a.ScriptType != account.Legacy }

func toAPIAccount(a store.Account, state string) apiAccount {
	o := apiAccount{
		ID: a.ID, Label: a.Label, ScriptType: a.ScriptType, Xpub: a.Xpub,
		MasterFingerprint: a.MasterFingerprint, AccountPath: a.AccountPath,
		Descriptors: apiPair[string]{a.DescExternal, a.DescInternal},
		CanSend:     canSend(a), CreatedAt: a.CreatedAt,
	}
	o.Balance.Confirmed, o.Balance.Unconfirmed, o.Balance.Total =
		a.Balance.ConfirmedSats, a.Balance.UnconfirmedSats, a.Balance.TotalSats
	o.Sync.State = state
	o.Sync.FirstSyncDone = a.FirstSyncedAt != nil
	if a.CursorHeight >= 0 {
		h := a.CursorHeight
		o.Sync.CheckpointHeight = &h
	}
	o.Sync.CheckpointHash = a.CursorHash
	o.Sync.KeepEnd = apiPair[int]{a.KeepEnd0, a.KeepEnd1}
	o.Sync.WindowEnd = apiPair[int]{a.WindowEnd0, a.WindowEnd1}
	o.Sync.LastUsed = apiPair[*int]{a.LastUsed0, a.LastUsed1}
	o.Sync.LastSyncedAt, o.Sync.LastError = a.LastSyncedAt, a.LastError
	return o
}

func apiNotFound(w http.ResponseWriter) {
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "계정이 없다"})
}

func (s *server) apiAccounts(w http.ResponseWriter, r *http.Request) {
	list, err := store.ListAccounts(r.Context(), s.opts.DB)
	if err != nil {
		s.serverError(w, "계정 목록을 읽지 못했다", err)
		return
	}
	ids := make([]int64, 0, len(list))
	for _, a := range list {
		ids = append(ids, a.ID)
	}
	_, states := s.sync.Snapshot(ids)
	out := make([]apiAccount, 0, len(list))
	for _, a := range list {
		out = append(out, toAPIAccount(a, states[a.ID]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": out})
}

func (s *server) apiAccountGet(w http.ResponseWriter, r *http.Request) {
	a, found, err := s.loadAccount(r)
	if err != nil {
		s.serverError(w, "계정을 읽지 못했다", err)
		return
	}
	if !found {
		apiNotFound(w)
		return
	}
	writeJSON(w, http.StatusOK, toAPIAccount(a, s.sync.State(a.ID)))
}

func (s *server) apiAddresses(w http.ResponseWriter, r *http.Request) {
	a, found, err := s.loadAccount(r)
	if err != nil {
		s.serverError(w, "계정을 읽지 못했다", err)
		return
	}
	if !found {
		apiNotFound(w)
		return
	}
	var branch int
	switch r.URL.Query().Get("branch") {
	case "0":
		branch = 0
	case "1":
		branch = 1
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "branch는 0 또는 1이다"})
		return
	}
	rows, err := store.ListAddresses(r.Context(), s.opts.DB, a.ID, branch)
	if err != nil {
		s.serverError(w, "주소를 읽지 못했다", err)
		return
	}
	type item struct {
		Index   int    `json:"index"`
		Address string `json:"address"`
		Used    bool   `json:"used"`
	}
	out := make([]item, 0, len(rows))
	for _, r := range rows {
		out = append(out, item{r.Index, r.Address, r.Used})
	}
	writeJSON(w, http.StatusOK, map[string]any{"branch": branch, "addresses": out})
}

// rpcFailText는 계정 등록의 RPC 실패를 #form-error에 쓸 문구로 만든다(PRD 5.2절의 예외).
// 사용자가 넣은 값으로 만든 인자를 받는 RPC라서 코어 문구는 싣지 않는다.
func rpcFailText(ce *corerpc.Error) string {
	switch ce.Kind {
	case corerpc.KindRPC:
		return fmt.Sprintf("%s: RPC 오류(코드 %d)", ce.Method, ce.Code)
	case corerpc.KindStarting:
		return fmt.Sprintf("%s: 노드가 시작 중(코드 %d)", ce.Method, ce.Code)
	}
	return ce.Error()
}
