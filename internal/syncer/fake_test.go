package syncer

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"watchdog-wallet/internal/corerpc"
	"watchdog-wallet/internal/store"
)

type rawCall struct{ txid, blockHash string }

// mempoolReq는 includeMempool=true로 온 getdescriptoractivity 호출이다.
type mempoolReq struct {
	hashes []string
	objs   []corerpc.ScanObject
}

type scanReq struct {
	objs       []corerpc.ScanObject
	start, end int64
}

// fakeNode는 메모리 체인이다. 주소는 "addr-<주소 체인>-<번호>", descriptor는 "desc-<주소 체인>"다.
type fakeNode struct {
	// 수수료(PRD 6.6절). rawFees는 확정 거래의 fee(sats), noFee는 fee 필드가 없는 거래, mempoolFees는 fees.base(sats).
	// rawErrs와 memErrs는 txid별 오류다. 부른 기록은 rawCalls와 memCalls에 남는다.
	rawFees     map[string]int64
	noFee       map[string]bool
	rawErrs     map[string]error
	rawCalls    []rawCall
	mempoolFees map[string]int64
	memErrs     map[string]error
	memCalls    []string
	// onRawFee, onMemFee는 호출마다 f.mu를 잡지 않고 부른다. 취소 시험이 쓴다.
	onRawFee func(ctx context.Context)
	onMemFee func(ctx context.Context)

	mu      sync.Mutex
	chain   string
	version int64
	index   bool
	hashes  []string
	events  map[int64][]corerpc.ActivityEvent
	scans   []scanReq
	counts  map[string]int
	order   []string // getblockhash와 scanblocks 호출 순서("hash:<높이>", "scan")

	notCompleted                                bool
	scanErrs                                    []error // 앞에서부터 하나씩 scanblocks가 돌려준다
	flipAfter                                   bool    // scanblocks 뒤의 getblockhash는 다른 해시를 돌려준다
	scanned                                     bool
	gate                                        chan struct{} // getblockchaininfo가 기다린다
	entered                                     chan struct{} // getblockchaininfo에 들어올 때마다 하나 보낸다(받는 쪽이 있을 때)
	failHash                                    map[int64]error
	failHeader, failActivity, failHashAfterScan error

	// 멤풀 이벤트(Height가 nil). includeMempool=true이고 hashes가 비면 이것만 돌려준다.
	mempool     []corerpc.ActivityEvent
	mreqs       []mempoolReq
	mempoolErrs []error // 앞에서부터 하나씩 멤풀 호출이 돌려준다. nil 항목은 성공
	// onMempool은 멤풀 호출마다 f.mu를 잡은 채 부른다. 실행 ctx를 함께 받는다.
	onMempool func(f *fakeNode, ctx context.Context)
	// mempoolIgnoresCtx이면 취소된 뒤에도 멤풀 호출이 성공으로 돌아온다(취소 확인을 실행 쪽이 하는지 가려내는 시험).
	mempoolIgnoresCtx bool

	// 훅은 f.mu를 잡은 채 부른다. 체인을 바꾸는 시험이 쓴다.
	onScan     func(f *fakeNode)
	onHeader   func(f *fakeNode)
	onActivity func(f *fakeNode) error
	onCount    func(f *fakeNode, n int)
	// beforeHash는 getblockhash가 값을 정하기 전에 f.mu를 잡은 채 부른다. 호출 순서상의 때에 체인을 바꾸는 시험이 쓴다.
	beforeHash func(f *fakeNode, h int64)
	blockCalls int
	// onDerive는 deriveaddresses마다 f.mu를 잡지 않고 부른다. 시험이 2단계 뒤 특정 파생에서 취소할 때 쓴다.
	onDerive func(start, end int)
	aborts   int
	scanHook func(ctx context.Context)
	onAbort  func(f *fakeNode) bool // f.mu를 잡지 않고 부른다
	gen      int
}

// reorgFrom은 높이 from부터 다른 블록으로 바꾸고 새 끝 높이를 newTip으로 한다. 그 높이 이상의 이벤트는 지운다.
func (f *fakeNode) reorgFrom(from, newTip int) {
	f.gen++
	prefix := "alt"
	if f.gen > 1 {
		prefix = fmt.Sprintf("alt%d", f.gen)
	}
	f.hashes = f.hashes[:from]
	for len(f.hashes) <= newTip {
		f.hashes = append(f.hashes, fmt.Sprintf("%s-%d", prefix, len(f.hashes)))
	}
	for h := range f.events {
		if h >= int64(from) {
			delete(f.events, h)
		}
	}
}

// beforeHashCall은 높이 h를 묻는 getblockhash의 nth번째 호출(이 함수를 부른 뒤부터 센다) 값을 정하기 전에 fn을 한 번 부른다.
func (f *fakeNode) beforeHashCall(h int64, nth int, fn func(f *fakeNode)) {
	n := 0
	f.beforeHash = func(f *fakeNode, got int64) {
		if got != h {
			return
		}
		n++
		if n == nth {
			fn(f)
		}
	}
}

// afterHashCall은 높이 h를 묻는 getblockhash의 nth번째 호출이 끝난 다음의 getblockhash(높이 무관) 값을 정하기 전에 fn을 한 번 부른다.
func (f *fakeNode) afterHashCall(h int64, nth int, fn func(f *fakeNode)) {
	n, armed := 0, false
	f.beforeHash = func(f *fakeNode, got int64) {
		if armed {
			armed = false
			fn(f)
			return
		}
		if got == h {
			n++
			armed = n == nth
		}
	}
}

func newFake(tip int) *fakeNode {
	f := &fakeNode{chain: "testnet4", version: 290000, index: true,
		events: map[int64][]corerpc.ActivityEvent{}, counts: map[string]int{}}
	f.extend(tip + 1)
	return f
}

func (f *fakeNode) extend(n int) {
	for i := 0; i < n; i++ {
		f.hashes = append(f.hashes, fmt.Sprintf("hash-%d", len(f.hashes)))
	}
}

func (f *fakeNode) tip() int64 { return int64(len(f.hashes) - 1) }

func (f *fakeNode) count(m string) {
	f.mu.Lock()
	f.counts[m]++
	f.mu.Unlock()
}

func addr(b, i int) string { return fmt.Sprintf("addr-%d-%d", b, i) }

func (f *fakeNode) recv(h int64, b, i int, txid string, vout int, sats int64) {
	f.events[h] = append(f.events[h], corerpc.ActivityEvent{Type: "receive", AmountSats: sats,
		BlockHash: f.hashes[h], Height: &h, Address: addr(b, i), TxID: txid, Vout: vout})
}

func (f *fakeNode) spend(h int64, b, i int, prev string, pvout int, spendTx string, sats int64) {
	f.events[h] = append(f.events[h], corerpc.ActivityEvent{Type: "spend", AmountSats: sats,
		BlockHash: f.hashes[h], Height: &h, Address: addr(b, i), PrevTxID: prev, PrevVout: pvout, SpendTxID: spendTx})
}

func (f *fakeNode) mrecv(b, i int, txid string, vout int, sats int64) {
	f.mempool = append(f.mempool, corerpc.ActivityEvent{Type: "receive", AmountSats: sats,
		Address: addr(b, i), TxID: txid, Vout: vout})
}

func (f *fakeNode) mspend(b, i int, prev string, pvout int, spendTx string, sats int64) {
	f.mempool = append(f.mempool, corerpc.ActivityEvent{Type: "spend", AmountSats: sats,
		Address: addr(b, i), PrevTxID: prev, PrevVout: pvout, SpendTxID: spendTx})
}

// confirmMempool은 멤풀 이벤트를 모두 높이 h의 확정 이벤트로 옮긴다. 높이 h의 블록은 이미 있어야 한다.
func (f *fakeNode) confirmMempool(h int64) {
	for _, ev := range f.mempool {
		ev.BlockHash, ev.Height = f.hashes[h], &h
		f.events[h] = append(f.events[h], ev)
	}
	f.mempool = nil
}

func parseAddr(a string) (b, i int, ok bool) {
	if n, err := fmt.Sscanf(a, "addr-%d-%d", &b, &i); err != nil || n != 2 {
		return 0, 0, false
	}
	return b, i, true
}

func matches(objs []corerpc.ScanObject, ev corerpc.ActivityEvent) bool {
	b, i, ok := parseAddr(ev.Address)
	if !ok {
		return true // 모르는 주소는 늘 걸린다(표에 없는 주소 시험)
	}
	for _, o := range objs {
		if o.Desc == fmt.Sprintf("desc-%d", b) && i >= o.Range[0] && i <= o.Range[1] {
			return true
		}
	}
	return false
}

func (f *fakeNode) GetBlockchainInfo(ctx context.Context) (*corerpc.BlockchainInfo, error) {
	f.count("getblockchaininfo")
	if f.entered != nil {
		select {
		case f.entered <- struct{}{}:
		default:
		}
	}
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &corerpc.BlockchainInfo{Chain: f.chain}, nil
}

func (f *fakeNode) GetNetworkInfo(ctx context.Context) (*corerpc.NetworkInfo, error) {
	return &corerpc.NetworkInfo{Version: f.version}, nil
}

func (f *fakeNode) GetIndexInfo(ctx context.Context) (*corerpc.IndexInfo, error) {
	return &corerpc.IndexInfo{Present: f.index, Synced: true}, nil
}

func (f *fakeNode) GetBlockCount(ctx context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.blockCalls++
	if f.onCount != nil {
		f.onCount(f, f.blockCalls)
	}
	return f.tip(), nil
}

func (f *fakeNode) GetBlockHash(ctx context.Context, h int64) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.counts["getblockhash"]++
	f.order = append(f.order, fmt.Sprintf("hash:%d", h))
	if f.beforeHash != nil {
		f.beforeHash(f, h)
	}
	if err := f.failHash[h]; err != nil {
		return "", err
	}
	if f.scanned && f.failHashAfterScan != nil {
		return "", f.failHashAfterScan
	}
	if h < 0 || h > f.tip() {
		return "", &corerpc.Error{Method: "getblockhash", Kind: corerpc.KindRPC, Code: -8, Message: "Block height out of range"}
	}
	if f.flipAfter && f.scanned {
		return "changed-" + f.hashes[h], nil
	}
	return f.hashes[h], nil
}

func (f *fakeNode) GetBlockHeader(ctx context.Context, hash string) (*corerpc.BlockHeader, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.onHeader != nil {
		f.onHeader(f)
	}
	if f.failHeader != nil {
		return nil, f.failHeader
	}
	for h, x := range f.hashes {
		if x == hash {
			return &corerpc.BlockHeader{Hash: hash, Height: int64(h), Time: 1000 + int64(h), Confirmations: f.tip() - int64(h) + 1}, nil
		}
	}
	return &corerpc.BlockHeader{Hash: hash, Confirmations: -1, Time: 1}, nil
}

func (f *fakeNode) DeriveAddresses(ctx context.Context, desc string, start, end int) ([]string, error) {
	f.count("deriveaddresses")
	if f.onDerive != nil {
		f.onDerive(start, end)
	}
	var b int
	if n, err := fmt.Sscanf(desc, "desc-%d", &b); err != nil || n != 1 {
		return nil, &corerpc.Error{Method: "deriveaddresses", Kind: corerpc.KindRPC, Code: -5, Message: "Invalid descriptor"}
	}
	out := make([]string, 0, end-start+1)
	for i := start; i <= end; i++ {
		out = append(out, addr(b, i))
	}
	return out, nil
}

func (f *fakeNode) ScanBlocksStart(ctx context.Context, objs []corerpc.ScanObject, start, end int64) (*corerpc.ScanBlocksResult, error) {
	f.count("scanblocks")
	f.mu.Lock()
	hook := f.scanHook
	f.mu.Unlock()
	if hook != nil {
		hook(ctx) // f.mu를 잡지 않는다. 시험이 start를 붙잡아 둘 때 쓴다
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scans = append(f.scans, scanReq{append([]corerpc.ScanObject(nil), objs...), start, end})
	f.scanned = true
	f.order = append(f.order, "scan")
	if f.onScan != nil {
		f.onScan(f)
	}
	if len(f.scanErrs) > 0 {
		e := f.scanErrs[0]
		f.scanErrs = f.scanErrs[1:]
		if e != nil {
			return nil, e
		}
	}
	res := &corerpc.ScanBlocksResult{FromHeight: start, ToHeight: end, Completed: !f.notCompleted, RelevantBlocks: []string{}}
	for h := start; h <= end && h <= f.tip(); h++ {
		for _, ev := range f.events[h] {
			if matches(objs, ev) {
				res.RelevantBlocks = append(res.RelevantBlocks, f.hashes[h])
				break
			}
		}
	}
	return res, nil
}

func (f *fakeNode) ScanBlocksAbort(ctx context.Context) (bool, error) {
	f.count("scanblocks_abort")
	f.mu.Lock()
	f.aborts++
	hook := f.onAbort
	f.mu.Unlock()
	if hook != nil {
		return hook(f), nil
	}
	return true, nil
}

func (f *fakeNode) GetDescriptorActivity(ctx context.Context, hashes []string, objs []corerpc.ScanObject, mempool bool) ([]corerpc.ActivityEvent, error) {
	f.count("getdescriptoractivity")
	f.mu.Lock()
	defer f.mu.Unlock()
	if mempool {
		f.order = append(f.order, "mempool")
		f.mreqs = append(f.mreqs, mempoolReq{append([]string{}, hashes...), append([]corerpc.ScanObject(nil), objs...)})
		if f.onMempool != nil {
			f.onMempool(f, ctx)
		}
		if err := ctx.Err(); err != nil && !f.mempoolIgnoresCtx {
			return nil, err
		}
		if len(f.mempoolErrs) > 0 {
			e := f.mempoolErrs[0]
			f.mempoolErrs = f.mempoolErrs[1:]
			if e != nil {
				return nil, e
			}
		}
		var out []corerpc.ActivityEvent
		if len(hashes) == 0 {
			for _, ev := range f.mempool {
				if matches(objs, ev) {
					out = append(out, ev)
				}
			}
		}
		return out, nil
	}
	if f.onActivity != nil {
		if err := f.onActivity(f); err != nil {
			return nil, err
		}
	}
	if f.failActivity != nil {
		return nil, f.failActivity
	}
	var out []corerpc.ActivityEvent
	for _, hs := range hashes {
		for h, x := range f.hashes {
			if x != hs {
				continue
			}
			for _, ev := range f.events[int64(h)] {
				if matches(objs, ev) {
					out = append(out, ev)
				}
			}
		}
	}
	return out, nil
}

type env struct {
	st   *store.Store
	id   int64
	node *fakeNode
	o    Options
}

func newEnv(t *testing.T, node *fakeNode, batch int) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"), "testnet4")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &env{st: st, node: node}
	e.id = e.addAccount(t, "tpub-1")
	e.o = Options{DB: st.DB(), Chain: "testnet4", BatchBlocks: batch, ScanBusyRetry: time.Millisecond,
		Node: func(ctx context.Context) (Node, error) { return node, nil }}
	e.o.normalize()
	return e
}

func (e *env) addAccount(t *testing.T, xpub string) int64 {
	t.Helper()
	var ext, in []string
	for i := 0; i < store.FirstAddressCount; i++ {
		ext, in = append(ext, addr(0, i)), append(in, addr(1, i))
	}
	id, err := store.InsertAccount(context.Background(), e.st.DB(), store.NewAccount{Network: "testnet4", Label: "t",
		ScriptType: "native_segwit", Xpub: xpub, MasterFingerprint: "d34db33f", AccountPath: "84h/1h/0h",
		DescExternal: "desc-0", DescInternal: "desc-1"}, ext, in)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) run(t *testing.T) store.Run {
	t.Helper()
	return e.runCtx(t, context.Background(), e.id)
}

func (e *env) runCtx(t *testing.T, ctx context.Context, id int64) store.Run {
	t.Helper()
	e.o.runAccount(ctx, id, "manual", hooks{})
	runs, err := store.ListRuns(context.Background(), e.st.DB(), &id, 1)
	if err != nil || len(runs) == 0 {
		t.Fatalf("실행 기록이 없다: %v", err)
	}
	return runs[0]
}

func (e *env) runCtx2(t *testing.T, hk hooks) store.Run {
	t.Helper()
	e.o.runAccount(context.Background(), e.id, "manual", hk)
	runs, err := store.ListRuns(context.Background(), e.st.DB(), &e.id, 1)
	if err != nil || len(runs) == 0 {
		t.Fatalf("실행 기록이 없다: %v", err)
	}
	return runs[0]
}

func (e *env) n(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	if err := e.st.DB().QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func strs(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func (f *fakeNode) GetRawTransactionFee(ctx context.Context, txid, blockHash string) (int64, bool, error) {
	f.count("getrawtransaction")
	if f.onRawFee != nil {
		f.onRawFee(ctx)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.order = append(f.order, "rawtx")
	f.rawCalls = append(f.rawCalls, rawCall{txid, blockHash})
	if err := ctx.Err(); err != nil {
		return 0, false, err
	}
	if err := f.rawErrs[txid]; err != nil {
		return 0, false, err
	}
	if f.noFee[txid] {
		return 0, false, nil
	}
	v, ok := f.rawFees[txid]
	if !ok {
		return 0, false, &corerpc.Error{Method: "getrawtransaction", Kind: corerpc.KindRPC, Code: -5, Message: "No such transaction"}
	}
	return v, true, nil
}

func (f *fakeNode) GetMempoolEntryFee(ctx context.Context, txid string) (int64, error) {
	f.count("getmempoolentry")
	if f.onMemFee != nil {
		f.onMemFee(ctx)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.order = append(f.order, "memfee")
	f.memCalls = append(f.memCalls, txid)
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := f.memErrs[txid]; err != nil {
		return 0, err
	}
	v, ok := f.mempoolFees[txid]
	if !ok {
		return 0, &corerpc.Error{Method: "getmempoolentry", Kind: corerpc.KindRPC, Code: -5, Message: "Transaction not in mempool"}
	}
	return v, nil
}
