package ui

import (
	"bytes"
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/joshuasprow/nitrovin/pkg/contract"
)

// PROTOTYPE (prototype/search, never merged): one search box over the
// Demo Yard, drawn three ways behind ?proto=a|b|c. The matcher is shared:
//
//   - The query splits on spaces; each token is compared in its compact
//     form, upper case with every character but letters and digits
//     dropped ("F-150", "f150" and "F 150" are all F150).
//   - A 4-digit number from 1950 to 2035 is a model year.
//   - A token equal to a part's stock number, interchange number, OE
//     number or part code finds that part; one of 5 characters or more
//     with a digit that sits inside a VIN, a stock number or an
//     interchange number finds those (a partial VIN, the last 6 or 8).
//   - One to three tokens in a row that, run together, equal a make, a
//     model or a make and model of any loaded vehicle vocabulary that
//     names make and model, or of a yard VIN's vPIC decode, find the
//     vPIC models that name maps to.
//   - A token naming a partner (a piece of its name between hyphens)
//     narrows "not ready" to that partner.
//   - "fix", "fixes" or "first" asks what to fix first; "not", "isn't",
//     "blocked", "held" or "needs" asks for parts not ready somewhere.
//   - What is left is a part word, a prefix of a word of the yard's own
//     part name ("starter" finds Starter Motor), a plural's s dropped.
//   - Every kind of token narrows (AND); tokens of one kind widen (OR),
//     but part words, which all must match.
//
// It reads the Demo Yard only, as the server scored it once
// (Handler.yardScore), so it costs no request beyond the first.

const (
	protoParam  = "proto"
	searchParam = "find"
	searchPath  = "/ui/search"
	// searchShown is how many parts and vehicles a result lists.
	searchShown = 12
)

// searchIndex is the Demo Yard as the search reads it: a row per part,
// its vehicle as vPIC model ids, and the names a query may call them by.
type searchIndex struct {
	y        *yardData
	scored   *yardScored
	rows     []searchRow
	byRow    map[int]int
	models   map[string][]int32
	makes    map[string][]int32
	named    map[int32]string
	profiles []string
	fixes    []searchFix
	theirs   []searchFix
}

// searchRow is one part as the search reads it.
type searchRow struct {
	year              int
	models            []int32
	words, ids, loose []string
	vin, label, part  string
}

// compact is s upper-cased, every character but letters and digits
// dropped.
func compact(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToUpper(r))
		}
	}
	return b.String()
}

func (h *Handler) theSearch() (*searchIndex, error) {
	if h.searchIndex == nil {
		return nil, &pageError{Status: http.StatusNotFound, Message: "The search reads the Demo Yard, which is the server's."}
	}
	return h.searchIndex()
}

// buildSearch reads the Demo Yard, its scores and every loaded vehicle
// vocabulary of make and model into a searchIndex.
func (h *Handler) buildSearch() (*searchIndex, error) {
	y, err := h.theYard()
	if err != nil {
		return nil, err
	}
	sc, err := h.theYardScore()
	if err != nil {
		return nil, err
	}
	cat, err := h.catalog()
	if err != nil {
		return nil, err
	}
	ix := &searchIndex{y: y, scored: sc, byRow: map[int]int{}, models: map[string][]int32{}, makes: map[string][]int32{}, named: map[int32]string{}}
	for _, p := range sc.answer.Profiles {
		ix.profiles = append(ix.profiles, p.Name)
	}
	add := func(m map[string][]int32, name string, ids []int32) {
		c := compact(name)
		if len(c) < 2 {
			return
		}
		for _, id := range ids {
			if !slices.Contains(m[c], id) {
				m[c] = append(m[c], id)
			}
		}
	}
	type span struct {
		id          int32
		first, last int32
	}
	yard := map[string][]span{}
	for _, v := range vehicleChoices(cat) {
		if !slices.Contains(v.Fields, "make") || !slices.Contains(v.Fields, "model") {
			continue
		}
		for after := ""; ; {
			l, err := h.listAll(contract.ListRequest{Of: v.Name, Limit: contract.MaxListLimit, After: after})
			if err != nil {
				return nil, err
			}
			for _, e := range l.Entries {
				ve, ok := e.(contract.VocabularyEntry)
				if !ok {
					continue
				}
				mk, md := ve.Entry["make"], ve.Entry["model"]
				var ids []int32
				for _, m := range ve.Mappings {
					if m.Model == 0 {
						continue
					}
					ids = append(ids, m.Model)
					if v.Name == demoYardVocabularies["vehicle"] {
						s := span{id: m.Model, first: 0, last: 9999}
						if m.First.Valid {
							s.first = m.First.V
						}
						if m.Last.Valid {
							s.last = m.Last.V
						}
						yard[compact(mk)+"|"+compact(md)] = append(yard[compact(mk)+"|"+compact(md)], s)
						if _, ok := ix.named[m.Model]; !ok {
							ix.named[m.Model] = mk + " " + md
						}
					}
				}
				add(ix.models, md, ids)
				add(ix.models, mk+md, ids)
				add(ix.makes, mk, ids)
			}
			if l.Next == "" {
				break
			}
			after = l.Next
		}
	}
	ix.rows = make([]searchRow, len(y.rows))
	for i, row := range y.rows {
		f := row.Fields
		v, _ := url.ParseQuery(f["vehicle"])
		r := searchRow{vin: f["vin"], part: y.parts[i]}
		r.year, _ = strconv.Atoi(f["year"])
		for _, s := range yard[compact(v.Get("make"))+"|"+compact(v.Get("model"))] {
			if r.year == 0 || int32(r.year) >= s.first && int32(r.year) <= s.last {
				r.models = append(r.models, s.id)
			}
		}
		r.label = strings.TrimSpace(strings.Join([]string{f["year"], v.Get("make"), v.Get("model")}, " "))
		for _, w := range strings.Fields(y.parts[i]) {
			r.words = append(r.words, compact(w))
		}
		for _, k := range []string{"stock_number", "interchange", "oe_number", "part_code"} {
			if c := compact(f[k]); c != "" {
				r.ids = append(r.ids, c)
			}
		}
		for _, k := range []string{"vin", "stock_number", "interchange"} {
			if c := compact(f[k]); c != "" {
				r.loose = append(r.loose, c)
			}
		}
		ix.rows[i] = r
	}
	// A VIN's vPIC decode names its vehicle too: the yard's models are
	// called by vPIC's make and model as well as the vocabularies'.
	for _, g := range y.groups {
		n := y.names[g.Key]
		if g.VIN == "" || n.Model == "" {
			continue
		}
		for _, ri := range g.Rows {
			add(ix.models, n.Model, ix.rows[ri].models)
			add(ix.models, n.Make+n.Model, ix.rows[ri].models)
			add(ix.makes, n.Make, ix.rows[ri].models)
			if ix.rows[ri].year == 0 {
				ix.rows[ri].year = n.Year
			}
		}
	}
	for i, r := range sc.answer.Rows {
		ix.byRow[r.Row] = i
	}
	ix.fixes, ix.theirs = ix.rankFixes()
	return ix, nil
}

// searchToken is one token of a query and what it was read as.
type searchToken struct {
	Kind, Text, As string
}

// searchAnswer is what a query found.
type searchAnswer struct {
	Query string
	Proto string
	Read  []searchToken
	// NotRead are the tokens that narrowed nothing and were left out.
	NotRead []string
	// Asked marks a query that named something to find; FixFirst one
	// that asked what to fix first, NotReady parts not ready somewhere.
	Asked, FixFirst, NotReady bool
	Partner                   string
	Parts                     []searchPart
	PartsN                    int
	Vehicles                  []searchVehicle
	VehiclesN                 int
	NoVIN                     int
	NoVINHref                 string
	Fixes, Theirs             []searchFix
	// Try are queries to try, for an empty box.
	Try  []exampleLink
	rows []int
}

// Says is the answer in a few words, for a live region.
func (a *searchAnswer) Says() string {
	var out []string
	if a.FixFirst {
		out = append(out, strconv.Itoa(len(a.Fixes))+" fixes of yours, biggest first")
	}
	if a.Asked {
		switch a.PartsN {
		case 0:
			out = append(out, "no part matches")
		case 1:
			out = append(out, "1 part")
		default:
			out = append(out, strconv.Itoa(a.PartsN)+" parts")
		}
		if a.VehiclesN > 0 {
			out = append(out, strconv.Itoa(a.VehiclesN)+" vehicle"+map[bool]string{true: "", false: "s"}[a.VehiclesN == 1])
		}
	}
	if len(out) == 0 && a.Query != "" {
		return "Nothing to find in “" + a.Query + "”"
	}
	return strings.Join(out, ", ")
}

// searchPart is one part found, and each partner's verdict on it.
type searchPart struct {
	ID, Row                                      int
	Stock, Part, Code, Interchange, Vehicle, VIN string
	Price                                        string
	Href, VehicleHref                            string
	ReadyAll                                     bool
	// Mark is the state of its first partner not ready, "ok" for none.
	Mark     string
	Held     int
	Summary  string
	Verdicts []searchVerdict
	Current  bool
}

// searchVerdict is one partner's verdict on a part, in the lanes' words.
type searchVerdict struct {
	Partner, State, Word, Fix string
}

// searchVehicle is one vehicle with a part found.
type searchVehicle struct {
	Label, VIN, Href, Body string
	Parts, Matched, Ready  int
}

// searchFix is one fix across every partner: the parts it holds back,
// how many partner-and-part pairs it alone would make ready, and whose it
// is to make.
type searchFix struct {
	Fix, Field, Reason string
	Parts, Frees       int
	Dollars            string
	Partners           []string
	Mine               bool
	Example, ExampleTo string
}

var (
	searchFixWords      = []string{"FIX", "FIXES", "FIRST", "TODO"}
	searchNotReadyWords = []string{"NOT", "ISNT", "ARENT", "BLOCKED", "HELD", "NEEDS", "MISSING", "UNREADY"}
	searchStopWords     = []string{"A", "AN", "THE", "WHAT", "WHICH", "WHY", "SHOULD", "I", "IS", "ARE", "THAT", "THIS", "FOR", "TO", "MY", "ME", "OF", "ONE", "ANY", "IN", "ON", "AND", "OR", "WITH", "PART", "PARTS", "PARTNER", "PARTNERS", "READY", "DO", "CAN", "FIND", "SHOW", "ALL", "YET", "WHERE", "WHO", "WHOSE", "BUYER", "BUYERS"}
)

// find reads q and answers it.
func (ix *searchIndex) find(q, proto string) *searchAnswer {
	a := &searchAnswer{Query: strings.TrimSpace(q), Proto: proto, NoVINHref: withProto(vehicleHref(noVIN), proto)}
	for _, t := range []string{"2017 F-150 starter", "F150 2017", "1FTEW1EG9HF101477", "DEMO-1601", "what should I fix first"} {
		a.Try = append(a.Try, exampleLink{t, homePath + "?" + url.Values{protoParam: {proto}, searchParam: {t}}.Encode() + map[string]string{"a": "#ask", "b": "#found"}[proto]})
	}
	raw := strings.FieldsFunc(q, func(r rune) bool { return unicode.IsSpace(r) || r == ',' || r == ';' || r == '/' || r == '+' })
	toks := make([]string, len(raw))
	used := make([]bool, len(raw))
	for i, t := range raw {
		toks[i] = compact(t)
		used[i] = toks[i] == ""
	}
	var years []int
	var ids, loose []string
	var models, makes [][]int32
	var words []string
	partner := -1
	read := func(i int, kind, as string) {
		used[i] = true
		if !slices.ContainsFunc(a.Read, func(t searchToken) bool { return t.Kind == kind && t.As == as }) {
			a.Read = append(a.Read, searchToken{kind, raw[i], as})
		}
	}
	// Years, then numbers a part is known by.
	for i, t := range toks {
		if used[i] {
			continue
		}
		if n, err := strconv.Atoi(t); err == nil && len(t) == 4 && n >= 1950 && n <= 2035 {
			years = append(years, n)
			read(i, "Year", t)
			continue
		}
		if !strings.ContainsFunc(t, unicode.IsDigit) || len(t) < 4 {
			continue
		}
		if slices.ContainsFunc(ix.rows, func(r searchRow) bool { return slices.Contains(r.ids, t) }) {
			ids = append(ids, t)
			read(i, "Number", "a stock, interchange, OE or part code")
			continue
		}
		if len(t) >= 5 && slices.ContainsFunc(ix.rows, func(r searchRow) bool {
			return slices.ContainsFunc(r.loose, func(s string) bool { return strings.Contains(s, t) })
		}) {
			loose = append(loose, t)
			as := "part of a VIN, stock or interchange number"
			if len(t) == 17 {
				as = "a VIN"
			}
			read(i, "Number", as)
		}
	}
	// Vehicles: the longest run of tokens first.
	for i := 0; i < len(toks); i++ {
		for n := min(3, len(toks)-i); n >= 1; n-- {
			if slices.Contains(used[i:i+n], true) {
				continue
			}
			c := strings.Join(toks[i:i+n], "")
			text := strings.Join(raw[i:i+n], " ")
			if ids, ok := ix.models[c]; ok {
				models = append(models, ids)
				for k := i; k < i+n; k++ {
					used[k] = true
				}
				a.Read = append(a.Read, searchToken{"Vehicle", text, ix.modelNames(ids)})
				i += n - 1
				break
			}
			if ids, ok := ix.makes[c]; ok && n == 1 {
				makes = append(makes, ids)
				read(i, "Make", strings.ToUpper(text[:1])+strings.ToLower(text[1:]))
				break
			}
		}
	}
	for i, t := range toks {
		if used[i] {
			continue
		}
		switch {
		case slices.Contains(searchFixWords, t):
			a.FixFirst = true
			read(i, "Asks", "what to fix first")
		case slices.Contains(searchNotReadyWords, t):
			a.NotReady = true
			read(i, "Asks", "parts not ready somewhere")
		case slices.Contains(searchStopWords, t):
			used[i] = true
		default:
			for p, name := range ix.profiles {
				if slices.ContainsFunc(strings.Split(name, "-"), func(s string) bool { return compact(s) == t && t != "DEMO" }) || compact(name) == t {
					partner = p
					a.Partner = name
					read(i, "Partner", name)
					break
				}
			}
		}
	}
	for i, t := range toks {
		if used[i] {
			continue
		}
		w := t
		if len(t) < 3 || !ix.anyWord(w) {
			w = strings.TrimSuffix(t, "S")
		}
		if len(w) >= 3 && ix.anyWord(w) {
			words = append(words, w)
			read(i, "Part", strings.ToLower(raw[i]))
			continue
		}
		used[i] = true
		a.NotRead = append(a.NotRead, raw[i])
	}
	if a.FixFirst {
		a.Fixes, a.Theirs = slices.Clone(ix.fixes), slices.Clone(ix.theirs)
		for _, f := range [][]searchFix{a.Fixes, a.Theirs} {
			for i := range f {
				f[i].Example = withProto(f[i].Example, proto)
			}
		}
	}
	a.Asked = len(years)+len(ids)+len(loose)+len(models)+len(makes)+len(words) > 0 || a.NotReady || partner >= 0
	if !a.Asked {
		return a
	}
	for ri, r := range ix.rows {
		if len(years) > 0 && !slices.Contains(years, r.year) ||
			len(ids) > 0 && !slices.ContainsFunc(ids, func(t string) bool { return slices.Contains(r.ids, t) }) ||
			len(loose) > 0 && !slices.ContainsFunc(loose, func(t string) bool {
				return slices.ContainsFunc(r.loose, func(s string) bool { return strings.Contains(s, t) })
			}) ||
			len(models) > 0 && !slices.ContainsFunc(models, func(m []int32) bool { return hasAny(r.models, m) }) ||
			len(makes) > 0 && !slices.ContainsFunc(makes, func(m []int32) bool { return hasAny(r.models, m) }) ||
			!all(words, func(w string) bool {
				return slices.ContainsFunc(r.words, func(rw string) bool { return strings.HasPrefix(rw, w) })
			}) {
			continue
		}
		if a.NotReady || partner >= 0 {
			v := ix.scored.answer.Rows[ix.byRow[ri]].Verdicts
			held := slices.ContainsFunc(v, func(v contract.AcceptanceVerdict) bool { return v.Verdict != contract.VerdictAccepted })
			if partner >= 0 {
				held = v[partner].Verdict != contract.VerdictAccepted
			}
			if !held {
				continue
			}
		}
		a.rows = append(a.rows, ri)
	}
	parts := make([]searchPart, len(a.rows))
	for i, ri := range a.rows {
		parts[i] = ix.part(ri, proto)
	}
	slices.SortStableFunc(parts, func(x, y searchPart) int { return cmp.Compare(y.Held, x.Held) })
	a.PartsN = len(parts)
	a.Parts = parts[:min(len(parts), searchShown)]
	a.rows = a.rows[:0]
	for _, p := range parts {
		a.rows = append(a.rows, p.Row)
	}
	for i := range a.Parts {
		a.Parts[i].ID = i
	}
	seen := map[string]int{}
	for _, p := range parts {
		r := ix.rows[p.Row]
		if r.vin == "" {
			a.NoVIN++
			continue
		}
		if at, ok := seen[r.vin]; ok {
			a.Vehicles[at].Matched++
			if p.ReadyAll {
				a.Vehicles[at].Ready++
			}
			continue
		}
		g := ix.y.group(r.vin)
		n := ix.y.names[r.vin]
		v := searchVehicle{Label: n.Label, VIN: r.vin, Href: withProto(vehicleHref(r.vin), proto), Body: n.Body, Parts: len(g.Rows), Matched: 1}
		if p.ReadyAll {
			v.Ready = 1
		}
		seen[r.vin] = len(a.Vehicles)
		a.Vehicles = append(a.Vehicles, v)
	}
	a.VehiclesN = len(a.Vehicles)
	a.Vehicles = a.Vehicles[:min(len(a.Vehicles), searchShown/2)]
	return a
}

// modelNames is how the yard names ids, joined.
func (ix *searchIndex) modelNames(ids []int32) string {
	var out []string
	for _, id := range ids {
		if n, ok := ix.named[id]; ok && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return "a vehicle no yard part names"
	}
	if len(out) > 3 {
		return strings.Join(out[:3], ", ") + " and " + strconv.Itoa(len(out)-3) + " more"
	}
	return strings.Join(out, ", ")
}

func (ix *searchIndex) anyWord(w string) bool {
	return slices.ContainsFunc(ix.rows, func(r searchRow) bool {
		return slices.ContainsFunc(r.words, func(rw string) bool { return strings.HasPrefix(rw, w) })
	})
}

func hasAny(a, b []int32) bool {
	return slices.ContainsFunc(a, func(x int32) bool { return slices.Contains(b, x) })
}

func all[T any](s []T, f func(T) bool) bool {
	for _, x := range s {
		if !f(x) {
			return false
		}
	}
	return true
}

// withProto is href with the variant kept.
func withProto(href, proto string) string {
	if proto == "" {
		return href
	}
	path, frag, _ := strings.Cut(href, "#")
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	out := path + sep + protoParam + "=" + url.QueryEscape(proto)
	if frag != "" {
		out += "#" + frag
	}
	return out
}

// partHref opens row ri of the Demo Yard in the lanes.
func partHref(ri int, proto string) string {
	return withProto(homePath+"?"+url.Values{"demo": {demoYard}, landingRowParam: {strconv.Itoa(ri)}}.Encode(), proto) + "#part"
}

// part is row ri as a result: each partner's verdict in the lanes' words.
func (ix *searchIndex) part(ri int, proto string) searchPart {
	r := ix.rows[ri]
	res := ix.scored.answer.Rows[ix.byRow[ri]]
	f := res.Fields
	p := searchPart{Row: ri, Stock: f["stock_number"], Part: r.part, Code: f["part_code"], Interchange: f["interchange"], Vehicle: r.label, VIN: r.vin, Href: partHref(ri, proto)}
	if f["price"] != "" {
		p.Price = "$" + f["price"]
	}
	if r.vin != "" {
		p.VehicleHref = withProto(vehicleHref(r.vin), proto)
	} else {
		p.VehicleHref = withProto(vehicleHref(noVIN), proto)
	}
	var held []string
	for _, v := range res.Verdicts {
		sv := searchVerdict{Partner: v.Profile}
		noDecode := slices.ContainsFunc(v.Undecided, func(h contract.AcceptanceRuleHit) bool { return h.Why == contract.UndecidedNoDecode })
		switch {
		case v.Verdict == contract.VerdictUnknown && noDecode:
			sv.State, sv.Word = "decode", "Needs trim or engine"
			sv.Fix = "Add the vehicle's VIN: this partner splits a " + r.label + " into " + strconv.Itoa(len(v.Vehicle.Entries)) + " versions by trim or engine, and only a VIN says which."
		case v.Verdict == contract.VerdictAccepted:
			sv.State, sv.Word = "ok", "Ready"
		case v.Verdict == contract.VerdictDropped:
			sv.State, sv.Word = "wait", "Ready after a fix"
		default:
			sv.State, sv.Word = "maybe", "Can’t tell yet"
		}
		if sv.Fix == "" {
			if w := verdictWords(v); len(w) > 0 {
				sv.Fix = w[0].Fix
				if w[0].Why != "" {
					sv.Fix += " (" + w[0].Why + ")"
				}
			}
		}
		if v.Verdict != contract.VerdictAccepted {
			held = append(held, v.Profile)
			if p.Mark == "" {
				p.Mark = sv.State
			}
		}
		p.Verdicts = append(p.Verdicts, sv)
	}
	p.Held = len(held)
	p.ReadyAll = len(held) == 0
	p.Mark = cmp.Or(p.Mark, "ok")
	switch {
	case p.ReadyAll:
		p.Summary = "Ready for all " + strconv.Itoa(len(res.Verdicts))
	case len(held) == len(res.Verdicts):
		p.Summary = "Not ready for any partner"
	default:
		p.Summary = "Not ready for " + strings.Join(held, " or ")
	}
	return p
}

// rankFixes are the fixes across every partner, biggest first: those
// the yard makes in its own record (a missing or placeholder field, a
// missing VIN), then those a partner's list makes (a mapping). A fix is
// keyed by its reason code across partners, so "no price" counts its
// parts once however many partners it holds them back for. Frees is
// the partner-and-part pairs this fix alone would make ready: those
// whose every rule is this fix.
func (ix *searchIndex) rankFixes() (mine, theirs []searchFix) {
	type acc struct {
		f        searchFix
		rows     map[int]bool
		dollars  contract.Dollars
		partners map[string]bool
		first    int
	}
	by := map[string]*acc{}
	var order []string
	key := func(v contract.AcceptanceVerdict, h contract.AcceptanceRuleHit, undecided bool) (string, bool) {
		// A rule a missing field leaves undecided is the same fix as the
		// rule that drops a part for missing it: fill the field.
		switch {
		case undecided && h.Why == contract.UndecidedNoDecode:
			return "add-vin", true
		case undecided && h.Why == contract.UndecidedNoField, !undecided && strings.HasPrefix(h.Reason, "no-"):
			return "no|" + h.Field, true
		case undecided:
			return v.Profile + "|" + h.Reason + "|undecided", false
		case strings.HasPrefix(h.Reason, "unmapped-"):
			return v.Profile + "|" + h.Reason, false
		}
		return h.Reason, true
	}
	for _, res := range ix.scored.answer.Rows {
		for _, v := range res.Verdicts {
			if v.Verdict == contract.VerdictAccepted {
				continue
			}
			keys := map[string]bool{}
			for _, list := range []struct {
				hits      []contract.AcceptanceRuleHit
				undecided bool
			}{{v.Reasons, false}, {v.Undecided, true}} {
				for _, h := range list.hits {
					k, own := key(v, h, list.undecided)
					keys[k] = true
					a, ok := by[k]
					if !ok {
						a = &acc{rows: map[int]bool{}, partners: map[string]bool{}, first: res.Row}
						a.f = searchFix{Fix: h.Fix, Field: fieldLabel(h.Field), Reason: h.Reason, Mine: own}
						if k == "add-vin" {
							a.f.Fix = "Add the VIN to parts that have none: a partner that tells versions apart by trim or engine can't tell which one the part is from."
							a.f.Field = "VIN"
						}
						if list.undecided && h.Why == contract.UndecidedNoField {
							a.f.Fix = "Add the part's " + strings.ToLower(fieldLabel(h.Field)) + "."
						}
						by[k] = a
						order = append(order, k)
					} else if !list.undecided && strings.HasPrefix(a.f.Reason, "unmapped-") && strings.HasPrefix(h.Reason, "no-") {
						// The drop rule's words say the fix best.
						a.f.Fix, a.f.Reason = h.Fix, h.Reason
					}
					if !a.rows[res.Row] && v.Dollars != nil {
						a.dollars += *v.Dollars
					}
					a.rows[res.Row] = true
					a.partners[v.Profile] = true
				}
			}
			if len(keys) == 1 {
				for k := range keys {
					by[k].f.Frees++
				}
			}
		}
	}
	for _, k := range order {
		a := by[k]
		a.f.Parts = len(a.rows)
		if a.dollars > 0 {
			a.f.Dollars = wholeMoney(a.dollars)
		}
		for _, p := range ix.profiles {
			if a.partners[p] {
				a.f.Partners = append(a.f.Partners, p)
			}
		}
		a.f.Example = partHref(a.first, "")
		a.f.ExampleTo = ix.rows[a.first].part + " · " + ix.rows[a.first].label
		if a.f.Mine {
			mine = append(mine, a.f)
		} else {
			theirs = append(theirs, a.f)
		}
	}
	rank := func(x, y searchFix) int {
		if c := cmp.Compare(y.Frees, x.Frees); c != 0 {
			return c
		}
		return cmp.Compare(y.Parts, x.Parts)
	}
	slices.SortStableFunc(mine, rank)
	slices.SortStableFunc(theirs, rank)
	return mine, theirs[:min(len(theirs), 5)]
}

// searchFragment is GET /ui/search?q=…&proto=…: the results a variant
// draws, as HTML, for its script to put in place.
func (h *Handler) searchFragment(r *http.Request) (view, error) {
	ix, err := h.theSearch()
	if err != nil {
		return view{}, err
	}
	proto := r.URL.Query().Get(protoParam)
	name := "search-list"
	if proto == "c" {
		name = "search-palette"
	}
	var buf bytes.Buffer
	if err := tpl.ExecuteTemplate(&buf, name, ix.find(r.URL.Query().Get("q"), proto)); err != nil {
		return view{}, err
	}
	return view{raw: buf.Bytes(), rawType: "text/html; charset=utf-8"}, nil
}

// foundView is a partner card's narrowing under ?proto=b: how many of
// the parts found it takes, and why not the rest.
type foundView struct {
	Ready, Total int
	Held         []foundPart
}

type foundPart struct {
	Label, Href, State, Word, Fix string
}

// found is profile name's view of the parts a found.
func (ix *searchIndex) found(a *searchAnswer, name string) *foundView {
	p := slices.Index(ix.profiles, name)
	if p < 0 || len(a.rows) == 0 {
		return nil
	}
	fv := &foundView{Total: len(a.rows)}
	for _, ri := range a.rows {
		sp := ix.part(ri, a.Proto)
		v := sp.Verdicts[p]
		if v.State == "ok" {
			fv.Ready++
			continue
		}
		if len(fv.Held) < 4 {
			fv.Held = append(fv.Held, foundPart{Label: sp.Stock + " · " + sp.Part + " · " + sp.Vehicle, Href: withFind(sp.Href, a.Query), State: v.State, Word: v.Word, Fix: v.Fix})
		}
	}
	return fv
}

// withFind is href with the search kept.
func withFind(href, q string) string {
	path, frag, _ := strings.Cut(href, "#")
	out := path + "&" + searchParam + "=" + url.QueryEscape(q)
	if frag != "" {
		out += "#" + frag
	}
	return out
}
