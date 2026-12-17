package ui

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"iter"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
	"github.com/zeebo/blake3"
)

// fixtureMonth is the vPIC entries testdata/vocab maps to, as 2026_10
// names them, as a spine bundle's source.
type fixtureMonth struct{}

var (
	fixtureMakes  = map[int32]string{467: "Chevrolet", 476: "Dodge", 496: "Ram"}
	fixtureModels = map[int32]struct {
		make int32
		name string
	}{1850: {467, "Silverado"}, 1938: {476, "Ram"}, 13620: {496, "1500"}}
)

func (fixtureMonth) Name() string { return "2026_10" }
func (fixtureMonth) Make(id int32) (string, bool) {
	n, ok := fixtureMakes[id]
	return n, ok
}
func (fixtureMonth) Model(id int32) (int32, string, bool) {
	m, ok := fixtureModels[id]
	return m.make, m.name, ok
}
func (fixtureMonth) Makes() iter.Seq2[int32, string] {
	return func(yield func(int32, string) bool) {
		for _, id := range slices.Sorted(maps.Keys(fixtureMakes)) {
			if !yield(id, fixtureMakes[id]) {
				return
			}
		}
	}
}
func (fixtureMonth) Models(make int32) iter.Seq2[int32, string] {
	return func(yield func(int32, string) bool) {
		for _, id := range slices.Sorted(maps.Keys(fixtureModels)) {
			if m := fixtureModels[id]; m.make == make && !yield(id, m.name) {
				return
			}
		}
	}
}
func (fixtureMonth) ModelIDs() iter.Seq[int32] { return maps.Keys(fixtureModels) }
func (fixtureMonth) Elements() iter.Seq[int32] { return slices.Values([]int32{15, 26, 28, 29, 34, 39}) }
func (fixtureMonth) Element(id int32) (bool, bool) {
	return id != 34, slices.Contains([]int32{15, 26, 28, 29, 34, 39}, id)
}
func (fixtureMonth) Attribute(element, id int32) bool  { return element != 34 }
func (fixtureMonth) Text(element int32, s string) bool { return element == 34 }
func (fixtureMonth) Values() iter.Seq2[int32, string] {
	return func(yield func(int32, string) bool) {
		for _, v := range []struct {
			e int32
			s string
		}{{15, "2"}, {34, "1500"}, {34, "DS (1500)"}, {39, "1"}, {39, "2"}} {
			if !yield(v.e, v.s) {
				return
			}
		}
	}
}

// memDisk is a Disk in memory, which counts what it is asked.
type memDisk struct {
	mu      sync.Mutex
	records map[string]Record
	texts   map[string][]byte
	indexes map[string][]byte
	// textReads counts Text calls; fail fails Change.
	textReads int
	fail      error
	// catalog is the stored catalog's record, nil for none, and
	// catalogData its bytes; writing are the catalog writers neither
	// committed nor aborted; quota, when not 0, refuses a catalog
	// writer's bytes past it, as a browser refuses storage.
	catalog     *Record
	catalogData []byte
	writing     int
	quota       int
	// partBytes, when not 0, keeps the catalog in parts of that many bytes
	// and reads it across them, as IndexedDB keeps it in a browser
	// (cmd/nitrovin-sw's parts); spanning counts the reads of more than
	// one part.
	partBytes int
	spanning  int
	// catalogReads counts the reads of the stored catalog.
	catalogReads int
	// inventories and inventoryTexts are the inventory files kept, by
	// name, and columnMaps the column maps, by key.
	inventories    map[string]InventoryRecord
	inventoryTexts map[string][]byte
	columnMaps     map[string][]byte
}

func newDisk() *memDisk {
	return &memDisk{records: map[string]Record{}, texts: map[string][]byte{}, indexes: map[string][]byte{},
		inventories: map[string]InventoryRecord{}, inventoryTexts: map[string][]byte{}, columnMaps: map[string][]byte{}}
}

func (d *memDisk) Inventories() ([]InventoryRecord, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Collect(maps.Values(d.inventories)), nil
}

func (d *memDisk) InventoryText(name string) ([]byte, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	t, ok := d.inventoryTexts[name]
	return t, ok, nil
}

// PutInventory does what disk.js's putInventory does: the file, and the
// column map of the one it replaces dropped when no file kept has its
// key.
func (d *memDisk) PutInventory(rec InventoryRecord, text []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	before, ok := d.inventories[rec.Name]
	d.inventories[rec.Name], d.inventoryTexts[rec.Name] = rec, text
	if ok {
		d.dropMap(before.Key)
	}
	return nil
}

// RemoveInventory does what disk.js's removeInventory does: the file,
// and its column map when no other file kept has its key.
func (d *memDisk) RemoveInventory(name string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	rec, ok := d.inventories[name]
	if !ok {
		return nil
	}
	delete(d.inventories, name)
	delete(d.inventoryTexts, name)
	d.dropMap(rec.Key)
	return nil
}

// dropMap drops the column map of key when no file kept has it; d.mu is
// held.
func (d *memDisk) dropMap(key string) {
	for _, r := range d.inventories {
		if r.Key == key {
			return
		}
	}
	delete(d.columnMaps, key)
}

func (d *memDisk) ColumnMap(key string) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.columnMaps[key], nil
}

func (d *memDisk) PutColumnMap(key string, m []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.columnMaps[key] = m
	return nil
}

func (d *memDisk) Records() ([]Record, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Collect(maps.Values(d.records)), nil
}

func (d *memDisk) Index(b string) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.indexes[b], nil
}

func (d *memDisk) PutIndex(b string, idx []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.indexes[b] = idx
	return nil
}

func (d *memDisk) Text(b string) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.textReads++
	t, ok := d.texts[b]
	if !ok {
		return nil, errors.New("its text is not stored")
	}
	return t, nil
}

// Change does what disk.js's change does: puts, deletes, and drops texts
// and indexes no record keeps.
func (d *memDisk) Change(put []Stored, remove []string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fail != nil {
		return d.fail
	}
	for _, n := range remove {
		delete(d.records, n)
	}
	for _, p := range put {
		d.records[p.Name] = p.Record
		d.texts[p.Blake3] = p.Text
		d.indexes[p.Blake3] = p.Index
	}
	kept := map[string]bool{}
	for _, r := range d.records {
		kept[r.Blake3] = true
	}
	for b := range d.texts {
		if !kept[b] {
			delete(d.texts, b)
			delete(d.indexes, b)
		}
	}
	return nil
}

func (d *memDisk) Catalog() (Record, io.ReaderAt, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.catalog == nil {
		return Record{}, nil, false, nil
	}
	if d.partBytes > 0 {
		return *d.catalog, countedReader{d, &partedReader{d: d, parts: split(d.catalogData, d.partBytes)}}, true, nil
	}
	return *d.catalog, countedReader{d, bytes.NewReader(d.catalogData)}, true, nil
}

// countedReader is the stored catalog, its reads counted.
type countedReader struct {
	d *memDisk
	r io.ReaderAt
}

func (c countedReader) ReadAt(p []byte, off int64) (int, error) {
	c.d.mu.Lock()
	c.d.catalogReads++
	c.d.mu.Unlock()
	return c.r.ReadAt(p, off)
}

// split is b in parts of n bytes, the last one shorter.
func split(b []byte, n int) [][]byte {
	var out [][]byte
	for len(b) > n {
		out, b = append(out, slices.Clone(b[:n])), b[n:]
	}
	return append(out, slices.Clone(b))
}

// partedReader reads a file kept in parts of d.partBytes, a read of a
// range across parts joining them.
type partedReader struct {
	d     *memDisk
	parts [][]byte
}

func (r *partedReader) ReadAt(p []byte, off int64) (int, error) {
	n, size := r.d.partBytes, 0
	for _, part := range r.parts {
		size += len(part)
	}
	if off >= int64(size) {
		return 0, io.EOF
	}
	got, first := 0, int(off)/n
	for i := first; got < len(p) && i < len(r.parts); i++ {
		at := 0
		if i == first {
			at = int(off) - i*n
		}
		got += copy(p[got:], r.parts[i][at:])
	}
	if int(off)/n != (int(off)+got-1)/n {
		r.d.mu.Lock()
		r.d.spanning++
		r.d.mu.Unlock()
	}
	if got < len(p) {
		return got, io.EOF
	}
	return got, nil
}

func (d *memDisk) NewCatalog() (CatalogWriter, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.writing++
	return &memCatalog{d: d}, nil
}

func (d *memDisk) RemoveCatalog() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.catalog, d.catalogData = nil, nil
	return nil
}

// memCatalog is a memDisk's catalog being written.
type memCatalog struct {
	d    *memDisk
	data []byte
	done bool
}

func (c *memCatalog) Write(b []byte) (int, error) {
	if q := c.d.quota; q > 0 && len(c.data)+len(b) > q {
		return 0, errors.New("QuotaExceededError: The quota has been exceeded.")
	}
	c.data = append(c.data, b...)
	return len(b), nil
}

func (c *memCatalog) Written() (io.ReaderAt, error) {
	if c.d.partBytes > 0 {
		return &partedReader{d: c.d, parts: split(c.data, c.d.partBytes)}, nil
	}
	return bytes.NewReader(c.data), nil
}

func (c *memCatalog) Commit(rec Record) error {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	c.d.catalog, c.d.catalogData = &rec, c.data
	c.end()
	return nil
}

func (c *memCatalog) Abort() error {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	c.end()
	return nil
}

func (c *memCatalog) end() {
	if !c.done {
		c.done = true
		c.d.writing--
	}
}

// fakeServer is the server as a Remote: the bundle, its files, and
// decodes, each answering status with body; down fails every request.
type fakeServer struct {
	info    contract.Info
	files   map[string][]byte // by path
	decodes map[string]string // body by VIN
	status  int
	down    bool
	gets    []string
	posts   [][]byte // the bodies POSTed
	// mu guards gets: the library asks some things at once.
	mu sync.Mutex
}

// logGet records a GET of path.
func (s *fakeServer) logGet(path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets = append(s.gets, path)
}

func (s *fakeServer) Post(path string, body []byte) (int, []byte, error) {
	s.posts = append(s.posts, body)
	if s.down {
		return 0, nil, errors.New("Failed to fetch")
	}
	return http.StatusNotFound, nil, nil
}

func (s *fakeServer) Get(path string) (int, []byte, error) {
	s.logGet(path)
	if s.down {
		return 0, nil, errors.New("Failed to fetch")
	}
	if b, ok := s.files[path]; ok {
		return http.StatusOK, b, nil
	}
	if vin, ok := strings.CutPrefix(path, "/v1/decode/"); ok {
		vin, _, _ = strings.Cut(vin, "?")
		status := s.status
		if status == 0 {
			status = http.StatusOK
		}
		return status, []byte(s.decodes[vin]), nil
	}
	return http.StatusNotFound, nil, nil
}

// fixtureFile is testdata/vocab/name.jsonl's bytes.
func fixtureFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "vocab", name+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// server is a fakeServer of release testInfo's month, with the fixture
// files names loaded.
func server(t *testing.T, names ...string) *fakeServer {
	t.Helper()
	var bundle bytes.Buffer
	if err := vocab.WriteBundle(&bundle, fixtureMonth{}); err != nil {
		t.Fatal(err)
	}
	s := &fakeServer{info: testInfo, files: map[string][]byte{}, decodes: map[string]string{}}
	s.info.Vocabularies = nil
	for _, n := range names {
		b := fixtureFile(t, n)
		sum := blake3.Sum256(b)
		s.info.Vocabularies = append(s.info.Vocabularies, contract.VocabularyFile{Name: n, Blake3: fmt.Sprintf("%x", sum)})
	}
	for i, n := range names {
		s.files[FilePath(s.info, s.info.Vocabularies[i])] = fixtureFile(t, n)
	}
	s.files[SpinePath(s.info)] = bundle.Bytes()
	return s
}

// browserConfig is what a server reporting info gives its worker: the
// real /sw.js rendered, its config cut out and read back
// (ReadWorkerConfig), as cmd/nitrovin-sw's entry point reads it. A test's
// Library opens on its Info, so a test sees of the server's files only
// what a worker does.
func browserConfig(t *testing.T, info contract.Info) BrowserConfig {
	t.Helper()
	h := New(backend{info: info}, log.New(io.Discard, "", 0)).WithWorker(Worker{Module: []byte("\x00asm"), Exec: []byte("// go")})
	status, _, body := response(t, h, "GET", swPath, nil)
	_, rest, found := strings.Cut(body, "self.nitrovinConfig = ")
	config, _, ended := strings.Cut(rest, ";\n")
	if status != http.StatusOK || !found || !ended {
		t.Fatalf("/sw.js: %d\n%s", status, body)
	}
	c, err := ReadWorkerConfig([]byte(config))
	if err != nil {
		t.Fatalf("reading the worker's config: %v\n%s", err, config)
	}
	return c
}

func open(t *testing.T, s *fakeServer, d Disk) *Library {
	t.Helper()
	l, err := OpenLibrary(browserConfig(t, s.info).Info, s, d)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func pick(t *testing.T, names ...string) []Picked {
	var out []Picked
	for _, n := range names {
		out = append(out, Picked{FileName: n + ".jsonl", Data: fixtureFile(t, n)})
	}
	return out
}

func quiet(string) {}

// stored is the library's files as "name: fault" lines, "name" when they
// link.
func stored(l *Library) []string {
	var out []string
	for _, f := range l.Files() {
		s := f.Name
		if f.Fault != "" {
			s += ": " + f.Fault
		}
		out = append(out, s)
	}
	return out
}

// translateLines is a translation's spine and targets as lines.
func translateLines(t *testing.T, l *Library, q string) []string {
	t.Helper()
	v, err := url.ParseQuery(q)
	if err != nil {
		t.Fatal(err)
	}
	req, err := contract.ParseTranslateQuery(v)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := l.Translate(req)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	out := []string{string(tr.From.Status)}
	for _, s := range tr.Spine {
		out = append(out, refText(s.SpineRef))
	}
	for _, to := range tr.To {
		for _, e := range to.Entries {
			out = append(out, to.Vocabulary+": "+e.Entry["make"]+" "+e.Entry["model"]+e.Entry["category"])
		}
	}
	return out
}

// TestLibraryBatch: files picked together link as one batch whatever their
// order, with the server's; a batch that does not link stores nothing.
func TestLibraryBatch(t *testing.T) {
	s, d := server(t, "classics"), newDisk()
	l := open(t, s, d)
	if _, err := l.Load(pick(t, "listing", "fleet", "parts"), quiet); err != nil {
		t.Fatal(err)
	}
	if got := stored(l); !slices.Equal(got, []string{"fleet", "listing", "parts"}) {
		t.Errorf("stored %q", got)
	}
	got := translateLines(t, l, "from.vocabulary=fleet&from.entry.make=Packard&from.entry.model=Clipper&to=fleet")
	if want := []string{"mapped", "ext:classics/packard-clipper", "ext:classics/packard", "fleet: Packard Clipper"}; !slices.Equal(got, want) {
		t.Errorf("Packard Clipper through the server's classics: %q; want %q", got, want)
	}

	// Without the server's classics, fleet alone does not link.
	s2, d2 := server(t), newDisk()
	l2 := open(t, s2, d2)
	_, err := l2.Load(pick(t, "fleet"), quiet)
	if err == nil || !strings.Contains(err.Error(), `extension set "classics" is not loaded`) || !strings.Contains(err.Error(), "fleet.jsonl") {
		t.Errorf("fleet without classics: %v", err)
	}
	if len(d2.records) != 0 || len(stored(l2)) != 0 {
		t.Errorf("a refused batch stored %v", d2.records)
	}
	// A file named like the server's is refused: one name, one file.
	if _, err := l.Load(pick(t, "classics"), quiet); err == nil || !strings.Contains(err.Error(), "like a file this server loaded") {
		t.Errorf("classics again: %v", err)
	}
	// A file that does not read is refused, naming it and its line.
	bad := Picked{FileName: "bad.jsonl", Data: []byte(`{"format":1,"kind":"spine","name":"bad","version":"1"}` + "\n" + `{"id":"x","parent":"y"}`)}
	if _, err := l.Load([]Picked{bad}, quiet); err == nil || !strings.Contains(err.Error(), "bad.jsonl:2:") {
		t.Errorf("a faulty file: %v", err)
	}
	// A catalog is compiled, not loaded: refused by its header before the
	// rest is read, a line after it that does not read never reached.
	catalog, err := os.ReadFile(filepath.Join("..", "..", "testdata", "vocab", "fitment", "catalog.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{catalog, append([]byte("\n"+strings.SplitAfter(string(catalog), "\n")[0]), "not json\n"...)} {
		if _, err := l.Load([]Picked{{FileName: "catalog.jsonl", Data: data}}, quiet); err == nil || !strings.Contains(err.Error(), "catalog.jsonl is a catalog: pick it on its own") {
			t.Errorf("a catalog: %v", err)
		}
	}
	// Storage failing stores nothing and changes nothing.
	d.fail = errors.New("QuotaExceededError")
	if _, err := l.Load(pick(t, "listing"), quiet); err == nil {
		t.Errorf("a load storage refused succeeded")
	}
	d.fail = nil
	if got := stored(l); !slices.Equal(got, []string{"fleet", "listing", "parts"}) {
		t.Errorf("after refusals: stored %q", got)
	}
}

// TestLibraryColdStart: a library opened again on the same disk reads the
// stored indexes, parsing no file, and answers the same.
func TestLibraryColdStart(t *testing.T) {
	s, d := server(t, "classics"), newDisk()
	l := open(t, s, d)
	if _, err := l.Load(pick(t, "listing", "fleet", "parts"), quiet); err != nil {
		t.Fatal(err)
	}
	const q = "from.vocabulary=fleet&from.entry.make=Dodge&from.entry.model=Ram+1500&model_year=2010&to=fleet"
	want := translateLines(t, l, q)
	d.textReads = 0
	again := open(t, s, d)
	if d.textReads != 0 {
		t.Errorf("a cold start read %d files' texts; want their indexes alone", d.textReads)
	}
	if got := translateLines(t, again, q); !slices.Equal(got, want) {
		t.Errorf("cold: %q; want %q", got, want)
	}
	// Without an index (another release's was dropped), the text is
	// parsed again and its index stored.
	clear(d.indexes)
	open(t, s, d)
	if d.textReads != 3 || len(d.indexes) != 4 {
		t.Errorf("without indexes: %d texts read, %d indexes stored; want 3, 4 (the server's classics too)", d.textReads, len(d.indexes))
	}
}

// TestLibraryProfile: a profile loads into the browser beside the
// vocabularies it speaks, and a library opened again on the same disk
// reads its text again, since a profile has no stored index
// (vocab.WriteIndex), and links it as before.
func TestLibraryProfile(t *testing.T) {
	s, d := server(t, "classics", "parts"), newDisk()
	l := open(t, s, d)
	if _, err := l.Load(pick(t, "fleet", "listing", "profile/marketplace"), quiet); err != nil {
		t.Fatal(err)
	}
	want := []string{"fleet", "listing", "marketplace"}
	if got := stored(l); !slices.Equal(got, want) {
		t.Fatalf("stored %q; want %q", got, want)
	}
	sum := blake3.Sum256(fixtureFile(t, "profile/marketplace"))
	if idx := d.indexes[fmt.Sprintf("%x", sum)]; idx != nil {
		t.Errorf("the profile's stored index is %d bytes; want none", len(idx))
	}
	d.textReads = 0
	again := open(t, s, d)
	if got := stored(again); !slices.Equal(got, want) || d.textReads != 1 {
		t.Errorf("opened again: stored %q, %d texts read; want %q, the profile's text alone", got, d.textReads, want)
	}
	for _, f := range again.Files() {
		if f.Name == "marketplace" && (f.Kind != "profile" || f.Lines != 7) {
			t.Errorf("marketplace listed as %+v; want a profile of 7 lines", f)
		}
	}
}

// TestLibraryFaults: a stored file that no longer reads, or no longer
// links, is listed with its fault, left out, and can be removed.
func TestLibraryFaults(t *testing.T) {
	s, d := server(t, "classics"), newDisk()
	l := open(t, s, d)
	if _, err := l.Load(pick(t, "fleet", "listing", "parts"), quiet); err != nil {
		t.Fatal(err)
	}
	// The listing's text now fails to read, and there is no index for it.
	for b, r := range d.records {
		if r.Name == "listing" {
			d.texts[r.Blake3] = []byte(`{"format":1,"kind":"vocabulary"}`)
			delete(d.indexes, r.Blake3)
		}
		_ = b
	}
	// The server no longer loads classics, which fleet maps into.
	s2 := server(t)
	s2.files[SpinePath(s2.info)] = s.files[SpinePath(s.info)]
	l = open(t, s2, d)
	got := stored(l)
	if len(got) != 3 || !strings.Contains(got[0], `fleet: fleet.jsonl:7: /mappings/0/ext: extension set "classics" is not loaded`) || !strings.HasPrefix(got[1], "listing: ") || got[2] != "parts" {
		t.Errorf("stored %q", got)
	}
	if err := l.Remove([]string{"listing", "fleet"}, false); err != nil {
		t.Fatal(err)
	}
	if got := stored(l); !slices.Equal(got, []string{"parts"}) || len(d.records) != 1 {
		t.Errorf("after removing the faulty: %q, %d records", got, len(d.records))
	}
}

// TestLibraryRemove: removing a file others link to is refused, naming
// them, and changes nothing; with all, they go too.
func TestLibraryRemove(t *testing.T) {
	s, d := server(t), newDisk()
	l := open(t, s, d)
	if _, err := l.Load(pick(t, "classics", "fleet", "parts", "listing"), quiet); err != nil {
		t.Fatal(err)
	}
	err := l.Remove([]string{"classics"}, false)
	refusal, ok := errors.AsType[*removeRefusal](err)
	if !ok || !slices.Equal(refusal.Dependants, []string{"fleet"}) {
		t.Fatalf("removing classics: %v", err)
	}
	if got := stored(l); len(got) != 4 || len(d.records) != 4 {
		t.Errorf("a refused remove changed %q", got)
	}
	if got := translateLines(t, l, "from.vocabulary=fleet&from.entry.make=Packard&from.entry.model=Clipper&to=fleet"); got[0] != "mapped" {
		t.Errorf("after a refused remove: %q", got)
	}
	if err := l.Remove([]string{"classics"}, true); err != nil {
		t.Fatal(err)
	}
	if got := stored(l); !slices.Equal(got, []string{"listing", "parts"}) || len(d.records) != 2 {
		t.Errorf("after removing all: %q", got)
	}
	if err := l.Remove([]string{"fleet"}, false); err == nil || !strings.Contains(err.Error(), `No file named "fleet"`) {
		t.Errorf("removing what is gone: %v", err)
	}
	// Replacing a file in place keeps its name, once.
	if _, err := l.Load(pick(t, "parts"), quiet); err != nil {
		t.Fatal(err)
	}
	if got := stored(l); !slices.Equal(got, []string{"listing", "parts"}) {
		t.Errorf("after replacing parts: %q", got)
	}
}

// TestLibraryDecode: a VIN is decoded by the server; a decode of another
// data month is refused, a server that cannot be reached is said in words,
// and the server's refusal is passed through.
func TestLibraryDecode(t *testing.T) {
	s, d := server(t, "classics"), newDisk()
	l := open(t, s, d)
	if _, err := l.Load(pick(t, "fleet"), quiet); err != nil {
		t.Fatal(err)
	}
	const decode = `{"vin":"1D7RV1GT5AS123456","wmi":"1D7","check_digit_valid":true,"data_month":"%s","decoder_version":"v9","items":[` +
		`{"element_id":26,"value":"DODGE","attribute_id":"476"},{"element_id":28,"value":"Ram","attribute_id":"1938"},{"element_id":29,"value":"2010","attribute_id":"2010"},{"element_id":34,"value":"DS (1500)","attribute_id":"DS (1500)"}]}`
	s.decodes["1D7RV1GT5AS123456"] = fmt.Sprintf(decode, "2026_10")
	req := contract.TranslateRequest{From: contract.TranslateFrom{VIN: "1D7RV1GT5AS123456"}, To: []string{"fleet"}}
	tr, err := l.Translate(req)
	if err != nil {
		t.Fatal(err)
	}
	if tr.DataMonth != "2026_10" || tr.DecoderVersion != "v9" || len(tr.To[0].Entries) == 0 {
		t.Errorf("translation %+v", tr)
	}
	s.decodes["1D7RV1GT5AS123456"] = fmt.Sprintf(decode, "2026_11")
	_, err = l.Translate(req)
	if e, ok := errors.AsType[*pageError](err); !ok || e.Status != http.StatusConflict || !strings.Contains(e.Message, "data month 2026_11") {
		t.Errorf("another month: %v", err)
	}
	s.status, s.decodes["1D7RV1GT5AS123456"] = http.StatusBadRequest, `{"type":"https://nitrovin.app/problems/invalid-request","title":"Invalid request","status":400,"detail":"vin is too long","pointer":"/vin"}`
	_, err = l.Translate(req)
	if p, ok := errors.AsType[*contract.Problem](err); !ok || p.Status != 400 || p.Detail != "vin is too long" {
		t.Errorf("the server's refusal: %v", err)
	}
	s.down = true
	_, err = l.Translate(req)
	if e, ok := errors.AsType[*pageError](err); !ok || e.Status != http.StatusServiceUnavailable || !strings.Contains(e.Message, "works without it") || strings.Contains(e.Message, "Failed to fetch") {
		t.Errorf("offline: %v", err)
	}
	// A name still translates offline.
	if got := translateLines(t, l, "from.vocabulary=fleet&from.entry.make=Chevy&from.entry.model=Silverado&to=fleet"); got[0] != "mapped" {
		t.Errorf("offline name: %q", got)
	}
}

// TestBrowserPages: the worker's handler lists the merged catalog, each
// row marked by where it lives, with the drift of each file, offers EPA's
// vocabulary unless the browser holds it, and refuses a remove with
// dependants as the panel, sent to it whatever the status; the server's
// says the files need the worker.
func TestBrowserPages(t *testing.T) {
	s, d := server(t, "parts"), newDisk()
	l := open(t, s, d)
	if _, err := l.Load(pick(t, "classics", "fleet"), quiet); err != nil {
		t.Fatal(err)
	}
	var fleet string
	for _, f := range l.Files() {
		if f.Name == "fleet" {
			fleet = f.Blake3
		}
	}
	offer := &Offer{Name: "fleet", Version: "2026.12", Blake3: "ff00", Size: 956_057, URL: testAssets + "/vocab/ff00/fleet.jsonl"}
	h := NewInBrowser(l, BrowserConfig{Offer: offer}, log.New(io.Discard, "", 0))
	status, _, body := response(t, h, "GET", "/ui/files", htmx)
	for _, want := range []string{
		`<tr data-where="vpic"><th scope="row"><a href="/ui/vocabularies/vpic">vpic</a></th>` + "\n<td>spine of vehicles\n", `<dd class="version">2026_10</dd>` + "\n<dt>Kept in</dt><dd>built in</dd>",
		`<tr data-where="server"><th scope="row"><a href="/ui/vocabularies/parts">parts</a></th>` + "\n<td>spine of parts\n", `<dd class="version">2026.11</dd>` + "\n<dt>Kept in</dt><dd>this server</dd>",
		`<tr data-where="browser"><th scope="row"><a href="/ui/vocabularies/classics">classics</a></th>` + "\n<td>extension set of vehicles → vpic, ", "<dt>Kept in</dt><dd>this browser: classics.jsonl, ",
		`<td>vocabulary of vehicles: make, model → vpic, `,
		`<button type="submit">Remove<span class="visually-hidden"> fleet</span></button>`,
		`id="vocab-files"`,
		`id="load-epa" data-url="` + testAssetsAttr + `/vocab/ff00/fleet.jsonl" data-file="fleet.jsonl"`,
		"956 kB", "replaces 2026.11",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("files lack %s:\n%s", want, body)
		}
	}
	if status != 200 || strings.Contains(body, "Remove parts") {
		t.Errorf("files: %d\n%s", status, body)
	}
	offer.Blake3 = fleet
	if _, _, body := response(t, h, "GET", "/ui/files", htmx); strings.Contains(body, "load-epa") || !strings.Contains(body, "EPA 2026.12 loaded") {
		t.Errorf("files with the offer held:\n%s", body)
	}
	form := func(v string, header http.Header) (int, http.Header, string) {
		r := httptest.NewRequest("POST", "/ui/files/remove", strings.NewReader(v))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for k, vs := range header {
			r.Header[k] = vs
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Result().Header, w.Body.String()
	}
	status, hdr, body := form("name=classics", htmx)
	if status != http.StatusConflict || hdr.Get("HX-Retarget") != filesTarget || !strings.Contains(body, "classics cannot go alone: fleet link to it.") || !strings.Contains(body, `name="all" value="true"`) {
		t.Errorf("refused remove: %d %v\n%s", status, hdr, body)
	}
	status, hdr, _ = form("name=classics&all=true", nil)
	if status != http.StatusSeeOther || hdr.Get("Location") != homePath || len(l.Files()) != 0 {
		t.Errorf("remove all without htmx: %d %v, %d files", status, hdr, len(l.Files()))
	}

	srv := New(backend{info: testInfo}, log.New(io.Discard, "", 0))
	for _, m := range []string{"GET /ui/files", "POST /ui/files/remove"} {
		method, path, _ := strings.Cut(m, " ")
		status, _, body := response(t, srv, method, path, nil)
		if status != http.StatusNotFound || !strings.Contains(body, "never uploaded") {
			t.Errorf("server %s: %d\n%s", m, status, body)
		}
	}
}

// TestBrowserDrift: the panel counts each file's drift by kind, as
// /v1/info does, its examples behind a disclosure, and lists a stored file
// that faults with its fault and a Remove.
func TestBrowserDrift(t *testing.T) {
	s, d := server(t), newDisk()
	l := open(t, s, d)
	if _, err := l.Load(pick(t, "drift/classics", "drift/fleet"), quiet); err != nil {
		t.Fatal(err)
	}
	byName := map[string]StoredFile{}
	for _, f := range l.Files() {
		byName[f.Name] = f
	}
	// The browser tests qualifiers month-wide only (its spine bundle has
	// no model values, ADR 0015), and this test's month lacks lines 8 and
	// 9's Series: four qualifier findings, no model-qualifier kind.
	if c := byName["fleet"].Drift; len(c) != 3 || c[0].Kind != "make" || c[0].Count != 1 || c[1].Kind != "model" || c[1].Count != 1 || c[2].Kind != "qualifier" || c[2].Count != 4 {
		t.Errorf("fleet's drift: %+v", c)
	}
	if c := byName["classics"].Drift; len(c) != 1 || c[0].Kind != "extension" || c[0].Examples[0].Line != 2 {
		t.Errorf("classics's drift: %+v", c)
	}
	d.records["broken"] = Record{Name: "broken", FileName: "broken.jsonl", Blake3: "00", Size: 3}
	d.texts["00"] = []byte("{}\n")
	h := NewInBrowser(open(t, s, d), BrowserConfig{}, log.New(io.Discard, "", 0))
	_, _, body := response(t, h, "GET", "/ui/files", htmx)
	for _, want := range []string{
		"<details><summary>Drift: 1 make, 1 model, 4 qualifier</summary><ul><li>line 4: /mappings/0/make: vPIC make 99999 is not in data month 2026_10</li><li>line 5: /mappings/0/model: vPIC model 99999 is not in data month 2026_10</li><li>line 2: ",
		"<details><summary>Drift: 1 extension</summary>",
		`<tr data-where="browser"><th scope="row">broken</th>`,
		`<span class="error">Left out: broken.jsonl:1: `,
		`<button type="submit">Remove<span class="visually-hidden"> broken</span></button>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("files lack %s:\n%s", want, body)
		}
	}
	if strings.Contains(body, "load-epa") {
		t.Errorf("an offer, with none made:\n%s", body)
	}
}

// TestServiceWorker: /sw.js and the module only when the server has one;
// /sw.js names the release and the server's files, is never cached
// without asking, and alone allows WebAssembly.
func TestServiceWorker(t *testing.T) {
	h := New(backend{info: testInfo}, log.New(io.Discard, "", 0))
	if status, _, _ := response(t, h, "GET", "/sw.js", nil); status != 404 {
		t.Errorf("/sw.js without a module: %d", status)
	}
	if status, _, _ := response(t, h, "GET", testAssets+"/sw.wasm", nil); status != 404 {
		t.Errorf("sw.wasm without a module: %d", status)
	}
	_, _, body := response(t, h, "GET", "/", nil)
	if !strings.Contains(body, "Built without the browser translator") || strings.Contains(body, "data-worker") {
		t.Errorf("the page without a module:\n%s", body)
	}

	h.WithWorker(Worker{Module: []byte("\x00asm"), Exec: []byte("// go")})
	status, hdr, body := response(t, h, "GET", "/sw.js", nil)
	if status != 200 || hdr.Get("Cache-Control") != "no-cache" || hdr.Get("Content-Security-Policy") != workerCSP || !strings.HasPrefix(hdr.Get("Content-Type"), "text/javascript") {
		t.Errorf("/sw.js: %d %v", status, hdr)
	}
	for _, want := range []string{`"release":"` + Release(testInfo) + `"`, `"name":"fleet"`, `"blake3":"ab12"`, `importScripts(...["` + testAssets + `/wasm_exec.js","` + testAssets + `/disk.js","` + testAssets + `/worker.js"]);`} {
		if !strings.Contains(body, want) {
			t.Errorf("/sw.js lacks %s:\n%s", want, body)
		}
	}
	// With no catalog and no stock on the server, the config is these
	// bytes: what it says of a catalog costs such a server nothing.
	if want := `self.nitrovinConfig = {"assets":"` + testAssets + `","release":"` + Release(testInfo) + `","decoder_version":"` + testInfo.DecoderVersion + `","data_month":"2026_10","artifact_hash":"blake3:00ff",` +
		`"files":[{"name":"fleet","kind":"","version":"","blake3":"ab12","url":"` + testAssets + `/vocab/ab12/fleet.jsonl"},{"name":"broken","kind":"","version":"","blake3":"cd34","url":"` + testAssets + `/vocab/cd34/broken.jsonl"}],` +
		`"data_release":"https://github.com/joshuasprow/nitrovin-data/releases?q=202610"};` + "\n"; !strings.Contains(body, want) {
		t.Errorf("/sw.js with no catalog:\n%s\nwant the config\n%s", body, want)
	}
	// A server's catalog stays on the server: a licensed catalog is never
	// published, and the worker learns that there is one, so the browser
	// compiles none (ADR 0023), and what the pages read of it: its spine,
	// its vehicle vocabulary and its filed-under vocabulary (#393). Its
	// stock is never published either: the worker learns each source's
	// name and kind, which the page's fit asks the server for (#323),
	// and never its version or hash, which change with every reload
	// (ADR 0029).
	withCatalog := testInfo
	catalog := contract.VocabularyFile{Name: "parts-catalog", Kind: "catalog", Version: "1", Blake3: "cd34", Spine: "part-types", Vehicles: "fleet", FiledUnder: "part-codes"}
	yard := contract.VocabularyFile{Name: "yard-stock", Kind: "stock", Version: "2", Blake3: "ef56", StockCounts: &contract.StockCounts{Source: "yard", Rows: new(4)}}
	withCatalog.Vocabularies = append(slices.Clone(testInfo.Vocabularies), catalog, yard)
	hc := New(backend{info: withCatalog}, log.New(io.Discard, "", 0)).WithWorker(Worker{Module: []byte("\x00asm"), Exec: []byte("// go")})
	_, _, body = response(t, hc, "GET", "/sw.js", nil)
	if !strings.Contains(body, `"name":"fleet"`) || strings.Contains(body, "parts-catalog.jsonl") || strings.Contains(body, "yard-stock.jsonl") {
		t.Errorf("/sw.js with a server's catalog and stock:\n%s", body)
	}
	read := browserConfig(t, withCatalog).Info.Vocabularies
	if i := slices.IndexFunc(read, func(v contract.VocabularyFile) bool { return v.Kind == catalog.Kind }); i < 0 {
		t.Errorf("the worker's config with a server's catalog names none: %+v", read)
	} else if got := read[i]; got.Name != catalog.Name || got.Version != catalog.Version || got.Blake3 != catalog.Blake3 ||
		got.Spine != catalog.Spine || got.Vehicles != catalog.Vehicles || got.FiledUnder != catalog.FiledUnder {
		t.Errorf("the server's catalog, read back: %+v; want %+v", got, catalog)
	}
	if !slices.ContainsFunc(read, func(v contract.VocabularyFile) bool {
		return v.Name == yard.Name && v.Kind == yard.Kind && v.Version == "" && v.Blake3 == "" && v.StockCounts != nil && v.Source == "yard"
	}) {
		t.Errorf("the worker's config with a server's stock: %+v; want its name and kind, and no version or hash", read)
	}
	// The stock file read again, with other rows, is the same worker; its
	// header declaring other fields, which the page prints, is another.
	reloaded := withCatalog
	reloaded.Vocabularies = slices.Clone(withCatalog.Vocabularies)
	last := len(reloaded.Vocabularies) - 1
	reloaded.Vocabularies[last] = contract.VocabularyFile{Name: "yard-stock", Kind: "stock", Version: "3", Blake3: "0a1b", StockCounts: &contract.StockCounts{Source: "yard", Rows: new(9), AsOf: "2026-12-01"}}
	sw := func(info contract.Info) string {
		t.Helper()
		_, _, body := response(t, New(backend{info: info}, log.New(io.Discard, "", 0)).WithWorker(Worker{Module: []byte("\x00asm"), Exec: []byte("// go")}), "GET", "/sw.js", nil)
		return body
	}
	if got := sw(reloaded); got != body {
		t.Errorf("/sw.js after a stock file was read again:\n%s\nwant the worker unchanged\n%s", got, body)
	}
	reloaded.Vocabularies[last].StockCounts = &contract.StockCounts{Source: "yard", Rows: new(9), Fields: []string{"row"}}
	if got := sw(reloaded); got == body || !strings.Contains(got, `"holds":"yard","fields":["row"]`) {
		t.Errorf("/sw.js after a stock file's header declared fields:\n%s\nwant another worker, with them", got)
	}
	if status, _, body := response(t, hc, "GET", FilePath(withCatalog, catalog), nil); status != 404 || !strings.Contains(body, "publishes no catalog") {
		t.Errorf("the server's catalog's URL: %d\n%s", status, body)
	}
	if strings.Contains(CSP, "wasm-unsafe-eval") {
		t.Error("the pages' CSP allows WebAssembly")
	}
	status, hdr, body = response(t, h, "GET", testAssets+"/sw.wasm", nil)
	if status != 200 || hdr.Get("Content-Type") != "application/wasm" || hdr.Get("Cache-Control") != immutable || body != "\x00asm" {
		t.Errorf("sw.wasm: %d %v", status, hdr)
	}
	_, _, body = response(t, h, "GET", "/", nil)
	if !strings.Contains(body, `data-worker="/sw.js"`) || !strings.Contains(body, "/vocab.js") {
		t.Errorf("the page with a module:\n%s", body)
	}
	// A link naming a file this server lacks says where such a file lives.
	status, _, body = response(t, h, "GET", "/ui/vocabularies/mine", nil)
	if status != 404 || !strings.Contains(body, "open this link in the browser that holds it") {
		t.Errorf("a browser file's link on the server: %d\n%s", status, body)
	}

	// EPA's vocabulary is offered, and published among the release's
	// assets, when it is of the server's data month and the server loaded
	// no file of its name.
	epa, err := os.ReadFile(filepath.Join("..", "..", "cmd", "nitrovin-epa", "testdata", "vehicles.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	sum := blake3.Sum256(epa)
	epaURL := fmt.Sprintf("%s/vocab/%x/epa-vehicles.jsonl", testAssets, sum)
	h = New(backend{info: testInfo}, log.New(io.Discard, "", 0)).WithWorker(Worker{Module: []byte("\x00asm"), Exec: []byte("// go"), EPA: epa})
	_, _, body = response(t, h, "GET", "/sw.js", nil)
	if want := fmt.Sprintf(`"epa":{"name":"epa-vehicles","version":"2026-06-09+2026_10","blake3":"%x","size":%d,"url":"%s"}`, sum, len(epa), epaURL); !strings.Contains(body, want) {
		t.Errorf("/sw.js lacks %s:\n%s", want, body)
	}
	status, hdr, body = response(t, h, "GET", epaURL, nil)
	if status != 200 || hdr.Get("Content-Type") != "application/jsonl" || hdr.Get("Cache-Control") != immutable || body != string(epa) {
		t.Errorf("EPA's vocabulary: %d %v", status, hdr)
	}
	for name, info := range map[string]contract.Info{
		"another data month": {DecoderVersion: testInfo.DecoderVersion, DataMonth: "2026_09", ArtifactHash: testInfo.ArtifactHash},
		"a server file of its name": {DecoderVersion: testInfo.DecoderVersion, DataMonth: testInfo.DataMonth, ArtifactHash: testInfo.ArtifactHash,
			Vocabularies: []contract.VocabularyFile{{Name: "epa-vehicles", Blake3: "ab12"}}},
	} {
		h := New(backend{info: info}, log.New(io.Discard, "", 0)).WithWorker(Worker{Module: []byte("\x00asm"), Exec: []byte("// go"), EPA: epa})
		if _, _, body := response(t, h, "GET", "/sw.js", nil); strings.Contains(body, `"epa"`) {
			t.Errorf("%s: EPA offered:\n%s", name, body)
		}
	}
}

// TestLibraryServerOnly: a server-only file (#440) never reaches the
// browser. The worker's config names it without a URL, the Library never
// fetches it and leaves it out of the files it lists, its URL is a 404,
// and a file that needs it, the server's or one a visitor picks, is
// withheld with why rather than linked short.
func TestLibraryServerOnly(t *testing.T) {
	s := server(t, "classics", "fleet", "parts", "listing")
	spine := &s.info.Vocabularies[2]
	spine.Kind, spine.ServerOnly = "spine", true

	h := New(backend{info: s.info}, log.New(io.Discard, "", 0)).WithWorker(Worker{Module: []byte("\x00asm"), Exec: []byte("// go")})
	_, _, sw := response(t, h, "GET", swPath, nil)
	if !strings.Contains(sw, `"name":"parts"`) || !strings.Contains(sw, `"server_only":[{"name":"parts","kind":"spine","version":""`) || strings.Contains(sw, "parts.jsonl") {
		t.Errorf("/sw.js with a server-only spine:\n%s", sw)
	}
	if status, _, body := response(t, h, "GET", FilePath(s.info, *spine), nil); status != 404 || !strings.Contains(body, "server-only") {
		t.Errorf("the server-only file's URL: %d\n%s", status, body)
	}

	l := open(t, s, newDisk())
	if slices.ContainsFunc(s.gets, func(p string) bool { return strings.HasSuffix(p, "/parts.jsonl") }) {
		t.Errorf("the browser fetched the server-only file: %q", s.gets)
	}
	if got := l.ServerOnly(); len(got) != 1 || got[0].Name != "parts" {
		t.Errorf("ServerOnly: %+v", got)
	}
	var served []string
	for _, f := range l.Server() {
		served = append(served, f.Name+": "+f.Fault)
	}
	if len(served) != 3 || served[1] != "fleet: " || !strings.HasPrefix(served[2], "listing: ") || !strings.Contains(served[2], `"parts", which this nitrovin keeps on its server (server-only)`) {
		t.Errorf("the server's files in the browser: %q", served)
	}
	if slices.ContainsFunc(l.Info().Vocabularies, func(v contract.VocabularyFile) bool { return v.Name == "parts" }) {
		t.Errorf("the browser's info names the server-only file: %+v", l.Info().Vocabularies)
	}

	s = server(t, "classics", "fleet", "parts")
	s.info.Vocabularies[2].Kind, s.info.Vocabularies[2].ServerOnly = "spine", true
	l = open(t, s, newDisk())
	if _, err := l.Load(pick(t, "listing"), quiet); err == nil || !strings.Contains(err.Error(), "server-only") {
		t.Errorf("picking a vocabulary on the server-only spine: %v", err)
	}
	if got := stored(l); len(got) != 0 {
		t.Errorf("stored after the refusal: %q", got)
	}

	// A vehicle vocabulary mapping onto a server-only extension set is
	// withheld too, and a catalog on a server-only spine is not compiled.
	s = server(t, "classics", "fleet")
	s.info.Vocabularies[0].Kind, s.info.Vocabularies[0].ServerOnly = "extension-set", true
	s.info.Vocabularies = append(s.info.Vocabularies, contract.VocabularyFile{Name: "part-types", Kind: "spine", Version: "1", ServerOnly: true})
	l = open(t, s, newDisk())
	if got := l.Server(); len(got) != 1 || got[0].Name != "fleet" || !strings.Contains(got[0].Fault, `extension-set "classics", which this nitrovin keeps on its server (server-only)`) {
		t.Errorf("fleet beside a server-only classics: %+v", got)
	}
	catalog, err := os.ReadFile(fitmentPath("catalog"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Compile(bytes.NewReader(catalog), "catalog.jsonl", int64(len(catalog)), vocab.DirScratch(t.TempDir()), quiet); err == nil || !strings.Contains(err.Error(), `spine "part-types", which this nitrovin keeps on its server (server-only)`) {
		t.Errorf("compiling a catalog on a server-only spine: %v", err)
	}

	// The server's catalog on a server-only spine is never asked about
	// part type by part type: that would page the spine out.
	s = server(t, "classics", "fleet")
	s.info.Vocabularies = append(s.info.Vocabularies,
		contract.VocabularyFile{Name: "part-types", Kind: "spine", Version: "1", ServerOnly: true},
		contract.VocabularyFile{Name: "parts-catalog", Kind: "catalog", Version: "1", Blake3: "cd34", Spine: "part-types", Vehicles: "vpic"})
	l = open(t, s, newDisk())
	asked := len(s.gets)
	if _, known := l.ServerCatalogTypes([]string{"engine", "mirror"}); known || len(s.gets) != asked {
		t.Errorf("ServerCatalogTypes on a server-only spine: known %v, asked %q", known, s.gets[asked:])
	}
}

// TestLibraryServerOnlyCatalog: a server-only catalog (#443). The
// server's keeps its mark through the worker's config, and the browser
// asks the server nothing of its part types. A visitor's own catalog on
// their own server-only filed-under vocabulary is server-only in the
// browser's info, its list refused; part mode searches and the fit card
// offers no way to its lines.
func TestLibraryServerOnlyCatalog(t *testing.T) {
	s := server(t, "classics", "fleet")
	s.info.Vocabularies = append(s.info.Vocabularies, contract.VocabularyFile{Name: "parts-catalog", Kind: "catalog", Version: "1", Blake3: "cd34", Spine: "part-types", Vehicles: "vpic", ServerOnly: true})
	info := browserConfig(t, s.info).Info
	if i := slices.IndexFunc(info.Vocabularies, func(v contract.VocabularyFile) bool { return v.Name == "parts-catalog" }); i < 0 || !info.Vocabularies[i].ServerOnly {
		t.Errorf("the worker's config lost the catalog's mark: %+v", info.Vocabularies)
	}
	l := open(t, s, newDisk())
	asked := len(s.gets)
	if _, known := l.ServerCatalogTypes([]string{"engine", "mirror"}); !l.ServerCatalog().ServerOnly || known || len(s.gets) != asked {
		t.Errorf("ServerCatalogTypes on a server-only catalog: known %v, asked %q", known, s.gets[asked:])
	}

	ds := newDecoderServer(t, embedded(t))
	l = openWith(t, ds, newDisk())
	head, rest, _ := strings.Cut(string(fitmentFile(t, "part-codes")), "\n")
	codes := []byte(strings.TrimSuffix(head, "}") + `,"server_only":true}` + "\n" + rest)
	if _, err := l.Load([]Picked{
		{FileName: "part-types.jsonl", Data: fitmentFile(t, "part-types")},
		{FileName: "catalog-models.jsonl", Data: fitmentFile(t, "catalog-models")},
		{FileName: "part-codes.jsonl", Data: codes},
	}, quiet); err != nil {
		t.Fatal(err)
	}
	if _, err := compileFixture(t, l, fitmentFile(t, "catalog")); err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(l.Info().Vocabularies, func(v contract.VocabularyFile) bool { return v.Kind == "catalog" }); i < 0 || !l.Info().Vocabularies[i].ServerOnly {
		t.Errorf("the browser's catalog on a server-only filed-under vocabulary is not server-only: %+v", l.Info().Vocabularies)
	}
	if _, err := l.List(contract.ListRequest{Of: "parts-catalog"}); err == nil || !strings.Contains(err.Error(), "server-only") {
		t.Errorf("listing the browser's server-only catalog: %v", err)
	}
	h := NewInBrowser(l, BrowserConfig{Info: l.Info()}, log.New(io.Discard, "", 0))
	if status, _, body := response(t, h, "GET", "/?from.fitment.number=", nil); status != 200 || !strings.Contains(body, `name="part.find"`) {
		t.Errorf("part mode over a server-only catalog: %d, no search\n%s", status, body)
	}
	if s := fitSection(t, h, "/?from.vin=1HGCM82633A004352"); !strings.Contains(s, "parts-catalog has no") || strings.Contains(s, "/ui/vocabularies/parts-catalog") {
		t.Errorf("the fit card of a vehicle the server-only catalog lacks:\n%s", s)
	}
}
