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
// landing counts vehicles, never parts; each vehicle says its state for
// each partner in a word, with no "of 1"; the vehicles go by make, model
// and year, the partial VINs last on the last page; and the Demo Yard beside
// it still counts parts. axe audits each at a phone's width and a
// desktop's, light and dark.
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
	tb.wait(`#vehicles .vcard`)
	if got := eval[string](tb, `document.querySelector("#ready .sec-head > p").textContent`); !strings.HasPrefix(got, "All 23 vehicles of stock source lot-yard") {
		t.Errorf("the scoreboards say %q", got)
	}
	if bad := eval[[]string](tb, `[...document.querySelectorAll("#ready .card .big .vh, #ready .fix-n, #part-h, #vehicles .vcard > h3, #vehicles .vcard > .meta, #vehicles .vstate")].map(e => e.textContent).filter(s => /\d parts?\b|of 1\b|\/1\b/.test(s))`); len(bad) > 0 {
		t.Errorf("an inventory of vehicles says parts or a score of one: %q", bad)
	}
	if got := eval[string](tb, `document.querySelector("#part-h").textContent`); got != "One vehicle, in each partner’s words" {
		t.Errorf("the lanes are headed %q", got)
	}
	rows := tb.count(`#vehicles .dotrows > li`)
	if words := eval[[]string](tb, `[...document.querySelectorAll("#vehicles .vstate .vs-word")].map(e => e.textContent)`); rows == 0 || len(words) != rows {
		t.Errorf("%d partner rows, %d words", rows, len(words))
	} else {
		for _, w := range words {
			if w != "Ready" && w != "After a fix" && w != "Can’t tell yet" {
				t.Errorf("a vehicle's state reads %q", w)
			}
		}
	}
	if n := tb.count(`#vehicles .vscore, #vehicles .dots`); n != 0 {
		t.Errorf("the vehicles draw %d dots or scores of their parts", n)
	}
	if first := eval[string](tb, `document.querySelector("#vehicles .vcard > .vin").textContent`); len(first) != 17 {
		t.Errorf("the vehicles open on VIN %q", first)
	}
	for _, w := range []int64{390, 1280} {
		tb.window(w, 900)
		if small := eval[[]string](tb, `[...document.querySelectorAll("#vehicles button")].filter(e => e.getBoundingClientRect().height > 0 && e.getBoundingClientRect().height < 24).map(e => e.outerHTML.slice(0, 120))`); len(small) > 0 {
			t.Errorf("at %d px %d of the vehicles' controls are under 24 px: %q", w, len(small), small)
		}
		tb.audit(fmt.Sprintf("an inventory of vehicles at %d px", w))
	}

	// The last page holds the partial VINs, after every vehicle named.
	tb.do(chromedp.Navigate(srv.URL + "/inventory?source=lot-yard&page=2#vehicles"))
	tb.wait(`#vehicles .vcard`)
	vins := eval[[]string](tb, `[...document.querySelectorAll("#vehicles .vcard > .vin")].map(e => e.textContent)`)
	if n := len(vins); n < 3 || len(vins[n-4]) != 17 || len(vins[n-3]) == 17 || len(vins[n-2]) == 17 || len(vins[n-1]) == 17 {
		t.Errorf("the last page of vehicles: %q; want the three partial VINs last", vins)
	}
	if got := eval[string](tb, `document.querySelector("#vehicles .pager p").textContent`); got != "13–23 of 23" {
		t.Errorf("the last page says %q", got)
	}
	tb.audit("the last page of an inventory of vehicles at 1280 px")

	// The Demo Yard still counts parts.
	tb.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard"))
	tb.wait(`#ready .card`)
	if got := eval[string](tb, `document.querySelector("#ready .card .big .vh").textContent`); !strings.HasSuffix(got, " parts ready to send") {
		t.Errorf("the Demo Yard's card says %q", got)
	}
	if n := tb.count(`#vehicles .vstate`); n != 0 {
		t.Errorf("the Demo Yard draws %d vehicle states", n)
	}
	if refused := eval[[]string](tb, `window.refused`); len(refused) > 0 {
		t.Errorf("CSP refused %q", refused)
	}
	if len(tb.thrown) > 0 {
		t.Errorf("thrown: %q", tb.thrown)
	}
}
