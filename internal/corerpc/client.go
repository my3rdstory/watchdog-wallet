// Package corerpc는 비트코인 코어 JSON-RPC 클라이언트다(PRD 6.1절).
// 패키지 안에서는 로그를 쓰지 않고, 오류 문구에 자격 증명을 넣지 않는다.
package corerpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// Kind는 오류의 종류다.
type Kind int

const (
	KindConnect     Kind = iota + 1 // 연결 실패(연결 거부, 시간 초과, 전송 오류)
	KindAuth                        // 인증 실패(HTTP 401)
	KindRPC                         // RPC 오류(응답의 error 객체)
	KindStarting                    // 노드가 시작 중(코드 -28)
	KindBadResponse                 // 잘못된 응답
)

func (k Kind) String() string {
	switch k {
	case KindConnect:
		return "연결 실패"
	case KindAuth:
		return "인증 실패"
	case KindRPC:
		return "RPC 오류"
	case KindStarting:
		return "노드가 시작 중"
	case KindBadResponse:
		return "잘못된 응답"
	}
	return "알 수 없는 오류"
}

// Error는 RPC 호출 오류다.
type Error struct {
	Method  string
	Kind    Kind
	Code    int    // KindRPC, KindStarting의 코어 오류 코드
	Message string // 코어가 준 문구
	Reason  string // KindAuth의 고정 이유(쿠키 파일 문제). 경로와 내용은 담지 않는다.
	Err     error  // 원래 오류(Unwrap용). Error()에 붙이지 않는다.
}

func (e *Error) Error() string {
	switch e.Kind {
	case KindConnect:
		return e.Method + ": 연결 실패"
	case KindAuth:
		if e.Reason != "" {
			return e.Method + ": 인증 실패(" + e.Reason + ")"
		}
		return e.Method + ": 인증 실패(RPC 사용자 이름이나 비밀번호가 틀렸다)"
	case KindRPC:
		return fmt.Sprintf("%s: RPC 오류 %d: %s", e.Method, e.Code, e.Message)
	case KindStarting:
		return fmt.Sprintf("%s: 노드가 시작 중이다(%s)", e.Method, e.Message)
	case KindBadResponse:
		return e.Method + ": 잘못된 응답"
	}
	return e.Method + ": 알 수 없는 오류"
}

func (e *Error) Unwrap() error { return e.Err }

const (
	AuthUserPass = "userpass"
	AuthCookie   = "cookie"

	maxBodyBytes = 128 << 20
)

// Config는 클라이언트 설정이다.
type Config struct {
	Host       string // 127.0.0.1, localhost, ::1
	Port       int
	AuthMode   string // AuthUserPass 또는 AuthCookie
	Username   string
	Password   string
	CookieFile string // 절대 경로
}

// 허용하는 RPC(PRD 6.1.3절 표).
var allowedMethods = map[string]bool{
	"getblockchaininfo": true, "getnetworkinfo": true, "getindexinfo": true,
	"getmempoolinfo": true, "getblockcount": true, "getblockhash": true,
	"getblockheader": true, "getdescriptorinfo": true, "deriveaddresses": true,
	"validateaddress": true, "scanblocks": true, "getdescriptoractivity": true,
	"getrawtransaction": true, "getmempoolentry": true, "estimatesmartfee": true,
	"createpsbt": true, "utxoupdatepsbt": true, "decodepsbt": true,
	"finalizepsbt": true, "decoderawtransaction": true,
	"testmempoolaccept": true, "sendrawtransaction": true,
}

// Client는 코어 JSON-RPC 클라이언트다. 동시에 써도 된다.
type Client struct {
	cfg  Config
	http *http.Client
	id   atomic.Int64

	// 테스트에서 줄일 수 있게 내보내지 않는다.
	shortTimeout time.Duration
	longTimeout  time.Duration
}

// New는 클라이언트를 만든다. 설정 검사는 요청 전에 Call이 한다.
func New(cfg Config) *Client {
	return &Client{
		cfg: cfg,
		http: &http.Client{
			// 환경의 프록시를 쓰지 않는다. 리다이렉트를 따라가지 않는다.
			Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: loopbackDial},
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		shortTimeout: 120 * time.Second,
		longTimeout:  300 * time.Second,
	}
}

func isLocalHost(h string) bool {
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

// loopbackDial은 루프백 IP로만 연결한다. localhost는 이름 풀이 없이 127.0.0.1로 간다.
func loopbackDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, errors.New("주소가 맞지 않는다")
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return nil, errors.New("루프백이 아닌 주소에는 연결하지 않는다")
	}
	var d net.Dialer
	return d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
}

const (
	reasonCookieRead   = "쿠키 파일을 읽지 못했다"
	reasonCookieFormat = "쿠키 파일의 꼴이 틀렸다"
	maxCookieBytes     = 4 << 10
)

// credentials는 사용자와 비밀번호를 돌려준다. 실패하면 고정 이유(reason)를 준다.
func (c *Client) credentials() (user, pass, reason string) {
	switch c.cfg.AuthMode {
	case AuthUserPass:
		return c.cfg.Username, c.cfg.Password, ""
	case AuthCookie:
		if !filepath.IsAbs(c.cfg.CookieFile) {
			return "", "", reasonCookieFormat
		}
		if st, err := os.Stat(c.cfg.CookieFile); err != nil || !st.Mode().IsRegular() {
			return "", "", reasonCookieRead
		}
		f, err := os.OpenFile(c.cfg.CookieFile, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return "", "", reasonCookieRead
		}
		defer f.Close()
		if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
			return "", "", reasonCookieRead
		}
		b, err := io.ReadAll(io.LimitReader(f, maxCookieBytes+1))
		if err != nil {
			return "", "", reasonCookieRead
		}
		if len(b) > maxCookieBytes {
			return "", "", reasonCookieFormat
		}
		s := strings.TrimRight(string(b), "\r\n")
		u, p, ok := strings.Cut(s, ":")
		if !ok {
			return "", "", reasonCookieFormat
		}
		return u, p, ""
	}
	return "", "", reasonCookieFormat
}

type rpcEnvelope struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int             `json:"code"`
		Message json.RawMessage `json:"message"`
	} `json:"error"`
}

// Call은 RPC 하나를 부르고 result를 out에 해석한다. out이 nil이면 result를 버린다.
func (c *Client) Call(ctx context.Context, method string, params []any, out any) error {
	if !allowedMethods[method] {
		return fmt.Errorf("%s: 허용하지 않는 RPC다", method)
	}
	if !isLocalHost(c.cfg.Host) {
		return errors.New("RPC는 이 서버 안(127.0.0.1)의 노드에만 연결한다")
	}
	if c.cfg.Port < 1 || c.cfg.Port > 65535 {
		return errors.New("RPC 포트가 맞지 않는다")
	}
	fail := func(k Kind, cause error) error { return &Error{Method: method, Kind: k, Err: cause} }

	user, pass, reason := c.credentials()
	if reason != "" {
		return &Error{Method: method, Kind: KindAuth, Reason: reason}
	}
	// 호출자 ctx가 취소되면 ctx 오류를, 호출자 deadline이 지나면 연결 실패(시간 초과)를 돌려준다.
	ctxFail := func() error {
		if errors.Is(ctx.Err(), context.Canceled) {
			return ctx.Err()
		}
		return fail(KindConnect, ctx.Err())
	}
	if params == nil {
		params = []any{}
	}
	body, err := json.Marshal(struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int64  `json:"id"`
		Method  string `json:"method"`
		Params  []any  `json:"params"`
	}{"1.0", c.id.Add(1), method, params})
	if err != nil {
		return fail(KindBadResponse, err)
	}

	timeout := c.shortTimeout
	if method == "scanblocks" || method == "getdescriptoractivity" {
		timeout = c.longTimeout
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	u := "http://" + net.JoinHostPort(c.cfg.Host, strconv.Itoa(c.cfg.Port)) + "/"
	req, err := http.NewRequestWithContext(rctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return fail(KindConnect, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(user, pass)

	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctxFail()
		}
		return fail(KindConnect, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return ctxFail()
		}
		return fail(KindConnect, err)
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return fail(KindAuth, nil)
	}
	if len(data) > maxBodyBytes {
		return fail(KindBadResponse, errors.New("응답이 너무 크다"))
	}

	var env rpcEnvelope
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&env); err != nil {
		return fail(KindBadResponse, err)
	}
	if env.Error != nil {
		var msg string
		_ = json.Unmarshal(env.Error.Message, &msg)
		k := KindRPC
		if env.Error.Code == -28 {
			k = KindStarting
		}
		return &Error{Method: method, Kind: k, Code: env.Error.Code, Message: msg}
	}
	if resp.StatusCode != http.StatusOK {
		return fail(KindBadResponse, fmt.Errorf("HTTP %d", resp.StatusCode))
	}
	if out == nil {
		return nil
	}
	if len(env.Result) == 0 {
		return fail(KindBadResponse, errors.New("result가 없다"))
	}
	rd := json.NewDecoder(bytes.NewReader(env.Result))
	rd.UseNumber()
	if err := rd.Decode(out); err != nil {
		return fail(KindBadResponse, err)
	}
	return nil
}
