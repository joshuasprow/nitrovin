package ui

import (
	"bytes"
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
// are whole vehicles counts vehicles everywhere it counts, in its
// figures, its reasons and its lanes, and a vehicle's page says each
// partner's state in a word, never "0 of 1".
func TestLotVehicles(t *testing.T) {
	h, vins := lotServer(t)
	body := get(t, h, "/inventory?source=lot-yard&score=1")
	n := len(vins)
	if !strings.Contains(body, fmt.Sprintf(`<p class="fx-of">%d vehicles of stock source lot-yard`, n)) {
		t.Error("the page does not count the lot's vehicles")
	}
	held := heldOf(body)
	if len(held) == 0 {
		t.Fatal("no partner's figures scored")
	}
	for _, r := range held {
		if r.total != n {
			t.Errorf("%s: held back of %d; want of the lot's %d vehicles", r.name, r.total, n)
		}
	}
	lanes := get(t, h, "/inventory?source=lot-yard&lanes=")
	for _, s := range []string{"One vehicle, in each partner&#8217;s words", "Type or paste a vehicle into", "Source: type or paste the vehicle"} {
		if !strings.Contains(lanes, s) {
			t.Errorf("the lanes do not say %q", s)
		}
	}
	reasons := reasonsOf(body)
	if len(reasons) == 0 {
		t.Fatal("Fix first lists no fix")
	}
	for _, r := range reasons {
		page := get(t, h, r.href)
		for _, s := range []string{"</strong> part", "Its parts", "field of each part,", "A part with no name"} {
			if strings.Contains(page, s) || strings.Contains(lanes, s) {
				t.Errorf("an inventory of vehicles says %q (%s)", s, r.id)
			}
		}
		open := openReasonOf(page)
		if !regexp.MustCompile(`<dt>Held back</dt><dd><strong>[\d,]+</strong> vehicles?[ <]`).MatchString(open) || !strings.Contains(open, `<h3>Its vehicles <span class="count">`) || len(partsOf(open)) == 0 {
			t.Errorf("%s, open, does not count and list vehicles\n%.900s", r.id, open)
		}
	}

	// A vehicle's page says each partner's state, of a vehicle, and
	// keeps its { } requests.
	vpage := get(t, h, "/inventory?source=lot-yard&vehicle="+vins[0])
	body0 := regexp.MustCompile(`with <a href="(` + regexp.QuoteMeta(stockRequestPath) + `[^"]*)">this body</a>`).FindStringSubmatch(vpage)
	if body0 == nil {
		t.Fatal("a vehicle's { } serves no request")
	}
	if rq := get(t, h, html.UnescapeString(body0[1])); !strings.Contains(rq, `"unpriced":true,"holds":"yard"`) {
		t.Errorf("a vehicle's request does not send its rows as the yard's: %s", rq)
	}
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
	all := regexp.MustCompile(`<p class="fx-all"><a href="([^"]*)">All [\d,]+ vehicles?</a></p>`).FindStringSubmatch(body)
	if all == nil {
		t.Fatal("the reason open links no page of its vehicles")
	}
	list := get(t, h, html.UnescapeString(all[1]))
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
