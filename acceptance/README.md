# 와치독 월렛 수용 테스트

규격 7장의 수용 테스트를 구현한 프로그램이다. 별도 Go 모듈(`watchdog-wallet/acceptance`)이고 표준 라이브러리만 쓴다. 와치독 월렛의 내부 패키지를 불러 쓰지 않는다. 앱은 HTTP로만, 코어는 `bitcoin-cli`로만 다룬다(예외는 규격 7.1.1절). 그래서 Go가 아닌 언어로 만든 구현에도 그대로 돈다.

개인 키가 나오는 호출(`listdescriptors true`, `dumpwallet`, `dumpprivkey`, `backupwallet` 등)은 쓰지 않는다. `bitcoin-cli` 도우미가 이런 호출을 막는다. 시험용 서명 지갑은 공개 descriptor만 읽는다.

## 준비

1. regtest 노드가 규격 3.9절 조건대로 돌고 있어야 한다(`blockfilterindex=1`, RPC는 127.0.0.1).
2. `regtest.env`를 만든다. 이 파일은 커밋하지 않는다.

   ```text
   cp acceptance/regtest.env.example acceptance/regtest.env
   chmod 600 acceptance/regtest.env
   ```

   `CLI`, `RPC_HOST`, `RPC_PORT`, `RPC_USER`, `RPC_PASS`를 `이름='값'` 꼴로 채운다. 값은 작은따옴표로 감싸고 경로는 절대 경로로 쓴다(작은따옴표 안에서는 `$HOME`이 풀리지 않는다).
3. 코어 지갑은 `miner`(채굴), `signer`(시험용 서명), `answer`(정답, 개인 키 없음) 셋만 쓴다. 없으면 AT-17-02가 만든다.

## 실행

저장소 루트에서:

```text
acceptance/run-regtest.sh -upto <장>
(cd acceptance && go run . -list)
```

`run-regtest.sh`는 `regtest.env`를 읽고, 저장소 밖에 새 데이터 폴더를 만들고, `cmd/watchdog-wallet`이 있으면 빌드해 띄운 뒤 수용 테스트를 돌린다. 끝나면 앱을 멈추고 수용 테스트의 종료 코드를 그대로 돌려준다. `cmd/watchdog-wallet`이 없으면(17장) 앱 없이 테스트만 돌린다. 종료 코드 2는 `regtest.env`가 없거나 비어 있는 항목이 있다는 뜻이다.

- 작업 폴더: `${WATCHDOG_TEST_ROOT:-$HOME/.cache/watchdog-wallet-acceptance}`. 실행마다 `run-<날짜시각>` 데이터 폴더(권한 0700)를 새로 만들고 지우지 않는다. 앱 로그는 그 안의 `app.log`다.
- `GO`: go 실행 파일(기본 `go`). 로그인 셸이 아닌 SSH 명령에서는 `bash -l -c '...'`로 감싼다.

수용 테스트 프로그램은 직접 부를 수도 있다. 별도 모듈이라 `acceptance` 폴더에서 `go run .`으로 부른다(저장소 루트의 `go run ./acceptance`는 돌지 않는다).

```text
cd acceptance && go run . [인자]
```

| 인자 | 기본값 | 뜻 |
|---|---|---|
| `-url` | `http://127.0.0.1:18781` | 시험할 와치독 월렛 주소 |
| `-cli` | `bitcoin-cli -regtest` | `bitcoin-cli` 명령과 앞 인자(공백으로 나눔, 셸을 거치지 않음) |
| `-rpc-host`, `-rpc-port` | `127.0.0.1`, `18443` | 앱 설정 화면에 넣을 RPC 주소 |
| `-rpc-user`, `-rpc-pass` | 없음 | 앱 설정 화면에 넣을 RPC 사용자와 비밀번호(출력하지 않는다) |
| `-password` | `acceptance-pass-0001` | 시험이 만들 앱 비밀번호 |
| `-upto` | `46` | 이 장까지의 테스트를 돌린다 |
| `-list` | 꺼짐 | 테스트 ID, 처음 통과 장, 제목을 출력하고 끝낸다 |
| `-kill-cmd`, `-start-cmd` | 없음 | 앱을 강제로 끝내는 명령과 다시 띄우는 명령(`sh -c`) |
| `-timeout` | `600s` | 동기화를 기다리는 한 번의 상한 |
| `-telegram-port`, `-fake-rpc-port` | `18799`, `18798` | 가짜 텔레그램 서버와 가짜 코어 RPC 서버 포트 |

## 출력과 종료 코드

테스트는 ID 순서로 돌고 앞 테스트가 만든 상태를 뒤 테스트가 쓴다. 한 줄에 하나씩 출력한다.

```text
PASS    AT-21-01  제목 (0.8s)
FAIL    AT-21-03  제목: 메시지
SKIP    AT-24-03  제목: 이유
NOTRUN  AT-25-01  앞 장 실패로 돌리지 않음
통과 52, 실패 1, 건너뜀 1, 돌리지 않음 50, 전체 104
```

한 장 안에서 실패가 나도 그 장의 나머지는 돌고, 실패가 난 장보다 뒤 장은 `NOTRUN`이다. «전체»는 `-upto`로 고른 범위의 테스트 수다. 종료 코드는 고른 범위가 모두 `PASS`면 0, 아니면 1이다.

## 수용 테스트를 고치는 규칙(규격 7.1.5절)

- 구현 작업 중에는 이 폴더를 고치지 않는다. 테스트가 규격과 어긋나 보이면 구현을 멈추고 테스트 수정 작업을 따로 세워 검토를 거친 뒤 고치고, 무엇을 왜 고쳤는지 보고에 적는다. 규격이 틀렸으면 규격을 먼저 고친다.
- 테스트를 통과시키려고 판정을 느슨하게 바꾸지 않는다. 기다리는 시간이나 허용하는 차이를 늘리는 것도 판정을 바꾸는 일이다.
