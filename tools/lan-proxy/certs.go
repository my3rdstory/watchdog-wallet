package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"
)

const (
	caValidity     = 10 * 365 * 24 * time.Hour
	serverValidity = 825 * 24 * time.Hour // 애플 기기가 받는 서버 인증서의 최대 기간
	renewBefore    = 30 * 24 * time.Hour
)

// runCerts는 로컬 CA와 LAN 주소의 서버 인증서를 만든다. 이미 쓸 수 있는 파일은 두고,
// 바꿔야 하는 파일은 지우지 않고 이름을 바꿔 남긴다.
func runCerts(args []string) error {
	fs := flag.NewFlagSet("certs", flag.ExitOnError)
	dir := fs.String("dir", "", "인증서 폴더")
	ipStr := fs.String("ip", "", "서버 인증서에 넣을 LAN 주소(IPv4)")
	_ = fs.Parse(args)
	ip := net.ParseIP(*ipStr)
	if *dir == "" || ip == nil || ip.To4() == nil {
		return errors.New("-dir와 IPv4 -ip를 준다")
	}
	if !ip.IsPrivate() {
		return errors.New("-ip는 LAN의 사설 주소(10.x, 172.16~31.x, 192.168.x)여야 한다")
	}
	if err := os.MkdirAll(*dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(*dir, 0o700); err != nil {
		return err
	}

	caCrtPath, caKeyPath := filepath.Join(*dir, "ca.crt"), filepath.Join(*dir, "ca.key")
	caCert, caKey, err := loadPair(caCrtPath, caKeyPath)
	if err != nil || time.Until(caCert.NotAfter) < renewBefore {
		if err := setAside(caCrtPath, caKeyPath); err != nil {
			return err
		}
		caCert, caKey, err = makeCA(caCrtPath, caKeyPath)
		if err != nil {
			return err
		}
		fmt.Println("로컬 CA를 만들었다:", caCrtPath)
	} else {
		fmt.Println("로컬 CA를 그대로 쓴다:", caCrtPath)
		if !caConstrained(caCert) {
			fmt.Println("주의: 이 CA는 예전 판이 만든 것이라 이름 제한이 없다(사설 IP 밖의 인증서도 만들 수 있다).")
			fmt.Println("  바꾸려면 ca.crt와 ca.key를 다른 곳으로 옮기고 이 명령을 다시 실행한 뒤, 새 ca.crt를 기기마다 다시 설치한다.")
		}
	}

	srvCrtPath, srvKeyPath := filepath.Join(*dir, "server.crt"), filepath.Join(*dir, "server.key")
	if c, _, err := loadPair(srvCrtPath, srvKeyPath); err == nil && serverOK(c, caCert, ip) {
		fmt.Println("서버 인증서를 그대로 쓴다:", srvCrtPath)
	} else {
		if err := setAside(srvCrtPath, srvKeyPath); err != nil {
			return err
		}
		if err := makeServer(srvCrtPath, srvKeyPath, caCert, caKey, ip); err != nil {
			return err
		}
		fmt.Println("서버 인증서를 만들었다:", srvCrtPath, "(주소", ip.String()+")")
	}
	fmt.Println("접속할 기기에 설치할 CA 인증서:", caCrtPath)
	return nil
}

func serverOK(c, ca *x509.Certificate, ip net.IP) bool {
	if time.Until(c.NotAfter) < renewBefore || c.CheckSignatureFrom(ca) != nil {
		return false
	}
	for _, a := range c.IPAddresses {
		if a.Equal(ip) {
			return true
		}
	}
	return false
}

func makeCA(crtPath, keyPath string) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	host, _ := os.Hostname()
	tmpl := &x509.Certificate{
		SerialNumber:          serial(),
		Subject:               pkix.Name{CommonName: "Watchdog Wallet LAN CA (" + host + ")"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(caValidity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
		// 이름 제한: 이 CA로는 LAN 사설 주소의 인증서만 쓸모가 있다. 키가 새어도 다른 사이트를
		// 가장하는 인증서를 기기가 믿지 않는다. DNS 이름은 쓰지 않으므로 예약된 .invalid만 허용한다.
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         []string{"invalid"},
		PermittedIPRanges:           privateRanges(),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	if err := writePair(crtPath, keyPath, der, key); err != nil {
		return nil, nil, err
	}
	c, err := x509.ParseCertificate(der)
	return c, key, err
}

// privateRanges는 CA가 허용하는 IP 범위다(RFC 1918 사설 IPv4).
func privateRanges() []*net.IPNet {
	var out []*net.IPNet
	for _, c := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"} {
		_, n, _ := net.ParseCIDR(c)
		out = append(out, n)
	}
	return out
}

// caConstrained는 CA에 이름 제한이 있는지 본다.
func caConstrained(c *x509.Certificate) bool {
	return c.PermittedDNSDomainsCritical && len(c.PermittedIPRanges) > 0
}

func makeServer(crtPath, keyPath string, ca *x509.Certificate, caKey *ecdsa.PrivateKey, ip net.IP) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial(),
		// CN은 호스트 이름 모양이 아닌 글로 둔다. 주소는 SAN(IPAddresses)에만 넣는다.
		// IP 모양의 CN은 OpenSSL 등이 DNS 이름으로 보고 CA의 이름 제한에 걸리게 한다.
		Subject:     pkix.Name{CommonName: "Watchdog Wallet LAN server"},
		NotBefore:   time.Now().Add(-time.Hour),
		NotAfter:    time.Now().Add(serverValidity),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses: []net.IP{ip},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		return err
	}
	return writePair(crtPath, keyPath, der, key)
}

func writePair(crtPath, keyPath string, der []byte, key *ecdsa.PrivateKey) error {
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(crtPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return err
	}
	// 인증서는 공개 정보다. umask와 상관없이 다른 기기로 옮기기 쉽게 0644로 둔다.
	return os.Chmod(crtPath, 0o644)
}

func loadPair(crtPath, keyPath string) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	cb, err := os.ReadFile(crtPath)
	if err != nil {
		return nil, nil, err
	}
	kb, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, nil, err
	}
	cp, _ := pem.Decode(cb)
	kp, _ := pem.Decode(kb)
	if cp == nil || kp == nil {
		return nil, nil, errors.New("PEM이 아니다")
	}
	c, err := x509.ParseCertificate(cp.Bytes)
	if err != nil {
		return nil, nil, err
	}
	k, err := x509.ParseECPrivateKey(kp.Bytes)
	if err != nil {
		return nil, nil, err
	}
	return c, k, nil
}

// setAside는 있는 파일을 지우지 않고 .old-<시각>으로 옮긴다.
func setAside(paths ...string) error {
	stamp := time.Now().Format("20060102-150405")
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			if err := os.Rename(p, p+".old-"+stamp); err != nil {
				return err
			}
		}
	}
	return nil
}

func serial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 126))
	if err != nil {
		panic(err)
	}
	return n
}
