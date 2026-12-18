// PROTOTYPE (prototype/search): the search box, three ways (search.html).
// Without it each box is a GET form the server answers. With it:
//
// - (a) the answer redraws as it is typed, debounced, from /ui/search,
//   and the address bar follows; a live region says the count;
// - (b) needs nothing: the form narrows the page by loading it; the
//   script only brings the found part into view under the sticky box;
// - (c) Ctrl or Cmd K, or "/" outside a field, opens the palette; typing
//   redraws its options; Up and Down move the active option
//   (aria-activedescendant), Enter opens it, Escape closes the popover.
"use strict";

(() => {
  const fetchInto = (proto, q, into, done) => {
    const ctl = new AbortController();
    fetch("/ui/search?" + new URLSearchParams({ proto, q }), { signal: ctl.signal })
      .then((r) => (r.ok ? r.text() : Promise.reject(r.status)))
      .then((html) => {
        into.innerHTML = html;
        done && done(into.firstElementChild);
      })
      .catch(() => {});
    return ctl;
  };
  const debounce = (fn, ms) => {
    let t;
    return (...a) => {
      clearTimeout(t);
      t = setTimeout(() => fn(...a), ms);
    };
  };

  // (a) One box, one mixed answer.
  const ask = document.getElementById("ask-q");
  if (ask && ask.form.querySelector("input[name=proto][value=a]")) {
    const out = document.getElementById("ask-results");
    const status = document.getElementById("ask-status");
    let pending;
    const run = () => {
      if (pending) pending.abort();
      const q = ask.value.trim();
      pending = fetchInto("a", q, out, (root) => {
        status.textContent = (root && root.dataset.says) || "";
      });
      const u = new URL(location.href);
      u.searchParams.set("proto", "a");
      if (q) u.searchParams.set("find", q);
      else u.searchParams.delete("find");
      u.hash = "ask";
      history.replaceState(null, "", u);
    };
    ask.addEventListener("input", debounce(run, 220));
    ask.form.addEventListener("submit", (e) => {
      e.preventDefault();
      run();
    });
  }

  // (b) The page narrowed: the found part under the sticky box.
  const found = document.getElementById("found");
  if (found && location.hash === "#found") {
    found.focus({ preventScroll: true });
  }

  // (c) The palette.
  const pal = document.getElementById("palette");
  if (!pal) return;
  const input = document.getElementById("palette-q");
  const out = document.getElementById("palette-results");
  const status = document.getElementById("palette-status");
  let active = -1;
  let pending;
  const options = () => [...out.querySelectorAll("[role=option]")];
  const setActive = (i) => {
    const opts = options();
    opts.forEach((o) => {
      o.classList.remove("active");
      o.setAttribute("aria-selected", "false");
    });
    active = opts.length ? (i + opts.length) % opts.length : -1;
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
  const run = () => {
    if (pending) pending.abort();
    pending = fetchInto("c", input.value.trim(), out, (root) => {
      status.textContent = (root && root.dataset.says) || "";
      // Options are links: keep them out of the Tab order, the input
      // moves among them.
      options().forEach((o) => o.setAttribute("tabindex", "-1"));
      setActive(0);
    });
  };
  // Focus goes back where it was when the palette closes: a shortcut
  // opens it with no invoker for the browser to return to.
  let back = null;
  const open = () => {
    if (!pal.matches(":popover-open")) {
      back = document.activeElement;
      pal.showPopover();
    }
  };
  pal.addEventListener("toggle", (e) => {
    if (e.newState === "open") {
      input.focus();
      input.select();
      run();
    } else if (back && back !== document.body && document.contains(back)) {
      back.focus();
      back = null;
    }
  });
  document.addEventListener("keydown", (e) => {
    const typing = e.target.closest && e.target.closest("input, textarea, select, [contenteditable]");
    if ((e.key === "k" || e.key === "K") && (e.metaKey || e.ctrlKey)) {
      e.preventDefault();
      open();
    } else if (e.key === "/" && !typing && !pal.matches(":popover-open")) {
      e.preventDefault();
      open();
    }
  });
  const btn = document.querySelector(".palette-btn kbd");
  if (btn && /Mac|iPhone|iPad/.test(navigator.platform)) btn.textContent = "⌘K";
  input.addEventListener("input", debounce(run, 180));
  const choose = (o) => {
    if (o.dataset.fill) {
      input.value = o.dataset.fill;
      run();
      return;
    }
    location.assign(o.href);
  };
  input.addEventListener("keydown", (e) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setActive(active + 1);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActive(active - 1);
    } else if (e.key === "Enter") {
      e.preventDefault();
      const o = options()[active];
      if (o) choose(o);
    }
  });
  out.addEventListener("click", (e) => {
    const o = e.target.closest("[role=option]");
    if (o && o.dataset.fill) {
      e.preventDefault();
      choose(o);
      input.focus();
    }
  });
  pal.querySelector("form").addEventListener("submit", (e) => {
    e.preventDefault();
    const o = options()[active];
    if (o) choose(o);
  });
  options().forEach((o) => o.setAttribute("tabindex", "-1"));
})();
