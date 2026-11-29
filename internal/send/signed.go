package send

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"unicode/utf8"

	"watchdog-wallet/internal/account"
	"watchdog-wallet/internal/corerpc"
)

// 서명본 들여오기의 오류 문구(PRD 6.7.8절).
const (
	MsgSignedFormat   = "PSBT나 원시 거래 형식이 아니다"
	MsgSignedMismatch = "서명본이 이 초안과 다른 거래다"
	MsgSignedNotFinal = "서명이 완결되지 않았다. 하드월렛에서 서명을 마쳤는지 확인한다"
)

var (
	// ErrSignedFormat은 PSBT나 원시 거래 꼴이 아닐 때 돌려준다.
	ErrSignedFormat = errors.New(MsgSignedFormat)
	// ErrSignedSecret은 비밀값으로 보이는 글자를 받았을 때 돌려준다(PRD 6.4.4절).
	ErrSignedSecret = errors.New(account.SecretMessage)
)

var psbtMagic = []byte{0x70, 0x73, 0x62, 0x74, 0xff}

// minRawTxHex는 원시 거래 16진수의 최소 길이다(PRD 6.7.8절 2단계).
const minRawTxHex = 120

// SignedKind는 들여온 서명본의 종류다.
type SignedKind int

const (
	SignedPSBT  SignedKind = iota + 1 // Data는 정규화한 base64 PSBT
	SignedRawTx                       // Data는 소문자 16진수 원시 거래
)

// Signed는 형식 판별의 결과다.
type Signed struct {
	Kind SignedKind
	Data string
}

// ClassifySigned는 서명본 입력을 판별한다. file이 비어 있지 않으면 file을, 아니면 payload를 쓴다.
// 글자는 형식 판별보다 먼저 비밀값 검사를 한다(PRD 6.4.4절). 오류에 입력 글자를 담지 않는다.
func ClassifySigned(payload string, file []byte) (Signed, error) {
	if len(file) > 0 {
		if bytes.HasPrefix(file, psbtMagic) {
			return Signed{SignedPSBT, base64.StdEncoding.EncodeToString(file)}, nil
		}
		if !utf8.Valid(file) {
			return Signed{}, ErrSignedFormat
		}
		return classifyText(string(file))
	}
	if strings.TrimSpace(payload) == "" {
		return Signed{}, ErrSignedFormat
	}
	return classifyText(payload)
}

// LooksSecretSigned는 payload와 글자로 읽는 파일 어느 쪽이든 비밀값으로 보이는지 본다(PRD 6.4.4절).
// 이진 PSBT 파일은 글자로 읽지 않으므로 보지 않는다.
func LooksSecretSigned(payload string, file []byte) bool {
	if account.LooksSecret(payload) {
		return true
	}
	if len(file) > 0 && !bytes.HasPrefix(file, psbtMagic) && utf8.Valid(file) {
		return account.LooksSecret(string(file))
	}
	return false
}

func classifyText(text string) (Signed, error) {
	if account.LooksSecret(text) {
		return Signed{}, ErrSignedSecret
	}
	t := strings.TrimSpace(text)
	if t == "" {
		return Signed{}, ErrSignedFormat
	}
	if raw, err := base64.StdEncoding.DecodeString(t); err == nil && bytes.HasPrefix(raw, psbtMagic) {
		return Signed{SignedPSBT, base64.StdEncoding.EncodeToString(raw)}, nil
	}
	if len(t)%2 == 0 && isHex(t) {
		raw, err := hex.DecodeString(t)
		if err != nil {
			return Signed{}, ErrSignedFormat
		}
		if bytes.HasPrefix(raw, psbtMagic) {
			return Signed{SignedPSBT, base64.StdEncoding.EncodeToString(raw)}, nil
		}
		if len(t) >= minRawTxHex {
			return Signed{SignedRawTx, strings.ToLower(t)}, nil
		}
	}
	return Signed{}, ErrSignedFormat
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return s != ""
}

// SameTx는 decoderawtransaction 결과(signed)와 초안 PSBT의 tx(draft)를 견준다(PRD 6.7.8절 4단계).
// version, locktime, 입력의 순서와 txid, vout, sequence, 출력의 순서와 금액, scriptPubKey.hex가 모두 같아야 한다.
func SameTx(signed *corerpc.DecodedTx, draft *corerpc.DecodedPSBT) bool {
	if signed == nil || draft == nil || !draft.HasTx {
		return false
	}
	if signed.Version != draft.TxVersion || signed.LockTime != draft.LockTime {
		return false
	}
	if len(signed.Vin) != len(draft.Vin) || len(signed.Vout) != len(draft.Vout) {
		return false
	}
	for i, a := range signed.Vin {
		b := draft.Vin[i]
		if a.TxID != b.TxID || a.Vout != b.Vout || a.Sequence != b.Sequence {
			return false
		}
	}
	for i, a := range signed.Vout {
		b := draft.Vout[i]
		if a.Sats != b.Sats || !strings.EqualFold(a.SPKHex, b.SPKHex) {
			return false
		}
	}
	return true
}
