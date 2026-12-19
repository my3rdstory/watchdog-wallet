package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
)

// DeviceMaxAgeSecs는 기기 쿠키의 수명이다(400일, 브라우저가 받는 상한, PRD 6.2.2절).
const DeviceMaxAgeSecs = 400 * 24 * 60 * 60

const deviceNonceLen = 16

// DeviceCookieName은 네트워크별 기기 쿠키 이름이다. 로그인에 성공한 브라우저가 받는다.
func DeviceCookieName(network string) string { return "watchdog_device_" + network }

// deviceMAC은 저장한 비밀번호 해시(PHC 문자열)를 키로 쓴 HMAC이다. 비밀번호를 바꾸면
// 키가 바뀌어 예전 기기 쿠키가 모두 무효가 된다. 서버에 따로 저장하는 값은 없다.
func deviceMAC(phc, network string, nonce []byte) []byte {
	m := hmac.New(sha256.New, []byte(phc))
	m.Write([]byte("watchdog-device|" + network + "|"))
	m.Write(nonce)
	return m.Sum(nil)
}

// NewDeviceToken은 기기 쿠키 값을 만든다: base64url(난수 16바이트) "." base64url(HMAC).
func NewDeviceToken(phc, network string) (string, error) {
	nonce := make([]byte, deviceNonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(nonce) + "." + enc.EncodeToString(deviceMAC(phc, network, nonce)), nil
}

// DeviceTokenValid는 기기 쿠키 값이 지금 비밀번호 해시로 만든 값인지 본다.
func DeviceTokenValid(token, phc, network string) bool {
	if token == "" || phc == "" || len(token) > 128 {
		return false
	}
	a, b, ok := strings.Cut(token, ".")
	if !ok {
		return false
	}
	enc := base64.RawURLEncoding
	nonce, err := enc.DecodeString(a)
	if err != nil || len(nonce) != deviceNonceLen {
		return false
	}
	mac, err := enc.DecodeString(b)
	if err != nil {
		return false
	}
	return hmac.Equal(mac, deviceMAC(phc, network, nonce))
}
