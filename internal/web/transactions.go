package web

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"watchdog-wallet/internal/store"
)

const (
	catAll      = "all"
	catIncoming = "incoming"
	catOutgoing = "outgoing"

	msgCategoryBad = "category는 all, incoming, outgoing 가운데 하나로 넣는다."
)

// txRowView는 거래 목록의 한 행이다. 값은 API와 같은 store.TxRow 메서드에서 온다.
type txRowView struct {
	No              int // 거래 번호: 가장 오래된 거래가 1번이다. 새 거래가 와도 앞 번호는 그대로다
	TxID            string
	Confirmations   string // 숫자 또는 «미확인»
	TxTime          string // 거래 시각(현지 시각)
	Received        amount
	Sent            amount
	Net             amount
	Fee             amount // FeeKnown일 때만 뜻이 있다
	FeeKnown        bool   // 거짓이면 «수수료 모름»을 그린다
	FeeSats         string // data-fee-sats: 정수, 모르면 빈 값
	FeePaidBySender bool
	NetSats         int64
	Category        string
	CategoryText    string
	InternalMove    bool
}

type txPage struct {
	ID         int64
	Category   string // 잘못된 category이면 빈 값
	TotalCount int
	Rows       []txRowView
	Next       string
}

func toTxRowView(cursor int64, t store.TxRow) txRowView {
	v := txRowView{
		TxID: t.TxID, Confirmations: "미확인", TxTime: formatLocal(time.Unix(t.TxTime, 0)),
		Received: btcAndSats(t.ReceivedSats), Sent: btcAndSats(t.SentSats), Net: btcAndSats(t.NetSats),
		NetSats:         t.NetSats,
		FeePaidBySender: t.FeePaidBySender(), Category: t.Category(), InternalMove: t.InternalMove(),
	}
	if t.BlockHeight != nil {
		v.Confirmations = strconv.FormatInt(confirmations(cursor, t.BlockHeight), 10)
	}
	if t.FeeSats != nil {
		v.Fee, v.FeeKnown = btcAndSats(*t.FeeSats), true
		v.FeeSats = strconv.FormatInt(*t.FeeSats, 10)
	}
	if v.Category == catIncoming {
		v.CategoryText = "입금"
	} else {
		v.CategoryText = "출금"
	}
	return v
}

func (s *server) renderTx(w http.ResponseWriter, status int, tp *txPage, msg string) {
	s.render(w, status, "transactions", pageData{LoggedIn: true, Tx: tp, Error: msg})
}

// transactionsGet은 GET /accounts/{id}/transactions?category=...&page=N이다(PRD 5.4절).
// 잘못된 category와 page는 같은 화면을 행 없이 400으로 그린다. 넣은 값은 되풀이하지 않는다.
func (s *server) transactionsGet(w http.ResponseWriter, r *http.Request) {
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
	cat := catAll
	if q.Has("category") {
		cat = q.Get("category")
	}
	switch cat {
	case catAll, catIncoming, catOutgoing:
	default:
		s.renderTx(w, http.StatusBadRequest, &txPage{ID: a.ID, Rows: []txRowView{}}, msgCategoryBad)
		return
	}
	tp := &txPage{ID: a.ID, Category: cat, Rows: []txRowView{}}
	page, ok := parsePage(q)
	if !ok {
		s.renderTx(w, http.StatusBadRequest, tp, msgPageBad)
		return
	}
	cursor, list, err := store.ListTransactionsAtCursor(r.Context(), s.opts.DB, a.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		s.serverError(w, "거래를 읽지 못했다", err)
		return
	}
	if cat != catAll {
		kept := list[:0:0]
		for _, t := range list {
			if t.Category() == cat {
				kept = append(kept, t)
			}
		}
		list = kept
	}
	tp.TotalCount = len(list)
	from, to := pageSlice(page, len(list))
	for i, t := range list[from:to] {
		v := toTxRowView(cursor, t)
		v.No = len(list) - (from + i) // 목록은 최신이 위라 맨 아래(가장 오래된 거래)가 1번이다
		tp.Rows = append(tp.Rows, v)
	}
	tp.Next = nextPageLink(r, page, len(list))
	s.renderTx(w, http.StatusOK, tp, "")
}
