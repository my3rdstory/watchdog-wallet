package web

import (
	"math"
	"net/http"
	"net/url"
	"strconv"
)

// msgPageBad는 page가 1 이상의 정수가 아닐 때 쓰는 문구다. 넣은 값을 되풀이하지 않는다.
// 쪽을 나누는 화면은 같은 화면을 행 없이 400으로 다시 그리고 이 문구를 #form-error에 넣는다(5.2절).
const msgPageBad = "page는 1 이상의 정수로 넣는다."

// maxPage는 page의 상한이다. (page-1)*pageSize가 32비트 int에서도 넘치지 않게 한다.
// 이보다 큰 번호는 어떤 목록의 마지막 쪽보다도 크므로 줄여도 결과(행 없는 200)가 같다.
const maxPage = math.MaxInt32/pageSize - 1

// pageSize는 쪽 나누기 화면의 한 쪽 행 수다(PRD 5.4절).
const pageSize = 10

// parsePage는 쪽 나누기 공통 규칙(PRD 5.4절)대로 page를 읽는다. 생략하면 1쪽이고,
// 1 이상의 십진 정수가 아니면(0, 음수, 글자, 소수, 빈 값, 부호 붙은 값) ok가 false다.
// int 범위를 넘는 큰 정수는 마지막 쪽보다 큰 번호로 보고 maxPage로 줄여 돌려준다.
func parsePage(q url.Values) (page int, ok bool) {
	if !q.Has("page") {
		return 1, true
	}
	v := q.Get("page")
	if v == "" {
		return 0, false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return maxPage, true // 숫자만 있는데 넘쳤다
	}
	if n < 1 {
		return 0, false
	}
	if n > maxPage {
		n = maxPage
	}
	return int(n), true
}

// pageOffset은 page쪽의 첫 행 위치(0부터)다.
func pageOffset(page int) int { return (page - 1) * pageSize }

// nextPageLink는 page쪽 다음에 쪽이 더 있으면(전체 total행) page만 1 늘리고 나머지 쿼리는 그대로 둔 링크를 돌려준다.
// 마지막 쪽, 마지막 쪽을 넘은 쪽, 행이 없는 화면에는 빈 문자열이다.
func nextPageLink(r *http.Request, page, total int) string {
	if int64(page)*pageSize >= int64(total) {
		return ""
	}
	q := r.URL.Query()
	q.Set("page", strconv.Itoa(page+1))
	return r.URL.EscapedPath() + "?" + q.Encode()
}
