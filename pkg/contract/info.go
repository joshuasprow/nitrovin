package contract

import (
	"cmp"
	"encoding/hex"
	"fmt"
	"slices"
	"time"

	"github.com/joshuasprow/nitrovin-data/pkg/artifact"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// DataSourceEmbedded is Info.DataSource for the artifact built into the
// binary.
const DataSourceEmbedded = "embedded"

// Info describes the loaded build and data: GET /v1/info, `nitrovin info`,
// nitrovin_info.
type Info struct {
	DecoderVersion string `json:"decoder_version"`
	DataMonth      string `json:"data_month"`
	// ArtifactHash is "<algorithm>:<hex>" of the loaded artifact, the
	// algorithm being the artifact format's.
	ArtifactHash string `json:"artifact_hash"`
	// DataSource is DataSourceEmbedded, or the absolute path of the
	// artifact loaded with --data, NITROVIN_DATA or nitrovin_open.
	DataSource string   `json:"data_source"`
	Elements   Elements `json:"elements"`
	// Vocabularies are the files loaded beside the data with --vocab,
	// NITROVIN_VOCAB or nitrovin.NewTranslator, in load order; empty, never
	// null, when there are none.
	Vocabularies []VocabularyFile `json:"vocabularies"`
}

// VocabularyFile is one loaded vocabulary, extension set, declared spine
// or catalog in Info, with its drift against the data month (ADR 0011,
// ADR 0017).
type VocabularyFile struct {
	Name string `json:"name"`
	// Kind is "vocabulary", "extension-set", "spine", "catalog", "stock" or
	// "profile".
	Kind    string `json:"kind"`
	Version string `json:"version"`
	// ServerOnly is true for a file its header marks server-only (#440):
	// it answers on this nitrovin and is never published, listed or sent
	// to a browser; and for a catalog that is marked, or whose spine,
	// vehicle or filed-under vocabulary is (#443), which list refuses.
	// false (absent) for every other file.
	ServerOnly bool `json:"server_only,omitempty"`
	// Release is a catalog's publisher's release, or a shelf stock
	// source's catalog release; "" (absent) when it gives none and for
	// every other kind.
	Release string `json:"release,omitempty"`
	// FiledUnder is a catalog's filed-under part vocabulary (ADR 0024);
	// "" (absent) when it names none and for every other kind.
	FiledUnder string `json:"filed_under,omitempty"`
	// Spine and Vehicles are a catalog's declared spine and its vehicle
	// vocabulary, or "vpic" (vocab.Reserved): Vehicles names the vehicle
	// fields list of the catalog takes (ADR 0018). "" (absent) for every
	// other kind.
	Spine    string `json:"spine,omitempty"`
	Vehicles string `json:"vehicles,omitempty"`
	// Blake3 is the hex blake3 hash of the file's bytes; for a compiled
	// catalog, the hash its header records, of its bytes with the hash's
	// own 32 zero (ADR 0021).
	Blake3 string `json:"blake3"`
	// Path is where the file was loaded from: an absolute path for --vocab
	// and NITROVIN_VOCAB, "embedded:" and its path in the nitrovin
	// repository for a file of the seed built into the binary (`serve
	// --seed`, ui.Seed), the name given to vocab.Read otherwise.
	Path string `json:"path"`
	// Drift counts the file's drift findings by kind ("make", "model",
	// "qualifier", "extension", "model-years", "vehicle", "redirect",
	// "model-qualifier", "orphan", "personal-field", "filed-under",
	// "unfiled", "vocabulary-version"), only the kinds it has,
	// in that order; empty when the file agrees with the data month. A
	// compiled catalog's are those its compiling measured, against
	// Compiled.DriftMonth, but for its "vehicle" drift, measured at load.
	Drift []DriftCount `json:"drift"`
	// CatalogCounts are a catalog's, nil (absent) for every other kind.
	*CatalogCounts
	// Compiled is a compiled catalog's record of its compiling, nil
	// (absent) for every JSON Lines file.
	Compiled *CompiledCatalog `json:"compiled,omitempty"`
	// StockCounts are a stock source's, nil (absent) for every other kind.
	*StockCounts
}

// StockCounts describe a stock source (ADR 0019): what it holds, its
// catalog when a shelf, its label, and the order its header declares of
// its rows' fields; for a stock file, its time, how many rows it has and
// its latest reload (ADR 0029); for a connector (ADR 0020), how it is read, its
// relation, its status as its latest connection found it and its rows'
// time as its latest reading of them all found it. Never a DSN, host or
// user.
type StockCounts struct {
	Source  string `json:"source"`
	Catalog string `json:"catalog,omitempty"`
	// Label is the words a page uses for the source, as its header's
	// label gives them, a file's or a connector's; absent when the
	// header has none.
	Label string `json:"label,omitempty"`
	// Fields are the names its header declares, in the order every
	// row's fields are answered in; absent when it declares none.
	Fields []string `json:"fields,omitempty"`
	// Pin is what its header pins of Fields (#404): one or two names,
	// the first held at a print's leading edge, the second at its
	// trailing edge; absent when it pins none.
	Pin []string `json:"pin,omitempty"`
	// AsOf is a stock file's time; for a connector, whose rows carry
	// their own, the oldest of them its latest reading of every row found
	// (stock.Health's AsOf: a scoreboard of the whole source), absent
	// before one and when its rows carry none. Rows is a stock file's,
	// absent for a connector, whose rows are read at request time.
	AsOf string `json:"as_of,omitempty"`
	Rows *int   `json:"rows,omitempty"`
	// Connector is "postgres" and Relation the relation its rows are
	// read from, for a connector; absent for a stock file.
	Connector string `json:"connector,omitempty"`
	Relation  string `json:"relation,omitempty"`
	// Status is a connector's: StockUnchecked before its first lookup
	// connects, then StockAvailable, or StockUnavailable with Reason.
	Status string `json:"status,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Reload is the latest reload of a stock file (ADR 0029): nil
	// (absent) for one served as it loaded, never read again, and for a
	// connector. The file's Version, Blake3, Release, Drift, Label,
	// Fields, Pin, AsOf and Rows are those of the file served, whatever
	// Reload says.
	Reload *StockReload `json:"reload,omitempty"`
}

// StockReload is what the latest reading again of a stock file came to
// (ADR 0029).
type StockReload struct {
	// Outcome is ReloadSwapped, ReloadUnchanged or ReloadRefused.
	Outcome string `json:"outcome"`
	// At is when it was read, in UTC to the second.
	At time.Time `json:"at"`
	// Reason is why a file was refused: its first fault, and how many
	// follow it, or why it could not be read. "" (absent) otherwise.
	Reason string `json:"reason,omitempty"`
}

// The outcomes of a stock file's reload.
const (
	// ReloadSwapped: the file read is served, in place of the one before.
	ReloadSwapped = "swapped"
	// ReloadUnchanged: the file read is the one served, byte for byte.
	ReloadUnchanged = "unchanged"
	// ReloadRefused: the file read has a fault, or could not be read; the
	// one before is still served.
	ReloadRefused = "refused"
)

// CompiledCatalog is what a compiled catalog records of its compiling
// (ADR 0021).
type CompiledCatalog struct {
	// Format is its compiled format version.
	Format int `json:"format"`
	// SourceBlake3 is the hex blake3 hash of the JSON Lines catalog it was
	// compiled from.
	SourceBlake3 string `json:"source_blake3"`
	// Writer is the nitrovin version that compiled it.
	Writer string `json:"writer"`
	// DriftMonth is the data month its drift was measured against when it
	// was compiled: the month of its Drift counts but its vehicle drift,
	// which is measured at load against the vehicle vocabulary loaded.
	DriftMonth string `json:"drift_month"`
	// DriftMonthDiffers is true when DriftMonth is not the loaded data
	// month: the counts may be out of date, and `nitrovin vocab check`
	// measures them again.
	DriftMonthDiffers bool `json:"drift_month_differs"`
	// LinksDiffer is true when its spine or vehicle vocabulary, as loaded,
	// is not the file it was compiled against (another blake3): its
	// vehicle drift is measured against the one loaded, and `nitrovin vocab
	// check` checks the rest again.
	LinksDiffer bool `json:"links_differ"`
	// SkippedDrift are the drift kinds its compiling did not measure,
	// because the month it had could not (ADR 0023): none from `nitrovin
	// vocab compile`, model-years and model-qualifier from a compile in a
	// browser. `nitrovin vocab check` measures them all.
	SkippedDrift []string `json:"skipped_drift"`
}

// StockUnchecked is the status of a connector in Info before its first
// lookup: it connects then, never at load.
const StockUnchecked = "unchecked"

// CatalogCounts are how many fitments, applications, redirects and
// retired numbers a catalog holds (ADR 0017), and how many (entry,
// fitment) pairs its fitments are filed under (ADR 0024).
type CatalogCounts struct {
	Fitments     int `json:"fitments"`
	Applications int `json:"applications"`
	Redirects    int `json:"redirects"`
	Retired      int `json:"retired"`
	Filings      int `json:"filings"`
}

// DriftCount is how many drift findings of one kind a file has, with the
// first few as examples.
type DriftCount struct {
	Kind     string         `json:"kind"`
	Count    int            `json:"count"`
	Examples []DriftExample `json:"examples"`
}

// MaxDriftExamples is the most examples a DriftCount carries.
const MaxDriftExamples = 3

// DriftExample is one drift finding: its line in the file and what drifted.
type DriftExample struct {
	Line   int    `json:"line"`
	Detail string `json:"detail"`
}

// driftKinds orders a file's DriftCounts.
var driftKinds = []vocab.DriftKind{vocab.DriftMake, vocab.DriftModel, vocab.DriftQualifier, vocab.DriftExtension, vocab.DriftModelYears, vocab.DriftVehicle, vocab.DriftRedirect, vocab.DriftModelQualifier, vocab.DriftOrphan, vocab.DriftPersonal, vocab.DriftFiledUnder, vocab.DriftUnfiled, vocab.DriftVocabularyVersion}

// DriftCounts counts the findings of drift about the file loaded from
// path by kind, keeping the first MaxDriftExamples of each: what Info
// says of the file, and what the pages show of it.
func DriftCounts(path string, drift []vocab.Finding) []DriftCount {
	out := []DriftCount{}
	for _, kind := range driftKinds {
		c := DriftCount{Kind: string(kind), Examples: []DriftExample{}}
		for _, d := range drift {
			if d.File != path || d.Drift != kind {
				continue
			}
			c.Count++
			if len(c.Examples) < MaxDriftExamples {
				c.Examples = append(c.Examples, DriftExample{Line: d.Line, Detail: d.Detail})
			}
		}
		if c.Count > 0 {
			out = append(out, c)
		}
	}
	return out
}

// Element is one public element of a data month.
type Element struct {
	ElementID   int32        `json:"element_id"`
	Variable    string       `json:"variable"`
	Code        string       `json:"code"`
	GroupName   Null[string] `json:"group_name"`
	DataType    string       `json:"data_type"`
	MultiValued bool         `json:"multi_valued"`
}

// Elements is a data month's public elements in ascending ElementID.
type Elements []Element

// Index is the position of element id in es, or -1.
func (es Elements) Index(id int32) int {
	if i, ok := slices.BinarySearchFunc(es, id, func(e Element, id int32) int { return cmp.Compare(e.ElementID, id) }); ok {
		return i
	}
	return -1
}

// Find returns element id.
func (es Elements) Find(id int32) (Element, bool) {
	if i := es.Index(id); i >= 0 {
		return es[i], true
	}
	return Element{}, false
}

// NewInfo describes artifact a loaded from source (DataSourceEmbedded or an
// absolute path) by decoder version version.
func NewInfo(a *artifact.Artifact, source, version string) (Info, error) {
	elements, err := PublicElements(a)
	if err != nil {
		return Info{}, err
	}
	h := a.Hash()
	return Info{
		DecoderVersion: version,
		DataMonth:      a.Month(),
		ArtifactHash:   "blake3:" + hex.EncodeToString(h[:]),
		DataSource:     source,
		Elements:       elements,
		Vocabularies:   []VocabularyFile{},
	}, nil
}

// PublicElements reads the data month's public elements from the
// artifact's element table: those spvindecode can output, with a non-empty
// Decode and not private (spvindecode.sql's projection, W11).
func PublicElements(a *artifact.Artifact) (Elements, error) {
	t := a.Table("element")
	if t == nil {
		return nil, fmt.Errorf("artifact %s has no element table", a.Month())
	}
	ids := t.Int32s("id")
	name, code, group := t.Strings("name"), t.Strings("code"), t.Strings("groupname")
	dataType, decode, private := t.Strings("datatype"), t.Strings("decode"), t.Bools("isprivate")
	var es Elements
	for i, id := range ids {
		if d, _ := decode.At(i); d == "" {
			continue
		}
		if p, _ := private.At(i); p {
			continue
		}
		e := Element{ElementID: id, MultiValued: MultiValued(id)}
		var ok [3]bool
		e.Variable, ok[0] = name.At(i)
		e.Code, ok[1] = code.At(i)
		e.DataType, ok[2] = dataType.At(i)
		if ok != [3]bool{true, true, true} {
			return nil, fmt.Errorf("public element %d lacks a name, code or data type", id)
		}
		e.GroupName.V, e.GroupName.Valid = group.At(i)
		es = append(es, e)
	}
	if !slices.IsSortedFunc(es, func(a, b Element) int { return cmp.Compare(a.ElementID, b.ElementID) }) {
		return nil, fmt.Errorf("artifact %s: element table is not in id order", a.Month())
	}
	return es, nil
}

// MultiValued reports whether element id can resolve to several attributes
// for one VIN: the elements spvindecode_core exempts from its per-element
// dedup (DedupExempt), plus Other Battery Info (1), which its Vehicle Specs
// step alone never counts as held, so a Vehicle Specs row can repeat an
// element 1 a pattern already set (#165). Package decoder's Vehicle Specs
// step reads it from here. It is the procedure's, not the data's; the data
// month decides which of them are public (2026_10: all but 186).
func MultiValued(id int32) bool {
	return id == 1 || DedupExempt(id)
}

// DedupExempt reports whether spvindecode_core's per-element dedup keeps
// every item of element id (spvindecode_core.sql:193), which package
// decoder's dedup reads from here.
func DedupExempt(id int32) bool {
	switch id {
	case 114, 121, 129, 150, 154, 155, 169, 186:
		return true
	}
	return false
}
