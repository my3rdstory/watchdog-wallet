# shellcheck shell=bash
# 와치독 월렛 설치 프로그램의 공통 함수다. install.sh가 불러 쓴다.
#
# 원칙(setup.sh와 같다):
# - 바꾸기 전에 할 일을 보이고 한 번 확인받는다. 미리 보기(--dry-run)는 아무것도 바꾸지 않는다.
# - 비밀값(RPC 비밀번호, rpcauth 줄)을 화면과 기록에 내지 않는다. 파일에서 파일로만 옮긴다.
# - 명령줄 인자가 찍히는 프로세스 목록(ps aux, pgrep -a)을 쓰지 않는다.
# - 지우지 않는다. 바꿔야 하는 파일은 이름을 바꿔 남긴다.

# ---------------------------------------------------------------------------
# 고정값
# ---------------------------------------------------------------------------

readonly WD_GITHUB="https://github.com/my3rdstory/watchdog-wallet"
readonly WD_CORE_MIN_MAJOR=29
readonly WD_GO_MIN_MINOR=26
# 코어 배포본 서명(guix.sigs builder-keys로 검증)에서 사람이 판정하기 전에 요구하는 최소 서명 수
readonly WD_MIN_GOOD_SIGS=3

# 네트워크별 값. setup.sh, prd/01 3.5절과 같다.
net_app_port()  { case "$1" in mainnet) echo 8780 ;; testnet4) echo 48780 ;; esac; }
net_rpc_port()  { case "$1" in mainnet) echo 8332 ;; testnet4) echo 48332 ;; esac; }
net_p2p_port()  { case "$1" in mainnet) echo 8333 ;; testnet4) echo 48333 ;; esac; }
net_https_port(){ case "$1" in mainnet) echo 443 ;; testnet4) echo 8443 ;; esac; }
net_chain()     { case "$1" in mainnet) echo main ;; testnet4) echo testnet4 ;; esac; }
net_label()     { case "$1" in mainnet) echo "메인넷" ;; testnet4) echo "testnet4" ;; esac; }
# 남은 디스크 기준(GiB): 실측 메인넷 859GiB(2026-11-27, setup.sh), testnet4 15GiB(2026-12-18, 블록 필터 인덱스 포함)
net_disk_need_gib() { case "$1" in mainnet) echo 1000 ;; testnet4) echo 40 ;; esac; }

# ---------------------------------------------------------------------------
# 출력
# ---------------------------------------------------------------------------

if [ -t 1 ] && [ -z "${NO_COLOR:-}" ] && [ "${TERM:-dumb}" != dumb ]; then
  C_ORANGE=$'\033[38;5;208m'; C_GREEN=$'\033[32m'; C_YELLOW=$'\033[33m'; C_RED=$'\033[31m'
  C_DIM=$'\033[2m'; C_BOLD=$'\033[1m'; C_RESET=$'\033[0m'
else
  C_ORANGE=""; C_GREEN=""; C_YELLOW=""; C_RED=""; C_DIM=""; C_BOLD=""; C_RESET=""
fi

say()   { printf '%s\n' "$*"; }
title() { printf '\n%s== %s ==%s\n' "$C_BOLD$C_ORANGE" "$*" "$C_RESET"; }
item_ok()   { printf '  %s[ 충분 ]%s %s\n' "$C_GREEN" "$C_RESET" "$*"; }
item_todo() { printf '  %s[ 구성 ]%s %s\n' "$C_YELLOW" "$C_RESET" "$*"; }
item_warn() { printf '  %s[ 주의 ]%s %s\n' "$C_YELLOW" "$C_RESET" "$*"; }
item_bad()  { printf '  %s[ 부족 ]%s %s\n' "$C_RED" "$C_RESET" "$*"; }
item_info() { printf '  %s[ 정보 ]%s %s\n' "$C_DIM" "$C_RESET" "$*"; }
note()  { printf '  %s%s%s\n' "$C_DIM" "$*" "$C_RESET"; }
warn()  { printf '%s주의:%s %s\n' "$C_YELLOW" "$C_RESET" "$*"; }
die()   { printf '%s멈춤:%s %s\n' "$C_RED" "$C_RESET" "$*"; exit 1; }

have() { command -v "$1" >/dev/null 2>&1; }
now_stamp() { date '+%Y%m%d-%H%M%S'; }

# ---------------------------------------------------------------------------
# 입력. 표준 입력이 파이프여도 사람에게 묻도록 /dev/tty를 쓴다.
# ---------------------------------------------------------------------------

tty_ok() { { : > /dev/tty; } 2>/dev/null; }

# ask_choice <질문> <기본 번호> <보기1> <보기2> ... → CHOICE에 번호(1부터)
ask_choice() {
  local q=$1 def=$2 i=0 ans
  shift 2
  tty_ok || die "선택을 받을 터미널이 없다. 터미널에서 직접 실행한다."
  printf '\n%s%s%s\n' "$C_BOLD" "$q" "$C_RESET"
  for o in "$@"; do i=$((i+1)); printf '  %s) %s\n' "$i" "$o"; done
  while :; do
    printf '번호를 고른다 [%s]: ' "$def" > /dev/tty
    read -r ans < /dev/tty || die "입력이 끊겼다."
    ans=${ans:-$def}
    if [[ "$ans" =~ ^[0-9]+$ ]] && [ "$ans" -ge 1 ] && [ "$ans" -le "$i" ]; then CHOICE=$ans; return 0; fi
    printf '1부터 %s 사이의 번호를 넣는다.\n' "$i" > /dev/tty
  done
}

# ask_word <안내> <입력해야 하는 말>. 같으면 0, 아니면 1.
ask_word() {
  local ans
  tty_ok || die "확인을 받을 터미널이 없다."
  printf '%s ' "$1" > /dev/tty
  read -r ans < /dev/tty || return 1
  [ "$ans" = "$2" ]
}

# ask_line <안내> <기본값> → LINE
ask_line() {
  local ans
  tty_ok || die "입력을 받을 터미널이 없다."
  printf '%s [%s]: ' "$1" "$2" > /dev/tty
  read -r ans < /dev/tty || die "입력이 끊겼다."
  LINE=${ans:-$2}
}

pause_enter() {
  tty_ok || return 0
  printf '%s' "${1:-계속하려면 Enter를 누른다.}" > /dev/tty
  read -r _ < /dev/tty || true
}

# ---------------------------------------------------------------------------
# 실행. 미리 보기에서는 명령을 보이기만 한다.
# ---------------------------------------------------------------------------

# run <설명> <명령...>
run() {
  local desc=$1; shift
  if [ "${DRY_RUN:-0}" -eq 1 ]; then
    printf '  %s(미리 보기)%s %s\n' "$C_DIM" "$C_RESET" "$desc"
    printf '    $ %s\n' "$*"
    return 0
  fi
  printf '  %s▶%s %s\n' "$C_ORANGE" "$C_RESET" "$desc"
  "$@"
}

# 에이전트 방법에서는 무인 에이전트가 이 계정으로 몇 시간 돈다. sudo로 부를 setup.sh와 그 둘레가
# 클론한 그대로인지 보고, 아니면 sudo 단계를 하지 않는다(에이전트가 고친 스크립트를 root로 돌리지 않게).
repo_intact_for_sudo() {
  git -C "$WD_REPO" rev-parse --git-dir >/dev/null 2>&1 || die "$WD_REPO 가 git 클론이 아니라 setup.sh가 클론한 그대로인지 확인할 수 없다. 공개 저장소를 새로 클론해 다시 실행한다."
  local dirty up head
  dirty=$(git -C "$WD_REPO" status --porcelain --untracked-files=all -- install.sh scripts deploy 2>/dev/null)
  [ -z "$dirty" ] || die "설치 프로그램 파일이 클론한 뒤에 바뀌었다(아래). sudo 단계를 하지 않는다. 바꾼 사람이 없다면 공개 저장소를 새로 클론해 다시 실행한다.
$dirty"
  head=$(git -C "$WD_REPO" rev-parse HEAD)
  up=$(git -C "$WD_REPO" rev-parse '@{upstream}' 2>/dev/null || true)
  [ -z "$up" ] || [ "$head" = "$up" ] || die "클론의 커밋($head)이 받은 원격 커밋($up)과 다르다. sudo 단계를 하지 않는다. 공개 저장소를 새로 클론해 다시 실행한다."
  say "  setup.sh의 커밋: $(git -C "$WD_REPO" log -1 --format='%h %cs %s') (클론한 그대로다)"
}

# sudo로 setup.sh 하위 명령을 실행한다. setup.sh가 할 일을 다시 보이고 yes를 직접 받는다.
run_setup() {
  local sub=$1; shift
  if [ "${DRY_RUN:-0}" -eq 1 ]; then
    local a
    for a in "$@"; do
      case "$a" in "<"*|/*) if [[ "$a" == "<"* ]] || [ ! -e "$a" ]; then
        say "  (미리 보기) sudo setup.sh $sub $*"
        note "앞 단계가 만드는 파일($a)이 아직 없어 setup.sh 미리 보기는 실행할 때 본다."
        return 0; fi ;; esac
    done
    say "  (미리 보기) setup.sh $sub $*: 할 일 목록"
    "$WD_REPO/scripts/setup.sh" plan "$sub" "$@" 2>&1 | sed 's/^/    /' || true
    return 0
  fi
  say ""
  say "  ${C_BOLD}sudo 단계: setup.sh $sub${C_RESET}"
  [ "${SEL_METHOD:-}" = agent ] && repo_intact_for_sudo
  note "setup.sh가 할 일을 다시 보이고 yes를 묻는다. 목록을 읽고 yes를 입력한다."
  note "기록: ~/watchdog-install/logs/setup-$sub-<시각>.log"
  sudo "$WD_REPO/scripts/setup.sh" "$sub" "$@"
}

# 판 번호 a가 b 이상이면 0(숫자와 점만 견준다)
ver_ge() {
  local a=$1 b=$2 i x y
  local IFS=.
  # shellcheck disable=SC2206
  local A=($a) B=($b)
  for i in 0 1 2 3; do
    x=${A[$i]:-0}; y=${B[$i]:-0}
    x=${x%%[!0-9]*}; y=${y%%[!0-9]*}
    x=${x:-0}; y=${y:-0}
    if [ "$x" -gt "$y" ]; then return 0; fi
    if [ "$x" -lt "$y" ]; then return 1; fi
  done
  return 0
}

port_listening() { [ -n "$(ss -ltnH "sport = :$1" 2>/dev/null || true)" ]; }
# 그 포트를 듣는 주소들(한 줄에 하나)
port_addrs() { ss -ltnH "sport = :$1" 2>/dev/null | awk '{print $4}' || true; }

# join_addrs: 한 줄에 하나인 주소를 «a, b» 꼴로 잇는다. IPv6의 %인터페이스 꼬리는 떼고 겹치는 것은 하나로 둔다.
join_addrs() { sed 's/%[^]:]*//' | sort -u | paste -sd, - | sed 's/,/, /g'; }

# port_pid <포트>: 그 포트에서 듣는 프로세스 번호(ss가 보여 줄 때만. 다른 계정의 프로세스면 빈 값).
port_pid() { ss -ltnpH "sport = :$1" 2>/dev/null | grep -o 'pid=[0-9]*' | head -n1 | cut -d= -f2 || true; }

# 남은 공간(GiB). 폴더가 아직 없으면 있는 가장 가까운 부모로 잰다.
free_gib() {
  local d=$1
  while [ ! -d "$d" ] && [ "$d" != / ]; do d=$(dirname "$d"); done
  df -Pk "$d" 2>/dev/null | awk 'NR==2{printf "%d", $4/1024/1024}'
}
