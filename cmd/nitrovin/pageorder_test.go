package main

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestPageOrder (#500): on a tablet on its side, 1024 by 768, the
// scoreboards are whole within two screens of the top and the yard's first
// fixes within three, above the lanes; the lanes fit their row, at 1024 px in two
// columns and at 1280 px four in a row; See all goes to the whole fix
// list, after the lanes. A lane's How we made this connection says a
// connection partly reviewed as such, and what counts as reviewed. The
// page passes axe at 1024 px, the connection open, light and dark. CI (CI
// set) needs the browser.
func TestPageOrder(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run the landing in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run the landing in a browser")
	}
	fixtureData(t)
	srv := httptest.NewServer(seededServer(t, nil))
	t.Cleanup(srv.Close)
	tb := newTab(t, path, srv.URL, true)
	tb.window(1024, 768)
	tb.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard"))
	tb.wait("section.lanes .lane-row")

	if n := eval[int](tb, `document.querySelectorAll(".card .big").length`); n != 3 {
		t.Fatalf("%d scoreboards; want 3", n)
	}
	// The scoreboards whole after one scroll; the first fixes begun after
	// one, whole after two.
	for _, c := range []struct {
		sel     string
		screens float64
	}{{".card .big", 2}, {".card .rev", 2}, {".first-top h3", 2}, {".first-top .fix", 3}} {
		bottom := eval[float64](tb, `Math.max(...[...document.querySelectorAll("`+c.sel+`")].map(e => e.getBoundingClientRect().bottom + scrollY))`)
		if bottom > c.screens*768 {
			t.Errorf("%s ends %.0f px down; want it within %.0f screens of 768 px", c.sel, bottom, c.screens)
		}
	}
	if eval[bool](tb, `document.querySelector(".first-top").compareDocumentPosition(document.querySelector("section.lanes")) !== Node.DOCUMENT_POSITION_FOLLOWING`) {
		t.Error("the first fixes are not above the lanes")
	}
	fits := func(width int64) {
		t.Helper()
		row := eval[[]float64](tb, `[document.querySelector(".lane-row").scrollWidth, document.querySelector(".lane-scroll").clientWidth, document.querySelectorAll(".lane").length]`)
		if row[0] > row[1] {
			t.Errorf("at %d px the lanes are %.0f px wide in a %.0f px row: one is cut off", width, row[0], row[1])
		}
		if width >= 1280 && eval[bool](tb, `new Set([...document.querySelectorAll(".lane")].map(l => Math.round(l.getBoundingClientRect().top))).size !== 1`) {
			t.Errorf("at %d px the %.0f lanes are not in one row", width, row[2])
		}
	}
	fits(1024)
	tb.audit("the landing, 1024 px")

	// See all is the whole list, after the lanes.
	tb.do(chromedp.Click(chromedp.CSS(".first-top .see-all a")))
	tb.until("See all at the whole list", `location.hash === "#fix-first" && Math.abs(document.getElementById("fix-first").getBoundingClientRect().top) < 40`)

	// Priya's connection: the ACES-style partner's, partly reviewed.
	tb.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard"))
	tb.wait("section.lanes .lane-row")
	lane := `.lane[data-lane="demo-aces-shaped"]`
	tb.do(chromedp.Click(chromedp.CSS(lane + " .how-btn")))
	tb.wait(lane + " .pop.how:popover-open")
	review := text(tb.html(lane + " .pop.how .review"))
	for _, want := range []string{"Partly reviewed: 2 of 3 mappings were set by a person", "Only a mapping its list says a person set (its origin, curated) counts as reviewed."} {
		if !strings.Contains(review, want) {
			t.Errorf("the connection's staff review lacks %q:\n%s", want, review)
		}
	}
	if strings.Contains(review, "Not reviewed") {
		t.Errorf("a connection partly set by a person is called not reviewed:\n%s", review)
	}
	tb.audit("the ACES-style partner's connection, 1024 px")

	tb.window(1280, 900)
	tb.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard"))
	tb.wait("section.lanes .lane-row")
	fits(1280)
	if n := eval[int](tb, `document.querySelectorAll(".lane").length`); n != 4 {
		t.Errorf("%d lanes by default; want the yard's and 3 partners'", n)
	}
}
