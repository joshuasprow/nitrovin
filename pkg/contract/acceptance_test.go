package contract

import (
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"testing"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/vocab"

	"github.com/joshuasprow/nitrovin/pkg/stock"
)

// TestParseAcceptance: an acceptance request names rows inline, stock
// sources or both; a request naming neither, a field the request or a row
// lacks, or a value out of range is refused by pointer, on a request
// object and a stdio line alike. A row that is no object, or a field of
// one that is neither a string nor a number, is the row's problem, never
// a refusal; values are trimmed, and a number keeps its literal.
func TestParseAcceptance(t *testing.T) {
	for _, c := range []struct {
		in      string
		want    AcceptanceRequest
		pointer string
	}{
		{`{"rows":[]}`, AcceptanceRequest{Rows: []AcceptanceRow{}}, ""},
		{`{"stock":["yard"],"profiles":["a","b"],"vocabularies":{"part_code":"codes"},"unpriced":true,"limit":0,"after":"x","now":"2026-12-01"}`,
			AcceptanceRequest{Stock: []string{"yard"}, Profiles: []string{"a", "b"}, Vocabularies: map[string]string{"part_code": "codes"}, Unpriced: true, Limit: Value[int32](0), After: "x", Now: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}, ""},
		{`{"rows":[{"vin":" 1D7RV1GT5AS123456 ","price":129.50,"side":"","grade":null,"stock_number":true},7]}`,
			AcceptanceRequest{Rows: []AcceptanceRow{
				{Fields: map[string]string{"vin": "1D7RV1GT5AS123456", "price": "129.50"}, Problems: []AcceptanceProblem{{Pointer: "/stock_number", Detail: "stock_number is a string or a number"}}},
				{Fields: map[string]string{}, Problems: []AcceptanceProblem{{Pointer: "", Detail: "a row is a JSON object of its fields"}}},
			}}, ""},
		{`{"rows":[{"vehicle":"make=Jeep&model=Grand+Cherokee","year":2015}],"vocabularies":{"vehicle":"yard-vehicles"}}`,
			AcceptanceRequest{Rows: []AcceptanceRow{{Fields: map[string]string{"vehicle": "make=Jeep&model=Grand+Cherokee", "year": "2015"}}}, Vocabularies: map[string]string{"vehicle": "yard-vehicles"}}, ""},
		{`{}`, AcceptanceRequest{}, ""},
		{`{"profiles":["a"]}`, AcceptanceRequest{}, ""},
		{`{"rows":{}}`, AcceptanceRequest{}, "/rows"},
		{`{"rows":[{"color":"red"}]}`, AcceptanceRequest{}, "/rows/0/color"},
		{`{"rows":[],"stock":[]}`, AcceptanceRequest{}, "/stock"},
		{`{"rows":[],"stock":["a","a"]}`, AcceptanceRequest{}, "/stock/1"},
		{`{"rows":[],"profiles":[]}`, AcceptanceRequest{}, "/profiles"},
		{`{"rows":[],"profiles":[""]}`, AcceptanceRequest{}, "/profiles/0"},
		{`{"rows":[],"vocabularies":{"grade":"grades"}}`, AcceptanceRequest{}, "/vocabularies/grade"},
		{`{"rows":[],"vocabularies":{"part_code":7}}`, AcceptanceRequest{}, "/vocabularies/part_code"},
		{`{"rows":[],"unpriced":"yes"}`, AcceptanceRequest{}, "/unpriced"},
		{`{"rows":[],"holds":"yard"}`, AcceptanceRequest{Rows: []AcceptanceRow{}, Holds: stock.Yard}, ""},
		{`{"rows":[],"holds":"shelf"}`, AcceptanceRequest{Rows: []AcceptanceRow{}, Holds: stock.Shelf}, ""},
		{`{"rows":[],"holds":"lot"}`, AcceptanceRequest{}, "/holds"},
		{`{"stock":["yard"],"holds":"yard"}`, AcceptanceRequest{}, "/holds"},
		{`{"rows":[],"holds":true}`, AcceptanceRequest{}, "/holds"},
		{`{"rows":[],"limit":1001}`, AcceptanceRequest{}, "/limit"},
		{`{"rows":[],"limit":-1}`, AcceptanceRequest{}, "/limit"},
		{`{"rows":[],"now":"yesterday"}`, AcceptanceRequest{}, "/now"},
		{`{"rows":[],"location":["north"]}`, AcceptanceRequest{}, "/location"},
	} {
		got, err := ParseAcceptanceRequest([]byte(c.in))
		if c.want.Rows == nil && c.want.Stock == nil && c.pointer == "" {
			c.pointer = "-" // refused at the request itself
		}
		check := func(what string, got AcceptanceRequest, err error) {
			t.Helper()
			p := &Problem{}
			if err != nil {
				p = AsProblem(err)
			}
			switch {
			case c.pointer == "":
				if err != nil || !reflect.DeepEqual(got, c.want) {
					t.Errorf("%s %s: %+v, %v; want %+v", what, c.in, got, err, c.want)
				}
			case c.pointer == "-":
				if err == nil || p.Type != InvalidRequest || p.Pointer != "" {
					t.Errorf("%s %s: %v; want an invalid request naming no rows", what, c.in, err)
				}
			case err == nil || p.Type != InvalidRequest || p.Pointer != c.pointer:
				t.Errorf("%s %s: %v; want an invalid request at %s", what, c.in, err, c.pointer)
			}
		}
		check("request", got, err)
		_, r, err := ParseStdio([]byte(`{"op":"acceptance",` + c.in[1:]))
		if c.in == `{}` {
			_, r, err = ParseStdio([]byte(`{"op":"acceptance"}`))
		}
		if err == nil && r.Op != OpAcceptance {
			t.Errorf("stdio %s: op %q", c.in, r.Op)
		}
		check("stdio", r.Acceptance, err)
	}
	if _, err := ParseAcceptanceRequest([]byte(`{`)); AsProblem(err).Type != MalformedJSON {
		t.Errorf("not JSON: %v", err)
	}
}

// TestAcceptanceVehicleText: a row's vehicle names an entry of a vehicle
// vocabulary as one string (#452), which reads back as the entry: the
// value of a vocabulary of one field, every field of several as a URL
// query, whatever its characters.
func TestAcceptanceVehicleText(t *testing.T) {
	for _, c := range []struct {
		fields []string
		entry  map[string]string
		text   string
	}{
		{[]string{"base_vehicle_id"}, map[string]string{"base_vehicle_id": "BV=1&2"}, "BV=1&2"},
		{[]string{"make", "model"}, map[string]string{"make": "Jeep", "model": "Grand Cherokee"}, "make=Jeep&model=Grand+Cherokee"},
		{[]string{"make", "model"}, map[string]string{"make": "A&B", "model": "1+1=2 100%"}, "make=A%26B&model=1%2B1%3D2+100%25"},
	} {
		text := AcceptanceVehicleText(c.fields, c.entry)
		entry, problem := vehicleEntry(&vocab.File{Name: "v", Fields: c.fields}, text)
		if text != c.text || problem != "" || !reflect.DeepEqual(entry, c.entry) {
			t.Errorf("%v: %q reads back as %v, %q; want %q", c.entry, text, entry, problem, c.text)
		}
	}
}

// TestDollars: an amount is written with two decimals, and reads back.
func TestDollars(t *testing.T) {
	for _, c := range []struct {
		d    Dollars
		json string
	}{{0, "0.00"}, {5, "0.05"}, {12950, "129.50"}, {9999900, "99999.00"}} {
		b, err := json.Marshal(c.d)
		var back Dollars
		if err != nil || string(b) != c.json || json.Unmarshal(b, &back) != nil || back != c.d {
			t.Errorf("%d: %s, %v, back %d; want %s", c.d, b, err, back, c.json)
		}
	}
	var d Dollars
	if json.Unmarshal([]byte("1.234"), &d) == nil {
		t.Error("1.234 read as dollars; want a refusal: not whole cents")
	}
}

// TestAcceptancePrice: a price reads as pricePattern and exact decimals
// read it, the common ones without them: whole cents, the problem's
// words, and the highest a row may give.
func TestAcceptancePrice(t *testing.T) {
	// exact is the reading by pattern and big.Rat alone.
	exact := func(s string) (Dollars, string) {
		x, ok := new(big.Rat).SetString(s)
		if !ok || !pricePattern.MatchString(s) {
			return 0, fmt.Sprintf("price %q is not a whole number of cents, such as 129.50", s)
		}
		c := new(big.Rat).Mul(x, big.NewRat(100, 1))
		switch {
		case !c.IsInt():
			return 0, fmt.Sprintf("price %q is not a whole number of cents, such as 129.50", s)
		case c.Cmp(big.NewRat(int64(MaxAcceptancePrice), 1)) > 0:
			return 0, fmt.Sprintf("price %q is over the highest a row may give, 10000000.00", s)
		}
		return Dollars(c.Num().Int64()), ""
	}
	prices := []string{"0", "1", "12", "129.5", "129.50", "129.500", "129.505", "129.5000001", "007.10", "0.01", "0.001", ".5", "5.", "",
		"10000000", "10000000.00", "10000000.01", "10000000.001", "999999999999999", "9999999999999999", "1e2", "1.5E1", "1.555e1",
		"-1", "+1", "1,00", " 1", "1 ", "1.2.3", "0x10", "١٢", "1.0e-2", "1e-3"}
	for i := range 2000 {
		prices = append(prices, fmt.Sprintf("%d.%0*d", i*7919%100000, i%5, i*31%100000))
	}
	for _, s := range prices {
		cents, err := AcceptancePrice(s)
		wantCents, problem := exact(s)
		if problem == "" && (err != nil || cents != wantCents) || problem != "" && (err == nil || err.Error() != problem) {
			t.Errorf("%q: %d, %v; want %d, %q", s, cents, err, wantCents, problem)
		}
	}
}
