package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// capStock writes a stock source, cap-yard, to a directory of its own:
// the Demo Yard's parts with a VIN, taken in turn, on its first VINs,
// sizes[i] parts on the i-th, each with a stock number of its own.
func capStock(t *testing.T, sizes ...int) string {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "pkg", "ui", "demo", "seed", "demo-yard.csv"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	lines, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	col := map[string]int{}
	for i, h := range lines[0] {
		col[h] = i
	}
	fields := map[string]string{"Part Code": "part_code", "Interchange": "interchange", "Grade": "grade", "Price": "price", "Side": "side"}
	var vins []string
	var parts [][]string
	seen := map[string]bool{}
	for _, l := range lines[1:] {
		vin := l[col["VIN"]]
		if len(vin) != 17 {
			continue
		}
		parts = append(parts, l)
		if !seen[vin] {
			seen[vin] = true
			vins = append(vins, vin)
		}
	}
	var b strings.Builder
	b.WriteString(`{"format":1,"kind":"stock","name":"cap-yard","version":"1","source":"yard","as_of":"2026-12-01"}` + "\n")
	n := 0
	for v, size := range sizes {
		for range size {
			row := map[string]string{"vin": vins[v], "stock_number": fmt.Sprintf("DEMO-C%05d", n)}
			for h, k := range fields {
				if s := parts[n%len(parts)][col[h]]; s != "" {
					row[k] = s
				}
			}
			line, err := json.Marshal(map[string]any{"id": row["stock_number"], "location": "demo-north", "vin": vins[v], "fields": row})
			if err != nil {
				t.Fatal(err)
			}
			b.Write(append(line, '\n'))
			n++
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cap-yard.jsonl"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestVehicleCap (#540): a vehicle of 450 parts in Chrome. One partner's
// parts of it are a page of their own, 100 a page, saying how many are
// ready of the 450; Next is the next hundred, with a script and without.
// axe audits it at a phone's width and a desktop's, light and dark.
func TestVehicleCap(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run a vehicle's parts in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run a vehicle's parts in a browser")
	}
	fixtureData(t)
	dir := capStock(t, 450, 5)
	srv := httptest.NewServer(seededServer(t, nil, dir))
	t.Cleanup(srv.Close)
	// The vehicle of 450 is the source's first row's.
	stock, err := os.ReadFile(filepath.Join(dir, "cap-yard.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var first struct{ VIN string }
	if err := json.Unmarshal([]byte(strings.SplitN(string(stock), "\n", 3)[1]), &first); err != nil || len(first.VIN) != 17 {
		t.Fatalf("cap-yard's first row: VIN %q, %v", first.VIN, err)
	}
	vin := first.VIN

	// Scored, the source counts its parts; every partner takes them all.
	tb := newTab(t, path, srv.URL, true)
	tb.do(chromedp.Navigate(srv.URL + "/inventory?source=cap-yard&score=1"))
	tb.wait(`table.fx-strip tbody tr`)
	if got := eval[string](tb, `document.querySelector("p.fx-of").textContent`); !strings.HasPrefix(got, "455 parts of stock source cap-yard") {
		t.Errorf("Fix first says %q", got)
	}
	parts := eval[string](tb, `location.pathname + location.search`) + "&vehicle=" + vin + "&partner=demo-interchange"

	for _, js := range []bool{true, false} {
		if !js {
			tb = newTab(t, path, srv.URL, false)
		}
		tb.window(1280, 900)
		tb.do(chromedp.Navigate(srv.URL + parts))
		tb.wait(`main.vplist ol.vparts`)
		if got := text(tb.html(`main.vplist p.meta`)); !strings.Contains(got, vin) || !strings.HasSuffix(got, "450 of 450 ready for demo-interchange") {
			t.Errorf("JavaScript %v: the vehicle's parts' page says %q", js, got)
		}
		if n := tb.count(`main.vplist ol.vparts > li`); n != 100 {
			t.Errorf("JavaScript %v: its parts' page lists %d; want 100", js, n)
		}
		if got := text(tb.html(`main.vplist .pager p`)); got != "1–100 of 450" {
			t.Errorf("JavaScript %v: the pager says %q", js, got)
		}
		for _, w := range []int64{390, 1280} {
			tb.window(w, 900)
			tb.audit(fmt.Sprintf("a vehicle's parts' page at %d px, JavaScript %v", w, js))
		}
		tb.do(chromedp.Click(chromedp.CSS(`main.vplist .pager a[rel=next]`)))
		tb.wait(`main.vplist ol.vparts[start="101"]`)
		if got := text(tb.html(`main.vplist .pager p`)); got != "101–200 of 450" {
			t.Errorf("JavaScript %v: Next's pager says %q", js, got)
		}
		if at := tb.at(); !strings.HasPrefix(at, "/inventory?") || !strings.Contains(at, "partner=demo-interchange") || !strings.Contains(at, "vehicle="+vin) {
			t.Errorf("JavaScript %v: Next is at %s", js, at)
		}
		// The page goes back to Fix first.
		if back := text(tb.html(`main.vplist p.back`)); back != "Fix first" {
			t.Errorf("JavaScript %v: the page goes back to %q", js, back)
		}
		if !js {
			continue
		}
		if refused := eval[[]string](tb, `window.refused`); len(refused) > 0 {
			t.Errorf("CSP refused %q", refused)
		}
		if len(tb.thrown) > 0 {
			t.Errorf("thrown: %q", tb.thrown)
		}
	}
}
