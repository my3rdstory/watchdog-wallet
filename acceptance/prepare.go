package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// 7.2절: 코어 지갑 이름은 셋뿐이다.
const (
	WalletMiner  = "miner"
	WalletSigner = "signer"
	WalletAnswer = "answer"
)

const (
	answerRangeEnd = 2999
	feeRate        = "2"
)

// 시험 계정 번호.
const (
	A1 = 0
	A2 = 1
	A3 = 2
)

// 주소 체인.
const (
	ChainExternal = 0
	ChainInternal = 1
)

// TestAccount는 시험용 서명 지갑의 descriptor에서 만든 시험 계정이다.
type TestAccount struct {
	Name        string
	Label       string
	ScriptType  string
	Fingerprint string
	Path        string // 예: 84h/1h/0h
	Tpub        string
	RegKey      string // 등록할 때 넣는 꼴(vpub, upub, tpub)
	ExtDesc     string // 체크섬 포함 원문
	IntDesc     string
}

// Desc는 주소 체인의 descriptor다.
func (a *TestAccount) Desc(chain int) string {
	if chain == ChainInternal {
		return a.IntDesc
	}
	return a.ExtDesc
}

type kindSpec struct {
	name, label, scriptType, prefix, path string
	toVer                                 uint32
}

var kindSpecs = [3]kindSpec{
	{"A1", "시험 네이티브", "native_segwit", "wpkh(", "84h/1h/0h", verVpub},
	{"A2", "시험 네스티드", "nested_segwit", "sh(wpkh(", "49h/1h/0h", verUpub},
	{"A3", "시험 레거시", "legacy", "pkh(", "44h/1h/0h", verTpub},
}

// Prep은 7.2절 준비 결과 캐시다.
type Prep struct {
	Accounts [3]*TestAccount
	addrs    map[string]string
}

var keyOriginRe = regexp.MustCompile(`\[([0-9a-fA-F]{8})((?:/[0-9]+[h']?)+)\](tpub[1-9A-HJ-NP-Za-km-z]+)`)

type descEntry struct {
	Desc     string        `json:"desc"`
	Internal bool          `json:"internal"`
	Range    []json.Number `json:"range"`
}

func (c *CLI) listDescriptors(wallet string) ([]descEntry, error) {
	// 인자 없이 부른다: 공개 descriptor만 나온다.
	var res struct {
		Descriptors []descEntry `json:"descriptors"`
	}
	if err := c.JSON(CallOpts{Wallet: wallet}, &res, "listdescriptors"); err != nil {
		return nil, err
	}
	return res.Descriptors, nil
}

func (e descEntry) rangeEnd() int64 {
	if len(e.Range) != 2 {
		return -1
	}
	n, err := e.Range[1].Int64()
	if err != nil {
		return -1
	}
	return n
}

// LoadSignerAccounts는 signer의 공개 descriptor에서 시험 계정 셋을 만든다.
func LoadSignerAccounts(c *CLI) ([3]*TestAccount, error) {
	var out [3]*TestAccount
	ds, err := c.listDescriptors(WalletSigner)
	if err != nil {
		return out, err
	}
	for i, k := range kindSpecs {
		var ext, in []string
		for _, d := range ds {
			if !strings.HasPrefix(d.Desc, k.prefix) {
				continue
			}
			if d.Internal {
				in = append(in, d.Desc)
			} else {
				ext = append(ext, d.Desc)
			}
		}
		if len(ext) != 1 || len(in) != 1 {
			return out, fmt.Errorf("%s: %s descriptor가 외부 %d개, 내부 %d개(각 1개여야 한다)", k.name, k.prefix, len(ext), len(in))
		}
		fpE, pathE, tpubE, err := parseKeyOrigin(ext[0])
		if err != nil {
			return out, fmt.Errorf("%s 외부: %v", k.name, err)
		}
		fpI, pathI, tpubI, err := parseKeyOrigin(in[0])
		if err != nil {
			return out, fmt.Errorf("%s 내부: %v", k.name, err)
		}
		if fpE != fpI || pathE != pathI || tpubE != tpubI {
			return out, fmt.Errorf("%s: 외부와 내부 descriptor의 키 출처나 tpub이 다르다", k.name)
		}
		if pathE != k.path {
			return out, fmt.Errorf("%s: 경로 %s, %s를 기대함", k.name, pathE, k.path)
		}
		if !strings.Contains(ext[0], "/0/*") || !strings.Contains(in[0], "/1/*") {
			return out, fmt.Errorf("%s: 주소 체인 경로(/0/*, /1/*)가 맞지 않는다", k.name)
		}
		reg, err := convertTpub(tpubE, k.toVer)
		if err != nil {
			return out, fmt.Errorf("%s: %v", k.name, err)
		}
		out[i] = &TestAccount{Name: k.name, Label: k.label, ScriptType: k.scriptType,
			Fingerprint: fpE, Path: pathE, Tpub: tpubE, RegKey: reg, ExtDesc: ext[0], IntDesc: in[0]}
	}
	return out, nil
}

func parseKeyOrigin(desc string) (fp, path, tpub string, err error) {
	m := keyOriginRe.FindStringSubmatch(desc)
	if m == nil {
		return "", "", "", fmt.Errorf("키 출처와 tpub을 읽지 못했다")
	}
	p := strings.ReplaceAll(strings.TrimPrefix(m[2], "/"), "'", "h")
	return strings.ToLower(m[1]), p, m[3], nil
}

// Prep은 준비 결과를 처음 부를 때 읽어 캐시한다.
func (e *Env) Prep() (*Prep, error) {
	if e.prep != nil {
		return e.prep, nil
	}
	accts, err := LoadSignerAccounts(e.CLI)
	if err != nil {
		return nil, err
	}
	e.prep = &Prep{Accounts: accts, addrs: map[string]string{}}
	return e.prep, nil
}

// EnsureWallets는 세 지갑이 열려 있게 한다. 열려 있지 않으면 열고, 없으면 만든다.
func EnsureWallets(c *CLI) error {
	var loaded []string
	if err := c.JSON(CallOpts{}, &loaded, "listwallets"); err != nil {
		return err
	}
	var dir struct {
		Wallets []struct {
			Name string `json:"name"`
		} `json:"wallets"`
	}
	if err := c.JSON(CallOpts{}, &dir, "listwalletdir"); err != nil {
		return err
	}
	has := func(list []string, n string) bool {
		for _, x := range list {
			if x == n {
				return true
			}
		}
		return false
	}
	var inDir []string
	for _, w := range dir.Wallets {
		inDir = append(inDir, w.Name)
	}
	for _, name := range []string{WalletMiner, WalletSigner, WalletAnswer} {
		switch {
		case has(loaded, name):
		case has(inDir, name):
			if _, err := c.Call("loadwallet", name); err != nil {
				return err
			}
		case name == WalletAnswer:
			if _, err := c.NamedCall("", "createwallet", "wallet_name=answer", "disable_private_keys=true", "blank=true"); err != nil {
				return err
			}
		default:
			if _, err := c.Call("createwallet", name); err != nil {
				return err
			}
		}
	}
	return nil
}

// Addrs는 deriveaddresses로 [from, to] 범위 주소를 얻고 캐시한다.
func (p *Prep) Addrs(c *CLI, acct, chain, from, to int) ([]string, error) {
	if from < 0 || to < from {
		return nil, fmt.Errorf("범위가 잘못됐다: [%d,%d]", from, to)
	}
	key := func(n int) string { return fmt.Sprintf("%d/%d/%d", acct, chain, n) }
	missing := false
	for n := from; n <= to; n++ {
		if _, ok := p.addrs[key(n)]; !ok {
			missing = true
			break
		}
	}
	if missing {
		var list []string
		rng := fmt.Sprintf("[%d,%d]", from, to)
		if err := c.JSON(CallOpts{}, &list, "deriveaddresses", p.Accounts[acct].Desc(chain), rng); err != nil {
			return nil, err
		}
		if len(list) != to-from+1 {
			return nil, fmt.Errorf("deriveaddresses가 %d개를 돌려줬다, %d개를 기대함", len(list), to-from+1)
		}
		for i, a := range list {
			p.addrs[key(from+i)] = a
		}
	}
	out := make([]string, 0, to-from+1)
	for n := from; n <= to; n++ {
		out = append(out, p.addrs[key(n)])
	}
	return out, nil
}

// Addr는 시험 주소 addr(계정, 주소 체인, 번호)다.
func (p *Prep) Addr(c *CLI, acct, chain, n int) (string, error) {
	l, err := p.Addrs(c, acct, chain, n, n)
	if err != nil {
		return "", err
	}
	return l[0], nil
}

type importReq struct {
	Desc      string `json:"desc"`
	Range     [2]int `json:"range"`
	Timestamp int    `json:"timestamp"`
	Active    bool   `json:"active"`
	Internal  bool   `json:"internal"`
}

// ImportAnswerDescriptors는 정답 지갑에 없거나 범위 끝이 2999보다 작은 descriptor만 넣는다.
func ImportAnswerDescriptors(c *CLI, accts [3]*TestAccount) error {
	ds, err := c.listDescriptors(WalletAnswer)
	if err != nil {
		return err
	}
	have := map[string]int64{}
	for _, d := range ds {
		have[d.Desc] = d.rangeEnd()
	}
	var reqs []importReq
	for _, a := range accts {
		for _, ch := range []int{ChainExternal, ChainInternal} {
			d := a.Desc(ch)
			if end, ok := have[d]; ok && end >= answerRangeEnd {
				continue
			}
			reqs = append(reqs, importReq{Desc: d, Range: [2]int{0, answerRangeEnd}, Timestamp: 0, Active: true, Internal: ch == ChainInternal})
		}
	}
	if len(reqs) == 0 {
		return nil
	}
	b, err := json.Marshal(reqs)
	if err != nil {
		return err
	}
	var res []struct {
		Success bool `json:"success"`
		Error   struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := c.JSON(CallOpts{Wallet: WalletAnswer}, &res, "importdescriptors", string(b)); err != nil {
		return err
	}
	if len(res) != len(reqs) {
		return fmt.Errorf("importdescriptors 결과 %d개, %d개를 기대함", len(res), len(reqs))
	}
	for i, r := range res {
		if !r.Success {
			return fmt.Errorf("importdescriptors %d번째 실패: %s", i, r.Error.Message)
		}
	}
	return nil
}

// GenerateBlocks는 miner 지갑 주소로 블록 n개를 만든다.
func GenerateBlocks(c *CLI, n int) error {
	_, err := GenerateBlockHashes(c, n)
	return err
}

// GenerateBlockHashes는 블록 n개를 만들고 블록 해시 목록을 돌려준다.
func GenerateBlockHashes(c *CLI, n int) ([]string, error) {
	addr, err := c.WalletCall(WalletMiner, "getnewaddress")
	if err != nil {
		return nil, err
	}
	var hashes []string
	if err := c.JSON(CallOpts{}, &hashes, "generatetoaddress", strconv.Itoa(n), addr); err != nil {
		return nil, err
	}
	return hashes, nil
}

// EnsureMinerBalance는 miner의 mine.trusted가 20 BTC보다 적으면 블록 101개를 만든다.
func EnsureMinerBalance(c *CLI) error {
	var res struct {
		Mine struct {
			Trusted json.Number `json:"trusted"`
		} `json:"mine"`
	}
	if err := c.JSON(CallOpts{Wallet: WalletMiner}, &res, "getbalances"); err != nil {
		return err
	}
	sats, err := parseBTC(res.Mine.Trusted.String())
	if err != nil {
		return err
	}
	if sats < 20*satsPerBTC {
		return GenerateBlocks(c, 101)
	}
	return nil
}

// UTXO는 지갑 listunspent의 한 줄이다.
type UTXO struct {
	Txid    string
	Vout    int
	Address string
	Sats    int64
	Desc    string
}

// ListUnspent는 지갑의 listunspent(확정, 기본 인자)를 읽는다.
func ListUnspent(c *CLI, wallet string) ([]UTXO, error) {
	var raw []struct {
		Txid    string      `json:"txid"`
		Vout    int         `json:"vout"`
		Address string      `json:"address"`
		Amount  json.Number `json:"amount"`
		Desc    string      `json:"desc"`
	}
	if err := c.JSON(CallOpts{Wallet: wallet}, &raw, "listunspent"); err != nil {
		return nil, err
	}
	out := make([]UTXO, 0, len(raw))
	for _, r := range raw {
		s, err := parseBTC(r.Amount.String())
		if err != nil {
			return nil, err
		}
		out = append(out, UTXO{r.Txid, r.Vout, r.Address, s, r.Desc})
	}
	return out, nil
}

// PickA1Utxo는 7.2절 규칙으로 쓸 UTXO를 고른다: A1의 입금 주소 0번, 1번이거나
// A1 잔돈 주소인 확정 UTXO 가운데 금액이 가장 큰 것(같으면 txid, vout 순).
func (p *Prep) PickA1Utxo(c *CLI) (UTXO, error) {
	a1 := p.Accounts[A1]
	deposit, err := p.Addrs(c, A1, ChainExternal, 0, 1)
	if err != nil {
		return UTXO{}, err
	}
	changePrefix := "[" + a1.Fingerprint + "/84h/1h/0h/1/"
	list, err := ListUnspent(c, WalletSigner)
	if err != nil {
		return UTXO{}, err
	}
	var cands []UTXO
	for _, u := range list {
		d := strings.ReplaceAll(u.Desc, "'", "h")
		isChange := strings.Contains(d, changePrefix)
		if u.Address == deposit[0] || u.Address == deposit[1] || isChange {
			cands = append(cands, u)
		}
	}
	if len(cands) == 0 {
		return UTXO{}, fmt.Errorf("쓸 A1 UTXO가 없다")
	}
	sort.Slice(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.Sats != b.Sats {
			return a.Sats > b.Sats
		}
		if a.Txid != b.Txid {
			return a.Txid < b.Txid
		}
		return a.Vout < b.Vout
	})
	return cands[0], nil
}

// SignerSend는 signer에서 addr로 sats를 보낸다. utxo가 nil이면 PickA1Utxo로 고른다.
// 쓴 UTXO와 txid를 돌려준다.
func (p *Prep) SignerSend(c *CLI, addr string, sats int64, utxo *UTXO) (string, UTXO, error) {
	var u UTXO
	if utxo != nil {
		u = *utxo
	} else {
		var err error
		if u, err = p.PickA1Utxo(c); err != nil {
			return "", u, err
		}
	}
	qa, _ := json.Marshal(addr)
	outputs := fmt.Sprintf(`outputs={%s:%s}`, qa, formatBTC(sats))
	options := fmt.Sprintf(`options={"inputs":[{"txid":%q,"vout":%d}],"add_inputs":false,"change_type":"bech32"}`, u.Txid, u.Vout)
	var res struct {
		Complete bool   `json:"complete"`
		Txid     string `json:"txid"`
	}
	err := c.JSON(CallOpts{Wallet: WalletSigner, Named: true}, &res, "send", outputs, "fee_rate="+feeRate, options)
	if err != nil {
		return "", u, err
	}
	if !res.Complete || res.Txid == "" {
		return "", u, fmt.Errorf("send가 끝나지 않았다(complete=%v, txid=%q)", res.Complete, res.Txid)
	}
	return res.Txid, u, nil
}

// Payment는 sendmany의 한 출력이다.
type Payment struct {
	Addr string
	Sats int64
}

// MinerSendMany는 miner에서 sendmany 한 번으로 보낸다(fee_rate=2).
func MinerSendMany(c *CLI, pays []Payment) (string, error) {
	var sb strings.Builder
	sb.WriteString("amounts={")
	for i, p := range pays {
		if i > 0 {
			sb.WriteByte(',')
		}
		qa, _ := json.Marshal(p.Addr)
		fmt.Fprintf(&sb, "%s:%s", qa, formatBTC(p.Sats))
	}
	sb.WriteString("}")
	out, err := c.NamedCall(WalletMiner, "sendmany", sb.String(), "fee_rate="+feeRate)
	if err != nil {
		return "", err
	}
	return strings.Trim(out, `"`), nil
}

// MinerSendToAddress는 miner에서 sendtoaddress로 보낸다(fee_rate=2).
func MinerSendToAddress(c *CLI, addr string, sats int64) (string, error) {
	out, err := c.NamedCall(WalletMiner, "sendtoaddress", "address="+addr, "amount="+formatBTC(sats), "fee_rate="+feeRate)
	if err != nil {
		return "", err
	}
	return strings.Trim(out, `"`), nil
}
