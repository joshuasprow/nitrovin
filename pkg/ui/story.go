package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/joshuasprow/nitrovin/pkg/contract"
)

// The most part codes and example VINs a Story may name.
const (
	maxStoryParts = 8
	maxStoryVINs  = 3
)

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
	// Parts are the member's part codes the page's one part is chosen
	// from, maxStoryParts at most, each offered by the name the member's
	// part vocabulary reads it as; none, and the part is the inventory's
	// and only its VIN can be changed.
	Parts []string `json:"parts,omitempty"`
	// VINs are example VINs the page links under its VIN box,
	// maxStoryVINs at most; a partial one is a VIN too.
	VINs []string `json:"vins,omitempty"`
}

// storyInventoryKeys are the landing's keys that name an inventory and
// how it is read: all a Story's Inventory may carry, beside a part's
// fields (fieldPrefix).
var storyInventoryKeys = map[string]bool{"demo": true, "source": true, "part_code": true, "interchange": true, "vehicle_vocabulary": true}

// ParseStory is the Story a deployer's file b holds, a JSON object of
// Story's members: a member is required, a contact is an email address,
// an inventory names nothing but an inventory and a part of it, parts
// are one to maxStoryParts part codes, each once, and vins at most
// maxStoryVINs strings shaped as a VIN. An unknown member is refused, so
// that a misspelt one is not silently left off the page.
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
	switch {
	case s.Parts != nil && len(s.Parts) == 0:
		return Story{}, fmt.Errorf(`"parts" is empty: name a part code, or leave it out`)
	case len(s.Parts) > maxStoryParts:
		return Story{}, fmt.Errorf(`"parts" names %d part codes: %d at most`, len(s.Parts), maxStoryParts)
	}
	for i, p := range s.Parts {
		switch {
		case strings.TrimSpace(p) != p || p == "" || len(p) > maxLaneValue:
			return Story{}, fmt.Errorf(`"parts" %q: want a part code`, p)
		case slices.Contains(s.Parts[:i], p):
			return Story{}, fmt.Errorf(`"parts" names %q twice`, p)
		}
	}
	if len(s.VINs) > maxStoryVINs {
		return Story{}, fmt.Errorf(`"vins" names %d VINs: %d at most`, len(s.VINs), maxStoryVINs)
	}
	for _, v := range s.VINs {
		if !vinShaped(v) {
			return Story{}, fmt.Errorf(`"vins" %q: want a VIN, whole or partial: 1 to %d letters, digits and *`, v, contract.MaxVINChars)
		}
	}
	return s, nil
}

// vinShaped reports whether s could be typed into a VIN box: 1 to
// contract.MaxVINChars letters and digits, a * for a character not
// known. A VIN that is mistyped is shaped as one, and decodes.
func vinShaped(s string) bool {
	if s == "" || len(s) > contract.MaxVINChars {
		return false
	}
	for _, c := range []byte(s) {
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '*':
		default:
			return false
		}
	}
	return true
}
