package web

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"watchdog-wallet/internal/account"
	"watchdog-wallet/internal/config"
	"watchdog-wallet/internal/store"
)

// onionHostRE는 v3 onion 주소의 모양이다(PRD 4.2절, 6.9.3절). 대문자는 받지 않는다.
var onionHostRE = regexp.MustCompile(`^[a-z2-7]{56}\.onion$`)

const (
	msgTorEnabled = "켜기 칸의 값이 올바르지 않다. 켜려면 체크하고 끄려면 체크를 푼다."
	msgTorNoHost  = "Tor 접속을 켜려면 onion 주소를 넣는다. hostname 파일의 주소를 그대로 붙여 넣는다."
	msgTorBadHost = "onion 주소 모양이 틀렸다. 영문 소문자와 2에서 7까지의 숫자로 된 56자 뒤에 .onion을 붙인 주소를 hostname 파일에서 그대로 넣는다."
)

// torView는 설정 화면의 Tor 칸에 보이는 값이다. 입력값은 담지 않고 저장한 값만 담는다.
type torView struct {
	Enabled   bool
	OnionHost string
	Dir       string // torrc의 HiddenServiceDir 줄
	Port      string // torrc의 HiddenServicePort 줄
}

func (s *server) loadTorView(r *http.Request) (*torView, error) {
	ts, err := store.GetTorSettings(r.Context(), s.opts.DB)
	if err != nil {
		return nil, err
	}
	return &torView{
		Enabled:   ts.Enabled,
		OnionHost: ts.OnionHost,
		Dir:       "HiddenServiceDir /var/lib/tor/watchdog-wallet-" + s.opts.Network + "/",
		Port:      "HiddenServicePort 80 127.0.0.1:" + strconv.Itoa(config.TorPort(s.appPort)),
	}, nil
}

func (s *server) torPost(w http.ResponseWriter, r *http.Request) {
	if !s.parseForm(w, r, defaultBodyLimit, "settings", true) {
		return
	}
	bad := func(msg string) {
		// 오류 문구에는 입력을 되풀이하지 않는다. 폼에는 넣었던 값을 다시 채운다(비밀값이면 BlankTor가 앞선다).
		in := &torView{Enabled: formFlag(r.PostForm["enabled"]), OnionHost: keepField(r.PostForm.Get("onion_host"), 128)}
		s.renderSettings(w, r, http.StatusBadRequest, pageData{LoggedIn: true, Error: msg, ErrorForm: "tor", TorIn: in})
	}
	// 6.4.4절: 모든 칸을 다른 검사보다 먼저 본다. 값은 DB와 로그와 응답에 남기지 않고 Tor 칸을 비워 그린다.
	for _, vs := range r.PostForm {
		for _, v := range vs {
			if account.LooksSecret(v) {
				s.renderSettings(w, r, http.StatusBadRequest,
					pageData{LoggedIn: true, Error: account.SecretMessage, ErrorForm: "tor", BlankTor: true})
				return
			}
		}
	}
	var enabled bool
	switch vs := r.PostForm["enabled"]; {
	case len(vs) == 0:
	case len(vs) == 1 && vs[0] == "on":
		enabled = true
	default:
		bad(msgTorEnabled)
		return
	}
	host := strings.TrimSpace(r.PostForm.Get("onion_host"))
	switch {
	case host == "" && enabled:
		bad(msgTorNoHost)
		return
	case host != "" && !onionHostRE.MatchString(host):
		bad(msgTorBadHost)
		return
	}
	if err := store.SaveTorSettings(r.Context(), s.opts.DB, store.TorSettings{Enabled: enabled, OnionHost: host}); err != nil {
		s.serverError(w, "Tor 설정을 저장하지 못했다", err)
		return
	}
	s.log.Info("Tor 설정을 저장했다", "enabled", enabled)
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}
