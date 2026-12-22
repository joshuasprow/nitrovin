package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// storyPath is the story page's (ADR 0033), served only by a handler
// given a Story.
const storyPath = "/ui/story"

// Story is a deployer's story page (ADR 0033): what one member of a
// network of recyclers says to that network about the instance it runs,
// drawn at /ui/story over the member's own inventory. nitrovin's words on
// the page name roles; every name, and everything asked, is the
// deployer's, from here.
type Story struct {
	// Member is who runs the instance, as the network knows it.
	Member string `json:"member"`
	// People are whom to write to there, Contact their address, and Host
	// who hosts the instance for the member; each "" for none.
	People  string `json:"people,omitempty"`
	Contact string `json:"contact,omitempty"`
	Host    string `json:"host,omitempty"`
	// Inventory is the landing's query for the inventory the page shows
	// and, for a stock source, which has no first row, the part: its
	// fields as the yard's lane sends them
	// ("source=shelf&part_code=parts&f.part_code=ALT&f.vin=…"); "" for
	// the landing's own first.
	Inventory string `json:"inventory,omitempty"`
	// Partner is the profile the page reads the inventory in, "" for the
	// first the landing scores.
	Partner string `json:"partner,omitempty"`
	// ListsThrough says the member already lists its parts through the
	// network, and NoLicence that it holds no licence for a partner's
	// ids, so the ones shown are invented.
	ListsThrough bool `json:"lists_through_network,omitempty"`
	NoLicence    bool `json:"no_licence,omitempty"`
	// First is what the member asks, and Otherwise what it does if the
	// answer is no, each a sentence; "" for none.
	First     string `json:"first,omitempty"`
	Otherwise string `json:"otherwise,omitempty"`
}

// storyInventoryKeys are the landing's keys that name an inventory and
// how it is read: all a Story's Inventory may carry, beside a part's
// fields (fieldPrefix).
var storyInventoryKeys = map[string]bool{"demo": true, "source": true, "part_code": true, "interchange": true, "vehicle_vocabulary": true}

// ParseStory is the Story a deployer's file b holds, a JSON object of
// Story's members: a member is required, a contact is an email address,
// and an inventory names nothing but an inventory and a part of it. An
// unknown member is refused, so that a misspelt one is not silently left
// off the page.
func ParseStory(b []byte) (Story, error) {
	var s Story
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return Story{}, err
	}
	if dec.More() {
		return Story{}, fmt.Errorf("more than one JSON value")
	}
	if strings.TrimSpace(s.Member) == "" {
		return Story{}, fmt.Errorf(`"member" is required: who runs this instance`)
	}
	if c := s.Contact; c != "" && (strings.Count(c, "@") != 1 || strings.ContainsAny(c, " \t\r\n?&<>\"'") || strings.HasPrefix(c, "@") || strings.HasSuffix(c, "@")) {
		return Story{}, fmt.Errorf(`"contact" %q: want an email address`, c)
	}
	q, err := url.ParseQuery(s.Inventory)
	if err != nil {
		return Story{}, fmt.Errorf(`"inventory" %q: %v`, s.Inventory, err)
	}
	for k := range q {
		if !storyInventoryKeys[k] && !strings.HasPrefix(k, fieldPrefix) {
			return Story{}, fmt.Errorf(`"inventory" %q: %s names neither an inventory nor a part's field (want demo, source, part_code, interchange, vehicle_vocabulary or %s<field>)`, s.Inventory, k, fieldPrefix)
		}
	}
	return s, nil
}

// WithStory gives the server's handler a deployer's story, which it then
// serves at /ui/story. s is ParseStory's.
func (h *Handler) WithStory(s Story) *Handler {
	h.tale = &s
	h.routes[storyPath] = h.story
	return h
}

// storyView is the story page: the deployer's Story, one part of its
// inventory as the member writes it (Yard) and as one partner reads it
// (Lane), and that partner's count over the whole inventory (Card).
// Each is nil when the landing has none to give: no inventory, a stock
// source with no part named, a partner with no lane.
type storyView struct {
	Story
	// Label is the inventory's name in words and Invented whether its
	// values are; Tool is the landing on it.
	Label    string
	Invented bool
	Tool     string
	Yard     *laneView
	Lane     *laneView
	Card     *partnerCard
	footView
}

// MadeUp is whether the partner's ids on the page are invented: the
// profile's own word, or the member's, who holds no licence for real
// ones.
func (v *storyView) MadeUp() bool {
	return v.NoLicence || (v.Lane != nil && v.Lane.Invented) || (v.Card != nil && v.Card.Invented)
}

// Asks is whether the member asks anything.
func (v *storyView) Asks() bool { return v.First != "" || v.Otherwise != "" }

// Whom is whom to write to: the people named, else the member.
func (v *storyView) Whom() string {
	if v.People != "" {
		return v.People
	}
	return v.Member
}

// story is GET /ui/story: the landing's own view of the story's inventory,
// cut down to one part in one partner's words and that partner's count.
// It scores nothing the landing would not, and reads a stock source's
// kept score as the landing does.
func (h *Handler) story(r *http.Request) (view, error) {
	info := h.info()
	q, err := url.ParseQuery(h.tale.Inventory)
	if err != nil {
		// ParseStory read it: unreachable
		panic(err)
	}
	s := &storyView{Story: *h.tale, Tool: landingPath, footView: footOf(&info)}
	if len(q) > 0 {
		s.Tool = landingPath + "?" + q.Encode()
	}
	out := view{title: s.Member + "'s inventory, checked before it reaches your feeds", template: "story", data: s, robots: true}
	v, err := h.landingWith(r, q, nil)
	if err != nil {
		return view{}, err
	}
	lv, ok := v.data.(*landingView)
	if !ok {
		// The landing has no inventory to draw: the story is told
		// without its exhibits.
		return out, nil
	}
	if lv.Input != nil {
		s.Label, s.Invented = lv.Input.Label, lv.Input.Invented
	}
	for i := range lv.Cards {
		if c := &lv.Cards[i]; s.Card == nil && (s.Partner == "" || c.Name == s.Partner) {
			s.Card = c
		}
	}
	if lv.Lanes != nil {
		for i := range lv.Lanes.Lanes {
			l := &lv.Lanes.Lanes[i]
			switch {
			case l.Source:
				// A lane with nothing typed is no exhibit.
				if slices.ContainsFunc(l.Inputs, func(in laneInput) bool { return in.Value != "" }) {
					s.Yard = l
				}
			case s.Lane == nil && ((s.Card != nil && l.Name == s.Card.Name) || (s.Card == nil && (s.Partner == "" || l.Name == s.Partner))):
				s.Lane = l
			}
		}
	}
	if s.Yard == nil {
		s.Lane = nil
	}
	return out, nil
}
