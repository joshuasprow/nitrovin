package ui

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// stockNames are the synthetic stock fixtures, testdata/vocab/stock's
// shelves and yard and its orphans' shelf, by name: the order a browser
// lists them in, and so the order its fit asks their sources in.
var stockNames = []string{"shelf-annex", "shelf-orphans", "shelf-stock", "yard-stock"}

// stockPath is a stock fixture's path, by name.
func stockPath(name string) string {
	dir := filepath.Join("..", "..", "testdata", "vocab", "stock")
	switch name {
	case "shelf-orphans":
		dir = filepath.Join(dir, "drift")
	case "shelf-more":
		dir = filepath.Join(dir, "more")
	case "shelf-order", "yard-order":
		dir = filepath.Join(dir, "order")
	case "shelf-columns":
		dir = filepath.Join(dir, "columns")
	}
	return filepath.Join(dir, name+".jsonl")
}

// stockPicked are the stock fixtures names as the visitor picks them.
func stockPicked(t *testing.T, names ...string) []Picked {
	t.Helper()
	var out []Picked
	for _, n := range names {
		b, err := os.ReadFile(stockPath(n))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, Picked{FileName: n + ".jsonl", Data: b})
	}
	return out
}

// stockServerOf is stockServer with the stock fixtures names, in the
// browser's order: by name.
func stockServerOf(t *testing.T, d *nitrovin.Decoder, names []string) *nitrovin.Translator {
	t.Helper()
	var paths []string
	for _, n := range []string{"part-types", "part-codes", "catalog-models", "catalog"} {
		paths = append(paths, fitmentPath(n))
	}
	for _, n := range names {
		paths = append(paths, stockPath(n))
	}
	files, err := vocab.Open(paths...)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nitrovin.NewTranslator(d, files...)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

// browserStock is a browser beside s, a server with the fixture's spine
// and part vocabulary, holding the fixture's vehicle vocabulary and
// catalog, compiled, and the stock fixtures, loaded as one batch.
func browserStock(t *testing.T, s *decoderServer, disk *memDisk) *Library {
	t.Helper()
	l := openWith(t, s, disk)
	if _, err := l.Load([]Picked{{FileName: "catalog-models.jsonl", Data: fitmentFile(t, "catalog-models")}}, quiet); err != nil {
		t.Fatal(err)
	}
	if _, err := compileFixture(t, l, fitmentFile(t, "catalog")); err != nil {
		t.Fatal(err)
	}
	var said []string
	if _, err := l.Load(stockPicked(t, stockNames...), func(s string) { said = append(said, s) }); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(said, func(s string) bool { return strings.HasPrefix(s, "Decoding the VINs of yard-stock") }) {
		t.Errorf("the load said %q", said)
	}
	return l
}

// TestWorkerConfigStockFields: the worker's config carries a server's
// stock source by its name and what it holds, and the fields its header
// declares (#390), never its version or hash, which change with every
// reload; the browser's landing offers each as an inventory the server
// scores.
func TestWorkerConfigStockFields(t *testing.T) {
	d := embedded(t)
	// beside is a server holding the fitment fixture's catalog and the
	// stock named, and the browser's pages beside it, opened from the
	// config the server's /sw.js gives. entries is the config's list of
	// the server's stock.
	beside := func(stock ...string) (browser *Handler, entries string) {
		t.Helper()
		tr := stockServerOf(t, d, stock)
		t.Cleanup(tr.Close)
		srv := New(served{tr}, log.New(io.Discard, "", 0)).WithWorker(Worker{Module: []byte("\x00asm"), Exec: []byte("// go")})
		_, _, body := response(t, srv, "GET", "/sw.js", nil)
		config, _, _ := strings.Cut(strings.TrimPrefix(body[strings.Index(body, "self.nitrovinConfig = "):], "self.nitrovinConfig = "), ";\n")
		c, err := ReadWorkerConfig([]byte(config))
		if err != nil {
			t.Fatal(err)
		}
		var listed struct {
			Stock json.RawMessage `json:"stock"`
		}
		if err := json.Unmarshal([]byte(config), &listed); err != nil {
			t.Fatal(err)
		}
		s := newDecoderServer(t, d, "part-types", "part-codes", "catalog-models")
		l, err := OpenLibrary(c.Info, s, newDisk())
		if err != nil {
			t.Fatal(err)
		}
		if l.ServerCatalog().Name != "parts-catalog" {
			t.Fatalf("the browser beside %q: the catalog %q", stock, l.ServerCatalog().Name)
		}
		return NewInBrowser(l, c, log.New(io.Discard, "", 0)), string(listed.Stock)
	}

	// Declared: the config says which fields, in the header's order.
	browser, entries := beside("shelf-order", "yard-order")
	for _, want := range []string{
		`"name":"shelf-order","kind":"stock","version":"","blake3":"","holds":"shelf","fields":["stock_number","condition","price","warranty"],"pin":["stock_number","price"]}`,
		`"name":"yard-order","kind":"stock","version":"","blake3":"","holds":"yard","fields":["stock_number","row","photos"]}`,
	} {
		if !strings.Contains(entries, want) {
			t.Errorf("the config's stock lacks %s:\n%s", want, entries)
		}
	}
	in, err := browser.inventoryInputsOf()
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, f := range in.Sources {
		sources = append(sources, f.Name)
	}
	if !slices.Equal(sources, []string{"shelf-order", "yard-order"}) {
		t.Errorf("the browser's inventories, the server's stock: %q", sources)
	}

	// Declared by none: the config's entries are a name, a kind and a
	// source's kind.
	_, entries = beside("shelf-stock", "yard-stock")
	if want := `[{"name":"shelf-stock","kind":"stock","version":"","blake3":"","holds":"shelf"},{"name":"yard-stock","kind":"stock","version":"","blake3":"","holds":"yard"}]`; entries != want {
		t.Errorf("the config's stock, of sources that declare no field:\n%s", entries)
	}
}

// TestLibraryStockRefusals: a shelf whose catalog the browser does not
// hold, a connector's file, a yard whose VINs the server cannot decode,
// and a shelf beside the server's catalog are refused in words, storing
// nothing; a field that looks personal is drift; and the catalog goes
// only with the shelves that name it.
func TestLibraryStockRefusals(t *testing.T) {
	d := embedded(t)
	s, disk := newDecoderServer(t, d, "part-types", "part-codes"), newDisk()
	l := openWith(t, s, disk)
	if _, err := l.Load([]Picked{{FileName: "catalog-models.jsonl", Data: fitmentFile(t, "catalog-models")}}, quiet); err != nil {
		t.Fatal(err)
	}
	refused := func(what string, picked []Picked, want string) {
		t.Helper()
		before := len(disk.records)
		if _, err := l.Load(picked, quiet); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v; want %q", what, err, want)
		}
		if len(disk.records) != before {
			t.Errorf("%s stored something", what)
		}
	}
	refused("a shelf with no catalog", stockPicked(t, "shelf-stock"),
		`shelf-stock.jsonl is a shelf of catalog "parts-catalog", which this browser does not hold: a shelf loads beside the catalog its numbers belong to. Compile the catalog here first`)
	live, err := os.ReadFile(filepath.Join("..", "..", "testdata", "vocab", "stock", "live", "yard-stock.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	refused("a connector", []Picked{{FileName: "live.jsonl", Data: live}}, "connectors run on a server (ADR 0020)")

	if _, err := compileFixture(t, l, fitmentFile(t, "catalog")); err != nil {
		t.Fatal(err)
	}
	s.decodesDown = true
	refused("a yard offline", stockPicked(t, "yard-stock"), "Decoding the VINs of yard-stock needs this nitrovin's server, which could not be reached")
	s.decodesDown = false
	posted := len(s.posts)
	personal := []byte(`{"format":1,"kind":"stock","name":"yard-people","version":"1","source":"yard","as_of":"2026-11-01"}
{"id":"P-1","location":"north","decoded":{"make":476,"model":1938,"year":2010},"fields":{"seller":{"email":"x"},"row":"A"}}
`)
	if _, err := l.Load(append(stockPicked(t, "shelf-stock"), Picked{FileName: "people.jsonl", Data: personal}), quiet); err != nil {
		t.Fatal(err)
	}
	for _, f := range l.Files() {
		if f.Name == "yard-people" && !slices.ContainsFunc(f.Drift, func(c contract.DriftCount) bool { return c.Kind == "personal-field" }) {
			t.Errorf("a personal-looking field: drift %+v", f.Drift)
		}
	}
	if len(s.posts) != posted {
		t.Errorf("a yard of precomputed decodes asked the server %d times", len(s.posts)-posted)
	}
	if err := l.Remove([]string{"parts-catalog"}, false); err == nil || !strings.Contains(err.Error(), "shelf-stock links to it") {
		t.Errorf("removing the catalog under a shelf: %v", err)
	}

	// The server has a catalog: a shelf of it loads there, not here.
	s = newDecoderServer(t, d, "part-types", "catalog-models")
	s.info.Vocabularies = append(s.info.Vocabularies, contract.VocabularyFile{Name: "parts-catalog", Kind: "catalog", Blake3: "ab12"})
	l = openWith(t, s, newDisk())
	if _, err := l.Load(stockPicked(t, "shelf-annex"), quiet); err == nil || !strings.Contains(err.Error(), "shelf-annex.jsonl is a shelf of parts-catalog, this server's catalog, which stays on the server: stock beside it loads there too") {
		t.Errorf("a shelf of the server's catalog: %v", err)
	}
	// So does a yard: the server's fit reads the server's stock. Its VINs
	// go nowhere.
	posted = len(s.posts)
	if _, err := l.Load(stockPicked(t, "yard-stock"), quiet); err == nil || !strings.Contains(err.Error(), "yard-stock.jsonl is a yard, and this server has a catalog, parts-catalog, which stays on the server: its fit reads the server's stock, so a yard beside it loads there too") {
		t.Errorf("a yard beside the server's catalog: %v", err)
	}
	if len(s.posts) != posted || len(l.Files()) != 0 {
		t.Errorf("a yard beside the server's catalog: %d POSTs, stored %+v", len(s.posts)-posted, l.Files())
	}
}

var (
	tagRE   = regexp.MustCompile(`<[^>]*>`)
	spaceRE = regexp.MustCompile(`\s+`)
)

// plain is markup's text, its whitespace collapsed.
func plain(markup string) string {
	return strings.TrimSpace(spaceRE.ReplaceAllString(html.UnescapeString(tagRE.ReplaceAllString(markup, " ")), " "))
}

// TestFilesPanelStock: the landing's own files list a stock file as a shelf
// or yard with its rows, and repeats ADR 0019's warning about personal
// data.
func TestFilesPanelStock(t *testing.T) {
	d := embedded(t)
	s, disk := newDecoderServer(t, d, "part-types", "part-codes"), newDisk()
	l := browserStock(t, s, disk)
	h := NewInBrowser(l, BrowserConfig{}, log.New(io.Discard, "", 0))
	status, _, body := response(t, h, "GET", ownFilesPath, nil)
	if status != http.StatusOK {
		t.Fatalf("%s: %d\n%s", ownFilesPath, status, body)
	}
	text := plain(body)
	for _, want := range []string{
		"shelf-stock stock", "a shelf of parts-catalog, 5 rows", "yard-stock stock", "a yard, 4 rows", "1 orphan",
		"no personal data in stock",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the panel lacks %q:\n%s", want, text)
		}
	}
}

// manyShelf is a shelf of n numbered rows over the fitment fixture's
// catalog, each tenth an orphan: n reads of the catalog to count them.
func manyShelf(n int) Picked {
	var b strings.Builder
	b.WriteString(`{"format":1,"kind":"stock","name":"shelf-many","version":"1","source":"shelf","as_of":"2026-11-01","catalog":"parts-catalog"}` + "\n")
	for i := range n {
		number := "BR-2001"
		if i%10 == 0 {
			number = "NONE-" + strconv.Itoa(i)
		}
		fmt.Fprintf(&b, `{"id":"M-%d","location":"north","type":"brake-rotor-front","number":%q,"fields":{"stock_number":"M%d"}}`+"\n", i, number, i)
	}
	return Picked{FileName: "shelf-many.jsonl", Data: []byte(b.String())}
}

// TestLibraryShelfDriftKept: a shelf's orphans, each a read of the
// browser's catalog, are counted once, when it loads, and kept with its
// stored index: opening the files again (a start of the module), a fit
// with its stock, the panel's files and Info read the catalog only as a
// fit needs, and say the same drift. A release that keeps no index counts
// them once again, on the panel, and keeps them; so does another catalog.
func TestLibraryShelfDriftKept(t *testing.T) {
	d := embedded(t)
	s, disk := newDecoderServer(t, d, "part-types", "part-codes"), newDisk()
	l := openWith(t, s, disk)
	if _, err := l.Load([]Picked{{FileName: "catalog-models.jsonl", Data: fitmentFile(t, "catalog-models")}}, quiet); err != nil {
		t.Fatal(err)
	}
	if _, err := compileFixture(t, l, fitmentFile(t, "catalog")); err != nil {
		t.Fatal(err)
	}
	const rows = 500
	l = openWith(t, s, disk) // the catalog read from the disk, its reads counted
	disk.catalogReads = 0
	var said []string
	if _, err := l.Load([]Picked{manyShelf(rows)}, func(s string) { said = append(said, s) }); err != nil {
		t.Fatal(err)
	}
	if disk.catalogReads < rows || !slices.Contains(said, "Counting the orphans of shelf-many…") {
		t.Errorf("the load read the catalog %d times and said %q; want its %d rows counted once", disk.catalogReads, said, rows)
	}
	orphans := func(l *Library) int {
		for _, f := range l.Files() {
			for _, c := range f.Drift {
				if f.Name == "shelf-many" && c.Kind == "orphan" {
					return c.Count
				}
			}
		}
		return 0
	}
	if n := orphans(l); n != rows/10 {
		t.Errorf("%d orphans; want %d", n, rows/10)
	}
	cold := func(what string, want int) {
		t.Helper()
		disk.catalogReads = 0
		again := openWith(t, s, disk)
		_ = again.LoadInfo()
		if disk.catalogReads > 10 {
			t.Errorf("%s: opening read the catalog %d times; want only what the files' index lacks", what, disk.catalogReads)
		}
		if n := orphans(again); n != rows/10 {
			t.Errorf("%s: %d orphans; want %d", what, n, rows/10)
		}
		_ = again.Info()
		if reads := disk.catalogReads; reads < want || reads > want+10 {
			t.Errorf("%s: the panel and Info read the catalog %d times in all; want %d and a fit's", what, reads, want)
		}
	}
	cold("a start of the module", 0)
	// Another release keeps no index of this one's: the panel counts them
	// once again, and keeps them.
	clear(disk.indexes)
	cold("with no index", rows)
	cold("again", 0)

	// The catalog changes: its vehicle vocabulary does, so it is left
	// out, and the shelf with it, until the catalog is compiled again,
	// now with one of the shelf's orphan numbers. The drift kept against
	// the old catalog is not the new one's: one orphan fewer, in this
	// Library and after a reopen.
	l = openWith(t, s, disk)
	models := strings.Replace(string(fitmentFile(t, "catalog-models")), `"version":"2026.11"`, `"version":"2026.12"`, 1)
	if _, err := l.Load([]Picked{{FileName: "catalog-models.jsonl", Data: []byte(models)}}, quiet); err != nil {
		t.Fatal(err)
	}
	if got := stored(l); !slices.ContainsFunc(got, func(n string) bool { return strings.HasPrefix(n, "parts-catalog: its vehicle vocabulary") }) {
		t.Fatalf("with a new catalog-models: %q; want the catalog left out", got)
	}
	v2 := append(slices.Clone(fitmentFile(t, "catalog")), []byte(`{"fitment":{"type":"brake-rotor-front","number":"NONE-0"},"applications":[{"vehicle":{"make":"Dodge","model":"Ram 1500"},"first":2010,"last":2010,"options":""}]}`+"\n")...)
	if _, err := compileFixture(t, l, v2); err != nil {
		t.Fatal(err)
	}
	if n := orphans(l); n != rows/10-1 {
		t.Errorf("against the new catalog: %d orphans; want %d", n, rows/10-1)
	}
	if n := orphans(openWith(t, s, disk)); n != rows/10-1 {
		t.Errorf("against the new catalog, after a reopen: %d orphans; want %d", n, rows/10-1)
	}
}
