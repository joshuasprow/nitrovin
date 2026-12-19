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
	Parts   struct{ Accepted int }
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
// tell yet are TestFixFirstPlain's (pkg/ui).
func TestFixFirst(t *testing.T) {
	fixtureData(t)
	srv := httptest.NewServer(vocabServer(t, nil, demoDir, seedDir))
	t.Cleanup(srv.Close)
	profiles := demoAcceptance(t, srv.URL)
	page := string(httpGet(t, srv.URL+"/?demo=demo-yard"))
	at := strings.Index(page, `<div class="first" id="fix-first" tabindex="-1">`)
	if at < 0 {
		t.Fatal("the landing has no fix-first list")
	}
	first := page[at:]
	first = first[:strings.Index(first, `<div class="cards">`)]
	if cards := strings.Index(page, `<div class="cards">`); cards < at {
		t.Error("the fix-first list is not above the partner cards")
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
		for _, m := range regexp.MustCompile(`(?s)<h5 class="code">([^<]+)</h5>|<li class="fix( unk)?" id="ff-[^"]+" tabindex="-1">(.*?)</li>`).FindAllStringSubmatch(s, -1) {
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
	// The first card's own list is open.
	if !regexp.MustCompile(`<details class="why-not" id="p\d+-fixes" open>`).MatchString(page) {
		t.Error("the first card's What holds the rest back is not open")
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
	page := string(httpGet(t, srv.URL+"/?demo=demo-yard"))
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
