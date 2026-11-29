package syncer

import "math"

// 진행 단계 이름(PRD 5.5절).
const (
	PhaseScan     = "scan"
	PhaseBackfill = "backfill"
	PhaseMempool  = "mempool"
	PhaseFees     = "fees"
)

// BackfillProgress는 되짚기 구간의 진행이다. 되짚기는 높이 0부터 간다.
type BackfillProgress struct {
	FromHeight   int64
	CursorHeight int64
	TargetHeight int64
}

// Progress는 /api/sync/status의 running과 동기화 화면이 같이 쓰는 진행 값이다.
type Progress struct {
	Phase    string
	Percent  float64 // 소수 첫째 자리, 0~100
	Backfill *BackfillProgress
}

// Progress는 돌고 있는 실행의 단계와 진행률을 계산한다(PRD 5.5절).
// 본 훑기는 (cursor+1)/(target+1)이고 목표를 아직 모르면 0이다. 되짚기는 (bf_cursor+1)/(bf_target+1)이다.
func (r Running) Progress() Progress {
	if r.InBackfill {
		return Progress{
			Phase:    PhaseBackfill,
			Percent:  percentOf(r.BfCursor, r.BfTarget, true),
			Backfill: &BackfillProgress{FromHeight: 0, CursorHeight: r.BfCursor, TargetHeight: r.BfTarget},
		}
	}
	cursor := int64(-1)
	if r.HasCursor {
		cursor = r.CursorHeight
	}
	if r.InFees {
		return Progress{Phase: PhaseFees, Percent: percentOf(cursor, r.TargetHeight, r.HasTarget)}
	}
	if r.InMempool {
		return Progress{Phase: PhaseMempool, Percent: percentOf(cursor, r.TargetHeight, r.HasTarget)}
	}
	return Progress{Phase: PhaseScan, Percent: percentOf(cursor, r.TargetHeight, r.HasTarget)}
}

func percentOf(cursor, target int64, known bool) float64 {
	if !known || target < 0 {
		return 0
	}
	p := float64(cursor+1) / float64(target+1) * 100
	p = math.Round(p*10) / 10
	return math.Min(100, math.Max(0, p))
}
