package main

import (
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestWorkerServerOnly: beside a server holding server-only files
// (#440), the worker installs and activates. It caches only the files the
// server publishes, so it never asks for one it has no URL of, and its
// files panel names neither the server-only files nor the file withheld
// for needing one.
func TestWorkerServerOnly(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run the worker in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run the worker in a browser")
	}
	if testing.Short() {
		t.Skip("builds the module and runs it in a browser")
	}
	fixtureData(t)
	module := buildWorker(t)
	wire := &wireLog{h: vocabServer(t, &module, serverOnlyFixture(t))}
	srv := httptest.NewServer(wire)
	t.Cleanup(srv.Close)

	tb := newTab(t, path, srv.URL, &requestLog{}, true)
	tb.do(chromedp.Navigate(srv.URL + "/"))
	tb.wait("#browser")
	tb.vocabularies()
	if state := eval[string](tb, `navigator.serviceWorker.getRegistration("/").then(r => r && r.active ? r.active.state : "none")`); state != "activated" {
		t.Errorf("the worker beside server-only files: %q; want activated", state)
	}
	if eval[bool](tb, `navigator.serviceWorker.controller === null`) {
		t.Error("no worker controls the page")
	}
	for _, r := range wire.all() {
		if strings.Contains(r.target, "undefined") || strings.HasSuffix(r.target, "/listing.jsonl") || strings.HasSuffix(r.target, "/parts.jsonl") {
			t.Errorf("the browser asked for %s", r.target)
		}
	}
	got := eval[[]string](tb, `[...document.querySelectorAll("table.catalog tr[data-where=server] th")].map(th => th.textContent)`)
	if !slices.Contains(got, "fleet") || slices.Contains(got, "listing") || slices.Contains(got, "parts") {
		t.Errorf("the files panel's server files %q; want fleet, and neither listing nor parts", got)
	}
}
