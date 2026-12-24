package ui

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// The browser's Service Worker (ADR 0013) as the server gives it: /sw.js,
// the release's worker, whose config names the release, its assets, the
// server's files it links and the vocabulary it offers; and the worker's
// assets. worker.js says what the worker answers and why.

const (
	// moduleName and execName are the worker's module and Go's
	// wasm_exec.js among a release's assets; diskName the worker's
	// IndexedDB, which compilerName, the catalog compiler's dedicated
	// worker, opens too.
	moduleName   = "sw.wasm"
	execName     = "wasm_exec.js"
	diskName     = "disk.js"
	compilerName = "compile.js"
)

// workerCSP is /sw.js's Content-Security-Policy, the worker's: the
// server's own scripts and connections, and WebAssembly, which no page is
// allowed.
const workerCSP = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'"

// needsBrowser is what the server says of the browser's own files.
const needsBrowser = "Files you load are kept in your browser (IndexedDB) and read there by WebAssembly in a Service Worker, so they are never uploaded: " +
	"this needs JavaScript, and a page the Service Worker controls. This server holds none of them. Open /inventory and its Your own files to load files."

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
	// Landing is whether the server opens the landing on an inventory of its own
	// (landingOffered): the landing is then the server's answer, but for
	// a visitor's file.
	Landing bool `json:"landing,omitempty"`
	// Catalog is the server's catalog, nil for none: it is not published,
	// but while the server has one the browser compiles none (ADR 0023).
	Catalog *workerFile `json:"catalog,omitempty"`
	// Stock are the server's stock sources, each its name and what it
	// holds: never published, but the landing the browser draws offers
	// each as an inventory, which the server scores.
	Stock []workerFile `json:"stock,omitempty"`
	// ServerOnly are the server's files its headers keep on the server
	// (#440), each its name, kind and version: never published, so Files
	// holds only what the worker may fetch, and the browser links no file
	// that needs one of these.
	ServerOnly []workerFile `json:"server_only,omitempty"`
	EPA        *Offer       `json:"epa,omitempty"`
	// Elements are the data month's public elements, which the worker
	// names a translation's unchecked qualifiers by.
	Elements contract.Elements `json:"elements,omitempty"`
}

// workerFile is one of the server's files, what /v1/info says of it that
// the browser's pages read (configFile writes it, served reads it back).
// Spine, Vehicles and FiledUnder are the catalog's: the spine its part
// types are on, its vehicle vocabulary, or vpic, and its filed-under
// vocabulary, which a browser's own files link against. Holds is a stock
// source's kind, shelf or yard, and Label, Fields and Pin what its header
// declares. ServerOnly is a server-only catalog's (#443). Each is "", and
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
	Label      string   `json:"label,omitempty"`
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
		w.Holds, w.Label, w.Fields, w.Pin = f.Source, f.Label, f.Fields, f.Pin
	}
	return w
}

// served is w as /v1/info lists the file, of kind kind: configFile's
// inverse, over the fields the config carries.
func (w workerFile) served(kind vocab.Kind) contract.VocabularyFile {
	f := contract.VocabularyFile{Name: w.Name, Kind: string(kind), Version: w.Version, Blake3: w.Blake3, Spine: w.Spine, Vehicles: w.Vehicles, FiledUnder: w.FiledUnder, ServerOnly: w.ServerOnly}
	if kind == vocab.KindStock {
		f.StockCounts = &contract.StockCounts{Source: w.Holds, Label: w.Label, Fields: w.Fields, Pin: w.Pin}
	}
	return f
}

// BrowserConfig is what the server gives the browser's pages
// (ReadWorkerConfig): the Info the worker describes (the release, its
// elements and the server's files, what a Library links), and the
// vocabulary the server offers, nil for none: what the worker's module
// cannot know itself.
type BrowserConfig struct {
	Info  contract.Info
	Offer *Offer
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
	return BrowserConfig{Info: info, Offer: c.EPA}, nil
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
		Files: []workerFile{}, Landing: h.landingOffered(), EPA: h.offered(), Elements: info.Elements,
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
			// Never published: the browser only needs to know its name
			// and what it holds, which the landing offers. Its version and
			// hash, which no page reads, change with every reload, and
			// would make each one a new worker.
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
