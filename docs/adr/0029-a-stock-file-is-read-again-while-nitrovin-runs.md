# A stock file is read again while nitrovin runs

`nitrovin serve` reads a stock file again when the file at its path changes, and
serves the new one in place of the old with no restart
([#415](https://github.com/joshuasprow/nitrovin/issues/415)). It amends ADR 0011
("files load once… no reload in `serve`") and ADR 0019 ("a new file means a
restart") for stock files only, as ADR 0020 amended them for a connector.
Vocabularies, extension sets, spines and the catalog still load once.

## Why

ADR 0020 gave stock its freshness one way: a connector reads the source's
database at request time. That ties every answer to the database's speed at that
moment. The first user's yard is a view over its warehouse, read inside the
connector's 1 s statement timeout. A vehicle with many yard rows ran past it, the
yard list answered `unavailable`, and the caller showed its customer an error: 5
of 66 fitment requests in six hours, and 4 of 59 on a replay.

The yard's rows change only when its sync runs, every 15 minutes. Reading them on
every request bought no freshness, and cost availability. A stock file answers
from memory and cannot time out, but ADR 0019 made a new file a restart, which a
deployment cannot do every 15 minutes: a restart loads the catalog again and
drops requests in flight.

## The rule

**What is read again.** Every stock file with rows, shelf or yard. Never a
vocabulary, an extension set, a spine or the catalog: a stock file links against
those, so they stay as loaded. Never a connector's file, which has no rows.

**When.** `serve` looks at each stock file's path every second, and reads a file
whose path holds another file, size or modification time than the one it last
read, once that has kept still for one more look. `SIGHUP` reads every stock
file at once, changed or not. A reload follows its file by one to two seconds.

**What a reload does.** It reads the file, links it against the loaded
vocabularies and catalog, decodes its yard VINs, builds its index and measures
its drift, exactly as a load does. Only then does it take the old file's place.

**A request sees one or the other.** The loaded sources are one value, replaced
whole. A fit, a batch and a `stocked` each take it once and answer every stock
list from it, so no answer holds rows of the old file beside a total or a time
of the new one. Files read by one reload are swapped in together. A request in
flight finishes on the files it began with, and no request waits for a reload.

**A faulting file is refused.** A file that does not read or link, or cannot be
read at all, changes nothing: the file before it stays served, and the reason is
recorded. So does a file that is no longer the source that loaded: another
`name`, the other `source`, or a connector's header. Those change the namespace
or how a source is read, which is a restart's to do. Drift never refuses, as at
load. A refused file is read again when it changes, never before.

**What a new file may change.** Its `version`, `as_of`, `release`, `fields`,
`pin` and rows.

**`/v1/info` says what is served.** A stock file's entry is always the file
served: its `version`, `blake3`, `rows`, `as_of`, `fields`, `pin` and `drift`.
It gains `reload`, the latest reload's `outcome` (`swapped`, `unchanged` or
`refused`), the time `at` which the file was read, and a refusal's `reason`: the
first fault, and how many follow it. A file served as it loaded and never read
again has no `reload`.

**Each reload is a log line** on stderr, and in PostHog Logs when the export is
on: the file served after it (version, rows, `as_of`), how long it took, and its
count of drift findings, whose examples `/v1/info` lists; or a refusal's reason.

**Only `serve` watches.** `stdio` and `mcp` end with their input, and a hangup
has to end a process a terminal started. A C library handle stays immutable
(ADR 0011). In Go, `Translator.ReloadStock` reads the files again whenever its
caller asks.

**Replace a file by a rename.** A file renamed over the old one is whole at
every look. One written in place is read when it stops changing, which is why
a changed file waits one look; a writer that pauses for longer than a second
mid-file can still be read half written, and is then either refused as a fault
or, when the pause falls on a line's end, served short until the next look.

## A yard exported from its database

The first user's yard is deployed as a stock file, in place of its `yard`
connector (ADR 0020): its warehouse renders the relation the connector read to a
file after each sync, and every instance reads the file again when it arrives.
Any deployment with a `yard` connector can do the same. To answer as the
connector does, the file follows these rules, each because of how the two
sources differ:

- **`decoded` only when make, model and year are all present.** The connector
  reads a decode only whole.
- **`vin` only on a decoded row.** A file decodes the VIN of a row with no decode
  as it loads and matches the row by that; the connector never decodes, and
  matches such a row by its catalog vehicle.
- **`vehicle` and `year` only together, and only for a vehicle its vocabulary
  has.** A file refuses a vehicle the vocabulary lacks and a year alone; the
  connector matches neither.
- **A row left with no route is left out**, as is a row with no `id` or
  `location`. A file refuses each, and the connector never answers one.
- **Lines in `id` order, collated `"C"`.** That is the connector's order, and a
  file answers in its lines' order.
- **`fields` as the relation has them, with the connector's `fields` and `pin` in
  the header.** A file serves a line's fields as written.

`TestExportParityPostgres` renders a relation holding a row for each rule and
holds the file to the connector: the same rows, order, totals, pages, routes,
decodes and fields for every fit, a batch and `stocked`.

**What still differs is what the rules leave out.** The connector answers a row
with every column it has, matched or not; the file's row has no `vin` where its
source had no decode, and no `vehicle` or `year` where they named nothing. The
connector's rows each carry their own `as_of`; a file has one, in its header,
which is when it was rendered. And the source block says `file`, not `live`.

**The connector stays.** A source whose relation answers inside its timeout, or
whose rows must be as fresh as the request, is still a connector, and the two
load side by side. Putting a connector's header back in place of the file is the
way back, and takes a restart.

## Measured when built

A yard file of 12,000 rows and 6.4 MB (an Apple M5 Pro): 22 ms to read, link,
index and swap; 7 ms to find it unchanged. A fit paging 50 of a fitment's 3,200
yard rows from it takes 0.2 ms, and `stocked` 0.4 ms.

## Considered options

- **Raising the connector's statement timeout.** The slow requests would answer,
  slowly, and the next heavier vehicle would time out again.
- **Caching the connector's answers.** ADR 0020 refused it: a cache of lookups is
  stale per key, with no time a caller can read. A file has one `as_of`.
- **A restart per file.** It loads the catalog again, drops requests in flight,
  and happens every 15 minutes on every instance.
- **Reloading every file.** A vocabulary or a catalog changes what every other
  file links against, so one reload would have to rebuild them all at once.
  Nothing has asked for it, and ADR 0011's reason for loading once still holds
  for them.
- **A new stock file appearing in a watched directory.** It would add a name
  while nitrovin runs. The namespace is fixed at load.
- **An HTTP route that triggers a reload.** `/v1` has no route that changes the
  server, and no authentication to guard one.
- **A file-notification library.** A dependency, with a different mechanism per
  platform and none on some shared volumes, to save one `stat` a second a file.
- **Swapping each source on its own.** One fit reads a shelf and a yard, and
  pages a list in several lookups; a swap between two of them would mix files.
- **Dropping the rows of a faulting file and serving the rest.** A stock file
  that loads is whole; a short one would look like stock that sold.
- **A `vin` the file does not decode.** It would let the exported file keep every
  VIN the connector answers. It is a new field in the stock file's format for
  rows the connector could never match by VIN anyway.

## Consequences

- `SIGHUP` no longer ends `nitrovin serve`. It reads the stock files again, and
  with none loaded says so and does nothing.
- An answer's stock can now differ between two requests to one `serve` with no
  connector loaded. A caller that reads a list's source block already has its
  `as_of`.
- Instances of one deployment serve different stock for as long as their files
  differ. `/v1/info` says which file each one serves.
- A deployment that replaces its file must check it before it does: a faulting
  file is refused on every instance, which keeps serving the old one, and only
  `/v1/info` and the log say so. `nitrovin vocab check` reads a stock file
  beside the vocabularies it links against.
- `Translator.Drift` and `AllDrift` stay the drift of the files as they loaded.
  A reloaded stock file's drift is in `Info` and in `ReloadStock`'s answer.
- `/sw.js` no longer names a server's stock source's version or hash
  (ADR 0013). Its bytes are the browser's test for a new worker, and those two
  now change with every reload; no page read either. It still names each
  source, what it holds and the fields its header declares.
- The stock file's format is unchanged, and so is every answer but `/v1/info`'s,
  which gains `reload`.
