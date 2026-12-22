package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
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
	Name         string
	Vocabularies struct {
		Parts, Vehicles struct{ Name string }
	}
	Parts    struct{ Accepted int }
	Reviewed *struct {
		Parts   int
		Dollars *json.Number
	}
	Reasons []struct {
		Reason, Rule, Field, Fix string
		Parts                    int
		Dollars                  *json.Number
	}
}

// demoAcceptance is the Demo Yard's own request, as the landing serves
// it, answered by /v1/acceptance: the figures every card is drawn from.
func demoAcceptance(t *testing.T, srvURL string) []acceptanceProfile {
	t.Helper()
	body := httpGet(t, srvURL+"/ui/landing/request.json?demo=demo-yard")
	var a struct{ Profiles []acceptanceProfile }
	if err := json.Unmarshal(httpPost(t, srvURL+"/v1/acceptance", body), &a); err != nil {
		t.Fatal(err)
	}
	return a.Profiles
}

// TestFixFirst (#488): the landing's one fix-first list is the drop
// reasons of every partner's scoreboard in /v1/acceptance: the yard's
// own fixes (a rule of kind required, one-of or placeholder), one a rule
// kind and field however many partners share it, naming each partner
// with its own count, then the fixes only a partner can make (unmapped-*),
// grouped apart; each list sorted by the dollars, then the parts, it
// unlocks for any one partner (#502). The fixes for parts a partner can't
// tell yet are TestFixFirstPlain's (pkg/ui). The scoreboards come first,
// above the lanes, with the yard's first three fixes and a link to the
// whole list, which follows the lanes (#500).
func TestFixFirst(t *testing.T) {
	fixtureData(t)
	srv := httptest.NewServer(vocabServer(t, nil, demoDir, seedDir))
	t.Cleanup(srv.Close)
	profiles := demoAcceptance(t, srv.URL)
	page := string(httpGet(t, srv.URL+"/inventory?demo=demo-yard"))
	at := strings.Index(page, `<div class="first" id="fix-first" tabindex="-1">`)
	if at < 0 {
		t.Fatal("the landing has no fix-first list")
	}
	first := page[at:]
	first = first[:strings.Index(first, `</section>`)]
	cards, top, lanes := strings.Index(page, `<div class="cards">`), strings.Index(page, `<section class="first first-top"`), strings.Index(page, `<section class="lanes"`)
	if cards < 0 || top < cards || lanes < top || at < lanes {
		t.Errorf("the cards at %d, the first fixes at %d, the lanes at %d, the whole list at %d; want them in that order", cards, top, lanes, at)
	}
	yardPart, partnerPart, _ := strings.Cut(first, "Only the partner can fix these")

	type entry struct {
		fix      string
		fixes    map[string]bool
		partners map[string]int
		parts    int
		dollars  float64
	}
	number := func(s string) int {
		n, _ := strconv.Atoi(strings.ReplaceAll(s, ",", ""))
		return n
	}
	// parse reads a list's fixes, but those for parts no partner can
	// tell yet: each one's words, and each partner's count, said after
	// the fix ("For demo-x", "For 2 partners: demo-x 67, $10,295 · …"),
	// or the fix's own under the partner's name.
	parse := func(s string) []entry {
		var out []entry
		partner := ""
		for _, m := range regexp.MustCompile(`(?s)<h4 class="code">([^<]+)</h4>|<li class="fix( unk)?" id="ff-[^"]+" tabindex="-1">(.*?)</li>`).FindAllStringSubmatch(s, -1) {
			if m[1] != "" {
				partner = m[1]
				continue
			}
			if m[2] != "" {
				continue
			}
			li := m[3]
			e := entry{fix: html.UnescapeString(regexp.MustCompile(`<p class="fix-do">([^<]*)</p>`).FindStringSubmatch(li)[1]), partners: map[string]int{}}
			parts := number(regexp.MustCompile(`<strong>([\d,]+)</strong>`).FindStringSubmatch(li)[1])
			switch f := regexp.MustCompile(`<p class="fix-meta fix-for">([^<]*)</p>`).FindStringSubmatch(li); {
			case f == nil:
				e.partners[partner] = parts
			case strings.Contains(f[1], " partners: "):
				_, each, _ := strings.Cut(f[1], " partners: ")
				for _, p := range strings.Split(each, " · ") {
					m := regexp.MustCompile(`^(\S+) ([\d,]+)`).FindStringSubmatch(p)
					e.partners[m[1]] = number(m[2])
				}
			default:
				e.partners[strings.TrimPrefix(f[1], "For ")] = parts
			}
			out = append(out, e)
		}
		return out
	}
	gotYard, gotPartner := parse(yardPart), parse(partnerPart)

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
		if len(got) != len(want) {
			t.Errorf("%s: %d fixes; want %d, one a rule kind and field", what, len(got), len(want))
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
			// Ordered within a group: the yard's, or one partner's.
			if prev != nil && (!byPartner || len(g.partners) == 1 && prevGot.partners != nil && sameKeys(prevGot.partners, g.partners)) {
				if cmp.Or(cmp.Compare(prev.dollars, w.dollars), cmp.Compare(prev.parts, w.parts)) < 0 {
					t.Errorf("%s: %q before %q; want by dollars, then parts", what, prevGot.fix, g.fix)
				}
			}
			prev, prevGot = w, g
		}
	}
	check("the yard's fixes", gotYard, want, false)
	check("the partners' fixes", gotPartner, wantPartner, true)
	// Shared fixes are counted once: some fix names several partners.
	if !slices.ContainsFunc(gotYard, func(e entry) bool { return len(e.partners) > 1 }) {
		t.Error("no fix of the yard's is shared by several partners")
	}
	// The first three of the yard's fixes sit under the cards, in the
	// list's order, with a link to the whole list; no card's list is open.
	fixDo := regexp.MustCompile(`<p class="fix-do">([^<]*)</p>`)
	allYard := fixDo.FindAllStringSubmatch(yardPart, -1)
	topFixes := fixDo.FindAllStringSubmatch(page[top:lanes], -1)
	if len(topFixes) != min(3, len(allYard)) {
		t.Errorf("%d fixes above the lanes; want the yard's first 3", len(topFixes))
	}
	for i, m := range topFixes {
		if i < len(allYard) && m[1] != allYard[i][1] {
			t.Errorf("fix %d above the lanes: %q; want the list's %q", i+1, m[1], allYard[i][1])
		}
	}
	all := len(regexp.MustCompile(`<li class="fix( unk)?" id="ff-`).FindAllString(first, -1))
	if !strings.Contains(page[top:lanes], `<a href="#fix-first">See all `+strconv.Itoa(all)+` fixes`) {
		t.Errorf("the first fixes have no link to the whole list, counting its %d fixes", all)
	}
	if strings.Contains(page, `-fixes" open>`) {
		t.Error("a card's What holds the rest back is open")
	}
	// Each card says, beside its ready figure, how many of those parts
	// rest on reviewed mappings, as /v1/acceptance counts them.
	for _, p := range profiles {
		card := page[strings.Index(page, `class="code">`+p.Name+`</h3>`):]
		want := `<p class="rev"><a href="#partners-about">No mapping to review`
		if p.Reviewed != nil {
			want = `<p class="rev"><a href="#partners-about">` + humanInt(p.Reviewed.Parts) + ` ready on reviewed mappings`
		}
		if !strings.Contains(card[:strings.Index(card, "</article>")], want) {
			t.Errorf("%s's card does not say %q", p.Name, want)
		}
	}
}

// humanInt is n with thousands commas, as the page writes a count.
func humanInt(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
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

// TestCardCommands (#488): each partner card's API call holds the
// page's request as commands, the partner selected by name; run against
// the server, HTTP and MCP alike, each prints the card's figure.
func TestCardCommands(t *testing.T) {
	for _, tool := range []string{"sh", "curl", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s to run the commands with", tool)
		}
	}
	fixtureData(t)
	srv := httptest.NewServer(vocabServer(t, nil, demoDir, seedDir))
	t.Cleanup(srv.Close)
	page := string(httpGet(t, srv.URL+"/inventory?demo=demo-yard"))
	cards := regexp.MustCompile(`(?s)<div class="pop" id="api-(p\d+)" popover.*?</div>\n</article>`).FindAllStringSubmatch(page, -1)
	if len(cards) != 3 {
		t.Fatalf("%d cards' API calls; want 3", len(cards))
	}
	for _, c := range cards {
		pop := c[0]
		if regexp.MustCompile(`\.profiles\[\d`).MatchString(pop) {
			t.Errorf("%s: a path picks a partner by its place in profiles", c[1])
		}
		figure := regexp.MustCompile(`<p>Prints <strong>([\d,]+)</strong>`).FindStringSubmatch(pop)
		big := regexp.MustCompile(`<span class="n">([\d,]+)</span> <span class="of">`).FindStringSubmatch(page[strings.Index(page, `id="`+c[1]+`-h"`):])
		if figure == nil || big == nil || figure[1] != big[1] {
			t.Fatalf("%s: prints %v; want the card's figure %v", c[1], figure, big)
		}
		for _, h := range []string{"HTTP", "MCP"} {
			m := regexp.MustCompile(`(?s)<h4>` + h + `</h4>\n<pre tabindex="0"><code>(.*?)</code></pre>`).FindStringSubmatch(pop)
			if m == nil {
				t.Errorf("%s: no %s command", c[1], h)
				continue
			}
			cmd := html.UnescapeString(m[1])
			if !strings.Contains(cmd, `select(.name == "`) {
				t.Errorf("%s: the %s command selects no partner by name:\n%s", c[1], h, cmd)
			}
			out, err := exec.Command("sh", "-c", cmd).Output()
			if err != nil {
				t.Errorf("%s: the %s command: %v\n%s", c[1], h, err, cmd)
				continue
			}
			if got, want := string(bytes.TrimSpace(out)), strings.ReplaceAll(big[1], ",", ""); got != want {
				t.Errorf("%s: the %s command prints %q; want the card's %s", c[1], h, got, want)
			}
		}
	}
}
