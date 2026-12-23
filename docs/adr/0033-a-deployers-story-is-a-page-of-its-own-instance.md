---
status: accepted
---

# A deployer's story is a page of its own instance, behind a setting

`serve --story <file>` (or `NITROVIN_STORY`) serves a **story page** at
`/ui/story` ([#527](https://github.com/joshuasprow/nitrovin/issues/527)).
The file is a JSON object the deployer writes: who runs the instance,
whom to write to, which inventory and which partner the page shows, and
what the deployer asks. With no story file there is no such page, and the
public site carries none.

The page is written for one reader: someone at a network of recyclers who
builds the feeds its members' inventory goes out through, and who expects
a pitch for something the network already does. It tells them, in five
beats, one exhibit each:

1. **This is no rival.** A member's own side: it sends nothing.
2. **One part**, as the member writes it and as one partner reads it.
3. **The count:** how much of the inventory would pass that partner's
   rules today.
4. **Why the ids are invented**, where the member holds no licence.
5. **What the member asks**, in the member's words, and whom to write to.

## Why

The landing (ADR 0030, ADR 0031) grew to answer several readers at once,
and a visitor met words they were never given before they learned what
nitrovin does. The maintainer's decision in #527 gives each reader a page:
`/` for someone with a VIN, the landing for an inventory and its partners,
and this page for what one deployer says to its own audience.

That last story cannot be nitrovin's. Its facts are one deployer's: its
name, that it is a member of a network, what it holds a licence for, what
it wants. A vendor-neutral page that argued one deployer's case would be
wrong for every other deployer, and the repository's rule is that public
text names no deployer.

## The rule

**nitrovin's words name roles; every name and every ask is the
deployer's.** The template says "a member", "your network", "a partner".
The story file supplies the member's name, its people, a contact, its
host, and the two sentences of what it asks. A claim that is the
deployer's to make is a member of the file, off unless set:
`lists_through_network` (the member already lists through the network)
and `no_licence` (the member holds no licence for a partner's ids, so the
ones shown are invented).

**The page draws nothing the landing does not.** Its part, its lane and
its count are the landing's own view of the story's inventory, cut down
to one partner. It scores nothing itself: over a stock source it reads
the kept score, and says so when there is none. A stock source has no
first row, so its story names the part to show by its fields.

**A story file that is wrong refuses to start.** An unknown member of the
object, a missing `member`, a contact that is no address, or an
`inventory` that names anything but an inventory and a part of it is a
usage error, exit 2. A page a deployer wrote is never served short
without a word.

**No sign-in of its own.** nitrovin knows nothing about who calls it
(ADR 0032). The page is as reachable as the instance: a deployer that
names people on it keeps the instance behind its own access control.

## Considered options

- **The story as the public front page.** Rejected: one deployer's case
  in a vendor-neutral product, and a negotiation's terms on a public
  site.
- **A page in the deployer's own repository that calls `/v1`.** It could
  name anyone with no setting. Rejected for now: it needs a second thing
  to build, serve and keep in step with the landing's figures, where
  this page reads them from the same view. It remains the way out if a
  story outgrows the file.
- **Free text for the whole page** (a Markdown file the deployer writes).
  Rejected: the exhibits are the point, and they are figures the server
  computes; free text around them would drift from them.
- **Names from flags, one each.** Rejected: nine values, two of them
  sentences, read better as one file a deployer keeps beside its
  vocabularies.
- **Showing the page to signed-in visitors only.** Rejected with
  ADR 0032: nitrovin trusts nothing a request carries.

## Consequences

- `/` is unchanged by this decision. That `/` becomes the VIN decoder,
  and the landing moves to its own address, is #527's other half and has
  its own ADR when it is built (ADR 0034).
- ADR 0031's "the landing is the one page" no longer holds of an
  instance with a story: it has two.
- The story is as fresh and as slow as the landing on the same
  inventory, since it builds the landing's view first.
- The page is told for one kind of reader. A deployer with another
  audience gets no page from this; a second kind of story is a new
  template, not a new setting.
- `pkg/ui`'s `Story`, `ParseStory` and `Handler.WithStory` are new. The
  package's API is not v1, and the Service Worker's handler has no story.
- The page is marked `noindex`.

## Amendment (2026-12-22): the one part is a live translation of a part and a VIN

The second beat showed one row of the inventory, every field of it, beside
one partner's lane and that lane's readiness. It is now a form
([#527](https://github.com/joshuasprow/nitrovin/issues/527)): the reader
chooses a **part** and types a **VIN**, and the partner's card answers
with its ids for them and one of three states: it translates, it cannot
be told yet, or the partner's list has no entry.

- **Two fields, and nothing else of the row.** `/ui/story?part=&vin=`
  replaces the story inventory's part code and VIN and drops every other
  part and vehicle field before the lanes are built. A row's interchange
  number or its own make and model could contradict the part or the VIN
  chosen, so they are on neither card.
- **The parts are the deployer's to offer.** The story file's `parts`
  lists eight part codes at most, shown by the name the member's part
  vocabulary reads each as; a `part` outside it is refused. With none,
  the part is the inventory's and only the VIN changes. `vins` lists
  three example VINs at most. A list of parts that is empty, too long or
  names a code twice, and a `vins` entry that is not shaped as a VIN, are
  usage errors as the file's others are.
- **A VIN is read as the decoder reads one** (ADR 0034): mistyped or
  partial, it decodes, and the card says what its decode says of it; only
  one too long to be a VIN is refused.
- **The state is the translation's, not the partner's rules'.** A lane's
  readiness judges a whole row against a profile: a grade, a price, a
  position. The card has none of those, so the page draws its state from
  the lane's slots instead: every slot filled, a slot with several
  entries the VIN does not settle, or a slot nothing reached. The count
  under it, the third beat, is still the partner's rules over the whole
  inventory.
- **A live change builds two lanes and nothing else.** `story.js`, the
  page's one script, asks `/ui/story/pair` as the part or the VIN
  changes: the yard's lane and one partner's, with no card, no vehicle
  and no count. It scores nothing: the Demo Yard's score is kept while
  the server runs, and a stock source's is read only if kept, once, as
  the lanes read it (ADR 0029). On the Demo Yard it answers in under a
  millisecond on a laptop, where the page, which still builds the
  landing's view for its count, takes about three. Without JavaScript
  the same form is a GET of the page.

This amends "The page draws nothing the landing does not": the pair's two
lanes are still the landing's lanes, built by the same code from the same
query, but its state is the story's own reading of them. Considered and
set aside: the lane's readiness with the grade and the price left on the
card (two more things typed, and the complaint was a page that shows
everything); a free part-code box (a code the vocabulary lacks makes the
first thing a reader types a failure); swapping the whole pair from the
page itself (the request then builds the landing's view, and the box
loses its focus mid-word).

## Amendment (2026-12-22): the member's card says the interchange numbers the part fits under, and what is in stock

The member's card showed a part code and a vehicle, and nothing a
recycler does with the two. It now says one thing more, under what the
VIN decodes to
([#527](https://github.com/joshuasprow/nitrovin/issues/527)): the
interchange numbers the instance's catalog lists for that part on that
vehicle, and how many parts its shelf holds under them. That is the
question the member's own counter answers all day, and the reader sees
that the instance answers it from a part code and a VIN.

- **The page asks `fit`, and nothing of its own.** The line is one fit
  request (ADR 0018), the answer `/v1/fit` gives: from the VIN as typed,
  for the part types the member's part vocabulary maps the part code to
  (the vocabulary that names the part on the card), with the stock of
  the shelf (ADR 0019) when the story's inventory is a shelf source.
  The page computes no fitment and counts no row itself, so it cannot
  disagree with the API. The server's pages reach it as an optional
  method of what they answer from (`fitPages`, as `ListAll` is); `pkg/ui`
  imports nothing new, and the Service Worker has no story.
- **One fit for each pair drawn, and none otherwise.** The page and
  `/ui/story/pair` ask it once, after the lanes are built, with the
  request's context: a live source is bounded as it is under `/v1/fit`
  (ADR 0020), and a reader who has gone stops the wait. A request that
  draws no pair asks none: a part the page does not offer, a story with
  no part, no VIN, a VIN refused, a part code on no part type. Nothing
  is cached. The numbers and the count are of that one answer, so of
  the stock files as one reload left them (ADR 0029). Over a catalog of
  a few fitments and a stock file, the live pair answers in about 0.76
  ms at the median and 0.91 ms at the 95th percentile on a laptop, where
  the same pair without the fit takes 0.69 and 0.90. A connector's
  lookup adds its own time, which this does not measure.
- **What it shows.** The numbers, three written out and the rest
  counted; then the rows the shelf holds under all of them, "7 in
  stock" or "none in stock". The count stands only when every shelf
  source answered and the answer holds every fitment: a source that is
  unavailable, or no shelf asked, leaves the numbers alone, and never
  fails the page or the pair.
- **What it never shows.** A row's price, stock number, grade, location
  or any other field: the request asks for none (`StockFields`, empty),
  and the template writes none. The catalog's name, its release, a
  fitment's note, its side, its applications and the vehicles a number
  also fits. The stock held for the exact vehicle with no number
  (`shelf_by_vehicle`), which is not under a number.
- **When there is nothing to say, it says nothing.** No catalog (the
  seed, so the public instance), a vehicle the catalog does not have, a
  VIN or a part that names nothing: no line and nothing in its place,
  and the pair's bytes are what they were. One case speaks: the catalog
  has the vehicle and lists no number for the part, "The catalog lists
  none for this part on this vehicle.", since a line that was there for
  the last part and is gone for this one reads as a fault.
- **It is not announced.** The live region still says the partner's
  state and its reason only. The line is inside what a live change
  swaps, under the vehicle, which describes the VIN box.

The count is of every shelf source the instance loads, as `/v1/fit`
totals them: a fit asks for a kind of stock, not a source. Considered and
set aside: the number of the inventory's own row (it is one part's, and
could contradict the part chosen, as the first amendment says); the
stock rows themselves (a table, and the complaint was a page that shows
everything); a count beside each number (three figures where the reader
asked one question); reading the stock source from the page for the
count (a second read of the stock in one request, which ADR 0029
forbids, and a second answer that could disagree with `/v1/fit`).
