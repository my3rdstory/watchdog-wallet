package config

import (
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeHome은 진짜 $HOME 대신 쓰는 임시 폴더다. TestMain이 만든다.
var fakeHome string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "wdw-config-home-")
	if err != nil {
		panic(err)
	}
	fakeHome = dir
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// env는 HOME과 WATCHDOG_DATA_DIR가 둘 다 없으면 HOME을 fakeHome으로 채운다.
// 진짜 홈 폴더의 데이터 폴더를 읽지 않게 하기 위해서다.
func env(m map[string]string) func(string) string {
	return func(k string) string {
		if v, ok := m[k]; ok {
			return v
		}
		if k == "HOME" && m["WATCHDOG_DATA_DIR"] == "" {
			return fakeHome
		}
		return ""
	}
}

func origin(scheme, host, path string) string {
	return (&url.URL{Scheme: scheme, Host: host, Path: path}).String()
}

func loopback() string {
	return (&url.URL{Scheme: "http", Host: "127.0.0.1:18799"}).String()
}

func wantErr(t *testing.T, m map[string]string, sub string) {
	t.Helper()
	_, err := Load(env(m))
	if err == nil {
		t.Fatalf("오류가 나야 한다(%v)", m)
	}
	if !strings.Contains(err.Error(), sub) {
		t.Fatalf("오류 %q에 %q가 없다", err, sub)
	}
}

func TestNetwork(t *testing.T) {
	wantErr(t, map[string]string{}, "WATCHDOG_NETWORK")
	wantErr(t, map[string]string{"WATCHDOG_NETWORK": "signet"}, "WATCHDOG_NETWORK")
}

func TestDefaults(t *testing.T) {
	want := map[string]struct {
		port int
		rpc  int
		core string
	}{"regtest": {18780, 18443, "regtest"}, "testnet4": {48780, 48332, "testnet4"}, "mainnet": {8780, 8332, "main"}}
	for n, w := range want {
		c, err := Load(env(map[string]string{"WATCHDOG_NETWORK": n, "HOME": fakeHome}))
		if err != nil {
			t.Fatal(err)
		}
		if c.Port != w.port || c.NetworkInfo.CoreRPCPort != w.rpc || c.NetworkInfo.CoreChain != w.core {
			t.Errorf("%s: %+v", n, c)
		}
		if c.DataDir != filepath.Join(fakeHome, ".local", "share", "watchdog-wallet", n) {
			t.Errorf("DataDir %s", c.DataDir)
		}
		if !c.CookieSecure || c.SyncInterval != 300*time.Second || c.ScanBatchBlocks != 5000 ||
			c.ScanBatchPauseMs != 0 || c.TelegramAPIBase != DefaultTelegramAPIBase ||
			len(c.NotifyRetryDelays) != 2 || c.NotifyRetryDelays[0] != 60*time.Second ||
			c.NotifyRetryDelays[1] != 300*time.Second || c.LogLevel != "info" || len(c.TrustedOrigins) != 0 {
			t.Errorf("%s 기본값: %+v", n, c)
		}
	}
}

func TestRelativeDataDir(t *testing.T) {
	t.Chdir(t.TempDir())
	c, err := Load(env(map[string]string{"WATCHDOG_NETWORK": "regtest", "WATCHDOG_DATA_DIR": "rel/dir"}))
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(c.DataDir) {
		t.Errorf("DataDir %s", c.DataDir)
	}
}

func writeEnv(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, EnvFileName), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestEnvFile(t *testing.T) {
	dir := t.TempDir()
	writeEnv(t, dir, "# 주석\n\n  WATCHDOG_PORT = 19000 \nWATCHDOG_SYNC_INTERVAL=20\nWATCHDOG_LOG_LEVEL=debug\n")
	m := map[string]string{"WATCHDOG_NETWORK": "mainnet", "WATCHDOG_DATA_DIR": dir}
	c, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 19000 || c.SyncInterval != 20*time.Second || c.LogLevel != "debug" {
		t.Errorf("%+v", c)
	}
	m["WATCHDOG_PORT"] = "19001"
	c, _ = Load(env(m))
	if c.Port != 19001 {
		t.Errorf("환경 변수가 이겨야 한다: %d", c.Port)
	}
	m["WATCHDOG_PORT"] = ""
	c, _ = Load(env(m))
	if c.Port != 19000 {
		t.Errorf("빈 환경 변수는 없는 것: %d", c.Port)
	}
}

func TestEnvFileRejects(t *testing.T) {
	base := func(dir string) map[string]string {
		return map[string]string{"WATCHDOG_NETWORK": "regtest", "WATCHDOG_DATA_DIR": dir}
	}
	for content, sub := range map[string]string{
		"WATCHDOG_NETWORK=regtest\n": "환경 변수로만",
		"WATCHDOG_DATA_DIR=/tmp/x\n": "환경 변수로만",
		"\n\nnoequals\n":             "3번째 줄",
		"WATCHDOG_UNKNOWN=1\n":       "WATCHDOG_UNKNOWN",
		"=5\n":                       "이름=값",
	} {
		dir := t.TempDir()
		writeEnv(t, dir, content)
		wantErr(t, base(dir), sub)
	}
}

func TestFormatErrors(t *testing.T) {
	cases := []struct{ k, v string }{
		{"WATCHDOG_PORT", "abc"}, {"WATCHDOG_PORT", "0"}, {"WATCHDOG_PORT", "65536"},
		{"WATCHDOG_COOKIE_SECURE", "2"},
		{"WATCHDOG_TRUSTED_ORIGINS", origin("ftp", "a.b", "")}, {"WATCHDOG_TRUSTED_ORIGINS", origin("https", "a.b", "/path")},
		{"WATCHDOG_TRUSTED_ORIGINS", origin("https", "a.b", "") + ",node"}, {"WATCHDOG_TRUSTED_ORIGINS", origin("https", "a.b", "") + "?x=1"},
		{"WATCHDOG_TRUSTED_ORIGINS", origin("https", "[::ffff:192.0.2.1]", "")}, {"WATCHDOG_TRUSTED_ORIGINS", origin("https", "[fe80::1%eth0]", "")},
		{"WATCHDOG_SYNC_INTERVAL", "9"}, {"WATCHDOG_SYNC_INTERVAL", "x"}, {"WATCHDOG_SYNC_INTERVAL", "9223372036854775"},
		{"WATCHDOG_SYNC_INTERVAL", "9223372036854775807"}, {"WATCHDOG_SYNC_INTERVAL", "99999999999999999999"},
		{"WATCHDOG_PORT", "99999999999999999999"}, {"WATCHDOG_SCAN_BATCH_BLOCKS", "99999999999999999999"},
		{"WATCHDOG_SCAN_BATCH_PAUSE_MS", "9223372036854776"}, {"WATCHDOG_SCAN_BATCH_PAUSE_MS", "9223372036854775807"},
		{"WATCHDOG_SCAN_BATCH_BLOCKS", "0"},
		{"WATCHDOG_SCAN_BATCH_PAUSE_MS", "-1"},
		{"WATCHDOG_TELEGRAM_API_BASE", origin("http", "example.com:80", "")},
		{"WATCHDOG_TELEGRAM_API_BASE", loopback() + "?"}, {"WATCHDOG_TELEGRAM_API_BASE", loopback() + "#"},
		{"WATCHDOG_NOTIFY_RETRY_DELAYS", "1s,x"}, {"WATCHDOG_NOTIFY_RETRY_DELAYS", "0s"},
		{"WATCHDOG_LOG_LEVEL", "warn"},
	}
	for _, c := range cases {
		wantErr(t, map[string]string{"WATCHDOG_NETWORK": "regtest", c.k: c.v}, c.k)
	}
	wantErr(t, map[string]string{"WATCHDOG_NETWORK": "regtest", "WATCHDOG_PORT": "abc"}, `"abc"`)
}

func TestTrustedOrigins(t *testing.T) {
	c, err := Load(env(map[string]string{"WATCHDOG_NETWORK": "mainnet",
		"WATCHDOG_TRUSTED_ORIGINS": origin("https", "node.ts.net", "") + ", " + origin("https", "a.b:8443", "")}))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.TrustedOrigins) != 2 || c.TrustedOrigins[1] != origin("https", "a.b:8443", "") {
		t.Errorf("%v", c.TrustedOrigins)
	}
}

func TestTestOnlyValues(t *testing.T) {
	vals := map[string]string{
		"WATCHDOG_COOKIE_SECURE":       "0",
		"WATCHDOG_SCAN_BATCH_PAUSE_MS": "200",
		"WATCHDOG_TELEGRAM_API_BASE":   loopback(),
		"WATCHDOG_NOTIFY_RETRY_DELAYS": "1s,2s",
	}
	for k, v := range vals {
		for _, n := range []string{"mainnet", "testnet4"} {
			wantErr(t, map[string]string{"WATCHDOG_NETWORK": n, k: v}, k)
		}
		if _, err := Load(env(map[string]string{"WATCHDOG_NETWORK": "regtest", k: v})); err != nil {
			t.Errorf("regtest %s: %v", k, err)
		}
	}
	// 기본값과 같은 값은 어디서나 받는다.
	if _, err := Load(env(map[string]string{"WATCHDOG_NETWORK": "mainnet", "WATCHDOG_COOKIE_SECURE": "1",
		"WATCHDOG_SCAN_BATCH_PAUSE_MS": "0", "WATCHDOG_NOTIFY_RETRY_DELAYS": "60s,300s",
		"WATCHDOG_TELEGRAM_API_BASE": DefaultTelegramAPIBase})); err != nil {
		t.Error(err)
	}
	c, _ := Load(env(map[string]string{"WATCHDOG_NETWORK": "regtest", "WATCHDOG_NOTIFY_RETRY_DELAYS": "1s,2s",
		"WATCHDOG_COOKIE_SECURE": "0"}))
	if c.CookieSecure || c.NotifyRetryDelays[1] != 2*time.Second {
		t.Errorf("%+v", c)
	}
}

func TestPrepareDataDir(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "a", "b")
	if err := PrepareDataDir(dir); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(root, "a"), dir} {
		fi, err := os.Stat(p)
		if err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v %v", p, fi, err)
		}
	}
	if err := PrepareDataDir(dir); err != nil {
		t.Errorf("다시 준비: %v", err)
	}

	wide := filepath.Join(root, "wide")
	if err := os.Mkdir(wide, 0o755); err != nil {
		t.Fatal(err)
	}
	os.Chmod(wide, 0o755)
	err := PrepareDataDir(wide)
	if err == nil || !strings.Contains(err.Error(), "chmod 700 "+wide) {
		t.Errorf("err = %v", err)
	}

	file := filepath.Join(root, "file")
	os.WriteFile(file, nil, 0o600)
	if err := PrepareDataDir(file); err == nil {
		t.Error("파일을 받았다")
	}
}

func TestDataDirInsideRepo(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module watchdog-wallet\n\ngo 1.26\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{root, filepath.Join(root, "data"), filepath.Join(root, "x", "y", "z")} {
		err := PrepareDataDir(d)
		if err == nil || !strings.Contains(err.Error(), "저장소 밖") {
			t.Errorf("%s: %v", d, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "data")); err == nil {
		t.Error("저장소 안에 폴더를 만들었다")
	}
	// 다른 모듈의 go.mod는 저장소가 아니다.
	other := t.TempDir()
	os.WriteFile(filepath.Join(other, "go.mod"), []byte("module watchdog-wallet/acceptance\n"), 0o600)
	if err := PrepareDataDir(filepath.Join(other, "d")); err != nil {
		t.Errorf("%v", err)
	}
}

func TestLimitsAccepted(t *testing.T) {
	c, err := Load(env(map[string]string{"WATCHDOG_NETWORK": "regtest",
		"WATCHDOG_SYNC_INTERVAL": "86401", "WATCHDOG_SCAN_BATCH_PAUSE_MS": "60001"}))
	if err != nil || c.SyncInterval != 86401*time.Second || c.ScanBatchPauseMs != 60001 {
		t.Fatalf("%v %+v", err, c)
	}
	c, err = Load(env(map[string]string{"WATCHDOG_NETWORK": "regtest",
		"WATCHDOG_SYNC_INTERVAL": "9223372036"}))
	if err != nil || c.SyncInterval <= 0 {
		t.Fatalf("%v %+v", err, c)
	}
}

func TestDataDirSymlinkIntoRepo(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module watchdog-wallet\n"), 0o600)
	link := filepath.Join(root, "link")
	if err := os.Symlink(filepath.Join(repo, "sub"), link); err != nil {
		t.Skip(err)
	}
	for _, d := range []string{link, filepath.Join(link, "new", "deeper")} {
		err := PrepareDataDir(d)
		if err == nil || !strings.Contains(err.Error(), "저장소 밖") {
			t.Errorf("%s: %v", d, err)
		}
	}
	if _, err := os.Stat(filepath.Join(repo, "sub", "new")); err == nil {
		t.Error("저장소 안에 폴더를 만들었다")
	}
}

func TestTrustedOriginsHostRejected(t *testing.T) {
	// url.URL.String()은 Host의 %를 %25로 인코딩한다. 존 붙은 출처의 글자가 PRD 3.6절의 예와 같은지 본다.
	zoned := origin("https", "[fe80::1%eth0]", "")
	if !strings.HasSuffix(zoned, "[fe80::1%25eth0]") {
		t.Fatalf("존 붙은 출처의 글자가 다르다: %q", zoned)
	}
	for _, o := range []string{origin("https", "[::ffff:192.0.2.1]", ""), zoned, origin("https", "[::ffff:192.0.2.1]:8443", "")} {
		_, err := Load(env(map[string]string{"WATCHDOG_NETWORK": "regtest", "WATCHDOG_TRUSTED_ORIGINS": origin("https", "a.b", "") + "," + o}))
		if err == nil || !strings.HasPrefix(err.Error(), "WATCHDOG_TRUSTED_ORIGINS의 항목") || !strings.HasSuffix(err.Error(), ": "+strconv.Quote(o)) {
			t.Errorf("%s: %v", o, err)
		}
	}
	c, err := Load(env(map[string]string{"WATCHDOG_NETWORK": "regtest",
		"WATCHDOG_TRUSTED_ORIGINS": origin("https", "[2001:db8::1]:8443", "") + "," + origin("http", "abcdefghij.onion", "")}))
	if err != nil || len(c.TrustedOrigins) != 2 {
		t.Errorf("%v %v", c, err)
	}
}
