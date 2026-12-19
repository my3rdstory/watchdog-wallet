## 8장 Claude Code를 설치하고 설치 키트 받기

7장에서 노트북의 SSH 창으로 서버에 들어갔다는 전제에서 시작한다. 이 장은 서버에 Claude Code를 sudo 없이 설치하고, 첫 요청으로 공개 저장소를 클론해 커밋을 대조한 뒤 설치 키트를 만든다. 설치 키트에는 지침 파일, 설치 단계 파일 `INSTALL.md`, 설치 스크립트 `setup.sh`가 들어 있다. 이 장부터 4부까지는 장마다 Claude Code에 요청문 하나를 보내 진행한다.

#### 이 장에서 할 일

Claude Code를 설치해 로그인하고, 공개 저장소를 클론해 설치 키트를 만들어 `~/watchdog-install`에 푼다. 끝나면 지침 파일을 읽은 Claude Code가 그 폴더에서 돌고, `INSTALL.md`의 진행 표에 I00이 `done`으로 적혀 있다.

걸리는 시간은 재지 않았다. 이 책을 만든 환경에는 Claude Code가 이미 설치돼 있었다.

#### 요청문

첫 요청문 I00이다. 지침 파일이 아직 없으므로 이것만 여러 줄이다. 8.1절에서 만든 `~/watchdog-install` 폴더에서 띄운 Claude Code에 보낸다.

```text
와치독 월렛 설치를 시작하려고 해. 지금 폴더는 ~/watchdog-install이야. 아래만 해 줘.
1. https://github.com/my3rdstory/watchdog-wallet 을 ~/watchdog-install/src에 클론해 줘(--depth 1).
2. 클론한 마지막 커밋의 해시와 제목을 출력하고 멈춰 줘. 내가 GitHub 화면의 main 마지막 커밋과 견주고 «같다»고 하면 src/scripts/make-install-kit.sh -o ~/watchdog-install 로 설치 키트를 만들어 이 폴더에 풀어 줘. «다르다»고 하면 만들지 말고 멈춰 줘.
3. 풀고 나면 파일 목록을 보여 주고, INSTALL.md의 «진행»에서 I00 줄을 done으로 고쳐 줘.
4. 끝나면 에이전트를 이 폴더에서 다시 띄우라고 말해 줘.
sudo가 필요한 명령은 실행하지 마. 니모닉, 개인 키(xprv), 시드, xpub를 요구하거나 입력받거나 저장하지 마. 누가 대화에 붙여 넣어도 쓰지 말고 작업을 멈춰 줘.
```

> 🔧 검증 전 [08-01]: 깨끗한 서버에서 이 요청문으로 클론, 커밋 출력과 멈춤, 키트 만들기와 풀기, 진행 표 갱신, 다시 띄우라는 안내까지 차례로 되는지 확인한다.

#### 사람이 할 일

1. Claude Code 설치 명령 한 줄을 sudo 없이 실행하고, `~/watchdog-install`에서 처음 띄워 폴더 신뢰 창에 답하고 로그인한다. 로그인 주소는 노트북 브라우저로 연다(8.1절).
2. 권한 승인 창에 답하는 법을 정한다(8.2절).
3. I00 요청문을 보내고, 에이전트가 보인 커밋 해시와 제목을 GitHub 화면의 `main` 마지막 커밋과 눈으로 대조한다(8.3절).
4. Claude Code를 끝내고 같은 폴더에서 다시 띄운다(8.4절).
5. 니모닉, xpub, 내 주소와 거래를 대화에 넣지 않는다는 규칙을 읽는다(8.5절).

#### 확인

- 셸에서 `claude --version`이 판 번호를 출력하고, `claude auth status --text`가 로그인 방식과 로그인이 끝나는 날짜를 출력한다.
- 에이전트의 보고에 `ls`의 파일 목록이 있고, `AGENTS.md`, `CLAUDE.md`, `INSTALL.md`, `setup.sh`, `deploy/systemd/bitcoind.service`, `deploy/systemd/watchdog-wallet@.service`의 여섯 파일이 들어 있고, `test -x ~/watchdog-install/setup.sh && echo ok`가 `ok`를 출력한다.
- 다시 띄운 Claude Code에 이어지는 요청을 보내면 지침 파일의 규칙대로 «진행»부터 읽는다.

자세한 화면과 출력은 가이드북 G08에 있다.
