## 13장 와치독 월렛을 클론해 빌드하고 서비스로 띄우기

12장에서 코어를 설치하고 다시 로그인해 `INSTALL.md`의 «진행»에 I04가 `done`으로 적혀 있으면 이 장을 시작한다. 메인넷 초기 동기화는 끝나지 않아도 된다. 에이전트가 공개 저장소의 `main`을 클론해 실행 파일 하나로 빌드하고, 사람이 `setup.sh wallet`으로 그 실행 파일을 서비스로 등록해 HTTPS 주소에 연결한다.

#### 이 장에서 할 일

- 공개 저장소의 `main`을 `~/watchdog-install/watchdog-wallet`에 클론하고 배포 빌드로 `bin/watchdog-wallet`을 만든다(13.1절).
- 그 실행 파일을 `/opt/watchdog-wallet/bin`에 두고 서비스 `watchdog-wallet@mainnet`으로 켜서, 서버가 다시 켜져도 저절로 뜨게 한다. 앱은 `127.0.0.1:8780`에만 묶이고, `tailscale serve`가 tailnet 안의 HTTPS 443을 그 포트로 넘긴다(13.2절).
- 4부의 세 가지 확인 가운데 첫째, 와치독 월렛이 떴는지를 끝낸다(13.3절).

#### 요청문

`~/watchdog-install`에서 Claude Code를 새로 띄우고 보낸다.

```text
INSTALL.md의 I05를 진행해 줘.
```

> 🔧 검증 전 [13-01]: 깨끗한 리눅스에서 이 요청문 한 줄로 사전 조건 확인, 클론, 배포 빌드, `plan wallet` 출력까지 가고 멈추는지, 사람이 `setup.sh wallet`을 실행한 뒤 끝 확인을 모두 통과하는지 확인한다.

#### 사람이 할 일

1. 에이전트가 보인 클론한 커밋과 `version` 출력을 읽는다(13.1절).
2. 에이전트가 보인 `setup.sh plan wallet …`의 출력을 읽고, 다른 터미널 창에서 `sudo ~/watchdog-install/setup.sh wallet mainnet ~/watchdog-install/watchdog-wallet/bin/watchdog-wallet`을 실행한다. 다시 나온 목록을 읽고 `yes`를 입력하고, 끝나면 에이전트에게 «끝났어»라고 말한다(13.2절).
3. 에이전트의 끝 확인 보고를 읽고, 노트북 브라우저로 HTTPS 주소를 열어 첫 화면이 뜨는지 본다(13.3절).

#### 확인

- 에이전트: `setup-wallet-*.log`의 결과 줄, 서비스 상태, 최근 로그, `/healthz`의 200, 앱 포트가 `127.0.0.1:8780`에만 묶였는지, Tor 전용 포트가 `127.0.0.1:8781`에만 열렸는지, `tailscale serve status`의 443, 설치된 실행 파일의 `version`.
- 사람: 보고의 명령과 출력을 대조하고, 노트북 브라우저에서 `https://<MagicDNS 이름>/`이 첫 비밀번호 화면을 여는지 본다.

#### 걸리는 시간

클론과 `setup.sh wallet`의 실행 시간은 재지 않았다. 참조 구현을 만들 때 실습 기기에서 같은 배포 빌드는 다른 시험과 함께 돌면서 3분쯤 걸렸다.

자세한 화면과 출력은 가이드북 G13에 있다.
