> 담는 절: 6, 6.1, 6.3

## 6. 동작

### 6.1 공통 규칙과 코어 RPC

#### 6.1.1 금액과 수수료율 바꾸기

- 코어 RPC의 BTC 금액은 JSON 숫자다. `json.Decoder.UseNumber()`로 문자열 그대로 받아 소수점 아래 8자리까지 정수 연산으로 sats로 바꾼다. 부동소수점을 거치지 않는다. 소수점 아래가 8자리를 넘으면 오류로 본다.
- 코어에 금액을 보낼 때(예: `createpsbt`)는 sats를 `정수부.소수8자리` 꼴의 JSON 숫자 리터럴로 쓴다. 30,000,000 sats는 `0.30000000`이다.
- 코어의 수수료율(BTC/kvB)은 100,000을 곱해 sat/vB로 바꾸고 소수 첫째 자리 아래를 버린다. 0.00000100 BTC/kvB는 0.1 sat/vB다.
- 화면의 금액은 `0.12345678 BTC`와 `12,345,678 sats`를 함께 보인다. 음수(거래 목록과 대시보드의 순증감 등)는 부호를 맨 앞에 붙이고 절댓값을 같은 꼴로 쓴다: 값 -3000282는 `-0.03000282 BTC`와 `-3,000,282 sats`, 값 -150000000은 `-1.50000000 BTC`다.

#### 6.1.2 코어 JSON-RPC 클라이언트

- `net/http`와 `encoding/json`으로 직접 만든다. 요청은 `POST http://<host>:<port>/`, 본문 `{"jsonrpc":"1.0","id":<번호>,"method":"…","params":[…]}`, HTTP 기본 인증이다.
- 연결은 루프백 IP로만 맺는다. `localhost`는 이름 풀이를 하지 않고 127.0.0.1로 바꿔 연결하고, 연결을 맺는 단계에서 루프백이 아닌 IP를 거부한다. 환경 변수의 프록시 설정을 쓰지 않고 리디렉션을 따라가지 않는다. 이름 풀이가 루프백 밖 주소를 돌려줘 그쪽으로 기본 인증을 보내는 일을 막는다.
- 인증: `userpass`면 저장한 사용자 이름과 비밀번호(복호화해 메모리에서만 쓴다). `cookie`면 요청할 때마다 쿠키 파일을 읽어 `사용자:비밀번호`로 쓴다(코어가 재시작하면 쿠키가 바뀐다). 쿠키 파일은 일반 파일인지 먼저 보고 4KiB까지만 읽는다(FIFO나 장치 파일에서 막히지 않게). 없거나 일반 파일이 아니거나 읽지 못하면 «인증 실패(쿠키 파일을 읽지 못했다)», 경로가 절대 경로가 아니거나 내용이 `사용자:비밀번호` 꼴이 아니거나 4KiB를 넘으면 «인증 실패(쿠키 파일의 꼴이 틀렸다)»로 끝내고 RPC를 보내지 않는다. 문구에 쿠키 파일의 경로와 내용을 넣지 않는다.
- 시간 제한: `scanblocks`와 `getdescriptoractivity`는 300초, 나머지는 120초. HTTP 요청을 처리하는 동안 부르는 RPC에는 6.2.7절의 `WriteTimeout`(60초)보다 짧은 상한을 따로 건다. 넘으면 502 화면이 브라우저에 전달되지 않기 때문이다. RPC 설정 저장의 확인(6.3.2절 2단계), 노드 상태 조회(6.3.3절), 계정 등록의 RPC(6.4.2절 7, 8단계)는 한 요청의 RPC를 모두 합쳐 30초다. 이 상한이 끝나면 «연결 실패»로 본다.
- 오류 구분: 연결 거부, 시간 초과, 전송 오류는 «연결 실패», HTTP 401은 «인증 실패», 응답의 `error` 객체는 «RPC 오류»(코드와 문구를 보존), 코드 -28은 «노드가 시작 중», JSON이 아닌 응답과 `error` 없이 200이 아닌 상태, `result`가 없는 응답, 128MiB를 넘는 응답은 «잘못된 응답»이다. 화면 문구는 5.2절, 로그는 6.2.9절을 따른다.
- 와치독 월렛은 6.1.3절 표의 RPC만 부른다. 지갑 RPC와 `-rpcwallet` 경로(`/wallet/<이름>`)를 쓰지 않는다.

#### 6.1.3 부르는 코어 RPC

| RPC | 인자 | 쓰는 곳 | 근거 |
|---|---|---|---|
| `getblockchaininfo` | 없음 | chain 검사, 노드 상태 | |
| `getnetworkinfo` | 없음 | 코어 버전(`version`, `subversion`) | |
| `getindexinfo` | 없음 | 블록 필터 인덱스 상태 | `[확인됨]` txindex를 끈 노드에서 블록 필터 인덱스만 나온다 |
| `getmempoolinfo` | 없음 | `mempoolminfee` | `[확인됨]` 거래가 없는 새 로컬 시험 체인에서 0.00000100 |
| `getblockcount` | 없음 | 최신 높이 | |
| `getblockhash` | 높이 | 체크포인트 해시, 기준점, 재조직 확인, 수수료용 블록 해시 | |
| `getblockheader` | 블록 해시, `true` | 블록 시각 | |
| `getdescriptorinfo` | descriptor | 체크섬 붙이기, 비밀 키 포함 여부 확인 | |
| `deriveaddresses` | descriptor, `[시작, 끝]` | 주소 파생 | `[확인됨]` 0번 주소가 같은 descriptor의 코어 지갑 첫 주소와 같다 |
| `validateaddress` | 주소 | 받는 주소와 검색어 검사, scriptPubKey 길이 | |
| `scanblocks` | `"start"`, `[{"desc":…, "range":[0, 끝]}…]`, 시작 높이, 끝 높이 | 관련 블록 찾기 | `[확인됨]` 키 출처가 붙은 descriptor로 입금 거래가 든 블록을 찾았다. 내 출력을 입력으로 쓰기만 한 블록도 돌려주고, 무효로 한 블록은 돌려주지 않는다 |
| `scanblocks` | `"abort"` | 동기화 취소(보내기만 하고 멈춘다고 기대하지 않는다, 6.5.8절) | `[확인됨]` 로컬 시험 체인(블록 248)에서 진행 중인 `start`에 `abort`를 보내면 `true`를 돌려주지만 그 `start`는 `completed: true`로 끝났다(노드에서 한 번, 1차 구현의 앱 로그에서 두 번). 같은 동안 `scanblocks "status"`는 `progress` 100을 돌려줘 진행 판단에 쓸 수 없었다. (확인 필요: 메인넷의 큰 훑기에서는 `completed: false`로 끝나는지, `prd/90`의 확인 4번) |
| `getdescriptoractivity` | 블록 해시 배열, scanobjects, `false` | 확정 이벤트 | `[확인됨]` receive 이벤트(금액, 높이, 주소)를 돌려줬다. 활성 체인 밖 블록 해시에는 오류 -8 «Block is not in main chain»을 돌려준다 |
| `getdescriptoractivity` | `[]`, scanobjects, `true` | 멤풀 이벤트 | `[확인됨]` 높이 없는 spend와 receive 이벤트가 나온다 |
| `getrawtransaction` | txid, `2`, 블록 해시 | 확정 거래의 수수료 | `[확인됨]` txindex 없이 `fee`와 입력의 이전 출력 금액이 나온다 |
| `getmempoolentry` | txid | 미확인 거래의 수수료 | `[확인됨]` `fees.base` |
| `estimatesmartfee` | `3` | 전송 수수료율 | `[확인됨]` 거래가 없는 새 로컬 시험 체인에서 수수료율 없이 `errors`만 돌려준다. 거래가 쌓인 로컬 시험 체인에서는 `{"feerate": 0.00000100, "estimator": "mempool_policy", "blocks": 2}`를 돌려줬다. testnet4에서 돌려주는 값은 `[확인 전]`이다 |
| `createpsbt` | 입력 배열, 출력 배열, `0`, `true`, `2`, `0` | 서명 전 PSBT의 뼈대. 다섯째 인자는 거래 버전(2), 여섯째 인자는 PSBT 버전(0)이다. 코어 32.1은 둘 다 기본값이 2라서 여섯째 인자를 주지 않으면 PSBT 버전 2가 나온다 | `[확인됨]`(실습 기기) |
| `utxoupdatepsbt` | PSBT, scanobjects | 입력의 `witness_utxo`와 키 출처 채우기 | `[확인됨]` 입력과 잔돈 출력에 `bip32_derivs`가 채워지고 남에게 가는 출력에는 채워지지 않는다 |
| `decodepsbt` | PSBT | 초안 검증과 내역, 서명본 대조 | `[확인됨]` |
| `finalizepsbt` | PSBT, `true` | 서명본 완결 | `[확인됨]` 1차 구현 때 로컬 시험 체인의 코어 지갑이 서명한 PSBT를 완결했다. testnet4에서 Sparrow가 서명한 PSBT는 `[확인 전]`(7.2절) |
| `decoderawtransaction` | 원시 거래 16진수 | 서명본 대조 | |
| `testmempoolaccept` | `[원시 거래]` | 전파 전 시험. 결과의 첫 항목에서 `allowed`, `reject-reason`, `vsize_bip141`(화면에 보이는 가상 크기), `fees.base`를 읽는다. `vsize`는 코어 32.1에서 DEPRECATED이고 서명 연산 수로 보정한 크기라 읽지 않는다 | `[확인됨]` |
| `sendrawtransaction` | 원시 거래 | 전파 | `[확인됨]` |

- `getdescriptoractivity` 이벤트의 필드 `[확인됨]`: receive는 `amount`, `blockhash`, `height`, `output_spk`, `txid`, `type`, `vout`이고, spend는 `amount`, `blockhash`, `height`, `prevout_spk`, `prevout_txid`, `prevout_vout`, `spend_txid`, `spend_vin`, `type`이다. spend 이벤트의 `amount`는 쓰인 이전 출력의 금액이다. `output_spk`와 `prevout_spk`에는 `address`, `asm`, `desc`, `hex`, `type`이 있고, 와치독 월렛은 `address`로 주소 체인과 번호를 찾는다.
- `getdescriptoractivity`의 셋째 인자(멤풀 포함 여부)는 생략하면 `true`다 `[확인됨]`. 와치독 월렛은 위 표대로 늘 `false`나 `true`를 넘긴다. 확정 이벤트만 받을 때 생략하면 멤풀 이벤트가 섞인다.

### 6.3 RPC 설정과 노드 상태

#### 6.3.1 입력

`POST /settings/rpc` 필드:

| 필드 | 규칙 |
|---|---|
| `host` | `127.0.0.1`, `localhost`, `::1` 가운데 하나. 다른 값은 400 «RPC는 이 서버 안(127.0.0.1)의 노드에만 연결한다» |
| `port` | 1~65535. 비우면 3.5절의 코어 RPC 기본 포트 |
| `auth_mode` | `userpass` 또는 `cookie` |
| `username` | `userpass`일 때 필수. 1~64자, 콜론 없음 |
| `password` | `userpass`일 때 처음 저장이면 필수, 그 뒤로는 비우면 기존 값 |
| `cookie_file` | `cookie`일 때 필수. 절대 경로 |

#### 6.3.2 저장 순서

1. 입력을 검사한다.
2. 그 정보로 `getblockchaininfo`를 부른다(30초 상한, 6.1.2절). 실패하면(6.1.2절의 다섯 종류) 저장하지 않고 502와 5.2절의 문구를 보인다. 입력 오류(1단계)에서는 노드에 요청하지 않는다.
3. `chain`이 3.5절 표의 값과 다르면 저장하지 않고 400 «노드의 chain이 main이다. 이 인스턴스는 testnet4다»처럼 보인다.
4. 비밀번호를 6.2.8절대로 암호화해 저장하고 `303 /settings`로 보낸다.
5. 저장한 뒤 계정이 있으면 모든 계정을 대기 줄에 세운다(trigger `manual`).

#### 6.3.3 노드 상태

`/node`, 대시보드 요약, `/api/status`가 보여 주는 값(아래 세 RPC를 차례로 부르고, 모두 합쳐 30초 상한, 6.1.2절. `getblockchaininfo`의 chain이 3.5절 표와 다르면 «chain이 다름»으로 끝내고 나머지를 부르지 않는다. 하나라도 실패하면 그 실패로 끝낸다):

- `getblockchaininfo`: `chain`, `blocks`, `headers`, `verificationprogress`, `initialblockdownload`, `pruned`.
- `getnetworkinfo`: `version`, `subversion`.
- `getindexinfo`: `basic block filter index`의 `synced`, `best_block_height`.
- 경고(`warnings` 배열): 블록 필터 인덱스가 없음(«동기화할 수 없다. bitcoin.conf에 blockfilterindex=1을 넣는다»), 인덱스가 아직 따라오는 중, 코어 버전이 290000 미만(«getdescriptoractivity가 없다»), 프루닝 노드(«거래 이력을 모두 모으지 못한다») (확인 필요: 프루닝 노드에서 `scanblocks`와 `getdescriptoractivity`의 동작, `prd/90`의 확인 17번), 초기 블록 다운로드 중.
- 블록 필터 인덱스가 없거나 코어 버전이 290000 미만이면 동기화를 시작하지 않고 계정의 `last_error`에 같은 문구를 남긴다.

#### 6.3.4 노드에 연결하지 못할 때

- RPC 설정이 없으면 노드 상태에 «RPC 설정이 없다»와 설정 화면 링크를 보인다. 계정 등록과 전송은 400 «먼저 설정에서 RPC를 저장한다»로 거부한다.
- 저장한 설정으로 연결하지 못하면 노드 상태에 실패 종류와 마지막 시도 시각을 보인다. 실패 종류는 6.1.2절의 다섯(연결 실패, 인증 실패, RPC 오류, 노드가 시작 중, 잘못된 응답)과 셋(chain이 다름, RPC 비밀번호가 없다, RPC 설정을 읽지 못했다)이다. «RPC 비밀번호가 없다»는 `reset-secrets`로 비밀번호를 지웠거나 저장한 비밀번호를 풀지 못한 경우이고 설정에서 다시 저장하라고 안내한다. `/node`의 `data-node-error` 값과 `/api/status`의 `node.error`가 이 실패 종류다. 대시보드와 계정 화면은 DB에 있는 데이터를 그대로 보이되 «노드에 연결하지 못해 최신이 아닐 수 있다»를 붙인다.
- 연결이 끊긴 동안 동기화 실행은 `error`로 끝나고 다음 자동 주기에 다시 시도한다.
- 노드 상태는 요청마다 RPC를 부르지 않고 15초 동안 캐시한다(대시보드 조각이 30초마다 갱신된다). RPC 설정을 저장하면 캐시를 비워, 저장 직후의 화면이 새 설정으로 조회한 값을 보이게 한다.

