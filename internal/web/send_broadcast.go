package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"watchdog-wallet/internal/store"
)

const (
	msgBroadcastNeedSigned = "먼저 서명본을 들여온다"
	msgBroadcastBadReply   = "sendrawtransaction: 잘못된 응답"

	bcastMax = 256 // 메모리 맵의 크기 상한

	broadcastSaveTimeout = 10 * time.Second // 전파한 뒤 하는 DB 갱신의 시간 제한(요청이 끊겨도 끝낸다)
)

// bcastInfo는 초안 화면에 한 번 보여 줄 testmempoolaccept 결과다.
// 쿼리 문자열을 믿지 않으려고 서버 메모리에 둔다. 초안의 현재 txid와 맞을 때만 쓴다.
type bcastInfo struct {
	txid    string
	vsize   int64
	fee     int64
	already bool // txn-already-in-mempool, txn-already-known으로 전파됨으로 바꿨다
}

type bcastStore struct {
	mu sync.Mutex
	m  map[int64]bcastInfo
}

func (b *bcastStore) put(id int64, info bcastInfo) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.m == nil {
		b.m = map[int64]bcastInfo{}
	}
	if _, ok := b.m[id]; !ok && len(b.m) >= bcastMax {
		for k := range b.m { // 아무거나 하나 버린다. 사라져도 화면의 보조 줄만 빠진다.
			delete(b.m, k)
			break
		}
	}
	b.m[id] = info
}

func (b *bcastStore) get(id int64, txid string) (bcastInfo, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	info, ok := b.m[id]
	if !ok || !strings.EqualFold(info.txid, txid) {
		return bcastInfo{}, false
	}
	return info, true
}

func (b *bcastStore) drop(id int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.m, id)
}

// draftBroadcast는 POST /send/drafts/{id}/broadcast다(PRD 6.7.9절).
// 로그에 거래 ID, 원시 거래, 금액, 코어 문구를 남기지 않는다.
func (s *server) draftBroadcast(w http.ResponseWriter, r *http.Request) {
	id, ok := parseAccountID(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !limitBody(w, r, defaultBodyLimit) {
		return
	}
	ctx := r.Context()
	d, err := store.GetDraft(ctx, s.opts.DB, id)
	if errors.Is(err, store.ErrDraftNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.serverError(w, "초안을 읽지 못했다", err)
		return
	}
	redirect := func() {
		http.Redirect(w, r, "/send/drafts/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
	}
	switch d.Status {
	case store.DraftStatusBroadcast:
		redirect()
		return
	case store.DraftStatusSigned:
	default:
		s.renderDraft(w, ctx, http.StatusConflict, d, msgBroadcastNeedSigned)
		return
	}
	if d.SignedTxHex == nil || d.TxID == nil {
		s.serverError(w, "서명한 초안에 서명본이 없다", errors.New("signed_tx_hex나 txid가 비었다"))
		return
	}

	cl, status, msg, err := s.nodeClient(ctx)
	if err != nil {
		s.serverError(w, "RPC 설정을 읽지 못했다", err)
		return
	}
	if cl == nil {
		s.renderDraft(w, ctx, status, d, msg)
		return
	}
	rctx, cancel := context.WithTimeout(ctx, s.rpcCheck)
	defer cancel()
	got, err := cl.SendRawTransaction(rctx, *d.SignedTxHex)
	if err != nil {
		s.draftRPCFail(w, ctx, d, err, false)
		return
	}
	if !strings.EqualFold(got, *d.TxID) {
		s.log.Warn("sendrawtransaction이 저장한 거래와 다른 거래 ID를 돌려줬다", "draft", id)
		s.renderDraft(w, ctx, http.StatusBadGateway, d, msgBroadcastBadReply)
		return
	}
	// 거래는 이미 퍼졌다. 요청이 끊겨도 기록과 동기화 요청은 끝낸다.
	sctx, scancel := context.WithTimeout(context.WithoutCancel(ctx), broadcastSaveTimeout)
	defer scancel()
	err = store.MarkDraftBroadcast(sctx, s.opts.DB, id, *d.SignedTxHex, *d.TxID)
	if errors.Is(err, store.ErrDraftNotFound) {
		// 그사이 초안이 지워졌다. 거래는 이미 퍼졌으니 동기화는 요청한다(지우는 중인 계정은 Request가 받지 않는다).
		s.sync.Request(d.AccountID, "broadcast")
		http.NotFound(w, r)
		return
	}
	if errors.Is(err, store.ErrDraftBroadcast) {
		redirect()
		return
	}
	if s.draftSaveFail(w, r, id, err, "초안을 전파함으로 바꾸지 못했다") {
		return
	}
	s.bcast.drop(id)
	s.sync.Request(d.AccountID, "broadcast")
	redirect()
}
