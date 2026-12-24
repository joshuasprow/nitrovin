package main

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestFixFirstParts (#502, #540): Fix first in Chrome. "Add the VIN.",
// the parts a partner can't tell yet with no VIN, opens as a reason: its
// first parts by name, the starter first, whose dialog says its VIN is
// empty now, and a link to the page of all 17. A search's parts with no
// VIN open the page of exactly those, each on its own vehicle. axe audits
// each page at a phone's width and a desktop's, light and dark.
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
	tb.wait(`nav#reasons ol`)
	const find = `[...document.querySelectorAll("nav#reasons li > a")].find(a => a.querySelector(".fx-do").textContent === "Add the VIN.")`
	if !eval[bool](tb, `!!`+find) {
		t.Fatal("Fix first has no Add the VIN.")
	}
	if got := eval[string](tb, find+`.querySelector(".fx-n").textContent`); got != "17 · $2,430" {
		t.Errorf("Add the VIN.'s count reads %q", got)
	}
	for _, w := range []int64{390, 1280} {
		tb.window(w, 900)
		if small := eval[int](tb, `[...document.querySelectorAll("#reasons a, #reason a, #reason button")].filter(a => (h => h > 0 && h < 24)(a.getBoundingClientRect().height)).length`); small > 0 {
			t.Errorf("at %d px %d of Fix first's links and buttons are under 24 px", w, small)
		}
	}

	// Chosen, it is the reason open: a page, marked as left so that the
	// wait is for the one the link opens.
	tb.left()
	eval[bool](tb, `(`+find+`.click(), true)`)
	tb.wait(`html:not([data-left]) nav#reasons a[aria-current="true"]`)
	if at := tb.at(); !strings.HasPrefix(at, "/inventory?demo=demo-yard&reason=ff-vin-") || !strings.HasSuffix(at, "#reason") {
		t.Errorf("Add the VIN.: at %s; want its reason open", at)
	}
	if got := eval[string](tb, `document.querySelector("h2#reason-h").textContent`); got != "Add the VIN." {
		t.Errorf("the reason open is headed %q", got)
	}
	if got := text(tb.html(`#reason dl.fx-facts`)); !strings.Contains(got, "Held back17 parts · $2,430 · a partner can’t tell yet") || !strings.Contains(got, "What to changeThe VIN field of each part, in your own system.") {
		t.Errorf("Add the VIN.'s facts read %q", got)
	}
	if n := tb.count(`#reason ol.fx-items > li`); n != 8 {
		t.Errorf("the reason open lists %d parts; want its first 8", n)
	}
	// Its first part is the starter, whose dialog says what to change.
	starter := `#reason ol.fx-items > li:first-child button.fx-part`
	if first := eval[string](tb, `document.querySelector("`+starter+`").textContent`); !strings.HasPrefix(first, "Starter Motor · 2017 Ford F-150") {
		t.Errorf("its first part reads %q", first)
	}
	tb.do(chromedp.Click(chromedp.CSS(starter)))
	tb.wait(`.fx-pop:popover-open`)
	if got := text(tb.html(`.fx-pop:popover-open dl.fx-facts`)); !strings.Contains(got, "What to changeVIN: it is empty now") || !strings.Contains(got, "Stock numberDEMO-24083-01") {
		t.Errorf("the starter's dialog reads %q", got)
	}
	if got := text(tb.html(`.fx-pop:popover-open ul.fx-verdicts`)); !strings.Contains(got, "Can’t tell yet demo-aces-shapedAdd the VIN.") {
		t.Errorf("the starter's dialog, partner by partner: %q", got)
	}
	tb.audit("a reason open, a part's dialog open, at 1280 px")
	tb.window(390, 844)
	tb.audit("a reason open, a part's dialog open, at 390 px")
	tb.window(1280, 900)
	tb.do(chromedp.Click(chromedp.CSS(`.fx-pop:popover-open button.close`)))
	tb.wait(`#fp0:not(:popover-open)`)

	// All its parts: the page of its 17.
	if got := eval[string](tb, `document.querySelector("#reason p.fx-all a").textContent`); got != "All 17 parts" {
		t.Errorf("the link to all its parts reads %q", got)
	}
	tb.do(chromedp.Click(chromedp.CSS(`#reason p.fx-all a`)))
	tb.wait(`main.flist`)
	if got := eval[string](tb, `document.querySelector("main.flist h1").textContent`); got != "Add the VIN." {
		t.Errorf("the page of its parts is headed %q", got)
	}
	if n := tb.count(`main.flist ol.fx-items > li`); n != 17 {
		t.Errorf("the page of its parts lists %d; want 17", n)
	}
	if first := eval[string](tb, `document.querySelector("main.flist ol.fx-items > li button.fx-part").textContent`); !strings.HasPrefix(first, "Starter Motor · 2017 Ford F-150") {
		t.Errorf("its first part reads %q", first)
	}
	// The page goes back to the reason it lists.
	if back := eval[string](tb, `document.querySelector("main.flist p.back a").getAttribute("href")`); !strings.HasPrefix(back, "/inventory?demo=demo-yard&reason=ff-vin-") || !strings.HasSuffix(back, "#reason") {
		t.Errorf("the page of its parts goes back to %s; want its reason", back)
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
