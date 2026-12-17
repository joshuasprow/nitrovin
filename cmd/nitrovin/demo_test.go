package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/ui"
)

// demoDir is the demo set (pkg/ui/demo, #278), which `nitrovin serve
// --vocab` serves as the browser loads it.
var demoDir = abs("../../pkg/ui/demo")

// seedDir is the seed (#431): the Demo Yard and the partners' vocabularies
// and profiles, which load beside the demo set, on its spine.
var seedDir = filepath.Join(demoDir, "seed")

// vpicDemo is the demo set's second catalog, whose vehicles are vPIC's
// (#350), and the files of the demo set it loads beside in place of
// demo-catalog: the spine and extension set it names, and the part
// vocabulary on that spine.
var vpicDemo = []string{
	filepath.Join(demoDir, "vpic"),
	filepath.Join(demoDir, "demo-part-types.jsonl"),
	filepath.Join(demoDir, "demo-classics.jsonl"),
	filepath.Join(demoDir, "demo-part-codes.jsonl"),
}

// demoVINs are the demo set's VINs, its yard's, and the vPIC model, year
// and drive type each must decode to on the embedded data month: the
// stories of #278 rest on them (a four-wheel and a two-wheel drive F-150,
// a CR-V whose VIN gives no drive type, a Ram of make Ram), and the rest
// give the yard models it holds several of (#386).
var demoVINs = map[string]struct {
	model int
	year  string
	drive string
}{
	"1FTEW1EG7FFA12345": {1801, "2015", "4WD/4-Wheel Drive/4x4"},
	"1FTEW1CG3FFA12345": {1801, "2015", "4x2"},
	"1GCVKREC6EZ123456": {1850, "2014", "4WD/4-Wheel Drive/4x4"},
	"1C6RR7LT6FS512345": {13620, "2015", "4WD/4-Wheel Drive/4x4"},
	"19XFC2F52GE012345": {1863, "2016", ""},
	"2HKRW2H53KH612345": {1865, "2019", ""},
	"4T1B11HK7JU512345": {2469, "2018", "4x2"},
	"2T3W1RFV8KW012345": {2217, "2019", "4x2"},
	"2T3BFREV7HW512345": {2217, "2017", "4WD/4-Wheel Drive/4x4"},
	"4T1B11HK1JU623456": {2469, "2018", "4x2"},
	"4T1B11HK6JU734567": {2469, "2018", "4x2"},
	"4T1B11HK0JU845678": {2469, "2018", "4x2"},
	"4T1B11HK5JU956789": {2469, "2018", "4x2"},
	"2T3BFREV1HW623456": {2217, "2017", "4WD/4-Wheel Drive/4x4"},
	"2T3BFREV6HW734567": {2217, "2017", "4WD/4-Wheel Drive/4x4"},
	"2T3BFREV0HW845678": {2217, "2017", "4WD/4-Wheel Drive/4x4"},
	"1C6RR7LT0FS623456": {13620, "2015", "4WD/4-Wheel Drive/4x4"},
	"1C6RR7LT5FS734567": {13620, "2015", "4WD/4-Wheel Drive/4x4"},
	"2T3W1RFV2KW123456": {2217, "2019", "4x2"},
	"2T3W1RFV7KW234567": {2217, "2019", "4x2"},
}

// TestDemoCheck holds the demo set to the data month go.mod pins, as CI
// runs it, so a month that drops one of its vPIC ids or values fails here
// rather than shipping a broken demo: `nitrovin vocab check` finds no
// fault and no drift in it (it has no deliberate drift), it compiles, and
// each of its VINs still decodes to the vehicle its stories need. The
// vPIC demo catalog (pkg/ui/demo/vpic), beside the files it names, is
// held the same way.
func TestDemoCheck(t *testing.T) {
	fixtureData(t)
	for _, c := range []struct {
		name  string
		paths []string
	}{
		{"the demo set", []string{demoDir}},
		{"the vPIC demo catalog", vpicDemo},
		{"the seed beside the demo set", []string{demoDir, seedDir}},
	} {
		if r := cli(t, nil, "", append([]string{"vocab", "check"}, c.paths...)...); r.exit != 0 || r.stdout != "" || r.stderr != "" {
			t.Errorf("vocab check on %s: exit %d, stdout %q, stderr %q; want exit 0 and nothing", c.name, r.exit, r.stdout, r.stderr)
		}
	}
	// Each catalog compiles beside the files it names (stock never goes
	// into a compile).
	compile := []string{"vocab", "compile", "-o", filepath.Join(t.TempDir(), "demo.compiled")}
	for _, n := range []string{"demo-catalog", "demo-classics", "demo-part-codes", "demo-part-types", "demo-vehicles"} {
		compile = append(compile, filepath.Join(demoDir, n+".jsonl"))
	}
	if r := cli(t, nil, "", compile...); r.exit != 0 || r.stdout != "" {
		t.Errorf("vocab compile of the demo's catalog: exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
	}
	if r := cli(t, nil, "", append([]string{"vocab", "compile", "-o", filepath.Join(t.TempDir(), "demo-vpic.compiled")}, vpicDemo...)...); r.exit != 0 || r.stdout != "" || r.stderr != "" {
		t.Errorf("vocab compile of the vPIC demo catalog: exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
	}
	for vin, want := range demoVINs {
		r := cli(t, nil, "", "decode", "--shape", "nitrovin", vin)
		var dec struct {
			Attributes map[string]struct {
				Value       *string `json:"value"`
				AttributeID *int    `json:"attribute_id"`
			} `json:"attributes"`
		}
		if err := json.Unmarshal([]byte(r.stdout), &dec); err != nil {
			t.Fatalf("decode %s: %v (%s)", vin, err, r.stderr)
		}
		str := func(name string) string {
			if v := dec.Attributes[name].Value; v != nil {
				return *v
			}
			return ""
		}
		model := 0
		if id := dec.Attributes["Model"].AttributeID; id != nil {
			model = *id
		}
		if model != want.model || str("Model Year") != want.year || str("Drive Type") != want.drive || str("Error Code") != "0" {
			t.Errorf("%s decodes to model %d, %s, drive %q, error code %s; the demo needs model %d, %s, drive %q",
				vin, model, str("Model Year"), str("Drive Type"), str("Error Code"), want.model, want.year, want.drive)
		}
	}
}

// TestDemoYardVINs holds the Demo Yard's VINs (pkg/ui/demo/seed/demo-yard.csv,
// #431) to the data month go.mod pins: each whole VIN decodes to the
// year, make and model its row names, with no error when its check digit
// holds and with only the check digit's (error code 1) when the yard
// mistyped it; so a decode error in the showcase is one the yard built
// in, never one the month brought.
func TestDemoYardVINs(t *testing.T) {
	fixtureData(t)
	f, err := os.Open(filepath.Join(seedDir, "demo-yard.csv"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		col[h] = i
	}
	type want struct{ year, make, model string }
	wants := map[string]want{}
	var vins []string
	for _, row := range rows[1:] {
		vin := row[col["VIN"]]
		if len(vin) != 17 {
			continue
		}
		if _, ok := wants[vin]; !ok {
			vins = append(vins, vin)
		}
		wants[vin] = want{row[col["Year"]], strings.ToUpper(row[col["Make"]]), strings.ToUpper(row[col["Model"]])}
	}
	r := cli(t, nil, strings.Join(vins, "\n")+"\n", "decode", "-")
	if r.exit != 0 {
		t.Fatalf("decode: exit %d, %s", r.exit, r.stderr)
	}
	lines := strings.Split(strings.TrimSuffix(r.stdout, "\n"), "\n")
	if len(lines) != len(vins) {
		t.Fatalf("%d decodes of %d VINs", len(lines), len(vins))
	}
	mistyped := 0
	for i, line := range lines {
		var dec struct {
			ModelYear       int   `json:"model_year"`
			ErrorCodes      []int `json:"error_codes"`
			CheckDigitValid bool  `json:"check_digit_valid"`
			Attributes      struct {
				Make, Model string
			} `json:"attributes"`
		}
		if err := json.Unmarshal([]byte(line), &dec); err != nil {
			t.Fatal(err)
		}
		w := wants[vins[i]]
		code := 0
		if !dec.CheckDigitValid {
			mistyped, code = mistyped+1, 1
		}
		if got := (want{strconv.Itoa(dec.ModelYear), strings.ToUpper(dec.Attributes.Make), strings.ToUpper(dec.Attributes.Model)}); got != w || len(dec.ErrorCodes) != 1 || dec.ErrorCodes[0] != code {
			t.Errorf("%s decodes to %+v, error codes %v; its row names %+v, and error code %d", vins[i], got, dec.ErrorCodes, w, code)
		}
	}
	if mistyped == 0 || mistyped == len(vins) {
		t.Errorf("%d of %d VINs mistyped; the Demo Yard builds some in", mistyped, len(vins))
	}
}

// TestDemoHints: a server with the worker's module tells a visitor to load
// the demo set only where it can load: on a server with no catalog and no
// file of a demo name but the demo's own (#448), a link naming a demo file
// says how; beside a server's catalog, or a file named like a demo file
// with other bytes, which make the panel refuse the demo, it does not.
func TestDemoHints(t *testing.T) {
	fixtureData(t)
	module := ui.Worker{Module: []byte("\x00asm"), Exec: []byte("// wasm_exec.js")}
	const (
		load   = "open Vocabularies and Load demo"
		byName = "/ui/vocabularies/demo-vehicles"
	)
	spine, err := os.ReadFile(filepath.Join(demoDir, "demo-part-types.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "demo-part-types.jsonl")
	if err := os.WriteFile(other, bytes.Replace(spine, []byte(`"version":"`), []byte(`"version":"other-`), 1), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		paths []string
		hints bool
	}{
		{"nothing loaded", nil, true},
		{"a catalog on the server", []string{fitmentFixture}, false},
		{"the demo's own file on the server", []string{filepath.Join(demoDir, "demo-part-types.jsonl")}, true},
		{"a file of a demo name on the server", []string{other}, false},
	} {
		w := httptest.NewRecorder()
		vocabServer(t, &module, c.paths...).ServeHTTP(w, httptest.NewRequest("GET", byName, nil))
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s, %s: HTTP %d; want %d\n%s", c.name, byName, w.Code, http.StatusNotFound, w.Body)
		}
		if said := strings.Contains(text(w.Body.String()), load); said != c.hints {
			t.Errorf("%s: a link naming a file says how to load the demo: %v; want %v", c.name, said, c.hints)
		}
	}
}
