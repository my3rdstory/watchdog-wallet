# 와치독 월렛 수용 테스트

PRD 7장의 수용 테스트를 구현한 프로그램이다. 별도 Go 모듈(`watchdog-wallet/acceptance`)이고 표준 라이브러리만 쓴다. 와치독 월렛의 내부 패키지를 불러 쓰지 않는다. 앱은 HTTP로만, 코어는 `bitcoin-cli`로만 다룬다(예외는 PRD 7.1.1절). 그래서 Go가 아닌 언어로 만든 구현에도 그대로 돈다.

개인 키가 나오는 호출(`listdescriptors true`, `dumpwallet`, `dumpprivkey`, `backupwallet` 등)은 쓰지 않는다. `bitcoin-cli` 도우미가 이런 호출을 막는다. 시험용 서명 지갑은 공개 descriptor만 읽는다.

## 준비

1. regtest 노드가 PRD 3.9절 조건대로 돌고 있어야 한다(`blockfilterindex=1`, RPC는 127.0.0.1).
2. `regtest.env`를 만든다. 이 파일은 커밋하지 않는다.

   ```text
   cp acceptance/regtest.env.example acceptance/regtest.env
   chmod 600 acceptance/regtest.env
   ```

   `CLI`, `RPC_HOST`, `RPC_PORT`, `RPC_USER`, `RPC_PASS`를 `이름='값'` 꼴로 채운다. 값은 작은따옴표로 감싸고 경로는 절대 경로로 쓴다(작은따옴표 안에서는 `$HOME`이 풀리지 않는다).
3. regtest 체인이 600블록을 넘지 않아야 한다(아래 «체인 높이 검사»).
4. 코어 지갑은 `miner`(채굴), `signer`(시험용 서명), `answer`(정답, 개인 키 없음) 셋만 쓴다. 없으면 AT-ENV-02가 만든다.

## 실행

저장소 루트에서:

```text
acceptance/run-regtest.sh [-upto <영역>] [수용 테스트 인자]
(cd acceptance && go run . -list)
```

`run-regtest.sh`는 `regtest.env`를 읽고, 저장소 밖에 새 데이터 폴더를 만들고, 수용 테스트 프로그램을 `<작업 폴더>/bin/acceptance`로 빌드하고, `cmd/watchdog-wallet`이 있으면 빌드해 띄운 뒤 그 실행 파일로 수용 테스트를 돌린다. 끝나면 앱을 멈추고 수용 테스트의 종료 코드를 그대로 돌려준다. `go run`을 거치지 않으므로 종료 코드가 바뀌지 않는다. `cmd/watchdog-wallet`이 없으면(ENV 영역만 만든 때) 앱 없이 테스트만 돌린다. `-upto`는 실행 순서의 처음부터 그 영역까지 돌린다(기본은 전체). 한 영역만 고르는 인자는 없다.

- 작업 폴더: `${WATCHDOG_TEST_ROOT:-$HOME/.cache/watchdog-wallet-acceptance}`. 직접 만들기 환경에서는 `WATCHDOG_TEST_ROOT=$HOME/watchdog-dev/acceptance-runs`로 부른다. 실행마다 `run-<날짜시각>` 데이터 폴더(권한 0700)를 새로 만들고 지우지 않는다. 앱 로그는 그 안의 `app.log`다.
- `GO`: go 실행 파일(기본 `go`). 로그인 셸이 아닌 SSH 명령에서는 `bash -l -c '...'`로 감싼다.

종료 코드는 수용 테스트 프로그램의 것을 그대로 돌려준다(모두 `PASS`면 0, 실패가 있으면 1, 인자 오류는 2). `run-regtest.sh` 자신은 아래 경우에 2로 끝낸다(수용 테스트 프로그램을 빌드하지 못하면 1).

- `regtest.env`가 없거나 비어 있는 항목이 있다.
- 포트 18781이 이미 쓰이고 있다(`cmd/watchdog-wallet`이 있을 때).
- regtest 체인이 600블록을 넘는다.
- regtest 노드에 연결하지 못했다(`CLI getblockcount` 실패).
- 수용 테스트 프로그램이 인자 오류로 끝났다(모르는 영역 이름 등). 이때 2는 프로그램의 종료 코드다.

체인 높이 검사: `run-regtest.sh`는 데이터 폴더를 만들기 전에 `CLI getblockcount`를 불러 높이를 본다(앱 없이 돌릴 때도 ENV 영역이 노드를 쓰므로 늘 본다). 높이가 600보다 크면 2로 끝낸다. 첫 동기화 셋의 시간은 체인 높이에 따라 늘어 600블록을 넘으면 `-timeout`(기본 600초)에 걸릴 수 있고, `-timeout`을 늘려서 넘기지 않기 때문이다. 이때는 PRD 3.9절대로 regtest를 다시 만든 뒤 다시 부른다. `getblockcount`가 실패하거나 정수가 아니면 «regtest 노드에 연결하지 못했다»를 출력하고 2로 끝낸다.

수용 테스트 프로그램은 직접 부를 수도 있다. 별도 모듈이라 `acceptance` 폴더에서 `go run .`으로 부른다(저장소 루트의 `go run ./acceptance`는 돌지 않는다). `go run`으로 부르면 go가 0이 아닌 종료 코드를 1로 바꿔 돌려준다. 종료 코드를 그대로 보려면 `go build`로 만든 실행 파일을 부른다.

```text
cd acceptance && go run . [인자]
```

| 인자 | 기본값 | 뜻 |
|---|---|---|
| `-url` | `http://127.0.0.1:18781` | 시험할 와치독 월렛 주소 |
| `-cli` | `bitcoin-cli -regtest` | `bitcoin-cli` 명령과 앞 인자(공백으로 나눔, 셸을 거치지 않음) |
| `-rpc-host`, `-rpc-port` | `127.0.0.1`, `18443` | 앱 설정 화면에 넣을 RPC 주소 |
| `-rpc-user` | 없음 | 앱 설정 화면에 넣을 RPC 사용자 |
| (환경 변수) `ACCEPTANCE_RPC_PASS` | 없음 | 앱 설정 화면에 넣을 RPC 비밀번호. 명령줄 인자로 받지 않는다(프로세스 목록에 인자가 보인다). 출력하지 않는다. 비어 있으면 RPC 설정이 필요한 테스트는 FAIL |
| `-password` | `acceptance-pass-0001` | 시험이 만들 앱 비밀번호 |
| `-upto` | 없음(전체) | 실행 순서의 처음부터 이 영역까지 돌린다(예: `-upto PSBT`). 모르는 영역 이름이면 영역 목록을 보이고 프로그램이 종료 코드 2로 끝난다. 문제를 좁힐 때만 쓴다 |
| `-list` | 꺼짐 | 테스트 ID, 영역, 제목을 실행 순서대로 출력하고 끝낸다 |
| `-kill-cmd`, `-start-cmd` | 없음 | 앱을 강제로 끝내는 명령과 다시 띄우는 명령(`sh -c`) |
| `-timeout` | `600s` | 동기화를 기다리는 한 번의 상한 |
| `-fake-rpc-port` | `18798` | 가짜 코어 RPC 서버 포트 |

## 출력과 종료 코드

테스트는 PRD 7.5절의 순서(영역 순서 ENV, BASE, AUTH, NODE, ACCT, SYNC, INCR, RESUME, MEMPOOL, DASH, ADDR, TX, PROXY, PWA, TOR, DRAFT, PSBT, IO, BCAST, SPLIT, FULL, SECRET, 영역 안에서는 번호 순서)로 돌고 앞 테스트가 만든 상태를 뒤 테스트가 쓴다. 한 줄에 하나씩 출력한다.

```text
PASS    AT-ACCT-01  네이티브 세그윗 계정을 vpub로 등록하고 첫 주소를 맞춘다 (0.8s)
FAIL    AT-ACCT-03  확장 개인 키를 거부한다: 응답 상태 303, 400을 기대함
SKIP    AT-RESUME-03  강제 종료 뒤 이어받기: -kill-cmd가 없다
FAIL    AT-MEMPOOL-01  남의 미확인 입금을 반영한다: 계정 A1이 없다 (앞 테스트 실패의 영향일 수 있음)
통과 94, 실패 3, 건너뜀 1, 전체 98, 처음 실패: AT-ACCT-03
```

- 실패가 나도 고른 범위를 끝까지 돈다. 처음 실패 뒤에 나온 FAIL의 사유 끝에 «(앞 테스트 실패의 영향일 수 있음)»이 붙는다.
- 요약 줄 «전체»는 `-upto`로 고른 범위의 테스트 수다. 실패가 있을 때만 끝에 «, 처음 실패: <ID>»가 붙는다. 처음 실패가 고칠 곳의 출발점이다.
- 종료 코드는 고른 범위가 모두 `PASS`면 0, 아니면 1이다(`SKIP`이 있어도 1).
- 전체를 한 번 도는 데 오래 걸린다. 실습 기기에서 1차 구현의 전체 실행(지금은 없앤 알림 시험 6개 포함)이 약 28분 걸렸고, 그 6개가 3분가량을 차지했다. 98개 전체의 시간은 아직 재지 않았다. 에이전트가 부를 때는 도구의 시간 제한에 끊기지 않게 `nohup`으로 띄워 출력과 `exit=` 줄을 파일에 남기고, 끝 줄이 나올 때까지 기다린 뒤 판정한다.

## 수용 테스트를 고치는 규칙(PRD 7.1.5절)

- 구현 작업 중에는 `acceptance/`, `PRD.md`, `prd/`를 고치지 않는다. 테스트가 PRD와 어긋나 보이면 구현을 멈추고 알린다.
- 테스트를 통과시키려고 판정을 느슨하게 바꾸지 않는다. 기다리는 시간, `-timeout`, 허용하는 차이를 늘리는 것도 판정을 바꾸는 일이다.
- PRD와 테스트를 고치는 일은 PRD를 관리하는 사람이 PRD를 먼저 고친 뒤 테스트를 맞춘다.
