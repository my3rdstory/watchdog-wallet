// Package web는 화면 자원(템플릿과 정적 파일)을 바이너리에 넣는다.
package web

import "embed"

// FS는 templates와 static 폴더를 담는다.
//
//go:embed templates static
var FS embed.FS
