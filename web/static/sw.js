// 서비스 워커(PRD 6.11.2절). 정적 파일만 캐시에 두고, 화면과 API 응답은 캐시에 넣지 않는다.
// 정적 파일을 바꾸면 판 번호를 올린다.
const CACHE = "watchdog-static-v11";

const PRECACHE = [
  "/offline.html",
  "/manifest.webmanifest",
  "/static/css/app.css",
  "/static/js/app.js",
  "/static/js/unit.js",
  "/static/js/qr-scan.js",
  "/static/js/bbqr-player.js",
  "/static/vendor/htmx.min.js",
  "/static/vendor/pico.min.css",
  "/static/vendor/qr-decode.min.js",
  "/static/icons/icon-192.png",
  "/static/icons/icon-512.png",
  "/static/icons/icon-maskable-512.png",
  "/static/icons/apple-touch-icon-180.png",
  "/static/icons/watchdog.svg",
];

self.addEventListener("install", function (event) {
  event.waitUntil(
    caches.open(CACHE).then(function (cache) {
      return cache.addAll(PRECACHE);
    }).then(function () {
      return self.skipWaiting();
    })
  );
});

self.addEventListener("activate", function (event) {
  event.waitUntil(
    caches.keys().then(function (names) {
      return Promise.all(names.filter(function (n) {
        return n !== CACHE;
      }).map(function (n) {
        return caches.delete(n);
      }));
    }).then(function () {
      return self.clients.claim();
    })
  );
});

self.addEventListener("fetch", function (event) {
  const request = event.request;
  if (request.method !== "GET") {
    return;
  }
  const url = new URL(request.url);

  // 같은 출처의 정적 파일: 네트워크 먼저, 성공하면 캐시를 고치고, 실패하면 캐시.
  if (url.origin === self.location.origin &&
      (url.pathname.startsWith("/static/") || url.pathname === "/manifest.webmanifest")) {
    event.respondWith(
      fetch(request).then(function (response) {
        if (response.ok) {
          const copy = response.clone();
          caches.open(CACHE).then(function (cache) {
            return cache.put(request, copy);
          });
        }
        return response;
      }).catch(function () {
        return caches.match(request);
      })
    );
    return;
  }

  // 화면 이동: 네트워크에서만 받는다. 실패하면 오프라인 안내 화면. 캐시에 넣지 않는다.
  if (request.mode === "navigate") {
    event.respondWith(
      fetch(request).catch(function () {
        return caches.match("/offline.html");
      })
    );
    return;
  }

  // 그 밖의 요청(/api/, /fragments/ 등)은 브라우저에 맡긴다. 캐시에 넣지 않는다.
});
