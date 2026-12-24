package vocab

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// stockFixture is the synthetic catalog with testdata/vocab/stock's shelf
// and yard sources.
func stockFixture(t *testing.T) []*File {
	t.Helper()
	files, err := Open("../../testdata/vocab/fitment", "../../testdata/vocab/stock", "../../testdata/vocab/stock/drift")
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func fileNamed(files []*File, name string) *File {
	for _, f := range files {
		if f.Name == name {
			return f
		}
	}
	return nil
}

// TestStockLoads: the fixture's shelf and yard read every row form, and
// Link resolves a part vocabulary's entry and a spine entry to part types
// and each catalog vehicle; the Set keeps them out of translate and list.
func TestStockLoads(t *testing.T) {
	files := stockFixture(t)
	shelf, yard := fileNamed(files, "shelf-stock"), fileNamed(files, "yard-stock")
	if shelf == nil || yard == nil {
		t.Fatal("the fixture has no shelf-stock or yard-stock")
	}
	if shelf.Holds != StockShelf || shelf.StockCatalog != "parts-catalog" || shelf.Release != "7.01" || shelf.AsOf != "2026-11-01T08:00:00Z" || len(shelf.Stock) != 5 {
		t.Errorf("shelf header %q %q %q %q, %d rows", shelf.Holds, shelf.StockCatalog, shelf.Release, shelf.AsOf, len(shelf.Stock))
	}
	byID := map[string]*StockRow{}
	for _, f := range []*File{shelf, yard} {
		for i := range f.Stock {
			byID[f.Stock[i].ID] = &f.Stock[i]
		}
	}
	if r := byID["S-3"]; r.Key == nil || r.Key.Number != "BR-1999" {
		t.Errorf("S-3's key %v", r.Key)
	}
	if r := byID["S-4"]; !slices.Equal(r.PartTypes, []string{"mirror"}) || r.Vehicle == nil || r.Vehicle.Entry["model"] != "Ram 1500" || *r.Year != 2010 {
		t.Errorf("S-4, a part vocabulary's entry: %v %v %v", r.PartTypes, r.Vehicle, r.Year)
	}
	if r := byID["S-5"]; !slices.Equal(r.PartTypes, []string{"engine"}) {
		t.Errorf("S-5, a spine entry: %v", r.PartTypes)
	}
	if r := byID["Y-1"]; r.Decoded == nil || r.Decoded.Model != 1938 || r.Decoded.Year != 2010 || r.VIN == "" {
		t.Errorf("Y-1, decoded with a VIN: %+v", r)
	}
	if r := byID["Y-3"]; r.Vehicle == nil || r.Vehicle.Entry["make"] != "Chevrolet" {
		t.Errorf("Y-3, a catalog vehicle: %+v", r)
	}
	if got := string(byID["Y-1"].Fields); !strings.Contains(got, `"photos":["y100-1.jpg","y100-2.jpg"]`) {
		t.Errorf("Y-1's fields are not verbatim: %s", got)
	}
	set, err := NewSet(fixtureMonth{}, files)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Stock()) != 4 || slices.ContainsFunc(set.Files(), func(f *File) bool { return f.Kind == KindStock }) {
		t.Errorf("Stock %d; Files hold stock", len(set.Stock()))
	}
	if _, err := set.List(ListQuery{Of: "shelf-stock"}); err == nil || !strings.Contains(err.Error(), "is a stock source") {
		t.Errorf("list of a stock source: %v", err)
	}
}

// TestStockFaults: a malformed row or header is refused with its line and
// pointer, and so is a shelf whose catalog is not loaded, a part or
// vehicle the catalog's files lack, and a name another file has.
func TestStockFaults(t *testing.T) {
	const shelf = `{"format":1,"kind":"stock","name":"s","version":"1","source":"shelf","as_of":"2026-11-01","catalog":"parts-catalog"}`
	const yard = `{"format":1,"kind":"stock","name":"y","version":"1","source":"yard","as_of":"2026-11-01T00:00:00Z"}`
	for _, tc := range []struct{ name, file, want string }{
		{"no source", `{"format":1,"kind":"stock","name":"s","version":"1","as_of":"2026-11-01"}`, `:1: missing field "source"`},
		{"no catalog", `{"format":1,"kind":"stock","name":"s","version":"1","source":"shelf","as_of":"2026-11-01"}`, `:1: missing field "catalog"`},
		{"yard catalog", `{"format":1,"kind":"stock","name":"s","version":"1","source":"yard","as_of":"2026-11-01","catalog":"c"}`, `:1: /catalog: a yard source names no catalog`},
		{"as_of", `{"format":1,"kind":"stock","name":"s","version":"1","source":"yard","as_of":"Nov 1"}`, `:1: /as_of: "Nov 1" is not a time`},
		{"no id", shelf + "\n" + `{"location":"a","type":"mirror","number":"M"}`, `:2: missing field "id"`},
		{"both forms", shelf + "\n" + `{"id":"1","location":"a","type":"mirror","number":"M","part":{"spine":"part-types","id":"mirror"}}`, `:2: a shelf row names its part by its fitment key`},
		{"no number", shelf + "\n" + `{"id":"1","location":"a","type":"mirror"}`, `:2: missing field "number"`},
		{"no vehicle", shelf + "\n" + `{"id":"1","location":"a","part":{"spine":"part-types","id":"mirror"},"year":2010}`, `:2: missing field "vehicle"`},
		{"not flat", shelf + "\n" + `{"id":"1","location":"a","type":"mirror","number":"M","fields":{"photos":[]}}`, `:2: /fields: a shelf row's fields are flat`},
		{"yard field", shelf + "\n" + `{"id":"1","location":"a","vin":"X"}`, `:2: unknown field "vin": a shelf row has`},
		{"duplicate id", shelf + "\n" + `{"id":"1","location":"a","type":"mirror","number":"M"}` + "\n" + `{"id":"1","location":"b","type":"mirror","number":"N"}`, `:3: /id: duplicate id "1": line 2 has it too`},
		{"no route", yard + "\n" + `{"id":"1","location":"a"}`, `:2: names no vehicle`},
		{"decoded", yard + "\n" + `{"id":"1","location":"a","decoded":{"make":476,"model":1938}}`, `:2: /decoded: missing field "year"`},
		{"vehicle without year", yard + "\n" + `{"id":"1","location":"a","vehicle":{"make":"Dodge","model":"Ram 1500"}}`, `:2: missing field "year"`},
		{"part not on spine", shelf + "\n" + `{"id":"1","location":"a","part":{"spine":"part-types","id":"seat"},"vehicle":{"make":"Dodge","model":"Ram 1500"},"year":2010}`, `:2: /part/id: spine "part-types" has no id "seat"`},
		{"vehicle fields", shelf + "\n" + `{"id":"1","location":"a","part":{"spine":"part-types","id":"mirror"},"vehicle":{"model":"Ram 1500"},"year":2010}`, `:2: /vehicle: fields "model" are not vocabulary "catalog-models"'s: "make", "model"`},
		{"catalog not loaded", strings.Replace(shelf, "parts-catalog", "other-catalog", 1), `:1: /catalog: catalog "other-catalog" is not loaded`},
		{"vehicle not in vocabulary", shelf + "\n" + `{"id":"1","location":"a","part":{"spine":"part-types","id":"mirror"},"vehicle":{"make":"Dodge","model":"Ram 9999"},"year":2010}`, `:2: /vehicle: vocabulary "catalog-models" has no entry {"make":"Dodge","model":"Ram 9999"}, so the row could never match`},
		{"yard vehicle not in vocabulary", `{"format":1,"kind":"stock","name":"y","version":"1","source":"yard","as_of":"2026-11-01"}` + "\n" + `{"id":"1","location":"a","vehicle":{"make":"Dodge","model":"Ram 9999"},"year":2010}`, `:2: /vehicle: vocabulary "catalog-models" has no entry`},
		{"name taken", strings.Replace(shelf, `"name":"s"`, `"name":"parts-catalog"`, 1), `:1: /name: "parts-catalog" is also the name of`},
		{"fields not an array", shelf[:len(shelf)-1] + `,"fields":"stock_number"}`, `:1: /fields: must be an array of strings`},
		{"fields null", yard[:len(yard)-1] + `,"fields":null}`, `:1: /fields: must be an array of strings`},
		{"a field not a string", shelf[:len(shelf)-1] + `,"fields":["stock_number",7]}`, `:1: /fields/1: must be a string`},
		{"a field empty", yard[:len(yard)-1] + `,"fields":["stock_number",""]}`, `:1: /fields/1: must not be empty`},
		{"a field twice", shelf[:len(shelf)-1] + `,"fields":["price","tag","price"]}`, `:1: /fields/2: duplicate field "price"`},
		{"a field twice, one escaped", shelf[:len(shelf)-1] + `,"fields":["price","pri\u0063e"]}`, `:1: /fields/1: duplicate field "price"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "stock.jsonl"), []byte(tc.file+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := Open("../../testdata/vocab/fitment", dir)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v\nwant a fault with %q", err, tc.want)
			}
		})
	}
}

// TestStockConnector: a header with a connector and no lines loads as a
// source with no rows, its limits the header's or the defaults, and links
// beside its catalog; testdata/vocab/stock/live holds one per source.
func TestStockConnector(t *testing.T) {
	files, err := Open("../../testdata/vocab/fitment", "../../testdata/vocab/stock/live")
	if err != nil {
		t.Fatal(err)
	}
	shelf, yard := fileNamed(files, "shelf-stock"), fileNamed(files, "yard-stock")
	if shelf == nil || yard == nil {
		t.Fatal("testdata/vocab/stock/live has no shelf-stock or yard-stock")
	}
	want := StockConnector{Relation: "stock.shelf_stock", ReleaseRelation: "stock.shelf_stock_release", DSNEnv: "NITROVIN_STOCK_DSN",
		StatementTimeout: DefaultStatementTimeout, ConnectTimeout: DefaultConnectTimeout, MaxConnections: DefaultMaxConnections}
	if c := shelf.Connector; c == nil || *c != want || len(shelf.Stock) != 0 || shelf.AsOf != "" || shelf.Release != "" || shelf.StockCatalog != "parts-catalog" {
		t.Errorf("shelf-stock connector %+v, %d rows, as_of %q, release %q", c, len(shelf.Stock), shelf.AsOf, shelf.Release)
	}
	want = StockConnector{Relation: "stock.yard_stock", DSNEnv: "NITROVIN_STOCK_DSN", StatementTimeout: 1500 * time.Millisecond, ConnectTimeout: 500 * time.Millisecond, MaxConnections: 2}
	if c := yard.Connector; c == nil || *c != want {
		t.Errorf("yard-stock connector %+v, want %+v", c, want)
	}
	if _, err := NewSet(fixtureMonth{}, files); err != nil {
		t.Fatal(err)
	}
	if d := Drift(fixtureMonth{}, files); slices.ContainsFunc(d, func(f Finding) bool { return f.Drift == DriftOrphan || f.Drift == DriftPersonal }) {
		t.Errorf("a connector's file has drift: %v", d)
	}

	const pg = `"connector":{"postgres":{"relation":"stock.shelf","dsn_env":"DSN"}}`
	const shelfHead = `{"format":1,"kind":"stock","name":"s","version":"1","source":"shelf","catalog":"parts-catalog",`
	const yardHead = `{"format":1,"kind":"stock","name":"y","version":"1","source":"yard",`
	for _, tc := range []struct{ name, file, want string }{
		{"a line", shelfHead + pg + "}\n" + `{"id":"1","location":"a","type":"mirror","number":"M"}`, `:2: a connector's file has a header and no lines: its rows are read from stock.shelf`},
		{"as_of", shelfHead + `"as_of":"2026-11-01",` + pg + "}", `:1: /as_of: a connector's rows carry their own time`},
		{"release", shelfHead + `"release":"7.02",` + pg + "}", `:1: /release: a connector reads its release from connector.postgres.release_relation`},
		{"no as_of without one", shelfHead[:len(shelfHead)-1] + "}", `:1: missing field "as_of"`},
		{"other connector", shelfHead + `"connector":{"mysql":{}}}`, `:1: /connector: unknown connector "mysql": postgres`},
		{"not an object", shelfHead + `"connector":"postgres"}`, `:1: /connector: must be an object`},
		{"no relation", shelfHead + `"connector":{"postgres":{"dsn_env":"DSN"}}}`, `:1: /connector/postgres: missing field "relation"`},
		{"no dsn_env", shelfHead + `"connector":{"postgres":{"relation":"s"}}}`, `:1: /connector/postgres: missing field "dsn_env"`},
		{"a dsn", shelfHead + `"connector":{"postgres":{"relation":"s","dsn_env":"DSN","dsn":"postgres://u:p@h/db"}}}`, `:1: /connector/postgres: unknown field "dsn"`},
		{"quoted relation", shelfHead + `"connector":{"postgres":{"relation":"Stock.Shelf","dsn_env":"DSN"}}}`, `:1: /connector/postgres/relation: "Stock.Shelf" is not a relation`},
		{"three parts", shelfHead + `"connector":{"postgres":{"relation":"db.stock.shelf","dsn_env":"DSN"}}}`, `:1: /connector/postgres/relation: "db.stock.shelf" is not a relation`},
		{"env name", shelfHead + `"connector":{"postgres":{"relation":"s","dsn_env":"postgres://h"}}}`, `:1: /connector/postgres/dsn_env: "postgres://h" is not an environment variable's name`},
		{"timeout", shelfHead + `"connector":{"postgres":{"relation":"s","dsn_env":"DSN","statement_timeout_ms":0}}}`, `:1: /connector/postgres/statement_timeout_ms: must be an integer from 1 to`},
		{"connections", shelfHead + `"connector":{"postgres":{"relation":"s","dsn_env":"DSN","max_connections":1.5}}}`, `:1: /connector/postgres/max_connections: must be an integer from 1 to`},
		{"yard release relation", yardHead + `"connector":{"postgres":{"relation":"y","release_relation":"r","dsn_env":"DSN"}}}`, `:1: /connector/postgres/release_relation: a yard source names no catalog release`},
		{"shelf catalog still loaded", strings.Replace(shelfHead, "parts-catalog", "other-catalog", 1) + pg + "}", `:1: /catalog: catalog "other-catalog" is not loaded`},
		{"fields", shelfHead + `"fields":["price","price"],` + pg + "}", `:1: /fields/1: duplicate field "price"`},
		{"fields in the connector", shelfHead + `"connector":{"postgres":{"relation":"s","dsn_env":"DSN","fields":["price"]}}}`, `:1: /connector/postgres: unknown field "fields"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "stock.jsonl"), []byte(tc.file+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := Open("../../testdata/vocab/fitment", dir)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v\nwant a fault with %q", err, tc.want)
			}
		})
	}

	// A connector's header declares its rows' field order as a file's does.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "stock.jsonl"), []byte(yardHead+`"fields":["stock_number","row"],`+pg+"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if f := files[0]; f.Connector == nil || !slices.Equal(f.Fields, []string{"stock_number", "row"}) {
		t.Errorf("a connector's header with fields: connector %+v, fields %q", f.Connector, f.Fields)
	}
}

// TestStockPin: a stock header, a file's or a connector's, may pin one or
// two distinct names of its fields (#404); every other pin is refused at
// /pin, and so is a pin under a header that declares no fields.
func TestStockPin(t *testing.T) {
	const file = `{"format":1,"kind":"stock","name":"y","version":"1","source":"yard","as_of":"2026-11-01"`
	const connector = `{"format":1,"kind":"stock","name":"y","version":"1","source":"yard","connector":{"postgres":{"relation":"stock.yard","dsn_env":"DSN"}}`
	const fields = `,"fields":["stock_number","row","price"]`
	for _, head := range []struct{ name, head string }{{"a file's", file}, {"a connector's", connector}} {
		for _, tc := range []struct{ name, extra, want string }{
			{"not an array", fields + `,"pin":"row"`, `:1: /pin: must be an array of strings`},
			{"null", fields + `,"pin":null`, `:1: /pin: must be an array of strings`},
			{"empty", fields + `,"pin":[]`, `:1: /pin: must name one or two fields, not 0`},
			{"three names", fields + `,"pin":["row","price","stock_number"]`, `:1: /pin: must name one or two fields, not 3`},
			{"not a string", fields + `,"pin":["row",7]`, `:1: /pin: must be a string`},
			{"a repeated name", fields + `,"pin":["row","row"]`, `:1: /pin: duplicate field "row"`},
			{"a repeated name, one escaped", fields + `,"pin":["row","r\u006fw"]`, `:1: /pin: duplicate field "row"`},
			{"a name not in fields", fields + `,"pin":["row","color"]`, `:1: /pin: "color" is not among the header's fields`},
			{"no fields", `,"pin":["row"]`, `:1: /pin: pins only fields the header declares, and it declares none`},
			{"empty fields", `,"fields":[],"pin":["row"]`, `:1: /pin: pins only fields the header declares, and it declares none`},
		} {
			t.Run(head.name+" "+tc.name, func(t *testing.T) {
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "stock.jsonl"), []byte(head.head+tc.extra+"}\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				_, err := Open(dir)
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("got %v\nwant a fault with %q", err, tc.want)
				}
			})
		}
		for _, tc := range []struct {
			name, extra string
			want        []string
		}{
			{"one name", fields + `,"pin":["row"]`, []string{"row"}},
			{"two names", fields + `,"pin":["row","price"]`, []string{"row", "price"}},
			{"none", fields, nil},
		} {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "stock.jsonl"), []byte(head.head+tc.extra+"}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			files, err := Open(dir)
			if err != nil {
				t.Fatalf("%s header, %s: %v", head.name, tc.name, err)
			}
			if got := files[0].Pin; !slices.Equal(got, tc.want) || (tc.want == nil) != (got == nil) {
				t.Errorf("%s header, %s: pin %q; want %q", head.name, tc.name, got, tc.want)
			}
		}
	}
}

// TestStockAcceptanceVehicle: a shelf's header, a file's or a connector's,
// says how an acceptance reads its rows' vehicles (#466): catalog, the
// default, or vin. Any other value is refused at /acceptance_vehicle, and
// so is the member on a yard, whose row is the vehicle itself.
func TestStockAcceptanceVehicle(t *testing.T) {
	const file = `{"format":1,"kind":"stock","name":"s","version":"1","source":"shelf","catalog":"parts-catalog","as_of":"2026-11-01"`
	const connector = `{"format":1,"kind":"stock","name":"s","version":"1","source":"shelf","catalog":"parts-catalog","connector":{"postgres":{"relation":"stock.shelf","dsn_env":"DSN"}}`
	const yard = `{"format":1,"kind":"stock","name":"y","version":"1","source":"yard","as_of":"2026-11-01"`
	write := func(t *testing.T, header string) string {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "stock.jsonl"), []byte(header+"}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	for _, head := range []struct{ name, head string }{{"a file's", file}, {"a connector's", connector}} {
		for _, tc := range []struct {
			name, extra string
			want        StockAcceptanceVehicle
		}{
			{"none", "", AcceptanceVehicleCatalog},
			{"catalog", `,"acceptance_vehicle":"catalog"`, AcceptanceVehicleCatalog},
			{"vin", `,"acceptance_vehicle":"vin"`, AcceptanceVehicleVIN},
		} {
			files, err := Open("../../testdata/vocab/fitment", write(t, head.head+tc.extra))
			if err != nil {
				t.Fatalf("%s header, %s: %v", head.name, tc.name, err)
			}
			if got := files[len(files)-1].AcceptanceVehicle; got != tc.want {
				t.Errorf("%s header, %s: acceptance vehicle %q; want %q", head.name, tc.name, got, tc.want)
			}
		}
		for _, tc := range []struct{ name, extra, want string }{
			{"an unknown value", `,"acceptance_vehicle":"vehicle"`, `:1: /acceptance_vehicle: unknown acceptance vehicle "vehicle": catalog or vin`},
			{"another case", `,"acceptance_vehicle":"VIN"`, `:1: /acceptance_vehicle: unknown acceptance vehicle "VIN": catalog or vin`},
			{"empty", `,"acceptance_vehicle":""`, `:1: /acceptance_vehicle: unknown acceptance vehicle "": catalog or vin`},
			{"a boolean", `,"acceptance_vehicle":true`, `:1: /acceptance_vehicle: must be a string`},
			{"null", `,"acceptance_vehicle":null`, `:1: /acceptance_vehicle: must be a string`},
		} {
			t.Run(head.name+" "+tc.name, func(t *testing.T) {
				_, err := Open("../../testdata/vocab/fitment", write(t, head.head+tc.extra))
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("got %v\nwant a fault with %q", err, tc.want)
				}
			})
		}
	}
	for _, value := range []string{"catalog", "vin"} {
		_, err := Open(write(t, yard+`,"acceptance_vehicle":"`+value+`"`))
		if want := `:1: /acceptance_vehicle: a yard's row is the vehicle itself`; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("a yard's acceptance_vehicle %q: got %v\nwant a fault with %q", value, err, want)
		}
	}
	files, err := Open(write(t, yard))
	if err != nil {
		t.Fatal(err)
	}
	if got := files[0].AcceptanceVehicle; got != AcceptanceVehicleCatalog {
		t.Errorf("a yard: acceptance vehicle %q; want the default, %q", got, AcceptanceVehicleCatalog)
	}
}

// TestStockDrift: an orphan shelf row, whose number the catalog lacks
// current or retired, is drift, and a retired number is not; a field name
// that looks personal (any of the five words in its name, nested fields
// and arrays included) is drift once, at its first row, counting the rest.
func TestStockDrift(t *testing.T) {
	files := stockFixture(t)
	var got []string
	for _, d := range Drift(fixtureMonth{}, files) {
		if d.Drift == DriftOrphan || d.Drift == DriftPersonal {
			got = append(got, filepath.Base(d.File)+":"+d.String()[strings.LastIndex(d.String(), ".jsonl:")+7:])
		}
	}
	want := []string{`shelf-orphans.jsonl:2: /number: catalog "parts-catalog" has no fitment {"type":"mirror","number":"MR-0000","side":"right"}, current or retired`}
	if !slices.Equal(got, want) {
		t.Errorf("drift\n%q\nwant\n%q", got, want)
	}

	dir := t.TempDir()
	data := `{"format":1,"kind":"stock","name":"y","version":"1","source":"yard","as_of":"2026-11-01"}
{"id":"1","location":"a","vin":"X","fields":{"sellerPhone":"…","stock_number":"1"}}
{"id":"2","location":"a","vin":"Y","fields":{"sellerPhone":"…","owner_name":"…","phones":["…"],"phonenumber":"…","seller":{"email":"…","rating":5},"photos":[{"url":"a.jpg","license":"cc"},{"url":"b.jpg","license":"cc"}]}}
`
	if err := os.WriteFile(filepath.Join(dir, "y.jsonl"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	for _, d := range Drift(fixtureMonth{}, files) {
		got = append(got, string(d.Drift)+" "+d.Detail)
	}
	want = []string{
		`personal-field /fields/sellerPhone: "sellerPhone" looks like personal data, which a stock source never supplies (and 1 more)`,
		`personal-field /fields/owner_name: "owner_name" looks like personal data, which a stock source never supplies`,
		`personal-field /fields/phones: "phones" looks like personal data, which a stock source never supplies`,
		`personal-field /fields/phonenumber: "phonenumber" looks like personal data, which a stock source never supplies`,
		`personal-field /fields/seller/email: "email" looks like personal data, which a stock source never supplies`,
		`personal-field /fields/photos/0/license: "license" looks like personal data, which a stock source never supplies (and 1 more)`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("drift\n%q\nwant\n%q", got, want)
	}
}

// TestStockFieldOrder: a header's fields order every row's fields (#390):
// the names it declares first, in its order, for those the row has, then
// the row's others in the line's order, each member, and what the line
// writes between members, byte for byte. A row with none of the names, or
// already in that order, is its line's bytes; so is every row under a
// header that declares none, or an empty list. A name no row has is no
// fault and no drift.
func TestStockFieldOrder(t *testing.T) {
	const declared = `["stock_number","condition","price","warranty"]`
	const photos = `[{"url":"a.jpg","w":1600,"h":1200},{"z":{"b":[1,{"y":null,"a":"}, \"{"}],"a":2.50}}]`
	cases := []struct{ name, fields, want string }{
		{"declared, then the rest", `{"tag":"T-9","miles":61250,"price":1850.00,"status":"on shelf","condition":"A","stock_number":"E500"}`,
			`{"stock_number":"E500","condition":"A","price":1850.00,"tag":"T-9","miles":61250,"status":"on shelf"}`},
		{"a name the row lacks", `{"comments":"sold \"as is\"","price":9.5e2,"stock_number":"E501"}`,
			`{"stock_number":"E501","price":9.5e2,"comments":"sold \"as is\""}`},
		{"none of the names", `{"tag":"T-11","miles":null}`, `{"tag":"T-11","miles":null}`},
		{"already in order", `{"stock_number":"E503","condition":"B","price":1200,"tag":"T-12"}`, `{"stock_number":"E503","condition":"B","price":1200,"tag":"T-12"}`},
		{"one name, last", `{"tag":"T-1","keys":true,"price":-0.50}`, `{"price":-0.50,"tag":"T-1","keys":true}`},
		{"nested JSON", `{"photos":` + photos + `,"row":"K","price":1e3,"stock_number":"V900"}`,
			`{"stock_number":"V900","price":1e3,"photos":` + photos + `,"row":"K"}`},
		{"white space", "{ \"tag\" : \"T-9\" ,\t\"price\" : 12 , \"stock_number\" : \"E9\" }", "{ \"stock_number\" : \"E9\" ,\t\"price\" : 12 , \"tag\" : \"T-9\" }"},
		{"an escaped key", `{"tag":"T-9","pri\u0063e":12}`, `{"pri\u0063e":12,"tag":"T-9"}`},
		{"a key twice", `{"price":1,"tag":"T-9","price":2,"stock_number":"E9"}`, `{"stock_number":"E9","price":1,"price":2,"tag":"T-9"}`},
		{"no fields", `{}`, `{}`},
	}
	dir := t.TempDir()
	for _, h := range []struct{ name, fields string }{{"declared", `,"fields":` + declared}, {"none", ""}, {"empty", `,"fields":[]`}} {
		var b strings.Builder
		b.WriteString(`{"format":1,"kind":"stock","name":"` + h.name + `","version":"1","source":"yard","as_of":"2026-11-01"` + h.fields + "}\n")
		for i, tc := range cases {
			fmt.Fprintf(&b, `{"id":"%d","location":"a","vin":"X","fields":%s}`+"\n", i, tc.fields)
		}
		if err := os.WriteFile(filepath.Join(dir, h.name+".jsonl"), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ordered, none, empty := fileNamed(files, "declared"), fileNamed(files, "none"), fileNamed(files, "empty")
	if want := []string{"stock_number", "condition", "price", "warranty"}; !slices.Equal(ordered.Fields, want) || none.Fields != nil || len(empty.Fields) != 0 {
		t.Errorf("declared orders %q, %q, %q; want %q and none twice", ordered.Fields, none.Fields, empty.Fields, want)
	}
	for i, tc := range cases {
		if got := string(ordered.Stock[i].Fields); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, got, tc.want)
		}
		for _, f := range []*File{none, empty} {
			if got := string(f.Stock[i].Fields); got != tc.fields {
				t.Errorf("%s, under a header that declares %s:\n got %s\nwant the line's %s", tc.name, f.Name, got, tc.fields)
			}
		}
	}
	if d := Drift(fixtureMonth{}, files); len(d) != 0 {
		t.Errorf("drift %v; want none: a name no row has is not drift", d)
	}

	// The committed fixture, testdata/vocab/stock/order, and the shared
	// one beside it, which declares no order.
	files, err = Open("../../testdata/vocab/fitment", "../../testdata/vocab/stock", "../../testdata/vocab/stock/order")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range files {
		if f.Kind != KindStock {
			continue
		}
		if declares := strings.HasSuffix(f.Name, "-order"); declares != (f.Fields != nil) {
			t.Errorf("%s declares %q", f.Name, f.Fields)
		}
		for _, r := range f.Stock {
			got[r.ID] = string(r.Fields)
		}
	}
	for id, want := range map[string]string{
		"R-1": `{"stock_number":"E500","condition":"A","price":1850.00,"tag":"T-9","miles":61250,"status":"on shelf"}`,
		"R-2": `{"stock_number":"E501","price":9.5e2,"comments":"turns over; sold \"as is\""}`,
		"R-3": `{"tag":"T-11","miles":null}`,
		"R-4": `{"stock_number":"E503","condition":"B","price":1200,"tag":"T-12"}`,
		"V-1": `{"stock_number":"V900","row":"K","photos":[{"url":"v900-front.jpg","w":1600,"h":1200},{"url":"v900-rear.jpg","w":1600,"h":1200}],"color":"grey","added":"2026-10-30"}`,
		"V-2": `{"color":"black","keys":true}`,
		"S-1": `{"stock_number":"A100","condition":"A","price":129.5,"comments":null}`,
		"Y-1": `{"stock_number":"Y100","color":"red","row":"B","photos":["y100-1.jpg","y100-2.jpg"]}`,
	} {
		if got[id] != want {
			t.Errorf("%s:\n got %s\nwant %s", id, got[id], want)
		}
	}
}

// jsonbRow is a shelf row's 11 fields as jsonb's text writes them: its
// keys by length, then bytes, with a space after each ':' and ','.
const jsonbRow = `{"tag": "T-9", "kind": "used", "miles": 61250, "price": 1850.00, "status": "on shelf", "comments": "turns over", "warranty": "30 days", "condition": "A", "date_added": "2026-10-30", "core_charge": 75, "stock_number": "E500"}`

// TestAppendStockFields: the order as a connector applies it, to jsonb's
// text. The result is appended to dst and shares no memory with fields,
// which a connector reads from its driver's buffer; a row of more fields
// than are ordered on the stack is ordered alike; and anything that is no
// object is appended as it is.
func TestAppendStockFields(t *testing.T) {
	order := []string{"stock_number", "condition", "price", "warranty"}
	fields := []byte(jsonbRow)
	const want = `{"stock_number": "E500", "condition": "A", "price": 1850.00, "warranty": "30 days", "tag": "T-9", "kind": "used", "miles": 61250, "status": "on shelf", "comments": "turns over", "date_added": "2026-10-30", "core_charge": 75}`
	got := AppendStockFields([]byte("rows:"), fields, order)
	clear(fields)
	if string(got) != "rows:"+want {
		t.Errorf("jsonb's text in order:\n got %s\nwant rows:%s", got, want)
	}
	for _, order := range [][]string{nil, {}, {"nope"}, {"tag", "kind", "miles"}} {
		if got := AppendStockFields(nil, []byte(jsonbRow), order); string(got) != jsonbRow {
			t.Errorf("under %q, which the row is in the order of:\n got %s\nwant %s", order, got, jsonbRow)
		}
	}
	var wide, wideWant []string
	for i := range 40 {
		wide = append(wide, fmt.Sprintf(`"f%02d":%d`, i, i))
	}
	wideWant = append([]string{wide[39], wide[20], wide[0]}, wide[1:20]...)
	wideWant = append(wideWant, wide[21:39]...)
	if got, want := AppendStockFields(nil, []byte("{"+strings.Join(wide, ",")+"}"), []string{"f39", "f20", "f00"}), "{"+strings.Join(wideWant, ",")+"}"; string(got) != want {
		t.Errorf("40 fields:\n got %s\nwant %s", got, want)
	}
	for _, other := range []string{``, `[1, 2]`, `null`, `"{}"`} {
		if got := AppendStockFields(nil, []byte(other), order); string(got) != other {
			t.Errorf("%q, no object: %q", other, got)
		}
	}
}

// BenchmarkAppendStockFields: what a declared order costs a row beside
// the copy a row without one is made with (#390), on a shelf row of 11
// fields as jsonb's text writes them: none declared; three declared that
// the row already leads with; and three declared that jsonb puts fourth,
// eighth and last, so that every member moves.
func BenchmarkAppendStockFields(b *testing.B) {
	for _, bc := range []struct {
		name  string
		order []string
	}{
		{"none-declared", nil},
		{"in-order", []string{"tag", "kind", "miles"}},
		{"reordered", []string{"stock_number", "condition", "price"}},
	} {
		b.Run(bc.name, func(b *testing.B) {
			fields := []byte(jsonbRow)
			b.ReportAllocs()
			b.SetBytes(int64(len(fields)))
			for b.Loop() {
				_ = AppendStockFields(make([]byte, 0, len(fields)), fields, bc.order)
			}
		})
	}
}

// TestStockFieldValues: the members a stock row's fields name are read
// as encoding/json reads the object into a map: by the name decoded, the
// last of a repeated name, each value its JSON text as written.
func TestStockFieldValues(t *testing.T) {
	names := []string{"price", "vin", "grade", "side"}
	for _, fields := range []string{
		`{}`,
		`{"price":129.50,"vin":"1D7RV1GT5AS123456","comments":"a, \"b\": {c}"}`,
		`{"price": "12", "price": 13, "pri\u0063e": "14", "grade" : null, "nested": {"vin": "no"}, "list": ["vin", 1]}`,
		`{ "vin" : "x\"y" ,"side":"left","zz":true}`,
		`{"grade":{"a":[1,{"b":"}"}]},"price":-0.0e1}`,
		`{"Price":1,"price ":2,"side\u0000":3}`,
	} {
		var want map[string]json.RawMessage
		if err := json.Unmarshal([]byte(fields), &want); err != nil {
			t.Fatal(err)
		}
		values := make([][]byte, len(names))
		StockFieldValues([]byte(fields), names, values)
		for i, name := range names {
			if w, ok := want[name]; !ok && values[i] != nil || ok && string(values[i]) != string(w) {
				t.Errorf("%s: %s is %q; want %q, as encoding/json reads it", fields, name, values[i], w)
			}
		}
	}
}

// TestUnconditionedTranslateAlike: a vocabulary with no mapping bounded
// by model years or qualified translates alike whatever the vehicle and
// year, from it and to it, so acceptance translates a part through it
// once for every row; one with such a mapping is not unconditioned.
func TestUnconditionedTranslateAlike(t *testing.T) {
	set := fixtureSet(t)
	if set.Unconditioned("no-such-file") {
		t.Error("a name nothing loaded has is unconditioned")
	}
	year := func(y int) *int { return &y }
	decoded := &Decoded{Make: 474, Model: 1861, ModelYear: year(2010), Values: map[int32][]Value{5: {{Attribute: 1}}, 9: {{IsText: true, Text: "3.5"}}}}
	vehicles := []Query{{}, {ModelYear: year(1990)}, {ModelYear: year(2030)}, {Decoded: decoded}}
	for _, f := range set.Files() {
		if f.Kind != KindVocabulary {
			continue
		}
		conditioned := slices.ContainsFunc(f.Entries, func(e Entry) bool {
			return slices.ContainsFunc(e.Mappings, func(mp Mapping) bool { return mp.First != nil || mp.Last != nil || len(mp.Qualifiers) > 0 })
		})
		if set.Unconditioned(f.Name) == conditioned {
			t.Errorf("%s: unconditioned %v; it has a conditioned mapping: %v", f.Name, set.Unconditioned(f.Name), conditioned)
		}
		if conditioned {
			continue
		}
		// alike translates from under every vehicle, to the files to.
		alike := func(from From, to []string, what string) {
			t.Helper()
			var want *Translation
			for _, v := range vehicles {
				v.From, v.To = from, to
				got, err := set.Translate(v)
				if err != nil {
					t.Fatal(err)
				}
				if want == nil {
					want = got
				} else if !reflect.DeepEqual(got, want) {
					t.Errorf("%s for %+v: %+v\nwant as for no vehicle: %+v", what, v, got, want)
				}
			}
		}
		for i := range f.Entries {
			e := &f.Entries[i]
			alike(From{Vocabulary: f.Name, Entry: f.FieldsOf(e)}, nil, fmt.Sprintf("%s line %d", f.Name, e.Line))
			for _, mp := range e.Mappings {
				if f.Spine != "" && mp.ID != "" {
					alike(From{Ref: Ref{Spine: f.Spine, Target: mp.Target}}, []string{f.Name}, fmt.Sprintf("%s %s to %s", f.Spine, mp.ID, f.Name))
				}
			}
		}
	}
	if !slices.ContainsFunc(set.Files(), func(f *File) bool { return f.Kind == KindVocabulary && !set.Unconditioned(f.Name) }) {
		t.Error("no vocabulary of testdata/vocab is conditioned; want one, to tell the two apart")
	}
}

// TestStockLabel: a stock header, a file's or a connector's, may carry a
// label, the words a page uses for its source, which reads as written and
// which a stored index keeps; a label that is no string, is empty or all
// white space, is longer than MaxLabel characters or has a control
// character is refused at /label, and so is a label in a header of any
// other kind. The schema agrees on each.
func TestStockLabel(t *testing.T) {
	s := lineSchema(t)
	const file = `{"format":1,"kind":"stock","name":"y","version":"1","source":"yard","as_of":"2026-11-01"`
	const connector = `{"format":1,"kind":"stock","name":"y","version":"1","source":"yard","connector":{"postgres":{"relation":"stock.yard","dsn_env":"DSN"}}`
	open := func(t *testing.T, header string) ([]*File, error) {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "file.jsonl"), []byte(header+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return Open(dir)
	}
	refused := func(t *testing.T, header, want string) {
		t.Helper()
		if _, err := open(t, header); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v\nwant a fault with %q", err, want)
		}
		if err := validLine(s, header); err == nil {
			t.Errorf("the schema takes %s", header)
		}
	}
	for _, head := range []struct{ name, head string }{{"a file's", file}, {"a connector's", connector}} {
		for _, tc := range []struct{ name, label, want string }{
			{"not a string", `7`, `:1: /label: must be a string`},
			{"null", `null`, `:1: /label: must be a string`},
			{"empty", `""`, `:1: /label: must not be empty`},
			{"white space", `"  "`, `:1: /label: must not be empty`},
			{"a no-break space alone", `"\u00a0"`, `:1: /label: must not be empty`},
			{"81 characters", `"` + strings.Repeat("é", 81) + `"`, `:1: /label: is 81 characters: a label has at most 80`},
			{"a newline", `"the north yard\nand its shelf"`, `:1: /label: must have no control character`},
			{"a tab", `"the north\tyard"`, `:1: /label: must have no control character`},
			{"a C1 control", `"the north\u0085yard"`, `:1: /label: must have no control character`},
		} {
			t.Run(head.name+" "+tc.name, func(t *testing.T) {
				refused(t, head.head+`,"label":`+tc.label+"}", tc.want)
			})
		}
		for _, tc := range []struct{ name, extra, want string }{
			{"a label", `,"label":"the north yard's shelf"`, "the north yard's shelf"},
			{"80 characters", `,"label":"` + strings.Repeat("é", 80) + `"`, strings.Repeat("é", 80)},
			{"an escaped character", `,"label":"the \u006eorth yard"`, "the north yard"},
			{"none", "", ""},
		} {
			header := head.head + tc.extra + "}"
			files, err := open(t, header)
			if err != nil {
				t.Fatalf("%s header, %s: %v", head.name, tc.name, err)
			}
			f := files[0]
			if f.Label != tc.want {
				t.Errorf("%s header, %s: label %q; want %q", head.name, tc.name, f.Label, tc.want)
			}
			if err := validLine(s, header); err != nil {
				t.Errorf("%s header, %s: the schema refuses it: %v", head.name, tc.name, err)
			}
			if f.Connector == nil {
				if g := indexed(t, f); g.Label != tc.want {
					t.Errorf("%s header, %s: its index reads back label %q", head.name, tc.name, g.Label)
				}
			}
		}
	}
	for _, tc := range []struct{ name, header string }{
		{"a spine", `{"format":1,"kind":"spine","name":"p","version":"1","label":"the parts"}`},
		{"a vocabulary", `{"format":1,"kind":"vocabulary","name":"v","version":"1","subject":"vehicle","fields":["make"],"label":"the makes"}`},
		{"an extension set", `{"format":1,"kind":"extension-set","name":"x","version":"1","label":"the extras"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refused(t, tc.header, `:1: /label: only a stock file's header has a label`)
		})
	}
}
