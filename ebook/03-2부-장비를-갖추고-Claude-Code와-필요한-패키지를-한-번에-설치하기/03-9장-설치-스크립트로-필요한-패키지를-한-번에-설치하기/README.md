## 9장 설치 스크립트로 필요한 패키지를 한 번에 설치하기

8장에서 설치 키트를 받아 `~/watchdog-install`에 풀고, 그 폴더에서 Claude Code를 다시 띄웠다는 전제에서 시작한다. 이 장은 sudo가 필요한 일을 처음 한다. 에이전트가 설치 스크립트 `setup.sh`의 `base`가 할 일을 미리 보이고, 사람이 다른 터미널 창에서 sudo로 실행하고, 에이전트가 결과를 확인한다. 10장의 `tailscale`, 3부의 `core`, 4부의 `wallet`도 모두 같은 순서로 한다. 터미널이 처음이라면 이 장에서 그 순서를 천천히 익힌다.

#### 이 장에서 할 일

`setup.sh base` 한 번으로 배포판 패키지 업데이트, git, jq, curl, gnupg, python3, Tailscale 패키지, Go, 방화벽(ufw)을 갖춘다. 끝나면 서버에 이 도구들이 설치돼 있고, `~/watchdog-install/logs/`에 실행 기록이 남고, 진행 표에 I01이 `done`으로 적혀 있다.

걸리는 시간은 재지 않았다. 내려받을 업데이트의 양과 회선에 따라 다르다.

#### 요청문

```text
INSTALL.md의 I01을 진행해 줘.
```

#### 사람이 할 일

1. 에이전트가 보인 시스템 정보와 `setup.sh plan base`의 출력을 읽는다(9.1절).
2. 노트북에서 터미널 창을 하나 더 열어 서버에 접속하고, `sudo ~/watchdog-install/setup.sh base`를 실행한다. sudo 비밀번호를 입력하고, 다시 나오는 목록을 읽은 뒤 `yes`를 입력한다(9.2절).
3. 끝나면 Claude Code 창으로 돌아와 «끝났어»라고 말한다(9.2절).
4. 에이전트의 확인 결과를 읽고, Go가 잡히지 않는다고 하면 SSH를 다시 접속해 이어 간다(9.3절).

#### 확인

- 가장 새 `setup-base-*.log`의 `결과:` 줄이 `결과: 완료 (…)`다.
- `go version`, `git --version`, `jq --version`, `curl --version`, `gpg --version`, `python3 --version`, `tailscale version`이 판 번호를 출력하고 `tailscaled`가 `active`다.
- 방화벽 기록에 `Status: active`와 SSH 포트, `tailscale0`을 허용하는 줄이 있다.

> 🔧 검증 전 [09-01]: `setup.sh`는 아직 어느 장비에서도 실행해 보지 않았다. 깨끗한 우분투 24.04와 데비안 12에서 I01을 처음부터 끝까지 실행해 세 확인이 위 판정대로 나오는지 본다.

`setup.sh base`의 출력 전문과 실패할 때의 대처는 가이드북 G09에 있다.
