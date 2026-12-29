package ui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/joshuasprow/nitrovin/pkg/contract"
)

// A stock source's score (#456). A source may be a live connector, so the
// landing reads it whole only when Score it asks; the score is then kept,
// one a source and vocabulary choice, the newest winning, so that the
// page's plain links (a make, a page of vehicles, a vehicle's request)
// read the score kept and never the source. Score it again reads the
// source anew. A server scores each source itself as it starts
// (ScoreSources, #545), trying again one that could not be read (#554),
// so a visit finds a score kept; a score asked for
// while another of the same source and choice is being read waits for
// that one (keptScores.fly), never reading the source twice at once.

const (
	// stockRequestPath serves one vehicle's acceptance request of a kept
	// stock score as JSON: the source's query and vehicle=<VIN>.
	stockRequestPath = "/ui/stock/request"
	// maxKeptScores bounds the scores kept: past it, the oldest goes.
	maxKeptScores = 8
	// scoreAgainFirst is how long ScoreSources waits before it first
	// tries again the sources it could not read; each wait after is
	// twice the one before, scoreAgainMost at most (#554).
	scoreAgainFirst = 5 * time.Second
	scoreAgainMost  = 5 * time.Minute
)

// keptScores are the stock scores kept, by their input's query; the zero
// value is empty and ready.
type keptScores struct {
	mu sync.Mutex
	by map[string]*stockScore
	// drop is told of a score replaced or dropped, nil for none.
	drop func(*stockScore)
	// flights are the scores being read now, by the same key.
	flights map[string]*scoreFlight
}

// scoreFlight is one reading of a stock source for a score: done closes
// once s and err are what it came to.
type scoreFlight struct {
	done chan struct{}
	s    *stockScore
	err  error
}

// fly is the reading of key's score under way, and whether it is the
// caller's to make: with none under way, a new one, which the caller
// reads and then lands.
func (k *keptScores) fly(key string) (f *scoreFlight, mine bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if f := k.flights[key]; f != nil {
		return f, false
	}
	if k.flights == nil {
		k.flights = map[string]*scoreFlight{}
	}
	f = &scoreFlight{done: make(chan struct{})}
	k.flights[key] = f
	return f, true
}

// land ends f, key's reading, for those waiting on it.
func (k *keptScores) land(key string, f *scoreFlight) {
	k.mu.Lock()
	delete(k.flights, key)
	k.mu.Unlock()
	close(f.done)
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
	asOf string
	// unread is why the source could not be read whole, in the source's
	// own words and after its name, "" for a source read whole.
	unread string
	// unreadFinal says no later reading clears unread: the source
	// cannot list its rows (contract.AcceptanceCannotList).
	unreadFinal bool
	profiles    []contract.AcceptanceProfile
	total       int
	rows        []contract.AcceptanceRowResult
	fields      *fieldTable
	vehicles    []stockVehicle
	byVIN       map[string]int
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
	// distinct verdict once, as its rules' place in ruleRuns and its
	// names' in nameList. A priced source's verdict counts its row's
	// price, but where oddDollars, by the same place, says otherwise (a
	// placeholder price counts $0). selfNamed marks the rows whose
	// vehicle the source names itself (its own decode, or a catalog
	// vehicle where no VIN decodes), which a request's rows cannot carry.
	// Every figure of a row the page draws is read from these, never
	// scored again (answer, verdict).
	verdicts   []uint32
	vtable     []verdictKey
	ruleRuns   []ruleRun
	nameList   []contract.AcceptanceNames
	priced     bool
	oddDollars map[int]contract.Dollars
	selfNamed  []bool
	// catalog is each row's catalog vehicle and year its fields hold
	// none of, its place in catalogs (0 for none; nil while every row's
	// is none): with all, the fields its lanes' link sends (linkFields).
	catalog  []uint32
	catalogs []catalogVehicle
	// byFields is built the first time a lane asks (rowOf).
	byFields     map[uint64]int32
	byFieldsOnce sync.Once
	// unknown are the parts each partner can't tell yet, by the fix that
	// would tell: Fix first's.
	unknown unknownTally
}

// catalogVehicle is a row's catalog vehicle and year as openFields
// writes them.
type catalogVehicle struct{ vehicle, year string }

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

// scoreStock scores input's stock source whole (readScore) and keeps the
// score. A score of the same source and vocabulary choice already being
// read is waited for and answered in its place, when it read the source
// whole; one that did not is read again. partial keeps the score of a
// source that could not be read whole, as Score it does, whose page says
// so; without it such a score is answered and not kept.
func (h *Handler) scoreStock(ctx context.Context, input *landingInput, partial bool) (*stockScore, error) {
	key := input.query.Encode()
	for {
		f, mine := h.kept.fly(key)
		if mine {
			defer h.kept.land(key, f)
			if f.s, f.err = h.readScore(ctx, input); f.err != nil {
				return nil, f.err
			}
			if partial || f.s.unread == "" {
				h.kept.put(key, f.s)
			}
			return f.s, nil
		}
		select {
		case <-f.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if f.err == nil && f.s != nil && f.s.unread == "" {
			return f.s, nil
		}
	}
}

// SourceScored is what ScoreSources came to with one stock source: how
// many rows its score holds and how long it took, or Err, why the
// handler keeps no score of it. Again says ScoreSources tries a source
// with an Err again, and reports it once more, when that comes to a
// score or to an Err it does not try again.
type SourceScored struct {
	Name  string
	Rows  int
	Took  time.Duration
	Err   error
	Again bool
}

// ScoreSources scores each of the server's stock sources, one at a
// time and in load order, with the vocabulary choice its address opens
// on when it names none (sourceChoice), and keeps each score as Score it
// does, under the key that address reads: the source's landing then
// opens scored, with nobody having asked (#545). report is told what
// each came to. A source that cannot be read whole keeps no score and
// no guess made of it, so its page is as it was: not scored yet. At
// most maxKeptScores are scored, the bound of the scores kept; the
// sources past them are left to Score it.
//
// A source that was unavailable is tried again (#554), after the
// others: wait is asked to let scoreAgainFirst pass, then twice that,
// up to scoreAgainMost, and after each wait every source still unread
// is tried once, in order. Such a source is reported at its first
// failure, with Again set, and when it is scored; the failures between
// are not reported. One a request scored meanwhile, whose score is kept
// under its address's key, is read no more and reported no more. A
// refusal, a fault and a source that cannot list its rows are not tried
// again: no later reading clears them.
//
// It returns when every source is scored or refused for good, or when
// ctx ends or wait answers an error, which also ends the reading under
// way. The browser's handler scores nothing.
func (h *Handler) ScoreSources(ctx context.Context, wait func(context.Context, time.Duration) error, report func(SourceScored)) {
	if h.b == nil {
		return
	}
	inputs := func() inventoryInputs {
		in, err := h.inventoryInputsOf()
		if err != nil { // only a browser's files fail to list, and this is the server: unreachable
			panic(err)
		}
		return in
	}
	in := inputs()
	// kept counts the sources scored and those tried again, each of
	// which a kept score's place waits for.
	kept := 0
	var again []string
	for _, src := range in.Sources {
		if ctx.Err() != nil {
			return
		}
		if kept == maxKeptScores {
			report(SourceScored{Name: src.Name, Err: fmt.Errorf("left to Score it: a server keeps %d scores at most", maxKeptScores)})
			continue
		}
		out := h.scoreOnce(ctx, in, src.Name)
		if ctx.Err() != nil {
			return // ended, not failed
		}
		if out.Err == nil || out.Again {
			kept++
		}
		if out.Again {
			again = append(again, src.Name)
		}
		report(out)
	}
	for d := scoreAgainFirst; len(again) > 0; d = min(2*d, scoreAgainMost) {
		if wait(ctx, d) != nil || ctx.Err() != nil {
			return
		}
		in = inputs()
		still := again[:0]
		for _, name := range again {
			if h.scoredSince(in, name) {
				continue
			}
			out := h.scoreOnce(ctx, in, name)
			if ctx.Err() != nil {
				return
			}
			if out.Again {
				still = append(still, name)
				continue
			}
			report(out)
		}
		again = still
	}
}

// scoreOnce is one try at stock source name's score for ScoreSources.
func (h *Handler) scoreOnce(ctx context.Context, in inventoryInputs, name string) SourceScored {
	out := SourceScored{Name: name}
	s, err := h.scoreSource(ctx, in, name)
	switch {
	case err != nil:
		out.Err = err
	case s.unread != "":
		out.Err, out.Again = errors.New(s.unread), !s.unreadFinal
	default:
		out.Rows, out.Took = s.total, s.took
	}
	if out.Err != nil {
		// What was guessed of a source that could not be read is
		// guessed again once it can.
		h.choices.Delete(name)
		h.rowFields.Delete(name)
	}
	return out
}

// scoredSince reports whether a request scored stock source name whole
// since ScoreSources last failed to: a score is kept under the key its
// bare address reads. It reads nothing of the source: with no
// vocabulary choice kept, which a request's visit guesses and keeps, no
// request came. Without such a score, what a visit guessed of the
// source while it could not be read is forgotten, to be guessed of its
// rows.
func (h *Handler) scoredSince(in inventoryInputs, name string) bool {
	if _, ok := h.choices.Load(name); ok {
		if input, err := h.landingSource(url.Values{"source": {name}}, in); err == nil {
			if s := h.kept.get(input.query.Encode()); s != nil && s.unread == "" {
				return true
			}
		}
	}
	h.choices.Delete(name)
	h.rowFields.Delete(name)
	return false
}

// scoreSource is stock source name's score as its bare address asks it,
// kept when the source was read whole. A panic is its error, with its
// stack: the server stays up.
func (h *Handler) scoreSource(ctx context.Context, in inventoryInputs, name string) (s *stockScore, err error) {
	defer func() {
		if v := recover(); v != nil {
			s, err = nil, fmt.Errorf("panic: %v\n%s", v, contract.PanicStack(v))
		}
	}()
	input, err := h.landingSource(url.Values{"source": {name}}, in)
	if err != nil {
		return nil, err
	}
	return h.scoreStock(ctx, input, false)
}

// readScore reads input's stock source whole, in one pass that hands
// back each row's verdicts as it is scored (contract.AcceptanceRequest's
// Each), into a score: the first page of rows, which the other
// parts the lanes offer come from; the first few parts of every fix,
// which the fixes name; each VIN's rows' fields, which its card's
// request sends; and what the search reads of every row; never the
// whole answer. A source that failed part way keeps no rows, and its
// score says why (unread). ctx bounds its stock lookups.
func (h *Handler) readScore(ctx context.Context, input *landingInput) (*stockScore, error) {
	start := h.now()
	s := &stockScore{id: h.scoreIDs.Add(1), fields: newFieldTable(), byVIN: map[string]int{}, fixes: newFixTable(), unknown: unknownTally{}, catalogs: []catalogVehicle{{}}}
	sets := map[string]uint32{}
	vat := map[verdictKey]uint32{}
	names := newNameTable()
	cat := map[catalogVehicle]uint32{}
	vehicleText := map[string]string{}
	rules := &ruleTable{at: map[string]uint32{}, none: -1}
	req := input.req
	req.Limit = contract.Value(int32(0))
	req.Each = func(row contract.AcceptanceRowResult) error {
		if len(s.rows) < int(landingPage) {
			s.rows = append(s.rows, row)
		}
		s.unknown.add(row)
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
		if at == 0 && len(row.Verdicts) > 0 && row.Verdicts[0].Dollars != nil {
			s.priced, s.oddDollars = true, map[int]contract.Dollars{}
		}
		price := contract.Dollars(0)
		if s.priced {
			price = s.price(int(at))
		}
		for i, v := range row.Verdicts {
			code := s.fixes.code(v)
			s.codes = append(s.codes, code)
			if s.priced && v.Dollars != nil && *v.Dollars != price {
				s.oddDollars[int(at)*len(row.Verdicts)+i] = *v.Dollars
			}
			key := keyOf(v, i, code, rules, names)
			id, ok := vat[key]
			if !ok {
				id = uint32(len(s.vtable))
				vat[key] = id
				s.vtable = append(s.vtable, key)
			}
			s.verdicts = append(s.verdicts, id)
		}
		s.selfNamed = append(s.selfNamed, row.SourceDecoded || row.Decoded == nil && row.Vehicle != nil)
		// A row with a VIN keeps its own fields alone; its link adds its
		// catalog vehicle and year (openFields), kept beside.
		var c catalogVehicle
		if vin != "" {
			if row.Vehicle != nil && f["vehicle"] == "" {
				// Rows of a catalog vehicle write it once.
				names.buf = names.appendEntry(names.buf[:0], row.Vehicle)
				if c.vehicle = vehicleText[string(names.buf)]; c.vehicle == "" {
					v := url.Values{}
					for k, x := range row.Vehicle {
						v.Set(k, x)
					}
					c.vehicle = v.Encode()
					vehicleText[string(names.buf)] = c.vehicle
				}
			}
			if row.Year != nil && f["year"] == "" {
				c.year = strconv.Itoa(*row.Year)
			}
		}
		if c != (catalogVehicle{}) && s.catalog == nil {
			s.catalog = make([]uint32, at, cap(s.all))
		}
		if s.catalog != nil {
			id := uint32(0)
			if c != (catalogVehicle{}) {
				var ok bool
				if id, ok = cat[c]; !ok {
					id = uint32(len(s.catalogs))
					cat[c] = id
					s.catalogs = append(s.catalogs, c)
				}
			}
			s.catalog = append(s.catalog, id)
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
	a, err := h.p.Acceptance(ctx, req)
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(a.Sources, func(src contract.AcceptanceSource) bool { return src.Status != contract.StockAvailable }); i >= 0 {
		src := a.Sources[i]
		s.unread = strings.Join(strings.Fields(src.Name+" "+src.Connector+" "+src.Status), " ") + ": " + src.Reason
		s.unreadFinal = src.Reason == contract.AcceptanceCannotList
		s.rows, s.vehicles, s.byVIN = nil, nil, map[string]int{}
		s.all, s.codes, s.names = nil, nil, nil
		s.verdicts, s.vtable, s.oddDollars, s.selfNamed, s.catalog = nil, nil, nil, nil, nil
	} else {
		s.ruleRuns, s.nameList = rules.runs, names.names
	}
	s.profiles, s.total, s.at, s.took = a.Profiles, a.Total, h.now(), h.now().Sub(start)
	for _, src := range a.Sources {
		if src.Kind != "rows" && src.AsOf != "" {
			s.asOf = src.AsOf
			break
		}
	}
	return s, nil
}

// verdictKey is a verdict as the score keeps it, verdicts alike kept
// once: its partner's place and its verdict (fixTable's code's low
// bits), its rules and the fields it does not carry by their place in a
// ruleTable, and its names by theirs in a nameTable.
type verdictKey struct {
	partner, verdict     uint16
	rules, vehicle, part uint32
}

// ruleTable holds a score's runs of rules, each alike once, by their
// words.
type ruleTable struct {
	at   map[string]uint32
	runs []ruleRun
	buf  []byte
	// none is the place of no rules at all, -1 until one is met.
	none int
}

// ruleRun is a verdict's rules and the fields it does not carry.
type ruleRun struct {
	reasons, undecided []contract.AcceptanceRuleHit
	notCarried         []string
}

// id is the place of v's rules and the fields it does not carry, read
// into t's scratch: a run seen before costs no allocation.
func (t *ruleTable) id(v contract.AcceptanceVerdict) uint32 {
	if len(v.Reasons) == 0 && len(v.Undecided) == 0 && len(v.NotCarried) == 0 && t.none >= 0 {
		return uint32(t.none)
	}
	b := t.buf[:0]
	for _, hs := range [][]contract.AcceptanceRuleHit{v.Reasons, v.Undecided} {
		for _, h := range hs {
			b = append(append(append(append(append(append(append(b, h.Reason...), 0), h.Field...), 0), h.Fix...), 0), h.Why...)
			b = append(b, 1)
		}
		b = append(b, 2)
	}
	for _, f := range v.NotCarried {
		b = append(append(b, f...), 1)
	}
	t.buf = b
	if id, ok := t.at[string(b)]; ok {
		return id
	}
	id := uint32(len(t.runs))
	t.at[string(b)] = id
	t.runs = append(t.runs, ruleRun{v.Reasons, v.Undecided, v.NotCarried})
	if len(v.Reasons) == 0 && len(v.Undecided) == 0 && len(v.NotCarried) == 0 {
		t.none = int(id)
	}
	return id
}

// keyOf is v's verdictKey, partner j's of a row, whose code is code,
// its rules held in rules and its names in names.
func keyOf(v contract.AcceptanceVerdict, j int, code uint16, rules *ruleTable, names *nameTable) verdictKey {
	return verdictKey{partner: uint16(j), verdict: code & 3, rules: rules.id(v), vehicle: names.id(v.Vehicle), part: names.id(v.Part)}
}

// nameTable holds the names a score's verdicts give, each alike once.
// Rows that reach the same names often share them (contract's reach):
// names are found by where they are held first, by their words only
// when held somewhere new.
type nameTable struct {
	at    map[namesAt]uint32
	byKey map[string]uint32
	names []contract.AcceptanceNames
	// buf and keys are scratch, reused.
	buf  []byte
	keys []string
}

// namesAt is where a verdict's names are held.
type namesAt struct {
	entries *map[string]string
	spine   *contract.SpineEntry
	n, m    int
}

// nameTablePlaces is how many places a nameTable keeps at once.
const nameTablePlaces = 1 << 12

func newNameTable() *nameTable {
	return &nameTable{at: map[namesAt]uint32{}, byKey: map[string]uint32{}}
}

// id is n's place in t, held there the first time.
func (t *nameTable) id(n contract.AcceptanceNames) uint32 {
	where := namesAt{unsafe.SliceData(n.Entries), unsafe.SliceData(n.Spine), len(n.Entries), len(n.Spine)}
	if id, ok := t.at[where]; ok {
		return id
	}
	t.buf = t.appendNames(t.buf[:0], n)
	id, ok := t.byKey[string(t.buf)]
	if !ok {
		id = uint32(len(t.names))
		t.byKey[string(t.buf)] = id
		t.names = append(t.names, n)
	}
	if len(t.at) == nameTablePlaces {
		// Rows near each other share their names' places; older
		// places are seldom met again.
		clear(t.at)
	}
	t.at[where] = id
	return id
}

// appendNames appends n's words to b, every field of it, so names alike
// append alike.
func (t *nameTable) appendNames(b []byte, n contract.AcceptanceNames) []byte {
	for _, e := range n.Entries {
		b = t.appendEntry(b, e)
	}
	b = append(b, 2)
	for _, s := range n.Spine {
		b = append(appendRef(b, s.SpineRef), s.Name...)
		b = append(b, 0)
		if s.Drift {
			b = append(b, 'd')
		}
		if s.Under != nil {
			b = appendRef(append(b, 'u'), *s.Under)
		}
		for _, y := range s.Years {
			b = appendNull(strconv.AppendInt(append(b, 'y'), int64(y.First), 10), y.Last)
		}
		for _, v := range s.Via {
			b = appendRef(append(b, 'v'), v.SpineRef)
			b = appendNull(appendNull(b, v.First), v.Last)
			b = append(append(append(append(b, v.Origin...), 0), v.Note...), 0)
			b = appendUnconfirmed(b, v.Unconfirmed)
		}
		b = append(appendUnconfirmed(b, s.Unconfirmed), 3)
	}
	return b
}

// appendEntry appends an entry's fields to b, by name.
func (t *nameTable) appendEntry(b []byte, e map[string]string) []byte {
	keys := t.keys[:0]
	for k := range e {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		b = append(append(append(append(b, k...), 0), e[k]...), 0)
	}
	t.keys = keys
	return append(b, 1)
}

func appendRef(b []byte, r contract.SpineRef) []byte {
	b = strconv.AppendInt(append(strconv.AppendInt(b, int64(r.Make), 10), ','), int64(r.Model), 10)
	return append(append(append(append(append(append(append(b, 0), r.Ext...), 0), r.Spine...), 0), r.ID...), 0)
}

func appendNull(b []byte, n contract.Null[int32]) []byte {
	if !n.Valid {
		return append(b, '-')
	}
	return append(strconv.AppendInt(b, int64(n.V), 10), ',')
}

func appendUnconfirmed(b []byte, u contract.Unconfirmed) []byte {
	for _, e := range u.Elements {
		b = append(strconv.AppendInt(b, int64(e), 10), ',')
	}
	if u.ModelYear {
		b = append(b, 'm')
	}
	return append(b, 0)
}

// fieldHash is one of the yard lane's fields, field (no fieldPrefix) and
// value, hashed as the lanes read it (sourceOf): trimmed, a VIN in
// capitals; 0 for none. A row's key is the sum of its fields', in any
// order (fieldsKey, rowKey).
func fieldHash(field, value string) uint64 {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if field == "vin" {
		value = strings.ToUpper(value)
	}
	const prime = 1099511628211
	h := uint64(14695981039346656037)
	for i := range len(field) {
		h = (h ^ uint64(field[i])) * prime
	}
	h *= prime
	for i := range len(value) {
		h = (h ^ uint64(value[i])) * prime
	}
	// splitmix64's finisher: summed keys stay apart.
	h ^= h >> 30
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	h *= 0x94d049bb133111eb
	return h ^ h>>31
}

// fieldsKey is the yard lane's fields q names (fieldPrefix).
func fieldsKey(q url.Values) uint64 {
	var k uint64
	for name, vs := range q {
		if field, ok := strings.CutPrefix(name, fieldPrefix); ok && len(vs) > 0 {
			k += fieldHash(field, vs[0])
		}
	}
	return k
}

// rowKey is row at's key as its lanes' link sends its fields (linkFields
// through rowFields, for the yard's lane yard), read straight from s.
func (s *stockScore) rowKey(at int, yard *laneSpec) uint64 {
	var k uint64
	add := func(field, v string) {
		switch {
		case v == "" || len(v) > maxLaneValue:
		case field == "vehicle" && yard.Vehicles != nil && len(yard.Vehicles.Fields) == 1:
			k += fieldHash(yard.Vehicles.Fields[0], v)
		case field == "vehicle" && yard.Vehicles == nil:
		case field == "vehicle":
			if e, err := url.ParseQuery(v); err == nil {
				for _, f := range yard.Vehicles.Fields {
					k += fieldHash(f, e.Get(f))
				}
			}
		default:
			k += fieldHash(field, v)
		}
	}
	for i, v := range s.all[at] {
		add(s.fields.keys[i], v)
	}
	if s.catalog != nil && s.catalog[at] != 0 {
		c := s.catalogs[s.catalog[at]]
		add("vehicle", c.vehicle)
		add("year", c.year)
	}
	return k
}

// rowOf is the row of s whose fields, as its lanes' link sends them, have
// key k (fieldsKey), the first of rows alike; -1 for none. The index is
// built the first time a lane asks.
func (s *stockScore) rowOf(k uint64, yard *laneSpec) int {
	s.byFieldsOnce.Do(func() {
		s.byFields = make(map[uint64]int32, len(s.all))
		for at := range s.all {
			key := s.rowKey(at, yard)
			if _, ok := s.byFields[key]; !ok {
				s.byFields[key] = int32(at)
			}
		}
	})
	if at, ok := s.byFields[k]; ok {
		return int(at)
	}
	return -1
}

// linkFields are row at's fields as its lanes' link sends them: its own,
// and its catalog vehicle and year where they hold none (openFields).
func (s *stockScore) linkFields(at int) map[string]string {
	f := s.fields.fields(s.all[at])
	if s.catalog != nil && s.catalog[at] != 0 {
		c := s.catalogs[s.catalog[at]]
		if c.vehicle != "" {
			f["vehicle"] = c.vehicle
		}
		if c.year != "" {
			f["year"] = c.year
		}
	}
	return f
}

// verdictOfCode is a verdict by its code (fixTable's low bits).
func verdictOfCode(c uint16) string {
	switch c & 3 {
	case codeAccepted:
		return contract.VerdictAccepted
	case codeDropped:
		return contract.VerdictDropped
	}
	return contract.VerdictUnknown
}

// verdict is row at's verdict for partner j of s, as its score read it.
func (s *stockScore) verdict(at, j int) contract.AcceptanceVerdict {
	w := len(s.partners)
	k := s.vtable[s.verdicts[at*w+j]]
	run := s.ruleRuns[k.rules]
	v := contract.AcceptanceVerdict{Profile: s.partners[k.partner], Verdict: verdictOfCode(k.verdict), Reasons: run.reasons, Undecided: run.undecided, NotCarried: run.notCarried, Vehicle: s.nameList[k.vehicle], Part: s.nameList[k.part]}
	if s.priced {
		d, odd := s.oddDollars[at*w+j]
		if !odd {
			d = s.price(at)
		}
		v.Dollars = &d
	}
	return v
}

// price is row at's price as its verdicts count it, $0 for none or one
// that is no price.
func (s *stockScore) price(at int) contract.Dollars {
	i, ok := s.fields.at["price"]
	if !ok || i >= len(s.all[at]) {
		return 0
	}
	d, err := contract.AcceptancePrice(s.all[at][i])
	if err != nil {
		return 0
	}
	return d
}

// answer is the acceptance of rows of s, as its score read them: their
// fields and verdicts, and each partner's scoreboard over them, never
// scored again. A request that sends them again as rows decodes a
// vehicle the source names itself (selfNamed) from its VIN instead.
func (s *stockScore) answer(rows []int32) contract.Acceptance {
	a := contract.Acceptance{Total: len(rows)}
	for j, name := range s.partners {
		p := contract.AcceptanceProfile{Name: name}
		if s.priced {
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
