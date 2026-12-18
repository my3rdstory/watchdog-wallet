# shellcheck shell=bash
# 설치 프로그램의 첫 화면. 글자 그림은 figlet의 slant, smslant 글꼴로 만들어 그대로 넣었다
# (실행할 때 figlet이 없어도 된다). 터미널 폭이 좁으면 짧은 판을 보인다.

show_banner() {
  local cols
  cols=$(tput cols 2>/dev/null || echo "${COLUMNS:-80}")
  [[ "$cols" =~ ^[0-9]+$ ]] || cols=80
  [ -t 1 ] && [ "${WD_NO_CLEAR:-0}" -ne 1 ] && printf '\033[2J\033[H'

  if [ "$cols" -lt 64 ]; then
    printf '%s' "$C_ORANGE$C_BOLD"
    cat <<'EOF'
 ==============================
   W A T C H D O G   W A L L E T
 ==============================
EOF
    printf '%s' "$C_RESET"
  else
    printf '%s' "$C_ORANGE$C_BOLD"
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
    printf '%s' "$C_RESET"
  fi
  say ""
  say "  ${C_BOLD}와치독 월렛 설치 프로그램${C_RESET}  ${C_DIM}$(wd_version_line)${C_RESET}"
  say "  비트코인 코어 RPC만으로 도는 와치온리 지갑. 니모닉과 개인 키는 다루지 않는다."
  say "  ${C_DIM}설치 순서: 환경 검사 → 설치 방법 선택 → 네트워크 선택 → 할 일 확인 → 자동 구성과 설치${C_RESET}"
  say ""
  if [ "${DRY_RUN:-0}" -eq 1 ]; then
    say "  ${C_YELLOW}미리 보기 모드다. 검사와 선택만 하고 시스템은 바꾸지 않는다.${C_RESET}"
    say ""
  fi
}

wd_version_line() {
  local d
  d=$(git -C "$WD_REPO" describe --tags --always --dirty 2>/dev/null || true)
  [ -n "$d" ] && printf '저장소 %s' "$d" || printf '저장소 판 모름'
}
