package main

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
)

// allLanes is every lane of the seed with pkg/ui's three more partners,
// shown: seven partners, more than a row at 1280 px holds.
const allLanes = "/inventory?demo=demo-yard&lanes=yard,demo-interchange,demo-salvage-exchange,demo-aces-shaped,demo-regional-parts-locator,demo-ymm-marketplace,demo-ymm-wholesale,demo-aa-other-spine"

// TestLandingLanesShown (#468) runs the lanes with more partners than a
// row holds, in Chrome: the default shows the yard's lane and three
// partners; a lane removed and one added, by their buttons without
// JavaScript and in place with it, are each a step Back undoes; a card's
// Show in lanes adds its lane; from 64 rem, and on a phone, the lanes
// scroll sideways in a region the keyboard reaches, and a lane dragged near the row's edge
// scrolls the row. axe audits every width in both colour schemes. CI (CI
// set) needs the browser.
func TestLandingLanesShown(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run the landing in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run the landing in a browser")
	}
	fixtureData(t)
	srv := httptest.NewServer(seededServer(t, nil, filepath.Join("..", "..", "pkg", "ui", "testdata", "partners"), filepath.Join("..", "..", "pkg", "ui", "testdata", "otherspine")))
	t.Cleanup(srv.Close)
	lanes := func(tb *tab) string { return strings.Join(eval[[]string](tb, landingLanes), ",") }
	const shown = "yard,demo-interchange,demo-salvage-exchange,demo-aces-shaped"

	t.Run("JavaScript off", func(t *testing.T) {
		tb := newTab(t, path, srv.URL, false)
		tb.window(1280, 900)
		tb.do(chromedp.Navigate(srv.URL + "/inventory"))
		tb.wait("section.lanes")
		if got := lanes(tb); got != shown {
			t.Fatalf("the default lanes: %s; want %s", got, shown)
		}
		tb.do(chromedp.Click(chromedp.CSS(`button[name="drop"][value="demo-salvage-exchange"]`)))
		tb.wait(`#lanes-add button[value="demo-salvage-exchange"]`)
		if got := lanes(tb); got != "yard,demo-interchange,demo-aces-shaped" {
			t.Errorf("after Remove: %s", got)
		}
		tb.history(-1)
		tb.wait(`.lane[data-lane="demo-salvage-exchange"]`)
		if got := lanes(tb); got != shown {
			t.Errorf("Back from Remove: %s", got)
		}
		tb.do(chromedp.Click(chromedp.CSS(`#lanes-add button[value="demo-ymm-wholesale"]`)))
		tb.wait(`.lane[data-lane="demo-ymm-wholesale"]`)
		if got := lanes(tb); got != shown+",demo-ymm-wholesale" {
			t.Errorf("after Add: %s", got)
		}
		tb.do(chromedp.Click(chromedp.CSS(`.card[data-partner="demo-ymm-marketplace"] a.show-lane`)))
		tb.wait(`.lane[data-lane="demo-ymm-marketplace"]`)
		for _, w := range [][2]int64{{1280, 900}, {744, 1133}, {390, 844}, {320, 640}} {
			tb.window(w[0], w[1])
			tb.do(chromedp.Navigate(srv.URL + allLanes))
			tb.wait("section.lanes")
			tb.audit("seven partners, " + strconv.FormatInt(w[0], 10) + " px")
		}
	})

	t.Run("JavaScript on", func(t *testing.T) {
		tb := newTab(t, path, srv.URL, true)
		tb.window(1280, 900)
		tb.do(chromedp.Navigate(srv.URL + "/inventory"))
		tb.wait("html.js section.lanes")
		if got := lanes(tb); got != shown {
			t.Fatalf("the default lanes: %s; want %s", got, shown)
		}
		eval[bool](tb, `(window.marked = true)`)
		tb.do(chromedp.Click(chromedp.CSS(`button[name="drop"][value="demo-salvage-exchange"]`)))
		tb.until("Remove", landingLanes+`.join() === "yard,demo-interchange,demo-aces-shaped"`)
		tb.until("the removal said", `document.querySelector("[data-live]").textContent.startsWith("demo-salvage-exchange is removed")`)
		if got := eval[string](tb, `document.activeElement.value || ""`); got != "demo-aces-shaped" {
			t.Errorf("after Remove the focus is on %q; want the next lane's remove button", got)
		}
		tb.history(-1)
		tb.until("Back from Remove", landingLanes+`.join() === "`+shown+`"`)
		tb.do(chromedp.Click(chromedp.CSS(`#lanes-add button[value="demo-ymm-wholesale"]`)))
		tb.until("Add", landingLanes+`.join() === "`+shown+`,demo-ymm-wholesale"`)
		tb.do(chromedp.Click(chromedp.CSS(`.card[data-partner="demo-regional-parts-locator"] a.show-lane`)))
		tb.until("Show in lanes", landingLanes+`.join() === "`+shown+`,demo-ymm-wholesale,demo-regional-parts-locator"`)
		if !eval[bool](tb, `window.marked === true`) {
			t.Error("Remove or Add reloaded the page; want the lanes drawn in place")
		}
		tb.history(-1)
		tb.until("Back from Show in lanes", landingLanes+`.join() === "`+shown+`,demo-ymm-wholesale"`)

		// A long description's more opens the rest. The Back above may
		// still be redrawing the lanes once their order holds, and a
		// click on a lane about to be replaced is lost, so the button is
		// pressed until it says it is open; a redraw keeps it open.
		more := `.lane[data-lane="demo-salvage-exchange"] [data-kind-more]`
		tb.until("more opens the description", `(b => !!b && (b.getAttribute("aria-expanded") === "true" || (b.click(), false)))(document.querySelector('`+more+`'))`)

		// The scroller is a region the keyboard reaches and scrolls.
		tb.do(chromedp.Navigate(srv.URL + allLanes))
		tb.wait("html.js section.lanes")
		sc := `document.querySelector("[data-scroll]")`
		if !eval[bool](tb, sc+`.scrollWidth > `+sc+`.clientWidth && `+sc+`.classList.contains("more-r")`) {
			t.Fatal("seven partners at 1280 px do not scroll sideways, or the side with more is not faded")
		}
		if eval[bool](tb, `[...document.querySelectorAll(".lane .name")].some(n => n.scrollWidth > n.clientWidth + 1)`) {
			t.Error("a partner's name overflows its lane")
		}
		// At its narrowest a lane's foot is one row of 44 px controls.
		if got := eval[string](tb, `[...document.querySelectorAll(".lane[data-lane]")].map(l => {
			const bs = [...l.querySelectorAll(".lane-foot button")].map(b => b.getBoundingClientRect());
			return new Set(bs.map(r => Math.round(r.top))).size === 1 && bs.every(r => r.width >= 44 && r.height >= 44) ? "" : l.dataset.lane;
		}).filter(Boolean).join()`); got != "" {
			t.Errorf("the foot wraps, or a control is under 44 px, in %s", got)
		}
		eval[bool](tb, `(`+sc+`.focus(), true)`)
		tb.call(func(ctx context.Context) error {
			p := input.DispatchKeyEventParams{Type: input.DispatchKeyEventTypeRawKeyDown, Key: "ArrowRight", Code: "ArrowRight", WindowsVirtualKeyCode: 39}
			for range 6 {
				if _, err := chromedp.Call(ctx, input.DispatchKeyEvent, p); err != nil {
					return err
				}
			}
			return nil
		})
		tb.until("the arrow keys scroll the lanes", sc+`.scrollLeft > 0 && `+sc+`.classList.contains("more-l")`)

		// Tab from the region: each control focused in it is scrolled
		// fully inside it, clear of the faded band at an edge with more
		// beyond it (WCAG 2.4.11).
		eval[bool](tb, `(`+sc+`.scrollLeft = 0, `+sc+`.focus(), true)`)
		still := `new Promise(r => { let x = -1; const t = setInterval(() => { const s = document.querySelector("[data-scroll]").scrollLeft; if (s === x) { clearInterval(t); r(true); } x = s; }, 120); })`
		eval[bool](tb, still)
		clear := `(() => {
			const s = document.querySelector("[data-scroll]"), a = document.activeElement;
			if (!s.contains(a) || a === s) return "out";
			const b = s.getBoundingClientRect(), r = a.getBoundingClientRect(), more = s.scrollWidth - s.clientWidth;
			if (r.left < b.left - 1 || r.right > b.right + 1) return "outside the scroller";
			if (s.scrollLeft > 1 && r.left < b.left + 63) return "under the left fade";
			if (s.scrollLeft < more - 1 && r.right > b.right - 63) return "under the right fade";
			return "";
		})()`
		tabbed := 0
		for range 80 {
			tb.call(func(ctx context.Context) error {
				p := input.DispatchKeyEventParams{Type: input.DispatchKeyEventTypeRawKeyDown, Key: "Tab", Code: "Tab", WindowsVirtualKeyCode: 9}
				if _, err := chromedp.Call(ctx, input.DispatchKeyEvent, p); err != nil {
					return err
				}
				p.Type = input.DispatchKeyEventTypeKeyUp
				_, err := chromedp.Call(ctx, input.DispatchKeyEvent, p)
				return err
			})
			eval[bool](tb, still)
			got := eval[string](tb, clear)
			if got == "out" {
				break
			}
			tabbed++
			if got != "" {
				t.Fatalf("Tab %d: %s is %s: %s", tabbed, eval[string](tb, `document.activeElement.id`), got, eval[string](tb, `JSON.stringify([document.querySelector("[data-scroll]").scrollLeft, document.querySelector("[data-scroll]").getBoundingClientRect().left, document.activeElement.getBoundingClientRect().left])`))
			}
		}
		if tabbed < 10 || eval[float64](tb, sc+`.scrollLeft`) < 400 {
			t.Errorf("Tab reached %d controls in the lanes and scrolled them %v px; want it through the row", tabbed, eval[float64](tb, sc+`.scrollLeft`))
		}

		// A lane held near the row's right edge scrolls the row.
		eval[bool](tb, `(`+sc+`.scrollLeft = 0, document.querySelector('.lane[data-lane="demo-interchange"] .grip').scrollIntoView({block: "center", behavior: "instant"}), true)`)
		eval[bool](tb, `new Promise(r => setTimeout(() => r(true), 300))`)
		grip := eval[[]float64](tb, `(r => [r.left + r.width / 2, r.top + r.height / 2])(document.querySelector('.lane[data-lane="demo-interchange"] .grip').getBoundingClientRect())`)
		edge := eval[float64](tb, sc+`.getBoundingClientRect().right - 10`)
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
			mouse(input.DispatchMouseEventTypeMouseMoved, grip[0]+(edge-grip[0])*float64(i)/5, grip[1])
		}
		tb.until("the edge scroll", sc+`.scrollLeft > 200`)
		mouse(input.DispatchMouseEventTypeMouseReleased, edge, grip[1])
		tb.until("the drag along the scrolled row", `!`+landingLanes+`.join().startsWith("yard,demo-interchange,")`)

		// In two columns the lanes do not scroll: no region, no tab stop.
		// On a phone they sit in a row again, a region.
		tb.window(744, 1133)
		tb.until("no region in two columns", `!`+sc+`.hasAttribute("tabindex") && !`+sc+`.hasAttribute("role")`)
		tb.window(390, 844)
		tb.until("a region on a phone", sc+`.tabIndex === 0 && `+sc+`.getAttribute("role") === "region"`)
		tb.window(1280, 900)
		tb.until("a region again in a row", sc+`.tabIndex === 0 && `+sc+`.getAttribute("role") === "region"`)

		tb.mu.Lock()
		defer tb.mu.Unlock()
		if len(tb.thrown) > 0 {
			t.Errorf("thrown: %q", tb.thrown)
		}
	})
}
