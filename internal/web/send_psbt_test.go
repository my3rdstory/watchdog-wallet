package web

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestFitsSingleQR(t *testing.T) {
	if !fitsSingleQR(strings.Repeat("A", 200)) {
		t.Fatal("작은 내용이 담기지 않았다")
	}
	if fitsSingleQR(strings.Repeat("A", 5000)) {
		t.Fatal("용량을 넘는 내용이 담겼다")
	}
}

// 대문자 bech32 받는 주소는 코어가 정규화한 소문자 주소로 PSBT를 만들고 저장하고 대조한다.
func TestSendUppercaseRecipientAddress(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	f := e.form(e.native, "30000000", "2.5")
	f.Set("to_address", strings.ToUpper(e.dest))
	id := e.mustCreate(t, f)
	d, _ := e.apiDraft(t, id)
	found := false
	for _, o := range d.Outputs {
		if o.Role == "recipient" {
			found = true
			if o.Address != e.dest {
				t.Fatalf("받는 주소가 정규화되지 않았다: %q", o.Address)
			}
		}
	}
	if !found {
		t.Fatal("받는 출력이 없다")
	}
}

// createpsbt 실패는 사람이 넣은 주소가 담긴 코어 문구를 화면과 로그에 싣지 않는다.
func TestSendCreatePSBTFailureHidesAddress(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	e.sc.set(func(c *sendCore) { c.failMethod, c.failCode = "createpsbt", -8 })
	r, body := e.postDraft(e.form(e.native, "30000000", "2.5"))
	wantStatus(t, "createpsbt 실패", r, 502)
	wantErrDiv(t, "createpsbt", body, "createpsbt: RPC 오류(코드 -8)")
	if strings.Contains(body, "fake core failure") || strings.Contains(body, e.dest) {
		t.Fatal("코어 문구나 주소가 본문에 있다")
	}
	if strings.Contains(e.logs.String(), "fake core failure") || strings.Contains(e.logs.String(), e.dest) {
		t.Fatal("로그에 코어 문구나 주소가 있다")
	}
	if e.draftCount(t) != 0 {
		t.Fatal("초안이 생겼다")
	}
}

// 잠금을 잡은 요청이 있으면 다른 요청은 RPC 기한 안에 503과 «다른 초안을 만드는 중이다…»로 같은 화면을 다시 그리고, 잠금이 풀리면 다시 된다(PRD 5.2절, 6.7.4절 1단계).
func TestSendLockWaitHonorsDeadline(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	e.s.rpcCheck = 300 * time.Millisecond
	e.s.sendSem <- struct{}{}
	start := time.Now()
	r, body := e.postDraft(e.form(e.native, "30000000", "2.5"))
	wantStatus(t, "잠금 대기", r, 503)
	wantErrDiv(t, "잠금 대기", body, "다른 초안을 만드는 중이다. 잠시 뒤 다시 시도한다")
	if strings.Contains(body, "연결 실패") {
		t.Fatal("연결 실패 문구가 있다")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("기한이 듣지 않았다")
	}
	if e.draftCount(t) != 0 {
		t.Fatal("초안이 생겼다")
	}
	<-e.s.sendSem
	e.s.rpcCheck = 10 * time.Second
	e.mustCreate(t, e.form(e.native, "30000000", "2.5"))
}

// 받는 주소가 내 입금 주소(주소 체인 0)여도 가짜 코어는 그 출력에 bip32_derivs를 채운다(PRD 6.7.4절 4단계).
// 그 상태에서 초안이 만들어져야 한다.
func TestSendRecipientIsOwnDepositAddress(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	var own string
	if err := e.s.opts.DB.QueryRow(`SELECT address FROM addresses WHERE account_id = ? AND branch = 0 AND idx = 1`, e.native).Scan(&own); err != nil {
		t.Fatal(err)
	}
	// 가짜 decodepsbt가 주소 표에 있는 받는 주소에 bip32_derivs를 채우는지 먼저 확인한다.
	var fp fakePSBT
	if err := json.Unmarshal([]byte(`{"outs":[{"Addr":"`+own+`","Sats":1000}]}`), &fp); err != nil {
		t.Fatal(err)
	}
	dec := e.sc.decoded(fp, "")
	outs, _ := dec["outputs"].([]any)
	if len(outs) != 1 {
		t.Fatalf("출력 수 %d", len(outs))
	}
	if po, _ := outs[0].(map[string]any); po["bip32_derivs"] == nil {
		t.Fatal("가짜 decodepsbt가 내 입금 주소 출력에 bip32_derivs를 채우지 않았다")
	}
	f := e.form(e.native, "30000000", "2.5")
	f.Set("to_address", own)
	r, body := e.postDraft(f)
	if r.StatusCode != 303 {
		t.Fatalf("상태 %d %s", r.StatusCode, body)
	}
	if e.draftCount(t) != 1 {
		t.Fatal("초안이 저장되지 않았다")
	}
}
