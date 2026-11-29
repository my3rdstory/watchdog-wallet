package auth

import (
	"errors"
	"sync"
	"time"
)

// BusyWait는 argon2id 차례를 기다리는 최대 시간이다(PRD 6.2.2절).
const BusyWait = 10 * time.Second

// ErrBusy는 차례를 BusyWait 넘게 기다렸을 때 돌려준다. 503으로 바꿔 쓴다.
var ErrBusy = errors.New("argon2id 차례를 얻지 못했다")

const (
	freeFailures = 5
	baseDelay    = time.Second
	maxDelay     = 15 * time.Minute
)

// Limiter는 인스턴스 전체의 로그인 실패를 메모리에서 센다.
type Limiter struct {
	mu    sync.Mutex
	fails int
	until time.Time
}

// NewLimiter는 빈 Limiter를 만든다.
func NewLimiter() *Limiter { return &Limiter{} }

// Check는 지금 시도해도 되는지 본다. 대기 중이면 남은 시간과 false를 돌려준다.
func (l *Limiter) Check(now time.Time) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Before(l.until) {
		return l.until.Sub(now), false
	}
	return 0, true
}

// Fail은 실패를 센다. 연속 5번째 실패부터 1초, 2초, 4초... (최대 15분) 대기를 건다.
func (l *Limiter) Fail(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.fails < 1<<20 {
		l.fails++
	}
	if l.fails < freeFailures {
		return
	}
	shift := l.fails - freeFailures
	d := maxDelay
	if shift < 20 {
		if x := baseDelay << shift; x < maxDelay {
			d = x
		}
	}
	l.until = now.Add(d)
}

// Success는 횟수와 대기를 0으로 되돌린다.
func (l *Limiter) Success() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fails = 0
	l.until = time.Time{}
}

// RetryAfterSeconds는 Retry-After에 쓸 남은 초를 올림해 돌려준다(최소 1).
func RetryAfterSeconds(wait time.Duration) int {
	s := int((wait + time.Second - 1) / time.Second)
	if s < 1 {
		s = 1
	}
	return s
}
