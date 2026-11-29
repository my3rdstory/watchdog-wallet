package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"watchdog-wallet/internal/config"
	"watchdog-wallet/internal/secret"
	"watchdog-wallet/internal/store"
)

const accountsBackupName = "accounts.json"

// backupAccount는 accounts.json의 한 계정이다(PRD 6.12.2절).
type backupAccount struct {
	Label             string `json:"label"`
	ScriptType        string `json:"script_type"`
	Xpub              string `json:"xpub"`
	MasterFingerprint string `json:"master_fingerprint"`
	AccountPath       string `json:"account_path"`
	DescExternal      string `json:"desc_external"`
	DescInternal      string `json:"desc_internal"`
}

// backup은 backup 하위 명령이다(PRD 6.12.2절). watchdog.lock을 잡지 않으므로 서버가 돌고 있어도 된다.
// 종료 코드: 0 성공, 1 실행 실패, 2 사용법 오류. 출력과 오류 문구에 비밀값, xpub, descriptor를 넣지 않는다.
func backup(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	out := fs.String("out", "", "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *out == "" {
		fmt.Fprintln(stderr, "쓰는 법: watchdog-wallet backup -out <폴더>")
		return 2
	}
	// 상대 경로의 file: 앞머리가 SQLite URI로 풀리지 않도록 맨 앞에서 절대 경로로 바꾼다(PRD 6.12.2절).
	abs, err := filepath.Abs(*out)
	if err != nil {
		fmt.Fprintf(stderr, "-out 경로를 절대 경로로 바꾸지 못했다: %v\n", err)
		return 1
	}
	out = &abs
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if _, err := os.Stat(cfg.DataDir); err != nil {
		fmt.Fprintf(stderr, "데이터 폴더를 열지 못했다. backup은 폴더를 만들지 않는다: %v\n", err)
		return 1
	}
	if err := cfg.PrepareDataDir(); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	dbPath := filepath.Join(cfg.DataDir, store.DBFileName)
	keyPath := filepath.Join(cfg.DataDir, secret.KeyFileName)
	if _, err := os.Stat(dbPath); err != nil {
		fmt.Fprintf(stderr, "watchdog.db를 열지 못했다. backup은 DB를 만들지 않는다: %v\n", err)
		return 1
	}
	key, err := os.ReadFile(keyPath)
	if err != nil {
		fmt.Fprintf(stderr, "secret.key를 읽지 못했다: %v\n", err)
		return 1
	}

	// 6.12.2절: 원본은 읽기 전용으로만 연다. 폴더를 만들기 전에 열어 meta를 확인한다.
	ctx := context.Background()
	src, err := store.OpenReadOnly(dbPath, cfg.Network)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer src.Close()

	// 폴더 검사: 없거나 비어 있어야 한다.
	createdDir := false
	if fi, err := os.Stat(*out); err == nil {
		if !fi.IsDir() {
			fmt.Fprintln(stderr, "-out이 폴더가 아니다")
			return 1
		}
		ents, err := os.ReadDir(*out)
		if err != nil {
			fmt.Fprintf(stderr, "-out 폴더를 읽지 못했다: %v\n", err)
			return 1
		}
		if len(ents) > 0 {
			fmt.Fprintln(stderr, "-out 폴더가 비어 있지 않다. 없거나 빈 폴더를 준다")
			return 1
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(*out, 0o700); err != nil {
			fmt.Fprintf(stderr, "-out 폴더를 만들지 못했다: %v\n", err)
			return 1
		}
		createdDir = true
	} else {
		fmt.Fprintf(stderr, "-out 폴더를 열지 못했다: %v\n", err)
		return 1
	}
	var written []string
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, format+"\n", a...)
		for _, p := range written {
			os.Remove(p)
		}
		if createdDir {
			os.Remove(*out)
		}
		return 1
	}
	if err := os.Chmod(*out, 0o700); err != nil {
		return fail("-out 폴더 권한을 0700으로 바꾸지 못했다: %v", err)
	}

	dest := filepath.Join(*out, store.DBFileName)
	written = append(written, dest)
	if err := store.VacuumInto(ctx, src, dest); err != nil {
		return fail("%v", err)
	}
	// 같은 순간의 계정을 쓰도록 accounts.json은 방금 만든 사본에서 읽는다.
	// 사본은 롤백 저널 모드이므로 읽기-쓰기로 한 번 열어 WAL로 바꾼다(PRD 4.1절).
	list, err := store.PrepareBackupCopy(ctx, dest, cfg.Network)
	if err != nil {
		return fail("%v", err)
	}
	if err := os.Chmod(dest, 0o600); err != nil {
		return fail("watchdog.db 사본의 권한을 0600으로 바꾸지 못했다: %v", err)
	}

	accts := make([]backupAccount, 0, len(list))
	for _, a := range list {
		accts = append(accts, backupAccount{Label: a.Label, ScriptType: a.ScriptType, Xpub: a.Xpub,
			MasterFingerprint: a.MasterFingerprint, AccountPath: a.AccountPath,
			DescExternal: a.DescExternal, DescInternal: a.DescInternal})
	}
	js, err := json.MarshalIndent(accts, "", "  ")
	if err != nil {
		return fail("accounts.json을 만들지 못했다")
	}
	for _, f := range []struct {
		name string
		data []byte
	}{{secret.KeyFileName, key}, {accountsBackupName, append(js, '\n')}} {
		p := filepath.Join(*out, f.name)
		written = append(written, p)
		if err := writeNew(p, f.data); err != nil {
			return fail("%s를 쓰지 못했다: %v", f.name, err)
		}
	}
	fmt.Fprintf(stdout, "백업을 만들었다: %s, %s, %s (계정 %d개)\n", store.DBFileName, secret.KeyFileName, accountsBackupName, len(accts))
	return 0
}

// writeNew는 없는 파일을 0600으로 만들어 쓴다.
func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(path, 0o600)
	}
	return err
}
