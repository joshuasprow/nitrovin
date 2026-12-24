package ui

import (
	"html"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// TestStockPartOpens (#488): a stock part a search finds
// opens in the lanes with the fields acceptance read it by: a
// VIN, grade and price held only as members of the row's fields, and,
// for a part with no VIN, the catalog vehicle and year it was judged by.
// A scored source says what its data is as of.
func TestStockPartOpens(t *testing.T) {
	d := embedded(t)
	dir := t.TempDir()
	stock := `{"format":1,"kind":"stock","name":"demo-vin-shelf","version":"1","source":"shelf","as_of":"2026-11-12T08:30:00Z","catalog":"demo-catalog","release":"DEMO-1","fields":["stock_number","vin","grade","price"]}
{"id":"V-1","location":"demo-north","type":"alternator","number":"DEMO-1001","fields":{"stock_number":"SHELF-0001","vin":"1HGCM82633A004352","grade":"A","price":"80"}}
{"id":"V-2","location":"demo-north","part":{"spine":"demo-part-types","id":"headlamp"},"vehicle":{"make":"Studebaker","model":"Champion"},"year":1950,"fields":{"stock_number":"SHELF-0002"}}
`
	if err := os.WriteFile(filepath.Join(dir, "demo-vin-shelf.jsonl"), []byte(stock), 0o644); err != nil {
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
	h := New(served{tr}, log.New(io.Discard, "", 0))
	body := get(t, h, "/inventory?source=demo-vin-shelf&vehicle_vocabulary=demo-vehicles&score=1")
	opened := map[string]url.Values{}
	for _, stock := range []string{"SHELF-0001", "SHELF-0002"} {
		found := get(t, h, "/inventory?source=demo-vin-shelf&vehicle_vocabulary=demo-vehicles&find="+stock)
		for _, m := range regexp.MustCompile(`<a href="(/inventory\?[^"]*f\.stock_number=[^"]*)"`).FindAllStringSubmatch(found, -1) {
			u, err := url.Parse(html.UnescapeString(m[1]))
			if err != nil {
				t.Fatal(err)
			}
			opened[u.Query().Get("f.stock_number")] = u.Query()
		}
	}
	if q := opened["SHELF-0001"]; q.Get("f.vin") != "1HGCM82633A004352" || q.Get("f.grade") != "A" || q.Get("f.price") != "80" {
		t.Errorf("SHELF-0001, its VIN, grade and price in its fields, opens with %v", q)
	}
	if q := opened["SHELF-0002"]; q.Get("f.make") != "Studebaker" || q.Get("f.model") != "Champion" || q.Get("f.year") != "1950" {
		t.Errorf("SHELF-0002, no VIN, opens with %v; want its catalog vehicle and year", q)
	}
	if want := `the source&#8217;s data as of <time datetime="2026-11-12T08:30:00Z">08:30 UTC, 12 November 2026</time>`; !regexp.MustCompile(regexp.QuoteMeta(want)).MatchString(body) {
		t.Error("the scored source does not say what its data is as of")
	}
}
