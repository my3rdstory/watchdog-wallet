// BBQr 재생기(PRD 6.7.6절). 조각 그림을 모두 미리 받은 뒤 frame_ms마다 넘긴다.
(function () {
  "use strict";
  var box = document.getElementById("bbqr-player");
  var img = document.getElementById("bbqr-frame");
  if (!box || !img) {
    return;
  }
  var counter = document.getElementById("bbqr-counter");
  var toggle = document.getElementById("bbqr-toggle");
  var count = parseInt(box.getAttribute("data-bbqr-count"), 10);
  var base = box.getAttribute("data-bbqr-base") || "";
  var ms = parseInt(box.getAttribute("data-frame-ms"), 10);
  if (!(ms > 0)) {
    ms = 300;
  }
  if (!(count > 0)) {
    return;
  }

  var urls = [];
  var index = 0;
  var timer = null;
  var paused = false;
  var ready = false;

  function show() {
    img.src = urls[index];
    if (counter) {
      counter.textContent = (index + 1) + " / " + count;
    }
  }
  function stop() {
    if (timer !== null) {
      window.clearInterval(timer);
      timer = null;
    }
  }
  function start() {
    stop();
    if (!ready || paused || count < 2 || document.hidden) {
      return;
    }
    timer = window.setInterval(function () {
      index = (index + 1) % count;
      show();
    }, ms);
  }

  if (toggle) {
    if (count < 2) {
      toggle.hidden = true;
      toggle.disabled = true;
    }
    toggle.addEventListener("click", function () {
      paused = !paused;
      toggle.textContent = paused ? "다시 재생" : "일시정지";
      start();
    });
  }
  document.addEventListener("visibilitychange", function () {
    if (document.hidden) {
      stop();
    } else {
      start();
    }
  });

  function load(n) {
    return fetch(base + n + ".png", {credentials: "same-origin"}).then(function (r) {
      // 세션이 끝나면 /login HTML이 200으로 온다. 그림이 아니면 받지 않는다.
      var ct = r.headers.get("Content-Type") || "";
      if (!r.ok || r.redirected || ct.indexOf("image/png") !== 0) {
        throw new Error("status " + r.status);
      }
      return r.blob();
    }).then(function (b) {
      return URL.createObjectURL(b);
    });
  }

  var jobs = [];
  for (var i = 0; i < count; i++) {
    jobs.push(load(i));
  }
  Promise.all(jobs).then(function (list) {
    urls = list;
    ready = true;
    show();
    start();
  }).catch(function () {
    if (toggle) {
      toggle.hidden = true;
    }
    if (counter) {
      counter.textContent = "조각 그림을 받지 못했다. 쪽을 새로 연다";
    }
  });
})();
