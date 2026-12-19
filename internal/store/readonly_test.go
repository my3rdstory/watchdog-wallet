package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenReadOnlyVacuumInto(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir, "testnet4")
	defer s.Close()
	ctx := context.Background()
	if _, err := InsertAccount(ctx, s.DB(), newAcct("tpub-test-1", "native_segwit"), addrs("e", 10), addrs("i", 10)); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(filepath.Join(dir, DBFileName), "testnet4")
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if _, err := ro.Exec(`DELETE FROM accounts`); err == nil {
		t.Fatal("읽기 전용 연결에서 쓰기가 됐다")
	}
	dest := filepath.Join(t.TempDir(), "copy.db")
	if err := VacuumInto(ctx, ro, dest); err != nil {
		t.Fatal(err)
	}
	cp, err := OpenReadOnly(dest, "testnet4")
	if err != nil {
		t.Fatal(err)
	}
	defer cp.Close()
	if l, err := ListAccounts(ctx, cp); err != nil || len(l) != 1 {
		t.Fatalf("%v %d", err, len(l))
	}
}

func TestOpenReadOnlyRejects(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, DBFileName)
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if db, err := OpenReadOnly(p, "testnet4"); err == nil {
		db.Close()
		t.Fatal("빈 파일을 받았다")
	}
	if fi, _ := os.Stat(p); fi.Size() != 0 {
		t.Fatal("파일이 바뀌었다")
	}
	if db, err := OpenReadOnly(filepath.Join(dir, "없음.db"), "testnet4"); err == nil {
		db.Close()
		t.Fatal("없는 파일을 받았다")
	}
	if _, err := os.Stat(filepath.Join(dir, "없음.db")); err == nil {
		t.Fatal("파일을 만들었다")
	}
	s := open(t, t.TempDir(), "testnet4")
	s.Close()
	q := filepath.Join(filepath.Dir(s.path), DBFileName)
	if db, err := OpenReadOnly(q, "mainnet"); err == nil {
		db.Close()
		t.Fatal("다른 네트워크를 받았다")
	}
}

func TestPrepareBackupCopyWAL(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir, "testnet4")
	defer s.Close()
	ctx := context.Background()
	if _, err := InsertAccount(ctx, s.DB(), newAcct("tpub-test-1", "native_segwit"), addrs("e", 10), addrs("i", 10)); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(filepath.Join(dir, DBFileName), "testnet4")
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	out := t.TempDir()
	dest := filepath.Join(out, "copy.db")
	if err := VacuumInto(ctx, ro, dest); err != nil {
		t.Fatal(err)
	}
	cp, err := OpenReadOnly(dest, "testnet4")
	if err != nil {
		t.Fatal(err)
	}
	var mode string
	cp.QueryRow(`PRAGMA journal_mode`).Scan(&mode)
	cp.Close()
	t.Logf("VACUUM INTO 사본의 journal_mode: %s", mode)
	if mode != "delete" {
		t.Skipf("사본이 이미 %s다", mode)
	}
	os.Remove(dest + "-wal")
	os.Remove(dest + "-shm")
	list, err := PrepareBackupCopy(ctx, dest, "testnet4")
	if err != nil || len(list) != 1 {
		t.Fatalf("%v %d", err, len(list))
	}
	ents, _ := os.ReadDir(out)
	if len(ents) != 1 {
		t.Fatalf("부산물이 남았다: %v", ents)
	}
	hdr, _ := os.ReadFile(dest)
	if hdr[18] != 2 || hdr[19] != 2 {
		t.Fatal("WAL이 아니다")
	}
}

func TestOpenReadOnlyBadSchemaVersion(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir, "testnet4")
	if _, err := s.DB().Exec(`UPDATE meta SET value='2' WHERE key='schema_version'`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	want := `DB의 schema_version이 "2"이다. 이 판은 "1"만 안다`
	db, err := OpenReadOnly(filepath.Join(dir, DBFileName), "testnet4")
	if err == nil {
		db.Close()
		t.Fatal("schema_version 2를 받았다")
	}
	if err.Error() != want {
		t.Fatalf("err = %q", err)
	}
}
