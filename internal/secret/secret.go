// Package secret은 secret.key를 다루고 비밀값을 AES-256-GCM으로 암호화한다(PRD 6.2.8절).
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// KeyFileName은 데이터 폴더 안의 키 파일 이름이다.
const KeyFileName = "secret.key"

// 비밀값의 이름이다. AAD로 쓴다.
const (
	NameRPCPassword   = "rpc_password"
	NameTelegramToken = "telegram_token"
)

const (
	prefix    = "v1:"
	nonceSize = 12
	tagSize   = 16
)

// Box는 키를 쥐고 값을 암호화하고 푼다. 키를 내보내지 않는다.
type Box struct {
	aead cipher.AEAD
}

// String은 키를 찍지 않는다.
func (*Box) String() string { return "secret.Box" }

// GoString은 키를 찍지 않는다.
func (*Box) GoString() string { return "secret.Box" }

// Format은 어떤 동사로도 키를 찍지 않는다.
func (*Box) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, "secret.Box") }

func newBox(key []byte) (*Box, error) {
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	return &Box{aead: g}, nil
}

// Load는 dataDir의 secret.key를 읽는다. 없으면 os.ErrNotExist를 감싼 오류다.
func Load(dataDir string) (*Box, error) {
	path := filepath.Join(dataDir, KeyFileName)
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if m := fi.Mode().Perm(); m != 0o600 && m != 0o400 {
		return nil, fmt.Errorf("secret.key의 권한이 %04o이다. 0600이어야 한다. chmod 600 %s 를 실행한다", m, path)
	}
	data, err := io.ReadAll(io.LimitReader(f, 1024))
	if err != nil {
		return nil, fmt.Errorf("secret.key를 읽지 못했다: %w", err)
	}
	s := strings.TrimSuffix(string(data), "\n")
	key, err := hex.DecodeString(s)
	if err != nil || len(s) != 64 || s != strings.ToLower(s) {
		return nil, fmt.Errorf("secret.key의 내용이 소문자 16진수 64자 한 줄이 아니다(%s)", path)
	}
	return newBox(key)
}

// Create는 새 키를 만들어 O_EXCL, 0600으로 쓴다. 이미 있으면 덮어쓰지 않고 오류다.
func Create(dataDir string) (*Box, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("난수를 얻지 못했다: %w", err)
	}
	path := filepath.Join(dataDir, KeyFileName)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("secret.key가 이미 있다. 덮어쓰지 않는다: %s", path)
		}
		return nil, fmt.Errorf("secret.key를 만들지 못했다: %w", err)
	}
	_, werr := f.WriteString(hex.EncodeToString(key) + "\n")
	if werr == nil {
		werr = f.Sync()
	}
	cerr := f.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(path)
		if werr == nil {
			werr = cerr
		}
		return nil, fmt.Errorf("secret.key를 쓰지 못했다: %w", werr)
	}
	return newBox(key)
}

// LoadOrCreate는 키 파일을 읽고, 없으면 PRD 6.2.8절대로 처리한다.
// hasEncrypted는 DB에 암호화한 값이 있는지다.
func LoadOrCreate(dataDir string, hasEncrypted bool) (*Box, error) {
	b, err := Load(dataDir)
	if err == nil {
		return b, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if hasEncrypted {
		return nil, fmt.Errorf("secret.key가 없는데 DB에 암호화한 비밀값이 있다. 백업의 secret.key를 되살리거나 `watchdog-wallet reset-secrets`로 저장한 비밀값을 지운다(%s)", filepath.Join(dataDir, KeyFileName))
	}
	return Create(dataDir)
}

// Encrypt는 "v1:" + base64(nonce || 암호문과 태그)를 돌려준다. AAD는 name이다.
func (b *Box) Encrypt(name string, plain []byte) (string, error) {
	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("난수를 얻지 못했다: %w", err)
	}
	out := b.aead.Seal(nonce, nonce, plain, []byte(name))
	return prefix + base64.StdEncoding.EncodeToString(out), nil
}

// Decrypt는 Encrypt가 만든 값을 푼다.
func (b *Box) Decrypt(name, s string) ([]byte, error) {
	if !strings.HasPrefix(s, prefix) {
		return nil, errors.New("저장한 비밀값의 꼴이 맞지 않는다")
	}
	raw, err := base64.StdEncoding.DecodeString(s[len(prefix):])
	if err != nil || len(raw) < nonceSize+tagSize {
		return nil, errors.New("저장한 비밀값의 꼴이 맞지 않는다")
	}
	plain, err := b.aead.Open(nil, raw[:nonceSize], raw[nonceSize:], []byte(name))
	if err != nil {
		return nil, errors.New("저장한 비밀값을 풀지 못했다")
	}
	return plain, nil
}
