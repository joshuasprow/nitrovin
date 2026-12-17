package ui

import (
	"cmp"
	"context"
	"encoding/csv"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// byDropped are a's profiles in the board's order: the most dropped
// first, a tie in the answer's order.
func byDropped(a contract.Acceptance) []contract.AcceptanceProfile {
	ps := slices.Clone(a.Profiles)
	slices.SortStableFunc(ps, func(x, y contract.AcceptanceProfile) int { return cmp.Compare(y.Dollars.Dropped, x.Dollars.Dropped) })
	return ps
}

// TestBoard: / opens on the Demo Yard scored, over the plate, which takes
// no autofocus under it. The board is tags on a trunk: the inventory's
// plate with its keys, Load your own, Fix list · CSV and Calls, in that
// order; then a partner a row, the most dollars dropped first, each with
// its money, its own keys (its fix list and its calls, not a stock
// strip), and its reasons hung under it in the answer's ranking, then
// the rules it could not decide and the fields it does not carry. The
// board shows what /v1/acceptance answers. A fragment swaps the plate
// alone, without the board; /ui/board is the same board alone; a server
// without the seed draws none.
func TestBoard(t *testing.T) {
	d := embedded(t)
	h, tr := seedServer(t, d, false)
	want, err := tr.Acceptance(context.Background(), demoYardRequest(t, demoYardBytes(t)))
	if err != nil {
		t.Fatal(err)
	}
	status, _, body := response(t, h, "GET", "/", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /: %d", status)
	}
	sameProfiles(t, "/", answerOf(t, "/", body), want)
	board, lookup := strings.Index(body, `<section class="board" id="board"`), strings.Index(body, `<div id="lookup"`)
	if board < 0 || lookup < board {
		t.Fatalf("GET /: the board at %d, the plate at %d; want the board over the plate", board, lookup)
	}
	if input := regexp.MustCompile(`<input type="text" id="from-vin"[^>]*>`).FindString(body); strings.Contains(input, "autofocus") {
		t.Errorf("under the board the plate takes the focus: %s", input)
	}
	if !strings.Contains(body, `<p class="iname" id="board-name">Demo Yard</p>`) || !strings.Contains(body, "demo-yard.csv · 2,000 rows read · "+money(want.Profiles[0].Dollars.Total)+" list price · every value invented") {
		t.Error("the plate does not name the Demo Yard and its facts")
	}
	keys := regexp.MustCompile(`(?s)<p class="ikeys">(.*?)</p>`).FindStringSubmatch(body)
	if keys == nil {
		t.Fatal("the plate has no keys")
	}
	label := regexp.MustCompile(`<(?:button|a)[^>]*>([^<]*)</(?:button|a)>`)
	var got []string
	for _, m := range label.FindAllStringSubmatch(keys[1], -1) {
		got = append(got, m[1])
	}
	if !slices.Equal(got, []string{"Load your own", "Fix list · CSV", "Calls"}) || !strings.Contains(keys[1], `popovertarget="vocabularies"`) || !strings.Contains(keys[1], `href="/ui/fixes.csv?demo=demo-yard"`) {
		t.Errorf("the plate's keys: %q\n%s", got, keys[1])
	}

	// A partner a row, the most dollars dropped first.
	rows := strings.Split(body[board:lookup], `<li class="prow" id="partner-`)[1:]
	order := byDropped(want)
	if len(rows) != len(order) {
		t.Fatalf("%d partners on the board; want %d", len(rows), len(order))
	}
	tag := regexp.MustCompile(`<li class="card done rtag ([a-z-]+)"><b class="rtape">([^<]+)</b>`)
	for i, p := range order {
		row := rows[i]
		if !strings.HasPrefix(row, p.Name+`"`) {
			t.Errorf("partner %d is %.40s; want %s, which drops %s", i+1, row, p.Name, money(p.Dollars.Dropped))
			continue
		}
		for _, s := range []string{
			`<b class="dsp">` + money(p.Dollars.Accepted) + `</b> of ` + money(p.Dollars.Total),
			`<b>` + money(p.Dollars.Dropped) + `</b>`,
			`<a class="tkey" href="/ui/fixes.csv?demo=demo-yard&amp;profile=` + p.Name + `">`,
			`<button type="button" class="tkey" popovertarget="calls-partner-` + p.Name + `">API · MCP · link`,
		} {
			if !strings.Contains(row, s) {
				t.Errorf("%s's tag lacks %s", p.Name, s)
			}
		}
		if strings.Contains(row, "stk") {
			t.Errorf("%s's calls are a stock strip", p.Name)
		}
		if !strings.Contains(body, `<dialog id="calls-partner-`+p.Name+`" popover`) {
			t.Errorf("%s's calls have no dialog", p.Name)
		}
		var wantTags, gotTags []string
		for _, r := range p.Reasons {
			wantTags = append(wantTags, reasonDropped+" "+r.Reason)
		}
		for _, r := range p.Undecided {
			if r.Parts > 0 {
				wantTags = append(wantTags, reasonUndecided+" "+r.Reason)
			}
		}
		for _, n := range p.NotCarried {
			if n.Parts > 0 {
				wantTags = append(wantTags, reasonNotCarried+" "+n.Reason)
			}
		}
		for _, m := range tag.FindAllStringSubmatch(row, -1) {
			gotTags = append(gotTags, m[1]+" "+m[2])
		}
		if len(wantTags) < 5 || !slices.Equal(gotTags, wantTags) {
			t.Errorf("%s's reasons hang as\n%q\nwant\n%q", p.Name, gotTags, wantTags)
		}
	}

	// A fragment is the plate and its answer, which plate.js swaps.
	_, _, frag := response(t, h, "GET", "/?from.vin=1HG", http.Header{"Hx-Request": {"true"}})
	if strings.Contains(frag, `id="board"`) {
		t.Error("a fragment of / draws the board")
	}
	_, _, alone := response(t, h, "GET", boardPath, nil)
	if !strings.HasPrefix(alone, `<section class="board" id="board"`) || !strings.Contains(body, alone) {
		t.Errorf("%s is not /'s board:\n%.300s", boardPath, alone)
	}
	_, _, vin := response(t, h, "GET", "/?from.vin=1HGCM82633A004352", nil)
	if !strings.Contains(vin, `id="board"`) || !regexp.MustCompile(`id="from-vin"[^>]* autofocus`).MatchString(vin) {
		t.Error("a VIN's page: the board over it, and its plate with the focus")
	}

	bare := demoPages(t, false)
	if _, _, b := response(t, bare, "GET", "/", nil); strings.Contains(b, `id="board"`) {
		t.Error("a server without the seed draws a board")
	}
	if status, _, _ := response(t, bare, "GET", boardPath, nil); status != http.StatusNotFound {
		t.Errorf("%s without the seed: %d; want 404", boardPath, status)
	}
}

// TestBoardFixList: the fix list is every row a partner drops, as CSV,
// a line a partner's drop: its partner, its first reason and that
// reason's fix, then the row in the inventory's own columns. The lines
// are grouped by partner in the board's order, then by reason in the
// partner's ranking. One partner's is its lines alone. A stock source's
// own columns are its id and the row fields.
func TestBoardFixList(t *testing.T) {
	d := embedded(t)
	h, tr := seedServer(t, d, true)
	yard := demoYardBytes(t)
	want, err := tr.Acceptance(context.Background(), demoYardRequest(t, yard))
	if err != nil {
		t.Fatal(err)
	}
	lines, err := csv.NewReader(strings.NewReader(string(yard))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	own := map[string]bool{}
	for _, l := range lines[1:] {
		own[strings.Join(l, "\x00")] = true
	}
	read := func(target string) [][]string {
		t.Helper()
		status, hdr, body := response(t, h, "GET", target, nil)
		if status != http.StatusOK || hdr.Get("Content-Type") != "text/csv; charset=utf-8" || !strings.HasPrefix(hdr.Get("Content-Disposition"), "attachment; filename=") {
			t.Fatalf("GET %s: %d %q %q\n%.300s", target, status, hdr.Get("Content-Type"), hdr.Get("Content-Disposition"), body)
		}
		out, err := csv.NewReader(strings.NewReader(body)).ReadAll()
		if err != nil {
			t.Fatalf("GET %s: %v", target, err)
		}
		return out
	}

	all := read(fixesPath + "?demo=demo-yard")
	if !slices.Equal(all[0], append([]string{"Partner", "Reason", "Fix"}, lines[0]...)) {
		t.Errorf("the header: %q", all[0])
	}
	var partners []string
	at := map[string]int{}
	for _, l := range all[1:] {
		if len(partners) == 0 || partners[len(partners)-1] != l[0] {
			partners = append(partners, l[0])
		}
		at[l[0]]++
		if !own[strings.Join(l[3:], "\x00")] {
			t.Errorf("a line's own columns are no line of the Demo Yard: %q", l)
		}
	}
	var wantPartners []string
	for _, p := range byDropped(want) {
		wantPartners = append(wantPartners, p.Name)
		if at[p.Name] != p.Parts.Dropped {
			t.Errorf("%s: %d lines; want its %d dropped parts", p.Name, at[p.Name], p.Parts.Dropped)
		}
		// Its lines run in its reasons' ranking.
		rank := -1
		for _, l := range all[1:] {
			if l[0] != p.Name {
				continue
			}
			i := slices.IndexFunc(p.Reasons, func(r contract.AcceptanceReason) bool { return r.Reason == l[1] })
			if i < rank || i < 0 || p.Reasons[i].Fix != l[2] {
				t.Errorf("%s: %s at rank %d after rank %d, or its fix is not the reason's", p.Name, l[1], i, rank)
				break
			}
			rank = i
		}
	}
	if !slices.Equal(partners, wantPartners) {
		t.Errorf("the partners run %q; want %q, each once", partners, wantPartners)
	}

	one := want.Profiles[0]
	mine := read(fixesPath + "?demo=demo-yard&profile=" + one.Name)
	if len(mine)-1 != one.Parts.Dropped || slices.ContainsFunc(mine[1:], func(l []string) bool { return l[0] != one.Name }) {
		t.Errorf("%s's fix list: %d lines; want its %d alone", one.Name, len(mine)-1, one.Parts.Dropped)
	}

	stock := read(fixesPath + "?source=demo-yard-stock")
	if !slices.Equal(stock[0], append([]string{"Partner", "Reason", "Fix", "Source", "ID"}, vocab.RowFields...)) || len(stock) < 2 || stock[1][3] != "demo-yard-stock" || stock[1][4] == "" {
		t.Errorf("a stock source's fix list: %q", stock[:min(2, len(stock))])
	}

	for target, code := range map[string]int{fixesPath: http.StatusBadRequest, fixesPath + "?file=yard.csv": http.StatusNotFound, fixesPath + "?demo=other": http.StatusNotFound} {
		if status, _, _ := response(t, h, "GET", target, nil); status != code {
			t.Errorf("GET %s: %d; want %d", target, status, code)
		}
	}
}
