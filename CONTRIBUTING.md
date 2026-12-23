# Contributing

Issues and pull requests are welcome. This file is for working on nitrovin
itself; using it is the [README](README.md).

## Ground rules

- **Compatibility and interoperability are the goals.** Compatibility is
  answering exactly as NHTSA's vPIC does: its procedure, its output
  shapes. Interoperability is working with other systems: the surfaces,
  vocabularies translating through vPIC's ids, standard formats. When a
  change trades speed or convenience against either, they win; speed has
  a budget to meet, not a race to win.
- **Parity is not negotiable.** A change that alters any decode must keep
  nitrovin equal to NHTSA's procedure, freshened, on every row of every VIN
  ([docs/parity.md](docs/parity.md)). A difference is a decoder bug, unless
  a PR registers a deviation class with a root cause in the dump, a
  mechanical detector and a live-vPIC witness
  ([docs/deviations/](docs/deviations/README.md)). Nothing gets a per-VIN
  excuse.
- **The API contract is `/v1`, additive only.** [docs/api/](docs/api/README.md)
  is the contract every surface follows; change it first, in the same PR.
  Renaming, retyping or removing anything is v2.
- **Hard-to-reverse choices are ADRs** ([docs/adr/](docs/adr)), and words
  are [GLOSSARY.md](GLOSSARY.md)'s. Use its terms (data month, artifact,
  oracle, item, pass) and update it when you add one.
- **Go code lives under `pkg/`, never `internal/`**, and every `pkg/*`
  package is v1 public API but `pkg/ui`, whose Go API, like its `/ui`
  routes, is free to change. Binaries are under `cmd/`.
- **ultravin is a reference, not a source.** Read it, cite it, credit it in
  [NOTICE](NOTICE) and in the file that adopts an idea; never copy its code.
- **Corpora:** commit VINs only with their source credited in the file's
  header. The refresh's generated VINs are never committed.

## Tools

Every tool the scripts and workflows run is pinned once, in
[`mise.toml`](mise.toml), with each platform's download URL and sha256 in
`mise.lock`. With [mise](https://mise.jdx.dev), whose shell hook activates
the pins inside the checkout (direnv is not needed):

```sh
mise install --locked           # refuses a download whose checksum is not mise.lock's
(cd deploy/cloudflare/worker && npm ci)   # wrangler, pinned by its package.json
scripts/tools.sh check          # every tool on PATH reports its pin
```

Without mise, install by hand the versions `mise.toml`'s `[tools]` names,
for what you work on:

| Tool | For |
| --- | --- |
| `go` | everything; `go.mod`'s `go 1.27` is only the floor for `go install` |
| `jq` | the scripts and workflows: jq itself, not a reimplementation such as jaq |
| `zig` | the C library (`scripts/libnitrovin.sh`) and release snapshots |
| `goreleaser` | release snapshots (`goreleaser release --snapshot --clean --skip=sign`) |
| `cosign` | signing and verifying releases |
| `yq` | `release.yml`'s prerelease check |
| `mcp-publisher` (`github:modelcontextprotocol/registry`) | validating and publishing `server.json` |
| `terraform`, `node` | `deploy/cloudflare` (wrangler is the Worker's npm dependency); `node` also runs the MCP Inspector |
| `uv` | Python tooling, such as `uvx openapi-spec-validator docs/api/openapi.yaml` |
| Docker | the oracle (`postgres:17`, by digest), the release image, `wrangler dev`; any current version |

`mise.toml`'s header says what is left unpinned and why, and how to bump a
pin. A weekly check lists newer releases in one issue and bumps nothing.

## Build and test

Go at `mise.toml`'s pin ([Tools](#tools)).

```sh
go build -o nitrovin ./cmd/nitrovin
./nitrovin --version            # nitrovin <Go pseudo-version> (data <month>); +dirty with local changes
go test ./...                   # no data needed: tests that need an artifact or Postgres skip
```

Most tests want an artifact. The one `go.mod` pins is in the module cache
(or download it from
[nitrovin-data](https://github.com/joshuasprow/nitrovin-data/releases), or
build it: [the importer](#the-importer)). Pass it by absolute path:
`go test` runs each package in its own directory. The pin's version names
the data month: `v1.202611.1` is `2026_11`.

```sh
NITROVIN_ARTIFACT=$(go mod download -json github.com/joshuasprow/nitrovin-data | jq -r .Dir)/pkg/embedded/nitrovin.artifact \
  go test ./...
month=$(go list -m -f '{{.Version}}' github.com/joshuasprow/nitrovin-data | sed -E 's/^v1\.([0-9]{4})([0-9]{2})\..*/\1_\2/')
```

That adds, among others, `TestParity` (the engine against the frozen
answer key, in a fraction of a second), the contract's answer-key tests,
and the CLI, HTTP, stdio and MCP tests against the built binary. The tests
that compare against Postgres also need `NITROVIN_PSQL`
([the engine](#the-engine)), and the stock connector's
`NITROVIN_STOCK_PG_DSN` ([Vocabularies](#vocabularies)).

CI runs what a change can affect. Every test workflow cancels its run on a
branch when a newer push supersedes it (`release.yml` and the refresh never
cancel), and none runs for Markdown, `GLOSSARY.md`, `NOTICE` or `docs/`
alone, except the API documents the contract tests read, the deviation
witnesses the oracle reads, and `docs/vocabularies.md`, whose image
recipe `release.yml` builds.

Every pull request runs `gate.yml`, and its `gate` job is the one check
`main` requires. `gate.yml` reads the files the branch changes and, for each
workflow below, whether one is a path that workflow watches. The lists live
in `gate.yml`'s `FILTERS`, read as an `on.<event>.paths` filter is: in order,
`!` excludes and a later pattern includes again. Each workflow runs from
there as a reusable workflow (`workflow_call`) only when it has such a path,
and `gate` fails when any of them failed or was cancelled; a skipped one
counts as passed. The workflows keep their own push, tag, schedule and
dispatch triggers. A new pull request workflow is called from `gate.yml` the
same way, with its paths in `FILTERS` and a `gate` need, never with a
`pull_request` trigger of its own.

- `contract.yml` (schemas, the no-data tests and the `js/wasm` build):
  `pkg/contract`, `pkg/nitrovin`, `pkg/decoder`, `pkg/vocab`, `pkg/fitment`,
  `pkg/ui`, `cmd/nitrovin`, `cmd/nitrovin-epa`, `cmd/nitrovin-sw`,
  `scripts/sw.sh`, `testdata/vocab/`, `docs/api`'s two schemas,
  `openapi.yaml` and `mcp-tools.json`, `go.mod`, `go.sum`,
  `mise.toml`, `mise.lock`, `.github/actions/mise/` and the workflow
  itself. The tests that run the vocabulary fixture, the demo set or the
  EPA sample against the embedded month must pass, not skip, and so must
  `TestModelYearsCounts`, whose counts are each month's own row: on the
  refresh's bump PR they fail it, naming the month, if the new month breaks
  them ([the fixture](#vocabularies)). A month with no row fails with what
  it counted; add the row on `main` and re-run the refresh's failed jobs
  (`gh run rerun <id> --failed`), since the refresh rewrites the bump's
  branch.
- `import.yml`, **Tests**, on `pkg/`, `cmd/`, `go.mod`, `go.sum`,
  `testdata/parity/`, `testdata/vocab/`, `scripts/oracle.sh`, in four
  jobs. *Changed paths* decides whether Postgres is needed. *Artifact*
  always runs, without Postgres, on the artifact `go.mod` pins (read from
  the module cache): the
  contract, CLI, HTTP, stdio, MCP and form tests, `TestParity` offline and
  `TestVinsCoversTheMonth`, each required to pass, not skip, in about two
  minutes. *Postgres* restores the dump and runs the importer's
  `TestPostgres` and every `pkg/decoder` Postgres test, only when the
  branch changes `pkg/decoder`, `pkg/contract`, `cmd/nitrovin-import`,
  `scripts/oracle.sh` or `import.yml`; otherwise it is skipped, which counts
  as passed. `go.mod` and `testdata/parity` alone (the refresh's bump PR)
  take the short path. `gh workflow run import.yml --ref <branch> -f
  full=true` runs Postgres anyway. *Stock connector* starts an empty
  Postgres 17 (the oracle's digest, no dump) and runs every
  `pkg/stock/pg` Postgres test, each required to pass, in about a minute,
  for every path the workflow watches.
- `libnitrovin.yml` (the C library on six native runners, on the pinned
  artifact): `cmd/libnitrovin`, the packages it links (`pkg/stdio`,
  `pkg/nitrovin`, `pkg/contract`, `pkg/decoder`, `pkg/vocab`), `go.mod`,
  `scripts/libnitrovin.sh`, the `testdata/vocab` fixture it loads.
- `oracle-smoke.yml` (the Postgres oracle end to end): `oracle.yml`,
  `scripts/oracle.sh`, `testdata/oracle/`, `docs/deviations/`.
- `release.yml`'s snapshot, benchmarks and the tests of `scripts/release.sh`
  when release files, `bench/vocab`, `docs/vocabularies.md` (its image
  recipe) or `testdata/vocab/fitment/` change, and on dispatch without a tag
  (`gh workflow run release.yml --ref <branch>`). Dispatched with a tag, it
  retries that tag's release ([When a release is red](#when-a-release-is-red)).
- `deploy.yml` (nitrovin.app): `deploy/cloudflare/`, the workflow itself. On
  a pull request, Terraform `validate` and the Worker under `wrangler dev`;
  after each green release, the deploy and its smoke test; weekly, the drift
  check ([deploy/cloudflare/README.md](deploy/cloudflare/README.md)).
- `tools.yml` (the pins): `mise.toml`, `mise.lock`, `.github/actions/mise`,
  any workflow, `scripts/tools.sh`, `scripts/oracle.sh`, the Worker's
  `package.json`. On Linux x64 and macOS arm64, every tool installed afresh
  with `mise install --locked`, `scripts/tools.sh check`, and
  `scripts/tools.sh refuse` (a copy of `mise.lock` with one checksum changed
  must fail to install). Every Monday, the pins with a newer release, in the
  one issue "Tools: newer releases upstream".

A workflow's own file triggers it, and every job that runs a tool installs
it with `.github/actions/mise` (mise, pinned there, installing from
`mise.lock` with `--locked`), so `mise.toml`, `mise.lock` and that action
also trigger every workflow above that installs tools (not the Postgres
job, which follows its own paths). `import.yml` and `libnitrovin.yml` also
run on pushes to `main`, which keep the Go and zig caches warm: an entry a
pull request saves is visible to that pull request alone. The Go cache is
named by the Go version, `go.sum` and the Go sources, and restores the
nearest entry on a miss; zig's global cache by the zig version and
`scripts/libnitrovin.sh`; mise's installs by `mise.toml`, `mise.lock` and
the tools a job asks for.

## The Postgres oracle

`scripts/oracle.sh` restores a month of NHTSA's dump into Postgres 17 and
runs its `spvindecode` over a VIN list, writing an answer key (CSV, every
row the procedure emits per VIN, in a stable order). It decodes in two
modes (ADR 0006): `stock`, the dump as restored, and `freshened`, a copy
with `vpic.wmiyearvalidchars` emptied, which the gates compare against.
The VINs whose two keys differ are the
[`stale-cache`](docs/deviations/stale-cache.md) class; `stale-cache` lists
them, and `recheck` compares every deviation witness with live vPIC, for
the report only. The database's collation is `C` (ctype `en_US.utf8`),
ultravin's oracle contract: `restore` and `decode` refuse any other, and
CI's `manifest.json` records it beside the keys. CI runs it through the
reusable workflow `.github/workflows/oracle.yml`; on a workstation with
Docker:

```sh
scripts/oracle.sh up
scripts/oracle.sh fetch "$(scripts/oracle.sh month)" /tmp/vpic   # prints backup=<path>
scripts/oracle.sh restore /tmp/vpic/vPICList_lite_<YYYY_MM>.backup
scripts/oracle.sh freshen
scripts/oracle.sh corpus testdata/oracle/sample-vins.tsv >corpus.tsv   # adds the witnesses
scripts/oracle.sh decode stock corpus.tsv stock.csv
scripts/oracle.sh decode freshened corpus.tsv freshened.csv
scripts/oracle.sh stale-cache stock.csv freshened.csv stale-cache.jsonl
scripts/oracle.sh recheck stock.csv freshened.csv witnesses.jsonl
scripts/oracle.sh down
```

The container is `nhtsa-oracle`; `ORACLE_CONTAINER` names another. NHTSA's
downloads page lists only the newest month. An older month's dump is an
asset of its nitrovin-data release (`vPICList_lite_<YYYY_MM>.custom.zip`);
unzip it and `restore` the `.backup` inside.

## The importer

`cmd/nitrovin-import` turns a restored dump into the artifact the decoder
reads (format: `github.com/joshuasprow/nitrovin-data/pkg/artifact`, ADR
0003). It prints a psql script that extracts every table as one COPY stream,
then builds the artifact and a manifest (format, data month, size, blake3,
rows per table) from that stream. The same dump always gives the same bytes:
2026_10 builds to the `nitrovin-2026_10.artifact` of nitrovin-data
`v1.202610.1`, byte for byte.

```sh
go run ./cmd/nitrovin-import sql |
  docker exec -i nhtsa-oracle psql -X -q -U postgres -d vpic |
  go run ./cmd/nitrovin-import build -month "$month"   # nitrovin.artifact, nitrovin.json
go run ./cmd/nitrovin-import inspect nitrovin.artifact            # header and tables
go run ./cmd/nitrovin-import inspect nitrovin.artifact wmi wmi=5YJ
```

`NITROVIN_PSQL='docker exec -i nhtsa-oracle psql -X -q -U postgres -d vpic'
go test ./cmd/nitrovin-import/` also checks a build against the database:
row counts, NULL and empty-string counts, sampled rows, and one hash from two
extracts.

`nitrovin-import vins` writes the refresh's VIN list (ADR 0008) from an
artifact and the committed corpus. The first file opens with the corpus as
given, byte for byte, which is the prefix `TestParity`'s `-update-parity`
freezes. Next comes one one-character mutation of each 17-character corpus
VIN, chosen among 24 draws so the mutations spread over the error codes. Then
come VINs synthesized from the month's pattern keys until every WMI and
VinSchema the month links appears in some decode's items. A few of those carry
a model-year hint, where only a hint gets the decode to an old schema's year.
Each candidate is decoded by the engine before it is kept: a VIN goes in only
if it reaches something nothing else reached, and never if the procedure would
raise on it. The list is split into files of at most 5,000 VINs, one
`oracle.yml` job each: 2026_10 has 13,014 WMIs and needs 18,318 VINs, so it
gets four files. The coverage summary goes to stderr, and `-report` writes
the full report, including what the corpus alone misses.

```sh
scripts/oracle.sh corpus "testdata/parity/$month/corpus.tsv" >corpus.tsv   # adds any new witness
go run ./cmd/nitrovin-import vins -o run -report coverage.json nitrovin.artifact corpus.tsv   # prints run-1.tsv …
```

## The engine

`pkg/decoder` ports `spvindecode` stage by stage, each tested against
Postgres running the dump's own SQL; `decoder.NewEngine(artifact).Project`
is the whole procedure. Most answer keys are committed under
`pkg/decoder/testdata` (regenerate with `go test ./pkg/decoder -run <Test>
-update-oracle` against a restored dump). The pattern matcher is also checked
on every distinct `pattern.keys` of a month and every VinSchema's index; the
core pass (stage 5) on a VIN corpus against `vpic.spvindecode_core` called
directly; the decode up to value resolution (stage 7: the year plan, passes,
scoring and the QC filter) against `vpic.spvindecode` cut just before it
resolves values; and the rows `Project` returns (stage 8: value resolution and
the projection) against the whole `vpic.spvindecode`, field for field. Those
two run with and without model-year hints, on the core's corpus and
ultravin's parity corpus and cover set, against the freshened database and an
artifact built from it:

```sh
NITROVIN_PSQL='docker exec -i nhtsa-oracle psql -X -q -U postgres -d vpic' \
NITROVIN_ARTIFACT=$PWD/nitrovin.artifact go test ./pkg/decoder -run 'TestMatcherPostgres|TestCorePostgres|TestWrapperPostgres|TestProjectionPostgres'
```

`TestParity` checks the engine offline against the committed frozen key in
`testdata/parity/<month>/`; `-parity-run <oracle run dir>` checks a whole
oracle run instead (the refresh gate), `-parity-report <dir>` writes the
per-(VIN, element) report, and `-update-parity <oracle run dir>` re-freezes
the key.

## The decode contract

`pkg/contract` is [the API contract](docs/api/README.md) in Go: the request
every surface parses (`ParseRequest`, `ParseBatch`, `ParseStdio`,
`ParseQuery`), the RFC 9457 `Problem`s it refuses with, the `Decode`, `Item`
and `Info` types, and both attribute layouts as pure functions of the items.
`pkg/nitrovin` is the Go module's entry point (`Embedded`, `Open`, `Load`,
`Decoder.Decode`); it reads the clock, the engine never does. Every decode of
the oracle's answer key for `testdata/oracle/sample-vins.tsv`, committed under
`pkg/contract/testdata/oracle`, is checked against `decode.schema.json` in both
layouts (`.github/workflows/contract.yml`). With an artifact, `go test
./pkg/contract` also checks the committed element table against it, and
decodes the answer key's VINs through `pkg/nitrovin`: the engine's items equal
the oracle's rows, every decode validates, and a second decoder gives the same
bytes:

```sh
NITROVIN_ARTIFACT=$PWD/nitrovin.artifact go test ./pkg/contract -run 'TestInfo|TestEngineAnswerKey'
```

## Vocabularies

`pkg/vocab` reads, validates and indexes the files `--vocab` loads
([ADR 0011](docs/adr/0011-vocabularies-are-json-lines-loaded-once.md),
`docs/api/vocabulary.schema.json`): `Read` checks one file, `Open` files and
directories and `Link` them against each other, every fault a `Finding`
naming the file and line. `Drift` measures files against a data month
through the `Month` interface, which `pkg/nitrovin` implements on the
artifact (`NewTranslator`). `pkg/vocab` imports no artifact, decoder or
nitrovin-data, so it also builds for a browser.

Translation's core is decoder-free
([ADR 0013](docs/adr/0013-browser-vocabularies-in-a-service-worker.md)):
a `vocab.Set` over a `Month` routes a translation, and `vocab.NewDecoded`
reads a decode's items, when there is a decode, against the same `Month`.
`contract.Translator` turns its answers into the contract's, given a
decoder: `pkg/nitrovin`'s `Translator` gives it the engine, the browser's
Service Worker `/v1/decode`. So every surface answers through one
translator. `GOOS=js GOARCH=wasm go build ./pkg/vocab ./pkg/contract
./pkg/ui ./cmd/nitrovin-sw` must keep compiling (`contract.yml` builds it).

The worker's `Month` is the **spine bundle**: `vocab.WriteBundle` writes a
`vocab.BundleSource` (a `Month` that also lists its model ids, elements and
element values) as one JSON document, columns per table, and
`vocab.ReadBundle` reads it back as a `*vocab.Bundle`, itself a
`BundleSource`. `Decoder.WriteSpineBundle` writes the artifact's month,
every model included, those under no make too; `serve` publishes it at
`/ui/r/<release>/spine.json`. Its JSON is read only by the release that
wrote it, so it may change in any release (its `format` guards a mix-up).
`TestSpineBundle` holds the embedded month's to 1 MB brotli and checks it
answers every `Month` question as the artifact does, over every make,
model and element and every value against every element;
`TestSpineBundleTranslates` checks drift, translations and lists through
it on the fixture, and `TestBundle` the cases 2026_10 lacks (a model with
no `make_model` row, one under a make the lookup lacks).

`testdata/vocab` is the synthetic fixture every vocabulary test shares: a
vehicle vocabulary (`fleet`: Dodge's Ram 1500
split by year across vPIC models 1938 and 13620, with Series and Drive
Type qualifiers, extension mappings, make mappings and an unmapped entry),
an extension set (`classics`), a declared spine (`parts`) and a part
vocabulary on it (`listing`, with Vehicle Type qualifiers and an unmapped
entry). It loads with no drift; `testdata/vocab/drift/` has one drift of
each kind. `testdata/vocab/fitment/` is the synthetic catalog
(`parts-catalog`) with its declared spine (`part-types`) and vehicle
vocabulary (`catalog-models`), using every line kind: fitments, one number
on a left and a right fitment, a qualifier, a redirect and a retired
number, and a part vocabulary on its spine (`part-codes`); it loads clean
beside `testdata/vocab`, or alone. Its fit examples (docs/api/README.md's
Fit section) are answered on every surface: `go test ./pkg/nitrovin`
(`TestFit`, statuses, the side filter, refusals, paging, list of a
catalog), `TestServeContract`, `TestStdioOps`, `TestMCPVocabSession`,
`cmd/nitrovin`'s `TestFit`, and the C library's `vocab-requests.jsonl`. `go test
./pkg/vocab` refuses one file per fault class, catalogs' included,
measures every catalog drift class, reads the catalog through its reader,
and validates the fixtures against the schema; `go test ./pkg/nitrovin`
loads the fixture, its drift variant and the catalog against the embedded
data.

`testdata/vocab/stock/` is the synthetic stock on that catalog
([ADR 0019](docs/adr/0019-what-stock-says.md)): two shelves, `shelf-stock`
(numbered under release 7.01 against the catalog's 7.02, so every answer
marks it `catalog_mismatch`) and `shelf-annex` (no release, at another
location), with rows by number, by a retired number, and with no number by
a part vocabulary's entry and by a spine entry; and a yard (`yard-stock`)
with a precomputed decode, a VIN nitrovin decodes, and the catalog's own
vehicles. It loads clean beside the catalog; `testdata/vocab/stock/drift/`
adds a third shelf with an orphan, and `testdata/vocab/stock/more/` a
fourth (`shelf-more`), twelve more rows of one rotor, so a candidate has
more than the ten rows the page shows before "Show all". A fit reads stock through
`stock.Source` (`pkg/stock`), the interface a connector (ADR 0020)
implements too: three lookups, one per list kind, each taking a context
and returning the release and `as_of` it read; `stock.NewFile` is the
file's. Its examples (docs/api/README.md's Stock section) are answered on
every surface: `go test ./pkg/nitrovin` (`TestFitStock`, location,
paging, unavailable sources, `Info`), `TestServeContract`,
`TestServeStockUnavailable`, `TestStdioOps`, `TestMCPVocabSession`,
`cmd/nitrovin`'s `TestFit`, and the C library's `vocab-requests.jsonl`;
`go test ./pkg/stock` checks the yard routes, and `go test ./pkg/vocab`
refuses each stock fault and measures orphans and personal-looking fields.
On a compiled catalog, `TestCompiledAnswersAsJSONLines` asks `RetiredTo`
of every key, `TestFitCompiled` fits the synthetic stock against both
forms alike, and `TestVocabCompile` checks the stock's orphan and fits
with it through the CLI. `TestReadBudget` (`pkg/nitrovin`) counts each fit
request's reads of a compiled catalog through its `io.ReaderAt` and fails
past [ADR 0023](docs/adr/0023-fitment-in-the-browser.md)'s budget;
`TestCatalogFaults` refuses each fault through the streaming compiler as
through `Open`, `TestCompileAcrossBatches` and `TestCompileAcrossRuns`
compile in tiny batches and sort runs to the same bytes, and
`FuzzOpenCompiled` feeds the reader damaged files.

`testdata/vocab/stock/order/` is a shelf (`shelf-order`) and a yard
(`yard-order`) whose headers declare the order of their rows' fields
([ADR 0019](docs/adr/0019-what-stock-says.md#amendment-2026-11-23-a-header-declares-its-rows-field-order)),
over lines written out of it: a row with every name a row has, one lacking
a name, one with none, one already in order, a declared name no row has,
and a yard row with nested JSON. It is a folder of its own because a
source loaded
beside `testdata/vocab/stock` joins every stock list's `sources`, and so
`pkg/nitrovin/testdata/fit-batch-stock.json`. `go test ./pkg/vocab`
(`TestStockFieldOrder`, `TestAppendStockFields`) holds the order, and
every other answer's bytes; `TestFitStockFieldOrder` (`pkg/nitrovin`)
holds it through `fit`, `stock_fields`, a batch's rows once and `Info`;
and `TestServeContract`, `TestStdioOps`, `TestMCPVocabSession`,
`cmd/nitrovin`'s `TestStockFieldOrder` and the C library's
`vocab-requests.jsonl` load it beside the synthetic stock and read it in
each surface's own bytes. `TestFieldOrderPostgres` holds a connector to
it, over `jsonb`'s own order, and `TestLibraryStockFieldOrder` (`pkg/ui`)
a browser holding the two files, opened again from what it stored.
`TestWorkerConfigStockFields` (`pkg/ui`) holds `/sw.js`'s config to the
two files' declared fields while a server holds them, and the page a
browser draws beside that server to the server's columns.
The shelf's header also pins `stock_number` and `price` (#404) and the
yard's pins nothing: `TestStockPin` (`pkg/vocab`) refuses each fault at
`/pin`, and `cmd/nitrovin`'s `TestStockFieldOrder`, `TestServeContract`,
`TestLibraryStockFieldOrder`, `TestFieldOrderPostgres` and the C
library's smoke hold `/v1/info` to reporting the shelf's pin and no
other.

`testdata/vocab/stock/vin/` is a shelf (`shelf-filed`) whose header says
`"acceptance_vehicle":"vin"` (#466): three mirrors filed under a 2010 Ram,
one with no VIN, one with a VIN and one with a `vehicle` field. A folder
of its own for the same reason. `TestStockAcceptanceVehicle` (`pkg/vocab`)
refuses each fault at `/acceptance_vehicle`, and `cmd/nitrovin`'s
`TestVocabCheckAcceptanceVehicle` holds `vocab check` to it;
`TestAcceptanceByVIN` (`pkg/nitrovin`) scores it beside the same rows
under a header without the member and one saying `catalog`, and
`TestAcceptanceByVINPostgres` a connector over the same rows; the C
library's `vocab-requests.jsonl` scores it as `nitrovin stdio` does.

A stock file is read again while `serve` runs
([ADR 0029](docs/adr/0029-a-stock-file-is-read-again-while-nitrovin-runs.md)),
and its tests write copies of `yard-stock` and `shelf-stock` in a
directory of their own. `go test -race ./pkg/nitrovin` holds
`Translator.ReloadStock`: `TestReloadStock` (a new file is served, and
`Info` lists it with its reload), `TestReloadStockRefused` (each fault,
a missing file and a file that is no longer the same source are refused,
and the file before stays served), `TestReloadStockShelf` (a shelf, and
its orphans as drift), `TestReloadStockMidRequest` (a reload landing in
the middle of a batch changes nothing in it) and
`TestReloadStockConcurrent` (two files swapped back and forth under
requests: every answer is of one generation). `cmd/nitrovin`'s
`TestWatchStock` and `TestWatchStockStart` hold `serve`'s watcher, look
by look, and `TestServeReload` the built binary: a file renamed over its
path, `SIGHUP`, `/v1/info` and the log lines.

`testdata/vocab/stock/live/` reads the same three sources through
connectors ([ADR 0020](docs/adr/0020-request-time-stock-the-postgres-connector.md)):
a header each, and `views.sql`, a synthetic parts system's and yard
system's tables with the views the connectors read, and their reader's
role, hardened as the guide's worked view explains. `go test
./pkg/stock/pg` checks the connector with no database (an unset or
malformed DSN, a refused connection and its 5 s retry, each error's fixed
reason) and that no package the C library or the browser builds links the
driver. Its `*Postgres` tests need a database they own, by URL in
`NITROVIN_STOCK_PG_DSN` (`views.sql` revokes `TEMPORARY` on it from
`PUBLIC`, which the tests grant back when they end): `TestParityPostgres` fills the views with the
synthetic rows and holds every fit to the same rows loaded as files;
`TestPlansPostgres` holds each lookup's plan to its table's index, with an
index condition on the key's columns, through the `security_barrier` views
and through a plain one; `TestCharacterPostgres` holds `character` key
columns to the answers of a text comparison and to their own indexes;
`TestColumnCheckPostgres` holds the column check's plan to its relation's
columns alone, read by the system catalogs' indexes;
`TestListPlansPostgres` holds a listing to one read of each table through
the barrier views, a page at a time, never a sort of the view per page;
`TestListPostgres` and `TestAcceptancePostgres` hold a listing to every
row once, as of the moment it opened, bounded by the statement timeout
page by page, readings to all but one of the source's connections, and
acceptance over the views to the same rows loaded as files; the others
check
missing and mistyped columns, credentials, as_of, the `READ ONLY`
transaction, a cancelled and a timed-out query, a full pool, a relation
that changes, a database lost after its check (and `Close`), a yard with
no catalog, and a vpic catalog behind a barrier; and
`TestExportParityPostgres` renders a yard relation as a stock file by
ADR 0029's export rules and holds the file to the connector's answers:

```sh
docker run -d --name nitrovin-stock -e POSTGRES_PASSWORD=postgres -e POSTGRES_DB=stock -p 55432:5432 \
  postgres:17@sha256:0d938e975177bef9f1f61f3f9dbcf2e0aa0a139568f66d3415ed8892eb97f6ac
NITROVIN_STOCK_PG_DSN='postgres://postgres:postgres@127.0.0.1:55432/stock?sslmode=disable' go test -v -run Postgres ./pkg/stock/pg
```

`cmd/nitrovin`'s `TestConnectorSurfaces` loads the connectors on the CLI,
stdio, `serve` and MCP against a port nothing listens on.

Its headers say 2026_10, but the ids, values and VINs it relies on are
long-lived ones (2026_06 loads it the same), so its tests never skip on
another month: they assert against the embedded month, and one that fails
names it. A month that retires one of them fails the refresh's bump PR in
`contract.yml`; fix the fixture, never skip. A test whose expectation
truly belongs to one month (the answer keys, `pkg/contract`'s element
table) skips on any other, and is not a vocabulary test.

`testdata/vocab/strip/` is the page's part type picker with many part
types (#324, #366): a `vpic` catalog (`strip-catalog`) on a spine of its
own (`strip-parts`), with eighteen part types for a 2015 F-150 and six for
a 2014 Silverado, one of them a name too long for a line, and a part vocabulary
of their groups (`strip-groups`) with one part type under two groups,
four under none and one group over none. It loads clean alone, and no
other test loads it: `TestPartTypePicker` in `pkg/ui` draws its picker and
dialog, and in `cmd/nitrovin` runs them in Chrome.

### The EPA vocabulary

`cmd/nitrovin-epa` is a vocabulary builder: it writes `epa-vehicles`
(fields `make`, `model`) from EPA's
[vehicles.csv](https://www.fueleconomy.gov/feg/epadata/vehicles.csv.zip)
and a data month, by the rules the EPA research chose
([#144](https://github.com/joshuasprow/nitrovin/issues/144)): exact,
stripped model, longest prefix (guarded by baseModel), baseModel,
punctuation-insensitive, make-name prefix, slash alternatives, each named in
its mapping's note. Every mapping holds for the years of the entry's EPA
rows. Drive Type and Series qualifiers come from EPA's `drive` column and the
tonnage in the name, narrowed to the model's own model values (ADR 0015):
a drive keeps the ids it can decode to ("Front-Wheel Drive": FWD or 4x2)
that the model decodes, and Series the spellings the model itself decodes.
`cmd/nitrovin-epa/curated.jsonl`, built in, is the curated overrides: a
vehicle vocabulary whose entries replace the derived ones (`origin:
curated`), taking the EPA years and derived qualifiers where they state
none. The version is the newest `createdOn`/`modifiedOn` date in the file
and the data month, so the same inputs give the same bytes.

```sh
curl -sSLO https://www.fueleconomy.gov/feg/epadata/vehicles.csv.zip
go run ./cmd/nitrovin-epa -o epa-vehicles.jsonl vehicles.csv.zip   # coverage on stderr
go run ./cmd/nitrovin vocab check epa-vehicles.jsonl
```

`go test ./cmd/nitrovin-epa` builds a 80-row sample of vehicles.csv
(`testdata/`) twice, from the CSV and from a zip, against its golden file
(`-update` rewrites it; on another month than the one its header names, the
build must differ in that name alone), loads it against the embedded data
with no drift but the model-years findings it pins, checks every qualifier
value is the mapped model's own, and checks the built-in overrides for
drift. Every data
month publishes the vocabulary: the monthly refresh builds it against the
new month and its data release carries `epa-vehicles.jsonl` (below).

### The demo set

[`pkg/ui/demo/`](pkg/ui/demo) is the demo set
([#278](https://github.com/joshuasprow/nitrovin/issues/278)): seven
hand-authored, invented files named `demo-*` (a part spine, a part
vocabulary, a vehicle vocabulary of popular vPIC models, an extension set,
a catalog, a shelf and a yard). They are not fixtures: no test but the
demo's own reads them, and they stay small
(15 kB) because `pkg/ui` embeds them, so the server publishes them and the
module knows its list. Every number, location and field value in them says
it is invented (`DEMO-`, `demo-north`, `demo: …`), and no field name looks
personal.

[`pkg/ui/demo/vpic/`](pkg/ui/demo/vpic) holds the set's second catalog,
`demo-vpic-catalog`
([#350](https://github.com/joshuasprow/nitrovin/issues/350)): the same
vehicles and part types, named as vPIC's own makes, models and extensions
(`"vehicles": "vpic"`), its numbers `DEMO-V…`. One catalog per nitrovin
holds, so it has its own directory and loads in place of `demo-catalog`,
beside the spine and extension set it names (the `serve` line in
[The demo set](docs/vocabularies.md#the-demo-set)). It is a server's and
the tests', never the browser's: `pkg/ui` embeds only `demo/*.jsonl`.

[`pkg/ui/demo/seed/`](pkg/ui/demo/seed) is the seed
([#431](https://github.com/joshuasprow/nitrovin/issues/431)): the Demo
Yard, an invented yard's 2,000-row export, and three invented partners'
profiles and vocabularies, and the yard's own part codes, on the demo
set's spine. Its own directory keeps it apart from the demo set, whose
files it shares no name with (`TestDemoSeedNotOffered`); `pkg/ui/seed.go` embeds it in the
server's build alone, for `serve --seed` (`TestSeed`). Every file but the
profiles is generated: change the tables in `pkg/ui/demoyard_test.go` and run `go
test ./pkg/ui -run 'TestDemoYard$' -update-demo-yard`, never edit them
by hand. `TestDemoSynthetic`, the license check, holds every id under
`pkg/ui/demo` to the `DEMO-` mark and every value to a deny list of
generic names, to which a deployer's CI adds its own through
`NITROVIN_DEMO_DENY` ([The seed](docs/vocabularies.md#the-seed)).

To change it, edit the files and the requests
[The demo set](docs/vocabularies.md#the-demo-set) walks through together.
Its VINs are
synthetic, with valid check digits, built on real patterns so they decode
to the intended model (`nitrovin decode --shape nitrovin <vin>` shows
which).

`TestDemoCheck` (`cmd/nitrovin`) runs `nitrovin vocab check pkg/ui/demo`
on the embedded month, which must find nothing (the set has no deliberate
drift), and the same check on the vPIC catalog beside the files it names;
compiles both catalogs; and decodes each VIN to the model, year and
drive type the walkthrough rests on. `contract.yml` requires it, so a month that
retires one of the set's vPIC ids or qualifier values fails the refresh's
bump PR: fix the set, never skip.

## The surfaces

`cmd/nitrovin` is the binary. Each command lives in its own file and
registers itself from that file's `init` (`register(command{…})`), so a new
surface adds one file and leaves `main.go` alone. Its data is `--data
<file>`, then `NITROVIN_DATA`, then the artifact embedded from
`github.com/joshuasprow/nitrovin-data/pkg/embedded`, the month `go.mod`
pins (ADR 0007); a data month moves only by bumping that pin, which the
monthly refresh does. Beside the data, every command loads `--vocab`, or
else `NITROVIN_VOCAB` (`env.load`), and `serve --seed` the seed built into
`pkg/ui` after them (`ui.Seed`, `vocab.OpenWith`).

`go test ./cmd/nitrovin` runs the built binary: usage, refusal and
unloadable-data cases, and `info`, `--version` and a decode on the embedded
data; `TestStdioOps` a stdio session mixing decode, translate, list, fit, stocked
and acceptance lines with `testdata/vocab`; `TestLanding` runs the landing
on the embedded data in a browser (below), and `TestServeCORS` `serve --cors` on it. With
`NITROVIN_ARTIFACT` it adds `decode -` over the answer key's VINs
against the contract layer's bytes, the data precedence, the `-o text`
transcript (`-update` rewrites it), every HTTP operation and status in
`openapi.json` (`TestServeContract`, `/mcp` included), a scripted stdio
session, and MCP sessions on two protocol revisions over stdio and over
serve's Streamable HTTP `/mcp` (`TestMCPSession`). `cmd/nitrovin/openapi.json`
and `cmd/nitrovin/mcp-tools.json` are generated copies of the files in
`docs/api/`; tests fail when they drift (`-update-openapi`,
`go generate ./cmd/nitrovin`).

`pkg/ui` is the pages for browsers, `/`, `/inventory` and everything under `/ui`
([ADR 0013](docs/adr/0013-browser-vocabularies-in-a-service-worker.md)),
which `serve` hands those paths to (and `/sw.js`) and the browser's
Service Worker runs too, so it reaches its data through interfaces
(`ui.Pages`, the server's `ui.Backend`) and builds for `js/wasm`. Every
page is a whole page in one layout (`landing.html`'s `landing-page`),
with the CSP (`ui.CSP`, `script-src 'self'`); a section a script redraws
(`/ui/landing/lanes`, `/ui/landing/files`) is its template alone. Every
error has its real status and is the one error page, whose foot names
the release answering, as the landing's does: its version, linked to its
GitHub release when it is a tagged one, and the data month. Every
response names its release in the `Nitrovin-Release` header
(`ui.ReleaseHeader`). The layout loads `landing.css`, and for every page
but the decoder, which needs no script, `landing.js`, `files.js` and
`search.js`, from `/ui/r/<release>/` (`ui.Release`: decoder version, data
month and artifact hash, the Worker's cache key), immutable for a year.
Beside them `/ui/r/<release>/` publishes what the Service Worker needs of
the server: the spine bundle (`ui.SpinePath`, asked of the `Backend`
once) and each loaded file, byte for byte (`ui.FilePath`:
`vocab/<blake3>/<name>.jsonl`, since the release does not name the files
a server loads). `serve` reads a file again from disk when asked and
refuses bytes whose blake3 is not the one loaded. `go test ./pkg/ui`
walks the routes, the errors, the assets and the published files;
`TestUI` and `TestServePublished` in `cmd/nitrovin` the same through
`serve`.

The decoder (`decoder.go`, `decoder.html`; ADR 0034) is `/`: one GET
form (`vin`), and for a VIN its decode (the `Backend`'s) beside one
translation to every vehicle vocabulary loaded but the server-only ones,
each row saying where its words come from (`wordsFrom`: vPIC, EPA's file
as the binary carries it, the seed built in, else the server's own). A
mistyped or partial VIN is a `200` with its error codes in words; only a
VIN over 17 characters is refused. It is the server's page alone: the
browser's module has no decoder (`decoder_wasm.go`), and `worker.js`
leaves `/` to the network. `TestDecoder`, `TestDecoderOldLinks`,
`TestDecoderWordsFrom` and `TestDecoderFiles` (`pkg/ui`) hold its states,
its rows and the old links; `TestServeDecoder` and `TestDecoderPage`
(`cmd/nitrovin`) run it through `serve` and in Chrome without JavaScript,
axe auditing each state at 1280, 390 and 320 px.

The landing (`landing.go`, `lanes.go`, `vehicles.go`, `inventory.go`,
`files.go`, `landing.html`, `landing.css`, `landing.js`, `files.js`; ADR
0031) is `/inventory`, where it moved from `/` (ADR 0034): one part read lane by lane, each partner's ready count, and
the inventory's vehicles, over the server's Demo Yard or stock source, or
a visitor's file. A server with no inventory and no profile opens on how
to add one. docs/design/page.md describes it. Its lanes are one GET form
(`f.`, `pick.`, `filter.`, `lanes`, `move`), so it works without
JavaScript; `landing.js` redraws the lanes from `/ui/landing/lanes`,
drags them and narrows a long choice as it is typed.
`/ui/landing/request.json` and `/ui/yard/request` serve the bodies its
request popovers POST. The Demo Yard is scored once while the server
runs. A stock source may be a live connector, so a visit scores none of
it: its landing is the lanes, and Score it (`score=1`) scores it whole in
one pass (`contract.AcceptanceRequest`'s `Each` hands each row back as it
is scored, so the page keeps the rows it shows and no more), saying how
long that took and when (`stockscore.go`). The score is kept, one a
source and vocabulary choice, at most `maxKeptScores`, the oldest going
first: each VIN's rows' fields in a field table of interned values, and
the first page of rows. A plain visit, a make, a page of vehicles and the
lanes section read the score kept, never the source; a HEAD never
scores; a scored page carries `X-Robots-Tag: noindex, nofollow`, and no
link it draws carries `score` on. A vehicle card's request is served at
`/ui/stock/request`, never inline. A stock part opens in the lanes by its
fields (`f.`), never by a row. `TestLanding`, `TestLandingLanes`, `TestLandingSource`,
`TestLandingVehicles` and `TestLibraryLanding` (`pkg/ui`) hold its
figures to acceptance's, its moves, filter, ids, bounds and `no-decode`
part; `TestLanding` (`cmd/nitrovin`) runs it in Chrome with JavaScript and
without, axe auditing each state at 1280, 390 and 320 px.

The pages before the landing (#456) still answer, since public links to
them exist (`gone.go`, `page.go`'s `oldLink`). A link to the landing from
when it was `/` (any query with a key of the landing's) moves to
`/inventory` for good (`301`), its query as it was. The plate and the
decode page before it (`/?from.vin=…`, `/ui/decode?vin=…`,
`/ui/translate?from.vin=…`) move to the decoder on the VIN they named;
part-number mode (`/?from.fitment.number=…`) to the landing with the
number in the yard lane (`/inventory?f.interchange=…#lane0-interchange`);
`/ui/translate` and `/vocab` with no VIN to the landing, an
inventory page (`/ui/inventory?…`) to the landing on the same inventory,
and the Vocabularies dialog (`/ui/vocabularies`, `/ui/files`) to the
landing's own files (`/inventory#files`). A key a page does not read is
dropped for now only (`302`). A vocabulary's entry list
(`/ui/vocabularies/<name>`) and the old forms and download
(`/ui/inventory/map`, `/ui/inventory/remove`, `/ui/files/remove`,
`/ui/files/catalog`) are `410 Gone`, linking the landing: the page existed and
went, which a `404` would not say. `GET /v1/vocabularies/<name>` lists a
server's file's entries.

The landing answers the same on the server and in the browser's Service
Worker ([ADR 0013](docs/adr/0013-browser-vocabularies-in-a-service-worker.md)).
The worker's config says whether the server opens the landing on an inventory of
its own (`landing`); the worker answers the landing on a visitor's file,
a bare `/inventory` once the browser holds a file, and an old link to a
file on `/` (`/?file=…`), which it moves to `/inventory`, and leaves everything else,
the decoder included, to the server. In the browser the landing answers from a `ui.Library`:
the release's spine bundle, the server's files linked from their
published URLs, and the browser's own files in IndexedDB, each with its
parsed index (`vocab.WriteIndex`, read back by `vocab.ReadIndex` instead
of parsing the file on every cold start), keyed by blake3 and release.
Its rules (batch loads that link or change nothing, replace by name,
refused removes with dependants, stored files that fault left out and
listed, the decode's data month checked) are plain Go, tested with an
in-memory `ui.Disk` (`library_test.go`). The worker has no decoder: for a
VIN it answers, the Library asks the server's `GET /v1/decode/{vin}`
once, with the decode's own query alone (no file's name goes with it);
no route under `/ui` answers JSON. The browser may also hold one catalog
([ADR 0023](docs/adr/0023-fitment-in-the-browser.md)), compiled from its
JSON Lines by `Library.Compile` with the same streaming compiler as
`nitrovin vocab compile`, in a dedicated worker the page starts
(`pkg/ui/static/compile.js`, the same `sw.wasm`): it reads the picked
`File` in place, sorts in IndexedDB and streams the compiled file there
in parts of a MiB (`pkg/ui/static/disk.js`, database `nitrovin-catalog`),
committed in one transaction once it opens and links. The Service Worker
reads it back by range (`vocab.OpenCompiled` over a `ReaderAt` that
awaits `slice().arrayBuffer()`). One catalog per nitrovin: a server's
(named in `/sw.js`'s config, never published) or one the browser holds
refuses another; a stored catalog that no longer opens, or whose spine or
vehicle vocabulary changed, is listed with the reason and "pick the
source again to recompile". `catalog_test.go` holds a browser catalog's
`fit` to the server's on the same files, every kind of request, before
and after a reload, and its refusals, quota and staleness. The worker's
`Server-Timing` adds `fit`, `heap` and `memory` (the module's Go heap and
WebAssembly memory), which the browser half of ADR 0023's budget is
measured by. Stock files do not load in the browser (#456): stock is
read on a server, and `Library.Load` refuses one in words; a stock file
an older release stored opens left out, to be removed
(`TestLibraryStockRefused`). A visitor's inventory CSV (#429) is the
browser's alone: its column map and its score are drawn on the landing,
only its VINs go to the server (`POST /v1/decode`, `ui.Remote`'s `Post`),
and no request names it; the worker keeps every request naming it
(`file=`), whatever else its query holds. `TestWorkerLandingKeys` holds
worker.js's landing keys to the landing's.

`cmd/nitrovin-sw` is the module: `ui.NewInBrowser` over a `Library`,
given IndexedDB and `fetch` by `pkg/ui/static/worker.js`, the worker
script that `/sw.js` (its release and the server's files, never cached
without asking, the only response allowed `'wasm-unsafe-eval'`) imports.
`scripts/sw.sh [<dir>]` builds the module reproducibly (`-trimpath
-buildvcs=false`) into `cmd/nitrovin/sw`, which git ignores and `serve`
embeds; goreleaser's before hook runs it, so release builds serve the
worker and others serve the page without it. Beside it,
`scripts/epa.sh [<dir>]` fetches `epa-vehicles.jsonl` from the
nitrovin-data release `go.mod` pins, checked against that release's
`checksums.txt`; goreleaser's before hook runs it too, and `serve` offers
the file in the landing's own files as a one-click load when it is of the
server's data month (`ui.Offer`). The worker answers only while the
server runs its release: it reads `Nitrovin-Release` on the server's
answers, asks `HEAD /sw.js` for it before answering anything itself, and
once the server runs another release it is outdated and answers nothing,
every request going to the server unchanged, until a newer worker
replaces it (ADR 0013's amendment); a request naming a file only the
browser holds it refuses in words, so the file's name never reaches the
server. `files.js` is the landing's own files section's script: it
registers the worker on Load your own files or a file dropped on the
section, and at page load in a browser that has it registered already
(so a visitor who never asks never downloads the module), says its state
(ready, paused after a hard reload, outdated when the worker in control
is of another release than the page's `data-release` or the server's, an
update waiting for the old release's tabs to close, with Update now,
which hands the page to the new worker and reloads), puts the worker's
panel (`/ui/landing/files`: the files the browser holds, EPA's offer, the
CSV and JSON Lines inputs) in the section, and hands picked or dropped
files to it by `postMessage`, never in a request, giving up on a load
after a minute without progress, and saying in words why a load cannot be
taken. After a load or a removal the landing is drawn again over the
files held.

The browser tests run the landing in headless Chrome or Chromium
(`browser_test.go`, over the DevTools protocol with chromedp), each run in
a browser with a fresh profile: an installed Service Worker survives
JavaScript being turned off, so a profile that had JavaScript would answer
the JavaScript-off run from the worker. Nothing may be refused by CSP.
axe-core audits every state and fails on any violation; it is vendored
as `cmd/nitrovin/testdata/axe.min.js` (npm's `axe-core` at `axeVersion`,
held to its sha256 by `TestAxePin`, reported by the weekly tools issue
too). The browser is `$NITROVIN_CHROME`, else Chrome or Chromium on
`PATH` or in `/Applications`; without one the browser runs skip, except
in CI (`CI` set), where they fail.

`TestOwnFiles` (`ownfiles_test.go`) runs the landing's own files against
a server that loaded the drift fixture's `classics` and offers the EPA
sample: without JavaScript the section says what it is for and that it
needs JavaScript; with it a batch picked loads with its drift said, files
dropped on the section load, EPA's vocabulary loads in one click, and a
remove that would leave a file unlinked is refused on a page of its own,
which removes them all on a press. axe audits each at 1280 and 390 px.

`TestWorker` (`worker_test.go`) builds the module twice with
`scripts/sw.sh` (the builds must be the same bytes) and runs it in a fresh
profile against a server that loaded `classics` alone: it loads `listing`,
`fleet` and `parts` as one batch, in an order that links only as a whole,
and holds the landing the worker draws to a server that loaded the same
files; stops the worker and checks it answers again; checks a hard reload
says the files are paused; stops the worker during a load, which the
section gives up on (after `#files`' `data-stall`, here 3 s, in place of
the minute) with nothing stored; loads a 150,000-entry synthetic
vocabulary and times cold starts of the panel, which opens every file,
logging the worker's `Server-Timing`; serves a changed `/sw.js` and checks
the new worker waits beside the old one, which keeps answering, and the
section says so; and checks from the server's side that it got no request
with a body and none naming a browser file. Set
`NITROVIN_COLD_START_BUDGET=1s` to hold the cold start to a budget, on the
reference machine.

`TestWorkerUpdate` (`workerupdate_test.go`) installs the worker from one
release (the same build reporting v0.3.2) and then serves the next
(v0.3.3) at the same address, as a deploy does: the old worker passes the
landing through, so the next release's renders where it would have drawn
its own; the server gets no request for the old release's assets; the
section says the translator is outdated, refuses a load in words, and the
worker refuses a request naming a browser file; Update now shows once the
next worker waits, which axe audits; the click hands the page to the next
worker and reloads; the stored file survives and the next worker answers
for it; and the worker's foot and the server's name the same release.

`TestWorkerCatalog` (`workercatalog_test.go`) picks the fixture's catalog
in the landing's own files: a server that has a catalog refuses it; one
with its spine compiles it, after the browser loads its vehicle
vocabulary, says which drift kinds it could not check, and keeps it over a
reload.

`TestWorkerInventory` (`workerinventory_test.go`) picks the Demo Yard's
export under another name in the landing's own files against a server
that loaded the demo set and the seed (#429): the browser keeps it, its
column map places each column as docs/vocabularies.md does and guesses its
part vocabularies from its values, and its cards are the server's for the
Demo Yard. A changed column map changes the score and survives a reload,
a later export with the same header reuses it, malformed and oversized
files are refused in words, and the server gets VINs to decode and no
request naming the file. Without JavaScript the Demo Yard scores on the
server. axe audits each. `TestWorkerInventoryOutdated` holds that an
outdated worker refuses a request naming the file, and
`TestWorkerInventoryScale` holds a 10,000-row file, from the pick to its
score drawn, to `NITROVIN_INVENTORY_BUDGET` (`5s` on a mid-range laptop);
it skips unless that is set.

`cmd/libnitrovin` is the C library (`-buildmode=c-shared`, no data).
`scripts/libnitrovin.sh <dir> [<goos>/<goarch>…]` builds it for all six
targets, or the ones named, from any host with `mise.toml`'s `zig` as the C
cross-compiler (`scripts/libnitrovin.sh build/libnitrovin` after `mise install`).

## The monthly refresh

`.github/workflows/refresh.yml` runs every day and on dispatch (ADR 0006,
0007, 0008). `scripts/refresh.sh detect` compares NHTSA's newest month with
the one `go.mod` pins: a newer month, or the pinned month's dump re-touched
(another size or SHA-256), is built; otherwise the run stops there. Then:

1. nitrovin-data's `scripts/build.sh` builds the artifact, and
   `nitrovin-import vins` writes the VIN list from it: the committed corpus
   with every witness, mutations, and generated VINs until every WMI and
   VinSchema is reached, in files of at most 5,000.
2. One `oracle.yml` job per file decodes it on stock and freshened Postgres;
   `TestParity -parity-run` gates each file, zero tolerance. Beside them,
   `scripts/refresh.sh epa` downloads EPA's vehicles.csv (the Internet
   Archive's newest copy when EPA's site does not answer; the report says
   which), builds
   `epa-vehicles.jsonl` against the new artifact with `cmd/nitrovin-epa`,
   and runs `nitrovin vocab check` on it: a fault is red, drift is
   reported.
3. `scripts/refresh.sh report` writes the report: per-file parity, coverage
   of `pkg/decoder`, the EPA vocabulary's check (its drift, one row per
   finding) and coverage, what the list reaches (`coverage.json`), the
   stale-cache class and the witnesses against live vPIC.
4. Green: `TestParity -update-parity` re-freezes `testdata/parity/<month>`
   from file 1, `scripts/refresh.sh contract-key` cuts
   `pkg/contract/testdata/oracle` from it, and `TestText -update` rewrites
   the transcript. The month is pushed to nitrovin-data's `main`, whose
   `release.yml` rebuilds it, requires the same bytes and publishes
   `v<format>.<YYYYMM>.<n>` with the stale-cache list, the frozen key and
   `epa-vehicles.jsonl`.
5. Once proxy.golang.org serves that tag, a PR bumps `go.mod` with the new
   keys and the report as its body; it is squash-merged when every check on
   it passes, and the next patch tag starts `release.yml`, which the refresh
   waits for. When that run fails after publishing part of the release, the
   refresh retries the rest once ([When a release is red](#when-a-release-is-red)).

Red anywhere publishes nothing: the pinned month stays, and the report goes
to the issue "Refresh <month> is red", which the next green run closes.
`gh workflow run refresh.yml -f month=<month>` rebuilds a month whatever its
dump; `-f dry-run=true` stops before anything is published. It needs the
secrets `NITROVIN_DATA_DEPLOY_KEY` and `NITROVIN_DEPLOY_KEY` (write deploy
keys of nitrovin-data and of this repo: a push or tag made with
`GITHUB_TOKEN` starts no workflow) and Actions allowed to create pull
requests.

## Releases

A `v*` tag runs `.github/workflows/release.yml`, which runs goreleaser
(`.goreleaser.yaml`) with `mise.toml`'s Go, zig, goreleaser and cosign, so
a rebuild of a tag runs the same toolchain: the six binaries, the six C
library archives, the six Linux packages (`.deb`, `.rpm`, `.apk` for amd64
and arm64), `server.json`, the two schemas (`docs/api`'s
`vocabulary.schema.json` and `decode.schema.json`), `checksums.txt`, a
cosign keyless bundle per asset, the `ghcr.io/joshuasprow/nitrovin` image
signed by digest, the
Homebrew cask in
`joshuasprow/homebrew-tap` and the Scoop manifest in
`joshuasprow/scoop-bucket`. The image is the binary alone, run as uid
65532, with an empty `/tmp` that user owns (mode 0700), the scratch a
build stage's `vocab compile` needs. The workflow verifies every signature, checksum and
version stamp, then publishes `server.json` to the MCP Registry as
`io.github.joshuasprow/nitrovin` (GitHub OIDC, no secret) in a step of its
own. A pull request that touches the release builds a snapshot, installs
its packages in Debian, Fedora and Alpine, and builds the image recipe of
[docs/vocabularies.md](docs/vocabularies.md#at-image-build) from the
snapshot's image: a stage that compiles the synthetic catalog in `RUN`,
and one that serves it. The monthly refresh tags patch
releases itself; a code change ships with the next tag. Until v1.0.0 every
tag is a prerelease (ADR 0007), and the workflow refuses a tag whose
prerelease setting disagrees. A rebuild of a tag writes the same bytes
(`-trimpath`, the commit's time on every file, reproducible C library links),
which is what lets a red release be completed rather than replaced.

## When a release is red

A tag is never moved or tagged again (ADR 0007): once the module proxy has
seen it, it is that version for good. The publishers are not atomic, though:
goreleaser pushes the image, then makes the GitHub release, then runs winget,
the Homebrew cask and the Scoop manifest (these three carry on past each
other's failure and are listed together at the end of its log), and the
steps after it sign `server.json` and the schemas, verify everything, sign the image and
publish to the MCP Registry. A red run is one of three cases.

1. **Red before anything was published**: the tag has no GitHub release (a
   runner or tool flake, the image push). Re-run the failed jobs from the
   run's page (`gh run rerun <id> --failed`). A tag push refuses a tag that
   already has a release, or a draft of one, so a re-run never publishes
   twice.
2. **Red after publishing part of it**: the tag has a release, and a
   publisher or a later step failed (say winget's API answered 502 after
   the rest went out); or its release is still a draft, because an upload
   failed (goreleaser makes the release as a draft and publishes it only
   once every asset is up, after the image). Retry the rest, from the tag
   (`vX.Y.Z`, or a prerelease's `vX.Y.Z-rc.1`):
   - Find what published in the failed run's goreleaser log: the publishers
     before the failure and, of the last three, those not named in its
     `* winget: …` lines. A failure after the goreleaser step means every
     publisher published.
   - Dry run first. In Actions → Release → Run workflow, set "Use workflow
     from" to the tag (Tags → `vX.Y.Z`), `tag` to the same tag, `skip` to
     what published, and tick `dry-run`; or
     `gh workflow run release.yml --ref vX.Y.Z -f tag=vX.Y.Z -f skip=docker,homebrew,scoop -f dry-run=true`.
     Its "Plan the retry" step names what will run and what is skipped (a
     publisher whose channel already has the version is skipped whatever
     `skip` says, and so is signing when every asset has its bundle), and
     "Rebuild and compare with the release" rebuilds the tag, requires the
     release's `checksums.txt` and verifies the release's bundles against
     the rebuilt bytes.
   - Then the same without `dry-run`. The retry re-attaches to the release,
     replacing its assets by name with the bytes it compared, so URLs,
     notes and checksums stay; deletes a winget branch a failed attempt left
     on the fork (unless a pull request has it); runs the steps after
     goreleaser, each idempotent (an image or a registry version already
     there is left alone); and adds "Publishers retried on <date>: …" to the
     notes. Its signatures are the tag's identity, because it runs from the
     tag. Tick `resign` only to make every bundle again.
   - A draft is not re-attached to: goreleaser looks a release up by its
     tag, which never finds a draft, and would make a second release beside
     it. Once the rebuild matches what the draft holds, the retry deletes the
     draft (the tag stays) and goreleaser makes the release whole, signing
     every asset again; its notes are the changelog, without the benchmark
     table. Nobody outside the maintainers ever saw the draft.
   - The deploy follows a tag push's green run only: once the retry is
     green, `gh workflow run deploy.yml --ref main -f tag=vX.Y.Z` (a deploy
     by hand runs from `main` alone, and takes `vX.Y.Z`, never a
     prerelease's tag).

   The refresh does this by itself once: when the tag's run fails after
   publishing, `scripts/release.sh wait` reads its log, dispatches the retry
   skipping what published and waits for it; a second failure is the red
   month, with both runs linked in the issue. It never touches the data
   release or the go.mod bump.

   The retry refuses, before publishing anything: a tag that does not exist
   or has no release (case 1), a tag with several drafts and no release
   (delete all but the newest), `skip=publish` or an unknown name, `sign`
   when some asset has no bundle (always, for a draft), a ref other than
   the tag (its signatures would carry another identity; a dry run may run
   from a branch), and a rebuild whose bytes differ from the release's. The
   last means the tree or the toolchain is not the tag's; never work around
   it. A tag from before retries existed has neither the inputs nor a
   reproducible build: a dry run from a branch shows its rebuild differing,
   and it is case 3.
3. **A real defect**: the failure is in the code or the configuration
   (v0.1.3's winget template, with everything else live), so a retry from
   the tag fails the same way. Fix it on `main`; the fix ships with the next
   patch tag, and the red tag's release stays as it was published.

## Benchmarks in the release

`bench/vocab` holds the vocabulary benchmarks for
[the performance budget](https://github.com/joshuasprow/nitrovin/issues/142):
load (the embedded data, `vocab.Open` and `NewTranslator`, with the peak RSS
of a process that loads once), translate (from a VIN, a name and a spine id)
and list (first page, next page, where on the first field, `vpic` where
make), on the fixture, the EPA vocabulary and a synthetic 1,000,000-entry
vocabulary at the scale of eBay's Master Vehicle List, which the run writes
to a temporary directory; and decode alone. Requests report p50 and p99
beside ns/op. `BenchmarkLoadCatalog` loads a catalog at the scale of ADR
0017's budget (790,000 fitments, 1,896,000 applications, half with
qualifiers and six in ten with option text of their own, 100,000
redirects, 1,326 vehicles, 448 of them unmapped), written to the same
temporary directory, as JSON Lines and compiled (ADR 0021), and reports
each file's size, the heap the load retains and a loading process's peak
RSS: against 15 s on one core, 1.5 GiB peak and a 500 MB file for JSON
Lines, and 1 s, 512 MiB peak and 256 MiB retained for the compiled form.
On the reference machine, on one core, JSON Lines measured 2.7 s, 910 MB
peak, 324 MB retained and a 330 MB file; compiled (format 2), 4.5 ms,
19 MB peak, 2.7 MB retained and a 342 MB file, about 180 bytes an
application: the 500 MB budget is set at this scale, so bytes per
application is the figure to watch (ADR 0021). `BenchmarkCompileCatalog`
records how long `vocab compile` takes on it (3.7 s) and the peak RSS of a
process compiling it (168 MB; `/usr/bin/time -l nitrovin vocab compile`
measures the CLI at 172 MB on one core and 202 MB on 18, against ADR 0023's
256 MiB), and `BenchmarkCatalogReader` times
`fitment.Reader`'s lookups in both forms, p50 and p99, with the compiled
form's reads per lookup (a 1,000-fitment page is one).
`BenchmarkFit` asks `fit` of that catalog on one core, in both forms,
cycling through 64 vehicles and fitment keys: candidates, part types and
related vehicles (each in a year and, the expensive path, with none) and
reverse, each reporting p50, p99 and its answers' average `total`
(`items`), against ADR 0018's p99 budget of 5 ms, 10 ms, 50 ms and 1 ms
per key, and on the compiled form its reads and bytes read per request,
against ADR 0023's 10, 20, 100 and 2. On the reference machine, p99, JSON
Lines measured 25 µs; 348 µs, and 7.8 ms with no year; 434 µs, and 9.4 ms
with no year; and 25 µs. The compiled form measured 147 µs; 614 µs, and
1.9 ms with no year; 729 µs, and 2.8 ms with no year; and 95 µs, in 3, 2,
2 and 1 reads: slower by its reads, but without the garbage collection of a
loaded catalog's heap that makes JSON Lines' no-year tail. It also asks
every kind of the fixture's wide variants, in both forms: the fixture with
0.1%, 0.3% and 1% of fitments of 50 to 500 applications, like universal
parts, and 1% again with longer year ranges and more qualifiers; and
candidates of such a fitment's part type (ADR 0023's Measured has them).
Related vehicles are their costliest request: at 1%, 25 ms compiled and
36 ms as JSON Lines with no year (`-benchtime 10s`; at the default 1 s a p99
is about the slowest of 85 requests), in at most 26 reads. `TestRelatedReadsSpread`
holds their reads in CI, on a small catalog laid out as the full-scale one
reads. `BenchmarkAcceptance` scores a generated shelf of 20,000 parts
over 2,000 donor VINs, in no order, against two of the seed's profiles,
its header saying `acceptance_vehicle` `catalog` and then `vin`: a request
decodes each distinct VIN once, so on the reference machine, on one core,
each measured about 235 ms, where decoding each page's VINs anew took
840 ms ([#472](https://github.com/joshuasprow/nitrovin/issues/472),
[#474](https://github.com/joshuasprow/nitrovin/issues/474)).
On a tag, `release.yml`'s bench job runs them all on its runner,
and `bench/vocab/notes`, in its bench-table job, turns the output into the
table the release notes end with, beside the budgets, which are stated for
the reference machine (an Apple M5 Pro). Nothing gates on it: runner
timings are too noisy, and a failed bench job leaves the table out rather
than holding the release. Dispatched without a tag, or on a pull request,
the bench runs in two shards, each on its own runner, `BenchmarkFit` and
every other, at `-benchtime 100ms`, and the table is bench-table's summary:
a check that every benchmark runs, its numbers rougher than a tag's.

To reproduce the table, with the EPA vocabulary of the data month `go.mod`
pins:

```sh
gh release download "$(go list -m -f '{{.Version}}' github.com/joshuasprow/nitrovin-data)" \
  -R joshuasprow/nitrovin-data -p epa-vehicles.jsonl -D /tmp
export NITROVIN_EPA_VOCAB=/tmp/epa-vehicles.jsonl
GOMAXPROCS=1 go test -run '^$' -bench . ./bench/vocab | tee bench.txt   # requests on one core
go test -run '^$' -bench Load ./bench/vocab | tee -a bench.txt          # load on every core
go run ./bench/vocab/notes bench.txt
```

Set GOMAXPROCS in the environment: `-cpu` is not followed by every
sub-benchmark.

## The README's benchmarks

The README's [Benchmarks](README.md#benchmarks) table is measured by hand
on one workstation, not in CI: nitrovin, ultravin, corgi and NHTSA's
procedure in Postgres and SQL Server over one 20,000,000-VIN corpus from
ultravin's generator. `bench/decode` is nitrovin's Go harness (throughput
in process, the CLI's timing, agreement with the oracle) and
`scripts/bench.sh` runs every row, one trial per command, and writes
`docs/benchmarks.json`. [docs/benchmarks.md](docs/benchmarks.md) has the
method, every trial and the command for each row. It needs Docker, an
ultravin checkout and about three hours for both rounds.
