package main

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
)

// Status는 테스트 하나의 결과 상태다.
type Status string

const (
	StatusPass   Status = "PASS"
	StatusFail   Status = "FAIL"
	StatusSkip   Status = "SKIP"
	StatusNotRun Status = "NOTRUN"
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

// Test는 등록하는 테스트 하나다. Chapter는 처음 통과하는 장이다.
type Test struct {
	ID      string
	Chapter int
	Title   string
	Run     func(env *Env) Result
}

var registry []Test

// register는 테스트를 등록한다. 등록 순서는 상관없다.
func register(t Test) { registry = append(registry, t) }

// allTests는 등록한 테스트를 ID 순서로 정렬해 돌려준다.
func allTests() []Test {
	out := append([]Test(nil), registry...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func selectTests(all []Test, upto int) []Test {
	var out []Test
	for _, t := range all {
		if t.Chapter <= upto {
			out = append(out, t)
		}
	}
	return out
}

func listTests(w io.Writer, tests []Test) {
	for _, t := range tests {
		fmt.Fprintf(w, "%s  %d  %s\n", t.ID, t.Chapter, t.Title)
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

// runTests는 7.1.4절대로 돌리고 출력한다. 고른 범위가 모두 PASS면 true.
func runTests(w io.Writer, env *Env, tests []Test) bool {
	var pass, fail, skip, notrun int
	failedChapter := -1
	for _, t := range tests {
		var line string
		if failedChapter >= 0 && t.Chapter > failedChapter {
			notrun++
			line = fmt.Sprintf("%-8s%s  앞 장 실패로 돌리지 않음", StatusNotRun, t.ID)
		} else {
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
				if failedChapter < 0 {
					failedChapter = t.Chapter
				}
				line = fmt.Sprintf("%-8s%s  %s: %s", StatusFail, t.ID, t.Title, oneLine(res.Msg))
			}
		}
		fmt.Fprintln(w, line)
	}
	fmt.Fprintf(w, "통과 %d, 실패 %d, 건너뜀 %d, 돌리지 않음 %d, 전체 %d\n",
		pass, fail, skip, notrun, pass+fail+skip+notrun)
	return pass == len(tests)
}

// Env는 테스트 사이에서 나누는 상태다.
type Env struct {
	Cfg  Config
	HTTP *HTTPClient
	CLI  *CLI
	prep *Prep // 7.2절 준비 결과 캐시. Prep()로 얻는다.

	// Scenario는 AT-17-03이 만든 7.4절 시나리오 결과다. 뒤 장의 테스트가 쓴다.
	Scenario *Scenario

	// AppPassword는 지금 앱 비밀번호다(7.1.4절). 처음에는 -password이고,
	// AT-19-08이 비밀번호 바꾸기에 성공하면 acceptance-pass-0002로 바뀐다.
	AppPassword string

	// AccountIDs는 AT-21-01, AT-21-02가 등록한 A1~A3의 앱 계정 ID다(A1, A2, A3 순서). 0은 아직 없음.
	// 뒤 테스트가 쓰고, AT-21-08이 A3을 다시 등록하면 새 ID로 바꾼다.
	AccountIDs [3]int64

	// AT25Txids는 AT-25-01이 만든 두 거래 ID(채굴 지갑 입금, 서명 지갑 지출)다. AT-25-02가 쓴다. 비어 있으면 AT-25-01이 일찍 실패한 것이다.
	AT25Txids []string

	// AT26Dashboard는 AT-26-01이 받은 GET / 본문이다. AT-26-02가 같은 응답으로 판정한다. 비어 있으면 AT-26-01이 대시보드를 받지 못한 것이다.
	AT26Dashboard string
}

func NewEnv(cfg Config) *Env {
	return &Env{Cfg: cfg, HTTP: NewHTTPClient(cfg.URL), CLI: NewCLI(cfg.CLI), AppPassword: cfg.Password}
}
