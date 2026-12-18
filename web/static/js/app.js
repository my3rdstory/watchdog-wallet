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

// 위쪽 메뉴: 지금 화면의 메뉴에 aria-current를 단다(대시보드는 "/"와 계정·전송 화면, 나머지는 앞부분이 같으면.
// 초안 목록과 초안 화면(/send/drafts...)은 «초안»이다).
(function () {
  var path = window.location.pathname;
  var links = document.querySelectorAll(".app-nav a[data-nav]");
  for (var i = 0; i < links.length; i++) {
    var nav = links[i].getAttribute("data-nav");
    var drafts = path.indexOf("/send/drafts") === 0;
    if (nav === "/" ? (path === "/" || path.indexOf("/accounts") === 0 || (path.indexOf("/send") === 0 && !drafts)) : path.indexOf(nav) === 0) {
      links[i].setAttribute("aria-current", "page");
    }
  }
})();

// 설정의 RPC 인증 방식: 고른 방식에 쓰는 칸만 보인다. 스크립트가 없으면 모든 칸이 보인다.
(function () {
  const mode = document.querySelector('form[action="/settings/rpc"] select[name="auth_mode"]');
  if (!mode) return;
  function sync() {
    mode.form.querySelectorAll("[data-auth]").forEach(function (el) {
      el.hidden = el.getAttribute("data-auth") !== mode.value;
    });
  }
  mode.addEventListener("change", sync);
  sync();
})();

// 계정 등록: 주소 종류를 바꾸면 파생 경로 기본값(목적/코인/0번 계정)도 따라 바꾼다. 사람이 고친 경로는 그대로 둔다.
(function () {
  const form = document.querySelector('form[action="/accounts"][data-coin]');
  if (!form) return;
  const type = form.querySelector('select[name="script_type"]');
  const path = form.querySelector('input[name="path"]');
  if (!type || !path) return;
  const purpose = {native_segwit: "84", nested_segwit: "49", legacy: "44"};
  const coin = form.getAttribute("data-coin");
  function def(t) {
    return purpose[t] + "h/" + coin + "h/0h";
  }
  type.addEventListener("change", function () {
    const v = path.value.trim();
    const isDefault = v === "" || Object.keys(purpose).some(function (t) {
      return v === def(t);
    });
    if (isDefault && purpose[type.value]) path.value = def(type.value);
  });
})();

// 금액 단위 스위치(대시보드): BTC 또는 sats 하나만 보인다. 고른 값은 이 브라우저에 남는다.
(function () {
  const wrap = document.querySelector("[data-unit-switch]");
  if (!wrap) return;
  const box = wrap.querySelector("[data-unit-toggle]");
  const root = document.documentElement;
  box.checked = root.getAttribute("data-unit") === "sats";
  wrap.hidden = false;
  box.addEventListener("change", function () {
    const unit = box.checked ? "sats" : "btc";
    root.setAttribute("data-unit", unit);
    try {
      localStorage.setItem("watchdog-unit", unit);
    } catch (e) {}
  });
})();

// 화면 아래 동기화 띠: 도는 동안은 진행률, 쉬는 동안은 다음 자동 동기화까지 남은 시간을 줄어드는 선으로 보인다.
(function () {
  let timer = null;
  // 조각을 다시 받으면 띠 요소가 새로 바뀐다. 새 선이 0에서 다시 차오르지 않게 직전 폭에서 이어 간다.
  let last = {mode: "", width: ""};
  function clock(sec) {
    const m = Math.floor(sec / 60);
    const s = sec % 60;
    return m + ":" + (s < 10 ? "0" : "") + s;
  }
  function paint(bar) {
    if (!bar || bar.id !== "sync-bar" || !bar.getAttribute("data-mode")) return;
    if (timer) {
      clearInterval(timer);
      timer = null;
    }
    const fill = bar.querySelector("[data-sync-bar-fill]");
    const text = bar.querySelector("[data-sync-bar-text]");
    const mode = bar.getAttribute("data-mode");
    // 같은 모드면 직전 폭을 애니메이션 없이 먼저 두고 거기서부터 부드럽게 움직인다.
    // 화면을 새로 열었거나 모드가 바뀌었으면 첫 값으로 바로 둔다(0에서 차오르지 않는다).
    let instant = !(last.mode === mode && last.width);
    if (!instant) jump(last.width);
    function jump(w) {
      fill.style.transition = "none";
      fill.style.width = w;
      void fill.offsetWidth;
      fill.style.transition = "";
    }
    function set(w) {
      if (instant) {
        jump(w);
        instant = false;
      } else {
        fill.style.width = w;
      }
      last = {mode: mode, width: w};
    }
    if (mode === "sync") {
      const p = parseFloat(bar.getAttribute("data-percent")) || 0;
      set(Math.max(0, Math.min(100, p)) + "%");
      return;
    }
    const rem0 = parseInt(bar.getAttribute("data-remaining"), 10);
    const every = parseInt(bar.getAttribute("data-interval"), 10);
    if (mode !== "idle" || !(rem0 >= 0) || !(every > 0)) {
      set(mode === "queued" ? "100%" : "0%");
      return;
    }
    const start = Date.now();
    function tick() {
      const rem = Math.max(0, rem0 - Math.floor((Date.now() - start) / 1000));
      set(Math.min(100, (rem / every) * 100) + "%");
      text.textContent = rem > 0 ? "다음 자동 동기화까지 " + clock(rem) : "자동 동기화를 곧 시작한다";
    }
    tick();
    timer = setInterval(tick, 1000);
  }
  document.addEventListener("htmx:load", function (e) {
    paint(e.target);
    watchStamp(e.target);
  });

  // 동기화가 끝난 뒤 결과가 바뀌었으면(지문이 다르면) 화면을 다시 읽는다. 바뀐 것이 없으면 그대로 둔다.
  // 입력 중이거나 다시 읽으면 안 되는 화면(오류로 다시 그린 POST 응답)이면 안내만 띄운다.
  let stamp = null;
  function editable(el) {
    return el && el.matches && el.matches("input:not([type=hidden]):not([type=checkbox]):not([readonly]), textarea:not([readonly]), select");
  }
  function dirty() {
    const els = document.querySelectorAll("main input, main textarea, main select");
    for (let i = 0; i < els.length; i++) {
      const el = els[i];
      if (el.disabled || el.type === "hidden" || el.readOnly || el.hasAttribute("data-unit-toggle")) continue;
      if (el.type === "checkbox" || el.type === "radio") {
        if (el.checked !== el.defaultChecked) return true;
      } else if (el.type === "file") {
        if (el.files && el.files.length) return true;
      } else if (el.tagName === "SELECT") {
        for (let j = 0; j < el.options.length; j++) {
          if (el.options[j].selected !== el.options[j].defaultSelected) return true;
        }
      } else if (el.value !== el.defaultValue) {
        return true;
      }
    }
    return false;
  }
  function busy() {
    const video = document.getElementById("qr-video");
    return editable(document.activeElement) || (video && !video.hidden) || dirty();
  }
  function notice(canReload) {
    if (document.getElementById("refresh-toast")) return;
    const t = document.createElement("div");
    t.id = "refresh-toast";
    t.className = "refresh-toast";
    t.setAttribute("role", "status");
    const span = document.createElement("span");
    span.textContent = "동기화로 내용이 바뀌었다.";
    t.appendChild(span);
    if (canReload) {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "btn-sm";
      b.textContent = "새로 고침";
      b.addEventListener("click", function () { window.location.reload(); });
      t.appendChild(b);
    }
    const x = document.createElement("button");
    x.type = "button";
    x.className = "secondary btn-sm";
    x.textContent = "닫기";
    x.addEventListener("click", function () { t.remove(); });
    t.appendChild(x);
    document.body.appendChild(t);
  }
  function watchStamp(bar) {
    if (!bar || bar.id !== "sync-bar") return;
    const s = bar.getAttribute("data-stamp");
    if (!s) return;
    if (stamp === null) {
      stamp = s;
      return;
    }
    // 동기화가 도는 동안은 기다렸다가 끝난 뒤(쉬는 중) 한 번만 다시 읽는다.
    if (s === stamp || bar.getAttribute("data-mode") !== "idle") return;
    stamp = s;
    const reloadable = document.body.hasAttribute("data-reloadable");
    if (reloadable && !busy()) {
      window.location.reload();
    } else {
      notice(reloadable);
    }
  }
})();

// 오류 문구(#form-error)는 화면 위쪽 토스트로 띄우고 5초 뒤 사라진다. 누르면 바로 닫힌다.
// 스크립트가 없으면 원래 자리에 그대로 남는다.
(function () {
  function toast(el) {
    if (!el || el.getAttribute("data-toast")) return;
    el.setAttribute("data-toast", "1");
    el.classList.add("is-toast");
    let gone = false;
    function close() {
      if (gone) return;
      gone = true;
      el.classList.add("is-leaving");
      window.setTimeout(function () {
        el.hidden = true;
      }, 300);
    }
    el.addEventListener("click", close);
    window.setTimeout(close, 5000);
  }
  toast(document.getElementById("form-error"));
  document.addEventListener("htmx:load", function (e) {
    const el = e.target && e.target.querySelector ? e.target.querySelector("#form-error") : null;
    toast(el);
  });
})();

// 주소 복사: 주소 표의 주소를 누르면 클립보드에 복사하고 그 자리에 «주소 복사»를 잠깐 띄운다.
(function () {
  function fallbackCopy(text) {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.setAttribute("readonly", "");
    ta.className = "copy-scratch";
    document.body.appendChild(ta);
    ta.select();
    let ok = false;
    try {
      ok = document.execCommand("copy");
    } catch (e) {}
    document.body.removeChild(ta);
    return ok ? Promise.resolve() : Promise.reject(new Error("copy"));
  }
  function copy(text) {
    if (navigator.clipboard && window.isSecureContext) {
      return navigator.clipboard.writeText(text).catch(function () {
        return fallbackCopy(text);
      });
    }
    return fallbackCopy(text);
  }
  function flash(target, msg) {
    const cell = target.closest("td") || target.parentNode;
    const old = cell.querySelector(".copy-toast");
    if (old) old.remove();
    const tip = document.createElement("span");
    tip.className = "copy-toast";
    tip.setAttribute("role", "status");
    tip.textContent = msg;
    cell.classList.add("copy-cell");
    cell.appendChild(tip);
    window.setTimeout(function () {
      tip.classList.add("is-leaving");
    }, 1100);
    window.setTimeout(function () {
      tip.remove();
    }, 1500);
  }
  function mark(root) {
    root.querySelectorAll("tr[data-address] code").forEach(function (code) {
      code.classList.add("copyable");
      code.setAttribute("title", "눌러서 주소 복사");
      code.setAttribute("tabindex", "0");
    });
  }
  function onPick(e) {
    const code = e.target.closest && e.target.closest("tr[data-address] code");
    if (!code) return;
    if (e.type === "keydown" && e.key !== "Enter" && e.key !== " ") return;
    e.preventDefault();
    const addr = code.closest("tr").getAttribute("data-address");
    copy(addr).then(
      function () {
        flash(code, "주소 복사");
      },
      function () {
        flash(code, "복사하지 못했다");
      }
    );
  }
  document.addEventListener("click", onPick);
  document.addEventListener("keydown", onPick);
  mark(document);
  document.addEventListener("htmx:load", function (e) {
    if (e.target && e.target.querySelectorAll) mark(e.target);
  });
})();
