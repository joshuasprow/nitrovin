package main

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestFixFirstParts (#502): Fix first in Chrome. "Add the VIN.", the
// parts a partner can't tell yet with no VIN, opens its parts: its count
// the page of all 17, by name, its example the starter in the lanes, in
// the lanes' order. A search's parts with no VIN open the page of exactly
// those, each on its own vehicle. axe audits each page at a phone's
// width and a desktop's, light and dark.
func TestFixFirstParts(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run Fix first in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run Fix first in a browser")
	}
	fixtureData(t)
	srv := httptest.NewServer(seededServer(t, nil))
	t.Cleanup(srv.Close)
	tb := newTab(t, path, srv.URL, true)
	tb.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard"))
	tb.wait(`#fix-first .first-yard`)
	vin := eval[string](tb, `[...document.querySelectorAll("#fix-first li.fix")].find(li => li.querySelector(".fix-do").textContent === "Add the VIN.").id`)
	if vin == "" {
		t.Fatal("Fix first has no Add the VIN.")
	}
	if got := eval[string](tb, `document.querySelector("#`+vin+` .fix-n a").textContent`); got != "17 parts a partner can’t tell yet: list them" {
		t.Errorf("Add the VIN.'s count reads %q", got)
	}
	for _, w := range []int64{390, 1280} {
		tb.window(w, 900)
		if small := eval[int](tb, `[...document.querySelectorAll("#fix-first a")].filter(a => a.getBoundingClientRect().height < 24).length`); small > 0 {
			t.Errorf("at %d px %d of Fix first's links are under 24 px", w, small)
		}
	}

	// Its example opens the starter in the lanes, in their order. The
	// page left is marked, so the wait is for the one the link opens:
	// both have #part.
	tb.left()
	tb.do(chromedp.Click(chromedp.CSS(`#` + vin + ` ul.eg a`)))
	tb.wait(`html:not([data-left]) #part`)
	if at := tb.at(); !strings.HasPrefix(at, "/inventory?demo=demo-yard&row=423&lanes=") || !strings.HasSuffix(at, "#part") {
		t.Errorf("Add the VIN.'s example: at %s; want the starter in the lanes", at)
	}

	// Its count opens the page of its 17 parts.
	tb.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard#fix-first"))
	tb.wait(`#` + vin + ` .fix-n a`)
	tb.do(chromedp.Click(chromedp.CSS(`#` + vin + ` .fix-n a`)))
	tb.wait(`main.flist`)
	if got := eval[string](tb, `document.querySelector("main.flist h1").textContent`); got != "Add the VIN." {
		t.Errorf("the page of its parts is headed %q", got)
	}
	if n := tb.count(`main.flist .sr-parts > li`); n != 17 {
		t.Errorf("the page of its parts lists %d; want 17", n)
	}
	if first := eval[string](tb, `document.querySelector("main.flist .sr-parts > li a").textContent`); !strings.HasPrefix(first, "Starter Motor · 2017 Ford F-150") {
		t.Errorf("its first part reads %q", first)
	}
	tb.audit("the page of a fix's parts at 1280 px")
	tb.window(390, 844)
	tb.audit("the page of a fix's parts at 390 px")

	// A search's parts with no VIN, each on its own vehicle.
	tb.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard&find=2017+F-150"))
	tb.wait(`.sr-novin a`)
	tb.do(chromedp.Click(chromedp.CSS(`.sr-novin a`)))
	tb.wait(`main.vpage .found`)
	if at := tb.at(); at != "/inventory?vehicle=no-vin&find=2017+F-150" {
		t.Errorf("2017 F-150's parts with no VIN: at %s", at)
	}
	n := tb.count(`.matrix tbody tr`)
	if vehicles := eval[[]string](tb, `[...new Set([...document.querySelectorAll(".matrix .pveh")].map(e => e.textContent))]`); n == 0 || n >= 69 || len(vehicles) != 1 || vehicles[0] != "2017 Ford F-150" {
		t.Errorf("the page of 2017 F-150's parts with no VIN: %d parts on %q; want those found alone, each naming its 2017 Ford F-150", n, vehicles)
	}
	tb.audit("the parts with no VIN a search found at 390 px")
	tb.window(1280, 900)
	tb.audit("the parts with no VIN a search found at 1280 px")
	if refused := eval[[]string](tb, `window.refused`); len(refused) > 0 {
		t.Errorf("CSP refused %q", refused)
	}
	if len(tb.thrown) > 0 {
		t.Errorf("thrown: %q", tb.thrown)
	}
}
