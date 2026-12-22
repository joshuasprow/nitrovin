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
	"github.com/chromedp/chromedp/kb"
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

// TestVehicleCap: a vehicle of 450 parts in Chrome. Its score is a bar
// and its count; a press opens its popover, which fetches the first page
// of its parts, takes the focus to the first and says which it shows;
// Next fetches the next in place, and Escape gives the focus back to
// the score. Without a script the score is a link to the same list as a
// page of its own. axe audits each at a phone's width and a desktop's,
// light and dark.
func TestVehicleCap(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run a vehicle's parts in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run a vehicle's parts in a browser")
	}
	fixtureData(t)
	srv := httptest.NewServer(seededServer(t, nil, capStock(t, 450, 5)))
	t.Cleanup(srv.Close)
	landing := srv.URL + "/inventory?source=cap-yard&score=1#vehicles"

	tb := newTab(t, path, srv.URL, true)
	tb.do(chromedp.Navigate(landing))
	tb.wait(`.vcard button.vscore`)
	if n := tb.count(`a.vscore`); n != 0 {
		t.Errorf("%d scores are still links once landing.js runs", n)
	}
	score := `.vcard:first-child .dotrows li:first-child button.vscore`
	if got := eval[string](tb, `document.querySelector("`+score+` .vh").textContent`); !strings.HasSuffix(got, "of 450 ready for demo-interchange; list parts") {
		t.Errorf("the score's name: %q", got)
	}
	pop := eval[string](tb, `document.querySelector("`+score+`").getAttribute("popovertarget")`)
	tb.do(chromedp.Click(chromedp.CSS(score)))
	tb.waitText(`#`+pop+` .vp-count`, "Parts 1–100 of 450")
	if got := eval[string](tb, `document.querySelector("#`+pop+` .vp-count").getAttribute("role")`); got != "status" {
		t.Errorf("the count's role %q; want status, so it is said", got)
	}
	if n := tb.count(`#` + pop + ` ol.vparts > li`); n != 100 {
		t.Errorf("the popover lists %d parts; want 100", n)
	}
	// first waits, up to a second, for the list's first part to take the
	// focus: the popover's toggle, which moves it, comes after the press.
	first := `new Promise(r => { const t0 = performance.now(); const f = () => {
		if (document.activeElement === document.querySelector("#` + pop + ` ol.vparts > li")) r(true);
		else if (performance.now() - t0 > 1000) r(false);
		else requestAnimationFrame(f);
	}; f(); })`
	if !eval[bool](tb, first) {
		t.Error("the list's first part does not take the focus")
	}
	for _, w := range []int64{1280, 390} {
		tb.window(w, 900)
		tb.audit(fmt.Sprintf("a vehicle's parts opened at %d px", w))
	}
	tb.window(1280, 900)
	tb.do(chromedp.Click(chromedp.CSS(`#` + pop + ` .pager a[rel=next]`)))
	tb.waitText(`#`+pop+` .vp-count`, "Parts 101–200 of 450")
	if !eval[bool](tb, first) {
		t.Error("Next's first part does not take the focus")
	}
	if at := tb.at(); at != "/inventory?source=cap-yard&score=1#vehicles" {
		t.Errorf("Next left the landing for %s", at)
	}
	tb.do(chromedp.KeyEvent(kb.Escape))
	if eval[bool](tb, `document.querySelector("#`+pop+`").matches(":popover-open")`) {
		t.Error("Escape leaves the popover open")
	}
	if !eval[bool](tb, `document.activeElement === document.querySelector("`+score+`")`) {
		t.Error("Escape does not give the focus back to the score")
	}
	// Opened again, it keeps its page and takes the focus to it.
	tb.do(chromedp.Click(chromedp.CSS(score)))
	tb.waitText(`#`+pop+` .vp-count`, "Parts 101–200 of 450")
	if !eval[bool](tb, first) {
		t.Error("opened again, the list's first part does not take the focus")
	}
	if refused := eval[[]string](tb, `window.refused`); len(refused) > 0 {
		t.Errorf("CSP refused %q", refused)
	}
	if len(tb.thrown) > 0 {
		t.Errorf("thrown: %q", tb.thrown)
	}

	// Without a script, the score is a link to its parts' page.
	off := newTab(t, path, srv.URL, false)
	off.do(chromedp.Navigate(landing))
	link := `.vcard:first-child .dotrows li:first-child a.vscore`
	off.wait(link)
	off.do(chromedp.Click(chromedp.CSS(link)))
	off.wait(`main.vplist`)
	if at := off.at(); !strings.HasPrefix(at, "/inventory?") || !strings.Contains(at, "partner=demo-interchange") || !strings.Contains(at, "vehicle=") {
		t.Errorf("the score's link: at %s", at)
	}
	if n := off.count(`main.vplist ol.vparts > li`); n != 100 {
		t.Errorf("its parts' page lists %d; want 100", n)
	}
	for _, w := range []int64{390, 1280} {
		off.window(w, 900)
		off.audit(fmt.Sprintf("a vehicle's parts' page at %d px", w))
	}
}
