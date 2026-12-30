package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// lotDir writes lot-yard, a synthetic stock source of whole vehicles on
// a lot (a header declaring stock_number, vin, year, make and model and
// no part field): the seed's demo-yard-stock VINs, then three partial
// VINs.
func lotDir(t *testing.T) string {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "pkg", "ui", "demo", "demo-yard-stock.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var vins []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var row struct{ VIN string }
		if err := json.Unmarshal(sc.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		if row.VIN != "" {
			vins = append(vins, row.VIN)
		}
	}
	vins = append(vins, "1FTEW1E", "4T1B11HK7JU", "12345")
	var b strings.Builder
	b.WriteString(`{"format":1,"kind":"stock","name":"lot-yard","version":"1","source":"yard","as_of":"2026-12-01","fields":["stock_number","vin","year","make","model"]}` + "\n")
	for i, vin := range vins {
		fmt.Fprintf(&b, `{"id":"LOT-%04d","location":"lot","vin":%q,"fields":{"stock_number":"LOT-%04d","vin":%q}}`+"\n", i, vin, i, vin)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lot-yard.jsonl"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestYardVehicles: an inventory of vehicles in Chrome. Its scored
// Fix first counts vehicles, never parts; the vehicles of the open
// reason go by their own names, each saying its state for each partner in
// a word, and its dialog what to change; the page of one of them is
// headed as a vehicle's; and the Demo Yard beside it still counts parts.
// axe audits each at a phone's width and a desktop's, light and dark.
func TestYardVehicles(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run the vehicles in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run the vehicles in a browser")
	}
	fixtureData(t)
	srv := httptest.NewServer(seededServer(t, nil, lotDir(t)))
	t.Cleanup(srv.Close)
	tb := newTab(t, path, srv.URL, true)

	tb.do(chromedp.Navigate(srv.URL + "/inventory?source=lot-yard&score=1"))
	tb.wait(`#reason ol.fx-items button.fx-part`)
	if got := eval[string](tb, `document.querySelector("p.fx-of").textContent`); !strings.HasPrefix(got, "23 vehicles of stock source lot-yard") {
		t.Errorf("Fix first says %q", got)
	}
	if bad := eval[[]string](tb, `[...document.querySelectorAll("p.fx-of, #held td, #held .fx-key, #reasons li, #reasons .fx-l, #reason .fx-facts dd, #reason h3, #reason .fx-all, #reason .fx-pop")].map(e => e.textContent).filter(s => /\bparts?\b|of 1\b|\/1\b/.test(s))`); len(bad) > 0 {
		t.Errorf("an inventory of vehicles says parts or a score of one: %q", bad)
	}
	if got := eval[string](tb, `document.querySelector("#reason .fx-facts").textContent`); !strings.Contains(got, " vehicle") {
		t.Errorf("the open reason counts no vehicles: %q", got)
	}
	// Each vehicle listed says its state for every partner in a word.
	rows := tb.count(`#reason ol.fx-items > li`)
	partners := tb.count(`table.fx-strip tbody tr`)
	if words := eval[[]string](tb, `[...document.querySelectorAll("#reason ol.fx-items > li > .sr-verdicts .state")].map(e => e.textContent)`); rows == 0 || partners == 0 || len(words) != rows*partners {
		t.Errorf("%d vehicles listed for %d partners, %d words", rows, partners, len(words))
	} else {
		for _, w := range words {
			if w != "Ready" && w != "After a fix" && w != "Waits on the partner" && w != "Can’t tell yet" {
				t.Errorf("a vehicle's state reads %q", w)
			}
		}
	}
	// A vehicle goes by its own name, never a part's, with its VIN.
	if name := eval[string](tb, `document.querySelector("#reason ol.fx-items button.fx-part").textContent`); name == "" || strings.Contains(name, " · ") {
		t.Errorf("the first vehicle is named %q; want the vehicle alone", name)
	}
	if first := eval[string](tb, `document.querySelector("#reason ol.fx-items .osub").textContent`); !strings.Contains(first, "LOT-") {
		t.Errorf("the first vehicle's line reads %q; want its stock number", first)
	}
	tb.do(chromedp.Click(chromedp.CSS(`#reason ol.fx-items button.fx-part`)))
	tb.wait(`.fx-pop:popover-open`)
	for _, w := range []int64{390, 1280} {
		tb.window(w, 900)
		if small := eval[[]string](tb, `[...document.querySelectorAll("#main button, #main a")].filter(e => e.getBoundingClientRect().height > 0 && e.getBoundingClientRect().height < 24).map(e => e.outerHTML.slice(0, 120))`); len(small) > 0 {
			t.Errorf("at %d px %d of the page's controls are under 24 px: %q", w, len(small), small)
		}
		tb.audit(fmt.Sprintf("an inventory of vehicles, a vehicle's dialog open, at %d px", w))
	}

	// The page of one vehicle, lane by lane, is headed as a vehicle's.
	tb.do(chromedp.Navigate(srv.URL + eval[string](tb, `location.pathname + location.search`) + "&lanes=yard"))
	tb.wait(`#part-h`)
	if got := eval[string](tb, `document.querySelector("#part-h").textContent`); got != "One vehicle, in each partner’s words" {
		t.Errorf("the lanes are headed %q", got)
	}
	tb.audit("a vehicle in the lanes at 1280 px")

	// The Demo Yard still counts parts.
	tb.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard"))
	tb.wait(`#reason ol.fx-items`)
	if got := eval[string](tb, `document.querySelector("p.fx-of").textContent`); !strings.HasPrefix(got, "2,000 parts of the Demo Yard") {
		t.Errorf("the Demo Yard says %q", got)
	}
	if got := eval[string](tb, `document.querySelector("#reason .fx-all").textContent`); !strings.HasSuffix(got, " parts") {
		t.Errorf("the Demo Yard's open reason links %q; want all its parts", got)
	}
	if refused := eval[[]string](tb, `window.refused`); len(refused) > 0 {
		t.Errorf("CSP refused %q", refused)
	}
	if len(tb.thrown) > 0 {
		t.Errorf("thrown: %q", tb.thrown)
	}
}
