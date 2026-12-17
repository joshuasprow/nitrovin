package ui

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
)

// The demo set's license check (#431): every id and name in pkg/ui/demo
// is invented, so the public repository carries no licensed catalog's,
// yard system's or parts standard's ids, and no vendor's or deployer's
// name. A file of the set passes when:
//
//   - its header's name starts demo-;
//   - every identifier (a code, an interchange or catalog number, an
//     invented base-vehicle or part-terminology id, a stock number, a
//     location, a release, an OE number) starts DEMO- or demo-; under
//     `id` and `ext` alone, a spine's or extension set's own lower-case
//     word id (alternator, vw-type-2) passes too;
//   - no value has the shape of a licensed interchange number: three
//     digits, then five, run together or split by a dash or a space;
//   - no value holds a denied name anywhere in it, once folded: lower
//     case, accents removed, and every character but a–z and 0–9
//     dropped, so AcmeParts, DEMO-ACMEYARD, acme2 and Acmé all hold acme.
//
// The deny list built in holds generic names only, so the repository
// names no one. A deployer's CI adds its own: NITROVIN_DEMO_DENY names a
// file of plain names, one per line ("#" starts a comment), kept in the
// deployer's private repository. Unset, the check runs on the built-in
// list alone.

// denyEntry is one denied name: the first 16 hex digits of the SHA-256 of
// its folded form, and that form's length in bytes.
type denyEntry struct {
	hash string
	n    int
}

// demoDenyBuiltIn are the names every run denies.
var demoDenyBuiltIn = []denyEntry{
	{"822b33ad87c148a0", 4}, // acme
}

// denyEnv names the file of a deployer's further denied names.
const denyEnv = "NITROVIN_DEMO_DENY"

var denyKey = regexp.MustCompile(`^[0-9a-f]{16}$`)

// minDenied is the shortest folded name a deny list may hold: a shorter
// one is in too many words to mean anything.
const minDenied = 3

// accents fold the Latin letters with marks that names carry.
var accents = map[rune]string{
	'à': "a", 'á': "a", 'â': "a", 'ã': "a", 'ä': "a", 'å': "a", 'ā': "a", 'ă': "a", 'ą': "a",
	'æ': "ae", 'ç': "c", 'ć': "c", 'č': "c", 'ď': "d", 'đ': "d",
	'è': "e", 'é': "e", 'ê': "e", 'ë': "e", 'ē': "e", 'ė': "e", 'ę': "e", 'ě': "e",
	'ğ': "g", 'ì': "i", 'í': "i", 'î': "i", 'ï': "i", 'ī': "i", 'į': "i", 'ı': "i",
	'ł': "l", 'ñ': "n", 'ń': "n", 'ň': "n",
	'ò': "o", 'ó': "o", 'ô': "o", 'õ': "o", 'ö': "o", 'ø': "o", 'ō': "o", 'ő': "o", 'œ': "oe",
	'ř': "r", 'ś': "s", 'š': "s", 'ş': "s", 'ß': "ss", 'ť': "t", 'ţ': "t",
	'ù': "u", 'ú': "u", 'û': "u", 'ü': "u", 'ū': "u", 'ů': "u", 'ű': "u", 'ų': "u",
	'ý': "y", 'ÿ': "y", 'ź': "z", 'ż': "z", 'ž': "z",
}

// fold is s as the deny list compares it: lower case, accents removed,
// only a–z and 0–9 kept.
func fold(s string) string {
	var b strings.Builder
	for _, r := range s {
		r = unicode.ToLower(r)
		if a, ok := accents[r]; ok {
			b.WriteString(a)
		} else if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// denyHash is a folded name's deny key.
func denyHash(folded string) string {
	sum := sha256.Sum256([]byte(folded))
	return hex.EncodeToString(sum[:])[:16]
}

// denyList is a deny list by length: each length to its keys.
type denyList map[int]map[string]bool

func (d denyList) add(e denyEntry) {
	if d[e.n] == nil {
		d[e.n] = map[string]bool{}
	}
	d[e.n][e.hash] = true
}

// demoDenyList is the built-in deny list and the deployer's names from
// NITROVIN_DEMO_DENY's file, if it names one.
func demoDenyList(t testing.TB) denyList {
	t.Helper()
	d := denyList{}
	for _, e := range demoDenyBuiltIn {
		if !denyKey.MatchString(e.hash) || e.n < minDenied {
			t.Fatalf("deny entry %+v: want 16 lower-case hex digits and a length of %d or more", e, minDenied)
		}
		d.add(e)
	}
	path := os.Getenv(denyEnv)
	if path == "" {
		return d
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v", denyEnv, err)
	}
	for i, line := range strings.Split(string(b), "\n") {
		if line = strings.TrimSpace(line); line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := fold(line)
		if len(f) < minDenied {
			t.Fatalf("%s:%d: a name of %d letters and digits once folded; want %d or more", path, i+1, len(f), minDenied)
		}
		d.add(denyEntry{denyHash(f), len(f)})
	}
	return d
}

// deniedIn is the key of the first denied name s holds, folded, "" for
// none.
func deniedIn(s string, deny denyList) string {
	f := fold(s)
	for n, keys := range deny {
		for i := 0; i+n <= len(f); i++ {
			if h := denyHash(f[i : i+n]); keys[h] {
				return h
			}
		}
	}
	return ""
}

// demoIDKeys are the JSON members that hold an identifier; wordIDKeys
// are those where a lower-case word id passes.
var (
	demoIDKeys = []string{"id", "ext", "code", "interchange", "base_vehicle_id", "part_terminology_id", "number", "stock_number", "location", "release", "oe_number"}
	wordIDKeys = []string{"id", "ext"}
)

// demoIDColumns are the Demo Yard's columns that hold an identifier.
var demoIDColumns = []string{"Stock #", "Part Code", "Interchange", "OE #", "Location"}

var (
	// licensedShape is a commercial interchange number's shape.
	licensedShape = regexp.MustCompile(`(^|[^0-9])[0-9]{3}[- ]?[0-9]{5}([^0-9]|$)`)
	// wordID is a spine's or extension set's own id: lower-case words.
	wordID = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
)

// marked reports whether s carries the demo's mark.
func marked(s string) bool {
	return strings.HasPrefix(s, "DEMO-") || strings.HasPrefix(s, "demo-") || strings.HasPrefix(s, "ext:demo-")
}

// syntheticFindings are the license check's findings in one file of the
// demo set, by its name and bytes, against the deny list given.
func syntheticFindings(name string, data []byte, deny denyList) []string {
	var out []string
	text := func(where, s string) {
		if licensedShape.MatchString(s) {
			out = append(out, fmt.Sprintf("%s: %q has a licensed interchange number's shape", where, s))
		}
		if h := deniedIn(s, deny); h != "" {
			out = append(out, fmt.Sprintf("%s: %q holds a denied name (%s)", where, s, h))
		}
	}
	switch filepath.Ext(name) {
	case ".jsonl":
		sc := bufio.NewScanner(bytes.NewReader(data))
		sc.Buffer(nil, 1<<20)
		for line := 1; sc.Scan(); line++ {
			var v any
			if err := json.Unmarshal(sc.Bytes(), &v); err != nil {
				out = append(out, fmt.Sprintf("%s:%d: %v", name, line, err))
				continue
			}
			if line == 1 {
				if h, _ := v.(map[string]any); h == nil || !strings.HasPrefix(fmt.Sprint(h["name"]), "demo-") {
					out = append(out, fmt.Sprintf("%s:1: the header's name does not start demo-", name))
				}
			}
			var walk func(where, key string, v any)
			walk = func(where, key string, v any) {
				switch v := v.(type) {
				case map[string]any:
					for k, x := range v {
						text(where+"/"+k, k)
						walk(where+"/"+k, k, x)
					}
				case []any:
					for i, x := range v {
						walk(fmt.Sprintf("%s/%d", where, i), key, x)
					}
				case string:
					text(where, v)
					if line > 1 && slices.Contains(demoIDKeys, key) && !marked(v) && !(slices.Contains(wordIDKeys, key) && wordID.MatchString(v)) {
						out = append(out, fmt.Sprintf("%s: %q is an identifier not marked invented (DEMO-)", where, v))
					}
				}
			}
			walk(fmt.Sprintf("%s:%d:", name, line), "", v)
		}
	case ".csv":
		rows, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
		if err != nil {
			return append(out, fmt.Sprintf("%s: %v", name, err))
		}
		for i, row := range rows {
			for j, cell := range row {
				where := fmt.Sprintf("%s:%d:%s", name, i+1, rows[0][j])
				text(where, cell)
				if i > 0 && cell != "" && slices.Contains(demoIDColumns, rows[0][j]) && !marked(cell) {
					out = append(out, fmt.Sprintf("%s: %q is an identifier not marked invented (DEMO-)", where, cell))
				}
			}
		}
	default:
		out = append(out, fmt.Sprintf("%s: the license check reads only .jsonl and .csv", name))
	}
	return out
}

// TestDemoSynthetic is the license check over every file of the demo set,
// its vPIC catalog and the seed among them.
func TestDemoSynthetic(t *testing.T) {
	deny := demoDenyList(t)
	n := 0
	err := filepath.WalkDir(demoDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		n++
		for _, f := range syntheticFindings(path, b, deny) {
			t.Error(f)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < 10 {
		t.Fatalf("the license check read %d files of the demo set", n)
	}
}

// TestSyntheticFindings: the license check refuses what it is for.
func TestSyntheticFindings(t *testing.T) {
	deny := denyList{}
	deny.add(denyEntry{denyHash("acme"), 4})
	header := `{"format":1,"kind":"vocabulary","name":"demo-x","version":"1"}` + "\n"
	for _, c := range []struct {
		name, data string
		finds      bool
	}{
		{"demo-ok.jsonl", `{"format":1,"kind":"vocabulary","name":"demo-ok","version":"1","subject":"part","fields":["code"],"spine":"demo-part-types"}` + "\n" + `{"entry":{"code":"DEMO-ALT"},"mappings":[{"id":"alternator"}]}` + "\n", false},
		{"ext.jsonl", header + `{"entry":{"make":"Volkswagen","model":"Type 2"},"mappings":[{"ext":"ext:demo-classics/vw-type-2"}]}` + "\n", false},
		{"real-name.jsonl", `{"format":1,"kind":"spine","name":"parts","version":"1"}` + "\n", true},
		{"code.jsonl", header + `{"entry":{"code":"ALT-17"},"mappings":[]}` + "\n", true},
		{"word-code.jsonl", header + `{"entry":{"code":"alternator"},"mappings":[]}` + "\n", true},
		{"word-location.jsonl", header + `{"id":"DEMO-1","location":"north"}` + "\n", true},
		{"numeric.jsonl", header + `{"entry":{"part_terminology_id":"1234"},"mappings":[]}` + "\n", true},
		{"shape.jsonl", header + `{"entry":{"code":"DEMO-601-01234"},"mappings":[]}` + "\n", true},
		{"shape-run.jsonl", header + `{"entry":{"code":"DEMO-60101234"},"mappings":[]}` + "\n", true},
		{"shape-space.jsonl", header + `{"entry":{"code":"DEMO-601 01234"},"mappings":[]}` + "\n", true},
		{"vendor.jsonl", header + `{"entry":{"make":"Ford","model":"F-150"},"mappings":[],"note":"from the Ac-Me catalog"}` + "\n", true},
		{"vendor-run.jsonl", header + `{"entry":{"code":"DEMO-ACMEYARD"},"mappings":[]}` + "\n", true},
		{"vendor-key.jsonl", header + `{"entry":{"acme2":"DEMO-1"},"mappings":[]}` + "\n", true},
		{"yard.csv", "Stock #,Interchange,Make\nDEMO-1,DEMO-10001,Ford\n", false},
		{"yard.csv", "Stock #,Interchange,Make\nDEMO-1,10001,Ford\n", true},
		{"yard.csv", "Stock #,Interchange,Make\nDEMO-1,DEMO-10001,AcmeParts\n", true},
		{"yard.csv", "Stock #,Interchange,Make\nDEMO-1,DEMO-10001,Acmé Motors\n", true},
	} {
		if got := syntheticFindings(c.name, []byte(c.data), deny); (len(got) > 0) != c.finds {
			t.Errorf("%s %s: %q; want findings %v", c.name, c.data, got, c.finds)
		}
	}
}

// TestDemoDenyFile: a deployer's names, from NITROVIN_DEMO_DENY's file,
// join the built-in list, folded; a name too short to mean anything
// refuses the file.
func TestDemoDenyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "deny")
	if err := os.WriteFile(path, []byte("# a deployer's names\nZenith Pârts\n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(denyEnv, path)
	d := demoDenyList(t)
	if deniedIn("DEMO-ZENITHPARTS-1", d) == "" || deniedIn("Acme", d) == "" || deniedIn("Zenith", d) != "" {
		t.Errorf("the deny list from %s misses or overreaches", path)
	}
	t.Setenv(denyEnv, "")
	if deniedIn("zenith parts", demoDenyList(t)) != "" {
		t.Error("with NITROVIN_DEMO_DENY unset, a deployer's name is still denied")
	}
}
