#!/usr/bin/env bash
# 설치 키트(watchdog-install-v<판>.tar.gz)를 만든다.
# 사용법: make-install-kit.sh -o <폴더> [-r <커밋>] [-v <판>]
set -euo pipefail

usage() { echo "사용법: $0 -o <폴더> [-r <커밋>] [-v <판>]   (기본 -r HEAD, -v 1.0.0)" >&2; }
fail() { echo "오류: $*" >&2; exit 2; }

out=""; rev="HEAD"; ver="1.0.0"
while [ $# -gt 0 ]; do
  case "$1" in
    -o|-r|-v)
      [ $# -ge 2 ] || { usage; exit 2; }
      case "$1" in -o) out="$2" ;; -r) rev="$2" ;; -v) ver="$2" ;; esac
      shift 2 ;;
    *) usage; exit 2 ;;
  esac
done
[ -n "$out" ] || { usage; exit 2; }
[ -n "$ver" ] || fail "-v 값이 비었다"
case "$ver" in *[!0-9A-Za-z._+-]*) fail "-v 값에 쓸 수 없는 글자가 있다" ;; esac

self_dir=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
repo=$(cd -- "$self_dir" && command git rev-parse --show-toplevel) || fail "저장소를 찾지 못했다"
repo=$(CDPATH= cd -- "$repo" && pwd -P)
git() { command git -C "$repo" -c core.quotePath=false "$@"; }
commit=$(git rev-parse --verify "${rev}^{commit}" 2>/dev/null) || fail "-r 커밋을 찾지 못했다"
ctime=$(git log -1 --format=%ct "$commit")

# -o 판정은 폴더를 만들기 전에 한다.
case "$out" in /*) ;; *) out="./$out" ;; esac
case "/$out/" in */../*) fail "-o 경로에 ..를 쓸 수 없다" ;; esac
probe="$out"
while [ "${#probe}" -gt 1 ] && [ "${probe%/}" != "$probe" ]; do probe="${probe%/}"; done
rest=""
while [ ! -d "$probe" ]; do
  [ ! -e "$probe" ] && [ ! -L "$probe" ] || fail "-o 경로가 폴더가 아니다"
  rest="/${probe##*/}$rest"
  parent="${probe%/*}"
  probe="${parent:-/}"
done
resolved="$(CDPATH= cd -- "$probe" && pwd -P)$rest"
case "$resolved/" in "$repo"/*) fail "-o 폴더가 저장소 안이거나 저장소 자체다" ;; esac
mkdir -p -- "$out" || fail "-o 폴더를 만들 수 없다"
out=$(CDPATH= cd -- "$out" && pwd -P)
case "$out/" in "$repo"/*) fail "-o 폴더가 저장소 안이다" ;; esac

umask 022
tmp=$(mktemp -d)
tmpout=""
trap 'rm -rf -- "$tmp"; if [ -n "$tmpout" ]; then rm -f -- "$tmpout"; fi' EXIT
has() { git cat-file -e "$commit:$1" 2>/dev/null; }

# 문서의 "## 진행" 절에서 <접두사><번호> 줄이 하나씩이고 상태 칸이 todo인지 본다.
# 인자: 문서 내용, 정규식 앞부분 접두사, 번호들...  (실패 문구는 bad 배열에 쌓는다)
bad=()
check_progress() {
  local doc="$1" prefix="$2"; shift 2
  local line in=0 id re st
  declare -A cnt=()
  local sect=()
  while IFS= read -r line; do
    if [ $in -eq 0 ]; then
      [[ "$line" == "## 진행"* ]] && in=1
      continue
    fi
    [[ "$line" == "## "* ]] && break
    sect+=("$line")
  done <<<"$doc"
  [ $in -eq 1 ] || { bad+=("«## 진행» 절이 없다"); return; }
  for id in "$@"; do
    cnt[$id]=0
    re='^\|[[:space:]]*'"$prefix$id"'([[:space:]][^|]*)?\|([^|]*)\|'
    for line in "${sect[@]}"; do
      if [[ "$line" =~ $re ]]; then
        cnt[$id]=$(( ${cnt[$id]} + 1 ))
        st="${BASH_REMATCH[2]//[[:space:]]/}"
        [ "$st" = todo ] || bad+=("$prefix$id 상태가 todo가 아니다($st)")
      fi
    done
    [ "${cnt[$id]}" -eq 1 ] || bad+=("$prefix$id 줄이 ${cnt[$id]}개다(하나여야 한다)")
  done
}

need=(AGENTS.md CLAUDE.md INSTALL.md scripts/setup.sh deploy/systemd/bitcoind.service "deploy/systemd/watchdog-wallet@.service")
missing=()
for p in "${need[@]}"; do has "$p" || missing+=("$p"); done
[ ${#missing[@]} -eq 0 ] || fail "그 커밋에 없는 파일: ${missing[*]}"

doc=$(git show "$commit:INSTALL.md")
check_progress "$doc" I 00 01 02 03 04 05 06 07
[ ${#bad[@]} -eq 0 ] || { printf '오류: INSTALL «진행» 표: %s\n' "${bad[@]}" >&2; exit 2; }

k="$tmp/x"
mkdir -p "$k/deploy/systemd"
for p in AGENTS.md CLAUDE.md INSTALL.md deploy/systemd/bitcoind.service "deploy/systemd/watchdog-wallet@.service"; do
  git show "$commit:$p" > "$k/$p"; chmod 0644 -- "$k/$p"
done
git show "$commit:scripts/setup.sh" > "$k/setup.sh"; chmod 0755 -- "$k/setup.sh"
chmod 0755 -- "$k" "$k/deploy" "$k/deploy/systemd"
name="watchdog-install-v$ver.tar.gz"
tmpout=$(mktemp "$out/.$name.XXXXXX")
tar -C "$k" --sort=name --owner=0 --group=0 --numeric-owner --mtime="@$ctime" --format=gnu -cf - AGENTS.md CLAUDE.md INSTALL.md setup.sh deploy | gzip -n > "$tmpout"
chmod 0644 -- "$tmpout"
mv -f -- "$tmpout" "$out/$name"
tmpout=""
( cd -- "$out" && sha256sum -- "$name" )
