# Request-time stock: a Postgres connector declared as a stock file

A stock source (ADR 0019) can be read from Postgres at request time, so a yard's
rows and photos are as fresh as its database. This is decided on
[Request-time stock](https://github.com/joshuasprow/nitrovin/issues/227), on
[the fitment and stock map](https://github.com/joshuasprow/nitrovin/issues/221).
It amends ADR 0011 ("files load once… and never change while nitrovin runs") for
stock only, and the glossary's opening line. Fitment still loads from files
(ADR 0017), and its reader leaves room for a connector without one being built.

## Declaring a connector

A connector is a `kind: "stock"` file (ADR 0019) with a header and no lines:

```json
{"format":1,"kind":"stock","name":"shelf","version":"1","source":"shelf","catalog":"parts-catalog",
 "connector":{"postgres":{"relation":"stock.shelf_parts","release_relation":"stock.catalog_release",
   "dsn_env":"NITROVIN_STOCK_SHELF_DSN","statement_timeout_ms":1000,"max_connections":4}}}
```

- **Loading.** It loads through `--vocab` like every file, in the one namespace,
  with no new flag. Two sources with one name are a fault (ADR 0011).
- **Credentials.** The DSN comes only from the environment variable the header
  names, so the file carries no secret. Neither `/v1/info` nor any answer shows a
  DSN, host or user. Both show the source's name, `connector: "postgres"`, the
  relation and its status.
- **Freshness.** A connector's rows change while nitrovin runs. That is the
  amendment to ADR 0011, and only stock may do it.

## The relation's shape

nitrovin dictates column names, never SQL. It runs fixed, parameterised `SELECT`s
against the named relation, which is a table or view of the source's choosing:

| Source | Columns |
| --- | --- |
| `shelf` | `id`, `location`, `type`, `number`, `side` (all three null on a row with no number), `part_type` (a spine id, for rows with no number), `vehicle_<field>` for each field of the catalog's vehicle vocabulary, `year`, `fields` (jsonb), `as_of` (optional) |
| `yard` | `id`, `location`, `decoded_make`, `decoded_model`, `decoded_year`, `vehicle_<field>`, `year`, `fields` (jsonb), `as_of` (optional) |
| release | one row, column `release` |

The connector never decodes: a yard relation carries its decodes, which the
source refreshes itself, for example by calling nitrovin's batch decode.

**Lookups and indexes.** These are the lookups, and the indexes the documentation
says a source should have:

- shelf, by fitment keys: `(type, number, side)`;
- shelf, rows with no number: `(part_type, vehicle_<fields>, year)`;
- yard, by vPIC model: `(decoded_model, decoded_year)`;
- yard, by catalog vehicle: `(vehicle_<fields>, year)`.

All the stock lists of one answer are fetched together: at most one query per
source and list kind, each bounded by the page.

**Through a barrier (amended, [#306](https://github.com/joshuasprow/nitrovin/issues/306)).**
Each key reaches the relation as a restriction on the relation's own columns, with
the key's values as parameters: every condition on the relation sits in a subquery
`LATERAL` to the key, fenced with `OFFSET 0` so that the planner cannot pull it up.
A lookup is one index probe per key, and a `security_barrier` relation keeps the
indexes above, as a table or a plain view does. Where no index can serve a key, the
lookup reads the relation once per key, where a join read it once per lookup.

- **Why not a join.** As first built, a lookup joined the relation to its keys.
  Postgres never flattens a `security_barrier` view, and pushes no join condition
  into a subquery it did not flatten, so no key reached the view's tables and every
  lookup computed the whole view. The first user measured it on its shelf view of
  153,119 rows, for three fitment keys, first run then warm: 25 ms and 1.0 ms as a
  plain view, 55 s and 22 s behind a barrier, against the 1 s statement timeout. The
  documentation's own advice for the connection's role, a `security_barrier` view,
  would have made its shelf lists `unavailable`.
- **The fence is required.** Without it Postgres pulls a simple lateral subquery up,
  and its conditions are join conditions again.
- **A relation column goes only to leakproof functions.** A barrier passes a
  restriction to its tables only when every function in it that takes a relation
  column is leakproof. A function of the request's values alone needs no mark: the
  location filter's `cardinality` is not leakproof, and passes. The lookups give a
  column to text and integer equality, `IS NULL`, `IS NOT DISTINCT FROM`, `= ANY` on
  text, and integer `>=` and `<=`. A new condition has to keep to leakproof
  functions of a column too, or it stays above the barrier and the lookup scans. The
  casts that build a result's columns are not conditions.
- **A `character` equality key column is held to the key as `character` first.**
  Postgres compares a `character` column with a text key as text, through a cast
  that is not leakproof and that no index on the column serves, so on a plain
  relation too the fenced lookup scanned once per key. For the columns a lookup
  holds to a key by equality (`type`, `number`, `part_type`, the vehicle columns)
  it therefore adds the `character` comparison, which is leakproof and indexed,
  beside the text one. A `character` `side` or `location` keeps the text comparison
  alone, above a barrier: neither makes the probe. The added comparison changes no
  answer: the text comparison is true only of a key equal byte for byte to the
  value without its padding, so of a key ending in no space, and of those the
  `character` comparison, which ignores trailing spaces on both sides, is true too.
  That holds under a deterministic collation only (under one where a no-break space
  equals a space, a value ending in the first equals as text a key ending in the
  second, and not as `character`), so the column check reads each column's
  collation and a `character` column of a nondeterministic one keeps the text
  comparison alone.
- **The price is a scan per key where no index serves it.** The planner cannot turn
  a fenced subquery into one hash join, so a relation with no index on a key column
  is read once per key: an unindexed table, a key column the view computes with no
  matching expression index, a key column that is an aggregate's result, a view
  with `LIMIT`, `OFFSET` or a window function not partitioned by the key, a
  `character` key column of a nondeterministic collation. On a plain table of
  150,000 rows with no index (Postgres 17, shelf by fitment, warm): 8.0 ms, 8.1 ms
  and 8.2 ms as a join for 1, 10 and 40 keys; 8.9 ms, 80 ms and 375 ms as built. The
  documentation says which relations these are.
- **The plan is tested, not the time.** Fixture-sized tables never show the cost.
  `pkg/stock/pg` holds each of the four lookups to its index, with an index
  condition on the key's columns, through the worked view's barrier, the fitment
  lookup through a plain view as well, and both shelf lookups over `character`
  columns, on a table and behind a barrier.
- **Measured when built**, on a synthetic shelf of 150,000 rows behind the worked
  view's barrier (Postgres 17, three fitment keys of one number, first run then
  warm): 9.1 ms and 8.7 ms as a join, by a parallel scan of the table; 0.13 ms and
  0.06 ms as built, which is what the plain view takes either way. Behind a barrier
  view that works per row (two tables in a `UNION ALL`, two joins, an anti-join and
  an aggregate per row): 298 ms and 282 ms as a join, 0.29 ms and 0.14 ms as built.
  With `character` key columns, indexed, and 40 keys (warm): 14 ms through a plain
  view and 16 ms behind a barrier as a join, which no index served either; 677 ms
  and 960 ms fenced with the text comparison alone; 0.33 ms through both as built.

**At first connection** nitrovin checks the relation's columns against
`information_schema`. A missing or mistyped column makes the source `unavailable`,
with the reason. Nothing guesses.

## Reading and failure

- Every query runs in a `READ ONLY` transaction.
- Defaults, each settable in the header: `statement_timeout` 1 s,
  `max_connections` 4, connect timeout 2 s.
- **A database down at start does not stop nitrovin.** The source answers
  `unavailable` and retries at most every 5 s, so a dead database does not pile up
  connections.
- **A slow or failed query fails only its stock list.** The list answers
  `unavailable` with a reason (ADR 0019), and the rest of the answer stands.
- **Nothing is cached.** A request-time source is read at request time.

## Files and connectors together

Sources are named and independent, with no precedence. A list holds the rows of
every loaded source of its kind, each row tagged with its source, and the answer
carries each source's block.

## Surfaces, driver and licence

The connector works wherever a stock file does in the Go binary: `serve`, stdio,
the CLI and MCP. The C library and the browser (ADR 0013) read stock files only,
so neither carries a database driver.

The driver is `pgx/v5` (MIT). Through `pgxpool` it adds about 0.5 MB to a 75 MB
binary and 16 packages. It lives in its own package, `pkg/stock/pg`, which
`pkg/vocab` never imports, so the WebAssembly build is unchanged.

## Testing

CI runs the connector against a Postgres service, as the oracle tests already do:

- the synthetic shelf and yard rows (ADR 0019's fixtures) are loaded into views;
- the connector's answers must equal the same rows loaded as files, with the same
  candidates in the same order;
- an unreachable database must answer `unavailable`;
- a missing column must be reported.

## What "offline" still promises

The glossary's opening line becomes: "A decoder that turns a VIN into the vehicle
NHTSA's vPIC says it is, shipped as one binary with its data inside. It translates
names and answers fitment from files it loads, and reads stock from a database
only when a stock source says to."

Decode, translate and fitment never touch the network. Only a configured
connector does.

## Considered options

- **Flags per connector** (`--stock name=…`): a second way to name sources, beside
  files.
- **The source's own SQL per lookup:** nitrovin would run a caller's code, which
  the vocabulary map ruled out (plugins are data, not code).
- **Refusing to start without the database:** it turns a stock outage into a
  decode outage.
- **Caching answers:** stale stock, which is what a request-time source exists to
  avoid.
- **A driver in the C library:** the library's size and its dependency-free build
  for a feature only a server uses.
- **Precedence between a file and a connector:** names already keep sources apart.

## Consequences

- [#243](https://github.com/joshuasprow/nitrovin/issues/243) builds stock on one
  interface. A connector ticket adds `pkg/stock/pg` behind it.
- The documentation lists the columns and indexes, and gives a worked view over a
  synthetic schema.
- Measured when [#245](https://github.com/joshuasprow/nitrovin/issues/245) built
  it: `pgxpool` adds 4.3 MB to the 75.4 MB release binary (`-trimpath
  -ldflags='-s -w'`), not 0.5 MB, most of it pgx's type codecs and the
  `golang.org/x/text` tables its SCRAM password normalisation links. The C
  library and the WebAssembly build are unchanged.

## Amendment (2026-11-20): a batch's fitment keys share their lookups

[#354](https://github.com/joshuasprow/nitrovin/issues/354): "all the stock lists
of one answer are fetched together" left a batch of fitment keys one lookup per
key, in turn. A part's candidates are many fitments of the same vehicles, so a
caller paging each candidate's yard asks for those vehicles' rows once per key.
The first user's dev warehouse, a pickup's side mirror: 44 fitment keys, 8,467 yard
rows, through its `security_barrier` yard view of about 11,800 vehicles. Each key's
query took 0.1 to 0.3 s, mostly planning the view and reading its rows, and the
batch took 6 to 9 s on the server, past a 5 s caller's wait and, under load, past
the 1 s statement timeout of single keys.

- **A batch's fitment keys share one lookup per source, kind and page.** Fit
  answers each request of a batch, then looks up every fitment key's stock lists at
  once: those that page from their first row with the same `limit` and `location`
  go in one call, each list its own `Result`. A later page stays a call of its own:
  a call pages several lists only from their first row, as before. Answers are
  unchanged byte for byte. A lookup that fails now leaves every list of its call
  unavailable, a whole batch's where it left one key's.
- **The yard lookup reads each key once.** Each vPIC model and catalog vehicle the
  lists name is read once, in the union of their years for it, and each list keeps
  the rows in its own years, by a join on the rows read, outside the fence, where
  no barrier can hold it back.
- **Each row is sent once.** A lookup answers each list's total in a row of its
  own, then each row in any list's page once, with the lists whose pages hold it,
  in `id` order. The shelf lookups use the same shape.
- **Measured** on the same warehouse, under its other load, three rounds each,
  `EXPLAIN (ANALYZE, TIMING OFF)` as a superuser rather than the connector's role:
  the 44 lookups as built, 6.1, 7.2 and 7.6 s summed, 384,160 shared buffers; the
  one lookup, 0.52, 0.69 and 0.89 s, 38,505 buffers and 813 result rows for
  8,467. A `POST /v1/fit` of the 44 keys, from outside the warehouse's network:
  8.5 to 18.1 s before, one run with lists `unavailable`; 0.37 to 0.91 s after,
  and 1.4 s for a server's first request, which connects and checks the columns.
- **What is left is the view's rows.** The one lookup reads 769 vehicles, each
  through the view's joins; the view, not the lookup, sets that price.

## Amendment (2026-12-03): a file read again is the other way to fresh stock

[ADR 0029](0029-a-stock-file-is-read-again-while-nitrovin-runs.md): a connector was
the only way to stock that changes while nitrovin runs, and it ties each answer to
its database's speed at that moment. A stock file is now read again when it
changes, so a source can render its relation to a file after each sync and be
served from memory. That is how the first user's yard is deployed, in place of its
connector: its view ran past the statement timeout for vehicles with many rows.
ADR 0029 lists what such a file must do to answer as the connector does, and
`TestExportParityPostgres` holds it to that. The connector is unchanged, and stays
the way to rows that must be as fresh as the request.

## Amendment (2026-12-17): acceptance reads a relation whole, through a cursor in one snapshot

[#441](https://github.com/joshuasprow/nitrovin/issues/441): an acceptance scores a
source whole, so a connector lists its every row with an `id` and a `location`
(`stock.Lister`), a page at a time, holding no more than a page.

- **One snapshot a reading.** The reading is one `REPEATABLE READ`, `READ ONLY`
  transaction, held until the acceptance has scored the last page, and every page
  reads the snapshot taken when it opened. A scoreboard sums dollars, so its rows
  have to be the relation's at one moment: pages read one at a time, each in its
  own snapshot, count a row twice or not at all when a sync moves it between them,
  and mix a reprice before and after. A stable key bound (the rows at or below the
  greatest `id` when the reading opened) keeps no row from being counted twice, but
  still mixes rows changed between pages, and a relation's `id`s need not be
  unique.
- **A cursor, not a keyset.** The reading declares a cursor over the relation, with
  no `ORDER BY`, and each page is one `FETCH` of 1,000 rows under the statement
  timeout. Synchronized scans are off in the transaction, and a cursor never runs
  in parallel, so two readings of unchanged rows read them in the same order while
  the relation's plan and physical layout are unchanged, and an acceptance's pages
  hold from one request to the next. That is all the order promises: an `ANALYZE`
  that re-plans a view's join (a hash join where a nested loop was), or a `VACUUM
  FULL`, `CLUSTER` or `pg_repack` that rewrites a table under it, may read the
  same rows in another order, and pages from before the change do not hold after it.
- **Lookups keep a connection.** A source holds at most
  `max(1, max_connections - 1)` readings open at once, a token each, taken under
  the request's context before the reading asks the pool for a connection and
  given back when it ends.
  Readings are as long as an acceptance, so without the bound concurrent ones
  could take every connection and leave fit, stock and stocked lookups waiting
  them out. A reading that finds no token by its bound (the connect and statement
  timeouts, as a lookup's connection) answers the source `unavailable`, `all N of
  the readings of its rows it allows at once were open until this one's deadline`.
  At `max_connections` 1 the one connection serves both, as before.
- **Why not a keyset.** The first build paged by `id`, `WHERE id > $last ORDER BY
  id FETCH FIRST 1000 ROWS WITH TIES`, a query a page, for an index on `id` to
  answer. Postgres never flattens a `security_barrier` view, so no index orders the
  view's rows: each page sorted every row after the last one (an external merge
  sort, since `WITH TIES` allows no bounded sort), and a reading cost the relation's
  size squared over the page. Measured on a barrier view of 135,000 rows over a
  150,000-row table (Postgres 17, as the role that reads it, cold after a restart,
  then warm), each 1,000-row page: 55 ms and 59 ms for the first, 33 ms for one
  halfway; about 4 s for the reading's 135 pages, by those, and, extrapolated,
  past the 1 s statement timeout per page at a few million rows. An ordered cursor
  sorts once, at its first `FETCH`: 148 ms and 139 ms. `OFFSET` paging reads every
  row before the page, every page.
- **Measured as built**, on the same view and on the worked yard view over 150,000
  vehicles, as that role, through `List` and `Next` from Go: the shelf's 135 pages
  in 285 ms cold and 241 to 280 ms warm, the slowest page 8 ms cold and 3 ms warm;
  the yard's 150 pages in 321 ms cold and 262 to 300 ms warm. Opening the reading
  takes under 1 ms.
- **The plan is tested by what the scan reads.** A cursor's pages have no plan of
  their own, so `TestListPlansPostgres` asks the reading's own transaction how many
  of the table's rows its scans have returned after each page, through the worked
  view's barrier: no more than the pages listed, the view's other shelf among them,
  and one page more. A sort of the view, or an offset, returns them all at the first
  page.

### Consequences

- A reading holds one of the source's `max_connections` for the whole acceptance,
  and the source's `Close` waits for it; all but one of them at most are readings.
- A reading holds its snapshot as long: it holds back vacuum on a primary, and on a
  hot standby a long one can be cancelled by a conflict with recovery
  (`max_standby_streaming_delay`), which answers the source `unavailable`.
- A page that fails, the statement timeout among the reasons, ends the reading, and
  the acceptance scores none of the source's rows: a source counts whole or not at
  all.
- The reading needs no index and no grant beyond the lookups' `SELECT`; the
  connection's role makes no temporary table and no function.

## Amendment (2026-12-18): a reading reads one page ahead

[#482](https://github.com/joshuasprow/nitrovin/issues/482): a reading fetched a page,
waited while acceptance scored it, then fetched the next, so the database and
nitrovin took turns. On a deployer's shelf of 167k rows, the connection was fetching
in about half of the samples taken during an acceptance, and idle in the rest.

- **One page ahead.** Once `Next` has answered a page, the reading fetches the next
  one on its connection while the caller scores the answered one. The fetch is the
  same `FETCH` on the same cursor in the same transaction, so the snapshot, the
  order and the connection are the reading's as before, and the cap on readings is
  unchanged. At most one page is fetched at a time, and a reading holds at most two:
  the one answered and the one read ahead.
- **Bounds and failure.** A page read ahead is bounded by the connect and statement
  timeouts, as every page is, from when its fetch starts. A fetch that fails ends the
  reading, and the next `Next` answers its failure, so the source is still scored
  whole or not at all. A `Next` whose context ends while it waits for its page answers
  `unavailable` at once and stops the fetch, as a fetch under that context did.
  `Close` while a page is fetched ends the reading when the fetch returns, as before.
- **Measured as built**, on a laptop, against Postgres 17 held to one CPU, scoring a
  167k-row shelf against two profiles with a deployer's vocabularies: 2.6 s before,
  1.6 s reading ahead, with the same CPU. The answers are the same, byte for byte.

## Amendment (2026-12-18): a reading for acceptance selects only the row fields

[#483](https://github.com/joshuasprow/nitrovin/issues/483): a reading selected every
row's whole `fields` object as text, but acceptance reads only the row fields from it
(`vocab.RowFields`: stock number, VIN, vehicle, year, part code, interchange, OE
number, grade, price, location and side). A deployer's shelf of 167k rows carries 15
members a row, so the reading sent 77 MB, half of it members acceptance never reads.

- **A lister that can project.** A `stock.Lister` may also be a `stock.FieldLister`,
  whose `ListFields` takes the names of the members its caller reads. Each row's
  `fields` then holds only those of its members, in the order `List` would give them.
  Acceptance lists through `ListFields` when a source has it, naming the row fields,
  and through `List` when it does not; a stock file is read from memory and has no
  need to.
- **One column a member.** The connector's `ListFields` selects the key columns as
  `List` does, with each named member as a column of its own: `(f -> 'price')::text`,
  where `f` is `fields::jsonb`. A member the row lacks is `NULL` there, and absent
  from the `fields` nitrovin rebuilds. Its value is the text jsonb gives it, so the
  rebuilt object is the whole one less the other members. The names are SQL
  literals in the query's text, which stays one simple query a page.
- **`fields` is computed once a row.** `f` comes from a `LATERAL` subquery fenced
  with `OFFSET 0`. Without the fence, Postgres puts a plain view's expression for
  `fields` in place of every member's column, and a view that builds `fields` with
  `jsonb_build_object` builds it once for each member. Measured on Postgres 17,
  one CPU, 167k rows: 3.0 s against 0.39 s for the whole object; 0.50 s fenced.
- **Measured as built.** With a `jsonb` column, the 167k rows took 0.22 s of the
  database's time as whole objects and 0.24 s as eleven columns, and the reading
  sent 36 MB rather than 77 MB.
- **Lookups are unchanged.** Fit, stock and stocked lookups serve a row's `fields`
  whole, as before; only acceptance's reading projects.
