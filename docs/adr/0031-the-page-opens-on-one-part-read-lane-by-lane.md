---
status: accepted; its address amended by ADR 0034
---

# The page opens on one part read lane by lane, then each partner's readiness

> **Amended.** ADR 0034 makes `/` the VIN decoder and moves this page, the
> landing, to `/inventory`. Where the text below says `GET /` or "the
> page", read the landing at its own address; the rest holds.

`GET /` opens on one part of an inventory, handed **lane by lane**: the
yard's lane holds the part as the yard writes it, and each partner's lane
writes it in that partner's language, reading only the lane to its left.
Under the lanes each partner's **ready count** over the whole inventory
opens what would make more of it ready; under those, on the Demo Yard, a
card per vehicle shows a dot per part for each partner. The page reads
**readiness**, never accepts and drops. This was picked from variants on the
real page, on the throwaway branch `prototype/landing-lanes`
([#430](https://github.com/joshuasprow/nitrovin/issues/430), 2026-12-17),
after the tag-on-a-trunk scoreboard
([#450](https://github.com/joshuasprow/nitrovin/pull/450)) was closed
unmerged. [docs/design/page.md](../design/page.md) describes the page as
built.

`/v1`, the CLI and MCP do not change. Every figure on the page is an
acceptance or translate answer, one press from its request.

## Why

The scoreboard of ADR 0030 was built twice and sent back twice. The tags
were bulky and hard to scan, and framing a partner by what it **drops**
read as a loss: an owner shown a column of drops sees a verdict on their
yard, not a way forward. The page's goal is narrower and kinder: show a
yard what its inventory becomes in each partner's language, and what would
make more of it ready.

- **A part read lane by lane says what translation is.** Each lane is a
  partner's own words for the same part. Reordering the lanes changes who
  reads whom, so a name nothing to the left could give is a gap, a name
  that reads as several is a choice, and a fact a partner leaves out is
  gone for the lanes after it. A table of verdicts says none of that.
- **Ready is a count of what goes out today.** "1,394 ready to send of
  2,000" leads; what holds the rest back follows as fixes, each with the
  parts it would make ready. Not judged yet (undecided) stays apart from
  waiting on a fix, as acceptance keeps it.
- **A vehicle is how a yard thinks.** On the Demo Yard, a card a vehicle
  with a dot a part a partner lets an owner find one car and see every
  partner's answer for each of its parts.

## It supersedes ADR 0030's scoreboard

These parts of ADR 0030 no longer hold:

- **The scoreboard**, "one card per partner, money first", "drop reasons
  ranked by dollars", and the open questions of its materials and
  arrangement. A partner's card leads with the parts ready to send, then
  the list-price dollars ready, and opens "What would make N more ready":
  each fix the profile names, its parts, and a few of them to open.
- **"A row of it opens the plate with its VIN, part-number mode with its
  part or interchange number, or, once it is built, a view of one
  vocabulary entry."** A part opens in the lanes (`?row=`), and a
  vehicle on its own page (`?vehicle=<VIN>`). The plate and part-number
  mode are tools beside the landing, in its header.
- **The fix list export.** No CSV is exported. The fixes are on the page,
  per partner, each with example parts. An export, if a deployer asks for
  one, is a new decision.
- **"The header's three buttons: VINs, Vocabularies and Developers."** The
  landing's header names the tools: Decode a VIN, Find a part by number,
  Inventories and API. Each figure has its own request popover, and the
  foot's Developers opens the whole inventory's request. The VINs menu and
  the Vocabularies dialog stay on the plate's page.

These still hold: the three audiences and their order; acceptance as a
request on every surface; the Demo Yard scored on arrival; the page works
without JavaScript for the seed data and a deployer's stock sources; a
visitor's files stay in the browser; the page computes no totals of its
own; undecided is never shown as dropped; WCAG 2.2 AA in both colour
schemes; the synthetic partners; and the seam with a commerce caller.

## It supersedes ADR 0027 for `/`

The plate is no longer the centre of `/`. ADR 0027's "`GET /`, nitrovin's
one page for browsers, is the VIN decoder drawn as the VIN's diagram" holds
for `/?from.vin=…` and for part-number mode (`/?from.fitment.number=…`), not
for `/` with no question of the plate's.

- **A query decides which page `/` is.** A query that names nothing the
  plate reads (none, or only the landing's keys: `demo`, `source`, `file`,
  `row`, `lanes`, `f.…`, `pick.…`, `filter.…`, `vehicle`, `make`, `q`,
  `page` and the like) is the landing's, when the server or the browser
  has an inventory to open on, with a profile loaded: the server's Demo
  Yard or a stock source, or a visitor's file. Any other query is the
  plate's, as ADR 0027 draws it, and so is `/` when neither has one.
  `/?from.vin=` is the plate with nothing on it.
- **The worker rule.** On a server whose landing opens on its own
  inventory, the landing is the server's answer: it scores the server's
  Demo Yard or stock against the server's profiles. On a visitor's file
  (`file=`) it is the worker's, as that file's inventory page is, and so
  is a bare `/` once the browser holds an inventory file: it opens on that
  file, with the server's Demo Yard and the other files one press away.
  On a server with no inventory of its own, ADR 0027's worker rule holds
  for `/` unchanged: the server's answer is the plate, and a browser
  holding a file draws `/` itself, which is the landing on the visitor's
  inventory file when the browser holds one and a profile is loaded, and
  the plate otherwise.
- **What a visit costs.** The Demo Yard and the profiles cannot change
  while the server runs (ADR 0011), so its acceptance, the whole yard's
  and each vehicle's, is scored once, on first need, and every later `/`
  computes only the lanes. A stock source may be a live connector, so its
  landing scores nothing: it is the lanes alone, and its counts are on its
  inventory page, one press away.

Everything else of ADR 0027 still holds for the plate's pages: the six
groups, the server drawing and the script asking again, the one real field,
"Also known as", the counter under the vehicle's block, and the materials
`ui.css` draws them in.

## Considered options

- **Combo: one part in every partner's language, side by side.** Each
  partner read the yard's part directly. It showed translation, but not
  that each language reads from another, nor what a choice or a gap costs
  downstream.
- **The partners' ready counts alone, with the part behind a press.** The
  counts answer "how much", not "what does it become", which is the
  page's goal.
- **Keep ADR 0030's scoreboard with a gentler word.** The cards and their
  reason rows were the bulk the maintainer sent back; renaming "drops"
  kept the shape that read as a loss.

## Consequences

- [docs/design/page.md](../design/page.md) and [DESIGN.md](../../DESIGN.md)
  are rewritten for the landing. The aluminium plate, the tapes, the manila
  tags and the thermal paper are no longer the design system; `ui.css`
  keeps drawing them on the plate's pages.
- [PRODUCT.md](../../PRODUCT.md) and [GLOSSARY.md](../../GLOSSARY.md) speak
  of readiness: **ready**, **lane**, and a **scoreboard** that is the
  acceptance answer's per-partner count, not a page.
- The seed's ACES-shaped receiver lists the F-150 by engine, so a Demo Yard
  part with no VIN reaches its lane as "Needs trim or engine" (`no-decode`).

## Amendment (2026-12-17): a part opens from a vehicle, says why in its lane, and steps through history

[#432](https://github.com/joshuasprow/nitrovin/issues/432) finishes the drill-down from a reason or a
vehicle into one part's lanes. [docs/design/page.md](../design/page.md) describes each.

- **A vehicle's parts open in the lanes.** Each part on a vehicle's page links to its row
  (`/?demo=demo-yard&row=<n>#part`). A card's dots stay decorative: a link a dot is far under
  WCAG 2.2's 24 px target and one link a part a partner to a screen reader, and the card's
  heading already opens the page that links each part.
- **A lane says why in its partner's words.** Beside Needs, each rule that holds the part back
  reads as the partner's card reads it: the fix sentence, its reason code, and the field or, for
  an undecided rule, why it could not be decided. The card and the lane share one template and
  one set of words; a vehicle's page takes an undecided rule's why from the same words.
- **No lane is blank.** A partner whose part or vehicle file no lane translates into (a spine,
  vPIC, or a file not loaded here) keeps that slot: what its acceptance names there, else "Not
  listed" and why.
- **Back and Forward.** A pick, a move and a drag are each a history step (`pushState`), drawn
  in place on Back and Forward; typing replaces its step. A partner card's open fix list is the
  address's fragment, kept through a redraw, so Back from an example part reopens it where it
  was. The cards and each fix's example links follow the lanes' order.
- **Touch.** A dragged lane stays within the list; held at the screen's edge the page scrolls
  until the list's end shows, and its place is worked out again as it scrolls, so a lane taller
  than a phone's screen moves several places. The move buttons are named by the order ("before",
  "after"), not by a direction the stacked layout does not have.
- **Considered:** keeping lane edits as `replaceState` (Back would leave the page after a chain
  of picks, losing each), and a query parameter for the open fix list (the server would draw it
  open, but Back returns to the entry before the list opened, which a parameter set afterwards
  cannot change without a script either).

What a visit costs is unchanged: a stock source still opens on no row. Opening a stock source's
rows moved to [#456](https://github.com/joshuasprow/nitrovin/issues/456).

## Amendment (2026-12-18): the landing is the one page

[#456](https://github.com/joshuasprow/nitrovin/issues/456) removes the pages beside the landing
and folds what they did that the landing needs into it. ADR 0027 is superseded in full, and the
sections above that keep the plate's pages ("It supersedes ADR 0027 for `/`": the query rule and
the worker rule for a server with no inventory) no longer hold.

- **Gone:** the VIN plate and part-number mode (`/?from.vin=`, `/?from.fitment.number=`), the
  inventory page (`/ui/inventory`), the Vocabularies dialog with its files panel, and the
  vocabulary entry pages (`/ui/vocabularies/<name>`). htmx goes with them: the landing is plain
  forms and two scripts, `landing.js` and `files.js`.
- **Folded in:** **Your own files**, a section of the landing, loads a visitor's files into the
  browser (the worker, EPA's vocabulary, a catalog compiled there, drift, refused removes); an
  inventory file opens the landing on it, its column map first. A stock source opens on its
  lanes, and **Score it** scores it whole in one pass, saying how long that took and when. The
  score is kept, one a source and vocabulary choice, so the page's plain links read it, never the
  source; a crawler is asked to keep none of it. Its parts open
  in the lanes by their fields (`f.`), never by a row, since a live source has no stable row
  number. Its vehicles are cards, as the Demo Yard's are.
- **Old URLs keep working.** Public links to the old pages exist. A link whose content the
  landing holds moves there for good (`301`): a VIN (`/?from.vin=`, `/?vin=`, `/ui/decode`,
  `/ui/translate`) to `/?f.vin=<VIN>#lane0-vin`, its VIN in the yard's lane; any other query the
  landing does not read and `/vocab` to `/`; an inventory page to the landing on the same
  inventory; the Vocabularies dialog (`/ui/vocabularies`, `/ui/files`) to `/#files`. A page with
  no counterpart, a vocabulary's entry list or an old form, answers `410 Gone` linking `/`: a
  `404` would read as a typo, and a `410` says the page existed. `GET
  /v1/vocabularies/<name>/entries` lists a server's file.
- **A server with no inventory** opens `/` on how to add one: the seed, a stock source and
  profiles, or Your own files.
- **Removed, not replaced:** Load demo and Refresh demo (the seed is built in, and a deployer's
  own files load in Your own files); the compiled catalog's download; a file read in the browser
  offered as an inventory under another name; the page's error texts for a VIN; stock files
  loaded in the browser, which nothing there reads now.
- `/v1`, the CLI and MCP do not change.
- **Considered:** keeping the vocabulary entry pages beside the landing (the API lists a server's
  file, and a browser's file is the visitor's own, which they hold already); a `404` for every
  old URL (it breaks public links with no word of where the content went).

## Amendment (2026-12-18): each thing is said once, and a mark says what it can

A section-by-section review of [#456](https://github.com/joshuasprow/nitrovin/issues/456)'s
landing found the same fact said two to nine times, and prose where a mark would do.
[docs/design/page.md](../design/page.md) describes each change.

- **Lanes.** What a lane needs is said once: each rule leads with the field it needs as a chip,
  and the Needs row is gone. "Reads <lane>" is shown only where no arrow joins two lanes, and
  stays for screen readers. A choice's summary is its count and what it is ("2 base vehicle
  ids"), its full sentence hidden text. A name carried as it was is a pass-through mark ("=")
  with hidden words. A move or Back slides the lanes to their new places (at most 0.35 s, none
  under reduced motion). The links to another part are led by their state's mark.
- **Ready.** One vocabulary of states everywhere, "Ready", "after a fix", "Can't tell yet",
  drawn with the vehicles' marks (filled, ring, dashed ring), the cards' legend included. A card's
  figure is "1,309 / 2,000" with its sentence as hidden text, its legend the other two states, its
  bar decoration; the list price in all is said once, in the section's lede. The fix list opens
  on "What holds the rest back", which also holds what a partner can't tell.
- **A stock source.** With no part typed, its lanes say "Waiting for a part" and run no
  acceptance, so no rule is drawn for a part that is not there. Before Score it each partner's
  card holds its place ("—", a dashed empty bar, "Not scored yet"), Score it in the section's
  head. A score's time is a clock and "just now · 31 ms", in the visitor's own time (landing.js),
  amber with "may have changed" after 10 minutes, the server's UTC without a script; Score it
  again is a round ↻ button that turns while it reads, still under reduced motion.
- **Vehicles.** The make chips are one make select, each make counted, in one GET form with the
  search, so the two combine. A card's rows stand in the lanes' order, each labelled with its
  lane's number, the partner's name kept for screen readers. On a vehicle's page a part ready
  for every partner is one row; a cell shows its mark alone; the fixes are numbered, and each
  cell a fix holds back links to its number.
- **The intro.** The lede is one clause the heading does not say. The "Showing …" sentence is
  gone: the current inventory's chip has a check, each chip an icon for where it is read (a
  server, a browser) and its parts as a badge, in place of hint prose. "Invented" is said once,
  a pill beside the current chip, unless invented and real partners mix. A server with no
  inventory shows one card, Start the server with…, holding both commands; the visitor's own
  files are the section below it.
- **Your own files.** That a file stays in the browser is said once, in the section's opening
  sentence; each file the browser keeps wears one "kept in this browser" mark. A file has one
  Remove, its row's; a column says how it was read only where it differs from the rest; the
  release line is gone (the foot has it). A refused remove shows each link as "a → b" and names
  the files on its button.
- **Developers and errors.** The API's commands are said once, in Developers (titled so, with a
  link to the API's documentation); a partner card's popover keeps its figures' jq paths and a
  vehicle's its figure, each linking the commands. On an unscored stock source Developers says
  nothing of figures. An error page shows its status as a small badge and its heading in plain
  words. A VIN from an old link lands on its field (`#lane0-vin`), which a brief accent ring marks.
- **After review.** A move's slide starts once focus and its scroll are settled, so a phone keeps
  the moved lane's button on screen. A stale score says "may have changed" without a script too,
  and its age counts up from the server's measure, not the visitor's clock. A stock source's
  vehicle card holds its own request's commands (it has no page). A part ready for every partner
  opens to each partner's name for it. A link inside a popover to a place on the page closes it.

## Amendment (2026-12-18): the order names the lanes shown, and many partners scroll

Six partners squeezed a row of lanes at 1280 px until names broke mid-word
([#468](https://github.com/joshuasprow/nitrovin/issues/468)).
[docs/design/page.md](../design/page.md) describes each change.

- **The order is the lanes shown.** `lanes=` names the lanes that have one; a partner it leaves
  out has none until added. With none named, the yard's lane and three partners show. A lane is
  removed (`drop=`) and added (`add=`) by buttons of the lanes' GET form, each a redirect to the
  changed chain and a step Back undoes; a partner card's "Show in lanes" adds its lane. Every
  card still shows.
- **The default order follows the spine.** After the lanes sharing a list with the yard come
  those on the yard's part spine, then the rest, so a default chain never breaks at a spine no
  list bridges. A lane never sends a translation across spines (ADR 0010): its slot says in
  words which spines the part and the list are on. The default chain takes only partners on the
  yard's part spine, up to three, and the first three only when none is on it.
- **Width.** From 64 rem a lane is at least as wide as its foot on one row (about 15 rem; its API call a 44 px `{ }` mark), and more than the row holds scroll
  sideways in a focusable region, snapping, the side with more faded; a lane dragged near the
  row's edge scrolls it. A name breaks only at its own hyphens; a long description is clamped
  to two lines with a "more".
- **Considered:** shrinking the lanes to fit (names broke mid-word), and wrapping them in rows
  (a lane would no longer sit beside the one it reads).

## Amendment (2026-12-18): every lane reads the yard's, and picking a lane up is the visitor's

A hallway test with five first-time viewers found one confusion in all five
([#487](https://github.com/joshuasprow/nitrovin/issues/487)): a partner's lane
read only the lane before it, so a later partner lost what an earlier one does
not carry (a grade, an interchange number), while its card and
`/v1/acceptance` judged it straight from the yard's record. The same part read
"Grade the part" in a lane and counted as ready on its card, and moving a lane
changed a verdict. The chain rule, read lane by lane, is replaced.
[docs/design/page.md](../design/page.md) describes each change.

- **Every partner's lane reads the yard's.** Its names are translations of the
  yard's, and its readiness is the acceptance of the yard's row against its
  profile: the row its card counts, so the lane's verdict is the card's and the
  API's for that row. The lanes' order is display only. The yard's lane stands
  first and is the one source; the section is "One part, in each partner's
  words".
- **Picking a lane up is the visitor's.** A partner's lane from the third place
  on can read the lane before it instead (`pickup=`), to show how one
  partner's words read into another's: a small link glyph in the gap before
  the lane toggles it (`link=`, a redirect without a script), its name in
  words ("demo-ymm-marketplace reads demo-aces-shaped"), no row of controls. A
  lane picked up says so in its head, and is judged on what reached it, which
  its card does not count.
- **A pick is never confirmed.** A choice says what tells its options apart
  (years, make and model or part type, and each qualifier, from the entries'
  own mappings), or that nothing in its list does. A pick reads "Picked, not
  confirmed" and changes no verdict of its own lane; when the lane is not
  ready, the choice says whether the part is ready once its own record names
  the right one, or that no pick makes it ready and why (a trim or engine only
  a VIN's decode tells).
- **One word a state:** Ready, After a fix, Can't tell yet, on lanes, cards,
  their legend and a vehicle's page. "Ready once you pick" and "Needs trim or
  engine" are gone, with the violet `--decode` tokens; a `no-decode` rule
  needs the VIN. A reason code is shown only in a request popover.
- **Terms.** The row field `side` is a part's **position**, as an ACES-shaped
  partner says it; the seed's ACES-shaped profile asks for a position, and
  its note, not its fix sentences, calls its price rules its own feed's, not
  ACES fitment's, so its price fixes read as every partner's do.

This replaces, above: "each partner's lane writes it in that partner's
language, reading only the lane to its left"; the Why's "A part read lane by
lane says what translation is … a fact a partner leaves out is gone for the
lanes after it"; and the first amendment's "A lane moved first is the source"
behaviour, which the landing no longer has.

- **Removed:** a partner's lane as the source (typing a part in a partner's
  words), the arrows drawn between lanes, the blue and violet states, and
  reason codes on lanes and cards.
- **Considered:** scoring the cards through the chain (a partner would be
  graded on another partner's feed, and the count would change with the
  order); a row of toggles under the lanes (the owner asked for one small,
  visual control and no extra row); a pick that makes its lane ready, marked
  (a blind pick still read as a match, and the lane would disagree with its
  card).

## Amendment (2026-12-18): one fix-first list, a vehicle's parts by name, and commands by partner name

A hallway test found no single "do this first" across partners, a vehicle's score opening JSON
instead of its parts, and API hints that picked a partner by its place in `profiles`
([#488](https://github.com/joshuasprow/nitrovin/issues/488)).
[docs/design/page.md](../design/page.md) describes each change.

- **Fix first.** Above the partner cards, one list across every partner that reads the
  inventory. A fix's side is its rule's kind, which `/v1/acceptance` now names on each reason
  (`rule`, additive): required, one-of and placeholder rules are the yard's own records' and come
  first, a fix several partners share being one by its rule's kind and field, in the words most
  of them use, naming each partner with its own count; unmapped-* fixes are the partner's,
  grouped by partner. Each list is sorted by the parts a fix unlocks for any one partner, then
  the dollars; every count is a card's own (`reasons[].parts`), so the page still sums nothing.
  A card's own list stays, biggest first, open on the first card.
- **A partner that cannot read the inventory is in no count.** One whose part list is on
  another spine than every list the yard reads, and whose scoreboard shows it read none (an
  unmapped-part rule held parts back, and it accepted none), is no card, no vehicle row and no
  part of a headline, of Fix first or of the part the lanes open on; it is named apart, with why
  in one line. A partner on another spine with no such rule reads the inventory.
- **A vehicle's score opens its parts.** A partner's dots and score are one button, its name
  short, that lists the vehicle's parts by name, each with its state and its fix or why. The
  request is behind `{ }`.
- **A screen reader reaches what opened.** A fix list opened by a press focuses its first fix;
  a request popover and a parts list open on their Close. A fix is one run of words, its
  examples a list of links; a `{ }` mark is no word; a vehicle page's column header is its
  partner's name alone, gone with the table under 48 rem, each cell then naming its partner.
- **Commands select a partner by name.** Every path reads
  `.profiles[] | select(.name == "…")`. A partner card's API call holds the request's commands,
  whose jq prints the card's ready figure; on a visitor's file the request body is built by the
  worker in the browser and saved by the visitor, and no command is run by the page.
- **A stock part opens with what it was judged by.** `/v1/acceptance` echoes a stock row's
  catalog `vehicle` and `year` (additive), so a part without a VIN opens in the lanes with them;
  a scored source says what its data is as of.
- **Removed:** Developers' "Run it" button inside a card's API call (the card holds the
  commands), and the 32 px figure button in a vehicle's dot row (the row's one button is 44 px).
- **Considered:** summing a shared fix's parts across partners (a part would count once a
  partner), sorting by dollars first (a missing price, no dollars by definition, always came
  last), grouping shared fixes by their words (two partners' words for one fix counted twice),
  and a fix-first list with the cards' own lists dropped (a partner's owner reads only
  that partner's).

## Amendment (2026-12-18): a search palette finds a part, a vehicle or a fix

In a hallway test a counter clerk took 15 steps to find one starter motor. The vehicles' Find
took a year, make and model only in their exact order and spelling, and found no part,
stock number or interchange number. A yard owner pieced "what should I fix first" together
from three lists ([#493](https://github.com/joshuasprow/nitrovin/issues/493)). Three
searches were prototyped on the real page, and the owner picked the command palette.
[docs/design/page.md](../design/page.md#the-search-palette) describes it.

- **One search, in the header.** Search opens a modal palette, as do Ctrl or Cmd K and `/`
  outside a field. It holds one combobox, and its results are typed: Ask (what to fix first,
  which opens Fix first), Fix (one of Fix first's fixes), Part (each partner's state and fix,
  opening the part in the lanes) and Vehicle (its page). Without a script, Search is a link
  to a results page the server draws (`GET /?find=`), so the page still works without
  JavaScript.
- **It reads what is scored, never a source whole.**
  - The Demo Yard: its score, indexed once.
  - A stock source: the kept score, indexed as Score it scores. With no score kept, a
    search reads at most 1,000 rows and says to score the source for the rest and for Fix
    first.
  - A visitor's file: the browser's worker searches it, as it draws the file's landing, so
    no request carries the query or a row.
- **It reads a query as the counter says it.** It knows make and model in any order or
  spelling, through the loaded vehicle vocabularies and vPIC's names. It knows a short list
  of nicknames and of part synonyms, typos of an edit or two, two-digit years and ranges,
  and numbers and VINs whole or in part. A word it cannot read is shown as not read and
  narrows nothing. Results rank by relevance, then by readiness: of equal matches, the part
  ready for the fewest partners comes first.
- **Fix first is #488's list.** What to fix first opens the page's own list. The palette
  repeats none of its sums.
- **Removed:** the vehicles section's own Find a vehicle box, whose every query the palette
  answers, in any order or spelling. The make select stays. A link with its key (`q=`)
  moves for good (`301`) to the search (`?find=`).
- **Considered:**
  - One box at the top that answers as you type. It was one step shorter, but it takes the
    top of the page and the keyboard shortcut helps only a desktop.
  - A box that narrows the whole page in place. It reloads the page on every search, and
    the "why" stays in the lanes.
  - Scoring a stock source at each keystroke, which reads a live connector whole per letter.
  - Searching a visitor's file on the server, which would send its rows.

## Amendment (2026-12-18): a blank field gets one plain fix, and Fix first ranks by dollars and opens its parts

A second hallway test found that a blank field got fixes that argued with each other. A part
with no interchange number was told to add it and also to check it for a typo. A part with
no part code was told to map the part code. A part with no VIN was told to add or correct the
VIN, or the make, model and year, or to map them. Fix first left out the parts a partner
can't tell yet, and it ranked 106 parts worth $9,050 above 84 parts worth $12,705. Its rows
led only back to the partner card's sentence. The 69 parts with no VIN read as one Honda
Odyssey ([#502](https://github.com/joshuasprow/nitrovin/issues/502)).
[docs/design/page.md](../design/page.md) describes each change.

- **A blank field gets one fix, said plainly.**
  - A rule undecided because the field it reads is empty (`no-field`), or because only a
    VIN's decode tells the vehicle (`no-decode`), says the one fix: give the field. The
    fixes are "Add the VIN.", "Give it a part code." and "Add its interchange number.".
  - The fix is chosen for each part, by the field that is empty. The lanes, the cards, a
    vehicle's page, the search and Fix first all say it.
  - A part never gets a second fix, in other words, for a field another rule already asks
    for.
  - The partner's own words stay for a field that is there. The Demo Yard's ACES-shaped
    profile's unmapped-vehicle fix is now "Correct the VIN, or map the vehicle's model and
    years in demo-aces-vehicles.". That rule also drops a part whose VIN decodes to no
    vehicle (the seed's partial VINs) and one whose vehicle the yard's own list does not
    hold. So the yard's correction stays in the sentence, and only the "add" for a VIN that
    is not there goes.
- **Fix first counts what a partner can't tell yet.**
  - Each part is counted once, under its first undecided rule, and listed under the fix
    that would tell.
  - A scoreboard counts these parts by rule, not by the field that is empty, so these
    counts come from the answer's rows: `.rows[].verdicts[]`, its first `undecided` entry's
    `why`. They are counts of the same answer. This bends "the page sums nothing", which
    holds for every other figure.
  - A field left empty is the yard's fix, together with a required rule on the same field.
  - Other undecided rules go where their kind puts a drop.
- **Fix first ranks by the dollars a fix unlocks, then by its parts.** This reverses the
  parts-first order of the amendment above, at the owner's call. A fix with no price, which
  has no dollars by definition, now stands after every fix with a price.
- **A fix opens its parts.**
  - Up to three of its parts follow it by name (part, vehicle, stock number), and each
    opens in the lanes.
  - Its count links to the page of all its parts (`?fix=`). That page is read from the
    search index, which knows each part's first fix, and it lists each part once, a page of
    100 at a time. It says that Fix first's figure is the most for any one partner, which
    is why its own count can be higher.
  - A fix's id names the fix, not its place in the ranking: its field and a hash of its
    rule's kind, its field and its partners. A saved link holds while those do, and one
    that no longer matches says so.
  - A partner's count in a row is words now, not a link to its card's sentence.
- **The parts with no VIN are many vehicles.**
  - Each part names its own vehicle. A part with a VIN and no make or model of its own
    (a stock source read by VIN, a file with a VIN column alone) is named by the VIN's
    decode, or by its VIN when no decode names one. "No vehicle named" is for a part with
    neither. A partner's header says it names each part's own vehicle, and its ready cell
    gives that name.
  - Search's "N parts found with no VIN" opens exactly those parts: one part opens in the
    lanes, and more open on the no-VIN page narrowed to the search (`&find=`), with their
    own figures and request.
- **Removed:**
  - The per-partner links from a Fix first row to its card's fix list.
  - The no-VIN page's "calls it", which named the first part's vehicle.
  - Search's special "Add the vehicle’s VIN: …" sentence, which the plain fix replaces.
- **Considered:**
  - Re-sorting "Only the partner can fix these" by who acts. The owner declined it, so a
    drop's side is still its rule's kind.
  - Counting the parts a partner can't tell yet by rule alone, as the scoreboard does. That
    puts a blank part code and a part code that no list reaches under one fix.
  - Listing every part of a fix in a popover on the landing. The page would carry thousands
    of links, and a stock source keeps only its first page of rows.

## Amendment (2026-12-18): search reads a brand's old name, a bare number and the API, and the page's request answers its rows

The second hallway round on v0.10.5 found three searches that came back empty and a saved
request with nothing in its rows ([#499](https://github.com/joshuasprow/nitrovin/issues/499)).
A yard owner typed "dodge ram" and got "No part matches" with 23 Rams in the yard. A counter
typed the interchange number `1601` without its prefix and got "Nothing to find". A developer
typed "api", "curl" and "request.json" and found no way to the commands. The request.json a
developer saved said `"limit":0`, which answers the scoreboards alone, so the per-part
verdicts behind each card needed a hand edit.

- **A make that became its own brand.** vPIC files the older trucks as Dodge's model Ram and
  the newer ones under the make Ram. A vPIC model named as another vPIC make now reads as
  that make's models too, so "dodge ram" finds every Ram, as "ram 1500" does. The rule comes
  from vPIC's names, not from a list.
- **Four digits that are no model year are a number's own run of them.** A token from 1950
  to 2035 is still a year. Four digits outside that range are read as a number only where
  a part's stock, interchange or OE number or part code holds them as its own run of digits,
  with no digit beside them: `1601` is DEMO-1601, not DEMO-24216-01. Four digits that only
  a VIN or a longer run holds are a word not read and narrow nothing, so a truck's series
  or an engine's ("chevy 2500", "camry 2400") keeps its parts.
- **An Ask for the API.** A developer's word (api, curl, jq, json, request.json, MCP,
  developers) is an Ask, "How do I call the API?", which opens Developers with its Close
  focused, as the Ask for what to fix first opens Fix first.
- **The page's request answers the rows it counts.** The request every card and Developers
  send, and the request.json a visitor saves, carry a `limit` of every row, up to a page of
  1,000; the rest follow its `next`. A card's figures add each part's verdict for that partner
  (`.rows[]`), and Developers says where the next page is when there is one.
- **Removed:** nothing.
- **Considered:**
  - A fixed alias list (Dodge Ram, Ram). It would stay short of the next brand to split off,
    and vPIC already names both.
  - Reading every four-digit token as a number. It would take "2017" from the year.
  - Reading four digits inside any number or VIN, as five do. Nearly every four digits are
    inside some VIN, so "chevrolet 2500" went from 336 parts to none.
  - Leaving `limit` at 0 and adding a third command for the rows. The saved file would still
    answer no rows, so the command could not run on it unchanged.

## Amendment (2026-12-18): the scoreboards come first, and say what they stand for

A second hallway round found a buyer-group director on a 1024 px tablet four scrolls from the
partner scoreboards, under the lanes and the whole Fix first list. The fourth lane was cut off
at that width. Nothing on the page said whether nitrovin sends the parts, which real partners
the invented ones stand for, or what it costs. The note that their ids are invented, not
licensed data, was only in `/v1/acceptance`'s answer. The staff review read "Not reviewed: 2
of 3 mappings were set by a person", and no figure said how much of a ready count rests on
reviewed mappings ([#500](https://github.com/joshuasprow/nitrovin/issues/500)).
[docs/design/page.md](../design/page.md) describes each change.

- **The readiness comes before the lanes.** Ready to send, partner by partner follows the
  intro. It holds the cards, every card's fix list closed, then the yard's first three fixes
  of Fix first (the partners' first three when every fix is a partner's, each saying whose)
  and **See all N fixes**, a link to the whole list, which now follows the lanes. The lanes
  are the "how" for whoever scrolls on. This reverses this ADR's "under the lanes".
- **The lanes fit a tablet on its side.** Up to 69 rem the lanes are two columns. From 69 rem
  they are one row, which holds the yard's lane and three partners' whole.
- **What happens after Ready is said once.** "nitrovin sends nothing itself": it translates
  and checks each part. What is ready goes out through the yard's own feed or the partner's
  API, the seam ADR 0030 draws with a commerce caller. "Itself" keeps it apart from a lane's
  "Sent without", a field a partner drops.
- **An invented partner names what it stands in for.** Its card's kind is a real-world kind,
  told by the lists its profile speaks and never by its name. Parts named by interchange number
  make it an interchange-numbered network, vehicles named by an id of its own an ACES-style
  catalog, and vehicles named by make and model a year/make/model marketplace. Its lane keeps
  its note's kind.
- **About these partners** shows each profile's note, and says that every partner is invented
  when every one is. It says what nitrovin costs: it is free software, linked to its license.
  Whoever runs it for a yard says what their service costs, and each partner says what it
  charges to list a part. The page states no price.
- **Reviewed is GLOSSARY's "Reviewer".** Only a mapping whose origin is `curated` counts. The
  staff review reads **Partly reviewed** when some mappings were set by a person and some were
  not, and says that imported, automatic and unsaid mappings do not count.
- **A ready figure says how much rests on reviewed mappings.** `/v1/acceptance` adds, per
  profile, `reviewed` (additive): the accepted rows, and their dollars, whose every mapping the
  unmapped-* rules crossed, each for a row in its scope, was set by a person. A VIN's decode
  crosses no mapping, and neither does a value the profile's own list holds as it is. A
  profile with no unmapped-* rule has no `reviewed`, and its card says "No mapping to review"
  rather than repeat its ready figure. Each card says it under its ready figure.
- **Considered:**
  - Keeping the lanes first and adding a link down to the scoreboards. The director never
    pressed it.
  - Moving the whole Fix first list above the lanes. That was round 2's layout, and it pushed
    the scoreboards down.
  - Replacing every lane's kind with the stand-in. The lanes keep the note's words, which tell
    two invented partners of one kind apart.
  - Hard-coding a real-world name per demo partner. It names no real partner and follows no
    deployer's profile.
  - Counting a row reviewed when any mapping, rather than every mapping, was set by a person.

## Amendment (2026-12-18): a phone swipes between lanes, and a lane names what it drops

On a 375 by 629 px phone the lanes stacked into a section 4.7 screens tall: the yard's lane
alone was 965 px, each partner's about 500. In the second hallway round a catalog manager
found a right fender whose position the marketplace dropped without a word, and a clerk
who linked one lane to the one before it saw "Grade the part" on a part graded A, the flag
that round one had removed. [docs/design/page.md](../design/page.md#lanes) describes it.

- **A phone swipes between the lanes.** Under 44 rem the lanes sit side by side in a sideways
  scroller, one a screen with a sliver of the next, snapping each to the gutter, each as tall
  as it is. Dots above them, each a link to its lane, and "2 of 4" say where the row stands;
  a swipe, the arrow keys or a dot says it once in the section's live region when the scroll
  settles, and a dot or a move scrolls the row alone, never the page. A lane's link to the
  one before it sits in its head there, since the lane before is a screen away. Without a
  script the scroller still snaps and the dots are in-page links. Wider screens are as they
  were.
- **A phone's lanes are shorter.** A name and what it reads as share a line when they fit,
  and a pass-through mark with nothing more to say ends its value's line.
- **A lane names what it drops.** "Sent without" gives each field's value ("Position
  (right)"), and the Demo Yard's marketplace says in its profile that it does not carry a
  position, so its card says "Sends no position" with the ready parts that have one. No
  partner's silence is read as a drop: a profile states it with a `not-carried` rule.
- **A lane picked up says what was lost before it.** A rule on a field the lane before did
  not carry says that lane sends none, and one on a name that waits on a pick there says so;
  neither asks the yard to fix what it has. Its state is still the verdict's one word, and an
  undecided rule is drawn as Can't tell yet beside a rule that drops the part.
- **The yard's lane draws every part field.** A part code or interchange number the
  inventory reads through no vocabulary, a stock source's numbers no loaded list holds, has
  its field as written, so the lane shows it and its form carries it on.
- **Removed:** the stacked phone layout, and its up and down move arrows.
- **Considered:**
  - One lane at a time with a tab strip, which hides that there are more and costs a tap to
    see the next.
  - Matching the lanes' heights, which makes every partner's lane as tall as the yard's.
  - Inferring that a partner drops a field its profile names no rule on, which would put words
    in a partner's mouth.
  - Engine and drive type from the VIN's decode: no row field holds them, and a VIN rides to
    every partner, so a drop cannot be stated as one.

## Amendment (2026-12-19): a vehicle past 20 parts is a bar, and its parts load a page at a time

A first user's stock source of 166,872 parts drew a scored landing of 1.96 MB, 1.84 MB of it
the vehicles: 12 vehicles of about 100 to 450 parts, 10,723 dots with 5,442 titles, and every
part again in its score's list, 5,360 rows. The amendment of 2026-12-18 that made a vehicle's
score open its parts by name added the titles and the list. Each list is one partner's verdicts
on the vehicle's rows, which the server holds already. [docs/design/page.md](../design/page.md#vehicles)
describes it.

- **Past 20 parts a row is a bar.** Ready, after a fix and can't tell yet in proportion, as a
  partner card's bar is, and the count in words ("412 of 450 ready"). The row's name stays
  short. At 20 or fewer, the row draws its dots and its list as before, so the Demo Yard,
  whose vehicles have at most 10 parts, is unchanged.
- **Its parts are a page, then a fetch.** The row is a link to one partner's parts of the
  vehicle as a page of its own (`/?…&vehicle=<VIN>&partner=<name>`), 100 at a time, as a fix's
  parts are. With a script, the link is the button that opens the row's popover, which fetches
  the same list, the list alone, from `/ui/vehicle/parts` once it opens, focuses its first
  part and says which hundred it shows in a status line. A stock source's list is read from
  its kept score, the vehicle's rows sent as its card sends them; the source is never read.
  The browser's module holds no Demo Yard and scores no stock source, and a visitor's file
  draws no vehicles, so it fetches none; a request that names a file stays in the browser.
- **A vehicle's page draws its table 100 parts at a time.** Its fixes and request stay the
  whole vehicle's.
- **A budget holds it.** A stock source of 12 vehicles of 450 parts draws a vehicles section
  under 150 KB, and no row draws more than 20 dots (`TestVehiclesCap`). On a synthetic source
  shaped like the first user's (166,872 rows, 450 a VIN), the section went from 3.70 MB to
  141 KB and the page from 3.78 MB to 218 KB; a re-served page from 60 to 27 ms.
- **The score's time is not the page's.** The time a scored source says is the acceptance pass
  alone. On that synthetic source it is about 0.58 s on v0.10.4, v0.10.5 and v0.10.6 alike, and
  drawing the page adds about 60 ms, so a score that took 12 to 19 s spent them reading and
  judging the source, not drawing the page.
- **Removed:** the dots, their titles and the list in the page for a vehicle past 20 parts.
- **Considered:**
  - A cap with no list, the parts only on a vehicle's page. A stock vehicle had no page, and
    the popover is where a row's parts open.
  - A smaller cap on the cards shown (fewer than 12). It thins the section without bounding a
    card.
  - Fetching JSON and drawing the list in the browser. The server draws the list once, for its
    page and its popover alike, and the script stays small.

## Amendment (2026-12-19): a row is a part or a vehicle

A deployer's stock source of 11,745 vehicles on a lot, each row a stock number, a VIN, a year,
a make and a model and no part, read as parts: "11,745 parts ready to send", Fix first's "106
parts", every list's "A part with no name", and a Vehicles section of 11,745 cards each "0 of 1
ready", opening on "A partial VIN, 13 of 17". [docs/design/page.md](../design/page.md#an-inventory-of-vehicles)
describes the result.

- **What a row is, decided once per inventory.** A stock source's header says it first, through
  the word it already has: `source` (ADR 0019), `shelf` parts and `yard` whole vehicles, unless
  the `fields` it declares name a part (`part_code`, `interchange`, `oe_number`, `grade`,
  `side`). A yard source that declares none is read by its first 50 rows' fields, once, and the
  answer holds while nitrovin runs, scored or not, so the page never turns from vehicles to
  parts when Score it reads past them. A visitor's file holds vehicles when its column map maps
  no part field. Rows that mix the two count as parts. No header field is added.
- **One noun.** Every count the page says goes through one noun for the inventory's rows: the
  cards, Ready to send, Fix first and a fix's page, the Developers figures, a search, and the
  lanes' heading and source note. A row of vehicles is named by its vehicle and stock number.
- **A vehicle is a word a partner.** In an inventory of vehicles the Vehicles section draws each
  partner's state as one word, Ready, After a fix or Can't tell yet, with the fix, in place of
  a vehicle's dots and its "0 of 1"; the vehicles stand by make, model and year, partial VINs and
  VINs that name no vehicle last, 12 a page as before. The states are the verdicts the score
  kept, so a partner's Ready vehicles are its card's ready count.
- **A stock source's rows sent again score as the source's.** A vehicle's request and page, its
  parts list and the lanes on a stock row sent the rows as a request's own, judged by every
  rule, while the source judged a yard's by the vehicle rules alone (ADR 0019) and an unpriced
  source's by no rule on price: on main a card disagreed with its own rows' verdicts on most
  rows of a yard, of vehicles or of parts. An acceptance request now says what its rows hold
  (`holds`, `shelf` or `yard`, beside `unpriced`; refused with no `rows`), and every request
  the page builds from a stock source's rows sends the source's.
- **Every figure of a stock row is the verdict the score kept.** A row sent again still loses
  what the source names itself: its own decode, or a catalog vehicle where no VIN decodes; at
  a 5-character VIN with the source's decode, 74 of 90 verdicts disagreed. So the score keeps
  each row's verdict for each partner, each distinct one once, and a vehicle's card, its page,
  its parts list and the lane on a stock row read them, so they agree with `/v1/acceptance`
  over the source whatever the row carries. The `{ }` request stays the reproducible call, and
  says when the source names its vehicles itself.
- **Parts are unchanged.** The Demo Yard's landing is byte for byte the same, and a shelf's
  differs only where the page already varied between loads.
- **Considered:**
  - A new header field (`holds`). `source` already says what a stock source holds, and the
    page has a file's column map; a second word could disagree with the first.
  - Reading the vehicle's rows from the source for its page (a request naming the source and
    its rows' ids). It reads a connector's relation whole for one vehicle, and a lane's typed
    row is no row of the source.
  - Carrying a source's decode or catalog vehicle in a request's rows. A new row field for a
    decode the page alone sends, and the lanes on a stock row would still score again.
  - Least-ready-first ordering for vehicles. It put the rows no partner could read, partial
    VINs, at the top of the section.

## Amendment (2026-12-24): the page is Fix first, told for one reader

The landing answered every reader at once. It opened on a headline about translation, then drew
each partner's scoreboard, a card of first fixes, the lanes, the whole fix list, the vehicles,
the partners' notes and three kinds of request popover. Its maintainer called it a kitchen sink
three times in six weeks, and each redesign briefed as a structure was sent back
([#540](https://github.com/joshuasprow/nitrovin/issues/540)). ADR 0034 gave `/` to a visitor
with a VIN and ADR 0033 gave a deployer's audience a page of its own, which left `/inventory`
with one reader of its own.

**The reader is the person at a yard who keeps its inventory records.** The page is what that
reader asks, in order, each answered by one thing:

1. *How many of our parts aren't going out?* A row for each partner: held back, of the total.
2. *How much of that is ours to fix?* Beside it, the parts that wait on the yard's records and
   those that wait on the partner. The two add up to the held back, since a part is under the
   one fix that is first for it at that partner.
3. *Which of ours first?* One list of the reasons in the yard's records, then those only a
   partner can clear, under each partner's name.
4. *Which parts does this reason cover?* One reason is open beside the list, with the first of
   its parts and a link to all of them.
5. *What do I change in our own system?* The open reason's field, and in a part's dialog what
   that part holds in it now.

[docs/design/page.md](../design/page.md#fix-first) describes the page.

- **The page is named for what it is for.** Its heading and its title are "Fix first". The
  headline "One inventory, in every partner's language." is the decoder's and the story page's
  to show, not this page's to claim.
- **The reasons in the yard's records are ranked by parts, not dollars.** The amendment of
  2026-12-18 ranked Fix first by the dollars a fix unlocks. On a real shelf of 169,102 parts the
  largest reason by far was the price itself (a placeholder on 14,776 parts), which has no
  dollars to rank by and so fell below a reason of 705 parts. One list ranked by parts, each
  reason showing its dollars where its parts carry a price, ranks both without a second group.
  A partner's own reasons keep their order.
- **One reason is open, chosen by a link.** `?reason=<id>` opens a reason by its fix's id, the
  id a fix has had since #502; with none, the largest reason in the yard's records is open. So
  the field to change and the parts are on the first page, and the page works whole without
  JavaScript. A reason the inventory no longer holds answers 404, as a fix's page does.
- **A part opens a dialog, not the lanes.** A part of the open reason, and of a fix's own page,
  is a button whose popover says what to change and what the part holds in that field now, its
  stock number, VIN and other fields, and each partner's verdict with its fix. The reader's
  question of one part is "what do I change on this one", which the lanes answered with every
  partner's translation of every field.
- **The lanes are the page of one part.** A request that names a part (`row`, a field) or asks
  something of the lanes draws the lanes alone, with a link back. A search result and a
  vehicle's part open there. Fix first links to none.
- **What left the page.** Each partner's card with its bar, its "ready on reviewed mappings"
  and its own list of fixes, which the one list holds; the card of first fixes and "See all N
  fixes", which the list replaces; Vehicles in the yard; About these partners, of which a
  profile's note remains beside the reason only that partner can clear; the API call popover on
  each card and Developers in the foot. A vehicle's page, its parts page and the request it
  shows remain, reached from search.
- **The way in is drawn only where it is needed.** The inventory chooser shows where an
  instance offers more than one inventory or can load a visitor's files, and Your own files
  where files can load: a public instance with no stock keeps both, and a deployer's instance
  with one stock source shows neither.
- **A stock source may name itself.** A stock file's header takes an optional `label`, the
  words a page uses for the source; with none the page says "stock source" and its name, as
  before. The words are a deployer's to supply, as a story's are (ADR 0033).
- **Considered and set aside.** Three structures were built on a real inventory before one was
  chosen: the five answers down one column, which put the field and the parts behind a click;
  two columns, the yard's and the partner's, which gave the most room to what the reader cannot
  act on; and the list with one reason open, chosen. A second group for reasons with no dollars
  ("No price to rank by") read oddly with one priced reason beside it. Keeping the lanes as the
  detail behind a reason's part was built and replaced by the dialog. Removing the lanes and a
  vehicle's pages from `/inventory` altogether is left for a change of its own: search and a
  vehicle's parts still open them.

This amends "the landing is the one page" (2026-12-18) and "the scoreboards come first"
(2026-12-18): the scoreboards are the table, and the lanes are no longer on the page.
Supersedes the ranking in "Fix first ranks by dollars" (2026-12-18) for the yard's reasons.

## Amendment (2026-12-29): a reason has one figure, its parts counted once

A reason carried two totals (#546). Its row in the list and Held back in the open reason gave
the most parts any one partner holds back for it; Its parts, a few lines below, counted each
part once across the partners. Where the partners hold back different parts for one reason the
two differed (705 and 710 on one inventory), and only the page of all its parts said why.

- **A reason's figure is the parts held back for it, each counted once across the partners.**
  The list of reasons, Held back, Its parts and the page of all its parts give it. Its dollars
  are the list price of those same parts, each once.
- **The figure is read from the rows.** A scoreboard counts one partner's parts, so the tally
  that reads every row for the parts a partner can't tell yet also counts the parts held back
  by the partners that hold each back.
- **Each partner's own count and dollars stay under For,** and the partners' table is each
  partner's own, as before.
- **The rankings read the figure.** In your records is ranked by it; a partner's own reasons
  keep their order, dollars then parts.
- **What left the page.** The sentence on the page of all a reason's parts that explained the
  two figures.

This amends "one fix-first list" and "Fix first ranks by dollars and opens its parts"
(2026-12-18), where a fix's figure was the most for any one partner and the page summed nothing.
