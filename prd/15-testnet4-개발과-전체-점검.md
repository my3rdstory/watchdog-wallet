> 담는 절: 7, 7.1~7.5

## 7. testnet4 개발과 전체 점검

와치독 월렛은 testnet4 노드에서 만들고 확인한다. 순서는 만들기(testnet4 개발 인스턴스, 단위 테스트, 단계마다 손 대조) → testnet4 리허설(사람의 하드월렛, `docs/testnet4-리허설.md`) → 메인넷이다. 만들기의 판정은 셋이 맡는다.

- 단위 테스트(`go test ./...`): 코어 응답을 흉내 낸 가짜 RPC 서버(표준 `net/http/httptest`)로 돈다. testnet4에서 마음대로 일으킬 수 없는 동작(재조직, 수수료 추정값이 없는 노드, 연결 실패와 인증 실패, 다른 체인의 노드)과 주소 종류별 descriptor, 확장 공개 키 정규화는 단위 테스트로 판정한다.
- 손 대조: testnet4 개발 인스턴스(3.9.2절)가 보이는 값을 코어의 조회 결과(`deriveaddresses`, `scantxoutset`, `getblock`)와 견준다(7.3절). 시험 계정은 사람이 Sparrow로 만든 시험 지갑의 계정 A1 하나이고, 시험 거래의 서명도 사람이 그 Sparrow로 한다(7.2절). testnet4 노드에는 코어 지갑을 만들지 않는다. 단계마다 무엇을 견줄지는 `ROADMAP.md`의 단계 끝 확인이 정한다.
- 전체 점검: 마지막 단계(S11)에서 새 데이터 폴더로 띄운 점검 인스턴스로 처음부터 끝까지 한 번 돌리고 결과를 파일에 남긴다(7.4절). 그 뒤 사람이 검수한다(7.5절).

판정은 바깥에서 관찰되는 것(HTTP 상태와 헤더, 5.5절 JSON API, 5.6절 HTML 표지, `bitcoin-cli`의 조회 결과)과 단위 테스트 결과로 한다.

판정을 고치는 규칙:

- 구현 작업 중에는 `PRD.md`, `prd/`를 고치지 않는다. 판정과 PRD가 어긋나 보이거나 판정이 PRD보다 엄하거나 느슨해 보이면 고치지 않고 멈추고 알린다.
- 확인을 통과시키려고 판정을 느슨하게 바꾸지 않는다. 기다리는 시간(상한 포함)이나 허용하는 차이를 늘리는 것도 판정을 바꾸는 일로 본다. 단위 테스트를 통과시키려고 테스트의 판정을 느슨하게 고치지도 않는다.
- PRD를 고치는 일은 PRD를 관리하는 사람이 한다.

### 7.1 testnet4 개발 환경

#### 7.1.1 노드 조건과 확인

노드 조건은 3.9.1절이다. 만들기와 testnet4 리허설이 같은 노드(`~/watchdog-testnet4`)를 쓴다. 이 장의 `CLI`는 `bitcoin-cli -testnet4 -datadir=$HOME/watchdog-testnet4`다. 명령을 그대로 붙여 쓰려면 셸에서 `CLI() { bitcoin-cli -testnet4 -datadir="$HOME/watchdog-testnet4" "$@"; }`로 정해 둔다. `-testnet4`와 `-datadir`을 붙이지 않으면 메인넷 노드에 연결되므로 늘 붙인다.

| 확인 | 명령 | 기대 출력 |
|---|---|---|
| 체인과 초기 동기화 | `CLI getblockchaininfo \| jq -r '.chain, .initialblockdownload, .pruned'` | `testnet4`, `false`, `false` |
| 블록 필터 인덱스 | `CLI getindexinfo \| jq '."basic block filter index".synced'` | `true` |
| 코어 판 | `CLI getnetworkinfo \| jq .version` | 290000 이상 |
| 코어 지갑 없음 | `CLI listwallets` | `[]` |
| 묶인 주소 | `ss -ltnH 'sport = :48332'` | `127.0.0.1:48332` 줄만 |
| 와치독 월렛용 사용자 | 7.1.3절의 `bitcoin-cli` 예 | 블록 높이 숫자 한 줄 |

- testnet4 노드는 조회에만 쓴다. 에이전트도 코어 지갑을 만들거나 불러오지 않고 지갑 RPC를 부르지 않는다(2.2절). 시험 계정의 키와 서명은 Sparrow 시험 지갑(7.2절)에 있다.
- testnet4는 블록을 마음대로 만들 수 없다. 거래가 블록에 들어가기를 기다리는 확인은 평균 10분, 길면 수십 분 걸린다. 기다리는 상한은 60분이다. 넘으면 앱의 실패로 보지 않고, 기다린 시간과 `getblockcount`를 적고 멈춘다.
- 확정 기다리기: 몇 분 간격으로 앱의 `/api/accounts/{id}/transactions`에서 그 거래의 `block_height`를 보고(앱이 동기화한 뒤), 숫자가 나오면 다음으로 간다. 앱을 거치지 않고 볼 때는 `CLI getblockcount`로 새 블록을 알아채고 그 블록의 `CLI getblock "$(CLI getblockhash <높이>)" 1 | jq '.tx'`에 거래 ID가 있는지 본다.
- 노드의 초기 동기화에 걸리는 시간과 디스크 크기는 `[확인 전]`이다. 몇 시간 걸릴 수 있다.

#### 7.1.2 시험 비밀번호

- 개발 인스턴스(3.9.2절)와 점검 인스턴스(7.4절)의 앱 비밀번호는 `2100bitcoin!`(12자)로 고정한다. 두 인스턴스에만 쓰는 시험값이다. 메인넷 설치본과 testnet4 리허설 인스턴스의 앱 비밀번호는 사람이 화면에서 정하고 대화에 넣지 않는다.
- 첫 실행에서 `POST /setup`(`setup_token`, `password`, `password_confirm`)으로 이 값을 정하고 `POST /login`(`password`)으로 로그인한다. 개발 인스턴스의 비밀번호는 바꾸지 않는다. 바꾸기를 시험하려면 단위 테스트로 하거나, 점검 인스턴스에서 바꾼 뒤 같은 실행 안에서 `2100bitcoin!`로 되돌린다.
- `setup_token`은 그 인스턴스의 데이터 폴더에 있는 `setup-token` 파일(6.2.1절)에서 `curl --data-urlencode "setup_token@<파일>"`로 요청 본문에 바로 보낸다. 토큰은 비밀값이라 `cat` 등으로 화면에 내지 않고 명령줄 인자로 넘기지 않는다. 파일 끝의 줄바꿈(`%0A`)은 앱이 앞뒤 공백을 빼고 견주므로 빼지 않아도 된다. 비밀번호를 정하면 앱이 파일을 지운다.

```text
# 개발 인스턴스의 값. 점검 인스턴스는 DATA=$RUN, PORT=18781, JAR는 그 인스턴스의 세션 쿠키 파일
DATA=$HOME/watchdog-dev/data PORT=18791 JAR=$HOME/watchdog-dev/dev-session.txt

# 첫 비밀번호(6.2.1절). 토큰은 파일에서 요청 본문으로 간다. 값을 출력하지 않는다
curl -s -o /dev/null -w '%{http_code} %{redirect_url}\n' \
  --data-urlencode "setup_token@$DATA/setup-token" \
  --data-urlencode 'password=2100bitcoin!' --data-urlencode 'password_confirm=2100bitcoin!' \
  http://127.0.0.1:$PORT/setup
#   303과 /login. 403이면 토큰 파일이 없거나 값이 다르다(6.2.1절의 문구)
test -e "$DATA/setup-token" && echo 남음 || echo 지움     # 지움

# 로그인. 세션 쿠키와 기기 쿠키(6.2.2절)가 쿠키 파일에 들어간다
(umask 077; curl -s -o /dev/null -w '%{http_code} %{redirect_url}\n' -c "$JAR" \
  --data-urlencode 'password=2100bitcoin!' http://127.0.0.1:$PORT/login)
#   303과 /
```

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


### 7.2 Sparrow 시험 지갑과 시험 계정 A1

만들기와 S11의 시험 계정은 A1 하나다. 사람이 노트북에 설치한 Sparrow로 만든 시험 전용 지갑이고, 시험 거래의 서명도 사람이 그 Sparrow로 한다. 와치독 월렛은 와치온리라 서명 기능이 없고(2.2절), testnet4 노드에도 코어 지갑을 만들지 않는다.

| 이름 | 주소 종류 | descriptor | 키 | 파생 경로 |
|---|---|---|---|---|
| A1 «시험 네이티브» | `native_segwit` | `wpkh(…)` | Sparrow 시험 지갑의 출력 descriptor에 든 tpub | `84h/1h/0h` |

사람이 하는 일(S00에서 한 번):

1. 노트북에 Sparrow를 설치하고 testnet4 네트워크로 띄운다. Sparrow README는 실행 인자 `-n testnet4`(`--network testnet4`)나 환경 변수 `SPARROW_NETWORK=testnet4`로 고른다고 적는다 `[확인됨: 문서]`. testnet4의 지갑과 설정은 메인넷과 다른 하위 폴더에 따로 둔다. 실제로 띄워 지갑을 만들어 보는 것은 `[확인 전]`이다.
2. 시험 전용 지갑을 하나 만든다. 이름 «watchdog-test», 주소 종류 Native Segwit, 파생 경로 `m/84'/1'/0'`이다. 키는 Sparrow 안에서 새 니모닉으로 만든다. 지갑을 만드는 화면과 칸의 이름은 `[확인 전]`이다.
3. 그 지갑의 Settings 화면에서 출력 descriptor를 복사해 서버의 `~/watchdog-dev/sparrow-test.txt`에 한 줄로 넣고 권한을 0600으로 둔다. descriptor가 보이는 자리와 복사하는 방법은 `[확인 전]`이다.
4. testnet4 faucet에서 Sparrow의 Receive 화면이 보이는 입금 주소로 0.001 tBTC(100,000 sats) 이상을 받는다. faucet은 사람이 고른다.

- descriptor의 꼴: 기대하는 꼴은 `wpkh([지문/84h/1h/0h]tpub…/<0;1>/*)#체크섬` 또는 입금 주소 체인만 적은 `wpkh([지문/84h/1h/0h]tpub…/0/*)#체크섬`이다. Sparrow가 실제로 내는 꼴(`<0;1>`인지 `/0/*`인지, 강화 표시가 `h`인지 `'`인지, 체크섬이 붙는지, testnet4 키를 tpub로 적는지)은 `[확인 전]`이다. 아래 읽는 법은 이 차이를 모두 받는다.
- 니모닉: 이 지갑의 니모닉은 Sparrow 밖으로 꺼내지 않는다. 대화, 서버의 파일, 로그에 넣지 않고, 메인넷과 하드월렛에 쓰지 않는다. 메인넷 니모닉과 개인 키를 다루지 않는다는 원칙(2.2절)과 별개인 testnet4 시험 전용 지갑이다. `sparrow-test.txt`에는 공개 descriptor만 둔다.
- 시험값: 이 지갑의 공개 키, 키 출처, 주소, 거래 ID, 금액은 시험값이라 보고에 실어도 된다. 로그, 커밋 메시지, ROADMAP의 «진행» 메모에는 남기지 않는다.
- 실제 노드와 견주는 계정은 A1 하나다. 네스티드 세그윗과 레거시 계정의 descriptor, 확장 공개 키 정규화(ypub, zpub, upub, vpub)는 단위 테스트가 판정한다.

에이전트가 descriptor를 읽는 법:

```text
F=$HOME/watchdog-dev/sparrow-test.txt
stat -c '%a' "$F"                                                  # 600
grep -cE '[tuvxyz]prv[1-9A-HJ-NP-Za-km-z]{100,}' "$F"              # 0. 1 이상이면 개인 키가 든 파일이다. 내용을 출력하지 않고 멈춘다
KEY=$(head -n 1 "$F" | sed -nE "s/^wpkh\((\[[0-9a-fA-F]{8}(\/[0-9]+['h])+\]tpub[1-9A-HJ-NP-Za-km-z]+)\/.*$/\1/p" | tr "'" h)
echo "$KEY"                                                        # [지문/84h/1h/0h]tpub… 한 줄
RECV=$(CLI getdescriptorinfo "wpkh($KEY/0/*)" | jq -r .descriptor)      # 입금 descriptor
CHANGE=$(CLI getdescriptorinfo "wpkh($KEY/1/*)" | jq -r .descriptor)    # 잔돈 descriptor
```

- `KEY`가 비었거나 `[<16진수 8자>/84h/1h/0h]tpub`로 시작하지 않으면 멈추고 사람에게 파일의 꼴을 묻는다. 에이전트가 파일을 고치지 않는다.
- `KEY`, `RECV`, `CHANGE`는 공개 시험값이라 출력해도 된다. `CLI getdescriptorinfo "$RECV"`의 `hasprivatekeys`는 `false`다.

등록: `POST /accounts`(6.4.1절)로 A1을 등록한다. `xpub` 칸에 키 출처를 붙인 `KEY`를 그대로 넣으므로 `fingerprint`, `path` 칸은 비운다. 점검 인스턴스는 포트와 세션 쿠키 파일을 바꾼다.

```text
curl -s -o /dev/null -w '%{http_code} %{redirect_url}\n' -b ~/watchdog-dev/dev-session.txt \
  --data-urlencode 'label=시험 네이티브' -d script_type=native_segwit --data-urlencode "xpub=$KEY" \
  http://127.0.0.1:18791/accounts
#   303과 /accounts/<A1의 id>
```

사람이 서명하는 곳(S09, S11):

1. 에이전트가 A1의 초안을 만든다. 받는 주소는 A1의 다음 입금 주소(`/api/accounts/{id}/addresses?branch=0`에서 `used`가 `false`인 첫 주소), 금액은 20,000 sats다. 시험 금액이 A1 밖으로 나가지 않게 한다. 수수료율은 `/api/fee-rate`의 `fee_rate_sat_vb`(6.6.3절)를 넣고, `null`이면 2를 넣는다.

```text
curl -s -o /dev/null -w '%{http_code} %{redirect_url}\n' -b ~/watchdog-dev/dev-session.txt \
  -d account_id=<A1의 id> -d to_address=<다음 입금 주소> -d amount_sats=20000 -d fee_rate_sat_vb=<수수료율> \
  http://127.0.0.1:18791/send/drafts
#   303과 /send/drafts/<초안 id>
```

2. 에이전트는 초안 번호, 받는 주소, 금액, 수수료를 보고하고 멈춘다(`blocked`). 띄운 인스턴스는 그대로 둔다.
3. 사람이 브라우저로 그 인스턴스의 초안 화면(`/send/drafts/<초안 id>`)을 연다. 서명 전 PSBT를 파일(`.psbt` 내려받기)이나 QR(단일 QR, BBQr)로 Sparrow에 넘기고, Sparrow 화면에서 받는 주소, 금액, 잔돈을 대조한 뒤 서명한다. 받는 주소와 잔돈은 모두 이 지갑의 주소다. 서명본을 파일로 저장하거나 QR로 띄워 초안 화면에 들여온다(파일 올리기, 카메라 QR 읽기, 글자 붙여 넣기. 6.7.7절, 6.7.8절). 초안 상태가 «서명함»이 되면 «서명본을 들여왔어»라고 말한다.
4. 에이전트는 `/api/drafts/<초안 id>`의 `status`가 `signed`인지 보고 전파한다(6.7.9절). 전파 직후 그 거래가 A1에 미확인으로 나타나는지, 확정을 기다린 뒤(7.1.1절, 상한 60분) 확정으로 바뀌는지 API로 본다.

- Sparrow가 PSBT 파일과 QR을 여는 메뉴, BBQr과 단일 QR을 읽는지, 서명본을 어떤 QR 꼴(UR 등)로 띄우는지는 `[확인 전]`이다. 파일로 주고받는 길이 가장 확실하다.
- Sparrow는 서버에 연결하지 않은 채(오프라인) 서명기로만 써도 된다. Sparrow로 잔액을 보려면(권함) Sparrow를 testnet4 서버에 연결한다. 어느 서버에 연결할지는 사람이 정한다.
- 개발 인스턴스는 `WATCHDOG_COOKIE_SECURE=0`이라 SSH 포트 포워딩의 `http://127.0.0.1:18791`에서 로그인된다(3.9.2절). 점검 인스턴스(18781)는 `Secure` 쿠키를 쓰므로, 브라우저가 SSH 포트 포워딩의 `http://127.0.0.1:18781`에서 로그인을 유지하는지는 `[확인 전]`이다. 유지하지 않으면 에이전트가 서명 전 PSBT를 `GET /send/drafts/{id}/psbt`로 점검 데이터 폴더에 받아 두고, 사람이 그 파일을 Sparrow에 넘겨 서명한 파일을 같은 폴더에 두면, 에이전트가 `POST /send/drafts/{id}/signed`의 `file` 필드로 들여온다.

### 7.3 손 대조

앱이 보이는 A1의 첫 주소, UTXO, 잔액, 거래, 수수료를 코어의 조회 결과와 견주는 절차다. 코어 지갑 없이 조회 RPC만 쓴다. 단계 끝 확인과 7.4절이 쓴다. `RECV`, `CHANGE`는 7.2절에서 읽은 입금 descriptor와 잔돈 descriptor다. 앱 쪽 명령은 개발 인스턴스(포트 18791, `~/watchdog-dev/dev-session.txt`)로 적었고, 점검 인스턴스는 포트와 세션 쿠키 파일을 바꾼다.

- 대조할 때: A1에 미확인 거래가 없어야 한다. 에이전트가 전파한 거래가 모두 확정됐고(7.1.1절), 앱 A1의 `balance.unconfirmed_sats`가 0이며 `spent_by_mempool_txid`가 있는 UTXO가 없을 때만 대조한다. `scantxoutset`은 블록에 든 UTXO만 보므로 A1의 거래가 멤풀에 있으면 앱과 어긋난다. faucet 입금처럼 남이 보낸 거래가 아직 미확인이면 확정을 기다린다. 미확인 거래는 앱에 미확인으로 나타나는지만 본다(ROADMAP S09).
- 동기화 기다리기 W: `POST /sync/all`을 보낸 시각을 t라 할 때, 모든 계정에 `finished_at` > t이고 `result = ok`이며 `end_height`가 `getblockcount`와 같은 실행이 있고, `/api/sync/status`의 `running`과 대기 줄이 비어 있을 때까지 기다린다. 몇 분 간격으로 본다. `finished_at`은 나노초 시각(4.1절)이라 t와 같은 초 안에 끝난 실행도 앞뒤가 갈린다. 6.5.7절의 «끝난 뒤 한 번 더» 규칙 덕분에 t에 돌던 계정에도 t 뒤에 시작하는 실행이 생긴다.
- 기다리는 동안 새 블록이 나와 `end_height`가 `getblockcount`보다 작으면 `POST /sync/all`부터 다시 한다. 대조를 마친 뒤 `getblockcount`가 W 때와 다르면 W부터 다시 한다.
- W의 상한은 60분이다. 첫 동기화는 블록 0부터 testnet4 전체를 훑어 수십 분 걸릴 수 있고, 정확한 시간은 `[확인 전]`이다. 상한을 넘으면 앱의 실패로 보지 않고 `/api/sync/status`의 진행률과 블록 높이를 적고 멈춘다.
- 금액: 코어가 BTC로 주는 값은 1억을 곱해 반올림한 sats로 견준다.

D1 첫 주소: 두 명령의 주소가 같다. 사람은 이 주소를 Sparrow의 Receive 화면 주소와 눈으로 견준다(권함).

```text
CLI deriveaddresses "$RECV" "[0,0]"
curl -s -b ~/watchdog-dev/dev-session.txt 'http://127.0.0.1:18791/api/accounts/<A1의 id>/addresses?branch=0' | jq -r '.addresses[0].address'
```

D2 UTXO와 잔액:

```text
SCAN=$(CLI scantxoutset start "[{\"desc\":\"$RECV\",\"range\":1000},{\"desc\":\"$CHANGE\",\"range\":1000}]")
printf '%s' "$SCAN" | jq '.success, .height, (.total_amount * 1e8 | round)'
diff <(printf '%s' "$SCAN" | jq -r '.unspents[] | [.txid, .vout, (.amount * 1e8 | round), .height] | @tsv' | sort) \
     <(curl -s -b ~/watchdog-dev/dev-session.txt http://127.0.0.1:18791/api/accounts/<A1의 id>/utxos | jq -r '.utxos[] | [.txid, .vout, .value_sats, .block_height] | @tsv' | sort)
curl -s -b ~/watchdog-dev/dev-session.txt http://127.0.0.1:18791/api/accounts/<A1의 id> | jq '.balance'
```

- `success`가 `true`이고 `height`가 W 때의 `getblockcount`와 같다. 다르면 W부터 다시 한다.
- UTXO: `diff`의 출력이 없다. 곧 `scantxoutset`의 `(txid, vout, 금액, 높이)` 집합과 앱의 `(txid, vout, value_sats, block_height)` 집합이 같다.
- 잔액: `confirmed_sats`가 `total_amount`(sats)와 같고, `unconfirmed_sats`가 0이며, `total_sats`가 `confirmed_sats`와 같다.
- `range` 1000은 두 주소 체인의 0~1000번 주소를 본다. 시험 지갑은 이보다 적은 주소를 쓴다. `scantxoutset`은 UTXO 집합 전체를 훑어 몇 분 걸릴 수 있고 한 번에 하나만 돈다. 걸리는 시간과, 응답의 꼴(`success`, `height`, `unspents`의 `txid`, `vout`, `amount`, `height`, `total_amount`)이 testnet4 노드에서 코어 문서와 같은지는 `[확인 전]`이다.

D3 거래:

- D2의 UTXO마다 그 거래 ID가 A1 거래 목록(`/api/accounts/{id}/transactions`)에 있고, 그 거래 객체의 `block_height`가 `scantxoutset`의 `height`와 같다.
- 에이전트가 전파한 거래(받는 주소와 잔돈이 모두 A1이다)는 거래 목록에서 `net_sats`가 `-fee_sats`다.
- A1의 거래 전체 목록은 코어 지갑 없이 따로 셀 방법이 없어 견주지 않는다. 거래를 찾는 동작은 단위 테스트가 판정한다.

D4 수수료: 확정된 A1 거래 하나 이상(faucet 입금도 된다. 그 거래는 «보낸 쪽 부담»으로 보인다)에서 앱 거래 객체의 `fee_sats`가 그 블록 `getblock <해시> 2`의 그 거래 `fee`(sats)와 같다. 프루닝하지 않은 노드라 블록마다 되돌리기 자료(undo)가 있어 `fee`가 나온다.

```text
CLI getblock "$(CLI getblockhash <앱 거래 객체의 block_height>)" 2 | jq '.tx[] | select(.txid == "<거래 ID>") | (.fee * 1e8 | round)'
```

- 단계마다 견준 결과는 표(항목, 앱 값, 코어 값, 같음 여부)로 보고에 싣는다.

### 7.4 S11 전체 점검 순서와 판정

ROADMAP의 S11이 이 절대로 한다. 점검 인스턴스는 포트 18781(Tor 전용 포트 18782), 네트워크 testnet4, 새 데이터 폴더 `~/watchdog-dev/check-runs/run-<시각>`(0700)이고, 결과 파일은 `~/watchdog-dev/check-runs/last.txt`다. 개발 인스턴스(18791)와 따로 돈다.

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
   - 첫 비밀번호: `POST /setup`으로 `2100bitcoin!`를 정하고 로그인한다(7.1.2절). `setup_token`은 `$RUN/setup-token`에서 파일로 보내고 값을 출력하지 않는다. 토큰 없이 보낸 `POST /setup`은 403이고, 파일에서 보낸 토큰으로 303이며, 그 뒤 `$RUN/setup-token`이 없다. 로그인 응답의 세션 쿠키에 `HttpOnly`, `Secure`, `SameSite=Strict`가 있다(6.2.3절). 같은 응답의 기기 쿠키 `watchdog_device_testnet4`에 `Path=/login`, `HttpOnly`, `Secure`, `SameSite=Strict`, `Max-Age=34560000`이 있다(6.2.2절).
   - RPC 설정: 7.1.3절대로 넣고 `/api/status`의 `node.chain`이 `testnet4`, `node.reachable`이 `true`다. 데이터 폴더의 DB에 RPC 비밀번호가 평문으로 없다(7.1.3절의 `grep`).
   - 계정 등록: A1을 7.2절대로 등록하고 첫 입금 주소를 D1(7.3절)로 견준다. 확장 개인 키 꼴과 12낱말을 계정 등록 칸에 넣으면 400이고 응답에 넣은 문자열이 없다(6.4.4절). 넣는 값은 단위 테스트처럼 실행 중에 만들고 저장소에 쓰지 않는다.
   - 첫 동기화: W(7.3절)로 끝날 때까지 기다린다.
   - 대조: A1에 미확인 거래가 없을 때 D1~D4(7.3절).
   - 전송: 7.2절 «사람이 서명하는 곳»의 1대로 A1의 초안을 만들고, `decodepsbt`로 최상위 `tx`가 있고 `psbt_version`이 0이며 입력의 마스터 지문과 파생 경로가 등록한 키 출처와 같은지 본다. 그리고 멈추고(`blocked`) 사람에게 Sparrow 서명과 들여오기를 맡긴다(같은 곳의 2, 3). 점검 인스턴스는 띄운 채 두고, 다음 세션은 `ls -d ~/watchdog-dev/check-runs/run-* | tail -n 1`로 같은 데이터 폴더를 찾아 이어 간다. 사람이 «서명본을 들여왔어»라고 하면 전파하고, 거래가 앱에 미확인으로 나타나는지 본 뒤 확정을 기다리고(7.1.1절, 상한 60분), W와 D1~D4를 다시 한다. 거래 목록에 그 거래가 확정으로 있고 초안 상태가 `broadcast`다.
4. 로그 검사: 점검 인스턴스의 로그(`$RUN/app.log`)에서 6.2.9절이 금지한 값의 꼴(확장 개인 키 꼴, 3에서 넣은 12낱말, RPC 비밀번호, 세션 토큰)을 찾는다. RPC 비밀번호는 7.1.3절처럼 `grep -c -F -f <(…)`로 세고, 세션 토큰은 세션 쿠키 파일(curl 쿠키 파일은 탭으로 나눈 줄의 여섯째 칸이 이름, 일곱째 칸이 값이다)에서 `<(awk '$6 ~ /^watchdog_session_/ {print $7}' <쿠키 파일>)`로 꺼내 같은 꼴로 센다. 명령과 줄 수만 적고 찾은 값은 출력하지 않는다. 줄 수가 모두 0이면 통과다.
5. 결과를 `~/watchdog-dev/check-runs/last.txt`에 쓴다. 항목마다 한 줄로 `<항목>: 통과` 또는 `<항목>: 실패 <까닭>`을 적는다. 항목은 차례로 `단위 테스트`, `C1~C5`, `저장소 검사`, `첫 비밀번호`, `RPC 설정`, `계정 등록`, `첫 동기화`, `대조`, `전송`, `로그 검사`다. 마지막 줄은 모두 통과면 `점검: 통과`, 아니면 `점검: 실패 <처음 실패한 항목>`이다. 첫 줄에는 시각과 점검 데이터 폴더의 경로를 적는다. 주소, 거래 ID, 금액, xpub, 비밀번호는 Sparrow 시험 지갑의 시험값이라도 이 파일에 쓰지 않는다.
6. 실패가 있으면 앞 항목부터 고친다. 고치는 일은 `AGENTS.md`의 역할대로 만드는 쪽에 맡기고 검토를 받는다. 고친 뒤 2부터 다시 하고, 다시 할 때는 새 데이터 폴더를 만든다. 세 번째에도 실패가 남으면 멈추고 남은 실패와 차례마다 고친 것을 적는다. 실패가 앱이 아닌 환경(노드, 포트, 디스크, 확정이나 동기화가 상한을 넘김)에서 나면 고치지 않고 바로 멈춘다.
7. 점검 인스턴스를 멈춘다(`kill "$(cat "$RUN/app.pid")"`). 데이터 폴더는 지우지 않는다.
8. 검수 자료를 보고에 모은다: `last.txt`의 내용, 저장소 검사 1~6의 출력, `git log --oneline`의 단계 커밋 목록, 4의 명령과 줄 수.
9. 커밋: 고친 코드가 있으면 `[S11] 전체 점검과 검수`로 커밋하고 본문에 고친 것과 `last.txt`의 마지막 줄을 적는다. 고친 코드가 없으면 같은 제목과 본문으로 빈 커밋(`git commit --allow-empty`)을 한다. 그다음 진행 표시 커밋을 한다.

판정: `last.txt`의 마지막 줄이 `점검: 통과`이고 저장소 검사 1~6이 3.8절의 기대 출력과 같으면 S11의 점검을 통과한 것이다. 그 뒤 사람이 7.5절로 검수한다.

- 전체 점검에 걸리는 시간은 `[확인 전]`이다. 첫 동기화, 사람의 서명, 확정 기다리기를 합쳐 한 시간 넘게 걸릴 수 있다.
- 점검 시작 전 A1의 확정 잔액(D2의 `total_amount`)은 0.0003 tBTC 이상이어야 한다(ROADMAP S11 사전 조건). 모자라면 사람이 faucet에서 Sparrow의 입금 주소로 더 받는다.
- 다시 할 때(6) 새 데이터 폴더에서도 같은 A1을 등록한다. 앞 실행의 전송으로 A1의 UTXO가 바뀌었어도 D1~D4는 그때의 `scantxoutset`과 견주므로 그대로 쓴다.

### 7.5 검수 점검표

S11의 점검을 통과한 뒤 사람이 직접 본다. 에이전트는 표의 명령 출력을 모아 보고에 싣고, 판정은 사람이 한다. 하나라도 맞지 않으면 testnet4 리허설로 가지 않는다.

| 항목 | 보는 법 | 맞는 결과 |
|---|---|---|
| 니모닉과 개인 키를 받는 곳이 없다 | 로그인한 모든 화면(5.3절의 GET 화면, 계정마다 하위 화면 포함)의 HTML에서 `<input>`, `<textarea>`의 `name`을 본다 | `mnemonic`, `seed`, `xprv`, `private`, `passphrase`(대소문자 무관)를 포함하는 이름이 없다 |
| 비밀값을 넣으면 거부한다 | 계정 등록의 `label`, `xpub`, `fingerprint`, `path`, 전송의 `to_address`, 주소 검색의 `q`, RPC 설정의 `username`, `cookie_file`, Tor 설정의 `onion_host`에 확장 개인 키 꼴과 12낱말을 하나씩 넣는다(7.4절 3과 같은 방법) | 모두 400이고 응답에 넣은 문자열이 없다. 계정 수와 설정 값이 바뀌지 않는다 |
| 서명 기능이 없다 | 화면과 초안 화면을 본다. 저장소 검사 3(3.8절) | 서명 단추와 개인 키 입력이 없다. 저장소 검사 3의 출력이 없다 |
| 하드월렛을 케이블로 연결하는 기능이 없다 | 화면과 `web/static/js/`를 본다 | USB, WebUSB, WebHID를 쓰는 곳이 없다 |
| 와치독 월렛이 스스로 외부 서비스에 연결하지 않는다 | 저장소 검사 6(3.8절). 개발자 도구의 네트워크 탭을 켜고 화면 몇 개를 연다. 거래 ID 링크는 누르지 않는다 | 저장소 검사 6이 3.8절이 허용한 줄만 낸다. 네트워크 탭에 앱 주소 밖의 요청이 없다. 화면의 외부 링크는 거래 ID의 mempool.space 새 탭 링크뿐이다(5.4절) |
| 127.0.0.1에만 묶인다 | `ss -ltnH '( sport = :18781 or sport = :18782 )'`(점검 인스턴스가 떠 있을 때) | `127.0.0.1:18781`과 `127.0.0.1:18782` 두 줄(앱 포트와 Tor 전용 포트, 6.9.1절) |
| 응답에 RPC 비밀번호가 없다 | 로그인한 모든 화면과 API(5.5절)의 응답을 파일로 받아 7.1.3절처럼 `grep -c -F -f <(…)`로 센다 | 모두 0 |
| DB와 로그에 비밀값이 평문으로 없다 | 7.1.3절의 DB `grep`, 7.4절 4의 로그 검사 | 모두 0 |
| 확장 개인 키 문자열이 저장소에 없다 | 저장소 검사 5(3.8절) | 출력 없음 |
| DB, 키, 설정, PSBT가 추적 대상이 아니다 | 저장소 검사 4(3.8절) | 출력 없음 |
| 의존성이 스택 표 그대로다 | 저장소 검사 1, 2(3.8절). `web/static/vendor/`의 `sha256sum`과 `VERSIONS.txt` | 3.8절의 기대 출력과 같다. 해시가 같다 |
| 전체 점검 결과 | `~/watchdog-dev/check-runs/last.txt` | 마지막 줄이 `점검: 통과` |
| 화면 | 개발 인스턴스를 SSH 포트 포워딩으로 열어 대시보드, 계정 요약, 주소, UTXO, 거래, 동기화, 초안 화면을 본다 | 잔액과 거래가 보고의 손 대조 값(7.3절)과 같다. Sparrow가 서버에 연결돼 있으면 Sparrow 시험 지갑의 잔액과도 같다 |

- 위 표를 마치면 `docs/testnet4-리허설.md`대로 자기 하드월렛으로 리허설한다. 하드월렛, 휴대전화 카메라, HTTPS 주소의 PWA 설치, Tor 브라우저는 이 표에서 보지 않고 리허설과 설치본에서 본다.
