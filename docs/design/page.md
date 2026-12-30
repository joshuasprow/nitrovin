# The pages as built

`GET /` is the **decoder** (ADR 0034; [The decoder](#the-decoder), at the
end). `GET /inventory` is the **landing** (ADR 0031), which was `/` before
it and which the rest of this file describes. It is **Fix first** (ADR
0031's amendment of 2026-12-24): what an inventory has held back from
each partner, and why. It draws how many parts each partner holds back
and whose they are to clear, the reasons with the most parts first, and
the parts of the reason that is open; then **Your own files**. The
header's **Search** finds a part, a vehicle or a fix in the inventory. One
part, read in every partner's **lane**, is a page of its own.
This file describes it as built. The code is the source:
[landing.html](../../pkg/ui/landing.html),
[fixlist.html](../../pkg/ui/fixlist.html),
[landing.css](../../pkg/ui/static/landing.css),
[landing.js](../../pkg/ui/static/landing.js),
[files.js](../../pkg/ui/static/files.js),
[search.html](../../pkg/ui/search.html), [search.js](../../pkg/ui/static/search.js),
[search.go](../../pkg/ui/search.go),
[landing.go](../../pkg/ui/landing.go), [fixpage.go](../../pkg/ui/fixpage.go),
[lanes.go](../../pkg/ui/lanes.go),
[vehicles.go](../../pkg/ui/vehicles.go), [inventory.go](../../pkg/ui/inventory.go)
and [files.go](../../pkg/ui/files.go). [DESIGN.md](../../DESIGN.md) is
this file's map.

The plate's pages, the inventory page and the Vocabularies dialog are gone
(#456); their links move here or answer `410` (`pkg/ui/gone.go`). Their
look, ADR 0027's, is described in
[docs/design/page.md at f5a38dd](https://github.com/joshuasprow/nitrovin/blob/f5a38dd/docs/design/page.md).

## Ground rules

- **No inline style or script.** The CSP refuses both. Every look is a class
  in the stylesheet; a script moves things only through the CSSOM.
- **A page is told for one reader.** It answers that reader's questions in
  order, each by one thing, and a section that answers none of them is
  not on the page (AGENTS.md, "Design Changes"; GLOSSARY "Reader's
  story"). Sent back three times, each time as a kitchen sink: the
  landing grew a section for every reader, the lanes, the scoreboards,
  the fix list, the vehicles, the partners' notes and the requests.
- **No raster images.** Icons are inline SVG with `currentColor`.
- **The page works without JavaScript.** The server draws every answer for
  what the URL carries: a reason opens by a link, the lanes are one GET
  form, and everything a script does is a request a form or a link can
  make too. Scripts only make it live.
- **Popovers, not scripted overlays.** A part's dialog and every request
  popover open by `popovertarget`; a choice is `details`.
- **WCAG 2.2 AA in both colour schemes.** Text meets 4.5:1, a field's edge
  and every state's mark 3:1 (Contrast pairs). Every control is at least
  44 px high. On a coarse pointer (a finger) an open
  choice's summary and the grip are 44 px too. Every state is checked at
  1280, 390 and 320 px.
- **The worker draws what only the browser holds.** On a server with an
  inventory of its own the landing is the server's answer
  (`workerConfig.Landing`); on a visitor's file (`file=`) the browser's
  worker draws it, and a bare `/inventory` too once the browser holds a file. A
  visitor's file is never uploaded, and nothing on its landing sends it
  or its name. Its request body (`request.json?file=`) is built by the
  worker in the browser, a link the visitor saves; the commands beside
  it send the saved file only when the visitor runs them.
- **A visit scores nothing twice.** The Demo Yard's acceptance, the whole
  yard's and each vehicle's, is scored once while the server runs; a part
  asked for by `row=` is read from it, and a `row` that is no number from
  0 is refused before anything is scored. A visitor's file is scored in
  the browser at each load. A stock source, which may be a live
  connector, is never scored on a visit: its landing says **Not scored
  yet**, and **Score it** (`score=1`) scores it whole, in one pass,
  saying how long that took and when (10,000 parts in about 0.2 s, 50,000
  in about 1 s, on a laptop). `serve` takes the same score of each source
  once as it starts, behind its listener, with the vocabulary choice the
  source's bare address opens on: that address says Not scored yet only
  until then, or while the source cannot be read, which `serve` tries
  again until it is scored. A Score it pressed
  while a score of the same source and choice is being read waits for
  that one. The score is kept, with when it was taken:
  the page's plain links (a reason, a fix's parts, a vehicle) and Back
  read it, never the source, and none carries `score` on. Its parts open
  in the lanes by their fields (`f.`), never by a row. A lane's field, a
  pick or a filter longer than 256 bytes is refused (400).
- **A search reads what is scored, or a bounded part.** The palette
  searches the Demo Yard's score, a stock source's kept score, or a
  visitor's file in the browser's worker, scored there once a file and
  column map; a stock source with no score kept is read for at most
  1,000 rows a search, and the results say so and offer Score it. No
  request carries a search of a visitor's file: its query and its rows
  stay in the browser. A query longer than 256 bytes is refused (400).
- **A lane says what Fix first counts.** A partner's lane reads the yard's
  row, the row Fix first counts and `/v1/acceptance` judges, so its state
  is theirs whatever the lanes' order (#487); only a lane the visitor
  picks up reads another, and says so in its head. A pick is never
  confirmed: it changes no verdict of its own lane. Sent back twice: a
  chain read lane by lane, where a later partner lost what an earlier one
  dropped and a move changed a verdict.
- **One word a state.** Ready, After a fix, Can't tell yet, the same on
  the lanes, a reason's parts, a part's dialog, the search and a
  vehicle's page; a reason code is in a request popover alone. A
  reason's parts, a part's dialog and the search say After a fix only
  where a change in the yard's own records clears the part for that
  partner, and **Waits on the partner** where a list the partner keeps
  holds it back (#547); the lanes and a vehicle's page say After a fix
  for both.
- **A blank field gets one fix: give it.** "Add the VIN.", "Give it a
  part code.", "Add its interchange number.", the same wherever the part's
  fix is said, and never a second in other words. Sent back twice: "map
  the part code… the part has no part code to check" and "check the
  interchange number for a typo" on a part with none.
- **A figure is an acceptance answer, and a request shows it.** Fix
  first's figures are the inventory's one acceptance answer, each part
  counted under the one fix that is first for it at each partner; they
  open no popover. A figure on a vehicle's page and a lane's values each
  open a request popover: the figure's path in the answer (jq), and the
  request's body and value. A path selects a partner by name
  (`.profiles[] | select(.name == "…")`), never by its place in
  `profiles`. The inventory's own request is `/inventory/request.json`:
  it answers the rows it counts too, each part's verdicts (`limit` every
  row, up to a page of 1,000, the rest after its `next`), so a request a
  visitor saves reproduces each part behind a figure. A vehicle's
  commands are on its page (`#dev`, linked from its figures; following a
  link to the page closes the popover), a stock source's as the Demo
  Yard's. A lane's popover lists the requests that gave its values, each
  with its commands.
- **A partner that cannot read the inventory is in no count.** A
  partner whose part list is on another spine than every list the yard
  reads, and whose scoreboard shows it read none (an unmapped-part rule
  held parts back and it accepted none), is no row of the partners'
  table, no reason, no part of a vehicle page's headline or the part the
  lanes open on: it is named under the reasons, in **Can't read this
  inventory**, with why in one line. A partner on another spine with no
  such rule reads the inventory like any other.
- **What a press opens takes the focus.** A part's dialog and every
  request popover open on their Close (`autofocus`). A reason is one
  link for a screen reader, its fix then its count.

## Composition

The landing is told for one reader, the person at a yard who keeps its
inventory records, and answers that reader's five questions in order
([fixpage.go](../../pkg/ui/fixpage.go)):

| The reader asks | What answers it |
| --- | --- |
| How many of our parts aren't going out? | the partners' table: each partner's held back, of the total |
| How much of that is ours to fix? | beside it, what waits on the yard's records and what waits on the partner |
| Which of ours first? | the reasons: those in the yard's records, the most parts first, with their dollars where the parts carry a price, then those only a partner can clear, by partner |
| Which parts does this reason cover? | the reason open: its first 8 parts, each opening a dialog, and a link to all |
| What do I change in our own system? | the reason open's field, and in a part's dialog what the part holds in it now |

One column, at most 80 rem wide, in this order:

1. **The header**: the name, which links to `/`, the decoder, then Search (the
   search palette), Your own files (`/inventory#files`), API, and Update now once
   a new release's worker waits.
2. **The head**, at most 56 rem wide: the heading, **Fix first**
   (`--t-h1`), and the lede, "What is held back from each partner, and
   what to change first."
   - **The inventories**, only where the instance offers more than one or
     can load files: a chip each (the Demo Yard, each stock source by
     its header's `label`, else its name, each file this browser holds,
     then "+ Your own CSV", which goes to Your own files). The one shown has a check (and `aria-current`); a chip's
     icon says where it is read, a server or this browser (the words are
     its title and hidden text), and its badge its parts. An invented
     inventory says so in a pill inside its chip, after the badge
     ("Invented", its hidden sentence part of the chip's name; #552); an
     invented partner says so in its own row of the partners' table.
   - **The line naming the inventory**, once it is scored, in `--muted`:
     its parts and its list price in all, "2,000 parts of the Demo Yard,
     $346,825 at list price." With one inventory and no files, so no
     chips, the line ends by saying the inventory is invented, in words,
     when it is. A stock source
     whose header has a `label` is called by it, else "stock source
     <name>".
   - **A scored stock source's score**: a round ↻ Score it again, 44 px,
     named "Score <the source> again" by the words the line above calls
     the source, as Score it's hidden sentence is ("Reads every vehicle
     of <the source> once, where it is loaded."),
     `aria-busy` and turning while it reads (under reduced motion it turns
     not, and says "Scoring…"); beside it a clock, how long ago the score
     was taken and how long it took ("just now · 31 ms"; landing.js
     counts up from the age the server measured, whatever the visitor's
     clock says, its time in the visitor's zone as the title; the server's
     UTC without a script), amber with "may have changed", said with or
     without a script, once it is 10 minutes old. When the source says
     what its rows are as of (a file's `as_of`, a connector's oldest
     row's), the line ends "the source's data as of 12 November 2026".
     The vocabularies its rows are read through are selects folded under
     **How its codes are read**, a `details` whose summary is 44 px high.
     Each select is the page's control in every engine: 44 px high, a
     1 px `--field-line` edge, a 10 px radius, `--t-body`, the focus
     ring. The page draws it (`appearance: none`), its arrow in `--muted`.
3. **No inventory to read yet**, on a server with no inventory in a
   browser that holds none, in place of 4 to 8: one card, Start the
   server with…, its two commands each labelled (the seed, or a stock
   source beside profiles). A refusal (no partner's profile is loaded, so
   nothing is scored) is a box on `--held-bg` edged in `--held`, in the
   same place.
4. **How nitrovin reads it** (`#columns`), on a visitor's file: its
   column map, each column's guess a select, and Score with this map
   ([Your own files](#your-own-files)).
5. **Not scored yet** (`#score`), on a stock source with no score kept,
   in place of 6 and 7: the heading (`--t-h3`), one sentence (scoring
   reads every part once, where it is loaded, and finds what each partner
   holds back), the vocabularies its rows are read through, and **Score
   it**.
6. **The partners' table** (`#held`): a row a partner, its held back of
   its total, and how many of those wait on the yard's records and on the
   partner ([Fix first](#fix-first)).
7. **The reasons** (`#reasons`) beside **the reason open** (`#reason`);
   with nothing held back, one line in their place.
8. **Can't read this inventory** (`#unread`, its heading `--t-h4`): the
   partners left out of every count, each with its kind and why in one
   line, in a dashed box.
9. **Your own files** (`#files`), where files can load: what the browser
   holds and the inputs to load more, drawn by `files.js` from
   `/ui/landing/files` once the worker runs; before that, Load your own
   files and what it costs (the module, about 12 MB, once). Without
   JavaScript it says the files need it.
10. **[The foot](#the-foot)**: the pages a visitor can go to, Fix first
    the one marked here, then the release and data month. The error
    page's foot is the same; its status is a small badge in
    the data face ("404 Not Found"), its heading plain words ("There is
    nothing here").

The page of one part ([Lanes](#lanes)), the page of one fix's parts
([Fix first](#fix-first)), a vehicle's page ([Vehicles](#vehicles)) and
the search's results each stand between the same header and foot, under
a back link.

A link to the plate's part-number mode (`/?from.fitment.number=`) lands
on `/inventory?f.interchange=…#lane0-interchange`: the number in the yard
lane's field, brought into view below the lane's head, with a brief
accent ring (2.4 s; a still ring under reduced motion). A VIN named
beside it lands the same way in `#lane0-vin`. A link that named a VIN
alone (`/?from.vin=`) lands on the decoder.

On iOS the root size is the system's body text (`-apple-system-body`, 17
px at the default size), so Larger Text scales the page; everywhere else
it is 16 px. A long word in a heading breaks, hyphenated, rather than run
off a narrow or zoomed screen.

## Lanes

The lanes are the page of one part. A request that names a part (`row=`,
any `f.` field) or asks something of the lanes (`lanes`, `move`, `drop`,
`add`, `pickup`, `link`, a `pick.` or a `filter.`) draws a back link, Fix
first, to the landing of the same inventory, then the lanes
(`#part`, **One part, in each partner's words**), and nothing else of the
landing. A search's Parts and a part of a vehicle's page open there. Fix
first links to none: its parts open a dialog. With no part named the
lanes open on the first part ready for every partner that reads the
inventory. Under the lanes, links to another part, each led by its
state's mark: Another part, ready everywhere; One that needs a fix; One
that needs its trim or engine, which some partner can't tell yet.

A lane is one language: the yard's, or a partner's profile, which names a
part in its part vocabulary and a vehicle in its vehicle vocabulary. The
yard's lane is first and the **source**: its fields are what is typed or
pasted, the row Fix first counts. Every partner's lane **reads the
yard's** (#487): each of its names is a `GET /v1/translate` from the
yard's names, and its readiness is `POST /v1/acceptance` of the yard's
fields against its own profile, the row and the verdict Fix first counts.
The lanes' order is display only.

From 69 rem the lanes sit in a row, each at least as wide as its foot on
one row (four 44 px controls, their gaps, the lane's padding: about 15
rem), so that the row holds the yard's lane and three partners' whole
(1,032 px; at 64 rem, a tablet on its side, the fourth was cut off,
#500); more than
the row holds scroll sideways in a focusable region ("The lanes"), snapping
to a lane's edge, the side with more faded (a mask, so nothing shifts). A
control focused in it is scrolled clear of the 64 px faded band at either
edge. With a script it is a region and a tab stop only while it scrolls;
from 44 rem
(a tablet either way up, a phone on its side) in two columns, read across
then down. Under 44 rem (a phone) they sit side by side in a sideways scroller
that runs to the screen's edges, one lane a screen with a sliver of the
next showing, snapping each lane to the gutter (`scroll-snap-type: x
mandatory`); each lane is as tall as it is, and the page, never the
scroller, scrolls it down. Above them, "Go to a lane": a dot a lane (the
current one filled, `aria-current`), each a 44 px link to its lane, then
"2 of 4". A swipe, the arrow keys in the region or a dot says where it
stopped once it settles, in the section's one live region ("Lane 3 of 4,
demo-aces-shaped"); a dot scrolls the row alone, never the page. Focus
moving into a lane brings that lane to the gutter, and says nothing more.
Without a script the dots are in-page links, none marked current, and
"2 of 4" is not drawn, since nothing could keep either true. A partner's lane from the third place on has
its link in the gap before it: between it and the lane beside it in a
row, where the gaps cross when it starts a row of two (the corner it
shares with the lane before); on a phone, where the lane before is a
screen away, in its own head, beside its place.

- **Picked up:** a partner's lane from the third place on can read the
  lane before it instead, a partner's, to show how one partner's words
  read into another's (`pickup=<lane>,…`). Its link, a 44 px round glyph
  button in the gap before it (a broken link off; a joined one, filled
  with ink, on), toggles it (`link=<lane>`, answered by a redirect),
  `aria-pressed` and named in words, "demo-ymm-marketplace reads
  demo-aces-shaped". A lane picked up says so in its head ("Picked up:
  reads demo-aces-shaped", with the link glyph) and is edged in ink; its
  names are translated from that lane's and its readiness is what reached
  it, which Fix first does not count, so a fact the lane before does not
  carry (a grade, an interchange number) is gone. A rule that holds it
  back for a field the lane before dropped says so, in one line, never the
  yard's fix for a field the yard has ("demo-aces-shaped sends no grade,
  so the yard's never reaches demo-ymm-marketplace"), and one on a name
  that waits on a pick there says "Waits on a pick in demo-aces-shaped.".
  Moved to the first partner's place, after the yard's, it reads the
  yard's again.
- **What a lane hands on** to a lane picked up from it: its part names,
  its vehicle entry with the vocabulary it is in, the facts it carries,
  and the model year when known (from the VIN's decode, the yard's year,
  or the one year a base vehicle maps to). A VIN, when the yard has one,
  rides along every lane and wins: a lane's vehicle comes from it first.
- **Order** is in the URL (`lanes=yard,demo-interchange,…`); the yard's
  lane stands first wherever a link names it, and has no grip, move or
  remove. A link from before that put a partner first and named the part
  in its words (`f.part_terminology_id=…`, `f.base_vehicle_id=…`) opens in
  the yard's words, each name the yard's lists hold one entry for
  translated; for one they do not, the yard's lane says, in a dashed note,
  that the link named the part in that partner's words and to enter the
  rest there. Each partner's lane has two move buttons
  (`move=<lane>:left|right`, answered by a redirect to the moved chain),
  named by the order, which reads along a row or down a column: "Move
  demo-aces-shaped before demo-interchange", "… after …"; the first
  partner's moves only later. After a move the moved lane and its button
  are scrolled into view (smoothly, unless reduced motion is asked for),
  since iOS Safari does not scroll to a focused button; on a phone the
  row alone scrolls, to the moved lane, and the live region keeps the
  move's words. With a script, a partner's lane also
  drags by its grip, among the partners. The order names the lanes
  shown; a partner it leaves out has no lane. With none named, the yard's
  lane and three partners show, taken from the default order: the yard,
  then the lanes that share a vocabulary with it, then those on the yard's
  part spine, so the chain never breaks on a spine no list bridges, then
  the rest, each tier by name. Only partners on the yard's part spine
  fill the default chain, so it may hold fewer than three; with none on
  it, the first three show.
- **Remove and add:** each partner's lane has a remove button in its foot
  (`drop=<lane>`; the yard's has none). The last place in the row, "Add a
  partner", counts the partners with no lane and lists each as a button
  (`add=<lane>`, the lane added last). Both answer with a redirect to the
  changed chain, say what changed in the live region, and are each a step
  Back undoes. Adding a lane shown already changes and says nothing.
- **No request certain to fail:** a lane translates a part only from a
  list on its own part spine. When parts reach it on another spine only,
  its slot says "Not reached: <lane> writes it on <spine>; <list> maps
  onto <spine>, and no list bridges them". A lane whose parts are on a
  spine itself says "Not reached" with why when nothing reached it.
- **The yard's fields** are `f.<field>`. Its part code and its
  interchange number always have a field: read through the vocabulary the
  inventory chose for it, with what it reads as, or, with none chosen (a
  stock source whose numbers no loaded list holds), as written, "Read as
  written: no vocabulary is chosen for interchange numbers", and a lane
  no part reached says the yard names its part in no vocabulary. A pick in a choice is
  `pick.<lane>.<vocabulary>`; a long choice's filter is
  `filter.<lane>.<vocabulary>`. A part to open is `row=<n>`.
- **Live:** typing into the yard's lane redraws every lane after it,
  after a 300 ms pause, from `/ui/landing/lanes`; a move, a drag, a link
  and a pick made with the pointer redraw at once. The address bar
  follows.
- **History:** a pick, a move, a drag and a link are each a step of their own
  (`history.pushState`): Back undoes one and Forward makes it again, the
  lanes drawn in place from `/ui/landing/lanes`. Typing replaces the step
  it is in (`history.replaceState`), so Back never walks back keystroke by
  keystroke. A part opened by `row=` is drawn again from its row.

A lane's head is its name (a partner's in the data face, broken only at
its own hyphens, never mid-word), what it is (with "invented" when
invented and real partners mix; cut at its first comma outside brackets,
and a long one clamped to two lines with a 44 px "more" that opens the
rest, whole without a script), its place as
a number, and, for a partner, with a script, the grip; without one the
grip is not drawn, since it would do nothing. Which lane it reads is said
in its head when picked up; "Reads Your yard" is a screen reader's. Its
foot holds a partner's move and remove buttons, and its API call, which lists every
request that gave its values, in order: a 44 px `{ }` mark alone, its
words ("API call for <lane>") hidden text and its title. Below 69 rem the
foot may wrap.

A drag carries the lane within the list's box; the others make room by
the dragged lane's own size (in two columns, each moves into its
neighbour's place), and its leading edge past another lane's middle
passes it. In a row wider than the screen, held near the row's left or
right edge, the row scrolls the same way. Held near the screen's top or
bottom edge, the page scrolls
until the list's end is on screen, and where the lane would land is
worked out again as it scrolls, so a lane taller than a phone's screen
still moves several places. The move buttons stay the way that needs no
drag.

A move, by a move button, a drag or Back, slides each lane from its old
place to its new one (FLIP: the lane is put back with a transform, then
let go over 0.32 s, ease-out); under reduced motion, and on a phone,
whose lanes stand a screen apart, the lanes jump.

### Slots

Each of a reading lane's names is a slot:

- **A value**: the name in the data face, what it reads as on the spine,
  and where it came from ("From interchange number DEMO-12186"). A name
  carried as it was is a pass-through mark, "=", in `--muted`, its words
  ("As it was") hidden for a screen reader, with what more there is to
  say ("the same list, demo-interchange-parts"). On a phone the name and
  what it reads as share a line when they fit, and a mark with nothing
  more to say ends the value's line ("2015 =") rather than take one of
  its own.
- **A gap**: a dashed box, "Not reached", "Not listed" or "Not read", and
  why ("Waits on a pick in demo-aces-shaped").
- **No lane is blank.** A partner whose part or vehicle file no lane
  translates into still has that slot. On a spine ("Part type") or vPIC
  ("Vehicle on vPIC") it holds what the lane's acceptance names the part
  there; a file not loaded here, or nothing named, is a "Not listed" gap
  that says why ("demo-gone-parts is not loaded here, so no lane can
  write the part in it"). A lane picked up from it says where the name
  went ("… writes it on vPIC, which no lane reads from").
- **A choice**: a name that read as several, drawn as a stack of chips with
  its count as a badge, and under it "44 interchange numbers" (a screen
  reader hears "One of 44 interchange numbers: pick one") and, in
  `--muted`, what tells the options apart, from each entry's own mappings:
  what it reads as (its years, make and model, or part type) and each
  qualifier, by its element's name ("Told apart by Displacement (L)"),
  or "Nothing in demo-interchange-parts tells them apart". Each option
  names what sets it apart ("2017 Ford F-150 · Displacement (L) 3.5"). It
  opens to one radio a candidate. A pick is "Picked, not confirmed", a
  dashed `--muted` pill under the name, on every name that rests on it in
  a lane picked up from this one, and on that lane's state ("Judged on a
  pick, not confirmed"); it never changes its own lane's verdict. When
  the lane is not ready, a line under the choice says what a pick can do,
  from one acceptance request of the row with each option in its field, a
  row an option: "A pick is not confirmed." and that the part is ready
  once its own record names the right one, when any option is ready; else
  "No pick makes it ready." and why ("Only the VIN's decode tells the trim
  or engine demo-aces-shaped needs: add the VIN.", the fix every option
  still needs, or that another rule holds each back). An open choice stops
  that name for a lane picked up from it until a pick is made.
- **A filter**, on a choice of more than eight: a labelled search field
  ("Narrow the interchange numbers"), a count ("Showing 6 of 44"), said
  as it changes through the section's one live region, so a count drawn
  into a redrawn form is never said again, and, without a script, a
  Narrow button. It hides the
  options whose value and name do not hold what is typed, case aside;
  the pick made always stays in view.

### Readiness

A partner's lane ends in its state, a pill with a mark, in the one word
a reason's parts, a part's dialog and a vehicle's page use for it:

| State | Mark | Means |
| --- | --- | --- |
| Ready | filled dot, green | the profile accepts the row the lane reads |
| After a fix | ring, amber | a rule drops it; its rules name the fields |
| Can't tell yet | dashed ring, grey | a rule is undecided: a field missing, or (`no-decode`) a vehicle without a VIN that the partner lists only by what a decode says |
| Waiting for a part | dashed ring, grey | the yard's lane holds nothing yet (a stock source's first view): no acceptance runs, so no rule is drawn |

What the lane needs is said once: under the state, each rule that holds
the part back leads with the field it needs, a dashed chip in the state's
colour ("VIN" for `no-decode`), then is in the partner's own words (one
set of words, `ruleWords`; a vehicle's page takes an undecided rule's why
from the same words): the rule's fix sentence and, for an undecided
rule, why it could not be decided. A reason code is the request
popover's alone: the lane's API call lists each one with its path in the
answer. **Sent without** names each field of the row the partner does
not carry with the value it drops ("Sent without: Interchange number
(DEMO-11050), Position (right)"), which a lane picked up from it loses,
so no fitment the yard has is dropped silently.
Each rule is a box on `--sunk` with a full 1 px edge in `--held`, dashed
and in `--unknown` when the lane can't tell yet, and so is an undecided
rule beside a rule that drops the part (a lane picked up whose vehicle
waits on a pick before it); never a bar down one side.

An ACES-shaped partner says **position**, the row field `side` (left or
right; "Position" wherever the page names the field). Its profile's note,
not its fix sentences, says its price rules are its own feed's, not ACES
fitment's: a fix reads the same for every partner that asks it, so the
fixes group by their words.

### How we made this connection

Every partner's lane ends in **How we made this connection**, a
link-styled button (44 px high, in `--accent`) whose words hidden text
finish ("…, from Your yard to demo-aces-shaped"). It opens a popover, the
`.pop` of the API call at up to 64 rem wide, which draws the lane's
connection as a flow read top to bottom, understood without its words:
the lane it reads (the yard's, or the lane before it once picked up), a square,
forks into the strands, which merge into one way on to this lane, a
square. Under the first square, on the line down to the fork, a
`--muted` small line says why there are several ways: "demo-aces-shaped
needs 2 things, one way for each: Part terminology id and Base vehicle
id". One strand has no such line.

In a lane picked up, a strand from the VIN starts at a square of its own,
the yard's lane, level with the fork and beside it: the VIN is the yard's,
carried by every lane, not the lane before's. The fork reaches only the
strands the lane read feeds, which come first; the merge takes them all.
When the lane read is the yard's, or no other strand starts at it, the
VIN's strand forks from it like the rest.

- **A strand a name** (the part in each of its lists, the vehicle), side
  by side, each column at least 9 rem; narrower than they need, the
  strands scroll sideways in a focusable region ("Each name's way"),
  keeping the fork and the merge. A translated
  name is three steps: **Took from <lane read>** (its name, in its
  list), **Read as** (on its spine, or vPIC), **Written as** (in this
  lane's list; "Your pick, one of 44 …, not confirmed" after a pick). A
  VIN's is **Took its VIN from Your yard**, whose VIN rides along every
  lane, **Decoded** (on vPIC, with the data month), **Written as**. A name
  carried as it was is one step, **Carried as it was from <lane
  read>**; a gap one step, its
  words and why; an open choice ends the strand in **Waits on a pick**.
- **Where they meet:** the strands end on one line, and the timeline goes
  on as one: **Checked against <lane>'s rules**, with the lane's state
  (its pill, the one colour in the dialog), what it needs and what it is
  sent without, or **Not checked** and why (a refusal); then **Staff
  review**.
- **Staff review** lists each mapping the strands crossed, "from → to",
  with how it was set, read from its origin alone: `curated` "Set by a
  person", `derived` "Automatic: not reviewed", `seed` "Imported", none
  "Its list does not say"; and its note. Only a mapping set by a person
  counts as reviewed (GLOSSARY "Reviewer"): imported, automatic and
  unsaid ones do not, and the dialog says so under the list. Its heading
  is **Reviewed** when every mapping was set by a person, **Partly
  reviewed: 2 of 3 mappings were set by a person** when some were, **Not
  reviewed** when none was (#500); with no mapping crossed there is
  nothing to review. The seed's lists set origins so the Demo Yard shows each: the
  yard's lists and the ACES-shaped part ids by a person, the interchange
  numbers imported, a partner's vehicles by a rule (a renamed model or an
  engine by a person), and the marketplace's categories none.

A step's mark is a filled ink dot; a gap's a dashed `--muted` ring; the
review's a ring, filled once reviewed; a lane's an ink square. Each step
points at the next with an arrow, a 2 px `--muted` line ending in a 12 px
head. The fork is one line from the lane above across every strand, an
arrow down into each; the merge one line back across them, its head on
the first strand's line, which goes on down into the rules. A strand
stopped by a gap goes on to the merge dashed: nothing flows down it.
None takes a state's colour. Under `forced-colors` the marks and lines
take `CanvasText`.

The dialog is drawn with its lane, so a link, or a move, a drag or Back
of a lane picked up, draws it again from the lane it now reads. With a
script, a dialog open when the lanes are drawn again opens again on the
same lane.

## Fix first

The landing over a scored inventory
([fixpage.go](../../pkg/ui/fixpage.go), landing.html's `fix-page`). Its
figures are Fix first's: a part a partner does not take, after a fix or
can't tell yet, is counted under the one fix that is first for it at that
partner, so a partner's two figures add up to its held back. The page has
one vocabulary of states, each with one mark: **Ready** (a filled dot),
**After a fix** (a ring), **Waits on the partner** (two upright bars),
**Can't tell yet** (a dashed ring).

A part a partner drops reads one of two, by the kinds of all the rules
that drop it there, sided as a reason is ([The reasons](#the-reasons)):

| State | Mark | Means |
| --- | --- | --- |
| After a fix | ring, amber | every rule that drops it is a field of the yard's own records: a change there clears it for that partner |
| Waits on the partner | two upright bars, plum | a rule that drops it wants an entry in a list the partner keeps, whatever else does: the yard's fix alone does not clear it |

So a part whose first fix is the yard's and whose second is the
partner's is counted under **Wait on your records**, the side of its
first fix, and reads Waits on the partner. A search of a stock source
with no score kept, read part way, knows no rule's kind and says After
a fix for every part dropped.

### The partners' table

`#held`, a table at most 62 rem wide, its heading ("Held back, partner
by partner") hidden text. A row a partner that reads the inventory, in
the profiles' order, the rows divided by a 1 px `--line`:

| Column | What it counts |
| --- | --- |
| Partner | its name, in the data face, and under it its kind, `--t-small` in `--muted` |
| Held back | the parts the partner does not take, `--t-h4` and bold, then "of 2,000", its total, in `--muted` |
| Wait on your records | those whose first fix is a field of the yard's own records |
| Wait on the partner | those whose first fix is an entry in a list the partner keeps |

The two last add up to the first. The figures are right-aligned, in
tabular numerals, and none is a link. Under the table one line in
`--muted`, `--t-small`, says the two sides: "Your records: a field to
change in your own system. The partner: an entry in a list the partner
keeps, which nothing in your records clears."

An invented partner says so beside its name, in a pill ("Invented", the
chooser's pill: `--muted` on a `--line-strong` edge, `--t-small`), so a
real partner among invented ones is the one without. An invented
partner's kind is the real-world kind it stands in for, told
by the lists its profile speaks, never by its name (#500): parts by
interchange number, "Stands in for an interchange-numbered network";
vehicles by an id of its own, "an ACES-style catalog"; vehicles by make
and model, "a year/make/model marketplace"; a partner whose lists say
none of these keeps its note's kind, as a real partner's row and every
lane do.

Under 40 rem the table's head is not drawn and each partner is a block:
its name and kind, then a line a figure, left-aligned, each with its
label in words, "652 of 2,000 held back", "Wait on your records: 410",
"Wait on the partner: 242", the labels in `--muted`.

### The reasons

`#reasons`, a `nav` labelled "Reasons". Each reason is a fix (GLOSSARY),
and one link: the fix's words, bold, and under them its parts and, where
its parts carry a price, its dollars ("410 · $71,300"), `--t-small` in
`--muted`. A link is a box on `--surface` with a 1 px `--line` edge, at
least 44 px high, its edge `--accent` under the pointer. The one open
has `aria-current`: an `--accent` edge, a 3 px `--accent` band inside its
leading edge, and `--accent-bg`.

- **In your records** (`--t-h4`), "The most parts first.": the yard's
  reasons, one ordered list by parts, since a reason about the price
  itself holds parts with no dollars to rank by.
- **Not yours to fix** (`--t-h4`): under each partner's name, in the data
  face (`--t-small`, `--muted`), the reasons only that partner can
  clear, by the dollars a fix unlocks, then its parts.

A fix's side is its rule's kind (`/v1`'s `reasons[].rule`): required,
one-of and placeholder rules are fixes in the yard's own records; the
unmapped-vehicle and unmapped-part fixes are the partner's. A fix the
partners share is one, by its rule's kind and field, said in the words
most of them use. It has one figure: the parts held back for it, each
counted once across the partners, and its dollars, the list price of
those same parts, each once. The list, the reason open and the page of
all its parts give that figure; a partner's own count and dollars are
under For.

The parts a partner can't tell yet are in it too, each under the one
fix that would tell (a part once, under its first undecided rule). **A
field left empty is one fix, said plainly**: "Add the VIN." (no VIN, or a
partner that tells its vehicles apart only by a decode), "Give it a part
code.", "Add its interchange number.", else "Add its" and the field. It
is the yard's, whatever rule waits on the field, and one with a required
rule on the same field: the partner's words for an unmapped rule assume
the field is there (map it, check it for a typo), and a blank field has
nothing to map or check. Fix first, the lanes, a vehicle's page and the
search say the same fix for the same part, and a part never gets a
second fix in other words for the field one already asks for.

A reason opens by its link, `/inventory?…&reason=<id>#reason`, which
keeps the inventory's own query. A fix's id names it, not its place: its
field and a hash of its rule's kind, field and partners
(`ff-vin-1a2b3c4d`). With none named, the yard's reason with the most
parts is open; where every reason is a partner's, the first of those. A
link to one that no longer matches answers 404 and says the inventory or
its partners have changed since the link was made.

From 62 rem the reasons are a column 16 to 22 rem wide and the reason
open takes the rest, 3 rem apart, their tops level. Below it they are
one column, the reasons first.

### The reason open

`#reason`, a card on `--surface` (a 1 px `--line` edge, a 14 px radius,
the lanes' shadow):

- Which side it is on, "In your records" or "Not yours to fix",
  `--t-small` in `--muted`; then its heading, the fix's words, `--t-h3`.
- Its facts, a label (`--t-small`, `--muted`, a column 9 rem wide) beside
  each; under 40 rem the label stands above.
  - **Held back**: its parts, each once across the partners, as the list
    counts them, its dollars where they carry a price, and "a partner
    can't tell yet" when all its parts are.
  - **What to change**, on a reason in the yard's records that names a
    field: "The **VIN** field of each part, in your own system." On a
    partner's, **Who clears it**: "The partner. It waits on an entry in a
    list the partner keeps."
  - **Why**, when the fix has one (the decode a partner needs).
  - **For**: each partner by name with its own count, its dollars, and
    "can't tell yet".
- On a partner's reason, that partner's profile note in its own words,
  `--t-small` in `--muted`.
- **Its parts** (`--t-h4`) and their count, the same figure as Held
  back. Then the first 8, divided by 1 px `--line` rules, each:
  - its name and vehicle, a link-styled button (`--accent`, underlined,
    at least 44 px high) that opens the part's dialog;
  - its stock number, "interchange number" and the part's own when it
    has one, which tells apart two parts of one type from one vehicle,
    and its VIN, or "no VIN", `--t-small` in `--muted`; the line wraps;
  - every partner's state, a pill and the partner's name, in a row that
    wraps: Ready, After a fix, Waits on the partner or Can't tell yet.
- **All N parts**, a 44 px link to the page of them.

### A part's dialog

A popover (`role="dialog"`, opened by `popovertarget`, at most 36 rem
wide, the screen less 1.5 rem on a phone), titled by the part's name and
vehicle, its Close taking the focus (`autofocus`):

- **What to change**, first, on a reason that names a field: the field
  and what the part holds in it now ("Grade: it holds `X` now"), or "it
  is empty now". It is the one box in the dialog, on `--held-bg`, its
  label in `--held`.
- **Stock number**, **VIN** (or "none"), then each other field the part
  holds, in the page's order, the values in the data face; a field it
  does not hold is not listed.
- **Partner by partner**: each partner's state, as its row says it, its
  name, and where it is not ready its first fix under them, `--t-small`
  in `--muted`.

It holds no link: a part's lanes are reached from the search.

### The page of one fix's parts

`/inventory?…&fix=<id>` ([fixlist.html](../../pkg/ui/fixlist.html)): a
back link, Fix first, to the landing with that reason open; the fix as
the heading (`--t-h2`); "Every part of the Demo Yard held back for this
reason, each listed once."; each partner's count and dollars; then
**Its parts** and their count, Fix first's figure for the reason, drawn
as the reason open draws them, each with its dialog, 100 at a time,
Previous and Next under them.

### Nothing held back

The partners' table stands, every figure 0, and in place of the reasons
one line, `--t-h4`: "Nothing is held back: every partner takes every
part."

### One name a part

Every list of parts names a part the same way: a reason's parts, a
part's dialog, a fix's page, a vehicle's page and the search. Its type
first: the Demo Yard's own word for it, else its part code's part type
through the yard's part vocabulary, as the yard's lane names it, else
the part code or interchange number. A code is named by a type only when
it maps to one: a code filed under every brake rotor names neither
rotor, and with no part vocabulary chosen no code is named through
another list. Then its vehicle, where the list is of more than one
vehicle's parts, then its stock number. A yard that numbers its stock by
vehicle gives all of a vehicle's parts one stock number: a first user's
vehicle listed 98 parts as that one number, the type nowhere.

A part's vehicle is the one it was scored as: its VIN's decode, as the
score read it; else its own (its vehicle field, else a stock row's
catalog vehicle, and year); else its VIN; "no vehicle named" is for a
part with neither. The search's Parts and Vehicles, a reason's parts and
a fix's page name it the same way, from the score, never decoding again.

### What links where

| From | To |
| --- | --- |
| a partner's row | nothing |
| a reason | the landing with it open (`?reason=<id>#reason`) |
| a part | its dialog, on the same page |
| All N parts | the page of the fix's parts (`?fix=<id>`) |
| that page's back link | the landing with the reason open |

Fix first links to no lane and no vehicle.

## Vehicles

The landing lists no vehicles. A vehicle's page and the page of one
partner's parts of it remain, on the Demo Yard and on a stock source
once it is scored. The search's Vehicles open the first
([The search palette](#the-search-palette)); the second is reached by
its address and from the same list for another partner. Each has a back
link, Fix first, to the landing of the same inventory. A visitor's file draws
no vehicles: a vehicle's page or list asked with `file=` answers 404,
never the Demo Yard's. A link to the search the vehicles once had
(`q=`) moves to the header's Search for good (`301`, `?find=`).

A vehicle's page (`/inventory?vehicle=<VIN>`, or `no-vin`) holds its parts in every
partner's language: a table, a row a part and a column a partner. A part
ready for every partner is one cell, a filled dot a partner and "Ready
for all 3" (the partners named in hidden text), a `details` that opens
to each partner's name for the part, each a button to its request. Any other cell is its
state's mark, alone, a button that opens its request (its state in
hidden text), with the part's names there when ready, each after the
label its lane gives it ("Part type Wheel", "Part terminology id
DEMO-PT-0103", "Vehicle on vPIC Nissan Altima"), never a field's own
key ("spine Wheel"); or "Fix 2", a link
to that fix in the numbered list below (the fix's sentence in hidden
text); the fixes and what a partner can't tell are numbered as one list.
A column's header is the partner's name alone (what it calls the
vehicle is the partners' list above), and a part's yard facts are one
run of words. Under 48 rem each part is a card: the header is gone for
the eye and a screen reader alike, and each cell starts with its
partner's name. Each part's name links to its row in
the lanes (`/inventory?demo=demo-yard&row=<n>#part`), or, on a stock source, to
its fields (`f.`), at least 44 px high. Past 100 parts the table draws
100 at a time, Previous and Next under it (`page=`, to `#parts`). Then
the fixes that would make more of it ready, what a partner can't tell
yet, and the page's request in full: the whole vehicle's, on every page.
A stock source's vehicle (`/inventory?source=<name>&vehicle=<VIN>`) has the same
page, read from the score kept, never the source: its rows sent as the
score read them, its parts opening in the lanes by their fields, its
request at `/ui/stock/request`. With no score kept it answers 404 and
says to score the source first; a VIN the score lacks answers 404 naming
the source's score, never the Demo Yard.

The page of one partner's parts of a vehicle
(`/inventory?…&vehicle=<VIN>&partner=<name>`) is the vehicle, the
partner's figure, a link to the same list for each other partner, and
the parts by name, each with its state and its fix or why, 100 at a
time, as a fix's parts page pages them. A stock source's list is its
kept score's: no source is read.

The page of the parts with no VIN (`?vehicle=no-vin`) is no one vehicle:
each part names its own under its name (its row's year, make and model,
or "no vehicle named"), a partner's header says it "names each part's
own vehicle", and a ready cell gives the partner's name for the part's
vehicle before its name for the part. A search's "N parts found with no
VIN" opens that page narrowed to those parts (`&find=`, the same words):
its figures, fixes and request are theirs alone, with a link to all of
them; one part found opens in the lanes instead.

### An inventory of vehicles

An inventory's rows are parts, or whole vehicles on a lot, and the page
decides which once per inventory, from what it already has. A stock
source's header says it first: a `shelf` source holds parts; a `yard`
source holds vehicles unless the `fields` its header declares name a
part (`part_code`, `interchange`, `oe_number`, `grade` or `side`). A
yard source that declares no fields is read by its first 50 rows'
fields, once, and the page keeps that answer while nitrovin runs,
scored or not: a part field only past those rows does not turn the
page from vehicles to parts once Score it reads them. A visitor's file
holds vehicles when its column map maps no column to a part field.
Rows that mix the two count as parts.

In an inventory of vehicles every count the page gives says
"vehicles", through one noun (`rowNoun`): the head's line ("11,745
vehicles of …"), the reasons ("The most vehicles first."), the reason
open and a fix's page ("106 vehicles", "Its vehicles", "every partner
takes every vehicle"), a search (its results are "Vehicles", each named
by its vehicle and stock number, and no second list of the same
vehicles by VIN), and the lanes' heading ("One vehicle, in each
partner's words"). A row in a list is its vehicle, then its stock
number, never "A part with no name".

A vehicle's page says "This vehicle, in each partner's language" and
counts its rows as vehicles. A page of one vehicle counts none (#521):
no "0 of 1 ready for every partner", no "1 vehicle in stock" (it reads
"In stock"); each partner says its state in the same one word, Ready,
After a fix or Can't tell yet, its dot beside it and its fix under it.
The states are the score's own verdicts, kept with it.

### A stock source's rows, read once

Every figure the page draws of a stock source's row is the verdict its
score kept, never scored again: Fix first's figures, a vehicle's page,
a vehicle's parts list, and a lane on a stock row, when the yard's
fields are the row's own as its link sends them (typed or changed, the
lane scores what it holds). The score keeps each row's verdict for each
partner, each distinct verdict once. So a row's vehicle's page, its lane
and `/v1/acceptance` over the source say the same verdict and the same
first fix, whatever the row carries (`TestStockRowsAgree`, over every
row of a lot of vehicles, a yard that declares a part field, the seed's
yard, a shelf that reads its vehicles by catalog, and a yard that names
its vehicles itself).

A `{ }` request stays the reproducible call: the rows sent again, with
the source's `holds` and `unpriced`
([docs/api](../api/README.md#acceptance-acceptance)), so a yard's rows
are judged by the rules about the vehicle alone and carry no price, as
the score judged them. A source that names a vehicle itself, by its
own decoded columns or by a catalog vehicle where no VIN decodes, says
so beside the request ("This source names its vehicles itself; a
request sent again decodes the VIN."), since no row field carries it.
One vehicle is "1 vehicle", never "1 vehicles".

## The search palette

**Search** in the header is a link to the results page (`/inventory?find=` on the
inventory shown) that `search.js` makes a button (`aria-haspopup`
`dialog`, its shortcut shown beside it, "Ctrl K" or "⌘K", from 30 rem).
It, Ctrl or Cmd K anywhere, and `/` when the focus is in no field open
the palette: a modal `dialog` near the top, at most 42 rem wide and
80 % of the window high (the whole width less 1 rem under 30 rem), titled
"Search the Demo Yard" (the inventory shown), `--t-small` in `--muted`,
.4 rem above the box, clear of the box's focus ring. It holds one box, a
`combobox` whose `aria-activedescendant` is the highlighted result, a
line of what it takes, Close (44 px), then the results, which scroll, and
the keys (↑ ↓ move, Enter open, Esc close; hidden on a coarse pointer).

Each keystroke, debounced 160 ms, asks `/ui/landing/search` for the
results; a newer question drops an older answer. They are:

- **Read as**, a chip per token and what it was read as (Year, Vehicle,
  Number, Part, Fix, Ask, Partner; a typo with what it read, "Toyota
  (for “Toyta”)"), and the words not read in a dashed chip: they narrow
  nothing.
- One `listbox`, its `option`s links in typed groups, each option at
  least 44 px: **Ask** (What should I fix first?, which opens the
  landing at its reasons, `#reasons`, scrolled to and focused; on a
  stock source with no score kept it offers Score it instead; How do I
  call the API?, "The API's documentation: every request on /v1 and
  MCP", which opens the documentation the header's API links to),
  **Fixes** (Fix first's own, each opening the landing with that reason
  open, `?reason=<id>#reason`, scrolled to and focused), **Parts** (a
  part's name, vehicle, stock number and
  VIN, then each partner's state, as a reason's parts say it, and its
  fix where it is not ready,
  opening the part in the lanes), **Vehicles** (opening the vehicle's
  page; on a stock source or a file, its first part in the lanes), the
  parts found with **No VIN** (exactly those: one in the lanes, more on
  the page of the parts with no VIN, narrowed to them), and, for an
  empty box, **Try** (examples,
  which fill the box). A query that names a vehicle or a whole VIN and
  no part lists Vehicles before Parts.
- A count, said once as each answer lands, in a polite live region
  ("2 parts, 1 vehicle").

Up and Down move the highlight, wrapping; Home and End go to the first
and the last; Enter opens it, or, with none highlighted, the results
page. Escape, Close or a press on the backdrop closes the palette, and
the focus goes back to what had it, Search when nothing did. A result on
this page (the reasons, or the reason already open) closes the palette
and focuses it; any other is a load.

What it reads (search.go has the full list): a model year (four digits,
'17, or a range, "2015-2017"); a make and model in any order or spelling,
through the loaded vehicle vocabularies of make and model, vPIC's names
of the models they map to, and each part's own row, VIN decode and
partners' lists ("2017 F-150", "F150 2017", "ford f150"); a short list
of nicknames (chevy, vw), and a vPIC model named as a make that became
its own brand as that make's models too ("dodge ram" is every Ram); a
stock, interchange or OE number, a part code or a VIN, whole or in part:
from 5 characters with a digit (a number's own run of digits ranking
above one inside another), or 4 digits that are no model year and are a
number's own run of digits ("1601" is DEMO-1601's; "chevy 2500" reads
2500 as a word not read, since only VINs and longer runs hold it);
a developer's word (api, curl, request.json) as the Ask for the API; a part word,
its start, or a short list of synonyms (headlight is a headlamp); a
word of 4 letters or more within 1 edit (2 from 6) of a name or part
word. Results rank by how they matched (a whole number over a part of
one, a word over its start, either over a typo), then those ready for
the fewest partners first, so the part a partner can't take yet leads.

Without a script the results page is the same results, each kind a
section under its heading, and a GET form (`find`, the inventory's own
keys hidden); its title is the query, and search engines keep none of it.

## Colour

Custom properties on `:root`, light then dark (`prefers-color-scheme`).
Colour says readiness and nothing else.

| Token | Light | Dark | Use |
| --- | --- | --- | --- |
| `--bg` | `#f6f5f1` | `#111318` | the ground |
| `--surface` | `#ffffff` | `#1a1d23` | lanes, a reason, the reason open, fields |
| `--sunk` | `#efede7` | `#15171c` | the source lane, gaps, fixes, code |
| `--ink` | `#17191c` | `#eceef1` | text |
| `--muted` | `#575c63` | `#a6acb5` | secondary text |
| `--line`, `--line-strong` | `#dcd9d0`, `#c4c0b4` | `#2b2f37`, `#3b404a` | dividers, chip edges |
| `--field-line` | `#83888f` | `#6b717c` | a text field's edge |
| `--accent`, `--accent-bg` | `#2b45c9`, `#e8ecfd` | `#9fb0ff`, `#1f2647` | links, focus, a choice to make |
| `--ready`, `--ready-bg` | `#14794a`, `#e3f3ea` | `#5ad09a`, `#143326` | ready |
| `--held`, `--held-bg` | `#a84b06`, `#fbeedf` | `#f4ad62`, `#3a2614` | after a fix |
| `--theirs`, `--theirs-bg` | `#7a3a9a`, `#f4e8f8` | `#d3a8ec`, `#33203f` | waits on the partner |
| `--unknown`, `--unknown-bg` | `#5f646c`, `#ececec` | `#a9aeb6`, `#262a31` | can't tell yet |

## Contrast pairs

Measured from the tokens (WCAG 2.x relative luminance):

| Pair | Light | Dark |
| --- | --- | --- |
| ink on bg | 16.2 | 16.0 |
| ink on surface | 17.6 | 14.5 |
| muted on bg | 6.2 | 8.1 |
| muted on sunk | 5.8 | 7.9 |
| muted on surface (a reason's count, a fact's label, a select's arrow) | 6.7 | 7.4 |
| accent on bg (a part on a fix's page, How its codes are read) | 6.9 | 9.0 |
| accent on surface | 7.5 | 8.1 |
| accent on accent-bg | 6.4 | 7.1 |
| ink on accent-bg (the reason open, in the list) | 15.0 | 12.7 |
| muted on accent-bg (its count) | 5.7 | 6.4 |
| ink on held-bg (a part's What to change) | 15.4 | 12.3 |
| accent-ink on accent (a button) | 7.5 | 8.8 |
| ready on ready-bg | 4.7 | 7.1 |
| held on held-bg (After a fix, What to change's label) | 5.0 | 7.5 |
| held on sunk | 4.9 | 9.4 |
| theirs on theirs-bg (Waits on the partner) | 6.1 | 7.5 |
| unknown on unknown-bg | 5.0 | 6.5 |
| field-line on surface | 3.6 | 3.4 |
| field-line on sunk | 3.1 | 3.7 |

Focus is a 3 px `--accent` outline, offset 2 px: 6.9:1 on the ground in
light, 9.0:1 in dark.

## Type scale

Six steps, each at least 1.25 times the one below at every width. Every
font size the stylesheet sets is one of them, Fix first's block
included.

| Token | Size | Use |
| --- | --- | --- |
| `--t-small` | 0.8 rem, 12.8 px | labels, hints, from-lines, chips' names, a table's head, a reason's count, a partner's kind, buttons |
| `--t-body` | 1 rem, 16 px | prose, values, fields, a reason's fix, a part's name |
| `--t-h4` | 1.25 rem, 20 px | lane names, the lede, a partner's held back, the reasons' two heads, Its parts, Nothing is held back, Can't read this inventory |
| `--t-h3` | 1.5625 rem, 25 px | the reason open's fix, Not scored yet, the decoder's box label |
| `--t-h2` | 31.25–40 px, with the width | section heads, a fix's page heading, a vehicle page's ready figure |
| `--t-h1` | 41.6–62.4 px, with the width | the page's heading |

`--t-h2` is `clamp(1.953125rem, 1.6rem + 1.4vw, 2.5rem)` and `--t-h1`
`clamp(2.6rem, 1.6rem + 3.6vw, 3.9rem)`: at the narrowest the ratio is
1.33, at 1280 px 1.55. Names and codes are in the data face
(`ui-monospace` and its fallbacks), prose in `system-ui`.

## Your own files

The section (`#files`) is the landing's own; nothing opens over the page.
Before the worker runs it holds one button, Load your own files, and what
pressing it costs. Once the worker runs, `files.js` puts its panel in the
section: the files the browser holds, each with its size, when it was
stored, its drift and one Remove (a 44 px button); the CSV and JSON Lines
inputs, each a 44 px target with its limits or accepted types said; and
EPA's vocabulary as a one-click load when the server offers it. A file
dropped anywhere on the section loads like one picked. What happened is
said in a polite live region (`#own-told`), and the worker's state,
paused, outdated or an update waiting, in another (`#own-state`; ready
says nothing). A remove that would leave a file unlinked is refused on a
page of its own, each file that links to it a line, "listing → parts"
("links to" for a screen reader), with Remove parts and listing.

That a file stays in the browser is said once, in the section's opening
sentence; every file the browser keeps then wears the kept mark, a laptop
with a lock in `--muted` (`role="img"`, "Kept in this browser, never
uploaded"): each row of the lists, the column map's heading, and its chip
in the head (there `aria-hidden`, its words hidden text).

A visitor's inventory file opens the landing on it, its column map first
(`#columns`): its size and the rows read, then the columns in a
`details`, open until the map is kept, how they were guessed said once in
its summary ("guessed from their headers"): each column's header, its
first values and a select of what it holds, with how that was guessed
only where it differs; the fields no column holds; the part and vehicle
vocabularies its codes are read through; and Score with these columns, a
POST form. The map is kept for that header; the file's one Remove is its
row in Your inventories.

## Focus order

The landing reads, draws and takes the Tab key in one order at every
width:

1. Skip to the page, the name, Search, the header's tools.
2. The other inventories and Your own CSV, where they are drawn.
3. On a scored stock source, Score it again, then How its codes are read
   and its selects; on one not scored, the selects and Score it. On a
   visitor's file, the column map.
4. The reasons: the yard's, the most parts first, then each partner's.
   The partners' table holds no stop.
5. The reason open: each of its parts, whose dialog opens on its Close
   and holds no other stop (Escape or Close gives the focus back to the
   part), then All N parts.
6. Your own files: Load your own files, then once the worker runs the
   inputs, EPA's vocabulary, each file's Refresh and Remove.
7. The release's link.

The page of one part: Skip to the page, the header, the back link, then
lane by lane, left to right (top to bottom when stacked): the yard's
fields and API call, then in each partner's lane its link (from the
third), its choices (the summary, then the filter, the options and Go on
with this pick), How we made this connection, then its two move buttons,
remove and API call; then Another part and the other part links.

The grip is for the pointer and hidden from assistive technology; the move
buttons are the keyboard's way, and the dragging movement's alternative
(WCAG 2.5.7). After a move the focus stays on the moved lane's button,
after a link on that link. In
a choice the arrow keys move the pick without redrawing; Go on with this
pick, or Enter, sends it, and the focus returns to the choice. In a
filter, Down and Enter (a phone's Search key) go to the first option
shown, which also puts a phone's keyboard away, and Escape clears it. A pick
made closes its choice. The source's fields fit their keyboards: a VIN or
a code in capitals, with no correction or spelling; the year numeric. Every
move and every change of a lane's readiness is said in a polite live
region.

For a screen reader (#487, from a VoiceOver walk in the iOS Simulator):

- **A lane's popover opens on its Close** (`autofocus`, and landing.js
  where the browser left the focus outside), and How we made this
  connection stands right after its button, so the next stop is the
  dialog, not the page under it.
- **A choice opened by its summary** takes the focus to its pick, else
  its first option shown; a choice the page draws open keeps the focus.
- **A choice's summary is one stop**: its visible count, the chips and
  what tells them apart are hidden, and one hidden sentence says it all,
  the pick included ("Interchange number: DEMO-10199, Brake Rotor, Front,
  your pick, not confirmed, one of 24 interchange numbers"). An option is
  one stop too: its radio is named by its value and name, its visible
  words hidden.
- **A link to the lanes** (`#part`), loaded or followed within the page,
  takes the focus to the section's heading (`tabindex="-1"`, no ring),
  so a screen reader starts there, not at the page's top.
- **The partners' table, the reasons and the reason open** (`#held`,
  `#reasons`, `#reason`; each `tabindex="-1"`), loaded or followed, are
  scrolled to and take the focus (search.js), so a reason chosen is read
  from its heading. Without a script the browser scrolls to the fragment
  alone.
- **The palette's focus stays in its box**: the results are one
  `listbox` the box points into (`aria-activedescendant`), its options
  out of the Tab order; the dialog is modal, so Tab goes from the box to
  Close and back.

## Without JavaScript

- Fix first is whole: choosing a reason is a link (`?reason=<id>#reason`),
  the page that answers drawn with it open; a part's dialog is a popover
  its button opens (`popovertarget`); All N parts and its pages are
  links.
- The lanes are one GET form to `/inventory#part`. Translate sends the yard's
  fields; the two move buttons send `move=`, which redirects to the
  moved chain; a lane's link sends `link=`, which redirects with the lane
  picked up or put back; Go on with this pick sends a pick; Narrow sends
  a filter, and the server draws the choice open with the options it
  leaves out hidden.
- Details and popovers open natively; every link is a full page.
- Search is a link to the results page, a GET form.
- Score it and Score it again are GET forms to `/inventory#held`; a
  score's time is the server's, in UTC.
- Only a visitor's own file needs a script: the browser holds it. Your
  own files says so in a `noscript` note and offers no input.

## Motion

A lane moving (a drag, or sliding to its new place after a move or Back),
a chip lifting and the column map's chevron turning each take at most 0.35 s,
ease-out; Score it again's ↻ turns, once a second, only while it reads;
the ring on a field an old link came for fades in and out over 2.4 s.
Under `prefers-reduced-motion` none of them animate. Under
`forced-colors` the marks and dots take `CanvasText`.

## The story page

`/ui/story` (ADR 0033), served only where a deployer's story file names
one. One reader: someone at the network the deployer is a member of. Each
section answers that reader's next question, and its heading is the
answer, so the headings alone carry the argument.

| The reader asks | The section | Its exhibit |
| --- | --- | --- |
| Is this a rival? | the opening, `--t-h1` | three lines: it is not a feed; the member already lists through the network (`lists_through_network`); it has something to ask |
| What does it do? | One part | two cards and an arrow: a part and a VIN to change, then one partner's ids for them and whether they translate |
| Is the data any good? | The count | the card's bar and its three figures; "not scored yet" over a stock source with no kept score |
| Why are the ids invented? | The gap (`no_licence`) | a filled tile beside a dashed, empty one |
| What do they want? | The ask, on the surface colour | First and Otherwise in the deployer's words, one line on the licence and the host, and one button |

- **Five sections, one exhibit each, and nothing else.** A thing that
  answers none of the reader's five questions is not on this page: it was
  written after the landing grew to answer every reader at once.
- **It shows one partner.** No chips, no other lanes, no fixes, no
  vehicles, no search: those are the landing, one link away ("Open the
  whole inventory", in the header).
- **The one part is a live translation** (ADR 0033's amendment;
  [story.html](../../pkg/ui/story.html),
  [storypage.go](../../pkg/ui/storypage.go),
  [story.js](../../pkg/ui/static/story.js)). The member's card, "As the
  member writes it", is a GET form of two fields and nothing else typed:
  - **Part**, a `select` of the story file's `parts`, each by the name
    the member's part vocabulary reads it as ("Alternator"). Directly
    under it, labelled "Part code", is the chosen part's code in the data
    face, as the partner's card shows an id above its name: the codes
    mean something to this reader. It follows the select, live and after
    the form is sent. A story with no `parts` shows its part code the
    same way, with what it reads as, and only the VIN is a field.
  - **VIN**, one box, in the data face, with **Translate** beside it. The
    story file's `vins`, three at most, are links under it that set the
    VIN and keep the part; none given, none shown. They are bare codes,
    with no visible label: what each decodes to is the reader's to find.
  - Under them, not a field: what the VIN **decodes to**, year, make and
    model. A mistyped or a partial VIN decodes, as on the decoder, and the
    card says the one thing that matters most of it, in one line and
    never a list: the decoder page is where every error code is. Only a
    VIN too long to be one is refused (the page `400`, the sentence in
    the card). An empty box says "No VIN yet."

    | The VIN | The line |
    | --- | --- |
    | partial, its year not among the characters | "A partial VIN: 8 of 17 characters, so the year is not known." |
    | partial, of no maker vPIC lists | "A partial VIN: 2 of 17 characters, and vPIC lists no manufacturer for ZZ." |
    | partial otherwise | "A partial VIN: 10 of 17 characters." |
    | whole, a character out of place | the decoder's sentence: "It holds a character that cannot be where it is: position 17 is O." |
    | whole, of no maker vPIC lists; then a year code that is none; then a check digit that does not hold | the decoder's sentence for the first of these that applies |
    | whole and clean | none |

  - Under that, on an instance that loaded a catalog, one line more
    (ADR 0033's second amendment): the **interchange numbers** the
    catalog lists for the part on that vehicle, in the data face, and how
    many parts the instance's shelf holds under them. It is the
    instance's own `fit`, the answer `/v1/fit` gives, for the part types
    the member's part vocabulary maps the part code to and the VIN as
    typed, asked once for each pair drawn and kept nowhere. Its label is
    the landing's word for the column, "Interchange number", plural for
    several. Three numbers are written out and the rest counted. A
    number never breaks across lines.

    | The fit says | The line |
    | --- | --- |
    | fitments, and the story's inventory is a shelf whose sources all answered | "Interchange number `DEMO-6011` · 7 in stock" |
    | more than three numbers | "Interchange numbers `DEMO-6031`, `DEMO-6032`, `DEMO-6033` and 2 more · 3 in stock" |
    | fitments, nothing on the shelf under them | "Interchange number `DEMO-6021` · none in stock" |
    | fitments, and no shelf asked (the Demo Yard, a yard source) or a source that did not answer | the numbers alone |
    | the catalog has the vehicle and lists no number for the part (`no-fitment`) | "Interchange number", then, as a note: "The catalog lists none for this part on this vehicle." |
    | no catalog loaded (`no-catalog`: the seed), a vehicle the catalog does not have (`no-vehicle`), a VIN or a part code that names nothing (`unknown`), no VIN, a VIN refused, a part code mapped to no part type | no line, and nothing in its place |

    The count is the shelf rows the fit totals under every number, the
    ones past the third included, across every shelf source the instance
    loads. A source that does not answer costs the line its count, never
    the page. The line shows no price, stock number, grade, location or
    any other field of a row, and no catalog's name. It is the catalog's
    numbers for the part chosen, never the inventory row's own
    interchange number, which is still on neither card.

  The section's sentence says what the card offers: "Pick a part and type
  a VIN on the left. On the right is the same part in a partner's terms.
  Nobody retyped it.", then, over an invented inventory, that the parts
  are from it. With no `parts`: "On the left is one part from" the
  inventory, "Type a VIN for it.", and the rest.

  It opens on what the page showed before it was a form: the story
  inventory's first row, or the fields its `inventory` names. When that
  names no part code (a row with an interchange number alone, a stock
  source with no part named), a story that lists `parts` still shows the
  pair, on the first of them, with the row's VIN or none; a story that
  lists none has nothing honest to show, and the section is left out, as
  a VIN alone is no part.
  `/ui/story?part=<code>&vin=<vin>` is the pair for another; a `part`
  the story does not offer is the error page (`400`). Only the part code
  and the VIN reach the lanes: the row's interchange number, OE number,
  year, make, model, grade, price and location are on neither card, so
  nothing there can contradict the part chosen.
- **The partner's card says whether it translates, and nothing of
  readiness.** It shows no grade and no price, so it gives no verdict on
  a partner's rules. Its state is one of three, drawn from the lane's
  slots (Slots), in the lanes' state colours:

  | State | When | The sentence under it |
  | --- | --- | --- |
  | **Translates** (`ok`) | every slot holds one id | none |
  | **Can't tell yet** (`maybe`) | a slot holds several ids the VIN does not settle, or the VIN names no vehicle yet, or there is none | "The partner's list has 5 base vehicle ids this vehicle could be, and the VIN does not settle which." |
  | **Not in the partner's list** (`wait`) | a slot nothing reached | "The partner's list has no base vehicle id for the 2024 Ram 1500." |

  A slot with several ids says "One of 5 base vehicle ids" and offers no
  pick; a slot nothing reached says the lane's own word ("Not listed").
  One reason, the first gap's, else the first open choice's. There is no
  Pick one, no popover and no "How we made this connection" on this
  page.
- **Live.** With `story.js`, the page's one script, choosing a part
  redraws the partner's card at once, and typing in the VIN box redraws
  it once the typing pauses, 300 ms as the lanes' fields do: a partial
  VIN decodes, so every pause asks. An example VIN fills the box, which
  takes the focus. The answer is `/ui/story/pair`, the pair alone, which
  builds two lanes and no card, vehicle or count; the script swaps in the
  example links, what the VIN decodes to with the interchange numbers
  under it, the arrow and the partner's
  card, with the part's code, never the two fields, so the box keeps the
  focus and every character. The address follows by
  `history.replaceState`, so a reload or a link gives the same pair and
  Back leaves the page. The state and its sentence, and nothing else of
  the card, are said in one live region (`aria-live="polite"`,
  `aria-atomic="true"`), which is on the page, empty, from the start and
  is never among what is swapped: a live region replaced says nothing.
  It is written only when the state or its sentence changes, so a pause
  that changes neither is silent. The interchange numbers and the count
  are never said there; they are part of what describes the VIN box
  (`aria-describedby`), with what the VIN decodes to.
  Translate is hidden once the script runs (`.js`): Enter still sends the
  form, to the script.
- **Type:** `--t-h1` for the heading, `--t-h2` for each section's,
  `--t-h4` for a section's sentence and the partner's ids, `--t-body` for
  lists, the two fields, what the VIN decodes to, the interchange numbers
  and a state's sentence,
  `--t-small` for labels, notes and the example VINs.
- **Width:** 62 rem. The panels sit side by side from 44 rem and stack
  below it, the arrow turning down.
- **The button** is the only filled control: `mailto:` the contact,
  `--accent-ink` on `--accent`, at least 48 px high, its text wrapping
  inside it at 320 px. With no contact it is a sentence, not a button.
- **Controls:** the select, the VIN box, Translate and each example VIN
  are 44 px high.
- **Focus order:** the skip link, the brand, "Open the whole inventory",
  Part, VIN, Translate (without JavaScript), the example VINs, the
  button. The partner's card holds nothing to focus.
- **Without JavaScript** the page is whole: the two fields are a GET
  form, Translate sends it, and the page that answers opens at the
  part's section (`#st-part-h`) with the same pair the script would have
  drawn.
- **Removed from the member's card** when it became a form: the
  interchange number, the OE number, the year, make and model as the
  inventory writes them, the part code's "Reads as" note where there is
  a select (the part's name is its option) and the VIN's "Decodes to" as
  a note under a value. **From the partner's card:** the lane's readiness
  (Ready, After a fix, Can't tell yet as a verdict on the partner's
  rules) and "needs the VIN to tell which". **From the page:** the pair
  itself, for a story with no `parts` whose inventory names no part
  code.
- **Colour** is the landing's: the state's pairs are its states'
  (Contrast pairs).

## The decoder

`/` (ADR 0034, [decoder.html](../../pkg/ui/decoder.html),
[decoder.go](../../pkg/ui/decoder.go)). One reader: someone with a VIN
who needs the vehicle in another system's terms, whom nobody sent, and
who leaves in ten seconds if the box does not answer. Each thing on the
page answers one of that reader's five questions, in order.

| The reader asks | What answers it |
| --- | --- |
| What is this? | the box, "Decode a VIN", and the vehicle's name under it, `--t-h2` |
| Is it right? | year, make, model and engine as vPIC reports them, a row each, and one line naming vPIC and the data month |
| What does "translation" mean? | a table beside the decode: a row a vocabulary, its words for the vehicle with each field named, and where its words come from |
| Can I use it myself? | the one request behind the page, `curl` to `/v1/translate`, and a sentence: free, offline, one binary, which month |
| What about parts, or a whole inventory? | one link to the landing |

- **Five beats and nothing else.** No header navigation, no search, no
  chips, no popover, no foot. A thing that answers none of the five
  questions is not on this page: the landing grew by answering every
  reader at once.
- **One form, no script.** The box is a GET form (`vin`), the page the
  server's answer for the URL. Its layout links the stylesheet alone:
  `landing.js`, `files.js` and `search.js` are not loaded.
- **The first screen.** At 1280 by 900 the box, the decode and the whole
  table are above the fold: the decode is a column 21 rem wide, the table
  the rest. Under 60 rem the table goes below the decode; under 44 rem a
  row is a block, its head hidden but read out.
- **Empty**, the page is the box, a clause of what it answers, two
  example VINs as links, and the request for the first of them.
- **A mistyped or a partial VIN decodes.** The page is `200`, the vehicle
  as far as the VIN names it, and each error code in a sentence with its
  number ("Its check digit, position 9, is 6 where the other sixteen
  characters call for 5", "Error code 1"), in a sunk box. It is never
  drawn as a failure, and takes no state's colour: colour says readiness,
  and this page has none to say. Only a VIN too long to be one is refused
  (`400`), in the same box, with the form.
- **Where a vocabulary's words come from** is one of four phrases:
  "Public data, NHTSA's vPIC"; "Public data, EPA's fuel economy data",
  for EPA's vocabulary as the binary carries it; "Invented for the demo",
  for a file of the seed built in; "This server's own file", for any
  other. vPIC's row is first. A vocabulary that lacks the vehicle says
  "Not in this vocabulary"; one with more than three entries shows three
  and counts the rest.
- **A server-only vocabulary is not on the page**, in the table or the
  request (ADR 0032).
- **Type:** `--t-h3` for the box's label, which is the page's `h1`;
  `--t-h4` for the VIN in the box and the two section heads; `--t-h2` for
  the vehicle; `--t-body` for values; `--t-small` for field names, hints,
  the request and where words come from. Names, values and the VIN are in
  the data face.
- **Controls:** the box and its button are 56 px high; the example links
  and the last link 44 px.
- **Focus order:** the skip link, the name, the box (focused on the empty
  page), Decode, the example links or a suggested VIN's link, the API's
  link, the landing's link.

## The foot

Every page ends in the same foot (#543), a top border over one row that
wraps: the pages a visitor can go to, then the release line. The pages
are a `nav` labelled "Pages", three in a row: the VIN decoder (`/`), the
inventory's page (`/inventory`) and the API's documentation, each a 44 px
link in the accent. The page the visitor is on is words in `--ink`, bold,
with `aria-current="page"`, and no link: the decoder on `/`, the
inventory's page, Fix first, on `/inventory`; a page reached from one
of them (a search, a vehicle, the page of one part, an error) marks
neither. The release line is the
version, linked to its release when it is one, and the data month, in the
data face and `--muted`. A deployer's story page is linked from no foot,
and its own foot is the release line alone (ADR 0033).
