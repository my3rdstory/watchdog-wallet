package web

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"watchdog-wallet/internal/account"
	"watchdog-wallet/internal/notify"
	"watchdog-wallet/internal/secret"
	"watchdog-wallet/internal/store"
)

// Notifier는 시험 보내기를 시작하는 쪽이다(PRD 6.10.4절). *notify.Notifier가 이 모양이다.
type Notifier interface {
	SendTest() error
}

var (
	botTokenRE = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)
	chatIDRE   = regexp.MustCompile(`^-?[0-9]+$`)
	hhmmRE     = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
)

const (
	maxBotTokenLen = 100
	maxChatIDLen   = 32
	maxNotifyTimes = 4
)

// 입력값을 되풀이하지 않는 문구다.
const (
	msgNotifyEnabled  = "켜기 칸의 값이 올바르지 않다. 켜려면 체크하고 끄려면 체크를 푼다."
	msgNotifyToken    = "봇 토큰 모양이 틀렸다. BotFather가 준 «숫자:영문 숫자 _ -» 꼴의 100자 이하 값을 그대로 넣는다. 바꾸지 않으려면 비워 둔다."
	msgNotifyChat     = "채팅 ID 모양이 틀렸다. 앞에 -가 올 수 있는 숫자만 32자 이하로 넣는다. 바꾸지 않으려면 비워 둔다."
	msgNotifyTimes    = "시각 모양이 틀렸다. 24시간 HH:MM을 쉼표로 나눠 1개에서 4개까지 넣는다(예: 07:00,19:30)."
	msgNotifyNeedBoth = "알림을 켜려면 봇 토큰과 채팅 ID가 모두 저장돼 있어야 한다. 빠진 값을 넣고 다시 저장한다."
	msgNotifyNoTest   = "봇 토큰과 채팅 ID를 먼저 저장한다."
	msgNotifyClosing  = "서버가 멈추는 중이다. 다시 켜진 뒤 시험 보내기를 누른다."
)

// notifyLogRow는 설정 화면 최근 기록 표의 한 줄이다. 없는 값은 «없음»이다.
type notifyLogRow struct {
	CreatedAt, Kind, Slot, Attempts, Result, ErrorKind, HTTPStatus string
}

// notifyView는 설정 화면의 알림 칸에 보이는 값이다. 입력값은 담지 않고 저장한 값만 담는다.
// 토큰과 채팅 ID는 있는지만 담는다(PRD 6.2.9절).
type notifyView struct {
	Enabled  bool
	Times    string
	HasToken bool
	HasChat  bool
	Log      []notifyLogRow
}

func orNone(s string) string {
	if s == "" {
		return "없음"
	}
	return s
}

func (s *server) loadNotifyView(r *http.Request) (*notifyView, error) {
	ns, err := store.GetNotifySettings(r.Context(), s.opts.DB)
	if err != nil {
		return nil, err
	}
	rows, err := store.ListNotifyLog(r.Context(), s.opts.DB, 10)
	if err != nil {
		return nil, err
	}
	v := &notifyView{Enabled: ns.Enabled, Times: ns.Times, HasToken: ns.BotTokenEnc != "", HasChat: ns.ChatID != "",
		Log: make([]notifyLogRow, 0, len(rows))}
	for _, l := range rows {
		row := notifyLogRow{Kind: l.Kind, Slot: orNone(l.Slot), Attempts: strconv.Itoa(l.Attempts), Result: l.Result,
			ErrorKind: orNone(l.ErrorKind), HTTPStatus: "없음"}
		cr := l.CreatedAt
		row.CreatedAt = localTime(&cr)
		if l.HTTPStatus != 0 {
			row.HTTPStatus = strconv.Itoa(l.HTTPStatus)
		}
		v.Log = append(v.Log, row)
	}
	return v, nil
}

func (s *server) notifyPost(w http.ResponseWriter, r *http.Request) {
	if !s.parseForm(w, r, defaultBodyLimit, "settings", true) {
		return
	}
	bad := func(msg string) {
		// 거부한 입력은 되풀이하지 않는다. 폼은 저장한 값으로 그린다.
		s.renderSettings(w, r, http.StatusBadRequest, pageData{LoggedIn: true, Error: msg, ErrorForm: "notify"})
	}
	// 6.4.4절: 봇 토큰 칸이 비밀번호 칸이어도 모든 칸을 다른 검사보다 먼저 본다.
	// 값은 DB와 로그와 응답에 남기지 않고 알림 칸을 비워 그린다.
	for _, vs := range r.PostForm {
		for _, v := range vs {
			if account.LooksSecret(v) {
				s.renderSettings(w, r, http.StatusBadRequest,
					pageData{LoggedIn: true, Error: account.SecretMessage, ErrorForm: "notify", BlankNotify: true})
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
		bad(msgNotifyEnabled)
		return
	}
	token := strings.TrimSpace(r.PostForm.Get("bot_token"))
	if token != "" && (len(token) > maxBotTokenLen || !botTokenRE.MatchString(token)) {
		bad(msgNotifyToken)
		return
	}
	chat := strings.TrimSpace(r.PostForm.Get("chat_id"))
	if chat != "" && (len(chat) > maxChatIDLen || !chatIDRE.MatchString(chat)) {
		bad(msgNotifyChat)
		return
	}
	parts := strings.Split(r.PostForm.Get("times"), ",")
	if len(parts) > maxNotifyTimes {
		bad(msgNotifyTimes)
		return
	}
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if !hhmmRE.MatchString(p) {
			bad(msgNotifyTimes)
			return
		}
		parts[i] = p
	}
	times := strings.Join(parts, ",")

	stored, err := store.GetNotifySettings(r.Context(), s.opts.DB)
	if err != nil {
		s.serverError(w, "알림 설정을 읽지 못했다", err)
		return
	}
	if enabled && ((token == "" && stored.BotTokenEnc == "") || (chat == "" && stored.ChatID == "")) {
		bad(msgNotifyNeedBoth)
		return
	}
	var enc string
	if token != "" {
		if s.opts.Secrets == nil {
			s.serverError(w, "암호화 키가 없다", errors.New("Secrets가 없다"))
			return
		}
		if enc, err = s.opts.Secrets.Encrypt(secret.NameTelegramToken, []byte(token)); err != nil {
			s.serverError(w, "텔레그램 토큰을 암호화하지 못했다", err)
			return
		}
	}
	if err := store.SaveNotifySettings(r.Context(), s.opts.DB, enabled, enc, chat, times); err != nil {
		s.serverError(w, "알림 설정을 저장하지 못했다", err)
		return
	}
	s.log.Info("알림 설정을 저장했다", "enabled", enabled)
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

func (s *server) notifyTestPost(w http.ResponseWriter, r *http.Request) {
	if !s.parseForm(w, r, defaultBodyLimit, "settings", true) {
		return
	}
	err := notify.ErrCannotSend
	if s.opts.Notifier != nil {
		err = s.opts.Notifier.SendTest()
	}
	if errors.Is(err, notify.ErrClosing) {
		s.renderSettings(w, r, http.StatusServiceUnavailable, pageData{LoggedIn: true, Error: msgNotifyClosing, ErrorForm: "notify"})
		return
	}
	if errors.Is(err, notify.ErrCannotSend) {
		s.renderSettings(w, r, http.StatusBadRequest, pageData{LoggedIn: true, Error: msgNotifyNoTest, ErrorForm: "notify"})
		return
	}
	if err != nil {
		s.serverError(w, "시험 보내기를 시작하지 못했다", err)
		return
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

// apiNotifyLog는 /api/notify/log다(5.5절). 필드는 4.2절 notify_log의 열 이름이다.
func (s *server) apiNotifyLog(w http.ResponseWriter, r *http.Request) {
	rows, err := store.ListNotifyLog(r.Context(), s.opts.DB, 20)
	if err != nil {
		s.serverError(w, "알림 기록을 읽지 못했다", err)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, l := range rows {
		var slot, kind any
		if l.Slot != "" {
			slot = l.Slot
		}
		if l.ErrorKind != "" {
			kind = l.ErrorKind
		}
		var status any
		if l.HTTPStatus != 0 {
			status = l.HTTPStatus
		}
		out = append(out, map[string]any{"id": l.ID, "created_at": l.CreatedAt, "kind": l.Kind, "slot": slot,
			"attempts": l.Attempts, "result": l.Result, "error_kind": kind, "http_status": status})
	}
	writeJSON(w, http.StatusOK, map[string]any{"log": out})
}
