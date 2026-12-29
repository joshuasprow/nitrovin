package ui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/joshuasprow/nitrovin/pkg/contract"
)

// The search palette (#493, ADR 0031): one box over the inventory the
// landing shows, opened by the header's Search, Ctrl or Cmd K, or "/".
// It answers with typed results: Ask (what to fix first, the landing's
// Fix first list; how to call the API, its Developers), Fix (one of its
// fixes), Part (each partner's state and fix, opening the part in the
// lanes) and Vehicle (its page, or its first part in the lanes where it
// has none). Without a script, Search is a link to the results page the
// server draws for GET /?find=; with one, search.js draws the same
// results, from /ui/landing/search, in a dialog.
//
// What it reads, by inventory:
//
//   - the Demo Yard: every row as the server scored it once
//     (Handler.yardScore), indexed once;
//   - a stock source: its kept score, indexed as Score it scored it
//     (scoreStock); with none kept, a read of at most searchScan rows,
//     and the page says to score the source to search the rest and to
//     see Fix first, so no keystroke reads a source whole;
//   - a visitor's file: read by the browser's module, the worker's
//     alone, as the file's landing is: no request carries the query or a
//     row. The module scores the file once a file and column map, which
//     sends the server its VINs, to POST /v1/decode, as its landing does.
//
// The matcher reads a query token by token (searchQuery):
//
//   - a model year: 4 digits from 1950 to 2035, two after an apostrophe
//     ('17), or a range ("2015-2017", "'15-'17"); two digits alone are a
//     year beside a vehicle ("17 F150");
//   - a vehicle: one to three tokens that, run together upper-cased with
//     every character but letters and digits dropped, name a make, a
//     model or both in a loaded vehicle vocabulary of make and model, in
//     vPIC (the models those vocabularies map to), or in a part's own
//     row, its VIN's decode or a partner's list; so "F-150", "F150" and
//     "ford f150" read alike, in any order. A small list of nicknames
//     ("chevy", "vw") reads as the make or model it stands for, and a
//     vPIC model named as a make that became its own brand reads as that
//     make's models too ("Dodge Ram" is the make Ram's);
//   - a number: a stock, interchange or OE number, a part code or a VIN,
//     whole; or inside one, 5 characters or more with a digit, a
//     number's own run of digits first; or 4 digits that are no model
//     year and are a part's number's own run of them ("1601" is
//     DEMO-1601's), never only a VIN's or inside a longer run, so a
//     truck's series ("chevy 2500") is a word not read;
//   - a part word: a word, or the start of one, of a part's own name, or
//     a synonym of one in a small list ("headlight" is a headlamp);
//   - a fix's field ("price", "grade"), the words of "what should I fix
//     first", of the API ("api", "curl", "request.json"), of parts not
//     ready ("not", "blocked"), or a partner's name;
//   - a word of 4 letters or more that is none of these but within 1 edit
//     of one (2 from 6 letters; a swap of two letters is one edit) reads
//     as that one: "Toyta" is Toyota;
//   - any other word is shown as not read, and narrows nothing.
//
// Every vehicle, year, part word and partner narrows (AND), numbers widen
// (OR). Results rank by how they matched (relevance: a whole number over
// a partial one, a word over a prefix, either over a typo), then those
// ready for the fewest partners first, then the inventory's order.

const (
	// searchParam is the query's key: GET /?find=… is the results page,
	// searchPath?…&find=… the palette's results.
	searchParam = "find"
	searchPath  = "/ui/landing/search"
	// searchShown and searchVehicles are how many parts and vehicles a
	// result lists, searchFixes how many fixes.
	searchShown    = 12
	searchVehicles = 6
	searchFixes    = 5
	// searchScan is the most rows a search of a stock source with no
	// kept score reads.
	searchScan = 1000
	// maxSearch is the most bytes a query may hold.
	maxSearch = 256
)

// compact is s upper-cased, every character but letters and digits
// dropped: "F-150", "f150" and "F 150" are all F150.
func compact(s string) string {
	// Already compact (upper-case letters and digits): s itself.
	if !strings.ContainsFunc(s, func(r rune) bool { return !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') }) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToUpper(r))
		}
	}
	return b.String()
}

// The matcher's word lists, compact. Each is small and stated here: what
// the matcher knows beyond the loaded files.
var (
	// searchNicknames are what a counter calls a make or model, and the
	// name it stands for.
	searchNicknames = map[string]string{
		"CHEVY": "CHEVROLET", "CHEVIE": "CHEVROLET", "VW": "VOLKSWAGEN", "VDUB": "VOLKSWAGEN",
		"MERC": "MERCEDESBENZ", "MERCEDES": "MERCEDESBENZ", "BENZ": "MERCEDESBENZ", "MB": "MERCEDESBENZ",
		"BEEMER": "BMW", "BIMMER": "BMW", "CADDY": "CADILLAC", "OLDS": "OLDSMOBILE",
		"SUBIE": "SUBARU", "MITSU": "MITSUBISHI", "JAG": "JAGUAR", "ALFA": "ALFAROMEO",
		"VETTE": "CORVETTE", "STANG": "MUSTANG", "JEEPGC": "GRANDCHEROKEE",
	}
	// searchSynonyms are a part's other names, and the names, or words
	// of them, they stand for.
	searchSynonyms = map[string][]string{
		"HEADLIGHT": {"headlamp"}, "TAILLIGHT": {"tail lamp"}, "FOGLIGHT": {"fog lamp"},
		"TRANNY": {"transmission"}, "GEARBOX": {"transmission"},
		"ECU": {"engine control module"}, "ECM": {"engine control module"}, "PCM": {"engine control module"},
		"DISC": {"rotor"}, "SHOCK": {"strut"}, "HALFSHAFT": {"CV axle"}, "DRIVESHAFT": {"CV axle"},
		"SPEEDOMETER": {"instrument cluster"}, "GAUGES": {"instrument cluster"},
		"STEREO": {"radio"}, "HEADUNIT": {"radio"}, "RIM": {"wheel"}, "BONNET": {"hood"},
		"DECKLID": {"trunk lid"}, "BOOTLID": {"trunk lid"}, "WINGMIRROR": {"door mirror"}, "SIDEMIRROR": {"door mirror"},
	}
	// searchFixFields are the words for a fix's field.
	searchFixFields = map[string]string{
		"PRICE": "price", "PRICES": "price", "PRICED": "price", "GRADE": "grade", "GRADES": "grade",
		"VIN": "vin", "VINS": "vin", "INTERCHANGE": "interchange", "SIDE": "side", "POSITION": "side",
		"OE": "oe_number", "LOCATION": "location", "PARTCODE": "part_code", "CODE": "part_code",
	}
	searchFixWords = []string{"FIX", "FIXES", "FIRST", "TODO"}
	// searchAPIWords ask for the API: the page's request in code.
	searchAPIWords      = []string{"API", "APIS", "CURL", "JQ", "JSON", "REQUESTJSON", "DEVELOPER", "DEVELOPERS", "MCP", "ENDPOINT", "ENDPOINTS", "HTTP", "SDK"}
	searchNotReadyWords = []string{"NOT", "ISNT", "ARENT", "BLOCKED", "HELD", "NEED", "NEEDS", "MISSING", "UNREADY", "CANT", "WONT", "FAILING", "STUCK"}
	searchStopWords     = []string{"A", "AN", "THE", "WHAT", "WHICH", "WHY", "SHOULD", "I", "IS", "ARE", "THAT", "THIS", "FOR", "TO", "MY", "ME", "OF",
		"ONE", "ANY", "IN", "ON", "AND", "OR", "WITH", "PART", "PARTS", "PARTNER", "PARTNERS", "READY", "DO", "CAN", "FIND", "SHOW", "ALL",
		"YET", "WHERE", "WHO", "WHOSE", "BUYER", "BUYERS", "HOW", "GET", "MORE", "IT", "BE", "HAS", "HAVE", "NO", "FROM", "OFF"}
	// yearRange is a range of model years, in four digits or two.
	yearRange = regexp.MustCompile(`^['’]?(\d{2}|\d{4})-['’]?(\d{2}|\d{4})$`)
	// dashBetweenDigits closes the space around a dash between digits,
	// so "2015 - 2017" is one range.
	dashBetweenDigits = regexp.MustCompile(`(\d)\s*[-–—]\s*(['’]?\d)`)
)

// searchYear is a model year in four digits or two, 0 for none: two
// digits are 2000 onward below 50, else 1900s.
func searchYear(s string) int {
	n, err := strconv.Atoi(s)
	switch {
	case err != nil:
		return 0
	case len(s) == 2 && n < 50 && 2000+n <= 2035:
		return 2000 + n
	case len(s) == 2 && n < 50:
		return 0
	case len(s) == 2:
		return 1900 + n
	case len(s) == 4 && n >= 1950 && n <= 2035:
		return n
	}
	return 0
}

// editDistance is the optimal string alignment distance between a and
// b, ASCII upper case: an insertion, a deletion, a change or a swap of
// two letters side by side is one edit. It stops at limit+1.
func editDistance(a, b string, limit int) int {
	if d := len(a) - len(b); d > limit || -d > limit {
		return limit + 1
	}
	prev2 := make([]int, len(b)+1)
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		low := cur[0]
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1)
			}
			low = min(low, cur[j])
		}
		if low > limit {
			return limit + 1
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(b)]
}

// typoLimit is how many edits a word of n letters may be off by: none
// under 4, 1 to 5, 2 from 6.
func typoLimit(n int) int {
	switch {
	case n < 4:
		return 0
	case n < 6:
		return 1
	}
	return 2
}

// searchVocab is what the loaded vehicle vocabularies and vPIC call
// vehicles, read once a Handler (Handler.searchVocab): each name, compact,
// and the vPIC models it names; each entry of make and model's models,
// with their years; and vPIC's names of every model they map to.
type searchVocab struct {
	keys    map[string]*vehicleKey
	entries map[string][]modelSpan
	vpic    map[int32][]string
	// sorted are keys' names, sorted, for a name's start.
	sorted []string
}

// vehicleKey is one name of a vehicle: the vPIC models it names, how it
// is said, and whether it is a make.
type vehicleKey struct {
	ids     []int32
	display string
	make    bool
}

// modelSpan is a vPIC model an entry maps to, from year first to last.
type modelSpan struct {
	id          int32
	first, last int
}

// addKey adds name, the models ids and how it is said, to v's keys.
func (v *searchVocab) addKey(name string, ids []int32, display string, isMake bool) {
	c := compact(name)
	if len(c) < 2 {
		return
	}
	k, ok := v.keys[c]
	if !ok {
		k = &vehicleKey{display: display, make: isMake}
		v.keys[c] = k
	}
	// A name in capitals (a partner's list, vPIC) gives way to one as a
	// yard writes it.
	if k.display == strings.ToUpper(k.display) && display != strings.ToUpper(display) {
		k.display = display
	}
	for _, id := range ids {
		if !slices.Contains(k.ids, id) {
			k.ids = append(k.ids, id)
		}
	}
}

// buildSearchVocab reads every loaded vehicle vocabulary of make and
// model, then vPIC's name of each model they map to. A vPIC model named
// as another vPIC make, a make that became its own brand (Dodge's Ram,
// the make Ram), names that make's models too: "Dodge Ram" is every Ram.
func (h *Handler) buildSearchVocab() (*searchVocab, error) {
	cat, err := h.catalog()
	if err != nil {
		return nil, err
	}
	v := &searchVocab{keys: map[string]*vehicleKey{}, entries: map[string][]modelSpan{}, vpic: map[int32][]string{}}
	seen := map[int32]bool{}
	for _, c := range vehicleChoices(cat) {
		if !slices.Contains(c.Fields, "make") || !slices.Contains(c.Fields, "model") {
			continue
		}
		for after := ""; ; {
			l, err := h.listAll(contract.ListRequest{Of: c.Name, Limit: contract.MaxListLimit, After: after})
			if err != nil {
				return nil, err
			}
			for _, e := range l.Entries {
				ve, ok := e.(contract.VocabularyEntry)
				if !ok {
					continue
				}
				mk, md := strings.TrimSpace(ve.Entry["make"]), strings.TrimSpace(ve.Entry["model"])
				var ids []int32
				key := compact(mk) + "|" + compact(md)
				for _, m := range ve.Mappings {
					if m.Model == 0 {
						continue
					}
					ids = append(ids, m.Model)
					seen[m.Model] = true
					s := modelSpan{id: m.Model, first: 0, last: 9999}
					if m.First.Valid {
						s.first = int(m.First.V)
					}
					if m.Last.Valid {
						s.last = int(m.Last.V)
					}
					if !slices.Contains(v.entries[key], s) {
						v.entries[key] = append(v.entries[key], s)
					}
				}
				if md != "" {
					v.addKey(md, ids, strings.TrimSpace(mk+" "+md), false)
					v.addKey(mk+md, ids, strings.TrimSpace(mk+" "+md), false)
				}
				if mk != "" {
					v.addKey(mk, ids, mk, true)
				}
			}
			if l.Next == "" {
				break
			}
			after = l.Next
		}
	}
	// makes are vPIC's makes of the models read, compact, with their
	// models; named, each make and the name of a model under it.
	makes := map[string][]int32{}
	var named [][2]string
	for _, id := range slices.Sorted(maps.Keys(seen)) {
		tr, err := h.p.Translate(contract.TranslateRequest{From: contract.TranslateFrom{SpineRef: contract.SpineRef{Model: id}}})
		if err != nil {
			// A model the data month lacks (drift) has no vPIC name.
			continue
		}
		for _, s := range tr.Spine {
			if s.Model != id || s.Name == "" {
				continue
			}
			mk := ""
			if s.Under != nil {
				mk = spineEntryName(tr, *s.Under)
			}
			display := strings.TrimSpace(mk + " " + s.Name)
			v.addKey(s.Name, []int32{id}, display, false)
			v.addKey(mk+s.Name, []int32{id}, display, false)
			if mk != "" {
				v.addKey(mk, []int32{id}, mk, true)
				makes[compact(mk)] = append(makes[compact(mk)], id)
				named = append(named, [2]string{mk, s.Name})
			}
			v.vpic[id] = append(v.vpic[id], compact(s.Name), compact(mk+s.Name), compact(mk))
		}
	}
	for _, n := range named {
		if brand := compact(n[1]); brand != compact(n[0]) && len(makes[brand]) > 0 {
			v.addKey(n[0]+n[1], makes[brand], n[0]+" "+n[1], false)
		}
	}
	v.sorted = slices.Sorted(maps.Keys(v.keys))
	return v, nil
}

// searchDoc is one part as the search reads it: its row in the
// inventory (-1 for a stock row, opened by its fields), its place in its
// index (at: its verdicts' codes, a stock row's fields), its model year,
// VIN, numbers, vehicle names and vPIC models, the words of its own
// names, and how it is said.
type searchDoc struct {
	row                     int32
	at                      int32
	year                    int32
	vin                     string
	ids                     []string
	names                   []string
	models                  []int32
	words                   []string
	phrase                  string
	part, label, stock, VIN string
}

// A verdict's code: the verdict in its low 2 bits (codeAccepted,
// codeDropped, codeUnknown), its first fix's place in the fix table
// above them.
const (
	codeAccepted uint16 = iota
	codeDropped
	codeUnknown
)

// fixTable is fixes' words, the first "" (none), each once for each run
// of drop reasons said with it: drops holds, by the same place, the
// reason codes of every rule that drops the verdict, a NUL between
// them, which say whether the part waits on the partner (waits).
type fixTable struct {
	words, drops []string
	at           map[fixKey]uint16
	// buf is scratch, reused.
	buf []byte
}

// fixKey is a fix's words and the drop reasons said with it.
type fixKey struct{ fix, drops string }

func newFixTable() *fixTable {
	return &fixTable{words: []string{""}, drops: []string{""}, at: map[fixKey]uint16{{}: 0}}
}

// code is v's code, its first fix (firstWords) in t.
func (t *fixTable) code(v contract.AcceptanceVerdict) uint16 {
	if v.Verdict == contract.VerdictAccepted {
		return codeAccepted
	}
	fix := firstWords(v)
	t.buf = t.buf[:0]
	for j, hit := range v.Reasons {
		if j > 0 {
			t.buf = append(t.buf, 0)
		}
		t.buf = append(t.buf, hit.Reason...)
	}
	i, ok := t.at[fixKey{fix, string(t.buf)}]
	if !ok && len(t.words) < 1<<14 {
		i = uint16(len(t.words))
		drops := string(t.buf)
		t.at[fixKey{fix, drops}] = i
		t.words, t.drops = append(t.words, fix), append(t.drops, drops)
	}
	if v.Verdict == contract.VerdictDropped {
		return i<<2 | codeDropped
	}
	return i<<2 | codeUnknown
}

// verdictOf is code c's verdict and its fix in words.
func (t *fixTable) verdictOf(c uint16) (verdict, fix string) {
	switch c & 3 {
	case codeAccepted:
		return contract.VerdictAccepted, ""
	case codeDropped:
		verdict = contract.VerdictDropped
	default:
		verdict = contract.VerdictUnknown
	}
	return verdict, t.words[c>>2]
}

// nameSet is a row's vehicle names (make and model): its own, the first
// own of them, then each partner's; and year, the model year its own
// vehicle is named at, 0 for none.
type nameSet struct {
	pairs [][2]string
	own   int
	year  int32
}

// rowFacts is one row as an index reads it: its row, fields (a stock
// row's as it opens in the lanes), its own word for its part, its
// vehicle names, and its verdicts' codes.
type rowFacts struct {
	row   int
	field func(string) string
	part  string
	names nameSet
	// set is names' place among the source's shared name sets, -1 for
	// names of the row's own.
	set int32
}

// namesOf are r's vehicle names, the first the one it was judged by, as
// every list names it: its decode, as the score read it; the
// vehicle its fields name, else a stock row's catalog vehicle, as
// openFields opens it; then each partner's. year is the first's.
func namesOf(r contract.AcceptanceRowResult, fields map[string]string) nameSet {
	var s nameSet
	if d := r.Decoded; d != nil {
		s.pairs, s.year = append(s.pairs, [2]string{d.Make, d.Model}), int32(d.Year)
	}
	mk, md := r.Vehicle["make"], r.Vehicle["model"]
	if fields["vehicle"] != "" {
		v, _ := url.ParseQuery(fields["vehicle"])
		mk, md = v.Get("make"), v.Get("model")
	}
	if p := [2]string{mk, md}; (mk != "" || md != "") && !slices.Contains(s.pairs, p) {
		if len(s.pairs) == 0 {
			if y, err := strconv.Atoi(fields["year"]); err == nil {
				s.year = int32(y)
			} else if fields["year"] == "" && r.Year != nil {
				s.year = int32(*r.Year)
			}
		}
		s.pairs = append(s.pairs, p)
	}
	s.own = len(s.pairs)
	for _, v := range r.Verdicts {
		for _, e := range v.Vehicle.Entries {
			if p := [2]string{e["make"], e["model"]}; (p[0] != "" || p[1] != "") && !slices.Contains(s.pairs, p) {
				s.pairs = append(s.pairs, p)
			}
		}
	}
	return s
}

// searchIndex is an inventory as the search reads it: its parts, its
// partners (the order of every part's verdicts), each part's verdicts'
// codes (a row of len(partners) a part) and the fixes they name, the
// names its parts add to the vocabularies', its numbers, and the words
// of its parts, and the names and words by length, for typos. scan is
// how many rows a bounded read of a stock source read, 0 for the whole
// inventory; table and rows hold a stock source's rows' fields.
type searchIndex struct {
	docs     []searchDoc
	partners []string
	codes    []uint16
	fixes    *fixTable
	vocab    *searchVocab
	names    map[string]bool
	ids      func() []string
	runs     func() map[string]bool
	words    map[string]bool
	table    *fieldTable
	rows     [][]string
	scan     int
	byLen    func() map[int][]typoName
	// unknown are the parts each partner can't tell yet, by the fix that
	// would tell, as Fix first counts them.
	unknown unknownTally
	// theirs are the drop reasons that are a partner's to clear, as Fix
	// first sides them; nil for a bounded read cut short, whose answer
	// names no rule's kind.
	theirs partnerReasons
}

// waits reports whether c, partner's verdict on a part, is dropped by a
// rule that is the partner's to clear: a fix in the yard's own records
// alone does not make the part ready there.
func (ix *searchIndex) waits(partner string, c uint16) bool {
	if c&3 != codeDropped || len(ix.theirs) == 0 {
		return false
	}
	for reason := range strings.SplitSeq(ix.fixes.drops[c>>2], "\x00") {
		if ix.theirs[partnerReason{partner, reason}] {
			return true
		}
	}
	return false
}

// codesOf are d's verdicts' codes, a partner each.
func (ix *searchIndex) codesOf(d *searchDoc) []uint16 {
	w := len(ix.partners)
	if w == 0 {
		return nil
	}
	return ix.codes[int(d.at)*w : int(d.at+1)*w]
}

// notReady is how many partners d is not ready for.
func (ix *searchIndex) notReady(d *searchDoc) int {
	n := 0
	for _, c := range ix.codesOf(d) {
		if c&3 != codeAccepted {
			n++
		}
	}
	return n
}

// indexer builds a searchIndex row by row, naming each part's code once
// (codeNamer). typed reports whether the inventory names a part
// vocabulary for its part codes, the only one a part is named by its
// type through (partWords); codes reads every one for the search's
// words.
type indexer struct {
	h      *Handler
	ix     *searchIndex
	codes  *codeNamer
	typed  bool
	intern map[string]string
	// lists and models are the one copy of each list of names or words,
	// and of models, the index's parts share: many parts share a vehicle
	// or a part.
	lists  map[string][]string
	models map[string][]int32
	// vehicles and parts are what rows sharing a vehicle or a part read
	// once (addFacts).
	vehicles map[vehicleMemoKey]vehicleMemo
	parts    map[string]partMemo
}

// newIndexer is an indexer of an inventory read through vocabularies.
func (h *Handler) newIndexer(vocabularies map[string]string) (*indexer, error) {
	v, err := h.searchVocab()
	if err != nil {
		return nil, err
	}
	ix := &searchIndex{vocab: v, fixes: newFixTable(), names: map[string]bool{}, words: map[string]bool{}, unknown: unknownTally{}}
	ix.byLen = sync.OnceValue(ix.typoNames)
	ix.ids = sync.OnceValue(ix.idList)
	ix.runs = sync.OnceValue(ix.numberRuns)
	codes, err := h.codeNamerOf(vocabularies, true)
	if err != nil {
		return nil, err
	}
	return &indexer{h: h, ix: ix, codes: codes, typed: vocabularies["part_code"] != "", intern: map[string]string{}, lists: map[string][]string{}, models: map[string][]int32{},
		vehicles: map[vehicleMemoKey]vehicleMemo{}, parts: map[string]partMemo{}}, nil
}

// codeNamer names part codes by their part types: each code's entry
// translated onto its spine, read once a code. It is one request's or
// one index build's, never shared between goroutines.
type codeNamer struct {
	h *Handler
	// vocabs are the vocabularies a part code may be an entry of.
	vocabs []fieldVocabulary
	memo   map[string][]string
}

// newCodeNamer is the codeNamer a part is named by (partWords): through
// the part vocabulary an inventory's vocabularies name for its part
// codes alone, as the yard's lane reads them; through none when they
// name none, so a code is never named through a list the yard does not
// read it by.
func (h *Handler) newCodeNamer(vocabularies map[string]string) (*codeNamer, error) {
	return h.codeNamerOf(vocabularies, false)
}

// codeNamerOf is a codeNamer of an inventory read through vocabularies:
// through its part vocabulary; with none, through every part
// vocabulary of one field when wide (a search's words), else none.
func (h *Handler) codeNamerOf(vocabularies map[string]string, wide bool) (*codeNamer, error) {
	c := &codeNamer{h: h, memo: map[string][]string{}}
	name := vocabularies["part_code"]
	if name == "" && !wide {
		return c, nil
	}
	cat, err := h.catalog()
	if err != nil {
		return nil, err
	}
	c.vocabs = fieldVocabularies(cat)
	if name != "" {
		c.vocabs = slices.DeleteFunc(c.vocabs, func(f fieldVocabulary) bool { return f.Name != name })
	}
	return c, nil
}

// names are the names part code code's entry maps to on its spine, in
// the first of the code vocabularies that maps it.
func (c *codeNamer) names(code string) []string {
	if code == "" {
		return nil
	}
	if n, ok := c.memo[code]; ok {
		return n
	}
	var out []string
	for _, f := range c.vocabs {
		tr, err := c.h.p.Translate(contract.TranslateRequest{From: contract.TranslateFrom{Vocabulary: f.Name, Entry: map[string]string{f.Field: code}}})
		if err != nil {
			continue
		}
		for _, s := range tr.Spine {
			if s.Name != "" && !slices.Contains(out, s.Name) {
				out = append(out, s.Name)
			}
		}
		if len(out) > 0 {
			break
		}
	}
	c.memo[code] = out
	return out
}

// word is a part's type in words, as a part with part code code is
// named first (partName): its code's one part type, "" for none, and
// for a code of several (one code for every brake rotor), which names
// none of them for certain.
func (c *codeNamer) word(code string) string {
	if n := c.names(code); len(n) == 1 {
		return n[0]
	}
	return ""
}

// str is s, the one copy the index holds of it.
func (b *indexer) str(s string) string {
	if t, ok := b.intern[s]; ok {
		return t
	}
	b.intern[s] = s
	return s
}

// add indexes r, a row's acceptance, with part, its own word for the
// part ("" for none); a stock row (stock) opens by its fields, which the
// index's table keeps.
func (b *indexer) add(r contract.AcceptanceRowResult, part string, stock bool) {
	ix := b.ix
	if ix.partners == nil {
		for _, v := range r.Verdicts {
			ix.partners = append(ix.partners, v.Profile)
		}
	}
	f := r.Fields
	if stock {
		f = openFields(r)
		ix.rows = append(ix.rows, ix.table.row(f))
	}
	codes := make([]uint16, len(r.Verdicts))
	for i, v := range r.Verdicts {
		codes[i] = ix.fixes.code(v)
	}
	ix.codes = append(ix.codes, codes...)
	ix.unknown.add(r)
	row := r.Row
	if stock {
		row = -1
	}
	b.addFacts(rowFacts{row: row, field: func(k string) string { return f[k] }, part: part, names: namesOf(r, f), set: -1})
}

// addFacts indexes one row's facts; its verdicts' codes are the index's
// next row of codes.
func (b *indexer) addFacts(rf rowFacts) {
	ix := b.ix
	f := rf.field
	d := searchDoc{row: int32(rf.row), at: int32(len(ix.docs)), VIN: f("vin"), vin: compact(f("vin")), stock: f("stock_number"), year: rf.names.year}
	if y, err := strconv.Atoi(f("year")); err == nil && d.year == 0 {
		d.year = int32(y)
	}
	for _, k := range []string{"stock_number", "interchange", "oe_number", "part_code"} {
		if c := compact(f(k)); c != "" {
			d.ids = append(d.ids, c)
		}
	}
	d.ids = slices.Clip(d.ids)
	vk := vehicleMemoKey{rf.set, d.year}
	if m, ok := b.vehicles[vk]; ok && rf.set >= 0 {
		d.names, d.models, d.label = m.names, m.models, m.label
	} else {
		b.vehicleOf(&d, rf)
		if rf.set >= 0 {
			b.vehicles[vk] = vehicleMemo{d.names, d.models, d.label}
		}
	}
	pk := rf.part + "\x00" + f("part_code") + "\x00" + f("interchange")
	if m, ok := b.parts[pk]; ok {
		d.part, d.words, d.phrase = m.part, m.words, m.phrase
	} else {
		b.partOf(&d, rf)
		b.parts[pk] = partMemo{d.part, d.phrase, d.words}
	}
	ix.docs = append(ix.docs, d)
}

// vehicleMemoKey and partMemo are what a build reads once for the many
// rows that share a vehicle, a year and their names, or a part.
type (
	vehicleMemoKey struct{ set, year int32 }
	vehicleMemo    struct {
		names  []string
		models []int32
		label  string
	}
	partMemo struct {
		part, phrase string
		words        []string
	}
)

// vehicleOf sets d's vehicle names, vPIC models and label from rf.
func (b *indexer) vehicleOf(d *searchDoc, rf rowFacts) {
	ix := b.ix
	// Its vehicle, as its row names it, as its VIN decodes, and as each
	// partner's list calls it.
	named := rf.names.pairs
	addName := func(s string) {
		if c := compact(s); len(c) >= 2 && !slices.Contains(d.names, c) {
			d.names = append(d.names, b.str(c))
			ix.names[c] = true
		}
	}
	for _, e := range named {
		mk, md := e[0], e[1]
		addName(mk)
		addName(md)
		if mk != "" && md != "" {
			addName(mk + md)
		}
		for _, s := range ix.vocab.entries[compact(mk)+"|"+compact(md)] {
			if (d.year == 0 || int(d.year) >= s.first && int(d.year) <= s.last) && !slices.Contains(d.models, s.id) {
				d.models = append(d.models, s.id)
			}
		}
	}
	for _, id := range d.models {
		for _, n := range ix.vocab.vpic[id] {
			addName(n)
		}
	}
	// Its label is the page's lists' name for it: the vehicle
	// it was judged by, its decode as the score read it, else its own
	// vehicle and year, a stock row's catalog vehicle among them; with
	// neither, the search says its VIN.
	if rf.names.own > 0 {
		label := strings.TrimSpace(named[0][0] + " " + named[0][1])
		if label != "" && d.year > 0 {
			label = strconv.Itoa(int(d.year)) + " " + label
		}
		d.label = b.str(label)
	}
	d.names = b.list(d.names)
	if len(d.models) > 0 {
		key := fmt.Sprint(d.models)
		if m, ok := b.models[key]; ok {
			d.models = m
		} else {
			b.models[key] = slices.Clip(d.models)
		}
	}
}

// partOf sets d's part, its words and its whole names from rf.
func (b *indexer) partOf(d *searchDoc, rf rowFacts) {
	ix, f, part := b.ix, rf.field, rf.part
	// Its part, in its own words and as its code's spine names it: its
	// name is the one every list gives it (partWord), its code's type
	// only through the inventory's own part vocabulary.
	names := b.codes.names(f("part_code"))
	if part != "" {
		names = append([]string{part}, names...)
	}
	if part == "" && b.typed {
		part = b.codes.word(f("part_code"))
	}
	d.part = b.str(cmp.Or(part, f("part_code"), f("interchange"), "A part with no name"))
	var phrase []string
	for _, n := range names {
		phrase = append(phrase, compact(n))
		for _, w := range strings.FieldsFunc(n, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '/' }) {
			if c := compact(w); c != "" && !slices.Contains(d.words, c) {
				d.words = append(d.words, b.str(c))
				ix.words[c] = true
			}
		}
	}
	d.phrase = b.str(strings.Join(phrase, "|"))
	d.words = b.list(d.words)
}

// list is s, the one copy the index holds of it.
func (b *indexer) list(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	key := strings.Join(s, "\x00")
	if l, ok := b.lists[key]; ok {
		return l
	}
	s = slices.Clip(s)
	b.lists[key] = s
	return s
}

// firstOr is s's first, else or.
func firstOr(s []string, or string) string {
	if len(s) > 0 {
		return s[0]
	}
	return or
}

// searchToken is one token of a query and what it was read as.
type searchToken struct {
	Kind, Text, As string
}

// vehicleTerm is a vehicle a query names: a name, or the start of one
// (prefix), and the vPIC models it names.
type vehicleTerm struct {
	key    string
	prefix bool
	ids    []int32
	weight int
}

// wordTerm is a part word: the words of a part's names it is the start
// of, else the names it stands for (a synonym, a phrase).
type wordTerm struct {
	prefix  string
	phrases []string
	say     string
	weight  int
}

// said is how w, read from text, is said: a synonym as what it stands
// for.
func (w wordTerm) said(text string) string {
	if w.say != "" {
		return w.say
	}
	return strings.ToLower(text)
}

// idTerm is a number: whole, or inside a part's number or VIN (partial);
// digits when one inside is all digits, which rank higher where they
// are a number's own run of them (digitRun); run when it matches only
// there (four digits).
type idTerm struct {
	text                 string
	partial, digits, run bool
}

// searchQuery is a query as the matcher reads it.
type searchQuery struct {
	Query    string
	Read     []searchToken
	NotRead  []string
	FixFirst bool
	API      bool
	NotReady bool
	partner  int
	years    [][2]int
	vehicles []vehicleTerm
	ids      []idTerm
	words    []wordTerm
	fields   []string
}

// asked reports whether q names something to find.
func (q *searchQuery) asked() bool {
	return len(q.years)+len(q.vehicles)+len(q.ids)+len(q.words) > 0 || q.NotReady || q.partner >= 0
}

// vehicleKey is the name compact c, from the vocabularies or the
// index's parts; nil for none.
func (ix *searchIndex) vehicleKey(c string) (*vehicleKey, bool) {
	if k, ok := ix.vocab.keys[c]; ok {
		return k, true
	}
	if ix.names[c] {
		return &vehicleKey{display: c}, true
	}
	return nil, false
}

// read reads query q against the index.
func (ix *searchIndex) read(query string) *searchQuery {
	q := &searchQuery{Query: strings.TrimSpace(query), partner: -1}
	norm := dashBetweenDigits.ReplaceAllString(q.Query, "$1-$2")
	raw := strings.FieldsFunc(norm, func(r rune) bool { return unicode.IsSpace(r) || r == ',' || r == ';' || r == '+' })
	toks := make([]string, len(raw))
	used := make([]bool, len(raw))
	for i, t := range raw {
		toks[i] = compact(t)
		used[i] = toks[i] == ""
	}
	read := func(i int, kind, as string) {
		used[i] = true
		if !slices.ContainsFunc(q.Read, func(t searchToken) bool { return t.Kind == kind && t.As == as }) {
			q.Read = append(q.Read, searchToken{kind, raw[i], as})
		}
	}
	// Years: four digits, two after an apostrophe, or a range ("2015 to
	// 2017" too).
	yearOf := func(i int) int {
		if y := searchYear(toks[i]); y > 0 && (len(toks[i]) == 4 || strings.HasPrefix(raw[i], "'") || strings.HasPrefix(raw[i], "’")) {
			return y
		}
		return 0
	}
	for i := 0; i+2 < len(toks); i++ {
		if toks[i+1] != "TO" || used[i] || used[i+2] {
			continue
		}
		if a, b := yearOf(i), yearOf(i+2); a > 0 && b > 0 {
			q.years = append(q.years, [2]int{min(a, b), max(a, b)})
			read(i, "Years", strconv.Itoa(min(a, b))+" to "+strconv.Itoa(max(a, b)))
			used[i+1], used[i+2] = true, true
		}
	}
	for i, t := range raw {
		if used[i] {
			continue
		}
		if m := yearRange.FindStringSubmatch(t); m != nil {
			a, b := searchYear(m[1]), searchYear(m[2])
			if a > 0 && b > 0 {
				q.years = append(q.years, [2]int{min(a, b), max(a, b)})
				read(i, "Years", strconv.Itoa(min(a, b))+" to "+strconv.Itoa(max(a, b)))
				continue
			}
		}
		if y := yearOf(i); y > 0 {
			q.years = append(q.years, [2]int{y, y})
			read(i, "Year", strconv.Itoa(y))
		}
	}
	// Vehicles, the longest run of tokens first; a nickname stands for
	// its name. A word that says nothing alone ("is", "what") is no
	// vehicle, though a model be named so: "Lexus IS" still is, the run
	// read first.
	vehicleAt := make([]bool, len(toks))
	for i := 0; i < len(toks); i++ {
		for n := min(3, len(toks)-i); n >= 1; n-- {
			if slices.Contains(used[i:i+n], true) {
				continue
			}
			c := strings.Join(toks[i:i+n], "")
			if n == 1 && slices.Contains(searchStopWords, c) {
				continue
			}
			if nick, ok := searchNicknames[c]; ok && n == 1 {
				c = nick
			}
			k, ok := ix.vehicleKey(c)
			if !ok {
				continue
			}
			q.vehicles = append(q.vehicles, vehicleTerm{key: c, ids: k.ids, weight: 30})
			for j := i; j < i+n; j++ {
				used[j], vehicleAt[j] = true, true
			}
			q.Read = append(q.Read, searchToken{"Vehicle", strings.Join(raw[i:i+n], " "), k.display})
			i += n - 1
			break
		}
	}
	// Numbers: whole, one to three tokens run together ("DEMO 1601");
	// then inside one.
	for i := 0; i < len(toks); i++ {
		for n := min(3, len(toks)-i); n >= 1; n-- {
			c := strings.Join(toks[i:i+n], "")
			if slices.Contains(used[i:i+n], true) || len(c) < 4 || !ix.hasID(c) {
				continue
			}
			q.ids = append(q.ids, idTerm{text: c})
			as := "a stock, interchange or OE number or a part code"
			if len(c) == 17 {
				as = "a VIN"
			}
			read(i, "Number", as)
			for j := i + 1; j < i+n; j++ {
				used[j] = true
			}
			i += n - 1
			break
		}
	}
	// Inside one: 5 characters or more with a digit; or four digits, no
	// model year (a year is read above), that are a part's number's own
	// run of digits, never only inside a VIN or a longer run: "1601" is
	// DEMO-1601's, and "2500" beside "chevy" stays a word not read.
	for i, t := range toks {
		if used[i] || len(t) < 4 {
			continue
		}
		digits := !strings.ContainsFunc(t, func(r rune) bool { return r < '0' || r > '9' })
		switch {
		case len(t) == 4 && digits && ix.runs()[t]:
			q.ids = append(q.ids, idTerm{text: t, partial: true, digits: true, run: true})
			read(i, "Number", "part of a number")
		case len(t) >= 5 && strings.ContainsFunc(t, unicode.IsDigit) && ix.anyIDContains(t):
			q.ids = append(q.ids, idTerm{text: t, partial: true, digits: digits})
			read(i, "Number", "part of a VIN or a number")
		}
	}
	// Questions, fields, partners and words that say nothing.
	for i, t := range toks {
		if used[i] {
			continue
		}
		switch {
		case slices.Contains(searchFixWords, t):
			q.FixFirst = true
			read(i, "Ask", "what to fix first")
		case slices.Contains(searchAPIWords, t):
			q.API = true
			read(i, "Ask", "the API")
		case slices.Contains(searchNotReadyWords, t):
			q.NotReady = true
			read(i, "Ask", "parts not ready")
		case searchFixFields[t] != "":
			q.fields = append(q.fields, searchFixFields[t])
			read(i, "Fix", strings.ToLower(fieldLabel(searchFixFields[t])))
		case slices.Contains(searchStopWords, t):
			used[i] = true
		default:
			if p := ix.partnerOf(t); p >= 0 {
				q.partner = p
				read(i, "Partner", ix.partners[p])
			}
		}
	}
	// Part words: a word or its start, a synonym, a plural's s dropped;
	// then a vehicle's start.
	for i, t := range toks {
		if used[i] {
			continue
		}
		if w, ok := ix.partWord(t); ok {
			q.words = append(q.words, w)
			read(i, "Part", w.said(raw[i]))
			continue
		}
		if len(t) >= 3 && !strings.ContainsFunc(t, unicode.IsDigit) {
			if term, display, ok := ix.vehiclePrefix(t); ok {
				q.vehicles = append(q.vehicles, term)
				read(i, "Vehicle", display)
				vehicleAt[i] = true
			}
		}
	}
	// Two digits right beside a vehicle are its year.
	for i, t := range toks {
		beside := i > 0 && vehicleAt[i-1] || i+1 < len(toks) && vehicleAt[i+1]
		if !used[i] && len(t) == 2 && beside {
			if y := searchYear(t); y > 0 {
				q.years = append(q.years, [2]int{y, y})
				read(i, "Year", strconv.Itoa(y))
			}
		}
	}
	// Typos, in the first maxTypos words not read: the closest name or
	// part word of a length within the limit, within an edit or two; two
	// edits only for a name of the same first letter.
	typos := 0
	for i, t := range toks {
		if used[i] || strings.ContainsFunc(t, unicode.IsDigit) {
			continue
		}
		limit := typoLimit(len(t))
		if limit == 0 {
			continue
		}
		if typos++; typos > maxTypos {
			break
		}
		best, bestD, isVehicle := "", limit+1, false
		byLen := ix.byLen()
		for n := len(t) - limit; n <= len(t)+limit; n++ {
			for _, c := range byLen[n] {
				d := editDistance(t, c.text, limit)
				if d == 2 && c.text[0] != t[0] {
					continue
				}
				if d < bestD || d == bestD && d <= limit && c.text < best {
					best, bestD, isVehicle = c.text, d, c.vehicle
				}
			}
		}
		if bestD > limit {
			continue
		}
		if isVehicle {
			c := best
			if k, ok := ix.vehicleKey(c); ok {
				q.vehicles = append(q.vehicles, vehicleTerm{key: c, ids: k.ids, weight: 15})
				read(i, "Vehicle", k.display+" (for “"+raw[i]+"”)")
			}
			continue
		}
		if w, ok := ix.partWord(best); ok {
			w.weight = 10
			q.words = append(q.words, w)
			read(i, "Part", w.said(best)+" (for “"+raw[i]+"”)")
		}
	}
	for i := range toks {
		if !used[i] {
			q.NotRead = append(q.NotRead, raw[i])
		}
	}
	return q
}

// maxTypos is how many words of a query are read for typos.
const maxTypos = 3

// typoName is a name or part word a typo may stand for.
type typoName struct {
	text    string
	vehicle bool
}

// typoNames are the names and part words a typo may stand for, by
// length: the vocabularies' vehicle names, the parts' own, their words
// and the synonyms; never a nickname.
func (ix *searchIndex) typoNames() map[int][]typoName {
	out := map[int][]typoName{}
	add := func(c string, vehicle bool) {
		if len(c) >= 3 {
			out[len(c)] = append(out[len(c)], typoName{c, vehicle})
		}
	}
	for c := range ix.vocab.keys {
		add(c, true)
	}
	for c := range ix.names {
		if _, ok := ix.vocab.keys[c]; !ok {
			add(c, true)
		}
	}
	for c := range ix.words {
		add(c, false)
	}
	for c := range searchSynonyms {
		add(c, false)
	}
	return out
}

// idList is every part's numbers and VINs, each once, sorted: the
// strings the parts hold, shared.
func (ix *searchIndex) idList() []string {
	var out []string
	for i := range ix.docs {
		out = append(out, ix.docs[i].ids...)
		if v := ix.docs[i].vin; v != "" {
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return slices.Clip(slices.Compact(out))
}

// hasID reports whether c is a part's number or VIN, whole.
func (ix *searchIndex) hasID(c string) bool {
	_, ok := slices.BinarySearch(ix.ids(), c)
	return ok
}

// partWord is t read as a part word: a word of a part's names (25), the
// start of one (18), a synonym (15), each with a plural's s dropped.
func (ix *searchIndex) partWord(t string) (wordTerm, bool) {
	for _, w := range []string{t, strings.TrimSuffix(t, "S")} {
		if w == "" {
			continue
		}
		if ix.words[w] {
			return wordTerm{prefix: w, weight: 25}, true
		}
		if syn, ok := searchSynonyms[w]; ok {
			term := wordTerm{weight: 15, say: strings.Join(syn, " or ")}
			for _, s := range syn {
				term.phrases = append(term.phrases, compact(s))
			}
			return term, true
		}
		if len(w) >= 3 {
			for c := range ix.words {
				if strings.HasPrefix(c, w) {
					return wordTerm{prefix: w, weight: 18}, true
				}
			}
		}
	}
	return wordTerm{}, false
}

// vehiclePrefix is t read as the start of a vehicle's name, every model
// whose name starts so; how it is said.
func (ix *searchIndex) vehiclePrefix(t string) (vehicleTerm, string, bool) {
	term := vehicleTerm{key: t, prefix: true, weight: 20}
	var said []string
	at, _ := slices.BinarySearch(ix.vocab.sorted, t)
	for _, c := range ix.vocab.sorted[at:] {
		if !strings.HasPrefix(c, t) {
			break
		}
		k := ix.vocab.keys[c]
		for _, id := range k.ids {
			if !slices.Contains(term.ids, id) {
				term.ids = append(term.ids, id)
			}
		}
		said = append(said, k.display)
	}
	// A part's own name has no spelling of its own here: it is said as
	// the start typed.
	own := false
	for c := range ix.names {
		if strings.HasPrefix(c, t) {
			own = true
			break
		}
	}
	if len(said) == 0 && !own {
		return vehicleTerm{}, "", false
	}
	if len(said) == 0 {
		said = append(said, strings.ToLower(t)+"…")
	}
	slices.Sort(said)
	said = slices.Compact(said)
	display := strings.Join(said[:min(3, len(said))], ", ")
	if len(said) > 3 {
		display += " and " + strconv.Itoa(len(said)-3) + " more"
	}
	return term, display, true
}

// numberRuns are the runs of exactly four digits, with no digit beside
// them, in the parts' numbers (never a VIN): what four digits alone are
// read as.
func (ix *searchIndex) numberRuns() map[string]bool {
	out := map[string]bool{}
	for i := range ix.docs {
		for _, s := range ix.docs[i].ids {
			for j := 0; j < len(s); {
				if s[j] < '0' || s[j] > '9' {
					j++
					continue
				}
				k := j
				for k < len(s) && s[k] >= '0' && s[k] <= '9' {
					k++
				}
				if k-j == 4 {
					out[s[j:k]] = true
				}
				j = k
			}
		}
	}
	return out
}

// anyIDContains reports whether a part's number or VIN holds t.
func (ix *searchIndex) anyIDContains(t string) bool {
	for _, c := range ix.ids() {
		if strings.Contains(c, t) {
			return true
		}
	}
	return false
}

// partnerOf is the partner t names, whole or a part of its name between
// hyphens of 3 letters or more, -1 for none.
func (ix *searchIndex) partnerOf(t string) int {
	for p, name := range ix.partners {
		if compact(name) == t {
			return p
		}
		for _, piece := range strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' || r == ' ' }) {
			if c := compact(piece); len(c) >= 3 && c == t && c != "DEMO" {
				return p
			}
		}
	}
	return -1
}

// match is how well d, whose verdicts' codes are codes, matches q, 0 for
// not at all.
func (q *searchQuery) match(d *searchDoc, codes []uint16) int {
	score := 1
	if len(q.years) > 0 {
		if !slices.ContainsFunc(q.years, func(y [2]int) bool { return int(d.year) >= y[0] && int(d.year) <= y[1] }) {
			return 0
		}
		score += 10
	}
	for _, v := range q.vehicles {
		hit := slices.ContainsFunc(d.models, func(id int32) bool { return slices.Contains(v.ids, id) })
		if !hit {
			hit = slices.ContainsFunc(d.names, func(n string) bool { return n == v.key || v.prefix && strings.HasPrefix(n, v.key) })
		}
		if !hit {
			return 0
		}
		score += v.weight
	}
	if len(q.ids) > 0 {
		best := 0
		for _, t := range q.ids {
			whole := d.vin == t.text || slices.Contains(d.ids, t.text)
			switch {
			case whole:
				best = max(best, 100)
			case t.digits && slices.ContainsFunc(d.ids, func(s string) bool { return digitRun(s, t.text) }):
				best = max(best, 70)
			case t.partial && !t.run && (strings.Contains(d.vin, t.text) || slices.ContainsFunc(d.ids, func(s string) bool { return strings.Contains(s, t.text) })):
				best = max(best, 40)
			}
		}
		if best == 0 {
			return 0
		}
		score += best
	}
	for _, w := range q.words {
		hit := 0
		if w.prefix != "" {
			for _, dw := range d.words {
				switch {
				case dw == w.prefix:
					hit = max(hit, w.weight)
				case strings.HasPrefix(dw, w.prefix):
					hit = max(hit, min(w.weight, 18))
				}
			}
		}
		for _, p := range w.phrases {
			if strings.Contains(d.phrase, p) {
				hit = max(hit, w.weight)
			}
		}
		if hit == 0 {
			return 0
		}
		score += hit
	}
	if q.NotReady || q.partner >= 0 {
		if len(codes) == 0 {
			return 0
		}
		held := slices.ContainsFunc(codes, func(c uint16) bool { return c&3 != codeAccepted })
		if q.partner >= 0 && q.partner < len(codes) {
			held = codes[q.partner]&3 != codeAccepted
		}
		if !held {
			return 0
		}
	}
	return score
}

// digitRun reports whether t, digits, is a run of digits of s, a number
// compact, with no digit beside it: "1601" is DEMO-1601's own, not one
// inside DEMO-24216-01's.
func digitRun(s, t string) bool {
	digit := func(i int) bool { return i >= 0 && i < len(s) && s[i] >= '0' && s[i] <= '9' }
	for from := 0; ; {
		at := strings.Index(s[from:], t)
		if at < 0 {
			return false
		}
		at += from
		if !digit(at-1) && !digit(at+len(t)) {
			return true
		}
		from = at + 1
	}
}

// find is the index's parts q matches, by relevance, then those ready
// for the fewest partners, then the inventory's order.
func (ix *searchIndex) find(q *searchQuery) []*searchDoc {
	if !q.asked() {
		return nil
	}
	type hit struct {
		d     *searchDoc
		score int
		held  int
		at    int
	}
	var hits []hit
	for i := range ix.docs {
		d := &ix.docs[i]
		if s := q.match(d, ix.codesOf(d)); s > 0 {
			hits = append(hits, hit{d, s, ix.notReady(d), i})
		}
	}
	slices.SortFunc(hits, func(a, b hit) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(b.held, a.held), cmp.Compare(a.at, b.at))
	})
	out := make([]*searchDoc, len(hits))
	for i, h := range hits {
		out[i] = h.d
	}
	return out
}

// searchScope is an inventory's index and how its results open: a part
// in the lanes, a vehicle's page (or its first part), the page of parts
// with no VIN, the Fix first list; note says what the index leaves out.
type searchScope struct {
	ix       *searchIndex
	input    *landingInput
	partHref func(d *searchDoc) string
	// partFields are the row fields a part holds, as its inventory has
	// them.
	partFields  func(d *searchDoc) map[string]string
	vehicleHref func(vin string, first *searchDoc) string
	noVIN       string
	first       *fixFirstView
	// fixHref is where Fix first is, "" for nowhere yet (a stock source
	// not scored: scoreHref scores it); apiDocs the API's documentation.
	fixHref, scoreHref string
	apiDocs            string
	note               string
	examples           []string
	skip               map[string]string
}

// searchView is a query's results, as the results page and the palette
// draw them.
type searchView struct {
	// Noun is what the inventory's rows are, in words.
	Noun         rowNoun
	Query, Label string
	Read         []searchToken
	NotRead      []string
	Asked        bool
	Asks         []searchOption
	Fixes        []searchOption
	Parts        []searchPart
	PartsN       int
	Vehicles     []searchOption
	VehiclesN    int
	// VehiclesFirst lists vehicles before parts: the query named a
	// vehicle or a VIN and no part.
	VehiclesFirst bool
	// NoVIN is how many parts found carry no VIN, and NoVINOpt the page
	// of them, nil for none.
	NoVIN    int
	NoVINOpt *searchOption
	// Home is the landing on the inventory.
	Home   string
	Note   string
	Try    []searchOption
	Hidden []hiddenField
	Nav    landingNav
	footView
}

// Options is how many results the palette lists.
func (v *searchView) Options() int {
	n := len(v.Asks) + len(v.Fixes) + len(v.Parts) + len(v.Vehicles) + len(v.Try)
	if v.NoVINOpt != nil {
		n++
	}
	return n
}

// searchOption is one result: its type in a word, what it is, a line
// under it, where it opens, or Fill, a query it fills the box with.
type searchOption struct {
	ID, Type, Main, Sub, Href, Fill string
}

// searchPart is one part found and each partner's verdict on it.
type searchPart struct {
	// Noun is what the inventory's rows are, in words.
	Noun                                         rowNoun
	ID, Href, Part, Vehicle, Stock, VIN, Summary string
	Verdicts                                     []searchVerdict
	// Interchange is its interchange number where a reason's row says
	// it (fixParts), "" for none: it tells apart two parts of one type
	// from one vehicle.
	Interchange string
	// PopID is its dialog's id (pop), "" for a part with none; Change
	// the field its reason asks to change, as the part holds it now, and
	// Fields the others it holds.
	PopID  string
	Change *partField
	Fields []partField
	fields map[string]string
}

// searchVerdict is one partner's verdict on a part, in the lanes' words.
type searchVerdict struct {
	Partner, State, Word, Fix string
}

// Says is the results in a few words, said once to a screen reader.
func (v *searchView) Says() string {
	var out []string
	if len(v.Asks) > 0 && v.Query != "" {
		out = append(out, "Ask: "+v.Asks[0].Main)
	}
	if n := len(v.Fixes); n > 0 {
		out = append(out, plural(n, "fix", "fixes"))
	}
	if v.Asked {
		if v.PartsN == 0 {
			out = append(out, "no "+v.Noun.One()+" matches")
		} else {
			out = append(out, v.Noun.N(v.PartsN))
		}
		if v.VehiclesN > 0 {
			out = append(out, plural(v.VehiclesN, "vehicle", "vehicles"))
		}
	}
	if len(out) == 0 {
		if v.Query == "" {
			return ""
		}
		return "Nothing to find in “" + v.Query + "”"
	}
	return strings.Join(out, ", ")
}

// plural is n and one or many.
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return count(n) + " " + many
}

// search answers query over sc.
func (sc *searchScope) search(query string) *searchView {
	ix := sc.ix
	q := ix.read(query)
	v := &searchView{Noun: sc.input.Rows, Query: q.Query, Label: sc.input.Label, Read: q.Read, NotRead: q.NotRead, Asked: q.asked(), Note: sc.note, Home: sc.input.href(-1)}
	for k, vs := range sc.input.query {
		v.Hidden = append(v.Hidden, hiddenField{k, vs[0]})
	}
	slices.SortFunc(v.Hidden, func(a, b hiddenField) int { return strings.Compare(a.Name, b.Name) })
	ask := searchOption{Type: "Ask", Main: "What should I fix first?", Sub: "Fix first, across every partner: your fixes, biggest first", Href: sc.fixHref}
	if sc.fixHref == "" {
		ask.Sub, ask.Href = "Score it first: Fix first counts every "+sc.input.Rows.One()+" of the source", sc.scoreHref
	}
	if q.Query == "" {
		v.Asks = append(v.Asks, ask)
		for _, e := range sc.examples {
			v.Try = append(v.Try, searchOption{Type: "Example", Main: e, Fill: e, Href: landingPath + "?" + withSearch(sc.input.query, e).Encode()})
		}
	}
	if q.FixFirst {
		v.Asks = append(v.Asks, ask)
	}
	// The API's own pages say how to call it.
	if q.API && sc.apiDocs != "" {
		v.Asks = append(v.Asks, searchOption{Type: "Ask", Main: "How do I call the API?", Sub: "The API’s documentation: every request on /v1 and MCP", Href: sc.apiDocs})
	}
	if (q.FixFirst || len(q.fields) > 0) && sc.first != nil {
		v.Fixes = sc.fixes(q)
	}
	docs := ix.find(q)
	v.PartsN = len(docs)
	for _, d := range docs[:min(len(docs), searchShown)] {
		v.Parts = append(v.Parts, sc.part(d))
	}
	// The vehicles of the parts found, by VIN, in the parts' order.
	seen := map[string]int{}
	var vehicles []*searchDoc
	var found []int
	var noVIN *searchDoc
	for _, d := range docs {
		if d.vin == "" {
			v.NoVIN++
			noVIN = d
			continue
		}
		if at, ok := seen[d.VIN]; ok {
			found[at]++
			continue
		}
		seen[d.VIN] = len(vehicles)
		vehicles, found = append(vehicles, d), append(found, 1)
	}
	if v.Noun.Vehicles() {
		// Each row found is a vehicle: no second list of them by VIN.
		vehicles = nil
	}
	v.VehiclesN = len(vehicles)
	for i, d := range vehicles[:min(len(vehicles), searchVehicles)] {
		sub := plural(found[i], "part", "parts") + " found"
		if d.label != "" {
			sub = d.VIN + " · " + sub
		}
		v.Vehicles = append(v.Vehicles, searchOption{Type: "Vehicle", Main: cmp.Or(d.label, d.VIN), Sub: sub, Href: sc.vehicleHref(d.VIN, d)})
	}
	v.VehiclesFirst = len(q.words) == 0 && (len(q.vehicles) > 0 || slices.ContainsFunc(q.ids, func(t idTerm) bool { return len(t.text) == 17 }))
	// The parts found with no VIN open alone: the one in the lanes, more
	// on the page of the parts with no VIN, narrowed to this search.
	switch {
	case v.NoVIN == 1 && sc.noVIN != "":
		v.NoVINOpt = &searchOption{Type: "Go to", Main: "1 " + v.Noun.One() + " found with no VIN", Sub: noVIN.part + " · " + cmp.Or(noVIN.label, noVehicle) + ", read lane by lane", Href: sc.partHref(noVIN)}
	case v.NoVIN > 1 && sc.noVIN != "":
		v.NoVINOpt = &searchOption{Type: "Go to", Main: v.Noun.N(v.NoVIN) + " found with no VIN", Sub: "These " + count(v.NoVIN) + ", partner by partner", Href: sc.noVIN + "&" + url.Values{searchParam: {q.Query}}.Encode()}
	}
	// Option ids, in the order the palette lists them.
	n := 0
	id := func(o *searchOption) {
		o.ID = "po-" + strconv.Itoa(n)
		n++
	}
	for i := range v.Asks {
		id(&v.Asks[i])
	}
	for i := range v.Fixes {
		id(&v.Fixes[i])
	}
	parts := func() {
		for i := range v.Parts {
			v.Parts[i].ID = "po-" + strconv.Itoa(n)
			n++
		}
	}
	if !v.VehiclesFirst {
		parts()
	}
	for i := range v.Vehicles {
		id(&v.Vehicles[i])
	}
	if v.VehiclesFirst {
		parts()
	}
	if v.NoVINOpt != nil {
		id(v.NoVINOpt)
	}
	for i := range v.Try {
		id(&v.Try[i])
	}
	return v
}

// part is d as a result: each partner's verdict in the lanes' words.
func (sc *searchScope) part(d *searchDoc) searchPart {
	p := searchPart{Noun: sc.input.Rows, Href: sc.partHref(d), Part: d.part, Vehicle: d.label, Stock: d.stock, VIN: d.VIN, fields: sc.partFields(d)}
	if p.Noun.Vehicles() {
		// A vehicle is named by itself, as its row names it.
		p.Part, p.Vehicle = cmp.Or(d.label, unnamedVehicle(d.VIN)), ""
	}
	var held []string
	for i, c := range sc.ix.codesOf(d) {
		name := sc.ix.partners[i]
		if _, skipped := sc.skip[name]; skipped {
			continue
		}
		verdict, fix := sc.ix.fixes.verdictOf(c)
		sv := searchVerdict{Partner: name, Fix: fix}
		sv.State, sv.Word = verdictState(verdict)
		if sc.ix.waits(name, c) {
			sv.State, sv.Word = waitsState, waitsWord
		}
		if verdict != contract.VerdictAccepted {
			held = append(held, name)
		}
		p.Verdicts = append(p.Verdicts, sv)
	}
	switch {
	case len(held) == 0:
		p.Summary = "Ready for all " + strconv.Itoa(len(p.Verdicts))
	case len(held) == len(p.Verdicts):
		p.Summary = "Not ready for any partner"
	default:
		p.Summary = "Not ready for " + strings.Join(held, " or ")
	}
	return p
}

// fixes are Fix first's fixes q asks for: the first few when it asks
// what to fix first, else those of the fields it names, the yard's
// first, each opening in the list.
func (sc *searchScope) fixes(q *searchQuery) []searchOption {
	var out []searchOption
	add := func(f firstFix, whose string) {
		if len(q.fields) > 0 && !slices.ContainsFunc(q.fields, func(field string) bool { return fieldLabel(field) == f.Field }) {
			return
		}
		var names []string
		for _, p := range f.Partners {
			names = append(names, p.Name)
		}
		sub := f.Parts + " " + sc.input.Rows.Many()
		if f.Dollars != "" {
			sub += " · " + f.Dollars
		}
		sub += " · " + whose + strings.Join(names, ", ")
		out = append(out, searchOption{Type: "Fix", Main: f.Fix, Sub: sub, Href: reasonHref(sc.input, f.ID)})
	}
	for _, f := range sc.first.Yard {
		add(f, "for ")
	}
	for _, p := range sc.first.Partner {
		for _, f := range p.Fixes {
			add(f, "the partner’s to make: ")
		}
	}
	return out[:min(len(out), searchFixes)]
}

// withSearch is q, an inventory's query, with query as its search.
func withSearch(q url.Values, query string) url.Values {
	out := url.Values{}
	for k, v := range q {
		out[k] = v
	}
	out.Set(searchParam, query)
	return out
}

// searchScopeOf is input's search scope: its index, read as searchIndex
// says by inventory, and how its results open.
func (h *Handler) searchScopeOf(r *http.Request, input *landingInput) (*searchScope, error) {
	info := h.info()
	sc := &searchScope{input: input, apiDocs: apiDocs(&info)}
	specs, err := h.laneSpecs(input, nil)
	if err != nil {
		return nil, err
	}
	land := func(frag string) string { return input.href(-1) + "#" + frag }
	// A part of rows the page holds: the Demo Yard's, a visitor's file's.
	rowFields := func(d *searchDoc) map[string]string {
		if i := int(d.row); i >= 0 && i < len(input.req.Rows) {
			return input.req.Rows[i].Fields
		}
		return nil
	}
	sc.partFields = rowFields
	switch {
	case input.query.Get("demo") == demoYard:
		ds, err := h.theDemoSearch()
		if err != nil {
			return nil, err
		}
		sc.ix, sc.first, sc.skip = ds.ix, ds.first, ds.skip
		sc.partHref = func(d *searchDoc) string { return input.href(int(d.row)) + "#part" }
		sc.vehicleHref = func(vin string, _ *searchDoc) string { return vehicleHref(nil, vin) }
		sc.noVIN = vehicleHref(nil, noVIN)
		sc.fixHref = land(reasonsID)
		sc.examples = []string{"2017 F-150 starter", "chevy tahoe", "DEMO-1601", "what should I fix first"}
	case input.stock():
		st := h.kept.get(input.query.Encode())
		if st != nil {
			if sc.ix, err = h.stockIndex(r.Context(), st, input.req.Vocabularies); err != nil {
				return nil, err
			}
			ids := cardIDs(st.profiles)
			allSpecs, err := h.laneSpecs(input, st.profiles)
			if err != nil {
				return nil, err
			}
			sc.skip = unreadPartners(allSpecs, st.profiles)
			read, readIDs := readProfiles(st.profiles, sc.skip, ids)
			sc.first = newFixFirst(read, readIDs, st.unknown)
			sc.fixHref = land(reasonsID)
		} else {
			if sc.ix, err = h.scanned(r, input); err != nil {
				return nil, err
			}
			score := withSearch(input.query, "")
			score.Del(searchParam)
			score.Set(scoreParam, "1")
			sc.scoreHref = landingPath + "?" + score.Encode() + "#" + heldID
			sc.note = "Read the first " + count(sc.ix.scan) + " " + input.Rows.Many() + " of " + input.Label + " only. Score it to search every " + input.Rows.One() + ", and to see what to fix first."
			if len(sc.ix.docs) < sc.ix.scan {
				sc.note = ""
			}
		}
		sc.partHref = func(d *searchDoc) string {
			return input.fieldsHref(sc.ix.table.fields(sc.ix.rows[d.at]), specs) + "#part"
		}
		sc.partFields = func(d *searchDoc) map[string]string { return sc.ix.table.fields(sc.ix.rows[d.at]) }
		// A vehicle of the kept score has its page; one read with no
		// score opens its first part in the lanes.
		sc.vehicleHref = func(_ string, d *searchDoc) string { return sc.partHref(d) }
		if st != nil && h.b != nil {
			sc.vehicleHref = func(vin string, _ *searchDoc) string { return vehicleHref(input.query, vin) }
		}
	default:
		ix, profiles, err := h.fileSearch(r, input)
		if err != nil {
			return nil, err
		}
		allSpecs, err := h.laneSpecs(input, profiles)
		if err != nil {
			return nil, err
		}
		sc.ix = ix
		sc.skip = unreadPartners(allSpecs, profiles)
		read, ids := readProfiles(profiles, sc.skip, cardIDs(profiles))
		sc.first = newFixFirst(read, ids, ix.unknown)
		sc.fixHref = land(reasonsID)
		sc.partHref = func(d *searchDoc) string { return input.href(int(d.row)) + "#part" }
		sc.vehicleHref = func(_ string, d *searchDoc) string { return sc.partHref(d) }
	}
	if sc.first == nil && sc.fixHref != "" && sc.scoreHref == "" {
		// Nothing to fix: the Ask opens the partners' figures.
		sc.fixHref = land(heldID)
	}
	return sc, nil
}

// cardIDs are the partner cards' ids, by profile: p0, p1, …
func cardIDs(profiles []contract.AcceptanceProfile) []string {
	out := make([]string, len(profiles))
	for i := range profiles {
		out[i] = "p" + strconv.Itoa(i)
	}
	return out
}

// readProfiles are profiles with ids but those skip names, as Fix first
// reads them.
func readProfiles(profiles []contract.AcceptanceProfile, skip map[string]string, ids []string) ([]contract.AcceptanceProfile, []string) {
	var read []contract.AcceptanceProfile
	var out []string
	for i, p := range profiles {
		if _, ok := skip[p.Name]; ok {
			continue
		}
		read, out = append(read, p), append(out, ids[i])
	}
	return read, out
}

// demoSearch is the Demo Yard's index, built once, its Fix first, and
// the partners that cannot read it.
type demoSearch struct {
	ix    *searchIndex
	first *fixFirstView
	skip  map[string]string
}

// theDemoSearch is the Demo Yard's index, built on first need.
func (h *Handler) theDemoSearch() (*demoSearch, error) {
	if h.demoSearch == nil {
		return nil, &pageError{Status: http.StatusNotFound, Message: "The Demo Yard is the server's: this browser holds none."}
	}
	return h.demoSearch()
}

// buildDemoSearch indexes the Demo Yard as the server scored it.
func (h *Handler) buildDemoSearch() (*demoSearch, error) {
	y, err := h.theYard()
	if err != nil {
		return nil, err
	}
	ys, err := h.theYardScore()
	if err != nil {
		return nil, err
	}
	b, err := h.newIndexer(demoYardVocabularies)
	if err != nil {
		return nil, err
	}
	for _, r := range ys.answer.Rows {
		b.add(r, y.parts[r.Row], false)
	}
	b.ix.theirs = partnerReasonsOf(ys.answer.Profiles)
	demo, err := h.landingDemo(demoYard)
	if err != nil {
		return nil, err
	}
	specs, err := h.laneSpecs(demo, ys.answer.Profiles)
	if err != nil {
		return nil, err
	}
	skip := unreadPartners(specs, ys.answer.Profiles)
	read, ids := readProfiles(ys.answer.Profiles, skip, cardIDs(ys.answer.Profiles))
	return &demoSearch{ix: b.ix, first: newFixFirst(read, ids, ys.unknown), skip: skip}, nil
}

// indexCache holds built search indexes by key: at most max, the least
// recently used dropped first, each kept at most ttl (0: while it is
// among them). One build a key runs at a time, its waiters sharing it;
// a waiter whose request ends leaves, and a build begun goes on to be
// kept, while one whose waiters all left before it began never begins.
// The cache's builds run one at a time (slot), so the memory they take
// at once stays one index's; each cache has its own, so a slow read of a
// source never holds up an index's build.
type indexCache struct {
	mu    sync.Mutex
	max   int
	ttl   time.Duration
	by    map[string]*indexBuild
	clock uint64
	slot  chan struct{}
}

// indexBuild is one key's index: done once built, then its index or
// why not; used is when it was last asked for, at when it was built;
// waiting how many requests wait on it, and started and gone whether it
// began, or was given up before it began (gone closed).
type indexBuild struct {
	done chan struct{}
	gone chan struct{}
	ix   *searchIndex
	err  error
	// panic is the build's panic, carried to its waiters; nil for none.
	panic   *contract.Panic
	used    uint64
	at      time.Time
	waiting int
	started bool
}

// get is key's index: kept, or being built, else built now by build,
// whose context outlives the request (its waiters may leave).
func (c *indexCache) get(ctx context.Context, h *Handler, key string, build func(context.Context) (*searchIndex, error)) (*searchIndex, error) {
	now := h.now()
	c.mu.Lock()
	if c.by == nil {
		c.by = map[string]*indexBuild{}
	}
	c.clock++
	b, ok := c.by[key]
	if ok && c.ttl > 0 && b.isDone() && now.Sub(b.at) >= c.ttl {
		delete(c.by, key)
		ok = false
	}
	if !ok {
		b = &indexBuild{done: make(chan struct{}), gone: make(chan struct{})}
		c.by[key] = b
		go c.run(context.WithoutCancel(ctx), h, key, b, build)
	}
	b.used = c.clock
	b.waiting++
	c.mu.Unlock()
	select {
	case <-b.done:
		b.panic.Repanic()
		return b.ix, b.err
	case <-ctx.Done():
		c.mu.Lock()
		defer c.mu.Unlock()
		// The last to leave a build not begun gives it up.
		if b.waiting--; b.waiting == 0 && !b.started && !b.isDone() {
			close(b.gone)
			if c.by[key] == b {
				delete(c.by, key)
			}
		}
		return nil, ctx.Err()
	}
}

// isGone reports whether b was given up before it began.
func (b *indexBuild) isGone() bool {
	select {
	case <-b.gone:
		return true
	default:
		return false
	}
}

// isDone reports whether b is built, or failed.
func (b *indexBuild) isDone() bool {
	select {
	case <-b.done:
		return true
	default:
		return false
	}
}

// run builds b, one of the cache's builds at a time, unless its waiters
// all leave before it begins, and keeps it while it is still key's: a key
// forgotten meanwhile keeps nothing. A failed build is kept by no one,
// and its waiters hear why; one that panicked panics each of them with
// it (contract.Panic), on their own requests' goroutines.
func (c *indexCache) run(ctx context.Context, h *Handler, key string, b *indexBuild, build func(context.Context) (*searchIndex, error)) {
	select {
	case c.slot <- struct{}{}:
	case <-b.gone:
		b.err = context.Canceled
		close(b.done)
		return
	}
	c.mu.Lock()
	if b.isGone() {
		c.mu.Unlock()
		<-c.slot
		b.err = context.Canceled
		close(b.done)
		return
	}
	b.started = true
	c.mu.Unlock()
	c.build(ctx, h, b, build)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.by[key] != b {
		return
	}
	if b.err != nil || b.panic != nil {
		delete(c.by, key)
		return
	}
	for len(c.by) > c.max {
		oldest := ""
		for k, o := range c.by {
			if o.isDone() && (oldest == "" || o.used < c.by[oldest].used) {
				oldest = k
			}
		}
		if oldest == "" {
			break
		}
		delete(c.by, oldest)
	}
}

// build runs build for b, holding the cache's slot: a panic is carried
// in b.panic, then the slot is freed, then b is done.
func (c *indexCache) build(ctx context.Context, h *Handler, b *indexBuild, build func(context.Context) (*searchIndex, error)) {
	defer close(b.done)
	defer func() { <-c.slot }()
	defer contract.Recover(&b.panic)
	b.ix, b.err = build(ctx)
	b.at = h.now()
}

// forget drops key's index, built or building.
func (c *indexCache) forget(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.by, key)
}

const (
	// maxStockIndexes is how many kept scores' indexes are held.
	maxStockIndexes = 2
	// scanTTL and maxScans bound the reads of sources not scored: kept
	// half a minute, four sources at most.
	scanTTL  = 30 * time.Second
	maxScans = 4
	// scanTimeout bounds a read of a source not scored, which runs on
	// though the request that asked for it ends.
	scanTimeout = 30 * time.Second
)

// initSearch readies the handler's search caches: a score's index goes
// when the score leaves the kept ones.
func (h *Handler) initSearch() {
	h.stockIx.max, h.stockIx.slot = maxStockIndexes, make(chan struct{}, 1)
	h.scans.max, h.scans.ttl, h.scans.slot = maxScans, scanTTL, make(chan struct{}, 1)
	h.kept.drop = func(st *stockScore) { h.stockIx.forget(stockIndexKey(st)) }
}

// stockIndexKey is st's key among the indexes: its id, which no other
// score of the handler's has.
func stockIndexKey(st *stockScore) string { return strconv.FormatUint(st.id, 10) }

// stockIndex is st's search index, a kept score's, built from its rows
// on the first search of it; the two last searched are held, and a
// score that leaves the kept ones takes its index with it
// (keptScores.drop).
func (h *Handler) stockIndex(ctx context.Context, st *stockScore, vocabularies map[string]string) (*searchIndex, error) {
	return h.stockIx.get(ctx, h, stockIndexKey(st), func(context.Context) (*searchIndex, error) {
		b, err := h.newIndexer(vocabularies)
		if err != nil {
			return nil, err
		}
		ix := b.ix
		ix.table, ix.rows, ix.codes, ix.fixes, ix.partners, ix.unknown = st.fields, st.all, st.codes, st.fixes, st.partners, st.unknown
		ix.theirs = partnerReasonsOf(st.profiles)
		for i, row := range st.all {
			b.addFacts(rowFacts{row: -1, field: st.fields.lookup(row), names: st.nameSets[st.names[i]], set: int32(st.names[i])})
		}
		h.indexBuilds.Add(1)
		return ix, nil
	})
}

// scanned is input's bounded read, the one kept while it is fresh, else
// a new one (scanSource): keystrokes in a row read the source once, and
// keystrokes at once share one read.
func (h *Handler) scanned(r *http.Request, input *landingInput) (*searchIndex, error) {
	return h.scans.get(r.Context(), h, input.query.Encode(), func(ctx context.Context) (*searchIndex, error) {
		ctx, cancel := context.WithTimeout(ctx, scanTimeout)
		defer cancel()
		return h.scanSource(ctx, input)
	})
}

// scanSource reads at most searchScan rows of input, a stock source with
// no kept score, into an index: a bounded read, never the source whole.
func (h *Handler) scanSource(ctx context.Context, input *landingInput) (*searchIndex, error) {
	b, err := h.newIndexer(input.req.Vocabularies)
	if err != nil {
		return nil, err
	}
	b.ix.table, b.ix.scan = newFieldTable(), searchScan
	req := input.req
	req.Limit = contract.Value(int32(0))
	n := 0
	req.Each = func(row contract.AcceptanceRowResult) error {
		b.add(row, "", true)
		if n++; n >= searchScan {
			return errSampled
		}
		return nil
	}
	a, err := h.p.Acceptance(ctx, req)
	if err != nil && !errors.Is(err, errSampled) {
		return nil, err
	}
	if err == nil {
		// A source read whole within the bound: its answer names each
		// rule's kind.
		b.ix.theirs = partnerReasonsOf(a.Profiles)
	}
	return b.ix, nil
}

// fileSearches are the indexes of visitor's files, by file and column
// map, the newest few; the browser's module's alone.
type fileSearches struct {
	mu   sync.Mutex
	keys []string
	by   map[string]fileIndex
}

// fileIndex is a file's index and its scoreboards.
type fileIndex struct {
	ix       *searchIndex
	profiles []contract.AcceptanceProfile
}

// maxFileSearches is how many files' indexes the module keeps.
const maxFileSearches = 3

// fileSearch is input's index, a visitor's file: scored whole once a file
// and column map, in this browser.
func (h *Handler) fileSearch(r *http.Request, input *landingInput) (*searchIndex, []contract.AcceptanceProfile, error) {
	key := input.query.Encode()
	if m := input.Map; m != nil {
		key += "|" + m.stored.String() + "|" + m.Saved.String() + "|" + strings.Join(m.columns(), ",") + "|" + m.Vocab.PartCode + "|" + m.Vocab.Interchange + "|" + m.Vocab.Vehicle + "|" + strconv.FormatBool(m.Unpriced)
	}
	h.files.mu.Lock()
	fi, ok := h.files.by[key]
	h.files.mu.Unlock()
	if ok {
		return fi.ix, fi.profiles, nil
	}
	b, err := h.newIndexer(input.req.Vocabularies)
	if err != nil {
		return nil, nil, err
	}
	req := input.req
	req.Limit = contract.Value(int32(0))
	req.Each = func(row contract.AcceptanceRowResult) error {
		b.add(row, "", false)
		return nil
	}
	a, err := h.p.Acceptance(r.Context(), req)
	if err != nil {
		return nil, nil, err
	}
	b.ix.theirs = partnerReasonsOf(a.Profiles)
	fi = fileIndex{ix: b.ix, profiles: a.Profiles}
	h.files.mu.Lock()
	defer h.files.mu.Unlock()
	if h.files.by == nil {
		h.files.by = map[string]fileIndex{}
	}
	h.files.by[key] = fi
	h.files.keys = append(h.files.keys, key)
	for len(h.files.keys) > maxFileSearches {
		delete(h.files.by, h.files.keys[0])
		h.files.keys = h.files.keys[1:]
	}
	return fi.ix, fi.profiles, nil
}

// searchNav is the header's Search for input: the results page's link
// and the palette's results; nil input, none.
func searchNav(input *landingInput) (href, frag string) {
	if input == nil {
		return "", ""
	}
	q := withSearch(input.query, "")
	return landingPath + "?" + q.Encode(), searchPath + "?" + input.query.Encode()
}

// searchInput is the inventory q names for a search: as the landing
// reads it, the query refused when too long.
func (h *Handler) searchInput(q url.Values) (*landingInput, error) {
	if s := q.Get(searchParam); len(s) > maxSearch {
		return nil, &pageError{Status: http.StatusBadRequest, Message: "A search may hold " + strconv.Itoa(maxSearch) + " bytes at most; this one holds " + strconv.Itoa(len(s)) + "."}
	}
	in, err := h.inventoryInputsOf()
	if err != nil {
		return nil, err
	}
	input, err := h.landingInputOf(q, in, nil)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, &pageError{Status: http.StatusNotFound, Message: "This nitrovin offers no inventory to search."}
	}
	return input, nil
}

// searchFragment is GET /ui/landing/search?…&find=…: the palette's
// results for the inventory the query names, as HTML for search.js.
func (h *Handler) searchFragment(r *http.Request) (view, error) {
	q := r.URL.Query()
	input, err := h.searchInput(q)
	if err != nil {
		return view{}, err
	}
	sc, err := h.searchScopeOf(r, input)
	if err != nil {
		return view{}, err
	}
	var b strings.Builder
	if err := tpl.ExecuteTemplate(&b, "palette-results", sc.search(q.Get(searchParam))); err != nil {
		return view{}, err
	}
	return view{raw: []byte(b.String()), rawType: "text/html; charset=utf-8"}, nil
}

// searchPage is GET /?find=…: the results page, the palette's results
// drawn by the server, for a page without a script.
func (h *Handler) searchPage(r *http.Request, q url.Values) (view, error) {
	input, err := h.searchInput(q)
	if err != nil {
		return view{}, err
	}
	sc, err := h.searchScopeOf(r, input)
	if err != nil {
		return view{}, err
	}
	v := sc.search(q.Get(searchParam))
	info := h.info()
	v.Nav = h.navOf(&info, input)
	v.footView = footOf(&info)
	title := "Search " + input.Label
	if v.Query != "" {
		title = v.Query + " · " + title
	}
	return view{title: title, template: "search-page", data: v, robots: true}, nil
}
