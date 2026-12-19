package account

import (
	"encoding/binary"
	"strings"
	"testing"
)

func hx(s string) []byte {
	b := make([]byte, len(s)/2)
	for i := range b {
		var v byte
		for _, c := range []byte(s[2*i : 2*i+2]) {
			v <<= 4
			switch {
			case c >= 'a':
				v |= c - 'a' + 10
			default:
				v |= c - '0'
			}
		}
		b[i] = v
	}
	return b
}

// payload는 실행 중에 78바이트 확장 키 페이로드를 조립한다.
func payload(version string, depth byte, parent string, child uint32) []byte {
	p := make([]byte, 0, 78)
	p = append(p, hx(version)...)
	p = append(p, depth)
	p = append(p, hx(parent)...)
	p = binary.BigEndian.AppendUint32(p, child)
	p = append(p, make([]byte, 32)...) // 체인 코드
	for i := 13; i < 45; i++ {
		p[i] = byte(i)
	}
	p = append(p, 0x02)
	p = append(p, make([]byte, 32)...)
	return p
}

func mk(version string, depth byte, parent string, child uint32) string {
	return encodeCheck(payload(version, depth, parent, child))
}

const hd = uint32(1) << 31

func isErr(t *testing.T, err error, want string) {
	t.Helper()
	ie, ok := err.(*InputError)
	if !ok {
		t.Fatalf("InputError가 아니다: %v", err)
	}
	if !strings.Contains(ie.Msg, want) {
		t.Fatalf("문구 %q에 %q가 없다", ie.Msg, want)
	}
}

func TestPrivateVersions(t *testing.T) {
	for _, v := range []string{"0488ade4", "049d7878", "04b2430c", "04358394", "044a4e28", "045f18bc"} {
		k := mk(v, 3, "d34db33f", hd)
		for _, in := range []string{k, "[d34db33f/84h/1h/0h]" + k, "wpkh(" + k + "/0/*)"} {
			if !LooksSecret(in) {
				t.Errorf("%s 꼴을 놓쳤다", v)
			}
			if !LooksSecretXpubField(in) {
				t.Errorf("%s 꼴을 xpub 칸에서 놓쳤다", v)
			}
		}
	}
}

func TestMnemonic(t *testing.T) {
	nato := "alpha bravo charlie delta echo foxtrot golf hotel india juliet kilo lima"
	if !LooksSecret(nato) {
		t.Error("영문 12낱말")
	}
	if !LooksSecret("Alpha" + nato[5:]) {
		t.Error("첫 글자 대문자")
	}
	if !LooksSecret("사과 바다 하늘 구름 나무 바람 강물 햇살 아침 저녁 노을 별빛") {
		t.Error("한글 12낱말")
	}
	if !LooksSecret(strings.ReplaceAll(nato, " ", ",")) {
		t.Error("쉼표")
	}
	if LooksSecret("alpha bravo charlie delta echo foxtrot golf hotel india juliet kilo") {
		t.Error("11낱말은 통과해야 한다")
	}
	if LooksSecret("alpha bravo charlie delta echo foxtrot golf hotel india juliet kilo lima12") {
		t.Error("숫자 섞인 낱말은 세지 않는다")
	}
}

func TestWIFAndHex(t *testing.T) {
	for _, n := range []int{51, 50, 49} {
		w := "c" + strings.Repeat("1", n)
		if got := LooksSecret(w); got != (n >= 50) {
			t.Errorf("WIF 길이 %d: %v", n+1, got)
		}
	}
	if !LooksSecret("(K" + strings.Repeat("2", 50) + ")") {
		t.Error("괄호 안 WIF")
	}
	h := strings.Repeat("aB3", 21) + "f"
	if LooksSecret(h) || !LooksSecretXpubField(" "+h+" ") {
		t.Error("16진수 64자는 xpub 칸만")
	}
	if LooksSecretXpubField(h + "0") {
		t.Error("65자는 통과")
	}
}

func TestBenign(t *testing.T) {
	k := mk("043587cf", 3, "d34db33f", hd)
	for _, in := range []string{k, "[d34db33f/84h/1h/0h]" + k, "내 지갑 1", "m/84'/1'/0'", "d34db33f", ""} {
		if LooksSecret(in) || LooksSecretXpubField(in) {
			t.Errorf("잘못 걸렸다: %.12q", in)
		}
	}
}

func TestParseVersions(t *testing.T) {
	norm := mk("0488b21e", 3, "d34db33f", hd)
	normT := mk("043587cf", 3, "d34db33f", hd)
	cases := []struct{ ver, net, prefix, want string }{
		{"0488b21e", Mainnet, "xpub", norm},
		{"049d7cb2", Mainnet, "ypub", norm},
		{"04b24746", Mainnet, "zpub", norm},
		{"043587cf", Testnet4, "tpub", normT},
		{"044a5262", Testnet4, "upub", normT},
		{"045f1cf6", Testnet4, "vpub", normT},
	}
	for _, c := range cases {
		k, err := ParseExtendedKey(" "+mk(c.ver, 3, "d34db33f", hd)+" ", c.net)
		if err != nil {
			t.Fatal(c.prefix, err)
		}
		if k.Normalized != c.want || k.Prefix != c.prefix || k.Depth != 3 || k.ParentFP != "d34db33f" || k.ChildNum != hd {
			t.Errorf("%s: %+v", c.prefix, k)
		}
	}
}

func TestNetworkMismatch(t *testing.T) {
	_, err := ParseExtendedKey(mk("0488b21e", 3, "d34db33f", hd), Testnet4)
	if err == nil || err.Error() != "이 네트워크(testnet4)의 확장 공개 키가 아니다. tpub, upub, vpub 가운데 하나를 넣는다." {
		t.Fatal(err)
	}
	_, err = ParseExtendedKey(mk("045f1cf6", 3, "d34db33f", hd), Mainnet)
	isErr(t, err, "이 네트워크(mainnet)의 확장 공개 키가 아니다. xpub, ypub, zpub 가운데 하나를 넣는다.")
}

func TestMalformedKeys(t *testing.T) {
	good := mk("043587cf", 3, "d34db33f", hd)
	broken := good[:len(good)-1] + map[bool]string{true: "2", false: "3"}[good[len(good)-1] != '2']
	_, err := ParseExtendedKey(broken, Testnet4)
	isErr(t, err, "확장 공개 키 형식이 아니다")
	_, err = ParseExtendedKey(encodeCheck(payload("043587cf", 3, "d34db33f", 0)[:77]), Testnet4)
	isErr(t, err, "확장 공개 키 형식이 아니다")
	_, err = ParseExtendedKey(mk("0488ade4", 3, "d34db33f", 0), Testnet4)
	isErr(t, err, "확장 공개 키 형식이 아니다")
	p := payload("043587cf", 3, "d34db33f", 0)
	p[45] = 0x04
	_, err = ParseExtendedKey(encodeCheck(p), Testnet4)
	isErr(t, err, "공개 키 부분")
	if _, err = ParseExtendedKey("", Testnet4); err == nil {
		t.Error("빈 값")
	}
}

func TestScriptTypeCompat(t *testing.T) {
	cases := []struct {
		ver, net, script, want string
	}{
		{"049d7cb2", Mainnet, NestedSegwit, ""},
		{"049d7cb2", Mainnet, NativeSegwit, "ypub는 네스티드 세그윗 계정에만 쓴다"},
		{"04b24746", Mainnet, NativeSegwit, ""},
		{"04b24746", Mainnet, Legacy, "zpub는 네이티브 세그윗 계정에만 쓴다"},
		{"044a5262", Testnet4, NativeSegwit, "upub는 네스티드 세그윗 계정에만 쓴다"},
		{"045f1cf6", Testnet4, NestedSegwit, "vpub는 네이티브 세그윗 계정에만 쓴다"},
		{"043587cf", Testnet4, Legacy, ""},
		{"0488b21e", Mainnet, NativeSegwit, ""},
	}
	for _, c := range cases {
		k, err := ParseExtendedKey(mk(c.ver, 3, "d34db33f", hd), c.net)
		if err != nil {
			t.Fatal(err)
		}
		err = k.CheckScriptType(c.script)
		if c.want == "" && err != nil {
			t.Errorf("%s/%s: %v", c.ver, c.script, err)
		} else if c.want != "" {
			isErr(t, err, c.want)
		}
	}
}

func TestNormalizePath(t *testing.T) {
	for _, in := range []string{"m/84'/1'/0'", "m/84h/1h/0h", "84h/1h/0h", "84H/1H/0H", "84'/1h/0H", "084h/01h/00h"} {
		got, steps, err := NormalizePath(in)
		if err != nil || got != "84h/1h/0h" || len(steps) != 3 || steps[0] != 84+hd {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	if g, _, _ := NormalizePath("48h/1h/0h/2"); g != "48h/1h/0h/2" {
		t.Error(g)
	}
	bad := []string{"", "m", "m/", "84h//0h", "84h/", "/84h", "-1h/0", "+1h", "84h/ 1h", "84 h", "1hh", "h", "2147483648", "84x",
		"1/2/3/4/5/6/7/8/9/10/11", "99999999999999999999999"}
	for _, in := range bad {
		if _, _, err := NormalizePath(in); err == nil {
			t.Errorf("%q는 오류여야 한다", in)
		}
	}
	if _, _, err := NormalizePath("2147483647h"); err != nil {
		t.Error(err)
	}
}

func TestFingerprint(t *testing.T) {
	if f, err := NormalizeFingerprint(" D34DB33F "); err != nil || f != "d34db33f" {
		t.Error(f, err)
	}
	for _, in := range []string{"", "d34db33", "d34db33ff", "d34db33g"} {
		if _, err := NormalizeFingerprint(in); err == nil {
			t.Error(in)
		}
	}
}

func TestSplitXpubField(t *testing.T) {
	o, key, err := SplitXpubField(" [D34DB33F/84'/1'/0']abc ")
	if err != nil || o == nil || o.Fingerprint != "d34db33f" || o.Path != "84h/1h/0h" || key != "abc" {
		t.Error(o, key, err)
	}
	o, key, err = SplitXpubField(" abc ")
	if err != nil || o != nil || key != "abc" {
		t.Error(o, key, err)
	}
	if _, _, err = SplitXpubField("[d34db33f/84h"); err == nil {
		t.Error("닫히지 않은 대괄호")
	}
}

func TestResolveOrigin(t *testing.T) {
	att := &Origin{Fingerprint: "d34db33f", Path: "84h/1h/0h", Steps: []uint32{84 + hd, 1 + hd, hd}}
	r, err := ResolveOrigin(att, "", "")
	if err != nil || r.Fingerprint != "d34db33f" || r.Path != "84h/1h/0h" {
		t.Fatal(r, err)
	}
	r, err = ResolveOrigin(nil, " D34DB33F ", "m/84'/1'/0'")
	if err != nil || r.Fingerprint != "d34db33f" || r.Path != "84h/1h/0h" || len(r.Steps) != 3 {
		t.Fatal(r, err)
	}
	if _, err = ResolveOrigin(att, "d34db33f", "84H/1H/0H"); err != nil {
		t.Error("같은 값", err)
	}
	if _, err = ResolveOrigin(att, "d34db33f", ""); err != nil {
		t.Error("칸 하나만 견준다", err)
	}
	if _, err = ResolveOrigin(att, "", "84h/1h/0h"); err != nil {
		t.Error(err)
	}
	mismatch := "xpub 칸의 키 출처와 마스터 지문, 파생 경로 칸의 값이 다르다"
	_, err = ResolveOrigin(att, "00000000", "")
	isErr(t, err, mismatch)
	_, err = ResolveOrigin(att, "", "84h/1h/1h")
	isErr(t, err, mismatch)
	// path 칸의 [지문/경로] 꼴
	if r, err = ResolveOrigin(nil, "", "[d34db33f/84h/1h/0h]"); err != nil || r.Path != "84h/1h/0h" {
		t.Error(r, err)
	}
	_, err = ResolveOrigin(nil, "00000000", "[d34db33f/84h/1h/0h]")
	isErr(t, err, mismatch)
	_, err = ResolveOrigin(att, "", "[d34db33f/84h/1h/1h]")
	isErr(t, err, mismatch)
	_, err = ResolveOrigin(nil, "", "[d34db33f/84h/1h/0h]x")
	if err == nil {
		t.Error("] 뒤 글자")
	}
	// 없음, 하나만
	_, err = ResolveOrigin(nil, "", "")
	isErr(t, err, "마스터 지문과 파생 경로를 넣는다")
	_, err = ResolveOrigin(nil, "d34db33f", "")
	isErr(t, err, "파생 경로를 넣는다")
	_, err = ResolveOrigin(nil, "", "84h/1h/0h")
	isErr(t, err, "마스터 지문을 넣는다")
	_, err = ResolveOrigin(nil, "zz", "84h/1h/0h")
	isErr(t, err, "16진수 8자")
}

func TestCheckOrigin(t *testing.T) {
	o := &Origin{Fingerprint: "d34db33f", Path: "84h/1h/0h", Steps: []uint32{84 + hd, 1 + hd, hd}}
	k, _ := ParseExtendedKey(mk("043587cf", 3, "01020304", hd), Testnet4)
	if err := CheckOrigin(k, o); err != nil {
		t.Fatal(err)
	}
	k0, _ := ParseExtendedKey(mk("043587cf", 0, "00000000", 0), Testnet4)
	isErr(t, CheckOrigin(k0, o), "계정 단계의 xpub를 넣는다")
	k2, _ := ParseExtendedKey(mk("043587cf", 2, "01020304", hd), Testnet4)
	err := CheckOrigin(k2, o)
	if err == nil || err.Error() != "파생 경로의 단계 수(3)가 xpub의 깊이(2)와 다르다" {
		t.Error(err)
	}
	kl, _ := ParseExtendedKey(mk("043587cf", 3, "01020304", 0), Testnet4)
	err = CheckOrigin(kl, o)
	if err == nil || err.Error() != "파생 경로의 마지막 단계가 xpub의 자식 번호와 다르다" {
		t.Error(err)
	}
	// 깊이 1
	o1 := &Origin{Fingerprint: "d34db33f", Path: "0h", Steps: []uint32{hd}}
	k1, _ := ParseExtendedKey(mk("043587cf", 1, "d34db33f", hd), Testnet4)
	if err := CheckOrigin(k1, o1); err != nil {
		t.Error(err)
	}
	k1b, _ := ParseExtendedKey(mk("043587cf", 1, "01020304", hd), Testnet4)
	if err := CheckOrigin(k1b, o1); err == nil {
		t.Error("부모 지문이 다르면 오류")
	}
	// 관례와 다른 목적, 코인 종류는 받는다
	oo := &Origin{Fingerprint: "d34db33f", Path: "7h/9h/0h", Steps: []uint32{7 + hd, 9 + hd, hd}}
	if err := CheckOrigin(k, oo); err != nil {
		t.Error(err)
	}
}

func TestDescriptors(t *testing.T) {
	k, _ := ParseExtendedKey(mk("043587cf", 3, "01020304", hd), Testnet4)
	o := &Origin{Fingerprint: "d34db33f", Path: "84h/1h/0h"}
	pre := "[d34db33f/84h/1h/0h]" + k.Normalized
	want := map[string][2]string{
		NativeSegwit: {"wpkh(" + pre + "/0/*)", "wpkh(" + pre + "/1/*)"},
		NestedSegwit: {"sh(wpkh(" + pre + "/0/*))", "sh(wpkh(" + pre + "/1/*))"},
		Legacy:       {"pkh(" + pre + "/0/*)", "pkh(" + pre + "/1/*)"},
	}
	for st, w := range want {
		e, i, err := Descriptors(st, o, k)
		if err != nil || e != w[0] || i != w[1] {
			t.Errorf("%s: %q %q %v", st, e, i, err)
		}
	}
	if _, _, err := Descriptors("tr", o, k); err == nil {
		t.Error("tr은 만들지 않는다")
	}
}

func TestUnknownNetwork(t *testing.T) {
	for _, n := range []string{"", "signet", "Mainnet"} {
		_, err := ParseExtendedKey(mk("043587cf", 3, "d34db33f", hd), n)
		if err == nil {
			t.Fatalf("%q는 오류여야 한다", n)
		}
		if _, ok := err.(*InputError); ok {
			t.Errorf("%q: 내부 오류여야 한다", n)
		}
	}
}
