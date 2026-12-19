#!/usr/bin/env bash
# 와치독 월렛 시작 화면
#
#   curl -fsSL https://raw.githubusercontent.com/my3rdstory/watchdog-wallet/main/start.sh | bash
#   ./start.sh            저장소를 클론한 폴더에서 실행해도 된다
#   ./start.sh 1|2|3|4    메뉴 번호를 바로 고른다(curl … | bash -s -- 1)
#
# 와치독 월렛 소개와 메뉴 네 개를 보인다.
#   1) 설치 환경 검사   2) 바로 와치독 월렛 설치   3) LLM을 활용한 개발   4) 종료
# 이 파일은 혼자 받아 실행해도 돌게 만든다. 1~3번을 고르면 저장소를 준비한 뒤 install.sh에 넘긴다.
# 이 파일은 sudo를 쓰지 않고, 니모닉·개인 키·xpub·비밀번호를 묻지 않는다.
# 터미널이 없는 곳(LLM 에이전트의 명령 실행 등)에서는 화면만 보이고, 읽기만 하는 1번만 실행한다.
set -Eeuo pipefail

readonly WD_GITHUB="https://github.com/my3rdstory/watchdog-wallet"
readonly WD_START_URL="https://raw.githubusercontent.com/my3rdstory/watchdog-wallet/main/start.sh"
WD_HOME="${WD_HOME:-$HOME/watchdog-wallet}"
BOX_INNER=64

if [ -t 1 ] && [ -z "${NO_COLOR:-}" ] && [ "${TERM:-dumb}" != dumb ]; then
  C_ORANGE=$'\033[38;5;208m'; C_GREEN=$'\033[32m'; C_YELLOW=$'\033[33m'; C_RED=$'\033[31m'
  C_DIM=$'\033[2m'; C_BOLD=$'\033[1m'; C_RESET=$'\033[0m'
else
  C_ORANGE=""; C_GREEN=""; C_YELLOW=""; C_RED=""; C_DIM=""; C_BOLD=""; C_RESET=""
fi

say() { printf '%s\n' "$*"; }
die() { printf '%s멈춤:%s %s\n' "$C_RED" "$C_RESET" "$*" >&2; exit 1; }
tty_ok() { { : > /dev/tty; } 2>/dev/null; }

term_cols() {
  local c
  c=$(tput cols 2>/dev/null || echo "${COLUMNS:-80}")
  [[ "$c" =~ ^[0-9]+$ ]] || c=80
  printf '%s' "$c"
}

# 화면 너비. 한글은 두 칸, ASCII는 한 칸으로 센다. 상자 안 글에는 한글과 ASCII만 쓴다.
disp_width() {
  local LC_ALL=C.UTF-8
  local s=$1 ascii
  ascii=${s//[^[:ascii:]]/}
  printf '%s' $(( ${#s} * 2 - ${#ascii} ))
}

repeat() { local i; for ((i = 0; i < $2; i++)); do printf '%s' "$1"; done; }

USE_BOX=1
box_top() {
  local title=$1 w
  if [ "$USE_BOX" -eq 0 ]; then printf '\n  %s%s%s\n' "$C_BOLD$C_ORANGE" "$title" "$C_RESET"; return; fi
  w=$(disp_width "$title")
  printf '  %s┌─ %s%s%s ' "$C_ORANGE" "$C_BOLD" "$title" "$C_RESET$C_ORANGE"
  repeat '─' $((BOX_INNER - w - 3))
  printf '┐%s\n' "$C_RESET"
}
# box_line <글> [색]
box_line() {
  local text=$1 color=${2:-} w
  if [ "$USE_BOX" -eq 0 ]; then printf '   %s%s%s\n' "$color" "$text" "$C_RESET"; return; fi
  w=$(disp_width "$text")
  printf '  %s│%s %s%s%s' "$C_ORANGE" "$C_RESET" "$color" "$text" "$C_RESET"
  repeat ' ' $((BOX_INNER - w - 1))
  printf '%s│%s\n' "$C_ORANGE" "$C_RESET"
}
box_bottom() {
  [ "$USE_BOX" -eq 1 ] || return 0
  printf '  %s└' "$C_ORANGE"; repeat '─' "$BOX_INNER"; printf '┘%s\n' "$C_RESET"
}

show_logo() {
  printf '%s' "$C_ORANGE$C_BOLD"
  if [ "$(term_cols)" -lt 64 ]; then
    cat <<'EOF'
 ==============================
   W A T C H D O G   W A L L E T
 ==============================
EOF
  else
    # scripts/installer/banner.sh와 같은 글자 그림이다(figlet slant, smslant).
    cat <<'EOF'
    _       _____  ______________  ______  ____  ______
   | |     / /   |/_  __/ ____/ / / / __ \/ __ \/ ____/
   | | /| / / /| | / / / /   / /_/ / / / / / / / / __
   | |/ |/ / ___ |/ / / /___/ __  / /_/ / /_/ / /_/ /
   |__/|__/_/  |_/_/  \____/_/ /_/_____/\____/\____/
EOF
    printf '%s' "$C_RESET$C_ORANGE"
    cat <<'EOF'
                     _      _____   __   __   __________
             __     | | /| / / _ | / /  / /  / __/_  __/
        (___()'`;   | |/ |/ / __ |/ /__/ /__/ _/  / /
        /,    /`    |__/|__/_/ |_/____/____/___/ /_/
        \\"--\\
EOF
  fi
  printf '%s\n' "$C_RESET"
}

show_screen() {
  [ "$(term_cols)" -ge $((BOX_INNER + 4)) ] || USE_BOX=0
  if [ -t 1 ] && [ "${WD_NO_CLEAR:-0}" -ne 1 ]; then printf '\033[2J\033[H'; fi
  show_logo
  say "  ${C_BOLD}내 비트코인 노드를 지키는 와치온리 지갑${C_RESET}  ${C_DIM}$WD_GITHUB${C_RESET}"
  say ""
  box_top "와치독 월렛이란"
  box_line "비트코인 코어 RPC만으로 도는 와치온리 지갑 PWA다."
  box_line "xpub로 잔액, 주소, UTXO, 거래를 내 노드에서 직접 본다."
  box_line "보낼 때는 서명 전 PSBT를 만들고 하드월렛이 서명한다."
  box_line "서명본을 들여와 검증한 뒤 내 노드로 전파한다."
  box_line "니모닉과 개인 키는 받지도 저장하지도 않는다." "$C_GREEN"
  box_line "외부 서버 없이 내 서버의 127.0.0.1에만 묶여 돈다." "$C_GREEN"
  box_line "Go로 만들었고 MIT 라이선스로 공개한 무료 소프트웨어다."
  box_bottom
  say ""
  box_top "메뉴"
  box_line "1. 설치 환경 검사" "$C_BOLD"
  box_line "   읽기만 한다. 운영체제, CPU와 메모리, 디스크, 패키지, Go," "$C_DIM"
  box_line "   비트코인 코어, 노드와 포트, Tailscale을 보고 설치할 수" "$C_DIM"
  box_line "   있는지 판정한다. 시스템은 바꾸지 않는다." "$C_DIM"
  box_line ""
  box_line "2. 바로 와치독 월렛 설치" "$C_BOLD"
  box_line "   완성된 소스를 빌드해 서비스로 등록한다. testnet4나 메인넷을" "$C_DIM"
  box_line "   고르고, 노드가 없으면 코어를 검증해 설치하고 동기화를" "$C_DIM"
  box_line "   기다린다. 바꾸는 일마다 할 일을 보이고 yes를 받는다(sudo)." "$C_DIM"
  box_line ""
  box_line "3. LLM을 활용한 개발" "$C_BOLD"
  box_line "   코딩 에이전트(기본 Claude Code)가 PRD와 로드맵대로 지갑을" "$C_DIM"
  box_line "   regtest에서 처음부터 만들고 수용 테스트 98개로 판정한다." "$C_DIM"
  box_line "   몇 시간 걸린다. 사람이 검수한 빌드만 이 기기에 설치한다." "$C_DIM"
  box_line ""
  box_line "4. 종료" "$C_BOLD"
  box_line "   아무것도 바꾸지 않고 끝낸다." "$C_DIM"
  box_bottom
  say ""
  say "  ${C_YELLOW}메인넷은 testnet4 리허설을 마친 뒤에 설치한다. 손실의 책임은 쓰는 사람에게 있다.${C_RESET}"
}

# 저장소를 클론한 폴더에서 실행했으면 그 저장소를, 아니면 WD_HOME을 쓴다(없으면 클론한다).
WD_REPO=""
is_wd_repo() { [ -x "$1/install.sh" ] && [ -f "$1/scripts/setup.sh" ] && [ -d "$1/cmd/watchdog-wallet" ]; }

prepare_repo() {
  local self=${BASH_SOURCE[0]:-} here=""
  if [ -n "$self" ] && [ -f "$self" ]; then here=$(cd "$(dirname "$self")" && pwd -P); fi
  if [ -n "$here" ] && is_wd_repo "$here"; then WD_REPO=$here; return 0; fi
  if is_wd_repo "$WD_HOME"; then
    WD_REPO=$WD_HOME
    say "  이미 있는 저장소를 쓴다: $WD_REPO"
    return 0
  fi
  [ ! -e "$WD_HOME" ] || die "$WD_HOME 이 이미 있는데 와치독 월렛 저장소가 아니다. WD_HOME=<다른 폴더> 로 다시 실행한다."
  command -v git >/dev/null 2>&1 || die "git이 없다. 사람이 다른 터미널에서 'sudo apt-get install -y git'을 실행한 뒤 다시 실행한다."
  say "  저장소를 받는다: $WD_GITHUB → $WD_HOME"
  git clone --depth 1 "$WD_GITHUB.git" "$WD_HOME" >/dev/null 2>&1 || die "저장소를 받지 못했다. 인터넷 연결을 확인한다."
  is_wd_repo "$WD_HOME" || die "받은 저장소에 install.sh가 없다: $WD_HOME"
  WD_REPO=$WD_HOME
}

pause_menu() {
  tty_ok || return 0
  printf '\n%s' "Enter를 누르면 시작 화면으로 돌아간다." > /dev/tty
  read -r _ < /dev/tty || true
}

# 터미널이 없으면(LLM 에이전트가 실행하는 경우) 고를 수 없으니 다음에 할 일을 알린다.
no_tty_hint() {
  say ""
  say "  ${C_BOLD}이 화면은 터미널이 없는 곳에서 실행됐다(예: LLM 에이전트의 명령 실행).${C_RESET}"
  say "  - 1번 설치 환경 검사는 읽기만 하므로 바로 실행할 수 있다:"
  say "      curl -fsSL $WD_START_URL | bash -s -- 1"
  say "  - 2번과 3번은 sudo와 선택이 필요해 사람이 직접 터미널에서 실행한다:"
  say "      curl -fsSL $WD_START_URL | bash"
}

run_menu() {
  case "$1" in
    1)
      prepare_repo
      "$WD_REPO/install.sh" --check
      ;;
    2|3)
      if ! tty_ok; then
        say ""
        say "  ${C_YELLOW}$1번은 sudo와 선택을 터미널에서 받는다. 사람이 직접 터미널에서 실행한다:${C_RESET}"
        say "      curl -fsSL $WD_START_URL | bash -s -- $1"
        return 2
      fi
      prepare_repo
      local method=build
      [ "$1" = 3 ] && method=agent
      exec "$WD_REPO/install.sh" --method "$method" < /dev/tty
      ;;
    4)
      say ""
      say "  끝낸다. 다시 시작하려면: curl -fsSL $WD_START_URL | bash"
      ;;
    *)
      die "메뉴 번호는 1, 2, 3, 4 가운데 하나다: $1"
      ;;
  esac
}

main() {
  local pick=${1:-} ans
  case "$pick" in
    -h|--help) sed -n '2,13p' "${BASH_SOURCE[0]:-start.sh}" 2>/dev/null | sed 's/^# \{0,1\}//'; exit 0 ;;
  esac
  [ "$(id -u)" -ne 0 ] || die "root로 실행하지 않는다. 작업 계정으로 실행한다(sudo는 필요할 때 묻는다)."

  if [ -n "$pick" ]; then
    show_screen
    run_menu "$pick"
    return
  fi

  while :; do
    show_screen
    if ! tty_ok; then
      no_tty_hint
      return 0
    fi
    printf '\n  %s번호를 고른다 [1-4]:%s ' "$C_BOLD" "$C_RESET" > /dev/tty
    read -r ans < /dev/tty || { say ""; return 0; }
    case "$ans" in
      1) run_menu 1; pause_menu ;;
      2|3) run_menu "$ans" ;;
      4|q|Q) run_menu 4; return 0 ;;
      *) printf '  1부터 4 사이의 번호를 넣는다.\n' > /dev/tty; sleep 1 ;;
    esac
  done
}

main "$@"
