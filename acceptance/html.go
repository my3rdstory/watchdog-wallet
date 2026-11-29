package main

// startTagsWithAttr는 문서 순서대로 시작 태그를 훑어 속성 attr(소문자)이 있는 시작 태그의 속성 맵을 돌려준다.
// 값이 빈 속성(data-sync-running="")도 있는 것으로 센다. 규칙은 at_base.go의 anyTagRe, tagAttrs를 그대로 쓴다.
func startTagsWithAttr(doc, attr string) []map[string]string {
	var out []map[string]string
	for _, t := range anyTagRe.FindAllString(doc, -1) {
		m := tagAttrs(t)
		if _, ok := m[attr]; ok {
			out = append(out, m)
		}
	}
	return out
}
