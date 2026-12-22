---
status: accepted
---

# The front page is the VIN decoder, and the landing has its own address

`GET /` is a **VIN decoder**: a box for a VIN, and for a VIN the vehicle
it names, then the same vehicle in every vehicle vocabulary the instance
carries, each saying where its words come from
([#527](https://github.com/joshuasprow/nitrovin/issues/527), decided
2026-12-22). The **landing** (ADR 0031) moves to `GET /inventory`, named
"An inventory, partner by partner" where a page needs its name. It is
not deleted and loses nothing. Every link to `/` that meant the landing
keeps working, by a redirect.

`/v1`, the CLI and MCP do not change. The page's table is one
`/v1/translate` answer, and the page shows that request.

## Why

The page was the VIN's diagram (ADR 0027). It left the front because a
decoder alone undersold translation (ADR 0030, ADR 0031). Since then the
landing grew to answer several readers at once: an inventory, its
partners, a part read lane by lane, fixes, vehicles, search, and the
request behind each. A first-time visitor met words they were never given
("yard", "score") before they learned what nitrovin does.

Two things changed:

- **The translation is the decoder's output.** Shown on the first screen
  beside the decode, it is no longer undersold. The decoder returns with
  what it lacked.
- **One page cannot serve every reader.** The front page has one job a
  visitor can check in seconds. An inventory's readiness has its own
  page. What one deployer wants to say to its audience is that deployer's
  to say, on its instance (ADR 0033).

## The reader's story

This is #527's, as the maintainer agreed it, and the page is built from
it (AGENTS.md, "Design Changes").

**The reader:** someone with a VIN who needs the vehicle in another
system's terms. Nobody sent them. They leave in ten seconds if the box
does not answer.

> I had a VIN and needed to know what vehicle it was, in the terms my own
> system uses. I pasted it in and the answer was there before I had
> lifted my hand: year, make, model and engine, as the manufacturer
> reported them. Under it was the same vehicle written again, once for
> each vocabulary the site carries, and each said where its words came
> from: public data, or made up for the demo. One line showed the request
> that had produced the page, so I could make it myself. It said it runs
> offline, on one month of public data, and which month. A link at the
> end offered the same thing for a whole inventory of parts.

**What they repeat:** "Paste a VIN and you get the vehicle in every
vocabulary's terms, instantly. And you can run it yourself."

| # | The reader asks | The one thing that answers it |
|---|---|---|
| 1 | What is this? | A box for a VIN, and the vehicle it names |
| 2 | Is it right? | The decode as vPIC reports it, and the data month |
| 3 | What does "translation" mean? | The same vehicle in each vocabulary, side by side, each marked public or invented |
| 4 | Can I use it myself? | The request behind the page; free, offline, one binary |
| 5 | What about parts, or a whole inventory? | One link to the page that was the landing |

Beats 1 and 3 share the first screen. A section that answers none of the
five is not on this page.

## The rules

**The decode beside the table.** The structure was picked from three
variants on the real page, on the throwaway branch `prototype/decoder`
(one column; the decode beside a table; the VIN by position). The
maintainer chose the second: year, make, model and engine in a column,
and beside it a table of a row a vocabulary, so that the decode and the
translation are one glance.

**One form, no script.** The box is a GET form (`/?vin=…`) and the page
the server's answer for its URL. Its layout links the stylesheet and no
script.

**A mistyped or a partial VIN is no failure.** It decodes, with error
codes, and the page is `200`: the vehicle as far as the VIN names it,
and each error code said in a sentence with its number. Only a VIN too
long to be one (over 17 characters) is refused, `400`, in the page.

**Where a vocabulary's words come from is said by rule**, in this order:
vPIC is "Public data, NHTSA's vPIC"; EPA's vocabulary as the binary
carries it (the Path `embedded:cmd/nitrovin/sw/epa-vehicles.jsonl`) is
"Public data, EPA's fuel economy data"; a file of the seed built in (a
Path under `embedded:pkg/ui/`) is "Invented for the demo"; any other
file is "This server's own file". A vocabulary's header has no field for
it, so the rule reads the Path a file was loaded from, never its name.

**A server-only vocabulary is not on the page**, in its table or its
request (ADR 0032): the page is public, and a server-only file answers
only where the server is asked for it by name.

**An old URL keeps working.**

- `/` with any key the landing reads (`/?demo=…`, `/?file=…`,
  `/?f.vin=…`) was a link to the landing: `301` to `/inventory`, the
  query as it was.
- A link that named a VIN to decode (`/?from.vin=…`, ADR 0027's plate;
  `/ui/decode?vin=…` and `/ui/translate?from.vin=…` before it) moves to
  the decoder on that VIN, `301` to `/?vin=…`. Since #456 these had moved
  to the landing with the VIN in the yard's lane, which was then the only
  place a VIN was decoded; a decode is what they meant.
- A link to part-number mode (`/?from.fitment.number=…`) meant a part: it
  moves to the landing, the number in the yard's lane, as before.
- `/ui/translate` and `/vocab` with no VIN move to the landing, whose
  lanes translate an entry; `/ui/decode` with none to the decoder.
- A key a page does not read is dropped by a `302`, as before.

**The decoder is the server's page.** The browser's Service Worker draws
the landing over a visitor's files (ADR 0013) and has no decoder: a
VIN's decode is the server's. The worker leaves `/` to the network, and
serves `/inventory` wherever it served the landing at `/`. One old link
it answers itself: `/?file=…`, a visitor's file on the landing's old
address, which it moves to `/inventory` so that the file's name never
reaches the server.

## What `/` no longer shows

Each moved with the landing; none is deleted: choosing an inventory,
loading a CSV (Your own files), scoring, the lanes, each partner's ready
count, Fix first, the vehicles, search over an inventory, the request
popovers and the Developers dialog, the header's Search, Your own files
and API links, Update now, and the foot's version line.

## Considered options

- **Keep the landing at `/` and add the decoder at its own address.**
  Rejected: the front page would still answer every reader at once, and
  the one job a visitor can check in seconds would be a link away.
- **One column: the vehicle, then a row a vocabulary** (variant a).
  The answer is loudest, but the vocabularies read as a list under it,
  not beside it.
- **The VIN by position, each run with what it decodes to** (variant c;
  ADR 0027's diagram again). It shows best where a mistyped VIN is
  wrong, but it pushes the vocabularies down the page, off the first
  screen for a mistyped VIN and on a phone, and it adds the manufacturer,
  the plant and the serial number, which the reader did not ask for.
- **Two requests on the page, `/v1/decode` beside `/v1/translate`.** The
  engine is `/v1/decode`'s alone. Rejected for one line: the translation
  answers the vehicle and every vocabulary, and a sentence names where
  the engine is.
- **Draw the decoder in the browser's worker too.** Rejected: the worker
  has no decoder and would ask the server for the decode anyway; a page
  with no script gains nothing from it.
- **A field in a vocabulary's header for where its words come from.**
  Deferred: it changes the file format (ADR 0011). The rule by Path
  covers the files an instance loads today.
- **Send every old VIN link to the landing's yard lane, as since #456.**
  Rejected: the decoder exists again, and a decode is what those links
  asked for.

## Consequences

- **ADR 0030's audiences are amended.** A fourth reader comes first:
  someone with a VIN who needs the vehicle in another system's terms.
  The front page is theirs. Owners, integrators and counter staff keep
  their order, and theirs is the landing. PRODUCT.md's "Users" says so.
- **ADR 0031's "`GET /` opens on one part" is amended** to `GET
  /inventory`. The rest of ADR 0031 holds of the landing as it was.
- **ADR 0027 is cited, not restored.** Its plate, its part-number mode
  and its "Also known as" are gone as before; what returns is its
  purpose, with the translation as the output.
- A browser that cached #456's `301` from `/?vin=…` to `/?f.vin=…` now
  follows it on to `/inventory?f.vin=…`, the yard's lane: the VIN still
  decodes there. A fresh visit to `/?vin=…` is the decoder.
- An error page's link, and the name in every page's header, go to `/`,
  which is now the decoder; a page that is gone links the landing.
- The landing's `<title>` is its name, "An inventory, partner by
  partner".
- Until `serve --seed` carries a public vocabulary, an instance on the
  seed alone shows one public row, vPIC's, beside the invented ones.
  Which public vocabularies the public site serves is #527's open
  question.
- `pkg/ui`'s tests and the browser tests ask `/inventory` for the
  landing. The package's API is not v1.
