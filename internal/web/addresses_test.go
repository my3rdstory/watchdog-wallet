package web

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"watchdog-wallet/internal/account"
	"watchdog-wallet/internal/store"
)

// fakeAddrOf는 acctCore의 deriveaddresses가 돌려주는 주소다.
func fakeAddrOf(desc string, i int) string {
	sum := sha256.Sum256([]byte(desc))
	return fmt.Sprintf("fake%s%02d", hex.EncodeToString(sum[:4]), i)
}

type addrEnv struct {
	*acctEnv
	id   int64
	desc [2]string
}

// newAddrEnv는 계정 하나를 만들고 입금 주소 표를 0~keep번까지 채운다(keep_end_0도 맞춘다).
func newAddrEnv(t *testing.T, keep int) *addrEnv {
	t.Helper()
	e := newAcctEnv(t, true)
	id := syncAcct(t, e, 0)
	ae := &addrEnv{acctEnv: e, id: id}
	db := e.s.opts.DB
	if err := db.QueryRow(`SELECT desc_external, desc_internal FROM accounts WHERE id = ?`, id).Scan(&ae.desc[0], &ae.desc[1]); err != nil {
		t.Fatal(err)
	}
	for i := 10; i <= keep; i++ {
		if _, err := db.Exec(`INSERT INTO addresses (account_id, branch, idx, address, used, created_at) VALUES (?, 0, ?, ?, 0, 'x')`,
			id, i, fakeAddrOf(ae.desc[0], i)); err != nil {
			t.Fatal(err)
		}
	}
	if keep > 9 {
		if _, err := db.Exec(`UPDATE sync_state SET keep_end_0 = ? WHERE account_id = ?`, keep, id); err != nil {
			t.Fatal(err)
		}
	}
	return ae
}

func (e *addrEnv) getPath(p string) (*http.Response, string) {
	r := e.do(req{method: "GET", path: p, token: e.tok})
	return r, bodyOf(r)
}

func (e *addrEnv) list(branch, extra string) string {
	return "/accounts/" + strconv.FormatInt(e.id, 10) + "/addresses?branch=" + branch + extra
}

var (
	rowRe  = regexp.MustCompile(`<tr data-address="([^"]*)" data-index="(\d+)" data-used="(true|false)">`)
	nextRe = regexp.MustCompile(`<a href="([^"]*)" data-page-next>`)
)

func (e *addrEnv) searchPath(q string) string {
	v := url.Values{"q": {q}}
	return "/accounts/" + strconv.FormatInt(e.id, 10) + "/addresses/search?" + v.Encode()
}

func (e *addrEnv) extendPath() string {
	return "/accounts/" + strconv.FormatInt(e.id, 10) + "/addresses/extend"
}

func (e *addrEnv) extend(branch, index, address string) (*http.Response, string) {
	r := e.do(req{method: "POST", path: e.extendPath(), token: e.tok,
		form: url.Values{"branch": {branch}, "index": {index}, "address": {address}}})
	return r, bodyOf(r)
}

func (e *addrEnv) pending(t *testing.T) (p0, p1 *int) {
	t.Helper()
	if err := e.s.opts.DB.QueryRow(`SELECT pending_keep_0, pending_keep_1 FROM sync_state WHERE account_id = ?`, e.id).Scan(&p0, &p1); err != nil {
		t.Fatal(err)
	}
	return
}

func TestAddressListPaging(t *testing.T) {
	e := newAddrEnv(t, 24) // 0~24번, 25행: 10 + 10 + 5
	if _, err := e.s.opts.DB.Exec(`UPDATE addresses SET used = 1 WHERE account_id = ? AND branch = 0 AND idx IN (3, 12)`, e.id); err != nil {
		t.Fatal(err)
	}
	// branch 생략은 입금 주소다. 링크를 따라 모든 쪽을 모은다.
	p := "/accounts/" + strconv.FormatInt(e.id, 10) + "/addresses"
	var idx []int
	pages := 0
	for p != "" {
		r, body := e.getPath(p)
		wantStatus(t, p, r, 200)
		if r.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("Cache-Control %q", r.Header.Get("Cache-Control"))
		}
		rows := rowRe.FindAllStringSubmatch(body, -1)
		pages++
		last := pages == 3
		if (pages < 3 && len(rows) != 10) || (last && len(rows) != 5) {
			t.Fatalf("%d쪽 행 %d", pages, len(rows))
		}
		for _, m := range rows {
			n, _ := strconv.Atoi(m[2])
			idx = append(idx, n)
			if m[1] != fakeAddrOf(e.desc[0], n) {
				t.Fatalf("주소 %q", m[1])
			}
			if want := strconv.FormatBool(n == 3 || n == 12); m[3] != want {
				t.Fatalf("#%d data-used %s", n, m[3])
			}
		}
		nx := nextRe.FindStringSubmatch(body)
		if last == (nx != nil) {
			t.Fatalf("%d쪽 data-page-next 있음=%v", pages, nx != nil)
		}
		p = ""
		if nx != nil {
			p = html.UnescapeString(nx[1])
		}
		if pages > 5 {
			t.Fatal("쪽이 끝나지 않는다")
		}
	}
	for i, n := range idx {
		if n != i {
			t.Fatalf("번호 순서 %v", idx)
		}
	}
	// 다음 쪽 링크는 page만 바꾸고 branch를 그대로 둔다.
	_, body := e.getPath(e.list("0", ""))
	if m := nextRe.FindStringSubmatch(body); m == nil || html.UnescapeString(m[1]) != e.list("0", "&page=2") {
		t.Fatalf("링크 %v", m)
	}
}

func TestAddressListPageBoundaries(t *testing.T) {
	// 정확히 10개: 다음 쪽 없음. 11개: 있음.
	e := newAddrEnv(t, 9)
	_, body := e.getPath(e.list("0", ""))
	if len(rowRe.FindAllString(body, -1)) != 10 || nextRe.MatchString(body) {
		t.Fatal("10개 경계")
	}
	e11 := newAddrEnv(t, 10)
	_, body = e11.getPath(e11.list("0", "&page=1"))
	if len(rowRe.FindAllString(body, -1)) != 10 || !nextRe.MatchString(body) {
		t.Fatal("11개 경계 1쪽")
	}
	_, body = e11.getPath(e11.list("0", "&page=2"))
	if len(rowRe.FindAllString(body, -1)) != 1 || nextRe.MatchString(body) {
		t.Fatal("11개 경계 2쪽")
	}
	// 마지막 쪽보다 큰 번호는 행 없이 200
	for _, pg := range []string{"3", "999999999999999999999999"} {
		r, body := e11.getPath(e11.list("0", "&page="+pg))
		wantStatus(t, "page="+pg, r, 200)
		if rowRe.MatchString(body) || nextRe.MatchString(body) {
			t.Fatalf("page=%s에 행이나 다음 쪽 링크가 있다", pg)
		}
	}
	// 1 이상의 정수가 아니면 400
	for _, pg := range []string{"0", "-1", "abc", "1.5", "", "+1", " 1", "zzqx9"} {
		r, body := e11.getPath(e11.list("0", "&page="+url.QueryEscape(pg)))
		wantStatus(t, "page="+pg, r, 400)
		wantErrDiv(t, "page="+pg, body, msgPageBad)
		if rowRe.MatchString(body) || nextRe.MatchString(body) || !strings.Contains(body, `name="q"`) {
			t.Fatalf("page=%q: 행이나 다음 쪽 링크가 있거나 검색 폼이 없다", pg)
		}
		if pg == "zzqx9" && strings.Contains(body, pg) {
			t.Fatal("400 본문이 page 값을 되풀이한다")
		}
	}
	// 32비트 int에서도 넘치지 않는 큰 page: 1쪽 행이 나오지 않고 행 없는 200
	for _, pg := range []string{"214748364", "214748365", "2147483647", "2147483648"} {
		r, body := e11.getPath(e11.list("0", "&page="+pg))
		wantStatus(t, "page="+pg, r, 200)
		if rowRe.MatchString(body) || nextRe.MatchString(body) {
			t.Fatalf("page=%s에 행이 있다", pg)
		}
	}
}

func TestAddressListBranch(t *testing.T) {
	e := newAddrEnv(t, 12)
	_, body := e.getPath(e.list("1", ""))
	rows := rowRe.FindAllStringSubmatch(body, -1)
	if len(rows) != 10 || rows[0][1] != fakeAddrOf(e.desc[1], 0) || nextRe.MatchString(body) {
		t.Fatalf("잔돈 주소 %d행", len(rows))
	}
	for _, b := range []string{"2", "-1", "", "x", "00", "zzqx9"} {
		r, body := e.getPath(e.list(url.QueryEscape(b), ""))
		wantStatus(t, "branch="+b, r, 400)
		wantErrDiv(t, "branch="+b, body, msgBranchBad)
		if rowRe.MatchString(body) || (b == "zzqx9" && strings.Contains(body, b)) {
			t.Fatalf("branch=%q: 행이 있거나 값을 되풀이한다", b)
		}
	}
	// 입금과 잔돈을 오가는 링크
	for _, want := range []string{`href="/accounts/1/addresses?branch=0"`, `href="/accounts/1/addresses?branch=1"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("링크 %s가 없다", want)
		}
	}
}

func TestAddressRoutes404(t *testing.T) {
	e := newAddrEnv(t, 9)
	other := "/accounts/9999/addresses"
	for _, p := range []string{other + "?branch=0", other + "/search?q=x"} {
		r, _ := e.getPath(p)
		wantStatus(t, p, r, 404)
	}
	rr := e.do(req{method: "POST", path: other + "/extend", token: e.tok, form: url.Values{"branch": {"0"}}})
	wantStatus(t, "없는 계정 extend", rr, 404)
	if err := store.MarkDeleting(t.Context(), e.s.opts.DB, e.id); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{e.list("0", ""), e.searchPath("x")} {
		r, _ := e.getPath(p)
		wantStatus(t, "지우는 중 "+p, r, 404)
	}
	r, _ := e.extend("0", "10", "x")
	wantStatus(t, "지우는 중 extend", r, 404)
	// 로그인 없이는 303 /login
	rr = e.do(req{method: "GET", path: e.list("0", "")})
	wantLocation(t, "세션 없음", rr, 303, "/login")
}

func TestAccountPageLinksToAddresses(t *testing.T) {
	e := newAddrEnv(t, 9)
	_, body := e.getPath("/accounts/" + strconv.FormatInt(e.id, 10))
	for _, b := range []string{"0", "1"} {
		if !strings.Contains(body, `href="`+e.list(b, "")+`"`) {
			t.Fatalf("계정 요약에 branch=%s 링크가 없다", b)
		}
	}
}

func TestAddressSearchInTable(t *testing.T) {
	e := newAddrEnv(t, 9)
	db := e.s.opts.DB
	a := fakeAddrOf(e.desc[0], 4)
	if _, err := db.Exec(`UPDATE addresses SET used = 1 WHERE account_id = ? AND address = ?`, e.id, a); err != nil {
		t.Fatal(err)
	}
	ins := func(txid string, vout, sats int) {
		if _, err := db.Exec(`INSERT INTO utxos (account_id, txid, vout, value_sats, address, branch, idx, block_height) VALUES (?, ?, ?, ?, ?, 0, 4, 5)`,
			e.id, txid, vout, sats, a); err != nil {
			t.Fatal(err)
		}
	}
	ins("aa", 0, 1000)
	ins("bb", 0, 2500)
	ins("cc", 1, 700) // 쓴 출력은 뺀다
	if _, err := db.Exec(`INSERT INTO spends (account_id, prev_txid, prev_vout, spend_txid, spend_vin, value_sats, address, block_height) VALUES (?, 'cc', 1, 'dd', 0, 700, ?, 6)`, e.id, a); err != nil {
		t.Fatal(err)
	}
	before := e.core.calls["deriveaddresses"]
	r, body := e.getPath(e.searchPath("  " + a + " "))
	wantStatus(t, "표에 있음", r, 200)
	if !strings.Contains(body, `data-search-result="true" data-branch="0" data-index="4"`) ||
		!strings.Contains(body, "입금 주소 #4") || !strings.Contains(body, "썼다") ||
		!strings.Contains(body, "아직 쓰지 않은 출력 2개, 합 3,500 sats") {
		t.Fatalf("결과 %s", body)
	}
	if strings.Contains(body, "범위를 넓혀 동기화") || e.core.calls["deriveaddresses"] != before {
		t.Fatal("표에 있는데 파생했거나 넓히기 단추가 있다")
	}
	// 잔돈 주소
	r, body = e.getPath(e.searchPath(fakeAddrOf(e.desc[1], 2)))
	wantStatus(t, "잔돈", r, 200)
	if !strings.Contains(body, `data-branch="1" data-index="2"`) || !strings.Contains(body, "잔돈 주소 #2") {
		t.Fatalf("잔돈 결과 %s", body)
	}
	// 검색은 상태를 바꾸지 않는다.
	if st := e.s.sync.Status(); len(st.Queue) != 0 {
		t.Fatalf("검색이 동기화를 요청했다 %+v", st.Queue)
	}
	if p0, p1 := e.pending(t); p0 != nil || p1 != nil {
		t.Fatal("검색이 pending_keep을 바꿨다")
	}
}

func TestAddressSearchOutOfKeep(t *testing.T) {
	e := newAddrEnv(t, 9)
	a := fakeAddrOf(e.desc[0], 2500)
	r, body := e.getPath(e.searchPath(a))
	wantStatus(t, "보관 범위 밖", r, 200)
	if !strings.Contains(body, `data-search-result="true" data-branch="0" data-index="2500"`) ||
		!strings.Contains(body, "입금 주소 #2500. 보관 범위 밖이라 아직 거래를 모으지 않았다.") ||
		!strings.Contains(body, "범위를 넓혀 동기화") ||
		!strings.Contains(body, `action="`+e.extendPath()+`"`) ||
		!strings.Contains(body, `name="branch" value="0"`) || !strings.Contains(body, `name="index" value="2500"`) ||
		!strings.Contains(body, `name="address" value="`+a+`"`) {
		t.Fatalf("결과 %s", body)
	}
	// 잔돈 주소는 «잔돈 주소 #N».
	_, body = e.getPath(e.searchPath(fakeAddrOf(e.desc[1], 30)))
	if !strings.Contains(body, "잔돈 주소 #30. 보관 범위 밖") || !strings.Contains(body, `data-branch="1" data-index="30"`) {
		t.Fatalf("잔돈 결과 %s", body)
	}
	// 범위의 끝(keep_end + 20000)은 찾고, 그 다음 번호는 못 찾는다.
	_, body = e.getPath(e.searchPath(fakeAddrOf(e.desc[0], 9+20000)))
	if !strings.Contains(body, `data-index="20009"`) {
		t.Fatalf("끝 번호 %s", body)
	}
	_, body = e.getPath(e.searchPath(fakeAddrOf(e.desc[0], 9+20001)))
	if !strings.Contains(body, `data-not-mine="true"`) {
		t.Fatal("범위 밖 번호를 찾았다")
	}
}

func TestAddressSearchNotMine(t *testing.T) {
	e := newAddrEnv(t, 9)
	before := e.core.calls["deriveaddresses"]
	r, body := e.getPath(e.searchPath("fakeffffffff00"))
	wantStatus(t, "없음", r, 200)
	if !strings.Contains(body, `data-search-result="true" data-not-mine="true"`) ||
		!strings.Contains(body, "이 계정의 주소가 아니다(입금 주소와 잔돈 주소를 각각 #20009번까지 찾아봤다)") {
		t.Fatalf("결과 %s", body)
	}
	// 주소 체인마다 20000개를 1,000개씩.
	if n := e.core.calls["deriveaddresses"] - before; n != 40 {
		t.Fatalf("deriveaddresses %d번, 40번을 기대함", n)
	}
	if st := e.s.sync.Status(); len(st.Queue) != 0 {
		t.Fatal("검색이 동기화를 요청했다")
	}
}

func TestAddressSearchRejects(t *testing.T) {
	e := newAddrEnv(t, 9)
	secretKey := extKey(verTprvHex, 3, hard)
	long := "fake" + strings.Repeat("a", 97) // 101자
	cases := []struct{ name, q, msg string }{
		{"비밀값", secretKey, account.SecretMessage},
		{"괄호 속 비밀값", "wpkh(" + secretKey + ")", account.SecretMessage},
		{"100자 초과", long, msgNotMyNetwork},
		{"isvalid 거짓", "notanaddress", msgNotMyNetwork},
		{"빈 값", "   ", msgNotMyNetwork},
	}
	for _, c := range cases {
		before := e.core.calls["validateaddress"]
		r, body := e.getPath(e.searchPath(c.q))
		wantStatus(t, c.name, r, 400)
		wantErrDiv(t, c.name, body, html.EscapeString(c.msg))
		if q := strings.TrimSpace(c.q); q != "" && strings.Contains(body, q) {
			t.Fatalf("%s: 본문이 검색어를 되풀이한다", c.name)
		}
		if strings.Contains(body, `data-search-result`) || strings.Contains(body, `value="notanaddress`) {
			t.Fatalf("%s: 결과 요소가 있다", c.name)
		}
		// 비밀값과 100자 초과는 노드에 묻지 않는다.
		if c.name != "isvalid 거짓" && e.core.calls["validateaddress"] != before {
			t.Fatalf("%s: validateaddress를 불렀다", c.name)
		}
	}
	if strings.Contains(e.logs.String(), secretKey) || strings.Contains(e.logs.String(), "notanaddress") {
		t.Fatal("로그에 검색어가 있다")
	}
}

func TestAddressSearchNodeFailure(t *testing.T) {
	e := newAddrEnv(t, 9)
	e.core.mu2.Lock()
	e.core.fail, e.core.failCode = "validateaddress", -5
	e.core.mu2.Unlock()
	q := "fakeffffffff00"
	r, body := e.getPath(e.searchPath(q))
	wantStatus(t, "validateaddress 실패", r, 502)
	wantErrDiv(t, "502", body, "validateaddress: RPC 오류(코드 -5)")
	if strings.Contains(body, q) || strings.Contains(body, "fake core failure") {
		t.Fatal("502 본문이 검색어나 코어 문구를 싣는다")
	}
	if strings.Contains(e.logs.String(), q) || strings.Contains(e.logs.String(), "fake core failure") {
		t.Fatal("로그에 검색어나 코어 문구가 있다")
	}
}

func TestAddressExtendOK(t *testing.T) {
	e := newAddrEnv(t, 9)
	var seenAtRequest *int
	var queuedAtSave int
	e.s.afterPendingSaved = func() {
		seenAtRequest, _ = e.pending(t)
		queuedAtSave = len(e.s.sync.Status().Queue)
	}
	a := fakeAddrOf(e.desc[0], 2500)
	r, _ := e.extend("0", "2500", a)
	wantLocation(t, "extend", r, 303, "/accounts/"+strconv.FormatInt(e.id, 10)+"/addresses?branch=0")
	// 저장이 요청보다 먼저다: 저장 직후 아직 대기 줄이 비어 있다.
	if seenAtRequest == nil || *seenAtRequest != 2500 || queuedAtSave != 0 {
		t.Fatalf("저장 직후 pending=%v 대기 %d", seenAtRequest, queuedAtSave)
	}
	st := e.s.sync.Status()
	if len(st.Queue) != 1 || st.Queue[0].AccountID != e.id || st.Queue[0].Trigger != "search" {
		t.Fatalf("대기 줄 %+v", st.Queue)
	}
	// 더 작은 번호는 pending을 줄이지 않는다. 잔돈 주소 체인은 따로 저장하고 Location의 branch가 1이다.
	if r, _ := e.extend("0", "100", fakeAddrOf(e.desc[0], 100)); r.StatusCode != 303 {
		t.Fatalf("상태 %d", r.StatusCode)
	}
	r, _ = e.extend("1", "30", fakeAddrOf(e.desc[1], 30))
	wantLocation(t, "잔돈 extend", r, 303, "/accounts/"+strconv.FormatInt(e.id, 10)+"/addresses?branch=1")
	p0, p1 := e.pending(t)
	if p0 == nil || *p0 != 2500 || p1 == nil || *p1 != 30 {
		t.Fatalf("pending %v %v", p0, p1)
	}
	// 경계: keep_end + 1과 keep_end + 20000
	for _, n := range []int{10, 20009} {
		if r, _ := e.extend("0", strconv.Itoa(n), fakeAddrOf(e.desc[0], n)); r.StatusCode != 303 {
			t.Fatalf("#%d 상태 %d", n, r.StatusCode)
		}
	}
}

func TestAddressExtendRejects(t *testing.T) {
	e := newAddrEnv(t, 9)
	good := fakeAddrOf(e.desc[0], 2500)
	cases := []struct{ name, branch, index, address, msg string }{
		{"주소 체인 2", "2", "2500", good, msgBranchBad},
		{"주소 체인 없음", "", "2500", good, msgBranchBad},
		{"보관 범위 안", "0", "9", fakeAddrOf(e.desc[0], 9), msgExtendIndex},
		{"범위 위", "0", "20010", fakeAddrOf(e.desc[0], 20010), msgExtendIndex},
		{"정수 아님", "0", "abc", good, msgExtendIndex},
		{"소수", "0", "2500.0", good, msgExtendIndex},
		{"음수", "0", "-5", good, msgExtendIndex},
		{"공백", "0", " 2500", good, msgExtendIndex},
		{"주소 불일치", "0", "2500", fakeAddrOf(e.desc[0], 2501), msgExtendAddr},
		{"다른 주소 체인의 주소", "1", "2500", good, msgExtendAddr},
		{"주소 없음", "0", "2500", "", msgExtendAddr},
	}
	for _, c := range cases {
		r, body := e.extend(c.branch, c.index, c.address)
		wantStatus(t, c.name, r, 400)
		wantErrDiv(t, c.name, body, c.msg)
		if c.address != "" && strings.Contains(body, c.address) {
			t.Fatalf("%s: 본문이 주소를 되풀이한다", c.name)
		}
	}
	// 비밀값
	r, body := e.extend("0", "2500", extKey(verTprvHex, 3, hard))
	wantStatus(t, "비밀값", r, 400)
	wantErrDiv(t, "비밀값", body, html.EscapeString(account.SecretMessage))
	if p0, p1 := e.pending(t); p0 != nil || p1 != nil {
		t.Fatal("거부했는데 pending_keep을 저장했다")
	}
	if st := e.s.sync.Status(); len(st.Queue) != 0 {
		t.Fatal("거부했는데 동기화를 요청했다")
	}
}

func TestAddressExtendCrossOriginAndLarge(t *testing.T) {
	e := newAddrEnv(t, 9)
	r := e.do(req{method: "POST", path: e.extendPath(), token: e.tok, header: map[string]string{"Sec-Fetch-Site": "cross-site"},
		form: url.Values{"branch": {"0"}, "index": {"2500"}, "address": {fakeAddrOf(e.desc[0], 2500)}}})
	wantStatus(t, "교차 출처", r, 403)
	r = e.do(req{method: "POST", path: e.extendPath(), token: e.tok, body: "address=" + strings.Repeat("a", 2<<20),
		header: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}})
	wantStatus(t, "큰 본문", r, 413)
	if p0, _ := e.pending(t); p0 != nil {
		t.Fatal("거부했는데 저장했다")
	}
}

func (e *addrEnv) setCore(fail string, code int) {
	e.core.mu2.Lock()
	e.core.fail, e.core.failCode = fail, code
	e.core.mu2.Unlock()
}

func TestAddressSearchDeriveFailure(t *testing.T) {
	e := newAddrEnv(t, 9)
	e.setCore("deriveaddresses", -5)
	q := "fakeffffffff00"
	r, body := e.getPath(e.searchPath(q))
	wantStatus(t, "deriveaddresses 실패", r, 502)
	wantErrDiv(t, "502", body, "deriveaddresses: RPC 오류 -5: fake core failure")
	if strings.Contains(body, q) {
		t.Fatal("502 본문이 검색어를 되풀이한다")
	}
	if strings.Contains(e.logs.String(), "fake core failure") || strings.Contains(e.logs.String(), q) {
		t.Fatal("로그에 코어 문구나 검색어가 있다")
	}
}

func TestAddressExtendDeriveFailure(t *testing.T) {
	e := newAddrEnv(t, 9)
	good := fakeAddrOf(e.desc[0], 2500)
	e.setCore("deriveaddresses", -5)
	r, body := e.extend("0", "2500", good)
	wantStatus(t, "extend deriveaddresses 실패", r, 502)
	wantErrDiv(t, "502", body, "deriveaddresses: RPC 오류 -5")
	if strings.Contains(body, good) || strings.Contains(e.logs.String(), "fake core failure") {
		t.Fatal("본문에 주소가 있거나 로그에 코어 문구가 있다")
	}
	e.setCore("validateaddress", -5)
	r, body = e.extend("0", "2500", good)
	wantStatus(t, "extend validateaddress 실패", r, 502)
	wantErrDiv(t, "502", body, "validateaddress: RPC 오류(코드 -5)")
	if strings.Contains(body, "fake core failure") {
		t.Fatal("validateaddress 코어 문구를 실었다")
	}
	if p0, _ := e.pending(t); p0 != nil {
		t.Fatal("실패했는데 저장했다")
	}
}

func TestAddressNoRPCSettings(t *testing.T) {
	e := newAddrEnv(t, 9)
	if _, err := e.s.opts.DB.Exec(`DELETE FROM rpc_settings`); err != nil {
		t.Fatal(err)
	}
	r, body := e.getPath(e.searchPath("fakeffffffff00"))
	wantStatus(t, "검색", r, 400)
	wantErrDiv(t, "검색", body, msgNoRPC)
	r, body = e.extend("0", "2500", fakeAddrOf(e.desc[0], 2500))
	wantStatus(t, "extend", r, 400)
	wantErrDiv(t, "extend", body, msgNoRPC)
}

func TestAddressSearchKeepsKeepEnd(t *testing.T) {
	e := newAddrEnv(t, 9)
	e.getPath(e.searchPath(fakeAddrOf(e.desc[0], 2500)))
	e.getPath(e.searchPath("fakeffffffff00"))
	var k0, k1 int
	if err := e.s.opts.DB.QueryRow(`SELECT keep_end_0, keep_end_1 FROM sync_state WHERE account_id = ?`, e.id).Scan(&k0, &k1); err != nil {
		t.Fatal(err)
	}
	if k0 != 9 || k1 != 9 {
		t.Fatalf("keep_end %d %d", k0, k1)
	}
}

func TestAddressSearchSharedDeadline(t *testing.T) {
	e := newAddrEnv(t, 9)
	e.s.rpcCheck = 250 * time.Millisecond
	e.core.mu2.Lock()
	e.core.delay = 30 * time.Millisecond // 한 번은 기한 안이지만 40번은 아니다
	e.core.mu2.Unlock()
	start := time.Now()
	r, body := e.getPath(e.searchPath("fakeffffffff00"))
	wantStatus(t, "기한", r, 502)
	wantErrDiv(t, "기한", body, "deriveaddresses: 연결 실패")
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("기한을 넘겨 %v 걸렸다", d)
	}
}

func TestAddressUppercaseBech32(t *testing.T) {
	e := newAddrEnv(t, 9)
	// 표에 있는 주소
	up := strings.ToUpper(fakeAddrOf(e.desc[0], 4))
	r, body := e.getPath(e.searchPath(up))
	wantStatus(t, "대문자 표", r, 200)
	if !strings.Contains(body, `data-branch="0" data-index="4"`) {
		t.Fatalf("대문자 주소를 못 찾았다 %s", body)
	}
	// 범위 밖: hidden address는 코어가 정규화한 값이고, extend는 대문자 주소도 같게 본다.
	low := fakeAddrOf(e.desc[0], 2500)
	_, body = e.getPath(e.searchPath(strings.ToUpper(low)))
	if !strings.Contains(body, `data-index="2500"`) || !strings.Contains(body, `name="address" value="`+low+`"`) {
		t.Fatalf("대문자 범위 밖 %s", body)
	}
	r, _ = e.extend("0", "2500", strings.ToUpper(low))
	wantStatus(t, "대문자 extend", r, 303)
	if p0, _ := e.pending(t); p0 == nil || *p0 != 2500 {
		t.Fatal("저장하지 않았다")
	}
}
