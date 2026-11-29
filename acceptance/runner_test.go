package main

import (
	"bytes"
	"strings"
	"testing"
)

var wantAreaCounts = map[string]int{
	"ENV": 3, "BASE": 4, "AUTH": 10, "NODE": 6, "ACCT": 8, "SYNC": 7, "INCR": 5, "RESUME": 3, "MEMPOOL": 5,
	"DASH": 2, "ADDR": 6, "TX": 5, "PROXY": 1, "PWA": 3, "TOR": 1, "DRAFT": 5, "PSBT": 4, "IO": 6,
	"BCAST": 5, "SPLIT": 4, "NOTIFY": 6, "FULL": 2, "SECRET": 3,
}

func TestRunnerRegistry(t *testing.T) {
	all := allTests()
	if len(all) != 104 {
		t.Fatalf("등록 수 %d, 104를 기대함", len(all))
	}
	seen := map[string]bool{}
	counts := map[string]int{}
	nums := map[string][]int{}
	for _, x := range all {
		if seen[x.ID] {
			t.Errorf("ID 중복: %s", x.ID)
		}
		seen[x.ID] = true
		if areaIndex(x.Area) < 0 {
			t.Errorf("%s: 영역 %q이 목록에 없다", x.ID, x.Area)
		}
		if !strings.HasPrefix(x.ID, "AT-"+x.Area+"-") {
			t.Errorf("%s: ID의 영역 글자가 %q와 다르다", x.ID, x.Area)
		}
		counts[x.Area]++
		nums[x.Area] = append(nums[x.Area], testNumber(x.ID))
	}
	for a, want := range wantAreaCounts {
		if counts[a] != want {
			t.Errorf("%s 영역 %d개, %d개를 기대함", a, counts[a], want)
		}
		for i, n := range nums[a] {
			if n != i+1 {
				t.Errorf("%s 영역 번호가 01부터 이어지지 않는다: %v", a, nums[a])
				break
			}
		}
	}
	if len(areaOrder) != len(wantAreaCounts) {
		t.Errorf("영역 목록 %d개", len(areaOrder))
	}
}

func TestRunnerOrder(t *testing.T) {
	all := allTests()
	for i := 1; i < len(all); i++ {
		a, b := areaIndex(all[i-1].Area), areaIndex(all[i].Area)
		if a > b || (a == b && testNumber(all[i-1].ID) >= testNumber(all[i].ID)) {
			t.Fatalf("순서가 어긋난다: %s 다음 %s", all[i-1].ID, all[i].ID)
		}
	}
	if areaIndex("NOTIFY") >= areaIndex("FULL") || areaIndex("FULL") >= areaIndex("SECRET") {
		t.Error("NOTIFY, FULL, SECRET 순서여야 한다")
	}
	if areaIndex("ACCT") >= areaIndex("ADDR") {
		t.Error("ID 글자순이 아니라 영역 순서여야 한다")
	}
	if areaIndex("NOPE") != -1 || areaIndex("env") != -1 {
		t.Error("모르는 영역은 -1이어야 한다")
	}
}

func TestRunnerUpto(t *testing.T) {
	all := allTests()
	if got := selectTests(all, ""); len(got) != 104 {
		t.Errorf("비운 -upto %d개", len(got))
	}
	if got := selectTests(all, "ENV"); len(got) != 3 {
		t.Errorf("ENV까지 %d개", len(got))
	}
	got := selectTests(all, "NOTIFY")
	if len(got) != 99 || got[len(got)-1].ID != "AT-NOTIFY-06" {
		t.Errorf("NOTIFY까지 %d개, 끝 %s", len(got), got[len(got)-1].ID)
	}
	if got := selectTests(all, "SECRET"); len(got) != 104 {
		t.Errorf("SECRET까지 %d개", len(got))
	}
}

func TestRunnerListFormat(t *testing.T) {
	var b bytes.Buffer
	listTests(&b, allTests()[:2])
	lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "AT-ENV-01  ENV  ") {
		t.Errorf("-list 줄 꼴: %q", lines)
	}
}

func TestRunnerSummary(t *testing.T) {
	mk := func(id string, r Result) Test {
		return Test{ID: id, Area: "ENV", Title: "제목", Run: func(*Env) Result { return r }}
	}
	tests := []Test{
		mk("AT-ENV-01", Pass()),
		mk("AT-ENV-02", Fail("첫 실패")),
		mk("AT-ENV-03", Skip("건너뜀")),
		mk("AT-ENV-04", Fail("뒤 실패")),
		mk("AT-ENV-05", Pass()),
	}
	var b bytes.Buffer
	if runTests(&b, nil, tests) {
		t.Error("실패가 있는데 true")
	}
	out := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	if len(out) != 6 {
		t.Fatalf("줄 수 %d: %q", len(out), out)
	}
	if strings.Contains(out[1], "영향일 수") {
		t.Errorf("처음 FAIL에 붙으면 안 된다: %s", out[1])
	}
	if strings.Contains(out[2], "영향일 수") {
		t.Errorf("SKIP에 붙으면 안 된다: %s", out[2])
	}
	if !strings.HasSuffix(out[3], "뒤 실패 (앞 테스트 실패의 영향일 수 있음)") {
		t.Errorf("뒤 FAIL: %s", out[3])
	}
	if out[5] != "통과 2, 실패 2, 건너뜀 1, 전체 5, 처음 실패: AT-ENV-02" {
		t.Errorf("요약 줄: %s", out[5])
	}
	b.Reset()
	if !runTests(&b, nil, []Test{mk("AT-ENV-01", Pass())}) || !strings.Contains(b.String(), "통과 1, 실패 0, 건너뜀 0, 전체 1\n") || strings.Contains(b.String(), "처음 실패") {
		t.Errorf("모두 통과: %q", b.String())
	}
	b.Reset()
	if runTests(&b, nil, []Test{mk("AT-ENV-01", Skip("x"))}) {
		t.Error("SKIP만 있어도 false여야 한다")
	}
}

func TestRunnerPanicIsFail(t *testing.T) {
	x := Test{ID: "AT-ENV-01", Area: "ENV", Title: "t", Run: func(*Env) Result { panic("boom") }}
	if r := safeRun(nil, x); r.Status != StatusFail {
		t.Errorf("panic이 FAIL이 아니다: %v", r)
	}
}

func TestParseFlagsUptoAndPass(t *testing.T) {
	if _, err := parseFlags([]string{"-upto", "NOPE"}); err == nil {
		t.Error("모르는 영역은 오류여야 한다")
	}
	if _, err := parseFlags([]string{"-upto", "env"}); err == nil {
		t.Error("소문자는 모르는 이름이다")
	}
	if _, err := parseFlags([]string{"-upto", "PSBT", "extra"}); err == nil || !strings.Contains(err.Error(), "알 수 없는 인자: extra") {
		t.Errorf("위치 인자는 오류여야 한다: %v", err)
	}
	if c, err := parseFlags([]string{"-upto", "PSBT"}); err != nil || c.Upto != "PSBT" {
		t.Errorf("PSBT: %v %v", c.Upto, err)
	}
	if _, err := parseFlags([]string{"-no-such-flag", "x"}); err == nil {
		t.Error("정의되지 않은 인자는 오류여야 한다")
	}
	t.Setenv("ACCEPTANCE_RPC_PASS", "env-test-value")
	c, err := parseFlags(nil)
	if err != nil || c.RPCPass != "env-test-value" {
		t.Error("환경 변수에서 읽어야 한다")
	}
	if strings.Contains(c.String(), "env-test-value") {
		t.Error("String이 비밀번호를 드러낸다")
	}
}
