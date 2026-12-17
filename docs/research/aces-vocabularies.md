# ACES vocabularies: VCdb, Qdb and PCdb on the vPIC and part-type spines

Design research for [#425](https://github.com/joshuasprow/nitrovin/issues/425),
slice N11 of [#418](https://github.com/joshuasprow/nitrovin/issues/418).
Date: 2026-12-16. Terms are [GLOSSARY.md](../../GLOSSARY.md)'s: vocabulary,
entry, spine, declared spine, mapping, qualifier, unmapped entry, drift,
fault, vocabulary builder.

The question: how do Auto Care's reference databases become nitrovin
vocabularies? VCdb names vehicles, Qdb names conditions on an application,
and PCdb names part types. ACES-speaking receivers (marketplaces, parts
networks, dealers) describe fitment in these terms. nitrovin can score
inventory against such a receiver only once there is a design for these
vocabularies, and a deployer that buys a licence needs that design before
the data arrives
([#424](https://github.com/joshuasprow/nitrovin/issues/424)).

Everything here comes from public sources: Auto Care's 2.0 OpenAPI specs
for [VCdb](https://vcdb.autocarevip.com/swagger/v3/swagger.json),
[PCdb/PAdb](https://pcdb.autocarevip.com/swagger/v3/swagger.json) and
[Qdb](https://qdb.autocarevip.com/swagger/v3/swagger.json); the ACES 4.2
and 5.0 XSDs as published in
[autopartsource/sandpim](https://github.com/autopartsource/sandpim); the
VCdb and PCdb 1.x table definitions in
[autopartsource/aceslint](https://github.com/autopartsource/aceslint); and
the reference-data loader and synthetic fixtures of
[PeytonNowlin/Fitment](https://github.com/PeytonNowlin/Fitment). No row of
licensed data was read. Every ID in this document is invented.

## The answer in brief

- **A real receiver needs no new file kind.** VCdb's BaseVehicle is a
  vehicle vocabulary on vPIC: each BaseVehicle ID is one entry, mapped to
  the vPIC model or models it covers in its one year. PCdb's part
  terminologies are a part vocabulary on the deployer's declared spine.
  With those two files and a profile
  ([#427](https://github.com/joshuasprow/nitrovin/issues/427)), a yard
  row's VIN and part code translate into a receiver's IDs through the
  existing translate request.
- **Application conditions need one new vocabulary subject, `condition`.**
  VCdb's vehicle attributes (SubModel, DriveType, EngineBase and some
  thirty more) and Qdb's qualifiers are conditions on a vehicle, not
  vehicles. Each of them maps onto vPIC qualifiers or onto nothing, and
  the conditions that map onto nothing stay as option text. No existing
  kind can say this, because a mapping names exactly one spine entry
  (ADR 0009). A `condition` vocabulary reuses everything else about a
  vocabulary: its fields, unmapped entries, origin, note, drift and
  translation from a VIN. Decided; an ADR amending ADR 0009 follows.
- **Version by file, not by dated mapping.** Each build is one as-of
  date. Its `version` is that date, which is the same date an ACES file's
  header carries (`VcdbVersionDate` in 4.2, `VCdbPublicationDate` in 5.0).
  A profile that names a version reports drift when another one is loaded.
  Rows that have ended or been superseded are left out of the build, and a
  release diff ([#435](https://github.com/joshuasprow/nitrovin/issues/435))
  says what changed.
- **The maps are built on the deployer's machines.** Names are matched
  first, then checked against VIN evidence: the deployer's own yard VINs,
  decoded by nitrovin, set beside the yard's own names for the same
  vehicles. A few hundred spine part types against PCdb's terminology is
  a reviewed table. nitrovin ships the builder as code only
  (`cmd/nitrovin-aces`, built like `cmd/nitrovin-epa`) with synthetic test
  tables. The builder never fetches, and nitrovin never ships a row, an
  ID or a crosswalk.
- **One crosswalk, two orientations, both in scope.** The PCdb ↔ spine
  table is written as PCdb entries on the yard's spine, which is what a
  receiver needs, and as yard entries on a PCdb spine, which is what an
  ACES catalog needs. Every vocabulary still maps onto exactly one spine
  (ADR 0010).
- **An ACES file becomes a nitrovin catalog.** The builder converts a
  FULL file and its UPDATE files into a catalog. The catalog's spine is
  PCdb's terminologies, with each position's front, rear, upper or lower
  part folded into the type and its left or right into the fitment's side.
  Its vehicles are the BaseVehicle vocabulary, and its option text is the
  application's attributes, qualifiers and notes verbatim. It runs on an
  instance of its own (see "The ACES catalog" below).
- **Part mappings gain an optional `side`** (an ADR amending ADR 0010
  follows), so PCdb positions that are only left or right map in both
  directions.
- **Licensed files are server-only.** Every vocabulary and profile built
  from ACES data carries the server-only header mark
  ([#440](https://github.com/joshuasprow/nitrovin/issues/440)). `serve`
  keeps it off the file route, the browser and `list`, and translate,
  fit and acceptance still use it.

## Decisions (2026-12-16)

The owner answered the first review's open questions. Each answer is
folded into its section below.

| # | Question | Decision | Where |
| --- | --- | --- | --- |
| 1 | Shape of application conditions | The vocabulary subject `condition`, as proposed. **Follow-up:** an ADR amending ADR 0009 | [Why a new subject](#why-a-new-subject) |
| 2 | Side-only PCdb positions | Part mappings get an optional `side`. **Follow-up:** an ADR amending ADR 0010 | [Position and side](#position-and-side) |
| 3 | Where the builder lives | In nitrovin, code only, as `cmd/nitrovin-aces`. It never fetches | [What nitrovin ships](#what-nitrovin-ships-as-code-only) |
| 4 | Qdb qualifiers with parameters | Always option text | [Qdb](#qdb) |
| 5 | Outbound uniqueness | Two files: inbound, plus a strictly one-to-one outbound | [Many-to-many, unmapped, inbound and outbound](#many-to-many-unmapped-inbound-and-outbound) |
| 6 | Keeping licensed files off a public surface | A header flag makes a file server-only: kept off the file route, the browser and `list`, still used by translate, fit and acceptance. Being built as [#440](https://github.com/joshuasprow/nitrovin/issues/440), before the January demo | [The ground rule](#the-ground-rule-licensed-data-stays-on-the-deployers-instance) |
| 7 | Ended and superseded IDs | Left out of a build | [The rest of PCdb](#the-rest-of-pcdb), [Effective dating](#effective-dating-and-versioning) |
| 8 | Region | The first build is US only | [The entry is the BaseVehicle](#the-entry-is-the-basevehicle) |
| 9 | The ACES-catalog direction (yard parts on a PCdb spine) | In scope now, beside the receiver | [The ACES catalog](#the-aces-catalog-yard-parts-on-a-pcdb-spine) |
| 10 | Licence questions from #424 | Open, pending Auto Care | [Open questions](#open-questions-for-the-owner) |

## What the databases hold

From the 2.0 OpenAPI specs (component schemas `…ClientAPIv2.*ClientModel`).
**Every row of every table** carries `EffectiveDateTime` and `EndDateTime`.
Every table that holds a name also carries `CultureID`.

### VCdb

| Table | Fields | What it is |
| --- | --- | --- |
| `Make`, `Model`, `Year` | `MakeID, MakeName`; `ModelID, ModelName, VehicleTypeID`; `YearID` | Names. A `ModelID` is not scoped to a make |
| `BaseVehicle` | `BaseVehicleID, YearID, MakeID, ModelID` | One year, make and model: the usual vehicle in an ACES application |
| `Vehicle` | `VehicleID, BaseVehicleID, SubModelID, RegionID, PublicationStageID` | A BaseVehicle in one submodel and market |
| `VehicleConfig` | `VehicleConfigID, VehicleID`, and the IDs of bed, body style, brake, drive type, engine, manufacturer body code, spring, steering, transmission and wheelbase configs | A fully configured vehicle |
| `VehicleTo*` (12 tables) | `VehicleID` and one config ID | Which configs a Vehicle comes in, one dimension each |
| `EngineConfig`, `EngineConfig2` | `EngineBaseID` (or `EngineBlockID` + `EngineBoreStrokeID`), `EngineDesignationID, EngineVINID, ValvesID, FuelDeliveryConfigID, AspirationID, CylinderHeadTypeID, FuelTypeID, IgnitionSystemTypeID, EngineMfrID, EngineVersionID, PowerOutputID` | An engine, made of attribute IDs |
| Attribute tables | e.g. `DriveType(DriveTypeID, DriveTypeName)`, `EngineBase(Liter, CC, CID, Cylinders, BlockType, …)`, `BodyType`, `BodyNumDoors`, `SubModel`, `Region`, `EngineVIN(EngineVINName)`, `WheelBase`, … | The values the configs are made of |
| `Equipment*` | | Off-highway equipment, out of scope here |

### PCdb (with PAdb on the same host)

| Table | Fields |
| --- | --- |
| `Parts` | `PartTerminologyID, PartTerminologyName, PartTerminologyDescription` |
| `Positions` | `PositionID, Position` |
| `PartPosition` | `PartPositionID, PartTerminologyID, PositionID`: which positions a terminology takes (`CodeMaster` in 1.x) |
| `PartsSupersession` | `OldPartTerminologyID, NewPartTerminologyID, Note` |
| `Alias`, `PartsToAlias` | other names for a terminology |
| `Categories`, `SubCategories`, `PartCategory` | a two-level grouping |
| `PartsRelationship`, `Use`, `PartsToUse` | related terminologies; uses |
| PAdb (`/api/v5/padb/*`), PIES tables | product attributes for PIES: out of scope (yard search does not use product data) |

### Qdb

| Table | Fields |
| --- | --- |
| `Qualifier` | `QualifierID, QualifierText, ExampleText, QualifierTypeID` |
| `QualifierType` | `QualifierTypeID, QualifierType` |
| `GroupNumber`, `QualifierGroup` | qualifiers grouped by topic |
| `QualifierSupersession` | `OldQualifierID, NewQualifierID, Note` |

### The ACES application

In both XSDs, an `App` has `action` (one character) and `id`. Its vehicle
is one of four forms (`vehicleIdentGroup`):

- `BaseVehicle` with an optional `SubModel`;
- `Years` + `Make`, with `VehicleType` or with `Model` and an optional
  `SubModel`;
- `EquipmentBase`;
- `Mfr` + `EquipmentModel` + `VehicleType`.

Then come up to 36 optional vehicle attributes (`DriveType`,
`EngineBase`, `BodyType`, `SubModel`, `Region`, …), each an `id`. After
them come any number of `Qual` elements (`id`, `param`s with `value` and
`uom`, and a `text`) and `Note`s. The part side follows, in order: `Qty`,
`PartType`, an optional `MfrLabel`, an optional `Position` and `Part`.
ACES 5.0 renames `PartType` to `PartTerminology` and `Part` to
`PartNumber`.

The file header names the reference releases it was built against:
`VcdbVersionDate`, `QdbVersionDate` and `PcdbVersionDate` in 4.2, and
`VCdbPublicationDate`, `QdbPublicationDate` and `PCdbPublicationDate` in
5.0.

### Dates and releases

The API takes three dating parameters:

- `AsOfDate` returns each record "as it existed on the specified date".
- `SinceDate` returns every record modified after a date, in its latest
  state.
- `CultureId` picks the language. IDs do not depend on the language.

Pages hold up to 20,000 rows and are linked from an `X-Pagination`
header. The spec's description lists `AKT` as the default `TimeZone` and
then says the default is UTC, so a client should send `TimeZone=UTC`.
Monthly downloads come as JSON, Access, SQL Server, MySQL or ASCII (#424).
Fitment's loader documents the ASCII layout: pipe-delimited `*.txt`
tables, one per table, with a header row, and dated folder or file names
such as `…_ASCII_20260129`.

## The ground rule: licensed data stays on the deployer's instance

Decided on #425 after the licence reading on #424: nitrovin never holds
or serves licensed ACES IDs, crosswalks included. The design follows from
that.

- **What this repository holds:** the formats, the code that reads the
  licensed tables and writes vocabularies, and synthetic fixtures. It
  holds no row, no ID and no name copied from VCdb, PCdb or Qdb, and no
  crosswalk derived from them.
- **What a deployer holds:** its own downloads and ACES files, the
  vocabularies, spines and catalogs built from them, its curated overrides
  and review tables, and its receiver profiles, all in its private
  repository or on its own instance. Those
  files are Derivative Works (§1), so they stay with its Authorized Users
  (§2.1(iii)).
- **Licensed files stay separable** (§16: everything is deleted when the
  licence ends). Every file built from ACES data sits in one directory,
  loaded by its own `--vocab` path. Nothing else links to those files
  except the receiver profiles that name them. The ACES catalog, its PCdb
  spine and its bridge vocabulary are licensed files too: they live in
  that directory and run on the ACES catalog's own instance. The yard's
  stock rows, its own catalog and its spine never take an ACES ID.
  Deleting the directory and the profiles therefore removes the licensed
  data, and every other file still loads.
- **Licensed files are server-only** (decided;
  [#440](https://github.com/joshuasprow/nitrovin/issues/440), being
  built before the January demo). Every vocabulary and profile built from
  ACES data carries the server-only header mark: the BaseVehicle and
  make-model vocabularies, the condition vocabularies, the PCdb inbound,
  outbound and position vocabularies, the bridge, and the receiver
  profiles. `serve` keeps a marked file off the file route, out of the
  browser's bundle and out of `list`, and `/v1/info` still names it with
  the mark. Translate, fit and acceptance still use it on the server. A
  catalog and stock never leave the server anyway. The builder writes the
  mark on every vocabulary it emits.
- **The mark stops bulk copying, not per-answer disclosure.** A
  translate, fit or acceptance answer still carries individual
  BaseVehicle and terminology IDs. A deployer's instance that loads ACES
  files must therefore still be reachable only by Authorized Users, by
  access control in front of `serve`.
- **The public site** (nitrovin.app and the demo set) has only the
  ACES-shaped receiver on invented IDs, now and later.

## VCdb: a vehicle vocabulary on vPIC

### The entry is the BaseVehicle

The issue's option 2 asks which grain should be an entry. Mapping the
BaseVehicle and leaving everything below it to conditions is
recommended:

- **A BaseVehicle is one year, make and model.** Its vocabulary entry has
  one field, `base_vehicle_id`, and its mappings name the vPIC model it
  covers, with `first` and `last` both set to its year. A model year is
  never an entry field (ADR 0009), so the year sits in the mapping, where
  translation already checks it against a VIN's model year or a request's
  `model_year`.
- **VCdb and vPIC split models differently, and qualifiers already
  handle that.** Where VCdb's model is narrower than vPIC's (a pickup line
  by tonnage), the mapping carries vPIC qualifiers, such as Series values.
  Where it is wider, or the name changed make partway through, the entry
  has several mappings, as the fleet fixture's `Dodge / Ram 1500` already
  does across 2012 and 2013.
- **Vehicle-grain entries would multiply the vocabulary.** An entry per
  `Vehicle` (BaseVehicle × SubModel × Region), or per `VehicleConfig`,
  multiplies the entries by every submodel and configuration, and an ACES
  application names any subset of those dimensions. An entry must be named
  by exactly its vocabulary's fields, so an application that gives a
  BaseVehicle and a DriveType but no SubModel would match no entry. The
  dimensions below the BaseVehicle are conditions instead, in their own
  vocabulary (next section).

```json
{"format":1,"kind":"vocabulary","name":"demo-vcdb-base-vehicles","version":"2026-11-28","data_month":"2026_11","subject":"vehicle","fields":["base_vehicle_id"]}
{"entry":{"base_vehicle_id":"DEMO-BV-2010"},"mappings":[{"model":1938,"first":2010,"last":2010,"qualifiers":{"34":["1500","DS (1500)"]},"origin":"derived"}],"note":"invented id: a 2010 half-ton pickup"}
{"entry":{"base_vehicle_id":"DEMO-BV-2013"},"mappings":[{"model":13620,"first":2013,"last":2013,"origin":"curated"}],"note":"invented id: the same line, under its own make from 2013"}
{"entry":{"base_vehicle_id":"DEMO-BV-0001"},"mappings":[],"note":"invented id: not placed yet"}
```

The example's header has no server-only mark, because #440 has not yet
settled the field. A deployer's build of this file, and of every other
ACES vocabulary in this document, carries the mark in its header.

From the VIN `1D7RV1GT5AS123456`, which decodes to model 1938, 2010,
Series `DS (1500)`, a translation to this vocabulary reaches
`DEMO-BV-2010` and nothing else. The year rules out every other year's
BaseVehicle, and the Series rules out the heavier lines' BaseVehicles.
Where the decode leaves the Series empty, every candidate comes back
`unconfirmed`, which is the honest answer (ADR 0009).

- **Make and model without a BaseVehicle.** An application in the
  `Years` + `Make` + `Model` form names VCdb's make and model IDs. The
  builder writes a second vehicle vocabulary from the same table, with
  fields `["make_id", "model_id"]` and mappings over year ranges. It
  groups a make and model's BaseVehicles and merges consecutive years
  whose mappings agree. Its make-only entries map to a vPIC `make`.
- **Free checks.** `vocab check` reports `model-years` drift for any
  BaseVehicle mapped to a vPIC model in a year outside that model's VIN
  schemas (ADR 0022), and `qualifier` and `model-qualifier` drift for a
  Series value the model never decodes. The existing drift classes
  therefore check the crosswalk.
- **Left out on purpose:** `Equipment*` (off-highway), and `Vehicle` rows
  in a market the deployer does not serve. `Region` is a build filter,
  since North American VCdb covers several countries. **The first build
  is US only** (decided): it keeps the BaseVehicles that have a `Vehicle`
  row in the US region, and its conditions read only US `Vehicle` rows.
  A Canadian or Mexican build later is another file with its own name.
  Rows not in a published `PublicationStage` are also filtered out. The
  stage names are not in the spec, so the filter waits for a licensed
  copy.

## VCdb attributes and Qdb: application conditions

### Why a new subject

An ACES application narrows its BaseVehicle with attribute IDs
(`DriveType id="…"`) and Qdb qualifiers (`Qual id="…"`). In nitrovin terms,
each of those is either a vPIC qualifier (Drive Type `15` = `[2]`) or
words only a person settles: an application's `options` text (ADR 0016).
Mapping a foreign code onto vPIC qualifiers is new. A vocabulary mapping
names exactly one spine entry (ADR 0009), and DriveType "4WD" is not a
make or a model.

Three ways to say it were weighed:

| Option | Cost |
| --- | --- |
| **A vocabulary subject `condition`** (decided; ADR amending 0009 to follow) | A mapping without a spine target: `qualifiers` are required, and `make`, `model` or the year bounds become optional scope. It reuses the header, fields, normalization, unmapped entries, origin, note, case, `list`, drift, and translation from a VIN. It needs an ADR that amends 0009, and schema and reader changes |
| Per-dimension vehicle vocabularies at (BaseVehicle, attribute) grain, e.g. fields `["base_vehicle_id","drive_type_id"]` | No format change. But each attribute map that does not depend on the model is repeated once per BaseVehicle, so a DriveType table of about ten rows becomes one line per BaseVehicle per drive type. It also adds validity ("this BaseVehicle comes in 4WD"), which a VIN already settles |
| A table inside the builder only | No runtime change. But nothing checks its vPIC values against the month, and the feed writer cannot translate a VIN into attribute IDs |

A `condition` vocabulary:

```json
{"format":1,"kind":"vocabulary","name":"demo-vcdb-conditions","version":"2026-11-28","data_month":"2026_11","subject":"condition","fields":["element","id"]}
{"entry":{"element":"DriveType","id":"DEMO-DT-4"},"mappings":[{"qualifiers":{"15":[2]},"origin":"derived"}]}
{"entry":{"element":"EngineBase","id":"DEMO-EB-57"},"mappings":[{"qualifiers":{"13":["5.7"],"9":["8"]},"origin":"derived"}]}
{"entry":{"element":"SubModel","id":"DEMO-SM-3"},"mappings":[{"model":1938,"first":2009,"last":2012,"qualifiers":{"38":["DS1, DS6","DS6"]},"origin":"curated","note":"from yard VINs"}]}
{"entry":{"element":"Region","id":"DEMO-RG-1"},"mappings":[],"note":"a market: vPIC has no element for it, so it stays text"}
```

- **Fields.** `element` is the ACES application element's name
  (`DriveType`, `SubModel`, `EngineBase`, …), so one file covers every VCdb
  attribute and its entries read as the ACES file writes them. Qdb gets a
  file of its own with fields `["qualifier_id"]`.
- **Holds** when the decode satisfies every qualifier and, where the
  mapping names a `model` (or `make`) and years, the decode's model and
  year are in that scope. The scope is what lets SubModel "EX" mean a
  different Trim string on two makes.
- **Unmapped means text.** An entry with `"mappings": []` is a condition
  that only option text can state. A builder converting an application
  writes its name there (on the deployer's instance), and acceptance can
  report it as not carried.
- **Translate** `to` a condition vocabulary works only with a VIN as
  context (`from.vin` or `vin`). It answers the entries any of whose
  mappings hold, and an element the decode leaves empty is `unconfirmed`,
  as it is for vehicles. A translation from a name has no decode, so
  naming a condition vocabulary as `to` there is refused.

### ACES application elements against vPIC elements

From the XSD's element list and the elements in
`pkg/contract/testdata/elements.json`. "Text" means the vPIC element is a
text element, so a qualifier lists the exact strings a decode emits.
`list vpic --where model=… --where element=…` (ADR 0015) gives those
strings for each model.

| ACES element (VCdb table) | vPIC element | Note |
| --- | --- | --- |
| `DriveType` | Drive Type `15` (lookup) | names match closely: a derived map |
| `BodyType` | Body Class `5` (lookup) | many-to-many by name, reviewed |
| `BodyNumDoors` | Doors `14` (text) | |
| `EngineBase` (`Liter`, `Cylinders`) | Displacement (L) `13`, Engine Number of Cylinders `9` (text) | exact strings: model 1938's values include both `2` and `2.0`, so a liter value maps to every spelling |
| `FuelType` | Fuel Type - Primary `24` (lookup) | |
| `Aspiration` | Turbo `135` (lookup) | turbo only; superchargers have no element |
| `ValvesPerEngine`, `CylinderHeadType` | Valve Train Design `62` (lookup) | partial |
| `PowerOutput` | Engine Brake (hp) From/To `71`/`125`, Engine Power (KW) `21` | text ranges: rarely usable |
| `EngineDesignation`, `EngineVersion` | Engine Model `18` (text) | per make, by VIN evidence |
| `EngineMfr` | Engine Manufacturer `146` (text) | |
| `EngineVIN` | none (a VIN character) | stays text (ADR 0016: no VIN-position qualifier); a cross-check in the builder |
| `TransmissionType`, `TransmissionNumSpeeds` | Transmission Style `37` (lookup), Transmission Speeds `63` (text) | |
| `TransmissionControlType`, `TransmissionMfrCode`, `TransElecControlled`, `TransmissionMfr` | none | text |
| `BedType`, `BedLength` | Bed Type `3` (lookup), Bed Length (inches) `49` (text) | |
| `WheelBase` | Wheelbase (inches) From/To `111`/`112`, Wheelbase Type `60` | text |
| `BrakeSystem`, `BrakeABS`, `FrontBrakeType`, `RearBrakeType` | Brake System Type `42` (lookup) | partial |
| `SteeringSystem`, `SteeringType` | none (Steering Location `36` is which side the wheel is on) | text |
| `FrontSpringType`, `RearSpringType`, `MfrBodyCode` | none | text |
| `SubModel` | Trim `38`, Series `34` (text) | per model, by VIN evidence: vPIC's Trim for `1D7RV1GT5AS123456` is `DS1, DS6`, not a submodel name |
| `VehicleType` | Vehicle Type `39` (lookup) | |
| `Region` | none | a build filter, or text |

### Qdb

Qdb holds the conditions VCdb does not: equipment and options
("with towing package"), splits by production date, VIN-position
conditions, and fleet or market use. Most of those have no vPIC element
either [INFERENCE from the table structure and the elements list; a
count needs a licensed copy]. The issue asks how many Qdb qualifiers have
a vPIC element. That can be answered only on a licensed copy, and the
builder's report (below) answers it as its first run.

- **Default: text.** A `Qual`'s `text` becomes the application's option
  text verbatim, and its Qdb entry is unmapped.
- **Curated qualifiers** where a parameter-free qualifier is a vPIC
  condition.
- **A qualifier with parameters always stays text** (decided). Its
  parameters (a value and unit of measure) are written into the option
  text as the application gives them, and its Qdb entry stays unmapped.
  nitrovin matches exactly and runs no rules on parameter values
  (ADR 0009), and an entry keyed by parameter values would need an
  invented field per parameter.
- **Supersession** (`QualifierSupersession`) is resolved by the builder,
  as PCdb's is (below).

## PCdb: a part vocabulary on the declared spine

### Grain

The builder writes two part vocabularies from one table:

- **`…-pcdb-parts`**, fields `["part_terminology_id"]`. Each terminology
  maps to every spine entry it covers, whatever the position: a coarse
  rotor terminology maps to the front and the rear rotor. This answers
  whether a part type has a name in PCdb's terms at all (#427's
  `unmapped-part`).
- **`…-pcdb-positions`**, fields `["part_terminology_id", "position_id"]`.
  One entry per pair in `PartPosition`, each mapped to the spine entries
  that pair narrows to (rotor + front → `brake-rotor-front`), with a
  `side` where the position has one (fender + front left → `fender`,
  side `left`). The ACES application's `Position` comes from here.

Both are ordinary part vocabularies on one declared spine. No new kind is
needed, and the one-spine-per-vocabulary rule (ADR 0010) holds.

### Which spine

| Deployment | Spine | Orientation |
| --- | --- | --- |
| **Scoring yard stock for an ACES receiver** (#418's case) | the yard's own spine (an interchange catalog's part types, or the demo spine) | PCdb entries on the yard spine. A part code translates to the spine and then to PCdb in one crossing |
| **Loading an ACES file as the fitment catalog** (in scope, decided) | a PCdb spine of terminology IDs, with each position's front, rear, upper or lower part folded into the ID | yard part types as a part vocabulary on the PCdb spine, the bridge ADR 0010 describes |

Both orientations come from one reviewed table of (terminology, position,
spine id, side) rows. The builder writes both. The catalog orientation
is designed in full in
[The ACES catalog](#the-aces-catalog-yard-parts-on-a-pcdb-spine).

### Many-to-many, unmapped, inbound and outbound

- **Unmapped needs no sentinel.** The issue cites a commercial precedent
  that marks terminologies it cannot place with an "unmapped" value.
  nitrovin already has that: `"mappings": []` translates as `unmapped`,
  never `unknown` (ADR 0009). There is still no "never maps" state; the
  `note` says why.
- **One to many is normal.** A coarse terminology maps to several spine
  entries, and a coarse spine entry to several terminologies.
- **Outbound needs exactly one.** A feed sends one terminology per part,
  but translating from a spine entry to `…-pcdb-parts` can answer
  several. The builder therefore writes an outbound vocabulary in which
  each spine entry is reached from exactly one entry. It checks that at
  build time, so acceptance never has to choose. The inbound vocabulary,
  which holds every terminology that means the spine entry, stays for
  translating a receiver's or supplier's IDs in. A profile names the
  outbound one.
- **Two files, decided.** Inbound (`…-pcdb-parts`) and outbound
  (`…-pcdb-parts-out`) are separate vocabularies, and the outbound one is
  strictly one-to-one: each spine entry (and side) is reached from
  exactly one entry, and each entry maps to exactly one spine entry. The
  builder refuses to write an outbound vocabulary that breaks either
  rule. No "preferred" mapping field is added. The positions vocabulary
  gets the same split (`…-pcdb-positions` and `…-pcdb-positions-out`).

### Position and side

PCdb positions mix what nitrovin keeps in two places:

- front, rear, upper, lower, inner and outer are in the spine's part
  types (ADR 0010, ADR 0016);
- left and right are the fitment's `side` (ADR 0016), the stock row's
  `side`, and #427's row field `side`.

A pair such as (fender, front left) on a spine whose fender has no side in
its id cannot be expressed today, because a part mapping has no condition
on side.

**Decided: part mappings get an optional `side`** (`left`, `right`,
`both`). **Follow-up:** an ADR amending ADR 0010, then the schema,
reader, translate and every surface's docs.

- **Holds** when the part's side matches: a request's `side`, a
  fitment's key, or a stock row's `side`. An unknown side keeps the
  mapping and reports `unconfirmed: ["side"]`, as an unknown qualifier
  does (ADR 0009).
- **From a spine entry without a side**, translating to a positions
  vocabulary answers each side's entry, and a request that gives a side
  keeps that side's entries and those for `both`.
- **Why it is not the position qualifier ADR 0010 rejected:** that
  would have been a new concept for nitrovin to interpret. Side is
  already one of nitrovin's own concepts: it is in the fitment key, on
  stock rows and in profiles.
- **It serves both orientations.** A receiver's `(fender, front left)`
  maps to `fender` with side `left`. On a PCdb spine, a yard spine whose
  ids carry the side (`fender-lf`) maps to the PCdb type with side
  `left`.

Rejected: a spine that carries side as two entries (fender-left and
fender-right). Interchange catalogs keep one part type and put the side
on the part. Also rejected: a feed writer that picks the position from
the row's side, which is a rule outside nitrovin applied to licensed
position names.

**The position table.** Both orientations read one small reviewed table
from the deployer's PCdb: each `PositionID` split into its axis (the
side-free position with the same front, rear, upper, lower, inner or
outer words, when PCdb has one) and its side (`left`, `right`, `both`
or none). The builder proposes each row by name and a person confirms it,
since the names are PCdb's.

### The rest of PCdb

- **Supersession** is resolved at build time. A build holds the current
  terminologies as of its date. The builder maps an inbound file's
  superseded ID through `PartsSupersession` when it converts that file,
  much as a catalog's author resolves retired-number chains (ADR 0016).
  Keeping superseded IDs as entries would make a translation to PCdb
  answer an old ID and its successor together.
- **Alias, Category, SubCategory** feed the builder's name matching and
  its review sheet. They are never entries, since the spine is flat
  (ADR 0010).
- **Ended terminologies** are left out of a build too (decided). An
  inbound file that still names one is reported, not translated.
- **PartsRelationship, Use, PAdb and PIES** are out of scope.

## The ACES catalog: yard parts on a PCdb spine

In scope (decided). A deployer that holds an ACES file, such as a
supplier's or a parts network's applications, loads it as a nitrovin
catalog (ADR 0016, ADR 0017). Fit then answers from it: from a yard VIN,
the file's parts with their option text; from a yard part type or code,
through a bridge vocabulary. The receiver direction is unchanged.

### The files

The builder's `catalog` subcommand writes three files into the licensed
directory:

| File | Kind | Holds |
| --- | --- | --- |
| `…-pcdb-spine` | `spine` | every current terminology, and every (terminology, axis) pair `PartPosition` allows, as IDs. Names are optional (ADR 0010), and a deployer may include PCdb's on its own instance |
| `…-aces-catalog` | `catalog` | `spine` = the PCdb spine, `vehicles` = the BaseVehicle vocabulary, `release` = the last applied file's `EffectiveDate`, `version` = the builder's |
| `…-yard-on-pcdb` | `vocabulary` (part) | the yard's part types (and, composed at build time, its part codes) mapped onto the PCdb spine, with `side` where the yard's type carries one, marked server-only (#440) |

The PCdb spine holds licensed IDs too. #440 marks vocabularies and
profiles, so the spine needs the same mark (or must be kept off the file
route some other way) before an ACES catalog instance admits a guest
(open question 2). The catalog also loads the BaseVehicle vocabulary it
names. The condition vocabularies are inputs to the converter, not to
the catalog.

### Spine IDs: the type carries the axis, the key carries the side

ADR 0016 puts front and rear in the part type and left and right in the
fitment's side. A PCdb position mixes both, so the converter splits it
using the position table (above):

| Application | Spine ID (type) | Side |
| --- | --- | --- |
| terminology `DEMO-PT-0104`, no position | `DEMO-PT-0104` | none |
| terminology `DEMO-PT-0104`, position Front (`DEMO-POS-F`) | `DEMO-PT-0104/DEMO-POS-F` | none |
| terminology `DEMO-PT-0201`, position Front Left (axis Front, side left) | `DEMO-PT-0201/DEMO-POS-F` | `left` |
| terminology `DEMO-PT-0301`, position Left (no axis) | `DEMO-PT-0301` | `left` |

- **The format.** An ID is `<terminology>` or `<terminology>/<position>`,
  minted by the builder from IDs only. Spine IDs are opaque to nitrovin,
  so this needs no format change. The `/` keeps the parts readable in a
  review.
- **Why not one ID per terminology,** with every position in option text?
  A request for front rotors would then return rear rotors too, with only
  words to tell them apart. ADR 0016 rejects that.

### From an application to catalog lines

| ACES | Catalog |
| --- | --- |
| `BaseVehicle` | the application's `vehicle`: `{"base_vehicle_id": "…"}`. `first` and `last` are omitted, since the BaseVehicle fixes the year |
| `Years` + `Make` + `Model` | one application per BaseVehicle the deployer's VCdb lists for that make, model and those years |
| `Years` + `Make` (+ `VehicleType`) | every BaseVehicle of the make in those years, keeping only models of that `VehicleTypeID` when one is given |
| `EquipmentBase`, `Mfr` + `EquipmentModel` | skipped and counted in the report: off-highway is out of scope |
| `SubModel` and the other vehicle attributes | option text, always. Also `qualifiers`, from the condition vocabulary, where the entry's mapping holds with no scope, or its scope covers every vPIC model the BaseVehicle maps to. Anything else stays text only |
| `Qual` | option text: its `text`, with its parameters as written. A parameter-free qualifier with a curated mapping also adds its `qualifiers`. One with parameters never does (decided) |
| `Note`, `MfrLabel` | option text, verbatim |
| `Qty` | option text when it is not 1 (`Qty 2`) |
| `PartType` / `PartTerminology` + `Position` | the fitment's `type` and `side`, as in the table above. A superseded terminology goes to its successor through `PartsSupersession` (decided: the build holds current IDs only) |
| `Part` / `PartNumber` | the fitment's `number`, verbatim. A catalog built from several brands' files prefixes every number with its brand ID (`<brand>:<part>`), chosen once per catalog, since a deployment loads one catalog |
| `DisplayOrder`, assets | dropped |
| `action="D"` | removes that application `id`, as given by earlier files |
| `validate="no"` | kept, and counted in the report |

- **Option text** joins the application's words in the XSD's element
  order, separated by `; `. The words are attribute names from the
  deployer's VCdb, `Qual` text and notes. They are licensed and stay on
  the instance. The same inputs give the same bytes.
- **Applications that come out the same are merged.** Two ACES
  applications for one part can become the same vehicle, options and
  qualifiers once converted, and the catalog refuses duplicates
  (ADR 0016).
- **Redirects and retired numbers:** ACES has neither, so the catalog has
  none. A deployer with part-number supersessions from elsewhere can add
  `retired` lines.
- **No `filed_under` at first.** The yard's codes reach the catalog
  through the bridge vocabulary instead (below).

### Submissions, releases and drift

- **FULL and UPDATE.** The converter takes one FULL file and the UPDATE
  files after it, applies their adds and deletes in order, and writes the
  whole catalog. A catalog loads once, so a new UPDATE means a rebuild and
  a restart (or a recompile, ADR 0021).
- **The reference releases.** The converter compares the file header's
  `VcdbVersionDate`, `QdbVersionDate` and `PcdbVersionDate` (or 5.0's
  `…PublicationDate`) with the versions of the deployer's builds, and
  reports when they differ.
- **What refuses and what drifts.** A terminology the deployer's PCdb
  lacks would be a fault (a part type the spine lacks), which would
  refuse the whole catalog. The converter therefore skips that
  application and reports it. A BaseVehicle the vocabulary lacks
  (ended, or newer than the deployer's VCdb) or lists unmapped is written
  as it stands, and is served as `vehicle` drift (ADR 0017). That drift
  shows when a supplier's file is stale against the deployer's VCdb.
  Qualifier values from the condition vocabulary are checked as usual
  (`qualifier`, `model-qualifier`).
- **Scale.** ACES files run to millions of applications [INFERENCE], so
  the converter streams the XML and sorts in a temporary directory, as
  `vocab compile` does. The compiled catalog has been measured at
  2.1 million applications (ADR 0024).

### The bridge and the answers

- **The bridge** is a part vocabulary on the PCdb spine. Its entries are
  the yard's spine IDs (fields `["part_type"]`), and it can also take the
  yard's part codes, composed through the yard's code vocabulary at build
  time, since a translation never chains across spines (ADR 0010). It is
  built from the same reviewed table as the receiver's inbound vocabulary,
  turned around. With `side` on part mappings, `fender-lf` maps to the
  PCdb fender type with side `left`.
- **Fit** on the ACES instance:
  - from a VIN, or a BaseVehicle entry with `model_year`, its part types
    (PCdb spine IDs) with counts;
  - with `part` as a bridge entry, the candidates for the yard's part
    type, each with its option text and its qualifiers checked against
    the VIN (`unconfirmed` where the decode is empty);
  - `related`, the BaseVehicles that share a number.
- **Stock.** A yard stock file loads beside the catalog, and its rows
  match by VIN. That answers which of the file's parts fit the vehicles
  in the yard. Shelf rows name numbers of the deployer's own catalog, not
  this one, so they stay on the yard's instance.

### One catalog per deployment

nitrovin loads at most one catalog (ADR 0016, ADR 0017). A deployer that
already serves its interchange catalog therefore runs the ACES catalog
on an instance of its own: another `serve`, or a second `Translator` in
Go, where two can coexist in one process. That also keeps the licensed
files separable (§16) and behind their own access control. Lifting the
one-catalog rule would mean fit answers that name their catalog, which
amends ADRs 0016, 0017 and 0018. Nothing needs that yet (open
question 3).

## Effective dating and versioning

### What the dates mean

`EffectiveDateTime` and `EndDateTime` are when Auto Care published and
retired a row. They describe the database, not the vehicle: a BaseVehicle
with an end date has left VCdb. `AsOfDate` gives the database's state on a
day, and a monthly download is one such state. An ACES file says which
state it was built against in its header.

### Recommendation: one file per as-of date

- **A build is one as-of date**: the download's date, or the API's
  `AsOfDate`. It holds the rows in effect on that date and nothing else.
- **`version` is the as-of date** (`2026-11-28`), so it compares directly
  with an ACES header's `VcdbVersionDate` / `VCdbPublicationDate`. The
  header's `data_month` records the vPIC month the build was made
  against, as every vocabulary's does. The version does not repeat the
  month, as `cmd/nitrovin-epa`'s does (`2026-11-03+2026_10`), because a
  profile pins the version and would otherwise drift every vPIC month.
- **Ended and superseded rows are left out** (decided). A build holds
  current IDs only. A superseded ID in an inbound file is resolved to its
  successor at conversion, and an ended one is reported.
- **Two clocks, two signals.**
  - A new vPIC month is measured by drift, automatically: an ID the month
    lacks, a qualifier value it never decodes, a model-years overlap.
  - A new VCdb or PCdb release is a new version. A profile written
    against the old version reports drift (#427: a named version other
    than the one loaded is drift, never a fault), so the owner sees that
    the receiver's reference release has moved.
- **Rebuild when either clock moves.** The builder lists the rows that
  changed with `SinceDate` or by diffing two downloads: new BaseVehicles
  at a model-year rollover, ended ones, new terminologies. That list
  becomes the review queue. Derived mappings are recomputed and curated
  overrides are carried over. The release diff
  ([#435](https://github.com/joshuasprow/nitrovin/issues/435)) shows
  what changed between two versions of one vocabulary.
- **During a transition**, while a receiver still takes files against the
  previous release, the deployer loads both versions under two names
  (`…-base-vehicles` and `…-base-vehicles-prev`). Names share one
  namespace, so this needs no new concept.

### Rejected: dated mappings in one file

Each mapping would carry effective and end dates, and every request would
take an `as_of` date. That is a new concept on every surface (nitrovin
has model years, not calendar validity), and a new request parameter. It
answers a question that loading the matching release already answers: a
receiver validates against its current release, or against a named
earlier one. Loading each release as a file is also how nitrovin already
treats catalog releases and data months.

## Building the maps on a licensed copy

### Vehicles: VCdb → vPIC

Inputs:

- the deployer's VCdb download;
- the pinned nitrovin, for vPIC: `list vpic`, its year filter, model
  values, and decode;
- VIN evidence from the deployer's own yard: a yard stock file or export
  in which each vehicle has a VIN and the yard's own year, make and model
  names;
- the deployer's curated overrides, a vehicle vocabulary file as
  `cmd/nitrovin-epa` takes.

Steps:

1. **Makes by name.** VCdb's make name against vPIC's make names, after
   nitrovin's normalization (`vocab.Normalize`). Curated aliases cover
   the rest. There are few makes, so the unmatched ones are a short
   review.
2. **Models by name, per make and year.** For each BaseVehicle, VCdb's
   model name is compared with the models `list vpic --where make=…
   --where year=…` returns (ADR 0022). An exact match after normalization
   is a `derived` mapping. Anything else goes to evidence.
3. **VIN evidence.** Each yard VIN is decoded to a vPIC model, model year
   and the values of Series, Trim, Drive Type, Displacement and Body
   Class. The yard's name for the same vehicle is matched to VCdb's names,
   which gives candidate BaseVehicles. Counting (vPIC model, year,
   BaseVehicle) over the yard's VINs turns each pair into evidence. A pair
   that is frequent and unique becomes a mapping. Where one vPIC model
   spreads over several BaseVehicles (one vPIC pickup line, several VCdb
   tonnage lines), the decoded Series or Trim values seen under each
   BaseVehicle become its qualifiers, narrowed to the model's values
   (ADR 0015), as `cmd/nitrovin-epa/qualify.go` narrows EPA's.
4. **Conditions.** Attribute tables that do not depend on the model are
   matched by name or value against vPIC attribute names or model values:
   DriveType against Drive Type's names, liters against every spelling of
   Displacement. SubModel and engine designation are scoped per model
   from the VIN evidence, as in step 3.
5. **Report and review.** The builder writes findings as JSON lines in
   the shape `vocab check` uses. They list BaseVehicles with no mapping,
   ambiguous ones, mappings backed by little evidence, and the count of
   Qdb qualifiers that have a vPIC element. A person turns findings into
   curated overrides. Entries left unplaced are written unmapped, with a
   note.
6. **Check.** `nitrovin vocab check` against the month the instance runs
   gates the build in the deployer's CI, as `TestDemoCheck` gates the demo
   set.

The VIN evidence never leaves the deployer: it is the deployer's own
stock.

### Parts: PCdb → the declared spine

A few hundred spine part types against PCdb's much larger terminology
needs a person:

1. **Candidates by name.** Each spine entry's name is compared with
   terminology names and aliases, normalized, then ranked within PCdb's
   category and subcategory.
2. **Evidence from the deployer's own records**, where it has any:
   listings or feeds that already paired one of its part types with a
   terminology by hand.
3. **A review sheet** (CSV) of spine entry, candidate terminologies,
   positions and evidence. The person keeps or rejects candidates and
   picks the one outbound terminology. The finished sheet is the curated
   table.
4. **Writing and checking.** The builder writes the inbound, outbound
   and position vocabularies and refuses an outbound vocabulary that
   reaches any spine entry from two entries.

### What nitrovin ships, as code only

- **`cmd/nitrovin-aces`** (decided: in nitrovin, code only), an offline
  vocabulary builder beside `cmd/nitrovin-epa`, with subcommands
  `vehicles`, `conditions`, `parts`, `catalog` and `report`:
  - `catalog` reads ACES 4.1, 4.2 and 5.0 XML (a FULL file and its
    UPDATE files) and writes the PCdb spine, the catalog and the bridge
    (see "The ACES catalog"). It checks structure, not a vendored XSD.
  - It reads the ASCII download (pipe-delimited, header row checked
    against the columns named in the public 2.0 spec, case-insensitive
    file names, dated prefixes allowed) and the 2.0 API's JSON pages.
  - It treats every ID as an opaque string, so real integer IDs and the
    fixtures' `DEMO-…` IDs read the same way.
  - It never fetches (decided). The deployer downloads with its own
    token, so no credential and no Auto Care endpoint appears in
    nitrovin's code path.
  - Every vocabulary it writes carries the server-only mark (#440).
  - Same inputs give the same bytes.
- **Tests** on synthetic tables only (below), golden outputs, and a guard
  test.
- **Documentation** in `docs/vocabularies.md`: how to build and load
  ACES vocabularies on a licensed instance, and the licence rules above.

nitrovin never ships an ID, a crosswalk, an Auto Care XSD (the XSDs say
"(c) … Auto Care Association, All rights reserved"), a sample ACES file
with real IDs (aceslint's sample stays out), or a fetcher.

## Synthetic fixture plan

- **The ID rule.** Every ACES-shaped ID is non-numeric and starts with
  `DEMO-` and a table tag: `DEMO-BV-…`, `DEMO-PT-…`, `DEMO-POS-…`,
  `DEMO-DT-…`, `DEMO-EB-…`, `DEMO-SM-…`, `DEMO-Q-…`. Real VCdb, PCdb and
  Qdb IDs are integers in the 2.0 schemas, so no fixture ID can equal a
  real one. That matches what the seed data in flight for
  [#431](https://github.com/joshuasprow/nitrovin/issues/431) already
  writes (`DEMO-BV-1001`, `DEMO-PT-0101`), with entry fields
  `base_vehicle_id` and `part_terminology_id`.
- **The name rule.** Vehicle names are vPIC's own, which are public.
  Part terminology, position and qualifier wording is invented in plain
  words ("Front", "w/ demo package"), never copied from PCdb or Qdb, and
  never taken from the public slides cited on #425.
- **The guard.** A test fails when any ID under the ACES fixtures lacks
  the `DEMO-` prefix, so a pasted real row cannot pass CI.

| Fixture | Holds | Exercises |
| --- | --- | --- |
| `cmd/nitrovin-aces/testdata/vcdb/` | ASCII tables `Make, Model, Year, BaseVehicle, SubModel, Region, Vehicle, DriveType, VehicleToDriveType, EngineBase, EngineConfig, VehicleToEngineConfig`, about 30 BaseVehicles around the demo set's models | name matches, a renamed spelling (`F150` / `F-150`), a model split by tonnage, a make change across 2012/2013, an ended row, a non-published stage, a second region |
| `cmd/nitrovin-aces/testdata/pcdb/`, `…/qdb/` | `Parts, Positions, PartPosition, PartsSupersession, Alias, Categories, SubCategories, PartCategory`; `Qualifier, QualifierType, QualifierSupersession` | coarse and fine terminologies, a side-only position, a superseded terminology, a qualifier with and without a vPIC element, a parameterized qualifier |
| `cmd/nitrovin-aces/testdata/yard.jsonl` | a yard stock file of invented VINs that decode on the pinned month, each with yard names | VIN evidence, an ambiguous model settled by Series |
| `cmd/nitrovin-aces/testdata/review.csv` | a filled part review sheet | curated parts, the outbound one-to-one check |
| `testdata/vocab/aces/` | the builder's golden outputs: `aces-base-vehicles`, `aces-make-models`, `aces-conditions`, `aces-qualifiers`, `aces-parts`, `aces-parts-out`, `aces-positions` on `testdata/vocab`'s spine | `vocab check` clean on the pinned month; translate from a VIN to BaseVehicle, conditions and parts; drift fixtures for a stale Series and an out-of-years BaseVehicle |
| `pkg/ui/demo/demo-aces-*` (#431, in flight) and its seed profile (#427, in flight) | the ACES-shaped receiver on the demo set | #428's end-to-end score of the Demo Yard |
| `cmd/nitrovin-aces/testdata/positions.csv` | a filled position table | axis and side split: a side-only position, a front-left position, a position naming both sides |
| `testdata/aces/demo.xml`, `demo-update.xml` | a small ACES 4.2-shaped FULL file and an UPDATE after it, built from the fixtures, IDs `DEMO-…`, two brands | the `catalog` converter: BaseVehicle and Years + Make + Model applications, an equipment application skipped, a parameterized `Qual`, a superseded terminology, a terminology the PCdb lacks (skipped), an ended BaseVehicle (served as drift), a `D` action, duplicate applications merged, brand prefixes. Checked structurally, not against a vendored XSD |
| `testdata/vocab/aces/catalog/` | the converter's golden outputs: `aces-pcdb-spine`, `aces-catalog`, `aces-yard-on-pcdb` | `vocab check` with the BaseVehicle vocabulary gives exactly the expected `vehicle` drift; `vocab compile` succeeds; fit from a VIN and from a bridge entry with a side |

The issue's done-when needs the fixtures loaded, `vocab check` passing,
and a synthetic receiver scoring the showcase end to end. Those land with
the builder's PR and #428, not with this document.

## An ACES receiver profile

The profile format is in flight on #427. Its header names a vehicle and a
part vocabulary, each by name and the version it was written against, and
its lines are rules (`required`, `one-of`, `placeholder`,
`unmapped-vehicle`, `unmapped-part`, `not-carried`). A real ACES receiver
on a licensed instance, in that shape, with an invented partner:

```json
{"format":1,"kind":"profile","name":"aces-receiver","version":"2026.12","note":"an ACES receiver: BaseVehicle and part terminology","vehicles":{"name":"acme-vcdb-base-vehicles","version":"2026-11-28"},"parts":{"name":"acme-pcdb-parts-out","version":"2026-11-28"}}
{"rule":"one-of","fields":["vin","interchange"],"field":"vin","reason":"no-vehicle","fix":"Give the donor vehicle's VIN, or the part's interchange number."}
{"rule":"unmapped-vehicle","field":"vin","reason":"no-base-vehicle","fix":"Place the vehicle's model in the BaseVehicle vocabulary."}
{"rule":"unmapped-part","field":"part_code","reason":"no-part-terminology","fix":"Map the part code to a part terminology in the review sheet."}
{"rule":"required","field":"side","part_types":["fender","door-front","mirror"],"reason":"no-position","fix":"Say which side the part is from: the receiver needs its position."}
{"rule":"required","field":"price","reason":"no-price","fix":"Give the part a list price."}
{"rule":"not-carried","field":"grade","reason":"grade-dropped","fix":"The receiver drops grades: state condition in the description."}
```

- **Versions are the reference release.** The `version` on each reference
  is the VCdb or PCdb as-of date. Loading a newer build reports drift on
  the profile, so the owner learns that the receiver's reference release
  has moved before parts stop being accepted.
- **Where it lives.** This file and the vocabularies it names are in the
  deployer's private repository, carry the server-only mark (#440), and
  are loaded only on its access-controlled instance. The public seed
  profile (#427) has the same shape on the demo set's invented
  vocabularies, and says it is invented.
- **What #427 may need later** (additive, not for v1):
  - an optional `conditions` reference list, for a receiver that wants
    SubModel or engine IDs from the VIN;
  - an `ambiguous-vehicle` reason, for a VIN that reaches two or more
    BaseVehicles with its Series unconfirmed; #428 decides whether that is
    `unknown` or dropped;
  - side-only positions, which `side` on part mappings (decided) lets
    the positions vocabulary answer.
- **The acceptance answer** (#428) shows each row translated into the
  partner's vocabularies, so it carries BaseVehicle and terminology IDs.
  On a licensed instance it may go only to Authorized Users, and never
  into a public demo or a shared export.

## Seam check for #419, #422 and #423

The issue asks whether search may assume that vPIC and one part spine are
the only spines. Against this design:

- **Vehicles: yes.** VCdb is a vocabulary on vPIC, not a spine, and the
  vehicle spine cannot be declared (ADR 0010).
- **Parts: no.** A receiver deployment keeps one part spine, with PCdb as
  a vocabulary on it. But the ACES catalog is in scope (decided), and its
  instance has a PCdb spine beside the yard's, with spine IDs that hold a
  `/`. Locations, parse and match rules must therefore name the spine
  they mean, as part requests already do (`part.spine`), never assume
  there is only one, and treat spine IDs as opaque.
- **Side** becomes a condition on part mappings (decided). Code that
  translates parts should pass the row's or request's side through.
- **Condition vocabularies** are a third subject. Code that switches on
  `subject` should treat an unknown subject as unsupported, not as a part.

## What nitrovin changes

| Change | Kind of change | Decision and follow-up | Needed for |
| --- | --- | --- | --- |
| BaseVehicle and make-model vehicle vocabularies | none: existing kind | this document | receiver, catalog |
| PCdb part vocabularies (inbound, strict one-to-one outbound, positions) on the declared spine | none: existing kind | this document; decision 5 | receiver |
| Server-only header mark | format addition | decision 6; [#440](https://github.com/joshuasprow/nitrovin/issues/440), before the January demo; the PCdb spine needs it too | receiver, catalog |
| `cmd/nitrovin-aces` builder (`vehicles`, `conditions`, `parts`, `catalog`, `report`) and synthetic tables | new command, code only, never fetches | decision 3; build ticket | receiver, catalog |
| Vocabulary subject `condition` | format 1 addition: schema, reader, translate, list, drift, every surface's docs | decision 1; **follow-up ADR amending ADR 0009** | catalog qualifiers, fuller applications |
| Optional `side` on part mappings | format 1 addition | decision 2; **follow-up ADR amending ADR 0010** | side-only positions in both directions |
| PCdb spine, ACES catalog and bridge | none: existing kinds | decision 9; this document | catalog |
| Profile `conditions` and `ambiguous-vehicle` | profile addition | #427 / #428 | later |
| Docs: building and loading ACES files under a licence | docs | with the builder | receiver, catalog |

## Open questions for the owner

Questions 1 to 9 of the first review are decided (see
[Decisions](#decisions-2026-12-16)). Its question 10 stays open as
question 1 below, and the ACES catalog's design raises three more:

1. **Licence points still open on #424, pending Auto Care,** that bear
   on the build:
    - the software-provider agreement, before any hosted or multi-tenant
      service touches licensed data;
    - whether an answer that holds only names counts as a Derivative
      Work;
    - what the Digital Hub's "sample data" holds, and whether its terms
      allow a fixture.
2. **Does #440's mark cover spines?** The PCdb spine holds licensed IDs,
   and #440 names vocabularies and profiles only.
3. **Is a separate instance acceptable for the ACES catalog?** It is
   needed while a deployment loads one catalog, or else the one-catalog
   rule (ADR 0016, ADR 0017) would be lifted. The recommendation is a
   separate instance.
4. **Should several brands be numbered with a brand prefix?** When
   several brands' ACES files make one catalog, the recommendation is to
   prefix each number with its brand ID. The alternative is one catalog
   per brand, each on its own instance.
