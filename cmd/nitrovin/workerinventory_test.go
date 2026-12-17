package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/joshuasprow/nitrovin/pkg/contract"
)

// The Demo Yard's columns and the row field each holds, as
// docs/vocabularies.md maps them (demoYardColumns, acceptance_test.go),
// and the part vocabularies its codes and numbers are entries of.
const (
	yardCodes       = "demo-yard-codes"
	yardInterchange = "demo-interchange-parts"
)

// pageAnswer is the acceptance a page's HTML shows, its last JSON
// (inventory.html's score).
func pageAnswer(t *testing.T, name, body string) contract.Acceptance {
	t.Helper()
	pre := regexp.MustCompile(`(?s)<pre tabindex="0" class="wrap" id="board-answer">(.*?)</pre>`).FindStringSubmatch(body)
	if pre == nil {
		t.Fatalf("%s: no answer's JSON on the page", name)
	}
	var a contract.Acceptance
	if err := json.Unmarshal([]byte(html.UnescapeString(pre[1])), &a); err != nil {
		t.Fatalf("%s: the answer's JSON: %v", name, err)
	}
	return a
}

// scoreboards is a's scoreboards as JSON.
func scoreboards(a contract.Acceptance) string {
	b, _ := json.Marshal(a.Profiles)
	return string(b)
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

// boardRows are a board's partners as the page reads them, in order:
// each partner's name and money, then its reasons' tags, by their text.
func boardRows(tb *tab) []string {
	tb.t.Helper()
	return eval[[]string](tb, `[...document.querySelectorAll("#board .prow")].map(p => [
		p.querySelector(".numtape").textContent, p.querySelector(".pmoney").textContent,
		...[...p.querySelectorAll(".rtag")].map(r => r.className + ": " + r.textContent),
	].join(" | "))`)
}

// serverBody is srv's answer to target, which must be 200.
func serverBody(t *testing.T, srv *httptest.Server, target string) string {
	t.Helper()
	r, err := http.Get(srv.URL + target)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("GET %s: %d %v", target, r.StatusCode, err)
	}
	return string(b)
}

// columns are the fields the page's column map holds, by column.
func columns(tb *tab) []string {
	tb.t.Helper()
	return eval[[]string](tb, `[...document.querySelectorAll("select[name=column]")].map(s => s.value)`)
}

// TestWorkerInventory runs a visitor's inventory (#429) in the worker, in
// a fresh profile, against a server that loaded the demo set and the
// seed. The Demo Yard's export, picked under another name, is kept in
// the browser and opens its column map, each column placed as
// docs/vocabularies.md maps it, its part vocabularies guessed from its
// values; the browser's score is the server's for the Demo Yard, byte for
// byte (#428's parity, in Chrome). A changed column map changes the score
// and is kept for the header: a reload, and a later export with the same
// header, dropped on the page, find it. Malformed and oversized files are refused, saying
// why. Nothing of a row ever reaches the server: its requests are the
// VINs posted to /v1/decode, and no page naming the file. Without
// JavaScript the Demo Yard scores on the server and the dialog says a
// visitor's file needs JavaScript. axe audits each, and the column map
// stays within a phone's width.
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
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/ui/inventory?demo=demo-yard", nil))
	byServer := pageAnswer(t, "the server's Demo Yard", rec.Body.String())
	if len(byServer.Profiles) != 3 {
		t.Fatalf("the server scored the Demo Yard against %d profiles; want the seed's 3", len(byServer.Profiles))
	}
	// The Demo Yard's board without JavaScript: the server's alone.
	off := newTab(t, path, srv.URL, &requestLog{}, false)
	off.do(chromedp.Navigate(srv.URL + "/ui/inventory?demo=demo-yard"))
	off.wait("#board")
	serverRows := boardRows(off)
	if len(serverRows) != 3 {
		t.Fatalf("the server's board has %d partners; want 3", len(serverRows))
	}

	dir := t.TempDir()
	mine := writeYard(t, dir, "my-yard.csv", 1, nil)
	tb := newTab(t, path, srv.URL, &requestLog{}, true)
	tb.do(chromedp.Navigate(srv.URL + "/"))
	tb.vocabularies()
	tb.wait("#inventory-file")
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#inventory-file"), []string{mine}))
	tb.wait("#board ~ .column-map")
	if at := tb.at(); at != "/ui/inventory?file=my-yard.csv" {
		t.Fatalf("after the pick: at %s", at)
	}
	header := eval[[]string](tb, `[...document.querySelectorAll(".column-map tbody th label")].map(l => l.textContent)`)
	got := columns(tb)
	for i, hdr := range header {
		if got[i] != demoYardColumns[hdr] {
			t.Errorf("column %s placed as %q; want %q", hdr, got[i], demoYardColumns[hdr])
		}
	}
	if pc, ic := eval[string](tb, `document.getElementById("vocab-part-code").value`), eval[string](tb, `document.getElementById("vocab-interchange").value`); pc != yardCodes || ic != yardInterchange {
		t.Errorf("part codes of %q, interchange numbers of %q; want %s and %s", pc, ic, yardCodes, yardInterchange)
	}
	answer := func(step string) contract.Acceptance {
		t.Helper()
		return pageAnswer(t, step, eval[string](tb, `document.getElementById("ui-main").outerHTML`))
	}
	inBrowser := answer("the browser's file")
	if scoreboards(inBrowser) != scoreboards(byServer) {
		t.Errorf("the browser's scoreboards\n%.600s\nwant the server's\n%.600s", scoreboards(inBrowser), scoreboards(byServer))
	}
	// The worker draws the file's board as the server draws the Demo
	// Yard's, and writes its fix list byte for byte as the server's.
	if got := boardRows(tb); !slices.Equal(got, serverRows) {
		t.Errorf("the worker's board\n%q\nwant the server's\n%q", got, serverRows)
	}
	fixes := eval[string](tb, `fetch("/ui/fixes.csv?file=my-yard.csv").then(r => r.text())`)
	if want := serverBody(t, srv, "/ui/fixes.csv?demo=demo-yard"); fixes != want {
		t.Errorf("the worker's fix list\n%.400s\nwant the server's\n%.400s", fixes, want)
	}
	timing := eval[string](tb, `performance.getEntriesByType("navigation")[0].serverTiming.map(e => e.name + "=" + e.duration).join(" ")`)
	t.Logf("the Demo Yard scored in the browser: %s", timing)
	tb.audit("the column map and the score")

	// Price ignored: no dollars accepted, and the map is kept for the header.
	price := slices.Index(header, "Price")
	eval[bool](tb, fmt.Sprintf(`(s => (s.value = "", s.dispatchEvent(new Event("change", {bubbles: true})), true))(document.querySelectorAll("select[name=column]")[%d])`, price))
	tb.left()
	tb.do(chromedp.Click(chromedp.CSS("#score-map")))
	tb.wait(`html:not([data-left]) select[data-how="saved"]`)
	if got := columns(tb); got[price] != "" {
		t.Errorf("after the map: price %q; want ignored", got[price])
	}
	for _, p := range answer("price ignored").Profiles {
		if p.Dollars.Accepted != 0 {
			t.Errorf("%s, price ignored: %v accepted; want $0", p.Name, p.Dollars.Accepted)
		}
	}
	tb.do(chromedp.Reload())
	tb.wait("#board")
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
	tb.left()
	tb.dropFiles(next)
	tb.wait(`html:not([data-left]) #inventory-read`)
	tb.waitText("#inventory-read", "12 kB, kept in this browser · 100 rows read · $0.00 list price")
	if got := columns(tb); tb.at() != "/ui/inventory?file=next-week.csv" || got[price] != "" {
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
	tb.vocabularies()
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#inventory-file"), []string{empty}))
	tb.waitPrefix("#load-status", "Nothing was loaded: empty.csv has only a header, no rows")
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#inventory-file"), []string{big}))
	tb.waitPrefix("#load-status", "Nothing was loaded: big.csv is 10.4 MB; an inventory file here may be 10.0 MB at most")
	tb.closeVocabularies()

	// A phone's width: the column map scrolls inside its panel.
	tb.window(390, 844)
	if over := eval[bool](tb, `document.documentElement.scrollWidth > innerWidth`); over {
		t.Error("at 390 px the page is wider than the window")
	}
	tb.window(1280, 900)

	// Remove: the file's page is gone from this browser.
	tb.do(chromedp.Click(chromedp.CSS(`form[action="/ui/inventory/remove"] button`)))
	tb.wait("#vin-form")
	if status := eval[int](tb, `fetch("/ui/inventory?file=next-week.csv").then(r => r.status)`); status != 404 {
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
	tb.vocabularies()
	tb.left()
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#inventory-file"), []string{vins}))
	tb.wait(`html:not([data-left]) #inventory-read`)
	tb.waitText("#inventory-read", "40 bytes, kept in this browser · 2 rows read · $0.00 list price")
	if got := columns(tb); tb.at() != "/ui/inventory?file=my-yard.csv" || !slices.Equal(got, []string{"vin"}) {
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

	// The page's link and the dialog's offer, which go to the server, say
	// nothing of the file in a Referer.
	tb.left()
	tb.do(chromedp.Click(chromedp.CSS(`#ui-main a[href="/"]`)))
	tb.wait(`html:not([data-left]) #vin-form`)
	tb.do(chromedp.Navigate(srv.URL + "/ui/inventory?file=my-yard.csv"))
	tb.wait("#inventory-read")
	tb.vocabularies()
	tb.left()
	tb.do(chromedp.Click(chromedp.CSS("#score-demo-yard")))
	tb.wait(`html:not([data-left]) #board`)

	// Nothing of a row reached the server: only VINs, to be decoded, and
	// never a page or a form naming a file, nor a file's name anywhere
	// in a request: its URL, its Referer, any header or its body.
	vin := regexp.MustCompile(`^[A-Z0-9]{1,17}$`)
	for _, r := range wire.all() {
		if strings.Contains(r.target, "file=") || strings.HasPrefix(r.target, "/ui/inventory/") {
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

	// Without JavaScript: the Demo Yard is the server's, and the dialog
	// says a visitor's file needs JavaScript.
	if got := pageAnswer(t, "without JavaScript", off.html("#ui-main")); scoreboards(got) != scoreboards(byServer) {
		t.Error("the Demo Yard without JavaScript is not the server's")
	}
	off.audit("the Demo Yard without JavaScript")
	off.do(chromedp.Click(chromedp.CSS("button.open-vocabularies")))
	off.wait("#vocabularies:popover-open #inventory-needs-js")
	off.audit("the dialog's inventory without JavaScript")

	// The page the worker draws, once the browser holds a vocabulary,
	// puts the server's board over its plate: the same board as the
	// server's /.
	off.do(chromedp.Navigate(srv.URL + "/"))
	off.wait("#board + h2 + #lookup")
	// A vocabulary loaded from / through the board's Load your own: the
	// dialog's redraw of the main, now the worker's, keeps the board, in
	// the same document.
	tb.left()
	tb.do(chromedp.Navigate(srv.URL + "/"))
	tb.wait("html:not([data-left]) #board")
	eval[bool](tb, `(window.kept = true, document.getElementById("board").dataset.old = "1", true)`)
	tb.do(chromedp.Click(chromedp.CSS(`#board .ikeys button[popovertarget="vocabularies"]`)))
	tb.wait("#vocabularies:popover-open #vocab-files")
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#vocab-files"), []string{filepath.Join(fixture, "classics.jsonl")}))
	tb.waitPrefix("#load-status", "Loaded ")
	tb.wait("#board:not([data-old]) + h2 + #lookup")
	if !eval[bool](tb, `window.kept === true`) {
		t.Error("loading a vocabulary from / loaded another document")
	}
	tb.closeVocabularies()
	tb.left()
	tb.do(chromedp.Navigate(srv.URL + "/"))
	tb.wait("html:not([data-left]) #board")
	if !slices.ContainsFunc(wire.all(), func(r wireRequest) bool { return r.target == "/ui/board" }) {
		t.Error("the worker drew / without asking the server for the Demo Yard's board")
	}
	if got, want := boardRows(tb), boardRows(off); !slices.Equal(got, want) || len(got) != 3 {
		t.Errorf("the worker's board on /\n%q\nwant the server's\n%q", got, want)
	}
	board := serverBody(t, srv, "/ui/board")
	if !strings.HasPrefix(board, `<section class="board" id="board"`) || !strings.Contains(serverBody(t, srv, "/"), board) {
		t.Errorf("the server's / does not hold its board, /ui/board:\n%.400s", board)
	}
	if page := eval[string](tb, `fetch("/").then(r => r.text())`); !strings.Contains(page, board) {
		t.Errorf("the worker's / does not hold the server's board, byte for byte:\n%.600s", page)
	}
	tb.audit("/ with the scoreboard, drawn by the worker")
	tb.window(390, 844)
	if over := eval[bool](tb, `document.documentElement.scrollWidth > innerWidth`); over {
		t.Error("at 390 px / with its scoreboard is wider than the window")
	}
	tb.audit("/ with the scoreboard at 390 px")
	tb.window(1280, 900)
	if len(tb.thrown) > 0 {
		t.Errorf("thrown: %q", tb.thrown)
	}
}

// TestWorkerInventoryOutdated: an inventory file's page, its worker of
// one release (v0.3.2), while the server at the same address moves on to
// the next (v0.3.3). The page's htmx requests then reach the server: the
// first passed on by the worker as it hears of the deploy, the next by
// the outdated worker. None names the file, in HX-Current-URL or any
// other header, its Referer, URL or body; and the file's own page, asked
// again, is refused by the worker in words that say what to do there.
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
	tb := newTab(t, path, srv.URL, &requestLog{}, true)
	tb.do(chromedp.Navigate(srv.URL + "/"))
	tb.vocabularies()
	tb.wait("#inventory-file")
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#inventory-file"), []string{mine}))
	tb.wait("#inventory-read")
	page := "/ui/inventory?file=" + name + ".csv"
	if at := tb.at(); at != page {
		t.Fatalf("after the pick: at %s; want %s", at, page)
	}
	// The file's page has drawn its files: htmx drops a request while
	// another is in flight, so the panel's own GET /ui/files, still
	// waiting on the worker, would swallow the three below.
	tb.waitState("ready")

	// The deploy, then the dialog's requests from the file's page.
	dep.current.Store(next)
	since := len(wire.all())
	for _, r := range [][2]string{{"GET", "/ui/files"}, {"POST", "/ui/files/remove"}, {"GET", "/ui/files"}} {
		eval[bool](tb, `htmx.ajax(`+jsString(r[0])+`, `+jsString(r[1])+`, {target: "#ui-main", swap: "none", values: {name: "x"}}).then(() => true, () => true)`)
	}
	reached := 0
	for _, r := range wire.all()[since:] {
		if strings.HasPrefix(r.target, "/ui/files") {
			reached++
		}
	}
	if reached != 3 {
		var got []string
		for _, r := range wire.all()[since:] {
			got = append(got, r.method+" "+r.target)
		}
		state := eval[string](tb, `JSON.stringify({main: !!document.getElementById("ui-main"), controlled: !!navigator.serviceWorker.controller, at: location.pathname + location.search})`)
		t.Fatalf("the server got %d of the page's 3 requests after the deploy; want them passed on\nthe server got after the deploy: %q\nthe page: %s", reached, got, state)
	}
	refused := eval[string](tb, `fetch(`+jsString(page)+`).then(r => r.text().then(t => r.status + " " + t))`)
	if want := "503 This inventory file is read in this browser alone: the translator in this browser is nitrovin v0.3.2, and this server now runs nitrovin v0.3.3. Update it from a nitrovin page (Update now, in its header) or close every nitrovin tab, then open this page again."; refused != want {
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
	tb := newTab(t, path, srv.URL, &requestLog{}, true)
	tb.do(chromedp.Navigate(srv.URL + "/"))
	tb.vocabularies()
	tb.wait("#inventory-file")
	start := time.Now()
	tb.do(chromedp.SetUploadFiles(chromedp.CSS("#inventory-file"), []string{big}))
	tb.wait("#board ~ .column-map")
	took := time.Since(start)
	tb.waitText("#inventory-read", "1.3 MB, kept in this browser · 10,000 rows read · $1,734,125.00 list price")
	timing := eval[string](tb, `performance.getEntriesByType("navigation")[0].serverTiming.map(e => e.name + "=" + e.duration).join(" ")`)
	t.Logf("10,000 rows kept, mapped and scored in the browser in %v (%s)", took.Round(time.Millisecond), timing)
	if took > limit {
		t.Errorf("10,000 rows took %v; budget %v", took.Round(time.Millisecond), limit)
	}
}
