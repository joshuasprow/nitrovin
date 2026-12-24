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
// and a stock number of its own. It answers those VINs, in sizes' order.
func capServer(t *testing.T, sizes []int) (*Handler, []string) {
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
	return New(served{tr}, log.New(io.Discard, "", 0)), vins[:len(sizes)]
}

// TestVehiclesCap: a stock source of vehicles of 450 parts, the most a
// first user's yard has, stays a page to load: a vehicle's parts for a
// partner are a page of their own, fetched a page at a time, every part
// once, the ready ones as many as the page's figure says, read from the
// score kept and never from the source.
func TestVehiclesCap(t *testing.T) {
	sizes := []int{dotsCap, dotsCap + 1, 450}
	h, vins := capServer(t, sizes)
	input, err := h.landingSource(url.Values{"source": {"cap-yard"}}, mustInputs(t, h))
	if err != nil {
		t.Fatal(err)
	}
	get(t, h, "/inventory?"+input.query.Encode()+"&score=1")
	const partner = "demo-interchange"
	query := vehiclePartsQuery(input.query, vins[2], partner, 1)
	page, frag := "/inventory?"+query, vehiclePartsPath+"?"+query

	// Without a script, the list is a page: the vehicle, its partner's
	// figure, the other partners' lists, back to the inventory's page.
	p := get(t, h, page)
	for _, want := range []string{
		`<main id="main" class="spage vplist">`,
		`<p class="back"><a href="/inventory?interchange=`,
		`<ol class="vparts" start="1" data-count="Parts 1–100 of 450">`,
		`<p class="vp-others">The same parts for <a href="/inventory?`,
	} {
		if !strings.Contains(p, want) {
			t.Errorf("%s: no %s", page, want)
		}
	}
	figure := regexp.MustCompile(`(\d+) of 450 ready for <span class="code">` + partner + `</span>`).FindStringSubmatch(p)
	if figure == nil {
		t.Fatalf("%s does not say how many of its 450 parts are ready for %s", page, partner)
	}
	want, _ := strconv.Atoi(figure[1])

	// Its list, a page at a time: every part once, the ready ones as many
	// as the page says.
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
	if len(seen) != 450 || ready != want {
		t.Errorf("the list's pages name %d parts, %d ready; want 450, %d", len(seen), ready, want)
	}
	if last := get(t, h, frag+"&page=99"); !strings.Contains(last, `data-count="Parts 401–450 of 450"`) {
		t.Error("a page past the last is not the last")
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
	unscored, _ := capServer(t, sizes)
	if status, _, _ := response(t, unscored, http.MethodGet, frag, nil); status != http.StatusNotFound {
		t.Errorf("a list with no score kept: %d; want 404", status)
	}
}

// TestVehiclePagePaged: a Demo Yard vehicle of more parts than a page
// draws its parts' table a page at a time, its fixes the whole
// vehicle's.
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
