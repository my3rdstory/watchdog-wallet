# 와치독 월렛

| 항목 | 내용 |
|---|---|
| 소스 | 공개. 이 저장소만으로 AI와 함께 나만의 와치온리 월렛을 만들 수 있다 |
| 가격 | 무료. 와치독 월렛과 전자책 모두 |
| 전자책 | 원고는 `ebook/`(초안). 목차는 `ebook/목차.md` |
| 라이선스 | MIT. 와치독 월렛과 전자책 모두. 전문은 `LICENSE` |
| 기부 | 비트코인 라이트닝 주소 `nextmoney@oksu.su` |
| 공개한&nbsp;까닭 | 전자책의 부록으로만 제공하려다 오픈소스 정신에 따라 공개 |
| 쓰는&nbsp;순서 | testnet4에서 만들거나 설치하고 리허설 → 메인넷 |
| 책임 | 메인넷에서 생긴 손실의 책임은 쓰는 사람에게 있다. 아래 «쓰는 순서와 주의 사항» |
| 자주&nbsp;묻는&nbsp;질문 | `docs/FAQ.md` |
| 시작하는&nbsp;곳 | 터미널에서 `curl -fsSL https://raw.githubusercontent.com/my3rdstory/watchdog-wallet/main/start.sh \| bash`. 시작 화면에서 환경 검사, 바로 설치, LLM을 활용한 개발을 고른다(아래 «시작 화면») |

와치독 월렛(Watchdog Wallet)은 비트코인 코어의 RPC만으로 계정의 잔액, 주소, UTXO, 거래를 보여 주는 와치온리 지갑 PWA다. Go로 만들고 127.0.0.1에만 묶인다. 보내는 거래는 서명 전 PSBT로 만들어 내보내고, 하드월렛이 서명한 서명본을 들여와 검증한 뒤 전파한다. 니모닉과 개인 키는 다루지 않는다.

## 쓰는 순서와 주의 사항

### 순서

1. **직접 만들 때는 testnet4에서 만들고 점검한다.** 아래 «에이전트와 처음부터 만들기»대로 testnet4 노드에서 단계마다 확인하며 만들고, 전체 점검(S11)을 통과시키고, 사람이 검수한다. 완성된 소스를 설치만 할 때는 이 일이 없다.
2. **testnet4에서 리허설한다.** 공개 시험망이다. testnet4 faucet에서 값이 없는 시험용 금액을 받아, Sparrow 시험 지갑(메인넷에서 쓸 하드월렛이 testnet4를 지원하면 그 하드월렛도)으로 계정 등록, 입금 주소 대조, 서명, 전파를 끝까지 해 본다. 순서는 `docs/testnet4-리허설.md`에 있다.
3. **testnet4에서 문제가 없을 때만 메인넷으로 간다.** 설치 순서는 `INSTALL.md`에 있다. 처음에는 소액으로 입금과 전송을 한 번씩 확인한다.

### 주의 사항

- testnet4 리허설에서 하나라도 맞지 않으면 메인넷으로 가지 않는다. 원인을 찾아 고친 뒤 testnet4 리허설을 처음부터 다시 한다. 직접 만든 빌드라면 전체 점검(S11)부터 다시 한다.
- 메인넷에서는 실제 비트코인이 움직인다. 코드나 설정의 오류, 주소와 금액의 실수, 백업을 잃는 일로 생긴 손실은 되돌릴 수 없다.
- **와치독 월렛은 있는 그대로 제공한다. 메인넷으로 가는 것은 쓰는 사람이 정하는 일이고, 그 과정과 그 뒤에 오류나 실수로 생긴 손실과 문제의 책임은 쓰는 사람에게 있다. 와치독 월렛의 저작자는 책임지지 않는다.** `LICENSE`(MIT)의 무보증 조항과 같은 뜻이다.
- 에이전트가 만든 코드는 전체 점검을 통과했더라도 내 xpub를 넣기 전에 사람이 직접 검수한다.
- 입금 주소와 서명할 거래의 출력은 매번 하드월렛 화면에서 대조한다. 익숙해져도 건너뛰지 않는다.
- 니모닉과 개인 키는 컴퓨터, 휴대전화, 와치독 월렛, 에이전트 대화 어디에도 넣지 않는다. 리허설에 쓴 니모닉은 메인넷에 쓰지 않는다.

## 시작 화면

터미널에 아래 한 줄을 넣거나, 코딩 에이전트에게 «이 명령을 실행해 줘»라고 주면 와치독 월렛 시작 화면이 뜬다.

```bash
curl -fsSL https://raw.githubusercontent.com/my3rdstory/watchdog-wallet/main/start.sh | bash
```

시작 화면은 글자 그림 로고, 와치독 월렛 소개, 메뉴 네 개를 보인다.

| 메뉴 | 하는 일 |
|---|---|
| 1.&nbsp;설치&nbsp;환경&nbsp;검사 | 읽기만 한다. 운영체제, CPU와 메모리, 디스크, 패키지, Go, 비트코인 코어, 노드와 포트, Tailscale을 보고 설치할 수 있는지 판정한다 |
| 2.&nbsp;바로&nbsp;와치독&nbsp;월렛&nbsp;설치 | 완성된 소스를 빌드해 서비스로 등록한다. 아래 «설치 프로그램으로 설치하기»의 1) 방법이다 |
| 3.&nbsp;LLM을&nbsp;활용한&nbsp;개발 | 코딩 에이전트가 testnet4에서 처음부터 만들고 단계마다 점검해 판정한 빌드를 설치한다. 아래 «에이전트와 처음부터 만들기»를 설치 프로그램이 띄운다 |
| 4.&nbsp;종료 | 아무것도 바꾸지 않고 끝낸다 |

- 1~3번을 고르면 저장소가 없을 때 `~/watchdog-wallet`에 클론한다(`WD_HOME`으로 바꿀 수 있다). 이미 있으면 그 저장소를 그대로 쓴다.
- 메뉴 번호를 바로 줄 수도 있다: `curl -fsSL …/start.sh | bash -s -- 1`. 클론한 폴더에서는 `./start.sh`, `./start.sh 1`.
- 코딩 에이전트처럼 터미널이 없는 곳에서 실행하면 화면만 보이고 다음에 할 일을 알린다. 읽기만 하는 1번은 실행할 수 있고, sudo와 선택이 필요한 2번과 3번은 사람이 터미널에서 실행한다.
- 받아서 내용을 먼저 읽고 싶으면 `curl -fsSLO …/start.sh`로 받아 읽은 뒤 `bash start.sh`로 실행한다.

## 설치 프로그램으로 설치하기

시작 화면의 2번, 3번은 이 설치 프로그램을 부른다. 저장소를 클론한 폴더에서 `./install.sh`를 직접 실행해도 되고, 그러면 환경 검사 → 설치 방법 선택 → 네트워크 선택 → 할 일 확인 → 자동 구성과 설치 순서로 진행한다.

```bash
git clone https://github.com/my3rdstory/watchdog-wallet.git
cd watchdog-wallet
./install.sh --check     # 설치 환경 검사만 한다(시작 화면 1번과 같다)
./install.sh --dry-run   # 미리 보기. 시스템을 바꾸지 않는다
./install.sh
```

- 설치 방법은 둘이다. 완성된 와치독 월렛을 소스에서 빌드해 설치하거나, 아래 «에이전트와 처음부터 만들기»를 설치 프로그램이 띄우고 전체 점검을 통과한 빌드를 설치한다.
- 네트워크는 testnet4와 메인넷 가운데 하나다. 노드가 이미 돌면 연결하고, 없으면 설치한 뒤 동기화를 기다린다.
- 시스템을 바꾸는 일은 `scripts/setup.sh`가 sudo로 하며 단계마다 `yes`를 받는다. 니모닉, 개인 키, xpub는 묻지 않는다.
- 화면 순서, 포트, 노드 조건, 멈췄을 때 이어 가는 법은 `docs/설치-프로그램.md`에 있다.

## 에이전트와 처음부터 만들기

코딩 에이전트에게 이 저장소 주소를 주면, 에이전트가 와치독 월렛을 testnet4에서 처음부터 만든다. 단계마다 단위 테스트와 testnet4 개발 인스턴스의 손 대조로 확인하고, 마지막에 새 데이터 폴더로 처음부터 끝까지 전체 점검을 한다. 순서는 «준비할 것», «실행할 것», «테스트할 것»이다. 메인넷 전체 장부와 sudo는 쓰지 않는다. 와치독 월렛은 와치온리라 서명 기능이 없다. 서명은 사람이 노트북의 Sparrow 시험 지갑으로 한다. 사람은 필요한 프로그램을 미리 설치하고, testnet4 초기 동기화를 기다리고, Sparrow 시험 지갑을 만들어 faucet에서 시험 금액을 받고, 초안을 Sparrow로 서명하고, 에이전트가 멈춘 곳에서 정하고, 마지막에 검수한다.

준비를 마친 뒤 에이전트에게 보내는 요청문은 아래 한 줄이다.

```text
https://github.com/my3rdstory/watchdog-wallet 의 README.md를 읽고 «에이전트와 처음부터 만들기»의 순서대로 와치독 월렛을 만들고 테스트해 줘.
```

`scripts/auto.sh`로 S00부터 S11까지 사람 없이 이어서 돌리는 일은 아직 검증 전이다. testnet4로 바꾼 단계 정의(`ROADMAP.md`)도 아직 처음부터 끝까지 돌려 보지 않았다.

### 1. 준비할 것

사람이 한 번 한다.

| 준비물 | 조건 |
|---|---|
| 리눅스 | apt와 systemd를 쓰는 배포판. 참조 구현은 우분투 24.04 LTS(arm64)에서 만들었다 |
| git,&nbsp;curl,&nbsp;tar,&nbsp;jq | `jq`는 1.x |
| Go | 1.26 이상 |
| 비트코인&nbsp;코어 | v29 이상. `bitcoind`와 `bitcoin-cli`가 PATH에 있어야 한다. 만들기는 testnet4 노드(`~/watchdog-testnet4`)를 쓰므로 메인넷 동기화와 서비스 등록은 필요 없다 |
| testnet4&nbsp;노드 | `docs/testnet4-리허설.md`의 «1. testnet4 노드 띄우기»로 만든다. 없으면 S00이 만든다. 초기 동기화에 몇 시간 걸린다 |
| Sparrow | 노트북에 설치한 Sparrow Wallet. testnet4로 띄워 시험 전용 지갑을 하나 만들고 서명에 쓴다. 새 니모닉으로 만들고 메인넷과 하드월렛에 쓰지 않는다 |
| 시험&nbsp;금액 | testnet4 faucet에서 Sparrow 시험 지갑의 입금 주소로 0.001 tBTC 이상 |
| 코딩&nbsp;에이전트 | 요청문 하나를 받아 혼자 끝까지 실행하고 끝나는 방식을 지원해야 한다. 기본값은 Claude Code이고 로그인까지 해 둔다 |
| git&nbsp;사용자 | `git config --global user.name`과 `user.email`을 정해 둔다 |
| 빈&nbsp;포트 | 18781, 18791. 앱은 앱 포트 + 1(18782, 18792)에 Tor 전용 포트도 연다. 쓰이고 있으면 경고만 남기고 Tor 접속만 쓸 수 없다 |

- Go는 go.dev/dl에서, 비트코인 코어는 bitcoincore.org에서 받는다. 코어 배포본의 서명과 해시를 검증하는 순서는 `INSTALL.md`의 I03에 있다.
- 무인 실행은 승인 창 없이 셸 명령을 실행한다. `scripts/auto-settings.json`이 sudo, 푸시, SSH, 메인넷 데이터 폴더와 설치본 폴더를 막지만, 금지 목록이 모든 경우를 막지는 못한다. 메인넷 지갑을 돌리는 서버와 계정이 아닌 곳(개발용 기기, 가상 머신, 따로 만든 계정)에서 돌리기를 권한다.

### 2. 실행할 것

에이전트가 한다. 사람이 터미널에서 직접 실행해도 같다.

1. 공개 저장소를 클론해 스타터 키트를 만들고 푼다. 릴리스 파일은 두지 않는다. 스타터 키트는 클론한 커밋에서 구현 코드를 빼고 문서와 화면에 쓰는 고정 파일만 담는다. 클론한 커밋(`git log -1`)이 GitHub 화면의 `main` 마지막 커밋과 다르면 만들지 않고 멈춘다.

```text
mkdir -p ~/watchdog-dev && cd ~/watchdog-dev
git clone --depth 1 https://github.com/my3rdstory/watchdog-wallet.git src
git -C src log -1 --format='%H %cs %s'
src/scripts/make-starter-kit.sh -o ~/watchdog-dev
tar -xzf watchdog-wallet-starter-v1.0.0.tar.gz
rm -rf src       # 구현 코드가 든 클론은 만드는 동안 두지 않는다
cd watchdog-wallet
```

2. 준비를 확인한다. `부족` 줄이 하나라도 있으면 멈추고 사람에게 알린다.

```text
scripts/auto.sh check
```

3. 만들기를 띄운다. S00(testnet4 노드와 Sparrow 시험 지갑)부터 S10까지, 단계마다 새 에이전트 세션이 하나씩 맡는다. 떼어 놓고 돌기 때문에 창을 닫아도 계속된다. 몇 시간 걸릴 수 있다.

```text
scripts/auto.sh build --detach
scripts/auto.sh status
```

`status`에서 S00~S10이 모두 `done`이면 끝난 것이다.

### 3. 테스트할 것

S11을 띄운다. 에이전트가 단위 테스트 전체와 저장소 검사를 돌리고, 새 데이터 폴더로 띄운 점검 인스턴스에서 계정 등록, 첫 동기화, 잔액 대조, 전송까지 처음부터 끝까지 해 본다. 실패가 있으면 고쳐서 세 번까지 다시 한다. 첫 동기화와 확정을 기다려 한 시간 넘게 걸릴 수 있다.

```text
scripts/auto.sh test --detach
scripts/auto.sh status
```

판정은 `~/watchdog-dev/check-runs/last.txt`의 끝 줄로 한다. 마지막 줄이 `점검: 통과`여야 한다.

그다음은 사람이 검수한다. 에이전트가 만든 코드를 내 xpub와 함께 쓰기 전에 직접 본다.

- 니모닉과 개인 키를 받는 입력, 서명 기능이 없는지 본다.
- 와치독 월렛이 스스로 외부 서비스에 연결하는 코드가 없는지 본다(`prd/01` 3.8절의 저장소 검사 6).
- 화면을 직접 본다. 노트북에서 `ssh -L 18791:127.0.0.1:18791 <계정>@<서버 주소>`로 접속한 채 브라우저로 `http://127.0.0.1:18791`을 연다. 개발 인스턴스를 띄우는 명령과 로그인 값은 `ROADMAP.md`의 «개발 인스턴스»에 있다.

### 멈췄을 때

에이전트는 사람의 일이나 결정이 필요하면 그 단계를 `blocked`로 적고 멈춘다. `scripts/auto.sh status`가 멈춘 까닭을 보인다. 일을 마쳤거나 정했으면 한 문장으로 말하고 이어 간다.

```text
scripts/auto.sh build --resume "git 사용자 이름과 메일을 정했어."
scripts/auto.sh build --resume "남은 지적 1번은 PRD대로 고치고, 2번은 이 단계의 범위가 아니니 그대로 둬."
```

- 같은 단계를 두 번 맡겼는데 끝나지도 멈추지도 않으면 스크립트가 멈춘다. `~/watchdog-dev/auto-logs/`의 기록을 읽고 다시 실행하거나, 작업 저장소에서 에이전트를 직접 띄워 `ROADMAP.md`의 «이 파일을 쓰는 법»대로 단계마다 요청문을 보낸다.
- 다른 에이전트를 쓰려면 `WATCHDOG_AGENT_CMD`에 요청문을 표준 입력으로 받는 명령을 정한다. 쓰는 법은 `scripts/auto.sh --help`가 보인다.
- 멈췄을 때 넣는 말의 예는 `docs/요청문.md`의 «멈췄을 때 결정을 넣는 꼴»에 있다.

### 주소만 받은 에이전트가 지킬 것

- 위 «실행할 것»과 «테스트할 것»의 명령만 그 순서대로 실행한다. 준비물이 부족하면 설치하지 말고 멈춰서 부족한 것을 알린다. sudo를 실행하지 않는다.
- `build`와 `test`는 떼어 놓고 돈다. 끝나기를 붙잡고 기다리지 않아도 된다. 사람에게 지금 상태와 `scripts/auto.sh status`로 확인하는 법을 알린다.
- 만드는 동안 이 저장소 `main`의 구현 코드를 받아 오지 않는다. 내 코드와 견주는 일은 테스트가 끝난 뒤 사람이 한다.
- 니모닉, 개인 키, xpub, 주소, 비밀번호를 요구하지 않는다. 만들기는 사람이 Sparrow로 만든 testnet4 시험 지갑의 공개 값(`~/watchdog-dev/sparrow-test.txt`)만 쓴다. 서명은 사람이 Sparrow로 한다.

### 테스트를 마친 뒤

다음은 testnet4 리허설(`docs/testnet4-리허설.md`)이고, 리허설에서 문제가 없을 때 메인넷 설치(`INSTALL.md`의 I00~I07)로 간다. 두 일 모두 sudo, Tailscale 로그인, 휴대전화, 하드월렛이 필요해 단계마다 사람이 함께 한다. 먼저 위의 «쓰는 순서와 주의 사항»을 읽는다.

## 문서 지도

- `PRD.md`와 `prd/`: 무엇을 만드는지 정한다. `PRD.md`는 목차이고 영역 파일이 내용을 담는다.
- `ROADMAP.md`: 만드는 순서(단계 S00~S11)를 정한다.
- `scripts/auto.sh`: 준비 확인, 만들기, 테스트를 차례로 돌린다. 무인 실행의 허용과 금지 목록은 `scripts/auto-settings.json`이다.
- `docs/FAQ.md`: 와치독 월렛이 무엇이고, 왜 어떻게 만들었고, 무엇을 하고, 어디서 얻고, 얼마이고, 위험하지 않은지 묻고 답한다.
- `install.sh`와 `scripts/installer/`: 대화형 설치 프로그램이다. 설명은 `docs/설치-프로그램.md`다.
- `INSTALL.md`: 설치와 운영을 단계별로 손으로 하는 순서다.
- `AGENTS.md`: 코딩 에이전트의 작업 규칙이다. `CLAUDE.md`는 이 파일을 불러오기만 한다.
- `ebook/`: 전자책 『AI 에이전트로 나만의 비트코인 와치온리 지갑 만들기』의 원고다. 목차 항목 하나가 md 파일 하나이고, 원고를 고치는 에이전트의 규칙은 `ebook/AGENTS.md`다.
- `docs/`: PRD 밖의 이력을 둔다. `docs/요청문.md`는 에이전트에게 보내는 요청문 모음이고, `docs/testnet4-리허설.md`는 메인넷 전에 하는 testnet4 리허설의 순서다.

## 검증하는 법

빌드는 아래와 같다.

```text
# 개발 빌드
go build -o bin/watchdog-wallet ./cmd/watchdog-wallet

# 배포 빌드(단일 바이너리)
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=0.1.0" -o bin/watchdog-wallet ./cmd/watchdog-wallet

# 실행(testnet4)
WATCHDOG_NETWORK=testnet4 ./bin/watchdog-wallet
```

단위 테스트와 정적 검사는 저장소 루트에서 돌린다.

```text
go vet ./...
go test ./...
```

코어와 주고받는 동작은 testnet4 개발 인스턴스에서 코어의 조회 결과(`scantxoutset`, `getblock`)와 손으로 대조하고, 서명은 Sparrow 시험 지갑으로 한다. 대조하는 법과 S11 전체 점검의 순서는 `prd/15-testnet4-개발과-전체-점검.md`에 있다.

## 라이선스

와치독 월렛과 전자책 원고(`ebook/`)는 MIT 라이선스로 공개한다. 전문은 `LICENSE`에 있다. 쓰고, 고치고, 다시 나눠 주어도 되고, 그때 저작권 고지와 라이선스 글을 함께 둔다. 보증은 없다.

`web/static/vendor/`의 HTMX, Pico CSS, QR 읽기 묶음과 Go 모듈은 각자의 라이선스를 따른다. 판과 받은 곳은 `web/static/vendor/VERSIONS.txt`에 있고, QR 읽기 묶음의 라이선스 고지는 그 파일 맨 앞 주석에 있다.

## 기부

와치독 월렛과 전자책은 무료입니다. 기부는 비트코인 라이트닝으로 받습니다. 라이트닝 주소를 지원하는 지갑에서 아래 주소로 보내거나 QR을 읽으시면 됩니다. QR에는 같은 주소가 들어 있습니다.

```text
nextmoney@oksu.su
```

<img src="docs/donate-lightning-qr.png" alt="라이트닝 주소 nextmoney@oksu.su 의 QR" width="240">
