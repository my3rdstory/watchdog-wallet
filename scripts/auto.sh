#!/usr/bin/env bash
# 와치독 월렛을 처음부터 만드는 일을 «준비할 것», «실행할 것», «테스트할 것» 순서로 돌린다.
# 스타터 키트를 푼 작업 저장소(~/watchdog-dev/watchdog-wallet)에서 실행한다.
#
#   scripts/auto.sh check     준비할 것: 필요한 프로그램과 폴더를 확인한다(아무것도 바꾸지 않는다)
#   scripts/auto.sh build     실행할 것: ROADMAP.md의 S00~S10을 단계마다 새 에이전트 세션에 맡긴다
#   scripts/auto.sh test      테스트할 것: S11(testnet4 전체 점검과 저장소 검사)을 맡긴다
#   scripts/auto.sh status    «진행» 표와 멈춘 까닭을 보인다
#
# build와 test의 옵션:
#   --detach          떼어 놓고 실행한다(터미널이나 에이전트 세션을 닫아도 계속 돈다)
#   --resume ["말"]   blocked로 멈춘 단계를 이어 간다. 사람이 한 일이나 정한 것을 한 문장으로 붙일 수 있다
#   --dry-run         에이전트를 띄우지 않고, 다음에 보낼 요청문만 보인다
#
# 환경 변수:
#   WATCHDOG_AGENT_CMD      요청문을 표준 입력으로 받아 혼자 끝까지 실행하고 끝나는 에이전트 명령.
#                           빈칸으로 나눠 읽는다(따옴표로 묶은 인자는 쓰지 못한다).
#                           기본값은 Claude Code다:
#                           claude -p --permission-mode acceptEdits --settings scripts/auto-settings.json --add-dir ~/watchdog-dev
#   WATCHDOG_STAGE_TIMEOUT  단계 하나의 제한 시간(timeout 명령의 꼴, 기본 6h)
#   WATCHDOG_SKIP_CHECK=1   build를 처음 시작할 때 하는 준비 확인을 건너뛴다(스크립트를 시험할 때만 쓴다)
#
# 끝 코드: 0 끝남, 1 준비가 모자라거나 쓰는 법이 틀림, 3 단계가 blocked로 멈춤(사람의 일),
#          4 같은 단계를 두 번 맡겼는데 끝나지도 멈추지도 않음, 5 다른 auto.sh가 돌고 있음.
#
# 이 스크립트는 단계의 내용을 모른다. «진행» 표의 상태만 읽고, 할 일은 ROADMAP.md와 AGENTS.md가 정한다.
set -uo pipefail

self_dir=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
repo=$(CDPATH= cd -- "$self_dir/.." && pwd -P)
dev="$HOME/watchdog-dev"
logs="$dev/auto-logs"
roadmap="$repo/ROADMAP.md"
BUILD_STAGES=(S00 S01 S02 S03 S04 S05 S06 S07 S08 S09 S10)
TEST_STAGES=(S11)
TAIL_NOTE='무인 실행: scripts/auto.sh가 띄운 세션이야. AGENTS.md의 «무인으로 이어서 만드는 경우»를 따라 줘. 이 단계 하나만 하고, 세션을 끝내기 전에 «진행»의 이 단계를 done이나 blocked로 꼭 고쳐 줘.'

# 로그인 셸이 아니어도 흔한 설치 위치를 찾게 한다(이미 PATH에 있으면 그대로 둔다).
for d in /usr/local/go/bin "$HOME/go/bin" "$HOME/.local/bin"; do
  [ -d "$d" ] || continue
  case ":$PATH:" in *":$d:"*) ;; *) PATH="$PATH:$d" ;; esac
done
export PATH

usage() { sed -n '2,25p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; }
say() {
  local line; line="$(date '+%m-%d %H:%M') $*"
  echo "$line"
  [ -d "$logs" ] && echo "$line" >> "$logs/auto.log"
  return 0
}
die() { echo "오류: $*" >&2; exit 1; }

# 에이전트 명령
agent_cmd=()
if [ -n "${WATCHDOG_AGENT_CMD:-}" ]; then
  read -r -a agent_cmd <<<"$WATCHDOG_AGENT_CMD"
else
  agent_cmd=(claude -p --permission-mode acceptEdits --settings "$repo/scripts/auto-settings.json" --add-dir "$dev")
fi
stage_timeout="${WATCHDOG_STAGE_TIMEOUT:-6h}"

# «진행» 표를 읽는다. 출력: 단계, 상태, 커밋, 마지막 갱신, 메모를 \037 글자로 나눈 줄(빈 칸이 합쳐지지 않게 탭을 쓰지 않는다)
progress() {
  [ -f "$roadmap" ] || return 1
  awk -F'|' '
    /^## 진행/ { on = 1; next }
    on && /^## / { exit }
    on && $2 ~ /^[ \t]*S[0-9][0-9][ \t]*$/ {
      memo = $6
      for (i = 7; i < NF; i++) memo = memo "|" $i
      for (i = 2; i <= 5; i++) gsub(/^[ \t]+|[ \t]+$/, "", $i)
      gsub(/^[ \t]+|[ \t]+$/, "", memo)
      printf "%s\037%s\037%s\037%s\037%s\n", $2, $3, $4, $5, memo
    }' "$roadmap"
}
state_of() { progress | awk -F'\037' -v s="$1" '$1 == s { print $2; exit }'; }
memo_of() { progress | awk -F'\037' -v s="$1" '$1 == s { print $5; exit }'; }
stage_name() { sed -n "s/^## $1 //p" "$roadmap" | head -n 1; }

show_status() {
  local s st c t m
  progress > /dev/null || die "ROADMAP.md를 찾지 못했다($roadmap)"
  while IFS=$'\037' read -r s st c t m; do
    printf '%s  %-8s %-8s %-17s %s\n' "$s" "$st" "${c:--}" "${t:--}" "$(stage_name "$s")"
    [ "$st" = blocked ] && printf '     멈춘 까닭: %s\n' "${m:-(메모 없음)}"
  done < <(progress)
  return 0
}

show_blocked() {
  local s="$1"
  say "$s 단계가 blocked로 멈췄다. 사람이 할 일이 있다."
  echo "  메모: $(memo_of "$s")"
  echo "  에이전트의 끝 보고: $(ls -t "$logs/$s"-*.log 2>/dev/null | head -n 1)"
  echo "  사람이 일을 마쳤거나 정했으면 이어 간다(따옴표 안에 한 일이나 정한 것을 한 문장으로):"
  echo "    scripts/auto.sh $cmd --resume \"...\""
}

# ---- check ---------------------------------------------------------------
do_check() {
  local bad=0 v maj min c f first st
  ok() { printf 'ok    %s\n' "$*"; }
  no() { printf '부족  %s\n' "$*"; bad=1; }

  if [ "$repo" = "$dev/watchdog-wallet" ]; then ok "작업 저장소 $repo"
  else no "작업 저장소가 $dev/watchdog-wallet 이 아니다(지금 $repo). ROADMAP.md의 경로가 그 폴더로 정해져 있다"; fi
  for f in AGENTS.md ROADMAP.md PRD.md docs/testnet4-리허설.md scripts/auto-settings.json; do
    [ -f "$repo/$f" ] || no "$f 가 없다(스타터 키트를 푼 폴더가 맞는지 본다)"
  done
  st=$(state_of S00 2>/dev/null)
  if [ -e "$repo/go.mod" ] && [ "$st" = todo ]; then
    no "이미 구현 코드가 있는 폴더다(go.mod). 공개 저장소를 클론한 폴더가 아니라 스타터 키트를 푼 폴더에서 실행한다"
  fi

  for c in git curl tar jq ss sha256sum timeout flock setsid nohup; do
    if command -v "$c" > /dev/null 2>&1; then ok "$c"; else no "$c 명령이 없다"; fi
  done

  v=$(go version 2>/dev/null | sed -n 's/^go version go\([0-9][0-9]*\)\.\([0-9][0-9]*\).*/\1 \2/p')
  if [ -z "$v" ]; then no "go 명령이 없다(Go 1.26 이상)"
  else
    read -r maj min <<<"$v"
    if [ "$maj" -gt 1 ] || { [ "$maj" -eq 1 ] && [ "$min" -ge 26 ]; }; then ok "Go $maj.$min"
    else no "Go $maj.$min 이다(1.26 이상이어야 한다)"; fi
  fi

  if command -v bitcoind > /dev/null 2>&1 && command -v bitcoin-cli > /dev/null 2>&1; then
    v=$(bitcoind --version 2>/dev/null | head -n 1 | sed -n 's/.*v\([0-9][0-9]*\)\..*/\1/p')
    if [ -n "$v" ] && [ "$v" -ge 29 ]; then ok "비트코인 코어 v$v (bitcoind, bitcoin-cli)"
    else no "비트코인 코어의 판을 읽지 못했거나 v29보다 낮다($(bitcoind --version 2>/dev/null | head -n 1))"; fi
  else
    no "bitcoind, bitcoin-cli 명령이 PATH에 없다(비트코인 코어 v29 이상. 만들기는 testnet4 노드에서 한다)"
  fi

  if jq --version 2>/dev/null | grep -q '^jq-1\.'; then :; else
    command -v jq > /dev/null 2>&1 && no "jq의 판이 1.x가 아니다($(jq --version 2>/dev/null))"
  fi

  if [ -n "$(git config user.name 2>/dev/null)" ] && [ -n "$(git config user.email 2>/dev/null)" ]; then ok "git 사용자 이름과 메일"
  else no "git 사용자 이름이나 메일이 없다(git config --global user.name, user.email을 정한다)"; fi

  first="${agent_cmd[0]}"
  if command -v "$first" > /dev/null 2>&1; then ok "에이전트 명령 $first (로그인은 사람이 미리 해 둔다)"
  else no "에이전트 명령이 없다: $first (Claude Code를 설치하고 로그인하거나 WATCHDOG_AGENT_CMD를 정한다)"; fi

  if [ "$st" = todo ] && command -v ss > /dev/null 2>&1; then
    if [ -n "$(ss -ltnH '( sport = :18781 or sport = :18791 )' 2>/dev/null)" ]; then
      no "포트 18781, 18791 가운데 이미 쓰는 것이 있다(다른 개발 인스턴스를 멈춘다)"
    else ok "포트 18781, 18791이 비어 있다"; fi
    if [ -f "$HOME/watchdog-testnet4/bitcoin.conf" ]; then ok "testnet4 노드 설정 ~/watchdog-testnet4/bitcoin.conf"
    else ok "testnet4 노드가 아직 없다(S00이 docs/testnet4-리허설.md대로 만들고, 초기 동기화에 몇 시간 걸린다)"; fi
    if [ -f "$dev/sparrow-test.txt" ]; then ok "Sparrow 시험 지갑의 descriptor 파일 $dev/sparrow-test.txt"
    else ok "Sparrow 시험 지갑이 아직 없다(S00에서 사람이 노트북의 Sparrow로 만들고 faucet에서 시험 금액을 받는다)"; fi
  fi

  echo
  if [ "$bad" -eq 0 ]; then echo "준비가 끝났다. 다음: scripts/auto.sh build --detach"
  else echo "부족한 것을 채운 뒤 다시 실행한다. 채우는 법은 공개 저장소 README.md의 «준비할 것»에 있다."; fi
  return "$bad"
}

# ---- build, test ---------------------------------------------------------
ensure_repo() {
  [ "$(state_of S00)" = todo ] && [ -e "$repo/go.mod" ] && die "이미 구현 코드가 있는 폴더다(go.mod). 스타터 키트를 푼 폴더에서 실행한다"
  if [ ! -e "$repo/.git" ]; then
    say "git 저장소가 아니어서 git init과 첫 커밋을 한다"
    git -C "$repo" init -q || die "git init에 실패했다"
    git -C "$repo" add -A || die "git add에 실패했다"
    git -C "$repo" commit -q -m "스타터 키트에서 시작" || die "첫 커밋에 실패했다(git 사용자 이름과 메일을 정했는지 본다)"
  fi
}

make_prompt() {
  local s="$1" st="$2" p
  if [ "$st" = todo ]; then
    p="ROADMAP.md의 $s 「$(stage_name "$s")」 단계를 진행해 줘."
    [ "$s" = S11 ] && p="$p 첫 동기화와 확정은 끝날 때까지 기다린 뒤 판정해."
  else
    p="ROADMAP.md의 진행에서 끝나지 않은 첫 단계부터 이어서 해 줘."
    [ -n "$resume_say" ] && p="$resume_say $p"
  fi
  printf '%s\n\n%s\n' "$p" "$TAIL_NOTE"
}

run_agent() {
  local s="$1" req="$2" ts log rc
  ts=$(date '+%Y%m%d-%H%M%S')
  [ -e "$logs/$s-$ts.log" ] && ts="$ts-$RANDOM"
  log="$logs/$s-$ts.log"
  printf '%s' "$req" > "$logs/$s-$ts.request.txt"
  say "$s 「$(stage_name "$s")」 세션을 띄운다(기록 $log)"
  (
    cd "$repo" || exit 1
    # CLAUDECODE를 지운다: 에이전트 세션 안에서 이 스크립트를 띄웠을 때 새 세션이 겹친 세션으로 판정되지 않게 한다.
    env -u CLAUDECODE -u CLAUDE_CODE_ENTRYPOINT \
      timeout --signal=TERM --kill-after=60 "$stage_timeout" "${agent_cmd[@]}" \
      < "$logs/$s-$ts.request.txt" > "$log" 2>&1 9>&-
  )
  rc=$?
  [ "$rc" -eq 124 ] && say "$s 세션이 제한 시간($stage_timeout)을 넘겨 끊겼다"
  say "$s 세션이 끝났다(exit=$rc, 상태 $(state_of "$s"))"
  return 0
}

run_range() {
  local stages=("$@") s st x attempts=0 last="" req
  while :; do
    s=""
    for x in "${stages[@]}"; do
      [ "$(state_of "$x")" = done ] || { s="$x"; break; }
    done
    if [ -z "$s" ]; then
      if [ "${#stages[@]}" -eq 1 ]; then say "끝났다: ${stages[0]} 단계가 done이다."
      else say "끝났다: ${stages[0]}~${stages[${#stages[@]}-1]} 단계가 모두 done이다."; fi
      return 0
    fi
    st=$(state_of "$s")
    case "$st" in
      todo|doing|blocked) ;;
      *) say "«진행» 표에서 $s 의 상태를 읽지 못했다(${st:-없음})"; return 1 ;;
    esac
    if [ "$st" = blocked ] && [ "$resume" -ne 1 ]; then show_blocked "$s"; return 3; fi
    if [ "$s" = "$last" ]; then attempts=$((attempts + 1)); else attempts=1; last="$s"; fi
    if [ "$attempts" -gt 2 ]; then
      say "$s 단계를 두 번 맡겼는데 done도 blocked도 되지 않았다. 멈춘다."
      echo "  마지막 기록: $(ls -t "$logs/$s"-*.log 2>/dev/null | head -n 1)"
      echo "  기록을 읽은 뒤 다시 실행하거나, 이 폴더에서 에이전트를 직접 띄워 «이어 가기» 요청문을 보낸다."
      return 4
    fi
    req=$(make_prompt "$s" "$st")
    if [ "$dry" -eq 1 ]; then
      echo "다음 단계: $s ($st)"; echo "에이전트 명령: ${agent_cmd[*]}"; echo "요청문:"; printf '%s\n' "$req" | sed 's/^/  /'
      return 0
    fi
    run_agent "$s" "$req"
    resume=0; resume_say=""
    if [ "$(state_of "$s")" = blocked ]; then show_blocked "$s"; return 3; fi
  done
}

cmd="${1:-}"; [ $# -gt 0 ] && shift
detach=0; resume=0; resume_say=""; dry=0
orig_args=()
while [ $# -gt 0 ]; do
  case "$1" in
    --detach) detach=1 ;;
    --dry-run) dry=1; orig_args+=("$1") ;;
    --resume)
      resume=1; orig_args+=("$1")
      if [ $# -ge 2 ] && [ "${2#--}" = "$2" ]; then resume_say="$2"; orig_args+=("$2"); shift; fi ;;
    -h|--help) usage; exit 0 ;;
    *) usage >&2; exit 1 ;;
  esac
  shift
done

case "$cmd" in
  check) do_check; exit $? ;;
  status) show_status; exit 0 ;;
  build|test) ;;
  ""|-h|--help|help) usage; exit 0 ;;
  *) usage >&2; exit 1 ;;
esac

progress > /dev/null || die "ROADMAP.md를 찾지 못했다($roadmap)"
[ "$repo" = "$dev/watchdog-wallet" ] || die "작업 저장소가 $dev/watchdog-wallet 이 아니다(지금 $repo)"
mkdir -p "$logs" || die "기록 폴더를 만들 수 없다($logs)"

if [ "$cmd" = test ]; then
  for x in "${BUILD_STAGES[@]}"; do
    [ "$(state_of "$x")" = done ] || die "$x 단계가 아직 done이 아니다. 먼저 scripts/auto.sh build를 끝낸다"
  done
fi

if [ "$dry" -eq 1 ]; then
  if [ "$cmd" = build ]; then run_range "${BUILD_STAGES[@]}"; else run_range "${TEST_STAGES[@]}"; fi
  exit $?
fi

command -v "${agent_cmd[0]}" > /dev/null 2>&1 || die "에이전트 명령이 없다: ${agent_cmd[0]}. scripts/auto.sh check를 먼저 실행한다"
for x in timeout flock; do command -v "$x" > /dev/null 2>&1 || die "$x 명령이 없다"; done

# 처음 시작할 때는 준비부터 확인한다(떼어 놓기 전에 해서 부족한 것이 이 창에 보이게 한다).
if [ "$cmd" = build ] && [ "$(state_of S00)" = todo ] && [ "${WATCHDOG_SKIP_CHECK:-0}" != 1 ]; then
  do_check || { echo "준비가 모자라 시작하지 않았다." >&2; exit 1; }
  echo
fi

if [ "$detach" -eq 1 ]; then
  command -v setsid > /dev/null 2>&1 || die "setsid 명령이 없다"
  if ! ( flock -n 8 ) 8> "$dev/auto.lock"; then echo "오류: 다른 auto.sh가 이미 돌고 있다($dev/auto.lock)" >&2; exit 5; fi
  out="$logs/auto-$cmd-$(date '+%Y%m%d-%H%M%S').out"
  WATCHDOG_SKIP_CHECK=1 setsid nohup "$self_dir/auto.sh" "$cmd" ${orig_args[@]+"${orig_args[@]}"} > "$out" 2>&1 < /dev/null &
  echo "떼어 놓고 시작했다. 이 창을 닫아도 계속 돈다."
  echo "  경과: tail -f $out"
  echo "  상태: scripts/auto.sh status"
  exit 0
fi

exec 9> "$dev/auto.lock"
flock -n 9 || { echo "오류: 다른 auto.sh가 이미 돌고 있다($dev/auto.lock)" >&2; exit 5; }

[ "$cmd" = build ] && ensure_repo
say "auto.sh $cmd 시작(에이전트 명령: ${agent_cmd[*]})"
if [ "$cmd" = build ]; then
  run_range "${BUILD_STAGES[@]}"; rc=$?
  [ "$rc" -eq 0 ] && echo "다음: scripts/auto.sh test --detach (testnet4 전체 점검. 한 시간 넘게 걸릴 수 있다)"
else
  run_range "${TEST_STAGES[@]}"; rc=$?
  if [ "$rc" -eq 0 ]; then
    echo "전체 점검 결과: $dev/check-runs/last.txt"
    echo "다음은 사람의 검수와 testnet4 리허설이다. ROADMAP.md S11의 «사람이 멈추는 곳», 공개 저장소 README.md의 «테스트할 것», docs/testnet4-리허설.md를 본다."
  fi
fi
exit "$rc"
