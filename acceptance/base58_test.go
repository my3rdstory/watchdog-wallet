package main

import (
	"bytes"
	"strings"
	"testing"
)

// 공개 확장 키 시험 값: BIP32 시험 벡터 1의 마스터 xpub.
const testXpub = "xpub661MyMwAqRbcFtXgS5sYJABqqG9YLmC4Q1Rdap9gSE8NqtwybGhePY2gZ29ESFjqJoCu1Rupje8YtGqsefD265TMg7usUDFdp6W1EGMcet8"

// testTpub은 시험 벡터 xpub의 버전 바이트만 tpub(0x043587CF)으로 바꾼 값이다.
var testTpub = func() string {
	s, err := setExtKeyVersion(testXpub, verTpub)
	if err != nil {
		panic(err)
	}
	return s
}()

func TestBase58Roundtrip(t *testing.T) {
	for _, in := range [][]byte{{}, {0}, {0, 0, 1, 2, 3}, {255, 254, 0}, bytes.Repeat([]byte{7}, 40)} {
		got, err := base58Decode(base58Encode(in))
		if err != nil || !bytes.Equal(got, in) {
			t.Fatalf("왕복 실패: %x -> %x (%v)", in, got, err)
		}
	}
	p, err := base58CheckDecode(testXpub)
	if err != nil {
		t.Fatal(err)
	}
	if len(p) != 78 {
		t.Fatalf("페이로드 길이 %d", len(p))
	}
	if base58CheckEncode(p) != testXpub {
		t.Fatal("check 왕복 실패")
	}
}

func TestBase58CheckDetectsError(t *testing.T) {
	bad := []byte(testXpub)
	if bad[20] == 'A' {
		bad[20] = 'B'
	} else {
		bad[20] = 'A'
	}
	if _, err := base58CheckDecode(string(bad)); err == nil {
		t.Fatal("체크섬 오류를 찾지 못했다")
	}
	if _, err := base58CheckDecode(testXpub + "0"); err == nil {
		t.Fatal("잘못된 문자를 찾지 못했다")
	}
	if _, err := base58CheckDecode("1"); err == nil {
		t.Fatal("짧은 입력을 찾지 못했다")
	}
}

func TestConvertTpub(t *testing.T) {
	for _, c := range []struct {
		ver    uint32
		prefix string
	}{{verUpub, "upub"}, {verVpub, "vpub"}, {verTpub, "tpub"}} {
		got, err := convertTpub(testTpub, c.ver)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(got, c.prefix) {
			t.Fatalf("%s 접두사가 아니다: %s", c.prefix, got)
		}
		// 페이로드는 버전 4바이트만 다르다.
		a, _ := base58CheckDecode(testTpub)
		b, err := base58CheckDecode(got)
		if err != nil || !bytes.Equal(a[4:], b[4:]) {
			t.Fatalf("버전 밖이 바뀌었다: %v", err)
		}
		// 다시 tpub으로 돌린다.
		back, err := setExtKeyVersion(got, verTpub)
		if err != nil || back != testTpub {
			t.Fatalf("되돌리기 실패: %v", err)
		}
	}
}

func TestConvertTpubRejectsNonTpub(t *testing.T) {
	if _, err := convertTpub(testXpub, verVpub); err == nil {
		t.Fatal("xpub 입력을 거부하지 않았다")
	}
	if _, err := convertTpub("tpubBAD", verVpub); err == nil {
		t.Fatal("깨진 입력을 거부하지 않았다")
	}
}
