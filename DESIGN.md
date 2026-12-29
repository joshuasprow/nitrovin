# The page's design

`pkg/ui` draws `/`, the VIN decoder (ADR 0034), and `/inventory`, Fix
first: what is held back from each partner, and why (ADR 0031).
[docs/design/page.md](docs/design/page.md) describes both as built; this
file is its map and stays within 1,600 bytes.

## Rules

- [Ground rules](docs/design/page.md#ground-rules): CSP, no JavaScript
  needed, AA in both schemes.
- [Composition](docs/design/page.md#composition): one reader's questions.
- [Focus order](docs/design/page.md#focus-order),
  [without JavaScript](docs/design/page.md#without-javascript).

## Colors

[Colour](docs/design/page.md#colour): custom properties on `:root` in
[landing.css](pkg/ui/static/landing.css), light and dark. Colour says only
readiness: green Ready, amber After a fix, plum Waits on the partner,
grey Can't tell yet, blue a
choice; each state has one word and one mark, reason codes only in a
request popover. [Contrast pairs](docs/design/page.md#contrast-pairs).

## Typography

[Type scale](docs/design/page.md#type-scale): six steps, each at least 1.25
times the one below; the data face (monospace) for names and codes,
`system-ui` for prose.

## Components

Each is a section of page.md: [the decoder](docs/design/page.md#the-decoder),
[Fix first](docs/design/page.md#fix-first) (the partners' table, the
reasons, the reason open, a part's dialog), the lane, the slot,
readiness, the connection dialog, the vehicle page, the request popover,
[the search palette](docs/design/page.md#the-search-palette),
[Your own files](docs/design/page.md#your-own-files), the column map.
