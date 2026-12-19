# shellcheck shell=bash
# 비트코인 코어: 받아서 검증하기, 노드 설치(메인넷은 setup.sh core, testnet4는 sudo 없이 작업 계정),
# 이미 도는 노드의 조건 확인, 동기화 기다리기.

CORE_VER=""; CORE_TAR=""; CORE_SUMS=""
WD_CORE_HOME="$HOME/watchdog-install/core"
WD_T4_DIR="$HOME/watchdog-testnet4"
WD_T4_PASS="$HOME/.config/watchdog-wallet/rpc-testnet4.txt"
WD_T4_UNIT="$HOME/.config/systemd/user/watchdog-bitcoind-testnet4.service"

# 노드에 묻는 bitcoin-cli 명령(배열 NODE_CLI). 비밀값은 인자로 넘기지 않는다(설정 파일, 쿠키,
# 또는 NODE_PASSFILE의 마지막 줄을 표준 입력으로).
NODE_CLI=(); NODE_PASSFILE=""
node_call() {
  if [ -n "$NODE_PASSFILE" ]; then tail -n 1 "$NODE_PASSFILE" | "${NODE_CLI[@]}" -stdinrpcpass "$@"
  else "${NODE_CLI[@]}" "$@"; fi
}

core_bin_dir() {
  local d
  for d in "$ENV_CORE_DIR" /usr/local/bin "$HOME/.local/bin" /opt/bitcoin-core/current/bin; do
    [ -n "$d" ] && [ -x "$d/bitcoin-cli" ] && { echo "$d"; return 0; }
  done
  return 1
}

# ---------------------------------------------------------------------------
# 받기와 검증(INSTALL.md I03을 자동으로 한다. 판정은 사람이 한다)
# ---------------------------------------------------------------------------

core_latest_version() {
  curl -fsSL --proto '=https' -m 20 https://bitcoincore.org/bin/ 2>/dev/null \
    | grep -oE 'bitcoin-core-[0-9]+\.[0-9]+(\.[0-9]+)?/' | sed 's|bitcoin-core-||; s|/||' \
    | sort -V | tail -n 1
}

core_fetch_and_verify() {
  CORE_VER=$(core_latest_version)
  [ -n "$CORE_VER" ] || die "bitcoincore.org에서 가장 새 판을 읽지 못했다."
  [ "${CORE_VER%%.*}" -ge "$WD_CORE_MIN_MAJOR" ] || die "가장 새 판 $CORE_VER 이 최소 판(v$WD_CORE_MIN_MAJOR)보다 낮다."
  local base="bitcoin-$CORE_VER-$ENV_UNAME_ARCH-linux-gnu.tar.gz"
  local dir="$WD_CORE_HOME/$CORE_VER" url="https://bitcoincore.org/bin/bitcoin-core-$CORE_VER"
  say "  가장 새 릴리스: 비트코인 코어 $CORE_VER (릴리스 후보 제외)"
  mkdir -p -m 0700 "$dir"
  local f
  for f in "$base" SHA256SUMS SHA256SUMS.asc; do
    if [ -s "$dir/$f" ]; then say "  이미 받았다: $f"; continue; fi
    say "  받는다: $url/$f"
    curl -fsSL --proto '=https' --tlsv1.2 -o "$dir/$f.part" "$url/$f" && mv -- "$dir/$f.part" "$dir/$f" \
      || die "$f 를 받지 못했다."
  done

  # 서명자 공개 키: guix.sigs의 builder-keys만 받는다.
  local sigs="$WD_CORE_HOME/guix.sigs"
  if [ -d "$sigs/.git" ]; then
    git -C "$sigs" pull -q --ff-only || warn "guix.sigs를 새로 받지 못했다. 있는 키로 검증한다."
  else
    say "  서명자 공개 키를 받는다: https://github.com/bitcoin-core/guix.sigs (builder-keys)"
    git clone -q --depth 1 --filter=blob:none --sparse https://github.com/bitcoin-core/guix.sigs "$sigs" \
      && git -C "$sigs" sparse-checkout set builder-keys \
      || die "guix.sigs를 받지 못했다."
  fi

  local gh; gh=$(mktemp -d); chmod 700 "$gh"
  GNUPGHOME="$gh" gpg --batch --quiet --import "$sigs"/builder-keys/*.gpg >/dev/null 2>&1 || true
  # 서명마다 NEWSIG로 시작한다. GOODSIG(만료·폐기되지 않은 키의 좋은 서명) 바로 뒤의 VALIDSIG만 세고,
  # 같은 서명자(주 키 지문, VALIDSIG의 마지막 칸)는 한 번만 센다. 키 하나가 여러 번 서명해도 1개다.
  local status good=0 name="" fpr ok=0 lines=() line
  local -A seen=()
  status=$(GNUPGHOME="$gh" gpg --batch --status-fd 1 --verify "$dir/SHA256SUMS.asc" "$dir/SHA256SUMS" 2>/dev/null || true)
  while IFS= read -r line; do
    case "$line" in
      "[GNUPG:] NEWSIG"*) ok=0; name="" ;;
      "[GNUPG:] GOODSIG "*) ok=1; name=${line#\[GNUPG:\] GOODSIG * } ;;
      "[GNUPG:] EXPSIG "*|"[GNUPG:] EXPKEYSIG "*|"[GNUPG:] REVKEYSIG "*|"[GNUPG:] BADSIG "*|"[GNUPG:] ERRSIG "*) ok=0 ;;
      "[GNUPG:] VALIDSIG "*)
        [ "$ok" -eq 1 ] || continue
        fpr=$(awk '{print $NF}' <<<"$line")
        [[ "$fpr" =~ ^[0-9A-F]{40}$ ]] || continue
        [ -z "${seen[$fpr]:-}" ] || continue
        seen[$fpr]=1; good=$((good+1)); lines+=("$name  $fpr"); ok=0 ;;
    esac
  done <<<"$status"
  GNUPGHOME="$gh" gpgconf --kill all >/dev/null 2>&1 || true
  rm -rf -- "$gh"

  local sumline
  sumline=$(cd "$dir" && sha256sum --ignore-missing --check SHA256SUMS 2>/dev/null | grep -F "$base" || true)

  say ""
  say "  ${C_BOLD}검증 결과(사람이 판정한다)${C_RESET}"
  say "  좋은 서명(Good signature, 서로 다른 서명자) ${good}개:"
  local l; for l in "${lines[@]}"; do say "    $l"; done
  say "  해시: ${sumline:-SHA256SUMS에서 $base 의 줄을 찾지 못했다}"
  if [ "$good" -lt "$WD_MIN_GOOD_SIGS" ] || [ "$sumline" != "$base: OK" ]; then
    die "좋은 서명이 ${WD_MIN_GOOD_SIGS}개보다 적거나 해시가 맞지 않는다. 설치하지 않는다."
  fi
  note "서명자 이름과 키 지문이 알려진 코어 빌더인지 보고, 해시 줄이 OK인지 본다(gpg의 신뢰 경고는 판정에 쓰지 않는다)."
  ask_word "검증을 통과로 판정하면 yes를 입력한다:" yes || die "검증을 통과로 판정하지 않았다. 설치하지 않는다."
  CORE_TAR="$dir/$base"; CORE_SUMS="$dir/SHA256SUMS"
}

# 검증한 배포본의 bitcoind, bitcoin-cli를 작업 계정의 ~/.local/opt에 풀고 ~/.local/bin에 잇는다(sudo 없이).
core_install_user_bins() {
  local opt="$HOME/.local/opt" top="bitcoin-$CORE_VER" b
  mkdir -p "$opt" "$HOME/.local/bin"
  tar -xzf "$CORE_TAR" -C "$opt" --no-same-owner "$top/bin/bitcoind" "$top/bin/bitcoin-cli" \
    || die "배포본에서 bitcoind, bitcoin-cli를 꺼내지 못했다."
  for b in bitcoind bitcoin-cli; do
    if [ -e "$HOME/.local/bin/$b" ] && [ ! -L "$HOME/.local/bin/$b" ]; then
      warn "~/.local/bin/$b 이 이미 있다(링크가 아니다). 바꾸지 않는다."; continue
    fi
    ln -sfn "$opt/$top/bin/$b" "$HOME/.local/bin/$b"
  done
  ENV_CORE_DIR="$HOME/.local/bin"; ENV_CORE_VER=$CORE_VER; ENV_CORE_MAJOR=${CORE_VER%%.*}
  say "  $("$HOME/.local/bin/bitcoind" -version | head -n 1) → ~/.local/bin"
}

# ---------------------------------------------------------------------------
# testnet4 노드(docs/testnet4-리허설.md 1절과 같은 값. 작업 계정의 systemd 사용자 서비스로 돈다)
# ---------------------------------------------------------------------------

# rpcauth.py와 같은 꼴의 파일을 만든다. 비밀번호는 화면에 내지 않고 파일(0600)에만 쓴다.
make_rpcauth_file() {
  local out=$1
  ( umask 077; mkdir -p "$(dirname "$out")"
    python3 - "$out" <<'PY'
import hmac, secrets, sys
salt = secrets.token_hex(16)
pw = secrets.token_urlsafe(32)
h = hmac.new(salt.encode(), pw.encode(), "SHA256").hexdigest()
with open(sys.argv[1], "x") as f:
    f.write("String to be appended to bitcoin.conf:\n")
    f.write(f"rpcauth=watchdog:{salt}${h}\n")
    f.write("Your password:\n")
    f.write(pw + "\n")
PY
  )
}

t4_node_install() {
  local bin; bin=$(core_bin_dir) || die "bitcoind를 찾지 못했다."
  mkdir -p -m 0700 "$WD_T4_DIR"
  if [ ! -s "$WD_T4_PASS" ]; then
    make_rpcauth_file "$WD_T4_PASS"
    say "  RPC 사용자 watchdog을 만들었다. 비밀번호 파일: $WD_T4_PASS (0600, 마지막 줄)"
  else
    say "  이미 있는 RPC 비밀번호 파일을 쓴다: $WD_T4_PASS"
  fi
  if [ ! -f "$WD_T4_DIR/bitcoin.conf" ]; then
    ( umask 077
      { echo '# watchdog-install: install.sh가 만든 testnet4 노드 설정이다.'
        echo 'testnet4=1'; echo 'server=1'
        grep '^rpcauth=' "$WD_T4_PASS"
        printf '%s\n' prune=0 blockfilterindex=1 txindex=0 '' '[testnet4]' \
          rpcbind=127.0.0.1 rpcallowip=127.0.0.1 rpcport=48332
      } > "$WD_T4_DIR/bitcoin.conf" )
    say "  설정 파일: $WD_T4_DIR/bitcoin.conf (rpcauth 줄을 뺀 내용)"
    grep -v '^rpcauth=' "$WD_T4_DIR/bitcoin.conf" | sed 's/^/    /'
  else
    say "  이미 있는 설정 파일을 그대로 쓴다: $WD_T4_DIR/bitcoin.conf"
  fi
  mkdir -p "$(dirname "$WD_T4_UNIT")"
  cat > "$WD_T4_UNIT" <<EOF
# watchdog-install: install.sh가 만든 testnet4 노드 서비스다(작업 계정의 systemd 사용자 서비스).
[Unit]
Description=Bitcoin Core testnet4 node for Watchdog Wallet

[Service]
ExecStart=$bin/bitcoind -testnet4 -datadir=%h/watchdog-testnet4 -conf=%h/watchdog-testnet4/bitcoin.conf
Restart=on-failure
RestartSec=10
TimeoutStopSec=600

[Install]
WantedBy=default.target
EOF
  systemctl --user daemon-reload
  systemctl --user enable --now watchdog-bitcoind-testnet4.service
  say "  서비스: watchdog-bitcoind-testnet4 ($(systemctl --user is-active watchdog-bitcoind-testnet4 2>/dev/null || true))"
  NODE_CLI=("$bin/bitcoin-cli" -testnet4 "-datadir=$WD_T4_DIR" "-conf=$WD_T4_DIR/bitcoin.conf")
}

# setup.sh core가 설치한 메인넷 노드에 붙는다. 작업 계정의 bitcoind 그룹은 다시 로그인해야
# 쿠키에 적용되므로, 와치독 월렛용 RPC 사용자와 비밀번호 파일로 붙는다.
mainnet_node_cli() {
  NODE_CLI=(/usr/local/bin/bitcoin-cli -rpcconnect=127.0.0.1 -rpcport=8332 -rpcuser=watchdog)
  NODE_PASSFILE="$HOME/.config/watchdog-wallet/rpc-mainnet.pass"
}

# 부팅 뒤 로그인하지 않아도 사용자 서비스가 돌게 한다(sudo 한 번).
t4_linger() {
  [ "$ENV_LINGER" = yes ] && return 0
  run "부팅 뒤 로그인 없이도 testnet4 노드가 돌게 한다(loginctl enable-linger)" sudo loginctl enable-linger "$(id -un)"
}

# ---------------------------------------------------------------------------
# 이미 도는 노드: 조건 확인(읽기만)
# ---------------------------------------------------------------------------

# 노드에 붙는 bitcoin-cli 인자를 찾는다. 기본 위치부터 해 보고, 안 되면 사람에게 데이터 폴더를 묻는다.
# try_node_cli <체인> <bitcoin-cli 인자...>: 응답하고 체인이 맞으면 NODE_CLI에 두고 0.
try_node_cli() {
  local want=$1; shift
  local got
  got=$("$@" getblockchaininfo 2>/dev/null | jq -r '.chain // empty' 2>/dev/null || true)
  [ "$got" = "$want" ] || return 1
  NODE_CLI=("$@")
}

# node_datadir_guess <망>: RPC 포트에서 듣는 bitcoind가 잡은 .lock 파일로 데이터 폴더를 짐작한다.
# 명령줄은 읽지 않는다(/proc/<pid>/fd의 링크만 본다). 같은 계정이 돌리는 노드일 때만 찾는다.
node_datadir_guess() {
  local pid f d
  pid=$(port_pid "$(net_rpc_port "$1")")
  [ -n "$pid" ] || return 1
  for f in /proc/"$pid"/fd/*; do
    d=$(readlink "$f" 2>/dev/null) || continue
    case "$d" in */blocks/.lock|*/chainstate/*) continue ;; */.lock) d=${d%/.lock} ;; *) continue ;; esac
    # 메인넷이 아니면 코어는 데이터 폴더 아래 망 이름 폴더(testnet4 등)에 잠금을 둔다.
    case "${d##*/}" in testnet4|testnet3|signet) d=${d%/*} ;; esac
    printf '%s\n' "$d"
    return 0
  done
  return 1
}

existing_node_cli() {
  local net=$1 bin chain d c guess
  NODE_PASSFILE=""
  bin=$(core_bin_dir) || { warn "bitcoin-cli를 찾지 못해 노드 조건을 직접 확인하지 못한다."; return 1; }
  chain=$(net_chain "$net")
  try_node_cli "$chain" "$bin/bitcoin-cli" "-chain=$chain" && return 0
  guess=$(node_datadir_guess "$net" || true)
  # 설정 파일에 testnet4=1 같은 줄이 있으면 -chain을 함께 주면 코어가 거부한다. 둘 다 해 본다.
  for d in ${guess:+"$guess"} /var/lib/bitcoind /var/lib/bitcoin "$WD_T4_DIR"; do
    for c in "$d/bitcoin.conf" /etc/bitcoin/bitcoin.conf; do
      [ -r "$c" ] || continue
      try_node_cli "$chain" "$bin/bitcoin-cli" "-datadir=$d" "-conf=$c" && return 0
      try_node_cli "$chain" "$bin/bitcoin-cli" "-chain=$chain" "-datadir=$d" "-conf=$c" && return 0
    done
  done
  while :; do
    ask_line "노드의 데이터 폴더(bitcoin.conf가 있는 곳). 확인을 건너뛰려면 -" "${guess:--}"
    [ "$LINE" = "-" ] && return 1
    d=${LINE/#\~/$HOME}
    c="$d/bitcoin.conf"
    try_node_cli "$chain" "$bin/bitcoin-cli" "-datadir=$d" "-conf=$c" && return 0
    try_node_cli "$chain" "$bin/bitcoin-cli" "-chain=$chain" "-datadir=$d" "-conf=$c" && return 0
    say "  그 폴더의 설정으로 $chain 노드에 붙지 못했다(읽기 권한, RPC 설정, 체인을 본다)."
  done
}

# 와치독 월렛이 요구하는 조건: 체인, 프루닝 꺼짐, 블록 필터 인덱스, 코어 v29 이상, RPC가 127.0.0.1에서 받음.
existing_node_verify() {
  local net=$1 info idx ver chain pruned bad=0
  if ! existing_node_cli "$net"; then
    warn "노드 조건을 확인하지 못했다. 사람이 아래를 확인한다: 체인 $(net_chain "$net"), prune=0, blockfilterindex=1, 코어 v$WD_CORE_MIN_MAJOR 이상, RPC 127.0.0.1"
    return 0
  fi
  info=$(node_call getblockchaininfo 2>/dev/null || true)
  idx=$(node_call getindexinfo 2>/dev/null || true)
  ver=$(node_call getnetworkinfo 2>/dev/null | jq -r '.version // 0' 2>/dev/null || echo 0)
  chain=$(jq -r '.chain // empty' <<<"$info" 2>/dev/null || true)
  pruned=$(jq -r '.pruned | tostring' <<<"$info" 2>/dev/null || true)
  if [ "$chain" = "$(net_chain "$net")" ]; then item_ok "체인 $chain"; else item_bad "체인이 ${chain:-모름} 이다($(net_chain "$net")이어야 한다)"; bad=1; fi
  if [ "$pruned" = false ]; then item_ok "프루닝 꺼짐"; else item_bad "프루닝이 켜져 있다(prune=0이어야 한다)"; bad=1; fi
  if jq -e '."basic block filter index"' <<<"$idx" >/dev/null 2>&1; then item_ok "블록 필터 인덱스 있음"
  else item_bad "블록 필터 인덱스가 없다(bitcoin.conf에 blockfilterindex=1)"; bad=1; fi
  local vtxt="v$((ver / 10000)).$((ver / 100 % 100)).$((ver % 100))"
  if [ "${ver:-0}" -ge $((WD_CORE_MIN_MAJOR * 10000)) ]; then item_ok "코어 $vtxt"; else item_bad "코어 $vtxt 는 v$WD_CORE_MIN_MAJOR 보다 낮다"; bad=1; fi
  if node_rpc_addrs "$net" | grep -E '^(127\.0\.0\.1|0\.0\.0\.0|\*):' >/dev/null; then item_ok "RPC를 127.0.0.1에서 받는다"
  else item_bad "RPC가 127.0.0.1에서 받지 않는다(와치독 월렛은 127.0.0.1의 노드에만 연결한다)"; bad=1; fi
  [ "$bad" -eq 0 ] || die "이미 도는 노드가 조건에 맞지 않는다. 노드 설정을 고친 뒤 다시 실행한다(이 프로그램은 이미 있는 노드의 설정을 바꾸지 않는다)."
}

# ---------------------------------------------------------------------------
# 동기화 기다리기
# ---------------------------------------------------------------------------

node_sync_line() {
  local info idx
  info=$(node_call getblockchaininfo 2>/dev/null) || { echo "노드가 아직 응답하지 않는다"; return 1; }
  idx=$(node_call getindexinfo 2>/dev/null || true)
  [ -n "$idx" ] || idx='{}'
  jq -r --argjson idx "$idx" '
    "블록 \(.blocks) / 헤더 \(.headers), 진행률 \((.verificationprogress*10000|floor)/100)%, 초기 동기화 \(if .initialblockdownload then "중" else "끝" end), 블록 필터 인덱스 \(($idx["basic block filter index"].best_block_height // "-")) \(if ($idx["basic block filter index"].synced // false) then "(끝)" else "" end)"' <<<"$info"
}

node_synced() {
  local info idx
  info=$(node_call getblockchaininfo 2>/dev/null) || return 1
  idx=$(node_call getindexinfo 2>/dev/null) || return 1
  [ "$(jq -r '.initialblockdownload' <<<"$info")" = false ] \
    && [ "$(jq -r '.blocks == .headers' <<<"$info")" = true ] \
    && [ "$(jq -r '."basic block filter index".synced // false' <<<"$idx")" = true ]
}

# 동기화가 끝날 때까지 기다린다. 사람이 Ctrl+C로 멈추면 노드는 계속 돌고, 다시 실행하면 이어서 기다린다.
node_wait_sync() {
  local net=$1
  if [ "${#NODE_CLI[@]}" -eq 0 ]; then warn "노드에 붙는 방법을 몰라 동기화를 기다리지 못한다."; return 0; fi
  say "  $(net_label "$net") 노드의 초기 동기화와 블록 필터 인덱스가 끝날 때까지 기다린다."
  note "메인넷은 며칠 걸린다. Ctrl+C로 기다리기를 멈춰도 노드는 계속 돈다. 나중에 ./install.sh 를 다시 실행하면 이어서 기다린다."
  local interrupted=0
  trap 'interrupted=1' INT
  while ! node_synced; do
    printf '\r  %s  ' "$(node_sync_line)"
    for _ in $(seq 1 30); do sleep 1; [ "$interrupted" -eq 1 ] && break; done
    if [ "$interrupted" -eq 1 ]; then
      trap - INT; printf '\n'
      say "  기다리기를 멈췄다. 노드는 계속 동기화한다. 동기화가 끝나면 ./install.sh 를 다시 실행한다."
      exit 0
    fi
  done
  trap - INT
  printf '\r  %s\n' "$(node_sync_line)"
  item_ok "동기화가 끝났다."
}
