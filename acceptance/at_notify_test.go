package main

import (
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func tgPost(t *testing.T, addr, path, text string) (int, string) {
	t.Helper()
	res, err := http.PostForm("http://"+addr+path, url.Values{"chat_id": {"4242"}, "text": {text}})
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestFakeTelegram(t *testing.T) {
	f, err := StartFakeTelegram(freePort(t))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if !strings.HasPrefix(f.Addr(), "127.0.0.1:") {
		t.Fatalf("addr %s", f.Addr())
	}
	f.SetReplies(tgErr500, tgOKFalse)
	if st, _ := tgPost(t, f.Addr(), "/bot123456:TESTTOKENabcdef/sendMessage", "a\nb"); st != 500 {
		t.Fatalf("첫 응답 %d", st)
	}
	if st, b := tgPost(t, f.Addr(), "/bot123456:TESTTOKENabcdef/sendMessage", "c"); st != 200 || b != `{"ok":false}` {
		t.Fatalf("둘째 응답 %d %s", st, b)
	}
	if st, b := tgPost(t, f.Addr(), "/bot123456:TESTTOKENabcdef/sendMessage", "d"); st != 200 || b != `{"ok":true}` {
		t.Fatalf("기본 응답 %d %s", st, b)
	}
	if st, _ := tgPost(t, f.Addr(), "/other", "x"); st != 404 {
		t.Fatalf("다른 경로 %d", st)
	}
	r := f.Recs()
	if len(r) != 4 || !r[0].Send || r[0].Token != "123456:TESTTOKENabcdef" || r[0].ChatID != "4242" || r[0].Text != "a\nb" || r[3].Send {
		t.Fatalf("%+v", r)
	}
	f.Close()
	if c, err := net.Dial("tcp", f.Addr()); err == nil {
		c.Close()
		t.Fatal("닫은 뒤에도 연결된다")
	}
}

func TestNotifyFormat(t *testing.T) {
	if got := atNotifyFmtBTC(12345678); got != "0.12345678" {
		t.Fatal(got)
	}
	if got := atNotifyFmtBTC(250_000_001); got != "2.50000001" {
		t.Fatal(got)
	}
	for n, w := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 12345678: "12,345,678", 100000000: "100,000,000"} {
		if got := atNotifyCommas(n); got != w {
			t.Fatalf("%d: %s", n, got)
		}
	}
}

func TestNotifyTarget(t *testing.T) {
	loc := time.Local
	a := time.Date(2026, 11, 28, 23, 59, 10, 0, loc)
	if got := atNotifyTarget(a); !got.Equal(time.Date(2026, 11, 29, 0, 0, 0, 0, loc)) {
		t.Fatalf("%v", got)
	}
	b := time.Date(2026, 11, 28, 10, 20, 51, 0, loc)
	if got := atNotifyTarget(b); !got.Equal(time.Date(2026, 11, 28, 10, 22, 0, 0, loc)) {
		t.Fatalf("%v", got)
	}
	c := time.Date(2026, 11, 28, 10, 20, 50, 0, loc)
	if got := atNotifyTarget(c); !got.Equal(time.Date(2026, 11, 28, 10, 21, 0, 0, loc)) {
		t.Fatalf("%v", got)
	}
}

func TestNotifyJudgeText(t *testing.T) {
	now := time.Date(2026, 11, 28, 7, 0, 30, 0, time.Local)
	lo, hi := atNotifyFloorMinute(now), atNotifyFloorMinute(now.Add(2*time.Second))
	line4 := "기준 시각: " + now.Format("2006-01-02 15:04 MST")
	ok := "와치독 월렛 잔액 요약\n잔액 합계: 0.12345678 BTC (12,345,678 sats)\n계정 수: 3\n" + line4
	if m := atNotifyJudgeText(ok, 12345678, 3, lo, hi); m != "" {
		t.Fatal(m)
	}
	if m := atNotifyJudgeText(ok+"\n", 12345678, 3, lo, hi); m != "" {
		t.Fatal(m)
	}
	bad := map[string]string{
		"다섯 줄":  ok + "\nx",
		"합계":    strings.Replace(ok, "12,345,678 sats", "12345678 sats", 1),
		"계정 수":  strings.Replace(ok, "계정 수: 3", "계정 수: 2", 1),
		"1줄":    strings.Replace(ok, "요약", "요약 ", 1),
		"약칭":    strings.Replace(ok, now.Format("MST"), "ZZZ9", 1),
		"시각 범위": strings.Replace(ok, now.Format("2006-01-02 15:04"), now.Add(3*time.Hour).Format("2006-01-02 15:04"), 1),
		"꼴":     strings.Replace(ok, "기준 시각: ", "기준: ", 1),
	}
	for name, text := range bad {
		if m := atNotifyJudgeText(text, 12345678, 3, lo, hi); m == "" {
			t.Errorf("%s: 걸러지지 않았다", name)
		}
	}
}
