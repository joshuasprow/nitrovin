package nitrovin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/stock"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// paged is a live source listing rows, a page of each of pages at a time,
// then failing with fail when it is set.
type paged struct {
	failing
	pages [][]stock.Row
	fail  error
}

func (s paged) List(context.Context, int) (stock.Pages, error) {
	return &pagedPages{paged: s}, nil
}

type pagedPages struct {
	paged
	next int
}

func (p *pagedPages) Next(context.Context) ([]stock.Row, stock.Meta, error) {
	if p.next == len(p.pages) {
		if p.fail != nil {
			return nil, stock.Meta{}, p.fail
		}
		return nil, stock.Meta{}, nil
	}
	p.next++
	return p.pages[p.next-1], stock.Meta{}, nil
}

func (*pagedPages) Close() {}

// TestAcceptanceLivePages: a live source's rows, read a page at a time,
// score as the same rows of a file do, and its as_of is the oldest of its
// rows' own. One whose page fails part way is unavailable with the page's
// reason and scores nothing: the answer is the one without it, but for
// its empty column.
func TestAcceptanceLivePages(t *testing.T) {
	tr := acceptanceTranslator(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var file stock.Source
	for _, src := range tr.stock.Load().sources {
		if src.Info().Name == "shelf-stock" {
			file = src
		}
	}
	all, err := file.(stock.Lister).List(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	rows, _, err := all.Next(ctx)
	if err != nil || len(rows) != 5 {
		t.Fatalf("shelf-stock's rows: %d, %v; want 5", len(rows), err)
	}
	rows[1].AsOf, rows[3].AsOf = "2026-11-03T00:00:00Z", "2026-10-30T00:00:00Z"
	timeout := &stock.Unavailable{Reason: "the query ran past its statement timeout, 1000 ms"}
	addStock(tr,
		paged{failing: failing{name: "live-whole", holds: stock.Shelf}, pages: [][]stock.Row{rows[:2], rows[2:4], rows[4:]}},
		paged{failing: failing{name: "live-partway", holds: stock.Shelf}, pages: [][]stock.Row{rows[:2], rows[2:4]}, fail: timeout})
	req := contract.AcceptanceRequest{Rows: acceptanceRows()[:2], Stock: []string{"shelf-stock"}, Profiles: []string{"marketplace", "receiver"}, Now: now}
	byFile, err := tr.Acceptance(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Stock = []string{"live-whole"}
	live, err := tr.Acceptance(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	checkArithmetic(t, live)
	if src := live.Sources[1]; src.Kind != "live" || src.Status != contract.StockAvailable || src.Rows != 5 || src.AsOf != "2026-10-30T00:00:00Z" {
		t.Errorf("the live source %+v; want available, 5 rows, as of its oldest row", src)
	}
	strip := func(a contract.Acceptance) contract.Acceptance {
		a.Sources = nil
		for i := range a.Profiles {
			a.Profiles[i].Sources = slices.Clone(a.Profiles[i].Sources)
			for j := range a.Profiles[i].Sources {
				a.Profiles[i].Sources[j].Kind, a.Profiles[i].Sources[j].Name = "", ""
			}
		}
		for i := range a.Rows {
			a.Rows[i].Source = ""
		}
		return a
	}
	if got, want := strip(live), strip(byFile); !reflect.DeepEqual(got, want) {
		t.Errorf("the live source's answer\n%+v\nwant the file's\n%+v", got, want)
	}

	rowsOnly, err := tr.Acceptance(ctx, contract.AcceptanceRequest{Rows: req.Rows, Profiles: req.Profiles, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	req.Stock = []string{"live-partway"}
	partway, err := tr.Acceptance(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	checkArithmetic(t, partway)
	if src := partway.Sources[1]; src.Status != contract.StockUnavailable || src.Reason != timeout.Reason || src.Rows != 0 || src.AsOf != "" {
		t.Errorf("the source failing part way %+v; want unavailable for the page's reason, no rows, no as_of", src)
	}
	for i, p := range partway.Profiles {
		col := p.Sources[1]
		if col.Parts != (contract.AcceptanceCounts{}) || col.Dollars == nil || *col.Dollars != (contract.AcceptanceDollars{}) {
			t.Errorf("%s's column for the failed source %+v; want it empty", p.Name, col)
		}
		p.Sources = p.Sources[:1]
		if !reflect.DeepEqual(p, rowsOnly.Profiles[i]) {
			t.Errorf("%s's scoreboard with the failed source\n%+v\nwant the rows' alone\n%+v", p.Name, p, rowsOnly.Profiles[i])
		}
	}
	if partway.Total != rowsOnly.Total || !reflect.DeepEqual(partway.Rows, rowsOnly.Rows) {
		t.Errorf("with the failed source: total %d, rows %+v; want the rows' alone, %d", partway.Total, partway.Rows, rowsOnly.Total)
	}
}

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
	if yard.Dollars != nil || !slices.Equal(yard.NotScored, []string{"no-price", "placeholder-price", "no-side", "no-vin-or-interchange", "unmapped-category", "oe-number-dropped"}) || s.Profiles[0].Sources[1].Dollars == nil {
		t.Errorf("the unpriced yard: %+v; want no dollars, its part rules not scored, and the shelf's dollars", yard)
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

	// The yard's rows sent again as rows that hold a yard, each its
	// catalog vehicle as an entry of the catalog's vehicle vocabulary,
	// score as the yard scored them: unpriced, by the rules about the
	// vehicle alone.
	var yardRows []contract.AcceptanceRow
	var yardVerdicts []contract.AcceptanceVerdict
	for _, r := range s.Rows {
		if r.Source == "yard-order" {
			f := maps.Clone(r.Fields)
			f["vehicle"] = url.Values{"make": {r.Vehicle["make"]}, "model": {r.Vehicle["model"]}}.Encode()
			f["year"] = strconv.Itoa(*r.Year)
			f["price"] = "12.00"
			yardRows = append(yardRows, contract.AcceptanceRow{Fields: f})
			yardVerdicts = append(yardVerdicts, r.Verdicts[0])
		}
	}
	vs := maps.Clone(req.Vocabularies)
	vs["vehicle"] = "catalog-models"
	again, err := tr.Acceptance(ctx, contract.AcceptanceRequest{Rows: yardRows, Holds: stock.Yard, Profiles: []string{"marketplace"}, Vocabularies: vs, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if src := again.Profiles[0].Sources[0]; again.Sources[0].Priced || src.Dollars != nil || !slices.Equal(src.NotScored, yard.NotScored) {
		t.Errorf("rows that hold a yard: %+v, %+v; want unpriced, the yard's rules not scored", again.Sources[0], src)
	}
	for i, r := range again.Rows {
		if got, want := r.Verdicts[0], yardVerdicts[i]; got.Verdict != want.Verdict || hits(got.Reasons) != hits(want.Reasons) || hits(got.Undecided) != hits(want.Undecided) {
			t.Errorf("yard row %d sent again as a yard's: %+v; the yard scored %+v", i, got, want)
		}
	}

	// A source that cannot list its rows: unavailable, the rest scored.
	addStock(tr, failing{name: "live-shelf", holds: stock.Shelf})
	s, err = tr.Acceptance(ctx, contract.AcceptanceRequest{Rows: acceptanceRows()[:1], Stock: []string{"live-shelf"}, Now: now})
	if src := s.Sources[1]; err != nil || src.Status != contract.StockUnavailable || src.Reason != contract.AcceptanceCannotList || src.Rows != 0 || s.Total != 1 {
		t.Errorf("a source with no List: %+v, %v; want it unavailable, the rows scored", s.Sources, err)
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

// TestAcceptanceReviewed: a profile's reviewed counts the accepted rows
// whose every mapping its unmapped-* rules crossed a person set (#500):
// a part list entry's onto the spine, the partner's entry's from it, and
// the partner's vehicle entry's from vPIC; a VIN's decode crosses none.
// A row crossing a derived mapping, and a row dropped, do not count; a
// mapping crossed by a rule scoped to other part types does not count
// against a row.
func TestAcceptanceReviewed(t *testing.T) {
	dir := t.TempDir()
	for name, lines := range map[string][]string{
		"rv-codes": {
			`{"format":1,"kind":"vocabulary","name":"rv-codes","version":"1","subject":"part","fields":["code"],"spine":"parts"}`,
			`{"entry":{"code":"CUR"},"mappings":[{"id":"fender-lf","origin":"curated"}]}`,
			`{"entry":{"code":"AUTO"},"mappings":[{"id":"fender-lf","origin":"derived"}]}`,
		},
		"rv-parts": {
			`{"format":1,"kind":"vocabulary","name":"rv-parts","version":"1","subject":"part","fields":["pid"],"spine":"parts"}`,
			`{"entry":{"pid":"P-1"},"mappings":[{"id":"fender-lf","origin":"curated"}]}`,
		},
		"rv-vehicles": {
			`{"format":1,"kind":"vocabulary","name":"rv-vehicles","version":"1","subject":"vehicle","fields":["make","model"]}`,
			`{"entry":{"make":"Dodge","model":"Ram"},"mappings":[{"model":1938,"origin":"derived"}]}`,
		},
		"rv-on-vpic": {
			`{"format":1,"kind":"profile","name":"rv-on-vpic","version":"1","vehicles":{"name":"vpic"},"parts":{"name":"rv-parts"}}`,
			`{"rule":"unmapped-vehicle","field":"vehicle","reason":"unmapped-vehicle","fix":"Correct the vehicle."}`,
			`{"rule":"unmapped-part","field":"part_code","reason":"unmapped-part","fix":"Map the part code in rv-parts."}`,
			`{"rule":"required","field":"price","reason":"no-price","fix":"Give the part a list price."}`,
		},
		"rv-derived": {
			`{"format":1,"kind":"profile","name":"rv-derived","version":"1","vehicles":{"name":"rv-vehicles"},"parts":{"name":"rv-parts"}}`,
			`{"rule":"unmapped-vehicle","field":"vehicle","reason":"unmapped-vehicle","fix":"Map the vehicle in rv-vehicles."}`,
			`{"rule":"unmapped-part","field":"part_code","reason":"unmapped-part","fix":"Map the part code in rv-parts."}`,
		},
		// No rule that reads a list: nothing to review.
		"rv-none": {
			`{"format":1,"kind":"profile","name":"rv-none","version":"1","vehicles":{"name":"rv-vehicles"},"parts":{"name":"rv-parts"}}`,
			`{"rule":"required","field":"price","reason":"no-price","fix":"Give the part a list price."}`,
		},
		// The same derived vehicles, read only for brake rotors: a fender
		// rests on none of them.
		"rv-scoped": {
			`{"format":1,"kind":"profile","name":"rv-scoped","version":"1","vehicles":{"name":"rv-vehicles"},"parts":{"name":"rv-parts"}}`,
			`{"rule":"unmapped-vehicle","field":"vehicle","part_types":["brake-rotor"],"reason":"unmapped-vehicle","fix":"Map the vehicle in rv-vehicles."}`,
			`{"rule":"unmapped-part","field":"part_code","reason":"unmapped-part","fix":"Map the part code in rv-parts."}`,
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
	const ram = "1D7RV1GT5AS123456"
	row := func(code, price string) contract.AcceptanceRow {
		return contract.AcceptanceRow{Fields: map[string]string{"vin": ram, "part_code": code, "price": price}}
	}
	req := contract.AcceptanceRequest{
		Rows:         []contract.AcceptanceRow{row("CUR", "10"), row("AUTO", "20"), row("NONE", "5"), row("CUR", "")},
		Profiles:     []string{"rv-on-vpic", "rv-derived", "rv-scoped", "rv-none"},
		Vocabularies: map[string]string{"part_code": "rv-codes"},
		Now:          time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
	}
	a, err := tr.Acceptance(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	checkArithmetic(t, a)
	for i, c := range []struct {
		want     string
		accepted int
	}{{`{"parts":1,"dollars":10.00}`, 2}, {`{"parts":0,"dollars":0.00}`, 3}, {`{"parts":2,"dollars":10.00}`, 3}} {
		p := a.Profiles[i]
		if b, _ := json.Marshal(p.Reviewed); string(b) != c.want || p.Parts.Accepted != c.accepted {
			t.Errorf("%s: reviewed %s of %d accepted; want %s of %d", p.Name, b, p.Parts.Accepted, c.want, c.accepted)
		}
	}
	if p := a.Profiles[3]; p.Reviewed != nil || p.Parts.Accepted != 3 {
		t.Errorf("%s, with no rule that reads a list: reviewed %+v of %d accepted; want none", p.Name, p.Reviewed, p.Parts.Accepted)
	}
	req.Unpriced = true
	if a, err = tr.Acceptance(context.Background(), req); err != nil || a.Profiles[0].Reviewed == nil || *a.Profiles[0].Reviewed != (contract.AcceptanceReviewed{Parts: 2}) {
		t.Errorf("unpriced: reviewed %+v, %v; want 2 parts, no dollars", a.Profiles[0].Reviewed, err)
	}
}

// TestAcceptanceVehicle: a row names its vehicle without a VIN, as an
// entry of the request's vehicle vocabulary with an optional year (#452).
// A row with a VIN scores as it does without its vehicle, which the VIN
// wins over; one with its vehicle and year alone reaches the entries the
// VIN of that vehicle does; one without its year reaches every year the
// entry maps to, and with it the year narrows; a vehicle the vocabulary
// does not hold, a malformed one and a year that is no model year are the
// row's problems. A vehicle that reaches the profile's vocabulary only
// through qualifiers, which no decode checks, is undecided, as is a
// vehicle with no vehicle vocabulary named.
func TestAcceptanceVehicle(t *testing.T) {
	dir := t.TempDir()
	for name, lines := range map[string][]string{
		"probe-bv": {
			`{"format":1,"kind":"vocabulary","name":"probe-bv","version":"1","subject":"vehicle","fields":["base_vehicle_id"]}`,
			`{"entry":{"base_vehicle_id":"BV-2010"},"mappings":[{"model":1938,"first":2010,"last":2010}]}`,
			`{"entry":{"base_vehicle_id":"BV-2014"},"mappings":[{"model":13620,"first":2014,"last":2014}]}`,
			`{"entry":{"base_vehicle_id":"BV-1850-4X4"},"mappings":[{"model":1850,"qualifiers":{"15":[2]}}]}`,
		},
		"probe-years": {
			`{"format":1,"kind":"profile","name":"probe-years","version":"1","vehicles":{"name":"probe-bv"},"parts":{"name":"listing"}}`,
			`{"rule":"unmapped-vehicle","field":"vehicle","reason":"unmapped-vehicle","fix":"Map the vehicle's year in probe-bv."}`,
		},
		"probe-yard": {
			`{"format":1,"kind":"profile","name":"probe-yard","version":"1","vehicles":{"name":"yard-vehicles"},"parts":{"name":"listing"}}`,
			`{"rule":"unmapped-vehicle","field":"vehicle","reason":"unmapped-vehicle","fix":"Map the vehicle in yard-vehicles."}`,
		},
		// A second yard's vehicles: one on two models whose years overlap,
		// one on a model for every year and another for some, and one
		// whose mapping has a qualifier.
		"probe-yv": {
			`{"format":1,"kind":"vocabulary","name":"probe-yv","version":"1","subject":"vehicle","fields":["make","model"]}`,
			`{"entry":{"make":"DODGE","model":"RAM"},"mappings":[{"model":1801,"first":2005,"last":2012},{"model":1850,"first":2010,"last":2015}]}`,
			`{"entry":{"make":"DODGE","model":"RAM ALL"},"mappings":[{"model":1801},{"model":1850,"first":2010,"last":2015}]}`,
			`{"entry":{"make":"DODGE","model":"RAM 4X4"},"mappings":[{"model":1938,"qualifiers":{"15":[2]}}]}`,
			`{"entry":{"make":"DODGE","model":"RAM 2WD"},"mappings":[{"model":1938}]}`,
		},
		// A partner listing a Silverado for 2005 to 2009 alone, and a Ram
		// for every year, by plain mappings.
		"probe-tv": {
			`{"format":1,"kind":"vocabulary","name":"probe-tv","version":"1","subject":"vehicle","fields":["make","model"]}`,
			`{"entry":{"make":"Chevrolet","model":"Silverado early"},"mappings":[{"model":1850,"first":2005,"last":2009}]}`,
			`{"entry":{"make":"Dodge","model":"Ram"},"mappings":[{"model":1938}]}`,
		},
		"probe-span": {
			`{"format":1,"kind":"profile","name":"probe-span","version":"1","vehicles":{"name":"probe-tv"},"parts":{"name":"listing"}}`,
			`{"rule":"unmapped-vehicle","field":"vehicle","reason":"unmapped-vehicle","fix":"Map the vehicle in probe-tv."}`,
		},
		"probe-own": {
			`{"format":1,"kind":"profile","name":"probe-own","version":"1","vehicles":{"name":"probe-yv"},"parts":{"name":"listing"}}`,
			`{"rule":"unmapped-vehicle","field":"vehicle","reason":"unmapped-vehicle","fix":"Map the vehicle in probe-yv."}`,
		},
		"probe-vpic": {
			`{"format":1,"kind":"profile","name":"probe-vpic","version":"1","vehicles":{"name":"vpic"},"parts":{"name":"listing"}}`,
			`{"rule":"unmapped-vehicle","field":"vehicle","reason":"unmapped-vehicle","fix":"Correct the vehicle."}`,
		},
	} {
		if err := os.WriteFile(filepath.Join(dir, name+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := vocab.Open("../../testdata/vocab", "../../testdata/vocab/profile", "../../testdata/vocab/acceptance", dir)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := NewTranslator(embeddedDecoder(t), files...)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	const ram, silverado, dodge = "1D7RV1GT5AS123456", "1GCVKREC6EZ123456", "make=DODGE&model=RAM+1500"
	row := func(fields ...string) contract.AcceptanceRow {
		r := contract.AcceptanceRow{Fields: map[string]string{"part_code": "Fenders", "interchange": "IC-100", "price": "10", "side": "left"}}
		for i := 0; i < len(fields); i += 2 {
			r.Fields[fields[i]] = fields[i+1]
		}
		return r
	}
	rows := []contract.AcceptanceRow{
		row("vin", ram),                       // 0: a 2010 Ram by its VIN
		row("vehicle", dodge, "year", "2010"), // 1: the same by its make, model and year
		row("vin", ram, "vehicle", "make=STUDEBAKER&model=LARK", "year", "1962"), // 2: the VIN wins
		row("vehicle", dodge), // 3: every year it maps to
		row("vehicle", "model=RAM 1500&make=dodge", "year", "2014"), // 4: fields in any order, matched as the vocabulary matches
		row("vehicle", "make=FORD&model=MODEL+T"),                   // 5: an entry the vocabulary lacks
		row("vehicle", "DODGE RAM 1500"),                            // 6: no field named
		row("vehicle", "make=DODGE&model=RAM+1500&model=1500"),      // 7: a field twice
		row("vehicle", "make=DODGE"),                                // 8: a field left out
		row("vehicle", dodge, "year", "10"),                         // 9: no model year
		row("vehicle", "make=STUDEBAKER&model=LARK"),                // 10: listed, not placed
		row("vehicle", "make=CHEVROLET&model=SILVERADO"),            // 11: a qualifier no decode checks
		row("vin", silverado),                                       // 12: the same by its VIN
		row("vehicle", dodge, "year", "2011"),                       // 13: a year probe-bv lacks
	}
	req := contract.AcceptanceRequest{Rows: rows, Profiles: []string{"marketplace", "probe-years", "probe-yard", "receiver"}, Vocabularies: map[string]string{"part_code": "listing", "interchange": "interchange", "vehicle": "yard-vehicles"}, Now: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	a, err := tr.Acceptance(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	checkArithmetic(t, a)
	names := func(row int, profile string) string {
		b, _ := json.Marshal(verdictOf(a, row, profile).Vehicle)
		return string(b)
	}
	verdict := func(row int, profile string) string {
		v := verdictOf(a, row, profile)
		return strings.Join(strings.Fields(v.Verdict+" "+hits(v.Reasons)+" "+hits(v.Undecided)), " ")
	}
	// A VIN scores as it does without a vehicle; its vehicle and year
	// alone reach what the VIN does.
	without := req
	without.Rows = []contract.AcceptanceRow{row("vin", ram)}
	alone, err := tr.Acceptance(context.Background(), without)
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range alone.Profiles {
		b0, _ := json.Marshal(alone.Rows[0].Verdicts[i])
		for _, r := range []int{0, 2} {
			if b, _ := json.Marshal(verdictOf(a, r, p.Name)); string(b) != string(b0) {
				t.Errorf("row %d for %s: %s; want the VIN's alone, %s", r, p.Name, b, b0)
			}
		}
		if p.Name == "probe-yard" {
			continue // the VIN reaches yard-vehicles' entry only through vPIC
		}
		if got, want := names(1, p.Name), names(0, p.Name); got != want || verdict(1, p.Name) != verdict(0, p.Name) {
			t.Errorf("by make, model and year for %s: %s, %s; want the VIN's %s, %s", p.Name, verdict(1, p.Name), got, verdict(0, p.Name), want)
		}
	}
	for _, c := range []struct {
		row           int
		profile, want string
		vehicle       string
	}{
		{1, "marketplace", "accepted", `{"entries":[{"make":"Dodge","model":"Other"},{"make":"Dodge","model":"Ram 1500"},{"make":"Dodge","model":"Ram 1500 4x4"}]}`},
		{1, "probe-years", "accepted", `{"entries":[{"base_vehicle_id":"BV-2010"}]}`},
		{1, "probe-yard", "accepted", `{"entries":[{"make":"DODGE","model":"RAM 1500"}]}`},
		{3, "marketplace", "accepted", `{"entries":[{"make":"Dodge","model":"Other"},{"make":"Dodge","model":"Ram 1500"},{"make":"Dodge","model":"Ram 1500 4x4"},{"make":"Ram","model":"Other"}]}`},
		{3, "probe-years", "accepted", `{"entries":[{"base_vehicle_id":"BV-2010"},{"base_vehicle_id":"BV-2014"}]}`},
		{4, "probe-years", "accepted", `{"entries":[{"base_vehicle_id":"BV-2014"}]}`},
		{5, "marketplace", "dropped unmapped-model", `{}`},
		{6, "marketplace", "unknown unmapped-model:no-field", `{}`},
		{9, "probe-years", "accepted", `{"entries":[{"base_vehicle_id":"BV-2010"},{"base_vehicle_id":"BV-2014"}]}`},
		{10, "marketplace", "dropped unmapped-model", `{}`},
		{10, "probe-yard", "dropped unmapped-vehicle", `{}`},
		{11, "probe-years", "unknown unmapped-vehicle:no-decode", `{"entries":[{"base_vehicle_id":"BV-1850-4X4"}]}`},
		{11, "marketplace", "accepted", `{"entries":[{"make":"Chevy","model":"Silverado"}]}`},
		{13, "probe-years", "dropped unmapped-vehicle", `{}`},
	} {
		if got, vehicle := verdict(c.row, c.profile), names(c.row, c.profile); got != c.want || vehicle != c.vehicle {
			t.Errorf("row %d for %s: %s, %s; want %s, %s", c.row, c.profile, got, vehicle, c.want, c.vehicle)
		}
	}
	if got, want := names(11, "marketplace"), names(12, "marketplace"); got != want {
		t.Errorf("a Silverado by its make and model reaches %s; its VIN %s", got, want)
	}
	for _, c := range []struct {
		row             int
		pointer, detail string
	}{
		{5, "/vehicle", `vehicle vocabulary "yard-vehicles" has no entry "make=FORD&model=MODEL+T"`},
		{6, "/vehicle", `vehicle "DODGE RAM 1500" names no field: vehicle vocabulary "yard-vehicles"'s entries are named make=…&model=…`},
		{7, "/vehicle", "names model twice"},
		{8, "/vehicle", "names no model"},
		{9, "/year", `year "10" is not a model year of four digits, such as 2015`},
	} {
		p := a.Rows[c.row].Problems
		if len(p) != 1 || p[0].Pointer != c.pointer || !strings.Contains(p[0].Detail, c.detail) {
			t.Errorf("row %d's problems %+v; want one at %s, %q", c.row, p, c.pointer, c.detail)
		}
	}
	for _, r := range []int{0, 1, 2, 3, 4, 10, 11, 13} {
		if p := a.Rows[r].Problems; len(p) != 0 {
			t.Errorf("row %d's problems %+v; want none", r, p)
		}
	}

	// Without a year, an entry reaches a model only in the years it maps
	// to it, whether another of its mappings has no years or overlaps:
	// a partner listing the Silverado for 2005 to 2009 alone takes no
	// RAM, whose Silverado is 2010 to 2015. A route is decided only when
	// the row's entry and the partner's both map it without a qualifier,
	// the partner's own vocabulary and vPIC among them.
	second, err := tr.Acceptance(context.Background(), contract.AcceptanceRequest{
		Rows: []contract.AcceptanceRow{
			row("vehicle", "make=DODGE&model=RAM"),                 // 0
			row("vehicle", "make=DODGE&model=RAM+ALL"),             // 1
			row("vehicle", "make=DODGE&model=RAM+4X4"),             // 2: a qualifier on the row's own entry
			row("vehicle", "make=DODGE&model=RAM+2WD"),             // 3: none
			row("vehicle", "make=DODGE&model=RAM", "year", "2007"), // 4
		},
		Profiles:     []string{"probe-own", "probe-span", "probe-vpic"},
		Vocabularies: map[string]string{"part_code": "listing", "vehicle": "probe-yv"},
		Now:          req.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	a = second
	for _, c := range []struct {
		row           int
		profile, want string
	}{
		{0, "probe-span", "dropped unmapped-vehicle"},
		{1, "probe-span", "dropped unmapped-vehicle"},
		{4, "probe-span", "dropped unmapped-vehicle"},
		{2, "probe-span", "unknown unmapped-vehicle:no-decode"},
		{3, "probe-span", "accepted"},
		{2, "probe-own", "unknown unmapped-vehicle:no-decode"},
		{3, "probe-own", "accepted"},
		{2, "probe-vpic", "unknown unmapped-vehicle:no-decode"},
		{3, "probe-vpic", "accepted"},
		{0, "probe-vpic", "accepted"},
	} {
		if got := verdict(c.row, c.profile); got != c.want {
			t.Errorf("probe-yv row %d for %s: %s, %s; want %s", c.row, c.profile, got, names(c.row, c.profile), c.want)
		}
	}

	// Without a vehicle vocabulary, a vehicle is undecided, never a problem.
	req.Vocabularies = map[string]string{"part_code": "listing"}
	req.Rows = rows[1:2]
	b, err := tr.Acceptance(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if v := b.Rows[0].Verdicts[0]; v.Profile != "marketplace" || hits(v.Undecided) != "unmapped-model:no-route" || len(b.Rows[0].Problems) != 0 {
		t.Errorf("a vehicle with no vehicle vocabulary: %+v, problems %+v; want unmapped-model undecided, no-route", v, b.Rows[0].Problems)
	}
	for _, c := range []struct {
		name    string
		pointer string
	}{{"listing", "/vocabularies/vehicle"}, {"nothing", "/vocabularies/vehicle"}} {
		req.Vocabularies = map[string]string{"vehicle": c.name}
		if _, err := tr.Acceptance(context.Background(), req); err == nil || contract.AsProblem(err).Pointer != c.pointer {
			t.Errorf("vehicle vocabulary %q: %v; want a refusal at %s", c.name, err, c.pointer)
		}
	}
}

// TestAcceptanceEach: Each hands every row's result, in the answer's
// order, in one pass that keeps none: the same results a page holds, and
// the same scoreboard, with no rows in the answer and no next page. An
// error Each returns stops the scoring with it.
func TestAcceptanceEach(t *testing.T) {
	tr := acceptanceTranslator(t)
	ctx := context.Background()
	req := contract.AcceptanceRequest{
		Rows:         acceptanceRows(),
		Vocabularies: map[string]string{"part_code": "listing", "interchange": "interchange"},
		Now:          time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
	}
	paged, err := tr.Acceptance(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	var each []contract.AcceptanceRowResult
	req.Limit = contract.Value(int32(1))
	req.Each = func(r contract.AcceptanceRowResult) error {
		each = append(each, r)
		return nil
	}
	a, err := tr.Acceptance(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(each)
	want, _ := json.Marshal(paged.Rows)
	if !bytes.Equal(got, want) {
		t.Errorf("Each's rows\n%s\nwant the page's\n%s", got, want)
	}
	gp, _ := json.Marshal(a.Profiles)
	wp, _ := json.Marshal(paged.Profiles)
	if !bytes.Equal(gp, wp) || len(a.Rows) != 0 || a.Next != "" || a.Total != paged.Total {
		t.Errorf("with Each: %d rows, next %q, total %d; want none, none and %d, the same scoreboard", len(a.Rows), a.Next, a.Total, paged.Total)
	}
	stop := errors.New("stop")
	req.Each = func(contract.AcceptanceRowResult) error { return stop }
	if _, err := tr.Acceptance(ctx, req); !errors.Is(err, stop) {
		t.Errorf("Each's error: %v; want it back", err)
	}
}

// TestAcceptanceDecodesEachVINOnce: an acceptance decodes each distinct
// VIN once, however many rows on however many pages carry it, through
// Decode and through DecodeBatch (#472), and a row answers the same on
// every page: the inline rows repeated over three pages, two VINs among
// them, are two decodes, and each row's verdicts are its first copy's.
func TestAcceptanceDecodesEachVINOnce(t *testing.T) {
	tr := acceptanceTranslator(t)
	base := acceptanceRows()
	var rows []contract.AcceptanceRow
	for i := range 2*contract.MaxBatch + len(base) {
		rows = append(rows, base[i%len(base)])
	}
	vins := map[string]bool{}
	for _, r := range base {
		if v := r.Fields["vin"]; v != "" {
			vins[v] = true
		}
	}
	for _, batch := range []bool{false, true} {
		f := tr.fitter()
		decode := f.Decode
		decoded := map[string]int{}
		f.Decode = func(vin string, year contract.Null[int32], now time.Time) (contract.VINDecode, error) {
			decoded[vin]++
			return decode(vin, year, now)
		}
		if batch {
			one := f.Decode
			f.DecodeBatch = func(vins []string, now time.Time) ([]contract.VINDecode, error) {
				out := make([]contract.VINDecode, len(vins))
				for i, vin := range vins {
					var err error
					if out[i], err = one(vin, contract.Null[int32]{}, now); err != nil {
						return nil, err
					}
				}
				return out, nil
			}
		}
		var got []string
		_, err := f.Acceptance(context.Background(), contract.AcceptanceRequest{
			Rows: rows, Profiles: []string{"marketplace", "receiver"},
			Vocabularies: map[string]string{"part_code": "listing", "interchange": "interchange"},
			Now:          time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
			Each: func(r contract.AcceptanceRowResult) error {
				b, err := json.Marshal(r.Verdicts)
				got = append(got, string(b))
				return err
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(decoded) != len(vins) {
			t.Errorf("batch %t: decoded %v; want each of %d VINs", batch, decoded, len(vins))
		}
		for vin, n := range decoded {
			if n != 1 {
				t.Errorf("batch %t: %s decoded %d times over %d rows; want once", batch, vin, n, len(rows))
			}
		}
		if len(got) != len(rows) {
			t.Fatalf("batch %t: %d rows scored; want %d", batch, len(got), len(rows))
		}
		for i := len(base); i < len(got); i++ {
			if got[i] != got[i%len(base)] {
				t.Errorf("batch %t: row %d's verdicts %s; want row %d's, the same row's: %s", batch, i, got[i], i%len(base), got[i%len(base)])
				break
			}
		}
	}
}

// TestQualifierElementsTranslateAlike: a decode cut to its make, model,
// model year and the values of the set's qualifier elements
// (vocab.Set.QualifierElements) translates as the whole decode does, from
// the VIN and as the context of every vocabulary entry: what an
// acceptance keeps of a VIN for the rest of its request (#474).
func TestQualifierElementsTranslateAlike(t *testing.T) {
	tr := acceptanceTranslator(t)
	set := tr.core.Set
	elements := set.QualifierElements()
	if len(elements) == 0 {
		t.Fatal("testdata/vocab's qualifiers name no element")
	}
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, vin := range []string{"1D7RV1GT5AS123456", "1GCVKREC6EZ123456", "1FTEW1EG7FFA12345"} {
		d, err := tr.core.Decode(vin, contract.Null[int32]{}, now)
		if err != nil {
			t.Fatal(err)
		}
		items := make([]vocab.Item, len(d.Items))
		for i, it := range d.Items {
			items[i] = vocab.Item{ElementID: it.ElementID, Value: it.Value.V, AttributeID: it.AttributeID.V}
		}
		whole := vocab.NewDecoded(set.Month(), items)
		cut := &vocab.Decoded{Make: whole.Make, Model: whole.Model, ModelYear: whole.ModelYear, Values: map[int32][]vocab.Value{}}
		for _, el := range elements {
			if vs, ok := whole.Values[el]; ok {
				cut.Values[el] = vs
			}
		}
		if len(cut.Values) == len(whole.Values) {
			t.Fatalf("%s: the cut decode keeps all %d elements; want fewer", vin, len(whole.Values))
		}
		same := func(q vocab.Query, what string) {
			t.Helper()
			q.Decoded = whole
			want, err := set.Translate(q)
			if err != nil {
				t.Fatal(err)
			}
			q.Decoded = cut
			got, err := set.Translate(q)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s %s by the cut decode:\n%+v\nwant the whole decode's:\n%+v", vin, what, got, want)
			}
		}
		for _, f := range set.Files() {
			if f.Kind != vocab.KindVocabulary {
				continue
			}
			if f.Subject == vocab.SubjectVehicle {
				same(vocab.Query{From: vocab.From{VIN: true}, To: []string{f.Name}}, "to "+f.Name)
			}
			for i := range f.Entries {
				same(vocab.Query{From: vocab.From{Vocabulary: f.Name, Entry: f.FieldsOf(&f.Entries[i])}}, fmt.Sprintf("from %s line %d", f.Name, f.Entries[i].Line))
			}
		}
	}
}

// unpricedPaged is a paged source that declares its rows carry no price.
type unpricedPaged struct{ paged }

func (s unpricedPaged) Info() stock.Info {
	i := s.paged.Info()
	i.Unpriced = true
	return i
}

// TestAcceptanceYard: a yard source's rows are vehicles, judged by a
// profile's vehicle rules alone (#460), the rest listed as not scored,
// and a yard source is unpriced. Under a profile with grade, price, side
// and part-type rules, a yard row whose vehicle maps is accepted, one
// whose vehicle does not is dropped by unmapped-vehicle alone, and one
// without a stock number by the rule requiring it; the same rows from a
// shelf are judged by every rule, as before.
func TestAcceptanceYard(t *testing.T) {
	dir := t.TempDir()
	for name, lines := range map[string][]string{
		"probe-tv": {
			`{"format":1,"kind":"vocabulary","name":"probe-tv","version":"1","subject":"vehicle","fields":["make","model"]}`,
			`{"entry":{"make":"Chevrolet","model":"Silverado early"},"mappings":[{"model":1850,"first":2005,"last":2009}]}`,
			`{"entry":{"make":"Dodge","model":"Ram"},"mappings":[{"model":1938}]}`,
		},
		"probe-parts": {
			`{"format":1,"kind":"profile","name":"probe-parts","version":"1","vehicles":{"name":"probe-tv"},"parts":{"name":"listing"}}`,
			`{"rule":"required","field":"grade","reason":"no-grade","fix":"Grade the part."}`,
			`{"rule":"required","field":"price","reason":"no-price","fix":"Give the part a list price."}`,
			`{"rule":"placeholder","field":"price","values":["99999"],"reason":"placeholder-price","fix":"Replace the placeholder price."}`,
			`{"rule":"required","field":"side","part_types":["fender-lf","fender-rf"],"reason":"no-side","fix":"Say which side the fender is from."}`,
			`{"rule":"required","field":"stock_number","reason":"no-stock-number","fix":"Give the stock number."}`,
			`{"rule":"one-of","fields":["vin","vehicle"],"field":"vin","reason":"no-vehicle","fix":"Give the vehicle's VIN or its vehicle."}`,
			`{"rule":"unmapped-vehicle","field":"vin","reason":"unmapped-vehicle","fix":"Map the vehicle in probe-tv."}`,
			`{"rule":"unmapped-part","field":"part_code","reason":"unmapped-category","fix":"Map the part code."}`,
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
	t.Cleanup(tr.Close)
	const ram, silverado = "1D7RV1GT5AS123456", "1GCVKREC6EZ123456"
	rows := []stock.Row{
		{ID: "V-1", VIN: ram, Fields: json.RawMessage(`{"stock_number":"A1","price":129.5}`)},
		{ID: "V-2", VIN: silverado, Fields: json.RawMessage(`{"stock_number":"A2"}`)},
		{ID: "V-3", VIN: ram},
	}
	addStock(tr,
		paged{failing: failing{name: "yard", holds: stock.Yard}, pages: [][]stock.Row{rows}},
		unpricedPaged{paged{failing: failing{name: "unpriced-yard", holds: stock.Yard}, pages: [][]stock.Row{rows}}},
		paged{failing: failing{name: "shelf", holds: stock.Shelf}, pages: [][]stock.Row{rows}})
	a, err := tr.Acceptance(context.Background(), contract.AcceptanceRequest{Stock: []string{"yard", "unpriced-yard", "shelf"}, Profiles: []string{"probe-parts"}, Vocabularies: map[string]string{"part_code": "listing"}, Now: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	checkArithmetic(t, a)
	var got []string
	for _, r := range a.Rows {
		v := r.Verdicts[0]
		got = append(got, strings.Join(strings.Fields(r.Source+" "+r.ID+" "+v.Verdict+" "+hits(v.Reasons)+" "+hits(v.Undecided)), " "))
		if r.Source != "shelf" && v.Dollars != nil {
			t.Errorf("yard row %s counts dollars %v; want none", r.ID, *v.Dollars)
		}
	}
	var want []string
	for _, src := range []string{"yard", "unpriced-yard"} {
		want = append(want, src+" V-1 accepted", src+" V-2 dropped unmapped-vehicle", src+" V-3 dropped no-stock-number")
	}
	want = append(want,
		"shelf V-1 dropped no-grade no-side:no-part-type unmapped-category:no-field",
		"shelf V-2 dropped no-grade no-price unmapped-vehicle no-side:no-part-type unmapped-category:no-field",
		"shelf V-3 dropped no-grade no-price no-stock-number no-side:no-part-type unmapped-category:no-field",
	)
	if !slices.Equal(got, want) {
		t.Errorf("verdicts\n%q\nwant\n%q", got, want)
	}
	skipped := []string{"no-grade", "no-price", "placeholder-price", "no-side", "unmapped-category"}
	p := a.Profiles[0]
	for i, name := range []string{"yard", "unpriced-yard"} {
		if src, ps := a.Sources[i], p.Sources[i]; src.Priced || ps.Dollars != nil || !slices.Equal(ps.NotScored, skipped) {
			t.Errorf("%s: priced %t, dollars %v, not scored %q; want unpriced, no dollars, not scored %q", name, src.Priced, ps.Dollars, ps.NotScored, skipped)
		}
	}
	// The shelf's V-1 is its one priced row: a yard's price adds nothing.
	if ps := p.Sources[2]; ps.NotScored != nil || ps.Dollars == nil || p.Dollars == nil || p.Dollars.Total != 12950 || ps.Dollars.Total != 12950 {
		t.Errorf("shelf: %+v, dollars %+v; want every rule scored and 129.50, the shelf's alone", ps, p.Dollars)
	}
}

// TestAcceptanceByVIN: a shelf whose header says acceptance_vehicle vin
// (testdata/vocab/stock/vin) is judged by its rows' VINs and vehicle
// fields alone, never by the catalog vehicle a part is filed under
// (#466). Beside the same rows from a header without the member, and
// from one saying catalog: its row with neither is unknown on
// unmapped-vehicle, no-field, where the others accept it by its catalog
// vehicle; its rows with a VIN or a vehicle field get every profile's
// verdict they do there; the header saying catalog answers as the one
// without the member, byte for byte; and a fit lists every row of the
// three alike, by its catalog vehicle.
func TestAcceptanceByVIN(t *testing.T) {
	filed, err := os.ReadFile("../../testdata/vocab/stock/vin/shelf-filed.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	header, rows, _ := strings.Cut(string(filed), "\n")
	if !strings.Contains(header, `,"acceptance_vehicle":"vin"`) {
		t.Fatalf("testdata/vocab/stock/vin/shelf-filed.jsonl's header %s says no acceptance_vehicle vin", header)
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		"shelf-catalog":  strings.Replace(strings.Replace(header, `,"acceptance_vehicle":"vin"`, "", 1), "shelf-filed", "shelf-catalog", 1) + "\n" + rows,
		"shelf-explicit": strings.Replace(strings.Replace(header, `"vin"`, `"catalog"`, 1), "shelf-filed", "shelf-explicit", 1) + "\n" + rows,
		"probe-vehicle": strings.Join([]string{
			`{"format":1,"kind":"profile","name":"probe-vehicle","version":"1","vehicles":{"name":"fleet"},"parts":{"name":"listing"}}`,
			`{"rule":"unmapped-vehicle","field":"vin","reason":"unmapped-model","fix":"Map the vehicle in fleet."}`,
		}, "\n") + "\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name+".jsonl"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := vocab.Open("../../testdata/vocab", "../../testdata/vocab/fitment", "../../testdata/vocab/profile", "../../testdata/vocab/acceptance",
		"../../testdata/vocab/stock/vin", dir)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := NewTranslator(embeddedDecoder(t), files...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)

	sources := []string{"shelf-filed", "shelf-catalog", "shelf-explicit"}
	a, err := tr.Acceptance(context.Background(), contract.AcceptanceRequest{Stock: sources, Profiles: []string{"probe-vehicle", "marketplace"},
		Vocabularies: map[string]string{"part_code": "listing", "interchange": "interchange", "vehicle": "yard-vehicles"}, Now: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	checkArithmetic(t, a)
	verdicts := map[string]string{} // by source and id
	for _, r := range a.Rows {
		b, err := json.Marshal(r.Verdicts)
		if err != nil {
			t.Fatal(err)
		}
		verdicts[r.Source+" "+r.ID] = string(b)
		if v := r.Verdicts[0]; r.ID == "F-1" {
			got := strings.Join(strings.Fields(v.Verdict+" "+hits(v.Reasons)+" "+hits(v.Undecided)), " ")
			want := "accepted"
			if r.Source == "shelf-filed" {
				want = "unknown unmapped-model:no-field"
			}
			if got != want {
				t.Errorf("%s F-1, no VIN, filed under a 2010 Ram: %s; want %s", r.Source, got, want)
			}
		}
	}
	if len(verdicts) != 9 {
		t.Fatalf("%d rows scored; want the 3 of each of %q", len(verdicts), sources)
	}
	for _, id := range []string{"F-1", "F-2", "F-3"} {
		if got, want := verdicts["shelf-explicit "+id], verdicts["shelf-catalog "+id]; got != want {
			t.Errorf("%s under acceptance_vehicle catalog: %s\nwant what it is without the member: %s", id, got, want)
		}
	}
	for _, id := range []string{"F-2", "F-3"} { // a VIN; a vehicle field
		if got, want := verdicts["shelf-filed "+id], verdicts["shelf-catalog "+id]; got != want {
			t.Errorf("%s under acceptance_vehicle vin: %s\nwant what it is by its catalog vehicle: %s", id, got, want)
		}
	}

	f, err := fit(t, tr, `{"from":{"vocabulary":"catalog-models","entry":{"make":"Dodge","model":"Ram 1500"}},"model_year":2010,"part":{"vocabulary":"part-codes","entry":{"code":"MIR"}},"stock":["shelf"]}`)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"F-1", "F-2", "F-3"} {
		if n := strings.Count(string(b), `"id":"`+id+`","location"`); n != len(sources) {
			t.Errorf("a fit lists %s %d times; want once from each of %q, by its catalog vehicle", id, n, sources)
		}
	}
}

// TestAcceptanceRuleAndStockVehicle (#488): each reason names its rule's
// kind, which tells a fix in the yard's own records from one in a list
// the partner keeps; and a stock row carries the catalog vehicle and year
// it was judged by, which no field of its own holds.
func TestAcceptanceRuleAndStockVehicle(t *testing.T) {
	tr := acceptanceTranslator(t)
	a, err := tr.Acceptance(context.Background(), contract.AcceptanceRequest{Rows: acceptanceRows(), Stock: []string{"yard-order"}, Limit: contract.Value(int32(0)), Each: func(contract.AcceptanceRowResult) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, p := range a.Profiles {
		for _, r := range append(slices.Clone(p.Reasons), p.Undecided...) {
			kinds[p.Name+" "+r.Reason] = r.Rule
		}
	}
	for k, want := range map[string]string{
		"receiver no-interchange":           "required",
		"receiver unmapped-part":            "unmapped-part",
		"marketplace placeholder-price":     "placeholder",
		"marketplace no-vin-or-interchange": "one-of",
	} {
		if kinds[k] != want {
			t.Errorf("%s: rule %q; want %q (all: %v)", k, kinds[k], want, kinds)
		}
	}
	page, err := tr.Acceptance(context.Background(), contract.AcceptanceRequest{Rows: acceptanceRows(), Stock: []string{"yard-order"}})
	if err != nil {
		t.Fatal(err)
	}
	var stock, own int
	for _, r := range page.Rows {
		switch {
		case r.Source == "":
			own++
			if r.Vehicle != nil || r.Year != nil {
				t.Errorf("the request's own row %d carries vehicle %v, year %v", r.Row, r.Vehicle, r.Year)
			}
		case r.ID == "V-1":
			stock++
			if r.Vehicle["make"] != "Dodge" || r.Vehicle["model"] != "Ram 1500" || r.Year == nil || *r.Year != 2011 || r.Fields["year"] != "" {
				t.Errorf("yard-order V-1: vehicle %v, year %v, fields %v; want Dodge Ram 1500, 2011, outside its fields", r.Vehicle, r.Year, r.Fields)
			}
		}
	}
	if stock != 1 || own == 0 {
		t.Errorf("%d rows of V-1 and %d of the request's own; want both", stock, own)
	}
}
