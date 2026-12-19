package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"watchdog-wallet/internal/secret"
	"watchdog-wallet/internal/store"
)

// seedBackup은 계정 하나와 키 파일을 가진 데이터 폴더를 만든다.
func seedBackup(t *testing.T) string {
	t.Helper()
	dir := dataDirEnv(t)
	seedSecrets(t, dir)
	if _, err := secret.Create(dir); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, store.DBFileName), "testnet4")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a := store.NewAccount{Network: "testnet4", Label: "시험 tpub-test-1", ScriptType: "native_segwit", Xpub: "tpub-test-1",
		MasterFingerprint: "d34db33f", AccountPath: "84h/1h/0h", DescExternal: "desc-ext#aaaaaaaa", DescInternal: "desc-int#bbbbbbbb"}
	if _, err := store.InsertAccount(context.Background(), st.DB(), a, addrs("e"), addrs("i")); err != nil {
		t.Fatal(err)
	}
	return dir
}

// checkCopyFiles는 사본을 열기 전에(열면 -wal, -shm 부산물이 생긴다) 폴더 이름 셋과 WAL 모드를 확인한다.
// SQLite 파일 머리의 18, 19번째 바이트가 2이면 WAL 모드다.
func checkCopyFiles(t *testing.T, out string) {
	t.Helper()
	ents, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	if !reflect.DeepEqual(names, []string{accountsBackupName, secret.KeyFileName, store.DBFileName}) {
		t.Fatalf("폴더 안의 이름: %v", names)
	}
	hdr, err := os.ReadFile(filepath.Join(out, store.DBFileName))
	if err != nil || len(hdr) < 20 {
		t.Fatalf("사본: %v", err)
	}
	if hdr[18] != 2 || hdr[19] != 2 {
		t.Fatalf("사본이 WAL 모드가 아니다: %d %d", hdr[18], hdr[19])
	}
}

func checkBackup(t *testing.T, dir, out string) {
	t.Helper()
	if fi, err := os.Stat(out); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("폴더: %v %v", fi, err)
	}
	for _, n := range []string{store.DBFileName, secret.KeyFileName, accountsBackupName} {
		fi, err := os.Stat(filepath.Join(out, n))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", n, fi, err)
		}
	}
	want, _ := os.ReadFile(filepath.Join(dir, secret.KeyFileName))
	if got, _ := os.ReadFile(filepath.Join(out, secret.KeyFileName)); !bytes.Equal(got, want) {
		t.Fatal("키 사본이 다르다")
	}
	raw, _ := os.ReadFile(filepath.Join(out, accountsBackupName))
	var list []map[string]string
	if err := json.Unmarshal(raw, &list); err != nil || len(list) != 1 {
		t.Fatalf("accounts.json: %v %d", err, len(list))
	}
	if len(list[0]) != 7 {
		t.Fatalf("키 수 %d", len(list[0]))
	}
	for _, k := range []string{"label", "script_type", "xpub", "master_fingerprint", "account_path", "desc_external", "desc_internal"} {
		if list[0][k] == "" {
			t.Fatalf("%s가 비었다", k)
		}
	}
	if list[0]["xpub"] != "tpub-test-1" || list[0]["desc_internal"] != "desc-int#bbbbbbbb" {
		t.Fatalf("값이 다르다: %v", list[0])
	}
	checkCopyFiles(t, out)
	st, err := store.Open(filepath.Join(out, store.DBFileName), "testnet4")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if accts, err := store.ListAccounts(context.Background(), st.DB()); err != nil || len(accts) != 1 {
		t.Fatalf("DB 사본: %v %d", err, len(accts))
	}
}

func TestBackupNewDir(t *testing.T) {
	dir := seedBackup(t)
	out := filepath.Join(t.TempDir(), "백업", "b")
	var o, e bytes.Buffer
	if code := run([]string{"backup", "-out", out}, &o, &e); code != 0 {
		t.Fatalf("code %d, stderr %q", code, e.String())
	}
	checkBackup(t, dir, out)
	for _, s := range []string{"tpub-test-1", "desc-ext", "desc-int"} {
		if strings.Contains(o.String()+e.String(), s) {
			t.Fatalf("출력에 %s가 있다", s)
		}
	}
}

func TestBackupEmptyExistingDirGetsMode700(t *testing.T) {
	dir := seedBackup(t)
	out := filepath.Join(t.TempDir(), "b")
	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(out, 0o755); err != nil {
		t.Fatal(err)
	}
	var o, e bytes.Buffer
	if code := run([]string{"backup", "-out", out}, &o, &e); code != 0 {
		t.Fatalf("code %d, stderr %q", code, e.String())
	}
	checkBackup(t, dir, out)
}

func TestBackupRefusesNonEmptyDir(t *testing.T) {
	seedBackup(t)
	out := t.TempDir()
	keep := filepath.Join(out, "x")
	if err := os.WriteFile(keep, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	var o, e bytes.Buffer
	if code := run([]string{"backup", "-out", out}, &o, &e); code != 1 {
		t.Fatalf("code %d", code)
	}
	if !strings.Contains(e.String(), "비어 있지 않다") {
		t.Fatalf("stderr %q", e.String())
	}
	if ents, _ := os.ReadDir(out); len(ents) != 1 {
		t.Fatal("폴더를 건드렸다")
	}
}

func hashFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// 서버처럼 잠금과 열린 연결을 가진 채, WAL에만 있는 계정까지 백업한다.
func TestBackupWhileLocked(t *testing.T) {
	dir := seedBackup(t)
	lock, err := acquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	live, err := store.Open(filepath.Join(dir, store.DBFileName), "testnet4")
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	b := store.NewAccount{Network: "testnet4", Label: "시험 tpub-test-2", ScriptType: "native_segwit", Xpub: "tpub-test-2",
		MasterFingerprint: "d34db33f", AccountPath: "84h/1h/1h", DescExternal: "desc-ext#cccccccc", DescInternal: "desc-int#dddddddd"}
	if _, err := store.InsertAccount(context.Background(), live.DB(), b, addrs("f"), addrs("j")); err != nil {
		t.Fatal(err)
	}
	dbFile := filepath.Join(dir, store.DBFileName)
	before := hashFile(t, dbFile)
	fiBefore, _ := os.Stat(dbFile)

	out := filepath.Join(t.TempDir(), "b")
	var o, e bytes.Buffer
	if code := run([]string{"backup", "-out", out}, &o, &e); code != 0 {
		t.Fatalf("code %d, stderr %q", code, e.String())
	}
	if hashFile(t, dbFile) != before {
		t.Fatal("원본 DB 본 파일이 바뀌었다")
	}
	if fi, _ := os.Stat(dbFile); fi.Size() != fiBefore.Size() || !fi.ModTime().Equal(fiBefore.ModTime()) {
		t.Fatal("원본 DB 본 파일의 크기나 수정 시각이 바뀌었다")
	}
	raw, _ := os.ReadFile(filepath.Join(out, accountsBackupName))
	var list []map[string]string
	if err := json.Unmarshal(raw, &list); err != nil || len(list) != 2 {
		t.Fatalf("accounts.json: %v %d", err, len(list))
	}
	checkCopyFiles(t, out)
	cp, err := store.OpenReadOnly(filepath.Join(out, store.DBFileName), "testnet4")
	if err != nil {
		t.Fatal(err)
	}
	defer cp.Close()
	if accts, err := store.ListAccounts(context.Background(), cp); err != nil || len(accts) != 2 {
		t.Fatalf("DB 사본: %v %d", err, len(accts))
	}
}

func TestBackupEmptyDBFile(t *testing.T) {
	dir := dataDirEnv(t)
	if _, err := secret.Create(dir); err != nil {
		t.Fatal(err)
	}
	dbFile := filepath.Join(dir, store.DBFileName)
	if err := os.WriteFile(dbFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "b")
	var o, e bytes.Buffer
	if code := run([]string{"backup", "-out", out}, &o, &e); code != 1 {
		t.Fatalf("code %d", code)
	}
	if !strings.Contains(e.String(), "meta 표가 없다") {
		t.Fatalf("stderr %q", e.String())
	}
	if fi, err := os.Stat(dbFile); err != nil || fi.Size() != 0 {
		t.Fatalf("DB가 바뀌었다: %v", err)
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("-out 폴더를 만들었다")
	}
}

func TestBackupWrongNetwork(t *testing.T) {
	dir := seedBackup(t)
	t.Setenv("WATCHDOG_NETWORK", "mainnet")
	out := filepath.Join(t.TempDir(), "b")
	var o, e bytes.Buffer
	if code := run([]string{"backup", "-out", out}, &o, &e); code != 1 {
		t.Fatalf("code %d, stderr %q", code, e.String())
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("-out 폴더를 만들었다")
	}
	_ = dir
}

func TestBackupNoOut(t *testing.T) {
	seedBackup(t)
	for _, args := range [][]string{{"backup"}, {"backup", "-out", ""}, {"backup", "x"}} {
		var o, e bytes.Buffer
		if code := run(args, &o, &e); code != 2 {
			t.Fatalf("%v: code %d", args, code)
		}
		if !strings.Contains(e.String(), "쓰는 법: watchdog-wallet backup -out <폴더>") {
			t.Fatalf("stderr %q", e.String())
		}
	}
}

func TestBackupNoDataDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "없음")
	t.Setenv("WATCHDOG_NETWORK", "testnet4")
	t.Setenv("WATCHDOG_DATA_DIR", dir)
	out := filepath.Join(t.TempDir(), "b")
	var o, e bytes.Buffer
	if code := run([]string{"backup", "-out", out}, &o, &e); code != 1 {
		t.Fatalf("code %d", code)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("데이터 폴더를 만들었다")
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("-out 폴더를 만들었다")
	}
}

// -out 이름이 file: 앞머리이거나 ?, #를 품어도 세 파일은 정확히 그 폴더 안에만 생긴다(PRD 6.12.2절).
func TestBackupOddOutNames(t *testing.T) {
	for _, name := range []string{"file:x", "file:x?mode=memory&cache=shared", "a?b#c", "d%41e", "f g"} {
		t.Run(name, func(t *testing.T) {
			dir := seedBackup(t)
			base := t.TempDir()
			t.Chdir(base)
			var o, e bytes.Buffer
			if code := run([]string{"backup", "-out", name}, &o, &e); code != 0 {
				t.Fatalf("code %d, stderr %q", code, e.String())
			}
			ents, _ := os.ReadDir(base)
			if len(ents) != 1 || ents[0].Name() != name {
				t.Fatalf("현재 폴더: %v", ents)
			}
			checkBackup(t, dir, filepath.Join(base, name))
		})
	}
}

func TestBackupBadSchemaVersion(t *testing.T) {
	dir := seedBackup(t)
	st, err := store.Open(filepath.Join(dir, store.DBFileName), "testnet4")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`UPDATE meta SET value='2' WHERE key='schema_version'`); err != nil {
		t.Fatal(err)
	}
	st.Close()
	out := filepath.Join(t.TempDir(), "b")
	var o, e bytes.Buffer
	if code := run([]string{"backup", "-out", out}, &o, &e); code != 1 {
		t.Fatalf("code %d, stderr %q", code, e.String())
	}
	if !strings.Contains(e.String(), `DB의 schema_version이 "2"이다. 이 판은 "1"만 안다`) {
		t.Fatalf("stderr %q", e.String())
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("-out 폴더를 만들었다")
	}
}
