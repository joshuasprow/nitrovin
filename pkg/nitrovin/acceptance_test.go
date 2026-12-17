package nitrovin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/stock"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// acceptanceTranslator loads testdata/vocab with its two profiles, the
// interchange vocabulary, the catalog and the stock fixtures: shelf-stock
// is priced, yard-order declares fields without price.
func acceptanceTranslator(t *testing.T) *Translator {
	t.Helper()
	files, err := vocab.Open("../../testdata/vocab", "../../testdata/vocab/profile", "../../testdata/vocab/acceptance",
		"../../testdata/vocab/fitment", "../../testdata/vocab/stock", "../../testdata/vocab/stock/order")
	if err != nil {
		t.Fatal(err)
	}
	tr, err := NewTranslator(embeddedDecoder(t), files...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	return tr
}

// acceptanceRows are inline rows, each with a problem a partner drops it
// for, or none.
func acceptanceRows() []contract.AcceptanceRow {
	row := func(fields ...string) contract.AcceptanceRow {
		r := contract.AcceptanceRow{Fields: map[string]string{}}
		for i := 0; i < len(fields); i += 2 {
			r.Fields[fields[i]] = fields[i+1]
		}
		return r
	}
	const ram, silverado = "1D7RV1GT5AS123456", "1GCVKREC6EZ123456"
	return []contract.AcceptanceRow{
		// 0: every partner takes it; the marketplace leaves its OE number off.
		row("stock_number", "A1", "vin", ram, "part_code", "Fenders", "interchange", "IC-100", "price", "129.50", "side", "left", "oe_number", "OE-1"),
		// 1: a placeholder price, no side on a fender, an interchange the receiver lists unplaced.
		row("stock_number", "A2", "vin", ram, "part_code", "Fenders", "interchange", "IC-900", "price", "99999"),
		// 2: no VIN, no interchange, a category listed unplaced.
		row("stock_number", "A3", "part_code", "Mystery Box", "price", "12"),
		// 3: accepted by both.
		row("stock_number", "A4", "vin", silverado, "part_code", "Brake Parts", "interchange", "IC-200", "price", "45.00"),
		// 4: a price that is no number counts as none.
		row("stock_number", "A5", "vin", silverado, "part_code", "Engine", "interchange", "IC-200", "price", "abc"),
		// 5: a code the listing lacks; its interchange places it.
		row("stock_number", "A6", "vin", silverado, "part_code", "Seats", "interchange", "IC-200", "price", "20"),
	}
}

func verdictOf(a contract.Acceptance, row int, profile string) contract.AcceptanceVerdict {
	for _, r := range a.Rows {
		if r.Source == "" && r.Row == row {
			for _, v := range r.Verdicts {
				if v.Profile == profile {
					return v
				}
			}
		}
	}
	return contract.AcceptanceVerdict{}
}

func hits(hs []contract.AcceptanceRuleHit) string {
	var out []string
	for _, h := range hs {
		s := h.Reason
		if h.Why != "" {
			s += ":" + h.Why
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

// checkArithmetic holds every profile's scoreboard to the contract's sums:
// the verdicts add up to the total, each source's to the whole, and the
// primary reasons' parts and dollars to the dropped (undecided to the
// unknown); and every dropped row of the page has a reason, an unknown one
// an undecided rule and no reason.
func checkArithmetic(t *testing.T, a contract.Acceptance) {
	t.Helper()
	for _, p := range a.Profiles {
		if c := p.Parts; c.Accepted+c.Dropped+c.Unknown != c.Total || c.Total != a.Total {
			t.Errorf("%s: parts %+v; want verdicts summing to the total %d", p.Name, c, a.Total)
		}
		var parts, unknown int
		var dollars, unknownDollars contract.Dollars
		for _, r := range p.Reasons {
			parts += r.Parts
			if r.Dollars != nil {
				dollars += *r.Dollars
			}
		}
		for _, r := range p.Undecided {
			unknown += r.Parts
			if r.Dollars != nil {
				unknownDollars += *r.Dollars
			}
		}
		if parts != p.Parts.Dropped || unknown != p.Parts.Unknown {
			t.Errorf("%s: primary reasons count %d, undecided %d; want the dropped %d and the unknown %d", p.Name, parts, unknown, p.Parts.Dropped, p.Parts.Unknown)
		}
		if d := p.Dollars; d != nil && (dollars != d.Dropped || unknownDollars != d.Unknown || d.Accepted+d.Dropped+d.Unknown != d.Total) {
			t.Errorf("%s: primary reasons $%d, undecided $%d, dollars %+v; want them to sum", p.Name, dollars, unknownDollars, *d)
		}
		var sum contract.AcceptanceCounts
		for _, s := range p.Sources {
			sum.Total += s.Parts.Total
			sum.Accepted += s.Parts.Accepted
			sum.Dropped += s.Parts.Dropped
			sum.Unknown += s.Parts.Unknown
		}
		if sum != p.Parts {
			t.Errorf("%s: sources sum to %+v; want %+v", p.Name, sum, p.Parts)
		}
	}
	for _, r := range a.Rows {
		for _, v := range r.Verdicts {
			switch v.Verdict {
			case contract.VerdictDropped:
				if len(v.Reasons) == 0 {
					t.Errorf("row %s/%d dropped by %s with no reason", r.Source, r.Row, v.Profile)
				}
			case contract.VerdictUnknown:
				if len(v.Reasons) != 0 || len(v.Undecided) == 0 {
					t.Errorf("row %s/%d unknown to %s: reasons %v, undecided %v", r.Source, r.Row, v.Profile, v.Reasons, v.Undecided)
				}
			case contract.VerdictAccepted:
				if len(v.Reasons)+len(v.Undecided) != 0 {
					t.Errorf("row %s/%d accepted by %s: reasons %v, undecided %v", r.Source, r.Row, v.Profile, v.Reasons, v.Undecided)
				}
			}
		}
	}
}

// TestAcceptanceScope: a rule scoped to part types decides a row whose
// part types are unknown only when it would drop the row. A required
// field the row has, and a not-carried field, decide nothing there, and a
// not-carried field is listed only for a row its scope is known to hold;
// a required field the row lacks is undecided (no-part-type). A price
// over the ceiling is the row's problem, and counts as none.
func TestAcceptanceScope(t *testing.T) {
	dir := t.TempDir()
	for name, lines := range map[string][]string{
		"probe-grade": {
			`{"format":1,"kind":"profile","name":"probe-grade","version":"1","vehicles":{"name":"fleet"},"parts":{"name":"listing"}}`,
			`{"rule":"required","field":"price","reason":"no-price","fix":"Give the part a list price."}`,
			`{"rule":"not-carried","field":"grade","part_types":["fender-lf","fender-rf"],"reason":"grade-dropped","fix":"Put a fender's grade in its description."}`,
		},
		"probe-side": {
			`{"format":1,"kind":"profile","name":"probe-side","version":"1","vehicles":{"name":"fleet"},"parts":{"name":"listing"}}`,
			`{"rule":"required","field":"side","part_types":["fender-lf","fender-rf"],"reason":"no-side","fix":"Say which side the fender is from."}`,
			`{"rule":"placeholder","field":"price","values":["99999"],"part_types":["fender-lf","fender-rf"],"reason":"placeholder-price","fix":"Replace a fender's placeholder price."}`,
		},
	} {
		if err := os.WriteFile(filepath.Join(dir, name+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := vocab.Open("../../testdata/vocab", dir)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := NewTranslator(embeddedDecoder(t), files...)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	rows := []contract.AcceptanceRow{
		{Fields: map[string]string{"part_code": "Mystery Box", "price": "10", "grade": "A", "side": "left"}}, // part types unknown
		{Fields: map[string]string{"part_code": "Mystery Box", "price": "10"}},                               // unknown, no grade, no side
		{Fields: map[string]string{"part_code": "Fenders", "price": "10", "grade": "A", "side": "left"}},     // a fender
		{Fields: map[string]string{"part_code": "Fenders", "price": "10000000.01"}},                          // over the ceiling
		{Fields: map[string]string{"part_code": "Fenders", "price": "10000000.00", "side": "right"}},         // at it
		{Fields: map[string]string{"part_code": "Mystery Box", "price": "99999.00", "side": "left"}},         // unknown, a placeholder price
	}
	a, err := tr.Acceptance(context.Background(), contract.AcceptanceRequest{Rows: rows, Vocabularies: map[string]string{"part_code": "listing"}, Now: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	checkArithmetic(t, a)
	for _, c := range []struct {
		row                        int
		profile, verdict           string
		reasons, undecided, notCar string
		dollars                    string
	}{
		{0, "probe-grade", "accepted", "", "", "", "10.00"},
		{1, "probe-grade", "accepted", "", "", "", "10.00"},
		{2, "probe-grade", "accepted", "", "", "grade", "10.00"},
		{3, "probe-grade", "dropped", "no-price", "", "", "0.00"},
		{4, "probe-grade", "accepted", "", "", "", "10000000.00"},
		{0, "probe-side", "accepted", "", "", "", "10.00"},
		{1, "probe-side", "unknown", "", "no-side:no-part-type", "", "10.00"},
		{2, "probe-side", "accepted", "", "", "", "10.00"},
		{3, "probe-side", "dropped", "no-side", "", "", "0.00"},
		{5, "probe-side", "unknown", "", "placeholder-price:no-part-type", "", "0.00"},
		{5, "probe-grade", "accepted", "", "", "", "99999.00"},
	} {
		v := verdictOf(a, c.row, c.profile)
		d, _ := json.Marshal(v.Dollars)
		if v.Verdict != c.verdict || hits(v.Reasons) != c.reasons || hits(v.Undecided) != c.undecided || strings.Join(v.NotCarried, " ") != c.notCar || string(d) != c.dollars {
			t.Errorf("row %d for %s: %s, reasons %q, undecided %q, not carried %q, $%s; want %s, %q, %q, %q, $%s",
				c.row, c.profile, v.Verdict, hits(v.Reasons), hits(v.Undecided), v.NotCarried, d, c.verdict, c.reasons, c.undecided, c.notCar, c.dollars)
		}
	}
	if p := a.Rows[3].Problems; len(p) != 1 || p[0].Pointer != "/price" || !strings.Contains(p[0].Detail, "10000000.00") {
		t.Errorf("a price over the ceiling: problems %+v; want one at /price naming the ceiling", p)
	}
	if nc := a.Profiles[0].NotCarried; len(nc) != 1 || nc[0].Parts != 1 {
		t.Errorf("probe-grade's not carried %+v; want the one fender's grade", nc)
	}
	if d := a.Profiles[1].Dollars; d == nil || d.Unknown != 1000 {
		t.Errorf("probe-side's dollars %+v; want $10.00 unknown, the placeholder counting $0", d)
	}
}

// TestAcceptance scores the fixture's rows against its two profiles
// (#428): each row's verdict per profile with every reason that drops
// it, a placeholder price counting $0, a malformed price counting as
// none, a scoped rule undecided on a row whose part type is unknown, and
// the row's vehicle and part in each profile's vocabularies. The
// scoreboard ranks reasons by dollars, a row's dollars counted once under
// its primary reason, and adds up. Stock sources are scored after the
// rows: an unpriced one has no dollars and no rule on price, and a
// source that cannot list its rows is unavailable. Every answer names the
// files it read.
func TestAcceptance(t *testing.T) {
	tr := acceptanceTranslator(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	req := contract.AcceptanceRequest{
		Rows:         acceptanceRows(),
		Vocabularies: map[string]string{"part_code": "listing", "interchange": "interchange"},
		Now:          now,
	}
	a, err := tr.Acceptance(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	checkArithmetic(t, a)
	if got := []string{a.Profiles[0].Name, a.Profiles[1].Name}; !slices.Equal(got, []string{"marketplace", "receiver"}) {
		t.Errorf("profiles %q; want every loaded one, by name", got)
	}
	for _, c := range []struct {
		row                         int
		profile, verdict, reasons   string
		undecided, dollars, notCarr string
	}{
		{0, "marketplace", "accepted", "", "", "129.50", "oe_number"},
		{0, "receiver", "accepted", "", "", "129.50", ""},
		{1, "marketplace", "dropped", "placeholder-price no-side", "", "0.00", ""},
		{1, "receiver", "dropped", "unmapped-part", "", "99999.00", ""},
		{2, "marketplace", "dropped", "no-vin-or-interchange unmapped-category", "no-side:no-part-type unmapped-model:no-field", "12.00", ""},
		{2, "receiver", "dropped", "no-interchange", "unmapped-part:no-field", "12.00", ""},
		{3, "marketplace", "accepted", "", "", "45.00", ""},
		{4, "marketplace", "dropped", "no-price", "", "0.00", ""},
		{5, "marketplace", "dropped", "unmapped-category", "", "20.00", ""},
		{5, "receiver", "accepted", "", "", "20.00", ""},
	} {
		v := verdictOf(a, c.row, c.profile)
		d, _ := json.Marshal(v.Dollars)
		if v.Verdict != c.verdict || hits(v.Reasons) != c.reasons || hits(v.Undecided) != c.undecided || string(d) != c.dollars || strings.Join(v.NotCarried, " ") != c.notCarr {
			t.Errorf("row %d for %s: %s, reasons %q, undecided %q, $%s, not carried %q; want %s, %q, %q, $%s, %q",
				c.row, c.profile, v.Verdict, hits(v.Reasons), hits(v.Undecided), d, v.NotCarried, c.verdict, c.reasons, c.undecided, c.dollars, c.notCarr)
		}
	}
	if r := a.Rows[4]; len(r.Problems) != 1 || r.Problems[0].Pointer != "/price" || r.Fields["price"] != "abc" {
		t.Errorf("row 4: problems %+v, fields %v; want the price reported, as given", r.Problems, r.Fields)
	}
	names, _ := json.Marshal([]any{verdictOf(a, 0, "marketplace").Vehicle, verdictOf(a, 0, "marketplace").Part, verdictOf(a, 0, "receiver").Part})
	if want := `[{"entries":[{"make":"Dodge","model":"Other"},{"make":"Dodge","model":"Ram 1500"},{"make":"Dodge","model":"Ram 1500 4x4"}]},{"entries":[{"category":"Fenders"}]},{"spine":[{"spine":"parts","id":"fender-lf","name":"Fender, Left Front"}]}]`; string(names) != want {
		t.Errorf("row 0's names %s; want %s", names, want)
	}
	market := a.Profiles[0]
	scoreboard := func(p contract.AcceptanceProfile) string {
		var out []string
		for _, r := range p.Reasons {
			out = append(out, fmt.Sprintf("%s %d $%d also %d", r.Reason, r.Parts, *r.Dollars, r.Also.Parts))
		}
		return fmt.Sprintf("%+v $%+v [%s]", p.Parts, *p.Dollars, strings.Join(out, ", "))
	}
	if got, want := scoreboard(market), "{Total:6 Accepted:2 Dropped:4 Unknown:0} ${Total:20650 Accepted:17450 Dropped:3200 Unknown:0} [unmapped-category 1 $2000 also 1, no-vin-or-interchange 1 $1200 also 0, no-price 1 $0 also 0, placeholder-price 1 $0 also 0, no-side 0 $0 also 1]"; got != want {
		t.Errorf("the marketplace's scoreboard\n%s\nwant\n%s", got, want)
	}
	if got, want := scoreboard(a.Profiles[1]), "{Total:6 Accepted:4 Dropped:2 Unknown:0} ${Total:10020550 Accepted:19450 Dropped:10001100 Unknown:0} [unmapped-part 1 $9999900 also 0, no-interchange 1 $1200 also 0]"; got != want {
		t.Errorf("the receiver's scoreboard\n%s\nwant\n%s", got, want)
	}
	if nc := market.NotCarried; len(nc) != 1 || nc[0].Field != "oe_number" || nc[0].Parts != 1 {
		t.Errorf("not carried %+v; want the OE number of one accepted row", nc)
	}
	var files []string
	for _, f := range a.Vocabularies {
		files = append(files, f.Name+" "+f.Version)
	}
	if want := []string{"fleet 2026.11", "interchange 2026.12", "listing 2026.11", "marketplace 2026.12", "parts 2026.11", "receiver 1"}; !slices.Equal(files, want) {
		t.Errorf("vocabularies %q; want %q", files, want)
	}
	if a.DataMonth == "" || a.DecoderVersion == "" || !a.Now.Equal(now) || a.Profiles[1].Vocabularies.Vehicles != (contract.FileVersion{Name: "vpic", Version: a.DataMonth}) {
		t.Errorf("data month %q, decoder %q, now %v, receiver speaks %+v", a.DataMonth, a.DecoderVersion, a.Now, a.Profiles[1].Vocabularies)
	}

	// Paged, the scoreboards stay whole; the pages cover the rows once.
	req.Limit = contract.Value[int32](4)
	first, err := tr.Acceptance(ctx, req)
	if err != nil || len(first.Rows) != 4 || first.Next == "" || !reflect.DeepEqual(first.Profiles, a.Profiles) {
		t.Fatalf("a page of 4: %d rows, next %q, %v; want 4, a next and the whole scoreboards", len(first.Rows), first.Next, err)
	}
	req.After = first.Next
	second, err := tr.Acceptance(ctx, req)
	if err != nil || len(second.Rows) != 2 || second.Next != "" || second.Rows[0].Row != 4 || !reflect.DeepEqual(second.Profiles, a.Profiles) {
		t.Errorf("the page after: %+v, %v; want rows 4 and 5, no next", second.Rows, err)
	}
	req.After, req.Limit = "", contract.Value[int32](0)
	if s, err := tr.Acceptance(ctx, req); err != nil || len(s.Rows) != 0 || s.Next != "" || !reflect.DeepEqual(s.Profiles, a.Profiles) {
		t.Errorf("limit 0: %d rows, next %q, %v; want the scoreboards alone", len(s.Rows), s.Next, err)
	}

	// Stock: the priced shelf beside the unpriced yard, after the rows.
	req = contract.AcceptanceRequest{Rows: acceptanceRows()[:1], Stock: []string{"shelf-stock", "yard-order"}, Profiles: []string{"marketplace"}, Vocabularies: req.Vocabularies, Now: now}
	s, err := tr.Acceptance(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	checkArithmetic(t, s)
	var srcs []string
	for _, src := range s.Sources {
		srcs = append(srcs, fmt.Sprintf("%s %s %s priced=%t rows=%d %s", src.Kind, src.Name, src.Version, src.Priced, src.Rows, src.Status))
	}
	if want := []string{"rows   priced=true rows=1 available", "file shelf-stock 2026.11.01 priced=true rows=5 available", "file yard-order 2026.11.01 priced=false rows=2 available"}; !slices.Equal(srcs, want) {
		t.Errorf("sources %q; want %q", srcs, want)
	}
	yard := s.Profiles[0].Sources[2]
	if yard.Dollars != nil || !slices.Equal(yard.NotScored, []string{"no-price", "placeholder-price"}) || s.Profiles[0].Sources[1].Dollars == nil {
		t.Errorf("the unpriced yard: %+v; want no dollars, its price rules not scored, and the shelf's dollars", yard)
	}
	for _, r := range s.Rows[1:] {
		v := r.Verdicts[0]
		if r.Source == "yard-order" && (v.Dollars != nil || strings.Contains(hits(v.Reasons), "price")) {
			t.Errorf("yard row %s: %+v; want no dollars and no price rule", r.ID, v)
		}
		if r.Source == "shelf-stock" && r.ID == "S-1" && (r.Fields["side"] != "left" || r.Fields["price"] != "129.5" || r.Fields["stock_number"] != "A100") {
			t.Errorf("shelf row S-1's fields %v; want its side, price and stock number", r.Fields)
		}
	}

	// A connector cannot list its rows yet: unavailable, the rest scored.
	addStock(tr, failing{name: "live-shelf", holds: stock.Shelf})
	s, err = tr.Acceptance(ctx, contract.AcceptanceRequest{Rows: acceptanceRows()[:1], Stock: []string{"live-shelf"}, Now: now})
	if src := s.Sources[1]; err != nil || src.Status != contract.StockUnavailable || src.Reason != contract.AcceptanceCannotList || src.Rows != 0 || s.Total != 1 {
		t.Errorf("a connector: %+v, %v; want it unavailable, the rows scored", s.Sources, err)
	}

	// An empty batch is zero totals; an unknown name a refusal.
	e, err := tr.Acceptance(ctx, contract.AcceptanceRequest{Rows: []contract.AcceptanceRow{}, Now: now})
	if err != nil || e.Total != 0 || e.Profiles[0].Parts != (contract.AcceptanceCounts{}) || *e.Profiles[0].Dollars != (contract.AcceptanceDollars{}) {
		t.Errorf("an empty batch: %+v, %v; want zero totals", e, err)
	}
	for _, c := range []struct {
		req     contract.AcceptanceRequest
		pointer string
	}{
		{contract.AcceptanceRequest{}, ""},
		{contract.AcceptanceRequest{Rows: []contract.AcceptanceRow{}, Profiles: []string{"marketplace", "nobody"}}, "/profiles/1"},
		{contract.AcceptanceRequest{Rows: []contract.AcceptanceRow{}, Profiles: []string{"fleet"}}, "/profiles/0"},
		{contract.AcceptanceRequest{Stock: []string{"nowhere"}}, "/stock/0"},
		{contract.AcceptanceRequest{Rows: []contract.AcceptanceRow{}, Vocabularies: map[string]string{"part_code": "fleet"}}, "/vocabularies/part_code"},
		{contract.AcceptanceRequest{Rows: []contract.AcceptanceRow{}, Vocabularies: map[string]string{"part_code": "nothing"}}, "/vocabularies/part_code"},
		{contract.AcceptanceRequest{Rows: []contract.AcceptanceRow{{Fields: map[string]string{"color": "red"}}}}, "/rows/0/color"},
		{contract.AcceptanceRequest{Rows: []contract.AcceptanceRow{}, After: "nope"}, "/after"},
	} {
		if _, err := tr.Acceptance(ctx, c.req); err == nil || contract.AsProblem(err).Type != contract.InvalidRequest || contract.AsProblem(err).Pointer != c.pointer {
			t.Errorf("%+v: %v; want an invalid request at %q", c.req, err, c.pointer)
		}
	}
}
