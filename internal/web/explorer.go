package web

import (
	"html/template"
	"regexp"
)

var txidRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// explorerTxURL은 거래 ID를 mempool.space에서 여는 주소다(PRD 5.4절). 메인넷과 testnet4만 링크를 두고,
// 그 밖의 네트워크나 거래 ID 꼴이 아닌 값은 빈 값이다. 누르면 mempool.space가 그 거래 ID와 접속 IP를 보게 된다.
func explorerTxURL(network, txid string) string {
	if !txidRe.MatchString(txid) {
		return ""
	}
	switch network {
	case "mainnet":
		return "https://mempool.space/tx/" + txid
	case "testnet4":
		return "https://mempool.space/testnet4/tx/" + txid
	}
	return ""
}

// pageFuncs는 화면 템플릿에 주는 함수다.
func (s *server) pageFuncs() template.FuncMap {
	network := s.opts.Network
	return template.FuncMap{
		"txURL": func(txid string) string { return explorerTxURL(network, txid) },
	}
}
