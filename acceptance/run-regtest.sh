#!/usr/bin/env bash
# 새 인스턴스를 띄우고 수용 테스트를 돌린다(규격 7.1.3절).
# 사용: acceptance/run-regtest.sh -upto <장> [수용 테스트 인자]
# 환경 변수: GO(기본 go), WATCHDOG_TEST_ROOT(기본 $HOME/.cache/watchdog-wallet-acceptance)
set -euo pipefail
set +x

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
repo_root=$(cd "$script_dir/.." && pwd)
GO_BIN="${GO:-go}"
env_file="$script_dir/regtest.env"
app_port=18781
telegram_port=18799

data_dir=""
pid_file=""

stop_app() {
	[ -n "$pid_file" ] && [ -f "$pid_file" ] || return 0
	local pid i
	pid=$(cat "$pid_file" 2>/dev/null || true)
	[ -n "$pid" ] || return 0
	if kill -0 "$pid" 2>/dev/null; then
		kill -TERM "$pid" 2>/dev/null || true
		for i in 1 2 3 4 5; do
			kill -0 "$pid" 2>/dev/null || break
			sleep 1
		done
		if kill -0 "$pid" 2>/dev/null; then
			kill -KILL "$pid" 2>/dev/null || true
		fi
	fi
	return 0
}

cleanup() {
	stop_app
	if [ -n "$data_dir" ]; then
		echo "데이터 폴더: $data_dir" >&2
	fi
	return 0
}
trap cleanup EXIT

# 127.0.0.1:<포트>의 /healthz 응답 코드를 1초 안에 돌려준다(응답이 없으면 빈 문자열).
probe_healthz() {
	if command -v curl >/dev/null 2>&1; then
		curl -s -o /dev/null -w '%{http_code}' --max-time 1 "http://127.0.0.1:$1/healthz" 2>/dev/null || true
	else
		timeout 1 bash -c 'exec 3<>"/dev/tcp/127.0.0.1/$0" &&
			printf "GET /healthz HTTP/1.0\r\nHost: 127.0.0.1\r\n\r\n" >&3 &&
			head -n 1 <&3' "$1" 2>/dev/null | awk '{print $2}' || true
	fi
}

# 127.0.0.1:<포트>에 연결이 되는지 1초 안에 본다.
port_in_use() {
	timeout 1 bash -c 'exec 3<>"/dev/tcp/127.0.0.1/$0"' "$1" 2>/dev/null
}

# 1. regtest.env 읽기
if [ ! -f "$env_file" ]; then
	echo "acceptance/regtest.env가 없다. acceptance/regtest.env.example을 regtest.env로 복사해 값을 채우고 chmod 600을 건다." >&2
	exit 2
fi
CLI="" RPC_HOST="" RPC_PORT="" RPC_USER="" RPC_PASS=""
# shellcheck disable=SC1090
. "$env_file"
missing=()
[ -n "${CLI:-}" ] || missing+=(CLI)
[ -n "${RPC_HOST:-}" ] || missing+=(RPC_HOST)
[ -n "${RPC_PORT:-}" ] || missing+=(RPC_PORT)
[ -n "${RPC_USER:-}" ] || missing+=(RPC_USER)
[ -n "${RPC_PASS:-}" ] || missing+=(RPC_PASS)
if [ "${#missing[@]}" -gt 0 ]; then
	echo "regtest.env에 비어 있는 항목이 있다: ${missing[*]}" >&2
	exit 2
fi

# 앱을 띄울 때는 옛 인스턴스가 같은 포트에 있으면 멈춘다(7.1.2절 -url).
if [ -d "$repo_root/cmd/watchdog-wallet" ]; then
	if port_in_use "$app_port"; then
		echo "포트 $app_port이 이미 쓰이고 있다(옛 인스턴스?). 멈추고 다시 부른다." >&2
		exit 2
	fi
fi

# 2. 새 데이터 폴더(저장소 밖)
test_root="${WATCHDOG_TEST_ROOT:-$HOME/.cache/watchdog-wallet-acceptance}"
mkdir -p "$test_root"
stamp=$(date +%Y%m%d-%H%M%S)
n=0
while :; do
	cand="$test_root/run-$stamp"
	[ "$n" -eq 0 ] || cand="$cand-$n"
	if mkdir -m 0700 "$cand" 2>/dev/null; then
		data_dir="$cand"
		break
	fi
	n=$((n + 1))
	if [ "$n" -gt 1000 ]; then
		echo "새 데이터 폴더를 만들지 못했다: $test_root" >&2
		exit 1
	fi
done
pid_file="$data_dir/app.pid"
log_file="$data_dir/app.log"
bin_file="$test_root/bin/watchdog-wallet"

env_assign="WATCHDOG_NETWORK=regtest WATCHDOG_DATA_DIR='$data_dir' WATCHDOG_PORT=$app_port WATCHDOG_SCAN_BATCH_BLOCKS=10 WATCHDOG_SCAN_BATCH_PAUSE_MS=200 WATCHDOG_SYNC_INTERVAL=10 WATCHDOG_TELEGRAM_API_BASE=http://127.0.0.1:$telegram_port WATCHDOG_NOTIFY_RETRY_DELAYS=1s,2s"
# 앱을 띄우고 PID 파일을 적는 명령. 처음 띄울 때와 -start-cmd가 같이 쓴다.
start_cmd="$env_assign '$bin_file' >>'$log_file' 2>&1 & echo \$! >'$pid_file'"
kill_cmd="kill -9 \"\$(cat '$pid_file')\""

extra=()

# 3. 앱 빌드와 실행
if [ -d "$repo_root/cmd/watchdog-wallet" ]; then
	mkdir -p "$test_root/bin"
	(cd "$repo_root" && "$GO_BIN" build -o "$bin_file" ./cmd/watchdog-wallet)
	sh -c "$start_cmd"
	healthy=0
	deadline=$((SECONDS + 30))
	while [ "$SECONDS" -lt "$deadline" ]; do
		pid=$(cat "$pid_file" 2>/dev/null || true)
		if [ -z "$pid" ] || ! kill -0 "$pid" 2>/dev/null; then
			break
		fi
		if [ "$(probe_healthz "$app_port")" = "200" ]; then
			healthy=1
			break
		fi
		sleep 1
	done
	if [ "$healthy" -ne 1 ]; then
		echo "앱이 30초 안에 /healthz 200을 돌려주지 않았다. 로그 끝부분:" >&2
		tail -n 30 "$log_file" >&2 || true
		exit 1
	fi
	extra=(-kill-cmd "$kill_cmd" -start-cmd "$start_cmd")
else
	echo "cmd/watchdog-wallet이 없다: 앱 없이 수용 테스트만 돌린다." >&2
fi

# 4. 수용 테스트 (별도 모듈이라 acceptance 폴더에서 go run .)
set +e
(cd "$script_dir" && "$GO_BIN" run . \
	-url "http://127.0.0.1:$app_port" \
	-cli "$CLI" \
	-rpc-host "$RPC_HOST" -rpc-port "$RPC_PORT" \
	-rpc-user "$RPC_USER" -rpc-pass "$RPC_PASS" \
	-telegram-port "$telegram_port" \
	${extra[@]+"${extra[@]}"} "$@")
rc=$?
set -e

# 5. 앱 멈춤과 데이터 폴더 알림은 trap에서 한다. 종료 코드는 그대로 돌려준다.
exit "$rc"
