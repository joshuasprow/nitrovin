---
status: accepted; its scoreboard superseded by ADR 0031, its audiences amended by ADR 0034
---

# The page opens on an inventory and its partners, and the VIN's diagram is a drill-down

> **Superseded in part.** ADR 0031 replaces the scoreboard ("The
> scoreboard, as far as this decides it", the fix list, and the drill-down
> from a row): the page opens on one part read lane by lane, then each
> partner's readiness. The audiences, acceptance and the rest stand; ADR
> 0031 lists what holds.
>
> **Amended.** ADR 0034 puts a fourth reader first, someone with a VIN who
> needs the vehicle in another system's terms, gives that reader `/`, and
> moves the page this ADR describes to `/inventory`. The three audiences
> below keep their order.

`GET /` is written first for the people who decide whether nitrovin is
integrated: owners of recycler businesses and their networks, then the
integrators at their partners and vendors. Counter staff come third, through
the drill-down. The page's organizing idea is **inventory in, each partner's
language out**: it opens on a yard's **inventory** and the **partners** it
sells through, with a **scoreboard** per partner of the parts and list-price
dollars that partner would accept and the **drop reasons**, ranked by
dollars, each with its **fix**. The VIN plate and part-number mode stay, as
the drill-down from a row. This was decided on the map
[#418](https://github.com/joshuasprow/nitrovin/issues/418) (2026-12-16) and
specified in [#426](https://github.com/joshuasprow/nitrovin/issues/426).
[PRODUCT.md](../../PRODUCT.md) states the audiences, and the limits on where
real data may appear, in full.

`/v1`, the CLI and MCP do not change because of the page's new audience. A
request the scoreboard needs, **acceptance**, is added to every surface the
way any request is: additively, docs first, in its own pull request.

## Why

ADR 0027 drew the page for one person: a deployer's counter staff, with one
vehicle in front of them. The people who decide whether nitrovin is wired up
are not that person.

- **An owner holds an inventory export, not a VIN.** Their question is what
  each partner they sell through takes of it, what that partner drops, and
  what the drops cost. The page could not take an inventory at all.
- **An integrator met a VIN decoder first.** Decoding a VIN looks like a
  solved problem, and has not impressed anyone in a demo. What an integrator
  judges is the request behind each answer.
- **On nitrovin.app every trade feature first needed "Load demo".** A visitor
  who did not press it saw a decoder and nothing of translation, fit or
  stock.

Partners silently drop rows that lack an interchange number, a price or a
model they know, and the owner learns of it only when sales are missing. That
loss, counted in parts and dollars with the fix beside it, is what the page
shows first.

## It amends ADR 0027

Each sentence quoted is ADR 0027's, and each no longer holds as written.

- **The page's subject.** "`GET /`, nitrovin's one page for browsers, is the
  VIN decoder drawn as the VIN's diagram". The page's front view is an
  inventory and its partners' scoreboard. The VIN's diagram is one view a row
  opens.
- **What the page reads.** "It reads a VIN (`from.vin`) and nothing else."
  The page reads an inventory: a visitor's file, kept in the browser, or a
  deployer's stock sources. A row of it opens the plate with its VIN,
  part-number mode with its part or interchange number, or, once it is built,
  a view of one vocabulary entry.
- **The page's focus.** "The spec asks for a single page whose focus is the
  VIN's field". The page's focus is the scoreboard. The VIN's field is the
  focus of the plate, once a row or a visitor opens it.
- **One mode a URL.** "The page still takes a VIN alone or a part number
  alone." That still holds of the plate. The page's front view takes an
  inventory, and the plate is reached from it.
- **The page's reader.** The amendment of 2026-11-23, "under the vehicle's
  block the page is a counter", is kept for the plate. The counter is the
  drill-down; the page is not a counter first.

A translation from anything but a VIN still has no page
("A translation from anything but a VIN has no page."). The view of one
vocabulary entry that a row without a VIN or a part number opens amends that
sentence when it is built.

## What stays

- **ADR 0027's plate, for the drill-down:** the six groups, the server
  drawing and the script asking again, the fixed grid, the one real field,
  the plate taking a VIN and nothing else, the two rows on a phone, colour
  for the group, doubt drawn dashed, "Also known as" and the names of what is
  loaded, and the counter under the vehicle's block.
- **ADR 0027's worker rule.** The worker answers whenever the browser holds a
  file. A visitor's inventory file is a browser-held file, so the worker
  scores it; the seed data and a deployer's stock sources are the server's.
- **The header's three buttons:** VINs, Vocabularies and Developers. Every
  view keeps its `/v1` call, its MCP call and its deep link one press away,
  in the Developers dialog.
- **Vendor-neutral public text.** The partners nitrovin ships are synthetic.
  A real partner's name, profile and data live only in a deployer's own
  repository and on its own instance.
- **A visitor's files stay in the browser.** An inventory file joins
  vocabularies, catalogs and stock files: read there, scored there, never
  uploaded (ADR 0013, ADR 0023).
- **The page works without JavaScript** for the seed data and a deployer's
  stock sources. Only a visitor's own file needs a script, as it does today.
- **The visual system.** [docs/design/page.md](../design/page.md)'s
  materials, tokens, ground rules and composition rules. New screens are
  built from the four materials, and a fifth needs the reason that file asks
  for.
- **WCAG 2.2 AA** on every new screen, in both colour schemes.
- **One contract on every surface.** The page shows what `/v1` answers and
  computes no totals of its own.

## The scoreboard, as far as this decides it

- **One card per partner,** money first: the list-price dollars and the parts
  accepted out of the total, then the dollars dropped.
- **Drop reasons ranked by dollars,** not by count, each with its fix, its
  part count and its dollars, and every row behind it a press away.
- **A fix list exports** the dropped rows grouped by fix, with the
  inventory's own columns, so a corrected export loaded again shows the
  reason gone.
- **Undecided is not dropped.** A partner whose rules cannot be decided for a
  row says so apart from a drop, as a fit's statuses do.

Open, and not this decision, which design settles:

- **The materials:** which material a card, a reason and a fix list take. A
  thermal print per partner and manila tags for reasons are candidates.
- **The arrangement:** how the cards sit beside one another and beside the
  inventory input.
- **The front view before any inventory is chosen:** the seed data already
  scored on nitrovin.app, or an empty input with the seed data one press
  away.

## Partners in v1

Three synthetic partners, each a **profile**: an interchange receiver on the
synthetic part spine, an ACES-shaped receiver on invented ids labelled as
invented, and a year/make/model marketplace. A deployer loads its own
profiles beside them, on its own instance.

## The seam with a commerce caller

A commerce service that calls nitrovin owns its feeds, its pricing, its
orders and its status dialects. nitrovin owns translation, and what a
partner can accept: the profiles, the drop reasons, the fixes and the
acceptance request. The line is loose. Moving orders into nitrovin, or a
feature out of it, is a new ADR, not a breach of this one.

## Considered options

- **Keep the VIN's diagram as the front door, and add the scoreboard behind
  a header button.** The owner, the first audience, would meet a decoder
  first, as every demo did. The plate loses nothing by being one press from
  a row.
- **A second page for owners beside `/`.** Two front doors split the deep
  links and the Developers dialog, and leave the integrator to find the one
  that shows the requests. One page with two layers, the scoreboard and its
  calls, keeps both audiences on it.
- **Score inside a commerce caller, not nitrovin.** Every caller would
  re-implement each partner's rules and each translation, and an integrator
  would have nothing to reuse. What a partner can accept is a translation
  question, and belongs with the vocabularies.
- **Real partners on the public site.** Licensed catalogs, part-type lists,
  yard-system codes and ACES ids may not appear publicly, and naming a
  deployer's partners breaks vendor-neutral text. The public site runs on
  synthetic seed data and the visitor's own files.

## Consequences

- [PRODUCT.md](../../PRODUCT.md)'s users, purpose, positioning, operating
  context and constraints are rewritten for the three audiences, and carry
  the limits on where real data may appear.
- [GLOSSARY.md](../../GLOSSARY.md) defines inventory, partner, profile,
  acceptance, drop reason, fix, fix list and scoreboard, so later work uses
  one word each.
- The scoreboard's pull request builds two or three variants of it on the
  real page, on a throwaway branch, differing along the open questions above,
  and the maintainer picks one. The pick is recorded in
  [docs/design/page.md](../design/page.md) with the build, and in an
  amendment to this ADR.
- Until the scoreboard is built the page opens on the plate, as ADR 0027
  drew it. README.md, CONTRIBUTING.md and docs/design/page.md describe the
  page that exists, and change with the pull requests that change it.

## Amendment (2026-12-17): a row names its vehicle without a VIN

"A row of it opens the plate with its VIN" assumed every row has one. A
yard's export often has none for a vehicle, only its year, make and model,
and a partner's file may name it by a base vehicle id. Acceptance could not
judge such a row: a partner's vehicle rule was undecided for it, and a
partner that accepts "a VIN or an interchange number" dropped it
([#452](https://github.com/joshuasprow/nitrovin/issues/452)).

- **A row names its vehicle** by an entry of a loaded vehicle vocabulary,
  the request's `vocabularies.vehicle`, with an optional `year`: two row
  fields, `vehicle` and `year`, beside `vin`. The entry is one string, so a
  row stays a set of strings on every surface and in a CSV cell: a
  vocabulary of one field takes its value, as `part_code` does; one of
  several takes every field as a URL query encodes it
  (`make=Jeep&model=Grand+Cherokee`), which needs no separator a value
  could hold, and names each field, so a field left out or misspelled is a
  problem said, never a guess.
- **The VIN wins.** A row reaches its vehicle by its VIN, else a stock
  row's catalog vehicle, else its `vehicle`, so a row with a VIN scores as
  it did, whatever else it says.
- **Year is optional.** Given, it narrows the translation, as a decoded
  year does; left out, the vehicle reaches every year its entry maps to,
  translated a piece of years at a time, cut at its mappings' first and
  last years so that no mapping reaches a model in a year it does not
  hold for, and a partner's rule accepts it when any of them maps.
- **Nothing is accepted on a guess.** A vehicle reached without a VIN has
  no decode: a partner whose vocabulary it reaches only through
  qualifiers (engine, trim…), on the row's entry or on the partner's,
  leaves the rule undecided, `no-decode`.
- **The page's column map** places a yard's `Year` column as `year`, and
  its `Make` and `Model` columns as the fields of the vehicle vocabulary
  chosen, which join as the row's vehicle. The seed's Demo Yard names its
  vehicles in its own vocabulary, `demo-yard-vehicles`, and the seed's
  profiles read "the vehicle" where they read "the VIN", each fix an
  action.

A view of one vocabulary entry, for a row with no VIN to open the plate
with, is still to be built ("What the page reads", above).

### Considered options

- **An object of the entry's fields**, `{"make": …, "model": …}`, as
  `translate`'s `from.entry` takes it. It is the cleanest JSON, but every
  other row field is a string: a CSV cell, a stock file's `fields`, the Go
  module's `map[string]string` and a placeholder rule's values could not
  hold it without a second form.
- **The fields joined by a separator**, `Jeep|Grand Cherokee`. Shorter, and
  ambiguous for a value that holds the separator, with nothing to say which
  field is which.
- **A row field per vehicle field**, `vehicle.make` and `vehicle.model`.
  The row's fields would no longer be a fixed set a profile names.

## Amendment (2026-12-17): ADR 0031 supersedes the scoreboard

The scoreboard's variants (#430) were built and sent back: the tags were
bulky and hard to scan, and a partner framed by what it drops read as a
loss. ADR 0031 opens `/` on one part read lane by lane, then each
partner's ready count, then the Demo Yard's vehicles. "The scoreboard, as
far as this decides it", its open questions, the fix list export and the
drill-down from a row are superseded there; ADR 0031 lists what of this
ADR still holds. "Scoreboard" remains the acceptance answer's word for one
profile's counts over every row (`profiles[]`).

## Amendment (2026-12-17): a yard source's rows are judged as vehicles

Acceptance scores "a yard's inventory" against a partner's terms, and
assumed every row is a part. A stock source that holds a yard lists
vehicles: a stock number and a VIN, no part code, grade, price or side.
Every part rule dropped them, or left them undecided for want of a part
type ([#460](https://github.com/joshuasprow/nitrovin/issues/460)).

- **A yard source's rows are judged by vehicle rules alone:**
  `unmapped-vehicle`, and a rule of any other kind whose fields are all
  fields a vehicle has (`vin`, `vehicle`, `year`, `stock_number`,
  `location`): a `one-of` of `vin` and `vehicle`, a `required` VIN or
  stock number, a `placeholder` year. A rule scoped by `part_types` is a
  part rule, since a vehicle has no part for its scope to read. Every
  other rule is skipped, and listed in the source's `not_scored`, as a
  price rule is on an unpriced source.
- **A yard source is unpriced.** A vehicle's price is not a part's, so it
  never adds into a partner's dollars.
- **Rows stay rows.** A shelf source, a CSV and the request's own rows
  are judged by every rule, as before: a yard's export read as rows is
  the yard's parts as it writes them, and the format says nothing of
  what a row is. The Demo Yard is such rows and scores as it did.

## Amendment (2026-12-18): a shelf may say its catalog vehicle doesn't judge

"The VIN wins" (above) reads a row's vehicle by its VIN, else a stock
row's catalog vehicle, else its `vehicle`. A shelf files a part with no
number under a catalog vehicle, which is not always the part's own: new
aftermarket stock, or a used part whose donor VIN is unknown, is filed
under one vehicle and fits a range of them. A partner's vehicle rule then
judged the part by a vehicle it may not fit
([#466](https://github.com/joshuasprow/nitrovin/issues/466)).

- **The shelf's header says which.** `acceptance_vehicle` is `catalog`,
  the default and the order above, or `vin`: its VIN, else its `vehicle`,
  never its catalog vehicle and year. A row with neither is undecided,
  `no-field`, as a row with no vehicle at all is. The catalog year goes
  with the catalog vehicle, for part rules too: a row with no VIN and no
  `year` field has no model year, so a part mapping bounded by years
  reads year unconfirmed for it. A connector's header
  says it the same way. It is a string, not a boolean, so a later way of
  reading a shelf's vehicles is a new value, not a second member.
- **Only an acceptance reads it.** A fit and `stocked` match the row by
  its catalog vehicle as before: the part is still found on the vehicle
  it is filed under.
- **A yard names none.** A yard's row is the vehicle itself, so the
  member in a yard's header is a fault, as `catalog` is.
- **Without it, every answer is byte for byte as before.**
