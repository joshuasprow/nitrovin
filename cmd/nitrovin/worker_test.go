package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/serviceworker"
	"github.com/chromedp/chromedp"

	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/ui"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// The browser's Service Worker (ADR 0013), in headless Chrome or Chromium
// with a fresh profile: it loads files the server never sees, answers
// what the server answers for the same files, recovers when the browser
// stops it, starts cold from stored indexes, and a hard reload says it is
// paused.

// wireLog serves h and records every request the server gets: method,
// path and query, the body it carried, its Referer and every header.
type wireLog struct {
	h    http.Handler
	mu   sync.Mutex
	seen []wireRequest
	// swTail, when not "", is added to /sw.js: another worker, as a new
	// release or a restart with other files makes.
	swTail string
	// cutDecodes drops the connection of every request for a decode
	// (/v1/decode), as an unreachable server does.
	cutDecodes bool
}

type wireRequest struct {
	method, target string
	body           int
	data           string
	referer        string
	header         http.Header
}

func (l *wireLog) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	l.mu.Lock()
	l.seen = append(l.seen, wireRequest{r.Method, r.URL.RequestURI(), len(body), string(body), r.Referer(), r.Header.Clone()})
	tail, cut := l.swTail, l.cutDecodes
	l.mu.Unlock()
	if cut && strings.HasPrefix(r.URL.Path, "/v1/decode/") {
		if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
			_ = conn.Close()
		}
		return
	}
	if r.URL.Path != "/sw.js" || tail == "" {
		l.h.ServeHTTP(w, r)
		return
	}
	rec := httptest.NewRecorder()
	l.h.ServeHTTP(rec, r)
	for k, vs := range rec.Result().Header {
		w.Header()[k] = vs
	}
	w.Header().Del("Content-Length")
	w.WriteHeader(rec.Code)
	_, _ = w.Write(append(rec.Body.Bytes(), tail...))
}

func (l *wireLog) all() []wireRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.seen)
}

// buildWorker is the module as a release builds it (scripts/sw.sh), built
// twice, once per test binary, the two builds held to the same bytes.
func buildWorker(t *testing.T) ui.Worker {
	t.Helper()
	w, err := builtWorker()
	if err != nil {
		t.Fatal(err)
	}
	return w
}

var builtWorker = sync.OnceValues(func() (ui.Worker, error) {
	var builds [2]ui.Worker
	for i := range builds {
		dir, err := os.MkdirTemp("", "nitrovin-sw")
		if err != nil {
			return ui.Worker{}, err
		}
		defer os.RemoveAll(dir)
		cmd := exec.Command("bash", "../../scripts/sw.sh", dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			return ui.Worker{}, fmt.Errorf("scripts/sw.sh: %v\n%s", err, out)
		}
		if builds[i].Module, err = os.ReadFile(filepath.Join(dir, "sw.wasm")); err != nil {
			return ui.Worker{}, err
		}
		if builds[i].Exec, err = os.ReadFile(filepath.Join(dir, "wasm_exec.js")); err != nil {
			return ui.Worker{}, err
		}
	}
	if !bytes.Equal(builds[0].Module, builds[1].Module) {
		return ui.Worker{}, errors.New("two builds of the module differ: it is not reproducible")
	}
	return builds[0], nil
})

// vocabServer serves the API with the embedded data and its error codes'
// texts, as serve does, and the files at paths loaded, with the worker's
// module when w is not nil.
func vocabServer(t *testing.T, w *ui.Worker, paths ...string) http.Handler {
	t.Helper()
	files, err := vocab.Open(paths...)
	if err != nil {
		t.Fatal(err)
	}
	return filesServer(t, w, files)
}

// seededServer is vocabServer with the seed built in loaded after the
// files at paths, as `serve --seed` loads it (#448).
func seededServer(t *testing.T, w *ui.Worker, paths ...string) http.Handler {
	t.Helper()
	seed, err := ui.Seed()
	if err != nil {
		t.Fatal(err)
	}
	files, err := vocab.OpenWith(seed, paths...)
	if err != nil {
		t.Fatal(err)
	}
	return filesServer(t, w, files)
}

// filesServer is vocabServer over files, opened already.
func filesServer(t *testing.T, w *ui.Worker, files []*vocab.File) http.Handler {
	t.Helper()
	d, err := nitrovin.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nitrovin.NewTranslator(d, files...)
	if err != nil {
		t.Fatal(err)
	}
	a, err := newAPI(loaded{d, tr}, log.New(io.Discard, "", 0), io.Discard, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if w != nil {
		a.ui.WithWorker(*w)
	}
	return a
}

// mainOf is the outer HTML of a page's main, from a server asked as the
// browser at base asks: the page's own URL is in it.
func mainOf(t *testing.T, h http.Handler, base, target string) string {
	t.Helper()
	r := httptest.NewRequest("GET", base+target, nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("%s: HTTP %d from the server", target, w.Code)
	}
	body := w.Body.String()
	start, end := strings.Index(body, `<main id="main"`), strings.Index(body, "</main>")
	if start < 0 || end < 0 {
		t.Fatalf("%s: no main in %s", target, body)
	}
	return body[start : end+len("</main>")]
}

// drawnMain is a function of a document, giving the outer HTML of its
// main as the server drew it: without what files.js fills in the own
// files' section or marks on it, and without the mark of a page the
// worker drew.
const drawnMain = `(doc => {
	const main = doc.getElementById("main").cloneNode(true);
	const own = main.querySelector("#files");
	if (own) {
		for (const a of [...own.attributes]) {
			if (a.name === "class" || a.name.startsWith("data-") && a.name !== "data-worker" && a.name !== "data-release") own.removeAttribute(a.name);
		}
		for (const id of ["own-panel", "own-state", "own-told"]) own.querySelector("#" + id).replaceChildren();
		// What files.js sets on the panel: the height it holds, and its
		// pause.
		const panel = own.querySelector("#own-panel");
		panel.removeAttribute("style");
		panel.removeAttribute("inert");
		panel.classList.remove("paused");
		const start = own.querySelector("[data-own-start]");
		if (start) {
			start.hidden = true;
			start.classList.remove("gone");
		}
	}
	return main.outerHTML;
})`

// mainHTML is the page's main as the server drew it (drawnMain).
func mainHTML(tb *tab) string {
	tb.t.Helper()
	return eval[string](tb, drawnMain+`(document)`)
}

// mainAs is the main in html, a page or its main alone, as this browser
// parses it, as the page's own is (mainHTML).
func mainAs(tb *tab, html string) string {
	tb.t.Helper()
	return eval[string](tb, drawnMain+`(new DOMParser().parseFromString(`+jsString(html)+`, "text/html"))`)
}

// ownFiles opens the landing's own files, where the browser's files are
// loaded and removed, and waits for the worker's panel in it: its first
// press starts the worker.
func (tb *tab) ownFiles() {
	tb.t.Helper()
	tb.wait("#files")
	// files.js offers Load your own files once it knows no worker is
	// installed, or starts the one that is: wait for either.
	open := eval[bool](tb, `new Promise(resolve => {
		const start = Date.now();
		(function poll() {
			const b = document.getElementById("own-open"), s = document.getElementById("files").dataset.state || "";
			if (b && !b.closest("[hidden]")) resolve(true);
			else if (s || Date.now() - start > 55000) resolve(false);
			else setTimeout(poll, 50);
		})();
	})`)
	if open {
		tb.do(chromedp.Click(chromedp.CSS("#own-open")))
	}
	tb.waitState("ready")
	tb.wait("#own-csv")
}

// stored are the names of the partner files the panel lists.
func storedNames(tb *tab) []string {
	tb.t.Helper()
	return eval[[]string](tb, `[...document.querySelectorAll("#own-stored .own-item")].map(li => li.dataset.name)`)
}

// TestWorker runs the worker in a fresh profile against a server that has
// loaded classics alone: the browser loads fleet (which maps into the
// server's classics), the parts spine and the part vocabulary listing in
// one batch, listing first, and a synthetic vocabulary of 150,000
// entries. The landing is then the worker's, never the server's, and
// draws what a server that loaded the same files draws. The files never
// reach the server. Set NITROVIN_COLD_START_BUDGET (say 1s) to hold the
// cold start of the worker's panel, which opens every file, to a budget;
// it is reported either way.
func TestWorker(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run the worker in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run the worker in a browser")
	}
	if testing.Short() {
		t.Skip("builds the module and loads 150,000 entries in a browser")
	}
	fixtureData(t)
	module := buildWorker(t)
	big := filepath.Join(t.TempDir(), "synthetic.jsonl")
	const entries = 150_000
	writeSynthetic(t, big, entries)
	const probe = "/ui/landing/files"

	wire := &wireLog{h: vocabServer(t, &module, filepath.Join(fixture, "classics.jsonl"))}
	srv := httptest.NewServer(wire)
	t.Cleanup(srv.Close)
	same := vocabServer(t, &module, fixture)

	tb := newTab(t, path, srv.URL, true)
	// The page starts no worker until Load your own files is pressed.
	tb.do(chromedp.Navigate(srv.URL + "/inventory"))
	tb.wait("#files")
	if state := eval[string](tb, `new Promise(resolve => setTimeout(() => resolve(document.getElementById("files").dataset.state || ""), 500))`); state != "" ||
		!eval[bool](tb, `navigator.serviceWorker.getRegistration("/").then(r => r === undefined)`) {
		t.Errorf("the page alone: worker state %q, or a worker registered; want none before it is asked for", state)
	}
	tb.ownFiles()
	if eval[bool](tb, `navigator.serviceWorker.controller === null`) {
		t.Fatal("ready, yet no worker controls the page")
	}

	// One batch, in an order that only links as a whole: listing maps onto
	// the parts spine, and fleet into the server's classics.
	start := time.Now()
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#own-jsonl"), []string{
		filepath.Join(fixture, "listing.jsonl"), filepath.Join(fixture, "fleet.jsonl"), filepath.Join(fixture, "parts.jsonl"),
	}))
	tb.waitPrefix("#own-told", "Loaded ")
	t.Logf("loaded the fixture batch in %v", time.Since(start).Round(time.Millisecond))
	tb.wait("#own-stored")
	if got := storedNames(tb); !slices.Equal(got, []string{"fleet", "listing", "parts"}) {
		t.Errorf("stored files %q; want fleet, listing, parts", got)
	}

	// The landing is the worker's once the browser holds a file, and
	// draws what a server with the same files draws: the server never
	// sees it.
	since := len(wire.all())
	tb.do(chromedp.Navigate(srv.URL + "/inventory"))
	tb.waitState("ready")
	if slices.ContainsFunc(wire.all()[since:], func(r wireRequest) bool { return r.target == "/inventory" }) {
		t.Error("/, files stored: the server answered it; want the worker")
	}
	if got, want := mainHTML(tb), mainAs(tb, mainOf(t, same, srv.URL, "/inventory")); got != want {
		t.Errorf("the worker's landing differs from the server's\nworker: %s\nserver: %s", got, want)
	}

	// A hard reload bypasses the worker: its files are paused.
	tb.call(func(ctx context.Context) error {
		_, err := chromedp.Call(ctx, page.Reload, page.ReloadParams{IgnoreCache: new(true)})
		return err
	})
	tb.waitState("paused")
	if n := tb.count("#own-csv"); n != 0 {
		t.Errorf("hard reload: a file input with no worker to take the files")
	}
	tb.do(chromedp.Navigate(srv.URL + "/inventory"))
	tb.ownFiles()

	// A load the worker never finishes (stopped mid-load) gives up after
	// the stall time, here 3 s, and stores nothing.
	eval[bool](tb, `(document.getElementById("files").dataset.stall = "3000", true)`)
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#own-jsonl"), []string{big}))
	time.Sleep(300 * time.Millisecond)
	tb.stopWorkers()
	tb.waitPrefix("#own-told", "Nothing was loaded: The load stalled")
	tb.do(chromedp.Navigate(srv.URL + "/inventory"))
	tb.ownFiles()
	if got := storedNames(tb); !slices.Equal(got, []string{"fleet", "listing", "parts"}) {
		t.Errorf("after a stalled load: stored files %q; want fleet, listing, parts", got)
	}

	// 150,000 entries, then cold starts: the worker stopped, its panel
	// asked for, which opens every file from its stored index.
	start = time.Now()
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#own-jsonl"), []string{big}))
	tb.waitPrefix("#own-told", "Loaded ")
	t.Logf("loaded %d synthetic entries (%d bytes) in %v", entries, fileSize(t, big), time.Since(start).Round(time.Millisecond))
	warm := tb.timeFetch(probe)
	var cold []float64
	for range 5 {
		tb.stopWorkers()
		f := tb.timeFetch(probe)
		cold = append(cold, f.MS)
		t.Logf("cold start: %.0f ms; worker: %s", f.MS, f.Timing)
	}
	sort.Float64s(cold)
	t.Logf("the panel over the 150,000-entry file, worker stopped first: cold start %.0f ms median (each %v); warm %.1f ms", cold[len(cold)/2], round(cold), warm.MS)
	if b := os.Getenv("NITROVIN_COLD_START_BUDGET"); b != "" {
		budget, err := time.ParseDuration(b)
		if err != nil {
			t.Fatal(err)
		}
		if med := time.Duration(cold[len(cold)/2] * float64(time.Millisecond)); med > budget {
			t.Errorf("cold start %v; budget %v", med, budget)
		}
	}

	// A new worker of the same release (here, /sw.js with other bytes)
	// installs beside the one in control and waits for this page to
	// close, and the old one keeps answering. It is no new release, so the
	// header offers no update.
	tb.do(chromedp.Navigate(srv.URL + "/inventory"))
	tb.waitState("ready")
	wire.mu.Lock()
	wire.swTail = "// the same release, other bytes\n"
	wire.mu.Unlock()
	eval[bool](tb, `navigator.serviceWorker.getRegistration().then(r => r.update()).then(() => true)`)
	tb.until("a worker waiting beside the active one", `window.waited || (navigator.serviceWorker.getRegistration().then(r => { window.waited = Boolean(r.waiting && r.active); }), false)`)
	eval[bool](tb, `new Promise(resolve => setTimeout(() => resolve(true), 1500))`)
	if got := eval[string](tb, `document.documentElement.dataset.update || ""`); got != "" {
		t.Errorf("a worker of the same release waiting: data-update %q; want no update offered", got)
	}
	if f := tb.timeFetch(probe); f.MS <= 0 {
		t.Error("with an update waiting, the worker does not answer")
	}

	// The files never reached the server: every request it got was a GET
	// or HEAD with no body, and none but for a release's asset named a
	// file the browser holds.
	var lines []string
	for _, r := range wire.all() {
		lines = append(lines, fmt.Sprintf("%s %s (%d bytes)", r.method, r.target, r.body))
		if (r.method != http.MethodGet && r.method != http.MethodHead) || r.body != 0 {
			t.Errorf("the server got %s %s with %d bytes of body", r.method, r.target, r.body)
		}
		if u, err := url.Parse(r.target); err == nil && !strings.HasPrefix(u.Path, "/ui/r/") {
			for _, name := range []string{"listing", "parts", "fleet", "synthetic"} {
				if strings.Contains(r.target, name) {
					t.Errorf("the server got %s, which names %s, a file the browser holds", r.target, name)
				}
			}
		}
	}
	t.Logf("every request the server got:\n%s", strings.Join(lines, "\n"))
	tb.mu.Lock()
	defer tb.mu.Unlock()
	if len(tb.thrown) > 0 {
		t.Errorf("thrown: %q", tb.thrown)
	}
	if refused := eval[[]string](tb, `window.refused || []`); len(refused) > 0 {
		t.Errorf("CSP refused %q", refused)
	}
}

func jsString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func round(ms []float64) []string {
	var out []string
	for _, m := range ms {
		out = append(out, fmt.Sprintf("%.0fms", m))
	}
	return out
}

func fileSize(t *testing.T, path string) int64 {
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Size()
}

// waitState waits, up to a minute, for the own files' data-state to be
// state.
func (tb *tab) waitState(state string) {
	tb.t.Helper()
	got := eval[string](tb, `new Promise(resolve => {
		const want = `+jsString(state)+`, start = Date.now();
		(function poll() {
			const el = document.getElementById("files"), s = el ? el.dataset.state || "" : "(no #files)";
			if (s === want || Date.now() - start > 55000) resolve(s + ": " + (document.getElementById("own-state") || {}).textContent); else setTimeout(poll, 50);
		})();
	})`)
	if !strings.HasPrefix(got, state+": ") {
		tb.t.Fatalf("browser state %q; want %s", got, state)
	}
}

// waitPrefix waits, up to a minute, for the text of sel to start with
// prefix, and fails with what it says instead. A load on a page the worker
// drew reloads it, saying how the load went on the page it reloads to:
// the wait goes on across the reload.
func (tb *tab) waitPrefix(sel, prefix string) {
	tb.t.Helper()
	args, _ := json.Marshal([2]string{sel, prefix})
	expression := `new Promise(resolve => {
		const [sel, want] = ` + string(args) + `, start = Date.now();
		(function poll() {
			const el = document.querySelector(sel), text = el ? el.textContent : "";
			if (text.startsWith(want) || text.startsWith("Nothing was loaded") || Date.now() - start > 55000) resolve(text); else setTimeout(poll, 50);
		})();
	})`
	deadline := time.Now().Add(time.Minute)
	for {
		ctx, cancel := context.WithTimeout(tb.ctx, time.Minute)
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](expression, chromedp.EvalAwaitPromise))
		cancel()
		switch {
		case err != nil && time.Now().Before(deadline):
			// The page reloaded under the wait: wait on the next one.
			time.Sleep(200 * time.Millisecond)
			continue
		case err != nil:
			tb.t.Fatal(err)
		case !strings.HasPrefix(got, prefix):
			tb.t.Fatalf("%s: %q; want it to start %q", sel, got, prefix)
		}
		return
	}
}

// stopWorkers stops the browser's Service Workers, as a browser does with
// an idle one: the next request starts it cold.
func (tb *tab) stopWorkers() {
	tb.t.Helper()
	tb.call(func(ctx context.Context) error {
		if _, err := chromedp.Call(ctx, serviceworker.Enable, cdp.Empty{}); err != nil {
			return err
		}
		_, err := chromedp.Call(ctx, serviceworker.StopAllWorkers, cdp.Empty{})
		return err
	})
}

// fetched is one timed request: milliseconds from fetch to the whole
// body, and the worker's Server-Timing (its start and the Library's
// steps on a cold start).
type fetched struct {
	MS     float64 `json:"ms"`
	Timing string  `json:"timing"`
}

// timeFetch times target as files.js asks for it.
func (tb *tab) timeFetch(target string) fetched {
	tb.t.Helper()
	return eval[fetched](tb, `(async () => {
		const t0 = performance.now();
		const r = await fetch(`+jsString(target)+`, {cache: "no-store"});
		await r.text();
		if (r.status !== 200) throw new Error("HTTP " + r.status);
		return {ms: performance.now() - t0, timing: r.headers.get("Server-Timing") || ""};
	})()`)
}

// writeSynthetic writes a vehicle vocabulary of n entries at the scale of
// eBay's (make, model, trim, year: one entry per year), over the vPIC
// models of the embedded month, each mapped to its model for its year and
// every third with a Drive Type qualifier. The trims are made up, and the
// years run back from 2010, the fixture's Ram's, so its VIN reaches its
// model's entries.
func writeSynthetic(t *testing.T, path string, n int) {
	t.Helper()
	d, err := nitrovin.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	m := d.Month()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := bufio.NewWriterSize(f, 1<<20)
	fmt.Fprintf(w, `{"format":1,"kind":"vocabulary","name":"synthetic","version":"1","data_month":%q,"subject":"vehicle","fields":["make","model","trim","year"]}`+"\n", m.Name())
	type model struct {
		make, name string
		id         int32
	}
	var all []model
	seen := map[string]bool{}
	for mk, mkName := range m.Makes() {
		for id, name := range m.Models(mk) {
			// One entry per name: two vPIC models of one name under one
			// make would be one entry twice.
			if k := vocab.Normalize(mkName) + "\x00" + vocab.Normalize(name); !seen[k] {
				seen[k] = true
				all = append(all, model{mkName, name, id})
			}
		}
	}
	slices.SortFunc(all, func(a, b model) int { return int(a.id) - int(b.id) })
	per := n/len(all) + 1
	written := 0
	for _, x := range all {
		for j := 0; j < per && written < n; j++ {
			trim, year := fmt.Sprintf("Trim %d", j%8), fmt.Sprint(2010-j/8)
			entry, _ := json.Marshal(map[string]string{"make": x.make, "model": x.name, "trim": trim, "year": year})
			qualifiers := ""
			if written%3 == 0 {
				qualifiers = `,"qualifiers":{"15":[2]}`
			}
			fmt.Fprintf(w, `{"entry":%s,"mappings":[{"model":%d,"first":%s,"last":%s%s,"origin":"derived"}]}`+"\n", entry, x.id, year, year, qualifiers)
			written++
		}
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if written != n {
		t.Fatalf("wrote %d entries", written)
	}
}
