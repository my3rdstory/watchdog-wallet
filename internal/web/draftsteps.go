package web

import "watchdog-wallet/internal/store"

// draftStep은 초안 화면 위쪽 단계 표시의 한 칸이다.
// State는 done(마침), current(지금 할 일), todo(아직) 가운데 하나다.
type draftStep struct {
	No    int
	Label string
	State string
}

var draftStepLabels = [...]string{"내보내기", "하드월렛에서 서명", "서명본 들여오기", "전파"}

// draftSteps는 초안 상태로 단계 표시를 만든다(PRD 6.7.5절).
// 서버는 내보냈는지, 서명했는지를 모르므로 draft 상태는 1단계를 지금 할 일로 둔다.
// 다만 서명본을 들여오다 실패했으면 1, 2단계는 마친 것으로 보고 3단계를 지금 할 일로 둔다.
func draftSteps(status string, importTried bool) []draftStep {
	cur := 1
	switch {
	case status == store.DraftStatusBroadcast:
		cur = len(draftStepLabels) + 1
	case status == store.DraftStatusSigned:
		cur = 4
	case importTried:
		cur = 3
	}
	out := make([]draftStep, len(draftStepLabels))
	for i, l := range draftStepLabels {
		st := "todo"
		switch {
		case i+1 < cur:
			st = "done"
		case i+1 == cur:
			st = "current"
		}
		out[i] = draftStep{No: i + 1, Label: l, State: st}
	}
	return out
}
