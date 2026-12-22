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
	"regexp"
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

// selfNamedServer serves the seed with self-yard, a yard source that
// names its vehicles itself: rows of 5-character VINs with the source's
// own decode, rows of a full VIN with a decode of their own, and rows
// with no VIN naming a catalog vehicle and year.
func selfNamedServer(t *testing.T) *Handler {
	t.Helper()
	d := embedded(t)
	var b bytes.Buffer
	b.WriteString(`{"format":1,"kind":"stock","name":"self-yard","version":"1","source":"yard","as_of":"2026-12-01","fields":["stock_number"]}` + "\n")
	line := func(row map[string]any) {
		l, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(append(l, '\n'))
	}
	for i := range 10 {
		line(map[string]any{"id": fmt.Sprintf("SD-%02d", i), "location": "lot", "vin": fmt.Sprintf("%05d", 12340+i), "decoded": map[string]int{"make": 476, "model": 1938, "year": 2010}, "fields": map[string]string{"stock_number": fmt.Sprintf("SD-%02d", i)}})
	}
	for i, vin := range []string{"1FTEW1EG7FFA12345", "4T1B11HK7JU512345"} {
		line(map[string]any{"id": fmt.Sprintf("FD-%02d", i), "location": "lot", "vin": vin, "decoded": map[string]int{"make": 476, "model": 1938, "year": 2010}, "fields": map[string]string{"stock_number": fmt.Sprintf("FD-%02d", i)}})
	}
	for i := range 8 {
		line(map[string]any{"id": fmt.Sprintf("CV-%02d", i), "location": "lot", "vehicle": map[string]string{"make": "Ford", "model": "F150"}, "year": 2015 + i%3, "fields": map[string]string{"stock_number": fmt.Sprintf("CV-%02d", i)}})
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "self-yard.jsonl"), b.Bytes(), 0o644); err != nil {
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
// row says what /v1/acceptance over the source says of it, whatever the
// row carries. For every row and every partner, the source's verdict
// (the truth) is the one its vehicle's card draws (a state in a word, a
// dot, or a bar's counts), the one its vehicle's page draws, and the one
// its lane draws when the row opens in the lanes, with its first fix:
// each is read from the verdicts the score kept, never scored again. A
// vehicle's request, which sends its rows again, says when the source
// names its vehicles itself, which a request's rows cannot carry. Over a
// lot of vehicles, a yard that declares a part field, the seed's yard, a
// shelf that reads its vehicles by catalog, and a yard that names its
// vehicles itself: by its own decode of short and whole VINs, and by a
// catalog vehicle with no VIN.
func TestStockRowsAgree(t *testing.T) {
	lot, _ := lotServer(t)
	seed, _ := seedServer(t, embedded(t), true)
	shelf, _ := shelfServer(t)
	for _, c := range []struct {
		name, source string
		h            *Handler
		selfNamed    bool
	}{
		{"a lot of vehicles", "lot-yard", lot, false},
		{"a yard that declares a part field", "parts-yard", partsYardServer(t), false},
		{"the seed's yard", "demo-yard-stock", seed, false},
		{"a shelf that reads vehicles by catalog", "shelf", shelf, false},
		{"a yard that names its vehicles itself", "self-yard", selfNamedServer(t), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := c.h
			input, err := h.landingSource(url.Values{"source": {c.source}}, mustInputs(t, h))
			if err != nil {
				t.Fatal(err)
			}
			query := input.query.Encode()
			get(t, h, "/inventory?"+query+"&score=1")
			st := h.kept.get(query)
			if st == nil {
				t.Fatal("the source's score is not kept")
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
			partners := st.partners
			verdictOf := func(k int, p string) contract.AcceptanceVerdict {
				for _, v := range truth[k].Verdicts {
					if v.Profile == p {
						return v
					}
				}
				t.Fatalf("row %d has no verdict for %s", k, p)
				return contract.AcceptanceVerdict{}
			}
			bad := 0
			report := func(format string, args ...any) {
				if bad++; bad <= 12 {
					t.Errorf(format, args...)
				}
			}
			byVIN := map[string][]int{}
			for k, r := range truth {
				if vin := r.Fields["vin"]; vin != "" {
					byVIN[vin] = append(byVIN[vin], k)
				}
			}

			// The cards, every page of them.
			seen := 0
			for page := 1; page <= len(truth); page++ {
				sec := html.UnescapeString(vehiclesOf(get(t, h, fmt.Sprintf("/inventory?%s&page=%d", query, page))))
				cards := strings.Split(sec, `<li class="vcard">`)[1:]
				for _, card := range cards {
					m := regexp.MustCompile(`<p class="vin">([^<]*)</p>`).FindStringSubmatch(card)
					if m == nil {
						t.Fatalf("a card names no VIN:\n%s", card)
					}
					rows := byVIN[m[1]]
					seen++
					if c.selfNamed != strings.Contains(card, selfNamedNote) {
						report("card %s: its requests say the source names its vehicles itself: %v; want %v", m[1], !c.selfNamed, c.selfNamed)
					}
					for _, part := range strings.Split(card, `<li data-partner="`)[1:] {
						p := part[:strings.Index(part, `"`)]
						var accepted, dropped int
						fix := ""
						var dots []string
						for _, k := range rows {
							v := verdictOf(k, p)
							dots = append(dots, v.Verdict)
							switch v.Verdict {
							case contract.VerdictAccepted:
								accepted++
							case contract.VerdictDropped:
								if dropped == 0 {
									fix = firstWords(v)
								}
								dropped++
							default:
								if fix == "" && dropped == 0 {
									fix = firstWords(v)
								}
							}
						}
						switch {
						case strings.Contains(part, `<p class="vstate">`):
							want := "Can't tell yet"
							switch {
							case accepted == len(rows):
								want, fix = "Ready", ""
							case dropped > 0:
								want = "After a fix"
							}
							if !strings.Contains(part, `<span class="vs-word">`+want+`</span>`) || fix != "" && !strings.Contains(part, fix) {
								report("card %s, %s: draws %q; the source says %s: %s", m[1], p, part[:min(len(part), 400)], want, fix)
							}
						case strings.Contains(part, `class="vbar"`) || strings.Contains(part, `<a class="vscore"`):
							if want := fmt.Sprintf(`<span class="n">%d</span><span class="of"> of %d ready</span>`, accepted, len(rows)); !strings.Contains(part, want) {
								report("card %s, %s: its bar; the source says %d of %d ready", m[1], p, accepted, len(rows))
							}
						default:
							got := regexp.MustCompile(`<span class="dot (\w+)" title=`).FindAllStringSubmatch(part, -1)
							var classes []string
							for _, g := range got {
								classes = append(classes, g[1])
							}
							if strings.Join(classes, " ") != strings.Join(dots, " ") {
								report("card %s, %s: dots %q; the source says %q", m[1], p, classes, dots)
							}
						}
					}
				}
				if !strings.Contains(sec, `rel="next"`) {
					break
				}
			}
			if seen != len(byVIN) {
				t.Errorf("the cards draw %d vehicles; the source has %d VINs", seen, len(byVIN))
			}

			// Each vehicle's page, every page of its rows.
			for vin, rows := range byVIN {
				var cells [][]string
				for page := 1; ; page++ {
					body := get(t, h, "/inventory?"+query+"&"+url.Values{vehicleParam: {vin}, vehiclePageParam: {fmt.Sprint(page)}}.Encode())
					for _, tr := range strings.Split(body, "<tr>\n")[2:] {
						if strings.Contains(tr, `<td class="cell accepted all"`) {
							cells = append(cells, []string{"all"})
							continue
						}
						var row []string
						for _, m := range regexp.MustCompile(`<td class="cell (\w+)">`).FindAllStringSubmatch(tr, -1) {
							row = append(row, m[1])
						}
						cells = append(cells, row)
					}
					if c.selfNamed && !strings.Contains(body, selfNamedNote) {
						report("vehicle %s's page does not say the source names its vehicles itself", vin)
					}
					if !strings.Contains(body, `rel="next"`) {
						break
					}
				}
				if len(cells) != len(rows) {
					report("vehicle %s's page draws %d rows; the source has %d", vin, len(cells), len(rows))
					continue
				}
				for i, k := range rows {
					var want []string
					all := true
					for _, p := range partners {
						v := verdictOf(k, p).Verdict
						want = append(want, v)
						all = all && v == contract.VerdictAccepted
					}
					if all {
						want = []string{"all"}
					}
					if strings.Join(cells[i], " ") != strings.Join(want, " ") {
						report("vehicle %s's page, row %d (%s): %q; the source says %q", vin, k, truth[k].ID, cells[i], want)
					}
				}
			}

			// Every row in the lanes.
			specs, err := h.laneSpecs(input, st.profiles)
			if err != nil {
				t.Fatal(err)
			}
			// Every partner's lane is shown, past the default few.
			every := "&" + url.Values{lanesParam: {strings.Join(append([]string{yardLane}, partners...), ",")}}.Encode()
			for k := range truth {
				href := input.fieldsHref(openFields(truth[k]), specs)
				lanes := html.UnescapeString(get(t, h, lanesPath+strings.TrimPrefix(href, landingPath)+every))
				for _, p := range partners {
					at := strings.Index(lanes, `data-lane="`+p+`"`)
					if at < 0 {
						report("the lanes of row %d (%s) show no lane for %s", k, truth[k].ID, p)
						continue
					}
					tag := lanes[strings.LastIndex(lanes[:at], `<li class="lane`):at]
					v := verdictOf(k, p)
					class, _ := verdictState(v.Verdict)
					if !strings.Contains(tag, " st-"+class+`"`) {
						report("the lane of row %d (%s), %s: %s; the source says %s", k, truth[k].ID, p, tag, v.Verdict)
					}
					if fix := firstWords(v); fix != "" && !strings.Contains(laneOf(lanes, p), fix) {
						report("the lane of row %d (%s), %s: no %q", k, truth[k].ID, p, fix)
					}
				}
			}

			// A row with no VIN has no vehicle's card or page: a search
			// for its stock number finds it, each partner's state beside
			// it, read from the score kept.
			noVIN := 0
			for k, r := range truth {
				stock := r.Fields["stock_number"]
				if r.Fields["vin"] != "" || stock == "" {
					continue
				}
				noVIN++
				frag := html.UnescapeString(get(t, h, searchPath+"?"+query+"&"+url.Values{searchParam: {stock}}.Encode()))
				var found string
				for _, o := range strings.Split(frag, `class="po po-part"`)[1:] {
					if strings.Contains(o, `<span class="code">`+stock+`</span>`) {
						found = o[:strings.Index(o, "</a>")]
						break
					}
				}
				if found == "" {
					report("a search for %s finds no row", stock)
					continue
				}
				for _, p := range partners {
					class, word := verdictState(verdictOf(k, p).Verdict)
					if !strings.Contains(found, `<span class="state `+class+`"><span class="dot" aria-hidden="true"></span>`+word+`</span> <span class="code">`+p+`</span>`) {
						report("a search for %s, %s: %s; the source says %s", stock, p, found, word)
					}
				}
			}
			if c.selfNamed && noVIN == 0 {
				t.Error("the source has no row with no VIN to find")
			}
			if bad > 12 {
				t.Errorf("and %d more", bad-12)
			}
		})
	}
}
