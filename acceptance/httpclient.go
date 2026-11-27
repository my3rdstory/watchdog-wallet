package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// SessionCookieName은 regtest 인스턴스의 세션 쿠키 이름이다(6.2.3절).
const SessionCookieName = "watchdog_session_regtest"

// Response는 HTTP 응답에서 판정에 쓰는 것들이다.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// Location은 Location 헤더 원문이다.
func (r *Response) Location() string { return r.Header.Get("Location") }

// SetCookies는 Set-Cookie 헤더 원문 목록이다.
func (r *Response) SetCookies() []string { return r.Header.Values("Set-Cookie") }

func (r *Response) Text() string { return string(r.Body) }

// HTTPClient는 쿠키 저장소 없이 세션 쿠키를 직접 다루는 클라이언트다(7.1.1절).
type HTTPClient struct {
	base   string
	hc     *http.Client
	cookie string
}

func NewHTTPClient(base string) *HTTPClient {
	return &HTTPClient{
		base: strings.TrimRight(base, "/"),
		hc: &http.Client{
			Jar:     nil,
			Timeout: 30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// Cookie는 저장한 세션 쿠키 값이다(없으면 빈 문자열).
func (c *HTTPClient) Cookie() string { return c.cookie }

// ClearCookie는 저장한 쿠키를 지운다.
func (c *HTTPClient) ClearCookie() { c.cookie = "" }

// SetCookie는 세션 쿠키 값을 직접 정한다(시험용).
func (c *HTTPClient) SetCookie(v string) { c.cookie = v }

func (c *HTTPClient) updateCookie(h http.Header) {
	resp := http.Response{Header: h}
	for _, ck := range resp.Cookies() {
		if ck.Name != SessionCookieName {
			continue
		}
		if ck.MaxAge < 0 || ck.Value == "" {
			c.cookie = ""
		} else {
			c.cookie = ck.Value
		}
	}
}

// Do는 일반 요청이다. headers로 헤더를 덧붙이고, useCookie가 거짓이면 쿠키를 보내지 않는다.
// Origin과 Sec-Fetch-Site는 기본으로 붙이지 않는다(6.2.5절).
func (c *HTTPClient) Do(method, path string, body io.Reader, headers map[string]string, useCookie bool) (*Response, error) {
	req, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if useCookie && c.cookie != "" {
		req.Header.Set("Cookie", SessionCookieName+"="+c.cookie)
	}
	res, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	c.updateCookie(res.Header)
	return &Response{Status: res.StatusCode, Header: res.Header, Body: b}, nil
}

func (c *HTTPClient) Get(path string) (*Response, error) {
	return c.Do("GET", path, nil, nil, true)
}

// GetNoCookie는 쿠키 없이 보내는 GET이다.
func (c *HTTPClient) GetNoCookie(path string) (*Response, error) {
	return c.Do("GET", path, nil, nil, false)
}

// GetWith는 헤더를 덧붙인 GET이다.
func (c *HTTPClient) GetWith(path string, headers map[string]string) (*Response, error) {
	return c.Do("GET", path, nil, headers, true)
}

// PostForm은 application/x-www-form-urlencoded POST다.
func (c *HTTPClient) PostForm(path string, form url.Values) (*Response, error) {
	return c.PostFormWith(path, form, nil)
}

// PostFormWith는 헤더를 덧붙인 form POST다.
func (c *HTTPClient) PostFormWith(path string, form url.Values, headers map[string]string) (*Response, error) {
	h := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	for k, v := range headers {
		h[k] = v
	}
	return c.Do("POST", path, strings.NewReader(form.Encode()), h, true)
}

// PostFormNoCookie는 쿠키 없이 보내는 form POST다.
func (c *HTTPClient) PostFormNoCookie(path string, form url.Values) (*Response, error) {
	h := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	return c.Do("POST", path, strings.NewReader(form.Encode()), h, false)
}

// GetJSON은 GET 뒤 본문을 v로 디코드한다. 상태가 200이 아니면 오류다.
func (c *HTTPClient) GetJSON(path string, v any) error {
	r, err := c.Get(path)
	if err != nil {
		return err
	}
	if r.Status != 200 {
		return fmt.Errorf("GET %s: 응답 상태 %d, 200을 기대함", path, r.Status)
	}
	dec := json.NewDecoder(strings.NewReader(string(r.Body)))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("GET %s: JSON 해석 실패: %v", path, err)
	}
	return nil
}
