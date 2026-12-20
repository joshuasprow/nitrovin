package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
)

// A stock source's score (#456). A source may be a live connector, so the
// landing reads it whole only when Score it asks; the score is then kept,
// one a source and vocabulary choice, the newest winning, so that the
// page's plain links (a make, a page of vehicles, a vehicle's request)
// read the score kept and never the source. Score it again reads the
// source anew.

const (
	// stockRequestPath serves one vehicle's acceptance request of a kept
	// stock score as JSON: the source's query and vehicle=<VIN>.
	stockRequestPath = "/ui/stock/request"
	// maxKeptScores bounds the scores kept: past it, the oldest goes.
	maxKeptScores = 8
)

// keptScores are the stock scores kept, by their input's query; the zero
// value is empty and ready.
type keptScores struct {
	mu sync.Mutex
	by map[string]*stockScore
	// drop is told of a score replaced or dropped, nil for none.
	drop func(*stockScore)
}

// stockScore is one score of a stock source: when it was taken and how
// long it took, the profiles' scoreboards, the first page of its rows,
// and its rows with a VIN by vehicle, compactly.
type stockScore struct {
	// id is the score's own among the handler's (Handler.scoreIDs).
	id   uint64
	at   time.Time
	took time.Duration
	// asOf is the time the source says its rows are as of (a file's own,
	// or its oldest row's, a connector's as_of column), "" when it says
	// none.
	asOf     string
	profiles []contract.AcceptanceProfile
	total    int
	rows     []contract.AcceptanceRowResult
	fields   *fieldTable
	vehicles []stockVehicle
	byVIN    map[string]int
	// all are every row's fields in fields (a row with no VIN's as it
	// opens in the lanes, its catalog vehicle and year among them), and
	// what the search reads of each beside them (search.go, which builds
	// its index from them on the first search): partners, each row's
	// verdicts' codes (a row of len(partners) a row) and the fixes they
	// name, and each row's vehicle names, one of nameSets. All empty for
	// a source that failed part way.
	all      [][]string
	partners []string
	codes    []uint16
	fixes    *fixTable
	names    []uint32
	nameSets []nameSet
	// verdicts are each row's verdict for each partner (a row of
	// len(partners) a row), each its place in vtable, which holds every
	// distinct verdict once, its dollars left out; dollars are each
	// verdict's dollars, in the same places, nil for an unpriced source.
	// selfNamed marks the rows whose vehicle the source names itself (its
	// own decode, or a catalog vehicle where no VIN decodes), which a
	// request's rows cannot carry. byFields is each row's place by its fields as the lanes'
	// link to it sends them (fieldsKey), the first of rows alike. Every
	// figure of a row the page draws is read from these, never scored
	// again (answer, verdict).
	verdicts  []uint32
	vtable    []contract.AcceptanceVerdict
	dollars   []contract.Dollars
	selfNamed []bool
	byFields  map[uint64]int32
	// unknown are the parts each partner can't tell yet, by the fix that
	// would tell: Fix first's.
	unknown unknownTally
	// examples are the parts each fix names, from every row.
	examples *exampleRows
}

// stockVehicle is one VIN of a scored stock source: its rows, by their
// place in all, whose fields its card's request sends.
type stockVehicle struct {
	vin  string
	rows []int32
}

// fieldTable holds rows' fields compactly: each row a slice of values in
// the order of keys, the field names as first seen, every value interned,
// so that the many rows sharing a make, a location or a code share it.
type fieldTable struct {
	keys   []string
	at     map[string]int
	intern map[string]string
}

func newFieldTable() *fieldTable {
	return &fieldTable{at: map[string]int{}, intern: map[string]string{}}
}

// row is f in the table's terms.
func (t *fieldTable) row(f map[string]string) []string {
	for k := range f {
		if _, ok := t.at[k]; !ok {
			t.at[k] = len(t.keys)
			t.keys = append(t.keys, k)
		}
	}
	out := make([]string, len(t.keys))
	for k, v := range f {
		s, ok := t.intern[v]
		if !ok {
			s = v
			t.intern[v] = v
		}
		out[t.at[k]] = s
	}
	return out
}

// fields is row as a row's fields again.
func (t *fieldTable) fields(row []string) map[string]string {
	f := make(map[string]string, len(row))
	for i, v := range row {
		if v != "" {
			f[t.keys[i]] = v
		}
	}
	return f
}

// get is the score kept for key, nil for none.
func (k *keptScores) get(key string) *stockScore {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.by[key]
}

// put keeps s for key, in place of the one before it; past
// maxKeptScores the oldest goes. A score replaced or dropped is handed to
// k.drop, when set: its search index goes with it.
func (k *keptScores) put(key string, s *stockScore) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.by == nil {
		k.by = map[string]*stockScore{}
	}
	if old := k.by[key]; old != nil && old != s && k.drop != nil {
		k.drop(old)
	}
	k.by[key] = s
	for len(k.by) > maxKeptScores {
		oldest := ""
		for key, s := range k.by {
			if oldest == "" || s.at.Before(k.by[oldest].at) {
				oldest = key
			}
		}
		if k.drop != nil {
			k.drop(k.by[oldest])
		}
		delete(k.by, oldest)
	}
}

// lookup is row's field by name, "" for none: a row's fields read in
// place, no map made.
func (t *fieldTable) lookup(row []string) func(string) string {
	return func(k string) string {
		if i, ok := t.at[k]; ok && i < len(row) {
			return row[i]
		}
		return ""
	}
}

// scoreStock reads input's stock source whole, in one pass that hands
// back each row's verdicts as it is scored (contract.AcceptanceRequest's
// Each), and keeps the score: the first page of rows, which the other
// parts the lanes offer come from; the first few parts of every fix,
// which the fixes name; each VIN's rows' fields, which its card's
// request sends; and what the search reads of every row; never the
// whole answer. A source that failed part way keeps no rows.
func (h *Handler) scoreStock(r *http.Request, input *landingInput) (*stockScore, error) {
	start := h.now()
	s := &stockScore{id: h.scoreIDs.Add(1), fields: newFieldTable(), byVIN: map[string]int{}, fixes: newFixTable(), unknown: unknownTally{}, examples: &exampleRows{}, byFields: map[uint64]int32{}}
	sets := map[string]uint32{}
	vat := map[string]uint32{}
	names := map[string]contract.AcceptanceNames{}
	hits := map[string][]contract.AcceptanceRuleHit{}
	specs, err := h.laneSpecs(input, nil)
	if err != nil {
		return nil, err
	}
	yard := specs[slices.IndexFunc(specs, func(s *laneSpec) bool { return s.ID == yardLane })]
	req := input.req
	req.Limit = contract.Value(int32(0))
	req.Each = func(row contract.AcceptanceRowResult) error {
		if len(s.rows) < int(landingPage) {
			s.rows = append(s.rows, row)
		}
		s.unknown.add(row)
		s.examples.add(row)
		if s.partners == nil {
			for _, v := range row.Verdicts {
				s.partners = append(s.partners, v.Profile)
			}
		}
		vin := row.Fields["vin"]
		f := row.Fields
		if vin == "" {
			f = openFields(row)
		}
		at := int32(len(s.all))
		s.all = append(s.all, s.fields.row(f))
		for i, v := range row.Verdicts {
			s.codes = append(s.codes, s.fixes.code(v))
			if at == 0 && i == 0 && v.Dollars != nil {
				s.dollars = []contract.Dollars{}
			}
			if s.dollars != nil {
				d := contract.Dollars(0)
				if v.Dollars != nil {
					d = *v.Dollars
				}
				s.dollars = append(s.dollars, d)
			}
			v.Dollars = nil
			key, err := json.Marshal(v)
			if err != nil { // the answer's own values: unreachable
				panic(err)
			}
			id, ok := vat[string(key)]
			if !ok {
				// Verdicts alike but for their names or rules share
				// those, each held once.
				v.Vehicle, v.Part = shared(names, v.Vehicle), shared(names, v.Part)
				v.Reasons, v.Undecided = shared(hits, v.Reasons), shared(hits, v.Undecided)
				id = uint32(len(s.vtable))
				vat[string(key)] = id
				s.vtable = append(s.vtable, v)
			}
			s.verdicts = append(s.verdicts, id)
		}
		s.selfNamed = append(s.selfNamed, row.SourceDecoded || row.Decoded == nil && row.Vehicle != nil)
		// A row opens in the lanes by its fields, its catalog vehicle
		// among them (openFields) or not (its vehicle's page, from all).
		for _, of := range []map[string]string{openFields(row), f} {
			fields, _ := carried(of)
			k := fieldsKey(rowFields(fields, yard))
			if _, ok := s.byFields[k]; !ok {
				s.byFields[k] = at
			}
		}
		ns := namesOf(row, f)
		key := fmt.Sprint(ns)
		id, ok := sets[key]
		if !ok {
			id = uint32(len(s.nameSets))
			sets[key] = id
			s.nameSets = append(s.nameSets, ns)
		}
		s.names = append(s.names, id)
		if vin != "" {
			i, ok := s.byVIN[vin]
			if !ok {
				i = len(s.vehicles)
				s.byVIN[vin] = i
				s.vehicles = append(s.vehicles, stockVehicle{vin: vin})
			}
			s.vehicles[i].rows = append(s.vehicles[i].rows, at)
		}
		return nil
	}
	a, err := h.p.Acceptance(r.Context(), req)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(a.Sources, func(src contract.AcceptanceSource) bool { return src.Status != contract.StockAvailable }) {
		s.rows, s.vehicles, s.byVIN, s.examples = nil, nil, map[string]int{}, &exampleRows{}
		s.all, s.codes, s.names = nil, nil, nil
		s.verdicts, s.vtable, s.dollars, s.selfNamed, s.byFields = nil, nil, nil, nil, map[uint64]int32{}
	}
	s.profiles, s.total, s.at, s.took = a.Profiles, a.Total, h.now(), h.now().Sub(start)
	for _, src := range a.Sources {
		if src.Kind != "rows" && src.AsOf != "" {
			s.asOf = src.AsOf
			break
		}
	}
	h.kept.put(input.query.Encode(), s)
	return s, nil
}

// shared is v as held in held, by its JSON: the first alike, else v.
func shared[T any](held map[string]T, v T) T {
	key, err := json.Marshal(v)
	if err != nil { // the answer's own values: unreachable
		panic(err)
	}
	if h, ok := held[string(key)]; ok {
		return h
	}
	held[string(key)] = v
	return v
}

// fieldsKey is the yard lane's fields q names (fieldPrefix), as the lanes
// read them (sourceOf): each trimmed, a VIN in capitals.
func fieldsKey(q url.Values) uint64 {
	h := fnv.New64a()
	for _, k := range slices.Sorted(maps.Keys(q)) {
		if !strings.HasPrefix(k, fieldPrefix) {
			continue
		}
		v := strings.TrimSpace(q.Get(k))
		if v == "" {
			continue
		}
		if k == fieldPrefix+"vin" {
			v = strings.ToUpper(v)
		}
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write([]byte(v))
		h.Write([]byte{0})
	}
	return h.Sum64()
}

// verdict is row at's verdict for partner j of s, as its score read it.
func (s *stockScore) verdict(at, j int) contract.AcceptanceVerdict {
	w := len(s.partners)
	v := s.vtable[s.verdicts[at*w+j]]
	if s.dollars != nil {
		v.Dollars = new(s.dollars[at*w+j])
	}
	return v
}

// answer is the acceptance of rows of s, as its score read them: their
// fields and verdicts, and each partner's scoreboard over them, never
// scored again. A request that sends them again as rows decodes a
// vehicle the source names itself (selfNamed) from its VIN instead.
func (s *stockScore) answer(rows []int32) contract.Acceptance {
	a := contract.Acceptance{Total: len(rows)}
	for j, name := range s.partners {
		p := contract.AcceptanceProfile{Name: name}
		if s.dollars != nil {
			p.Dollars = &contract.AcceptanceDollars{}
		}
		for _, at := range rows {
			v := s.verdict(int(at), j)
			p.Parts.Total++
			d := contract.Dollars(0)
			if v.Dollars != nil {
				d = *v.Dollars
				p.Dollars.Total += d
			}
			switch v.Verdict {
			case contract.VerdictAccepted:
				p.Parts.Accepted++
				if p.Dollars != nil {
					p.Dollars.Accepted += d
				}
			case contract.VerdictDropped:
				p.Parts.Dropped++
				if p.Dollars != nil {
					p.Dollars.Dropped += d
				}
			default:
				p.Parts.Unknown++
				if p.Dollars != nil {
					p.Dollars.Unknown += d
				}
			}
		}
		a.Profiles = append(a.Profiles, p)
	}
	for _, at := range rows {
		r := contract.AcceptanceRowResult{Row: int(at), Fields: s.fields.fields(s.all[at]), Verdicts: make([]contract.AcceptanceVerdict, len(s.partners))}
		for j := range s.partners {
			r.Verdicts[j] = s.verdict(int(at), j)
		}
		a.Rows = append(a.Rows, r)
	}
	return a
}

// selfNamedOf reports whether any of rows is a vehicle the source names
// itself, which a request's rows cannot carry.
func (s *stockScore) selfNamedOf(rows []int32) bool {
	return slices.ContainsFunc(rows, func(at int32) bool { return s.selfNamed[at] })
}

// selfNamedNote is what a request of rows the source names itself says:
// sent again, their VIN is decoded.
const selfNamedNote = "This source names its vehicles itself; a request sent again decodes the VIN."

// vehicleRequest is the acceptance request of vehicle i of s: its rows'
// fields, through input's vocabularies.
func (s *stockScore) vehicleRequest(input *landingInput, i int) contract.AcceptanceRequest {
	v := s.vehicles[i]
	req := input.asRows(contract.AcceptanceRequest{Rows: make([]contract.AcceptanceRow, len(v.rows)), Vocabularies: input.req.Vocabularies, Limit: contract.Value(int32(len(v.rows)))})
	for j, at := range v.rows {
		req.Rows[j] = contract.AcceptanceRow{Fields: s.fields.fields(s.all[at])}
	}
	return req
}

// stockRequest is GET /ui/stock/request: one vehicle's acceptance request
// body of a stock source's kept score, as JSON.
func (h *Handler) stockRequest(r *http.Request) (view, error) {
	q := r.URL.Query()
	vin := q.Get(vehicleParam)
	q.Del(vehicleParam)
	in, err := h.inventoryInputsOf()
	if err != nil {
		return view{}, err
	}
	if q.Get("source") == "" {
		return view{}, &pageError{Status: http.StatusNotFound, Message: "A vehicle's request names its stock source (source=)."}
	}
	input, err := h.landingSource(q, in)
	if err != nil {
		return view{}, err
	}
	s, i, err := h.keptVehicle(input, vin)
	if err != nil {
		return view{}, err
	}
	body, err := acceptanceJSON(s.vehicleRequest(input, i))
	if err != nil {
		return view{}, err
	}
	return view{raw: body, rawType: "application/json"}, nil
}

// errSampled stops a source's sample (sourceChoice) once it has enough
// rows.
var errSampled = errors.New("sampled")

// sourceChoice is the vocabulary choice stock source name opens on when
// its URL names none: each field's vocabulary the one most of its first
// rows' values (guessSample) are entries of, as a visitor's file's is
// guessed (guessVocabulary), "" when none has more than half. It is
// guessed once a source and kept: those first rows are the one read of a
// source a visit makes.
func (h *Handler) sourceChoice(name string) (vocabChoice, error) {
	if c, ok := h.choices.Load(name); ok {
		return c.(vocabChoice), nil
	}
	var rows []map[string]string
	_, err := h.p.Acceptance(context.Background(), contract.AcceptanceRequest{Stock: []string{name}, Limit: contract.Value(int32(0)), Each: func(r contract.AcceptanceRowResult) error {
		rows = append(rows, r.Fields)
		if len(rows) >= guessSample {
			return errSampled
		}
		return nil
	}})
	if err != nil && !errors.Is(err, errSampled) {
		return vocabChoice{}, err
	}
	cat, err := h.catalog()
	if err != nil {
		return vocabChoice{}, err
	}
	// entries is how many of rows name an entry of vocabulary of, read
	// by where of a row ("" for none).
	entries := func(of string, where func(row map[string]string) map[string]string) (int, error) {
		n := 0
		for _, row := range rows {
			w := where(row)
			if w == nil {
				continue
			}
			l, err := h.listAll(contract.ListRequest{Of: of, Where: w, Limit: 1})
			if err != nil {
				return 0, err
			}
			if len(l.Entries) > 0 {
				n++
			}
		}
		return n, nil
	}
	best := func(names []string, where func(name string) func(map[string]string) map[string]string) (string, error) {
		pick, most := "", 0
		for _, n := range names {
			got, err := entries(n, where(n))
			if err != nil {
				return "", err
			}
			if got > most {
				pick, most = n, got
			}
		}
		if most*2 <= len(rows) {
			return "", nil
		}
		return pick, nil
	}
	parts := fieldVocabularies(cat)
	part := func(field string) (string, error) {
		var names []string
		for _, p := range parts {
			names = append(names, p.Name)
		}
		return best(names, func(name string) func(map[string]string) map[string]string {
			i := slices.IndexFunc(parts, func(p fieldVocabulary) bool { return p.Name == name })
			return func(row map[string]string) map[string]string {
				if v := row[field]; v != "" {
					return map[string]string{parts[i].Field: v}
				}
				return nil
			}
		})
	}
	var c vocabChoice
	if c.PartCode, err = part("part_code"); err != nil {
		return vocabChoice{}, err
	}
	if c.Interchange, err = part("interchange"); err != nil {
		return vocabChoice{}, err
	}
	vehicles := vehicleChoices(cat)
	var names []string
	for _, v := range vehicles {
		names = append(names, v.Name)
	}
	if c.Vehicle, err = best(names, func(name string) func(map[string]string) map[string]string {
		fields := vehicleFields(name, vehicles)
		return func(row map[string]string) map[string]string {
			w := map[string]string{}
			for _, f := range fields {
				if row[f] == "" {
					return nil
				}
				w[f] = row[f]
			}
			return w
		}
	}); err != nil {
		return vocabChoice{}, err
	}
	h.choices.Store(name, c)
	return c, nil
}
