package web

import (
	"strings"
	"testing"
)

func TestDraftSteps(t *testing.T) {
	states := func(s []draftStep) string {
		var b strings.Builder
		for _, x := range s {
			b.WriteString(x.State[:1])
		}
		return b.String()
	}
	for _, c := range []struct {
		status string
		tried  bool
		want   string
	}{
		{"draft", false, "cttt"}, {"draft", true, "ddct"}, {"signed", false, "dddc"}, {"signed", true, "dddc"}, {"broadcast", false, "dddd"},
	} {
		if got := states(draftSteps(c.status, c.tried)); got != c.want {
			t.Errorf("%s/%v: %s, 바라는 값 %s", c.status, c.tried, got, c.want)
		}
	}
}

// 전파 단추는 검증 전에도 보이되 꺼져 있고, 서명본 검증을 마쳐야 켜진다.
func TestDraftBroadcastButtonStates(t *testing.T) {
	e := newSendEnv(t)
	id, _ := e.newDraft(t)
	action := `action="/send/drafts/` + idStr(id) + `/broadcast"`

	_, page := e.getp(draftPath(id, ""))
	for _, w := range []string{`class="draft-steps"`, `class="draft-steps__item is-current" aria-current="step"><span class="draft-steps__no" aria-hidden="true">1</span>`,
		`id="broadcast" data-broadcast-ready="false"`, `<button type="button" disabled aria-describedby="broadcast-hint">전파</button>`, "서명본을 들여와 검증을 마치면 누를 수 있다"} {
		if !strings.Contains(page, w) {
			t.Errorf("draft 화면에 %q가 없다", w)
		}
	}
	if strings.Contains(page, action) {
		t.Fatal("draft 상태에 전파 폼이 있다")
	}

	// 들여오기에 실패하면 3단계가 지금 할 일이고 단추는 여전히 꺼져 있다.
	_, page = e.postSigned(id, "hello-not-a-psbt")
	if !strings.Contains(page, `aria-current="step"><span class="draft-steps__no" aria-hidden="true">3</span>`) || strings.Contains(page, action) || strings.Contains(page, `id="broadcast-stale"`) {
		t.Fatal("들여오기 실패 화면의 단계나 단추가 틀리다")
	}

	e.setDraft(t, id, `status = 'signed', signed_tx_hex = '00', txid = ?`, tx64(7))
	_, page = e.getp(draftPath(id, ""))
	if !strings.Contains(page, action) || strings.Contains(page, `disabled aria-describedby="broadcast-hint"`) ||
		!strings.Contains(page, `aria-current="step"><span class="draft-steps__no" aria-hidden="true">4</span>`) || strings.Contains(page, `id="broadcast-stale"`) {
		t.Fatal("signed 화면의 전파 단추가 켜지지 않았다")
	}
	// 검증을 마친 초안에 새 서명본을 들여오다 실패하면 이전 서명본이 나간다고 알린다.
	_, page = e.postSigned(id, "hello-not-a-psbt")
	if !strings.Contains(page, action) || !strings.Contains(page, "이전에 검증한 서명본이 남아 있다. 전파하면 그 서명본이 나간다") {
		t.Fatal("이전 서명본 안내가 없다")
	}

	e.setDraft(t, id, `status = 'broadcast', broadcast_at = '2026-01-01T00:00:00Z'`)
	_, page = e.getp(draftPath(id, ""))
	if strings.Contains(page, `id="broadcast"`) || strings.Contains(page, `aria-current="step"`) || strings.Count(page, "draft-steps__item is-done") != 4 {
		t.Fatal("broadcast 화면의 단계나 전파 묶음이 틀리다")
	}
}
