package web

import (
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"testing"

	appweb "watchdog-wallet/web"
)

// 좁은 화면(PRD 5.1절): 모든 <table>은 table-scroll 상자 바로 안에 있고,
// 템플릿에는 인라인 스타일(style= 속성, <style> 요소)이 없다.
func TestTablesInScrollBoxAndNoInlineStyle(t *testing.T) {
	e := newUTXOEnv(t, 2)
	e.add(t, "p1", 0, 1000, "r1", 50)
	e.add(t, "p2", 0, 2000, "r1", 51)
	e.addTx(t, "t1", 60, 5000, 0, 5000, 100)
	e.addTx(t, "t2", 0, 0, 3000, -3000, nil)
	pages := map[string]string{
		"대시보드":      "/",
		"계정 요약":     "/accounts/" + strconv.FormatInt(e.id, 10),
		"주소 목록":     e.list("0", ""),
		"UTXO 목록":   e.listPath(""),
		"UTXO 점검":   e.checkPath("?kind=reused"),
		"UTXO 점검 2": e.checkPath("?kind=below-1000000"),
		"거래 목록":     e.txPath(""),
		"/sync":     "/sync",
		"/node":     "/node",
	}
	tableRe := regexp.MustCompile(`<table[\s>]`)
	boxRe := regexp.MustCompile(`<div class="table-scroll">\s*<table[\s>]`)
	for name, path := range pages {
		r, body := e.getPath(path)
		if r.StatusCode != 200 {
			t.Errorf("%s: 상태 %d", name, r.StatusCode)
			continue
		}
		n, boxed := len(tableRe.FindAllString(body, -1)), len(boxRe.FindAllString(body, -1))
		if n != boxed {
			t.Errorf("%s: 표 %d개 가운데 스크롤 상자 안은 %d개", name, n, boxed)
		}
		if name != "/node" && n == 0 {
			t.Errorf("%s: 표가 없다", name)
		}
		if strings.Contains(body, " style=") || strings.Contains(body, "<style") {
			t.Errorf("%s: 인라인 스타일이 있다", name)
		}
	}
	err := fs.WalkDir(appweb.FS, "templates", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(appweb.FS, p)
		if err != nil {
			return err
		}
		s := string(b)
		if n, boxed := len(tableRe.FindAllString(s, -1)), len(boxRe.FindAllString(s, -1)); n != boxed {
			t.Errorf("%s: 표 %d개 가운데 스크롤 상자 안은 %d개", p, n, boxed)
		}
		if regexp.MustCompile(`(?i)\sstyle\s*=`).MatchString(s) || strings.Contains(strings.ToLower(s), "<style") {
			t.Errorf("%s: 인라인 스타일", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
