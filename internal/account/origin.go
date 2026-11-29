package account

import (
	"fmt"
	"strconv"
	"strings"
)

// Origin은 키 출처다. 빈 필드는 아직 모르는 값이다.
type Origin struct {
	Fingerprint string   // 소문자 16진수 8자
	Path        string   // 정규형 "84h/1h/0h"
	Steps       []uint32 // 강화 단계는 n+2^31
}

const hardened = uint32(1) << 31

// NormalizeFingerprint는 앞뒤 공백을 빼고 소문자 16진수 8자로 만든다.
func NormalizeFingerprint(s string) (string, error) {
	t := strings.TrimSpace(s)
	if len(t) != 8 {
		return "", inputErr("마스터 지문은 16진수 8자다")
	}
	for i := 0; i < 8; i++ {
		c := t[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return "", inputErr("마스터 지문은 16진수 8자다")
		}
	}
	return strings.ToLower(t), nil
}

// NormalizePath는 파생 경로를 "84h/1h/0h" 꼴로 만든다.
func NormalizePath(s string) (string, []uint32, error) {
	bad := inputErr("파생 경로는 1~10단계이고 단계마다 0 이상 2^31 미만의 정수에 h를 붙일 수 있다. 예: 84h/1h/0h")
	t := s
	if t == "m" || t == "M" {
		return "", nil, bad
	}
	if strings.HasPrefix(t, "m/") || strings.HasPrefix(t, "M/") {
		t = t[2:]
	}
	parts := strings.Split(t, "/")
	if len(parts) < 1 || len(parts) > 10 {
		return "", nil, bad
	}
	out := make([]string, len(parts))
	steps := make([]uint32, len(parts))
	for i, p := range parts {
		h := false
		if n := len(p); n > 0 && (p[n-1] == 'h' || p[n-1] == 'H' || p[n-1] == '\'') {
			h = true
			p = p[:n-1]
		}
		if p == "" {
			return "", nil, bad
		}
		for j := 0; j < len(p); j++ {
			if p[j] < '0' || p[j] > '9' {
				return "", nil, bad
			}
		}
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil || n >= uint64(hardened) {
			return "", nil, bad
		}
		v := uint32(n)
		if h {
			out[i] = strconv.FormatUint(n, 10) + "h"
			v += hardened
		} else {
			out[i] = strconv.FormatUint(n, 10)
		}
		steps[i] = v
	}
	return strings.Join(out, "/"), steps, nil
}

// parseBracket은 "[지문/경로]" 꼴의 앞부분을 읽어 Origin과 "]" 뒤의 나머지를 돌려준다.
// s는 "["로 시작해야 한다.
func parseBracket(s string) (*Origin, string, error) {
	end := strings.IndexByte(s, ']')
	if end < 0 {
		return nil, "", inputErr("키 출처의 대괄호가 닫히지 않았다. [지문/경로] 꼴로 넣는다")
	}
	inner, rest := s[1:end], s[end+1:]
	fpPart, pathPart, hasPath := strings.Cut(inner, "/")
	fp, err := NormalizeFingerprint(fpPart)
	if err != nil {
		return nil, "", err
	}
	o := &Origin{Fingerprint: fp}
	if hasPath {
		o.Path, o.Steps, err = NormalizePath(pathPart)
		if err != nil {
			return nil, "", err
		}
	}
	return o, rest, nil
}

// SplitXpubField는 xpub 칸이 "["로 시작하면 키 출처와 키 문자열로 나눈다.
// 키 출처가 없으면 origin은 nil이다.
func SplitXpubField(field string) (origin *Origin, key string, err error) {
	t := strings.TrimSpace(field)
	if !strings.HasPrefix(t, "[") {
		return nil, t, nil
	}
	o, rest, err := parseBracket(t)
	if err != nil {
		return nil, "", err
	}
	return o, strings.TrimSpace(rest), nil
}

var errOriginMismatch = "xpub 칸의 키 출처와 마스터 지문, 파생 경로 칸의 값이 다르다"

// ResolveOrigin은 xpub 칸에서 읽은 키 출처(없으면 nil)와 fingerprint, path 칸을 합친다(PRD 6.4.1절).
func ResolveOrigin(fromXpub *Origin, fingerprintField, pathField string) (*Origin, error) {
	var fps, paths []string
	var stepSets [][]uint32
	add := func(o *Origin) {
		if o == nil {
			return
		}
		if o.Fingerprint != "" {
			fps = append(fps, o.Fingerprint)
		}
		if o.Path != "" {
			paths = append(paths, o.Path)
			stepSets = append(stepSets, o.Steps)
		}
	}
	add(fromXpub)
	if f := strings.TrimSpace(fingerprintField); f != "" {
		fp, err := NormalizeFingerprint(f)
		if err != nil {
			return nil, err
		}
		fps = append(fps, fp)
	}
	if p := strings.TrimSpace(pathField); p != "" {
		if strings.HasPrefix(p, "[") {
			o, rest, err := parseBracket(p)
			if err != nil {
				return nil, err
			}
			if rest != "" {
				return nil, inputErr("파생 경로 칸은 [지문/경로] 꼴 뒤에 다른 글자를 둘 수 없다")
			}
			add(o)
		} else {
			np, steps, err := NormalizePath(p)
			if err != nil {
				return nil, err
			}
			paths = append(paths, np)
			stepSets = append(stepSets, steps)
		}
	}
	for _, f := range fps {
		if f != fps[0] {
			return nil, inputErr(errOriginMismatch)
		}
	}
	for _, p := range paths {
		if p != paths[0] {
			return nil, inputErr(errOriginMismatch)
		}
	}
	switch {
	case len(fps) == 0 && len(paths) == 0:
		return nil, inputErr("마스터 지문과 파생 경로를 넣는다")
	case len(fps) == 0:
		return nil, inputErr("마스터 지문을 넣는다")
	case len(paths) == 0:
		return nil, inputErr("파생 경로를 넣는다")
	}
	return &Origin{Fingerprint: fps[0], Path: paths[0], Steps: stepSets[0]}, nil
}

// CheckOrigin은 해석한 키와 키 출처가 맞는지 본다(PRD 6.4.5절).
func CheckOrigin(k *ExtKey, o *Origin) error {
	if k.Depth == 0 {
		return inputErr("계정 단계의 xpub를 넣는다")
	}
	if len(o.Steps) != k.Depth {
		return inputErr(fmt.Sprintf("파생 경로의 단계 수(%d)가 xpub의 깊이(%d)와 다르다", len(o.Steps), k.Depth))
	}
	last := o.Steps[len(o.Steps)-1]
	if last != k.ChildNum {
		return inputErr("파생 경로의 마지막 단계가 xpub의 자식 번호와 다르다")
	}
	if k.Depth == 1 && k.ParentFP != o.Fingerprint {
		return inputErr("xpub의 부모 지문이 마스터 지문과 다르다")
	}
	return nil
}

// Descriptors는 체크섬 없는 입금, 잔돈 descriptor를 만든다(PRD 6.4.6절).
func Descriptors(scriptType string, o *Origin, k *ExtKey) (external, internal string, err error) {
	build := func(branch string) (string, error) {
		inner := fmt.Sprintf("wpkh([%s/%s]%s/%s/*)", o.Fingerprint, o.Path, k.Normalized, branch)
		switch scriptType {
		case NativeSegwit:
			return inner, nil
		case NestedSegwit:
			return "sh(" + inner + ")", nil
		case Legacy:
			return strings.Replace(inner, "wpkh(", "pkh(", 1), nil
		}
		return "", inputErr("주소 종류가 올바르지 않다")
	}
	if external, err = build("0"); err != nil {
		return "", "", err
	}
	internal, err = build("1")
	return external, internal, err
}
