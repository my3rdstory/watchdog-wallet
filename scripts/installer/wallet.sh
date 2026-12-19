# shellcheck shell=bash
# 와치독 월렛 빌드와 서비스 등록, LAN HTTPS 중계.

WD_BIN=""      # 서비스로 등록할 실행 파일
WD_LAN_CERTDIR="$HOME/.config/watchdog-wallet/lan-tls"

# 지금 쓸 go. setup.sh base가 /usr/local/go에 설치했을 수 있으니 실행할 때 다시 찾는다.
go_cmd() {
  local c
  for c in /usr/local/go/bin/go "$ENV_GO" "$(command -v go 2>/dev/null || true)"; do
    [ -n "$c" ] && [ -x "$c" ] || continue
    ver_ge "$("$c" version | awk '{print $3}' | sed 's/^go//')" "1.$WD_GO_MIN_MINOR" && { echo "$c"; return 0; }
  done
  return 1
}

# 배포 빌드(prd/01 3.2절). $1: 저장소 폴더
wallet_build() {
  local src=$1 go ver
  go=$(go_cmd) || die "Go 1.$WD_GO_MIN_MINOR 이상을 찾지 못했다."
  ver=$(git -C "$src" describe --tags --always --dirty 2>/dev/null || echo dev)
  if [ -n "$(git -C "$src" status --porcelain --untracked-files=no 2>/dev/null)" ]; then
    warn "$src 에 커밋하지 않은 변경이 있다. 그 변경까지 빌드한다(판 $ver)."
  fi
  ( cd "$src" && CGO_ENABLED=0 "$go" build -trimpath -ldflags "-s -w -X main.version=$ver" -o bin/watchdog-wallet ./cmd/watchdog-wallet ) \
    || die "와치독 월렛 빌드가 실패했다."
  WD_BIN="$src/bin/watchdog-wallet"
  say "  빌드: $WD_BIN"
  say "  판: $("$WD_BIN" version 2>&1 | head -n 1)"
  say "  SHA-256: $(sha256sum "$WD_BIN" | awk '{print $1}')"
}

# 앱 포트를 다른 프로그램이 쓰면 setup.sh wallet이 멈춘다. 미리 알린다.
wallet_port_free_or_ours() {
  local net=$1 port; port=$(net_app_port "$net")
  port_listening "$port" || return 0
  systemctl is-active --quiet "watchdog-wallet@$net" 2>/dev/null && return 0
  return 1
}

lan_build_and_certs() {
  local ip=$1 go
  go=$(go_cmd) || die "Go 1.$WD_GO_MIN_MINOR 이상을 찾지 못했다."
  ( cd "$WD_REPO/tools/lan-proxy" && CGO_ENABLED=0 "$go" build -trimpath -ldflags "-s -w" -o "$WD_REPO/bin/watchdog-lan-proxy" . ) \
    || die "LAN 중계 빌드가 실패했다."
  say "  빌드: $WD_REPO/bin/watchdog-lan-proxy"
  "$WD_REPO/bin/watchdog-lan-proxy" certs -dir "$WD_LAN_CERTDIR" -ip "$ip" | sed 's/^/  /'
}

# tailscale serve에서 이 앱(127.0.0.1:<앱 포트>)에 연결된 HTTPS 포트. 없으면 빈 값.
ts_serve_port() {
  local port; port=$(net_app_port "$1")
  tailscale serve status --json 2>/dev/null \
    | jq -r --arg t "http://127.0.0.1:$port" '(.Web // {}) | to_entries[] | select(.value.Handlers["/"].Proxy == $t) | .key | sub(".*:"; "")' 2>/dev/null \
    | head -n 1 || true
}

# setup.sh wallet은 기본 HTTPS 포트(메인넷 443, testnet4 8443)에 다른 설정이 있으면 건너뛴다.
# 그때는 앱 포트와 같은 번호의 HTTPS 포트로 연결한다(예: https://<이름>:48780).
ts_serve_ensure() {
  local net=$1 port; port=$(net_app_port "$net")
  [ "$(tailscale status --json 2>/dev/null | jq -r '.BackendState // empty' 2>/dev/null)" = Running ] \
    || { warn "Tailscale에 로그인돼 있지 않아 HTTPS 주소를 연결하지 못했다."; return 0; }
  if [ -n "$(ts_serve_port "$net")" ]; then item_ok "Tailscale HTTPS 포트 $(ts_serve_port "$net") → 127.0.0.1:$port"; return 0; fi
  say "  기본 HTTPS 포트 $(net_https_port "$net")에 다른 설정이 있어 앱 포트와 같은 $port 로 연결한다."
  tailscale serve --bg --https="$port" "http://127.0.0.1:$port" >/dev/null 2>&1 \
    || sudo tailscale serve --bg --https="$port" "http://127.0.0.1:$port" >/dev/null \
    || { warn "tailscale serve --https=$port 에 실패했다."; return 0; }
  item_ok "Tailscale HTTPS 포트 $port → 127.0.0.1:$port"
}

# 끝에 보이는 접속 안내
show_finish() {
  local net=$1 port https tsname
  port=$(net_app_port "$net"); https=$(net_https_port "$net")
  title "설치를 마쳤다"
  say "  ${C_BOLD}접속 주소${C_RESET}"
  if [ "$SEL_ACCESS_TS" -eq 1 ]; then
    tsname=$(tailscale status --json 2>/dev/null | jq -r '.Self.DNSName // empty' 2>/dev/null | sed 's/\.$//' || true)
    https=$(ts_serve_port "$net"); https=${https:-$(net_https_port "$net")}
    if [ "$https" = 443 ]; then say "    Tailscale: https://${tsname:-<서버의 MagicDNS 이름>}/"
    else say "    Tailscale: https://${tsname:-<서버의 MagicDNS 이름>}:$https/"; fi
  fi
  if [ "$SEL_ACCESS_LAN" -eq 1 ]; then
    say "    LAN:       http://$SEL_LAN_IP:$port  (https://$SEL_LAN_IP:$port 로 넘어간다)"
    note "기기에 CA 인증서 $WD_LAN_CERTDIR/ca.crt 를 설치하면 경고가 사라지고 PWA 설치가 된다."
  fi
  say "    서버 안:   ssh -L $port:127.0.0.1:$port <계정>@<서버> 로 접속한 채 http://127.0.0.1:$port"
  say ""
  say "  ${C_BOLD}처음 열었을 때 할 일${C_RESET}"
  say "    1. 앱 비밀번호(12자 이상)를 직접 정한다. 이 비밀번호는 어디에도 적어 두지 않는다."
  say "       첫 화면의 «첫 실행 토큰»은 다른 터미널에서 cat ~/.local/share/watchdog-wallet/$net/setup-token 으로 읽어 넣는다."
  say "    2. 설정 → RPC 접속 정보에 아래 값을 넣는다."
  case "$SEL_NODE" in
    new)
      if [ "$net" = mainnet ]; then
        say "       호스트 127.0.0.1, 포트 8332, 사용자 watchdog"
        say "       비밀번호: 다른 터미널에서 cat ~/.config/watchdog-wallet/rpc-mainnet.pass"
      else
        say "       호스트 127.0.0.1, 포트 48332, 사용자 watchdog"
        say "       비밀번호: 다른 터미널에서 tail -n 1 $WD_T4_PASS"
      fi ;;
    existing)
      say "       호스트 127.0.0.1, 포트 $(net_rpc_port "$net")(노드 설정의 rpcport), 그 노드의 RPC 사용자와 비밀번호"
      say "       (쿠키 인증이면 인증 방식에서 쿠키 파일을 고르고 .cookie의 절대 경로를 넣는다)" ;;
  esac
  say "    3. 노드 상태 화면에서 체인 $(net_chain "$net")을 확인한 뒤 대시보드의 «계정 등록»으로 xpub를 넣는다."
  if [ "$net" = mainnet ]; then
    say ""
    warn "메인넷에서는 처음에 소액으로 입금과 전송을 한 번씩 확인한다. 입금 주소와 서명할 출력은 매번 하드월렛 화면과 대조한다."
  fi
}
