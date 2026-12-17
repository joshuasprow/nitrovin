package ui

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/stock"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// A Library is the files the browser's Service Worker translates with
// (ADR 0013): the server's, which it links from their published URLs
// (FilePath), and the browser's own, kept in IndexedDB (a Disk) and never
// sent anywhere. It answers the vocabulary pages as the server does, through
// the same core (contract.Translator over a vocab.Set) beside the release's
// spine bundle; a VIN is decoded by the server's /v1/decode. It holds no
// JavaScript, so its rules are tested where Go runs: cmd/nitrovin-sw gives
// it the browser's Disk and fetch.
//
// Each stored file keeps its parsed index (vocab.WriteIndex) beside its
// text, keyed by its blake3 and the release, so a cold start reads indexes
// and parses nothing. A stored file this release cannot read, or that no
// longer links, is listed with its fault and left out. Picking several
// files loads them as one batch: it links, replacing stored files of the
// same names, or nothing changes. Removing a file others link to is
// refused, naming them, unless all of them go. A change is stored before
// the Library takes it, so what it answers from is always what IndexedDB
// holds.
//
// The browser may also hold one catalog (ADR 0023), compiled here from
// its JSON Lines (Compile) and read in place from IndexedDB, linked with
// the rest and answering fit (Fit). A stored catalog this release cannot
// open, or whose spine or vehicle vocabulary is no longer the file it was
// compiled against, is listed with the reason and "pick the source again
// to recompile"; it is never compiled again behind the visitor's back.
//
// And it may hold stock files (stock.go), which fit lists as the server
// does: a shelf beside its own catalog, a yard whose VINs the server
// decodes once, as it loads.
type Library struct {
	info   contract.Info
	month  *vocab.Bundle
	disk   Disk
	remote Remote
	// serverCatalog is the server's catalog as its worker config names it
	// (ReadWorkerConfig): its name, version, blake3, spine, vehicle
	// vocabulary and filed-under vocabulary, as /v1/info lists them, and
	// nothing else of it. A zero Name when the server has none: one
	// catalog per nitrovin (ADR 0023), so the browser then compiles none.
	serverCatalog contract.VocabularyFile
	// serverStock are the server's stock sources as its worker config
	// names them, never published: the page's fit asks the server for
	// their stock while the server holds the catalog (ADR 0019).
	serverStock []contract.VocabularyFile
	// serverTypes are whether the server's catalog has a fitment of each
	// part type asked about, by id, each asked of the server once
	// (ServerCatalogTypes): the server's catalog does not change while
	// the worker runs.
	serverTypes sync.Map
	// serverOnly are the server's files its headers mark server-only
	// (#440), as its worker config names them: never fetched, and a file
	// that needs one does not link here.
	serverOnly []contract.VocabularyFile
	now        func() time.Time
	// opened is how long each step of opening took, as Server-Timing
	// metrics: what a cold start costs.
	opened string
	// indexRead and indexParse are the time opening spent getting stored
	// indexes and reading them.
	indexRead, indexParse time.Duration

	// fitTook is how long the last Fit took, for FitTook.
	fitTook atomic.Int64

	// mu serializes changes; state is what the pages answer from.
	mu    sync.Mutex
	state atomic.Pointer[shelf]

	// shelfDrift is each shelf's drift, by its blake3, as measured
	// against a catalog (stockDriftOf), kept in its stored index too.
	driftMu    sync.Mutex
	shelfDrift map[string]*stockDrift
}

// Disk is the browser's IndexedDB, as the worker's script keeps it:
// stored files' records and texts, and their indexes of this release.
type Disk interface {
	// Records are the stored files.
	Records() ([]Record, error)
	// Index is the index of the file with blake3 hash, stored by this
	// release; nil when there is none.
	Index(blake3 string) ([]byte, error)
	PutIndex(blake3 string, index []byte) error
	// Text is a stored file's bytes.
	Text(blake3 string) ([]byte, error)
	// Change stores put (replacing records of the same names) and drops
	// the records named remove, in one transaction: all of it, or none.
	Change(put []Stored, remove []string) error

	// Catalog is the browser's compiled catalog (ADR 0023): its record and
	// its bytes, read in place; ok is false when it holds none.
	Catalog() (rec Record, r io.ReaderAt, ok bool, err error)
	// NewCatalog starts storing a compiled catalog: nothing written to it
	// is the browser's catalog until it is committed, and a catalog the
	// browser holds stays until then.
	NewCatalog() (CatalogWriter, error)
	// RemoveCatalog drops the browser's catalog.
	RemoveCatalog() error
	// InventoryDisk keeps a visitor's inventory files (#429).
	InventoryDisk
}

// CatalogWriter is a compiled catalog being stored (Disk.NewCatalog):
// written front to back, never held whole.
type CatalogWriter interface {
	io.Writer
	// Written ends writing: what was written, read in place.
	Written() (io.ReaderAt, error)
	// Commit makes what was written the browser's catalog, recorded as
	// rec.
	Commit(rec Record) error
	// Abort drops what was written, when it is not to be committed.
	Abort() error
}

// Remote is the server, from the browser: a GET of path on its origin,
// and a POST of body (JSON) to path, which only POST /v1/decode uses: a
// yard file's VINs, decoded when it loads.
type Remote interface {
	Get(path string) (status int, body []byte, err error)
	Post(path string, body []byte) (status int, answer []byte, err error)
}

// Record is one stored file: its name (the header's), the name of the file
// it was picked as, its blake3 in hex, its size and when it was stored.
type Record struct {
	Name     string    `json:"name"`
	FileName string    `json:"file_name"`
	Blake3   string    `json:"blake3"`
	Size     int       `json:"size"`
	Stored   time.Time `json:"stored"`
}

// Stored is a file to store: its record, text and index.
type Stored struct {
	Record
	Text, Index []byte
}

// Picked is a file the visitor picked to load: its name and bytes.
type Picked struct {
	FileName string
	Data     []byte
}

// StoredFile is a file as the pages list it: its record (the browser's
// files alone have one), what it holds, why it is left out ("" when it
// links), and where it drifts from the release's data month.
type StoredFile struct {
	Record
	Kind, Version, Fault string
	// Lines are its entries, extensions, spine entries or stock rows.
	Lines int
	// Drift counts its drift by kind, as /v1/info does; empty for a file
	// left out.
	Drift []contract.DriftCount
	// Catalog marks the browser's compiled catalog, Fitments its count
	// of fitments, Skipped the drift kinds its compile could not measure
	// (ADR 0023: model-years, model-qualifier in a browser), and Source
	// the blake3 in hex of the JSON Lines it was compiled from.
	Catalog  bool
	Fitments int
	Skipped  []string
	Source   string
	// Holds is a stock file's shelf or yard, and StockCatalog a shelf's
	// catalog.
	Holds, StockCatalog string
}

// shelf is the files at one moment, the set the linked ones make, and
// the stock sources of its stock files, in the set's order.
type shelf struct {
	server, browser []*held
	set             *vocab.Set
	stock           []stock.Source
	// drift is the linked files' drift, measured once, when a page first
	// shows it: a translation never needs it.
	driftOnce sync.Once
	drift     []vocab.Finding
}

// held is one file: the server's or the browser's, read (file) or not,
// and why it is left out (fault). catalog marks the browser's compiled
// catalog, which IndexedDB keeps apart from the other files. decodes are a
// yard file's VINs as the server decoded them, kept with its index.
type held struct {
	name    string
	server  bool
	catalog bool
	rec     Record
	file    *vocab.File
	fault   string
	decodes map[string]*vinDecode
}

// OpenLibrary opens the browser's files beside the server whose release
// info names: the release's spine bundle and the server's files, from
// remote, and the stored files, from disk. A stored file is read from its
// index when this release stored one, else parsed again and its index
// stored; the stored catalog is opened in place (vocab.OpenCompiled). The
// server's catalog and stock, which info lists too, are not read: the
// catalog only stops the browser compiling one, and the page's fit asks
// the server for both. The error is a Library that cannot answer at
// all: no spine bundle, or a stored list it cannot read.
func OpenLibrary(info contract.Info, remote Remote, disk Disk) (*Library, error) {
	var timings []string
	step := time.Now()
	took := func(name string) {
		timings = append(timings, fmt.Sprintf("%s;dur=%.1f", name, float64(time.Since(step).Microseconds())/1000))
		step = time.Now()
	}
	status, body, err := remote.Get(SpinePath(info))
	if err == nil && status != http.StatusOK {
		err = fmt.Errorf("HTTP %d", status)
	}
	if err != nil {
		return nil, fmt.Errorf("fetching the spine bundle %s: %w", SpinePath(info), err)
	}
	month, err := vocab.ReadBundle(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	took("spine")
	if month.Name() != info.DataMonth {
		return nil, fmt.Errorf("the spine bundle is of data month %s, the release's %s", month.Name(), info.DataMonth)
	}
	l := &Library{info: info, month: month, disk: disk, remote: remote, now: time.Now, shelfDrift: map[string]*stockDrift{}}
	s := &shelf{}
	for _, v := range info.Vocabularies {
		switch v.Kind {
		case string(vocab.KindCatalog):
			l.serverCatalog = v
			continue
		case string(vocab.KindStock):
			l.serverStock = append(l.serverStock, v)
			continue
		}
		if v.ServerOnly {
			l.serverOnly = append(l.serverOnly, v)
			continue
		}
		h := &held{name: v.Name, server: true}
		h.file, _, err = l.read(v.Blake3, serverPath(v.Name), func() ([]byte, error) {
			status, body, err := remote.Get(FilePath(info, v))
			if err == nil && status != http.StatusOK {
				err = fmt.Errorf("HTTP %d from %s", status, FilePath(info, v))
			}
			return body, err
		})
		if err != nil {
			h.fault = err.Error()
		}
		s.server = append(s.server, h)
	}
	took("server-files")
	records, err := disk.Records()
	if err != nil {
		return nil, fmt.Errorf("reading the stored files: %w", err)
	}
	for _, rec := range records {
		h := &held{name: rec.Name, rec: rec}
		var kept stockStored
		h.file, kept, err = l.read(rec.Blake3, browserPath(rec.FileName, rec.Name), func() ([]byte, error) { return disk.Text(rec.Blake3) })
		h.decodes = kept.Decodes
		if kept.Drift != nil {
			l.shelfDrift[rec.Blake3] = kept.Drift
		}
		if err != nil {
			h.fault = err.Error()
		} else if h.file.Name != rec.Name {
			h.file, h.fault = nil, fmt.Sprintf("its header names it %q now", h.file.Name)
		}
		s.browser = append(s.browser, h)
	}
	slices.SortFunc(s.browser, func(a, b *held) int { return strings.Compare(a.name, b.name) })
	took("stored-files")
	rec, r, ok, err := disk.Catalog()
	if err != nil {
		return nil, fmt.Errorf("reading the stored catalog: %w", err)
	}
	if ok {
		h := openCatalog(rec, r)
		// A server that gained a catalog since answers fit: one catalog
		// per nitrovin, and one answer to one link (ADR 0023).
		if l.serverCatalog.Name != "" {
			h.file, h.fault = nil, fmt.Sprintf("this server has a catalog now, %s; one catalog per nitrovin, so fit answers from the server's. Remove this browser's.", l.serverCatalog.Name)
		}
		s.browser = append(s.browser, h)
		slices.SortFunc(s.browser, func(a, b *held) int { return strings.Compare(a.name, b.name) })
	}
	took("catalog")
	timings = append(timings, fmt.Sprintf("index-get;dur=%.1f, index-read;dur=%.1f",
		float64(l.indexRead.Microseconds())/1000, float64(l.indexParse.Microseconds())/1000))
	set, dropped, err := l.link(s.all(), nil)
	if err != nil {
		return nil, err
	}
	for _, h := range s.all() {
		if why, ok := dropped[h]; ok {
			h.fault = why
		}
	}
	s.use(set)
	took("link")
	l.opened = strings.Join(timings, ", ")
	l.state.Store(s)
	return l, nil
}

// serverPath and browserPath are the names a file's faults carry: the
// server's by its name, the browser's by the file it was picked as and,
// when that is not "<name>.jsonl", its name, so no two are alike.
func serverPath(name string) string { return name + ".jsonl on the server" }

func browserPath(fileName, name string) string {
	if fileName == name+".jsonl" {
		return fileName
	}
	return fileName + " (" + name + ")"
}

// read is the file with hash blake3, and what a stock file's index keeps
// beside it: from its stored index, else parsed from text's bytes, a
// yard's VINs decoded by the server, its index then stored (a profile has
// none, so its text is read at every open). A yard whose
// VINs cannot be decoded now (the server is out of reach) is an error,
// its index not stored, so the next open tries again.
func (l *Library) read(blake3, path string, text func() ([]byte, error)) (*vocab.File, stockStored, error) {
	t0 := time.Now()
	idx, err := l.disk.Index(blake3)
	t1 := time.Now()
	l.indexRead += t1.Sub(t0)
	if err == nil && idx != nil {
		f, kept, err := readStoredIndex(idx)
		l.indexParse += time.Since(t1)
		if err == nil && hex.EncodeToString(f.Hash[:]) == blake3 && f.Path == path {
			return f, kept, nil
		}
	}
	data, err := text()
	if err != nil {
		return nil, stockStored{}, err
	}
	f, err := vocab.Read(path, bytes.NewReader(data))
	if err != nil {
		return nil, stockStored{}, errors.New(faultText(err))
	}
	if got := hex.EncodeToString(f.Hash[:]); got != blake3 {
		return nil, stockStored{}, fmt.Errorf("its bytes changed: blake3 %s, not %s", got, blake3)
	}
	data = nil // the File holds none of it: a collection may take it while the yard decodes
	decodes, err := l.decodeYard(f, func(string) {})
	if err != nil {
		return nil, stockStored{}, err
	}
	kept := stockStored{Decodes: decodes}
	written, err := storedIndex(f, kept)
	if err != nil {
		return nil, stockStored{}, err
	}
	if written == nil {
		return f, kept, nil
	}
	if err := l.disk.PutIndex(blake3, written); err != nil {
		return nil, stockStored{}, fmt.Errorf("storing its index: %w", err)
	}
	return f, kept, nil
}

// faultText is a load's error in words: its first faults, and how many
// more there are.
func faultText(err error) string {
	faults, ok := errors.AsType[vocab.Faults](err)
	if !ok {
		return err.Error()
	}
	const shown = 3
	var b strings.Builder
	for i, f := range faults[:min(shown, len(faults))] {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(f.String())
	}
	if n := len(faults) - shown; n > 0 {
		fmt.Fprintf(&b, "; and %d more", n)
	}
	return b.String()
}

func (s *shelf) all() []*held { return append(slices.Clone(s.server), s.browser...) }

// linked reports whether h is in the shelf's set.
func (h *held) linked() bool { return h.file != nil && h.fault == "" }

// linkedServer are s's server files that link.
func (s *shelf) linkedServer() []*held {
	return slices.DeleteFunc(slices.Clone(s.server), func(h *held) bool { return !h.linked() })
}

// link makes the set of the files of hs that read, leaving out those that
// do not link (Link's faults), each with its fault, until the rest link.
// A compiled catalog whose spine or vehicle vocabulary is another file
// than it was compiled against is left out too (changedLinks). A file of
// required that does not link refuses: the error says why.
func (l *Library) link(hs, required []*held) (*vocab.Set, map[*held]string, error) {
	dropped := map[*held]string{}
	for {
		var files []*vocab.File
		byPath := map[string]*held{}
		for _, h := range hs {
			if _, out := dropped[h]; h.file != nil && !out {
				files = append(files, h.file)
				byPath[h.file.Path] = h
			}
		}
		changed := false
		for _, f := range files {
			why := changedLinks(f, files)
			if why == "" {
				why = l.needsServerOnly(f, files)
			}
			if why == "" {
				continue
			}
			h := byPath[f.Path]
			if slices.Contains(required, h) {
				return nil, dropped, &pageError{Status: http.StatusConflict, Message: f.Path + ": " + why}
			}
			dropped[h], changed = why, true
		}
		if changed {
			continue
		}
		set, err := vocab.NewSet(l.month, files)
		if err == nil {
			return set, dropped, nil
		}
		faults, ok := errors.AsType[vocab.Faults](err)
		if !ok {
			return nil, nil, err
		}
		var refused []string
		for _, f := range faults {
			h := byPath[f.File]
			switch {
			case h == nil:
				return nil, nil, err
			case slices.Contains(required, h):
				refused = append(refused, f.String())
			case dropped[h] == "":
				dropped[h] = f.String()
			}
		}
		if len(refused) > 0 {
			return nil, dropped, &pageError{Status: http.StatusConflict, Message: strings.Join(refused, "; ")}
		}
	}
}

// Opened is how long each step of opening the Library took, as
// Server-Timing metrics: spine, server-files, stored-files, link.
func (l *Library) Opened() string { return l.opened }

// Info is the server's /v1/info as the worker was given it, its release
// and files, but for the catalog and stock: the browser's catalog, when it
// holds one that links, and its stock files that link, as /v1/info lists
// them, each with its drift; never the server's catalog, which the
// browser does not read (the page's fit asks the server's /v1/fit while
// it has one, pageFit), nor its stock, which it does not publish.
func (l *Library) Info() contract.Info { return l.infoWith(true) }

// LoadInfo is Info without the drift, which the pages but the files'
// panel never show: the page never waits on measuring it.
func (l *Library) LoadInfo() contract.Info { return l.infoWith(false) }

// infoWith is Info, its drift measured when drift is set.
func (l *Library) infoWith(drift bool) contract.Info {
	info := l.info
	info.Vocabularies = slices.DeleteFunc(slices.Clone(info.Vocabularies), func(v contract.VocabularyFile) bool {
		return v.Kind == string(vocab.KindCatalog) || v.Kind == string(vocab.KindStock) || v.ServerOnly
	})
	s := l.state.Load()
	for _, h := range s.browser {
		if !h.linked() {
			continue
		}
		var v contract.VocabularyFile
		switch {
		case h.catalog:
			v = catalogFile(h, s.set)
			if v.Compiled != nil {
				v.Compiled.DriftMonthDiffers = v.Compiled.DriftMonth != info.DataMonth
			}
		case h.file.Kind == vocab.KindStock:
			v = stockFile(h)
		default:
			continue
		}
		if drift {
			v.Drift = contract.DriftCounts(h.file.Path, l.drift(s))
		}
		info.Vocabularies = append(info.Vocabularies, v)
	}
	return info
}

// ServerCatalog is the server's catalog as its worker config names it:
// its name, its spine, its vehicle vocabulary and its filed-under
// vocabulary; a zero Name when it has none.
func (l *Library) ServerCatalog() contract.VocabularyFile { return l.serverCatalog }

// serverTypeAsks is how many part types ServerCatalogTypes asks the
// server about at once.
const serverTypeAsks = 8

// ServerCatalogTypes reports, for each part type in ids, whether the
// server's catalog has a fitment of it: a one-line page of the catalog's
// lines of the type, asked of the server once per type and at most
// serverTypeAsks at a time. Known is false when any ask failed; a failed
// ask is not kept, so a later page asks again. It asks nothing, and
// knows nothing, while the catalog's spine is server-only (#440): one
// ask per type would page the spine out; nor while the catalog is
// (#443), whose lines the server refuses to list.
func (l *Library) ServerCatalogTypes(ids []string) (has map[string]bool, known bool) {
	if l.serverCatalog.ServerOnly || slices.ContainsFunc(l.serverOnly, func(v contract.VocabularyFile) bool { return v.Name == l.serverCatalog.Spine }) {
		return nil, false
	}
	var (
		wg     sync.WaitGroup
		failed atomic.Bool
		slots  = make(chan struct{}, serverTypeAsks)
	)
	for _, id := range ids {
		if _, ok := l.serverTypes.Load(id); ok {
			continue
		}
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			has, ok := l.askServerType(id)
			if !ok {
				failed.Store(true)
				return
			}
			l.serverTypes.Store(id, has)
		}()
	}
	wg.Wait()
	if failed.Load() {
		return nil, false
	}
	has = make(map[string]bool, len(ids))
	for _, id := range ids {
		v, _ := l.serverTypes.Load(id)
		has[id] = v.(bool)
	}
	return has, true
}

// askServerType asks the server whether its catalog has a fitment of
// part type id; ok is false when it gave no answer.
func (l *Library) askServerType(id string) (has, ok bool) {
	q := url.Values{"where.type": {id}, "limit": {"1"}}
	status, body, err := l.remote.Get("/v1/vocabularies/" + url.PathEscape(l.serverCatalog.Name) + "/entries?" + q.Encode())
	if err != nil || status != http.StatusOK {
		return false, false
	}
	var page struct {
		Entries []json.RawMessage `json:"entries"`
	}
	if json.Unmarshal(body, &page) != nil {
		return false, false
	}
	return len(page.Entries) > 0, true
}

// ServerStock are the server's stock sources, each its name and kind.
func (l *Library) ServerStock() []contract.VocabularyFile { return l.serverStock }

// ServerOnly are the server's server-only files (#440), each its name,
// kind and version: the browser holds none of them.
func (l *Library) ServerOnly() []contract.VocabularyFile { return l.serverOnly }

// needsServerOnly is why f cannot link in this browser: a file it maps
// onto or names is one the server keeps to itself (#440) and no file of
// that name is among files. Those are its spine; a catalog's vehicle and
// filed-under vocabularies, compiled or not; a profile's vocabularies;
// and the extension sets its mappings or extensions name (ext:<set>/…).
// "" when it needs none. Such a file is withheld, the server's as the
// browser opens and a picked one refused, rather than linked short.
func (l *Library) needsServerOnly(f *vocab.File, files []*vocab.File) string {
	if len(l.serverOnly) == 0 {
		return ""
	}
	names := []string{f.Spine, f.Vehicles, f.FiledUnder}
	if f.Profile != nil {
		names = append(names, f.Profile.Vehicles.Name, f.Profile.Parts.Name)
	}
	sets := map[string]bool{}
	for i := range f.Entries {
		for _, m := range f.Entries[i].Mappings {
			if s := extSet(m.Ext); s != "" {
				sets[s] = true
			}
		}
	}
	for _, x := range f.Extensions {
		if s := extSet(x.MakeExt); s != "" && s != f.Name {
			sets[s] = true
		}
	}
	for _, s := range slices.Sorted(maps.Keys(sets)) {
		names = append(names, s)
	}
	return l.serverOnlyAmong(names, files)
}

// extSet is the extension set an extension reference (ext:<set>/<id>)
// names, "" for none.
func extSet(ref string) string {
	rest, ok := strings.CutPrefix(ref, "ext:")
	if !ok {
		return ""
	}
	set, _, _ := strings.Cut(rest, "/")
	return set
}

// serverOnlyAmong is why a file naming names cannot load in this
// browser: the first of them that is a server-only file of the server's
// (#440) with no file of its name among files; "" for none.
func (l *Library) serverOnlyAmong(names []string, files []*vocab.File) string {
	for _, n := range names {
		if n == "" || slices.ContainsFunc(files, func(g *vocab.File) bool { return g.Name == n }) {
			continue
		}
		if i := slices.IndexFunc(l.serverOnly, func(v contract.VocabularyFile) bool { return v.Name == n }); i >= 0 {
			return fmt.Sprintf("it needs %s %q, which this nitrovin keeps on its server (server-only), so it does not load in a browser: the server's pages answer with both.", l.serverOnly[i].Kind, n)
		}
	}
	return ""
}

// Month is the data month of the release's spine bundle.
func (l *Library) Month() string { return l.month.Name() }

// Files are the stored files, by name.
func (l *Library) Files() []StoredFile {
	s := l.state.Load()
	return l.list(s, s.browser)
}

// Server are the server's files, as it publishes them, each with what
// it holds or the fault that left it out.
func (l *Library) Server() []StoredFile {
	s := l.state.Load()
	return l.list(s, s.server)
}

// list is hs, files of s, as the pages list them.
func (l *Library) list(s *shelf, hs []*held) []StoredFile {
	out := make([]StoredFile, len(hs))
	for i, h := range hs {
		out[i] = StoredFile{Record: h.rec, Fault: h.fault, Catalog: h.catalog}
		out[i].Name = h.name
		if f := h.file; f != nil {
			out[i].Kind, out[i].Version = string(f.Kind), f.Version
			out[i].Lines = len(f.Entries) + len(f.Extensions) + len(f.SpineEntries) + len(f.Stock)
			if f.Kind == vocab.KindProfile {
				out[i].Lines += len(f.Profile.Rules)
			}
			out[i].Holds, out[i].StockCatalog = string(f.Holds), f.StockCatalog
			if c := f.Catalog(); c != nil {
				out[i].Fitments = c.Info().Fitments
			}
			if cc := f.Compiled(); cc != nil {
				for _, k := range cc.Skipped {
					out[i].Skipped = append(out[i].Skipped, string(k))
				}
				out[i].Source = hex.EncodeToString(cc.SourceHash[:])
			}
		}
		if h.catalog && h.fault != "" && l.serverCatalog.Name == "" {
			out[i].Fault += " " + recompile
		}
		if h.linked() {
			out[i].Drift = contract.DriftCounts(h.file.Path, l.drift(s))
		}
	}
	return out
}

// drift is the drift of s's linked files from the release's data month,
// measured on first use: a stock file's by stockDriftOf, which keeps a
// shelf's against its catalog, the rest's from memory.
func (l *Library) drift(s *shelf) []vocab.Finding {
	s.driftOnce.Do(func() {
		var files []*vocab.File
		var stocks []*held
		var cat *held
		for _, h := range s.all() {
			switch {
			case !h.linked():
			case h.file.Kind == vocab.KindStock:
				stocks = append(stocks, h)
			default:
				files = append(files, h.file)
				if h.catalog {
					cat = h
				}
			}
		}
		s.drift = vocab.Drift(l.month, files)
		for _, h := range stocks {
			s.drift = append(s.drift, l.stockDriftOf(h, cat)...)
		}
	})
	return s.drift
}

// translator is the core over s's set.
func (l *Library) translator(s *shelf) contract.Translator {
	return contract.Translator{Set: s.set, DataMonth: l.month.Name(), DecoderVersion: l.info.DecoderVersion}
}

// Translate answers as /v1/translate does, a VIN decoded by the server's
// /v1/decode: refused when the server's data month is not the release's
// (a newer server: the worker updates once its pages close), and in words
// when the server cannot be reached.
func (l *Library) Translate(req contract.TranslateRequest) (contract.Translation, error) {
	return l.translate(req, nil)
}

// translate is Translate, a VIN's decode dec when it is not nil: the one
// the page decoded already (decodeVIN), which is not asked for again.
func (l *Library) translate(req contract.TranslateRequest, dec *contract.VINDecode) (contract.Translation, error) {
	t := l.translator(l.state.Load())
	var decodeErr error
	t.Decode = func(vin string, year contract.Null[int32], now time.Time) (contract.VINDecode, error) {
		if dec != nil {
			return *dec, nil
		}
		d, _, err := l.decode(vin, year, now)
		decodeErr = err
		return d, err
	}
	tr, err := t.Translate(req)
	if err != nil && decodeErr != nil {
		return tr, decodeErr
	}
	return tr, err
}

// Fit answers as /v1/fit does, from the catalog the browser holds (none
// answers no-catalog), a VIN decoded by the server's /v1/decode as for
// Translate.
func (l *Library) Fit(ctx context.Context, req contract.FitRequest) (contract.Fit, error) {
	return l.fit(ctx, req, nil)
}

// pageFit is the page's fit (fit.go): Fit over dec, the VIN's decode the
// page has already, when it is not nil; or, while the server holds the
// catalog (one catalog per nitrovin, ADR 0023), the server's own
// /v1/fit, as the browser does not read it, with raw its body.
func (l *Library) pageFit(ctx context.Context, req contract.FitRequest, dec *contract.VINDecode) (fit contract.Fit, raw []byte, err error) {
	if l.serverCatalog.Name != "" {
		return l.serverFit(req)
	}
	fit, err = l.fit(ctx, req, dec)
	return fit, nil, err
}

// fit is Fit, a VIN's decode dec when it is not nil, which is not asked
// for again.
func (l *Library) fit(ctx context.Context, req contract.FitRequest, dec *contract.VINDecode) (contract.Fit, error) {
	start := time.Now()
	// A Fit within the clock's resolution (a millisecond, in some
	// browsers) still counts: at least a nanosecond.
	defer func() { l.fitTook.Store(int64(max(time.Since(start), time.Nanosecond))) }()
	f := l.fitter(l.state.Load())
	var decodeErr error
	f.Decode = func(vin string, year contract.Null[int32], now time.Time) (contract.VINDecode, error) {
		if dec != nil {
			return *dec, nil
		}
		d, _, err := l.decode(vin, year, now)
		decodeErr = err
		return d, err
	}
	fit, err := f.Fit(ctx, req)
	if err != nil && decodeErr != nil {
		return fit, decodeErr
	}
	return fit, err
}

// serverFit is req answered by the server's GET /v1/fit, and the body it
// came in: the page's requests alone, from a VIN, with a part type of the
// catalog's spine and a page, or from a fitment key, with the vehicle
// vocabularies to name its vehicles in and a page, each with the stock
// it asks for; its refusal as the server gave it, and in words when the
// server cannot be reached.
func (l *Library) serverFit(req contract.FitRequest) (contract.Fit, []byte, error) {
	q := url.Values{}
	what := "the fit of " + req.From.VIN
	if k := req.From.Fitment; k != nil {
		q.Set("from.fitment.type", k.Type)
		q.Set("from.fitment.number", k.Number)
		if k.Side != "" {
			q.Set("from.fitment.side", k.Side)
		}
		what = "part " + k.Number
	} else {
		q.Set("from.vin", req.From.VIN)
	}
	if len(req.To) > 0 {
		q["to"] = req.To
	}
	if p := req.Part; p != nil {
		q.Set("part.spine", p.Spine)
		q.Set("part.id", p.ID)
	}
	if len(req.Stock) > 0 {
		q["stock"] = req.Stock
	}
	if req.Limit != 0 {
		q.Set("limit", strconv.Itoa(req.Limit))
	}
	if req.After != "" {
		q.Set("after", req.After)
	}
	status, body, err := l.remote.Get("/v1/fit?" + q.Encode())
	if err != nil {
		return contract.Fit{}, nil, &pageError{Status: http.StatusServiceUnavailable, Message: "Answering " + what +
			" needs this nitrovin's server, whose catalog it is, and the server could not be reached: this browser may be offline."}
	}
	if status != http.StatusOK {
		var p contract.Problem
		if json.Unmarshal(body, &p) == nil && p.Status != 0 && p.Type != contract.Internal {
			return contract.Fit{}, nil, &p
		}
		return contract.Fit{}, nil, &pageError{Status: http.StatusBadGateway, Message: fmt.Sprintf("The server answered HTTP %d to %s: %s", status, what, p.Detail)}
	}
	var w serverFitJSON
	if err := json.Unmarshal(body, &w); err != nil {
		return contract.Fit{}, nil, fmt.Errorf("reading the server's answer to %s: %w", what, err)
	}
	fit, err := w.fit()
	return fit, body, err
}

// serverFitJSON is the server's fit (contract.Fit's JSON), as far as the
// page's card reads it; the Developers dialog shows the body itself. Its
// catalog's vehicles are read by the catalog's kind, and its lists of
// conditions from their wire form.
type serverFitJSON struct {
	Status     contract.FitStatus     `json:"status"`
	Catalog    *contract.FitCatalog   `json:"catalog"`
	Vehicle    *contract.Vehicle      `json:"vehicle"`
	Models     []serverFitModel       `json:"models"`
	PartTypes  []contract.FitPartType `json:"part_types"`
	Candidates []struct {
		Fitment      contract.Fitment  `json:"fitment"`
		Reached      contract.FitReach `json:"reached"`
		Applications []struct {
			Vehicle     json.RawMessage      `json:"vehicle"`
			First       contract.Null[int32] `json:"first"`
			Last        contract.Null[int32] `json:"last"`
			Options     string               `json:"options"`
			Unconfirmed []json.RawMessage    `json:"unconfirmed"`
			Confirmed   []json.RawMessage    `json:"confirmed"`
		} `json:"applications"`
		Shelf *serverStockList `json:"shelf"`
		Yard  *serverStockList `json:"yard"`
	} `json:"candidates"`
	// Fitment, Reached, Retired and Vehicles are a fitment key's answer;
	// its vehicles' names are read as far as the page reads them.
	Fitment  *contract.Fitment    `json:"fitment"`
	Reached  contract.FitReach    `json:"reached"`
	Retired  *contract.FitRetired `json:"retired"`
	Vehicles []struct {
		Vehicle json.RawMessage      `json:"vehicle"`
		First   contract.Null[int32] `json:"first"`
		Last    contract.Null[int32] `json:"last"`
		Options string               `json:"options"`
		Spine   []struct {
			contract.SpineRef
			Name string `json:"name"`
		} `json:"spine"`
		To []struct {
			Vocabulary string `json:"vocabulary"`
			Entries    []struct {
				Entry map[string]string `json:"entry"`
			} `json:"entries"`
		} `json:"to"`
	} `json:"vehicles"`
	Shelf          *serverStockList `json:"shelf"`
	Yard           *serverStockList `json:"yard"`
	ShelfByVehicle *serverStockList `json:"shelf_by_vehicle"`
	Total          int              `json:"total"`
	Next           string           `json:"next"`
	Now            time.Time        `json:"now"`
	DataMonth      string           `json:"data_month"`
	DecoderVersion string           `json:"decoder_version"`
}

// serverFitModel is one of a server fit's models, as the page reads it.
type serverFitModel struct {
	Vehicle json.RawMessage `json:"vehicle"`
	Name    string          `json:"name"`
}

// serverStockList is one of a server fit's stock lists, its rows'
// catalog vehicles read by the catalog's kind.
type serverStockList struct {
	Rows []struct {
		contract.StockRow
		Vehicle json.RawMessage `json:"vehicle"`
	} `json:"rows"`
	Total   int                    `json:"total"`
	Sources []contract.StockSource `json:"sources"`
}

// list is s as the page reads a stock list, nil for none.
func (s *serverStockList) list(vpic bool) (*contract.StockList, error) {
	if s == nil {
		return nil, nil
	}
	out := &contract.StockList{Rows: make([]contract.StockRow, len(s.Rows)), Total: s.Total, Sources: s.Sources}
	for i, r := range s.Rows {
		out.Rows[i] = r.StockRow
		if r.Vehicle != nil {
			v, err := catalogVehicleJSON(r.Vehicle, vpic)
			if err != nil {
				return nil, err
			}
			out.Rows[i].Vehicle = &v
		}
	}
	return out, nil
}

// fit is w as the page reads a fit.
func (w serverFitJSON) fit() (contract.Fit, error) {
	out := contract.Fit{Status: w.Status, Catalog: w.Catalog, Vehicle: w.Vehicle, PartTypes: w.PartTypes, Fitment: w.Fitment, Reached: w.Reached, Retired: w.Retired,
		Total: w.Total, Next: w.Next, Now: w.Now, DataMonth: w.DataMonth, DecoderVersion: w.DecoderVersion}
	vpic := w.Catalog != nil && w.Catalog.Vehicles == vocab.Reserved
	for _, m := range w.Models {
		v, err := catalogVehicleJSON(m.Vehicle, vpic)
		if err != nil {
			return contract.Fit{}, err
		}
		out.Models = append(out.Models, contract.FitModel{Vehicle: v, Name: m.Name})
	}
	for _, fv := range w.Vehicles {
		v, err := catalogVehicleJSON(fv.Vehicle, vpic)
		if err != nil {
			return contract.Fit{}, err
		}
		out.Vehicles = append(out.Vehicles, contract.FitVehicle{Vehicle: v, First: fv.First, Last: fv.Last, Options: fv.Options})
		names := &out.Vehicles[len(out.Vehicles)-1].FitNames
		for _, s := range fv.Spine {
			names.Spine = append(names.Spine, contract.SpineEntry{SpineRef: s.SpineRef, Name: s.Name})
		}
		for _, t := range fv.To {
			tr := contract.Translated{Vocabulary: t.Vocabulary}
			for _, e := range t.Entries {
				tr.Entries = append(tr.Entries, contract.TranslatedEntry{Entry: e.Entry})
			}
			names.To = append(names.To, tr)
		}
	}
	var err error
	if out.Shelf, err = w.Shelf.list(vpic); err != nil {
		return contract.Fit{}, err
	}
	if out.Yard, err = w.Yard.list(vpic); err != nil {
		return contract.Fit{}, err
	}
	if out.ShelfByVehicle, err = w.ShelfByVehicle.list(vpic); err != nil {
		return contract.Fit{}, err
	}
	for _, c := range w.Candidates {
		fc := contract.FitCandidate{Fitment: c.Fitment, Reached: c.Reached}
		for _, a := range c.Applications {
			v, err := catalogVehicleJSON(a.Vehicle, vpic)
			if err != nil {
				return contract.Fit{}, err
			}
			un, err := conditionsJSON(a.Unconfirmed)
			if err != nil {
				return contract.Fit{}, err
			}
			con, err := conditionsJSON(a.Confirmed)
			if err != nil {
				return contract.Fit{}, err
			}
			fc.Applications = append(fc.Applications, contract.FitApplication{Vehicle: v, First: a.First, Last: a.Last, Options: a.Options, Unconfirmed: un, Confirmed: con})
		}
		if fc.Shelf, err = c.Shelf.list(vpic); err != nil {
			return contract.Fit{}, err
		}
		if fc.Yard, err = c.Yard.list(vpic); err != nil {
			return contract.Fit{}, err
		}
		out.Candidates = append(out.Candidates, fc)
	}
	return out, nil
}

// catalogVehicleJSON is a catalog's vehicle as its JSON writes it: a vPIC
// make, model or extension when vpic, else a vocabulary entry's fields.
func catalogVehicleJSON(raw json.RawMessage, vpic bool) (contract.CatalogVehicle, error) {
	if vpic {
		var r struct {
			Make  int32  `json:"make"`
			Model int32  `json:"model"`
			Ext   string `json:"ext"`
		}
		err := json.Unmarshal(raw, &r)
		return contract.CatalogVehicle{Make: r.Make, Model: r.Model, Ext: r.Ext}, err
	}
	var entry map[string]string
	err := json.Unmarshal(raw, &entry)
	return contract.CatalogVehicle{Entry: entry}, err
}

// conditionsJSON is a list of conditions as its JSON writes it: element
// ids, then "model_year".
func conditionsJSON(raw []json.RawMessage) (contract.Unconfirmed, error) {
	var u contract.Unconfirmed
	for _, r := range raw {
		var id int32
		if json.Unmarshal(r, &id) == nil {
			u.Elements = append(u.Elements, id)
			continue
		}
		var s string
		if err := json.Unmarshal(r, &s); err != nil || s != "model_year" {
			return u, fmt.Errorf("reading the server's fit: %s is no condition", r)
		}
		u.ModelYear = true
	}
	return u, nil
}

// List answers as /v1/vocabularies does, the catalog's fitments a page
// at a time among them.
func (l *Library) List(req contract.ListRequest) (contract.List, error) {
	return l.fitter(l.state.Load()).List(req)
}

// FitTook is how long the last Fit took, and 0 after it is read: the
// worker reports it in Server-Timing (fit), apart from drawing the page,
// to hold the browser to ADR 0018's fit budgets.
func (l *Library) FitTook() time.Duration { return time.Duration(l.fitTook.Swap(0)) }

// fitter is the core over s's set, its catalog, if it has one, and its
// stock.
func (l *Library) fitter(s *shelf) contract.Fitter {
	f := contract.Fitter{Translator: l.translator(s), Stock: s.stock}
	if c := s.set.Catalog(); c != nil {
		f.Catalog = c
	}
	return f
}

// ask is a GET of path on the server, which answers something of vin's
// decode: its body, the server's refusal, or in words why it gave none.
func (l *Library) ask(path, vin string) ([]byte, error) {
	status, body, err := l.remote.Get(path)
	if err != nil {
		// err is the browser's ("TypeError: Failed to fetch"), which says
		// nothing more than that the request failed.
		return nil, &pageError{Status: http.StatusServiceUnavailable, Message: "Decoding the VIN " + vin +
			" needs this nitrovin's server, which could not be reached: this browser may be offline. Translating a vocabulary entry works without it."}
	}
	if status != http.StatusOK {
		var p contract.Problem
		if json.Unmarshal(body, &p) == nil && p.Status != 0 && p.Type != contract.Internal {
			return nil, &p
		}
		return nil, &pageError{Status: http.StatusBadGateway, Message: fmt.Sprintf("The server answered HTTP %d to the decode of %s: %s", status, vin, p.Detail)}
	}
	return body, nil
}

// decodeVIN is the decode req asks for of vin as sent, laid out here as
// the server lays it out (the server's items, asked for once), and the
// same decode as a translation reads it.
func (l *Library) decodeVIN(vin string, req contract.Request) (contract.Decode, *contract.VINDecode, error) {
	vd, now, err := l.decode(vin, req.ModelYear, req.Now)
	if err != nil {
		return contract.Decode{}, nil, err
	}
	req.Now = now
	p := vd.Projection
	p.Items = slices.Clone(p.Items) // NewDecode sorts a full request's in place
	dec, err := contract.NewDecode(p, req, &l.info)
	if err != nil {
		return contract.Decode{}, nil, fmt.Errorf("laying out the server's decode of %s: %w", vin, err)
	}
	return dec, &vd, nil
}

// serverItem is an item of the server's full decode (contract.Item's
// JSON).
type serverItem struct {
	GroupName   contract.Null[string] `json:"group_name"`
	Variable    string                `json:"variable"`
	Value       contract.Null[string] `json:"value"`
	PatternID   contract.Null[int32]  `json:"pattern_id"`
	VinSchemaID contract.Null[int32]  `json:"vin_schema_id"`
	Keys        contract.Null[string] `json:"keys"`
	ElementID   int32                 `json:"element_id"`
	AttributeID contract.Null[string] `json:"attribute_id"`
	CreatedOn   contract.Null[string] `json:"created_on"`
	WmiID       contract.Null[int32]  `json:"wmi_id"`
	Code        contract.Null[string] `json:"code"`
	DataType    contract.Null[string] `json:"data_type"`
	Decode      contract.Null[string] `json:"decode"`
	Source      contract.Null[string] `json:"source"`
	ToBeQCed    contract.Null[bool]   `json:"to_be_qced"`
}

// decode is vin's decode by the server, every item, and the clock it
// used: now, or the server's when now is zero.
func (l *Library) decode(vin string, year contract.Null[int32], now time.Time) (contract.VINDecode, time.Time, error) {
	u := "/v1/decode/" + url.PathEscape(vin) + "?full=true"
	if !now.IsZero() {
		u += "&now=" + url.QueryEscape(now.UTC().Format(time.RFC3339))
	}
	if year.Valid {
		u += "&model_year=" + strconv.Itoa(int(year.V))
	}
	body, err := l.ask(u, vin)
	if err != nil {
		return contract.VINDecode{}, time.Time{}, err
	}
	var d serverDecode
	if err := json.Unmarshal(body, &d); err != nil {
		return contract.VINDecode{}, time.Time{}, fmt.Errorf("reading the server's decode of %s: %w", vin, err)
	}
	if d.DataMonth != l.month.Name() {
		return contract.VINDecode{}, time.Time{}, l.monthChanged(d.DataMonth)
	}
	return d.vinDecode(), d.Now, nil
}

// serverDecode is the server's full decode (contract.Decode's JSON), as
// far as a translation and a yard read it.
type serverDecode struct {
	VIN             string       `json:"vin"`
	WMI             string       `json:"wmi"`
	CheckDigitValid bool         `json:"check_digit_valid"`
	Now             time.Time    `json:"now"`
	DataMonth       string       `json:"data_month"`
	DecoderVersion  string       `json:"decoder_version"`
	Items           []serverItem `json:"items"`
}

// vinDecode is d as a translation reads it.
func (d serverDecode) vinDecode() contract.VINDecode {
	items := make([]contract.Item, len(d.Items))
	for i, it := range d.Items {
		items[i] = contract.Item(it)
	}
	return contract.VINDecode{
		Projection: contract.Projection{VIN: d.VIN, WMI: d.WMI, CheckDigitValid: d.CheckDigitValid, Items: items},
		DataMonth:  d.DataMonth, DecoderVersion: d.DecoderVersion,
	}
}

// monthChanged refuses a decode of the server's data month month, which
// is not the release's.
func (l *Library) monthChanged(month string) error {
	return &pageError{Status: http.StatusConflict, Message: fmt.Sprintf(
		"This server now decodes with data month %s, but the translator in this browser is of data month %s (release %s): update it with Update now in the header, or by closing every nitrovin tab and opening it again.",
		month, l.month.Name(), Release(l.info))}
}

// Load reads picked as one batch and stores it: each file checked alone
// (vocab.Read; a stock file as admitStock admits it), then all linked
// with the server's and the stored files, a stored file of the same name
// replaced, then a yard's VINs decoded by the server. A batch that does
// not link, or that would leave a linked stored file unable to, changes
// nothing: the error says which file and why. progress is told each step.
func (l *Library) Load(picked []Picked, progress func(string)) ([]StoredFile, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur := l.state.Load()
	var news []*held
	for _, p := range picked {
		progress("Reading " + p.FileName + "…")
		// A catalog is compiled, not loaded (Compile): it is refused by its
		// header, before the whole of it, which may be hundreds of MB, is
		// parsed in the worker. The page sends a catalog picked alone there.
		if headerKind(p.Data) == vocab.KindCatalog {
			return nil, &pageError{Status: http.StatusUnprocessableEntity, Message: fmt.Sprintf(
				"%s is a catalog: pick it on its own, and this browser compiles it.", p.FileName)}
		}
		f, err := vocab.Read(p.FileName, bytes.NewReader(p.Data))
		if err != nil {
			return nil, &pageError{Status: http.StatusUnprocessableEntity, Message: faultText(err)}
		}
		if f.Kind == vocab.KindStock {
			if err := l.admitStock(f, p.FileName, cur); err != nil {
				return nil, err
			}
		}
		if slices.ContainsFunc(cur.server, func(h *held) bool { return h.name == f.Name }) {
			return nil, &pageError{Status: http.StatusConflict, Message: fmt.Sprintf(
				"%s is named %q, like a file this server loaded: one name is one file (ADR 0011), so rename it in its header to load it here.", p.FileName, f.Name)}
		}
		if slices.ContainsFunc(cur.browser, func(h *held) bool { return h.catalog && h.name == f.Name }) {
			return nil, &pageError{Status: http.StatusConflict, Message: fmt.Sprintf(
				"%s is named %q, like the catalog this browser holds: one name is one file (ADR 0011), so rename it in its header to load it here.", p.FileName, f.Name)}
		}
		f.Path = browserPath(p.FileName, f.Name)
		news = append(news, &held{name: f.Name, file: f, rec: Record{
			Name: f.Name, FileName: p.FileName, Blake3: hex.EncodeToString(f.Hash[:]), Size: len(p.Data), Stored: l.now().UTC().Truncate(time.Second),
		}})
	}
	progress("Linking…")
	replaced := func(h *held) bool { return slices.ContainsFunc(news, func(n *held) bool { return n.name == h.name }) }
	kept := slices.DeleteFunc(slices.Clone(cur.browser), replaced)
	next := &shelf{server: cur.server, browser: append(kept, news...)}
	slices.SortFunc(next.browser, func(a, b *held) int { return strings.Compare(a.name, b.name) })
	set, dropped, err := l.link(next.all(), append(cur.linkedServer(), news...))
	if err != nil {
		return nil, err
	}
	if broken := breaks(kept, dropped); broken != "" {
		return nil, &pageError{Status: http.StatusConflict, Message: "This batch would leave stored files unable to link, so nothing was loaded: " + broken}
	}
	for _, n := range news {
		if n.decodes, err = l.decodeYard(n.file, progress); err != nil {
			return nil, err
		}
	}
	// A shelf's orphans are each a read of the catalog: counted here,
	// once, and kept with it, never on a start of the module.
	cat := slices.IndexFunc(next.browser, func(h *held) bool { return h.catalog && h.linked() })
	drifts := map[*held]*stockDrift{}
	for _, n := range news {
		if _, out := dropped[n]; cat < 0 || out || n.file.Kind != vocab.KindStock || n.file.Holds != vocab.StockShelf {
			continue
		}
		progress("Counting the orphans of " + n.name + "…")
		c := next.browser[cat]
		drifts[n] = newStockDrift(c.rec.Blake3, measureStock(l.month, n.file, c.file))
	}
	progress("Storing…")
	put := make([]Stored, len(news))
	for i, n := range news {
		idx, err := storedIndex(n.file, stockStored{Decodes: n.decodes, Drift: drifts[n]})
		if err != nil {
			return nil, err
		}
		put[i] = Stored{Record: n.rec, Text: picked[i].Data, Index: idx}
	}
	if err := l.disk.Change(put, nil); err != nil {
		return nil, fmt.Errorf("storing the batch in this browser: %w", err)
	}
	l.driftMu.Lock()
	for n, d := range drifts {
		l.shelfDrift[n.rec.Blake3] = d
	}
	l.driftMu.Unlock()
	next.relink(set, dropped)
	l.state.Store(next)
	return l.Files(), nil
}

// headerKind is the kind a file's header, its first line that is not
// blank, says; "" when it says none that reads.
func headerKind(data []byte) vocab.Kind {
	for line := range bytes.Lines(data) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var head struct {
			Kind vocab.Kind `json:"kind"`
		}
		if json.Unmarshal(line, &head) != nil {
			return ""
		}
		return head.Kind
	}
	return ""
}

// breaks says which of kept, linked now, dropped leaves out, and why; ""
// when none. The catalog is not among them: a batch that changes its
// spine or vehicle vocabulary leaves it listed with the reason, to be
// compiled again from its source (ADR 0023).
func breaks(kept []*held, dropped map[*held]string) string {
	var out []string
	for _, h := range kept {
		if why, ok := dropped[h]; ok && h.linked() && !h.catalog {
			out = append(out, why)
		}
	}
	return strings.Join(out, "; ")
}

// relink copies s's files with their faults as dropped has them, a file
// that links again losing its old fault, so the shelf before stays as it
// was; and makes set, which they link to, its set.
func (s *shelf) relink(set *vocab.Set, dropped map[*held]string) {
	s.server = slices.Clone(s.server)
	for _, hs := range [][]*held{s.server, s.browser} {
		for i, h := range hs {
			c := *h
			if why, ok := dropped[h]; ok {
				c.fault = why
			} else if c.file != nil {
				c.fault = ""
			}
			hs[i] = &c
		}
	}
	s.use(set)
}

// use makes set, which s's linked files make, its set, and its stock
// files its stock sources: each stock.NewFile, as on the server, a yard's
// VINs read from the decodes kept with it.
func (s *shelf) use(set *vocab.Set) {
	s.set, s.stock = set, nil
	byFile := map[*vocab.File]*held{}
	for _, h := range s.all() {
		byFile[h.file] = h
	}
	for _, f := range set.Stock() {
		s.stock = append(s.stock, stock.NewFile(f, stockDecode(byFile[f].decodes)))
	}
}

// removeRefusal is a remove that would leave other stored files unable to
// link: they map into what goes.
type removeRefusal struct {
	Names, Dependants []string
}

func (e *removeRefusal) Error() string {
	return fmt.Sprintf("%s cannot go alone: %s link to it.", strings.Join(e.Names, ", "), strings.Join(e.Dependants, ", "))
}

// Remove drops the stored files named names. When stored files that link
// now would not link without them, it refuses (a *removeRefusal naming
// them) unless all is set, which drops them too.
func (l *Library) Remove(names []string, all bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur := l.state.Load()
	if len(names) == 0 {
		return &pageError{Status: http.StatusBadRequest, Message: "Name a file to remove."}
	}
	for _, n := range names {
		if !slices.ContainsFunc(cur.browser, func(h *held) bool { return h.name == n }) {
			return &pageError{Status: http.StatusNotFound, Message: fmt.Sprintf("No file named %q is kept in this browser.", n)}
		}
	}
	gone := func(h *held) bool { return slices.Contains(names, h.name) }
	kept := slices.DeleteFunc(slices.Clone(cur.browser), gone)
	next := &shelf{server: cur.server, browser: kept}
	set, dropped, err := l.link(next.all(), cur.linkedServer())
	if err != nil {
		return err
	}
	var dependants []string
	for _, h := range kept {
		if _, ok := dropped[h]; ok && h.linked() {
			dependants = append(dependants, h.name)
		}
	}
	if len(dependants) > 0 {
		if !all {
			return &removeRefusal{Names: names, Dependants: dependants}
		}
		names = append(names, dependants...)
		next.browser = slices.DeleteFunc(kept, gone)
	}
	catalog := slices.ContainsFunc(cur.browser, func(h *held) bool { return h.catalog && slices.Contains(names, h.name) })
	files := slices.DeleteFunc(slices.Clone(names), func(n string) bool {
		return slices.ContainsFunc(cur.browser, func(h *held) bool { return h.catalog && h.name == n })
	})
	if err := l.disk.Change(nil, files); err != nil {
		return fmt.Errorf("removing from this browser: %w", err)
	}
	if catalog {
		if err := l.disk.RemoveCatalog(); err != nil {
			return fmt.Errorf("removing the catalog from this browser: %w", err)
		}
	}
	next.relink(set, dropped)
	l.state.Store(next)
	return nil
}
