package ui

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/contract"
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
			body := get(t, h, "/?demo=demo-yard&row="+strconv.Itoa(row)+"&lanes="+url.QueryEscape("yard,"+strings.Join(order, ",")))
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
	body := get(t, h, "/?"+base.Encode())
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
	status, hdr, _ := response(t, h, "GET", "/?"+q.Encode(), nil)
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
		`<p class="need">Grade</p>`,
	} {
		if !strings.Contains(up, want) && !strings.Contains(lane, want) {
			t.Errorf("the marketplace picked up lacks %s\n%s", want, lane)
		}
	}
	if !strings.Contains(up, `data-live>demo-ymm-marketplace reads demo-aces-shaped.</p>`) || !strings.Contains(up, `<input type="hidden" name="pickup" value="demo-ymm-marketplace">`) {
		t.Error("the pick-up is not said, or the form does not carry it")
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
	_, hdr, _ = response(t, h, "GET", "/?"+q.Encode(), nil)
	again := get(t, h, hdr.Get("Location"))
	if strings.Contains(hdr.Get("Location"), "pickup=") || stateOf(again, "demo-ymm-marketplace") != "Ready" || !strings.Contains(again, `data-live>demo-ymm-marketplace reads Your yard.</p>`) {
		t.Errorf("the link pressed again: %s", hdr.Get("Location"))
	}

	// A lane picked up and moved to the first partner's place reads the
	// yard's, and its pick-up is dropped.
	q = u.Query()
	q.Del("linked")
	q.Set(moveParam, "demo-ymm-marketplace:1")
	_, hdr, _ = response(t, h, "GET", "/?"+q.Encode(), nil)
	if loc := hdr.Get("Location"); strings.Contains(loc, "pickup=") {
		t.Errorf("moved to the first partner's place, the lane keeps its pick-up: %s", loc)
	}
	// So does one named there by a link.
	if b := get(t, h, "/?demo=demo-yard&lanes=yard,demo-ymm-marketplace&pickup=demo-ymm-marketplace"); strings.Contains(b, "Picked up") {
		t.Error("the first partner's lane is picked up from the yard's")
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
	base := "/?demo=demo-yard&row=5"
	body := get(t, h, base)
	lane := laneOf(body, "demo-interchange")
	before := stateOf(body, "demo-interchange")
	m := regexp.MustCompile(`<input type="radio" id="[^"]+" name="(pick\.demo-interchange\.[^"]+)" value="([^"]+)"`).FindStringSubmatch(lane)
	if m == nil || before != "After a fix" {
		t.Fatalf("row 5: no interchange number to pick, or the lane says %q\n%s", before, lane)
	}
	for _, want := range []string{
		`<span class="choice-by">Nothing in demo-interchange-parts tells them apart</span>`,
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
	if l := laneOf(picked, "demo-interchange"); !strings.Contains(l, `<p class="picked">Picked, not confirmed</p>`) || !strings.Contains(l, `<span class="vh">Your pick, one of</span>`) {
		t.Errorf("a pick is not marked as not confirmed\n%s", l)
	}
}
