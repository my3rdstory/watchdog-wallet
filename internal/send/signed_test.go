package send

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"math/big"
	"strings"
	"testing"

	"watchdog-wallet/internal/corerpc"
)

func psbtBytes(n int) []byte {
	return append(append([]byte{}, psbtMagic...), bytes.Repeat([]byte{7}, n)...)
}

// 확장 개인 키는 실행 중에 만든다. 저장소에 문자열을 두지 않는다(PRD 6.4.4절).
func b58check(payload []byte) string {
	const alpha = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	h := sha256.Sum256(payload)
	h = sha256.Sum256(h[:])
	data := append(append([]byte{}, payload...), h[:4]...)
	n := new(big.Int).SetBytes(data)
	var out []byte
	m, z := new(big.Int), big.NewInt(58)
	for n.Sign() > 0 {
		n.DivMod(n, z, m)
		out = append([]byte{alpha[m.Int64()]}, out...)
	}
	return string(out)
}

func fakeExtPriv() string {
	p := append([]byte{0x04, 0x35, 0x83, 0x94}, bytes.Repeat([]byte{3}, 74)...) // tprv 버전 바이트
	return b58check(p)
}

func TestClassifySigned(t *testing.T) {
	p := psbtBytes(40)
	b64 := base64.StdEncoding.EncodeToString(p)
	hx := hex.EncodeToString(p)
	rawHex := strings.Repeat("ab", 60) // 120자
	cases := []struct {
		name    string
		payload string
		file    []byte
		kind    SignedKind
		data    string
		err     error
	}{
		{"base64 글자", b64, nil, SignedPSBT, b64, nil},
		{"base64 앞뒤 공백", "  \n" + b64 + "\r\n ", nil, SignedPSBT, b64, nil},
		{"hex PSBT 소문자", hx, nil, SignedPSBT, b64, nil},
		{"hex PSBT 대문자", strings.ToUpper(hx), nil, SignedPSBT, b64, nil},
		{"hex PSBT 공백", " " + hx + "\n", nil, SignedPSBT, b64, nil},
		{"이진 파일", "", p, SignedPSBT, b64, nil},
		{"파일이 payload보다 앞선다", "hello", p, SignedPSBT, b64, nil},
		{"글자 파일 base64", "", []byte(b64 + "\n"), SignedPSBT, b64, nil},
		{"글자 파일 hex 원시 거래", "", []byte(rawHex), SignedRawTx, rawHex, nil},
		{"원시 거래 120자", rawHex, nil, SignedRawTx, rawHex, nil},
		{"원시 거래 대문자는 소문자로", strings.ToUpper(rawHex), nil, SignedRawTx, rawHex, nil},
		{"원시 거래 118자", strings.Repeat("ab", 59), nil, 0, "", ErrSignedFormat},
		{"원시 거래 홀수 길이 121자", rawHex + "a", nil, 0, "", ErrSignedFormat},
		{"hello", "hello", nil, 0, "", ErrSignedFormat},
		{"둘 다 비었다", "", nil, 0, "", ErrSignedFormat},
		{"공백만", "  \n ", nil, 0, "", ErrSignedFormat},
		{"UTF-8이 아닌 파일", "", []byte{0xff, 0xfe, 0x00, 'a'}, 0, "", ErrSignedFormat},
		{"base64지만 PSBT가 아니다", base64.StdEncoding.EncodeToString([]byte("not a psbt at all")), nil, 0, "", ErrSignedFormat},
		{"비밀값 payload", fakeExtPriv(), nil, 0, "", ErrSignedSecret},
		{"비밀값 글자 파일", "", []byte("wpkh(" + fakeExtPriv() + ")"), 0, "", ErrSignedSecret},
		{"12낱말(BIP39 아님)", "alpha bravo charlie delta echo foxtrot golf hotel india juliet kilo lima", nil, 0, "", ErrSignedSecret},
	}
	for _, c := range cases {
		got, err := ClassifySigned(c.payload, c.file)
		if c.err != nil {
			if !errors.Is(err, c.err) {
				t.Errorf("%s: 오류 %v, 기대 %v", c.name, err, c.err)
			}
			continue
		}
		if err != nil || got.Kind != c.kind || got.Data != c.data {
			t.Errorf("%s: %+v %v", c.name, got, err)
		}
	}
}

func TestClassifySignedErrorsHideInput(t *testing.T) {
	_, err := ClassifySigned(fakeExtPriv(), nil)
	if err == nil || strings.Contains(err.Error(), fakeExtPriv()) {
		t.Fatal("오류에 입력이 있다")
	}
	_, err = ClassifySigned("hello-secret-ish", nil)
	if err == nil || strings.Contains(err.Error(), "hello-secret-ish") {
		t.Fatal("오류에 입력이 있다")
	}
}

func TestLooksSecretSigned(t *testing.T) {
	if !LooksSecretSigned(fakeExtPriv(), nil) || !LooksSecretSigned("", []byte(fakeExtPriv())) {
		t.Fatal("비밀값을 놓쳤다")
	}
	if LooksSecretSigned("", psbtBytes(10)) || LooksSecretSigned("hello", nil) {
		t.Fatal("잘못 걸렀다")
	}
	// 파일을 쓰더라도 payload의 비밀값은 거른다.
	if !LooksSecretSigned(fakeExtPriv(), psbtBytes(10)) {
		t.Fatal("payload의 비밀값을 놓쳤다")
	}
}

func baseTx() (*corerpc.DecodedTx, *corerpc.DecodedPSBT) {
	s := &corerpc.DecodedTx{TxID: "t", Version: 2, LockTime: 0,
		Vin:  []corerpc.DecodedVin{{TxID: "aa", Vout: 0, Sequence: 4294967293}, {TxID: "bb", Vout: 2, Sequence: 4294967293}},
		Vout: []corerpc.DecodedVout{{Sats: 1000, SPKHex: "0014aa"}, {Sats: 2000, SPKHex: "0014bb"}}}
	d := &corerpc.DecodedPSBT{HasTx: true, TxVersion: 2, LockTime: 0,
		Vin:  append([]corerpc.DecodedVin{}, s.Vin...),
		Vout: append([]corerpc.DecodedVout{}, s.Vout...)}
	return s, d
}

func TestSameTx(t *testing.T) {
	s, d := baseTx()
	if !SameTx(s, d) {
		t.Fatal("같은 거래가 다르다고 나왔다")
	}
	muts := map[string]func(s *corerpc.DecodedTx){
		"version":      func(s *corerpc.DecodedTx) { s.Version = 1 },
		"locktime":     func(s *corerpc.DecodedTx) { s.LockTime = 5 },
		"입력 수":         func(s *corerpc.DecodedTx) { s.Vin = s.Vin[:1] },
		"입력 txid":      func(s *corerpc.DecodedTx) { s.Vin[1].TxID = "cc" },
		"입력 순서":        func(s *corerpc.DecodedTx) { s.Vin[0], s.Vin[1] = s.Vin[1], s.Vin[0] },
		"입력 vout":      func(s *corerpc.DecodedTx) { s.Vin[0].Vout = 1 },
		"입력 sequence":  func(s *corerpc.DecodedTx) { s.Vin[0].Sequence = 4294967295 },
		"출력 수":         func(s *corerpc.DecodedTx) { s.Vout = s.Vout[:1] },
		"출력 금액":        func(s *corerpc.DecodedTx) { s.Vout[1].Sats = 2001 },
		"출력 순서":        func(s *corerpc.DecodedTx) { s.Vout[0], s.Vout[1] = s.Vout[1], s.Vout[0] },
		"출력 scriptHex": func(s *corerpc.DecodedTx) { s.Vout[0].SPKHex = "0014ab" },
	}
	for name, m := range muts {
		s, d := baseTx()
		m(s)
		if SameTx(s, d) {
			t.Errorf("%s가 달라도 같다고 나왔다", name)
		}
	}
	s, d = baseTx()
	d.HasTx = false
	if SameTx(s, d) || SameTx(nil, d) || SameTx(s, nil) {
		t.Fatal("tx 없는 초안이나 nil은 다르다")
	}
}
