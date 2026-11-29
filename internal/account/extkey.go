package account

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// 네트워크 이름.
const (
	Regtest  = "regtest"
	Testnet4 = "testnet4"
	Mainnet  = "mainnet"
)

// 주소 종류.
const (
	NativeSegwit = "native_segwit"
	NestedSegwit = "nested_segwit"
	Legacy       = "legacy"
)

type versionInfo struct {
	prefix  string
	mainnet bool
	script  string // 빈 문자열이면 셋 모두
	norm    []byte // 정규화한 버전
}

var (
	verXpub = []byte{0x04, 0x88, 0xb2, 0x1e}
	verTpub = []byte{0x04, 0x35, 0x87, 0xcf}
)

var versions = map[string]versionInfo{
	"0488b21e": {"xpub", true, "", verXpub},
	"049d7cb2": {"ypub", true, NestedSegwit, verXpub},
	"04b24746": {"zpub", true, NativeSegwit, verXpub},
	"043587cf": {"tpub", false, "", verTpub},
	"044a5262": {"upub", false, NestedSegwit, verTpub},
	"045f1cf6": {"vpub", false, NativeSegwit, verTpub},
}

// ExtKey는 해석한 확장 공개 키다.
type ExtKey struct {
	Normalized string // 정규화한 문자열(xpub 또는 tpub)
	Prefix     string // 원래 접두사(xpub, ypub, zpub, tpub, upub, vpub)
	Depth      int
	ParentFP   string // 소문자 16진수 8자
	ChildNum   uint32 // 강화 파생이면 2^31 이상
	script     string
}

// ParseExtendedKey는 확장 공개 키를 풀어 검사하고 정규화한다(PRD 6.4.3절).
func ParseExtendedKey(s, network string) (*ExtKey, error) {
	if network != Regtest && network != Testnet4 && network != Mainnet {
		return nil, fmt.Errorf("account: 알 수 없는 네트워크 %q", network)
	}
	payload, ok := decodeCheck(strings.TrimSpace(s))
	if !ok || len(payload) != 78 {
		return nil, inputErr("확장 공개 키 형식이 아니다")
	}
	vi, ok := versions[hexLower(payload[:4])]
	if !ok {
		return nil, inputErr("확장 공개 키 형식이 아니다")
	}
	if vi.mainnet != (network == Mainnet) {
		list := "tpub, upub, vpub"
		if network == Mainnet {
			list = "xpub, ypub, zpub"
		}
		return nil, inputErr(fmt.Sprintf("이 네트워크(%s)의 확장 공개 키가 아니다. %s 가운데 하나를 넣는다.", network, list))
	}
	if payload[45] != 0x02 && payload[45] != 0x03 {
		return nil, inputErr("확장 공개 키의 공개 키 부분이 올바르지 않다")
	}
	norm := make([]byte, 78)
	copy(norm, payload)
	copy(norm[:4], vi.norm)
	return &ExtKey{
		Normalized: encodeCheck(norm),
		Prefix:     vi.prefix,
		Depth:      int(payload[4]),
		ParentFP:   hexLower(payload[5:9]),
		ChildNum:   binary.BigEndian.Uint32(payload[9:13]),
		script:     vi.script,
	}, nil
}

// CheckScriptType은 접두사와 주소 종류가 맞는지 본다.
func (k *ExtKey) CheckScriptType(scriptType string) error {
	if k.script == "" || k.script == scriptType {
		return nil
	}
	if k.script == NativeSegwit {
		return inputErr(k.Prefix + "는 네이티브 세그윗 계정에만 쓴다")
	}
	return inputErr(k.Prefix + "는 네스티드 세그윗 계정에만 쓴다")
}
