// 금액 단위(BTC 또는 sats)를 그리기 전에 정한다. 대시보드의 스위치가 이 값을 바꾼다.
(function () {
  let unit = "btc";
  try {
    if (localStorage.getItem("watchdog-unit") === "sats") unit = "sats";
  } catch (e) {}
  document.documentElement.setAttribute("data-unit", unit);
})();
