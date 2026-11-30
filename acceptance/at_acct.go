package main

import (
	"encoding/binary"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// 7.5절 ACCT 표: 계정 등록.
//
// 출력 규칙: 실패 문구에는 상태 코드, Location, 번호만 쓰고 응답 본문 전체를 붙이지 않는다.
// 앞 영역(AT-AUTH-10)이 남긴 로그인 세션 쿠키를 쓴다. 등록한 A1~A3의 ID는 Env.AccountIDs에 둔다.

func init() {
	register(Test{"AT-ACCT-01", "ACCT", "A1을 등록한다(7.2절 표)", atAcct01})
	register(Test{"AT-ACCT-02", "ACCT", "A1을 등록한 직후 A2(upub)와 A3(tpub)을 등록한다", atAcct02})
	register(Test{"AT-ACCT-03", "ACCT", "xpub 칸에 A1의 tpub 버전을 tprv, uprv, vprv, xprv, yprv, zprv로 바꾼 문자열을 하나씩 넣는다", atAcct03})
	register(Test{"AT-ACCT-04", "ACCT", "xpub 칸에 영문 낱말 12개, 첫 글자만 대문자로 바꾼 같은 12낱말, 한글 낱말 12개, WIF 꼴 문자열, 16진수 64자, A1의 키 출처를 앞에 붙인 tprv 꼴을 넣는다. label 칸에 영문 12낱말과 한글 12낱말을 넣는다", atAcct04})
	register(Test{"AT-ACCT-05", "ACCT", "A1의 키를 xpub, ypub, zpub 버전으로 바꿔 넣는다. vpub을 legacy로, upub을 native_segwit으로 넣는다", atAcct05})
	register(Test{"AT-ACCT-06", "ACCT", "A1을 tpub 꼴로 다시 등록한다", atAcct06})
	register(Test{"AT-ACCT-07", "ACCT", "지문 xyz12345, 경로 84h/1h(단계 부족), 경로 84h/1h/1h(마지막 단계가 자식 번호와 다름)", atAcct07})
	register(Test{"AT-ACCT-08", "ACCT", "A3을 지운 뒤 다시 등록한다", atAcct08})
}

var accountLocRe = regexp.MustCompile(`^/accounts/([1-9][0-9]*)$`)

// accountForm은 6.4.1절의 필드를 담은 폼이다. xpub 칸에는 key를 넣는다.
func accountForm(a *TestAccount, key string) url.Values {
	return url.Values{
		"label":       {a.Label},
		"script_type": {a.ScriptType},
		"xpub":        {key},
		"fingerprint": {a.Fingerprint},
		"path":        {a.Path},
	}
}

// postAccount는 로그인 세션 쿠키와 같은 출처 헤더로 POST /accounts를 보낸다. 리디렉션은 따라가지 않는다.
func postAccount(e *Env, form url.Values) (*Response, error) {
	origin, err := originOf(e.Cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("-url에서 출처를 계산하지 못했다")
	}
	return e.HTTP.PostFormWith("/accounts", form, map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"})
}

// registerAccount는 시험 계정 acct(A1~A3)를 등록 꼴(RegKey)로 등록하고,
// 303 /accounts/{id}이면 id를 Env.AccountIDs[acct]에 저장해 돌려준다.
// 판정에 어긋나면 사람이 읽을 문구를 오류로 돌려준다.
func registerAccount(e *Env, acct int) (int64, error) {
	p, err := e.Prep()
	if err != nil {
		return 0, fmt.Errorf("시험 계정 준비: %v", err)
	}
	a := p.Accounts[acct]
	r, err := postAccount(e, accountForm(a, a.RegKey))
	if err != nil {
		return 0, fmt.Errorf("%s 등록 요청 실패: %s", a.Name, describeNetErr(err))
	}
	return judgeRegistered(e, acct, a.Name, r)
}

func judgeRegistered(e *Env, acct int, name string, r *Response) (int64, error) {
	if r.Status != 303 {
		return 0, fmt.Errorf("%s 등록: 응답 상태 %d, 303을 기대함", name, r.Status)
	}
	m := accountLocRe.FindStringSubmatch(r.Location())
	if m == nil {
		return 0, fmt.Errorf("%s 등록: Location이 %q, /accounts/{id}(id는 양의 정수)를 기대함", name, r.Location())
	}
	id, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("%s 등록: Location의 id %q가 양의 정수가 아니다", name, m[1])
	}
	e.AccountIDs[acct] = id
	return id, nil
}

// accountCount는 GET /api/accounts의 accounts 배열 길이다.
func accountCount(e *Env) (int, error) {
	var res struct {
		Accounts []map[string]any `json:"accounts"`
	}
	if err := e.HTTP.GetJSON("/api/accounts", &res); err != nil {
		return 0, fmt.Errorf("GET /api/accounts 실패: %v", err)
	}
	return len(res.Accounts), nil
}

// AccountObj는 계정 객체에서 ACCT 영역이 보는 필드다.
type AccountObj struct {
	ID                int64  `json:"id"`
	Label             string `json:"label"`
	ScriptType        string `json:"script_type"`
	Xpub              string `json:"xpub"`
	MasterFingerprint string `json:"master_fingerprint"`
	AccountPath       string `json:"account_path"`
	Descriptors       struct {
		External string `json:"external"`
		Internal string `json:"internal"`
	} `json:"descriptors"`
}

func getAccount(e *Env, id int64) (*AccountObj, error) {
	var a AccountObj
	if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d", id), &a); err != nil {
		return nil, err
	}
	return &a, nil
}

// AddrRow는 /addresses의 한 줄이다.
type AddrRow struct {
	Index   int    `json:"index"`
	Address string `json:"address"`
}

// accountAddresses는 /api/accounts/{id}/addresses?branch=b를 읽는다. 응답의 branch가 요청과 같은지도 본다.
func accountAddresses(e *Env, id int64, branch int) ([]AddrRow, error) {
	var res struct {
		Branch    int       `json:"branch"`
		Addresses []AddrRow `json:"addresses"`
	}
	path := fmt.Sprintf("/api/accounts/%d/addresses?branch=%d", id, branch)
	if err := e.HTTP.GetJSON(path, &res); err != nil {
		return nil, err
	}
	if res.Branch != branch {
		return nil, fmt.Errorf("GET %s: 응답의 branch가 %d, %d를 기대함", path, res.Branch, branch)
	}
	return res.Addresses, nil
}

// firstAddress는 branch 0의 index 0 주소를 돌려준다.
func firstAddress(e *Env, id int64) (string, error) {
	rows, err := accountAddresses(e, id, 0)
	if err != nil {
		return "", err
	}
	for _, r := range rows {
		if r.Index == 0 {
			return r.Address, nil
		}
	}
	return "", fmt.Errorf("계정 %d의 branch=0 목록에 0번 주소가 없다", id)
}

// derive는 deriveaddresses로 [from,to] 범위 주소를 얻는다.
func derive(c *CLI, desc string, from, to int) ([]string, error) {
	var list []string
	if err := c.JSON(CallOpts{}, &list, "deriveaddresses", desc, fmt.Sprintf("[%d,%d]", from, to)); err != nil {
		return nil, err
	}
	if len(list) != to-from+1 {
		return nil, fmt.Errorf("deriveaddresses가 %d개를 돌려줬다, %d개를 기대함", len(list), to-from+1)
	}
	return list, nil
}

func sameList(a, b []string) int {
	if len(a) != len(b) {
		return -1
	}
	for i := range a {
		if a[i] != b[i] {
			return i
		}
	}
	return -2
}

func atAcct01(e *Env) Result {
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	a1 := p.Accounts[A1]
	id, err := registerAccount(e, A1)
	if err != nil {
		return Fail("%v", err)
	}
	// 0번 주소
	first, err := firstAddress(e, id)
	if err != nil {
		return Fail("%v", err)
	}
	want, err := p.Addr(e.CLI, A1, ChainExternal, 0)
	if err != nil {
		return Fail("%v", err)
	}
	if first != want {
		return Fail("계정 %d의 0번 주소가 addr(wpkh,0,0)과 다르다(앱 %s, 기대 %s)", id, first, want)
	}
	// 두 주소 체인 0~9번
	for branch := 0; branch <= 1; branch++ {
		rows, err := accountAddresses(e, id, branch)
		if err != nil {
			return Fail("%v", err)
		}
		seen := map[int]string{}
		for _, r := range rows {
			if _, dup := seen[r.Index]; dup {
				return Fail("branch=%d 목록에 index %d가 두 번 이상 있다", branch, r.Index)
			}
			seen[r.Index] = r.Address
		}
		exp, err := derive(e.CLI, a1.Desc(branch), 0, 9)
		if err != nil {
			return Fail("deriveaddresses(A1 주소 체인 %d): %v", branch, err)
		}
		for n := 0; n <= 9; n++ {
			got, ok := seen[n]
			if !ok {
				return Fail("branch=%d 목록에 index %d가 없다", branch, n)
			}
			if got != exp[n] {
				return Fail("branch=%d의 %d번 주소가 deriveaddresses 결과와 다르다(앱 %s, 기대 %s)", branch, n, got, exp[n])
			}
		}
	}
	// 계정 객체
	acct, err := getAccount(e, id)
	if err != nil {
		return Fail("%v", err)
	}
	pl, err := base58CheckDecode(acct.Xpub)
	if err != nil || len(pl) != 78 {
		return Fail("계정 객체의 xpub이 base58check 78바이트가 아니다")
	}
	if v := binary.BigEndian.Uint32(pl[:4]); v != verTpub {
		return Fail("계정 객체의 xpub 버전이 %08x, %08x(tpub)를 기대함", v, verTpub)
	}
	if acct.Xpub != a1.Tpub {
		return Fail("계정 객체의 xpub이 A1의 tpub과 다르다")
	}
	// 정답 지갑 descriptor와 비교
	ds, err := e.CLI.listDescriptors(WalletAnswer)
	if err != nil {
		return Fail("정답 지갑 listdescriptors: %v", err)
	}
	for _, br := range []struct {
		chain int
		name  string
		desc  string
	}{{ChainExternal, "external", acct.Descriptors.External}, {ChainInternal, "internal", acct.Descriptors.Internal}} {
		var ansDesc []string
		for _, d := range ds {
			if strings.HasPrefix(d.Desc, "wpkh(") && d.Internal == (br.chain == ChainInternal) {
				ansDesc = append(ansDesc, d.Desc)
			}
		}
		if len(ansDesc) != 1 {
			return Fail("정답 지갑에 주소 체인 %d의 wpkh descriptor가 %d개다, 1개를 기대함", br.chain, len(ansDesc))
		}
		if br.desc == "" {
			return Fail("계정 객체의 descriptors.%s가 비었다", br.name)
		}
		got, err := derive(e.CLI, br.desc, 0, 19)
		if err != nil {
			return Fail("계정 객체 descriptors.%s의 deriveaddresses: %v", br.name, err)
		}
		exp, err := derive(e.CLI, ansDesc[0], 0, 19)
		if err != nil {
			return Fail("정답 지갑 주소 체인 %d의 deriveaddresses: %v", br.chain, err)
		}
		if i := sameList(got, exp); i != -2 {
			return Fail("descriptors.%s의 0~19번 주소가 정답 지갑과 다르다(어긋난 번호 %d)", br.name, i)
		}
		// 키 출처
		o1 := "[" + strings.ToLower(a1.Fingerprint) + "/84h/1h/0h]"
		o2 := "[" + strings.ToLower(a1.Fingerprint) + "/84'/1'/0']"
		if !strings.Contains(br.desc, o1) && !strings.Contains(br.desc, o2) {
			return Fail("descriptors.%s에 키 출처 %s가 없다", br.name, o1)
		}
	}
	return Pass()
}

func atAcct02(e *Env) Result {
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	for _, t := range []struct {
		acct int
		kind string
	}{{A2, "sh"}, {A3, "pkh"}} {
		name := p.Accounts[t.acct].Name
		id, err := registerAccount(e, t.acct)
		if err != nil {
			return Fail("%v", err)
		}
		first, err := firstAddress(e, id)
		if err != nil {
			return Fail("%v", err)
		}
		want, err := p.Addr(e.CLI, t.acct, ChainExternal, 0)
		if err != nil {
			return Fail("%v", err)
		}
		if first != want {
			return Fail("%s(계정 %d)의 0번 주소가 addr(%s,0,0)과 다르다(앱 %s, 기대 %s)", name, id, t.kind, first, want)
		}
	}
	return Pass()
}

// ---- AT-ACCT-03~05: 거부 ----
//
// 비밀값 출력 금지: 넣은 문자열은 실패 문구, 로그, 오류 어디에도 쓰지 않고 이름표와 상태 코드만 쓴다.
// 응답 본문은 실패 문구에 붙이지 않는다.

// leaks는 응답 본문과 헤더에 secret(그대로, URL 인코딩, HTML 이스케이프 꼴)이 있는지 본다.
func leaks(r *Response, secret string) bool {
	var sb strings.Builder
	sb.Write(r.Body)
	for k, vs := range r.Header {
		sb.WriteString(k)
		for _, v := range vs {
			sb.WriteString(v)
		}
	}
	all := sb.String()
	for _, f := range []string{secret, url.QueryEscape(secret), html.EscapeString(secret)} {
		if strings.Contains(all, f) {
			return true
		}
	}
	return strings.Contains(html.UnescapeString(all), secret)
}

// rejectBatch는 입력마다 400, #form-error, 응답에 넣은 문자열 없음, 계정 수 그대로(3)를 본다.
func rejectBatch(e *Env, cases []rejectCase) Result {
	base, err := accountCount(e)
	if err != nil {
		return Fail("%v", err)
	}
	if base != 3 {
		return Fail("시작 전 계정 수가 %d, 3을 기대함(AT-ACCT-01, AT-ACCT-02가 먼저 통과해야 한다)", base)
	}
	var bad []string
	for _, c := range cases {
		r, err := postAccount(e, c.form)
		if err != nil {
			return Fail("%s: 요청 실패: %s", c.name, describeNetErr(err))
		}
		if r.Status != 400 {
			bad = append(bad, fmt.Sprintf("%s: 응답 상태 %d, 400을 기대함", c.name, r.Status))
		}
		if !hasFormError(r.Text()) {
			bad = append(bad, fmt.Sprintf("%s: 응답에 <div id=\"form-error\" role=\"alert\">가 없다", c.name))
		}
		for _, s := range c.secrets {
			if leaks(r, s) {
				bad = append(bad, fmt.Sprintf("%s: 응답에 넣은 문자열이 남아 있다", c.name))
				break
			}
		}
		n, err := accountCount(e)
		if err != nil {
			return Fail("%s: %v", c.name, err)
		}
		if n != base {
			bad = append(bad, fmt.Sprintf("%s: 등록 뒤 계정 수가 %d, %d 그대로를 기대함", c.name, n, base))
		}
	}
	return failIf(bad)
}

type rejectCase struct {
	name    string
	form    url.Values
	secrets []string
}

func atAcct03(e *Env) Result {
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	a1 := p.Accounts[A1]
	var cases []rejectCase
	for _, v := range []struct {
		name string
		ver  uint32
	}{{"tprv 꼴", verTprv}, {"uprv 꼴", verUprv}, {"vprv 꼴", verVprv}, {"xprv 꼴", verXprv}, {"yprv 꼴", verYprv}, {"zprv 꼴", verZprv}} {
		k, err := setExtKeyVersion(a1.Tpub, v.ver)
		if err != nil {
			return Fail("%s를 만들지 못했다", v.name)
		}
		cases = append(cases, rejectCase{v.name, accountForm(a1, k), []string{k}})
	}
	return rejectBatch(e, cases)
}

const words12En = "alpha bravo charlie delta echo foxtrot golf hotel india juliet kilo lima"

// labelWords12En은 label 칸에 넣는 영문 12낱말이다. 공백 하나로 이은 길이가 60자 이하이고
// 낱말마다 영문자 1~8자라서 6.4.1절의 길이 상한에 먼저 걸리지 않고 6.4.4절 니모닉 판정에 걸린다.
const labelWords12En = "ant bee cat dog elk fox gnu hen ibis jay kiwi lynx"
const words12Ko = "사과 바다 하늘 구름 나무 바람 강물 들판 노을 별빛 햇살 이슬"

func capitalizeWords(s string) string {
	w := strings.Fields(s)
	for i := range w {
		w[i] = strings.ToUpper(w[i][:1]) + w[i][1:]
	}
	return strings.Join(w, " ")
}

func atAcct04(e *Env) Result {
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	a1 := p.Accounts[A1]
	tprv, err := setExtKeyVersion(a1.Tpub, verTprv)
	if err != nil {
		return Fail("tprv 꼴을 만들지 못했다")
	}
	var cases []rejectCase
	for _, x := range []struct{ name, val string }{
		{"영문 12낱말(xpub)", words12En},
		{"대문자 첫 글자 영문 12낱말(xpub)", capitalizeWords(words12En)},
		{"한글 12낱말(xpub)", words12Ko},
		{"WIF 꼴(xpub)", "c" + strings.Repeat("1", 51)},
		{"16진수 64자(xpub)", strings.Repeat("0123456789abcdef", 4)},
		{"키 출처를 붙인 tprv 꼴(xpub)", "[" + a1.Fingerprint + "/84h/1h/0h]" + tprv},
	} {
		secrets := []string{x.val}
		if strings.HasSuffix(x.val, tprv) {
			secrets = append(secrets, tprv)
		}
		cases = append(cases, rejectCase{x.name, accountForm(a1, x.val), secrets})
	}
	// label만 아니면 등록이 성공할 값: A1의 tpub, nested_segwit, A1의 지문과 경로(6.4.5절, 6.4.7절)
	for _, x := range []struct{ name, val string }{
		{"영문 12낱말(label)", labelWords12En},
		{"한글 12낱말(label)", words12Ko},
	} {
		f := accountForm(a1, a1.Tpub)
		f.Set("script_type", "nested_segwit")
		f.Set("label", x.val)
		cases = append(cases, rejectCase{x.name, f, []string{x.val}})
	}
	return rejectBatch(e, cases)
}

func atAcct05(e *Env) Result {
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	a1, a2 := p.Accounts[A1], p.Accounts[A2]
	var bad []string
	for _, c := range []struct {
		name, script string
		ver          uint32
		acct         *TestAccount
		noDupMsg     bool
	}{
		{"xpub, native_segwit", "native_segwit", verXpub, a1, false},
		{"ypub, nested_segwit", "nested_segwit", verYpub, a1, false},
		{"zpub, native_segwit", "native_segwit", verZpub, a1, false},
		// 이 시점의 등록은 A1 native, A2 nested, A3 legacy다. A1의 키는 legacy로 등록돼 있지 않다.
		{"vpub, legacy", "legacy", verVpub, a1, true},
		// A1의 키는 native_segwit으로 등록돼 있어 중복에 걸리므로, nested로만 등록된 A2의 키를 쓴다.
		{"upub, native_segwit", "native_segwit", verUpub, a2, true},
	} {
		k, err := setExtKeyVersion(c.acct.Tpub, c.ver)
		if err != nil {
			return Fail("%s 키를 만들지 못했다", c.name)
		}
		f := accountForm(c.acct, k)
		f.Set("script_type", c.script)
		r, err := postAccount(e, f)
		if err != nil {
			return Fail("%s: 요청 실패: %s", c.name, describeNetErr(err))
		}
		if r.Status != 400 {
			bad = append(bad, fmt.Sprintf("%s: 응답 상태 %d, 400을 기대함", c.name, r.Status))
		}
		if c.noDupMsg && strings.Contains(r.Text(), "이미 등록한 계정이다") {
			bad = append(bad, fmt.Sprintf("%s: 응답에 중복 등록 문구가 있다(주소 종류 검사가 아니라 중복 검사에 걸렸다)", c.name))
		}
	}
	return failIf(bad)
}

func atAcct06(e *Env) Result {
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	a1 := p.Accounts[A1]
	base, err := accountCount(e)
	if err != nil {
		return Fail("%v", err)
	}
	if base != 3 {
		return Fail("시작 전 계정 수가 %d, 3을 기대함(AT-ACCT-01, AT-ACCT-02가 먼저 통과해야 한다)", base)
	}
	f := accountForm(a1, a1.Tpub)
	f.Set("script_type", "native_segwit")
	f.Set("path", "84h/1h/0h")
	r, err := postAccount(e, f)
	if err != nil {
		return Fail("요청 실패: %s", describeNetErr(err))
	}
	var bad []string
	if r.Status != 400 {
		bad = append(bad, fmt.Sprintf("A1 다시 등록: 응답 상태 %d, 400을 기대함", r.Status))
	}
	n, err := accountCount(e)
	if err != nil {
		return Fail("%v", err)
	}
	if n != base {
		bad = append(bad, fmt.Sprintf("다시 등록 뒤 계정 수가 %d, %d 그대로를 기대함", n, base))
	}
	return failIf(bad)
}

// atAcct07은 키 출처만 어긋나게 한다. 나머지 칸은 키 출처 검사가 없으면 등록이 성공할 값이다:
// A1의 tpub, legacy(같은 키를 다른 주소 종류로 넣는 것은 6.4.7절이 받는다), A1과 다른 label.
func atAcct07(e *Env) Result {
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	a1 := p.Accounts[A1]
	var bad []string
	for _, c := range []struct{ name, fp, path string }{
		{"지문 xyz12345", "xyz12345", "84h/1h/0h"},
		{"경로 84h/1h(단계 부족)", a1.Fingerprint, "84h/1h"},
		{"경로 84h/1h/1h(마지막 단계 불일치)", a1.Fingerprint, "84h/1h/1h"},
	} {
		f := accountForm(a1, a1.Tpub)
		f.Set("script_type", "legacy")
		f.Set("label", "시험 키출처")
		f.Set("fingerprint", c.fp)
		f.Set("path", c.path)
		r, err := postAccount(e, f)
		if err != nil {
			return Fail("%s: 요청 실패: %s", c.name, describeNetErr(err))
		}
		if r.Status != 400 {
			bad = append(bad, fmt.Sprintf("%s: 응답 상태 %d, 400을 기대함", c.name, r.Status))
		}
	}
	return failIf(bad)
}

func atAcct08(e *Env) Result {
	oldID := e.AccountIDs[A3]
	if oldID <= 0 {
		return Fail("A3의 ID가 없다(AT-ACCT-02가 먼저 통과해야 한다)")
	}
	origin, err := originOf(e.Cfg.URL)
	if err != nil {
		return Fail("-url에서 출처를 계산하지 못했다")
	}
	r, err := e.HTTP.PostFormWith(fmt.Sprintf("/accounts/%d/delete", oldID), url.Values{}, map[string]string{"Origin": origin, "Sec-Fetch-Site": "same-origin"})
	if err != nil {
		return Fail("지우기 요청 실패: %s", describeNetErr(err))
	}
	if r.Status != 303 {
		return Fail("지우기: 응답 상태 %d, 303을 기대함", r.Status)
	}
	if r.Location() != "/" {
		return Fail("지우기: Location이 %q, /를 기대함", r.Location())
	}
	var bad []string
	for _, path := range []string{fmt.Sprintf("/api/accounts/%d", oldID), fmt.Sprintf("/accounts/%d", oldID)} {
		g, err := e.HTTP.Get(path)
		if err != nil {
			return Fail("GET %s 실패: %s", path, describeNetErr(err))
		}
		if g.Status != 404 {
			bad = append(bad, fmt.Sprintf("GET %s: 응답 상태 %d, 404를 기대함", path, g.Status))
		}
	}
	newID, err := registerAccount(e, A3)
	if err != nil {
		bad = append(bad, fmt.Sprintf("다시 등록: %v", err))
	} else if newID == oldID {
		bad = append(bad, fmt.Sprintf("다시 등록: 새 ID %d가 지운 ID %d와 같다(한 번 쓴 ID를 다시 쓰지 않아야 한다)", newID, oldID))
	}
	return failIf(bad)
}
