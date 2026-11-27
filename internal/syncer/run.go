package syncer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"watchdog-wallet/internal/corerpc"
	"watchdog-wallet/internal/store"
)

const (
	minCoreVersion   = 290000
	keepSpare        = 10
	windowMargin     = 500
	windowExtra      = 990
	msgNoFilterIndex = "동기화할 수 없다. bitcoin.conf에 blockfilterindex=1을 넣는다"
	msgOldCore       = "코어 버전이 290000 미만이라 동기화할 수 없다. getdescriptoractivity가 없다"
	scanBusyMarker   = "Scan already in progress"
	rpcErrOutOfRange = -8
	rpcErrNotFound   = -5
	maxReorgReturns  = 3
	msgReorgLimit    = "재조직 확인으로 세 번 돌아가도 블록 해시가 맞지 않는다"
)

// errReorg는 묶음 처리 중 재조직을 알아챘다는 신호다. 그 묶음은 저장하지 않고 6.5.3절의 4로 돌아간다.
var errReorg = errors.New("재조직 신호")

// hooks는 일꾼이 진행 상황을 받는 곳이다.
type hooks struct {
	runID  func(id int64)
	start  func(cursor int64) // 실행을 시작할 때 체크포인트
	height func(cursor, target int64)
}

// run은 한 번의 실행이 들고 있는 메모리 상태다.
type run struct {
	o      *Options
	hk     hooks
	node   Node
	acct   store.Account
	runID  int64
	cursor int64
	hash   string
	keep   [2]int
	window [2]int
	last   [2]int // 마지막 사용 번호, 없으면 -1
	bf     *store.Backfill
	passes []store.Pass
	desc   [2]string
	addrs  [2][]string
	idx    map[string][2]int
	tip    int64
	n      int // 처리한 묶음 수
}

// describeErr는 오류를 errText로 바꾼다. 주소, 거래 ID, 금액은 넣지 않는다.
func describeErr(err error) string {
	var ce *corerpc.Error
	if errors.As(err, &ce) {
		switch ce.Kind {
		case corerpc.KindRPC, corerpc.KindStarting:
			return fmt.Sprintf("%s 실패: 코드 %d, %s", ce.Method, ce.Code, ce.Message)
		default:
			return fmt.Sprintf("%s 실패: %s", ce.Method, ce.Kind)
		}
	}
	return err.Error()
}

func errCode(err error) (string, int) {
	var ce *corerpc.Error
	if errors.As(err, &ce) {
		return ce.Method, ce.Code
	}
	return "", 0
}

// runAccount는 계정 하나를 한 번 돌린다(규격 6.5.3절). 지웠거나 지우는 중이면 실행 행 없이 돌아온다.
func (o *Options) runAccount(ctx context.Context, accountID int64, trigger string, hk hooks) {
	acct, err := store.GetAccount(ctx, o.DB, accountID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			o.Log.Error("동기화할 계정을 읽지 못했다", "account", accountID)
		}
		return
	}
	st, err := store.GetSyncState(ctx, o.DB, accountID)
	if err != nil {
		o.Log.Error("동기화 상태를 읽지 못했다", "account", accountID)
		return
	}
	resumed := st.FirstSyncedAt == nil && st.CursorHeight >= 0
	runID, err := store.CreateRun(ctx, o.DB, accountID, trigger, st.CursorHeight+1, resumed)
	if err != nil {
		o.Log.Error("실행 기록을 만들지 못했다", "account", accountID)
		return
	}
	if hk.runID != nil {
		hk.runID(runID)
	}
	if hk.start != nil {
		hk.start(st.CursorHeight)
	}
	began := time.Now()
	o.Log.Info("동기화를 시작한다", "account", accountID, "run", runID, "start_height", st.CursorHeight+1)

	r := &run{o: o, hk: hk, acct: acct, runID: runID}
	err = r.execute(ctx, st)

	fin := context.WithoutCancel(ctx)
	if err == nil {
		cur := r.cursor
		if ferr := store.FinishRunOK(fin, o.DB, accountID, runID, cur); ferr != nil {
			o.Log.Error("실행 기록을 마치지 못했다", "account", accountID, "run", runID)
			return
		}
		o.Log.Info("동기화를 마쳤다", "account", accountID, "run", runID, "end_height", cur, "elapsed_ms", time.Since(began).Milliseconds())
		return
	}
	if ctx.Err() != nil {
		// 프로세스 종료: 실행 행과 last_error를 그대로 둔다(6.5.9절, 6.5.12절). 24장이 interrupted로 고친다.
		o.Log.Info("동기화를 멈췄다", "account", accountID, "run", runID, "end_height", r.cursor)
		return
	}
	text := describeErr(err)
	end := r.cursor
	if s, serr := store.GetSyncState(fin, o.DB, accountID); serr == nil {
		end = s.CursorHeight
	}
	if ferr := store.FinishRunFailed(fin, o.DB, accountID, runID, "error", end, text); ferr != nil {
		o.Log.Error("실행 기록을 마치지 못했다", "account", accountID, "run", runID)
		return
	}
	method, code := errCode(err)
	o.Log.Warn("동기화가 실패했다", "account", accountID, "run", runID, "end_height", end,
		"rpc_method", method, "rpc_code", code, "elapsed_ms", time.Since(began).Milliseconds())
}

func (r *run) execute(ctx context.Context, st store.SyncState) error {
	r.cursor = st.CursorHeight
	if st.CursorHash != nil {
		r.hash = *st.CursorHash
	}
	r.keep, r.window, r.bf = st.KeepEnd, st.WindowEnd, st.Backfill
	r.desc = [2]string{r.acct.DescExternal, r.acct.DescInternal}

	node, err := r.o.Node(ctx)
	if err != nil {
		return err
	}
	r.node = node

	// 2. 노드 확인
	bi, err := node.GetBlockchainInfo(ctx)
	if err != nil {
		return err
	}
	if bi.Chain != r.o.Chain {
		return fmt.Errorf("노드의 chain이 %s이다. 이 인스턴스는 %s다", bi.Chain, r.o.Chain)
	}
	ii, err := node.GetIndexInfo(ctx)
	if err != nil {
		return err
	}
	if !ii.Present {
		return errors.New(msgNoFilterIndex)
	}
	ni, err := node.GetNetworkInfo(ctx)
	if err != nil {
		return err
	}
	if ni.Version < minCoreVersion {
		return errors.New(msgOldCore)
	}

	// 사용 번호와 주소 표
	lu, err := store.LastUsed(ctx, r.o.DB, r.acct.ID)
	if err != nil {
		return err
	}
	for b := 0; b < 2; b++ {
		r.last[b] = -1
		if lu[b] != nil {
			r.last[b] = *lu[b]
		}
	}
	r.idx = map[string][2]int{}
	r.passes = []store.Pass{}
	for b := 0; b < 2; b++ {
		if err := r.ensureDerived(ctx, b, r.window[b]); err != nil {
			return err
		}
	}

	// 4~8. 재조직 확인, 되짚기, 본 훑기, 다시 확인. 4로 돌아가는 횟수는 세 번까지다.
	for returns := 0; ; returns++ {
		if returns > maxReorgReturns {
			return errors.New(msgReorgLimit)
		}
		// 4. 재조직 확인
		if r.cursor >= 0 {
			ok, err := r.checkpointMatches(ctx)
			if err != nil {
				return err
			}
			if !ok {
				if err := r.rollback(ctx); err != nil {
					return err
				}
			}
		}
		// 5, 6, 7
		if err := r.sweep(ctx); err != nil {
			if errors.Is(err, errReorg) {
				continue
			}
			return err
		}
		// 8. 체크포인트 다시 확인
		if r.cursor < 0 {
			return nil
		}
		ok, err := r.checkpointMatches(ctx)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
	}
}

// sweep은 6.5.3절의 5(남은 되짚기), 6, 7(본 훑기)이다. 재조직을 알아채면 errReorg를 돌려준다.
func (r *run) sweep(ctx context.Context) error {
	if err := r.finishBackfill(ctx); err != nil {
		return err
	}
	for {
		tip, err := r.node.GetBlockCount(ctx)
		if err != nil {
			return err
		}
		if r.cursor >= tip {
			return nil
		}
		r.tip = tip
		r.progress()
		for r.cursor < tip {
			end := min(r.cursor+int64(r.o.BatchBlocks), tip)
			if err := r.batch(ctx, false, r.cursor+1, end); err != nil {
				return err
			}
			r.progress()
			if err := r.finishBackfill(ctx); err != nil {
				return err
			}
		}
	}
}

// rollback은 맞는 기준점까지 되돌린다(규격 6.5.6절).
func (r *run) rollback(ctx context.Context) error {
	anchors, err := store.ListAnchors(ctx, r.o.DB, r.acct.ID)
	if err != nil {
		return err
	}
	to, hash := int64(-1), ""
	for _, a := range anchors {
		h, err := r.node.GetBlockHash(ctx, a.Height)
		if err != nil {
			var ce *corerpc.Error
			if errors.As(err, &ce) && ce.Kind == corerpc.KindRPC && ce.Code == rpcErrOutOfRange {
				continue
			}
			return err
		}
		if h == a.Hash {
			to, hash = a.Height, a.Hash
			break
		}
	}
	if err := store.Rollback(ctx, r.o.DB, r.acct.ID, r.runID, to, hash); err != nil {
		return err
	}
	st, err := store.GetSyncState(ctx, r.o.DB, r.acct.ID)
	if err != nil {
		return err
	}
	lu, err := store.LastUsed(ctx, r.o.DB, r.acct.ID)
	if err != nil {
		return err
	}
	for b := 0; b < 2; b++ {
		r.last[b] = -1
		if lu[b] != nil {
			r.last[b] = *lu[b]
		}
	}
	r.cursor, r.hash, r.bf = st.CursorHeight, "", st.Backfill
	if st.CursorHash != nil {
		r.hash = *st.CursorHash
	}
	r.o.Log.Info("재조직으로 되돌렸다", "account", r.acct.ID, "run", r.runID, "rollback_to", to)
	return nil
}

func (r *run) progress() {
	if r.hk.height != nil {
		r.hk.height(r.cursor, r.tip)
	}
}

// batchErr는 묶음 안의 RPC 오류 가운데 블록이 사라졌거나 활성 체인 밖이라는 오류를 재조직 신호로 바꾼다
// (6.5.6절). 그 밖의 오류는 그대로 돌려준다.
func (r *run) batchErr(err error) error {
	var ce *corerpc.Error
	if errors.As(err, &ce) && ce.Kind == corerpc.KindRPC {
		sig := false
		logMsg := false
		switch ce.Method {
		case "getblockhash":
			sig = ce.Code == rpcErrOutOfRange
		case "getblockheader":
			sig = ce.Code == rpcErrNotFound || strings.Contains(ce.Message, "not in main chain")
			logMsg = true // 인자가 블록 해시 하나라 문구에 비밀값이 들어갈 수 없다
		case "getdescriptoractivity":
			// scanobjects를 해석하지 못할 때의 오류 문구에는 키 조각이 들어갈 수 있어 문구를 로그에 넣지 않는다(6.2.9절).
			sig = (ce.Code == rpcErrNotFound && strings.Contains(ce.Message, "Block not found")) ||
				(ce.Code == rpcErrOutOfRange && strings.Contains(ce.Message, "not in main chain"))
		}
		if sig {
			if logMsg {
				r.o.Log.Info("활성 체인 밖 블록이라 묶음을 버린다", "account", r.acct.ID, "run", r.runID,
					"rpc_method", ce.Method, "rpc_code", ce.Code, "rpc_message", ce.Message)
			} else {
				r.o.Log.Info("활성 체인 밖 블록이라 묶음을 버린다", "account", r.acct.ID, "run", r.runID,
					"rpc_method", ce.Method, "rpc_code", ce.Code)
			}
			return errReorg
		}
	}
	return err
}

// checkpointMatches는 getblockhash(cursor)가 cursor_hash와 같은지 본다. 높이 범위 밖 오류는 다른 것으로 본다.
func (r *run) checkpointMatches(ctx context.Context) (bool, error) {
	h, err := r.node.GetBlockHash(ctx, r.cursor)
	if err != nil {
		var ce *corerpc.Error
		if errors.As(err, &ce) && ce.Kind == corerpc.KindRPC && ce.Code == rpcErrOutOfRange {
			return false, nil
		}
		return false, err
	}
	return h == r.hash, nil
}

// ensureDerived는 갈래 b의 0~upto번 주소를 주소 표에 채운다. 늘어난 번호만 파생한다.
func (r *run) ensureDerived(ctx context.Context, b, upto int) error {
	have := len(r.addrs[b])
	if upto < have {
		return nil
	}
	list, err := r.node.DeriveAddresses(ctx, r.desc[b], have, upto)
	if err != nil {
		return err
	}
	if len(list) != upto-have+1 {
		return errors.New("deriveaddresses가 돌려준 주소 수가 맞지 않는다")
	}
	for i, a := range list {
		r.addrs[b] = append(r.addrs[b], a)
		r.idx[a] = [2]int{b, have + i}
	}
	return nil
}

func (r *run) finishBackfill(ctx context.Context) error {
	for r.bf != nil {
		start := r.bf.CursorHeight + 1
		if start > r.bf.TargetHeight {
			return errors.New("되짚기 상태가 맞지 않는다")
		}
		end := min(r.bf.CursorHeight+int64(r.o.BatchBlocks), r.bf.TargetHeight)
		if err := r.batch(ctx, true, start, end); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) scanObjects(backfill bool) []corerpc.ScanObject {
	var objs []corerpc.ScanObject
	for b := 0; b < 2; b++ {
		if backfill {
			if r.bf.From[b] == nil || r.bf.To[b] == nil {
				continue
			}
			objs = append(objs, corerpc.ScanObject{Desc: r.desc[b], Range: [2]int{*r.bf.From[b], *r.bf.To[b]}})
		} else {
			objs = append(objs, corerpc.ScanObject{Desc: r.desc[b], Range: [2]int{0, r.window[b]}})
		}
	}
	return objs
}

func (r *run) pause(ctx context.Context) error {
	if r.n == 0 || r.o.BatchPause <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(r.o.BatchPause)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *run) scan(ctx context.Context, objs []corerpc.ScanObject, start, end int64) (*corerpc.ScanBlocksResult, error) {
	res, err := r.node.ScanBlocksStart(ctx, objs, start, end)
	if err != nil {
		var ce *corerpc.Error
		if errors.As(err, &ce) && strings.Contains(ce.Message, scanBusyMarker) {
			t := time.NewTimer(r.o.ScanBusyRetry)
			select {
			case <-t.C:
			case <-ctx.Done():
				t.Stop()
				return nil, ctx.Err()
			}
			res, err = r.node.ScanBlocksStart(ctx, objs, start, end)
		}
	}
	if err != nil {
		return nil, err
	}
	if !res.Completed {
		return nil, errors.New("scanblocks가 끝까지 돌지 못했다")
	}
	return res, nil
}

// batch는 묶음 하나를 처리한다(규격 6.5.4절). 본 훑기와 되짚기가 같다.
func (r *run) batch(ctx context.Context, backfill bool, start, end int64) error {
	if err := r.pause(ctx); err != nil {
		return err
	}
	r.n++
	began := time.Now()
	objs := r.scanObjects(backfill)

	hBefore, err := r.node.GetBlockHash(ctx, end)
	if err != nil {
		return r.batchErr(err)
	}
	res, err := r.scan(ctx, objs, start, end)
	if err != nil {
		return err
	}

	times := map[string]int64{}
	var events []corerpc.ActivityEvent
	if len(res.RelevantBlocks) > 0 {
		for _, h := range res.RelevantBlocks {
			hd, err := r.node.GetBlockHeader(ctx, h)
			if err != nil {
				return r.batchErr(err)
			}
			if hd.Confirmations < 0 {
				r.o.Log.Info("활성 체인 밖 블록이라 묶음을 버린다", "account", r.acct.ID, "run", r.runID,
					"rpc_method", "getblockheader", "confirmations", hd.Confirmations)
				return errReorg
			}
			times[h] = hd.Time
		}
		events, err = r.node.GetDescriptorActivity(ctx, res.RelevantBlocks, objs, false)
		if err != nil {
			return r.batchErr(err)
		}
	}

	hAfter, err := r.node.GetBlockHash(ctx, end)
	if err != nil {
		return r.batchErr(err)
	}
	if hAfter != hBefore {
		r.o.Log.Info("묶음을 훑는 동안 블록이 바뀌어 묶음을 버린다", "account", r.acct.ID, "run", r.runID)
		return errReorg
	}

	// 이벤트 변환과 사용 번호
	br := store.BatchResult{AccountID: r.acct.ID, RunID: r.runID, BlockTimes: times}
	newLast := r.last
	touch := func(b, i int) {
		if i > newLast[b] {
			newLast[b] = i
		}
	}
	for _, ev := range events {
		pos, ok := r.idx[ev.Address]
		if !ok {
			return errors.New("주소 표에 없는 주소의 이벤트가 왔다")
		}
		if ev.Height == nil {
			return errors.New("확정 이벤트에 높이가 없다")
		}
		touch(pos[0], pos[1])
		switch ev.Type {
		case "receive":
			br.Receives = append(br.Receives, store.ReceiveEvent{TxID: ev.TxID, Vout: ev.Vout, ValueSats: ev.AmountSats,
				Address: ev.Address, Branch: pos[0], Index: pos[1], BlockHeight: *ev.Height, BlockHash: ev.BlockHash})
		case "spend":
			br.Spends = append(br.Spends, store.SpendEvent{PrevTxID: ev.PrevTxID, PrevVout: ev.PrevVout,
				SpendTxID: ev.SpendTxID, SpendVin: ev.SpendVin, ValueSats: ev.AmountSats,
				Address: ev.Address, BlockHeight: *ev.Height, BlockHash: ev.BlockHash})
		}
	}

	newKeep := r.keep
	for b := 0; b < 2; b++ {
		if newLast[b] >= 0 {
			newKeep[b] = max(r.keep[b], newLast[b]+keepSpare)
		}
		if newKeep[b] > r.keep[b] {
			if err := r.ensureDerived(ctx, b, newKeep[b]); err != nil {
				return err
			}
			for i := r.keep[b] + 1; i <= newKeep[b]; i++ {
				br.NewAddresses = append(br.NewAddresses, store.NewAddress{Branch: b, Index: i, Address: r.addrs[b][i]})
			}
		}
	}

	// 탐색 창 넓히기와 되짚기 상태
	newWindow := r.window
	target := end
	if backfill {
		target = r.bf.TargetHeight
	}
	var newBF *store.Backfill
	if !backfill || end == target {
		wide := &store.Backfill{CursorHeight: -1, TargetHeight: target}
		widened := false
		for b := 0; b < 2; b++ {
			if newKeep[b] > newWindow[b]-windowMargin {
				from, to := newWindow[b]+1, newKeep[b]+windowExtra
				wide.From[b], wide.To[b] = &from, &to
				newWindow[b] = to
				widened = true
				if err := r.ensureDerived(ctx, b, to); err != nil {
					return err
				}
			}
		}
		if widened {
			newBF = wide
		}
	} else {
		newBF = &store.Backfill{From: r.bf.From, To: r.bf.To, CursorHeight: end, TargetHeight: target}
	}

	// passes
	p := store.Pass{Kind: "scan", FromHeight: start, ToHeight: end}
	if backfill {
		p.Kind = "backfill"
		if r.bf.From[0] != nil {
			p.External = &[2]int{*r.bf.From[0], *r.bf.To[0]}
		}
		if r.bf.From[1] != nil {
			p.Internal = &[2]int{*r.bf.From[1], *r.bf.To[1]}
		}
	}
	newPasses := store.AppendPass(r.passes, p)

	br.KeepEnd, br.WindowEnd, br.Backfill, br.Passes = newKeep, newWindow, newBF, newPasses
	if !backfill {
		br.SetCursor, br.CursorHeight, br.CursorHash = true, end, hBefore
	}
	if err := store.ApplyBatch(ctx, r.o.DB, br); err != nil {
		return err
	}

	r.keep, r.window, r.last, r.bf, r.passes = newKeep, newWindow, newLast, newBF, newPasses
	if !backfill {
		r.cursor, r.hash = end, hBefore
	}
	kind := "scan"
	if backfill {
		kind = "backfill"
	}
	r.o.Log.Info("묶음을 반영했다", "account", r.acct.ID, "run", r.runID, "kind", kind,
		"from_height", start, "to_height", end, "blocks", len(res.RelevantBlocks), "events", len(events),
		"elapsed_ms", time.Since(began).Milliseconds())
	return nil
}
