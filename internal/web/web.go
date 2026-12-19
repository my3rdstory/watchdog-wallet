// Package web는 HTTP 처리기를 만든다.
package web

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"watchdog-wallet/internal/auth"
	"watchdog-wallet/internal/config"
	"watchdog-wallet/internal/secret"
	"watchdog-wallet/internal/store"
	"watchdog-wallet/internal/syncer"
	appweb "watchdog-wallet/web"
)

// Options는 처리기를 만드는 데 필요한 값이다.
type Options struct {
	Network          string
	CookieSecure     bool
	TrustedOrigins   []string
	Port             int // 앱 포트. 0이면 네트워크의 기본 포트(설정 화면의 접속 안내에 쓴다)
	ScanBatchBlocks  int
	ScanBatchPauseMs int
	SyncIntervalSec  int
	DB               *sql.DB
	SchemaVersion    string // DB의 스키마 판 번호(정수 문자열)
	AppVersion       string
	Log              *slog.Logger
	Secrets          *secret.Box
	Sync             *syncer.Worker // nil이면 시작하지 않은 일꾼을 스스로 만든다(테스트용)
	// SetupTokenFile은 첫 실행 토큰 파일의 경로다(PrepareSetupToken, 6.2.1절). 비어 있으면 토큰을
	// 보지 않는다. 앱(serve)은 늘 채우고, 비워 두는 것은 단위 테스트뿐이다.
	SetupTokenFile string
}

const (
	loginBodyLimit   = 16 << 10
	defaultBodyLimit = 1 << 20
)

const securityCSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; connect-src 'self'; worker-src 'self'; manifest-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'"

// New는 화면과 정적 파일을 내는 처리기를 돌려준다. 템플릿은 한 번 파싱한다.
func New(o Options) (http.Handler, error) {
	s, err := newServer(o)
	if err != nil {
		return nil, err
	}
	return s.handler, nil
}

// NewWithTor는 앱 포트의 처리기와 Tor 전용 포트의 처리기를 함께 돌려준다(6.9.3절).
// 둘은 같은 화면과 세션을 쓰고, 들어온 포트에 따라 Host 검사만 다르다.
func NewWithTor(o Options) (app, tor http.Handler, err error) {
	s, err := newServer(o)
	if err != nil {
		return nil, nil, err
	}
	return s.handler, s.torHandler, nil
}

type server struct {
	opts       Options
	log        *slog.Logger
	pages      map[string]*template.Template
	fragments  map[string]*template.Template // layout 없이 돌려주는 조각
	static     fs.FS
	pw         *auth.PasswordStore
	sessions   *auth.Sessions
	hasher     *auth.Hasher
	limiter    *auth.Limiter // 기기 쿠키가 없는 로그인의 실패 제한(6.2.2절)
	devLimiter *auth.Limiter // 기기 쿠키가 맞는 로그인의 실패 제한. 모르는 쪽의 실패가 주인을 잠그지 못하게 따로 센다
	pwLimiter  *auth.Limiter // 비밀번호 바꾸기의 현재 비밀번호 확인 실패 제한(6.2.4절)
	schema     int
	cookie     string
	handler    http.Handler // 앱 포트(127.0.0.1, tailscale serve, LAN 중계)
	torHandler http.Handler // Tor 전용 포트(히든 서비스만 연결한다)

	chain      string           // 이 네트워크의 코어 chain 값(3.5절)
	rpcPort    int              // 코어 RPC 기본 포트(3.5절)
	appPort    int              // 앱 포트(접속 안내)
	httpsPort  int              // tailscale serve의 HTTPS 포트(6.9.2절)
	hosts      map[string]bool  // 신뢰 출처의 호스트(소문자)
	now        func() time.Time // 테스트에서 바꾼다
	rpcCheck   time.Duration    // POST /settings/rpc의 확인 호출 상한. 서버 WriteTimeout(60초)보다 짧아야 한다
	nodeCache  nodeCache
	sync       *syncer.Worker
	sendSem    chan struct{} // 버퍼 1짜리 세마포어. 잔돈 주소를 고르고 초안을 저장하는 구간(6.7.4절 1~7단계)을 한 번에 한 요청만 지나게 한다
	deleteWait time.Duration // 6.4.7절 2단계의 기다리는 시간. 테스트에서 바꾼다

	bcast bcastStore // 초안 ID별 testmempoolaccept 결과(메모리만, 프로세스를 다시 시작하면 사라진다)

	afterPendingSaved func() // 테스트용: 주소 넓히기에서 pending_keep을 저장한 직후, 동기화를 요청하기 전에 부른다
}

func newServer(o Options) (*server, error) {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.DB == nil {
		return nil, errors.New("DB가 없다")
	}
	schema, err := strconv.Atoi(o.SchemaVersion)
	if err != nil {
		return nil, fmt.Errorf("스키마 판 번호가 정수가 아니다: %w", err)
	}
	ni, ok := config.Networks[o.Network]
	if !ok {
		return nil, fmt.Errorf("알 수 없는 네트워크다: %s", o.Network)
	}
	if o.Port == 0 {
		o.Port = ni.DefaultPort
	}
	s := &server{
		chain:      ni.CoreChain,
		rpcPort:    ni.CoreRPCPort,
		appPort:    o.Port,
		httpsPort:  ni.HTTPSPort,
		hosts:      map[string]bool{},
		now:        time.Now,
		rpcCheck:   nodeQueryTimeout,
		sendSem:    make(chan struct{}, 1),
		opts:       o,
		log:        o.Log,
		pages:      map[string]*template.Template{},
		pw:         auth.NewPasswordStore(o.DB),
		sessions:   auth.NewSessions(o.DB),
		hasher:     auth.NewHasher(),
		limiter:    auth.NewLimiter(),
		devLimiter: auth.NewLimiter(),
		pwLimiter:  auth.NewLimiter(),
		schema:     schema,
		cookie:     auth.CookieName(o.Network),
	}
	s.deleteWait = defaultDeleteWait
	s.sync = o.Sync
	if s.sync == nil {
		s.sync = syncer.New(syncer.Options{DB: o.DB, Log: o.Log, Chain: ni.CoreChain,
			BatchBlocks: o.ScanBatchBlocks, BatchPause: time.Duration(o.ScanBatchPauseMs) * time.Millisecond,
			Node: SyncNodeFactory(o.DB, o.Secrets)})
	}
	for _, name := range []string{"dashboard", "setup", "login", "settings", "node", "account_new", "account", "sync", "addresses", "address_search", "utxos", "utxo_check", "transactions", "send", "sendop", "draft", "drafts"} {
		files := []string{"templates/layout.html", "templates/" + name + ".html"}
		if name == "dashboard" {
			files = append(files, "templates/sync_fragment.html", "templates/node_fragment.html")
		}
		if name == "addresses" || name == "address_search" {
			files = append(files, "templates/address_form.html")
		}
		if name == "utxos" || name == "utxo_check" {
			files = append(files, "templates/utxo_row.html")
		}
		if name == "sync" {
			files = append(files, "templates/sync_fragment.html")
		}
		switch name {
		case "account", "transactions", "addresses", "address_search", "utxos", "utxo_check":
			files = append(files, "templates/account_head.html")
		}
		t, err := template.New("layout.html").Funcs(s.pageFuncs()).ParseFS(appweb.FS, files...)
		if err != nil {
			return nil, err
		}
		s.pages[name] = t
	}
	s.fragments = map[string]*template.Template{}
	ft, err := template.ParseFS(appweb.FS, "templates/sync_fragment.html")
	if err != nil {
		return nil, err
	}
	s.fragments["sync_fragment"] = ft
	nt, err := template.ParseFS(appweb.FS, "templates/node_fragment.html")
	if err != nil {
		return nil, err
	}
	s.fragments["node_fragment"] = nt
	bt, err := template.ParseFS(appweb.FS, "templates/sync_bar.html")
	if err != nil {
		return nil, err
	}
	s.fragments["sync_bar"] = bt
	if s.static, err = fs.Sub(appweb.FS, "static"); err != nil {
		return nil, err
	}

	cop := http.NewCrossOriginProtection()
	for _, origin := range o.TrustedOrigins {
		if u, err := url.Parse(origin); err == nil && u.Hostname() != "" {
			h, ok := normHost(u.Host)
			if !ok {
				return nil, errors.New("신뢰할 출처의 호스트를 Host 허용 목록에 넣지 못했다")
			}
			s.hosts[h] = true
		}
		if err := cop.AddTrustedOrigin(origin); err != nil {
			return nil, fmt.Errorf("신뢰할 출처를 더하지 못했다: %w", err)
		}
	}
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "교차 출처 요청은 받지 않는다", http.StatusForbidden)
	}))

	// 등록 경로마다 쓰는 감싸기. POST는 교차 출처 보호를 가장 먼저 거친다.
	mux := http.NewServeMux()
	page := func(h http.Handler) http.Handler { return noStore(h) }
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /static/", s.serveStatic)
	mux.HandleFunc("GET /manifest.webmanifest", s.serveRoot("manifest.webmanifest", "application/manifest+json", "no-cache"))
	mux.HandleFunc("GET /sw.js", s.serveRoot("sw.js", "text/javascript; charset=utf-8", "no-cache"))
	mux.HandleFunc("GET /offline.html", s.serveRoot("offline.html", "text/html; charset=utf-8", "no-cache"))
	mux.Handle("GET /setup", page(http.HandlerFunc(s.setupGet)))
	mux.Handle("POST /setup", cop.Handler(page(http.HandlerFunc(s.setupPost))))
	mux.Handle("GET /login", page(http.HandlerFunc(s.loginGet)))
	mux.Handle("POST /login", cop.Handler(page(http.HandlerFunc(s.loginPost))))
	mux.Handle("GET /{$}", page(s.protect(s.index)))
	mux.Handle("POST /logout", cop.Handler(page(s.protect(s.logout))))
	mux.Handle("GET /settings", page(s.protect(s.settingsGet)))
	mux.Handle("POST /settings/rpc", cop.Handler(page(s.protect(s.rpcPost))))
	mux.Handle("POST /settings/tor", cop.Handler(page(s.protect(s.torPost))))
	mux.Handle("GET /node", page(s.protect(s.nodeGet)))
	mux.Handle("POST /settings/password", cop.Handler(page(s.protect(s.passwordPost))))
	mux.Handle("GET /api/status", page(s.protect(s.apiStatus)))
	mux.Handle("GET /accounts/new", page(s.protect(s.accountNewGet)))
	mux.Handle("POST /accounts", cop.Handler(page(s.protect(s.accountPost))))
	mux.Handle("GET /accounts/{id}", page(s.protect(s.accountGet)))
	mux.Handle("GET /accounts/{id}/addresses", page(s.protect(s.addressesGet)))
	mux.Handle("GET /accounts/{id}/addresses/search", page(s.protect(s.addressSearchGet)))
	mux.Handle("GET /accounts/{id}/transactions", page(s.protect(s.transactionsGet)))
	mux.Handle("GET /accounts/{id}/utxos", page(s.protect(s.utxosGet)))
	mux.Handle("GET /accounts/{id}/utxos/check", page(s.protect(s.utxoCheckGet)))
	mux.Handle("POST /accounts/{id}/addresses/extend", cop.Handler(page(s.protect(s.addressExtendPost))))
	mux.Handle("POST /accounts/{id}/delete", cop.Handler(page(s.protect(s.accountDelete))))
	mux.Handle("POST /accounts/{id}/sync", cop.Handler(page(s.protect(s.accountSyncPost))))
	mux.Handle("POST /accounts/{id}/sync/cancel", cop.Handler(page(s.protect(s.accountSyncCancelPost))))
	mux.Handle("POST /sync/all", cop.Handler(page(s.protect(s.syncAllPost))))
	mux.Handle("GET /sync", page(s.protect(s.syncGet)))
	mux.Handle("GET /fragments/sync", page(s.protect(s.syncFragmentGet)))
	mux.Handle("GET /fragments/node", page(s.protect(s.nodeFragmentGet)))
	mux.Handle("GET /fragments/sync-bar", page(s.protect(s.syncBarGet)))
	mux.Handle("GET /api/accounts/{id}/utxos", page(s.protect(s.apiUTXOs)))
	mux.Handle("GET /api/accounts/{id}/transactions", page(s.protect(s.apiTransactions)))
	mux.Handle("GET /api/sync/status", page(s.protect(s.apiSyncStatus)))
	mux.Handle("GET /api/sync/runs", page(s.protect(s.apiSyncRuns)))
	mux.Handle("GET /api/accounts", page(s.protect(s.apiAccounts)))
	mux.Handle("GET /api/accounts/{id}", page(s.protect(s.apiAccountGet)))
	mux.Handle("GET /api/accounts/{id}/addresses", page(s.protect(s.apiAddresses)))
	mux.Handle("GET /send", page(s.protect(s.sendGet)))
	mux.Handle("GET /send/split", page(s.protect(s.splitGet)))
	mux.Handle("POST /send/split", cop.Handler(page(s.protect(s.splitPost))))
	mux.Handle("GET /send/merge", page(s.protect(s.mergeGet)))
	mux.Handle("POST /send/merge", cop.Handler(page(s.protect(s.mergePost))))
	mux.Handle("POST /send/drafts", cop.Handler(page(s.protect(s.draftPost))))
	mux.Handle("GET /send/drafts", page(s.protect(s.draftsGet)))
	mux.Handle("GET /send/drafts/{id}", page(s.protect(s.draftGet)))
	mux.Handle("GET /send/drafts/{id}/psbt", page(s.protect(s.draftPSBTGet)))
	mux.Handle("GET /send/drafts/{id}/qr.png", page(s.protect(s.draftQRGet)))
	mux.Handle("GET /send/drafts/{id}/bbqr/{file}", page(s.protect(s.draftBBQrGet)))
	mux.Handle("POST /send/drafts/{id}/signed", cop.Handler(page(s.protect(s.draftSignedPost))))
	mux.Handle("POST /send/drafts/{id}/broadcast", cop.Handler(page(s.protect(s.draftBroadcast))))
	mux.Handle("POST /send/drafts/{id}/delete", cop.Handler(page(s.protect(s.draftDelete))))
	mux.Handle("GET /api/fee-rate", page(s.protect(s.apiFeeRate)))
	mux.Handle("GET /api/drafts/{id}", page(s.protect(s.apiDraftGet)))
	mux.Handle("GET /api/accounts/{id}/drafts", page(s.protect(s.apiAccountDrafts)))
	s.handler = s.logRequests(securityHeaders(s.hostGuard(mux)))
	s.torHandler = s.logRequests(securityHeaders(s.torGuard(mux)))
	return s, nil
}

// normHost는 config.NormHost와 같은 판정을 쓴다(PRD 3.6절, 6.9.4절).
func normHost(hostport string) (string, bool) { return config.NormHost(hostport) }

// hostAllowed는 요청의 Host(포트 제외)가 허용 목록에 드는지 본다(6.9.4절).
// .onion으로 끝나는 Host는 목록에 없다. hostGuard가 먼저 403으로 거부한다(Tor는 전용 포트, 6.9.3절).
func (s *server) hostAllowed(hostport string) bool {
	h, ok := normHost(hostport)
	if !ok {
		return false
	}
	switch {
	case h == "127.0.0.1", h == "localhost":
		return true
	case strings.HasSuffix(h, ".ts.net") && len(h) > len(".ts.net"):
		return true
	}
	return s.hosts[h]
}

// hostGuard는 앱 포트의 등록한 경로에만 Host 검사를 건다. 교차 출처 보호, 세션 확인,
// 첫 실행 리디렉션, 본문 읽기보다 먼저 온다. 등록하지 않은 경로는 그대로 mux가 404를 낸다(5.1절).
// X-Forwarded-* 헤더는 읽지 않고, Host 값은 응답과 로그에 남기지 않는다(6.2.9절).
// Tor 요청은 Tor 전용 포트(torGuard)로만 받는다. 앱 포트에 온 .onion Host는 403이다.
func (s *server) hostGuard(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern != "" {
			if h, ok := normHost(r.Host); ok && strings.HasSuffix(h, ".onion") {
				w.Header().Set("Cache-Control", "no-store")
				http.Error(w, "Tor 요청은 Tor 전용 포트로만 받는다. 설정 화면의 HiddenServicePort 줄을 torrc에 넣는다.", http.StatusForbidden)
				return
			} else if !s.hostAllowed(r.Host) {
				w.Header().Set("Cache-Control", "no-store")
				http.Error(w, "이 주소(Host)로 온 요청은 받지 않는다. 127.0.0.1 주소나 tailnet의 HTTPS 주소로 연다.", http.StatusMisdirectedRequest)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

// torGuard는 Tor 전용 포트의 등록한 경로에 Tor 검사를 건다(6.9.3절). 이 포트에는 히든 서비스만
// 연결하므로, Host 값이 무엇이든(127.0.0.1이나 ts.net 이름이어도) Tor 설정으로 판정한다.
func (s *server) torGuard(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern != "" {
			h, _ := normHost(r.Host)
			if !s.torHostCheck(w, r, h) {
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

// torHostCheck는 Tor 전용 포트의 요청을 6.9.3절대로 판정한다. 통과하면 true, 아니면 403(읽기 실패는 500)을
// 쓰고 false다. Tor가 꺼져 있으면 모두 403, 켜져 있으면 Host가 저장한 onion_host와 같을 때만 통과한다.
// Host 값은 응답과 로그에 남기지 않는다.
func (s *server) torHostCheck(w http.ResponseWriter, r *http.Request, host string) bool {
	ts, err := store.GetTorSettings(r.Context(), s.opts.DB)
	deny := func(msg string, code int) bool {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, msg, code)
		return false
	}
	switch {
	case err != nil:
		s.log.Error("Tor 설정을 읽지 못했다", "error", err)
		return deny("Tor 설정을 읽지 못해 요청을 받지 않는다.", http.StatusInternalServerError)
	case !ts.Enabled:
		return deny("Tor 접속이 꺼져 있다.", http.StatusForbidden)
	case host == "" || ts.OnionHost != host:
		return deny("이 onion 주소로 온 요청은 받지 않는다.", http.StatusForbidden)
	}
	return true
}

func noStore(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Content-Security-Policy", securityCSP)
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "no-referrer")
		hd.Set("Permissions-Policy", "camera=(self), microphone=(), geolocation=(), usb=(), hid=(), serial=()")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			hd.Set("Cache-Control", "no-store") // 등록하지 않은 /api/ 경로의 404, 405에도 붙는다(5.1절)
		}
		h.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// logRequests는 메서드, 경로(쿼리 제외), 상태 코드만 남긴다(6.2.9절).
func (s *server) logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w}
		h.ServeHTTP(rec, r)
		if rec.status == 0 {
			rec.status = http.StatusOK
		}
		s.log.Debug("요청", "method", r.Method, "path", r.URL.Path, "status", rec.status)
	})
}

// SessionCleanup은 만료된 세션 행을 한 시간마다 지운다. ctx가 끝나면 돌아온다.
func SessionCleanup(ctx context.Context, db *sql.DB, log *slog.Logger) {
	sessions := auth.NewSessions(db)
	run := func() {
		if _, err := sessions.DeleteExpired(ctx, time.Now()); err != nil && ctx.Err() == nil {
			log.Error("만료된 세션을 지우지 못했다", "error", err)
		}
	}
	run()
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run()
		}
	}
}

func (s *server) healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

// pageData는 화면 템플릿에 넘기는 값이다.
type pageData struct {
	LoggedIn   bool
	Error      string
	ErrorForm  string // "rpc"이면 RPC 폼 위에, "tor"이면 Tor 폼 위에, 아니면 비밀번호 폼 위에 보인다
	RPC        *rpcForm
	Tor        *torView
	Node       *nodeStatus
	Access     *accessView
	BlankTor   bool // 비밀값 검사에 걸렸다. Tor 폼의 켜기 체크와 onion 칸을 비워 그린다
	BlankRPC   bool // 비밀값 검사에 걸렸다. RPC 폼의 모든 칸을 비워 그린다
	SetupToken bool // 첫 실행 화면에 토큰 칸을 보인다(6.2.1절)

	Dash     *dashView
	AcctForm *accountForm
	Head     *accountHead // 계정 화면들의 위쪽 공통 영역(render가 채운다)
	RPCIn    *rpcForm     // 오류로 다시 그릴 때 RPC 폼에 채울 입력(비밀번호 칸은 늘 비운다)
	TorIn    *torView     // 오류로 다시 그릴 때 Tor 폼에 채울 입력
	NoRPC    bool         // RPC 설정이 없다
	Acct     *accountView
	Stale    bool // 노드에 연결하지 못했다(6.3.4절)
	Sync     *syncView
	Addr     *addrPage
	Search   *searchView
	Utxo     *utxoPage
	Send     *sendView
	SendOp   *sendOpView
	Draft    *draftView
	Drafts   *draftsPage
	Tx       *txPage

	Reloadable bool // 다시 읽어도 되는 화면(GET 200). render가 채운다
}

func (s *server) render(w http.ResponseWriter, status int, name string, d pageData) {
	s.fillHead(name, &d)
	// 200으로 그린 화면은 GET이다(POST는 성공하면 303으로 보내고, 실패만 다시 그린다).
	// 동기화 뒤 app.js가 이 화면만 스스로 다시 읽는다.
	d.Reloadable = status == http.StatusOK
	var buf bytes.Buffer
	if err := s.pages[name].ExecuteTemplate(&buf, "layout", d); err != nil {
		s.log.Error("화면을 그리지 못했다", "page", name, "error", err)
		http.Error(w, "서버 오류", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

func (s *server) serverError(w http.ResponseWriter, what string, err error) {
	// 클라이언트가 끊었거나 시간이 지난 경우다. 응답할 상대가 없으니 조용히 끝낸다.
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		s.log.Debug(what + ": 요청이 끝났다")
		return
	}
	s.log.Error(what, "error", err)
	http.Error(w, "서버 오류", http.StatusInternalServerError)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "서버 오류", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(append(b, '\n'))
}

func isAPI(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/api/") }

func (s *server) loginRequired(w http.ResponseWriter, r *http.Request) {
	switch {
	case isAPI(r):
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "로그인이 필요하다"})
	case r.Header.Get("HX-Request") == "true":
		w.Header().Set("HX-Redirect", "/login")
		w.WriteHeader(http.StatusUnauthorized)
	default:
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	}
}

func (s *server) sessionToken(r *http.Request) string {
	c, err := r.Cookie(s.cookie)
	if err != nil {
		return ""
	}
	return c.Value
}

// protect는 첫 실행과 세션을 확인한 뒤에야 처리기를 부른다. 본문은 읽지 않는다.
func (s *server) protect(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, exists, err := s.pw.Get(r.Context())
		if err != nil {
			s.serverError(w, "비밀번호 행을 읽지 못했다", err)
			return
		}
		if !exists {
			if isAPI(r) {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "로그인이 필요하다"})
				return
			}
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}
		ok, err := s.sessions.Valid(r.Context(), s.sessionToken(r), time.Now())
		if err != nil {
			s.serverError(w, "세션을 확인하지 못했다", err)
			return
		}
		if !ok {
			s.loginRequired(w, r)
			return
		}
		next(w, r)
	})
}

func tooLarge(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Connection", "close")
	http.Error(w, "요청 본문이 너무 크다", http.StatusRequestEntityTooLarge)
}

// parseForm은 본문 상한을 걸고 폼을 읽는다. 상한을 넘으면 413을 쓰고, 해석에 실패하면
// 해당 화면을 400으로 다시 그린다(입력값은 되풀이하지 않는다). 쓸 수 있으면 true를 돌려준다.
func (s *server) parseForm(w http.ResponseWriter, r *http.Request, limit int64, page string, loggedIn bool) bool {
	if r.ContentLength > limit {
		tooLarge(w)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := r.ParseForm(); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			tooLarge(w)
			return false
		}
		d := pageData{LoggedIn: loggedIn, Error: "요청 본문을 읽지 못했다. 폼을 다시 열어 보낸다."}
		if page == "settings" {
			switch {
			case r.URL.Path == "/settings/tor":
				d.ErrorForm = "tor"
			}
			s.renderSettings(w, r, http.StatusBadRequest, d)
		} else {
			s.render(w, http.StatusBadRequest, page, d)
		}
		return false
	}
	return true
}

func (s *server) setCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.cookie,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   s.opts.CookieSecure,
		SameSite: http.SameSiteStrictMode,
	})
}

const (
	msgBusy        = "잠시 뒤 다시 시도한다"
	msgPasswordLen = "비밀번호는 앞뒤 공백을 뺀 길이로 12자 이상 128자 이하여야 한다. 길이를 맞춰 다시 넣는다."
	msgMismatch    = "두 비밀번호가 같지 않다. 같은 값을 두 번 넣는다."
)

func (s *server) index(w http.ResponseWriter, r *http.Request) {
	dash, err := s.buildDashboard(r.Context())
	if err != nil {
		s.serverError(w, "대시보드를 읽지 못했다", err)
		return
	}
	st, err := s.nodeState(r.Context())
	if err != nil {
		s.serverError(w, "노드 상태를 기다리지 못했다", err)
		return
	}
	sv, err := s.buildSyncView(r.Context())
	if err != nil {
		s.serverError(w, "동기화 상태를 읽지 못했다", err)
		return
	}
	s.render(w, http.StatusOK, "dashboard", pageData{LoggedIn: true, Dash: dash, Node: &st, Sync: sv})
}

func (s *server) setupGet(w http.ResponseWriter, r *http.Request) {
	_, exists, err := s.pw.Get(r.Context())
	if err != nil {
		s.serverError(w, "비밀번호 행을 읽지 못했다", err)
		return
	}
	if exists {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.render(w, http.StatusOK, "setup", pageData{SetupToken: s.opts.SetupTokenFile != ""})
}

func (s *server) setupPost(w http.ResponseWriter, r *http.Request) {
	_, exists, err := s.pw.Get(r.Context())
	if err != nil {
		s.serverError(w, "비밀번호 행을 읽지 못했다", err)
		return
	}
	if exists {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if !s.parseForm(w, r, loginBodyLimit, "setup", false) {
		return
	}
	needToken := s.opts.SetupTokenFile != ""
	// 6.2.1절: 첫 실행 토큰을 먼저 본다. 앱에 닿는 다른 사람(tailnet의 다른 기기 등)이 주인보다 먼저
	// 비밀번호를 정하지 못하게 한다. 토큰은 서버의 데이터 폴더에만 있다.
	if msg, ok := s.checkSetupToken(r.PostForm.Get("setup_token")); !ok {
		s.render(w, http.StatusForbidden, "setup", pageData{Error: msg, SetupToken: needToken})
		return
	}
	pass, confirm := r.PostForm.Get("password"), r.PostForm.Get("password_confirm")
	if pass != confirm {
		s.render(w, http.StatusBadRequest, "setup", pageData{Error: msgMismatch, SetupToken: needToken})
		return
	}
	if !auth.PasswordLengthOK(pass) {
		s.render(w, http.StatusBadRequest, "setup", pageData{Error: msgPasswordLen, SetupToken: needToken})
		return
	}
	hash, err := s.hasher.Hash(r.Context(), pass)
	if errors.Is(err, auth.ErrBusy) {
		s.render(w, http.StatusServiceUnavailable, "setup", pageData{Error: msgBusy, SetupToken: needToken})
		return
	}
	if err != nil {
		s.serverError(w, "비밀번호를 해시하지 못했다", err)
		return
	}
	if _, err := s.pw.Create(r.Context(), hash, time.Now()); err != nil {
		s.serverError(w, "비밀번호를 저장하지 못했다", err)
		return
	}
	s.dropSetupToken()
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *server) loginGet(w http.ResponseWriter, r *http.Request) {
	_, exists, err := s.pw.Get(r.Context())
	if err != nil {
		s.serverError(w, "비밀번호 행을 읽지 못했다", err)
		return
	}
	if !exists {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	s.render(w, http.StatusOK, "login", pageData{})
}

func (s *server) loginPost(w http.ResponseWriter, r *http.Request) {
	hash, exists, err := s.pw.Get(r.Context())
	if err != nil {
		s.serverError(w, "비밀번호 행을 읽지 못했다", err)
		return
	}
	if !exists {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	if r.ContentLength > loginBodyLimit {
		tooLarge(w)
		return
	}
	// 6.2.2절: 전에 로그인에 성공한 브라우저(기기 쿠키가 지금 비밀번호 해시와 맞는다)는 따로 센다.
	// 모르는 쪽이 틀린 비밀번호를 보내 실패 제한을 걸어도 주인의 기기는 막히지 않는다.
	lim := s.limiter
	if c, err := r.Cookie(auth.DeviceCookieName(s.opts.Network)); err == nil && auth.DeviceTokenValid(c.Value, hash, s.opts.Network) {
		lim = s.devLimiter
	}
	if wait, ok := lim.Check(time.Now()); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(auth.RetryAfterSeconds(wait)))
		s.render(w, http.StatusTooManyRequests, "login", pageData{Error: msgBusy})
		return
	}
	if !s.parseForm(w, r, loginBodyLimit, "login", false) {
		return
	}
	res, err := s.hasher.Login(r.Context(), lim, r.PostForm.Get("password"), hash)
	switch {
	case errors.Is(err, auth.ErrBusy):
		s.render(w, http.StatusServiceUnavailable, "login", pageData{Error: msgBusy})
		return
	case err != nil:
		s.serverError(w, "비밀번호를 검증하지 못했다", err)
		return
	case res.Wait > 0:
		w.Header().Set("Retry-After", strconv.Itoa(auth.RetryAfterSeconds(res.Wait)))
		s.render(w, http.StatusTooManyRequests, "login", pageData{Error: msgBusy})
		return
	case !res.OK:
		s.render(w, http.StatusUnauthorized, "login", pageData{Error: "비밀번호가 맞지 않다"})
		return
	}
	tok, err := s.sessions.Create(r.Context(), time.Now())
	if err != nil {
		s.serverError(w, "세션을 만들지 못했다", err)
		return
	}
	s.setCookie(w, tok, auth.SessionMaxAgeSecs)
	s.setDeviceCookie(w, hash)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// setDeviceCookie는 로그인에 성공한 브라우저에 기기 쿠키를 새로 준다(6.2.2절). 만들지 못하면
// 로그인은 그대로 두고 쿠키만 건너뛴다(그 브라우저는 기기 쿠키 없는 쪽의 실패 제한을 받는다).
func (s *server) setDeviceCookie(w http.ResponseWriter, phc string) {
	v, err := auth.NewDeviceToken(phc, s.opts.Network)
	if err != nil {
		s.log.Warn("기기 쿠키를 만들지 못했다", "error", err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     auth.DeviceCookieName(s.opts.Network),
		Value:    v,
		Path:     "/login",
		MaxAge:   auth.DeviceMaxAgeSecs,
		HttpOnly: true,
		Secure:   s.opts.CookieSecure,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if !limitBody(w, r, defaultBodyLimit) {
		return
	}
	if err := s.sessions.Delete(r.Context(), s.sessionToken(r)); err != nil {
		s.serverError(w, "세션을 지우지 못했다", err)
		return
	}
	s.setCookie(w, "", -1)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *server) passwordPost(w http.ResponseWriter, r *http.Request) {
	if !s.parseForm(w, r, defaultBodyLimit, "settings", true) {
		return
	}
	bad := func(status int, msg string) {
		s.renderSettings(w, r, status, pageData{LoggedIn: true, Error: msg})
	}
	cur := r.PostForm.Get("current_password")
	pass := r.PostForm.Get("new_password")
	confirm := r.PostForm.Get("new_password_confirm")
	if cur == "" || pass == "" || confirm == "" {
		bad(http.StatusBadRequest, "현재 비밀번호와 새 비밀번호를 모두 넣는다.")
		return
	}
	if pass != confirm {
		bad(http.StatusBadRequest, msgMismatch)
		return
	}
	if !auth.PasswordLengthOK(pass) {
		bad(http.StatusBadRequest, msgPasswordLen)
		return
	}
	const wrongCurrent = "현재 비밀번호가 맞지 않다. 지금 쓰는 비밀번호를 다시 넣는다."
	if utf8.RuneCountInString(cur) > auth.MaxPasswordLen {
		bad(http.StatusBadRequest, wrongCurrent)
		return
	}
	hash, exists, err := s.pw.Get(r.Context())
	if err == nil && !exists {
		err = errors.New("비밀번호 행이 없다")
	}
	if err != nil {
		s.serverError(w, "비밀번호 행을 읽지 못했다", err)
		return
	}
	// 6.2.4절: 현재 비밀번호 확인에도 실패 제한을 건다. 로그인과 따로 세어, 세션을 가진 쪽이
	// 비밀번호를 무제한으로 맞혀 보지 못하게 하고 로그인 화면은 막지 않는다.
	res, err := s.hasher.Login(r.Context(), s.pwLimiter, cur, hash)
	switch {
	case errors.Is(err, auth.ErrBusy):
		bad(http.StatusServiceUnavailable, msgBusy)
		return
	case err != nil:
		s.serverError(w, "비밀번호를 검증하지 못했다", err)
		return
	case res.Wait > 0:
		w.Header().Set("Retry-After", strconv.Itoa(auth.RetryAfterSeconds(res.Wait)))
		bad(http.StatusTooManyRequests, msgBusy)
		return
	case !res.OK:
		bad(http.StatusBadRequest, wrongCurrent)
		return
	}
	newHash, err := s.hasher.Hash(r.Context(), pass)
	if errors.Is(err, auth.ErrBusy) {
		bad(http.StatusServiceUnavailable, msgBusy)
		return
	}
	if err != nil {
		s.serverError(w, "비밀번호를 해시하지 못했다", err)
		return
	}
	tok, err := s.pw.ChangeWithSession(r.Context(), newHash, time.Now())
	if err != nil {
		s.serverError(w, "비밀번호를 바꾸지 못했다", err)
		return
	}
	s.setCookie(w, tok, auth.SessionMaxAgeSecs)
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

func (s *server) apiStatus(w http.ResponseWriter, r *http.Request) {
	node, err := s.nodeState(r.Context())
	if err != nil {
		s.serverError(w, "노드 상태를 기다리지 못했다", err)
		return
	}
	tv, err := s.loadTorView(r)
	if err != nil {
		s.serverError(w, "Tor 설정을 읽지 못했다", err)
		return
	}
	var onion any
	if tv.OnionHost != "" {
		onion = tv.OnionHost
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"network":        s.opts.Network,
		"app_version":    s.opts.AppVersion,
		"schema_version": s.schema,
		"config": map[string]any{
			"scan_batch_blocks":   s.opts.ScanBatchBlocks,
			"scan_batch_pause_ms": s.opts.ScanBatchPauseMs,
			"sync_interval_sec":   s.opts.SyncIntervalSec,
			"cookie_secure":       s.opts.CookieSecure,
		},
		"node": node.apiNode(),
		"tor":  map[string]any{"enabled": tv.Enabled, "onion_host": onion},
	})
}

var contentTypes = map[string]string{
	".css": "text/css; charset=utf-8",
	".js":  "text/javascript; charset=utf-8",
	".svg": "image/svg+xml",
	".txt": "text/plain; charset=utf-8",
}

func (s *server) serveStatic(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/static/")
	if name == "" || strings.HasSuffix(name, "/") || !fs.ValidPath(name) {
		http.NotFound(w, r)
		return
	}
	// 이 셋은 루트 경로로만 내보낸다(PRD 3.1절, 5.1절의 no-store 예외는 /offline.html 하나).
	switch name {
	case "offline.html", "sw.js", "manifest.webmanifest":
		http.NotFound(w, r)
		return
	}
	info, err := fs.Stat(s.static, name)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(s.static, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ct, ok := contentTypes[strings.ToLower(path.Ext(name))]
	if !ok {
		ct = http.DetectContentType(data)
	}
	w.Header().Set("Content-Type", ct)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// serveRoot는 embed한 정적 파일 하나를 루트 경로로 내보낸다(PRD 3.1절, 6.11절). 로그인 없이 열린다.
func (s *server) serveRoot(name, contentType, cacheControl string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := fs.ReadFile(s.static, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", cacheControl)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}
}
