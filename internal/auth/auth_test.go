package auth

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"watchdog-wallet/internal/store"
)

func TestHashVerify(t *testing.T) {
	h := NewHasher()
	ctx := context.Background()
	pw := "  correct horse battery  " // 공백 포함 그대로 해시
	phc, err := h.Hash(ctx, pw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(phc, "$argon2id$v=19$m=65536,t=3,p=4$") {
		t.Fatalf("PHC 형식이 다르다: 접두어 불일치")
	}
	parts := strings.Split(phc, "$")
	if len(parts) != 6 || strings.ContainsAny(parts[4]+parts[5], "=") {
		t.Fatal("소금과 해시는 패딩 없는 base64여야 한다")
	}
	pr, err := parsePHC(phc)
	if err != nil || pr.m != 65536 || pr.t != 3 || pr.p != 4 || len(pr.salt) != 16 || len(pr.key) != 32 {
		t.Fatalf("매개변수 읽기 실패: %v", err)
	}
	ok, err := h.Verify(ctx, pw, phc)
	if err != nil || !ok {
		t.Fatalf("맞는 비밀번호: ok=%v err=%v", ok, err)
	}
	ok, err = h.Verify(ctx, strings.TrimSpace(pw), phc)
	if err != nil || ok {
		t.Fatalf("공백을 뺀 비밀번호는 틀려야 한다: ok=%v err=%v", ok, err)
	}
}

func TestParsePHCInvalid(t *testing.T) {
	bad := []string{
		"", "abc", "$argon2i$v=19$m=65536,t=3,p=4$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"$argon2id$v=18$m=65536,t=3,p=4$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"$argon2id$v=19$m=4294967295,t=3,p=4$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"$argon2id$v=19$m=65536,t=3,p=4$!!$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"$argon2id$v=19$m=65536,t=3,p=4$AAAAAAAAAAAAAAAAAAAAAA$AA",
		"$argon2id$v=19xyz$m=65536,t=3,p=4$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"$argon2id$v=19$m=65536,t=3,p=4,keyid=abc$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"$argon2id$v=19$m= 65536,t=3,p=4$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"$argon2id$v=19$m=65536,t=3,p=4$AAAAAAAAAAAAAAAAAAAAAB$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", // 소금의 끝 비트가 0이 아니다
		"$argon2id$v=19$m=65536,t=3,p=4x$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"$argon2id$v=19$m=65536,t=+3,p=4$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"$argon2id$v=19$t=3,m=65536,p=4$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"$argon2id$v=19$m=65536,t=99999,p=4$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
	}
	h := NewHasher()
	for _, s := range bad {
		if _, err := parsePHC(s); !errors.Is(err, ErrInvalidHash) {
			t.Errorf("오류여야 한다: %q", s)
		}
		if ok, err := h.Verify(context.Background(), "x", s); ok || err == nil {
			t.Errorf("Verify가 오류여야 한다: %q", s)
		}
	}
}

func TestPasswordLengthOK(t *testing.T) {
	cases := []struct {
		pw string
		ok bool
	}{
		{"  " + strings.Repeat("a", 11) + "  ", false},
		{"  " + strings.Repeat("a", 12) + "  ", true},
		{strings.Repeat("a", 128), true},
		{strings.Repeat("a", 129), false},
		{" " + strings.Repeat("a", 128) + " ", true},
		{strings.Repeat("가", 12), true}, // 바이트로는 36
		{strings.Repeat("가", 11), false},
		{strings.Repeat("가", 128), true},
		{strings.Repeat("가", 129), false},
		{strings.Repeat(" ", 20), false},
	}
	for i, c := range cases {
		if got := PasswordLengthOK(c.pw); got != c.ok {
			t.Errorf("사례 %d: got %v want %v", i, got, c.ok)
		}
	}
}

func TestHasherBusy(t *testing.T) {
	h := NewHasher()
	h.wait = 50 * time.Millisecond
	h.sem <- struct{}{} // 다른 계산이 차례를 쥐고 있다
	start := time.Now()
	if _, err := h.Hash(context.Background(), "x"); !errors.Is(err, ErrBusy) {
		t.Fatalf("ErrBusy여야 한다: %v", err)
	}
	if time.Since(start) < 40*time.Millisecond {
		t.Fatal("대기 시간을 기다리지 않았다")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h.wait = time.Minute
	if _, err := h.Verify(ctx, "x", "$argon2id$v=19$m=65536,t=3,p=4$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"); !errors.Is(err, context.Canceled) {
		t.Fatalf("취소를 받아야 한다: %v", err)
	}
	<-h.sem
}

func TestLimiter(t *testing.T) {
	l := NewLimiter()
	now := time.Unix(1_000_000, 0)
	for i := 1; i <= 4; i++ {
		l.Fail(now)
		if _, ok := l.Check(now); !ok {
			t.Fatalf("%d번째 실패 뒤에는 대기가 없어야 한다", i)
		}
	}
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}
	for i, w := range want {
		l.Fail(now)
		d, ok := l.Check(now)
		if ok || d != w {
			t.Fatalf("%d번째 실패 뒤 대기 %v, ok=%v, 기대 %v", 5+i, d, ok, w)
		}
	}
	// 시간이 지나면 풀린다.
	if _, ok := l.Check(now.Add(8 * time.Second)); !ok {
		t.Fatal("대기가 지나면 시도할 수 있어야 한다")
	}
	for i := 0; i < 40; i++ {
		l.Fail(now)
	}
	if d, _ := l.Check(now); d != 15*time.Minute {
		t.Fatalf("최대 15분이어야 한다: %v", d)
	}
	l.Success()
	if _, ok := l.Check(now); !ok {
		t.Fatal("Success 뒤에는 대기가 없어야 한다")
	}
	l.Fail(now)
	if _, ok := l.Check(now); !ok {
		t.Fatal("Success 뒤 횟수가 0이어야 한다")
	}
}

func TestRetryAfterSeconds(t *testing.T) {
	cases := map[time.Duration]int{0: 1, time.Millisecond: 1, time.Second: 1, 1001 * time.Millisecond: 2, 15 * time.Minute: 900}
	for d, w := range cases {
		if got := RetryAfterSeconds(d); got != w {
			t.Errorf("%v: got %d want %d", d, got, w)
		}
	}
}

func openDB(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "w.db"), "testnet4")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestSessions(t *testing.T) {
	st := openDB(t)
	ss := NewSessions(st.DB())
	ctx := context.Background()
	now := time.Date(2026, 11, 28, 7, 0, 0, 0, time.UTC)

	tok, err := ss.Create(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(tok) != 43 {
		t.Fatalf("토큰 길이 %d", len(tok))
	}
	var hash, created, expires string
	if err := st.DB().QueryRow(`SELECT token_hash, created_at, expires_at FROM sessions`).Scan(&hash, &created, &expires); err != nil {
		t.Fatal(err)
	}
	if hash == tok || len(hash) != 64 || hash != hashToken(tok) {
		t.Fatal("DB에는 SHA-256 16진수만 있어야 한다")
	}
	if created != "2026-11-28T07:00:00Z" || expires != "2026-12-12T07:00:00Z" {
		t.Fatalf("시각: %s %s", created, expires)
	}
	if ok, err := ss.Valid(ctx, tok, now.Add(time.Hour)); err != nil || !ok {
		t.Fatalf("유효해야 한다: %v %v", ok, err)
	}
	// 요청이 와도 만료가 늘지 않는다.
	var exp2 string
	st.DB().QueryRow(`SELECT expires_at FROM sessions`).Scan(&exp2)
	if exp2 != expires {
		t.Fatal("만료가 늘었다")
	}
	for _, bad := range []string{"", "short", strings.Repeat("!", 43), strings.Repeat("a", 44)} {
		if ok, err := ss.Valid(ctx, bad, now); ok || err != nil {
			t.Fatalf("무효여야 한다: %q", bad)
		}
	}
	// 만료
	if ok, _ := ss.Valid(ctx, tok, now.Add(SessionDuration)); ok {
		t.Fatal("만료 시각에는 무효여야 한다")
	}
	var n int
	st.DB().QueryRow(`SELECT count(*) FROM sessions`).Scan(&n)
	if n != 0 {
		t.Fatal("만료 행을 지워야 한다")
	}

	// 삭제, 모두 삭제, 만료 정리
	a, _ := ss.Create(ctx, now)
	b, _ := ss.Create(ctx, now)
	if err := ss.Delete(ctx, a); err != nil {
		t.Fatal(err)
	}
	if ok, _ := ss.Valid(ctx, a, now); ok {
		t.Fatal("지운 세션")
	}
	if ok, _ := ss.Valid(ctx, b, now); !ok {
		t.Fatal("다른 세션은 남아야 한다")
	}
	old, _ := ss.Create(ctx, now.Add(-SessionDuration))
	_ = old
	if c, err := ss.DeleteExpired(ctx, now); err != nil || c != 1 {
		t.Fatalf("만료 정리: %d %v", c, err)
	}
	if err := ss.DeleteAll(ctx); err != nil {
		t.Fatal(err)
	}
	st.DB().QueryRow(`SELECT count(*) FROM sessions`).Scan(&n)
	if n != 0 {
		t.Fatal("모두 지워야 한다")
	}
}

func TestPasswordStore(t *testing.T) {
	st := openDB(t)
	ps := NewPasswordStore(st.DB())
	ss := NewSessions(st.DB())
	ctx := context.Background()
	now := time.Date(2026, 11, 28, 7, 0, 0, 0, time.UTC)

	if _, exists, err := ps.Get(ctx); err != nil || exists {
		t.Fatalf("첫 실행이어야 한다: %v %v", exists, err)
	}
	if c, err := ps.Create(ctx, "hash1", now); err != nil || !c {
		t.Fatalf("만들기: %v %v", c, err)
	}
	if c, err := ps.Create(ctx, "hash2", now); err != nil || c {
		t.Fatalf("이미 있으면 바꾸지 않는다: %v %v", c, err)
	}
	if h, exists, _ := ps.Get(ctx); !exists || h != "hash1" {
		t.Fatal("hash1이 남아야 한다")
	}

	old, _ := ss.Create(ctx, now)
	later := now.Add(time.Hour)
	tok, err := ps.ChangeWithSession(ctx, "hash3", later)
	if err != nil {
		t.Fatal(err)
	}
	if h, _, _ := ps.Get(ctx); h != "hash3" {
		t.Fatal("바뀌어야 한다")
	}
	if ok, _ := ss.Valid(ctx, old, later); ok {
		t.Fatal("옛 세션은 끊겨야 한다")
	}
	if ok, _ := ss.Valid(ctx, tok, later); !ok {
		t.Fatal("새 세션은 유효해야 한다")
	}
	var c, u string
	st.DB().QueryRow(`SELECT created_at, updated_at FROM auth_password`).Scan(&c, &u)
	if c != "2026-11-28T07:00:00Z" || u != "2026-11-28T08:00:00Z" {
		t.Fatalf("시각: %s %s", c, u)
	}
}

func TestCookieName(t *testing.T) {
	if CookieName("testnet4") != "watchdog_session_testnet4" {
		t.Fatal("쿠키 이름")
	}
}

func TestHasherSharedSemaphore(t *testing.T) {
	a, b := NewHasher(), NewHasher()
	a.sem <- struct{}{}
	defer func() { <-a.sem }()
	b.wait = 20 * time.Millisecond
	if _, err := b.Hash(context.Background(), "x"); !errors.Is(err, ErrBusy) {
		t.Fatalf("다른 Hasher도 같은 차례를 써야 한다: %v", err)
	}
}

func TestLoginFlow(t *testing.T) {
	h := NewHasher()
	clock := time.Unix(1000, 0)
	h.now = func() time.Time { return clock }
	phc, err := h.Hash(context.Background(), "correct-horse-battery")
	if err != nil {
		t.Fatal(err)
	}
	l := NewLimiter()
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		r, err := h.Login(ctx, l, "wrong-password-xyz", phc)
		if err != nil || r.OK || r.Wait != 0 {
			t.Fatalf("실패 %d: %+v %v", i, r, err)
		}
	}
	// 5번째 실패 직후 대기, 기준 시각은 해시가 끝난 시각
	if d, ok := l.Check(clock); ok || d != time.Second {
		t.Fatalf("대기 %v %v", d, ok)
	}
	r, _ := h.Login(ctx, l, "correct-horse-battery", phc)
	if r.OK || r.Wait != time.Second {
		t.Fatalf("대기 중인데 해시했다: %+v", r)
	}
	clock = clock.Add(1500 * time.Millisecond)
	if _, ok := l.Check(clock); !ok {
		t.Fatal("1.5초 뒤에는 허용해야 한다")
	}
	r, err = h.Login(ctx, l, "correct-horse-battery", phc)
	if err != nil || !r.OK {
		t.Fatalf("성공해야 한다: %+v %v", r, err)
	}
	if _, ok := l.Check(clock); !ok {
		t.Fatal("성공하면 횟수가 0이어야 한다")
	}
	// 128자 초과는 해시하지 않고 실패로 센다
	h.sem <- struct{}{}
	r, err = h.Login(ctx, l, strings.Repeat("a", 129), phc)
	<-h.sem
	if err != nil || r.OK {
		t.Fatalf("129자: %+v %v", r, err)
	}
}

func TestLoginRechecksAfterTurn(t *testing.T) {
	h := NewHasher()
	phc, _ := h.Hash(context.Background(), "correct-horse-battery")
	l := NewLimiter()
	h.sem <- struct{}{} // 다른 계산이 차례를 쥐고 있다
	done := make(chan LoginResult, 1)
	go func() {
		r, _ := h.Login(context.Background(), l, "correct-horse-battery", phc)
		done <- r
	}()
	time.Sleep(50 * time.Millisecond) // Login이 Check를 통과해 줄을 선다
	for i := 0; i < 5; i++ {
		l.Fail(time.Now())
	}
	<-h.sem
	r := <-done
	if r.OK || r.Wait <= 0 {
		t.Fatalf("차례를 얻은 뒤 대기를 다시 봐야 한다: %+v", r)
	}
}
