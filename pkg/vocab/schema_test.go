package vocab

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/dlclark/regexp2"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// The file format's schema, the one docs/api publishes.
const (
	schemaPath = "../../docs/api/vocabulary.schema.json"
	schemaURL  = "https://github.com/joshuasprow/nitrovin/blob/main/docs/api/vocabulary.schema.json"
)

func lineSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	f, err := os.Open(schemaPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	doc, err := jsonschema.UnmarshalJSON(f)
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource(schemaURL, doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile(schemaURL)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func validLine(s *jsonschema.Schema, line string) error {
	v, err := jsonschema.UnmarshalJSON(strings.NewReader(line))
	if err != nil {
		return err
	}
	return s.Validate(v)
}

// TestSchema: every line of the fixture, and of the demo set
// (pkg/ui/demo, its vPIC catalog in pkg/ui/demo/vpic among it), which
// Open reads without a fault, validates against
// vocabulary.schema.json, and lines Read refuses alone break it too.
func TestSchema(t *testing.T) {
	s := lineSchema(t)
	paths, err := filepath.Glob("../../testdata/vocab/*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	drift, _ := filepath.Glob("../../testdata/vocab/drift/*.jsonl")
	fitment, _ := filepath.Glob("../../testdata/vocab/fitment/*.jsonl")
	if len(fitment) == 0 {
		t.Fatal("no testdata/vocab/fitment/*.jsonl")
	}
	stockFiles, _ := filepath.Glob("../../testdata/vocab/stock/*.jsonl")
	stockDrift, _ := filepath.Glob("../../testdata/vocab/stock/drift/*.jsonl")
	stockLive, _ := filepath.Glob("../../testdata/vocab/stock/live/*.jsonl")
	stockMore, _ := filepath.Glob("../../testdata/vocab/stock/more/*.jsonl")
	stockOrder, _ := filepath.Glob("../../testdata/vocab/stock/order/*.jsonl")
	stockColumns, _ := filepath.Glob("../../testdata/vocab/stock/columns/*.jsonl")
	stockVIN, _ := filepath.Glob("../../testdata/vocab/stock/vin/*.jsonl")
	if len(stockFiles) == 0 || len(stockLive) == 0 || len(stockMore) == 0 || len(stockOrder) == 0 || len(stockColumns) == 0 || len(stockVIN) == 0 {
		t.Fatal("no testdata/vocab/stock/*.jsonl, or none in its live, more, order, columns or vin")
	}
	strip, _ := filepath.Glob("../../testdata/vocab/strip/*.jsonl")
	if len(strip) == 0 {
		t.Fatal("no testdata/vocab/strip/*.jsonl")
	}
	partMode, _ := filepath.Glob("../../testdata/vocab/partmode/*.jsonl")
	if len(partMode) == 0 {
		t.Fatal("no testdata/vocab/partmode/*.jsonl")
	}
	profiles, _ := filepath.Glob("../../testdata/vocab/profile/*.jsonl")
	if len(profiles) == 0 {
		t.Fatal("no testdata/vocab/profile/*.jsonl")
	}
	demo, _ := filepath.Glob("../../pkg/ui/demo/*.jsonl")
	vpicDemo, _ := filepath.Glob("../../pkg/ui/demo/vpic/*.jsonl")
	seed, _ := filepath.Glob("../../pkg/ui/demo/seed/*.jsonl")
	if len(demo) == 0 || len(vpicDemo) == 0 || len(seed) == 0 {
		t.Fatal("no pkg/ui/demo/*.jsonl, pkg/ui/demo/vpic/*.jsonl or pkg/ui/demo/seed/*.jsonl")
	}
	for _, p := range slices.Concat(paths, drift, fitment, stockFiles, stockDrift, stockLive, stockMore, stockOrder, stockColumns, stockVIN, strip, partMode, profiles, demo, vpicDemo, seed) {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n")) {
			if err := validLine(s, string(line)); err != nil {
				t.Errorf("%s:%d does not validate: %v", p, i+1, err)
			}
		}
	}
	for _, line := range []string{
		`{"format":1,"kind":"spine","name":"vpic","version":"1"}`,
		`{"format":2,"kind":"spine","name":"parts","version":"1"}`,
		`{"format":1,"kind":"vocabulary","name":"fleet","version":"1","subject":"part","fields":["make"]}`,
		`{"format":1,"kind":"vocabulary","name":"fleet","version":"1","subject":"vehicle","fields":["make"],"spine":"parts"}`,
		`{"entry":{"make":"Dodge"},"mappings":[{"make":476,"model":1938}]}`,
		`{"entry":{"make":"Chevrolet"},"mappings":[{"ext":"ext:classics/corvair","qualifiers":{"34":["Monza"]}}]}`,
		`{"entry":{"make":"Dodge"},"mappings":[{"model":1938,"qualifiers":{}}]}`,
		`{"entry":{"make":"Dodge"},"mappings":[{"model":1938,"origin":"guessed"}]}`,
		`{"entry":{"make":"Dodge"},"mappings":[],"aliases":[]}`,
		`{"id":"packard","make_name":"Packard","make":467,"name":"Clipper"}`,
		`{"id":"pads","parent":"brakes"}`,
		`{"format":1,"kind":"catalog","name":"cat","version":"1","spine":"parts"}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"shelf","as_of":"2026-11-01"}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"yard","as_of":"2026-11-01","catalog":"cat"}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"bin","as_of":"2026-11-01"}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"shelf","catalog":"cat"}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"shelf","catalog":"cat","as_of":"2026-11-01","connector":{"postgres":{"relation":"s","dsn_env":"DSN"}}}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"shelf","catalog":"cat","release":"1","connector":{"postgres":{"relation":"s","dsn_env":"DSN"}}}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"yard","connector":{"postgres":{"relation":"s","release_relation":"r","dsn_env":"DSN"}}}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"yard","connector":{"mysql":{}}}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"yard","connector":{"postgres":{"relation":"Stock.Yard","dsn_env":"DSN"}}}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"yard","as_of":"2026-11-01","fields":"stock_number"}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"yard","as_of":"2026-11-01","fields":["stock_number",""]}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"yard","as_of":"2026-11-01","fields":["stock_number",7]}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"yard","as_of":"2026-11-01","fields":["price","row","price"]}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"yard","connector":{"postgres":{"relation":"s","dsn_env":"DSN","fields":["row"]}}}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"yard","connector":{"postgres":{"relation":"s","dsn_env":"DSN","dsn":"postgres://h"}}}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"yard","connector":{"postgres":{"relation":"s","dsn_env":"DSN","max_connections":0}}}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"shelf","catalog":"cat","as_of":"2026-11-01","acceptance_vehicle":"vehicle"}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"shelf","catalog":"cat","as_of":"2026-11-01","acceptance_vehicle":true}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"yard","as_of":"2026-11-01","acceptance_vehicle":"vin"}`,
		`{"id":"S-1","location":"a","type":"mirror","number":"M1","part":{"spine":"p","id":"mirror"}}`,
		`{"id":"S-1","location":"a","type":"mirror","number":"M1","fields":{"photos":["a.jpg"]}}`,
		`{"id":"Y-1","location":"a","year":2010}`,
		`{"format":1,"kind":"catalog","name":"cat","version":"1","spine":"parts","vehicles":"fleet","release":""}`,
		`{"format":1,"kind":"catalog","name":"cat","version":"1","spine":"parts","vehicles":"fleet","subject":"vehicle"}`,
		`{"fitment":{"type":"pads","number":"P1","side":"front"},"applications":[]}`,
		`{"fitment":{"type":"pads","number":"P1"}}`,
		`{"fitment":{"type":"pads","number":"P1"},"applications":[{"vehicle":{"make":"Dodge"}}]}`,
		`{"fitment":{"type":"pads","number":"P1"},"applications":[{"vehicle":{"make":476,"model":1938},"options":""}]}`,
		`{"fitment":{"type":"pads","number":"P1"},"applications":[],"to":{"type":"pads","number":"P2"}}`,
		`{"redirect":{"vehicle":{"model":1938},"from":"pads"}}`,
		`{"retired":{"type":"pads","number":"P0"}}`,
		`{"fitment":{"type":"pads","number":"P1"},"applications":[{"vehicle":{"ext":"ext:classics/corvair"},"options":"","qualifiers":{"34":["Monza"]}}]}`,
		`{"format":1,"kind":"profile","name":"p","version":"1","vehicles":{"name":"fleet"}}`,
		`{"format":1,"kind":"profile","name":"p","version":"1","vehicles":"fleet","parts":{"name":"listing"}}`,
		`{"format":1,"kind":"profile","name":"p","version":"1","vehicles":{"name":"fleet"},"parts":{"name":"vpic"}}`,
		`{"format":1,"kind":"profile","name":"p","version":"1","vehicles":{"name":"fleet"},"parts":{"name":"listing"},"locations":{"name":"yards"}}`,
		`{"format":1,"kind":"profile","name":"p","version":"1","vehicles":{"name":"fleet","version":""},"parts":{"name":"listing"}}`,
		`{"rule":"forbidden","field":"price","reason":"r","fix":"x"}`,
		`{"rule":"required","field":"color","reason":"r","fix":"x"}`,
		`{"rule":"required","field":"price","reason":"No Price","fix":"x"}`,
		`{"rule":"required","field":"price","reason":"r"}`,
		`{"rule":"required","field":"price","reason":"r","fix":""}`,
		`{"rule":"required","field":"price","reason":"r","fix":"x","severity":"high"}`,
		`{"rule":"required","fields":["vin","interchange"],"field":"vin","reason":"r","fix":"x"}`,
		`{"rule":"one-of","field":"vin","reason":"r","fix":"x"}`,
		`{"rule":"one-of","fields":["vin"],"field":"vin","reason":"r","fix":"x"}`,
		`{"rule":"unmapped-part","field":"part_code","part_types":["mirror"],"reason":"r","fix":"x"}`,
		`{"rule":"required","field":"side","part_types":[],"reason":"r","fix":"x"}`,
		`{"rule":"placeholder","field":"price","reason":"r","fix":"x"}`,
		`{"rule":"placeholder","field":"price","values":["call"],"reason":"r","fix":"x"}`,
		`{"rule":"required","field":"price","values":["0"],"reason":"r","fix":"x"}`,
	} {
		if validLine(s, line) == nil {
			t.Errorf("%s validates; the schema should refuse it as Read does", line)
		}
	}
	// What Read takes of a stock header's fields beyond the fixtures': an
	// empty order, and a connector's.
	for _, line := range []string{
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"yard","as_of":"2026-11-01","fields":[]}`,
		`{"format":1,"kind":"stock","name":"s","version":"1","source":"shelf","catalog":"cat","fields":["stock_number","condition","price"],"connector":{"postgres":{"relation":"s","dsn_env":"DSN"}}}`,
	} {
		if err := validLine(s, line); err != nil {
			t.Errorf("%s does not validate: %v", line, err)
		}
	}
}

// ecmaRegexp is a pattern as ECMA-262, the dialect JSON Schema names,
// reads it: regexp2's ECMAScript mode, whose \s is ECMA-262's, where Go's
// regexp (RE2) has \s ASCII and without \v.
type ecmaRegexp regexp2.Regexp

func (re *ecmaRegexp) MatchString(s string) bool {
	ok, err := (*regexp2.Regexp)(re).MatchString(s)
	return err == nil && ok
}

func (re *ecmaRegexp) String() string { return (*regexp2.Regexp)(re).String() }

// ecmaSchema is the schema's definition def, its patterns read as
// ECMA-262 reads them.
func ecmaSchema(t *testing.T, def string) *jsonschema.Schema {
	t.Helper()
	f, err := os.Open(schemaPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	doc, err := jsonschema.UnmarshalJSON(f)
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.UseRegexpEngine(func(s string) (jsonschema.Regexp, error) {
		re, err := regexp2.Compile(s, regexp2.ECMAScript)
		if err != nil {
			return nil, err
		}
		return (*ecmaRegexp)(re), nil
	})
	if err := c.AddResource(schemaURL, doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile(schemaURL + "#/$defs/" + def)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestExtensionIDs: Read and the schema, its patterns read as ECMA-262
// reads them, refuse and accept the same extension ids, and the same ids
// in an extension reference: those with '/' or white space as entry
// fields' normalization has it (unicode.IsSpace), NBSP, NEL and \v among
// it, refused; any other character, U+FEFF (in ECMA-262's \s, not
// unicode.IsSpace) among them, accepted. Every character of the Basic
// Multilingual Plane, where every white space character is, and some
// beyond it.
func TestExtensionIDs(t *testing.T) {
	ext, ref := ecmaSchema(t, "Extension"), ecmaSchema(t, "ExtensionRef")
	ids := []string{"packard", "a\u00a0b", "a\u0085b", "a\vb", "a\ufeffb", "a b", "a/b", "a\U0001F697b", "a\U0010FFFFb"}
	for r := rune(0); r <= 0xFFFF; r++ {
		if utf8.ValidRune(r) {
			ids = append(ids, "a"+string(r)+"b")
		}
	}
	bad := 0
	for _, id := range ids {
		want := !strings.ContainsFunc(id, func(r rune) bool { return r == '/' || unicode.IsSpace(r) })
		line, err := json.Marshal(map[string]string{"id": id, "make_name": "Packard"})
		if err != nil {
			t.Fatal(err)
		}
		_, readErr := extension(1, line)
		schemaErr := ext.Validate(map[string]any{"id": id, "make_name": "Packard"})
		raw, err := json.Marshal("ext:classics/" + id)
		if err != nil {
			t.Fatal(err)
		}
		_, refErr := extRefAt(raw, "/ext")
		refSchemaErr := ref.Validate("ext:classics/" + id)
		for _, got := range []struct {
			what string
			err  error
		}{{"Read's id", readErr}, {"the schema's id", schemaErr}, {"Read's reference", refErr}, {"the schema's reference", refSchemaErr}} {
			if (got.err == nil) != want {
				if bad++; bad <= 20 {
					t.Errorf("%+q: %s: %v; want accepted %v", id, got.what, got.err, want)
				}
			}
		}
	}
	if bad > 20 {
		t.Errorf("and %d more", bad-20)
	}
}
