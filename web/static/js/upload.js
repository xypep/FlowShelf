// FlowShelf – uploads for the entry form (dropzones).
//
// Files are sent in pieces with the tus protocol (see internal/web/uploads.go):
// a broken connection continues where it stopped, and a file that is chosen
// again after the page was closed picks up its earlier upload. A finished
// upload is added to the form as a hidden field; saving the form attaches it
// to the entry.
//
// A form can have several dropzones: one for the files of the entry, one for
// its pictures (data-purpose="image", hidden field "image"). They share one
// queue, so only one upload runs at a time.
//
// A dropzone marked data-paste also takes pictures pasted anywhere on the
// page (Ctrl+V after a screenshot). Pasting text into a field stays as it is.
//
// The script is loaded with the form and runs again when HTMX re-renders the
// form, so it sets up every dropzone only once.
(function () {
  "use strict";

  var CHUNK = 8 * 1024 * 1024;   // bytes per request
  var MAX_RETRIES = 8;           // consecutive failures before giving up
  var STORE_PREFIX = "flowshelf-upload:";

  if (!window.XMLHttpRequest || !window.File || !File.prototype.slice) return;
  var zones = document.querySelectorAll("[data-dropzone]:not([data-ready])");
  if (!zones.length) return;

  var queue = [];      // uploads waiting for their turn
  var current = null;  // the upload being sent
  var open = 0;        // uploads that are not finished, failed or removed
  var places = [];     // the dropzones this run set up

  // A place is one dropzone with what belongs to it.
  function Place(zone) {
    this.zone = zone;
    this.form = zone.closest("form");
    this.list = document.getElementById(zone.getAttribute("data-list"));
    this.picker = zone.querySelector("input[type=file]");
    this.status = document.getElementById(zone.getAttribute("data-status"));
    this.endpoint = zone.getAttribute("data-endpoint");
    this.rulesId = zone.getAttribute("data-rules");
    this.field = zone.getAttribute("data-field") || "upload";
    this.purpose = zone.getAttribute("data-purpose") || "";
    this.noun = zone.getAttribute("data-noun") || "file";
    this.open = 0; // open uploads of this place
  }

  // The size limit can depend on the chosen category; the server replaces
  // the element that carries it when the category changes.
  Place.prototype.sizeLimit = function () {
    var rules = document.getElementById(this.rulesId);
    return {
      bytes: rules ? Number(rules.getAttribute("data-max-bytes")) : Infinity,
      label: rules ? rules.getAttribute("data-max-label") : ""
    };
  };

  Place.prototype.chosenCategory = function () {
    var field = this.form.elements.namedItem("category");
    return field && /^[0-9]+$/.test(field.value) ? field.value : "";
  };

  function csrfToken() {
    try {
      return JSON.parse(document.body.getAttribute("hx-headers"))["X-CSRF-Token"];
    } catch (e) {
      return "";
    }
  }

  function formatBytes(n) {
    var units = ["B", "KB", "MB", "GB", "TB"];
    var i = 0;
    while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
    // Same rounding as the server: one decimal below 100, none above.
    return (i === 0 || n >= 100 ? n.toFixed(0) : n.toFixed(1).replace(/\.0$/, "")) + " " + units[i];
  }

  function base64(text) {
    var bytes = new TextEncoder().encode(text);
    var binary = "";
    for (var i = 0; i < bytes.length; i++) binary += String.fromCharCode(bytes[i]);
    return btoa(binary);
  }

  function remember(key, url) {
    try {
      if (url) localStorage.setItem(key, url); else localStorage.removeItem(key);
    } catch (e) { /* storage is optional */ }
  }

  function recall(key) {
    try { return localStorage.getItem(key); } catch (e) { return null; }
  }

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text) node.textContent = text;
    return node;
  }

  // The save buttons wait for running uploads: a form sent too early would
  // lose what is still on its way.
  function updateForm() {
    var busy = open > 0;
    places.forEach(function (place) {
      place.form.querySelectorAll(".entry-actions button[type=submit]").forEach(function (button) {
        if (busy) {
          button.setAttribute("data-upload-wait", "");
          button.disabled = true;
        } else if (button.hasAttribute("data-upload-wait")) {
          button.removeAttribute("data-upload-wait");
          button.disabled = false;
        }
      });
      if (place.status) {
        place.status.textContent = place.open > 0 ? "Uploading " + place.noun + "s. You can save when they are done." : "";
      }
    });
  }

  window.addEventListener("beforeunload", function (event) {
    if (open > 0) {
      event.preventDefault();
      event.returnValue = "";
    }
  });

  // ---- One upload -----------------------------------------------------------

  function Upload(place, file) {
    this.place = place;
    this.file = file;
    // A picture and a file are different uploads, even of the same content.
    this.key = STORE_PREFIX + (place.purpose ? place.purpose + ":" : "") + [file.name, file.size, file.lastModified].join("|");
    this.url = null;
    this.offset = 0;
    this.failures = 0;
    this.xhr = null;
    this.timer = null;
    this.state = "waiting"; // waiting, sending, done, failed, removed
    this.buildRow();
  }

  Upload.prototype.buildRow = function () {
    var self = this;
    this.row = el("li", "file-row");
    var main = el("div", "file-row-main");
    main.appendChild(el("span", "file-name", this.file.name));
    this.note = el("span", "file-note", formatBytes(this.file.size) + " · Waiting");
    main.appendChild(this.note);
    this.bar = el("progress", "file-progress");
    this.bar.max = Math.max(this.file.size, 1);
    this.bar.value = 0;
    this.bar.setAttribute("aria-label", "Upload progress of " + this.file.name);
    main.appendChild(this.bar);
    this.row.appendChild(main);
    this.button = el("button", "btn btn-secondary btn-sm", "Cancel upload");
    this.button.type = "button";
    this.button.addEventListener("click", function () { self.remove(); });
    this.row.appendChild(this.button);
    this.place.list.appendChild(this.row);
    this.place.list.hidden = false;
  };

  Upload.prototype.progress = function (sent) {
    this.bar.value = Math.min(sent, this.bar.max);
    var percent = this.file.size ? Math.floor((sent / this.file.size) * 100) : 100;
    this.note.textContent = formatBytes(sent) + " of " + formatBytes(this.file.size) + " · " + percent + "%";
  };

  Upload.prototype.request = function (method, url, headers, body, onProgress, done) {
    var self = this;
    var xhr = new XMLHttpRequest();
    this.xhr = xhr;
    xhr.open(method, url, true);
    xhr.setRequestHeader("Tus-Resumable", "1.0.0");
    xhr.setRequestHeader("X-CSRF-Token", csrfToken());
    Object.keys(headers || {}).forEach(function (name) { xhr.setRequestHeader(name, headers[name]); });
    if (onProgress) xhr.upload.onprogress = function (event) { onProgress(event.loaded); };
    xhr.onload = function () { self.xhr = null; done(xhr.status, xhr); };
    xhr.onerror = xhr.ontimeout = function () { self.xhr = null; done(0, xhr); };
    xhr.onabort = function () { self.xhr = null; };
    xhr.send(body || null);
  };

  Upload.prototype.start = function () {
    var self = this;
    this.state = "sending";
    var limit = this.place.sizeLimit();
    if (this.file.size > limit.bytes) {
      this.fail("Larger than the limit of " + limit.label + " per " + this.place.noun + ".");
      return;
    }
    var earlier = recall(this.key);
    if (earlier) {
      // The same file was started before: continue it if it still exists.
      this.url = earlier;
      this.resync(function () { self.url = null; remember(self.key, null); self.create(); });
    } else {
      this.create();
    }
  };

  Upload.prototype.create = function () {
    var self = this;
    this.offset = 0;
    var metadata = "filename " + base64(this.file.name);
    var category = this.place.chosenCategory();
    // Pictures have rules of their own; the category is about files.
    if (this.place.purpose) metadata += ",purpose " + base64(this.place.purpose);
    else if (category) metadata += ",category " + base64(category);
    this.request("POST", this.place.endpoint, {
      "Upload-Length": String(this.file.size),
      "Upload-Metadata": metadata
    }, null, null, function (code, xhr) {
      if (self.state !== "sending") return;
      if (code === 201) {
        self.url = xhr.getResponseHeader("Location");
        self.failures = 0;
        remember(self.key, self.url);
        self.offset = Number(xhr.getResponseHeader("Upload-Offset")) || 0;
        self.next();
      } else {
        self.problem(code, function () { self.create(); }, xhr);
      }
    });
  };

  // resync asks the server how much has arrived and continues from there.
  Upload.prototype.resync = function (gone) {
    var self = this;
    this.request("HEAD", this.url, {}, null, null, function (code, xhr) {
      if (self.state !== "sending") return;
      if (code === 200) {
        self.failures = 0;
        self.offset = Number(xhr.getResponseHeader("Upload-Offset")) || 0;
        self.next();
      } else if (code === 404 && gone) {
        gone();
      } else {
        self.problem(code, function () { self.resync(gone); });
      }
    });
  };

  Upload.prototype.next = function () {
    var self = this;
    this.progress(this.offset);
    if (this.offset >= this.file.size) {
      this.finish();
      return;
    }
    var from = this.offset;
    var piece = this.file.slice(from, Math.min(from + CHUNK, this.file.size));
    this.request("PATCH", this.url, {
      "Content-Type": "application/offset+octet-stream",
      "Upload-Offset": String(from)
    }, piece, function (loaded) { self.progress(from + loaded); }, function (code, xhr) {
      if (self.state !== "sending") return;
      if (code === 204) {
        self.failures = 0;
        self.offset = Number(xhr.getResponseHeader("Upload-Offset"));
        self.next();
      } else if (code === 409) {
        // The server is somewhere else than we thought: ask and continue.
        self.resync(null);
      } else {
        self.problem(code, function () { self.resync(function () { self.restart(); }); }, xhr);
      }
    });
  };

  // restart begins anew when the server no longer knows the upload.
  Upload.prototype.restart = function () {
    remember(this.key, null);
    this.url = null;
    this.create();
  };

  // problem decides between trying again and giving up.
  // xhr is given where the server may explain a refusal (size, file type,
  // storage, not a picture): its text is shown as it is.
  Upload.prototype.problem = function (code, retry, xhr) {
    var self = this;
    if (code === 401 || code === 403) return this.fail("You are signed out or may not upload. Sign in and add the " + this.place.noun + " again.");
    if (code === 413 || code === 415) {
      var reason = xhr && xhr.responseText ? xhr.responseText.trim() : "";
      return this.fail(reason || "This " + this.place.noun + " cannot be uploaded here.");
    }
    if (code === 404) return this.restart();
    if (code === 429 && this.failures === 0) this.note.textContent = "Too many uploads at once · Waiting";
    this.failures++;
    if (this.failures > MAX_RETRIES) return this.fail("The connection keeps failing. Check it and add the " + this.place.noun + " again to continue.");
    var wait = Math.min(1000 * Math.pow(2, this.failures - 1), 30000);
    if (code !== 429) this.note.textContent = "Connection lost · Trying again";
    this.timer = setTimeout(function () {
      self.timer = null;
      if (self.state === "sending") retry();
    }, wait);
  };

  Upload.prototype.finish = function () {
    this.state = "done";
    remember(this.key, null);
    var id = this.url.slice(this.url.lastIndexOf("/") + 1);
    var field = el("input");
    field.type = "hidden";
    field.name = this.place.field;
    field.value = id;
    this.row.appendChild(field);
    this.row.classList.add("file-row-done");
    this.bar.remove();
    this.note.textContent = formatBytes(this.file.size) + " · Uploaded";
    this.button.textContent = "Remove " + this.place.noun;
    settle(this);
  };

  Upload.prototype.fail = function (message) {
    this.state = "failed";
    this.row.classList.add("file-row-failed");
    this.bar.remove();
    this.note.textContent = message;
    this.button.textContent = "Remove " + this.place.noun;
    settle(this);
  };

  // remove cancels a running upload or takes a finished one out of the form.
  Upload.prototype.remove = function () {
    var was = this.state;
    this.state = "removed";
    if (this.timer) clearTimeout(this.timer);
    if (this.xhr) this.xhr.abort();
    if (this.url) deleteUpload(this.url);
    remember(this.key, null);
    this.row.remove();
    var waiting = queue.indexOf(this);
    if (waiting >= 0) queue.splice(waiting, 1);
    if (was === "waiting" || was === "sending") settle(this);
    if (!this.place.list.children.length) this.place.list.hidden = true;
  };

  function deleteUpload(url) {
    var xhr = new XMLHttpRequest();
    xhr.open("DELETE", url, true);
    xhr.setRequestHeader("Tus-Resumable", "1.0.0");
    xhr.setRequestHeader("X-CSRF-Token", csrfToken());
    xhr.send(null);
  }

  // settle is called once per upload when it stops being open.
  function settle(upload) {
    open--;
    upload.place.open--;
    if (current === upload) current = null;
    updateForm();
    pump();
  }

  // One file at a time: several at once would only share the same line.
  function pump() {
    if (current || !queue.length) return;
    current = queue.shift();
    current.start();
  }

  function add(place, files) {
    Array.prototype.forEach.call(files, function (file) {
      open++;
      place.open++;
      queue.push(new Upload(place, file));
    });
    updateForm();
    pump();
  }

  // ---- Wiring ---------------------------------------------------------------

  function setUp(zone) {
    var place = new Place(zone);
    if (!place.form || !place.list || !place.picker) return;
    zone.setAttribute("data-ready", "");
    zone.hidden = false;
    // On Apple devices the paste shortcut is Command+V.
    var key = zone.querySelector(".dropzone-paste kbd");
    if (key && /Mac|iPhone|iPad/.test(navigator.platform || "")) key.textContent = "⌘";
    places.push(place);

    place.picker.addEventListener("change", function () {
      add(place, place.picker.files);
      place.picker.value = ""; // the same file can be chosen again later
    });

    ["dragenter", "dragover"].forEach(function (name) {
      zone.addEventListener(name, function (event) {
        event.preventDefault();
        zone.classList.add("dropzone-over");
      });
    });
    ["dragleave", "drop"].forEach(function (name) {
      zone.addEventListener(name, function (event) {
        event.preventDefault();
        zone.classList.remove("dropzone-over");
      });
    });
    zone.addEventListener("drop", function (event) {
      if (event.dataTransfer && event.dataTransfer.files.length) add(place, event.dataTransfer.files);
    });

    // Finished uploads the server rendered (the form came back with problems).
    place.list.querySelectorAll("[data-upload-remove]").forEach(function (button) {
      button.hidden = false;
      button.addEventListener("click", function () {
        deleteUpload(place.endpoint + "/" + button.getAttribute("data-upload-remove"));
        button.closest("li").remove();
        if (!place.list.children.length) place.list.hidden = true;
      });
    });
  }

  Array.prototype.forEach.call(zones, setUp);

  // ---- Pasting a picture ----------------------------------------------------

  var PICTURE_TYPES = ["image/jpeg", "image/png", "image/webp", "image/gif", "image/avif"];

  function pastePlace() {
    for (var i = 0; i < places.length; i++) {
      if (places[i].zone.hasAttribute("data-paste") && places[i].zone.isConnected) return places[i];
    }
    return null;
  }

  // A field that takes typed text: pasting there is for the field, unless
  // the clipboard holds nothing but a picture.
  function isTextField(node) {
    if (!node || !node.tagName) return false;
    if (node.isContentEditable || node.tagName === "TEXTAREA") return true;
    return node.tagName === "INPUT" && !/^(button|checkbox|radio|file|submit|reset|image|range|color|hidden)$/.test(node.type);
  }

  function pastedPictures(data) {
    var found = [];
    var files = data.files && data.files.length ? data.files : [];
    if (!files.length && data.items) {
      files = [];
      Array.prototype.forEach.call(data.items, function (item) {
        if (item.kind === "file") { var f = item.getAsFile(); if (f) files.push(f); }
      });
    }
    Array.prototype.forEach.call(files, function (file) {
      if (PICTURE_TYPES.indexOf(file.type) < 0) return;
      // Pasted pictures are all called "image.png"; give each its own name.
      var stamp = new Date().toISOString().slice(0, 19).replace("T", " ").replace(/:/g, ".");
      var name = "Screenshot " + stamp + (found.length ? " (" + (found.length + 1) + ")" : "") + "." + file.type.slice(6).replace("jpeg", "jpg");
      found.push(new File([file], name, { type: file.type, lastModified: Date.now() }));
    });
    return found;
  }

  // One listener per page; each run of this script (HTMX re-renders the
  // form) points it at the dropzones of that run.
  if (!window.__flowshelfPaste) {
    document.addEventListener("paste", function (event) { window.__flowshelfPaste(event); });
  }
  window.__flowshelfPaste = function (event) {
    var place = pastePlace();
    var data = event.clipboardData;
    if (!place || !data) return;
    var types = Array.prototype.slice.call(data.types || []);
    if (isTextField(event.target) && types.indexOf("text/plain") >= 0) return;
    var pictures = pastedPictures(data);
    if (!pictures.length) return;
    event.preventDefault();
    add(place, pictures);
  };
})();
