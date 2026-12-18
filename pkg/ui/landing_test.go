package ui

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"html"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
)

// hrefOf is the URL of the link whose text is text in body, unescaped; ""
// for none.
func hrefOf(body, text string) string {
	m := regexp.MustCompile(`href="([^"]*)"[^>]*>` + regexp.QuoteMeta(text) + `<`).FindStringSubmatch(body)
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

// TestLanding (#430, ADR 0031): with the seed loaded, / opens on the Demo
// Yard: one part read lane by lane, a card a profile whose figures are the
// acceptance's own over the whole yard, and its vehicles. Its request is
// the inventory's, and the worker's config sends the landing to the
// server. A query that asks the plate anything, and a server with no
// profile, get the plate.
func TestLanding(t *testing.T) {
	d := embedded(t)
	h, tr := seedServer(t, d, false)
	status, hdr, body := response(t, h, "GET", "/", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /: %d\n%.600s", status, body)
	}
	checkHTMLOf(t, "the landing", hdr, Release(tr.Info()))
	for _, want := range []string{
		"<title>One inventory, every partner&#39;s language · nitrovin</title>",
		`<section class="lanes" id="part" aria-labelledby="part-h">`,
		`<form class="chain" method="get" action="/#part" data-lanes`,
		`<section class="ready" aria-labelledby="ready-h">`,
		`<section class="vehicles" id="vehicles" aria-labelledby="veh-h">`,
		`/landing.css">`, `/landing.js" defer></script>`,
		`<li><a href="/?demo=demo-yard" aria-current="page">The Demo Yard <small>invented, 2,000 parts</small></a></li>`,
		`<li><a href="/?from.vin=">Decode a VIN</a></li>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the landing lacks %s", want)
		}
	}
	if strings.Contains(body, `id="vin-form"`) {
		t.Error("the landing draws the plate")
	}

	// Each partner's card says the acceptance's own counts.
	want, err := tr.Acceptance(context.Background(), demoYardRequest(t, demoYardBytes(t)))
	if err != nil {
		t.Fatal(err)
	}
	if len(want.Profiles) != 3 {
		t.Fatalf("the seed's profiles: %d; want 3", len(want.Profiles))
	}
	for i, p := range want.Profiles {
		for _, s := range []string{
			`<h3 id="p` + strconv.Itoa(i) + `-h" class="code">` + p.Name + `</h3>`,
			`<p class="big"><span class="n">` + count(p.Parts.Accepted) + `</span> <span class="unit">ready to send</span></p>` + "\n" + `<p class="of">of ` + count(p.Parts.Total) + ` parts</p>`,
			`<li><span class="sw b-held" aria-hidden="true"></span>` + count(p.Parts.Dropped) + ` after a fix</li>`,
			`<summary>What would make ` + count(p.Parts.Dropped) + ` more ready</summary>`,
			`<p class="money">` + wholeMoney(p.Dollars.Accepted) + ` of ` + wholeMoney(p.Dollars.Total) + ` list price is ready</p>`,
		} {
			if !strings.Contains(body, s) {
				t.Errorf("%s's card lacks %s", p.Name, s)
			}
		}
		for _, r := range p.Reasons {
			if r.Parts > 0 && !strings.Contains(body, `<p class="fix-do">`+html.EscapeString(r.Fix)+`</p>`) {
				t.Errorf("%s's fixes lack %q", p.Name, r.Fix)
			}
		}
	}

	// The inventory's request, the body to POST, answers the same.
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
	if len(sent.Rows) != want.Total || sent.Limit == nil || *sent.Limit != 0 || sent.Vocabularies["vehicle"] != "demo-yard-vehicles" {
		t.Errorf("the request: %d rows, limit %v, vocabularies %v; want the Demo Yard's %d, limit 0", len(sent.Rows), sent.Limit, sent.Vocabularies, want.Total)
	}

	// The worker sends the landing to the server.
	if sw := get(t, h, "/sw.js"); !strings.Contains(sw, `"landing":true`) {
		t.Error("/sw.js does not say the server opens / on its own inventory")
	}

	// The plate, asked for, is the plate.
	for _, target := range []string{"/?from.vin=", "/?from.vin=1FTEW1EG7FFA12345"} {
		if body := get(t, h, target); strings.Contains(body, `class="lanes"`) || !strings.Contains(body, `<form id="vin-form" class="plate-form"`) {
			t.Errorf("GET %s: not the plate", target)
		}
	}
	if body := get(t, h, "/?from.fitment.number="); strings.Contains(body, `class="lanes"`) {
		t.Error("part-number mode draws the landing")
	}

	// A server with no profile opens on the plate, and tells its worker so.
	bare, err := nitrovin.NewTranslator(d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bare.Close() })
	plain := New(served{bare}, log.New(io.Discard, "", 0)).WithWorker(Worker{Module: []byte("\x00asm"), Exec: []byte("// go")})
	if body := get(t, plain, "/"); strings.Contains(body, `class="lanes"`) || !strings.Contains(body, `id="vin-form"`) {
		t.Error("with no profile, / is not the plate")
	}
	if sw := get(t, plain, "/sw.js"); strings.Contains(sw, `"landing"`) {
		t.Error("with no profile, /sw.js says the server opens / on an inventory")
	}
}

// TestLandingLanes (#430): the lanes without JavaScript, as one GET form.
// The default order puts the lanes that share the yard's vocabulary first;
// a move answers with a redirect to the moved chain, whose new leftmost
// lane holds what it held; the leftmost lane's fields are the part; a
// choice of more than eight has a filter the server narrows by, keeping
// the pick in view; and the part that needs its trim or engine reads so
// in the lane of the partner that lists its vehicle by engine.
func TestLandingLanes(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, false)
	body := get(t, h, "/")
	if got, want := laneOrderOf(body), []string{"yard", "demo-interchange", "demo-aces-shaped", "demo-ymm-marketplace"}; !slices.Equal(got, want) {
		t.Fatalf("the lanes: %q; want %q", got, want)
	}
	// The part opened is ready for every partner as the yard writes it.
	// Read lane by lane it is ready for the first two; the ACES-shaped
	// receiver sends it without its grade, which the marketplace, reading
	// that lane, then needs.
	ok := `<p class="state ok"><span class="dot" aria-hidden="true"></span>Ready to send</p>`
	if !strings.Contains(laneOf(body, "demo-interchange"), ok) || !strings.Contains(laneOf(body, "demo-aces-shaped"), ok) {
		t.Error("the part opened is not ready to send in the first two lanes")
	}
	if l := laneOf(body, "demo-aces-shaped"); !strings.Contains(l, `<p class="without">Sent without: Grade</p>`) {
		t.Error("the ACES-shaped lane does not say it sends no grade")
	}
	if l := laneOf(body, "demo-ymm-marketplace"); !strings.Contains(l, `<p class="state wait"><span class="dot" aria-hidden="true"></span>Ready after a fix</p>`) || !strings.Contains(l, `<li>Grade</li>`) {
		t.Errorf("the marketplace, after a lane that drops the grade\n%s", l)
	}
	for _, text := range []string{"Show another part", "Show a part that needs a fix", "Show a part that needs its trim or engine"} {
		if hrefOf(body, text) == "" {
			t.Errorf("no %s", text)
		}
	}

	// A move: a redirect to the moved chain, announced.
	chain := hrefOf(body, "Show another part")
	u, err := url.Parse(chain)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set(moveParam, "demo-interchange:right")
	status, hdr, _ := response(t, h, "GET", "/?"+q.Encode(), nil)
	loc := hdr.Get("Location")
	if status != http.StatusSeeOther || !strings.Contains(loc, "lanes=yard%2Cdemo-aces-shaped%2Cdemo-interchange%2Cdemo-ymm-marketplace") || !strings.Contains(loc, "moved=demo-interchange") {
		t.Fatalf("Move right: %d to %s", status, loc)
	}
	moved := get(t, h, loc)
	if got := laneOrderOf(moved); !slices.Equal(got, []string{"yard", "demo-aces-shaped", "demo-interchange", "demo-ymm-marketplace"}) {
		t.Errorf("after Move right: %q", got)
	}
	if !strings.Contains(moved, `<p class="vh" role="status" data-live>demo-interchange is lane 3 of 4, reading demo-aces-shaped.</p>`) {
		t.Error("the move is not said in the live region")
	}
	// The partner cards stand in the lanes' order, and a synthetic
	// partner's lane says it is invented, as its card does (#432).
	var cards []string
	for _, m := range regexp.MustCompile(`<article class="card" aria-labelledby="p\d-h" data-partner="([^"]+)">`).FindAllStringSubmatch(moved, -1) {
		cards = append(cards, m[1])
	}
	if got := laneOrderOf(moved); !slices.Equal(cards, got[1:]) {
		t.Errorf("the cards %q; want the lanes' order %q", cards, got[1:])
	}
	if !strings.Contains(laneOf(moved, "demo-aces-shaped"), ` · invented</p>`) {
		t.Error("the ACES-shaped lane does not say it is invented")
	}
	// A fix's example parts open in the moved order (#432).
	egs := regexp.MustCompile(`<p class="eg">See one: <a href="([^"]+)"`).FindAllStringSubmatch(moved, -1)
	if len(egs) == 0 {
		t.Fatal("no fix's example part")
	}
	for _, m := range egs {
		if !strings.Contains(m[1], "lanes=yard%2cdemo-aces-shaped%2cdemo-interchange%2cdemo-ymm-marketplace") && !strings.Contains(html.UnescapeString(m[1]), "lanes=yard%2Cdemo-aces-shaped%2Cdemo-interchange%2Cdemo-ymm-marketplace") {
			t.Errorf("an example part after the move: %s", m[1])
			break
		}
	}

	// A lane moved first is the source, holding what it held.
	q.Set(moveParam, "demo-interchange:0")
	_, hdr, _ = response(t, h, "GET", "/?"+q.Encode(), nil)
	first := get(t, h, hdr.Get("Location"))
	src := laneOf(first, "demo-interchange")
	if got := laneOrderOf(first); len(got) == 0 || got[0] != "demo-interchange" || !strings.Contains(src, `<p class="reads src">Source: type or paste the part</p>`) {
		t.Fatalf("Move to the first place: %q", got)
	}
	ix := regexp.MustCompile(`name="f\.interchange" value="(DEMO-[0-9]+)"`).FindStringSubmatch(src)
	if ix == nil {
		t.Fatalf("the moved source lane holds no interchange number\n%s", src)
	}

	// The leftmost lane's fields are the part: typed, it reads as its
	// part type, and the lanes after it read it.
	typed := get(t, h, "/?demo=demo-yard&lanes=yard,demo-ymm-marketplace,demo-interchange,demo-aces-shaped&f.part_code=DEMO-ALT")
	yard := laneOf(typed, "yard")
	if !strings.Contains(yard, `name="f.part_code" value="DEMO-ALT"`) || !strings.Contains(yard, `>Reads as Alternator</p>`) {
		t.Errorf("the typed part code\n%s", yard)
	}
	if !strings.Contains(laneOf(typed, "demo-ymm-marketplace"), `<p class="slot-v">Charging &amp; Starting</p>`) {
		t.Error("the marketplace does not read the typed part as its category")
	}

	// A choice of more than eight has a filter; the server narrows it.
	order := "yard,demo-ymm-marketplace,demo-interchange,demo-aces-shaped"
	base := "/?demo=demo-yard&lanes=" + order
	long := laneOf(get(t, h, base), "demo-interchange")
	m := regexp.MustCompile(`<label for="([^"]+)">Narrow the (\d+) interchange numbers</label>`).FindStringSubmatch(long)
	if m == nil {
		t.Fatalf("the marketplace's category reads as several interchange numbers, with no filter\n%.2000s", long)
	}
	n, _ := strconv.Atoi(m[2])
	if n <= choiceFilterAt {
		t.Fatalf("a filter on a choice of %d", n)
	}
	if !strings.Contains(long, `<p class="filter-n" id="`+m[1]+`-n" role="status">Showing all `+m[2]+`</p>`) || strings.Contains(long, `" hidden>`) {
		t.Error("unfiltered, the choice does not show all its options")
	}
	values := regexp.MustCompile(`<input type="radio" id="[^"]+" name="(pick\.[^"]+)" value="([^"]+)"`).FindAllStringSubmatch(long, -1)
	if len(values) != n {
		t.Fatalf("%d options; want %d", len(values), n)
	}
	field := strings.Replace(values[0][1], pickPrefix, filterPrefix, 1)
	narrowed := laneOf(get(t, h, base+"&"+url.Values{field: {values[1][2]}}.Encode()), "demo-interchange")
	if !strings.Contains(narrowed, `<details class="choice" open>`) || !strings.Contains(narrowed, `role="status">Showing 1 of `+m[2]+`</p>`) || strings.Count(narrowed, `" hidden>`) != n-1 {
		t.Errorf("filtered to %s: not one option shown of %d", values[1][2], n)
	}
	kept := laneOf(get(t, h, base+"&"+url.Values{field: {values[1][2]}, values[0][1]: {values[0][2]}}.Encode()), "demo-interchange")
	if !strings.Contains(kept, `role="status">Showing 2 of `+m[2]+`</p>`) || !strings.Contains(kept, `value="`+values[0][2]+`" checked>`) {
		t.Error("a filter hides the pick made")
	}

	// The part that needs its trim or engine.
	decode := get(t, h, hrefOf(body, "Show a part that needs its trim or engine"))
	aces := laneOf(decode, "demo-aces-shaped")
	if !regexp.MustCompile(`<li class="lane st-decode" id="lane\d" data-lane="demo-aces-shaped"`).MatchString(decode) {
		t.Error("the ACES-shaped lane of a part with no VIN is not drawn as needing its trim or engine")
	}
	for _, want := range []string{
		`<p class="state decode"><span class="dot" aria-hidden="true"></span>Needs trim or engine</p>`,
		`<li class="need-decode">`,
		`One of 2 base vehicle ids: pick one`,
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

	// The yard's lane, read from a partner, holds two part lists, each a
	// choice: every element id stays the page's own.
	for _, row := range []string{"1", "423"} {
		page := get(t, h, "/?demo=demo-yard&row="+row+"&lanes=demo-ymm-marketplace,yard,demo-interchange,demo-aces-shaped")
		seen := map[string]bool{}
		for _, m := range regexp.MustCompile(`\sid="([^"]+)"`).FindAllStringSubmatch(page, -1) {
			if seen[m[1]] {
				t.Errorf("row %s, the yard read from the marketplace: id %q twice", row, m[1])
			}
			seen[m[1]] = true
		}
		if n := strings.Count(laneOf(page, "yard"), `<details class="choice"`); n != 2 {
			t.Errorf("row %s: the yard's lane holds %d choices; want its part code's and its interchange number's", row, n)
		}
	}

	// What the query asks is checked before anything is scored.
	for target, want := range map[string]int{
		"/?demo=demo-yard&row=-1":                                       http.StatusBadRequest,
		"/?demo=demo-yard&row=x":                                        http.StatusBadRequest,
		"/?demo=demo-yard&row=2000":                                     http.StatusNotFound,
		"/?demo=demo-yard&f.vin=" + strings.Repeat("A", maxLaneValue+1): http.StatusBadRequest,
		"/?demo=demo-yard&filter.yard.demo-yard-codes=" + strings.Repeat("A", maxLaneValue+1): http.StatusBadRequest,
		lanesPath + "?demo=demo-yard&f.part_code=" + strings.Repeat("A", maxLaneValue+1):      http.StatusBadRequest,
	} {
		if status, _, _ := response(t, h, "GET", target, nil); status != want {
			t.Errorf("GET %.80s: %d; want %d", target, status, want)
		}
	}
	// The last row is read directly.
	if last := get(t, h, "/?demo=demo-yard&row=1999"); !strings.Contains(laneOf(last, "yard"), `name="f.stock_number"`) {
		t.Error("row 1999 opens on no part")
	}
}

// TestLandingSource (#430): a stock source's landing is the lanes alone,
// scored on no visit: a source may be a live connector. Its counts are
// on its inventory page, one press away, and it opens on no row.
func TestLandingSource(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, true)
	body := get(t, h, "/?source=demo-yard-stock")
	if got := laneOrderOf(body); len(got) != 4 || got[0] != "yard" {
		t.Fatalf("the source's lanes: %q", got)
	}
	if strings.Contains(body, `<section class="ready" aria-labelledby="ready-h">`+"\n"+`<div class="sec-head">`+"\n"+`<h2 id="ready-h">Ready to send, partner by partner</h2>`+"\n"+`<p>All `) || strings.Contains(body, `class="card"`) {
		t.Error("a stock source's landing draws counts")
	}
	if !strings.Contains(body, `<a href="/ui/inventory?source=demo-yard-stock">Score every part of stock source demo-yard-stock</a>`) {
		t.Error("a stock source's landing does not link its counts")
	}
	if status, _, _ := response(t, h, "GET", "/?source=demo-yard-stock&row=0", nil); status != http.StatusBadRequest {
		t.Errorf("a stock source's row: %d; want 400", status)
	}
}

// TestLandingVehicles (#430): the Demo Yard's vehicles, a card each with
// a dot a part a partner; a vehicle's page, whose figures are those of
// the acceptance of its own rows, the request /ui/yard/request serves;
// the parts with no VIN; and a make's vehicles.
func TestLandingVehicles(t *testing.T) {
	d := embedded(t)
	h, tr := seedServer(t, d, false)
	body := get(t, h, "/")
	cards := regexp.MustCompile(`<h3><a href="(/\?vehicle=[^"]+)">([^<]+)</a></h3>`).FindAllStringSubmatch(body, -1)
	if len(cards) != cardsPage {
		t.Fatalf("%d vehicle cards; want %d", len(cards), cardsPage)
	}
	if n := strings.Count(body, `<ul class="dotrows" aria-label="Ready, by partner">`); n != cardsPage {
		t.Errorf("%d cards with dot rows; want %d", n, cardsPage)
	}
	href := html.UnescapeString(cards[0][1])
	vin := strings.TrimPrefix(href, "/?vehicle=")
	page := get(t, h, href)
	if !strings.Contains(page, "<h1>"+cards[0][2]+"</h1>") {
		t.Errorf("%s: no heading %s", href, cards[0][2])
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
	if !strings.Contains(page, `<a class="go-link" href="/?from.vin=`+vin+`">Its full decode</a>`) {
		t.Errorf("%s: no link to its decode", href)
	}

	// Each part opens in the lanes: its row, the yard's lane holding its
	// stock number.
	parts := regexp.MustCompile(`<a class="word" href="(/\?demo=demo-yard&amp;row=(\d+)#part)">`).FindAllStringSubmatch(page, -1)
	if len(parts) != len(req.Rows) {
		t.Fatalf("%s: %d parts link to the lanes; want %d", href, len(parts), len(req.Rows))
	}
	lanes := get(t, h, html.UnescapeString(parts[0][1]))
	if stock := req.Rows[0]["stock_number"]; !strings.Contains(laneOf(lanes, "yard"), `name="f.stock_number" value="`+stock+`"`) {
		t.Errorf("%s: the lanes do not hold its first part, %s", parts[0][1], stock)
	}

	if body := get(t, h, vehicleHref(noVIN)); !strings.Contains(body, "<h1>Parts with no VIN</h1>") {
		t.Error("the parts with no VIN have no page")
	}
	if status, _, _ := response(t, h, "GET", vehicleHref("NOPE"), nil); status != http.StatusNotFound {
		t.Errorf("a vehicle the yard does not hold: %d; want 404", status)
	}

	// A make's vehicles are that make's.
	mk := regexp.MustCompile(`<li><a href="(/\?make=[^"]+)">([^<]+) <span class="count">(\d+)</span></a></li>`).FindStringSubmatch(body)
	if mk == nil {
		t.Fatal("no make to filter by")
	}
	only := get(t, h, html.UnescapeString(mk[1]))
	if !strings.Contains(only, mk[2]+` vehicles <span class="count">`+mk[3]+`</span>`) {
		t.Errorf("%s: not %s's %s vehicles", mk[1], mk[2], mk[3])
	}
	for _, c := range regexp.MustCompile(`<h3><a href="/\?vehicle=[^"]+">([^<]+)</a></h3>`).FindAllStringSubmatch(only, -1) {
		if !strings.Contains(c[1], mk[2]) {
			t.Errorf("%s lists %s", mk[1], c[1])
		}
	}
}

// TestLandingReasons (#432): a lane that is not ready says why in its
// partner's own words, the fix sentence its card says for the same rule;
// an undecided rule says why it could not be decided, as the card does.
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
	body := get(t, h, "/")
	// The marketplace, reading a lane that drops the grade, needs it.
	grade := fixOf("demo-ymm-marketplace", "grade")
	rule := `<p class="fix-do">` + html.EscapeString(grade.Fix) + `</p>` + "\n" + `<p class="fix-meta"><span class="code">` + grade.Reason + `</span> · Grade`
	if l := laneOf(body, "demo-ymm-marketplace"); !strings.Contains(l, `<ul class="rules"`) || !strings.Contains(l, rule) {
		t.Errorf("the marketplace's lane does not say its fix as its card does: want %s\n%s", rule, l)
	}
	if !strings.Contains(body, rule) || strings.Count(body, rule) < 2 {
		t.Errorf("the card and the lane do not say the grade's fix alike: %d times", strings.Count(body, rule))
	}
	// The part that needs its trim or engine says why it is undecided.
	decode := get(t, h, hrefOf(body, "Show a part that needs its trim or engine"))
	why := whyText(contract.UndecidedNoDecode, "vehicle")
	if l := laneOf(decode, "demo-aces-shaped"); !strings.Contains(l, " · "+html.EscapeString(why)+"</p>") {
		t.Errorf("the ACES-shaped lane does not say why it cannot judge the part (%q)\n%s", why, l)
	}
}

// TestLandingUnread (#432): a lane whose partner speaks a file no lane
// translates into, here one not loaded, still draws its part and vehicle
// slots, each "Not listed" with why; the lane reading it says where the
// name went.
func TestLandingUnread(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, false)
	input, err := h.landingDemo(demoYard)
	if err != nil {
		t.Fatal(err)
	}
	s, err := h.landingScore(context.Background(), input, 0)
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
	q := url.Values{"demo": {demoYard}, lanesParam: {"yard,demo-aces-shaped,demo-ymm-marketplace,demo-interchange"}}
	r := httptest.NewRequest("GET", "/?"+q.Encode(), nil)
	lv, _, err := h.newLanes(r, q, input, profiles, s.row, homePath)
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
	lv, _, err = h.newLanes(httptest.NewRequest("GET", "/?"+q.Encode(), nil), q, input, append(slices.Clone(profiles), ghost), s.row, homePath)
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
	body := get(t, h, "/?file=long.csv&row=0")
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
	for _, target := range []string{"/?" + q.Encode(), lanesPath + "?" + q.Encode()} {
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
	mine := get(t, h, "/?file=my-yard.csv")
	demo := get(t, server, "/?demo=demo-yard")
	figures := regexp.MustCompile(`<p class="big"><span class="n">[0-9,]+</span>`)
	if got, want := figures.FindAllString(mine, -1), figures.FindAllString(demo, -1); len(got) != 3 || !slices.Equal(got, want) {
		t.Errorf("the browser's figures %q; want the server's %q", got, want)
	}
	if got := laneOrderOf(mine); len(got) != 4 || got[0] != "yard" {
		t.Errorf("the file's lanes: %q", got)
	}
	if !strings.Contains(mine, `<strong>my-yard.csv</strong>`) {
		t.Error("the landing does not name the file")
	}
	// Nothing on it sends the file, or its name, to the server.
	if strings.Contains(mine, landingRequestPath) {
		t.Error("the file's landing offers a command that sends the file to the server")
	}
	// A bare / in the browser opens on the visitor's file, with the
	// server's Demo Yard a press away.
	home := get(t, h, "/")
	for _, want := range []string{`<strong>my-yard.csv</strong>`, `<a href="/?demo=demo-yard">The Demo Yard <small>invented</small></a>`, `<a href="/?file=my-yard.csv" aria-current="page">my-yard.csv`} {
		if !strings.Contains(home, want) {
			t.Errorf("the browser's / lacks %s", want)
		}
	}
}
