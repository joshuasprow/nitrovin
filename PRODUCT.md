# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

Three audiences, in this order (ADR 0030).

- **Owners of recycler businesses, and of networks of them.** They hold an
  inventory export, not a VIN, from one yard system or merged from several.
  Their question is what each partner they sell through would take of it,
  what that partner drops, and what the drops cost. They want parts and
  dollars first, and the fix for each drop reason beside it.
- **Integrators at their partners and vendors.** They decide whether to wire
  up `/v1`, the CLI, stdio, MCP, the Go module or the C library, and judge
  the request behind each answer. For them every view is a live
  demonstration of the contract, with its `/v1` call, its MCP call and its
  deep link one press away. Developers evaluating nitrovin are integrators.
- **Counter staff,** through the drill-down. Yard staff, and a catalog's
  author or receiver (ADR 0023), with one vehicle or one part in front of
  them. A row of the inventory opens the VIN plate or part-number mode: the
  decode, the vehicle's names in every vocabulary, the part types that fit,
  and what is in stock. They value density and speed over looks
  ([docs/research/vin-page.md](docs/research/vin-page.md)).

## Product Purpose

nitrovin is an offline VIN decoder that answers like NHTSA's vPIC, and a
translator from one inventory into each partner's language. It is a Go port
of `spVinDecode` and ships as one binary with one data month of vPIC inside.
Around decode it translates through vocabulary files, fits against a fitment
catalog, and looks up stock.

**Inventory in, each partner's language out.** An owner's inventory goes in.
Each partner's profile says what that partner speaks, requires and drops,
and acceptance scores every row against it. The scoreboard shows, per
partner, the parts and list-price dollars it would accept and the drop
reasons ranked by dollars, each with its fix. The decoder and the plates are
how a row is read.

Its goals are compatibility, answering exactly as vPIC does, and
interoperability, working with other systems through vPIC's ids, its output
shapes and standard formats. Speed serves those goals and is not one of them.

Success is:

- a data month that ships only when it matches the oracle;
- an answer that is the same on every surface;
- an owner who, shown the scoreboard on the seed data, can say which partner
  loses them the most money and why.

## Positioning

- **One inventory, every partner's language.** A partner is a profile, a
  data file, so a new partner is a file, not an integration. The same
  translation that names a vehicle in every vocabulary says why a partner
  drops a part, and what fixes it.
- **It answers exactly as vPIC does.** Every row of every VIN in the parity
  corpus matches NHTSA's own procedure byte for byte, or the month does not
  ship ([docs/parity.md](docs/parity.md)).
- **It works offline.** One binary; no network, no database, no API key.
- **A visitor's files stay in the browser.** An inventory, vocabularies,
  catalogs and stock files load into the browser and are read there. They
  are never uploaded (ADR 0013, ADR 0023).
- **One contract, six surfaces.** `/v1` is frozen and additive only. The CLI,
  HTTP, stdio, MCP, the Go module and the C library answer through the same
  `Translator`.
- **It is vendor-neutral.** Public text names no deployer's vendors,
  partners, products or data. nitrovin is not affiliated with or endorsed by
  NHTSA.

## Operating Context

- [nitrovin.app](https://nitrovin.app) runs the latest release's server for
  anyone, rate-limited per IP, on synthetic seed data. It ships no licensed
  catalog and no real partner.
- A deployer runs `nitrovin serve` with its own vocabularies, catalog, stock
  sources and partner profiles, on its own instance, to the viewers it
  invites.
- The browser surface is one page, `GET /` (`pkg/ui`). It opens on an
  inventory and its partners' scoreboard; a row drills down into the VIN
  plate, part-number mode, or a view of one vocabulary entry (ADR 0030). The
  plate is drawn as ADR 0027 has it.
- The inventory input, the scoreboard and the entry view are built in
  slices ([#418](https://github.com/joshuasprow/nitrovin/issues/418)).
  The inventory input is in the Vocabularies dialog: a visitor's own CSV,
  kept in the browser, the seed's Demo Yard and a deployer's stock
  sources, each scored on `/ui/inventory` as the scoreboard, with its fix
  list as CSV. The page opens on the Demo Yard's scoreboard, over the
  plate.
- A visitor loads their own inventory and vocabulary files, EPA's
  vocabulary, or the seed data, each in one press.
- Every view's state is in the URL, so a deep link reopens it.

## Capabilities and Constraints

- **Requests:** decode, translate, list, fit and stocked. Acceptance joins
  them, additively, on every surface.
- **A bad VIN is not an error.** Partial and mistyped VINs decode, and their
  error codes go in the decode.
- **"Nothing to fit" is a status,** not a refusal, and so is a partner whose
  rules cannot be decided for a row. Vocabulary drift is reported; faults
  refuse loading.
- **Every refusal is an RFC 9457 Problem.**
- **Translation, not commerce.** nitrovin owns translation and what a partner
  can accept: profiles, drop reasons, fixes and acceptance. A commerce
  service that calls it owns feeds, pricing, orders and status dialects. The
  line is loose: moving it is a new ADR (ADR 0030).
- **Where data may appear.** Real data appears only where its license
  allows; the public site runs on synthetic data and the visitor's own
  files.

  | Data | This repository | nitrovin.app | A visitor's browser | A deployer's instance |
  | --- | --- | --- | --- | --- |
  | vPIC and EPA data | yes | yes | yes | yes |
  | Synthetic seed data, labelled invented | yes | yes | yes | yes |
  | A visitor's own files | no | never uploaded | that browser only | that browser only |
  | Licensed interchange catalogs, part-type lists and yard-system codes | no | no | no | to invited viewers |
  | A deployer's stock | no | no | no | to invited viewers |
  | A real partner's name, profile or data | no | no | no | to invited viewers |
  | Licensed ACES ids | no | no | no | to invited viewers, once a license is held |

- **The page works without JavaScript** for the seed data and a deployer's
  stock sources; only a visitor's own file needs a script. Its CSP refuses
  inline style and inline script, and it uses no raster images
  ([docs/design/page.md](docs/design/page.md#ground-rules), "Ground rules").
- **The data month comes from the `nitrovin-data` pin in `go.mod`.** No text
  hard-codes it as current.
- **Words follow [GLOSSARY.md](GLOSSARY.md),** never an entry's `_Avoid_`
  synonyms.
- **Status:** v0.x prereleases. The contract is frozen; v1.0.0 waits on
  ADR 0007's gates.

## Brand Commitments

- **Name:** nitrovin, one name for every surface (ADR 0002).
- **Voice:** declarative, present tense, third person. It states counts and
  roles, never superlatives.
- **Visual identity:** [docs/design/page.md](docs/design/page.md) is the
  authority, and [DESIGN.md](DESIGN.md) is its map. Its signature parts are
  the VIN input and the four materials, and new screens are built from those
  materials.
- **Credit:** NHTSA's vPIC is the source. ultravin is a reference, credited
  in `NOTICE`, and never copied.

## Evidence on Hand

- The parity gate and its corpus: [docs/parity.md](docs/parity.md),
  `testdata/parity/<month>/`.
- Registered deviation classes, each with a live-vPIC witness:
  [docs/deviations/README.md](docs/deviations/README.md).
- Measured benchmarks: [docs/benchmarks.md](docs/benchmarks.md). They gate
  nothing.
- The demo set and the synthetic fixture in `testdata/vocab/`. These, and a
  visitor's own files in their browser, are the only data a public surface
  shows.
- Signed releases, verifiable with cosign.
- **Absent, and never to be invented:** testimonials, named customers,
  deployers or partners, pricing, and any endorsement by NHTSA.

## Product Principles

1. **Parity before everything.** A difference from vPIC is a bug or a
   registered deviation class, never a per-VIN excuse.
2. **Say what is known, as vPIC says it.** Doubt is written where it applies:
   a status, a drift finding, a caveat sentence. Undecided is never shown as
   dropped.
3. **The same answer everywhere.** A new capability reaches every surface
   through the one contract, and the page computes no totals of its own.
4. **The visitor's data is the visitor's.** Files are read where they are and
   never uploaded.
5. **Money and reasons first.** The page leads with what each partner
   accepts, in parts and dollars, and the fix for each drop reason. The
   plates stay dense and fast for the person at the counter, one press from
   a row.
6. **Every view shows its request.** Its `/v1` call, its MCP call and its
   deep link are one press away.

## Accessibility & Inclusion

WCAG 2.2 AA, on every screen, in both colour schemes. The page also keeps
what [docs/design/page.md](docs/design/page.md#ground-rules) already
requires: it works without JavaScript, it shows no motion under
`prefers-reduced-motion`, and the VIN input stays one native field, so paste,
selection and the phone's keyboard keep working.
