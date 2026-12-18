package ui

import (
	"bytes"
	"context"
	"encoding/csv"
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
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// demoYardColumns are the Demo Yard's columns and the row field each
// holds, as docs/vocabularies.md's table has them, its Make and Model
// each a field of demo-yard-vehicles' entries; its other columns hold
// none.
var demoYardColumns = map[string]string{"Stock #": "stock_number", "VIN": "vin", "Year": "year", "Make": "vehicle.make", "Model": "vehicle.model",
	"Part Code": "part_code", "Interchange": "interchange", "OE #": "oe_number", "Grade": "grade", "Price": "price", "Location": "location", "Side": "side"}

// seedFiles are the demo set, its catalog and stock among it when catalog
// is set, and the seed: `nitrovin serve --vocab pkg/ui/demo --vocab
// pkg/ui/demo/seed`.
func seedFiles(t *testing.T, catalog bool) []*vocab.File {
	t.Helper()
	files, err := vocab.Open(demoDir, seedDir)
	if err != nil {
		t.Fatal(err)
	}
	if !catalog {
		files = slices.DeleteFunc(files, func(f *vocab.File) bool { return f.Kind == vocab.KindCatalog || f.Kind == vocab.KindStock })
	}
	return files
}

// seedServer is the server's pages over seedFiles, and its translator.
func seedServer(t *testing.T, d *nitrovin.Decoder, catalog bool) (*Handler, *nitrovin.Translator) {
	t.Helper()
	tr, err := nitrovin.NewTranslator(d, seedFiles(t, catalog)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	return New(served{tr}, log.New(io.Discard, "", 0)).WithWorker(Worker{Module: []byte("\x00asm"), Exec: []byte("// go")}), tr
}

// seedBrowser is a browser whose server holds the demo set's files but
// its catalog and stock, and the seed: the Library over it, on disk, and
// its pages, as the worker runs them.
func seedBrowser(t *testing.T, d *nitrovin.Decoder, disk Disk) (*decoderServer, *Library, *Handler) {
	t.Helper()
	s := newDecoderServer(t, d)
	for _, f := range seedFiles(t, false) {
		b, err := os.ReadFile(f.Path)
		if err != nil {
			t.Fatal(err)
		}
		s.serve(t, f.Name, b)
	}
	l := openWith(t, s, disk)
	return s, l, NewInBrowser(l, browserConfig(t, s.info), log.New(io.Discard, "", 0))
}

// demoYardBytes is the seed's Demo Yard.
func demoYardBytes(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(seedDir, "demo-yard.csv"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// answerOf is the acceptance a page shows, read back from its JSON.
func answerOf(t *testing.T, name, body string) contract.Acceptance {
	t.Helper()
	pres := regexp.MustCompile(`(?s)<pre class="wrap">(.*?)</pre>`).FindAllStringSubmatch(body, -1)
	if len(pres) < 2 {
		t.Fatalf("%s: no answer's JSON on the page\n%s", name, body)
	}
	var a contract.Acceptance
	if err := json.Unmarshal([]byte(html.UnescapeString(pres[len(pres)-1][1])), &a); err != nil {
		t.Fatalf("%s: the answer's JSON: %v", name, err)
	}
	return a
}

// sameProfiles fails unless got's scoreboards are want's, byte for byte.
func sameProfiles(t *testing.T, name string, got, want contract.Acceptance) {
	t.Helper()
	g, _ := json.Marshal(got.Profiles)
	w, _ := json.Marshal(want.Profiles)
	if !bytes.Equal(g, w) {
		t.Errorf("%s: the page's scoreboards\n%.600s\nwant\n%.600s", name, g, w)
	}
}

// demoYardRequest is the Demo Yard as one acceptance request, its columns
// mapped by the documented table, not by the page's guess.
func demoYardRequest(t *testing.T, csvText []byte) contract.AcceptanceRequest {
	t.Helper()
	lines, err := csv.NewReader(bytes.NewReader(csvText)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	header := lines[0]
	req := contract.AcceptanceRequest{Vocabularies: map[string]string{"part_code": "demo-yard-codes", "interchange": "demo-interchange-parts", "vehicle": "demo-yard-vehicles"}, Limit: contract.Value(int32(0))}
	for _, line := range lines[1:] {
		row := contract.AcceptanceRow{Fields: map[string]string{}}
		vehicle := map[string]string{}
		for i, c := range line {
			f := demoYardColumns[header[i]]
			switch k, ok := strings.CutPrefix(f, "vehicle."); {
			case c == "":
			case ok:
				vehicle[k] = c
			case f != "":
				row.Fields[f] = c
			}
		}
		if len(vehicle) > 0 {
			row.Fields["vehicle"] = contract.AcceptanceVehicleText([]string{"make", "model"}, vehicle)
		}
		req.Rows = append(req.Rows, row)
	}
	return req
}

// TestInventoryInputs: the server offers the inventory's inputs in the
// Vocabularies dialog and on /ui/inventory, each a GET that works without
// JavaScript: the Demo Yard where the server loaded the seed, each stock
// source of its own, and a note that a visitor's own file loads with
// JavaScript. A server without the seed offers no Demo Yard, and its link
// says why; a link to a visitor's file says the file stays in the browser.
func TestInventoryInputs(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, true)
	for _, target := range []string{"/?from.vin=", inventoryPath} {
		status, _, body := response(t, h, "GET", target, nil)
		if status != http.StatusOK {
			t.Fatalf("GET %s: %d", target, status)
		}
		for _, want := range []string{
			`<button type="submit" id="score-demo-yard"`,
			`<input type="hidden" name="source" value="demo-shelf">`,
			`<input type="hidden" name="source" value="demo-yard-stock">`,
			`id="inventory-needs-js"`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("GET %s: lacks %s", target, want)
			}
		}
		if strings.Contains(body, `id="inventory-file"`) {
			t.Errorf("GET %s: the server draws a file loader, which needs the worker", target)
		}
	}

	status, _, body := response(t, h, "GET", inventoryPath+"?source=demo-yard-stock", nil)
	if status != http.StatusOK || !strings.Contains(body, "Scored: stock source demo-yard-stock") {
		t.Errorf("a stock source: %d\n%s", status, body)
	}
	if !strings.Contains(body, `<select id="vocab-part-code" name="part_code">`) {
		t.Errorf("a stock source's page offers no part vocabulary to read its part codes by\n%s", body)
	}
	status, _, body = response(t, h, "GET", inventoryPath+"?file=yard.csv", nil)
	if status != http.StatusNotFound || !strings.Contains(body, "kept in your browser") {
		t.Errorf("a visitor's file on the server: %d\n%s", status, body)
	}

	bare := demoPages(t, false).WithWorker(Worker{Module: []byte("\x00asm"), Exec: []byte("// go")})
	_, _, body = response(t, bare, "GET", "/", nil)
	if strings.Contains(body, "score-demo-yard") {
		t.Error("a server without the seed offers the Demo Yard")
	}
	status, _, body = response(t, bare, "GET", inventoryPath+"?demo=demo-yard", nil)
	if status != http.StatusNotFound || !strings.Contains(body, "loaded the seed") {
		t.Errorf("the Demo Yard without the seed: %d\n%s", status, body)
	}
}

// TestInventoryDemoYard: the Demo Yard scores on the server without
// JavaScript, its columns placed as docs/vocabularies.md maps them and
// its part codes and interchange numbers read through the seed's
// vocabularies: the page shows what /v1/acceptance answers for the same
// rows, every value said invented.
func TestInventoryDemoYard(t *testing.T) {
	d := embedded(t)
	h, tr := seedServer(t, d, false)
	status, hdr, body := response(t, h, "GET", inventoryPath+"?demo=demo-yard", nil)
	if status != http.StatusOK {
		t.Fatalf("the Demo Yard: %d\n%s", status, body)
	}
	checkHTMLOf(t, "the Demo Yard", hdr, Release(tr.Info()))
	for _, want := range []string{"<title>The Demo Yard · nitrovin</title>", "Every value in it is invented.", `<p class="inventory-read" id="inventory-read">2,000 rows read`} {
		if !strings.Contains(body, want) {
			t.Errorf("the Demo Yard's page lacks %s", want)
		}
	}
	want, err := tr.Acceptance(context.Background(), demoYardRequest(t, demoYardBytes(t)))
	if err != nil {
		t.Fatal(err)
	}
	got := answerOf(t, "the Demo Yard", body)
	sameProfiles(t, "the Demo Yard", got, want)
	if len(got.Profiles) != 3 {
		t.Fatalf("scored against %d profiles; want the seed's 3", len(got.Profiles))
	}
	for _, p := range got.Profiles {
		if !strings.Contains(body, `<td>`+money(p.Dollars.Dropped)+`</td>`) {
			t.Errorf("%s: the page does not say its dropped dollars, %s", p.Name, money(p.Dollars.Dropped))
		}
	}
}

// columnsOf are the fields the column map's selects hold, by column, and
// the part and vehicle vocabularies chosen.
func columnsOf(t *testing.T, body string) (fields []string, partCode, interchange, vehicle string) {
	t.Helper()
	sel := regexp.MustCompile(`(?s)<select id="(column-\d+|vocab-part-code|vocab-interchange|vocab-vehicle)"[^>]*>(.*?)</select>`)
	opt := regexp.MustCompile(`<option value="([^"]*)" selected>`)
	for _, m := range sel.FindAllStringSubmatch(body, -1) {
		v := ""
		if o := opt.FindStringSubmatch(m[2]); o != nil {
			v = o[1]
		}
		switch m[1] {
		case "vocab-part-code":
			partCode = v
		case "vocab-interchange":
			interchange = v
		case "vocab-vehicle":
			vehicle = v
		default:
			fields = append(fields, v)
		}
	}
	return fields, partCode, interchange, vehicle
}

// post posts form to target on h, as a browser's form does.
func post(t *testing.T, h http.Handler, target string, form url.Values) (int, http.Header, string) {
	t.Helper()
	r := httptest.NewRequest("POST", target, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Result().Header, w.Body.String()
}

// TestLibraryInventory: a visitor's file, the Demo Yard's export under
// another name, loads into the browser, its columns placed from their
// headers and its part vocabularies from its values, and the browser
// scores it as the server scores the Demo Yard: the same scoreboards,
// from the server's /v1/decode alone, which got VINs and nothing else of
// a row. A changed column map changes the score and is kept for the
// header, so a later export with the same header reuses it; a map that
// names a field twice is refused in words. Removing the files drops the
// map with the last of them.
func TestLibraryInventory(t *testing.T) {
	d := embedded(t)
	server, tr := seedServer(t, d, false)
	disk := newDisk()
	s, l, h := seedBrowser(t, d, disk)
	yard := demoYardBytes(t)
	if _, err := l.LoadInventory("my-yard.csv", yard); err != nil {
		t.Fatal(err)
	}
	s.posts = nil
	target := inventoryFileHref("my-yard.csv")
	status, _, body := response(t, h, "GET", target, nil)
	if status != http.StatusOK {
		t.Fatalf("GET %s: %d\n%s", target, status, body)
	}
	header, err := csv.NewReader(bytes.NewReader(yard)).Read()
	if err != nil {
		t.Fatal(err)
	}
	fields, partCode, interchange, vehicle := columnsOf(t, body)
	for i, hdr := range header {
		if i >= len(fields) || fields[i] != demoYardColumns[hdr] {
			t.Errorf("column %s placed as %q; want %q", hdr, fields[min(i, len(fields)-1)], demoYardColumns[hdr])
		}
	}
	if partCode != "demo-yard-codes" || interchange != "demo-interchange-parts" || vehicle != "demo-yard-vehicles" {
		t.Errorf("part codes of %q, interchange numbers of %q, vehicles of %q; want demo-yard-codes, demo-interchange-parts and demo-yard-vehicles", partCode, interchange, vehicle)
	}
	for _, want := range []string{"What each column holds, guessed", "from its header", "not placed: ignored"} {
		if !strings.Contains(body, want) {
			t.Errorf("the column map lacks %q", want)
		}
	}
	_, _, demo := response(t, server, "GET", inventoryPath+"?demo=demo-yard", nil)
	byServer := answerOf(t, "the server's Demo Yard", demo)
	inBrowser := answerOf(t, "the browser's file", body)
	sameProfiles(t, "the browser's file", inBrowser, byServer)

	// What reached the server: VINs to decode, nothing else of a row.
	if len(s.posts) == 0 {
		t.Fatal("the browser decoded no VIN")
	}
	for _, p := range s.posts {
		var items []map[string]any
		if err := json.Unmarshal(p, &items); err != nil {
			t.Fatalf("posted %.200s: %v", p, err)
		}
		for _, it := range items {
			for k := range it {
				if k != "vin" && k != "full" && k != "now" {
					t.Errorf("posted %v: a row's %s left the browser", it, k)
				}
			}
		}
	}

	// Price ignored: the rows carry none, and the map is kept.
	form := url.Values{"file": {"my-yard.csv"}, "part_code": {partCode}, "interchange": {interchange}, "vehicle": {vehicle}}
	for _, hdr := range header {
		f := demoYardColumns[hdr]
		if hdr == "Price" {
			f = ""
		}
		form.Add("column", f)
	}
	status, hdr, _ := post(t, h, inventoryMapPath, form)
	if status != http.StatusSeeOther || hdr.Get("Location") != target {
		t.Fatalf("POST the map: %d to %q; want 303 to %s", status, hdr.Get("Location"), target)
	}
	_, _, body = response(t, h, "GET", target, nil)
	if !strings.Contains(body, "kept for this header") {
		t.Error("the map sent is not said kept")
	}
	unpriced := answerOf(t, "price ignored", body)
	for i, p := range unpriced.Profiles {
		if p.Dollars.Total != 0 || p.Dollars.Total == inBrowser.Profiles[i].Dollars.Total {
			t.Errorf("%s, price ignored: $%s in all; want none", p.Name, money(p.Dollars.Total))
		}
	}
	reqNoPrice := demoYardRequest(t, yard)
	for _, r := range reqNoPrice.Rows {
		delete(r.Fields, "price")
	}
	if want, err := tr.Acceptance(context.Background(), reqNoPrice); err != nil {
		t.Fatal(err)
	} else {
		sameProfiles(t, "price ignored", unpriced, want)
	}

	// A later export with the same header reuses the map.
	lines := strings.SplitAfter(string(yard), "\n")
	if _, err := l.LoadInventory("next-week.csv", []byte(strings.Join(lines[:101], ""))); err != nil {
		t.Fatal(err)
	}
	_, _, body = response(t, h, "GET", inventoryFileHref("next-week.csv"), nil)
	again, _, _, _ := columnsOf(t, body)
	if price := slices.Index(header, "Price"); !strings.Contains(body, "kept for this header") || again[price] != "" {
		t.Errorf("the same header's map: price %q; want it kept, ignored", again[price])
	}
	if !strings.Contains(body, "100 rows read") {
		t.Error("the later export does not say its 100 rows")
	}

	// A field chosen for two columns is refused, and nothing is kept.
	twice := url.Values{"file": {"next-week.csv"}}
	for _, hdr := range header {
		f := demoYardColumns[hdr]
		if hdr == "Interchange" {
			f = "price"
		}
		twice.Add("column", f)
	}
	status, _, body = post(t, h, inventoryMapPath, twice)
	if status != http.StatusUnprocessableEntity || !strings.Contains(body, "Price is chosen for two columns, Interchange and Price") {
		t.Errorf("a field chosen twice: %d\n%s", status, body)
	}

	// A vehicle chosen whole and by its fields, or a field the vehicle
	// vocabulary chosen lacks, is refused too.
	for _, c := range []struct {
		vehicle, column, field, want string
	}{
		{"demo-yard-vehicles", "Year", "vehicle", "Vehicle is chosen for Year, and Vehicle make for Make: choose the vehicle whole, or its fields."},
		{"demo-aces-vehicles", "Year", "year", "Make is mapped to Vehicle make, which is no field of the vehicle vocabulary chosen."},
	} {
		bad := url.Values{"file": {"next-week.csv"}, "vehicle": {c.vehicle}}
		for _, hdr := range header {
			f := demoYardColumns[hdr]
			if hdr == c.column {
				f = c.field
			}
			bad.Add("column", f)
		}
		if status, _, body := post(t, h, inventoryMapPath, bad); status != http.StatusUnprocessableEntity || !strings.Contains(body, c.want) {
			t.Errorf("vehicles of %s, %s as %s: %d; want 422 and %q", c.vehicle, c.column, c.field, status, c.want)
		}
	}

	// Removing: the map goes with the last file of its header.
	if status, _, _ := post(t, h, inventoryRemovePath, url.Values{"file": {"my-yard.csv"}}); status != http.StatusSeeOther {
		t.Errorf("remove: %d", status)
	}
	if len(disk.columnMaps) != 1 {
		t.Errorf("after removing one of two files: %d column maps; want the shared one", len(disk.columnMaps))
	}
	if err := l.RemoveInventory("next-week.csv"); err != nil {
		t.Fatal(err)
	}
	if len(disk.columnMaps) != 0 || len(disk.inventories) != 0 {
		t.Errorf("after removing both: %d maps, %d files; want none", len(disk.columnMaps), len(disk.inventories))
	}
	if status, _, _ := response(t, h, "GET", target, nil); status != http.StatusNotFound {
		t.Errorf("a removed file's page: %d; want 404", status)
	}

	// Replacing a file with one of another header drops the old header's
	// map with it, so a later Remove leaves none behind.
	if _, err := l.LoadInventory("my-yard.csv", yard); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := post(t, h, inventoryMapPath, form); status != http.StatusSeeOther {
		t.Fatalf("POST the map again: %d", status)
	}
	if _, err := l.LoadInventory("my-yard.csv", []byte("VIN\n1D7RV1GT5AS123456\n")); err != nil {
		t.Fatal(err)
	}
	if len(disk.columnMaps) != 0 {
		t.Errorf("after replacing the file with another header: %d column maps; want none", len(disk.columnMaps))
	}
}

// utf16LE is s as a spreadsheet's "Unicode text" saves it: UTF-16,
// little-endian, after a byte-order mark.
func utf16LE(s string) string {
	b := []byte{0xff, 0xfe}
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return string(b)
}

// TestLibraryInventoryFiles: the shapes yard systems export read, and what
// reading skipped or kept with a problem is said; a header keeps its key,
// and so its column map, whichever text encoding it was saved in; prices
// formatted as money score; a file this page cannot read is refused,
// saying why.
func TestLibraryInventoryFiles(t *testing.T) {
	d := embedded(t)
	_, l, h := seedBrowser(t, d, newDisk())
	const ram = "1D7RV1GT5AS123456"
	cases := []struct {
		name, data string
		read       string
		fields     []string
		shows      string
	}{
		{"semicolons.csv", "\ufeffStock No;VIN;Price\r\nA1;" + ram + ";129.50\r\n\r\nA2;\"" + ram + "\";\"12,50\"\r\n", "2 rows read · 1 blank line skipped · 1 row kept whose price cannot be read", []string{"stock_number", "vin", "price"}, ""},
		{"tabs.tsv", "Tag\tSerial\tAsking\n7\t" + ram + "\t$1,200.00\n8\t" + ram + "\n", "2 rows read · 1 row kept whose number of cells is not the header's", []string{"stock_number", "vin", "price"}, ""},
		{"values.csv", "a,b,c\nx," + ram + ",10.00\ny," + ram + ",20.00\n,,\n", "2 rows read · 1 blank line skipped", []string{"", "vin", "price"}, ""},
		{"cp1252.csv", "Stock,Ort,Note\nA1,M\xfcnchen,\x80 5 \x96 \x93used\x94\n", "1 row read", []string{"stock_number", "", ""}, "€ 5 – “used”"},
		{"mac.csv", "Stock,VIN\rA1," + ram + "\rA2," + ram + "\r", "2 rows read", []string{"stock_number", "vin"}, ""},
		{"unicode.txt", utf16LE("Stock\tVIN\tOrt\r\nA1\t" + ram + "\tMünchen\r\n"), "1 row read", []string{"stock_number", "vin", ""}, "München"},
		{"vins.csv", "VIN\n" + ram + "\n" + ram + "\n", "2 rows read", []string{"vin"}, ""},
		{"quoted.csv", "Stock,VIN,Note\nA1," + ram + ",\"a 12\" rim\"\nA2," + ram + ",\"two\nlines\"\n", "2 rows read", []string{"stock_number", "vin", ""}, "a 12&#34; rim"},
	}
	for _, c := range cases {
		if _, err := l.LoadInventory(c.name, []byte(c.data)); err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		status, _, body := response(t, h, "GET", inventoryFileHref(c.name), nil)
		if said := regexp.MustCompile(`id="inventory-read">([^<]*)</p>`).FindStringSubmatch(body); status != http.StatusOK || said == nil || html.UnescapeString(said[1]) != c.read {
			t.Errorf("%s: %d, said %q; want %q", c.name, status, said, c.read)
		}
		if fields, _, _, _ := columnsOf(t, body); !slices.Equal(fields, c.fields) {
			t.Errorf("%s: placed %q; want %q", c.name, fields, c.fields)
		}
		if c.shows != "" && !strings.Contains(body, c.shows) {
			t.Errorf("%s: its text does not read %q", c.name, c.shows)
		}
	}

	// A header reads the same, and finds its column map by the same key,
	// in UTF-8, Windows-1252 and UTF-16.
	want := headerKey([]string{"Stock", "Preis €"})
	for name, data := range map[string]string{
		"utf8.csv":   "Stock,Preis €\nA1,1.00\n",
		"cp1252.csv": "Stock,Preis \x80\nA1,1.00\n",
		"utf16.csv":  utf16LE("Stock,Preis €\nA1,1.00\n"),
	} {
		if rec, err := l.LoadInventory("key-"+name, []byte(data)); err != nil || rec.Key != want {
			t.Errorf("%s: key %q, %v; want %q", name, rec.Key, err, want)
		}
	}

	// Money as a spreadsheet formats it scores: $129.50 and 1,234.50 are
	// $1,364.00 in all.
	if _, err := l.LoadInventory("dollars.csv", []byte("Stock,VIN,Price\nA1,"+ram+",$129.50\nA2,"+ram+",\"1,234.50\"\n")); err != nil {
		t.Fatal(err)
	}
	_, _, body := response(t, h, "GET", inventoryFileHref("dollars.csv"), nil)
	if !strings.Contains(body, `id="inventory-read">2 rows read</p>`) {
		t.Error("dollars.csv: a price formatted as money is not read")
	}
	for _, p := range answerOf(t, "dollars.csv", body).Profiles {
		if p.Dollars == nil || p.Dollars.Total != 136400 {
			t.Errorf("dollars.csv, %s: %v in all; want $1,364.00", p.Name, p.Dollars)
		}
	}

	var many strings.Builder
	many.WriteString("stock,price\n")
	for i := range maxInventoryRows + 1 {
		fmt.Fprintf(&many, "%d,1.00\n", i)
	}
	for _, c := range []struct {
		name, data, want string
	}{
		{"empty.csv", " \n", "empty.csv is empty"},
		{"header.csv", "Stock,VIN,Price\n\n", "header.csv has only a header, no rows"},
		{"book.xlsx", "PK\x03\x04\x00\x00binary", "book.xlsx is not a CSV: it holds binary data"},
		{"half.txt", utf16LE("Stock,VIN\n")[:9], "half.txt is UTF-16 text that ends half way through a character. Save it as CSV UTF-8."},
		{"open.csv", "Stock,VIN,Note\nA1," + ram + ",fine\nA2," + ram + ",\"never closed\nA3," + ram + ",lost\n", "open.csv has a quote on line 3 that never closes"},
		{"huge.csv", "a,b\n" + strings.Repeat("x", maxInventoryBytes), "huge.csv is 10.0 MB; an inventory file here may be 10.0 MB at most"},
		{"long.csv", many.String(), "long.csv has more than 50,000 rows"},
	} {
		_, err := l.LoadInventory(c.name, []byte(c.data))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v; want it refused: %s", c.name, err, c.want)
		}
	}
	recs, err := l.Inventories()
	if want := len(cases) + 4; err != nil || len(recs) != want {
		t.Errorf("kept %d files (%v); want the %d read", len(recs), err, want)
	}
}
