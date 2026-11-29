#!/usr/bin/env bash
# 새 인스턴스를 띄우고 수용 테스트를 돌린다(PRD 7.1.3절).
# 사용: acceptance/run-regtest.sh [-upto <영역>] [수용 테스트 인자]
#   -upto는 실행 순서의 처음부터 그 영역까지 돌린다(기본은 전체). 한 영역만 고르는 인자는 없다.
#   실패가 나도 고른 범위를 끝까지 돈다(PRD 7.1.4절).
# 종료 코드: 수용 테스트 프로그램을 빌드한 실행 파일(<작업 폴더>/bin/acceptance)로 부르므로
#   그 종료 코드를 그대로 돌려준다(인자 오류 2, 실패가 있으면 1, 모두 PASS면 0).
#   이 스크립트 자신은 regtest.env가 없거나 빈 항목이 있을 때, 포트 18781이 쓰이고 있을 때,
#   regtest 체인이 600블록을 넘을 때, regtest 노드에 연결하지 못했을 때 2로 끝낸다.
#   수용 테스트 프로그램을 빌드하지 못하면 1로 끝낸다.
# 환경 변수: GO(기본 go), WATCHDOG_TEST_ROOT(기본 $HOME/.cache/watchdog-wallet-acceptance)
#   직접 만들기 환경에서는 WATCHDOG_TEST_ROOT=$HOME/watchdog-dev/acceptance-runs로 부른다.
# RPC 비밀번호(RPC_PASS)는 명령줄 인자로 넘기지 않고, 수용 테스트 프로세스에만
# 환경 변수 ACCEPTANCE_RPC_PASS로 넘긴다(export하지 않는다).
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
# RPC_PASS가 부른 셸에서 export돼 있었어도 이 스크립트 안에서는 셸 변수로만 둔다.
export -n RPC_PASS

# 앱을 띄울 때는 옛 인스턴스가 같은 포트에 있으면 멈춘다(7.1.2절 -url).
if [ -d "$repo_root/cmd/watchdog-wallet" ]; then
	if port_in_use "$app_port"; then
		echo "포트 $app_port이 이미 쓰이고 있다(옛 인스턴스?). 멈추고 다시 부른다." >&2
		exit 2
	fi
fi

# regtest 체인 높이 검사. 앱 없이 돌릴 때도 ENV 영역이 노드를 쓰므로 늘 한다.
# 첫 동기화 시간은 체인 높이에 따라 늘고 -timeout을 늘려 넘기지 않으므로(PRD 7.1.5절) 600블록을 넘으면 멈춘다.
read -r -a cli_words <<<"$CLI"
if ! height=$("${cli_words[@]}" getblockcount 2>/dev/null) || ! [[ "$height" =~ ^[0-9]+$ ]]; then
	echo "regtest 노드에 연결하지 못했다" >&2
	exit 2
fi
if [ "$height" -gt 600 ]; then
	echo "regtest 체인이 ${height}블록이다. 600블록을 넘으면 첫 동기화가 -timeout에 걸릴 수 있다. 3.9절대로 regtest를 다시 만든 뒤 다시 부른다" >&2
	exit 2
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
# 앱을 SIGKILL로 끝내고 그 프로세스가 사라질 때까지 기다리는 명령(sh -c, POSIX sh).
# 죽어 가는 프로세스가 watchdog.lock(flock)을 놓기 전에 -start-cmd가 새 프로세스를 띄우면
# PRD 6.12.1절대로 새 프로세스가 바로 끝나므로, 사라진 것을 확인한 뒤에 돌아온다.
# - PID 파일을 읽지 못하거나, 비었거나, 숫자가 아니거나, 0으로 시작하면(0, 00 등) 1로 끝낸다(-1, 00 같은 값이 프로세스 그룹을 죽이지 않게).
# - kill -9가 실패하면(이미 없는 프로세스) 1로 끝낸다. AT-RESUME-03이 -kill-cmd 실패로 FAIL한다.
# - 사라졌다: kill -0이 실패하거나, /proc/<pid>/stat의 상태가 Z이고 /proc/<pid>/task 아래 항목이 하나뿐이다.
#   멀티스레드 프로세스는 메인 스레드가 먼저 좀비가 되어도 다른 스레드가 파일 표를 아직 쥐고 있으면
#   flock이 남는다. 다른 스레드는 파일 표를 놓은 뒤에 task 목록에서 빠지므로 메인 하나만 남았을 때를 본다.
#   /proc이 없으면 kill -0만 쓴다. task glob이 안 맞아 글자 그대로 남으면(항목 하나로 셈) 프로세스가 이미 없는 것이다.
# - 기한은 date +%s로 잡은 30초이고, 0.1초(sleep 0.1은 coreutils 전제) 간격으로 확인한다. 넘으면 3으로 끝난다(PID 파일 문제와 kill 실패는 1).
kill_cmd="pid_file='$pid_file'"$'\n'"$(cat <<'KILLEOF'
pid=$(cat "$pid_file") || exit 1
case $pid in ''|*[!0-9]*|0*) exit 1 ;; esac
kill -9 "$pid" 2>/dev/null || exit 1
deadline=$(($(date +%s) + 30))
while [ "$(date +%s)" -lt "$deadline" ]; do
	kill -0 "$pid" 2>/dev/null || exit 0
	if [ -r "/proc/$pid/stat" ]; then
		st=$(sed 's/^.*) //' "/proc/$pid/stat" 2>/dev/null | cut -c1)
		if [ "$st" = Z ]; then
			set -- "/proc/$pid/task"/*
			[ "$#" -eq 1 ] && exit 0
		fi
	fi
	sleep 0.1
done
exit 3
KILLEOF
)"

extra=()

# 수용 테스트 프로그램을 앱을 띄우기 전에 빌드한다(별도 모듈이라 acceptance 폴더에서).
# go run은 프로그램의 종료 코드 2를 1로 바꾸므로 빌드한 실행 파일을 직접 불러야 종료 코드가 그대로 나온다.
# 앞에서 빌드하면 빌드가 실패해도 앱을 띄우지 않은 채 끝난다.
mkdir -p "$test_root/bin"
acc_bin="$test_root/bin/acceptance"
if ! (cd "$script_dir" && "$GO_BIN" build -o "$acc_bin" .); then
	echo "수용 테스트 프로그램을 빌드하지 못했다" >&2
	exit 1
fi

# 3. 앱 빌드와 실행
if [ -d "$repo_root/cmd/watchdog-wallet" ]; then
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

# 4. 수용 테스트: 빌드한 실행 파일을 acceptance 폴더에서 부르고 그 종료 코드를 그대로 돌려준다.
set +e
(cd "$script_dir" && ACCEPTANCE_RPC_PASS="$RPC_PASS" "$acc_bin" \
	-url "http://127.0.0.1:$app_port" \
	-cli "$CLI" \
	-rpc-host "$RPC_HOST" -rpc-port "$RPC_PORT" \
	-rpc-user "$RPC_USER" \
	-telegram-port "$telegram_port" \
	${extra[@]+"${extra[@]}"} "$@")
rc=$?
set -e

# 5. 앱 멈춤과 데이터 폴더 알림은 trap에서 한다. 종료 코드는 그대로 돌려준다.
exit "$rc"
