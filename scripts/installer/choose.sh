# shellcheck shell=bash
# 설치 방법, 네트워크, 노드, 접속 방식을 고른다. 고른 값은 다시 실행할 때 기본값으로 쓴다.

SEL_METHOD=""     # build(완성본을 소스에서 빌드해 설치) 또는 agent(에이전트와 처음부터 만들기)
SEL_NET=""        # testnet4 또는 mainnet
SEL_NODE=""       # existing(이미 도는 노드에 연결) 또는 new(설치하고 동기화를 기다린다)
SEL_ACCESS_TS=0; SEL_ACCESS_LAN=0
SEL_LAN_IP=""; SEL_LAN_CIDR=""

WD_CHOICE_FILE="$HOME/.config/watchdog-wallet/install.conf"

load_choices() {
  [ -f "$WD_CHOICE_FILE" ] || return 1
  local k v
  while IFS='=' read -r k v; do
    case "$k" in
      METHOD) SEL_METHOD=$v ;; NET) SEL_NET=$v ;;
      ACCESS_TS) SEL_ACCESS_TS=$v ;; ACCESS_LAN) SEL_ACCESS_LAN=$v ;;
      LAN_IP) SEL_LAN_IP=$v ;; LAN_CIDR) SEL_LAN_CIDR=$v ;;
    esac
  done < "$WD_CHOICE_FILE"
  case "$SEL_METHOD/$SEL_NET" in build/testnet4|build/mainnet|agent/testnet4|agent/mainnet) return 0 ;; esac
  return 1
}

save_choices() {
  [ "${DRY_RUN:-0}" -eq 1 ] && return 0
  ( umask 077; mkdir -p "$(dirname "$WD_CHOICE_FILE")"
    printf '%s\n' "METHOD=$SEL_METHOD" "NET=$SEL_NET" "ACCESS_TS=$SEL_ACCESS_TS" "ACCESS_LAN=$SEL_ACCESS_LAN" \
      "LAN_IP=$SEL_LAN_IP" "LAN_CIDR=$SEL_LAN_CIDR" > "$WD_CHOICE_FILE" )
}

method_label() { case "$1" in build) echo "완성된 와치독 월렛을 이 기기에 설치해 쓰기" ;; agent) echo "인공지능 에이전트와 처음부터 만들기" ;; esac; }
access_label() {
  local s=""
  [ "$SEL_ACCESS_TS" -eq 1 ] && s="Tailscale HTTPS"
  [ "$SEL_ACCESS_LAN" -eq 1 ] && s="${s:+$s, }LAN HTTPS($SEL_LAN_IP)"
  echo "${s:-서버 안에서만(SSH 포트 포워딩)}"
}

choose_all() {
  # start.sh 메뉴에서 방법을 이미 골랐으면 지난번 선택은 방법이 같을 때만 이어 쓴다.
  if load_choices && { [ -z "${PRESET_METHOD:-}" ] || [ "$SEL_METHOD" = "$PRESET_METHOD" ]; }; then
    title "지난번 선택"
    say "  방법: $(method_label "$SEL_METHOD"), 네트워크: $(net_label "$SEL_NET"), 접속: $(access_label)"
    ask_choice "지난번 선택으로 이어 갈까?" 1 "그대로 이어 간다" "처음부터 다시 고른다"
    if [ "$CHOICE" -eq 1 ]; then
      [ "$SEL_NET" = mainnet ] && confirm_mainnet
      choose_node
      return 0
    fi
  fi
  if [ -n "${PRESET_METHOD:-}" ]; then
    SEL_METHOD=$PRESET_METHOD
    title "2. 설치 방법"
    say "  시작 화면에서 고른 방법: $(method_label "$SEL_METHOD")"
  else
    choose_method
  fi
  choose_net
  choose_node
  choose_access
}

choose_method() {
  title "2. 설치 방법"
  ask_choice "어떻게 설치할까?" 1 \
    "$(method_label build) — 이 저장소의 소스를 빌드해 서비스로 등록한다" \
    "$(method_label agent) — 코딩 에이전트가 PRD와 로드맵대로 testnet4에서 만들고 전체 점검을 통과한 뒤 설치한다(몇 시간)"
  case "$CHOICE" in 1) SEL_METHOD=build ;; 2) SEL_METHOD=agent ;; esac
}

confirm_mainnet() {
  say ""
  warn "메인넷에서는 실제 비트코인이 움직인다. 쓰는 순서는 testnet4 리허설(docs/testnet4-리허설.md)을 마친 뒤 메인넷이다."
  say "  와치독 월렛은 있는 그대로 제공한다. 메인넷에서 오류나 실수로 생긴 손실의 책임은 쓰는 사람에게 있다(README, LICENSE)."
  ask_word "이해했고 메인넷에 설치하려면 «메인넷»이라고 입력한다:" "메인넷" || die "메인넷 설치를 그만뒀다."
}

choose_net() {
  title "3. 네트워크"
  ask_choice "어느 네트워크에 설치할까?" 1 \
    "testnet4 — 값이 없는 공개 시험망. Sparrow 시험 지갑으로 리허설할 때(노드 약 15GiB)" \
    "메인넷 — 실제 비트코인. testnet4 리허설을 마친 뒤(노드 약 1TB, 동기화 며칠)"
  case "$CHOICE" in 1) SEL_NET=testnet4 ;; 2) SEL_NET=mainnet; confirm_mainnet ;; esac
}

choose_node() {
  local addrs
  addrs=$(node_rpc_addrs "$SEL_NET" | join_addrs)
  title "노드: $(net_label "$SEL_NET")"
  if [ -n "$addrs" ]; then
    say "  이 서버에 $(net_label "$SEL_NET") 노드가 이미 돌고 있다(RPC $addrs). 그 노드에 연결한다."
    SEL_NODE=existing
    existing_node_verify "$SEL_NET"
  else
    SEL_NODE=new
    local need free where
    need=$(net_disk_need_gib "$SEL_NET")
    if [ "$SEL_NET" = mainnet ]; then free=$ENV_FREE_VARLIB; where=/var/lib; else free=$ENV_FREE_HOME; where="홈 폴더"; fi
    say "  $(net_label "$SEL_NET") 노드가 없다. 비트코인 코어를 받아 검증한 뒤 설치하고, 동기화가 끝날 때까지 기다린다."
    if [ "$free" -lt "$need" ]; then
      item_bad "$where 의 남은 공간 ${free}GiB < 권장 ${need}GiB"
      ask_choice "공간이 모자라다. 그래도 설치할까?" 2 "그래도 설치한다" "그만둔다"
      [ "$CHOICE" -eq 1 ] || die "디스크 공간을 늘린 뒤 다시 실행한다."
    else
      item_ok "$where 의 남은 공간 ${free}GiB (권장 ${need}GiB)"
    fi
    if [ "$SEL_NET" = mainnet ] && [ "$ENV_MEM_GIB" -lt 4 ]; then item_warn "메모리 ${ENV_MEM_GIB}GiB. 메인넷 초기 동기화가 오래 걸린다"; fi
  fi
}

choose_access() {
  title "4. 접속 방식"
  local lan_ok=1
  [ "${#ENV_LAN_ADDRS[@]}" -gt 0 ] || lan_ok=0
  ask_choice "휴대전화와 노트북에서 어떻게 열까?" 1 \
    "Tailscale HTTPS — 설계 기준. 집 밖에서도 tailnet 안에서만 열린다(Tailscale 계정 필요)" \
    "LAN HTTPS — 같은 공유기 안에서 https://<LAN 주소>:$(net_app_port "$SEL_NET") 로 연다(로컬 CA 인증서)" \
    "둘 다"
  SEL_ACCESS_TS=0; SEL_ACCESS_LAN=0
  case "$CHOICE" in 1) SEL_ACCESS_TS=1 ;; 2) SEL_ACCESS_LAN=1 ;; 3) SEL_ACCESS_TS=1; SEL_ACCESS_LAN=1 ;; esac
  if [ "$SEL_ACCESS_LAN" -eq 1 ]; then
    [ "$lan_ok" -eq 1 ] || die "LAN IPv4 주소를 찾지 못했다. Tailscale을 고른다."
    local opts=() a
    for a in "${ENV_LAN_ADDRS[@]}"; do opts+=("${a#* } (${a%% *})"); done
    if [ "${#opts[@]}" -eq 1 ]; then CHOICE=1; else ask_choice "어느 LAN 주소로 열까?" 1 "${opts[@]}"; fi
    a=${ENV_LAN_ADDRS[$((CHOICE-1))]#* }
    SEL_LAN_IP=${a%/*}
    SEL_LAN_CIDR=$(lan_network_cidr "$a")
    say "  LAN 주소 $SEL_LAN_IP, 방화벽은 $SEL_LAN_CIDR 에서만 연다."
  fi
}

# 192.168.0.10/24 → 192.168.0.0/24
lan_network_cidr() {
  local ip=${1%/*} len=${1#*/} a b c d n mask
  IFS=. read -r a b c d <<<"$ip"
  n=$(( (a<<24) | (b<<16) | (c<<8) | d ))
  mask=$(( len == 0 ? 0 : (0xFFFFFFFF << (32-len)) & 0xFFFFFFFF ))
  n=$(( n & mask ))
  echo "$(( (n>>24)&255 )).$(( (n>>16)&255 )).$(( (n>>8)&255 )).$(( n&255 ))/$len"
}
