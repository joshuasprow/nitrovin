package ui

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// lotPartials are the lot's partial VINs: rows a yard system keeps with
// only part of a VIN typed.
var lotPartials = []string{"1FTEW1E", "4T1B11HK7JU", "12345"}

// lotServer serves the seed with lot-yard, a synthetic stock source of
// whole vehicles on a lot: a header declaring stock_number, vin, year,
// make and model and no part field, a row a vehicle, the Demo Yard's
// VINs in reverse, then lotPartials. It answers the lot's VINs, full
// and partial.
func lotServer(t *testing.T) (*Handler, []string) {
	t.Helper()
	d := embedded(t)
	seed, _ := seedServer(t, d, false)
	y, err := seed.theYard()
	if err != nil {
		t.Fatal(err)
	}
	var vins []string
	for _, g := range y.groups {
		if len(g.VIN) == 17 {
			vins = append(vins, g.VIN)
		}
	}
	slices.Reverse(vins)
	vins = append(vins, lotPartials...)
	var b bytes.Buffer
	b.WriteString(`{"format":1,"kind":"stock","name":"lot-yard","version":"1","source":"yard","as_of":"2026-12-01","fields":["stock_number","vin","year","make","model"]}` + "\n")
	for i, vin := range vins {
		f := map[string]string{"stock_number": fmt.Sprintf("LOT-%04d", i), "vin": vin, "year": "", "make": "", "model": ""}
		line, err := json.Marshal(map[string]any{"id": f["stock_number"], "location": "lot", "vin": vin, "fields": f})
		if err != nil {
			t.Fatal(err)
		}
		b.Write(append(line, '\n'))
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lot-yard.jsonl"), b.Bytes(), 0o644); err != nil {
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
	return New(served{tr}, log.New(io.Discard, "", 0)), vins
}

// TestRowNoun: a row is a vehicle only when nothing says it names a
// part: a shelf's rows are parts, and a yard's whose fields name a part
// code, interchange or OE number, even beside vehicle fields.
func TestRowNoun(t *testing.T) {
	for _, c := range []struct {
		source string
		fields []string
		want   rowNoun
	}{
		{"yard", []string{"stock_number", "vin", "year", "make", "model"}, vehicleRows},
		{"yard", nil, vehicleRows},
		{"", []string{"stock_number", "vin", "", "vehicle.make"}, vehicleRows},
		{"yard", []string{"stock_number", "vin", "part_code"}, partRows},
		{"yard", []string{"vin", "interchange"}, partRows},
		{"", []string{"vin", "oe_number"}, partRows},
		{"", []string{"stock_number", "vin", "grade", "price"}, partRows},
		{"", []string{"stock_number", "vin", "side"}, partRows},
		{"shelf", []string{"stock_number"}, partRows},
	} {
		if got := rowNounOf(c.source, c.fields); got != c.want {
			t.Errorf("rowNounOf(%q, %q) = %s; want %s", c.source, c.fields, got.Many(), c.want.Many())
		}
	}
}

// TestLotVehicles (an inventory of vehicles): a stock source whose rows
// are whole vehicles counts vehicles everywhere it counts, its vehicles
// each say a partner's state in a word, never "0 of 1", ordered by make,
// model and year with the partial VINs last, a page at a time.
func TestLotVehicles(t *testing.T) {
	h, vins := lotServer(t)
	body := get(t, h, "/inventory?source=lot-yard&score=1")
	n := len(vins)
	if !strings.Contains(body, fmt.Sprintf("All %d vehicles of stock source lot-yard", n)) {
		t.Error("the scoreboards do not count the lot's vehicles")
	}
	cards := regexp.MustCompile(`<span class="vh">[0-9,]+ of ([0-9,]+) (\w+) ready to send</span>`).FindAllStringSubmatch(body, -1)
	if len(cards) == 0 {
		t.Fatal("no partner card scored")
	}
	for _, c := range cards {
		if c[2] != "vehicles" || c[1] != fmt.Sprint(n) {
			t.Errorf("a card says %q; want %d vehicles", c[0], n)
		}
	}
	for _, s := range []string{"it translates each vehicle and checks it", "One vehicle, in each partner&#8217;s words", "Type or paste a vehicle into", "Source: type or paste the vehicle"} {
		if !strings.Contains(body, s) {
			t.Errorf("the landing does not say %q", s)
		}
	}
	for _, s := range []string{"</strong> parts", " parts ready to send", "A part with no name", "ready parts have one"} {
		if strings.Contains(body, s) {
			t.Errorf("an inventory of vehicles says %q", s)
		}
	}
	if !strings.Contains(body, "</strong> vehicles") {
		t.Error("Fix first does not count vehicles")
	}

	// The vehicles: a word a partner, no score of one, every page.
	sec := vehiclesOf(body)
	if sec == "" {
		t.Fatal("the scored lot draws no vehicles")
	}
	if !strings.Contains(sec, fmt.Sprintf(`Vehicles in the yard <span class="count">%d</span>`, n)) {
		t.Errorf("the section does not count %d vehicles", n)
	}
	var labels []string
	ready := map[string]int{}
	pages := 0
	for page := 1; ; page++ {
		s := sec
		if page > 1 {
			s = vehiclesOf(get(t, h, fmt.Sprintf("/inventory?source=lot-yard&page=%d", page)))
		}
		pages++
		for _, bad := range []string{`<span class="of">/1</span>`, " of 1 ready", "1 part<", `class="vscore"`, `class="dots"`} {
			if strings.Contains(s, bad) {
				t.Errorf("page %d of the lot's vehicles draws %q", page, bad)
			}
		}
		rows := strings.Count(s, `<li data-partner="`)
		states := regexp.MustCompile(`<span class="vs-word">(Ready|After a fix|Can&#39;t tell yet)</span>`).FindAllString(s, -1)
		if rows == 0 || len(states) != rows {
			t.Errorf("page %d: %d partner rows, %d say a state in a word", page, rows, len(states))
		}
		if strings.Count(s, `class="vs-why"`) == 0 && !strings.Contains(s, `>Ready</span>`) {
			t.Errorf("page %d says no fix and no Ready", page)
		}
		for _, m := range regexp.MustCompile(`<li data-partner="([^"]+)">\n<span class="pos" aria-hidden="true">[0-9]+</span>\n<p class="vstate"><span class="dot accepted"`).FindAllStringSubmatch(s, -1) {
			ready[m[1]]++
		}
		for _, m := range regexp.MustCompile(`<h3><a href="[^"]*">([^<]*)</a></h3>\n(?:<p class="meta">[^<]*</p>\n)?<p class="vin">([^<]*)</p>`).FindAllStringSubmatch(s, -1) {
			labels = append(labels, m[2])
		}
		if len(labels) > n || page > n {
			t.Fatal("the pages never end")
		}
		if !strings.Contains(s, `rel="next"`) {
			break
		}
	}
	// Each vehicle's word agrees with its partner's card: as many Ready
	// as the card counts ready.
	scored := regexp.MustCompile(`<article class="card" aria-labelledby="[^"]*" data-partner="([^"]+)">\n<header class="card-head">(?s:.*?)<span class="vh">([0-9,]+) of`).FindAllStringSubmatch(body, -1)
	if len(scored) != len(cards) {
		t.Errorf("%d cards read for their partner; want %d", len(scored), len(cards))
	}
	for _, m := range scored {
		if got := fmt.Sprint(ready[m[1]]); got != m[2] {
			t.Errorf("%s: %s vehicles say Ready; its card counts %s", m[1], got, m[2])
		}
	}
	if len(ready) == 0 {
		t.Error("no vehicle is Ready for any partner")
	}
	if want := (n + cardsPage - 1) / cardsPage; pages != want {
		t.Errorf("%d pages of %d vehicles; want %d of %d", pages, n, want, cardsPage)
	}
	if len(labels) != n {
		t.Fatalf("the pages list %d vehicles; want %d", len(labels), n)
	}
	// By make, model and year as each VIN decodes; partial VINs last.
	groups := make([]yardGroup, len(vins))
	for i, v := range vins {
		groups[i] = yardGroup{Key: v, VIN: v}
	}
	names, err := h.decodeNames(groups)
	if err != nil {
		t.Fatal(err)
	}
	want := slices.Clone(vins)
	slices.SortStableFunc(want, func(a, b string) int {
		na, nb := names[a], names[b]
		pa, pb := len(a) < 17 || na.Make == "", len(b) < 17 || nb.Make == ""
		if pa != pb {
			if pa {
				return 1
			}
			return -1
		}
		up := strings.ToUpper
		return cmp.Or(strings.Compare(up(na.Make), up(nb.Make)), strings.Compare(up(na.Model), up(nb.Model)), cmp.Compare(na.Year, nb.Year), strings.Compare(a, b))
	})
	if !slices.Equal(labels, want) {
		t.Errorf("the vehicles stand in the order\n%q\nwant make, model, year, partial VINs last\n%q", labels, want)
	}
	for _, p := range lotPartials {
		if i := slices.Index(labels, p); i < n-len(lotPartials) {
			t.Errorf("partial VIN %s is vehicle %d of %d; want it among the last", p, i+1, n)
		}
	}

	// A vehicle's page says what its card says, of a vehicle, and keeps
	// its { } requests.
	if n := strings.Count(sec, `class="api-btn icon"`); n != strings.Count(sec, `<li data-partner="`) {
		t.Errorf("%d of the vehicles' partner rows have a request", n)
	}
	body0 := regexp.MustCompile(`with <a href="(` + regexp.QuoteMeta(stockRequestPath) + `[^"]*)">this body</a>`).FindStringSubmatch(sec)
	if body0 == nil {
		t.Fatal("a vehicle's { } serves no request")
	}
	if rq := get(t, h, html.UnescapeString(body0[1])); !strings.Contains(rq, `"unpriced":true,"holds":"yard"`) {
		t.Errorf("a vehicle's request does not send its rows as the yard's: %s", rq)
	}
	first := regexp.MustCompile(`<h3><a href="([^"]*)">`).FindStringSubmatch(sec)
	vpage := get(t, h, html.UnescapeString(first[1]))
	if !strings.Contains(vpage, "This vehicle, in each partner&#8217;s language") || strings.Contains(vpage, "list price") || strings.Contains(vpage, "Parts of ") || strings.Contains(vpage, " parts ready") {
		t.Errorf("a vehicle's page reads as parts, or asks for a price:\n%s", vpage)
	}
	// A page of one vehicle counts none of one: each partner says its
	// state in a word, as the vehicle's card does (#521).
	for _, bad := range []string{`<span class="of">of 1`, "1 vehicle in stock", `class="allready"`} {
		if strings.Contains(vpage, bad) {
			t.Errorf("a page of one vehicle draws %q", bad)
		}
	}
	if rows, states := strings.Count(vpage, "<li>\n<span class=\"pname\">"), len(regexp.MustCompile(`<span class="vs-word">(Ready|After a fix|Can&#39;t tell yet)</span>`).FindAllString(vpage, -1)); rows == 0 || states != rows || !strings.Contains(vpage, "In stock") {
		t.Errorf("a page of one vehicle says %d states in a word among %d partner names, or not In stock", states, rows)
	}

	// A fix's page lists its vehicles.
	m := regexp.MustCompile(`<p class="fix-n"><a href="([^"]*)">`).FindStringSubmatch(body)
	if m == nil {
		t.Fatal("Fix first lists no fix")
	}
	list := get(t, h, html.UnescapeString(m[1]))
	if !strings.Contains(list, `>Its vehicles <span class="count">`) || strings.Contains(list, "A part with no name") || strings.Contains(list, " parts") {
		t.Errorf("a fix's page does not list vehicles:\n%s", list)
	}

	// A search counts vehicles, and lists them once.
	frag := html.UnescapeString(get(t, h, searchPath+"?source=lot-yard&find=LOT-0001"))
	if !strings.Contains(frag, `>Vehicles · 1</div>`) || strings.Contains(frag, `>Parts · `) || strings.Count(frag, `role="presentation">Vehicles`) != 1 {
		t.Errorf("a search of the lot does not count one vehicle, once:\n%s", frag)
	}
	if strings.Contains(frag, "A part with no name") || !strings.Contains(frag, `<span class="type">Vehicle</span>`) {
		t.Errorf("a vehicle found is named as a part:\n%s", frag)
	}
}
