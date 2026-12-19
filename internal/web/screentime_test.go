package web

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"watchdog-wallet/internal/syncer"
)

// 동기화 조각의 계정 표 상태 칸은 5.4절의 한국어 글자다.
func TestSyncFragmentStateTexts(t *testing.T) {
	e := newAcctEnv(t, true)
	id := syncAcct(t, e, 0)
	ids := strconv.FormatInt(id, 10)
	row := func() string {
		_, body := e.get("/fragments/sync")
		i := strings.Index(body, `id="sync-accounts"`)
		if i < 0 {
			t.Fatalf("계정 표 없음: %s", body)
		}
		j := strings.Index(body[i:], "</tr>\n</tbody>")
		if j < 0 {
			j = len(body) - i
		}
		return body[i : i+j]
	}
	want := func(state string) {
		t.Helper()
		if r := row(); !strings.Contains(r, "<td>"+state+"</td>") {
			t.Fatalf("상태 %q 없음: %s", state, r)
		}
	}
	want("쉬는 중")
	e.s.sync.Request(id, "manual")
	want("대기 중")
	wantLocation(t, "취소", e.postPath("/accounts/"+ids+"/sync/cancel"), 303, "/sync")
	want("취소됨")

	entered := make(chan struct{}, 1)
	w := syncer.New(syncer.Options{DB: e.s.opts.DB, Chain: "testnet4",
		Node: func(ctx context.Context) (syncer.Node, error) {
			entered <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		}})
	w.Start(context.Background())
	t.Cleanup(w.Stop)
	e.s.sync = w
	db := e.s.opts.DB
	if _, err := db.Exec(`UPDATE sync_state SET first_synced_at='2020-01-01T00:00:00Z' WHERE account_id=?`, id); err != nil {
		t.Fatal(err)
	}
	w.Request(id, "manual")
	<-entered
	want("동기화 중")
	if _, err := db.Exec(`INSERT INTO sync_runs(account_id, trigger, started_at, start_height, reorg_rollback_to) VALUES(?, 'auto', '2020-01-02T00:00:00Z', 0, -1)`, id); err != nil {
		t.Fatal(err)
	}
	want("다시 수집 중")
}

// 최근 실행의 시작, 끝은 현지 꼴이고 datetime 속성은 UTC다. 끝나지 않은 실행의 끝은 «없음»이다.
func TestSyncRunsLocalTimes(t *testing.T) {
	e := newAcctEnv(t, true)
	id := syncAcct(t, e, 0)
	db := e.s.opts.DB
	if _, err := db.Exec(`INSERT INTO sync_runs(account_id, trigger, started_at, finished_at, result, start_height, end_height) VALUES(?, 'manual', '2026-03-04T05:06:07.123456789Z', '2026-03-04T05:06:09.5Z', 'ok', 0, 5)`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sync_runs(account_id, trigger, started_at, start_height) VALUES(?, 'auto', '2026-03-05T01:02:03.000000001Z', 6)`, id); err != nil {
		t.Fatal(err)
	}
	_, body := e.get("/fragments/sync")
	loc := func(s string) string {
		tm, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			t.Fatal(err)
		}
		return formatLocal(tm)
	}
	for _, w := range []string{
		`<td><time datetime="2026-03-04T05:06:07Z">` + loc("2026-03-04T05:06:07Z") + `</time></td><td><time datetime="2026-03-04T05:06:09Z">` + loc("2026-03-04T05:06:09Z") + `</time></td>`,
		`<td><time datetime="2026-03-05T01:02:03Z">` + loc("2026-03-05T01:02:03Z") + `</time></td><td>없음</td><td>진행 중</td>`,
	} {
		if !strings.Contains(body, w) {
			t.Fatalf("%q 없음: %s", w, body)
		}
	}
}

// /node의 마지막 시도, 마지막 조회는 현지 꼴이고 datetime 속성은 UTC다.
func TestNodePageLocalTimes(t *testing.T) {
	f := newFakeCore(t)
	e := newRPCEnv(t)
	wantLocation(t, "저장", e.post(rpcValues("127.0.0.1", f.port(), fakeUser, fakePass)), 303, "/settings")
	at := "2026-01-02T03:04:05Z"
	local := localTime(&at)
	_, page := e.get("/node")
	if w := `마지막 조회</th><td><time datetime="` + at + `">` + local + `</time>`; !strings.Contains(page, w) {
		t.Fatalf("%q 없음: %s", w, page)
	}
	f.srv.Close()
	e.now = e.now.Add(16 * time.Second)
	at = "2026-01-02T03:04:21Z"
	local = localTime(&at)
	_, page = e.get("/node")
	if w := `마지막 시도: <time datetime="` + at + `">` + local + `</time>`; !strings.Contains(page, w) {
		t.Fatalf("%q 없음: %s", w, page)
	}
}

// 계정 요약의 마지막 동기화는 현지 꼴이다.
func TestAccountSummaryLastSyncedLocal(t *testing.T) {
	e := newAcctEnv(t, true)
	id := syncAcct(t, e, 0)
	if _, err := e.s.opts.DB.Exec(`UPDATE sync_state SET last_synced_at='2026-03-04T05:06:07.123456789Z' WHERE account_id=?`, id); err != nil {
		t.Fatal(err)
	}
	tm := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	_, body := e.get("/accounts/" + strconv.FormatInt(id, 10))
	if w := `마지막 동기화</th><td>` + formatLocal(tm) + `</td>`; !strings.Contains(body, w) {
		t.Fatalf("%q 없음: %s", w, body)
	}
}
