# shellcheck shell=bash
# 설치 전 환경 검사. 읽기만 하고 아무것도 바꾸지 않는다. sudo를 쓰지 않는다.
# 결과는 ENV_* 변수에 담고, 판정은 고른 방법과 네트워크에 따라 plan.sh가 한다.

ENV_OS_OK=0; ENV_OS_PRETTY=""; ENV_OS_REASON=""; ENV_ARCH=""; ENV_UNAME_ARCH=""
ENV_CPUS=0; ENV_MEM_GIB=0; ENV_FREE_HOME=0; ENV_FREE_VARLIB=0
ENV_NET_OK=0; ENV_SUDO=0
ENV_MISSING_PKGS=()
ENV_GO=""; ENV_GO_VER=""
ENV_CORE_DIR=""; ENV_CORE_MAJOR=0; ENV_CORE_VER=""
ENV_TS=0; ENV_TS_STATE=""
ENV_UFW=""; ENV_LINGER=""
ENV_CLAUDE=""; ENV_GIT_USER=0
ENV_LAN_ADDRS=()   # "인터페이스 주소/접두사"

# 와치독 월렛 설치 프로그램이 필요로 하는 배포판 패키지(setup.sh base의 BASE_PKGS와 같다)
readonly WD_BASE_PKGS=(git jq curl gnupg ca-certificates ufw python3)

check_os() {
  local id ver version
  if [ ! -r /etc/os-release ]; then ENV_OS_REASON="/etc/os-release가 없다"; return; fi
  id=$(. /etc/os-release && printf '%s' "${ID:-}")
  ver=$(. /etc/os-release && printf '%s' "${VERSION_ID:-}")
  version=$(. /etc/os-release && printf '%s' "${VERSION:-}")
  ENV_OS_PRETTY=$(. /etc/os-release && printf '%s' "${PRETTY_NAME:-}")
  ENV_UNAME_ARCH=$(uname -m)
  ENV_ARCH=$(dpkg --print-architecture 2>/dev/null || echo "$ENV_UNAME_ARCH")
  case "$id" in
    ubuntu)
      if [[ "$ver" =~ ^([0-9]{2})\.04$ ]] && [ $((10#${BASH_REMATCH[1]} % 2)) -eq 0 ] \
         && [ "$((10#${BASH_REMATCH[1]}))" -ge 22 ] && [[ "$version" == *LTS* ]]; then :
      else ENV_OS_REASON="우분투 $ver 는 LTS가 아니거나 22.04보다 오래됐다"; return; fi ;;
    debian)
      case "$ver" in 12|13) ;; *) ENV_OS_REASON="데비안 ${ver:-판 모름}은 지원하지 않는다(12, 13만)"; return ;; esac ;;
    *) ENV_OS_REASON="배포판 ${id:-모름}은 지원하지 않는다(우분투 LTS, 데비안 12, 13만)"; return ;;
  esac
  have apt-get || { ENV_OS_REASON="apt-get이 없다"; return; }
  [ -d /run/systemd/system ] || { ENV_OS_REASON="systemd로 부팅하지 않았다"; return; }
  case "$ENV_ARCH/$ENV_UNAME_ARCH" in
    amd64/x86_64|arm64/aarch64) ;;
    *) ENV_OS_REASON="아키텍처 $ENV_ARCH 는 지원하지 않는다(amd64, arm64만)"; return ;;
  esac
  ENV_OS_OK=1
}

check_hw() {
  ENV_CPUS=$(nproc 2>/dev/null || echo 0)
  ENV_MEM_GIB=$(awk '/^MemTotal:/{printf "%.0f", $2/1024/1024}' /proc/meminfo 2>/dev/null || echo 0)
  ENV_FREE_HOME=$(free_gib "$HOME")
  ENV_FREE_VARLIB=$(free_gib /var/lib)
}

check_tools() {
  local p
  ENV_MISSING_PKGS=()
  for p in "${WD_BASE_PKGS[@]}"; do
    if [ "$(dpkg-query -W -f='${Status}' "$p" 2>/dev/null || true)" != "install ok installed" ]; then
      ENV_MISSING_PKGS+=("$p")
    fi
  done
  [ "$(curl -fsS -o /dev/null -m 8 -w '%{http_code}' https://github.com 2>/dev/null || true)" = 200 ] && ENV_NET_OK=1
  id -nG 2>/dev/null | tr ' ' '\n' | grep -xE 'sudo|wheel' >/dev/null && ENV_SUDO=1

  # Go: PATH, setup.sh가 까는 /usr/local/go, 사람이 홈 폴더에 푼 판
  local cand v best="" bestv=""
  for cand in "$(command -v go 2>/dev/null || true)" /usr/local/go/bin/go "$HOME"/.local/go/*/bin/go "$HOME"/go/bin/go; do
    [ -n "$cand" ] && [ -x "$cand" ] || continue
    v=$("$cand" version 2>/dev/null | awk '{print $3}' | sed 's/^go//')
    [ -n "$v" ] || continue
    if [ -z "$bestv" ] || ver_ge "$v" "$bestv"; then best=$cand; bestv=$v; fi
  done
  ENV_GO=$best; ENV_GO_VER=$bestv

  # 비트코인 코어: PATH, setup.sh core가 까는 /usr/local/bin, 흔한 압축 해제 위치
  local dir ver
  for dir in "$(dirname "$(command -v bitcoind 2>/dev/null || echo /nonexistent/x)")" /usr/local/bin \
             /opt/bitcoin-core/current/bin "$HOME/.local/bin"; do
    [ -x "$dir/bitcoind" ] && [ -x "$dir/bitcoin-cli" ] || continue
    ver=$("$dir/bitcoind" -version 2>/dev/null | head -n 1 | grep -oE 'v[0-9]+\.[0-9]+(\.[0-9]+)?' | head -n 1 | tr -d v)
    [ -n "$ver" ] || continue
    ENV_CORE_DIR=$dir; ENV_CORE_VER=$ver; ENV_CORE_MAJOR=${ver%%.*}
    break
  done

  ENV_CLAUDE=$(command -v claude 2>/dev/null || true)
  [ -z "$ENV_CLAUDE" ] && [ -x "$HOME/.local/bin/claude" ] && ENV_CLAUDE="$HOME/.local/bin/claude"
  [ -n "$(git config --global user.name 2>/dev/null)" ] && [ -n "$(git config --global user.email 2>/dev/null)" ] && ENV_GIT_USER=1
}

check_access() {
  if have tailscale; then
    ENV_TS=1
    ENV_TS_STATE=$(tailscale status --json 2>/dev/null | jq -r '.BackendState // empty' 2>/dev/null || true)
  fi
  # ufw 상태는 root만 읽는다. 서비스 상태로 짐작한다.
  ENV_UFW=$(systemctl is-active ufw 2>/dev/null || true)
  ENV_LINGER=$(loginctl show-user "$(id -un)" -p Linger --value 2>/dev/null || true)
  ENV_LAN_ADDRS=()
  local line
  while IFS= read -r line; do ENV_LAN_ADDRS+=("$line"); done < <(
    ip -4 -o addr show scope global 2>/dev/null \
      | awk '$2 !~ /^(tailscale|docker|br-|veth|virbr|lxc|cni|flannel|zt|tun|tap|wg)/ && $4 ~ /\// {print $2, $4}')
}

# 노드와 앱이 이미 도는지: 포트만 본다(프로세스 인자를 보지 않는다).
node_rpc_addrs() { port_addrs "$(net_rpc_port "$1")"; }

show_env() {
  title "1. 설치 전 환경 검사 (읽기만 한다)"
  say "  ${C_BOLD}하드웨어와 운영체제${C_RESET}"
  if [ "$ENV_OS_OK" -eq 1 ]; then item_ok "운영체제: $ENV_OS_PRETTY ($ENV_ARCH)"
  else item_bad "운영체제: ${ENV_OS_PRETTY:-모름} — $ENV_OS_REASON"; fi
  item_info "CPU ${ENV_CPUS}코어, 메모리 ${ENV_MEM_GIB}GiB"
  [ "$ENV_MEM_GIB" -lt 2 ] && item_warn "메모리가 2GiB보다 적다. 노드 초기 동기화가 매우 느리거나 실패할 수 있다"
  item_info "남은 디스크: 홈 폴더 ${ENV_FREE_HOME}GiB, /var/lib ${ENV_FREE_VARLIB}GiB (메인넷 노드는 /var/lib, testnet4 노드는 홈 폴더에 둔다)"

  say "  ${C_BOLD}도구${C_RESET}"
  if [ "${#ENV_MISSING_PKGS[@]}" -eq 0 ]; then item_ok "기본 패키지: ${WD_BASE_PKGS[*]}"
  else item_todo "기본 패키지 중 없는 것: ${ENV_MISSING_PKGS[*]} (자동 구성에서 설치)"; fi
  if [ -n "$ENV_GO_VER" ] && ver_ge "$ENV_GO_VER" "1.$WD_GO_MIN_MINOR"; then item_ok "Go $ENV_GO_VER ($ENV_GO)"
  elif [ -n "$ENV_GO_VER" ]; then item_todo "Go $ENV_GO_VER 는 낮다(1.$WD_GO_MIN_MINOR 이상, 자동 구성에서 설치)"
  else item_todo "Go 없음(자동 구성에서 설치)"; fi
  if [ -n "$ENV_CORE_DIR" ] && [ "$ENV_CORE_MAJOR" -ge "$WD_CORE_MIN_MAJOR" ]; then item_ok "비트코인 코어 v$ENV_CORE_VER ($ENV_CORE_DIR)"
  elif [ -n "$ENV_CORE_DIR" ]; then item_todo "비트코인 코어 v$ENV_CORE_VER 는 낮다(v$WD_CORE_MIN_MAJOR 이상)"
  else item_todo "비트코인 코어 실행 파일 없음(필요하면 받아서 서명과 해시를 검증한 뒤 설치)"; fi
  if [ "$ENV_NET_OK" -eq 1 ]; then item_ok "인터넷(github.com)"; else item_bad "인터넷: github.com에 연결하지 못했다"; fi
  if [ "$ENV_SUDO" -eq 1 ]; then item_ok "sudo 그룹"; else item_bad "이 계정이 sudo 그룹에 없다(시스템 구성은 sudo가 필요하다)"; fi

  say "  ${C_BOLD}비트코인 노드${C_RESET}"
  local n a
  for n in mainnet testnet4; do
    a=$(node_rpc_addrs "$n" | join_addrs)
    if [ -n "$a" ]; then item_info "$(net_label "$n") 노드가 돌고 있다(RPC $a)"
    else item_info "$(net_label "$n") 노드 없음(RPC $(net_rpc_port "$n") 비어 있음)"; fi
  done

  say "  ${C_BOLD}와치독 월렛${C_RESET}"
  for n in mainnet testnet4; do
    a=$(port_addrs "$(net_app_port "$n")" | join_addrs)
    if [ -n "$a" ]; then item_info "$(net_label "$n") 앱 포트 $(net_app_port "$n") 사용 중($a, 서비스 watchdog-wallet@$n: $(systemctl is-active "watchdog-wallet@$n" 2>/dev/null || true))"
    else item_info "$(net_label "$n") 앱 포트 $(net_app_port "$n") 비어 있음"; fi
  done

  say "  ${C_BOLD}접속${C_RESET}"
  if [ "$ENV_TS" -eq 1 ]; then item_info "Tailscale 설치됨(상태 ${ENV_TS_STATE:-읽지 못함})"; else item_info "Tailscale 없음"; fi
  item_info "방화벽 ufw: ${ENV_UFW:-모름}"
  if [ "${#ENV_LAN_ADDRS[@]}" -gt 0 ]; then item_info "LAN 주소: $(printf '%s, ' "${ENV_LAN_ADDRS[@]}" | sed 's/, $//')"
  else item_info "LAN IPv4 주소를 찾지 못했다"; fi

  say "  ${C_BOLD}에이전트로 만들 때만 필요${C_RESET}"
  if [ -n "$ENV_CLAUDE" ]; then item_info "코딩 에이전트: Claude Code ($ENV_CLAUDE)"; else item_info "코딩 에이전트: Claude Code 없음"; fi
  if [ "$ENV_GIT_USER" -eq 1 ]; then item_info "git 사용자 이름과 메일 있음"; else item_info "git 사용자 이름이나 메일 없음"; fi
}

run_env_check() {
  check_os
  check_hw
  check_tools
  check_access
  show_env
  [ "$ENV_OS_OK" -eq 1 ] || die "지원하지 않는 환경이다: $ENV_OS_REASON"
  [ "$ENV_NET_OK" -eq 1 ] || die "인터넷에 연결되지 않아 설치할 수 없다."
}

# start.sh 메뉴 1번과 ./install.sh --check: 검사하고 판정만 보인다. 멈추지 않고 읽기만 한다.
run_env_check_only() {
  local blockers=()
  check_os
  check_hw
  check_tools
  check_access
  show_env
  [ "$ENV_OS_OK" -eq 1 ] || blockers+=("운영체제: $ENV_OS_REASON")
  [ "$ENV_NET_OK" -eq 1 ] || blockers+=("인터넷: github.com에 연결되지 않는다")
  [ "$ENV_SUDO" -eq 1 ] || blockers+=("sudo 그룹: 이 계정을 sudo 그룹에 넣는다")
  title "판정"
  if [ "${#blockers[@]}" -eq 0 ]; then
    say "  ${C_GREEN}${C_BOLD}설치할 수 있다.${C_RESET} [ 구성 ] 줄은 설치할 때 자동으로 채운다."
    say "  다음: 시작 화면에서 2번(바로 설치) 또는 3번(LLM을 활용한 개발)을 고른다."
  else
    say "  ${C_RED}${C_BOLD}먼저 고칠 것이 있다.${C_RESET}"
    local b
    for b in "${blockers[@]}"; do say "  - $b"; done
    say "  고친 뒤 다시 검사한다. 이 검사는 시스템을 바꾸지 않았다."
  fi
}
