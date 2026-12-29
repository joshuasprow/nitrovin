package ui

import (
	"bytes"
	"context"
	"encoding/csv"
	"html"
	"io"
	"log"
	"net/http"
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

// TestUnreadPartnerAccepting (#488): a partner whose part list is on
// another spine still reads the inventory when no unmapped-part rule
// stops it: with one rule, required price, it accepts most of the Demo
// Yard, and has a row among the partners' figures like any other, and
// its rule's reason is one of the yard's, never under Can't read this
// inventory.
func TestUnreadPartnerAccepting(t *testing.T) {
	d := embedded(t)
	dir := t.TempDir()
	for _, name := range []string{"demo-other-parts.jsonl", "demo-other-part-types.jsonl"} {
		b, err := os.ReadFile(filepath.Join("testdata", "otherspine", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	profile := `{"format":1,"kind":"profile","name":"demo-aa-other-spine","version":"2026.12-demo","note":"demo: an invented receiver on another spine, test only","vehicles":{"name":"demo-interchange-vehicles","version":"2026.12-demo"},"parts":{"name":"demo-other-parts","version":"2026.12-demo"}}
{"rule":"required","field":"price","reason":"no-price","fix":"Give the part a list price."}
`
	if err := os.WriteFile(filepath.Join(dir, "demo-aa-other-spine.jsonl"), []byte(profile), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := vocab.Open(demoDir, seedDir, dir)
	if err != nil {
		t.Fatal(err)
	}
	files = slices.DeleteFunc(files, func(f *vocab.File) bool { return f.Kind == vocab.KindCatalog || f.Kind == vocab.KindStock })
	tr, err := nitrovin.NewTranslator(d, files...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	h := New(served{tr}, log.New(io.Discard, "", 0))
	body := get(t, h, "/inventory?demo=demo-yard")
	if strings.Contains(body, `class="unread"`) {
		t.Error("a partner that accepts parts is under Can't read this inventory")
	}
	rows := heldOf(body)
	i := slices.IndexFunc(rows, func(r heldRow) bool { return r.name == "demo-aa-other-spine" })
	if i < 0 {
		t.Fatalf("the partner that accepts parts has no row in the partners' figures: %+v", rows)
	}
	if r := rows[i]; r.total != 2000 || r.held == 0 || r.held > r.total/2 || r.ours != r.held {
		t.Errorf("the partner that accepts parts: %+v; want most of the 2,000 accepted, the rest waiting on the yard's prices", r)
	}
	// Its one rule's reason is the yard's, and counts it.
	reasons := reasonsOf(body)
	j := slices.IndexFunc(reasons, func(r pageReason) bool { return r.fix == "Give the part a list price." && r.theirs == "" })
	if j < 0 {
		t.Fatalf("no reason in the yard's records for a part with no price: %+v", reasons)
	}
	if open := openReasonOf(get(t, h, reasons[j].href)); !strings.Contains(open, `<li><span class="code">demo-aa-other-spine</span> `) {
		t.Errorf("the partner that accepts parts is not among those its rule's reason is for\n%.1500s", open)
	}
}

// TestFixFirstByRule (#488): Fix first tells the yard's fixes from the
// partner's by the rule's kind, never its words: receiver's unmapped-part
// fix names no list it keeps ("onto the part spine"), and is still the
// partner's. A fix shared by several partners is one, by its rule's kind
// and field, whatever words each partner uses for it; its parts and
// dollars are those of the parts any of them holds back, each once.
func TestFixFirstByRule(t *testing.T) {
	files, err := vocab.Open("../../testdata/vocab", "../../testdata/vocab/profile", "../../testdata/vocab/acceptance")
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nitrovin.NewTranslator(embedded(t), files...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	row := func(kv ...string) contract.AcceptanceRow {
		r := contract.AcceptanceRow{Fields: map[string]string{}}
		for i := 0; i < len(kv); i += 2 {
			r.Fields[kv[i]] = kv[i+1]
		}
		return r
	}
	a, err := tr.Acceptance(context.Background(), contract.AcceptanceRequest{Rows: []contract.AcceptanceRow{
		row("stock_number", "A1", "vin", "1D7RV1GT5AS123456", "part_code", "Fenders", "interchange", "IC-900", "price", "129.50", "side", "left"),
		row("stock_number", "A2", "part_code", "Mystery Box", "price", "12"),
	}, Vocabularies: map[string]string{"part_code": "listing", "interchange": "interchange"}})
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(a.Profiles))
	for i := range ids {
		ids[i] = "p" + string(rune('0'+i))
	}
	unknown := unknownTally{}
	for _, r := range a.Rows {
		unknown.add(r)
	}
	v := newFixFirst(a.Profiles, ids, unknown)
	if v == nil {
		t.Fatal("no fix-first list")
	}
	side := map[string]string{}
	for _, f := range v.Yard {
		side[f.Fix] = "yard"
	}
	for _, p := range v.Partner {
		for _, f := range p.Fixes {
			side[p.Name+": "+f.Fix] = "partner"
		}
	}
	if side["receiver: Map the interchange number onto the part spine."] != "partner" {
		t.Errorf("receiver's unmapped-part fix is not the partner's: %v", side)
	}
	if side["Look up the part's interchange number."] != "yard" {
		t.Errorf("receiver's required interchange is not the yard's: %v", side)
	}

	// Three partners saying one fix in different words, each holding
	// back other parts for it: three parts in all, each counted once.
	dollars := func(d contract.Dollars) *contract.Dollars { return &d }
	words := map[string]string{"a": "Grade the part.", "b": "Give the part a grade.", "c": "Grade the part."}
	p := func(name string, parts int, d contract.Dollars) contract.AcceptanceProfile {
		return contract.AcceptanceProfile{Name: name, Reasons: []contract.AcceptanceReason{{Reason: "no-grade", Rule: "required", Field: "grade", Fix: words[name], Parts: parts, Dollars: dollars(d)}}}
	}
	held := unknownTally{}
	for _, r := range []struct {
		price contract.Dollars
		drops string
	}{{10000, "ab"}, {5000, "a"}, {2500, "bc"}, {700, ""}} {
		var row contract.AcceptanceRowResult
		for _, name := range []string{"a", "b", "c"} {
			v := contract.AcceptanceVerdict{Profile: name, Verdict: contract.VerdictAccepted, Dollars: dollars(r.price)}
			if strings.Contains(r.drops, name) {
				v.Verdict, v.Reasons = contract.VerdictDropped, []contract.AcceptanceRuleHit{{Reason: "no-grade", Field: "grade", Fix: words[name]}}
			}
			row.Verdicts = append(row.Verdicts, v)
		}
		held.add(row)
	}
	shared := newFixFirst([]contract.AcceptanceProfile{p("a", 2, 15000), p("b", 2, 12500), p("c", 1, 2500)}, []string{"p0", "p1", "p2"}, held)
	if len(shared.Yard) != 1 {
		t.Fatalf("%d fixes; want the three partners' one", len(shared.Yard))
	}
	if f := shared.Yard[0]; f.parts != 3 || f.Parts != "3" || f.dollars != 17500 || f.Dollars != "$175" || f.Fix != "Grade the part." || len(f.Partners) != 3 {
		t.Errorf("the shared fix: %d parts (%q), %d cents (%q), %q, %d partners; want 3, $175, each part once, the most partners' words, 3", f.parts, f.Parts, f.dollars, f.Dollars, f.Fix, len(f.Partners))
	}
}

// TestReasonOneFigure (#546): a reason has one figure, the parts held
// back for it, each counted once across the partners. Over an inventory
// where two partners hold back different parts for one reason (each two
// of its three), the list of reasons, Held back in the open reason, Its
// parts there and the page of all its parts read the same count, and the
// dollars beside it are the list price of those parts, each once; each
// partner's own count and dollars stay under For. The page of all its
// parts explains no second figure.
func TestReasonOneFigure(t *testing.T) {
	d := embedded(t)
	dir := t.TempDir()
	write := func(name string, lines ...string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Each partner asks for a field of its own before the grade, so a
	// part with no grade is under another reason at one of them.
	const grade = `{"rule":"required","field":"grade","reason":"no-grade","fix":"Grade the part."}`
	write("first-grader.jsonl",
		`{"format":1,"kind":"profile","name":"first-grader","version":"1","note":"synthetic: an invented partner","vehicles":{"name":"vpic"},"parts":{"name":"demo-part-types"}}`,
		`{"rule":"required","field":"side","reason":"no-side","fix":"Say which side the part is from."}`, grade)
	write("second-grader.jsonl",
		`{"format":1,"kind":"profile","name":"second-grader","version":"1","note":"synthetic: an invented partner","vehicles":{"name":"vpic"},"parts":{"name":"demo-part-types"}}`,
		`{"rule":"required","field":"interchange","reason":"no-interchange","fix":"Add the interchange number."}`, grade)
	part := func(stock, fields string) string {
		return `{"id":"` + stock + `","location":"lot","part":{"spine":"demo-part-types","id":"alternator"},"vehicle":{"make":"Ford","model":"F150"},"year":2016,"fields":{"stock_number":"` + stock + `","part_code":"DEMO-ALT",` + fields + `}}`
	}
	write("graded.jsonl",
		`{"format":1,"kind":"stock","name":"graded","version":"1","source":"shelf","as_of":"2026-12-01","catalog":"demo-catalog","acceptance_vehicle":"catalog","fields":["stock_number","part_code","interchange","grade","price","side"]}`,
		part("G-1", `"price":"100.00","side":"left","interchange":"DEMO-10001"`),
		part("G-2", `"price":"30.00","interchange":"DEMO-10002"`),
		part("G-3", `"price":"50.00","side":"left"`),
		part("G-4", `"price":"7.00","side":"left","interchange":"DEMO-10004","grade":"A"`))
	files, err := vocab.Open(demoDir, dir)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nitrovin.NewTranslator(d, files...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	h := New(served{tr}, log.New(io.Discard, "", 0))

	body := get(t, h, "/inventory?source=graded&score=1")
	var reason pageReason
	for _, r := range reasonsOf(body) {
		if r.fix == "Grade the part." {
			reason = r
		}
	}
	if reason.id == "" {
		t.Fatalf("the scored inventory lists no reason Grade the part.: %+v", reasonsOf(body))
	}
	open := openReasonOf(get(t, h, reason.href))
	all := regexp.MustCompile(`<p class="fx-all"><a href="([^"]+)">`).FindStringSubmatch(open)
	if all == nil {
		t.Fatalf("the open reason links no page of all its parts\n%.1500s", open)
	}
	list := get(t, h, html.UnescapeString(all[1]))
	for _, c := range []struct{ what, in, re, want string }{
		{"the list of reasons", strconv.Itoa(reason.parts) + " · " + reason.dollars, `^(.*)$`, "3 · $180"},
		{"Held back, in the open reason", open, `<dt>Held back</dt><dd><strong>([\d,]+)</strong> parts · ([^<]*)</dd>`, "3 · $180"},
		{"Its parts, in the open reason", open, `<h3>Its parts <span class="count">([\d,]+)</span></h3>`, "3"},
		{"the link to all its parts", open, `<p class="fx-all"><a href="[^"]+">All ([\d,]+) parts</a></p>`, "3"},
		{"Its parts, on the page of them all", list, `<h2 id="fl-parts">Its parts <span class="count">([\d,]+)</span></h2>`, "3"},
		{"first-grader's own, under For", open, `<li><span class="code">first-grader</span> ([^<]*)</li>`, "2, $150"},
		{"second-grader's own, under For", open, `<li><span class="code">second-grader</span> ([^<]*)</li>`, "2, $130"},
		{"first-grader's own, on the page of them all", list, `<li><span class="code">first-grader</span>: ([^<]*)</li>`, "2 parts, $150 at list price"},
	} {
		m := regexp.MustCompile(c.re).FindStringSubmatch(c.in)
		if m == nil {
			t.Errorf("%s: no figure\n%.1500s", c.what, c.in)
			continue
		}
		if got := strings.Join(m[1:], " · "); got != c.want {
			t.Errorf("%s reads %q; want %q, each part once across the partners", c.what, got, c.want)
		}
	}
	if n := len(partsOf(list)); n != 3 {
		t.Errorf("the page of all its parts lists %d; want 3", n)
	}
	if strings.Contains(list, "any one partner") || strings.Contains(list, "once across") {
		t.Errorf("the page of all its parts still explains two figures\n%.1500s", list)
	}
	// The partners' table is each partner's own: both hold back three.
	for _, r := range heldOf(body) {
		if r.held != 3 || r.total != 4 || r.ours != 3 || r.theirs != 0 {
			t.Errorf("%s's row: %+v; want 3 held back of 4, all waiting on the yard's records", r.name, r)
		}
	}
}

// TestFixFirstPlain (#502): a blank field gets one fix, said plainly,
// wherever a part's fix is said; Fix first counts the parts a partner
// can't tell yet under it, ranks by the dollars a fix unlocks, and the
// page opens its parts by name, with a link to the page of them all.
func TestFixFirstPlain(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, false)
	ds, err := h.theDemoSearch()
	if err != nil {
		t.Fatal(err)
	}
	ff := ds.first
	var vin, code *firstFix
	for i := range ff.Yard {
		switch ff.Yard[i].Fix {
		case "Add the VIN.":
			vin = &ff.Yard[i]
		case "Give it a part code.":
			code = &ff.Yard[i]
		}
		if i > 0 && ff.Yard[i].dollars > ff.Yard[i-1].dollars {
			t.Errorf("Fix first's %q ($%d) stands below %q ($%d): want the most dollars first", ff.Yard[i].Fix, ff.Yard[i].dollars/100, ff.Yard[i-1].Fix, ff.Yard[i-1].dollars/100)
		}
	}
	// The 17 parts with no VIN demo-aces-shaped tells apart only by a
	// decode, and those with no part code, are the yard's to fix.
	if vin == nil || !vin.Unknown || vin.parts != 17 || len(vin.Partners) != 1 || vin.Partners[0].Name != "demo-aces-shaped" {
		t.Errorf("Add the VIN.: %+v; want the 17 parts demo-aces-shaped can't tell yet", vin)
	}
	if code == nil || !code.Unknown || len(code.Partners) != 2 {
		t.Errorf("Give it a part code.: %+v; want the parts two partners can't tell yet", code)
	}
	for _, p := range ff.Partner {
		for _, f := range p.Fixes {
			if strings.Contains(f.Fix, "Add or correct") {
				t.Errorf("%s: %q, a yard's fix and a partner's in one", p.Name, f.Fix)
			}
		}
	}

	body := get(t, h, "/inventory?demo=demo-yard")
	ours := 0
	for _, r := range reasonsOf(body) {
		if r.theirs != "" {
			continue
		}
		ours++
		for _, s := range []string{"to check", "typo", "Add or correct"} {
			if strings.Contains(r.fix, s) {
				t.Errorf("the yard's own reason %q says %q", r.fix, s)
			}
		}
	}
	if ours != len(ff.Yard) {
		t.Errorf("the page lists %d reasons in the yard's records; want Fix first's %d", ours, len(ff.Yard))
	}
	// Open, it names its first parts, and links the page of them all.
	if !strings.HasPrefix(vin.ID, "ff-vin-") {
		t.Fatalf("Add the VIN.'s id: %q", vin.ID)
	}
	open := openReasonOf(get(t, h, "/inventory?demo=demo-yard&reason="+vin.ID))
	if !strings.Contains(open, `<p class="fx-all"><a href="/inventory?demo=demo-yard&amp;fix=`+vin.ID+`">All 17 parts</a></p>`) {
		t.Errorf("Add the VIN., open, links no page of its parts\n%.1500s", open)
	}
	parts := partsOf(open)
	if len(parts) != fixPageParts || !slices.ContainsFunc(parts, func(p pagePart) bool {
		return p.name == "Starter Motor · 2017 Ford F-150" && p.stock == "DEMO-24083-01"
	}) {
		t.Errorf("Add the VIN., open, lists %d parts: %+v; want its first %d by name, the starter among them", len(parts), parts, fixPageParts)
	}
	list := get(t, h, "/inventory?demo=demo-yard&fix="+vin.ID)
	if listed := partsOf(list); len(listed) != 17 || listed[0].name != "Starter Motor · 2017 Ford F-150" || !strings.Contains(list, `<p class="back"><a href="/inventory?demo=demo-yard&amp;reason=`+vin.ID+`#reason">Fix first</a></p>`) {
		t.Errorf("Add the VIN.'s parts: %d listed; want its 17, the starter first, each opening its dialog, and a way back to the reason", len(listed))
	}
	if status, _, page := response(t, h, "GET", "/inventory?demo=demo-yard&fix=ff-2", nil); status != http.StatusNotFound || !strings.Contains(page, "have changed since the link was made") {
		t.Errorf("a fix Fix first no longer holds (a place in an old ranking): %d; want 404, saying so", status)
	}
	// A page far past the last is the last, never a negative one.
	if page := get(t, h, "/inventory?demo=demo-yard&fix="+vin.ID+"&page=9223372036854775807"); len(partsOf(page)) != 17 {
		t.Error("a huge page of Add the VIN.'s parts is not its last")
	}

	// A part whose VIN decodes to no vehicle (a partial one) is the
	// yard's to correct: demo-aces-shaped's fix names the VIN.
	for _, v := range ds.ix.docs {
		if v.stock != "DEMO-24092-02" {
			continue
		}
		for i, c := range ds.ix.codesOf(&v) {
			if _, fix := ds.ix.fixes.verdictOf(c); ds.ix.partners[i] == "demo-aces-shaped" && !strings.Contains(fix, "Correct the VIN") {
				t.Errorf("DEMO-24092-02, a partial VIN, for demo-aces-shaped: %q; want its fix to name the VIN", fix)
			}
		}
	}
	if page := get(t, h, "/inventory?vehicle=9A100637"); !strings.Contains(page, "Correct the VIN, or map the vehicle") {
		t.Error("a partial VIN's vehicle page does not say to correct the VIN")
	}

	// A part with no interchange number gets one fix for it, in its lane
	// and its search result alike.
	lane := get(t, h, "/inventory?demo=demo-yard&row=5")
	lane = lane[strings.Index(lane, `<section class="lanes"`):strings.Index(lane, `</main>`)]
	if n := strings.Count(lane, "interchange number"); strings.Contains(lane, "typo") || strings.Contains(lane, "to check") || !strings.Contains(lane, "Look up the part&#39;s interchange number and add it.") {
		t.Errorf("DEMO-24002-04's lanes: a blank interchange number got another fix (%d mentions)", n)
	}
	for _, v := range ds.ix.docs {
		if v.stock != "DEMO-24008-01" {
			continue
		}
		for i, c := range ds.ix.codesOf(&v) {
			if _, fix := ds.ix.fixes.verdictOf(c); ds.ix.partners[i] != "demo-interchange" && fix != "Give it a part code." {
				t.Errorf("DEMO-24008-01, no part code, for %s: %q; want Give it a part code.", ds.ix.partners[i], fix)
			}
		}
	}
}

// TestNoVINParts (#502): the parts with no VIN are each on a vehicle of
// their own, never the first part's; a search's parts with no VIN open
// exactly those.
func TestNoVINParts(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, false)
	page := get(t, h, "/inventory?vehicle=no-vin")
	if strings.Contains(page, "calls it") || !strings.Contains(page, `<span class="pveh">2017 Ford F-150</span>`) || !strings.Contains(page, `<span class="pveh">2008 Honda Odyssey</span>`) {
		t.Error("the parts with no VIN do not each name their own vehicle")
	}
	sc := searchOf(t, h)
	one := sc.search("2017 F-150 starter")
	if one.NoVINOpt == nil || one.NoVINOpt.Href != "/inventory?demo=demo-yard&row=423#part" {
		t.Errorf("2017 F-150 starter's part with no VIN: %+v; want the one part, in the lanes", one.NoVINOpt)
	}
	many := sc.search("2017 F-150")
	if many.NoVINOpt == nil || many.NoVINOpt.Href != "/inventory?vehicle=no-vin&find=2017+F-150" {
		t.Fatalf("2017 F-150's parts with no VIN: %+v; want the page of them, narrowed to the search", many.NoVINOpt)
	}
	found := get(t, h, many.NoVINOpt.Href)
	if n := strings.Count(found, `<span class="pveh">`); n != many.NoVIN || !strings.Contains(found, "The "+strconv.Itoa(many.NoVIN)+" of 69 your search") {
		t.Errorf("the page of 2017 F-150's parts with no VIN lists %d; want the %d found", n, many.NoVIN)
	}
	body := get(t, h, "/ui/yard/request?vehicle=no-vin&find=2017+F-150")
	if n := strings.Count(body, `"stock_number"`); n != many.NoVIN {
		t.Errorf("its request holds %d rows; want the %d found", n, many.NoVIN)
	}
}

// TestFixFirstVINOnly (#502): a part with a VIN and no make or model of
// its own, a file with a VIN column alone, is named by its VIN's decode
// under the reason open and on a reason's page of parts; "no vehicle
// named" is for a part with neither.
func TestFixFirstVINOnly(t *testing.T) {
	d := embedded(t)
	_, l, h := seedBrowser(t, d, newDisk())
	lines, err := csv.NewReader(bytes.NewReader(demoYardBytes(t))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var keep []int
	for i, c := range lines[0] {
		if slices.Contains([]string{"Stock #", "Part", "Part Code", "Price", "VIN"}, c) {
			keep = append(keep, i)
		}
	}
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	for _, line := range lines {
		var out []string
		for _, i := range keep {
			out = append(out, line[i])
		}
		if err := w.Write(out); err != nil {
			t.Fatal(err)
		}
	}
	w.Flush()
	if _, err := l.LoadInventory("vins.csv", b.Bytes()); err != nil {
		t.Fatal(err)
	}
	body := get(t, h, "/inventory?file=vins.csv")
	reasons := reasonsOf(body)
	if len(reasons) == 0 {
		t.Fatal("Fix first lists no reason")
	}
	named := false
	check := func(where string, parts []pagePart) {
		if len(parts) == 0 {
			t.Errorf("%s lists no part", where)
		}
		for _, p := range parts {
			named = named || p.name == "Transmission · 2015 CHEVROLET Tahoe" && p.stock == "DEMO-24001-01"
			if hasVIN := strings.Contains(p.sub, "VIN <span"); hasVIN == strings.HasSuffix(p.name, "· no vehicle named") {
				t.Errorf("%s: %q, VIN %v", where, p.name, hasVIN)
			}
		}
	}
	for _, r := range reasons {
		check(r.id+", open", partsOf(openReasonOf(get(t, h, r.href))))
		check(r.id+"'s page", partsOf(get(t, h, "/inventory?file=vins.csv&fix="+r.id)))
	}
	if !named {
		t.Error("no reason names a part with a VIN by its type and its decode")
	}
}

// heldRow is one partner's row of the page's figures (table.fx-strip):
// its held back of its total, and how many of them wait on the yard's
// records and on the partner.
type heldRow struct {
	name                      string
	held, total, ours, theirs int
}

// heldOf are the partners' rows of body's table.fx-strip, in the page's
// order; none when the page draws no such table.
func heldOf(body string) []heldRow {
	num := func(s string) int {
		n, _ := strconv.Atoi(strings.ReplaceAll(s, ",", ""))
		return n
	}
	var out []heldRow
	for _, m := range regexp.MustCompile(`<tr data-partner="([^"]+)">.*<td class="num"><strong>([\d,]+)</strong> <span class="of">of ([\d,]+)</span></td><td class="num">([\d,]+)</td><td class="num">([\d,]+)</td></tr>`).FindAllStringSubmatch(body, -1) {
		out = append(out, heldRow{m[1], num(m[2]), num(m[3]), num(m[4]), num(m[5])})
	}
	return out
}

// pageReason is one reason in the page's list (nav#reasons): its fix's
// id and words, where its link opens it, its parts and its dollars, ""
// for none, the partner that alone clears it, "" for one in the yard's
// records, and whether it is the one open.
type pageReason struct {
	id, href, fix   string
	parts           int
	dollars, theirs string
	open            bool
}

// reasonsOf are the reasons body's nav#reasons lists, in its order; none
// when the page draws no such list.
func reasonsOf(body string) []pageReason {
	_, nav, ok := strings.Cut(body, `<nav class="fx-nav" id="reasons"`)
	if !ok {
		return nil
	}
	nav, _, _ = strings.Cut(nav, "</nav>")
	var out []pageReason
	theirs := ""
	for _, m := range regexp.MustCompile(`<h3 class="code">([^<]*)</h3>|<li><a href="([^"]+)"( aria-current="true")?><span class="fx-do">([^<]*)</span><span class="fx-n"><strong>([\d,]+)</strong>(?: · ([^<]*))?</span></a></li>`).FindAllStringSubmatch(nav, -1) {
		if m[2] == "" {
			theirs = m[1]
			continue
		}
		r := pageReason{href: html.UnescapeString(m[2]), fix: html.UnescapeString(m[4]), dollars: m[6], theirs: theirs, open: m[3] != ""}
		r.parts, _ = strconv.Atoi(strings.ReplaceAll(m[5], ",", ""))
		if u, err := url.Parse(r.href); err == nil {
			r.id = u.Query().Get(reasonParam)
		}
		out = append(out, r)
	}
	return out
}

// openReasonOf is the markup of the reason body draws open
// (section#reason), "" for none.
func openReasonOf(body string) string {
	_, open, ok := strings.Cut(body, `<section class="fx-open" id="reason"`)
	if !ok {
		return ""
	}
	open, _, _ = strings.Cut(open, "</section>")
	return open
}

// pagePart is one part of an ol.fx-items: the words on its button, its
// stock number, "" for none, the line under it, and its dialog's markup.
type pagePart struct{ name, stock, sub, pop string }

// partsOf are the parts s lists as buttons that open a dialog, in its
// order.
func partsOf(s string) []pagePart {
	var out []pagePart
	for _, m := range regexp.MustCompile(`(?s)<li><button type="button" class="fx-part" popovertarget="(fp\d+)">([^<]*)</button>\n<p class="osub">(.*?)</p>.*?<div class="pop fx-pop" id="(fp\d+)" popover (.*?)\n</div></li>`).FindAllStringSubmatch(s, -1) {
		if m[1] != m[4] {
			continue
		}
		p := pagePart{name: html.UnescapeString(m[2]), sub: m[3], pop: m[5]}
		if st := regexp.MustCompile(`^<span class="code">([^<]*)</span> · `).FindStringSubmatch(m[3]); st != nil {
			p.stock = html.UnescapeString(st[1])
		}
		out = append(out, p)
	}
	return out
}

// TestHeldAddsUp (#540): each partner's held back is every part the
// acceptance does not accept for it, and its two figures, what waits on
// the yard's records and what waits on the partner, add up to it: each
// is the sum of that partner's parts under the reasons of its kind.
func TestHeldAddsUp(t *testing.T) {
	d := embedded(t)
	h, tr := seedServer(t, d, false)
	body := get(t, h, "/inventory?demo=demo-yard")
	a, err := tr.Acceptance(context.Background(), demoYardRequest(t, demoYardBytes(t)))
	if err != nil {
		t.Fatal(err)
	}
	rows := heldOf(body)
	if len(rows) != len(a.Profiles) {
		t.Fatalf("%d partners' figures: %+v; want one for each of the %d profiles", len(rows), rows, len(a.Profiles))
	}
	// What the reasons say of each partner: its own, in the list, and
	// its share of each of the yard's, in the reason open.
	ours, theirs := map[string]int{}, map[string]int{}
	for _, r := range reasonsOf(body) {
		if r.theirs != "" {
			theirs[r.theirs] += r.parts
			continue
		}
		open := openReasonOf(get(t, h, r.href))
		shares := regexp.MustCompile(`<li><span class="code">([^<]+)</span> ([\d,]+)[,<]`).FindAllStringSubmatch(open, -1)
		if len(shares) == 0 {
			t.Errorf("%s, open, says no partner it is for", r.id)
		}
		for _, m := range shares {
			n, _ := strconv.Atoi(strings.ReplaceAll(m[2], ",", ""))
			ours[m[1]] += n
		}
	}
	for _, r := range rows {
		i := slices.IndexFunc(a.Profiles, func(p contract.AcceptanceProfile) bool { return p.Name == r.name })
		if i < 0 {
			t.Errorf("%s is no profile of the acceptance", r.name)
			continue
		}
		p := a.Profiles[i].Parts
		if r.total != p.Total || r.held != p.Total-p.Accepted {
			t.Errorf("%s: held back %d of %d; the acceptance accepts %d of %d", r.name, r.held, r.total, p.Accepted, p.Total)
		}
		if r.ours+r.theirs != r.held || r.ours == 0 || r.theirs == 0 {
			t.Errorf("%s: %d wait on the yard's records and %d on the partner; want both, adding up to its %d held back", r.name, r.ours, r.theirs, r.held)
		}
		if r.ours != ours[r.name] || r.theirs != theirs[r.name] {
			t.Errorf("%s: %d wait on the yard's records and %d on the partner; the reasons count %d and %d", r.name, r.ours, r.theirs, ours[r.name], theirs[r.name])
		}
	}
}

// TestReasonsOrder (#540): the reasons in the yard's records stand the
// most parts first, whatever their dollars: a reason about the price
// itself holds parts with no dollars, and is not pushed below one with
// fewer parts.
func TestReasonsOrder(t *testing.T) {
	h, _ := seedServer(t, embedded(t), false)
	var ours []pageReason
	for _, r := range reasonsOf(get(t, h, "/inventory?demo=demo-yard")) {
		if r.theirs == "" {
			ours = append(ours, r)
		}
	}
	if len(ours) < 2 {
		t.Fatalf("%d reasons in the yard's records: %+v", len(ours), ours)
	}
	unpriced := false
	for i, r := range ours[1:] {
		if before := ours[i]; r.parts > before.parts {
			t.Errorf("%q, %d parts, stands below %q, %d parts: want the most parts first", r.fix, r.parts, before.fix, before.parts)
		} else if before.dollars == "" && r.dollars != "" && r.parts < before.parts {
			unpriced = true
		}
	}
	if !unpriced {
		t.Errorf("no reason with no dollars stands above one with fewer parts and dollars: the Demo Yard no longer tells the two orders apart\n%+v", ours)
	}
	if !ours[0].open {
		t.Errorf("with no reason asked for, %q, the largest in the yard's records, is not the one open", ours[0].fix)
	}
}

// TestReasonOpens (#540): ?reason=<id> opens that reason, one of the
// yard's or a partner's own: its link alone is the current one, its fix
// the open section's heading, said the yard's or the partner's. An id
// the page does not hold is a 404 that says so.
func TestReasonOpens(t *testing.T) {
	h, _ := seedServer(t, embedded(t), false)
	reasons := reasonsOf(get(t, h, "/inventory?demo=demo-yard"))
	last := map[bool]pageReason{}
	for _, r := range reasons {
		last[r.theirs != ""] = r
	}
	if len(last) != 2 || last[false].open {
		t.Fatalf("the Demo Yard's reasons: %+v; want the yard's and a partner's, the last of the yard's not open", reasons)
	}
	for theirs, want := range last {
		if u, err := url.Parse(want.href); err != nil || u.Path != "/inventory" || u.Fragment != reasonID || want.id == "" {
			t.Errorf("%q opens at %s; want the page, ?reason= its id, #%s", want.fix, want.href, reasonID)
		}
		body := get(t, h, "/inventory?demo=demo-yard&reason="+url.QueryEscape(want.id))
		for _, r := range reasonsOf(body) {
			if r.open != (r.id == want.id) {
				t.Errorf("?reason=%s: %s is current %v", want.id, r.id, r.open)
			}
		}
		open := openReasonOf(body)
		if !strings.Contains(open, `<h2 id="reason-h">`+html.EscapeString(want.fix)+`</h2>`) {
			t.Errorf("?reason=%s: the reason open is not %q\n%.600s", want.id, want.fix, open)
		}
		kicker, cleared := "In your records", "<dt>What to change</dt>"
		if theirs {
			kicker, cleared = "Not yours to fix", "<dt>Who clears it</dt>"
		}
		if !strings.Contains(open, `<p class="fx-kicker">`+kicker+`</p>`) || !strings.Contains(open, cleared) {
			t.Errorf("?reason=%s: not said %q, with %s\n%.900s", want.id, kicker, cleared, open)
		}
		if len(partsOf(open)) != min(want.parts, fixPageParts) {
			t.Errorf("?reason=%s lists none of its %d parts", want.id, want.parts)
		}
	}
	for _, id := range []string{"ff-nope", "ff-2", last[false].id + "x"} {
		status, _, body := response(t, h, "GET", "/inventory?demo=demo-yard&reason="+url.QueryEscape(id), nil)
		if status != http.StatusNotFound || !strings.Contains(body, "holds no reason") || strings.Contains(body, `class="fx-strip"`) {
			t.Errorf("?reason=%s: %d; want 404, saying the page holds no such reason\n%.600s", id, status, body)
		}
	}
	// An empty one asks for none: the largest of the yard's.
	if rs := reasonsOf(get(t, h, "/inventory?demo=demo-yard&reason=")); len(rs) == 0 || !rs[0].open {
		t.Error("?reason= with no id does not open the first reason")
	}
}

// TestPartDialog (#540): a part's dialog says first what to change: the
// field the reason open names, and what the part holds in it now, as the
// inventory's own row has it; a field the row leaves empty is said
// empty. The field is not said twice among the part's other fields.
func TestPartDialog(t *testing.T) {
	h, _ := seedServer(t, embedded(t), false)
	y, err := h.theYard()
	if err != nil {
		t.Fatal(err)
	}
	byStock := map[string]map[string]string{}
	for _, r := range y.rows {
		byStock[r.Fields["stock_number"]] = r.Fields
	}
	ds, err := h.theDemoSearch()
	if err != nil {
		t.Fatal(err)
	}
	empty, holds := 0, 0
	for _, r := range reasonsOf(get(t, h, "/inventory?demo=demo-yard")) {
		f := ds.first.byID(r.id)
		if r.theirs != "" || f == nil || f.field == "" {
			continue
		}
		label := fieldLabel(f.field)
		open := openReasonOf(get(t, h, r.href))
		if !strings.Contains(open, `<dt>What to change</dt><dd>The <strong>`+label+`</strong> field of each part`) {
			t.Errorf("%s, open, does not name its field, %s", r.id, label)
		}
		parts := partsOf(open)
		if len(parts) == 0 {
			t.Errorf("%s, open, lists no part", r.id)
		}
		for _, p := range parts {
			row, ok := byStock[p.stock]
			if p.stock == "" {
				// A part with no stock number is not told from another
				// by it: only that it has none is known of its row.
				if f.field != "stock_number" {
					continue
				}
				row = map[string]string{}
			} else if !ok {
				t.Errorf("%s lists %q, stock number %q, which is no row of the Demo Yard", r.id, p.name, p.stock)
				continue
			}
			want := `<div class="change"><dt>What to change</dt><dd><strong>` + label + `</strong>: it is empty now</dd></div>`
			if v := row[f.field]; v != "" {
				want = `<div class="change"><dt>What to change</dt><dd><strong>` + label + `</strong>: it holds <span class="code">` + html.EscapeString(v) + `</span> now</dd></div>`
				holds++
			} else {
				empty++
			}
			if !strings.Contains(p.pop, want) || strings.Count(p.pop, `<div class="change">`) != 1 {
				t.Errorf("%s, %s %s: its dialog lacks %s\n%s", r.id, p.name, p.stock, want, p.pop)
			}
			if f.field != "stock_number" && f.field != "vin" && strings.Contains(p.pop, `<div><dt>`+label+`</dt>`) {
				t.Errorf("%s, %s %s: its dialog says %s twice", r.id, p.name, p.stock, label)
			}
			if !strings.Contains(p.pop, `<span class="ofix">`+html.EscapeString(r.fix)+`</span>`) {
				t.Errorf("%s, %s %s: no partner's verdict in its dialog says the reason's fix", r.id, p.name, p.stock)
			}
		}
	}
	if empty == 0 || holds == 0 {
		t.Errorf("%d dialogs of an empty field, %d of one that holds a value; want both among the Demo Yard's reasons", empty, holds)
	}
}

// TestPartnerPill (#547): a part a partner drops reads After a fix only
// where every rule that drops it is the yard's own, and Waits on the
// partner where one of them wants an entry in a list the partner keeps,
// alone or beside a rule of the yard's: in the search's verdicts, in the
// part's row on its fix's page and in its dialog. The side is read from
// the acceptance answer's own rule kinds.
func TestPartnerPill(t *testing.T) {
	h, _ := seedServer(t, embedded(t), false)
	ys, err := h.theYardScore()
	if err != nil {
		t.Fatal(err)
	}
	sc := searchOf(t, h)
	kinds := map[[2]string]string{}
	for _, p := range ys.answer.Profiles {
		for _, rs := range p.Reasons {
			kinds[[2]string{p.Name, rs.Reason}] = rs.Rule
		}
	}
	cases := []struct {
		name, class, word string
		// yard and partner say whether a rule of that side drops the part.
		yard, partner bool
		found, drawn  int
	}{
		{"held back only by its own records", "wait", "After a fix", true, false, 0, 0},
		{"held back only by a partner's list", "theirs", "Waits on the partner", false, true, 0, 0},
		{"held back by both", "theirs", "Waits on the partner", true, true, 0, 0},
	}
	// want is, by stock number and partner, the case a dropped part is.
	want := map[string]map[string]int{}
	stocks := map[string]int{}
	for _, r := range ys.answer.Rows {
		stocks[r.Fields["stock_number"]]++
	}
	for _, r := range ys.answer.Rows {
		stock := r.Fields["stock_number"]
		if stock == "" || stocks[stock] > 1 {
			continue
		}
		for _, v := range r.Verdicts {
			if _, skipped := sc.skip[v.Profile]; skipped || v.Verdict != contract.VerdictDropped {
				continue
			}
			yard, partner := false, false
			for _, hit := range v.Reasons {
				if strings.HasPrefix(kinds[[2]string{v.Profile, hit.Reason}], "unmapped-") {
					partner = true
				} else {
					yard = true
				}
			}
			for i, c := range cases {
				if c.yard == yard && c.partner == partner {
					if want[stock] == nil {
						want[stock] = map[string]int{}
					}
					want[stock][v.Profile] = i
					cases[i].found++
				}
			}
		}
	}
	for i := range sc.ix.docs {
		d := &sc.ix.docs[i]
		for _, v := range sc.part(d).Verdicts {
			if i, ok := want[d.stock][v.Partner]; ok && (v.State != cases[i].class || v.Word != cases[i].word) {
				t.Errorf("%s for %s, %s: %s %q; want %s %q", d.stock, v.Partner, cases[i].name, v.State, v.Word, cases[i].class, cases[i].word)
			}
		}
	}
	// Every fix's page: each part's row and its dialog say the same pill.
	sc.first.each(func(f *firstFix) {
		for page := 1; ; page++ {
			body := get(t, h, "/inventory?demo=demo-yard&fix="+f.ID+"&page="+strconv.Itoa(page))
			items := strings.Split(body, `<li><button type="button" class="fx-part"`)[1:]
			for _, item := range items {
				m := regexp.MustCompile(`<p class="osub"><span class="code">([^<]*)</span>`).FindStringSubmatch(item)
				if m == nil {
					continue
				}
				_, row, _ := strings.Cut(item, `<ul class="sr-verdicts">`)
				row, _, _ = strings.Cut(row, `</ul>`)
				_, pop, _ := strings.Cut(item, `<ul class="fx-verdicts">`)
				pop, _, _ = strings.Cut(pop, `</ul>`)
				for partner, i := range want[html.UnescapeString(m[1])] {
					pill := `<span class="state ` + cases[i].class + `"><span class="dot" aria-hidden="true"></span>` + cases[i].word + `</span> <span class="code">` + partner + `</span>`
					if !strings.Contains(row, pill) || !strings.Contains(pop, pill) {
						t.Errorf("%s for %s, %s, under %s: its row and its dialog do not both say %q\nrow: %s\ndialog: %s", m[1], partner, cases[i].name, f.ID, cases[i].word, row, pop)
					}
					cases[i].drawn++
				}
			}
			if len(items) < fixListPage {
				break
			}
		}
	})
	for _, c := range cases {
		if c.found == 0 || c.drawn == 0 {
			t.Errorf("a part %s: %d in the Demo Yard, %d drawn on a fix's page; want some of each", c.name, c.found, c.drawn)
		}
	}
}
