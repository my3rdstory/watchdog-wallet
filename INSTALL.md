# INSTALL - 와치독 월렛 설치하고 운영하기

공개 저장소의 와치독 월렛을 메인넷 아카이브 노드에 설치하는 순서다. 늘 지킬 규칙은 `AGENTS.md`(«공통»과 «설치를 돕는 경우»)가 정한다. 이 파일은 단계마다 무엇을 확인하고, 에이전트가 무엇을 하고, 사람이 어디서 멈춰 무엇을 하는지 정한다. 설치할 때는 PRD를 읽지 않고, 단위 테스트나 전체 점검을 돌리지 않으며, 코드를 고치지 않는다.

대화형 설치 프로그램 `./install.sh`가 I01~I07과 같은 일을 `scripts/setup.sh`로 차례로 한다(`docs/설치-프로그램.md`). 이 파일은 그 일을 단계별로 손으로 하거나 에이전트와 함께 할 때 쓴다.

**에이전트가 고치는 곳은 아래 «진행» 절뿐이다.** 단계 정의는 고치지 않는다.

## 진행

| 단계 | 상태 | 끝 확인 | 마지막 갱신 | 메모 |
|---|---|---|---|---|
| I00 키트 받기 | todo | | | |
| I01 패키지 | todo | | | |
| I02 Tailscale | todo | | | |
| I03 코어 검증 | todo | | | |
| I04 코어 설치 | todo | | | |
| I05 와치독 월렛 | todo | | | |
| I06 접속 값 | todo | | | |
| I07 동기화 끝 | todo | | | |

| 운영 | 마지막 실행 | 결과 |
|---|---|---|
| O1 백업 | | |
| O2 상태와 재부팅 | | |
| O3 코어 새 판 | | |
| O4 와치독 월렛 새 판 | | |
| O5 Tor | | |

- 상태: `todo`(시작 전), `doing`(하는 중), `blocked`(멈춤. 사람의 일이나 기다림), `done`(끝 확인을 모두 통과).
- 끝 확인: 끝 확인의 요약 한 줄(예: `go1.26.x, ufw active`). 이 폴더는 git 저장소가 아니라 커밋 칸이 없다.
- 메모: `blocked`일 때 «어디까지 했나 / 왜 멈췄나 / 이어 갈 때 먼저 할 일»을 한 줄로. `done`이 되면 비운다.
- 운영 표: 실행할 때마다 «마지막 실행»에 시각을, «결과»에 `done` 또는 `blocked`와 한 줄을 적는다.
- 내 지갑의 정보(xpub, 주소, 잔액, 거래 ID)와 비밀값은 어느 칸에도 쓰지 않는다.

## 이 파일을 쓰는 법

- 요청문 «INSTALL.md의 I03을 진행해 줘»는 그 단계 하나를 사전 조건부터 끝 확인까지 한다는 뜻이다.
- 단계는 I00부터 차례로 한다. 단계마다 새 세션을 연다. 세션은 늘 `~/watchdog-install`에서 띄운다.
- 이어 갈 때는 `done`이 아닌 첫 단계의 끝 확인 명령을 먼저 실행해 어디까지 됐는지 보고, 메모의 «먼저 할 일»부터 이어 간다.

### setup.sh를 쓰는 법

- 사람이 sudo로 실행하는 명령은 `sudo ~/watchdog-install/setup.sh <하위 명령> [인자]`뿐이다. 하위 명령은 `base`, `tailscale`, `core`, `wallet`, `tor`다. 예외는 사람이 직접 하는 재부팅 하나다.
- **할 일 보이기**: 에이전트는 `~/watchdog-install/setup.sh plan <하위 명령> [인자]`를 sudo 없이 실행하고 그 출력을 그대로 보인다. `plan`은 시스템을 바꾸지 않는다. 출력은 할 일 목록과 «이 서버에서 … 가 할 일» 아래 단계마다의 판정(이미 돼 있다, 할 일, 건너뛴다, 확인하지 못함)이다. 에이전트가 스크립트를 읽어 따로 정리하지 않는다. 출력의 마지막 줄(사람이 실행할 명령)에는 `~`가 펼친 경로로 찍힌다(`sudo /home/<계정>/watchdog-install/setup.sh base`). 이 파일의 `sudo ~/watchdog-install/setup.sh base`와 같은 명령이다. `plan`이 `멈춤:` 줄로 끝나면 실행 명령을 보이지 않고 그 줄을 보이며 멈춘다. `주의:` 줄은 빠뜨리지 않고 보인다.
- **실행**: 사람은 에이전트와 다른 터미널 창에서 명령을 실행한다. `setup.sh`는 같은 목록을 다시 보이고 `위 일을 실행할까? 실행하려면 yes를 입력한다:`를 출력하고 입력을 기다린다. 사람이 목록을 읽고 `yes`를 입력해야 실행된다. 이 파일의 절차에서는 `--yes`를 붙이지 않는다.
- **기록**: 실행할 때마다 `~/watchdog-install/logs/setup-<하위 명령>-<YYYYmmdd-HHMMSS>.log`(작업 계정 소유, 0600)가 생긴다. 화면의 줄과 하위 명령마다 정한 확인 값이 들어 있다. 비밀번호, `rpcauth` 줄, Tailscale 로그인 주소, onion 주소는 들어 있지 않다.
- **결과 줄을 먼저 본다**: 사람이 끝났다고 하면 에이전트는 가장 새 기록의 결과 줄부터 본다.

```text
grep '^결과:' "$(ls -t ~/watchdog-install/logs/setup-<하위 명령>-*.log | head -n 1)"
```

  `결과: 완료 (한 일 N, 이미 돼 있던 일 M, 건너뛴 일 K)`면 단계의 끝 확인으로 간다. 건너뛴 일이 있으면 기록에서 `건너뛴다` 줄의 까닭을 보인다. `결과: 실패 (단계 <이름>)`이거나 결과 줄이 없으면(`멈춤:`으로 끝났거나 중간에 끊김) 기록의 `실패:`, `멈춤:` 줄을 보이고 멈춘다. 사람이 까닭을 고친 뒤 같은 명령을 다시 실행하면 이미 된 단계는 건너뛴다.

### sudo 단계 한눈에 보기

| 단계 | 사람이 실행하는 명령 | 그 앞에 에이전트가 하는 일 | 그 뒤에 에이전트가 하는 확인 |
|---|---|---|---|
| I01, O3 | `sudo ~/watchdog-install/setup.sh base` | 시스템 정보 확인, `plan base` 출력 보이기 | 결과 줄, Go, git, jq, curl, gpg, python3, Tailscale 판, 방화벽 상태 |
| I02 | `sudo ~/watchdog-install/setup.sh tailscale` | `plan tailscale` 출력 보이기 | 결과 줄, 세 기기 연결, MagicDNS 이름, HTTPS 인증서 |
| I04, O3 | `sudo ~/watchdog-install/setup.sh core <tar.gz> <SHA256SUMS>` | 서명과 해시 검증(I03), `plan core …` 출력 보이기 | 결과 줄, 서비스, 설정 줄, 쿠키 권한, RPC 묶인 주소, 비밀번호 파일 권한. 다시 로그인한 뒤 동기화 진행 |
| I05, O4 | `sudo ~/watchdog-install/setup.sh wallet mainnet <실행 파일>` | 클론과 배포 빌드, `plan wallet …` 출력 보이기 | 결과 줄, 서비스, 로그, `/healthz`, 묶인 주소, `tailscale serve` |
| O5 | `sudo ~/watchdog-install/setup.sh tor mainnet` | `plan tor mainnet` 출력 보이기 | 결과 줄, Tor 서비스, 히든 서비스 설정 두 줄, Tor 전용 포트 |

## 정한 값

| 항목 | 값 |
|---|---|
| 설치 키트 폴더 | `~/watchdog-install` (`AGENTS.md`, `CLAUDE.md`, `INSTALL.md`, `setup.sh`, `deploy/systemd/bitcoind.service`, `deploy/systemd/watchdog-wallet@.service`) |
| 공개 저장소 | `https://github.com/my3rdstory/watchdog-wallet`의 `main`. 릴리스는 두지 않는다 |
| 키트 원본 | `~/watchdog-install/src`(공개 저장소의 클론). 설치 키트 `watchdog-install-v1.0.0.tar.gz`는 그 안의 `scripts/make-install-kit.sh`로 만든다 |
| 와치독 월렛 클론 | `~/watchdog-install/watchdog-wallet` |
| `setup.sh` 기록 | `~/watchdog-install/logs/setup-<하위 명령>-<YYYYmmdd-HHMMSS>.log` (폴더 0700, 파일 0600, 작업 계정 소유) |
| Go | `/usr/local/go`(`setup.sh`에 적은 판과 해시), 경로 설정 `/etc/profile.d/watchdog-go.sh`(새 로그인부터) |
| 코어 판 | bitcoincore.org의 가장 새 릴리스(`rc` 제외). 최소 판은 코어 29. 이미 돌고 있는 코어는 판을 바꾸지 않는다 |
| 코어 배포본을 받는 곳 | `~/watchdog-install/core/<판>/` |
| 서명자 공개 키 저장소(guix.sigs)를 받는 곳 | `~/watchdog-install/core/guix.sigs` |
| 코어 | 실행 파일 `/usr/local/bin/bitcoind`, `bitcoin-cli`, 서비스 계정과 그룹 `bitcoind`, 서비스 파일 `/etc/systemd/system/bitcoind.service`, 설정 파일 `/etc/bitcoin/bitcoin.conf`(0640 root:bitcoind), 데이터 폴더 `/var/lib/bitcoind`, RPC `127.0.0.1:8332` |
| 코어 설정 | `server=1`, `prune=0`, `blockfilterindex=1`, `txindex=0`, `rpcbind=127.0.0.1`, `rpcallowip=127.0.0.1`, `rpcport=8332`, `rpccookieperms=group`, `rpcauth=watchdog:…` |
| 작업 계정의 `bitcoin-cli` | 작업 계정을 `bitcoind` 그룹에 넣고, `~/.bitcoin/bitcoin.conf`에 `rpccookiefile=/var/lib/bitcoind/.cookie` 한 줄을 둔다. 쿠키 파일은 640 bitcoind:bitcoind. 다시 로그인한 뒤부터 인자 없는 `bitcoin-cli`가 메인넷 노드에 연결된다 |
| 와치독 월렛용 RPC | 사용자 `watchdog`, 비밀번호 파일 `~/.config/watchdog-wallet/rpc-mainnet.pass` (0600, 작업 계정 소유) |
| 와치독 월렛 | 실행 파일 `/opt/watchdog-wallet/bin/watchdog-wallet`, 서비스 파일 `/etc/systemd/system/watchdog-wallet@.service`, 서비스 `watchdog-wallet@mainnet`, 앱 포트 `127.0.0.1:8780`, HTTPS 443(`tailscale serve`), Tor 전용 포트 `127.0.0.1:8781`(앱 포트 + 1. Tor 히든 서비스만 이 포트에 잇는다) |
| 와치독 월렛 데이터 폴더 | `~/.local/share/watchdog-wallet/mainnet` (0700). 첫 비밀번호를 정하기 전에는 첫 실행 토큰 파일 `setup-token`(0600)이 여기에 있고, 비밀번호를 만들면 지워진다 |
| Tor 히든 서비스 | `HiddenServiceDir /var/lib/tor/watchdog-wallet-mainnet/`, `HiddenServicePort 80 127.0.0.1:8781` |
| `setup.sh`가 쓰는 시스템 폴더 | `/var/backups/watchdog-install/`(바꾸기 전 파일과 옛 실행 파일의 사본), `/var/lib/watchdog-install/`(Tailscale 로그인을 이 스크립트가 했다는 표시) |
| 백업 폴더 | `~/watchdog-backup/<시각>` |
| 작업 계정 | 사람이 SSH로 로그인해 에이전트를 돌리는 계정. 책은 계정 이름 `bitcoin`, 서버 이름 `fullnode`를 쓴다(홈 폴더 `/home/bitcoin`). 코어의 서비스 계정 `bitcoind`와 이름이 같으면 `setup.sh core`가 사전 확인에서 멈춘다. 와치독 월렛 서비스(`watchdog-wallet@mainnet`)는 작업 계정으로 돈다 |

## I00 키트 받기

- **목표**: 공개 저장소를 클론해 설치 키트를 만들고 이 폴더에 푼다.
- 이 단계는 첫 요청문이 직접 시킨다. 그때는 지침 파일이 아직 없다. 이 정의는 이어 갈 때와 기록을 위해 둔다.
- **사전 조건**: `pwd`가 `~/watchdog-install`의 절대 경로, `command -v git sha256sum tar`가 세 줄.
- **에이전트가 할 일**:
  1. `git clone --depth 1 https://github.com/my3rdstory/watchdog-wallet.git ~/watchdog-install/src`
  2. `git -C ~/watchdog-install/src log -1 --format='%H %cs %s'`의 출력을 보이고 멈춘다.
  3. 사람이 «같다»고 하면 `~/watchdog-install/src/scripts/make-install-kit.sh -o ~/watchdog-install`로 키트를 만들고, `tar -xzf ~/watchdog-install/watchdog-install-v1.0.0.tar.gz -C ~/watchdog-install`로 이 폴더에 풀고 `ls -lR`을 보인다. 다르다고 하면 만들지 않고 멈춘다.
  4. «진행»의 I00을 `done`으로 적는다.
- **사람이 멈추는 곳**: 커밋 해시를 GitHub 저장소 첫 화면에 보이는 `main`의 마지막 커밋과 눈으로 견준다. 풀고 나면 에이전트를 끝내고 이 폴더에서 다시 띄운다(지침 파일을 읽히기 위해서다).
- **끝 확인**: `ls ~/watchdog-install ~/watchdog-install/deploy/systemd`에 `AGENTS.md`, `CLAUDE.md`, `INSTALL.md`, `setup.sh`, `bitcoind.service`, `watchdog-wallet@.service`가 있고, `test -x ~/watchdog-install/setup.sh && echo ok`가 `ok`.
- **다음에 사람이 할 일**: 다시 띄운 에이전트에 I01 요청문을 보낸다.

## I01 패키지

- **목표**: `setup.sh base` 한 번으로 아래를 갖춘다.
  - 배포판 저장소의 `git`, `jq`, `curl`, `gnupg`, `ca-certificates`, `ufw`, `python3`(python3는 core가 코어 배포본의 `rpcauth.py`를 돌리는 데 쓴다)
  - 끊긴 패키지 설정 마무리, `apt-get update`와 `upgrade`
  - Tailscale 저장소(서명 키 지문 대조)와 패키지, `tailscaled` 켜기
  - Go 공식 배포본(해시 대조 뒤 `/usr/local/go`)과 경로 설정
  - 방화벽: SSH 포트와 `tailscale0` 허용, 들어오는 연결 기본 거부, ufw 켜기. 이미 켜진 방화벽이나 firewalld가 켜진 서버에서는 바꾸지 않고 건너뛴다.
- **사전 조건**:

| 확인 | 명령 | 기대 출력 |
|---|---|---|
| 앞 단계 | «진행» | I00 `done` |
| sudo 그룹 | `id -nG` | `sudo` 또는 `wheel`이 있다 |
| 패키지 관리자 | `command -v apt-get systemctl` | 두 줄 |
| 인터넷 | `curl -fsS -o /dev/null -w '%{http_code}\n' https://github.com` | `200` |

- **에이전트가 할 일**:
  1. 시스템 정보를 보인다: `. /etc/os-release; echo "$PRETTY_NAME"`, `uname -m`, `nproc`, `free -h`, `df -h ~`.
  2. `~/watchdog-install/setup.sh plan base`를 실행해 출력을 보인다. `지원하지 않는 배포판이다`로 멈추면 그대로 알리고 멈춘다. `주의: 방화벽을 켜면 … 막힌다` 줄이 있으면 그 포트를 쓰는 서비스가 LAN에서 막힌다는 것을 함께 알린다.
  3. 실행할 명령 `sudo ~/watchdog-install/setup.sh base`를 보이고 멈춘다.
- **사람이 멈추는 곳**: 에이전트와 다른 터미널 창에서 `sudo ~/watchdog-install/setup.sh base`를 실행하고 sudo 비밀번호를 넣는다. 목록을 읽고 `yes`를 입력한다. 끝나면 «끝났어»라고 말한다.
- **끝 확인**:

| 확인 | 명령 | 기대 출력 |
|---|---|---|
| 결과 줄 | 가장 새 `setup-base-*.log`의 `결과:` 줄 | `결과: 완료 (…)` |
| Go | `go version` | `go1.26` 이상. `go`가 없다고 나오면 `/usr/local/go/bin/go version`을 보고, 사람에게 SSH를 다시 접속해 이어 가기 요청문을 보내라고 알린다 |
| 도구 | `git --version`, `jq --version`, `curl --version \| head -n 1`, `gpg --version \| head -n 1`, `python3 --version` | 판 번호 다섯 줄 |
| Tailscale | `tailscale version \| head -n 1`, `systemctl is-active tailscaled` | 판 번호, `active` |
| 방화벽 | 같은 기록의 `기록: 방화벽 상태(ufw status verbose)` 아래 줄 | `Status: active`, SSH 포트 허용 줄, `tailscale0` 허용 줄. firewalld가 켜져 있었거나 원래 ufw가 켜져 있던 서버는 바꾸지 않았다는 줄과 지금 규칙을 보이고, 사람에게 SSH와 `tailscale0`이 열려 있는지 판단하게 한다 |
| 재부팅 | 같은 기록의 재부팅 필요 여부 | 필요하면 사람에게 알린다(재부팅은 O2) |

- **다음에 사람이 할 일**: Tailscale 계정을 만들고 I02 요청문을 보낸다.

## I02 Tailscale

- **목표**: 서버, 노트북, 휴대전화를 한 Tailscale 계정으로 연결하고, MagicDNS와 HTTPS 인증서를 켠다. 작업 계정을 Tailscale operator로 지정해 에이전트가 sudo 없이 상태를 읽게 한다.
- **사전 조건**: I01 `done`, `command -v tailscale`이 경로 한 줄, `systemctl is-active tailscaled`가 `active`.
- **에이전트가 할 일**: `~/watchdog-install/setup.sh plan tailscale`의 출력을 보이고, 실행할 명령 `sudo ~/watchdog-install/setup.sh tailscale`과 사람이 할 일 목록을 보인 뒤 멈춘다.
- **원래 Tailscale이 있던 서버**: 시작할 때 이미 로그인돼 있으면 `setup.sh`는 로그인과 operator 지정을 건너뛴다(`plan`에 `건너뛴다`로 나온다). 그 서버에서는 에이전트의 `tailscale status`와 `tailscale serve status`가 sudo 없이 읽히지 않을 수 있다. 그때는 아래 끝 확인을 기록의 값으로 한다.
- **사람이 멈추는 곳**:
  1. 다른 터미널 창에서 `sudo ~/watchdog-install/setup.sh tailscale`을 실행하고 `yes`를 입력한다. 화면에 나온 로그인 주소를 노트북 브라우저로 열어 로그인한다. 이 주소는 기록에 남지 않고 대화에 넣지 않는다. 터미널 없이 실행되면(에이전트의 명령 실행 등) `setup.sh`는 `tailscale up`을 실행하지 않고 «터미널이 없어 Tailscale 로그인 주소를 화면에만 보일 수 없다»로 멈춘다. 그때는 터미널 창에서 `sudo tailscale up`을 직접 실행해 로그인한 뒤 같은 명령을 다시 실행한다.
  2. 노트북과 휴대전화에 Tailscale 앱을 설치하고 같은 계정으로 로그인한다.
  3. Tailscale 관리 화면에서 MagicDNS와 HTTPS 인증서를 켠다. 인증서를 켜면 기기 이름과 tailnet 이름이 공개 인증서 기록에 실린다.
  4. 끝나면 «끝났어»라고 말한다.
- **끝 확인**: 가장 새 `setup-tailscale-*.log`의 `결과:` 줄이 `결과: 완료 (…)`. 그리고 아래. 명령이 권한 오류를 내면 같은 기록의 `BackendState`, `DNSName`, `CertDomains`, 연결된 기기 수로 판정한다(기록은 실행 때의 값이라, 사람이 2, 3을 한 뒤라면 사람에게 관리 화면에서 확인하게 한다).

| 확인 | 명령 | 기대 출력 |
|---|---|---|
| 연결 | `tailscale status` | 이 서버와 다른 기기 둘 이상의 줄 |
| MagicDNS 이름 | `tailscale status --json \| jq -r '.Self.DNSName'` | `.ts.net.`으로 끝나는 이름 |
| HTTPS 인증서 | `tailscale status --json \| jq -r '.CertDomains'` | `null`이 아닌 이름 목록 |

- **다음에 사람이 할 일**: 노트북에서 MagicDNS 이름(또는 Tailscale 주소)으로 SSH에 다시 들어가 `cd ~/watchdog-install` 뒤 에이전트를 띄우고 I03 요청문을 보낸다.

## I03 코어 검증

- **목표**: 비트코인 코어 공식 배포본을 받아 서명과 해시를 검증한다. 남이 준 파일을 믿지 않고 내가 검증한다.
- **사전 조건**: I02 `done`, `gpg --version | head -n 1`이 판 번호, `uname -m`이 `x86_64` 또는 `aarch64`.
- **이미 코어가 설치돼 돌고 있는 경우**: 사람이 그렇다고 하면 판을 바꾸지 않는다. 내려받기와 I04를 건너뛰고, `bitcoin-cli getblockchaininfo`의 `pruned`가 `false`, `getindexinfo`에 `basic block filter index`가 있음, `getnetworkinfo`의 `version`이 최소 판(코어 29, `version` 290000) 이상인지만 보인다. 와치독 월렛용 RPC 사용자와 비밀번호 파일(«정한 값»)이 없으면 멈추고 알린다. 이 파일은 기존 노드에 RPC 사용자를 더하는 일을 다루지 않는다. `setup.sh core`도 이 스크립트가 설치하지 않은 노드의 흔적(다른 `bitcoind` 서비스나 설정, 포트 8332나 8333, 데이터가 든 `/var/lib/bitcoind`)이 있으면 아무것도 바꾸지 않고 멈춘다.
- **에이전트가 할 일**:
  1. 가장 새 판을 쓴다. 사람에게 고르게 하지 않는다. `https://bitcoincore.org/bin/`에서 가장 새 릴리스를 찾는다. 릴리스 후보(`rc`가 붙은 판)는 쓰지 않는다. 그 판이 무엇인지와, 와치독 월렛이 요구하는 최소 판(코어 29. 클론한 저장소나 스타터 키트의 `prd/01` 3.9절)을 채우는지를 사람에게 알리고 바로 2로 간다.
  2. `~/watchdog-install/core/<판>/`에 내 장비의 아키텍처에 맞는 `bitcoin-<판>-<아키텍처>-linux-gnu.tar.gz`, `SHA256SUMS`, `SHA256SUMS.asc`를 `https://bitcoincore.org/bin/bitcoin-core-<판>/`에서 받는다.
  3. `https://github.com/bitcoin-core/guix.sigs`를 `~/watchdog-install/core/guix.sigs`에 받고, `SHA256SUMS.asc`에 서명한 키와 그 `builder-keys/`를 견줘 서명자 후보(이름과 키 지문)를 보이고 멈춘다.
  4. 사람이 고른 서명자의 키만 들여와 `gpg --verify SHA256SUMS.asc SHA256SUMS`를 실행하고, `sha256sum --ignore-missing --check SHA256SUMS`를 실행한다. 두 출력에서 판정할 줄을 그대로 보이고 멈춘다.
- **사람이 멈추는 곳**: 판은 고르지 않는다. 들여올 서명자를 서로 다른 사람으로 3명 이상 고른다. 고른 서명자마다 `Good signature` 줄과 키 지문, 내 파일의 `OK` 줄을 직접 읽고 판정한다. 키가 신뢰 표시가 없다는 gpg 경고는 판정에 쓰지 않는다.
- **끝 확인**: 서로 다른 서명자 3명 이상의 `Good signature`(같은 키 지문의 서명은 한 번만 센다. 만료, 폐기된 키의 서명은 세지 않는다), 받은 tar.gz의 줄이 `OK`, 사람이 통과라고 말함. 설치 프로그램의 기준(«좋은 서명(Good signature, 서로 다른 서명자) N개»가 3 이상)과 같다.
- **다음에 사람이 할 일**: I04 요청문을 보낸다.

## I04 코어 설치

- **목표**: 검증한 코어를 서비스로 설치하고 메인넷 초기 동기화를 시작한다.
- **사전 조건**:

| 확인 | 명령 | 기대 출력 |
|---|---|---|
| 앞 단계 | «진행» | I03 `done` |
| 검증한 파일 | `cd ~/watchdog-install/core/<판> && sha256sum --ignore-missing --check SHA256SUMS` | tar.gz의 줄이 `OK` |
| RPC 포트 | `ss -ltnH 'sport = :8332'` | 빈 출력(다른 노드가 없다) |

- **에이전트가 할 일**: 아래 명령으로 `plan` 출력을 보인다. 출력에는 해시를 다시 대조한 두 값, 서비스 계정, 설정 파일, 비밀번호 파일 위치, 작업 계정의 `bitcoin-cli` 설정, 디스크 경고(남은 공간이 1000GiB보다 적을 때)가 나온다. 그다음 실행할 명령을 보이고 멈춘다.

```text
~/watchdog-install/setup.sh plan core ~/watchdog-install/core/<판>/bitcoin-<판>-<아키텍처>-linux-gnu.tar.gz ~/watchdog-install/core/<판>/SHA256SUMS
sudo ~/watchdog-install/setup.sh core ~/watchdog-install/core/<판>/bitcoin-<판>-<아키텍처>-linux-gnu.tar.gz ~/watchdog-install/core/<판>/SHA256SUMS
```

- **사람이 멈추는 곳**: 다른 터미널 창에서 위 둘째 명령을 실행하고 `yes`를 입력한다. 끝나면 «끝났어»라고 말한다.
- **끝 확인 1**(실행 직후, 지금 세션):

| 확인 | 명령 | 기대 출력 |
|---|---|---|
| 결과 줄 | 가장 새 `setup-core-*.log`의 `결과:` 줄 | `결과: 완료 (…)` |
| 판 | `bitcoind --version \| head -n 1` | I03에서 받은 판 |
| 서비스 | `systemctl is-active bitcoind` | `active` |
| 설정 | 같은 기록의 설정 줄 | «정한 값»의 코어 설정과 같다. `rpcauth` 줄은 줄 수(1)만 나온다 |
| 쿠키 | 같은 기록의 쿠키 파일 권한 줄 | `640 bitcoind:bitcoind` |
| RPC 묶인 주소 | `ss -ltnH 'sport = :8332'` | `127.0.0.1:8332` 줄만 |
| 비밀번호 파일 | `stat -c '%a %U %n' ~/.config/watchdog-wallet/rpc-mainnet.pass` | `600 <작업 계정>` (내용은 읽지 않는다) |
| 노드 | 같은 기록의 `getblockchaininfo` 줄 | `chain`이 `main`, `pruned`가 `false` |
| 디스크 | `df -h /var/lib/bitcoind` | 남은 공간 |

  작업 계정의 `bitcoind` 그룹은 새 로그인부터 적용된다. 끝 확인 1을 통과하면 I04를 `blocked`로 두고 메모에 «끝 확인 1 통과, 다시 로그인 뒤 끝 확인 2»를 적은 뒤, 사람에게 SSH를 다시 접속해 이어 가기 요청문을 보내라고 알린다.
- **끝 확인 2**(다시 접속한 새 세션): `id -nG`에 `bitcoind`가 있고, `bitcoin-cli getblockchaininfo | jq '{chain, blocks, headers, verificationprogress, initialblockdownload, pruned}'`의 `chain`이 `main`. 통과하면 `done`.
- **다음에 사람이 할 일**: 초기 동기화는 며칠 걸린다. 기다리는 동안 I05, I06을 하고, 하드월렛의 보안 공지 확인과 니모닉 백업을 해도 된다. 직접 만들기 단계(`~/watchdog-dev`, `ROADMAP.md`)를 시작해도 된다.

## I05 와치독 월렛

- **목표**: 공개 저장소의 `main`을 클론해 단일 바이너리로 빌드하고, 서비스로 등록해 HTTPS 주소에 연결한다.
- **사전 조건**:

| 확인 | 명령 | 기대 출력 |
|---|---|---|
| 앞 단계 | «진행» | I04 `done` |
| 코어 | `systemctl is-active bitcoind` | `active` |
| Go | `go version` | `go1.26` 이상 |
| 앱 포트 | `ss -ltnH 'sport = :8780'` | 빈 출력 |

- **에이전트가 할 일**:
  1. `git clone --depth 1 https://github.com/my3rdstory/watchdog-wallet.git ~/watchdog-install/watchdog-wallet` (이미 있으면 클론하지 않는다). `git -C ~/watchdog-install/watchdog-wallet log -1 --format='%H %cs %s'`를 보인다.
  2. 클론한 저장소의 `prd/01-저장소와-실행.md` 3.2절의 배포 빌드 명령으로 `bin/watchdog-wallet`을 만들고 `bin/watchdog-wallet version`을 보인다.
  3. `~/watchdog-install/setup.sh plan wallet mainnet ~/watchdog-install/watchdog-wallet/bin/watchdog-wallet`의 출력을 보이고, 실행할 명령 `sudo ~/watchdog-install/setup.sh wallet mainnet ~/watchdog-install/watchdog-wallet/bin/watchdog-wallet`을 보인 뒤 멈춘다.
- **사람이 멈추는 곳**: 다른 터미널 창에서 위 명령을 실행하고 `yes`를 입력한다. 끝나면 «끝났어»라고 말한다.
- **끝 확인**:

| 확인 | 명령 | 기대 출력 |
|---|---|---|
| 결과 줄 | 가장 새 `setup-wallet-*.log`의 `결과:` 줄 | `결과: 완료 (…)` |
| 서비스 | `systemctl is-active watchdog-wallet@mainnet` | `active` |
| 로그 | `journalctl -u watchdog-wallet@mainnet -n 20 --no-pager` (읽히지 않으면 같은 기록의 저널 줄) | 시작 줄, `Tor 전용 포트를 연다` 줄, 오류 없음. 처음 설치면 `첫 실행이다. /setup 화면에 첫 실행 토큰 파일의 값을 넣는다` 줄(파일 경로만 있고 값은 없다) |
| 응답 | `curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8780/healthz` | `200` |
| 묶인 주소 | `ss -ltnH 'sport = :8780'` | `127.0.0.1:8780` 줄만 |
| Tor 전용 포트 | `ss -ltnH 'sport = :8781'` | `127.0.0.1:8781` 줄만. Tor를 쓰지 않아도 열린다(설정 화면에서 Tor를 켜기 전에는 이 포트로 온 요청을 403으로 거부한다). 줄이 없고 로그에 `Tor 전용 포트를 열지 못했다`가 있으면 다른 프로그램이 8781을 쓰는 것이다. 로컬과 Tailscale 접속은 그대로 되고 Tor 접속만 쓸 수 없다고 사람에게 알린다 |
| HTTPS | `tailscale serve status` (읽히지 않으면 같은 기록의 serve 줄) | 443이 `http://127.0.0.1:8780`으로 연결됨 |
| 판 | `/opt/watchdog-wallet/bin/watchdog-wallet version` | 2의 출력과 같다 |

  결과 줄의 «건너뛴 일»이 1 이상이고 HTTPS가 연결되지 않았으면, 기록의 `건너뛴다` 줄을 보인다. Tailscale에 로그인돼 있지 않아 건너뛰었으면 I02를 먼저 끝내고 같은 명령을 다시 실행하라고 알린다. 443에 다른 설정이 있어 건너뛰었으면 바꾸지 않고 멈춰 사람이 정하게 한다.
- **다음에 사람이 할 일**: I06 요청문을 보낸다.

## I06 접속 값

- **목표**: 사람이 브라우저와 휴대전화로 로그인하고 노드에 연결하는 데 쓸 값을 정리한다.
- **사전 조건**: I05 `done`, `systemctl is-active watchdog-wallet@mainnet`이 `active`.
- **에이전트가 할 일**: 아래 값을 표로 보이고, 사람이 할 일을 순서대로 알린 뒤 멈춘다.
  - HTTPS 주소: `tailscale status --json | jq -r '.Self.DNSName'`(읽히지 않으면 가장 새 `setup-tailscale-*.log`의 `DNSName`)의 끝 점을 뺀 이름으로 `https://<이름>/`.
  - RPC 호스트 `127.0.0.1`, 포트 `8332`, 사용자 `watchdog`, 비밀번호 파일 `~/.config/watchdog-wallet/rpc-mainnet.pass`(위치만).
  - 첫 실행 토큰 파일 `~/.local/share/watchdog-wallet/mainnet/setup-token`(위치만). 에이전트는 이 파일을 읽지 않고 `test -f ~/.local/share/watchdog-wallet/mainnet/setup-token && echo 있음`으로 있는지만 본다. 앱은 시작할 때 비밀번호가 없으면 이 파일을 만든다. 없으면 이미 비밀번호를 정한 인스턴스다. 사람이 정한 적이 없는데 없으면 멈추고 알린다.
- **사람이 멈추는 곳**:
  1. 노트북 브라우저로 HTTPS 주소를 열면 첫 실행 화면(`/setup`)이 나온다. 에이전트 밖의 터미널에서 `cat ~/.local/share/watchdog-wallet/mainnet/setup-token`으로 첫 실행 토큰을 읽어 «첫 실행 토큰» 칸에 붙여 넣는다. 토큰은 서버에 터미널로 들어올 수 있는 사람만 읽을 수 있어, tailnet의 다른 기기가 주인보다 먼저 비밀번호를 정하지 못하게 한다. 토큰도 대화에 넣지 않는다.
  2. 같은 화면에서 첫 앱 비밀번호(12자 이상)를 사람이 직접 정하고 로그인한다. 비밀번호를 만들면 토큰 파일은 지워진다. 이 비밀번호는 대화에 넣지 않는다. 직접 만들 때 쓰는 testnet4 개발 인스턴스의 고정 비밀번호를 여기에 쓰지 않는다.
  3. 설정 화면에 RPC 값을 넣는다. 비밀번호는 에이전트 밖의 터미널에서 `cat ~/.config/watchdog-wallet/rpc-mainnet.pass`로 읽어 브라우저에 붙여 넣는다.
  4. 노드 상태 화면에서 체인 `main`, 블록 수, 코어 판을 본다.
  5. 휴대전화 브라우저로 같은 주소를 열어 홈 화면에 설치하고 로그인한다. 로그인에 성공한 브라우저는 기기 쿠키를 받는다. 누군가 틀린 비밀번호를 거듭 보내 로그인 대기가 걸려도, 전에 로그인한 기기는 따로 세어 막히지 않는다.
  6. 끝나면 «노드 상태가 보인다»라고 말한다.
- **끝 확인**: `test -e ~/.local/share/watchdog-wallet/mainnet/setup-token || echo 지워짐`이 `지워짐`(첫 비밀번호를 정했다), 사람이 노드 상태 화면을 확인했다고 말함.
- **다음에 사람이 할 일**: 초기 동기화가 끝날 즈음 I07 요청문을 보낸다.

## I07 동기화 끝

- **목표**: 메인넷 초기 동기화와 블록 필터 인덱스가 끝났는지 확인한다. 계정 등록은 이것이 끝난 뒤에 한다.
- **사전 조건**: I04 `done`.
- **에이전트가 할 일과 끝 확인**:

| 확인 | 명령 | 기대 출력 |
|---|---|---|
| 초기 동기화 | `bitcoin-cli getblockchaininfo \| jq '{blocks, headers, initialblockdownload, verificationprogress}'` | `initialblockdownload`가 `false`, `blocks`가 `headers`와 같다 |
| 블록 필터 인덱스 | `bitcoin-cli getindexinfo \| jq '."basic block filter index"'` | `synced`가 `true` |

  끝나지 않았으면 남은 블록 수(`headers - blocks`), `verificationprogress`, 인덱스 높이를 보이고, I07을 `blocked`로 두고 메모에 «동기화 기다림, 남은 블록 <수>»를 적는다. 실패가 아니다. 사람에게 나중에 I07 요청문을 다시 보내라고 알린다.
- **다음에 사람이 할 일**(에이전트 없이 사람만 한다. xpub, 주소, 잔액, 거래 ID를 대화에 넣지 않는다):
  1. 하드월렛의 보안 공지와 펌웨어를 확인하고, 엔트로피를 만들어 니모닉을 손으로 적어 백업하고, 되살려 마스터 지문을 대조한다.
  2. 하드월렛에서 xpub와 키 출처를 내보내 브라우저의 계정 등록 칸에만 넣고, 첫 동기화가 끝날 때까지 기다린다.
  3. 입금 주소를 하드월렛 화면과 대조하고 소액을 받는다.
  4. 소액 첫 전송: 서명 전 PSBT를 QR로 하드월렛에 넘기고, 받는 주소, 금액, 잔돈을 하드월렛 화면에서 대조해 서명하고, 서명본 QR을 휴대전화 카메라로 읽어 전파한다.
  5. 계정을 등록했으면 O1로 백업한다.

## O1 백업

- **목표**: 잃으면 안 되는 것(계정 등록 정보와 `secret.key`)을 백업 명령으로 받는다.
- **사전 조건**: I05 `done`, `systemctl is-active watchdog-wallet@mainnet`이 `active`, `~/watchdog-backup/<시각>`이 없음.
- **에이전트가 할 일**:
  1. `mkdir -p ~/watchdog-backup && chmod 700 ~/watchdog-backup`
  2. `WATCHDOG_NETWORK=mainnet /opt/watchdog-wallet/bin/watchdog-wallet backup -out ~/watchdog-backup/<시각>`
  3. `stat -c '%a %s %n' ~/watchdog-backup/<시각>/*`로 파일 이름, 권한, 크기만 보인다. 내용은 출력하지 않는다.
- **사람이 멈추는 곳**: 백업에는 xpub(내 주소 전체가 드러난다)와 RPC 비밀번호를 풀 수 있는 키가 들어 있다. 사람이 백업 폴더를 서버 밖의 저장 장치로 옮겨 보관하고, 저장소와 클라우드에는 올리지 않는다.
- **끝 확인**: 세 파일(`watchdog.db`, `secret.key`, `accounts.json`)이 `600`.

## O2 상태와 재부팅

- **목표**: 서비스 상태, 최근 로그, 디스크, 동기화를 보고, 필요하면 사람이 재부팅한다.
- **사전 조건**: I04 `done`.
- **에이전트가 할 일**:
  1. `systemctl is-active bitcoind watchdog-wallet@mainnet tailscaled`, `journalctl -u watchdog-wallet@mainnet -n 50 --no-pager` (읽히지 않으면 가장 새 `setup-wallet-*.log`의 저널 줄), `df -h / /var/lib/bitcoind`, `free -h`, `uptime`, `bitcoin-cli getblockchaininfo | jq '{chain, blocks, headers, initialblockdownload}'`.
  2. `test -f /var/run/reboot-required && echo 재부팅 필요`의 출력을 보인다.
  3. `ss -ltnH 'sport = :48332'`에 줄이 있으면 testnet4 노드(`~/watchdog-testnet4`, 리허설과 직접 만들기가 같이 쓴다)가 돌고 있는 것이다. 멈추지 않고, 재부팅 전에 멈추려면 사람이 실행할 명령 `bitcoin-cli -testnet4 -datadir=$HOME/watchdog-testnet4 stop`을 보인다(사용자 서비스로 돌면 `systemctl --user stop watchdog-bitcoind-testnet4`).
- **사람이 멈추는 곳**: 재부팅이 필요하면 사람이 `sudo reboot`을 실행하고, 다시 접속해 «재부팅했어»라고 말한다. testnet4 노드는 설치 프로그램이 만들었으면 사용자 서비스 `watchdog-bitcoind-testnet4`로 재부팅 뒤 스스로 뜨고, 1절대로 손으로 만들었으면 재부팅 뒤 꺼져 있어 `docs/testnet4-리허설.md` 1절의 명령으로 다시 띄운다.
- **끝 확인**: `systemctl is-active bitcoind watchdog-wallet@mainnet`이 `active` 두 줄, `/healthz`가 `200`.

## O3 코어 새 판

- **목표**: 리눅스 보안 업데이트와 코어 새 판을 올린다.
- **사전 조건**: I04 `done`, O1의 «마지막 실행»이 있음(없으면 먼저 O1을 하라고 알린다).
- **에이전트가 할 일**:
  1. I03과 같은 방법으로 가장 새 릴리스(`rc` 제외)를 찾는다. 설치된 판(`bitcoind --version`)과 같으면 올릴 판이 없다고 알리고 base만 진행한다. 새 판이면 받아 검증하고 사람의 판정을 받는다.
  2. `plan base`의 출력을 보이고 `sudo ~/watchdog-install/setup.sh base`를 보인 뒤 멈춘다.
  3. base의 결과 줄이 `완료`면, 새 판이 있을 때 `plan core <새 tar.gz> <새 SHA256SUMS>`의 출력을 보이고 `sudo ~/watchdog-install/setup.sh core <새 tar.gz> <새 SHA256SUMS>`를 보인 뒤 멈춘다. `setup.sh core`는 노드를 멈추고 실행 파일을 바꾼 뒤 다시 켜며, 설치된 판보다 낮은 판은 받지 않는다.
- **사람이 멈추는 곳**: 새 판의 서명자 고르기와 판정. 다른 터미널 창에서 base, 이어서 core를 실행하고 각각 `yes`를 입력한다. base 도중 Tailscale 패키지가 올라가면 Tailscale로 들어온 SSH가 끊길 수 있다. 끊기면 다시 접속해 같은 명령을 다시 실행한다(끊긴 패키지 설정부터 마무리한다).
- **끝 확인**: 두 기록의 결과 줄이 `결과: 완료 (…)`, `bitcoind --version | head -n 1`이 새 판, `bitcoin-cli getnetworkinfo | jq .subversion`이 새 판, `systemctl is-active bitcoind watchdog-wallet@mainnet`이 `active` 두 줄, I01의 도구 판 확인.

## O4 와치독 월렛 새 판

- **목표**: 와치독 월렛을 공개 저장소 `main`의 새 커밋으로 올린다.
- **사전 조건**: I05 `done`, O1의 «마지막 실행»이 이번 작업 직전임(아니면 먼저 O1을 하라고 알린다), 사람이 올리라고 말함.
- **에이전트가 할 일**:
  1. `git -C ~/watchdog-install/watchdog-wallet pull --ff-only`, 그다음 `git -C ~/watchdog-install/watchdog-wallet log -1 --format='%H %cs %s'`를 보인다.
  2. I05의 2처럼 배포 빌드를 하고 `version`을 보인다.
  3. `plan wallet mainnet ~/watchdog-install/watchdog-wallet/bin/watchdog-wallet`의 출력을 보이고, 실행할 명령 `sudo ~/watchdog-install/setup.sh wallet mainnet ~/watchdog-install/watchdog-wallet/bin/watchdog-wallet`을 보인 뒤 멈춘다.
  - 직접 만든 빌드로 바꿀 때는 1, 2를 건너뛰고 사람이 말한 실행 파일 경로를 쓴다.
- **사람이 멈추는 곳**: 다른 터미널 창에서 위 명령을 실행하고 `yes`를 입력한다. 바꾼 뒤 브라우저로 로그인, 잔액, 거래를 본다. 안 되면 옛 실행 파일로 같은 하위 명령을 다시 실행해 되돌린다. `setup.sh`는 바꾸기 전 실행 파일의 사본을 `/var/backups/watchdog-install/watchdog-wallet.<시각>`에 둔다. 에이전트는 그 경로를 가장 새 `setup-wallet-*.log`의 `기존 파일의 사본:` 줄에서 찾아 되돌리는 명령을 보인다.
- **끝 확인**: 결과 줄이 `결과: 완료 (…)`, `/opt/watchdog-wallet/bin/watchdog-wallet version`이 새 판, `systemctl is-active watchdog-wallet@mainnet`이 `active`, `/healthz`가 `200`.
- **Tor를 쓰던 서버**: Tor 전용 포트(8781)가 없던 판에서 올렸고 O5를 했으면, torrc의 줄이 아직 `HiddenServicePort 80 127.0.0.1:8780`이다. 새 판은 앱 포트로 온 `.onion` 요청을 403(«Tor 요청은 Tor 전용 포트로만 받는다…»)으로 거부하므로, O5를 다시 해 줄을 바꾼다. 로컬과 Tailscale 접속은 영향이 없다.

## O5 Tor

- **목표**: Tor 히든 서비스를 만들어 Tor 브라우저로도 열 수 있게 한다. 쓰지 않아도 지갑은 돈다.
- **사전 조건**: I05 `done`.
- **에이전트가 할 일**: `~/watchdog-install/setup.sh plan tor mainnet`의 출력을 보이고, 실행할 명령 `sudo ~/watchdog-install/setup.sh tor mainnet`을 보인 뒤 멈춘다.
- **넣는 줄**: `HiddenServiceDir /var/lib/tor/watchdog-wallet-mainnet/`, `HiddenServicePort 80 127.0.0.1:8781`. Tor는 앱 포트(8780)가 아니라 Tor 전용 포트(8781)에 잇는다. 앱은 이 포트로 온 요청만 Tor 요청으로 보고 설정 화면의 Tor 설정으로 판정한다(꺼져 있으면 403, 켜져 있으면 저장한 onion 주소의 Host만 통과). 설정 화면의 torrc 안내 줄도 같은 값이다.
- **예전 줄**: 예전 판의 `setup.sh tor`가 넣은 `HiddenServicePort 80 127.0.0.1:8780`은 같은 명령이 사본을 남기고 8781로 바꾼다(`plan`에 `할 일`로 나온다). 사람이 손으로 넣은 줄처럼 `setup.sh`의 표시가 없는 설정은 바꾸지 않고 `건너뛴다`(연결 줄은 `HiddenServicePort 80 127.0.0.1:8781` 여야 한다)로 알린다. 그 줄은 사람이 직접 고친다. 에이전트는 바꾸지 않고 멈춘다.
- **사람이 멈추는 곳**: 다른 터미널 창에서 위 명령을 실행하고 `yes`를 입력한다. 화면에 나온 onion 주소를 와치독 월렛 설정 화면의 Tor 칸에 넣고, Tor 브라우저로 열어 로그인한다. Tor 브라우저에서는 카메라와 홈 화면 설치가 되지 않을 수 있다. onion 주소는 기록에 남지 않고 대화에 넣지 않는다. 에이전트는 기록에서 onion 주소를 찾지 않는다.
- **끝 확인**: 가장 새 `setup-tor-*.log`의 결과 줄이 `결과: 완료 (…)`, `systemctl is-active tor`가 `active`, 같은 기록에 히든 서비스 설정 두 줄(`HiddenServiceDir /var/lib/tor/watchdog-wallet-mainnet/`, `HiddenServicePort 80 127.0.0.1:8781`), `ss -ltnH 'sport = :8781'`이 `127.0.0.1:8781` 줄만, 사람이 Tor 브라우저로 로그인했다고 말함.

## 이 파일의 단계가 아닌 것

- testnet4 리허설: 공개 저장소의 `docs/testnet4-리허설.md`가 다룬다. 이 파일의 I00~I02를 마친 뒤, 메인넷 단계(I03~I07) 전에 한다. 리허설에서 문제가 없을 때만 메인넷 단계로 간다.
- 직접 만들기: `~/watchdog-dev`에서 `ROADMAP.md`로 한다. 이 폴더와 섞지 않는다.
