//go:build !(js && wasm)

package ui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/stock"
)

// The story page (ADR 0033), served only by a handler given a Story, and
// only by the server: its one part is translated live from a part code
// and a VIN, and a VIN's decode is the server's (ADR 0013).
const (
	// storyPath is the page, and storyPairPath its pair of cards alone,
	// for story.js to swap in.
	storyPath     = "/ui/story"
	storyPairPath = "/ui/story/pair"
	// storyPartParam and vinParam are the page's query: one of the
	// story's part codes, and a VIN as the decoder takes one.
	storyPartParam = "part"
	// storyPartAt is where the page opens once its form is sent: the
	// part's section.
	storyPartAt = "#st-part-h"
	// storyFitNumbers is how many interchange numbers the member's card
	// writes out; it counts the rest.
	storyFitNumbers = 3
)

// fitPages is a Pages that also answers as /v1/fit does: the server's,
// whose one Fit reads its stock sources once (ADR 0029).
type fitPages interface {
	Fit(context.Context, contract.FitRequest) (contract.Fit, error)
}

// WithStory gives the server's handler a deployer's story, which it then
// serves at /ui/story. s is ParseStory's.
func (h *Handler) WithStory(s Story) *Handler {
	h.tale = &s
	h.routes[storyPath] = h.story
	h.routes[storyPairPath] = h.storyPairSection
	return h
}

// storyView is the story page: the deployer's Story, one part in the
// member's words and one partner's (Pair), and that partner's count over
// the whole inventory (Card). Each is nil when the landing has none to
// give: no inventory, a stock source with no part named, no partner.
type storyView struct {
	Story
	// Label is the inventory's name in words and Invented whether its
	// values are; Tool is the landing on it.
	Label    string
	Invented bool
	Tool     string
	Pair     *storyPair
	Card     *partnerCard
	footView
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

// storyPair is the page's pair of cards: a part code and a VIN as the
// member writes them, in a form, and the same part as one partner reads
// it. Nothing else of the inventory's row is on either card, so nothing
// there can contradict the part chosen.
type storyPair struct {
	Noun rowNoun
	// Action is the form's address, and Live the address story.js asks
	// for the pair alone.
	Action, Live string
	// Parts are the part codes to choose from, by name; Part is the one
	// chosen, written out under them. With none to choose from, Part is
	// the inventory's, with Reads, what the member's part vocabulary
	// reads it as, in the yard lane's words.
	Parts       []storyPart
	Part, Reads string
	// VIN is the box's value, as typed, and Examples the story's VINs
	// as links.
	VIN      string
	Examples []storyExample
	// Vehicle is the year, make and model the VIN decodes to, "" for no
	// VIN; Note the one thing its decode says of it, a sentence, "" for
	// a clean one; Refusal why it was not decoded at all.
	Vehicle string
	Note    string
	Refusal string
	// Fit is what the instance's catalog and stock say of the part on
	// that vehicle, nil for nothing to say (storyFit).
	Fit *storyFit
	// Lane is the partner's lane, nil when the page reads no partner;
	// MadeUp whether its ids are invented: the profile's own word, or
	// the member's, who holds no licence for real ones.
	Lane   *laneView
	MadeUp bool
	// State is whether the part translates, a class of the lanes' states
	// (ok, wait, maybe), StateText its words and Why its one reason, ""
	// for a part that translates.
	State, StateText, Why string
	// named is whether the VIN's decode names a vehicle.
	named bool
}

// storyPart is one part code to choose, by the name the member's part
// vocabulary reads it as.
type storyPart struct {
	Code, Name string
	Selected   bool
}

type storyExample struct{ VIN, Href string }

// storyFit is the member's card's one line from the instance's own fit
// (ADR 0033's second amendment): the interchange numbers its catalog
// lists for the part on the vehicle, the first storyFitNumbers of them
// and how many More, and Stock, how many parts its shelf holds under
// them, in words, "" when no stock was asked or a source did not answer.
// No Numbers is a catalog that has the vehicle and lists none for the
// part. Nothing else of a fitment or a stock row is carried.
type storyFit struct {
	Numbers []string
	More    int
	Stock   string
}

// Many is whether the line names more than one number.
func (f *storyFit) Many() bool { return len(f.Numbers)+f.More > 1 }

// storyAsk is what a request asks of the story's pair: the inventory,
// its partners' profiles, the lanes' query (q) that draws the part and
// the VIN asked for in the yard's lane and one partner's, and the pair as
// far as the request alone says it. status is the decoder's for a VIN
// refused, else 0. fit is the fit the member's card asks once its pair is
// drawn, nil when there is none to ask: no VIN read, or a part code the
// yard's lane reads through no part vocabulary.
type storyAsk struct {
	input    *landingInput
	profiles []contract.AcceptanceProfile
	q        url.Values
	pair     *storyPair
	status   int
	fit      *contract.FitRequest
}

// possessive is name as an owner: "Example Recycling's", "Parts Plus'",
// and a name that is one already ("Smith's", a business called that) as
// it stands.
func possessive(name string) string {
	switch {
	case strings.HasSuffix(name, "'s"), strings.HasSuffix(name, "’s"):
		return name
	case strings.HasSuffix(name, "s"):
		return name + "'"
	}
	return name + "'s"
}

// storyAsk reads r's part and VIN over the story's inventory; nil when
// the story has no part to show: it lists none, and its inventory names
// no part code. The part and the VIN are the story inventory's own (its
// fields, else the landing's first row) until the query names others; a
// story that lists parts opens on the first of them when the inventory's
// is none of them, so its pair always shows. No other field of the row
// reaches the lanes.
// It scores nothing: the Demo Yard's score is kept while the server
// runs, and a stock source's is read only when kept.
func (h *Handler) storyAsk(r *http.Request) (*storyAsk, error) {
	rq, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, &pageError{Status: http.StatusBadRequest, Message: "The query string is malformed: " + err.Error() + "."}
	}
	tale := h.tale
	if rq.Has(storyPartParam) && !slices.Contains(tale.Parts, rq.Get(storyPartParam)) {
		return nil, &pageError{Status: http.StatusBadRequest, Message: "part is one of the parts this page offers, not " + strconv.Quote(rq.Get(storyPartParam)) + ".", Back: storyPath, BackLabel: "Go back to the page"}
	}
	q, err := url.ParseQuery(tale.Inventory)
	if err != nil {
		// ParseStory read it: unreachable
		panic(err)
	}
	in, err := h.inventoryInputsOf()
	if err != nil {
		return nil, err
	}
	input, err := h.landingInputOf(q, in, nil)
	if err != nil || input == nil {
		return nil, err
	}
	sc, err := h.landingScore(r, input, -1)
	if pe := (*pageError)(nil); errors.As(err, &pe) {
		return nil, err
	}
	if err != nil {
		// The landing says why it has no lanes; the story is told
		// without its exhibits.
		_, _, fault := refusal(err)
		return nil, fault
	}
	if len(sc.profiles) == 0 {
		return nil, nil
	}
	specs, err := h.laneSpecs(input, sc.profiles)
	if err != nil {
		return nil, err
	}
	yard := specs[slices.IndexFunc(specs, func(s *laneSpec) bool { return s.ID == yardLane })]
	unread := unreadPartners(specs, sc.profiles)

	// The part the page opens on: the inventory's fields, else the row
	// the landing opens on.
	fields := q
	if !hasFields(q) {
		fields = url.Values{}
		if at := pickHero(rowsWithout(sc.rows, unread), -1); at >= 0 {
			f, _ := carried(sc.rows[at].Fields)
			fields = rowFields(f, yard)
		}
	}
	part, vin := strings.TrimSpace(fields.Get(fieldPrefix+"part_code")), strings.TrimSpace(fields.Get(fieldPrefix+"vin"))
	if part == "" && len(tale.Parts) == 0 {
		// Nothing to choose and nothing written: a VIN alone is no part.
		return nil, nil
	}
	switch {
	case rq.Has(storyPartParam):
		part = rq.Get(storyPartParam)
	case len(tale.Parts) > 0 && !slices.Contains(tale.Parts, part):
		part = tale.Parts[0]
	}
	if rq.Has(vinParam) {
		vin = strings.TrimSpace(rq.Get(vinParam))
	}

	p := &storyPair{Noun: input.Rows, Action: storyPath + storyPartAt, Live: storyPairPath, Part: part, VIN: vin, MadeUp: tale.NoLicence}
	a := &storyAsk{input: input, profiles: sc.profiles, pair: p}
	link := func(vin string) string {
		lq := url.Values{vinParam: {vin}}
		if len(tale.Parts) > 0 {
			lq.Set(storyPartParam, part)
		}
		return storyPath + "?" + lq.Encode() + storyPartAt
	}
	for _, ex := range tale.VINs {
		p.Examples = append(p.Examples, storyExample{VIN: ex, Href: link(ex)})
	}
	var fitPart *contract.FitPart
	if i := slices.IndexFunc(yard.Parts, func(v laneVocab) bool { return v.Row == "part_code" }); i >= 0 {
		voc := yard.Parts[i]
		// reads is the part types code maps to, by name; "" for none.
		reads := func(code string) string {
			if tr, words := h.laneTranslate(entryQuery(voc.Name, map[string]string{voc.Fields[0]: code}, "")); words == "" && tr.From.Status == contract.FromMapped {
				return spineNames(tr)
			}
			return ""
		}
		mapped := false
		for _, code := range tale.Parts {
			name := reads(code)
			mapped = mapped || code == part && name != ""
			p.Parts = append(p.Parts, storyPart{Code: code, Name: cmp.Or(name, code), Selected: code == part})
		}
		// The part types the fit asks for are the ones this vocabulary
		// maps the part code to, as the card's name for it is; a code it
		// maps to none asks nothing.
		if mapped || len(tale.Parts) == 0 && reads(part) != "" {
			fitPart = &contract.FitPart{Vocabulary: voc.Name, Entry: map[string]string{voc.Fields[0]: part}}
		}
	} else {
		for _, code := range tale.Parts {
			p.Parts = append(p.Parts, storyPart{Code: code, Name: code, Selected: code == part})
		}
	}

	// The VIN, as the decoder reads one: mistyped or partial, it
	// decodes, and the card says what its decode says of it; only one
	// too long to be a VIN is refused, and then the lanes read none.
	read := vin
	if vin != "" {
		dec, words, status, err := h.decodeFor(vin)
		if err != nil {
			return nil, err
		}
		var tr contract.Translation
		if words == "" {
			var said string
			if tr, said = h.laneTranslate(url.Values{"from.vin": {vin}}); said != "" {
				words, status = said, http.StatusBadRequest
			}
		}
		if words != "" {
			p.Refusal, a.status, read = words, status, ""
		} else {
			d := decoderDecodeOf(dec, tr, h.info().Elements, link)
			p.Vehicle, p.named, p.Note = d.Name, vinName(tr) != "", storyVINNote(dec, d.Notes)
		}
	}
	if read != "" && fitPart != nil {
		a.fit = &contract.FitRequest{From: contract.FitFrom{VIN: read}, Part: fitPart}
		if input.holds == stock.Shelf {
			// The story's inventory is a shelf: its parts under the
			// numbers, and no field of any row.
			a.fit.Stock, a.fit.StockFields = []string{contract.StockShelf}, []string{}
		}
	}

	// The partner the page reads the part in: the one the story names,
	// else the first that reads this inventory, as its card is.
	order := yardLane
	for _, pr := range sc.profiles {
		_, skip := unread[pr.Name]
		if pr.Name == tale.Partner || (tale.Partner == "" && !skip) {
			order += "," + pr.Name
			break
		}
	}
	a.q = url.Values{lanesParam: {order}, fieldPrefix + "part_code": {part}, fieldPrefix + "vin": {read}}
	for k, v := range q {
		if storyInventoryKeys[k] {
			a.q[k] = v
		}
	}
	return a, nil
}

// storyVINNote is the one thing the decode of a VIN says of it, in a
// sentence, "" for a whole VIN that decodes clean: the decoder page
// lists every error code, and this card has room for the one that
// matters most. A partial VIN says how much of it there is, and what
// that costs; a whole one says the decoder's sentence for a character
// out of place, else an unknown maker, else a year that is no year,
// else a check digit that does not hold, else whatever vPIC says first.
func storyVINNote(dec contract.Decode, notes []decoderNote) string {
	by := map[int]string{}
	for _, n := range notes {
		by[n.Code] = n.Words
	}
	given := len(dec.VIN) - strings.Count(dec.VIN, "*")
	if len(dec.VIN) < contract.MaxVINChars || given < len(dec.VIN) {
		s := fmt.Sprintf("A partial VIN: %d of %d characters", given, contract.MaxVINChars)
		switch {
		case by[7] != "":
			return s + ", and vPIC lists no manufacturer for " + dec.WMI + "."
		case by[11] != "":
			return s + ", so the year is not known."
		}
		return s + "."
	}
	for _, code := range []int{400, 7, 11, 1} {
		if w := by[code]; w != "" {
			// The decoder's sentence, without what it adds after it.
			first, _, _ := strings.Cut(w, ". ")
			return strings.TrimSuffix(first, ".") + "."
		}
	}
	if len(notes) > 0 {
		return notes[0].Words
	}
	return ""
}

// storyFit asks a's fit, once, and gives the pair its line: the numbers
// the catalog lists, and what the shelf holds under them. It is asked
// only for a pair that is drawn, with r's context, so a live source is
// bounded as /v1/fit's is, and nothing of it is kept. No line is no
// error: no catalog, a vehicle or a part the catalog does not have, a
// request the fit refuses. A source that did not answer costs the line
// its count, never the page.
func (h *Handler) storyFit(r *http.Request, a *storyAsk) error {
	fp, ok := h.p.(fitPages)
	if a.fit == nil || !ok {
		return nil
	}
	fit, err := fp.Fit(r.Context(), *a.fit)
	if err != nil {
		_, _, fault := refusal(err)
		return fault
	}
	switch fit.Status {
	case contract.FitNoFitment:
		a.pair.Fit = &storyFit{}
		return nil
	case contract.FitFound:
	default:
		return nil
	}
	f := &storyFit{More: fit.Total - len(fit.Candidates)}
	held, counted := 0, len(a.fit.Stock) > 0 && f.More == 0
	for _, c := range fit.Candidates {
		switch n := c.Fitment.Number; {
		case slices.Contains(f.Numbers, n):
		case len(f.Numbers) < storyFitNumbers:
			f.Numbers = append(f.Numbers, n)
		default:
			f.More++
		}
		if c.Shelf == nil || len(c.Shelf.Sources) == 0 || slices.ContainsFunc(c.Shelf.Sources, func(s contract.StockSource) bool { return s.Status != contract.StockAvailable }) {
			counted = false
			continue
		}
		held += c.Shelf.Total
	}
	switch {
	case !counted:
	case held == 0:
		f.Stock = "none in stock"
	default:
		f.Stock = strconv.Itoa(held) + " in stock"
	}
	a.pair.Fit = f
	return nil
}

// read is the pair given its two lanes, the yard's and the partner's (or
// the yard's alone): the partner's lane, and whether the part translates
// into its words. The verdict is drawn from the lane's slots here, never
// from its readiness: a lane's state judges a whole row against its
// partner's rules (a grade, a price), and the page's part has neither.
func (p *storyPair) read(lanes []laneView) {
	for i := range lanes {
		l := &lanes[i]
		if l.Source {
			for _, in := range l.Inputs {
				if in.Name == fieldPrefix+"part_code" {
					p.Reads = in.Hint
				}
			}
			continue
		}
		p.Lane, p.MadeUp = l, p.MadeUp || l.Invented
		break
	}
	if p.Lane == nil {
		return
	}
	var gap, open *slotView
	for i := range p.Lane.Slots {
		s := &p.Lane.Slots[i]
		switch {
		case s.Choice != nil && !s.Choice.Picked:
			open = cmp.Or(open, s)
		case s.Gap != "":
			gap = cmp.Or(gap, s)
		}
	}
	list := "The partner’s list has "
	what := func(s *slotView) string {
		if s.Kind == "vehicle" {
			return "vehicle"
		}
		return p.Noun.One()
	}
	switch {
	case gap != nil && gap.Kind == "vehicle" && (p.VIN == "" || p.Refusal != "" || !p.named):
		p.State, p.StateText = "maybe", "Can’t tell yet"
		switch {
		case p.VIN == "":
			p.Why = "There is no VIN to read the vehicle from."
		case p.Refusal != "":
			p.Why = "The VIN was not read, so there is no vehicle to look up."
		default:
			p.Why = "The VIN names no vehicle yet, so there is nothing to look up in the partner’s list."
		}
	case gap != nil && gap.Gap == "Not listed":
		p.State, p.StateText = "wait", "Not in the partner’s list"
		p.Why = list + "no " + strings.ToLower(gap.Label) + " for this " + what(gap) + "."
		if gap.Kind == "vehicle" {
			p.Why = list + "no " + strings.ToLower(gap.Label) + " for the " + p.Vehicle + "."
		}
	case gap != nil:
		// Nothing reached it, for a reason the lane gives: a list on
		// another spine, or a file not loaded here.
		p.State, p.StateText = "wait", "Not in the partner’s list"
		p.Why = upperFirst(cmp.Or(gap.Why, gap.Gap)) + "."
	case open != nil:
		p.State, p.StateText = "maybe", "Can’t tell yet"
		p.Why = fmt.Sprintf("%s%d %s this %s could be, and the VIN does not settle which.", list, open.Choice.N, open.Choice.What, what(open))
	default:
		p.State, p.StateText = "ok", "Translates"
	}
}

// story is GET /ui/story: the story, its pair for the part and the VIN
// the query names (storyAsk), and the partner's count, which is the
// landing's own card. It scores nothing the landing would not, and reads
// a stock source's kept score as the landing does.
func (h *Handler) story(r *http.Request) (view, error) {
	info := h.info()
	a, err := h.storyAsk(r)
	if err != nil {
		return view{}, err
	}
	q, err := url.ParseQuery(h.tale.Inventory)
	if err != nil {
		// ParseStory read it: unreachable
		panic(err)
	}
	s := &storyView{Story: *h.tale, Tool: landingPath, footView: footOf(&info)}
	if len(q) > 0 {
		s.Tool = landingPath + "?" + q.Encode()
	}
	out := view{title: possessive(s.Member) + " inventory, checked before it reaches your feeds", template: "story", data: s, robots: true, plain: true, script: "story.js"}
	if a != nil {
		q, out.status = a.q, a.status
	}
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
	if a != nil && lv.Lanes != nil {
		a.pair.read(lv.Lanes.Lanes)
		if err := h.storyFit(r, a); err != nil {
			return view{}, err
		}
		s.Pair = a.pair
	}
	return out, nil
}

// storyPairSection is GET /ui/story/pair: the pair alone, for story.js
// to swap in as the part or the VIN changes. It is the page's pair for
// the same query, drawn from the same lanes and the same one fit (storyFit),
// without the landing around them: no card, no vehicle, no count is
// built for it. A VIN refused is
// said in the pair, so its answer is 200 where the page's is the
// decoder's status.
func (h *Handler) storyPairSection(r *http.Request) (view, error) {
	a, err := h.storyAsk(r)
	if err != nil {
		return view{}, err
	}
	if a == nil {
		return view{}, &pageError{Status: http.StatusNotFound, Message: "This page shows no part.", Back: storyPath, BackLabel: "Go back to the page"}
	}
	lv, _, err := h.newLanes(r, a.q, a.input, a.profiles, nil, storyPath)
	if err != nil {
		return view{}, err
	}
	a.pair.read(lv.Lanes)
	if err := h.storyFit(r, a); err != nil {
		return view{}, err
	}
	var b strings.Builder
	if err := tpl.ExecuteTemplate(&b, "st-pair", a.pair); err != nil {
		return view{}, err
	}
	return view{raw: []byte(b.String()), rawType: "text/html; charset=utf-8", robots: true}, nil
}
