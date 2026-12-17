// FlowShelf – small progressive enhancements. Every feature here has a
// working no-JavaScript fallback in the HTML.
//
// Buttons are set up on load and again for content HTMX puts on the page
// (boosted links swap the body), each only once.
(function () {
  if (!navigator.clipboard) return;

  // Shows the result on the button for a moment.
  function flash(button, label, text) {
    label.textContent = text;
    setTimeout(function () { label.textContent = button.getAttribute("data-label"); }, 2000);
  }

  // Copy link: a button with data-copy-target="<input id>" copies that
  // input's value.
  function copyTarget(button) {
    var source = document.getElementById(button.getAttribute("data-copy-target"));
    if (!source) return;
    button.setAttribute("data-label", button.textContent);
    button.hidden = false;
    button.addEventListener("click", function () {
      navigator.clipboard.writeText(source.value).then(function () { flash(button, button, "Copied"); });
    });
  }

  // Copy text: a button with data-copy-url copies what that address sends
  // (a text content of an entry). The text is fetched on the click, so the
  // page stays small however long it is.
  function copyURL(button) {
    var label = button.querySelector(".copy-label") || button;
    button.setAttribute("data-label", label.textContent);
    button.hidden = false;
    button.addEventListener("click", function () {
      var url = button.getAttribute("data-copy-url");
      var text = fetch(url, { credentials: "same-origin" }).then(function (response) {
        if (!response.ok) throw new Error("status " + response.status);
        return response.text();
      });
      var copied;
      if (window.ClipboardItem && navigator.clipboard.write) {
        // Safari only copies within the click; a ClipboardItem may wait
        // for its content.
        copied = navigator.clipboard.write([new ClipboardItem({
          "text/plain": text.then(function (t) { return new Blob([t], { type: "text/plain" }); })
        })]);
      } else {
        copied = text.then(function (t) { return navigator.clipboard.writeText(t); });
      }
      copied.then(function () { flash(button, label, "Copied"); },
        function () { flash(button, label, "Could not copy. Use the download."); });
    });
  }

  function setUp(root) {
    root.querySelectorAll("[data-copy-target]:not([data-ready])").forEach(function (button) {
      button.setAttribute("data-ready", "");
      copyTarget(button);
    });
    root.querySelectorAll("[data-copy-url]:not([data-ready])").forEach(function (button) {
      button.setAttribute("data-ready", "");
      copyURL(button);
    });
  }

  setUp(document);
  document.addEventListener("htmx:load", function (event) { setUp(event.detail.elt.parentNode || document); });
})();
