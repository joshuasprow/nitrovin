# The page's design

`/` (`pkg/ui`) is the landing, the one page: one part in each partner's
words, every lane reading the yard's, each partner's ready count, the
inventory's vehicles, Your own files (ADR 0031).
[docs/design/page.md](docs/design/page.md) describes it as built; this file
is its map and stays within 1,600 bytes.

## Rules

- [Ground rules](docs/design/page.md#ground-rules): CSP, no JavaScript
  needed, AA in both schemes.
- [Composition](docs/design/page.md#composition): the sections, in order.
- [Focus order](docs/design/page.md#focus-order),
  [without JavaScript](docs/design/page.md#without-javascript).

## Colors

[Colour](docs/design/page.md#colour): custom properties on `:root` in
[landing.css](pkg/ui/static/landing.css), light and dark. Colour says only
readiness: green Ready, amber After a fix, grey Can't tell yet, blue a
choice; each state has one word and one mark everywhere, reason codes only
in a request popover. [Contrast pairs](docs/design/page.md#contrast-pairs).

## Typography

[Type scale](docs/design/page.md#type-scale): six steps, each at least 1.25
times the one below; the data face (monospace) for names and codes,
`system-ui` for prose.

## Components

Each is a section of page.md: the lane, the slot (a value, a gap, a choice
and its filter), readiness and needs, the partner card, the vehicle card
and its dots, the vehicle page, the request popover, the connection dialog,
[the search palette](docs/design/page.md#the-search-palette),
[Your own files](docs/design/page.md#your-own-files) and the column map.
