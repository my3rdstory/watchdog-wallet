package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"watchdog-wallet/internal/secret"
	"watchdog-wallet/internal/store"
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
	for _, name := range []string{"nope", "backup"} {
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
	st, err := store.Open(filepath.Join(dir, store.DBFileName), "regtest")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if err := store.SaveRPCSettings(ctx, st.DB(), store.RPCSettings{Host: "127.0.0.1", Port: 18443, AuthMode: "userpass", Username: "u", PasswordEnc: "v1:pw"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`INSERT INTO notify_settings(id, enabled, bot_token_enc, chat_id, updated_at) VALUES(1, 1, 'v1:tok', '1', 'x')`); err != nil {
		t.Fatal(err)
	}
}

func dataDirEnv(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WATCHDOG_NETWORK", "regtest")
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
	st, err := store.Open(filepath.Join(dir, store.DBFileName), "regtest")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if has, err := store.HasEncryptedSecrets(context.Background(), st.DB()); err != nil || has {
		t.Fatalf("has=%v err=%v", has, err)
	}
	var en int
	if err := st.DB().QueryRow(`SELECT enabled FROM notify_settings`).Scan(&en); err != nil || en != 0 {
		t.Fatalf("enabled=%d err=%v", en, err)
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
	if _, err := os.Stat(filepath.Join(dir, store.DBFileName)); err == nil {
		t.Fatal("DB를 만들었다")
	}
	if _, err := os.Stat(filepath.Join(dir, secret.KeyFileName)); err != nil {
		t.Fatal("새 키가 없다")
	}
}

func TestResetSecretsNoDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "없음")
	t.Setenv("WATCHDOG_NETWORK", "regtest")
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
	if !strings.Contains(errb.String(), "같은 데이터 폴더로 다른 프로세스가 돌고 있다") {
		t.Fatalf("stderr %q", errb.String())
	}
	st, err := store.Open(filepath.Join(dir, store.DBFileName), "regtest")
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
