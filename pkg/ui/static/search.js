// The search palette (pkg/ui's search.html and search.go, #493): served
// from /ui/r/<release>/search.js under script-src 'self'. Without it the
// header's Search is a link to the results page the server draws (GET
// /?find=). With it:
//
// - Search is a button that opens the palette, a modal dialog; Ctrl or
//   Cmd K opens it anywhere, and "/" too when the focus is in no field;
// - typing redraws its results, debounced, from /ui/landing/search, whose
//   answer for a visitor's file is the worker's: no request carries the
//   query or a row; the count is said once, in a live region, as each
//   answer lands;
// - the input is a combobox: Up and Down move the highlighted result
//   (aria-activedescendant), Home and End go to the first and the last,
//   Enter opens it (with none highlighted, the results page), and a
//   result is a link, so a press opens it too;
// - Escape, Close or a press outside closes it, and the focus goes back
//   where it was: the button, or what had it when a key opened it;
// - a result on this page (Fix first, one of its fixes) closes the
//   palette, then brings that into view and focuses it, as a load of the
//   page at that fragment does; the Ask for the API opens Developers, a
//   popover, the same way.
"use strict";

(() => {
  // A fragment of the Fix first list takes the focus when the page
  // opens at it or moves to it: the palette's Ask and Fix land there. A
  // popover's (Developers) opens, its Close taking the focus.
  const focusFragment = () => {
    const id = decodeURIComponent(location.hash.slice(1));
    const el = id && document.getElementById(id);
    if (el && el.matches("[popover]") && typeof el.showPopover === "function") {
      if (!el.matches(":popover-open")) el.showPopover();
      return;
    }
    if (!el || !(el.id === "fix-first" || el.closest("#fix-first"))) return;
    el.scrollIntoView({ block: "start" });
    el.focus({ preventScroll: true });
  };
  focusFragment();
  addEventListener("hashchange", focusFragment);

  const dialog = document.getElementById("palette");
  const button = document.querySelector("a.search-btn");
  if (!dialog || !button || typeof dialog.showModal !== "function") return;
  const input = document.getElementById("palette-q");
  const out = document.getElementById("palette-results");
  const status = document.getElementById("palette-status");
  const frag = dialog.dataset.frag;

  // The link becomes the palette's button; its shortcut shows.
  const mac = /Mac|iPhone|iPad/.test(navigator.platform);
  button.setAttribute("role", "button");
  button.setAttribute("aria-haspopup", "dialog");
  button.setAttribute("aria-controls", "palette");
  button.setAttribute("aria-keyshortcuts", "Control+K Meta+K /");
  const kbd = button.querySelector("kbd");
  if (kbd) {
    kbd.textContent = mac ? "⌘K" : "Ctrl K";
    kbd.hidden = false;
  }

  let active = -1;
  let pending = null;
  let asked = null;
  let back = null;
  // then runs once the palette has closed, in place of giving the focus
  // back: a result on this page takes it.
  let then = null;
  const options = () => [...out.querySelectorAll("[role=option]")];
  // setActive highlights option i, none for -1.
  const setActive = (i) => {
    const opts = options();
    for (const o of opts) {
      o.classList.remove("active");
      o.setAttribute("aria-selected", "false");
    }
    active = i >= 0 && i < opts.length ? i : -1;
    if (active < 0) {
      input.removeAttribute("aria-activedescendant");
      return;
    }
    const o = opts[active];
    o.classList.add("active");
    o.setAttribute("aria-selected", "true");
    input.setAttribute("aria-activedescendant", o.id);
    o.scrollIntoView({ block: "nearest" });
  };
  // run asks for the results of what the box holds, once each: an
  // answer that lands after a newer question is dropped.
  const run = () => {
    const q = input.value.trim();
    if (q === asked && out.firstElementChild) return;
    asked = q;
    if (pending) pending.abort();
    const ctl = new AbortController();
    pending = ctl;
    dialog.setAttribute("aria-busy", "true");
    fetch(frag + "&" + new URLSearchParams({ find: q }), { signal: ctl.signal })
      .then((r) => (r.ok ? r.text() : Promise.reject(new Error("HTTP " + r.status))))
      .then((html) => {
        if (pending !== ctl) return;
        out.innerHTML = html;
        const n = options().length;
        // The box controls the listbox while there is one to point at.
        input.setAttribute("aria-expanded", n > 0 ? "true" : "false");
        if (n > 0) input.setAttribute("aria-controls", "palette-list");
        else input.removeAttribute("aria-controls");
        setActive(q === "" ? -1 : 0);
        const says = out.firstElementChild ? out.firstElementChild.dataset.says : "";
        status.textContent = says || "";
      })
      .catch((err) => {
        if (err.name === "AbortError") return;
        out.innerHTML = "";
        input.setAttribute("aria-expanded", "false");
        input.removeAttribute("aria-controls");
        status.textContent = "The search could not answer: " + err.message + ".";
      })
      .finally(() => {
        if (pending === ctl) {
          pending = null;
          dialog.removeAttribute("aria-busy");
        }
      });
  };
  let timer = 0;
  input.addEventListener("input", () => {
    clearTimeout(timer);
    timer = setTimeout(run, 160);
  });

  const open = () => {
    if (dialog.open) return;
    back = document.activeElement && document.activeElement !== document.body ? document.activeElement : button;
    dialog.showModal();
    button.setAttribute("aria-expanded", "true");
    input.focus();
    input.select();
    run();
  };
  const close = () => {
    if (dialog.open) dialog.close();
  };
  dialog.addEventListener("close", () => {
    button.setAttribute("aria-expanded", "false");
    const to = back && document.contains(back) ? back : button;
    back = null;
    if (then) {
      const f = then;
      then = null;
      f();
      return;
    }
    to.focus();
  });
  button.setAttribute("aria-expanded", "false");
  button.addEventListener("click", (e) => {
    e.preventDefault();
    open();
  });
  // A link with role button opens on Space, as a button does.
  button.addEventListener("keydown", (e) => {
    if (e.key === " ") {
      e.preventDefault();
      open();
    }
  });
  dialog.querySelector(".palette-close").addEventListener("click", close);
  // A press on the backdrop, outside the dialog's box, closes it.
  dialog.addEventListener("click", (e) => {
    if (e.target !== dialog) return;
    const r = dialog.getBoundingClientRect();
    if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) close();
  });

  document.addEventListener("keydown", (e) => {
    if (e.defaultPrevented || e.isComposing) return;
    if ((e.key === "k" || e.key === "K") && (e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey) {
      e.preventDefault();
      if (dialog.open) input.focus();
      else open();
      return;
    }
    if (e.key !== "/" || e.metaKey || e.ctrlKey || e.altKey || dialog.open) return;
    const t = e.target;
    if (t.closest && t.closest("input, textarea, select, [contenteditable=''], [contenteditable=true]")) return;
    e.preventDefault();
    open();
  });

  // choose opens option o: an example fills the box; a result on this
  // page closes the palette and focuses it; any other is a load.
  const choose = (o) => {
    if (o.dataset.fill) {
      input.value = o.dataset.fill;
      input.focus();
      run();
      return;
    }
    const to = new URL(o.href, location.href);
    if (to.pathname === location.pathname && to.search === location.search && to.hash) {
      // The close event, a task after the close, would give the focus
      // back to the opener: the result takes it then.
      then = () => {
        if (location.hash === to.hash) focusFragment();
        else location.hash = to.hash;
      };
      close();
      return;
    }
    location.assign(to.href);
  };
  input.addEventListener("keydown", (e) => {
    const n = options().length;
    switch (e.key) {
      case "ArrowDown":
        e.preventDefault();
        if (n) setActive((active + 1) % n);
        break;
      case "ArrowUp":
        e.preventDefault();
        if (n) setActive(active <= 0 ? n - 1 : active - 1);
        break;
      case "Home":
      case "End":
        if (!n || active < 0) return;
        e.preventDefault();
        setActive(e.key === "Home" ? 0 : n - 1);
        break;
      case "Enter": {
        const o = options()[active];
        if (!o) return;
        e.preventDefault();
        choose(o);
        break;
      }
    }
  });
  out.addEventListener("click", (e) => {
    const o = e.target.closest("[role=option]");
    if (!o) return;
    e.preventDefault();
    choose(o);
  });
})();
