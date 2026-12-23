package ui

import (
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// builtInSeed is the server's pages over the seed built in, as `serve
// --seed` loads it, and more files after it.
func builtInSeed(t *testing.T, more ...*vocab.File) *Handler {
	t.Helper()
	files, err := Seed()
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nitrovin.NewTranslator(embedded(t), append(files, more...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	return New(served{tr}, log.New(io.Discard, "", 0))
}

// decoderRows are the decoder's table, a row a vocabulary: its name, its
// words and where they come from, tags dropped.
func decoderRows(t *testing.T, body string) map[string][2]string {
	t.Helper()
	tag := regexp.MustCompile(`<[^>]*>`)
	text := func(s string) string { return strings.Join(strings.Fields(tag.ReplaceAllString(s, " ")), " ") }
	rows := map[string][2]string{}
	for _, m := range regexp.MustCompile(`<tr><th scope="row">([^<]*)</th><td>(.*?)</td><td class="dz-src">([^<]*)</td></tr>`).FindAllStringSubmatch(body, -1) {
		rows[m[1]] = [2]string{text(m[2]), m[3]}
	}
	return rows
}

// TestDecoder (#527, ADR 0034): `/` is the VIN decoder. Empty, it is the
// box, example VINs and the request it makes. On a VIN it is the vehicle
// as vPIC reports it, with the data month, and the same vehicle in every
// vehicle vocabulary loaded, each saying where its words come from, from
// one translation, whose request the page shows. A mistyped or a partial
// VIN decodes, its error codes said in words; a VIN no vocabulary knows
// says so a row; only a VIN too long to be one is refused. The page
// links the stylesheet and no script.
func TestDecoder(t *testing.T) {
	h := builtInSeed(t)
	// The page names the data month it carries, whichever go.mod pins.
	month := h.info().DataMonth
	const form = `<form class="dz-form" method="get" action="/">`
	const curl = `<pre><code>curl -s &#39;http://example.com/v1/translate?from.vin=`
	const to = `&amp;to=demo-aces-vehicles&amp;to=demo-interchange-vehicles&amp;to=demo-vehicles&amp;to=demo-yard-vehicles&amp;to=demo-ymm-vehicles&#39;</code></pre>`

	status, hdr, body := response(t, h, "GET", "/", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /: %d\n%.600s", status, body)
	}
	if ct := hdr.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("GET /: Content-Type %q", ct)
	}
	for _, want := range []string{
		"<title>VIN decoder · nitrovin</title>",
		form,
		`<h1 class="dz-h"><label for="vin">Decode a VIN</label></h1>`,
		`<input id="vin" name="vin" value="" aria-describedby="vin-hint"`,
		`<a href="/?vin=1FTEW1EG5FF100212"><span class="code">1FTEW1EG5FF100212</span> <span class="dz-exn">2015 Ford F-150</span></a>`,
		`<a href="/?vin=5YJ3E1EA3JF100747"><span class="code">5YJ3E1EA3JF100747</span> <span class="dz-exn">2018 Tesla Model 3</span></a>`,
		`The request this page makes</h2>`,
		curl + "1FTEW1EG5FF100212" + to,
		`This one carries ` + monthWords(month) + ` (<span class="code">` + month + `</span>).`,
		`<p class="dz-more"><a href="/inventory">The same for a whole inventory of parts</a></p>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the empty decoder lacks %s\n%s", want, body)
		}
	}
	if strings.Contains(body, "<script") || strings.Contains(body, "<table") {
		t.Errorf("the empty decoder loads a script or draws a table:\n%s", body)
	}

	for _, c := range []struct {
		name, vin string
		// want are in the page, and absent not; rows the table's, by
		// vocabulary.
		want, absent []string
		rows         map[string][2]string
	}{
		{
			name: "decoded", vin: "1FTEW1EG5FF100212",
			want: []string{
				`<h2 id="dz-name" class="dz-name">2015 Ford F-150</h2>`,
				`<div><dt>Year</dt><dd>2015</dd></div><div><dt>Make</dt><dd>Ford</dd></div><div><dt>Model</dt><dd>F-150</dd></div><div><dt>Engine</dt><dd>3.5 L, 6 cylinders, V-Shaped, Gasoline</dd></div>`,
				`As vPIC reports it: NHTSA’s public vehicle data, ` + monthWords(month) + `. A whole VIN, and its check digit holds.</p>`,
				`The request behind this page</h2>`,
				curl + "1FTEW1EG5FF100212" + to,
			},
			absent: []string{`class="dz-notes"`, "Error code"},
			rows: map[string][2]string{
				"vpic":                      {"make Ford model F-150", "Public data, NHTSA’s vPIC"},
				"demo-aces-vehicles":        {"base_vehicle_id DEMO-BV-1058", "Invented for the demo"},
				"demo-interchange-vehicles": {"make FORD model F150 PICKUP", "Invented for the demo"},
				"demo-vehicles":             {"make Ford model F150", "Invented for the demo"},
				"demo-yard-vehicles":        {"make Ford model F-150", "Invented for the demo"},
				"demo-ymm-vehicles":         {"make Ford model F-150", "Invented for the demo"},
			},
		},
		{
			name: "mistyped", vin: "1FTEW1EG6FF100212",
			want: []string{
				`<h2 id="dz-name" class="dz-name">2015 Ford F-150</h2>`,
				`<p>It decodes, and vPIC says this of it:</p>`,
				`<li>Its check digit, position 9, is 6 where the other sixteen characters call for 5: one of them is probably mistyped. <span class="dz-code">Error code 1</span></li>`,
				curl + "1FTEW1EG6FF100212" + to,
			},
			absent: []string{"its check digit holds", `class="refusal"`},
			rows: map[string][2]string{
				"vpic":               {"make Ford model F-150", "Public data, NHTSA’s vPIC"},
				"demo-aces-vehicles": {"base_vehicle_id DEMO-BV-1058", "Invented for the demo"},
			},
		},
		{
			name: "a character no VIN holds", vin: "1FTEW1EG5FF10021O",
			want: []string{
				`<li>It holds a character that cannot be where it is: position 17 is O. The letters I, O and Q never appear in a VIN. <span class="dz-code">Error code 400</span></li>`,
				`<span class="dz-code">Error code 1</span>`,
			},
			rows: map[string][2]string{"vpic": {"make Ford model F-150", "Public data, NHTSA’s vPIC"}},
		},
		{
			name: "partial", vin: "1FTEW1EG*FF",
			want: []string{
				`<h2 id="dz-name" class="dz-name">2015 Ford F-150</h2>`,
				`<p>A partial VIN, 10 of 17 characters: this is what they decode to.</p>`,
				`<li>The decode reads only the characters given, and a * stands for any character. <span class="dz-code">Error code 6</span></li>`,
				curl + "1FTEW1EG%2AFF" + to,
			},
			absent: []string{"its check digit holds"},
			rows: map[string][2]string{
				"demo-aces-vehicles":        {"base_vehicle_id DEMO-BV-1058", "Invented for the demo"},
				"demo-interchange-vehicles": {"make FORD model F150 PICKUP", "Invented for the demo"},
			},
		},
		{
			name: "partial, before the year", vin: "1FTEW1E",
			want: []string{
				`<h2 id="dz-name" class="dz-name">Ford F-150</h2>`,
				`<div><dt>Year</dt><dd>Not in the decode</dd></div>`,
				`<li>It stops before position 10, which carries the model year, so the year is not known. <span class="dz-code">Error code 11</span></li>`,
			},
			rows: map[string][2]string{
				"demo-aces-vehicles": {"base_vehicle_id DEMO-BV-1050 base_vehicle_id DEMO-BV-1051 base_vehicle_id DEMO-BV-1052 and 21 more The decode could not check which of these it is", "Invented for the demo"},
			},
		},
		{
			name: "a vehicle two vocabularies lack", vin: "5YJ3E1EA3JF100747",
			want: []string{`<h2 id="dz-name" class="dz-name">2018 Tesla Model 3</h2>`, `<div><dt>Engine</dt><dd>Electric</dd></div>`},
			rows: map[string][2]string{
				"vpic":                      {"make Tesla model Model 3", "Public data, NHTSA’s vPIC"},
				"demo-interchange-vehicles": {"Not in this vocabulary", "Invented for the demo"},
				"demo-vehicles":             {"Not in this vocabulary", "Invented for the demo"},
				"demo-ymm-vehicles":         {"make Tesla model Model 3", "Invented for the demo"},
			},
		},
		{
			name: "a VIN no vocabulary knows", vin: "XXXXXXXXXXXXXXXXX",
			want: []string{
				`<h2 id="dz-name" class="dz-name">No vehicle named</h2>`,
				`<p>vPIC names no vehicle for it, and says this of it:</p>`,
				`<li>vPIC lists no manufacturer for its first three characters, XXX. <span class="dz-code">Error code 7</span></li>`,
			},
			rows: map[string][2]string{
				"vpic":               {"vPIC names no make or model for this VIN", "Public data, NHTSA’s vPIC"},
				"demo-aces-vehicles": {"No vehicle to look up", "Invented for the demo"},
				"demo-ymm-vehicles":  {"No vehicle to look up", "Invented for the demo"},
			},
		},
	} {
		target := "/?" + url.Values{"vin": {c.vin}}.Encode()
		status, _, body := response(t, h, "GET", target, nil)
		if status != http.StatusOK {
			t.Errorf("%s: GET %s: %d; a VIN that decodes is no error\n%.600s", c.name, target, status, body)
			continue
		}
		for _, want := range append([]string{form, `name="vin" value="` + c.vin + `"`, `<a href="/inventory">The same for a whole inventory of parts</a>`}, c.want...) {
			if !strings.Contains(body, want) {
				t.Errorf("%s: the page lacks %s\n%s", c.name, want, body)
			}
		}
		for _, not := range append([]string{"<script", "Or try an invented one"}, c.absent...) {
			if strings.Contains(body, not) {
				t.Errorf("%s: the page has %s", c.name, not)
			}
		}
		rows := decoderRows(t, body)
		if len(rows) != 6 {
			t.Errorf("%s: %d rows; want vPIC's and the seed's five vehicle vocabularies\n%v", c.name, len(rows), rows)
		}
		for name, want := range c.rows {
			if rows[name] != want {
				t.Errorf("%s: %s reads %q; want %q", c.name, name, rows[name], want)
			}
		}
	}

	// A VIN too long to be one is refused, in the page, with its box.
	long := "1FTEW1EG5FF1002123"
	status, _, body = response(t, h, "GET", "/?vin="+long, nil)
	if status != http.StatusBadRequest || !strings.Contains(body, form) || !strings.Contains(body, `name="vin" value="`+long+`"`) ||
		!strings.Contains(body, `<p class="dz-notes" role="status">`) || strings.Contains(body, "<table") || !strings.Contains(body, "Or try an invented one") {
		t.Errorf("GET /?vin=%s: %d; want 400, said in the decoder with its box and no table\n%s", long, status, body)
	}
	// A VIN with spaces about it is the VIN.
	if body := get(t, h, "/?vin=+1FTEW1EG5FF100212+"); !strings.Contains(body, `<h2 id="dz-name" class="dz-name">2015 Ford F-150</h2>`) {
		t.Error("a VIN pasted with spaces about it is not decoded")
	}
}

// TestDecoderOldLinks (#527, ADR 0034): the landing was `/` before the
// decoder. A link to it there, naming any key the landing reads, moves
// to /inventory for good, its query as it was, on the server and in the
// browser's module, which answers the ones that name a visitor's file so
// that the name never reaches the server.
func TestDecoderOldLinks(t *testing.T) {
	d := embedded(t)
	server, _ := seedServer(t, d, false)
	_, _, browser := seedBrowser(t, d, newDisk())
	queries := []string{
		"demo=demo-yard&row=3",
		"file=my+yard.csv",
		"file=my+yard.csv&utm_source=x",
		"source=demo-shelf&part_code=demo-yard-codes&vehicle_vocabulary=demo-yard-vehicles",
		"demo=demo-yard&lanes=yard%2Cdemo-interchange&move=demo-interchange&pick.demo-interchange.vehicle=1",
		"f.vin=1FTEW1EG7FFA12345",
		"f.vin=1FTEW1EG7FFA12345&vin=1FTEW1EG7FFA12345",
	}
	// Every key and prefix the landing reads, each alone.
	for _, k := range landingKeys {
		queries = append(queries, url.Values{k: {"x y"}}.Encode())
	}
	for _, p := range landingPrefixes {
		queries = append(queries, url.Values{p + "vin": {"x"}}.Encode())
	}
	for name, h := range map[string]*Handler{"the server": server, "the browser's module": browser} {
		for _, q := range queries {
			status, hdr, _ := response(t, h, "GET", "/?"+q, nil)
			if want := "/inventory?" + q; status != http.StatusMovedPermanently || hdr.Get("Location") != want {
				t.Errorf("%s: GET /?%s: %d to %q; want 301 to %q", name, q, status, hdr.Get("Location"), want)
			}
		}
	}
	// What an old link moves to is the landing: /inventory reads the
	// keys, and drops what it does not read.
	if body := get(t, server, "/inventory?demo=demo-yard&row=3"); !strings.Contains(body, `<form class="chain" method="get" action="/inventory#part" data-lanes`) {
		t.Error("/inventory?demo=demo-yard&row=3 is not the landing")
	}
	// The browser's module draws no decoder: worker.js leaves / to the
	// server.
	if status, _, _ := response(t, browser, "GET", "/", nil); status != http.StatusNotFound {
		t.Errorf("the browser's module, GET /: %d; want 404, the decoder is the server's", status)
	}
}

// TestDecoderWordsFrom (#527): where a vocabulary's words come from, by
// its name and the Path it was loaded from, in the rule's order.
func TestDecoderWordsFrom(t *testing.T) {
	for _, c := range []struct{ name, path, want string }{
		{"vpic", "", "Public data, NHTSA’s vPIC"},
		{"vpic", "embedded:pkg/ui/demo/vpic.jsonl", "Public data, NHTSA’s vPIC"},
		{"epa-vehicles", "embedded:cmd/nitrovin/sw/epa-vehicles.jsonl", "Public data, EPA’s fuel economy data"},
		// The Path says it, never the name: EPA's file from a disk, or
		// another under its name, is the server's own.
		{"epa-vehicles", "/srv/vocab/epa-vehicles.jsonl", "This server’s own file"},
		{"epa-vehicles", "embedded:cmd/nitrovin/sw/other.jsonl", "This server’s own file"},
		{"other", "embedded:cmd/nitrovin/sw/epa-vehicles.jsonl", "Public data, EPA’s fuel economy data"},
		{"demo-yard-vehicles", "embedded:pkg/ui/demo/seed/demo-yard-vehicles.jsonl", "Invented for the demo"},
		{"demo-vehicles", "embedded:pkg/ui/demo/demo-vehicles.jsonl", "Invented for the demo"},
		{"demo-vehicles", "/srv/vocab/demo-vehicles.jsonl", "This server’s own file"},
		{"yard-vehicles", "/srv/vocab/yard-vehicles.jsonl", "This server’s own file"},
		{"yard-vehicles", "", "This server’s own file"},
	} {
		if got := wordsFrom(c.name, c.path); got != c.want {
			t.Errorf("wordsFrom(%q, %q) = %q; want %q", c.name, c.path, got, c.want)
		}
	}
}

// TestDecoderFiles (#527, ADR 0032): the decoder's table is every
// vehicle vocabulary the server loaded but those it keeps to itself. A
// server-only vocabulary is in neither the table nor the request the
// page shows; EPA's, loaded from the binary, says it is public data; a
// file from a disk says it is the server's own.
func TestDecoderFiles(t *testing.T) {
	file := func(path, header string) *vocab.File {
		t.Helper()
		f, err := vocab.Read(path, strings.NewReader(header+"\n"+`{"entry":{"make":"Ford","model":"F150 Pickup"},"mappings":[{"model":1801}]}`+"\n"))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	h := builtInSeed(t,
		file("embedded:cmd/nitrovin/sw/epa-vehicles.jsonl", `{"format":1,"kind":"vocabulary","name":"epa-vehicles","version":"test","subject":"vehicle","fields":["make","model"]}`),
		file("/srv/vocab/own-vehicles.jsonl", `{"format":1,"kind":"vocabulary","name":"own-vehicles","version":"test","subject":"vehicle","fields":["make","model"]}`),
		file("/srv/vocab/kept-vehicles.jsonl", `{"format":1,"kind":"vocabulary","name":"kept-vehicles","version":"test","subject":"vehicle","fields":["make","model"],"server_only":true}`),
	)
	for _, target := range []string{"/", "/?vin=1FTEW1EG5FF100212"} {
		body := get(t, h, target)
		if strings.Contains(body, "kept-vehicles") {
			t.Errorf("GET %s names a server-only vocabulary:\n%s", target, body)
		}
		if !strings.Contains(body, `&amp;to=epa-vehicles&amp;to=own-vehicles&#39;</code></pre>`) {
			t.Errorf("GET %s: its request lacks the vocabularies loaded beside the seed:\n%s", target, body)
		}
	}
	rows := decoderRows(t, get(t, h, "/?vin=1FTEW1EG5FF100212"))
	if len(rows) != 8 {
		t.Errorf("%d rows; want vPIC's, the seed's five, EPA's and the server's own\n%v", len(rows), rows)
	}
	for name, want := range map[string][2]string{
		"epa-vehicles":       {"make Ford model F150 Pickup", "Public data, EPA’s fuel economy data"},
		"own-vehicles":       {"make Ford model F150 Pickup", "This server’s own file"},
		"demo-yard-vehicles": {"make Ford model F-150", "Invented for the demo"},
	} {
		if rows[name] != want {
			t.Errorf("%s reads %q; want %q", name, rows[name], want)
		}
	}
}
