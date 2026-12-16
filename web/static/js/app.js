// FlowShelf – small progressive enhancements. Every feature here has a
// working no-JavaScript fallback in the HTML.

// Copy link: a button with data-copy-target="<input id>" copies that input's
// value. The button is rendered hidden and only shown when copying can work.
(function () {
  if (!navigator.clipboard) return;
  document.querySelectorAll("[data-copy-target]").forEach(function (button) {
    var source = document.getElementById(button.getAttribute("data-copy-target"));
    if (!source) return;
    var label = button.textContent;
    button.hidden = false;
    button.addEventListener("click", function () {
      navigator.clipboard.writeText(source.value).then(function () {
        button.textContent = "Copied";
        setTimeout(function () { button.textContent = label; }, 2000);
      });
    });
  });
})();
