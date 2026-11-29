package send

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func pattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + 3)
	}
	return b
}

func decodeParts(t *testing.T, parts []string) []byte {
	t.Helper()
	var body strings.Builder
	for i, p := range parts {
		if len(p) < 8 || p[:4] != "B$2P" {
			t.Fatalf("머리 꼴 %q", p)
		}
		if got := p[4:6]; got != base36x2(len(parts)) {
			t.Fatalf("전체 수 %q", got)
		}
		if got := p[6:8]; got != base36x2(i) {
			t.Fatalf("번호 %q", got)
		}
		if len(p) > 376 {
			t.Fatalf("조각 길이 %d", len(p))
		}
		body.WriteString(p[8:])
	}
	out, err := b32.DecodeString(body.String())
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestBBQrEmpty(t *testing.T) {
	if _, err := EncodeBBQr(nil); !errors.Is(err, ErrBBQrEmpty) {
		t.Fatalf("빈 입력 오류 %v", err)
	}
	if _, err := EncodeBBQr([]byte{}); !errors.Is(err, ErrBBQrEmpty) {
		t.Fatalf("빈 입력 오류 %v", err)
	}
}

func TestBBQrBoundary(t *testing.T) {
	// 230바이트는 base32 본문이 정확히 368자다.
	in := pattern(230)
	parts, err := EncodeBBQr(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 1 || len(parts[0]) != 8+368 || parts[0][:8] != "B$2P0100" {
		t.Fatalf("368자: 조각 %d개 %q", len(parts), parts[0][:8])
	}
	if !bytes.Equal(decodeParts(t, parts), in) {
		t.Fatal("되풀이가 다르다")
	}
	// 231바이트는 본문이 370자라 두 조각이다. 조각 길이 = ceil(370/2)=185를 8의 배수로 올린 192.
	in = pattern(231)
	parts, err = EncodeBBQr(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 2 || len(parts[0]) != 8+192 || len(parts[1]) != 8+(370-192) {
		t.Fatalf("369자 넘김: %d개 %d %d", len(parts), len(parts[0]), len(parts[len(parts)-1]))
	}
	if parts[0][:8] != "B$2P0200" || parts[1][:8] != "B$2P0201" {
		t.Fatalf("머리 %q %q", parts[0][:8], parts[1][:8])
	}
	if !bytes.Equal(decodeParts(t, parts), in) {
		t.Fatal("되풀이가 다르다")
	}
}

func TestBBQrBodyLen369(t *testing.T) {
	// 본문 369자 계획: 두 조각, 앞 조각 192.
	p, c := bbqrPlan(369)
	if p != 2 || c != 192 {
		t.Fatalf("계획 %d %d", p, c)
	}
	p, c = bbqrPlan(368)
	if p != 1 || c != 368 {
		t.Fatalf("계획 %d %d", p, c)
	}
}

func TestBBQrLarge(t *testing.T) {
	for _, n := range []int{1000, 5000, 20000, 100000} {
		in := pattern(n)
		parts, err := EncodeBBQr(in)
		if err != nil {
			t.Fatal(err)
		}
		cnt, _ := BBQrPartCount(n)
		if cnt != len(parts) {
			t.Fatalf("조각 수 %d != %d", cnt, len(parts))
		}
		if !bytes.Equal(decodeParts(t, parts), in) {
			t.Fatalf("%d바이트: 되풀이가 다르다", n)
		}
		again, _ := EncodeBBQr(in)
		if strings.Join(again, "|") != strings.Join(parts, "|") {
			t.Fatal("같은 입력이 다른 조각이 됐다")
		}
	}
}

func TestBBQrTooBig(t *testing.T) {
	// 조각 수 1295가 되는 가장 큰 본문은 1295*368자다: 바이트로 floor(1295*368*5/8).
	max := 1295 * 368 * 5 / 8
	parts, err := EncodeBBQr(pattern(max))
	if err != nil {
		t.Fatalf("한도 입력: %v", err)
	}
	if len(parts) != 1295 || parts[1294][4:8] != "ZZZY" {
		t.Fatalf("한도 입력: %d개 %q", len(parts), parts[len(parts)-1][:8])
	}
	if !bytes.Equal(decodeParts(t, parts), pattern(max)) {
		t.Fatal("한도 입력 되풀이가 다르다")
	}
	if _, err := EncodeBBQr(pattern(max + 5)); !errors.Is(err, ErrBBQrTooBig) {
		t.Fatalf("1295 초과 오류 %v", err)
	}
	if n, err := BBQrPartCount(max + 5); !errors.Is(err, ErrBBQrTooBig) || n != 1296 {
		t.Fatalf("개수 %d %v", n, err)
	}
}

// 모든 본문 길이에서 조각이 안 비고, 길이가 376 이하이며, 합이 본문과 같다.
func TestBBQrPlanExhaustive(t *testing.T) {
	for n := 1; n <= BBQrMaxParts*BBQrMaxBody; n++ {
		p, c := bbqrPlan(n)
		if c > BBQrMaxBody || c%8 != 0 || p*c < n || (p-1)*c >= n {
			t.Fatalf("본문 %d: 조각 %d, 길이 %d", n, p, c)
		}
	}
}
