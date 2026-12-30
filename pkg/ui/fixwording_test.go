package ui

import (
	"bytes"
	"html"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// TestFixFirstWording (#549): a stock source whose header has a label is
// called by it under Score it and on Score it again, as the rest of the
// page calls it, and one with none as the page's line calls it; the page
// of one reason's parts opens by saying it lists every part held back
// for the reason once; and a part's row, in the reason open and on that
// page, says its interchange number after its stock number when it has
// one, so two parts of one type from one vehicle read apart.
func TestFixFirstWording(t *testing.T) {
	d := embedded(t)
	src, err := os.ReadFile(filepath.Join(demoDir, "demo-yard-stock.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	labelled := bytes.Replace(src, []byte(`"name":"demo-yard-stock"`), []byte(`"name":"lot-stock","label":"the north lot"`), 1)
	if bytes.Equal(labelled, src) {
		t.Fatal("the demo set's yard stock has no name to replace")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lot-stock.jsonl"), labelled, 0o644); err != nil {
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
	reasons := reasonsOf(get(t, h, "/inventory?demo=demo-yard"))
	if len(reasons) == 0 {
		t.Fatal("the Demo Yard has no reason")
	}
	for _, c := range []struct {
		name, path  string
		want, never []string
	}{
		{"Score it, a labelled source", "/inventory?source=lot-stock",
			[]string{`<p class="vh" id="score-why">Reads every vehicle of the north lot once, where it is loaded.</p>`},
			[]string{"of lot-stock once"}},
		{"Score it again, a labelled source", "/inventory?source=lot-stock&score=1",
			[]string{`title="Score the north lot again"`, `<span class="vh">Score the north lot again</span>`},
			[]string{"Score lot-stock again"}},
		{"Score it again, a source with no label", "/inventory?source=demo-yard-stock&score=1",
			[]string{`title="Score stock source demo-yard-stock again"`, `<span class="vh">Score stock source demo-yard-stock again</span>`},
			[]string{"Score demo-yard-stock again"}},
		{"the page of a reason's parts", "/inventory?demo=demo-yard&fix=" + reasons[0].id,
			[]string{`<p class="flist-sum">Every part of the Demo Yard held back for this reason, each listed once.`},
			[]string{"this is the first fix for"}},
	} {
		body := get(t, h, c.path)
		for _, w := range c.want {
			if !strings.Contains(body, w) {
				t.Errorf("%s: %s lacks %s", c.name, c.path, w)
			}
		}
		for _, n := range c.never {
			if strings.Contains(body, n) {
				t.Errorf("%s: %s still says %q", c.name, c.path, n)
			}
		}
	}

	y, err := h.theYard()
	if err != nil {
		t.Fatal(err)
	}
	byStock := map[string]map[string]string{}
	for _, r := range y.rows {
		byStock[r.Fields["stock_number"]] = r.Fields
	}
	with, without := 0, 0
	for _, r := range reasons {
		for _, page := range []struct{ name, body string }{
			{"open", openReasonOf(get(t, h, r.href))},
			{"its page", get(t, h, "/inventory?demo=demo-yard&fix="+r.id)},
		} {
			parts := partsOf(page.body)
			if len(parts) == 0 {
				t.Errorf("%s, %s, lists no part", r.id, page.name)
			}
			for _, p := range parts {
				row, ok := byStock[p.stock]
				if p.stock == "" || !ok {
					continue
				}
				if n := row["interchange"]; n == "" {
					without++
					if strings.Contains(p.sub, "interchange number") {
						t.Errorf("%s, %s, %s %s has no interchange number, and its row says one: %s", r.id, page.name, p.name, p.stock, p.sub)
					}
				} else {
					with++
					if want := `<span class="code">` + html.EscapeString(p.stock) + `</span> · interchange number <span class="code">` + html.EscapeString(n) + `</span> · `; !strings.HasPrefix(p.sub, want) {
						t.Errorf("%s, %s, %s: its row is %s; want it to start %s", r.id, page.name, p.name, p.sub, want)
					}
				}
			}
		}
	}
	if with == 0 || without == 0 {
		t.Errorf("%d rows with an interchange number, %d without; want both among the Demo Yard's reasons", with, without)
	}
}
