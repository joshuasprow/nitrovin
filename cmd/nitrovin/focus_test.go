package main

import (
	"net/http/httptest"
	"os"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestLandingFocus (#488): what a press opens takes the focus, so a
// screen reader's next step is what opened: a partner card's What holds
// the rest back its first fix; a card's API call, a vehicle's parts list
// and its request each their Close.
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
	tb := newTab(t, path, srv.URL, true)
	tb.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard"))
	tb.wait(".vcard .vscore")
	focused := func() string {
		return eval[string](tb, `(e => e ? (e.closest("[id]")?.id ?? "") + " " + e.tagName.toLowerCase() + "." + e.className : "")(document.activeElement)`)
	}

	// The first card's list is open from the markup, and took no focus.
	if got := focused(); got != " body.lp" {
		t.Errorf("at load the focus is on %q; want the page", got)
	}
	id := eval[string](tb, `document.querySelectorAll("details.why-not")[1].id`)
	tb.do(chromedp.Click(chromedp.CSS("#" + id + " > summary")))
	// The focus moves on the toggle, a task after the press.
	tb.wait("#" + id + " li.fix:focus")
	if got := focused(); got != id+" li.fix" {
		t.Errorf("after opening %s the focus is on %q; want its first fix", id, got)
	}

	for _, open := range []struct{ what, button string }{
		{"a card's API call", ".card .api-btn"},
		{"a vehicle's parts", ".vcard .vscore"},
		{"a vehicle's request", ".vcard .dotrows .api-btn"},
	} {
		pop := eval[string](tb, `document.querySelector(`+"`"+open.button+"`"+`).getAttribute("popovertarget")`)
		tb.do(chromedp.Click(chromedp.CSS(open.button)))
		tb.wait("#" + pop + " button.close:focus")
		if got := focused(); got != pop+" button.close" {
			t.Errorf("%s: the focus is on %q; want its Close", open.what, got)
		}
		tb.do(chromedp.Click(chromedp.CSS("#" + pop + " button.close")))
	}
	if len(tb.thrown) > 0 {
		t.Errorf("thrown: %q", tb.thrown)
	}
}
