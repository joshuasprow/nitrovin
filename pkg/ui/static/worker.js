// nitrovin's Service Worker (ADR 0013), imported by /sw.js after the
// release's config (self.nitrovinConfig), Go's wasm_exec.js and disk.js
// (IndexedDB). The
// pages run here as WebAssembly (cmd/nitrovin-sw, the same Go as the
// server's pages) over the files this browser holds in IndexedDB and the
// server's, which it links from their release URLs.
//
// - It answers the page (/) once this browser holds a file: the page's
//   "Also known as" is then over the browser's vocabularies and the
//   server's, and its parts that fit are the browser's catalog's. It
//   answers an old link to /ui/translate the same way, by moving it to
//   the page as the server does, an entry list (/ui/vocabularies/<name>)
//   of a file it holds, its compiled catalog's lines among them,
//   /ui/files, and the browser's compiled catalog's download
//   (/ui/files/catalog); everything else goes to the server unchanged,
//   and so does the page of a browser that holds no file.
// - A file reaches it by postMessage from the page, never by a request: no
//   file's bytes are ever sent to the server. A yard stock file's VINs
//   alone go to the server's POST /v1/decode, once, as it loads.
// - A visitor's inventory file (#429) reaches it the same way, and stays
//   in IndexedDB. Its page (/ui/inventory?file=<name>), its column map's
//   form and its removal are the module's alone, with a server-only file
//   on the server too, and an outdated worker never sends them to the
//   server either (kept): they name a file only this browser holds.
//   Scoring it sends the server its VINs, to POST /v1/decode, and no
//   row. The Demo Yard and a stock source are the server's, so their
//   pages are the server's answers, with JavaScript on or off.
// - The landing (/ with no question of the plate's, pkg/ui's landing.go)
//   is the server's when the server opens / on an inventory of its own
//   (config.landing): it scores the server's Demo Yard or stock against
//   the server's profiles. On a visitor's file (file=) it is the
//   module's, as that file's inventory page is, and so is a bare / once
//   this browser holds an inventory file: it opens on that file, its
//   choices linking the other files and the server's Demo Yard. On a
//   server with no landing, a landing the module drew asks the module
//   for its redraws too.
// - It installs beside an older release's worker and waits until that
//   one's pages close, or until the visitor asks for it (Update now:
//   vocab.js posts {op: "skipWaiting"} to it, then reloads); once active it
//   controls the pages that have none (clients.claim). It keeps its
//   release's assets in a cache of its own.
// - It answers only while the server runs its release. The server names
//   its release on every page, asset and /sw.js (Nitrovin-Release), and
//   before answering anything itself the worker asks /sw.js for it (a
//   HEAD, while the module draws the answer); a 404 for one of its
//   release's assets that names none says the same. Once the server runs
//   another release the worker is outdated and answers nothing: every
//   request but an inventory file's goes to the server unchanged, it
//   fetches none of its release's assets, it refuses a load, and an
//   inventory file's request (kept), in words, and the pages it controls
//   hear {op: "outdated"}, so they say so and offer Update now,
//   until a newer worker replaces it, or the server names the worker's
//   release again: a rollout's old container goes on answering for a
//   minute beside the new one, so one answer of another release is not
//   the last word. While outdated the worker asks /sw.js again, ten
//   seconds apart at most, whenever a request or a page's question
//   reaches it, and once the answer names its release it answers again
//   and its pages hear {op: "current"}. A server it cannot reach leaves
//   it answering, as offline.
'use strict';

const config = self.nitrovinConfig;
const CACHE = 'nitrovin ' + config.release;
// The assets a page or the module needs, kept per release.
const ASSETS = ['htmx.min.js', 'ui.css', 'landing.css', 'landing.js', 'copy.js', 'plate.js', 'vocab.js', 'disk.js', 'worker.js', 'compile.js', 'wasm_exec.js', 'sw.wasm', 'spine.json']
  .map((name) => config.assets + '/' + name);
// The header the server names its release in (pkg/ui's ReleaseHeader).
const RELEASE = 'Nitrovin-Release';

// outdated is the release the server runs once it runs another than this
// worker's (a 404 for one of this release's assets that names none:
// "another"), "" until then. While it is set the worker answers nothing.
let outdated = '';

// tell posts msg to every page this worker controls.
const tell = (msg) => self.clients.matchAll({ type: 'window' })
  .then((pages) => { for (const p of pages) p.postMessage(msg); })
  .catch(() => {});

// heard reads what res, the server's answer for path, says of the
// server's release, telling the pages this worker controls once it is
// another than the worker's.
function heard(res, path) {
  if (outdated) return res;
  const release = res.headers.get(RELEASE);
  if (release ? release !== config.release : res.status === 404 && path.startsWith(config.assets + '/')) {
    outdated = release || 'another';
    askedAgain = Date.now();
    tell({ op: 'outdated', release: config.release, server: outdated });
  }
  return res;
}

// CURRENT_URL is the header htmx names the page's URL in, on every request
// it sends. The URL can name a file only this browser holds, and nothing
// on the server reads it: plate.js leaves it out, and the worker drops it
// from what it passes to the server as well (sent).
const CURRENT_URL = 'HX-Current-URL';

// sent is req as it goes to the server: without CURRENT_URL.
function sent(req) {
  if (!req.headers.has(CURRENT_URL)) return req;
  const headers = new Headers(req.headers);
  headers.delete(CURRENT_URL);
  return new Request(req, { headers });
}

// network is the server's answer to req.
const network = (req) => fetch(sent(req)).then((res) => heard(res, new URL(req.url).pathname));

// current resolves whether the server runs this worker's release, asking
// its /sw.js (a HEAD, whose answer names it), one question at a time. A
// server that cannot be reached, or does not answer in 3 s, leaves the
// worker answering, as offline.
let asking = null;
function current() {
  if (outdated) return again();
  if (!asking) {
    asking = fetch('/sw.js', { method: 'HEAD', cache: 'no-store', signal: AbortSignal.timeout(3000) })
      .then((res) => { heard(res, '/sw.js'); }, () => {})
      .then(() => {
        asking = null;
        return !outdated;
      });
  }
  return asking;
}

// again asks /sw.js once more while the worker is outdated, AGAIN
// milliseconds after the last answer at the soonest, and resolves whether
// the server runs this worker's release now. An answer that names it ends
// outdated, and the pages hear so; one that names another, or none, leaves
// it.
const AGAIN = 10000;
let askedAgain = 0, askingAgain = null;
function again() {
  if (!outdated) return Promise.resolve(true);
  if (askingAgain) return askingAgain;
  if (Date.now() - askedAgain < AGAIN) return Promise.resolve(false);
  askingAgain = fetch('/sw.js', { method: 'HEAD', cache: 'no-store', signal: AbortSignal.timeout(3000) })
    .then((res) => {
      const release = res.headers.get(RELEASE);
      if (release === config.release) {
        outdated = '';
        tell({ op: 'current', release: config.release });
      } else if (release) outdated = release;
    }, () => {})
    .then(() => {
      askedAgain = Date.now();
      askingAgain = null;
      return !outdated;
    });
  return askingAgain;
}

// own answers req with make(), the worker's own answer, while the server
// runs this worker's release, else with the server's. A GET's answer is
// drawn while the server is asked; a POST, which changes the files, waits
// for the server's word.
async function own(req, make) {
  const again = req.clone();
  const making = req.method === 'GET' ? make() : null;
  if (!(await current())) {
    if (making) making.catch(() => {});
    return network(again);
  }
  const res = await (making || make());
  return outdated ? network(again) : res;
}

// kept answers req, which names a file only this browser holds, with
// make() while the server runs this worker's release, as own does; once
// it runs another, the worker refuses req itself, in words: the request
// never reaches the server.
async function kept(req, make) {
  const making = req.method === 'GET' ? make() : null;
  if (await current()) {
    const res = await (making || make());
    if (!outdated) return res;
  } else if (making) making.catch(() => {});
  return new Response('This inventory file is read in this browser alone: ' + skew() +
    '. Update it from a nitrovin page (Update now, in its header) or close every nitrovin tab, then open this page again.',
    { status: 503, headers: { 'Content-Type': 'text/plain; charset=utf-8', 'Referrer-Policy': 'no-referrer' } });
}

// skew says in words that the server runs another release than this
// worker's; stale says what to do too, on a page that offers Update now.
function skew() {
  const mine = config.release.split('/')[0], theirs = outdated.split('/')[0];
  const now = outdated.includes('/') && theirs !== mine ? 'nitrovin ' + theirs : 'another release of nitrovin';
  return 'the translator in this browser is nitrovin ' + mine + ', and this server now runs ' + now;
}
const stale = () => skew() + '. Update it (Update now, or close every nitrovin tab), then try again.';

self.addEventListener('install', (e) => {
  // Every page's request goes to the fetch handler, never to the network
  // first: a browser that preloads a navigation while its worker starts
  // (Chrome's ServiceWorkerAutoPreload) would otherwise send the server a
  // URL naming a file of this browser's, its entry's fields in the query.
  // A static route to the fetch handler is the opt-out.
  if (e.addRoutes && self.URLPattern) {
    e.waitUntil(e.addRoutes(['/', '/ui/*'].map((pathname) => ({ condition: { urlPattern: new URLPattern({ pathname }) }, source: 'fetch-event' }))));
  }
  e.waitUntil(caches.open(CACHE).then((c) => c.addAll(ASSETS.concat(config.files.map((f) => f.url)))));
});

self.addEventListener('activate', (e) => {
  e.waitUntil((async () => {
    for (const key of await caches.keys()) {
      if (key.startsWith('nitrovin ') && key !== CACHE) await caches.delete(key);
    }
    await dropStaleIndexes();
    await clearLeftParts();
    await self.clients.claim();
  })());
});

// IndexedDB is disk.js's, imported before this script.

// clearLeftParts drops what a compile that stopped half way left (its tab
// closed), when no compile runs: one holds the lock while it writes. A
// browser without Web Locks leaves them to its next compile.
function clearLeftParts() {
  if (!self.navigator.locks) return Promise.resolve();
  return navigator.locks.request(COMPILE_LOCK, { ifAvailable: true }, (lock) => lock && self.nitrovinDisk.clearParts()).catch(() => {});
}

// dropStaleIndexes drops the indexes of other releases, and of files
// neither stored nor the server's.
async function dropStaleIndexes() {
  await tx(['files', 'indexes'], 'readwrite', async (t) => {
    const keep = new Set((await request(t.objectStore('files').getAll())).map((r) => indexKey(r.blake3)));
    for (const f of config.files) keep.add(indexKey(f.blake3));
    const indexes = t.objectStore('indexes');
    for (const key of await request(indexes.getAllKeys())) {
      if (!keep.has(key)) await request(indexes.delete(key));
    }
  });
}

// get is a GET on this origin, answered by the release's cache when it
// holds the path (ui.Remote). An outdated worker fetches nothing.
self.nitrovinGet = async (path) => {
  if (outdated) throw new Error(stale());
  const r = (await caches.match(path, { cacheName: CACHE })) || heard(await fetch(path), path);
  return { status: r.status, body: new Uint8Array(await r.arrayBuffer()) };
};
// post is a POST of body, JSON, to path on this origin (ui.Remote): only
// POST /v1/decode, a yard file's VINs as it loads, never a row.
self.nitrovinPost = async (path, body) => {
  if (outdated) throw new Error(stale());
  const r = heard(await fetch(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body }), path);
  return { status: r.status, body: new Uint8Array(await r.arrayBuffer()) };
};

// ---- The module: started on the first request that needs it, again after
// the browser stops this worker. Go sets self.nitrovin when it is ready.

let booting = null;
// started is how long this worker took to start the module, as a
// Server-Timing metric beside the module's own (Library.Opened).
let started = '';
function boot() {
  if (outdated) return Promise.reject(new Error(stale()));
  if (!booting) {
    booting = (async () => {
      const t0 = performance.now();
      const ready = new Promise((resolve) => { self.nitrovinReady = resolve; });
      const go = new Go();
      const module = config.assets + '/sw.wasm';
      const r = (await caches.match(module, { cacheName: CACHE })) || heard(await fetch(module), module);
      const { instance } = await WebAssembly.instantiateStreaming(r, go.importObject);
      go.run(instance).finally(() => { booting = null; });
      await ready;
      started = 'module;dur=' + (performance.now() - t0).toFixed(1);
    })();
    booting.catch(() => { booting = null; });
  }
  return booting;
}

// The page, and the page that translated before it, whose old links move
// to it; and the browser's compiled catalog, as a download.
const PAGE = '/';
// serverOnly is whether the server holds a file it keeps to itself
// (#440): never published, so the page's answers are the server's.
const serverOnly = (config.server_only || []).length > 0;
const MOVED = '/ui/translate';
const DOWNLOAD = '/ui/files/catalog';
// INVENTORY is the inventory's page, and INVENTORY_POSTS the forms that
// change the browser's inventory files.
const INVENTORY = '/ui/inventory';
const INVENTORY_POSTS = ['/ui/inventory/map', '/ui/inventory/remove'];
// LANDING_KEYS and LANDING_PREFIXES are the query keys of the landing,
// LANDING_PATHS its request's body, its lanes section and a vehicle's
// request body (landing.go, lanes.go, vehicles.go). The landing is the
// server's when it opens / on an inventory of its own (config.landing),
// but for a visitor's file (file=), which only this browser holds; on
// a server with none, / is the page's, as below.
const LANDING_KEYS = ['demo', 'source', 'file', 'part_code', 'interchange', 'row', 'vehicle_vocabulary', 'lanes', 'move', 'moved', 'vehicle', 'make', 'q', 'page'];
const LANDING_PREFIXES = ['f.', 'pick.', 'filter.'];
const LANDING_PATHS = ['/ui/landing/request.json', '/ui/landing/lanes', '/ui/yard/request'];
const landingKey = (k) => LANDING_KEYS.includes(k) || LANDING_PREFIXES.some((p) => k.startsWith(p));

// heldInventories is how many inventory files this browser holds.
const heldInventories = () => self.nitrovinDisk.inventories().then((fs) => fs.length, () => 0);

// fileName is the name a downloaded catalog is saved as.
const fileName = (c) => c.record.name.replace(/[^A-Za-z0-9._-]/g, '_') + '.compiled';

// download answers with the compiled catalog this browser holds, read from
// IndexedDB as it streams to the visitor's disk. vocab.js saves it from a
// blob URL instead ({op: "download"}): a browser may send a link's
// download to the server without asking the worker.
async function download() {
  const c = await self.nitrovinDisk.catalog();
  if (!c) {
    return new Response('This browser holds no compiled catalog to download.', { status: 404, headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
  }
  return new Response(c.blob, {
    headers: {
      'Content-Type': 'application/octet-stream',
      'Content-Length': String(c.blob.size),
      'Content-Disposition': 'attachment; filename="' + fileName(c) + '"',
    },
  });
}

// The worker answers a request only while it is not outdated, and what it
// draws itself (own) only while the server runs its release; a request
// naming an inventory file it answers whatever the server runs (kept).
self.addEventListener('fetch', (e) => {
  const url = new URL(e.request.url);
  if (url.origin !== location.origin) return;
  const landing = (url.pathname === PAGE && [...url.searchParams.keys()].every(landingKey)) || LANDING_PATHS.includes(url.pathname);
  if (INVENTORY_POSTS.includes(url.pathname) || ((url.pathname === INVENTORY || landing) && url.searchParams.has('file'))) {
    e.respondWith(kept(e.request, () => serve(e.request)));
    return;
  }
  if (landing && config.landing) {
    // A bare / opens on the visitor's own file once this browser holds
    // one, as the module draws it, with the server's Demo Yard and the
    // other files a press away; else the landing is the server's.
    if (url.pathname === PAGE && url.search === '') {
      e.respondWith(heldInventories().then((n) => (n > 0 ? own(e.request, () => serve(e.request)) : network(e.request))));
      return;
    }
    e.respondWith(network(e.request));
    return;
  }
  if (landing && url.pathname !== PAGE) {
    // On a server with no landing of its own, a landing is one this
    // browser drew (below), so its redraws are the module's too.
    e.respondWith(storedNames().then((stored) => (stored.size > 0 ? own(e.request, () => serve(e.request)) : network(e.request))));
    return;
  }
  if (outdated) {
    // The server answers this one, without CURRENT_URL; whether it still
    // runs another release is asked beside it.
    e.waitUntil(again());
    if (e.request.headers.has(CURRENT_URL)) e.respondWith(network(e.request));
    return;
  }
  if (url.pathname.startsWith(config.assets + '/')) {
    e.respondWith(caches.match(e.request, { cacheName: CACHE }).then((r) => r || network(e.request)));
    return;
  }
  if (url.pathname === '/ui/files' || url.pathname === '/ui/files/remove') {
    e.respondWith(own(e.request, () => serve(e.request)));
    return;
  }
  if (url.pathname === INVENTORY) {
    e.respondWith(network(e.request));
    return;
  }
  if (url.pathname === DOWNLOAD) {
    e.respondWith(own(e.request, download));
    return;
  }
  // An old link moves here as the server moves it (pkg/ui's moved), with
  // the VIN it named and nothing else, and the server never sees it.
  if (url.pathname === MOVED) {
    const vin = url.searchParams.get('from.vin') || url.searchParams.get('vin');
    const to = PAGE + (vin ? '?' + new URLSearchParams({ 'from.vin': vin }) : '');
    e.respondWith(own(e.request, async () => Response.redirect(new URL(to, location.origin).href, 301)));
    return;
  }
  // The page is the module's once this browser holds a file: its "Also
  // known as" is over the browser's vocabularies and the server's, and
  // its parts that fit over the catalog of either.
  // A server holding a server-only file (#440) answers the page itself:
  // the browser never holds that file, so its answers need the server.
  if (url.pathname === PAGE) {
    if (serverOnly) {
      e.respondWith(network(e.request));
      return;
    }
    e.respondWith(storedNames().then((stored) => (stored.size > 0 ? own(e.request, () => serve(e.request)) : network(e.request))));
    return;
  }
  // An entry list is the module's when the file is this browser's.
  const list = '/ui/vocabularies/';
  if (!url.pathname.startsWith(list)) {
    if (e.request.headers.has(CURRENT_URL)) e.respondWith(network(e.request));
    return;
  }
  const name = decodeURIComponent(url.pathname.slice(list.length));
  e.respondWith(storedNames().then((stored) => (stored.has(name) ? own(e.request, () => serve(e.request)) : network(e.request))));
});

// serve answers req from the module's pages.
async function serve(req) {
  try {
    await boot();
    const body = req.method === 'POST' ? await req.text() : '';
    const r = await self.nitrovin.serve(req.method, req.url, req.headers.get('HX-Request') || '',
      req.headers.get('HX-History-Restore-Request') || '', body);
    if (req.url.endsWith('/ui/files/remove')) forget();
    if (r.status >= 300 && r.status < 400 && r.headers.Location) {
      return Response.redirect(new URL(r.headers.Location, location.origin).href, r.status);
    }
    if (started) r.headers['Server-Timing'] = [started, r.headers['Server-Timing']].filter(Boolean).join(', ');
    return new Response(r.body, { status: r.status, headers: r.headers });
  } catch (err) {
    return new Response('nitrovin could not start its translator in this browser: ' + err + '. Reload the page to try again.',
      { status: 503, headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
  }
}

// A load: {op: "load", files: [{name, data: ArrayBuffer}]} on a
// MessageChannel. The page hears {progress} at each step, then {done, ok,
// message}; it gives up after a minute without either. An outdated worker
// refuses it in words. A question on a MessageChannel: {op: "release"},
// answered with {release, server}, this worker's release and, once it is
// outdated, the server's, asked again first.
// {op: "skipWaiting"} is Update now: a waiting worker takes over at once.
// A catalog compiles in a dedicated worker the page starts (compile.js),
// not here: a browser may stop a Service Worker that spends minutes on one
// event. {op: "compiler"} on a MessageChannel answers with what it needs,
// {config}, or {refused} in words when this worker is outdated; {op:
// "catalog"} after it stored one opens the files again, answered on a
// MessageChannel once done. {op: "download"} answers with the stored
// catalog, {blob, name}, or {message}; {op: "left"} drops what a compile
// not running left and answers with what is left, {bytes}: a compile's
// running.
self.addEventListener('message', (e) => {
  const op = e.data && e.data.op;
  if (op === 'compiler' && e.ports[0]) {
    const port = e.ports[0];
    e.waitUntil(current().then((ok) => port.postMessage(ok ? { config } : { refused: stale() })));
    return;
  }
  if (op === 'download' && e.ports[0]) {
    const port = e.ports[0];
    e.waitUntil(self.nitrovinDisk.catalog().then(
      (c) => port.postMessage(c ? { blob: c.blob, name: fileName(c) } : { message: 'this browser holds no compiled catalog.' }),
      (err) => port.postMessage({ message: String(err) })));
    return;
  }
  if (op === 'left' && e.ports[0]) {
    const port = e.ports[0];
    e.waitUntil(clearLeftParts().then(() => self.nitrovinDisk.leftBytes()).then((bytes) => port.postMessage({ bytes }), () => port.postMessage({ bytes: 0 })));
    return;
  }
  if (op === 'catalog') {
    if (self.nitrovin) self.nitrovin.reset();
    forget();
    if (e.ports[0]) e.ports[0].postMessage({ done: true });
    return;
  }
  if (op === 'skipWaiting') {
    e.waitUntil(self.skipWaiting());
    return;
  }
  const port = e.ports[0];
  if (port && op === 'inventory') {
    // {op: "inventory", name, data: ArrayBuffer}: a visitor's inventory
    // file, kept in this browser; answered {done, ok, message, href}.
    e.waitUntil((async () => {
      try {
        if (!(await current())) {
          port.postMessage({ done: true, ok: false, message: stale() });
          return;
        }
        await boot();
        const r = await self.nitrovin.inventory(e.data.name, new Uint8Array(e.data.data));
        port.postMessage({ done: true, ok: r.ok, message: !r.ok && outdated ? stale() : r.message, href: r.href || '' });
      } catch (err) {
        port.postMessage({ done: true, ok: false, message: outdated ? stale() : String(err) });
      }
    })());
    return;
  }
  if (port && op === 'release') {
    e.waitUntil(again().then(() => port.postMessage({ release: config.release, server: outdated })));
    return;
  }
  if (!port || op !== 'load') return;
  e.waitUntil((async () => {
    try {
      port.postMessage({ progress: 'Starting the translator…' });
      if (!(await current())) {
        port.postMessage({ done: true, ok: false, message: stale() });
        return;
      }
      await boot();
      const files = e.data.files.map((f) => ({ name: f.name, data: new Uint8Array(f.data) }));
      const r = await self.nitrovin.load(files, (text) => port.postMessage({ progress: text }));
      forget();
      port.postMessage({ done: true, ok: r.ok, message: !r.ok && outdated ? stale() : r.message });
    } catch (err) {
      port.postMessage({ done: true, ok: false, message: outdated ? stale() : String(err) });
    }
  })());
});
