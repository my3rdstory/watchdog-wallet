> 담는 절: 7, 7.1~7.5

## 7. testnet4 개발과 전체 점검

와치독 월렛은 testnet4 노드에서 만들고 확인한다. 순서는 만들기(testnet4 개발 인스턴스, 단위 테스트, 단계마다 손 대조) → testnet4 리허설(사람의 하드월렛, `docs/testnet4-리허설.md`) → 메인넷이다. 만들기의 판정은 셋이 맡는다.

- 단위 테스트(`go test ./...`): 코어 응답을 흉내 낸 가짜 RPC 서버(표준 `net/http/httptest`)로 돈다. testnet4에서 마음대로 일으킬 수 없는 동작(재조직, 수수료 추정값이 없는 노드, 연결 실패와 인증 실패, 다른 체인의 노드)은 단위 테스트로만 판정한다.
- 손 대조: testnet4 개발 인스턴스(3.9.2절)가 보이는 값을 시험용 서명 지갑 `dev-signer`와 견준다(7.2절, 7.3절). 단계마다 무엇을 견줄지는 `ROADMAP.md`의 단계 끝 확인이 정한다.
- 전체 점검: 마지막 단계(S11)에서 새 데이터 폴더로 띄운 점검 인스턴스로 처음부터 끝까지 한 번 돌리고 결과를 파일에 남긴다(7.4절). 그 뒤 사람이 검수한다(7.5절).

판정은 바깥에서 관찰되는 것(HTTP 상태와 헤더, 5.5절 JSON API, 5.6절 HTML 표지, `bitcoin-cli` 결과)과 단위 테스트 결과로 한다.

판정을 고치는 규칙:

- 구현 작업 중에는 `PRD.md`, `prd/`를 고치지 않는다. 판정과 PRD가 어긋나 보이거나 판정이 PRD보다 엄하거나 느슨해 보이면 고치지 않고 멈추고 알린다.
- 확인을 통과시키려고 판정을 느슨하게 바꾸지 않는다. 기다리는 시간(상한 포함)이나 허용하는 차이를 늘리는 것도 판정을 바꾸는 일로 본다. 단위 테스트를 통과시키려고 테스트의 판정을 느슨하게 고치지도 않는다.
- PRD를 고치는 일은 PRD를 관리하는 사람이 한다.

### 7.1 testnet4 개발 환경

#### 7.1.1 노드 조건과 확인

노드 조건은 3.9.1절이다. 만들기와 testnet4 리허설이 같은 노드(`~/watchdog-testnet4`)를 쓴다. 이 장의 `CLI`는 `bitcoin-cli -testnet4 -datadir=$HOME/watchdog-testnet4`다. `-testnet4`와 `-datadir`을 붙이지 않으면 메인넷 노드에 연결되므로 늘 붙인다.

| 확인 | 명령 | 기대 출력 |
|---|---|---|
| 체인과 초기 동기화 | `CLI getblockchaininfo \| jq -r '.chain, .initialblockdownload, .pruned'` | `testnet4`, `false`, `false` |
| 블록 필터 인덱스 | `CLI getindexinfo \| jq '."basic block filter index".synced'` | `true` |
| 코어 판 | `CLI getnetworkinfo \| jq .version` | 290000 이상 |
| 묶인 주소 | `ss -ltnH 'sport = :48332'` | `127.0.0.1:48332` 줄만 |
| 와치독 월렛용 사용자 | 7.1.3절의 `bitcoin-cli` 예 | 블록 높이 숫자 한 줄 |

- testnet4는 블록을 마음대로 만들 수 없다. 거래가 블록에 들어가기를 기다리는 확인은 평균 10분, 길면 수십 분 걸린다. 기다리는 상한은 60분이다. 넘으면 앱의 실패로 보지 않고, 기다린 시간과 `getblockcount`를 적고 멈춘다.
- 확정을 기다릴 때는 `CLI -rpcwallet=dev-signer gettransaction <거래 ID> | jq .confirmations`를 몇 분 간격으로 보고 1 이상이 되면 다음으로 간다.
- 노드의 초기 동기화에 걸리는 시간과 디스크 크기는 `[확인 전]`이다. 몇 시간 걸릴 수 있다.

#### 7.1.2 시험 비밀번호

- 개발 인스턴스(3.9.2절)와 점검 인스턴스(7.4절)의 앱 비밀번호는 `2100bitcoin!`(12자)로 고정한다. 두 인스턴스에만 쓰는 시험값이다. 메인넷 설치본과 testnet4 리허설 인스턴스의 앱 비밀번호는 사람이 화면에서 정하고 대화에 넣지 않는다.
- 첫 실행에서 `POST /setup`(`password`, `password_confirm`)으로 이 값을 정하고 `POST /login`(`password`)으로 로그인한다. 개발 인스턴스의 비밀번호는 바꾸지 않는다. 바꾸기를 시험하려면 단위 테스트로 하거나, 점검 인스턴스에서 바꾼 뒤 같은 실행 안에서 `2100bitcoin!`로 되돌린다.
- 세션 쿠키는 `curl -c <파일>`로 받아 `-b <파일>`로 보낸다. 파일은 0600으로 두고 내용을 출력하지 않는다. 개발 인스턴스의 파일은 `~/watchdog-dev/dev-session.txt`다. curl 8.5.0은 `Secure` 쿠키도 `http://127.0.0.1`로 돌려보낸다(작업 기기에서 본 동작). 돌려보내지 않는 curl이면 `Set-Cookie`에서 세션 쿠키를 읽어 `Cookie:` 헤더 한 줄을 0600 파일에 쓰고 `curl -H @<파일>`로 보낸다.
- 상태를 바꾸는 POST는 `Origin`과 `Sec-Fetch-Site` 없이 보낸다. 6.2.5절의 보호는 두 헤더가 모두 없는 요청을 받는다.
- 이 비밀번호를 로그, 커밋 메시지, ROADMAP의 «진행» 메모에 남기지 않는다.

#### 7.1.3 RPC 비밀번호 파일 읽기

와치독 월렛용 RPC 사용자 `watchdog`의 비밀번호는 `~/.config/watchdog-wallet/rpc-testnet4.txt`(0600)에만 있다. 이 파일은 코어의 `rpcauth.py` 출력 그대로이고, 줄은 차례로 `String to be appended to bitcoin.conf:`, `rpcauth=watchdog:…`, `Your password:`, 비밀번호다. 비밀번호는 `Your password:` 다음 줄이다.

- 파일 내용과 비밀번호를 화면에 출력하지 않는다. `cat`, `tail`처럼 비밀번호를 표준 출력으로 내는 명령을 터미널에 그대로 부르지 않는다.
- 비밀번호를 명령줄 인자로 넘기지 않는다(프로세스 목록에 인자가 보인다). 파일에서 파일로, 표준 입력으로, 또는 프로세스 치환(`<(…)`)이 만든 파일 이름으로만 옮긴다.
- 비밀번호 줄을 꺼내는 명령은 `sed -n '/^Your password:/{n;p;q}' ~/.config/watchdog-wallet/rpc-testnet4.txt`다. 이 출력은 파이프나 프로세스 치환으로만 받는다.

```text
PWFILE=$HOME/.config/watchdog-wallet/rpc-testnet4.txt

# watchdog 사용자로 RPC가 되는지(표준 입력으로 넘긴다). 블록 높이가 나온다
sed -n '/^Your password:/{n;p;q}' "$PWFILE" | bitcoin-cli -testnet4 -datadir=$HOME/watchdog-testnet4 -rpcuser=watchdog -stdinrpcpass getblockcount

# 앱에 RPC 설정 넣기(6.3.1절). 비밀번호는 프로세스 치환이 만든 파일에서 요청 본문으로 간다
curl -s -o /dev/null -w '%{http_code} %{redirect_url}\n' -b ~/watchdog-dev/dev-session.txt \
  -d host=127.0.0.1 -d port=48332 -d auth_mode=userpass -d username=watchdog \
  --data-urlencode password@<(sed -n '/^Your password:/{n;p;q}' "$PWFILE" | tr -d '\n') \
  http://127.0.0.1:18791/settings/rpc
#   303과 /settings

# DB에 비밀번호가 평문으로 없는지. 출력이 모두 :0으로 끝난다
grep -c -a -F -f <(sed -n '/^Your password:/{n;p;q}' "$PWFILE") ~/watchdog-dev/data/watchdog.db*
```

- `curl --data-urlencode 이름@파일`은 파일 끝의 줄바꿈도 값에 넣는다(`%0A`). 그래서 `tr -d '\n'`으로 줄바꿈을 뺀다. 빼지 않으면 틀린 비밀번호로 저장을 시도해 인증 실패(502)가 난다.
- 점검 인스턴스(7.4절)에는 포트 18781과 그 인스턴스의 세션 쿠키 파일, 데이터 폴더로 바꿔 같은 명령을 쓴다.
- 사람이 설정 화면에 손으로 넣을 때는 에이전트 밖의 터미널에서 이 파일의 `Your password:` 다음 줄을 읽어 붙여 넣는다.

### 7.2 시험용 서명 지갑과 세 계정

- 코어 지갑은 `dev-signer` 하나만 만들고 쓴다. testnet4 노드 안의 개인 키를 가진 코어 descriptor 지갑이고, `CLI -named createwallet wallet_name=dev-signer`로 만든다. 하드월렛 대신 `walletprocesspsbt`로 서명한다.
- 에이전트는 이 지갑의 공개 descriptor(`CLI -rpcwallet=dev-signer listdescriptors`, 개인 키 없음)만 읽는다. 개인 키가 나오는 `listdescriptors true`를 부르지 않는다.
- dev-signer의 값(tpub, 키 출처, 주소, 거래 ID, 금액)은 시험값이라 보고에 실어도 된다. 로그, 커밋 메시지, ROADMAP의 «진행» 메모에는 남기지 않는다.
- 세 시험 계정: dev-signer의 활성 descriptor 가운데 `wpkh`, `sh(wpkh)`, `pkh`의 입금 descriptor(`internal: false`, `/0/*`)에서 계정 셋을 만든다. 키 출처(`[지문/경로]`)와 tpub은 descriptor 문자열에서 읽는다. 잔돈 descriptor(`internal: true`, `/1/*`)는 같은 키의 잔돈 주소 체인이다.

| 이름 | 주소 종류 | descriptor | 등록할 때 넣는 꼴 | 파생 경로 |
|---|---|---|---|---|
| A1 «시험 네이티브» | `native_segwit` | `wpkh(…)` | tpub을 vpub 버전(`045f1cf6`)으로 바꾼 문자열 | `84h/1h/0h` |
| A2 «시험 네스티드» | `nested_segwit` | `sh(wpkh(…))` | tpub을 upub 버전(`044a5262`)으로 바꾼 문자열 | `49h/1h/0h` |
| A3 «시험 레거시» | `legacy` | `pkh(…)` | tpub 그대로 | `44h/1h/0h` |

- vpub, upub로 바꾸기는 base58check를 풀어 앞 4바이트(버전)를 바꾸고 다시 인코딩하는 일이다. 저장소 밖의 짧은 스크립트로 한다. 바꾼 값으로 등록해 6.4.3절의 정규화를 손으로 한 번 더 본다(정규화 자체는 단위 테스트가 판정한다).
- 등록은 `POST /accounts`(6.4.1절)로 한다. 앱이 보인 첫 입금 주소를 `CLI deriveaddresses "<공개 descriptor>" "[0,0]"`의 결과와 견준다.
- 시험 주소 `addr(종류, 주소 체인, 번호)`는 `CLI deriveaddresses "<공개 descriptor>" "[번호,번호]"`로 얻는다.
- 시험 금액: 사람이 testnet4 faucet에서 A1의 입금 주소 하나로 0.001 tBTC(100,000 sats) 이상을 받는다. 확정되면 dev-signer에서 A2의 입금 주소 0번과 A3의 입금 주소 0번에 10,000 sats씩 아래 규칙으로 보내 세 계정이 모두 확정 UTXO를 갖게 한다.

dev-signer가 보내는 거래의 규칙:

- 모두 `-named`로 `fee_rate=2`(sat/vB)를 넘긴다. 노드의 `fallbackfee`나 수수료 추정에 기대지 않는다. testnet4에서 2 sat/vB 거래가 다음 블록에 드는지는 `[확인 전]`이다. 60분 안에 확정되지 않으면 7.1.1절대로 멈춘다.
- 쓸 UTXO를 정해 보낸다: `CLI -rpcwallet=dev-signer -named send outputs='{…}' fee_rate=2 options='{"inputs":[…],"add_inputs":false,"change_type":"bech32"}'`(또는 같은 옵션의 `walletcreatefundedpsbt`). 단계가 따로 정하지 않았으면 쓸 UTXO는 A1(`desc`가 `wpkh(`로 시작하는 것)의 확정 UTXO 가운데 금액이 가장 큰 것 하나다. 앱의 초안이 잡은 UTXO(`locked_by_draft_id`가 있는 것)는 쓰지 않는다.
- 잔돈은 bech32, 곧 A1의 잔돈 주소로 돌아온다. 세 계정 밖의 출력(예: dev-signer의 `tr` 주소)을 만들거나 쓰지 않는다. 받는 주소가 dev-signer 안이어야 하면 A1~A3의 주소를 쓴다. `getnewaddress`는 주소 종류를 `bech32`로 정해 부른다.
- 코어의 UTXO 고르기에 맡기면 실행마다 쓰는 UTXO가 달라지고, 세 계정 밖의 출력이 섞이면 7.3절의 대조가 dev-signer 전체와 맞지 않게 된다. 그래서 위처럼 정한다.
- 앱이 만든 초안에 서명할 때는 `CLI -rpcwallet=dev-signer walletprocesspsbt "<서명 전 PSBT>" true "ALL" true true`를 부르고, 응답의 `psbt`(서명되고 완결된 PSBT)를 파일로 받아 초안 화면에 들여온다(6.7.8절). 응답의 `complete`가 `true`여야 한다. 받는 주소는 dev-signer의 A1~A3 주소로 해 시험 금액이 밖으로 나가지 않게 한다.

### 7.3 손 대조

앱이 보이는 잔액, UTXO, 거래, 수수료를 dev-signer와 견주는 절차다. 단계 끝 확인과 7.4절이 쓴다. 대조 전에는 늘 «동기화 기다리기»를 먼저 한다.

- 대조할 때: dev-signer에 미확인 거래가 없어야 한다. `CLI -rpcwallet=dev-signer listtransactions "*" 100000 0 true | jq '[.[] | select(.confirmations == 0)] | length'`가 `0`일 때만 대조한다. 미확인 상태에서 dev-signer와 앱의 셈이 맞는지는 `[확인 전]`이라, 미확인 거래는 앱에 미확인으로 나타나는지만 본다(ROADMAP S05).
- 동기화 기다리기 W: `POST /sync/all`을 보낸 시각을 t라 할 때, 모든 계정에 `finished_at` > t이고 `result = ok`이며 `end_height`가 `getblockcount`와 같은 실행이 있고, `/api/sync/status`의 `running`과 대기 줄이 비어 있을 때까지 기다린다. 몇 분 간격으로 본다. `finished_at`은 나노초 시각(4.1절)이라 t와 같은 초 안에 끝난 실행도 앞뒤가 갈린다. 6.5.7절의 «끝난 뒤 한 번 더» 규칙 덕분에 t에 돌던 계정에도 t 뒤에 시작하는 실행이 생긴다.
- 기다리는 동안 새 블록이 나와 `end_height`가 `getblockcount`보다 작으면 `POST /sync/all`부터 다시 한다. 대조를 마친 뒤 `getblockcount`가 W 때와 다르면 W부터 다시 한다.
- W의 상한은 60분이다. 첫 동기화는 블록 0부터 testnet4 전체를 훑어 수십 분 걸릴 수 있고, 정확한 시간은 `[확인 전]`이다. 상한을 넘으면 앱의 실패로 보지 않고 `/api/sync/status`의 진행률과 블록 높이를 적고 멈춘다.
- 계정 가르기: dev-signer의 출력은 `desc`의 앞부분으로 계정을 가른다. `wpkh(`는 A1, `sh(wpkh(`는 A2, `pkh(`는 A3이다. 그 밖의 꼴(`tr(` 등)이 나오면 7.2절의 규칙이 깨진 것이므로 대조를 실패로 본다. 금액은 BTC 값에 1억을 곱해 반올림한 sats로 견준다.

```text
CLI -rpcwallet=dev-signer listunspent 1 | jq -r '.[] | [(.desc | capture("^(?<t>sh\\(wpkh|wpkh|pkh|tr)\\(").t), .txid, .vout, .address, (.amount * 1e8 | round)] | @tsv'
```

- C1 UTXO: 계정마다, dev-signer `listunspent 1`에서 그 계정 종류인 것의 `(txid, vout, address, amount)` 집합과, 앱 `/api/accounts/{id}/utxos` 가운데 `spent_by_mempool_txid`가 `null`인 것의 `(txid, vout, address, value_sats)` 집합이 같다. 앱의 그 UTXO는 모두 `block_height`가 `null`이 아니다.
- C2 잔액: 계정마다 `balance.confirmed_sats`가 C1의 dev-signer 쪽 금액 합과 같고, `unconfirmed_sats`가 0이다. 세 계정 `total_sats`의 합이 dev-signer `getbalances`의 `mine.trusted`(sats)와 같다.
- C3 거래: dev-signer `listtransactions "*" 100000 0 true`의 거래 ID 가운데 확인 수가 1 이상인 것을 모은다(교체되거나 사라진 거래는 확인 수가 음수라 빠진다). 이 집합과 세 계정 거래 목록의 거래 ID 합집합이 같다. 거래마다 `gettransaction <txid> true`의 `amount + fee`(fee가 없으면 0)를 sats로 바꾼 값이 세 계정 거래 객체의 같은 거래 ID `net_sats` 합과 같고, 앱 거래 객체의 `block_height`가 `gettransaction`의 `blockheight`와 같다.
- C4 수수료: dev-signer `gettransaction`에 `fee`가 있는 거래(dev-signer가 보낸 거래)는 그 거래를 가진 계정마다 앱의 `fee_sats`가 `-fee`(sats)와 같다. `fee`가 없는 거래(faucet처럼 남이 보낸 입금)는 수수료를 견주지 않는다.
- dev-signer `listtransactions`에서 보낸 거래는 `category: "send"`, `amount`와 `fee`가 음수로 나온다. dev-signer 안에서 계정 사이로 옮긴 거래(A1에서 A2로)는 `amount`가 0이고 `fee`만 음수다. 그래서 «`amount + fee`»가 세 계정을 합친 순증감이다. `gettransaction`으로 거래 ID마다 한 번씩 보므로, `listtransactions`에 같은 거래가 `send`와 `receive` 두 줄로 나와도 한 번만 센다.
- 단계마다 견준 결과는 계정마다 표(계정, 항목, 앱 값, dev-signer 값, 같음 여부)로 보고에 싣는다.

### 7.4 S11 전체 점검 순서와 판정

ROADMAP의 S11이 이 절대로 한다. 점검 인스턴스는 포트 18781, 네트워크 testnet4, 새 데이터 폴더 `~/watchdog-dev/check-runs/run-<시각>`(0700)이고, 결과 파일은 `~/watchdog-dev/check-runs/last.txt`다. 개발 인스턴스(18791)와 따로 돈다.

1. 개발 인스턴스를 멈춘다(ROADMAP «개발 인스턴스»). 같은 노드에서 두 인스턴스가 함께 동기화하면 코어의 블록 훑기가 겹친다.
2. 저장소 루트에서 `go test -count=1 ./...`, 공통 확인 C1~C5(`AGENTS.md`), 저장소 검사 1~6(3.8절)을 돌린다.
3. 점검 인스턴스를 띄우고 처음부터 차례로 한다. 오래 걸리는 명령은 `nohup`으로 띄워 출력과 `exit=` 줄을 파일에 남기고 기다린다.

```text
RUN=$HOME/watchdog-dev/check-runs/run-$(date +%Y%m%d-%H%M%S)
mkdir -p ~/watchdog-dev/check-runs && mkdir -m 700 "$RUN"
go build -o bin/watchdog-wallet ./cmd/watchdog-wallet
WATCHDOG_NETWORK=testnet4 WATCHDOG_DATA_DIR=$RUN WATCHDOG_PORT=18781 nohup bin/watchdog-wallet serve >> "$RUN/app.log" 2>&1 & echo $! > "$RUN/app.pid"
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:18781/healthz     # 200
```

   - 점검 인스턴스에는 `WATCHDOG_COOKIE_SECURE`를 주지 않는다(기본값 1). 설치본과 같은 쿠키를 보기 위해서다. 변수는 `export`하지 않고 명령 앞에만 붙인다(3.6절).
   - 첫 비밀번호: `POST /setup`으로 `2100bitcoin!`를 정하고 로그인한다(7.1.2절). 로그인 응답의 세션 쿠키에 `HttpOnly`, `Secure`, `SameSite=Strict`가 있다(6.2.3절).
   - RPC 설정: 7.1.3절대로 넣고 `/api/status`의 `node.chain`이 `testnet4`, `node.reachable`이 `true`다. 데이터 폴더의 DB에 RPC 비밀번호가 평문으로 없다(7.1.3절의 `grep`).
   - 계정 등록: A1~A3을 7.2절대로 등록하고 첫 입금 주소를 `deriveaddresses`와 견준다. 확장 개인 키 꼴과 12낱말을 계정 등록 칸에 넣으면 400이고 응답에 넣은 문자열이 없다(6.4.4절). 넣는 값은 단위 테스트처럼 실행 중에 만들고 저장소에 쓰지 않는다.
   - 첫 동기화: W(7.3절)로 끝날 때까지 기다린다.
   - 대조: dev-signer에 미확인 거래가 없을 때 C1~C4(7.3절).
   - 전송: A1에서 초안을 만들고(받는 주소는 dev-signer의 A1~A3 주소), `decodepsbt`로 최상위 `tx`가 있고 `psbt_version`이 0이며 입력의 마스터 지문과 파생 경로가 등록한 키 출처와 같은지 본다. dev-signer `walletprocesspsbt`로 서명해(7.2절) 들여오고 전파한다. 거래가 앱에 미확인으로 나타나는지 본 뒤 확정을 기다리고(7.1.1절, 상한 60분), W와 C1~C4를 다시 한다. 거래 목록에 그 거래가 확정으로 있고 초안 상태가 `broadcast`다.
4. 로그 검사: 점검 인스턴스의 로그(`$RUN/app.log`)에서 6.2.9절이 금지한 값의 꼴(확장 개인 키 꼴, 3에서 넣은 12낱말, RPC 비밀번호, 세션 토큰)을 찾는다. RPC 비밀번호는 7.1.3절처럼 `grep -c -F -f <(…)`로 세고, 세션 토큰은 세션 쿠키 파일(curl 쿠키 파일은 탭으로 나눈 줄의 여섯째 칸이 이름, 일곱째 칸이 값이다)에서 `<(awk '$6 ~ /^watchdog_session_/ {print $7}' <쿠키 파일>)`로 꺼내 같은 꼴로 센다. 명령과 줄 수만 적고 찾은 값은 출력하지 않는다. 줄 수가 모두 0이면 통과다.
5. 결과를 `~/watchdog-dev/check-runs/last.txt`에 쓴다. 항목마다 한 줄로 `<항목>: 통과` 또는 `<항목>: 실패 <까닭>`을 적는다. 항목은 차례로 `단위 테스트`, `C1~C5`, `저장소 검사`, `첫 비밀번호`, `RPC 설정`, `계정 등록`, `첫 동기화`, `대조`, `전송`, `로그 검사`다. 마지막 줄은 모두 통과면 `점검: 통과`, 아니면 `점검: 실패 <처음 실패한 항목>`이다. 첫 줄에는 시각과 점검 데이터 폴더의 경로를 적는다. 주소, 거래 ID, 금액, xpub, 비밀번호는 dev-signer의 시험값이라도 이 파일에 쓰지 않는다.
6. 실패가 있으면 앞 항목부터 고친다. 고치는 일은 `AGENTS.md`의 역할대로 만드는 쪽에 맡기고 검토를 받는다. 고친 뒤 2부터 다시 하고, 다시 할 때는 새 데이터 폴더를 만든다. 세 번째에도 실패가 남으면 멈추고 남은 실패와 차례마다 고친 것을 적는다. 실패가 앱이 아닌 환경(노드, 포트, 디스크, 확정이나 동기화가 상한을 넘김)에서 나면 고치지 않고 바로 멈춘다.
7. 점검 인스턴스를 멈춘다(`kill "$(cat "$RUN/app.pid")"`). 데이터 폴더는 지우지 않는다.
8. 검수 자료를 보고에 모은다: `last.txt`의 내용, 저장소 검사 1~6의 출력, `git log --oneline`의 단계 커밋 목록, 4의 명령과 줄 수.
9. 커밋: 고친 코드가 있으면 `[S11] 전체 점검과 검수`로 커밋하고 본문에 고친 것과 `last.txt`의 마지막 줄을 적는다. 고친 코드가 없으면 같은 제목과 본문으로 빈 커밋(`git commit --allow-empty`)을 한다. 그다음 진행 표시 커밋을 한다.

판정: `last.txt`의 마지막 줄이 `점검: 통과`이고 저장소 검사 1~6이 3.8절의 기대 출력과 같으면 S11의 점검을 통과한 것이다. 그 뒤 사람이 7.5절로 검수한다.

- 전체 점검에 걸리는 시간은 `[확인 전]`이다. 첫 동기화와 확정 기다리기를 합쳐 한 시간 넘게 걸릴 수 있다.
- 점검 시작 전 dev-signer의 확정 잔액은 0.0003 tBTC 이상이어야 한다(ROADMAP S11 사전 조건). 모자라면 사람이 faucet에서 더 받는다.

### 7.5 검수 점검표

S11의 점검을 통과한 뒤 사람이 직접 본다. 에이전트는 표의 명령 출력을 모아 보고에 싣고, 판정은 사람이 한다. 하나라도 맞지 않으면 testnet4 리허설로 가지 않는다.

| 항목 | 보는 법 | 맞는 결과 |
|---|---|---|
| 니모닉과 개인 키를 받는 곳이 없다 | 로그인한 모든 화면(5.3절의 GET 화면, 계정마다 하위 화면 포함)의 HTML에서 `<input>`, `<textarea>`의 `name`을 본다 | `mnemonic`, `seed`, `xprv`, `private`, `passphrase`(대소문자 무관)를 포함하는 이름이 없다 |
| 비밀값을 넣으면 거부한다 | 계정 등록의 `label`, `xpub`, `fingerprint`, `path`, 전송의 `to_address`, 주소 검색의 `q`, RPC 설정의 `username`, `cookie_file`, Tor 설정의 `onion_host`에 확장 개인 키 꼴과 12낱말을 하나씩 넣는다(7.4절 3과 같은 방법) | 모두 400이고 응답에 넣은 문자열이 없다. 계정 수와 설정 값이 바뀌지 않는다 |
| 서명 기능이 없다 | 화면과 초안 화면을 본다. 저장소 검사 3(3.8절) | 서명 단추와 개인 키 입력이 없다. 저장소 검사 3의 출력이 없다 |
| 하드월렛을 케이블로 연결하는 기능이 없다 | 화면과 `web/static/js/`를 본다 | USB, WebUSB, WebHID를 쓰는 곳이 없다 |
| 와치독 월렛이 스스로 외부 서비스에 연결하지 않는다 | 저장소 검사 6(3.8절). 개발자 도구의 네트워크 탭으로 화면 몇 개를 연다 | 저장소 검사 6이 3.8절이 허용한 줄만 낸다. 네트워크 탭에 앱 주소 밖의 요청이 없다 |
| 127.0.0.1에만 묶인다 | `ss -ltnH 'sport = :18781'`(점검 인스턴스가 떠 있을 때) | `127.0.0.1:18781` 한 줄 |
| 응답에 RPC 비밀번호가 없다 | 로그인한 모든 화면과 API(5.5절)의 응답을 파일로 받아 7.1.3절처럼 `grep -c -F -f <(…)`로 센다 | 모두 0 |
| DB와 로그에 비밀값이 평문으로 없다 | 7.1.3절의 DB `grep`, 7.4절 4의 로그 검사 | 모두 0 |
| 확장 개인 키 문자열이 저장소에 없다 | 저장소 검사 5(3.8절) | 출력 없음 |
| DB, 키, 설정, PSBT가 추적 대상이 아니다 | 저장소 검사 4(3.8절) | 출력 없음 |
| 의존성이 스택 표 그대로다 | 저장소 검사 1, 2(3.8절). `web/static/vendor/`의 `sha256sum`과 `VERSIONS.txt` | 3.8절의 기대 출력과 같다. 해시가 같다 |
| 전체 점검 결과 | `~/watchdog-dev/check-runs/last.txt` | 마지막 줄이 `점검: 통과` |
| 화면 | 개발 인스턴스를 SSH 포트 포워딩으로 열어 대시보드, 계정 요약, 주소, UTXO, 거래, 동기화, 초안 화면을 본다 | 잔액과 거래가 보고의 dev-signer 값과 같다 |

- 위 표를 마치면 `docs/testnet4-리허설.md`대로 자기 하드월렛으로 리허설한다. 하드월렛, 휴대전화 카메라, HTTPS 주소의 PWA 설치, Tor 브라우저는 이 표에서 보지 않고 리허설과 설치본에서 본다.
