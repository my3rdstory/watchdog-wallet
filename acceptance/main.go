// 와치독 월렛 수용 테스트 프로그램(PRD 7장). 표준 라이브러리만 쓴다.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

// Config는 7.1.2절의 인자를 담는다. RPCPass는 환경 변수 ACCEPTANCE_RPC_PASS에서 읽고 어디에도 출력하지 않는다.
type Config struct {
	URL          string
	CLI          string
	RPCHost      string
	RPCPort      int
	RPCUser      string
	RPCPass      string
	Password     string
	Upto         string
	List         bool
	KillCmd      string
	StartCmd     string
	Timeout      time.Duration
	TelegramPort int
	FakeRPCPort  int
}

// String은 RPC 비밀번호를 가려서 돌려준다.
func (c Config) String() string {
	pass := ""
	if c.RPCPass != "" {
		pass = "***"
	}
	return fmt.Sprintf("Config{URL:%s CLI:%q RPC:%s:%d user:%q pass:%s upto:%q}",
		c.URL, c.CLI, c.RPCHost, c.RPCPort, c.RPCUser, pass, c.Upto)
}

// argError는 우리가 만든 인자 오류다. flag 패키지가 이미 찍은 오류와 구분해 한 번만 찍는다.
type argError struct{ msg string }

func (e argError) Error() string { return e.msg }

func parseFlags(args []string) (Config, error) {
	var c Config
	fs := flag.NewFlagSet("acceptance", flag.ContinueOnError)
	fs.StringVar(&c.URL, "url", "http://127.0.0.1:18781", "시험할 와치독 월렛 주소")
	fs.StringVar(&c.CLI, "cli", "bitcoin-cli -regtest", "bitcoin-cli 명령과 앞 인자(공백으로 나눔)")
	fs.StringVar(&c.RPCHost, "rpc-host", "127.0.0.1", "앱 설정 화면에 넣을 RPC 주소")
	fs.IntVar(&c.RPCPort, "rpc-port", 18443, "앱 설정 화면에 넣을 RPC 포트")
	fs.StringVar(&c.RPCUser, "rpc-user", "", "앱 설정 화면에 넣을 RPC 사용자")
	fs.StringVar(&c.Password, "password", "acceptance-pass-0001", "시험이 만들 앱 비밀번호")
	fs.StringVar(&c.Upto, "upto", "", "실행 순서의 처음부터 이 영역까지 돌린다(예: PSBT). 비우면 전체")
	fs.BoolVar(&c.List, "list", false, "테스트 ID, 영역, 제목을 실행 순서대로 출력하고 끝낸다")
	fs.StringVar(&c.KillCmd, "kill-cmd", "", "앱을 강제로 끝내는 명령(sh -c)")
	fs.StringVar(&c.StartCmd, "start-cmd", "", "앱을 다시 띄우는 명령(sh -c)")
	fs.DurationVar(&c.Timeout, "timeout", 600*time.Second, "동기화를 기다리는 한 번의 상한")
	fs.IntVar(&c.TelegramPort, "telegram-port", 18799, "가짜 텔레그램 서버 포트")
	fs.IntVar(&c.FakeRPCPort, "fake-rpc-port", 18798, "가짜 코어 RPC 서버 포트")
	if err := fs.Parse(args); err != nil {
		return c, err
	}
	c.URL = strings.TrimRight(c.URL, "/")
	if fs.NArg() > 0 {
		return c, argError{fmt.Sprintf("알 수 없는 인자: %s", strings.Join(fs.Args(), " "))}
	}
	if c.Upto != "" && areaIndex(c.Upto) < 0 {
		return c, argError{fmt.Sprintf("모르는 영역 이름이다: %q. 알 수 있는 영역: %s", c.Upto, strings.Join(areaOrder, ", "))}
	}
	// RPC 비밀번호는 명령줄 인자로 받지 않고 환경 변수에서만 읽는다(7.1.2절).
	c.RPCPass = os.Getenv("ACCEPTANCE_RPC_PASS")
	return c, nil
}

func main() {
	cfg, err := parseFlags(os.Args[1:])
	// 값은 Config로 옮겼으니 환경에서 지운다. 다시 띄운 앱과 bitcoin-cli 같은 자식 프로세스에 물려주지 않는다(PRD 7.1.3절 4 «그 프로세스에만»).
	os.Unsetenv("ACCEPTANCE_RPC_PASS")
	if err != nil {
		var ae argError
		if errors.As(err, &ae) {
			fmt.Fprintln(os.Stderr, ae)
		}
		os.Exit(2)
	}
	sel := selectTests(allTests(), cfg.Upto)
	if cfg.List {
		listTests(os.Stdout, sel)
		os.Exit(0)
	}
	env := NewEnv(cfg)
	if runTests(os.Stdout, env, sel) {
		os.Exit(0)
	}
	os.Exit(1)
}
