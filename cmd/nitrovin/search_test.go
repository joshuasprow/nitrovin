package main

import (
	"context"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
)

// The modifier bits of a key press (the DevTools protocol's).
const (
	noModifier   = 0
	ctrlModifier = 2
)

// press presses key k (its code and virtual key code, the text it types)
// with modifiers held.
func (tb *tab) press(k, code string, vk int64, text string, modifiers int64) {
	tb.t.Helper()
	tb.call(func(ctx context.Context) error {
		p := input.DispatchKeyEventParams{Type: input.DispatchKeyEventTypeKeyDown, Key: k, Code: code, WindowsVirtualKeyCode: vk, Text: text, UnmodifiedText: text, Modifiers: modifiers}
		if _, err := chromedp.Call(ctx, input.DispatchKeyEvent, p); err != nil {
			return err
		}
		p.Type, p.Text, p.UnmodifiedText = input.DispatchKeyEventTypeKeyUp, "", ""
		_, err := chromedp.Call(ctx, input.DispatchKeyEvent, p)
		return err
	})
}

// typeText types s where the focus is.
func (tb *tab) typeText(s string) {
	tb.t.Helper()
	tb.call(func(ctx context.Context) error {
		_, err := chromedp.Call(ctx, input.InsertText, input.InsertTextParams{Text: s})
		return err
	})
}

// focusedID is the id of what has the focus, "" for none.
func (tb *tab) focusedID() string {
	tb.t.Helper()
	return eval[string](tb, `document.activeElement ? document.activeElement.id : ""`)
}

// TestSearchPalette (#493): the search palette in Chrome. Ctrl-K, "/"
// outside a field and the header's Search each open it; Escape closes it
// and gives the focus back. A counter's query, "2017 F-150 starter",
// highlights the starter with no VIN that a partner can't take yet, its
// count said once; Up and Down move among the results, and Enter opens
// the part in the lanes. "What should I fix first" opens Fix first's
// reasons, focused. A bare "1601" finds the parts of interchange
// DEMO-1601, the starter first, "dodge ram" finds every Ram, and "api"
// offers the API's documentation (#499, #540). axe audits the palette
// open, at a desktop's width and a phone's.
func TestSearchPalette(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run the palette in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run the palette in a browser")
	}
	fixtureData(t)
	srv := httptest.NewServer(seededServer(t, nil))
	t.Cleanup(srv.Close)
	tb := newTab(t, path, srv.URL, true)
	tb.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard"))
	tb.wait(`a.search-btn[role="button"][aria-haspopup="dialog"]`)
	open := `#palette[open]`
	shut := func() {
		t.Helper()
		tb.press("Escape", "Escape", 27, "", noModifier)
		tb.wait(`#palette:not([open])`)
	}

	// Ctrl-K opens it on its box; Escape gives the focus back to Search,
	// nothing else having had it.
	tb.press("k", "KeyK", 75, "", ctrlModifier)
	tb.wait(open + ` #palette-list`)
	if got := tb.focusedID(); got != "palette-q" {
		t.Fatalf("Ctrl-K: the focus is on %q; want the palette's box", got)
	}
	// The palette's label stands clear of the focused box's ring (#549):
	// the ring is drawn outside the box, over what touches it.
	if gap := eval[float64](tb, `((h, q) => q.getBoundingClientRect().top - parseFloat(getComputedStyle(q).outlineWidth) - h.getBoundingClientRect().bottom)(document.getElementById("palette-h"), document.getElementById("palette-q"))`); gap < 0 {
		t.Errorf("the focused box's ring covers %.1f px of the palette's label", -gap)
	}
	// The focus moves back on the close event, a task after the close.
	shut()
	tb.wait(`a.search-btn:focus`)
	// "/" in a field is the field's, here a part's code in the
	// lanes; outside one it opens the palette, and Escape gives the focus
	// back where it was.
	tb.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard&row=423"))
	tb.wait(`html.js #lane0-part_code`)
	tb.do(chromedp.Focus(chromedp.CSS(`#lane0-part_code`)))
	tb.press("/", "Slash", 191, "/", noModifier)
	if eval[bool](tb, `document.getElementById("palette").open`) {
		t.Error(`"/" in a field opened the palette`)
	}
	tb.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard"))
	tb.wait(`a.search-btn[role="button"][aria-haspopup="dialog"]`)
	tb.do(chromedp.Focus(chromedp.CSS(`a.brand`)))
	tb.press("/", "Slash", 191, "/", noModifier)
	tb.wait(open)
	shut()
	tb.wait(`a.brand:focus`)

	// Search opens it; Maria's query highlights her starter, said once.
	tb.still()
	tb.do(chromedp.Click(chromedp.CSS("a.search-btn")))
	tb.wait(open)
	tb.typeText("2017 F-150 starter")
	tb.waitText("#palette-status", "2 parts, 1 vehicle")
	if got := eval[string](tb, `document.getElementById("palette-q").getAttribute("aria-activedescendant")`); got != "po-0" {
		t.Errorf("Maria's query: the highlighted result is %q; want the first", got)
	}
	first := eval[string](tb, `document.getElementById("po-0").textContent`)
	if !strings.Contains(first, "Starter Motor · 2017 Ford F-150") || !strings.Contains(first, "DEMO-24083-01") || !strings.Contains(first, "Not ready for demo-aces-shaped") || !strings.Contains(first, "Add the VIN.") {
		t.Errorf("Maria's query: the first result reads %q", first)
	}
	if got := eval[string](tb, `document.getElementById("palette-q").getAttribute("aria-expanded")`); got != "true" {
		t.Errorf("the box's aria-expanded is %q with results listed", got)
	}
	tb.audit("the palette on Maria's query")
	tb.window(390, 844)
	if over := eval[bool](tb, `(d => d.scrollWidth > d.clientWidth)(document.getElementById("palette"))`); over {
		t.Error("at 390 px the palette is wider than itself")
	}
	if small := eval[int](tb, `[...document.querySelectorAll("#palette [role=option], #palette button")].filter(e => e.getBoundingClientRect().height < 44).length`); small > 0 {
		t.Errorf("at 390 px %d of the palette's targets are under 44 px", small)
	}
	tb.audit("the palette on Maria's query at 390 px")
	tb.window(1280, 900)
	tb.press("ArrowDown", "ArrowDown", 40, "", noModifier)
	tb.press("ArrowDown", "ArrowDown", 40, "", noModifier)
	tb.press("ArrowUp", "ArrowUp", 38, "", noModifier)
	if got := eval[string](tb, `document.getElementById("palette-q").getAttribute("aria-activedescendant")`); got != "po-1" {
		t.Errorf("Down, Down, Up: the highlighted result is %q; want the second", got)
	}
	tb.press("ArrowUp", "ArrowUp", 38, "", noModifier)
	tb.left()
	tb.press("Enter", "Enter", 13, "\r", noModifier)
	tb.wait(`html:not([data-left]) #part`)
	if at := tb.at(); at != "/inventory?demo=demo-yard&row=423#part" {
		t.Errorf("Enter on Maria's starter: at %s; want the part in the lanes", at)
	}
	if got := eval[string](tb, `document.getElementById("lane0-interchange").value`); got != "DEMO-1601" {
		t.Errorf("the lanes open on interchange %q; want the starter's, DEMO-1601", got)
	}

	// Dale's question opens Fix first's reasons, focused.
	tb.press("k", "KeyK", 75, "", ctrlModifier)
	tb.wait(open)
	tb.typeText("what should I fix first")
	tb.waitText("#palette-status", "Ask: What should I fix first?, 5 fixes")
	tb.left()
	tb.press("Enter", "Enter", 13, "\r", noModifier)
	tb.wait(`html:not([data-left]) #reasons`)
	if got := eval[string](tb, `new Promise(resolve => {
		const start = Date.now();
		(function poll() {
			const id = document.activeElement ? document.activeElement.id : "";
			if (id === "reasons" || Date.now() - start > 10000) resolve(id); else setTimeout(poll, 50);
		})();
	})`); got != "reasons" {
		t.Errorf("what should I fix first: the focus is on %q; want Fix first's reasons", got)
	}
	if at := tb.at(); at != "/inventory?demo=demo-yard#reasons" {
		t.Errorf("what should I fix first: at %s; want Fix first's reasons", at)
	}

	// A bare interchange number, and a Ram by its old name (#499).
	tb.press("k", "KeyK", 75, "", ctrlModifier)
	tb.wait(open)
	tb.typeText("1601")
	tb.waitText("#palette-status", "5 parts, 3 vehicles")
	if first := eval[string](tb, `document.getElementById("po-0").textContent`); !strings.Contains(first, "DEMO-24083-01") {
		t.Errorf("1601: the first result reads %q; want the starter of interchange DEMO-1601", first)
	}
	eval[bool](tb, `(document.getElementById("palette-q").value = "", true)`)
	tb.typeText("dodge ram")
	tb.waitText("#palette-status", "125 parts, 23 vehicles")
	// A developer's word offers the API's documentation, another site's
	// page, which the test does not open.
	eval[bool](tb, `(document.getElementById("palette-q").value = "", true)`)
	tb.typeText("api")
	tb.waitText("#palette-status", "Ask: How do I call the API?")
	if got := eval[string](tb, `document.getElementById("po-0").textContent`); !strings.Contains(got, "How do I call the API?") || !strings.Contains(got, "The API’s documentation") {
		t.Errorf("api: the first result reads %q; want the API's documentation", got)
	}
	shut()
	if refused := eval[[]string](tb, `window.refused`); len(refused) > 0 {
		t.Errorf("CSP refused %q", refused)
	}
	if len(tb.thrown) > 0 {
		t.Errorf("thrown: %q", tb.thrown)
	}
}

// TestSearchOwnFileInBrowser (#493): the palette over a visitor's file,
// in the browser, its results the worker's: Maria's query finds her
// starter, Enter opens it in the file's lanes, and no request the server
// gets carries the query, a word of it, or a row.
func TestSearchOwnFileInBrowser(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run the worker in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run the worker in a browser")
	}
	if testing.Short() {
		t.Skip("builds the module and scores 2,000 rows in a browser")
	}
	fixtureData(t)
	module := buildWorker(t)
	wire := &wireLog{h: vocabServer(t, &module, demoDir, seedDir)}
	srv := httptest.NewServer(wire)
	t.Cleanup(srv.Close)
	mine := writeYard(t, t.TempDir(), "my-yard.csv", 1, nil)
	tb := newTab(t, path, srv.URL, true)
	tb.do(chromedp.Navigate(srv.URL + "/inventory"))
	tb.wait("section#reason")
	tb.still()
	tb.do(chromedp.Click(chromedp.CSS(`.choices a[href="#files"]`)))
	tb.ownFiles()
	tb.still()
	tb.left()
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#own-csv"), []string{mine}))
	tb.wait(`html:not([data-left]) #columns`)
	since := len(wire.all())

	tb.wait(`a.search-btn[role="button"]`)
	tb.press("k", "KeyK", 75, "", ctrlModifier)
	tb.wait(`#palette[open]`)
	tb.typeText("2017 F-150 starter")
	tb.waitText("#palette-status", "2 parts, 1 vehicle")
	tb.left()
	tb.press("Enter", "Enter", 13, "\r", noModifier)
	tb.wait(`html:not([data-left]) #part`)
	if at := tb.at(); at != "/inventory?file=my-yard.csv&row=423#part" {
		t.Errorf("Enter on Maria's starter in the file: at %s; want the part in the file's lanes", at)
	}
	for _, r := range wire.all()[since:] {
		for _, word := range []string{"find", "starter", "F-150", "F150", "my-yard"} {
			if strings.Contains(strings.ToLower(r.target+" "+r.referer+" "+r.data), strings.ToLower(word)) {
				t.Errorf("the server got %s %s (Referer %q) carrying %q", r.method, r.target, r.referer, word)
			}
		}
		if r.body > 0 && (r.method != "POST" || r.target != "/v1/decode") {
			t.Errorf("the server got %s %s with a body", r.method, r.target)
		}
	}
	if len(tb.thrown) > 0 {
		t.Errorf("thrown: %q", tb.thrown)
	}
}
