package syncer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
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
	abortTimeout     = 5 * time.Second // scanblocks "abort" 한 번의 시간 제한
	maxTipReturns    = 3               // 멤풀 반영 중 새 블록이 보여 6으로 돌아가는 횟수(6.5.11절). maxReorgReturns와 따로 센다
	// msgMempoolFailed는 getdescriptoractivity 멤풀 호출이 실패했을 때 실행 행 error 칸에 적는 글이다(6.5.11절).
	msgMempoolFailed = "멤풀을 반영하지 못했다"
)

// errReorg는 묶음 처리 중 재조직을 알아챘다는 신호다. 그 묶음은 저장하지 않고 6.5.3절의 4로 돌아간다.
var errReorg = errors.New("재조직 신호")

// hooks는 일꾼이 진행 상황을 받는 곳이다.
type hooks struct {
	// begin은 실행 행이 생긴 직후 run_id와 시작 체크포인트를 한 번에 알린다.
	begin  func(runID, cursor int64)
	height func(cursor, target int64)
	// backfill은 되짚기 진행을 알린다. active가 거짓이면 되짚기 중이 아니다(phase는 scan).
	backfill func(active bool, cursor, target int64)
	// mempool은 지금 단계가 멤풀 반영(6.5.3절 9)인지 알린다. 되짚기 중이면 되짚기가 앞선다.
	mempool func(active bool)
	// fees는 지금 단계가 수수료 채우기(6.5.3절 10)인지 알린다. 되짚기 중이면 되짚기가 앞선다.
	fees func(active bool)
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

	tipReturns    int             // 멤풀 반영 중 6으로 돌아간 횟수
	rawTried      map[feeKey]bool // 이번 실행에서 getrawtransaction을 이미 부른 거래(6.6.1절 «거래마다 한 번»). 실행이 끝나면 버린다
	mempoolFailed bool            // 가장 최근 9단계가 멤풀 호출 실패로 건너뛰었다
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

// runAccount는 계정 하나를 한 번 돌린다(PRD 6.5.3절). 지웠거나 지우는 중이면 실행 행 없이 돌아온다.
func (o *Options) runAccount(ctx context.Context, accountID int64, trigger string, hk hooks) {
	// 1단계(계정과 상태 읽기, 실행 행 만들기)는 취소에 끊기지 않게 한다. 막 시작한 실행에 취소가 와도
	// 실행 행이 생기고, execute의 첫 확인이 cancelled로 닫는다(6.5.8절).
	setup := context.WithoutCancel(ctx)
	acct, err := store.GetAccount(setup, o.DB, accountID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			o.Log.Error("동기화할 계정을 읽지 못했다", "account", accountID)
		}
		return
	}
	st, err := store.GetSyncState(setup, o.DB, accountID)
	if err != nil {
		o.Log.Error("동기화 상태를 읽지 못했다", "account", accountID)
		return
	}
	resumed := st.FirstSyncedAt == nil && st.CursorHeight >= 0
	runID, err := store.CreateRun(setup, o.DB, accountID, trigger, st.CursorHeight+1, resumed)
	if err != nil {
		o.Log.Error("실행 기록을 만들지 못했다", "account", accountID)
		return
	}
	if hk.begin != nil {
		hk.begin(runID, st.CursorHeight)
	}
	began := time.Now()
	o.Log.Info("동기화를 시작한다", "account", accountID, "run", runID, "start_height", st.CursorHeight+1)

	r := &run{o: o, hk: hk, acct: acct, runID: runID}
	err = r.execute(ctx, st)

	fin := context.WithoutCancel(ctx)
	if err == nil {
		cur := r.cursor
		errText := ""
		if r.mempoolFailed {
			errText = msgMempoolFailed
		}
		if ferr := store.FinishRunOK(fin, o.DB, accountID, runID, cur, errText); ferr != nil {
			o.Log.Error("실행 기록을 마치지 못했다", "account", accountID, "run", runID)
			return
		}
		o.Log.Info("동기화를 마쳤다", "account", accountID, "run", runID, "end_height", cur, "elapsed_ms", time.Since(began).Milliseconds())
		return
	}
	end := r.cursor
	if s, serr := store.GetSyncState(fin, o.DB, accountID); serr == nil {
		end = s.CursorHeight
	}
	if ctx.Err() != nil {
		// 사용자 취소든 프로세스 종료 신호든 cancelled로 마친다(6.5.8절). error 칸과 last_error는 건드리지 않는다.
		// 행이 안 닫힌 채 남는 것은 kill -9처럼 이 코드가 돌지 못한 경우뿐이고, 그것은 시작할 때 이어받기(6.5.12절)가 interrupted로 고친다.
		if ferr := store.FinishRunFailed(fin, o.DB, accountID, runID, "cancelled", end, ""); ferr != nil {
			o.Log.Error("실행 기록을 마치지 못했다", "account", accountID, "run", runID)
			return
		}
		o.Log.Info("동기화를 취소했다", "account", accountID, "run", runID, "end_height", end,
			"elapsed_ms", time.Since(began).Milliseconds())
		return
	}
	text := describeErr(err)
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

	if err := ctx.Err(); err != nil {
		return err
	}
	node, err := r.o.Node(ctx)
	if err != nil {
		return err
	}
	r.node = node
	if err := ctx.Err(); err != nil { // 노드 팩토리가 돌아온 뒤에도 취소를 확인한다. 노드를 부르기 전에 끝낸다
		return err
	}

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

	// 3. pending_keep 반영(6.5.10절의 POST가 남긴 보관 범위 요청)
	if err := r.applyPendingKeep(ctx, st); err != nil {
		return err
	}

	// 4~11. 재조직 확인, 되짚기, 본 훑기, 다시 확인, 멤풀 반영, 마감 확인.
	// 4로 돌아가는 횟수(reorgReturns)는 세 번까지다. 멤풀 반영 중 6으로 돌아가는 횟수(r.tipReturns)는 따로 센다.
	reorgReturns := 0
	step4 := true
	for {
		if reorgReturns > maxReorgReturns {
			return errors.New(msgReorgLimit)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// 4. 재조직 확인. 멤풀 반영에서 6으로 돌아올 때는 하지 않는다.
		if step4 && r.cursor >= 0 {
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
		step4 = true
		// 5, 6, 7
		if err := r.sweep(ctx); err != nil {
			if errors.Is(err, errReorg) {
				reorgReturns++
				continue
			}
			return err
		}
		// 8. 체크포인트 다시 확인
		if r.cursor < 0 {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		ok, err := r.checkpointMatches(ctx)
		if err != nil {
			return err
		}
		if !ok {
			reorgReturns++
			continue // 4로 돌아간다. 이 횟수도 maxReorgReturns에 센다(6.5.3절 8)
		}
		// 9. 멤풀 반영
		state, err := r.applyMempool(ctx)
		if err != nil {
			return err
		}
		switch state {
		case mpSweep:
			step4 = false // 6으로 돌아간다. 4의 확인은 다시 하지 않는다
			continue
		case mpReorg:
			reorgReturns++
			continue
		}
		// 10. 수수료 채우기
		if err := r.fillFees(ctx); err != nil {
			return err
		}
		// 11. 마감 확인: 9, 10단계 뒤 실행 행을 적기 바로 전에 한 번 더 본다. 다르면 아무것도 적지 않고 4로 돌아간다.
		if err := ctx.Err(); err != nil {
			return err
		}
		ok, err = r.checkpointMatches(ctx)
		if err != nil {
			return err
		}
		if !ok {
			r.mempoolActive(false)
			r.feesActive(false)
			reorgReturns++
			continue
		}
		return nil
	}
}

// applyPendingKeep은 6.5.3절 3단계다. st는 실행 행을 만들기 전에 읽은 스냅숏이다. 이 실행이 시작된 뒤에 들어온
// POST의 값은 가져가지 않고(그 POST가 «끝난 뒤 한 번 더»를 남긴다), 비울 때도 스냅숏과 같은 값일 때만 비운다.
func (r *run) applyPendingKeep(ctx context.Context, st store.SyncState) error {
	if st.PendingKeep[0] == nil && st.PendingKeep[1] == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	newKeep := r.keep
	var added []store.NewAddress
	for b := 0; b < 2; b++ {
		if p := st.PendingKeep[b]; p != nil && *p > r.keep[b] {
			newKeep[b] = *p
		}
		if newKeep[b] > r.keep[b] {
			if err := r.ensureDerived(ctx, b, newKeep[b]); err != nil {
				return err
			}
			for i := r.keep[b] + 1; i <= newKeep[b]; i++ {
				added = append(added, store.NewAddress{Branch: b, Index: i, Address: r.addrs[b][i]})
			}
		}
	}
	// PRD 6.5.3절 3단계: keep_end가 늘어난 주소 체인만 넓히기를 판단한다. 나머지는 남은 되짚기의 마지막 묶음이 판단한다.
	grown := [2]bool{newKeep[0] > r.keep[0], newKeep[1] > r.keep[1]}
	newWindow, wide, err := r.growWindowBranches(ctx, newKeep, r.cursor, grown)
	if err != nil {
		return err
	}
	if r.cursor < 0 {
		wide = nil // 아직 아무것도 훑지 않았다. 본 훑기가 넓어진 창으로 훑는다
	}
	if wide != nil && r.bf != nil {
		// 진행 중인 되짚기와 이어 하나로 합치고 처음부터 다시 훑는다(이벤트 저장은 멱등이다).
		for b := 0; b < 2; b++ {
			if wide.From[b] == nil {
				wide.From[b], wide.To[b] = r.bf.From[b], r.bf.To[b]
			} else if r.bf.From[b] != nil {
				wide.From[b] = r.bf.From[b]
			}
		}
		wide.TargetHeight = max(r.bf.TargetHeight, r.cursor)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := store.ApplyPendingKeep(ctx, r.o.DB, store.PendingKeepResult{AccountID: r.acct.ID,
		Seen: st.PendingKeep, KeepEnd: newKeep, WindowEnd: newWindow, NewAddresses: added, Backfill: wide}); err != nil {
		return err
	}
	r.keep, r.window = newKeep, newWindow
	if wide != nil {
		r.bf = wide
	}
	r.o.Log.Info("보관 범위 요청을 반영했다", "account", r.acct.ID, "run", r.runID)
	return nil
}

// 9단계의 결과다.
const (
	mpDone  = iota // 반영했거나(또는 호출 실패로 건너뛰었다) 10단계로 간다
	mpSweep        // 새 블록이 보여 6으로 돌아간다
	mpReorg        // 되짚기 중 재조직을 알아챘다. 4로 돌아간다
)

func (r *run) feesActive(active bool) {
	if r.hk.fees != nil {
		r.hk.fees(active)
	}
}

func (r *run) mempoolActive(active bool) {
	if r.hk.mempool != nil {
		r.hk.mempool(active)
	}
}

// applyMempool은 6.5.3절의 9단계(PRD 6.5.11절)다.
func (r *run) applyMempool(ctx context.Context) (int, error) {
	for {
		if err := ctx.Err(); err != nil {
			return mpDone, err
		}
		began := time.Now()
		// PRD 6.5.9절: 멤풀 단계에 들어설 때는 늘 팁을 커서에 맞춘다(재조직으로 팁이 낮아진 경우에도 100%).
		r.tip = r.cursor
		r.progress()
		r.mempoolActive(true)

		all, err := r.node.GetDescriptorActivity(ctx, []string{}, r.scanObjects(false), true)
		if err != nil {
			if cerr := ctx.Err(); cerr != nil {
				return mpDone, cerr
			}
			// 멤풀 행은 그대로 두고 건너뛴다. 코어 오류 문구는 로그에 남기지 않는다(6.2.9절).
			method, code := errCode(err)
			r.o.Log.Warn("멤풀을 반영하지 못했다", "account", r.acct.ID, "run", r.runID,
				"rpc_method", method, "rpc_code", code, "error_kind", errKind(err))
			r.mempoolFailed = true
			return mpDone, nil
		}
		if err := ctx.Err(); err != nil { // RPC를 부르기 전에 취소를 확인한다(6.5.8절)
			return mpDone, err
		}
		tip, err := r.node.GetBlockCount(ctx)
		if err != nil {
			return mpDone, err
		}
		if tip > r.cursor && r.tipReturns < maxTipReturns {
			r.tipReturns++
			r.mempoolActive(false)
			return mpSweep, nil
		}

		// 멤풀 이벤트만 쓴다. 블록 해시가 있는 이벤트는 버린다.
		m := store.MempoolResult{AccountID: r.acct.ID, RunID: r.runID}
		newLast := r.last
		events := 0
		for _, ev := range all {
			if ev.Height != nil {
				continue
			}
			pos, ok := r.idx[ev.Address]
			if !ok {
				return mpDone, errors.New("주소 표에 없는 주소의 이벤트가 왔다")
			}
			events++
			if pos[1] > newLast[pos[0]] {
				newLast[pos[0]] = pos[1]
			}
			switch ev.Type {
			case "receive":
				m.Receives = append(m.Receives, store.ReceiveEvent{TxID: ev.TxID, Vout: ev.Vout, ValueSats: ev.AmountSats,
					Address: ev.Address, Branch: pos[0], Index: pos[1]})
			case "spend":
				m.Spends = append(m.Spends, store.SpendEvent{PrevTxID: ev.PrevTxID, PrevVout: ev.PrevVout,
					SpendTxID: ev.SpendTxID, SpendVin: ev.SpendVin, ValueSats: ev.AmountSats, Address: ev.Address})
			}
		}
		if err := ctx.Err(); err != nil { // deriveaddresses를 부르기 전
			return mpDone, err
		}
		newKeep, newAddrs, err := r.growKeep(ctx, newLast)
		if err != nil {
			return mpDone, err
		}
		newWindow, newBF, err := r.growWindow(ctx, newKeep, r.cursor)
		if err != nil {
			return mpDone, err
		}
		m.NewAddresses, m.KeepEnd, m.WindowEnd, m.Backfill = newAddrs, newKeep, newWindow, newBF

		if err := ctx.Err(); err != nil { // 저장하지 않은 결과는 버린다
			return mpDone, err
		}
		if err := store.ApplyMempool(ctx, r.o.DB, m); err != nil {
			return mpDone, err
		}
		r.keep, r.window, r.last = newKeep, newWindow, newLast
		if newBF != nil {
			r.bf = newBF
		}
		r.mempoolFailed = false
		r.o.Log.Info("멤풀을 반영했다", "account", r.acct.ID, "run", r.runID, "events", events,
			"elapsed_ms", time.Since(began).Milliseconds())

		if r.bf == nil {
			return mpDone, nil
		}
		// 탐색 창이 넓어졌다. 되짚기를 마친 뒤 멤풀을 처음부터 다시 반영한다.
		r.mempoolActive(false)
		if err := r.finishBackfill(ctx); err != nil {
			if errors.Is(err, errReorg) {
				return mpReorg, nil
			}
			return mpDone, err
		}
	}
}

// growKeep은 사용 번호로 새 keep_end를 계산하고 늘어난 번호의 주소를 주소 표에 채워 돌려준다(6.5.2절).
func (r *run) growKeep(ctx context.Context, newLast [2]int) ([2]int, []store.NewAddress, error) {
	newKeep := r.keep
	var added []store.NewAddress
	for b := 0; b < 2; b++ {
		if newLast[b] >= 0 {
			newKeep[b] = max(r.keep[b], newLast[b]+keepSpare)
		}
		if newKeep[b] > r.keep[b] {
			if err := r.ensureDerived(ctx, b, newKeep[b]); err != nil {
				return newKeep, nil, err
			}
			for i := r.keep[b] + 1; i <= newKeep[b]; i++ {
				added = append(added, store.NewAddress{Branch: b, Index: i, Address: r.addrs[b][i]})
			}
		}
	}
	return newKeep, added, nil
}

// growWindow는 keep_end가 window_end - 500을 넘은 주소 체인의 탐색 창을 넓히고 되짚기 상태를 돌려준다(6.5.5절).
// 넓힐 것이 없으면 되짚기 상태는 nil이다. 되짚기의 목표 높이는 target이다.
func (r *run) growWindow(ctx context.Context, newKeep [2]int, target int64) ([2]int, *store.Backfill, error) {
	return r.growWindowBranches(ctx, newKeep, target, [2]bool{true, true})
}

// growWindowBranches는 judge가 참인 주소 체인만 넓히기를 판단한다. PRD 6.5.3절 3단계는 keep_end가 늘어난 주소 체인만 판단한다.
func (r *run) growWindowBranches(ctx context.Context, newKeep [2]int, target int64, judge [2]bool) ([2]int, *store.Backfill, error) {
	newWindow := r.window
	wide := &store.Backfill{CursorHeight: -1, TargetHeight: target}
	widened := false
	for b := 0; b < 2; b++ {
		if judge[b] && newKeep[b] > newWindow[b]-windowMargin {
			from, to := newWindow[b]+1, newKeep[b]+windowExtra
			wide.From[b], wide.To[b] = &from, &to
			newWindow[b] = to
			widened = true
			if err := r.ensureDerived(ctx, b, to); err != nil {
				return newWindow, nil, err
			}
		}
	}
	if !widened {
		return newWindow, nil, nil
	}
	return newWindow, wide, nil
}

// sweep은 6.5.3절의 5(남은 되짚기), 6, 7(본 훑기)이다. 재조직을 알아채면 errReorg를 돌려준다.
func (r *run) sweep(ctx context.Context) error {
	if err := r.finishBackfill(ctx); err != nil {
		return err
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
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

// rollback은 맞는 기준점까지 되돌린다(PRD 6.5.6절).
func (r *run) rollback(ctx context.Context) error {
	r.backfillProgress(false, 0, 0)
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

func (r *run) backfillProgress(active bool, cursor, target int64) {
	if r.hk.backfill != nil {
		r.hk.backfill(active, cursor, target)
	}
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
		switch ce.Method {
		case "getblockhash":
			sig = ce.Code == rpcErrOutOfRange
		case "getblockheader":
			sig = ce.Code == rpcErrNotFound || strings.Contains(ce.Message, "not in main chain")
		case "getdescriptoractivity":
			// scanobjects를 해석하지 못할 때의 오류 문구에는 키 조각이 들어갈 수 있어 문구를 로그에 넣지 않는다(6.2.9절).
			sig = (ce.Code == rpcErrNotFound && strings.Contains(ce.Message, "Block not found")) ||
				(ce.Code == rpcErrOutOfRange && strings.Contains(ce.Message, "not in main chain"))
		}
		if sig {
			// 코어 오류 문구는 로그에 남기지 않는다(6.2.9절).
			r.o.Log.Info("활성 체인 밖 블록이라 묶음을 버린다", "account", r.acct.ID, "run", r.runID,
				"rpc_method", ce.Method, "rpc_code", ce.Code)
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

// ensureDerived는 주소 체인 b의 0~upto번 주소를 주소 표에 채운다. 늘어난 번호만 파생한다.
func (r *run) ensureDerived(ctx context.Context, b, upto int) error {
	have := len(r.addrs[b])
	if upto < have {
		return nil
	}
	if err := ctx.Err(); err != nil { // RPC를 부르기 전에 취소를 확인한다(6.5.8절)
		return err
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
		r.backfillProgress(true, r.bf.CursorHeight, r.bf.TargetHeight)
		if err := ctx.Err(); err != nil {
			return err
		}
		start := r.bf.CursorHeight + 1
		if start > r.bf.TargetHeight {
			return errors.New("되짚기 상태가 맞지 않는다")
		}
		end := min(r.bf.CursorHeight+int64(r.o.BatchBlocks), r.bf.TargetHeight)
		if err := r.batch(ctx, true, start, end); err != nil {
			return err
		}
	}
	r.backfillProgress(false, 0, 0)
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

// scan은 scanblocks "start"를 부르고 결과를 돌려준다. 실행 ctx가 취소됐으면 결과가 있어도 ctx.Err()를 돌려준다.
func (r *run) scan(ctx context.Context, objs []corerpc.ScanObject, start, end int64) (*corerpc.ScanBlocksResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	res, err := r.startScan(ctx, objs, start, end)
	if err != nil {
		var ce *corerpc.Error
		if ctx.Err() == nil && errors.As(err, &ce) && strings.Contains(ce.Message, scanBusyMarker) {
			t := time.NewTimer(r.o.ScanBusyRetry)
			select {
			case <-t.C:
			case <-ctx.Done():
				t.Stop()
				return nil, ctx.Err()
			}
			// PRD 6.5.8절: 다시 부르기 직전에도 취소를 확인한다.
			if cerr := ctx.Err(); cerr != nil {
				return nil, cerr
			}
			res, err = r.startScan(ctx, objs, start, end)
		}
	}
	// 취소됐으면 오류든 completed든 그 묶음은 버린다. 노드가 abort를 무시하고 completed:true로 끝낼 수 있다.
	if cerr := ctx.Err(); cerr != nil {
		return nil, cerr
	}
	if err != nil {
		return nil, err
	}
	if !res.Completed {
		return nil, errors.New("scanblocks가 끝까지 돌지 못했다")
	}
	return res, nil
}

// startScan은 scanblocks "start" 한 번을 부른다(PRD 6.5.8절).
//
// start 호출의 ctx는 실행 ctx의 취소에 바로 끊기지 않게 WithoutCancel에서 파생한다. 호출 동안만 도는 감시 고루틴이
// 실행 ctx가 취소되면 scanblocks "abort"를 한 번 보낸다. start가 아직 노드에 걸려 있는 동안에만 보내므로
// (start가 돌아온 뒤에는 stop이 닫혀 보내지 않고, 돌아오기 전에는 우리 start가 노드의 스캔 자리를 쥐고 있다)
// 다른 계정의 스캔을 멈추지 않는다. 취소를 본 순간부터 AbortGrace가 지나도 start가 돌아오지 않으면 start 호출의
// ctx도 취소한다(종료 30초 상한). 이 함수는 감시 고루틴이 끝난 뒤에 돌아온다.
func (r *run) startScan(ctx context.Context, objs []corerpc.ScanObject, start, end int64) (*corerpc.ScanBlocksResult, error) {
	// PRD 6.5.8절: 취소를 본 뒤에는 새 start를 보내지 않는다.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	base := context.WithoutCancel(ctx)
	callCtx, cancelCall := context.WithCancel(base)
	defer cancelCall()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		select {
		case <-stop:
			return
		case <-ctx.Done():
		}
		select {
		case <-stop: // 취소와 start의 반환이 동시에 오면 abort를 보내지 않는다
			return
		default:
		}
		// PRD 6.5.8절: 취소를 본 순간부터 AbortGrace(5초)가 흐른다. abort 호출과 함께 흐르므로 따로 이어 붙이지 않는다.
		t := time.NewTimer(r.o.AbortGrace)
		defer t.Stop()
		abortDone := make(chan struct{})
		go func() {
			defer close(abortDone)
			actx, cancelAbort := context.WithTimeout(base, min(abortTimeout, r.o.AbortGrace))
			defer cancelAbort()
			ok, aerr := r.node.ScanBlocksAbort(actx)
			if aerr != nil {
				r.o.Log.Warn("scanblocks abort를 보내지 못했다", "account", r.acct.ID, "run", r.runID, "error_kind", errKind(aerr))
			} else {
				r.o.Log.Info("scanblocks abort를 보냈다", "account", r.acct.ID, "run", r.runID, "aborted", ok)
			}
		}()
		defer func() { <-abortDone }()
		select {
		case <-stop:
		case <-t.C:
			r.o.Log.Warn("abort 뒤에도 scanblocks가 돌아오지 않아 호출을 끊는다", "account", r.acct.ID, "run", r.runID)
			cancelCall()
		}
	}()
	res, err := r.node.ScanBlocksStart(callCtx, objs, start, end)
	close(stop)
	wg.Wait()
	if ctx.Err() != nil {
		if err != nil {
			r.o.Log.Info("scanblocks start가 돌아왔다", "account", r.acct.ID, "run", r.runID, "error_kind", errKind(err))
		} else {
			r.o.Log.Info("scanblocks start가 돌아왔다", "account", r.acct.ID, "run", r.runID, "completed", res.Completed)
		}
	}
	return res, err
}

// errKind는 로그에 남길 오류 종류다. 문구는 넣지 않는다.
func errKind(err error) string {
	var ce *corerpc.Error
	if errors.As(err, &ce) {
		return ce.Kind.String()
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	return "other"
}

// batch는 묶음 하나를 처리한다(PRD 6.5.4절). 본 훑기와 되짚기가 같다.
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

	newKeep, added, err := r.growKeep(ctx, newLast)
	if err != nil {
		return err
	}
	br.NewAddresses = added

	// 탐색 창 넓히기와 되짚기 상태
	newWindow := r.window
	target := end
	if backfill {
		target = r.bf.TargetHeight
	}
	var newBF *store.Backfill
	if !backfill || end == target {
		newWindow, newBF, err = r.growWindow(ctx, newKeep, target)
		if err != nil {
			return err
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
	// 6.5.4절 5단계: 저장 직전에 본 체크포인트(이 묶음을 저장하기 전의 r.cursor, r.hash)가 아직 활성 체인에 있는지 본다.
	// h_before를 받고 끝 블록 비교를 마친 뒤에 온다. 되짚기 묶음도 bf 커서가 아니라 본 체크포인트를 본다.
	if r.cursor >= 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		ok, err := r.checkpointMatches(ctx)
		if err != nil {
			return err
		}
		if !ok {
			r.o.Log.Info("체크포인트 블록이 바뀌어 묶음을 버린다", "account", r.acct.ID, "run", r.runID)
			return errReorg
		}
	}
	if err := ctx.Err(); err != nil { // 저장하지 않은 묶음은 버린다
		return err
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
