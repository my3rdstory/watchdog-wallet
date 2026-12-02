# ROADMAP - 와치독 월렛 직접 만들기

와치독 월렛을 regtest에서 단계별로 만드는 순서다. 무엇을 만드는지는 `PRD.md`와 `prd/`가, 늘 지킬 규칙은 `AGENTS.md`가 정한다. 이 파일은 단계마다 무엇을 확인하고, 무엇을 읽고, 무엇을 만들고, 어떻게 끝났다고 판정하는지 정한다.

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
- 단계 정의의 칸: 목표, 사전 조건(명령과 기대 출력), 읽을 PRD, 만들 것(PRD의 절을 가리킨다. 동작의 세부는 PRD가 정한다), 만들지 않는 것, 단계 끝 확인(AGENTS.md의 C1~C5에 더하는 것), 사람이 멈추는 곳, 관련 수용 테스트 영역.
- «사람: (권함)»은 사람이 해 보면 좋은 일이다. 에이전트는 그 일 때문에 멈추지 않고, 끝 보고의 «사람이 할 일»에 적는다. «(권함)»이 없는 사람 일에서는 멈춘다.
- **수용 테스트는 S11에서 한 번에 돌린다.** S00~S10은 공통 확인과 단계의 확인만 한다. «관련 수용 테스트 영역»은 그 단계의 코드가 S11에서 판정받는 영역이다. S11에서 그 영역이 실패하면 그 단계의 PRD 절부터 다시 읽는다.
- 수용 테스트 실행기는 실패가 나도 끝까지 돌고, 요약 줄에 처음 실패한 테스트 ID를 적는다(`prd/15` 7.1.4절). 실행기가 `NOTRUN` 줄을 내면 이 전제와 맞지 않는 판이므로 멈추고 알린다.

## 정한 값

| 항목 | 값 |
|---|---|
| 만들기 폴더 | `~/watchdog-dev` |
| 작업 저장소 | `~/watchdog-dev/watchdog-wallet` (명령은 이 폴더에서 실행한다) |
| regtest 노드 | 데이터 폴더 `~/watchdog-dev/regtest`, RPC `127.0.0.1:18443`, P2P `127.0.0.1:18444` |
| `bitcoin-cli` | 늘 `bitcoin-cli -regtest -datadir=$HOME/watchdog-dev/regtest …` |
| 와치독 월렛용 RPC 사용자 | `watchdog`. 비밀번호는 `acceptance/regtest.env`(0600)에만 둔다 |
| 코어 지갑 | 채굴 지갑 `miner`, 시험용 서명 지갑 `signer`, 정답 지갑 `answer`(`prd/15` 7.2절) |
| 개발 인스턴스 | 포트 18791, 데이터 폴더 `~/watchdog-dev/data`, 로그 `~/watchdog-dev/dev-instance.log`, 프로세스 번호 `~/watchdog-dev/dev-instance.pid`, 앱 비밀번호 `2100bitcoin!`(고정), 세션 쿠키 `~/watchdog-dev/dev-session.txt`(0600) |
| 수용 테스트 | 앱 포트 18781, `WATCHDOG_TEST_ROOT=$HOME/watchdog-dev/acceptance-runs`, 결과 파일 `~/watchdog-dev/acceptance-runs/last.txt` |

## 공통 사전 조건

단계마다 «공통: P1, P2 …»로 가리킨다.

| | 확인 | 명령 | 기대 출력 |
|---|---|---|---|
| P1 | 앞 단계가 끝났다 | «진행»의 앞 단계 줄, `git log --oneline -1` | 앞 단계가 `done`이고, 마지막 커밋 제목이 `[<앞 단계>] 진행 표시` |
| P2 | 작업 트리가 깨끗하다 | `git status --short` | 빈 출력 |
| P3 | regtest 노드가 돈다 | `bitcoin-cli -regtest -datadir=$HOME/watchdog-dev/regtest getblockcount` | 숫자 한 줄 |
| P4 | 앞 단계의 코드가 깨지지 않았다 | `go build ./...` 와 `go test ./...` | 오류 없음, `FAIL` 없음 |

- P3이 맞지 않으면(재부팅 뒤 등) «regtest 노드 띄우기»로 띄운 뒤 다시 본다. 이것만은 멈추지 않고 한다.
- 멈춘 단계를 이어 갈 때는 P2 대신 AGENTS.md «커밋»의 이어 가기 규칙을 따른다.

## 공통 명령

### regtest 노드 띄우기와 멈추기

```text
bitcoind -regtest -datadir=$HOME/watchdog-dev/regtest -daemon
bitcoin-cli -regtest -datadir=$HOME/watchdog-dev/regtest -rpcwait getblockcount
bitcoin-cli -regtest -datadir=$HOME/watchdog-dev/regtest stop
```

regtest 노드는 서비스가 아니다. 재부팅 뒤에는 꺼져 있으니 다시 띄운다.

### 개발 인스턴스

사람이 단계마다 화면을 보고, 에이전트가 손 대조를 하는 인스턴스다. 저장소 루트에서 실행한다. 환경 변수는 `export`하지 않고 명령 앞에만 붙인다.

```text
# 빌드하고 띄우기
go build -o bin/watchdog-wallet ./cmd/watchdog-wallet
mkdir -p ~/watchdog-dev/data && chmod 700 ~/watchdog-dev/data
WATCHDOG_NETWORK=regtest WATCHDOG_DATA_DIR=$HOME/watchdog-dev/data WATCHDOG_PORT=18791 WATCHDOG_COOKIE_SECURE=0 nohup bin/watchdog-wallet serve >> ~/watchdog-dev/dev-instance.log 2>&1 & echo $! > ~/watchdog-dev/dev-instance.pid
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:18791/healthz     # 200

# 멈추기
kill "$(cat ~/watchdog-dev/dev-instance.pid)"
```

- 앱 비밀번호는 `2100bitcoin!`로 고정한다(12자). S01에서 처음 띄울 때 에이전트가 이 값으로 첫 비밀번호를 정하고, 에이전트와 사람 모두 이 값으로 로그인한다. 에이전트의 세션 쿠키는 `~/watchdog-dev/dev-session.txt`(0600)에 두고 내용은 출력하지 않는다.
- 이 비밀번호는 regtest 개발 인스턴스에만 쓴다. 메인넷 설치본의 앱 비밀번호는 사람이 화면에서 직접 정하고 대화에 넣지 않는다(INSTALL.md I06). 수용 테스트의 시험 비밀번호는 `prd/15` 7.1.2절의 값 그대로다.
- 사람이 보는 법: 노트북 터미널에서 `ssh -L 18791:127.0.0.1:18791 bitcoin@<서버 주소>`로 접속한 채 노트북 브라우저로 `http://127.0.0.1:18791`을 열고 `2100bitcoin!`로 로그인한다. 사람은 이 인스턴스의 비밀번호를 바꾸지 않는다.
- 코드를 바꾼 단계는 단계 끝 확인 전에 멈추고 새 빌드로 다시 띄운다.
- 데이터 폴더는 단계를 넘어 이어 쓴다. 앱이 DB가 맞지 않아 시작하지 않으면 데이터 폴더를 `~/watchdog-dev/data.old-<시각>`으로 옮기고 새로 띄운 뒤 보고에 적는다. 지우지 않는다.

### 수용 테스트 돌리기(S11)

```text
mkdir -p ~/watchdog-dev/acceptance-runs
WATCHDOG_TEST_ROOT=$HOME/watchdog-dev/acceptance-runs nohup sh -c 'acceptance/run-regtest.sh; echo "exit=$?"' > ~/watchdog-dev/acceptance-runs/last.txt 2>&1 &
tail -n 3 ~/watchdog-dev/acceptance-runs/last.txt
```

마지막 줄에 `exit=`가 나올 때까지 몇 분 간격으로 `tail`만 본다. 도중에 끊지 않는다. 끊긴 실행이 남긴 앱은 그 실행 데이터 폴더의 `app.pid`로 멈춘다(`prd/15` 7.1.4절).

### regtest 새로 만들기(사람이 말할 때만)

수용 테스트가 regtest 체인이 자라 시간 초과로 실패할 때처럼, 사람이 «regtest를 새로 만들어 줘»라고 할 때만 한다.

1. 개발 인스턴스와 regtest 노드를 멈춘다.
2. `~/watchdog-dev/regtest`를 `~/watchdog-dev/regtest.old-<시각>`으로, `~/watchdog-dev/data`를 `~/watchdog-dev/data.old-<시각>`으로 옮긴다. 지우지 않는다.
3. S00의 «만들 것» 1~7을 다시 한다. 시험용 서명 지갑이 새로 생겨 마스터 지문이 바뀐다. 새 지문을 보고에 적는다(regtest 값).
4. 옛 폴더를 지울지는 사람이 정한다.

## S00 준비: regtest와 시험용 지갑 셋

- **목표**: 블록 필터 인덱스를 켠 regtest 노드를 만들기 폴더 안에서 띄우고, 채굴 지갑, 시험용 서명 지갑, 정답 지갑을 만들고, 수용 테스트가 읽을 `acceptance/regtest.env`를 만든다.
- **사전 조건**: 공통 P2, 그리고 아래.

| 확인 | 명령 | 기대 출력 |
|---|---|---|
| 작업 저장소 | `git rev-parse --show-toplevel`, `git log --oneline \| wc -l` | `…/watchdog-dev/watchdog-wallet`, 1 이상 |
| Go | `go version` | `go1.26` 이상 |
| 코어 | `command -v bitcoind bitcoin-cli`, `bitcoind --version \| head -n 1` | 경로 두 줄, v29 이상 |
| jq | `jq --version` | `jq-1.` 로 시작 |
| 포트가 비어 있다 | `ss -ltnH '( sport = :18443 or sport = :18444 or sport = :18781 or sport = :18791 )'` | 빈 출력 |
| regtest 폴더가 비어 있다 | `ls -A ~/watchdog-dev/regtest 2>/dev/null` | 빈 출력 |
| 수용 테스트가 있다 | `test -f acceptance/run-regtest.sh && test -f acceptance/regtest.env.example && echo ok` | `ok` |

- **읽을 PRD**: `PRD.md`, `prd/01`(3.1~3.3, 3.7, 3.9), `prd/15`(7.1.2, 7.1.3, 7.2).
- **만들 것**:
  1. `~/watchdog-dev/regtest/bitcoin.conf`(0600): `prd/01` 3.9절의 조건과 «정한 값»의 포트. regtest 전용으로 쓰고, RPC와 P2P는 127.0.0.1에만 묶는다. 프루닝과 txindex는 켜지 않는다.
  2. 와치독 월렛용 RPC 사용자 `watchdog`: 비밀번호를 무작위로 만들어 `acceptance/regtest.env`에만 두고, `bitcoin.conf`에는 `rpcauth` 줄만 넣는다. 비밀번호는 출력하지 않고 명령줄 인자로 넘기지 않는다. 에이전트 자신의 `bitcoin-cli`는 데이터 폴더의 쿠키로 인증한다.
  3. «regtest 노드 띄우기»로 노드를 띄운다.
  4. 코어 지갑 셋: `prd/15` 7.2절. 시험용 서명 지갑의 descriptor는 공개 descriptor로만 읽는다(`listdescriptors`에 `true`를 넘기지 않는다).
  5. 채굴 지갑 잔액을 20 BTC 이상으로 만든다(`prd/15` 7.2절 끝 항목).
  6. 시험 거래: 채굴 지갑에서 시험용 서명 지갑의 세 descriptor(`wpkh`, `sh(wpkh)`, `pkh`) 입금 주소 0번에 하나씩 보내고 블록 하나를 만든다. 시험용 서명 지갑에서 채굴 지갑 주소로 하나를 `prd/15` 7.2절의 UTXO 지정 규칙으로 보내고 블록 하나를 만든다.
  7. `acceptance/regtest.env`(0600): `prd/15` 7.1.3절의 형식. `CLI`의 경로는 절대 경로로 쓴다(`$HOME`을 쓰지 않는다).
- **만들지 않는 것**: 앱 코드, 루트의 `go.mod`, 개발 인스턴스.
- **단계 끝 확인**: 이 단계에는 앱 코드가 없어 C2~C5 대신 아래를 본다.

| 확인 | 명령 | 기대 출력 |
|---|---|---|
| 체인 | `bitcoin-cli -regtest -datadir=$HOME/watchdog-dev/regtest getblockchaininfo \| jq -r .chain` | `regtest` |
| 블록 필터 인덱스 | `bitcoin-cli -regtest -datadir=$HOME/watchdog-dev/regtest getindexinfo \| jq '."basic block filter index".synced'` | `true` |
| 지갑 | `bitcoin-cli -regtest -datadir=$HOME/watchdog-dev/regtest listwallets` | `miner`, `signer`, `answer` |
| 채굴 지갑 | `bitcoin-cli -regtest -datadir=$HOME/watchdog-dev/regtest -rpcwallet=miner getbalance` | 20 이상 |
| 묶인 주소 | `ss -ltnH '( sport = :18443 or sport = :18444 )'` | `127.0.0.1:` 줄만 |
| 권한 | `stat -c '%a %n' acceptance/regtest.env ~/watchdog-dev/regtest/bitcoin.conf` | `600` 두 줄 |
| 커밋 제외 | `git check-ignore acceptance/regtest.env` | 그 경로 |
| 수용 테스트 목록 | `(cd acceptance && go run . -list) \| wc -l` | `98` |
| C1 | `gofmt -l .` | 빈 출력 |
| 작업 트리 | `git status --short` | 빈 출력 |

  보고에 «인자 없는 `bitcoin-cli`와 포트 8332를 쓰지 않았다»를 적는다. 커밋은 진행 표시 커밋 하나다.
- **사람이 멈추는 곳**: 권한 승인 창에 답한다. 진행 표시 커밋이 git 사용자 이름이 없어 실패하면 멈추고, 사람이 에이전트 밖의 터미널에서 `git config --global user.name`과 `user.email`을 정한다(값은 대화에 넣지 않는다).
- **관련 수용 테스트 영역**: ENV.

## S01 뼈대와 로그인

- **목표**: 단일 바이너리 웹 서버, SQLite, 설정과 데이터 폴더 잠금, 첫 비밀번호, 로그인, 세션, CSRF 막기, 보안 헤더, 요청 크기 제한, 비밀번호 바꾸기.
- **사전 조건**: 공통 P1, P2, P3. 그리고 `ss -ltnH 'sport = :18791'`이 빈 출력.
- **읽을 PRD**: `PRD.md`, `prd/01`(3.1~3.8), `prd/02`(4.1, 4.2의 공통 표와 세션 표), `prd/03`(5.1, 5.2, 5.3의 아래 경로), `prd/04`(5.5의 `/api/status`), `prd/05`(6.2. 6.2.8은 빼고), `prd/14`(6.12.1의 `serve`, `version`, 잠금).
- **만들 것**:
  - 저장소 배치, `go.mod`, README, 빌드 명령: `prd/01` 3.1~3.3. `.gitignore`(3.7절)는 스타터 키트에 있는 것을 쓴다.
  - 설정, 포트, 데이터 폴더: `prd/01` 3.5, 3.6. 127.0.0.1에만 묶는다.
  - SQLite 공통과 이 단계의 표: `prd/02` 4.1, 4.2.
  - 경로: `GET /healthz`, `GET /static/…`, 기본 틀 `GET /`, `/setup`, `/login`, `POST /logout`, `/settings`의 비밀번호 바꾸기(`prd/03` 5.3), 상태 코드와 문구(5.2).
  - `/api/status`의 최소 꼴: `network`, `app_version`, `schema_version`, `config`, `node.configured: false`(`prd/04` 5.5).
  - 인증과 보안: `prd/05` 6.2.1~6.2.7, 6.2.9.
  - 하위 명령 `serve`, `version`과 데이터 폴더 잠금: `prd/14` 6.12.1.
- **만들지 않는 것**: RPC 설정(S02), 계정(S03), 동기화(S04), manifest, 서비스 워커, 오프라인 화면, Tor 칸(S07), `reset-secrets`(S02), `backup`(S10).
- **단계 끝 확인**:
  - argon2id, 세션 만료, CSRF 판정, 로그인 시도 제한을 판정하는 단위 테스트가 있고 통과한다. 테스트 이름을 보고에 적는다.
  - `prd/01` 3.8절의 저장소 검사 1~4.
  - 개발 인스턴스를 처음 띄우고 첫 비밀번호를 `2100bitcoin!`로 정한다(«개발 인스턴스»). `/healthz`가 200, `ss -ltnH 'sport = :18791'`이 `127.0.0.1:18791` 한 줄, `bin/watchdog-wallet version`이 판 번호.
- **사람**: 개발 인스턴스를 열어 `2100bitcoin!`로 로그인하고 설정 화면을 본다(권함).
- **관련 수용 테스트 영역**: BASE, AUTH.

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
  - 개발 인스턴스에 regtest RPC 설정(127.0.0.1, 18443, `watchdog`)이 없으면 에이전트가 넣는다. 비밀번호는 `acceptance/regtest.env`에서 파일로 읽어 보낸다. `/api/status`의 `node`에서 체인이 `regtest`이고 연결됨이다.
  - 개발 인스턴스 DB에 RPC 비밀번호가 평문으로 없다. 아래 명령의 출력이 모두 `:0`으로 끝난다(비밀번호는 명령줄과 화면에 나오지 않는다).

```text
grep -c -a -F -f <(sed -n "s/^RPC_PASS='\(.*\)'\$/\1/p" acceptance/regtest.env) ~/watchdog-dev/data/watchdog.db*
```

  - 저장소 검사 6(커밋 뒤): `prd/01` 3.8절이 허용한 줄만 나온다.
- **사람**: 개발 인스턴스의 노드 상태 화면을 본다(권함). 설정 화면에 RPC 정보를 손으로 넣어 보려면 비밀번호를 에이전트 밖의 터미널에서 `acceptance/regtest.env`의 `RPC_PASS` 줄로 읽는다.
- **관련 수용 테스트 영역**: NODE.

## S03 계정 등록

- **목표**: 확장 공개 키 형식 검사, ypub와 zpub 정규화, 키 출처, descriptor와 첫 주소, 확장 개인 키와 니모닉 거부, 중복 거부, 삭제.
- **사전 조건**: 공통 P1~P4.
- **읽을 PRD**: `PRD.md`, `prd/07`(6.4), `prd/02`(4.2의 `accounts`, `addresses`), `prd/03`(계정 경로와 화면), `prd/04`(계정, 주소 API).
- **만들 것**: `prd/07` 6.4.1~6.4.7. 6.4.2의 10단계와 6.4.7의 2단계는 빼고, 표와 화면과 API는 위 절대로.
- **만들지 않는 것**: 동기화 대기 줄에 넣기(6.4.2의 10단계, S04), 동기화 취소(6.4.7의 2단계, S05).
- **단계 끝 확인**:
  - 정규화, 비밀값 판정, 키 출처 검사의 단위 테스트가 통과한다. 시험값에 실제 확장 개인 키 문자열을 쓰지 않는다.
  - 저장소 검사 2, 그리고 커밋 뒤 저장소 검사 5.
  - 에이전트가 시험용 서명 지갑의 세 공개 descriptor로 개발 인스턴스에 세 계정(`prd/15` 7.2절의 A1, A2, A3)을 API로 등록하고, 앱이 만든 첫 입금 주소를 `deriveaddresses` 결과와 견준다. 보고에 세 계정의 tpub와 키 출처, 견준 결과를 싣는다(regtest 값이다).
- **사람**: 개발 인스턴스의 계정 화면을 본다(권함). 직접 등록해 보려면 계정 하나를 지우고 보고의 값으로 다시 등록한다.
- **관련 수용 테스트 영역**: ACCT.

## S04 첫 동기화와 대기 줄

- **목표**: 블록 높이 0부터 최종 블록까지 한 번 훑는 첫 동기화, 묶음 처리와 체크포인트, 주소 범위 넓히기와 되짚기, 대기 줄과 일꾼, 실행 기록, `/sync`의 최소 꼴.
- **사전 조건**: 공통 P1~P4.
- **읽을 PRD**: `PRD.md`, `prd/08` 전부, `prd/02`(4.2의 `utxos`, `spends`, `transactions`, 동기화 표, 4.3), `prd/03`(동기화 경로와 진행 화면), `prd/04`(UTXO, 거래, 동기화 API), `prd/06`(6.1.3, 6.3.2의 5단계), `prd/07`(6.4.2의 10단계, 6.4.7의 1단계).
- **만들 것**: `prd/08` 6.5.1~6.5.5, 6.5.7의 대기 줄과 일꾼과 수동 실행, 6.5.9의 실행 기록. 6.3.2의 5단계, 6.4.2의 10단계, 6.4.7의 1단계(2단계는 기다리기만). 화면과 API는 위 절대로.
- **만들지 않는 것**: 멤풀 반영, 재조직 처리, 자동 주기, 취소, 이어받기(S05). 6.5.3의 해시 비교에서 다르면 `error`로 끝내기까지만 한다. 수수료(S06).
- **단계 끝 확인**:
  - 묶음 처리와 주소 범위 넓히기의 단위 테스트가 통과한다.
  - 손 대조: 블록 하나를 만들어 멤풀을 비우고, 개발 인스턴스의 세 계정을 동기화한 뒤, 계정별 확정 잔액이 정답 지갑 `listunspent`에서 `desc`가 `wpkh(`, `sh(wpkh(`, `pkh(`로 시작하는 UTXO의 합과 같은지 표로 견준다(수용 테스트가 아닌 손 대조, regtest 값).
- **사람**: `/sync` 화면에서 동기화가 끝나고 잔액이 보이는지 본다(권함).
- **관련 수용 테스트 영역**: SYNC.

## S05 증분, 재조직, 취소, 이어받기, 멤풀

- **목표**: 새 블록만 받는 증분 동기화, 기준 확인과 마감 확인, 재조직 처리, 자동 주기, 취소, 재시작 뒤 이어받기, 진행률, 멤풀의 미확인 거래.
- **사전 조건**: 공통 P1~P4.
- **읽을 PRD**: `PRD.md`, `prd/09` 전부, `prd/08`(6.5.3, 6.5.4, 6.5.7, 6.5.9), `prd/03`(상태 글자, «다시 수집 중», 진행 화면의 취소 단추), `prd/14`(6.12.1의 `SIGTERM`, `SIGINT`), `prd/07`(6.4.7의 2단계).
- **만들 것**: `prd/09` 6.5.6, 6.5.8, 6.5.11, 6.5.12. `prd/08` 6.5.3의 증분 단계와 마감 확인, 6.5.4의 기준 확인, 6.5.7의 자동 주기, 6.5.9의 진행률. 계정 지우기의 취소(6.4.7의 2단계), 종료 신호 처리.
- **만들지 않는 것**: 화면의 수수료와 대시보드(S06).
- **단계 끝 확인**:
  - `prd/09` 6.5.6절 «확인하는 시험»의 단위 테스트 네 경우가 통과한다.
  - 취소와 이어받기의 단위 테스트가 통과한다.
  - 개발 인스턴스: 채굴 지갑에서 A1의 입금 주소로 하나를 보내고, 블록을 만들기 전과 뒤에 그 계정의 거래가 미확인에서 확정으로 바뀌는지 API로 본다.
- **사람**: 없음.
- **관련 수용 테스트 영역**: INCR, RESUME, MEMPOOL.

## S06 대시보드, 주소, UTXO, 거래 화면과 수수료

- **목표**: 대시보드, 주소 목록과 주소 검색, UTXO 목록과 재사용 표시, 소액 점검, 거래 목록과 수수료, 쪽 나누기. 화면 시각은 서버 현지 시간대로 보인다.
- **사전 조건**: 공통 P1~P4.
- **읽을 PRD**: `PRD.md`, `prd/03`(5.3, 5.4, 5.6), `prd/10`(6.5.10, 6.6.1, 6.6.2), `prd/02`(4.1의 시각, 4.3), `prd/04`(해당 API), `prd/08`(6.5.3의 3단계와 10단계).
- **만들 것**: 화면과 경로: `prd/03` 5.4의 대시보드, 주소, UTXO, 점검, 거래, 쪽 나누기, `/fragments/node`, 5.6의 표지. 주소 검색: 6.5.10. 수수료: 6.6.1, 6.6.2와 6.5.3의 10단계. 6.5.3의 3단계.
- **만들지 않는 것**: 전송 화면과 계정 요약의 전송 단추, 수수료율 제안(S08).
- **단계 끝 확인**:
  - 수수료 계산, 음수 금액 표시, 쪽 나누기의 단위 테스트가 통과한다.
  - 개발 인스턴스: 시험용 서명 지갑이 보낸 거래 하나의 `fee_sats`가 정답 지갑 `gettransaction`의 `fee`(부호를 바꾼 값)와 같다.
- **사람**: 대시보드와 거래 목록을 보고, 에이전트가 보고에 실은 정답 지갑의 잔액과 견준다(권함).
- **관련 수용 테스트 영역**: DASH, ADDR, TX.

## S07 접속 준비와 PWA

- **목표**: 127.0.0.1에만 묶기, 프록시 뒤 접속과 Host 허용 목록, `.onion` Host 검사와 Tor 설정 칸, 설정 화면의 접속 안내, manifest, 서비스 워커, 오프라인 화면, Tor 설정 예.
- **사전 조건**: 공통 P1~P4. 그리고 `ls web/static/icons/`에 스타터 키트의 아이콘 PNG가 있다.
- **읽을 PRD**: `PRD.md`, `prd/13`(6.9.1~6.9.4, 6.11), `prd/02`(4.2의 `tor_settings`), `prd/03`(설정 화면의 접속 안내와 Tor 칸, PWA 경로), `prd/04`(`/api/status`의 `tor`), `prd/01`(3.1의 `deploy/tor/`와 `web/static/`).
- **만들 것**: `prd/13` 6.9.1~6.9.4의 앱 쪽 동작, 6.11.1~6.11.3. 아이콘은 스타터 키트의 `web/static/icons/`의 PNG(`prd/13` 6.11.1절이 정한 `icon-192.png`, `icon-512.png`, `icon-maskable-512.png`와 apple-touch 180)을 그대로 쓴다. 새로 그리거나 바꾸지 않는다. 미리 캐시 목록에는 이 단계까지 있는 파일만 넣는다. `deploy/tor/watchdog-wallet.torrc.example`.
- **만들지 않는 것**: 상시 regtest 인스턴스(지금 PRD에 없다), `tailscale serve` 실행, Tor 설치(사람이 설치본에서 한다), QR 파일의 미리 캐시(S09), 아이콘 그리기.
- **단계 끝 확인**:
  - Host 허용 목록, `.onion` 검사, manifest와 서비스 워커 응답의 단위 테스트가 통과한다.
  - `ss -ltnH 'sport = :18791'`이 `127.0.0.1:18791` 한 줄이다.
  - `curl -s -o /dev/null -w '%{http_code}\n' -H 'Host: example.invalid' http://127.0.0.1:18791/login`이 `prd/13` 6.9.4절의 상태 코드다.
- **사람**: 없음. HTTPS, 홈 화면 설치, Tor 브라우저는 이 방법에서 확인하지 않는다.
- **관련 수용 테스트 영역**: PROXY, PWA, TOR.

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
- **관련 수용 테스트 영역**: DRAFT, PSBT.

## S09 내보내기, 들여오기, 전파, 나누기와 합치기

- **목표**: 텍스트, 파일, 단일 QR, BBQr 내보내기, 카메라와 그림 파일의 QR 읽기, 서명본 들여오기와 검증, `testmempoolaccept`, 전파, UTXO 나누기와 합치기.
- **사전 조건**: 공통 P1~P4. 그리고 `test -f web/static/vendor/qr-decode.min.js && echo ok`가 `ok`.
- **읽을 PRD**: `PRD.md`, `prd/12` 전부, `prd/11`(6.7.5), `prd/13`(6.11.2), `prd/07`(6.4.4의 서명본 글자), `prd/01`(3.4의 브라우저 파일, 3.7).
- **만들 것**: `prd/12` 6.7.6~6.7.9, 6.8. QR 읽기는 스타터 키트의 `web/static/vendor/qr-decode.min.js`를 쓰고 다시 묶지 않는다. 미리 캐시 목록에 QR 파일을 더하고 캐시 판 번호를 올린다(6.11.2). 초안 화면의 대조 항목과 전파 단추(6.7.5).
- **만들지 않는 것**: `backup`, 서비스 틀(S10).
- **단계 끝 확인**:
  - BBQr 조각과 서명본 대조의 단위 테스트가 통과한다.
  - `web/static/vendor/`의 파일마다 `sha256sum` 결과가 `VERSIONS.txt`의 값과 같다.
  - 개발 인스턴스: 초안 하나를 시험용 서명 지갑의 `walletprocesspsbt`로 서명해 들여오고 전파한 뒤, 채굴 지갑 주소로 블록 하나를 만들고 거래 목록에 확정으로 나타나는지 본다.
- **사람**: 없음. 휴대전화 카메라와 하드월렛은 이 방법에서 확인하지 않는다.
- **관련 수용 테스트 영역**: IO, BCAST, SPLIT.

## S10 운영 명령과 서비스 틀

- **목표**: `backup` 하위 명령, systemd 서비스 틀, 배포 빌드.
- **사전 조건**: 공통 P1~P4. 그리고 `command -v systemd-analyze`가 경로 한 줄.
- **읽을 PRD**: `PRD.md`, `prd/14` 전부, `prd/01`(3.1의 `deploy/systemd/`, 3.2의 배포 빌드).
- **만들 것**: `prd/14` 6.12.2의 `backup`, 6.12.3의 `deploy/systemd/watchdog-wallet@.service`(`__USER__`를 그대로 둔다). 배포 빌드: `prd/01` 3.2.
- **만들지 않는 것**: 서비스 설치(sudo. 설치본에서 사람이 `setup.sh`로 한다).
- **단계 끝 확인**:
  - `systemd-analyze verify deploy/systemd/watchdog-wallet@.service`에 오류가 없다.
  - 배포 빌드 뒤 `bin/watchdog-wallet version`이 판 번호.
  - 백업과 되살리기: `WATCHDOG_NETWORK=regtest WATCHDOG_DATA_DIR=$HOME/watchdog-dev/data bin/watchdog-wallet backup -out ~/watchdog-dev/backup-check/<시각>` 뒤 `stat -c '%a %n'`으로 세 파일이 0600인지 본다(내용은 출력하지 않는다). 개발 인스턴스를 멈추고, 백업의 `watchdog.db`와 `secret.key`를 `~/watchdog-dev/restore-check/<시각>`(0700)에 넣어 그 폴더로 포트 18791에 띄운 뒤 `/api/accounts`의 계정 수가 백업 전과 같은지 본다. 그 인스턴스를 멈추고 원래 개발 인스턴스를 다시 띄운다.
  - 저장소 검사 6(커밋 뒤): 한 줄.
- **사람**: 없음.
- **관련 수용 테스트 영역**: 없음. `backup`과 서비스 틀은 수용 테스트가 판정하지 않아 위의 단계 끝 확인으로 본다.

## S11 수용 테스트 전체와 검수

- **목표**: 수용 테스트 98개 전체 통과, 정답 지갑 대조, 저장소 검사 1~6, 사람이 검수할 자료 모으기.
- **사전 조건**: 공통 P1~P4. 그리고 아래.

| 확인 | 명령 | 기대 출력 |
|---|---|---|
| 수용 테스트 포트 | `ss -ltnH 'sport = :18781'` | 빈 출력 |
| 실행 정보 | `test -f acceptance/regtest.env && echo ok` | `ok` |
| 셸에 남은 변수 | `env \| grep -c '^WATCHDOG_'` | `0` |

- **읽을 PRD**: `PRD.md`, `prd/15` 전부, `prd/16`(실패한 영역의 표만), `prd/01`(3.8), `prd/05`, `prd/07`(6.4.4).
- **할 일**:
  1. 개발 인스턴스를 멈춘다. 같은 regtest 노드에서 두 인스턴스가 함께 동기화하면 코어의 블록 훑기가 겹친다.
  2. «수용 테스트 돌리기»로 전체를 한 번 돌린다. 끝 줄(요약 줄과 `exit=`)이 나올 때까지 기다린다. 30분 넘게 걸릴 수 있다.
  3. 요약 줄이 `통과 98, 실패 0`이고 `exit=0`이면 6으로 간다.
  4. 실패가 있으면 앞 영역의 실패부터 고친다. 요약 줄의 «처음 실패»와 아래 영역 순서에서 가장 앞에 있는 실패를 먼저 본다. «앞 테스트 실패의 영향일 수 있음»이 붙은 실패는 앞 실패를 고친 뒤 다시 본다. 원인은 `prd/16`의 그 영역 표, 그 영역을 만든 단계의 PRD 절, 실행 데이터 폴더의 `app.log`에서 찾는다. 고치는 일은 AGENTS.md의 역할대로 만드는 쪽에 맡기고 검토를 받는다. C1~C5를 통과하면 2부터 다시 돌린다.
  5. 고치고 다시 돌리기는 세 번까지 한다. 세 번째 실행에도 실패가 남으면 멈춘다. 메모에 남은 실패 ID와 차례마다 고친 것을 적는다. 아래 경우는 고치지 않고 바로 멈춘다.
     - 수용 테스트와 PRD가 어긋나 보일 때.
     - 동기화 제한 시간(`-timeout`)을 넘겨 실패했을 때. `getblockcount`의 블록 높이와 걸린 시간을 적는다. 제한 시간을 늘리지 않는다(사람이 «regtest 새로 만들기»를 정할 수 있다).
     - 실패가 앱이 아닌 환경(regtest 노드, 포트, 디스크)에서 날 때.
  6. 저장소 검사 1~6을 돌린다.
  7. 검수 자료를 보고에 모은다: 요약 줄, FULL과 SECRET 영역의 결과 줄, 저장소 검사 1~6의 출력, `git log --oneline`의 단계 커밋 목록, 마지막 실행 `app.log`에서 `prd/05` 6.2.9절이 금지한 값의 꼴을 찾은 명령과 줄 수(값은 출력하지 않는다).
  8. 커밋: 고친 코드가 있으면 `[S11] 수용 테스트 전체 통과`로 커밋하고 본문에 고친 것과 요약 줄을 적는다. 고친 코드가 없으면 같은 제목과 본문으로 빈 커밋(`git commit --allow-empty`)을 한다. 그다음 진행 표시 커밋.
- **단계 끝 확인**: 요약 줄 `통과 98, 실패 0`, `exit=0`, 저장소 검사 1~6이 `prd/01` 3.8절의 기대 출력과 같다.
- **사람이 멈추는 곳**: 수용 테스트를 기다린다. 메인넷 노드의 초기 동기화와 함께 돌리면 오래 걸릴 수 있어, 요청문을 보낼 때를 사람이 고른다. 세 번 실패하거나 위의 경우로 멈추면 보고를 읽고 판단한다. 끝나면 사람이 점검표로 직접 검수한다(니모닉과 개인 키를 받는 곳이 없는지, 와치독 월렛이 스스로 외부 서비스에 연결하는 곳이 없는지 등).
- **관련 수용 테스트 영역**: 전체. 실행 순서와 수는 ENV 3, BASE 4, AUTH 10, NODE 6, ACCT 8, SYNC 7, INCR 5, RESUME 3, MEMPOOL 5, DASH 2, ADDR 6, TX 5, PROXY 1, PWA 3, TOR 1, DRAFT 5, PSBT 4, IO 6, BCAST 5, SPLIT 4, FULL 2, SECRET 3이다(22개 영역, 98개).

## S11 뒤: 내 빌드로 갈아 끼우기(단계가 아니다)

설치본(`~/watchdog-install`, 메인넷)을 그대로 써도 된다. 실행 파일만 내 빌드로 바꾸고 싶을 때만 한다. 이 저장소의 에이전트는 빌드와 명령 안내까지만 하고, 설치본은 건드리지 않는다.

- 요청문: «배포 빌드를 만들고 setup.sh wallet으로 바꿀 명령을 보여 줘.»
- 에이전트: S11이 `done`인지 보고, `prd/01` 3.2절의 배포 빌드로 `bin/watchdog-wallet`을 만들고 `version`을 보인다. 그다음 사람이 실행할 명령을 글자 그대로 보이고 멈춘다.

```text
sudo ~/watchdog-install/setup.sh wallet mainnet ~/watchdog-dev/watchdog-wallet/bin/watchdog-wallet
```

- 사람: 먼저 설치본 쪽 세션에서 INSTALL.md의 O1로 백업한다. 명령을 실행한 뒤 설치본 쪽 세션에서 O2로 상태를 확인하고, 브라우저로 로그인, 잔액, 거래를 본다. 안 되면 같은 하위 명령에 설치본의 실행 파일(`~/watchdog-install/watchdog-wallet/bin/watchdog-wallet`)을 넘겨 되돌린다. 설치본이 없으면 INSTALL.md의 I00~I04를 먼저 한다.
- 같은 PRD로 만든 두 빌드 사이에 DB가 그대로 이어지는지는 아직 확인되지 않았다. 바꾸기 전에 백업을 꼭 받는다.
