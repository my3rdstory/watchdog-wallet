package main

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Status는 테스트 하나의 결과 상태다.
type Status string

const (
	StatusPass Status = "PASS"
	StatusFail Status = "FAIL"
	StatusSkip Status = "SKIP"
)

// Result는 실행 함수가 돌려주는 값이다.
type Result struct {
	Status Status
	Msg    string
}

func Pass() Result { return Result{Status: StatusPass} }

func Fail(format string, a ...any) Result {
	return Result{Status: StatusFail, Msg: fmt.Sprintf(format, a...)}
}

func Skip(format string, a ...any) Result {
	return Result{Status: StatusSkip, Msg: fmt.Sprintf(format, a...)}
}

// Test는 등록하는 테스트 하나다. Area는 7.5절의 영역 이름이다(ID의 영역 글자와 같다).
type Test struct {
	ID    string
	Area  string
	Title string
	Run   func(env *Env) Result
}

// areaOrder는 7.5절의 영역 순서다. 실행 순서의 기준이다.
var areaOrder = []string{
	"ENV", "BASE", "AUTH", "NODE", "ACCT", "SYNC", "INCR", "RESUME", "MEMPOOL", "DASH", "ADDR", "TX",
	"PROXY", "PWA", "TOR", "DRAFT", "PSBT", "IO", "BCAST", "SPLIT", "NOTIFY", "FULL", "SECRET",
}

// areaIndex는 영역의 차례(0부터)를 돌려준다. 모르는 영역이면 -1.
func areaIndex(a string) int {
	for i, n := range areaOrder {
		if n == a {
			return i
		}
	}
	return -1
}

// testNumber는 ID 끝 두 자리를 정수로 돌려준다. 꼴이 다르면 -1.
func testNumber(id string) int {
	i := strings.LastIndex(id, "-")
	if i < 0 {
		return -1
	}
	n, err := strconv.Atoi(id[i+1:])
	if err != nil {
		return -1
	}
	return n
}

var registry []Test

// register는 테스트를 등록한다. 등록 순서는 상관없다.
func register(t Test) { registry = append(registry, t) }

// allTests는 등록한 테스트를 (영역 차례, 영역 안 번호) 순서로 정렬해 돌려준다.
func allTests() []Test {
	out := append([]Test(nil), registry...)
	sort.SliceStable(out, func(i, j int) bool {
		ai, aj := areaIndex(out[i].Area), areaIndex(out[j].Area)
		if ai != aj {
			return ai < aj
		}
		return testNumber(out[i].ID) < testNumber(out[j].ID)
	})
	return out
}

// selectTests는 처음부터 upto 영역까지(그 영역 포함) 고른다. upto가 비면 전체다.
func selectTests(all []Test, upto string) []Test {
	if upto == "" {
		return all
	}
	last := areaIndex(upto)
	var out []Test
	for _, t := range all {
		if areaIndex(t.Area) <= last {
			out = append(out, t)
		}
	}
	return out
}

func listTests(w io.Writer, tests []Test) {
	for _, t := range tests {
		fmt.Fprintf(w, "%s  %s  %s\n", t.ID, t.Area, t.Title)
	}
}

// safeRun은 panic을 FAIL로 바꾼다.
func safeRun(env *Env, t Test) (res Result) {
	defer func() {
		if r := recover(); r != nil {
			res = Result{Status: StatusFail, Msg: fmt.Sprintf("panic: %v", r)}
		}
	}()
	if t.Run == nil {
		return Fail("실행 함수가 없다")
	}
	res = t.Run(env)
	if res.Status == "" {
		res.Status = StatusPass
	}
	return res
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// influenceNote는 처음 FAIL 뒤에 나온 FAIL의 사유 끝에 붙는 말이다(7.1.4절).
const influenceNote = " (앞 테스트 실패의 영향일 수 있음)"

// runTests는 7.1.4절대로 고른 범위를 끝까지 돌리고 출력한다. 모두 PASS면 true.
func runTests(w io.Writer, env *Env, tests []Test) bool {
	var pass, fail, skip int
	firstFail := ""
	for _, t := range tests {
		var line string
		start := time.Now()
		res := safeRun(env, t)
		el := time.Since(start)
		switch res.Status {
		case StatusPass:
			pass++
			line = fmt.Sprintf("%-8s%s  %s (%.1fs)", StatusPass, t.ID, t.Title, el.Seconds())
		case StatusSkip:
			skip++
			line = fmt.Sprintf("%-8s%s  %s: %s", StatusSkip, t.ID, t.Title, oneLine(res.Msg))
		default:
			fail++
			line = fmt.Sprintf("%-8s%s  %s: %s", StatusFail, t.ID, t.Title, oneLine(res.Msg))
			if firstFail == "" {
				firstFail = t.ID
			} else {
				line += influenceNote
			}
		}
		fmt.Fprintln(w, line)
	}
	fmt.Fprintf(w, "통과 %d, 실패 %d, 건너뜀 %d, 전체 %d", pass, fail, skip, pass+fail+skip)
	if firstFail != "" {
		fmt.Fprintf(w, ", 처음 실패: %s", firstFail)
	}
	fmt.Fprintln(w)
	return pass == len(tests)
}

// Env는 테스트 사이에서 나누는 상태다.
type Env struct {
	Cfg  Config
	HTTP *HTTPClient
	CLI  *CLI
	prep *Prep // 7.2절 준비 결과 캐시. Prep()로 얻는다.

	// Scenario는 AT-ENV-03이 만든 7.4절 시나리오 결과다. 뒤 영역의 테스트가 쓴다.
	Scenario *Scenario

	// AppPassword는 지금 앱 비밀번호다(7.1.4절). 처음에는 -password이고,
	// AT-AUTH-08이 비밀번호 바꾸기에 성공하면 acceptance-pass-0002로 바뀐다.
	AppPassword string

	// AccountIDs는 AT-ACCT-01, AT-ACCT-02가 등록한 A1~A3의 앱 계정 ID다(A1, A2, A3 순서). 0은 아직 없음.
	// 뒤 테스트가 쓰고, AT-ACCT-08이 A3을 다시 등록하면 새 ID로 바꾼다.
	AccountIDs [3]int64

	// MempoolTxids는 AT-MEMPOOL-01이 만든 두 거래 ID(채굴 지갑 입금, 서명 지갑 지출)다. AT-MEMPOOL-02가 쓴다. 비어 있으면 AT-MEMPOOL-01이 일찍 실패한 것이다.
	MempoolTxids []string

	// DashDashboard는 AT-DASH-01이 받은 GET / 본문이다. AT-DASH-02가 같은 응답으로 판정한다. 비어 있으면 AT-DASH-01이 대시보드를 받지 못한 것이다.
	DashDashboard string
}

func NewEnv(cfg Config) *Env {
	return &Env{Cfg: cfg, HTTP: NewHTTPClient(cfg.URL), CLI: NewCLI(cfg.CLI), AppPassword: cfg.Password}
}
