package web

import (
	"bytes"
	"context"
	"net/http"
	"strconv"
	"time"

	"watchdog-wallet/internal/store"
)

// syncBarView는 로그인한 모든 화면의 아래쪽 동기화 띠다(PRD 6.5.9절).
// 띠의 채움 폭과 초 단위 카운트다운은 app.js가 data 속성으로 그린다(CSP가 style 속성을 막는다).
type syncBarView struct {
	Mode      string // sync(도는 실행), queued(대기 줄만), idle
	Text      string
	Percent   string // sync일 때 0~100, 소수 첫째 자리
	Remaining int64  // idle일 때 다음 자동 동기화까지 남은 초. 모르면 -1
	Interval  int    // 자동 동기화 주기(초)
	Every     string // HTMX가 다시 받는 주기
	Stamp     string // 동기화 결과의 지문. 바뀌면 app.js가 화면을 다시 읽는다
}

func (s *server) buildSyncBar(ctx context.Context) (*syncBarView, error) {
	list, err := store.ListAccounts(ctx, s.opts.DB)
	if err != nil {
		return nil, err
	}
	labels := make(map[int64]string, len(list))
	for _, a := range list {
		labels[a.ID] = a.Label
	}
	stamp, err := store.DataStamp(ctx, s.opts.DB)
	if err != nil {
		return nil, err
	}
	st, _ := s.sync.Snapshot(nil)
	v := &syncBarView{Mode: "idle", Percent: "0", Remaining: -1, Interval: s.opts.SyncIntervalSec, Every: "10s", Stamp: stamp}
	queued := ""
	if n := len(st.Queue); n > 0 {
		queued = " · 대기 " + strconv.Itoa(n) + "개"
	}
	switch {
	case st.Running != nil:
		v.Mode, v.Every = "sync", "2s"
		v.Percent = strconv.FormatFloat(st.Running.Progress().Percent, 'f', 1, 64)
		v.Text = "동기화 중 · " + labels[st.Running.AccountID] + ": " + progressText(st.Running) + queued
	case len(st.Queue) > 0:
		v.Mode, v.Every = "queued", "2s"
		v.Text = "동기화 대기 중 · 계정 " + strconv.Itoa(len(st.Queue)) + "개"
	case len(list) == 0:
		v.Text = "등록한 계정이 없다"
	case !st.NextAuto.IsZero():
		rem := int64(time.Until(st.NextAuto) / time.Second)
		if rem < 0 {
			rem = 0
		}
		v.Remaining = rem
		v.Text = "다음 자동 동기화 " + formatLocal(st.NextAuto.Truncate(time.Second))
	default:
		v.Text = "동기화 쉬는 중"
	}
	return v, nil
}

func (s *server) syncBarGet(w http.ResponseWriter, r *http.Request) {
	v, err := s.buildSyncBar(r.Context())
	if err != nil {
		s.serverError(w, "동기화 상태를 읽지 못했다", err)
		return
	}
	var buf bytes.Buffer
	if err := s.fragments["sync_bar"].ExecuteTemplate(&buf, "sync_bar", v); err != nil {
		s.log.Error("조각을 그리지 못했다", "error", err)
		http.Error(w, "서버 오류", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.Bytes())
}
