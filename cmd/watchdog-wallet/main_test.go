package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	for _, name := range []string{"nope", "backup", "reset-secrets"} {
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
