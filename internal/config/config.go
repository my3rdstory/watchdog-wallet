// Package config는 환경 변수와 watchdog.env를 읽고 데이터 폴더를 준비한다(PRD 3.5, 3.6절).
// 바인딩 주소는 127.0.0.1로 고정이며 설정으로 바꾸지 않는다.
package config

import (
	"bufio"
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// EnvFileName은 데이터 폴더 안의 설정 파일 이름이다.
const EnvFileName = "watchdog.env"

// DefaultTelegramAPIBase는 텔레그램 API 기본 주소다.
const DefaultTelegramAPIBase = "https://api.telegram.org"

// Duration 변환에서 int64가 넘치지 않게 하는 한계다.
const (
	maxSyncIntervalSec = math.MaxInt64 / int64(time.Second)
	maxPauseMs         = math.MaxInt64 / int64(time.Millisecond)
)

const defaultRetryDelays = "60s,300s"

// BindHost는 고정 바인딩 주소다.
const BindHost = "127.0.0.1"

// NetworkInfo는 네트워크별 상수다(3.5절 표).
type NetworkInfo struct {
	Name        string
	CoreChain   string
	DefaultPort int
	CoreRPCPort int
	HTTPSPort   int // tailscale serve가 연결하는 HTTPS 포트(6.9.2절 표)
}

// Networks는 지원하는 네트워크 표다.
var Networks = map[string]NetworkInfo{
	"regtest":  {Name: "regtest", CoreChain: "regtest", DefaultPort: 18780, CoreRPCPort: 18443, HTTPSPort: 443},
	"testnet4": {Name: "testnet4", CoreChain: "testnet4", DefaultPort: 48780, CoreRPCPort: 48332, HTTPSPort: 8443},
	"mainnet":  {Name: "mainnet", CoreChain: "main", DefaultPort: 8780, CoreRPCPort: 8332, HTTPSPort: 443},
}

// Config는 읽은 설정이다.
type Config struct {
	Network           string
	NetworkInfo       NetworkInfo
	DataDir           string
	Port              int
	CookieSecure      bool
	TrustedOrigins    []string
	SyncInterval      time.Duration
	ScanBatchBlocks   int
	ScanBatchPauseMs  int
	TelegramAPIBase   string
	NotifyRetryDelays []time.Duration
	LogLevel          string
}

// ListenAddr는 127.0.0.1:<포트>를 돌려준다.
func (c *Config) ListenAddr() string { return fmt.Sprintf("%s:%d", BindHost, c.Port) }

var fileKeys = map[string]bool{
	"WATCHDOG_PORT": true, "WATCHDOG_COOKIE_SECURE": true, "WATCHDOG_TRUSTED_ORIGINS": true,
	"WATCHDOG_SYNC_INTERVAL": true, "WATCHDOG_SCAN_BATCH_BLOCKS": true,
	"WATCHDOG_SCAN_BATCH_PAUSE_MS": true, "WATCHDOG_TELEGRAM_API_BASE": true,
	"WATCHDOG_NOTIFY_RETRY_DELAYS": true, "WATCHDOG_LOG_LEVEL": true,
}

// Load는 설정을 읽고 검사한다. 데이터 폴더는 만들지 않는다(PrepareDataDir).
// 데이터 폴더가 이미 있어도 권한은 PrepareDataDir가 본다. watchdog.env는 폴더가 있으면 읽는다.
func Load(getenv func(string) string) (*Config, error) {
	netName := getenv("WATCHDOG_NETWORK")
	if netName == "" {
		return nil, fmt.Errorf("WATCHDOG_NETWORK가 없다. regtest, testnet4, mainnet 가운데 하나를 환경 변수로 준다")
	}
	ni, ok := Networks[netName]
	if !ok {
		return nil, fmt.Errorf("WATCHDOG_NETWORK가 regtest, testnet4, mainnet 중 하나가 아니다: %q", netName)
	}
	c := &Config{Network: netName, NetworkInfo: ni}

	dir := getenv("WATCHDOG_DATA_DIR")
	if dir == "" {
		home := getenv("HOME")
		if home == "" {
			h, err := os.UserHomeDir()
			if err != nil {
				return nil, fmt.Errorf("WATCHDOG_DATA_DIR가 없고 홈 폴더도 알 수 없다: %v", err)
			}
			home = h
		}
		dir = filepath.Join(home, ".local", "share", "watchdog-wallet", netName)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("WATCHDOG_DATA_DIR를 절대 경로로 바꾸지 못했다: %v", err)
	}
	c.DataDir = abs

	fileVals, err := readEnvFile(filepath.Join(c.DataDir, EnvFileName))
	if err != nil {
		return nil, err
	}
	get := func(name string) string {
		if v := getenv(name); v != "" {
			return v
		}
		return fileVals[name]
	}

	// 기본값
	c.Port = ni.DefaultPort
	c.CookieSecure = true
	c.SyncInterval = 300 * time.Second
	c.ScanBatchBlocks = 5000
	c.TelegramAPIBase = DefaultTelegramAPIBase
	c.LogLevel = "info"
	c.NotifyRetryDelays, _ = parseDelays(defaultRetryDelays)
	regtest := netName == "regtest"
	testOnly := func(name string) error {
		return fmt.Errorf("%s는 시험용 값이라 regtest에서만 받는다(네트워크: %s)", name, netName)
	}

	if v := get("WATCHDOG_PORT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("WATCHDOG_PORT가 1~65535의 정수가 아니다: %q", v)
		}
		c.Port = n
	}
	if v := get("WATCHDOG_COOKIE_SECURE"); v != "" {
		switch v {
		case "1":
		case "0":
			if !regtest {
				return nil, testOnly("WATCHDOG_COOKIE_SECURE=0")
			}
			c.CookieSecure = false
		default:
			return nil, fmt.Errorf("WATCHDOG_COOKIE_SECURE가 0 또는 1이 아니다: %q", v)
		}
	}
	if v := get("WATCHDOG_TRUSTED_ORIGINS"); v != "" {
		for _, o := range strings.Split(v, ",") {
			o = strings.TrimSpace(o)
			if err := checkOrigin(o); err != nil {
				return nil, fmt.Errorf("WATCHDOG_TRUSTED_ORIGINS의 항목이 출처 꼴이 아니다(%s): %q", err, o)
			}
			c.TrustedOrigins = append(c.TrustedOrigins, o)
		}
	}
	if v := get("WATCHDOG_SYNC_INTERVAL"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 10 {
			return nil, fmt.Errorf("WATCHDOG_SYNC_INTERVAL이 10 이상의 정수(초)가 아니다: %q", v)
		}
		if int64(n) > maxSyncIntervalSec {
			return nil, fmt.Errorf("WATCHDOG_SYNC_INTERVAL이 너무 크다(시간 값이 넘친다): %q", v)
		}
		c.SyncInterval = time.Duration(n) * time.Second
	}
	if v := get("WATCHDOG_SCAN_BATCH_BLOCKS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("WATCHDOG_SCAN_BATCH_BLOCKS가 1 이상의 정수가 아니다: %q", v)
		}
		c.ScanBatchBlocks = n
	}
	if v := get("WATCHDOG_SCAN_BATCH_PAUSE_MS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("WATCHDOG_SCAN_BATCH_PAUSE_MS가 0 이상의 정수가 아니다: %q", v)
		}
		if int64(n) > maxPauseMs {
			return nil, fmt.Errorf("WATCHDOG_SCAN_BATCH_PAUSE_MS가 너무 크다(시간 값이 넘친다): %q", v)
		}
		if n != 0 && !regtest {
			return nil, testOnly("WATCHDOG_SCAN_BATCH_PAUSE_MS")
		}
		c.ScanBatchPauseMs = n
	}
	if v := get("WATCHDOG_TELEGRAM_API_BASE"); v != "" && v != DefaultTelegramAPIBase {
		if !regtest {
			return nil, testOnly("WATCHDOG_TELEGRAM_API_BASE")
		}
		if err := checkLoopbackBase(v); err != nil {
			return nil, fmt.Errorf("WATCHDOG_TELEGRAM_API_BASE가 기본 주소나 127.0.0.1:<포트> 꼴이 아니다(%s): %q", err, v)
		}
		c.TelegramAPIBase = v
	}
	if v := get("WATCHDOG_NOTIFY_RETRY_DELAYS"); v != "" && v != defaultRetryDelays {
		d, err := parseDelays(v)
		if err != nil {
			return nil, fmt.Errorf("WATCHDOG_NOTIFY_RETRY_DELAYS가 0보다 큰 duration의 쉼표 목록이 아니다(%v): %q", err, v)
		}
		if !regtest {
			return nil, testOnly("WATCHDOG_NOTIFY_RETRY_DELAYS")
		}
		c.NotifyRetryDelays = d
	}
	if v := get("WATCHDOG_LOG_LEVEL"); v != "" {
		if v != "info" && v != "debug" {
			return nil, fmt.Errorf("WATCHDOG_LOG_LEVEL이 info 또는 debug가 아니다: %q", v)
		}
		c.LogLevel = v
	}
	return c, nil
}

// NormHost는 Host(포트 포함 가능)에서 비교용 호스트를 뽑는다. 괄호로 싼 Host는 괄호 안이
// IPv6 리터럴일 때만 받고, 괄호 없는 Host에 콜론이 남으면 거부한다. IPv4 매핑 IPv6와
// 존이 붙은 IPv6도 거부한다. Host 허용 목록(PRD 6.9.4절)과 신뢰할 출처(PRD 3.6절)가 같이 쓴다.
func NormHost(hostport string) (string, bool) {
	h := hostport
	if strings.HasPrefix(h, "[") {
		end := strings.Index(h, "]")
		if end < 0 {
			return "", false
		}
		if rest := h[end+1:]; rest != "" && rest[0] != ':' {
			return "", false
		}
		ip := net.ParseIP(h[1:end])
		if ip == nil || ip.To4() != nil {
			return "", false
		}
		return ip.String(), true
	}
	if i := strings.LastIndex(h, ":"); i >= 0 {
		h = h[:i]
	}
	if strings.ContainsAny(h, ":[]") {
		return "", false
	}
	return strings.ToLower(h), true
}

func checkOrigin(o string) error {
	u, err := url.Parse(o)
	if err != nil {
		return err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("scheme이 http나 https가 아니다")
	}
	if u.Host == "" || u.Hostname() == "" {
		return fmt.Errorf("host가 없다")
	}
	if u.User != nil {
		return fmt.Errorf("사용자 정보가 있다")
	}
	if u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || strings.ContainsAny(o, "?#") {
		return fmt.Errorf("path, query, fragment가 있다")
	}
	if _, ok := NormHost(u.Host); !ok {
		return fmt.Errorf("호스트를 Host 허용 목록에 넣지 못한다")
	}
	return nil
}

func checkLoopbackBase(v string) error {
	u, err := url.Parse(v)
	if err != nil {
		return err
	}
	if u.Scheme != "http" || u.Hostname() != BindHost || u.User != nil ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || strings.ContainsAny(v, "?#") {
		return fmt.Errorf("형식이 다르다")
	}
	p, err := strconv.Atoi(u.Port())
	if err != nil || p < 1 || p > 65535 {
		return fmt.Errorf("포트가 없거나 틀렸다")
	}
	return nil
}

func parseDelays(v string) ([]time.Duration, error) {
	var out []time.Duration
	for _, p := range strings.Split(v, ",") {
		d, err := time.ParseDuration(strings.TrimSpace(p))
		if err != nil {
			return nil, err
		}
		if d <= 0 {
			return nil, fmt.Errorf("0 이하 값이 있다")
		}
		out = append(out, d)
	}
	return out, nil
}

// readEnvFile은 watchdog.env를 읽는다. 파일이 없으면 빈 지도를 돌려준다.
func readEnvFile(path string) (map[string]string, error) {
	vals := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return vals, nil
		}
		return nil, fmt.Errorf("%s를 열지 못했다: %v", path, err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || k == "" {
			return nil, fmt.Errorf("%s %d번째 줄이 이름=값 꼴이 아니다", EnvFileName, n)
		}
		if k == "WATCHDOG_NETWORK" || k == "WATCHDOG_DATA_DIR" {
			return nil, fmt.Errorf("%s %d번째 줄: %s는 환경 변수로만 받는다", EnvFileName, n, k)
		}
		if !fileKeys[k] {
			return nil, fmt.Errorf("%s %d번째 줄의 이름을 모른다: %q", EnvFileName, n, k)
		}
		vals[k] = v
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%s를 읽지 못했다: %v", EnvFileName, err)
	}
	return vals, nil
}

// PrepareDataDir는 데이터 폴더를 검사하고 없으면 0700으로 만든다.
func (c *Config) PrepareDataDir() error { return PrepareDataDir(c.DataDir) }

// PrepareDataDir는 저장소 밖 검사, 생성(0700), 권한 검사를 한다.
func PrepareDataDir(dir string) error {
	if err := checkOutsideRepo(dir); err != nil {
		return err
	}
	fi, err := os.Stat(dir)
	if os.IsNotExist(err) {
		return mkdirAll0700(dir)
	}
	if err != nil {
		return fmt.Errorf("데이터 폴더를 읽지 못했다: %v", err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("데이터 폴더가 폴더가 아니다: %s", dir)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("데이터 폴더의 권한이 너무 넓다(%04o). chmod 700 %s 를 실행한다", fi.Mode().Perm(), dir)
	}
	return nil
}

func mkdirAll0700(dir string) error {
	// 없는 조상부터 하나씩 만들고 Chmod로 확정한다.
	var missing []string
	for p := dir; ; p = filepath.Dir(p) {
		if _, err := os.Stat(p); err == nil {
			break
		}
		missing = append(missing, p)
		if filepath.Dir(p) == p {
			break
		}
	}
	for i := len(missing) - 1; i >= 0; i-- {
		if err := os.Mkdir(missing[i], 0o700); err != nil {
			return fmt.Errorf("데이터 폴더를 만들지 못했다: %v", err)
		}
		if err := os.Chmod(missing[i], 0o700); err != nil {
			return fmt.Errorf("데이터 폴더 권한을 0700으로 바꾸지 못했다: %v", err)
		}
	}
	return nil
}

// resolveReal은 이미 있는 가장 깊은 조상의 심볼릭 링크를 풀고 남은 부분을 붙인다.
func resolveReal(dir string) (string, error) {
	p := filepath.Clean(dir)
	rest := ""
	for {
		real, err := filepath.EvalSymlinks(p)
		if err == nil {
			return filepath.Join(real, rest), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Join(p, rest), nil
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

func checkOutsideRepo(dir string) error {
	real, err := resolveReal(dir)
	if err != nil {
		return fmt.Errorf("데이터 폴더의 실제 경로를 알 수 없다: %v", err)
	}
	if err := checkOutsideRepoPath(dir, dir); err != nil {
		return err
	}
	return checkOutsideRepoPath(dir, real)
}

func checkOutsideRepoPath(dir, start string) error {
	p := start
	for {
		if isRepoRoot(p) {
			return fmt.Errorf("데이터 폴더는 저장소 밖에 둔다: %s는 저장소(%s) 안에 있다", dir, p)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return nil
		}
		p = parent
	}
}

func isRepoRoot(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.TrimRight(line, "\r") == "module watchdog-wallet" {
			return true
		}
	}
	return false
}
