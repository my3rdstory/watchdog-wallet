package store

import (
	"context"
	"testing"
)

func TestRPCSettingsRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir(), "regtest")
	defer s.Close()
	db := s.DB()
	if _, ok, err := GetRPCSettings(ctx, db); err != nil || ok {
		t.Fatalf("빈 DB: ok=%v err=%v", ok, err)
	}
	in := RPCSettings{Host: "127.0.0.1", Port: 18443, AuthMode: "userpass", Username: "u", PasswordEnc: "v1:abc"}
	if err := SaveRPCSettings(ctx, db, in); err != nil {
		t.Fatal(err)
	}
	got, ok, err := GetRPCSettings(ctx, db)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if got.UpdatedAt == "" || got.CookieFile != "" {
		t.Fatalf("%+v", got)
	}
	got.UpdatedAt = ""
	if got != in {
		t.Fatalf("got %+v", got)
	}
	// 덮어쓰기와 쿠키 방식(NULL 열).
	in2 := RPCSettings{Host: "localhost", Port: 8332, AuthMode: "cookie", CookieFile: "/x/.cookie"}
	if err := SaveRPCSettings(ctx, db, in2); err != nil {
		t.Fatal(err)
	}
	got, _, _ = GetRPCSettings(ctx, db)
	got.UpdatedAt = ""
	if got != in2 {
		t.Fatalf("got %+v", got)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM rpc_settings WHERE username IS NULL AND password_enc IS NULL`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("NULL이 아니다: %d %v", n, err)
	}
	if err := SaveRPCSettings(ctx, db, RPCSettings{Host: "h", Port: 0, AuthMode: "cookie"}); err == nil {
		t.Fatal("잘못된 포트를 받았다")
	}
}

func TestHasAndResetSecrets(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir(), "regtest")
	defer s.Close()
	db := s.DB()
	has := func() bool {
		t.Helper()
		b, err := HasEncryptedSecrets(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if has() {
		t.Fatal("빈 DB가 true")
	}
	if err := ResetSecrets(ctx, db); err != nil { // 행이 없어도 된다
		t.Fatal(err)
	}
	if err := SaveRPCSettings(ctx, db, RPCSettings{Host: "127.0.0.1", Port: 1, AuthMode: "userpass", Username: "u", PasswordEnc: ""}); err != nil {
		t.Fatal(err)
	}
	if has() {
		t.Fatal("빈 비밀번호가 true")
	}
	if _, err := db.Exec(`INSERT INTO notify_settings(id, enabled, bot_token_enc, chat_id, updated_at) VALUES(1, 1, 'v1:tok', '1', 'x')`); err != nil {
		t.Fatal(err)
	}
	if !has() {
		t.Fatal("토큰이 있는데 false")
	}
	if err := SaveRPCSettings(ctx, db, RPCSettings{Host: "127.0.0.1", Port: 1, AuthMode: "userpass", PasswordEnc: "v1:pw"}); err != nil {
		t.Fatal(err)
	}
	if err := ResetSecrets(ctx, db); err != nil {
		t.Fatal(err)
	}
	if has() {
		t.Fatal("지운 뒤에도 true")
	}
	var en int
	var tok, pw *string
	var upd string
	if err := db.QueryRow(`SELECT enabled, bot_token_enc, updated_at FROM notify_settings`).Scan(&en, &tok, &upd); err != nil {
		t.Fatal(err)
	}
	if en != 0 || tok != nil || upd == "x" {
		t.Fatalf("notify: %d %v %s", en, tok, upd)
	}
	if err := db.QueryRow(`SELECT password_enc FROM rpc_settings`).Scan(&pw); err != nil || pw != nil {
		t.Fatalf("rpc: %v %v", pw, err)
	}
}
