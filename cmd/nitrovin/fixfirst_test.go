package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// httpGet is the body of a GET of url, which must answer 200.
func httpGet(t *testing.T, url string) []byte {
	t.Helper()
	r, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	if err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d %v\n%.300s", url, r.StatusCode, err, b)
	}
	return b
}

// httpPost is the body of a POST of JSON body to url, which must answer
// 200.
func httpPost(t *testing.T, url string, body []byte) []byte {
	t.Helper()
	r, err := http.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	if err != nil || r.StatusCode != http.StatusOK {
		t.Fatalf("POST %s: %d %v\n%.300s", url, r.StatusCode, err, b)
	}
	return b
}

// acceptanceProfile is what these tests read of a profile's scoreboard.
type acceptanceProfile struct {
	Name    string
	Parts   struct{ Total, Accepted int }
	Reasons []struct {
		Reason, Rule, Field, Fix string
		Parts                    int
		Dollars                  *json.Number
	}
}

// demoAcceptance is the Demo Yard's own request, as the landing serves
// it, answered by /v1/acceptance: the figures Fix first is drawn from.
func demoAcceptance(t *testing.T, srvURL string) []acceptanceProfile {
	t.Helper()
	body := httpGet(t, srvURL+"/ui/landing/request.json?demo=demo-yard")
	var a struct{ Profiles []acceptanceProfile }
	if err := json.Unmarshal(httpPost(t, srvURL+"/v1/acceptance", body), &a); err != nil {
		t.Fatal(err)
	}
	return a.Profiles
}

// TestFixFirst (#488, #540): Fix first's reasons are the drop reasons of
// every partner's scoreboard in /v1/acceptance: the yard's own (a rule
// of kind required, one-of or placeholder), one a rule kind and field
// however many partners share it, the most parts first, each naming its
// partners with their own counts once it is open; then those only a
// partner can clear (unmapped-*), under the partner's name, by the
// dollars, then the parts (#502). The reasons for parts a partner can't
// tell yet are TestFixFirstPlain's (pkg/ui). Above them each partner's
// row says what it holds back of the total, as the answer counts it, in
// two figures that add up to it and to the reasons' own counts; the
// largest of the yard's reasons is open.
func TestFixFirst(t *testing.T) {
	fixtureData(t)
	srv := httptest.NewServer(vocabServer(t, nil, demoDir, seedDir))
	t.Cleanup(srv.Close)
	profiles := demoAcceptance(t, srv.URL)
	page := string(httpGet(t, srv.URL+"/inventory?demo=demo-yard"))
	held, nav, open := strings.Index(page, `<section class="fx-held" id="held"`), strings.Index(page, `<nav class="fx-nav" id="reasons"`), strings.Index(page, `<section class="fx-open" id="reason"`)
	if held < 0 || nav < held || open < nav {
		t.Fatalf("the partners' rows at %d, the reasons at %d, the open reason at %d; want them in that order", held, nav, open)
	}
	reasons := page[nav:open]
	yardPart, partnerPart, _ := strings.Cut(reasons, "Not yours to fix")

	type entry struct {
		fix   string
		fixes map[string]bool
		// partners are the partners it holds parts back from; unknown
		// those that can't tell its parts yet.
		partners, unknown map[string]int
		parts             int
		dollars           float64
	}
	number := func(s string) int {
		n, _ := strconv.Atoi(strings.ReplaceAll(s, ",", ""))
		return n
	}
	// parse reads a list's reasons: each one's words and its figure in
	// the list, and, from the page that opens it, each partner's count.
	opened := 0
	parse := func(s string) []entry {
		var out []entry
		for _, m := range regexp.MustCompile(`<li><a href="([^"]+)"( aria-current="true")?><span class="fx-do">([^<]*)</span><span class="fx-n"><strong>([\d,]+)</strong>`).FindAllStringSubmatch(s, -1) {
			e := entry{fix: html.UnescapeString(m[3]), parts: number(m[4]), partners: map[string]int{}, unknown: map[string]int{}}
			href, _, _ := strings.Cut(html.UnescapeString(m[1]), "#")
			its := string(httpGet(t, srv.URL+href))
			if m[2] != "" {
				opened++
				its = page
			}
			its = its[strings.Index(its, `<section class="fx-open" id="reason"`):]
			if h := regexp.MustCompile(`<h2 id="reason-h">([^<]*)</h2>`).FindStringSubmatch(its); h == nil || html.UnescapeString(h[1]) != e.fix {
				t.Errorf("%s opens the reason %q; want %q", href, h, e.fix)
				continue
			}
			by := regexp.MustCompile(`<ul class="fx-by">(.*?)</ul>`).FindStringSubmatch(its)
			if by == nil {
				t.Errorf("%q names no partner", e.fix)
				continue
			}
			most := 0
			for _, p := range regexp.MustCompile(`<li><span class="code">([^<]+)</span> ([\d,]+)([^<]*)</li>`).FindAllStringSubmatch(by[1], -1) {
				to := e.partners
				if strings.Contains(p[3], "can&#8217;t tell yet") {
					to = e.unknown
				}
				to[p[1]] = number(p[2])
				most = max(most, number(p[2]))
			}
			// One figure (#546): the list's is the open reason's Held
			// back and Its parts, each part once across the partners.
			if e.parts < most {
				t.Errorf("%q: %d in the list; want each part once, so at least the most for any one partner, %d", e.fix, e.parts, most)
			}
			for _, re := range []string{`<dt>Held back</dt><dd><strong>([\d,]+)</strong>`, `<h3>Its parts <span class="count">([\d,]+)</span></h3>`} {
				if n := regexp.MustCompile(re).FindStringSubmatch(its); n == nil || number(n[1]) != e.parts {
					t.Errorf("%q: %d in the list; the open reason's %s reads %q", e.fix, e.parts, re, n)
				}
			}
			out = append(out, e)
		}
		return out
	}
	gotYard, gotPartner := parse(yardPart), parse(partnerPart)
	if opened != 1 || len(gotYard) == 0 || !strings.Contains(yardPart, `aria-current="true"><span class="fx-do">`+html.EscapeString(gotYard[0].fix)+`<`) {
		t.Errorf("%d reasons are open; want the first of the yard's alone", opened)
	}
	// A partner's reasons are under its name.
	for _, m := range regexp.MustCompile(`(?s)<h3 class="code">([^<]+)</h3>\n<ul>(.*?)</ul>`).FindAllStringSubmatch(partnerPart, -1) {
		for _, f := range regexp.MustCompile(`<span class="fx-do">([^<]*)</span>`).FindAllStringSubmatch(m[2], -1) {
			i := slices.IndexFunc(gotPartner, func(e entry) bool { return e.fix == html.UnescapeString(f[1]) })
			if i < 0 || len(gotPartner[i].partners)+len(gotPartner[i].unknown) != 1 || gotPartner[i].partners[m[1]]+gotPartner[i].unknown[m[1]] == 0 {
				t.Errorf("%q is under %s; want a reason of that partner alone", f[1], m[1])
			}
		}
	}

	// Each partner's row: its held back is what the answer does not
	// accept, and its two figures are its counts in the two lists.
	rows := regexp.MustCompile(`<tr data-partner="([^"]+)">.*?<strong>([\d,]+)</strong> <span class="of">of ([\d,]+)</span></td><td class="num">([\d,]+)</td><td class="num">([\d,]+)</td></tr>`).FindAllStringSubmatch(page[held:nav], -1)
	if len(rows) != len(profiles) {
		t.Errorf("%d partners' rows; want %d", len(rows), len(profiles))
	}
	sum := func(es []entry, name string) int {
		n := 0
		for _, e := range es {
			n += e.partners[name] + e.unknown[name]
		}
		return n
	}
	for _, r := range rows {
		i := slices.IndexFunc(profiles, func(p acceptanceProfile) bool { return p.Name == r[1] })
		if i < 0 {
			t.Errorf("a row for %s, no partner of the answer", r[1])
			continue
		}
		p := profiles[i]
		if got, total := number(r[2]), number(r[3]); total != p.Parts.Total || got != p.Parts.Total-p.Parts.Accepted {
			t.Errorf("%s: %d held back of %d; want the answer's %d of %d", p.Name, got, total, p.Parts.Total-p.Parts.Accepted, p.Parts.Total)
		}
		if ours, theirs := number(r[4]), number(r[5]); ours+theirs != number(r[2]) || ours != sum(gotYard, p.Name) || theirs != sum(gotPartner, p.Name) {
			t.Errorf("%s: %d wait on the yard's records and %d on the partner, of %s held back; want the reasons' %d and %d", p.Name, ours, theirs, r[2], sum(gotYard, p.Name), sum(gotPartner, p.Name))
		}
	}

	// What /v1/acceptance says, grouped as the page should group it.
	want := map[string]*entry{}
	wantPartner := map[string]*entry{}
	for _, p := range profiles {
		for _, r := range p.Reasons {
			if r.Parts == 0 {
				continue
			}
			m, key := want, r.Rule+" "+r.Field
			if strings.HasPrefix(r.Rule, "unmapped-") {
				m, key = wantPartner, p.Name+" "+key
			}
			e := m[key]
			if e == nil {
				e = &entry{fixes: map[string]bool{}, partners: map[string]int{}}
				m[key] = e
			}
			e.fixes[r.Fix] = true
			e.partners[p.Name] = r.Parts
			d := 0.0
			if r.Dollars != nil {
				d, _ = r.Dollars.Float64()
			}
			e.parts, e.dollars = max(e.parts, r.Parts), max(e.dollars, d)
		}
	}
	find := func(want map[string]*entry, g entry) *entry {
		for _, w := range want {
			if !w.fixes[g.fix] || len(w.partners) != len(g.partners) {
				continue
			}
			same := true
			for name := range w.partners {
				if _, ok := g.partners[name]; !ok {
					same = false
				}
			}
			if same {
				return w
			}
		}
		return nil
	}
	check := func(what string, got []entry, want map[string]*entry, byPartner bool) {
		t.Helper()
		// The reasons for parts no partner drops, which a partner can't
		// tell yet, are no drop reason of the answer.
		got = slices.DeleteFunc(slices.Clone(got), func(e entry) bool { return len(e.partners) == 0 })
		if len(got) != len(want) {
			t.Errorf("%s: %d reasons; want %d, one a rule kind and field", what, len(got), len(want))
		}
		var prev *entry
		var prevGot entry
		for _, g := range got {
			w := find(want, g)
			if w == nil {
				t.Errorf("%s: %q for %v is no fix of the answer", what, g.fix, g.partners)
				continue
			}
			for name, n := range w.partners {
				if g.partners[name] != n {
					t.Errorf("%s: %q for %s: %d parts; want the answer's %d", what, g.fix, name, g.partners[name], n)
				}
			}
			// Ordered within a group: the yard's by the parts, one
			// partner's by the dollars, then the parts.
			switch {
			case prev == nil:
			case !byPartner:
				if prevGot.parts < g.parts {
					t.Errorf("%s: %q before %q; want the most parts first", what, prevGot.fix, g.fix)
				}
			case sameKeys(prevGot.partners, g.partners):
				if cmp.Or(cmp.Compare(prev.dollars, w.dollars), cmp.Compare(prev.parts, w.parts)) < 0 {
					t.Errorf("%s: %q before %q; want by dollars, then parts", what, prevGot.fix, g.fix)
				}
			}
			prev, prevGot = w, g
		}
	}
	check("the yard's reasons", gotYard, want, false)
	check("the partners' reasons", gotPartner, wantPartner, true)
	// Shared reasons are counted once: some reason names several partners.
	if !slices.ContainsFunc(gotYard, func(e entry) bool { return len(e.partners) > 1 }) {
		t.Error("no reason of the yard's is shared by several partners")
	}
}

// sameKeys reports whether a and b name the same partners.
func sameKeys(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}
