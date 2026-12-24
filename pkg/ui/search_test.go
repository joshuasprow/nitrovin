package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// TestEditDistance: one edit is an insertion, a deletion, a change or a
// swap of two letters side by side; past the limit it stops.
func TestEditDistance(t *testing.T) {
	for _, c := range []struct {
		a, b  string
		limit int
		want  int
	}{
		{"TOYTA", "TOYOTA", 2, 1},
		{"STRATER", "STARTER", 2, 1},
		{"COROLA", "COROLLA", 2, 1},
		{"SILVERDO", "SILVERADO", 2, 1},
		{"HEDLAMP", "HEADLAMP", 2, 1},
		{"CAMRY", "CAMRY", 1, 0},
		{"FORD", "HONDA", 1, 2},
		{"ALTERNATR", "ALTERNATOR", 2, 1},
		{"TRANSMISION", "TRANSMISSION", 2, 1},
		{"STARTER", "RADIATOR", 2, 3},
	} {
		if got := editDistance(c.a, c.b, c.limit); got != c.want {
			t.Errorf("editDistance(%s, %s, %d) = %d; want %d", c.a, c.b, c.limit, got, c.want)
		}
	}
	if typoLimit(3) != 0 || typoLimit(4) != 1 || typoLimit(5) != 1 || typoLimit(6) != 2 {
		t.Error("typoLimit: want none under 4 letters, 1 to 5, 2 from 6")
	}
}

// searchOf is the Demo Yard's search scope on h.
func searchOf(t *testing.T, h *Handler) *searchScope {
	t.Helper()
	input, err := h.landingDemo(demoYard)
	if err != nil {
		t.Fatal(err)
	}
	sc, err := h.searchScopeOf(httptest.NewRequest("GET", "/inventory", nil), input)
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

// stocks are the stock numbers of the parts v found, in its order.
func stocks(v *searchView) []string {
	var out []string
	for _, p := range v.Parts {
		out = append(out, p.Stock)
	}
	return out
}

// TestSearchMatcher (#493): the Demo Yard read as a counter asks for a
// part. Make and model in any order or spelling, nicknames, typos,
// two-digit years and ranges, part words with synonyms and prefixes, and
// numbers whole or partial each find the parts they name; a word it
// cannot read is said and narrows nothing; relevance ranks first, then
// the parts ready for the fewest partners.
func TestSearchMatcher(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, false)
	sc := searchOf(t, h)
	ys, err := h.theYardScore()
	if err != nil {
		t.Fatal(err)
	}
	// row is the Demo Yard's row of stock number s.
	row := func(s string) contract.AcceptanceRowResult {
		for _, r := range ys.answer.Rows {
			if r.Fields["stock_number"] == s {
				return r
			}
		}
		t.Fatalf("no row %s", s)
		return contract.AcceptanceRowResult{}
	}
	// every reports whether each part v found holds.
	every := func(v *searchView, holds func(r contract.AcceptanceRowResult) bool) bool {
		for _, s := range stocks(v) {
			if s != "" && !holds(row(s)) {
				return false
			}
		}
		return v.PartsN > 0
	}
	maria := sc.search("2017 F-150 starter")
	if got := stocks(maria); len(got) != 2 || got[0] != "DEMO-24083-01" {
		t.Fatalf("2017 F-150 starter: %q; want the starter with no VIN, not ready for one partner, first of 2", got)
	}
	if p := maria.Parts[0]; p.Summary != "Not ready for demo-aces-shaped" || p.Verdicts[0].Fix != "Add the VIN." || p.Href != "/inventory?demo=demo-yard&row="+strconv.Itoa(row("DEMO-24083-01").Row)+"#part" {
		t.Errorf("Maria's part: %+v; want not ready for demo-aces-shaped, its fix to add the VIN, opening in the lanes", p)
	}
	// The same, in any order and spelling.
	for _, q := range []string{"F150 2017 starter", "ford f150 starter 2017", "starter 2017 Ford F-150", "'17 f 150 starter", "17 F150 starter", "starters 2017 F-150", "strater 2017 f150", "2017 ford f150 starter motor"} {
		if got := stocks(sc.search(q)); !slices.Equal(got, stocks(maria)) {
			t.Errorf("%s: %q; want %q", q, got, stocks(maria))
		}
	}
	isModel := func(year0, year1 int, model string) func(r contract.AcceptanceRowResult) bool {
		return func(r contract.AcceptanceRowResult) bool {
			yr := atoi(t, r.Fields["year"])
			return yr >= year0 && yr <= year1 && strings.Contains(r.Fields["vehicle"], "model="+model)
		}
	}
	for _, c := range []struct {
		q     string
		holds func(r contract.AcceptanceRowResult) bool
		read  string
	}{
		// Nicknames.
		{"chevy tahoe", isModel(0, 9999, "Tahoe"), "Vehicle Chevrolet"},
		{"vw jetta", isModel(0, 9999, "Jetta"), "Vehicle Volkswagen"},
		// Typos, an edit or two on a word of 4 letters or more.
		{"Toyta Corola", isModel(0, 9999, "Corolla"), "Vehicle Toyota (for “Toyta”)"},
		{"silverdo", isModel(0, 9999, "Silverado"), "Vehicle Chevrolet Silverado (for “silverdo”)"},
		// Years: two digits, ranges.
		{"'17 silverado", isModel(2017, 2017, "Silverado"), "Year 2017"},
		{"2015-2017 tahoe", isModel(2015, 2017, "Tahoe"), "Years 2015 to 2017"},
		{"2015 to 2017 tahoe", isModel(2015, 2017, "Tahoe"), "Years 2015 to 2017"},
		{"15-17 tahoe", isModel(2015, 2017, "Tahoe"), "Years 2015 to 2017"},
		{"tahoe 2015 - 2017", isModel(2015, 2017, "Tahoe"), "Years 2015 to 2017"},
		// Model names in other words: a partner's list, vPIC's.
		{"f150 pickup", isModel(0, 9999, "F-150"), "Vehicle"},
		{"rav 4", isModel(0, 9999, "RAV4"), "Vehicle"},
		{"crv", isModel(0, 9999, "CR-V"), "Vehicle"},
	} {
		v := sc.search(c.q)
		if !every(v, c.holds) {
			t.Errorf("%s: %d parts, %q; want each of them, at least one", c.q, v.PartsN, stocks(v))
		}
		said := ""
		for _, r := range v.Read {
			said += r.Kind + " " + r.As + "; "
		}
		if !strings.Contains(said, c.read) {
			t.Errorf("%s read as %q; want %q", c.q, said, c.read)
		}
	}
	// A make that became its own brand (#499): vPIC files the newer Rams
	// under the make Ram and the older under Dodge's model Ram, and
	// "dodge ram" finds both.
	if ram, v := stocks(sc.search("ram 1500")), sc.search("dodge ram"); len(ram) == 0 || !slices.Equal(stocks(v), ram) || len(v.Read) != 1 || v.Read[0].As != "Dodge Ram" {
		t.Errorf("dodge ram: %d parts, read %+v; want the %d of ram 1500, read as Dodge Ram", v.PartsN, v.Read, len(ram))
	}
	// Part words: synonyms, prefixes, typos.
	for q, part := range map[string]string{"headlight": "Headlamp Assembly", "headlights": "Headlamp Assembly", "tranny": "Transmission", "alt": "Alternator", "radiat": "Radiator", "hedlamp": "Headlamp Assembly", "ecu": "Engine Control Module"} {
		v := sc.search(q)
		if v.PartsN == 0 || slices.ContainsFunc(v.Parts, func(p searchPart) bool { return p.Part != part }) {
			t.Errorf("%s: %d parts; want each a %s", q, v.PartsN, part)
		}
	}
	// Numbers: a stock, interchange or OE number or part code whole; 5
	// characters or more with a digit inside one; a VIN whole or in part.
	vin := "1FTEW1EG9HF101477"
	for q, holds := range map[string]func(r contract.AcceptanceRowResult) bool{
		"DEMO-1601":     func(r contract.AcceptanceRowResult) bool { return r.Fields["interchange"] == "DEMO-1601" },
		"demo 1601":     func(r contract.AcceptanceRowResult) bool { return r.Fields["interchange"] == "DEMO-1601" },
		"DEMO-24083-01": func(r contract.AcceptanceRowResult) bool { return r.Fields["stock_number"] == "DEMO-24083-01" },
		"24083":         func(r contract.AcceptanceRowResult) bool { return strings.Contains(r.Fields["stock_number"], "24083") },
		"1601": func(r contract.AcceptanceRowResult) bool {
			return slices.ContainsFunc([]string{"stock_number", "interchange", "oe_number", "part_code", "vin"}, func(k string) bool { return strings.Contains(compact(r.Fields[k]), "1601") })
		},
		"DEMO-OE-713277": func(r contract.AcceptanceRowResult) bool { return r.Fields["oe_number"] == "DEMO-OE-713277" },
		vin:              func(r contract.AcceptanceRowResult) bool { return r.Fields["vin"] == vin },
		"HF101477":       func(r contract.AcceptanceRowResult) bool { return r.Fields["vin"] == vin },
	} {
		if v := sc.search(q); !every(v, holds) {
			t.Errorf("%s: %q; want each part it names", q, stocks(v))
		}
	}
	// Two digits are a year right beside a vehicle, and no later than
	// 2035.
	if v := sc.search("tahoe starter 15"); !slices.Equal(v.NotRead, []string{"15"}) {
		t.Errorf("tahoe starter 15: not read %q; want 15, not beside the vehicle", v.NotRead)
	}
	if v := sc.search("'49 tahoe"); !slices.Equal(v.NotRead, []string{"'49"}) {
		t.Errorf("'49 tahoe: not read %q; want '49, past 2035", v.NotRead)
	}
	// A nickname is no typo's: "hummer" is not BMW's "bimmer".
	if v := sc.search("hummer"); !slices.Equal(v.NotRead, []string{"hummer"}) {
		t.Errorf("hummer: read %+v; want it not read", v.Read)
	}
	// Four digits are a model year from 1950 to 2035, else a number's own
	// run of digits (#499): a bare 1601 is DEMO-1601's, never a run
	// inside DEMO-24216-01 or a VIN.
	if v := sc.search("1601"); !every(v, func(r contract.AcceptanceRowResult) bool { return r.Fields["interchange"] == "DEMO-1601" }) || len(v.Read) != 1 || v.Read[0].Kind != "Number" {
		t.Errorf("1601: %q, read %+v; want the parts of interchange DEMO-1601, read as a number", stocks(v), v.Read)
	}
	if v := sc.search("2017"); len(v.Read) != 1 || v.Read[0].Kind != "Year" {
		t.Errorf("2017: read %+v; want a year", v.Read)
	}
	// Four digits no number holds as its own run are not read, and narrow
	// nothing: inside a VIN alone (1477), a truck's series or an engine's
	// (#501's review).
	for q, base := range map[string]string{"1477": "", "chevy 2500 starter": "chevy starter", "chevrolet 2500": "chevrolet", "camry 2400": "camry", "f250 2500 starter": "f250 starter", "starter 3000": "starter"} {
		v := sc.search(q)
		n := 0
		if base != "" {
			n = sc.search(base).PartsN
		}
		four := slices.ContainsFunc(v.NotRead, func(w string) bool { return len(w) == 4 && strings.Trim(w, "0123456789") == "" })
		if v.PartsN != n || !four || slices.ContainsFunc(v.Read, func(r searchToken) bool { return r.Kind == "Number" }) {
			t.Errorf("%s: %d parts, not read %q; want the %d of %q and its four digits not read", q, v.PartsN, v.NotRead, n, base)
		}
	}
	// Three digits are no number.
	if v := sc.search("160"); v.PartsN != 0 || !slices.Equal(v.NotRead, []string{"160"}) {
		t.Errorf("160: %d parts, not read %q; want none found and it not read", v.PartsN, v.NotRead)
	}
	// A whole VIN lists its vehicle first, opening its page.
	if v := sc.search(vin); !v.VehiclesFirst || v.VehiclesN != 1 || v.Vehicles[0].Href != "/inventory?vehicle="+vin {
		t.Errorf("%s: vehicles first %v, %d vehicles; want its own, first, opening its page", vin, v.VehiclesFirst, v.VehiclesN)
	}
	// A word not read is said, and narrows nothing.
	if v := sc.search("2017 F-150 starter zzqx blorp"); !slices.Equal(v.NotRead, []string{"zzqx", "blorp"}) || !slices.Equal(stocks(v), stocks(maria)) {
		t.Errorf("unknown words: not read %q, found %q; want both said and the same parts", v.NotRead, stocks(v))
	}
	if v := sc.search("zzqx"); v.Asked || v.PartsN != 0 || v.Says() != "Nothing to find in “zzqx”" {
		t.Errorf("zzqx alone: asked %v, %d parts, says %q", v.Asked, v.PartsN, v.Says())
	}
	// Relevance first: a whole number over one inside another.
	if v := sc.search("DEMO-24083-01 24083"); len(v.Parts) == 0 || v.Parts[0].Stock != "DEMO-24083-01" {
		t.Errorf("a whole stock number beside a partial one: %q; want the whole one first", stocks(v))
	}
	// Then readiness: of equal matches, the fewest partners ready first.
	v := sc.search("tahoe")
	for i := 1; i < len(v.Parts); i++ {
		held := func(p searchPart) int {
			return len(p.Verdicts) - strings.Count(fmt.Sprint(p.Verdicts), " ok ")
		}
		if held(v.Parts[i]) > held(v.Parts[i-1]) {
			t.Errorf("tahoe: %s, ready for more partners, before %s", v.Parts[i-1].Stock, v.Parts[i].Stock)
		}
	}
	// What to fix first is #489's Fix first list, opening on the page's
	// reasons; a fix opens its reason there.
	first := sc.search("what should I fix first")
	if len(first.Asks) != 1 || first.Asks[0].Href != "/inventory?demo=demo-yard#reasons" || len(first.Fixes) == 0 || first.PartsN != 0 {
		t.Fatalf("what should I fix first: %+v; want its Ask opening #reasons, and its fixes", first)
	}
	read, ids := readProfiles(ys.answer.Profiles, sc.skip, cardIDs(ys.answer.Profiles))
	ff := newFixFirst(read, ids, ys.unknown)
	if f := first.Fixes[0]; f.Main != ff.Yard[0].Fix || f.Href != "/inventory?demo=demo-yard&reason="+ff.Yard[0].ID+"#reason" {
		t.Errorf("the first fix: %+v; want Fix first's first, %q, opening ?reason=%s", f, ff.Yard[0].Fix, ff.Yard[0].ID)
	}
	if page := get(t, h, first.Fixes[0].Href); !strings.Contains(openReasonOf(page), `<h2 id="reason-h">`+html.EscapeString(first.Fixes[0].Main)+`</h2>`) {
		t.Errorf("the first fix, %q, opens another reason at %s", first.Fixes[0].Main, first.Fixes[0].Href)
	}
	// The API is an Ask opening the API's documentation.
	for _, q := range []string{"api", "curl", "request.json", "what is the API"} {
		if v := sc.search(q); len(v.Asks) != 1 || v.Asks[0].Href != sc.apiDocs || sc.apiDocs == "" || v.PartsN != 0 || len(v.NotRead) != 0 {
			t.Errorf("%s: asks %+v, %d parts, not read %q; want its Ask opening the API's documentation alone", q, v.Asks, v.PartsN, v.NotRead)
		}
	}
	for _, f := range sc.search("price").Fixes {
		if !strings.Contains(strings.ToLower(f.Main), "price") {
			t.Errorf("price: the fix %q", f.Main)
		}
	}
	// An empty box asks what to fix first and offers examples.
	if v := sc.search(""); len(v.Asks) != 1 || len(v.Try) == 0 || v.Asked {
		t.Errorf("an empty box: %+v", v)
	}
}

// TestSearchStopWords (#493): a word that says nothing alone ("is",
// "what") is no vehicle, though a loaded vocabulary names a model so;
// the model is read when its make comes with it.
func TestSearchStopWords(t *testing.T) {
	d := embedded(t)
	path := filepath.Join(t.TempDir(), "short-names.jsonl")
	if err := os.WriteFile(path, []byte(`{"fields":["make","model"],"format":1,"kind":"vocabulary","name":"short-names","subject":"vehicle","version":"1"}
{"entry":{"make":"Lexus","model":"IS"},"mappings":[{"model":2184,"origin":"curated"}]}
{"entry":{"make":"Honda","model":"Fit"},"mappings":[{"model":1864,"origin":"curated"}]}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	short, err := vocab.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nitrovin.NewTranslator(d, append(seedFiles(t, false), short...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	sc := searchOf(t, New(served{tr}, log.New(io.Discard, "", 0)))
	for _, q := range []string{"what is not ready", "ford starter that is not ready", "what parts is ford missing"} {
		v := sc.search(q)
		if v.PartsN == 0 || slices.ContainsFunc(v.Read, func(r searchToken) bool { return strings.Contains(r.As, "Lexus") }) {
			t.Errorf("%s: %d parts, read %+v; want parts, and no Lexus", q, v.PartsN, v.Read)
		}
	}
	if v := sc.search("lexus is"); !slices.ContainsFunc(v.Read, func(r searchToken) bool { return r.Kind == "Vehicle" && r.As == "Lexus IS" }) {
		t.Errorf("lexus is: read %+v; want the Lexus IS", v.Read)
	}
}

// TestSearchPage (#493): without a script, Search is a link to the
// results page the server draws, GET /inventory?find=, a form and the results a
// section a kind, kept by no search engine; the palette's results come
// from /ui/landing/search; the vehicles' own Find is gone, its links
// moved to the search; a query past 256 bytes is refused.
func TestSearchPage(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, false)
	landing := get(t, h, "/inventory?demo=demo-yard")
	for _, want := range []string{
		`<a class="search-btn" href="/inventory?demo=demo-yard&amp;find=" aria-describedby="search-of">`,
		`<dialog class="palette" id="palette" aria-labelledby="palette-h" data-frag="/ui/landing/search?demo=demo-yard">`,
		`<input type="hidden" name="demo" value="demo-yard">`,
		`role="combobox"`,
	} {
		if !strings.Contains(landing, want) {
			t.Errorf("the landing lacks %s", want)
		}
	}
	if strings.Contains(landing, `id="find-q"`) {
		t.Error("the vehicles keep their own Find")
	}
	if vp := get(t, h, "/inventory?vehicle=1FTEW1EG9HF101477"); !strings.Contains(vp, `<a class="search-btn" href="/inventory?demo=demo-yard&amp;find="`) {
		t.Error("a vehicle's page has no Search")
	}

	status, hdr, page := response(t, h, "GET", "/inventory?demo=demo-yard&find=2017+F-150+starter", nil)
	if status != http.StatusOK || hdr.Get("X-Robots-Tag") != "noindex, nofollow" {
		t.Fatalf("the results page: %d, X-Robots-Tag %q", status, hdr.Get("X-Robots-Tag"))
	}
	for _, want := range []string{
		"<title>2017 F-150 starter · Search the Demo Yard · nitrovin</title>",
		`<h1>Search the Demo Yard</h1>`,
		`<form class="sform" method="get" action="/inventory" role="search" aria-label="Search the Demo Yard">`,
		`<input id="s-q" type="search" name="find" value="2017 F-150 starter"`,
		`<h2 id="sr-parts">Parts <span class="count">2</span></h2>`,
		`<li><a href="/inventory?demo=demo-yard&amp;row=423#part">Starter Motor · 2017 Ford F-150<span class="vh">: read it lane by lane</span></a>`,
		`<h2 id="sr-veh">Vehicles <span class="count">1</span></h2>`,
		`<a href="/inventory?vehicle=1FTEW1EG9HF101477">2017 FORD F-150</a>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the results page lacks %s", want)
		}
	}
	if !strings.Contains(get(t, h, "/inventory?demo=demo-yard&find=what+should+I+fix+first"), `<a href="/inventory?demo=demo-yard#reasons">What should I fix first?</a>`) || !strings.Contains(landing, `id="reasons"`) {
		t.Error("the results page's Ask does not open Fix first")
	}
	// The palette's results: one listbox, its options typed, the count
	// said once.
	frag := get(t, h, searchPath+"?demo=demo-yard&find=2017+F-150+starter")
	if !strings.HasPrefix(frag, `<div class="pr" data-says="2 parts, 1 vehicle" data-options="4">`) || strings.Count(frag, `role="listbox"`) != 1 || strings.Count(frag, `role="option"`) != 4 ||
		!strings.Contains(frag, `<a role="option" id="po-0" class="po po-part" href="/inventory?demo=demo-yard&amp;row=423#part"`) {
		t.Errorf("the palette's results:\n%s", frag)
	}
	if frag := get(t, h, searchPath+"?demo=demo-yard&find=zzqx"); strings.Contains(frag, `role="listbox"`) || !strings.Contains(frag, "Nothing to find in that.") {
		t.Errorf("nothing found: an empty listbox, or nothing said\n%s", frag)
	}
	// The vehicles' own Find moved to the search, for good.
	for target, want := range map[string]string{
		"/inventory?demo=demo-yard&q=ford+f150&make=Ford&page=2": "/inventory?demo=demo-yard&find=ford+f150",
		"/inventory?demo=demo-yard&q=&make=Ford":                 "/inventory?demo=demo-yard&make=Ford",
	} {
		if status, hdr, _ := response(t, h, "GET", target, nil); status != http.StatusMovedPermanently || hdr.Get("Location") != want {
			t.Errorf("GET %s: %d to %q; want 301 to %q", target, status, hdr.Get("Location"), want)
		}
	}
	if status, _, _ := response(t, h, "GET", "/inventory?demo=demo-yard&find="+strings.Repeat("a", maxSearch+1), nil); status != http.StatusBadRequest {
		t.Errorf("a query past %d bytes: %d; want 400", maxSearch, status)
	}
}

// countRows counts the rows a Pages' acceptances hand to Each.
type countRows struct {
	Pages
	rows *atomic.Int64
}

func (c countRows) Acceptance(ctx context.Context, req contract.AcceptanceRequest) (contract.Acceptance, error) {
	if each := req.Each; each != nil {
		req.Each = func(r contract.AcceptanceRowResult) error {
			c.rows.Add(1)
			return each(r)
		}
	}
	return c.Pages.Acceptance(ctx, req)
}

// TestSearchStockBounded (#493): a search of a stock source no Score it
// scored reads at most searchScan rows, never the source whole, and says
// so; once scored, a search reads the score kept and no row of the
// source.
func TestSearchStockBounded(t *testing.T) {
	d := embedded(t)
	const total = 1500
	var b strings.Builder
	b.WriteString(`{"format":1,"kind":"stock","name":"big-stock","version":"1","source":"yard","as_of":"2026-11-12","fields":["stock_number","row"],"pin":["row"]}` + "\n")
	vins := []string{"1FTEW1EG7FFA12345", "1GCVKREC6EZ123456", "4T1B11HK7JU512345", "2T3W1RFV8KW012345"}
	for i := range total {
		fmt.Fprintf(&b, `{"id":"BIG-%04d","location":"demo-north","vin":%q,"fields":{"stock_number":"BIG-%04d","row":"R-%d"}}`+"\n", i, vins[i%len(vins)], i, i%7)
	}
	path := filepath.Join(t.TempDir(), "big-stock.jsonl")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	big, err := vocab.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nitrovin.NewTranslator(d, append(seedFiles(t, false), big...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	h := New(served{tr}, log.New(io.Discard, "", 0))
	var rows atomic.Int64
	h.p = countRows{h.p, &rows}
	// A plain visit reads a sample of the source once, to guess the
	// vocabularies its rows are read through.
	get(t, h, "/inventory?source=big-stock")
	rows.Store(0)
	q := sourceQuery(t, h, "big-stock")
	page := html.EscapeString(q.Encode())
	q.Set(scoreParam, "1")
	score := html.EscapeString(q.Encode())

	frag := get(t, h, searchPath+"?source=big-stock&find=BIG-0007")
	if n := rows.Load(); n != searchScan {
		t.Errorf("a search of the source not scored read %d rows; want %d of its %d", n, searchScan, total)
	}
	if !strings.Contains(frag, "Read the first 1,000 vehicles of stock source big-stock only. Score it to search every vehicle, and to see what to fix first.") || !strings.Contains(frag, "BIG-0007") {
		t.Errorf("the bounded search does not say what it read, or misses BIG-0007\n%s", frag)
	}
	if frag := get(t, h, searchPath+"?source=big-stock&find=BIG-1400"); strings.Contains(frag, `class="code">BIG-1400</span>`) {
		t.Error("the bounded search found a row past the rows it may read")
	}
	if frag := get(t, h, searchPath+"?source=big-stock&find=what+should+I+fix+first"); !strings.Contains(frag, `href="/inventory?`+score+`#held"`) {
		t.Errorf("what to fix first, the source not scored: no Score it\n%s", frag)
	}

	scored := get(t, h, "/inventory?source=big-stock&score=1")
	rows.Store(0)
	frag = get(t, h, searchPath+"?source=big-stock&find=BIG-1400")
	if n := rows.Load(); n != 0 {
		t.Errorf("a search of the source scored read %d of its rows; want its kept score alone", n)
	}
	if !strings.Contains(frag, `class="code">BIG-1400</span>`) || strings.Contains(frag, "Read the first") {
		t.Errorf("the scored source's search misses BIG-1400, or says it read only some\n%s", frag)
	}
	// Its reasons, or, with nothing held back, the partners' figures:
	// whichever the scored page draws.
	at := "held"
	if len(reasonsOf(scored)) > 0 {
		at = "reasons"
	}
	if frag := get(t, h, searchPath+"?source=big-stock&find=what+should+I+fix+first"); !strings.Contains(frag, `href="/inventory?`+page+`#`+at+`"`) || !strings.Contains(scored, `id="`+at+`"`) {
		t.Errorf("what to fix first, the source scored: no link to the page's #%s\n%s", at, frag)
	}
}

// panickyScan is a Pages whose acceptance of a source, read row by row,
// panics while on is set.
type panickyScan struct {
	Pages
	on *atomic.Bool
}

func (p panickyScan) Acceptance(ctx context.Context, req contract.AcceptanceRequest) (contract.Acceptance, error) {
	if req.Each != nil && p.on.Load() {
		panic("injected fault")
	}
	return p.Pages.Acceptance(ctx, req)
}

// TestSearchBuildPanic (#493): a build that panics fails the search that
// asked for it, a 500 in words, and leaves the server up: the next
// search builds again and answers.
func TestSearchBuildPanic(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, true)
	// A plain visit reads a sample of the source once, to guess its
	// vocabularies, before the fault.
	get(t, h, "/inventory?source=demo-yard-stock")
	var on atomic.Bool
	on.Store(true)
	h.p = panickyScan{h.p, &on}
	var logged strings.Builder
	h.log = log.New(&logged, "", 0)
	if status, _, body := response(t, h, "GET", searchPath+"?source=demo-yard-stock&find=DEMO-Y-03", nil); status != http.StatusInternalServerError || !strings.Contains(body, "injected fault") {
		t.Errorf("a build that panics: %d; want 500 saying why\n%.400s", status, body)
	}
	// The log has the stack the panic happened on, the build's, not the
	// request's that panicked again.
	if l := logged.String(); !strings.Contains(l, "panic serving GET "+searchPath) || !strings.Contains(l, "panickyScan.Acceptance") || !strings.Contains(l, "indexCache).build") {
		t.Errorf("the log lacks the panic's own stack:\n%s", l)
	}
	on.Store(false)
	if frag := get(t, h, searchPath+"?source=demo-yard-stock&find=DEMO-Y-03"); !strings.Contains(frag, `class="code">DEMO-Y-03</span>`) {
		t.Errorf("the search after the panic misses DEMO-Y-03\n%s", frag)
	}
}

// TestSearchStockIndexes (#493): searches alternating between two kept
// scores build each one's index once, and hold both; a score scored
// again leaves its index, which the next search builds anew; and a
// score that leaves the kept ones takes its index with it.
func TestSearchStockIndexes(t *testing.T) {
	d := embedded(t)
	dir := t.TempDir()
	var files []*vocab.File
	for _, name := range []string{"stock-a", "stock-b"} {
		var b strings.Builder
		b.WriteString(`{"format":1,"kind":"stock","name":"` + name + `","version":"1","source":"yard","as_of":"2026-11-12","fields":["stock_number","row"],"pin":["row"]}` + "\n")
		for i := range 40 {
			fmt.Fprintf(&b, `{"id":"%s-%02d","location":"demo-north","vin":"1FTEW1EG7FFA12345","fields":{"stock_number":"%s-%02d","row":"R-1"}}`+"\n", name, i, name, i)
		}
		path := filepath.Join(dir, name+".jsonl")
		if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		f, err := vocab.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f...)
	}
	tr, err := nitrovin.NewTranslator(d, append(seedFiles(t, false), files...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	h := New(served{tr}, log.New(io.Discard, "", 0))
	get(t, h, "/inventory?source=stock-a&score=1")
	get(t, h, "/inventory?source=stock-b&score=1")
	for range 3 {
		for _, s := range []string{"stock-a", "stock-b"} {
			if frag := get(t, h, searchPath+"?source="+s+"&find="+s+"-07"); !strings.Contains(frag, `class="code">`+strings.ToUpper(s)+`-07</span>`) && !strings.Contains(frag, `class="code">`+s+`-07</span>`) {
				t.Fatalf("%s: its part 07 not found\n%s", s, frag)
			}
		}
	}
	if n := h.indexBuilds.Load(); n != 2 {
		t.Errorf("searches alternating between two scores built %d indexes; want each once, 2", n)
	}
	// Scored again: the old score's index goes, the next search builds.
	get(t, h, "/inventory?source=stock-a&score=1")
	h.stockIx.mu.Lock()
	held := len(h.stockIx.by)
	h.stockIx.mu.Unlock()
	if held != 1 {
		t.Errorf("after stock-a is scored again %d indexes are held; want stock-b's alone", held)
	}
	get(t, h, searchPath+"?source=stock-a&find=x")
	if n := h.indexBuilds.Load(); n != 3 {
		t.Errorf("a search of the score taken again built %d indexes in all; want 3", n)
	}
	// Past the kept scores, the oldest go with their indexes.
	for i := range maxKeptScores {
		h.kept.put(fmt.Sprint("newer-", i), &stockScore{at: time.Now().Add(time.Hour)})
	}
	h.stockIx.mu.Lock()
	defer h.stockIx.mu.Unlock()
	if n := len(h.stockIx.by); n != 0 {
		t.Errorf("%d indexes of scores no longer kept are held; want none", n)
	}
}

// TestSearchOwnFile (#493): a visitor's file is searched by the
// browser's module, as its landing is drawn: no request to the server
// carries the query, a word of it, or a row; the only requests are the
// file's VINs, to be decoded, the same whatever is asked, and asked once
// a file and column map.
func TestSearchOwnFile(t *testing.T) {
	d := embedded(t)
	s, l, h := seedBrowser(t, d, newDisk())
	if _, err := l.LoadInventory("my-yard.csv", demoYardBytes(t)); err != nil {
		t.Fatal(err)
	}
	gets, posts := len(s.gets), len(s.posts)
	frag := get(t, h, searchPath+"?file=my-yard.csv&find=2017+F-150+starter")
	if !strings.Contains(frag, `data-says="2 parts, 1 vehicle"`) || !strings.Contains(frag, "DEMO-24083-01") || !strings.Contains(frag, `href="/inventory?file=my-yard.csv&amp;row=423#part"`) {
		t.Errorf("the file's search misses Maria's starter\n%s", frag)
	}
	first := len(s.posts) - posts
	for _, q := range []string{"HF101477", "DEMO-1601", "what should I fix first"} {
		get(t, h, searchPath+"?file=my-yard.csv&find="+url.QueryEscape(q))
	}
	page := get(t, h, "/inventory?file=my-yard.csv&find=chevy+tahoe")
	if !strings.Contains(page, `<h1>Search my-yard.csv</h1>`) || !strings.Contains(page, ` · 2013 CHEVROLET Tahoe<span class="vh">: read it lane by lane</span>`) {
		t.Error("the file's results page misses the Tahoe's parts")
	}
	if n := len(s.posts) - posts; n != first {
		t.Errorf("searches after the first sent %d more requests; want none: the file is read once", n-first)
	}
	for _, g := range s.gets[gets:] {
		for _, word := range []string{"find", "starter", "F-150", "F150", "HF101477", "1601", "fix", "tahoe", "my-yard"} {
			if strings.Contains(strings.ToLower(g), strings.ToLower(word)) {
				t.Errorf("the server got GET %s, naming %q", g, word)
			}
		}
	}
	for _, body := range s.posts[posts:] {
		var items []batchItem
		if err := json.Unmarshal(body, &items); err != nil {
			t.Errorf("the server got a body that is no batch of VINs: %.200s", body)
			continue
		}
		for _, word := range []string{"starter", "Starter", "F-150", "DEMO-", "Tahoe", "fix"} {
			if strings.Contains(string(body), word) {
				t.Errorf("a request to the server carries %q", word)
			}
		}
	}
}
