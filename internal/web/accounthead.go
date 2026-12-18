package web

import (
	"context"
	"time"

	"watchdog-wallet/internal/store"
)

// accountHead는 계정 요약과 그 아래 화면(거래, UTXO, 주소, 점검)이 함께 쓰는 위쪽 영역이다.
// 계정 이름과 단추, 확정·미확인·합계 잔액, 계정 메뉴를 늘 같은 자리에 보인다.
type accountHead struct {
	ID           int64
	Label        string
	ScriptName   string
	CanSend      bool
	Confirmed    amount
	Unconfirmed  amount
	Total        amount
	FirstSynced  bool
	Recollecting bool
	Stale        bool
	Tab          string // summary, transactions, utxos, addr0, addr1, check. 주소 검색은 빈 값
}

// headTarget은 화면 이름과 화면 값에서 계정 ID와 고른 메뉴를 찾는다. 계정 화면이 아니면 0이다.
func (d *pageData) headTarget(name string) (int64, string) {
	switch name {
	case "transactions":
		if d.Tx != nil {
			return d.Tx.ID, "transactions"
		}
	case "utxos":
		if d.Utxo != nil {
			return d.Utxo.ID, "utxos"
		}
	case "utxo_check":
		if d.Utxo != nil {
			return d.Utxo.ID, "check"
		}
	case "addresses":
		if d.Addr != nil {
			if d.Addr.Branch == 1 {
				return d.Addr.ID, "addr1"
			}
			return d.Addr.ID, "addr0"
		}
	case "address_search":
		if d.Addr != nil {
			return d.Addr.ID, ""
		}
	}
	return 0, ""
}

// fillHead는 계정 화면이면 pageData.Head를 채운다. 읽지 못하면 위쪽 영역 없이 그린다.
func (s *server) fillHead(name string, d *pageData) {
	if d.Head != nil {
		return
	}
	if name == "account" && d.Acct != nil {
		v := d.Acct
		d.Head = &accountHead{ID: v.ID, Label: v.Label, ScriptName: v.ScriptName, CanSend: v.CanSend,
			Confirmed: v.Confirmed, Unconfirmed: v.Unconfirmed, Total: v.Total,
			FirstSynced: v.FirstSynced, Recollecting: v.Recollecting, Stale: d.Stale, Tab: "summary"}
		return
	}
	id, tab := d.headTarget(name)
	if id <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, err := store.GetAccount(ctx, s.opts.DB, id)
	if err != nil {
		s.log.Debug("계정 위쪽 영역을 읽지 못했다", "error", err)
		return
	}
	rc, err := s.recollecting(ctx, a)
	if err != nil {
		s.log.Debug("계정 위쪽 영역을 읽지 못했다", "error", err)
		return
	}
	d.Head = &accountHead{ID: a.ID, Label: a.Label, ScriptName: scriptName(a.ScriptType), CanSend: canSend(a),
		Confirmed: btcAndSats(a.Balance.ConfirmedSats), Unconfirmed: btcAndSats(a.Balance.UnconfirmedSats),
		Total: btcAndSats(a.Balance.TotalSats), FirstSynced: a.FirstSyncedAt != nil, Recollecting: rc,
		Stale: s.nodeUnreachable(), Tab: tab}
}
