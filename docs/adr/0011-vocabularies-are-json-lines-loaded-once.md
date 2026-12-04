# Vocabularies are JSON Lines loaded once; drift warns and serves

Vocabularies, extension sets and declared spines (ADR 0009, ADR 0010) reach
nitrovin as files in one format
([The vocabulary file](https://github.com/joshuasprow/nitrovin/issues/122),
on [the vocabulary map](https://github.com/joshuasprow/nitrovin/issues/117)),
specified line by line in
[`docs/api/vocabulary.schema.json`](../api/vocabulary.schema.json). A file is
JSON Lines: a header naming its `format` (1), `kind` (`vocabulary`,
`extension-set`, `spine`), `name`, the author's `version` and, optionally, the
`data_month` it was built against; then one line per entry, extension or spine
entry. A vocabulary line carries an entry and all its mappings, so an unmapped
entry is a line with no mappings. It is diffable, streamable and one
`json_agg` away from a SQL export.

A reader might expect a compiled form, since ADR 0003 chose a custom indexed
binary over text for the artifact. That choice paid for 61 MB read in place
on every start. Vocabularies are an author's export, small next to it, and
change between releases rather than with data months, so a `nitrovin vocab
build` step would put a second artifact in every user's pipeline before any
load time has been measured against a budget. Files are parsed and indexed in
memory when they load. A compiled form can be added beside the text one if a
measured load time calls for it.

Files are named with `--vocab <file|dir>`, repeatable, on the root or any
command (a directory loads every `*.jsonl` in it), or `$NITROVIN_VOCAB`, a
path list that flags replace, as `--data` replaces `$NITROVIN_DATA`. They load
once, with the data, and never change for the life of a process: no reload in
`serve`, which picks up new files on restart (the artifact itself opens in
under 1 ms, ADR 0003). A Go `Decoder` stays
vocabulary-free; a new value holds a decoder and its loaded files. The C
library gains an open function that takes the artifact and vocabulary paths
together, so a handle stays immutable and thread-safe. Names are one
namespace across the three kinds, and answers carry a file's name and version
as decodes carry `data_month`; `/v1/info` lists each file's blake3 hash and
path. Entry fields are matched after trimming, collapsing whitespace and
Unicode lower-casing, nothing more.

Faults in a file refuse to start, as a bad `--data` does: exit 1 and an
`#internal` problem naming the file and line. That covers malformed lines, an
unknown format, kind or field, duplicate entries or ids, references to
extensions or spine ids nothing loaded defines, qualifiers on an extension
mapping, a first year after the last, a part vocabulary whose spine isn't
loaded, and two files with one name. An unknown field refuses rather than
being ignored, because a newer field may narrow a mapping that an older
release would then serve too widely. So format 1 grows by additions: new
releases read old files, and old releases refuse new fields loudly.

**Drift** against the data month warns and serves. A vPIC id the month
lacks, a qualifier value its decode cannot produce, or an extension named like
a vPIC entry under the same make is reported on stderr at load and as counts
with examples in `/v1/info`, and the mapping is still served. NHTSA drops and
renames entries from month to month and the refresh ships each month
unattended (ADR 0007), so refusing on drift would turn NHTSA's churn into an
outage for every user whose files were right last month. `nitrovin vocab
check` fails on drift as well as faults, for authors' CI.

## Considered options

- One line per mapping, with the entry's fields repeated: the closest to SQL
  rows, but an unmapped entry needs a mapping-less row and duplicates are
  harder to see.
- One JSON document per file: not streamable or diffable line by line.
- A compiled binary from `nitrovin vocab build`: premature without a measured
  load time.
- A flag per kind: three flags for files whose headers already say what they
  are.
- Refusing on drift: correct in the abstract, an outage in practice.
- Dropping drifted mappings with a warning: strands entries silently when
  NHTSA drops a model.
- Reloading in `serve` (SIGHUP or a file watch): an atomic swap to build and
  test, where a restart already picks up new files.
- Ignoring unknown fields: lets old releases read new files, at the price of
  silently wrong answers.

## Consequences

- The contract ticket decides where name and version sit in answers, the
  `/v1/info` listing, how an answer marks an id the month lacks, the Go and C
  names, and `vocab check`'s output.
- Detecting text-qualifier drift means collecting each text element's values
  from the month's pattern rows at load.
- How long a large vocabulary takes to load was unmeasured here; the
  performance budget has since measured it (amendment below).

## Amendment: `vpic` is a reserved name

[ADR 0012](0012-translation-and-listing-are-requests-beside-decode.md) lists
every kind through one `/v1/vocabularies/{name}` family, vPIC included as
`vpic`. A file named `vpic` is therefore a fault, like two files with one
name.

## Amendment: load is measured; the compiled form stays deferred

[The performance budget](https://github.com/joshuasprow/nitrovin/issues/142)
sets load (`vocab.Open` and `NewTranslator`) at under 2 s and 1 GB peak for
a million-entry vocabulary, the scale of eBay's Master Vehicle List, and
under 100 ms for one the EPA's size, on the reference machine (an Apple M5
Pro). Reading each line through a map missed it: a synthetic 1,000,000-entry,
162 MB file took 4.9 s and 1.3 GB.
[Streaming parsing](https://github.com/joshuasprow/nitrovin/issues/158) meets
it in the text format. Each line is scanned in place, its fields into fixed
slots, with no map or reflection; unknown fields are still refused and every
fault is reported at the same line with the same detail. Lines are read in
chunks in parallel, each into its own slot, then indexed in file order. The
month's makes and models are found by binary search in the artifact's
sorted tables, so `NewTranslator` builds no index of them. The same file now
loads in 0.6 s with 0.7 GB peak (1.4 s on one core), and the EPA's 5,747
entries in under 15 ms.

So the compiled form stays deferred. It is reconsidered only if a measured
load misses this budget.

## Amendment (2026-11-16): drift beside a fault

[ADR 0025](0025-checks-at-scale.md): `nitrovin vocab check` measures drift for every
file that reads and links cleanly even when another has faults, and gives each
file it did not measure an `unchecked` line. Loading still refuses every file when
any has a fault.

## Amendment (2026-11-17): the normalization and extension ids, stated exactly

"Trimming, collapsing whitespace and Unicode lower-casing" left out the character
sets, so a re-implementation could not agree with nitrovin without reading its
code; the first user's SQL had to discover that NBSP and NEL count
([#292](https://github.com/joshuasprow/nitrovin/issues/292)). Exactly:

- **White space** is Go's `unicode.IsSpace`: tab, line feed, vertical tab, form
  feed, carriage return and space (U+0009–U+000D, U+0020), U+0085 (NEL), U+00A0
  (NBSP), and Unicode's category Z (U+1680, U+2000–U+200A, U+2028, U+2029,
  U+202F, U+205F, U+3000). It is trimmed from both ends, and each run of it inside
  becomes one space.
- **Lower-casing** is Go's `strings.ToLower`: each character's simple lower-case
  mapping, with no locale and no special casing. A case-exact vocabulary
  ([ADR 0026](0026-case-exact-vocabularies.md)) skips it.
- **Nothing else**: no Unicode normalization form.
- **The Unicode version** is `unicode.Version` of the Go release that built
  nitrovin: 17.0.0 for go1.27, the release `go.mod` names.

**An extension id**, and the id in an extension reference, holds any characters
but `/` and that white space. Go checked `^[^/\s]+$` and the schema had the same
pattern, but RE2's `\s` is tab, line feed, form feed, carriage return and space,
and ECMA-262's, the dialect JSON Schema names, adds vertical tab, NBSP, U+FEFF and
category Z, without NEL; so an id with an NBSP loaded and failed the schema. Both
now hold one class that lists its characters, which RE2 and ECMA-262 read alike,
and the refusal lists them. A schema test reads the schema's pattern as ECMA-262
does and checks that it and the loader refuse the same ids.

The class is white space as matching has it, not the class that refused nothing
that loaded before (RE2's `\s`, ASCII): one meaning of white space in the file
format, and an id with an NBSP, which reads as a space and which the published
schema already refused, is refused. That is a breaking change for a file whose
extension ids or references hold a vertical tab, NEL, NBSP or another category Z
space: it loaded, and is refused. Of those, the schema accepted only NEL. An id
with U+FEFF, which the schema refused, now validates, as it always loaded.

## Amendment (2026-12-03): a stock file is read again

[ADR 0029](0029-a-stock-file-is-read-again-while-nitrovin-runs.md): `serve` reads a
stock file (ADR 0019) again when the file at its path changes, and on `SIGHUP`, and
serves it in place of the one before with no restart. A faulting file is refused
and the one before stays served. That is the atomic swap this record declined to
build, built for stock alone, where a file's rows change every few minutes.
Vocabularies, extension sets, spines and the catalog still load once: a new one
still means a restart.
