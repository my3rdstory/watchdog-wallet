package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
)

const b58Alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

// 확장 공개 키 버전 바이트(4바이트, 빅엔디언).
const (
	verTpub uint32 = 0x043587CF
	verUpub uint32 = 0x044A5262
	verVpub uint32 = 0x045F1CF6

	// 메인넷 확장 공개 키(6.4.3절)
	verXpub uint32 = 0x0488B21E
	verYpub uint32 = 0x049D7CB2
	verZpub uint32 = 0x04B24746

	// 6.4.4절 표의 확장 개인 키 버전. 시험이 거부를 보려고 실행 중에 문자열을 만드는 데만 쓴다.
	verTprv uint32 = 0x04358394
	verUprv uint32 = 0x044A4E28
	verVprv uint32 = 0x045F18BC
	verXprv uint32 = 0x0488ADE4
	verYprv uint32 = 0x049D7878
	verZprv uint32 = 0x04B2430C
)

func doubleSHA(b []byte) []byte {
	h1 := sha256.Sum256(b)
	h2 := sha256.Sum256(h1[:])
	return h2[:]
}

func base58Encode(b []byte) string {
	n := new(big.Int).SetBytes(b)
	base := big.NewInt(58)
	mod := new(big.Int)
	var out []byte
	for n.Sign() > 0 {
		n.DivMod(n, base, mod)
		out = append(out, b58Alphabet[mod.Int64()])
	}
	for _, x := range b {
		if x != 0 {
			break
		}
		out = append(out, b58Alphabet[0])
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return string(out)
}

func base58Decode(s string) ([]byte, error) {
	n := new(big.Int)
	base := big.NewInt(58)
	for _, ch := range []byte(s) {
		i := bytes.IndexByte([]byte(b58Alphabet), ch)
		if i < 0 {
			return nil, fmt.Errorf("base58 문자가 아니다: %q", ch)
		}
		n.Mul(n, base)
		n.Add(n, big.NewInt(int64(i)))
	}
	b := n.Bytes()
	zeros := 0
	for zeros < len(s) && s[zeros] == b58Alphabet[0] {
		zeros++
	}
	return append(make([]byte, zeros), b...), nil
}

// base58CheckEncode는 페이로드에 체크섬 4바이트를 붙여 인코드한다.
func base58CheckEncode(payload []byte) string {
	full := append(append([]byte(nil), payload...), doubleSHA(payload)[:4]...)
	return base58Encode(full)
}

// base58CheckDecode는 체크섬을 검사하고 페이로드를 돌려준다.
func base58CheckDecode(s string) ([]byte, error) {
	raw, err := base58Decode(s)
	if err != nil {
		return nil, err
	}
	if len(raw) < 5 {
		return nil, errors.New("base58check 데이터가 너무 짧다")
	}
	payload, sum := raw[:len(raw)-4], raw[len(raw)-4:]
	if !bytes.Equal(doubleSHA(payload)[:4], sum) {
		return nil, errors.New("base58check 체크섬이 맞지 않는다")
	}
	return payload, nil
}

// setExtKeyVersion은 확장 키 문자열의 버전을 to로 바꿔 다시 인코드한다.
func setExtKeyVersion(s string, to uint32) (string, error) {
	p, err := base58CheckDecode(s)
	if err != nil {
		return "", err
	}
	if len(p) != 78 {
		return "", fmt.Errorf("확장 키 페이로드가 78바이트가 아니다: %d", len(p))
	}
	q := append([]byte(nil), p...)
	binary.BigEndian.PutUint32(q[:4], to)
	return base58CheckEncode(q), nil
}

// convertTpub은 tpub을 upub 또는 vpub 버전으로 바꾼다. 입력이 tpub이 아니면 오류다.
func convertTpub(tpub string, to uint32) (string, error) {
	p, err := base58CheckDecode(tpub)
	if err != nil {
		return "", err
	}
	if len(p) != 78 || binary.BigEndian.Uint32(p[:4]) != verTpub {
		return "", errors.New("입력이 tpub이 아니다")
	}
	return setExtKeyVersion(tpub, to)
}
