package ui

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// The vocabularies (ADR 0013). The page (page.go) keeps them behind its
// Vocabularies button, in a dialog: the catalog of what is loaded, each
// file marked by where it lives, and the visitor's own files, which need
// JavaScript. /ui/vocabularies/{name} lists one file's entries, its query
// GET /v1/vocabularies's. Each answers the same on the server and in the
// browser's Service Worker, which answers the page once the browser holds
// a file, and the entry lists of the files it holds, and forwards the
// rest: so a link means one thing with JavaScript on or off, and a link
// naming a browser file, opened where the file is not, says where it
// lives. /ui/files is the worker's panel, which fills the dialog: the
// merged catalog (vPIC, the server's files and the browser's) with the
// browser's files' storage, drift and removal, and the one-click loads of
// the demo set (demo.go) and EPA's vocabulary; /ui/files/remove drops
// browser files. Both are the
// worker's alone, which the server answers by saying so. /sw.js is the
// worker itself, the only response whose CSP allows WebAssembly.

const (
	vocabulariesPath = "/ui/vocabularies"
	filesPath        = "/ui/files"
	removePath       = "/ui/files/remove"
	swPath           = "/sw.js"
	// vocabPath and translatePath were pages before the one page held
	// them: old links to them move to it (moved).
	vocabPath     = "/vocab"
	translatePath = "/ui/translate"
	// catalogPath is the browser's compiled catalog, as a download: the
	// worker's alone (worker.js answers it from IndexedDB).
	catalogPath = "/ui/files/catalog"
	// moduleName and execName are the worker's module and Go's
	// wasm_exec.js among a release's assets; diskName the worker's
	// IndexedDB, which compilerName, the catalog compiler's dedicated
	// worker, opens too.
	moduleName   = "sw.wasm"
	execName     = "wasm_exec.js"
	diskName     = "disk.js"
	compilerName = "compile.js"
	// filesTarget is the browser files' panel in the page's dialog.
	filesTarget = "#browser-files"
)

// workerCSP is /sw.js's Content-Security-Policy, the worker's: the
// server's own scripts and connections, and WebAssembly, which no page is
// allowed.
const workerCSP = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'"

// needsBrowser is what the server says of the browser's own files.
const needsBrowser = "Files you load are kept in your browser (IndexedDB) and read there by WebAssembly in a Service Worker, so they are never uploaded: " +
	"this page needs JavaScript, and a page the Service Worker controls. This server holds none of them. Open / and its Vocabularies to load files."

// pageRoutes are the routes: the page, the worker's panel and its remove,
// and the pages that moved to the page. The entry lists are ServeHTTP's.
func (h *Handler) pageRoutes() {
	h.routes[homePath] = h.home
	h.routes[filesPath] = h.files
	h.routes[catalogPath] = h.download
	h.posts[removePath] = h.remove
	h.routes[inventoryPath] = h.inventory
	h.routes[landingRequestPath] = h.landingRequest
	h.routes[lanesPath] = h.lanesSection
	h.routes[yardRequestPath] = h.yardRequest
	h.posts[inventoryMapPath] = h.inventoryMap
	h.posts[inventoryRemovePath] = h.inventoryRemove
	for _, old := range []string{decodePath, translatePath, vocabPath, vocabulariesPath} {
		h.routes[old] = h.moved
	}
}

// catalog is what is loaded, vPIC first.
func (h *Handler) catalog() ([]contract.CatalogEntry, error) {
	l, err := h.listAll(contract.ListRequest{})
	if err != nil {
		return nil, err
	}
	var out []contract.CatalogEntry
	for _, e := range l.Entries {
		if c, ok := e.(contract.CatalogEntry); ok {
			out = append(out, c)
		}
	}
	return out, nil
}

// notHere refuses, on the server, a request naming what it has not loaded:
// a file loaded in a browser stays there.
func (h *Handler) notHere(names []string, catalog []contract.CatalogEntry) error {
	if h.b == nil {
		return nil
	}
	for _, n := range names {
		if !slices.ContainsFunc(catalog, func(c contract.CatalogEntry) bool { return c.Name == n }) {
			msg := fmt.Sprintf("Nothing named %q is loaded on this nitrovin. A file loaded into a browser stays in that browser: open this link in the browser that holds it.", n)
			if theDemo().file(n) != nil && h.demoLoadable() {
				msg += " " + n + " is a file of the demo set. " + demoLoadText
			}
			return &pageError{Status: http.StatusNotFound, Message: msg}
		}
	}
	return nil
}

// catalogTable is the catalog as the dialog shows it; Manage adds the
// browser's files' removal, which only the worker's panel offers.
type catalogTable struct {
	Rows   []catalogRow
	Manage bool
}

// catalogRow is one row of the catalog: vPIC or a file, where it lives,
// its drift from the data month, and why it is left out ("" when it
// links). File is the browser's record of a file it holds, nil for the
// others.
type catalogRow struct {
	contract.CatalogEntry
	// Where is "vpic" (nitrovin's own data), "server" or "browser".
	Where string
	Drift []contract.DriftCount
	Fault string
	File  *StoredFile
}

// WhereText is where the row's file lives, in words.
func (r catalogRow) WhereText() string {
	switch r.Where {
	case "vpic":
		return "built in"
	case "server":
		return "this server"
	}
	return "this browser"
}

// What says what the row's file is, in words: "vocabulary of vehicles:
// make, model → vpic", "spine of parts"; "" for a file left out unread.
func (r catalogRow) What() string {
	if r.Kind == "" {
		return ""
	}
	s := strings.ReplaceAll(r.Kind, "-", " ")
	if r.Subject != "" {
		s += " of " + r.Subject + "s"
	}
	switch {
	case len(r.Fields) > 0:
		s += ": " + strings.Join(r.Fields, ", ") + " → " + r.Spine
	case r.Spine != "":
		s += " → " + r.Spine
	}
	return s
}

// DriftText is the row's drift counted by kind: "1 make, 2 qualifier".
func (r catalogRow) DriftText() string {
	var out []string
	for _, d := range r.Drift {
		out = append(out, strconv.Itoa(d.Count)+" "+d.Kind)
	}
	return strings.Join(out, ", ")
}

// DriftExamples are the row's drift examples, each with its line, and
// how many more of each kind there are.
func (r catalogRow) DriftExamples() []string {
	var out []string
	for _, d := range r.Drift {
		for _, e := range d.Examples {
			out = append(out, "line "+strconv.Itoa(e.Line)+": "+e.Detail)
		}
		if more := d.Count - len(d.Examples); more > 0 {
			out = append(out, fmt.Sprintf("and %d more of kind %s", more, d.Kind))
		}
	}
	return out
}

// rows is the catalog cat as the dialog shows it, vPIC first. On the server,
// each file is the server's, its drift Info's. In the browser, the
// Library says which files are the server's and which the browser's, the
// drift of each, and the files left out, which cat lacks.
func (h *Handler) rows(cat []contract.CatalogEntry) []catalogRow {
	if h.lib == nil {
		info := h.p.Info()
		out := make([]catalogRow, len(cat))
		for i, c := range cat {
			out[i] = catalogRow{CatalogEntry: c, Where: "server"}
			if c.Name == "vpic" {
				out[i].Where = "vpic"
			}
			if j := slices.IndexFunc(info.Vocabularies, func(v contract.VocabularyFile) bool { return v.Name == c.Name }); j >= 0 {
				out[i].Drift = info.Vocabularies[j].Drift
			}
		}
		return out
	}
	var out []catalogRow
	byName := map[string]contract.CatalogEntry{}
	for _, c := range cat {
		byName[c.Name] = c
		if c.Name == "vpic" {
			out = append(out, catalogRow{CatalogEntry: c, Where: "vpic"})
		}
	}
	add := func(where string, files []StoredFile) {
		for _, f := range files {
			r := catalogRow{Where: where, Drift: f.Drift, Fault: f.Fault}
			if c, ok := byName[f.Name]; ok && f.Fault == "" {
				r.CatalogEntry = c
			} else {
				r.CatalogEntry = contract.CatalogEntry{Name: f.Name, Kind: f.Kind, Version: f.Version}
			}
			if where == "browser" {
				r.File = &f
			}
			out = append(out, r)
		}
	}
	add("server", h.lib.Server())
	add("browser", h.lib.Files())
	return out
}

// refText is a spine entry's reference in words: "vPIC model 1938".
func refText(r contract.SpineRef) string {
	switch {
	case r.Make != 0:
		return "vPIC make " + strconv.Itoa(int(r.Make))
	case r.Model != 0:
		return "vPIC model " + strconv.Itoa(int(r.Model))
	case r.Ext != "":
		return r.Ext
	}
	return r.Spine + " " + r.ID
}

// viaText is one mapping that held, in words: "Matched through vPIC model
// 13620 (1500), 2013 on, curated: Ram is its own make from 2013".
func viaText(v contract.Via, named func(contract.SpineRef) string) string {
	s := "Matched through " + named(v.SpineRef)
	if y := yearsText(v.First, v.Last); y != "" {
		s += ", " + y
	}
	if o := originText(v.Origin, v.Note); o != "" {
		s += ", " + o
	}
	if v.Note != "" {
		s += ": " + v.Note
	}
	return s
}

// originText is where a mapping came from, in words.
func originText(origin, note string) string {
	switch {
	case strings.Contains(strings.ToLower(note), "barrett"):
		return "from Barrett's review"
	case origin == "derived":
		return "matched by rule"
	case origin == "seed":
		return "seeded"
	}
	return origin
}

func yearsText(first, last contract.Null[int32]) string {
	y := func(n contract.Null[int32]) string {
		if !n.Valid {
			return "…"
		}
		return strconv.Itoa(int(n.V))
	}
	switch {
	case !first.Valid && !last.Valid:
		return ""
	case first == last:
		return y(first)
	}
	return y(first) + "–" + y(last)
}

// unconfirmedText is what applied but could not be checked, by element
// name: "Not checked: Drive Type, model year". A candidate's stamp
// (candidateMarks) names the same elements by elementNames, as a stamp's
// label and list.
func unconfirmedText(u contract.Unconfirmed, elements contract.Elements) string {
	if u.IsZero() {
		return ""
	}
	parts := elementNames(u.Elements, elements)
	if u.ModelYear {
		parts = append(parts, "model year")
	}
	return "Not checked: " + strings.Join(parts, ", ")
}

// elementNames are elements' names as the decode gives them ("Drive
// Type"), "element 34" for one the data month does not name.
func elementNames(ids []int32, elements contract.Elements) []string {
	var out []string
	for _, id := range ids {
		if e, ok := elements.Find(id); ok && e.Variable != "" {
			out = append(out, e.Variable)
		} else {
			out = append(out, "element "+strconv.Itoa(int(id)))
		}
	}
	return out
}

// entriesPage is one page of /ui/vocabularies/{name}: a file's entries,
// or the loaded catalog's fitment lines, a row to an application. One and
// Many count its rows; Intro says what they are, "" for entries.
type entriesPage struct {
	Name, Intro string
	One, Many   string
	Columns     []string
	Rows        []entryRow
	// Next is the next page's URL, "" on the last.
	Next string
	// Filter is the boxes filtering on the first field, or a catalog's on
	// its part type and its vehicle's fields; nil for a spine.
	Filter *entryFilter
}

// entryFilter is the entry list's filter: GET where.{Field}={Value} for
// each of its fields. Any says one of them filters.
type entryFilter struct {
	Fields []filterField
	Any    bool
}

// filterField is one of a filter's boxes: its id, the field it filters,
// what it is in words, and its value.
type filterField struct {
	ID, Field, Label, Value string
}

// entryRow is one listed entry: its cells, and a link to what it lists
// (a vPIC make's models), "" for none.
type entryRow struct {
	Cells []string
	Link  string
}

func (h *Handler) entries(r *http.Request) (view, error) {
	name := strings.TrimPrefix(r.URL.Path, vocabulariesPath+"/")
	q := r.URL.Query()
	// The filter box submitted empty filters nothing.
	for k, vs := range q {
		if strings.HasPrefix(k, "where.") && !slices.ContainsFunc(vs, func(v string) bool { return v != "" }) {
			q.Del(k)
		}
	}
	if !q.Has("limit") {
		q.Set("limit", "100")
	}
	req, err := contract.ParseListQuery(name, q)
	if err != nil {
		return view{}, err
	}
	cat, err := h.catalog()
	if err != nil {
		return view{}, err
	}
	// The loaded catalog is not in what list names, but /v1/info's.
	catalog := h.loadedCatalog(h.info())
	lines := name != "" && name == catalog.Name
	if !lines {
		if err := h.notHere([]string{name}, cat); err != nil {
			return view{}, err
		}
	}
	l, err := h.p.List(req)
	if err != nil {
		return view{}, err
	}
	p := entriesPage{Name: name, One: "entry", Many: "entries"}
	if lines {
		catalogLines(&p, l, catalog.Vehicles, cat, q)
	}
	var fields []string
	if i := slices.IndexFunc(cat, func(c contract.CatalogEntry) bool { return c.Name == name }); i >= 0 {
		fields = cat[i].Fields
	}
	switch {
	case lines:
	case len(fields) > 0:
		p.Columns = append(slices.Clone(fields), "maps to")
		v := q.Get("where." + fields[0])
		p.Filter = &entryFilter{Fields: []filterField{{ID: "entry-filter", Field: fields[0], Label: fields[0], Value: v}}, Any: v != ""}
	default:
		p.Columns = []string{"entry", "name", "under"}
	}
	for _, e := range l.Entries {
		switch e := e.(type) {
		case contract.VocabularyEntry:
			var row entryRow
			for _, f := range fields {
				row.Cells = append(row.Cells, e.Entry[f])
			}
			var maps []string
			for _, m := range e.Mappings {
				s := refText(contract.SpineRef{Make: m.Make, Model: m.Model, Ext: m.Ext, ID: m.ID})
				if y := yearsText(m.First, m.Last); y != "" {
					s += " (" + y + ")"
				}
				maps = append(maps, s)
			}
			if len(maps) == 0 {
				maps = []string{"unmapped"}
			}
			row.Cells = append(row.Cells, strings.Join(maps, "; "))
			p.Rows = append(p.Rows, row)
		case contract.SpineEntry:
			row := entryRow{Cells: []string{refText(e.SpineRef), e.Name, ""}}
			if e.Under != nil {
				row.Cells[2] = refText(*e.Under)
			}
			if name == "vpic" && e.Make != 0 && !q.Has("where.make") {
				row.Link = vocabulariesPath + "/vpic?where.make=" + strconv.Itoa(int(e.Make))
			}
			p.Rows = append(p.Rows, row)
		case contract.ModelValueEntry:
			v := e.Value.Text
			if !e.Value.IsText {
				v = strconv.Itoa(int(e.Value.Attribute))
			}
			p.Rows = append(p.Rows, entryRow{Cells: []string{v, e.Name, ""}})
		}
	}
	if l.Next != "" {
		next := url.Values{}
		for k, vs := range q {
			if k != "after" {
				next[k] = vs
			}
		}
		next.Set("after", l.Next)
		p.Next = vocabulariesPath + "/" + url.PathEscape(name) + "?" + next.Encode()
	}
	return view{title: name, template: "entries", data: p, vocabDialog: true}, nil
}

// catalogLines draws l, a page of the loaded catalog's fitment lines, in
// p: a row to an application, its part type, number, side, vehicle, years
// and option text as the file has them, filtered on the part type and the
// vehicle's fields (ADR 0018's amendment of 2026-11-19), so a vehicle's
// rows are exactly its applications. vehicles is the catalog's vehicle
// vocabulary, as /v1/info names it, and cat names its fields; a vpic
// catalog's boxes are make, model and ext, of which list takes one, and
// two submitted are refused with list's problem.
func catalogLines(p *entriesPage, l contract.List, vehicles string, cat []contract.CatalogEntry, q url.Values) {
	p.Intro = "The catalog's fitment lines, in key order: a row to each application of a part to a vehicle, as the file has it."
	p.One, p.Many = "application", "applications"
	p.Columns = []string{"part type", "number", "side", "vehicle", "years", "options"}
	vehicleFields := []string{"make", "model", "ext"}
	if vehicles != vocab.Reserved {
		vehicleFields = nil
		if i := slices.IndexFunc(cat, func(e contract.CatalogEntry) bool { return e.Name == vehicles }); i >= 0 {
			vehicleFields = cat[i].Fields
		}
	}
	f := &entryFilter{}
	for _, field := range append([]string{"type"}, vehicleFields...) {
		label := field
		if field == "type" {
			label = "part type"
		}
		v := q.Get("where." + field)
		f.Fields = append(f.Fields, filterField{ID: "entry-filter-" + field, Field: field, Label: label, Value: v})
		f.Any = f.Any || v != ""
	}
	f.Fields[0].ID = "entry-filter"
	p.Filter = f
	for _, e := range l.Entries {
		line, ok := e.(contract.FitmentLine)
		if !ok {
			continue
		}
		for _, a := range line.Applications {
			p.Rows = append(p.Rows, entryRow{Cells: []string{line.Fitment.Type, line.Fitment.Number, line.Fitment.Side, vehicleText(a.Vehicle, vehicleFields), yearsText(a.First, a.Last), a.Options}})
		}
	}
}

// vehicleText is a catalog's vehicle in words: its entry's fields in
// order, or its vPIC make, model or extension.
func vehicleText(v contract.CatalogVehicle, fields []string) string {
	if v.Entry == nil {
		return refText(contract.SpineRef{Make: v.Make, Model: v.Model, Ext: v.Ext})
	}
	var words []string
	for _, f := range fields {
		if s := v.Entry[f]; s != "" {
			words = append(words, s)
		}
	}
	return strings.Join(words, " ")
}

// filesPanel is /ui/files, which fills the page's dialog: the merged
// catalog with the browser's files' removal, a remove it refused, the
// demo set and EPA's vocabulary to load.
type filesPanel struct {
	Catalog   catalogTable
	Demo      *demoView
	Offer     *offerView
	DataMonth string
	Release   string
	Refusal   *removeRefusal
	// ServerCatalog is the server's catalog, "" for none: while it has
	// one, the browser compiles none.
	ServerCatalog string
	// Inventory is the inventory's inputs, a visitor's own file's loader
	// and the files this browser keeps among them (#429).
	Inventory inventoryInputs
}

// NoneStored reports whether the browser keeps no file.
func (p filesPanel) NoneStored() bool {
	return !slices.ContainsFunc(p.Catalog.Rows, func(r catalogRow) bool { return r.Where == "browser" })
}

// offerView is the Offer as the panel shows it: whether the browser holds
// it already, and the version of it the browser holds otherwise, "" for
// none.
type offerView struct {
	*Offer
	Held     bool
	Replaces string
}

func (h *Handler) panel() (filesPanel, error) {
	cat, err := h.catalog()
	if err != nil {
		return filesPanel{}, err
	}
	in, err := h.inventoryInputsOf()
	if err != nil {
		return filesPanel{}, err
	}
	p := filesPanel{Catalog: catalogTable{Rows: h.rows(cat), Manage: true}, Demo: h.demoPanel(), DataMonth: h.lib.Month(), Release: Release(h.lib.Info()), ServerCatalog: h.lib.ServerCatalog().Name, Inventory: in}
	if o := h.offered(); o != nil {
		p.Offer = &offerView{Offer: o}
		for _, f := range h.lib.Files() {
			if f.Name == o.Name {
				p.Offer.Held = f.Blake3 == o.Blake3
				p.Offer.Replaces = f.Version
			}
		}
	}
	return p, nil
}

func (h *Handler) files(*http.Request) (view, error) {
	if h.lib == nil {
		return view{}, &pageError{Status: http.StatusNotFound, Message: needsBrowser}
	}
	p, err := h.panel()
	if err != nil {
		return view{}, err
	}
	return view{title: "Your files", template: "files", data: p}, nil
}

// download is the browser's compiled catalog, which worker.js answers
// from IndexedDB: the server, and a module asked for it, hold none.
func (h *Handler) download(*http.Request) (view, error) {
	if h.lib == nil {
		return view{}, &pageError{Status: http.StatusNotFound, Message: needsBrowser}
	}
	return view{}, &pageError{Status: http.StatusNotFound, Message: "This browser holds no compiled catalog to download."}
}

// remove drops the browser's files the form names (name, repeated),
// their dependants too with all=true. A refusal names the dependants and
// offers to remove all of them.
func (h *Handler) remove(r *http.Request) (view, error) {
	if h.lib == nil {
		return view{}, &pageError{Status: http.StatusNotFound, Message: needsBrowser}
	}
	if err := r.ParseForm(); err != nil {
		return view{}, &pageError{Status: http.StatusBadRequest, Message: "The form could not be read: " + err.Error()}
	}
	err := h.lib.Remove(r.PostForm["name"], r.PostForm.Get("all") == "true")
	if refusal, ok := errors.AsType[*removeRefusal](err); ok {
		p, err := h.panel()
		if err != nil {
			return view{}, err
		}
		p.Refusal = refusal
		return view{title: "Your files", template: "files", data: p, status: http.StatusConflict, target: filesTarget}, nil
	}
	if err != nil {
		return view{}, err
	}
	if !fragment(r) {
		return view{location: homePath, status: http.StatusSeeOther}, nil
	}
	return h.files(r)
}

// Offer is the one public vocabulary a server offers the browser as a
// one-click load: EPA's (epa-vehicles, nitrovin-data's release asset for
// the data month, which release builds embed), published among the
// release's assets at URL. Loaded, the browser keeps it as a file of its
// own.
type Offer struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Blake3  string `json:"blake3"`
	Size    int    `json:"size"`
	URL     string `json:"url"`
}

// SizeText is the offer's size in words.
func (o *Offer) SizeText() string { return sizeText(o.Size) }

// epaFileName is the file name the EPA vocabulary is read and offered as.
const epaFileName = "epa-vehicles.jsonl"

// epaOffer is the EPA vocabulary b as the server offers it, nil when it is
// not offered: it does not read (logged), it was built for another data
// month than the server decodes with, or the server loaded a file of its
// name, which makes the browser refuse it.
func (h *Handler) epaOffer(b []byte) *Offer {
	info := h.info()
	f, err := vocab.Read(epaFileName, bytes.NewReader(b))
	if err != nil {
		h.log.Printf("ui: the EPA vocabulary built in is not offered: %v", err)
		return nil
	}
	if f.DataMonth != info.DataMonth || slices.ContainsFunc(info.Vocabularies, func(v contract.VocabularyFile) bool { return v.Name == f.Name }) {
		return nil
	}
	o := &Offer{Name: f.Name, Version: f.Version, Blake3: hex.EncodeToString(f.Hash[:]), Size: len(b)}
	o.URL = FilePath(info, contract.VocabularyFile{Name: o.Name, Blake3: o.Blake3})
	return o
}

// sizeText is n bytes in words: "512 bytes", "2.1 kB", "956 kB", "25.5 MB".
func sizeText(n int) string {
	switch {
	case n < 1000:
		return strconv.Itoa(n) + " bytes"
	case n < 10_000:
		return strconv.FormatFloat(float64(n)/1e3, 'f', 1, 64) + " kB"
	case n < 1_000_000:
		return strconv.Itoa((n+500)/1000) + " kB"
	}
	return strconv.FormatFloat(float64(n)/1e6, 'f', 1, 64) + " MB"
}

// SizeText is the stored file's size in words.
func (f StoredFile) SizeText() string { return sizeText(f.Size) }

// workerConfig is what /sw.js gives the worker: the release, its assets,
// the server's files it links and the vocabulary it offers.
type workerConfig struct {
	Assets         string       `json:"assets"`
	Release        string       `json:"release"`
	DecoderVersion string       `json:"decoder_version"`
	DataMonth      string       `json:"data_month"`
	ArtifactHash   string       `json:"artifact_hash"`
	Files          []workerFile `json:"files"`
	// Landing is whether the server opens / on an inventory of its own
	// (landingOffered): the landing is then the server's answer, but for
	// a visitor's file.
	Landing bool `json:"landing,omitempty"`
	// Catalog is the server's catalog, nil for none: it is not published,
	// but while the server has one the browser compiles none (ADR 0023).
	Catalog *workerFile `json:"catalog,omitempty"`
	// Stock are the server's stock sources, each its name and what it
	// holds: never published, but the page's fit asks the server for
	// their stock while the server holds the catalog (ADR 0019).
	Stock []workerFile `json:"stock,omitempty"`
	// ServerOnly are the server's files its headers keep on the server
	// (#440), each its name, kind and version: never published, so Files
	// holds only what the worker may fetch, and the browser links no file
	// that needs one of these.
	ServerOnly []workerFile `json:"server_only,omitempty"`
	EPA        *Offer       `json:"epa,omitempty"`
	// Elements are the data month's public elements, which the worker
	// lays a VIN's decode out by and names a translation's unchecked
	// qualifiers by; ErrorTexts its error codes' texts, by code.
	Elements   contract.Elements `json:"elements,omitempty"`
	ErrorTexts map[int]string    `json:"error_texts,omitempty"`
	// DataRelease is the page's link to the data month's nitrovin-data
	// release, which only the server's build can name.
	DataRelease string `json:"data_release,omitempty"`
}

// workerFile is one of the server's files, what /v1/info says of it that
// the browser's pages read (configFile writes it, served reads it back).
// Spine, Vehicles and FiledUnder are the catalog's: the spine its part
// types are on, which part-number mode lists before any fit; its vehicle
// vocabulary, or vpic, which the browser's lines page filters on
// (catalogLines); and its filed-under vocabulary, whose headings the part
// types dialog takes (headingVocabulary). Holds is a stock source's kind,
// shelf or yard, and Fields the fields its header declares, which the
// page prints as columns (#390). ServerOnly is a server-only catalog's
// (#443), whose lines the pages neither link nor ask for. Each is "", and
// absent, for every other file, and URL for a file the server does not
// publish.
type workerFile struct {
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	Version    string   `json:"version"`
	Blake3     string   `json:"blake3"`
	URL        string   `json:"url,omitempty"`
	Spine      string   `json:"spine,omitempty"`
	Vehicles   string   `json:"vehicles,omitempty"`
	FiledUnder string   `json:"filed_under,omitempty"`
	Holds      string   `json:"holds,omitempty"`
	Fields     []string `json:"fields,omitempty"`
	Pin        []string `json:"pin,omitempty"`
	ServerOnly bool     `json:"server_only,omitempty"`
}

// configFile is f, a file as /v1/info lists it, as the worker's config
// carries it, without a URL. It and served are one pair: a field the
// pages read of a server's file is added to both, here.
func configFile(f contract.VocabularyFile) workerFile {
	w := workerFile{Name: f.Name, Kind: f.Kind, Version: f.Version, Blake3: f.Blake3, Spine: f.Spine, Vehicles: f.Vehicles, FiledUnder: f.FiledUnder, ServerOnly: f.ServerOnly}
	if f.StockCounts != nil {
		w.Holds, w.Fields, w.Pin = f.Source, f.Fields, f.Pin
	}
	return w
}

// served is w as /v1/info lists the file, of kind kind: configFile's
// inverse, over the fields the config carries.
func (w workerFile) served(kind vocab.Kind) contract.VocabularyFile {
	f := contract.VocabularyFile{Name: w.Name, Kind: string(kind), Version: w.Version, Blake3: w.Blake3, Spine: w.Spine, Vehicles: w.Vehicles, FiledUnder: w.FiledUnder, ServerOnly: w.ServerOnly}
	if kind == vocab.KindStock {
		f.StockCounts = &contract.StockCounts{Source: w.Holds, Fields: w.Fields, Pin: w.Pin}
	}
	return f
}

// BrowserConfig is what the server gives the browser's pages
// (ReadWorkerConfig): the Info the worker describes (the release, its
// elements and the server's files, what a Library links), the
// vocabulary the server offers, nil for none, the page's link to the
// data month's release, and the data's error-code texts, by code: what
// the worker's module cannot know itself.
type BrowserConfig struct {
	Info        contract.Info
	Offer       *Offer
	DataRelease string
	ErrorTexts  map[int]string
}

// ReadWorkerConfig reads a worker's config, /sw.js's. The server's
// catalog and stock, which it does not publish, are among Info's
// vocabularies, of kinds catalog and stock: the catalog with its spine,
// its vehicle vocabulary and its filed-under vocabulary, as /v1/info
// lists them, a stock source with what it holds.
func ReadWorkerConfig(config []byte) (BrowserConfig, error) {
	var c workerConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return BrowserConfig{}, err
	}
	info := contract.Info{DecoderVersion: c.DecoderVersion, DataMonth: c.DataMonth, ArtifactHash: c.ArtifactHash, Elements: c.Elements, Vocabularies: []contract.VocabularyFile{}}
	for _, f := range c.Files {
		info.Vocabularies = append(info.Vocabularies, f.served(vocab.Kind(f.Kind)))
	}
	if f := c.Catalog; f != nil {
		info.Vocabularies = append(info.Vocabularies, f.served(vocab.KindCatalog))
	}
	for _, f := range c.Stock {
		info.Vocabularies = append(info.Vocabularies, f.served(vocab.KindStock))
	}
	for _, f := range c.ServerOnly {
		v := f.served(vocab.Kind(f.Kind))
		v.ServerOnly = true
		info.Vocabularies = append(info.Vocabularies, v)
	}
	return BrowserConfig{Info: info, Offer: c.EPA, DataRelease: c.DataRelease, ErrorTexts: c.ErrorTexts}, nil
}

// serviceWorker answers /sw.js: the release's worker. Its bytes name the
// release and the server's files, so a new release, or a server restarted
// with other files, is a new worker, which the browser installs beside
// the old one and starts once the old one's pages close, or at once when
// the visitor asks for it (Update now). A stock file the server reads
// again while it runs (ADR 0029) is not one: the bytes say what a stock
// source holds and declares, never its version or hash. It is never
// cached without asking (no-cache), and it alone may run WebAssembly.
func (h *Handler) serviceWorker(w http.ResponseWriter, info contract.Info) error {
	base := assetsPath(Release(info))
	c := workerConfig{
		Assets: base, Release: Release(info), DecoderVersion: info.DecoderVersion, DataMonth: info.DataMonth, ArtifactHash: info.ArtifactHash,
		Files: []workerFile{}, Landing: h.landingOffered(), EPA: h.offered(), Elements: info.Elements, ErrorTexts: h.errorTexts, DataRelease: h.links(info).DataRelease,
	}
	for _, f := range info.Vocabularies {
		if f.Kind == string(vocab.KindCatalog) {
			// Not published: the browser needs to know there is one, and
			// what the pages read of it (workerFile).
			w := configFile(f)
			c.Catalog = &w
			continue
		}
		if f.Kind == string(vocab.KindStock) {
			// Never published: a browser loads stock of its own. It only
			// needs to know what the server's fit can ask of it, and the
			// fields its header declares, the columns of its print. Its
			// version and hash, which no page reads, change with every
			// reload, and would make each one a new worker.
			if f.StockCounts != nil {
				w := configFile(f)
				w.Version, w.Blake3 = "", ""
				c.Stock = append(c.Stock, w)
			}
			continue
		}
		if f.ServerOnly {
			// Never published (#440): the browser learns only that it
			// is there, what it is, and so what cannot link without it.
			c.ServerOnly = append(c.ServerOnly, workerFile{Name: f.Name, Kind: f.Kind, Version: f.Version})
			continue
		}
		w := configFile(f)
		w.URL = FilePath(info, f)
		c.Files = append(c.Files, w)
	}
	config, err := json.Marshal(c)
	if err != nil {
		panic(err)
	}
	imports, err := json.Marshal([]string{base + "/" + execName, base + "/" + diskName, base + "/worker.js"})
	if err != nil {
		panic(err)
	}
	body := "// nitrovin's Service Worker, release " + c.Release + " (ADR 0013): the vocabulary pages run\n" +
		"// in the browser as WebAssembly, over the files it holds. worker.js says how.\n" +
		"self.nitrovinConfig = " + string(config) + ";\n" +
		"importScripts(..." + string(imports) + ");\n"
	w.Header().Set("Content-Security-Policy", workerCSP)
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write([]byte(body))
	return nil
}
