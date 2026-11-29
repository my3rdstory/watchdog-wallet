package send

import (
	"encoding/base32"
	"errors"
	"strings"
)

// BBQr 인코딩(PRD 6.7.6절). 인코딩 문자 2(압축 없는 base32), 파일 종류 문자 P(PSBT)다.
const (
	// BBQrMaxBody는 조각 하나의 본문 최대 길이다(8의 배수).
	BBQrMaxBody = 368
	// BBQrMaxParts는 머리의 base36 두 자리가 담는 가장 큰 조각 수(ZZ)다.
	BBQrMaxParts = 36*36 - 1
	// BBQrFrameMS는 재생기가 조각을 넘기는 간격(밀리초)이다.
	BBQrFrameMS = 300
)

var (
	// ErrBBQrEmpty는 빈 입력이다.
	ErrBBQrEmpty = errors.New("BBQr로 나눌 내용이 비어 있다")
	// ErrBBQrTooBig은 조각 수가 BBQrMaxParts를 넘는 경우다.
	ErrBBQrTooBig = errors.New("PSBT가 너무 커서 여러 장 QR로 나눌 수 없다")
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// bbqrPlan은 본문 길이 n(>0)에 대한 조각 수와 조각 길이다.
func bbqrPlan(n int) (parts, chunk int) {
	parts = (n + BBQrMaxBody - 1) / BBQrMaxBody
	chunk = (n + parts - 1) / parts
	chunk = (chunk + 7) / 8 * 8
	return parts, chunk
}

// BBQrPartCount는 이진 PSBT 길이(바이트)로 조각 수를 센다. 문자열은 만들지 않는다.
// 빈 입력은 0과 ErrBBQrEmpty, 한도를 넘으면 ErrBBQrTooBig(조각 수는 그대로 돌려준다)다.
func BBQrPartCount(binLen int) (int, error) {
	if binLen <= 0 {
		return 0, ErrBBQrEmpty
	}
	parts, _ := bbqrPlan((binLen*8 + 4) / 5)
	if parts > BBQrMaxParts {
		return parts, ErrBBQrTooBig
	}
	return parts, nil
}

func base36x2(n int) string {
	const digits = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	return string([]byte{digits[n/36], digits[n%36]})
}

// EncodeBBQr은 이진 PSBT를 BBQr 조각 문자열 목록으로 바꾼다. 같은 입력은 늘 같은 조각이 된다.
func EncodeBBQr(bin []byte) ([]string, error) {
	if _, err := BBQrPartCount(len(bin)); err != nil {
		return nil, err
	}
	body := b32.EncodeToString(bin)
	total, chunk := bbqrPlan(len(body))
	parts := make([]string, 0, total)
	for i := 0; i < total; i++ {
		lo := i * chunk
		hi := lo + chunk
		if hi > len(body) || i == total-1 {
			hi = len(body)
		}
		var sb strings.Builder
		sb.Grow(8 + hi - lo)
		sb.WriteString("B$2P")
		sb.WriteString(base36x2(total))
		sb.WriteString(base36x2(i))
		sb.WriteString(body[lo:hi])
		parts = append(parts, sb.String())
	}
	return parts, nil
}
