---
status: accepted
---

# The page opens on an inventory and its partners, and the VIN's diagram is a drill-down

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

## Amendment (2026-12-17): the scoreboard is tags on a trunk, and the Demo Yard is scored on arrival

The maintainer picked from three variants built on the real page, on the
throwaway branch `prototype/scoreboard-variants`
([#430](https://github.com/joshuasprow/nitrovin/issues/430)): A, a
thermal print per partner in a row; B, tags on a trunk; C, a plate and one
fix list. B is built. It settles the three questions this ADR left open.

- **The materials.** The inventory is a plate of metal, what was given.
  A partner is a manila tag laid long, as a candidate is. A drop reason is
  a small manila tag hung under its partner. A partner's calls (its `/v1`
  request, MCP call, CLI command and link) are a key of label tape on its
  tag, its own, not a stock strip.
- **The arrangement.** A trunk of pinstripe tape runs down from the
  plate, and each partner is tied to it by a stub, the partner that drops
  the most dollars first (the most parts, for an inventory without
  prices). Its reasons hang under it in a row that wraps: the drop
  reasons, then the rules it could not decide, then the fields it does
  not carry. The first four are in view, and an "N more" tag opens the
  rest in place, without a script. On a narrow screen the partners
  stack, as story 27 asks.
- **The ranking.** Drop reasons run by dollars. A reason whose dollars
  are $0, no price or a placeholder price, ranks as if each of its parts
  were worth the inventory's mean list price per part (its list-price
  dollars over its parts), not last: a reason that costs nothing on paper
  because the price is missing is still parts a partner will not list.
  The page orders by it and shows each reason's own dollars; the
  answer's own ranking, by dollars, is unchanged.
- **The empty states.** A partner that accepts every part says so
  plainly, and an inventory with no row scored says so on a blank strip
  instead of partners filled with zeros.
- **The front view.** `/` opens on the seed's Demo Yard already scored,
  where the server loaded the seed. The VIN plate, part-number mode and
  the cards they fill stay on `/`, under the scoreboard, and the plate
  takes no autofocus under it.

What it breaks, knowingly:

- **Composition rule 4 ("one thing leads; the rest sit on it").** A
  partner's money is on its tag, but its reasons hang under the tag, on
  tags of their own, not on its material. The reasons are what the owner
  acts on, and a tag each, ranked, is what makes the first tag under the
  first partner the costliest fix.
- **Composition rule 6's "nothing is kept behind a 'more' switch".** A
  partner's reasons past the fourth are behind its "N more" tag. A
  sideways row hid them with nothing to say so, and every reason in view
  made a phone's board a wall of tags; the tag says how many there are.
- **A partner's place follows the data.** The order is by dollars
  dropped, so a partner moves between inventories.

The same board draws every input: the Demo Yard, a stock source and a
visitor's file, which the worker scores in the browser. Each has a fix
list, `/ui/fixes.csv` with the inventory page's own query (`demo`,
`source` or `file`) and `profile` for one partner's: the dropped rows as
CSV, grouped by partner in the board's order and then by the reason that
drops each first, each line the partner, the reason and its fix, then the
row in the inventory's own columns, a cell a spreadsheet would read as a
formula starting with a quote. It scores the inventory once, through
`AcceptanceEach` (every row's verdict as it is scored), not once a page
of `/v1/acceptance`'s rows. A visitor's file's fix list is the worker's
alone, as its page is. The Demo Yard's board and every server input's
fix list work without JavaScript.
