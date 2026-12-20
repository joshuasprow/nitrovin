package contract

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/joshuasprow/nitrovin/pkg/stock"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// Acceptance limits from docs/api/README.md.
const (
	// DefaultAcceptanceLimit is how many rows an acceptance with no limit
	// answers.
	DefaultAcceptanceLimit = 100
	// MaxAcceptanceLimit caps an acceptance's limit.
	MaxAcceptanceLimit = 1000
	// MaxAcceptanceRows caps the rows one request gives inline; a larger
	// inventory is a stock source, scored a page at a time.
	MaxAcceptanceRows = 100_000
	// MaxAcceptancePrice is the highest price a row may give, in cents:
	// $10,000,000.00, far above any part's list price. A higher one is the
	// row's problem. It keeps every sum within an int64 for 9.2 billion
	// rows, any inline batch or stock file.
	MaxAcceptancePrice Dollars = 1_000_000_000
)

// The verdicts of one row for one profile.
const (
	// VerdictAccepted: no rule of the profile drops the row, and every one
	// could be decided.
	VerdictAccepted = "accepted"
	// VerdictDropped: a rule of the profile drops the row.
	VerdictDropped = "dropped"
	// VerdictUnknown: no rule drops the row, and one could not be decided
	// for it.
	VerdictUnknown = "unknown"
)

// Why a profile's rule is undecided for a row.
const (
	// UndecidedNoField: an unmapped rule's row names nothing to reach its
	// vehicle or its part by.
	UndecidedNoField = "no-field"
	// UndecidedNoPartType: a rule scoped to part types, on a row whose
	// part types on the profile's spine are unknown.
	UndecidedNoPartType = "no-part-type"
	// UndecidedNoRoute: an unmapped rule's field is in no vocabulary the
	// request names, or in one on another spine than the profile's.
	UndecidedNoRoute = "no-route"
	// UndecidedNoDecode: an unmapped-vehicle rule's row names its vehicle
	// without a VIN, and reaches the profile's vehicle vocabulary only
	// through mappings, its entry's own or the profile's, whose
	// qualifiers only a decode checks (#452).
	UndecidedNoDecode = "no-decode"
)

// The kinds of an acceptance's source: the request's own rows, or a
// loaded stock source's kind (stock.KindFile, stock.KindLive).
const AcceptanceRows = "rows"

// AcceptanceCannotList is the reason served for a stock source that
// cannot list its rows: a Go stock.Source that is no stock.Lister.
const AcceptanceCannotList = "this source cannot list its rows yet"

// acceptanceChunk is how many rows an acceptance reads, decodes and
// scores at a time: a stock source's are never held whole, and a page's
// VINs are at most one POST /v1/decode for a browser's DecodeBatch.
const acceptanceChunk = MaxBatch

// acceptanceMemo is about how many bytes an acceptance keeps across its
// pages (#472, #474): each VIN it has decoded, the vehicles they and the
// catalog's vehicles are, and what those reach. A distinct VIN is decoded
// once and a vehicle reached once per vehicle vocabulary, however many
// rows carry them, until the memo passes this; then it keeps the page at
// hand's alone and starts again. What a request holds grows with its
// distinct VINs and vehicles up to this bound, never with its rows.
const acceptanceMemo = 16 << 20

// AcceptanceRequest is one acceptance request, the same on every surface
// (#428): rows, given inline or read from loaded stock sources, scored
// against partner profiles.
type AcceptanceRequest struct {
	// Rows are the request's own rows; nil gives none, and an empty
	// slice is an empty batch.
	Rows []AcceptanceRow
	// Stock names loaded stock sources whose rows are scored after Rows.
	Stock []string
	// Profiles name the profiles to score against; nil scores every
	// loaded profile, by name.
	Profiles []string
	// Vocabularies name, by row field, the loaded file whose entries the
	// rows' values of that field are: for part_code and interchange a
	// part vocabulary of one field, for vehicle a vehicle vocabulary.
	Vocabularies map[string]string
	// Unpriced declares that Rows carry no price: their dollars are
	// absent, and no rule on price is scored for them.
	Unpriced bool
	// Holds is what Rows are, as a stock source's header says it (ADR
	// 0019): "" or stock.Shelf, parts judged by every rule; stock.Yard,
	// vehicles, judged by the rules about the vehicle alone and unpriced,
	// as a yard source's rows are. A stock source's rows sent again as
	// Rows, with its Holds and Unpriced, score as the source scored them,
	// but for a vehicle the source names itself (its own decode, or a
	// catalog vehicle where no VIN decodes), which no row field carries.
	// A request with no Rows gives no Holds: a stock source's rows hold
	// what its header says.
	Holds stock.Holds
	// Limit is how many rows of the answer, 0 to MaxAcceptanceLimit;
	// absent means DefaultAcceptanceLimit. The scoreboard is always whole.
	Limit Null[int32]
	// After is the Next of the page before; "" for the first.
	After string
	// Now is the clock the rows' VINs are decoded at; zero reads the wall
	// clock once.
	Now time.Time
	// Each, when set, is handed every row's result as it is scored, in
	// the answer's order, instead of a page of them in Rows: one pass over
	// the rows gives the scoreboard and every row's verdicts, holding
	// none of them (a Go caller's alone; no surface sets it). An error it
	// returns stops the scoring with that error. A stock source that
	// fails part way is taken back out of the answer, its Sources entry
	// saying so, but the rows of it Each saw are not taken back: a caller
	// that keeps them drops a source's rows when its status is not
	// available. With Each set, Rows of the answer is empty and Next
	// absent.
	Each func(AcceptanceRowResult) error `json:"-"`
}

// AcceptanceRow is one row as a request gives it: its fields, of
// vocab.RowFields, by name. A field whose value is "" is absent.
type AcceptanceRow struct {
	Fields map[string]string
	// Problems are what reading the row found wrong: a row that is no
	// object, or a field that is neither a string nor a number, which is
	// then absent. ParseAcceptanceRequest sets them; a row is scored
	// whatever they are.
	Problems []AcceptanceProblem
}

// AcceptanceProblem is something wrong with one row, reported with it
// rather than refusing the request: Pointer is into the row, "" for the
// row itself.
type AcceptanceProblem struct {
	Pointer string `json:"pointer"`
	Detail  string `json:"detail"`
}

// acceptanceFields are AcceptanceRequest's properties.
var acceptanceFields = []string{"rows", "stock", "profiles", "vocabularies", "unpriced", "holds", "limit", "after", "now"}

// AcceptanceVocabularyFields are the row fields a request may name the
// vocabulary of.
var AcceptanceVocabularyFields = []string{"part_code", "interchange", "vehicle"}

// Validate checks r against the request rules a Go caller can break. The
// error is a *Problem.
func (r AcceptanceRequest) Validate() error {
	if p := r.validate(); p != nil {
		return p
	}
	return nil
}

func (r AcceptanceRequest) validate() *Problem {
	if r.Rows == nil && len(r.Stock) == 0 {
		return NewProblem(InvalidRequest, "", "the request names no rows: give rows, or stock naming a loaded stock source")
	}
	if len(r.Rows) > MaxAcceptanceRows {
		return NewProblem(TooLarge, "/rows", fmt.Sprintf("%d rows; the limit is %d: score a larger inventory as a stock source", len(r.Rows), MaxAcceptanceRows))
	}
	for i, row := range r.Rows {
		for _, k := range slices.Sorted(maps.Keys(row.Fields)) {
			if !slices.Contains(vocab.RowFields, k) {
				return NewProblem(InvalidRequest, "/rows/"+strconv.Itoa(i)+"/"+pointerToken(k), fmt.Sprintf("unknown field %q: a row's fields are %s", k, strings.Join(vocab.RowFields, ", ")))
			}
		}
	}
	if p := distinctNames(r.Stock, "/stock", "a stock source"); p != nil {
		return p
	}
	switch {
	case r.Holds != "" && r.Holds != stock.Shelf && r.Holds != stock.Yard:
		return NewProblem(InvalidRequest, "/holds", fmt.Sprintf("holds is %q or %q, not %q", stock.Shelf, stock.Yard, r.Holds))
	case r.Holds != "" && r.Rows == nil:
		return NewProblem(InvalidRequest, "/holds", "holds says what rows are, and the request gives no rows: a stock source's rows hold what its header says")
	}
	if r.Profiles != nil && len(r.Profiles) == 0 {
		return NewProblem(InvalidRequest, "/profiles", "profiles names one or more profiles; leave it out to score every loaded one")
	}
	if p := distinctNames(r.Profiles, "/profiles", "a profile"); p != nil {
		return p
	}
	for _, k := range slices.Sorted(maps.Keys(r.Vocabularies)) {
		ptr := "/vocabularies/" + pointerToken(k)
		switch {
		case !slices.Contains(AcceptanceVocabularyFields, k):
			return NewProblem(InvalidRequest, ptr, "a vocabulary is named for part_code, interchange or vehicle alone")
		case r.Vocabularies[k] == "":
			return NewProblem(InvalidRequest, ptr, "a vocabulary's name is not empty")
		}
	}
	if r.Limit.Valid && (r.Limit.V < 0 || r.Limit.V > MaxAcceptanceLimit) {
		return NewProblem(InvalidRequest, "/limit", fmt.Sprintf("limit must be an integer from 0 to %d", MaxAcceptanceLimit))
	}
	return checkNow(r.Now, "/now")
}

// distinctNames refuses, at ptr, an empty name or one given twice.
func distinctNames(names []string, ptr, what string) *Problem {
	for i, n := range names {
		at := ptr + "/" + strconv.Itoa(i)
		if n == "" {
			return NewProblem(InvalidRequest, at, what+"'s name is not empty")
		}
		if slices.Index(names, n) < i {
			return NewProblem(InvalidRequest, at, fmt.Sprintf("%q is named twice", n))
		}
	}
	return nil
}

// pointerToken escapes a JSON Pointer reference token (RFC 6901).
func pointerToken(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

// ParseAcceptanceRequest parses one acceptance request object: an
// AcceptanceRequest of decode.schema.json. Unknown fields are refused, a
// row's among them; a row that is no object, or a field of one that is
// neither a string nor a number, is the row's problem. The error is a
// *Problem.
func ParseAcceptanceRequest(data []byte) (AcceptanceRequest, error) {
	if !json.Valid(data) {
		return AcceptanceRequest{}, NewProblem(MalformedJSON, "", "the request is not JSON")
	}
	fields, p := objectFields(data, "", "a request", acceptanceFields)
	if p != nil {
		return AcceptanceRequest{}, p
	}
	r, p := readAcceptance(fields)
	if p != nil {
		return AcceptanceRequest{}, p
	}
	return r, nil
}

// readAcceptance reads an acceptance request's fields, unknown ones
// already refused.
func readAcceptance(fields map[string]json.RawMessage) (AcceptanceRequest, *Problem) {
	var r AcceptanceRequest
	if raw, ok := fields["rows"]; ok {
		var items []json.RawMessage
		if firstByte(raw) != '[' || json.Unmarshal(raw, &items) != nil {
			return r, NewProblem(InvalidRequest, "/rows", "rows must be an array of objects")
		}
		if len(items) > MaxAcceptanceRows {
			return r, NewProblem(TooLarge, "/rows", fmt.Sprintf("%d rows; the limit is %d: score a larger inventory as a stock source", len(items), MaxAcceptanceRows))
		}
		r.Rows = make([]AcceptanceRow, len(items))
		for i, item := range items {
			row, p := readAcceptanceRow(item, "/rows/"+strconv.Itoa(i))
			if p != nil {
				return r, p
			}
			r.Rows[i] = row
		}
	}
	var p *Problem
	if r.Stock, p = stringArray(fields, "stock", false); p != nil {
		return r, p
	}
	if r.Profiles, p = stringArray(fields, "profiles", true); p != nil {
		return r, p
	}
	if raw, ok := fields["vocabularies"]; ok {
		values, p := objectFields(raw, "/vocabularies", "vocabularies", nil)
		if p != nil {
			return r, p
		}
		r.Vocabularies = make(map[string]string, len(values))
		for _, k := range slices.Sorted(maps.Keys(values)) {
			var v string
			if !jsonString(values[k], &v) {
				return r, NewProblem(InvalidRequest, "/vocabularies/"+pointerToken(k), "a vocabulary is named by a string")
			}
			r.Vocabularies[k] = v
		}
	}
	if raw, ok := fields["unpriced"]; ok {
		if json.Unmarshal(raw, &r.Unpriced) != nil {
			return r, NewProblem(InvalidRequest, "/unpriced", "unpriced must be true or false")
		}
	}
	if raw, ok := fields["holds"]; ok {
		var s string
		if !jsonString(raw, &s) {
			return r, NewProblem(InvalidRequest, "/holds", "holds must be a string")
		}
		r.Holds = stock.Holds(s)
	}
	if raw, ok := fields["limit"]; ok {
		n, ok := jsonInt32(raw)
		if !ok || n < 0 || n > MaxAcceptanceLimit {
			return r, NewProblem(InvalidRequest, "/limit", fmt.Sprintf("limit must be an integer from 0 to %d", MaxAcceptanceLimit))
		}
		r.Limit = Value(n)
	}
	if raw, ok := fields["after"]; ok {
		if !jsonString(raw, &r.After) {
			return r, NewProblem(InvalidRequest, "/after", "after must be a string")
		}
	}
	if raw, ok := fields["now"]; ok {
		var s string
		if !jsonString(raw, &s) {
			return r, NewProblem(InvalidRequest, "/now", "now must be a string")
		}
		t, err := ParseNow(s)
		if err != nil {
			return r, NewProblem(InvalidRequest, "/now", err.Error())
		}
		r.Now = t
	}
	return r, r.validate()
}

// stringArray reads fields[name], when present, as an array of strings,
// empty when empty is true.
func stringArray(fields map[string]json.RawMessage, name string, empty bool) ([]string, *Problem) {
	raw, ok := fields[name]
	if !ok {
		return nil, nil
	}
	var items []json.RawMessage
	if firstByte(raw) != '[' || json.Unmarshal(raw, &items) != nil || !empty && len(items) == 0 {
		what := "a non-empty array"
		if empty {
			what = "an array"
		}
		return nil, NewProblem(InvalidRequest, "/"+name, name+" must be "+what+" of strings")
	}
	out := make([]string, len(items))
	for i, item := range items {
		if !jsonString(item, &out[i]) {
			return nil, NewProblem(InvalidRequest, "/"+name+"/"+strconv.Itoa(i), name+" must be an array of strings")
		}
	}
	return out, nil
}

// readAcceptanceRow reads one row at ptr: an object of the row fields,
// each a string or a number (its literal), trimmed of white space; null,
// or a string of white space, is absent. A member outside the row fields
// refuses the request; anything else wrong is the row's problem.
func readAcceptanceRow(raw json.RawMessage, ptr string) (AcceptanceRow, *Problem) {
	row := AcceptanceRow{Fields: map[string]string{}}
	if firstByte(raw) != '{' {
		row.Problems = []AcceptanceProblem{{Pointer: "", Detail: "a row is a JSON object of its fields"}}
		return row, nil
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return row, NewProblem(InvalidRequest, ptr, err.Error())
	}
	if p := unknownField(members, ptr, vocab.RowFields); p != nil {
		return row, p
	}
	for _, k := range vocab.RowFields {
		if v, ok := members[k]; ok {
			if s, problem := fieldValue(v, k); problem != "" {
				row.Problems = append(row.Problems, AcceptanceProblem{Pointer: "/" + k, Detail: problem})
			} else if s != "" {
				row.Fields[k] = s
			}
		}
	}
	return row, nil
}

// fieldValue is a row field's value, raw, as a string: a string trimmed of
// white space, a number's literal, "" for null; else problem says why it
// is none.
func fieldValue(raw json.RawMessage, name string) (s, problem string) {
	switch c := firstByte(raw); {
	case c == '"':
		raw = bytes.TrimSpace(raw)
		if b := raw[1 : len(raw)-1]; bytes.IndexByte(b, '\\') < 0 && utf8.Valid(b) {
			return strings.TrimSpace(string(b)), "" // a string as it is written: no escape to decode
		}
		_ = json.Unmarshal(raw, &s)
		return strings.TrimSpace(s), ""
	case c == '-' || c >= '0' && c <= '9':
		return string(raw), ""
	case c == 'n':
		return "", ""
	}
	return "", name + " is a string or a number"
}

// Acceptance is the answer to an AcceptanceRequest (#428): for each
// profile its scoreboard, whole; for each row of the page, its verdict
// for every profile; and what every number was computed from.
type Acceptance struct {
	// Profiles are in the request's order, else by name.
	Profiles []AcceptanceProfile `json:"profiles"`
	// Sources are the request's rows, then each stock source named, in
	// order.
	Sources []AcceptanceSource `json:"sources"`
	// Rows is the page: rows in source order, then row order.
	Rows []AcceptanceRowResult `json:"rows"`
	// Total is how many rows were scored.
	Total int `json:"total"`
	// Next is the After of the next page; absent on the last, and with
	// limit 0.
	Next string `json:"next,omitempty"`
	// Vocabularies are the files the scoring read, profiles among them,
	// each at its version, by name: the same wherever the files were
	// loaded, a browser or a server.
	Vocabularies   []FileVersion `json:"vocabularies"`
	Now            time.Time     `json:"now"`
	DataMonth      string        `json:"data_month"`
	DecoderVersion string        `json:"decoder_version"`
}

// AcceptanceSource is one source of an acceptance's rows: the request's
// own (kind rows), or a stock source (file or live) with its version, the
// time its rows are as of, and whether it could be read.
type AcceptanceSource struct {
	Kind      string `json:"kind"`
	Name      string `json:"name,omitempty"`
	Version   string `json:"version,omitempty"`
	AsOf      string `json:"as_of,omitempty"`
	Connector string `json:"connector,omitempty"`
	Relation  string `json:"relation,omitempty"`
	// Priced is false for a source that declares its rows carry no price,
	// or a stock source that holds a yard: its dollars are absent, and no rule on price is scored for it.
	Priced bool `json:"priced"`
	// Rows is how many of its rows were scored.
	Rows   int    `json:"rows"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

// AcceptanceProfile is one profile's scoreboard over every row scored.
type AcceptanceProfile struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Note    string `json:"note,omitempty"`
	// Vocabularies are the files the profile speaks, as loaded: vpic's
	// version is the data month.
	Vocabularies AcceptanceSpeaks `json:"vocabularies"`
	// Parts counts the rows by verdict.
	Parts AcceptanceCounts `json:"parts"`
	// Dollars sums the priced sources' rows' list prices by verdict;
	// absent when no source of the request is priced.
	Dollars *AcceptanceDollars `json:"dollars,omitempty"`
	// Reviewed are the accepted rows that rest on reviewed mappings alone;
	// nil for a profile with no unmapped-* rule, whose rows cross no
	// mapping, so there is nothing to review.
	Reviewed *AcceptanceReviewed `json:"reviewed,omitempty"`
	// Reasons are the drop reasons that dropped a row, ranked by dollars,
	// then parts, then the profile's order. A dropped row counts once,
	// under its primary reason, the first of its rules in the profile's
	// order to drop it, so their parts sum to Parts.Dropped and their
	// dollars to Dollars.Dropped; its other reasons count under Also.
	Reasons []AcceptanceReason `json:"reasons"`
	// Undecided are the rules that left a row unknown, counted and ranked
	// as Reasons are, over the unknown rows.
	Undecided []AcceptanceReason `json:"undecided"`
	// NotCarried are the fields the partner drops from the rows it
	// accepts, in the profile's order: how many accepted rows had each.
	NotCarried []AcceptanceNotCarried `json:"not_carried"`
	// Sources break Parts and Dollars down by source, in the answer's
	// Sources order.
	Sources []AcceptanceProfileSource `json:"sources"`
}

// AcceptanceSpeaks are the vehicle and part files a profile speaks.
type AcceptanceSpeaks struct {
	Vehicles FileVersion `json:"vehicles"`
	Parts    FileVersion `json:"parts"`
}

// AcceptanceCounts counts rows: every one scored, and by verdict.
type AcceptanceCounts struct {
	Total    int `json:"total"`
	Accepted int `json:"accepted"`
	Dropped  int `json:"dropped"`
	Unknown  int `json:"unknown"`
}

// AcceptanceDollars sums list prices as AcceptanceCounts counts rows.
type AcceptanceDollars struct {
	Total    Dollars `json:"total"`
	Accepted Dollars `json:"accepted"`
	Dropped  Dollars `json:"dropped"`
	Unknown  Dollars `json:"unknown"`
}

// Dollars is an amount of list price in hundredths (cents), summed
// exactly. It marshals as a JSON number with two decimals: 1234.50.
type Dollars int64

// MarshalJSON writes d with two decimals.
func (d Dollars) MarshalJSON() ([]byte, error) {
	sign := ""
	if d < 0 {
		sign, d = "-", -d
	}
	return fmt.Appendf(nil, "%s%d.%02d", sign, d/100, d%100), nil
}

// UnmarshalJSON reads a JSON number with at most two decimals.
func (d *Dollars) UnmarshalJSON(b []byte) error {
	r, ok := new(big.Rat).SetString(string(b))
	if !ok {
		return fmt.Errorf("dollars: %s is not a number", b)
	}
	c := new(big.Rat).Mul(r, big.NewRat(100, 1))
	if !c.IsInt() || !c.Num().IsInt64() {
		return fmt.Errorf("dollars: %s is not a whole number of cents", b)
	}
	*d = Dollars(c.Num().Int64())
	return nil
}

// AcceptanceReviewed are the accepted rows that rest on reviewed mappings
// alone (#500): every mapping the profile's unmapped-vehicle and
// unmapped-part rules crossed for the row has origin curated, set by a
// person (GLOSSARY "Reviewer"). A row that crossed no mapping counts.
// Dollars is absent when no source is priced. A profile with no
// unmapped-* rule has none: its rows cross no mapping.
type AcceptanceReviewed struct {
	Parts   int      `json:"parts"`
	Dollars *Dollars `json:"dollars,omitempty"`
}

// AcceptanceReason is one rule of a profile, with the rows it counts for:
// Parts and Dollars where it is a row's primary reason, Also where it is
// another of the row's.
type AcceptanceReason struct {
	Reason string `json:"reason"`
	// Rule is the rule's kind (vocab.RuleKind): what a caller tells a
	// fix in the yard's own records (required, one-of, placeholder) from
	// one in a list the partner keeps (unmapped-*) by.
	Rule    string         `json:"rule"`
	Field   string         `json:"field"`
	Fix     string         `json:"fix"`
	Parts   int            `json:"parts"`
	Dollars *Dollars       `json:"dollars,omitempty"`
	Also    AcceptanceAlso `json:"also"`
}

// AcceptanceAlso is what a reason also blocks: rows counted under another
// reason first, never summed into a total.
type AcceptanceAlso struct {
	Parts   int      `json:"parts"`
	Dollars *Dollars `json:"dollars,omitempty"`
}

// AcceptanceNotCarried is a not-carried rule: the field the partner drops,
// and how many accepted rows had it.
type AcceptanceNotCarried struct {
	Reason string `json:"reason"`
	Field  string `json:"field"`
	Fix    string `json:"fix"`
	Parts  int    `json:"parts"`
}

// AcceptanceProfileSource is a profile's counts over one source's rows.
type AcceptanceProfileSource struct {
	Kind  string           `json:"kind"`
	Name  string           `json:"name,omitempty"`
	Parts AcceptanceCounts `json:"parts"`
	// Dollars is absent for an unpriced source.
	Dollars *AcceptanceDollars `json:"dollars,omitempty"`
	// NotScored are the reasons of the profile's rules the source's rows
	// are not scored by, in the profile's order: its rules on price for an
	// unpriced source; for a yard source, every rule but those about the
	// vehicle alone (vehicleRule).
	NotScored []string `json:"not_scored,omitempty"`
}

// AcceptanceRowResult is one row of the page: where it is from, its fields
// as read, its problems, and its verdict for each profile.
type AcceptanceRowResult struct {
	// Source is a stock source's name; absent for the request's own rows.
	Source string `json:"source,omitempty"`
	// Row is the row's index in its source, from 0: in the request's rows,
	// /rows/<row>.
	Row int `json:"row"`
	// ID is a stock row's own id.
	ID     string            `json:"id,omitempty"`
	Fields map[string]string `json:"fields"`
	// Vehicle and Year are a stock row's catalog vehicle, its entry of
	// the catalog's vehicle vocabulary by field, and its model year, when
	// it names them; absent for the request's own rows.
	Vehicle  map[string]string   `json:"vehicle,omitempty"`
	Year     *int                `json:"year,omitempty"`
	Problems []AcceptanceProblem `json:"problems,omitempty"`
	// Verdicts are in the answer's Profiles order.
	Verdicts []AcceptanceVerdict `json:"verdicts"`
	// Decoded is the vehicle the row's vehicle rules read by its decode,
	// its VIN's or a yard row's own, which wins over its catalog vehicle
	// and its vehicle field; nil for a row with neither, or a VIN that
	// decodes to no make or model. Rows that decode alike share one. A Go
	// caller's alone, as Each is: no surface carries it.
	Decoded *AcceptanceDecoded `json:"-"`
	// SourceDecoded marks a stock row whose vehicle is its source's own
	// decode, which wins over its VIN's (a yard's decoded columns): a
	// request's rows carry no such decode. A Go caller's alone.
	SourceDecoded bool `json:"-"`
}

// AcceptanceDecoded is a decoded vehicle in words: its vPIC make and
// model by the data month's names ("" for none), and its model year (0
// for none).
type AcceptanceDecoded struct {
	Make, Model string
	Year        int
}

// AcceptanceVerdict is one row's verdict for one profile, the rules that
// decided it, and the row translated into the vocabularies the profile
// speaks.
type AcceptanceVerdict struct {
	Profile string `json:"profile"`
	Verdict string `json:"verdict"`
	// Dollars is what the row counts for in the profile's dollars: its
	// list price, or 0 for a placeholder price or none; absent for an
	// unpriced source.
	Dollars *Dollars `json:"dollars,omitempty"`
	// Reasons are the rules that drop the row, in the profile's order:
	// the first is its primary reason.
	Reasons []AcceptanceRuleHit `json:"reasons"`
	// Undecided are the rules that could not be decided for the row.
	Undecided []AcceptanceRuleHit `json:"undecided"`
	// NotCarried are the row's fields the partner drops, in the profile's
	// order.
	NotCarried []string `json:"not_carried"`
	// Vehicle and Part are the row in the profile's vehicle vocabulary
	// (or vPIC) and part vocabulary (or spine).
	Vehicle AcceptanceNames `json:"vehicle"`
	Part    AcceptanceNames `json:"part"`
}

// AcceptanceRuleHit is one rule of a row's verdict: its reason, the field
// to fix and the fix; Why says why an undecided rule was not decided.
type AcceptanceRuleHit struct {
	Reason string `json:"reason"`
	Field  string `json:"field"`
	Fix    string `json:"fix"`
	Why    string `json:"why,omitempty"`
}

// AcceptanceNames are what a row is called in one file a profile speaks:
// a vocabulary's entries, or a spine's (vPIC's included). Neither when it
// reaches nothing there.
type AcceptanceNames struct {
	Entries []map[string]string `json:"entries,omitempty"`
	Spine   []SpineEntry        `json:"spine,omitempty"`
}

// acceptanceCursorKind tags an acceptance's cursor.
const acceptanceCursorKind = "acceptance"

func encodeAcceptanceCursor(n int) string {
	b, _ := json.Marshal([]any{acceptanceCursorKind, n})
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeAcceptanceCursor(after string) (int, *Problem) {
	if after == "" {
		return 0, nil
	}
	refuse := NewProblem(InvalidRequest, "/after", fmt.Sprintf("%q is not a cursor of an acceptance's rows", after))
	b, err := base64.RawURLEncoding.DecodeString(after)
	if err != nil {
		return 0, refuse
	}
	var c []json.RawMessage
	if json.Unmarshal(b, &c) != nil || len(c) != 2 {
		return 0, refuse
	}
	var k string
	n, ok := jsonInt32(c[1])
	if !jsonString(c[0], &k) || k != acceptanceCursorKind || !ok || n < 1 {
		return 0, refuse
	}
	return int(n), nil
}

// Acceptance scores rows against partner profiles (#428): the request's
// own rows, then each stock source it names, read a page at a time
// (stock.Lister), so a large source is never held whole, and a source
// that fails part way is not scored at all. Each row gets a
// verdict per profile: dropped when a rule drops it, else unknown when a
// rule could not be decided, else accepted. Every number of the answer is
// computed here, by the same code wherever it runs: the server's sources
// and a browser's file alike. The request's VINs are decoded once each,
// a page's at a time, through DecodeBatch when it is set, else Decode
// (acceptanceMemo bounds what it keeps). ctx bounds
// a live source's reads, as a fit's. The error is a *Problem: an
// InvalidRequest for a request Validate refuses, or that names a profile,
// stock source or vocabulary nothing loaded has; a decode's error.
func (f Fitter) Acceptance(ctx context.Context, req AcceptanceRequest) (Acceptance, error) {
	if req.Now.IsZero() {
		req.Now = time.Now()
	}
	if p := req.validate(); p != nil {
		return Acceptance{}, p
	}
	a := &acceptor{f: f, ctx: ctx, now: req.Now.UTC().Truncate(time.Second), fieldVocab: map[string]*vocab.File{}, sharedFields: map[string]bool{},
		parts: map[string]*reach{}, types: map[string][]string{}}
	if f.Catalog != nil {
		info := f.Catalog.Info()
		a.catalog = &info
	}
	used := map[*vocab.File]bool{}
	if p := a.resolve(req, used); p != nil {
		return Acceptance{}, p
	}
	var p *Problem
	if a.start, p = decodeAcceptanceCursor(req.After); p != nil {
		return Acceptance{}, p
	}
	a.limit = DefaultAcceptanceLimit
	if req.Limit.Valid {
		a.limit = int(req.Limit.V)
	}
	if a.each = req.Each; a.each != nil {
		a.start, a.limit = 0, 0
	}
	a.out = Acceptance{Profiles: []AcceptanceProfile{}, Sources: []AcceptanceSource{}, Rows: []AcceptanceRowResult{}, Now: a.now, DataMonth: f.DataMonth, DecoderVersion: f.DecoderVersion}

	var sources []stock.Source
	for _, name := range req.Stock {
		i := slices.IndexFunc(f.Stock, func(s stock.Source) bool { return s.Info().Name == name })
		sources = append(sources, f.Stock[i]) // resolve found it
	}
	if req.Rows != nil {
		// Rows that hold a yard are vehicles, as a yard source's are.
		yard := req.Holds == stock.Yard
		a.addSource(AcceptanceSource{Kind: AcceptanceRows, Priced: !req.Unpriced && !yard, Status: StockAvailable}, yard)
		for lo := 0; lo < len(req.Rows); lo += acceptanceChunk {
			chunk := make([]*scoringRow, 0, min(acceptanceChunk, len(req.Rows)-lo))
			for i, row := range req.Rows[lo:min(lo+acceptanceChunk, len(req.Rows))] {
				r := inlineRow(lo+i, row)
				r.yard = yard
				chunk = append(chunk, r)
			}
			if err := a.score(chunk); err != nil {
				return Acceptance{}, err
			}
		}
	}
	for _, src := range sources {
		if err := a.scoreSource(src); err != nil {
			return Acceptance{}, err
		}
	}
	a.finish(used)
	return a.out, nil
}

// acceptor is one acceptance being scored.
type acceptor struct {
	f          Fitter
	ctx        context.Context
	now        time.Time
	catalog    *vocab.CatalogInfo
	fieldVocab map[string]*vocab.File // a part field's vocabulary
	// sharedFields are the part fields whose vocabulary reads no vehicle
	// (vocab.Set.Unconditioned).
	sharedFields map[string]bool
	// vehicleVocab is the vehicle vocabulary rows' vehicles are entries
	// of, nil for none.
	vehicleVocab *vocab.File
	profiles     []*scoredProfile
	// vins are the VINs decoded so far, each to the vehicle it decodes
	// to; shared are those vehicles and the catalog's in a year, by key
	// (sharedVehicle); memo is about how many bytes the two hold, past
	// acceptanceMemo only within a page (decode). elements are the set's
	// qualifier elements, the values a decode keeps; noVehicle is what a
	// malformed VIN, or one that decodes to no vehicle, is.
	vins   map[string]*sharedVehicle
	shared map[string]*sharedVehicle
	// parts are what a part reaches in a profile's part vocabulary, and
	// types the part types a part field's value reaches, when the route
	// reads no vehicle: the same for every row naming that part, so each
	// is translated once while the memo keeps it (part, partTypes).
	parts     map[string]*reach
	types     map[string][]string
	memo      int
	elements  []int32
	noVehicle *sharedVehicle
	// decodedNames are the decoded vehicles in words (decodedName), by
	// make, model and model year: a few for a request, however many rows.
	decodedNames map[[3]int32]*AcceptanceDecoded
	// start and limit are the page's; pos counts the rows scored. each is
	// the request's Each, nil for a page.
	start, limit, pos int
	each              func(AcceptanceRowResult) error
	out               Acceptance
}

// scoredProfile is one profile and its tallies.
type scoredProfile struct {
	file     *vocab.File
	p        *vocab.Profile
	vehicles *vocab.File // nil: vpic
	parts    *vocab.File // a part vocabulary, or a spine
	spine    string      // the spine parts is on
	// partRoute is the row field a row's part is named by in its verdict:
	// the first unmapped-part rule's, else part_code.
	partRoute string
	// placeholds are a placeholder price rule's values in cents, by rule
	// index: a value that is no whole number of cents matches no price,
	// and is left out.
	placeholds map[int][]Dollars
	// sharedParts is true when parts reads no vehicle
	// (vocab.Set.Unconditioned), so what a part reaches in it is the
	// same in every row (acceptor.part).
	sharedParts bool
	priceRules  []string // the reasons of the rules on price
	partRules   []string // the reasons of the rules a yard's row skips
	out         AcceptanceProfile
	reasons     []tally // by rule index
	undecided   []tally
	notCarried  []int
}

// tally is what a rule counts for: rows where it is primary, and rows
// where it is another reason.
type tally struct {
	parts, alsoParts     int
	dollars, alsoDollars Dollars
}

// resolve finds the request's profiles, vocabularies and stock sources,
// marking the files they read in used.
func (a *acceptor) resolve(req AcceptanceRequest, used map[*vocab.File]bool) *Problem {
	set := a.f.Set
	var files []*vocab.File
	if req.Profiles == nil {
		files = slices.SortedFunc(slices.Values(set.Profiles()), func(f, g *vocab.File) int { return cmp.Compare(f.Name, g.Name) })
	}
	for i, name := range req.Profiles {
		f := set.File(name)
		switch {
		case f == nil:
			return NewProblem(InvalidRequest, "/profiles/"+strconv.Itoa(i), fmt.Sprintf("no profile %q is loaded", name))
		case f.Kind != vocab.KindProfile:
			return NewProblem(InvalidRequest, "/profiles/"+strconv.Itoa(i), fmt.Sprintf("%q is %s, not a profile", name, fileKind(f)))
		}
		files = append(files, f)
	}
	for _, f := range files {
		sp := &scoredProfile{file: f, p: f.Profile, parts: set.File(f.Profile.Parts.Name), partRoute: "part_code", placeholds: map[int][]Dollars{}}
		sp.sharedParts = set.Unconditioned(sp.parts.Name)
		used[f], used[sp.parts] = true, true
		sp.spine = sp.parts.Name
		if sp.parts.Kind != vocab.KindSpine {
			sp.spine = sp.parts.Spine
		}
		if s := set.File(sp.spine); s != nil {
			used[s] = true
		}
		speaks := AcceptanceSpeaks{Vehicles: FileVersion{Name: vocab.Reserved, Version: a.f.DataMonth}, Parts: FileVersion{Name: sp.parts.Name, Version: sp.parts.Version}}
		if name := f.Profile.Vehicles.Name; name != vocab.Reserved {
			sp.vehicles = set.File(name)
			used[sp.vehicles] = true
			speaks.Vehicles = FileVersion{Name: sp.vehicles.Name, Version: sp.vehicles.Version}
		}
		routed, mapping := false, false
		for i := range sp.p.Rules {
			r := &sp.p.Rules[i]
			if r.Kind == vocab.RuleUnmappedPart && !routed {
				sp.partRoute, routed = r.Field, true
			}
			mapping = mapping || r.Kind == vocab.RuleUnmappedPart || r.Kind == vocab.RuleUnmappedVehicle
			if namesPrice(r) {
				sp.priceRules = append(sp.priceRules, r.Reason)
			}
			if !vehicleRule(r) {
				sp.partRules = append(sp.partRules, r.Reason)
			}
			if r.Kind == vocab.RulePlaceholder && r.Field == "price" {
				for _, v := range r.Values {
					x, _ := new(big.Rat).SetString(v) // a placeholder price is a decimal number (#427)
					if c := x.Mul(x, big.NewRat(100, 1)); c.IsInt() && c.Num().IsInt64() {
						sp.placeholds[i] = append(sp.placeholds[i], Dollars(c.Num().Int64()))
					}
				}
			}
		}
		n := len(sp.p.Rules)
		sp.reasons, sp.undecided, sp.notCarried = make([]tally, n), make([]tally, n), make([]int, n)
		sp.out = AcceptanceProfile{Name: f.Name, Version: f.Version, Note: f.Profile.Note, Vocabularies: speaks, Reasons: []AcceptanceReason{}, Undecided: []AcceptanceReason{}, NotCarried: []AcceptanceNotCarried{}, Sources: []AcceptanceProfileSource{}}
		if mapping {
			sp.out.Reviewed = &AcceptanceReviewed{}
		}
		a.profiles = append(a.profiles, sp)
	}
	for _, field := range slices.Sorted(maps.Keys(req.Vocabularies)) {
		name, ptr := req.Vocabularies[field], "/vocabularies/"+field
		f := set.File(name)
		if field == "vehicle" {
			switch {
			case f == nil:
				return NewProblem(InvalidRequest, ptr, fmt.Sprintf("no vehicle vocabulary %q is loaded", name))
			case f.Kind != vocab.KindVocabulary || f.Subject != vocab.SubjectVehicle:
				return NewProblem(InvalidRequest, ptr, fmt.Sprintf("%q is %s, not a vehicle vocabulary", name, fileKind(f)))
			}
			a.vehicleVocab = f
			used[f] = true
			continue
		}
		switch {
		case f == nil:
			return NewProblem(InvalidRequest, ptr, fmt.Sprintf("no part vocabulary %q is loaded", name))
		case f.Kind != vocab.KindVocabulary || f.Subject != vocab.SubjectPart:
			return NewProblem(InvalidRequest, ptr, fmt.Sprintf("%q is %s, not a part vocabulary", name, fileKind(f)))
		case len(f.Fields) != 1:
			return NewProblem(InvalidRequest, ptr, fmt.Sprintf("part vocabulary %q has %d fields; a row's %s is an entry of a vocabulary of one field", name, len(f.Fields), field))
		}
		a.fieldVocab[field] = f
		a.sharedFields[field] = set.Unconditioned(f.Name)
		used[f] = true
		if s := set.File(f.Spine); s != nil {
			used[s] = true
		}
	}
	for i, name := range req.Stock {
		if !slices.ContainsFunc(a.f.Stock, func(s stock.Source) bool { return s.Info().Name == name }) {
			return NewProblem(InvalidRequest, "/stock/"+strconv.Itoa(i), fmt.Sprintf("no stock source %q is loaded", name))
		}
	}
	return nil
}

// fileKind is what f is, in a refusal: "a part vocabulary", "a spine".
func fileKind(f *vocab.File) string {
	if f.Kind == vocab.KindVocabulary {
		return "a " + string(f.Subject) + " vocabulary"
	}
	return "a " + string(f.Kind)
}

// namesPrice reports whether rule r reads a row's price.
func namesPrice(r *vocab.Rule) bool {
	return r.Field == "price" || slices.Contains(r.Fields, "price")
}

// addSource adds a source to the answer, and its column to every
// profile's breakdown.
func (a *acceptor) addSource(s AcceptanceSource, yard bool) {
	a.out.Sources = append(a.out.Sources, s)
	for _, sp := range a.profiles {
		ps := AcceptanceProfileSource{Kind: s.Kind, Name: s.Name}
		if yard {
			ps.NotScored = sp.partRules
		} else if s.Priced {
			ps.Dollars = &AcceptanceDollars{}
			if sp.out.Dollars == nil {
				sp.out.Dollars = &AcceptanceDollars{}
				if sp.out.Reviewed != nil {
					sp.out.Reviewed.Dollars = new(Dollars(0))
				}
			}
		} else {
			ps.NotScored = sp.priceRules
		}
		sp.out.Sources = append(sp.out.Sources, ps)
	}
}

// scoreSource scores every row of src, one reading of it (stock.Pages) a
// page at a time. A page that fails, or a request that ends, makes the
// source unavailable and takes every row of it scored so far back out:
// a source is scored whole or not at all. Its as_of is a file's own, or
// the oldest of the rows' own (ADR 0020's as_of column), as a stock
// list's is.
func (a *acceptor) scoreSource(src stock.Source) error {
	info := src.Info()
	// A yard lists vehicles: never priced, so a vehicle's price never adds
	// into parts' dollars (#460).
	yard := info.Holds == stock.Yard
	// A shelf whose header says acceptance_vehicle vin files a part under
	// a vehicle that need not be its own: its rows' catalog vehicles and
	// years judge nothing here, though fit and stocked read them (#466).
	byVIN := info.AcceptanceVehicle == vocab.AcceptanceVehicleVIN
	s := AcceptanceSource{Kind: string(info.Kind), Name: info.Name, Version: info.Version, Connector: info.Connector, Relation: info.Relation, Priced: !info.Unpriced && !yard, Status: StockAvailable}
	lister, ok := src.(stock.Lister)
	if !ok {
		s.Status, s.Reason = StockUnavailable, AcceptanceCannotList
		a.addSource(s, yard)
		return nil
	}
	a.addSource(s, yard)
	block := &a.out.Sources[len(a.out.Sources)-1]
	unavailable := func(err error) {
		block.Status, block.Reason = StockUnavailable, StockFailed
		if errors.Is(err, errCancelled) {
			block.Reason = StockCancelled
		} else if u, ok := errors.AsType[*stock.Unavailable](err); ok {
			block.Reason = u.Reason
		}
	}
	// The opening is a lookup's, which may stop waiting for it: a reading
	// opened after that is closed by whichever of the two comes last.
	var (
		mu        sync.Mutex
		pages     stock.Pages
		abandoned bool
	)
	_, _, err := lookup(a.ctx, src, stock.Page{}, func(ctx context.Context, _ stock.Source, _ stock.Page) ([]stock.Result, stock.Meta, error) {
		// A row's fields are read for the row fields alone (stockRow): a
		// lister that can leaves the rest unread.
		var p stock.Pages
		var err error
		if fl, ok := lister.(stock.FieldLister); ok {
			p, err = fl.ListFields(ctx, acceptanceChunk, vocab.RowFields)
		} else {
			p, err = lister.List(ctx, acceptanceChunk)
		}
		mu.Lock()
		defer mu.Unlock()
		if abandoned && p != nil {
			p.Close()
			p = nil
		}
		pages = p
		return nil, stock.Meta{}, err
	})
	mu.Lock()
	if err != nil {
		abandoned = true
		if pages != nil {
			pages.Close()
		}
		mu.Unlock()
		unavailable(err)
		return nil
	}
	mu.Unlock()
	defer pages.Close()
	var spine string
	if a.catalog != nil && info.Holds == stock.Shelf {
		spine = a.catalog.Spine
	}
	before := a.mark()
	var oldest string
	for n := 0; ; {
		rs, meta, err := lookup(a.ctx, src, stock.Page{}, func(ctx context.Context, _ stock.Source, _ stock.Page) ([]stock.Result, stock.Meta, error) {
			rows, meta, err := pages.Next(ctx)
			return []stock.Result{{Rows: rows}}, meta, err
		})
		if err != nil {
			a.undo(before)
			unavailable(err)
			return nil
		}
		rows := rs[0].Rows
		if len(rows) == 0 {
			return nil
		}
		chunk := make([]*scoringRow, len(rows))
		for i := range rows {
			chunk[i] = a.stockRow(info.Name, n+i, &rows[i], spine)
			chunk[i].yard = yard
			if byVIN {
				chunk[i].vehicle, chunk[i].year = nil, nil
			}
			if t := rows[i].AsOf; t != "" && (oldest == "" || t < oldest) {
				oldest = t
			}
		}
		n += len(rows)
		block.AsOf = cmp.Or(meta.AsOf, oldest)
		if err := a.score(chunk); err != nil {
			return err
		}
	}
}

// mark is what an acceptance has scored, to undo a stock source's rows
// back to: how many rows, and each profile's tallies.
type mark struct {
	pos, rows int
	profiles  []profileMark
}

type profileMark struct {
	parts              AcceptanceCounts
	dollars            AcceptanceDollars
	reviewed           *AcceptanceReviewed
	reasons, undecided []tally
	notCarried         []int
}

// mark is the acceptance as scored so far, before the last source's
// rows.
func (a *acceptor) mark() mark {
	m := mark{pos: a.pos, rows: len(a.out.Rows), profiles: make([]profileMark, len(a.profiles))}
	for i, sp := range a.profiles {
		pm := profileMark{parts: sp.out.Parts, reasons: slices.Clone(sp.reasons), undecided: slices.Clone(sp.undecided), notCarried: slices.Clone(sp.notCarried)}
		if sp.out.Dollars != nil {
			pm.dollars = *sp.out.Dollars
		}
		if rv := sp.out.Reviewed; rv != nil {
			pm.reviewed = &AcceptanceReviewed{Parts: rv.Parts}
			if rv.Dollars != nil {
				pm.reviewed.Dollars = new(*rv.Dollars)
			}
		}
		m.profiles[i] = pm
	}
	return m
}

// undo takes the last source's rows back out to m: the answer's page, its
// count, and every tally, the source's own column of each breakdown
// emptied.
func (a *acceptor) undo(m mark) {
	src := len(a.out.Sources) - 1
	a.pos, a.out.Rows = m.pos, a.out.Rows[:m.rows]
	a.out.Sources[src].Rows, a.out.Sources[src].AsOf = 0, ""
	for i, sp := range a.profiles {
		pm := m.profiles[i]
		sp.out.Parts, sp.reasons, sp.undecided, sp.notCarried = pm.parts, pm.reasons, pm.undecided, pm.notCarried
		if sp.out.Dollars != nil {
			*sp.out.Dollars = pm.dollars
		}
		if rv := sp.out.Reviewed; rv != nil {
			rv.Parts = pm.reviewed.Parts
			if rv.Dollars != nil {
				*rv.Dollars = 0
				if pm.reviewed.Dollars != nil {
					*rv.Dollars = *pm.reviewed.Dollars
				}
			}
		}
		ps := &sp.out.Sources[src]
		ps.Parts = AcceptanceCounts{}
		if ps.Dollars != nil {
			*ps.Dollars = AcceptanceDollars{}
		}
	}
}

// scoringRow is one row being scored.
type scoringRow struct {
	source   string
	index    int
	id       string
	echo     map[string]string // the fields as read
	fields   map[string]string // the fields as scored: a malformed price is absent
	problems []AcceptanceProblem
	// price is true when the row gives a price, of cents.
	price bool
	cents Dollars
	// partTypes are a stock row's own, on partSpine.
	partTypes []string
	partSpine string
	// yard is true for a row of a stock source that holds a yard: a
	// vehicle, not a pulled part, judged by vehicle rules alone (#460).
	yard bool
	// decoded is the row's vehicle by its source's decode or its VIN,
	// nil for none; noModel is true for a VIN that decodes to no
	// vehicle. vehicle is a stock row's catalog vehicle, nil from a
	// source that reads by VIN (#466); year is its catalog year, else, for
	// a row without a VIN, its year field.
	decoded *vocab.Decoded
	stockDecoded,
	noModel bool
	// vin is the vehicle the row's VIN decodes to, nil for a row without
	// one or with its source's decode: what it reaches is shared by every
	// row whose VIN decodes alike.
	vin     *sharedVehicle
	vehicle *vocab.Vehicle
	year    *int
	// entry is the row's vehicle field as an entry of the request's
	// vehicle vocabulary, nil for none; held is that entry, nil when the
	// vocabulary does not hold it.
	entry map[string]string
	held  *vocab.Entry
	cache map[string]*reach
	types map[string][]string // part types by spine
}

// reach is a row reached in one file: its names there, whether it is
// mapped, and why, when it could not be decided; unreviewed when the
// way there crossed a mapping no person set (crossesUnreviewed).
type reach struct {
	names      AcceptanceNames
	mapped     bool
	unreviewed bool
	why        string
}

// inlineRow is the request's row i.
func inlineRow(i int, row AcceptanceRow) *scoringRow {
	r := &scoringRow{index: i, echo: row.Fields, problems: slices.Clone(row.Problems)}
	if r.echo == nil {
		r.echo = map[string]string{}
	}
	return r
}

// stockRow is row index of stock source name: each fixed field is the
// row's own (vin, location, side) when it has one, else its fields'
// member of that name; its part types are on spine.
func (a *acceptor) stockRow(name string, index int, row *stock.Row, spine string) *scoringRow {
	r := &scoringRow{source: name, index: index, id: row.ID, echo: map[string]string{}, partTypes: row.PartTypes, partSpine: spine, vehicle: row.Vehicle, year: row.Year}
	values := make([][]byte, len(vocab.RowFields))
	vocab.StockFieldValues(row.Fields, vocab.RowFields, values) // a row's fields are an object
	for i, k := range vocab.RowFields {
		if v := values[i]; v != nil {
			if s, problem := fieldValue(v, k); problem != "" {
				r.problems = append(r.problems, AcceptanceProblem{Pointer: "/fields/" + k, Detail: problem})
			} else if s != "" {
				r.echo[k] = s
			}
		}
	}
	own := map[string]string{"vin": strings.TrimSpace(row.VIN), "location": row.Location}
	if row.Fitment != nil {
		own["side"] = row.Fitment.Side.String()
	}
	for k, v := range own {
		if v != "" {
			r.echo[k] = v
		}
	}
	if d := row.Decoded; d != nil {
		r.decoded = &vocab.Decoded{Make: d.Make, Model: d.Model, ModelYear: new(d.Year), Values: map[int32][]vocab.Value{}}
		r.stockDecoded = true
	}
	return r
}

// pricePattern is a price as a row gives it: a non-negative JSON number.
// Its exponent is short, so a price is never a huge number to compute.
var pricePattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?([eE][+-]?[0-9]{1,2})?$`)

// AcceptancePrice reads s as a row's price reads (#428): a non-negative
// decimal of whole cents, at most MaxAcceptancePrice, given as cents. A
// price that is not one is the row's problem, in the words acceptance
// reports it with, and the field is absent when the row is scored; a page
// that reads a file counts such rows with this, so it never states the
// rule twice.
func AcceptancePrice(s string) (Dollars, error) {
	cents, problem := parsePrice(s)
	if problem != "" {
		return 0, errors.New(problem)
	}
	return cents, nil
}

// parsePrice reads s as a price: its cents, or the problem.
func parsePrice(s string) (Dollars, string) {
	cents, ok := plainCents(s)
	if !ok {
		x, ok := new(big.Rat).SetString(s)
		c := new(big.Rat)
		if ok && pricePattern.MatchString(s) {
			c.Mul(x, big.NewRat(100, 1))
		}
		switch {
		case !ok || !pricePattern.MatchString(s) || !c.IsInt():
			return 0, fmt.Sprintf("price %q is not a whole number of cents, such as 129.50", s)
		case c.Cmp(new(big.Rat).SetInt64(int64(MaxAcceptancePrice))) > 0:
			return 0, fmt.Sprintf("price %q is over the highest a row may give, 10000000.00", s)
		}
		cents = Dollars(c.Num().Int64())
	}
	if cents > MaxAcceptancePrice {
		return 0, fmt.Sprintf("price %q is over the highest a row may give, 10000000.00", s)
	}
	return cents, ""
}

// plainCents is s, a price as most rows give one, in cents: up to 15
// digits, then perhaps a point and digits, every one past the second a 0.
// ok is false for any other s, which pricePattern and a big.Rat read.
func plainCents(s string) (_ Dollars, ok bool) {
	whole, frac, point := strings.Cut(s, ".")
	if whole == "" || len(whole) > 15 || point && frac == "" {
		return 0, false
	}
	var c int64
	for i := range len(whole) {
		d := whole[i] - '0'
		if d > 9 {
			return 0, false
		}
		c = c*10 + int64(d)
	}
	c *= 100
	for i := range len(frac) {
		d := frac[i] - '0'
		switch {
		case d > 9, i > 1 && d != 0:
			return 0, false
		case i == 0:
			c += 10 * int64(d)
		case i == 1:
			c += int64(d)
		}
	}
	return Dollars(c), true
}

// yearPattern is a row's year: a model year of four digits.
var yearPattern = regexp.MustCompile(`^[0-9]{4}$`)

// read reads r's fields as scored. A price that is no whole number of
// cents, a year that is no model year, and a vehicle that is no entry of
// the request's vehicle vocabulary (vehicleEntry) are r's problems, and
// absent; a vehicle that names an entry the vocabulary does not hold is
// r's problem, and reaches nothing.
func (a *acceptor) read(r *scoringRow) {
	r.fields = r.echo
	var absent []string
	problem := func(field, detail string) {
		r.problems = append(r.problems, AcceptanceProblem{Pointer: "/" + field, Detail: detail})
	}
	if s, ok := r.echo["price"]; ok {
		if cents, p := parsePrice(s); p != "" {
			problem("price", p)
			absent = append(absent, "price")
		} else {
			r.price, r.cents = true, cents
		}
	}
	if s, ok := r.echo["year"]; ok {
		if !yearPattern.MatchString(s) {
			problem("year", fmt.Sprintf("year %q is not a model year of four digits, such as 2015", s))
			absent = append(absent, "year")
		} else if r.year == nil && r.echo["vin"] == "" {
			y, _ := strconv.Atoi(s) // four digits
			r.year = &y
		}
	}
	if s, ok := r.echo["vehicle"]; ok && a.vehicleVocab != nil {
		v := a.vehicleVocab
		entry, p := vehicleEntry(v, s)
		if p != "" {
			problem("vehicle", p)
			absent = append(absent, "vehicle")
		} else {
			var ok bool
			r.entry = entry
			if r.held, ok = v.Entry(entry); !ok {
				problem("vehicle", fmt.Sprintf("vehicle vocabulary %q has no entry %q", v.Name, s))
			}
		}
	}
	if len(absent) > 0 {
		r.fields = maps.Clone(r.echo)
		for _, k := range absent {
			delete(r.fields, k)
		}
	}
}

// vehicleEntry reads s, a row's vehicle, as an entry of vehicle
// vocabulary f (#452): of a vocabulary of one field, that field's value;
// of several, every field by name as a URL query encodes it, each once,
// in any order, none empty. Else problem says why it is none.
func vehicleEntry(f *vocab.File, s string) (entry map[string]string, problem string) {
	if len(f.Fields) == 1 {
		return map[string]string{f.Fields[0]: s}, ""
	}
	form := make([]string, len(f.Fields))
	for i, k := range f.Fields {
		form[i] = url.QueryEscape(k) + "=…"
	}
	shape := fmt.Sprintf("vehicle vocabulary %q's entries are named %s", f.Name, strings.Join(form, "&"))
	if !strings.Contains(s, "=") {
		return nil, fmt.Sprintf("vehicle %q names no field: %s", s, shape)
	}
	q, err := url.ParseQuery(s)
	if err != nil {
		return nil, fmt.Sprintf("vehicle %q is not a URL query: %s, a value's own &, =, + or %% percent-encoded", s, shape)
	}
	entry = make(map[string]string, len(f.Fields))
	for _, k := range slices.Sorted(maps.Keys(q)) {
		switch {
		case !slices.Contains(f.Fields, k):
			return nil, fmt.Sprintf("vehicle %q names %q, no field of vehicle vocabulary %q: its entries are named %s", s, k, f.Name, strings.Join(form, "&"))
		case len(q[k]) > 1:
			return nil, fmt.Sprintf("vehicle %q names %s twice: %s", s, k, shape)
		}
		entry[k] = strings.TrimSpace(q[k][0])
	}
	for _, k := range f.Fields {
		if entry[k] == "" {
			return nil, fmt.Sprintf("vehicle %q names no %s: %s", s, k, shape)
		}
	}
	return entry, ""
}

// AcceptanceVehicleText is entry, an entry of a vehicle vocabulary of
// fields, as a row's vehicle names it (#452): of one field, its value; of
// several, every field by name, as a URL query encodes it. A page that
// maps a vehicle's columns builds the row's vehicle with it, so it never
// states the form twice.
func AcceptanceVehicleText(fields []string, entry map[string]string) string {
	if len(fields) == 1 {
		return entry[fields[0]]
	}
	q := make(url.Values, len(fields))
	for _, k := range fields {
		q.Set(k, entry[k])
	}
	return q.Encode()
}

// score decodes a chunk's VINs, then scores its rows.
func (a *acceptor) score(chunk []*scoringRow) error {
	if err := a.decode(chunk); err != nil {
		return err
	}
	srcIndex := len(a.out.Sources) - 1
	priced := a.out.Sources[srcIndex].Priced
	for _, r := range chunk {
		a.read(r)
		page := a.each != nil || a.pos >= a.start && a.pos < a.start+a.limit
		var res *AcceptanceRowResult
		if page {
			res = &AcceptanceRowResult{Source: r.source, Row: r.index, ID: r.id, Fields: r.echo, Problems: r.problems, Verdicts: make([]AcceptanceVerdict, 0, len(a.profiles)), Decoded: a.decodedName(r), SourceDecoded: r.stockDecoded}
			if r.source != "" {
				// A stock row's catalog vehicle and year, which no field
				// of its own holds.
				if r.vehicle != nil && len(r.vehicle.Entry) > 0 {
					res.Vehicle = r.vehicle.Entry
				}
				res.Year = r.year
			}
		}
		for _, sp := range a.profiles {
			v, err := a.verdict(r, sp, priced, page)
			if err != nil {
				return err
			}
			sp.count(v, srcIndex)
			if page {
				res.Verdicts = append(res.Verdicts, v.AcceptanceVerdict)
			}
		}
		switch {
		case a.each != nil:
			if err := a.each(*res); err != nil {
				return err
			}
		case page:
			a.out.Rows = append(a.out.Rows, *res)
		}
		a.out.Sources[srcIndex].Rows++
		a.pos++
	}
	return nil
}

// sharedVehicle is a vehicle many rows may have (#472, #474): what a
// VIN decodes to, as translation reads it, or a catalog vehicle in a
// year; and what it reaches in each vehicle vocabulary (or vPIC), by
// name. VINs that decode alike share one, so a request keeps a few bytes
// per VIN, not its decode.
type sharedVehicle struct {
	key string
	// decoded is a VIN's make, model, model year and the values of the
	// set's qualifier elements; nil for a catalog vehicle and for
	// noVehicle.
	decoded *vocab.Decoded
	// name is a VIN's decode in the decode's own words (decodeWords), nil
	// for a catalog vehicle and for noVehicle.
	name    *AcceptanceDecoded
	reached map[string]*reach
	// bytes is about how many the vehicle holds, what it reached included.
	bytes int
}

// The memo's sizes, each at least what the heap holds for one (#476):
// a VIN kept; a shared vehicle and its place in the memo; a VIN
// vehicle's decode; a small map, as a decode's values, a vehicle's
// reaches and each entry a reach names are (a Go map's header and first
// group); a value of a decode; a reach; a spine entry it names; and a
// field of an entry.
const (
	vinBytes     = 64
	vehicleBytes = 128
	decodeBytes  = 96
	mapBytes     = 320
	// decodeNameBytes is a decode in words, its strings' bytes aside.
	decodeNameBytes = 64
	valueBytes      = 48
	reachBytes      = 128
	spineBytes      = 160
	fieldBytes      = 32
)

// vinVehicle is the vehicle decode d is, shared with every VIN of the
// request that decodes alike: its make, model, model year and the values
// of the elements some qualifier of the set names, which is all a
// translation reads of it (vocab.Set.QualifierElements).
func (a *acceptor) vinVehicle(d *vocab.Decoded) *sharedVehicle {
	if d.Model == 0 && d.Make == 0 {
		return a.noVehicle
	}
	b := []byte{'v'}
	b = strconv.AppendInt(b, int64(d.Make), 10)
	b = append(b, ',')
	b = strconv.AppendInt(b, int64(d.Model), 10)
	b = append(b, ',')
	if d.ModelYear != nil {
		b = strconv.AppendInt(b, int64(*d.ModelYear), 10)
	}
	var values map[int32][]vocab.Value
	n := 0
	for _, el := range a.elements {
		vs := d.Values[el]
		if len(vs) == 0 {
			continue
		}
		if values == nil {
			values = map[int32][]vocab.Value{}
		}
		values[el] = vs
		b = append(b, ';')
		b = strconv.AppendInt(b, int64(el), 10)
		for _, v := range vs {
			if v.IsText {
				b = append(b, "\x00t"...)
				b = append(b, v.Text...)
				n += len(v.Text)
			} else {
				b = append(b, "\x00a"...)
				b = strconv.AppendInt(b, int64(v.Attribute), 10)
			}
			n += valueBytes
		}
	}
	if v, ok := a.shared[string(b)]; ok {
		return v
	}
	c := &vocab.Decoded{Make: d.Make, Model: d.Model, Values: map[int32][]vocab.Value{}}
	if d.ModelYear != nil {
		c.ModelYear = new(*d.ModelYear)
	}
	for el, vs := range values {
		vs = slices.Clone(vs)
		for i := range vs {
			vs[i].Text = strings.Clone(vs[i].Text)
		}
		c.Values[el] = vs
	}
	if len(values) > 0 {
		n += mapBytes
	}
	v := &sharedVehicle{key: string(b), decoded: c, bytes: vehicleBytes + decodeBytes + 2*len(b) + n}
	a.shared[v.key] = v
	a.memo += v.bytes
	return v
}

// decodeWords is a VIN's decode, its items, in words: its make, model
// and model year as the decode gives them.
func decodeWords(items []Item) *AcceptanceDecoded {
	n := &AcceptanceDecoded{}
	for _, it := range items {
		switch it.ElementID {
		case elementMake:
			n.Make = strings.TrimSpace(it.Value.V)
		case elementModel:
			n.Model = strings.TrimSpace(it.Value.V)
		case elementModelYear:
			n.Year, _ = strconv.Atoi(it.Value.V)
		}
	}
	return n
}

// decodedName is r's decode in words (AcceptanceRowResult.Decoded): its
// VIN's, as the decode words it, shared by every VIN that decodes alike;
// a yard row's own, by the data month's names, shared by every row of
// the same make, model and model year. nil for none, or a decode that
// names no make or model.
func (a *acceptor) decodedName(r *scoringRow) *AcceptanceDecoded {
	if r.vin != nil {
		if n := r.vin.name; n != nil && (n.Make != "" || n.Model != "") {
			return n
		}
		return nil
	}
	d := r.decoded
	if d == nil {
		return nil
	}
	key := [3]int32{d.Make, d.Model, 0}
	if d.ModelYear != nil {
		key[2] = int32(*d.ModelYear)
	}
	if n, ok := a.decodedNames[key]; ok {
		return n
	}
	var n *AcceptanceDecoded
	if m := a.f.Set.Month(); m != nil {
		mk, _ := m.Make(d.Make)
		_, md, _ := m.Model(d.Model)
		if mk != "" || md != "" {
			n = &AcceptanceDecoded{Make: mk, Model: md, Year: int(key[2])}
		}
	}
	if a.decodedNames == nil {
		a.decodedNames = map[[3]int32]*AcceptanceDecoded{}
	}
	a.decodedNames[key] = n
	return n
}

// filedVehicle is catalog vehicle v in model year year (nil for none),
// shared by every row filed under it while the memo keeps it.
func (a *acceptor) filedVehicle(v *vocab.Vehicle, year *int) *sharedVehicle {
	b := []byte{'f'}
	if year != nil {
		b = strconv.AppendInt(b, int64(*year), 10)
	}
	if v.Entry == nil {
		b = fmt.Appendf(b, "\x00%d\x00%d\x00%s", v.Make, v.Model, v.Ext)
	} else {
		for _, k := range slices.Sorted(maps.Keys(v.Entry)) {
			b = append(b, 0)
			b = append(b, k...)
			b = append(b, 0)
			b = append(b, v.Entry[k]...)
		}
	}
	if s, ok := a.shared[string(b)]; ok {
		return s
	}
	s := &sharedVehicle{key: string(b), bytes: vehicleBytes + 2*len(b)}
	a.shared[s.key] = s
	a.memo += s.bytes
	return s
}

// keep has v remember got, what it reaches in target, and counts it
// against the memo.
func (a *acceptor) keep(v *sharedVehicle, target string, got *reach) {
	n := reachSize(target, got)
	if v.reached == nil {
		v.reached = map[string]*reach{}
		n += mapBytes
	}
	v.reached[target] = got
	v.bytes += n
	a.memo += n
}

// reachSize is about how many bytes got, kept under key, holds.
func reachSize(key string, got *reach) int {
	n := reachBytes + len(key)
	for _, e := range got.names.Entries {
		n += mapBytes
		for k, s := range e {
			n += fieldBytes + len(k) + len(s)
		}
	}
	for _, e := range got.names.Spine {
		n += spineBytes + len(e.Name) + len(e.Ext) + len(e.Spine) + len(e.ID)
	}
	return n
}

// decode decodes the chunk's VINs that no page before it decoded, each
// once, and gives each row its decode: a stock row's own decode first, as
// a yard reads one. A request's VINs are decoded once each, however its
// rows are ordered, while the memo holds at most about acceptanceMemo
// bytes; past that, it forgets all but the chunk's and starts again.
func (a *acceptor) decode(chunk []*scoringRow) error {
	if a.vins == nil {
		a.vins, a.shared, a.noVehicle = map[string]*sharedVehicle{}, map[string]*sharedVehicle{}, &sharedVehicle{}
		a.elements = a.f.Set.QualifierElements()
	}
	page := map[string]*sharedVehicle{}
	var ask []string
	for _, r := range chunk {
		vin := r.echo["vin"]
		if vin == "" || r.stockDecoded {
			continue
		}
		if _, seen := page[vin]; seen {
			continue
		}
		if v, ok := a.vins[vin]; ok {
			page[vin] = v
			continue
		}
		page[vin] = a.noVehicle
		if checkVIN(vin, "", "vin") == nil {
			ask = append(ask, vin)
		}
	}
	month := a.f.Set.Month()
	put := func(vin string, d VINDecode) {
		v := a.vinVehicle(vocab.NewDecoded(month, vocabItems(d.Items)))
		if v.decoded != nil && v.name == nil {
			v.name = decodeWords(d.Items)
			n := len(v.name.Make) + len(v.name.Model) + decodeNameBytes
			v.bytes += n
			a.memo += n
		}
		page[vin] = v
	}
	if a.f.DecodeBatch != nil && len(ask) > 0 {
		ds, err := a.f.DecodeBatch(ask, a.now)
		if err != nil {
			return AsProblem(err)
		}
		for i, vin := range ask {
			put(vin, ds[i])
		}
	} else {
		for _, vin := range ask {
			d, err := a.f.Decode(vin, Null[int32]{}, a.now)
			if err != nil {
				return AsProblem(err)
			}
			put(vin, d)
		}
	}
	for vin, v := range page {
		if _, ok := a.vins[vin]; !ok {
			a.vins[vin] = v
			a.memo += vinBytes + len(vin)
		}
	}
	if a.memo > acceptanceMemo {
		a.forget(page)
	}
	for _, r := range chunk {
		if vin := r.echo["vin"]; vin != "" && !r.stockDecoded {
			r.vin = page[vin]
			r.decoded = r.vin.decoded
			r.noModel = r.decoded == nil
		}
	}
	return nil
}

// forget empties the memo but for page, the VINs of the page at hand and
// the vehicles they decode to.
func (a *acceptor) forget(page map[string]*sharedVehicle) {
	a.vins, a.shared, a.memo = page, map[string]*sharedVehicle{}, 0
	a.parts, a.types = map[string]*reach{}, map[string][]string{}
	for vin, v := range page {
		a.memo += vinBytes + len(vin)
		if _, ok := a.shared[v.key]; !ok && v != a.noVehicle {
			a.shared[v.key] = v
			a.memo += v.bytes
		}
	}
}

// scoredVerdict is a row's verdict for a profile, with the rule indexes
// the tallies count it under.
type scoredVerdict struct {
	AcceptanceVerdict
	drops, undecided, notCarried []int
	cents                        Dollars
	priced                       bool
	// unreviewed marks a row an unmapped-* rule reached across a mapping
	// no person set: it never counts in the profile's Reviewed.
	unreviewed bool
}

// verdict scores row r against profile sp; names fills in the row's
// translation, for a row of the page.
func (a *acceptor) verdict(r *scoringRow, sp *scoredProfile, priced, names bool) (scoredVerdict, error) {
	v := scoredVerdict{AcceptanceVerdict: AcceptanceVerdict{Profile: sp.file.Name, Reasons: []AcceptanceRuleHit{}, Undecided: []AcceptanceRuleHit{}, NotCarried: []string{}}, priced: priced}
	placeholder := false
	for i := range sp.p.Rules {
		rule := &sp.p.Rules[i]
		if !priced && namesPrice(rule) || r.yard && !vehicleRule(rule) {
			continue
		}
		hit := AcceptanceRuleHit{Reason: rule.Reason, Field: rule.Field, Fix: rule.Fix}
		// What the rule finds of the row, were the row in its scope: it
		// drops the row, drops a field (not-carried), or cannot tell (why).
		drops, carried, unreviewed := false, false, false
		var why string
		switch rule.Kind {
		case vocab.RuleRequired:
			drops = r.fields[rule.Field] == ""
		case vocab.RuleOneOf:
			drops = !slices.ContainsFunc(rule.Fields, func(f string) bool { return r.fields[f] != "" })
		case vocab.RulePlaceholder:
			if s := r.fields[rule.Field]; s != "" {
				if rule.Field == "price" {
					drops = slices.Contains(sp.placeholds[i], r.cents)
				} else {
					drops = slices.Contains(rule.Values, s)
				}
			}
		case vocab.RuleNotCarried:
			carried = r.fields[rule.Field] != ""
		case vocab.RuleUnmappedVehicle, vocab.RuleUnmappedPart:
			var got *reach
			var err error
			if rule.Kind == vocab.RuleUnmappedVehicle {
				got, err = a.vehicle(r, sp)
			} else {
				got, err = a.part(r, sp, rule.Field)
			}
			if err != nil {
				return v, err
			}
			why, drops, unreviewed = got.why, got.why == "" && !got.mapped, got.unreviewed
		}
		if !drops && !carried && why == "" {
			// It decides nothing, in scope or out. A mapping no person set
			// that it crossed keeps the row out of Reviewed only in its
			// scope: a row it does not hold for rests on none of it.
			if unreviewed {
				in, err := a.inScope(r, sp, rule)
				if err != nil {
					return v, err
				}
				v.unreviewed = v.unreviewed || in
			}
			continue
		}
		// A placeholder price it matches counts $0, whether the rule drops
		// the row or is undecided for it: never the placeholder's value.
		matched := drops && rule.Kind == vocab.RulePlaceholder && rule.Field == "price"
		// A scoped rule holds for rows whose part types it names. When the
		// row's are unknown, a rule that would drop it (or could not tell)
		// is undecided; one that would only drop a field decides nothing.
		if rule.PartTypes != nil {
			ids, err := a.partTypes(r, sp.spine)
			if err != nil {
				return v, err
			}
			switch {
			case len(ids) == 0 && carried:
				continue
			case len(ids) == 0:
				drops, why = false, cmp.Or(why, UndecidedNoPartType)
			case !slices.ContainsFunc(ids, func(id string) bool { return slices.Contains(rule.PartTypes, id) }):
				continue
			}
		}
		placeholder = placeholder || matched
		switch {
		case why != "":
			hit.Why = why
			v.Undecided, v.undecided = append(v.Undecided, hit), append(v.undecided, i)
		case carried:
			v.NotCarried, v.notCarried = append(v.NotCarried, rule.Field), append(v.notCarried, i)
		case drops:
			v.Reasons, v.drops = append(v.Reasons, hit), append(v.drops, i)
		}
	}
	switch {
	case len(v.drops) > 0:
		v.Verdict = VerdictDropped
	case len(v.undecided) > 0:
		v.Verdict = VerdictUnknown
	default:
		v.Verdict = VerdictAccepted
	}
	if priced {
		if r.price && !placeholder {
			v.cents = r.cents
		}
		v.Dollars = new(v.cents)
	}
	if names {
		got, err := a.vehicle(r, sp)
		if err != nil {
			return v, err
		}
		v.Vehicle = got.names
		if got, err = a.part(r, sp, sp.partRoute); err != nil {
			return v, err
		}
		v.Part = got.names
	}
	return v, nil
}

// inScope reports whether rule holds for row r: a rule with no part types
// holds for every row, a scoped one for a row whose part types it names,
// or whose part types are not known, since nothing rules it out.
func (a *acceptor) inScope(r *scoringRow, sp *scoredProfile, rule *vocab.Rule) (bool, error) {
	if rule.PartTypes == nil {
		return true, nil
	}
	ids, err := a.partTypes(r, sp.spine)
	if err != nil {
		return false, err
	}
	return len(ids) == 0 || slices.ContainsFunc(ids, func(id string) bool { return slices.Contains(rule.PartTypes, id) }), nil
}

// vehicleFields are the row fields a yard's vehicle has: what names it,
// and its stock number and location.
var vehicleFields = []string{"vin", "vehicle", "year", "stock_number", "location"}

// vehicleRule reports whether rule r is about the vehicle alone, so it
// judges a yard's row (#460): an unmapped-vehicle rule, or a rule of any
// other kind whose every field is a vehicle field (a one-of of vin and
// vehicle, a required vin or stock number, a placeholder year), and in
// either case without part_types, since a yard's row has no part for a
// scope to read.
func vehicleRule(r *vocab.Rule) bool {
	if r.PartTypes != nil {
		return false
	}
	if r.Kind == vocab.RuleUnmappedVehicle {
		return true
	}
	if !slices.Contains(vehicleFields, r.Field) {
		return false
	}
	return !slices.ContainsFunc(r.Fields, func(f string) bool { return !slices.Contains(vehicleFields, f) })
}

// count adds v, a row of the answer's source src, to sp's tallies.
func (sp *scoredProfile) count(v scoredVerdict, src int) {
	ps := &sp.out.Sources[src]
	for _, c := range []*AcceptanceCounts{&sp.out.Parts, &ps.Parts} {
		c.Total++
		switch v.Verdict {
		case VerdictAccepted:
			c.Accepted++
		case VerdictDropped:
			c.Dropped++
		default:
			c.Unknown++
		}
	}
	if rv := sp.out.Reviewed; rv != nil && v.Verdict == VerdictAccepted && !v.unreviewed {
		rv.Parts++
		if v.priced {
			*rv.Dollars += v.cents
		}
	}
	if v.priced {
		for _, d := range []*AcceptanceDollars{sp.out.Dollars, ps.Dollars} {
			d.Total += v.cents
			switch v.Verdict {
			case VerdictAccepted:
				d.Accepted += v.cents
			case VerdictDropped:
				d.Dropped += v.cents
			default:
				d.Unknown += v.cents
			}
		}
	}
	add := func(ts []tally, rules []int) {
		for j, i := range rules {
			if j == 0 {
				ts[i].parts++
				ts[i].dollars += v.cents
			} else {
				ts[i].alsoParts++
				ts[i].alsoDollars += v.cents
			}
		}
	}
	switch v.Verdict {
	case VerdictDropped:
		add(sp.reasons, v.drops)
	case VerdictUnknown:
		add(sp.undecided, v.undecided)
	default:
		for _, i := range v.notCarried {
			sp.notCarried[i]++
		}
	}
}

// partTypes are the ids of spine that row r's part reaches: its own, a
// stock row's, and those its part code and interchange reach through
// their vocabularies on that spine.
func (a *acceptor) partTypes(r *scoringRow, spine string) ([]string, error) {
	if ids, ok := r.types[spine]; ok {
		return ids, nil
	}
	ids := []string{}
	if r.partSpine == spine {
		ids = append(ids, r.partTypes...)
	}
	for _, field := range AcceptanceVocabularyFields {
		fv, v := a.fieldVocab[field], r.fields[field]
		if fv == nil || v == "" || fv.Spine != spine {
			continue
		}
		var key string
		if a.sharedFields[field] {
			key = fv.Name + "\x00" + v
		}
		reached, ok := a.types[key]
		if !ok || key == "" {
			tr, err := a.translate(r, vocab.From{Vocabulary: fv.Name, Entry: map[string]string{fv.Fields[0]: v}}, nil)
			if err != nil {
				return nil, err
			}
			reached = []string{}
			for _, it := range tr.Spine {
				if it.Ref.Spine == spine {
					reached = append(reached, it.Ref.ID)
				}
			}
			if key != "" {
				a.types[key] = reached
				a.memo += reachBytes + len(key) + spineBytes*len(reached)
			}
		}
		for _, id := range reached {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	if r.types == nil {
		r.types = map[string][]string{}
	}
	r.types[spine] = ids
	return ids, nil
}

// translate is the vocabulary translation from from, through its spine,
// to the files to (none: the spine alone), at the row's vehicle: its
// decode checks qualifiers and gives the year, else its catalog year.
func (a *acceptor) translate(r *scoringRow, from vocab.From, to []string) (*vocab.Translation, error) {
	q := vocab.Query{From: from, To: to, Decoded: r.decoded, ModelYear: r.year}
	tr, err := a.f.Set.Translate(q)
	if err != nil {
		return nil, vocabProblem(err)
	}
	return tr, nil
}

// vehicle is row r's vehicle in profile sp's vehicle vocabulary (or vPIC),
// reached by the first of (#452): its source's decode or its VIN, which
// wins over the rest; a stock row's catalog vehicle and year, unless its
// source reads by VIN (#466: scoreSource leaves both nil); its vehicle
// field, an entry of the request's vehicle vocabulary (byEntry). A row
// with none of them is undecided, and so is a vehicle field with no
// vehicle vocabulary named; a VIN that decodes to no vehicle, or a
// vehicle field the vocabulary does not hold, reaches nothing. A VIN
// whose decode gives its year, and a catalog vehicle in a year, reach
// the same in every row that has them, so each is reached once per
// request (#472).
func (a *acceptor) vehicle(r *scoringRow, sp *scoredProfile) (*reach, error) {
	target := vocab.Reserved
	if sp.vehicles != nil {
		target = sp.vehicles.Name
	}
	key := "vehicle\x00" + target
	if got, ok := r.cache[key]; ok {
		return got, nil
	}
	got := &reach{}
	var from vocab.From
	var shared *sharedVehicle // r's vehicle, as every row with it has it
	switch {
	case r.decoded != nil:
		from.VIN = true
		if r.vin != nil && r.decoded.ModelYear != nil {
			shared = r.vin
		}
	case r.vehicle != nil && a.catalog != nil:
		if a.catalog.Vehicles == vocab.Reserved {
			from.Ref = vocab.Ref{Target: r.vehicle.Target}
		} else {
			from.Vocabulary, from.Entry = a.catalog.Vehicles, r.vehicle.Entry
		}
		shared = a.filedVehicle(r.vehicle, r.year)
	case r.noModel:
	case r.fields["vehicle"] == "":
		got.why = UndecidedNoField
	case a.vehicleVocab == nil:
		got.why = UndecidedNoRoute
	case r.held != nil:
		if err := a.byEntry(r, sp, got); err != nil {
			return nil, err
		}
	}
	if from.VIN || from.Vocabulary != "" || from.Ref != (vocab.Ref{}) {
		if shared != nil {
			if was, ok := shared.reached[target]; ok {
				r.remember(key, was)
				return was, nil
			}
		}
		var to []string
		if sp.vehicles != nil {
			to = []string{target}
		}
		tr, err := a.translate(r, from, to)
		if err != nil {
			return nil, err
		}
		got.names, got.mapped = names(tr, sp.vehicles, "")
		got.unreviewed = crossesUnreviewed(tr)
		if shared != nil {
			a.keep(shared, target, got)
		}
	}
	r.remember(key, got)
	return got, nil
}

// span is a range of model years, each end nil for unbounded.
type span struct{ first, last *int }

// byEntry reaches row r's vehicle, its entry r.held of the request's
// vehicle vocabulary, in profile sp's vehicle vocabulary (or vPIC), into
// got: the entry itself when that is the profile's vocabulary, reached
// when one of its mappings holds; else through vPIC, as a translation
// from it. The mappings are checked against the row's year; without one,
// against each of the entry's year pieces in turn (yearPieces), so that
// it reaches every year it maps to and no target entry of a year it does
// not. With no decode no qualifier is checked: a route is decided only
// when the entry's mapping on it and the target's mapping (none for vPIC,
// or for the profile's own vocabulary) have no qualifier, and a vehicle
// reached by no decided route is undecided (no-decode), never accepted on
// a guess.
func (a *acceptor) byEntry(r *scoringRow, sp *scoredProfile, got *reach) error {
	v := a.vehicleVocab
	spans := []span{{}}
	if r.year == nil {
		spans = yearPieces(r.held.Mappings)
	}
	same := sp.vehicles == v
	var to []string
	if sp.vehicles != nil && !same {
		to = []string{sp.vehicles.Name}
	}
	decided := false
	for _, s := range spans {
		tr, err := a.f.Set.Translate(vocab.Query{From: vocab.From{Vocabulary: v.Name, Entry: r.entry}, To: to, ModelYear: r.year, First: s.first, Last: s.last})
		if err != nil {
			return vocabProblem(err)
		}
		switch {
		case same:
			got.mapped = got.mapped || len(tr.Spine) > 0
			decided = decided || slices.ContainsFunc(tr.Spine, func(it vocab.Reached) bool { return rowUnqualified(tr, it.Ref) })
		case sp.vehicles == nil:
			n, mapped := names(tr, nil, "")
			got.names.merge(n)
			got.mapped = got.mapped || mapped
			got.unreviewed = got.unreviewed || crossesUnreviewed(tr)
			decided = decided || slices.ContainsFunc(tr.Spine, func(it vocab.Reached) bool { return it.Ref.Model != 0 && rowUnqualified(tr, it.Ref) })
		default:
			n, mapped := names(tr, sp.vehicles, "")
			got.names.merge(n)
			got.mapped = got.mapped || mapped
			got.unreviewed = got.unreviewed || crossesUnreviewed(tr)
			decided = decided || slices.ContainsFunc(tr.To[0].Matches, func(m vocab.Match) bool {
				return slices.ContainsFunc(m.Via, func(via vocab.Via) bool { return len(via.Mapping.Qualifiers) == 0 && rowUnqualified(tr, via.Ref) })
			})
		}
	}
	if same && got.mapped {
		got.names.Entries = []map[string]string{v.FieldsOf(r.held)}
	}
	if got.mapped && !decided {
		got.why = UndecidedNoDecode
	}
	return nil
}

// yearPieces are the model years an entry of mappings mps maps to, cut at
// every mapping's first and last year, in order: within a piece each
// mapping holds for every year or for none, so a translation over it
// reaches a model only in years the entry maps to it. A piece no mapping
// holds for is left out; with no mapping of years, every year is one
// piece.
func yearPieces(mps []vocab.Mapping) []span {
	var cuts []int // the first year of each piece after the first
	for _, mp := range mps {
		if mp.First != nil {
			cuts = append(cuts, *mp.First)
		}
		if mp.Last != nil {
			cuts = append(cuts, *mp.Last+1)
		}
	}
	slices.Sort(cuts)
	cuts = slices.Compact(cuts)
	pieces := make([]span, 0, len(cuts)+1)
	for i := 0; i <= len(cuts); i++ {
		var p span
		if i > 0 {
			p.first = &cuts[i-1]
		}
		if i < len(cuts) {
			p.last = new(cuts[i] - 1)
		}
		if slices.ContainsFunc(mps, func(mp vocab.Mapping) bool {
			return (mp.First == nil || p.first != nil && *p.first >= *mp.First) && (mp.Last == nil || p.last != nil && *p.last <= *mp.Last)
		}) {
			pieces = append(pieces, p)
		}
	}
	if len(pieces) == 0 {
		return []span{{}}
	}
	return pieces
}

// rowUnqualified reports whether translation tr reaches spine entry ref by
// a mapping of its from entry with no qualifier, which holds without a
// decode.
func rowUnqualified(tr *vocab.Translation, ref vocab.Ref) bool {
	i := slices.IndexFunc(tr.Spine, func(it vocab.Reached) bool { return it.Ref == ref })
	return i >= 0 && slices.ContainsFunc(tr.Spine[i].Via, func(via vocab.Via) bool { return len(via.Mapping.Qualifiers) == 0 })
}

// part is row r's part in profile sp's part vocabulary (or spine), reached
// by its field: as the entry it is when the field's vocabulary is the
// profile's, else through the spine. A row without the field reaches it
// by a stock row's own part types; one with neither is undecided, and so
// is a field in no vocabulary the request names, or in one on another
// spine.
func (a *acceptor) part(r *scoringRow, sp *scoredProfile, field string) (*reach, error) {
	key := "part\x00" + sp.parts.Name + "\x00" + field
	if got, ok := r.cache[key]; ok {
		return got, nil
	}
	var to []string
	if sp.parts.Kind != vocab.KindSpine {
		to = []string{sp.parts.Name}
	}
	fv, v := a.fieldVocab[field], r.fields[field]
	// shared is the key a.parts keeps what the part reaches under, when
	// no vehicle changes it: its route, into sp's parts. A file's name
	// holds no NUL; the part types are each told by their length.
	var shared string
	switch {
	case !sp.sharedParts:
	case v == "" && r.partSpine == sp.spine && len(r.partTypes) > 0:
		b := append([]byte("t\x00"), sp.parts.Name...)
		for _, id := range r.partTypes {
			b = append(strconv.AppendInt(append(b, 0), int64(len(id)), 10), ':')
			b = append(b, id...)
		}
		shared = string(b)
	case v != "" && fv != nil && fv.Spine == sp.spine && fv != sp.parts && a.sharedFields[field]:
		shared = "v\x00" + sp.parts.Name + "\x00" + fv.Name + "\x00" + v
	}
	if got, ok := a.parts[shared]; ok && shared != "" {
		r.remember(key, got)
		return got, nil
	}
	got := &reach{}
	switch {
	case v == "" && r.partSpine == sp.spine && len(r.partTypes) > 0:
		for _, id := range r.partTypes {
			tr, err := a.translate(r, vocab.From{Ref: vocab.Ref{Spine: sp.spine, Target: vocab.Target{ID: id}}}, to)
			if err != nil {
				return nil, err
			}
			n, mapped := names(tr, sp.parts, sp.spine)
			got.names.merge(n)
			got.mapped = got.mapped || mapped
			got.unreviewed = got.unreviewed || crossesUnreviewed(tr)
		}
	case v == "":
		got.why = UndecidedNoField
	case fv == nil || fv.Spine != sp.spine:
		got.why = UndecidedNoRoute
	case fv == sp.parts:
		if e, ok := fv.Entry(map[string]string{fv.Fields[0]: v}); ok && len(e.Mappings) > 0 {
			got.names.Entries, got.mapped = []map[string]string{fv.FieldsOf(e)}, true
		}
	default:
		tr, err := a.translate(r, vocab.From{Vocabulary: fv.Name, Entry: map[string]string{fv.Fields[0]: v}}, to)
		if err != nil {
			return nil, err
		}
		got.names, got.mapped = names(tr, sp.parts, sp.spine)
		got.unreviewed = crossesUnreviewed(tr)
	}
	if shared != "" {
		a.parts[shared] = got
		a.memo += reachSize(shared, got)
	}
	r.remember(key, got)
	return got, nil
}

// crossesUnreviewed reports whether translation tr crossed a mapping no
// person set: one of its from entry's onto the spine, or one of a target
// entry's from the spine, whose origin is not curated (GLOSSARY
// "Reviewer"). A VIN's decode and a spine entry as the from cross none.
func crossesUnreviewed(tr *vocab.Translation) bool {
	notSet := func(via vocab.Via) bool { return via.Mapping.Origin != "curated" }
	for _, it := range tr.Spine {
		if slices.ContainsFunc(it.Via, notSet) {
			return true
		}
	}
	for _, t := range tr.To {
		for _, m := range t.Matches {
			if slices.ContainsFunc(m.Via, notSet) {
				return true
			}
		}
	}
	return false
}

func (r *scoringRow) remember(key string, got *reach) {
	if r.cache == nil {
		r.cache = map[string]*reach{}
	}
	r.cache[key] = got
}

// names are what translation tr reaches in target, a vocabulary (its
// entries) or, nil, a spine: spine's ids, or vPIC's makes and models when
// spine is "". It is mapped when it reaches an entry, an id, or a vPIC
// model.
func names(tr *vocab.Translation, target *vocab.File, spine string) (AcceptanceNames, bool) {
	var out AcceptanceNames
	if target != nil && target.Kind == vocab.KindVocabulary {
		for _, m := range tr.To[0].Matches {
			out.Entries = append(out.Entries, target.FieldsOf(m.Entry))
		}
		return out, len(out.Entries) > 0
	}
	mapped := false
	for _, it := range tr.Spine {
		if it.Ref.Spine != spine {
			continue
		}
		out.Spine = append(out.Spine, SpineEntry{SpineRef: spineRef(it.Ref), Name: it.Name, Drift: it.Drift})
		mapped = mapped || spine != "" || it.Ref.Model != 0
	}
	return out, mapped
}

// merge adds m's names to n's, each once.
func (n *AcceptanceNames) merge(m AcceptanceNames) {
	for _, e := range m.Entries {
		if !slices.ContainsFunc(n.Entries, func(f map[string]string) bool { return maps.Equal(e, f) }) {
			n.Entries = append(n.Entries, e)
		}
	}
	for _, e := range m.Spine {
		if !slices.ContainsFunc(n.Spine, func(f SpineEntry) bool { return f.SpineRef == e.SpineRef }) {
			n.Spine = append(n.Spine, e)
		}
	}
}

// finish ranks each profile's reasons, pages the rows and states the files
// used.
func (a *acceptor) finish(used map[*vocab.File]bool) {
	for _, sp := range a.profiles {
		priced := sp.out.Dollars != nil
		ranked := func(ts []tally) []AcceptanceReason {
			out := []AcceptanceReason{}
			var order []int
			for i, t := range ts {
				if t.parts+t.alsoParts > 0 {
					order = append(order, i)
				}
			}
			slices.SortStableFunc(order, func(i, j int) int {
				return cmp.Or(cmp.Compare(ts[j].dollars, ts[i].dollars), cmp.Compare(ts[j].parts, ts[i].parts))
			})
			for _, i := range order {
				rule, t := &sp.p.Rules[i], ts[i]
				r := AcceptanceReason{Reason: rule.Reason, Rule: string(rule.Kind), Field: rule.Field, Fix: rule.Fix, Parts: t.parts, Also: AcceptanceAlso{Parts: t.alsoParts}}
				if priced {
					r.Dollars, r.Also.Dollars = new(t.dollars), new(t.alsoDollars)
				}
				out = append(out, r)
			}
			return out
		}
		sp.out.Reasons, sp.out.Undecided = ranked(sp.reasons), ranked(sp.undecided)
		for i := range sp.p.Rules {
			if rule := &sp.p.Rules[i]; rule.Kind == vocab.RuleNotCarried {
				sp.out.NotCarried = append(sp.out.NotCarried, AcceptanceNotCarried{Reason: rule.Reason, Field: rule.Field, Fix: rule.Fix, Parts: sp.notCarried[i]})
			}
		}
		a.out.Profiles = append(a.out.Profiles, sp.out)
	}
	a.out.Total = a.pos
	if a.limit > 0 && a.start+a.limit < a.pos {
		a.out.Next = encodeAcceptanceCursor(a.start + a.limit)
	}
	a.out.Vocabularies = []FileVersion{}
	for f := range used {
		a.out.Vocabularies = append(a.out.Vocabularies, FileVersion{Name: f.Name, Version: f.Version})
	}
	slices.SortFunc(a.out.Vocabularies, func(f, g FileVersion) int { return cmp.Compare(f.Name, g.Name) })
}
