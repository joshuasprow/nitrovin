package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
)

// TestOwnFiles runs the landing's own files (#456) in headless Chrome or
// Chromium, each run in a fresh profile, against a server that loaded the
// drift fixture's classics and offers the EPA sample
// (cmd/nitrovin-epa/testdata) as EPA's vocabulary. Without JavaScript the
// section says what it is for and that it needs JavaScript, and offers no
// file input; with it, Load your own files starts the worker and its
// panel: a batch of files picked loads, its drift said; files dropped on
// the section load; EPA's vocabulary loads in one click; a remove that
// would leave a file unlinked is refused on a page of its own, which
// removes them all on a press; and nothing of a file reaches the server.
// axe audits every state at 1280 and 390 px, with JavaScript and without.
func TestOwnFiles(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run the landing in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run the landing in a browser")
	}
	if testing.Short() {
		t.Skip("builds the worker's module")
	}
	fixtureData(t)
	module := buildWorker(t)
	_, epa := epaSample(t)
	module.EPA = epa
	driftDir := filepath.Join(fixture, "drift")
	wire := &wireLog{h: vocabServer(t, &module, filepath.Join(driftDir, "classics.jsonl"))}
	srv := httptest.NewServer(wire)
	t.Cleanup(srv.Close)

	// Without JavaScript: the section, its words, no input.
	off := newTab(t, path, srv.URL, false)
	off.do(chromedp.Navigate(srv.URL + "/inventory#files"))
	off.wait("#files")
	section := off.html("#files")
	for _, want := range []string{"Your own files", "never uploads it", "Only an inventory’s VINs go to the server, to be decoded.", "need JavaScript"} {
		if !strings.Contains(section, want) {
			t.Errorf("without JavaScript, the section lacks %q:\n%s", want, section)
		}
	}
	if off.count(`#files input[type="file"]`) != 0 {
		t.Error("without JavaScript, a file input")
	}
	for _, w := range []int64{1280, 390} {
		off.window(w, 900)
		off.audit("own files, no JavaScript, " + itoa(w))
	}

	tb := newTab(t, path, srv.URL, true)
	tb.do(chromedp.Navigate(srv.URL + "/inventory#files"))
	tb.wait("#own-open")
	if got := eval[string](tb, `document.documentElement.dataset.update || ""`); got != "" || tb.count("#update-now:not([hidden])") != 1 ||
		eval[string](tb, `getComputedStyle(document.querySelector(".top li.update")).visibility`) != "hidden" {
		t.Errorf("before any update: data-update %q, or Update now shown", got)
	}
	tb.audit("own files, not started")
	tb.ownFiles()
	for _, w := range []int64{1280, 390} {
		tb.window(w, 900)
		tb.audit("own files, ready, " + itoa(w))
	}
	tb.window(1280, 900)

	// A batch picked: its drift said beside each file.
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#own-jsonl"), []string{filepath.Join(driftDir, "fleet.jsonl")}))
	tb.waitPrefix("#own-told", "Loaded fleet")
	tb.wait("#own-stored")
	if got := storedNames(tb); !slices.Equal(got, []string{"fleet"}) {
		t.Errorf("stored %q; want fleet", got)
	}
	if s := text(tb.html(`#own-stored [data-name="fleet"]`)); !strings.Contains(s, "Drift from data") || !strings.Contains(s, "vocabulary of vehicles: make, model") {
		t.Errorf("fleet's row: %q", s)
	}

	// Files dropped on the section load as if picked.
	tb.do(chromedp.ScrollIntoView(chromedp.CSS("#files")))
	tb.dropFiles(filepath.Join(fixture, "parts.jsonl"))
	tb.waitPrefix("#own-told", "Loaded parts")
	tb.until("parts listed", `document.querySelector('#own-stored [data-name="parts"]') !== null`)

	// EPA's vocabulary in one click.
	tb.do(chromedp.Click(chromedp.CSS("#load-epa")))
	tb.waitPrefix("#own-told", "Loaded epa-vehicles")
	tb.until("EPA held", `document.querySelector("#load-epa") === null`)
	tb.audit("own files, three files held")

	// listing on the browser's parts, then parts removed alone: refused on
	// a page of its own, which removes both on a press.
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#own-jsonl"), []string{filepath.Join(fixture, "listing.jsonl")}))
	tb.waitPrefix("#own-told", "Loaded listing")
	tb.wait(`#own-stored [data-name="listing"]`)
	tb.do(chromedp.Click(chromedp.CSS(`#own-stored [data-name="parts"] button[type="submit"]`)))
	tb.wait("form input[name=all]")
	if h := text(tb.html("main")); !strings.Contains(h, "parts cannot go alone") || !strings.Contains(h, "Remove parts and listing") {
		t.Errorf("the refusal: %q", h)
	}
	tb.audit("a remove refused")
	tb.do(chromedp.Click(chromedp.CSS("main form button[type=submit]")))
	tb.wait("#files")
	tb.ownFiles()
	tb.until("parts and listing gone", `!document.querySelector('#own-stored [data-name="parts"]') && !document.querySelector('#own-stored [data-name="listing"]')`)

	// Nothing of a file reached the server.
	for _, r := range wire.all() {
		if (r.method != http.MethodGet && r.method != http.MethodHead) || r.body != 0 {
			t.Errorf("the server got %s %s with %d bytes of body", r.method, r.target, r.body)
		}
		if strings.HasPrefix(r.target, "/ui/landing/") {
			t.Errorf("the server got %s, the worker's", r.target)
		}
	}
	tb.mu.Lock()
	defer tb.mu.Unlock()
	if len(tb.thrown) > 0 {
		t.Errorf("thrown: %q", tb.thrown)
	}
	if refused := eval[[]string](tb, `window.refused || []`); len(refused) > 0 {
		t.Errorf("CSP refused %q", refused)
	}
}

// itoa is a width in words for a step's name.
func itoa(w int64) string { return strconv.FormatInt(w, 10) + " px" }

// until waits, up to 20 s, for expression to hold in the page.
func (tb *tab) until(step, expression string) {
	tb.t.Helper()
	if !eval[bool](tb, `new Promise(resolve => {
		const start = Date.now();
		(function poll() {
			if (`+expression+`) resolve(true); else if (Date.now() - start > 20000) resolve(false); else setTimeout(poll, 50);
		})();
	})`) {
		tb.t.Fatalf("%s: %s never held", step, expression)
	}
}

// dropFiles drags the files at paths over the own files' section and
// drops them, as a visitor drops files from their desktop.
func (tb *tab) dropFiles(paths ...string) {
	tb.t.Helper()
	at := eval[[]float64](tb, `(r => [r.left + r.width / 2, Math.max(r.top, 0) + 40])(document.getElementById("files").getBoundingClientRect())`)
	data := &input.DragData{Items: []*input.DragDataItem{}, Files: paths, DragOperationsMask: 1}
	tb.call(func(ctx context.Context) error {
		for _, typ := range []input.DispatchDragEventType{input.DispatchDragEventTypeDragEnter, input.DispatchDragEventTypeDragOver, input.DispatchDragEventTypeDrop} {
			if _, err := chromedp.Call(ctx, input.DispatchDragEvent, input.DispatchDragEventParams{Type: typ, X: at[0], Y: at[1], Data: data}); err != nil {
				return err
			}
		}
		return nil
	})
}
