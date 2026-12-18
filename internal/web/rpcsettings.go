package web

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"watchdog-wallet/internal/account"
	"watchdog-wallet/internal/config"
	"watchdog-wallet/internal/corerpc"
	"watchdog-wallet/internal/secret"
	"watchdog-wallet/internal/store"
)

const (
	maxRPCPasswordBytes = 1024
	maxRPCUserRunes     = 64

	msgRPCHost = "RPC는 이 서버 안(127.0.0.1)의 노드에만 연결한다"
)

// rpcForm은 설정 화면의 RPC 폼에 채우는 값이다. 비밀번호는 담지 않는다.
type rpcForm struct {
	Host        string
	Port        string
	AuthMode    string
	Username    string
	CookieFile  string
	DefaultPort int
	HasPassword bool
}

// loadRPCForm은 저장한 값(없으면 기본값)으로 폼을 채운다.
func (s *server) loadRPCForm(r *http.Request) (*rpcForm, error) {
	f := &rpcForm{Host: "127.0.0.1", AuthMode: corerpc.AuthUserPass, DefaultPort: s.rpcPort}
	rs, ok, err := store.GetRPCSettings(r.Context(), s.opts.DB)
	if err != nil {
		return nil, err
	}
	if ok {
		f.Host, f.Port, f.AuthMode = rs.Host, strconv.Itoa(rs.Port), rs.AuthMode
		f.Username, f.CookieFile, f.HasPassword = rs.Username, rs.CookieFile, rs.PasswordEnc != ""
	}
	return f, nil
}

// renderSettings는 설정 화면을 그린다. RPC와 Tor 폼은 저장한 값으로 채우고, 오류로 다시 그리면 넣었던 값(비밀번호 칸 빼고)으로 채운다.
func (s *server) renderSettings(w http.ResponseWriter, r *http.Request, status int, d pageData) {
	f, err := s.loadRPCForm(r)
	if err != nil {
		s.serverError(w, "RPC 설정을 읽지 못했다", err)
		return
	}
	if d.BlankRPC {
		f = &rpcForm{DefaultPort: f.DefaultPort, HasPassword: f.HasPassword}
	} else if d.RPCIn != nil {
		in := *d.RPCIn
		in.DefaultPort, in.HasPassword = f.DefaultPort, f.HasPassword
		f = &in
	}
	d.RPC = f
	tv, err := s.loadTorView(r)
	if err != nil {
		s.serverError(w, "Tor 설정을 읽지 못했다", err)
		return
	}
	if d.BlankTor {
		tv.Enabled, tv.OnionHost = false, ""
	} else if d.TorIn != nil {
		tv.Enabled, tv.OnionHost = d.TorIn.Enabled, d.TorIn.OnionHost
	}
	d.Tor = tv
	d.Access = s.accessInfo()
	s.render(w, status, "settings", d)
}

// accessInfo는 설정 화면의 접속 안내다(6.9.2절). tailnet 이름은 넣지 않는다.
func (s *server) accessInfo() *accessView {
	local := url.URL{Scheme: "http", Host: net.JoinHostPort(config.BindHost, strconv.Itoa(s.appPort))}
	return &accessView{
		URL:       local.String(),
		HTTPSPort: s.httpsPort,
		Command:   fmt.Sprintf("tailscale serve --bg --https=%d %s", s.httpsPort, local.String()),
	}
}

func (s *server) settingsGet(w http.ResponseWriter, r *http.Request) {
	s.renderSettings(w, r, http.StatusOK, pageData{LoggedIn: true})
}

func (s *server) rpcPost(w http.ResponseWriter, r *http.Request) {
	if !s.parseForm(w, r, defaultBodyLimit, "settings", true) {
		return
	}
	// 넣은 값은 오류로 다시 그릴 때 칸에 그대로 채운다(비밀번호 칸은 빼고). 비밀값 검사에 걸리면 BlankRPC가 앞선다.
	in := &rpcForm{Host: keepField(r.PostForm.Get("host"), 64), Port: keepField(r.PostForm.Get("port"), 16),
		AuthMode: keepField(r.PostForm.Get("auth_mode"), 16), Username: keepField(r.PostForm.Get("username"), 256),
		CookieFile: keepField(r.PostForm.Get("cookie_file"), 1024)}
	bad := func(status int, msg string) {
		s.renderSettings(w, r, status, pageData{LoggedIn: true, Error: msg, ErrorForm: "rpc", RPCIn: in})
	}
	// 6.4.4절: 비밀번호 칸을 뺀 모든 글자 칸을 다른 검사보다 먼저 본다. 값은 어디에도 남기지 않는다.
	for k, vs := range r.PostForm {
		if k == "password" {
			continue
		}
		for _, v := range vs {
			if account.LooksSecret(v) {
				s.renderSettings(w, r, http.StatusBadRequest,
					pageData{LoggedIn: true, Error: account.SecretMessage, ErrorForm: "rpc", BlankRPC: true})
				return
			}
		}
	}
	host := strings.TrimSpace(r.PostForm.Get("host"))
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		bad(http.StatusBadRequest, msgRPCHost)
		return
	}
	port := s.rpcPort
	if p := strings.TrimSpace(r.PostForm.Get("port")); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 || strings.ContainsAny(p, "+-") {
			bad(http.StatusBadRequest, "포트는 1에서 65535 사이의 정수여야 한다. 비우면 기본 포트("+strconv.Itoa(s.rpcPort)+")를 쓴다.")
			return
		}
		port = n
	}
	mode := r.PostForm.Get("auth_mode")
	if mode != corerpc.AuthUserPass && mode != corerpc.AuthCookie {
		bad(http.StatusBadRequest, "인증 방식은 사용자 이름과 비밀번호 또는 쿠키 파일 가운데 하나를 고른다.")
		return
	}
	stored, hasStored, err := store.GetRPCSettings(r.Context(), s.opts.DB)
	if err != nil {
		s.serverError(w, "RPC 설정을 읽지 못했다", err)
		return
	}
	if s.opts.Secrets == nil {
		s.serverError(w, "암호화 키가 없다", errors.New("Secrets가 없다"))
		return
	}

	cfg := corerpc.Config{Host: host, Port: port, AuthMode: mode}
	newSettings := store.RPCSettings{Host: host, Port: port, AuthMode: mode}
	if mode == corerpc.AuthUserPass {
		user := r.PostForm.Get("username")
		if n := utf8.RuneCountInString(user); n < 1 || n > maxRPCUserRunes || strings.Contains(user, ":") {
			bad(http.StatusBadRequest, "사용자 이름은 콜론 없이 1자에서 64자로 넣는다.")
			return
		}
		pass := r.PostForm.Get("password")
		if len(pass) > maxRPCPasswordBytes {
			bad(http.StatusBadRequest, "비밀번호가 너무 길다. 1024바이트 이하로 넣는다.")
			return
		}
		cfg.Username, newSettings.Username = user, user
		switch {
		case pass != "":
			cfg.Password = pass
		case hasStored && stored.AuthMode == corerpc.AuthUserPass && stored.PasswordEnc != "":
			plain, err := s.opts.Secrets.Decrypt(secret.NameRPCPassword, stored.PasswordEnc)
			if err != nil {
				bad(http.StatusBadRequest, "저장한 비밀번호를 풀지 못했다. 비밀번호를 다시 넣는다.")
				return
			}
			cfg.Password = string(plain)
			newSettings.PasswordEnc = stored.PasswordEnc
		default:
			bad(http.StatusBadRequest, "비밀번호를 넣는다. 처음 저장하거나 인증 방식을 바꿀 때는 비울 수 없다.")
			return
		}
	} else {
		cf := strings.TrimSpace(r.PostForm.Get("cookie_file"))
		if len(cf) == 0 || cf[0] != '/' || strings.ContainsRune(cf, 0) {
			bad(http.StatusBadRequest, "쿠키 파일은 절대 경로로 넣는다.")
			return
		}
		cfg.CookieFile, newSettings.CookieFile = cf, cf
	}

	cctx, cancel := context.WithTimeout(r.Context(), s.rpcCheck)
	defer cancel()
	bc, err := corerpc.New(cfg).GetBlockchainInfo(cctx)
	if err != nil {
		var ce *corerpc.Error
		if errors.As(err, &ce) {
			s.log.Warn("RPC 설정을 확인하지 못했다", "method", ce.Method, "kind", ce.Kind.String(), "code", ce.Code)
			bad(http.StatusBadGateway, ce.Error())
			return
		}
		s.serverError(w, "RPC 설정을 확인하지 못했다", err)
		return
	}
	if bc.Chain != s.chain {
		bad(http.StatusBadRequest, chainMismatchMsg(bc.Chain, s.opts.Network))
		return
	}
	if newSettings.PasswordEnc == "" && mode == corerpc.AuthUserPass {
		enc, err := s.opts.Secrets.Encrypt(secret.NameRPCPassword, []byte(cfg.Password))
		if err != nil {
			s.serverError(w, "RPC 비밀번호를 암호화하지 못했다", err)
			return
		}
		newSettings.PasswordEnc = enc
	}
	if err := store.SaveRPCSettings(r.Context(), s.opts.DB, newSettings); err != nil {
		s.serverError(w, "RPC 설정을 저장하지 못했다", err)
		return
	}
	s.invalidateNode()
	// 6.3.2절 5단계: 계정이 있으면 모두 대기 줄에 세운다.
	if n, err := s.requestAll(r.Context(), "manual"); err != nil {
		s.log.Error("RPC 설정을 저장한 뒤 동기화를 요청하지 못했다", "error", err)
	} else if n > 0 {
		s.log.Info("RPC 설정을 저장해 동기화를 요청했다", "accounts", n)
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

// accessView는 설정 화면의 접속 안내에 보이는 값이다.
type accessView struct {
	URL       string
	HTTPSPort int
	Command   string
}
