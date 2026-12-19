package web

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// 내 거래가 돌려준 미확인 잔돈은 쓸 수 있고, 남이 보낸 미확인 출력은 쓰지 않는다.
// 자동 선택은 확정 UTXO를 먼저 쓴다.
func TestSendUnconfirmedOwnChange(t *testing.T) {
	e := newSendEnv(t)
	own := e.utxo(t, e.native, 2, 1, 50000000, 0)   // 내 거래(tx2)의 잔돈
	other := e.utxo(t, e.native, 3, 0, 50000000, 0) // 남이 보낸 미확인 입금
	// tx2는 이 계정의 출력(tx1:0)을 썼다(아직 멤풀).
	e.utxo(t, e.native, 1, 0, 60000000, 10)
	if _, err := e.s.opts.DB.Exec(`INSERT INTO spends (account_id, prev_txid, prev_vout, spend_txid, spend_vin, value_sats, address, block_height)
VALUES (?, ?, 0, ?, 0, 60000000, 'x', NULL)`, e.native, tx64(1), tx64(2)); err != nil {
		t.Fatal(err)
	}

	f := e.form(e.native, "1000000", "2")
	f["utxo"] = []string{other}
	r, body := e.postDraft(f)
	wantStatus(t, "남의 미확인", r, 400)
	wantErrDiv(t, "남의 미확인", body, "고른 UTXO 가운데 쓸 수 없는 것이 있다(남이 보낸 미확인 출력, 쓰는 중, 다른 초안이 잡음)")

	f = e.form(e.native, "1000000", "2")
	f["utxo"] = []string{own}
	id := e.mustCreate(t, f)
	_, page := e.getp(draftPath(id, ""))
	if !strings.Contains(page, `id="draft-unconfirmed"`) || !strings.Contains(page, "입력 1개가 아직 확정되지 않은 내 잔돈이다") {
		t.Fatal("미확인 입력 안내가 없다")
	}
	_, list := e.getp("/send/drafts")
	if !strings.Contains(list, "미확인 입력") {
		t.Fatal("목록에 미확인 입력 표시가 없다")
	}

	// 자동 선택: 확정 UTXO가 있으면 그것부터 쓴다.
	e.utxo(t, e.native, 4, 0, 90000000, 20)
	id2 := e.mustCreate(t, e.form(e.native, "1000000", "2"))
	d, _ := e.apiDraft(t, id2)
	if len(d.Inputs) != 1 || d.Inputs[0].TxID != tx64(4) {
		t.Fatalf("확정 UTXO를 먼저 써야 한다: %+v", d.Inputs)
	}
	// 확정 UTXO가 모두 잡히면 남은 내 미확인 잔돈은 없으므로(이미 초안이 잡음) 모자라다.
	r, body = e.postDraft(e.form(e.native, "1000000", "2"))
	wantStatus(t, "모자람", r, 400)
	wantErrDiv(t, "모자람", body, "쓸 수 있는 잔액이 모자란다")
}

// 초안 목록 화면은 모든 계정 또는 고른 계정의 초안을 새것부터 보이고, 줄마다 지우기 단추를 둔다.
func TestDraftsListPage(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	e.utxo(t, e.native, 2, 0, 100000000, 10)
	a := e.mustCreate(t, e.form(e.native, "1000000", "2"))
	b := e.mustCreate(t, e.form(e.native, "1000000", "2"))
	acct := strconv.FormatInt(e.native, 10)

	r, page := e.getp("/send/drafts")
	wantStatus(t, "목록", r, 200)
	ia, ib := strings.Index(page, `data-draft-id="`+idStr(a)+`"`), strings.Index(page, `data-draft-id="`+idStr(b)+`"`)
	if ia < 0 || ib < 0 || ib > ia {
		t.Fatal("새 초안이 위에 와야 한다")
	}
	if !strings.Contains(page, `<th>계정</th>`) || strings.Count(page, `/delete" class="inline-form"`) != 2 || !strings.Contains(page, `name="next" value="list"`) {
		t.Fatal("모든 계정 목록의 열이나 지우기 단추가 틀리다")
	}
	r, page = e.getp("/send/drafts?account=" + acct)
	wantStatus(t, "계정 목록", r, 200)
	if strings.Contains(page, `<th>계정</th>`) || !strings.Contains(page, `name="next" value="list-account"`) {
		t.Fatal("계정을 고른 목록이 틀리다")
	}
	for _, q := range []string{"999", "abc", "0"} {
		r, _ = e.getp("/send/drafts?account=" + q)
		wantStatus(t, "없는 계정 "+q, r, 404)
	}

	// 목록에서 지우면 목록으로 돌아간다.
	r = e.do(req{method: "POST", path: draftPath(a, "/delete"), token: e.tok, form: url.Values{"next": {"list-account"}}})
	wantLocation(t, "목록에서 지우기", r, 303, "/send/drafts?account="+acct)
	r = e.do(req{method: "POST", path: draftPath(b, "/delete"), token: e.tok, form: url.Values{"next": {originOf("https", "evil.example")}}})
	wantLocation(t, "모르는 next", r, 303, "/send?account="+acct)
	_, page = e.getp("/send/drafts")
	if !strings.Contains(page, "초안이 없다.") {
		t.Fatal("지운 뒤 목록이 비지 않았다")
	}
}

// 전파한 초안은 동기화가 거래를 잡은 뒤에 기록을 지울 수 있다.
func TestDeleteBroadcastDraftAfterSync(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	id := e.mustCreate(t, e.form(e.native, "1000000", "2"))
	e.setDraft(t, id, `status = 'broadcast', txid = ?, broadcast_at = '2026-01-01T00:00:00Z'`, tx64(9))
	_, page := e.getp(draftPath(id, ""))
	if strings.Contains(page, `id="draft-delete"`) {
		t.Fatal("동기화 전에는 지우기 단추가 없어야 한다")
	}
	if _, err := e.s.opts.DB.Exec(`INSERT INTO transactions (account_id, txid, received_sats, sent_sats, net_sats, first_seen_at)
VALUES (?, ?, 0, 1000, -1000, '2026-01-01T00:00:01Z')`, e.native, tx64(9)); err != nil {
		t.Fatal(err)
	}
	_, page = e.getp(draftPath(id, ""))
	if !strings.Contains(page, `id="draft-delete"`) || !strings.Contains(page, "이 초안의 기록을 지운다. 전파한 거래는 그대로다") {
		t.Fatal("동기화 뒤에 지우기 단추가 없다")
	}
	r := e.do(req{method: "POST", path: draftPath(id, "/delete"), token: e.tok, form: url.Values{"next": {"list"}}})
	wantLocation(t, "전파 초안 지우기", r, 303, "/send/drafts")
	if e.draftCount(t) != 0 {
		t.Fatal("지우지 않았다")
	}
}
