> 담는 절: 6.9(6.9.1~6.9.4), 6.11

### 6.9 접속

#### 6.9.1 127.0.0.1에만 묶기

- 와치독 월렛은 `127.0.0.1:<포트>`에만 묶인다(3.5절). 같은 서버의 다른 네트워크 주소(LAN IP, Tailscale IP)로 앱 포트에 연결하면 연결이 거부된다.
- 앱은 Tor 전용 포트(`<앱 포트 + 1>`, 6.9.3절)도 `127.0.0.1`에만 묶는다.
- 서버에서 `ss -ltn`의 앱 포트 줄이 `127.0.0.1:<포트>` 하나뿐이고, Tor 전용 포트 줄도 `127.0.0.1:<포트 + 1>` 하나뿐이다. LAN의 다른 기기에서 서버의 LAN 주소와 Tailscale 주소로 앱 포트에 연결하면 실패한다(서버 안에서는 `ss -ltnH 'sport = :<포트>'`로 본다).
- 방화벽 도구를 고르고 설정하는 일(들어오는 연결을 막고 SSH를 여는 순서 등)은 PRD 밖이다. 와치독 월렛은 방화벽 설정을 바꾸지 않고, 방화벽에 기대지 않고도 위 두 요구를 지킨다.
- testnet4 개발 인스턴스는 `tailscale serve`에 걸지 않고 SSH 포트 포워딩으로만 연다. 개발 인스턴스는 앱 포트 18791(`WATCHDOG_PORT=18791`), 데이터 폴더 `~/watchdog-dev/data`(`WATCHDOG_DATA_DIR`)로 띄우고, 노트북에서 `ssh -L 18791:127.0.0.1:18791 <사용자>@<서버>`로 포트를 포워딩한 채 노트북 브라우저로 `http://127.0.0.1:18791`을 연다. 서비스로 등록하지 않는다. 개발 인스턴스의 Tor 전용 포트는 18792다(6.9.3절. 히든 서비스에 연결하지 않는다). 18781과 18782는 S11 점검 인스턴스의 포트라(7.4절) 개발 인스턴스는 쓰지 않는다. 서버 쪽에서는 sshd가 127.0.0.1로 연결하므로 이 절의 묶기와 어긋나지 않고, LAN에는 SSH만 지나가므로 2.2절의 «LAN의 HTTP 접속»도 아니다. 브라우저가 보내는 `Host`는 `127.0.0.1:18791`이라 6.9.4절의 허용 목록에 들고, POST의 `Origin`과 `Sec-Fetch-Site`도 같은 출처라 6.2.5절의 보호를 통과한다.
- 이 방법에서 `Secure` 쿠키를 `http://127.0.0.1`로 받을지는 브라우저가 정한다. 크로미움 계열은 저장하고 돌려보낸다(1차 문서를 쓰며 헤드리스 크롬 147로 시험했다). 다른 브라우저는 시험하지 않았다. 그래서 이렇게 볼 인스턴스는 브라우저에 기대지 않도록 `WATCHDOG_COOKIE_SECURE=0`(3.6절, testnet4에서만 받는다)을 더해 띄운다. 이 값은 띄우는 명령 앞에만 붙이고 `export`하지 않는다(3.6절). S11의 점검 인스턴스에는 이 값을 주지 않는다(7.4절이 `Secure` 쿠키를 확인한다).

#### 6.9.2 tailscale serve 뒤의 HTTPS

- 와치독 월렛 밖에서 Tailscale이 HTTPS를 맡는다. 와치독 월렛은 `tsnet`을 쓰지 않는다.
- 네트워크마다 연결하는 HTTPS 포트:

| 인스턴스 | 앱 포트 | HTTPS 포트 |
|---|---|---|
| testnet4 | 48780 | 8443 |
| 메인넷 | 8780 | 443 |

```text
# 메인넷 인스턴스를 tailnet의 HTTPS 443에 연결한다
tailscale serve --bg --https=443 http://127.0.0.1:8780
# testnet4 인스턴스는 다른 HTTPS 포트에 연결한다
tailscale serve --bg --https=8443 http://127.0.0.1:48780
```

- 위 명령 꼴은 Tailscale 문서의 `--https=<포트>`, `--bg`, 대상 주소 꼴이다. 이 꼴 그대로는 실행해 보지 않았다. 실습 기기에서는 `tailscale serve --bg <앱 포트>`로 걸었고 `[확인됨]`(실습 기기, Tailscale 1.104.5), 443에 `http://127.0.0.1:<앱 포트>`가 연결됐다.
- 메인넷 인스턴스는 포트 번호 없는 주소(443)로 연다. 휴대전화의 홈 화면 설치(6.11.1절)와 카메라 QR 스캔을 이 주소에서 쓴다. 443 밖의 HTTPS 포트에서 PWA 설치가 되는지는 아직 확인하지 않았다 (확인 필요: `prd/90`의 확인 10번).
- 세션 쿠키 이름이 네트워크마다 달라(6.2.3절) 인스턴스마다 따로 로그인한다.
- tailnet 관리 화면에서 MagicDNS와 HTTPS 인증서를 켜야 한다. Funnel(공개 인터넷 노출)은 쓰지 않는다 (확인 필요: 443 밖의 HTTPS 포트로 두 번째 인스턴스를 연결하는 명령. `prd/90`의 확인 10번).
- `tailscale serve`와 `tailscale serve status`는 sudo 없이 실행됐다 `[확인됨]`(실습 기기. 그 기기는 Tailscale의 operator가 작업 계정이다. operator 설정이 없을 때는 확인하지 않았다). sudo가 필요하면 그 명령은 사람이 실행하고, 에이전트는 명령 글자를 보이고 멈춘다.
- `tailscale serve status`의 출력 꼴 `[확인됨]`(실습 기기):

```text
https://<이름> (tailnet only)
|-- / proxy http://127.0.0.1:<앱 포트>
```

- Tailscale 문서는 `--bg`로 건 설정이 재부팅 뒤에도 이어진다고 적는다. 실습 기기에서 재부팅 뒤 남는지는 확인하지 않았다 (확인 필요: `prd/90`의 확인 19번).
- 프록시 뒤에서 와치독 월렛이 따로 할 일은 없다. 쿠키는 늘 `Secure`로 내보내고(6.2.3절), CSRF는 브라우저의 `Sec-Fetch-Site`와 `Origin`으로 판정한다(6.2.5절). `X-Forwarded-*` 헤더는 읽지 않는다.
- 설정 화면의 접속 안내에 그 인스턴스의 네트워크에 맞는 HTTPS 포트로 만든 `tailscale serve --bg --https=<HTTPS 포트> http://127.0.0.1:<앱 포트>`를 앱 포트로 바꿔 보인다.

#### 6.9.3 Tor 히든 서비스

- 시스템의 Tor를 쓴다. 와치독 월렛은 Tor 프로세스를 띄우거나 torrc를 고치지 않는다. 사람이 sudo로 아래 두 줄을 torrc(또는 `torrc.d`)에 넣는다. 설치본에서는 `setup.sh tor <네트워크>`가 넣는다(아래 «setup.sh tor»). 예는 `deploy/tor/watchdog-wallet.torrc.example`에 둔다(메인넷 예).

```text
HiddenServiceDir /var/lib/tor/watchdog-wallet-mainnet/
HiddenServicePort 80 127.0.0.1:8781
```

- Tor 전용 포트: 앱은 앱 포트와 따로 Tor 히든 서비스만 연결하는 포트 `127.0.0.1:<앱 포트 + 1>`을 연다. 메인넷 8781, testnet4 48781, 개발 인스턴스 18792, S11 점검 인스턴스 18782다. `HiddenServicePort`는 앱 포트가 아니라 이 포트로 연결한다. Tor로 온 요청을 `Host` 값이 아니라 들어온 포트로 가리기 위해서다(`Host`는 Tor 클라이언트가 마음대로 보낼 수 있다).
- 두 포트는 같은 화면, 세션, DB를 쓰고 Host 검사만 다르다. Tor 전용 포트에도 앱 포트와 같은 `http.Server` 시간 제한(6.2.7절)을 건다. 종료 신호를 받으면 두 포트를 함께 닫는다.
- Tor 전용 포트를 열지 못하면(포트를 다른 프로세스가 쓰는 중 등) 경고 로그 «Tor 전용 포트를 열지 못했다. Tor 접속만 쓸 수 없다»만 남기고 앱 포트는 그대로 연다. 로컬과 `tailscale serve` 접속은 영향을 받지 않는다.
- Tor 설정의 사실. tor 매뉴얼은 설정 파일의 기본 위치를 `/etc/tor/torrc`로, Tor Project의 설치 안내는 설정을 바꾼 뒤 `sudo systemctl restart tor`로 다시 시작하라고 적는다. 작업 계정으로 띄운 tor에서 `HiddenServiceDir`을 tor가 직접 0700으로 만들고, `hostname` 파일이 시작 2초 안에 생겼다 `[확인됨]`. 같은 tor에 `SIGHUP`을 보내자 새 히든 서비스가 더해졌다 `[확인됨]`. 시스템 Tor에서 `systemctl reload tor`가 같은 일을 하는지, `torrc.d`를 읽는지는 확인하지 않았다 (확인 필요: `prd/90`의 확인 20번). tor 매뉴얼은 `Sandbox`를 켠 Tor에는 실행 중에 새 히든 서비스를 더하지 못한다고 적는다.
- 설정 화면의 두 줄 안내는 이 인스턴스의 네트워크 이름과 Tor 전용 포트(앱 포트 + 1)로 바꿔 보인다. testnet4라면 `HiddenServiceDir /var/lib/tor/watchdog-wallet-testnet4/`와 `HiddenServicePort 80 127.0.0.1:48781`이다.
- 사람이 `hostname` 파일의 onion 주소를 설정 화면에 넣는다. `POST /settings/tor` 필드: `enabled`(`on` 또는 없음), `onion_host`(영문 소문자와 2~7로 된 56자 + `.onion`. 대문자가 있으면 형식 오류다). 켜는데 주소가 비었거나 형식이 틀리면 400과 `#form-error`. 끌 때(`enabled` 없음)는 `onion_host`가 비어도 받고, 값이 있으면 같은 형식 검사를 한다. 성공하면 `tor_settings`에 저장하고 `303 /settings`다.
- Tor 전용 포트의 검사: 등록한 경로의 요청은 `Host` 값이 무엇이든(`127.0.0.1`이나 `.ts.net` 이름이어도) Tor 설정으로 판정한다. 6.9.4절의 Host 허용 목록은 이 포트에 쓰지 않는다. Tor 접속이 꺼져 있으면 403과 «Tor 접속이 꺼져 있다.»를 돌려준다. 켜져 있으면 `Host`(포트 제외, 대소문자를 무시하고 소문자로 바꿔 견준다)가 저장한 `onion_host`와 같을 때만 받고, 다르거나 `Host`를 해석하지 못하면 403과 «이 onion 주소로 온 요청은 받지 않는다.»를 돌려준다. 저장한 Tor 설정을 읽지 못하면 500과 «Tor 설정을 읽지 못해 요청을 받지 않는다.»다. 이 응답에는 `Cache-Control: no-store`를 붙이고 `Host` 값은 응답과 로그에 남기지 않는다. 등록하지 않은 경로는 이 검사를 거치지 않고 404다(5.1절).
- 앱 포트에 온 `.onion` Host: 등록한 경로의 요청에서 `Host`(포트 제외, 소문자로 바꿔 견준다)가 `.onion`으로 끝나면 Tor 설정과 상관없이 403과 «Tor 요청은 Tor 전용 포트로만 받는다. 설정 화면의 HiddenServicePort 줄을 torrc에 넣는다.»를 돌려준다(`Cache-Control: no-store`). 예전 판의 torrc 줄(앱 포트로 연결)을 그대로 둔 설치본은 이 403을 받으므로 줄을 Tor 전용 포트로 바꾼다.
- setup.sh tor: `setup.sh tor <mainnet|testnet4>`는 위 두 줄(연결 포트는 Tor 전용 포트 8781, 48781)을 torrc나 `torrc.d`에 넣는다. 같은 `HiddenServiceDir`에 예전 판이 넣은 앱 포트 줄(`HiddenServicePort 80 127.0.0.1:8780` 또는 `…:48780`)이 있고 그 파일에 setup.sh의 표시가 있으면 파일의 사본을 남긴 뒤 그 줄을 Tor 전용 포트로 바꾼다. 그 밖의 다른 설정이 있으면 바꾸지 않고 건너뛴다 (확인 필요: 예전 줄을 바꾸고 다시 시작한 시스템 Tor에서 onion 주소가 열리는지. `prd/90`의 확인 31번).
- Tor는 `Host`를 바꾸지 않는다. 포트 없는 `<onion 주소>.onion`이 그대로 127.0.0.1의 앱에 도착한다 `[확인됨]`(작업 계정으로 띄운 tor, 앱 포트로 연결하던 예전 판). Tor 전용 포트로 연결한 Tor에서는 아직 보지 않았다 (확인 필요: `prd/90`의 확인 30번). onion 주소로 로그인하면 `303`과 `HttpOnly; Secure; SameSite=Strict` 쿠키가 온다 `[확인됨]`(같은 tor, curl로 확인. 쿠키를 브라우저가 저장하는지는 화면에서 확인하지 않았다). 앱은 `http://`인 onion 주소에서도 쿠키에 `Secure`를 붙인다(6.2.3절). onion 주소에만 `Secure`를 빼는 예외는 두지 않는다.
- onion 출처의 POST는 `WATCHDOG_TRUSTED_ORIGINS` 없이 받는다. `Origin`이나 `Sec-Fetch-Site`가 없거나 같은 출처(`Origin`의 호스트가 요청의 `Host`와 같음)인 POST는 받고, 다른 출처는 403이다 `[확인됨]`(같은 tor, curl로 `Origin`이 같은 onion 주소·다른 onion 주소·다른 도메인일 때와 `Sec-Fetch-Site`가 `same-origin`·`cross-site`일 때). 실제 Tor 브라우저가 두 헤더를 어떻게 보내는지는 확인하지 않았다.
- Tor 브라우저 안정판의 기본 설정은 http onion 주소를 안전한 출처로 다루고 `Secure` 쿠키를 둘 수 있게 한다(Tor 브라우저 소스 `000-tor-browser.js`의 `dom.securecontext.allowlist_onions`). 같은 기본 설정에서 서비스 워커와 카메라(미디어 장치)는 꺼져 있다(같은 소스 `001-base-profile.js`의 `dom.serviceWorkers.enabled`, `media.navigator.enabled`). 둘 다 Tor 브라우저 소스의 설정값으로 확인했고 화면에서 확인한 것은 아니다. 그래서 Tor 접속에서는 PWA 설치와 카메라 QR 읽기가 기본으로 되지 않는다. 서명 전 PSBT와 서명본은 텍스트나 파일로 들여온다. 사용자가 Tor 브라우저 설정을 바꾼 경우는 다루지 않는다. 설정 화면에 «Tor 브라우저에서는 PWA 설치와 카메라 QR 스캔이 되지 않을 수 있다. 서명본은 파일이나 글자로 들여온다»를 보인다 (확인 필요: Tor 브라우저로 onion 주소에 로그인되는지. `prd/90`의 확인 11번) (확인 필요: Tor 브라우저가 http onion 주소에서 카메라를 허용하는지. `prd/90`의 확인 11번).
- Tor 주소는 그 주소를 아는 누구나 연다. 히든 서비스에 v3 클라이언트 인증(`HiddenServiceDir`의 `authorized_clients/`)을 걸기를 권고한다. 앱 쪽 방어는 비밀번호, 6.2.1절의 첫 실행 토큰, 6.2.2절의 로그인 시도 제한(기기 쿠키로 나눈 두 갈래)이다.

#### 6.9.4 Host 허용 목록

- 앱 포트에 온 요청의 `Host`(포트 제외)가 `127.0.0.1`, `localhost`, `.ts.net`으로 끝나는 이름, `WATCHDOG_TRUSTED_ORIGINS`에 적은 출처의 호스트 가운데 하나가 아니면 421을 돌려준다. `.onion`으로 끝나는 Host는 이 목록을 보기 전에 403이다(6.9.3절의 «앱 포트에 온 `.onion` Host»). Tor 전용 포트는 이 목록을 쓰지 않고 6.9.3절의 Tor 검사만 한다.
- `.ts.net`으로 끝나는 Host를 받는 것은 `tailscale serve` 접속에 필요하다. `ts.net` 아래 이름의 DNS는 Tailscale만 정하므로 그대로 둔다.
- 앱 포트에서 끝에 점을 붙인 Host(`localhost.`, `<이름>.ts.net.`, `<주소>.onion.`)는 어느 항목에도 들지 않아 421이다.
- 서버에서 브라우저를 열었을 때 DNS 리바인딩으로 다른 이름의 Host로 온 요청이 127.0.0.1에 들어와도 로그인 화면에 이르지 못하게 한다.

### 6.11 PWA

#### 6.11.1 manifest

`GET /manifest.webmanifest`, `Content-Type: application/manifest+json`:

```json
{
  "name": "와치독 월렛",
  "short_name": "와치독 월렛",
  "start_url": "/",
  "scope": "/",
  "display": "standalone",
  "lang": "ko",
  "background_color": "#ffffff",
  "theme_color": "#1d2733",
  "icons": [
    {"src": "/static/icons/icon-192.png", "sizes": "192x192", "type": "image/png", "purpose": "any"},
    {"src": "/static/icons/icon-512.png", "sizes": "512x512", "type": "image/png", "purpose": "any"},
    {"src": "/static/icons/icon-maskable-512.png", "sizes": "512x512", "type": "image/png", "purpose": "maskable"}
  ]
}
```

- 아이콘은 저자가 만든 그림 파일 다섯이고, 스타터 키트와 공개 저장소의 `web/static/icons/`에 들어 있다. 비트코인 주황 사각형 안에 흰 와치독 머리(눈과 코는 뚫어 주황이 보인다)를 그린 같은 그림이다. 만드는 사람(에이전트 포함)은 아이콘을 새로 그리거나 바꾸지 않고 그대로 쓴다.

| 파일 | 크기 | 쓰는 곳 |
|---|---|---|
| `icon-192.png` | 192×192 | manifest(`purpose: any`) |
| `icon-512.png` | 512×512 | manifest(`purpose: any`) |
| `icon-maskable-512.png` | 512×512 | manifest(`purpose: maskable`) |
| `apple-touch-icon-180.png` | 180×180 | iPhone 홈 화면(`apple-touch-icon` 링크). manifest에는 넣지 않는다 |
| `watchdog.svg` | 벡터 | 브라우저 탭 아이콘(`<link rel="icon" type="image/svg+xml">`), `Content-Type: image/svg+xml`. 머리글의 로고 사각형도 같은 머리 모양을 인라인 SVG로 쓴다 |

- 기본 템플릿에 `<link rel="manifest" href="/manifest.webmanifest">`, `<meta name="theme-color">`, `<link rel="apple-touch-icon" href="/static/icons/apple-touch-icon-180.png">`, `<link rel="icon" href="/static/icons/watchdog.svg" type="image/svg+xml">`를 둔다.
- 휴대전화에 설치하는 일은 사람이 브라우저 메뉴로 한다. 와치독 월렛 화면에 설치 단추나 설치 안내 문구를 두지 않는다 (확인 필요: Android Chrome과 iOS Safari에서 이 manifest로 홈 화면 설치 메뉴가 뜨는지와 그 메뉴 이름. `prd/90`의 확인 21번).

#### 6.11.2 서비스 워커

- `GET /sw.js`, `Content-Type: text/javascript; charset=utf-8`, `Cache-Control: no-cache`. `app.js`가 `navigator.serviceWorker.register("/sw.js", {scope: "/"})`로 등록한다. 등록이 실패해도(HTTPS가 아닌 주소) 화면은 그대로 동작한다.
- 캐시 이름: `watchdog-static-v<판 번호>`. 정적 파일을 바꾸면 판 번호를 올린다. `activate`에서 이름이 다른 캐시를 지운다.
- 설치할 때 미리 캐시하는 것: `/offline.html`, `/manifest.webmanifest`, `/static/css/app.css`, `/static/js/app.js`, `/static/js/unit.js`, `/static/js/qr-scan.js`, `/static/js/bbqr-player.js`, `/static/vendor/htmx.min.js`, `/static/vendor/pico.min.css`, `/static/vendor/qr-decode.min.js`, `/static/icons/` 아래 PNG 넷(`icon-192.png`, `icon-512.png`, `icon-maskable-512.png`, `apple-touch-icon-180.png`)과 `watchdog.svg`.
- 미리 캐시하는 목록의 경로는 모두 저장소에 있고 200으로 열려야 한다. 없는 파일이 하나라도 있으면 `cache.addAll`이 실패해 서비스 워커가 설치되지 않는다.
- `fetch` 처리:
  - GET이 아니면 건드리지 않는다.
  - 같은 출처의 `/static/`과 `/manifest.webmanifest`: 네트워크에서 먼저 받아 응답이 성공(2xx)이면 캐시를 고치고, 요청 자체가 실패하면 캐시를 쓴다.
  - 화면 이동(`request.mode === "navigate"`): 네트워크에서만 받는다. 요청 자체가 실패하면 캐시의 `/offline.html`을 보인다.
  - 그 밖의 모든 요청(`/api/`, `/fragments/`, `/send/drafts/*/psbt`, QR 그림 등): 서비스 워커가 처리하지 않고 브라우저에 맡기며, 캐시에 넣지 않는다.
- 서비스 워커는 네트워크 요청 자체가 실패할 때(`fetch`가 거부될 때)만 오프라인 화면을 보인다. 서버가 HTTP 오류 상태로 응답하면 `fetch`는 거부되지 않으므로(Fetch 표준, MDN «Window: fetch()») 그 응답을 그대로 보인다. 앱만 멈추고 `tailscale serve`가 살아 있으면 본문 없는 502가 와서 빈 화면이 뜬다 `[확인됨]`(실습 기기). 오프라인 화면은 뜨지 않는다. `/static/`과 manifest도 같아서, 오류 응답이 오면 캐시를 쓰지 않고 그 응답을 돌려준다 (정할 것 30-2, `prd/90`).
- `/static/` 아래 파일의 응답에는 `Cache-Control`이 없다. `ETag`와 `Last-Modified`도 붙이지 않는다 (정할 것 30-3, `prd/90`).
- 잔액, 주소, UTXO, 거래, 초안이 든 응답은 서비스 워커 캐시와 브라우저 HTTP 캐시 어디에도 남지 않는다(5.1절의 `no-store`와 위 규칙).

#### 6.11.3 오프라인 안내 화면

- `GET /offline.html`은 로그인 없이 연다. 정적 파일이며 계정 데이터를 담지 않는다. `Content-Type: text/html; charset=utf-8`, `Cache-Control: no-cache`(5.1절의 예외). 서비스 워커는 설치할 때 이 응답을 미리 캐시에 넣는다(6.11.2절). `/static/offline.html`은 404다.
- 내용: «와치독 월렛 서버에 연결하지 못했다. 잔액과 거래는 서버에 연결된 뒤에만 보인다. Tailscale 연결과 서버 상태를 확인한다.»와 «다시 시도» 링크(`/`).
