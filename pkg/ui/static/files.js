// The landing's own files (ADR 0013, #456): the visitor's inventory CSV
// and the profiles, vocabularies and catalog its partners need, loaded
// into this browser and kept there. Served from /ui/r/<release>/files.js
// under script-src 'self'. It registers the Service Worker (worker.js),
// says what state it is in, fills the section (#files) with the worker's
// panel (/ui/landing/files), and hands the files the visitor picks or
// drops, and EPA's vocabulary on a click, to the worker by postMessage:
// no file's bytes are ever sent in a request. An inventory CSV goes to
// the worker alone, and the page then opens the landing on it, its
// columns first; a Refresh picks a newer export in its place, under its
// name. A catalog picked on its own is compiled in a dedicated worker it
// starts (compile.js, ADR 0023), the File handed over and read in place.
// Remove is a form the worker answers. Without this script the section
// says that its files need JavaScript; everything else works.
//
// The worker is the module's 12 MB, so a visitor who never asks for it
// never gets it: it is registered on Load your own files, or a file
// dropped on the section, and started at once only in a browser that has
// it already.
//
// States, on the section's data-state and in words in #own-state: none
// before the worker is asked for, then starting, ready (the worker
// controls the page and its panel is in #own-panel), paused (an installed
// worker does not control this page: a hard reload bypasses it), outdated
// (the worker in control is of another release than the page, the
// section's data-release, or the server, or does not answer the page at
// all: it answers nothing, so every page is the server's and the
// visitor's files wait for the update), unsupported (no Service Workers),
// and failed.
//
// A new release is offered in the header: Update now (#update-now) shows
// while the document's data-update is set. "waiting" is a new release's
// worker waiting for the old one's pages to close, said beside the state
// too; Update now hands the page to it at once and reloads. "server" is a
// server that runs another release than the one that drew this page, with
// no worker waiting: Update now reloads. The page learns the server's
// release from the panel's answer, and asks /sw.js for it when the tab is
// shown again, five minutes apart at most, so a tab left open hears of a
// deploy without a worker. An outdated state is not final: a rollout's old
// container may answer once after the new one. The page asks the worker
// again every fifteen seconds, the worker asks the server, and the files
// come back without a reload once the releases agree.
'use strict';

(() => {
  const section = document.getElementById('files');
  if (!section || !section.dataset.worker) return;
  const status = document.getElementById('own-state');
  const told = document.getElementById('own-told');
  const panel = document.getElementById('own-panel');
  const opener = section.querySelector('[data-own-start]');
  // release is the release that drew the page, which the worker in
  // control must be of.
  const release = section.dataset.release || '';
  const version = (r) => r.split('/')[0];
  // stall is how long a load may go without a word from the worker: a
  // minute, or the section's data-stall (milliseconds), which a test sets.
  const stall = () => Number(section.dataset.stall) || 60000;
  // TOLD keeps what a load said across the reload that follows it.
  const TOLD = 'nitrovin-told';
  let update = '';

  // withUpdate is text with the waiting release said after it, or alone.
  const withUpdate = (text) => (text ? text + update : update.replace(/^ · /, ''));
  const say = (state, text) => {
    section.dataset.state = state;
    status.textContent = withUpdate(text);
  };
  // tell says how a load went, in #own-told, which no panel replaces;
  // progress says how far one is, in the loader card used (card), on a
  // line kept for it, else in #own-told.
  let card = null;
  const tell = (text) => {
    const line = card && card.isConnected && card.querySelector('.loading');
    if (line) line.textContent = '';
    told.textContent = text;
  };
  const progress = (text) => {
    const line = card && card.isConnected && card.querySelector('.loading');
    if (line) line.textContent = text;
    else told.textContent = text;
  };
  // The panel's height, kept from its last drawing, is held for it while
  // the worker starts, so drawing it moves nothing.
  const HEIGHT = 'nitrovin-panel-height';
  const keepHeight = () => {
    try {
      localStorage.setItem(HEIGHT, String(panel.offsetHeight));
    } catch {
      // Storage refused: the next start holds no height.
    }
  };
  try {
    const was = sessionStorage.getItem(TOLD);
    if (was) {
      sessionStorage.removeItem(TOLD);
      tell(was);
    }
  } catch {
    // Storage refused: nothing was kept to say.
  }

  if (!('serviceWorker' in navigator)) {
    if (opener) opener.classList.add('gone');
    say('unsupported', 'This browser runs no Service Workers, so it cannot keep your own files.');
    return;
  }
  const sw = navigator.serviceWorker;
  let registration = null;

  // ask asks the worker in control msg on a MessageChannel, resolving with
  // its answer, or with null after ms without one: a worker of another
  // release may not know msg's op.
  const ask = (msg, ms, to = sw.controller) => new Promise((resolve) => {
    const ch = new MessageChannel();
    const timer = setTimeout(() => resolve(null), ms);
    ch.port1.onmessage = (e) => {
      clearTimeout(timer);
      resolve(e.data);
    };
    to.postMessage(msg, [ch.port2]);
  });

  // offer shows Update now in the header, or takes it back: waiting is a
  // new release's worker installed beside the one in control, heard the
  // release the server last named.
  const root = document.documentElement;
  const updateNow = document.getElementById('update-now');
  let waiting = false, heard = release;
  const offer = () => {
    const why = waiting ? 'waiting' : heard !== release ? 'server' : '';
    if (why) root.dataset.update = why;
    else delete root.dataset.update;
  };
  const hear = (r) => {
    if (!r || r === heard) return;
    heard = r;
    offer();
  };

  // showFiles puts the worker's panel in the section.
  const showFiles = async () => {
    const r = await fetch('/ui/landing/files', { cache: 'no-store' });
    hear(r.headers.get('Nitrovin-Release'));
    const html = await r.text();
    if (!r.ok) throw new Error('the panel answered HTTP ' + r.status);
    const doc = new DOMParser().parseFromString(html, 'text/html');
    panel.replaceChildren(...doc.body.childNodes);
    panel.inert = false;
    panel.classList.remove('paused');
    panel.removeAttribute('style');
    keepHeight();
    if (opener) opener.classList.add('gone');
    usage().catch(() => {});
  };
  // drawnHere says the worker drew this page (the landing on a visitor's
  // file, or a bare / once this browser holds one): a load changes what
  // it shows, so the page is drawn again.
  const drawnHere = () => section.dataset.drawn === 'browser';
  const again = (text) => {
    try {
      sessionStorage.setItem(TOLD, text);
    } catch {
      // Storage refused: the reload says nothing of the load.
    }
    location.reload();
  };

  // A tab shown again asks the server its release: no worker needed.
  let checked = Date.now();
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState !== 'visible' || Date.now() - checked < (Number(section.dataset.recheck) || 300000)) return;
    checked = Date.now();
    fetch(section.dataset.worker, { method: 'HEAD', cache: 'no-store' }).then((r) => hear(r.headers.get('Nitrovin-Release')), () => {});
  });

  // Update now hands the page to the waiting worker at once (it skips
  // waiting) and reloads, once the new worker controls the page; another
  // page's Update now reloads this one too, once it was the old worker's.
  // A worker still installing is waited for, up to fifteen seconds, so
  // one click is the whole update. With none, or none that takes over in
  // five seconds, the page reloads: the server's page is the new release.
  let controlled = Boolean(sw.controller), updating = false;
  sw.addEventListener('controllerchange', () => {
    if (controlled || updating) location.reload();
    controlled = true;
  });
  const installed = (w, ms) => new Promise((resolve) => {
    if (w.state !== 'installing') return resolve();
    setTimeout(resolve, ms);
    w.addEventListener('statechange', () => { if (w.state !== 'installing') resolve(); });
  });
  if (updateNow) updateNow.addEventListener('click', async () => {
    updating = true;
    updateNow.disabled = true;
    updateNow.textContent = 'Updating…';
    const reg = registration || await sw.getRegistration('/').catch(() => null);
    if (reg && reg.installing) await installed(reg.installing, 15000);
    // None waits: another page took the update already, or the page alone
    // is old.
    if (!reg || !reg.waiting) return location.reload();
    reg.waiting.postMessage({ op: 'skipWaiting' });
    setTimeout(() => location.reload(), 5000);
  });

  // judge decides whether the worker waiting is an update worth
  // offering: it is of the release the server runs now, asked of /sw.js,
  // and of another than the worker in control. A worker installed from a
  // rollout's old container is neither: the browser is asked to look
  // again, and what it finds is judged in turn. A worker that does not
  // say its release speaks an older protocol, and is replaced.
  let judging = 0;
  const judge = async () => {
    const n = ++judging, reg = registration, w = reg && reg.waiting;
    const set = (on) => {
      waiting = on;
      update = on ? ' · New release ready' : '';
      status.textContent = withUpdate(status.textContent.replace(/(^| · )New release.*$/, ''));
      offer();
    };
    if (!w || !sw.controller) return set(false);
    const [theirs, ours, server] = await Promise.all([
      ask({ op: 'release' }, 3000, w),
      mine(),
      fetch(section.dataset.worker, { method: 'HEAD', cache: 'no-store' }).then((r) => r.headers.get('Nitrovin-Release'), () => null),
    ]);
    if (n !== judging) return;
    hear(server);
    if (theirs && theirs.release !== heard) {
      set(false);
      reg.update().catch(() => {});
      return;
    }
    set(!(theirs && ours && theirs.release === ours.release));
  };
  const watchUpdates = (reg) => {
    // track waits for w, a worker installing, to be installed.
    const track = (w) => {
      if (w) w.addEventListener('statechange', () => { if (w.state === 'installed') judge(); });
    };
    judge();
    track(reg.installing);
    reg.addEventListener('updatefound', () => track(reg.installing));
  };

  // outdated says the worker in control answers nothing, mine its answer
  // to {op: "release"} ({release, server}), null when it gave none, and
  // has the browser look for the new release's worker. Until one takes
  // over it asks the worker again (retry), which asks the server: the
  // releases may agree after all.
  let retrying = 0;
  const outdated = (mine) => {
    const server = mine && mine.server && mine.server.includes('/') ? mine.server : release;
    const what = mine && version(mine.release) !== version(server) ? version(mine.release) + ' in this browser, ' + version(server) + ' on the server' : 'another release in this browser';
    say('outdated', 'Your own files are paused until nitrovin updates in this browser: ' + what + '. Your files stay where they are.');
    // The panel stays, inert and dimmed: nothing moves, and nothing in it
    // can be used until the files come back.
    panel.inert = true;
    panel.classList.add('paused');
    if (mine && mine.server) hear(mine.server.includes('/') ? mine.server : '');
    if (registration && !registration.waiting && !registration.installing) registration.update().catch(() => {});
    if (!retrying) retrying = setInterval(retry, Number(section.dataset.retry) || 15000);
  };
  const retry = async () => {
    if (section.dataset.state !== 'outdated' || updating) return;
    asked = null;
    const m = sw.controller && await mine();
    if (matched(m)) resume();
    else if (registration && !registration.waiting && !registration.installing) registration.update().catch(() => {});
  };
  // resume is the way back from outdated: the worker in control and the
  // server run the page's release after all. The files show again.
  const resume = async () => {
    if (section.dataset.state !== 'outdated') return;
    clearInterval(retrying);
    retrying = 0;
    heard = release;
    judge();
    section.dataset.state = 'starting';
    try {
      await showFiles();
      say('ready', '');
    } catch (err) {
      say('failed', 'The translator in this browser could not start: ' + err + '.');
    }
  };
  // The worker in control tells the page once it learns the server runs
  // another release, and once it runs the worker's again.
  sw.addEventListener('message', (e) => {
    const op = e.data && e.data.op;
    if (op === 'outdated' && section.dataset.state !== 'outdated') {
      // Before the worker was asked for, only the header says so.
      if (section.dataset.state && section.dataset.state !== 'none') outdated(e.data);
      else hear(e.data.server && e.data.server.includes('/') ? e.data.server : '');
    }
    if (op === 'current' && e.data.release === release) {
      asked = null;
      resume();
    }
  });
  sw.startMessages();

  // mine is the worker in control's answer to {op: "release"}, asked once
  // a page ({release, server}; null when it gave none, asked again next
  // time); matched reports whether that worker is of the page's release
  // and not outdated.
  let asked = null;
  const mine = () => asked || (asked = ask({ op: 'release' }, 5000).then((m) => {
    if (!m) asked = null;
    return m;
  }));
  const matched = (m) => Boolean(m) && !m.server && m.release === release;

  // start registers the worker, once, and settles when its state is said.
  let starting = null;
  const start = () => {
    if (!starting) {
      starting = (async () => {
        say('starting', 'Starting the translator in this browser…');
        const before = await sw.getRegistration('/');
        if (before && before.active && !sw.controller) {
          // Installed, yet not in control: this load bypassed it (a hard reload).
          registration = before;
          watchUpdates(before);
          say('paused', 'Your own files are paused: a hard reload bypassed the translator in this browser. Reload the page normally.');
          return;
        }
        const reg = await sw.register(section.dataset.worker, { scope: '/' });
        registration = reg;
        watchUpdates(reg);
        if (!sw.controller) await new Promise((resolve) => sw.addEventListener('controllerchange', resolve, { once: true }));
        const m = await mine();
        if (!matched(m)) {
          outdated(m);
          return;
        }
        await showFiles();
        say('ready', '');
      })().catch((err) => say('failed', 'The translator in this browser could not start: ' + err + '.'));
    }
    return starting;
  };
  // A browser with the worker installed starts it at once, holding the
  // panel's last height; any other is offered Load your own files.
  sw.getRegistration('/').then((reg) => {
    if (reg) {
      // The panel takes Load your own files' place.
      if (opener) opener.classList.add('gone');
      try {
        const h = Number(localStorage.getItem(HEIGHT));
        if (h > 0 && panel.childElementCount === 0) panel.style.minBlockSize = h + 'px';
      } catch {
        // Storage refused: no height to hold.
      }
      start();
    } else if (opener) {
      opener.hidden = false;
    }
  }, () => { if (opener) opener.hidden = false; });
  section.addEventListener('click', (e) => {
    if (e.target.closest && e.target.closest('#own-open')) start();
  });

  const ready = () => section.dataset.state === 'ready' && sw.controller;
  // why is why files cannot load now, by the state.
  const why = () => ({
    outdated: 'the translator in this browser is of another release of nitrovin than this server\'s. Update it (Update now, or close every nitrovin tab), then load them again.',
    paused: 'a hard reload bypassed the translator in this browser for this page. Reload the page normally, then load them again.',
    failed: 'the translator in this browser could not start. Reload the page, then load them again.',
    unsupported: 'this browser runs no Service Workers.',
  })[section.dataset.state] || 'files load once the translator in this browser is ready.';

  // usage says how much this site keeps in the browser and whether the
  // browser may clear it; and what a compile not finished keeps, which
  // the worker drops (left) whenever no compile runs.
  const usage = async () => {
    const line = document.getElementById('own-usage');
    if (!line || !navigator.storage || !navigator.storage.estimate) return;
    const left = ready() && !compiling ? await ask({ op: 'left' }, 5000) : null;
    const { usage: used, quota } = await navigator.storage.estimate();
    const kept = navigator.storage.persisted && await navigator.storage.persisted();
    line.textContent = 'This site keeps ' + (used / 1e6).toFixed(1) + ' MB in this browser, of the ' + Math.round(quota / 1e6).toLocaleString('en') +
      ' MB the browser allows it' + (kept ? '; the browser keeps it until you remove it.' : '; the browser may clear it when it runs short of space.') +
      (left && left.bytes > 0 ? ' A compile not finished keeps ' + (left.bytes / 1e6).toFixed(1) + ' MB of it, dropped once no compile runs.' : '');
    section.dataset.leftBytes = left ? String(left.bytes) : '';
  };

  // done is how a load or a compile went: the panel shows what this
  // browser holds now, and the page is drawn again where it shows them.
  const done = async (d, refused) => {
    const text = d.ok ? d.message : refused + d.message;
    if (d.ok && drawnHere()) return again(text);
    if (ready()) await showFiles();
    tell(text);
  };

  // load hands files to the worker as one batch: [{name, read}], read
  // giving each file's bytes, which go by postMessage (transferred, never
  // copied to a request). what names the batch in the status line. It
  // resolves with how the load went, {ok, message}.
  const load = async (what, picked) => {
    if (navigator.storage && navigator.storage.persist) navigator.storage.persist().catch(() => {});
    progress('Reading ' + what + '…');
    const files = await Promise.all(picked.map(async (f) => ({ name: f.name, data: await f.read() })));
    const d = await new Promise((resolve) => {
      const ch = new MessageChannel();
      let timer;
      const wait = () => {
        clearTimeout(timer);
        timer = setTimeout(() => resolve({ ok: false, message: 'The load stalled: no word from the translator in ' + stall() / 1000 + ' s. Nothing was stored; try again.' }), stall());
      };
      ch.port1.onmessage = (e) => {
        if (e.data.done) {
          clearTimeout(timer);
          resolve(e.data);
          return;
        }
        progress(e.data.progress);
        wait();
      };
      wait();
      sw.controller.postMessage({ op: 'load', files }, [ch.port2, ...files.map((f) => f.data)]);
    });
    await done(d, 'Nothing was loaded: ');
    return d;
  };
  const failed = (err) => tell('Nothing was loaded: ' + (err && err.message ? err.message : err));

  // fromDisk is a picked or dropped file to load.
  const fromDisk = (f) => ({
    name: f.name,
    read: () => f.arrayBuffer().catch((err) => { throw new Error(f.name + ' could not be read (' + err.message + ').'); }),
  });
  // kindOf is the kind f's header, its first line that is not blank,
  // says, read from f's first bytes alone: a catalog may be hundreds of
  // MB, never read into the page.
  const kindOf = async (f) => {
    const line = (await f.slice(0, 1 << 16).text()).split('\n').find((l) => l.trim() !== '');
    try {
      return (line && JSON.parse(line).kind) || '';
    } catch {
      return '';
    }
  };

  // compiling is true while a catalog compiles in this page: leaving it
  // stops the compile, so the browser asks first (stay).
  let compiling = false;
  const stay = (e) => e.preventDefault();

  // compile compiles file, a catalog's JSON Lines, as this browser's
  // catalog (ADR 0023), in a dedicated worker this page starts
  // (compile.js), which reads the File in place: the page says how far it
  // is and that the tab must stay open. Once it is stored the Service
  // Worker opens the files again. It resolves with how the compile went,
  // {ok, message}.
  const compile = async (file) => {
    if (navigator.storage && navigator.storage.persist) navigator.storage.persist().catch(() => {});
    const keep = ' Keep this tab open until it is done.';
    progress('Compiling ' + file.name + '…' + keep);
    const c = await ask({ op: 'compiler' }, 5000);
    if (!c || c.refused) {
      const message = c ? c.refused : 'the translator in this browser did not answer. Reload the page, then try again.';
      tell('Nothing was compiled: ' + message);
      return { ok: false, message };
    }
    compiling = true;
    window.addEventListener('beforeunload', stay);
    const worker = new Worker(c.config.assets + '/compile.js');
    let d;
    try {
      d = await new Promise((resolve) => {
        worker.onmessage = (e) => {
          if (e.data.done) resolve(e.data);
          else progress(e.data.progress + keep);
        };
        worker.onerror = (e) => resolve({ ok: false, message: 'the compiler in this browser stopped: ' + (e.message || 'an error') + '.' });
        worker.postMessage({ op: 'compile', config: c.config, file });
      });
    } finally {
      compiling = false;
      window.removeEventListener('beforeunload', stay);
      worker.terminate();
    }
    section.dataset.compileMemory = d.memory || '';
    if (d.ok) await ask({ op: 'catalog' }, 5000);
    await done(d, 'Nothing was compiled: ');
    return d;
  };

  // isInventory reports whether f, a picked or dropped file, is an
  // inventory: a CSV, or tab-separated or plain text, by its name or type.
  const isInventory = (f) => /\.(csv|tsv|txt)$/i.test(f.name) || /^text\/(csv|tab-separated-values|plain)$/.test(f.type);

  // keepInventory hands f, an inventory file, to the worker, which reads
  // it and keeps it in this browser as name (a Refresh keeps the name it
  // replaces), then opens the landing on it, its columns first. A file
  // over the limit the loader states (data-max-bytes) is refused before
  // it is read. It resolves with how it went, {ok, message}.
  const keepInventory = async (f, name = f.name) => {
    const input = document.getElementById('own-csv');
    const max = Number(input && input.dataset.maxBytes) || 0;
    const mb = (n) => (n / 1e6).toFixed(1) + ' MB';
    if (max && f.size > max) {
      const message = f.name + ' is ' + mb(f.size) + '; an inventory file here may be ' + mb(max) + ' at most. Score a larger inventory as a stock source on a server.';
      tell('Nothing was loaded: ' + message);
      return { ok: false, message };
    }
    if (navigator.storage && navigator.storage.persist) navigator.storage.persist().catch(() => {});
    progress('Reading ' + f.name + '…');
    const data = await f.arrayBuffer().catch((err) => { throw new Error(f.name + ' could not be read (' + err.message + ').'); });
    const d = await new Promise((resolve) => {
      const ch = new MessageChannel();
      const timer = setTimeout(() => resolve({ ok: false, message: 'no word from the translator in ' + stall() / 1000 + ' s. Nothing was stored; try again.' }), stall());
      ch.port1.onmessage = (e) => {
        clearTimeout(timer);
        resolve(e.data);
      };
      sw.controller.postMessage({ op: 'inventory', name, data }, [ch.port2, data]);
    });
    if (!d.ok) {
      tell('Nothing was loaded: ' + d.message);
      return d;
    }
    try {
      sessionStorage.setItem(TOLD, d.message);
    } catch {
      // Storage refused: the landing on the file says nothing of the load.
    }
    // The landing on a file already open there is the same address: a
    // reload draws the file anew (a refresh replaced it).
    const to = new URL(d.href, location.href);
    if (to.pathname + to.search === location.pathname + location.search) {
      history.replaceState(history.state, '', d.href + '#columns');
      location.reload();
    } else {
      location.assign(d.href + '#columns');
    }
    return d;
  };

  // loadFiles loads the files of list once the worker is ready. A
  // catalog picked on its own is compiled instead, and an inventory
  // picked on its own is kept, as refresh names it when it replaces one.
  const loadFiles = async (list, refresh = '') => {
    const picked = [...list];
    if (picked.length === 0) return;
    await start();
    if (!ready()) {
      tell('Nothing was loaded: ' + why());
      return;
    }
    if (compiling) {
      tell('Nothing was loaded: a catalog is compiling in this tab. Wait until it is done, then load them again.');
      return;
    }
    if (refresh || picked.some(isInventory)) {
      if (picked.length > 1) {
        tell('Nothing was loaded: ' + (picked.find(isInventory) || picked[0]).name + ' is an inventory. Load it on its own: an inventory is read one file at a time, not loaded with other files.');
        return;
      }
      await keepInventory(picked[0], refresh || picked[0].name);
      return;
    }
    const what = picked.map((f) => f.name).join(', ');
    progress('Reading ' + what + '…');
    const kinds = await Promise.all(picked.map(kindOf));
    if (kinds.includes('catalog')) {
      if (picked.length > 1) {
        tell('Nothing was loaded: ' + picked[kinds.indexOf('catalog')].name + ' is a catalog. Pick it on its own: a catalog is compiled, not loaded with other files.');
        return;
      }
      await compile(picked[0]);
      return;
    }
    await load(what, picked.map(fromDisk));
  };

  section.addEventListener('change', (e) => {
    const t = e.target;
    if (t.id === 'own-csv' || t.id === 'own-jsonl' || t.dataset.refresh) {
      card = t.closest('.loader, .own-item');
      loadFiles(t.files, t.dataset.refresh || '').catch(failed).finally(() => { t.value = ''; });
    }
  });

  // Files dropped on the section load as if picked: some browsers
  // (embedded ones among them) open no dialog for a file input.
  const carriesFiles = (e) => e.dataTransfer && [...e.dataTransfer.types].includes('Files');
  let over = 0;
  section.addEventListener('dragenter', (e) => {
    if (!carriesFiles(e)) return;
    over++;
    section.classList.add('dropping');
  });
  section.addEventListener('dragleave', (e) => {
    if (carriesFiles(e) && --over <= 0) {
      over = 0;
      section.classList.remove('dropping');
    }
  });
  section.addEventListener('dragover', (e) => {
    if (!carriesFiles(e)) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = 'copy';
  });
  section.addEventListener('drop', (e) => {
    if (!carriesFiles(e)) return;
    e.preventDefault();
    over = 0;
    section.classList.remove('dropping');
    card = null;
    loadFiles(e.dataTransfer.files).catch(failed);
  });

  // fetchAsset is one of this release's assets, url, as an ArrayBuffer;
  // what names it in the error that says why it could not be had.
  const fetchAsset = async (url, what) => {
    let r;
    try {
      r = await fetch(url);
    } catch {
      throw new Error(what + ' could not be downloaded: this server could not be reached, and this browser may be offline.');
    }
    if (r.ok) return r.arrayBuffer();
    const server = r.headers.get('Nitrovin-Release');
    throw new Error(what + ' could not be downloaded: this server answered HTTP ' + r.status + (server && server !== release
      ? ', as it now runs another release of nitrovin than this page. Update the translator in this browser (Update now, or close every nitrovin tab), then try again.'
      : '. Reload the page and try again.'));
  };

  // EPA's vocabulary, from this release's assets: one click.
  section.addEventListener('click', (e) => {
    const button = e.target.closest && e.target.closest('#load-epa');
    if (!button) return;
    if (!ready()) {
      tell('Nothing was loaded: ' + why());
      return;
    }
    card = button.closest('.loader');
    load("EPA's vehicle names", [{ name: button.dataset.file, read: () => fetchAsset(button.dataset.url, "EPA's vehicle names") }]).catch(failed);
  });
})();
