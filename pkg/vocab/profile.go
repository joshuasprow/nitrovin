package vocab

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Profile is what a profile file states of one trading partner (#427):
// the vocabularies it speaks, and the rules it drops a row, or a row's
// field, by. A profile is data: loaded, named, versioned and checked like
// a vocabulary, and evaluated by no code of its own.
type Profile struct {
	// Note is passed through, never interpreted: "" when the header gives
	// none.
	Note string
	// Vehicles is the vehicle vocabulary the partner names vehicles in,
	// or Reserved (vpic) for vPIC's own makes and models; Parts the part
	// vocabulary, or declared spine, it names part types in.
	Vehicles, Parts ProfileRef
	// Rules are the profile's lines, in file order.
	Rules []Rule
}

// ProfileRef is a file a profile names: by name, and by the version the
// profile was written against, "" when it names none. A loaded file of
// another version is drift (DriftVocabularyVersion), never a fault.
type ProfileRef struct {
	Name    string
	Version string
}

// RuleKind is what a profile's rule tests of a row.
type RuleKind string

// The kinds of rule. New kinds are additive.
const (
	// RuleRequired drops a row without its field.
	RuleRequired RuleKind = "required"
	// RuleOneOf drops a row with none of its fields.
	RuleOneOf RuleKind = "one-of"
	// RuleUnmappedVehicle drops a row whose vehicle has no mapped entry
	// in the profile's vehicle vocabulary.
	RuleUnmappedVehicle RuleKind = "unmapped-vehicle"
	// RuleUnmappedPart drops a row whose part has no mapped entry in the
	// profile's part vocabulary.
	RuleUnmappedPart RuleKind = "unmapped-part"
	// RuleNotCarried keeps the row and drops its field: the partner does
	// not carry it.
	RuleNotCarried RuleKind = "not-carried"
	// RulePlaceholder drops a row whose field holds one of its values: a
	// placeholder, such as a price of 99999, that stands for none.
	RulePlaceholder RuleKind = "placeholder"
)

// ruleKinds are the kinds of rule, as a fault lists them.
var ruleKinds = []RuleKind{RuleRequired, RuleOneOf, RuleUnmappedVehicle, RuleUnmappedPart, RuleNotCarried, RulePlaceholder}

// Drops reports whether a row a rule of kind k finds is dropped: every
// kind's but RuleNotCarried's, which drops only the field.
func (k RuleKind) Drops() bool { return k != RuleNotCarried }

// RowFields are the fields of a row a rule names, a stock row's or a
// yard export's line's: the fixed set a yard's columns are mapped onto
// (#427). vehicle names the vehicle without a VIN, as an entry of a
// vehicle vocabulary, and year its model year (#452).
var RowFields = []string{"stock_number", "vin", "vehicle", "year", "part_code", "interchange", "oe_number", "grade", "price", "location", "side"}

// Rule is one line of a profile: what it tests, the reason code a row it
// finds is reported under, the row field to fix and the fix in plain
// words.
type Rule struct {
	// Line is the rule's line in its file, from 1.
	Line int
	Kind RuleKind
	// Reason is the rule's reason code, unique in its profile and stable
	// across its versions: what a caller keys on.
	Reason string
	// Field is the row field a rule names: the one a required rule
	// requires, a not-carried rule drops, a placeholder rule reads, and
	// the one to fix for the others. A one-of rule's is one of its
	// Fields.
	Field string
	// Fields are a one-of rule's fields, two or more; nil for every other
	// kind.
	Fields []string
	// Values are a placeholder rule's placeholders, as written: one or
	// more, distinct, each a decimal number for price; nil for every
	// other kind.
	Values []string
	// PartTypes scope the rule to rows whose part reaches one of these
	// ids of the spine the profile's part vocabulary is on; nil for every
	// row.
	PartTypes []string
	// Fix is what to change, in plain words.
	Fix string
}

// profileRefNames are a profile header's vehicles' and parts' fields.
var profileRefNames = []string{"name", "version"}

// profileHeader reads a profile's header members: vehicles, parts and
// note.
func (f *File) profileHeader(vehicles, parts, note []byte) error {
	p := &Profile{}
	var err error
	if p.Vehicles, err = profileRef(vehicles, "/vehicles", true); err != nil {
		return err
	}
	if p.Parts, err = profileRef(parts, "/parts", false); err != nil {
		return err
	}
	if note != nil {
		if p.Note, err = stringAt(note, "/note"); err != nil {
			return err
		}
	}
	f.Profile = p
	return nil
}

// profileRef reads raw, at ptr, as {"name", "version"}: the name of a
// file, or of vpic when vpic.
func profileRef(raw []byte, ptr string, vpic bool) (ProfileRef, error) {
	var v [2][]byte
	unknown, has, ok := members(raw, profileRefNames, v[:])
	switch {
	case !ok:
		return ProfileRef{}, errAt(ptr, "must be an object, {\"name\", \"version\"}")
	case has:
		return ProfileRef{}, errAt(ptr, "unknown field %q", unknown)
	case v[0] == nil:
		return ProfileRef{}, errAt(ptr, "missing field \"name\"")
	}
	var r ProfileRef
	var err error
	if vpic {
		if s, ok := str(v[0]); ok && s == Reserved {
			r.Name = s
		}
	}
	if r.Name == "" {
		if r.Name, err = nameAt(v[0], ptr+"/name"); err != nil {
			return ProfileRef{}, err
		}
	}
	if v[1] != nil {
		if r.Version, err = nonEmptyAt(v[1], ptr+"/version"); err != nil {
			return ProfileRef{}, err
		}
	}
	return r, nil
}

// ruleNames are a profile line's fields.
var ruleNames = []string{"rule", "reason", "field", "fields", "part_types", "fix", "values"}

// rule reads a profile's line n.
func rule(n int, line []byte) (Rule, error) {
	raw, err := lineValue(line)
	if err != nil {
		return Rule{}, err
	}
	var v [7][]byte
	unknown, has, ok := members(raw, ruleNames, v[:])
	switch {
	case !ok:
		return Rule{}, errAt("", "must be an object")
	case has:
		return Rule{}, errAt("", "unknown field %q", unknown)
	case v[0] == nil:
		return Rule{}, errAt("", "missing field \"rule\"")
	case v[1] == nil:
		return Rule{}, errAt("", "missing field \"reason\"")
	case v[2] == nil:
		return Rule{}, errAt("", "missing field \"field\"")
	case v[5] == nil:
		return Rule{}, errAt("", "missing field \"fix\"")
	}
	r := Rule{Line: n}
	kind, err := stringAt(v[0], "/rule")
	if err != nil {
		return Rule{}, err
	}
	if r.Kind = RuleKind(kind); !slices.Contains(ruleKinds, r.Kind) {
		return Rule{}, errAt("/rule", "unknown rule %q: required, one-of, unmapped-vehicle, unmapped-part, not-carried or placeholder", kind)
	}
	if r.Reason, err = stringAt(v[1], "/reason"); err != nil {
		return Rule{}, err
	}
	if !namePattern.MatchString(r.Reason) {
		return Rule{}, errAt("/reason", "%q is not a reason code: lower-case letters, digits, '.', '_' and '-', starting with a letter or digit", r.Reason)
	}
	if r.Field, err = rowField(v[2], "/field"); err != nil {
		return Rule{}, err
	}
	switch {
	case r.Kind == RuleOneOf && v[3] == nil:
		return Rule{}, errAt("", "missing field \"fields\": a one-of rule names the fields a row needs one of")
	case r.Kind != RuleOneOf && v[3] != nil:
		return Rule{}, errAt("/fields", "only a one-of rule names fields")
	case v[3] != nil:
		if r.Fields, err = rowFields(v[3]); err != nil {
			return Rule{}, err
		}
		if !slices.Contains(r.Fields, r.Field) {
			return Rule{}, errAt("/field", "%q is not one of the rule's fields, %s", r.Field, quoted(r.Fields))
		}
	}
	switch {
	case r.Kind == RulePlaceholder && v[6] == nil:
		return Rule{}, errAt("", "missing field \"values\": a placeholder rule names the values that stand for none")
	case r.Kind != RulePlaceholder && v[6] != nil:
		return Rule{}, errAt("/values", "only a placeholder rule names values")
	case v[6] != nil:
		if r.Values, err = placeholders(v[6], r.Field); err != nil {
			return Rule{}, err
		}
	}
	if v[4] != nil {
		if r.Kind == RuleUnmappedPart {
			return Rule{}, errAt("/part_types", "an unmapped-part rule takes no part types: the row's part reaches none")
		}
		if r.PartTypes, err = partTypeIDs(v[4]); err != nil {
			return Rule{}, err
		}
	}
	if r.Fix, err = nonEmptyAt(v[5], "/fix"); err != nil {
		return Rule{}, err
	}
	return r, nil
}

// rowField reads raw, at ptr, as one of RowFields.
func rowField(raw []byte, ptr string) (string, error) {
	s, err := stringAt(raw, ptr)
	if err != nil {
		return "", err
	}
	if !slices.Contains(RowFields, s) {
		return "", errAt(ptr, "%q is not a row field: %s", s, quoted(RowFields))
	}
	return s, nil
}

// rowFields reads raw, a one-of rule's fields: two or more distinct row
// fields.
func rowFields(raw []byte) ([]string, error) {
	items, ok := items(raw, nil)
	if !ok {
		return nil, errAt("/fields", "must be an array of row fields")
	}
	var out []string
	for i, raw := range items {
		ptr := "/fields/" + strconv.Itoa(i)
		s, err := rowField(raw, ptr)
		if err != nil {
			return nil, err
		}
		if slices.Contains(out, s) {
			return nil, errAt(ptr, "duplicate field %q", s)
		}
		out = append(out, s)
	}
	if len(out) < 2 {
		return nil, errAt("/fields", "must name at least two fields: a rule on one is required")
	}
	return out, nil
}

// pricePattern is a placeholder price: a decimal number, digits with an
// optional fraction.
var pricePattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

// placeholders reads raw, a placeholder rule's values: one or more
// distinct, non-empty strings, each a decimal number when field is price.
func placeholders(raw []byte, field string) ([]string, error) {
	items, ok := items(raw, nil)
	if !ok {
		return nil, errAt("/values", "must be an array of strings")
	}
	var out []string
	for i, raw := range items {
		ptr := "/values/" + strconv.Itoa(i)
		s, err := nonEmptyAt(raw, ptr)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(s) != s {
			return nil, errAt(ptr, "%q has white space around it: a row's value is compared trimmed, so it would never match", s)
		}
		if field == "price" {
			if !pricePattern.MatchString(s) {
				return nil, errAt(ptr, "%q is not a price: a decimal number, such as 99999 or 0.01", s)
			}
		}
		if slices.Contains(out, s) {
			return nil, errAt(ptr, "duplicate value %q", s)
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, errAt("/values", "must name at least one value")
	}
	return out, nil
}

// partTypeIDs reads raw, a rule's part types: one or more distinct,
// non-empty ids.
func partTypeIDs(raw []byte) ([]string, error) {
	items, ok := items(raw, nil)
	if !ok {
		return nil, errAt("/part_types", "must be an array of spine ids")
	}
	var out []string
	for i, raw := range items {
		ptr := "/part_types/" + strconv.Itoa(i)
		s, err := nonEmptyAt(raw, ptr)
		if err != nil {
			return nil, err
		}
		if slices.Contains(out, s) {
			return nil, errAt(ptr, "duplicate part type %q", s)
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, errAt("/part_types", "must name at least one part type: leave it out for every row")
	}
	return out, nil
}

// addRule accepts r, about to be rule i, refusing it when a rule before it
// has its reason code, or holds for some of r's rows (overlaps) and is of
// its kind on its fields, or says the opposite of it: one requires a field
// the other does not carry.
func (p *Profile) addRule(r *Rule, i, _ int) error {
	for _, q := range p.Rules[:i] {
		switch {
		case q.Reason == r.Reason:
			return errAt("/reason", "duplicate reason %q: line %d has it too", r.Reason, q.Line)
		case !overlaps(&q, r):
		case q.Kind == r.Kind && sameFields(&q, r):
			return errAt("/rule", "duplicate rule: line %d is %s rule on the same fields, for %s", q.Line, ruleNoun(q.Kind), sharedRows(&q, r))
		case (q.Kind == RuleRequired && r.Kind == RuleNotCarried || q.Kind == RuleNotCarried && r.Kind == RuleRequired) && q.Field == r.Field:
			return errAt("/field", "line %d is %s rule on %q, for %s: a field is required or not carried, never both", q.Line, ruleNoun(q.Kind), r.Field, sharedRows(&q, r))
		}
	}
	return nil
}

// overlaps reports whether two rules hold for some row alike: either
// holds for every row (no part types), or they share a part type.
func overlaps(q, r *Rule) bool {
	return q.PartTypes == nil || r.PartTypes == nil || slices.ContainsFunc(q.PartTypes, func(id string) bool { return slices.Contains(r.PartTypes, id) })
}

// sharedRows says which rows two overlapping rules both hold for: every
// row, or the first part type they share.
func sharedRows(q, r *Rule) string {
	switch {
	case q.PartTypes == nil && r.PartTypes == nil:
		return "every row"
	case q.PartTypes == nil:
		return "part type " + strconv.Quote(r.PartTypes[0])
	}
	i := slices.IndexFunc(q.PartTypes, func(id string) bool { return r.PartTypes == nil || slices.Contains(r.PartTypes, id) })
	return "part type " + strconv.Quote(q.PartTypes[i])
}

// sameFields reports whether two rules of one kind test the same fields:
// an unmapped rule tests the row's vehicle or part, whatever field it
// names to fix; a one-of rule its fields, in any order; the others their
// field.
func sameFields(q, r *Rule) bool {
	switch r.Kind {
	case RuleUnmappedVehicle, RuleUnmappedPart:
		return true
	case RuleOneOf:
		return len(q.Fields) == len(r.Fields) && !slices.ContainsFunc(q.Fields, func(s string) bool { return !slices.Contains(r.Fields, s) })
	}
	return q.Field == r.Field
}

func ruleNoun(k RuleKind) string {
	switch k {
	case RuleUnmappedVehicle, RuleUnmappedPart:
		return "an " + string(k)
	}
	return "a " + string(k)
}

// linkProfile checks profile f against the files loaded with it, byName:
// its vehicle vocabulary (or vpic) and its part vocabulary or spine
// loaded and of their kinds, and every part type a rule is scoped to an
// id of the spine its part vocabulary is on.
func linkProfile(f *File, byName map[string]*File) Faults {
	p := f.Profile
	var faults Faults
	if name := p.Vehicles.Name; name != Reserved {
		switch g := byName[name]; {
		case g == nil:
			faults = append(faults, fault(f.Path, 1, "/vehicles/name: vehicle vocabulary %q is not loaded", name))
		case g.Kind != KindVocabulary || g.Subject != SubjectVehicle:
			faults = append(faults, fault(f.Path, 1, "/vehicles/name: %q is %s, not a vehicle vocabulary", name, fileNoun(g)))
		}
	}
	var spine *File
	switch g := byName[p.Parts.Name]; {
	case g == nil:
		faults = append(faults, fault(f.Path, 1, "/parts/name: part vocabulary or spine %q is not loaded", p.Parts.Name))
	case g.Kind == KindSpine:
		spine = g
	case g.Kind == KindVocabulary && g.Subject == SubjectPart:
		if s := byName[g.Spine]; s != nil && s.Kind == KindSpine {
			spine = s // a missing one is the part vocabulary's fault
		}
	default:
		faults = append(faults, fault(f.Path, 1, "/parts/name: %q is %s, not a part vocabulary or a spine", p.Parts.Name, fileNoun(g)))
	}
	if spine == nil {
		return faults
	}
	for _, r := range p.Rules {
		for i, id := range r.PartTypes {
			if _, ok := spine.SpineEntry(id); !ok {
				faults = append(faults, fault(f.Path, r.Line, "/part_types/%d: spine %q has no id %q", i, spine.Name, id))
			}
		}
	}
	return faults
}

// fileNoun is what g is, in a sentence: "a part vocabulary", "a stock
// source".
func fileNoun(g *File) string {
	if g.Kind == KindVocabulary {
		return "a " + string(g.Subject) + " vocabulary"
	}
	return g.Kind.noun()
}

// profile measures profile d.f's drift: each file it names a version of
// that is loaded at another version, vpic's being the data month.
func (d *drifts) profile(byName map[string]*File) {
	p := d.f.Profile
	for _, ref := range []struct {
		ptr string
		r   ProfileRef
	}{{"/vehicles", p.Vehicles}, {"/parts", p.Parts}} {
		if ref.r.Version == "" {
			continue
		}
		loaded := d.month
		if ref.r.Name != Reserved {
			g := byName[ref.r.Name]
			if g == nil {
				continue // a fault, Link's
			}
			loaded = g.Version
		}
		if loaded != ref.r.Version {
			d.add(1, DriftVocabularyVersion, "%s/version: the profile was written against %q version %q, and version %q is loaded", ref.ptr, ref.r.Name, ref.r.Version, loaded)
		}
	}
}
