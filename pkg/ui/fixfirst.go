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

// unknownTally is what Fix first reads of every row, which no scoreboard
// counts. by is, for each partner by name, the parts it can't tell
// yet by the fix that would tell (firstWords), counted as its
// scoreboard counts them: each part once, under its first undecided
// rule. A scoreboard counts them by rule alone; the fix that would tell
// is the row's, so the tally reads every row. held are the parts held
// back, by the partners that hold each back and their first fixes
// there, so a fix several partners share counts a part once (figure).
type unknownTally struct {
	by   map[string]map[string]*unknownFix
	held map[string]*heldParts
	key  []byte
}

// heldParts are the parts the same partners hold back for the same
// first fixes, priced by the same of them: keys, a partner, verdict and
// fix each; how many parts; and their list price as each key's partner
// counts it.
type heldParts struct {
	keys    []firstKey
	dollars []contract.Dollars
	parts   int
}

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

// add counts r's verdicts a partner can't tell yet, and r among the
// parts held back.
func (t *unknownTally) add(r contract.AcceptanceRowResult) {
	t.key = t.key[:0]
	for _, v := range r.Verdicts {
		if v.Verdict == contract.VerdictAccepted {
			continue
		}
		priced := byte(0)
		if v.Dollars != nil && *v.Dollars > 0 {
			priced = 1
		}
		t.key = append(append(append(append(t.key, v.Profile...), 0, v.Verdict[0], priced), firstWords(v)...), 0)
	}
	if len(t.key) > 0 {
		h := t.held[string(t.key)]
		if h == nil {
			h = &heldParts{}
			for _, v := range r.Verdicts {
				if v.Verdict != contract.VerdictAccepted {
					h.keys = append(h.keys, firstKey{v.Profile, v.Verdict, firstWords(v)})
				}
			}
			h.dollars = make([]contract.Dollars, len(h.keys))
			if t.held == nil {
				t.held = map[string]*heldParts{}
			}
			t.held[string(t.key)] = h
		}
		h.parts++
		i := 0
		for _, v := range r.Verdicts {
			if v.Verdict == contract.VerdictAccepted {
				continue
			}
			if v.Dollars != nil {
				h.dollars[i] += *v.Dollars
			}
			i++
		}
	}
	for _, v := range r.Verdicts {
		if v.Verdict != contract.VerdictUnknown || len(v.Undecided) == 0 {
			continue
		}
		hit := v.Undecided[0]
		w := undecidedWords(hit.Reason, hit.Fix, hit.Why, hit.Field)
		m := t.by[v.Profile]
		if m == nil {
			m = map[string]*unknownFix{}
			if t.by == nil {
				t.by = map[string]map[string]*unknownFix{}
			}
			t.by[v.Profile] = m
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
// counts them; Parts and Dollars are its one figure, those parts and
// their list price, each part once however many partners hold it back
// (figure). Its words are the fix the most partners say for it.
type firstFix struct {
	ruleWords
	// ID is its item's id in the list, which a search's Fix opens.
	ID string
	// Noun is what the inventory's rows are, in words.
	Noun     rowNoun
	Parts    string
	Partners []firstPartner
	// Unknown marks a fix for parts no partner can tell yet.
	Unknown bool
	// For names the partners it unlocks parts for, in words (forText);
	// "" for a fix of one partner's, under its name.
	For string
	// List is the page of its parts.
	List string
	keys []firstKey
	by   map[string]*firstSum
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
	if f.Why == "" {
		f.Why = c.why
	}
	// The most partners' words, the first said on a tie.
	f.said[c.words]++
	if n := f.said[c.words]; n > f.said[f.Fix] || f.Fix == "" {
		f.ruleWords.Fix, f.ruleWords.Reason = c.words, c.reason
	}
}

// figure sets f's one figure from held, every part held back: the parts
// f is first for at any of its partners, each once, and their list
// price, a part's the most any of those partners counts for it.
func (f *firstFix) figure(held map[string]*heldParts) {
	f.parts, f.dollars = 0, 0
	for _, h := range held {
		in, d := false, contract.Dollars(0)
		for i, k := range h.keys {
			if f.has(k.partner, k.verdict, k.words) {
				in, d = true, max(d, h.dollars[i])
			}
		}
		if in {
			f.parts += h.parts
			f.dollars += d
		}
	}
	f.Parts, f.ruleWords.Dollars = count(f.parts), ""
	if f.dollars > 0 {
		f.ruleWords.Dollars = wholeMoney(f.dollars)
	}
}

// has reports whether a part whose verdict for partner is verdict,
// first fixed by words, is one of f's.
func (f *firstFix) has(partner, verdict, words string) bool {
	return slices.Contains(f.keys, firstKey{partner, verdict, words})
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

// waitsState and waitsWord are the state of a part a partner drops for
// a rule that is the partner's to clear (#547), its class and its
// words: a reason's parts, a part's dialog and the search say it where
// the lanes say After a fix, which there is the yard's move alone.
const waitsState, waitsWord = "theirs", "Waits on the partner"

// partnerReason names a drop reason of a partner's profile.
type partnerReason struct{ partner, reason string }

// partnerReasons are the drop reasons that are the partner's to clear,
// sided as Fix first sides a fix (partnerSide).
type partnerReasons map[partnerReason]bool

// partnerReasonsOf are the partner's reasons among those profiles'
// scoreboards count: every rule that dropped a row, first for it or not.
func partnerReasonsOf(profiles []contract.AcceptanceProfile) partnerReasons {
	out := partnerReasons{}
	for _, p := range profiles {
		for _, rs := range p.Reasons {
			if partnerSide(rs.Rule) {
				out[partnerReason{p.Name, rs.Reason}] = true
			}
		}
	}
	return out
}

// newFixFirst is the fix-first list of profiles, whose cards are ids,
// and unknown, the parts each can't tell yet: each drop reason by its
// rule's kind and field, the yard's shared across partners; a field
// left empty, whether a required rule drops the part for it or an
// unmapped rule can't tell it without it, is the yard's one fix, giving
// it; each sorted by the dollars it unlocks, then the parts, a part
// counted once across its partners (figure).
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
		mapped := unknown.by[p.Name]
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
			for j := range mine.Fixes {
				mine.Fixes[j].figure(unknown.held)
			}
			slices.SortStableFunc(mine.Fixes, biggest)
			v.Partner = append(v.Partner, mine)
		}
	}
	if len(v.Yard) == 0 && len(v.Partner) == 0 {
		return nil
	}
	for i := range v.Yard {
		v.Yard[i].figure(unknown.held)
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

// fixListHref is the page of the parts of fix id of input's Fix first.
func fixListHref(input *landingInput, id string) string {
	q := url.Values{}
	for k, v := range input.query {
		q[k] = v
	}
	q.Set(fixParam, id)
	return landingPath + "?" + q.Encode()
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

// unnamedVehicle is what a part that names no vehicle is on: its VIN,
// which names one no decode here could read; noVehicle for none.
func unnamedVehicle(vin string) string {
	if vin != "" {
		return "VIN " + vin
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
