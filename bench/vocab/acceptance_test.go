package vocab

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// The shelf BenchmarkAcceptance scores: acceptanceRows parts, all but
// acceptanceBare of them pulled from one of acceptanceVINs donor
// vehicles, in no order, so a page of rows shares few VINs with the page
// before it.
const (
	acceptanceRows = 20000
	acceptanceVINs = 2000
	acceptanceBare = 400
)

// demoDir and seedDir are the demo set and the seed (pkg/ui), which the
// shelf is filed against and scored through.
const (
	demoDir = "../../pkg/ui/demo"
	seedDir = "../../pkg/ui/demo/seed"
)

// BenchmarkAcceptance times one acceptance of a generated shelf
// (acceptanceRows parts over acceptanceVINs donor VINs) against two of the
// seed's profiles, its header saying acceptance_vehicle catalog and then
// vin (#466). Every row with a VIN is judged by it under either, so both
// decode the same VINs: a request decodes each distinct VIN once and
// reaches its vehicle once per profile vocabulary (#472), and a
// regression to decoding per row or per page shows here several times
// over. Each reports rows and vins beside p50-ns and p99-ns.
func BenchmarkAcceptance(b *testing.B) {
	tr := acceptanceTranslator(b)
	for _, how := range []string{"catalog", "vin"} {
		b.Run(how, func(b *testing.B) {
			req := contract.AcceptanceRequest{Stock: []string{"bench-shelf-" + how}, Profiles: []string{"demo-aces-shaped", "demo-ymm-marketplace"},
				Vocabularies: map[string]string{"part_code": "demo-yard-codes", "interchange": "demo-interchange-parts", "vehicle": "demo-yard-vehicles"},
				Limit:        contract.Value(int32(0)), Now: now}
			measure(b, func() error {
				a, err := tr.Acceptance(context.Background(), req)
				if err == nil && a.Total != acceptanceRows {
					err = fmt.Errorf("%d rows scored; want %d", a.Total, acceptanceRows)
				}
				return err
			})
			b.ReportMetric(acceptanceRows, "rows")
			b.ReportMetric(acceptanceVINs, "vins")
		})
	}
}

var acceptanceSet = struct {
	once sync.Once
	tr   *nitrovin.Translator
	err  error
}{}

// acceptanceTranslator loads the demo set, the seed and the generated
// shelf, written once to the run's temporary directory under both
// headers.
func acceptanceTranslator(b *testing.B) *nitrovin.Translator {
	acceptanceSet.once.Do(func() {
		acceptanceSet.tr, acceptanceSet.err = func() (*nitrovin.Translator, error) {
			dir, err := benchTemp()
			if err != nil {
				return nil, err
			}
			dir = filepath.Join(dir, "acceptance")
			if err := writeShelf(dir); err != nil {
				return nil, err
			}
			d, err := nitrovin.Embedded()
			if err != nil {
				return nil, err
			}
			files, err := vocab.Open(demoDir, seedDir, dir)
			if err != nil {
				return nil, err
			}
			return nitrovin.NewTranslator(d, files...)
		}()
	})
	if acceptanceSet.err != nil {
		b.Fatal(acceptanceSet.err)
	}
	return acceptanceSet.tr
}

// writeShelf writes the shelf to dir as bench-shelf-catalog and
// bench-shelf-vin, the same rows under each. Each part is filed under a
// vehicle of the demo catalog in a year, by a part type of its spine, and
// carries a stock number, mostly a part code and an interchange of the
// seed's, a price and a grade. The donor VINs are the Demo Yard's
// (pkg/ui/demo/seed/demo-yard.csv), each with serials of its own, so
// every one decodes as the yard's vehicle does.
func writeShelf(dir string) error {
	files, err := vocab.Open(demoDir, seedDir)
	if err != nil {
		return err
	}
	byName := map[string]*vocab.File{}
	for _, f := range files {
		byName[f.Name] = f
	}
	entries := func(name, field string) []string {
		f := byName[name]
		out := make([]string, len(f.Entries))
		for i := range f.Entries {
			out[i] = f.FieldsOf(&f.Entries[i])[field]
		}
		return out
	}
	var vehicles []string
	for i, f := 0, byName["demo-vehicles"]; i < len(f.Entries); i++ {
		v, _ := json.Marshal(f.FieldsOf(&f.Entries[i]))
		vehicles = append(vehicles, string(v))
	}
	var parts []string
	for _, e := range byName["demo-part-types"].SpineEntries {
		parts = append(parts, e.ID)
	}
	codes, interchanges := entries("demo-yard-codes", "code"), entries("demo-interchange-parts", "interchange")
	vins, err := donorVINs()
	if err != nil {
		return err
	}

	r := rand.New(rand.NewPCG(466, 1))
	donors := make([]string, acceptanceRows)
	for i := range acceptanceRows - acceptanceBare {
		donors[i] = vins[i%len(vins)]
	}
	r.Shuffle(len(donors), func(i, j int) { donors[i], donors[j] = donors[j], donors[i] })
	var rows strings.Builder
	for i, vin := range donors {
		fields := map[string]any{"stock_number": fmt.Sprintf("B%06d", i), "price": json.Number(fmt.Sprintf("%d.%02d", 5+r.IntN(900), r.IntN(100)))}
		if vin != "" {
			fields["vin"] = vin
		}
		if r.IntN(10) > 0 {
			fields["part_code"] = codes[r.IntN(len(codes))]
		}
		if r.IntN(3) > 0 {
			fields["interchange"] = interchanges[r.IntN(len(interchanges))]
		}
		if r.IntN(2) == 0 {
			fields["grade"] = string("ABC"[r.IntN(3)])
		}
		f, err := json.Marshal(fields)
		if err != nil {
			return err
		}
		fmt.Fprintf(&rows, `{"id":"B-%06d","location":"bench","part":{"spine":"demo-part-types","id":%q},"vehicle":%s,"year":%d,"fields":%s}`+"\n",
			i, parts[r.IntN(len(parts))], vehicles[r.IntN(len(vehicles))], 2010+r.IntN(12), f)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, how := range []string{"catalog", "vin"} {
		header := fmt.Sprintf(`{"format":1,"kind":"stock","name":"bench-shelf-%s","version":"1","source":"shelf","as_of":"2026-11-01","catalog":"demo-catalog","acceptance_vehicle":%q}`, how, how)
		if err := os.WriteFile(filepath.Join(dir, "bench-shelf-"+how+".jsonl"), []byte(header+"\n"+rows.String()), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// donorVINs are acceptanceVINs distinct VINs: each of the Demo Yard's
// VINs' first eleven characters but the check digit, with serials of
// their own, the check digit set (#474: stems that kept it collapsed
// to fewer than half as many VINs).
func donorVINs() ([]string, error) {
	f, err := os.Open(filepath.Join(seedDir, "demo-yard.csv"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	lines, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, err
	}
	col := slices.Index(lines[0], "VIN")
	var stems []string // positions 1-8 and 10-11
	for _, l := range lines[1:] {
		if v := l[col]; len(v) == 17 && !slices.Contains(stems, v[:8]+v[9:11]) {
			stems = append(stems, v[:8]+v[9:11])
		}
	}
	if len(stems) == 0 {
		return nil, fmt.Errorf("demo-yard.csv has no VIN")
	}
	var vins []string
	for serial := 0; len(vins) < acceptanceVINs; serial++ {
		for _, s := range stems {
			if len(vins) == acceptanceVINs {
				break
			}
			vin := []byte(fmt.Sprintf("%s0%s%06d", s[:8], s[8:], 200000+serial))
			c, err := checkDigit(string(vin))
			if err != nil {
				return nil, err
			}
			vin[8] = c
			vins = append(vins, string(vin))
		}
	}
	if n := len(slices.Compact(slices.Sorted(slices.Values(vins)))); n != acceptanceVINs {
		return nil, fmt.Errorf("%d distinct donor VINs; want %d", n, acceptanceVINs)
	}
	return vins, nil
}

// checkDigit is a VIN's check digit, position 9 (49 CFR 565.15).
func checkDigit(vin string) (byte, error) {
	const weights = "8765432X098765432" // X is 10
	sum := 0
	for i := range 17 {
		c := vin[i]
		var v int
		switch {
		case c >= '0' && c <= '9':
			v = int(c - '0')
		case c >= 'A' && c <= 'H':
			v = int(c-'A') + 1
		case c >= 'J' && c <= 'N':
			v = int(c-'J') + 1
		case c == 'P':
			v = 7
		case c == 'R':
			v = 9
		case c >= 'S' && c <= 'Z':
			v = int(c-'S') + 2
		default:
			return 0, fmt.Errorf("%s: no VIN character at %d", vin, i+1)
		}
		w := int(weights[i] - '0')
		if weights[i] == 'X' {
			w = 10
		}
		sum += v * w
	}
	if sum%11 == 10 {
		return 'X', nil
	}
	return byte('0' + sum%11), nil
}
