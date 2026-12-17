package vocab

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// profileHeader is the header of the profiles the fault cases are built
// from: speaking fleet and listing, partHeader's vocabulary on spine
// parts.
const profileHeader = `{"format":1,"kind":"profile","name":"partner","version":"1","vehicles":{"name":"fleet"},"parts":{"name":"listing"}}`

// TestProfileFaults refuses one profile per fault class, each at the line
// it is on (#427): a malformed line, an unknown field, an unknown rule
// kind or row field, a duplicate reason code or rule, and a vocabulary or
// part type no loaded file defines.
func TestProfileFaults(t *testing.T) {
	price := `{"rule":"required","field":"price","reason":"no-price","fix":"Give a price."}`
	spoken := []file{{"fleet.jsonl", lines(vehicleHeader)}, {"listing.jsonl", lines(partHeader)}, {"parts.jsonl", lines(spineHeader, `{"id":"mirror"}`, `{"id":"fender"}`, `{"id":"door"}`)}}
	profile := func(l ...string) []file {
		return append(slices.Clone(spoken), file{"partner.jsonl", append([]string{profileHeader}, l...)})
	}
	header := func(from, to string) []file {
		return append(slices.Clone(spoken), file{"partner.jsonl", lines(strings.Replace(profileHeader, from, to, 1), price)})
	}
	for _, tc := range []struct {
		name   string
		files  []file
		line   int
		detail string // a substring of the fault's detail
	}{
		{"malformed rule", profile(price, `{"rule":"required"`), 3, "malformed JSON"},
		{"rule not an object", profile(`["required","price"]`), 2, "must be an object"},
		{"unknown rule field", profile(`{"rule":"required","field":"price","reason":"no-price","fix":"Give a price.","severity":"high"}`), 2, `unknown field "severity"`},
		{"missing fix", profile(`{"rule":"required","field":"price","reason":"no-price"}`), 2, `missing field "fix"`},
		{"empty fix", profile(`{"rule":"required","field":"price","reason":"no-price","fix":""}`), 2, "/fix: must not be empty"},
		{"unknown rule kind", profile(`{"rule":"forbidden","field":"price","reason":"no-price","fix":"x"}`), 2, `/rule: unknown rule "forbidden"`},
		{"unknown row field", profile(`{"rule":"required","field":"color","reason":"no-color","fix":"x"}`), 2, `/field: "color" is not a row field`},
		{"unknown one-of field", profile(`{"rule":"one-of","fields":["vin","color"],"field":"vin","reason":"r","fix":"x"}`), 2, `/fields/1: "color" is not a row field`},
		{"bad reason code", profile(`{"rule":"required","field":"price","reason":"No Price","fix":"x"}`), 2, `/reason: "No Price" is not a reason code`},
		{"duplicate reason code", profile(price, `{"rule":"required","field":"grade","reason":"no-price","fix":"x"}`), 3, `/reason: duplicate reason "no-price": line 2`},
		{"duplicate rule", profile(price, `{"rule":"required","field":"price","reason":"price-missing","fix":"x"}`), 3, "/rule: duplicate rule: line 2 is a required rule"},
		{"duplicate one-of in another order", profile(`{"rule":"one-of","fields":["vin","interchange"],"field":"vin","reason":"a","fix":"x"}`, `{"rule":"one-of","fields":["interchange","vin"],"field":"interchange","reason":"b","fix":"x"}`), 3, "/rule: duplicate rule: line 2 is a one-of rule"},
		{"duplicate unmapped rule", profile(`{"rule":"unmapped-vehicle","field":"vin","reason":"a","fix":"x"}`, `{"rule":"unmapped-vehicle","field":"stock_number","reason":"b","fix":"x"}`), 3, "/rule: duplicate rule"},
		{"duplicate rule on a shared part type", profile(`{"rule":"required","field":"side","part_types":["mirror","door"],"reason":"a","fix":"x"}`, `{"rule":"required","field":"side","part_types":["fender","door"],"reason":"b","fix":"x"}`), 3, `/rule: duplicate rule: line 2 is a required rule on the same fields, for part type "door"`},
		{"duplicate rule, one for every row", profile(`{"rule":"required","field":"side","reason":"a","fix":"x"}`, `{"rule":"required","field":"side","part_types":["fender"],"reason":"b","fix":"x"}`), 3, `/rule: duplicate rule: line 2 is a required rule on the same fields, for part type "fender"`},
		{"required and not carried on a shared part type", profile(`{"rule":"required","field":"grade","part_types":["mirror"],"reason":"a","fix":"x"}`, `{"rule":"not-carried","field":"grade","reason":"b","fix":"x"}`), 3, `/field: line 2 is a required rule on "grade", for part type "mirror"`},
		{"placeholder with white space", profile(`{"rule":"placeholder","field":"side","values":["n/a "],"reason":"r","fix":"x"}`), 2, `/values/0: "n/a " has white space around it`},
		{"required and not carried", profile(price, `{"rule":"not-carried","field":"price","reason":"price-dropped","fix":"x"}`), 3, `/field: line 2 is a required rule on "price"`},
		{"one-of on one field", profile(`{"rule":"one-of","fields":["vin"],"field":"vin","reason":"r","fix":"x"}`), 2, "/fields: must name at least two fields"},
		{"one-of field not among its fields", profile(`{"rule":"one-of","fields":["vin","interchange"],"field":"price","reason":"r","fix":"x"}`), 2, `/field: "price" is not one of the rule's fields`},
		{"fields on another kind", profile(`{"rule":"required","fields":["vin","interchange"],"field":"vin","reason":"r","fix":"x"}`), 2, "/fields: only a one-of rule names fields"},
		{"part types on unmapped-part", profile(`{"rule":"unmapped-part","field":"part_code","part_types":["mirror"],"reason":"r","fix":"x"}`), 2, "/part_types: an unmapped-part rule takes no part types"},
		{"empty part types", profile(`{"rule":"required","field":"side","part_types":[],"reason":"r","fix":"x"}`), 2, "/part_types: must name at least one part type"},
		{"placeholder without values", profile(`{"rule":"placeholder","field":"price","reason":"r","fix":"x"}`), 2, `missing field "values"`},
		{"values on another kind", profile(`{"rule":"required","field":"price","values":["0"],"reason":"r","fix":"x"}`), 2, "/values: only a placeholder rule names values"},
		{"placeholder price not a number", profile(`{"rule":"placeholder","field":"price","values":["99999","call"],"reason":"r","fix":"x"}`), 2, `/values/1: "call" is not a price`},
		{"duplicate placeholder", profile(`{"rule":"placeholder","field":"price","values":["0","0"],"reason":"r","fix":"x"}`), 2, `/values/1: duplicate value "0"`},
		{"duplicate placeholder rule", profile(`{"rule":"placeholder","field":"price","values":["0"],"reason":"a","fix":"x"}`, `{"rule":"placeholder","field":"price","values":["99999"],"reason":"b","fix":"x"}`), 3, "/rule: duplicate rule: line 2 is a placeholder rule"},
		{"unknown header field", header(`}`, `,"locations":{"name":"yards"}}`), 1, `unknown field "locations"`},
		{"missing parts", header(`,"parts":{"name":"listing"}`, ``), 1, `missing field "parts"`},
		{"vehicles not an object", header(`{"name":"fleet"}`, `"fleet"`), 1, "/vehicles: must be an object"},
		{"unknown reference field", header(`{"name":"fleet"}`, `{"name":"fleet","release":"7"}`), 1, `/vehicles: unknown field "release"`},
		{"empty reference version", header(`{"name":"fleet"}`, `{"name":"fleet","version":""}`), 1, "/vehicles/version: must not be empty"},
		{"parts as vpic", header(`{"name":"listing"}`, `{"name":"vpic"}`), 1, `/parts/name: "vpic" is reserved`},

		// Faults between files (Link).
		{"vehicle vocabulary not loaded", header(`"fleet"`, `"trucks"`), 1, `/vehicles/name: vehicle vocabulary "trucks" is not loaded`},
		{"vehicles of another kind", header(`"fleet"`, `"listing"`), 1, `/vehicles/name: "listing" is a part vocabulary, not a vehicle vocabulary`},
		{"part vocabulary not loaded", header(`"listing"`, `"catalog-codes"`), 1, `/parts/name: part vocabulary or spine "catalog-codes" is not loaded`},
		{"parts of another kind", header(`"listing"`, `"fleet"`), 1, `/parts/name: "fleet" is a vehicle vocabulary, not a part vocabulary or a spine`},
		{"part type not in the spine", profile(price, `{"rule":"required","field":"side","part_types":["mirror","hood"],"reason":"no-side","fix":"x"}`), 3, `/part_types/1: spine "parts" has no id "hood"`},
		{"two files with one name", append(profile(price), file{"other.jsonl", lines(profileHeader, price)}), 1, `"partner" is also the name of`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			var paths []string
			for _, f := range tc.files {
				p := filepath.Join(dir, f.name)
				if err := os.WriteFile(p, []byte(strings.Join(f.lines, "\n")+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				paths = append(paths, p)
			}
			files, err := Open(paths...)
			faults, ok := errors.AsType[Faults](err)
			if !ok {
				t.Fatalf("Open: %d files, error %v; want Faults", len(files), err)
			}
			if len(faults) != 1 {
				t.Fatalf("faults %v; want one", faults)
			}
			f := faults[0]
			want := filepath.Join(dir, tc.files[len(tc.files)-1].name)
			if tc.name != "two files with one name" {
				want = filepath.Join(dir, "partner.jsonl")
			}
			if f.File != want || f.Line != tc.line || f.Severity != SeverityFault || !strings.Contains(f.Detail, tc.detail) {
				t.Errorf("fault %+v; want %s:%d, a fault naming %q", f, filepath.Base(want), tc.line, tc.detail)
			}
		})
	}
}

// TestProfileScopes: rules of one kind on one field, or a field required
// and not carried, are no fault when they hold for separate part types.
func TestProfileScopes(t *testing.T) {
	dir := t.TempDir()
	for name, ls := range map[string][]string{
		"fleet.jsonl":   lines(vehicleHeader),
		"listing.jsonl": lines(partHeader),
		"parts.jsonl":   lines(spineHeader, `{"id":"mirror"}`, `{"id":"fender"}`),
		"partner.jsonl": lines(profileHeader,
			`{"rule":"required","field":"side","part_types":["mirror"],"reason":"no-mirror-side","fix":"Say which side the mirror is from."}`,
			`{"rule":"required","field":"side","part_types":["fender"],"reason":"no-fender-side","fix":"Say which side the fender is from."}`,
			`{"rule":"required","field":"grade","part_types":["mirror"],"reason":"no-grade","fix":"Grade the mirror."}`,
			`{"rule":"not-carried","field":"grade","part_types":["fender"],"reason":"grade-dropped","fix":"Fenders are listed ungraded."}`),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Join(ls, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if f := files[slices.IndexFunc(files, func(f *File) bool { return f.Kind == KindProfile })]; len(f.Profile.Rules) != 4 {
		t.Errorf("rules %+v; want all four", f.Profile.Rules)
	}
}

// TestProfile: the profile fixture loads beside the vocabularies it
// speaks, its rules as written, kept apart from what translate and list
// read; a profile that names another version of a loaded file, or of the
// data month, drifts and loads.
func TestProfile(t *testing.T) {
	files, err := Open("../../testdata/vocab", "../../testdata/vocab/profile")
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(month{}, files)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range s.Profiles() {
		names = append(names, f.Name+" "+f.Version)
	}
	if want := []string{"marketplace 2026.12", "receiver 1"}; !slices.Equal(names, want) {
		t.Fatalf("profiles %q; want %q", names, want)
	}
	p := s.File("marketplace").Profile
	if p.Vehicles != (ProfileRef{"fleet", "2026.11"}) || p.Parts != (ProfileRef{"listing", "2026.11"}) || !strings.HasPrefix(p.Note, "synthetic: ") {
		t.Errorf("marketplace speaks %+v and %+v, note %q", p.Vehicles, p.Parts, p.Note)
	}
	var rules []string
	for _, r := range p.Rules {
		rules = append(rules, string(r.Kind)+" "+r.Field+" "+strings.Join(r.Fields, "|")+" "+strings.Join(r.Values, "|")+" "+strings.Join(r.PartTypes, "|")+" "+r.Reason)
	}
	want := []string{
		"required price    no-price",
		"placeholder price  99999|0.01  placeholder-price",
		"required side   fender-lf|fender-rf no-side",
		"one-of vin vin|interchange   no-vin-or-interchange",
		"unmapped-vehicle vin    unmapped-model",
		"unmapped-part part_code    unmapped-category",
		"not-carried oe_number    oe-number-dropped",
	}
	if !slices.Equal(rules, want) {
		t.Errorf("rules:\n%s\nwant:\n%s", strings.Join(rules, "\n"), strings.Join(want, "\n"))
	}
	if r := p.Rules[0]; r.Line != 2 || r.Fix != "Give the part a list price." || !r.Kind.Drops() || p.Rules[6].Kind.Drops() || !p.Rules[1].Kind.Drops() {
		t.Errorf("rule %+v; want line 2 with its fix, dropping a row, and not-carried keeping it", r)
	}
	if s.File("receiver").Profile.Vehicles != (ProfileRef{Name: Reserved}) {
		t.Errorf("receiver speaks %+v; want vpic", s.File("receiver").Profile.Vehicles)
	}
	for _, f := range s.Files() {
		if f.Kind == KindProfile {
			t.Errorf("Files has profile %q: translate and list read no profile", f.Name)
		}
	}
	if _, err := s.List(ListQuery{Of: "marketplace"}); err == nil || !strings.Contains(err.Error(), `"marketplace" is a profile`) {
		t.Errorf("list of a profile: %v; want refused", err)
	}
	versions := func(files []*File) []string {
		var out []string
		for _, f := range Drift(month{}, files) {
			if f.Drift == DriftVocabularyVersion {
				out = append(out, string(f.Drift)+" "+f.String())
			}
		}
		return out
	}
	if d := versions(files); len(d) != 0 {
		t.Errorf("drift %v; want none of the fixture's profiles", d)
	}

	// Another version of each file named: drift, at the header, and the
	// files load.
	partner, err := Read("partner", strings.NewReader(`{"format":1,"kind":"profile","name":"partner","version":"1","vehicles":{"name":"vpic","version":"2026_09"},"parts":{"name":"listing","version":"2026.10"}}`+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, partner)
	if _, err := NewSet(month{}, files); err != nil {
		t.Fatalf("drift refused: %v", err)
	}
	want = []string{
		`vocabulary-version partner:1: /vehicles/version: the profile was written against "vpic" version "2026_09", and version "2026_10" is loaded`,
		`vocabulary-version partner:1: /parts/version: the profile was written against "listing" version "2026.10", and version "2026.11" is loaded`,
	}
	if got := versions(files); !slices.Equal(got, want) {
		t.Errorf("drift:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
