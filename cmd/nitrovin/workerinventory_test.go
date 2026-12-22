package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// The Demo Yard's columns and the row field each holds, as
// docs/vocabularies.md maps them (demoYardColumns, acceptance_test.go),
// and the vocabularies its codes, numbers and vehicles are entries of.
const (
	yardCodes       = "demo-yard-codes"
	yardInterchange = "demo-interchange-parts"
	yardVehicles    = "demo-yard-vehicles"
)

// landingScoreboard is each partner card's figures on a landing's HTML,
// a line a card, by the partner's name: ready, total, after a fix, and
// the dollars ready, as the card says them.
func landingScoreboard(t *testing.T, name, body string) []string {
	t.Helper()
	card := regexp.MustCompile(`(?s)<article class="card" aria-labelledby="p\d+-h" data-partner="([^"]+)">.*?<span class="n">([0-9,]+)</span> <span class="of">/ ([0-9,]+)</span>.*?</span>([0-9,]+) after a fix</li>(.*?)</article>`)
	money := regexp.MustCompile(`<p class="money">([^<]*)</p>`)
	// The list price in all is said once, for every card.
	all := regexp.MustCompile(`<span class="list-price">([^<]*)</span>`).FindStringSubmatch(body)
	var out []string
	for _, m := range card.FindAllStringSubmatch(body, -1) {
		dollars := ""
		if d := money.FindStringSubmatch(m[5]); d != nil && all != nil {
			dollars = d[1] + " of " + all[1]
		}
		out = append(out, strings.Join(append(m[1:5], dollars), " "))
	}
	if len(out) == 0 {
		t.Fatalf("%s: no partner card on the page", name)
	}
	slices.Sort(out)
	return out
}

// writeYard writes the Demo Yard's header and lines to dir/name, each
// line given by edit (nil keeps it as it is; one returning nil drops
// it), copies times over.
func writeYard(t *testing.T, dir, name string, copies int, edit func(copy int, line []string) []string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(seedDir, "demo-yard.csv"))
	if err != nil {
		t.Fatal(err)
	}
	lines, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w := csv.NewWriter(&out)
	_ = w.Write(lines[0])
	for c := range copies {
		for _, line := range lines[1:] {
			l := slices.Clone(line)
			if edit != nil {
				if l = edit(c, l); l == nil {
					continue
				}
			}
			_ = w.Write(l)
		}
	}
	w.Flush()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// left marks the page as one being left, so that a wait for the next
// page's element never finds this one's (html:not([data-left])).
func (tb *tab) left() {
	tb.t.Helper()
	eval[bool](tb, `(document.documentElement.dataset.left = "1", true)`)
}

// columns are the fields the page's column map holds, by column.
func columns(tb *tab) []string {
	tb.t.Helper()
	return eval[[]string](tb, `[...document.querySelectorAll("select[name=column]")].map(s => s.value)`)
}

// TestWorkerInventory runs a visitor's inventory (#429, #456) in the
// worker, in a fresh profile, against a server that loaded the demo set
// and the seed. The Demo Yard's export, picked in the landing's own files
// under another name, is kept in the browser and opens the landing on it,
// its columns first, each placed as docs/vocabularies.md maps it, its
// part vocabularies guessed from its values; the browser's cards are the
// server's for the Demo Yard (#428's parity, in Chrome). A changed column
// map changes the score and is kept for the header: a reload, and a
// later export with the same header, dropped on the section, find it.
// Malformed and oversized files are refused, saying why. Nothing of a row
// ever reaches the server: its requests are the VINs posted to
// /v1/decode, and no page naming the file. Without JavaScript the Demo
// Yard scores on the server and the section says a visitor's file needs
// JavaScript. axe audits each, and the column map stays within a phone's
// width.
func TestWorkerInventory(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run the worker in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run the worker in a browser")
	}
	if testing.Short() {
		t.Skip("builds the module and scores 2,000 rows in a browser")
	}
	fixtureData(t)
	module := buildWorker(t)
	h := vocabServer(t, &module, demoDir, seedDir)
	wire := &wireLog{h: h}
	srv := httptest.NewServer(wire)
	t.Cleanup(srv.Close)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/inventory?demo=demo-yard", nil))
	byServer := landingScoreboard(t, "the server's Demo Yard", rec.Body.String())
	if len(byServer) != 3 {
		t.Fatalf("the server scored the Demo Yard against %d profiles; want the seed's 3", len(byServer))
	}

	dir := t.TempDir()
	mine := writeYard(t, dir, "my-yard.csv", 1, nil)
	tb := newTab(t, path, srv.URL, true)
	// The landing (#430) opens on the Demo Yard; its Your own CSV leads to
	// its own files, where a file loads.
	tb.do(chromedp.Navigate(srv.URL + "/inventory"))
	tb.wait("section.lanes")
	tb.do(chromedp.Click(chromedp.CSS(`.choices a[href="#files"]`)))
	tb.ownFiles()
	tb.left()
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#own-csv"), []string{mine}))
	tb.wait(`html:not([data-left]) #columns`)
	if at := tb.at(); at != "/inventory?file=my-yard.csv#columns" {
		t.Fatalf("after the pick: at %s", at)
	}
	// Home, with a file held: the worker opens / on the file (#430),
	// its choices the Demo Yard and the file, and the server never
	// draws it.
	since := len(wire.all())
	tb.do(chromedp.Navigate(srv.URL + "/inventory"))
	tb.wait("section.lanes")
	if s := tb.html(".choices"); !strings.Contains(s, `href="/inventory?file=my-yard.csv" aria-current="page"`) || !strings.Contains(s, `href="/inventory?demo=demo-yard"`) {
		t.Errorf("/ with a file held:\n%s", s)
	}
	if slices.ContainsFunc(wire.all()[since:], func(r wireRequest) bool {
		return r.target == "/inventory" || strings.HasPrefix(r.target, "/ui/landing/")
	}) {
		t.Error("/ with a file held: the server drew it; want the worker")
	}
	tb.do(chromedp.Click(chromedp.CSS(`.choices a[href="/inventory?demo=demo-yard"]`)))
	tb.wait(`.choices a[href="/inventory?demo=demo-yard"][aria-current]`)
	// A link naming the file with a key the landing does not read, a
	// tracker's, stays in the browser: the worker drops the key, and the
	// server never sees the request (checked with the rest below).
	tb.do(chromedp.Navigate(srv.URL + "/inventory?file=my-yard.csv&utm_source=y"))
	tb.wait("#columns")
	if at := tb.at(); !strings.HasPrefix(at, "/inventory?file=my-yard.csv") || strings.Contains(at, "utm_source") {
		t.Errorf("/inventory?file=my-yard.csv&utm_source=y: at %s; want /?file=my-yard.csv", at)
	}
	// An old link to the file on /, where the landing was (ADR 0034),
	// stays in the browser too: the worker moves it to /inventory.
	tb.do(chromedp.Navigate(srv.URL + "/?file=my-yard.csv"))
	tb.wait("#columns")
	if at := tb.at(); !strings.HasPrefix(at, "/inventory?file=my-yard.csv") {
		t.Errorf("/?file=my-yard.csv, an old link: at %s; want /inventory?file=my-yard.csv", at)
	}
	// The decoder is the server's, with the worker in control: the
	// module has none.
	since = len(wire.all())
	tb.do(chromedp.Navigate(srv.URL + "/?vin=1FTEW1EG5FF100212"))
	tb.wait("main.dz .dz-table tbody tr")
	if !slices.ContainsFunc(wire.all()[since:], func(r wireRequest) bool { return r.target == "/?vin=1FTEW1EG5FF100212" }) {
		t.Error("/?vin=…, with the worker in control: the server did not draw the decoder")
	}
	tb.do(chromedp.Navigate(srv.URL + "/inventory?file=my-yard.csv"))
	tb.wait("#columns")
	header := eval[[]string](tb, `[...document.querySelectorAll(".cols .col-h")].map(l => l.textContent)`)
	got := columns(tb)
	for i, hdr := range header {
		if got[i] != demoYardColumns[hdr] {
			t.Errorf("column %s placed as %q; want %q", hdr, got[i], demoYardColumns[hdr])
		}
	}
	if pc, ic, vv := eval[string](tb, `document.getElementById("vocab-part-code").value`), eval[string](tb, `document.getElementById("vocab-interchange").value`), eval[string](tb, `document.getElementById("vocab-vehicle").value`); pc != yardCodes || ic != yardInterchange || vv != yardVehicles {
		t.Errorf("part codes of %q, interchange numbers of %q, vehicles of %q; want %s, %s and %s", pc, ic, vv, yardCodes, yardInterchange, yardVehicles)
	}
	answer := func(step string) []string {
		t.Helper()
		return landingScoreboard(t, step, eval[string](tb, `document.getElementById("main").outerHTML`))
	}
	if inBrowser := answer("the browser's file"); !slices.Equal(inBrowser, byServer) {
		t.Errorf("the browser's scoreboards\n%q\nwant the server's\n%q", inBrowser, byServer)
	}
	// Developers offers the file's request body, built in this browser
	// from its rows (#488); fetching it is the worker's, and the wire
	// check below finds no request naming the file.
	if href := eval[string](tb, `document.querySelector('#api-dev a[download="request.json"]')?.getAttribute("href") ?? ""`); href != "/ui/landing/request.json?file=my-yard.csv" {
		t.Errorf("Developers on the file: request.json at %q", href)
	}
	// It answers the rows the cards count, a page of them (#499).
	if got := eval[string](tb, `fetch("/ui/landing/request.json?file=my-yard.csv").then(r => r.json()).then(b => b.rows.length + " rows, limit " + b.limit)`); got != "2000 rows, limit 1000" {
		t.Errorf("the file's request.json, built in the browser: %s; want 2000 rows, limit 1000", got)
	}
	timing := eval[string](tb, `performance.getEntriesByType("navigation")[0].serverTiming.map(e => e.name + "=" + e.duration).join(" ")`)
	t.Logf("the Demo Yard scored in the browser: %s", timing)
	tb.audit("the column map and the score")
	for _, w := range []int64{390, 320} {
		tb.window(w, 844)
		tb.audit("the column map at " + itoa(w))
	}
	tb.window(1280, 900)

	// Price ignored: no dollars accepted, and the map is kept for the header.
	price := slices.Index(header, "Price")
	eval[bool](tb, fmt.Sprintf(`(s => (s.value = "", s.dispatchEvent(new Event("change", {bubbles: true})), true))(document.querySelectorAll("select[name=column]")[%d])`, price))
	tb.left()
	tb.do(chromedp.Click(chromedp.CSS("#score-map")))
	tb.wait(`html:not([data-left]) select[data-how="saved"]`)
	if got := columns(tb); got[price] != "" {
		t.Errorf("after the map: price %q; want ignored", got[price])
	}
	for _, line := range answer("price ignored") {
		if !strings.HasSuffix(line, " $0 ready of $0") {
			t.Errorf("price ignored: %s; want $0", line)
		}
	}
	tb.do(chromedp.Reload())
	tb.wait("#columns")
	if got := columns(tb); got[price] != "" {
		t.Errorf("after a reload: price %q; want the map kept", got[price])
	}

	// A later export with the same header, dropped on the page, reuses
	// the map.
	n := 0
	next := writeYard(t, dir, "next-week.csv", 1, func(_ int, l []string) []string {
		if n++; n > 100 {
			return nil
		}
		return l
	})
	tb.ownFiles()
	tb.do(chromedp.ScrollIntoView(chromedp.CSS("#files")))
	tb.left()
	tb.dropFiles(next)
	tb.wait(`html:not([data-left]) #inventory-read`)
	tb.waitText("#inventory-read", "100 rows read")
	if got := columns(tb); tb.at() != "/inventory?file=next-week.csv#columns" || got[price] != "" {
		t.Errorf("the same header at %s: price %q; want the map kept", tb.at(), got[price])
	}

	// Files this page cannot read are refused, saying why.
	empty := filepath.Join(dir, "empty.csv")
	big := filepath.Join(dir, "big.csv")
	if err := os.WriteFile(empty, []byte("Stock #,VIN\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(big, bytes.Repeat([]byte("a,b\n"), 2_600_000), 0o644); err != nil {
		t.Fatal(err)
	}
	tb.ownFiles()
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#own-csv"), []string{empty}))
	tb.waitPrefix("#own-told", "Nothing was loaded: empty.csv has only a header, no rows")
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#own-csv"), []string{big}))
	tb.waitPrefix("#own-told", "Nothing was loaded: big.csv is 10.4 MB; an inventory file here may be 10.0 MB at most")

	// A phone's width: nothing is wider than the window.
	tb.window(390, 844)
	if over := eval[bool](tb, `document.documentElement.scrollWidth > innerWidth`); over {
		t.Error("at 390 px the page is wider than the window")
	}
	tb.window(1280, 900)

	// Remove: the file's landing is gone from this browser, and the page
	// is the landing's own files, where another file loads.
	tb.left()
	tb.do(chromedp.Click(chromedp.CSS(`#own-inventories li:has(a[href*="next-week.csv"]) form button`)))
	tb.wait(`html:not([data-left]) #files`)
	if at := tb.at(); at != "/inventory#files" {
		t.Errorf("after Remove: at %s; want /#files", at)
	}
	if status := eval[int](tb, `fetch("/inventory?file=next-week.csv").then(r => r.status)`); status != 404 {
		t.Errorf("the removed file's page: %d; want 404", status)
	}

	// my-yard.csv picked again, a list of VINs, one column: its old
	// header is no file's now, so its column map is gone.
	again := filepath.Join(dir, "again")
	if err := os.Mkdir(again, 0o755); err != nil {
		t.Fatal(err)
	}
	vins := filepath.Join(again, "my-yard.csv")
	if err := os.WriteFile(vins, []byte("VIN\n1D7RV1GT5AS123456\n1HGCM82633A004352\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tb.ownFiles()
	tb.left()
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#own-csv"), []string{vins}))
	tb.wait(`html:not([data-left]) #inventory-read`)
	tb.waitText("#inventory-read", "2 rows read")
	if got := columns(tb); tb.at() != "/inventory?file=my-yard.csv#columns" || !slices.Equal(got, []string{"vin"}) {
		t.Errorf("a list of VINs at %s: placed %q; want one column of VINs", tb.at(), got)
	}
	maps := eval[int](tb, `new Promise((resolve, reject) => {
		const o = indexedDB.open("nitrovin-inventory");
		o.onerror = () => reject(o.error);
		o.onsuccess = () => {
			const n = o.result.transaction("maps").objectStore("maps").count();
			n.onsuccess = () => { o.result.close(); resolve(n.result); };
		};
	})`)
	if maps != 0 {
		t.Errorf("after replacing the last file of a header: %d column maps kept; want none", maps)
	}

	// The file's landing's links to the server's pages say nothing of the
	// file in a Referer.
	tb.left()
	tb.do(chromedp.Click(chromedp.CSS(`.choices a[href="/inventory?demo=demo-yard"]`)))
	tb.wait(`html:not([data-left]) .choices a[href="/inventory?demo=demo-yard"][aria-current]`)

	// Nothing of a row reached the server: only VINs, to be decoded, and
	// never a page or a form naming a file, nor a file's name anywhere
	// in a request: its URL, its Referer, any header or its body.
	vin := regexp.MustCompile(`^[A-Z0-9]{1,17}$`)
	for _, r := range wire.all() {
		if strings.Contains(r.target, "file=") || strings.HasPrefix(r.target, "/ui/landing/inventory/") || strings.HasPrefix(r.target, "/ui/landing/files") {
			t.Errorf("the server got %s %s", r.method, r.target)
		}
		for _, name := range []string{"my-yard", "next-week"} {
			if strings.Contains(r.target, name) || strings.Contains(r.referer, name) || strings.Contains(r.data, name) {
				t.Errorf("the server got %s %s (Referer %q) naming %s", r.method, r.target, r.referer, name)
			}
			for k, vs := range r.header {
				if slices.ContainsFunc(vs, func(v string) bool { return strings.Contains(v, name) }) {
					t.Errorf("the server got %s %s with %s %q, naming %s", r.method, r.target, k, vs, name)
				}
			}
		}
		if r.body == 0 {
			continue
		}
		var items []map[string]any
		if r.method != "POST" || r.target != "/v1/decode" || json.Unmarshal([]byte(r.data), &items) != nil {
			t.Errorf("the server got %s %s with a body: %.200s", r.method, r.target, r.data)
			continue
		}
		for _, it := range items {
			v, _ := it["vin"].(string)
			for k := range it {
				if k != "vin" && k != "full" && k != "now" || !vin.MatchString(v) {
					t.Errorf("POST /v1/decode carried %v", it)
				}
			}
		}
	}

	// Without JavaScript: the Demo Yard is the server's, and the own
	// files say a visitor's file needs JavaScript.
	off := newTab(t, path, srv.URL, false)
	off.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard"))
	off.wait(".cards")
	if got := landingScoreboard(t, "without JavaScript", off.html("main")); !slices.Equal(got, byServer) {
		t.Error("the Demo Yard without JavaScript is not the server's")
	}
	if s := off.html("#files"); !strings.Contains(s, "need JavaScript") {
		t.Errorf("the own files without JavaScript:\n%s", s)
	}
	off.audit("the Demo Yard and its own files without JavaScript")
	if len(tb.thrown) > 0 {
		t.Errorf("thrown: %q", tb.thrown)
	}
}

// TestWorkerInventoryOutdated: the landing on an inventory file, its
// worker of one release (v0.3.2), while the server at the same address
// moves on to the next (v0.3.3). The panel's requests then reach the
// server: the first passed on by the worker as it hears of the deploy,
// the next by the outdated worker. A form naming the file never does: the
// worker refuses it itself. None names the file, in any header, its
// Referer, URL or body; and the file's landing, asked again, is refused
// by the worker in words that say what to do there.
func TestWorkerInventoryOutdated(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run the worker in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run the worker in a browser")
	}
	if testing.Short() {
		t.Skip("builds the module and runs it in a browser")
	}
	fixtureData(t)
	module := buildWorker(t)
	classics := filepath.Join(fixture, "classics.jsonl")
	old, _ := releaseServer(t, module, "v0.3.2", classics)
	next, _ := releaseServer(t, module, "v0.3.3", classics)
	dep := &deploy{}
	dep.current.Store(old)
	wire := &wireLog{h: dep}
	srv := httptest.NewServer(wire)
	t.Cleanup(srv.Close)

	const name = "secret-yard"
	mine := filepath.Join(t.TempDir(), name+".csv")
	if err := os.WriteFile(mine, []byte("Stock #,VIN\nA1,1D7RV1GT5AS123456\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tb := newTab(t, path, srv.URL, true)
	tb.do(chromedp.Navigate(srv.URL + "/inventory"))
	tb.ownFiles()
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#own-csv"), []string{mine}))
	tb.wait("#inventory-read")
	page := "/inventory?file=" + name + ".csv"
	if at := tb.at(); at != page+"#columns" {
		t.Fatalf("after the pick: at %s; want %s#columns", at, page)
	}
	tb.waitState("ready")

	// The deploy, then the panel's requests and a form naming the file.
	dep.current.Store(next)
	since := len(wire.all())
	for _, r := range [][2]string{{"GET", "/ui/landing/files"}, {"POST", "/ui/landing/inventory/remove"}, {"GET", "/ui/landing/files"}} {
		eval[int](tb, `fetch(`+jsString(r[1])+`, {method: `+jsString(r[0])+`, body: `+jsString(r[0])+` === "POST" ? new URLSearchParams({file: `+jsString(name+".csv")+`}) : undefined}).then(r => r.status, () => 0)`)
	}
	reached := 0
	for _, r := range wire.all()[since:] {
		if strings.HasPrefix(r.target, "/ui/landing/") {
			reached++
		}
		if r.method == "POST" {
			t.Errorf("the server got %s %s, a form naming the file", r.method, r.target)
		}
	}
	if reached != 2 {
		var got []string
		for _, r := range wire.all()[since:] {
			got = append(got, r.method+" "+r.target)
		}
		state := eval[string](tb, `JSON.stringify({main: !!document.getElementById("main"), controlled: !!navigator.serviceWorker.controller, at: location.pathname + location.search})`)
		t.Fatalf("the server got %d of the panel's 2 requests after the deploy; want them passed on\nthe server got after the deploy: %q\nthe page: %s", reached, got, state)
	}
	refused := eval[string](tb, `fetch(`+jsString(page)+`).then(r => r.text().then(t => r.status + " " + t))`)
	if want := "503 This request names a file read in this browser alone: the translator in this browser is nitrovin v0.3.2, and this server now runs nitrovin v0.3.3. Update it from a nitrovin page (Update now, in its header) or close every nitrovin tab, then open this page again."; refused != want {
		t.Errorf("the file's page, outdated: %q; want %q", refused, want)
	}
	for _, r := range wire.all() {
		if strings.Contains(r.target, name) || strings.Contains(r.referer, name) || strings.Contains(r.data, name) {
			t.Errorf("the server got %s %s (Referer %q) naming %s", r.method, r.target, r.referer, name)
		}
		for k, vs := range r.header {
			if slices.ContainsFunc(vs, func(v string) bool { return strings.Contains(v, name) }) {
				t.Errorf("the server got %s %s with %s %q, naming %s", r.method, r.target, k, vs, name)
			}
		}
	}
}

// TestWorkerInventoryScale holds a 10,000-row inventory to
// NITROVIN_INVENTORY_BUDGET (say 5s), from the pick to its score drawn:
// the Demo Yard five times over, each copy's vehicles under other
// serials, so 2,000 vehicles' VINs are decoded. It runs where the scale
// checks run (ADR 0025), not in the default suite.
func TestWorkerInventoryScale(t *testing.T) {
	budget := os.Getenv("NITROVIN_INVENTORY_BUDGET")
	if budget == "" {
		t.Skip("set NITROVIN_INVENTORY_BUDGET (say 5s) to score 10,000 rows in a browser")
	}
	limit, err := time.ParseDuration(budget)
	if err != nil {
		t.Fatal(err)
	}
	path := chromePath()
	if path == "" {
		t.Fatal("no Chrome or Chromium to run the worker in: set NITROVIN_CHROME")
	}
	module := buildWorker(t)
	srv := httptest.NewServer(vocabServer(t, &module, demoDir, seedDir))
	t.Cleanup(srv.Close)
	big := writeYard(t, t.TempDir(), "ten-thousand.csv", 5, func(c int, l []string) []string {
		l[0] = fmt.Sprintf("%s-%d", l[0], c)
		if vin := l[12]; len(vin) == 17 {
			l[12] = vin[:11] + fmt.Sprintf("%d", c) + vin[12:]
		}
		return l
	})
	tb := newTab(t, path, srv.URL, true)
	tb.do(chromedp.Navigate(srv.URL + "/inventory"))
	tb.ownFiles()
	start := time.Now()
	tb.left()
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#own-csv"), []string{big}))
	tb.wait(`html:not([data-left]) .cards`)
	took := time.Since(start)
	tb.waitText("#inventory-read", "10,000 rows read")
	timing := eval[string](tb, `performance.getEntriesByType("navigation")[0].serverTiming.map(e => e.name + "=" + e.duration).join(" ")`)
	t.Logf("10,000 rows kept, mapped and scored in the browser in %v (%s)", took.Round(time.Millisecond), timing)
	if took > limit {
		t.Errorf("10,000 rows took %v; budget %v", took.Round(time.Millisecond), limit)
	}
}
