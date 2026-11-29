package web

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/skip2/go-qrcode"

	"watchdog-wallet/internal/send"
	"watchdog-wallet/internal/store"
)

const (
	msgDraftNoPSBT  = "서명 전 PSBT가 없는 초안이다. 지우고 다시 만든다"
	msgSingleQRNone = "단일 QR에 담기지 않는다. 아래 여러 장 QR이나 파일을 쓴다"

	singleQRSize = 640
	bbqrQRSize   = 480
)

// groupBy4는 글자를 네 글자씩 띄어 쓴다(하드월렛 화면과 대조하기 쉽게, PRD 6.7.5절).
func groupBy4(s string) string {
	r := []rune(s)
	var sb strings.Builder
	for i, c := range r {
		if i > 0 && i%4 == 0 {
			sb.WriteByte(' ')
		}
		sb.WriteRune(c)
	}
	return sb.String()
}

// buildCompare는 하드월렛에서 대조할 항목을 만든다. 경로는 계정에 저장된 꼴 그대로 쓴다.
func buildCompare(a store.Account, d store.Draft) compareView {
	c := compareView{Fee: btcAndSats(d.FeeSats)}
	for _, o := range d.Outputs {
		row := compareOut{Role: roleText(o.Role), Spaced: groupBy4(o.Address), Amount: btcAndSats(o.ValueSats)}
		switch {
		case o.Role == store.RoleRecipient:
			c.Recipients = append(c.Recipients, row)
		default:
			if o.Branch != nil && o.Index != nil {
				row.Path = fmt.Sprintf("m/%s/%d/%d", a.AccountPath, *o.Branch, *o.Index)
			}
			c.Own = append(c.Own, row)
		}
	}
	return c
}

// exportDraft는 내보내기 세 경로가 같이 쓰는 앞부분이다. 응답을 이미 썼으면 ok가 거짓이다.
// 모든 응답에 no-store를 붙인다. 이진 PSBT는 디스크와 로그에 남기지 않는다.
func (s *server) exportDraft(w http.ResponseWriter, r *http.Request) (d store.Draft, raw []byte, ok bool) {
	w.Header().Set("Cache-Control", "no-store")
	id, pok := parseAccountID(r.PathValue("id"))
	if !pok {
		http.NotFound(w, r)
		return d, nil, false
	}
	d, err := store.GetDraft(r.Context(), s.opts.DB, id)
	if errors.Is(err, store.ErrDraftNotFound) {
		http.NotFound(w, r)
		return d, nil, false
	}
	if err != nil {
		s.serverError(w, "초안을 읽지 못했다", err)
		return d, nil, false
	}
	if d.UnsignedPSBT == nil {
		http.Error(w, msgDraftNoPSBT, http.StatusConflict)
		return d, nil, false
	}
	raw, err = base64.StdEncoding.DecodeString(*d.UnsignedPSBT)
	if err != nil {
		s.serverError(w, "서명 전 PSBT를 읽지 못했다", errors.New("base64가 아니다"))
		return d, nil, false
	}
	return d, raw, true
}

// qrPNG는 go-qrcode로 PNG를 만든다. 라이브러리가 패닉을 일으켜도 오류로 돌려준다.
func qrPNG(content string, level qrcode.RecoveryLevel, size int) (png []byte, err error) {
	defer func() {
		if recover() != nil {
			png, err = nil, errors.New("QR 그림을 만들지 못했다")
		}
	}()
	return qrcode.Encode(content, level, size)
}

func (s *server) writePNG(w http.ResponseWriter, content string, level qrcode.RecoveryLevel, size int) {
	b, err := qrPNG(content, level, size)
	if err != nil {
		s.serverError(w, "QR 그림을 만들지 못했다", err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	_, _ = w.Write(b)
}

// draftPSBTGet은 GET /send/drafts/{id}/psbt다(PRD 6.7.6절).
func (s *server) draftPSBTGet(w http.ResponseWriter, r *http.Request) {
	d, raw, ok := s.exportDraft(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="watchdog-%s-%d-unsigned.psbt"`, s.opts.Network, d.ID))
	w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	_, _ = w.Write(raw)
}

// draftQRGet은 GET /send/drafts/{id}/qr.png다. 단일 QR에 담기지 않는 초안은 409다.
func (s *server) draftQRGet(w http.ResponseWriter, r *http.Request) {
	d, _, ok := s.exportDraft(w, r)
	if !ok {
		return
	}
	if !d.SingleQR {
		http.Error(w, msgSingleQRNone, http.StatusConflict)
		return
	}
	s.writePNG(w, *d.UnsignedPSBT, qrcode.Medium, singleQRSize)
}

// draftBBQrGet은 GET /send/drafts/{id}/bbqr/{n}.png다. 패턴이 «{n}.png» 꼴을 받지 못해 «{file}»로 받는다.
func (s *server) draftBBQrGet(w http.ResponseWriter, r *http.Request) {
	d, raw, ok := s.exportDraft(w, r)
	if !ok {
		return
	}
	_ = d
	num, found := strings.CutSuffix(r.PathValue("file"), ".png")
	if !found || num == "" || (len(num) > 1 && num[0] == '0') {
		http.NotFound(w, r)
		return
	}
	for i := 0; i < len(num); i++ {
		if num[i] < '0' || num[i] > '9' {
			http.NotFound(w, r)
			return
		}
	}
	n, err := strconv.Atoi(num)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	parts, err := send.EncodeBBQr(raw)
	if err != nil {
		s.serverError(w, "BBQr 조각을 만들지 못했다", err)
		return
	}
	if n >= len(parts) {
		http.NotFound(w, r)
		return
	}
	s.writePNG(w, parts[n], qrcode.Low, bbqrQRSize)
}
