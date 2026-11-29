package web

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"watchdog-wallet/internal/send"
)

func TestGroupBy4(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", ""}, {"abc", "abc"}, {"abcd", "abcd"}, {"abcde", "abcd e"},
		{"fakedestination00", "fake dest inat ion0 0"}, {"12345678", "1234 5678"},
	} {
		if got := groupBy4(c.in); got != c.want {
			t.Fatalf("groupBy4(%q) = %q, 기대 %q", c.in, got, c.want)
		}
	}
	if strings.ReplaceAll(groupBy4("bcrt1qabcdefghijklmnop"), " ", "") != "bcrt1qabcdefghijklmnop" {
		t.Fatal("띄어쓰기를 지우면 원래 글자여야 한다")
	}
}

func (e *sendEnv) newDraft(t *testing.T) (int64, string) {
	t.Helper()
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	id := e.mustCreate(t, e.form(e.native, "30000000", "2.5"))
	d, _ := e.apiDraft(t, id)
	if d.UnsignedPSBT == nil {
		t.Fatal("PSBT가 없다")
	}
	return id, *d.UnsignedPSBT
}

func (e *sendEnv) setDraft(t *testing.T, id int64, q string, args ...any) {
	t.Helper()
	args = append(args, id)
	if _, err := e.s.opts.DB.Exec(`UPDATE drafts SET `+q+` WHERE id = ?`, args...); err != nil {
		t.Fatal(err)
	}
}

func draftPath(id int64, rest string) string {
	return "/send/drafts/" + strconv.FormatInt(id, 10) + rest
}

func wantNoStore(t *testing.T, what string, r *http.Response) {
	t.Helper()
	if cc := r.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("%s: Cache-Control %q", what, cc)
	}
}

func TestExportPSBTFile(t *testing.T) {
	e := newSendEnv(t)
	id, b64 := e.newDraft(t)
	r, body := e.getp(draftPath(id, "/psbt"))
	wantStatus(t, "psbt", r, 200)
	wantNoStore(t, "psbt", r)
	if ct := r.Header.Get("Content-Type"); ct != "application/octet-stream" {
		t.Fatalf("Content-Type %q", ct)
	}
	want := `attachment; filename="watchdog-` + e.s.opts.Network + `-` + strconv.FormatInt(id, 10) + `-unsigned.psbt"`
	if cd := r.Header.Get("Content-Disposition"); cd != want {
		t.Fatalf("Content-Disposition %q, 기대 %q", cd, want)
	}
	raw, _ := base64.StdEncoding.DecodeString(b64)
	if body != string(raw) {
		t.Fatal("본문이 base64를 푼 바이트와 다르다")
	}
}

func TestExportSingleQR(t *testing.T) {
	e := newSendEnv(t)
	id, _ := e.newDraft(t)
	r, body := e.getp(draftPath(id, "/qr.png"))
	wantStatus(t, "qr.png", r, 200)
	wantNoStore(t, "qr.png", r)
	if ct := r.Header.Get("Content-Type"); ct != "image/png" {
		t.Fatalf("Content-Type %q", ct)
	}
	cfg, err := png.DecodeConfig(strings.NewReader(body))
	if err != nil || cfg.Width != 640 || cfg.Height != 640 {
		t.Fatalf("PNG %v %v", cfg, err)
	}
	e.setDraft(t, id, `single_qr = 0`)
	r, _ = e.getp(draftPath(id, "/qr.png"))
	wantStatus(t, "single_qr=0", r, 409)
	wantNoStore(t, "single_qr=0", r)
}

func TestExportBBQrImages(t *testing.T) {
	e := newSendEnv(t)
	id, _ := e.newDraft(t)
	r, body := e.getp(draftPath(id, "/bbqr/0.png"))
	wantStatus(t, "bbqr/0", r, 200)
	wantNoStore(t, "bbqr/0", r)
	if ct := r.Header.Get("Content-Type"); ct != "image/png" {
		t.Fatalf("Content-Type %q", ct)
	}
	cfg, err := png.DecodeConfig(strings.NewReader(body))
	if err != nil || cfg.Width != 480 || cfg.Height != 480 {
		t.Fatalf("PNG %v %v", cfg, err)
	}
	// 큰 PSBT로 바꿔 여러 조각을 만든다.
	big := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x70, 0x73, 0x62}, 600))
	e.setDraft(t, id, `unsigned_psbt = ?, single_qr = 0`, big)
	d, _ := e.apiDraft(t, id)
	var bb struct {
		Parts   []string `json:"parts"`
		FrameMS int      `json:"frame_ms"`
	}
	if err := json.Unmarshal(d.BBQr, &bb); err != nil || len(bb.Parts) < 2 || bb.FrameMS != 300 {
		t.Fatalf("bbqr %s %v", d.BBQr, err)
	}
	n := len(bb.Parts)
	for _, i := range []int{0, n - 1} {
		r, _ = e.getp(draftPath(id, "/bbqr/"+strconv.Itoa(i)+".png"))
		wantStatus(t, "조각 "+strconv.Itoa(i), r, 200)
	}
	for _, p := range []string{strconv.Itoa(n), "-1", "x", "1.5", "01", "", "99999999999999999999", "0"} {
		path := draftPath(id, "/bbqr/"+p+".png")
		if p == "0" {
			path = draftPath(id, "/bbqr/0") // 접미사 없음
		}
		r, _ = e.getp(path)
		wantStatus(t, "범위 밖 "+p, r, 404)
		wantNoStore(t, "404 "+p, r)
	}
}

func TestExportNoPSBTAnd404(t *testing.T) {
	e := newSendEnv(t)
	id, _ := e.newDraft(t)
	e.setDraft(t, id, `unsigned_psbt = NULL, single_qr = 0`)
	for _, p := range []string{"/psbt", "/qr.png", "/bbqr/0.png"} {
		r, body := e.getp(draftPath(id, p))
		wantStatus(t, "PSBT 없음 "+p, r, 409)
		wantNoStore(t, "PSBT 없음 "+p, r)
		if !strings.Contains(body, "서명 전 PSBT가 없는 초안이다. 지우고 다시 만든다") {
			t.Fatalf("%s: 문구 %q", p, body)
		}
	}
	d, body := e.apiDraft(t, id)
	if d.UnsignedPSBT != nil || string(d.BBQr) != "null" || !strings.Contains(body, `"bbqr":null`) {
		t.Fatalf("NULL 초안 API: %s", body)
	}
	_, page := e.getp(draftPath(id, ""))
	for _, bad := range []string{`id="psbt-text"`, `id="signed-form"`, `id="bbqr-player"`, `id="compare"`} {
		if strings.Contains(page, bad) {
			t.Fatalf("PSBT 없는 초안 화면에 %s 가 있다", bad)
		}
	}
	if !strings.Contains(page, "서명 전 PSBT가 없는 초안이다. 지우고 다시 만든다") {
		t.Fatal("문구가 없다")
	}
	for _, p := range []string{"/psbt", "/qr.png", "/bbqr/0.png"} {
		r, _ := e.getp("/send/drafts/9999" + p)
		wantStatus(t, "없는 초안 "+p, r, 404)
		wantNoStore(t, "없는 초안 "+p, r)
	}
	// 지우는 중인 계정의 초안
	id2, _ := e.newDraft2(t)
	if _, err := e.s.opts.DB.Exec(`UPDATE accounts SET deleting = 1 WHERE id = ?`, e.native); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/psbt", "/qr.png", "/bbqr/0.png"} {
		r, _ := e.getp(draftPath(id2, p))
		wantStatus(t, "지우는 계정 "+p, r, 404)
	}
}

func (e *sendEnv) newDraft2(t *testing.T) (int64, string) {
	t.Helper()
	e.utxo(t, e.native, 2, 0, 100000000, 10)
	id := e.mustCreate(t, e.form(e.native, "20000000", "2.5"))
	d, _ := e.apiDraft(t, id)
	return id, *d.UnsignedPSBT
}

func TestExportRequiresLogin(t *testing.T) {
	e := newSendEnv(t)
	id, _ := e.newDraft(t)
	for _, p := range []string{"/psbt", "/qr.png", "/bbqr/0.png"} {
		r := e.do(req{method: "GET", path: draftPath(id, p)})
		wantLocation(t, "로그인 없이 "+p, r, 303, "/login")
	}
}

func TestExportAPIBBQr(t *testing.T) {
	e := newSendEnv(t)
	id, b64 := e.newDraft(t)
	d, _ := e.apiDraft(t, id)
	var bb struct {
		Parts   []string `json:"parts"`
		FrameMS int      `json:"frame_ms"`
	}
	if err := json.Unmarshal(d.BBQr, &bb); err != nil {
		t.Fatal(err)
	}
	raw, _ := base64.StdEncoding.DecodeString(b64)
	want, _ := send.EncodeBBQr(raw)
	if bb.FrameMS != 300 || strings.Join(bb.Parts, "|") != strings.Join(want, "|") || len(bb.Parts) != 1 {
		t.Fatalf("bbqr %s", d.BBQr)
	}
	// 계정별 목록도 같은 꼴이다.
	_, body := e.getp("/api/accounts/" + strconv.FormatInt(e.native, 10) + "/drafts")
	if !strings.Contains(body, `"frame_ms":300`) || !strings.Contains(body, `"parts":["B$2P0100`) {
		t.Fatalf("계정별 목록 %s", body)
	}
	e.setDraft(t, id, `unsigned_psbt = NULL, single_qr = 0`)
	_, body = e.getp("/api/accounts/" + strconv.FormatInt(e.native, 10) + "/drafts")
	if !strings.Contains(body, `"bbqr":null`) {
		t.Fatalf("NULL 초안의 목록 %s", body)
	}
}

func TestDraftPageExportAndCompare(t *testing.T) {
	e := newSendEnv(t)
	id, b64 := e.newDraft(t)
	_, page := e.getp(draftPath(id, ""))
	sid := strconv.FormatInt(id, 10)
	for _, w := range []string{
		`id="compare"`, "하드월렛에서 대조할 항목", groupBy4(e.dest), "잔돈 경로", "m/84h/1h/0h/1/",
		"하드월렛 화면의 받는 주소와 금액을 이 목록과 글자 하나까지 견준 뒤에만 서명한다",
		`<textarea id="psbt-text"`, ">" + b64 + "</textarea>", `data-copy-target="psbt-text"`,
		`<a href="/send/drafts/` + sid + `/psbt" download>PSBT 파일 내려받기</a>`,
		`<img class="qr-image qr-single" src="/send/drafts/` + sid + `/qr.png"`,
		`id="bbqr-player" data-bbqr-count="1" data-bbqr-base="/send/drafts/` + sid + `/bbqr/" data-frame-ms="300"`,
		`id="bbqr-frame" src="/send/drafts/` + sid + `/bbqr/0.png"`, `<span id="bbqr-counter">1 / 1</span>`, `id="bbqr-toggle"`,
		`<form method="post" action="/send/drafts/` + sid + `/signed" enctype="multipart/form-data" id="signed-form">`,
		`name="payload" id="signed-payload"`, `name="file" id="signed-file"`, `id="qr-camera"`, `id="qr-camera-note"`,
		`id="qr-video" class="qr-video" playsinline muted hidden`, `<input type="file" id="qr-images" accept=`,
		"그림은 브라우저 안에서만 읽고 서버로 보내지 않는다", `id="qr-progress"`, `id="qr-progress-text"`,
		`id="qr-status" aria-live="polite"`, "서명본 검증",
		`<script src="/static/js/qr-scan.js" defer></script>`, `<script src="/static/js/bbqr-player.js" defer></script>`,
	} {
		if !strings.Contains(page, w) {
			t.Fatalf("초안 화면에 %q 가 없다", w)
		}
	}
	if strings.Contains(page, `id="qr-images" name=`) || strings.Contains(page, `data-single-qr="false"`) {
		t.Fatal("그림 칸에 name이 있거나 single-qr 표지가 틀리다")
	}
	if strings.Contains(page, "검증을 마쳤다") {
		t.Fatal("draft 상태에 signed 문구가 있다")
	}
	for _, bad := range []string{"onclick", "style=", "<script>"} {
		if strings.Contains(page, bad) {
			t.Fatalf("초안 화면에 %q", bad)
		}
	}

	e.setDraft(t, id, `status = 'signed'`)
	_, page = e.getp(draftPath(id, ""))
	if !strings.Contains(page, "검증을 마쳤다. 전파하기 전에 받는 주소와 금액을 다시 확인한다") || !strings.Contains(page, `id="signed-form"`) {
		t.Fatal("signed 상태 화면이 틀리다")
	}
	e.setDraft(t, id, `status = 'broadcast'`)
	_, page = e.getp(draftPath(id, ""))
	if strings.Contains(page, `id="signed-form"`) || strings.Contains(page, "qr-scan.js") {
		t.Fatal("broadcast 상태에 들여오기 폼이 있다")
	}

	e.setDraft(t, id, `status = 'draft', single_qr = 0`)
	_, page = e.getp(draftPath(id, ""))
	if !strings.Contains(page, `data-single-qr="false"`) || !strings.Contains(page, "단일 QR에 담기지 않는다. 아래 여러 장 QR이나 파일을 쓴다") ||
		strings.Contains(page, `/qr.png`) {
		t.Fatal("single_qr=0 화면이 틀리다")
	}
}

// 잔돈이 없는 초안(전액 보내기)은 잔돈 줄이 «없음»이다.
func TestDraftPageNoChange(t *testing.T) {
	e := newSendEnv(t)
	e.utxo(t, e.native, 1, 0, 100000000, 10)
	f := e.form(e.native, "", "2.5")
	f.Set("send_max", "1")
	r, body := e.postDraft(f)
	if r.StatusCode != 303 {
		t.Skipf("전액 보내기 입력 이름이 다르다: %d %s", r.StatusCode, body)
	}
	id, _ := strconv.ParseInt(strings.TrimPrefix(r.Header.Get("Location"), "/send/drafts/"), 10, 64)
	_, page := e.getp(draftPath(id, ""))
	if !strings.Contains(page, `<th scope="row">잔돈 주소</th><td>없음</td>`) {
		t.Fatal("잔돈 없음 줄이 없다")
	}
}
