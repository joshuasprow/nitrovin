package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// shelfVINs is how many vehicles the shelf fixture's parts come off.
const shelfVINs = 6

// shelfServer serves the seed with a stock source, shelf, shaped as a
// yard that numbers its stock by vehicle: a shelf whose header says
// acceptance_vehicle catalog and declares the fields stock_number,
// part_code, interchange, price, grade, side, vin, vehicle and year, its
// parts filed under a catalog vehicle with no number, every part of a
// VIN given that vehicle's one stock number. Its first rows, more than
// the landing's first page, are parts every partner can read; after
// them, mirrors with no side (the ACES-shaped receiver's required
// position) and parts of a code no vocabulary places (its unmapped
// part), so no fix of theirs has an example among the first rows; then
// a front and a rear brake rotor of the first vehicle, filed under
// DEMO-ROT, which demo-part-codes maps to both. Every part is filed under
// a 2016 Ford F150, which none of its VINs decodes to, so a name says
// which it was read from. Beside the seed's partners is demo-typed, which
// names a part by its part type on the spine itself and a vehicle on
// vPIC, so what it calls them is spine entries, not a vocabulary's. It is
// served with its VINs.
func shelfServer(t *testing.T) (*Handler, []string) {
	t.Helper()
	d := embedded(t)
	seed, _ := seedServer(t, d, false)
	y, err := seed.theYard()
	if err != nil {
		t.Fatal(err)
	}
	var vins []string
	for _, g := range y.groups {
		if len(g.VIN) == 17 && len(vins) < shelfVINs {
			vins = append(vins, g.VIN)
		}
	}
	if len(vins) < shelfVINs {
		t.Fatalf("the Demo Yard has %d VINs; want %d", len(vins), shelfVINs)
	}
	var b bytes.Buffer
	b.WriteString(`{"format":1,"kind":"stock","name":"shelf","version":"1","source":"shelf","as_of":"2026-12-01","catalog":"demo-catalog","acceptance_vehicle":"catalog","fields":["stock_number","part_code","interchange","price","grade","side","vin","vehicle","year"]}` + "\n")
	row := func(n int, vin, code, typ, side string) {
		f := map[string]string{"stock_number": shelfStock(vin, vins), "part_code": code, "interchange": fmt.Sprintf("DEMO-1%04d", n%900), "price": "120.00", "grade": "B", "vin": vin}
		if side != "" {
			f["side"] = side
		}
		line, err := json.Marshal(map[string]any{"id": fmt.Sprintf("SH-%05d", n), "location": "demo-north", "part": map[string]string{"spine": "demo-part-types", "id": typ}, "vehicle": map[string]string{"make": "Ford", "model": "F150"}, "year": 2016, "fields": f})
		if err != nil {
			t.Fatal(err)
		}
		b.Write(append(line, '\n'))
	}
	n := 0
	for ; n < int(landingPage)+100; n++ {
		if n%2 == 0 {
			row(n, vins[n%len(vins)], "DEMO-ALT", "alternator", "")
		} else {
			row(n, vins[n%len(vins)], "DEMO-RAD", "radiator", "")
		}
	}
	for i := range 12 {
		row(n, vins[i%len(vins)], "DEMO-MIR", "mirror", "")
		n++
	}
	for i := range 5 {
		row(n, vins[i%len(vins)], "DEMO-SEAT", "alternator", "")
		n++
	}
	for _, typ := range []string{"brake-rotor-front", "brake-rotor-rear"} {
		row(n, vins[0], "DEMO-ROT", typ, "")
		n++
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "shelf.jsonl"), b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	typed := `{"format":1,"kind":"profile","name":"demo-typed","version":"1","note":"demo: an invented receiver that names a part by its part type; no real partner's rules","vehicles":{"name":"vpic"},"parts":{"name":"demo-part-types"}}` + "\n" +
		`{"rule":"unmapped-part","field":"part_code","reason":"unmapped-part","fix":"Map the part code to a part type."}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "demo-typed.jsonl"), []byte(typed), 0o644); err != nil {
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

// shelfStock is the one stock number of every part of vin, the i-th of
// vins: DEMO-SV and its place.
func shelfStock(vin string, vins []string) string {
	for i, v := range vins {
		if v == vin {
			return fmt.Sprintf("DEMO-SV%02d", i+1)
		}
	}
	return ""
}

// fixesOf are the reasons body's page lists, the yard's and each
// partner's own, each opened on h: how many parts it holds, each once,
// and the first of them the page names.
func fixesOf(t *testing.T, h *Handler, body string) (parts []int, examples [][]pagePart) {
	t.Helper()
	for _, r := range reasonsOf(body) {
		open := openReasonOf(get(t, h, r.href))
		m := regexp.MustCompile(`<h3>Its parts <span class="count">([\d,]+)</span></h3>`).FindStringSubmatch(open)
		if m == nil {
			t.Fatalf("%s, open, counts no parts\n%.900s", r.id, open)
		}
		n, _ := strconv.Atoi(strings.ReplaceAll(m[1], ",", ""))
		parts, examples = append(parts, n), append(examples, partsOf(open))
	}
	return parts, examples
}

// TestShelfVehicleParts: a yard that numbers its stock by vehicle, every
// part of a VIN under one stock number, on a shelf scored whole. Each
// reason, open, names up to eight of its parts, wherever in the source
// they lie, the first page of rows or past it; every list of parts names each by
// its type first, through the yard's part vocabulary, else its part
// code, never by the stock number its vehicle's parts share; and a
// vehicle of the score has its page, as the Demo Yard's does, read from
// the score kept, or a 404 that names the source and says to score it.
func TestShelfVehicleParts(t *testing.T) {
	h, vins := shelfServer(t)
	if status, _, body := response(t, h, http.MethodGet, "/inventory?source=shelf&vehicle=1N4AL3AP8DC101466", nil); status != http.StatusNotFound || !strings.Contains(body, "No score of stock source shelf is kept: score it on the page first.") || strings.Contains(body, "Demo Yard") {
		t.Errorf("a vehicle of a source not scored: %d\n%.600s", status, body)
	}
	body := get(t, h, "/inventory?source=shelf&score=1")

	// Every reason names its first parts, up to eight: the mirrors with
	// no side and the parts of an unplaced code lie past the first page.
	parts, examples := fixesOf(t, h, body)
	if len(parts) == 0 {
		t.Fatal("the scored shelf lists no fix")
	}
	seen := map[string]bool{}
	for i, n := range parts {
		if len(examples[i]) != min(n, fixPageParts) {
			t.Errorf("a fix of %d parts names %d: %+v; want %d", n, len(examples[i]), examples[i], min(n, fixPageParts))
		}
		for _, e := range examples[i] {
			seen[strings.SplitN(e.name, " · ", 2)[0]] = true
			if strings.HasPrefix(e.name, "DEMO-SV") || !strings.HasPrefix(e.stock, "DEMO-SV") {
				t.Errorf("a fix names a part by its stock number, or says none beside it: %+v", e)
			}
		}
	}
	for _, word := range []string{"Door Mirror", "DEMO-SEAT"} {
		if !seen[word] {
			t.Errorf("no fix names a part %s; named %v", word, slices.Sorted(maps.Keys(seen)))
		}
	}

	// A vehicle of the score has its page, read from the score kept,
	// its heading the vehicle its VIN decodes to.
	vin := vins[0]
	names, err := h.decodeNames([]yardGroup{{Key: vin, VIN: vin}})
	if err != nil {
		t.Fatal(err)
	}
	label := html.EscapeString(names[vin].Label)
	base := sourceQuery(t, h, "shelf")
	if base.Get("part_code") != "demo-yard-codes" {
		t.Fatalf("the shelf's rows say the choice %v; want its part codes read through demo-yard-codes", base)
	}
	of := sourceQuery(t, h, "shelf")
	of.Set(vehicleParam, vin)
	page := "/inventory?" + of.Encode()
	status, _, pg := response(t, h, http.MethodGet, page, nil)
	if status != http.StatusOK {
		t.Fatalf("%s: %d\n%.600s", page, status, pg)
	}
	for _, want := range []string{
		"<h1>" + label + "</h1>",
		`<p class="back"><a href="/inventory?` + html.EscapeString(base.Encode()) + `">Fix first</a></p>`,
		`<a class="word" href="/inventory?f.`,
		`<p><code>POST /v1/acceptance</code> with <a href="` + stockRequestPath + `?`,
	} {
		if !strings.Contains(pg, want) {
			t.Errorf("%s: no %s", page, want)
		}
	}
	if strings.Contains(pg, "Demo Yard") {
		t.Errorf("%s says it is the Demo Yard's", page)
	}
	// So does a search's Vehicle.
	if found := get(t, h, "/inventory?"+base.Encode()+"&find="+vin); !strings.Contains(found, `href="`+html.EscapeString(page)+`"`) {
		t.Errorf("a search of %s does not open its page, %s", vin, page)
	}
	words := regexp.MustCompile(`<a class="word" href="[^"]*">([^<]*)<span class="vh">`).FindAllStringSubmatch(pg, -1)
	if len(words) == 0 {
		t.Fatalf("%s lists no part", page)
	}
	for _, w := range words {
		if !slices.Contains([]string{"Alternator", "Radiator", "Door Mirror", "DEMO-SEAT", "DEMO-ROT"}, w[1]) {
			t.Errorf("%s names a part %q; want its type, else its code", page, w[1])
		}
	}

	// Its parts for a partner, as its score's popover lists them: each by
	// its type, then the stock number all of them share.
	stock := ""
	if m := regexp.MustCompile(`(DEMO-SV\d\d)`).FindStringSubmatch(pg); m != nil {
		stock = m[1]
	}
	list := get(t, h, vehiclePartsPath+"?"+vehiclePartsQuery(url.Values{"source": {"shelf"}}, vin, "demo-aces-shaped", 1))
	items := regexp.MustCompile(`<span class="vp-name">([^<]+)</span>`).FindAllStringSubmatch(list, -1)
	if len(items) == 0 || stock == "" {
		t.Fatalf("the vehicle's parts list %d parts, stock %q:\n%.600s", len(items), stock, list)
	}
	for _, it := range items {
		name := html.UnescapeString(it[1])
		if word, s, _ := strings.Cut(name, " · "); s != stock || !slices.Contains([]string{"Alternator", "Radiator", "Door Mirror", "DEMO-SEAT", "DEMO-ROT"}, word) {
			t.Errorf("a part of %s is %q; want its type, then %s", vin, name, stock)
		}
	}

	// A vehicle the score lacks is a 404 that names the source's score,
	// never the Demo Yard.
	for _, target := range []string{
		"/inventory?source=shelf&vehicle=1N4AL3AP8DC101466XX",
		vehiclePartsPath + "?source=shelf&vehicle=NOPE&partner=demo-aces-shaped",
		stockRequestPath + "?source=shelf&vehicle=NOPE",
	} {
		status, _, body := response(t, h, http.MethodGet, target, nil)
		if status != http.StatusNotFound || !strings.Contains(body, "The score of stock source shelf holds no vehicle") || strings.Contains(body, "Demo Yard") {
			t.Errorf("%s: %d\n%.600s", target, status, body)
		}
	}
}

// shelfWords are the names vehicle vin's page gives its parts, on the
// shelf scored through the vocabulary choice query, every page of them,
// and the names its parts list gives them for demo-aces-shaped.
func shelfWords(t *testing.T, h *Handler, query, vin string) (words, listed map[string]bool) {
	t.Helper()
	words, listed = map[string]bool{}, map[string]bool{}
	for page := 1; page <= 3; page++ {
		pg := get(t, h, "/inventory?"+query+"&vehicle="+vin+"&page="+strconv.Itoa(page))
		for _, w := range regexp.MustCompile(`<a class="word" href="[^"]*">([^<]*)<span class="vh">`).FindAllStringSubmatch(pg, -1) {
			words[html.UnescapeString(w[1])] = true
		}
		list := get(t, h, vehiclePartsPath+"?"+query+"&vehicle="+vin+"&partner=demo-aces-shaped&page="+strconv.Itoa(page))
		for _, it := range regexp.MustCompile(`<span class="vp-name">([^<]+)</span>`).FindAllStringSubmatch(list, -1) {
			word, _, _ := strings.Cut(html.UnescapeString(it[1]), " · ")
			listed[word] = true
		}
	}
	return words, listed
}

// TestShelfPartNames (#510): a part is named by its type only where the
// yard's own part vocabulary names one for certain. A code mapped to
// several types (DEMO-ROT, every brake rotor) is named by the code, not
// its first type; and a source scored with no part vocabulary names
// every part by its code, as its lanes read it, never by a type another
// list (a partner's interchange list) would give it.
func TestShelfPartNames(t *testing.T) {
	h, vins := shelfServer(t)

	const codes = "part_code=demo-part-codes&source=shelf"
	get(t, h, "/inventory?"+codes+"&score=1")
	words, listed := shelfWords(t, h, codes, vins[0])
	for _, got := range []map[string]bool{words, listed} {
		if !got["Alternator"] || !got["DEMO-ROT"] || got["Brake Rotor, Front"] || got["Brake Rotor, Rear"] {
			t.Errorf("through demo-part-codes, %s's parts are %v; want Alternator by its one type, and DEMO-ROT by its code, of two types", vins[0], slices.Sorted(maps.Keys(got)))
		}
	}
	input, err := h.landingSource(url.Values{"source": {"shelf"}, "part_code": {"demo-part-codes"}}, mustInputs(t, h))
	if err != nil {
		t.Fatal(err)
	}
	sc, err := h.searchScopeOf(httptest.NewRequest(http.MethodGet, "/inventory", nil), input)
	if err != nil {
		t.Fatal(err)
	}
	found := sc.search("DEMO-ROT")
	if len(found.Parts) != 2 || found.Parts[0].Part != "DEMO-ROT" || found.Parts[1].Part != "DEMO-ROT" {
		t.Errorf("a search of DEMO-ROT finds %d parts: %+v; want both rotors, by their code", len(found.Parts), found.Parts)
	}

	const none = "part_code=&source=shelf"
	body := get(t, h, "/inventory?"+none+"&score=1")
	words, listed = shelfWords(t, h, none, vins[0])
	for _, got := range []map[string]bool{words, listed} {
		for w := range got {
			if !strings.HasPrefix(w, "DEMO-") {
				t.Errorf("with no part vocabulary, a part of %s is %q; want its code", vins[0], w)
			}
		}
		if len(got) == 0 {
			t.Errorf("with no part vocabulary, %s lists no part", vins[0])
		}
	}
	_, examples := fixesOf(t, h, body)
	for _, eg := range examples {
		for _, e := range eg {
			if !strings.HasPrefix(e.name, "DEMO-") {
				t.Errorf("with no part vocabulary, a fix names %q; want its code first", e.name)
			}
		}
	}
}

// sourceQuery is the query h's pages name stock source name by when a
// link names it alone: the source and the whole vocabulary choice its
// rows say, which its kept score is under.
func sourceQuery(t *testing.T, h *Handler, name string) url.Values {
	t.Helper()
	input, err := h.landingSource(url.Values{"source": {name}}, mustInputs(t, h))
	if err != nil {
		t.Fatal(err)
	}
	return input.query
}

// mustInputs are h's inventories.
func mustInputs(t *testing.T, h *Handler) inventoryInputs {
	t.Helper()
	in, err := h.inventoryInputsOf()
	if err != nil {
		t.Fatal(err)
	}
	return in
}

// TestShelfVerdictNames (#513): what a partner calls a part or a vehicle
// reads as its lane labels it, never by a field's internal name.
// demo-typed, whose parts are the spine itself, calls a ready part by its
// part type ("Ready: spine Wheel" before) and the vehicle by its make
// and model on vPIC; a vocabulary's entry reads by its fields' labels;
// and the choice of vocabularies names each by its fields' labels.
func TestShelfVerdictNames(t *testing.T) {
	h, vins := shelfServer(t)
	body := get(t, h, "/inventory?source=shelf&score=1")
	for _, want := range []string{"demo-aces-parts (Part terminology id)", "demo-aces-vehicles (Base vehicle id)", "demo-ymm-vehicles (Make, Model)"} {
		if !strings.Contains(body, want+"</option>") {
			t.Errorf("the choice of vocabularies offers no %q", want)
		}
	}
	if m := regexp.MustCompile(`<option value="[^"]*"[^>]*>[^<]*\([^)]*_[^)]*\)</option>`).FindString(body); m != "" {
		t.Errorf("the choice of vocabularies names a field by its key: %s", m)
	}

	pg := get(t, h, "/inventory?source=shelf&vehicle="+vins[0])
	typed := regexp.MustCompile(`<span class="plabel">demo-typed:</span>\n<button type="button" class="verdict" popovertarget="[^"]*"><span class="st"><span class="vh">Ready:</span></span> <span class="kv"><span class="kk">([^<]*)</span> ([^<]*)</span> <span class="vh">its request</span>`).FindAllStringSubmatch(pg, -1)
	if len(typed) == 0 {
		t.Fatalf("no part of %s is ready for demo-typed", vins[0])
	}
	for _, c := range typed {
		if c[1] != "Part type" || !slices.Contains([]string{"Alternator", "Radiator", "Door Mirror"}, c[2]) {
			t.Errorf("demo-typed's ready cell reads %q %q; want Part type, then the part's type", c[1], c[2])
		}
	}
	if m := regexp.MustCompile(`<span class="k">calls it</span> <span class="kv"><span class="kk">Vehicle on vPIC</span> ([^<]*)</span>`).FindStringSubmatch(pg); m == nil || !strings.Contains(strings.ToLower(m[1]), "altima") {
		t.Errorf("demo-typed calls %s %q; want its make and model on vPIC", vins[0], m)
	}
	keys := regexp.MustCompile(`<span class="kk">([^<]*)</span>`).FindAllStringSubmatch(pg, -1)
	for _, k := range keys {
		if k[1] == "" || k[1] == "spine" || strings.Contains(k[1], "_") || strings.ToUpper(k[1][:1]) != k[1][:1] {
			t.Errorf("%s labels a partner's name %q; want its lane's label", vins[0], k[1])
		}
	}
	for _, want := range []string{"Part terminology id", "Category", "Make"} {
		if !slices.ContainsFunc(keys, func(k []string) bool { return k[1] == want }) {
			t.Errorf("%s labels no partner's name %q", vins[0], want)
		}
	}
}

// TestShelfSearchNames (#513): the search names a stock source's parts
// and vehicles as the page's lists do (partName): a part by
// its type through the source's own part vocabulary, else its code; its
// vehicle by the one it was scored as, its VIN's decode, else its catalog
// vehicle and year, else its VIN. The shelf files every part under a
// 2016 Ford F150, which none of its VINs decodes to: a name says which
// it was read from, and the decode is the vehicle's card's heading too.
func TestShelfSearchNames(t *testing.T) {
	h, vins := shelfServer(t)
	stock := shelfStock(vins[0], vins)
	names, err := h.decodeNames([]yardGroup{{Key: vins[0], VIN: vins[0]}})
	if err != nil {
		t.Fatal(err)
	}
	decoded := names[vins[0]].Label
	if decoded == "" || strings.Contains(decoded, "Ford") {
		t.Fatalf("%s decodes to %q", vins[0], decoded)
	}
	parts := regexp.MustCompile(`<li><a href="[^"]*">([^<]*)<span class="vh">: read it lane by lane</span></a>`)
	vehicles := regexp.MustCompile(`<h2 id="sr-veh">Vehicles <span class="count">\d+</span></h2>\n<ul class="sr-list"><li><a href="[^"]*">([^<]*)</a>`)
	for _, tc := range []struct {
		query string
		words []string
	}{
		{"source=shelf", []string{"Alternator", "Radiator", "Door Mirror", "DEMO-SEAT", "DEMO-ROT"}},
		{"part_code=&source=shelf", []string{"DEMO-ALT", "DEMO-RAD", "DEMO-MIR", "DEMO-SEAT", "DEMO-ROT"}},
	} {
		body := get(t, h, "/inventory?"+tc.query+"&score=1")
		found := get(t, h, "/inventory?"+tc.query+"&find="+stock)
		names := parts.FindAllStringSubmatch(found, -1)
		if len(names) == 0 {
			t.Fatalf("%s: a search of %s finds no part:\n%.2000s", tc.query, stock, found)
		}
		for _, n := range names {
			word, vehicle, _ := strings.Cut(html.UnescapeString(n[1]), " · ")
			if !slices.Contains(tc.words, word) || vehicle != decoded {
				t.Errorf("%s: a search of %s finds %q; want its type or code, then %s", tc.query, stock, n[1], decoded)
			}
		}
		if m := vehicles.FindStringSubmatch(found); m == nil || m[1] != decoded {
			t.Errorf("%s: a search of %s finds the vehicle %q; want %s", tc.query, stock, m, decoded)
		}
		// The page's own lists say the same.
		_, examples := fixesOf(t, h, body)
		listed := false
		for _, eg := range examples {
			for _, e := range eg {
				if f := strings.Split(e.name, " · "); e.stock == stock {
					listed = true
					if len(f) != 2 || f[1] != decoded || !slices.Contains(tc.words, f[0]) {
						t.Errorf("%s: a fix names %q; want its type or code, then %s", tc.query, e.name, decoded)
					}
				}
			}
		}
		if !listed {
			t.Errorf("%s: no fix names a part of %s", tc.query, stock)
		}
	}

	// A row its decode names is named by it; one with no decode, by its
	// catalog vehicle and year; one with neither, by its VIN alone.
	b, err := h.newIndexer(map[string]string{"part_code": "demo-part-codes"})
	if err != nil {
		t.Fatal(err)
	}
	b.ix.table = newFieldTable()
	year := 2016
	catalog := map[string]string{"make": "Ford", "model": "F150"}
	for _, r := range []contract.AcceptanceRowResult{
		{Fields: map[string]string{"vin": vins[0], "part_code": "DEMO-ALT"}, Vehicle: catalog, Year: &year, Decoded: &contract.AcceptanceDecoded{Make: "NISSAN", Model: "Altima", Year: 2013}},
		{Fields: map[string]string{"vin": vins[1], "part_code": "DEMO-ALT"}, Vehicle: catalog, Year: &year},
		{Fields: map[string]string{"vin": vins[2], "part_code": "DEMO-ALT"}},
	} {
		b.add(r, "", true)
	}
	for i, want := range []string{"2013 NISSAN Altima", "2016 Ford F150", ""} {
		if got := b.ix.docs[i].label; got != want || b.ix.docs[i].part != "Alternator" {
			t.Errorf("row %d is %q on %q; want Alternator on %q", i, b.ix.docs[i].part, got, want)
		}
	}
}
