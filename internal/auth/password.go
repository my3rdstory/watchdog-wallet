// Package auth는 비밀번호 해시, 로그인 실패 제한, 세션 저장을 맡는다(PRD 6.2절).
// HTTP는 다루지 않는다. 비밀번호, 토큰, 해시는 로그나 오류 문구에 넣지 않는다(PRD 6.2.9절).
package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// argon2id 매개변수(PRD 6.2.1절).
const (
	argonMemory  uint32 = 65536
	argonTime    uint32 = 3
	argonThreads uint8  = 4
	saltLen             = 16
	hashLen      uint32 = 32

	// 검증할 때 저장된 문자열에서 읽은 매개변수의 상한.
	maxMemory  uint32 = 262144
	maxTime    uint32 = 10
	maxThreads uint8  = 16
	maxSaltLen        = 64
	maxHashLen        = 64
	minHashLen        = 16

	// MinPasswordLen과 MaxPasswordLen은 앞뒤 공백을 뺀 글자 수 범위다.
	MinPasswordLen = 12
	MaxPasswordLen = 128
)

// ErrInvalidHash는 저장된 해시 문자열의 형식이 틀렸을 때 돌려준다.
var ErrInvalidHash = errors.New("저장된 비밀번호 해시의 형식이 맞지 않는다")

// PasswordLengthOK는 앞뒤 공백을 뺀 글자(rune) 수가 12 이상 128 이하인지 본다.
func PasswordLengthOK(password string) bool {
	n := utf8.RuneCountInString(strings.TrimSpace(password))
	return n >= MinPasswordLen && n <= MaxPasswordLen
}

var b64 = base64.RawStdEncoding.Strict()

// Hasher는 argon2id 계산을 프로세스 전체에서 한 번에 하나만 돌리는 차례다.
type Hasher struct {
	sem  chan struct{}
	wait time.Duration
	now  func() time.Time
}

// hashSem은 프로세스 전체에서 argon2id 계산을 하나로 묶는 차례다.
// 모든 Hasher가 이 하나를 나눠 쓴다(PRD 6.2.2절).
var hashSem = make(chan struct{}, 1)

// NewHasher는 대기 시간 10초의 Hasher를 만든다. 몇 개를 만들어도 차례는 프로세스에 하나다.
func NewHasher() *Hasher {
	return &Hasher{sem: hashSem, wait: BusyWait, now: time.Now}
}

// LoginResult는 Login의 결과다. Wait가 0보다 크면 대기 중이라 해시하지 않았다는 뜻이다.
type LoginResult struct {
	OK   bool
	Wait time.Duration
}

// Login은 로그인 검증을 한 덩어리로 한다. 차례를 얻은 뒤에 실패 제한을 다시 확인해,
// 동시에 몰린 요청이 대기를 피해 가지 못하게 한다. 대기 중이면 해시하지 않는다.
// 128자(rune)를 넘는 입력은 해시하지 않고 실패로 센다. 실패는 해시가 끝난 시각부터 센다.
func (h *Hasher) Login(ctx context.Context, l *Limiter, password, phc string) (LoginResult, error) {
	pr, err := parsePHC(phc)
	if err != nil {
		return LoginResult{}, err
	}
	if wait, ok := l.Check(h.now()); !ok {
		return LoginResult{Wait: wait}, nil
	}
	if utf8.RuneCountInString(password) > MaxPasswordLen {
		l.Fail(h.now())
		return LoginResult{}, nil
	}
	if err := h.acquire(ctx); err != nil {
		return LoginResult{}, err
	}
	defer h.release()
	if wait, ok := l.Check(h.now()); !ok {
		return LoginResult{Wait: wait}, nil
	}
	key := argon2.IDKey([]byte(password), pr.salt, pr.t, pr.m, pr.p, uint32(len(pr.key)))
	if subtle.ConstantTimeCompare(key, pr.key) == 1 {
		l.Success()
		return LoginResult{OK: true}, nil
	}
	l.Fail(h.now())
	return LoginResult{}, nil
}

func (h *Hasher) acquire(ctx context.Context) error {
	// 차례가 비어 있으면 바로 얻는다.
	select {
	case h.sem <- struct{}{}:
		return nil
	default:
	}
	t := time.NewTimer(h.wait)
	defer t.Stop()
	select {
	case h.sem <- struct{}{}:
		return nil
	case <-t.C:
		return ErrBusy
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *Hasher) release() { <-h.sem }

// Hash는 비밀번호를 입력 그대로 해시해 PHC 문자열로 돌려준다.
func (h *Hasher) Hash(ctx context.Context, password string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("무작위 소금을 만들지 못했다: %w", err)
	}
	if err := h.acquire(ctx); err != nil {
		return "", err
	}
	defer h.release()
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, hashLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

type phcParams struct {
	m, t uint32
	p    uint8
	salt []byte
	key  []byte
}

// strictUint는 full이 prefix 다음에 공백, 부호, 앞의 0 없이 숫자만 있는 꼴인지 보고 값을 읽는다.
func strictUint(num, full, prefix string, bits int) (uint64, bool) {
	if !strings.HasPrefix(full, prefix) {
		return 0, false
	}
	n, err := strconv.ParseUint(num, 10, bits)
	if err != nil || strconv.FormatUint(n, 10) != num {
		return 0, false
	}
	return n, true
}

func parsePHC(s string) (phcParams, error) {
	var r phcParams
	parts := strings.Split(s, "$")
	// "", "argon2id", "v=19", "m=..,t=..,p=..", salt, hash
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return r, ErrInvalidHash
	}
	if v, ok := strictUint(strings.TrimPrefix(parts[2], "v="), parts[2], "v=", 32); !ok || v != argon2.Version {
		return r, ErrInvalidHash
	}
	kv := strings.Split(parts[3], ",")
	if len(kv) != 3 {
		return r, ErrInvalidHash
	}
	m, ok1 := strictUint(strings.TrimPrefix(kv[0], "m="), kv[0], "m=", 32)
	t, ok2 := strictUint(strings.TrimPrefix(kv[1], "t="), kv[1], "t=", 32)
	p, ok3 := strictUint(strings.TrimPrefix(kv[2], "p="), kv[2], "p=", 32)
	if !ok1 || !ok2 || !ok3 {
		return r, ErrInvalidHash
	}
	r.m, r.t = uint32(m), uint32(t)
	if r.m < 8 || r.m > maxMemory || r.t < 1 || r.t > maxTime || p < 1 || p > uint64(maxThreads) {
		return r, ErrInvalidHash
	}
	r.p = uint8(p)
	var err error
	if r.salt, err = b64.DecodeString(parts[4]); err != nil || len(r.salt) < 8 || len(r.salt) > maxSaltLen {
		return r, ErrInvalidHash
	}
	if r.key, err = b64.DecodeString(parts[5]); err != nil || len(r.key) < minHashLen || len(r.key) > maxHashLen {
		return r, ErrInvalidHash
	}
	return r, nil
}

// Verify는 비밀번호가 PHC 문자열과 맞는지 본다. 저장된 문자열의 매개변수를 쓴다.
// 형식이 틀리면 계산하지 않고 ErrInvalidHash를 돌려준다.
func (h *Hasher) Verify(ctx context.Context, password, phc string) (bool, error) {
	pr, err := parsePHC(phc)
	if err != nil {
		return false, err
	}
	if err := h.acquire(ctx); err != nil {
		return false, err
	}
	defer h.release()
	key := argon2.IDKey([]byte(password), pr.salt, pr.t, pr.m, pr.p, uint32(len(pr.key)))
	return subtle.ConstantTimeCompare(key, pr.key) == 1, nil
}
