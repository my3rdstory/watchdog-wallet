// 와치독 월렛 수용 테스트 프로그램(규격 7장). 표준 라이브러리만 쓴다.
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

// Config는 7.1.2절의 인자를 담는다. RPCPass는 어디에도 출력하지 않는다.
type Config struct {
	URL          string
	CLI          string
	RPCHost      string
	RPCPort      int
	RPCUser      string
	RPCPass      string
	Password     string
	Upto         int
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
	return fmt.Sprintf("Config{URL:%s CLI:%q RPC:%s:%d user:%q pass:%s upto:%d}",
		c.URL, c.CLI, c.RPCHost, c.RPCPort, c.RPCUser, pass, c.Upto)
}

func parseFlags(args []string) (Config, error) {
	var c Config
	fs := flag.NewFlagSet("acceptance", flag.ContinueOnError)
	fs.StringVar(&c.URL, "url", "http://127.0.0.1:18781", "시험할 와치독 월렛 주소")
	fs.StringVar(&c.CLI, "cli", "bitcoin-cli -regtest", "bitcoin-cli 명령과 앞 인자(공백으로 나눔)")
	fs.StringVar(&c.RPCHost, "rpc-host", "127.0.0.1", "앱 설정 화면에 넣을 RPC 주소")
	fs.IntVar(&c.RPCPort, "rpc-port", 18443, "앱 설정 화면에 넣을 RPC 포트")
	fs.StringVar(&c.RPCUser, "rpc-user", "", "앱 설정 화면에 넣을 RPC 사용자")
	fs.StringVar(&c.RPCPass, "rpc-pass", "", "앱 설정 화면에 넣을 RPC 비밀번호")
	fs.StringVar(&c.Password, "password", "acceptance-pass-0001", "시험이 만들 앱 비밀번호")
	fs.IntVar(&c.Upto, "upto", 46, "이 장까지의 테스트를 돌린다")
	fs.BoolVar(&c.List, "list", false, "테스트 ID, 처음 통과 장, 제목을 출력하고 끝낸다")
	fs.StringVar(&c.KillCmd, "kill-cmd", "", "앱을 강제로 끝내는 명령(sh -c)")
	fs.StringVar(&c.StartCmd, "start-cmd", "", "앱을 다시 띄우는 명령(sh -c)")
	fs.DurationVar(&c.Timeout, "timeout", 600*time.Second, "동기화를 기다리는 한 번의 상한")
	fs.IntVar(&c.TelegramPort, "telegram-port", 18799, "가짜 텔레그램 서버 포트")
	fs.IntVar(&c.FakeRPCPort, "fake-rpc-port", 18798, "가짜 코어 RPC 서버 포트")
	if err := fs.Parse(args); err != nil {
		return c, err
	}
	c.URL = strings.TrimRight(c.URL, "/")
	return c, nil
}

func main() {
	cfg, err := parseFlags(os.Args[1:])
	if err != nil {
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
