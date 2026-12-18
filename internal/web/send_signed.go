package web

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"

	"watchdog-wallet/internal/account"
	"watchdog-wallet/internal/corerpc"
	"watchdog-wallet/internal/send"
	"watchdog-wallet/internal/store"
)

const (
	msgSignedBroadcast = "이미 전파한 초안이라 서명본을 들여올 수 없다"
	msgMempoolReject   = "testmempoolaccept가 거래를 받아들이지 않았다"
	msgSignedBody      = "요청 본문을 읽지 못했다. 폼을 다시 열어 보낸다."

	// signedMaxMemory는 multipart를 메모리에서만 읽는 상한이다. 본문 상한(1MiB)보다 커서 임시 파일이 생기지 않는다.
	signedMaxMemory = 2 * defaultBodyLimit
)

// readSigned는 본문을 읽고 payload와 file을 돌려준다. 응답을 이미 썼으면 ok가 거짓이다.
// 본문 오류(400)는 초안 화면으로 그려야 하므로 bodyErr로 알린다.
func (s *server) readSigned(w http.ResponseWriter, r *http.Request) (payload string, file []byte, bodyErr, ok bool) {
	if r.ContentLength > defaultBodyLimit {
		tooLarge(w)
		return "", nil, false, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, defaultBodyLimit)
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var err error
	if mt == "multipart/form-data" {
		err = r.ParseMultipartForm(signedMaxMemory)
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
	} else {
		err = r.ParseForm()
	}
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			tooLarge(w)
			return "", nil, false, false
		}
		return "", nil, true, false
	}
	payload = r.PostForm.Get("payload")
	if r.MultipartForm != nil {
		if fhs := r.MultipartForm.File["file"]; len(fhs) > 0 {
			f, err := fhs[0].Open()
			if err != nil {
				return "", nil, true, false
			}
			defer f.Close()
			file, err = io.ReadAll(io.LimitReader(f, defaultBodyLimit+1))
			if err != nil || len(file) > defaultBodyLimit {
				return "", nil, true, false
			}
		}
	}
	return payload, file, false, true
}

// draftRPCFail은 초안 화면의 RPC 실패(서명본 검증, 전파)를 502 문구로 그린다. hideCore이면 코어 문구를 싣지 않는다(5.2절 예외).
func (s *server) draftRPCFail(w http.ResponseWriter, ctx context.Context, d store.Draft, err error, hideCore bool) {
	var ce *corerpc.Error
	if !errors.As(err, &ce) {
		s.serverError(w, "초안 화면의 RPC가 실패했다", err)
		return
	}
	s.log.Warn("초안 화면의 RPC가 실패했다", "method", ce.Method, "kind", ce.Kind.String(), "code", ce.Code)
	text := ce.Error()
	if hideCore {
		text = rpcFailText(ce)
	}
	s.renderDraft(w, ctx, http.StatusBadGateway, d, text)
}

// draftSignedPost는 POST /send/drafts/{id}/signed다(PRD 6.7.8절).
// 넣은 글, 거래 ID, 코어 문구는 로그에 남기지 않는다.
func (s *server) draftSignedPost(w http.ResponseWriter, r *http.Request) {
	id, ok := parseAccountID(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	payload, file, bodyErr, ok := s.readSigned(w, r)
	if !ok && !bodyErr {
		return
	}
	d, err := store.GetDraft(ctx, s.opts.DB, id)
	if errors.Is(err, store.ErrDraftNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, "초안을 읽지 못했다", err)
		return
	}
	if bodyErr {
		s.renderDraftIn(w, ctx, http.StatusBadRequest, d, msgSignedBody, "")
		return
	}
	switch {
	case d.Status == store.DraftStatusBroadcast:
		s.renderDraft(w, ctx, http.StatusConflict, d, msgSignedBroadcast)
		return
	case d.UnsignedPSBT == nil:
		s.renderDraft(w, ctx, http.StatusConflict, d, msgDraftNoPSBT)
		return
	}
	if send.LooksSecretSigned(payload, file) {
		s.renderDraftIn(w, ctx, http.StatusBadRequest, d, account.SecretMessage, "")
		return
	}
	// 비밀값 검사를 통과한 서명본 글은 오류로 다시 그릴 때 칸에 그대로 채운다(파일과 QR 그림은 브라우저가 다시 채우지 못한다).
	keep := ""
	if len(payload) <= 256*1024 {
		keep = payload
	}
	sg, err := send.ClassifySigned(payload, file)
	if err != nil {
		msg := send.MsgSignedFormat
		echo := keep
		if errors.Is(err, send.ErrSignedSecret) {
			msg, echo = account.SecretMessage, ""
		}
		s.renderDraftIn(w, ctx, http.StatusBadRequest, d, msg, echo)
		return
	}

	cl, status, msg, err := s.nodeClient(ctx)
	if err != nil {
		s.serverError(w, "RPC 설정을 읽지 못했다", err)
		return
	}
	if cl == nil {
		s.renderDraftIn(w, ctx, status, d, msg, keep)
		return
	}
	rctx, cancel := context.WithTimeout(ctx, s.rpcCheck)
	defer cancel()

	rawHex := sg.Data
	if sg.Kind == send.SignedPSBT {
		hex, complete, err := cl.FinalizePSBT(rctx, sg.Data)
		if err != nil {
			// 앞 5바이트만 맞고 속이 깨진 PSBT에 코어가 RPC 오류 -22를 돌려주면 사람이 넣은 글의 잘못이다(PRD 6.7.8절 3단계).
			var ce *corerpc.Error
			if errors.As(err, &ce) && ce.Kind == corerpc.KindRPC && ce.Code == -22 {
				s.renderDraftIn(w, ctx, http.StatusBadRequest, d, send.MsgSignedFormat, keep)
				return
			}
			s.draftRPCFail(w, ctx, d, err, true)
			return
		}
		if !complete {
			s.renderDraftIn(w, ctx, http.StatusBadRequest, d, send.MsgSignedNotFinal, keep)
			return
		}
		rawHex = hex
	}
	tx, err := cl.DecodeRawTransaction(rctx, rawHex)
	if err != nil {
		s.draftRPCFail(w, ctx, d, err, true)
		return
	}
	dec, err := cl.DecodePSBT(rctx, *d.UnsignedPSBT)
	if err != nil {
		s.draftRPCFail(w, ctx, d, err, false)
		return
	}
	if !dec.HasTx {
		s.draftRPCFail(w, ctx, d, &corerpc.Error{Method: "decodepsbt", Kind: corerpc.KindBadResponse, Err: errors.New("tx가 없다")}, false)
		return
	}
	if !send.SameTx(tx, dec) {
		s.renderDraftIn(w, ctx, http.StatusBadRequest, d, send.MsgSignedMismatch, keep)
		return
	}

	acc, err := cl.TestMempoolAccept(rctx, rawHex)
	if err != nil {
		s.draftRPCFail(w, ctx, d, err, false)
		return
	}
	redirect := func() {
		http.Redirect(w, r, "/send/drafts/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
	}
	if !acc.Allowed {
		if acc.RejectReason == "txn-already-in-mempool" || acc.RejectReason == "txn-already-known" {
			sctx, scancel := context.WithTimeout(context.WithoutCancel(ctx), broadcastSaveTimeout)
			defer scancel()
			err := store.MarkDraftBroadcast(sctx, s.opts.DB, id, rawHex, tx.TxID)
			if errors.Is(err, store.ErrDraftBroadcast) {
				redirect()
				return
			}
			if s.draftSaveFail(w, r, id, err, "초안을 전파함으로 바꾸지 못했다") {
				return
			}
			s.bcast.put(id, bcastInfo{txid: tx.TxID, already: true})
			s.sync.Request(d.AccountID, "broadcast")
			redirect()
			return
		}
		msg := msgMempoolReject
		if acc.RejectReason != "" {
			msg += ": " + acc.RejectReason
		}
		s.renderDraftIn(w, ctx, http.StatusBadRequest, d, msg, keep)
		return
	}

	err = store.SaveSignedDraft(ctx, s.opts.DB, id, rawHex, tx.TxID)
	if s.draftSaveFail(w, r, id, err, "서명본을 저장하지 못했다") {
		return
	}
	s.bcast.put(id, bcastInfo{txid: tx.TxID, vsize: acc.Vsize, fee: acc.FeeSats})
	redirect()
}

// draftSaveFail은 SaveSignedDraft와 MarkDraftBroadcast의 오류를 응답으로 바꾼다. 오류가 없으면 거짓이고, 응답을 썼으면 참이다.
func (s *server) draftSaveFail(w http.ResponseWriter, r *http.Request, id int64, err error, logMsg string) bool {
	ctx := r.Context()
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrDraftNotFound):
		http.NotFound(w, r)
	case errors.Is(err, store.ErrDraftBroadcast), errors.Is(err, store.ErrDraftNoPSBT):
		// 그사이 상태가 바뀌었다. 다시 읽은 초안으로 그려야 화면이 실제 상태를 보인다.
		msg := msgSignedBroadcast
		if errors.Is(err, store.ErrDraftNoPSBT) {
			msg = msgDraftNoPSBT
		}
		nd, gerr := store.GetDraft(ctx, s.opts.DB, id)
		if errors.Is(gerr, store.ErrDraftNotFound) {
			http.NotFound(w, r)
			return true
		}
		if gerr != nil {
			s.serverError(w, "초안을 읽지 못했다", gerr)
			return true
		}
		s.renderDraft(w, ctx, http.StatusConflict, nd, msg)
	default:
		s.serverError(w, logMsg, err)
	}
	return true
}
