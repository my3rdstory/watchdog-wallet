# ROADMAP - 와치독 월렛 직접 만들기

와치독 월렛을 testnet4에서 단계별로 만드는 순서다. 무엇을 만드는지는 `PRD.md`와 `prd/`가, 늘 지킬 규칙은 `AGENTS.md`가 정한다. 이 파일은 단계마다 무엇을 확인하고, 무엇을 읽고, 무엇을 만들고, 어떻게 끝났다고 판정하는지 정한다.

**에이전트가 고치는 곳은 아래 «진행» 절뿐이다.** 단계 정의는 고치지 않는다.

## 진행

| 단계 | 상태 | 커밋 | 마지막 갱신 | 메모 |
|---|---|---|---|---|
| S00 | todo | | | |
| S01 | todo | | | |
| S02 | todo | | | |
| S03 | todo | | | |
| S04 | todo | | | |
| S05 | todo | | | |
| S06 | todo | | | |
| S07 | todo | | | |
| S08 | todo | | | |
| S09 | todo | | | |
| S10 | todo | | | |
| S11 | todo | | | |

- 상태: `todo`(시작 전), `doing`(하는 중), `blocked`(멈춤. 사람의 일이나 결정을 기다린다), `done`(끝 확인과 커밋까지 끝).
- 커밋: 단계 커밋의 짧은 해시. 코드 변경이 없는 단계는 `-`.
- 메모: `blocked`일 때 «어디까지 했나 / 왜 멈췄나 / 이어 갈 때 먼저 할 일»을 한 줄로. 주소, 거래 ID, 금액, xpub, 비밀값은 쓰지 않는다. `done`이 되면 비운다.

## 이 파일을 쓰는 법

- 요청문 «ROADMAP.md의 S04 「첫 동기화와 대기 줄」을 진행해 줘»는 그 단계 하나를 사전 조건부터 진행 표시 커밋까지 한다는 뜻이다.
- 단계는 S00부터 차례로 한다. 단계마다 새 세션을 연다.
- 단계마다 요청문을 보내는 대신 `scripts/auto.sh build`(S00~S10)와 `scripts/auto.sh test`(S11)로 이어서 맡길 수 있다. 스크립트가 단계마다 새 세션을 띄우고, 단계가 `blocked`가 되면 메모를 보이고 멈춘다. 그때의 규칙은 AGENTS.md «무인으로 이어서 만드는 경우»에 있다. 준비가 됐는지는 `scripts/auto.sh check`로, 어디까지 왔는지는 `scripts/auto.sh status`로 본다.
- 단계 정의의 칸: 목표, 사전 조건(명령과 기대 출력), 읽을 PRD, 만들 것(PRD의 절을 가리킨다. 동작의 세부는 PRD가 정한다), 만들지 않는 것, 단계 끝 확인(AGENTS.md의 C1~C5에 더하는 것), 사람이 멈추는 곳.
- «사람: (권함)»은 사람이 해 보면 좋은 일이다. 에이전트는 그 일 때문에 멈추지 않고, 끝 보고의 «사람이 할 일»에 적는다. «(권함)»이 없는 사람 일에서는 멈춘다.
- **판정은 단위 테스트와 손 대조가 맡는다.** 단계마다 공통 확인(C1~C5)과 그 단계의 확인을 한다. 앱이 코어와 주고받는 동작은 testnet4 개발 인스턴스에서 코어의 조회 결과(`scantxoutset`, `deriveaddresses`, `getblock`)와 손으로 대조한다(`prd/15` 7.3절). 서명은 사람이 Sparrow 시험 지갑으로 한다. S11은 새 데이터 폴더로 처음부터 끝까지 한 번 더 점검한다(7.4절).
- testnet4는 블록을 마음대로 만들 수 없다. 거래가 확정되기를 기다리는 확인은 평균 10분, 길면 수십 분 걸린다. 기다리는 상한은 60분이다. 넘으면 `blocked`로 멈추고 메모에 기다린 시간과 블록 높이를 적는다.

## 정한 값

| 항목 | 값 |
|---|---|
| 만들기 폴더 | `~/watchdog-dev` |
| 작업 저장소 | `~/watchdog-dev/watchdog-wallet` (명령은 이 폴더에서 실행한다) |
| testnet4 노드 | 데이터 폴더 `~/watchdog-testnet4`, RPC `127.0.0.1:48332`. `docs/testnet4-리허설.md` «1. testnet4 노드 띄우기»의 노드다. 만들기와 리허설이 같은 노드를 쓴다 |
| `bitcoin-cli` | 늘 `bitcoin-cli -testnet4 -datadir=$HOME/watchdog-testnet4 …` |
| 와치독 월렛용 RPC 사용자 | `watchdog`. 비밀번호는 `~/.config/watchdog-wallet/rpc-testnet4.txt`(0600)에만 있다(`prd/15` 7.1.3절) |
| Sparrow 시험 지갑 | 사람이 노트북의 Sparrow(testnet4)로 만든 시험 전용 지갑 하나. 계정 A1 «시험 네이티브»(Native Segwit, `84h/1h/0h`). 출력 descriptor는 `~/watchdog-dev/sparrow-test.txt`(0600)에 있다(`prd/15` 7.2절). 코어 지갑은 만들지 않는다 |
| 개발 인스턴스 | 포트 18791(Tor 전용 포트 18792, `prd/13` 6.9.3), 네트워크 testnet4, 데이터 폴더 `~/watchdog-dev/data`, 로그 `~/watchdog-dev/dev-instance.log`, 프로세스 번호 `~/watchdog-dev/dev-instance.pid`, 앱 비밀번호 `2100bitcoin!`(고정), 세션 쿠키 `~/watchdog-dev/dev-session.txt`(0600) |
| 점검 인스턴스(S11) | 포트 18781(Tor 전용 포트 18782), 네트워크 testnet4, 데이터 폴더 `~/watchdog-dev/check-runs/run-<시각>`, 결과 파일 `~/watchdog-dev/check-runs/last.txt` |

## 공통 사전 조건

단계마다 «공통: P1, P2 …»로 가리킨다.

| | 확인 | 명령 | 기대 출력 |
|---|---|---|---|
| P1 | 앞 단계가 끝났다 | «진행»의 앞 단계 줄, `git log --oneline -1` | 앞 단계가 `done`이고, 마지막 커밋 제목이 `[<앞 단계>] 진행 표시` |
| P2 | 작업 트리가 깨끗하다 | `git status --short` | 빈 출력 |
| P3 | testnet4 노드가 돈다 | `bitcoin-cli -testnet4 -datadir=$HOME/watchdog-testnet4 getblockcount` | 숫자 한 줄 |
| P4 | 앞 단계의 코드가 깨지지 않았다 | `go build ./...` 와 `go test ./...` | 오류 없음, `FAIL` 없음 |

- P3이 맞지 않으면(재부팅 뒤 등) «testnet4 노드 띄우기»로 띄운 뒤 다시 본다. 이것만은 멈추지 않고 한다.
- 멈춘 단계를 이어 갈 때는 P2 대신 AGENTS.md «커밋»의 이어 가기 규칙을 따른다.

## 공통 명령

### testnet4 노드 띄우기와 멈추기

```text
bitcoind -testnet4 -datadir=$HOME/watchdog-testnet4 -daemon
bitcoin-cli -testnet4 -datadir=$HOME/watchdog-testnet4 -rpcwait getblockcount
bitcoin-cli -testnet4 -datadir=$HOME/watchdog-testnet4 stop
```

- 설치 프로그램(`install.sh`)이 만든 노드는 작업 계정의 systemd 사용자 서비스 `watchdog-bitcoind-testnet4`로 돌고 재부팅 뒤에도 스스로 뜬다. `~/.config/systemd/user/watchdog-bitcoind-testnet4.service`가 있으면 위 명령을 쓰지 않는다. 노드가 꺼져 있으면 멈추고, 사람이 실행할 명령 `systemctl --user start watchdog-bitcoind-testnet4`를 보인다.
- 그 파일이 없으면(`docs/testnet4-리허설.md` 1절대로 손으로 만든 노드) 서비스가 아니다. 재부팅 뒤에는 꺼져 있으니 위 명령으로 다시 띄운다.
- 리허설 인스턴스(`watchdog-wallet@testnet4`)가 같은 노드를 쓰므로, 사람이 말하지 않으면 멈추지 않는다.

### 개발 인스턴스

사람이 단계마다 화면을 보고, 에이전트가 손 대조를 하는 인스턴스다. 저장소 루트에서 실행한다. 환경 변수는 `export`하지 않고 명령 앞에만 붙인다.

```text
# 빌드하고 띄우기
go build -o bin/watchdog-wallet ./cmd/watchdog-wallet
mkdir -p ~/watchdog-dev/data && chmod 700 ~/watchdog-dev/data
WATCHDOG_NETWORK=testnet4 WATCHDOG_DATA_DIR=$HOME/watchdog-dev/data WATCHDOG_PORT=18791 WATCHDOG_COOKIE_SECURE=0 nohup bin/watchdog-wallet serve >> ~/watchdog-dev/dev-instance.log 2>&1 & echo $! > ~/watchdog-dev/dev-instance.pid
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:18791/healthz     # 200

# 멈추기
kill "$(cat ~/watchdog-dev/dev-instance.pid)"
```

- 앱 비밀번호는 `2100bitcoin!`로 고정한다(12자). S01에서 처음 띄울 때 에이전트가 이 값으로 첫 비밀번호를 정하고, 에이전트와 사람 모두 이 값으로 로그인한다. 에이전트의 세션 쿠키는 `~/watchdog-dev/dev-session.txt`(0600)에 두고 내용은 출력하지 않는다.
- 첫 비밀번호와 로그인은 `prd/15` 7.1.2절의 명령으로 한다. `POST /setup`의 첫 실행 토큰은 `~/watchdog-dev/data/setup-token`에서 `curl --data-urlencode "setup_token@$HOME/watchdog-dev/data/setup-token"`으로 요청 본문에 바로 보낸다. 토큰은 비밀값이라 `cat` 등으로 화면에 내지 않는다. 비밀번호를 정하면 앱이 파일을 지운다.
- 이 비밀번호는 개발 인스턴스와 S11의 점검 인스턴스에만 쓰는 시험값이다(`prd/15` 7.1.2절). 메인넷 설치본과 testnet4 리허설 인스턴스의 앱 비밀번호는 사람이 화면에서 직접 정하고 대화에 넣지 않는다(INSTALL.md I06).
- `WATCHDOG_COOKIE_SECURE=0`은 testnet4에서만 받는 시험용 값이다(`prd/01` 3.6절). SSH 터널의 `http://127.0.0.1`로 로그인하려고 쓴다.
- 사람이 보는 법: 노트북 터미널에서 `ssh -L 18791:127.0.0.1:18791 bitcoin@<서버 주소>`로 접속한 채 노트북 브라우저로 `http://127.0.0.1:18791`을 열고 `2100bitcoin!`로 로그인한다. 사람은 이 인스턴스의 비밀번호를 바꾸지 않는다.
- 코드를 바꾼 단계는 단계 끝 확인 전에 멈추고 새 빌드로 다시 띄운다.
- 데이터 폴더는 단계를 넘어 이어 쓴다. 앱이 DB가 맞지 않아 시작하지 않으면 데이터 폴더를 `~/watchdog-dev/data.old-<시각>`으로 옮기고 새로 띄운 뒤 보고에 적는다. 지우지 않는다.

### 확정 기다리기

testnet4에서 보낸 거래가 블록에 들어가기를 기다린다. 블록은 평균 10분마다 나오지만 수십 분 걸릴 때도 있다.

```text
curl -s -b ~/watchdog-dev/dev-session.txt http://127.0.0.1:18791/api/accounts/<A1의 id>/transactions | jq '.transactions[] | select(.txid=="<거래 ID>") | .block_height'
```

몇 분 간격으로 보고(앱이 동기화한 뒤), 숫자가 나오면 다음으로 간다. 앱을 거치지 않고 볼 때는 `getblockcount`와 새 블록의 `getblock <해시> 1`의 `tx` 목록을 본다. 60분을 넘기면 `blocked`로 멈추고 메모에 기다린 시간과 `getblockcount`를 적는다.

## S00 준비: testnet4 노드와 Sparrow 시험 지갑

- **목표**: 블록 필터 인덱스를 켠 testnet4 노드가 초기 동기화를 마치고, 사람이 Sparrow로 만든 시험 지갑(A1)의 출력 descriptor가 `~/watchdog-dev/sparrow-test.txt`에 있고, 그 지갑에 확정된 시험 금액이 있다.
- **사전 조건**: 공통 P2, 그리고 아래.

| 확인 | 명령 | 기대 출력 |
|---|---|---|
| 작업 저장소 | `git rev-parse --show-toplevel`, `git log --oneline \| wc -l` | `…/watchdog-dev/watchdog-wallet`, 1 이상 |
| Go | `go version` | `go1.26` 이상 |
| 코어 | `command -v bitcoind bitcoin-cli`, `bitcoind --version \| head -n 1` | 경로 두 줄, v29 이상 |
| jq | `jq --version` | `jq-1.` 로 시작 |
| 포트가 비어 있다 | `ss -ltnH '( sport = :18781 or sport = :18782 or sport = :18791 or sport = :18792 )'` | 빈 출력 |

- **읽을 PRD**: `PRD.md`, `prd/01`(3.1~3.3, 3.7, 3.9), `prd/15`(7.1, 7.2, 7.3).
- **만들 것**:
  1. testnet4 노드: P3을 본다. `~/watchdog-testnet4/bitcoin.conf`가 없으면 `docs/testnet4-리허설.md` «1. testnet4 노드 띄우기»의 명령으로 만들고 띄운다. `rpcauth.py`를 찾지 못하면 멈추고 사람에게 코어 배포본을 푼 폴더를 묻는다. 이미 있으면 `prd/01` 3.9.1절의 조건(프루닝 끔, 블록 필터 인덱스 켬, RPC는 127.0.0.1의 48332)만 본다. 조건이 맞지 않으면 고치지 않고 멈춘다.
  2. 초기 동기화: `getblockchaininfo`의 `initialblockdownload`가 `false`이고 블록 필터 인덱스가 `synced`일 때까지 기다린다. 몇 시간 걸릴 수 있다. 끝나지 않았으면 `blocked`로 멈추고 메모에 블록 높이와 진행률을 적는다. 사람이 기다린 뒤 이어 간다.
  3. Sparrow 시험 지갑: `~/watchdog-dev/sparrow-test.txt`가 없으면 멈추고 사람에게 `prd/15` 7.2절의 할 일(Sparrow를 testnet4로 띄워 시험 전용 지갑을 만들고, 출력 descriptor를 그 파일에 넣고, faucet에서 Sparrow가 보이는 입금 주소로 0.001 tBTC 이상을 받기)을 알린다. 사람이 «넣었어»라고 하면 파일 권한이 600인지, descriptor가 `wpkh([지문/84h/1h/0h]tpub…` 꼴인지 본다(`h` 대신 `'`로 써도 받는다. 읽는 법은 `prd/15` 7.2절).
  4. 시험 금액: `prd/15` 7.3절의 `scantxoutset`으로 확정 잔액을 본다. 0.0005 tBTC보다 적으면 «확정 기다리기»대로 기다리고, 60분이 지나도 적으면 멈춘다.
- **만들지 않는 것**: 앱 코드, 루트의 `go.mod`, 개발 인스턴스, 코어 지갑.
- **단계 끝 확인**: 이 단계에는 앱 코드가 없어 C2~C5 대신 아래를 본다. `CLI`는 `bitcoin-cli -testnet4 -datadir=$HOME/watchdog-testnet4`다.

| 확인 | 명령 | 기대 출력 |
|---|---|---|
| 체인 | `CLI getblockchaininfo \| jq -r '.chain, .initialblockdownload'` | `testnet4`, `false` |
| 블록 필터 인덱스 | `CLI getindexinfo \| jq '."basic block filter index".synced'` | `true` |
| 코어 지갑 없음 | `CLI listwallets` | `[]` |
| 시험 금액 | `prd/15` 7.3절의 `scantxoutset` 명령의 `total_amount` | 0.0005 이상 |
| 묶인 주소 | `ss -ltnH 'sport = :48332'` | `127.0.0.1:` 줄만 |
| 권한 | `stat -c '%a %n' ~/.config/watchdog-wallet/rpc-testnet4.txt ~/watchdog-testnet4/bitcoin.conf ~/watchdog-dev/sparrow-test.txt` | `600` 세 줄 |
| C1 | `gofmt -l .` | 빈 출력 |
| 작업 트리 | `git status --short` | 빈 출력 |

  보고에 «인자 없는 `bitcoin-cli`와 포트 8332를 쓰지 않았다»를 적는다. 커밋은 진행 표시 커밋 하나다.
- **사람이 멈추는 곳**: 권한 승인 창에 답한다. testnet4 초기 동기화를 기다린다. 노트북에 Sparrow를 설치해 시험 지갑을 만들고 faucet에서 시험 금액을 받는다. 이 지갑의 니모닉은 Sparrow 밖으로 꺼내지 않고 대화에 넣지 않으며, 메인넷과 하드월렛에 쓰지 않는다. 진행 표시 커밋이 git 사용자 이름이 없어 실패하면 멈추고, 사람이 에이전트 밖의 터미널에서 `git config --global user.name`과 `user.email`을 정한다(값은 대화에 넣지 않는다).

## S01 뼈대와 로그인

- **목표**: 단일 바이너리 웹 서버, SQLite, 설정과 데이터 폴더 잠금, 첫 비밀번호, 로그인, 세션, CSRF 막기, 보안 헤더, 요청 크기 제한, 비밀번호 바꾸기.
- **사전 조건**: 공통 P1, P2, P3. 그리고 `ss -ltnH '( sport = :18791 or sport = :18792 )'`이 빈 출력.
- **읽을 PRD**: `PRD.md`, `prd/01`(3.1~3.8), `prd/02`(4.1, 4.2의 공통 표와 세션 표), `prd/03`(5.1, 5.2, 5.3의 아래 경로), `prd/04`(5.5의 `/api/status`), `prd/05`(6.2. 6.2.8은 빼고), `prd/14`(6.12.1의 `serve`, `version`, 잠금).
- **만들 것**:
  - 저장소 배치, `go.mod`, README, 빌드 명령: `prd/01` 3.1~3.3. `.gitignore`(3.7절)는 스타터 키트에 있는 것을 쓴다.
  - 설정, 포트, 데이터 폴더: `prd/01` 3.5, 3.6. 127.0.0.1에만 묶는다.
  - SQLite 공통과 이 단계의 표: `prd/02` 4.1, 4.2.
  - 경로: `GET /healthz`, `GET /static/…`, 기본 틀 `GET /`, `/setup`, `/login`, `POST /logout`, `/settings`의 비밀번호 바꾸기(`prd/03` 5.3), 상태 코드와 문구(5.2).
  - `/api/status`의 최소 꼴: `network`, `app_version`, `schema_version`, `config`, `node.configured: false`(`prd/04` 5.5).
  - 인증과 보안: `prd/05` 6.2.1~6.2.7, 6.2.9. 첫 실행 토큰 파일과 `/setup`의 토큰 칸(6.2.1), 기기 쿠키와 두 갈래 로그인 실패 제한(6.2.2), 비밀번호 바꾸기의 현재 비밀번호 실패 제한(6.2.4)을 포함한다. 데이터 폴더의 `setup-token`은 `prd/01` 3.5.
  - 하위 명령 `serve`, `version`과 데이터 폴더 잠금: `prd/14` 6.12.1.
- **만들지 않는 것**: RPC 설정(S02), 계정(S03), 동기화(S04), manifest, 서비스 워커, 오프라인 화면, Tor 칸과 Tor 전용 포트(S07), `reset-secrets`(S02), `backup`(S10).
- **단계 끝 확인**:
  - argon2id, 세션 만료, CSRF 판정, 로그인 시도 제한(기기 쿠키가 맞는 쪽과 아닌 쪽을 따로 세는지, 비밀번호를 바꾸면 예전 기기 쿠키가 맞지 않는지), 비밀번호 바꾸기의 실패 제한, 첫 실행 토큰(토큰 없음과 틀린 토큰은 403, 맞으면 303과 파일 삭제)을 판정하는 단위 테스트가 있고 통과한다. 테스트 이름을 보고에 적는다.
  - `prd/01` 3.8절의 저장소 검사 1~4.
  - 개발 인스턴스를 처음 띄우고 첫 비밀번호를 `2100bitcoin!`로 정한다(«개발 인스턴스», `setup_token`은 파일에서 보낸다). `POST /setup`이 303이고 그 뒤 `~/watchdog-dev/data/setup-token`이 없다. `/healthz`가 200, `ss -ltnH 'sport = :18791'`이 `127.0.0.1:18791` 한 줄, `bin/watchdog-wallet version`이 판 번호.
- **사람**: 개발 인스턴스를 열어 `2100bitcoin!`로 로그인하고 설정 화면을 본다(권함).

## S02 코어 RPC와 노드 상태

- **목표**: 직접 만든 JSON-RPC 클라이언트, RPC 설정 저장과 AES-GCM 암호화, 체인이 다르면 거부, 노드 상태 화면, 연결 실패 표시, `reset-secrets`.
- **사전 조건**: 공통 P1~P4.
- **읽을 PRD**: `PRD.md`, `prd/06`(6.1, 6.3), `prd/05`(6.2.8), `prd/14`(6.12.1의 `reset-secrets`), `prd/03`(5.3의 설정 경로, 5.6의 노드 표지), `prd/04`(`/api/status`의 `node`).
- **만들 것**:
  - 금액과 수수료율 바꾸기, JSON-RPC 클라이언트, 부르는 RPC 표: `prd/06` 6.1.1~6.1.3.
  - RPC 설정 입력과 저장: 6.3.1, 6.3.2(5단계는 빼고). 비밀값 저장: `prd/05` 6.2.8.
  - 노드 상태와 연결 실패: 6.3.3, 6.3.4. 화면의 노드 표지: `prd/03` 5.6. `/api/status`의 `node`.
  - `reset-secrets`: `prd/14` 6.12.1.
- **만들지 않는 것**: 6.3.2의 5단계(S04), 계정.
- **단계 끝 확인**:
  - `net/http/httptest`로 만든 가짜 RPC 서버로 체인 불일치와 연결 실패를 판정하는 단위 테스트가 통과한다.
  - 개발 인스턴스에 testnet4 RPC 설정(127.0.0.1, 48332, `watchdog`)이 없으면 에이전트가 넣는다. 비밀번호는 `~/.config/watchdog-wallet/rpc-testnet4.txt`에서 파일로 읽어 보낸다(`prd/15` 7.1.3절). `/api/status`의 `node`에서 체인이 `testnet4`이고 연결됨이다.
  - 개발 인스턴스 DB에 RPC 비밀번호가 평문으로 없다. 아래 명령의 출력이 모두 `:0`으로 끝난다(비밀번호는 명령줄과 화면에 나오지 않는다).

```text
grep -c -a -F -f <(sed -n '/^Your password:/{n;p;q}' ~/.config/watchdog-wallet/rpc-testnet4.txt) ~/watchdog-dev/data/watchdog.db*
```

  - 저장소 검사 6(커밋 뒤): `prd/01` 3.8절이 허용한 줄만 나온다.
- **사람**: 개발 인스턴스의 노드 상태 화면을 본다(권함). 설정 화면에 RPC 정보를 손으로 넣어 보려면 비밀번호를 에이전트 밖의 터미널에서 `~/.config/watchdog-wallet/rpc-testnet4.txt`의 `Your password:` 다음 줄로 읽는다.

## S03 계정 등록

- **목표**: 확장 공개 키 형식 검사, ypub와 zpub 정규화, 키 출처, descriptor와 첫 주소, 확장 개인 키와 니모닉 거부, 중복 거부, 삭제.
- **사전 조건**: 공통 P1~P4.
- **읽을 PRD**: `PRD.md`, `prd/07`(6.4), `prd/02`(4.2의 `accounts`, `addresses`), `prd/03`(계정 경로와 화면), `prd/04`(계정, 주소 API).
- **만들 것**: `prd/07` 6.4.1~6.4.7. 6.4.2의 10단계와 6.4.7의 2단계는 빼고, 표와 화면과 API는 위 절대로.
- **만들지 않는 것**: 동기화 대기 줄에 넣기(6.4.2의 10단계, S04), 동기화 취소(6.4.7의 2단계, S05).
- **단계 끝 확인**:
  - 정규화, 비밀값 판정, 키 출처 검사의 단위 테스트가 통과한다. 시험값에 실제 확장 개인 키 문자열을 쓰지 않는다.
  - 저장소 검사 2, 그리고 커밋 뒤 저장소 검사 5.
  - 에이전트가 `~/watchdog-dev/sparrow-test.txt`의 descriptor에서 지문, 파생 경로, tpub을 읽어 개발 인스턴스에 A1(`prd/15` 7.2절)을 API로 등록하고, 앱이 만든 첫 입금 주소를 `deriveaddresses` 결과와 견준다. 보고에 키 출처와 첫 주소, 견준 결과를 싣는다(Sparrow 시험 지갑의 시험값이다).
- **사람**: 개발 인스턴스의 계정 화면에서 첫 입금 주소를 Sparrow의 Receive 화면 주소와 견준다(권함).

## S04 첫 동기화와 대기 줄

- **목표**: 블록 높이 0부터 최종 블록까지 한 번 훑는 첫 동기화, 묶음 처리와 체크포인트, 주소 범위 넓히기와 되짚기, 대기 줄과 일꾼, 실행 기록, `/sync`의 최소 꼴.
- **사전 조건**: 공통 P1~P4.
- **읽을 PRD**: `PRD.md`, `prd/08` 전부, `prd/02`(4.2의 `utxos`, `spends`, `transactions`, 동기화 표, 4.3), `prd/03`(동기화 경로와 진행 화면), `prd/04`(UTXO, 거래, 동기화 API), `prd/06`(6.1.3, 6.3.2의 5단계), `prd/07`(6.4.2의 10단계, 6.4.7의 1단계).
- **만들 것**: `prd/08` 6.5.1~6.5.5, 6.5.7의 대기 줄과 일꾼과 수동 실행, 6.5.9의 실행 기록. 6.3.2의 5단계, 6.4.2의 10단계, 6.4.7의 1단계(2단계는 기다리기만). 화면과 API는 위 절대로.
- **만들지 않는 것**: 멤풀 반영, 재조직 처리, 자동 주기, 취소, 이어받기(S05). 6.5.3의 해시 비교에서 다르면 `error`로 끝내기까지만 한다. 수수료(S06).
- **단계 끝 확인**:
  - 묶음 처리와 주소 범위 넓히기의 단위 테스트가 통과한다.
  - 손 대조: A1에 미확인 거래가 없을 때 개발 인스턴스의 A1을 동기화하고, 확정 잔액과 확정 UTXO를 `prd/15` 7.3절의 `scantxoutset` 결과와 표로 견준다(Sparrow 시험 지갑의 시험값).
  - 첫 동기화는 블록 0부터 testnet4 전체를 훑어 수십 분 걸릴 수 있다. `/api/sync/status`를 몇 분 간격으로 보며 끝날 때까지 기다린다.
- **사람**: `/sync` 화면에서 동기화가 끝나고 잔액이 보이는지 본다(권함).

## S05 증분, 재조직, 취소, 이어받기, 멤풀

- **목표**: 새 블록만 받는 증분 동기화, 기준 확인과 마감 확인, 재조직 처리, 자동 주기, 취소, 재시작 뒤 이어받기, 진행률, 멤풀의 미확인 거래.
- **사전 조건**: 공통 P1~P4.
- **읽을 PRD**: `PRD.md`, `prd/09` 전부, `prd/08`(6.5.3, 6.5.4, 6.5.7, 6.5.9), `prd/03`(상태 글자, «다시 수집 중», 진행 화면의 취소 단추), `prd/14`(6.12.1의 `SIGTERM`, `SIGINT`), `prd/07`(6.4.7의 2단계).
- **만들 것**: `prd/09` 6.5.6, 6.5.8, 6.5.11, 6.5.12. `prd/08` 6.5.3의 증분 단계와 마감 확인, 6.5.4의 기준 확인, 6.5.7의 자동 주기, 6.5.9의 진행률. 계정 지우기의 취소(6.4.7의 2단계), 종료 신호 처리.
- **만들지 않는 것**: 화면의 수수료와 대시보드(S06).
- **단계 끝 확인**:
  - `prd/09` 6.5.6절 «확인하는 시험»의 단위 테스트 네 경우가 통과한다.
  - 취소와 이어받기의 단위 테스트가 통과한다.
  - 멤풀의 미확인 거래는 단위 테스트로 판정한다. 실제 testnet4 거래가 미확인에서 확정으로 바뀌는 것은 S09의 전파 거래로 본다.
  - 재조직은 testnet4에서 일으킬 수 없어 단위 테스트로만 판정한다.
- **사람**: 없음.

## S06 대시보드, 주소, UTXO, 거래 화면과 수수료

- **목표**: 대시보드, 주소 목록과 주소 검색, UTXO 목록과 재사용 표시, 소액 점검, 거래 목록과 수수료, 쪽 나누기. 화면 시각은 서버 현지 시간대로 보인다.
- **사전 조건**: 공통 P1~P4.
- **읽을 PRD**: `PRD.md`, `prd/03`(5.3, 5.4, 5.6), `prd/10`(6.5.10, 6.6.1, 6.6.2), `prd/02`(4.1의 시각, 4.3), `prd/04`(해당 API), `prd/08`(6.5.3의 3단계와 10단계).
- **만들 것**: 화면과 경로: `prd/03` 5.4의 대시보드, 주소, UTXO, 점검, 거래, 쪽 나누기, `/fragments/node`, 5.6의 표지. 주소 검색: 6.5.10. 수수료: 6.6.1, 6.6.2와 6.5.3의 10단계. 6.5.3의 3단계.
- **만들지 않는 것**: 전송 화면과 계정 요약의 전송 단추, 수수료율 제안(S08).
- **단계 끝 확인**:
  - 수수료 계산, 음수 금액 표시, 쪽 나누기의 단위 테스트가 통과한다.
  - 개발 인스턴스: A1 거래 하나의 `fee_sats`가 그 블록 `getblock <해시> 2`의 그 거래 `fee`(sats로 바꾼 값)와 같다(`prd/15` 7.3절). 앱이 수수료를 보이는 거래로 고른다.
- **사람**: 대시보드와 거래 목록을 보고, 잔액을 Sparrow 시험 지갑의 잔액과 견준다(권함. Sparrow가 서버에 연결돼 있을 때).

## S07 접속 준비와 PWA

- **목표**: 127.0.0.1에만 묶기, 프록시 뒤 접속과 Host 허용 목록, Tor 전용 포트(앱 포트 + 1)와 그 포트의 Tor 검사, 앱 포트의 `.onion` Host 거부, Tor 설정 칸, 설정 화면의 접속 안내, manifest, 서비스 워커, 오프라인 화면, Tor 설정 예.
- **사전 조건**: 공통 P1~P4. 그리고 `ls web/static/icons/`에 스타터 키트의 아이콘 PNG가 있다.
- **읽을 PRD**: `PRD.md`, `prd/13`(6.9.1~6.9.4, 6.11), `prd/02`(4.2의 `tor_settings`), `prd/03`(설정 화면의 접속 안내와 Tor 칸, PWA 경로), `prd/04`(`/api/status`의 `tor`), `prd/01`(3.1의 `deploy/tor/`와 `web/static/`).
- **만들 것**: `prd/13` 6.9.1~6.9.4의 앱 쪽 동작, 6.11.1~6.11.3. Tor 전용 포트는 `serve`가 앱 포트와 함께 여는 두 번째 리스너이고, 열지 못하면 경고만 남기고 앱 포트는 그대로 연다(6.9.3). 설정 화면의 `HiddenServicePort` 안내 줄은 Tor 전용 포트로 쓴다. 아이콘은 스타터 키트의 `web/static/icons/`의 PNG(`prd/13` 6.11.1절이 정한 `icon-192.png`, `icon-512.png`, `icon-maskable-512.png`와 apple-touch 180)을 그대로 쓴다. 새로 그리거나 바꾸지 않는다. 미리 캐시 목록에는 이 단계까지 있는 파일만 넣는다. `deploy/tor/watchdog-wallet.torrc.example`(연결 포트는 Tor 전용 포트 8781).
- **만들지 않는 것**: `tailscale serve` 실행, Tor 설치(사람이 설치본에서 한다), QR 파일의 미리 캐시(S09), 아이콘 그리기.
- **단계 끝 확인**:
  - Host 허용 목록, 앱 포트의 `.onion` 거부, Tor 전용 포트의 Tor 검사(꺼져 있으면 Host가 `127.0.0.1`이나 `.ts.net` 이름이어도 403, 켜져 있으면 저장한 onion 주소만 통과), manifest와 서비스 워커 응답의 단위 테스트가 통과한다.
  - `ss -ltnH '( sport = :18791 or sport = :18792 )'`이 `127.0.0.1:18791`과 `127.0.0.1:18792` 두 줄이다.
  - `curl -s -o /dev/null -w '%{http_code}\n' -H 'Host: example.invalid' http://127.0.0.1:18791/login`이 `prd/13` 6.9.4절의 상태 코드다.
  - 개발 인스턴스의 Tor 설정은 꺼 둔 채로 둔다. `curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:18792/login`과 `curl -s -o /dev/null -w '%{http_code}\n' -H 'Host: example.onion' http://127.0.0.1:18791/login`이 모두 403이다(`prd/13` 6.9.3).
- **사람**: 없음. HTTPS, 홈 화면 설치, Tor 브라우저는 이 방법에서 확인하지 않는다.

## S08 전송 초안과 서명 전 PSBT

- **목표**: 수수료율 제안과 입력 검사, 쓸 수 있는 UTXO, UTXO 고르기, 잔돈 주소, 서명 전 PSBT, 키 출처 채우기, 초안 화면과 목록과 지우기, 계정 요약의 전송 단추.
- **사전 조건**: 공통 P1~P4.
- **읽을 PRD**: `PRD.md`, `prd/10`(6.6.3, 6.6.4), `prd/11` 전부, `prd/06`(6.1.1, 6.1.3), `prd/02`(4.2의 초안 표들), `prd/03`(전송 경로와 초안 화면), `prd/04`(`/api/fee-rate`, 초안 API), `prd/07`(6.4.4).
- **만들 것**: `prd/10` 6.6.3, 6.6.4. `prd/11` 6.7.1~6.7.5. PSBT는 `prd/06` 6.1.3과 `prd/11` 6.7.4의 인자대로 거래 버전 2, PSBT 버전 0으로 만든다.
- **만들지 않는 것**: 내보내기, 들여오기, 전파, UTXO 나누기와 합치기(S09).
- **단계 끝 확인**:
  - UTXO 고르기, 수수료율 하한, 6.6.3의 세 경우(추정값이 있을 때, 없을 때, 둘 다 실패할 때. 가짜 RPC 서버로)의 단위 테스트가 통과한다.
  - 개발 인스턴스에서 A1 계정의 초안 하나를 만들고, `decodepsbt` 결과에 최상위 `tx`가 있고 `psbt_version`이 0이며, 입력의 마스터 지문과 파생 경로가 등록한 키 출처와 같은지 견준다.
- **사람**: 초안 화면을 본다(권함).

## S09 내보내기, 들여오기, 전파, 나누기와 합치기

- **목표**: 텍스트, 파일, 단일 QR, BBQr 내보내기, 카메라와 그림 파일의 QR 읽기, 서명본 들여오기와 검증, `testmempoolaccept`, 전파, UTXO 나누기와 합치기.
- **사전 조건**: 공통 P1~P4. 그리고 `test -f web/static/vendor/qr-decode.min.js && echo ok`가 `ok`.
- **읽을 PRD**: `PRD.md`, `prd/12` 전부, `prd/11`(6.7.5), `prd/13`(6.11.2), `prd/07`(6.4.4의 서명본 글자), `prd/01`(3.4의 브라우저 파일, 3.7).
- **만들 것**: `prd/12` 6.7.6~6.7.9, 6.8. UR 조각의 전체 개수 상한(6.7.7)을 포함한다. QR 읽기는 스타터 키트의 `web/static/vendor/qr-decode.min.js`를 쓰고 다시 묶지 않는다. 미리 캐시 목록에 QR 파일을 더하고 캐시 판 번호를 올린다(6.11.2). 초안 화면의 대조 항목과 전파 단추(6.7.5).
- **만들지 않는 것**: `backup`, 서비스 틀(S10).
- **단계 끝 확인**:
  - BBQr 조각과 서명본 대조의 단위 테스트가 통과한다.
  - UR 조각의 전체 개수 상한(1~3,000 밖이면 디코더에 넣지 않는다, `prd/12` 6.7.7)은 브라우저 스크립트라 단위 테스트가 없다. 검토하는 쪽이 `web/static/js/qr-scan.js`를 6.7.7절과 대조한다.
  - `web/static/vendor/`의 파일마다 `sha256sum` 결과가 `VERSIONS.txt`의 값과 같다.
  - 개발 인스턴스: A1의 초안 하나를 만든다(받는 곳은 A1의 다음 입금 주소, 2만 sats. 시험 금액이 밖으로 나가지 않게). 그리고 멈추고 사람에게 서명을 맡긴다(아래 «사람»). 사람이 «서명본을 들여왔어»라고 하면 초안의 검증 결과와 `testmempoolaccept` 결과를 보고 전파한다. 전파 직후 그 거래가 A1에 미확인으로 나타나는지, «확정 기다리기» 뒤 확정으로 바뀌는지 API로 본다.
- **사람**: 개발 인스턴스를 브라우저로 열어 서명 전 PSBT를 QR이나 파일로 Sparrow 시험 지갑에 넘기고, Sparrow 화면에서 받는 주소, 금액, 잔돈을 대조해 서명한 뒤 서명본을 브라우저로 들여온다(카메라 QR 읽기나 파일). 끝나면 «서명본을 들여왔어»라고 말한다. 하드월렛은 이 방법에서 확인하지 않는다.

## S10 운영 명령과 서비스 틀

- **목표**: `backup` 하위 명령, systemd 서비스 틀, 배포 빌드.
- **사전 조건**: 공통 P1~P4. 그리고 `command -v systemd-analyze`가 경로 한 줄.
- **읽을 PRD**: `PRD.md`, `prd/14` 전부, `prd/01`(3.1의 `deploy/systemd/`, 3.2의 배포 빌드).
- **만들 것**: `prd/14` 6.12.2의 `backup`, 6.12.3의 `deploy/systemd/watchdog-wallet@.service`(`__USER__`를 그대로 둔다). 배포 빌드: `prd/01` 3.2.
- **만들지 않는 것**: 서비스 설치(sudo. 설치본에서 사람이 `setup.sh`로 한다).
- **단계 끝 확인**:
  - `systemd-analyze verify deploy/systemd/watchdog-wallet@.service`에 오류가 없다.
  - 배포 빌드 뒤 `bin/watchdog-wallet version`이 판 번호.
  - 백업과 되살리기: `WATCHDOG_NETWORK=testnet4 WATCHDOG_DATA_DIR=$HOME/watchdog-dev/data bin/watchdog-wallet backup -out ~/watchdog-dev/backup-check/<시각>` 뒤 `stat -c '%a %n'`으로 세 파일이 0600인지 본다(내용은 출력하지 않는다). 개발 인스턴스를 멈추고, 백업의 `watchdog.db`와 `secret.key`를 `~/watchdog-dev/restore-check/<시각>`(0700)에 넣어 그 폴더로 포트 18791에 띄운 뒤 `/api/accounts`의 계정 수가 백업 전과 같은지 본다. 그 인스턴스를 멈추고 원래 개발 인스턴스를 다시 띄운다.
  - 저장소 검사 6(커밋 뒤): `prd/01` 3.8절의 기대 출력.
- **사람**: 없음.

## S11 전체 점검과 검수

- **목표**: 새 데이터 폴더로 띄운 점검 인스턴스에서 처음부터 끝까지 한 번 돌려 코어 조회 결과와 대조하고, 단위 테스트 전체와 저장소 검사 1~6을 통과하고, 사람이 검수할 자료를 모은다.
- **사전 조건**: 공통 P1~P4. 그리고 아래.

| 확인 | 명령 | 기대 출력 |
|---|---|---|
| 점검 인스턴스 포트 | `ss -ltnH '( sport = :18781 or sport = :18782 )'` | 빈 출력 |
| 노드 동기화 | `bitcoin-cli -testnet4 -datadir=$HOME/watchdog-testnet4 getblockchaininfo \| jq .initialblockdownload` | `false` |
| 시험 금액 | `prd/15` 7.3절의 `scantxoutset` 명령의 `total_amount` | 0.0003 이상 |
| 셸에 남은 변수 | `env \| grep -c '^WATCHDOG_'` | `0` |

- **읽을 PRD**: `PRD.md`, `prd/15` 전부, `prd/01`(3.8), `prd/05`, `prd/07`(6.4.4).
- **할 일**: 순서와 판정은 `prd/15` 7.4절이다.
  1. 개발 인스턴스를 멈춘다. 같은 노드에서 두 인스턴스가 함께 동기화하면 코어의 블록 훑기가 겹친다.
  2. `go test -count=1 ./...`, C1~C5, 저장소 검사 1~6을 돌린다.
  3. 점검 인스턴스: 새 데이터 폴더 `~/watchdog-dev/check-runs/run-<시각>`(0700)으로 포트 18781(Tor 전용 포트 18782)에 띄운다. 첫 비밀번호 `2100bitcoin!`(`setup_token`은 `$RUN/setup-token`에서 파일로 보내고 값을 출력하지 않는다, `prd/15` 7.1.2), RPC 설정, A1 등록, 첫 동기화, 잔액과 UTXO와 수수료 대조(7.3절), 초안 → 사람의 Sparrow 서명과 들여오기(멈추고 맡긴다) → 전파 → 확정 → 거래 목록 확인을 차례로 한다. 오래 걸리는 명령은 `nohup`으로 띄워 기다린다.
  4. 점검 인스턴스의 로그에서 `prd/05` 6.2.9절이 금지한 값의 꼴을 찾는다. 명령과 줄 수만 적고 값은 출력하지 않는다.
  5. 결과를 `~/watchdog-dev/check-runs/last.txt`에 항목마다 한 줄로 적고, 마지막 줄을 `점검: 통과` 또는 `점검: 실패 <처음 실패한 항목>`으로 쓴다.
  6. 실패가 있으면 앞 항목부터 고친다. 고치는 일은 AGENTS.md의 역할대로 만드는 쪽에 맡기고 검토를 받는다. 고친 뒤 2부터 다시 한다. 세 번째에도 실패가 남으면 멈추고 메모에 남은 실패와 차례마다 고친 것을 적는다. 실패가 앱이 아닌 환경(노드, 포트, 디스크, 확정 지연)에서 나면 고치지 않고 바로 멈춘다.
  7. 점검 인스턴스를 멈춘다. 데이터 폴더는 지우지 않는다.
  8. 검수 자료를 보고에 모은다: `last.txt`의 내용, 저장소 검사 1~6의 출력, `git log --oneline`의 단계 커밋 목록, 4의 명령과 줄 수.
  9. 커밋: 고친 코드가 있으면 `[S11] 전체 점검과 검수`로 커밋하고 본문에 고친 것과 `last.txt`의 마지막 줄을 적는다. 고친 코드가 없으면 같은 제목과 본문으로 빈 커밋(`git commit --allow-empty`)을 한다. 그다음 진행 표시 커밋.
- **단계 끝 확인**: `last.txt`의 마지막 줄이 `점검: 통과`, 저장소 검사 1~6이 `prd/01` 3.8절의 기대 출력과 같다.
- **사람이 멈추는 곳**: 첫 동기화와 확정을 기다린다(합쳐 한 시간 넘게 걸릴 수 있다). 점검 인스턴스의 초안을 Sparrow 시험 지갑으로 서명해 들여온다(S09와 같은 일). 세 번 실패하거나 위의 경우로 멈추면 보고를 읽고 판단한다. 끝나면 사람이 `prd/15` 7.5절의 점검표로 직접 검수하고(니모닉과 개인 키를 받는 곳이 없는지, 와치독 월렛이 스스로 외부 서비스에 연결하는 곳이 없는지 등), `docs/testnet4-리허설.md`대로 리허설한다.

## S11 뒤: 내 빌드로 갈아 끼우기(단계가 아니다)

설치본(`~/watchdog-install`, 메인넷)을 그대로 써도 된다. 실행 파일만 내 빌드로 바꾸고 싶을 때만 한다. 이 저장소의 에이전트는 빌드와 명령 안내까지만 하고, 설치본은 건드리지 않는다.

- 요청문: «배포 빌드를 만들고 setup.sh wallet으로 바꿀 명령을 보여 줘.»
- 에이전트: S11이 `done`인지 보고, `prd/01` 3.2절의 배포 빌드로 `bin/watchdog-wallet`을 만들고 `version`을 보인다. 그다음 사람이 실행할 명령을 글자 그대로 보이고 멈춘다.

```text
sudo ~/watchdog-install/setup.sh wallet mainnet ~/watchdog-dev/watchdog-wallet/bin/watchdog-wallet
```

- 사람: 먼저 설치본 쪽 세션에서 INSTALL.md의 O1로 백업한다. 명령을 실행한 뒤 설치본 쪽 세션에서 O2로 상태를 확인하고, 브라우저로 로그인, 잔액, 거래를 본다. 안 되면 같은 하위 명령에 설치본의 실행 파일(`~/watchdog-install/watchdog-wallet/bin/watchdog-wallet`)을 넘겨 되돌린다. 설치본이 없으면 INSTALL.md의 I00~I04를 먼저 한다.
- 같은 PRD로 만든 두 빌드 사이에 DB가 그대로 이어지는지는 아직 확인되지 않았다. 바꾸기 전에 백업을 꼭 받는다.
