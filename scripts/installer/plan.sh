# shellcheck shell=bash
# 검사 결과와 고른 값으로 할 일 목록을 짜고, 보이고, 확인받고, 실행한다.
# 단계 이름이 setup_로 시작하면 sudo로 setup.sh를 부르는 단계다(미리 보기에서는 setup.sh plan을 보인다).

PLAN_DESC=(); PLAN_FN=()
plan_add() { PLAN_DESC+=("$1"); PLAN_FN+=("$2"); }

# ---- 단계 함수 ------------------------------------------------------------
setup_base()      { run_setup base; }
setup_tailscale() { run_setup tailscale; }
setup_core()      { run_setup core "${CORE_TAR:-<검증한 코어 tar.gz>}" "${CORE_SUMS:-<SHA256SUMS>}"; mainnet_node_cli; }
setup_wallet()    { run_setup wallet "$SEL_NET" "${WD_BIN:-<빌드한 실행 파일>}"; }
setup_lan()       { run_setup lan "$SEL_NET" "$SEL_LAN_IP" "$SEL_LAN_CIDR" "$WD_REPO/bin/watchdog-lan-proxy"; }
step_core_fetch() { core_fetch_and_verify; }
step_core_user()  { core_install_user_bins; }
step_t4_node()    { t4_node_install; }
step_t4_linger()  { t4_linger; }
step_wait_sync()  { node_wait_sync "$SEL_NET"; }
step_build_repo() { wallet_build "$WD_REPO"; }
step_build_dev()  { wallet_build "$WD_DEV_REPO"; }
step_lan_certs()  { lan_build_and_certs "$SEL_LAN_IP"; }
step_ts_serve()   { ts_serve_ensure "$SEL_NET"; }
step_agent_kit()  { agent_fetch_kit; }
step_agent_check(){ agent_check; }
step_agent_build(){ agent_build_detached; }
step_agent_resume(){ agent_resume_detached; }
step_agent_test() { agent_test_detached; }
step_agent_review(){ agent_confirm_review; }

# ---- 목록 짜기 ------------------------------------------------------------
need_base() {
  [ "${#ENV_MISSING_PKGS[@]}" -gt 0 ] && return 0
  [ -z "$ENV_GO_VER" ] && return 0
  ver_ge "$ENV_GO_VER" "1.$WD_GO_MIN_MINOR" || return 0
  [ "$SEL_ACCESS_TS" -eq 1 ] && [ "$ENV_TS" -eq 0 ] && return 0
  return 1
}

plan_env() {
  if need_base; then
    plan_add "자동 환경 구성(sudo): 기본 패키지, Go, Tailscale 패키지, 방화벽 — setup.sh base" setup_base
  fi
  if [ "$SEL_ACCESS_TS" -eq 1 ] && [ "$ENV_TS_STATE" != Running ]; then
    plan_add "Tailscale 로그인(sudo, 브라우저로 로그인) — setup.sh tailscale" setup_tailscale
  fi
}

plan_node() {
  [ "$SEL_NODE" = new ] || return 0
  local need_fetch=0
  if [ "$SEL_NET" = mainnet ]; then need_fetch=1
  elif [ -z "$ENV_CORE_DIR" ] || [ "$ENV_CORE_MAJOR" -lt "$WD_CORE_MIN_MAJOR" ]; then need_fetch=1; fi
  if [ "$need_fetch" -eq 1 ]; then
    plan_add "비트코인 코어 가장 새 판을 받아 서명(guix.sigs)과 해시를 검증한다(사람이 판정)" step_core_fetch
  fi
  if [ "$SEL_NET" = mainnet ]; then
    plan_add "검증한 코어를 메인넷 서비스로 설치하고 동기화를 시작한다(sudo) — setup.sh core" setup_core
  else
    [ "$need_fetch" -eq 1 ] && plan_add "검증한 코어 실행 파일을 ~/.local/bin에 둔다(sudo 없이)" step_core_user
    plan_add "testnet4 노드를 ~/watchdog-testnet4에 만들고 사용자 서비스로 켠다(RPC 사용자 watchdog, 127.0.0.1:48332)" step_t4_node
    [ "$ENV_LINGER" = yes ] || plan_add "부팅 뒤에도 testnet4 노드가 돌게 한다(sudo loginctl enable-linger)" step_t4_linger
  fi
}

plan_wallet() {
  local src_step=$1
  plan_add "노드 동기화가 끝날 때까지 기다린다(Ctrl+C로 멈추고 나중에 이어 갈 수 있다)" step_wait_sync
  plan_add "와치독 월렛 배포 빌드를 만든다" "$src_step"
  plan_add "와치독 월렛을 서비스 watchdog-wallet@$SEL_NET 로 등록한다(sudo, 127.0.0.1:$(net_app_port "$SEL_NET")) — setup.sh wallet" setup_wallet
  if [ "$SEL_ACCESS_TS" -eq 1 ]; then
    plan_add "Tailscale HTTPS 주소를 확인한다(기본 $(net_https_port "$SEL_NET")에 다른 설정이 있으면 앱 포트 $(net_app_port "$SEL_NET")로 연결)" step_ts_serve
  fi
  if [ "$SEL_ACCESS_LAN" -eq 1 ]; then
    plan_add "LAN 중계를 빌드하고 로컬 CA와 $SEL_LAN_IP 의 서버 인증서를 만든다" step_lan_certs
    plan_add "LAN HTTPS 중계를 서비스로 켜고 방화벽을 $SEL_LAN_CIDR 에만 연다(sudo, $SEL_LAN_IP:$(net_app_port "$SEL_NET")) — setup.sh lan" setup_lan
  fi
}

plan_conflicts() {
  local port; port=$(net_app_port "$SEL_NET")
  # 미리 보기에서는 멈추지 않고 알리기만 한다.
  if [ "${DRY_RUN:-0}" -eq 1 ]; then die() { warn "$* (미리 보기라 이어서 보인다)"; }; fi
  if ! wallet_port_free_or_ours "$SEL_NET"; then
    die "앱 포트 $port 을 다른 프로그램이 쓰고 있다($(port_addrs "$port" | join_addrs)). 그 프로그램을 멈춘 뒤 다시 실행한다."
  fi
  if [ "$SEL_ACCESS_LAN" -eq 1 ] && ! systemctl is-active --quiet "watchdog-lan-proxy-$SEL_NET" 2>/dev/null \
     && port_addrs "$port" | grep -E "^($SEL_LAN_IP|0\.0\.0\.0|\*|\[::\]):$port\$" >/dev/null; then
    die "$SEL_LAN_IP:$port 을 다른 프로그램이 쓰고 있다. 그 프로그램을 멈춘 뒤 다시 실행한다."
  fi
  if [ "${DRY_RUN:-0}" -eq 1 ]; then die() { printf '%s멈춤:%s %s\n' "$C_RED" "$C_RESET" "$*"; exit 1; }; fi
}

build_plan() {
  PLAN_DESC=(); PLAN_FN=()
  if [ "$SEL_METHOD" = build ]; then
    plan_conflicts
    plan_env; plan_node; plan_wallet step_build_repo
    return
  fi
  agent_detect_phase
  case "$AGENT_PHASE" in
    new)
      plan_env; plan_node
      plan_add "이 저장소로 스타터 키트를 만들어 ~/watchdog-dev에 푼다(scripts/make-starter-kit.sh)" step_agent_kit
      plan_add "만들기 준비를 확인한다(scripts/auto.sh check)" step_agent_check
      plan_add "에이전트 만들기를 떼어 놓고 시작한다(scripts/auto.sh build --detach, 몇 시간)" step_agent_build
      plan_add "만드는 동안 노드 동기화를 기다린다(Ctrl+C로 멈춰도 만들기와 노드는 계속 돈다)" step_wait_sync ;;
    blocked)
      agent_show_status
      plan_add "멈춘 단계($AGENT_BLOCKED)를 사람의 말과 함께 이어 간다(scripts/auto.sh build --resume)" step_agent_resume ;;
    building)
      agent_show_status
      plan_add "만들기를 떼어 놓고 이어 간다(이미 돌고 있으면 그대로 둔다)" step_agent_build ;;
    testing)
      agent_show_status
      plan_add "전체 점검(S11)을 떼어 놓고 시작한다(scripts/auto.sh test --detach, 한 시간 넘게)" step_agent_test ;;
    failed)
      agent_show_status
      say "  전체 점검을 통과하지 않았다: $(tail -n 2 "$WD_DEV/check-runs/last.txt" 2>/dev/null | tr '\n' ' ')"
      plan_add "전체 점검을 다시 떼어 놓고 시작한다" step_agent_test ;;
    ready)
      plan_conflicts
      plan_add "사람이 검수했는지 확인한다(README «테스트할 것»)" step_agent_review
      plan_env; plan_node; plan_wallet step_build_dev ;;
  esac
}

# ---- 보이기, 확인, 실행 ---------------------------------------------------
show_plan() {
  title "5. 할 일"
  say "  방법: $(method_label "$SEL_METHOD")"
  say "  네트워크: $(net_label "$SEL_NET"), 노드: $( [ "$SEL_NODE" = new ] && echo "새로 설치" || echo "이미 도는 노드에 연결"), 접속: $(access_label)"
  [ "$SEL_METHOD" = agent ] && say "  에이전트 만들기 진행: $AGENT_PHASE"
  say ""
  local i
  for i in "${!PLAN_DESC[@]}"; do say "  $((i+1)). ${PLAN_DESC[$i]}"; done
  [ "${#PLAN_DESC[@]}" -gt 0 ] || say "  할 일이 없다."
  say ""
  note "sudo 단계는 setup.sh가 할 일을 다시 보이고 yes를 한 번 더 묻는다. 바꾸는 파일은 사본을 남기고 지우지 않는다."
}

run_plan() {
  local i n=${#PLAN_FN[@]} fn
  if [ "${DRY_RUN:-0}" -eq 0 ]; then
    ask_word "위 일을 할까? 하려면 yes를 입력한다:" yes || { say "그만뒀다. 아무것도 바꾸지 않았다."; exit 0; }
  fi
  title "6. 자동 구성과 설치"
  for i in "${!PLAN_FN[@]}"; do
    fn=${PLAN_FN[$i]}
    say ""
    say "${C_BOLD}[$((i+1))/$n] ${PLAN_DESC[$i]}${C_RESET}"
    if [ "${DRY_RUN:-0}" -eq 1 ]; then
      case "$fn" in setup_*) "$fn" ;; *) note "(미리 보기: 하지 않는다)" ;; esac
      continue
    fi
    "$fn"
  done
}
