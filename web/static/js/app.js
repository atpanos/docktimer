// Docktimer frontend helpers: CSRF header injection for HTMX, toast messages
// and a small confirm handler for destructive plain forms.
(function () {
  "use strict";

  function csrfToken() {
    var meta = document.querySelector('meta[name="csrf-token"]');
    return meta ? meta.getAttribute("content") : "";
  }

  document.addEventListener("htmx:configRequest", function (event) {
    var token = csrfToken();
    if (token && event.detail && event.detail.headers) {
      event.detail.headers["X-CSRF-Token"] = token;
    }
  });

  function toast(message, type) {
    var root = document.getElementById("toast-root");
    if (!root || !message) return;
    var el = document.createElement("div");
    el.className = "toast toast-" + (type === "error" ? "error" : "success");
    el.setAttribute("role", "status");
    el.textContent = message;
    root.appendChild(el);
    window.setTimeout(function () {
      el.style.opacity = "0";
      el.style.transition = "opacity 200ms ease";
      window.setTimeout(function () { el.remove(); }, 220);
    }, 5000);
  }

  document.body.addEventListener("toast", function (event) {
    var detail = event.detail || {};
    toast(detail.message, detail.type);
  });

  document.addEventListener("submit", function (event) {
    var form = event.target;
    if (!form || !form.dataset || !form.dataset.confirm) return;
    if (!window.confirm(form.dataset.confirm)) {
      event.preventDefault();
    }
  });

  // Track in-flight container actions so the 10-second table poll cannot
  // replace the table (and the action's response target) before it finishes.
  var pendingActions = 0;

  function isActionButton(elt) {
    return elt && elt.matches && elt.matches('button[hx-post*="/containers/"]');
  }

  document.addEventListener("htmx:beforeRequest", function (event) {
    var detail = event.detail || {};
    var elt = detail.elt;
    if (isActionButton(elt)) {
      if (!detail.xhr) return;
      pendingActions += 1;
      // Track the request, not the button: the response replaces the table
      // and detaches the button before htmx fires afterRequest.
      detail.xhr.dtPendingAction = true;
      detail.xhr.dtActionButton = elt;
      elt.setAttribute("aria-busy", "true");
      return;
    }
    // Do not start a poll while a container action is still running.
    if (elt && elt.id === "container-table" && pendingActions > 0) {
      event.preventDefault();
    }
  });

  document.addEventListener("htmx:beforeSwap", function (event) {
    var detail = event.detail || {};
    var path = detail.pathInfo && detail.pathInfo.requestPath;
    // On htmx:beforeSwap, detail.elt is the swap target (the table), not the
    // request source. Suppress only the in-flight poll response; the action
    // response must still update the table and deliver its toast.
    if (path === "/containers/table" && pendingActions > 0) {
      detail.shouldSwap = false;
    }
  });

  document.addEventListener("htmx:afterRequest", function (event) {
    var detail = event.detail || {};
    var xhr = detail.xhr;
    if (!xhr || !xhr.dtPendingAction) return;
    xhr.dtPendingAction = false;
    // The button may have been replaced with the table; only clear the busy
    // state if that exact element is still in the document.
    if (xhr.dtActionButton && xhr.dtActionButton.isConnected) {
      xhr.dtActionButton.removeAttribute("aria-busy");
    }
    xhr.dtActionButton = null;
    pendingActions = Math.max(0, pendingActions - 1);
  });

  function initTimezonePicker(root) {
    var select = root.querySelector("select");
    var search = root.querySelector('input[type="search"]');
    if (!select || !search) return;

    var groups = [];
    Array.prototype.forEach.call(select.querySelectorAll("optgroup"), function (group) {
      var zones = [];
      Array.prototype.forEach.call(group.querySelectorAll("option"), function (option) {
        zones.push({ value: option.value, label: option.textContent });
      });
      groups.push({ area: group.getAttribute("label") || "", zones: zones });
    });
    if (!groups.length) return;
    search.hidden = false;

    var timer = 0;

    function render(query) {
      var selected = select.value;
      var needle = query.trim().toLowerCase().replace(/\s+/g, "_");
      while (select.firstChild) select.removeChild(select.firstChild);
      groups.forEach(function (group) {
        var matches = group.zones.filter(function (zone) {
          if (zone.value === selected) return true;
          return !needle || zone.value.toLowerCase().indexOf(needle) !== -1;
        });
        if (!matches.length) return;
        var optgroup = document.createElement("optgroup");
        optgroup.label = group.area;
        matches.forEach(function (zone) {
          var option = document.createElement("option");
          option.value = zone.value;
          option.textContent = zone.label;
          if (zone.value === selected) option.selected = true;
          optgroup.appendChild(option);
        });
        select.appendChild(optgroup);
      });
    }

    search.addEventListener("input", function () {
      window.clearTimeout(timer);
      timer = window.setTimeout(function () { render(search.value); }, 100);
    });
  }

  function initTimezonePickers() {
    Array.prototype.forEach.call(
      document.querySelectorAll("[data-timezone-picker]"),
      initTimezonePicker
    );
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", initTimezonePickers);
  } else {
    initTimezonePickers();
  }
})();
