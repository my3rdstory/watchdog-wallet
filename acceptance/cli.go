package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// CLI는 bitcoin-cli를 셸 없이 부른다(7.1.1절).
type CLI struct {
	exe  string
	args []string

	mu        sync.Mutex
	lastChain time.Time // 노드 높이를 바꾸는 호출이 마지막으로 성공해 돌아온 때
}

// 노드 높이를 바꾸는 RPC 이름(6.3.4절 캐시가 노드 높이를 담는다).
var chainChangingRPC = map[string]bool{
	"generatetoaddress": true, "generateblock": true, "generatetodescriptor": true,
	"generate": true, "invalidateblock": true, "reconsiderblock": true,
}

// LastTipChange는 블록을 만들거나 무효화한 호출이 마지막으로 성공한 시각이다. 이번 실행에서 없었으면 영(zero)이다.
func (c *CLI) LastTipChange() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastChain
}

func NewCLI(cmd string) *CLI {
	f := strings.Fields(cmd)
	if len(f) == 0 {
		return &CLI{}
	}
	return &CLI{exe: f[0], args: f[1:]}
}

// CallOpts는 호출 방식이다.
type CallOpts struct {
	Wallet string // 비어 있지 않으면 -rpcwallet=<이름>
	Named  bool   // -named
}

// guardPrivate는 개인 키가 나오거나 지갑을 내보내는 호출을 막는다.
func guardPrivate(args []string) error {
	for i, a := range args {
		switch strings.ToLower(a) {
		case "dumpwallet", "dumpprivkey", "backupwallet":
			return fmt.Errorf("개인 키가 나오거나 지갑을 내보내는 호출은 막혀 있다: %s", a)
		case "listdescriptors":
			for _, b := range args[i+1:] {
				switch strings.ToLower(strings.TrimSpace(b)) {
				case "true", "private=true", "private=1":
					return fmt.Errorf("listdescriptors에 private를 넘기는 호출은 막혀 있다")
				}
			}
		}
	}
	return nil
}

// Run은 bitcoin-cli를 실행하고 표준 출력의 앞뒤 공백을 지워 돌려준다.
func (c *CLI) Run(o CallOpts, args ...string) (string, error) {
	if c.exe == "" {
		return "", fmt.Errorf("-cli 값이 비었다")
	}
	full := append([]string(nil), c.args...)
	if o.Wallet != "" {
		full = append(full, "-rpcwallet="+o.Wallet)
	}
	if o.Named {
		full = append(full, "-named")
	}
	full = append(full, args...)
	if err := guardPrivate(full); err != nil {
		return "", err
	}
	cmd := exec.Command(c.exe, full...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		method := ""
		if len(args) > 0 {
			method = args[0]
		}
		return "", fmt.Errorf("bitcoin-cli %s 실패: %v: %s", method, err, strings.TrimSpace(stderr.String()))
	}
	if len(args) > 0 && chainChangingRPC[args[0]] {
		c.mu.Lock()
		c.lastChain = time.Now()
		c.mu.Unlock()
	}
	return strings.TrimSpace(stdout.String()), nil
}

// Call은 지갑 없이 부른다.
func (c *CLI) Call(args ...string) (string, error) { return c.Run(CallOpts{}, args...) }

// WalletCall은 -rpcwallet=<이름>으로 부른다.
func (c *CLI) WalletCall(wallet string, args ...string) (string, error) {
	return c.Run(CallOpts{Wallet: wallet}, args...)
}

// NamedCall은 -named로 부른다. wallet이 비어 있으면 지갑 없이 부른다.
func (c *CLI) NamedCall(wallet string, args ...string) (string, error) {
	return c.Run(CallOpts{Wallet: wallet, Named: true}, args...)
}

// DecodeJSON은 json.Decoder.UseNumber로 디코드한다.
func DecodeJSON(s string, v any) error {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	return dec.Decode(v)
}

// JSON은 부른 결과를 v로 디코드한다.
func (c *CLI) JSON(o CallOpts, v any, args ...string) error {
	out, err := c.Run(o, args...)
	if err != nil {
		return err
	}
	if err := DecodeJSON(out, v); err != nil {
		return fmt.Errorf("bitcoin-cli %s 결과 해석 실패: %v", args[0], err)
	}
	return nil
}
