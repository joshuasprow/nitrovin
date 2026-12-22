package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestWorkerCatalog runs a catalog in the browser (ADR 0023) in a fresh
// profile: against a server that has a catalog, the landing's own files
// refuse one; against one with the fixture's spine, the browser loads the
// catalog's vehicle vocabulary, then compiles catalog.jsonl picked on its
// own (in a dedicated worker), which is listed with the drift kinds it
// could not measure and survives a reload; and the worker answers while
// a compile in another tab resets its files.
func TestWorkerCatalog(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run the worker in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run the worker in a browser")
	}
	if testing.Short() {
		t.Skip("builds the module and compiles a catalog in a browser")
	}
	module := buildWorker(t)
	fitment := filepath.Join(fixture, "fitment")
	catalog := filepath.Join(fitment, "catalog.jsonl")

	// One catalog per nitrovin: a server's refuses a browser's.
	withCatalog := httptest.NewServer(vocabServer(t, &module, fitment))
	t.Cleanup(withCatalog.Close)
	tb := newTab(t, path, withCatalog.URL, true)
	tb.do(chromedp.Navigate(withCatalog.URL + "/inventory"))
	tb.ownFiles()
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#own-jsonl"), []string{catalog}))
	tb.waitPrefix("#own-told", "Nothing was compiled: This server has a catalog, parts-catalog; one catalog per nitrovin")

	wire := &wireLog{h: vocabServer(t, &module, filepath.Join(fitment, "part-types.jsonl"), filepath.Join(fitment, "part-codes.jsonl"))}
	srv := httptest.NewServer(wire)
	t.Cleanup(srv.Close)
	tb = newTab(t, path, srv.URL, true)
	tb.do(chromedp.Navigate(srv.URL + "/inventory"))
	tb.ownFiles()

	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#own-jsonl"), []string{filepath.Join(fitment, "catalog-models.jsonl")}))
	tb.waitPrefix("#own-told", "Loaded ")
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#own-jsonl"), []string{catalog}))
	tb.waitPrefix("#own-told", "Compiled parts-catalog (5 fitments")
	if s := tb.html("#own-told"); !strings.Contains(s, "Not checked here: model-years, model-qualifier drift") {
		t.Errorf("the compile said %q", s)
	}
	if bodies := slices.ContainsFunc(wire.all(), func(r wireRequest) bool { return r.body > 0 }); bodies {
		t.Error("the server got a request with a body: a file left the browser")
	}

	// It survives a reload.
	tb.do(chromedp.Navigate(srv.URL + "/inventory"))
	tb.ownFiles()
	if got := storedNames(tb); !slices.Equal(got, []string{"catalog-models", "parts-catalog"}) {
		t.Errorf("after a reload: stored %q", got)
	}
	if s := text(tb.html("#own-stored")); !strings.Contains(s, "5 fitments") || !strings.Contains(s, "model-years, model-qualifier drift") {
		t.Errorf("the panel: %s", s)
	}

	// Opening the files while the catalog is reset (a compile in another
	// tab just stored one) answers, and so does the next request.
	got := eval[[]int](tb, `(async () => {
		const ask = (op) => new Promise((resolve) => { const ch = new MessageChannel(); ch.port1.onmessage = () => resolve(); navigator.serviceWorker.controller.postMessage({op}, [ch.port2]); });
		await ask("catalog");
		const first = fetch("/ui/landing/files").then((r) => r.status);
		await ask("catalog");
		const late = new Promise((resolve) => setTimeout(() => resolve(0), 20000));
		return [await Promise.race([first, late]), await Promise.race([fetch("/ui/landing/files").then((r) => r.status), late])];
	})()`)
	if !slices.Equal(got, []int{200, 200}) {
		t.Errorf("requests around a reset answered %v; want [200 200]", got)
	}
}
