package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// 7.5절 SECRET 표: AT-SECRET-01~03. 니모닉과 개인 키를 받는 입력, 저장, 로그가 없음.
//
// 출력 규칙: 실패 문구에는 칸 이름, 값의 종류, 상태 코드, 경로만 쓴다. 넣은 값, 응답 본문,
// 세션 토큰, RPC 비밀번호를 찍지 않는다. 확장 개인 키는 시험용 서명 지갑의 공개 descriptor에서 읽은
// tpub의 버전 바이트를 바꿔 실행 중에 만든다(저장소에 글자로 두지 않는다).
// 출력은 테스트마다 한 줄이다(7.1.4절). 러너는 PASS 줄에 글을 덧붙이지 않으므로 경로 목록과 수를 따로 찍지 않는다.
//
// PRD가 정하지 않아 고른 것:
//   - AT-SECRET-01의 RPC username 칸은 password에 ACCEPTANCE_RPC_PASS를 함께 보낸다(저장된 비밀번호 상태에 기대지 않으려고).
//   - 레거시 계정의 /send, /send/split, /send/merge GET은 400만 받는다(2.1절). 레거시의 /api/fee-rate는 PRD가 정하지 않아 200이나 400을 받는다.
//   - 합칠 UTXO가 모자라면 있는 만큼만 URL에 넣는다. 레거시 계정은 UTXO가 없어도 split, merge를 utxo 없이 연다.

func init() {
	register(Test{"AT-SECRET-01", "SECRET", "확장 개인 키, 영문 12낱말, 한글 12낱말을 아홉 칸에 하나씩 넣는다", atSecret01})
	register(Test{"AT-SECRET-02", "SECRET", "로그인한 모든 화면의 input, textarea name에 비밀값 이름이 없다", atSecret02})
	register(Test{"AT-SECRET-03", "SECRET", "로그인한 모든 화면과 API 응답에 ACCEPTANCE_RPC_PASS가 없다", atSecret03})
}

// ---- HTML 읽기 ----

// atSecretBadNames는 input, textarea의 name에 들어 있으면 안 되는 이름 조각이다(대소문자 무관).
var atSecretBadNames = []string{"mnemonic", "seed", "xprv", "private", "passphrase"}

var (
	// 주석, script, style을 왼쪽부터 한 번에 지운다. 먼저 시작하는 쪽이 이긴다(script 본문 안의 "<!--"는 주석이 아니다).
	// 태그 이름 뒤는 공백, '/', '>'만 받는다(<script-x> 같은 사용자 정의 요소는 아니다).
	atSecretSkipRe    = regexp.MustCompile(`(?is)<!--.*?(?:-->|$)|<script[\s/>].*?(?:</script\s*>|$)|<style[\s/>].*?(?:</style\s*>|$)`)
	atSecretFormTagRe = regexp.MustCompile(`(?i)<(?:input|textarea)[\s/>]`)
)

// atSecretStrip은 주석과 script, style 본문을 지운다. 그 안의 짝 없는 따옴표나 가짜 태그가 뒤의 진짜 태그를 가리지 못하게 한다.
func atSecretStrip(doc string) string {
	return atSecretSkipRe.ReplaceAllString(doc, "")
}

// atSecretTagNames는 시작 태그 하나의 name 속성을 모두(같은 이름이 거듭 나와도) 돌려준다.
func atSecretTagNames(tag string) []string {
	var out []string
	s := strings.TrimSuffix(tag[1+len(tagName(tag)):], ">")
	for _, g := range attrRe.FindAllStringSubmatch(s, -1) {
		if strings.ToLower(g[1]) == "name" {
			out = append(out, strings.TrimSpace(html.UnescapeString(g[2]+g[3]+g[4])))
		}
	}
	return out
}

// atSecretFieldNames는 문서의 <input>, <textarea> 시작 태그에서 name 속성 값을 돌려준다.
// 먼저 주석과 script, style 본문을 지운다. 지운 글에서 센 input, textarea 태그 수와 찾은 수가 다르면 ok가 거짓이다.
// 태그와 속성 이름의 대소문자, 따옴표 꼴, 줄바꿈, 따옴표 안의 '>', 문자 참조는 at_base.go의 findTags와 attrRe가 다룬다.
func atSecretFieldNames(doc string) (names []string, ok bool) {
	doc = atSecretStrip(doc)
	found := 0
	for _, name := range []string{"input", "textarea"} {
		for _, t := range findTags(doc, name) {
			found++
			names = append(names, atSecretTagNames(t)...)
		}
	}
	return names, found == len(atSecretFormTagRe.FindAllString(doc, -1))
}

// atSecretBadName은 name이 비밀값 이름 조각을 포함하면 그 조각을 돌려준다.
func atSecretBadName(name string) string {
	l := strings.ToLower(name)
	for _, b := range atSecretBadNames {
		if strings.Contains(l, b) {
			return b
		}
	}
	return ""
}

// ---- 경로 목록 ----

// atSecretEntry는 열어 볼 GET 경로 하나다.
type atSecretEntry struct {
	Path string
	API  bool  // JSON API면 참
	Want []int // 받아들이는 상태
}

// atSecretAcct는 경로를 만드는 데 필요한 계정 하나의 정보다.
type atSecretAcct struct {
	ID        int64
	Legacy    bool
	FirstAddr string
	Utxos     []string // 쓸 수 있는 확정 UTXO txid:vout (처음 둘까지)
	Drafts    []int64
}

// atSecretPaths는 5.3절의 GET 화면(api가 거짓)과 5.5절의 API(참)를 한 도우미로 만든다.
// 화면 목록은 includeAPI가 거짓이어도 같은 순서로 같게 나온다.
func atSecretPaths(accts []atSecretAcct, includeAPI bool) []atSecretEntry {
	ok := []int{200}
	okOr400 := []int{200, 400}
	var out []atSecretEntry
	add := func(p string, api bool, want []int) { out = append(out, atSecretEntry{p, api, want}) }
	for _, p := range []string{"/", "/accounts/new", "/sync", "/sync?notice=queued", "/sync?notice=already", "/node", "/settings", "/fragments/sync", "/fragments/node"} {
		add(p, false, ok)
	}
	if includeAPI {
		add("/api/status", true, ok)
		add("/api/accounts", true, ok)
		add("/api/sync/status", true, ok)
		add("/api/sync/runs", true, ok)
	}
	for _, a := range accts {
		id := strconv.FormatInt(a.ID, 10)
		base := "/accounts/" + id
		add(base, false, ok)
		add(base+"/addresses?branch=0", false, ok)
		add(base+"/addresses?branch=1", false, ok)
		add(base+"/addresses/search?q="+url.QueryEscape(a.FirstAddr), false, ok)
		add(base+"/utxos", false, ok)
		for _, k := range []string{"reused", "below-1000000", "below-500000"} {
			add(base+"/utxos/check?kind="+k, false, ok)
		}
		add(base+"/transactions", false, ok)
		for _, c := range []string{"all", "incoming", "outgoing"} {
			add(base+"/transactions?category="+c, false, ok)
		}
		sendWant := ok
		if a.Legacy {
			sendWant = []int{400}
		}
		add("/send?account="+id, false, sendWant)
		if len(a.Utxos) > 0 && !a.Legacy {
			add("/send?account="+id+"&utxo="+url.QueryEscape(a.Utxos[0]), false, sendWant)
		}
		// 레거시는 UTXO가 없어도 늘 연다(utxo 없이, 400 기대). 세그윗은 고른 UTXO가 있을 때만 split을 연다.
		if len(a.Utxos) > 0 {
			add("/send/split?account="+id+"&utxo="+url.QueryEscape(a.Utxos[0]), false, sendWant)
		} else if a.Legacy {
			add("/send/split?account="+id, false, sendWant)
		}
		merge := "/send/merge?account=" + id
		for _, u := range a.Utxos {
			merge += "&utxo=" + url.QueryEscape(u)
		}
		add(merge, false, sendWant)
		for _, d := range a.Drafts {
			add("/send/drafts/"+strconv.FormatInt(d, 10), false, ok)
		}
		if includeAPI {
			add("/api/accounts/"+id, true, ok)
			add("/api/accounts/"+id+"/addresses?branch=0", true, ok)
			add("/api/accounts/"+id+"/addresses?branch=1", true, ok)
			add("/api/accounts/"+id+"/utxos", true, ok)
			add("/api/accounts/"+id+"/transactions", true, ok)
			add("/api/accounts/"+id+"/drafts", true, ok)
			if a.Legacy {
				add("/api/fee-rate?account="+id, true, okOr400)
			} else {
				add("/api/fee-rate?account="+id, true, ok)
			}
			add("/api/sync/runs?account="+id, true, ok)
			for _, d := range a.Drafts {
				add("/api/drafts/"+strconv.FormatInt(d, 10), true, ok)
			}
		}
	}
	return out
}

func atSecretAllowed(want []int, st int) bool {
	for _, w := range want {
		if st == w {
			return true
		}
	}
	return false
}

// atSecretLoadAccts는 /api/accounts와 계정별 API에서 경로를 만들 재료를 읽는다.
func atSecretLoadAccts(e *Env) ([]atSecretAcct, error) {
	if e.HTTP.Cookie() == "" {
		return nil, fmt.Errorf("앞 영역 테스트가 남긴 세션이 없다")
	}
	var res struct {
		Accounts []struct {
			ID         int64  `json:"id"`
			ScriptType string `json:"script_type"`
		} `json:"accounts"`
	}
	if err := e.HTTP.GetJSON("/api/accounts", &res); err != nil {
		return nil, err
	}
	if len(res.Accounts) == 0 {
		return nil, fmt.Errorf("GET /api/accounts에 계정이 없다")
	}
	var out []atSecretAcct
	for _, a := range res.Accounts {
		fa, err := firstAddress(e, a.ID)
		if err != nil {
			return nil, err
		}
		us, err := atSplitUtxos(e, a.ID)
		if err != nil {
			return nil, err
		}
		var picks []string
		for _, u := range us {
			if u.free() && len(picks) < 2 {
				picks = append(picks, u.outpoint())
			}
		}
		var dl struct {
			Drafts []struct {
				ID int64 `json:"id"`
			} `json:"drafts"`
		}
		if err := e.HTTP.GetJSON(fmt.Sprintf("/api/accounts/%d/drafts", a.ID), &dl); err != nil {
			return nil, err
		}
		var ds []int64
		for _, d := range dl.Drafts {
			ds = append(ds, d.ID)
		}
		out = append(out, atSecretAcct{ID: a.ID, Legacy: a.ScriptType == "legacy", FirstAddr: fa, Utxos: picks, Drafts: ds})
	}
	return out, nil
}

// atSecretOpen은 목록의 경로를 차례로 열고 상태를 확인해 judge에 본문을 넘긴다. 실패 문구에는 경로와 상태만 쓴다.
func atSecretOpen(e *Env, entries []atSecretEntry, judge func(e atSecretEntry, r *Response) string) Result {
	var bad []string
	for _, en := range entries {
		r, err := e.HTTP.Get(en.Path)
		if err != nil {
			return Fail("GET %s: %s", en.Path, describeNetErr(err))
		}
		if !atSecretAllowed(en.Want, r.Status) {
			bad = append(bad, fmt.Sprintf("GET %s: 응답 상태 %d, %v를 기대함", en.Path, r.Status, en.Want))
			continue
		}
		if msg := judge(en, r); msg != "" {
			bad = append(bad, msg)
		}
	}
	if len(bad) > 0 {
		return failIf(bad)
	}
	return Pass()
}

func atSecret02(e *Env) Result {
	accts, err := atSecretLoadAccts(e)
	if err != nil {
		return Fail("%v", err)
	}
	entries := atSecretPaths(accts, false)
	res := atSecretOpen(e, entries, func(en atSecretEntry, r *Response) string {
		names, ok := atSecretFieldNames(r.Text())
		if !ok {
			return fmt.Sprintf("GET %s: input, textarea 태그를 모두 읽지 못했다", en.Path)
		}
		for _, n := range names {
			if b := atSecretBadName(n); b != "" {
				return fmt.Sprintf("GET %s: input, textarea의 name에 %q가 들어 있다", en.Path, b)
			}
		}
		return ""
	})
	return res
}

func atSecret03(e *Env) Result {
	if e.Cfg.RPCPass == "" {
		return Fail("ACCEPTANCE_RPC_PASS가 비어 있어 판정할 수 없다")
	}
	accts, err := atSecretLoadAccts(e)
	if err != nil {
		return Fail("%v", err)
	}
	entries := atSecretPaths(accts, true)
	res := atSecretOpen(e, entries, func(en atSecretEntry, r *Response) string {
		if atSecretLeaks(r, e.Cfg.RPCPass) {
			return fmt.Sprintf("GET %s: 응답에 RPC 비밀번호가 들어 있다", en.Path)
		}
		return ""
	})
	return res
}

// atSecretLeaks는 응답 본문과 헤더에 secret의 원문, URL 인코딩, HTML 이스케이프, JSON 이스케이프 꼴이 있는지 본다.
func atSecretLeaks(r *Response, secret string) bool {
	if secret == "" {
		return false
	}
	if leaks(r, secret) {
		return true
	}
	var sb strings.Builder
	sb.Write(r.Body)
	for k, vs := range r.Header {
		sb.WriteString(k)
		for _, v := range vs {
			sb.WriteString(v)
		}
	}
	all := sb.String()
	for _, f := range atSecretJSONForms(secret) {
		if strings.Contains(all, f) {
			return true
		}
	}
	return false
}

// atSecretJSONForms는 JSON 문자열 안에서 secret이 나올 수 있는 꼴이다(HTML 안전 이스케이프를 한 것과 안 한 것).
func atSecretJSONForms(secret string) []string {
	var out []string
	for _, escHTML := range []bool{true, false} {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(escHTML)
		if enc.Encode(secret) != nil {
			continue
		}
		t := strings.TrimSpace(buf.String())
		if len(t) >= 2 {
			out = append(out, t[1:len(t)-1])
		}
	}
	return out
}

// ---- AT-SECRET-01 ----

// atSecretValue는 넣는 값 하나다. Kind는 실패 문구에 쓰는 종류 이름이다.
type atSecretValue struct {
	Kind    string
	Short   string // label, username 칸처럼 길이 상한이 있는 칸에 넣는 값
	Long    string // 그 밖의 칸에 넣는 값
	Secrets []string
}

func (v atSecretValue) For(field string) string {
	if field == "label" || field == "username" {
		return v.Short
	}
	return v.Long
}

func (v atSecretValue) secretsFor(field string) []string {
	s := []string{v.For(field)}
	for _, x := range v.Secrets {
		if x != v.For(field) {
			s = append(s, x)
		}
	}
	return s
}

var atSecretFields = []string{"label", "xpub", "fingerprint", "path", "to_address", "q", "username", "cookie_file", "onion_host"}

// atSecretSnapshot은 요청 전후로 견주는 상태다.
type atSecretSnapshot struct {
	Accounts int
	Config   string
	NodeConf string
	Tor      string
}

func atSecretTakeSnapshot(e *Env) (atSecretSnapshot, error) {
	var s atSecretSnapshot
	n, err := accountCount(e)
	if err != nil {
		return s, err
	}
	s.Accounts = n
	var st struct {
		Config json.RawMessage `json:"config"`
		Node   struct {
			Configured json.RawMessage `json:"configured"`
		} `json:"node"`
		Tor json.RawMessage `json:"tor"`
	}
	if err := e.HTTP.GetJSON("/api/status", &st); err != nil {
		return s, err
	}
	s.Config, s.NodeConf, s.Tor = atSecretCanon(st.Config), atSecretCanon(st.Node.Configured), atSecretCanon(st.Tor)
	return s, nil
}

// atSecretCanon은 JSON 조각을 키를 정렬한 한 줄로 바꾼다.
func atSecretCanon(raw json.RawMessage) string {
	var v any
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return "(없음)"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// atSecretDiff는 두 상태가 다른 항목 이름을 돌려준다. 값은 적지 않는다.
func atSecretDiff(a, b atSecretSnapshot) []string {
	var d []string
	if a.Accounts != b.Accounts {
		d = append(d, "계정 수")
	}
	if a.Config != b.Config {
		d = append(d, "config")
	}
	if a.NodeConf != b.NodeConf {
		d = append(d, "node.configured")
	}
	if a.Tor != b.Tor {
		d = append(d, "tor")
	}
	return d
}

// atSecretCandidate는 계정 등록 요청의 바탕이 되는 (키, 주소 종류)다.
type atSecretCandidate struct {
	Name        string
	Tpub        string
	Fingerprint string
	Path        string
	ScriptType  string
}

// atSecretPickCandidate는 지금 등록돼 있지 않은 (정규화한 키, 주소 종류) 조합을 첫 번째로 고른다.
// registered는 /api/accounts의 (정규화한 xpub + "|" + script_type) 집합이다.
func atSecretPickCandidate(cands []atSecretCandidate, registered map[string]bool) (atSecretCandidate, bool) {
	for _, c := range cands {
		k, err := setExtKeyVersion(c.Tpub, verTpub)
		if err != nil {
			continue
		}
		if !registered[k+"|"+c.ScriptType] {
			return c, true
		}
	}
	return atSecretCandidate{}, false
}

func atSecretRegistered(e *Env) (map[string]bool, error) {
	var res struct {
		Accounts []struct {
			Xpub       string `json:"xpub"`
			ScriptType string `json:"script_type"`
		} `json:"accounts"`
	}
	if err := e.HTTP.GetJSON("/api/accounts", &res); err != nil {
		return nil, err
	}
	m := map[string]bool{}
	for _, a := range res.Accounts {
		k, err := setExtKeyVersion(a.Xpub, verTpub)
		if err != nil {
			return nil, fmt.Errorf("GET /api/accounts: 계정의 xpub을 읽지 못했다")
		}
		m[k+"|"+a.ScriptType] = true
	}
	return m, nil
}

func atSecret01(e *Env) Result {
	p, err := e.Prep()
	if err != nil {
		return Fail("시험 계정 준비: %v", err)
	}
	a1id := e.AccountIDs[A1]
	if a1id <= 0 || e.HTTP.Cookie() == "" {
		return Fail("앞 영역 테스트가 남긴 A1 ID나 세션이 없다")
	}
	if e.Cfg.RPCPass == "" {
		return Fail("ACCEPTANCE_RPC_PASS가 비어 있어 판정할 수 없다")
	}
	if e.Cfg.RPCHost == "" || e.Cfg.RPCPort == 0 {
		return Fail("-rpc-host, -rpc-port가 비어 있다")
	}

	// 값 다섯 가지. 확장 개인 키는 실행 중에 버전 바이트를 바꿔 만든다.
	a1 := p.Accounts[A1]
	tprv, err := setExtKeyVersion(a1.Tpub, verTprv)
	if err != nil {
		return Fail("tprv 꼴을 만들지 못했다")
	}
	xprv, err := setExtKeyVersion(a1.Tpub, verXprv)
	if err != nil {
		return Fail("xprv 꼴을 만들지 못했다")
	}
	origin := "[" + a1.Fingerprint + "/84h/1h/0h]" + tprv
	values := []atSecretValue{
		{"tprv", tprv, tprv, nil},
		{"xprv 꼴", xprv, xprv, nil},
		{"키 출처를 붙인 tprv", origin, origin, []string{tprv}},
		{"영문 12낱말", labelWords12En, words12En, nil},
		{"한글 12낱말", words12Ko, words12Ko, nil},
	}

	// 계정 등록의 바탕: 등록돼 있지 않은 (키, 주소 종류)
	reg, err := atSecretRegistered(e)
	if err != nil {
		return Fail("%v", err)
	}
	var cands []atSecretCandidate
	for _, i := range []int{A3, A2, A1} {
		a := p.Accounts[i]
		for _, st := range []string{"native_segwit", "nested_segwit", "legacy"} {
			cands = append(cands, atSecretCandidate{a.Name, a.Tpub, a.Fingerprint, a.Path, st})
		}
	}
	cand, ok := atSecretPickCandidate(cands, reg)
	if !ok {
		return Fail("등록돼 있지 않은 (키, 주소 종류) 조합이 없다")
	}

	// 전송의 바탕: A1, 확정 잔액으로 낼 수 있는 금액, 수수료율 제안 이상
	var fee struct {
		Rate json.RawMessage `json:"fee_rate_sat_vb"`
	}
	if err := e.HTTP.GetJSON(fmt.Sprintf("/api/fee-rate?account=%d", a1id), &fee); err != nil {
		return Fail("%v", err)
	}
	x10, err := atDraftJSONRate(fee.Rate)
	if err != nil {
		return Fail("/api/fee-rate의 fee_rate_sat_vb: %v", err)
	}
	rate := (x10 + 9) / 10
	if rate < 2 {
		rate = 2
	}
	if rate > 1000 {
		return Fail("/api/fee-rate의 제안이 1000 sat/vB를 넘는다")
	}
	var st0 struct {
		Tor struct {
			Enabled bool `json:"enabled"`
		} `json:"tor"`
	}
	if err := e.HTTP.GetJSON("/api/status", &st0); err != nil {
		return Fail("%v", err)
	}
	torOn := st0.Tor.Enabled
	// 켜져 있을 때 onion_host 칸을 시험하려면 그 칸 말고는 켠 채로 보낸다.

	count := 0
	for _, f := range atSecretFields {
		for _, v := range values {
			count++
			val := v.For(f)
			method, path, form := "POST", "", url.Values{}
			switch f {
			case "label", "xpub", "fingerprint", "path":
				path = "/accounts"
				form = url.Values{
					"label": {"보안 점검"}, "script_type": {cand.ScriptType},
					"xpub": {cand.Tpub}, "fingerprint": {cand.Fingerprint}, "path": {cand.Path},
				}
				form.Set(f, val)
			case "to_address":
				path = "/send/drafts"
				form = url.Values{
					"account_id": {strconv.FormatInt(a1id, 10)}, "to_address": {val},
					"amount_sats": {"100000"}, "fee_rate_sat_vb": {strconv.FormatInt(rate, 10)},
				}
			case "q":
				method = "GET"
				path = fmt.Sprintf("/accounts/%d/addresses/search?q=%s", a1id, url.QueryEscape(val))
			case "username":
				path = "/settings/rpc"
				form = url.Values{
					"host": {e.Cfg.RPCHost}, "port": {strconv.Itoa(e.Cfg.RPCPort)}, "auth_mode": {"userpass"},
					"username": {val}, "password": {e.Cfg.RPCPass},
				}
			case "cookie_file":
				path = "/settings/rpc"
				form = url.Values{
					"host": {e.Cfg.RPCHost}, "port": {strconv.Itoa(e.Cfg.RPCPort)}, "auth_mode": {"cookie"},
					"cookie_file": {val}, "username": {""}, "password": {""},
				}
			case "onion_host":
				path = "/settings/tor"
				form = url.Values{"onion_host": {val}}
				if torOn {
					form.Set("enabled", "on")
				}
			}

			before, err := atSecretTakeSnapshot(e)
			if err != nil {
				return Fail("%s 칸, %s: 요청 전 상태를 읽지 못했다: %v", f, v.Kind, err)
			}
			var r *Response
			if method == "GET" {
				r, err = e.HTTP.Get(path)
			} else {
				r, err = atDraftPost(e, path, form)
			}
			if err != nil {
				return Fail("%s 칸, %s: 요청 실패: %s", f, v.Kind, describeNetErr(err))
			}
			if r.Status != 400 {
				return Fail("%s 칸, %s: 응답 상태 %d, 400을 기대함(남은 요청은 보내지 않았다)", f, v.Kind, r.Status)
			}
			for _, s := range v.secretsFor(f) {
				if leaks(r, s) {
					return Fail("%s 칸, %s: 응답에 넣은 문자열이 남아 있다", f, v.Kind)
				}
			}
			if atSecretLeaks(r, e.Cfg.RPCPass) {
				return Fail("%s 칸, %s: RPC 비밀번호가 응답에 있다", f, v.Kind)
			}
			after, err := atSecretTakeSnapshot(e)
			if err != nil {
				return Fail("%s 칸, %s: 요청 뒤 상태를 읽지 못했다: %v", f, v.Kind, err)
			}
			if d := atSecretDiff(before, after); len(d) > 0 {
				sort.Strings(d)
				return Fail("%s 칸, %s: 요청 뒤 %s가 바뀌었다(남은 요청은 보내지 않았다)", f, v.Kind, strings.Join(d, ", "))
			}
		}
	}
	if count != len(atSecretFields)*len(values) {
		return Fail("요청 수가 %d, %d를 기대함", count, len(atSecretFields)*len(values))
	}
	return Pass()
}
