package web

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func (e *sendEnv) splitForm(acct int64, utxos []string, unit, count, rate string) url.Values {
	f := url.Values{"account_id": {strconv.FormatInt(acct, 10)}, "unit_sats": {unit}, "count": {count},
		"fee_rate_sat_vb": {rate}, "utxo": utxos}
	return f
}

func (e *sendEnv) mergeForm(acct int64, utxos []string, rate string) url.Values {
	return url.Values{"account_id": {strconv.FormatInt(acct, 10)}, "fee_rate_sat_vb": {rate}, "utxo": utxos}
}

func (e *sendEnv) postTo(path string, f url.Values) (int, string, string) {
	r := e.do(req{method: "POST", path: path, token: e.tok, form: f})
	body := bodyOf(r)
	return r.StatusCode, r.Header.Get("Location"), body
}

func TestSplitMergeLegacy400(t *testing.T) {
	e := newSendEnv(t)
	leg := strconv.FormatInt(e.legacy, 10)
	for _, c := range []struct{ path, msg string }{
		{"/send/split", "레거시 계정은 나누기를 지원하지 않는다"},
		{"/send/merge", "레거시 계정은 합치기를 지원하지 않는다"},
	} {
		r, body := e.getp(c.path + "?account=" + leg)
		wantStatus(t, "레거시 GET "+c.path, r, 400)
		wantErrDiv(t, "레거시 GET "+c.path, body, c.msg)
		code, _, body := e.postTo(c.path, e.mergeForm(e.legacy, nil, "2"))
		if code != 400 {
			t.Fatalf("레거시 POST %s: %d", c.path, code)
		}
		wantErrDiv(t, "레거시 POST "+c.path, body, c.msg)
		if e.draftCount(t) != 0 {
			t.Fatal("초안이 생겼다")
		}
	}
}

func TestSplitGetForm(t *testing.T) {
	e := newSendEnv(t)
	u := e.utxo(t, e.native, 1, 0, 100000000, 10)
	acct := strconv.FormatInt(e.native, 10)
	r, body := e.getp("/send/split?account=" + acct + "&utxo=" + u)
	wantStatus(t, "나누기 GET", r, 200)
	for _, w := range []string{`name="unit_sats"`, `name="count"`, `name="fee_rate_sat_vb"`, `name="account_id"`, `name="utxo" value="` + u + `"`,
		`action="/send/split"`, "나중의 수수료가 줄지만", `id="fee-source"`} {
		if !strings.Contains(body, w) {
			t.Fatalf("나누기 화면에 %q가 없다", w)
		}
	}
	r, body = e.getp("/send/merge?account=" + acct + "&utxo=" + u + "&utxo=" + tx64(2) + ":0")
	wantStatus(t, "합치기 GET", r, 200)
	if strings.Contains(body, `name="unit_sats"`) || !strings.Contains(body, `action="/send/merge"`) || !strings.Contains(body, tx64(2)+":0") {
		t.Fatal("합치기 화면")
	}
	r, _ = e.getp("/send/split?account=9999")
	wantStatus(t, "없는 계정", r, 404)
	r, body = e.getp("/send/split?account=" + acct + "&utxo=zz")
	wantStatus(t, "utxo 형식", r, 400)
	wantErrDiv(t, "utxo 형식", body, msgUTXOBad)
	r, _ = e.getp("/send/merge?account=x")
	wantStatus(t, "account 형식", r, 400)
}

func TestSplitBadInputs400(t *testing.T) {
	e := newSendEnv(t)
	a := e.utxo(t, e.native, 1, 0, 100000000, 10)
	b := e.utxo(t, e.native, 2, 0, 50000000, 10)
	c := e.utxo(t, e.native, 3, 0, 20000, 10)
	cases := []struct {
		what, msg string
		f         url.Values
	}{
		{"UTXO 둘", "나누기는 UTXO 하나만 고른다", e.splitForm(e.native, []string{a, b}, "10000", "2", "2")},
		{"UTXO 없음", "나누기는 UTXO 하나만 고른다", e.splitForm(e.native, nil, "10000", "2", "2")},
		{"count × unit > UTXO", "조각 금액과 수가 UTXO 금액보다 크다", e.splitForm(e.native, []string{c}, "10000", "3", "2")},
		{"두 조각도 못 만듦", "이 UTXO로는 두 조각도 만들 수 없다", e.splitForm(e.native, []string{c}, "10000", "", "2")},
		{"unit 작음", "조각 금액은", e.splitForm(e.native, []string{a}, "9999", "2", "2")},
		{"unit 정수 아님", "조각 금액은", e.splitForm(e.native, []string{a}, "1e5", "2", "2")},
		{"count 0", "조각 수는", e.splitForm(e.native, []string{a}, "10000", "0", "2")},
		{"count 음수", "조각 수는", e.splitForm(e.native, []string{a}, "10000", "-3", "2")},
		{"count 1", "조각 수는", e.splitForm(e.native, []string{a}, "10000", "1", "2")},
		{"count 101", "조각 수는", e.splitForm(e.native, []string{a}, "10000", "101", "2")},
		{"count 글자", "조각 수는", e.splitForm(e.native, []string{a}, "10000", "x", "2")},
		{"수수료율 없음", "", e.splitForm(e.native, []string{a}, "10000", "2", "")},
		{"쓸 수 없는 UTXO", msgUTXONotUsable, e.splitForm(e.native, []string{tx64(99) + ":0"}, "10000", "2", "2")},
	}
	for _, c := range cases {
		code, _, body := e.postTo("/send/split", c.f)
		if code != 400 {
			t.Fatalf("%s: %d", c.what, code)
		}
		wantErrDiv(t, c.what, body, c.msg)
		if strings.Contains(body, "9999") && c.what == "unit 작음" {
			t.Fatalf("%s: 입력값을 되풀이했다", c.what)
		}
	}
	if e.draftCount(t) != 0 {
		t.Fatal("초안이 생겼다")
	}
}

func TestMergeBadInputs400(t *testing.T) {
	e := newSendEnv(t)
	a := e.utxo(t, e.native, 1, 0, 100000000, 10)
	b := e.utxo(t, e.native, 2, 0, 600, 10)
	unconf := e.utxo(t, e.native, 3, 0, 100000, 0)
	cases := []struct {
		what, msg string
		f         url.Values
	}{
		{"UTXO 하나", "합치기는 UTXO를 둘 이상 고른다", e.mergeForm(e.native, []string{a}, "2")},
		{"UTXO 없음", "합치기는 UTXO를 둘 이상 고른다", e.mergeForm(e.native, nil, "2")},
		{"중복", msgUTXOBad, e.mergeForm(e.native, []string{a, a}, "2")},
		{"미확인", msgUTXONotUsable, e.mergeForm(e.native, []string{a, unconf}, "2")},
	}
	for _, c := range cases {
		code, _, body := e.postTo("/send/merge", c.f)
		if code != 400 {
			t.Fatalf("%s: %d", c.what, code)
		}
		wantErrDiv(t, c.what, body, c.msg)
		if c.msg != "" && !strings.Contains(body, c.msg) {
			t.Fatalf("%s: 문구 %q가 없다", c.what, c.msg)
		}
	}
	// 둘 다 있지만 합계가 먼지인 경우
	d := e.utxo(t, e.native, 4, 0, 300, 10)
	code, _, body := e.postTo("/send/merge", e.mergeForm(e.native, []string{b, d}, "2"))
	if code != 400 || !strings.Contains(body, "546") {
		t.Fatalf("먼지 합치기 %d", code)
	}
	if e.draftCount(t) != 0 {
		t.Fatal("초안이 생겼다")
	}
}

func TestSplitCreated(t *testing.T) {
	e := newSendEnv(t)
	u := e.utxo(t, e.native, 1, 0, 100000000, 10)
	id := mustSplit(t, e, e.splitForm(e.native, []string{u}, "1000000", "5", "2"))
	d, _ := e.apiDraft(t, id)
	if d.Kind != "split" || d.Status != "draft" || len(d.Inputs) != 1 || len(d.Outputs) != 6 {
		t.Fatalf("초안 %+v", d)
	}
	seen := map[string]bool{}
	var sum int64
	pieces := 0
	for _, o := range d.Outputs {
		if o.Role != "own" || o.Branch == nil || *o.Branch != 0 || o.Index == nil || seen[o.Address] {
			t.Fatalf("출력 %+v", o)
		}
		seen[o.Address] = true
		sum += o.ValueSats
		if o.ValueSats == 1000000 {
			pieces++
		}
	}
	if pieces != 5 || sum+d.FeeSats != 100000000 {
		t.Fatalf("금액 조각 %d 합 %d 수수료 %d", pieces, sum, d.FeeSats)
	}
	if d.UnsignedPSBT == nil || d.SingleQR == nil {
		t.Fatal("PSBT가 없다")
	}
	r, body := e.getp("/send/drafts/" + strconv.FormatInt(id, 10))
	wantStatus(t, "초안 화면", r, 200)
	if !strings.Contains(body, "나누기") || strings.Contains(body, "받는 주소") || !strings.Contains(body, "/0/") {
		t.Fatal("초안 화면")
	}
	for _, w := range []string{"출력 주소", "출력 금액", "출력 경로"} {
		if !strings.Contains(body, w) {
			t.Fatalf("초안 화면에 %q가 없다", w)
		}
	}
	if strings.Contains(body, "내 주소 주소") || strings.Contains(body, "내 주소 금액") || strings.Contains(body, "내 주소 경로") {
		t.Fatal("own 출력 라벨이 «내 주소 …»로 나온다")
	}
	// 같은 UTXO를 다시 나누면 쓸 수 없는 UTXO다
	code, _, _ := e.postTo("/send/split", e.splitForm(e.native, []string{u}, "1000000", "5", "2"))
	if code != 400 {
		t.Fatalf("같은 UTXO 다시 나누기 %d", code)
	}
}

func mustSplit(t *testing.T, e *sendEnv, f url.Values) int64 {
	t.Helper()
	code, loc, body := e.postTo("/send/split", f)
	if code != 303 {
		t.Fatalf("나누기 %d %s", code, body)
	}
	m := draftLocRe.FindStringSubmatch(loc)
	if m == nil {
		t.Fatalf("Location %q", loc)
	}
	id, _ := strconv.ParseInt(m[1], 10, 64)
	return id
}

func TestSplitMaxCountAndRest(t *testing.T) {
	e := newSendEnv(t)
	u := e.utxo(t, e.native, 1, 0, 10_000_000, 10)
	id := mustSplit(t, e, e.splitForm(e.native, []string{u}, "1000000", "", "2"))
	d, _ := e.apiDraft(t, id)
	// 1,000만 - 출력 2개 수수료(손셈 220 sats) = 조각 9개 + 나머지, 나머지는 546 이상이라 출력 10개
	if len(d.Outputs) != 10 {
		t.Fatalf("출력 %d개", len(d.Outputs))
	}
}

func TestSplitPendingKeepBeyondWindow(t *testing.T) {
	e := newSendEnv(t)
	u := e.utxo(t, e.native, 1, 0, 100000000, 10)
	var maxIdx int
	if err := e.s.opts.DB.QueryRow(`SELECT max(idx) FROM addresses WHERE account_id = ? AND branch = 0`, e.native).Scan(&maxIdx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.opts.DB.Exec(`UPDATE addresses SET used = 1 WHERE account_id = ? AND branch = 0`, e.native); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.opts.DB.Exec(`UPDATE sync_state SET window_end_0 = ? WHERE account_id = ?`, maxIdx, e.native); err != nil {
		t.Fatal(err)
	}
	id := mustSplit(t, e, e.splitForm(e.native, []string{u}, "1000000", "4", "2"))
	d, _ := e.apiDraft(t, id)
	// 조각 4개와 나머지 1개
	if len(d.Outputs) != 5 {
		t.Fatalf("출력 %d개", len(d.Outputs))
	}
	var pk *int
	var keepEnd0 int
	if err := e.s.opts.DB.QueryRow(`SELECT pending_keep_0, keep_end_0 FROM sync_state WHERE account_id = ?`, e.native).Scan(&pk, &keepEnd0); err != nil {
		t.Fatal(err)
	}
	if pk == nil || *pk != maxIdx+5 {
		t.Fatalf("pending_keep_0 = %v, 기대 %d", pk, maxIdx+5)
	}
	for _, o := range d.Outputs {
		if *o.Index <= maxIdx || *o.Index > maxIdx+5 {
			t.Fatalf("번호 %d", *o.Index)
		}
	}
}

func TestSplitReusesFreeDepositAddresses(t *testing.T) {
	e := newSendEnv(t)
	u := e.utxo(t, e.native, 1, 0, 100000000, 10)
	var before int
	_ = e.s.opts.DB.QueryRow(`SELECT count(*) FROM addresses WHERE account_id = ? AND branch = 0`, e.native).Scan(&before)
	id := mustSplit(t, e, e.splitForm(e.native, []string{u}, "1000000", "2", "2"))
	d, _ := e.apiDraft(t, id)
	idx := map[int]bool{}
	for _, o := range d.Outputs {
		idx[*o.Index] = true
	}
	if !idx[0] || !idx[1] || !idx[2] || len(idx) != 3 {
		t.Fatalf("번호 %v", idx)
	}
	var after int
	_ = e.s.opts.DB.QueryRow(`SELECT count(*) FROM addresses WHERE account_id = ? AND branch = 0`, e.native).Scan(&after)
	if after != before {
		t.Fatalf("주소가 늘었다 %d -> %d", before, after)
	}
}

func TestMergeCreated(t *testing.T) {
	e := newSendEnv(t)
	a := e.utxo(t, e.native, 1, 0, 1000000, 10)
	b := e.utxo(t, e.native, 2, 0, 2000000, 10)
	c := e.utxo(t, e.native, 3, 1, 3000000, 11)
	code, loc, body := e.postTo("/send/merge", e.mergeForm(e.native, []string{a, b, c}, "2"))
	if code != 303 {
		t.Fatalf("합치기 %d %s", code, body)
	}
	m := draftLocRe.FindStringSubmatch(loc)
	if m == nil {
		t.Fatalf("Location %q", loc)
	}
	id, _ := strconv.ParseInt(m[1], 10, 64)
	d, _ := e.apiDraft(t, id)
	if d.Kind != "merge" || len(d.Inputs) != 3 || len(d.Outputs) != 1 {
		t.Fatalf("초안 %+v", d)
	}
	o := d.Outputs[0]
	if o.Role != "own" || *o.Branch != 0 || o.ValueSats+d.FeeSats != 6000000 {
		t.Fatalf("출력 %+v 수수료 %d", o, d.FeeSats)
	}
	r, page := e.getp(loc)
	wantStatus(t, "초안 화면", r, 200)
	if !strings.Contains(page, "합치기") {
		t.Fatal("초안 화면")
	}
	for _, w := range []string{"출력 주소", "출력 금액", "출력 경로"} {
		if !strings.Contains(page, w) {
			t.Fatalf("초안 화면에 %q가 없다", w)
		}
	}
	if strings.Contains(page, "내 주소 주소") || strings.Contains(page, "내 주소 금액") || strings.Contains(page, "내 주소 경로") {
		t.Fatal("own 출력 라벨이 «내 주소 …»로 나온다")
	}
}

func TestSplitMergeSecretAndRoutes(t *testing.T) {
	e := newSendEnv(t)
	u := e.utxo(t, e.native, 1, 0, 100000000, 10)
	f := e.splitForm(e.native, []string{u}, "1000000", "2", "2")
	// BIP39 니모닉이 아닌 12낱말(AT-ACCT-04와 같은 값)로 비밀값 검사에 걸리게 한다(저장소에 니모닉을 쓰지 않는다).
	words := "alpha bravo charlie delta echo foxtrot golf hotel india juliet kilo lima"
	f.Set("unit_sats", words)
	for _, path := range []string{"/send/split", "/send/merge"} {
		code, _, body := e.postTo(path, f)
		if code != 400 {
			t.Fatalf("%s 비밀값 %d", path, code)
		}
		wantErrDiv(t, path+" 비밀값", body, "니모닉이나 개인 키로 보이는 값은 받지 않는다")
		if strings.Contains(body, "alpha bravo") || strings.Contains(e.logs.String(), "alpha bravo") {
			t.Fatalf("%s: 비밀값이 응답이나 로그에 남았다", path)
		}
	}
	if e.draftCount(t) != 0 {
		t.Fatal("초안이 생겼다")
	}
	for _, p := range []string{"/send/split?account=1", "/send/merge?account=1"} {
		r := e.do(req{method: "GET", path: p})
		wantLocation(t, p+" 로그인 없이", r, 303, "/login")
	}
	for _, p := range []string{"/send/split", "/send/merge"} {
		r := e.do(req{method: "POST", path: p, token: e.tok, form: f, header: map[string]string{"Sec-Fetch-Site": "cross-site"}})
		wantStatus(t, p+" 교차 출처", r, 403)
	}
	if e.draftCount(t) != 0 {
		t.Fatal("초안이 생겼다")
	}
}

func TestUTXOListButtonsReachSplitMerge(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	_, body := e.getp("/accounts/" + strconv.FormatInt(e.native, 10) + "/utxos")
	for _, w := range []string{`method="get"`, `name="account"`, `name="utxo"`, `formaction="/send/split"`, `formaction="/send/merge"`} {
		if !strings.Contains(body, w) {
			t.Fatalf("UTXO 목록에 %q가 없다", w)
		}
	}
	u := tx64(1) + ":0"
	r, b2 := e.getp("/send/split?account=" + strconv.FormatInt(e.native, 10) + "&utxo=" + u)
	wantStatus(t, "단추가 가는 곳", r, 200)
	if !strings.Contains(b2, u) {
		t.Fatal("고른 UTXO가 보이지 않는다")
	}
}

func TestMergeTooManyMessage(t *testing.T) {
	e := newSendEnv(t)
	var us []string
	for i := 0; i < 201; i++ {
		us = append(us, tx64(1000+i)+":0")
	}
	code, _, body := e.postTo("/send/merge", e.mergeForm(e.native, us, "2"))
	if code != 400 {
		t.Fatalf("%d", code)
	}
	wantErrDiv(t, "201개", body, "합치기는 UTXO를 200개까지 고른다")
	if strings.Contains(body, "먼저 UTXO 합치기로") {
		t.Fatal("send 문구가 나왔다")
	}
}

// 나누기와 합치기도 잠금을 잡은 요청이 있으면 RPC 기한 안에 503과 «다른 초안을 만드는 중이다…»로 끝난다(PRD 5.2절, 6.7.4절 1단계).
func TestSplitMergeLockWaitHonorsDeadline(t *testing.T) {
	e := newSendEnv(t)
	a := e.utxo(t, e.native, 1, 0, 100000000, 10)
	b := e.utxo(t, e.native, 2, 0, 2000000, 10)
	c := e.utxo(t, e.native, 3, 0, 3000000, 10)
	e.s.rpcCheck = 300 * time.Millisecond
	e.s.sendSem <- struct{}{}
	for name, tc := range map[string]struct {
		path string
		form url.Values
	}{
		"나누기": {"/send/split", e.splitForm(e.native, []string{a}, "1000000", "5", "2")},
		"합치기": {"/send/merge", e.mergeForm(e.native, []string{b, c}, "2")},
	} {
		start := time.Now()
		code, _, body := e.postTo(tc.path, tc.form)
		if code != 503 || !strings.Contains(body, "다른 초안을 만드는 중이다. 잠시 뒤 다시 시도한다") || strings.Contains(body, "연결 실패") {
			t.Fatalf("%s: %d %s", name, code, body)
		}
		if time.Since(start) > 5*time.Second {
			t.Fatalf("%s: 기한이 듣지 않았다", name)
		}
		if e.draftCount(t) != 0 {
			t.Fatalf("%s: 초안이 생겼다", name)
		}
	}
	<-e.s.sendSem
	e.s.rpcCheck = 10 * time.Second
	mustSplit(t, e, e.splitForm(e.native, []string{a}, "1000000", "5", "2"))
}

// 합치기와 나누기 화면의 조사(PRD 5.4절 UTXO 목록 화면)와 초안 목록의 상태 글자(PRD 5.4절 초안의 종류와 상태 글자).
func TestSplitMergeJosaAndDraftListStatusText(t *testing.T) {
	e := newSendEnv(t)
	acct := strconv.FormatInt(e.native, 10)
	_, body := e.getp("/send/merge?account=" + acct)
	if !strings.Contains(body, "둘 이상을 골라 다시 연다") || strings.Contains(body, "이상를") {
		t.Fatalf("합치기 조사: %s", body)
	}
	_, body = e.getp("/send/split?account=" + acct)
	if !strings.Contains(body, "하나를 골라 다시 연다") {
		t.Fatalf("나누기 조사: %s", body)
	}
	id, _ := e.newDraft(t)
	for _, c := range []struct{ status, text string }{{"draft", "서명 전"}, {"signed", "서명함"}, {"broadcast", "전파함"}} {
		e.setDraft(t, id, "status = ?", c.status)
		_, list := e.getp("/send?account=" + acct)
		want := `data-draft-status="` + c.status + `"><td>` + strconv.FormatInt(id, 10) + `</td><td>전송</td><td>` + c.text + `</td>`
		if !strings.Contains(list, want) {
			t.Fatalf("%s 목록 행: %s", c.status, list)
		}
	}
}

// 받는 출력이 없는 초안(나누기, 합치기)은 «출력 주소와 금액», 전송 초안은 «받는 주소와 금액»을 쓴다(PRD 6.7.8절 6단계, 6.7.9절).
func TestDraftSignedNoteWording(t *testing.T) {
	e := newSendEnv(t)
	a := e.utxo(t, e.native, 21, 0, 1000000, 10)
	b := e.utxo(t, e.native, 22, 0, 2000000, 10)
	_, loc, body := e.postTo("/send/merge", e.mergeForm(e.native, []string{a, b}, "2"))
	if draftLocRe.FindStringSubmatch(loc) == nil {
		t.Fatalf("합치기 %s", body)
	}
	c := e.utxo(t, e.native, 23, 0, 100000000, 10)
	_, loc2, body := e.postTo("/send/split", e.splitForm(e.native, []string{c}, "1000000", "2", "2"))
	if draftLocRe.FindStringSubmatch(loc2) == nil {
		t.Fatalf("나누기 %s", body)
	}
	sendID, _ := e.newDraft(t)
	for _, loc := range []string{loc, loc2} {
		id, _ := strconv.ParseInt(draftLocRe.FindStringSubmatch(loc)[1], 10, 64)
		e.setDraft(t, id, "status = 'signed'")
		_, page := e.getp(loc)
		if !strings.Contains(page, "검증을 마쳤다. 전파하기 전에 출력 주소와 금액을 다시 확인한다") ||
			!strings.Contains(page, "되돌릴 수 없다. 출력 주소와 금액을 다시 확인했는가?") || strings.Contains(page, "받는 주소와 금액") {
			t.Fatalf("나누기/합치기 문구: %s", page)
		}
	}
	e.setDraft(t, sendID, "status = 'signed'")
	_, page := e.getp(draftPath(sendID, ""))
	if !strings.Contains(page, "검증을 마쳤다. 전파하기 전에 받는 주소와 금액을 다시 확인한다") ||
		!strings.Contains(page, "되돌릴 수 없다. 받는 주소와 금액을 다시 확인했는가?") || strings.Contains(page, "출력 주소와 금액을 다시") {
		t.Fatalf("전송 문구: %s", page)
	}
}
