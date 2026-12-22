package ui

import (
	"context"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// stateOf is the state lane id says in body: its words, "" for none.
func stateOf(body, id string) string {
	m := regexp.MustCompile(`<p class="state [a-z]+"><span class="dot" aria-hidden="true"></span>([^<]+)</p>`).FindStringSubmatch(laneOf(body, id))
	if m == nil {
		return ""
	}
	return m[1]
}

// TestLanesFromYard (#487): every partner's lane reads the yard's, so its
// verdict is the API's for the same row, which its card counts, whatever
// the lanes' order: over Demo Yard rows of every kind (ready everywhere,
// ready for some, after a fix, can't tell yet, and needing its trim or
// engine) and several orders.
func TestLanesFromYard(t *testing.T) {
	d := embedded(t)
	h, tr := seedServer(t, d, false)
	req := demoYardRequest(t, demoYardBytes(t))
	req.Limit = contract.Value(int32(contract.MaxAcceptanceLimit))
	a, err := tr.Acceptance(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	// The first row of each kind, then a few more.
	var rows []int
	for _, keep := range []func(contract.AcceptanceRowResult) bool{
		readyEverywhere, mixed, needsDecode,
		func(r contract.AcceptanceRowResult) bool {
			return !slices.ContainsFunc(r.Verdicts, func(v contract.AcceptanceVerdict) bool { return v.Verdict == contract.VerdictAccepted })
		},
		func(r contract.AcceptanceRowResult) bool {
			return slices.ContainsFunc(r.Verdicts, func(v contract.AcceptanceVerdict) bool { return v.Verdict == contract.VerdictUnknown })
		},
	} {
		if i := slices.IndexFunc(a.Rows, keep); i >= 0 && !slices.Contains(rows, a.Rows[i].Row) {
			rows = append(rows, a.Rows[i].Row)
		}
	}
	rows = append(rows, 5, 17, 423)
	var names []string
	for _, p := range a.Profiles {
		names = append(names, p.Name)
	}
	orders := [][]string{names, {names[2], names[0], names[1]}, {names[1], names[2], names[0]}}
	seen := map[string]bool{}
	for _, row := range rows {
		r := a.Rows[slices.IndexFunc(a.Rows, func(r contract.AcceptanceRowResult) bool { return r.Row == row })]
		for _, order := range orders {
			body := get(t, h, "/inventory?demo=demo-yard&row="+strconv.Itoa(row)+"&lanes="+url.QueryEscape("yard,"+strings.Join(order, ",")))
			for i, p := range a.Profiles {
				_, want := verdictState(r.Verdicts[i].Verdict)
				seen[want] = true
				if got := stateOf(body, p.Name); got != want {
					t.Errorf("row %d, lanes %q: %s's lane says %q; the API says %q (%s)", row, order, p.Name, got, want, r.Verdicts[i].Verdict)
				}
			}
		}
	}
	if len(seen) != 3 {
		t.Errorf("the rows checked give the states %v; want all three", seen)
	}
}

// TestLanesPickUp (#487): a lane from the third place on picks up from
// the lane before it by its link, a toggle button named in words, a
// form's submit button that answers with a redirect, said in the live
// region; the lane then says so in its head and reads that lane, as the
// chain did: a grade the lane before does not carry is gone. Pressed
// again, it reads the yard's again. The first partner's lane, whose lane
// before is the yard's, has no link, and a pick-up of it is dropped.
func TestLanesPickUp(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, false)
	base := url.Values{"demo": {demoYard}, lanesParam: {"yard,demo-interchange,demo-aces-shaped,demo-ymm-marketplace"}}
	body := get(t, h, "/inventory?"+base.Encode())
	if strings.Contains(laneOf(body, "demo-interchange"), `name="link"`) {
		t.Error("the first partner's lane, after the yard's, has a link")
	}
	off := `<button type="submit" class="link" name="link" value="demo-ymm-marketplace" aria-pressed="false" title="demo-ymm-marketplace reads demo-aces-shaped">`
	if !strings.Contains(laneOf(body, "demo-ymm-marketplace"), off) || !strings.Contains(laneOf(body, "demo-ymm-marketplace"), `<span class="vh">demo-ymm-marketplace reads demo-aces-shaped</span></button>`) {
		t.Errorf("the marketplace's link is not a toggle named in words\n%s", laneOf(body, "demo-ymm-marketplace"))
	}

	q := url.Values{}
	for k, v := range base {
		q[k] = v
	}
	q.Set(linkParam, "demo-ymm-marketplace")
	status, hdr, _ := response(t, h, "GET", "/inventory?"+q.Encode(), nil)
	loc := hdr.Get("Location")
	if status != http.StatusSeeOther || !strings.Contains(loc, "pickup=demo-ymm-marketplace") || !strings.Contains(loc, "linked=demo-ymm-marketplace") {
		t.Fatalf("the marketplace's link: %d to %s", status, loc)
	}
	up := get(t, h, loc)
	lane := laneOf(up, "demo-ymm-marketplace")
	for _, want := range []string{
		`<li class="lane is-up st-wait" id="lane3" data-lane="demo-ymm-marketplace"`,
		`aria-pressed="true"`,
		`<span>Picked up: reads <strong>demo-aces-shaped</strong></span></p>`,
		// The grade the yard has is lost on the way, no fix of the yard's.
		`<li class="rule"><p class="need">Grade</p><p class="fix-do">demo-aces-shaped sends no grade, so the yard’s never reaches demo-ymm-marketplace.</p></li>`,
	} {
		if !strings.Contains(up, want) && !strings.Contains(lane, want) {
			t.Errorf("the marketplace picked up lacks %s\n%s", want, lane)
		}
	}
	if !strings.Contains(up, `data-live>demo-ymm-marketplace reads demo-aces-shaped.</p>`) || !strings.Contains(up, `<input type="hidden" name="pickup" value="demo-ymm-marketplace">`) {
		t.Error("the pick-up is not said, or the form does not carry it")
	}
	if strings.Contains(lane, "Grade the part") {
		t.Errorf("the marketplace picked up asks the yard to grade a graded part\n%s", lane)
	}
	// The lanes it does not touch still read the yard's.
	if stateOf(up, "demo-aces-shaped") != "Ready" || stateOf(up, "demo-interchange") != "Ready" {
		t.Error("picking up one lane changed another's verdict")
	}

	// Pressed again, it reads the yard's.
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatal(err)
	}
	q = u.Query()
	q.Del("linked")
	q.Set(linkParam, "demo-ymm-marketplace")
	_, hdr, _ = response(t, h, "GET", "/inventory?"+q.Encode(), nil)
	again := get(t, h, hdr.Get("Location"))
	if strings.Contains(hdr.Get("Location"), "pickup=") || stateOf(again, "demo-ymm-marketplace") != "Ready" || !strings.Contains(again, `data-live>demo-ymm-marketplace reads Your yard.</p>`) {
		t.Errorf("the link pressed again: %s", hdr.Get("Location"))
	}

	// A lane picked up and moved to the first partner's place reads the
	// yard's, and its pick-up is dropped.
	q = u.Query()
	q.Del("linked")
	q.Set(moveParam, "demo-ymm-marketplace:1")
	_, hdr, _ = response(t, h, "GET", "/inventory?"+q.Encode(), nil)
	if loc := hdr.Get("Location"); strings.Contains(loc, "pickup=") {
		t.Errorf("moved to the first partner's place, the lane keeps its pick-up: %s", loc)
	}
	// So does one named there by a link.
	if b := get(t, h, "/inventory?demo=demo-yard&lanes=yard,demo-ymm-marketplace&pickup=demo-ymm-marketplace"); strings.Contains(b, "Picked up") {
		t.Error("the first partner's lane is picked up from the yard's")
	}
}

// TestLanesPickUpWaits (#503): in a lane picked up from one whose name
// waits on a pick, only a rule on a name says it waits on that pick: a
// part code or interchange number, a vehicle. A rule on a grade, a price
// or a position keeps its own fix, the yard's to make.
func TestLanesPickUpWaits(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, false)
	waits := regexp.MustCompile(`<p class="need">([^<]+)</p><p class="fix-do">Waits on a pick in `)
	names := map[string]bool{"Vehicle": true, "Category": true, "Interchange number": true, "Part terminology id": true}
	for _, row := range []string{"19", "20", "29"} {
		body := get(t, h, "/inventory?demo=demo-yard&row="+row+"&lanes=yard,demo-aces-shaped,demo-interchange,demo-ymm-marketplace&pickup=demo-interchange,demo-ymm-marketplace")
		for _, id := range []string{"demo-interchange", "demo-ymm-marketplace"} {
			for _, m := range waits.FindAllStringSubmatch(laneOf(body, id), -1) {
				if !names[m[1]] {
					t.Errorf("row %s, %s: a rule on %s says it waits on a pick\n%s", row, id, m[1], laneOf(body, id))
				}
			}
		}
		// Row 19's mirror has no grade in the yard: grading it is the fix.
		if row == "19" {
			if l := laneOf(body, "demo-ymm-marketplace"); !strings.Contains(l, `<p class="need">Grade</p><p class="fix-do">Grade the part: A, B or C.</p>`) {
				t.Errorf("row 19: the marketplace does not ask for the grade the yard lacks\n%s", l)
			}
		}
	}
}

// TestLanesPicked (#487): a pick in a lane that reads the yard's names the
// part, marked "picked, not confirmed", and changes no verdict: the lane
// says what the card says. Its choice says that nothing in the list
// tells its options apart, and that the part is ready once its own record
// names the right one.
func TestLanesPicked(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, false)
	base := "/inventory?demo=demo-yard&row=5"
	body := get(t, h, base)
	lane := laneOf(body, "demo-interchange")
	before := stateOf(body, "demo-interchange")
	m := regexp.MustCompile(`<input type="radio" id="[^"]+" name="(pick\.demo-interchange\.[^"]+)" value="([^"]+)"`).FindStringSubmatch(lane)
	if m == nil || before != "After a fix" {
		t.Fatalf("row 5: no interchange number to pick, or the lane says %q\n%s", before, lane)
	}
	for _, want := range []string{
		`<span class="choice-by" aria-hidden="true">Nothing in demo-interchange-parts tells them apart</span>`,
		`<p class="choice-note"><strong>A pick is not confirmed.</strong> It changes no verdict: the part is ready for demo-interchange once its own record names the right one.</p>`,
	} {
		if !strings.Contains(lane, want) {
			t.Errorf("the interchange numbers' choice lacks %s", want)
		}
	}
	picked := get(t, h, base+"&"+url.Values{m[1]: {m[2]}}.Encode())
	if got := stateOf(picked, "demo-interchange"); got != before {
		t.Errorf("after a pick the lane says %q; want %q, as before", got, before)
	}
	if l := laneOf(picked, "demo-interchange"); !strings.Contains(l, `<p class="picked">Picked, not confirmed</p>`) || !strings.Contains(l, `, your pick, not confirmed, one of 24 interchange numbers. Nothing in demo-interchange-parts tells them apart</span>`) {
		t.Errorf("a pick is not marked as not confirmed\n%s", l)
	}
}

// TestLanesPickOptions (#487): what a choice says a pick can do is
// decided from every option. A yard's part code that reads as a fender
// or an alternator gives the ACES-shaped receiver two part terminology
// ids; without a position the fender's is held back and the
// alternator's is not, so a pick is "not confirmed", never "no pick
// makes it ready", whichever option comes first. Without a price either,
// no option is ready, and the rule that holds back every one is said.
func TestLanesPickOptions(t *testing.T) {
	d := embedded(t)
	files, err := vocab.Open(demoDir, seedDir, filepath.Join("testdata", "twotypes"))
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
	input, err := h.landingDemo(demoYard)
	if err != nil {
		t.Fatal(err)
	}
	input.req.Vocabularies = maps.Clone(input.req.Vocabularies)
	input.req.Vocabularies["part_code"] = "test-two-codes"
	a, err := tr.Acceptance(context.Background(), contract.AcceptanceRequest{Rows: []contract.AcceptanceRow{}, Limit: contract.Value(int32(0))})
	if err != nil {
		t.Fatal(err)
	}
	aces := func(price, pick string) string {
		t.Helper()
		q := url.Values{"demo": {demoYard}, lanesParam: {"yard,demo-aces-shaped"}, "f.part_code": {"TEST-FENDER-OR-ALT"}, "f.vin": {"1GNAC2AA8FR100003"}}
		if price != "" {
			q.Set("f.price", price)
		}
		if pick != "" {
			q.Set("pick.demo-aces-shaped.demo-aces-parts", pick)
		}
		lv, _, err := h.newLanes(httptest.NewRequest("GET", "/inventory?"+q.Encode(), nil), q, input, a.Profiles, nil, landingPath)
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		if err := tpl.ExecuteTemplate(&b, "lanes", lv); err != nil {
			t.Fatal(err)
		}
		return laneOf(b.String(), "demo-aces-shaped")
	}
	lane := aces("100", "")
	opts := regexp.MustCompile(`name="pick\.demo-aces-shaped\.demo-aces-parts" value="([^"]+)"`).FindAllStringSubmatch(lane, -1)
	if len(opts) != 2 || !strings.Contains(lane, `<p class="need">Position</p>`) {
		t.Fatalf("the ACES-shaped lane: %d options, or no position needed\n%s", len(opts), lane)
	}
	// Unpicked, and with either option picked, the fender's included.
	for _, pick := range []string{"", opts[0][1], opts[1][1]} {
		lane := aces("100", pick)
		if !strings.Contains(lane, `<p class="choice-note"><strong>A pick is not confirmed.</strong>`) || strings.Contains(lane, "No pick makes it ready") {
			t.Errorf("picked %q: one option of two is ready, and the choice does not say a pick is not confirmed\n%s", pick, lane)
		}
	}
	if lane := aces("", ""); !strings.Contains(lane, `<p class="choice-note"><strong>No pick makes it ready.</strong> Whichever is picked, it needs this too: Give the part a list price.</p>`) {
		t.Errorf("no option is ready: the choice does not say the rule that holds back every one\n%s", lane)
	}
}

// TestLanesOldLinks (#487): a link from before the yard's lane stood
// first may name the part in the words of the partner it put first. Its
// names the yard's lists hold one entry for open in the yard's words; one
// they do not leaves the part to enter, and the yard's lane says so.
func TestLanesOldLinks(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, false)
	for _, c := range []struct {
		target string
		fields map[string]string
		notice bool
	}{
		{"/inventory?demo=demo-yard&lanes=demo-aces-shaped,yard&f.part_terminology_id=DEMO-PT-0128&f.vin=1GNAC2AA8FR100003", map[string]string{"part_code": "DEMO-TRN", "vin": "1GNAC2AA8FR100003"}, false},
		{"/inventory?demo=demo-yard&lanes=demo-aces-shaped,yard,demo-interchange&f.part_terminology_id=DEMO-PT-0124&f.base_vehicle_id=DEMO-BV-1062&f.year=2017", map[string]string{"part_code": "DEMO-STR", "year": "2017", "make": "Ford", "model": "F-150"}, false},
		{"/inventory?demo=demo-yard&lanes=demo-aces-shaped,yard&f.part_terminology_id=DEMO-PT-9999", map[string]string{"part_code": "", "vin": ""}, true},
	} {
		body := get(t, h, c.target)
		yard := laneOf(body, "yard")
		if got := laneOrderOf(body); len(got) == 0 || got[0] != "yard" {
			t.Errorf("%s: the lanes %q; want the yard's first", c.target, got)
		}
		for f, v := range c.fields {
			if !strings.Contains(yard, `name="f.`+f+`" value="`+v+`"`) {
				t.Errorf("%s: the yard's %s is not %q", c.target, f, v)
			}
		}
		if got := strings.Contains(yard, `<p class="notice" role="note">This link named the part in demo-aces-shaped’s words`); got != c.notice {
			t.Errorf("%s: the yard's lane says the link named the part in the partner's words: %v; want %v", c.target, got, c.notice)
		}
		if strings.Contains(body, "part_terminology_id=") {
			t.Errorf("%s: the page carries the partner's field on", c.target)
		}
	}
}
