package ui

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// fitmentPath is testdata/vocab/fitment/name.jsonl, the fixture catalog
// and the files beside it.
func fitmentPath(name string) string {
	return filepath.Join("..", "..", "testdata", "vocab", "fitment", name+".jsonl")
}

func fitmentFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(fitmentPath(name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// decoderServer is a server of the embedded data month, as the browser
// reaches it: its spine bundle and the fitment fixture's files names, and
// /v1/decode answered by the embedded decoder, as `nitrovin serve` does;
// and /v1/fit answered by fits, the server's own files, when it has them.
type decoderServer struct {
	*fakeServer
	d *nitrovin.Decoder
	// decodesDown fails every POST /v1/decode, as a server out of reach.
	decodesDown bool
	fits        *nitrovin.Translator
	// entriesDown fails every GET of a list page, as a server out of
	// reach.
	entriesDown atomic.Bool
}

func newDecoderServer(t *testing.T, d *nitrovin.Decoder, names ...string) *decoderServer {
	t.Helper()
	var bundle bytes.Buffer
	if err := d.WriteSpineBundle(&bundle); err != nil {
		t.Fatal(err)
	}
	s := &fakeServer{info: d.Info(), files: map[string][]byte{}}
	s.info.Vocabularies = nil
	for _, n := range names {
		b := fitmentFile(t, n)
		f, err := vocab.Read(n+".jsonl", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		v := contract.VocabularyFile{Name: n, Kind: string(f.Kind), Blake3: hex.EncodeToString(f.Hash[:])}
		s.info.Vocabularies = append(s.info.Vocabularies, v)
		s.files[FilePath(s.info, v)] = b
	}
	s.files[SpinePath(s.info)] = bundle.Bytes()
	return &decoderServer{fakeServer: s, d: d}
}

func (s *decoderServer) Get(path string) (int, []byte, error) {
	if query, ok := strings.CutPrefix(path, "/v1/fit?"); ok && s.fits != nil {
		s.logGet(path)
		q, err := url.ParseQuery(query)
		if err != nil {
			return 0, nil, err
		}
		req, err := contract.ParseFitQuery(q)
		if err == nil {
			var fit contract.Fit
			if fit, err = s.fits.Fit(context.Background(), req); err == nil {
				b, err := json.Marshal(fit)
				return http.StatusOK, b, err
			}
		}
		p := contract.AsProblem(err)
		b, _ := json.Marshal(p)
		return p.Status, b, nil
	}
	if rest, ok := strings.CutPrefix(path, "/v1/vocabularies/"); ok && s.fits != nil {
		if name, query, ok := strings.Cut(rest, "/entries?"); ok {
			s.logGet(path)
			if s.entriesDown.Load() {
				return 0, nil, errors.New("Failed to fetch")
			}
			q, err := url.ParseQuery(query)
			if err != nil {
				return 0, nil, err
			}
			req, err := contract.ParseListQuery(name, q)
			if err == nil {
				var l contract.List
				if l, err = s.fits.List(req); err == nil {
					b, err := json.Marshal(l)
					return http.StatusOK, b, err
				}
			}
			p := contract.AsProblem(err)
			b, _ := json.Marshal(p)
			return p.Status, b, nil
		}
	}
	rest, ok := strings.CutPrefix(path, "/v1/decode/")
	if !ok {
		return s.fakeServer.Get(path)
	}
	s.logGet(path)
	vin, query, _ := strings.Cut(rest, "?")
	q, err := url.ParseQuery(query)
	if err != nil {
		return 0, nil, err
	}
	req := contract.Request{VIN: vin, Full: q.Get("full") == "true"}
	if now := q.Get("now"); now != "" {
		if req.Now, err = time.Parse(time.RFC3339, now); err != nil {
			return 0, nil, err
		}
	}
	if y := q.Get("model_year"); y != "" {
		n, err := strconv.Atoi(y)
		if err != nil {
			return 0, nil, err
		}
		req.ModelYear = contract.Value(int32(n))
	}
	dec, err := s.d.Decode(req)
	if p, ok := errors.AsType[*contract.Problem](err); ok {
		b, _ := json.Marshal(p)
		return p.Status, b, nil
	}
	if err != nil {
		return 0, nil, err
	}
	b, err := json.Marshal(dec)
	return http.StatusOK, b, err
}

// Post answers POST /v1/decode, a batch, as `nitrovin serve` does.
func (s *decoderServer) Post(path string, body []byte) (int, []byte, error) {
	s.posts = append(s.posts, body)
	if s.down || s.decodesDown {
		return 0, nil, errors.New("Failed to fetch")
	}
	if path != "/v1/decode" {
		return http.StatusNotFound, nil, nil
	}
	reqs, err := contract.ParseBatch(body)
	if err == nil {
		var decs []contract.Decode
		if decs, err = s.d.DecodeBatch(reqs); err == nil {
			b, err := json.Marshal(decs)
			return http.StatusOK, b, err
		}
	}
	p := contract.AsProblem(err)
	b, _ := json.Marshal(p)
	return p.Status, b, nil
}

// serve has s serve data as its file name, a catalog naming its spine,
// its vehicle vocabulary and its filed-under vocabulary, and a stock
// file what it holds and the fields its header declares and pins, as
// /v1/info does. A Library sees of them what /sw.js carries (openWith).
func (s *decoderServer) serve(t *testing.T, name string, data []byte) {
	t.Helper()
	f, err := vocab.Read(name+".jsonl", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	v := contract.VocabularyFile{Name: name, Kind: string(f.Kind), Blake3: hex.EncodeToString(f.Hash[:])}
	if c := f.Catalog(); c != nil {
		v.Spine, v.Vehicles, v.FiledUnder = c.Info().Spine, c.Info().Vehicles, c.Info().FiledUnder
	}
	if f.Kind == vocab.KindStock {
		v.StockCounts = &contract.StockCounts{Source: string(f.Holds), Fields: f.Fields, Pin: f.Pin}
	}
	s.info.Vocabularies = append(s.info.Vocabularies, v)
	s.files[FilePath(s.info, v)] = data
}

// compileFixture compiles the fixture's catalog.jsonl into l, sorting in a
// temporary directory, as a picked file.
func compileFixture(t *testing.T, l *Library, data []byte) (StoredFile, error) {
	t.Helper()
	var said []string
	f, err := l.Compile(bytes.NewReader(data), "catalog.jsonl", int64(len(data)), vocab.DirScratch(t.TempDir()), func(s string) { said = append(said, s) })
	if err == nil && (len(said) < 2 || !strings.HasPrefix(said[0], "Reading catalog.jsonl")) {
		t.Errorf("progress said %q", said)
	}
	return f, err
}

func embedded(t *testing.T) *nitrovin.Decoder {
	t.Helper()
	d, err := nitrovin.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// openWith opens a Library on s, as open does on a fakeServer.
func openWith(t *testing.T, s *decoderServer, d Disk) *Library {
	t.Helper()
	l, err := OpenLibrary(browserConfig(t, s.info).Info, s, d)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// TestLibraryCatalogRefusals: one catalog per nitrovin, counting the server
// and its browsers; a catalog with faults, and storage the browser
// refuses, store nothing.
func TestLibraryCatalogRefusals(t *testing.T) {
	d := embedded(t)
	catalog := fitmentFile(t, "catalog")

	// The server has a catalog: the browser compiles none.
	s := newDecoderServer(t, d, "part-types", "catalog-models")
	s.info.Vocabularies = append(s.info.Vocabularies, contract.VocabularyFile{Name: "their-catalog", Kind: "catalog", Blake3: "ab12"})
	disk := newDisk()
	l := openWith(t, s, disk)
	if l.ServerCatalog().Name != "their-catalog" || slices.ContainsFunc(s.gets, func(p string) bool { return strings.Contains(p, "their-catalog") }) {
		t.Errorf("server catalog %q, asked for %q", l.ServerCatalog().Name, s.gets)
	}
	if _, err := compileFixture(t, l, catalog); err == nil || !strings.Contains(err.Error(), "This server has a catalog, their-catalog; one catalog per nitrovin") {
		t.Errorf("with the server's catalog: %v", err)
	}
	if disk.catalog != nil || disk.writing != 0 {
		t.Error("a refused compile stored something")
	}

	s = newDecoderServer(t, d, "part-types", "part-codes", "catalog-models")
	l = openWith(t, s, disk)
	// Faults refuse it, naming the file and line.
	bad := append(slices.Clone(catalog), []byte(`{"fitment":{"type":"no-such-type","number":"X-1"},"applications":[{"vehicle":{"make":"Dodge","model":"Ram 1500"},"options":""}]}`+"\n")...)
	if _, err := compileFixture(t, l, bad); err == nil || !strings.Contains(err.Error(), "catalog.jsonl:9:") || !strings.Contains(err.Error(), "no-such-type") {
		t.Errorf("a faulty catalog: %v", err)
	}
	// Storage the browser refuses stores nothing, and says why.
	disk.quota = 1000
	_, err := compileFixture(t, l, catalog)
	if e, ok := errors.AsType[*pageError](err); !ok || e.Status != http.StatusInsufficientStorage || !strings.Contains(e.Message, "refused the storage") || !strings.Contains(e.Message, "nothing was stored") {
		t.Errorf("over the quota: %v", err)
	}
	if disk.catalog != nil || disk.writing != 0 || len(stored(l)) != 0 {
		t.Errorf("a refused compile stored %v, %d writing, %q", disk.catalog, disk.writing, stored(l))
	}
	disk.quota = 0
	if _, err := compileFixture(t, l, catalog); err != nil {
		t.Fatal(err)
	}
	// The browser holds one: it compiles no other.
	if _, err := compileFixture(t, l, catalog); err == nil || !strings.Contains(err.Error(), "This browser holds a catalog already, parts-catalog; one catalog per nitrovin") {
		t.Errorf("a second catalog: %v", err)
	}
	if _, err := openWith(t, s, disk).Compile(bytes.NewReader(catalog), "again.jsonl", int64(len(catalog)), vocab.DirScratch(t.TempDir()), quiet); err == nil {
		t.Error("a second catalog after a reload compiled")
	}
	// A vocabulary named like it is refused.
	renamed := strings.Replace(string(fitmentFile(t, "part-codes")), `"name":"part-codes"`, `"name":"parts-catalog"`, 1)
	if _, err := l.Load([]Picked{{FileName: "codes.jsonl", Data: []byte(renamed)}}, quiet); err == nil || !strings.Contains(err.Error(), "like the catalog this browser holds") {
		t.Errorf("a vocabulary named like the catalog: %v", err)
	}

	// The server gains a catalog since: the browser's is left out, listed
	// with the reason and no "recompile", and goes on Remove; the browser
	// links no catalog.
	s.info.Vocabularies = append(s.info.Vocabularies, contract.VocabularyFile{Name: "their-catalog", Kind: "catalog", Blake3: "ab12"})
	l = openWith(t, s, disk)
	got := stored(l)
	if len(got) != 1 || got[0] != "parts-catalog: this server has a catalog now, their-catalog; one catalog per nitrovin, so the server's is the one. Remove this browser's." {
		t.Errorf("the server gained a catalog: %q", got)
	}
	if linksCatalog(l) {
		t.Errorf("beside the server's catalog, the browser links its own")
	}
	if err := l.Remove([]string{"parts-catalog"}, false); err != nil || disk.catalog != nil {
		t.Errorf("removing it: %v, %v", err, disk.catalog)
	}
}

// linksCatalog reports whether l links a catalog: its Info lists one.
func linksCatalog(l *Library) bool {
	return slices.ContainsFunc(l.Info().Vocabularies, func(f contract.VocabularyFile) bool { return f.Kind == string(vocab.KindCatalog) })
}

// TestCatalogPrivateWindow: a browser that stores no Blob in IndexedDB, as
// in a private window, says so in words.
func TestCatalogPrivateWindow(t *testing.T) {
	err := storageError("catalog.jsonl", errors.New("a sorted run read 0 of 104 bytes: UnknownError: Error preparing Blob/File data to be stored in object store"))
	if e, ok := errors.AsType[*pageError](err); !ok || !strings.HasPrefix(e.Message, "This browser keeps no files in a private window, so catalog.jsonl was not compiled and nothing was stored.") {
		t.Errorf("a private window: %v", err)
	}
}

// TestLibraryCatalogStale: a stored catalog this release cannot open, or
// whose spine or vehicle vocabulary changed since it was compiled, is
// listed with the reason and "pick the source again to recompile", and
// left out: the browser links no catalog. It is removed like any file, and a
// file it links to goes only with it.
func TestLibraryCatalogStale(t *testing.T) {
	d := embedded(t)
	s, disk := newDecoderServer(t, d, "part-types", "part-codes"), newDisk()
	l := openWith(t, s, disk)
	if _, err := l.Load([]Picked{{FileName: "catalog-models.jsonl", Data: fitmentFile(t, "catalog-models")}}, quiet); err != nil {
		t.Fatal(err)
	}
	if _, err := compileFixture(t, l, fitmentFile(t, "catalog")); err != nil {
		t.Fatal(err)
	}
	noCatalog := func(l *Library) {
		t.Helper()
		if linksCatalog(l) {
			t.Errorf("a stale catalog is linked")
		}
	}

	// Its vehicle vocabulary is replaced by another version.
	models := strings.Replace(string(fitmentFile(t, "catalog-models")), `"version":"2026.11"`, `"version":"2026.12"`, 1)
	if _, err := l.Load([]Picked{{FileName: "catalog-models.jsonl", Data: []byte(models)}}, quiet); err != nil {
		t.Fatal(err)
	}
	for _, l := range []*Library{l, openWith(t, s, disk)} {
		got := stored(l)
		if len(got) != 2 || got[0] != "catalog-models" || !strings.HasPrefix(got[1], `parts-catalog: its vehicle vocabulary "catalog-models" changed since it was compiled (version 2026.11 then, 2026.12 now`) || !strings.HasSuffix(got[1], recompile) {
			t.Errorf("stale vehicles: %q", got)
		}
		noCatalog(l)
	}

	// Picking the source again replaces it, stored over the stale one.
	if _, err := compileFixture(t, l, fitmentFile(t, "catalog")); err != nil {
		t.Fatalf("compiling a stale catalog again: %v", err)
	}
	for _, l := range []*Library{l, openWith(t, s, disk)} {
		if got := stored(l); !slices.Equal(got, []string{"catalog-models", "parts-catalog"}) {
			t.Errorf("compiled again: %q", got)
		}
	}
	if disk.writing != 0 {
		t.Errorf("compiled again: %d writing", disk.writing)
	}

	// Its spine changes: the server's part-types, another version.
	types := strings.Replace(string(fitmentFile(t, "part-types")), `"version":"2026.11"`, `"version":"2026.12"`, 1)
	s2 := newDecoderServer(t, d, "part-codes")
	s2.serve(t, "part-types", []byte(types))
	got := stored(openWith(t, s2, disk))
	if len(got) != 2 || !strings.HasPrefix(got[1], `parts-catalog: its spine "part-types" changed since it was compiled (version 2026.11 then, 2026.12 now`) || !strings.HasSuffix(got[1], recompile) {
		t.Errorf("stale spine: %q", got)
	}

	// A file this release cannot open: another compiled format.
	binary.LittleEndian.PutUint32(disk.catalogData[8:], 1)
	l = openWith(t, s, disk)
	if got := stored(l); len(got) != 2 || !strings.Contains(got[1], "compiled catalog format 1: this nitrovin reads format 5 only") || !strings.HasSuffix(got[1], recompile) {
		t.Errorf("format 1: %q", got)
	}
	binary.LittleEndian.PutUint32(disk.catalogData[8:], 4)
	l = openWith(t, s, disk)
	if got := stored(l); len(got) != 2 || !strings.Contains(got[1], "compiled catalog format 4: this nitrovin reads format 5 only") || !strings.HasSuffix(got[1], recompile) {
		t.Errorf("format 4: %q", got)
	}
	noCatalog(l)

	// It goes like any file.
	if err := l.Remove([]string{"parts-catalog"}, false); err != nil {
		t.Fatal(err)
	}
	if disk.catalog != nil || !slices.Equal(stored(l), []string{"catalog-models"}) {
		t.Errorf("after removing the catalog: %v, %q", disk.catalog, stored(l))
	}

	// A file it links to goes only with it.
	disk2 := newDisk()
	l = openWith(t, s, disk2)
	if _, err := l.Load([]Picked{{FileName: "catalog-models.jsonl", Data: fitmentFile(t, "catalog-models")}}, quiet); err != nil {
		t.Fatal(err)
	}
	if _, err := compileFixture(t, l, fitmentFile(t, "catalog")); err != nil {
		t.Fatal(err)
	}
	err := l.Remove([]string{"catalog-models"}, false)
	if r, ok := errors.AsType[*removeRefusal](err); !ok || !slices.Equal(r.Dependants, []string{"parts-catalog"}) {
		t.Fatalf("removing its vehicle vocabulary: %v", err)
	}
	if err := l.Remove([]string{"catalog-models"}, true); err != nil {
		t.Fatal(err)
	}
	if disk2.catalog != nil || len(disk2.records) != 0 || len(stored(l)) != 0 {
		t.Errorf("after removing all: %v, %v, %q", disk2.catalog, disk2.records, stored(l))
	}
}
