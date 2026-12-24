package ui

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"html"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// hrefOf is the URL of the link whose text is text in body, unescaped; ""
// for none.
func hrefOf(body, text string) string {
	m := regexp.MustCompile(`href="([^"]*)"[^>]*>(?:<span[^>]*></span>)?` + regexp.QuoteMeta(text) + `<`).FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	return html.UnescapeString(m[1])
}

// laneOrder is the lanes' ids in the order the page draws them.
func laneOrderOf(body string) []string {
	var out []string
	for _, m := range regexp.MustCompile(`<li class="lane[^"]*" id="lane\d+" data-lane="([^"]+)"`).FindAllStringSubmatch(body, -1) {
		out = append(out, m[1])
	}
	return out
}

// laneOf is the markup of lane id in body, "" for none.
func laneOf(body, id string) string {
	start := strings.Index(body, `data-lane="`+id+`"`)
	if start < 0 {
		return ""
	}
	rest := body[start:]
	if end := strings.Index(rest, "\n</li>\n"); end >= 0 {
		return rest[:end]
	}
	return rest
}

// get is a GET of target, its fragment dropped as a browser drops it,
// that must answer 200.
func get(t *testing.T, h http.Handler, target string) string {
	t.Helper()
	target, _, _ = strings.Cut(target, "#")
	status, _, body := response(t, h, "GET", target, nil)
	if status != http.StatusOK {
		t.Fatalf("GET %s: %d\n%.600s", target, status, body)
	}
	return body
}

// demoLanes is the page of one part of the Demo Yard with no part
// named: the lanes in their default order, open on the first part ready
// for every partner.
const demoLanes = "/inventory?demo=demo-yard&lanes="

// TestLanding (#430, #456, #540, ADR 0031): with the seed loaded,
// /inventory opens on the Demo Yard's Fix first: a row a profile whose
// figures are the acceptance's own over the whole yard, and every
// reason that holds a part back. Its
// request is the inventory's, and the worker's config sends the landing
// to the server. A link to the plate that is gone moves to the landing
// for good, its VIN in the yard lane; a server with no inventory and no
// profile opens on how to add one, and tells its worker so.
func TestLanding(t *testing.T) {
	d := embedded(t)
	h, tr := seedServer(t, d, false)
	status, hdr, body := response(t, h, "GET", "/inventory", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /: %d\n%.600s", status, body)
	}
	checkHTMLOf(t, "the landing", hdr, Release(tr.Info()))
	for _, want := range []string{
		"<title>Fix first · nitrovin</title>",
		`<main id="main" class="fx">`,
		`<h1 id="lp-h">Fix first</h1>`,
		`<p class="fx-of">2,000 parts of the Demo Yard, <span class="list-price">`,
		`<section class="fx-held" id="held" aria-labelledby="held-h" tabindex="-1">`,
		`<nav class="fx-nav" id="reasons" aria-label="Reasons" tabindex="-1">`,
		`<section class="fx-open" id="reason" aria-labelledby="reason-h" tabindex="-1">`,
		`/landing.css">`, `/landing.js" defer></script>`,
		`<li><a href="/inventory?demo=demo-yard" aria-current="page"><svg class="check"`,
		`The Demo Yard<span class="n-badge">2,000<span class="vh"> parts</span></span> <span class="pill"><span aria-hidden="true">Invented</span><span class="vh">. Every value in it is invented</span></span></a></li>`,
		`<li><a href="/inventory#files">Your own files</a></li>`,
		`<section class="own" id="files" aria-labelledby="files-h" data-worker="/sw.js"`,
		"Only an inventory&#8217;s VINs go to the server, to be decoded.",
		// Who the invented partners stand in for, by the lists their
		// profiles speak (#500).
		`<tr data-partner="demo-aces-shaped"><th scope="row"><span class="code">demo-aces-shaped</span> <span class="pill">Invented</span><span class="kind">Stands in for an ACES-style catalog</span></th>`,
		`<tr data-partner="demo-interchange"><th scope="row"><span class="code">demo-interchange</span> <span class="pill">Invented</span><span class="kind">Stands in for an interchange-numbered network</span></th>`,
		`<tr data-partner="demo-ymm-marketplace"><th scope="row"><span class="code">demo-ymm-marketplace</span> <span class="pill">Invented</span><span class="kind">Stands in for a year/make/model marketplace</span></th>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the landing lacks %s", want)
		}
	}
	for _, gone := range []string{`"/inventory?from.vin`, "/ui/inventory", "/ui/vocabularies", "vin-form", "plate"} {
		if strings.Contains(body, gone) {
			t.Errorf("the landing names %s, of the pages that are gone", gone)
		}
	}

	// Each partner's row says the acceptance's own counts, and every
	// reason of its rules that holds a part back is in the list.
	want, err := tr.Acceptance(context.Background(), demoYardRequest(t, demoYardBytes(t)))
	if err != nil {
		t.Fatal(err)
	}
	if len(want.Profiles) != 3 {
		t.Fatalf("the seed's profiles: %d; want 3", len(want.Profiles))
	}
	held, reasons := heldOf(body), reasonsOf(body)
	for _, p := range want.Profiles {
		if !slices.ContainsFunc(held, func(r heldRow) bool {
			return r.name == p.Name && r.held == p.Parts.Total-p.Parts.Accepted && r.total == p.Parts.Total
		}) {
			t.Errorf("%s's row is not %d held back of %d: %+v", p.Name, p.Parts.Total-p.Parts.Accepted, p.Parts.Total, held)
		}
		if s := `<span class="list-price">` + wholeMoney(p.Dollars.Total) + `</span> at list price`; !strings.Contains(body, s) {
			t.Errorf("the page lacks %s's %s", p.Name, s)
		}
		for _, r := range p.Reasons {
			if r.Parts > 0 && !slices.ContainsFunc(reasons, func(pr pageReason) bool { return pr.fix == r.Fix }) {
				t.Errorf("%s's reasons lack %q", p.Name, r.Fix)
			}
		}
		// Its profile's note, the invented, not licensed data, is said
		// with a reason only it can clear (#500).
		i := slices.IndexFunc(reasons, func(pr pageReason) bool { return pr.theirs == p.Name })
		if i < 0 {
			t.Errorf("%s has no reason of its own", p.Name)
			continue
		}
		if open := openReasonOf(get(t, h, reasons[i].href)); !strings.Contains(open, `<p class="fx-note">`) || !strings.Contains(open, html.EscapeString(noteWords(p.Note))+`</p>`) {
			t.Errorf("%s's own reason, open, does not say its profile's note\n%.1200s", p.Name, open)
		}
	}

	// The inventory's request, the body to POST, answers the same, and
	// the rows it counts, a page of them (#499).
	status, hdr, rq := response(t, h, "GET", landingRequestPath+"?demo=demo-yard", nil)
	if status != http.StatusOK || hdr.Get("Content-Type") != "application/json" {
		t.Fatalf("GET %s: %d %s", landingRequestPath, status, hdr.Get("Content-Type"))
	}
	var sent struct {
		Rows         []map[string]string `json:"rows"`
		Vocabularies map[string]string   `json:"vocabularies"`
		Limit        *int32              `json:"limit"`
	}
	if err := json.Unmarshal([]byte(rq), &sent); err != nil {
		t.Fatal(err)
	}
	if page := min(want.Total, contract.MaxAcceptanceLimit); len(sent.Rows) != want.Total || sent.Limit == nil || int(*sent.Limit) != page || sent.Vocabularies["vehicle"] != "demo-yard-vehicles" {
		t.Errorf("the request: %d rows, limit %v, vocabularies %v; want the Demo Yard's %d, limit %d", len(sent.Rows), sent.Limit, sent.Vocabularies, want.Total, page)
	}

	// The worker sends the landing to the server.
	if sw := get(t, h, "/sw.js"); !strings.Contains(sw, `"landing":true`) {
		t.Error("/sw.js does not say the server opens / on its own inventory")
	}

	// A link to the plate, or to a page before the landing, moves for
	// good to where what it meant went (ADR 0034): one that named a VIN
	// to the decoder on that VIN, one that named a part number to the
	// yard lane, and nothing else of its query.
	for target, want := range map[string]string{
		"/?from.vin=":                              "/",
		"/?from.vin=1FTEW1EG7FFA12345":             "/?vin=1FTEW1EG7FFA12345",
		"/?from.vin=1FTEW1EG7FFA12345&part.id=ab":  "/?vin=1FTEW1EG7FFA12345",
		"/?from.fitment.number=X&surprise":         "/inventory?f.interchange=X#lane0-interchange",
		"/?from.fitment.number=X&from.vin=1FTEW1E": "/inventory?f.interchange=X&f.vin=1FTEW1E#lane0-vin",
		"/?from.fitment.number=&surprise":          "/",
		"/ui/decode?vin=1FTEW1EG7FFA12345":         "/?vin=1FTEW1EG7FFA12345",
		"/ui/decode":                               "/",
		"/ui/translate?from.vin=JH4KA7561PC008269": "/?vin=JH4KA7561PC008269",
		"/ui/translate?from.vocabulary=x":          "/inventory",
		"/vocab":                                   "/inventory",
		"/ui/inventory?demo=demo-yard":             "/inventory?demo=demo-yard",
		"/ui/inventory?source=demo-shelf&vehicle=demo-yard-vehicles&part_code=demo-yard-codes": "/inventory?part_code=demo-yard-codes&source=demo-shelf&vehicle_vocabulary=demo-yard-vehicles",
		"/ui/inventory?file=my+yard.csv": "/inventory?file=my+yard.csv",
		"/ui/inventory":                  "/inventory#files",
		"/ui/vocabularies":               "/inventory#files",
		"/ui/files":                      "/inventory#files",
	} {
		status, hdr, _ := response(t, h, "GET", target, nil)
		if status != http.StatusMovedPermanently || hdr.Get("Location") != want {
			t.Errorf("GET %s: %d to %q; want 301 to %q", target, status, hdr.Get("Location"), want)
		}
	}
	// A key a page does not read, a tracker's or a newer release's, is
	// dropped for now only (302): the page's own keys stay.
	for target, want := range map[string]string{
		"/inventory?source=demo-shelf&utm_source=x": "/inventory?source=demo-shelf",
		"/inventory?fbclid=1&demo=demo-yard&row=3":  "/inventory?demo=demo-yard&row=3",
		"/inventory?surprise":                       "/inventory",
		"/inventory?vin=1FTEW1EG7FFA12345":          "/inventory",
		"/?surprise":                                "/",
		"/?utm_source=x&vin=1FTEW1EG7FFA12345":      "/?vin=1FTEW1EG7FFA12345",
	} {
		status, hdr, _ := response(t, h, "GET", target, nil)
		if status != http.StatusFound || hdr.Get("Location") != want {
			t.Errorf("GET %s: %d to %q; want 302 to %q", target, status, hdr.Get("Location"), want)
		}
	}
	// The fragment names the field the link came for, which the page
	// rings.
	if body := get(t, h, "/inventory?f.vin=1FTEW1EG7FFA12345"); !strings.Contains(body, `<input id="lane0-vin" name="f.vin" value="1FTEW1EG7FFA12345"`) {
		t.Error("a VIN moved to the yard lane is not in its field, #lane0-vin")
	}
	// The forms and a download of the pages that are gone, and a
	// vocabulary's entries, are gone, whatever the method; the page says
	// so in plain words, its status shown, and links Your own files, or,
	// for a list, the landing.
	for m, link := range map[string]string{"POST /ui/inventory/map": "/inventory#files", "POST /ui/inventory/remove": "/inventory#files", "POST /ui/files/remove": "/inventory#files", "GET /ui/files/catalog": "/inventory#files", "GET /ui/vocabularies/demo-yard-codes": "/inventory"} {
		method, target, _ := strings.Cut(m, " ")
		status, _, body := response(t, h, method, target, nil)
		if status != http.StatusGone || !strings.Contains(body, `<a class="go-link" href="`+link+`">`) || !strings.Contains(body, `<p class="status"><span class="code-badge">410 Gone</span></p>`) || strings.Contains(body, "<h1>Gone</h1>") {
			t.Errorf("%s: %d; want 410, said in words, with a link to %s\n%.600s", m, status, link, body)
		}
	}

	// Any other error's heading is in plain words too, its status the
	// badge.
	if status, _, body := response(t, h, "GET", "/ui/nope", nil); status != http.StatusNotFound || !strings.Contains(body, `<span class="code-badge">404 Not Found</span>`) || !strings.Contains(body, "<h1>There is nothing here</h1>") {
		t.Errorf("an unknown page: %d\n%.600s", status, body)
	}

	// A server with no inventory and no profile opens on how to add one,
	// and tells its worker so.
	bare, err := nitrovin.NewTranslator(d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bare.Close() })
	plain := New(served{bare}, log.New(io.Discard, "", 0)).WithWorker(Worker{Module: []byte("\x00asm"), Exec: []byte("// go")})
	body = get(t, plain, "/inventory")
	for _, want := range []string{"<title>No inventory yet · nitrovin</title>", "No inventory to read yet", "Start the server with&#8230;", "<code>nitrovin serve --seed</code>", "<code>nitrovin serve --vocab profiles/ --vocab yard-stock.jsonl</code>", `id="files"`} {
		if !strings.Contains(body, want) {
			t.Errorf("with no inventory, / lacks %s", want)
		}
	}
	if strings.Contains(body, `class="lanes"`) || strings.Contains(body, `class="fx-strip"`) {
		t.Error("with no inventory, / draws lanes, or partners' figures")
	}
	if sw := get(t, plain, "/sw.js"); strings.Contains(sw, `"landing"`) {
		t.Error("with no profile, /sw.js says the server opens / on an inventory")
	}
}

// TestLandingLanes (#430, #487): the lanes without JavaScript, as one GET
// form. The default order puts the lanes that share the yard's vocabulary
// first; every partner's lane reads the yard's; a move answers with a
// redirect to the moved chain, the yard's lane staying first; the yard's
// fields are the part; a choice of more than eight has a filter the
// server narrows by, keeping the pick in view; and the part that needs
// its trim or engine can't be told yet in the lane of the partner that
// lists its vehicle by engine, whose choice says what tells its options
// apart and that no pick makes it ready.
func TestLandingLanes(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, false)
	body := get(t, h, demoLanes)
	if got, want := laneOrderOf(body), []string{"yard", "demo-interchange", "demo-aces-shaped", "demo-ymm-marketplace"}; !slices.Equal(got, want) {
		t.Fatalf("the lanes: %q; want %q", got, want)
	}
	// The part opened is ready for every partner as the yard writes it,
	// and every lane reads the yard's: each is ready, though the
	// ACES-shaped receiver before the marketplace sends it without its
	// grade (#487).
	ok := `<p class="state ok"><span class="dot" aria-hidden="true"></span>Ready</p>`
	for _, id := range []string{"demo-interchange", "demo-aces-shaped", "demo-ymm-marketplace"} {
		if l := laneOf(body, id); !strings.Contains(l, ok) || !strings.Contains(l, `<p class="vh">Reads Your yard</p>`) {
			t.Errorf("%s: the part opened is not ready to send, or the lane does not read the yard's\n%s", id, l)
		}
	}
	if l := laneOf(body, "demo-aces-shaped"); !strings.Contains(l, `<p class="without">Sent without: Grade (B)</p>`) {
		t.Error("the ACES-shaped lane does not say it sends no grade, and which")
	}
	// The yard's lane stays first: no grip, no move, no link.
	if y := laneOf(body, "yard"); strings.Contains(y, `class="grip"`) || strings.Contains(y, `name="move"`) || strings.Contains(y, `name="link"`) {
		t.Errorf("the yard's lane can move, or be picked up\n%s", y)
	}
	for _, text := range []string{"Another part", "One that needs a fix", "One that needs its trim or engine"} {
		if hrefOf(body, text) == "" {
			t.Errorf("no %s", text)
		}
	}

	// A move: a redirect to the moved chain, announced.
	chain := hrefOf(body, "Another part")
	u, err := url.Parse(chain)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set(moveParam, "demo-interchange:right")
	status, hdr, _ := response(t, h, "GET", "/inventory?"+q.Encode(), nil)
	loc := hdr.Get("Location")
	if status != http.StatusSeeOther || !strings.Contains(loc, "lanes=yard%2Cdemo-aces-shaped%2Cdemo-interchange%2Cdemo-ymm-marketplace") || !strings.Contains(loc, "moved=demo-interchange") {
		t.Fatalf("Move right: %d to %s", status, loc)
	}
	moved := get(t, h, loc)
	if got := laneOrderOf(moved); !slices.Equal(got, []string{"yard", "demo-aces-shaped", "demo-interchange", "demo-ymm-marketplace"}) {
		t.Errorf("after Move right: %q", got)
	}
	if !strings.Contains(moved, `<p class="vh" role="status" data-live>demo-interchange is lane 3 of 4, reading Your yard.</p>`) {
		t.Error("the move is not said in the live region")
	}
	// The order is display only: every lane says what it said before.
	for _, id := range []string{"demo-interchange", "demo-aces-shaped", "demo-ymm-marketplace"} {
		if !strings.Contains(laneOf(moved, id), ok) {
			t.Errorf("after the move, %s is no longer ready", id)
		}
	}
	// Every partner here is invented, so none is set apart: no lane
	// says it.
	if strings.Contains(moved, ` · invented</p>`) {
		t.Error("a lane says its partner is invented, though none is real")
	}
	// The other part links open in the moved order (#432).
	for _, text := range []string{"Another part", "One that needs a fix", "One that needs its trim or engine"} {
		if href := hrefOf(moved, text); !strings.Contains(href, "lanes=yard%2Cdemo-aces-shaped%2Cdemo-interchange%2Cdemo-ymm-marketplace") {
			t.Errorf("%s, after the move: %s", text, href)
		}
	}

	// A lane moved to the first place lands after the yard's, which
	// stays the source; the yard's lane does not move, and an old link
	// that names it later draws it first.
	q.Set(moveParam, "demo-ymm-marketplace:0")
	_, hdr, _ = response(t, h, "GET", "/inventory?"+q.Encode(), nil)
	first := get(t, h, hdr.Get("Location"))
	if got := laneOrderOf(first); !slices.Equal(got, []string{"yard", "demo-ymm-marketplace", "demo-interchange", "demo-aces-shaped"}) || !strings.Contains(laneOf(first, "yard"), `<p class="reads src">Source: type or paste the part</p>`) {
		t.Fatalf("Move to the first place: %q", got)
	}
	q.Set(moveParam, "yard:right")
	if _, hdr, _ = response(t, h, "GET", "/inventory?"+q.Encode(), nil); !strings.Contains(hdr.Get("Location"), "lanes=yard%2Cdemo-interchange%2Cdemo-aces-shaped%2Cdemo-ymm-marketplace") || strings.Contains(hdr.Get("Location"), "moved=yard") {
		t.Errorf("Move the yard: to %s; want nothing moved", hdr.Get("Location"))
	}
	q.Del(moveParam)
	if got := laneOrderOf(get(t, h, "/inventory?demo=demo-yard&lanes=demo-interchange,yard,demo-aces-shaped")); !slices.Equal(got, []string{"yard", "demo-interchange", "demo-aces-shaped"}) {
		t.Errorf("an old link naming the yard second: %q", got)
	}

	// The leftmost lane's fields are the part: typed, it reads as its
	// part type, and the lanes after it read it.
	typed := get(t, h, "/inventory?demo=demo-yard&lanes=yard,demo-ymm-marketplace,demo-interchange,demo-aces-shaped&f.part_code=DEMO-ALT")
	yard := laneOf(typed, "yard")
	if !strings.Contains(yard, `name="f.part_code" value="DEMO-ALT"`) || !strings.Contains(yard, `>Reads as Alternator</p>`) {
		t.Errorf("the typed part code\n%s", yard)
	}
	if !strings.Contains(laneOf(typed, "demo-ymm-marketplace"), `<p class="slot-v">Charging &amp; Starting</p>`) {
		t.Error("the marketplace does not read the typed part as its category")
	}

	// A choice of more than eight has a filter; the server narrows it.
	// The interchange receiver picked up from the marketplace reads its
	// category as many interchange numbers.
	order := "yard,demo-ymm-marketplace,demo-interchange,demo-aces-shaped"
	base := "/inventory?demo=demo-yard&pickup=demo-interchange&lanes=" + order
	long := laneOf(get(t, h, base), "demo-interchange")
	m := regexp.MustCompile(`<label for="([^"]+)">Narrow the interchange numbers</label>\n(?s:.*?)-n">Showing all (\d+)</p>`).FindStringSubmatch(long)
	if m == nil {
		t.Fatalf("the marketplace's category reads as several interchange numbers, with no filter\n%.2000s", long)
	}
	n, _ := strconv.Atoi(m[2])
	if n <= choiceFilterAt {
		t.Fatalf("a filter on a choice of %d", n)
	}
	if !strings.Contains(long, `<p class="filter-n" id="`+m[1]+`-n">Showing all `+m[2]+`</p>`) || strings.Contains(long, `" hidden>`) {
		t.Error("unfiltered, the choice does not show all its options")
	}
	values := regexp.MustCompile(`<input type="radio" id="[^"]+" name="(pick\.[^"]+)" value="([^"]+)"`).FindAllStringSubmatch(long, -1)
	if len(values) != n {
		t.Fatalf("%d options; want %d", len(values), n)
	}
	field := strings.Replace(values[0][1], pickPrefix, filterPrefix, 1)
	narrowed := laneOf(get(t, h, base+"&"+url.Values{field: {values[1][2]}}.Encode()), "demo-interchange")
	if !strings.Contains(narrowed, `<details class="choice" open>`) || !strings.Contains(narrowed, `-n">Showing 1 of `+m[2]+`</p>`) || strings.Count(narrowed, `" hidden>`) != n-1 {
		t.Errorf("filtered to %s: not one option shown of %d", values[1][2], n)
	}
	kept := laneOf(get(t, h, base+"&"+url.Values{field: {values[1][2]}, values[0][1]: {values[0][2]}}.Encode()), "demo-interchange")
	if !strings.Contains(kept, `-n">Showing 2 of `+m[2]+`</p>`) || !regexp.MustCompile(`value="`+regexp.QuoteMeta(values[0][2])+`" aria-label="[^"]*" checked>`).MatchString(kept) {
		t.Error("a filter hides the pick made")
	}

	// The part that needs its trim or engine: the partner can't tell yet,
	// as its card says; the rule that waits on the decode needs the VIN;
	// its choice says what tells the base vehicles apart, and that no pick
	// makes the part ready.
	decode := get(t, h, hrefOf(body, "One that needs its trim or engine"))
	aces := laneOf(decode, "demo-aces-shaped")
	if !regexp.MustCompile(`<li class="lane st-maybe" id="lane\d" data-lane="demo-aces-shaped"`).MatchString(decode) {
		t.Error("the ACES-shaped lane of a part with no VIN is not drawn as can't tell yet")
	}
	for _, want := range []string{
		`<p class="state maybe"><span class="dot" aria-hidden="true"></span>Can’t tell yet</p>`,
		`<li class="rule is-maybe"><p class="need">VIN</p><p class="fix-do">`,
		`<span class="vh">Base vehicle id: one of 2 base vehicle ids: pick one. Told apart by Displacement (L)</span>`,
		`<span class="choice-by" aria-hidden="true">Told apart by Displacement (L)</span>`,
		`aria-label="DEMO-BV-1062, 2017 Ford F-150 · Displacement (L) 3.5"`,
		`aria-label="DEMO-BV-1063, 2017 Ford F-150 · Displacement (L) 5.0"`,
		`<p class="choice-note"><strong>No pick makes it ready.</strong> Only the VIN’s decode tells the trim or engine demo-aces-shaped needs: add the VIN.</p>`,
	} {
		if !strings.Contains(aces, want) {
			t.Errorf("the ACES-shaped lane of a part with no VIN lacks %s\n%s", want, aces)
		}
	}
	if strings.Contains(aces, "Narrow the") {
		t.Error("a choice of two has a filter")
	}
	if !strings.Contains(laneOf(decode, "yard"), `name="f.vin" value=""`) {
		t.Error("the part that needs its trim or engine has a VIN")
	}

	// Lanes picked up in a chain, each with its choices: every element
	// id stays the page's own.
	for _, row := range []string{"1", "423"} {
		page := get(t, h, "/inventory?demo=demo-yard&row="+row+"&lanes=yard,demo-ymm-marketplace,demo-interchange,demo-aces-shaped&pickup=demo-interchange,demo-aces-shaped")
		seen := map[string]bool{}
		for _, m := range regexp.MustCompile(`\sid="([^"]+)"`).FindAllStringSubmatch(page, -1) {
			if seen[m[1]] {
				t.Errorf("row %s, lanes picked up: id %q twice", row, m[1])
			}
			seen[m[1]] = true
		}
		if n := strings.Count(page, `<details class="choice"`); n == 0 {
			t.Errorf("row %s: lanes picked up hold no choice", row)
		}
	}

	// What the query asks is checked before anything is scored.
	for target, want := range map[string]int{
		"/inventory?demo=demo-yard&row=-1":                                                             http.StatusBadRequest,
		"/inventory?demo=demo-yard&row=x":                                                              http.StatusBadRequest,
		"/inventory?demo=demo-yard&row=2000":                                                           http.StatusNotFound,
		"/inventory?demo=demo-yard&f.vin=" + strings.Repeat("A", maxLaneValue+1):                       http.StatusBadRequest,
		"/inventory?demo=demo-yard&filter.yard.demo-yard-codes=" + strings.Repeat("A", maxLaneValue+1): http.StatusBadRequest,
		lanesPath + "?demo=demo-yard&f.part_code=" + strings.Repeat("A", maxLaneValue+1):               http.StatusBadRequest,
	} {
		if status, _, _ := response(t, h, "GET", target, nil); status != want {
			t.Errorf("GET %.80s: %d; want %d", target, status, want)
		}
	}
	// The last row is read directly.
	if last := get(t, h, "/inventory?demo=demo-yard&row=1999"); !strings.Contains(laneOf(last, "yard"), `name="f.stock_number"`) {
		t.Error("row 1999 opens on no part")
	}
}

// TestLandingSource (#430, #456, #540): a stock source's landing is
// Score it alone on a visit, scored on none: a source may be a live
// connector. A HEAD, and the lanes section, score nothing whatever they
// ask. Its Score it, a GET form, scores it whole once and says how long
// that took and when: a row a profile, the acceptance's own over the
// source, and its reasons; search engines are asked to keep none of it.
// The score is kept: the page's plain links (a reason, the page of its
// parts) read it, never the source, and none carries the score on. A
// vehicle's request is served short (stockRequestPath), never inline.
func TestLandingSource(t *testing.T) {
	d := embedded(t)
	h, tr := seedServer(t, d, true)
	ticks := []time.Time{time.Date(2026, 12, 17, 14, 2, 0, 0, time.UTC), time.Date(2026, 12, 17, 14, 2, 1, 200_000_000, time.UTC)}
	h.clock = func() time.Time {
		now := ticks[0]
		if len(ticks) > 1 {
			ticks = ticks[1:]
		}
		return now
	}
	body := get(t, h, "/inventory?source=demo-yard-stock")
	if len(heldOf(body)) != 0 || len(reasonsOf(body)) != 0 || strings.Contains(body, `class="fx-of"`) || strings.Contains(body, `class="lanes"`) {
		t.Error("a stock source's landing draws counts, or the lanes, on a plain visit")
	}
	if !strings.Contains(body, `<section class="fx-score" id="score" aria-labelledby="score-h">`+"\n"+`<h2 id="score-h">Not scored yet</h2>`) {
		t.Error("a stock source's landing does not say it is not scored yet")
	}
	// With no part typed, the lanes wait for one: no rule holds back a
	// part that is not there.
	lanes := get(t, h, "/inventory?source=demo-yard-stock&lanes=")
	if got := laneOrderOf(lanes); len(got) != 4 || got[0] != "yard" {
		t.Fatalf("the source's lanes: %q", got)
	}
	for _, lane := range []string{"demo-interchange", "demo-aces-shaped", "demo-ymm-marketplace"} {
		if l := laneOf(lanes, lane); !strings.Contains(l, `<p class="state maybe"><span class="dot" aria-hidden="true"></span>Waiting for a part</p>`) || strings.Contains(l, `<ul class="rules"`) {
			t.Errorf("%s, no part typed: not waiting for a part\n%s", lane, l)
		}
	}
	if !strings.Contains(body, `<form class="score-ask" method="get" action="/inventory#held">`+"\n"+`<input type="hidden" name="source" value="demo-yard-stock">`+"\n"+`<input type="hidden" name="score" value="1">`) ||
		!strings.Contains(body, `<select id="vocab-vehicle" name="vehicle_vocabulary">`) || !strings.Contains(body, `<button type="submit" class="go" aria-describedby="score-why">Score it</button>`) {
		t.Errorf("a stock source's landing offers no Score it with its vocabulary choice:\n%s", body)
	}
	if status, _, _ := response(t, h, "GET", "/inventory?source=demo-yard-stock&row=0", nil); status != http.StatusBadRequest {
		t.Errorf("a stock source's row: %d; want 400", status)
	}
	kept := sourceQuery(t, h, "demo-yard-stock").Encode()
	for _, m := range []string{"HEAD /inventory?source=demo-yard-stock&score=1", "GET " + lanesPath + "?source=demo-yard-stock&score=1"} {
		method, target, _ := strings.Cut(m, " ")
		if status, _, _ := response(t, h, method, target, nil); status != http.StatusOK || h.kept.get(kept) != nil {
			t.Errorf("%s: %d, and it scored the source; want 200 and no score", m, status)
		}
	}

	status, hdr, body := response(t, h, "GET", "/inventory?source=demo-yard-stock&score=1", nil)
	if status != http.StatusOK || hdr.Get("X-Robots-Tag") != "noindex, nofollow" {
		t.Errorf("the scored source: %d, X-Robots-Tag %q; want 200 and noindex, nofollow", status, hdr.Get("X-Robots-Tag"))
	}
	want, err := tr.Acceptance(context.Background(), contract.AcceptanceRequest{Stock: []string{"demo-yard-stock"}, Limit: contract.Value(int32(0))})
	if err != nil {
		t.Fatal(err)
	}
	took := `<time datetime="2026-12-17T14:02:01Z" title="14:02 UTC, 17 December 2026" data-ago data-age-ms="0"><span class="ago">just now</span><span class="abs">14:02 UTC, 17 December 2026</span></time><span class="stale-t" hidden>, may have changed</span></span> · 1.2 s`
	if !strings.Contains(body, took) {
		t.Errorf("the scored source does not say how long it took:\n%s", body)
	}
	// Beside it, the time the source says its rows are as of.
	if !strings.Contains(body, took+` · <span class="as-of">the source&#8217;s data as of <time datetime="2026-11-12">12 November 2026</time></span></p>`) {
		t.Error("the scored source does not say what its data is as of")
	}
	for _, m := range regexp.MustCompile(`<a href="([^"]*)"`).FindAllStringSubmatch(body, -1) {
		if u, err := url.Parse(html.UnescapeString(m[1])); err == nil && u.Query().Has(scoreParam) {
			t.Errorf("a link carries the score on: %s", m[1])
		}
	}
	// Each partner's row is the acceptance's own over the source, which
	// the page counts in its rows' own noun.
	if s := `<p class="fx-of">` + count(want.Total) + ` vehicles of stock source demo-yard-stock`; !strings.Contains(body, s) {
		t.Errorf("the scored source lacks %s", s)
	}
	held := heldOf(body)
	for _, p := range want.Profiles {
		if !slices.ContainsFunc(held, func(r heldRow) bool {
			return r.name == p.Name && r.held == p.Parts.Total-p.Parts.Accepted && r.total == p.Parts.Total
		}) {
			t.Errorf("%s's row is not %d held back of %d: %+v", p.Name, p.Parts.Total-p.Parts.Accepted, p.Parts.Total, held)
		}
	}
	// A reason opens over the score kept, reading nothing of the source,
	// and so does the page of its parts.
	reasons := reasonsOf(body)
	if len(reasons) == 0 {
		t.Fatal("the scored source lists no reason")
	}
	for _, r := range reasons {
		if u, err := url.Parse(r.href); err != nil || u.Query().Get("source") != "demo-yard-stock" || u.Query().Has("score") || u.Query().Has("row") {
			t.Errorf("a reason opens %s; want it on the source, unscored", r.href)
		}
	}
	last := reasons[len(reasons)-1]
	opened := get(t, h, last.href)
	if !strings.Contains(opened, took) || !strings.Contains(openReasonOf(opened), `<h2 id="reason-h">`+html.EscapeString(last.fix)+`</h2>`) {
		t.Errorf("%s: not the reason over the score kept", last.href)
	}
	if all := hrefOf(opened, "All "+count(len(partsOf(get(t, h, "/inventory?source=demo-yard-stock&fix="+last.id))))+" vehicles"); !strings.Contains(all, "fix="+last.id) || strings.Contains(all, "score=") {
		t.Errorf("%s links the page of its vehicles at %q", last.href, all)
	}
	// A vehicle's page links its own request, the vehicle's rows through
	// the source's vocabularies, never the whole source's, and its
	// commands fetch that request; it is served, never inline.
	var vin string
	if _, err := tr.Acceptance(context.Background(), contract.AcceptanceRequest{Stock: []string{"demo-yard-stock"}, Limit: contract.Value(int32(0)), Each: func(r contract.AcceptanceRowResult) error {
		if vin == "" && len(r.Fields["vin"]) == 17 {
			vin = r.Fields["vin"]
		}
		return nil
	}}); err != nil || vin == "" {
		t.Fatalf("the source's first VIN: %q, %v", vin, err)
	}
	page := get(t, h, "/inventory?source=demo-yard-stock&vehicle="+vin)
	if bodies := regexp.MustCompile(`with <a href="(`+regexp.QuoteMeta(stockRequestPath)+`[^"]*)">this body</a>`).FindAllStringSubmatch(page, -1); len(bodies) == 0 || strings.Contains(page, `with this body:`) {
		t.Errorf("the vehicle's requests: %d served, inline %v; want served, never inline", len(bodies), strings.Contains(page, `with this body:`))
	} else {
		target := html.UnescapeString(bodies[0][1])
		var req struct{ Rows []map[string]any }
		if err := json.Unmarshal([]byte(get(t, h, target)), &req); err != nil || len(req.Rows) == 0 || req.Rows[0]["vin"] != vin {
			t.Errorf("%s: %v, %d rows; want the vehicle's rows", target, err, len(req.Rows))
		}
		fetched := regexp.MustCompile(`curl -s (`+regexp.QuoteMeta("'http://example.com"+stockRequestPath)+`[^']*')`).FindAllStringSubmatch(html.UnescapeString(page), -1)
		if len(fetched) != 2 || strings.TrimPrefix(strings.Trim(fetched[0][1], "'"), "http://example.com") != target {
			t.Errorf("the vehicle's page's commands fetch %v; want its own request, %s, twice", fetched, target)
		}
	}
	if form := lanes[strings.Index(lanes, `<form class="chain"`):]; strings.Contains(form[:strings.Index(form, "</form>")], `name="score"`) {
		t.Error("the lanes' form carries the score on")
	}
	// Ten minutes on, the score kept says the source may have changed.
	h.clock = func() time.Time { return time.Date(2026, 12, 17, 14, 13, 30, 0, time.UTC) }
	if page := get(t, h, "/inventory?source=demo-yard-stock"); !strings.Contains(page, `<p class="took stale">`) || !strings.Contains(page, `<span class="ago">11 min ago</span>`) || !strings.Contains(page, `<span class="stale-t">, may have changed</span>`) {
		t.Error("a score 11 minutes old does not say the source may have changed")
	}
}

// TestLandingVehicles (#430): a Demo Yard vehicle's page, whose figures
// are those of the acceptance of its own rows, the request
// /ui/yard/request serves, each part opening in the lanes; and the
// parts with no VIN.
func TestLandingVehicles(t *testing.T) {
	d := embedded(t)
	h, tr := seedServer(t, d, false)
	const vin = "1GNAC2AA8FR100003"
	href := vehicleHref(nil, vin)
	page := get(t, h, href)
	if !strings.Contains(page, "<h1>2015 CHEVROLET Tahoe</h1>") || !strings.Contains(page, `<p class="back"><a href="/inventory">Fix first</a></p>`) {
		t.Errorf("%s: no heading 2015 CHEVROLET Tahoe, or no way back to the page", href)
	}
	rq := get(t, h, yardRequestPath+"?vehicle="+vin)
	var req struct {
		Rows         []map[string]string `json:"rows"`
		Vocabularies map[string]string   `json:"vocabularies"`
	}
	if err := json.Unmarshal([]byte(rq), &req); err != nil {
		t.Fatal(err)
	}
	ar := contract.AcceptanceRequest{Vocabularies: req.Vocabularies, Limit: contract.Value(int32(len(req.Rows)))}
	for _, r := range req.Rows {
		if r["vin"] != vin {
			t.Errorf("the vehicle's request holds a row of %s", r["vin"])
		}
		ar.Rows = append(ar.Rows, contract.AcceptanceRow{Fields: r})
	}
	a, err := tr.Acceptance(context.Background(), ar)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range a.Profiles {
		if !strings.Contains(page, `<span class="n">`+strconv.Itoa(p.Parts.Accepted)+`</span> <span class="of">of `+strconv.Itoa(p.Parts.Total)+` ready</span><span class="vh"> for `+p.Name) {
			t.Errorf("%s: %s's figure is not %d of %d", href, p.Name, p.Parts.Accepted, p.Parts.Total)
		}
	}
	if n := strings.Count(page, `<th scope="row" class="c-part">`); n != len(req.Rows) {
		t.Errorf("%s: %d parts drawn; want %d", href, n, len(req.Rows))
	}
	if !strings.Contains(page, `<a class="go-link" href="/v1/decode/`+vin+`">Its full decode (JSON)</a>`) {
		t.Errorf("%s: no link to its decode", href)
	}

	// Each part opens in the lanes: its row, the yard's lane holding its
	// stock number.
	parts := regexp.MustCompile(`<a class="word" href="(/inventory\?demo=demo-yard&amp;row=(\d+)#part)">`).FindAllStringSubmatch(page, -1)
	if len(parts) != len(req.Rows) {
		t.Fatalf("%s: %d parts link to the lanes; want %d", href, len(parts), len(req.Rows))
	}
	lanes := get(t, h, html.UnescapeString(parts[0][1]))
	if stock := req.Rows[0]["stock_number"]; !strings.Contains(laneOf(lanes, "yard"), `name="f.stock_number" value="`+stock+`"`) {
		t.Errorf("%s: the lanes do not hold its first part, %s", parts[0][1], stock)
	}

	if body := get(t, h, vehicleHref(nil, noVIN)); !strings.Contains(body, "<h1>Parts with no VIN</h1>") {
		t.Error("the parts with no VIN have no page")
	}
	if status, _, _ := response(t, h, "GET", vehicleHref(nil, "NOPE"), nil); status != http.StatusNotFound {
		t.Errorf("a vehicle the yard does not hold: %d; want 404", status)
	}

	// A part ready for every partner is one cell, which opens to each
	// partner's name for it and its request; every other cell links to
	// its fix's number in the list below.
	all := strings.Count(page, `<td class="cell accepted all" colspan="3"><details class="names"><summary>`)
	if n := strings.Count(page, `<span class="vh">: `+strings.Join([]string{a.Profiles[0].Name, a.Profiles[1].Name, a.Profiles[2].Name}, ", ")+`</span></summary>`); all == 0 || n != all {
		t.Errorf("%s: %d parts ready for all, %d naming their partners", href, all, n)
	}
	for _, p := range a.Profiles {
		if n := strings.Count(page, `<li><span class="pname">`+p.Name+`</span> <button type="button" class="verdict" popovertarget="`); n != all {
			t.Errorf("%s: %d parts ready for all say %s's name for them; want %d", href, n, p.Name, all)
		}
	}
	for _, m := range regexp.MustCompile(`<a class="fixref" href="#(fix-\d+)">`).FindAllStringSubmatch(page, -1) {
		if !strings.Contains(page, `<li class="vfix" id="`+m[1]+`">`) {
			t.Errorf("%s: a cell links to %s, which is no fix on the page", href, m[1])
		}
	}

}

// TestLandingSentWithout: a partner that does not carry a field the
// yard's row has says so in its lane, with the value it drops: the
// fender the yard says is a right one reaches the marketplace without
// its position, and no position the yard has is dropped silently.
func TestLandingSentWithout(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, false)
	body := get(t, h, "/inventory?demo=demo-yard&row=4")
	if !strings.Contains(laneOf(body, "yard"), "Stock number DEMO-24002-03") {
		t.Fatal("row 4 is not the right fender")
	}
	if l := laneOf(body, "demo-ymm-marketplace"); !strings.Contains(l, `<p class="without">Sent without: Interchange number (DEMO-11050), Position (right)</p>`) {
		t.Errorf("the marketplace's lane does not say it sends the fender without its position\n%s", l)
	}
}

// TestLandingYardPartFields: the yard's lane draws its part code and its
// interchange number whether or not the inventory reads them through a
// vocabulary. A source opened with no interchange vocabulary chosen holds
// the number a part's link carries as written, in its own field, which
// the lanes' form carries on; a partner lane says its part is in no
// vocabulary.
func TestLandingYardPartFields(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, true)
	body := get(t, h, "/inventory?source=demo-yard-stock&part_code=demo-yard-codes&f.interchange=73760&f.stock_number=HV416214")
	yard := laneOf(body, "yard")
	for _, want := range []string{
		`<label for="lane0-interchange">Interchange number</label>`,
		`<input id="lane0-interchange" name="f.interchange" value="73760"`,
		`<p class="hint" id="lane0-interchange-hint">Read as written: no vocabulary is chosen for interchange numbers</p>`,
		`<label for="lane0-part_code">Part code</label>`,
	} {
		if !strings.Contains(yard, want) {
			t.Errorf("the yard's lane lacks %s\n%s", want, yard)
		}
	}
	if l := laneOf(body, "demo-interchange"); !strings.Contains(l, "Your yard names its part in no vocabulary") {
		t.Errorf("the interchange receiver does not say why no part reached it\n%s", l)
	}
}

// TestLandingReasons (#432, #487): a lane that is not ready says why in
// its partner's own words, the fix sentence the page's list of reasons
// says for the same rule; an undecided rule says why it could not be
// decided. A reason code is the request popover's alone.
func TestLandingReasons(t *testing.T) {
	d := embedded(t)
	h, tr := seedServer(t, d, false)
	a, err := tr.Acceptance(context.Background(), demoYardRequest(t, demoYardBytes(t)))
	if err != nil {
		t.Fatal(err)
	}
	fixOf := func(profile, field string) contract.AcceptanceReason {
		for _, p := range a.Profiles {
			if p.Name != profile {
				continue
			}
			for _, r := range append(slices.Clone(p.Reasons), p.Undecided...) {
				if r.Field == field {
					return r
				}
			}
		}
		t.Fatalf("%s has no rule on %s", profile, field)
		return contract.AcceptanceReason{}
	}
	// A mirror the yard has not graded, which the marketplace needs.
	body := get(t, h, "/inventory?demo=demo-yard&row=19")
	grade := fixOf("demo-ymm-marketplace", "grade")
	// The lane leads the rule with the field it needs; the page's list
	// says the same fix, and, open, names the field to change.
	lane := `<p class="need">Grade</p><p class="fix-do">` + html.EscapeString(grade.Fix) + `</p></li>`
	l := laneOf(body, "demo-ymm-marketplace")
	if !strings.Contains(l, `<ul class="rules"`) || !strings.Contains(l, lane) {
		t.Errorf("the marketplace's lane does not say its fix as the page's reason does: want %s\n%s", lane, l)
	}
	fixes := get(t, h, "/inventory?demo=demo-yard")
	reasons := reasonsOf(fixes)
	if i := slices.IndexFunc(reasons, func(r pageReason) bool { return r.fix == grade.Fix && r.theirs == "" }); i < 0 {
		t.Errorf("no reason in the yard's records says the grade's fix as the lane does, %q: %+v", grade.Fix, reasons)
	} else if open := openReasonOf(get(t, h, reasons[i].href)); !strings.Contains(open, `<dd>The <strong>Grade</strong> field of each part, in your own system.</dd>`) {
		t.Errorf("the grade's reason, open, does not name the field the lane needs\n%.900s", open)
	}
	// The reason code is in the lane's request popover, and in no lane or
	// reason.
	if strings.Contains(body, `<span class="code">`+grade.Reason+`</span>`) || strings.Contains(fixes, `<span class="code">`+grade.Reason+`</span>`) {
		t.Errorf("a lane or a reason shows the reason code %s", grade.Reason)
	}
	if !strings.Contains(body, `<tr><td>After a fix: `+grade.Reason+`</td><td><code>.rows[0].verdicts[0].reasons[0].reason</code></td></tr>`) {
		t.Errorf("the lane's request popover does not give the reason code %s", grade.Reason)
	}
	// The part that needs its trim or engine says why it is undecided.
	decode := get(t, h, hrefOf(body, "One that needs its trim or engine"))
	why := whyText(contract.UndecidedNoDecode, "vehicle")
	if l := laneOf(decode, "demo-aces-shaped"); !strings.Contains(l, `<p class="fix-meta">`+html.EscapeString(why)+"</p>") {
		t.Errorf("the ACES-shaped lane does not say why it cannot judge the part (%q)\n%s", why, l)
	}
}

// TestLandingUnread (#432): a lane whose partner speaks a file no lane
// translates into, here one not loaded, still draws its part and vehicle
// slots, each "Not listed" with why; a lane picked up from it says where
// the name went.
func TestLandingUnread(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, false)
	input, err := h.landingDemo(demoYard)
	if err != nil {
		t.Fatal(err)
	}
	s, err := h.landingScore(httptest.NewRequest("GET", "/inventory", nil), input, 0)
	if err != nil {
		t.Fatal(err)
	}
	profiles := slices.Clone(s.profiles)
	i := slices.IndexFunc(profiles, func(p contract.AcceptanceProfile) bool { return p.Name == "demo-aces-shaped" })
	if i < 0 {
		t.Fatal("no demo-aces-shaped profile")
	}
	profiles[i].Vocabularies.Parts.Name = "demo-gone-parts"
	profiles[i].Vocabularies.Vehicles.Name = "demo-gone-vehicles"
	q := url.Values{"demo": {demoYard}, lanesParam: {"yard,demo-aces-shaped,demo-ymm-marketplace,demo-interchange"}, pickupParam: {"demo-ymm-marketplace"}}
	r := httptest.NewRequest("GET", "/inventory?"+q.Encode(), nil)
	lv, _, err := h.newLanes(r, q, input, profiles, s.row, landingPath)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := tpl.ExecuteTemplate(&b, "lanes", lv); err != nil {
		t.Fatal(err)
	}
	page := b.String()
	aces := laneOf(page, "demo-aces-shaped")
	for _, want := range []string{
		`<p class="slot-k">Part</p>` + "\n" + `<p class="slot-gap"><span class="gap-t">Not listed</span><span class="gap-why">demo-gone-parts is not loaded here, so no lane can write the part in it</span></p>`,
		`<p class="slot-k">Vehicle</p>` + "\n" + `<p class="slot-gap"><span class="gap-t">Not listed</span><span class="gap-why">demo-gone-vehicles is not loaded here, so no lane can write the vehicle in it</span></p>`,
	} {
		if !strings.Contains(aces, want) {
			t.Errorf("the lane on files not loaded lacks %s\n%s", want, aces)
		}
	}
	if l := laneOf(page, "demo-ymm-marketplace"); !strings.Contains(l, "demo-aces-shaped writes it on demo-gone-parts, which no lane reads from") {
		t.Errorf("the lane after it does not say where the part went\n%s", l)
	}

	// A lane on vPIC whose acceptance is refused gives the refusal as
	// why its vehicle slot holds nothing.
	ghost := profiles[i]
	ghost.Name = "demo-ghost"
	ghost.Vocabularies.Vehicles.Name = "vpic"
	q.Set(lanesParam, "yard,demo-ghost")
	lv, _, err = h.newLanes(httptest.NewRequest("GET", "/inventory?"+q.Encode(), nil), q, input, append(slices.Clone(profiles), ghost), s.row, landingPath)
	if err != nil {
		t.Fatal(err)
	}
	b.Reset()
	if err := tpl.ExecuteTemplate(&b, "lanes", lv); err != nil {
		t.Fatal(err)
	}
	l := laneOf(b.String(), "demo-ghost")
	m := regexp.MustCompile(`<p class="refusal">([^<]+)</p>`).FindStringSubmatch(l)
	if m == nil {
		t.Fatalf("an unknown profile's lane is not refused\n%s", l)
	}
	if want := `<p class="slot-k">Vehicle on vPIC</p>` + "\n" + `<p class="slot-gap"><span class="gap-t">Not read</span><span class="gap-why">` + m[1] + `</span></p>`; !strings.Contains(l, want) {
		t.Errorf("the refused lane's vehicle slot lacks %s\n%s", want, l)
	}
}

// TestLandingLongValue (#430): a cell longer than a lane may carry
// (maxLaneValue) is left out of the form, so the page never draws a
// form it then refuses: the lane says it is too long to carry, and the
// form sent again answers 200.
func TestLandingLongValue(t *testing.T) {
	d := embedded(t)
	_, l, h := seedBrowser(t, d, newDisk())
	lines, err := csv.NewReader(bytes.NewReader(demoYardBytes(t))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	at := slices.Index(lines[0], "Location")
	lines[1][at] = strings.Repeat("x", 310)
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	if err := w.WriteAll(lines[:3]); err != nil {
		t.Fatal(err)
	}
	if _, err := l.LoadInventory("long.csv", b.Bytes()); err != nil {
		t.Fatal(err)
	}
	body := get(t, h, "/inventory?file=long.csv&row=0")
	yard := laneOf(body, "yard")
	if strings.Contains(yard, `name="f.location"`) || !strings.Contains(yard, "Location too long to carry") {
		t.Fatalf("a 310-byte location: carried, or not said\n%s", yard)
	}
	// The form as a browser sends it again.
	q := url.Values{}
	for _, m := range regexp.MustCompile(`<input (?:type="hidden" )?(?:id="[^"]*" )?name="([^"]+)" value="([^"]*)"`).FindAllStringSubmatch(body, -1) {
		q.Add(html.UnescapeString(m[1]), html.UnescapeString(m[2]))
	}
	if q.Get("file") != "long.csv" || q.Get("f.stock_number") == "" {
		t.Fatalf("the form's fields: %v", q)
	}
	for _, target := range []string{"/inventory?" + q.Encode(), lanesPath + "?" + q.Encode()} {
		if status, _, page := response(t, h, "GET", target, nil); status != http.StatusOK {
			t.Errorf("the form sent again to %.40s: %d\n%.400s", target, status, page)
		}
	}
}

// TestLibraryLanding (#430): in the browser, a visitor's file opens the
// landing as the server's Demo Yard does: its figures are the browser's
// acceptance of the file, the server's own for the same rows.
func TestLibraryLanding(t *testing.T) {
	d := embedded(t)
	server, _ := seedServer(t, d, false)
	_, l, h := seedBrowser(t, d, newDisk())
	if _, err := l.LoadInventory("my-yard.csv", demoYardBytes(t)); err != nil {
		t.Fatal(err)
	}
	mine := get(t, h, "/inventory?file=my-yard.csv")
	demo := get(t, server, "/inventory?demo=demo-yard")
	if got, want := heldOf(mine), heldOf(demo); len(got) != 3 || !slices.Equal(got, want) {
		t.Errorf("the browser's figures %+v; want the server's %+v", got, want)
	}
	part := get(t, h, "/inventory?file=my-yard.csv&row=0")
	if got := laneOrderOf(part); len(got) != 4 || got[0] != "yard" {
		t.Errorf("the file's lanes: %q", got)
	}
	if !strings.Contains(mine, `<a href="/inventory?file=my-yard.csv" aria-current="page" title="your file, in this browser">`) {
		t.Error("the landing does not name the file")
	}
	// Nothing on it sends the file, or its name, to the server.
	for _, page := range []string{mine, part} {
		if regexp.MustCompile(`curl[^<]*(my-yard|` + regexp.QuoteMeta(landingRequestPath) + `)`).MatchString(page) {
			t.Error("the file's landing offers a command that sends the file to the server")
		}
	}
	// A bare / in the browser opens on the visitor's file, with the
	// server's Demo Yard a press away.
	home := get(t, h, "/inventory")
	for _, want := range []string{`<a href="/inventory?demo=demo-yard">The Demo Yard</a>`, `<a href="/inventory?file=my-yard.csv" aria-current="page" title="your file, in this browser">`} {
		if !strings.Contains(home, want) {
			t.Errorf("the browser's / lacks %s", want)
		}
	}
}

// TestWorkerLandingKeys: the worker routes the landing by the query keys
// it reads (worker.js's LANDING_KEYS and LANDING_PREFIXES), which are
// the landing's own (landingKeys, landingPrefixes).
func TestWorkerLandingKeys(t *testing.T) {
	js, err := os.ReadFile("static/worker.js")
	if err != nil {
		t.Fatal(err)
	}
	list := func(name string) []string {
		m := regexp.MustCompile(`(?m)^const ` + name + ` = \[([^\]]*)\];`).FindSubmatch(js)
		if m == nil {
			t.Fatalf("worker.js has no %s", name)
		}
		var out []string
		for _, q := range regexp.MustCompile(`'([^']*)'`).FindAllSubmatch(m[1], -1) {
			out = append(out, string(q[1]))
		}
		slices.Sort(out)
		return out
	}
	for name, want := range map[string][]string{"LANDING_KEYS": landingKeys, "LANDING_PREFIXES": landingPrefixes} {
		want = slices.Sorted(slices.Values(want))
		if got := list(name); !slices.Equal(got, want) {
			t.Errorf("worker.js's %s %q; want the landing's %q", name, got, want)
		}
	}
}

// TestLandingSourceChoice (#456): a link to a stock source alone opens on
// the vocabulary choice its rows say, so Score it scores what the link
// naming that choice scores; its selects show the choice.
func TestLandingSourceChoice(t *testing.T) {
	d := embedded(t)
	h0, _ := seedServer(t, d, false)
	y, err := h0.theYard()
	if err != nil {
		t.Fatal(err)
	}
	// The Demo Yard's rows with a VIN, as a stock source.
	var b strings.Builder
	b.WriteString(`{"format":1,"kind":"stock","name":"yard-own","version":"1","source":"yard","as_of":"2026-12-01"}` + "\n")
	for i, r := range y.rows {
		f := maps.Clone(r.Fields)
		vin, loc := f["vin"], f["location"]
		if vin == "" || loc == "" {
			continue
		}
		delete(f, "vin")
		delete(f, "location")
		line, err := json.Marshal(map[string]any{"id": "R" + strconv.Itoa(i), "vin": vin, "location": loc, "fields": f})
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	path := filepath.Join(t.TempDir(), "yard-own.jsonl")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	own, err := vocab.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nitrovin.NewTranslator(d, append(seedFiles(t, false), own...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	h := New(served{tr}, log.New(io.Discard, "", 0))
	cards := func(target string) []heldRow { return heldOf(get(t, h, target)) }
	bound := "/inventory?source=yard-own&part_code=" + demoYardVocabularies["part_code"] + "&interchange=" + demoYardVocabularies["interchange"] + "&vehicle_vocabulary=" + demoYardVocabularies["vehicle"] + "&score=1"
	want := cards(bound)
	if got := cards("/inventory?source=yard-own&score=1"); len(want) == 0 || !slices.Equal(got, want) {
		t.Errorf("the source alone scores %+v; want the bound link's %+v", got, want)
	}
	body := get(t, h, "/inventory?source=yard-own")
	for _, sel := range []string{`<option value="` + demoYardVocabularies["part_code"] + `" selected>`, `<option value="` + demoYardVocabularies["interchange"] + `" selected>`} {
		if !strings.Contains(body, sel) {
			t.Errorf("the choice does not show %s", sel)
		}
	}
}

// TestLandingInventedMixed: an invented partner says so in its own row
// of the partners' table, a pill, and a real one does not; the
// inventory's pill says only that the inventory is invented. A lane says
// its partner is invented only when invented and real partners mix.
func TestLandingInventedMixed(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, false)
	pilled := func(body, partner string) bool {
		return strings.Contains(body, `<span class="code">`+partner+`</span> <span class="pill">Invented</span>`)
	}
	body := get(t, h, "/inventory")
	if !strings.Contains(body, `<span class="vh">. Every value in it is invented</span>`) || strings.Contains(body, "every partner here") {
		t.Error("every partner invented: the inventory's pill does not say the inventory alone is invented")
	}
	for _, partner := range []string{"demo-interchange", "demo-aces-shaped", "demo-ymm-marketplace"} {
		if !pilled(body, partner) {
			t.Errorf("every partner invented: %s's row has no Invented pill", partner)
		}
	}
	if lanes := get(t, h, demoLanes); len(laneOrderOf(lanes)) != 4 || strings.Contains(lanes, ` · invented</p>`) {
		t.Error("every partner invented: a lane says so, though none is real")
	}

	// The marketplace made real: its note no longer says demo.
	dir := t.TempDir()
	entries, err := os.ReadDir(seedDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(seedDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if e.Name() == "demo-ymm-marketplace.jsonl" {
			b = regexp.MustCompile(`"note":"demo:[^"]*"`).ReplaceAll(b, []byte(`"note":"a year/make/model marketplace"`))
		}
		if err := os.WriteFile(filepath.Join(dir, e.Name()), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := vocab.Open(demoDir, dir)
	if err != nil {
		t.Fatal(err)
	}
	files = slices.DeleteFunc(files, func(f *vocab.File) bool { return f.Kind == vocab.KindCatalog || f.Kind == vocab.KindStock })
	tr, err := nitrovin.NewTranslator(d, files...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	real := New(served{tr}, log.New(io.Discard, "", 0))
	mixed, lanes := get(t, real, "/inventory"), get(t, real, demoLanes)
	for lane, invented := range map[string]bool{"demo-interchange": true, "demo-aces-shaped": true, "demo-ymm-marketplace": false} {
		if got := strings.Contains(laneOf(lanes, lane), ` · invented</p>`); got != invented {
			t.Errorf("real and invented partners mixed: %s's lane says invented %v; want %v", lane, got, invented)
		}
	}
	for partner, invented := range map[string]bool{"demo-interchange": true, "demo-aces-shaped": true, "demo-ymm-marketplace": false} {
		if got := pilled(mixed, partner); got != invented {
			t.Errorf("real and invented partners mixed: %s's row says invented %v; want %v", partner, got, invented)
		}
	}
	if !strings.Contains(mixed, `at list price. Every value in it is invented.</p>`) || strings.Contains(mixed, "every partner here") || strings.Contains(lanes, "every partner here") {
		t.Error("real and invented partners mixed: the page says every partner is invented, or not that the inventory is")
	}
}

// manyServer is seedServer with three more partners copied from the
// seed's, and one on a second part spine: seven partners.
func manyServer(t *testing.T, d *nitrovin.Decoder) *Handler {
	t.Helper()
	files, err := vocab.Open(demoDir, seedDir, filepath.Join("testdata", "partners"), filepath.Join("testdata", "otherspine"))
	if err != nil {
		t.Fatal(err)
	}
	files = slices.DeleteFunc(files, func(f *vocab.File) bool { return f.Kind == vocab.KindCatalog || f.Kind == vocab.KindStock })
	tr, err := nitrovin.NewTranslator(d, files...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	return New(served{tr}, log.New(io.Discard, "", 0))
}

// TestLandingLanesShown (#468): the order names the lanes shown. With
// none named, the yard's lane and three partners show, those on the
// yard's spine first; the rest wait in Add a partner, and every partner
// that reads the inventory still has its row on the inventory's page. A
// lane removed and one added are each a redirect to the changed chain,
// said in the live region.
func TestLandingLanesShown(t *testing.T) {
	d := embedded(t)
	h := manyServer(t, d)
	body := get(t, h, demoLanes)
	if got, want := laneOrderOf(body), []string{"yard", "demo-interchange", "demo-salvage-exchange", "demo-aces-shaped"}; !slices.Equal(got, want) {
		t.Fatalf("the default lanes: %q; want %q", got, want)
	}
	var adds []string
	for _, m := range regexp.MustCompile(`<button type="submit" class="add-btn" name="add" value="([^"]+)"`).FindAllStringSubmatch(body, -1) {
		adds = append(adds, m[1])
	}
	if want := []string{"demo-regional-parts-locator", "demo-ymm-marketplace", "demo-ymm-wholesale", "demo-aa-other-spine"}; !slices.Equal(adds, want) {
		t.Errorf("Add a partner: %q; want %q", adds, want)
	}
	if !strings.Contains(body, `Add a partner <span class="n-badge">4<span class="vh"> not shown</span></span>`) {
		t.Error("Add a partner does not count the partners not shown")
	}
	// The partner on another spine reads none of the yard: it has no
	// row among the partners' figures, but is said apart, with why.
	page := get(t, h, "/inventory")
	held := heldOf(page)
	if len(held) != 6 || slices.ContainsFunc(held, func(r heldRow) bool { return r.name == "demo-aa-other-spine" }) {
		t.Errorf("%d partners' figures: %+v; want the 6 that read the yard", len(held), held)
	}
	if _, unread, _ := strings.Cut(page, `<div class="unread" id="unread">`); !strings.Contains(unread, `<li data-partner="demo-aa-other-spine"><span class="code">demo-aa-other-spine</span>`) || !strings.Contains(unread, "so no part of it reaches that list.</li>") {
		t.Error("the partner on another spine is not said apart as one that can't read the inventory, with why")
	}
	if l := laneOf(body, "demo-salvage-exchange"); !strings.Contains(l, `<p class="kind is-long" id="lane2-kind">`) || !strings.Contains(l, `aria-expanded="false" aria-controls="lane2-kind" data-kind-more>more`) {
		t.Error("a long description is not clamped with its more")
	}
	if !strings.Contains(laneOf(body, "demo-interchange"), `<button type="button" class="api-btn icon" popovertarget="api-lane1" title="API call for demo-interchange"><span class="vh">API call for demo-interchange</span></button>`) {
		t.Error("a lane's API call is not its mark alone, named in hidden words and its title")
	}
	if strings.Contains(body, `name="drop" value="yard"`) {
		t.Error("the yard's lane can be removed")
	}

	chain := hrefOf(body, "Another part")
	u, err := url.Parse(chain)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set(dropParam, "demo-salvage-exchange")
	status, hdr, _ := response(t, h, "GET", "/inventory?"+q.Encode(), nil)
	loc := hdr.Get("Location")
	if status != http.StatusSeeOther || !strings.Contains(loc, "lanes=yard%2Cdemo-interchange%2Cdemo-aces-shaped#part") {
		t.Fatalf("Remove: %d to %s", status, loc)
	}
	removed := get(t, h, loc)
	if !strings.Contains(removed, `data-live>demo-salvage-exchange is removed: 2 partner lanes show, 5 to add.</p>`) {
		t.Error("the removal is not said in the live region")
	}
	q.Del(dropParam)
	// Adding a lane shown already changes nothing, and says nothing.
	q.Set(addParam, "demo-interchange")
	_, hdr, _ = response(t, h, "GET", "/inventory?"+q.Encode(), nil)
	same := get(t, h, hdr.Get("Location"))
	if got := laneOrderOf(same); !slices.Equal(got, laneOrderOf(body)) || strings.Contains(same, " is added") {
		t.Errorf("adding a lane shown already: %q, or it is said to be added", got)
	}
	q.Set(addParam, "demo-ymm-wholesale")
	_, hdr, _ = response(t, h, "GET", "/inventory?"+q.Encode(), nil)
	added := get(t, h, hdr.Get("Location"))
	if got := laneOrderOf(added); got[len(got)-1] != "demo-ymm-wholesale" || len(got) != 5 {
		t.Errorf("after Add: %q", got)
	}
	if !strings.Contains(added, `data-live>demo-ymm-wholesale is added: lane 5 of 5, reading Your yard.</p>`) {
		t.Error("the addition is not said in the live region")
	}

	// A lane on another spine: no translation is asked across spines, and
	// the gap says why in words.
	other := get(t, h, "/inventory?demo=demo-yard&row=1&lanes=yard,demo-aa-other-spine,demo-interchange")
	lane := laneOf(other, "demo-aa-other-spine")
	if !strings.Contains(lane, "Your yard writes it on demo-part-types; demo-other-parts maps onto demo-other-part-types, and no list bridges them") {
		t.Errorf("the lane on another spine\n%s", lane)
	}
	if strings.Contains(other, "to=demo-other-parts") || strings.Contains(lane, "crosses exactly one spine") {
		t.Error("a lane asks a translation across spines")
	}
	if !strings.Contains(lane, `<p class="kind" id="lane1-kind">Receiver on another spine (its own part list, test only)</p>`) {
		t.Errorf("the description is cut inside its brackets\n%s", lane[:min(len(lane), 1500)])
	}
}

// TestDefaultOrderSpines (#468): after the lanes sharing a list with the
// yard come those on the yard's spine, whichever spine that is.
func TestDefaultOrderSpines(t *testing.T) {
	a := func(id, list, spine string) *laneSpec {
		return &laneSpec{ID: id, Profile: true, Parts: []laneVocab{{Name: list, Spine: spine}}}
	}
	specs := []*laneSpec{
		{ID: yardLane, Parts: []laneVocab{{Name: "other-codes", Spine: "other"}}},
		a("aa-demo", "demo-list", "demo"), a("bb-other", "b-list", "other"), a("cc-other", "other-codes", "other"),
		{ID: "ab-spine", Profile: true, UnreadParts: &unreadFile{Name: "other", Kind: "spine"}},
	}
	if got, want := defaultOrder(specs), []string{"yard", "cc-other", "ab-spine", "bb-other", "aa-demo"}; !slices.Equal(got, want) {
		t.Errorf("a yard on another spine: %q; want %q", got, want)
	}
	if got, want := laneOrder("", specs), []string{"yard", "cc-other", "ab-spine", "bb-other"}; !slices.Equal(got, want) {
		t.Errorf("the default chain: %q; want %q", got, want)
	}
	// A fourth on the yard's spine: still three shown.
	four := append(slices.Clone(specs), a("dd-other", "d-list", "other"))
	if got, want := laneOrder("", four), []string{"yard", "cc-other", "ab-spine", "bb-other"}; !slices.Equal(got, want) {
		t.Errorf("four partners on the yard's spine: %q; want %q", got, want)
	}
	// Only two partners on the yard's spine: the chain stops at them
	// rather than fill from a spine no part of the yard's reaches.
	two := slices.Delete(slices.Clone(specs), 3, 4)
	if got, want := laneOrder("", two), []string{"yard", "ab-spine", "bb-other"}; !slices.Equal(got, want) {
		t.Errorf("two partners on the yard's spine: %q; want %q", got, want)
	}
	// None on it: the first three, so the page is not empty.
	none := []*laneSpec{specs[0], a("aa-demo", "demo-list", "demo"), a("bb-demo", "demo-list", "demo"),
		a("cc-demo", "demo-list", "demo"), a("dd-demo", "demo-list", "demo")}
	if got, want := laneOrder("", none), []string{"yard", "aa-demo", "bb-demo", "cc-demo"}; !slices.Equal(got, want) {
		t.Errorf("none on the yard's spine: %q; want %q", got, want)
	}
}

// howOf is lane id's "How we made this connection" dialog in body, its
// tags dropped and its words joined by " | "; "" when it has none.
func howOf(body, id string) string {
	// laneOf ends inside the lane's API call: the dialog comes after it.
	start := strings.Index(body, `data-lane="`+id+`"`)
	if start < 0 {
		return ""
	}
	lane := body[start+1:]
	if end := strings.Index(lane, ` data-lane="`); end >= 0 {
		lane = lane[:end]
	}
	m := regexp.MustCompile(`(?s)<div class="pop how" .*?<p class="flow-node"><span class="vh">Into .*?</p>`).FindString(lane)
	words := regexp.MustCompile(`\s*(?:<[^>]+>\s*)+`).ReplaceAllString(m, " | ")
	return html.UnescapeString(strings.Trim(words, " |"))
}

// TestLandingConnection (#487): every partner's lane opens how its
// connection to the lane it reads was made, the yard's, or the lane
// before it once picked up: a strand a name from that lane's names,
// meeting at the lane's rules and the staff review of the mappings
// crossed. A move draws a picked-up lane's from its new lane before; a
// lane that reads the yard's reads it wherever it stands.
func TestLandingConnection(t *testing.T) {
	h, _ := seedServer(t, embedded(t), false)
	body := get(t, h, demoLanes)
	if strings.Contains(laneOf(body, "yard"), `class="how-btn"`) || howOf(body, "yard") != "" {
		t.Error("the source lane, which reads none, has a connection")
	}
	for _, id := range []string{"demo-interchange", "demo-aces-shaped", "demo-ymm-marketplace"} {
		if !regexp.MustCompile(`<button type="button" class="how-btn" popovertarget="how-lane\d">How we made this connection<span class="vh">, from Your yard to `).MatchString(laneOf(body, id)) {
			t.Errorf("%s has no How we made this connection from the yard's lane", id)
		}
	}
	aces := howOf(body, "demo-aces-shaped")
	for _, want := range []string{
		"From | Your yard | demo-aces-shaped needs 2 things, one way for each: Part terminology id and Base vehicle id | Part terminology id |",
		"| Into | demo-aces-shaped",
		"Part terminology id | Took from Your yard | Part code DEMO-TRN | In demo-yard-codes | Read as | Transmission | On demo-part-types | Written as | DEMO-PT-0128 | In demo-aces-parts",
		// The lane read is the yard's, so the VIN's way forks from its square.
		"In demo-aces-parts | Base vehicle id | Took its VIN from Your yard | 1GNAC2AA8FR100003 | A VIN rides along every lane and wins | Decoded | 2015 Chevrolet Tahoe | On vPIC, data month ",
		"Written as | DEMO-BV-1049 | In demo-aces-vehicles",
		"Where they meet | Checked against demo-aces-shaped’s rules | Ready | Sent without: Grade (B) | Staff review | ",
		"Partly reviewed: 2 of 3 mappings were set by a person",
		"Part code DEMO-TRN | maps to | Transmission | Set by a person",
		"Transmission | maps to | DEMO-PT-0128 | Set by a person",
		"Chevrolet Tahoe | maps to | DEMO-BV-1049 | Automatic: not reviewed",
	} {
		if !strings.Contains(aces, want) {
			t.Errorf("the ACES-shaped lane's connection lacks %q\n%s", want, aces)
		}
	}
	if inter := howOf(body, "demo-interchange"); !strings.Contains(inter, "Interchange number | Carried as it was from Your yard | DEMO-12186 | The same list, demo-interchange-parts") {
		t.Errorf("the interchange lane's connection does not carry its number as it was\n%s", inter)
	} else if strings.Count(inter, "| From |") != 1 {
		t.Errorf("the interchange lane's connection draws the yard twice\n%s", inter)
	}

	// Moved after the ACES-shaped lane, the interchange lane still reads
	// the yard's; picked up, it reads the ACES-shaped lane, whose VIN way
	// starts at the yard's own square.
	q := url.Values{"lanes": {"yard,demo-interchange,demo-aces-shaped,demo-ymm-marketplace"}, moveParam: {"demo-interchange:right"}}
	_, hdr, _ := response(t, h, "GET", "/inventory?"+q.Encode(), nil)
	moved := get(t, h, hdr.Get("Location"))
	if inter := howOf(moved, "demo-interchange"); !strings.HasPrefix(inter, "How we made this connection | Close | From | Your yard |") {
		t.Errorf("after the move, the interchange lane's connection\n%s", inter)
	}
	up := get(t, h, "/inventory?demo=demo-yard&lanes=yard,demo-aces-shaped,demo-interchange,demo-ymm-marketplace&pickup=demo-interchange")
	inter := howOf(up, "demo-interchange")
	for _, want := range []string{
		"How we made this connection | Close | From | demo-aces-shaped |",
		"Took from demo-aces-shaped | Part terminology id DEMO-PT-0128 | In demo-aces-parts",
		"| Waits on a pick | One of 44 interchange numbers | From | Your yard | Make · Model | Took its VIN from Your yard |",
		"Checked against demo-interchange’s rules | After a fix | Needs: Interchange number, Grade |",
		"| Into | demo-interchange",
	} {
		if !strings.Contains(inter, want) {
			t.Errorf("the interchange lane picked up from the ACES-shaped lane: its connection lacks %q\n%s", want, inter)
		}
	}
}

// TestConnectionReview: the staff review reads each mapping crossed by
// its origin alone, and is done only when a person set every one.
func TestConnectionReview(t *testing.T) {
	person := cxMapping{From: "A", To: "B", How: originWords("curated"), Set: true}
	rule := cxMapping{From: "B", To: "C", How: originWords("derived")}
	for _, c := range []struct {
		name   string
		mapped [][]cxMapping
		done   bool
		text   string
	}{
		{"none", nil, false, "Nothing to review: no mapping made this connection"},
		{"one by a person", [][]cxMapping{{person}}, true, "Reviewed: its one mapping was set by a person"},
		{"one crossed twice", [][]cxMapping{{person}, {person}}, true, "Reviewed: its one mapping was set by a person"},
		{"by a person and a rule", [][]cxMapping{{person}, {rule}}, false, "Partly reviewed: 1 of 2 mappings were set by a person"},
		{"by a rule", [][]cxMapping{{rule}}, false, "Not reviewed: no mapping here was set by a person"},
	} {
		v := &laneView{DOMID: "lane1", Name: "p", State: "ok", StateText: "Ready"}
		for _, m := range c.mapped {
			v.Slots = append(v.Slots, slotView{Kind: "part", Label: "Part", Value: "x", mapped: m})
		}
		r := connection(v, "yard", "yard").Review
		if r.Done != c.done || r.Text != c.text {
			t.Errorf("%s: done %v, %q; want %v, %q", c.name, r.Done, r.Text, c.done, c.text)
		}
	}

	// A VIN's strand starts at the first lane's own square, after the
	// strands the lane before forks into; never when the lane before is
	// the first, or when no strand forks from it.
	vin := slotView{Kind: "vehicle", Label: "Vehicle", Value: "v", vin: true}
	part := slotView{Kind: "part", Label: "Part", Value: "x"}
	for _, c := range []struct {
		name, left string
		slots      []slotView
		forked     int
		sources    []string
	}{
		{"from a partner", "partner", []slotView{vin, part}, 1, []string{"", "yard"}},
		{"from the first lane", "yard", []slotView{vin, part}, 2, []string{"", ""}},
		{"only the VIN", "partner", []slotView{vin}, 1, []string{""}},
	} {
		cx := connection(&laneView{DOMID: "lane2", Name: "p", Slots: c.slots}, c.left, "yard")
		var sources []string
		for _, st := range cx.Strands {
			sources = append(sources, st.Source)
		}
		if cx.Forked != c.forked || !slices.Equal(sources, c.sources) || cx.Strands[0].Label != c.slots[len(c.slots)-1].Label {
			t.Errorf("%s: forked %d, sources %q, first %q; want %d, %q, %q", c.name, cx.Forked, sources, cx.Strands[0].Label, c.forked, c.sources, c.slots[len(c.slots)-1].Label)
		}
	}
	for origin, want := range map[string]string{"curated": "Set by a person", "derived": "Automatic: not reviewed", "seed": "Imported", "": "Its list does not say"} {
		if got := originWords(origin); got != want {
			t.Errorf("origin %q reads %q; want %q", origin, got, want)
		}
	}
}

// TestPartPage (#540): a request that names a part, or asks something
// of the lanes, is the page of that one part: the lanes and a way back
// to the inventory's page, none of its figures or reasons. The
// inventory's page draws no lanes.
func TestPartPage(t *testing.T) {
	h, _ := seedServer(t, embedded(t), false)
	for _, c := range []struct{ target, stock string }{
		{"/inventory?demo=demo-yard&row=3", "DEMO-24002-02"},
		{"/inventory?row=3", "DEMO-24002-02"},
		{"/inventory?demo=demo-yard&f.stock_number=TYPED-1&f.part_code=DEMO-ALT", "TYPED-1"},
		{"/inventory?demo=demo-yard&lanes=yard,demo-interchange", ""},
		{"/inventory?demo=demo-yard&pickup=demo-aces-shaped", ""},
		{"/inventory?demo=demo-yard&filter.yard.demo-yard-codes=alt", ""},
	} {
		body := get(t, h, c.target)
		if got := laneOrderOf(body); len(got) < 2 || got[0] != "yard" || !strings.Contains(body, `<section class="lanes" id="part" aria-labelledby="part-h">`) {
			t.Errorf("%s: the lanes %q; want the page of one part", c.target, got)
		}
		if !strings.Contains(body, `<main id="main" class="fx">`+"\n"+`<p class="back"><a href="/inventory?demo=demo-yard">Fix first</a></p>`) {
			t.Errorf("%s: no way back to the inventory's page", c.target)
		}
		for _, gone := range []string{`class="fx-strip"`, `id="reasons"`, `id="reason"`, `id="lp-h"`, `class="fx-part"`, `id="files"`} {
			if strings.Contains(body, gone) {
				t.Errorf("%s: the page of one part draws %s", c.target, gone)
			}
		}
		if c.stock != "" && !strings.Contains(laneOf(body, "yard"), `name="f.stock_number" value="`+c.stock+`"`) {
			t.Errorf("%s: the yard's lane does not hold %s", c.target, c.stock)
		}
	}
	for _, target := range []string{"/inventory", "/inventory?demo=demo-yard", "/inventory?demo=demo-yard&reason="} {
		body := get(t, h, target)
		if len(laneOrderOf(body)) != 0 || strings.Contains(body, `class="lanes"`) || strings.Contains(body, `class="back"`) {
			t.Errorf("%s draws the lanes, or a way back to itself", target)
		}
		if len(heldOf(body)) != 3 || len(partsOf(openReasonOf(body))) != fixPageParts {
			t.Errorf("%s: %d partners' figures, %d parts of the reason open; want 3 and %d", target, len(heldOf(body)), len(partsOf(openReasonOf(body))), fixPageParts)
		}
	}
}

// TestStockLabel (#540): a stock source whose header carries a label is
// called by it wherever the page names the inventory in a sentence,
// before it is scored and after, on the page of one part's way back and
// in a refusal; one with no label is "stock source <name>" as before.
// Its chip in the chooser says the same; its link carries its name.
func TestStockLabel(t *testing.T) {
	d := embedded(t)
	dir := t.TempDir()
	const label = `Smith & Sons' north shelf`
	for name, header := range map[string]string{
		"demo-labelled": `,"label":"Smith & Sons' north shelf"`,
		"demo-plain":    ``,
	} {
		stock := `{"format":1,"kind":"stock","name":"` + name + `","version":"1","source":"shelf","as_of":"2026-11-12","catalog":"demo-catalog","release":"DEMO-1","fields":["stock_number","vin","grade","price"]` + header + `}
{"id":"V-1","location":"demo-north","type":"alternator","number":"DEMO-1001","fields":{"stock_number":"V-1","vin":"1HGCM82633A004352","grade":"A","price":"80"}}
{"id":"V-2","location":"demo-north","part":{"spine":"demo-part-types","id":"headlamp"},"vehicle":{"make":"Studebaker","model":"Champion"},"year":1950,"fields":{"stock_number":"V-2"}}
`
		if err := os.WriteFile(filepath.Join(dir, name+".jsonl"), []byte(stock), 0o644); err != nil {
			t.Fatal(err)
		}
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
	said := html.EscapeString(label)
	for _, c := range []struct {
		source, name, other string
	}{
		{"demo-labelled", said, "stock source demo-labelled"},
		{"demo-plain", "stock source demo-plain", said},
	} {
		base := "/inventory?source=" + c.source + "&vehicle_vocabulary=demo-vehicles"
		unscored := get(t, h, base)
		if want := "<p>Scoring reads every part of " + c.name + " once, where it is loaded"; !strings.Contains(unscored, want) {
			t.Errorf("%s, not scored: the page lacks %q", c.source, want)
		}
		scored := get(t, h, base+"&score=1")
		if want := `<p class="fx-of">2 parts of ` + c.name; !strings.Contains(scored, want) {
			t.Errorf("%s, scored: the page lacks %q", c.source, want)
		}
		for where, body := range map[string]string{"not scored": unscored, "scored": scored} {
			// Outside the chooser, which lists every source, the page
			// names this one alone.
			if rest := regexp.MustCompile(`(?s)<nav class="choices".*?</nav>`).ReplaceAllString(body, ""); strings.Contains(rest, c.other) {
				t.Errorf("%s, %s: the page says %q outside the chooser", c.source, where, c.other)
			}
			// The chooser's chip says its label, else its name; its link
			// carries the name.
			chip := c.source
			if !strings.HasPrefix(c.name, "stock source ") {
				chip = c.name
			}
			if !regexp.MustCompile(`<a href="/inventory\?source=` + c.source + `" aria-current="page"[^>]*>(?:<svg.*?</svg>)*` + regexp.QuoteMeta(chip) + `<`).MatchString(body) {
				t.Errorf("%s, %s: its chip in the chooser does not say %q", c.source, where, chip)
			}
		}
		status, _, refused := response(t, h, "GET", base+"&reason=ff-nope", nil)
		if want := "Fix first of " + c.name + " holds no reason"; status != http.StatusNotFound || !strings.Contains(refused, want) {
			t.Errorf("%s, a reason it does not hold: %d; want 404 saying %q\n%.600s", c.source, status, want, refused)
		}
	}
}
