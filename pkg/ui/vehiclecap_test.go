package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// capServer serves the seed with a stock source, cap-yard, of the Demo
// Yard's parts on the Demo Yard's VINs: sizes[i] parts on the i-th VIN,
// the Demo Yard's parts with a VIN taken in turn, each given that VIN
// and a stock number of its own.
func capServer(t *testing.T, sizes []int) *Handler {
	t.Helper()
	d := embedded(t)
	seed, _ := seedServer(t, d, false)
	y, err := seed.theYard()
	if err != nil {
		t.Fatal(err)
	}
	var vins []string
	var parts []map[string]string
	for _, g := range y.groups {
		if len(g.VIN) == 17 {
			vins = append(vins, g.VIN)
		}
		for _, i := range g.Rows {
			if g.VIN != "" {
				parts = append(parts, y.rows[i].Fields)
			}
		}
	}
	if len(vins) < len(sizes) {
		t.Fatalf("the Demo Yard has %d VINs; want %d", len(vins), len(sizes))
	}
	var b bytes.Buffer
	b.WriteString(`{"format":1,"kind":"stock","name":"cap-yard","version":"1","source":"yard","as_of":"2026-12-01"}` + "\n")
	n := 0
	for v, size := range sizes {
		for range size {
			f := map[string]string{"vin": vins[v], "stock_number": fmt.Sprintf("DEMO-C%05d", n)}
			for _, k := range []string{"part_code", "interchange", "grade", "price", "side"} {
				if s := parts[n%len(parts)][k]; s != "" {
					f[k] = s
				}
			}
			line, err := json.Marshal(map[string]any{"id": f["stock_number"], "location": "demo-north", "vin": vins[v], "fields": f})
			if err != nil {
				t.Fatal(err)
			}
			b.Write(append(line, '\n'))
			n++
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cap-yard.jsonl"), b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := vocab.Open(demoDir, seedDir, dir)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nitrovin.NewTranslator(d, files...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	return New(served{tr}, log.New(io.Discard, "", 0))
}

// vehiclesOf is the landing's vehicles section in body, "" for none.
func vehiclesOf(body string) string {
	i := strings.Index(body, `<section class="vehicles"`)
	if i < 0 {
		return ""
	}
	j := strings.Index(body[i:], "</section>")
	return body[i : i+j]
}

// TestVehiclesCap: a stock source of vehicles of 450 parts, the most a
// first user's yard has, stays a page to load. Past dotsCap parts a
// vehicle's score is a bar and its counts, a link to the partner's parts'
// page, and its parts are fetched a page at a time, never drawn in the
// landing: the section stays under 150 KB, and no row draws more than
// dotsCap dots. At the cap, the row is dots and its list, as before.
func TestVehiclesCap(t *testing.T) {
	sizes := []int{dotsCap, dotsCap + 1}
	for range cardsPage {
		sizes = append(sizes, 450)
	}
	h := capServer(t, sizes)
	body := get(t, h, "/inventory?source=cap-yard&score=1")
	sec := vehiclesOf(body)
	if sec == "" {
		t.Fatal("the scored source draws no vehicles")
	}
	if len(sec) > 150_000 {
		t.Errorf("the vehicles section of %d vehicles of 450 parts is %d bytes; want at most 150,000", cardsPage, len(sec))
	}
	rows := strings.Count(sec, `<li data-partner="`)
	if dots := strings.Count(sec, `class="dot `); dots > 3+rows*2*dotsCap {
		t.Errorf("the section draws %d dots for %d rows; want at most %d a row, and its list's", dots, rows, dotsCap)
	}
	if n := strings.Count(sec, `<a class="vscore" href="/inventory?`); rows == 0 || n != rows {
		t.Errorf("%d of %d rows link to their parts' page; want every row of a vehicle of 450", n, rows)
	}
	if strings.Contains(sec, `class="vp-why"`) || strings.Contains(sec, `<span class="dots"`) {
		t.Error("a vehicle of 450 parts draws its parts in the landing")
	}
	if !strings.Contains(sec, "one dot a part, in the same order on every line; past 20 parts, a bar of them.") {
		t.Error("the section does not say a vehicle past the cap is a bar")
	}

	// A bar draws the partner's counts in proportion, and its score says
	// them in words, its name as short as the dots'.
	bar := regexp.MustCompile(`<a class="vscore" href="([^"]+)" data-pop="([^"]+)"><svg class="bar vbar" aria-hidden="true" viewBox="0 0 (\d+) 1" preserveAspectRatio="none" focusable="false">\n<rect class="b-ready" x="0" y="0" width="(\d+)" height="1"/>\n<rect class="b-held" x="(\d+)" y="0" width="(\d+)" height="1"/>\n<rect class="b-unknown" x="(\d+)" y="0" width="(\d+)" height="1"/>\n</svg><span class="score" aria-hidden="true"><span class="n">(\d+)</span><span class="of"> of (\d+) ready</span></span><span class="vh">(\d+) of (\d+) ready for ([^;]+); list parts</span></a>`).FindStringSubmatch(sec)
	if bar == nil {
		t.Fatalf("no bar row:\n%s", sec[:min(len(sec), 4000)])
	}
	num := func(i int) int { n, _ := strconv.Atoi(bar[i]); return n }
	if num(3) != 450 || num(4)+num(6)+num(8) != 450 || num(5) != num(4) || num(7) != num(4)+num(6) || num(9) != num(4) || num(11) != num(4) || num(10) != 450 || num(12) != 450 {
		t.Errorf("a bar of 450 parts: %q", bar[3:13])
	}
	page, partner, popID := html.UnescapeString(bar[1]), bar[13], bar[2]
	pop := regexp.MustCompile(`<div class="pop" id="` + popID + `" popover role="dialog" aria-labelledby="` + popID + `-h" data-parts="([^"]+)">`).FindStringSubmatch(sec)
	if pop == nil {
		t.Fatalf("the row's popover holds no parts to fetch")
	}
	frag := html.UnescapeString(pop[1])
	if u, f := strings.TrimPrefix(page, "/inventory?"), strings.TrimPrefix(frag, vehiclePartsPath+"?"); u != f || !strings.HasPrefix(frag, vehiclePartsPath+"?") {
		t.Errorf("the row's page %s and its list %s are not one query", page, frag)
	}

	// Its list, a page at a time: every part once, the ready ones as many
	// as the row says.
	ready, seen := 0, map[string]bool{}
	next := frag
	for pages := 0; next != ""; pages++ {
		if pages > 5 {
			t.Fatal("the list's pages do not end")
		}
		status, hdr, list := response(t, h, http.MethodGet, next, nil)
		if status != http.StatusOK || !strings.HasPrefix(hdr.Get("Content-Type"), "text/html") || strings.Contains(list, "<html") {
			t.Fatalf("%s: %d %s; want the list alone", next, status, hdr.Get("Content-Type"))
		}
		first, last := pages*vehiclePartsPage+1, min((pages+1)*vehiclePartsPage, 450)
		if want := fmt.Sprintf(`<ol class="vparts" start="%d" data-count="Parts %d–%d of 450">`, first, first, last); !strings.Contains(list, want) {
			t.Errorf("%s: no %s", next, want)
		}
		items := regexp.MustCompile(`<li><span class="dot (\w+)" aria-hidden="true"></span><span class="vp-name">([^<]+)</span> <span class="vp-state">([^<]+)</span>`).FindAllStringSubmatch(list, -1)
		if len(items) != last-first+1 {
			t.Errorf("%s lists %d parts; want %d", next, len(items), last-first+1)
		}
		for _, it := range items {
			seen[it[2]] = true
			if it[3] == "Ready" {
				ready++
			}
		}
		next = ""
		if m := regexp.MustCompile(`<a href="([^"]+)" data-frag="([^"]+)" rel="next">Next</a>`).FindStringSubmatch(list); m != nil {
			next = html.UnescapeString(m[2])
			if want := strings.Replace(next, vehiclePartsPath+"?", "/inventory?", 1); html.UnescapeString(m[1]) != want {
				t.Errorf("Next's page %s; want %s", m[1], want)
			}
		}
	}
	if len(seen) != 450 || ready != num(4) {
		t.Errorf("the list's pages name %d parts, %d ready; want 450, %d", len(seen), ready, num(4))
	}
	if last := get(t, h, frag+"&page=99"); !strings.Contains(last, `data-count="Parts 401–450 of 450"`) {
		t.Error("a page past the last is not the last")
	}

	// Without a script, the row's link is the same list as a page: the
	// vehicle, its partner's figure, the other partners' lists, back to
	// the vehicles.
	p := get(t, h, page)
	for _, want := range []string{
		`<main id="main" class="spage vplist">`,
		`<p class="back"><a href="/inventory?interchange=`,
		fmt.Sprintf(`%d of 450 ready for <span class="code">%s</span>`, num(4), partner),
		`<ol class="vparts" start="1" data-count="Parts 1–100 of 450">`,
		`<p class="vp-others">The same parts for <a href="/inventory?`,
	} {
		if !strings.Contains(p, want) {
			t.Errorf("%s: no %s", page, want)
		}
	}

	// At the cap, the row is dots and its list; one past it, a bar.
	last := get(t, h, "/inventory?source=cap-yard&page=2")
	sec2 := vehiclesOf(last)
	cards := strings.Split(sec2, `<li class="vcard">`)
	if len(cards) != 3 || !strings.Contains(cards[1], "21 parts") || !strings.Contains(cards[2], "20 parts") {
		t.Fatalf("page 2's cards: %d; want the vehicles of 21 and 20 parts", len(cards)-1)
	}
	if strings.Contains(cards[1], `<span class="dots"`) || !strings.Contains(cards[1], `<svg class="bar vbar"`) {
		t.Error("a vehicle of 21 parts draws dots")
	}
	if n := len(regexp.MustCompile(`<span class="dot \w+" title="`).FindAllString(cards[2], -1)); strings.Contains(cards[2], `<svg class="bar vbar"`) || n != rows/cardsPage*dotsCap {
		t.Errorf("a vehicle of 20 parts draws %d dots, a bar %v; want %d dots", n, strings.Contains(cards[2], "vbar"), rows/cardsPage*dotsCap)
	}

	// Each list reads the score kept, never the source: none kept, none
	// listed.
	for target, want := range map[string]int{
		frag: http.StatusOK,
		strings.Replace(frag, "partner=", "partner=nobody&was=", 1):                            http.StatusNotFound,
		vehiclePartsPath + "?source=cap-yard&vehicle=NOPE&partner=" + url.QueryEscape(partner): http.StatusNotFound,
	} {
		if status, _, _ := response(t, h, http.MethodGet, target, nil); status != want {
			t.Errorf("%s: %d; want %d", target, status, want)
		}
	}
	if status, _, _ := response(t, capServer(t, sizes[:2]), http.MethodGet, frag, nil); status != http.StatusNotFound {
		t.Errorf("a list with no score kept: %d; want 404", status)
	}
}

// TestVehiclePagePaged: a Demo Yard vehicle past the cap is a bar on its
// card too, and its page draws its parts' table a page at a time, its
// fixes the whole vehicle's.
func TestVehiclePagePaged(t *testing.T) {
	was := demoYardCSV
	t.Cleanup(func() { demoYardCSV = was })
	lines := strings.Split(string(was), "\n")
	first := lines[1]
	cols := strings.Split(first, ",")
	vin := cols[12]
	var b strings.Builder
	b.WriteString(string(was))
	// A part code no vocabulary maps: each needs a fix, in the list
	// under the table.
	cols[5] = "DEMO-NOPE"
	for i := range 150 {
		cols[0] = fmt.Sprintf("DEMO-P%03d", i)
		b.WriteString(strings.Join(cols, ",") + "\n")
	}
	demoYardCSV = []byte(b.String())
	h, _ := seedServer(t, embedded(t), false)
	y, err := h.theYard()
	if err != nil {
		t.Fatal(err)
	}
	n := len(y.group(vin).Rows)
	if n <= vehiclePartsPage {
		t.Fatalf("%s has %d parts; want more than a page", vin, n)
	}
	body := get(t, h, "/inventory?demo=demo-yard")
	sec := vehiclesOf(body)
	if !strings.Contains(sec, `<a class="vscore" href="/inventory?partner=`) || !strings.Contains(sec, "&amp;vehicle="+vin+`" data-pop="`) {
		t.Errorf("%s, %d parts, draws no bar linking its parts", vin, n)
	}
	pg := get(t, h, vehicleHref(nil, vin))
	if got := strings.Count(pg, `<th scope="row" class="c-part">`); got != vehiclePartsPage {
		t.Errorf("its page draws %d parts; want %d", got, vehiclePartsPage)
	}
	next := hrefOf(pg, "Next")
	if want := "/inventory?page=2&vehicle=" + vin + "#parts"; next != want {
		t.Fatalf("its page's Next: %q; want %q", next, want)
	}
	pg2 := get(t, h, next)
	if got := strings.Count(pg2, `<th scope="row" class="c-part">`); got != n-vehiclePartsPage || !strings.Contains(pg2, fmt.Sprintf("<p>101–%d of %d</p>", n, n)) {
		t.Errorf("its page 2 draws %d parts; want %d, numbered from 101", got, n-vehiclePartsPage)
	}
	if hrefOf(pg2, "Previous") != "/inventory?vehicle="+vin+"#parts" {
		t.Errorf("page 2's Previous: %q", hrefOf(pg2, "Previous"))
	}
	fixes := func(s string) string {
		i := strings.Index(s, `<section aria-labelledby="fix-h">`)
		if i < 0 {
			t.Fatal("the vehicle's page holds no fixes")
		}
		return s[i:]
	}
	if fixes(pg) != fixes(pg2) {
		t.Error("the fixes differ from page to page; want the whole vehicle's")
	}
	list := get(t, h, vehiclePartsPath+"?vehicle="+vin+"&partner=demo-interchange")
	if !strings.Contains(list, fmt.Sprintf(`data-count="Parts 1–100 of %d"`, n)) {
		t.Errorf("the Demo Yard vehicle's list:\n%s", list[:min(len(list), 500)])
	}
	// A visitor's file draws no vehicles: a vehicle asked of one is no
	// Demo Yard vehicle.
	for _, target := range []string{
		vehiclePartsPath + "?file=mine.csv&vehicle=" + vin + "&partner=demo-interchange",
		"/inventory?file=mine.csv&vehicle=" + vin + "&partner=demo-interchange",
		"/inventory?file=mine.csv&vehicle=" + vin,
	} {
		if status, _, _ := response(t, h, http.MethodGet, target, nil); status != http.StatusNotFound {
			t.Errorf("%s: %d; want 404", target, status)
		}
	}
}
