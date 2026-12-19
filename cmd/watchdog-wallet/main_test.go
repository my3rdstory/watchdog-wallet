package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"watchdog-wallet/internal/secret"
	"watchdog-wallet/internal/store"
	"watchdog-wallet/internal/syncer"
)

func TestVersion(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"version"}, &out, &errb); code != 0 {
		t.Fatalf("code %d", code)
	}
	if out.String() != version+"\n" {
		t.Fatalf("out %q", out.String())
	}
}

func TestUnknownCommand(t *testing.T) {
	for _, name := range []string{"nope", "restore"} {
		var out, errb bytes.Buffer
		if code := run([]string{name}, &out, &errb); code != 2 {
			t.Fatalf("%s: code %d", name, code)
		}
		if !strings.Contains(errb.String(), "알 수 없는 하위 명령이다: "+name) {
			t.Fatalf("%s: stderr %q", name, errb.String())
		}
	}
}

func TestLock(t *testing.T) {
	dir := t.TempDir()
	a, err := acquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := acquireLock(dir)
	if !errors.Is(err, errLocked) {
		t.Fatalf("두 번째 잠금: %v", err)
	}
	if b != nil {
		b.Close()
	}
	a.Close()
	c, err := acquireLock(dir)
	if err != nil {
		t.Fatalf("해제 뒤: %v", err)
	}
	c.Close()
}

func TestLockFileMode(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, lockFileName)
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := acquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if m := fi.Mode().Perm(); m != 0o600 {
		t.Fatalf("권한 %o", m)
	}
}

func seedSecrets(t *testing.T, dir string) {
	t.Helper()
	st, err := store.Open(filepath.Join(dir, store.DBFileName), "testnet4")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if err := store.SaveRPCSettings(ctx, st.DB(), store.RPCSettings{Host: "127.0.0.1", Port: 18443, AuthMode: "userpass", Username: "u", PasswordEnc: "v1:pw"}); err != nil {
		t.Fatal(err)
	}
}

func dataDirEnv(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WATCHDOG_NETWORK", "testnet4")
	t.Setenv("WATCHDOG_DATA_DIR", dir)
	return dir
}

func TestResetSecrets(t *testing.T) {
	dir := dataDirEnv(t)
	seedSecrets(t, dir)
	if _, err := secret.Create(dir); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, secret.KeyFileName)
	oldKey, _ := os.ReadFile(keyPath)

	var out, errb bytes.Buffer
	if code := run([]string{"reset-secrets"}, &out, &errb); code != 0 {
		t.Fatalf("code %d, stderr %q", code, errb.String())
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != 3 || lines[0] != "저장한 RPC 비밀번호를 지웠다" ||
		!strings.HasPrefix(lines[1], "기존 secret.key를 secret.key.old-") || !strings.HasSuffix(lines[1], " 로 옮겼다") ||
		lines[2] != "새 secret.key를 만들었다" {
		t.Fatalf("stdout %q", out.String())
	}
	st, err := store.Open(filepath.Join(dir, store.DBFileName), "testnet4")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if has, err := store.HasEncryptedSecrets(context.Background(), st.DB()); err != nil || has {
		t.Fatalf("has=%v err=%v", has, err)
	}
	olds, _ := filepath.Glob(keyPath + ".old-*")
	if len(olds) != 1 || strings.Contains(filepath.Base(olds[0]), ":") {
		t.Fatalf("old 파일: %v", olds)
	}
	if b, _ := os.ReadFile(olds[0]); !bytes.Equal(b, oldKey) {
		t.Fatal("old 내용이 다르다")
	}
	newKey, _ := os.ReadFile(keyPath)
	if len(newKey) != 65 || bytes.Equal(newKey, oldKey) {
		t.Fatal("새 키가 아니다")
	}
	if fi, _ := os.Stat(keyPath); fi.Mode().Perm() != 0o600 {
		t.Fatalf("권한 %o", fi.Mode().Perm())
	}
	if strings.Contains(out.String(), strings.TrimSpace(string(newKey))) || strings.Contains(out.String(), strings.TrimSpace(string(oldKey))) {
		t.Fatal("출력에 키가 있다")
	}
}

func TestResetSecretsNoDBNoKey(t *testing.T) {
	dir := dataDirEnv(t)
	var out, errb bytes.Buffer
	if code := run([]string{"reset-secrets"}, &out, &errb); code != 0 {
		t.Fatalf("code %d, stderr %q", code, errb.String())
	}
	if !strings.Contains(out.String(), "watchdog.db가 없어 DB 단계는 건너뛴다") ||
		!strings.Contains(out.String(), "새 secret.key를 만들었다") || strings.Contains(out.String(), "옮겼다") {
		t.Fatalf("stdout %q", out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, store.DBFileName)); err == nil {
		t.Fatal("DB를 만들었다")
	}
	if _, err := os.Stat(filepath.Join(dir, secret.KeyFileName)); err != nil {
		t.Fatal("새 키가 없다")
	}
}

func TestResetSecretsNoDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "없음")
	t.Setenv("WATCHDOG_NETWORK", "testnet4")
	t.Setenv("WATCHDOG_DATA_DIR", dir)
	var out, errb bytes.Buffer
	if code := run([]string{"reset-secrets"}, &out, &errb); code != 1 {
		t.Fatalf("code %d", code)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("폴더를 만들었다")
	}
}

func TestResetSecretsLocked(t *testing.T) {
	dir := dataDirEnv(t)
	seedSecrets(t, dir)
	lock, err := acquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	var out, errb bytes.Buffer
	if code := run([]string{"reset-secrets"}, &out, &errb); code != 1 {
		t.Fatalf("code %d", code)
	}
	if !strings.Contains(errb.String(), "같은 데이터 폴더로 다른 프로세스가 돌고 있다. 서버가 돌고 있으면 먼저 멈춘다") {
		t.Fatalf("stderr %q", errb.String())
	}
	st, err := store.Open(filepath.Join(dir, store.DBFileName), "testnet4")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if has, _ := store.HasEncryptedSecrets(context.Background(), st.DB()); !has {
		t.Fatal("거부했는데 값이 지워졌다")
	}
}

func TestServeRefusesMissingKey(t *testing.T) {
	dir := dataDirEnv(t)
	seedSecrets(t, dir)
	var errb bytes.Buffer
	if code := serve(&errb); code != 1 {
		t.Fatalf("code %d", code)
	}
	if !strings.Contains(errb.String(), "reset-secrets") {
		t.Fatalf("stderr %q", errb.String())
	}
	if _, err := os.Stat(filepath.Join(dir, secret.KeyFileName)); err == nil {
		t.Fatal("키를 만들었다")
	}
}

type recordRequester struct {
	t      *testing.T
	db     *sql.DB
	ids    []int64
	trigs  []string
	reject map[int64]bool
}

func (r *recordRequester) Request(id int64, trigger string) syncer.RequestResult {
	var open int
	if err := r.db.QueryRow(`SELECT count(*) FROM sync_runs WHERE finished_at IS NULL`).Scan(&open); err != nil {
		r.t.Fatal(err)
	}
	if open != 0 {
		r.t.Errorf("요청 전에 끝나지 않은 실행 행이 %d개 남았다", open)
	}
	r.ids = append(r.ids, id)
	r.trigs = append(r.trigs, trigger)
	if r.reject[id] {
		return syncer.Rejected
	}
	return syncer.Queued
}

// 시작할 때 이어받기(PRD 6.5.12절): 끝나지 않은 실행을 interrupted로 고친 뒤,
// 지우는 중이 아닌 모든 계정을 ID 오름차순으로 trigger startup으로 요청한다.
func TestRecoverThenRequestStartup(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), store.DBFileName), "testnet4")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var ids []int64
	for i, x := range []string{"tpub-a", "tpub-b", "tpub-c"} {
		pre := string(rune('a' + i))
		id, err := store.InsertAccount(ctx, st.DB(), store.NewAccount{Network: "testnet4", Label: "계정 " + pre, ScriptType: "native_segwit",
			Xpub: x, MasterFingerprint: "d34db33f", AccountPath: "84h/1h/0h", DescExternal: "desc-ext#aaaaaaaa", DescInternal: "desc-int#bbbbbbbb"},
			addrs(pre+"e"), addrs(pre+"i"))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	for _, id := range ids {
		if _, err := store.CreateRun(ctx, st.DB(), id, "manual", 0, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.MarkDeleting(ctx, st.DB(), ids[1]); err != nil { // 지우는 중인 계정은 요청하지 않는다
		t.Fatal(err)
	}
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	if err := recoverRuns(ctx, st.DB(), log); err != nil {
		t.Fatal(err)
	}
	rq := &recordRequester{t: t, db: st.DB()}
	if n, err := requestStartup(ctx, st.DB(), rq, log); err != nil || n != 2 {
		t.Fatalf("요청 수 %d, %v", n, err)
	}
	if !reflect.DeepEqual(rq.ids, []int64{ids[0], ids[2]}) || !reflect.DeepEqual(rq.trigs, []string{"startup", "startup"}) {
		t.Fatalf("요청 %v %v", rq.ids, rq.trigs)
	}
	var n int
	if err := st.DB().QueryRow(`SELECT count(*) FROM sync_runs WHERE result = 'interrupted'`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("interrupted %d %v", n, err)
	}
	for _, want := range []string{"interrupted=3", "accounts=2"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("로그에 %q가 없다: %s", want, logs.String())
		}
	}
}

func addrs(prefix string) []string {
	out := make([]string, store.FirstAddressCount)
	for i := range out {
		out[i] = prefix + "-" + string(rune('0'+i))
	}
	return out
}
