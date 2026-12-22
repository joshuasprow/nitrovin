package ui

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// TestParseStory (ADR 0033): a deployer's story file is a JSON object
// with a member; a misspelt member of it, a contact that is no address
// and an inventory that names anything but an inventory are refused, so
// that a page a deployer wrote is never served short without a word.
func TestParseStory(t *testing.T) {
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
		"On the left is one part from the Demo Yard, an invented inventory that stands in for the member&#8217;s.",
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
	for _, want := range []string{`id="st-part-h"`, `<dd class="code">DEMO-ALT</dd>`, `<dd class="code">1GNAC2AA8FR100003</dd>`, `<span class="code">demo-interchange</span>`, `href="/inventory?f.part_code=DEMO-ALT&amp;f.vin=1GNAC2AA8FR100003&amp;source=demo-yard-stock"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the story over a source, a part named, lacks %s", want)
		}
	}
}
