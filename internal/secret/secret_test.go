package secret

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestCreateFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := Create(dir); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, KeyFileName)
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("권한 %o", fi.Mode().Perm())
	}
	data, _ := os.ReadFile(p)
	if !regexp.MustCompile(`^[0-9a-f]{64}\n$`).Match(data) {
		t.Fatalf("내용 꼴이 다르다(길이 %d)", len(data))
	}
	if _, err := Create(dir); err == nil {
		t.Fatal("이미 있는데 Create가 성공했다")
	}
	after, _ := os.ReadFile(p)
	if !bytes.Equal(data, after) {
		t.Fatal("키를 덮어썼다")
	}
	if _, err := Load(dir); err != nil {
		t.Fatal(err)
	}
}

func TestLoadModes(t *testing.T) {
	dir := t.TempDir()
	if _, err := Create(dir); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, KeyFileName)
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "chmod 600 "+p) {
		t.Fatalf("0644: %v", err)
	}
	if err := os.Chmod(p, 0o400); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err != nil {
		t.Fatalf("0400: %v", err)
	}
}

func TestLoadBadContent(t *testing.T) {
	good := strings.Repeat("ab", 32)
	for name, content := range map[string]string{
		"짧음":      "abcd\n",
		"대문자":     strings.ToUpper(good) + "\n",
		"16진수 아님": strings.Repeat("zz", 32) + "\n",
		"빈 파일":    "",
		"줄바꿈 둘":   good + "\n\n",
		"길다":      good + "00\n",
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, KeyFileName), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Load(dir)
		if err == nil {
			t.Fatalf("%s: 받아들였다", name)
		}
		if content != "" && strings.Contains(err.Error(), strings.TrimSpace(content)) {
			t.Fatalf("%s: 오류에 키 내용이 있다", name)
		}
	}
	// 끝 줄바꿈이 없어도 받는다.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, KeyFileName), []byte(good), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err != nil {
		t.Fatal(err)
	}
}

func TestLoadOrCreate(t *testing.T) {
	dir := t.TempDir()
	_, err := LoadOrCreate(dir, true)
	if err == nil || !strings.Contains(err.Error(), "백업의 secret.key를 되살리거나 `watchdog-wallet reset-secrets`로 저장한 비밀값을 지운다") {
		t.Fatalf("문구: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, KeyFileName)); err == nil {
		t.Fatal("오류인데 키를 만들었다")
	}
	b1, err := LoadOrCreate(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	enc, _ := b1.Encrypt(NameRPCPassword, []byte("x"))
	b2, err := LoadOrCreate(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := b2.Decrypt(NameRPCPassword, enc); err != nil || string(got) != "x" {
		t.Fatalf("같은 키가 아니다: %v", err)
	}
}

func TestBox(t *testing.T) {
	d1, d2 := t.TempDir(), t.TempDir()
	b, _ := Create(d1)
	other, _ := Create(d2)
	plain := []byte("비밀 값 secret")
	enc, err := b.Encrypt(NameRPCPassword, plain)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "v1:") {
		t.Fatal(enc)
	}
	enc2, _ := b.Encrypt(NameRPCPassword, plain)
	if enc == enc2 {
		t.Fatal("nonce가 같다")
	}
	got, err := b.Decrypt(NameRPCPassword, enc)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("왕복: %v", err)
	}
	if _, err := b.Decrypt(NameTelegramToken, enc); err == nil {
		t.Fatal("다른 AAD로 풀렸다")
	}
	if _, err := other.Decrypt(NameRPCPassword, enc); err == nil {
		t.Fatal("다른 키로 풀렸다")
	}
	tampered := enc[:len(enc)-3] + "AAA"
	if tampered == enc {
		tampered = enc[:len(enc)-3] + "BBB"
	}
	if _, err := b.Decrypt(NameRPCPassword, tampered); err == nil {
		t.Fatal("변조를 받았다")
	}
	for _, s := range []string{"", "v1:", "v1:AAAA", "v2:" + enc[3:], "!!!", "v1:***"} {
		if _, err := b.Decrypt(NameRPCPassword, s); err == nil {
			t.Fatalf("%q를 받았다", s)
		}
	}
	// 빈 평문도 왕복한다. 길이: 3 + base64(12+len+16).
	e0, _ := b.Encrypt(NameTelegramToken, nil)
	if got, err := b.Decrypt(NameTelegramToken, e0); err != nil || len(got) != 0 {
		t.Fatal(err)
	}
	if len(e0) != 3+40 {
		t.Fatalf("빈 값의 저장 길이 %d", len(e0))
	}
}

func TestBoxNeverPrintsKey(t *testing.T) {
	dir := t.TempDir()
	b, _ := Create(dir)
	data, _ := os.ReadFile(filepath.Join(dir, KeyFileName))
	key := strings.TrimSpace(string(data))
	for _, s := range []string{
		b.String(), b.GoString(),
		sprint("%v", b), sprint("%+v", b), sprint("%#v", b), sprint("%x", b), sprint("%s", *b),
	} {
		if strings.Contains(s, key) {
			t.Fatal("키가 찍힌다")
		}
	}
}

func sprint(f string, a any) string { return fmt.Sprintf(f, a) }
