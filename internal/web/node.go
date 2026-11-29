package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"watchdog-wallet/internal/corerpc"
	"watchdog-wallet/internal/secret"
	"watchdog-wallet/internal/store"
)

const (
	nodeCacheTTL     = 15 * time.Second
	nodeQueryTimeout = 30 * time.Second

	minDescriptorActivityVersion = 290000

	kindChainMismatch = "chain이 다름"
	kindNoPassword    = "RPC 비밀번호가 없다"
	kindNoSettings    = "RPC 설정을 읽지 못했다"
)

// blockFilterInfo는 블록 필터 인덱스의 상태다.
type blockFilterInfo struct {
	Present         bool
	Synced          bool
	BestBlockHeight int64
}

// nodeStatus는 노드 상태 조회 결과다(PRD 6.3.3절, 6.3.4절).
type nodeStatus struct {
	Configured  bool
	Reachable   bool
	Chain       string
	Blocks      int64
	Headers     int64
	Progress    float64
	IBD         bool
	Pruned      bool
	Version     int64
	Subversion  string
	Filter      blockFilterInfo
	Warnings    []string
	Error       string // 실패 종류 문구. 성공이면 빈 값
	Detail      string // 화면에만 보이는 설명(비밀값 없음)
	AttemptedAt string // UTC RFC 3339
}

// ProgressPercent는 검증 진행률을 백분율 문구로 만든다.
func (n nodeStatus) ProgressPercent() string {
	return strconv.FormatFloat(n.Progress*100, 'f', 2, 64) + "%"
}

// AttemptedLocal은 마지막 시도 시각을 서버 현지 시간대로 보인다(4.1절).
func (n nodeStatus) AttemptedLocal() string {
	t := n.AttemptedAt
	return localTime(&t)
}

// apiNode는 /api/status의 node 객체다. 키는 늘 모두 둔다(PRD 5.5절).
func (n nodeStatus) apiNode() map[string]any {
	m := map[string]any{
		"configured": n.Configured, "reachable": n.Reachable,
		"chain": nil, "blocks": nil, "headers": nil, "initial_block_download": nil,
		"version": nil, "subversion": nil, "pruned": nil, "blockfilterindex": nil,
		"warnings": []string{}, "error": nil,
	}
	if n.Configured && !n.Reachable {
		m["error"] = n.Error
	}
	if n.Configured && n.Reachable {
		m["chain"], m["blocks"], m["headers"] = n.Chain, n.Blocks, n.Headers
		m["initial_block_download"] = n.IBD
		m["version"], m["subversion"], m["pruned"] = n.Version, n.Subversion, n.Pruned
		var best any // 인덱스가 없으면 null(5.5절: 높이는 정수 또는 null)
		if n.Filter.Present {
			best = n.Filter.BestBlockHeight
		}
		m["blockfilterindex"] = map[string]any{
			"present": n.Filter.Present, "synced": n.Filter.Synced, "best_block_height": best,
		}
		if n.Warnings != nil {
			m["warnings"] = n.Warnings
		}
	}
	return m
}

type nodeFlight struct {
	done chan struct{}
	val  nodeStatus
}

// nodeCache는 노드 상태를 15초 동안 쥐고, 동시에 온 요청이 조회 하나를 나눠 쓰게 한다.
type nodeCache struct {
	mu       sync.Mutex
	gen      int
	valid    bool
	at       time.Time
	val      nodeStatus
	inflight *nodeFlight
}

// invalidateNode는 캐시를 비운다. 돌고 있는 조회의 결과는 캐시에 넣지 않는다.
func (s *server) invalidateNode() {
	c := &s.nodeCache
	c.mu.Lock()
	c.gen++
	c.valid = false
	c.inflight = nil
	c.mu.Unlock()
}

// nodeState는 캐시한 노드 상태를 돌려주고, 낡았으면 조회한다. 조회는 요청 ctx와 떼어 돌린다.
// 기다리는 동안 요청 ctx가 끝나면 그 오류를 돌려준다.
func (s *server) nodeState(ctx context.Context) (nodeStatus, error) {
	c := &s.nodeCache
	c.mu.Lock()
	if c.valid && s.now().Sub(c.at) < nodeCacheTTL {
		v := c.val
		c.mu.Unlock()
		return v, nil
	}
	f := c.inflight
	if f == nil {
		f = &nodeFlight{done: make(chan struct{})}
		c.inflight = f
		gen := c.gen
		go func() {
			qctx, cancel := context.WithTimeout(context.Background(), nodeQueryTimeout)
			defer cancel()
			v := s.queryNode(qctx)
			c.mu.Lock()
			if c.gen == gen {
				c.val, c.at, c.valid = v, s.now(), true
				c.inflight = nil
			}
			f.val = v
			c.mu.Unlock()
			close(f.done)
		}()
	}
	c.mu.Unlock()
	select {
	case <-f.done:
		return f.val, nil
	case <-ctx.Done():
		return nodeStatus{}, ctx.Err()
	}
}

// rpcConfig는 저장한 설정에서 클라이언트 설정을 만든다. 비밀번호는 메모리에서만 푼다.
// 실패하면 화면에 보일 종류와 설명을 돌려준다.
func rpcConfig(box *secret.Box, rs store.RPCSettings) (corerpc.Config, string, string) {
	cfg := corerpc.Config{Host: rs.Host, Port: rs.Port, AuthMode: rs.AuthMode, CookieFile: rs.CookieFile}
	if rs.AuthMode == corerpc.AuthUserPass {
		cfg.Username = rs.Username
		if rs.PasswordEnc == "" || box == nil {
			return cfg, kindNoPassword, "RPC 비밀번호가 없다. 설정에서 다시 저장한다."
		}
		plain, err := box.Decrypt(secret.NameRPCPassword, rs.PasswordEnc)
		if err != nil {
			return cfg, kindNoPassword, "저장한 RPC 비밀번호를 풀지 못했다. 설정에서 다시 저장한다."
		}
		cfg.Password = string(plain)
	}
	return cfg, "", ""
}

// queryNode는 저장한 설정으로 노드를 조회한다.
func (s *server) queryNode(ctx context.Context) nodeStatus {
	st := nodeStatus{Warnings: []string{}, AttemptedAt: s.now().UTC().Format(time.RFC3339)}
	rs, ok, err := store.GetRPCSettings(ctx, s.opts.DB)
	if err != nil {
		s.log.Error("RPC 설정을 읽지 못했다", "error", err)
		st.Configured, st.Error, st.Detail = true, kindNoSettings, "DB에서 RPC 설정을 읽지 못했다."
		return st
	}
	if !ok {
		return st
	}
	st.Configured = true
	cfg, kind, detail := rpcConfig(s.opts.Secrets, rs)
	if kind != "" {
		st.Error, st.Detail = kind, detail
		return st
	}
	cl := corerpc.New(cfg)
	fail := func(err error) nodeStatus {
		var ce *corerpc.Error
		if errors.As(err, &ce) {
			s.log.Warn("노드 상태를 조회하지 못했다", "method", ce.Method, "kind", ce.Kind.String(), "code", ce.Code)
			st.Error, st.Detail = ce.Kind.String(), ce.Error()
		} else {
			s.log.Warn("노드 상태를 조회하지 못했다")
			st.Error, st.Detail = corerpc.KindConnect.String(), "노드에 연결하지 못했다."
		}
		return st
	}
	bc, err := cl.GetBlockchainInfo(ctx)
	if err != nil {
		return fail(err)
	}
	if bc.Chain != s.chain {
		st.Error = kindChainMismatch
		st.Detail = chainMismatchMsg(bc.Chain, s.opts.Network)
		return st
	}
	ni, err := cl.GetNetworkInfo(ctx)
	if err != nil {
		return fail(err)
	}
	ii, err := cl.GetIndexInfo(ctx)
	if err != nil {
		return fail(err)
	}
	st.Reachable = true
	st.Chain, st.Blocks, st.Headers = bc.Chain, bc.Blocks, bc.Headers
	st.Progress, _ = bc.VerificationProgress.Float64()
	st.IBD, st.Pruned = bc.InitialBlockDownload, bc.Pruned
	st.Version, st.Subversion = ni.Version, ni.Subversion
	st.Filter = blockFilterInfo{Present: ii.Present, Synced: ii.Synced, BestBlockHeight: ii.BestBlockHeight}
	st.Warnings = nodeWarnings(st)
	return st
}

func chainMismatchMsg(chain, network string) string {
	return fmt.Sprintf("노드의 chain이 %s이다. 이 인스턴스는 %s다", chain, network)
}

// nodeWarnings는 6.3.3절의 경고를 계산한다.
func nodeWarnings(st nodeStatus) []string {
	w := []string{}
	if st.IBD {
		w = append(w, "노드가 초기 블록 다운로드 중이다. 다 받을 때까지 잔액이 모자랄 수 있다")
	}
	switch {
	case !st.Filter.Present:
		w = append(w, "동기화할 수 없다. bitcoin.conf에 blockfilterindex=1을 넣는다")
	case !st.Filter.Synced:
		w = append(w, "블록 필터 인덱스가 아직 노드를 따라오는 중이다. 다 만들 때까지 동기화할 수 없다")
	}
	if st.Version < minDescriptorActivityVersion {
		w = append(w, "코어 버전이 290000 미만이라 동기화할 수 없다. getdescriptoractivity가 없다")
	}
	if st.Pruned {
		w = append(w, "프루닝 노드다. 거래 이력을 모두 모으지 못한다")
	}
	return w
}

func (s *server) nodeGet(w http.ResponseWriter, r *http.Request) {
	st, err := s.nodeState(r.Context())
	if err != nil {
		s.serverError(w, "노드 상태를 기다리지 못했다", err)
		return
	}
	s.render(w, http.StatusOK, "node", pageData{LoggedIn: true, Node: &st})
}

// nodeFragmentGet은 GET /fragments/node다. layout 없이 노드 요약 조각만 돌려준다.
func (s *server) nodeFragmentGet(w http.ResponseWriter, r *http.Request) {
	st, err := s.nodeState(r.Context())
	if err != nil {
		s.serverError(w, "노드 상태를 기다리지 못했다", err)
		return
	}
	var buf bytes.Buffer
	if err := s.fragments["node_fragment"].ExecuteTemplate(&buf, "node_fragment", &st); err != nil {
		s.log.Error("조각을 그리지 못했다", "error", err)
		http.Error(w, "서버 오류", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.Bytes())
}
