// 서명본 QR 읽기(PRD 6.7.7절). 그림과 읽은 글자는 브라우저 안에서만 다루고 서버로 보내지 않는다.
// 읽은 글자와 PSBT는 console, localStorage, sessionStorage, IndexedDB에 남기지 않는다.
(function () {
  "use strict";

  // ---- 순수 함수 시작 (DOM을 쓰지 않는다. 시험은 이 구간만 잘라 싣는다) ----

  var B32 = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  var PSBT_MAGIC = [0x70, 0x73, 0x62, 0x74, 0xff];

  // RFC 4648 base32(대문자, 패딩 없음). 소문자와 끝의 '='는 받아 준다.
  function base32Decode(str) {
    str = String(str).toUpperCase().replace(/=+$/, "");
    var out = [];
    var bits = 0;
    var acc = 0;
    for (var i = 0; i < str.length; i++) {
      var v = B32.indexOf(str.charAt(i));
      if (v < 0) {
        throw new Error("base32가 아니다");
      }
      acc = (acc << 5) | v;
      bits += 5;
      if (bits >= 8) {
        bits -= 8;
        out.push((acc >> bits) & 0xff);
        acc &= (1 << bits) - 1;
      }
    }
    return new Uint8Array(out);
  }

  // base36 두 글자를 수로. 아니면 -1.
  function base36Pair(s) {
    if (!/^[0-9A-Za-z]{2}$/.test(s)) {
      return -1;
    }
    return parseInt(s, 36);
  }

  function bytesToHex(b) {
    var s = "";
    for (var i = 0; i < b.length; i++) {
      s += (b[i] < 16 ? "0" : "") + b[i].toString(16);
    }
    return s;
  }

  function bytesToBase64(b) {
    var s = "";
    for (var i = 0; i < b.length; i += 0x2000) {
      s += String.fromCharCode.apply(null, Array.prototype.slice.call(b, i, i + 0x2000));
    }
    return btoa(s);
  }

  function hexToBytes(h) {
    var out = new Uint8Array(h.length / 2);
    for (var i = 0; i < out.length; i++) {
      out[i] = parseInt(h.substr(i * 2, 2), 16);
    }
    return out;
  }

  function hasPsbtMagic(b) {
    if (b.length < PSBT_MAGIC.length) {
      return false;
    }
    for (var i = 0; i < PSBT_MAGIC.length; i++) {
      if (b[i] !== PSBT_MAGIC[i]) {
        return false;
      }
    }
    return true;
  }

  // BBQr 머리 8자: "B$" + 인코딩 + 파일 종류 + 전체 수(base36 2자) + 번호(base36 2자).
  // 돌려주는 값: {prefix, enc, kind, total, index, body} 또는 {error}.
  function parseBBQrHeader(s) {
    if (s.length < 8 || s.charAt(0) !== "B" || s.charAt(1) !== "$") {
      return {error: "BBQr 머리가 아니다"};
    }
    var enc = s.charAt(2);
    var kind = s.charAt(3);
    var total = base36Pair(s.substr(4, 2));
    var index = base36Pair(s.substr(6, 2));
    if (total < 1 || index < 0 || index >= total) {
      return {error: "BBQr 머리가 올바르지 않다"};
    }
    if (enc !== "H" && enc !== "2" && enc !== "Z") {
      return {error: "서명본이 아닌 BBQr"};
    }
    if (kind !== "P" && kind !== "T" && kind !== "U") {
      return {error: "서명본이 아닌 BBQr"};
    }
    return {prefix: s.substr(0, 6), enc: enc, kind: kind, total: total, index: index, body: s.substr(8)};
  }

  // BBQr 모으기. add(글자)의 결과 status:
  //   "progress"(count, total), "complete", "error"(message, 모은 것을 비웠다), "reject"(message, 상태는 그대로)
  function createBBQrAssembler() {
    var st = {prefix: null, total: 0, enc: "", kind: "", parts: {}, count: 0};
    function reset() {
      st = {prefix: null, total: 0, enc: "", kind: "", parts: {}, count: 0};
    }
    return {
      add: function (text) {
        var h = parseBBQrHeader(text);
        if (h.error) {
          return {status: "reject", message: h.error};
        }
        if (st.prefix !== h.prefix) {
          reset();
          st.prefix = h.prefix;
          st.total = h.total;
          st.enc = h.enc;
          st.kind = h.kind;
        }
        if (Object.prototype.hasOwnProperty.call(st.parts, h.index)) {
          if (st.parts[h.index] !== h.body) {
            reset();
            return {status: "error", message: "같은 번호의 BBQr 조각 내용이 다르다. 처음부터 다시 읽는다"};
          }
        } else {
          st.parts[h.index] = h.body;
          st.count++;
        }
        if (st.count === st.total) {
          return {status: "complete", count: st.count, total: st.total};
        }
        return {status: "progress", count: st.count, total: st.total};
      },
      // 다 모인 뒤 본문을 이어 붙여 바이트로 만든다(Z는 풀기까지, 약속을 돌려준다).
      bytes: function () {
        var s = "";
        for (var i = 0; i < st.total; i++) {
          s += st.parts[i];
        }
        var enc = st.enc;
        var raw;
        try {
          if (enc === "H") {
            if (s.length % 2 !== 0 || !/^[0-9A-Fa-f]*$/.test(s)) {
              throw new Error("16진수가 아니다");
            }
            raw = hexToBytes(s);
          } else {
            raw = base32Decode(s);
          }
        } catch (e) {
          return Promise.reject(new Error("BBQr 본문을 읽지 못했다"));
        }
        if (enc !== "Z") {
          return Promise.resolve(raw);
        }
        if (typeof DecompressionStream === "undefined") {
          return Promise.reject(new Error("이 브라우저는 압축한 BBQr을 풀지 못한다"));
        }
        return inflateRaw(raw);
      },
      kind: function () {
        return st.kind;
      },
      reset: reset
    };
  }

  function inflateRaw(raw) {
    var ds = new DecompressionStream("deflate-raw");
    var w = ds.writable.getWriter();
    w.write(raw).catch(function () {});
    w.close().catch(function () {});
    return new Response(ds.readable).arrayBuffer().then(function (ab) {
      return new Uint8Array(ab);
    }, function () {
      throw new Error("압축한 BBQr을 풀지 못했다");
    });
  }

  // 바이트와 파일 종류를 서명본 글상자에 넣을 글자로 바꾼다. 못 바꾸면 던진다.
  function bbqrPayload(kind, bytes) {
    if (kind === "P") {
      if (!hasPsbtMagic(bytes)) {
        throw new Error("PSBT가 아닌 BBQr");
      }
      return bytesToBase64(bytes);
    }
    if (kind === "T") {
      return bytesToHex(bytes);
    }
    return new TextDecoder("utf-8").decode(bytes);
  }

  // 단일 QR 판별: "cHNidP"로 시작하는 base64이거나 120자 이상인 짝수 길이 16진수만 받는다.
  // 받으면 앞뒤 공백을 뺀 글자, 아니면 null.
  function classifySingle(text) {
    var t = String(text).replace(/^\s+|\s+$/g, "");
    if (t.indexOf("cHNidP") === 0 && /^[A-Za-z0-9+\/]+={0,2}$/.test(t)) {
      return t;
    }
    if (t.length >= 120 && t.length % 2 === 0 && /^[0-9A-Fa-f]+$/.test(t)) {
      return t;
    }
    return null;
  }

  // UR 결과(type과 CBOR를 푼 바이트)를 서명본 글자로. 거부하면 던진다.
  function urPayload(type, bytes) {
    if (type === "crypto-psbt" || type === "psbt") {
      return bytesToBase64(bytes);
    }
    if (type === "bytes") {
      return hasPsbtMagic(bytes) ? bytesToBase64(bytes) : bytesToHex(bytes);
    }
    throw new Error("서명본이 아닌 UR (" + type + ")");
  }

  // ---- 순수 함수 끝 ----

  var payloadEl = document.getElementById("signed-payload");
  var cameraBtn = document.getElementById("qr-camera");
  var imagesEl = document.getElementById("qr-images");
  var videoEl = document.getElementById("qr-video");
  if (!payloadEl || (!cameraBtn && !imagesEl)) {
    return;
  }
  var noteEl = document.getElementById("qr-camera-note");
  var progressEl = document.getElementById("qr-progress");
  var progressText = document.getElementById("qr-progress-text");
  var statusEl = document.getElementById("qr-status");

  var MAX_BYTES = 5 * 1024 * 1024;
  var MAX_SIDE = 4096;
  var FRAME_MS = 80;
  var TYPES = ["image/png", "image/jpeg", "image/webp"];

  var bbqr = createBBQrAssembler();
  var urDecoder = null;
  var finished = false;
  var ENGINE_FAIL = "QR 읽기 엔진을 불러오지 못했다. 쪽을 새로 열어 다시 시도한다";
  var stream = null;
  var scanTimer = null;
  var scanBusy = false;
  var canvas = document.createElement("canvas");
  var ctx = null;
  var detector = null;
  var vendorPromise = null;

  function setStatus(msg) {
    if (statusEl) {
      statusEl.textContent = msg;
    }
  }

  function setProgress(value, text) {
    if (progressEl) {
      progressEl.hidden = false;
      progressEl.value = value;
    }
    if (progressText) {
      progressText.textContent = text;
    }
  }

  function clearProgress() {
    if (progressEl) {
      progressEl.hidden = true;
      progressEl.value = 0;
    }
    if (progressText) {
      progressText.textContent = "";
    }
  }

  // 번들(qr-decode.min.js)은 처음 필요할 때 한 번만 불러온다.
  function loadVendor() {
    if (window.WatchdogQRDecode) {
      return Promise.resolve(window.WatchdogQRDecode);
    }
    if (!vendorPromise) {
      vendorPromise = new Promise(function (resolve, reject) {
        var s = document.createElement("script");
        s.src = "/static/vendor/qr-decode.min.js";
        s.onload = function () {
          if (window.WatchdogQRDecode) {
            resolve(window.WatchdogQRDecode);
          } else {
            reject(new Error(ENGINE_FAIL));
          }
        };
        s.onerror = function () {
          vendorPromise = null;
          if (s.parentNode) {
            s.parentNode.removeChild(s);
          }
          reject(new Error(ENGINE_FAIL));
        };
        document.head.appendChild(s);
      });
    }
    return vendorPromise;
  }

  // 읽기 엔진: 내장 BarcodeDetector(qr_code 지원 시), 아니면 번들의 jsQR.
  var engineReady = null;
  function getEngine() {
    if (engineReady) {
      return engineReady;
    }
    engineReady = (function () {
      if ("BarcodeDetector" in window && window.BarcodeDetector.getSupportedFormats) {
        return window.BarcodeDetector.getSupportedFormats().then(function (f) {
          if (f.indexOf("qr_code") >= 0) {
            detector = new window.BarcodeDetector({formats: ["qr_code"]});
            return "native";
          }
          return loadVendor().then(function () { return "jsqr"; });
        }, function () {
          return loadVendor().then(function () { return "jsqr"; });
        });
      }
      return loadVendor().then(function () { return "jsqr"; });
    })();
    engineReady.catch(function () { engineReady = null; });
    return engineReady;
  }

  // 그림(canvas)에서 QR 글자들을 읽는다.
  function detect(source, w, h) {
    return getEngine().then(function (kind) {
      if (kind === "native") {
        return detector.detect(source).then(function (list) {
          var out = [];
          for (var i = 0; i < list.length; i++) {
            if (list[i].rawValue) {
              out.push(list[i].rawValue);
            }
          }
          return out;
        });
      }
      canvas.width = w;
      canvas.height = h;
      if (!ctx) {
        ctx = canvas.getContext("2d", {willReadFrequently: true});
      }
      ctx.drawImage(source, 0, 0, w, h);
      var data = ctx.getImageData(0, 0, w, h);
      var r = window.WatchdogQRDecode.jsQR(data.data, w, h);
      return r && r.data ? [r.data] : [];
    });
  }

  // 조립 상태를 처음으로 돌린다. 카메라 단추로 새로 시작할 때와, 이미 다 읽은 뒤 그림을 새로 고를 때
  // 같은 함수를 쓴다. 다 읽기 전에 카메라가 켜진 채 그림을 고르면 reset하지 않고 같은 조립 상태를 이어 쓴다.
  function resetAssembly() {
    finished = false;
    bbqr.reset();
    urDecoder = null;
    clearProgress();
    setStatus("");
  }

  function finish(text) {
    finished = true;
    stopCamera();
    payloadEl.value = text;
    clearProgress();
    setStatus("다 읽었다. 내용을 확인하고 서명본 검증을 누른다");
  }

  function fail(msg) {
    setStatus(msg);
  }

  // UR 조각. bc-ur 1.1.13의 UR 객체는 일반적인 API(ur.type, ur.decodeCBOR())로 쓴다.
  // decodeCBOR()는 Buffer(Uint8Array)를 돌려준다.
  // 번들 로딩 실패는 삼키지 않고 던진다. 호출한 쪽(scanFrame, readFile)이 한 번만 문구를 보인다.
  // UR 조각의 전체 개수 상한. 조각이 적어 보낸 개수만큼 디코더가 메모리를 잡으므로 먼저 막는다.
  // 큰 PSBT도 이 개수 안에 든다(조각 하나에 보통 수백 바이트).
  var UR_MAX_PARTS = 3000;

  // urTooLong은 ur:<형식>/<번호>-<전체 개수>/<조각>의 전체 개수가 상한을 넘는지 본다.
  function urTooLong(text) {
    var parts = String(text).trim().split("/");
    if (parts.length < 3) {
      return false; // 한 장짜리 UR
    }
    var m = /^(\d+)-(\d+)$/.exec(parts[1]);
    if (!m) {
      return false;
    }
    var total = Number(m[2]);
    return !(total >= 1 && total <= UR_MAX_PARTS);
  }

  function handleUR(text) {
    if (urTooLong(text)) {
      fail("UR 조각의 전체 개수가 너무 크다. 서명본을 파일로 들여온다");
      return Promise.resolve();
    }
    return loadVendor().then(function (lib) {
      var notice = "";
      var fresh = false;
      if (!urDecoder) {
        urDecoder = new lib.URDecoder();
        fresh = true;
      }
      var accepted;
      try {
        accepted = urDecoder.receivePart(text);
      } catch (e) {
        // 글자가 UR 조각으로 풀리지 않는다(바이트워드 체크섬 오류 등). 모은 것은 그대로 둔다.
        if (fresh) {
          urDecoder = null;
        }
        fail("UR 조각을 읽지 못했다");
        return;
      }
      if (accepted === false) {
        // 형식이 다르거나 다른 묶음의 조각이다. 새 디코더로 이 조각부터 다시 모은다.
        urDecoder = new lib.URDecoder();
        if (fresh) {
          urDecoder = null;
          clearProgress();
          fail("UR 조각을 읽지 못했다");
          return;
        }
        try {
          urDecoder.receivePart(text);
        } catch (e2) {
          urDecoder = null;
          clearProgress();
          fail("UR 조각을 읽지 못했다");
          return;
        }
        notice = "다른 UR이다. 처음부터 다시 읽는다";
      }
      // 체크섬이 틀리면 error만 채워지고 result는 비어 isComplete()가 계속 거짓이다. 먼저 본다.
      if (urDecoder.isError()) {
        urDecoder = null;
        clearProgress();
        fail("UR을 조립하지 못했다. 처음부터 다시 읽는다");
        return;
      }
      if (!urDecoder.isComplete()) {
        var p = urDecoder.estimatedPercentComplete();
        setProgress(p, Math.round(p * 100) + "%");
        setStatus(notice || "UR 조각을 읽는 중");
        return;
      }
      var dec = urDecoder;
      urDecoder = null;
      if (!dec.isSuccess()) {
        clearProgress();
        fail("UR을 조립하지 못했다. 처음부터 다시 읽는다");
        return;
      }
      try {
        var ur = dec.resultUR();
        var type = ur.type;
        var bytes = ur.decodeCBOR();
        if (!(bytes instanceof Uint8Array)) {
          throw new Error("bytes가 아니다");
        }
        finish(urPayload(type, new Uint8Array(bytes)));
      } catch (e3) {
        clearProgress();
        fail("서명본이 아닌 UR");
      }
    });
  }

  function handleBBQr(text) {
    var r = bbqr.add(text);
    if (r.status === "reject") {
      fail(r.message);
      return Promise.resolve();
    }
    if (r.status === "error") {
      clearProgress();
      fail(r.message);
      return Promise.resolve();
    }
    setProgress(r.count / r.total, r.count + " / " + r.total + "장");
    if (r.status === "progress") {
      setStatus("BBQr 조각을 읽는 중");
      return Promise.resolve();
    }
    var kind = bbqr.kind();
    return bbqr.bytes().then(function (bytes) {
      var s = bbqrPayload(kind, bytes);
      bbqr.reset();
      finish(s);
    }).catch(function (e) {
      bbqr.reset();
      clearProgress();
      fail(e.message);
    });
  }

  function handleText(text) {
    if (finished) {
      return Promise.resolve();
    }
    if (text.indexOf("B$") === 0) {
      return handleBBQr(text);
    }
    if (/^ur:/i.test(text)) {
      return handleUR(text);
    }
    var single = classifySingle(text);
    if (single === null) {
      fail("서명본이 아닌 QR");
      return Promise.resolve();
    }
    finish(single);
    return Promise.resolve();
  }

  function handleAll(list) {
    var p = Promise.resolve();
    list.forEach(function (t) {
      p = p.then(function () { return handleText(t); });
    });
    return p;
  }

  // 카메라
  function stopCamera() {
    if (scanTimer !== null) {
      window.clearInterval(scanTimer);
      scanTimer = null;
    }
    if (stream) {
      stream.getTracks().forEach(function (t) { t.stop(); });
      stream = null;
    }
    if (videoEl) {
      videoEl.srcObject = null;
      videoEl.hidden = true;
    }
    if (cameraBtn && cameraBtn.getAttribute("data-label")) {
      cameraBtn.textContent = cameraBtn.getAttribute("data-label");
    }
  }

  var opening = false;
  var closeRequested = false;

  // 프레임 하나를 읽는다. 처리 중이면 이 틱은 건너뛴다. 오류가 나면 카메라를 끄고 문구를 한 번만 보인다.
  function scanFrame() {
    if (scanBusy || !stream || finished || !videoEl.videoWidth) {
      return;
    }
    scanBusy = true;
    detect(videoEl, videoEl.videoWidth, videoEl.videoHeight).then(handleAll).catch(function (e) {
      stopCamera();
      fail(e && e.message ? e.message : ENGINE_FAIL);
    }).then(function () {
      scanBusy = false;
    });
  }

  function startCamera() {
    if (opening || stream) {
      return;
    }
    resetAssembly();
    opening = true;
    closeRequested = false;
    cameraBtn.disabled = true;
    setStatus("카메라를 여는 중");
    // 엔진부터 준비한다. 실패하면 카메라를 열지 않고 문구를 한 번만 보인다.
    getEngine().then(function () {
      return navigator.mediaDevices.getUserMedia({
        video: {facingMode: {ideal: "environment"}, width: {ideal: 1280}, height: {ideal: 720}},
        audio: false
      }).then(function (s) {
        return s;
      }, function () {
        throw new Error("카메라를 열지 못했다. 권한을 확인한다");
      });
    }, function () {
      throw new Error(ENGINE_FAIL);
    }).then(function (s) {
      opening = false;
      cameraBtn.disabled = false;
      if (closeRequested || document.hidden || finished) {
        s.getTracks().forEach(function (t) { t.stop(); });
        if (!finished) {
          setStatus("카메라를 껐다");
        }
        return;
      }
      stream = s;
      videoEl.srcObject = s;
      videoEl.hidden = false;
      var pl = videoEl.play();
      if (pl && pl.catch) {
        pl.catch(function () {});
      }
      if (!cameraBtn.getAttribute("data-label")) {
        cameraBtn.setAttribute("data-label", cameraBtn.textContent);
      }
      cameraBtn.textContent = "카메라 끄기";
      setStatus("QR을 카메라에 비춘다");
      if (scanTimer !== null) {
        window.clearInterval(scanTimer);
      }
      scanTimer = window.setInterval(scanFrame, FRAME_MS);
    }).catch(function (e) {
      opening = false;
      cameraBtn.disabled = false;
      if (!finished) {
        fail(e.message);
      }
    });
  }

  if (cameraBtn) {
    var cameraOk = window.isSecureContext && navigator.mediaDevices && navigator.mediaDevices.getUserMedia && videoEl;
    if (!cameraOk) {
      cameraBtn.disabled = true;
      if (noteEl) {
        noteEl.textContent = "카메라 스캔은 HTTPS 주소에서만 쓴다";
      }
    } else {
      cameraBtn.disabled = false;
      cameraBtn.addEventListener("click", function () {
        if (opening) {
          return;
        }
        if (stream) {
          closeRequested = true;
          stopCamera();
          setStatus("카메라를 껐다");
        } else {
          startCamera();
        }
      });
    }
  }

  document.addEventListener("visibilitychange", function () {
    if (document.hidden && opening) {
      closeRequested = true;
    }
    if (document.hidden && stream) {
      stopCamera();
      setStatus("화면을 벗어나 카메라를 껐다");
    }
  });

  // 그림 파일
  function loadBitmap(file) {
    if (window.createImageBitmap) {
      return window.createImageBitmap(file).then(function (bmp) {
        return {source: bmp, w: bmp.width, h: bmp.height, done: function () { if (bmp.close) { bmp.close(); } }};
      });
    }
    return new Promise(function (resolve, reject) {
      var url = URL.createObjectURL(file);
      var im = new Image();
      im.onload = function () {
        URL.revokeObjectURL(url);
        resolve({source: im, w: im.naturalWidth, h: im.naturalHeight, done: function () {}});
      };
      im.onerror = function () {
        URL.revokeObjectURL(url);
        reject(new Error("그림을 열지 못했다"));
      };
      im.src = url;
    });
  }

  function readFile(file) {
    if (TYPES.indexOf(file.type) < 0) {
      fail(file.name + ": PNG, JPEG, WebP만 읽는다");
      return Promise.resolve();
    }
    if (file.size > MAX_BYTES) {
      fail(file.name + ": 5MB를 넘어 건너뛴다");
      return Promise.resolve();
    }
    return loadBitmap(file).then(function (img) {
      if (img.w > MAX_SIDE || img.h > MAX_SIDE) {
        img.done();
        fail(file.name + ": 가로세로 4096픽셀을 넘어 건너뛴다");
        return;
      }
      return detect(img.source, img.w, img.h).then(function (list) {
        img.done();
        if (list.length === 0) {
          fail(file.name + ": QR을 찾지 못했다");
          return;
        }
        return handleAll(list);
      }, function (e) {
        img.done();
        throw e;
      });
    }).catch(function (e) {
      fail(file.name + ": " + e.message);
    });
  }

  if (imagesEl) {
    imagesEl.addEventListener("change", function () {
      var files = Array.prototype.slice.call(imagesEl.files || []);
      if (finished) {
        resetAssembly();
      }
      var p = Promise.resolve();
      files.forEach(function (f) {
        p = p.then(function () {
          return finished ? undefined : readFile(f);
        });
      });
      p.then(function () {
        imagesEl.value = "";
      });
    });
  }
})();
