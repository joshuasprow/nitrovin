package main

import (
	"net/http/httptest"
	"os"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestLandingLaneSwipe runs the lanes on a small phone, 375 by 629 px, in
// Chrome: side by side, one a screen, in a scroller the page never
// scrolls sideways with; a swipe to the third lane says "3 of 4" and,
// once, which lane it is; a dot goes to the second along the row, and the
// page stays where it is; a move keeps the moved lane in view along the
// row and says the move, not where the row stands. axe audits it in both
// colour schemes, without JavaScript too, where the dots are links to
// the lanes. CI (CI set) needs the browser.
func TestLandingLaneSwipe(t *testing.T) {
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
	const sc = `document.querySelector("[data-scroll]")`
	// inView is whether lane id stands at the scroller's snap edge.
	inView := func(id string) string {
		return `(l => Math.abs(l.getBoundingClientRect().left - ` + sc + `.getBoundingClientRect().left - parseFloat(getComputedStyle(` + sc + `).scrollPaddingInlineStart)) < 2)(document.querySelector('.lane[data-lane="` + id + `"]'))`
	}

	t.Run("JavaScript off", func(t *testing.T) {
		tb := newTab(t, path, srv.URL, false)
		tb.window(375, 629)
		tb.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard#part"))
		tb.wait("section.lanes")
		if got := tb.count(`[data-dots] a[href="#lane2"]`); got != 1 {
			t.Errorf("the third lane's dot: %d links to #lane2; want one", got)
		}
		// Nothing knows where a swipe stopped: no dot is marked current.
		if got := tb.count(`[data-dots] a[aria-current]`); got != 0 {
			t.Errorf("%d dots marked current without a script; want none", got)
		}
		tb.audit("the lanes on a small phone, without JavaScript")
	})

	t.Run("JavaScript on", func(t *testing.T) {
		tb := newTab(t, path, srv.URL, true)
		tb.window(375, 629)
		tb.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard#part"))
		tb.wait("html.js section.lanes")
		tb.still()
		if !eval[bool](tb, sc+`.scrollWidth > `+sc+`.clientWidth && document.documentElement.scrollWidth <= innerWidth`) {
			t.Fatal("the lanes do not scroll sideways in their scroller, or the page does too")
		}
		if got := eval[string](tb, sc+`.getAttribute("role") + " " + `+sc+`.tabIndex`); got != "region 0" {
			t.Errorf("the scroller: %s; want a region the keyboard reaches", got)
		}
		if eval[bool](tb, `(r => r.length > 1 && r.every(l => Math.abs(l.getBoundingClientRect().top - r[0].getBoundingClientRect().top) < 1) && new Set(r.map(l => Math.round(l.getBoundingClientRect().height))).size === 1)([...document.querySelectorAll(".lane")])`) {
			t.Error("every lane is one height; want each as tall as it is")
		}
		tb.waitText("[data-at]", "1 of 4")
		tb.audit("the lanes on a small phone")

		// A swipe to the third lane.
		y := eval[float64](tb, `scrollY`)
		eval[bool](tb, `(l => (`+sc+`.scrollBy({left: l.getBoundingClientRect().left - `+sc+`.getBoundingClientRect().left, behavior: "smooth"}), true))(document.querySelector("#lane2"))`)
		tb.still()
		tb.waitText("[data-at]", "3 of 4")
		tb.waitText("[data-live]", "Lane 3 of 4, demo-aces-shaped")
		if got := eval[string](tb, `[...document.querySelectorAll("[data-dots] a")].map(a => a.getAttribute("aria-current") || "-").join()`); got != "-,-,true,-" {
			t.Errorf("the dots' current: %s; want the third", got)
		}

		// A dot goes to the second lane, along the row alone.
		tb.still()
		tb.do(chromedp.Click(chromedp.CSS(`[data-dots] a[href="#lane1"]`)))
		tb.still()
		tb.waitText("[data-at]", "2 of 4")
		tb.waitText("[data-live]", "Lane 2 of 4, demo-interchange")
		if !eval[bool](tb, inView("demo-interchange")) {
			t.Error("the second dot did not bring the second lane to the row's start")
		}
		if got := eval[float64](tb, `scrollY`); got != y {
			t.Errorf("a dot scrolled the page from %v to %v; want the row alone to scroll", y, got)
		}

		// At the row's end: the last dot, pressed there again, says where
		// the row stands; the focus moved into the last lane there says
		// nothing, and the next swipe is said once.
		said := `(window.said || [])`
		eval[bool](tb, `(l => (window.said = [], new MutationObserver(() => l.textContent && said.push(l.textContent)).observe(l, {childList: true, characterData: true, subtree: true}), true))(document.querySelector("[data-live]"))`)
		tb.do(chromedp.Click(chromedp.CSS(`[data-dots] a[href="#lane3"]`)))
		tb.still()
		tb.waitText("[data-at]", "4 of 4")
		tb.do(chromedp.Click(chromedp.CSS(`[data-dots] a[href="#lane3"]`)))
		tb.until("the last dot said again", said+`.filter(s => s === "Lane 4 of 4, demo-ymm-marketplace").length === 2`)
		eval[bool](tb, `(document.querySelector('#lane3 button[name="drop"]').focus(), true)`)
		tb.still()
		eval[bool](tb, `(window.said = [], true)`)
		eval[bool](tb, `(l => (`+sc+`.scrollBy({left: l.getBoundingClientRect().left - `+sc+`.getBoundingClientRect().left, behavior: "smooth"}), true))(document.querySelector("#lane2"))`)
		tb.still()
		tb.waitText("[data-at]", "3 of 4")
		tb.until("the swipe from the end said", said+`.length >= 1`)
		eval[bool](tb, `new Promise(r => setTimeout(() => r(true), 400))`)
		if got := eval[[]string](tb, said); len(got) != 1 || got[0] != "Lane 3 of 4, demo-aces-shaped" {
			t.Errorf("a swipe from the row's end said %q; want it said once", got)
		}
		tb.do(chromedp.Click(chromedp.CSS(`[data-dots] a[href="#lane1"]`)))
		tb.still()
		tb.waitText("[data-at]", "2 of 4")

		// A move keeps the moved lane in view along the row, and its words.
		tb.still()
		y = eval[float64](tb, `scrollY`)
		eval[bool](tb, `(document.querySelector('button[name="move"][value="demo-interchange:right"]').click(), true)`)
		tb.until("the move", landingLanes+`.join() === "yard,demo-aces-shaped,demo-interchange,demo-ymm-marketplace"`)
		tb.still()
		if !eval[bool](tb, inView("demo-interchange")) {
			t.Error("the moved lane is not in view along the row")
		}
		tb.waitText("[data-at]", "3 of 4")
		if got := eval[string](tb, `document.querySelector("[data-live]").textContent`); got != "demo-interchange is lane 3 of 4, reading Your yard." {
			t.Errorf("after the move the live region says %q; want the move", got)
		}
		if got := eval[float64](tb, `scrollY`); got != y {
			t.Errorf("a move scrolled the page from %v to %v; want the row alone to scroll", y, got)
		}
		if got := eval[string](tb, `document.activeElement.value || ""`); got != "demo-interchange:right" {
			t.Errorf("after the move the focus is on %q; want the button that moved it", got)
		}
		if len(tb.thrown) > 0 {
			t.Errorf("the page threw: %q", tb.thrown)
		}
	})
}
