package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func open(t *testing.T, dir, network string) *Store {
	t.Helper()
	s, err := Open(filepath.Join(dir, DBFileName), network)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s
}

func TestNewDB(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir, "regtest")
	defer s.Close()
	db := s.DB()

	meta := map[string]string{}
	rows, err := db.Query(`SELECT key, value FROM meta`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var k, v string
		rows.Scan(&k, &v)
		meta[k] = v
	}
	rows.Close()
	if len(meta) != 3 || meta["schema_version"] != "1" || meta["network"] != "regtest" {
		t.Fatalf("meta = %v", meta)
	}
	if !strings.HasSuffix(meta["created_at"], "Z") || len(meta["created_at"]) != len("2026-11-28T07:00:00Z") {
		t.Fatalf("created_at = %q", meta["created_at"])
	}
	if s.SchemaVersion() != "1" {
		t.Fatalf("SchemaVersion = %q", s.SchemaVersion())
	}

	var jm string
	db.QueryRow(`PRAGMA journal_mode`).Scan(&jm)
	if jm != "wal" {
		t.Errorf("journal_mode = %q", jm)
	}
	var fk, bt int
	db.QueryRow(`PRAGMA foreign_keys`).Scan(&fk)
	db.QueryRow(`PRAGMA busy_timeout`).Scan(&bt)
	if fk != 1 || bt != 5000 {
		t.Errorf("foreign_keys=%d busy_timeout=%d", fk, bt)
	}

	for _, name := range []string{"meta", "auth_password", "sessions", "rpc_settings", "tor_settings",
		"notify_settings", "notify_log", "accounts", "addresses", "utxos", "spends", "transactions",
		"sync_state", "sync_anchors", "sync_runs", "drafts", "draft_inputs", "draft_outputs"} {
		var n int
		db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n)
		if n != 1 {
			t.Errorf("표 %s 없음", name)
		}
	}
}

func TestReopenAndNetworkMismatch(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir, "testnet4")
	s.Close()
	s = open(t, dir, "testnet4")
	if s.SchemaVersion() != "1" {
		t.Errorf("SchemaVersion = %q", s.SchemaVersion())
	}
	var fk int
	s.DB().QueryRow(`PRAGMA foreign_keys`).Scan(&fk)
	if fk != 1 {
		t.Errorf("foreign_keys = %d", fk)
	}
	s.Close()

	_, err := Open(filepath.Join(dir, DBFileName), "mainnet")
	if err == nil || !strings.Contains(err.Error(), "testnet4") || !strings.Contains(err.Error(), "mainnet") {
		t.Fatalf("err = %v", err)
	}
}

func TestBadSchemaVersion(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir, "regtest")
	s.DB().Exec(`UPDATE meta SET value='2' WHERE key='schema_version'`)
	s.Close()
	_, err := Open(filepath.Join(dir, DBFileName), "regtest")
	if err == nil {
		t.Fatal("schema_version 2를 받았다")
	}
	if want := `DB의 schema_version이 "2"이다. 이 판은 "1"만 안다`; err.Error() != want {
		t.Fatalf("err = %q", err)
	}
}

func TestFilePerms(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir, "regtest")
	defer s.Close()
	if _, err := s.DB().Exec(`INSERT INTO sessions VALUES('a','b','c')`); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		p := filepath.Join(dir, DBFileName) + suffix
		fi, err := os.Stat(p)
		if err != nil {
			if suffix == "" {
				t.Fatal(err)
			}
			t.Logf("%s 없음", p)
			continue
		}
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("%s 권한 %v", p, fi.Mode().Perm())
		}
	}
}

func TestOddPaths(t *testing.T) {
	for _, name := range []string{"a?b", "c#d", "100%25", "sp ace"} {
		dir := filepath.Join(t.TempDir(), name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		s := open(t, dir, "regtest")
		var fk, bt int
		s.DB().QueryRow(`PRAGMA foreign_keys`).Scan(&fk)
		s.DB().QueryRow(`PRAGMA busy_timeout`).Scan(&bt)
		if fk != 1 || bt != 5000 {
			t.Errorf("%s: foreign_keys=%d busy_timeout=%d", name, fk, bt)
		}
		fi, err := os.Stat(filepath.Join(dir, DBFileName))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", name, fi, err)
		}
		s.Close()
		ents, _ := os.ReadDir(filepath.Dir(dir))
		if len(ents) != 1 {
			t.Errorf("%s: 부모 폴더에 다른 파일이 생겼다: %v", name, ents)
		}
	}
}

func TestRelativePath(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	s, err := Open("rel.db", "regtest")
	if err != nil {
		t.Fatal(err)
	}
	var fk int
	s.DB().QueryRow(`PRAGMA foreign_keys`).Scan(&fk)
	s.Close()
	fi, err := os.Stat(filepath.Join(root, "rel.db"))
	if fk != 1 || err != nil || fi.Mode().Perm() != 0o600 || fi.Size() == 0 {
		t.Fatalf("fk=%d %v %v", fk, fi, err)
	}
}
