package main

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// TestLandingFocus (#488, #540): Fix first in Chrome, on the seed's
// /inventory. What a press opens takes the focus, so a screen reader's
// next step is what opened: the first part of the open reason opens its
// dialog on its Close, and Escape closes it and gives the focus back to
// the part. Without JavaScript the page still lists the reasons, a part
// still opens its dialog, and choosing the second reason is a page with
// that reason open.
func TestLandingFocus(t *testing.T) {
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
	const part = `#reason ol.fx-items > li:first-child button.fx-part`
	focused := func(tb *tab) string {
		return eval[string](tb, `(e => e ? (e.closest("[id]")?.id ?? "") + " " + e.tagName.toLowerCase() + "." + e.className : "")(document.activeElement)`)
	}

	t.Run("JavaScript on", func(t *testing.T) {
		tb := newTab(t, path, srv.URL, true)
		tb.do(chromedp.Navigate(srv.URL + "/inventory"))
		tb.wait(part)
		if got := focused(tb); got != " body.lp" {
			t.Errorf("at load the focus is on %q; want the page", got)
		}
		if n := tb.count(`.fx-pop:popover-open`); n != 0 {
			t.Errorf("%d parts' dialogs are open at load", n)
		}
		pop := eval[string](tb, `document.querySelector(`+"`"+part+"`"+`).getAttribute("popovertarget")`)
		tb.do(chromedp.Click(chromedp.CSS(part)))
		tb.wait("#" + pop + ".fx-pop:popover-open button.close:focus")
		if got := focused(tb); got != pop+" button.close" {
			t.Errorf("a part's dialog: the focus is on %q; want its Close", got)
		}
		// The dialog is the part pressed, and says what to change in it.
		if name, head := eval[string](tb, `document.querySelector(`+"`"+part+"`"+`).textContent`), eval[string](tb, `document.querySelector("#`+pop+` h3").textContent`); name == "" || head != name {
			t.Errorf("the part %q opens the dialog of %q", name, head)
		}
		if got := text(tb.html("#" + pop + " .change")); !strings.HasPrefix(got, "What to change") {
			t.Errorf("the dialog's first fact reads %q; want what to change", got)
		}
		tb.do(chromedp.KeyEvent(kb.Escape))
		tb.wait("#" + pop + ":not(:popover-open)")
		tb.until("Escape gives the focus back to the part", `document.activeElement === document.querySelector(`+"`"+part+"`"+`)`)
		if len(tb.thrown) > 0 {
			t.Errorf("thrown: %q", tb.thrown)
		}
	})

	t.Run("JavaScript off", func(t *testing.T) {
		tb := newTab(t, path, srv.URL, false)
		tb.do(chromedp.Navigate(srv.URL + "/inventory"))
		tb.wait(part)
		reasons := tb.count(`nav#reasons li > a`)
		if reasons < 2 || tb.count(`nav#reasons a[aria-current="true"]`) != 1 {
			t.Fatalf("the page lists %d reasons, %d of them open; want several, one open", reasons, tb.count(`nav#reasons a[aria-current="true"]`))
		}
		first := text(tb.html("h2#reason-h"))
		if got := text(tb.html(`nav#reasons a[aria-current="true"] .fx-do`)); got != first {
			t.Errorf("the reason open is %q, the one marked in the list %q", first, got)
		}
		// A part's dialog is the browser's own: it opens with no script.
		tb.do(chromedp.Click(chromedp.CSS(part)))
		tb.wait(`#fp0.fx-pop:popover-open`)
		tb.do(chromedp.Click(chromedp.CSS(`#fp0 button.close`)))
		tb.wait(`#fp0:not(:popover-open)`)
		second := `nav#reasons ol > li:nth-child(2) > a`
		want := text(tb.html(second + " .fx-do"))
		tb.do(chromedp.Click(chromedp.CSS(second)))
		tb.wait(second + `[aria-current="true"]`)
		if got := text(tb.html("h2#reason-h")); got != want || got == first {
			t.Errorf("the second reason, %q, opens %q; the first was %q", want, got, first)
		}
		if at := tb.at(); !strings.Contains(at, "reason=") || !strings.HasSuffix(at, "#reason") {
			t.Errorf("the second reason: at %s; want its reason, at #reason", at)
		}
	})
}
