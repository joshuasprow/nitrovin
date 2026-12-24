package nitrovin

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zeebo/blake3"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/stock"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// reloading loads testdata/vocab and the synthetic catalog beside copies,
// in a directory of the test's own, of testdata/vocab/stock's shelf-stock
// and yard-stock: the stock files a test writes again.
func reloading(t *testing.T) (*Translator, string) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"shelf-stock", "yard-stock"} {
		b, err := os.ReadFile("../../testdata/vocab/stock/" + name + ".jsonl")
		if err != nil {
			t.Fatal(err)
		}
		put(t, dir, name, string(b))
	}
	files, err := vocab.Open("../../testdata/vocab", "../../testdata/vocab/fitment", dir)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := NewTranslator(embeddedDecoder(t), files...)
	if err != nil {
		t.Fatal(err)
	}
	return tr, dir
}

// put replaces dir's stock file name with lines, one a line, by a rename:
// the file is whole whenever it is read.
func put(t *testing.T, dir, name string, lines ...string) []byte {
	t.Helper()
	b := []byte(strings.Join(lines, "\n"))
	if !strings.HasSuffix(string(b), "\n") {
		b = append(b, '\n')
	}
	path := filepath.Join(dir, name+".jsonl")
	if err := os.WriteFile(path+".tmp", b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		t.Fatal(err)
	}
	return b
}

// entry is Info's entry of the file named name.
func entry(t *testing.T, info contract.Info, name string) contract.VocabularyFile {
	t.Helper()
	for _, v := range info.Vocabularies {
		if v.Name == name {
			return v
		}
	}
	t.Fatalf("Info lists no file named %s", name)
	return contract.VocabularyFile{}
}

// rotors asks for a 2010 Ram's front rotors with their stock: one
// candidate, BR-2001, with a shelf and a yard list.
const rotors = `{"from":{"vocabulary":"catalog-models","entry":{"make":"Dodge","model":"Ram 1500"}},"model_year":2010,"part":{"vocabulary":"part-codes","entry":{"code":"ROT"}},"stock":["shelf","yard"]}`

// served is what a caller sees of tr's stock: the rotors' shelf and yard
// lists with their sources' times, and the yard's best-stocked vehicles.
func served(t *testing.T, tr *Translator) string {
	t.Helper()
	f, err := fit(t, tr, rotors)
	if err != nil {
		t.Fatal(err)
	}
	s, err := tr.Stocked(context.Background(), contract.StockedRequest{})
	if err != nil {
		t.Fatal(err)
	}
	c := f.Candidates[0]
	return fmt.Sprintf("shelf %s as of %s; yard %s as of %s; stocked %s as of %s",
		stockText(c.Shelf), c.Shelf.Sources[0].AsOf, stockText(c.Yard), c.Yard.Sources[0].AsOf, stockedText(s), s.Sources[0].AsOf)
}

// TestReloadStock: a stock file written again is served after ReloadStock
// reads it: its rows answer fit and stocked, in its header's field order
// and with its time, and Info lists its version, rows, time and hash with
// the reload's outcome. The files beside it that did not change are
// unchanged, and say so. A name reloads that file alone, and a name that
// is no stock file's reads nothing.
func TestReloadStock(t *testing.T) {
	tr, dir := reloading(t)
	const loaded = "shelf 2: S-2/fitment S-3/fitment/retired as of 2026-11-01T08:00:00Z; " +
		"yard 3: Y-1/vin Y-2/vin Y-3/catalog-vehicle as of 2026-11-01T06:30:00Z; " +
		"stocked 1D7RV1GT5AS123456 2010 Dodge Ram x2 yard-stock as of 2026-11-01T06:30:00Z"
	if got := served(t, tr); got != loaded {
		t.Fatalf("as loaded\n%s\nwant\n%s", got, loaded)
	}
	if e := entry(t, tr.Info(), "yard-stock"); e.Reload != nil || e.Version != "2026.11.01" || *e.Rows != 4 {
		t.Fatalf("yard-stock in Info as loaded: %+v, reload %+v; want no reload", e, e.Reload)
	}

	start := time.Now().UTC().Truncate(time.Second)
	next := put(t, dir, "yard-stock",
		`{"format":1,"kind":"stock","name":"yard-stock","version":"2026.12.01","source":"yard","as_of":"2026-12-01T06:30:00Z","fields":["stock_number"]}`,
		`{"id":"Y-3","location":"south","vehicle":{"make":"Chevrolet","model":"Silverado 1500"},"year":2010,"fields":{"color":"blue","stock_number":"Y102"}}`,
		`{"id":"Y-9","location":"north","decoded":{"make":476,"model":1938,"year":2010},"vin":"1D7RV1GT5AS000009","fields":{"stock_number":"Y109"}}`)
	got := tr.ReloadStock()
	if len(got) != 2 || got[0].Name != "shelf-stock" || got[0].Outcome != contract.ReloadUnchanged || got[0].Version != "2026.11.01" || got[0].Rows != 5 {
		t.Fatalf("ReloadStock: %+v; want shelf-stock unchanged, then yard-stock", got)
	}
	path, err := filepath.Abs(filepath.Join(dir, "yard-stock.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	y := got[1]
	if y.Name != "yard-stock" || y.Path != path || y.Outcome != contract.ReloadSwapped || y.Reason != "" ||
		y.Version != "2026.12.01" || y.AsOf != "2026-12-01T06:30:00Z" || y.Rows != 2 || y.Drift != nil ||
		y.At.Before(start) || y.At.After(time.Now()) || y.At.Location() != time.UTC || y.At.Nanosecond() != 0 || y.Took <= 0 {
		t.Errorf("yard-stock's reload %+v; want it swapped at %s or after, in UTC to the second", y, start)
	}
	const swapped = "shelf 2: S-2/fitment S-3/fitment/retired as of 2026-11-01T08:00:00Z; " +
		"yard 2: Y-3/catalog-vehicle Y-9/vin as of 2026-12-01T06:30:00Z; " +
		"stocked 1D7RV1GT5AS000009 2010 Dodge Ram x1 yard-stock as of 2026-12-01T06:30:00Z"
	if got := served(t, tr); got != swapped {
		t.Errorf("after the reload\n%s\nwant\n%s", got, swapped)
	}
	f, err := fit(t, tr, rotors)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(f.Candidates[0].Yard.Rows[0].Fields), `{"stock_number":"Y102","color":"blue"}`; got != want {
		t.Errorf("Y-3's fields %s; want %s, in the new header's order", got, want)
	}

	sum := blake3.Sum256(next)
	for name, info := range map[string]contract.Info{"Info": tr.Info(), "LoadInfo": tr.LoadInfo()} {
		conforms(t, "Info", info)
		e := entry(t, info, "yard-stock")
		if e.Version != "2026.12.01" || *e.Rows != 2 || e.AsOf != "2026-12-01T06:30:00Z" || e.Blake3 != hex.EncodeToString(sum[:]) ||
			!slices.Equal(e.Fields, []string{"stock_number"}) || e.Path != path || e.Source != "yard" {
			t.Errorf("%s's yard-stock %+v, counts %+v; want the file read", name, e, *e.StockCounts)
		}
		if e.Reload == nil || *e.Reload != y.StockReload {
			t.Errorf("%s's yard-stock reload %+v; want %+v", name, e.Reload, y.StockReload)
		}
		if e := entry(t, info, "shelf-stock"); e.Reload == nil || e.Reload.Outcome != contract.ReloadUnchanged || e.Reload.Reason != "" || e.Version != "2026.11.01" || *e.Rows != 5 {
			t.Errorf("%s's shelf-stock %+v, reload %+v; want it unchanged", name, e, e.Reload)
		}
		if e := entry(t, info, "catalog-models"); e.StockCounts != nil {
			t.Errorf("%s's catalog-models has stock counts %+v", name, *e.StockCounts)
		}
	}

	if got := tr.ReloadStock("yard-stock"); len(got) != 1 || got[0].Name != "yard-stock" || got[0].Outcome != contract.ReloadUnchanged || got[0].Version != "2026.12.01" {
		t.Errorf("ReloadStock of yard-stock, read twice: %+v; want it alone, unchanged", got)
	}
	before := tr.Info()
	if got := tr.ReloadStock("catalog-models", "no-such-file"); got != nil {
		t.Errorf("ReloadStock of a vocabulary and of no file: %+v; want nothing read", got)
	}
	if after := tr.Info(); !reflect.DeepEqual(before, after) {
		t.Errorf("Info changed with nothing read\n%+v\n%+v", before, after)
	}
	if got := served(t, tr); got != swapped {
		t.Errorf("after reading nothing\n%s\nwant\n%s", got, swapped)
	}
}

// TestReloadStockRefused: a file that does not read or link, cannot be
// read, or is no longer the source that loaded, is refused with the
// reason, in ReloadStock's answer and in Info; the file before it stays
// served, its answers and its Info entry as they were. The file put back
// is unchanged, which clears the refusal, and a good file after a refusal
// is swapped in.
func TestReloadStockRefused(t *testing.T) {
	tr, dir := reloading(t)
	path, err := filepath.Abs(filepath.Join(dir, "yard-stock.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	answers := served(t, tr)
	loaded := entry(t, tr.Info(), "yard-stock")
	const header = `{"format":1,"kind":"stock","name":"yard-stock","version":"2026.12.01","source":"yard","as_of":"2026-12-01T06:30:00Z"}`
	for _, c := range []struct {
		name   string
		lines  []string // nil: the file is removed
		reason string   // what the refusal says, after the path
	}{
		{"a line that is not JSON", []string{header, `{"id":"Y-1","location":`}, `:2: `},
		{"a row cut short", []string{header, `{"id":"Y-1","location":"north","decoded":{"make":476,"model":1938,"year":2010}}`, `{"id":"Y-2","loc`}, `:3: `},
		{"a vehicle its vocabulary lacks", []string{header, `{"id":"Y-1","location":"north","vehicle":{"make":"Dodge","model":"Dakota"},"year":2010}`},
			`:2: /vehicle: vocabulary "catalog-models" has no entry`},
		{"a row that names no vehicle", []string{header, `{"id":"Y-1","location":"north","fields":{"row":"B"}}`}, `:2: names no vehicle: decoded, vin, or vehicle and year`},
		{"two faults", []string{header, `{"id":"Y-1","location":"north"}`, `{"id":"Y-2","location":"north"}`}, `:2: names no vehicle: decoded, vin, or vehicle and year (and 1 more)`},
		{"an id twice", []string{header, `{"id":"Y-1","location":"north","vin":"1D7RV1GT5AS123456"}`, `{"id":"Y-1","location":"south","vin":"1D7RV1GT5AS123456"}`}, `:3: /id: duplicate id "Y-1"`},
		{"another name", []string{strings.Replace(header, `"name":"yard-stock"`, `"name":"yard-other"`, 1)}, `:1: /name: the file names "yard-other" now, and was loaded as "yard-stock"`},
		{"the other kind", []string{`{"format":1,"kind":"stock","name":"yard-stock","version":"2026.12.01","source":"shelf","as_of":"2026-12-01","catalog":"parts-catalog"}`},
			`:1: /source: the file holds a shelf now, and was loaded holding a yard`},
		{"a connector", []string{`{"format":1,"kind":"stock","name":"yard-stock","version":"2026.12.01","source":"yard","connector":{"postgres":{"relation":"stock.yard","dsn_env":"DSN"}}}`},
			`:1: /connector: the file is a connector's now`},
		{"a spine", []string{`{"format":1,"kind":"spine","name":"yard-stock","version":"1"}`, `{"id":"engine","name":"Engine"}`}, `:1: /kind: the file is a spine now, not a stock source`},
		{"no header", []string{""}, `:1: no header: the file is empty`},
		{"no file", nil, `: no such file or directory`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.lines == nil {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else {
				put(t, dir, "yard-stock", c.lines...)
			}
			got := tr.ReloadStock("yard-stock")
			if len(got) != 1 || got[0].Outcome != contract.ReloadRefused || !strings.HasPrefix(got[0].Reason, path+c.reason) ||
				got[0].Version != "2026.11.01" || got[0].AsOf != "2026-11-01T06:30:00Z" || got[0].Rows != 4 || got[0].Drift != nil {
				t.Fatalf("ReloadStock: %+v; want it refused, %s%s…, the loaded file kept", got, path, c.reason)
			}
			if now := served(t, tr); now != answers {
				t.Errorf("served after the refusal\n%s\nwant, as loaded\n%s", now, answers)
			}
			info := tr.Info()
			conforms(t, "Info", info)
			e := entry(t, info, "yard-stock")
			if e.Reload == nil || *e.Reload != got[0].StockReload {
				t.Errorf("Info's reload %+v; want %+v", e.Reload, got[0].StockReload)
			}
			counts := *e.StockCounts
			counts.Reload = nil
			e.StockCounts = &counts
			if !reflect.DeepEqual(e, loaded) {
				t.Errorf("Info's entry but for its reload\n%+v %+v\nwant, as loaded\n%+v %+v", e, counts, loaded, *loaded.StockCounts)
			}
		})
	}

	if err := os.WriteFile(path, good, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := tr.ReloadStock("yard-stock"); len(got) != 1 || got[0].Outcome != contract.ReloadUnchanged || got[0].Reason != "" {
		t.Errorf("the loaded file put back: %+v; want it unchanged, with no reason", got)
	}
	if e := entry(t, tr.Info(), "yard-stock"); e.Reload == nil || e.Reload.Outcome != contract.ReloadUnchanged || e.Reload.Reason != "" {
		t.Errorf("Info's reload with the loaded file put back: %+v", e.Reload)
	}
	put(t, dir, "yard-stock", header, `{"id":"Y-1","location":"north","fields":{}}`)
	tr.ReloadStock()
	put(t, dir, "yard-stock", header, `{"id":"Y-8","location":"north","decoded":{"make":476,"model":1938,"year":2010}}`)
	if got := tr.ReloadStock("yard-stock"); len(got) != 1 || got[0].Outcome != contract.ReloadSwapped || got[0].Rows != 1 {
		t.Errorf("a good file after a refusal: %+v; want it swapped in", got)
	}
	if f, err := fit(t, tr, rotors); err != nil || stockText(f.Candidates[0].Yard) != "1: Y-8/vin" {
		t.Errorf("the rotors' yard %s, %v; want 1: Y-8/vin", stockText(f.Candidates[0].Yard), err)
	}
}

// TestReloadStockShelf: a shelf reloads as a yard does. Its numbers link
// against the loaded catalog, an orphan row is drift, which is returned
// and counted and never refuses, and its release is the new header's. A
// shelf naming a catalog that is not loaded is refused.
func TestReloadStockShelf(t *testing.T) {
	tr, dir := reloading(t)
	put(t, dir, "shelf-stock",
		`{"format":1,"kind":"stock","name":"shelf-stock","version":"2026.12.01","source":"shelf","as_of":"2026-12-01T08:00:00Z","catalog":"parts-catalog","release":"7.02"}`,
		`{"id":"S-9","location":"north","type":"brake-rotor-front","number":"BR-2001","fields":{"price":40}}`,
		`{"id":"S-10","location":"north","type":"mirror","number":"MR-0000"}`,
		`{"id":"S-11","location":"south","part":{"vocabulary":"part-codes","entry":{"code":"ROT"}},"vehicle":{"make":"Dodge","model":"Ram 1500"},"year":2010}`)
	got := tr.ReloadStock("shelf-stock")
	if len(got) != 1 || got[0].Outcome != contract.ReloadSwapped || got[0].Rows != 3 {
		t.Fatalf("ReloadStock: %+v; want shelf-stock swapped in", got)
	}
	if d := got[0].Drift; len(d) != 1 || d[0].Drift != vocab.DriftOrphan || d[0].Line != 3 || d[0].File != got[0].Path {
		t.Errorf("its drift %+v; want the orphan on line 3", d)
	}
	f, err := fit(t, tr, rotors)
	if err != nil {
		t.Fatal(err)
	}
	c := f.Candidates[0]
	if got, want := stockText(c.Shelf)+"; "+stockText(f.ShelfByVehicle), "1: S-9/fitment; 1: S-11/vehicle"; got != want {
		t.Errorf("the rotors' shelf and shelf_by_vehicle %s; want %s", got, want)
	}
	if s := c.Shelf.Sources[0]; s.Release != "7.02" || s.CatalogMismatch || s.AsOf != "2026-12-01T08:00:00Z" {
		t.Errorf("the shelf's block %+v; want release 7.02, the catalog's own", s)
	}
	info := tr.Info()
	conforms(t, "Info", info)
	e := entry(t, info, "shelf-stock")
	if e.Release != "7.02" || *e.Rows != 3 || len(e.Drift) != 1 || e.Drift[0].Kind != string(vocab.DriftOrphan) || e.Drift[0].Count != 1 || e.Drift[0].Examples[0].Line != 3 {
		t.Errorf("Info's shelf-stock %+v, drift %+v", e, e.Drift)
	}
	if len(tr.Drift()) != 0 {
		t.Errorf("Drift %+v; want the files' drift as they loaded, none", tr.Drift())
	}

	put(t, dir, "shelf-stock", `{"format":1,"kind":"stock","name":"shelf-stock","version":"2026.12.02","source":"shelf","as_of":"2026-12-02","catalog":"other-catalog"}`)
	if got := tr.ReloadStock("shelf-stock"); len(got) != 1 || got[0].Outcome != contract.ReloadRefused || !strings.Contains(got[0].Reason, `/catalog: catalog "other-catalog" is not loaded`) {
		t.Errorf("a shelf of a catalog not loaded: %+v; want it refused", got)
	}
}

// generation writes dir's shelf-stock and yard-stock as generation g: every
// row's id begins with g, each file's time is g's, and "b" holds more rows
// than "a".
func generation(t *testing.T, dir, g string) {
	t.Helper()
	shelf := []string{
		`{"format":1,"kind":"stock","name":"shelf-stock","version":"` + g + `","source":"shelf","as_of":"` + generationTime[g] + `","catalog":"parts-catalog"}`,
		`{"id":"` + g + `-S1","location":"north","type":"brake-rotor-front","number":"BR-2001"}`,
		`{"id":"` + g + `-S2","location":"south","type":"brake-rotor-front","number":"BR-2001"}`,
	}
	yard := []string{
		`{"format":1,"kind":"stock","name":"yard-stock","version":"` + g + `","source":"yard","as_of":"` + generationTime[g] + `"}`,
		`{"id":"` + g + `-Y1","location":"north","decoded":{"make":476,"model":1938,"year":2010},"vin":"VIN` + g + `"}`,
		`{"id":"` + g + `-Y2","location":"south","decoded":{"make":476,"model":1938,"year":2010}}`,
	}
	if g == "b" {
		shelf = append(shelf, `{"id":"b-S3","location":"north","type":"brake-rotor-front","number":"BR-2001"}`)
		yard = append(yard, `{"id":"b-Y3","location":"north","decoded":{"make":476,"model":1938,"year":2010}}`)
	}
	put(t, dir, "shelf-stock", shelf...)
	put(t, dir, "yard-stock", yard...)
}

var generationTime = map[string]string{"a": "2026-11-01", "b": "2026-12-01"}

// generations are the generations a batch's answers and a stocked answer
// came from: of every stock list, its rows' ids, its total and its
// sources' times, and of the stocked vehicles their VINs and counts.
// Answers of one generation give one.
func generations(fits []contract.Fit, stocked *contract.Stocked) []string {
	var seen []string
	see := func(g string) {
		if !slices.Contains(seen, g) {
			seen = append(seen, g)
		}
	}
	// A list with rows holds two as generation a and three as b.
	total := func(n int) {
		switch n {
		case 0:
		case 2:
			see("a")
		case 3:
			see("b")
		default:
			see(fmt.Sprintf("a total of %d", n))
		}
	}
	list := func(l *contract.StockList) {
		if l == nil {
			return
		}
		for _, r := range l.Rows {
			see(r.ID[:1])
		}
		for _, s := range l.Sources {
			for g, at := range generationTime {
				if s.AsOf == at {
					see(g)
				}
			}
			if s.AsOf == "" {
				see("no time")
			}
		}
		total(l.Total)
	}
	for _, f := range fits {
		for _, c := range f.Candidates {
			list(c.Shelf)
			list(c.Yard)
		}
		list(f.Shelf)
		list(f.Yard)
		list(f.ShelfByVehicle)
	}
	if stocked != nil {
		for _, v := range stocked.Vehicles {
			see(strings.TrimPrefix(v.VIN, "VIN"))
			total(v.Yard)
		}
		for _, s := range stocked.Sources {
			for g, at := range generationTime {
				if s.AsOf == at {
					see(g)
				}
			}
		}
	}
	slices.Sort(seen)
	return seen
}

// batch is three requests whose stock lists cost six lookups: the rotors'
// candidates' shelf and yard, and BR-2001's own shelf and yard on two
// pages, each page a lookup of its own.
func batch(t *testing.T) []contract.FitRequest {
	t.Helper()
	var reqs []contract.FitRequest
	for _, s := range []string{
		rotors,
		`{"from":{"fitment":{"type":"brake-rotor-front","number":"BR-2001"}},"stock":["shelf","yard"],"limit":1}`,
		`{"from":{"fitment":{"type":"brake-rotor-front","number":"BR-2001"}},"stock":["shelf","yard"],"limit":2}`,
	} {
		req, err := contract.ParseFitRequest([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		req.Now = fitNow
		reqs = append(reqs, req)
	}
	return reqs
}

// swapping is a shelf source with no rows whose first lookup runs swap
// before it answers: a reload that lands in the middle of a request.
type swapping struct {
	once *sync.Once
	swap func()
}

func (s swapping) Info() stock.Info {
	return stock.Info{Name: "swapping", Holds: stock.Shelf, Kind: stock.KindLive}
}
func (s swapping) ShelfByFitment(_ context.Context, lists [][]vocab.FitmentKey, _ stock.Page) ([]stock.Result, stock.Meta, error) {
	s.once.Do(s.swap)
	return make([]stock.Result, len(lists)), stock.Meta{}, nil
}
func (s swapping) ShelfByVehicle(_ context.Context, lists []stock.ShelfVehicle, _ stock.Page) ([]stock.Result, stock.Meta, error) {
	return make([]stock.Result, len(lists)), stock.Meta{}, nil
}
func (s swapping) Yard(_ context.Context, lists []stock.YardQuery, _ stock.Page) ([]stock.Result, stock.Meta, error) {
	return make([]stock.Result, len(lists)), stock.Meta{}, nil
}

// TestReloadStockMidRequest: a reload that swaps both stock files while a
// batch is being answered changes nothing in that batch: every list of
// every answer, those looked up after the swap included, is of the files
// the batch began with, and the next request is of the new ones. So is a
// single fit.
func TestReloadStockMidRequest(t *testing.T) {
	for _, form := range []string{"batch", "fit"} {
		t.Run(form, func(t *testing.T) {
			tr, dir := reloading(t)
			generation(t, dir, "a")
			tr.ReloadStock()
			var swaps int
			addStock(tr, swapping{new(sync.Once), func() {
				generation(t, dir, "b")
				for _, r := range tr.ReloadStock() {
					if r.Outcome == contract.ReloadSwapped {
						swaps++
					}
				}
			}})
			reqs := batch(t)
			if form == "fit" {
				reqs = reqs[:1]
			}
			ask := func() []contract.Fit {
				t.Helper()
				if form == "fit" {
					f, err := tr.Fit(context.Background(), reqs[0])
					if err != nil {
						t.Fatal(err)
					}
					return []contract.Fit{f}
				}
				fits, err := tr.FitBatch(context.Background(), reqs)
				if err != nil {
					t.Fatal(err)
				}
				return fits
			}
			during := ask()
			if swaps != 2 {
				t.Fatalf("%d files swapped while the request was answered; want both", swaps)
			}
			if got := generations(during, nil); !slices.Equal(got, []string{"a", "no time"}) {
				b, _ := json.Marshal(during)
				t.Errorf("a request the reload landed in answered from generations %q; want a alone\n%s", got, b)
			}
			if got := generations(ask(), nil); !slices.Equal(got, []string{"b", "no time"}) {
				t.Errorf("the request after it answered from generations %q; want b alone", got)
			}
		})
	}
}

// TestReloadStockConcurrent: while both stock files are swapped back and
// forth, every batch and every stocked answer in flight is of one
// generation: no list holds rows, a total or a time of the other. Under
// -race it is also the check that a reload shares nothing a request
// writes.
func TestReloadStockConcurrent(t *testing.T) {
	tr, dir := reloading(t)
	generation(t, dir, "a")
	tr.ReloadStock()
	reqs := batch(t)
	ctx := context.Background()
	var answered atomic.Int64
	var seen sync.Map
	stop := make(chan struct{})
	var readers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				fits, err := tr.FitBatch(ctx, reqs)
				if err != nil {
					t.Error(err)
					return
				}
				if got := generations(fits, nil); len(got) != 1 {
					b, _ := json.Marshal(fits)
					t.Errorf("a batch answered from generations %q\n%s", got, b)
					return
				} else {
					seen.Store(got[0], true)
				}
				s, err := tr.Stocked(ctx, contract.StockedRequest{})
				if err != nil {
					t.Error(err)
					return
				}
				if got := generations(nil, &s); len(got) != 1 {
					t.Errorf("stocked answered from generations %q: %+v", got, s)
					return
				}
				info := tr.Info()
				if a, b := entry(t, info, "shelf-stock"), entry(t, info, "yard-stock"); a.Version != b.Version || a.AsOf != b.AsOf {
					t.Errorf("Info lists shelf-stock %s and yard-stock %s; want one generation", a.Version, b.Version)
					return
				}
				answered.Add(1)
			}
		})
	}
	for i := range 60 {
		g := "ab"[(i+1)%2 : (i+1)%2+1]
		generation(t, dir, g)
		for _, r := range tr.ReloadStock() {
			if r.Outcome != contract.ReloadSwapped || r.Version != g {
				t.Errorf("reload %d: %+v; want generation %s swapped in", i, r, g)
			}
		}
		// Let the readers answer from this generation before the next.
		for n := answered.Load(); answered.Load() < n+2 && !t.Failed(); {
			time.Sleep(time.Millisecond)
		}
	}
	close(stop)
	readers.Wait()
	for _, g := range []string{"a", "b"} {
		if _, ok := seen.Load(g); !ok {
			t.Errorf("no batch answered from generation %s", g)
		}
	}
}

// TestReloadStockLabel: Info reports a stock file's label as its header
// writes it, and no label for a file whose header has none; a reload
// serves the label of the file read, a new one, a changed one and none,
// and a file whose label has a fault is refused, the label before it
// still served.
func TestReloadStockLabel(t *testing.T) {
	tr, dir := reloading(t)
	yard := func(version, label string) []string {
		if label != "" {
			label = `,"label":` + label
		}
		return []string{
			`{"format":1,"kind":"stock","name":"yard-stock","version":"` + version + `","source":"yard","as_of":"2026-12-01T06:30:00Z"` + label + `}`,
			`{"id":"Y-3","location":"south","vehicle":{"make":"Chevrolet","model":"Silverado 1500"},"year":2010,"fields":{"stock_number":"Y102"}}`,
		}
	}
	check := func(what, version, want string) {
		t.Helper()
		for name, info := range map[string]contract.Info{"Info": tr.Info(), "LoadInfo": tr.LoadInfo()} {
			b := conforms(t, "Info", info)
			e := entry(t, info, "yard-stock")
			if e.Version != version || e.Label != want {
				t.Errorf("%s: %s's yard-stock is version %s with label %q; want version %s with label %q", what, name, e.Version, e.Label, version, want)
			}
			if n, has := strings.Count(string(b), `"label":`), want != ""; (n == 1) != has || n > 1 {
				t.Errorf("%s: %s's JSON has %d label members; want one only for a header with a label:\n%s", what, name, n, b)
			}
		}
	}
	check("as loaded", "2026.11.01", "")
	for _, tc := range []struct{ what, version, label, outcome, want string }{
		{"a label", "1", `"the north yard"`, contract.ReloadSwapped, "the north yard"},
		{"another label", "2", `"the yard by the river"`, contract.ReloadSwapped, "the yard by the river"},
		{"an empty label", "3", `" "`, contract.ReloadRefused, "the yard by the river"},
		{"a label of two lines", "3", `"the yard\nby the river"`, contract.ReloadRefused, "the yard by the river"},
		{"no label", "4", "", contract.ReloadSwapped, ""},
	} {
		put(t, dir, "yard-stock", yard(tc.version, tc.label)...)
		got := tr.ReloadStock("yard-stock")
		if len(got) != 1 || got[0].Outcome != tc.outcome {
			t.Fatalf("%s: reload %+v; want it %s", tc.what, got, tc.outcome)
		}
		if tc.outcome == contract.ReloadRefused && !strings.Contains(got[0].Reason, ":1: /label: ") {
			t.Errorf("%s: refused for %q; want a fault at /label", tc.what, got[0].Reason)
		}
		check(tc.what, got[0].Version, tc.want)
	}
}
