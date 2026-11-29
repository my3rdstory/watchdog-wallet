package main

import (
	"fmt"
	"html"
	"mime"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// 7.5절 BASE 표: 뼈대 수용 테스트.

func init() {
	register(Test{"AT-BASE-01", "BASE", "GET /healthz, 없는 경로", atBase01})
	register(Test{"AT-BASE-02", "BASE", "서버의 127.0.0.1이 아닌 모든 IPv4, IPv6 주소(net.Interfaces)로 앱 포트에 TCP 연결을 시도한다", atBase02})
	register(Test{"AT-BASE-03", "BASE", "GET /(리디렉션은 한 번까지 따라간다)의 HTML과 정적 파일을 받는다", atBase03})
	register(Test{"AT-BASE-04", "BASE", "로그인 전 GET /", atBase04})
}

func atBase01(e *Env) Result {
	r, err := e.HTTP.GetNoCookie("/healthz")
	if err != nil {
		return Fail("앱에 연결하지 못했다: %v", err)
	}
	if r.Status != 200 {
		return Fail("GET /healthz 상태가 %d, 200을 기대함", r.Status)
	}
	if string(r.Body) != "ok" {
		return Fail("GET /healthz 본문이 %q, \"ok\"를 기대함", clip(string(r.Body)))
	}
	r, err = e.HTTP.GetNoCookie("/no-such-path")
	if err != nil {
		return Fail("앱에 연결하지 못했다: %v", err)
	}
	if r.Status != 404 {
		return Fail("GET /no-such-path 상태가 %d, 404를 기대함", r.Status)
	}
	return Pass()
}

func atBase02(e *Env) Result {
	u, err := url.Parse(e.Cfg.URL)
	if err != nil {
		return Fail("-url을 해석하지 못했다: %v", err)
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	d := net.Dialer{Timeout: 2 * time.Second}
	c, err := d.Dial("tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		return Fail("앱에 연결하지 못했다(127.0.0.1:%s): %v", port, err)
	}
	c.Close()

	targets, err := nonLoopbackTargets(port)
	if err != nil {
		return Fail("네트워크 인터페이스를 읽지 못했다: %v", err)
	}
	var mu sync.Mutex
	var open []string
	var wg sync.WaitGroup
	for _, t := range targets {
		wg.Add(1)
		go func(t string) {
			defer wg.Done()
			c, err := d.Dial("tcp", t)
			if err != nil {
				return
			}
			c.Close()
			mu.Lock()
			open = append(open, t)
			mu.Unlock()
		}(t)
	}
	wg.Wait()
	if len(open) > 0 {
		sort.Strings(open)
		return Fail("127.0.0.1이 아닌 주소로 연결이 성공했다(%d개 시도): %s", len(targets), strings.Join(open, ", "))
	}
	return Pass()
}

// nonLoopbackTargets는 127.0.0.1이 아닌 모든 인터페이스 주소의 host:port 목록이다.
func nonLoopbackTargets(port string) ([]string, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, ifc := range ifs {
		addrs, err := ifc.Addrs()
		if err != nil {
			return nil, err
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.Equal(net.IPv4(127, 0, 0, 1)) {
				continue
			}
			host := ip.String()
			if ip.To4() == nil && ip.IsLinkLocalUnicast() {
				host += "%" + ifc.Name
			}
			t := net.JoinHostPort(host, port)
			if !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	return out, nil
}

func atBase03(e *Env) Result {
	base, err := url.Parse(e.Cfg.URL)
	if err != nil {
		return Fail("-url을 해석하지 못했다: %v", err)
	}
	r, err := e.HTTP.GetNoCookie("/")
	if err != nil {
		return Fail("앱에 연결하지 못했다: %v", err)
	}
	reqURL := base.JoinPath("/")
	if r.Status >= 300 && r.Status < 400 {
		next, err := resolveLocation(reqURL, r.Location())
		if err != nil {
			return Fail("GET / 의 Location %q을 풀지 못했다: %v", r.Location(), err)
		}
		if next.Host != base.Host {
			return Fail("GET / 가 앱 밖 %q으로 리디렉션한다", next.String())
		}
		path := next.EscapedPath()
		if next.RawQuery != "" {
			path += "?" + next.RawQuery
		}
		if path == "" {
			path = "/"
		}
		r, err = e.HTTP.GetNoCookie(path)
		if err != nil {
			return Fail("앱에 연결하지 못했다: %v", err)
		}
		if r.Status >= 300 && r.Status < 400 {
			return Fail("리디렉션이 한 번을 넘는다(%s -> %d)", path, r.Status)
		}
		reqURL = next
	}
	if r.Status != 200 {
		return Fail("%s 최종 상태가 %d, 200을 기대함", reqURL.Path, r.Status)
	}
	page := string(r.Body)
	var bad []string

	// (a)
	if tags := findTags(page, "html"); len(tags) == 0 {
		bad = append(bad, "<html> 시작 태그가 없다")
	} else if v, ok := tagAttrs(tags[0])["lang"]; !ok || v != "ko" {
		bad = append(bad, fmt.Sprintf("<html>의 lang이 %q, \"ko\"를 기대함", v))
	}

	// (b)
	if !hasTagAttrPath(page, "link", "href", "/static/vendor/pico.min.css") {
		bad = append(bad, "href=/static/vendor/pico.min.css인 <link>가 없다")
	}
	if !hasTagAttrPath(page, "script", "src", "/static/vendor/htmx.min.js") {
		bad = append(bad, "src=/static/vendor/htmx.min.js인 <script>가 없다")
	}

	// (c)
	files := []struct {
		path string
		okMT []string
	}{
		{"/static/vendor/pico.min.css", []string{"text/css"}},
		{"/static/vendor/htmx.min.js", []string{"text/javascript", "application/javascript"}},
		{"/static/css/app.css", []string{"text/css"}},
	}
	for _, f := range files {
		fr, err := e.HTTP.GetNoCookie(f.path)
		if err != nil {
			return Fail("앱에 연결하지 못했다: %v", err)
		}
		if fr.Status != 200 {
			bad = append(bad, fmt.Sprintf("GET %s 상태가 %d, 200을 기대함", f.path, fr.Status))
			continue
		}
		mt := mediaType(fr.Header.Get("Content-Type"))
		if !contains(f.okMT, mt) {
			bad = append(bad, fmt.Sprintf("GET %s Content-Type이 %q, %s를 기대함", f.path, fr.Header.Get("Content-Type"), strings.Join(f.okMT, " 또는 ")))
		}
	}

	// (d)
	for _, v := range externalRefs(page) {
		bad = append(bad, fmt.Sprintf("외부 주소를 부른다: %q", clip(v)))
	}

	if len(bad) > 0 {
		return Fail("%s", strings.Join(bad, "; "))
	}
	return Pass()
}

func atBase04(e *Env) Result {
	r, err := e.HTTP.GetNoCookie("/")
	if err != nil {
		return Fail("앱에 연결하지 못했다: %v", err)
	}
	if msg := judgeLoginRedirect(r.Status, r.Location(), r.Header.Get("Content-Type")); msg != "" {
		return Fail("%s", msg)
	}
	return Pass()
}

// judgeLoginRedirect는 AT-BASE-04 판정이다. 통과면 빈 문자열, 아니면 실패 이유다.
// 303이면 Location 원문이 정확히 /setup 또는 /login이어야 한다.
func judgeLoginRedirect(status int, location, contentType string) string {
	switch status {
	case 303:
		if location != "/setup" && location != "/login" {
			return fmt.Sprintf("303 Location이 %q, /setup 또는 /login을 기대함", location)
		}
		return ""
	case 200:
		if mediaType(contentType) != "text/html" {
			return fmt.Sprintf("200이지만 Content-Type이 %q, text/html을 기대함", contentType)
		}
		return ""
	}
	return fmt.Sprintf("GET / 상태가 %d(Location %q), 303(/setup 또는 /login)이나 200(text/html)을 기대함", status, location)
}

// ---- 순수 함수 ----

var (
	anyTagRe = regexp.MustCompile(`(?s)<[a-zA-Z][a-zA-Z0-9-]*(?:[\s/](?:"[^"]*"|'[^']*'|[^'">])*)?>`)
	attrRe   = regexp.MustCompile(`(?s)[\s/]*([^\s"'>/=]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+)))?`)
)

// findTags는 이름이 name인(대소문자 무시) 시작 태그 원문 목록이다.
func findTags(doc, name string) []string {
	var out []string
	for _, t := range anyTagRe.FindAllString(doc, -1) {
		if strings.EqualFold(tagName(t), name) {
			out = append(out, t)
		}
	}
	return out
}

func tagName(tag string) string {
	s := tag[1:]
	i := strings.IndexAny(s, " \t\r\n\f/>")
	if i < 0 {
		return s
	}
	return s[:i]
}

// tagAttrs는 시작 태그의 속성 이름(소문자) -> 값(엔티티 풀고 앞뒤 공백 제거)이다.
// 같은 이름이 거듭 나오면 처음 것을 쓴다.
func tagAttrs(tag string) map[string]string {
	m := map[string]string{}
	s := tag[1+len(tagName(tag)):]
	s = strings.TrimSuffix(s, ">")
	for _, g := range attrRe.FindAllStringSubmatch(s, -1) {
		name := strings.ToLower(g[1])
		v := g[2] + g[3] + g[4]
		if _, dup := m[name]; !dup {
			m[name] = strings.TrimSpace(html.UnescapeString(v))
		}
	}
	return m
}

// hasTagAttrPath는 tag 태그 가운데 attr 값의 ?나 # 앞 경로가 path와 같은 것이 있는지 본다.
func hasTagAttrPath(doc, tag, attr, path string) bool {
	for _, t := range findTags(doc, tag) {
		v, ok := tagAttrs(t)[attr]
		if !ok {
			continue
		}
		if i := strings.IndexAny(v, "?#"); i >= 0 {
			v = v[:i]
		}
		if v == path {
			return true
		}
	}
	return false
}

// externalRefs는 모든 태그의 src, href 값 가운데 http://나 https://로 시작하는 것이다.
func externalRefs(doc string) []string {
	var out []string
	for _, t := range anyTagRe.FindAllString(doc, -1) {
		attrs := tagAttrs(t)
		for _, k := range []string{"src", "href"} {
			v, ok := attrs[k]
			if !ok {
				continue
			}
			l := strings.ToLower(v)
			if strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") {
				out = append(out, v)
			}
		}
	}
	return out
}

// resolveLocation은 Location 값을 요청 URL 기준으로 푼다(상대 경로 허용).
func resolveLocation(req *url.URL, loc string) (*url.URL, error) {
	if loc == "" {
		return nil, fmt.Errorf("Location이 비어 있다")
	}
	l, err := url.Parse(loc)
	if err != nil {
		return nil, err
	}
	return req.ResolveReference(l), nil
}

// mediaType은 Content-Type에서 소문자 미디어 타입만 뽑는다. 해석하지 못하면 빈 문자열이다.
func mediaType(ct string) string {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return ""
	}
	return mt
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func clip(s string) string {
	r := []rune(s)
	if len(r) > 80 {
		return string(r[:80]) + "..."
	}
	return s
}
