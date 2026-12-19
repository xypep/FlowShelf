// FlowShelf – smart import: select a part of the pasted text, then press
// the button of a field to send the selection there. Without JavaScript
// the server's suggestions and the normal form do the same job.
//
// Loaded with the page and again when HTMX renders it anew; the buttons
// are set up once per page.
(function () {
  "use strict";
  var tools = document.querySelector("[data-smart-tools]");
  if (!tools || tools.hasAttribute("data-ready")) return;
  tools.setAttribute("data-ready", "");
  tools.hidden = false;
  // The buttons come hidden, also when a new category brings new ones.
  function show() {
    tools.querySelectorAll("[data-smart-to][hidden]").forEach(function (b) { b.hidden = false; });
  }
  show();
  document.addEventListener("htmx:load", show);
  var status = tools.querySelector("[data-smart-status]");

  // The selection: in the read text (with its range, to mark it) or in
  // the text area.
  function selection() {
    var view = document.querySelector("[data-smart-text]"), sel = window.getSelection();
    if (view && sel.rangeCount && !sel.isCollapsed && view.contains(sel.anchorNode) && view.contains(sel.focusNode)) {
      return { text: sel.toString().trim(), range: sel.getRangeAt(0) };
    }
    var area = document.getElementById("f-source-text");
    if (area && area.selectionEnd > area.selectionStart) {
      return { text: area.value.slice(area.selectionStart, area.selectionEnd).trim() };
    }
    return null;
  }

  // put writes text into a field: a choice of a select by its label,
  // added to description and tags, in place of the value elsewhere.
  function put(field, text) {
    if (field.tagName === "SELECT") {
      var wanted = text.toLowerCase(), options = Array.prototype.filter.call(field.options, function (o) { return o.value; });
      var option = options.filter(function (o) { return o.text.toLowerCase() === wanted; })[0] ||
        options.filter(function (o) { return wanted.indexOf(o.text.toLowerCase()) >= 0; })[0];
      if (!option) return false;
      field.value = option.value;
    } else if ((field.id === "f-description" || field.id === "f-tags") && field.value.trim()) {
      field.value += (field.id === "f-tags" ? ", " : "\n\n") + text;
    } else {
      field.value = text;
    }
    return true;
  }

  // Pressing a button must not take the selection away.
  tools.addEventListener("mousedown", function (event) {
    if (event.target.closest("[data-smart-to]")) event.preventDefault();
  });
  tools.addEventListener("click", function (event) {
    var button = event.target.closest("[data-smart-to]");
    if (!button) return;
    var chosen = selection(), label = button.textContent.trim();
    var field = document.getElementById(button.getAttribute("data-smart-to"));
    if (!chosen || !chosen.text) { status.textContent = "Select a part of the text first."; return; }
    if (!field || !put(field, chosen.text)) { status.textContent = "No choice of “" + label + "” matches the selection."; return; }
    if (chosen.range) {
      var mark = document.createElement("mark");
      mark.title = "Taken into " + label;
      try { chosen.range.surroundContents(mark); } catch (e) { /* crosses another mark: stays unmarked */ }
      window.getSelection().removeAllRanges();
    }
    status.textContent = "Added to " + label + ".";
  });
})();
