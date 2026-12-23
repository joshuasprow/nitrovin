package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/chromedp"

	"github.com/joshuasprow/nitrovin/pkg/ui"
)

// exampleStory is a deployer's story file, in invented names.
const exampleStory = `{"member":"Example Recycling","people":"the parts desk","contact":"partners@example.org","host":"Example Hosting","inventory":"demo=demo-yard","partner":"demo-aces-shaped","lists_through_network":true,"no_licence":true,"first":"Build the ordering side with you.","otherwise":"We keep our own, and license the ids."}`

// TestServeStory (ADR 0033): serve has a story page only when --story or
// NITROVIN_STORY names a story file, the flag first; a file that is
// missing or is no story is a usage error, exit 2, before anything is
// served.
func TestServeStory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stops the server with SIGINT")
	}
	fixtureData(t)
	dir := t.TempDir()
	good, other, bad := filepath.Join(dir, "story.json"), filepath.Join(dir, "other.json"), filepath.Join(dir, "bad.json")
	for path, body := range map[string]string{
		good:  exampleStory,
		other: `{"member":"Another Recycler"}`,
		bad:   `{"member":"Example Recycling","contcat":"partners@example.org"}`,
	} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"a file that is no story", []string{"--story", bad}, `unknown field "contcat"`},
		{"a file that is missing", []string{"--story", filepath.Join(dir, "none.json")}, "--story: open "},
	} {
		got := cli(t, nil, "", append([]string{"serve", "--addr", "127.0.0.1:0"}, c.args...)...)
		if got.exit != 2 || got.stdout != "" || !strings.Contains(got.stderr, c.want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %.300q; want 2, nothing and %q", c.name, got.exit, got.stdout, got.stderr, c.want)
		}
	}

	story := func(s *serving) (int, string) {
		t.Helper()
		// As curl asks, with no Accept: the page is a route, not a guess.
		resp, err := http.Get("http://127.0.0.1:" + s.port + "/ui/story")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	for _, c := range []struct {
		name   string
		env    []string
		args   []string
		status int
		member string
	}{
		{"neither", []string{"NITROVIN_STORY="}, nil, http.StatusNotFound, ""},
		{"the flag", []string{"NITROVIN_STORY="}, []string{"--story", good}, http.StatusOK, "Example Recycling"},
		{"the variable", []string{"NITROVIN_STORY=" + good}, nil, http.StatusOK, "Example Recycling"},
		{"the flag over the variable", []string{"NITROVIN_STORY=" + good}, []string{"--story", other}, http.StatusOK, "Another Recycler"},
	} {
		s := startServe(t, append([]string{"NITROVIN_SEED=", "NITROVIN_VOCAB="}, c.env...), append([]string{"--addr", "127.0.0.1:0", "--seed"}, c.args...)...)
		status, body := story(s)
		if status != c.status || (c.member != "" && !strings.Contains(body, "software that "+c.member+", a member of your network")) {
			t.Errorf("%s: GET /ui/story %d, %.200q; want %d naming %q", c.name, status, body, c.status, c.member)
		}
		s.stop(t)
	}
}

// TestStoryPage (ADR 0033) runs the story page in Chrome against a
// server that loaded the seed, without JavaScript, which the page needs
// none of, axe auditing it at 1280, 390 and 320 px in both colour
// schemes. At no width does the page scroll sideways. CI (CI set) needs
// the browser.
func TestStoryPage(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run the story page in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run the story page in a browser")
	}
	fixtureData(t)
	s, err := ui.ParseStory([]byte(exampleStory))
	if err != nil {
		t.Fatal(err)
	}
	h := seededServer(t, nil)
	h.(*api).ui.WithStory(s)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	tb := newTab(t, path, srv.URL, false)
	for _, w := range [][2]int64{{1280, 900}, {390, 844}, {320, 640}} {
		tb.window(w[0], w[1])
		tb.do(chromedp.Navigate(srv.URL + "/ui/story"))
		tb.wait("main.story .st-ask")
		width := strconv.FormatInt(w[0], 10) + " px"
		tb.audit("the story page, " + width)
		if over := eval[int](tb, `document.documentElement.scrollWidth - document.documentElement.clientWidth`); over > 0 {
			t.Errorf("the story page, %s: scrolls sideways by %d px", width, over)
		}
	}
	if got := tb.html(".st-count"); !strings.Contains(got, "would pass today") {
		t.Errorf("the story's count: %s", got)
	}
	if got := tb.html(".st-do"); !strings.Contains(got, `href="mailto:partners@example.org"`) {
		t.Errorf("the story's contact: %s", got)
	}
}

// liveRegion is a live region as Chrome's accessibility tree has it: the
// DOM node it is, its role, its aria-live and aria-atomic, and its text,
// which is what a screen reader is told when it changes.
type liveRegion struct {
	node         int64
	role, live   string
	atomic, busy bool
	text         string
}

// liveRegions are the page's live region roots, from Chrome's
// accessibility tree (Accessibility.getFullAXTree), with no script and no
// assistive tool: the tree is what a screen reader reads.
func (tb *tab) liveRegions() []liveRegion {
	tb.t.Helper()
	var tree accessibility.GetFullAXTreeResult
	tb.call(func(ctx context.Context) (err error) {
		tree, err = chromedp.Call(ctx, accessibility.GetFullAXTree, accessibility.GetFullAXTreeParams{})
		return err
	})
	by := map[accessibility.NodeID]*accessibility.Node{}
	for _, n := range tree.Nodes {
		by[n.NodeID] = n
	}
	word := func(v *accessibility.Value) string {
		if v == nil {
			return ""
		}
		var s string
		if json.Unmarshal(v.Value, &s) != nil {
			// A boolean or a number, as it is written.
			return string(v.Value)
		}
		return s
	}
	var text func(n *accessibility.Node) string
	text = func(n *accessibility.Node) string {
		if word(n.Role) == "StaticText" {
			return word(n.Name)
		}
		var s string
		for _, id := range n.ChildIDs {
			if c := by[id]; c != nil {
				s += text(c)
			}
		}
		return s
	}
	// A node inside a live region is live too: the region is the one
	// whose parent is not.
	regions := map[accessibility.NodeID]liveRegion{}
	for _, n := range tree.Nodes {
		r := liveRegion{node: int64(n.BackendDOMNodeID), role: word(n.Role)}
		for _, p := range n.Properties {
			switch p.Name {
			case accessibility.PropertyNameLive:
				r.live = word(p.Value)
			case accessibility.PropertyNameAtomic:
				r.atomic = word(p.Value) == "true"
			case accessibility.PropertyNameBusy:
				r.busy = word(p.Value) == "true"
			}
		}
		if r.live != "" && r.live != "off" {
			r.text = text(n)
			regions[n.NodeID] = r
		}
	}
	var out []liveRegion
	for _, n := range tree.Nodes {
		if r, ok := regions[n.NodeID]; ok {
			if _, inside := regions[n.ParentID]; !inside {
				out = append(out, r)
			}
		}
	}
	return out
}

// TestStoryPageLive (ADR 0033's amendment) runs the story's one part in
// Chrome over the Demo Yard's story (pkg/ui/testdata/story). With
// JavaScript, a part chosen, an example VIN pressed and a VIN typed each
// redraw the partner's card in place, from /ui/story/pair: the address
// follows without a new step of history, the VIN box keeps the focus and
// what was typed, and the verdict is said in the live region. Without
// it, the same form sent is the page for that part and VIN. axe audits
// each verdict at 1280, 390 and 320 px in both colour schemes, and at no
// width does the page scroll sideways. CI (CI set) needs the browser.
func TestStoryPageLive(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run the story page in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run the story page in a browser")
	}
	fixtureData(t)
	b, err := os.ReadFile(filepath.Join("..", "..", "pkg", "ui", "testdata", "story", "demo-yard.json"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := ui.ParseStory(b)
	if err != nil {
		t.Fatal(err)
	}
	h := seededServer(t, nil)
	h.(*api).ui.WithStory(s)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	const (
		at      = `location.pathname + location.search`
		focused = `document.activeElement.id + "=" + document.activeElement.value`
	)
	audit := func(tb *tab, state string) {
		t.Helper()
		for _, w := range [][2]int64{{1280, 900}, {390, 844}, {320, 640}} {
			tb.window(w[0], w[1])
			what := "the story page, " + state + ", " + itoa(w[0])
			tb.audit(what)
			if over := eval[int](tb, `document.documentElement.scrollWidth - document.documentElement.clientWidth`); over > 0 {
				t.Errorf("%s: scrolls sideways by %d px", what, over)
			}
		}
		tb.window(1280, 900)
	}

	tb := newTab(t, path, srv.URL, true)
	tb.window(1280, 900)
	tb.do(chromedp.Navigate(srv.URL + "/ui/story"))
	tb.wait("html.js #st-to .state.ok")
	steps := eval[int](tb, `history.length`)
	// The page has one live region, polite and atomic, there and empty
	// before anything changes: a region added with its text, or replaced
	// by a redraw, is told to nobody.
	before := tb.liveRegions()
	if len(before) != 1 || before[0].live != "polite" || !before[0].atomic || before[0].text != "" {
		t.Fatalf("the live regions as the page opens: %+v; want one, polite, atomic and empty", before)
	}
	said := func(step, want string) {
		t.Helper()
		got := tb.liveRegions()
		if len(got) != 1 || got[0].node != before[0].node || got[0].live != "polite" || !got[0].atomic || got[0].text != want {
			t.Errorf("%s: the live regions are %+v; want the one the page opened with (node %d), saying %q", step, got, before[0].node, want)
		}
	}
	if n := eval[int](tb, `document.scripts.length`); n != 1 {
		t.Errorf("the story page loads %d scripts; want story.js alone", n)
	}
	audit(tb, "a part that translates")

	// A part chosen redraws the partner's card at once.
	eval[bool](tb, `(s => { s.value = "DEMO-ALT"; return s.dispatchEvent(new Event("change", {bubbles: true})); })(document.querySelector("#st-part"))`)
	tb.until("a part chosen", `document.querySelector("#st-to").textContent.includes("DEMO-PT-0103")`)
	if got := eval[string](tb, at); got != "/ui/story?part=DEMO-ALT&vin=1GNAC2AA8FR100003" {
		t.Errorf("a part chosen: the address is %s", got)
	}
	if got := tb.html("#st-code"); !strings.Contains(got, `<dd class="code">DEMO-ALT</dd>`) {
		t.Errorf("a part chosen: its code is %s", got)
	}
	// It translates still, so nothing is said: the select says its own
	// option, and the same verdict again would be noise.
	said("a part chosen, the verdict the same", "")

	// An example VIN fills the box, which takes the focus, and redraws.
	tb.do(chromedp.Click(chromedp.CSS(`#st-vins a[data-vin="1C6RR7LT1RS101519"]`)))
	tb.until("an example VIN", `!!document.querySelector("#st-to .state.wait")`)
	tb.waitText("#st-live", "Not in the partner’s list. The partner’s list has no base vehicle id for the 2024 Ram 1500.")
	said("an example VIN", "Not in the partner’s list. The partner’s list has no base vehicle id for the 2024 Ram 1500.")
	if got := eval[string](tb, focused); got != "st-vin=1C6RR7LT1RS101519" {
		t.Errorf("an example VIN: the focus is on %s", got)
	}
	if got := eval[string](tb, at); got != "/ui/story?part=DEMO-ALT&vin=1C6RR7LT1RS101519" {
		t.Errorf("an example VIN: the address is %s", got)
	}
	if got := tb.html("#st-veh"); !strings.Contains(got, "2024 Ram 1500") {
		t.Errorf("an example VIN decodes to: %s", got)
	}
	if got := tb.html("#st-vins"); !strings.Contains(got, `href="/ui/story?part=DEMO-ALT&amp;vin=1GNAC2AA#st-part-h"`) {
		t.Errorf("the example links after a part chosen: %s", got)
	}
	audit(tb, "a vehicle not in the partner's list")

	// A VIN typed redraws once the typing pauses; the box is never
	// redrawn, so it keeps the focus and every character.
	eval[bool](tb, `(document.querySelector("#st-vin").select(), true)`)
	tb.do(chromedp.SendKeys(chromedp.CSS("#st-vin"), "1gnac2aa"))
	tb.until("a VIN typed", `!!document.querySelector("#st-to .state.maybe") && document.querySelector("#st-to").textContent.includes("One of 5 base vehicle ids")`)
	tb.waitText("#st-live", "Can’t tell yet. The partner’s list has 5 base vehicle ids this vehicle could be, and the VIN does not settle which.")
	// The region holds the verdict and its reason, not the card: no id,
	// no partner's name, nothing of the member's side.
	said("a VIN typed", "Can’t tell yet. The partner’s list has 5 base vehicle ids this vehicle could be, and the VIN does not settle which.")
	if got := eval[string](tb, focused); got != "st-vin=1gnac2aa" {
		t.Errorf("a VIN typed: the focus is on %s", got)
	}
	if got := eval[string](tb, at); got != "/ui/story?part=DEMO-ALT&vin=1gnac2aa" {
		t.Errorf("a VIN typed: the address is %s", got)
	}
	if got := eval[int](tb, `history.length`); got != steps {
		t.Errorf("three changes made %d steps of history; want none", got-steps)
	}
	if got := tb.count("#st-to details, #st-to button, #st-to input, #st-to [popover]"); got != 0 {
		t.Errorf("the partner's card has %d controls; want none", got)
	}
	audit(tb, "a VIN that cannot be told yet")
	// The address is the pair: a reload draws it again.
	tb.do(chromedp.Reload())
	tb.wait("html.js #st-to .state.maybe")
	if got := eval[string](tb, `document.querySelector("#st-part").value + " " + document.querySelector("#st-vin").value`); got != "DEMO-ALT 1gnac2aa" {
		t.Errorf("the pair after a reload: %s", got)
	}
	if refused := eval[[]string](tb, `refused`); len(refused) > 0 {
		t.Errorf("CSP refused: %q", refused)
	}
	tb.mu.Lock()
	if len(tb.thrown) > 0 {
		t.Errorf("thrown: %q", tb.thrown)
	}
	tb.mu.Unlock()

	// Without JavaScript the form is sent, and the page answers.
	plain := newTab(t, path, srv.URL, false)
	plain.window(1280, 900)
	plain.do(chromedp.Navigate(srv.URL + "/ui/story"))
	plain.wait("#st-to .state.ok")
	if !eval[bool](plain, `(document.querySelector("#st-part").value = "DEMO-STR") !== "" && (document.querySelector("#st-vin").value = "5YJ3E1EA3JF100747") !== ""`) {
		t.Fatal("the form takes no part and VIN")
	}
	plain.do(chromedp.Click(chromedp.CSS(".st-box button")))
	// The option the server drew chosen: the page the form asked for.
	plain.wait(`#st-part option[value="DEMO-STR"][selected]`)
	if got := eval[string](plain, at+` + location.hash`); got != "/ui/story?part=DEMO-STR&vin=5YJ3E1EA3JF100747#st-part-h" {
		t.Errorf("the form sent: the page is %s", got)
	}
	if got := plain.html("#st-to"); !strings.Contains(got, "DEMO-PT-0124") || !strings.Contains(got, "2018 Tesla Model 3") {
		t.Errorf("the form sent: %s", got)
	}
	if got := plain.html("#st-code"); !strings.Contains(got, `<dd class="code">DEMO-STR</dd>`) {
		t.Errorf("the form sent: its part code is %s", got)
	}
	audit(plain, "the form sent without JavaScript")
}

// TestStoryPageFit (ADR 0033's second amendment) runs the story page in
// Chrome against a server that loaded a catalog and a stock file
// (pkg/ui/testdata/story/fit). The member's card says the interchange
// numbers the part fits under and what is in stock; a part chosen and a
// VIN typed redraw that line with the rest of the card, and none of it
// is said in the live region, which holds the verdict alone. axe audits
// each line at 1280, 390 and 320 px in both colour schemes, and at no
// width does the page scroll sideways. CI (CI set) needs the browser.
func TestStoryPageFit(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run the story page in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run the story page in a browser")
	}
	fixtureData(t)
	s, err := ui.ParseStory([]byte(`{"member":"Example Recycling","partner":"demo-aces-shaped","inventory":"source=story-shelf&part_code=demo-part-codes&f.part_code=DEMO-ALT&f.vin=1FTEW1EG7FFA12345","parts":["DEMO-ALT","DEMO-STR","DEMO-MIR","DEMO-4X4"]}`))
	if err != nil {
		t.Fatal(err)
	}
	h := seededServer(t, nil, filepath.Join("..", "..", "pkg", "ui", "testdata", "story", "fit"))
	h.(*api).ui.WithStory(s)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	tb := newTab(t, path, srv.URL, true)
	tb.window(1280, 900)
	tb.do(chromedp.Navigate(srv.URL + "/ui/story"))
	tb.wait("html.js #st-to .state.ok")
	line := func() string {
		return eval[string](tb, `(e => e ? e.textContent : "")(document.querySelector("#st-veh .st-fit"))`)
	}
	check := func(state, want string) {
		t.Helper()
		if got := line(); got != want {
			t.Errorf("%s: the line is %q; want %q", state, got, want)
		}
		if got := eval[string](tb, `document.querySelector("#st-live").textContent`); strings.Contains(got, "nterchange") || strings.Contains(got, "in stock") || strings.Contains(got, "DEMO-60") {
			t.Errorf("%s: the live region says the line: %q", state, got)
		}
		for _, w := range [][2]int64{{1280, 900}, {390, 844}, {320, 640}} {
			tb.window(w[0], w[1])
			what := "the story page, " + state + ", " + itoa(w[0])
			tb.audit(what)
			if over := eval[int](tb, `document.documentElement.scrollWidth - document.documentElement.clientWidth`); over > 0 {
				t.Errorf("%s: scrolls sideways by %d px", what, over)
			}
		}
		tb.window(1280, 900)
	}
	choose := func(code string) {
		t.Helper()
		eval[bool](tb, `(s => { s.value = "`+code+`"; return s.dispatchEvent(new Event("change", {bubbles: true})); })(document.querySelector("#st-part"))`)
		tb.until(code+" chosen", `document.querySelector("#st-code").textContent.includes("`+code+`") && !document.querySelector("#st-pair").hasAttribute("aria-busy")`)
	}
	check("a number in stock", "Interchange numberDEMO-6011 · 7 in stock")
	choose("DEMO-MIR")
	check("five numbers", "Interchange numbersDEMO-6031, DEMO-6032, DEMO-6033 and 2 more · 3 in stock")
	choose("DEMO-STR")
	check("none in stock", "Interchange numberDEMO-6021 · none in stock")
	choose("DEMO-4X4")
	check("no number listed", "Interchange numberThe catalog lists none for this part on this vehicle.")

	// A vehicle the catalog does not have: the line goes, and nothing
	// stands in for it.
	eval[bool](tb, `(document.querySelector("#st-vin").select(), true)`)
	tb.do(chromedp.SendKeys(chromedp.CSS("#st-vin"), "1GNAC2AA8FR100003"))
	tb.until("a VIN typed", `document.querySelector("#st-veh").textContent.includes("Tahoe")`)
	if got := tb.html("#st-veh"); strings.Contains(got, "st-fit") || strings.Contains(got, "nterchange") {
		t.Errorf("a vehicle the catalog does not have: %s", got)
	}
	if got := eval[string](tb, `document.activeElement.id`); got != "st-vin" {
		t.Errorf("a VIN typed: the focus is on %s", got)
	}
	tb.mu.Lock()
	if len(tb.thrown) > 0 {
		t.Errorf("thrown: %q", tb.thrown)
	}
	tb.mu.Unlock()
}
