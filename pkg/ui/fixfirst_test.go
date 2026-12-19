package ui

import (
	"context"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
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
// Yard, and is a card like any other, in Fix first and the vehicles,
// never under Can't read this inventory.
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
	body := get(t, h, "/?demo=demo-yard")
	if strings.Contains(body, `class="unread"`) {
		t.Error("a partner that accepts parts is under Can't read this inventory")
	}
	if !strings.Contains(body, `class="code">demo-aa-other-spine</h3>`) {
		t.Error("the partner that accepts parts has no card")
	}
	first := body[strings.Index(body, `id="fix-first"`):strings.Index(body, `<div class="cards">`)]
	if !strings.Contains(first, `demo-aa-other-spine `) {
		t.Error("the partner that accepts parts is not in Fix first")
	}
	if !strings.Contains(body, `<li data-partner="demo-aa-other-spine">`+"\n"+`<span class="pos"`) {
		t.Error("the partner that accepts parts has no vehicle row")
	}
}

// TestFixFirstByRule (#488): Fix first tells the yard's fixes from the
// partner's by the rule's kind, never its words: receiver's unmapped-part
// fix names no list it keeps ("onto the part spine"), and is still the
// partner's. A fix shared by several partners is one, by its rule's kind
// and field, whatever words each partner uses for it; its parts and
// dollars are each the most for any one partner.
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

	// Two partners saying one fix in different words, with different
	// parts and dollars.
	dollars := func(d contract.Dollars) *contract.Dollars { return &d }
	p := func(name string, parts int, d contract.Dollars, fix string) contract.AcceptanceProfile {
		return contract.AcceptanceProfile{Name: name, Reasons: []contract.AcceptanceReason{{Reason: "no-price", Rule: "required", Field: "price", Fix: fix, Parts: parts, Dollars: dollars(d)}}}
	}
	shared := newFixFirst([]contract.AcceptanceProfile{
		p("a", 10, 10000, "Give the part a list price."),
		p("b", 5, 90000, "Price the part."),
		p("c", 3, 100, "Give the part a list price."),
	}, []string{"p0", "p1", "p2"}, nil)
	if len(shared.Yard) != 1 {
		t.Fatalf("%d fixes; want the three partners' one", len(shared.Yard))
	}
	if f := shared.Yard[0]; f.parts != 10 || f.dollars != 90000 || f.Fix != "Give the part a list price." || len(f.Partners) != 3 {
		t.Errorf("the shared fix: %d parts, %d cents, %q, %d partners; want 10, 90000, the most partners' words, 3", f.parts, f.dollars, f.Fix, len(f.Partners))
	}
}

// TestFixFirstPlain (#502): a blank field gets one fix, said plainly,
// wherever a part's fix is said; Fix first counts the parts a partner
// can't tell yet under it, ranks by the dollars a fix unlocks, and opens
// its parts by name, its count the page of them all.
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

	body := get(t, h, "/?demo=demo-yard")
	first := body[strings.Index(body, `id="fix-first"`):strings.Index(body, `<div class="cards">`)]
	for _, s := range []string{"to check", "typo", "Add or correct"} {
		if strings.Contains(first[:strings.Index(first, "Only the partner")], s) {
			t.Errorf("the yard's own fixes say %q", s)
		}
	}
	// Its count opens the page of its parts; its examples, by name, open
	// in the lanes.
	if !strings.Contains(first, `<a href="/?demo=demo-yard&amp;fix=`+vin.ID+`"><strong>17</strong> parts`) {
		t.Error("Add the VIN.'s count opens no page of its parts")
	}
	if !strings.Contains(first, `>Starter Motor · 2017 Ford F-150 · DEMO-24083-01</a>`) {
		t.Error("Add the VIN. names no example part by name")
	}
	if strings.Contains(first, `data-card=`) {
		t.Error("a Fix first row still leads back to a card's sentence")
	}
	list := get(t, h, "/?demo=demo-yard&fix="+vin.ID)
	if n := strings.Count(list, `<p class="osub">`); n != 17 || !strings.Contains(list, "Starter Motor · 2017 Ford F-150") || !strings.Contains(list, `href="/?demo=demo-yard&amp;row=423#part"`) {
		t.Errorf("Add the VIN.'s parts: %d listed; want its 17, the starter among them, each opening in the lanes", n)
	}
	if status, _, _ := response(t, h, "GET", "/?demo=demo-yard&fix=ff-99", nil); status != http.StatusNotFound {
		t.Errorf("a fix Fix first does not hold: %d; want 404", status)
	}

	// A part with no interchange number gets one fix for it, in its lane
	// and its search result alike.
	lane := get(t, h, "/?demo=demo-yard&row=5")
	lane = lane[:strings.Index(lane, `id="fix-first"`)]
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
	page := get(t, h, "/?vehicle=no-vin")
	if strings.Contains(page, "calls it") || !strings.Contains(page, `<span class="pveh">2017 Ford F-150</span>`) || !strings.Contains(page, `<span class="pveh">2008 Honda Odyssey</span>`) {
		t.Error("the parts with no VIN do not each name their own vehicle")
	}
	sc := searchOf(t, h)
	one := sc.search("2017 F-150 starter")
	if one.NoVINOpt == nil || one.NoVINOpt.Href != "/?demo=demo-yard&row=423#part" {
		t.Errorf("2017 F-150 starter's part with no VIN: %+v; want the one part, in the lanes", one.NoVINOpt)
	}
	many := sc.search("2017 F-150")
	if many.NoVINOpt == nil || many.NoVINOpt.Href != "/?vehicle=no-vin&find=2017+F-150" {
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
