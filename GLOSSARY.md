# nitrovin

A decoder that turns a VIN into the vehicle NHTSA's vPIC says it is, shipped as
one binary with its data inside. It translates names and answers fitment from
files it loads, and reads stock from a database only when a stock source says to.

## Language

### Decoding

**VIN**:
The vehicle identification number a caller gives us: 17 characters when
whole, though partial (`*`) and mistyped ones decode too, with error codes.
_Avoid_: serial, chassis number

**WMI**:
The world manufacturer identifier: the VIN's first three characters, or six
when the third is `9`. The unit vPIC's tables are keyed by.
_Avoid_: manufacturer code, prefix

**Element**:
One decodable property of a vehicle, identified by vPIC's numeric element id,
named by its variable name ("Body Class") and coded by its element code
(`BodyClass`), the key of vPIC's flat output. The id is stable across data
months; the name and code are not.
_Avoid_: field, variable (as the identity), column

**Attribute**:
The value an element resolves to for one VIN, carrying vPIC's attribute id
where the element is a lookup.
_Avoid_: value (when the id matters)

**Multi-valued element**:
An element that NHTSA's procedure can emit more than once for one VIN, every
value kept, repeats included (Note, Other Restraint System Info, and Other
Battery Info, which Vehicle Specs can add beside a pattern's). Every other
element resolves to at most one.
_Avoid_: list field, repeating variable

**Item**:
One row the oracle emits for one VIN: an element, its attribute, and where the
attribute came from (source, pattern, schema, keys).
_Avoid_: row, decoding item, provenance entry

**Decode**:
The full result for one VIN: model year, error codes, check-digit validity,
the attributes of every decoded element, and on request its items.
_Avoid_: lookup, result object

**Error code**:
One of vPIC's numeric codes stating what is wrong with a VIN (0 clean, 1 check
digit, 11 bad year code, 400 bad character…).
_Avoid_: validation error, warning

**VIN schema**:
vPIC's group of patterns for one family of VINs. WMIs reach it through a model-year band.
One schema may describe several models.
_Avoid_: schema (alone, where a database schema could be meant), vinschema (in prose)

**Pattern**:
One row of a VIN schema. It holds a key over VIN positions and one element's attribute, and
applies to every VIN its key matches. Of the patterns that match a VIN for one element, the
decoder keeps one.
_Avoid_: rule, mask

**Charset**:
The characters a VIN may hold at each position for one WMI and model year, as
the dump's pattern rows allow. A character outside it is an error the decode
reports with a suggested VIN and the possible values.
_Avoid_: valid chars, the valid-characters cache (the dump's stale copy of it)

**Model-year hint**:
A model year the caller already knows, which competes with the year the VIN
encodes and flags error code 12 when they disagree.
_Avoid_: year override, stated year

**Pass**:
One attempt at decoding a VIN under one candidate model year: the year the
VIN encodes, 30 years earlier when that year is ambiguous, or the model-year
hint. A decode runs one to three passes and keeps the best-scored one.
_Avoid_: attempt, round, iteration

### Data

**Dump**:
NHTSA's monthly publication of the vPIC database, a Postgres custom-format
backup named by its data month.
_Avoid_: backup, release (of NHTSA's)

**Data month**:
The `YYYY_MM` that names a dump. Every decode and every artifact carries the
one it came from.
_Avoid_: version (of the data), vPIC release

**Artifact**:
The compact, deterministic file this project builds from a dump, which the
binary embeds or loads with `--data`.
_Avoid_: database, tables, snapshot

### Correctness

**Oracle**:
An implementation whose answers define correct: NHTSA's `spVinDecode` in
Postgres, run as the freshened oracle, on every PR and every refresh.
ultravin is the reference implementation, not an oracle.
_Avoid_: reference, golden (and never call live vPIC an oracle)

**Freshened oracle**:
The Postgres oracle on a copy of the dump whose derived valid-characters cache
is emptied, so every charset comes from the dump's own pattern rows. Where it
and the stock oracle disagree, the dump contradicts itself.
_Avoid_: patched oracle, fixed dump

**Stale cell**:
A (WMI, model year) cell of the dump's valid-characters cache that disagrees
with what the same dump's pattern rows allow.
_Avoid_: bad cache row, cache bug

**Live vPIC**:
NHTSA's production decode service (`vpic.nhtsa.dot.gov`), running on SQL
Server at whatever data it holds today. A witness for deviations, never an
oracle: its month is not a dump's, and its answers cannot be replayed.
_Avoid_: the API, NHTSA's decoder

**Parity**:
Byte-for-byte agreement with the oracle on every element of every VIN in a
corpus, except on registered deviations.
_Avoid_: accuracy, match rate

**Deviation**:
A class of VINs on which the decoder deliberately disagrees with the oracle
because the oracle's own data or procedure is shown to be defective. Each
class is registered with its root cause, its detector and its witnesses; it is
healed in a month its detector finds nothing.
_Avoid_: known issue, exception, bug, known problem

**Detector**:
The mechanical test, run on every refresh, that finds which VINs of a corpus
belong to a deviation, derived from the dump and the oracle and never from the
decoder's output.
_Avoid_: excuse rule, classifier

**Witness**:
A VIN that exhibits a deviation, on which live vPIC was seen answering the way
the decoder does, on a recorded date.
_Avoid_: example, repro, test case

**Corpus**:
A set of VINs with the oracle's answers, used to measure parity.
_Avoid_: golden set, fixtures

**Answer key**:
The oracle's answers for a list of VINs on one data month: everything it
says about each VIN. A corpus's answers are an answer key.
_Avoid_: golden file, expected output, snapshot

**Gate**:
A parity check that must pass before a change merges or a data month ships.
_Avoid_: test (for this specific role), check

### Delivery

**Surface**:
One way a program reaches the decoder: CLI, HTTP, stdio JSON lines, MCP, the
Go module, the C-shared library.
_Avoid_: transport, interface, frontend

**Refresh**:
The unattended run that notices a new dump, builds its artifact, runs the
gates, and ships a release.
_Avoid_: sync, update

**Publisher**:
One channel a release goes out through: the GitHub release, the image
(`docker`), the Homebrew tap (`homebrew`), the Scoop bucket (`scoop`) and
winget (`winget`), and signing (`sign`) beside them.
_Avoid_: target, destination

**Retry** (of a release):
release.yml dispatched with a tag whose release went out in part: it rebuilds
the tag, requires the published bytes, and runs only the publishers that did
not publish. It completes a release; it never replaces one or makes a version.
_Avoid_: re-release, re-tag, rerun

### Translation

**Vocabulary**:
One system's names for vehicles or parts (a yard's inventory, a parts
catalog, a marketplace's listings), supplied to nitrovin as data, never as
code. vPIC's own makes and models are the one vocabulary nitrovin carries.
_Avoid_: plugin, mapping file, dictionary

**Entry**:
One named thing in a vocabulary: a make, a make and model, a part type. Each
vocabulary declares the fields that name its entries (make and model; a
catalog's own code); a model year is never one of them.
_Avoid_: key, alias, row

**Case-exact vocabulary**:
A vocabulary whose header declares `"case": "exact"`: its entries match after
trimming and collapsing white space, but never folding case, so two entries
that differ only in case are two entries, and a spelling it does not hold is
unknown (ADR 0026). Everything that names its entries follows it.
_Avoid_: case-sensitive vocabulary (the header's word is exact), strict

**Unmapped entry**:
An entry a vocabulary lists without any mapping: known to it, but not yet
placed on the spine. Distinct from a name the vocabulary does not have at all.
_Avoid_: unresolved, orphan

**Spine**:
The vocabulary a translation routes through. For vehicles it is always vPIC's
makes and models, identified by their ids (a model implies its make). For
part types it is a declared spine.
_Avoid_: canonical list, master data

**Declared spine**:
A part-type spine its author supplies: a name and every entry in it, flat,
with or without names. Each part vocabulary maps onto exactly one, and a
translation crosses exactly one. Its author adds entries rather than minting
extensions.
_Avoid_: custom taxonomy, part spine file

**Spine bundle**:
A data month's vPIC side of translation as one JSON document: its makes,
every model, its elements and the values its decode can give each,
so a translation can run where the artifact is not, in a browser. `serve`
publishes it per release; its format belongs to the release that wrote it.
_Avoid_: spine file, month dump

**Mapping**:
A stated correspondence from one entry to one spine entry (a vPIC make or
model, an extension, or an entry of a declared spine), scoped to the model
years it holds for and optionally narrowed by qualifiers. An entry carries as
many mappings as it resolves to.
_Avoid_: alias, crosswalk

**Qualifier**:
A condition on a mapping, stated in vPIC's own terms: an element and the
values of it the mapping holds for (Drive Type 4WD; Series "DS (1500)"). Only
a decode can satisfy one, so it narrows a translation from a VIN and never one
from a name.
_Avoid_: trim (as the general term), filter, attribute (an attribute is the
decode's value; a qualifier is the mapping's condition on it)

**Model values**:
Every value a decode with a model year gives one element for a VIN of one vPIC model,
except a value a formula pattern computes from the VIN's characters; it may list values no
VIN of the model ends up with. It is worked out from the patterns whose keys could match
together with the model's own, in the model's VIN schema or one its WMI code reaches in an
overlapping year band, and from the model's specs, defaults and conversions.
_Avoid_: model attributes, series list

**Model years**:
The model-year ranges a vPIC model's VIN schemas cover, gaps kept and an open
range still running. When no VIN schema with a Model pattern naming the model has a year band, it has
none: unknown, not empty.
_Avoid_: span (one range hides the gaps), production years

**Extension**:
A spine entry an author mints for a vehicle vPIC lacks: a make, or a model
under a vPIC make or an extension make. It stands in until the author maps to
a real vPIC entry instead; no decode ever lands on one.
_Avoid_: custom model, fake id

**Extension set**:
A named collection of extensions, loaded beside vocabularies and shared by
them, so that two vocabularies' mappings to the same missing vehicle meet.
_Avoid_: extension vocabulary (it names spine entries, not a system's names)

**Vocabulary builder**:
A program that writes a vocabulary from a system's own data, matching its
names to the spine by rules (mappings of origin `derived`) and applying
**curated overrides**, hand-written lines that replace an entry's derived
mappings (origin `curated`). Rules run only in a builder, never in a
translation. `cmd/nitrovin-epa` builds EPA's.
_Avoid_: importer (that builds the artifact), generator

**Reviewer**:
A person, on the side of whoever authors a vocabulary, who sets or confirms
its mappings. nitrovin knows a review only by a mapping's origin: `curated`,
set by a person, counts as reviewed; `derived`, `seed` and a mapping with no
origin do not. An acceptance's `reviewed` counts the accepted rows whose
every mapping crossed was set by a person.
_Avoid_: curator (`curated` says how a mapping was set, not who set it),
approver, checker

**Translation**:
Resolving an entry of one vocabulary to entries of another through the
spine. May be one-to-many in either direction.
_Avoid_: lookup, aliasing

**Drift**:
Where a vocabulary, extension set, declared spine, catalog, stock file or
profile disagrees with the loaded data month or the files loaded with it: a vPIC id the month lacks,
a qualifier value its decode cannot
produce, or one the mapping's own model never decodes to, an extension named like a vPIC entry under the same make,
a mapping's or a catalog application's years outside its model's model years,
a catalog's vehicle its vehicle vocabulary lacks or lists unmapped, a redirect
no application answers, an entry a fitment is filed under that its filed-under
vocabulary lacks or lists unmapped, a fitment filed under none, an orphan
shelf row, a personal-looking stock field, a file a profile names at
another version than the one loaded.
Reported,
never refused: NHTSA's monthly changes are not the author's mistakes.
_Avoid_: stale, invalid, broken mapping

**Fault**:
What refuses a vocabulary, extension set, declared spine, catalog, stock
file or profile whatever the data month: a malformed line, an unknown field, a duplicate
entry, id or fitment key, a reference no loaded file defines, a second
catalog, a retired number that is live or points at no fitment, a fitment
filed under an entry its filed-under vocabulary maps to none of the
fitment's part types, a shelf whose
catalog is not loaded, a stock row's part or vehicle the catalog's files lack,
a profile's unknown rule kind or row field, or a reason code two of its rules
share. A fault stops nitrovin from
starting; drift never does.
_Avoid_: error (a decode's error codes are about the VIN), invalid

**Unchecked**:
A file `nitrovin vocab check` did not measure for drift: one with faults, or
one linked, even through other files, to one with faults (ADR 0025). Its one
`unchecked` line says which, so a tool that keeps findings keeps its last
drift rather than clearing it.
_Avoid_: skipped (a kind of drift a month cannot measure is skipped), clean

### Fitment

**Catalog**:
One author's statement of which parts fit which vehicles, loaded as data. It
names the declared part spine its part types come from and the vehicle
vocabulary its applications use. A nitrovin loads one, on its server or in a
visitor's browser, never both.
_Avoid_: interchange (a catalog vendor's term), parts database; "catalog" for
`list`'s list of what is loaded (`CatalogEntry`, ADR 0012), which names
files, not fitments: say "what is loaded" or "the list of loaded files"

**Compiled catalog**:
A catalog checked and written into one indexed file, by `nitrovin vocab compile`
or in a visitor's browser, that opens in milliseconds and is read in place
(ADR 0021, ADR 0023). It answers exactly as its JSON Lines source, which stays the
published form; its drift is the drift measured when it was compiled, and a
browser's compile measures every kind but those its spine bundle cannot.
_Avoid_: binary catalog, catalog database, index (an index is one of its tables)

**Browser's catalog**:
The one compiled catalog a visitor's browser holds, compiled there from JSON
Lines they picked, in a dedicated worker the page starts, and kept in
IndexedDB (ADR 0023). A browser holds none while its server has a catalog.
_Avoid_: uploaded catalog (nothing is uploaded), local catalog

**Scratch storage**:
Where compiling a catalog sorts what memory does not hold, and assembles the
compiled file before writing it (ADR 0023): a temporary directory for
`nitrovin vocab compile`, IndexedDB in a browser. Written once and read back,
then deleted.
_Avoid_: cache, temp files (a browser has none)

**Fitment**:
One part in a catalog: a part type, the catalog's number for it and its side,
with every vehicle and model-year range it fits.
_Avoid_: interchange, compatibility, part record

**Application**:
One vehicle and model-year range a fitment fits, with the catalog's option text
for it and, optionally, qualifiers.
_Avoid_: fit, usage, vehicle row

**Wide fitment**:
A fitment of more applications than a compiled catalog copies into each of its
vehicles' blocks (16), as a universal part has. The compiled catalog stores it
whole once, and in each vehicle's block only what answers for that vehicle, so
the file grows with its applications, not their square (ADR 0023).
_Avoid_: universal fitment (not every wide one is universal), big fitment

**Option text**:
A catalog's own words for the conditions under which an application holds
("w/o sunroof"), passed through verbatim for a person to settle.
_Avoid_: description, notes (a fitment's note is something else)

**Side**:
Left, right, both or none: the one position a fitment states for itself. Front
and rear, upper and lower live in the part type.
_Avoid_: position (as the field's name), orientation

**Filed under**:
The codes of a system's own part vocabulary that a catalog says a fitment is
kept under, as that system files its stock, prices and sales (ADR 0024). An
attribute of the fitment, never part of its identity: a part filed under three
codes is still one fitment.
_Avoid_: part code alone (whose code?), listed under (a redirect's words), alias

**Redirect**:
A catalog's statement that, for a vehicle and years, one part type is listed
under another. A request follows it one hop.
_Avoid_: see-also, cross-reference

**Candidate**:
A fitment that may be the right part for a vehicle and a part type, with the
applications that matched, their option text and what a decode could not
confirm. A person settles among candidates.
_Avoid_: match, result, hit

**Retired number**:
A number a catalog no longer uses, pointing at the fitment that replaced it.
_Avoid_: alias (the word is kept away from mappings and entries), old number

**Fit**:
The request that reads a loaded catalog (ADR 0018), shaped by its inputs: a
vehicle's part types, a vehicle and a part type's candidates, a fitment's
vehicles, a vehicle's related vehicles. Nothing to fit is a status (`unknown`,
`no-vehicle`, `no-fitment`, `no-catalog`), never a refusal, and so is a
key by what a fitment is filed under that reaches more than one
(`ambiguous`, ADR 0024).
_Avoid_: match, lookup, interchange

**Part-type summary**:
A vehicle's part types, each with its count of fitments: what a fit answers
for a vehicle with no part type, instead of every fitment.
_Avoid_: whole-vehicle list, parts list

**Related vehicle**:
A catalog vehicle and a year range that shares at least one fitment with a
fit's vehicle: the longest range over which it shares the same fitments,
with their count per part type.
_Avoid_: interchangeable vehicle, sibling, twin

**Side filter**:
A fit's `side`: it drops only a fitment whose side excludes the one asked
for. A part for both sides goes on the left or the right, and a fitment
that states no side is never ruled out by one.
_Avoid_: position filter

### Stock

**Stock**:
What a business has to sell that a catalog's fitments lead to: parts on a shelf
and whole vehicles in a self-service yard, each from a named stock source.
_Avoid_: inventory (as the general term; an **inventory** is the rows
**acceptance** scores), availability

**Stock source**:
A named supply of stock rows, either a file or a database read at request time,
holding one of two things: `shelf` (parts, numbered under one catalog) or `yard`
(vehicles). The source decides what is available and what fields it shows. In
Go, `stock.Source`; its `Kind` is `file` or `live`, as an answer's block says.
_Avoid_: feed, connector (that is how a live source is read)

**Stocked vehicle**:
A vehicle a yard source holds, as `stocked` names it (ADR 0028): a vPIC model
in the model year the yard has most of it in, with how many of the yard's rows
are of it and the VIN of one. A source that can name them is, in Go, a
`stock.Stocker`.
_Avoid_: popular vehicle, top vehicle (nothing says it sells), inventory

**Connector**:
How a stock source is read from a database at request time: a stock file with a
header and no lines (`connector.postgres`), naming a relation and the environment
variable that holds its credentials. In Go, `pkg/stock/pg`; only the `nitrovin`
binary links it.
_Avoid_: plugin, adapter, live source (as the term)

**Relation**:
The table or view a connector reads its rows from, whose column names nitrovin
dictates (`id`, `location`, `vehicle_<field>`, `fields`, …) and whose SQL the
source writes; a shelf's **release relation** is one row holding its catalog
release.
_Avoid_: feed table, query

**Unchecked**:
A connector's status before its first lookup: nothing connects at load, so it
is neither available nor unavailable until a fit asks for its stock.
_Avoid_: pending, unknown

**Shelf part**:
One part a source has on a shelf, tied to a fitment by its catalog number, or to
a part type and an exact vehicle and year when it has none.
_Avoid_: item

**Acceptance vehicle**:
How an **acceptance** reads a shelf's rows' vehicles, as its stock header's
`acceptance_vehicle` says (#466): `catalog`, the default, by a row's VIN,
else the catalog vehicle and year it is filed under, else its **row
vehicle**; `vin`, by its VIN, else its row vehicle, never the catalog
vehicle, for a shelf whose parts are filed under a vehicle that need not
be their own (new aftermarket stock, a used part whose donor is unknown).
Fit and `stocked` read the catalog vehicle either way.
_Avoid_: donor vehicle (the vehicle a used part came from, which such a
shelf may not know), fitment vehicle

**Stock row**:
One shelf part or yard vehicle as its source supplies it: a stock file's line,
or a connector's relation row; in an answer, the row with its source's name,
how it matched, and its fields verbatim (`StockRow`), or only those a
request's `stock_fields` names.
_Avoid_: stock item, record

**Yard vehicle**:
A whole vehicle in a self-service yard, matched to the spine by its decoded VIN or
by the catalog's own model, so customers can find the vehicles whose parts fit.
_Avoid_: car, unit, stock vehicle

**Orphan**:
A shelf part whose number its catalog lacks, current or retired. It appears in no
answer and is counted as drift.
_Avoid_: unmatched part, missing part

**Stock file**:
A file of `kind: "stock"` loaded with `--vocab`, or in a browser's Vocabularies
dialog (ADR 0023): one stock source's header
(`source`, `as_of`, and a shelf's `catalog`, `release` and **acceptance
vehicle**), then one row a line,
each a shelf part or a yard vehicle. A row is the line, or a connector's relation
row, a part or vehicle comes from. It is the one kind of file `serve` reloads.
_Avoid_: inventory file, stock feed

**Reload**:
Reading a stock file again from its path while `nitrovin serve` runs, and serving
it in place of the one before (ADR 0029): on a change to the file, or on
`SIGHUP`. Its outcome is `swapped`, `unchanged` or `refused`; a refused file has a
fault, and the one before it stays served. In Go, `Translator.ReloadStock`.
_Avoid_: refresh (that is a new data month), hot reload, sync, snapshot (the file
read is a stock file)

**Browser's stock**:
None since #456: a stock file does not load in a browser, where nothing reads
it. Stock is read on a server; a visitor's inventory is its CSV export, kept
in the browser (ADR 0023, #429).
_Avoid_: uploaded stock (nothing is uploaded), local stock

**Stock list**:
A fit answer's list of shelf parts or yard vehicles: a page of its rows, its
`total`, and the block of every source of its kind (name, `file` or `live`,
`as_of`, a shelf's `catalog`, `release` and `catalog_mismatch`, and `status`,
with a `reason` when `unavailable`). A candidate has a shelf and a yard list,
its first rows; a fit from the fitment's key pages them.
_Avoid_: availability, stock result

**Stock rows once**:
A batch's answer that holds each stock row once (`POST
/v1/fit?stock_rows=once`, `FitBatchRows`): the fits, every stock list's rows
indexes into the batch's one table of distinct rows. A row is its kind, source
and id; two lists holding it differently hold two.
_Avoid_: slim answer, normalized answer

**Catalog mismatch**:
A shelf source numbered under a catalog release other than the loaded catalog's,
marked on its every stock list: its numbers may name other parts.
_Avoid_: version conflict, stale stock

**Personal-looking field**:
A stock row's field whose name has a word `email`, `phone`, `name`, `address` or
`license`: drift, a nudge that a source supplies no personal data.
_Avoid_: PII detection (nitrovin cannot see what a field holds)

**Demo Yard**:
The seed's invented yard: a 2,000-row inventory export in a yard system's
columns (`pkg/ui/demo/seed/demo-yard.csv`), with the gaps real exports have
built in, so that each seed profile drops parts for reasons. Generated,
never hand-edited.
_Avoid_: sample inventory, test yard

**Demo set**:
The invented catalog and the files around it that `pkg/ui/demo` holds, each
named `demo-*` (a part spine, a part vocabulary, a vehicle vocabulary of popular
vPIC models, an extension set, a shelf and a yard). `serve --vocab
pkg/ui/demo` serves it, and the seed stands on its spine and vocabularies. It is not a
fixture: no test but its own reads it.
_Avoid_: sample data, fixture, example catalog

**Seed**:
What the showcase scores, in `pkg/ui/demo/seed`: the **Demo Yard** and three
invented trading partners, each a profile and the vocabularies it speaks, on
the demo set's spine. Built into the binary: `serve --seed` loads it, with the
demo set's spine, vocabularies and extension set, as if named by `--vocab`,
and EPA's vocabulary after it when the binary carries that.
_Avoid_: sample partners, built-in vocabularies

### Partners

**Inventory**:
The parts an owner has to sell, taken whole, as the rows **acceptance**
scores: the owner's own export from its yard system, or several merged, or a
deployer's stock sources. One line of it is a stock row.
_Avoid_: feed, upload (nothing is uploaded), stock list (a fit answer's)

**Column map**:
What each column of a visitor's **inventory** file holds: one row field
(stock number, VIN, vehicle, model year, part code, interchange number,
OE number, grade, price, location, side), one field of the **row
vehicle**'s vocabulary (a `Make` column, a `Model` column), or none,
guessed from the column's header or its values and corrected by the
visitor, with the part vocabularies its part codes and interchange
numbers are entries of and the vehicle vocabulary its vehicles are. The
browser keeps it by the file's header, so a later export with the same
header reuses it.
_Avoid_: mapping (an entry's correspondence onto a spine), schema, field
mapping

**Row vehicle**:
The vehicle an **inventory** row names without a VIN (#452): one entry of
the vehicle vocabulary the request names, in the yard's or a partner's
own words, as one string (`make=Jeep&model=Grand+Cherokee`, a base
vehicle id), with an optional model year. A VIN wins over it; without
its year it reaches every year the entry maps to; with no decode it
confirms no qualifier.
_Avoid_: YMM, vehicle text, vehicle key

**Partner**:
A business an owner sells parts through or sends its inventory to (a
marketplace, an interchange receiver, a network's hub), known to nitrovin
only by its **profile**. The partners nitrovin ships are synthetic.
_Avoid_: channel, trading partner, buyer, customer, receiver (one kind of
partner)

**Profile**:
One **partner**'s rules as a data file of `kind: "profile"`, loaded, named,
versioned and checked like a vocabulary: the vehicle and part vocabularies it
speaks, and its rules, each dropping a row, or only a row's field, with a
**reason code**, the field to fix and its **fix**. In Go, `vocab.Profile`.
_Avoid_: partner config, ruleset, adapter, spec, feed rules, integration

**Server-only**:
A vocabulary, extension set, spine or profile whose header says
`"server_only": true` (#440): it answers on the server that loads it, and
never leaves it as a file, by the file route, the browser or `list`.
`/v1/info` still names it. A catalog and stock are never published anyway;
a catalog may still be server-only (#443), marked or on a server-only
spine, vehicle or filed-under vocabulary or on a server-only extension set's
vehicles, and `list` then refuses its lines. Only the **internal listener**
lists and pages them.
_Avoid_: private, hidden, secret, restricted

**Internal listener**:
`serve`'s second listener, opened by `--internal-addr` (#519), for the
deployer's own server-side callers and never for browsers or guests. It
answers `/v1`, `/mcp` and `/healthz` as the public listener does, but its
`list` has no **server-only** rule; it serves no page and no file route,
and answers only the `Host` names it allows (`--internal-hosts`).
_Avoid_: admin port, private port, trusted mode

**Batch budget**:
The bytes `serve`'s batches may hold at once, one for the whole process
and both its listeners (`--batch-memory`, #465). A batch (a `POST` of
items, an acceptance on any surface) weighs what it holds at its peak and
keeps that weight until its answer is written; one that finds no room
within its wait is refused `#busy`.
_Avoid_: rate limit, concurrency limit, semaphore

**Reason code**:
A rule's `reason`, unique in its **profile** and kept across its versions, so
a caller can key on why a partner drops a row (`no-price`, `unmapped-model`).
_Avoid_: error code, drop code

**Acceptance**:
The request that scores an **inventory**'s rows against **profiles**: for
each row and partner a verdict (accepted, dropped or unknown) with its
**drop reasons** and the row in that partner's vocabularies, and for each
partner the parts and list-price dollars accepted out of the total.
`POST /v1/acceptance`, `nitrovin acceptance`, the MCP tool `acceptance`;
in Go, `contract.Fitter.Acceptance`.
_Avoid_: validation, eligibility, compliance check

**Undecided**:
A **profile**'s rule that cannot be decided for a row: the row names no
VIN, **row vehicle** or part for an unmapped rule to read, the field is
in no vocabulary the request names, the rule is scoped to part types,
the row's are unknown, and the rule would drop it, or the row's vehicle
reaches the partner's vocabulary only through qualifiers no decode
checked. A row no rule drops and one rule leaves undecided is unknown,
never accepted or dropped.
_Avoid_: skipped, not applicable, error

**Unpriced source**:
A source of an **inventory**'s rows that declares they carry no price,
such as whole vehicles: a request's own rows with `unpriced`, or a stock
file whose header declares `fields` without `price`, or a stock source
that holds a yard. Its dollars are
absent, not $0, and no rule on price is scored for its rows.
_Avoid_: free, zero-priced (a row with no price is $0 and dropped by a
required price)

**Drop reason**:
A **profile**'s rule that a row breaks, by its stable reason code, with the
field to fix and its **fix**. A dropped row's dollars count once, under its
primary reason: the first rule it breaks in the profile's order.
_Avoid_: rejection, error (a decode's error codes are about the VIN), fault
(that refuses a file), failure

**Fix**:
A **profile**'s plain words for clearing one **drop reason**, naming the
field to change ("add the interchange number").
_Avoid_: remedy, suggestion, resolution

**Fix first**:
The page at `/inventory` (ADR 0031, amended 2026-12-24): what is **held
back** from each **partner** of an **inventory**, and why. Its list is one
across the partners: the **reasons** in the yard's own records, the most
parts first, then those only a partner can clear. No export is built.
_Avoid_: fix list, work list, error report

**Held back**:
The page's word for the rows a **partner** does not take as they are: the
dropped and the unknown together, so the total less the **ready**. Each
waits on the yard's records or on the partner.
_Avoid_: rejected, failed, blocked

**Reason** (on Fix first):
One **fix** and the parts it is the first thing holding back at any
partner. Its figure counts each part once across the partners; a
partner's own count is beside it. It is the yard's when a field of the
yard's own records clears it, and the partner's when only an entry in a
list the partner keeps does.
_Avoid_: issue, error, problem

**Scoreboard**:
One **profile**'s counts in an **acceptance** answer, over every row
scored: the parts and list-price dollars accepted, dropped and unknown,
and its **drop reasons** (`profiles[]`). The page shows it as a partner's
held back of its total, in one row of a table (ADR 0031).
_Avoid_: dashboard, report, scorecard

**Ready**:
The page's word for a row a **partner** accepts: ready to send. A dropped
row is "after a fix", and an unknown one "can't tell yet", one whose
vehicle the partner lists only by trim or engine (`no-decode`) among them.
Each state has that one word on the lanes, on Fix first's parts and their
dialogs, and on a vehicle's page (#487).
_Avoid_: passing, valid, approved, ready after a fix, needs trim or engine

**Waits on the partner**:
The word, on Fix first's parts, their dialogs and the search, for a
dropped row that a rule of the partner's side drops: an entry in a list
the partner keeps is missing, so no change in the yard's own records
alone makes it **ready**. There "after a fix" is a dropped row every
rule drops for a field of the yard's own (#547).
_Avoid_: blocked, pending, on hold

**Reader's story**:
The paragraph a page is designed from: one reader, named by what they do,
saying in their own voice what they saw and what they would repeat to a
colleague. Its **beats** are that reader's questions in order, each answered
by one thing on the page. Agreed before any layout (AGENTS.md, "Design
Changes").
_Avoid_: persona, user journey, narrative

**Decoder page**:
nitrovin's front page, `/` (ADR 0034): a box for a VIN, the vehicle it
names as vPIC reports it, and the same vehicle in every vehicle
**vocabulary** loaded, each saying where its words come from. The
**landing**, which was `/` before it, is at `/inventory`.
_Avoid_: plate (ADR 0027's page, gone), VIN lookup, home page

**Story page**:
A deployer's page at `/ui/story` (ADR 0033): what one member of a network
of recyclers says to that network about the instance it runs, over its
own inventory. Its names and what it asks come from the deployer's
**story file** (`serve --story`); nitrovin's words on it name roles.
_Avoid_: pitch page, about page, landing

**Cold read**:
A fresh agent, given only a page's first screen and one line on who it is,
saying what the page is, who it is for and which words it was never given.
It checks words, never what a real audience will decide.
_Avoid_: user test, usability review

**Lane**:
One language on the page of one part (ADR 0031): the yard's, or a
**partner**'s **profile**, holding one part in that language. Every
partner's lane reads the yard's, by translation, and is judged on the
yard's row, as the acceptance is, so the lanes' order is display only
(#487). A lane
**picked up** reads the lane before it instead, to show one partner's
words read into another's, and is judged on what reached it.
_Avoid_: column, track, step

**Picked up**:
A **lane** that reads the lane before it, not the yard's: the visitor's
choice, made by the link between the two lanes (`pickup=`). Its verdict is
what reached it, which no count of the inventory holds.
_Avoid_: chained, linked lane

**Search palette**:
The inventory's one search (#493): a dialog the header's Search, Ctrl or Cmd
K, or `/` opens, whose box reads a query as a counter says it (a VIN, a
year, make and model in any order, a part, a number, what to fix first)
and answers with typed results, each opening where it is on the page.
Without a script, the results page (`/?find=`).
_Avoid_: search box, finder, omnibox

**Connection**:
What joins a **lane** to the lane it reads: each of its names' way from
that lane's names (a strand: taken, read on the spine, written), the lane's
rules where the strands meet, and the **reviewer**'s part in the mappings
crossed. Picking a lane up, or moving one picked up, changes it.
_Avoid_: link, edge, route (a translation's)
