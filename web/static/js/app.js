// 확인 창: data-confirm이 있는 폼은 보내기 전에 사용자에게 묻고, 취소하면 보내지 않는다.
document.addEventListener("submit", function (e) {
  var f = e.target;
  if (f && f.matches && f.matches("form[data-confirm]")) {
    if (!window.confirm(f.getAttribute("data-confirm"))) {
      e.preventDefault();
    }
  }
});
