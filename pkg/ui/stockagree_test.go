package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// partsYardServer serves the seed with parts-yard, a yard source whose
// header declares part_code: the Demo Yard's parts with a VIN, each a row
// of its own.
func partsYardServer(t *testing.T) *Handler {
	t.Helper()
	d := embedded(t)
	seed, _ := seedServer(t, d, false)
	y, err := seed.theYard()
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	b.WriteString(`{"format":1,"kind":"stock","name":"parts-yard","version":"1","source":"yard","as_of":"2026-12-01","fields":["stock_number","vin","part_code","interchange","grade","price"]}` + "\n")
	n := 0
	for _, g := range y.groups {
		if len(g.VIN) != 17 {
			continue
		}
		for _, i := range g.Rows {
			if n == 80 {
				break
			}
			f := map[string]string{"stock_number": fmt.Sprintf("PY-%04d", n), "vin": g.VIN}
			for _, k := range []string{"part_code", "interchange", "grade", "price"} {
				if s := y.rows[i].Fields[k]; s != "" {
					f[k] = s
				}
			}
			line, err := json.Marshal(map[string]any{"id": f["stock_number"], "location": "demo-north", "vin": g.VIN, "fields": f})
			if err != nil {
				t.Fatal(err)
			}
			b.Write(append(line, '\n'))
			n++
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "parts-yard.jsonl"), b.Bytes(), 0o644); err != nil {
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
	return New(served{tr}, log.New(io.Discard, "", 0))
}

// TestStockRowsAgree: every figure the page draws of a stock source's
// row says what the source's own score says of it. For each row and each
// partner, the verdict and first fix of /v1/acceptance over the source
// (the truth) are those its card counts (the score kept), those its
// vehicle's request answers (the vehicle's page and its { }), and those
// its lane says when the row opens in the lanes: a stock source's rows
// sent again as rows score as the source's, its holds and unpriced with
// them. Over a lot of vehicles, a yard that declares a part field, the
// seed's yard and a shelf that reads its vehicles by catalog.
func TestStockRowsAgree(t *testing.T) {
	lot, _ := lotServer(t)
	seed, _ := seedServer(t, embedded(t), true)
	shelf, _ := shelfServer(t)
	for _, c := range []struct {
		name   string
		h      *Handler
		source string
		lanes  int
	}{
		{"a lot of vehicles", lot, "lot-yard", 8},
		{"a yard that declares a part field", partsYardServer(t), "parts-yard", 8},
		{"the seed's yard", seed, "demo-yard-stock", 8},
		{"a shelf that reads vehicles by catalog", shelf, "shelf", 8},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := c.h
			input, err := h.landingSource(url.Values{"source": {c.source}}, mustInputs(t, h))
			if err != nil {
				t.Fatal(err)
			}
			get(t, h, "/?"+input.query.Encode()+"&score=1")
			st := h.kept.get(input.query.Encode())
			if st == nil || len(st.vehicles) == 0 {
				t.Fatal("the source's score is not kept, or holds no vehicle")
			}
			var truth []contract.AcceptanceRowResult
			if _, err := h.p.Acceptance(context.Background(), contract.AcceptanceRequest{Stock: []string{c.source}, Vocabularies: input.req.Vocabularies, Limit: contract.Value(int32(0)), Each: func(r contract.AcceptanceRowResult) error {
				truth = append(truth, r)
				return nil
			}}); err != nil {
				t.Fatal(err)
			}
			if len(truth) != len(st.all) {
				t.Fatalf("the source has %d rows; the score kept %d", len(truth), len(st.all))
			}
			type said struct{ verdict, fix string }
			want := func(k int, profile string) said {
				for _, v := range truth[k].Verdicts {
					if v.Profile == profile {
						return said{v.Verdict, firstWords(v)}
					}
				}
				t.Fatalf("row %d has no verdict for %s", k, profile)
				return said{}
			}
			bad := 0
			report := func(what string, k int, profile string, got, w said) {
				if bad++; bad <= 10 {
					t.Errorf("%s, row %d (%s), %s: %q, %q; the source says %q, %q", what, k, truth[k].ID, profile, got.verdict, got.fix, w.verdict, w.fix)
				}
			}

			// The card: the score kept.
			for k := range truth {
				for j, p := range st.partners {
					v, fix := st.fixes.verdictOf(st.codes[k*len(st.partners)+j])
					if got, w := (said{v, fix}), want(k, p); got != w {
						report("the card", k, p, got, w)
					}
				}
			}
			// The vehicle's request: its page and its { }.
			for i, v := range st.vehicles {
				a, err := h.p.Acceptance(context.Background(), st.vehicleRequest(input, i))
				if err != nil {
					t.Fatal(err)
				}
				for m, r := range a.Rows {
					for _, vd := range r.Verdicts {
						if got, w := (said{vd.Verdict, firstWords(vd)}), want(int(v.rows[m]), vd.Profile); got != w {
							report("the vehicle's request", int(v.rows[m]), vd.Profile, got, w)
						}
					}
				}
			}
			// The lanes, on the source's first rows.
			specs, err := h.laneSpecs(input, st.profiles)
			if err != nil {
				t.Fatal(err)
			}
			for k := range min(c.lanes, len(truth)) {
				page := html.UnescapeString(get(t, h, input.fieldsHref(openFields(truth[k]), specs)))
				for _, p := range st.partners {
					lane := laneOf(page, p)
					if lane == "" {
						continue
					}
					at := strings.Index(page, `data-lane="`+p+`"`)
					tag := page[strings.LastIndex(page[:at], `<li class="lane`):at]
					w := want(k, p)
					class, _ := verdictState(w.verdict)
					if !strings.Contains(tag, " st-"+class+`"`) {
						report("the lane", k, p, said{tag, ""}, w)
					}
					if w.fix != "" && !strings.Contains(lane, w.fix) {
						report("the lane's fix", k, p, said{"", "absent"}, w)
					}
				}
			}
			if bad > 10 {
				t.Errorf("and %d more", bad-10)
			}
		})
	}
}
