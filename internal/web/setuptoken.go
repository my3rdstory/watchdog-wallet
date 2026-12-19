package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"watchdog-wallet/internal/auth"
)

// SetupTokenFileName은 첫 실행 토큰 파일의 이름이다(데이터 폴더 안, 0600, PRD 6.2.1절).
const SetupTokenFileName = "setup-token"

const (
	msgSetupToken   = "첫 실행 토큰이 맞지 않다. 서버의 데이터 폴더에 있는 setup-token 파일의 값을 그대로 넣는다."
	msgSetupNoToken = "첫 실행 토큰 파일이 없다. 앱을 다시 시작하면 데이터 폴더에 새로 만든다."
)

// PrepareSetupToken은 앱을 시작할 때 부른다. 비밀번호가 아직 없으면 데이터 폴더에 첫 실행 토큰
// 파일을 만들고(이미 있으면 그대로 둔다) 그 경로를 돌려준다. 비밀번호가 있으면 남은 파일을 지우고 ""를 돌려준다.
// 토큰 값은 로그와 화면에 내지 않는다. 사람이 서버의 터미널에서 파일을 읽어 /setup 화면에 넣는다.
func PrepareSetupToken(ctx context.Context, db *sql.DB, dataDir string) (string, error) {
	path := filepath.Join(dataDir, SetupTokenFileName)
	_, exists, err := auth.NewPasswordStore(db).Get(ctx)
	if err != nil {
		return "", err
	}
	if exists {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		return "", nil
	}
	if b, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(b)) != "" {
		return path, nil
	}
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dataDir, ".setup-token-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return "", err
	}
	if _, err := tmp.WriteString(hex.EncodeToString(raw) + "\n"); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}

// checkSetupToken은 POST /setup의 setup_token이 파일의 값과 같은지 본다. 맞지 않으면 문구를 돌려준다.
// Options.SetupTokenFile이 비어 있으면(단위 테스트) 토큰을 보지 않는다.
func (s *server) checkSetupToken(given string) (msg string, ok bool) {
	if s.opts.SetupTokenFile == "" {
		return "", true
	}
	b, err := os.ReadFile(s.opts.SetupTokenFile)
	want := strings.TrimSpace(string(b))
	if err != nil || want == "" {
		return msgSetupNoToken, false
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(given)), []byte(want)) != 1 {
		return msgSetupToken, false
	}
	return "", true
}

// dropSetupToken은 비밀번호를 만든 뒤 토큰 파일을 지운다. 지우지 못해도 비밀번호가 있으니 토큰은 다시 쓰이지 않는다.
func (s *server) dropSetupToken() {
	if s.opts.SetupTokenFile == "" {
		return
	}
	if err := os.Remove(s.opts.SetupTokenFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.log.Warn("첫 실행 토큰 파일을 지우지 못했다", "error", err)
	}
}
