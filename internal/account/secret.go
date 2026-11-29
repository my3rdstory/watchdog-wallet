// Package account는 계정 등록의 순수 로직을 담는다(PRD 6.4절).
// HTTP, DB, RPC를 쓰지 않고 로그도 남기지 않는다.
package account

import (
	"crypto/sha256"
	"regexp"
	"strings"
	"unicode"

	"github.com/btcsuite/btcd/btcutil/base58"
)

// SecretMessage는 니모닉이나 개인 키로 보이는 값을 거부할 때 보이는 문구다(PRD 6.4.4절).
const SecretMessage = "니모닉이나 개인 키로 보이는 값은 받지 않는다. 와치독 월렛에는 xpub만 넣는다. 넣은 값은 저장하지 않았다."

// InputError는 사용자에게 그대로 보일 한국어 오류 문구를 담는다.
// 문구에는 입력값을 넣지 않는다.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

func inputErr(msg string) error { return &InputError{Msg: msg} }

var xprvRe = regexp.MustCompile(`(xprv|yprv|zprv|tprv|uprv|vprv)[1-9A-HJ-NP-Za-km-z]{100,}`)

var privVersions = map[string]bool{
	"0488ade4": true, "049d7878": true, "04b2430c": true,
	"04358394": true, "044a4e28": true, "045f18bc": true,
}

const base58Alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

// decodeCheck는 base58check(4바이트 이중 SHA-256 체크섬)를 풀어 페이로드를 돌려준다.
func decodeCheck(s string) ([]byte, bool) {
	raw := base58.Decode(s)
	if len(raw) < 5 {
		return nil, false
	}
	payload, sum := raw[:len(raw)-4], raw[len(raw)-4:]
	h := sha256.Sum256(payload)
	h = sha256.Sum256(h[:])
	if h[0] != sum[0] || h[1] != sum[1] || h[2] != sum[2] || h[3] != sum[3] {
		return nil, false
	}
	return payload, true
}

// encodeCheck는 페이로드에 체크섬을 붙여 base58로 인코딩한다.
func encodeCheck(payload []byte) string {
	h := sha256.Sum256(payload)
	h = sha256.Sum256(h[:])
	buf := make([]byte, 0, len(payload)+4)
	buf = append(buf, payload...)
	buf = append(buf, h[:4]...)
	return base58.Encode(buf)
}

func hexLower(b []byte) string {
	const d = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		out = append(out, d[c>>4], d[c&15])
	}
	return string(out)
}

func isBase58(s string) bool {
	for i := 0; i < len(s); i++ {
		if strings.IndexByte(base58Alphabet, s[i]) < 0 {
			return false
		}
	}
	return true
}

// LooksSecret는 확장 개인 키, 니모닉, WIF 개인 키로 보이는 입력인지 판정한다(PRD 6.4.4절).
func LooksSecret(s string) bool {
	if xprvRe.MatchString(s) {
		return true
	}
	// 확장 개인 키 B와 WIF는 조각 단위로 본다.
	for _, p := range strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("()[]/", r)
	}) {
		if payload, ok := decodeCheck(p); ok && len(payload) >= 4 && privVersions[hexLower(payload[:4])] {
			return true
		}
	}
	for _, p := range strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || r == '(' || r == ')'
	}) {
		if (len(p) == 51 || len(p) == 52) && strings.IndexByte("5KL9c", p[0]) >= 0 && isBase58(p) {
			return true
		}
	}
	words := 0
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == ',' }) {
		n, ok := 0, true
		for _, r := range w {
			if !unicode.IsLetter(r) {
				ok = false
				break
			}
			n++
		}
		if ok && n >= 1 && n <= 8 {
			words++
		}
	}
	return words >= 12
}

// LooksSecretXpubField는 xpub 칸 전용 검사다. LooksSecret에 16진수 64자 검사를 더한다.
func LooksSecretXpubField(s string) bool {
	if LooksSecret(s) {
		return true
	}
	t := strings.TrimSpace(s)
	if len(t) != 64 {
		return false
	}
	for i := 0; i < len(t); i++ {
		c := t[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}
