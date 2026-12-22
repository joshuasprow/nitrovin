package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
)

// TestServeDecoder (#527, ADR 0034): serve answers `/` with the VIN
// decoder and /inventory with the landing, each a page as curl asks for
// it, with no Accept header; and a link to the landing from when it was
// `/` moves to /inventory for good, its query as it was.
func TestServeDecoder(t *testing.T) {
	fixtureData(t)
	srv := httptest.NewServer(seededServer(t, nil))
	t.Cleanup(srv.Close)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(target, accept string) (int, string, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, srv.URL+target, nil)
		if err != nil {
			t.Fatal(err)
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Location"), string(body)
	}
	for _, accept := range []string{"", "text/html", "*/*"} {
		for target, want := range map[string]string{
			"/":                               `<h1 class="dz-h"><label for="vin">Decode a VIN</label></h1>`,
			"/?vin=1FTEW1EG5FF100212":         `<h2 id="dz-name" class="dz-name">2015 Ford F-150</h2>`,
			"/inventory":                      `<form class="chain" method="get" action="/inventory#part" data-lanes`,
			"/inventory?demo=demo-yard&row=3": `<form class="chain" method="get" action="/inventory#part" data-lanes`,
		} {
			if status, _, body := get(target, accept); status != http.StatusOK || !strings.Contains(body, want) {
				t.Errorf("GET %s, Accept %q: %d; want 200 with %s\n%.400s", target, accept, status, want, body)
			}
		}
		for target, want := range map[string]string{
			"/?demo=demo-yard":                  "/inventory?demo=demo-yard",
			"/?demo=demo-yard&row=3&lanes=yard": "/inventory?demo=demo-yard&row=3&lanes=yard",
			"/?f.vin=1FTEW1EG7FFA12345":         "/inventory?f.vin=1FTEW1EG7FFA12345",
			"/?from.vin=1FTEW1EG7FFA12345":      "/?vin=1FTEW1EG7FFA12345",
			"/ui/decode?vin=1FTEW1EG7FFA12345":  "/?vin=1FTEW1EG7FFA12345",
		} {
			if status, loc, _ := get(target, accept); status != http.StatusMovedPermanently || loc != want {
				t.Errorf("GET %s, Accept %q: %d to %q; want 301 to %q", target, accept, status, loc, want)
			}
		}
	}
	// The decoder's request is the server's own: what the page shows for
	// a VIN, /v1/translate answers.
	_, _, page := get("/?vin=1FTEW1EG5FF100212", "")
	_, rest, ok := strings.Cut(page, "<pre><code>curl -s &#39;"+srv.URL)
	target, _, ok2 := strings.Cut(rest, "&#39;</code></pre>")
	if !ok || !ok2 {
		t.Fatalf("the decoder shows no request:\n%s", page)
	}
	if status, _, body := get(strings.ReplaceAll(target, "&amp;", "&"), ""); status != http.StatusOK || !strings.Contains(body, `"vocabulary":"demo-interchange-vehicles","entries":[{"entry":{"make":"FORD","model":"F150 PICKUP"}`) {
		t.Errorf("the decoder's request, GET %s: %d\n%.600s", target, status, body)
	}
}

// TestDecoderPage (#527, ADR 0034) runs the decoder in Chrome against a
// server that loaded the seed, without JavaScript, which the page has no
// use for: empty, on a VIN, on a mistyped one and on a partial one, axe
// auditing each at 1280, 390 and 320 px in both colour schemes. At no
// width does the page scroll sideways, and it loads no script. A VIN
// typed into the box and sent is the page on that VIN. CI (CI set) needs
// the browser.
func TestDecoderPage(t *testing.T) {
	path := chromePath()
	if path == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome or Chromium to run the decoder in: set NITROVIN_CHROME")
		}
		t.Skip("no Chrome or Chromium: set NITROVIN_CHROME to run the decoder in a browser")
	}
	fixtureData(t)
	srv := httptest.NewServer(seededServer(t, nil))
	t.Cleanup(srv.Close)

	tb := newTab(t, path, srv.URL, false)
	for _, state := range []struct{ name, target, wait string }{
		{"empty", "/", ".dz-ex a"},
		{"decoded", "/?vin=1FTEW1EG5FF100212", ".dz-table tbody tr"},
		{"mistyped", "/?vin=1FTEW1EG6FF100212", ".dz-notes li"},
		{"partial", "/?vin=1FTEW1EG*FF", ".dz-notes li"},
	} {
		for _, w := range [][2]int64{{1280, 900}, {390, 844}, {320, 640}} {
			tb.window(w[0], w[1])
			tb.do(chromedp.Navigate(srv.URL + state.target))
			tb.wait("main.dz " + state.wait)
			what := "the decoder, " + state.name + ", " + strconv.FormatInt(w[0], 10) + " px"
			tb.audit(what)
			if over := eval[int](tb, `document.documentElement.scrollWidth - document.documentElement.clientWidth`); over > 0 {
				t.Errorf("%s: scrolls sideways by %d px", what, over)
			}
			if n := eval[int](tb, `document.scripts.length`); n != 0 {
				t.Errorf("%s: loads %d scripts; want none", what, n)
			}
		}
	}
	// At 1280 px the box and the table share the first screen.
	tb.window(1280, 900)
	tb.do(chromedp.Navigate(srv.URL + "/?vin=1FTEW1EG5FF100212"))
	tb.wait("main.dz .dz-table tbody tr")
	if below := eval[int](tb, `Math.round(document.querySelector(".dz-table").getBoundingClientRect().bottom - innerHeight)`); below > 0 {
		t.Errorf("the decoder at 1280 by 900: the table ends %d px below the first screen", below)
	}
	if got := tb.html(".dz-table"); !strings.Contains(got, "F150 PICKUP") || !strings.Contains(got, "Invented for the demo") || !strings.Contains(got, "Public data, NHTSA’s vPIC") {
		t.Errorf("the decoder's table: %s", got)
	}

	// The box is a GET form: a VIN sent is the page on that VIN.
	tb.do(chromedp.Navigate(srv.URL + "/"))
	tb.wait("main.dz #vin")
	if !eval[bool](tb, `(document.querySelector("#vin").value = "5YJ3E1EA3JF100747") !== ""`) {
		t.Fatal("the box takes no VIN")
	}
	tb.do(chromedp.Click(chromedp.CSS(".dz-box button")))
	tb.wait("main.dz .dz-table tbody tr")
	if at := eval[string](tb, `location.pathname + location.search`); at != "/?vin=5YJ3E1EA3JF100747" {
		t.Errorf("the box sent: the page is %s; want /?vin=5YJ3E1EA3JF100747", at)
	}
	if got := tb.html(".dz-name"); !strings.Contains(got, "2018 Tesla Model 3") {
		t.Errorf("the box sent: %s", got)
	}
	// Its last link is the landing, at its own address.
	tb.do(chromedp.Click(chromedp.CSS(".dz-more a")))
	tb.wait("#part form.chain")
	if at := eval[string](tb, `location.pathname`); at != "/inventory" {
		t.Errorf("the decoder's link to the landing: the page is %s; want /inventory", at)
	}
}
