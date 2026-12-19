#!/usr/bin/env bash
# 와치독 월렛 설치 프로그램
#
#   ./install.sh            환경 검사 → 설치 방법 → 네트워크 → 할 일 확인 → 자동 구성과 설치
#   ./install.sh --dry-run  검사와 선택만 하고 할 일과 setup.sh 미리 보기를 보인다(시스템을 바꾸지 않는다)
#   ./install.sh --check    설치 환경 검사만 하고 판정을 보인다(읽기만 한다)
#   ./install.sh --method build|agent  설치 방법을 미리 정하고 시작한다(start.sh 메뉴가 쓴다)
#
# 처음 쓰는 사람은 start.sh의 시작 화면에서 메뉴를 고른다.
#
# 작업 계정(sudo 그룹)으로 실행한다. root로 실행하지 않는다. 시스템을 바꾸는 일은
# scripts/setup.sh 하위 명령이 sudo로 하고, 그때마다 할 일을 보이고 yes를 받는다.
# 설치 방법은 둘이다.
#   1) 완성된 와치독 월렛을 이 기기에 설치해 쓰기: 이 저장소의 소스를 빌드해 서비스로 등록한다.
#   2) 인공지능 에이전트와 처음부터 만들기: 스타터 키트로 testnet4에서 만들고 전체 점검을 통과한 빌드를 설치한다.
# 네트워크는 testnet4와 메인넷 가운데 하나다. 노드가 없으면 설치하고 동기화를 기다린다.
set -Eeuo pipefail

WD_REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
readonly WD_REPO
DRY_RUN=0
CHECK_ONLY=0
PRESET_METHOD=""

while [ "$#" -gt 0 ]; do
  case "$1" in
    --dry-run|-n) DRY_RUN=1 ;;
    --check) CHECK_ONLY=1 ;;
    --method)
      case "${2:-}" in build|agent) PRESET_METHOD=$2; shift ;;
        *) echo "--method 뒤에는 build 또는 agent를 쓴다." >&2; exit 2 ;; esac ;;
    -h|--help) sed -n '2,17p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "모르는 인자: $1 (./install.sh --help)" >&2; exit 2 ;;
  esac
  shift
done

for f in lib banner check choose core wallet agent plan; do
  # shellcheck source=/dev/null
  . "$WD_REPO/scripts/installer/$f.sh"
done

if [ "$CHECK_ONLY" -eq 1 ]; then
  run_env_check_only
  exit 0
fi

[ "$(id -u)" -ne 0 ] || die "root로 실행하지 않는다. 작업 계정으로 로그인해 ./install.sh 로 실행한다(sudo는 필요할 때 묻는다)."
[ -f "$WD_REPO/scripts/setup.sh" ] && [ -d "$WD_REPO/cmd/watchdog-wallet" ] \
  || die "와치독 월렛 저장소를 클론한 폴더에서 실행한다(scripts/setup.sh, cmd/watchdog-wallet가 있어야 한다)."

trap 'printf "\n%s멈춤:%s 줄 %s에서 실패했다. 고친 뒤 ./install.sh 를 다시 실행하면 이미 된 일은 건너뛴다.\n" "$C_RED" "$C_RESET" "$LINENO"' ERR

show_banner
run_env_check

# 찾은 Go와 코어를 이 실행의 PATH에 더한다(로그인 셸이 아니어도 auto.sh, go build가 찾게).
for d in "$(dirname "${ENV_GO:-/nonexistent/go}")" "$ENV_CORE_DIR" "$HOME/.local/bin" /usr/local/go/bin; do
  [ -n "$d" ] && [ -d "$d" ] || continue
  case ":$PATH:" in *":$d:"*) ;; *) PATH="$PATH:$d" ;; esac
done
export PATH

choose_all
build_plan
show_plan
run_plan
save_choices

if [ "${DRY_RUN}" -eq 1 ]; then
  title "미리 보기를 마쳤다"
  say "  시스템은 바꾸지 않았다. 실제로 설치하려면 ./install.sh 를 --dry-run 없이 실행한다."
  exit 0
fi

case "$SEL_METHOD/${AGENT_PHASE:-}" in
  build/*|agent/ready) show_finish "$SEL_NET" ;;
  *) agent_next_hint ;;
esac
