package main

import (
	"context"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
)

// landingLanes is the lanes' order on the page, by data-lane.
const landingLanes = `[...document.querySelectorAll("form[data-lanes] .lane")].map(l => l.dataset.lane)`

// reordered is the Demo Yard's lanes with a long choice open: the
// interchange receiver, picked up from the marketplace, reads its
// category as many interchange numbers.
const reordered = "/inventory?demo=demo-yard&lanes=yard,demo-ymm-marketplace,demo-interchange,demo-aces-shaped&pickup=demo-interchange"

// TestLanding (#430, #432, #487, ADR 0031) runs the landing in Chrome
// against a server that loaded the seed (serve --seed), without
// JavaScript and with it, axe auditing each state at 1280, 390 and 320 px
// in both colour schemes: the Demo Yard's lanes, a lane picked up with
// its long choice filtered, the part that needs its trim or engine, a
// part opened from a fix, and a vehicle's page, whose parts open in the
// lanes. Without a script a move and a lane's link are each a page and
// the filter narrows on the server; with one a move redraws in place,
// keeps the focus on the moved lane and says so, a lane's link picks it
// up in place, a lane drags by its grip, typing into the yard's lane
// redraws the lanes after it, the filter narrows as it is typed, and a
// pick made with the keys waits for Enter. Back from a fix's example part
// reopens the fix list where it was, Forward opens the part again, and
// Back undoes a move made in the lanes. CI (CI set) needs the browser.
func TestLanding(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run the landing in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run the landing in a browser")
	}
	fixtureData(t)
	srv := httptest.NewServer(seededServer(t, nil))
	t.Cleanup(srv.Close)

	// audit audits the page at every width, loading it again at each, as
	// a phone opens it.
	audit := func(tb *tab, state, ready string) {
		t.Helper()
		tb.audit(state + ", 1280 px")
		// Without its fragment, so that the browser loads it anew.
		at, _, _ := strings.Cut(tb.at(), "#")
		for _, w := range [][2]int64{{390, 844}, {320, 640}, {1280, 900}} {
			tb.window(w[0], w[1])
			tb.do(chromedp.Navigate(srv.URL + at))
			tb.wait(ready)
			if w[0] != 1280 {
				tb.audit(state + ", " + strconv.FormatInt(w[0], 10) + " px")
			}
		}
	}
	// open opens the choice in the lane picked up from the marketplace.
	// With a script the choice is open once the focus is on an option:
	// the page moves it there on the choice's toggle event, which comes
	// after the open attribute, and takes it from whatever a step focused
	// before then.
	open := func(tb *tab) string {
		t.Helper()
		lane := `.lane[data-lane="demo-interchange"]`
		tb.do(chromedp.Navigate(srv.URL + reordered))
		tb.wait(lane + " details.choice")
		tb.do(chromedp.Click(chromedp.CSS(lane + " details.choice > summary")))
		tb.wait(lane + " details.choice[open] input[data-filter]")
		if tb.js {
			tb.until("the choice opened", `document.activeElement.matches('`+lane+` .opt input[type=radio]')`)
		}
		return lane
	}

	t.Run("JavaScript off", func(t *testing.T) {
		tb := newTab(t, path, srv.URL, false)
		tb.window(1280, 900)
		tb.do(chromedp.Navigate(srv.URL + "/inventory"))
		tb.wait("section.lanes")
		audit(tb, "the landing", "section.lanes")
		decode := tb.html(`[data-more] a:last-child`)
		if !strings.Contains(decode, "needs its trim or engine") {
			t.Fatalf("the last part link: %s", decode)
		}

		// A move is a page: the redirect to the moved chain.
		tb.do(chromedp.Click(chromedp.CSS(`button[name="move"][value="demo-interchange:right"]`)))
		tb.wait(`.lane:nth-child(3)[data-lane="demo-interchange"]`)
		if at := tb.at(); !strings.Contains(at, "moved=demo-interchange") || !strings.Contains(at, url.QueryEscape("yard,demo-aces-shaped,demo-interchange")) {
			t.Errorf("after Move right: at %s", at)
		}

		// The filter narrows on the server: Narrow sends it.
		lane := open(tb)
		tb.do(chromedp.SetValue(chromedp.CSS(lane+" input[data-filter]"), "DEMO-1216"), chromedp.Click(chromedp.CSS(lane+" .filter-go")))
		tb.wait(lane + " details.choice[open] .opt[hidden]")
		shown, all := tb.count(lane+" .opt:not([hidden])"), tb.count(lane+" .opt")
		if shown == 0 || shown == all || !strings.Contains(tb.html(lane+" .filter-n"), "Showing ") {
			t.Errorf("Narrow DEMO-1216: %d of %d shown, %s", shown, all, tb.html(lane+" .filter-n"))
		}
		audit(tb, "a lane picked up, its choice filtered", lane+" details.choice[open] .opt[hidden]")
		tb.do(chromedp.Click(chromedp.CSS(lane+" .opt:not([hidden])")), chromedp.Click(chromedp.CSS(lane+" .pick-go")))
		tb.wait(lane + ` input[type="radio"][checked]`)
		if s := tb.html(lane + " summary"); !strings.Contains(s, "your pick, not confirmed") || !strings.Contains(tb.html(lane), `<p class="picked">Picked, not confirmed</p>`) {
			t.Errorf("after Go on with this pick: %s", s)
		}

		tb.do(chromedp.Navigate(srv.URL + "/inventory"))
		tb.wait("section.lanes")
		tb.do(chromedp.Click(chromedp.CSS(`[data-more] a:last-child`)))
		tb.wait(`.lane.st-maybe[data-lane="demo-aces-shaped"] .choice-note`)
		audit(tb, "the part that needs its trim or engine", `.lane.st-maybe[data-lane="demo-aces-shaped"] .choice-note`)

		// A lane's link is a page: the marketplace picked up from the
		// ACES-shaped lane says so in its head, and a click on an option's
		// words in a choice picks that option.
		market := `.lane[data-lane="demo-ymm-marketplace"]`
		tb.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard&row=1"))
		tb.wait(market)
		tb.do(chromedp.Click(chromedp.CSS(market + ` button[name="link"]`)))
		tb.wait(market + `.is-up button[name="link"][aria-pressed="true"]`)
		if at := tb.at(); !strings.Contains(at, "pickup=demo-ymm-marketplace") || !strings.Contains(tb.html(market+" .reads.up"), "demo-aces-shaped") {
			t.Errorf("after the marketplace's link: at %s, head %s", at, tb.html(market+" .reads.up"))
		}
		audit(tb, "a lane picked up from the lane before it", market+".is-up")
		inter := `.lane[data-lane="demo-interchange"]`
		tb.do(chromedp.Navigate(srv.URL + reordered + "&row=1"))
		tb.wait(inter + " details.choice")
		tb.do(chromedp.Click(chromedp.CSS(inter + " details.choice > summary")))
		tb.wait(inter + ` details.choice[open] label.opt`)
		tb.do(chromedp.Click(chromedp.CSS(inter + ` label.opt:not([hidden]) .chip-v`)))
		if n := tb.count(inter + ` input[name^="pick.demo-interchange."]:checked`); n != 1 {
			t.Errorf("a click on an interchange number's words: %d checked; want 1", n)
		}

		// A fix's example part, its lanes saying why in each partner's
		// words.
		tb.do(chromedp.Navigate(srv.URL + "/inventory"))
		tb.wait("#p2-fixes .eg a")
		tb.do(chromedp.Navigate(srv.URL + eval[string](tb, `new URL(document.querySelector("#p2-fixes .eg a").href).pathname + new URL(document.querySelector("#p2-fixes .eg a").href).search`)))
		tb.wait(".lane .rules")
		audit(tb, "a part opened from a fix, its reasons shown", ".lane .rules")

		tb.do(chromedp.Navigate(srv.URL + "/inventory"))
		tb.wait("section.lanes")
		tb.do(chromedp.Click(chromedp.CSS(".vcard h3 a")))
		tb.wait("table.matrix")
		audit(tb, "a vehicle's page", "table.matrix")
		// Its parts open in the lanes.
		tb.do(chromedp.Click(chromedp.CSS("table.matrix a.word")))
		tb.wait(`.lane[data-lane="yard"] input[name="f.stock_number"]`)
		if at := tb.at(); !strings.Contains(at, "demo=demo-yard") || !strings.Contains(at, "row=") {
			t.Errorf("a vehicle's part opens %s; want its row in the lanes", at)
		}
	})

	// On a phone a move slides the lanes down to their new places, motion
	// on: once the slide and the scroll to the focus are still, the moved
	// lane's focused button is on screen.
	t.Run("a move on a phone", func(t *testing.T) {
		tb := newTab(t, path, srv.URL, true)
		tb.window(390, 800)
		tb.do(chromedp.Navigate(srv.URL + "/inventory"))
		tb.wait("html.js section.lanes")
		if eval[bool](tb, `matchMedia("(prefers-reduced-motion: reduce)").matches`) {
			t.Fatal("the browser asks for reduced motion; want motion on")
		}
		tb.do(chromedp.Click(chromedp.CSS(`button[name="move"][value="demo-interchange:right"]`)))
		tb.until("Move later", landingLanes+`.join() === "yard,demo-aces-shaped,demo-interchange,demo-ymm-marketplace"`)
		tb.still()
		got := eval[[]float64](tb, `(b => (r => [r.top, r.bottom, innerHeight])(b.getBoundingClientRect()))(document.activeElement)`)
		if v := eval[string](tb, `document.activeElement.value || ""`); v != "demo-interchange:right" || got[0] < 0 || got[1] > got[2] {
			t.Errorf("after a move at 390×800 the focus is on %q at %v..%v; want its button within the %v px screen", v, got[0], got[1], got[2])
		}
	})

	// Focus moves for a screen reader (#487): a lane's popover opens on
	// its Close, with or without a script; with one, a choice opened by
	// its summary takes the focus to its first option, and a link to a
	// section, loaded or followed within the page, to its heading.
	t.Run("focus", func(t *testing.T) {
		for _, js := range []bool{false, true} {
			tb := newTab(t, path, srv.URL, js)
			tb.window(1280, 900)
			tb.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard"))
			tb.wait("section.lanes")
			for _, c := range [][2]string{
				{`.lane[data-lane="demo-interchange"] .how-btn`, "how-lane1"},
				{`.lane[data-lane="demo-interchange"] .api-btn`, "api-lane1"},
			} {
				tb.do(chromedp.Click(chromedp.CSS(c[0])))
				// Without a script the page's own scripts never ran; the
				// test's run only to read the focus.
				if !js {
					tb.scripts(true)
				}
				tb.until("the focus in "+c[1], `document.activeElement.matches("#`+c[1]+` .close")`)
				if !js {
					tb.scripts(false)
				}
				tb.do(chromedp.Click(chromedp.CSS("#" + c[1] + " .close")))
				tb.wait("#" + c[1] + ":not(:popover-open)")
			}
			if !js {
				continue
			}
			lane := open(tb)
			tb.until("a choice opened, the focus on its first option", `document.activeElement.matches('`+lane+` .opt:not([hidden]) input[type=radio]')`)
			tb.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard&row=5#part"))
			tb.wait("html.js section.lanes")
			tb.until("a link to #part", `document.activeElement.id === "part-h"`)
			tb.do(chromedp.Click(chromedp.CSS(`.lane[data-lane="demo-interchange"] .how-btn`)))
			tb.until("the focus in how-lane1, on a page with a fragment", `document.activeElement.matches("#how-lane1 .close")`)
			tb.do(chromedp.Click(chromedp.CSS("#how-lane1 .close")))
			eval[bool](tb, `(location.hash = "#vehicles", true)`)
			tb.until("a link to #vehicles within the page", `document.activeElement.id === "veh-h"`)
		}
	})

	t.Run("JavaScript on", func(t *testing.T) {
		tb := newTab(t, path, srv.URL, true)
		tb.window(1280, 900)
		tb.do(chromedp.Navigate(srv.URL + "/inventory"))
		tb.wait("html.js section.lanes")
		// marked tells a redraw from a page: the page keeps the mark.
		eval[bool](tb, `(window.marked = true)`)

		// A move redraws in place, keeps the focus and says so.
		tb.do(chromedp.Click(chromedp.CSS(`button[name="move"][value="demo-interchange:right"]`)))
		tb.until("Move right", landingLanes+`.join() === "yard,demo-aces-shaped,demo-interchange,demo-ymm-marketplace"`)
		tb.until("the move said", `document.querySelector("[data-live]").textContent === "demo-interchange is lane 3 of 4, reading Your yard."`)
		if got := eval[string](tb, `document.activeElement.value || ""`); got != "demo-interchange:right" {
			t.Errorf("after Move right the focus is on %q; want its button", got)
		}
		if at := tb.at(); !strings.Contains(at, url.QueryEscape("yard,demo-aces-shaped,demo-interchange")) || !eval[bool](tb, `window.marked === true`) {
			t.Errorf("after Move right: at %s, or the page reloaded", at)
		}

		// A lane's link picks it up in place, keeps the focus, says so,
		// and is a step Back undoes. The move's slide and its smooth
		// scroll to the focus end first: a click aimed while the page
		// moves lands beside the small link.
		tb.still()
		link := `.lane[data-lane="demo-ymm-marketplace"] button[name="link"]`
		tb.do(chromedp.Click(chromedp.CSS(link)))
		tb.until("the link", `!!document.querySelector('.lane.is-up[data-lane="demo-ymm-marketplace"]')`)
		tb.until("the link said", `document.querySelector("[data-live]").textContent === "demo-ymm-marketplace reads demo-interchange."`)
		if !eval[bool](tb, `document.activeElement.matches('`+link+`[aria-pressed="true"]')`) || !strings.Contains(tb.at(), "pickup=demo-ymm-marketplace") || !eval[bool](tb, `window.marked === true`) {
			t.Errorf("after the link: focus on %q, at %s, or the page reloaded", eval[string](tb, `document.activeElement.outerHTML.slice(0, 120)`), tb.at())
		}
		tb.history(-1)
		tb.until("Back from the link", `!document.querySelector('.lane.is-up') && !location.search.includes("pickup=")`)

		// A lane drags by its grip: the marketplace, carried until its
		// middle passes the first reading lane's. The focus left the
		// page scrolled to the lanes' foot, smoothly: once it is still, the
		// grips are scrolled back.
		tb.still()
		eval[bool](tb, `(document.querySelector('.lane[data-lane="demo-ymm-marketplace"] .grip').scrollIntoView({block: "center", behavior: "instant"}), true)`)
		from := eval[[]float64](tb, `(r => [r.left + r.width / 2, r.top + r.height / 2])(document.querySelector('.lane[data-lane="demo-ymm-marketplace"] .grip').getBoundingClientRect())`)
		dx := eval[float64](tb, `(c => c('demo-aces-shaped') - c('demo-ymm-marketplace') - 10)(id => (r => r.left + r.width / 2)(document.querySelector('.lane[data-lane="' + id + '"]').getBoundingClientRect()))`)
		to := []float64{from[0] + dx, from[1]}
		tb.call(func(ctx context.Context) error {
			steps := []input.DispatchMouseEventParams{{Type: input.DispatchMouseEventTypeMouseMoved, X: from[0], Y: from[1]},
				{Type: input.DispatchMouseEventTypeMousePressed, X: from[0], Y: from[1], Button: input.MouseButtonLeft, Buttons: 1, ClickCount: 1}}
			for i := 1; i <= 10; i++ {
				f := float64(i) / 10
				steps = append(steps, input.DispatchMouseEventParams{Type: input.DispatchMouseEventTypeMouseMoved, X: from[0] + (to[0]-from[0])*f, Y: from[1] + (to[1]-from[1])*f, Button: input.MouseButtonLeft, Buttons: 1})
			}
			steps = append(steps, input.DispatchMouseEventParams{Type: input.DispatchMouseEventTypeMouseReleased, X: to[0], Y: to[1], Button: input.MouseButtonLeft, ClickCount: 1})
			for _, s := range steps {
				if _, err := chromedp.Call(ctx, input.DispatchMouseEvent, s); err != nil {
					return err
				}
			}
			return nil
		})
		tb.until("the drag", landingLanes+`.join() === "yard,demo-ymm-marketplace,demo-aces-shaped,demo-interchange"`)

		// Typing into the first lane redraws the lanes after it, the
		// focus and the caret kept.
		tb.do(chromedp.Focus(chromedp.CSS("#lane0-part_code")))
		eval[bool](tb, `(document.getElementById("lane0-part_code").select(), true)`)
		tb.call(func(ctx context.Context) error {
			_, err := chromedp.Call(ctx, input.InsertText, input.InsertTextParams{Text: "DEMO-ALT"})
			return err
		})
		tb.until("typing", `(document.getElementById("lane0-part_code-hint") || {}).textContent === "Reads as Alternator"`)
		if got := eval[string](tb, `document.activeElement.id`); got != "lane0-part_code" {
			t.Errorf("after typing the focus is on %q; want the part code", got)
		}
		tb.until("the marketplace's category", `document.querySelector('.lane[data-lane="demo-ymm-marketplace"] .slot-v').textContent === "Charging & Starting"`)
		if at := tb.at(); !strings.Contains(at, "f.part_code=DEMO-ALT") {
			t.Errorf("after typing: at %s", at)
		}

		// The filter narrows as it is typed; Down goes to the first
		// option shown, the arrows move the pick without a redraw, and
		// Enter sends it.
		lane := open(tb)
		eval[bool](tb, `(window.marked = true)`)
		all := tb.count(lane + " .opt")
		tb.do(chromedp.Focus(chromedp.CSS(lane + " input[data-filter]")))
		tb.call(func(ctx context.Context) error {
			_, err := chromedp.Call(ctx, input.InsertText, input.InsertTextParams{Text: "1216"})
			return err
		})
		shown := eval[int](tb, `[...document.querySelectorAll('`+lane+` .opt')].filter(o => !o.hidden).length`)
		want := eval[int](tb, `[...document.querySelectorAll('`+lane+` .opt')].filter(o => o.textContent.includes("1216")).length`)
		if shown != want || shown == 0 || shown == all {
			t.Errorf("filtered to 1216: %d shown of %d; want the %d holding it", shown, all, want)
		}
		tb.waitText(lane+" .filter-n", "Showing "+strconv.Itoa(shown)+" of "+strconv.Itoa(all))
		tb.audit("a lane picked up, its choice filtered as it is typed")
		key := func(k, code string, vk int64, text string) {
			tb.call(func(ctx context.Context) error {
				p := input.DispatchKeyEventParams{Type: input.DispatchKeyEventTypeKeyDown, Key: k, Code: code, WindowsVirtualKeyCode: vk, Text: text, UnmodifiedText: text}
				if _, err := chromedp.Call(ctx, input.DispatchKeyEvent, p); err != nil {
					return err
				}
				p.Type, p.Text, p.UnmodifiedText = input.DispatchKeyEventTypeKeyUp, "", ""
				_, err := chromedp.Call(ctx, input.DispatchKeyEvent, p)
				return err
			})
		}
		// Enter (a phone's Search key) takes the focus to the first
		// option shown; Down does the same.
		first := `document.activeElement === document.querySelector('` + lane + ` .opt:not([hidden]) input[type=radio]')`
		key("Enter", "Enter", 13, "\r")
		if !eval[bool](tb, first) {
			t.Fatal("Enter in the filter: the focus is not on the first option shown")
		}
		tb.do(chromedp.Focus(chromedp.CSS(lane + " input[data-filter]")))
		key("ArrowDown", "ArrowDown", 40, "")
		if !eval[bool](tb, first) {
			t.Fatal("Down in the filter: the focus is not on the first option shown")
		}
		key("ArrowDown", "ArrowDown", 40, "")
		form := `document.querySelector("form[data-lanes]")`
		eval[bool](tb, `(window.form = `+form+`, true)`)
		picked := eval[string](tb, `document.activeElement.value`)
		if eval[bool](tb, `new Promise(r => setTimeout(() => r(window.form !== `+form+`), 600))`) {
			t.Error("an arrow key in a choice redrew the lanes")
		}
		key("Enter", "Enter", 13, "\r")
		tb.until("Enter on a pick", `window.form !== `+form+` && document.activeElement.matches('`+lane+` details.choice > summary')`)
		if s := tb.html(lane + " summary"); !strings.Contains(s, "your pick, not confirmed") {
			t.Errorf("after Enter: %s", s)
		}
		if at := tb.at(); !strings.Contains(at, url.QueryEscape(picked)) || !eval[bool](tb, `window.marked === true`) {
			t.Errorf("after Enter: at %s, or the page reloaded; want the pick %s", at, picked)
		}

		tb.do(chromedp.Navigate(srv.URL + "/inventory"))
		tb.wait("html.js section.lanes")
		tb.do(chromedp.Click(chromedp.CSS(`[data-more] a:last-child`)))
		tb.wait(`.lane.st-maybe[data-lane="demo-aces-shaped"] .choice-note`)
		tb.audit("the part that needs its trim or engine")
		if got := eval[[]string](tb, landingLanes); !slices.Equal(got, []string{"yard", "demo-interchange", "demo-aces-shaped", "demo-ymm-marketplace"}) {
			t.Errorf("the part's lanes: %q", got)
		}
		// Back and Forward (#432): Back from a fix's example part reopens
		// the fix list, scrolled where it was; Forward opens the part
		// again; a move in its lanes is a step Back undoes in place.
		tb.do(chromedp.Navigate(srv.URL + "/inventory"))
		tb.wait("html.js #p2-fixes > summary")
		tb.do(chromedp.Click(chromedp.CSS("#p2-fixes > summary")))
		tb.until("the fix list's fragment", `location.hash === "#p2-fixes" && document.getElementById("p2-fixes").open`)
		// A move redraws the lanes and keeps the open list's fragment.
		eval[bool](tb, `(document.querySelector('button[name="move"][value="demo-interchange:right"]').click(), true)`)
		tb.until("the move with the list open", landingLanes+`.join() === "yard,demo-aces-shaped,demo-interchange,demo-ymm-marketplace" && location.hash === "#p2-fixes"`)
		tb.still()
		y := eval[float64](tb, `(document.querySelector("#p2-fixes .eg a").scrollIntoView({block: "center", behavior: "instant"}), scrollY)`)
		if y == 0 {
			t.Fatal("the fix list's example is in view unscrolled: Back's scroll is not tested")
		}
		label := eval[string](tb, `document.querySelector("#p2-fixes .eg a").textContent`)
		tb.do(chromedp.Click(chromedp.CSS("#p2-fixes .eg a")))
		tb.wait(`html.js .lane[data-lane="yard"] input[name="f.stock_number"]`)
		row := eval[string](tb, `location.search`)
		if !strings.Contains(row, "row=") {
			t.Fatalf("the example opened %s; want a row", row)
		}
		// An example is named as every list names a part: its type, its
		// vehicle, then its stock number.
		if got := eval[string](tb, `document.querySelector('.lane[data-lane="yard"] input[name="f.stock_number"]').value`); !strings.HasSuffix(label, " · "+got) || strings.HasPrefix(label, got) {
			t.Errorf("the example %s opened the part %s", label, got)
		}
		tb.history(-1)
		tb.wait("html.js #p2-fixes[open]")
		tb.until("Back's scroll", `Math.abs(scrollY - `+strconv.FormatFloat(y, 'f', 0, 64)+`) < 4`)
		if at := tb.at(); !strings.HasSuffix(at, "#p2-fixes") {
			t.Errorf("after Back: at %s", at)
		}
		tb.history(1)
		tb.wait(`html.js .lane[data-lane="yard"] input[name="f.stock_number"]`)
		if got := eval[string](tb, `location.search`); got != row {
			t.Errorf("Forward opened %s; want the row %s", got, row)
		}
		eval[bool](tb, `(window.marked = true)`)
		before := eval[[]string](tb, landingLanes)
		tb.do(chromedp.Click(chromedp.CSS(`button[name="move"][value="demo-interchange:right"]`)))
		tb.until("the move", landingLanes+`.join() !== `+strconv.Quote(strings.Join(before, ",")))
		// Each fix's example parts follow the move.
		tb.until("the examples' order", `[...document.querySelectorAll(".why-not .eg a")].every(a => new URL(a.href).searchParams.get("lanes") === `+landingLanes+`.join())`)
		tb.history(-1)
		tb.until("Back from the move", landingLanes+`.join() === `+strconv.Quote(strings.Join(before, ","))+` && location.search === `+strconv.Quote(row))
		if !eval[bool](tb, `window.marked === true`) {
			t.Error("Back from a move reloaded the page; want the lanes drawn in place")
		}
		tb.history(1)
		tb.until("Forward to the move", landingLanes+`.join() !== `+strconv.Quote(strings.Join(before, ",")))
		// In two columns on a short screen the lanes run past its foot: a
		// lane held at the screen's top edge scrolls the page, and moves
		// two places up (#432). A phone's lanes sit in a row, and
		// TestLandingLaneSwipe runs them.
		tb.window(744, 560)
		tb.do(chromedp.Navigate(srv.URL + "/inventory?demo=demo-yard"))
		tb.wait("html.js section.lanes")
		eval[bool](tb, `(document.querySelector('.lane[data-lane="demo-ymm-marketplace"] .grip').scrollIntoView({block: "center", behavior: "instant"}), true)`)
		grip := eval[[]float64](tb, `(r => [r.left + r.width / 2, r.top + r.height / 2])(document.querySelector('.lane[data-lane="demo-ymm-marketplace"] .grip').getBoundingClientRect())`)
		mouse := func(typ input.DispatchMouseEventType, x, y float64) {
			tb.call(func(ctx context.Context) error {
				p := input.DispatchMouseEventParams{Type: typ, X: x, Y: y, Button: input.MouseButtonLeft, Buttons: 1, ClickCount: 1}
				if typ == input.DispatchMouseEventTypeMouseReleased {
					p.Buttons = 0
				}
				_, err := chromedp.Call(ctx, input.DispatchMouseEvent, p)
				return err
			})
		}
		mouse(input.DispatchMouseEventTypeMouseMoved, grip[0], grip[1])
		mouse(input.DispatchMouseEventTypeMousePressed, grip[0], grip[1])
		for i := 1; i <= 5; i++ {
			mouse(input.DispatchMouseEventTypeMouseMoved, grip[0], grip[1]-(grip[1]-8)*float64(i)/5)
		}
		// Held at the edge, the page scrolls until the lane is past the
		// interchange receiver's middle and not the yard's.
		shifted := `(id => (document.querySelector('.lane[data-lane="' + id + '"]').style.transform || "") !== "")`
		tb.until("the edge scroll", shifted+`("demo-interchange") && !`+shifted+`("yard")`)
		mouse(input.DispatchMouseEventTypeMouseReleased, grip[0], 8)
		tb.until("the two-place drag", landingLanes+`.join() === "yard,demo-ymm-marketplace,demo-interchange,demo-aces-shaped"`)

		// Held at the bottom edge, the page scrolls only until the list's
		// end is on screen.
		tb.still()
		eval[bool](tb, `(document.querySelector('.lane[data-lane="demo-interchange"] .grip').scrollIntoView({block: "center", behavior: "instant"}), true)`)
		grip = eval[[]float64](tb, `(r => [r.left + r.width / 2, r.top + r.height / 2])(document.querySelector('.lane[data-lane="demo-interchange"] .grip').getBoundingClientRect())`)
		end := eval[float64](tb, `document.querySelector("form[data-lanes] .lane-row").getBoundingClientRect().bottom + scrollY`)
		// The last place is the next column's: the lane is carried across
		// to it as it goes down.
		last := eval[float64](tb, `(r => r.left + 24)(document.querySelector('.lane[data-lane="demo-aces-shaped"]').getBoundingClientRect())`)
		mouse(input.DispatchMouseEventTypeMouseMoved, grip[0], grip[1])
		mouse(input.DispatchMouseEventTypeMousePressed, grip[0], grip[1])
		for i := 1; i <= 5; i++ {
			mouse(input.DispatchMouseEventTypeMouseMoved, grip[0]+(last-grip[0])*float64(i)/5, grip[1]+(552-grip[1])*float64(i)/5)
		}
		eval[bool](tb, `new Promise(r => setTimeout(() => r(true), 2000))`)
		if bottom := eval[float64](tb, `scrollY + innerHeight`); bottom > end+80 {
			t.Errorf("held at the bottom edge for 2 s, the page scrolled to %.0f, past the lanes' end at %.0f", bottom, end)
		}
		mouse(input.DispatchMouseEventTypeMouseReleased, last, 552)
		tb.until("the drag to the end", landingLanes+`.join() === "yard,demo-ymm-marketplace,demo-aces-shaped,demo-interchange"`)
		tb.window(1280, 900)

		tb.mu.Lock()
		defer tb.mu.Unlock()
		if len(tb.thrown) > 0 {
			t.Errorf("thrown: %q", tb.thrown)
		}
	})
}
