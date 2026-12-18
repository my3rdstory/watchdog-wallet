package web

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"

	"watchdog-wallet/internal/account"
	"watchdog-wallet/internal/corerpc"
	"watchdog-wallet/internal/psbtcheck"
	"watchdog-wallet/internal/send"
	"watchdog-wallet/internal/store"
)

const (
	msgDraftBusy    = "다른 초안을 만드는 중이다. 잠시 뒤 다시 시도한다"
	msgLegacySplit  = "레거시 계정은 나누기를 지원하지 않는다"
	msgLegacyMerge  = "레거시 계정은 합치기를 지원하지 않는다"
	msgMergeTooMany = "합치기는 UTXO를 200개까지 고른다"
	msgSplitWhy     = "나누면 나중에 필요한 금액만 쓰기 쉬워지지만 출력이 늘어 지금 수수료가 늘고, 합치면 나중의 수수료가 줄지만 합친 UTXO들이 한 사람의 것임이 드러난다."
)

// draftReq는 초안을 만드는 세 POST(전송, 나누기, 합치기)가 같이 쓰는 요청 상태다.
// 노드 연결을 얻은 뒤의 실패 경우와 PSBT 만들기, 저장을 한곳에 둔다.
type draftReq struct {
	s      *server
	w      http.ResponseWriter
	r      *http.Request
	ctx    context.Context
	rctx   context.Context // 이 요청의 RPC 기한(6.1.2절)
	a      store.Account
	utxos  []store.Outpoint
	cl     *corerpc.Client
	render func(status int, msg string) // 각 폼 화면을 status로 다시 그린다
}

func (s *server) newDraftReq(w http.ResponseWriter, r *http.Request, ctx, rctx context.Context, a store.Account,
	utxos []store.Outpoint, cl *corerpc.Client, render func(int, string)) *draftReq {
	return &draftReq{s: s, w: w, r: r, ctx: ctx, rctx: rctx, a: a, utxos: utxos, cl: cl, render: render}
}

func (q *draftReq) bad(msg string) { q.render(http.StatusBadRequest, msg) }

// fail은 RPC 실패를 502 문구로 그린다. hideCore이면 코어 문구를 싣지 않는다(5.2절 예외). 코어 문구는 로그에도 남기지 않는다.
func (q *draftReq) fail(err error, hideCore bool) {
	var ce *corerpc.Error
	if !errors.As(err, &ce) {
		q.s.serverError(q.w, "전송 화면의 RPC가 실패했다", err)
		return
	}
	q.s.log.Warn("전송 화면의 RPC가 실패했다", "method", ce.Method, "kind", ce.Kind.String(), "code", ce.Code)
	text := ce.Error()
	if hideCore {
		text = rpcFailText(ce)
	}
	q.render(http.StatusBadGateway, text)
}

// acquire는 잔돈이나 입금 주소를 고르고 저장하기까지의 구간을 한 번에 한 요청만 지나게 한다(6.7.4절 1, 2, 7단계).
// 줄 서는 시간도 RPC 기한에 든다. 기한이 끝나면 노드 요청 실패가 아니므로 503과 msgDraftBusy로 같은 화면을 다시 그리고 ok가 거짓이다(PRD 5.2절).
func (q *draftReq) acquire() (release func(), ok bool) {
	select {
	case q.s.sendSem <- struct{}{}:
		return func() { <-q.s.sendSem }, true
	case <-q.rctx.Done():
		q.render(http.StatusServiceUnavailable, msgDraftBusy)
		return nil, false
	}
}

// finish는 6.7.4절 3~7단계다. 서명 전 PSBT를 만들어 대조하고, 단일 QR과 BBQr 쪽수를 보고, 초안을 저장해 303으로 보낸다.
func (q *draftReq) finish(nd store.NewDraft, pool []store.SpendableUTXO, outs []store.DraftOutput, recipientSPK string) {
	nd.Outputs = outs
	addrs := make(map[store.Outpoint]string, len(pool))
	for _, u := range pool {
		addrs[store.Outpoint{TxID: u.TxID, Vout: u.Vout}] = u.Address
	}
	psbt, err := buildUnsignedPSBT(q.rctx, q.cl, q.a, nd.Inputs, addrs, outs, recipientSPK, nd.FeeSats)
	switch {
	case errors.Is(err, psbtcheck.ErrMismatch):
		q.s.log.Warn("서명 전 PSBT 대조가 어긋났다")
		q.render(http.StatusBadGateway, msgPSBTMismatch)
		return
	case err != nil:
		// createpsbt는 사람이 넣은 받는 주소를 인자로 받으므로 코어 문구를 싣지 않는다(5.2절).
		var ce *corerpc.Error
		q.fail(err, errors.As(err, &ce) && ce.Method == "createpsbt")
		return
	}
	// 여러 장 QR(BBQr)로 나눌 수 없을 만큼 크면 저장하지 않는다(6.7.6절).
	if raw, derr := base64.StdEncoding.DecodeString(psbt); derr != nil {
		q.s.serverError(q.w, "서명 전 PSBT를 읽지 못했다", errors.New("base64가 아니다"))
		return
	} else if _, cerr := send.BBQrPartCount(len(raw)); errors.Is(cerr, send.ErrBBQrTooBig) {
		q.bad(msgPSBTTooBig)
		return
	}
	nd.UnsignedPSBT = psbt
	nd.SingleQR = fitsSingleQR(psbt)
	did, err := store.CreateDraft(q.ctx, q.s.opts.DB, nd)
	switch {
	case errors.Is(err, store.ErrDraftConflict), errors.Is(err, store.ErrUTXONotSpendable):
		q.render(http.StatusConflict, msgDraftConflict)
		return
	case errors.Is(err, store.ErrNotFound):
		http.NotFound(q.w, q.r)
		return
	case err != nil:
		q.s.serverError(q.w, "초안을 저장하지 못했다", err)
		return
	}
	http.Redirect(q.w, q.r, "/send/drafts/"+strconv.FormatInt(did, 10), http.StatusSeeOther)
}

// ---- 나누기와 합치기 화면 ----

// sendOpView는 나누기와 합치기 폼 화면의 값이다. 거부한 입력값은 담지 않는다.
type sendOpView struct {
	Split     bool // 거짓이면 합치기
	NoAccount bool // 계정을 알 수 없다. 폼을 그리지 않는다
	Legacy    bool // 레거시 계정이다. 폼을 그리지 않는다
	AccountID int64
	Label     string
	Rate      string
	Message   string
	Source    string
	UTXOs     []string
	Why       string
	Unit      string // 오류로 다시 그릴 때 넣었던 조각 금액
	Count     string // 오류로 다시 그릴 때 넣었던 조각 수
}

// opInput은 비밀값 검사를 통과한 나누기·합치기 폼 입력이다.
type opInput struct{ Unit, Count, Rate string }

func opKindName(split bool) string {
	if split {
		return "나누기"
	}
	return "합치기"
}

func (s *server) renderOp(w http.ResponseWriter, status int, split bool, a *store.Account, utxos []store.Outpoint, sug *send.Suggestion, msg string) {
	s.renderOpIn(w, status, split, a, utxos, sug, msg, nil)
}

// renderOpIn은 renderOp에 넣었던 값(in)을 칸에 다시 채운다.
func (s *server) renderOpIn(w http.ResponseWriter, status int, split bool, a *store.Account, utxos []store.Outpoint, sug *send.Suggestion, msg string, in *opInput) {
	v := &sendOpView{Split: split, NoAccount: a == nil, Why: msgSplitWhy}
	if a != nil {
		v.AccountID, v.Label = a.ID, a.Label
		v.Legacy = !canSend(*a)
		if !v.Legacy {
			v.UTXOs = outpointStrings(utxos)
		}
	}
	if sug != nil {
		v.Rate, v.Source, v.Message = sug.RateString(), sug.Source, sug.Message
	}
	if in != nil {
		v.Unit, v.Count, v.Rate = in.Unit, in.Count, in.Rate
	}
	s.render(w, status, "sendop", pageData{LoggedIn: true, Error: msg, SendOp: v})
}

func legacyOpMsg(split bool) string {
	if split {
		return msgLegacySplit
	}
	return msgLegacyMerge
}

func (s *server) splitGet(w http.ResponseWriter, r *http.Request)  { s.opGet(w, r, true) }
func (s *server) mergeGet(w http.ResponseWriter, r *http.Request)  { s.opGet(w, r, false) }
func (s *server) splitPost(w http.ResponseWriter, r *http.Request) { s.opPost(w, r, true) }
func (s *server) mergePost(w http.ResponseWriter, r *http.Request) { s.opPost(w, r, false) }

// opGet은 GET /send/split과 GET /send/merge다(PRD 6.8.2, 6.8.3절).
func (s *server) opGet(w http.ResponseWriter, r *http.Request, split bool) {
	ctx := r.Context()
	q := r.URL.Query()
	id, ok := parseAccountID(q.Get("account"))
	if !ok {
		s.renderOp(w, http.StatusBadRequest, split, nil, nil, nil, msgSendAccountBad)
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
		s.renderOp(w, http.StatusBadRequest, split, &a, nil, nil, legacyOpMsg(split))
		return
	}
	utxos, ok := parseOutpoints(q["utxo"])
	if !ok {
		s.renderOp(w, http.StatusBadRequest, split, &a, nil, nil, msgUTXOBad)
		return
	}
	sug, err := s.suggest(ctx)
	if err != nil {
		s.serverError(w, "RPC 설정을 읽지 못했다", err)
		return
	}
	s.renderOp(w, http.StatusOK, split, &a, utxos, &sug, "")
}

// digitsInt64는 숫자만으로 된 글자를 정수로 읽는다. 부호, 공백, 소수점이 있으면 거짓이다.
func digitsInt64(v string) (int64, bool) {
	if v == "" || len(v) > 18 {
		return 0, false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return n, err == nil
}

// opPost는 POST /send/split과 POST /send/merge다(PRD 6.8절). 6.7.4절의 순서를 따른다.
// 거부한 입력값은 응답과 로그에 되풀이하지 않는다.
func (s *server) opPost(w http.ResponseWriter, r *http.Request, split bool) {
	ctx := r.Context()
	if !s.parseForm(w, r, defaultBodyLimit, "sendop", true) {
		return
	}
	form := r.PostForm

	// 1. 비밀값 검사를 가장 먼저, 모든 글자 칸에 한다(6.4.4절).
	for _, vs := range form {
		for _, v := range vs {
			if account.LooksSecret(v) {
				var a *store.Account
				if idv := form.Get("account_id"); !account.LooksSecret(idv) {
					if id, ok := parseAccountID(idv); ok {
						if acc, err := store.GetAccount(ctx, s.opts.DB, id); err == nil {
							a = &acc
						}
					}
				}
				s.renderOp(w, http.StatusBadRequest, split, a, nil, nil, account.SecretMessage)
				return
			}
		}
	}

	// 비밀값 검사를 통과한 입력은 오류로 다시 그릴 때 칸에 그대로 채운다.
	in := &opInput{Unit: keepField(form.Get("unit_sats"), 64), Count: keepField(form.Get("count"), 64),
		Rate: keepField(form.Get("fee_rate_sat_vb"), 64)}

	// 2. 계정
	id, ok := parseAccountID(form.Get("account_id"))
	if !ok {
		s.renderOpIn(w, http.StatusBadRequest, split, nil, nil, nil, msgSendAccountBad, in)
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
		s.renderOpIn(w, http.StatusBadRequest, split, &a, nil, nil, legacyOpMsg(split), in)
		return
	}

	// 3. 입력 검사
	bad := func(msg string, utxos []store.Outpoint) {
		s.renderOpIn(w, http.StatusBadRequest, split, &a, utxos, nil, msg, in)
	}
	utxos, ok := parseOutpoints(form["utxo"])
	if !ok {
		bad(msgUTXOBad, nil)
		return
	}
	var unit int64
	var count int
	if split {
		if len(utxos) != 1 {
			bad(send.ErrSplitOneUTXO.Error(), utxos)
			return
		}
		unit, ok = digitsInt64(form.Get("unit_sats"))
		if !ok || unit < send.MinUnitSats || unit > send.MaxAmountSats {
			bad(send.ErrBadUnit.Error(), utxos)
			return
		}
		if cv := form.Get("count"); cv != "" { // 비었을 때만 «가능한 최대»다. 0은 직접 쓴 값이라 거부한다
			n, ok := digitsInt64(cv)
			if !ok || n < send.MinSplit || n > send.MaxSplit {
				bad(send.ErrBadCount.Error(), utxos)
				return
			}
			count = int(n)
		}
	} else {
		if len(utxos) < send.MinMerge {
			bad(send.ErrMergeTwoUTXOs.Error(), utxos)
			return
		}
		if len(utxos) > send.MaxInputs {
			bad(msgMergeTooMany, utxos)
			return
		}
	}
	rateX10, err := send.ParseFeeRate(form.Get("fee_rate_sat_vb"))
	if err != nil {
		bad(err.Error(), utxos)
		return
	}

	// 4. 노드
	cl, status, msg, err := s.nodeClient(ctx)
	if err != nil {
		s.serverError(w, "RPC 설정을 읽지 못했다", err)
		return
	}
	if cl == nil {
		s.renderOpIn(w, status, split, &a, utxos, nil, msg, in)
		return
	}
	rctx, cancel := context.WithTimeout(ctx, s.rpcCheck)
	defer cancel()
	q := s.newDraftReq(w, r, ctx, rctx, a, utxos, cl, func(status int, msg string) {
		s.renderOpIn(w, status, split, &a, utxos, nil, msg, in)
	})
	minX10, err := cl.GetMempoolMinFee(rctx)
	if err != nil {
		q.fail(err, false)
		return
	}
	if send.BelowMempoolMin(rateX10, minX10) {
		q.bad(send.BelowMempoolMinMessage(minX10))
		return
	}

	// 5. 쓸 수 있는 UTXO(6.7.2절)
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
		q.bad(msgUTXONotUsable)
		return
	}
	all, err := store.SpendableUTXOs(ctx, s.opts.DB, a.ID)
	if err != nil {
		s.serverError(w, "쓸 수 있는 UTXO를 읽지 못했다", err)
		return
	}
	by := make(map[store.Outpoint]store.SpendableUTXO, len(all))
	for _, u := range all {
		by[store.Outpoint{TxID: u.TxID, Vout: u.Vout}] = u
	}
	pool := make([]store.SpendableUTXO, 0, len(utxos))
	values := make([]int64, 0, len(utxos))
	for _, o := range utxos { // 요청 순서를 지킨다
		u, found := by[o]
		if !found {
			q.bad(msgUTXONotUsable)
			return
		}
		pool = append(pool, u)
		values = append(values, u.ValueSats)
	}

	// 6. 계획
	var amounts []int64
	nd := store.NewDraft{AccountID: a.ID, FeeRateX10: rateX10}
	var planErr error
	if split {
		var p *send.SplitPlan
		p, planErr = send.PlanSplit(a.ScriptType, values[0], unit, count, rateX10)
		if planErr == nil {
			amounts, nd.Kind, nd.FeeSats, nd.VsizeEstimate = p.Outputs, store.DraftKindSplit, p.FeeSats, p.VsizeEst
		}
	} else {
		var p *send.MergePlan
		p, planErr = send.PlanMerge(a.ScriptType, values, rateX10)
		if planErr == nil {
			amounts, nd.Kind, nd.FeeSats, nd.VsizeEstimate = []int64{p.OutputSats}, store.DraftKindMerge, p.FeeSats, p.VsizeEst
		}
	}
	switch {
	case planErr == nil:
	case errors.Is(planErr, send.ErrSplitOneUTXO), errors.Is(planErr, send.ErrMergeTwoUTXOs), errors.Is(planErr, send.ErrBadUnit),
		errors.Is(planErr, send.ErrBadCount), errors.Is(planErr, send.ErrNoTwoPieces), errors.Is(planErr, send.ErrSplitTooBig),
		errors.Is(planErr, send.ErrMergeBelowDust), errors.Is(planErr, send.ErrTooManyInputs), errors.Is(planErr, send.ErrBadFeeRate):
		q.bad(planErr.Error())
		return
	default:
		s.serverError(w, "나누기와 합치기 계획에 실패했다", planErr)
		return
	}
	for _, in := range pool {
		nd.Inputs = append(nd.Inputs, store.DraftInput{TxID: in.TxID, Vout: in.Vout, ValueSats: in.ValueSats,
			Branch: in.Branch, Index: in.Index})
	}

	// 7. 입금 주소 고르기부터 저장까지는 한 번에 한 요청만 한다(6.7.4절 1, 2, 7단계).
	release, ok := q.acquire()
	if !ok {
		return
	}
	defer release()
	n := len(amounts)
	pick, err := store.FindDepositAddresses(ctx, s.opts.DB, a.ID, n)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, "입금 주소를 찾지 못했다", err)
		return
	}
	picks := pick.Free
	if need := n - len(picks); need > 0 {
		start := pick.NextIndex
		list, err := cl.DeriveAddresses(rctx, a.DescExternal, start, start+need-1)
		if err != nil {
			q.fail(err, false)
			return
		}
		if len(list) != need {
			q.render(http.StatusBadGateway, msgDeriveCount)
			return
		}
		for _, ad := range list {
			if ad == "" {
				q.render(http.StatusBadGateway, msgDeriveCount)
				return
			}
		}
		if err := store.AddDepositAddresses(ctx, s.opts.DB, a.ID, start, list); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				http.NotFound(w, r)
				return
			}
			s.serverError(w, "입금 주소를 저장하지 못했다", err)
			return
		}
		for i, ad := range list {
			picks = append(picks, store.DepositAddr{Index: start + i, Address: ad})
		}
	}
	outs := make([]store.DraftOutput, n)
	for i, v := range amounts {
		br, ix := 0, picks[i].Index
		outs[i] = store.DraftOutput{N: i, Address: picks[i].Address, ValueSats: v, Role: store.RoleOwn, Branch: &br, Index: &ix}
	}
	// 조각과 나머지가 순서만으로 드러나지 않게 출력 순서를 섞는다. 주소 번호는 그대로 두고 금액만 자리를 바꾼다.
	if n > 1 {
		for i := n - 1; i > 0; i-- {
			var b [1]byte
			if _, err := rand.Read(b[:]); err != nil {
				s.serverError(w, "무작위 값을 만들지 못했다", err)
				return
			}
			j := int(b[0]) % (i + 1)
			outs[i].ValueSats, outs[j].ValueSats = outs[j].ValueSats, outs[i].ValueSats
		}
	}
	q.finish(nd, pool, outs, "")
}
