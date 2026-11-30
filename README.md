# 와치독 월렛

와치독 월렛은 소스를 공개하고 있습니다. 와치독 월렛 소스만 가지고도 충분히 AI와 함께 나만의 와치온리 월렛을 만들 수 있습니다. 당초에는 전자책의 부록으로만 제공하려다 오픈소스 정신에 입각하여 공개합니다. 와치독 월렛에 대한 자세한 내용은 전자책 판매 사이트에 있으니 와치독 월렛이 마음에 드시면 전자책도 구입해 주시면 감사하겠습니다.

와치독 월렛(Watchdog Wallet)은 비트코인 코어의 RPC만으로 계정의 잔액, 주소, UTXO, 거래를 보여 주는 와치온리 지갑 PWA다. Go로 만들고 127.0.0.1에만 묶인다. 보내는 거래는 서명 전 PSBT로 만들어 내보내고, 하드월렛이 서명한 서명본을 들여와 검증한 뒤 전파한다. 니모닉과 개인 키는 다루지 않는다.

## 문서 지도

- `PRD.md`와 `prd/`: 무엇을 만드는지 정한다. `PRD.md`는 목차이고 영역 파일이 내용을 담는다.
- `ROADMAP.md`: 만드는 순서(단계 S00~S11)를 정한다.
- `INSTALL.md`: 설치와 운영을 다룬다.
- `AGENTS.md`: 코딩 에이전트의 작업 규칙이다. `CLAUDE.md`는 이 파일을 불러오기만 한다.
- `docs/`: PRD 밖의 이력을 둔다.

## 검증하는 법

빌드는 아래와 같다.

```text
# 개발 빌드
go build -o bin/watchdog-wallet ./cmd/watchdog-wallet

# 배포 빌드(단일 바이너리)
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=0.1.0" -o bin/watchdog-wallet ./cmd/watchdog-wallet

# 실행(regtest)
WATCHDOG_NETWORK=regtest ./bin/watchdog-wallet
```

단위 테스트와 정적 검사는 저장소 루트에서 돌린다.

```text
go vet ./...
go test ./...
```

수용 테스트는 새 인스턴스를 띄워 돌린다. 전체를 돌리거나 영역까지만 돌린다.

```text
acceptance/run-regtest.sh
acceptance/run-regtest.sh -upto <영역>
```

`acceptance/regtest.env`를 만드는 법과 실행 세부는 `prd/15-수용-테스트-실행.md`의 7.1.3절에 있다.
