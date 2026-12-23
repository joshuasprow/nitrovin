package ui

import (
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
)

// demoStory is testdata/story/demo-yard.json: a story over the Demo
// Yard in one invented partner, five parts to choose from and three
// example VINs, one for each verdict.
func demoStory(t *testing.T) Story {
	t.Helper()
	b, err := os.ReadFile("testdata/story/demo-yard.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseStory(b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestParseStory (ADR 0033): a deployer's story file is a JSON object
// with a member; a misspelt member of it, a contact that is no address,
// an inventory that names anything but an inventory, parts that are
// none, too many or named twice, and vins that are too many or no VINs
// are refused, so that a page a deployer wrote is never served short
// without a word.
func TestParseStory(t *testing.T) {
	if s := demoStory(t); len(s.Parts) != 5 || len(s.VINs) != 3 {
		t.Errorf("the Demo Yard's story: %d parts and %d VINs; want 5 and 3", len(s.Parts), len(s.VINs))
	}
	for _, c := range []struct {
		name, in, want string
	}{
		{"only a member", `{"member":"Example Recycling"}`, ""},
		{"everything", `{"member":"Example Recycling","people":"the parts desk","contact":"partners@example.org","host":"Example Hosting","inventory":"source=shelf&part_code=parts","partner":"demo-aces-shaped","lists_through_network":true,"no_licence":true,"first":"Build it with you.","otherwise":"License the ids."}`, ""},
		{"no member", `{"people":"the parts desk"}`, `"member" is required`},
		{"a blank member", `{"member":"  "}`, `"member" is required`},
		{"a misspelt member", `{"member":"Example Recycling","contcat":"partners@example.org"}`, `unknown field "contcat"`},
		{"a contact that is no address", `{"member":"Example Recycling","contact":"the parts desk"}`, "want an email address"},
		{"a contact with a query", `{"member":"Example Recycling","contact":"a@example.org?subject=x"}`, "want an email address"},
		{"an inventory and a part of it", `{"member":"Example Recycling","inventory":"source=shelf&part_code=parts&f.stock_number=A1"}`, ""},
		{"an inventory that names a lane", `{"member":"Example Recycling","inventory":"demo=demo-yard&lanes=yard"}`, "lanes names neither an inventory nor a part's field"},
		{"an inventory that is no query", `{"member":"Example Recycling","inventory":"%zz"}`, `"inventory"`},
		{"parts and vins", `{"member":"Example Recycling","parts":["DEMO-ALT","DEMO-STR"],"vins":["1GNAC2AA8FR100003","1GNAC2AA","1gnac2aa*fr"]}`, ""},
		{"eight parts", `{"member":"Example Recycling","parts":["A","B","C","D","E","F","G","H"]}`, ""},
		{"nine parts", `{"member":"Example Recycling","parts":["A","B","C","D","E","F","G","H","I"]}`, `"parts" names 9 part codes: 8 at most`},
		{"no parts", `{"member":"Example Recycling","parts":[]}`, `"parts" is empty`},
		{"a blank part", `{"member":"Example Recycling","parts":["DEMO-ALT",""]}`, `"parts" "": want a part code`},
		{"a part twice", `{"member":"Example Recycling","parts":["DEMO-ALT","DEMO-STR","DEMO-ALT"]}`, `"parts" names "DEMO-ALT" twice`},
		{"parts that are no list", `{"member":"Example Recycling","parts":"DEMO-ALT"}`, "cannot unmarshal"},
		{"no vins", `{"member":"Example Recycling","vins":[]}`, ""},
		{"four vins", `{"member":"Example Recycling","vins":["1GNAC2AA","1GNAC2AB","1GNAC2AC","1GNAC2AD"]}`, `"vins" names 4 VINs: 3 at most`},
		{"a vin too long", `{"member":"Example Recycling","vins":["1GNAC2AA8FR1000031"]}`, "want a VIN"},
		{"a vin that is a sentence", `{"member":"Example Recycling","vins":["a Tahoe"]}`, "want a VIN"},
		{"an empty vin", `{"member":"Example Recycling","vins":[""]}`, "want a VIN"},
		{"two values", `{"member":"Example Recycling"} {"member":"Another"}`, "more than one JSON value"},
		{"not an object", `["Example Recycling"]`, "cannot unmarshal"},
	} {
		s, err := ParseStory([]byte(c.in))
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want == "" && s.Member != "Example Recycling":
			t.Errorf("%s: member %q", c.name, s.Member)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: got %v, want an error with %q", c.name, err, c.want)
		}
	}
}

// TestStory (ADR 0033): /ui/story is a page only of a handler given a
// story. It tells the story over the landing's own figures: one part of
// the story's inventory in the partner it names, that partner's count as
// its card gives it, and what the member asks, in the member's words. A
// story that asks nothing and claims no licence gap says neither.
func TestStory(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, false)
	if status, _, _ := response(t, h, "GET", storyPath, nil); status != http.StatusNotFound {
		t.Fatalf("GET %s with no story: %d, want 404", storyPath, status)
	}

	landing := get(t, h, "/inventory?demo=demo-yard")
	m := regexp.MustCompile(`(?s)<h3 id="p\d+-h" class="code">demo-interchange</h3>.*?<span class="n">([\d,]+)</span>`).FindStringSubmatch(landing)
	if m == nil {
		t.Fatal("the landing has no card for demo-interchange")
	}
	card := m[1]

	s, err := ParseStory([]byte(`{"member":"Example Recycling","people":"the parts desk","contact":"partners@example.org","host":"Example Hosting","inventory":"demo=demo-yard","partner":"demo-interchange","lists_through_network":true,"no_licence":true,"first":"Build the ordering side with you.","otherwise":"We keep our own, and license the ids."}`))
	if err != nil {
		t.Fatal(err)
	}
	h.WithStory(s)
	status, hdr, body := response(t, h, "GET", storyPath, nil)
	if status != http.StatusOK {
		t.Fatalf("GET %s: %d\n%.600s", storyPath, status, body)
	}
	if got := hdr.Get("X-Robots-Tag"); !strings.Contains(got, "noindex") {
		t.Errorf("X-Robots-Tag %q: a deployer's story is not for search engines", got)
	}
	for _, want := range []string{
		`<main id="main" class="story">`,
		"nitrovin is software that Example Recycling, a member of your network, runs on its own side.",
		"Example Recycling already lists its parts through you.",
		"On the left is one part from the Demo Yard, an invented inventory that stands in for the member&#8217;s. Type a VIN for it. On the right is the same part in a partner&#8217;s terms. Nobody retyped it.",
		`<span class="code">demo-interchange</span>`,
		" Its ids are invented.",
		card + " of 2,000 parts would pass this partner&#8217;s rules today",
		"The ids are invented, because the member holds no licence",
		`<h2 id="st-ask-h">What Example Recycling asks</h2>`,
		"<strong>First:</strong> Build the ordering side with you.",
		"<strong>Otherwise:</strong> We keep our own, and license the ids.",
		"nitrovin is free and open source, under the MIT licence. Example Recycling runs this page on its own server, which its contractor, Example Hosting, hosts.",
		`<a class="st-cta" href="mailto:partners@example.org">Write to the parts desk: partners@example.org</a>`,
		`<a href="/inventory?demo=demo-yard">Open the whole inventory</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the story lacks %s", want)
		}
	}
	// The other partners' lanes and cards are the landing's, not the
	// story's.
	for _, gone := range []string{"demo-aces-shaped", "demo-ymm-marketplace", "Fix first"} {
		if strings.Contains(body, gone) {
			t.Errorf("the story names %s", gone)
		}
	}
	// A story that names no parts offers none to choose: its part is the
	// inventory's, written out, and only the VIN is a field. One that
	// names no VINs links none.
	for _, want := range []string{`<dt>Part code</dt><dd class="code">DEMO-TRN</dd><dd class="st-note">Reads as Transmission</dd>`, `<input id="st-vin" name="vin" value="1GNAC2AA8FR100003"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the story with no parts lacks %s", want)
		}
	}
	for _, gone := range []string{"<select", `name="part"`, "st-vins", "Pick a part"} {
		if strings.Contains(body, gone) {
			t.Errorf("the story with no parts or VINs has %s", gone)
		}
	}
	if status, _, _ := response(t, h, "GET", storyPath+"?part=DEMO-TRN", nil); status != http.StatusBadRequest {
		t.Errorf("a part asked of a story that offers none: %d, want 400", status)
	}
	if body := get(t, h, storyPath+"?vin=5YJ3E1EA3JF100747"); !strings.Contains(body, `<dd class="code">DEMO-TRN</dd>`) || !strings.Contains(body, "<dd>2018 Tesla Model 3</dd>") {
		t.Errorf("a VIN asked of a story with no parts:\n%.1500s", pairOf(body))
	}

	h.WithStory(Story{Member: "Example Recycling"})
	body = get(t, h, storyPath)
	for _, gone := range []string{"asks", "holds no licence", "already lists", "contractor", "mailto:", "st-talk"} {
		if strings.Contains(body, gone) {
			t.Errorf("a story of a member alone says %q", gone)
		}
	}
	if want := `<h2 id="st-ask-h">Talk to Example Recycling</h2>`; !strings.Contains(body, want) {
		t.Errorf("a story of a member alone lacks %s", want)
	}
}

// pairOf is the story page's pair of cards in body.
func pairOf(body string) string {
	_, rest, _ := strings.Cut(body, `<div class="st-pair" id="st-pair">`)
	pair, _, _ := strings.Cut(rest, `<p class="vh" id="st-live"`)
	return pair
}

// TestStoryLive (ADR 0033's amendment): the story's one part is a form
// of a part and a VIN. /ui/story?part=&vin= draws that part and that
// vehicle in the partner's ids and nothing else of the inventory's row,
// with one of three verdicts on the translation alone; a VIN is read as
// the decoder reads one; a part the story does not offer is refused. The
// form is a GET of the page, so it works with no script, and
// /ui/story/pair, which story.js asks for, is the page's pair for the
// same query.
func TestStoryLive(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, false)
	h.WithStory(demoStory(t))

	// It opens on the inventory's first row: that part chosen, its VIN
	// in the box, and none of the row's other fields.
	body := get(t, h, storyPath)
	pair := pairOf(body)
	for _, want := range []string{
		`<form method="get" action="/ui/story#st-part-h" data-story="/ui/story/pair">`,
		`<label for="st-part">Part</label><select id="st-part" name="part" autocomplete="off"><option value="DEMO-ENG">Engine Assembly</option><option value="DEMO-TRN" selected>Transmission</option><option value="DEMO-ALT">Alternator</option><option value="DEMO-STR">Starter Motor</option><option value="DEMO-ECM">Engine Control Module</option></select>`,
		`</select></p>` + "\n" + `<dl class="st-code" id="st-code"><div><dt>Part code</dt><dd class="code">DEMO-TRN</dd></div></dl>`,
		`<input id="st-vin" name="vin" value="1GNAC2AA8FR100003"`,
		`<button type="submit">Translate</button>`,
		`<a class="code" href="/ui/story?part=DEMO-TRN&amp;vin=1C6RR7LT1RS101519#st-part-h" data-vin="1C6RR7LT1RS101519">`,
		`<dt>Decodes to</dt><dd>2015 Chevrolet Tahoe</dd>`,
		`<dd class="code">DEMO-PT-0128</dd><dd>Transmission</dd>`,
		`<dd class="code">DEMO-BV-1049</dd><dd>2015 Chevrolet Tahoe</dd>`,
		`<p class="state ok"><span class="dot" aria-hidden="true"></span>Translates</p>`,
	} {
		if !strings.Contains(pair, want) {
			t.Errorf("the story's pair lacks %s", want)
		}
	}
	for _, gone := range []string{"DEMO-12186", "DEMO-OE-063919", "Interchange number", "OE number", "<dt>Make</dt>", "<dt>Model</dt>", "Grade", "Price", "630", "Ready", "After a fix", "Pick one", "popover", "How we made", "st-why", "st-notes"} {
		if strings.Contains(pair, gone) {
			t.Errorf("the story's pair has %q", gone)
		}
	}
	if !strings.Contains(body, "/story.js\" defer></script>") || strings.Contains(body, "/landing.js") {
		t.Error("the story loads story.js alone")
	}
	// The beat says what the card offers, never that its part is a row.
	if want := "<p class=\"st-say\">Pick a part and type a VIN on the left. On the right is the same part in a partner&#8217;s terms. Nobody retyped it. The parts are from the Demo Yard, an invented inventory that stands in for the member&#8217;s.</p>"; !strings.Contains(body, want) || strings.Contains(body, "On the left is one part") {
		t.Errorf("the story with parts lacks %s", want)
	}

	for _, c := range []struct {
		name, query string
		status      int
		want, gone  []string
	}{
		{"another part and vehicle", "part=DEMO-ALT&vin=5YJ3E1EA3JF100747", 200,
			[]string{`<option value="DEMO-ALT" selected>Alternator</option>`, `<dt>Part code</dt><dd class="code">DEMO-ALT</dd>`, `value="5YJ3E1EA3JF100747"`, "<dd>2018 Tesla Model 3</dd>", `<dd class="code">DEMO-PT-0103</dd><dd>Alternator</dd>`, "Tesla Model 3</dd>", `<p class="state ok">`, `href="/ui/story?part=DEMO-ALT&amp;vin=1GNAC2AA#st-part-h"`},
			[]string{"DEMO-TRN\" selected", "DEMO-PT-0128", "Tahoe", "1GNAC2AA8FR100003\" aria", "st-why"}},
		{"a vehicle the partner does not list", "part=DEMO-ALT&vin=1C6RR7LT1RS101519", 200,
			[]string{"<dd>2024 Ram 1500</dd>", `<dd class="code">DEMO-PT-0103</dd>`, `<dt>Base vehicle id</dt><dd class="st-note">Not listed</dd>`, `<p class="state wait"><span class="dot" aria-hidden="true"></span>Not in the partner’s list</p>`, `<p class="st-why">The partner’s list has no base vehicle id for the 2024 Ram 1500.</p>`},
			[]string{"DEMO-BV-", "Translates"}},
		{"a partial VIN the partner lists several for", "part=DEMO-ECM&vin=1GNAC2AA", 200,
			[]string{"<dd>Chevrolet Tahoe</dd>", `</dl><p class="st-note">A partial VIN: 8 of 17 characters, so the year is not known.</p></div>`, `<dd class="st-note">One of 5 base vehicle ids</dd>`, `<p class="state maybe"><span class="dot" aria-hidden="true"></span>Can’t tell yet</p>`, `<p class="st-why">The partner’s list has 5 base vehicle ids this vehicle could be, and the VIN does not settle which.</p>`},
			[]string{"DEMO-BV-", "Pick one", "<details", "<fieldset", "Translates"}},
		{"a mistyped VIN decodes", "part=DEMO-ALT&vin=1GNAC2AA8FR100004", 200,
			[]string{"<dd>2015 Chevrolet Tahoe</dd>", `</dl><p class="st-note">Its check digit, position 9, is 8 where the other sixteen characters call for X: one of them is probably mistyped.</p></div>`, `<p class="state ok">`}, nil},
		{"a character no VIN holds, which outranks the check digit", "part=DEMO-ALT&vin=1GNAC2AA8FR10000O", 200,
			[]string{`</dl><p class="st-note">It holds a character that cannot be where it is: position 17 is O.</p></div>`}, []string{"check digit", "never appear"}},
		{"a VIN of no maker", "part=DEMO-ALT&vin=ZZ", 200,
			[]string{"<dd>No vehicle named</dd>", `</dl><p class="st-note">A partial VIN: 2 of 17 characters, and vPIC lists no manufacturer for ZZ.</p></div>`, `<p class="state maybe">`, "The VIN names no vehicle yet"}, []string{"Not in the partner’s list"}},
		{"a partial VIN with its year", "part=DEMO-ALT&vin=1GNAC2AA*FR", 200,
			[]string{"<dd>2015 Chevrolet Tahoe</dd>", `</dl><p class="st-note">A partial VIN: 10 of 17 characters.</p></div>`, `<p class="state ok">`}, nil},
		{"no VIN", "part=DEMO-ALT&vin=", 200,
			[]string{`value=""`, "No VIN yet.", `<dd class="code">DEMO-PT-0103</dd>`, `<p class="state maybe">`, "There is no VIN to read the vehicle from."}, []string{"Tahoe"}},
		{"a VIN too long, refused as the decoder refuses it", "part=DEMO-ALT&vin=1GNAC2AA8FR1000031234", 400,
			[]string{`value="1GNAC2AA8FR1000031234"`, "vin is 21 characters after trimming spaces; the limit is 17", `<p class="state maybe">`, `<dd class="code">DEMO-PT-0103</dd>`}, []string{"Decodes to"}},
		{"only a part: the inventory's VIN", "part=DEMO-STR", 200,
			[]string{`<option value="DEMO-STR" selected>Starter Motor</option>`, `value="1GNAC2AA8FR100003"`, `<dd class="code">DEMO-PT-0124</dd><dd>Starter Motor</dd>`}, nil},
	} {
		status, _, body := response(t, h, "GET", storyPath+"?"+c.query, nil)
		if status != c.status {
			t.Errorf("%s: %d, want %d", c.name, status, c.status)
		}
		pair := pairOf(body)
		for _, want := range c.want {
			if !strings.Contains(pair, want) {
				t.Errorf("%s: the pair lacks %s\n%s", c.name, want, pair)
			}
		}
		for _, gone := range c.gone {
			if strings.Contains(pair, gone) {
				t.Errorf("%s: the pair has %q", c.name, gone)
			}
		}
		// The count is the partner's over the whole inventory, whatever
		// the part: the page says it still.
		if !strings.Contains(body, "would pass this partner&#8217;s rules today") {
			t.Errorf("%s: the page lost the count", c.name)
		}
		// What story.js swaps in is the page's own pair.
		if live := get(t, h, storyPairPath+"?"+c.query); pairOf(live) != pair || strings.Contains(live, "<html") {
			t.Errorf("%s: %s answers another pair than the page:\n%s", c.name, storyPairPath, live)
		}
	}

	for _, c := range []struct{ name, target string }{
		{"a part the story does not offer", storyPath + "?part=DEMO-FND"},
		{"a part the story does not offer, live", storyPairPath + "?part=DEMO-FND&vin=1GNAC2AA8FR100003"},
		{"an empty part", storyPath + "?part="},
	} {
		status, _, body := response(t, h, "GET", c.target, nil)
		if status != http.StatusBadRequest || !strings.Contains(body, "part is one of the parts this page offers") || strings.Contains(body, "st-pair") {
			t.Errorf("%s: %d\n%.400s", c.name, status, body)
		}
	}
}

// TestStoryStockSource (ADR 0033): over a stock source the story scores
// nothing. Before the landing has scored the source it says so; after, it
// gives the kept score's count. A source has no first row, so the story
// shows a part only when its inventory names one by its fields.
func TestStoryStockSource(t *testing.T) {
	d := embedded(t)
	h, _ := seedServer(t, d, true)
	const source = "source=demo-yard-stock"
	h.WithStory(Story{Member: "Example Recycling", Inventory: source, Partner: "demo-interchange"})
	body := get(t, h, storyPath)
	if !strings.Contains(body, "This inventory has not been scored yet") || strings.Contains(body, "would pass this partner") {
		t.Errorf("the story over a source not scored:\n%.1500s", body)
	}
	if strings.Contains(body, `id="st-part-h"`) {
		t.Error("the story shows a part of a source that named none")
	}
	if status, _, _ := response(t, h, "GET", storyPairPath+"?vin=1GNAC2AA8FR100003", nil); status != http.StatusNotFound {
		t.Errorf("the pair of a story with no part: %d, want 404", status)
	}
	if h.kept.get(source) != nil {
		t.Fatal("the story scored the source")
	}

	landing := get(t, h, "/inventory?"+source+"&score=1")
	m := regexp.MustCompile(`(?s)<h3 id="p\d+-h" class="code">demo-interchange</h3>.*?<span class="n">([\d,]+)</span> <span class="of">/ ([\d,]+)</span>`).FindStringSubmatch(landing)
	if m == nil {
		t.Fatal("the scored source has no card for demo-interchange")
	}
	body = get(t, h, storyPath)
	if want := m[1] + " of " + m[2] + " "; !strings.Contains(body, want) || !strings.Contains(body, "would pass this partner&#8217;s rules today") {
		t.Errorf("the story over the scored source lacks %q", want)
	}

	h.WithStory(Story{Member: "Example Recycling", Inventory: source + "&f.part_code=DEMO-ALT&f.vin=1GNAC2AA8FR100003", Partner: "demo-interchange"})
	body = get(t, h, storyPath)
	for _, want := range []string{`id="st-part-h"`, `<dd class="code">DEMO-ALT</dd>`, `<input id="st-vin" name="vin" value="1GNAC2AA8FR100003"`, `<span class="code">demo-interchange</span>`, `href="/inventory?f.part_code=DEMO-ALT&amp;f.vin=1GNAC2AA8FR100003&amp;source=demo-yard-stock"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the story over a source, a part named, lacks %s", want)
		}
	}
	// An inventory that names neither a part code nor a VIN: a story
	// with no parts has nothing honest to show, and shows no pair; one
	// that lists parts opens on the first of them, with no VIN.
	bare := Story{Member: "Example Recycling", Inventory: source + "&part_code=demo-yard-codes&f.interchange=DEMO-12186", Partner: "demo-interchange"}
	h.WithStory(bare)
	if body := get(t, h, storyPath); strings.Contains(body, `id="st-part-h"`) || strings.Contains(body, "DEMO-12186</d") {
		t.Errorf("a story with no parts, over an inventory that names no part code, shows a pair:\n%s", pairOf(body))
	}
	if status, _, _ := response(t, h, "GET", storyPairPath+"?vin=1GNAC2AA8FR100003", nil); status != http.StatusNotFound {
		t.Errorf("its pair, a VIN asked: %d, want 404", status)
	}
	bare.Parts = []string{"DEMO-STR", "DEMO-ALT"}
	h.WithStory(bare)
	pair := pairOf(get(t, h, storyPath))
	for _, want := range []string{`<option value="DEMO-STR" selected>Starter Motor</option>`, `<dt>Part code</dt><dd class="code">DEMO-STR</dd>`, `name="vin" value=""`, "No VIN yet.", `<p class="state maybe"><span class="dot" aria-hidden="true"></span>Can’t tell yet</p>`, "There is no VIN to read the vehicle from."} {
		if !strings.Contains(pair, want) {
			t.Errorf("a story with parts, over an inventory that names no part code, lacks %s\n%s", want, pair)
		}
	}
	if from, _, _ := strings.Cut(pair, `id="st-arrow"`); strings.Contains(from, "DEMO-12186") || strings.Contains(from, "Interchange") {
		t.Errorf("the member's card shows the interchange number:\n%s", from)
	}
	h.WithStory(Story{Member: "Example Recycling", Inventory: source + "&f.part_code=DEMO-ALT&f.vin=1GNAC2AA8FR100003", Partner: "demo-interchange"})

	// A live change over a stock source reads the kept score at most:
	// it never scores the source.
	kept := h.kept.get(source)
	if live := get(t, h, storyPairPath+"?vin=5YJ3E1EA3JF100747"); !strings.Contains(live, `<dd class="code">DEMO-ALT</dd>`) || !strings.Contains(live, "<dd>2018 Tesla Model 3</dd>") || !strings.Contains(live, `<p class="state `) {
		t.Errorf("the pair over a source, another VIN:\n%s", live)
	}
	if kept == nil || h.kept.get(source) != kept {
		t.Fatal("a live change scored the source again")
	}
}
