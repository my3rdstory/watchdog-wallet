# 와치독 월렛

비트코인 코어 노드에 붙어 확장 공개 키로 잔액을 지켜보는 읽기 전용 월렛이다. 무엇을 만드는지는 `spec/규격.md`가 정한다.

- 127.0.0.1에만 묶인다. 화면은 규격 6.9.1절의 SSH 포트 포워딩으로 본다.
- `WATCHDOG_NETWORK`(`regtest`, `testnet4`, `mainnet`)가 필수다.
- 데이터 폴더 기본 위치는 `$HOME/.local/share/watchdog-wallet/<네트워크>`이고 `WATCHDOG_DATA_DIR`로 바꾼다. 저장소 밖에 둔다.

## 빌드

```text
# 개발 빌드
go build -o bin/watchdog-wallet ./cmd/watchdog-wallet

# 배포 빌드(단일 바이너리)
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=0.1.0" -o bin/watchdog-wallet ./cmd/watchdog-wallet
```

## 실행(regtest)

```text
WATCHDOG_NETWORK=regtest ./bin/watchdog-wallet
```

## 단위 테스트와 정적 검사

```text
go vet ./...
go test ./...
```

## 수용 테스트

새 인스턴스를 띄워 17장부터 <장>까지 돌린다.

```text
acceptance/run-regtest.sh -upto <장>
```
