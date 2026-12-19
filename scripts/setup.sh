#!/usr/bin/env bash
# 와치독 월렛 설치 키트의 설치 스크립트 setup.sh
#
# 초안이다. 이 스크립트는 아직 어디서도 실행해 보지 않았다. 저자가 깨끗한 리눅스에서
# 끝까지 실행해 검증하기 전에는 출판하지 않는다. 확인하지 못한 곳은 "확인 필요"로 적었고,
# 목록은 같은 폴더의 setup-검토.md에 있다.
#
# 쓰는 법(작업 계정으로 로그인한 SSH 창에서):
#   ~/watchdog-install/setup.sh plan <하위 명령> [인자]   할 일만 보인다. sudo 없이 실행하고 시스템을 바꾸지 않는다
#   sudo ~/watchdog-install/setup.sh base
#   sudo ~/watchdog-install/setup.sh tailscale
#   sudo ~/watchdog-install/setup.sh core <bitcoin-…-linux-gnu.tar.gz> <SHA256SUMS>
#   sudo ~/watchdog-install/setup.sh wallet <mainnet|testnet4> <실행 파일>
#   sudo ~/watchdog-install/setup.sh tor <mainnet|testnet4>
#   sudo ~/watchdog-install/setup.sh lan <mainnet|testnet4> <LAN 주소> <LAN 대역> <중계 실행 파일>
#   --yes 를 붙이면 확인 질문을 건너뛴다.
#
# 원칙:
# - root 계정으로 직접 실행하지 않는다. 작업 계정에서 sudo로 실행하고, 원래 계정은 SUDO_USER로 안다.
#   작업 계정의 홈 폴더에 쓰는 일(비밀번호 파일, 데이터 폴더, 기록)은 runuser로 작업 계정이 한다.
# - 실행하기 전에 할 일을 줄줄이 출력하고 한 번 확인받는다. 두 번 실행해도 탈이 없다.
#   단계마다 "이미 돼 있는가"를 먼저 보고, 돼 있으면 건너뛴다.
# - 인터넷에서 받은 것을 그대로 실행하지 않는다. 코어는 사람이 검증한 파일의 해시를 한 번 더
#   대조한다. Go는 이 스크립트에 적은 해시와 대조한다. Tailscale과 Tor 저장소는 서명 키의
#   지문을 대조한 뒤 더한다. 나머지 패키지는 배포판 저장소에서만 받는다.
# - 비밀값(RPC 비밀번호)을 화면과 기록에 남기지 않는다. 0600 파일에 두고 경로만 출력한다.
# - 한 일을 ~/watchdog-install/logs/setup-<하위 명령>-<시각>.log 에 남긴다(작업 계정 소유, 0600).
# - 이미 도는 메인넷 노드, 이미 로그인한 Tailscale, 이미 켠 방화벽의 설정은 바꾸지 않는다.
# - 지우는 일을 하지 않는다. 바꿔야 하는 기존 파일은 사본을 /var/backups/watchdog-install/에 둔다.
#   지우는 것은 이 스크립트가 만든 임시 폴더 하나뿐이다.

set -Eeuo pipefail
umask 022
# 데비안의 일반 계정 PATH에는 /usr/sbin이 없다. ufw, useradd, sshd를 찾게 더한다.
PATH="$PATH:/usr/local/sbin:/usr/sbin:/sbin"

readonly SCRIPT_VERSION="1.0.0-초안"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
readonly SCRIPT_DIR

# ---------------------------------------------------------------------------
# 고정값
# ---------------------------------------------------------------------------

# Go 공식 배포본. 2026-11-29에 https://go.dev/dl/?mode=json 에서 읽은 값이다.
# 실습 기기의 Go 1.26.3과 같은 1.26 줄의 가장 새 판을 골랐다(같은 날 1.27.4도 있었다).
# 판과 해시는 저자가 출판 직전에 go.dev/dl에서 다시 확인해 바꾼다(확인 필요).
readonly GO_VERSION="1.26.11"
readonly GO_SHA256_AMD64="9849f4e04ee35303714e34fbc3ac8ab44ea3e448a95aa182f91e3b9b79c710ec"
readonly GO_SHA256_ARM64="6c2f29b458b5add0835f18b776f69c8881a6d88428f1484a6da55755e620757e"
readonly GO_MIN="1.26"

# Tailscale 패키지 저장소 서명 키의 주 키 지문.
# 2026-11-29에 https://pkgs.tailscale.com/stable/ubuntu/noble.noarmor.gpg 와
# .../debian/bookworm.noarmor.gpg 를 받아 gpg --show-keys로 계산한 값이다
# (uid "Tailscale Inc. (Package repository signing key)"). 같은 서버에서 받은 키라
# Tailscale 문서 같은 다른 출처와 대조하지 않았다(확인 필요).
readonly TS_KEY_FPR="2596A99EAAB33821893C0A79458CA832957F5868"
readonly TS_KEYRING="/usr/share/keyrings/tailscale-archive-keyring.gpg"
readonly TS_LIST="/etc/apt/sources.list.d/tailscale.list"

# Tor Project 저장소 서명 키의 주 키 지문. 사실 근거 11-6(Tor Project «Tor Debian Repository»,
# 1차 출처로 확인)의 키 파일 이름과 같고, 2026-11-29에 그 파일을 받아 계산한 지문도 같았다.
readonly TOR_KEY_FPR="A3C4F0F979CAA22CDBA8F512EE8CBC9E886DDD89"
readonly TOR_KEYRING="/usr/share/keyrings/deb.torproject.org-keyring.gpg"
readonly TOR_SOURCES="/etc/apt/sources.list.d/tor.sources"

# 코어
readonly CORE_MIN_MAJOR=29
readonly CORE_CONF_DIR="/etc/bitcoin"
readonly CORE_CONF="/etc/bitcoin/bitcoin.conf"
readonly CORE_DATADIR="/var/lib/bitcoind"
readonly CORE_UNIT="/etc/systemd/system/bitcoind.service"
readonly CORE_RPC_USER="watchdog"
readonly CORE_MARK="watchdog-install"

# 와치독 월렛
readonly WL_PREFIX="/opt/watchdog-wallet"
readonly WL_UNIT="/etc/systemd/system/watchdog-wallet@.service"

readonly BACKUP_DIR="/var/backups/watchdog-install"
readonly PROFILE_GO="/etc/profile.d/watchdog-go.sh"

# apt를 사람에게 묻지 않고 돌린다. 설정 파일이 바뀐 패키지는 지금 파일을 그대로 둔다.
# NEEDRESTART_MODE=l: 우분투의 needrestart가 서비스를 저절로 다시 시작하지 않고 목록만 보이게 한다.
# tailscaled가 다시 시작되면 Tailscale로 들어온 SSH가 끊길 수 있어서다(확인 필요). 다만 패키지 자체의
# 설치 스크립트가 서비스를 다시 시작하는 것은 이것으로 막지 못한다.
# UCF_FORCE_CONFFOLD=1: ucf가 관리하는 설정 파일(sshd_config 등)도 지금 파일을 둔다(확인 필요).
# --no-remove: 설치나 업그레이드가 다른 패키지를 지워야 하면 지우지 않고 멈춘다.
# DPkg::Lock::Timeout=600: 새 서버에서 자동 업데이트가 apt를 잡고 있으면 10분까지 기다린다(확인 필요).
APT_ENV=(env DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=l UCF_FORCE_CONFFOLD=1)
APT_LOCK=(-o DPkg::Lock::Timeout=600)
APT_OPTS=(-y --no-remove -o DPkg::Lock::Timeout=600 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold)
readonly STATE_DIR="/var/lib/watchdog-install"

# ---------------------------------------------------------------------------
# 상태
# ---------------------------------------------------------------------------

MODE=""            # run 또는 plan
SUB=""             # 하위 명령
ASSUME_YES=0
ARGS=()
STEPS=()
TMPD=""
LOG=""
CURRENT_STEP="준비"
SKIP_REASON=""
N_DONE=0; N_ALREADY=0; N_SKIP=0

WORK_USER=""; WORK_GROUP=""; WORK_HOME=""
OS_ID=""; OS_VERSION_ID=""; OS_VERSION=""; OS_CODENAME=""; OS_PRETTY=""
ARCH_DEB=""; ARCH_UNAME=""; OS_REASON=""

# ---------------------------------------------------------------------------
# 출력
# ---------------------------------------------------------------------------

say()  { printf '%s\n' "$*"; }
hr()   { say "------------------------------------------------------------"; }
warn() { say "주의: $*"; }
die()  { say "멈춤: $*"; exit 1; }

# 기록에 남기지 않고 사람의 화면에만 보인다(onion 주소처럼 대화와 기록에 넣지 않을 값).
# /dev/tty의 권한 비트만 보지 않고 실제로 열리는지 본다(제어 터미널이 없으면 열리지 않는다).
tty_ok() { { : > /dev/tty; } 2>/dev/null; }
screen_only() {
  if tty_ok; then printf '%s\n' "$*" > /dev/tty; else say "(터미널이 없어 화면에만 보일 값을 건너뛴다)"; fi
}

on_err() {
  local rc=$? line=$1
  say "실패: 단계 ${CURRENT_STEP}, 줄 ${line}, 종료 코드 ${rc}"
  say "결과: 실패 (단계 ${CURRENT_STEP})"
  say "고친 뒤 같은 명령을 다시 실행하면 이미 된 단계는 건너뛴다."
  exit "$rc"
}

cleanup() {
  # 이 스크립트가 만든 임시 폴더만 지운다. 그 안의 gpg 홈 폴더가 띄운 데몬을 먼저 끝낸다.
  if [ -n "${TMPD}" ] && [ -d "${TMPD}" ]; then
    if [ -d "${TMPD}/gnupg" ] && command -v gpgconf >/dev/null 2>&1; then
      GNUPGHOME="${TMPD}/gnupg" gpgconf --kill all >/dev/null 2>&1 || true
    fi
    rm -rf -- "${TMPD}"
  fi
}
trap cleanup EXIT

usage() {
  cat <<'EOF'
와치독 월렛 설치 스크립트

  setup.sh plan <하위 명령> [인자]      할 일만 보인다(sudo 없이, 시스템을 바꾸지 않는다)
  sudo setup.sh base                    패키지, Go, Tailscale 설치와 방화벽
  sudo setup.sh tailscale               Tailscale 로그인과 operator 지정
  sudo setup.sh core <tar.gz> <SHA256SUMS>
                                        검증한 비트코인 코어를 메인넷 서비스로 설치
  sudo setup.sh wallet <mainnet|testnet4> <실행 파일>
                                        와치독 월렛 서비스 등록과 tailscale serve
  sudo setup.sh tor <mainnet|testnet4>  Tor 히든 서비스
  sudo setup.sh lan <mainnet|testnet4> <LAN 주소> <LAN 대역> <중계 실행 파일>
                                        LAN 주소의 HTTPS 중계(install.sh가 부른다)

  --yes    확인 질문을 건너뛴다
EOF
}

# ---------------------------------------------------------------------------
# 도움 함수
# ---------------------------------------------------------------------------

have() { command -v "$1" >/dev/null 2>&1; }

# 판 번호 a가 b 이상이면 0. 숫자와 점만 견준다(1.26.11 >= 1.26).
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

sha256_of() { sha256sum "$1" | awk '{print $1}'; }

now_stamp() { date '+%Y%m%d-%H%M%S'; }

is_root() { [ "$(id -u)" -eq 0 ]; }

as_user() { runuser -u "$WORK_USER" -- "$@"; }

# 바꾸기 전에 기존 파일의 사본을 남긴다. 지우지 않는다.
backup_file() {
  local f=$1 dest
  [ -e "$f" ] || return 0
  install -d -m 0700 -o root -g root "$BACKUP_DIR"
  dest="$BACKUP_DIR/$(basename "$f").$(now_stamp)"
  cp -a -- "$f" "$dest"
  say "  기존 파일의 사본: $dest"
}

# 파일 내용이 기대한 내용과 같으면 0
same_content() { [ -f "$1" ] && cmp -s -- "$1" "$2"; }

pkg_installed() { [ "$(dpkg-query -W -f='${Status}' "$1" 2>/dev/null || true)" = "install ok installed" ]; }

svc_active()  { systemctl is-active --quiet "$1" 2>/dev/null; }
svc_enabled() { systemctl is-enabled --quiet "$1" 2>/dev/null; }
unit_known()  { systemctl cat "$1" >/dev/null 2>&1; }

port_listening() { [ -n "$(ss -ltnH "sport = :$1" 2>/dev/null || true)" ]; }

# 키 파일(바이너리나 ASCII)의 주 키 지문이 기대한 하나뿐이면 0. 키를 키링에 들이지 않는다.
key_fpr_is() {
  local file=$1 want=$2 got gh
  gh="$TMPD/gnupg"; install -d -m 0700 "$gh"
  got=$(GNUPGHOME="$gh" gpg --batch --show-keys --with-colons "$file" 2>/dev/null \
        | awk -F: '$1=="pub"{p=1;next} $1=="fpr"&&p{print $10;p=0}') || return 1
  say "  받은 키의 주 키 지문: ${got:-없음}"
  say "  기대한 지문:          $want"
  [ "$got" = "$want" ]
}

fetch() { # url dest
  curl -fsSL --proto '=https' --tlsv1.2 -o "$2" "$1"
}

# ---------------------------------------------------------------------------
# 배포판과 계정
# ---------------------------------------------------------------------------

os_field() { ( . /etc/os-release 2>/dev/null && eval "printf '%s' \"\${$1:-}\"" ); }

detect_os() {
  if [ ! -r /etc/os-release ]; then
    OS_REASON="/etc/os-release가 없다(macOS나 다른 운영체제로 보인다)"; return 1
  fi
  OS_ID=$(os_field ID); OS_VERSION_ID=$(os_field VERSION_ID); OS_VERSION=$(os_field VERSION)
  OS_CODENAME=$(os_field VERSION_CODENAME); OS_PRETTY=$(os_field PRETTY_NAME)
  ARCH_UNAME=$(uname -m)
  case "$OS_ID" in
    ubuntu)
      # 우분투 LTS는 2년마다 짝수 해의 .04로 나온다(사실 근거 6-1). VERSION에 LTS가 있어야 한다.
      if ! [[ "$OS_VERSION_ID" =~ ^([0-9]{2})\.04$ ]] || [ $((10#${BASH_REMATCH[1]} % 2)) -ne 0 ] \
         || [ "$((10#${BASH_REMATCH[1]}))" -lt 22 ] || [[ "$OS_VERSION" != *LTS* ]]; then
        OS_REASON="우분투 ${OS_VERSION_ID}는 LTS가 아니거나 22.04보다 오래됐다"; return 1
      fi ;;
    debian)
      # 데비안 12(bookworm), 13(trixie)(사실 근거 6-2)
      case "$OS_VERSION_ID" in 12|13) ;; *) OS_REASON="데비안 ${OS_VERSION_ID:-판 모름}은 지원하지 않는다(12, 13만)"; return 1 ;; esac ;;
    *) OS_REASON="배포판 ${OS_ID:-모름}은 지원하지 않는다(우분투 LTS, 데비안 12, 13만)"; return 1 ;;
  esac
  [ -n "$OS_CODENAME" ] || { OS_REASON="VERSION_CODENAME을 읽지 못했다"; return 1; }
  have apt-get && have dpkg || { OS_REASON="apt-get이 없다"; return 1; }
  [ -d /run/systemd/system ] || { OS_REASON="systemd로 부팅하지 않았다"; return 1; }
  ARCH_DEB=$(dpkg --print-architecture)
  case "$ARCH_DEB/$ARCH_UNAME" in
    amd64/x86_64|arm64/aarch64) ;;
    *) OS_REASON="아키텍처 ${ARCH_DEB}(${ARCH_UNAME})는 지원하지 않는다(amd64, arm64만)"; return 1 ;;
  esac
  return 0
}

detect_user() {
  if [ "$MODE" = run ]; then
    is_root || die "sudo로 실행한다: sudo $0 $SUB ..."
    [ -n "${SUDO_USER:-}" ] && [ "${SUDO_USER}" != root ] \
      || die "root 계정으로 직접 실행하지 않는다. 작업 계정으로 로그인해 sudo로 실행한다."
    WORK_USER=$SUDO_USER
  else
    WORK_USER=${SUDO_USER:-$(id -un)}
  fi
  [[ "$WORK_USER" =~ ^[a-z_][a-z0-9_-]*$ ]] || die "작업 계정 이름 ${WORK_USER}를 이 스크립트가 다루지 못한다."
  WORK_GROUP=$(id -gn "$WORK_USER")
  if have getent; then WORK_HOME=$(getent passwd "$WORK_USER" | cut -d: -f6); else WORK_HOME=$HOME; fi
  [ -n "$WORK_HOME" ] && [ -d "$WORK_HOME" ] || die "작업 계정의 홈 폴더를 찾지 못했다."
  [[ "$WORK_HOME" =~ ^/[A-Za-z0-9._/-]+$ ]] || die "홈 폴더 경로 ${WORK_HOME}를 이 스크립트가 다루지 못한다."
}

# ---------------------------------------------------------------------------
# 기록
# ---------------------------------------------------------------------------

open_log() {
  local dir="$WORK_HOME/watchdog-install/logs"
  as_user mkdir -p -m 0700 "$dir"
  LOG="$dir/setup-$SUB-$(now_stamp).log"
  as_user sh -c 'umask 077 && : >> "$1"' sh "$LOG"
  [ -f "$LOG" ] && [ ! -L "$LOG" ] || die "기록 파일 $LOG 을 만들지 못했다."
  # 기록 파일은 작업 계정이 연다. root가 작업 계정의 홈 폴더에 직접 쓰지 않는다.
  exec > >(runuser -u "$WORK_USER" -- tee -a "$LOG") 2>&1
  say "기록: $LOG"
  say "시각: $(date '+%Y-%m-%d %H:%M:%S %z')"
  say "스크립트: setup.sh $SCRIPT_VERSION ($SUB)"
  say "배포판: $OS_PRETTY, 아키텍처 $ARCH_DEB"
  say "작업 계정: $WORK_USER"
}

# ---------------------------------------------------------------------------
# 단계 실행 틀
#   단계 이름 X마다 세 함수를 둔다.
#   X_desc   할 일을 한 줄로 출력한다. 아무것도 바꾸지 않는다.
#   X_check  0 이미 돼 있다, 1 할 일이 있다, 2 확인하지 못했다(root 필요 등),
#            3 건너뛴다(까닭은 SKIP_REASON). 아무것도 바꾸지 않는다.
#   X_do     실제로 한다.
# ---------------------------------------------------------------------------

check_step() {
  SKIP_REASON=""
  if "${1}_check"; then return 0; else return $?; fi
}

list_steps() {
  local i=0 id
  for id in "${STEPS[@]}"; do i=$((i+1)); say "  $i. $("${id}_desc")"; done
}

status_steps() {
  local i=0 n=${#STEPS[@]} id rc
  for id in "${STEPS[@]}"; do
    i=$((i+1))
    if check_step "$id"; then rc=0; else rc=$?; fi
    case $rc in
      0) say "  $i/$n 이미 돼 있다: $("${id}_desc")" ;;
      1) say "  $i/$n 할 일: $("${id}_desc")" ;;
      3) say "  $i/$n 건너뛴다: $("${id}_desc") (${SKIP_REASON})" ;;
      *) say "  $i/$n 확인하지 못함: $("${id}_desc") (${SKIP_REASON:-root가 필요하다})" ;;
    esac
  done
}

run_steps() {
  local i=0 n=${#STEPS[@]} id rc
  for id in "${STEPS[@]}"; do
    i=$((i+1))
    CURRENT_STEP=$id
    if check_step "$id"; then rc=0; else rc=$?; fi
    case $rc in
      0) say "[$i/$n] 이미 돼 있다: $("${id}_desc")"; N_ALREADY=$((N_ALREADY+1)) ;;
      3) say "[$i/$n] 건너뛴다: $("${id}_desc") (${SKIP_REASON})"; N_SKIP=$((N_SKIP+1)) ;;
      *) say "[$i/$n] 한다: $("${id}_desc")"
         "${id}_do"
         say "[$i/$n] 했다."; N_DONE=$((N_DONE+1)) ;;
    esac
  done
  CURRENT_STEP="기록"
}

confirm() {
  [ "$ASSUME_YES" -eq 1 ] && { say "--yes: 확인 질문을 건너뛴다."; return 0; }
  local ans=""
  sleep 1   # 기록용 tee가 앞의 목록을 화면에 다 쓰게 기다린다
  tty_ok || die "확인을 받을 터미널이 없다. 확인 없이 하려면 --yes를 붙인다."
  printf '위 일을 실행할까? 실행하려면 yes를 입력한다: ' > /dev/tty
  read -r ans < /dev/tty || true
  [ "$ans" = yes ] || { say "취소했다. 아무것도 바꾸지 않았다."; exit 0; }
}

# ===========================================================================
# base: 패키지, Tailscale, Go, 방화벽
# ===========================================================================

BASE_PKGS=(git jq curl gnupg ca-certificates ufw python3)
SSH_PORTS=""
UFW_ACTIVE_START=0

prepare_base() {
  [ "${#ARGS[@]}" -eq 0 ] || die "base는 인자를 받지 않는다."
  # SSH가 받는 포트를 세 곳에서 모은다: sshd 설정(sshd -T, root 필요), 우분투 24.04의 소켓 켜기
  # (ssh.socket의 Listen), 지금 sshd가 듣는 포트(ss, 프로세스 이름은 root만 보인다).
  # 하나도 찾지 못하면 22로 넘겨짚지 않는다. 실행할 때는 멈추고, 미리 보기는 «찾지 못함»으로 보인다.
  local p
  p=$( { sshd -T 2>/dev/null | awk '$1=="port"{print $2}';
         systemctl show -p Listen --value ssh.socket 2>/dev/null | grep -oE ':[0-9]+ ' | tr -d ': ';
         ss -ltnpH 2>/dev/null | awk '/"sshd"/{n=split($4,a,":"); print a[n]}'; } \
       | grep -E '^[0-9]+$' | sort -un | tr '\n' ' ' || true)
  SSH_PORTS=${p%" "}
  if [ -z "$SSH_PORTS" ]; then
    if [ "$MODE" = run ]; then die "SSH가 받는 포트를 찾지 못했다. 방화벽을 켜면 SSH가 끊길 수 있어 멈춘다."; fi
    SSH_PORTS="찾지 못함(root로 실행하면 찾는다)"
  fi
  if is_root && have ufw && ufw status 2>/dev/null | head -n 1 | grep -qx 'Status: active'; then UFW_ACTIVE_START=1; fi
  # 방화벽을 새로 켜면 SSH와 tailscale0 밖에서 들어오는 연결이 막힌다. 지금 밖에서 받는 포트를 보인다.
  local others o out=""
  others=$(ss -ltnH 2>/dev/null | awk '{print $4}' | grep -vE '^(127\.|\[::1\]|::1)' \
           | awk '{n=split($0,a,":"); print a[n]}' | grep -E '^[0-9]+$' | sort -un | tr '\n' ' ' || true)
  for o in $others; do case " $SSH_PORTS " in *" $o "*) ;; *) out="$out $o" ;; esac; done
  if [ -n "$out" ] && [ "$UFW_ACTIVE_START" -eq 0 ]; then
    warn "방화벽을 켜면 지금 밖에서 받는 이 포트들이 LAN에서 막힌다(tailscale0으로는 열린다):$out"
  fi
}

base_dpkg_desc() { echo "끊긴 패키지 설정을 마무리한다(dpkg --configure -a)"; }
base_dpkg_check() { [ -z "$(dpkg --audit 2>/dev/null)" ]; }
base_dpkg_do() { "${APT_ENV[@]}" dpkg --force-confdef --force-confold --configure -a; }

base_update_desc() { echo "배포판 저장소의 패키지 목록을 새로 받는다(apt-get update). 늘 한다"; }
base_update_check() { return 1; }
base_update_do() { "${APT_ENV[@]}" apt-get "${APT_LOCK[@]}" update; }

base_upgrade_desc() { echo "설치된 패키지를 올린다(apt-get upgrade. 패키지를 지우지 않는다. 보안 업데이트가 여기서 된다)"; }
base_upgrade_check() { ! apt-get -s upgrade 2>/dev/null | grep -q '^Inst '; }
base_upgrade_do() { "${APT_ENV[@]}" apt-get "${APT_OPTS[@]}" upgrade; }

base_pkgs_desc() { echo "배포판 저장소에서 ${BASE_PKGS[*]}를 설치한다"; }
base_pkgs_check() { local p; for p in "${BASE_PKGS[@]}"; do pkg_installed "$p" || return 1; done; }
base_pkgs_do() { "${APT_ENV[@]}" apt-get "${APT_OPTS[@]}" install "${BASE_PKGS[@]}"; }

ts_list_line() {
  echo "deb [signed-by=$TS_KEYRING] https://pkgs.tailscale.com/stable/$OS_ID $OS_CODENAME main"
}
base_tsrepo_desc() { echo "Tailscale 패키지 저장소를 더한다(서명 키 지문 $TS_KEY_FPR 대조, $TS_KEYRING, $TS_LIST)"; }
base_tsrepo_check() {
  if have tailscale && [ ! -f "$TS_LIST" ]; then
    SKIP_REASON="Tailscale이 이미 다른 방법으로 설치돼 있다. 그대로 둔다"; return 3
  fi
  if [ -f "$TS_LIST" ] && ! grep -Fqx "$(ts_list_line)" "$TS_LIST"; then
    SKIP_REASON="$TS_LIST 가 이 스크립트가 쓰는 줄과 다르다. 바꾸지 않는다"; return 3
  fi
  [ -f "$TS_KEYRING" ] && [ -f "$TS_LIST" ] || return 1
  have gpg || return 2
  key_fpr_is "$TS_KEYRING" "$TS_KEY_FPR" >/dev/null || { SKIP_REASON="$TS_KEYRING 의 지문이 다르다. 바꾸지 않는다"; return 3; }
}
base_tsrepo_do() {
  # Tailscale의 설치 스크립트(curl … | sh)를 쓰지 않고, pkgs.tailscale.com의 배포판별 안내대로
  # 키링과 저장소 줄을 둔다(사실 근거 6-7). 저장소 줄은 받지 않고 같은 꼴로 직접 쓴다.
  local url="https://pkgs.tailscale.com/stable/$OS_ID/$OS_CODENAME.noarmor.gpg"
  say "  키를 받는다: $url"
  fetch "$url" "$TMPD/tailscale.gpg"
  key_fpr_is "$TMPD/tailscale.gpg" "$TS_KEY_FPR" || die "Tailscale 서명 키의 지문이 다르다. 저장소를 더하지 않는다."
  [ ! -e "$TS_KEYRING" ] || backup_file "$TS_KEYRING"
  install -m 0644 -o root -g root "$TMPD/tailscale.gpg" "$TS_KEYRING"
  ts_list_line > "$TMPD/tailscale.list"
  [ ! -e "$TS_LIST" ] || backup_file "$TS_LIST"
  install -m 0644 -o root -g root "$TMPD/tailscale.list" "$TS_LIST"
  say "  저장소 줄: $(ts_list_line)"
}

base_tspkg_desc() { echo "Tailscale을 설치한다(apt-get install tailscale)"; }
base_tspkg_check() { have tailscale; }
base_tspkg_do() {
  "${APT_ENV[@]}" apt-get "${APT_LOCK[@]}" update
  "${APT_ENV[@]}" apt-get "${APT_OPTS[@]}" install tailscale
}

base_tsd_desc() { echo "tailscaled 서비스를 켜고 부팅 때도 저절로 켜지게 한다"; }
base_tsd_check() {
  if ! unit_known tailscaled.service; then
    if have tailscale; then SKIP_REASON="tailscaled 서비스가 없다(다른 방법으로 설치한 Tailscale로 보인다). 그대로 둔다"; return 3; fi
    return 1
  fi
  svc_active tailscaled && svc_enabled tailscaled
}
base_tsd_do() { systemctl enable --now tailscaled; }

go_installed_version() { /usr/local/go/bin/go version 2>/dev/null | awk '{print $3}' | sed 's/^go//'; }
base_go_desc() { echo "Go $GO_VERSION 공식 배포본(go.dev)을 받아 이 스크립트에 적은 해시와 대조하고 /usr/local/go에 푼다"; }
base_go_check() {
  local v; v=$(go_installed_version)
  [ -n "$v" ] && ver_ge "$v" "$GO_VERSION"
}
base_go_do() {
  local want file url got old
  case "$ARCH_DEB" in amd64) want=$GO_SHA256_AMD64 ;; arm64) want=$GO_SHA256_ARM64 ;; esac
  file="go$GO_VERSION.linux-$ARCH_DEB.tar.gz"
  url="https://go.dev/dl/$file"
  say "  받는다: $url"
  fetch "$url" "$TMPD/$file"
  got=$(sha256_of "$TMPD/$file")
  say "  받은 파일의 SHA-256: $got"
  say "  기대한 SHA-256:      $want"
  [ "$got" = "$want" ] || die "Go 배포본의 해시가 다르다. 설치하지 않는다."
  if [ -e /usr/local/go ]; then
    # 공식 안내는 rm -rf /usr/local/go 뒤에 풀라고 하지만, 지우지 않고 이름만 바꿔 둔다.
    old="/usr/local/go.old-$(go_installed_version || echo unknown)-$(now_stamp)"
    mv -- /usr/local/go "$old"
    say "  옛 Go를 옮겼다: $old"
  fi
  tar -C /usr/local -xzf "$TMPD/$file" --no-same-owner
  say "  설치한 판: $(/usr/local/go/bin/go version)"
}

profile_go_content() {
  cat <<'EOF'
# watchdog-install: setup.sh base가 만든 파일이다. 새 로그인부터 Go 공식 배포본이 PATH에 잡힌다.
# 배포판 저장소의 다른 go가 있어도 이쪽이 먼저 잡히게 앞에 둔다.
case ":$PATH:" in *:/usr/local/go/bin:*) ;; *) PATH="/usr/local/go/bin:$PATH" ;; esac
export PATH
EOF
}
base_goprofile_desc() { echo "$PROFILE_GO 에 Go 경로를 넣는다(새 로그인부터 go가 잡힌다)"; }
base_goprofile_check() { profile_go_content > "$TMPD/watchdog-go.sh"; same_content "$PROFILE_GO" "$TMPD/watchdog-go.sh"; }
base_goprofile_do() {
  if [ -e "$PROFILE_GO" ]; then backup_file "$PROFILE_GO"; fi
  profile_go_content > "$TMPD/watchdog-go.sh"
  install -m 0644 -o root -g root "$TMPD/watchdog-go.sh" "$PROFILE_GO"
}

# 방화벽 순서(SSH가 끊기지 않게):
#   1) SSH 포트와 tailscale0 허용 규칙을 먼저 더한다. ufw는 꺼져 있어도 규칙을 저장한다.
#   2) 규칙이 들어갔는지 다시 본 뒤에 기본 정책(들어오는 연결 거부, 나가는 연결 허용)을 두고 켠다.
#   1차 원고 29.4절은 «SSH를 여는 줄이 enable보다 앞에 있어야 한다»로 썼다. 이 판단은 두 출처에
#   없는 1차 원고의 판단이다(사실 근거 9절 «원고와 다른 곳»). Ubuntu 문서(사실 근거 9-7)는 ufw가
#   처음에 꺼져 있다는 것과 enable, allow 22를 싣지만 SSH를 먼저 열라는 경고는 없다. Tailscale 안내
#   (사실 근거 9-8)는 enable을 맨 앞에 두고 tailscale0을 허용한 뒤 공개 SSH 규칙(22/tcp)을 지워
#   SSH를 Tailscale로만 받게 한다. 그 안내는 공개 IP가 있는 클라우드 서버가 전제다. 이 책의 서버는
#   집 안 주소의 SSH로 시작하고 Tailscale 로그인(setup.sh tailscale)은 base 뒤에 하므로,
#   22/tcp를 지우지 않고 남긴다. tailscale0 허용은 Tailscale 안내대로 «없을 때만» 더한다.
#   방화벽이 이미 켜져 있으면 기본 정책을 바꾸지 않고 빠진 허용 규칙만 더한다.
ufw_wanted_rules() {
  local p
  for p in $SSH_PORTS; do echo "ufw allow $p/tcp"; done
  echo "ufw allow in on tailscale0"
}
firewalld_active() { svc_active firewalld; }

base_ufwrules_desc() { echo "방화벽 ufw에 SSH 포트($SSH_PORTS/tcp)와 tailscale0 인터페이스를 허용하는 규칙을 더한다(켜기 전에 먼저)"; }
base_ufwrules_check() {
  firewalld_active && { SKIP_REASON="firewalld가 켜져 있다. ufw를 건드리지 않는다"; return 3; }
  have ufw || return 1
  is_root || return 2
  local added r
  added=$(ufw show added 2>/dev/null) || return 2
  while IFS= read -r r; do
    printf '%s\n' "$added" | grep -Fqx "$r" && continue
    # 이미 켜져 있던 방화벽에는 규칙을 더하지 않는다(사람이 정한 SSH 범위를 넓히지 않는다).
    if [ "$UFW_ACTIVE_START" -eq 1 ]; then
      SKIP_REASON="방화벽이 이미 켜져 있다. 규칙을 더하지 않는다. 필요하면 사람이 더한다: $(ufw_wanted_rules | tr '\n' ',' | sed 's/,$//')"
      return 3
    fi
    return 1
  done < <(ufw_wanted_rules)
  return 0
}
base_ufwrules_do() {
  local p
  for p in $SSH_PORTS; do ufw allow "$p/tcp"; done
  # tailscale0 인터페이스는 Tailscale에 로그인하기 전에는 없을 수 있다. 규칙은 인터페이스 이름으로
  # 저장된다(확인 필요: 인터페이스가 없을 때 ufw가 규칙을 받는지).
  ufw allow in on tailscale0
}

base_ufwon_desc() { echo "ufw의 기본 정책을 들어오는 연결 거부, 나가는 연결 허용으로 두고 켠다(이미 켜져 있으면 정책을 바꾸지 않는다)"; }
base_ufwon_check() {
  firewalld_active && { SKIP_REASON="firewalld가 켜져 있다. ufw를 건드리지 않는다"; return 3; }
  have ufw || return 1
  is_root || return 2
  ufw status 2>/dev/null | head -n 1 | grep -qx 'Status: active'
}
base_ufwon_do() {
  # 가드: SSH 허용 규칙이 저장돼 있지 않으면 켜지 않는다.
  local added p
  added=$(ufw show added)
  for p in $SSH_PORTS; do
    printf '%s\n' "$added" | grep -Fqx "ufw allow $p/tcp" || die "SSH 포트 $p/tcp 허용 규칙이 없다. 방화벽을 켜지 않는다."
  done
  ufw default deny incoming
  ufw default allow outgoing
  # --force: 켤 때 «SSH 연결이 끊길 수 있다»는 질문(y|n)을 건너뛴다. 위 가드가 SSH 규칙을 확인했다.
  ufw --force enable
}

record_base() {
  say "기록: 판"
  say "  go: $(/usr/local/go/bin/go version 2>/dev/null || echo 없음)"
  say "  git: $(git --version 2>/dev/null || echo 없음)"
  say "  jq: $(jq --version 2>/dev/null || echo 없음)"
  say "  curl: $(curl --version 2>/dev/null | head -n 1 || echo 없음)"
  say "  gpg: $(gpg --version 2>/dev/null | head -n 1 || echo 없음)"
  say "  python3: $(python3 --version 2>/dev/null || echo 없음)"
  say "  tailscale: $(tailscale version 2>/dev/null | head -n 1 || echo 없음), tailscaled $(systemctl is-active tailscaled 2>/dev/null || true)"
  say "기록: 방화벽 상태(ufw status verbose)"
  if firewalld_active; then say "  firewalld가 켜져 있어 ufw를 건드리지 않았다."; else ufw status verbose 2>&1 | sed 's/^/  /' || true; fi
  if [ -f /var/run/reboot-required ]; then
    say "주의: 재부팅이 필요한 업데이트가 있다(/var/run/reboot-required). 재부팅은 사람이 sudo reboot으로 한다."
  fi
  say "알림: go는 새 로그인부터 잡힌다. 지금 창에서는 /usr/local/go/bin/go version으로 본다."
}

# ===========================================================================
# tailscale: 로그인과 operator
# ===========================================================================

TS_STATE_START=""
ts_state() { tailscale status --json 2>/dev/null | jq -r '.BackendState // empty' 2>/dev/null || true; }

prepare_tailscale() {
  [ "${#ARGS[@]}" -eq 0 ] || die "tailscale은 인자를 받지 않는다."
  have tailscale || die "tailscale이 없다. 먼저 setup.sh base를 실행한다."
  have jq || die "jq가 없다. 먼저 setup.sh base를 실행한다."
  svc_active tailscaled || die "tailscaled가 꺼져 있다. 먼저 setup.sh base를 실행한다."
  TS_STATE_START=$(ts_state)
  say "Tailscale 상태(시작할 때): ${TS_STATE_START:-모름}"
}
ts_preexisting() { case "$TS_STATE_START" in Running|Stopped|Starting) return 0 ;; *) return 1 ;; esac; }

ts_up_desc() { echo "tailscale up으로 이 서버를 Tailscale에 로그인시킨다(출력되는 로그인 주소를 노트북 브라우저로 연다. 로그인을 마칠 때까지 기다린다)"; }
ts_up_check() {
  [ "$(ts_state)" = Running ] && return 0
  if ts_preexisting; then SKIP_REASON="이미 설정된 Tailscale이 있다(상태 $TS_STATE_START). 바꾸지 않는다"; return 3; fi
  return 1
}
ts_mark="$STATE_DIR/tailscale-up"
ts_up_do() {
  say "  화면에 나오는 https://login.tailscale.com/… 주소를 노트북 브라우저로 열어 로그인한다."
  # 로그인 주소는 한 번 쓰는 인증 주소라 기록(에이전트가 읽는다)에 남기지 않고 화면에만 보인다.
  # 터미널이 없으면 주소가 표준 출력(기록)으로 가므로 실행하지 않고 멈춘다.
  tty_ok || die "터미널이 없어 Tailscale 로그인 주소를 화면에만 보일 수 없다. 터미널 창에서 sudo tailscale up을 직접 실행해 로그인한 뒤 이 명령을 다시 실행한다."
  tailscale up > /dev/tty 2>&1
  # 이 스크립트가 로그인시켰다는 표시. 다시 실행할 때 operator 지정을 이어서 하려고 둔다.
  install -d -m 0755 -o root -g root "$STATE_DIR"; date '+%F %T' > "$ts_mark"
  say "  상태: $(ts_state)"
}

ts_op_desc() { echo "작업 계정($WORK_USER)을 Tailscale operator로 지정한다(에이전트가 sudo 없이 tailscale status, tailscale serve status를 읽게)"; }
ts_op_check() {
  if ts_preexisting && [ ! -f "$ts_mark" ]; then SKIP_REASON="원래 있던 Tailscale 설정은 바꾸지 않는다"; return 3; fi
  is_root || return 2
  # 확인 필요: tailscale debug prefs의 출력에 OperatorUser가 있는지
  [ "$(tailscale debug prefs 2>/dev/null | jq -r '.OperatorUser // empty' 2>/dev/null || true)" = "$WORK_USER" ]
}
ts_op_do() { tailscale set --operator="$WORK_USER"; }

record_tailscale() {
  say "기록: Tailscale"
  tailscale status --json 2>/dev/null | jq '{BackendState, DNSName: .Self.DNSName, CertDomains, peers: ((.Peer // {}) | length)}' 2>&1 | sed 's/^/  /' || true
  say "다음에 사람이 할 일: 노트북과 휴대전화에 Tailscale 앱을 설치해 같은 계정으로 로그인하고,"
  say "  관리 화면에서 MagicDNS와 HTTPS 인증서를 켠다(인증서를 켜면 기기 이름이 공개 인증서 기록에 실린다)."
}

# ===========================================================================
# core: 검증한 비트코인 코어를 메인넷 서비스로
# ===========================================================================

CORE_TAR=""; CORE_SUMS=""; CORE_VER=""; CORE_DIR=""
CORE_STATE=""     # fresh 또는 ours
CORE_RESTART=0
CORE_UNIT_CHANGED=0
PASS_DIR=""; PASS_FILE=""; USER_CLI_CONF=""

core_foreign_reason() {
  # 이 스크립트가 설치하지 않은 노드의 흔적. 하나라도 있으면 아무것도 바꾸지 않는다.
  if unit_known bitcoind.service && ! grep -qs "$CORE_MARK" "$CORE_UNIT"; then
    echo "이 스크립트가 설치하지 않은 bitcoind 서비스가 있다"; return 0; fi
  if [ -e "$CORE_CONF" ] && ! grep -qs "$CORE_MARK" "$CORE_CONF"; then
    echo "이 스크립트가 만들지 않은 $CORE_CONF 이 있다"; return 0; fi
  if ! grep -qs "$CORE_MARK" "$CORE_UNIT"; then
    if port_listening 8332 || port_listening 8333; then
      echo "포트 8332나 8333을 이미 다른 프로그램(다른 메인넷 노드로 보인다)이 쓰고 있다"; return 0; fi
    # 인자는 보지 않고 프로세스 이름만 본다.
    if ps -C bitcoind -o pid= >/dev/null 2>&1; then
      echo "bitcoind 프로세스가 이미 돌고 있다(~/watchdog-testnet4의 testnet4 노드라면 멈춘 뒤 다시 실행한다)"; return 0; fi
    # 장부용 디스크를 따로 붙이면 새 ext4에 lost+found가 있다. 그것만 있는 폴더는 빈 폴더로 본다.
    if [ -d "$CORE_DATADIR" ] && [ -n "$(ls -A "$CORE_DATADIR" 2>/dev/null | grep -v '^lost+found$' || true)" ]; then
      echo "$CORE_DATADIR 에 이미 데이터가 있다"; return 0; fi
  fi
  return 1
}

prepare_core() {
  [ "${#ARGS[@]}" -eq 2 ] || die "core는 인자 둘을 받는다: <bitcoin-…-linux-gnu.tar.gz> <SHA256SUMS>"
  [ "$WORK_USER" != bitcoind ] || die "작업 계정 이름이 bitcoind다. 코어의 서비스 계정과 이름이 같으면 코어가 작업 계정으로 돈다. 다른 이름의 작업 계정으로 로그인해 실행한다."
  CORE_TAR=$(realpath -- "${ARGS[0]}" 2>/dev/null || true)
  CORE_SUMS=$(realpath -- "${ARGS[1]}" 2>/dev/null || true)
  [ -f "$CORE_TAR" ] || die "배포본 파일이 없다: ${ARGS[0]}"
  [ -f "$CORE_SUMS" ] || die "SHA256SUMS 파일이 없다: ${ARGS[1]}"
  local base expected got n reason
  base=$(basename "$CORE_TAR")
  # 릴리스 후보(rc)는 이 꼴에 맞지 않아 받지 않는다.
  [[ "$base" =~ ^bitcoin-([0-9]+)\.([0-9]+)(\.[0-9]+)?-(x86_64|aarch64)-linux-gnu\.tar\.gz$ ]] \
    || die "배포본 파일 이름이 bitcoin-<판>-<x86_64|aarch64>-linux-gnu.tar.gz 꼴이 아니다: $base"
  CORE_VER="${BASH_REMATCH[1]}.${BASH_REMATCH[2]}${BASH_REMATCH[3]}"
  [ "${BASH_REMATCH[4]}" = "$ARCH_UNAME" ] || die "배포본의 아키텍처(${BASH_REMATCH[4]})가 이 서버(${ARCH_UNAME})와 다르다."
  [ "${BASH_REMATCH[1]}" -ge "$CORE_MIN_MAJOR" ] || die "코어 $CORE_VER 은 최소 판(코어 $CORE_MIN_MAJOR)보다 낮다."

  # 해시를 한 번 더 대조한다. 서명 확인은 I03에서 사람이 판정했다.
  n=$(awk -v f="$base" '$2==f || $2=="*"f' "$CORE_SUMS" | wc -l | tr -d ' ')
  [ "$n" = 1 ] || die "SHA256SUMS에 $base 의 줄이 하나가 아니다($n줄)."
  expected=$(awk -v f="$base" '$2==f || $2=="*"f {print $1}' "$CORE_SUMS")
  got=$(sha256_of "$CORE_TAR")
  say "해시 대조: $base"
  say "  SHA256SUMS의 값:   $expected"
  say "  파일에서 계산한 값: $got"
  [ "$got" = "$expected" ] || die "해시가 다르다. 설치하지 않는다."
  say "  같다."

  if reason=$(core_foreign_reason); then
    die "$reason. 이 스크립트는 이미 있는 노드의 설정을 바꾸지 않는다. INSTALL.md I03의 «이미 코어가 설치돼 돌고 있는 경우»를 따른다."
  fi
  if grep -qs "$CORE_MARK" "$CORE_UNIT"; then CORE_STATE=ours; else CORE_STATE=fresh; fi
  if [ "$CORE_STATE" = ours ] && [ -x /usr/local/bin/bitcoind ]; then
    local inst
    inst=$(/usr/local/bin/bitcoind --version 2>/dev/null | head -n 1 | grep -oE 'v[0-9]+\.[0-9]+(\.[0-9]+)?' | head -n 1 | tr -d v || true)
    say "설치된 코어: ${inst:-모름}, 설치할 코어: $CORE_VER"
    if [ -n "$inst" ] && ! ver_ge "$CORE_VER" "$inst"; then
      die "설치할 판($CORE_VER)이 설치된 판($inst)보다 낮다. 판을 내리지 않는다."
    fi
  fi

  # 필요한 파일 셋만 임시 폴더에 푼다.
  CORE_DIR="$TMPD/core"; mkdir -p "$CORE_DIR"
  local top="bitcoin-$CORE_VER"
  tar -xzf "$CORE_TAR" -C "$CORE_DIR" --no-same-owner \
    "$top/bin/bitcoind" "$top/bin/bitcoin-cli" "$top/share/rpcauth/rpcauth.py" \
    || die "배포본에서 bin/bitcoind, bin/bitcoin-cli, share/rpcauth/rpcauth.py를 꺼내지 못했다(폴더 이름이 $top 이 아닐 수 있다. 확인 필요)."
  CORE_DIR="$CORE_DIR/$top"

  PASS_DIR="$WORK_HOME/.config/watchdog-wallet"
  PASS_FILE="$PASS_DIR/rpc-mainnet.pass"
  USER_CLI_CONF="$WORK_HOME/.bitcoin/bitcoin.conf"

  if [ "$CORE_STATE" = fresh ]; then
    local avail
    avail=$(df -Pk /var/lib | awk 'NR==2{print $4}')
    say "$CORE_DATADIR 이 놓일 파티션의 남은 공간: $((avail / 1024 / 1024))GiB"
    # 실습 기기 실측: 블록, 체인 상태, 블록 필터 인덱스의 합 859GiB(2026-11-27). 계속 늘어난다.
    if [ "$avail" -lt $((1000 * 1024 * 1024)) ]; then
      warn "남은 공간이 1000GiB보다 적다. 전체 장부를 다 받지 못할 수 있다(실측 859GiB, 계속 는다)."
    fi
  fi
}

core_bin_desc() { echo "검증한 배포본의 bitcoind, bitcoin-cli를 /usr/local/bin에 둔다(root 소유, 0755. 노드가 돌고 있으면 멈추고 바꾼다)"; }
core_bin_check() {
  [ -n "$CORE_DIR" ] || return 2
  [ -f /usr/local/bin/bitcoind ] && [ -f /usr/local/bin/bitcoin-cli ] || return 1
  [ "$(sha256_of /usr/local/bin/bitcoind)" = "$(sha256_of "$CORE_DIR/bin/bitcoind")" ] \
    && [ "$(sha256_of /usr/local/bin/bitcoin-cli)" = "$(sha256_of "$CORE_DIR/bin/bitcoin-cli")" ]
}
core_bin_do() {
  if svc_active bitcoind; then
    say "  노드를 멈춘다. 멈추는 데 몇 분 걸릴 수 있다(서비스 파일의 TimeoutStopSec=600)."
    systemctl stop bitcoind
    CORE_RESTART=1
  fi
  if [ "$CORE_STATE" = fresh ]; then
    [ ! -e /usr/local/bin/bitcoind ] || backup_file /usr/local/bin/bitcoind
    [ ! -e /usr/local/bin/bitcoin-cli ] || backup_file /usr/local/bin/bitcoin-cli
  fi
  install -m 0755 -o root -g root -t /usr/local/bin "$CORE_DIR/bin/bitcoind" "$CORE_DIR/bin/bitcoin-cli"
  say "  $(/usr/local/bin/bitcoind --version | head -n 1)"
}

core_user_desc() { echo "노드를 돌릴 서비스 계정 bitcoind(로그인하지 못하는 시스템 계정, 같은 이름의 그룹)를 만든다"; }
core_user_check() { id -u bitcoind >/dev/null 2>&1; }
core_user_do() {
  if getent group bitcoind >/dev/null; then
    useradd --system --gid bitcoind --no-create-home --shell /usr/sbin/nologin bitcoind
  else
    useradd --system --user-group --no-create-home --shell /usr/sbin/nologin bitcoind
  fi
  say "  $(id bitcoind)"
}

core_conf_content() { # $1: rpcauth 줄
  cat <<EOF
# $CORE_MARK: setup.sh core가 만든 파일이다. 이 줄을 지우지 않는다(다시 실행할 때 알아보는 표시다).
# 메인넷 아카이브 노드. 프루닝을 끄고 블록 필터 인덱스를 켠다. txindex는 쓰지 않는다.
# RPC는 이 서버 안(127.0.0.1:8332)에서만 받는다.
server=1
prune=0
blockfilterindex=1
txindex=0
rpcbind=127.0.0.1
rpcallowip=127.0.0.1
rpcport=8332
# 쿠키 파일을 bitcoind 그룹이 읽게 한다. 작업 계정이 그룹으로 bitcoin-cli를 쓴다.
rpccookieperms=group
# 와치독 월렛용 RPC 사용자. 비밀번호는 작업 계정의 0600 파일에만 있다.
$1
EOF
}
core_conf_desc() { echo "$CORE_CONF 을 만든다(프루닝 끔, blockfilterindex=1, txindex=0, RPC 127.0.0.1:8332, rpccookieperms=group, 와치독 월렛용 rpcauth 사용자 $CORE_RPC_USER). 비밀번호는 ~/.config/watchdog-wallet/rpc-mainnet.pass(작업 계정, 0600)에만 쓴다"; }
core_conf_check() {
  is_root || { [ -e "$CORE_CONF" ] || return 1; return 2; }
  [ -f "$CORE_CONF" ] && grep -qs "$CORE_MARK" "$CORE_CONF" && grep -q "^rpcauth=$CORE_RPC_USER:" "$CORE_CONF" \
    && [ -s "$PASS_FILE" ]
}
core_conf_do() {
  if [ -f "$CORE_CONF" ]; then
    # 표시가 있는 설정 파일은 이 스크립트가 만든 것이다. 비밀번호 파일만 없으면 비밀번호를 되살릴 길이 없다.
    die "$CORE_CONF 은 있는데 비밀번호 파일 $PASS_FILE 이 없다. 설정 파일을 바꾸지 않는다. 사람이 판단한다(setup-검토.md «저자가 정할 것»)."
  fi
  have python3 || die "python3가 없다. 먼저 setup.sh base를 실행한다."
  install -d -m 0710 -o root -g bitcoind "$CORE_CONF_DIR"
  # 코어 배포본의 rpcauth.py로 무작위 비밀번호와 rpcauth 줄을 만든다(1차 원고 12.2절, 사실 근거 6-20).
  # 출력은 화면에 내지 않고 변수로만 받는다. 비밀번호는 명령줄 인자로 넘기지 않는다.
  local out auth pw
  out=$(python3 "$CORE_DIR/share/rpcauth/rpcauth.py" "$CORE_RPC_USER")
  auth=$(printf '%s\n' "$out" | grep -E "^rpcauth=$CORE_RPC_USER:[0-9a-f]{32}\\\$[0-9a-f]{64}\$" || true)
  pw=$(printf '%s\n' "$out" | awk 'f{print; exit} /^Your password:/{f=1}')
  out=""
  [ -n "$auth" ] && [ -n "$pw" ] || die "rpcauth.py의 출력을 읽지 못했다(출력 꼴이 바뀌었을 수 있다. 확인 필요)."
  # 비밀번호 파일: 작업 계정이 표준 입력으로 받아 쓴다. 이미 있으면 지우지 않고 이름을 바꿔 둔다.
  printf '%s\n' "$pw" | as_user sh -c '
    umask 077
    [ -d "$1" ] || mkdir -p "$1"
    if [ -e "$2" ]; then mv -- "$2" "$2.old-$3"; fi
    cat > "$2.tmp" && mv -- "$2.tmp" "$2"
  ' sh "$PASS_DIR" "$PASS_FILE" "$(now_stamp)"
  pw=""
  core_conf_content "$auth" > "$TMPD/bitcoin.conf"
  auth=""
  install -m 0640 -o root -g bitcoind "$TMPD/bitcoin.conf" "$CORE_CONF"
  say "  비밀번호 파일: $PASS_FILE ($(stat -c '%a %U' "$PASS_FILE"))"
}

core_group_desc() { echo "작업 계정($WORK_USER)을 bitcoind 그룹에 넣는다(쿠키 파일을 읽게. 다음 로그인부터 적용된다)"; }
core_group_check() { id -nG "$WORK_USER" 2>/dev/null | tr ' ' '\n' | grep -qx bitcoind; }
core_group_do() { usermod -aG bitcoind "$WORK_USER"; }

user_cli_line="rpccookiefile=$CORE_DATADIR/.cookie"
core_cliconf_desc() { echo "작업 계정의 ~/.bitcoin/bitcoin.conf에 쿠키 위치($user_cli_line)를 적는다(인자 없는 bitcoin-cli가 메인넷 노드에 연결되게)"; }
core_cliconf_check() {
  [ -f "$USER_CLI_CONF" ] || return 1
  grep -Fqx "$user_cli_line" "$USER_CLI_CONF" && return 0
  SKIP_REASON="이미 있는 $USER_CLI_CONF 을 바꾸지 않는다. 인자 없는 bitcoin-cli가 메인넷 노드에 연결되지 않을 수 있다"; return 3
}
core_cliconf_do() {
  printf '%s\n' "# $CORE_MARK: setup.sh core가 만든 파일이다. 메인넷 노드의 쿠키 파일을 bitcoind 그룹으로 읽는다." \
    "$user_cli_line" | as_user sh -c 'umask 077; { [ -d "$1" ] || mkdir -p "$1"; } && cat > "$2"' sh "$(dirname "$USER_CLI_CONF")" "$USER_CLI_CONF"
}

find_template() { # 파일 이름
  local d
  for d in "$SCRIPT_DIR/deploy/systemd" "$SCRIPT_DIR/../deploy/systemd"; do
    if [ -f "$d/$1" ]; then echo "$d/$1"; return 0; fi
  done
  return 1
}

core_unit_desc() { echo "$CORE_UNIT 을 둔다(코어 v32.1 견본 기반 deploy/systemd/bitcoind.service. 설정 $CORE_CONF, 데이터 폴더 $CORE_DATADIR, 계정 bitcoind)"; }
core_unit_check() {
  local t; t=$(find_template bitcoind.service) || { SKIP_REASON="deploy/systemd/bitcoind.service를 찾지 못했다"; return 2; }
  same_content "$CORE_UNIT" "$t"
}
core_unit_do() {
  local t; t=$(find_template bitcoind.service) || die "deploy/systemd/bitcoind.service를 찾지 못했다(설치 키트에 deploy/가 있어야 한다)."
  [ ! -e "$CORE_UNIT" ] || backup_file "$CORE_UNIT"
  install -m 0644 -o root -g root "$t" "$CORE_UNIT"
  systemctl daemon-reload
  CORE_UNIT_CHANGED=1
}

core_start_desc() { echo "bitcoind 서비스를 켜고 부팅 때도 저절로 켜지게 한 뒤 쿠키 파일이 생기는지 본다(메인넷 초기 동기화가 시작된다)"; }
core_start_check() { [ "$CORE_RESTART" -eq 0 ] && [ "$CORE_UNIT_CHANGED" -eq 0 ] && svc_enabled bitcoind && svc_active bitcoind; }
core_start_do() {
  # 견본은 Type=notify, TimeoutStartSec=infinity라 시작을 기다리면 끝이 없을 수 있다.
  # --no-block으로 맡기고 쿠키 파일이 생기는지를 최대 5분 본다.
  say "  노드를 켠다."
  systemctl enable bitcoind
  if svc_active bitcoind; then systemctl --no-block restart bitcoind; else systemctl --no-block start bitcoind; fi
  local i
  for i in $(seq 1 300); do [ -e "$CORE_DATADIR/.cookie" ] && break; sleep 1; done
  [ -e "$CORE_DATADIR/.cookie" ] || warn "5분 안에 쿠키 파일이 생기지 않았다. journalctl -u bitcoind로 본다."
  say "  bitcoind: $(systemctl is-active bitcoind 2>/dev/null || true)"
}

record_core() {
  say "기록: bitcoin.conf 설정 줄(rpcauth 줄은 뺐다)"
  grep -v '^rpcauth=' "$CORE_CONF" 2>/dev/null | grep -v '^#' | sed 's/^/  /' || true
  say "  rpcauth 사용자: $(grep -c "^rpcauth=$CORE_RPC_USER:" "$CORE_CONF" 2>/dev/null || true)줄(값은 기록하지 않는다)"
  say "기록: 판과 서비스"
  say "  $(/usr/local/bin/bitcoind --version 2>/dev/null | head -n 1 || echo 'bitcoind 없음')"
  say "  bitcoind: $(systemctl is-active bitcoind 2>/dev/null || true), 부팅 때 $(systemctl is-enabled bitcoind 2>/dev/null || true)"
  say "  RPC 묶인 주소: $(ss -ltnH 'sport = :8332' 2>/dev/null | awk '{print $4}' | tr '\n' ' ')"
  say "  비밀번호 파일: $(stat -c '%a %U %n' "$PASS_FILE" 2>/dev/null || echo 없음)"
  say "  쿠키 파일: $(stat -c '%a %U:%G %n' "$CORE_DATADIR/.cookie" 2>/dev/null || echo 아직 없음)"
  say "  작업 계정의 그룹: $(id -nG "$WORK_USER")"
  say "  디스크: $(df -h "$CORE_DATADIR" 2>/dev/null | awk 'NR==2{print $4" 남음 ("$5" 사용)"}')"
  say "기록: getblockchaininfo(서비스 계정으로 조회)"
  runuser -u bitcoind -- /usr/local/bin/bitcoin-cli -datadir="$CORE_DATADIR" -conf="$CORE_CONF" -rpcwait -rpcwaittimeout=60 getblockchaininfo 2>&1 \
    | jq '{chain, blocks, headers, verificationprogress, initialblockdownload, pruned}' 2>&1 | sed 's/^/  /' || true
  say "알림: 작업 계정의 bitcoind 그룹은 다음 로그인부터 적용된다. SSH를 다시 접속한 뒤 bitcoin-cli getblockchaininfo가 된다."
  say "알림: RPC 비밀번호는 $PASS_FILE 에만 있다. 화면과 기록에는 남기지 않았다."
}

# ===========================================================================
# wallet: 와치독 월렛 서비스와 tailscale serve
# ===========================================================================

WL_NET=""; WL_BIN=""; WL_PORT=""; WL_HTTPS=""; WL_DATA=""; WL_RESTART=0; WL_CHANGED=0

prepare_wallet() {
  [ "${#ARGS[@]}" -eq 2 ] || die "wallet은 인자 둘을 받는다: <mainnet|testnet4> <실행 파일>"
  WL_NET=${ARGS[0]}
  case "$WL_NET" in
    mainnet) WL_PORT=8780; WL_HTTPS=443 ;;
    testnet4) WL_PORT=48780; WL_HTTPS=8443 ;;
    *) die "네트워크는 mainnet이나 testnet4다: $WL_NET" ;;
  esac
  WL_BIN=$(realpath -- "${ARGS[1]}" 2>/dev/null || true)
  [ -f "$WL_BIN" ] || die "실행 파일이 없다: ${ARGS[1]}"
  [ "$(head -c 4 "$WL_BIN" | od -An -tx1 | tr -d ' \n')" = 7f454c46 ] || die "리눅스 실행 파일(ELF)이 아니다: $WL_BIN"
  WL_DATA="$WORK_HOME/.local/share/watchdog-wallet/$WL_NET"
  local v
  # 넘겨받은 실행 파일은 root로 실행하지 않는다. 판만 작업 계정으로 본다.
  # 미리 보기에서는 넘겨받은 파일을 실행하지 않는다.
  if [ "$MODE" = run ]; then v=$(as_user timeout 10 "$WL_BIN" version 2>&1 || true); else v="(미리 보기에서는 실행하지 않는다)"; fi
  say "넘겨받은 실행 파일: $WL_BIN"
  say "  판: ${v:-읽지 못함}"
  say "  SHA-256: $(sha256_of "$WL_BIN")"
  find_template watchdog-wallet@.service >/dev/null || die "deploy/systemd/watchdog-wallet@.service를 찾지 못했다(설치 키트에 deploy/가 있어야 한다)."
  if port_listening "$WL_PORT" && ! svc_active "watchdog-wallet@$WL_NET"; then
    die "앱 포트 $WL_PORT 을 다른 프로그램이 쓰고 있다."
  fi
}

wl_unit_render() {
  # 틀의 __USER__를 작업 계정으로 바꾼다. 홈 폴더가 /home/<계정>이 아니면 ReadWritePaths를 그 홈 폴더로 바꾼다(PRD 6.12.3).
  local t; t=$(find_template watchdog-wallet@.service)
  awk -v u="$WORK_USER" -v h="$WORK_HOME" '
    { gsub(/__USER__/, u) }
    /^ReadWritePaths=/ && h != "/home/" u { $0 = "ReadWritePaths=" h "/.local/share/watchdog-wallet/%i" }
    { print }' "$t"
}

wl_bin_desc() { echo "와치독 월렛 실행 파일을 $WL_PREFIX/bin/watchdog-wallet에 둔다(폴더와 파일 root 소유, 0755. 서비스가 돌고 있으면 멈추고 바꾼다)"; }
wl_bin_check() { [ -f "$WL_PREFIX/bin/watchdog-wallet" ] && [ "$(sha256_of "$WL_PREFIX/bin/watchdog-wallet")" = "$(sha256_of "$WL_BIN")" ]; }
wl_bin_do() {
  if svc_active "watchdog-wallet@$WL_NET"; then systemctl stop "watchdog-wallet@$WL_NET"; WL_RESTART=1; fi
  install -d -m 0755 -o root -g root "$WL_PREFIX" "$WL_PREFIX/bin"
  # 옛 실행 파일의 사본은 되돌릴 때 이 명령에 다시 넘길 수 있다(INSTALL O4).
  [ ! -e "$WL_PREFIX/bin/watchdog-wallet" ] || backup_file "$WL_PREFIX/bin/watchdog-wallet"
  install -m 0755 -o root -g root "$WL_BIN" "$WL_PREFIX/bin/watchdog-wallet"
  WL_CHANGED=1
}

wl_unit_desc() { echo "$WL_UNIT 을 둔다(deploy/systemd/watchdog-wallet@.service의 __USER__를 $WORK_USER 로 바꾼 사본, root 소유 0644)"; }
wl_unit_check() { wl_unit_render > "$TMPD/watchdog-wallet@.service"; same_content "$WL_UNIT" "$TMPD/watchdog-wallet@.service"; }
wl_unit_do() {
  wl_unit_render > "$TMPD/watchdog-wallet@.service"
  [ ! -e "$WL_UNIT" ] || backup_file "$WL_UNIT"
  install -m 0644 -o root -g root "$TMPD/watchdog-wallet@.service" "$WL_UNIT"
  systemctl daemon-reload
  WL_CHANGED=1
}

wl_data_desc() { echo "데이터 폴더 ~/.local/share/watchdog-wallet/$WL_NET 를 작업 계정 소유 0700으로 만든다(서비스가 홈 폴더를 읽기 전용으로 보므로 미리 만든다)"; }
wl_data_check() {
  [ -d "$WL_DATA" ] || return 1
  local m; m=$(stat -c '%a %U' "$WL_DATA" 2>/dev/null || true)
  [ "$m" = "700 $WORK_USER" ] && return 0
  SKIP_REASON="이미 있는 폴더의 권한이 $m 이다. 바꾸지 않는다. 앱이 시작하지 않으면 chmod 700 $WL_DATA"; return 3
}
wl_data_do() { as_user mkdir -p -m 0700 "$WL_DATA"; }

wl_start_desc() { echo "watchdog-wallet@$WL_NET 서비스를 켜고 부팅 때도 저절로 켜지게 한다(실행 파일이나 서비스 파일을 바꿨으면 다시 시작한다)"; }
wl_start_check() { [ "$WL_CHANGED" -eq 0 ] && svc_enabled "watchdog-wallet@$WL_NET" && svc_active "watchdog-wallet@$WL_NET"; }
wl_start_do() {
  systemctl enable "watchdog-wallet@$WL_NET"
  if svc_active "watchdog-wallet@$WL_NET"; then systemctl restart "watchdog-wallet@$WL_NET"; else systemctl start "watchdog-wallet@$WL_NET"; fi
}

healthz_code() { curl -s -o /dev/null -m 5 -w '%{http_code}' "http://127.0.0.1:$WL_PORT/healthz" 2>/dev/null || true; }
wl_health_desc() { echo "http://127.0.0.1:$WL_PORT/healthz 가 200을 돌려줄 때까지 30초 기다린다"; }
wl_health_check() { [ "$(healthz_code)" = 200 ]; }
wl_health_do() {
  local i
  for i in $(seq 1 30); do [ "$(healthz_code)" = 200 ] && { say "  200"; return 0; }; sleep 1; done
  journalctl -u "watchdog-wallet@$WL_NET" -n 30 --no-pager 2>&1 | sed 's/^/  /' || true
  die "/healthz가 200을 돌려주지 않았다. 위 로그를 본다."
}

# HTTPS 포트의 설정: 없으면 빈 값, / 의 대상이 있으면 그 주소, 다른 경로만 있으면 «다른 경로».
# 확인 필요: serve status --json의 꼴
ts_serve_target() {
  tailscale serve status --json 2>/dev/null \
    | jq -r --arg p ":$WL_HTTPS" '[(.Web // {}) | to_entries[] | select(.key | endswith($p)) | .value.Handlers // {}] | if length == 0 then "" else (.[0]["/"].Proxy // "다른 경로") end' 2>/dev/null || true
}
wl_serve_desc() { echo "tailscale serve --bg --https=$WL_HTTPS http://127.0.0.1:$WL_PORT 로 tailnet 안의 HTTPS $WL_HTTPS 에 연결한다(funnel은 쓰지 않는다)"; }
wl_serve_check() {
  have tailscale || { SKIP_REASON="tailscale이 없다"; return 3; }
  [ "$(ts_state)" = Running ] || { SKIP_REASON="Tailscale에 로그인돼 있지 않다. setup.sh tailscale(I02)을 먼저 한다"; return 3; }
  local cur; cur=$(ts_serve_target)
  [ "$cur" = "http://127.0.0.1:$WL_PORT" ] && return 0
  [ -z "$cur" ] && return 1
  SKIP_REASON="HTTPS $WL_HTTPS 에 다른 설정($cur)이 있다. 바꾸지 않는다"; return 3
}
wl_serve_do() {
  say "  HTTPS 인증서가 꺼져 있으면 켜는 화면의 주소가 나온다. 그 주소를 노트북 브라우저로 연다(확인 필요)."
  tailscale serve --bg --https="$WL_HTTPS" "http://127.0.0.1:$WL_PORT"
}

record_wallet() {
  say "기록: 와치독 월렛"
  say "  판: $(as_user timeout 10 "$WL_PREFIX/bin/watchdog-wallet" version 2>&1 || true)"
  say "  서비스: $(systemctl is-active "watchdog-wallet@$WL_NET" 2>/dev/null || true), 부팅 때 $(systemctl is-enabled "watchdog-wallet@$WL_NET" 2>/dev/null || true)"
  say "  묶인 주소: $(ss -ltnH "sport = :$WL_PORT" 2>/dev/null | awk '{print $4}' | tr '\n' ' ')"
  say "  /healthz: $(healthz_code)"
  say "  데이터 폴더: $(stat -c '%a %U %n' "$WL_DATA" 2>/dev/null || echo 없음)"
  say "기록: tailscale serve status"
  tailscale serve status 2>&1 | sed 's/^/  /' || true
  say "기록: journalctl -u watchdog-wallet@$WL_NET -n 20"
  journalctl -u "watchdog-wallet@$WL_NET" -n 20 --no-pager 2>&1 | sed 's/^/  /' || true
}

# ===========================================================================
# tor: 히든 서비스
# ===========================================================================

TOR_NET=""; TOR_PORT=""; TOR_OLD_PORT=""; TOR_HSDIR=""; TOR_PRE=0; TOR_CHANGED=0; TOR_FILE=""; TOR_UPGRADE_FILE=""

prepare_tor() {
  [ "${#ARGS[@]}" -eq 1 ] || die "tor는 인자 하나를 받는다: <mainnet|testnet4>"
  TOR_NET=${ARGS[0]}
  # Tor 전용 포트는 앱 포트 + 1이다(PRD 6.9.3절). 앱 포트(8780, 48780)에 온 .onion 요청은 앱이 거부한다.
  case "$TOR_NET" in mainnet) TOR_OLD_PORT=8780 ;; testnet4) TOR_OLD_PORT=48780 ;; *) die "네트워크는 mainnet이나 testnet4다: $TOR_NET" ;; esac
  TOR_PORT=$((TOR_OLD_PORT + 1))
  TOR_HSDIR="/var/lib/tor/watchdog-wallet-$TOR_NET/"
  if have tor; then TOR_PRE=1; fi
  if grep -Eqs '^[[:space:]]*%include[[:space:]]+/etc/tor/torrc\.d' /etc/tor/torrc; then
    TOR_FILE="/etc/tor/torrc.d/watchdog-wallet-$TOR_NET.conf"
  else
    TOR_FILE="/etc/tor/torrc"
  fi
}
tor_lines() { printf '%s\n' "HiddenServiceDir $TOR_HSDIR" "HiddenServicePort 80 127.0.0.1:$TOR_PORT"; }
tor_sources_content() {
  # Tor Project «How to install Tor»의 tor.sources 항목 그대로(2026-11-29 열람). <DISTRIBUTION>에 코드명을 넣는다.
  cat <<EOF
Types: deb deb-src
URIs: https://deb.torproject.org/torproject.org/
Suites: $OS_CODENAME
Components: main
Signed-By: $TOR_KEYRING
EOF
}

tor_repo_desc() { echo "Tor Project 저장소를 더한다(서명 키 지문 $TOR_KEY_FPR 대조, $TOR_KEYRING, $TOR_SOURCES). 우분투 universe의 tor는 쓰지 않는다"; }
tor_repo_check() {
  [ "$TOR_PRE" -eq 1 ] && [ ! -f "$TOR_SOURCES" ] && { SKIP_REASON="Tor가 이미 설치돼 있다. 그대로 쓴다"; return 3; }
  tor_sources_content > "$TMPD/tor.sources"
  if [ -f "$TOR_SOURCES" ] && ! same_content "$TOR_SOURCES" "$TMPD/tor.sources"; then
    SKIP_REASON="$TOR_SOURCES 이 이 스크립트가 쓰는 내용과 다르다. 바꾸지 않는다"; return 3
  fi
  [ -f "$TOR_KEYRING" ] && [ -f "$TOR_SOURCES" ] || return 1
}
tor_repo_do() {
  local url="https://deb.torproject.org/torproject.org/$TOR_KEY_FPR.asc"
  say "  키를 받는다: $url"
  fetch "$url" "$TMPD/tor.asc"
  key_fpr_is "$TMPD/tor.asc" "$TOR_KEY_FPR" || die "Tor 서명 키의 지문이 다르다. 저장소를 더하지 않는다."
  GNUPGHOME="$TMPD/gnupg" gpg --batch --yes --dearmor -o "$TMPD/tor.gpg" "$TMPD/tor.asc"
  [ ! -e "$TOR_KEYRING" ] || backup_file "$TOR_KEYRING"
  install -m 0644 -o root -g root "$TMPD/tor.gpg" "$TOR_KEYRING"
  tor_sources_content > "$TMPD/tor.sources"
  [ ! -e "$TOR_SOURCES" ] || backup_file "$TOR_SOURCES"
  install -m 0644 -o root -g root "$TMPD/tor.sources" "$TOR_SOURCES"
}

tor_pkg_desc() { echo "tor와 deb.torproject.org-keyring을 설치한다"; }
tor_pkg_check() { have tor; }
tor_pkg_do() {
  "${APT_ENV[@]}" apt-get "${APT_LOCK[@]}" update
  "${APT_ENV[@]}" apt-get "${APT_OPTS[@]}" install tor deb.torproject.org-keyring
  # 설치하면서 torrc가 생기므로 넣을 파일을 다시 정한다.
  prepare_tor_file_again
}
prepare_tor_file_again() {
  if grep -Eqs '^[[:space:]]*%include[[:space:]]+/etc/tor/torrc\.d' /etc/tor/torrc; then
    TOR_FILE="/etc/tor/torrc.d/watchdog-wallet-$TOR_NET.conf"
  else
    TOR_FILE="/etc/tor/torrc"
  fi
}

tor_conf_has() { cat /etc/tor/torrc /etc/tor/torrc.d/* 2>/dev/null | grep -Fqx "$1"; }
tor_conf_desc() { echo "히든 서비스 두 줄(HiddenServiceDir $TOR_HSDIR, HiddenServicePort 80 127.0.0.1:$TOR_PORT)을 ${TOR_FILE:-/etc/tor/torrc}에 넣는다(torrc.d를 읽으면 그 폴더의 새 파일, 아니면 torrc 끝에 표시와 함께. 바꾸기 전 사본을 남긴다)"; }
tor_conf_check() {
  local l1 l2; l1="HiddenServiceDir $TOR_HSDIR"; l2="HiddenServicePort 80 127.0.0.1:$TOR_PORT"
  tor_conf_has "$l1" && tor_conf_has "$l2" && return 0
  if tor_conf_has "$l1"; then
    # 예전 판이 넣은 줄(앱 포트로 연결)이면 Tor 전용 포트로 바꾼다. 그 밖의 설정은 건드리지 않는다.
    TOR_UPGRADE_FILE=$(grep -lFx "HiddenServicePort 80 127.0.0.1:$TOR_OLD_PORT" /etc/tor/torrc /etc/tor/torrc.d/* 2>/dev/null | head -n 1)
    [ -n "$TOR_UPGRADE_FILE" ] && grep -Fq "$CORE_MARK" "$TOR_UPGRADE_FILE" && return 1
    TOR_UPGRADE_FILE=""
    SKIP_REASON="$TOR_HSDIR 에 다른 설정이 있다. 바꾸지 않는다(연결 줄은 $l2 여야 한다)"; return 3
  fi
  return 1
}
tor_conf_do() {
  if [ -n "$TOR_UPGRADE_FILE" ]; then
    backup_file "$TOR_UPGRADE_FILE"
    sed -i "s|^HiddenServicePort 80 127\.0\.0\.1:$TOR_OLD_PORT\$|HiddenServicePort 80 127.0.0.1:$TOR_PORT|" "$TOR_UPGRADE_FILE"
  elif [ "$TOR_FILE" = /etc/tor/torrc ]; then
    backup_file /etc/tor/torrc
    { echo ""; echo "# $CORE_MARK: setup.sh tor가 더한 줄($TOR_NET)"; tor_lines; } >> /etc/tor/torrc
  else
    { echo "# $CORE_MARK: setup.sh tor가 만든 파일($TOR_NET)"; tor_lines; } > "$TMPD/hs.conf"
    install -d -m 0755 -o root -g root "$(dirname "$TOR_FILE")"
    [ ! -e "$TOR_FILE" ] || backup_file "$TOR_FILE"
    install -m 0644 -o root -g root "$TMPD/hs.conf" "$TOR_FILE"
  fi
  TOR_CHANGED=1
  # 다시 시작하기 전에 설정을 검사한다. root로 돌리면 히든 서비스 폴더를 root 소유로 만들 수 있어
  # tor의 계정(debian-tor)으로 돌린다(확인 필요: 계정 이름과 --verify-config의 동작).
  if id -u debian-tor >/dev/null 2>&1; then
    runuser -u debian-tor -- tor --verify-config -f /etc/tor/torrc \
      || die "tor 설정 검사가 실패했다. tor를 다시 시작하지 않았다. 넣은 줄은 ${TOR_FILE}에 그대로 있다(사본은 $BACKUP_DIR)."
  else
    warn "debian-tor 계정이 없어 설정 검사를 건너뛴다."
  fi
}

tor_restart_desc() { echo "tor 서비스를 다시 시작해 설정을 읽힌다(이 서버의 다른 Tor 연결도 잠시 끊긴다)"; }
# 데비안 계열에서 tor.service는 묶음 서비스이고 실제 데몬은 tor@default다(확인 필요). 있으면 그쪽을 본다.
tor_daemon_unit() { if unit_known tor@default.service; then echo tor@default; else echo tor; fi; }
tor_restart_check() {
  # 메모리의 «바꿨다» 표시만 믿지 않는다. 앞 실행이 줄을 넣고 멈췄으면 hostname 파일이 아직 없다.
  [ "$TOR_CHANGED" -eq 0 ] || return 1
  is_root || return 2
  svc_active "$(tor_daemon_unit)" && [ -s "${TOR_HSDIR}hostname" ]
}
tor_restart_do() {
  systemctl enable tor
  systemctl restart tor
  sleep 2
  svc_active "$(tor_daemon_unit)" || die "$(tor_daemon_unit)가 켜지지 않았다. journalctl -u $(tor_daemon_unit) -n 30으로 본다."
}

tor_host_desc() { echo "${TOR_HSDIR}hostname 이 생길 때까지 30초 기다리고 onion 주소를 화면에만 보인다(기록에는 남기지 않는다)"; }
tor_host_check() { is_root || return 2; [ -s "${TOR_HSDIR}hostname" ]; }
tor_host_do() {
  local i
  for i in $(seq 1 30); do [ -s "${TOR_HSDIR}hostname" ] && return 0; sleep 1; done
  die "30초 안에 ${TOR_HSDIR}hostname 이 생기지 않았다. journalctl -u $(tor_daemon_unit) -n 30으로 본다."
}

record_tor() {
  say "기록: 히든 서비스 설정 두 줄(${TOR_FILE})"
  tor_lines | sed 's/^/  /'
  say "  tor: $(systemctl is-active tor 2>/dev/null || true), $(tor_daemon_unit): $(systemctl is-active "$(tor_daemon_unit)" 2>/dev/null || true), 부팅 때 $(systemctl is-enabled tor 2>/dev/null || true)"
  say "  hostname 파일: $( [ -s "${TOR_HSDIR}hostname" ] && echo 있음 || echo 없음)"
  if [ -s "${TOR_HSDIR}hostname" ]; then
    screen_only ""
    screen_only "onion 주소(기록에 남기지 않는다. 와치독 월렛 설정 화면의 Tor 칸에 넣는다):"
    screen_only "  $(cat "${TOR_HSDIR}hostname")"
    screen_only ""
  fi
  say "권고: 주소를 아는 누구나 로그인 화면을 열 수 있다. v3 클라이언트 인증(${TOR_HSDIR}authorized_clients/)을 걸기를 권한다."
}

# ===========================================================================
# lan: LAN 주소의 HTTPS 중계(tools/lan-proxy)
#   앱은 127.0.0.1에만 묶인다. 중계가 같은 포트 번호로 LAN 주소 하나를 열어 TLS를 끝내고
#   앱으로 넘긴다. 평문 http는 같은 주소의 https로 넘긴다. 인증서는 작업 계정이
#   install.sh(또는 watchdog-lan-proxy certs)로 미리 만든다.
# ===========================================================================

LAN_NET=""; LAN_IP=""; LAN_CIDR=""; LAN_BIN=""; LAN_PORT=""; LAN_CERTDIR=""; LAN_DATA=""
LAN_UNIT=""; LAN_CHANGED=0; LAN_WL_RESTART=0

prepare_lan() {
  [ "${#ARGS[@]}" -eq 4 ] || die "lan은 인자 넷을 받는다: <mainnet|testnet4> <LAN 주소> <LAN 대역> <중계 실행 파일>"
  LAN_NET=${ARGS[0]}
  case "$LAN_NET" in mainnet) LAN_PORT=8780 ;; testnet4) LAN_PORT=48780 ;; *) die "네트워크는 mainnet이나 testnet4다: $LAN_NET" ;; esac
  LAN_IP=${ARGS[1]}; LAN_CIDR=${ARGS[2]}
  [[ "$LAN_IP" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]] || die "LAN 주소가 IPv4 꼴이 아니다: $LAN_IP"
  [[ "$LAN_CIDR" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}/[0-9]{1,2}$ ]] || die "LAN 대역이 a.b.c.d/n 꼴이 아니다: $LAN_CIDR"
  case "$LAN_IP" in 127.*|0.*) die "LAN 주소로 루프백이나 0.0.0.0을 쓰지 않는다: $LAN_IP" ;; esac
  ip -4 -o addr show 2>/dev/null | awk '{print $4}' | cut -d/ -f1 | grep -Fx "$LAN_IP" >/dev/null \
    || die "이 서버에 $LAN_IP 주소가 없다."
  LAN_BIN=$(realpath -- "${ARGS[3]}" 2>/dev/null || true)
  [ -f "$LAN_BIN" ] || die "중계 실행 파일이 없다: ${ARGS[3]}"
  [ "$(head -c 4 "$LAN_BIN" | od -An -tx1 | tr -d ' \n')" = 7f454c46 ] || die "리눅스 실행 파일(ELF)이 아니다: $LAN_BIN"
  LAN_CERTDIR="$WORK_HOME/.config/watchdog-wallet/lan-tls"
  local f
  for f in ca.crt server.crt server.key; do
    [ -f "$LAN_CERTDIR/$f" ] || die "인증서 파일이 없다: $LAN_CERTDIR/$f (작업 계정으로 watchdog-lan-proxy certs -dir $LAN_CERTDIR -ip $LAN_IP)"
  done
  LAN_DATA="$WORK_HOME/.local/share/watchdog-wallet/$LAN_NET"
  [ -d "$LAN_DATA" ] || die "와치독 월렛 데이터 폴더가 없다($LAN_DATA). 먼저 setup.sh wallet $LAN_NET 을 실행한다."
  LAN_UNIT="/etc/systemd/system/watchdog-lan-proxy-$LAN_NET.service"
  find_template watchdog-lan-proxy.service >/dev/null || die "deploy/systemd/watchdog-lan-proxy.service를 찾지 못했다."
  say "넘겨받은 중계 실행 파일: $LAN_BIN"
  say "  SHA-256: $(sha256_of "$LAN_BIN")"
  if ! svc_active "watchdog-lan-proxy-$LAN_NET" \
     && ss -ltnH "sport = :$LAN_PORT" 2>/dev/null | awk '{print $4}' | grep -E "^($LAN_IP|0\.0\.0\.0|\*|\[::\]):$LAN_PORT\$" >/dev/null; then
    die "$LAN_IP:$LAN_PORT 을 다른 프로그램이 쓰고 있다."
  fi
}

lan_origin() { echo "https://$LAN_IP:$LAN_PORT"; }

lan_unit_render() {
  local t; t=$(find_template watchdog-lan-proxy.service)
  sed -e "s|__USER__|$WORK_USER|g" -e "s|__NET__|$LAN_NET|g" -e "s|__LISTEN__|$LAN_IP:$LAN_PORT|g" \
      -e "s|__PORT__|$LAN_PORT|g" -e "s|__CERTDIR__|$LAN_CERTDIR|g" "$t"
}

lan_bin_desc() { echo "중계 실행 파일을 $WL_PREFIX/bin/watchdog-lan-proxy에 둔다(root 소유, 0755. 서비스가 돌고 있으면 바꾼 뒤 다시 시작한다)"; }
lan_bin_check() { [ -f "$WL_PREFIX/bin/watchdog-lan-proxy" ] && [ "$(sha256_of "$WL_PREFIX/bin/watchdog-lan-proxy")" = "$(sha256_of "$LAN_BIN")" ]; }
lan_bin_do() {
  install -d -m 0755 -o root -g root "$WL_PREFIX" "$WL_PREFIX/bin"
  [ ! -e "$WL_PREFIX/bin/watchdog-lan-proxy" ] || backup_file "$WL_PREFIX/bin/watchdog-lan-proxy"
  install -m 0755 -o root -g root "$LAN_BIN" "$WL_PREFIX/bin/watchdog-lan-proxy"
  LAN_CHANGED=1
}

lan_env_desc() { echo "데이터 폴더의 watchdog.env에 WATCHDOG_TRUSTED_ORIGINS=$(lan_origin) 을 넣어 앱이 LAN 주소를 받게 한다(작업 계정 소유 0600. 앱이 돌고 있으면 다시 시작한다)"; }
lan_env_check() {
  [ -f "$LAN_DATA/watchdog.env" ] || return 1
  grep -E '^[[:space:]]*WATCHDOG_TRUSTED_ORIGINS[[:space:]]*=' "$LAN_DATA/watchdog.env" | tail -n 1 \
    | cut -d= -f2- | tr ',' '\n' | tr -d ' ' | grep -Fx "$(lan_origin)" >/dev/null
}
lan_env_do() {
  # 다른 줄은 그대로 두고 TRUSTED_ORIGINS 줄에 출처를 더한다. 옛 파일은 .old-<시각>으로 남긴다.
  as_user sh -c '
    umask 077
    f="$1/watchdog.env"; origin=$2; stamp=$3
    if [ -f "$f" ]; then cp -p -- "$f" "$f.old-$stamp"; fi
    cur=$( [ -f "$f" ] && grep -E "^[[:space:]]*WATCHDOG_TRUSTED_ORIGINS[[:space:]]*=" "$f" | tail -n 1 | cut -d= -f2- | tr -d " " || true)
    if [ -n "$cur" ]; then new="$cur,$origin"; else new=$origin; fi
    { [ -f "$f" ] && grep -vE "^[[:space:]]*WATCHDOG_TRUSTED_ORIGINS[[:space:]]*=" "$f" || true
      echo "WATCHDOG_TRUSTED_ORIGINS=$new"; } > "$f.tmp"
    mv -- "$f.tmp" "$f"
  ' sh "$LAN_DATA" "$(lan_origin)" "$(now_stamp)"
  if svc_active "watchdog-wallet@$LAN_NET"; then LAN_WL_RESTART=1; fi
}

lan_unit_desc() { echo "$LAN_UNIT 을 둔다($LAN_IP:$LAN_PORT → 127.0.0.1:$LAN_PORT, 작업 계정 $WORK_USER 로 돈다)"; }
lan_unit_check() { lan_unit_render > "$TMPD/lan.service"; same_content "$LAN_UNIT" "$TMPD/lan.service"; }
lan_unit_do() {
  lan_unit_render > "$TMPD/lan.service"
  [ ! -e "$LAN_UNIT" ] || backup_file "$LAN_UNIT"
  install -m 0644 -o root -g root "$TMPD/lan.service" "$LAN_UNIT"
  systemctl daemon-reload
  LAN_CHANGED=1
}

lan_start_desc() { echo "watchdog-lan-proxy-$LAN_NET 서비스를 켜고 부팅 때도 저절로 켜지게 한다(앱 설정을 바꿨으면 watchdog-wallet@$LAN_NET 도 다시 시작한다)"; }
lan_start_check() { [ "$LAN_CHANGED" -eq 0 ] && [ "$LAN_WL_RESTART" -eq 0 ] && svc_enabled "watchdog-lan-proxy-$LAN_NET" && svc_active "watchdog-lan-proxy-$LAN_NET"; }
lan_start_do() {
  if [ "$LAN_WL_RESTART" -eq 1 ]; then systemctl restart "watchdog-wallet@$LAN_NET"; fi
  systemctl enable "watchdog-lan-proxy-$LAN_NET"
  if svc_active "watchdog-lan-proxy-$LAN_NET"; then systemctl restart "watchdog-lan-proxy-$LAN_NET"; else systemctl start "watchdog-lan-proxy-$LAN_NET"; fi
}

lan_ufw_rule() { echo "ufw allow from $LAN_CIDR to $LAN_IP port $LAN_PORT proto tcp"; }
lan_ufw_desc() { echo "방화벽 ufw가 켜져 있으면 LAN 대역에서만 $LAN_IP:$LAN_PORT 을 연다($(lan_ufw_rule))"; }
lan_ufw_check() {
  firewalld_active && { SKIP_REASON="firewalld가 켜져 있다. 사람이 $LAN_PORT/tcp를 LAN 대역에만 연다"; return 3; }
  have ufw || { SKIP_REASON="ufw가 없다"; return 3; }
  is_root || return 2
  [ "$(ufw status 2>/dev/null | head -n 1)" = "Status: active" ] || { SKIP_REASON="ufw가 꺼져 있다"; return 3; }
  ufw show added 2>/dev/null | grep -F "$(lan_ufw_rule)" >/dev/null
}
lan_ufw_do() {
  # shellcheck disable=SC2046
  ufw $(lan_ufw_rule | cut -d' ' -f2-) comment "watchdog-wallet $LAN_NET LAN"
}

lan_code() { curl -s -o /dev/null -m 5 --cacert "$LAN_CERTDIR/ca.crt" -w '%{http_code}' "$(lan_origin)/healthz" 2>/dev/null || true; }
lan_health_desc() { echo "$(lan_origin)/healthz 가 로컬 CA로 검증한 HTTPS로 200을 돌려줄 때까지 30초 기다린다"; }
lan_health_check() { [ "$(lan_code)" = 200 ]; }
lan_health_do() {
  local i
  for i in $(seq 1 30); do [ "$(lan_code)" = 200 ] && { say "  200"; return 0; }; sleep 1; done
  journalctl -u "watchdog-lan-proxy-$LAN_NET" -n 30 --no-pager 2>&1 | sed 's/^/  /' || true
  die "$(lan_origin)/healthz 가 200을 돌려주지 않았다. 위 로그를 본다."
}

record_lan() {
  say "기록: LAN HTTPS 중계"
  say "  주소: $(lan_origin) (http://$LAN_IP:$LAN_PORT 은 https로 넘어간다)"
  say "  서비스: $(systemctl is-active "watchdog-lan-proxy-$LAN_NET" 2>/dev/null || true), 부팅 때 $(systemctl is-enabled "watchdog-lan-proxy-$LAN_NET" 2>/dev/null || true)"
  say "  묶인 주소: $(ss -ltnH "sport = :$LAN_PORT" 2>/dev/null | awk '{print $4}' | tr '\n' ' ')"
  say "  /healthz: $(lan_code)"
  say "  접속할 기기에 설치할 CA 인증서: $LAN_CERTDIR/ca.crt (ca.key는 서버 밖으로 꺼내지 않는다)"
}

# ===========================================================================
# 하위 명령 묶기
# ===========================================================================

# 미리 보기 목록에 보일 값. 인자가 맞지 않으면 자리표시를 둔다.
preview_vars() {
  SSH_PORTS="<SSH 포트>"
  WORK_USER="<작업 계정>"
  TOR_FILE="/etc/tor/torrc.d 또는 /etc/tor/torrc"
  case "$SUB" in
    wallet)
      WL_NET="${ARGS[0]:-<네트워크>}"
      case "$WL_NET" in mainnet) WL_PORT=8780; WL_HTTPS=443 ;; testnet4) WL_PORT=48780; WL_HTTPS=8443 ;; *) WL_PORT="<앱 포트>"; WL_HTTPS="<HTTPS 포트>" ;; esac ;;
    tor)
      TOR_NET="${ARGS[0]:-<네트워크>}"
      case "$TOR_NET" in mainnet) TOR_PORT=8780 ;; testnet4) TOR_PORT=48780 ;; *) TOR_PORT="<앱 포트>" ;; esac
      TOR_HSDIR="/var/lib/tor/watchdog-wallet-$TOR_NET/" ;;
    lan)
      LAN_NET="${ARGS[0]:-<네트워크>}"; LAN_IP="${ARGS[1]:-<LAN 주소>}"; LAN_CIDR="${ARGS[2]:-<LAN 대역>}"
      case "$LAN_NET" in mainnet) LAN_PORT=8780 ;; testnet4) LAN_PORT=48780 ;; *) LAN_PORT="<앱 포트>" ;; esac
      LAN_UNIT="/etc/systemd/system/watchdog-lan-proxy-$LAN_NET.service" ;;
  esac
}

set_steps() {
  case "$SUB" in
    base)      STEPS=(base_dpkg base_update base_upgrade base_pkgs base_tsrepo base_tspkg base_tsd base_go base_goprofile base_ufwrules base_ufwon) ;;
    tailscale) STEPS=(ts_up ts_op) ;;
    core)      STEPS=(core_bin core_user core_conf core_group core_cliconf core_unit core_start) ;;
    wallet)    STEPS=(wl_bin wl_unit wl_data wl_start wl_health wl_serve) ;;
    tor)       STEPS=(tor_repo tor_pkg tor_conf tor_restart tor_host) ;;
    lan)       STEPS=(lan_bin lan_env lan_unit lan_start lan_ufw lan_health) ;;
    *) usage; die "모르는 하위 명령: ${SUB:-없음}" ;;
  esac
}

main() {
  local a
  for a in "$@"; do
    case "$a" in
      --yes|-y) ASSUME_YES=1 ;;
      -h|--help|help) usage; exit 0 ;;
      *) ARGS+=("$a") ;;
    esac
  done
  [ "${#ARGS[@]}" -ge 1 ] || { usage; exit 1; }
  if [ "${ARGS[0]}" = plan ]; then
    MODE=plan
    [ "${#ARGS[@]}" -ge 2 ] || { usage; die "plan 뒤에 하위 명령을 쓴다."; }
    SUB=${ARGS[1]}; ARGS=("${ARGS[@]:2}")
  else
    MODE=run; SUB=${ARGS[0]}; ARGS=("${ARGS[@]:1}")
  fi
  set_steps

  if [ "$MODE" = plan ]; then
    say "setup.sh $SCRIPT_VERSION 미리 보기: $SUB ${ARGS[*]:-}"
    say "이 하위 명령이 하는 일(미리 보기는 시스템을 바꾸지 않는다):"
    preview_vars
    list_steps
    hr
  fi

  detect_os || die "지원하지 않는 배포판이다: $OS_REASON. 우분투 LTS(22.04 이후)나 데비안 12, 13의 amd64, arm64에서만 실행한다."
  detect_user
  TMPD=$(mktemp -d)

  if [ "$MODE" = run ]; then open_log; fi
  trap 'on_err $LINENO' ERR

  "prepare_$SUB"

  hr
  say "이 서버에서 $SUB 가 할 일:"
  status_steps
  hr
  if [ "$MODE" = plan ]; then
    say "미리 보기만 했다. 실행하려면 다른 터미널 창에서: sudo $0 $SUB ${ARGS[*]:-}"
    exit 0
  fi

  confirm
  run_steps
  hr
  "record_$SUB"
  hr
  say "결과: 완료 (한 일 $N_DONE, 이미 돼 있던 일 $N_ALREADY, 건너뛴 일 $N_SKIP)"
  say "기록 파일: $LOG"
}

main "$@"
