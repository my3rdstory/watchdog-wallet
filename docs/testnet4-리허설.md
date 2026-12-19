# testnet4 리허설

와치독 월렛을 메인넷에 올리기 전에, 공개 시험망 testnet4에서 실제 하드월렛과 함께 써 보는 순서다. testnet4의 시험용 금액은 값이 없어서 계정 등록, 입금 주소 대조, 서명, 전파에서 실수해도 잃는 것이 없다. 만들기 단계의 시험용 서명 지갑(`dev-signer`) 대신 사람의 하드월렛으로 서명한다.

직접 만들면 순서는 만들기(testnet4 개발 인스턴스, `ROADMAP.md` S00~S11) → testnet4 리허설(이 문서) → 메인넷(`INSTALL.md`)이다. 설치만 하면 testnet4 리허설(권함) → 메인넷이다. **이 문서의 «리허설을 마치는 조건»을 모두 채웠을 때만 메인넷으로 간다.** 메인넷으로 가는 일의 책임은 README의 «쓰는 순서와 주의 사항»에 적었다.

이 문서는 아직 검증 전이다. 아래는 실행해 확인하지 못했다.

- 이 순서를 처음부터 끝까지 실행한 적이 없다. testnet4 초기 동기화에 걸리는 시간과 디스크 크기도 재지 않았다.
- `setup.sh wallet testnet4`가 앱 포트 48780을 HTTPS 8443에 연결하는지, 8443 주소에서 휴대전화 홈 화면 설치와 카메라 QR 읽기가 되는지.
- 하드월렛의 테스트넷 설정이 만드는 확장 공개 키와 주소를 testnet4 인스턴스가 받아들이는지, 하드월렛이 와치독 월렛의 서명 전 PSBT와 QR을 읽는지. 기종마다 다르다.

## 시작 조건

- 설치만 하는 사람: 바로 이 문서로 리허설한다. 2에서 릴리스 태그를 빌드한다.
- 직접 만드는 사람: `ROADMAP.md`의 S00~S11이 모두 `done`이고(`scripts/auto.sh status`), `~/watchdog-dev/check-runs/last.txt`의 마지막 줄이 `점검: 통과`일 때 한다. 사람이 README의 «테스트할 것»대로 검수한 뒤에 한다.
- 이 문서의 단계는 사람이 한다. sudo, Tailscale 로그인, 하드월렛 조작이 들어 있다. 에이전트에게는 명령의 출력을 읽고 풀이하는 일만 맡기고, xpub, 주소, 거래 ID, 비밀번호는 대화에 넣지 않는다.

## 쓰는 값

| 항목 | 값 |
|---|---|
| testnet4 노드의 데이터 폴더 | `~/watchdog-testnet4` |
| 코어 RPC | `127.0.0.1:48332`, 사용자 `watchdog` |
| RPC 비밀번호 파일 | `~/.config/watchdog-wallet/rpc-testnet4.txt` (0600) |
| 와치독 월렛 인스턴스 | 서비스 `watchdog-wallet@testnet4`, 앱 포트 `127.0.0.1:48780`, HTTPS 8443 |
| 인스턴스 데이터 폴더 | `~/.local/share/watchdog-wallet/testnet4` |
| 받는 확장 공개 키 | `tpub`, `upub`, `vpub` |

메인넷 노드(8332)와 포트가 다르다. 직접 만드는 사람은 같은 testnet4 노드를 만들기에도 쓴다. 리허설 인스턴스(48780), 개발 인스턴스(18791), S11 점검 인스턴스(18781)가 모두 이 노드의 48332에 연결한다.

## 1. testnet4 노드 띄우기

sudo 없이 한다. 노드는 메인넷 노드와 따로 돌고, 블록과 로그를 데이터 폴더의 `testnet4` 하위 폴더에 쓴다. 이 노드는 만들기(`ROADMAP.md` S00)와 리허설이 같이 쓴다. S00에서 이미 만들었으면 이 절을 건너뛰고 노드가 도는지만 본다.

RPC 사용자를 만든다. `rpcauth.py`는 코어 배포본(`.tar.gz`)을 푼 폴더의 `share/rpcauth/` 아래에 있다. 출력은 화면 대신 파일로 보내 비밀번호가 화면에 남지 않게 한다. 마지막 명령이 `1`을 출력하면 된다.

```text
mkdir -p ~/watchdog-testnet4 ~/.config/watchdog-wallet && chmod 700 ~/watchdog-testnet4 ~/.config/watchdog-wallet
python3 <코어 배포본을 푼 폴더>/share/rpcauth/rpcauth.py watchdog > ~/.config/watchdog-wallet/rpc-testnet4.txt
chmod 600 ~/.config/watchdog-wallet/rpc-testnet4.txt
grep -c '^rpcauth=watchdog:' ~/.config/watchdog-wallet/rpc-testnet4.txt
```

`bitcoin.conf`를 만든다. 프루닝을 끄고 블록 필터 인덱스를 켜고, RPC를 127.0.0.1의 48332에만 연다. 마지막 명령은 `rpcauth` 줄을 뺀 내용을 보인다.

```text
{ echo 'testnet4=1'; echo 'server=1'; grep '^rpcauth=' ~/.config/watchdog-wallet/rpc-testnet4.txt; printf '%s\n' prune=0 blockfilterindex=1 txindex=0 '' '[testnet4]' rpcbind=127.0.0.1 rpcallowip=127.0.0.1 rpcport=48332; } > ~/watchdog-testnet4/bitcoin.conf
chmod 600 ~/watchdog-testnet4/bitcoin.conf
grep -v '^rpcauth=' ~/watchdog-testnet4/bitcoin.conf
```

노드를 띄우고 동기화를 본다. 마지막 줄은 와치독 월렛이 쓸 `watchdog` 사용자로 RPC가 되는지 본다. 설치 프로그램(`install.sh`)으로 testnet4를 골랐다면 노드는 이미 사용자 서비스 `watchdog-bitcoind-testnet4`로 돌고 있으니 첫 줄은 건너뛴다.

```text
bitcoind -testnet4 -datadir=$HOME/watchdog-testnet4 -daemon
CLI4="bitcoin-cli -testnet4 -datadir=$HOME/watchdog-testnet4"
$CLI4 -rpcwait getconnectioncount
$CLI4 getblockchaininfo | jq '{chain, blocks, headers, verificationprogress, initialblockdownload}'
$CLI4 getindexinfo | jq '."basic block filter index"'
tail -n 1 ~/.config/watchdog-wallet/rpc-testnet4.txt | $CLI4 -rpcuser=watchdog -stdinrpcpass getblockcount
```

`chain`이 `testnet4`이고, `initialblockdownload`가 `false`, 블록 필터 인덱스의 `synced`가 `true`가 될 때까지 기다린다. 초기 동기화에는 디스크와 시간이 든다.

## 2. 배포 빌드 만들기

배포 빌드를 만든다. 이 파일을 4에서 서비스로 등록한다.

직접 만든 사람은 작업 저장소에서 빌드한다.

```text
cd ~/watchdog-dev/watchdog-wallet
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=0.1.0" -o bin/watchdog-wallet ./cmd/watchdog-wallet
bin/watchdog-wallet version
```

설치만 하는 사람은 `INSTALL.md` I05의 1, 2처럼 릴리스 태그를 `~/watchdog-install/watchdog-wallet`에 클론해 빌드하고, 4의 명령에서 실행 파일 경로를 `~/watchdog-install/watchdog-wallet/bin/watchdog-wallet`로 바꾼다. I05는 이미 클론한 저장소를 그대로 쓴다.

## 3. 설치 키트와 Tailscale 준비하기

testnet4 인스턴스는 HTTPS 주소로만 연다. `INSTALL.md`의 I00(설치 키트 받기), I01(패키지), I02(Tailscale)를 먼저 한다. I03 뒤의 메인넷 단계는 리허설을 마친 뒤에 한다.

## 4. testnet4 인스턴스를 서비스로 등록하기

sudo가 필요하다. 먼저 미리 보기로 할 일을 읽고, 그다음 실행해 다시 나오는 목록을 읽은 뒤 `yes`를 입력한다.

```text
~/watchdog-install/setup.sh plan wallet testnet4 ~/watchdog-dev/watchdog-wallet/bin/watchdog-wallet
sudo ~/watchdog-install/setup.sh wallet testnet4 ~/watchdog-dev/watchdog-wallet/bin/watchdog-wallet
```

끝나면 확인한다. 결과 줄이 `결과: 완료`로 시작하고, 서비스가 `active`, 앱 포트 줄이 `127.0.0.1:48780` 하나, 마지막 명령이 `200`이어야 한다.

```text
grep '^결과:' "$(ls -t ~/watchdog-install/logs/setup-wallet-*.log | head -n 1)"
systemctl is-active watchdog-wallet@testnet4
ss -ltnH 'sport = :48780'
tailscale serve status
TSNAME=$(tailscale status --json | jq -r '.Self.DNSName' | sed 's/\.$//')
curl -sS -o /dev/null -w '%{http_code}\n' "https://$TSNAME:8443/healthz"
```

## 5. 브라우저로 첫 비밀번호와 RPC 정보 넣기

1. 노트북 브라우저로 `https://<서버의 MagicDNS 이름>:8443`을 연다. 첫 실행 화면에서 앱 비밀번호(12자 이상)를 정한다. 메인넷 설치본에 쓸 비밀번호와 다르게 정한다.
2. 설정 화면의 RPC 접속 정보에 호스트 `127.0.0.1`, 포트 `48332`, 사용자 `watchdog`을 넣는다. RPC 비밀번호는 에이전트 밖의 SSH 창에서 `tail -n 1 ~/.config/watchdog-wallet/rpc-testnet4.txt`로 읽어 붙여 넣는다.
3. 노드 상태 화면에서 체인이 `testnet4`인지, 블록 높이와 코어 판이 보이는지 본다.

## 6. 하드월렛을 테스트넷 설정으로 준비하기

- 리허설용 니모닉을 따로 만든다. **리허설에 쓴 니모닉은 메인넷에 쓰지 않는다.**
- 기기의 네트워크 설정을 테스트넷으로 바꾼다. 네이티브 세그윗 계정의 0번 주소가 `tb1q…`로 시작하는지 본다. `bc1q…`면 아직 메인넷 설정이다.
- 무선 기능(와이파이, 블루투스, NFC)이 있으면 끈다.
- 하드월렛을 USB 케이블로 컴퓨터나 휴대전화에 연결해 서명하지 않는다. 와치독 월렛과 오가는 것은 xpub와 키 출처, 서명 전 PSBT, 서명본뿐이고 모두 QR이나 파일로 옮긴다.

## 7. 계정을 등록하고 입금 주소를 대조해 faucet에서 받기

1. 하드월렛에서 단일 서명, 네이티브 세그윗, 계정 0번(파생 경로 `84h/1h/0h`)의 확장 공개 키(`vpub…`)와 키 출처를 내보낸다. 메신저, 메일, 웹사이트, 에이전트 대화창으로 옮기지 않는다.
2. testnet4 인스턴스의 계정 등록 화면에서 주소 종류로 네이티브 세그윗을 고르고 확장 공개 키, 마스터 지문, 파생 경로를 넣는다.
3. 계정 요약 화면의 마스터 지문과 파생 경로가 하드월렛과 같은지 본다.
4. 입금 주소 0번을 열고, 하드월렛의 주소 보기로 같은 계정의 0번 주소(`m/84h/1h/0h/0/0`)를 띄운다. 두 화면의 주소를 처음부터 끝까지 네 글자씩 끊어 견준다. 하나라도 다르면 그 주소로 받지 않는다.
5. 대조한 주소를 testnet4 faucet(시험용 금액을 나눠 주는 웹사이트)에 넣어 받는다. faucet은 외부 서비스라 넣은 주소를 그 사이트가 알게 된다. 리허설용 주소만 넣는다.
6. 받은 거래는 외부 탐색기가 아니라 내 노드와 와치독 월렛에서 확인한다. 거래 목록에 처음에는 «미확인»으로 나오고 블록에 들어가면 확인 수로 바뀐다.

## 8. 서명해 내 둘째 계정으로 보내기

1. 같은 하드월렛의 계정 1번(파생 경로 `84h/1h/1h`)을 7의 1~4처럼 둘째 계정으로 등록하고, 그 계정의 입금 주소 0번을 하드월렛 화면과 대조한 뒤 종이에 옮겨 적는다.
2. 첫째 계정의 전송 화면에서 받는 주소 칸에 종이의 주소를, 금액 칸에 받은 금액의 일부를 넣어 초안을 만든다.
3. 서명 전 PSBT를 QR이나 파일로 하드월렛에 넘긴다.
4. 하드월렛 화면에서 받는 주소가 종이와 끝까지 같은지, 금액과 수수료가 초안과 같은지, 잔돈을 내 잔돈으로 표시하는지, 그 밖의 출력이 없는지 본다. 모두 같을 때만 서명한다. 하나라도 다르면 취소하고 멈춘다.
5. 서명본을 초안 화면의 카메라 단추로 읽거나 파일로 들여오고, 받는 주소와 금액을 한 번 더 견준 뒤 전파한다.
6. 블록에 들어간 뒤 두 계정의 거래 목록에 보낸 거래와 받은 거래가 확인 수와 함께 보이는지 본다.
7. 받는 주소를 일부러 바꾼 초안도 한 번 만들어, 하드월렛 화면에서 다른 곳을 찾아 서명을 취소해 본다.

## 리허설을 마치는 조건

아래가 모두 맞을 때만 메인넷으로 간다. 하나라도 맞지 않으면 메인넷으로 가지 않는다. 직접 만든 사람은 원인을 찾아 고친 뒤 `ROADMAP.md` S11의 전체 점검부터 다시 하고, 이 리허설을 다시 한다. 설치만 한 사람은 원인을 찾기 전에는 메인넷으로 가지 않는다.

- 첫째 계정의 거래 목록에 받은 입금과 보낸 거래가, 둘째 계정에 받은 거래가 확인 수와 함께 보인다.
- 잔액, UTXO, 거래의 금액이 보낸 금액, 받은 금액, 수수료와 맞는다.
- 입금 주소와 PSBT 출력을 하드월렛 화면에서 대조했고, 받는 주소를 바꾼 초안에서 서명을 취소해 봤다.
- 하드월렛이 잔돈 출력을 내 잔돈으로 표시했다.
- 리허설 내내 하드월렛을 케이블로 컴퓨터나 휴대전화에 연결하지 않았다.
- 니모닉이 손으로 적은 백업에만 있다. 사진첩, 파일, 메모 앱, 클라우드, 에이전트 대화 어디에도 없다.

## 리허설 뒤에 할 일

- 하드월렛을 초기화하고 메인넷용 니모닉을 새로 만든다. 리허설의 니모닉 백업은 폐기한다.
- testnet4 노드를 쓰지 않으면 `$CLI4 stop`으로 멈춘다. 다시 쓸 때는 1의 `bitcoind` 명령으로 띄운다.
- testnet4 인스턴스를 쓰지 않으면 `sudo systemctl disable --now watchdog-wallet@testnet4`로 끈다.
- 메인넷은 `INSTALL.md`의 I03부터 한다. I04의 `setup.sh core`는 `bitcoind` 프로세스가 돌고 있으면 멈추므로, 그 전에 testnet4 노드를 멈춘다.
- 메인넷에서도 처음에는 소액으로 입금과 전송을 한 번씩 확인한다.

## 막힐 때

| 보이는 것 | 까닭 | 할 일 |
|---|---|---|
| `getconnectioncount`가 오래 0 | 서버가 밖의 노드에 연결하지 못한다 | `~/watchdog-testnet4/testnet4/debug.log`의 끝에서 연결 오류를 찾는다 |
| `Could not connect to the server` | testnet4 노드가 꺼졌다(재부팅 뒤 등) | 사용자 서비스면 `systemctl --user start watchdog-bitcoind-testnet4`, 손으로 만든 노드면 1의 `bitcoind -testnet4 …` 명령으로 다시 띄운다 |
| `plan wallet testnet4`가 앱 포트 때문에 멈춘다 | 다른 프로그램이 48780을 쓴다 | `ss -ltnp 'sport = :48780'`로 무엇인지 본다 |
| 결과 줄의 «건너뛴 일»에 HTTPS 8443이 있다 | 8443에 다른 설정이 있거나 Tailscale에 로그인돼 있지 않다 | 기록의 `건너뛴다` 줄을 읽는다 |
| RPC 정보를 저장할 때 체인이 다르다는 문구 | 다른 네트워크 노드의 포트를 넣었다 | 포트가 48332인지 본다(메인넷은 8332) |
| RPC 정보를 저장할 때 인증 실패 | `rpcauth`와 다른 비밀번호를 넣었다 | 비밀번호 파일의 마지막 줄을 다시 읽어 넣는다 |
| 계정 등록이 «이 네트워크의 확장 공개 키가 아니다»로 거부된다 | 하드월렛이 메인넷 설정으로 `xpub`, `zpub`를 내보냈다 | 6의 테스트넷 설정을 다시 한다 |
| 0번 주소가 하드월렛과 다르다 | 주소 종류, 계정 번호, 파생 경로가 다르다 | 잘못 등록했으면 지우고 다시 등록한다. 모두 맞는데도 다르면 받지 않고 멈춘다 |
| 입금이 거래 목록에 나오지 않는다 | 블록 필터 인덱스가 아직이거나 첫 동기화 중이다 | 노드 상태의 인덱스와 그 계정의 동기화 결과를 본다 |
| 하드월렛이 잔돈을 남에게 가는 출력으로 보인다 | 등록한 마스터 지문이나 파생 경로가 기기와 다르다 | 서명하지 않는다. 7의 3으로 돌아가 키 출처를 견준다 |
