package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// The landing in a browser (ADR 0013): headless Chrome or Chromium
// driven over the DevTools protocol, each run in a browser of its own with
// a fresh profile. An installed Service Worker survives JavaScript being
// turned off, so a profile that ran the pages with JavaScript would answer
// the JavaScript-off run from the worker.

// axeVersion is testdata/axe.min.js: axe.min.js of npm's axe-core at this
// version, byte for byte, held to axeSHA256 (TestAxePin). scripts/tools.sh
// outdated reports a newer release. To bump, replace the file from the
// package, then this version and the hash.
const axeVersion = "4.14.1"

// axeSHA256 is testdata/axe.min.js's sha256; npm lists the tarball's
// integrity as
// sha512-FHfa+lmNjQZfJz1q8wKqIDwC6DExcHt/pkjNQb09a3NPjCKg2rhu5qb2S4r76ASyFNNtuFooJpZe37OgudVGtQ==.
const axeSHA256 = "29348999450cdf2849a8e70b7912fc2da85a849da39c0d0d5394f51d4a9ed95c"

//go:embed testdata/axe.min.js
var axeJS string

// TestAxePin holds the vendored axe-core to its pin.
func TestAxePin(t *testing.T) {
	sum := sha256.Sum256([]byte(axeJS))
	if got := hex.EncodeToString(sum[:]); got != axeSHA256 {
		t.Errorf("testdata/axe.min.js: sha256 %s; want %s, axe-core %s's", got, axeSHA256, axeVersion)
	}
	if !strings.HasPrefix(axeJS, "/*! axe v"+axeVersion+"\n") {
		t.Errorf("testdata/axe.min.js does not say it is axe v%s", axeVersion)
	}
}

// chromePath is the browser the runs use: $NITROVIN_CHROME, else a Chrome
// or Chromium on PATH or in /Applications; "" when there is none.
func chromePath() string {
	if p := os.Getenv("NITROVIN_CHROME"); p != "" {
		return p
	}
	for _, name := range []string{
		"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "chrome",
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Chromium.app/Contents/MacOS/Chromium",
	} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

// tab is one browser's one tab, at base, the page's server, with
// JavaScript or without.
type tab struct {
	t    *testing.T
	ctx  context.Context
	base string
	js   bool
	mu   sync.Mutex
	// thrown are the exceptions thrown in the tab.
	thrown []string
}

// newTab starts a browser with a fresh profile, JavaScript off or on. With
// JavaScript on, every page records what CSP refused, and may use the
// clipboard. The back/forward cache is off, besides chromedp's defaults:
// a page it restores is no new document to the DevTools protocol, so
// queries wait on the one that left. Back and forward without JavaScript
// load the page again; with it, landing.js draws the lanes in place.
func newTab(t *testing.T, path, base string, js bool) *tab {
	t.Helper()
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(path), chromedp.NoSandbox,
		chromedp.Flag("disable-features", "Translate,BlinkGenPropertyTrees,BackForwardCache"))
	actx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	ctx, cancel := chromedp.NewContext(actx)
	t.Cleanup(func() { cancel(); cancelAlloc() })
	tb := &tab{t: t, ctx: ctx, base: base, js: js}
	if err := chromedp.Listen(ctx, func(ev any) {
		if e, ok := ev.(*runtime.EventExceptionThrown); ok {
			tb.mu.Lock()
			tb.thrown = append(tb.thrown, e.ExceptionDetails.Text+" "+e.ExceptionDetails.URL)
			tb.mu.Unlock()
		}
	}); err != nil {
		t.Fatal(err)
	}
	if !js {
		tb.call(func(ctx context.Context) error {
			_, err := chromedp.Call(ctx, emulation.SetScriptExecutionDisabled, emulation.SetScriptExecutionDisabledParams{Value: true})
			return err
		})
	} else {
		tb.call(func(ctx context.Context) error {
			_, err := chromedp.Call(ctx, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
				Source: `window.refused = []; document.addEventListener("securitypolicyviolation", e => refused.push(e.violatedDirective + " " + e.blockedURI));`,
			})
			if err != nil {
				return err
			}
			for _, name := range []string{"clipboard-read", "clipboard-write"} {
				_, err = chromedp.CallBrowser(ctx, browser.SetPermission, browser.SetPermissionParams{
					Permission: &browser.PermissionDescriptor{Name: name}, Setting: browser.PermissionSettingGranted, Origin: base,
				})
				if err != nil {
					return err
				}
			}
			return nil
		})
	}
	return tb
}

// call runs f with a minute to finish, failing the test on its error.
func (tb *tab) call(f func(ctx context.Context) error) {
	tb.t.Helper()
	ctx, cancel := context.WithTimeout(tb.ctx, time.Minute)
	defer cancel()
	if err := f(ctx); err != nil {
		tb.t.Fatal(err)
	}
}

// do runs the actions in order.
func (tb *tab) do(actions ...chromedp.Action[chromedp.Void]) {
	tb.t.Helper()
	tb.call(func(ctx context.Context) error { return chromedp.Do(ctx, actions...) })
}

// eval is the value of expression in the page.
func eval[T any](tb *tab, expression string) T {
	tb.t.Helper()
	var v T
	tb.call(func(ctx context.Context) (err error) {
		v, err = chromedp.Run(ctx, chromedp.Evaluate[T](expression, chromedp.EvalAwaitPromise))
		return err
	})
	return v
}

// at is the tab's URL, path and query, from its history: no script needed.
func (tb *tab) at() string {
	tb.t.Helper()
	var h page.GetNavigationHistoryResult
	tb.call(func(ctx context.Context) (err error) {
		h, err = chromedp.Run(ctx, chromedp.NavigationEntries())
		return err
	})
	return strings.TrimPrefix(h.Entries[h.CurrentIndex].URL, tb.base)
}

// html is the outer HTML of the first element sel matches, waiting for it.
func (tb *tab) html(sel string) string {
	tb.t.Helper()
	var s string
	tb.call(func(ctx context.Context) (err error) {
		s, err = chromedp.Run(ctx, chromedp.OuterHTML(chromedp.CSS(sel)))
		return err
	})
	return s
}

// count is how many elements sel matches now.
func (tb *tab) count(sel string) int {
	tb.t.Helper()
	var nodes []*chromedp.Node
	tb.call(func(ctx context.Context) (err error) {
		nodes, err = chromedp.Run(ctx, chromedp.Nodes(chromedp.CSSAll(sel), chromedp.AtLeast(0)))
		return err
	})
	return len(nodes)
}

// attributes are the attributes of each element sel matches, as the page
// has them, none when it matches nothing: no script needed.
func attributes(tb *tab, sel string) []map[string]string {
	tb.t.Helper()
	if tb.count(sel) == 0 {
		return nil
	}
	var out []map[string]string
	tb.call(func(ctx context.Context) (err error) {
		out, err = chromedp.Run(ctx, chromedp.AttributesAll(chromedp.CSSAll(sel)))
		return err
	})
	return out
}

// wait waits until sel matches.
func (tb *tab) wait(sel string) {
	tb.t.Helper()
	tb.do(chromedp.WaitReady(chromedp.CSS(sel)))
}

// violation is one axe finding: the rule, its impact, where, and axe's
// account of the first place.
type violation struct {
	ID      string   `json:"id"`
	Impact  string   `json:"impact"`
	Help    string   `json:"help"`
	Targets []string `json:"targets"`
	Summary string   `json:"summary"`
}

// audit runs axe on the page as it is now, in the light color scheme and
// in the dark, and fails on any violation: WCAG 2.2 A and AA, and axe's
// best practices. A lane moved is drawn in by animations that end, and
// the audit waits for them: a frame of one is no state of the page. Without JavaScript, the page's scripts never ran;
// scripts are let run for the audit alone, which runs none of the page's.
func (tb *tab) audit(state string) {
	tb.t.Helper()
	if !tb.js {
		tb.scripts(true)
		defer tb.scripts(false)
	}
	if !eval[bool](tb, `typeof axe === "object"`) {
		tb.call(func(ctx context.Context) error {
			_, err := chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](axeJS))
			return err
		})
	}
	for _, scheme := range []string{"light", "dark"} {
		tb.call(func(ctx context.Context) error {
			_, err := chromedp.Call(ctx, emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{
				Features: []*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: scheme}},
			})
			return err
		})
		found := eval[[]violation](tb, `Promise.all(document.getAnimations()
			.filter(a => a.effect && Number.isFinite(a.effect.getComputedTiming().endTime))
			.map(a => a.finished.catch(() => {}))
		).then(() => axe.run(document, {resultTypes: ["violations"]})).then(r => r.violations.map(v => ({
			id: v.id, impact: v.impact, help: v.help, targets: v.nodes.map(n => n.target.join(" ")), summary: v.nodes[0].failureSummary,
		})))`)
		for _, v := range found {
			tb.t.Errorf("%s, %s: axe %s (%s): %s, at %q: %s", state, scheme, v.ID, v.Impact, v.Help, v.Targets, v.Summary)
		}
	}
	tb.call(func(ctx context.Context) error {
		_, err := chromedp.Call(ctx, emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{})
		return err
	})
}

// history goes delta steps back (negative) or forward in the tab's history,
// without waiting for a load: a page from the back/forward cache, or one
// landing.js redraws, fires none.
func (tb *tab) history(delta int) {
	tb.t.Helper()
	tb.call(func(ctx context.Context) error {
		h, err := chromedp.Run(ctx, chromedp.NavigationEntries())
		if err != nil {
			return err
		}
		i := int(h.CurrentIndex) + delta
		if i < 0 || i >= len(h.Entries) {
			tb.t.Fatalf("history %+d from entry %d of %d", delta, h.CurrentIndex, len(h.Entries))
		}
		_, err = chromedp.Call(ctx, page.NavigateToHistoryEntry, page.NavigateToHistoryEntryParams{EntryID: h.Entries[i].ID})
		return err
	})
}

// scripts lets the page run scripts, or not.
func (tb *tab) scripts(on bool) {
	tb.t.Helper()
	tb.call(func(ctx context.Context) error {
		_, err := chromedp.Call(ctx, emulation.SetScriptExecutionDisabled, emulation.SetScriptExecutionDisabledParams{Value: !on})
		return err
	})
}

// still waits until the page is still: no animation that ends is
// running, and the page and each sideways scroller stand where they stood
// 150 ms before. A redraw's slide and its smooth scroll to the focus move
// what a click aims at; a visitor clicks what they see, once it stops.
func (tb *tab) still() {
	tb.t.Helper()
	eval[bool](tb, `new Promise(r => {
		const at = () => [scrollX, scrollY, ...[...document.querySelectorAll("[data-scroll]")].map(s => s.scrollLeft)].join();
		let was = "";
		const t = setInterval(() => {
			const now = at();
			const moving = document.getAnimations().some(a => a.playState === "running" && a.effect && Number.isFinite(a.effect.getComputedTiming().endTime));
			if (now === was && !moving) {
				clearInterval(t);
				r(true);
			}
			was = now;
		}, 150);
	})`)
}

// waitText waits, up to 10 s, for the text of the element sel matches to
// be want, and fails with what it is instead.
func (tb *tab) waitText(sel, want string) {
	tb.t.Helper()
	js, err := json.Marshal([2]string{sel, want})
	if err != nil {
		tb.t.Fatal(err)
	}
	got := eval[string](tb, `new Promise(resolve => {
		const [sel, want] = `+string(js)+`, start = Date.now();
		(function poll() {
			const el = document.querySelector(sel), text = el ? el.textContent : "(no " + sel + ")";
			if (text === want || Date.now() - start > 10000) resolve(text); else setTimeout(poll, 50);
		})();
	})`)
	if got != want {
		tb.t.Errorf("%s: %q; want %q", sel, got, want)
	}
}
