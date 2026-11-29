package web

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"watchdog-wallet/internal/account"
	"watchdog-wallet/internal/corerpc"
	"watchdog-wallet/internal/psbtcheck"
	"watchdog-wallet/internal/send"
	"watchdog-wallet/internal/store"
)

const (
	msgSendAccountBad = "account는 계정 번호(정수)로 넣는다."
	msgUTXOBad        = "utxo는 거래 ID(소문자 16진수 64자):출력 번호 꼴로 넣는다. 같은 UTXO를 두 번 넣지 않는다."
	msgUTXONotUsable  = "고른 UTXO 가운데 쓸 수 없는 것이 있다(미확인, 쓰는 중, 다른 초안이 잡음)"
	msgDraftConflict  = "다른 초안이 같은 UTXO를 잡았다. 다시 만든다"
	msgDraftBroadcast = "전파한 초안은 지울 수 없다"
	msgDraftNone      = "초안이 없다"
	msgPSBTTooBig     = "PSBT가 너무 커서 여러 장 QR로 나눌 수 없다"
	msgNoSuggestion   = "노드에서 수수료율을 받지 못했다. 직접 넣는다"

	maxAddrRunes = 100 // 받는 주소 글자 수 상한. 넘으면 주소가 아니다
)

// sendView는 전송 화면(초안 만들기 폼과 그 계정의 초안 목록)의 값이다.
type sendView struct {
	NoAccount bool   // 계정을 알 수 없다. 폼과 초안 목록을 그리지 않는다
	Legacy    bool   // 레거시 계정이다. 폼을 그리지 않는다
	AccountID int64  // 폼의 account_id
	Label     string // 계정 이름
	Rate      string // 수수료율 칸의 미리 넣은 값. 없으면 빈 값
	Message   string // 수수료율 출처 문구
	Source    string
	UTXOs     []string // 고른 UTXO(txid:vout)
	Drafts    []draftRow
}

// draftRow는 전송 화면의 초안 목록 한 줄이다.
type draftRow struct {
	ID      int64
	Kind    string
	Status  string
	Fee     amount
	Created string
}

// draftView는 초안 화면의 값이다.
type draftView struct {
	ID          int64
	AccountID   int64
	Label       string
	Kind        string
	Status      string
	StatusText  string
	Rate        string
	Vsize       int64
	Fee         amount
	Inputs      []draftInRow
	Outputs     []draftOutRow
	TxID        string
	BroadcastAt string
	NoPSBT      bool // unsigned_psbt가 NULL인 초안(규격 6.7.5절)

	// 내보내기와 서명본 들여오기(규격 6.7.5~6.7.8절). NoPSBT가 거짓일 때만 쓴다.
	PSBTText  string
	SingleQR  bool
	BBQrCount int
	FrameMS   int
	Signed    bool // 상태가 signed
	CanImport bool // 상태가 broadcast가 아니다
	// 36장: testmempoolaccept의 가상 크기와 수수료(메모리에 있고 현재 txid와 맞을 때만), 이미 전파된 거래 표시
	HasAccept    bool
	AcceptVsize  int64
	AcceptFee    amount
	Already      bool
	CanBroadcast bool // 상태가 signed
	Compare      compareView
}

// compareView는 하드월렛 화면과 견줄 항목이다(규격 6.7.5절).
type compareView struct {
	Recipients []compareOut
	Own        []compareOut // 잔돈과 내 주소로 가는 출력
	Fee        amount
}

type compareOut struct {
	Role   string
	Spaced string // 네 글자씩 띄운 주소
	Amount amount
	Path   string // m/<account_path>/<갈래>/<번호>
}

type draftInRow struct {
	TxID   string
	Vout   int
	Amount amount
	Branch string
	Index  int
}

type draftOutRow struct {
	N      int
	Addr   string
	Amount amount
	Role   string
}

func kindText(k string) string {
	switch k {
	case store.DraftKindSend:
		return "전송"
	case store.DraftKindSplit:
		return "나누기"
	case store.DraftKindMerge:
		return "합치기"
	}
	return k
}

func statusText(st string) string {
	switch st {
	case store.DraftStatusDraft:
		return "서명 전"
	case store.DraftStatusSigned:
		return "서명함"
	case store.DraftStatusBroadcast:
		return "전파함"
	}
	return st
}

func roleText(r string) string {
	switch r {
	case store.RoleRecipient:
		return "받는 사람"
	case store.RoleChange:
		return "잔돈"
	case store.RoleOwn:
		return "내 주소"
	}
	return r
}

// noneSuggestion은 RPC 설정이 없을 때의 제안이다(6.6.3절 3단계와 같은 값).
func noneSuggestion() send.Suggestion {
	return send.Suggestion{Source: "none", Message: msgNoSuggestion, ConfTarget: send.ConfTarget}
}

// parseOutpoint는 txid(소문자 16진수 64자):vout(0 이상 정수) 꼴만 받는다.
func parseOutpoint(v string) (store.Outpoint, bool) {
	txid, vs, ok := strings.Cut(v, ":")
	if !ok || len(txid) != 64 || len(vs) == 0 || len(vs) > 9 {
		return store.Outpoint{}, false
	}
	for i := 0; i < len(txid); i++ {
		c := txid[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return store.Outpoint{}, false
		}
	}
	if len(vs) > 1 && vs[0] == '0' {
		return store.Outpoint{}, false
	}
	n, ok := parseIndex(vs)
	if !ok {
		return store.Outpoint{}, false
	}
	return store.Outpoint{TxID: txid, Vout: n}, true
}

// parseOutpoints는 utxo 값들을 받는다. 꼴이 틀리거나 겹치면 ok가 false다.
func parseOutpoints(vals []string) ([]store.Outpoint, bool) {
	out := make([]store.Outpoint, 0, len(vals))
	seen := map[store.Outpoint]bool{}
	for _, v := range vals {
		o, ok := parseOutpoint(v)
		if !ok || seen[o] {
			return nil, false
		}
		seen[o] = true
		out = append(out, o)
	}
	return out, true
}

func outpointStrings(os []store.Outpoint) []string {
	out := make([]string, 0, len(os))
	for _, o := range os {
		out = append(out, o.TxID+":"+strconv.Itoa(o.Vout))
	}
	return out
}

// sendDrafts는 전송 화면의 초안 목록(새것부터 50개)이다(6.7.5절).
func (s *server) sendDrafts(ctx context.Context, accountID int64) ([]draftRow, error) {
	list, err := store.ListDrafts(ctx, s.opts.DB, accountID, 50)
	if err != nil {
		return nil, err
	}
	rows := make([]draftRow, 0, len(list))
	for _, d := range list {
		rows = append(rows, draftRow{ID: d.ID, Kind: kindText(d.Kind), Status: d.Status,
			Fee: btcAndSats(d.FeeSats), Created: localTime(&d.CreatedAt)})
	}
	return rows, nil
}

// renderSend는 전송 화면을 status로 그린다. a가 nil이면 계정을 모르는 화면이다.
func (s *server) renderSend(w http.ResponseWriter, ctx context.Context, status int, a *store.Account, utxos []store.Outpoint, sug *send.Suggestion, msg string) {
	v := &sendView{NoAccount: a == nil}
	if a != nil {
		v.AccountID, v.Label = a.ID, a.Label
		v.Legacy = !canSend(*a)
		if !v.Legacy {
			v.UTXOs = outpointStrings(utxos)
		}
		rows, err := s.sendDrafts(ctx, a.ID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				v.NoAccount, v.Drafts = true, nil
			} else {
				s.serverError(w, "초안 목록을 읽지 못했다", err)
				return
			}
		}
		v.Drafts = rows
	}
	if sug != nil {
		v.Rate, v.Source, v.Message = sug.RateString(), sug.Source, sug.Message
	}
	s.render(w, status, "send", pageData{LoggedIn: true, Error: msg, Send: v})
}

// sendRPCFail은 전송 화면의 RPC 실패를 502 문구로 그린다. hideCore이면 코어 문구를 싣지 않는다(5.2절 예외).
// 코어 문구는 로그에도 남기지 않는다.
func (s *server) sendRPCFail(w http.ResponseWriter, ctx context.Context, a *store.Account, utxos []store.Outpoint, err error, hideCore bool) {
	var ce *corerpc.Error
	if !errors.As(err, &ce) {
		s.serverError(w, "전송 화면의 RPC가 실패했다", err)
		return
	}
	s.log.Warn("전송 화면의 RPC가 실패했다", "method", ce.Method, "kind", ce.Kind.String(), "code", ce.Code)
	text := ce.Error()
	if hideCore {
		text = rpcFailText(ce)
	}
	s.renderSend(w, ctx, http.StatusBadGateway, a, utxos, nil, text)
}

// suggest는 수수료율 제안을 구한다. RPC 설정이 없거나 설정을 쓸 수 없으면 none이다.
// 한 번의 호출 묶음이 기한 하나를 함께 쓴다(6.1.2절).
func (s *server) suggest(ctx context.Context) (send.Suggestion, error) {
	cl, _, _, err := s.nodeClient(ctx)
	if err != nil {
		return send.Suggestion{}, err
	}
	if cl == nil {
		return noneSuggestion(), nil
	}
	rctx, cancel := context.WithTimeout(ctx, s.rpcCheck)
	defer cancel()
	return send.SuggestFeeRate(rctx, cl), nil
}

// sendGet은 GET /send?account={id}&utxo=txid:vout...이다(규격 5.3, 6.7절).
func (s *server) sendGet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	id, ok := parseAccountID(q.Get("account"))
	if !ok {
		s.renderSend(w, ctx, http.StatusBadRequest, nil, nil, nil, msgSendAccountBad)
		return
	}
	a, err := store.GetAccount(ctx, s.opts.DB, id)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, "계정을 읽지 못했다", err)
		return
	}
	if !canSend(a) {
		s.renderSend(w, ctx, http.StatusBadRequest, &a, nil, nil, send.ErrUnsupportedAcc.Error())
		return
	}
	utxos, ok := parseOutpoints(q["utxo"])
	if !ok {
		s.renderSend(w, ctx, http.StatusBadRequest, &a, nil, nil, msgUTXOBad)
		return
	}
	sug, err := s.suggest(ctx)
	if err != nil {
		s.serverError(w, "RPC 설정을 읽지 못했다", err)
		return
	}
	s.renderSend(w, ctx, http.StatusOK, &a, utxos, &sug, "")
}

// draftPost는 POST /send/drafts다(규격 6.7.1~6.7.4절의 33장 몫). 거부한 입력값은 응답과 로그에 되풀이하지 않는다.
func (s *server) draftPost(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !s.parseForm(w, r, defaultBodyLimit, "send", true) {
		return
	}
	form := r.PostForm

	// 1. 비밀값 검사를 가장 먼저, 모든 글자 칸에 한다(6.4.4절). 걸리면 모든 칸을 비워 그린다.
	for _, vs := range form {
		for _, v := range vs {
			if account.LooksSecret(v) {
				var a *store.Account
				// 계정 칸이 멀쩡하면 폼은 그 계정으로 그린다. 넣은 값은 하나도 되풀이하지 않는다.
				if idv := form.Get("account_id"); !account.LooksSecret(idv) {
					if id, ok := parseAccountID(idv); ok {
						if acc, err := store.GetAccount(ctx, s.opts.DB, id); err == nil {
							a = &acc
						}
					}
				}
				s.renderSend(w, ctx, http.StatusBadRequest, a, nil, nil, account.SecretMessage)
				return
			}
		}
	}

	// 2. 계정
	id, ok := parseAccountID(form.Get("account_id"))
	if !ok {
		s.renderSend(w, ctx, http.StatusBadRequest, nil, nil, nil, msgSendAccountBad)
		return
	}
	a, err := store.GetAccount(ctx, s.opts.DB, id)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, "계정을 읽지 못했다", err)
		return
	}
	if !canSend(a) {
		s.renderSend(w, ctx, http.StatusBadRequest, &a, nil, nil, send.ErrUnsupportedAcc.Error())
		return
	}

	// 3. 금액, 수수료율, utxo
	bad := func(msg string, utxos []store.Outpoint) {
		s.renderSend(w, ctx, http.StatusBadRequest, &a, utxos, nil, msg)
	}
	utxos, ok := parseOutpoints(form["utxo"])
	if !ok {
		bad(msgUTXOBad, nil)
		return
	}
	sendMax := false
	if vs, has := form["send_max"]; has {
		for _, v := range vs {
			switch strings.ToLower(v) {
			case "", "0", "false", "off":
			default:
				sendMax = true
			}
		}
	}
	var amountSats int64
	if !sendMax {
		if amountSats, err = send.ParseAmount(form.Get("amount_sats")); err != nil {
			bad(err.Error(), utxos)
			return
		}
	}
	rateX10, err := send.ParseFeeRate(form.Get("fee_rate_sat_vb"))
	if err != nil {
		bad(err.Error(), utxos)
		return
	}
	if len(utxos) > send.MaxInputs {
		bad(send.ErrTooManyInputs.Error(), utxos)
		return
	}
	to := strings.TrimSpace(form.Get("to_address"))
	if to == "" || utf8.RuneCountInString(to) > maxAddrRunes {
		bad(msgNotMyNetwork, utxos)
		return
	}

	// 4. 노드. 이 요청의 RPC 전체가 기한 하나를 쓴다(6.1.2절, WriteTimeout 60초보다 짧게).
	cl, status, msg, err := s.nodeClient(ctx)
	if err != nil {
		s.serverError(w, "RPC 설정을 읽지 못했다", err)
		return
	}
	if cl == nil {
		s.renderSend(w, ctx, status, &a, utxos, nil, msg)
		return
	}
	rctx, cancel := context.WithTimeout(ctx, s.rpcCheck)
	defer cancel()
	fail := func(err error, hideCore bool) { s.sendRPCFail(w, ctx, &a, utxos, err, hideCore) }

	valid, norm, spkHex, err := cl.ValidateAddressSPK(rctx, to)
	if err != nil {
		fail(err, true)
		return
	}
	if !valid {
		bad(msgNotMyNetwork, utxos)
		return
	}
	if norm == "" { // 코어가 정규화한 주소가 없으면 그대로 쓸 수 없다
		fail(&corerpc.Error{Method: "validateaddress", Kind: corerpc.KindBadResponse, Err: errors.New("address가 없다")}, true)
		return
	}
	to = norm // 이후 createpsbt, 저장, PSBT 대조는 코어가 정규화한 주소로 한다
	spkLen, err := send.SPKLenFromHex(spkHex)
	if err != nil {
		fail(&corerpc.Error{Method: "validateaddress", Kind: corerpc.KindBadResponse, Err: err}, true)
		return
	}
	minX10, err := cl.GetMempoolMinFee(rctx)
	if err != nil {
		fail(err, false)
		return
	}
	if send.BelowMempoolMin(rateX10, minX10) {
		bad(send.BelowMempoolMinMessage(minX10), utxos)
		return
	}

	// 5. 코인 선택
	var pool []store.SpendableUTXO
	manual := len(utxos) > 0
	if manual {
		okAll, err := store.AllSpendable(ctx, s.opts.DB, a.ID, utxos)
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			s.serverError(w, "쓸 수 있는 UTXO를 확인하지 못했다", err)
			return
		}
		if !okAll {
			bad(msgUTXONotUsable, utxos)
			return
		}
	}
	all, err := store.SpendableUTXOs(ctx, s.opts.DB, a.ID)
	if err != nil {
		s.serverError(w, "쓸 수 있는 UTXO를 읽지 못했다", err)
		return
	}
	if manual {
		by := make(map[store.Outpoint]store.SpendableUTXO, len(all))
		for _, u := range all {
			by[store.Outpoint{TxID: u.TxID, Vout: u.Vout}] = u
		}
		for _, o := range utxos { // 요청 순서를 지킨다
			u, found := by[o]
			if !found {
				bad(msgUTXONotUsable, utxos)
				return
			}
			pool = append(pool, u)
		}
	} else {
		pool = all
	}
	cand := make([]send.UTXO, 0, len(pool))
	for _, u := range pool {
		cand = append(cand, send.UTXO{Txid: u.TxID, Vout: u.Vout, Value: u.ValueSats,
			Branch: u.Branch, Idx: u.Index, BlockHeight: u.BlockHeight})
	}
	res, err := send.Select(send.Params{UTXOs: cand, AmountSats: amountSats, SendMax: sendMax, RateX10: rateX10,
		ScriptType: a.ScriptType, ToSPKLen: spkLen, Manual: manual})
	switch {
	case errors.Is(err, send.ErrInsufficient), errors.Is(err, send.ErrTooManyInputs),
		errors.Is(err, send.ErrBadAmount), errors.Is(err, send.ErrBadFeeRate):
		bad(err.Error(), utxos)
		return
	case err != nil:
		s.serverError(w, "코인 선택에 실패했다", err)
		return
	}

	nd := store.NewDraft{AccountID: a.ID, Kind: store.DraftKindSend, FeeRateX10: rateX10,
		VsizeEstimate: res.VsizeEstimate, FeeSats: res.FeeSats}
	for _, in := range res.Inputs {
		nd.Inputs = append(nd.Inputs, store.DraftInput{TxID: in.Txid, Vout: in.Vout, ValueSats: in.Value,
			Branch: in.Branch, Index: in.Idx})
	}
	recipient := store.DraftOutput{Address: to, ValueSats: res.AmountSats, Role: store.RoleRecipient}

	// 6. 잔돈 주소 고르기부터 저장까지는 한 번에 한 요청만 한다(6.7.4절 1, 2, 7단계).
	// 줄 서서 기다리는 시간도 RPC 기한에 든다(6.1.2절). 기한이 끝나면 연결 실패로 보고 502로 끝낸다.
	select {
	case s.sendSem <- struct{}{}:
		defer func() { <-s.sendSem }()
	case <-rctx.Done():
		fail(&corerpc.Error{Method: "초안 만들기", Kind: corerpc.KindConnect, Err: rctx.Err()}, false)
		return
	}
	outs := []store.DraftOutput{recipient}
	if res.HasChange {
		pick, err := store.FindChangeAddress(ctx, s.opts.DB, a.ID)
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			s.serverError(w, "잔돈 주소를 찾지 못했다", err)
			return
		}
		idx, addr := pick.Index, pick.Address
		if !pick.Found {
			idx = pick.NextIndex
			list, err := cl.DeriveAddresses(rctx, a.DescInternal, idx, idx)
			if err != nil {
				fail(err, false)
				return
			}
			if len(list) != 1 || list[0] == "" {
				s.renderSend(w, ctx, http.StatusBadGateway, &a, utxos, nil, msgDeriveCount)
				return
			}
			addr = list[0]
			if err := store.AddChangeAddress(ctx, s.opts.DB, a.ID, idx, addr); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					http.NotFound(w, r)
					return
				}
				s.serverError(w, "잔돈 주소를 저장하지 못했다", err)
				return
			}
		}
		br, ix := 1, idx
		change := store.DraftOutput{Address: addr, ValueSats: res.ChangeSats, Role: store.RoleChange, Branch: &br, Index: &ix}
		var b [1]byte
		if _, err := rand.Read(b[:]); err != nil {
			s.serverError(w, "무작위 값을 만들지 못했다", err)
			return
		}
		if b[0]&1 == 1 {
			outs = []store.DraftOutput{change, recipient}
		} else {
			outs = []store.DraftOutput{recipient, change}
		}
	}
	for i := range outs {
		outs[i].N = i
	}
	nd.Outputs = outs

	// 서명 전 PSBT(6.7.4절 3~6단계). 같은 RPC 기한 안에서 만들고 대조한다.
	addrs := make(map[store.Outpoint]string, len(pool))
	for _, u := range pool {
		addrs[store.Outpoint{TxID: u.TxID, Vout: u.Vout}] = u.Address
	}
	psbt, err := buildUnsignedPSBT(rctx, cl, a, nd.Inputs, addrs, outs, spkHex, res.FeeSats)
	switch {
	case errors.Is(err, psbtcheck.ErrMismatch):
		s.log.Warn("서명 전 PSBT 대조가 어긋났다")
		s.renderSend(w, ctx, http.StatusBadGateway, &a, utxos, nil, msgPSBTMismatch)
		return
	case err != nil:
		// createpsbt는 사람이 넣은 받는 주소를 인자로 받으므로 코어 문구를 싣지 않는다(5.2절).
		var ce *corerpc.Error
		fail(err, errors.As(err, &ce) && ce.Method == "createpsbt")
		return
	}
	// 여러 장 QR(BBQr)로 나눌 수 없을 만큼 크면 저장하지 않는다(6.7.6절).
	if raw, derr := base64.StdEncoding.DecodeString(psbt); derr != nil {
		s.serverError(w, "서명 전 PSBT를 읽지 못했다", errors.New("base64가 아니다"))
		return
	} else if _, cerr := send.BBQrPartCount(len(raw)); errors.Is(cerr, send.ErrBBQrTooBig) {
		bad(msgPSBTTooBig, utxos)
		return
	}
	nd.UnsignedPSBT = psbt
	nd.SingleQR = fitsSingleQR(psbt)
	did, err := store.CreateDraft(ctx, s.opts.DB, nd)
	switch {
	case errors.Is(err, store.ErrDraftConflict), errors.Is(err, store.ErrUTXONotSpendable):
		s.renderSend(w, ctx, http.StatusConflict, &a, utxos, nil, msgDraftConflict)
		return
	case errors.Is(err, store.ErrNotFound):
		http.NotFound(w, r)
		return
	case err != nil:
		s.serverError(w, "초안을 저장하지 못했다", err)
		return
	}
	http.Redirect(w, r, "/send/drafts/"+strconv.FormatInt(did, 10), http.StatusSeeOther)
}

func (s *server) buildDraftView(ctx context.Context, d store.Draft) (*draftView, error) {
	a, err := store.GetAccount(ctx, s.opts.DB, d.AccountID)
	if err != nil {
		return nil, err
	}
	v := &draftView{ID: d.ID, AccountID: d.AccountID, Label: a.Label, Kind: kindText(d.Kind), Status: d.Status,
		StatusText: statusText(d.Status), Rate: send.FormatRate(d.FeeRateX10), Vsize: d.VsizeEstimate, Fee: btcAndSats(d.FeeSats)}
	for _, in := range d.Inputs {
		v.Inputs = append(v.Inputs, draftInRow{TxID: in.TxID, Vout: in.Vout, Amount: btcAndSats(in.ValueSats),
			Branch: branchName(in.Branch), Index: in.Index})
	}
	for _, o := range d.Outputs {
		v.Outputs = append(v.Outputs, draftOutRow{N: o.N, Addr: o.Address, Amount: btcAndSats(o.ValueSats), Role: roleText(o.Role)})
	}
	v.NoPSBT = d.UnsignedPSBT == nil
	v.Compare = buildCompare(a, d)
	if d.UnsignedPSBT != nil {
		v.PSBTText = *d.UnsignedPSBT
		v.SingleQR = d.SingleQR
		if raw, derr := base64.StdEncoding.DecodeString(*d.UnsignedPSBT); derr == nil {
			v.BBQrCount, _ = send.BBQrPartCount(len(raw))
		}
		v.FrameMS = send.BBQrFrameMS
		v.Signed = d.Status == store.DraftStatusSigned
		v.CanImport = d.Status != store.DraftStatusBroadcast
	}
	if d.TxID != nil {
		v.TxID = *d.TxID
		if info, ok := s.bcast.get(d.ID, *d.TxID); ok {
			switch {
			case info.already && d.Status == store.DraftStatusBroadcast:
				v.Already = true
			case !info.already && d.Status == store.DraftStatusSigned:
				v.HasAccept, v.AcceptVsize, v.AcceptFee = true, info.vsize, btcAndSats(info.fee)
			}
		}
	}
	v.CanBroadcast = d.Status == store.DraftStatusSigned
	if d.BroadcastAt != nil {
		v.BroadcastAt = localTime(d.BroadcastAt)
	}
	return v, nil
}

func (s *server) renderDraft(w http.ResponseWriter, ctx context.Context, status int, d store.Draft, msg string) {
	v, err := s.buildDraftView(ctx, d)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Not Found", http.StatusNotFound)
			return
		}
		s.serverError(w, "초안 화면을 만들지 못했다", err)
		return
	}
	s.render(w, status, "draft", pageData{LoggedIn: true, Error: msg, Draft: v})
}

// draftGet은 GET /send/drafts/{id}다(규격 6.7.5절의 33장 몫).
func (s *server) draftGet(w http.ResponseWriter, r *http.Request) {
	id, ok := parseAccountID(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	d, err := store.GetDraft(r.Context(), s.opts.DB, id)
	if errors.Is(err, store.ErrDraftNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, "초안을 읽지 못했다", err)
		return
	}
	s.renderDraft(w, r.Context(), http.StatusOK, d, "")
}

// draftDelete는 POST /send/drafts/{id}/delete다. 전파한 초안은 409다.
func (s *server) draftDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := parseAccountID(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !limitBody(w, r, defaultBodyLimit) {
		return
	}
	ctx := r.Context()
	acct, err := store.DeleteDraft(ctx, s.opts.DB, id)
	if err == nil {
		s.bcast.drop(id)
	}
	switch {
	case errors.Is(err, store.ErrDraftNotFound):
		http.NotFound(w, r)
		return
	case errors.Is(err, store.ErrDraftBroadcast):
		d, gerr := store.GetDraft(ctx, s.opts.DB, id)
		if gerr != nil {
			if errors.Is(gerr, store.ErrDraftNotFound) {
				http.NotFound(w, r)
				return
			}
			s.serverError(w, "초안을 읽지 못했다", gerr)
			return
		}
		s.renderDraft(w, ctx, http.StatusConflict, d, msgDraftBroadcast)
		return
	case err != nil:
		s.serverError(w, "초안을 지우지 못했다", err)
		return
	}
	http.Redirect(w, r, "/send?account="+strconv.FormatInt(acct, 10), http.StatusSeeOther)
}

// ---- JSON API ----

func apiError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// apiFeeRate는 GET /api/fee-rate?account={id}다(규격 6.6.3절). 전송 화면과 같은 함수로 계산한다.
func (s *server) apiFeeRate(w http.ResponseWriter, r *http.Request) {
	id, ok := parseAccountID(r.URL.Query().Get("account"))
	if !ok {
		apiError(w, http.StatusBadRequest, msgSendAccountBad)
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
	sug, err := s.suggest(r.Context())
	if err != nil {
		s.serverError(w, "RPC 설정을 읽지 못했다", err)
		return
	}
	writeJSON(w, http.StatusOK, sug)
}

type apiDraftIn struct {
	TxID      string `json:"txid"`
	Vout      int    `json:"vout"`
	ValueSats int64  `json:"value_sats"`
	Branch    int    `json:"branch"`
	Index     int    `json:"index"`
}

type apiDraftOut struct {
	N         int    `json:"n"`
	Address   string `json:"address"`
	ValueSats int64  `json:"value_sats"`
	Role      string `json:"role"`
	Branch    *int   `json:"branch"`
	Index     *int   `json:"index"`
}

type apiDraft struct {
	ID            int64         `json:"id"`
	AccountID     int64         `json:"account_id"`
	Kind          string        `json:"kind"`
	Status        string        `json:"status"`
	FeeRate       json.Number   `json:"fee_rate_sat_vb"`
	VsizeEstimate int64         `json:"vsize_estimate"`
	FeeSats       int64         `json:"fee_sats"`
	Inputs        []apiDraftIn  `json:"inputs"`
	Outputs       []apiDraftOut `json:"outputs"`
	UnsignedPSBT  *string       `json:"unsigned_psbt"`
	SingleQR      bool          `json:"single_qr"`
	BBQr          *apiBBQr      `json:"bbqr"`
	TxID          *string       `json:"txid"`
	BroadcastAt   *string       `json:"broadcast_at"`
}

// apiBBQr는 초안 객체의 bbqr다(규격 5.5절). 조각은 저장하지 않고 요청마다 다시 만든다.
type apiBBQr struct {
	Parts   []string `json:"parts"`
	FrameMS int      `json:"frame_ms"`
}

func toAPIDraft(d store.Draft) apiDraft {
	o := apiDraft{ID: d.ID, AccountID: d.AccountID, Kind: d.Kind, Status: d.Status,
		FeeRate: json.Number(send.FormatRate(d.FeeRateX10)), VsizeEstimate: d.VsizeEstimate, FeeSats: d.FeeSats,
		Inputs: []apiDraftIn{}, Outputs: []apiDraftOut{}, UnsignedPSBT: d.UnsignedPSBT, SingleQR: d.SingleQR,
		TxID: d.TxID, BroadcastAt: d.BroadcastAt}
	if d.UnsignedPSBT != nil {
		if raw, err := base64.StdEncoding.DecodeString(*d.UnsignedPSBT); err == nil {
			if parts, err := send.EncodeBBQr(raw); err == nil {
				o.BBQr = &apiBBQr{Parts: parts, FrameMS: send.BBQrFrameMS}
			}
		}
	}
	for _, in := range d.Inputs {
		o.Inputs = append(o.Inputs, apiDraftIn{in.TxID, in.Vout, in.ValueSats, in.Branch, in.Index})
	}
	for _, x := range d.Outputs {
		o.Outputs = append(o.Outputs, apiDraftOut{x.N, x.Address, x.ValueSats, x.Role, x.Branch, x.Index})
	}
	return o
}

// apiDraftGet은 GET /api/drafts/{id}다.
func (s *server) apiDraftGet(w http.ResponseWriter, r *http.Request) {
	id, ok := parseAccountID(r.PathValue("id"))
	if !ok {
		apiError(w, http.StatusNotFound, msgDraftNone)
		return
	}
	d, err := store.GetDraft(r.Context(), s.opts.DB, id)
	if errors.Is(err, store.ErrDraftNotFound) {
		apiError(w, http.StatusNotFound, msgDraftNone)
		return
	}
	if err != nil {
		s.serverError(w, "초안을 읽지 못했다", err)
		return
	}
	writeJSON(w, http.StatusOK, toAPIDraft(d))
}

// apiAccountDrafts는 GET /api/accounts/{id}/drafts다. 초안이 없으면 빈 배열이다.
func (s *server) apiAccountDrafts(w http.ResponseWriter, r *http.Request) {
	a, found, err := s.loadAccount(r)
	if err != nil {
		s.serverError(w, "계정을 읽지 못했다", err)
		return
	}
	if !found {
		apiNotFound(w)
		return
	}
	list, err := store.ListDrafts(r.Context(), s.opts.DB, a.ID, 0)
	if errors.Is(err, store.ErrNotFound) {
		apiNotFound(w)
		return
	}
	if err != nil {
		s.serverError(w, "초안을 읽지 못했다", err)
		return
	}
	out := make([]apiDraft, 0, len(list))
	for _, d := range list {
		out = append(out, toAPIDraft(d))
	}
	writeJSON(w, http.StatusOK, map[string]any{"drafts": out})
}
