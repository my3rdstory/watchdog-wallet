// 서비스 워커 등록(PRD 6.11.2절). 등록이 실패해도(HTTPS가 아닌 주소) 화면은 그대로 동작한다.
if ("serviceWorker" in navigator) {
  navigator.serviceWorker.register("/sw.js", {scope: "/"}).catch(function () {});
}

// 확인 창: data-confirm이 있는 폼은 보내기 전에 사용자에게 묻고, 취소하면 보내지 않는다.
document.addEventListener("submit", function (e) {
  var f = e.target;
  if (f && f.matches && f.matches("form[data-confirm]")) {
    if (!window.confirm(f.getAttribute("data-confirm"))) {
      e.preventDefault();
    }
  }
});

// 복사 단추: data-copy-target이 있는 단추를 누르면 그 id 요소의 값을 클립보드에 복사한다.
document.addEventListener("click", function (e) {
  var btn = e.target && e.target.closest ? e.target.closest("[data-copy-target]") : null;
  if (!btn) {
    return;
  }
  var el = document.getElementById(btn.getAttribute("data-copy-target"));
  if (!el) {
    return;
  }
  var text = el.value !== undefined ? el.value : el.textContent;
  function done() {
    if (btn.getAttribute("data-copy-label") === null) {
      btn.setAttribute("data-copy-label", btn.textContent);
    }
    btn.textContent = "복사했다";
    window.setTimeout(function () {
      btn.textContent = btn.getAttribute("data-copy-label");
    }, 1500);
  }
  function fallback() {
    try {
      el.focus();
      el.select();
      if (document.execCommand("copy")) {
        done();
      }
    } catch (err) {}
  }
  if (navigator.clipboard && navigator.clipboard.writeText) {
    navigator.clipboard.writeText(text).then(done, fallback);
  } else {
    fallback();
  }
});

// 위쪽 메뉴: 지금 화면의 메뉴에 aria-current를 단다(대시보드는 "/"만, 나머지는 앞부분이 같으면).
(function () {
  var path = window.location.pathname;
  var links = document.querySelectorAll(".app-nav a[data-nav]");
  for (var i = 0; i < links.length; i++) {
    var nav = links[i].getAttribute("data-nav");
    if (nav === "/" ? (path === "/" || path.indexOf("/accounts") === 0 || path.indexOf("/send") === 0) : path.indexOf(nav) === 0) {
      links[i].setAttribute("aria-current", "page");
    }
  }
})();
