// Package ui serves nitrovin's page (ADR 0013, ADR 0031): the landing at
// /, the Service Worker at /sw.js and everything under /ui, html/template
// pages. Like the routes, which are outside the /v1 contract and
// openapi.yaml, its Go API is free to change.
//
// `nitrovin serve` runs the Handler against its decoder and loaded files
// (New); the browser's Service Worker runs the same pages, built with
// Go's toolchain to WebAssembly (cmd/nitrovin-sw), against the files the
// browser holds and the server's (NewInBrowser, a Library). So the
// package never imports the artifact, the decoder or pkg/nitrovin: what a
// page answers from is an interface, and the package builds for js/wasm.
//
// Every route answers a whole page, so every page works without
// JavaScript; landing.js and files.js only enhance links and forms that
// already work, and landing.js swaps the lanes section in from its own
// route. Every response carries CSP, script-src 'self' among it. Errors
// carry real status codes, and a page request gets the one full-page
// error template, unknown paths included. The page's assets, its
// stylesheet and scripts, are served under /ui/r/<release>/, immutable
// for a year: a new release is a new URL. So are what a Service Worker
// needs of the server to translate in the browser: the data month's
// spine bundle (SpinePath), each file the server loaded (FilePath), and
// EPA's vocabulary, which the page offers to load into the browser
// (Offer).
package ui

import (
	"bytes"
	"cmp"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// CSP is every /ui response's Content-Security-Policy: nothing but the
// server's own scripts, styles and connections, no inline script or style.
// WebAssembly runs in the Service Worker, whose own script alone carries
// 'wasm-unsafe-eval' (ADR 0013).
const CSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; worker-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// immutable is an asset's Cache-Control: its URL names its release, so it
// never changes.
const immutable = "public, max-age=31536000, immutable"

// ReleaseHeader names the release (Release) answering on every response
// of the Handler's, pages, assets, /sw.js and errors alike: the browser's
// Service Worker reads it on the server's answers, and steps aside once
// the server runs another release than its own (ADR 0013).
const ReleaseHeader = "Nitrovin-Release"

//go:embed *.html static
var files embed.FS

var tpl = template.Must(template.ParseFS(files, "*.html"))

// asset is one file served under /ui/r/<release>/.
type asset struct {
	contentType string
	body        []byte
}

// static are the files under /ui/r/<release>/, by name. sw.wasm and
// wasm_exec.js join them when the server has the worker's module
// (WithWorker).
var static = func() map[string]asset {
	read := func(name string) []byte {
		b, err := files.ReadFile("static/" + name)
		if err != nil {
			panic(err)
		}
		return b
	}
	return map[string]asset{
		"landing.css": {"text/css; charset=utf-8", read("landing.css")},
		"landing.js":  {"text/javascript; charset=utf-8", read("landing.js")},
		"files.js":    {"text/javascript; charset=utf-8", read("files.js")},
		"search.js":   {"text/javascript; charset=utf-8", read("search.js")},
		"story.js":    {"text/javascript; charset=utf-8", read("story.js")},
		"compile.js":  {"text/javascript; charset=utf-8", read("compile.js")},
		"disk.js":     {"text/javascript; charset=utf-8", read("disk.js")},
		"worker.js":   {"text/javascript; charset=utf-8", read("worker.js")},
	}
}()

// Pages is what the pages answer from, on the server and in the browser's
// Service Worker alike. Info is GET /v1/info's answer, whose release
// names the assets' URLs; Translate, List and Acceptance answer as
// /v1/translate, /v1/vocabularies and /v1/acceptance do.
type Pages interface {
	Info() contract.Info
	Translate(contract.TranslateRequest) (contract.Translation, error)
	List(contract.ListRequest) (contract.List, error)
	Acceptance(context.Context, contract.AcceptanceRequest) (contract.Acceptance, error)
}

// loadInfoer is a Pages whose Info measures drift on its first call, which
// is costly (the server's: model-qualifier drift, ADR 0015). LoadInfo is
// the same Info without that drift: the release, elements and files.
type loadInfoer interface {
	LoadInfo() contract.Info
}

// listAller is a Pages that also lists without the server-only rule
// (#440): the server's, which holds those files.
type listAller interface {
	ListAll(contract.ListRequest) (contract.List, error)
}

// listAll is what a page reads for the names its own answer carries:
// the Pages' ListAll when it has one, else its List.
func (h *Handler) listAll(req contract.ListRequest) (contract.List, error) {
	if l, ok := h.p.(listAller); ok {
		return l.ListAll(req)
	}
	return h.p.List(req)
}

// info is what a page that shows no drift reads: the Pages' LoadInfo when
// it has one, else its Info. Only the browser's files list, which shows
// each file's drift, reads Info itself.
func (h *Handler) info() contract.Info {
	if l, ok := h.p.(loadInfoer); ok {
		return l.LoadInfo()
	}
	return h.p.Info()
}

// Backend is what the server's pages answer from: its decoder and loaded
// files. Decode answers as GET /v1/decode/{vin} does: the Demo Yard's
// vehicles are named by their VINs' decodes.
//
// SpineBundle and File are what the server publishes under /ui/r/: the
// Service Worker forwards those paths to it.
type Backend interface {
	Pages
	Decode(contract.Request) (contract.Decode, error)
	// SpineBundle is the data month's spine bundle (vocab.WriteBundle),
	// published at SpinePath. The Handler asks for it once.
	SpineBundle() ([]byte, error)
	// File is the bytes of the loaded file Info's vocabularies list as
	// name, published at FilePath: bytes whose blake3 is the one Info
	// lists, or an error.
	File(name string) ([]byte, error)
}

// Worker is the browser's Service Worker module, the same pages built
// with Go's toolchain for js/wasm (cmd/nitrovin-sw, scripts/sw.sh), and
// the wasm_exec.js of the Go that built it. EPA is EPA's vocabulary
// (epa-vehicles.jsonl, scripts/epa.sh), which the page offers as a
// one-click load into the browser; nil for none.
type Worker struct {
	Module, Exec, EPA []byte
}

// Release is info's release as the Worker caches it
// (deploy/cloudflare/worker): the decoder version, data month and artifact
// hash, joined by "/".
func Release(info contract.Info) string {
	return info.DecoderVersion + "/" + info.DataMonth + "/" + info.ArtifactHash
}

// assetsPrefix starts every asset's path; the release and the file's name
// follow.
const assetsPrefix = "/ui/r/"

// assetsPath is the path release's assets are under, each part of the
// release escaped as one path segment.
func assetsPath(release string) string {
	parts := strings.Split(release, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return assetsPrefix + strings.Join(parts, "/")
}

// spineName is the spine bundle's name among a release's assets, and
// filesDir the directory of the loaded files'.
const (
	spineName = "spine.json"
	filesDir  = "vocab/"
)

// SpinePath is the path of the spine bundle of info's release, immutable:
// /ui/r/<release>/spine.json.
func SpinePath(info contract.Info) string {
	return assetsPath(Release(info)) + "/" + spineName
}

// FilePath is the path loaded file f of info is published at, immutable:
// /ui/r/<release>/vocab/<blake3>/<name>.jsonl. The release does not name
// the files a server loads, so the file's blake3 is in the path too: a
// server restarted with another file under the same name publishes it at
// another URL.
func FilePath(info contract.Info, f contract.VocabularyFile) string {
	return assetsPath(Release(info)) + "/" + filesDir + url.PathEscape(f.Blake3) + "/" + url.PathEscape(f.Name) + ".jsonl"
}

// Handler serves the pages. It is safe for concurrent use when what it
// answers from is.
type Handler struct {
	p Pages
	// b is the server's Backend, nil in the browser.
	b Backend
	// lib is the browser's files, nil on the server.
	lib *Library
	// worker is the Service Worker's module, nil on the server when it
	// has none and in the browser.
	worker *Worker
	// tale is the deployer's story, served at /ui/story (story.go); nil for
	// none, and always nil in the browser.
	tale *Story
	// offer is the vocabulary the page offers to load into the browser,
	// EPA's, nil for none; on the server, read on first need.
	offer func() *Offer
	log   *log.Logger
	// spine is the Backend's spine bundle, asked for once.
	spine func() ([]byte, error)
	// routes are the pages by path, and posts the forms that change
	// something, by path.
	routes, posts map[string]route
	// yard is the Demo Yard, read on first need, and yardScore its
	// acceptance, scored until once it succeeds (vehicles.go, keptOnce);
	// both nil in the browser, which never scores it.
	yard      func() (*yardData, error)
	yardScore func() (*yardScored, error)
	// clock is the time a stock source's score is measured by (landing.go),
	// time.Now when nil; kept, its scores (stockscore.go).
	clock func() time.Time
	kept  keptScores
	// choices are the stock sources' vocabulary choices guessed, by
	// source (sourceChoice).
	choices sync.Map
	// rowFields are the row fields the first rows of a stock source that
	// declares none hold, by name (sourceRows).
	rowFields sync.Map
	// searchVocab is what the vehicle vocabularies and vPIC call
	// vehicles, read once; demoSearch the Demo Yard's search index, built
	// until once it succeeds (keptOnce), nil
	// in the browser; files the visitor's files' indexes, the browser's;
	// stockIx the last searched kept stock scores' indexes, scans the
	// bounded reads of stock sources not scored, and indexBuilds how
	// many kept scores' indexes were built (search.go); scoreIDs numbers
	// the stock scores.
	searchVocab func() (*searchVocab, error)
	demoSearch  func() (*demoSearch, error)
	files       fileSearches
	stockIx     indexCache
	scans       indexCache
	indexBuilds atomic.Int64
	scoreIDs    atomic.Uint64
}

// route answers one page: the view, or the error the page shows instead.
type route func(r *http.Request) (view, error)

// view is what a route answers: its body, a template of the package's
// templates with its data, drawn in the layout (landing.html's
// landing-page), and the page's title and status (0 is 200). A location
// other than "" redirects there with status instead.
type view struct {
	title    string
	template string
	data     any
	status   int
	location string
	// raw is a body answered as it is, of type rawType, in no template.
	raw     []byte
	rawType string
	// plain is a page that needs no script: its layout links the
	// stylesheet alone (the decoder).
	plain bool
	// script is the one script a plain page loads, by its file's name
	// (story.js); "" for none.
	script string
	// robots asks search engines to neither keep the page nor follow its
	// links (X-Robots-Tag).
	robots bool
}

// New is the server's handler of /, /sw.js and /ui answering from b. A
// route's fault and a panic are logged to log.
func New(b Backend, log *log.Logger) *Handler {
	h := &Handler{p: b, b: b, log: log, spine: sync.OnceValues(b.SpineBundle), routes: map[string]route{}, posts: map[string]route{}}
	h.yard = sync.OnceValues(h.readYard)
	h.yardScore = keptOnce(h.scoreYard)
	h.searchVocab = sync.OnceValues(h.buildSearchVocab)
	h.demoSearch = keptOnce(h.buildDemoSearch)
	h.initSearch()
	h.pageRoutes()
	return h
}

// keptOnce is f's first success, kept for every later call; a failure is
// not kept, so the call after it runs f again. A scoring the server
// refuses for now, its batch budget full (#busy, #465), must not stay
// refused while the server runs. Calls at once wait for the one running.
func keptOnce[T any](f func() (T, error)) func() (T, error) {
	var (
		mu   sync.Mutex
		done bool
		kept T
	)
	return func() (T, error) {
		mu.Lock()
		defer mu.Unlock()
		if !done {
			v, err := f()
			if err != nil {
				return v, err
			}
			kept, done = v, true
		}
		return kept, nil
	}
}

// NewInBrowser is the Service Worker's handler, answering from the files
// the browser holds and the server's it links (Library), with what the
// server gave it (ReadWorkerConfig).
func NewInBrowser(lib *Library, c BrowserConfig, log *log.Logger) *Handler {
	h := &Handler{p: lib, lib: lib, offer: func() *Offer { return c.Offer }, log: log, routes: map[string]route{}, posts: map[string]route{}}
	h.searchVocab = sync.OnceValues(h.buildSearchVocab)
	h.initSearch()
	h.pageRoutes()
	return h
}

// WithWorker gives the server's handler the Service Worker's module: it
// then serves /sw.js and the module, and the page offers browser files,
// and EPA's vocabulary as a one-click load when w has it and it is of
// the server's data month.
func (h *Handler) WithWorker(w Worker) *Handler {
	h.worker = &w
	h.offer = nil
	if len(w.EPA) > 0 {
		h.offer = sync.OnceValue(func() *Offer { return h.epaOffer(w.EPA) })
	}
	return h
}

// offered is the vocabulary the handler offers, nil for none.
func (h *Handler) offered() *Offer {
	if h.offer == nil {
		return nil
	}
	return h.offer()
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", CSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// A page's URL can name what only this browser holds (an inventory
	// file, a vocabulary's entry): no request the page makes says it
	// (#429). The worker's answers are these too; the layout's meta
	// says the same.
	w.Header().Set("Referrer-Policy", "no-referrer")
	var known *contract.Info // the release answering, nil until it is known: the page then links no assets
	defer func() {
		if v := recover(); v != nil {
			if v == http.ErrAbortHandler {
				panic(v)
			}
			h.log.Printf("panic serving %s %s: %v\n%s", r.Method, r.URL.EscapedPath(), v, contract.PanicStack(v))
			h.fail(w, known, &pageError{Status: http.StatusInternalServerError, Message: fmt.Sprint("nitrovin failed: ", v)})
		}
	}()
	info := h.info()
	known = &info
	w.Header().Set(ReleaseHeader, Release(info))

	if rest, ok := strings.CutPrefix(r.URL.Path, assetsPrefix); ok && h.b != nil {
		h.asset(w, r, known, rest)
		return
	}
	if r.URL.Path == swPath && h.b != nil && h.worker != nil {
		if !getOrHead(w, r) {
			h.fail(w, known, &pageError{Status: http.StatusMethodNotAllowed, Message: swPath + " takes GET, not " + r.Method + "."})
			return
		}
		if err := h.serviceWorker(w, info); err != nil {
			h.fail(w, known, h.pageError(err))
		}
		return
	}
	if isGone(r.URL.Path) {
		h.fail(w, known, h.gone(r))
		return
	}
	answer, ok := h.routes[r.URL.Path]
	post, posted := h.posts[r.URL.Path]
	switch {
	case !ok && !posted:
		h.fail(w, known, &pageError{Status: http.StatusNotFound, Message: "There is no page at " + r.URL.Path + "."})
		return
	case posted && r.Method == http.MethodPost:
		answer = post
	case posted:
		w.Header().Set("Allow", http.MethodPost)
		h.fail(w, known, &pageError{Status: http.StatusMethodNotAllowed, Message: r.URL.Path + " takes POST, not " + r.Method + "."})
		return
	case !getOrHead(w, r):
		h.fail(w, known, &pageError{Status: http.StatusMethodNotAllowed, Message: r.URL.Path + " takes GET, not " + r.Method + "."})
		return
	}
	v, err := answer(r)
	if err != nil {
		h.fail(w, known, h.pageError(err))
		return
	}
	if v.location != "" {
		http.Redirect(w, r, v.location, v.status)
		return
	}
	if v.robots {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	}
	if v.raw != nil {
		w.Header().Set("Content-Type", v.rawType)
		w.Header().Set("Content-Length", strconv.Itoa(len(v.raw)))
		_, _ = w.Write(v.raw)
		return
	}
	h.render(w, known, v)
}

// getOrHead reports whether r is a GET or HEAD, else sets the Allow header
// its refusal carries.
func getOrHead(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	w.Header().Set("Allow", "GET, HEAD")
	return false
}

// asset serves rest, the path after /ui/r/: a file of info's release,
// immutable. A file of another release is not found, so no cache ever
// holds one under the wrong release.
func (h *Handler) asset(w http.ResponseWriter, r *http.Request, info *contract.Info, rest string) {
	release := Release(*info)
	var contentType string
	var body func() ([]byte, error)
	e := &pageError{Status: http.StatusNotFound, Message: "This release of nitrovin (" + release + ") has no file " + r.URL.Path +
		". A page from an earlier release asks for its own release's files: reload it."}
	if name, ok := strings.CutPrefix(rest, release+"/"); ok {
		contentType, body, e = h.published(*info, name, e)
	}
	if e != nil {
		h.fail(w, info, e)
		return
	}
	if !getOrHead(w, r) {
		h.fail(w, info, &pageError{Status: http.StatusMethodNotAllowed, Message: r.URL.Path + " takes GET, not " + r.Method + "."})
		return
	}
	b, err := body()
	if err != nil {
		h.fail(w, info, h.pageError(err))
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", immutable)
	if strings.HasSuffix(r.URL.Path, "/"+compilerName) {
		// The catalog compiler is a dedicated worker, which runs
		// WebAssembly under its own script's policy (ADR 0023).
		w.Header().Set("Content-Security-Policy", workerCSP)
	}
	_, _ = w.Write(b)
}

// published is the asset name of info's release: its content type and
// what gives its bytes, or the page error saying it is not there, missing
// when name is no asset's at all.
func (h *Handler) published(info contract.Info, name string, missing *pageError) (string, func() ([]byte, error), *pageError) {
	if a, ok := static[name]; ok {
		return a.contentType, func() ([]byte, error) { return a.body, nil }, nil
	}
	if name == spineName {
		return "application/json", h.spine, nil
	}
	if h.worker != nil {
		switch name {
		case moduleName:
			return "application/wasm", func() ([]byte, error) { return h.worker.Module, nil }, nil
		case execName:
			return "text/javascript; charset=utf-8", func() ([]byte, error) { return h.worker.Exec, nil }, nil
		}
	}
	rest, ok := strings.CutPrefix(name, filesDir)
	hash, file, ok2 := strings.Cut(rest, "/")
	fileName, ok3 := strings.CutSuffix(file, ".jsonl")
	if !ok || !ok2 || !ok3 {
		return "", nil, missing
	}
	if o := h.offered(); o != nil && fileName == o.Name && hash == o.Blake3 {
		return "application/jsonl", func() ([]byte, error) { return h.worker.EPA, nil }, nil
	}
	for _, f := range info.Vocabularies {
		if f.Name != fileName {
			continue
		}
		if f.Kind == string(vocab.KindCatalog) {
			// A catalog is often licensed, and no page reads one: it stays
			// on its server.
			return "", nil, &pageError{Status: http.StatusNotFound, Message: "This nitrovin publishes no catalog: " + fileName + " stays on the server."}
		}
		if f.Kind == string(vocab.KindStock) {
			// No page reads stock: a fit serves it.
			return "", nil, &pageError{Status: http.StatusNotFound, Message: "This nitrovin publishes no stock file: " + fileName + " stays on the server."}
		}
		if f.ServerOnly {
			// Its header marks it server-only (#440): it answers here, and
			// never leaves as a file.
			return "", nil, &pageError{Status: http.StatusNotFound, Message: "This nitrovin publishes no server-only file: " + fileName + " stays on the server."}
		}
		if f.Blake3 != hash {
			return "", nil, &pageError{Status: http.StatusNotFound, Message: "This nitrovin's " + fileName +
				" is another file now (blake3 " + f.Blake3 + "): reload the page."}
		}
		return "application/jsonl", func() ([]byte, error) { return h.b.File(fileName) }, nil
	}
	return "", nil, &pageError{Status: http.StatusNotFound, Message: "This nitrovin has no file named " + fileName +
		" loaded now: reload the page."}
}

// pageError is what a page shows instead of its answer: a status, and
// what went wrong in words.
type pageError struct {
	Status  int
	Message string
	// Words is the page's heading in plain words, "" for the status's
	// text; Back where its link goes, "" for /, and BackLabel its words.
	Words, Back, BackLabel string
	// RetryAfter is the seconds a refusal for now says to wait before
	// asking again (a #busy problem's retry_after), sent as Retry-After;
	// 0 for none.
	RetryAfter int
}

// Heading is the error page's heading in plain words: Words, else what
// its status means to a visitor; the status itself is the page's badge.
func (e *pageError) Heading() string {
	if e.Words != "" {
		return e.Words
	}
	switch e.Status {
	case http.StatusBadRequest:
		return "nitrovin cannot read this request"
	case http.StatusNotFound:
		return "There is nothing here"
	case http.StatusMethodNotAllowed:
		return "This page does not take that"
	case http.StatusConflict:
		return "That clashes with what nitrovin holds"
	case http.StatusGone:
		return "This page is gone"
	case http.StatusUnprocessableEntity:
		return "nitrovin cannot keep that as it is"
	case http.StatusInsufficientStorage:
		return "This browser has no room for it"
	case http.StatusBadGateway, http.StatusServiceUnavailable:
		return "nitrovin cannot reach what it needs"
	case http.StatusInternalServerError:
		return "nitrovin failed"
	}
	return e.Title()
}

// BackHref is where the error page's link goes: Back, else /.
func (e *pageError) BackHref() string { return cmp.Or(e.Back, homePath) }

// BackText is the error page's link's words.
func (e *pageError) BackText() string { return cmp.Or(e.BackLabel, "Go to nitrovin’s page") }

func (e *pageError) Error() string { return e.Message }

// Title is the status's text: "Not Found".
func (e *pageError) Title() string { return http.StatusText(e.Status) }

// pageError is err as a page shows it: a *contract.Problem's status and
// detail, and anything else a fault in nitrovin, logged.
func (h *Handler) pageError(err error) *pageError {
	if e, ok := errors.AsType[*pageError](err); ok {
		return e
	}
	if p, ok := errors.AsType[*contract.Problem](err); ok && p.Type != contract.Internal {
		return &pageError{Status: p.Status, Message: p.Detail, RetryAfter: p.RetryAfter}
	}
	h.log.Printf("ui: %v", err)
	return &pageError{Status: http.StatusInternalServerError, Message: "nitrovin failed: " + err.Error()}
}

// errorPage is what the error page renders: the error, and the foot of
// the release answering.
type errorPage struct {
	*pageError
	footView
}

// fail answers e: the error page. info is the release answering, nil
// when it is not known: its foot then names none.
func (h *Handler) fail(w http.ResponseWriter, info *contract.Info, e *pageError) {
	if e.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(e.RetryAfter))
	}
	h.render(w, info, view{title: e.Title(), template: "error-page", data: errorPage{e, footOf(info)}, status: e.Status})
}

// layout is what the layout template renders: the view's body, and what
// the release answering links and says.
type layout struct {
	Title string
	// Assets is the path of the release's assets, "" for a page that
	// links none.
	Assets string
	// Scripts is whether the page loads the landing's scripts.
	Scripts bool
	// Script is the one script of a page that loads the landing's none.
	Script string
	Body   template.HTML
}

// apiDocs is the API's documentation for the build that answers info: at
// its release's tag, else on main.
func apiDocs(info *contract.Info) string {
	ref := "main"
	if info != nil {
		if tag := releaseTagOf(info.DecoderVersion); tag != "" {
			ref = tag
		}
	}
	return repoURL + "/blob/" + ref + "/docs/api/README.md"
}

// render writes v, its body drawn in the layout, rendered whole before
// anything is written, so a template's fault is a clean 500.
func (h *Handler) render(w http.ResponseWriter, info *contract.Info, v view) {
	status := cmp.Or(v.status, http.StatusOK)
	var body bytes.Buffer
	if err := tpl.ExecuteTemplate(&body, v.template, v.data); err != nil {
		panic(fmt.Errorf("template %s: %w", v.template, err))
	}
	page := layout{Title: v.title, Scripts: !v.plain, Script: v.script, Body: template.HTML(body.String())}
	if info != nil {
		page.Assets = assetsPath(Release(*info))
	}
	var out bytes.Buffer
	if err := tpl.ExecuteTemplate(&out, "landing-page", page); err != nil {
		panic(fmt.Errorf("template landing-page: %w", err))
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(out.Len()))
	w.WriteHeader(status)
	_, _ = w.Write(out.Bytes())
}
