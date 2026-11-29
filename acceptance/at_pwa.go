package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/url"
	"strings"
)

// 7.5절 PWA 표: AT-PWA-01~03, PWA.
//
// 표준 라이브러리만 쓰고, 쿠키 저장소와 리디렉션 따라가기를 쓰지 않는다(7.1.1절).
// «로그인 없이»는 Cookie 헤더 없는 요청이고, «로그인한»은 앞 영역 테스트가 남긴 세션으로 보내는 요청이다.
// 실패 문구에는 세션 토큰, Cookie와 Set-Cookie 값, 응답 본문을 넣지 않는다.

func init() {
	register(Test{"AT-PWA-01", "PWA", "로그인 없이 manifest의 형식과 192, 512 PNG 아이콘의 IHDR 크기", atPwa01})
	register(Test{"AT-PWA-02", "PWA", "로그인 없이 /sw.js는 JavaScript와 no-cache와 /offline.html, 로그인한 HTML에 rel=\"manifest\"", atPwa02})
	register(Test{"AT-PWA-03", "PWA", "/offline.html에 계정 데이터 속성이 없고, 로그인해 연 모든 화면과 API는 no-store", atPwa03})
}

// ---- 공용 판독 ----

// atPwaCacheDirectives는 Cache-Control 값에서 인자 없는 지시어 이름(소문자)만 돌려준다.
// 쉼표로 나누되 따옴표 안의 쉼표는 건너뛴다. no-cache="x"나 max-age=0처럼 =이 붙은 지시어는 담지 않는다.
// 따옴표가 닫히지 않은 값이 하나라도 있으면 판정할 수 없으므로 지시어 없음(빈 맵)으로 본다.
func atPwaCacheDirectives(values []string) map[string]bool {
	out := map[string]bool{}
	for _, v := range values {
		var parts []string
		var cur strings.Builder
		inQuote := false
		for i := 0; i < len(v); i++ {
			c := v[i]
			switch {
			case inQuote && c == '\\' && i+1 < len(v):
				cur.WriteByte(c)
				i++
				cur.WriteByte(v[i])
				continue
			case c == '"':
				inQuote = !inQuote
			case c == ',' && !inQuote:
				parts = append(parts, cur.String())
				cur.Reset()
				continue
			}
			cur.WriteByte(c)
		}
		if inQuote {
			return map[string]bool{}
		}
		parts = append(parts, cur.String())
		for _, d := range parts {
			d = strings.ToLower(strings.TrimSpace(d))
			if d == "" || strings.ContainsAny(d, "=\"") {
				continue
			}
			out[d] = true
		}
	}
	return out
}

// atPwaErr는 요청 오류를 실패 문구로 줄인다. 요청 URL(검색 경로의 q 값)과 서버가 보낸 줄 원문을 넣지 않는다.
func atPwaErr(err error) string {
	var op *net.OpError
	if errors.As(err, &op) {
		if op.Op == "dial" {
			return "앱에 연결하지 못했다(dial)"
		}
		return fmt.Sprintf("앱과 통신하지 못했다(%s)", op.Op)
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "앱 응답을 기다리다 시간이 지났다"
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Sprintf("요청 실패(%s)", ue.Op)
	}
	return "앱 응답을 해석하지 못했다"
}

// atPwaMediaType은 Content-Type에서 매개변수를 뗀 미디어 타입을 돌려준다. 해석하지 못하면 오류다.
func atPwaMediaType(ct string) (string, error) {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return "", err
	}
	return mt, nil
}

var atPwaPNGSig = []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}

// atPwaPNGSize는 PNG 서명, 길이 13의 IHDR 청크, 그 뒤의 가로와 세로를 읽는다(순수 함수).
func atPwaPNGSize(b []byte) (w, h uint32, err error) {
	if len(b) < 24 {
		return 0, 0, fmt.Errorf("본문이 짧다(%d바이트)", len(b))
	}
	for i, c := range atPwaPNGSig {
		if b[i] != c {
			return 0, 0, fmt.Errorf("PNG 서명이 아니다")
		}
	}
	if n := binary.BigEndian.Uint32(b[8:12]); n != 13 {
		return 0, 0, fmt.Errorf("첫 청크 길이가 %d, 13을 기대함", n)
	}
	if string(b[12:16]) != "IHDR" {
		return 0, 0, fmt.Errorf("첫 청크가 IHDR이 아니다")
	}
	return binary.BigEndian.Uint32(b[16:20]), binary.BigEndian.Uint32(b[20:24]), nil
}

// atPwaSession은 로그인한 요청에 쓸 세션이 있는지 본다.
func atPwaSession(e *Env) error {
	if e.HTTP.Cookie() == "" {
		return fmt.Errorf("로그인한 세션이 없다(앞 영역 테스트가 남긴 세션이 필요하다)")
	}
	return nil
}

// ---- AT-PWA-01 ----

type atPwaManifest struct {
	Name     string `json:"name"`
	StartURL string `json:"start_url"`
	Scope    string `json:"scope"`
	Display  string `json:"display"`
	Icons    []struct {
		Src   string `json:"src"`
		Sizes string `json:"sizes"`
	} `json:"icons"`
}

func atPwa01(e *Env) Result {
	const mpath = "/manifest.webmanifest"
	r, err := e.HTTP.GetNoCookie(mpath)
	if err != nil {
		return Fail("GET %s 요청 실패: %s", mpath, atPwaErr(err))
	}
	var bad []string
	if r.Status != 200 {
		return Fail("GET %s 상태 %d, 200을 기대함", mpath, r.Status)
	}
	if mt, err := atPwaMediaType(r.Header.Get("Content-Type")); err != nil {
		bad = append(bad, "Content-Type을 해석하지 못했다")
	} else if mt != "application/manifest+json" {
		bad = append(bad, fmt.Sprintf("미디어 타입 %q, application/manifest+json을 기대함", mt))
	}
	var m atPwaManifest
	if err := json.Unmarshal(r.Body, &m); err != nil {
		bad = append(bad, "manifest를 JSON으로 해석하지 못했다")
		return failIf(bad)
	}
	for _, c := range []struct{ field, got, want string }{
		{"name", m.Name, "와치독 월렛"}, {"start_url", m.StartURL, "/"},
		{"scope", m.Scope, "/"}, {"display", m.Display, "standalone"},
	} {
		if c.got != c.want {
			bad = append(bad, fmt.Sprintf("%s가 %q, %q를 기대함", c.field, c.got, c.want))
		}
	}

	base, err := url.Parse(strings.TrimRight(e.Cfg.URL, "/"))
	if err != nil {
		return Fail("-url 해석 실패")
	}
	murl := *base
	murl.Path = mpath
	for _, size := range []struct {
		sizes string
		n     uint32
	}{{"192x192", 192}, {"512x512", 512}} {
		count := 0
		for _, ic := range m.Icons {
			if ic.Sizes != size.sizes {
				continue
			}
			count++
			ref, err := url.Parse(ic.Src)
			if err != nil {
				bad = append(bad, fmt.Sprintf("%s 아이콘 src를 해석하지 못했다", size.sizes))
				continue
			}
			u := murl.ResolveReference(ref)
			if u.Scheme != base.Scheme || u.Host != base.Host {
				bad = append(bad, fmt.Sprintf("%s 아이콘 src가 -url 밖을 가리킨다(scheme=%q host=%q)", size.sizes, u.Scheme, u.Host))
				continue
			}
			p := u.RequestURI()
			ir, err := e.HTTP.GetNoCookie(p)
			if err != nil {
				bad = append(bad, fmt.Sprintf("GET %s 요청 실패: %s", p, atPwaErr(err)))
				continue
			}
			if ir.Status != 200 {
				bad = append(bad, fmt.Sprintf("GET %s 상태 %d, 200을 기대함", p, ir.Status))
				continue
			}
			w, h, err := atPwaPNGSize(ir.Body)
			if err != nil {
				bad = append(bad, fmt.Sprintf("%s: %v", p, err))
			} else if w != size.n || h != size.n {
				bad = append(bad, fmt.Sprintf("%s: IHDR 크기 %dx%d, %s를 기대함", p, w, h, size.sizes))
			}
		}
		if count == 0 {
			bad = append(bad, fmt.Sprintf("icons에 sizes가 %s인 항목이 없다", size.sizes))
		}
	}
	return failIf(bad)
}

// ---- AT-PWA-02 ----

func atPwa02(e *Env) Result {
	var bad []string
	r, err := e.HTTP.GetNoCookie("/sw.js")
	if err != nil {
		return Fail("GET /sw.js 요청 실패: %s", atPwaErr(err))
	}
	if r.Status != 200 {
		bad = append(bad, fmt.Sprintf("GET /sw.js 상태 %d, 200을 기대함", r.Status))
	} else {
		if mt, err := atPwaMediaType(r.Header.Get("Content-Type")); err != nil {
			bad = append(bad, "/sw.js의 Content-Type을 해석하지 못했다")
		} else if mt != "text/javascript" {
			bad = append(bad, fmt.Sprintf("/sw.js 미디어 타입 %q, text/javascript를 기대함", mt))
		}
		if !atPwaCacheDirectives(r.Header.Values("Cache-Control"))["no-cache"] {
			bad = append(bad, fmt.Sprintf("/sw.js의 Cache-Control %q에 no-cache가 없다", r.Header.Get("Cache-Control")))
		}
		if !strings.Contains(r.Text(), "/offline.html") {
			bad = append(bad, "/sw.js 본문에 /offline.html이 없다")
		}
	}

	if err := atPwaSession(e); err != nil {
		bad = append(bad, err.Error())
		return failIf(bad)
	}
	h, err := e.HTTP.Get("/")
	if err != nil {
		bad = append(bad, fmt.Sprintf("GET / 요청 실패: %s", atPwaErr(err)))
	} else if h.Status != 200 {
		bad = append(bad, fmt.Sprintf("로그인한 GET / 상태 %d, 200을 기대함", h.Status))
	} else if !strings.Contains(h.Text(), `rel="manifest"`) {
		bad = append(bad, `로그인한 GET /의 HTML에 rel="manifest"가 없다`)
	}
	return failIf(bad)
}

// ---- AT-PWA-03 ----

// atPwaPath는 검사할 경로와 문구에 쓸 이름이다(주소 검색의 q 값은 가린다).
type atPwaPath struct {
	Path  string
	Label string
}

// atPwaPaths는 AT-PWA-03이 세션을 붙여 GET하는 경로를 모은 한 곳이다.
// /send 계열, /api/fee-rate, /api/drafts/{id}, /api/notify/log, /api/accounts/{id}/drafts는 PWA 영역을 돌 때 아직 없어(뒤 영역이 만든다) 넣지 않는다.
func atPwaPaths(ids [3]int, firstAddr string) []atPwaPath {
	var out []atPwaPath
	add := func(p string) { out = append(out, atPwaPath{p, p}) }
	add("/")
	add("/accounts/new")
	for i, id := range ids {
		add(fmt.Sprintf("/accounts/%d", id))
		add(fmt.Sprintf("/accounts/%d/addresses?branch=0", id))
		add(fmt.Sprintf("/accounts/%d/addresses?branch=1", id))
		if i == 0 {
			out = append(out, atPwaPath{
				fmt.Sprintf("/accounts/%d/addresses/search?q=%s", id, url.QueryEscape(firstAddr)),
				fmt.Sprintf("/accounts/%d/addresses/search?q=<A1 입금 주소 0번>", id),
			})
		}
		add(fmt.Sprintf("/accounts/%d/utxos", id))
		add(fmt.Sprintf("/accounts/%d/utxos/check?kind=reused", id))
		add(fmt.Sprintf("/accounts/%d/utxos/check?kind=below-1000000", id))
		add(fmt.Sprintf("/accounts/%d/utxos/check?kind=below-500000", id))
		add(fmt.Sprintf("/accounts/%d/transactions", id))
	}
	for _, p := range []string{"/sync", "/node", "/settings", "/fragments/sync", "/fragments/node"} {
		add(p)
	}
	add("/api/status")
	add("/api/accounts")
	for _, id := range ids {
		add(fmt.Sprintf("/api/accounts/%d", id))
		add(fmt.Sprintf("/api/accounts/%d/addresses?branch=0", id))
		add(fmt.Sprintf("/api/accounts/%d/addresses?branch=1", id))
		add(fmt.Sprintf("/api/accounts/%d/utxos", id))
		add(fmt.Sprintf("/api/accounts/%d/transactions", id))
	}
	add("/api/sync/status")
	add("/api/sync/runs")
	for _, id := range ids {
		add(fmt.Sprintf("/api/sync/runs?account=%d", id))
	}
	return out
}

func atPwa03(e *Env) Result {
	var bad []string

	r, err := e.HTTP.GetNoCookie("/offline.html")
	if err != nil {
		bad = append(bad, fmt.Sprintf("GET /offline.html 요청 실패: %s", atPwaErr(err)))
	} else if r.Status != 200 {
		bad = append(bad, fmt.Sprintf("GET /offline.html 상태 %d, 200을 기대함", r.Status))
	} else {
		for _, a := range []string{"data-account-id", "data-txid", "data-address"} {
			if strings.Contains(r.Text(), a) {
				bad = append(bad, "/offline.html에 "+a+"가 있다")
			}
		}
	}

	if err := atPwaSession(e); err != nil {
		bad = append(bad, err.Error())
		return failIf(bad)
	}
	var ids [3]int
	for i, id := range e.AccountIDs {
		if id <= 0 {
			bad = append(bad, fmt.Sprintf("A%d의 ID가 없다(ACCT 영역이 먼저 통과해야 한다)", i+1))
			return failIf(bad)
		}
		ids[i] = int(id)
	}
	first, err := firstAddress(e, e.AccountIDs[0])
	if err != nil {
		bad = append(bad, fmt.Sprintf("A1의 입금 주소 0번을 얻지 못했다: %v", err))
		return failIf(bad)
	}

	for _, p := range atPwaPaths(ids, first) {
		res, err := e.HTTP.Get(p.Path)
		if err != nil {
			bad = append(bad, fmt.Sprintf("GET %s 요청 실패: %s", p.Label, atPwaErr(err)))
			continue
		}
		if res.Status != 200 {
			bad = append(bad, fmt.Sprintf("GET %s 상태 %d, 200을 기대함", p.Label, res.Status))
			continue
		}
		if !atPwaCacheDirectives(res.Header.Values("Cache-Control"))["no-store"] {
			bad = append(bad, fmt.Sprintf("GET %s의 Cache-Control %q에 no-store가 없다", p.Label, res.Header.Get("Cache-Control")))
		}
	}
	return failIf(bad)
}
