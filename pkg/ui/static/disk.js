// nitrovin's IndexedDB in the browser (ADR 0013, ADR 0023), imported by
// the Service Worker (/sw.js, before worker.js) and by the catalog
// compiler (compile.js), after the release's config (self.nitrovinConfig).
// It sets self.nitrovinDisk, what the module's Library calls (ui.Disk).
//
// - "nitrovin": files (records, by name), texts (by blake3) and indexes
//   (by release and blake3); a change is one transaction over the three.
// - "nitrovin-catalog": the browser's one compiled catalog, a database of
//   its own so that an older release, which opens "nitrovin" at version
//   1, still can. catalog's "catalog" is its record and the key of
//   its parts; parts are files kept in Blobs of a MiB, by [key, n], each
//   read back as one Blob: the compiled catalog, and the compile's
//   scratch files while it runs. Neither Go nor the page ever holds a
//   whole file. A compile writes its catalog's parts under a key of its
//   own and commits them in one transaction, which drops the parts of
//   the catalog it replaces; a compile that stopped half way leaves parts
//   no record keeps, which the next compile drops (clearParts).
// - "nitrovin-inventory": a visitor's inventory files (#429), a database
//   of its own as the catalog's is: files (records, by name), texts (each
//   file's bytes, by name) and maps (each column map, JSON, by its
//   header's key). Removing a file, or replacing it with one of another
//   header, drops its header's column map too, unless another file kept
//   has the same header.
// - "nitrovin-state" is not opened: a browser that held files before the
//   page showed every vocabulary keeps in it the targets its visitor
//   ticked, which nothing reads or writes any more. It is left as it is.
'use strict';

// opener opens database name once per script, upgrade making its stores.
// A page that deletes or upgrades the database closes this connection
// (versionchange) instead of waiting on it, and the next use opens it
// again.
function opener(name, upgrade) {
  let opening = null;
  return () => {
    if (!opening) {
      opening = new Promise((resolve, reject) => {
        const r = indexedDB.open(name, 1);
        r.onupgradeneeded = () => upgrade(r.result);
        r.onsuccess = () => {
          const d = r.result;
          d.onversionchange = () => {
            d.close();
            opening = null;
          };
          resolve(d);
        };
        r.onerror = () => reject(r.error);
      });
      opening.catch(() => { opening = null; });
    }
    return opening;
  };
}
const filesDB = opener('nitrovin', (d) => {
  d.createObjectStore('files', { keyPath: 'name' });
  d.createObjectStore('texts');
  d.createObjectStore('indexes');
});
const catalogDB = opener('nitrovin-catalog', (d) => {
  d.createObjectStore('catalog');
  d.createObjectStore('parts');
});
const inventoryDB = opener('nitrovin-inventory', (d) => {
  d.createObjectStore('files', { keyPath: 'name' });
  d.createObjectStore('texts');
  d.createObjectStore('maps');
});

// dropMap drops, in t, the column map of key, a header's, once no file
// kept has that header.
async function dropMap(t, key) {
  if (!(await request(t.objectStore('files').getAll())).some((o) => o.key === key)) await request(t.objectStore('maps').delete(key));
}

// tx runs f over the stores of database open in one transaction,
// resolving with f's result once the transaction completes.
async function tx(stores, mode, f, open = filesDB) {
  const d = await open();
  return new Promise((resolve, reject) => {
    const t = d.transaction(stores, mode);
    let out;
    Promise.resolve(f(t)).then((v) => { out = v; }, (err) => { t.abort(); reject(err); });
    t.oncomplete = () => resolve(out);
    t.onerror = () => reject(t.error);
    t.onabort = () => reject(t.error || new Error('the transaction was aborted'));
  });
}

const request = (r) => new Promise((resolve, reject) => {
  r.onsuccess = () => resolve(r.result);
  r.onerror = () => reject(r.error);
});

// COMPILE_LOCK is the Web Lock a compile holds (compile.js): one at a
// time, and what it writes is not left over while it runs.
const COMPILE_LOCK = 'nitrovin-compile';

// READ_TIMEOUT is how long a read of a stored file may take: one that
// never settles would hold every request behind it (the module answers
// one at a time).
const READ_TIMEOUT = 10000;

const indexKey = (blake3) => self.nitrovinConfig.release + '\n' + blake3;
const bytes = (v) => (v === undefined ? null : new Uint8Array(v));
// partsOf is the key range of file key's parts.
const partsOf = (key) => IDBKeyRange.bound([key, 0], [key, Infinity]);

// names is the stored files' names, the compiled catalog's among them,
// read once per script and kept in step with every change.
let names = null;
async function storedNames() {
  if (!names) {
    const files = await tx(['files'], 'readonly', (t) => request(t.objectStore('files').getAllKeys()));
    const c = await tx(['catalog'], 'readonly', (t) => request(t.objectStore('catalog').get('catalog')), catalogDB);
    names = new Set(c ? files.concat(c.record.name) : files);
  }
  return names;
}
// forget makes the next storedNames read them again.
function forget() {
  names = null;
}

self.nitrovinDisk = {
  records: () => tx(['files'], 'readonly', (t) => request(t.objectStore('files').getAll())),
  index: (blake3) => tx(['indexes'], 'readonly', (t) => request(t.objectStore('indexes').get(indexKey(blake3)))).then(bytes),
  putIndex: (blake3, index) => tx(['indexes'], 'readwrite', (t) => request(t.objectStore('indexes').put(index.buffer, indexKey(blake3)))),
  text: (blake3) => tx(['texts'], 'readonly', (t) => request(t.objectStore('texts').get(blake3))).then((v) => {
    if (v === undefined) throw new Error('its text is not stored');
    return bytes(v);
  }),
  // change puts [{record, text, index}] and deletes the records named
  // remove, a text or index no record keeps any more going with them.
  change: async (put, remove) => {
    await tx(['files', 'texts', 'indexes'], 'readwrite', async (t) => {
      const files = t.objectStore('files'), texts = t.objectStore('texts'), indexes = t.objectStore('indexes');
      const before = await request(files.getAll());
      for (const name of remove) await request(files.delete(name));
      for (const p of put) {
        await request(files.put(p.record));
        await request(texts.put(p.text.buffer, p.record.blake3));
        await request(indexes.put(p.index.buffer, indexKey(p.record.blake3)));
      }
      const kept = new Set((await request(files.getAll())).map((r) => r.blake3));
      for (const r of before) {
        if (!kept.has(r.blake3)) {
          await request(texts.delete(r.blake3));
          await request(indexes.delete(indexKey(r.blake3)));
        }
      }
    });
    forget();
  },

  // read is bytes [start, end) of blob, a File or a Blob IndexedDB keeps;
  // after READ_TIMEOUT it fails with a ReadTimeout.
  read: (blob, start, end) => {
    let timer;
    const late = new Promise((_, reject) => {
      timer = setTimeout(() => reject(new Error('ReadTimeout: this browser did not read its stored file in ' + READ_TIMEOUT / 1000 + ' s')), READ_TIMEOUT);
    });
    return Promise.race([blob.slice(start, end).arrayBuffer().then((b) => new Uint8Array(b)), late]).finally(() => clearTimeout(timer));
  },
  // putPart keeps part n of file key.
  putPart: (key, n, part) => tx(['parts'], 'readwrite', (t) => request(t.objectStore('parts').put(new Blob([part]), [key, n])), catalogDB),
  // parts is file key, its parts as one Blob.
  parts: (key) => tx(['parts'], 'readonly', (t) => request(t.objectStore('parts').getAll(partsOf(key))), catalogDB).then((ps) => new Blob(ps)),
  dropParts: (key) => tx(['parts'], 'readwrite', (t) => request(t.objectStore('parts').delete(partsOf(key))), catalogDB),
  // clearParts drops every part the stored catalog does not keep.
  clearParts: () => tx(['catalog', 'parts'], 'readwrite', async (t) => {
    const c = await request(t.objectStore('catalog').get('catalog'));
    const parts = t.objectStore('parts');
    for (const key of new Set((await request(parts.getAllKeys())).map(([k]) => k))) {
      if (!c || key !== c.parts) await request(parts.delete(partsOf(key)));
    }
  }, catalogDB),
  // leftBytes is the size of the parts the stored catalog does not keep.
  leftBytes: () => tx(['catalog', 'parts'], 'readonly', async (t) => {
    const c = await request(t.objectStore('catalog').get('catalog'));
    const parts = t.objectStore('parts');
    const keys = await request(parts.getAllKeys());
    const left = keys.filter(([k]) => !c || k !== c.parts);
    if (left.length === 0) return 0;
    const all = await request(parts.getAll());
    return all.filter((_, i) => !c || keys[i][0] !== c.parts).reduce((n, b) => n + b.size, 0);
  }, catalogDB),
  // catalog is the stored catalog, {record, blob}, or null.
  catalog: () => tx(['catalog', 'parts'], 'readonly', async (t) => {
    const c = await request(t.objectStore('catalog').get('catalog'));
    if (!c) return null;
    return { record: c.record, blob: new Blob(await request(t.objectStore('parts').getAll(partsOf(c.parts)))) };
  }, catalogDB),
  // commitCatalog makes file key the stored catalog, recorded as record,
  // dropping the parts of the one it replaces.
  commitCatalog: (key, record) => tx(['catalog', 'parts'], 'readwrite', async (t) => {
    const store = t.objectStore('catalog');
    const before = await request(store.get('catalog'));
    if (before && before.parts !== key) await request(t.objectStore('parts').delete(partsOf(before.parts)));
    await request(store.put({ record, parts: key }, 'catalog'));
  }, catalogDB),
  removeCatalog: () => tx(['catalog', 'parts'], 'readwrite', async (t) => {
    const store = t.objectStore('catalog');
    const c = await request(store.get('catalog'));
    if (!c) return;
    await request(t.objectStore('parts').delete(partsOf(c.parts)));
    await request(store.delete('catalog'));
  }, catalogDB),

  // The inventory files (ui.InventoryDisk).
  inventories: () => tx(['files'], 'readonly', (t) => request(t.objectStore('files').getAll()), inventoryDB),
  // inventoryText is file name's bytes, null when none is kept.
  inventoryText: (name) => tx(['texts'], 'readonly', (t) => request(t.objectStore('texts').get(name)), inventoryDB).then(bytes),
  // putInventory keeps record and its text, replacing the file of its
  // name (dropMap).
  putInventory: (record, text) => tx(['files', 'texts', 'maps'], 'readwrite', async (t) => {
    const files = t.objectStore('files');
    const before = await request(files.get(record.name));
    await request(files.put(record));
    await request(t.objectStore('texts').put(text.buffer, record.name));
    if (before) await dropMap(t, before.key);
  }, inventoryDB),
  removeInventory: (name) => tx(['files', 'texts', 'maps'], 'readwrite', async (t) => {
    const files = t.objectStore('files');
    const r = await request(files.get(name));
    if (!r) return;
    await request(files.delete(name));
    await request(t.objectStore('texts').delete(name));
    await dropMap(t, r.key);
  }, inventoryDB),
  // columnMap is the column map kept by key, JSON, null when none is.
  columnMap: (key) => tx(['maps'], 'readonly', (t) => request(t.objectStore('maps').get(key)), inventoryDB).then((v) => (v === undefined ? null : v)),
  putColumnMap: (key, m) => tx(['maps'], 'readwrite', (t) => request(t.objectStore('maps').put(m, key)), inventoryDB),
};
