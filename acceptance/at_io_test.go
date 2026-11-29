package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"strings"
	"testing"
)

// atIoMakeParts는 시험용 BBQr 인코더다(6.7.6절).
func atIoMakeParts(psbt []byte) []string {
	body := b32NoPad.EncodeToString(psbt)
	n := (len(body) + 367) / 368
	size := (len(body) + n - 1) / n
	size = (size + 7) / 8 * 8
	var parts []string
	for i := 0; i < n; i++ {
		lo, hi := i*size, (i+1)*size
		if lo > len(body) {
			lo = len(body)
		}
		if hi > len(body) {
			hi = len(body)
		}
		parts = append(parts, fmt.Sprintf("B$2P%s%s%s", atIoB36(n), atIoB36(i), body[lo:hi]))
	}
	return parts
}

func atIoB36(n int) string {
	const d = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	return string([]byte{d[n/36], d[n%36]})
}

func TestIoCheckBBQr(t *testing.T) {
	psbt := bytes.Repeat([]byte("psbt\xff\x01\x02abc"), 400)
	parts := atIoMakeParts(psbt)
	if len(parts) < 2 {
		t.Fatal("조각이 하나다")
	}
	if err := atIoCheckBBQr(parts, psbt); err != nil {
		t.Fatal(err)
	}
	if parts[0][:8] != "B$2P"+atIoB36(len(parts))+"00" {
		t.Error(parts[0][:8])
	}
	one := atIoMakeParts([]byte("psbt\xff\x00"))
	if len(one) != 1 || atIoCheckBBQr(one, []byte("psbt\xff\x00")) != nil {
		t.Error("조각 하나")
	}
	bad := func(name string, f func(p []string) []string) {
		p := append([]string(nil), parts...)
		if err := atIoCheckBBQr(f(p), psbt); err == nil {
			t.Errorf("%s를 받아들였다", name)
		}
	}
	bad("빈 목록", func(p []string) []string { return nil })
	bad("머리", func(p []string) []string { p[0] = "B$2Z" + p[0][4:]; return p })
	bad("전체 수", func(p []string) []string { p[1] = p[1][:4] + atIoB36(len(p)+1) + p[1][6:]; return p })
	bad("번호 순서", func(p []string) []string { p[0], p[1] = p[1], p[0]; return p })
	bad("소문자 번호", func(p []string) []string { p[2] = p[2][:6] + strings.ToLower("0A") + p[2][8:]; return p })
	bad("긴 조각", func(p []string) []string { p[0] += strings.Repeat("A", 9); return p })
	bad("본문 바뀜", func(p []string) []string {
		b := []byte(p[1])
		if b[10] == 'A' {
			b[10] = 'B'
		} else {
			b[10] = 'A'
		}
		p[1] = string(b)
		return p
	})
	bad("조각 빠짐", func(p []string) []string { return p[:len(p)-1] })
	if len(parts[0]) > 374 {
		t.Fatal("줄바꿈을 더하면 길이 검사에 먼저 걸린다")
	}
	bad("본문에 줄바꿈", func(p []string) []string { p[1] += "\r\n"; return p })
	bad("본문에 줄바꿈 LF", func(p []string) []string { p[0] += "\n"; return p })
	bad("본문에 소문자", func(p []string) []string { p[0] = p[0][:20] + "a" + p[0][21:]; return p })
	if atIoCheckBBQr(parts, append(psbt, 0)) == nil {
		t.Error("원본이 다른데 받아들였다")
	}
}

func TestIoBase36(t *testing.T) {
	for in, want := range map[string]int{"00": 0, "0A": 10, "10": 36, "ZZ": 1295} {
		if g, err := atIoBase36(in); err != nil || g != want {
			t.Errorf("%s: %d %v", in, g, err)
		}
	}
	for _, in := range []string{"", "0", "000", "0a", "0-", "é0"} {
		if _, err := atIoBase36(in); err == nil {
			t.Errorf("%q를 받아들였다", in)
		}
	}
}

func TestIoIsPNG(t *testing.T) {
	if !atIoIsPNG([]byte("\x89PNG\r\n\x1a\nxx")) {
		t.Error("PNG")
	}
	for _, b := range [][]byte{nil, []byte("\x89PNG"), []byte("\x89PNG\r\n\x1a\x0b"), []byte("GIF89a..")} {
		if atIoIsPNG(b) {
			t.Errorf("%q를 PNG로 봤다", b)
		}
	}
}

func TestIoMultipart(t *testing.T) {
	data := []byte("psbt\xff\x00binary\r\n--x")
	ct, body, err := atIoMultipart("file", "a.psbt", data)
	if err != nil {
		t.Fatal(err)
	}
	mt, params, err := mime.ParseMediaType(ct)
	if err != nil || mt != "multipart/form-data" {
		t.Fatal(ct, err)
	}
	r := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	p, err := r.NextPart()
	if err != nil || p.FormName() != "file" {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(p)
	if !bytes.Equal(got, data) {
		t.Error("본문이 다르다")
	}
}

func atIoU(txid string, vout, value, branch, index int64, locked, height string) atDraftUtxo {
	return atDraftUtxo{Txid: txid, Vout: vout, Value: value, Branch: &branch, Index: &index,
		BlockHeight: json.RawMessage(height), Locked: json.RawMessage(locked)}
}

func TestIoPickL(t *testing.T) {
	var us []atDraftUtxo
	for i := int64(0); i < 30; i++ {
		us = append(us, atIoU("t3", i, 100000, 0, 40+i, "null", "5"))
	}
	us = append(us, atIoU("x", 0, 50000000, 0, 1, "null", "5"))
	got, err := atIoPickL(us, "t3")
	if err != nil || len(got) != 30 {
		t.Fatal(len(got), err)
	}
	if _, err := atIoPickL(us[:29], "t3"); err == nil {
		t.Error("29개를 받아들였다")
	}
	if _, err := atIoPickL(us, ""); err == nil {
		t.Error("tx3 없이 골랐다")
	}
	if _, err := atIoPickL(us, "nope"); err == nil {
		t.Error("tx3 출력이 없는데 골랐다")
	}
	// 잠긴 것과 미확인은 센 후보가 아니다.
	l := append([]atDraftUtxo(nil), us[:30]...)
	l[0] = atIoU("t3", 0, 100000, 0, 40, "7", "5")
	if _, err := atIoPickL(l, "t3"); err == nil {
		t.Error("잠긴 UTXO를 후보로 셌다")
	}
	l[0] = atIoU("t3", 0, 100000, 0, 40, "null", "null")
	if _, err := atIoPickL(l, "t3"); err == nil {
		t.Error("미확인 UTXO를 후보로 셌다")
	}
	// 앞선 실행의 출력이 더 있어도 tx3의 30개만 쓴다. 늘 같은 기준이다.
	more := append([]atDraftUtxo(nil), us[:30]...)
	for i := int64(0); i < 30; i++ {
		more = append(more, atIoU("old", i, 100000, 0, 40+i, "null", "2"))
	}
	got, err = atIoPickL(more, "t3")
	if err != nil || len(got) != 30 || got[0].Txid != "t3" || got[29].Txid != "t3" {
		t.Fatal(len(got), err)
	}
	// tx3 출력이 31개(있을 수 없지만)면 정확히 30개가 아니므로 오류다.
	extra := append(append([]atDraftUtxo(nil), us[:30]...), atIoU("t3", 99, 100000, 0, 99, "null", "5"))
	if _, err := atIoPickL(extra, "t3"); err == nil {
		t.Error("31개를 받아들였다")
	}
}

func TestIoOutpointSet(t *testing.T) {
	if _, err := atIoOutpointSet([]atDraftDraftIn{{Txid: "a", Vout: 0}, {Txid: "a", Vout: 0}}); err == nil {
		t.Error("중복을 받아들였다")
	}
	m, err := atIoOutpointSet([]atDraftDraftIn{{Txid: "a", Vout: 0}, {Txid: "a", Vout: 1}})
	if err != nil || len(m) != 2 || !m["a:1"] {
		t.Error(m, err)
	}
}
