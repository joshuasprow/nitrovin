package ui

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// Fix first (#489, ADR 0031): one list of fixes across the partners
// that read the inventory, the yard's own first, then those only a
// partner can make, by partner; each ranked by the dollars it unlocks,
// then its parts. A part a partner can't tell yet is in it too, under
// the one fix that would tell: a field to add, said plainly (emptyFix).
// Each fix opens its parts: a few by name, which open in the lanes, and
// its count, the page of them all (fixList).

// fixParam names a fix of Fix first, by its id: the page of its parts.
const fixParam = "fix"

// emptyField is the field a part must be given for hit to be decided,
// and whether hit waits on one: an unmapped rule undecided because the
// row names nothing to reach its part or vehicle by (no-field), or
// because only a VIN's decode tells the vehicle (no-decode). A vehicle
// reached by nothing needs its VIN, which names it whole.
func emptyField(hit contract.AcceptanceRuleHit) (string, bool) {
	switch hit.Why {
	case contract.UndecidedNoDecode:
		return "vin", true
	case contract.UndecidedNoField:
		if hit.Field == "vehicle" || hit.Field == "vin" {
			return "vin", true
		}
		return hit.Field, true
	}
	return "", false
}

// emptyFix is the one fix for a part whose field is empty: give it the
// field. A partner's own words for its rule assume the field is there
// (map it, check it for a typo); a blank field has nothing to map.
func emptyFix(field string) string {
	switch field {
	case "vin":
		return "Add the VIN."
	case "part_code":
		return "Give it a part code."
	case "interchange":
		return "Add its interchange number."
	}
	return "Add its " + strings.ToLower(fieldLabel(field)) + "."
}

// undecidedShown are the undecided rules of v as the page says them:
// one fix for each empty field, so a field a rule that drops v already
// asks for, or one an undecided rule before it waits on, is not asked
// again in other words.
func undecidedShown(v contract.AcceptanceVerdict) []contract.AcceptanceRuleHit {
	var asked []string
	for _, hit := range v.Reasons {
		asked = append(asked, hit.Field)
	}
	out := make([]contract.AcceptanceRuleHit, 0, len(v.Undecided))
	for _, hit := range v.Undecided {
		if f, ok := emptyField(hit); ok {
			if slices.Contains(asked, f) || f == "vin" && slices.Contains(asked, "vehicle") {
				continue
			}
			asked = append(asked, f)
		}
		out = append(out, hit)
	}
	return out
}

// firstWords is the fix v's first rule says, as the page says it: the
// fix a part's verdict is listed under in Fix first and in the search;
// "" for a part that is ready.
func firstWords(v contract.AcceptanceVerdict) string {
	switch {
	case v.Verdict == contract.VerdictAccepted:
		return ""
	case len(v.Reasons) > 0:
		return v.Reasons[0].Fix
	case len(v.Undecided) > 0:
		h := v.Undecided[0]
		return undecidedWords(h.Reason, h.Fix, h.Why, h.Field).Fix
	}
	return ""
}

// unknownTally is, for each partner by name, the parts it can't tell
// yet by the fix that would tell (firstWords), counted as its
// scoreboard counts them: each part once, under its first undecided
// rule. A scoreboard counts them by rule alone; the fix that would tell
// is the row's, so the tally reads every row.
type unknownTally map[string]map[string]*unknownFix

// unknownFix is the parts one partner can't tell yet until one fix is
// made: its first rule's reason, the field to fix (the empty one, when
// empty), why it could not be decided, in words, and the parts and
// their list price.
type unknownFix struct {
	reason, field, why string
	empty              bool
	parts              int
	dollars            contract.Dollars
}

// add counts r's verdicts a partner can't tell yet.
func (t unknownTally) add(r contract.AcceptanceRowResult) {
	for _, v := range r.Verdicts {
		if v.Verdict != contract.VerdictUnknown || len(v.Undecided) == 0 {
			continue
		}
		hit := v.Undecided[0]
		w := undecidedWords(hit.Reason, hit.Fix, hit.Why, hit.Field)
		m := t[v.Profile]
		if m == nil {
			m = map[string]*unknownFix{}
			t[v.Profile] = m
		}
		u := m[w.Fix]
		if u == nil {
			field, empty := emptyField(hit)
			u = &unknownFix{reason: hit.Reason, field: cmp.Or(field, hit.Field), why: w.Why, empty: empty}
			m[w.Fix] = u
		}
		u.parts++
		if v.Dollars != nil {
			u.dollars += *v.Dollars
		}
	}
}

// fixFirstView is the one fix-first list across the partners that read
// the inventory: the fixes the yard makes in its own records, then those
// only a partner can make, grouped by partner.
type fixFirstView struct {
	Yard    []firstFix
	Partner []partnerFixes
}

// firstFix is one fix and what it unlocks: for each partner, the parts
// it is the first thing holding back there, or the first thing it
// can't tell yet until, and their list price, as that partner's card
// counts them; Parts and Dollars are each the most for any one partner,
// the fix counted once however many partners share it. Its words are
// the fix the most partners say for it.
type firstFix struct {
	ruleWords
	// ID is its item's id in the list, which a search's Fix opens.
	ID       string
	Parts    string
	Partners []firstPartner
	// Unknown marks a fix for parts no partner can tell yet.
	Unknown bool
	// For names the partners it unlocks parts for, in words (forText);
	// "" for a fix of one partner's, under its name.
	For string
	// List is the page of its parts; Examples the first few, by name,
	// each opening in the lanes.
	List     string
	Examples []exampleLink
	keys     []firstKey
	by       map[string]*firstSum
	// kind and field are what it is a fix of: its rule's kind (or
	// "empty" for a field left empty) and field, which with its partners
	// name it (name).
	kind, field string
	parts       int
	dollars     contract.Dollars
	said        map[string]int
}

// firstKey holds a part in a fix for one partner: the part's verdict
// there, and its first fix in words (firstWords).
type firstKey struct{ partner, verdict, words string }

// firstSum is a fix's parts and dollars for one partner.
type firstSum struct {
	parts   int
	dollars contract.Dollars
}

// firstPartner is one partner a fix unlocks parts for: its parts and
// their list price, and Unknown when they are parts it can't tell yet.
type firstPartner struct {
	Name, Parts, Dollars string
	Unknown              bool
}

// partnerFixes are the fixes only partner Name can make, in its card ID.
type partnerFixes struct {
	Name, ID string
	Fixes    []firstFix
}

// firstCount is one partner's parts under one fix: their verdict and
// first fix in words, why it could not be decided, and their count.
type firstCount struct {
	verdict, words, reason, why string
	parts                       int
	dollars                     contract.Dollars
}

// add counts c, partner's parts, in f.
func (f *firstFix) add(partner string, c firstCount) {
	f.keys = append(f.keys, firstKey{partner, c.verdict, c.words})
	fp := firstPartner{Name: partner, Parts: count(c.parts), Unknown: c.verdict == contract.VerdictUnknown}
	if c.dollars > 0 {
		fp.Dollars = wholeMoney(c.dollars)
	}
	f.Partners = append(f.Partners, fp)
	if f.by == nil {
		f.by, f.said = map[string]*firstSum{}, map[string]int{}
	}
	s := f.by[partner]
	if s == nil {
		s = &firstSum{}
		f.by[partner] = s
	}
	s.parts += c.parts
	s.dollars += c.dollars
	if s.parts > f.parts {
		f.parts, f.Parts = s.parts, count(s.parts)
	}
	if s.dollars > f.dollars {
		f.dollars, f.ruleWords.Dollars = s.dollars, wholeMoney(s.dollars)
	}
	if f.Why == "" {
		f.Why = c.why
	}
	// The most partners' words, the first said on a tie.
	f.said[c.words]++
	if n := f.said[c.words]; n > f.said[f.Fix] || f.Fix == "" {
		f.ruleWords.Fix, f.ruleWords.Reason = c.words, c.reason
	}
}

// has reports whether a part whose verdict for partner is verdict,
// first fixed by words, is one of f's.
func (f *firstFix) has(partner, verdict, words string) bool {
	return slices.Contains(f.keys, firstKey{partner, verdict, words})
}

// exampleRows are the parts a fix or a partner card names: for each
// partner's verdict and first fix (firstKey), the first landingExamples
// parts of the whole inventory it holds, read as the inventory is
// scored, every row. The first page of rows alone is no sample: on a
// large source a fix whose parts all lie past it named none. The zero
// value is empty and ready.
type exampleRows struct {
	// rows are the parts kept, each once, in the order read; by are
	// each key's, by their place in rows.
	rows []contract.AcceptanceRowResult
	by   map[firstKey][]int
}

// add keeps r for each key it is one of the first few of.
func (e *exampleRows) add(r contract.AcceptanceRowResult) {
	kept := -1
	for _, v := range r.Verdicts {
		if v.Verdict == contract.VerdictAccepted {
			continue
		}
		k := firstKey{v.Profile, v.Verdict, firstWords(v)}
		if len(e.by[k]) == landingExamples {
			continue
		}
		if kept < 0 {
			kept = len(e.rows)
			e.rows = append(e.rows, r)
		}
		if e.by == nil {
			e.by = map[firstKey][]int{}
		}
		if !slices.Contains(e.by[k], kept) {
			e.by[k] = append(e.by[k], kept)
		}
	}
}

// of are the first landingExamples parts any of keys holds, in the
// inventory's order: each key's first few hold them all, since a part
// before one of them that the key holds is among them too.
func (e *exampleRows) of(keys ...firstKey) []contract.AcceptanceRowResult {
	var at []int
	for _, k := range keys {
		at = append(at, e.by[k]...)
	}
	slices.Sort(at)
	at = slices.Compact(at)
	out := make([]contract.AcceptanceRowResult, 0, min(len(at), landingExamples))
	for _, i := range at[:min(len(at), landingExamples)] {
		out = append(out, e.rows[i])
	}
	return out
}

// namer names e's parts as every list of parts names them (partName):
// each by word, its type, then its vehicle (vehicleOf) and its stock
// number. The VINs of the parts kept that name no vehicle of their own
// are decoded at once, by decode (vinVehicles).
func (e *exampleRows) namer(word func(contract.AcceptanceRowResult) string, decode func([]string) map[string]string) func(contract.AcceptanceRowResult) string {
	fields := make([]map[string]string, len(e.rows))
	for i, r := range e.rows {
		fields[i] = openFields(r)
	}
	decoded := decode(unnamedVINs(fields))
	return func(r contract.AcceptanceRowResult) string {
		fs := openFields(r)
		return partName(word(r), vehicleOf(fs, decoded), fs)
	}
}

// forText is the partners f unlocks parts for, in words, after the fix:
// one partner by name, more each with its parts.
func (f *firstFix) forText() string {
	if len(f.Partners) == 1 {
		p := f.Partners[0]
		return "For " + p.Name
	}
	var out []string
	for _, p := range f.Partners {
		s := p.Name + " " + p.Parts
		if p.Dollars != "" {
			s += ", " + p.Dollars
		}
		if p.Unknown {
			s += ", can’t tell yet"
		}
		out = append(out, s)
	}
	return "For " + strconv.Itoa(len(f.Partners)) + " partners: " + strings.Join(out, " · ")
}

// partnerSide reports whether a rule of kind rule is the partner's to
// fix: an unmapped-* rule wants an entry in a list the partner keeps;
// every other kind (required, one-of, placeholder) a field of the yard's.
func partnerSide(rule string) bool {
	return rule == string(vocab.RuleUnmappedPart) || rule == string(vocab.RuleUnmappedVehicle)
}

// newFixFirst is the fix-first list of profiles, whose cards are ids,
// and unknown, the parts each can't tell yet: each drop reason by its
// rule's kind and field, the yard's shared across partners; a field
// left empty, whether a required rule drops the part for it or an
// unmapped rule can't tell it without it, is the yard's one fix, giving
// it; each sorted by the dollars it unlocks, then the parts.
func newFixFirst(profiles []contract.AcceptanceProfile, ids []string, unknown unknownTally) *fixFirstView {
	biggest := func(a, b firstFix) int {
		return cmp.Or(cmp.Compare(b.dollars, a.dollars), cmp.Compare(b.parts, a.parts))
	}
	v := &fixFirstView{}
	type kind struct{ rule, field string }
	yard := map[kind]int{}
	yardFix := func(k kind, field string) *firstFix {
		j, ok := yard[k]
		if !ok {
			j = len(v.Yard)
			yard[k] = j
			v.Yard = append(v.Yard, firstFix{ruleWords: ruleWords{Field: fieldLabel(field)}, kind: k.rule + " " + field, field: field})
		}
		return &v.Yard[j]
	}
	for i, p := range profiles {
		var mine partnerFixes
		mineFix := func(rule, field string, c firstCount) {
			f := firstFix{ruleWords: ruleWords{Field: fieldLabel(field)}, kind: rule + " " + field, field: field}
			f.add(p.Name, c)
			mine.Fixes = append(mine.Fixes, f)
		}
		for _, rs := range p.Reasons {
			if rs.Parts == 0 {
				continue
			}
			c := firstCount{verdict: contract.VerdictDropped, words: rs.Fix, reason: rs.Reason, parts: rs.Parts}
			if rs.Dollars != nil {
				c.dollars = *rs.Dollars
			}
			k := kind{rs.Rule, rs.Field}
			switch {
			case partnerSide(rs.Rule):
				mineFix(rs.Rule, rs.Field, c)
				continue
			case rs.Rule == string(vocab.RuleRequired):
				k.rule = "empty"
			}
			yardFix(k, rs.Field).add(p.Name, c)
		}
		rules := map[string]string{}
		for _, rs := range p.Undecided {
			rules[rs.Reason] = rs.Rule
		}
		mapped := unknown[p.Name]
		for _, words := range slices.Sorted(maps.Keys(mapped)) {
			u := mapped[words]
			c := firstCount{verdict: contract.VerdictUnknown, words: words, reason: u.reason, why: u.why, parts: u.parts, dollars: u.dollars}
			switch {
			case u.empty:
				yardFix(kind{"empty", u.field}, u.field).add(p.Name, c)
			case partnerSide(rules[u.reason]):
				mineFix("unknown "+rules[u.reason], u.field, c)
			default:
				yardFix(kind{"unknown " + rules[u.reason], u.field}, u.field).add(p.Name, c)
			}
		}
		if len(mine.Fixes) > 0 {
			mine.Name, mine.ID = p.Name, ids[i]
			slices.SortStableFunc(mine.Fixes, biggest)
			v.Partner = append(v.Partner, mine)
		}
	}
	if len(v.Yard) == 0 && len(v.Partner) == 0 {
		return nil
	}
	slices.SortStableFunc(v.Yard, biggest)
	slices.SortStableFunc(v.Partner, func(a, b partnerFixes) int { return biggest(a.Fixes[0], b.Fixes[0]) })
	unknownOnly := func(f *firstFix) {
		f.Unknown = !slices.ContainsFunc(f.keys, func(k firstKey) bool { return k.verdict != contract.VerdictUnknown })
	}
	for i := range v.Yard {
		v.Yard[i].For = v.Yard[i].forText()
	}
	used := map[string]bool{}
	v.each(func(f *firstFix) {
		f.ID = f.name(used)
		unknownOnly(f)
	})
	return v
}

// name is f's id, a name for the fix rather than its place in the
// ranking (#502): its field, then a hash of its kind, field and partners,
// so a link to it holds across scores while they do; used are the ids
// given before, a clash numbered apart.
func (f *firstFix) name(used map[string]bool) string {
	partners := slices.Sorted(maps.Keys(f.by))
	sum := sha256.Sum256([]byte(f.kind + "\x00" + strings.Join(partners, "\x00")))
	slug := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, strings.ToLower(cmp.Or(f.field, "fix")))
	base := "ff-" + slug + "-" + hex.EncodeToString(sum[:4])
	id := base
	for n := 2; used[id]; n++ {
		id = base + "-" + strconv.Itoa(n)
	}
	used[id] = true
	return id
}

// each calls fn on every fix of v, the yard's first.
func (v *fixFirstView) each(fn func(f *firstFix)) {
	for i := range v.Yard {
		fn(&v.Yard[i])
	}
	for _, p := range v.Partner {
		for i := range p.Fixes {
			fn(&p.Fixes[i])
		}
	}
}

// byID is v's fix with id, nil for none.
func (v *fixFirstView) byID(id string) *firstFix {
	var out *firstFix
	v.each(func(f *firstFix) {
		if f.ID == id {
			out = f
		}
	})
	return out
}

// withParts gives each fix of v its parts: the page of them all, at
// input's list, and the first few of examples it holds, each named by
// name and opening at href.
func (v *fixFirstView) withParts(input *landingInput, examples *exampleRows, name, href func(contract.AcceptanceRowResult) string) {
	v.each(func(f *firstFix) {
		f.List = fixListHref(input, f.ID)
		for _, r := range examples.of(f.keys...) {
			f.Examples = append(f.Examples, exampleLink{name(r), href(r)})
		}
	})
}

// fixListHref is the page of the parts of fix id of input's Fix first.
func fixListHref(input *landingInput, id string) string {
	q := url.Values{}
	for k, v := range input.query {
		q[k] = v
	}
	q.Set(fixParam, id)
	return homePath + "?" + q.Encode()
}

// rowVehicle is the vehicle fields name in words, its year, make and
// model ("2017 Ford F-150"), "" when they name none.
func rowVehicle(fields map[string]string) string {
	v, err := url.ParseQuery(fields["vehicle"])
	if err != nil {
		return ""
	}
	var out []string
	for _, s := range []string{v.Get("make"), v.Get("model")} {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return ""
	}
	if y := strings.TrimSpace(fields["year"]); y != "" {
		out = append([]string{y}, out...)
	}
	return strings.Join(out, " ")
}

// noVehicle is what a part with neither a vehicle of its own nor a VIN is
// said to be on.
const noVehicle = "no vehicle named"

// vehicleOf is the vehicle a part whose fields are fields is on, in
// words: its own (rowVehicle), else its VIN's decode (decoded, by VIN),
// else its VIN, which names one no decode here could read; noVehicle
// for a part with neither.
func vehicleOf(fields map[string]string, decoded map[string]string) string {
	if v := rowVehicle(fields); v != "" {
		return v
	}
	if vin := fields["vin"]; vin != "" {
		return cmp.Or(decoded[vin], "VIN "+vin)
	}
	return noVehicle
}

// partName is a part in words, the one way every list of parts names
// one: its type (word: the yard's own word for it, else its part code's
// part type, partWords), else its part code or interchange number; then
// its vehicle, unless vehicle is "" (a list of one vehicle's parts);
// then its stock number. A yard that numbers its stock by vehicle gives
// all of a vehicle's parts one stock number, so the type leads.
func partName(word, vehicle string, fields map[string]string) string {
	out := []string{partWord(word, fields)}
	if vehicle != "" {
		out = append(out, vehicle)
	}
	if s := fields["stock_number"]; s != "" && s != out[0] {
		out = append(out, s)
	}
	return strings.Join(out, " · ")
}

// partWord is a part's first words (partName): its type, word, else its
// part code or interchange number.
func partWord(word string, fields map[string]string) string {
	return cmp.Or(word, fields["part_code"], fields["interchange"], "A part with no name")
}

// partWords is how input's parts are named first (partName): the Demo
// Yard's own word for a row's part, its Part column, by its row; any
// other inventory's, its part code's one part type in input's part
// vocabulary, as the yard's lane names it (newCodeNamer). "" for a code
// of no type or of several, and for every code when input names no part
// vocabulary.
func (h *Handler) partWords(input *landingInput) (func(contract.AcceptanceRowResult) string, error) {
	if input.query.Get("demo") == demoYard {
		y, err := h.theYard()
		if err != nil {
			return nil, err
		}
		return func(r contract.AcceptanceRowResult) string { return y.parts[r.Row] }, nil
	}
	c, err := h.newCodeNamer(input.req.Vocabularies)
	if err != nil {
		return nil, err
	}
	return func(r contract.AcceptanceRowResult) string { return c.word(r.Fields["part_code"]) }, nil
}

// vinVehicles are vins' vehicles in words, by VIN: each decode's model
// year, make and model. The server decodes them itself; the browser in
// one request to the server's /v1/decode, as its acceptance does. A VIN
// whose decode names no make or model is absent, and so is every VIN
// when none can be decoded (the server out of reach): the part then says
// its VIN.
func (h *Handler) vinVehicles(vins []string) map[string]string {
	out := map[string]string{}
	if len(vins) == 0 {
		return out
	}
	name := func(year, mk, md string) string {
		if strings.TrimSpace(mk+md) == "" {
			return ""
		}
		return strings.Join(strings.Fields(year+" "+mk+" "+md), " ")
	}
	switch {
	case h.b != nil:
		info := h.info()
		for _, vin := range vins {
			req, err := contract.ParseQuery(vin, nil)
			if err != nil {
				continue
			}
			dec, err := h.b.Decode(req)
			if err != nil {
				continue
			}
			year := ""
			if dec.ModelYear.Valid {
				year = strconv.Itoa(int(dec.ModelYear.V))
			}
			if n := name(year, attribute(dec, info.Elements, elementMake), attribute(dec, info.Elements, elementModel)); n != "" {
				out[vin] = n
			}
		}
	case h.lib != nil:
		for at := 0; at < len(vins); at += contract.MaxBatch {
			chunk := vins[at:min(at+contract.MaxBatch, len(vins))]
			decs, err := h.lib.decodeBatch("the parts named", chunk, time.Time{})
			if err != nil {
				return out
			}
			for i, d := range decs {
				var year, mk, md string
				for _, it := range d.Items {
					switch it.ElementID {
					case elementModelYear:
						year = it.Value.V
					case elementMake:
						mk = it.Value.V
					case elementModel:
						md = it.Value.V
					}
				}
				if n := name(year, mk, md); n != "" {
					out[chunk[i]] = n
				}
			}
		}
	}
	return out
}

// unnamedVINs are the VINs of rows that name no vehicle of their own,
// each once: those whose vehicle a decode names (vinVehicles).
func unnamedVINs(fields []map[string]string) []string {
	var out []string
	for _, f := range fields {
		if vin := f["vin"]; vin != "" && rowVehicle(f) == "" && !slices.Contains(out, vin) {
			out = append(out, vin)
		}
	}
	return out
}
