# The pages as built

`GET /` is the **decoder** (ADR 0034; [The decoder](#the-decoder), at the
end). `GET /inventory` is the **landing** (ADR 0031), which was `/` before
it and which the rest of this file describes: one part of an
inventory in each partner's words, every partner's **lane** reading the
yard's, then each partner's **ready count**, then a card per vehicle with
a dot per part, then **Your own files**; the header's **Search** finds a
part, a vehicle or a fix in it.
This file describes it as built. The code is the source:
[landing.html](../../pkg/ui/landing.html),
[landing.css](../../pkg/ui/static/landing.css),
[landing.js](../../pkg/ui/static/landing.js),
[files.js](../../pkg/ui/static/files.js),
[search.html](../../pkg/ui/search.html), [search.js](../../pkg/ui/static/search.js),
[search.go](../../pkg/ui/search.go),
[landing.go](../../pkg/ui/landing.go), [lanes.go](../../pkg/ui/lanes.go),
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
- **No raster images.** Icons are inline SVG with `currentColor`.
- **The page works without JavaScript.** The server draws every answer for
  what the URL carries: the lanes are one GET form, and everything a script
  does is a request a form or a link can make too. Scripts only make it
  live.
- **Popovers, not scripted overlays.** Every request popover opens by
  `popovertarget`; a fix list and a choice are `details`.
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
- **A visit costs the lanes.** The Demo Yard's acceptance, the whole
  yard's and each vehicle's, is scored once while the server runs; a part
  asked for by `row=` is read from it, and a `row` that is no number from
  0 is refused before anything is scored. A visitor's file is scored in
  the browser at each load. A stock source, which may be a live
  connector, is never scored on a visit: its landing is the lanes, and
  **Score it** (`score=1`) scores it whole, in one pass, saying how long
  that took and when (10,000 parts in about 0.2 s, 50,000 in about 1 s,
  on a laptop). The score is kept, with when it was taken: the page's
  plain links (a part, a make, a page of vehicles) and Back read it,
  never the source, and none carries `score` on. Its parts open in the
  lanes by their fields (`f.`), never by a row. A lane's field, a pick or a filter longer than 256 bytes is
  refused (400).
- **A search reads what is scored, or a bounded part.** The palette
  searches the Demo Yard's score, a stock source's kept score, or a
  visitor's file in the browser's worker, scored there once a file and
  column map; a stock source with no score kept is read for at most
  1,000 rows a search, and the results say so and offer Score it. No
  request carries a search of a visitor's file: its query and its rows
  stay in the browser. A query longer than 256 bytes is refused (400).
- **A lane says what its card says.** A partner's lane reads the yard's
  row, the row its card counts and `/v1/acceptance` judges, so its state
  is theirs whatever the lanes' order (#487); only a lane the visitor
  picks up reads another, and says so in its head. A pick is never
  confirmed: it changes no verdict of its own lane. Sent back twice: a
  chain read lane by lane, where a later partner lost what an earlier one
  dropped and a move changed a verdict.
- **One word a state.** Ready, After a fix, Can't tell yet, the same on
  the lanes, the cards, their legend and a vehicle's page; a reason code
  is in a request popover alone.
- **A blank field gets one fix: give it.** "Add the VIN.", "Give it a
  part code.", "Add its interchange number.", the same wherever the part's
  fix is said, and never a second in other words. Sent back twice: "map
  the part code… the part has no part code to check" and "check the
  interchange number for a typo" on a part with none.
- **Every figure shows its request.** A figure is an acceptance or
  translate answer, and the page sums nothing. Each opens a popover with
  the figure's path in the answer (jq), and a vehicle's its request's
  body and value. A path selects a partner by name
  (`.profiles[] | select(.name == "…")`), never by its place in
  `profiles`. A partner card's API call holds the landing's request as
  `/v1` and MCP commands whose jq prints the card's ready figure, one
  press from the card; Developers holds the same request whole. The
  request answers the rows it counts too, each part's verdicts (`limit`
  every row, up to a page of 1,000, the rest after its `next`), so the
  request a visitor saves reproduces each part behind a figure. A
  vehicle's commands are on its page (`#dev`, linked from its figures;
  following a link to the page closes the popover), a stock source's as
  the Demo Yard's. A lane's popover lists the requests that gave its
  values, each with its commands.
- **A partner that cannot read the inventory is in no count.** A
  partner whose part list is on another spine than every list the yard
  reads, and whose scoreboard shows it read none (an unmapped-part rule
  held parts back and it accepted none), is no card, no vehicle row, no
  part of "Fix first", a vehicle page's headline or the part the lanes
  open on: it is named under the cards, in **Can't read this
  inventory**, with why in one line. A partner on another spine with no
  such rule reads the inventory like any other.
- **What a press opens takes the focus.** Opening a card's What holds
  the rest back focuses its first fix; every request popover and a
  vehicle's parts list open on their Close (`autofocus`), and a parts
  list fetched past 20 parts moves on to its first part once it loads.
  A fix is one run of words for a screen reader, its example parts a
  list of links.

## Composition

One column, at most 80 rem wide, in this order:

1. **The header**: the name, which links to `/`, the decoder, then Search (the
   search palette), Your own files (`/inventory#files`), API, and Update now once
   a new release's worker waits.
2. **The intro**: the page's one clause of what nitrovin does that the
   heading does not say, then the inventories, a chip each (the Demo
   Yard, each stock source, each file this browser holds, then "+ Your
   own CSV", which goes to Your own files). The one shown has a check
   (and `aria-current`); a chip's icon says where it is read, a server or
   this browser (the words are its title and hidden text), and its badge
   its parts. "Invented" is said once, a pill beside the one shown: the
   inventory, its partners ("Invented partners"), or both; a lane and a
   card say "invented" only when invented and real partners mix. With
   one inventory and no files its chip is no link. On a visitor's file,
   **How nitrovin reads it** (`#columns`) follows: its column map, each
   column's guess a select, and Score with this map. A server with no
   inventory and a browser with none show **No inventory to read yet** in
   place of sections 3 to 6: one card, Start the server with…, its two
   commands each labelled (the seed, or a stock source beside profiles);
   the visitor's own files are the section below it.
3. **Ready to send, partner by partner** (`#ready`), straight under the
   intro, so the figures that answer "how much, where, and what first"
   come before the lanes that show how (#500): its head says, after the
   inventory's size, "nitrovin sends nothing itself" (kept apart from a
   lane's "Sent without", a field a partner drops): it translates and
   checks each part, what is ready going out through the yard's own feed
   or the partner's API (ADR 0030's seam); then a card per partner; the
   partners that can't read this inventory; **Fix first**, the first
   three fixes and **See all N fixes**, a link to the whole list; and
   **About these partners** (`#partners-about`).
   For a stock source not scored yet, each card holds its place (a dash
   and a dashed empty bar, "Not scored yet" to a screen reader), and Score
   it, with the vocabularies its rows are read through, is in the
   section's head. Once scored, the head says when: a clock, how long ago
   and how long it took ("just now · 31 ms"; landing.js counts up from
   the age the server measured, whatever the visitor's clock says, its
   time in the visitor's zone as the title; the server's UTC without a
   script), amber with "may have changed", said with or without a
   script, once it is 10 minutes old; beside it a
   round ↻ Score it again, 44 px, `aria-busy` and turning while it reads
   (under reduced motion it turns not, and says "Scoring…"). When the
   source says what its rows are as of (a file's `as_of`, a connector's
   oldest row's), the line ends "the source's data as of 12 November
   2026".
4. **One part, in each partner's words** (`#part`): the lanes, then links
   to another part, each led by its state's mark (Another part, ready
   everywhere; One that needs a fix; One that needs its trim or engine,
   which some partner can't tell yet).
5. **Fix first, across every partner** (`#fix-first`), the whole list,
   once scored.
6. **Vehicles in the yard** (`#vehicles`), on the Demo Yard and a scored
   stock source.
7. **Your own files** (`#files`): what the browser holds and the inputs
   to load more, drawn by `files.js` from `/ui/landing/files` once the
   worker runs; before that, Load your own files and what it costs (the
   module, about 12 MB, once). Without JavaScript it says the files need
   it.
8. **The foot**: Developers, a popover titled so, which holds the whole
   inventory's request and its commands, once, with a link to the API's
   documentation (and, once scored, where each figure is in the answer),
   and the release and data month. The error page's foot is the same
   release line; its status is a small badge in the data face ("404 Not
   Found"), its heading plain words ("There is nothing here").

A link to the plate's part-number mode (`/?from.fitment.number=`) lands
on `/inventory?f.interchange=…#lane0-interchange`: the number in the yard
lane's field, brought into view below the lane's head, with a brief
accent ring (2.4 s; a still ring under reduced motion). A VIN named
beside it lands the same way in `#lane0-vin`. A link that named a VIN
alone (`/?from.vin=`) lands on the decoder.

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
screen away, in its own head, beside its place. The partner cards are two columns from 44 rem
and three from 60 rem, in the lanes' order; from 60 rem a card whose fixes
are open takes the whole row, its figures beside its fixes. Under 30 rem a
fix's count sits above its words. Vehicle cards fill columns of at least
20 rem.

On iOS the root size is the system's body text (`-apple-system-body`, 17
px at the default size), so Larger Text scales the page; everywhere else
it is 16 px. A long word in a heading breaks, hyphenated, rather than run
off a narrow or zoomed screen.

## Lanes

A lane is one language: the yard's, or a partner's profile, which names a
part in its part vocabulary and a vehicle in its vehicle vocabulary. The
yard's lane is first and the **source**: its fields are what is typed or
pasted, the row every partner's card counts. Every partner's lane **reads
the yard's** (#487): each of its names is a `GET /v1/translate` from the
yard's names, and its readiness is `POST /v1/acceptance` of the yard's
fields against its own profile, the row and the verdict its card counts.
The lanes' order is display only.

- **Picked up:** a partner's lane from the third place on can read the
  lane before it instead, a partner's, to show how one partner's words
  read into another's (`pickup=<lane>,…`). Its link, a 44 px round glyph
  button in the gap before it (a broken link off; a joined one, filled
  with ink, on), toggles it (`link=<lane>`, answered by a redirect),
  `aria-pressed` and named in words, "demo-ymm-marketplace reads
  demo-aces-shaped". A lane picked up says so in its head ("Picked up:
  reads demo-aces-shaped", with the link glyph) and is edged in ink; its
  names are translated from that lane's and its readiness is what reached
  it, which its card does not count, so a fact the lane before does not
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
  Back undoes. Every partner card still shows, those with no lane after
  the rest, with a "Show in lanes" link that adds its lane, hidden while
  the partner has one. Adding a lane shown already changes and says
  nothing.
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
  keystroke. A part opened by `row=` is drawn again from its row. A redraw
  keeps an open fix list's fragment (`#p0-fixes`) in place of `#part`.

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
the cards, their legend and a vehicle's page use for it:

| State | Mark | Means |
| --- | --- | --- |
| Ready | filled dot, green | the profile accepts the row the lane reads |
| After a fix | ring, amber | a rule drops it; its rules name the fields |
| Can't tell yet | dashed ring, grey | a rule is undecided: a field missing, or (`no-decode`) a vehicle without a VIN that the partner lists only by what a decode says |
| Waiting for a part | dashed ring, grey | the yard's lane holds nothing yet (a stock source's first view): no acceptance runs, so no rule is drawn |

What the lane needs is said once: under the state, each rule that holds
the part back leads with the field it needs, a dashed chip in the state's
colour ("VIN" for `no-decode`), then is in the partner's own words, as its
card says it (the card and the lane share one set of words, `ruleWords`;
a vehicle's page takes an undecided rule's why from the same words): the
rule's fix sentence and, for an undecided rule, why it could not be
decided. The card says the field after the fix, since it has no chip. A
reason code is the request popover's alone: the lane's API call lists
each one with its path in the answer, as a card's does. **Sent without**
names each field of the row the partner does not carry with the value it
drops ("Sent without: Interchange number (DEMO-11050), Position
(right)"), which a lane picked up from it loses; its card says the same
over the inventory, "Sends no position: 544 ready parts have one.", so
no fitment the yard has is dropped silently.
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

## The partner card

The page has one vocabulary of states, drawn with the vehicles' marks
everywhere: **Ready** (a filled dot), **After a fix** (a ring), **Can't
tell yet** (a dashed ring); the lanes' pills, the cards' legend, the
vehicles' key and a vehicle's page all use them, and a partner's lane
says of a part what its card counts it as. The section's lede says
the inventory's size and its list price in all, once.

**Fix first, across every partner** follows the lanes, one list
for every partner that reads the inventory, drawn from the cards' own
figures; under the cards, above the lanes, **Fix first** shows the
first three of the yard's own fixes, each its count (a link to its
parts' page), its dollars, its fix and whom it is for, and **See all N
fixes** links to the whole list (`#fix-first`), N counting the yard's
and the partners'. When every fix is a partner's, it shows the first
three of those, by dollars then parts, each saying "Only <partner> can
fix this"; with no fix at all it is not drawn. A fix's side is its rule's kind
(`/v1`'s `reasons[].rule`):
required, one-of and placeholder rules are fixes in the yard's own
records, and come first; a fix the partners share is one by its rule's
kind and field, said in the words most of them use. Its parts and its
dollars are each the most it unlocks for any one partner, and it names
each partner with that partner's own count, in words. Then, under "Only
the partner can fix these", the unmapped-vehicle and unmapped-part
fixes, grouped by partner. Each list is sorted by the dollars a fix
unlocks, then its parts, so a missing price (no dollars by definition)
stands after every fix with a price.

The parts a partner can't tell yet are in it too, each under the one
fix that would tell, counted as the card counts them (a part once,
under its first undecided rule). **A field left empty is one fix, said
plainly**: "Add the VIN." (no VIN, or a partner that tells its vehicles
apart only by a decode), "Give it a part code.", "Add its interchange
number.", else "Add its" and the field. It is the yard's, whatever rule
waits on the field, and one with a required rule on the same field: the
partner's words for an unmapped rule assume the field is there (map it,
check it for a typo), and a blank field has nothing to map or check. The
fix is marked "Can't tell yet" when all its parts are, with why when the
decode is what is missing. The lanes, the cards, a vehicle's page and
the search say the same fix for the same part, and a part never gets a
second fix in other words for the field one already asks for.

Each fix opens its parts. Its count is a link to the page of them all
(`/inventory?…&fix=ff-vin-1a2b3c4d`): each part by name, its vehicle and stock
number, every partner's state and fix, a page of 100 at a time, a part
held back for two partners listed once; the page says Fix first's figure
is the most for any one partner. Up to three of them follow the fix by
name ("Starter Motor · 2017 Ford F-150 · DEMO-24083-01"), each opening in
the lanes in their current order: the first three of the whole
inventory, kept as it is scored, so a fix whose parts all lie past its
first 1,000 rows names them too. A part's vehicle is the one it was
scored as: its VIN's decode, as the score read it, the vehicle's card
heading too; else its own (its vehicle field, else a stock row's catalog
vehicle, and year); else its VIN; "no vehicle named" is for a part with
neither. The search's Parts and Vehicles and a fix's page name it the
same way, from the score, never decoding again. A fix's id names it, not its place: its field and a hash of its
rule's kind, field and partners. A link to one that no longer matches
answers 404 and says so.

**One name a part.** Every list of parts names a part the same way:
Fix first's and a card's examples, a fix's page, a vehicle's parts
list, its dots' titles and the search. Its type first: the Demo Yard's
own word for it, else its part code's part type through the yard's part
vocabulary, as the yard's lane names it, else the part code or
interchange number. A code is named by a type only when it maps to one:
a code filed under every brake rotor names neither rotor, and with no
part vocabulary chosen no code is named through another list. Then its
vehicle, where the list is of more than one vehicle's parts, then its
stock number. A yard that numbers its
stock by vehicle gives all of a vehicle's parts one stock number: a
first user's vehicle listed 98 parts as that one number, the type
nowhere.

A card per profile, in the profiles' order: the partner's name and kind,
the ready figure, "1,309 / 2,000" (display size, led by the ready mark;
a screen reader hears "1,309 of 2,000 parts ready to send"), under it
how many of those rest on reviewed mappings alone and their dollars
("370 ready on reviewed mappings, $67,920", `/v1`'s `reviewed`), or, for
a partner whose rules read no list (no unmapped-* rule, so no
`reviewed`), "No mapping to review" rather than its ready figure again;
a link to About these partners, which says what that counts; a bar of
ready, after a fix and can't tell yet, a legend of the other two states,
and the list-price dollars ready. An invented partner's kind is the
real-world kind it stands in for, told by the lists its profile speaks,
never by its name (#500): parts by interchange number, "Stands in for
an interchange-numbered network"; vehicles by an id of its own, "an
ACES-style catalog"; vehicles by make and model, "a year/make/model
marketplace"; a partner whose lists say none of these keeps its note's
kind, as a real partner's card and every lane do. "What holds the rest
back" opens the fixes, biggest first (most parts, then dollars), every
card's closed, the fixes above the lanes saying what to do first:
each its parts, the profile's fix, its field, its dollars, and up to
three example parts, named as Fix first names them, that open in the
lanes, in the lanes' current order.
"Can't tell yet" (its counts grey) and "Ready, with one field left out"
follow. The card's API call gives the acceptance request over the whole
inventory as commands that print the card's ready figure, and each
fix's reason code with its path in the answer, the partner selected by
name, and each part's verdict for it (`.rows[]`).

The cards stand in the lanes' order, following a move, so a partner sits
in the same place in both. A card's open fix list is in the address's
fragment (`#p0-fixes`, the profile's place, replaced in place): Back from
one of its example parts opens it again, before the browser restores the
scroll, and a link to the fragment opens it. Without a script, Back
reopens it only from the back/forward cache.

The bar is decoration (`aria-hidden`): the figure and the legend say its
numbers, so its fills are not held to 3:1.

**About these partners**, after the cards and Fix first, says what
`/v1/acceptance` alone said before (#500): that every partner is
invented, when every one is, a stand-in with rules, lists and ids made
up for the demo, not licensed data; each partner's profile note in its
own words, its "demo:" mark dropped; what "ready on reviewed mappings"
counts; and what it costs: nitrovin is free software, linked to its
license, whoever runs it for a yard says what their service costs, and
each partner what it charges to list a part. The page states no price.

## Vehicles

On the Demo Yard, and on a stock source once Score it was pressed, a
card per VIN, most parts first: the decoded year, make
and model, body and part count, the VIN, then a row per partner, in the
lanes' order and labelled with its lane's number (the key under the form
names each number once; a screen reader hears the partner's name in the
row's button), with a dot per part in the vehicle's row order (filled
ready, a ring after a fix, a dashed ring can't tell yet) and its count.
The dots and the count are one 44 px button that opens the partner's
parts by name, each with its state and its fix or why; its name is
short ("9 of 10 ready for demo-interchange; list parts"), and a dot's
part and state are its title. The request is behind a `{ }`
button beside it.

Past 20 parts (`dotsCap`) a row draws no dots: a 10 px bar of the
partner's parts, ready, after a fix and can't tell yet in proportion, as
a partner card's bar is, and its count in words ("412 of 450 ready"),
the button's name as short as before; the section's lede adds "past 20
parts, a bar of them". Its parts list is not in the page. Without a
script the row is a link to the list as a page of its own
(`/inventory?…&vehicle=<VIN>&partner=<name>`): the vehicle, the partner's figure,
the same list for each other partner, and the parts 100 at a time, as a
fix's parts page pages them. landing.js makes the link the button that
opens the row's popover, which fetches the first 100 from
`/ui/vehicle/parts` (the page's own query, the list alone) once it
opens, takes the focus to the first part and says "Parts 1–100 of 450"
in a status line; Previous and Next fetch their 100 in place. A stock
source's list is its kept score's, the vehicle's rows sent as its card
sends them: no source is read, and with no score kept there is none, so
a list that fails to load says to score the source again. A visitor's
file draws no vehicles: a vehicle's page or list asked with `file=`
answers 404, never the Demo Yard's. A
vehicle of 450 parts was 10,723 dots with 5,442 titles and 5,360 list
rows on a first user's landing, 1.84 MB of its 1.96 MB; a landing of 12
such vehicles is now under 150 KB.

A move in the lanes reorders and
renumbers the rows. One GET form narrows them: a make select, each make
with its vehicles counted ("All makes (380)", "HONDA (68)"), and Show;
pages of 12 follow, and the parts with no VIN are one link under them.
Their parts list names each part's own vehicle, from its row, or "no
vehicle named".
Finding a vehicle by its VIN, year, make or model is the header's Search;
a link to the section's own search before it (`q=`) moves there for good
(`301`, `?find=`).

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
page, its card's heading and a search's Vehicle open it, read from the
score kept as its card is, never the source: its rows sent as the card
sends them, its parts opening in the lanes by their fields, its request
at `/ui/stock/request`. With no score kept it answers 404 and says to
score the source first; a VIN the score lacks answers 404 naming the
source's score, never the Demo Yard.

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
"vehicles", through one noun (`rowNoun`): the cards ("11,639 of 11,745
vehicles ready to send", "All 11,745 vehicles of …"), the Ready to send
copy ("translates each vehicle"), Fix first and a fix's page ("106
vehicles", "Its vehicles"), the Developers figures, a search (its
results are "Vehicles", each named by its vehicle and stock number, and
no second list of the same vehicles by VIN), and the lanes' heading and
source note ("One vehicle, in each partner's words"). A row in a list
is its vehicle, then its stock number, never "A part with no name".

The Vehicles section draws no dots and no "0 of 1": each vehicle's row
for a partner is its state in one word, Ready, After a fix or Can't
tell yet, its dot beside it and its fix under it (the first after a
fix, else the first it can't tell yet), and the card says no part
count. The states are the score's own verdicts, kept with it, so each
partner's Ready vehicles are exactly its card's ready count, and its
`{ }` request answers the same. The vehicle's page, its heading's
link, says "This vehicle, in each partner's language" and counts its
rows as vehicles. A page of one vehicle counts none (#521): no "0 of 1
ready for every partner", no "1 vehicle in stock" (it reads "In
stock"); each partner says its state in the same one word, its dot
beside it and its fix under it. The vehicles stand by make, model and year as their VINs
decode, then VIN; a partial VIN, or a VIN that decodes no make, after
every vehicle named. Pages of 12 and the make select are as above, so
11,745 vehicles are 979 pages, each of 12 cards. An inventory of parts
draws as before: the Demo Yard's landing is byte for byte the same.

### A stock source's rows, read once

Every figure the page draws of a stock source's row is the verdict its
score kept, never scored again: a vehicle's card (its word, dots or
bar), its vehicle's page and a vehicle's parts list, and a lane on a
stock row, when the yard's fields are the row's own as its link sends
them (typed or changed, the lane scores what it holds). The score keeps
each row's verdict for each partner, each distinct verdict once. So a
row's card, its vehicle's page, its lane and `/v1/acceptance` over the
source say the same verdict and the same first fix, whatever the row
carries (`TestStockRowsAgree`, over every row of a lot of vehicles, a
yard that declares a part field, the seed's yard, a shelf that reads
its vehicles by catalog, and a yard that names its vehicles itself).

A `{ }` request stays the reproducible call: the rows sent again, with
the source's `holds` and `unpriced`
([docs/api](../api/README.md#acceptance-acceptance)), so a yard's rows
are judged by the rules about the vehicle alone and carry no price, as
the score judged them. A source that names a vehicle itself, by its
own decoded columns or by a catalog vehicle where no VIN decodes, says
so beside the request ("This source names its vehicles itself; a
request sent again decodes the VIN."), since no row field carries it.
One vehicle is "1 vehicle", never "1 vehicles".

A dot is no control of its own. It is 10 px, and a vehicle may have up
to 20 in a row: a link a dot would be far under 24 px or would make
the row several times as tall. The row's one button opens the parts
list instead, and the card's heading opens the vehicle's page, where
each part is a 44 px link to its lanes.

## The search palette

**Search** in the header is a link to the results page (`/inventory?find=` on the
inventory shown) that `search.js` makes a button (`aria-haspopup`
`dialog`, its shortcut shown beside it, "Ctrl K" or "⌘K", from 30 rem).
It, Ctrl or Cmd K anywhere, and `/` when the focus is in no field open
the palette: a modal `dialog` near the top, at most 42 rem wide and
80 % of the window high (the whole width less 1 rem under 30 rem), titled
"Search the Demo Yard" (the inventory shown). It holds one box, a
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
  least 44 px: **Ask** (What should I fix first?, which opens Fix first,
  scrolled to and focused; How do I call the API?, which opens
  Developers, its Close focused), **Fixes** (Fix first's own, opening each in
  the list, focused), **Parts** (a part's name, vehicle, stock number and
  VIN, then each partner's state and its fix where it is not ready,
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
this page (Fix first, a fix) closes the palette and focuses it.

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
| `--surface` | `#ffffff` | `#1a1d23` | lanes, cards, fields |
| `--sunk` | `#efede7` | `#15171c` | the source lane, gaps, fixes, code |
| `--ink` | `#17191c` | `#eceef1` | text |
| `--muted` | `#575c63` | `#a6acb5` | secondary text |
| `--line`, `--line-strong` | `#dcd9d0`, `#c4c0b4` | `#2b2f37`, `#3b404a` | dividers, chip edges |
| `--field-line` | `#83888f` | `#6b717c` | a text field's edge |
| `--accent`, `--accent-bg` | `#2b45c9`, `#e8ecfd` | `#9fb0ff`, `#1f2647` | links, focus, a choice to make |
| `--ready`, `--ready-bg` | `#14794a`, `#e3f3ea` | `#5ad09a`, `#143326` | ready |
| `--held`, `--held-bg` | `#a84b06`, `#fbeedf` | `#f4ad62`, `#3a2614` | after a fix |
| `--unknown`, `--unknown-bg` | `#5f646c`, `#ececec` | `#a9aeb6`, `#262a31` | can't tell yet |

## Contrast pairs

Measured from the tokens (WCAG 2.x relative luminance):

| Pair | Light | Dark |
| --- | --- | --- |
| ink on bg | 16.2 | 16.0 |
| ink on surface | 17.6 | 14.5 |
| muted on bg | 6.2 | 8.1 |
| muted on sunk | 5.8 | 7.9 |
| accent on surface | 7.5 | 8.1 |
| accent on accent-bg | 6.4 | 7.1 |
| accent-ink on accent (a button) | 7.5 | 8.8 |
| ready on ready-bg | 4.7 | 7.1 |
| held on held-bg | 5.0 | 7.5 |
| held on sunk (a fix's count) | 4.9 | 9.4 |
| unknown on unknown-bg | 5.0 | 6.5 |
| field-line on surface | 3.6 | 3.4 |
| field-line on sunk | 3.1 | 3.7 |

Focus is a 3 px `--accent` outline, offset 2 px: 6.9:1 on the ground in
light, 9.0:1 in dark.

## Type scale

Six steps, each at least 1.25 times the one below at every width. No
other font size is used.

| Token | Size | Use |
| --- | --- | --- |
| `--t-small` | 0.8 rem, 12.8 px | labels, hints, from-lines, chips' names, legends, buttons |
| `--t-body` | 1 rem, 16 px | prose, values, fields |
| `--t-h4` | 1.25 rem, 20 px | lane and card names, the lede, a fix's count |
| `--t-h3` | 1.5625 rem, 25 px | reserved |
| `--t-h2` | 31.25–40 px, with the width | section heads, a card's ready count |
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
in the intro (there `aria-hidden`, its words hidden text).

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

The page reads, draws and takes the Tab key in one order at every width:

1. Skip to the page, the name, Search, the header's tools.
2. The other inventories.
3. Each partner card: its ready on reviewed mappings, What holds the
   rest back, its example parts, its API call; then the first fixes'
   counts (their parts' pages) and See all; then About these partners'
   license link.
4. Lane by lane, left to right (top to bottom when stacked): the yard's
   fields and API call, then in each partner's lane its link (from the
   third), its choices (the summary, then the filter, the options and Go
   on with this pick), How we made this connection, then its two move
   buttons, remove and API call.
5. Another part, and the other part links; then Fix first, each fix's
   count (its parts' page), then its example parts.
6. The vehicles: the make select and Show, each card's heading, each
   row's parts button and its `{ }`, the pages. A parts list fetched
   into its popover takes the focus on its first part, then its Previous
   and Next; Escape or Close gives it back to the row's button.
7. Your own files: Load your own files, then once the worker runs the
   inputs, EPA's vocabulary, each file's Refresh and Remove.
8. Developers and the release.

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
- **A link to a section** (`#part`, `#ready`, `#vehicles`), loaded or
  followed within the page, takes the focus to the section's heading
  (`tabindex="-1"`, no ring), so a screen reader starts there, not at the
  page's top.
- **The palette's focus stays in its box**: the results are one
  `listbox` the box points into (`aria-activedescendant`), its options
  out of the Tab order; the dialog is modal, so Tab goes from the box to
  Close and back. Fix first (`#fix-first`) and each of its fixes
  (`#ff-…`), loaded or followed, take the focus, ringed.

## Without JavaScript

- The lanes are one GET form to `/inventory#part`. Translate sends the yard's
  fields; the two move buttons send `move=`, which redirects to the
  moved chain; a lane's link sends `link=`, which redirects with the lane
  picked up or put back; Go on with this pick sends a pick; Narrow sends
  a filter, and the server draws the choice open with the options it
  leaves out hidden.
- Details and popovers open natively; every link is a full page.
- Search is a link to the results page, a GET form.
- The vehicles' make is one GET form; their pages are links. A row past
  20 parts is a link to its parts' page.
- Score it is a GET form; a score's time is the server's, in UTC.
- Only a visitor's own file needs a script: the browser holds it. Your
  own files says so in a `noscript` note and offers no input.

## Motion

A lane moving (a drag, or sliding to its new place after a move or Back),
a chip lifting and a fix list's chevron turning each take at most 0.35 s,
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
- **Colour** is the landing's: the bar's and the state's pairs are the
  partner card's (Contrast pairs).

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
inventory's page on `/inventory`; a page reached from one of them (a
search, a vehicle, an error) marks neither. The release line is the
version, linked to its release when it is one, and the data month, in the
data face and `--muted`. A deployer's story page is linked from no foot,
and its own foot is the release line alone (ADR 0033).
