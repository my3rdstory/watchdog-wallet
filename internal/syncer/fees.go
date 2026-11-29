package syncer

import (
	"context"
	"time"

	"watchdog-wallet/internal/store"
)

// feeKey는 이번 실행에서 getrawtransaction을 이미 부른 거래다. 열쇠를 (txid, block_hash)로 둔다.
// 마감 확인 실패로 4에서 되돌려져 같은 거래가 다른 블록 해시로 다시 생기면 그 블록에서는 처음 부르는 것이라 부른다.
// txid만으로 막으면 새 체인의 블록에서 수수료를 못 채우고 다음 실행까지 미뤄진다.
type feeKey struct{ txid, blockHash string }

// fillFees는 6.5.3절의 10단계(PRD 6.6.1절, 6.6.2절)다. 수수료는 잔액 계산에 넣지 않는다.
// 취소로 끝난 RPC는 실패로 세지 않고(fee_attempts를 늘리지 않고) 취소 오류를 돌려준다.
// 그 밖의 RPC 오류는 기록만 하고 이어 간다. 로그에는 거래 ID, 금액, 블록 해시, 코어 오류 문구를 남기지 않는다(6.2.9절).
func (r *run) fillFees(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	began := time.Now()
	r.progress()
	r.mempoolActive(false)
	r.feesActive(true)

	confirmed, err := store.ConfirmedFeeTargets(ctx, r.o.DB, r.acct.ID)
	if err != nil {
		return err
	}
	var filled, failed int
	if r.rawTried == nil {
		r.rawTried = map[feeKey]bool{}
	}
	for _, t := range confirmed {
		if r.rawTried[feeKey{t.TxID, t.BlockHash}] {
			continue // 앞 회차(마감 확인 실패로 4에서 돌아옴)에 이미 불렀다. 실행마다 한 번이다
		}
		if err := ctx.Err(); err != nil { // RPC를 부르기 전에 취소를 확인한다(6.5.8절)
			return err
		}
		sats, found, err := r.node.GetRawTransactionFee(ctx, t.TxID, t.BlockHash)
		if err != nil {
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
			method, code := errCode(err)
			r.o.Log.Debug("확정 거래의 수수료를 얻지 못했다", "account", r.acct.ID, "run", r.runID,
				"rpc_method", method, "rpc_code", code, "error_kind", errKind(err))
		}
		if err != nil || !found {
			// 실패한 호출만 기록한다. 성공한 거래는 fee_sats가 차서 대상에서 빠지고, 되돌리기로 행이 새로 생기면 다시 채운다.
			// 취소로 끝난 호출은 위에서 돌아갔으므로 기록되지 않는다.
			r.rawTried[feeKey{t.TxID, t.BlockHash}] = true
			failed++
			if err := store.BumpFeeAttempts(ctx, r.o.DB, r.acct.ID, t.TxID); err != nil {
				return err
			}
			continue
		}
		if err := store.SetFee(ctx, r.o.DB, r.acct.ID, t.TxID, sats); err != nil {
			return err
		}
		filled++
	}

	unconfirmed, err := store.UnconfirmedFeeTargets(ctx, r.o.DB, r.acct.ID)
	if err != nil {
		return err
	}
	var mfilled, mfailed int
	for _, txid := range unconfirmed {
		if err := ctx.Err(); err != nil {
			return err
		}
		sats, err := r.node.GetMempoolEntryFee(ctx, txid)
		if err != nil {
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
			// 그사이 멤풀에서 빠졌을 수 있다. NULL로 두고 다음 실행에서 다시 조회한다. fee_attempts는 늘리지 않는다.
			method, code := errCode(err)
			r.o.Log.Debug("미확인 거래의 수수료를 얻지 못했다", "account", r.acct.ID, "run", r.runID,
				"rpc_method", method, "rpc_code", code, "error_kind", errKind(err))
			mfailed++
			continue
		}
		if err := store.SetFee(ctx, r.o.DB, r.acct.ID, txid, sats); err != nil {
			return err
		}
		mfilled++
	}
	r.o.Log.Info("수수료를 채웠다", "account", r.acct.ID, "run", r.runID,
		"confirmed_filled", filled, "confirmed_failed", failed,
		"unconfirmed_filled", mfilled, "unconfirmed_failed", mfailed,
		"elapsed_ms", time.Since(began).Milliseconds())
	return nil
}
