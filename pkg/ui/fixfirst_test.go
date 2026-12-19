package ui

import (
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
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
	first := body[strings.Index(body, `id="fix-first"`):]
	first = first[:strings.Index(first, `</section>`)]
	if !strings.Contains(first, `<span class="code">demo-aa-other-spine</span>`) {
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
	v := newFixFirst(a.Profiles, ids)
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
	}, []string{"p0", "p1", "p2"})
	if len(shared.Yard) != 1 {
		t.Fatalf("%d fixes; want the three partners' one", len(shared.Yard))
	}
	if f := shared.Yard[0]; f.parts != 10 || f.dollars != 90000 || f.Fix != "Give the part a list price." || len(f.Partners) != 3 {
		t.Errorf("the shared fix: %d parts, %d cents, %q, %d partners; want 10, 90000, the most partners' words, 3", f.parts, f.dollars, f.Fix, len(f.Partners))
	}
}
