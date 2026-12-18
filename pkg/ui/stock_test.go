package ui

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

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

// TestLibraryStockRefused (#456): nothing in the browser reads stock, so
// a stock file picked, a shelf, a yard or a connector's, is refused in
// words, storing nothing and sending the server nothing; and a stock file
// an older release stored opens left out, with why, to be removed.
func TestLibraryStockRefused(t *testing.T) {
	d := embedded(t)
	s, disk := newDecoderServer(t, d, "part-types", "part-codes"), newDisk()
	l := openWith(t, s, disk)
	live, err := os.ReadFile(filepath.Join("..", "..", "testdata", "vocab", "stock", "live", "yard-stock.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, picked := range [][]Picked{stockPicked(t, "shelf-stock"), stockPicked(t, "yard-stock"), {{FileName: "live.jsonl", Data: live}}} {
		if _, err := l.Load(picked, quiet); err == nil || !strings.Contains(err.Error(), picked[0].FileName+" is a stock file: stock is read on a server") {
			t.Errorf("%s: %v; want it refused as stock", picked[0].FileName, err)
		}
	}
	if len(disk.records) != 0 || len(s.posts) != 0 {
		t.Errorf("refused stock: %d stored, %d posts to the server; want none", len(disk.records), len(s.posts))
	}

	// A yard an older release stored.
	yard := stockPicked(t, "yard-stock")[0]
	f, err := vocab.Read(browserPath(yard.FileName, "yard-stock"), bytes.NewReader(yard.Data))
	if err != nil {
		t.Fatal(err)
	}
	rec := Record{Name: "yard-stock", FileName: yard.FileName, Blake3: hex.EncodeToString(f.Hash[:]), Size: len(yard.Data)}
	if err := disk.Change([]Stored{{Record: rec, Text: yard.Data}}, nil); err != nil {
		t.Fatal(err)
	}
	l = openWith(t, s, disk)
	files := l.Files()
	if len(files) != 1 || !strings.Contains(files[0].Fault, "a stock file no longer loads in this browser") {
		t.Errorf("a stored yard: %+v; want it left out, saying why", files)
	}
	if err := l.Remove([]string{"yard-stock"}, false); err != nil || len(disk.records) != 0 {
		t.Errorf("removing the stored yard: %v, %d left", err, len(disk.records))
	}
}
