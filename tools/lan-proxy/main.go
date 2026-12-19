// watchdog-lan-proxy는 LAN 주소로 온 요청을 127.0.0.1에만 묶인 와치독 월렛으로 넘긴다.
//
// 와치독 월렛은 127.0.0.1에만 묶이고, 세션 쿠키에 Secure를 붙인다(testnet4 개발 인스턴스만 끌 수 있다).
// 그래서 LAN에서 쓰려면 HTTPS가 있어야 한다. 이 프로그램은 앱과 같은 포트 번호로
// LAN 주소 하나를 열어 TLS를 끝내고 앱으로 넘긴다. 같은 포트로 온 평문 HTTP는
// 같은 주소의 https://로 넘긴다(평문으로는 Secure 쿠키가 저장되지 않아 로그인할 수 없다).
// Host 헤더는 브라우저가 보낸 값을 그대로 넘겨 앱의 Host 허용 목록 검사를 받게 한다.
// 앱은 X-Forwarded-* 헤더를 읽지 않는다.
//
// 쓰는 법:
//
//	watchdog-lan-proxy certs -dir <폴더> -ip <LAN 주소>
//	    로컬 CA(ca.crt, ca.key)와 그 주소의 서버 인증서(server.crt, server.key)를 만든다.
//	    이미 있고 쓸 수 있으면 그대로 둔다.
//	watchdog-lan-proxy serve -listen <LAN 주소:포트> -upstream <앱 주소> -dir <폴더>
package main

import (
	"bufio"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "certs":
		if err := runCerts(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "오류:", err)
			os.Exit(1)
		}
	case "serve":
		if err := runServe(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "쓰는 법: watchdog-lan-proxy certs -dir <폴더> -ip <LAN 주소>")
	fmt.Fprintln(os.Stderr, "        watchdog-lan-proxy serve -listen <LAN 주소:포트> -upstream <앱 주소> -dir <폴더>")
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	listen := fs.String("listen", "", "받을 주소(LAN 주소:포트). TLS와 평문 HTTP를 함께 받는다")
	upstream := fs.String("upstream", "", "와치독 월렛 주소(127.0.0.1의 앱 포트)")
	dir := fs.String("dir", "", "인증서 폴더(server.crt, server.key, ca.crt)")
	_ = fs.Parse(args)
	if *listen == "" || *upstream == "" || *dir == "" {
		return errors.New("-listen, -upstream, -dir를 모두 준다")
	}
	target, err := url.Parse(*upstream)
	if err != nil || target.Host == "" {
		return fmt.Errorf("upstream 주소가 틀렸다: %q", *upstream)
	}
	if h := target.Hostname(); h != "127.0.0.1" && h != "localhost" && h != "::1" {
		return fmt.Errorf("upstream은 이 서버 안(127.0.0.1)의 앱이어야 한다: %q", *upstream)
	}
	pair, err := loadServerPair(*dir)
	if err != nil {
		return err
	}

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return fmt.Errorf("주소를 열지 못했다: %w", err)
	}
	tlsLn := newChanListener(ln.Addr())
	httpLn := newChanListener(ln.Addr())

	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Host = r.In.Host
		},
		FlushInterval: -1,
	}
	// 앱 서버와 같은 시간 제한을 둔다. 쓰기 제한은 앱(60초)보다 조금 길게 둬 앱의 응답을 끊지 않는다.
	tlsSrv := &http.Server{
		Handler:           proxy,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	redirSrv := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), http.StatusMovedPermanently)
		}),
	}
	tlsCfg := &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{pair},
		NextProtos:   []string{"http/1.1"},
	}
	errc := make(chan error, 2)
	go func() { errc <- tlsSrv.Serve(tls.NewListener(tlsLn, tlsCfg)) }()
	go func() { errc <- redirSrv.Serve(httpLn) }()
	go acceptLoop(ln, tlsLn, httpLn)

	log.Printf("%s (https, http는 https로 넘김) -> %s", *listen, *upstream)
	return <-errc
}

// maxConns는 동시에 받는 연결 수의 상한이다. 넘으면 새 연결을 바로 닫는다.
const maxConns = 256

// limitConn은 닫힐 때 연결 자리를 한 번만 돌려준다.
type limitConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}

// acceptLoop는 연결의 첫 바이트로 TLS와 평문 HTTP를 가른다.
func acceptLoop(ln net.Listener, tlsLn, httpLn *chanListener) {
	slots := make(chan struct{}, maxConns)
	for {
		c, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			log.Printf("연결을 받지 못했다: %v", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			c.Close() // 자리가 없다
			continue
		}
		c = &limitConn{Conn: c, release: func() { <-slots }}
		go func(c net.Conn) {
			_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
			r := bufio.NewReader(c)
			b, err := r.Peek(1)
			_ = c.SetReadDeadline(time.Time{})
			if err != nil {
				c.Close()
				return
			}
			pc := &peekConn{Conn: c, r: r}
			if b[0] == 0x16 { // TLS 핸드셰이크 레코드
				tlsLn.push(pc)
			} else {
				httpLn.push(pc)
			}
		}(c)
	}
}

func loadServerPair(dir string) (tls.Certificate, error) {
	crt, err := os.ReadFile(filepath.Join(dir, "server.crt"))
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("서버 인증서를 읽지 못했다: %w", err)
	}
	// 브라우저가 체인을 받도록 CA 인증서를 뒤에 붙인다.
	if ca, err := os.ReadFile(filepath.Join(dir, "ca.crt")); err == nil {
		crt = append(crt, ca...)
	}
	key, err := os.ReadFile(filepath.Join(dir, "server.key"))
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("서버 개인 키를 읽지 못했다: %w", err)
	}
	pair, err := tls.X509KeyPair(crt, key)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("인증서와 키가 맞지 않는다: %w", err)
	}
	return pair, nil
}

// peekConn은 첫 바이트를 엿본 뒤에도 그 바이트를 다시 읽게 하는 연결이다.
type peekConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *peekConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// chanListener는 가른 연결을 http.Server에 건네는 리스너다.
type chanListener struct {
	addr net.Addr
	ch   chan net.Conn
	once sync.Once
	done chan struct{}
}

func newChanListener(addr net.Addr) *chanListener {
	return &chanListener{addr: addr, ch: make(chan net.Conn), done: make(chan struct{})}
}

func (l *chanListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *chanListener) Close() error   { l.once.Do(func() { close(l.done) }); return nil }
func (l *chanListener) Addr() net.Addr { return l.addr }

func (l *chanListener) push(c net.Conn) {
	select {
	case l.ch <- c:
	case <-l.done:
		c.Close()
	}
}
