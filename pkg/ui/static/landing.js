// The landing's lanes, enhanced (pkg/ui's landing.html and lanes.go):
// served from /ui/r/<release>/landing.js under script-src 'self'. Without
// it the lanes are one GET form whose move buttons are submit buttons, and
// the page works as it is. With it:
//
// - typing or pasting into the yard's lane redraws every lane after it,
//   debounced, from /ui/landing/lanes, which runs the same translate and
//   acceptance requests the page does;
// - a pick pressed with the pointer, a move button, a drag or a lane's
//   link (picking it up from the lane before it) redraws at once; a pick
//   made with the arrow keys waits for its button or Enter;
// - the address bar follows, so a reload or a link gives the same chain:
//   a pick, a move or a drag is a step of its own (history.pushState),
//   which Back undoes and Forward makes again; typing replaces the step
//   it is in (history.replaceState), so Back never walks back keystroke
//   by keystroke;
// - a partner card's open fix list is in the fragment (#p0-fixes), so
//   Back from an example part opens it again where it was;
// - a partner's lane drags by its grip, with the pointer or a finger,
//   the yard's staying first; the move buttons stay the keyboard's way,
//   and every move is announced;
// - a lane's remove button, a partner in Add a partner, and a partner
//   card's Show in lanes redraw in place too, each a step of its own,
//   announced;
// - from 69 rem the lanes scroll sideways: the side with more is faded,
//   and a lane dragged near the row's edge scrolls the row;
// - a long description's more shows the rest of it;
// - a move, by its buttons, a drag or Back, slides each lane from its
//   old place to its new one (at most 0.35 s, none under reduced motion);
// - a long choice's filter narrows its options as it is typed, as the
//   server narrows them for a form sent without a script, and its count
//   says how many show; Down moves to the first shown, Escape clears it.
"use strict";

// The fix lists: the one opened last is the address's fragment, replaced
// in place, so Back from one of its example parts reopens it, before the
// browser restores the scroll, from the back/forward cache or not; a link
// to the fragment opens it too. Every list is closed in the markup: the
// fixes under the cards say what to do first. A list the visitor opens
// takes the focus on its first fix, so the next step of a screen reader
// is what opened.
(() => {
  const lists = document.querySelectorAll("details.why-not[id]");
  if (!lists.length) return;
  const open = () => {
    const id = decodeURIComponent(location.hash.slice(1));
    const d = id && document.getElementById(id);
    if (d && d.matches("details.why-not")) d.open = true;
  };
  open();
  addEventListener("hashchange", open);
  addEventListener("popstate", open);
  for (const d of lists) {
    let was = d.open, pressed = false;
    d.querySelector("summary").addEventListener("click", () => { pressed = true; });
    d.addEventListener("toggle", () => {
      if (d.open === was) return;
      was = d.open;
      const first = pressed && d.open && d.querySelector("li.fix");
      pressed = false;
      if (first) {
        first.tabIndex = -1;
        first.focus();
      }
      const at = decodeURIComponent(location.hash.slice(1));
      if (d.open && at !== d.id) history.replaceState(history.state, "", "#" + d.id);
      if (!d.open && at === d.id) history.replaceState(history.state, "", location.pathname + location.search);
    });
  }
})();

// A link to a section, on load or within the page (#part, #ready,
// #vehicles), takes the focus to the section's heading, so a screen
// reader starts there rather than at the page's top. The browser has
// scrolled to the section already; on a load it does so, and settles the
// focus, once the page has loaded.
(() => {
  const go = () => {
    const id = decodeURIComponent(location.hash.slice(1));
    const s = id && document.getElementById(id);
    const h = s && s.matches("section[aria-labelledby]") && document.getElementById(s.getAttribute("aria-labelledby"));
    if (!h) return;
    if (!h.hasAttribute("tabindex")) h.tabIndex = -1;
    h.focus({ preventScroll: true });
  };
  if (document.readyState === "complete") go();
  else addEventListener("load", () => requestAnimationFrame(go), { once: true });
  addEventListener("hashchange", go);
})();

// A link within a popover to a place on this page closes the popover,
// so what it leads to is not left under it.
document.addEventListener("click", (e) => {
  const a = e.target.closest && e.target.closest('[popover] a[href^="#"]');
  if (a) a.closest("[popover]").hidePopover();
});

// A vehicle's score past 20 parts (pkg/ui's vehicles.go, dotsCap): the
// server draws it as a link to the partner's parts' page, which this
// makes the button that opens its popover (popovertarget), as a score
// within the cap is. The popover holds no list: once open, it fetches a
// page of the parts (/ui/vehicle/parts, the page's own query), takes the
// focus to the first, and says which it shows (vp-count, a status); its
// Previous and Next fetch theirs in place, a modified or middle click
// opening their page as a link does. Escape or Close closes it, and the
// browser gives the focus back to the score. A page that fails to load
// says to score the source again: the score it read may be gone, and
// with it the parts' page.
(() => {
  for (const a of document.querySelectorAll("a.vscore[data-pop]")) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = a.className;
    b.setAttribute("popovertarget", a.dataset.pop);
    b.append(...a.childNodes);
    a.replaceWith(b);
  }
  const busy = new WeakMap();
  const first = (pop) => {
    const li = pop.querySelector(".vp-list ol.vparts > li");
    if (!li) return;
    li.tabIndex = -1;
    li.focus();
  };
  async function load(pop, url) {
    const count = pop.querySelector(".vp-count");
    const list = pop.querySelector(".vp-list");
    if (busy.has(pop)) busy.get(pop).abort();
    const ctrl = new AbortController();
    busy.set(pop, ctrl);
    pop.setAttribute("aria-busy", "true");
    count.textContent = "Loading its parts…";
    let html;
    try {
      const res = await fetch(url, { signal: ctrl.signal, headers: { Accept: "text/html" } });
      // A score no longer kept has no parts' page either: its link goes.
      if (res.status === 404 && !pop.dataset.loaded) list.replaceChildren();
      if (!res.ok) throw new Error(res.status + " " + res.statusText);
      html = await res.text();
    } catch (err) {
      if (err.name === "AbortError") return;
      busy.delete(pop);
      pop.removeAttribute("aria-busy");
      count.textContent = "Its parts did not load: the score they come from may be gone. Score the source again to list them.";
      return;
    }
    busy.delete(pop);
    pop.removeAttribute("aria-busy");
    list.innerHTML = html;
    pop.dataset.loaded = "1";
    const ol = list.querySelector("ol.vparts");
    count.textContent = ol ? ol.dataset.count : "";
    if (pop.matches(":popover-open")) first(pop);
  }
  document.addEventListener("toggle", (e) => {
    const pop = e.target;
    if (e.newState !== "open" || !pop.matches || !pop.matches(".pop[data-parts]")) return;
    if (pop.dataset.loaded) first(pop);
    else if (!busy.has(pop)) load(pop, pop.dataset.parts);
  }, true);
  document.addEventListener("click", (e) => {
    const a = e.target.closest && e.target.closest(".pop[data-parts] .pager a[data-frag]");
    if (!a || e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey) return;
    e.preventDefault();
    load(a.closest(".pop"), a.dataset.frag);
  });
})();

// A stock source's score: how long ago it was taken, as the server says
// it (pkg/ui's agoText), counted up from the age the server measured
// (data-age-ms), never from this browser's clock, each half minute, and
// marked once the source may have changed (pkg/ui's staleScore); its time
// in the visitor's own zone is the title. Score it and Score it again say
// they are reading (aria-busy), the round one turning, until the page
// answers.
(() => {
  const STALE = 10 * 60e3;
  const time = document.querySelector("time[data-ago]");
  if (time) {
    const age = Number(time.dataset.ageMs) || 0;
    const loaded = Date.now();
    const ago = time.querySelector(".ago");
    const line = time.closest(".took");
    const changed = line.querySelector(".stale-t");
    time.title = new Date(Date.parse(time.dateTime)).toLocaleString([], { dateStyle: "long", timeStyle: "short" });
    const tick = () => {
      const ms = age + Math.max(0, Date.now() - loaded);
      const min = Math.floor(ms / 60e3);
      const words = min < 1 ? "just now" : min < 60 ? min + " min ago" : min < 48 * 60 ? Math.floor(min / 60) + " h ago" : Math.floor(min / 1440) + " days ago";
      const stale = ms >= STALE;
      ago.textContent = words;
      changed.hidden = !stale;
      line.classList.toggle("stale", stale);
    };
    tick();
    setInterval(tick, 30e3);
    addEventListener("pageshow", tick);
  }
  for (const form of document.querySelectorAll("form.score-ask")) {
    form.addEventListener("submit", (e) => {
      const b = e.submitter || form.querySelector('button[type="submit"]');
      b.setAttribute("aria-busy", "true");
      b.classList.add("busy");
    });
  }
  // Back to a page kept whole (the back/forward cache): reading is over.
  addEventListener("pageshow", () => {
    for (const b of document.querySelectorAll("form.score-ask button.busy")) {
      b.removeAttribute("aria-busy");
      b.classList.remove("busy");
    }
  });
})();

(() => {
  const PATH = "/ui/landing/lanes";
  const DEBOUNCE = 300;
  const section = document.getElementById("part");
  const live = section && section.querySelector("[data-live]");
  if (!section || !live || !section.querySelector("form[data-lanes]")) return;
  document.documentElement.classList.add("js");

  let seq = 0;
  let timer = 0;
  let ctrl = null;
  let said = summary(form());
  // drawn is the query the lanes on the page answer, so that a Back to
  // another fragment of the same chain redraws nothing.
  let drawn = location.search;

  function form() {
    return section.querySelector("form[data-lanes]");
  }

  // params are the form's fields as a GET sends them, with the button
  // pressed (submitter) or the move (extra) beside them.
  function params(submitter, extra) {
    const p = new URLSearchParams();
    for (const [k, v] of new FormData(form(), submitter || undefined)) {
      if (typeof v === "string") p.append(k, v);
    }
    if (extra) for (const [k, v] of Object.entries(extra)) p.set(k, v);
    return p;
  }

  // summary is each judged lane's readiness, in words, for the live
  // region when it changes.
  function summary(f) {
    return [...f.querySelectorAll(".lane")]
      .map((l) => {
        const s = l.querySelector(".state");
        return s ? l.querySelector(".name").textContent + ": " + s.textContent.trim() : "";
      })
      .filter(Boolean)
      .join("; ");
  }

  function say(text) {
    if (!text) return;
    live.textContent = "";
    setTimeout(() => {
      live.textContent = text;
    }, 50);
  }

  // update asks for the lanes p names and draws them; restore says where
  // focus goes after a move, and how what the address bar does: "push" a
  // step, "replace" the one it is in, or "none" (a step of history drawn
  // again); slide, a move's, slides each lane to its new place.
  async function update(p, restore, how, slide) {
    const n = ++seq;
    if (ctrl) ctrl.abort();
    ctrl = new AbortController();
    section.setAttribute("aria-busy", "true");
    let html;
    try {
      const res = await fetch(PATH + "?" + p.toString(), { signal: ctrl.signal, headers: { Accept: "text/html" } });
      if (!res.ok) throw new Error(res.status + " " + res.statusText);
      html = await res.text();
    } catch (err) {
      if (err.name === "AbortError") return;
      // The page answers what the section could not: go there.
      location.replace("/inventory?" + p.toString() + "#part");
      return;
    }
    if (n !== seq) return;
    draw(html, restore, how || "replace", slide);
    section.removeAttribute("aria-busy");
  }

  // places are where each lane of f stands on the page, by its id.
  function places(f) {
    return new Map([...f.querySelectorAll(".lane[data-lane]")].map((l) => {
      const r = l.getBoundingClientRect();
      return [l.dataset.lane, { left: r.left + scrollX, top: r.top + scrollY }];
    }));
  }

  // glide slides each lane of f from where it stood on the page (was)
  // to where it stands now: it is put back with a transform, then let go (FLIP).
  function glide(f, was) {
    const moving = [];
    for (const l of f.querySelectorAll(".lane[data-lane]")) {
      const a = was.get(l.dataset.lane);
      if (!a) continue;
      const b = l.getBoundingClientRect();
      const dx = a.left - (b.left + scrollX);
      const dy = a.top - (b.top + scrollY);
      if (Math.abs(dx) < 1 && Math.abs(dy) < 1) continue;
      l.style.transition = "none";
      l.style.transform = "translate(" + dx + "px, " + dy + "px)";
      moving.push(l);
    }
    if (!moving.length) return;
    f.getBoundingClientRect();
    for (const l of moving) {
      l.style.transition = "transform .32s var(--ease-out)";
      l.style.transform = "";
      l.addEventListener("transitionend", () => { l.style.transition = ""; }, { once: true });
    }
  }

  // fades marks the sides of the lanes' scroller that have more lanes
  // beyond them, which the stylesheet fades, and makes it a region the
  // keyboard reaches only while it scrolls: in a row (from 69 rem, as
  // the stylesheet lays it out) holding more lanes than it shows. The
  // page as served keeps it a region, for a row without the script.
  const ROW = matchMedia("(min-width: 69rem)");
  // SWIPE is a phone's layout (under 44 rem, as the stylesheet lays it
  // out): the lanes side by side, one a screen, with dots under them.
  const SWIPE = matchMedia("(max-width: 43.99rem)");
  const smooth = () => (matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth");
  function fades(sc) {
    if (!sc) return;
    const more = sc.scrollWidth - sc.clientWidth;
    sc.classList.toggle("more-l", more > 1 && sc.scrollLeft > 1);
    sc.classList.toggle("more-r", more > 1 && sc.scrollLeft < more - 1);
    if ((ROW.matches || SWIPE.matches) && more > 1) {
      sc.setAttribute("role", "region");
      sc.setAttribute("aria-label", sc.dataset.label);
      sc.tabIndex = 0;
    } else {
      sc.removeAttribute("role");
      sc.removeAttribute("aria-label");
      sc.removeAttribute("tabindex");
    }
  }
  // On a phone, where the lanes stand: the place a lane snaps to, "2 of
  // 4" and the dot of the lane there. A swipe, the arrow keys or a dot
  // said where they stopped, once, when the scroll settles; a scroll the
  // page made itself (quiet: a move, the focus) says nothing, so a move's
  // own words stay.
  let quiet = false;
  let settling = 0;
  function spots(sc) {
    return [...sc.querySelectorAll(":scope > ol > .lane, :scope > ol > .lane-add")];
  }
  // left is the scroll that brings place el to the snap edge of sc, or
  // as near as the row goes: the last lanes stop at its end.
  function left(sc, el) {
    const pad = parseFloat(getComputedStyle(sc).scrollPaddingInlineStart) || 0;
    const to = Math.round(sc.scrollLeft + el.getBoundingClientRect().left - sc.getBoundingClientRect().left - pad);
    return Math.max(0, Math.min(sc.scrollWidth - sc.clientWidth, to));
  }
  // reveal brings place el into view: on a phone along the row alone, by
  // the page (quiet), never the page up or down; else where it stands.
  function reveal(el, behavior) {
    const sc = el.closest("[data-scroll]");
    if (SWIPE.matches && sc) {
      const to = left(sc, el);
      // Already there: no scroll, so nothing settles to be kept quiet.
      if (Math.abs(to - sc.scrollLeft) < 1) return;
      quiet = true;
      sc.scrollTo({ left: to, behavior });
      return;
    }
    el.scrollIntoView({ block: "nearest", inline: "nearest", behavior });
  }
  // sync marks where the lanes of sc stand, and says it when speak and
  // it changed, or always.
  function sync(sc, speak, always) {
    const at = sc.closest("form").querySelector("[data-dots]");
    if (!at || !SWIPE.matches) return;
    const all = spots(sc);
    const lanes = all.filter((l) => l.matches(".lane"));
    let i = 0;
    let best = Infinity;
    all.forEach((l, j) => {
      const d = Math.abs(left(sc, l) - sc.scrollLeft);
      if (d < best) [best, i] = [d, j];
    });
    // At the row's end, the last place, however far it is from the edge.
    if (sc.scrollLeft >= sc.scrollWidth - sc.clientWidth - 1) i = all.length - 1;
    const dots = [...at.querySelectorAll("a")];
    if (!always && dots[i] && dots[i].hasAttribute("aria-current")) return;
    dots.forEach((d, j) => (j === i ? d.setAttribute("aria-current", "true") : d.removeAttribute("aria-current")));
    const add = !all[i].matches(".lane");
    at.querySelector("[data-at]").textContent = add ? "Add a lane" : i + 1 + " of " + lanes.length;
    if (speak) say(add ? "Add a partner’s lane" : "Lane " + (i + 1) + " of " + lanes.length + ", " + all[i].querySelector(".name").textContent);
  }
  function settle(sc) {
    clearTimeout(settling);
    settling = 0;
    const speak = !quiet;
    quiet = false;
    sync(sc, speak);
  }
  section.addEventListener("scroll", (e) => {
    if (!e.target.matches || !e.target.matches("[data-scroll]")) return;
    fades(e.target);
    // scrollend where the browser has it; a pause in the scroll where not.
    if (!("onscrollend" in window)) {
      clearTimeout(settling);
      settling = setTimeout(() => settle(e.target), 180);
    }
  }, { capture: true, passive: true });
  section.addEventListener("scrollend", (e) => {
    if (e.target.matches && e.target.matches("[data-scroll]")) settle(e.target);
  }, { capture: true, passive: true });
  // A dot goes to its lane along the row, and the page stays where it is.
  section.addEventListener("click", (e) => {
    const a = e.target.closest("[data-dots] a");
    if (!a || !SWIPE.matches) return;
    const to = document.getElementById(a.hash.slice(1));
    const sc = to && to.closest("[data-scroll]");
    if (!sc) return;
    e.preventDefault();
    quiet = false;
    // Already there: no scroll to settle, so it is said here.
    if (Math.abs(left(sc, to) - sc.scrollLeft) < 1) {
      sync(sc, true, true);
      return;
    }
    sc.scrollTo({ left: left(sc, to), behavior: smooth() });
  });
  addEventListener("resize", () => fades(section.querySelector("[data-scroll]")), { passive: true });
  ROW.addEventListener("change", () => fades(section.querySelector("[data-scroll]")));
  SWIPE.addEventListener("change", () => {
    const sc = section.querySelector("[data-scroll]");
    fades(sc);
    sync(sc, false);
  });
  fades(section.querySelector("[data-scroll]"));
  // The page as served marks no dot: only the script knows where the row
  // stands.
  sync(section.querySelector("[data-scroll]"), false);

  // A control focused in the scroller is scrolled clear of the faded
  // band at either edge (BAND, the stylesheet's 4rem fade), which the
  // browser alone would leave it under, or past. It waits a frame, for
  // the browser's own scroll to the focus.
  const BAND = 64;
  section.addEventListener("focusin", (e) => {
    const sc = e.target.closest && e.target.closest("[data-scroll]");
    if (!sc || e.target === sc) return;
    // On a phone the focus brings its whole lane to the snap edge.
    if (SWIPE.matches) {
      const place = e.target.closest(".lane, .lane-add");
      if (place && Math.abs(left(sc, place) - sc.scrollLeft) > 1) {
        requestAnimationFrame(() => {
          if (document.activeElement !== e.target) return;
          quiet = true;
          sc.scrollTo({ left: left(sc, place), behavior: smooth() });
        });
      }
      return;
    }
    requestAnimationFrame(() => {
      if (document.activeElement !== e.target || sc.scrollWidth - sc.clientWidth <= 1) return;
      const b = sc.getBoundingClientRect();
      const r = e.target.getBoundingClientRect();
      let by = 0;
      if (r.left < b.left + BAND) by = r.left - (b.left + BAND);
      else if (r.right > b.right - BAND) by = Math.min(r.right - (b.right - BAND), r.left - (b.left + BAND));
      // Short of the row's start or end there is no band to clear.
      by = Math.max(-sc.scrollLeft, Math.min(sc.scrollWidth - sc.clientWidth - sc.scrollLeft, by));
      if (Math.abs(by) < 1) return;
      sc.scrollBy({ left: by, behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth" });
    });
  });

  // A long description's more opens the rest of it, and less closes it.
  section.addEventListener("click", (e) => {
    const b = e.target.closest("[data-kind-more]");
    if (!b) return;
    const open = b.getAttribute("aria-expanded") !== "true";
    b.closest(".lane").classList.toggle("kind-open", open);
    b.setAttribute("aria-expanded", String(open));
    b.firstChild.textContent = open ? "less" : "more";
  });

  // draw swaps the form in, keeping what is being typed, where focus
  // was, how far the lanes are scrolled, each description opened and a
  // lane's connection dialog open (drawn again from its new lane before), and
  // announces a move or a change of readiness; a move's lanes slide to
  // their new places.
  function draw(html, restore, how, slide) {
    const doc = new DOMParser().parseFromString(html, "text/html");
    const next = doc.querySelector("form[data-lanes]");
    if (!next) return;
    const old = form();
    // On a phone the lanes it would slide stand a screen apart: none does.
    const was = slide && !SWIPE.matches && !matchMedia("(prefers-reduced-motion: reduce)").matches ? places(old) : null;
    const active = document.activeElement;
    const typing = active && old.contains(active) && active.matches('input[name^="f."]') ? active : null;
    const caret = typing ? [typing.value, typing.selectionStart, typing.selectionEnd] : null;
    const opened = [...old.querySelectorAll("details[open]")].map((d) => d.closest(".lane").dataset.lane + "\u0000" + d.querySelector("input").name);
    const kinds = [...old.querySelectorAll(".lane.kind-open")].map((l) => l.dataset.lane);
    const cx = old.querySelector(".pop.how:popover-open");
    const cxLane = cx ? cx.closest(".lane").dataset.lane : null;
    const scrolled = old.querySelector("[data-scroll]").scrollLeft;
    old.replaceWith(document.adoptNode(next));
    const f = form();
    const sc = f.querySelector("[data-scroll]");
    sc.scrollLeft = scrolled;
    fades(sc);
    sync(sc, false);
    for (const id of kinds) {
      const b = f.querySelector('.lane[data-lane="' + CSS.escape(id) + '"] [data-kind-more]');
      if (b) b.click();
    }
    const cxNext = cxLane && f.querySelector('.lane[data-lane="' + CSS.escape(cxLane) + '"] .pop.how');
    if (cxNext) cxNext.showPopover();
    for (const key of opened) {
      const [lane, name] = key.split("\u0000");
      const d = f.querySelector('.lane[data-lane="' + CSS.escape(lane) + '"] input[name="' + CSS.escape(name) + '"]');
      if (d && !restore) d.closest("details").open = true;
    }
    if (typing) {
      const again = f.querySelector('input[name="' + CSS.escape(typing.name) + '"]');
      if (again) {
        again.value = caret[0];
        again.focus();
        try {
          again.setSelectionRange(caret[1], caret[2]);
        } catch {}
      }
    }
    if (f.dataset.href && how !== "none") {
      // An open fix list keeps its fragment, so Back reopens it.
      const at = location.hash && document.getElementById(decodeURIComponent(location.hash.slice(1)));
      const to = f.dataset.href + (at && at.matches("details.why-not[open]") ? location.hash : "#part");
      if (how === "push" && to !== location.pathname + location.search + location.hash) {
        history.pushState(null, "", to);
      } else {
        history.replaceState(history.state, "", to);
      }
    }
    drawn = location.search;
    // Another part opens in the same order: the links under the lanes and
    // each fix's example parts.
    const order = f.querySelector('input[name="lanes"]');
    // The partner cards stand in the lanes' order, those with no lane
    // after; each one's Show in lanes adds its lane to these.
    const all = (f.dataset.all || "").split(",");
    const cards = document.querySelector(".cards");
    if (cards && order) {
      const sorted = [...cards.children].sort((a, b) => all.indexOf(a.dataset.partner) - all.indexOf(b.dataset.partner));
      if (sorted.some((c, i) => c !== cards.children[i])) cards.append(...sorted);
    }
    // A partner with a lane has no Show in lanes.
    const shown = order ? order.value.split(",") : [];
    for (const a of document.querySelectorAll("a[data-add]")) {
      const u = new URL(f.dataset.href, location.href);
      u.searchParams.set("add", a.dataset.add);
      a.href = u.pathname + u.search + "#part";
      a.hidden = shown.includes(a.dataset.add);
    }
    // Each vehicle card's rows, and their key, stand in the lanes' order,
    // numbered as the lanes are.
    if (order) {
      const at = all;
      for (const list of document.querySelectorAll(".dotrows, .dot-key")) {
        const rows = [...list.children].filter((c) => c.dataset.partner);
        rows.sort((a, b) => at.indexOf(a.dataset.partner) - at.indexOf(b.dataset.partner));
        list.append(...rows);
        for (const r of rows) r.querySelector(".pos").textContent = at.indexOf(r.dataset.partner) + 1;
      }
    }
    for (const a of document.querySelectorAll("[data-more] a, .why-not .eg a, .first .eg a")) {
      const u = new URL(a.href);
      if (order) u.searchParams.set("lanes", order.value);
      a.href = u.pathname + u.search + u.hash;
    }
    // Score it keeps the lanes as they stand: their order, those picked
    // up, and the part typed into the yard's.
    const kept = (k) => k === "lanes" || k === "pickup" || k.startsWith("f.");
    for (const sf of document.querySelectorAll("form.score-ask")) {
      for (const i of [...sf.querySelectorAll('input[type="hidden"]')]) {
        if (kept(i.name)) i.remove();
      }
      const keep = [...new URLSearchParams(location.search)].filter(([k, v]) => v !== "" && kept(k));
      sf.prepend(...keep.map(([k, v]) => Object.assign(document.createElement("input"), { type: "hidden", name: k, value: v })));
    }
    if (restore) restore(f);
    // The slide starts once focus and its scroll are settled, so they
    // measure where the lanes stand, not where they slide from.
    if (was) glide(f, was);
    const status = doc.querySelector("[data-live]");
    const now = summary(f);
    if (status && status.textContent.trim()) {
      say(status.textContent.trim());
    } else if (now !== said) {
      say(now);
    }
    said = now;
  }

  // moveTo is the focus after lane id moved: its button that moved it,
  // else its other, else its heading.
  function moveTo(id, dir) {
    return (f) => {
      const lane = f.querySelector('.lane[data-lane="' + CSS.escape(id) + '"]');
      if (!lane) return;
      const want = lane.querySelector('button[name="move"][value="' + CSS.escape(id + ":" + dir) + '"]');
      const other = [...lane.querySelectorAll('button[name="move"]')].find((b) => !b.disabled);
      const target = want && !want.disabled ? want : other;
      if (!target) return;
      // iOS Safari scrolls to no focused button: the moved lane is
      // brought into view, then its button, which wins. On a phone the
      // row alone scrolls, to the moved lane.
      target.focus({ preventScroll: true });
      const behavior = smooth();
      if (SWIPE.matches) {
        reveal(lane, behavior);
        return;
      }
      lane.scrollIntoView({ block: "nearest", behavior });
      target.scrollIntoView({ block: "nearest", behavior });
    };
  }

  // narrow shows the options of filter's choice that hold what it says,
  // folded to lower case, and the pick made, and says how many show:
  // the same options and words the server draws (lanes.go's
  // filterCount). The count waits until typing pauses, so a screen
  // reader hears it once.
  function narrow(filter) {
    const fieldset = filter.closest("fieldset");
    const opts = [...fieldset.querySelectorAll(".opt")];
    const typed = filter.value.trim();
    const want = typed.toLowerCase();
    let shown = 0;
    for (const o of opts) {
      const text = [...o.querySelectorAll(".chip-v, .chip-n")].map((s) => s.textContent).join(" ").toLowerCase();
      o.hidden = !o.querySelector("input").checked && !text.includes(want);
      if (!o.hidden) shown++;
    }
    const n = opts.length;
    const words = !typed ? "Showing all " + n : shown === 0 ? "Showing none of " + n : "Showing " + shown + " of " + n;
    // The count is said through the section's one live region: a count
    // the server drew into a redrawn form is never said again.
    const count = fieldset.querySelector(".filter-n");
    clearTimeout(count.timer);
    count.timer = setTimeout(() => {
      if (count.textContent === words) return;
      count.textContent = words;
      say(words);
    }, DEBOUNCE);
  }

  // A choice opened by its summary takes the focus to its pick, else its
  // first option shown, so the next stop is what it opened; a choice the
  // page draws open keeps the focus where it is.
  let opening = null;
  section.addEventListener("click", (e) => {
    const s = e.target.closest("details.choice > summary");
    opening = s ? s.parentElement : null;
  });
  section.addEventListener("toggle", (e) => {
    const d = e.target;
    // A lane's popover opens on its Close (autofocus); where the browser
    // left the focus outside, it is moved there here.
    if (d.matches(".pop") && e.newState === "open" && !d.contains(document.activeElement)) {
      const close = d.querySelector(".close");
      if (close) close.focus();
      return;
    }
    if (d !== opening || !d.open) return;
    opening = null;
    const to = d.querySelector(".opt:not([hidden]) input:checked") || d.querySelector(".opt:not([hidden]) input");
    if (to) to.focus();
  }, true);

  section.addEventListener("input", (e) => {
    if (e.target.matches("[data-filter]")) {
      narrow(e.target);
      return;
    }
    if (!e.target.matches('input[name^="f."]')) return;
    clearTimeout(timer);
    timer = setTimeout(() => update(params()), DEBOUNCE);
  });

  section.addEventListener("keydown", (e) => {
    const filter = e.target;
    if (!filter.matches("[data-filter]")) return;
    switch (e.key) {
      case "Enter": {
        // The options are narrowed already: Enter (a phone's Search key)
        // sends nothing and takes the focus to the first option shown,
        // which also puts a phone's keyboard away; with none shown, it
        // only puts the keyboard away.
        e.preventDefault();
        narrow(filter);
        const first = filter.closest("fieldset").querySelector(".opt:not([hidden]) input");
        if (first) first.focus();
        else filter.blur();
        break;
      }
      case "ArrowDown": {
        const first = [...filter.closest("fieldset").querySelectorAll(".opt:not([hidden]) input")][0];
        if (first) {
          e.preventDefault();
          first.focus();
        }
        break;
      }
      case "Escape":
        if (filter.value) {
          e.preventDefault();
          filter.value = "";
          narrow(filter);
        }
        break;
    }
  });

  // backTo is the focus after a pick in the choice whose radios are
  // named name: its summary.
  // The pick is made, so its choice closes, though a filter would keep it
  // open.
  function backTo(name) {
    return (f) => {
      const s = f.querySelector('input[name="' + CSS.escape(name) + '"]');
      if (!s) return;
      const d = s.closest("details");
      d.open = false;
      d.querySelector("summary").focus();
    };
  }

  // A pick pressed with the pointer goes on at once. One made with the
  // keys waits for Go on with this pick, or Enter: the arrow keys move
  // the pick through the options, and each would redraw the lanes and
  // take the focus away.
  let pointed = false;
  section.addEventListener("pointerdown", (e) => {
    pointed = !!e.target.closest(".opt");
  });
  section.addEventListener("keydown", () => {
    pointed = false;
  });

  section.addEventListener("change", (e) => {
    if (!e.target.matches('input[type="radio"][name^="pick."]') || !pointed) return;
    pointed = false;
    clearTimeout(timer);
    update(params(), backTo(e.target.name), "push");
  });

  // dropTo is the focus after a lane was removed from place i: the remove
  // button of the lane now there, else of the one before, else the first
  // partner to add.
  function dropTo(i) {
    return (f) => {
      const lanes = [...f.querySelectorAll(".lane[data-lane]")];
      const lane = lanes[Math.min(i, lanes.length - 1)];
      const target = (lane && lane.querySelector('button[name="drop"]')) || f.querySelector('button[name="add"]');
      if (!target) return;
      target.focus({ preventScroll: true });
      if (SWIPE.matches) {
        reveal(target.closest(".lane, .lane-add") || target, smooth());
        return;
      }
      target.scrollIntoView({ block: "nearest", inline: "nearest", behavior: smooth() });
    };
  }

  // addTo is the focus after lane id was added: its remove button.
  function addTo(id) {
    return (f) => {
      const lane = f.querySelector('.lane[data-lane="' + CSS.escape(id) + '"]');
      const target = lane && lane.querySelector('button[name="drop"]');
      if (!target) return;
      target.focus({ preventScroll: true });
      reveal(lane, smooth());
    };
  }

  // linkTo is the focus after lane id's link was pressed: that link.
  function linkTo(id) {
    return (f) => {
      const b = f.querySelector('.lane[data-lane="' + CSS.escape(id) + '"] button[name="link"]');
      if (b) b.focus({ preventScroll: true });
    };
  }

  // A partner card's Show in lanes adds its lane in place.
  document.addEventListener("click", (e) => {
    const a = e.target.closest("a[data-add]");
    if (!a || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    clearTimeout(timer);
    update(params(null, { add: a.dataset.add }), addTo(a.dataset.add), "push", true);
  });

  section.addEventListener("submit", (e) => {
    e.preventDefault();
    clearTimeout(timer);
    const b = e.submitter;
    if (b && b.name === "move") {
      const [id, dir] = b.value.split(/:(?=[^:]*$)/);
      update(params(b), moveTo(id, dir), "push", true);
      return;
    }
    if (b && b.name === "drop") {
      const at = [...form().querySelectorAll(".lane[data-lane]")].findIndex((l) => l.dataset.lane === b.value);
      update(params(b), dropTo(at), "push", true);
      return;
    }
    if (b && b.name === "add") {
      update(params(b), addTo(b.value), "push", true);
      return;
    }
    if (b && b.name === "link") {
      update(params(b), linkTo(b.value), "push");
      return;
    }
    // A pick sent from its choice, by its button or Enter on an option,
    // keeps the focus on that choice.
    const from = (b && b.classList.contains("pick-go") ? b : document.activeElement).closest(".choice");
    const radio = from && from.querySelector('input[type="radio"]');
    update(params(b), radio ? backTo(radio.name) : undefined, radio ? "push" : "replace");
  });

  // Back and Forward between steps of the chain draw that step's lanes.
  addEventListener("popstate", () => {
    if (location.search === drawn) return;
    clearTimeout(timer);
    update(new URLSearchParams(location.search), undefined, "none", true);
  });

  // Dragging: a lane's grip moves it among the lanes, along the row, down
  // the column, or across the two columns between; the others make room
  // for it, each by the dragged lane's own size, and letting go moves it
  // there. Stacked, the lanes are taller than a phone's screen: held near
  // the screen's top or bottom edge, the page scrolls, the lane with it,
  // and where it would land is worked out again at each step. In a row
  // wider than the screen, held near the row's left or right edge, the
  // row scrolls the same way.
  section.addEventListener("pointerdown", (e) => {
    const grip = e.target.closest(".grip");
    if (!grip || e.button !== 0 || section.hasAttribute("aria-busy")) return;
    const lane = grip.closest(".lane");
    const row = lane.parentElement;
    // The yard's lane stays first: the partners' move among themselves.
    const lanes = [...row.children].filter((l) => l.matches(".lane[data-lane]:not(.is-source)"));
    const sc = row.closest("[data-scroll]");
    const sx0 = sc.scrollLeft;
    const from = lanes.indexOf(lane);
    if (lanes.length < 2) return;
    e.preventDefault();
    grip.setPointerCapture(e.pointerId);
    // Every place is the page's, so a scroll moves none of them.
    const x0 = scrollX;
    const y0 = scrollY;
    const rects = lanes.map((l) => {
      const r = l.getBoundingClientRect();
      return { x: r.left + x0, y: r.top + y0, w: r.width, h: r.height, cx: r.left + x0 + r.width / 2, cy: r.top + y0 + r.height / 2 };
    });
    const across = rects.every((r) => Math.abs(r.y - rects[0].y) < 1);
    const down = rects.every((r) => Math.abs(r.x - rects[0].x) < 1);
    const gap = parseFloat(getComputedStyle(row)[across ? "columnGap" : "rowGap"]) || 0;
    const me = rects[from];
    // The lane stays among the lanes: their box, on the page, as the row
    // stood when the drag began.
    const box = {
      left: Math.min(...rects.map((r) => r.x)), top: Math.min(...rects.map((r) => r.y)),
      right: Math.max(...rects.map((r) => r.x + r.w)), bottom: Math.max(...rects.map((r) => r.y + r.h)),
    };
    const lo = { x: box.left - me.x, y: box.top - me.y };
    const hi = { x: box.right - me.x - me.w, y: box.bottom - me.y - me.h };
    const size = across ? me.w + gap : me.h + gap;
    const start = { x: e.clientX + scrollX, y: e.clientY + scrollY };
    const place = (el, dx, dy) => {
      el.style.transform = dx || dy ? "translate(" + dx + "px, " + dy + "px)" : "";
    };
    let to = from;
    lane.classList.add("dragging");
    row.classList.add("sorting");

    // last is where the pointer is; edge scrolls the page while it is
    // held within EDGE of the screen's top or bottom, or the row while it
    // is held within EDGE of the row's left or right.
    const EDGE = 64;
    let last = e;
    let frame = 0;
    const edge = () => {
      frame = 0;
      if (across) {
        const b = sc.getBoundingClientRect();
        const x = last.clientX;
        const bx = x < b.left + EDGE ? -(b.left + EDGE - x) / 3 : x > b.right - EDGE ? (x - b.right + EDGE) / 3 : 0;
        if (!bx) return;
        // At the row's far end there is nowhere to go: no more scroll.
        if (bx > 0 ? sc.scrollLeft >= sc.scrollWidth - sc.clientWidth - 1 : sc.scrollLeft <= 0) return;
        sc.scrollLeft += Math.max(-24, Math.min(24, bx));
        onMove(last);
        return;
      }
      const y = last.clientY;
      const by = y < EDGE ? -(EDGE - y) / 3 : y > innerHeight - EDGE ? (y - innerHeight + EDGE) / 3 : 0;
      if (!by) return;
      // Past the list's far edge there is nowhere to go: no more scroll.
      const b = row.getBoundingClientRect();
      if (by > 0 ? b.bottom <= innerHeight : b.top >= 0) return;
      scrollBy(0, Math.max(-24, Math.min(24, by)));
      onMove(last);
    };
    const onMove = (ev) => {
      last = ev;
      if (!frame) frame = requestAnimationFrame(edge);
      // The row's own scroll since the drag began moves the lanes under
      // the pointer: the lane is carried that much further.
      let dx = ev.clientX + scrollX - start.x + sc.scrollLeft - sx0;
      let dy = ev.clientY + scrollY - start.y;
      dx = across || !down ? Math.max(lo.x, Math.min(hi.x, dx)) : 0;
      dy = across ? 0 : Math.max(lo.y, Math.min(hi.y, dy));
      place(lane, dx, dy);
      const cx = me.cx + dx;
      const cy = me.cy + dy;
      if (across || down) {
        // In a line: its leading edge past another's middle passes it, so
        // a lane held against the list's end, however tall, reaches it.
        const d = across ? dx : dy;
        const lead = across ? (d >= 0 ? me.x + me.w : me.x) + d : (d >= 0 ? me.y + me.h : me.y) + d;
        const mid = (r) => (across ? r.cx : r.cy);
        to = d >= 0
          ? from + rects.filter((r, i) => i > from && mid(r) < lead).length
          : from - rects.filter((r, i) => i < from && mid(r) > lead).length;
        lanes.forEach((l, i) => {
          if (i === from) return;
          let s = 0;
          if (from < to && i > from && i <= to) s = -size;
          if (from > to && i >= to && i < from) s = size;
          place(l, across ? s : 0, across ? 0 : s);
        });
        return;
      }
      // In columns: the place whose middle is nearest, each lane between
      // moving into its neighbour's place.
      to = rects.reduce((best, r, i) => (Math.hypot(r.cx - cx, r.cy - cy) < Math.hypot(rects[best].cx - cx, rects[best].cy - cy) ? i : best), from);
      lanes.forEach((l, i) => {
        if (i === from) return;
        let j = i;
        if (from < to && i > from && i <= to) j = i - 1;
        if (from > to && i >= to && i < from) j = i + 1;
        place(l, rects[j].x - rects[i].x, rects[j].y - rects[i].y);
      });
    };
    const onUp = () => {
      cancelAnimationFrame(frame);
      frame = -1;
      grip.removeEventListener("pointermove", onMove);
      grip.removeEventListener("pointerup", onUp);
      grip.removeEventListener("pointercancel", onUp);
      lane.classList.remove("dragging");
      row.classList.remove("sorting");
      lanes.forEach((l) => place(l, 0, 0));
      if (to === from) return;
      const id = lane.dataset.lane;
      update(params(null, { move: id + ":" + (to + 1) }), moveTo(id, to < from ? "left" : "right"), "push", true);
    };
    grip.addEventListener("pointermove", onMove);
    grip.addEventListener("pointerup", onUp);
    grip.addEventListener("pointercancel", onUp);
  });
})();
