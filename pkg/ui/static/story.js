// The story page's one part, live (pkg/ui's story.html and storypage.go,
// ADR 0033): served from /ui/r/<release>/story.js under script-src 'self'.
// Without it the pair of cards is one GET form, a part and a VIN, and
// the page the server's answer for the URL. With it:
//
// - choosing a part redraws the partner's card at once, and typing in
//   the VIN box redraws it debounced, as the landing's lanes are, from
//   /ui/story/pair: the page's pair for the same query, without the
//   page around it. A partial VIN decodes, so every pause asks;
// - only what the two fields change is swapped (the part's code, the
//   example links, what the VIN decodes to, the partner's card): the
//   fields keep the focus and what is in them;
// - an example VIN fills the box and redraws, with no page load;
// - the address follows (history.replaceState), so a reload or a link
//   gives the same pair, and Back never walks back keystroke by
//   keystroke;
// - the verdict and its reason are said, politely, when they change, in
//   a live region that is on the page from the start and never swapped.
"use strict";

(() => {
  const DEBOUNCE = 300;
  const SWAPPED = ["st-code", "st-vins", "st-veh", "st-arrow", "st-to"];
  const pair = document.getElementById("st-pair");
  const form = pair && pair.querySelector("form[data-story]");
  const live = document.getElementById("st-live");
  if (!form || !live) return;
  const vin = form.elements.vin;
  document.documentElement.classList.add("js");

  let seq = 0;
  let timer = 0;
  let ctrl = null;
  let said = verdict();

  // verdict is the partner's card's state and its reason, in words.
  function verdict() {
    const to = document.getElementById("st-to");
    if (!to) return "";
    return [...to.querySelectorAll(".state, .st-why")].map((e) => e.textContent.trim()).join(". ");
  }

  function say(text) {
    if (!text || text === said) return;
    said = text;
    live.textContent = "";
    setTimeout(() => {
      live.textContent = text;
    }, 50);
  }

  // update asks for the pair the form's fields name and swaps it in.
  async function update() {
    clearTimeout(timer);
    const n = ++seq;
    const p = new URLSearchParams();
    for (const [k, v] of new FormData(form)) {
      if (typeof v === "string") p.append(k, v);
    }
    if (ctrl) ctrl.abort();
    ctrl = new AbortController();
    pair.setAttribute("aria-busy", "true");
    let doc;
    try {
      const res = await fetch(form.dataset.story + "?" + p.toString(), { signal: ctrl.signal, headers: { Accept: "text/html" } });
      if (!res.ok) throw new Error(res.status + " " + res.statusText);
      doc = new DOMParser().parseFromString(await res.text(), "text/html");
    } catch (err) {
      if (err.name === "AbortError") return;
      // The page answers what the pair could not: go there.
      location.replace(location.pathname + "?" + p.toString() + "#st-part-h");
      return;
    }
    if (n !== seq) return;
    for (const id of SWAPPED) {
      const old = document.getElementById(id);
      const next = doc.getElementById(id);
      if (old && next) old.replaceWith(next);
    }
    history.replaceState(history.state, "", location.pathname + "?" + p.toString());
    pair.removeAttribute("aria-busy");
    say(verdict());
  }

  form.addEventListener("input", (e) => {
    if (e.target !== vin) return;
    clearTimeout(timer);
    timer = setTimeout(update, DEBOUNCE);
  });
  form.addEventListener("change", (e) => {
    if (e.target.matches("select")) update();
  });
  form.addEventListener("submit", (e) => {
    e.preventDefault();
    update();
  });
  form.addEventListener("click", (e) => {
    const a = e.target.closest("a[data-vin]");
    if (!a || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
    e.preventDefault();
    vin.value = a.dataset.vin;
    vin.focus();
    update();
  });
})();
