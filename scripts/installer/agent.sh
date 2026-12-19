# shellcheck shell=bash
# 에이전트와 처음부터 만들기. README «에이전트와 처음부터 만들기»를 차례로 한다.
# 만들기와 전체 점검(S11)은 scripts/auto.sh가 단계마다 새 에이전트 세션에 맡긴다(몇 시간).
# 만들기는 testnet4 노드(~/watchdog-testnet4)에서 하고, 노드가 없으면 S00이 만든다.
# 설치 프로그램은 만들기를 띄우고, 다시 실행하면 진행을 보고 이어 가거나 다 된 빌드를 설치한다.

WD_DEV="$HOME/watchdog-dev"
WD_DEV_REPO="$WD_DEV/watchdog-wallet"
AGENT_PHASE=""    # new, building, blocked, testing, failed, ready
AGENT_BLOCKED=""

agent_stage_states() { "$WD_DEV_REPO/scripts/auto.sh" status 2>/dev/null | awk '/^S[0-9][0-9] /{print $1, $2}'; }

agent_detect_phase() {
  if [ ! -d "$WD_DEV_REPO" ]; then AGENT_PHASE=new; return; fi
  local s st build_done=1 test_done=0 last="$WD_DEV/check-runs/last.txt"
  AGENT_BLOCKED=""
  while read -r s st; do
    case "$s" in
      S11) [ "$st" = "done" ] && test_done=1 ;;
      *) [ "$st" = "done" ] || build_done=0 ;;
    esac
    [ "$st" = blocked ] && AGENT_BLOCKED=$s
  done < <(agent_stage_states)
  if [ -n "$AGENT_BLOCKED" ]; then AGENT_PHASE=blocked
  elif [ "$build_done" -eq 0 ]; then AGENT_PHASE=building
  elif [ "$test_done" -eq 0 ]; then AGENT_PHASE=testing
  elif [ -f "$last" ] && [ "$(tail -n 1 "$last")" = "점검: 통과" ]; then AGENT_PHASE=ready
  else AGENT_PHASE=failed; fi
}

agent_show_status() {
  say "  작업 저장소: $WD_DEV_REPO"
  "$WD_DEV_REPO/scripts/auto.sh" status 2>&1 | sed 's/^/    /'
}

# 스타터 키트를 받아 해시를 대조하고 푼다(README «실행할 것» 1).
agent_fetch_kit() {
  local tag=$WD_STARTER_TAG kit="watchdog-wallet-starter-$WD_STARTER_TAG.tar.gz"
  local url="$WD_GITHUB/releases/download/$tag"
  mkdir -p "$WD_DEV"
  ( cd "$WD_DEV" || exit 1
    curl -fsSLO --proto '=https' "$url/$kit" && curl -fsSLO --proto '=https' "$url/SHA256SUMS" ) \
    || die "스타터 키트를 받지 못했다($url)."
  local out; out=$(cd "$WD_DEV" && sha256sum -c --ignore-missing SHA256SUMS 2>&1 || true)
  say "  $out"
  [ "$out" = "$kit: OK" ] || die "스타터 키트의 해시가 맞지 않는다. 풀지 않는다."
  tar -xzf "$WD_DEV/$kit" -C "$WD_DEV" || die "스타터 키트를 풀지 못했다."
  say "  풀었다: $WD_DEV_REPO"
}

agent_check() {
  local out rc=0
  say "  준비 확인(scripts/auto.sh check):"
  out=$(cd "$WD_DEV_REPO" && PATH="$PATH:$HOME/.local/bin" scripts/auto.sh check 2>&1) || rc=$?
  printf '%s\n' "$out" | sed 's/^/    /'
  [ "$rc" -eq 0 ] || die "준비가 모자라다(위 «부족» 줄). 채운 뒤 ./install.sh 를 다시 실행한다."
}

agent_build_detached() {
  (cd "$WD_DEV_REPO" && PATH="$PATH:$HOME/.local/bin" scripts/auto.sh build --detach) 2>&1 | sed 's/^/    /'
}

agent_resume_detached() {
  ask_line "멈춘 단계($AGENT_BLOCKED)에서 한 일이나 정한 것을 한 문장으로" ""
  [ -n "$LINE" ] || die "이어 갈 말이 비었다. scripts/auto.sh status의 «멈춘 까닭»을 보고 다시 실행한다."
  (cd "$WD_DEV_REPO" && PATH="$PATH:$HOME/.local/bin" scripts/auto.sh build --resume "$LINE" --detach) 2>&1 | sed 's/^/    /'
}

agent_test_detached() {
  (cd "$WD_DEV_REPO" && PATH="$PATH:$HOME/.local/bin" scripts/auto.sh test --detach) 2>&1 | sed 's/^/    /'
}

# 전체 점검을 통과한 뒤 사람의 검수(README «테스트할 것»)
agent_confirm_review() {
  say "  전체 점검: $(tail -n 1 "$WD_DEV/check-runs/last.txt")"
  say "  설치하기 전에 사람이 에이전트가 만든 코드를 검수한다:"
  say "    - 니모닉과 개인 키를 받는 입력, 서명 기능이 없는지"
  say "    - 와치독 월렛이 스스로 외부 서비스에 연결하는 코드가 없는지(prd/01 3.8절 저장소 검사 6)"
  say "    - 화면을 직접 봤는지"
  say "    - testnet4에서 내 하드월렛으로 리허설했는지(docs/testnet4-리허설.md)"
  ask_word "검수를 마쳤으면 «검수했다»라고 입력한다:" "검수했다" || die "검수를 마친 뒤 다시 실행한다."
}

agent_next_hint() {
  say ""
  say "  진행 보기: $WD_DEV_REPO/scripts/auto.sh status"
  say "  다 되면(몇 시간) ./install.sh 를 다시 실행한다. 진행을 보고 다음 일을 이어 간다."
}
