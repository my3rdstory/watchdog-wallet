package web

import (
	"context"
	"encoding/hex"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"watchdog-wallet/internal/store"
)

func (e *sendEnv) mpParams() []string {
	e.sc.mu3.Lock()
	defer e.sc.mu3.Unlock()
	return append([]string(nil), e.sc.mpParams...)
}

func (e *sendEnv) sendParams() []string {
	e.sc.mu3.Lock()
	defer e.sc.mu3.Unlock()
	return append([]string(nil), e.sc.sendParams...)
}

func (e *sendEnv) rowOf(t *testing.T, id int64) (status string, hexv, txid, bat *string) {
	t.Helper()
	if err := e.s.opts.DB.QueryRow(`SELECT status, signed_tx_hex, txid, broadcast_at FROM drafts WHERE id = ?`, id).
		Scan(&status, &hexv, &txid, &bat); err != nil {
		t.Fatal(err)
	}
	return
}

func (e *sendEnv) activeInputs(t *testing.T, id int64) int {
	t.Helper()
	var n int
	if err := e.s.opts.DB.QueryRow(`SELECT count(*) FROM draft_inputs WHERE draft_id = ? AND active = 1`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *sendEnv) wantBroadcastQueued(t *testing.T, acct int64) {
	t.Helper()
	st := e.s.sync.Status()
	if len(st.Queue) != 1 || st.Queue[0].AccountID != acct || st.Queue[0].Trigger != "broadcast" {
		t.Fatalf("대기 줄 %+v", st.Queue)
	}
}

func (e *sendEnv) postBroadcast(id int64) (*http.Response, string) {
	r := e.do(req{method: "POST", path: draftPath(id, "/broadcast"), token: e.tok})
	return r, bodyOf(r)
}

// signedDraft는 서명본까지 들여온 초안을 만든다.
func (e *sendEnv) signedDraft(t *testing.T) int64 {
	t.Helper()
	id, psbt := e.newDraft(t)
	r, _ := e.postSigned(id, signedB64(t, psbt, nil))
	wantStatus(t, "들여오기", r, 303)
	e.wantSaved(t, id, "들여오기")
	return id
}

func TestSignedMempoolRejectedKeepsDraft(t *testing.T) {
	e := newSendEnv(t)
	id, psbt := e.newDraft(t)
	reason := `<b>&"x"`
	e.sc.set(func(c *sendCore) { c.mpReject = reason })
	r, body := e.postSigned(id, signedB64(t, psbt, nil))
	wantStatus(t, "거부", r, 400)
	wantErrDiv(t, "거부", body, "testmempoolaccept가 거래를 받아들이지 않았다: &lt;b&gt;&amp;&#34;x&#34;")
	if strings.Contains(body, reason) {
		t.Fatal("reject-reason을 이스케이프하지 않았다")
	}
	e.wantUnchanged(t, id, "거부")
	st, h, _, _ := e.rowOf(t, id)
	if st != "draft" || (h != nil && *h != "") {
		t.Fatalf("signed_tx_hex가 남았다 %s %v", st, h)
	}
	if strings.Contains(e.logs.String(), "&amp;") || strings.Contains(e.logs.String(), `<b>`) {
		t.Fatal("reject-reason이 로그에 남았다")
	}

	// 빈 사유
	e.sc.set(func(c *sendCore) { c.mpReject = "" })
	e.sc.set(func(c *sendCore) { c.mpReject = " " })
	r, body = e.postSigned(id, signedB64(t, psbt, nil))
	wantStatus(t, "공백 사유", r, 400)
	wantErrDiv(t, "공백 사유", body, "testmempoolaccept가 거래를 받아들이지 않았다")
}

func TestSignedMempoolRejectOnSignedKeepsOld(t *testing.T) {
	e := newSendEnv(t)
	id := e.signedDraft(t)
	_, h0, t0, _ := e.rowOf(t, id)
	d, _ := e.apiDraft(t, id)
	e.sc.set(func(c *sendCore) { c.mpReject = "min relay fee not met" })
	r, body := e.postSigned(id, hex.EncodeToString(signedJSON(t, *d.UnsignedPSBT, func(m map[string]any) { m["witness_noise"] = 2 })))
	wantStatus(t, "거부", r, 400)
	wantErrDiv(t, "거부", body, "min relay fee not met")
	st, h1, t1, _ := e.rowOf(t, id)
	if st != "signed" || *h1 != *h0 || *t1 != *t0 {
		t.Fatal("옛 서명본이 바뀌었다")
	}
}

func TestSignedMissingInputsIs400(t *testing.T) {
	for _, reason := range []string{"missing-inputs", "bad-txns-inputs-missingorspent"} {
		e := newSendEnv(t)
		id, psbt := e.newDraft(t)
		e.sc.set(func(c *sendCore) { c.mpReject = reason })
		r, body := e.postSigned(id, signedB64(t, psbt, nil))
		wantStatus(t, reason, r, 400)
		wantErrDiv(t, reason, body, reason)
		e.wantUnchanged(t, id, reason)
		e.wantNoBroadcast(t, id)
	}
}

func (e *sendEnv) wantNoBroadcast(t *testing.T, id int64) {
	t.Helper()
	_, _, _, bat := e.rowOf(t, id)
	if bat != nil {
		t.Fatal("broadcast_at이 있다")
	}
}

func TestSignedAlreadyKnownBecomesBroadcast(t *testing.T) {
	for _, reason := range []string{"txn-already-in-mempool", "txn-already-known"} {
		t.Run(reason, func(t *testing.T) {
			e := newSendEnv(t)
			id, psbt := e.newDraft(t)
			e.sc.set(func(c *sendCore) { c.mpReject = reason })
			r, _ := e.postSigned(id, signedB64(t, psbt, nil))
			wantLocation(t, reason, r, 303, draftPath(id, ""))
			st, h, txid, bat := e.rowOf(t, id)
			if st != "broadcast" || h == nil || txid == nil || bat == nil {
				t.Fatalf("상태 %s %v %v %v", st, h, txid, bat)
			}
			if n := e.activeInputs(t, id); n != 0 {
				t.Fatalf("active 입력 %d", n)
			}
			d, _ := e.apiDraft(t, id)
			e.wantBroadcastQueued(t, d.AccountID)
			if e.countCalls("sendrawtransaction") != 0 {
				t.Fatal("sendrawtransaction을 불렀다")
			}
			_, page := e.getp(draftPath(id, ""))
			if !strings.Contains(page, "이미 전파된 거래다") || !strings.Contains(page, `data-draft-status="broadcast"`) {
				t.Fatal("이미 전파된 거래 표시가 없다")
			}
			// 다시 들여오면 409
			r, _ = e.postSigned(id, signedB64(t, psbt, nil))
			wantStatus(t, "다시", r, 409)
		})
	}
}

func TestSignedAllowedShowsVsizeAndFee(t *testing.T) {
	e := newSendEnv(t)
	id, psbt := e.newDraft(t)
	r, _ := e.postSigned(id, signedB64(t, psbt, nil))
	wantLocation(t, "허용", r, 303, draftPath(id, ""))
	e.wantSaved(t, id, "허용")
	mp := e.mpParams()
	if len(mp) != 1 {
		t.Fatalf("testmempoolaccept %v", mp)
	}
	_, hx, _, _ := e.rowOf(t, id)
	if want := `[["` + *hx + `"]]`; mp[0] != want {
		t.Fatalf("testmempoolaccept params %s", mp[0])
	}
	_, page := e.getp(draftPath(id, ""))
	for _, w := range []string{"검증을 마쳤다. 전파하기 전에 받는 주소와 금액을 다시 확인한다", "가상 크기 141 vB", "수수료 ", "0.00000353", "353 sats"} {
		if !strings.Contains(page, w) {
			t.Fatalf("%q가 없다", w)
		}
	}
	// 프로세스를 다시 시작한 것처럼 맵을 비우면 크기 줄만 빠진다.
	e.s.bcast.drop(id)
	_, page = e.getp(draftPath(id, ""))
	if !strings.Contains(page, "검증을 마쳤다") || strings.Contains(page, "가상 크기 141") {
		t.Fatal("맵을 비운 뒤 화면이 맞지 않다")
	}
	if !strings.Contains(page, `action="/send/drafts/`+idStr(id)+`/broadcast"`) {
		t.Fatal("전파 폼이 없다")
	}
}

func idStr(id int64) string { return strings.TrimPrefix(draftPath(id, ""), "/send/drafts/") }

func TestSignedMempoolRPCError502(t *testing.T) {
	e := newSendEnv(t)
	id, psbt := e.newDraft(t)
	e.sc.set(func(c *sendCore) { c.failMethod, c.failCode = "testmempoolaccept", -26 })
	r, body := e.postSigned(id, signedB64(t, psbt, nil))
	wantStatus(t, "RPC 오류", r, 502)
	wantErrDiv(t, "RPC 오류", body, "testmempoolaccept: RPC 오류 -26: fake core failure")
	e.wantUnchanged(t, id, "RPC 오류")
	if strings.Contains(e.logs.String(), "fake core failure") {
		t.Fatal("코어 문구가 로그에 남았다")
	}
}

func TestBroadcastDraftIs409(t *testing.T) {
	e := newSendEnv(t)
	id, _ := e.newDraft(t)
	r, body := e.postBroadcast(id)
	wantStatus(t, "서명 전", r, 409)
	wantErrDiv(t, "서명 전", body, "먼저 서명본을 들여온다")
	if e.countCalls("sendrawtransaction") != 0 {
		t.Fatal("sendrawtransaction을 불렀다")
	}
	r, _ = e.postBroadcast(9999)
	wantStatus(t, "없는 초안", r, 404)
}

func TestBroadcastSuccessAndRepeat(t *testing.T) {
	e := newSendEnv(t)
	id := e.signedDraft(t)
	d, _ := e.apiDraft(t, id)
	r, _ := e.postBroadcast(id)
	wantLocation(t, "전파", r, 303, draftPath(id, ""))
	if e.countCalls("sendrawtransaction") != 1 {
		t.Fatalf("RPC %v", e.rpcCalls())
	}
	st, hx, txid, bat := e.rowOf(t, id)
	if st != "broadcast" || bat == nil || *txid != *d.TxID {
		t.Fatalf("상태 %s %v", st, bat)
	}
	if sp := e.sendParams(); len(sp) != 1 || sp[0] != `["`+*hx+`"]` {
		t.Fatalf("sendrawtransaction params %v", sp)
	}
	if n := e.activeInputs(t, id); n != 0 {
		t.Fatalf("active 입력 %d", n)
	}
	e.wantBroadcastQueued(t, d.AccountID)
	for _, s := range []string{*txid, *hx} {
		if strings.Contains(e.logs.String(), s) {
			t.Fatal("로그에 거래가 남았다")
		}
	}

	_, page := e.getp(draftPath(id, ""))
	for _, w := range []string{*txid, "전파 시각", "내 노드의 거래 목록에서 확인한다", `data-draft-status="broadcast"`} {
		if !strings.Contains(page, w) {
			t.Fatalf("%q가 없다", w)
		}
	}
	if strings.Contains(page, "이미 전파된 거래다") || strings.Contains(page, `/broadcast"`) || strings.Contains(page, `/delete"`) || strings.Contains(page, `id="import"`) {
		t.Fatal("전파 뒤 화면에 맞지 않는 요소가 있다")
	}
	// testnet4에서는 거래 ID만 mempool.space 링크다(PRD 5.4절). 그 밖의 외부 링크는 없다.
	for _, m := range regexp.MustCompile(`href="(https?:[^"]*)"`).FindAllStringSubmatch(page, -1) {
		if !strings.HasPrefix(m[1], "https://mempool.space/testnet4/tx/") {
			t.Fatalf("외부 링크가 있다: %s", m[1])
		}
	}

	// 다시 전파
	r, _ = e.postBroadcast(id)
	wantLocation(t, "다시 전파", r, 303, draftPath(id, ""))
	if e.countCalls("sendrawtransaction") != 1 {
		t.Fatal("다시 sendrawtransaction을 불렀다")
	}
	// 전파한 초안은 지울 수 없다
	r = e.do(req{method: "POST", path: draftPath(id, "/delete"), token: e.tok})
	wantStatus(t, "지우기", r, 409)
}

func TestBroadcastRPCErrorKeepsSigned(t *testing.T) {
	e := newSendEnv(t)
	id := e.signedDraft(t)
	e.sc.set(func(c *sendCore) { c.failMethod, c.failCode = "sendrawtransaction", -26 })
	r, body := e.postBroadcast(id)
	wantStatus(t, "RPC 오류", r, 502)
	wantErrDiv(t, "RPC 오류", body, "sendrawtransaction: RPC 오류 -26: fake core failure")
	st, _, _, bat := e.rowOf(t, id)
	if st != "signed" || bat != nil || e.activeInputs(t, id) == 0 {
		t.Fatal("상태가 바뀌었다")
	}
	if strings.Contains(e.logs.String(), "fake core failure") {
		t.Fatal("코어 문구가 로그에 남았다")
	}
	if len(e.s.sync.Status().Queue) != 0 {
		t.Fatal("동기화를 요청했다")
	}
}

func TestBroadcastTxidMismatch502(t *testing.T) {
	e := newSendEnv(t)
	id := e.signedDraft(t)
	e.sc.set(func(c *sendCore) { c.sendTxID = strings.Repeat("ab", 32) })
	r, body := e.postBroadcast(id)
	wantStatus(t, "txid 다름", r, 502)
	wantErrDiv(t, "txid 다름", body, "sendrawtransaction: 잘못된 응답")
	st, _, _, bat := e.rowOf(t, id)
	if st != "signed" || bat != nil {
		t.Fatal("상태가 바뀌었다")
	}
	// 대소문자만 다르면 같은 거래로 본다.
	d, _ := e.apiDraft(t, id)
	e.sc.set(func(c *sendCore) { c.sendTxID = strings.ToUpper(*d.TxID) })
	r, _ = e.postBroadcast(id)
	wantStatus(t, "대문자", r, 303)
}

func TestBroadcastCrossOriginAndLogin(t *testing.T) {
	e := newSendEnv(t)
	id := e.signedDraft(t)
	r := e.do(req{method: "POST", path: draftPath(id, "/broadcast"), token: e.tok,
		header: map[string]string{"Sec-Fetch-Site": "cross-site"}})
	wantStatus(t, "교차 출처", r, 403)
	r = e.do(req{method: "POST", path: draftPath(id, "/broadcast")})
	wantLocation(t, "세션 없음", r, 303, "/login")
	if e.countCalls("sendrawtransaction") != 0 {
		t.Fatal("sendrawtransaction을 불렀다")
	}
}

func TestBroadcastedInputsNotReusable(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	utxo := tx64(1) + ":0"
	f := e.form(e.native, "30000000", "2.5")
	f.Set("utxo", utxo)
	id := e.mustCreate(t, f)
	d, _ := e.apiDraft(t, id)
	r, _ := e.postSigned(id, signedB64(t, *d.UnsignedPSBT, nil))
	wantStatus(t, "들여오기", r, 303)
	r, _ = e.postBroadcast(id)
	wantStatus(t, "전파", r, 303)
	// 동기화가 아직 지출을 잡지 않았다. 같은 UTXO로 초안을 만들 수 없다(6.7.2절).
	r, body := e.postDraft(f)
	wantStatus(t, "같은 utxo", r, 400)
	wantErrDiv(t, "같은 utxo", body, msgUTXONotUsable)
	// 자동 선택도 쓸 UTXO가 없다.
	r, body = e.postDraft(e.form(e.native, "30000000", "2.5"))
	wantStatus(t, "자동 선택", r, 400)
	wantErrDiv(t, "자동 선택", body, "쓸 수 있는 잔액이 모자란다")
}

func TestBcastStoreBounded(t *testing.T) {
	var b bcastStore
	for i := int64(1); i <= 3*bcastMax; i++ {
		b.put(i, bcastInfo{txid: "AB"})
	}
	if len(b.m) > bcastMax {
		t.Fatalf("맵 크기 %d", len(b.m))
	}
	b.put(7, bcastInfo{txid: "Ab", vsize: 5})
	if info, ok := b.get(7, "aB"); !ok || info.vsize != 5 {
		t.Fatal("대소문자 무시 견줌이 안 된다")
	}
	if _, ok := b.get(7, "cd"); ok {
		t.Fatal("txid가 다른데 보인다")
	}
}

func TestBroadcastDraftDeletedMeanwhileStillRequestsSync(t *testing.T) {
	e := newSendEnv(t)
	id := e.signedDraft(t)
	d, _ := e.apiDraft(t, id)
	e.sc.set(func(c *sendCore) {
		c.onSend = func() {
			if _, err := store.DeleteDraft(context.Background(), e.s.opts.DB, id); err != nil {
				t.Error(err)
			}
		}
	})
	r, _ := e.postBroadcast(id)
	wantStatus(t, "지워진 초안", r, 404)
	if e.countCalls("sendrawtransaction") != 1 {
		t.Fatal("sendrawtransaction을 부르지 않았다")
	}
	e.wantBroadcastQueued(t, d.AccountID)
}
