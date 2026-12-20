package ui

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// The landing's lanes (#430, #487, ADR 0031): one part in every partner's
// words. The yard's lane, always first, holds the part as it was typed or
// pasted; every partner's lane reads the yard's, as its card and
// POST /v1/acceptance do: GET /v1/translate from the yard's names into its
// own vocabularies, and the acceptance of the yard's fields against its
// profile, so a lane's verdict is its card's for the same row, whatever
// the order. The order is display only, but for a lane picked up from the
// lane before it (pickup): that lane reads the one before instead, to
// show how one partner's words read into another's, and its verdict is
// the acceptance of what reached it. A name nothing could give is a gap,
// and a name that reads as several is a choice the visitor makes; a pick
// is never confirmed, so it never changes a verdict of the lane it is
// made in.
//
// One GET form carries it all, so it works without JavaScript: the order
// (lanes), the yard's fields (f.<field>), each choice made
// (pick.<lane>.<vocabulary>), what narrows a long choice
// (filter.<lane>.<vocabulary>), the lanes picked up (pickup), a move
// (move=<lane>:left, :right or :<index>), a pick-up toggled (link=<lane>),
// a lane removed (drop=<lane>) and a lane added (add=<lane>), which the
// lanes' buttons submit and which each answer with a redirect to the
// changed chain. The order names the lanes shown: a partner it does not
// name has no lane until it is added. landing.js drags, moves, narrows as
// it is typed and redraws the section in place from lanesPath.

const (
	lanesParam  = "lanes"
	moveParam   = "move"
	dropParam   = "drop"
	addParam    = "add"
	pickupParam = "pickup"
	linkParam   = "link"
	// defaultPartners is how many partners have a lane when the order
	// names none: the yard's lane and this many after it.
	defaultPartners = 3
	fieldPrefix     = "f."
	pickPrefix      = "pick."
	filterPrefix    = "filter."
	// choiceFilterAt is the most options a choice shows without a filter.
	choiceFilterAt = 8
	// yardLane is the inventory's own lane: the yard's words.
	yardLane = "yard"
	// lanesPath answers the lanes section alone, for landing.js.
	lanesPath = "/ui/landing/lanes"
)

// laneFacts are the row fields a lane hands on as they are: no vocabulary
// names them, so no translation changes them; a partner's not-carried
// rule drops them.
var laneFacts = []string{"stock_number", "oe_number", "grade", "price", "side", "location"}

// laneParts are the row fields that name a part in a vocabulary.
var laneParts = []string{"part_code", "interchange"}

// laneSpec is one lane's language: the vocabularies it names a part and a
// vehicle in.
type laneSpec struct {
	ID, Name, Kind string
	Profile        bool
	// Invented marks a partner the profile's note says is invented, as
	// its card does.
	Invented bool
	Parts    []laneVocab
	// Vehicles is the vocabulary a partner names a vehicle in; nil for the
	// yard, which names it by VIN, and for a partner on vPIC itself.
	Vehicles *laneVocab
	// UnreadParts and UnreadVehicles are the files a lane names its parts
	// and vehicles in when no lane can translate into them: a spine, vPIC,
	// or a file not loaded here; nil when Parts or Vehicles holds it. The
	// lane still draws the slot (unreadSlot), so no lane is blank: a
	// partner's is filled from its acceptance's names, else a gap that
	// says why.
	UnreadParts, UnreadVehicles *unreadFile
}

// unreadFile is a file a lane speaks that no lane translates into: its
// name ("" for none at all) and what it is: "spine", "vpic", or "" for a
// file not loaded here.
type unreadFile struct {
	Name, Kind string
}

// words is the file's name as the page says it: vPIC for vpic.
func (u *unreadFile) words() string {
	if u.Kind == "vpic" {
		return "vPIC"
	}
	return u.Name
}

// unreadSlot is lane s's slot of subject ("part", "vehicle") in a file
// no lane translates into: a gap saying why, until the lane's acceptance
// names it (named).
func unreadSlot(s *laneSpec, u *unreadFile, subject string) slotView {
	slot := slotView{Kind: subject, Label: strings.ToUpper(subject[:1]) + subject[1:], Gap: "Not listed"}
	switch {
	case u.Name == "":
		slot.Why = s.Name + " names its " + subject + "s in no list loaded here"
	case u.Kind == "vpic":
		slot.Label = "Vehicle on vPIC"
		slot.Why = "vPIC names no vehicle for what reached " + s.Name
	case u.Kind == "spine" && subject == "part":
		slot.Label = "Part type"
		slot.Why = u.Name + " names no part type for what reached " + s.Name
	case u.Kind == "spine":
		slot.Why = u.Name + " names no vehicle for what reached " + s.Name
	default:
		slot.Why = u.Name + " is not loaded here, so no lane can write the " + subject + " in it"
	}
	return slot
}

// named fills an unread slot from what the lane's acceptance names it:
// its entries, or its spine's names.
func (slot *slotView) named(n contract.AcceptanceNames, file string) {
	text := namesText(n)
	if text == "" {
		return
	}
	slot.Gap, slot.Why = "", ""
	slot.Value, slot.From = text, "On "+file+", as this partner's acceptance reads it"
}

// namesText is what an acceptance names a row in one file, in words: a
// vehicle's make and model, else each entry's values and each spine
// entry's name, once each.
func namesText(n contract.AcceptanceNames) string {
	if slices.ContainsFunc(n.Spine, func(s contract.SpineEntry) bool { return s.Model != 0 || s.Make != 0 }) {
		return vehicleName(n.Spine, contract.Null[int32]{}, nil)
	}
	var out []string
	add := func(s string) {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, e := range n.Entries {
		vs := make([]string, 0, len(e))
		for _, k := range slices.Sorted(maps.Keys(e)) {
			vs = append(vs, e[k])
		}
		add(strings.Join(vs, " "))
	}
	for _, s := range n.Spine {
		add(cmp.Or(s.Name, s.ID))
	}
	return strings.Join(out, ", ")
}

// laneVocab is a vocabulary a lane speaks: its name and entry fields, and
// for the yard the row field its entries are (part_code, interchange).
type laneVocab struct {
	Name   string
	Fields []string
	Row    string
	// Spine is the spine it maps onto: a part is translated into it only
	// from a list on the same spine (ADR 0010).
	Spine string
}

// partSpines are the spines lane s writes a part on: its part lists',
// else the spine it names its parts on itself.
func (s *laneSpec) partSpines() []string {
	var out []string
	for _, v := range s.Parts {
		if v.Spine != "" && !slices.Contains(out, v.Spine) {
			out = append(out, v.Spine)
		}
	}
	if u := s.UnreadParts; len(out) == 0 && u != nil && u.Kind == "spine" {
		out = append(out, u.Name)
	}
	return out
}

// partSpine is the spine lane s writes its part list name on, "" for none.
func (s *laneSpec) partSpine(name string) string {
	for _, v := range s.Parts {
		if v.Name == name {
			return v.Spine
		}
	}
	return ""
}

// label is the vocabulary's entry in words: its fields'.
func (v laneVocab) label() string {
	if v.Row != "" {
		return fieldLabel(v.Row)
	}
	labels := make([]string, len(v.Fields))
	for i, f := range v.Fields {
		labels[i] = vocabFieldLabel(f)
	}
	return strings.Join(labels, " · ")
}

// vocabFieldLabel is a vocabulary's field in words.
func vocabFieldLabel(f string) string {
	switch f {
	case "interchange", "vin", "part_code", "oe_number":
		return fieldLabel(f)
	case "code":
		return "Part code"
	}
	s := strings.ReplaceAll(f, "_", " ")
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// laneHeld is what one lane holds of the part: its names in the lane's
// vocabularies, the VIN and model year when known, and the facts it
// carries.
type laneHeld struct {
	parts   []heldEntry
	vehicle *heldEntry
	vin     string
	year    string
	facts   map[string]string
	// long are the row's fields, in words, too long to carry: the form
	// would send them and be refused (maxLaneValue), so the lane leaves
	// them out and says so.
	long []string
}

// carried is a row's fields as a lane can carry them, and those it
// cannot, in words: longer than maxLaneValue.
func carried(f map[string]string) (map[string]string, []string) {
	out := make(map[string]string, len(f))
	var long []string
	for k, v := range f {
		if len(v) > maxLaneValue {
			long = append(long, fieldLabel(k))
			continue
		}
		out[k] = v
	}
	slices.Sort(long)
	return out, long
}

// heldEntry is one name: an entry of a vocabulary, and what it reads as on
// the spine ("Alternator", "2014 Acura ILX").
type heldEntry struct {
	Vocab string
	Entry map[string]string
	Name  string
	// Year is the one model year the entry maps to, "" for several.
	Year string
	// Picked marks a name that rests on a visitor's pick: never
	// confirmed.
	Picked bool
}

// rowValue is e as an acceptance row's field writes it: one field's
// value, else every field as a URL query.
func (e heldEntry) rowValue() string {
	if len(e.Entry) == 1 {
		for _, v := range e.Entry {
			return v
		}
	}
	q := url.Values{}
	for k, v := range e.Entry {
		q.Set(k, v)
	}
	return q.Encode()
}

// part is h's entry in vocabulary name, nil for none.
func (h laneHeld) part(name string) *heldEntry {
	for i := range h.parts {
		if h.parts[i].Vocab == name {
			return &h.parts[i]
		}
	}
	return nil
}

// entryText is an entry's values in its fields' order, in words.
func entryText(fields []string, e map[string]string) string {
	vs := make([]string, 0, len(fields))
	for _, f := range fields {
		vs = append(vs, e[f])
	}
	return strings.Join(vs, " ")
}

// entryKey is an entry's values in its fields' order: a choice's value.
func entryKey(fields []string, e map[string]string) string {
	vs := make([]string, 0, len(fields))
	for _, f := range fields {
		vs = append(vs, e[f])
	}
	return strings.Join(vs, " / ")
}

// laneChain is one chain to run: the lanes by id, their order, the
// choices made, and what the page's requests are named with.
type laneChain struct {
	specs map[string]*laneSpec
	order []string
	// picks are the choices made, and filters what narrows each long one.
	picks, filters url.Values
	// pickup are the lanes that read the lane before them, not the
	// yard's: each from the third place on, where the lane before is a
	// partner's.
	pickup map[string]bool
	// interchange is the vocabulary whose entries are interchange numbers:
	// the yard's; "" when it names none.
	interchange string
	// as scores the lane's row as the inventory's rows are (asRows).
	as func(contract.AcceptanceRequest) contract.AcceptanceRequest
	// kept is a stock source's kept score, nil for none, and keptRow
	// the row of it the yard's fields are, as its lanes' link sends
	// them; -1 for none, or fields typed or changed.
	kept    *stockScore
	keptRow int
	origin  string
	// waiting marks a chain whose source holds nothing yet: its lanes
	// judge nothing.
	waiting bool
}

// laneRun is one lane run: what it holds and how the page draws it.
type laneRun struct {
	spec *laneSpec
	out  laneHeld
	// waits are the subjects ("part", "vehicle") an open choice in this
	// lane stops, and gaps those nothing reached.
	waits, gaps map[string]bool
	view        laneView
	// row is what it hands a lane that reads it, as one acceptance row,
	// and vocabs the vocabularies its fields are in (rowOf); picked marks
	// a row with a name that rests on a pick.
	row, vocabs map[string]string
	picked      bool
	// lost are the row fields a lane picked up from this one never
	// receives, each with the lane that dropped it: this lane's
	// not-carried fields, and for a lane picked up itself, those lost
	// before it.
	lost map[string]string
}

// laneView is one lane as the template draws it.
type laneView struct {
	// Noun is what the inventory's rows are, in words.
	Noun           rowNoun
	ID, Name, Kind string
	DOMID          string
	Profile        bool
	Invented       bool
	Index, Of      int
	First, Last    bool
	// Earlier and Later name the move buttons by the order, which reads
	// along a row or down a column: "Move demo-x before demo-y".
	Earlier, Later string
	Source         bool
	// Reads is the name of the lane it reads, "" for the source: the
	// yard's, or the lane before it once picked up (PickedUp).
	Reads    string
	PickedUp bool
	// Link toggles reading the lane before it, from the third place on;
	// nil before that, where the lane before is the yard's.
	Link   *linkView
	Inputs []laneInput
	// Notice says, in the yard's lane, that an old link named the part
	// in a partner's words that do not all read in the yard's.
	Notice string
	// Facts are the source's facts in words; Hidden carry them.
	Facts  string
	Hidden []hiddenField
	Slots  []slotView
	// State is the class of its readiness (ok, wait, maybe), "" for a
	// lane no profile judges; StateText its words: Ready, After a fix,
	// Can't tell yet, or Waiting for a part.
	State, StateText string
	// OnPick marks a verdict judged on a name that rests on a pick, in a
	// lane picked up: not confirmed.
	OnPick bool
	// Rules are what its partner's profile says of each rule that holds
	// the part back, in the cards' words (ruleWords), each led by the
	// field it needs: what the lane needs, said once.
	Rules   []laneRule
	Without string
	Problem string
	API     laneAPI
	// How is how this lane's connection to the lane it reads was made;
	// nil for the source, which reads none.
	How *connectionView
}

// linkView is a lane's pick-up toggle: whether it reads the lane before
// it, Before, and its name in words.
type linkView struct {
	Before, Label string
	On            bool
}

// connectionView is a reading lane's "How we made this connection": a
// strand a name it holds, each the steps from the lane it reads to this
// lane's name; then where the strands meet, this lane's rules; then the
// staff review of the mappings they crossed. A move redraws it from the
// lane it now reads.
type connectionView struct {
	ID, From, To string
	// Fork says why the way splits: what this lane needs, one strand
	// each; "" for one strand.
	Fork    string
	Strands []strandView
	// Forked counts the strands the lane read forks into, the first;
	// the rest start at their own Source.
	Forked int
	Check  checkView
	Review reviewView
}

// strandView is one name's way through a connection. Source names the
// lane it starts at when that is not the lane read: the yard's lane,
// whose VIN rides along every lane.
type strandView struct {
	ID, Label, Source string
	Steps             []cxStep
}

// cxStep is one step of a strand: what was done, the name it gave, and
// what more there is to say. Code marks a value in the data face; Gap a
// step that stopped the strand.
type cxStep struct {
	What, Value, Detail string
	Code, Gap           bool
}

// checkView is where a connection's strands meet: the lane's state from
// its rules, what it needs and what it sends without; or, with no rules
// run, why (Detail).
type checkView struct {
	What, State, StateText string
	Needs, Without, Detail string
}

// reviewView is a connection's staff review: each mapping it crossed and
// how it was set, read from the mapping's origin alone (GLOSSARY
// "Reviewer"). Done marks a connection whose every mapping a person set.
type reviewView struct {
	Done     bool
	Text     string
	Mappings []cxMapping
}

// cxMapping is one mapping a connection crossed, in words: the name it
// maps, the name it reaches, how it was set and its note.
type cxMapping struct {
	From, To, How, Note string
	Set                 bool
}

// originWords is how a mapping was set, by its origin: only a person's
// counts as reviewed.
func originWords(origin string) string {
	switch origin {
	case "curated":
		return "Set by a person"
	case "derived":
		return "Automatic: not reviewed"
	case "seed":
		return "Imported"
	case "":
		return "Its list does not say"
	}
	return origin
}

// connection is lane v's connection to the lane it reads, left: its
// slots' strands, its rules, and the review of the mappings crossed. A
// strand from the VIN starts at source, the first lane, when that is not
// left and some other strand starts at left.
func connection(v *laneView, left, source string) *connectionView {
	cx := &connectionView{ID: "how-" + v.DOMID, From: left, To: v.Name}
	var crossed []cxMapping
	for _, s := range v.Slots {
		if s.Kind == "year" {
			continue
		}
		st := strandView{ID: fmt.Sprintf("%s-s%d", cx.ID, len(cx.Strands)), Label: s.Label, Steps: s.trail}
		if s.vin {
			st.Source = source
		}
		if len(st.Steps) == 0 {
			switch {
			case s.Gap != "":
				st.Steps = []cxStep{{What: s.Gap, Detail: s.Why, Gap: true}}
			case s.Same:
				st.Steps = []cxStep{{What: "Carried as it was", Value: s.Value, Code: true, Detail: upperFirst(s.From)}}
			default:
				st.Steps = []cxStep{{What: "Named by its rules", Value: s.Value, Detail: s.From}}
			}
		}
		cx.Strands = append(cx.Strands, st)
		for _, m := range s.mapped {
			if !slices.Contains(crossed, m) {
				crossed = append(crossed, m)
			}
		}
	}
	// The strands from the lane before come first, so its fork is one line.
	slices.SortStableFunc(cx.Strands, func(a, b strandView) int {
		return cmp.Compare(len(a.Source), len(b.Source))
	})
	cx.Forked = len(cx.Strands)
	for i, st := range cx.Strands {
		if st.Source != "" {
			cx.Forked = i
			break
		}
	}
	if source == left || cx.Forked == 0 {
		for i := range cx.Strands {
			cx.Strands[i].Source = ""
		}
		cx.Forked = len(cx.Strands)
	}
	if n := len(cx.Strands); n > 1 {
		labels := make([]string, n)
		for i, st := range cx.Strands {
			labels[i] = st.Label
		}
		cx.Fork = fmt.Sprintf("%s needs %d things, one way for each: %s and %s", v.Name, n, strings.Join(labels[:n-1], ", "), labels[n-1])
	}
	switch {
	case v.Problem != "":
		cx.Check = checkView{What: "Not checked", Detail: v.Problem}
	default:
		var needs []string
		for _, r := range v.Rules {
			if r.Need != "" && !slices.Contains(needs, r.Need) {
				needs = append(needs, r.Need)
			}
		}
		cx.Check = checkView{What: "Checked against " + v.Name + "’s rules", State: v.State, StateText: v.StateText, Needs: strings.Join(needs, ", "), Without: v.Without}
	}
	set := 0
	for _, m := range crossed {
		if m.Set {
			set++
		}
	}
	cx.Review = reviewView{Mappings: crossed, Done: len(crossed) > 0 && set == len(crossed)}
	switch {
	case len(crossed) == 0:
		cx.Review.Text = "Nothing to review: no mapping made this connection"
	case cx.Review.Done && set == 1:
		cx.Review.Text = "Reviewed: its one mapping was set by a person"
	case cx.Review.Done:
		cx.Review.Text = "Reviewed: all " + strconv.Itoa(set) + " mappings were set by a person"
	case set == 0:
		cx.Review.Text = "Not reviewed: no mapping here was set by a person"
	default:
		cx.Review.Text = "Partly reviewed: " + strconv.Itoa(set) + " of " + strconv.Itoa(len(crossed)) + " mappings were set by a person"
	}
	return cx
}

// upperFirst is s with its first letter a capital.
func upperFirst(s string) string {
	if s == "" {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

// spineMappings are the mappings translation tr crossed from its entry,
// what, onto the spine.
func spineMappings(tr contract.Translation, what string) []cxMapping {
	var out []cxMapping
	for _, s := range tr.Spine {
		for _, via := range s.Via {
			out = append(out, cxMapping{From: what, To: spineEntryName(tr, s.SpineRef), How: originWords(via.Origin), Note: via.Note, Set: via.Origin == "curated"})
		}
	}
	return out
}

// entryMappings are the mappings entry e of translation tr reached it
// by, from the spine; text is e in words.
func entryMappings(tr contract.Translation, e contract.TranslatedEntry, text string) []cxMapping {
	var out []cxMapping
	for _, via := range e.Via {
		out = append(out, cxMapping{From: spineEntryName(tr, via.SpineRef), To: text, How: originWords(via.Origin), Note: via.Note, Set: via.Origin == "curated"})
	}
	return out
}

// spineEntryName is spine entry r in words, as translation tr names it.
func spineEntryName(tr contract.Translation, r contract.SpineRef) string {
	for _, s := range tr.Spine {
		if s.SpineRef == r && s.Name != "" {
			if s.Under != nil {
				if mk := spineEntryName(tr, *s.Under); mk != "" {
					return mk + " " + s.Name
				}
			}
			return s.Name
		}
	}
	return cmp.Or(r.ID, r.Ext)
}

// spineWhere is the spine translation tr reached, in words.
func spineWhere(tr contract.Translation) string {
	for _, s := range tr.Spine {
		if s.Spine != "" {
			return s.Spine
		}
	}
	return "vPIC"
}

// laneRule is one rule that holds a lane's part back: its words, led by
// Need, the field it needs in the lane's own words; "" for a rule that
// waits on a decode's trim or engine (no-decode), which the lane's state
// says.
type laneRule struct {
	ruleWords
	Need string
	// Unknown marks an undecided rule, drawn as Can't tell yet whatever
	// the lane's state.
	Unknown bool
}

// laneInput is one of the source lane's fields. Mode is its inputmode,
// "" for text; Code marks a VIN or a code, typed in capitals, with no
// correction or spelling.
type laneInput struct {
	ID, Name, Label, Value, Hint string
	Mode                         string
	Wide, Code                   bool
}

// isCode reports whether a field holds a code: a VIN, a part code, an
// interchange or OE number, or a vocabulary's id or number.
func isCode(field string) bool {
	switch field {
	case "vin", "part_code", "interchange", "oe_number", "code":
		return true
	}
	return strings.HasSuffix(field, "_id") || field == "id" || strings.HasSuffix(field, "_code") || strings.HasSuffix(field, "number")
}

// hiddenField is a form field the page carries unseen.
type hiddenField struct{ Name, Value string }

// slotView is one name of a lane: a value, an open choice, or a gap.
type slotView struct {
	Kind, Label string
	Value, Name string
	// From says where it came from: the name it was translated from.
	// Same marks a name carried as it was (drawn as a pass-through
	// mark), From then holding only what more there is to say.
	From string
	Same bool
	// Gap says nothing reached it, and Why why.
	Gap, Why string
	Choice   *choiceView
	// Picked marks a name that rests on a pick: not confirmed.
	Picked bool
	// trail is how it was reached, for the lane's connection; mapped the
	// mappings it crossed. Empty for a gap and a name no request gave.
	trail  []cxStep
	mapped []cxMapping
	// vin marks a name reached from the VIN, the source's, not the left
	// lane's.
	vin bool
	// options are a choice's options, for what a pick would do
	// (choiceNote); field the row field one would fill.
	options []heldEntry
	field   string
}

// choiceView is a name that read as several: the visitor picks one. It
// opens drawn when a filter narrows it.
type choiceView struct {
	Field, What string
	ListID      string
	N           int
	Picked      bool
	Open        bool
	Top         *chipView
	Behind      []chipView
	Options     []chipView
	// Filter narrows a choice of more than choiceFilterAt options; nil
	// for a shorter one.
	Filter *choiceFilter
	// By says what tells the options apart, or that nothing here does;
	// Note what a pick can do for the lane's verdict: that none makes
	// the part ready, and why; or that it is not confirmed.
	By, Note, NoteWhy string
}

// choiceFilter is a long choice's filter: its field, what was typed into
// it, and how many options it shows, in words, for its live count.
type choiceFilter struct {
	ID, Field, Value, Count string
}

// chipView is one candidate of a choice; Hidden is one a filter leaves
// out.
type chipView struct {
	ID, Value, Text, Name string
	Checked, Hidden       bool
}

// filterCount is how many of n options a filter shows, in words; landing.js
// says the same as it narrows.
func filterCount(shown, n int, typed bool) string {
	switch {
	case !typed:
		return "Showing all " + strconv.Itoa(n)
	case shown == 0:
		return "Showing none of " + strconv.Itoa(n)
	}
	return "Showing " + strconv.Itoa(shown) + " of " + strconv.Itoa(n)
}

// matches reports whether a filter's text, folded, is in the chip's
// value or name.
func (c chipView) matches(folded string) bool {
	return strings.Contains(strings.ToLower(c.Text+" "+c.Name), folded)
}

// laneAPI is a lane's request popover: every request that gave its
// values, in order.
type laneAPI struct {
	ID, Title, Lede string
	Steps           []apiStep
}

// apiStep is one request of a lane: on /v1 and on MCP, and where its
// figures are in the answer; or, with no request, why none was needed.
type apiStep struct {
	Title, Note string
	Href        string
	Body        template.HTML
	Curl, MCP   string
	Figures     []figure
}

// lanesView is the lanes section: one form.
type lanesView struct {
	// Noun is what the inventory's rows are, in words.
	Noun   rowNoun
	Action string
	Hidden []hiddenField
	Lanes  []laneView
	// Add are the partners with no lane, each a button that adds it.
	Add []laneAdd
	// Status says what the last move, removal or addition did, for the
	// live region.
	Status string
	// All is every lane's id, comma-separated: those shown, in their
	// order, then the rest in the default order. The cards and the
	// vehicles' rows stand in it.
	All string
	// Href is the chain's own URL; Next, Mixed and Decode open another
	// part: one ready everywhere, one ready for some partners only, and
	// one a partner cannot judge without its trim or engine. Order is the
	// lanes', comma-separated.
	Href, Next, Mixed, Decode, Order string
}

// laneSpecs are the lanes: the yard's, then a lane a profile. The yard's
// part vocabularies are those input names.
func (h *Handler) laneSpecs(input *landingInput, profiles []contract.AcceptanceProfile) ([]*laneSpec, error) {
	cat, err := h.catalog()
	if err != nil {
		return nil, err
	}
	fields := map[string][]string{}
	kinds := map[string]string{}
	spines := map[string]string{}
	for _, c := range cat {
		kinds[c.Name] = c.Kind
		spines[c.Name] = c.Spine
		if c.Kind == string(vocab.KindVocabulary) {
			fields[c.Name] = c.Fields
		}
	}
	unread := func(name string) *unreadFile {
		switch {
		case name == vocab.Reserved:
			return &unreadFile{Name: name, Kind: "vpic"}
		case kinds[name] == string(vocab.KindSpine):
			return &unreadFile{Name: name, Kind: "spine"}
		}
		return &unreadFile{Name: name}
	}
	yard := &laneSpec{ID: yardLane, Name: "Your yard", Kind: "The stock you already have"}
	for _, row := range laneParts {
		if name := input.req.Vocabularies[row]; name != "" && len(fields[name]) == 1 {
			yard.Parts = append(yard.Parts, laneVocab{Name: name, Fields: fields[name], Row: row, Spine: spines[name]})
		}
	}
	if len(yard.Parts) == 0 {
		yard.UnreadParts = &unreadFile{}
	}
	if name := input.req.Vocabularies["vehicle"]; fields[name] != nil {
		yard.Vehicles = &laneVocab{Name: name, Fields: fields[name]}
	}
	specs := []*laneSpec{yard}
	for _, p := range profiles {
		kind, invented := partnerKind(p.Note)
		s := &laneSpec{ID: p.Name, Name: p.Name, Kind: kind, Profile: true, Invented: invented}
		if f := fields[p.Vocabularies.Parts.Name]; f != nil {
			s.Parts = []laneVocab{{Name: p.Vocabularies.Parts.Name, Fields: f, Spine: spines[p.Vocabularies.Parts.Name]}}
		} else {
			s.UnreadParts = unread(p.Vocabularies.Parts.Name)
		}
		if f := fields[p.Vocabularies.Vehicles.Name]; f != nil {
			s.Vehicles = &laneVocab{Name: p.Vocabularies.Vehicles.Name, Fields: f}
		} else {
			s.UnreadVehicles = unread(p.Vocabularies.Vehicles.Name)
		}
		specs = append(specs, s)
	}
	return specs, nil
}

// standIn is the real-world kind of partner a partner's lists make it,
// which an invented one stands in for (#500): one naming its parts by
// interchange number, an interchange-numbered network; one naming its
// vehicles by an id of its own, an ACES-style catalog; one naming them by
// make and model, a year/make/model marketplace. "" when its lists say
// none of these.
func standIn(s *laneSpec) string {
	switch {
	case slices.ContainsFunc(s.Parts, func(v laneVocab) bool { return slices.Contains(v.Fields, "interchange") }):
		return "an interchange-numbered network"
	case s.Vehicles == nil:
		return ""
	case len(s.Vehicles.Fields) == 1 && strings.HasSuffix(s.Vehicles.Fields[0], "_id"):
		return "an ACES-style catalog"
	case slices.Contains(s.Vehicles.Fields, "make") && slices.Contains(s.Vehicles.Fields, "model"):
		return "a year/make/model marketplace"
	}
	return ""
}

// defaultOrder is the yard, then the lanes that share a vocabulary with
// it, so the part travels furthest before it changes language, then the
// lanes that write their part on the yard's spine, so the chain never
// breaks on a spine no list bridges, then the rest, each by name.
func defaultOrder(specs []*laneSpec) []string {
	yard := specs[0]
	rest := slices.Clone(specs[1:])
	slices.SortStableFunc(rest, func(a, b *laneSpec) int {
		return cmp.Or(cmp.Compare(spineTier(yard, a), spineTier(yard, b)), strings.Compare(a.ID, b.ID))
	})
	out := []string{yard.ID}
	for _, s := range rest {
		out = append(out, s.ID)
	}
	return out
}

// spineTier is 0 for a lane sharing a vocabulary with the yard, 1 for one
// writing its part on the yard's spine, 2 for one on no spine of the yard's.
func spineTier(yard, s *laneSpec) int {
	switch {
	case slices.ContainsFunc(s.Parts, func(v laneVocab) bool {
		return slices.ContainsFunc(yard.Parts, func(y laneVocab) bool { return y.Name == v.Name })
	}):
		return 0
	case slices.ContainsFunc(s.partSpines(), func(sp string) bool { return slices.Contains(yard.partSpines(), sp) }):
		return 1
	}
	return 2
}

// defaultLanes is the chain shown when none is named: the yard's lane and
// up to defaultPartners partners of the default order on the yard's spine,
// never one from another spine; with none on it, the first defaultPartners.
func defaultLanes(specs []*laneSpec) []string {
	d := defaultOrder(specs)
	out := []string{d[0]}
	for _, id := range d[1:] {
		i := slices.IndexFunc(specs, func(l *laneSpec) bool { return l.ID == id })
		if len(out) <= defaultPartners && spineTier(specs[0], specs[i]) < 2 {
			out = append(out, id)
		}
	}
	if len(out) == 1 {
		return d[:min(len(d), 1+defaultPartners)]
	}
	return out
}

// laneAdd is a partner with no lane: the button that adds one.
type laneAdd struct {
	ID, Name, Kind string
}

// laneOrder is the lanes shown: the yard's first, then the partners s
// names, in its order, unknown and repeated names dropped; for an s that
// names none, defaultLanes. The yard's lane is the one every other reads,
// so it stands first wherever s puts it.
func laneOrder(s string, specs []*laneSpec) []string {
	out := []string{yardLane}
	named := false
	for id := range strings.SplitSeq(s, ",") {
		id = strings.TrimSpace(id)
		if !slices.ContainsFunc(specs, func(l *laneSpec) bool { return l.ID == id }) {
			continue
		}
		named = true
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	if !named {
		return defaultLanes(specs)
	}
	return out
}

// pickedUp are the lanes of pickup, a comma-separated list, that order
// shows from the third place on: where the lane before is a partner's.
func pickedUp(pickup string, order []string) map[string]bool {
	out := map[string]bool{}
	for id := range strings.SplitSeq(pickup, ",") {
		if i := slices.Index(order, strings.TrimSpace(id)); i >= 2 {
			out[order[i]] = true
		}
	}
	return out
}

// allOrder is shown, then every lane it leaves out, in the default order.
func allOrder(shown []string, specs []*laneSpec) []string {
	out := slices.Clone(shown)
	for _, id := range defaultOrder(specs) {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// dropped is order without the partner's lane id; ok is false for an id
// that names no partner's lane shown. The yard's lane stays.
func dropped(order []string, id string) ([]string, bool) {
	i := slices.Index(order, id)
	if i < 0 || id == yardLane {
		return order, false
	}
	return slices.Delete(slices.Clone(order), i, i+1), true
}

// added is order with the lane id last; ok is false for an id that names
// no lane or a lane shown already, which stays where it is, so nothing is
// said to have changed.
func added(order []string, id string, specs map[string]*laneSpec) ([]string, bool) {
	if specs[id] == nil || slices.Contains(order, id) {
		return order, false
	}
	return append(slices.Clone(order), id), true
}

// moved is order with the move m applied (<lane>:left, :right or :<index
// from 0>); ok is false for a move that names no partner's lane or no
// place. The yard's lane stays first.
func moved(order []string, m string) ([]string, string, bool) {
	id, where, found := strings.Cut(m, ":")
	i := slices.Index(order, id)
	if !found || i < 1 {
		return order, "", false
	}
	to := i
	switch where {
	case "left":
		to = i - 1
	case "right":
		to = i + 1
	default:
		n, err := strconv.Atoi(where)
		if err != nil {
			return order, "", false
		}
		to = n
	}
	to = max(1, min(to, len(order)-1))
	out := slices.Delete(slices.Clone(order), i, i+1)
	out = slices.Insert(out, to, id)
	return out, id, true
}

// hasFields reports whether q names the yard lane's fields.
func hasFields(q url.Values) bool {
	for k := range q {
		if strings.HasPrefix(k, fieldPrefix) {
			return true
		}
	}
	return false
}

// sourceOf is what the yard's lane s holds when q's fields are its own.
func sourceOf(q url.Values, s *laneSpec) laneHeld {
	get := func(k string) string { return strings.TrimSpace(q.Get(fieldPrefix + k)) }
	hd := laneHeld{facts: map[string]string{}, vin: strings.ToUpper(get("vin")), year: get("year")}
	for _, v := range s.Parts {
		if x := get(v.Row); x != "" {
			hd.parts = append(hd.parts, heldEntry{Vocab: v.Name, Entry: map[string]string{v.Fields[0]: x}})
		}
	}
	// A part code or interchange number in no vocabulary is a fact, which
	// the lane draws in its own input.
	for _, row := range laneParts {
		if x := get(row); x != "" && !slices.ContainsFunc(s.Parts, func(v laneVocab) bool { return v.Row == row }) {
			hd.facts[row] = x
		}
	}
	if v := s.Vehicles; v != nil {
		e := map[string]string{}
		for _, f := range v.Fields {
			if x := get(f); x != "" {
				e[f] = x
			}
		}
		if len(e) > 0 {
			hd.vehicle = &heldEntry{Vocab: v.Name, Entry: e}
		}
	}
	for _, f := range laneFacts {
		if x := get(f); x != "" {
			hd.facts[f] = x
		}
	}
	return hd
}

// fieldsOf are hd's fields, the yard's lane s's, as the form names them.
func fieldsOf(hd laneHeld, s *laneSpec) url.Values {
	q := url.Values{}
	for _, v := range s.Parts {
		if e := hd.part(v.Name); e != nil {
			q.Set(fieldPrefix+v.Row, e.Entry[v.Fields[0]])
		}
	}
	if s.Vehicles != nil && hd.vehicle != nil && hd.vehicle.Vocab == s.Vehicles.Name {
		for _, f := range s.Vehicles.Fields {
			q.Set(fieldPrefix+f, hd.vehicle.Entry[f])
		}
	}
	for k, v := range map[string]string{"vin": hd.vin, "year": hd.year} {
		if v != "" {
			q.Set(fieldPrefix+k, v)
		}
	}
	for k, v := range hd.facts {
		q.Set(fieldPrefix+k, v)
	}
	return q
}

// rowFields are the row's fields as yard lane s holds them: its vehicle
// as its vehicle vocabulary's fields.
func rowFields(f map[string]string, s *laneSpec) url.Values {
	q := url.Values{}
	for k, v := range f {
		switch {
		case v == "":
		case k == "vehicle" && s.Vehicles != nil && len(s.Vehicles.Fields) == 1:
			q.Set(fieldPrefix+s.Vehicles.Fields[0], v)
		case k == "vehicle" && s.Vehicles == nil:
			// The lane reads no vehicle vocabulary: the VIN names it.
		case k == "vehicle":
			if e, err := url.ParseQuery(v); err == nil {
				for _, field := range s.Vehicles.Fields {
					if x := e.Get(field); x != "" {
						q.Set(fieldPrefix+field, x)
					}
				}
			}
		default:
			q.Set(fieldPrefix+k, v)
		}
	}
	return q
}

// newLanes is the lanes section of the landing q asks: its chain, from
// q's fields, else from row (nil: none) in the yard's words. A move
// answers with loc, the moved chain's URL, instead.
func (h *Handler) newLanes(r *http.Request, q url.Values, input *landingInput, profiles []contract.AcceptanceProfile, row *contract.AcceptanceRowResult, base string) (lv *lanesView, loc string, err error) {
	list, err := h.laneSpecs(input, profiles)
	if err != nil {
		return nil, "", err
	}
	c := &laneChain{specs: map[string]*laneSpec{}, picks: url.Values{}, filters: url.Values{}, interchange: input.req.Vocabularies["interchange"], as: input.asRows, origin: requestOrigin(r)}
	for _, s := range list {
		c.specs[s.ID] = s
	}
	for k, v := range q {
		if len(v) == 0 || strings.TrimSpace(v[0]) == "" {
			continue
		}
		switch {
		case strings.HasPrefix(k, pickPrefix):
			c.picks.Set(k, v[0])
		case strings.HasPrefix(k, filterPrefix):
			c.filters.Set(k, strings.TrimSpace(v[0]))
		}
	}
	c.order = laneOrder(q.Get(lanesParam), list)
	c.pickup = pickedUp(q.Get(pickupParam), c.order)

	// A link that names the part opens on it, though none of a partner's
	// words in it read in the yard's.
	typed := hasFields(q)
	c.keptRow = -1
	if input.stock() {
		if st := h.kept.get(input.query.Encode()); st != nil && st.verdicts != nil {
			c.kept = st
			switch {
			case typed:
				if at, ok := st.byFields[fieldsKey(q)]; ok {
					c.keptRow = int(at)
				}
			case row != nil && row.Source == input.query.Get("source") && row.Row < len(st.all):
				c.keptRow = row.Row
			}
		}
	}
	var notice string
	if typed {
		q, notice = h.yardWords(q, c)
	}
	var src laneHeld
	switch {
	case typed:
		src = sourceOf(q, c.specs[yardLane])
	case row != nil:
		fields, long := carried(row.Fields)
		src = sourceOf(rowFields(fields, c.specs[yardLane]), c.specs[yardLane])
		src.long = long
	default:
		src = laneHeld{facts: map[string]string{}}
	}

	// A move, a pick-up toggled, a lane removed or a lane added answers
	// with the changed chain's URL, which says what changed.
	order := c.order
	var id, said string
	var ok bool
	switch {
	case q.Get(moveParam) != "":
		order, id, ok = moved(c.order, q.Get(moveParam))
		said = "moved"
	case q.Get(linkParam) != "":
		id = q.Get(linkParam)
		if ok = slices.Index(c.order, id) >= 2; ok {
			c.pickup[id] = !c.pickup[id]
		}
		said = "linked"
	case q.Get(dropParam) != "":
		id = q.Get(dropParam)
		order, ok = dropped(c.order, id)
		said = "dropped"
	case q.Get(addParam) != "":
		id = q.Get(addParam)
		order, ok = added(c.order, id, c.specs)
		said = "added"
	}
	if said != "" {
		if !ok {
			id = ""
		}
		c.order = order
		u := c.query(input, src)
		u.Set(said, id)
		return nil, base + "?" + u.Encode() + "#part", nil
	}

	runs, err := h.runLanes(r.Context(), c, src)
	if err != nil {
		return nil, "", err
	}
	all := allOrder(c.order, list)
	lv = &lanesView{Noun: input.Rows, Action: homePath + "#part", Href: homePath + "?" + c.query(input, src).Encode(), Order: strings.Join(c.order, ","), All: strings.Join(all, ",")}
	for _, id := range all[len(c.order):] {
		s := c.specs[id]
		lv.Add = append(lv.Add, laneAdd{ID: s.ID, Name: s.Name, Kind: s.Kind})
	}
	for k, v := range input.query {
		lv.Hidden = append(lv.Hidden, hiddenField{k, v[0]})
	}
	for _, k := range []string{vehicleMakeParam, vehiclePageParam} {
		if v := q.Get(k); v != "" {
			lv.Hidden = append(lv.Hidden, hiddenField{k, v})
		}
	}
	lv.Hidden = append(lv.Hidden, hiddenField{lanesParam, strings.Join(c.order, ",")})
	if p := c.pickupList(); p != "" {
		lv.Hidden = append(lv.Hidden, hiddenField{pickupParam, p})
	}
	// A lane says its partner is invented only when invented and real
	// partners mix: else the intro says it, once.
	isInvented := func(s *laneSpec) bool { return s.Profile && s.Invented }
	isReal := func(s *laneSpec) bool { return s.Profile && !s.Invented }
	mixed := slices.ContainsFunc(list, isInvented) && slices.ContainsFunc(list, isReal)
	for i := range runs {
		v := runs[i].view
		v.Invented = v.Invented && mixed
		v.Noun = input.Rows
		lv.Lanes = append(lv.Lanes, v)
	}
	lv.Lanes[0].Notice = notice
	if id := q.Get("dropped"); c.specs[id] != nil && !slices.Contains(c.order, id) {
		n := len(c.order) - 1
		lv.Status = fmt.Sprintf("%s is removed: %d partner lanes show, %d to add.", c.specs[id].Name, n, len(lv.Add))
	}
	if id := cmp.Or(q.Get("moved"), q.Get("added"), q.Get("linked")); id != "" {
		if i := slices.Index(c.order, id); i > 0 {
			s := c.specs[id]
			lv.Status = fmt.Sprintf("%s is lane %d of %d, reading %s.", s.Name, i+1, len(c.order), runs[i].view.Reads)
			switch id {
			case q.Get("added"):
				lv.Status = fmt.Sprintf("%s is added: lane %d of %d, reading %s.", s.Name, i+1, len(c.order), runs[i].view.Reads)
			case q.Get("linked"):
				lv.Status = s.Name + " reads " + runs[i].view.Reads + "."
			}
		}
	}
	return lv, "", nil
}

// yardWords is q with the part an old link gave in the words of the
// partner it put first, before the yard's lane stood first (#487), in
// the yard's words: each of that partner's names the yard's lists hold
// one entry for, translated, the rest dropped. notice says, when a name
// could not be carried, that the link named the part in the partner's
// words; "" when nothing was lost.
func (h *Handler) yardWords(q url.Values, c *laneChain) (url.Values, string) {
	var first *laneSpec
	for id := range strings.SplitSeq(q.Get(lanesParam), ",") {
		if s := c.specs[strings.TrimSpace(id)]; s != nil {
			first = s
			break
		}
	}
	if first == nil || first.ID == yardLane {
		return q, ""
	}
	yard := c.specs[yardLane]
	// The yard's own fields: a partner's field of the same name is read
	// as the yard's.
	own := map[string]bool{"vin": true, "year": true}
	for _, f := range append(slices.Clone(laneFacts), laneParts...) {
		own[f] = true
	}
	if yard.Vehicles != nil {
		for _, f := range yard.Vehicles.Fields {
			own[f] = true
		}
	}
	out := maps.Clone(q)
	lost := false
	// take is the partner's entry of v in the link, its fields of the
	// yard's dropped from out; ok is false for none.
	take := func(v laneVocab) (map[string]string, bool) {
		e := map[string]string{}
		theirs := false
		for _, f := range v.Fields {
			if own[f] {
				continue
			}
			theirs = true
			if x := strings.TrimSpace(q.Get(fieldPrefix + f)); x != "" {
				e[f] = x
			}
			out.Del(fieldPrefix + f)
		}
		if !theirs || len(e) == 0 {
			return nil, false
		}
		if len(e) != len(v.Fields) {
			lost = true
			return nil, false
		}
		return e, true
	}
	// one is the yard's entry of vocabulary to for the partner's entry e
	// of from, when the translation reaches exactly one.
	one := func(from string, e map[string]string, to string, year string) map[string]string {
		qq := entryQuery(from, e, to)
		if year != "" {
			qq.Set("model_year", year)
		}
		tr, words := h.laneTranslate(qq)
		if words != "" || tr.From.Status != contract.FromMapped || len(tr.To) == 0 || len(tr.To[0].Entries) != 1 {
			return nil
		}
		return tr.To[0].Entries[0].Entry
	}
	for _, v := range first.Parts {
		e, ok := take(v)
		if !ok {
			continue
		}
		carried := false
		for _, y := range yard.Parts {
			if out.Get(fieldPrefix+y.Row) != "" || v.Spine != "" && y.Spine != "" && v.Spine != y.Spine {
				continue
			}
			if got := one(v.Name, e, y.Name, ""); got != nil {
				out.Set(fieldPrefix+y.Row, got[y.Fields[0]])
				carried = true
			}
		}
		lost = lost || !carried
	}
	if v := first.Vehicles; v != nil {
		if e, ok := take(*v); ok && q.Get(fieldPrefix+"vin") == "" {
			// A VIN names the vehicle; without one the yard's words must.
			var got map[string]string
			if yard.Vehicles != nil {
				got = one(v.Name, e, yard.Vehicles.Name, q.Get(fieldPrefix+"year"))
			}
			for f, x := range got {
				out.Set(fieldPrefix+f, x)
			}
			lost = lost || got == nil
		}
	}
	if !lost {
		return out, ""
	}
	return out, "This link named the part in " + first.Name + "’s words, and not all of it reads in your yard’s: enter the rest in your yard’s lane."
}

// pickupList is the lanes picked up, in the order's, comma-separated:
// those from the third place on.
func (c *laneChain) pickupList() string {
	var out []string
	for i, id := range c.order {
		if i >= 2 && c.pickup[id] {
			out = append(out, id)
		}
	}
	return strings.Join(out, ",")
}

// query is the chain's own query: the inventory, the order, the lanes
// picked up, the yard's fields and the choices made.
func (c *laneChain) query(input *landingInput, src laneHeld) url.Values {
	u := url.Values{}
	for k, v := range input.query {
		u[k] = v
	}
	u.Set(lanesParam, strings.Join(c.order, ","))
	if p := c.pickupList(); p != "" {
		u.Set(pickupParam, p)
	}
	for k, v := range fieldsOf(src, c.specs[yardLane]) {
		u[k] = v
	}
	for k, v := range c.picks {
		u[k] = v
	}
	for k, v := range c.filters {
		u[k] = v
	}
	return u
}

// runLanes runs c's lanes from src, the yard's: each partner's lane reads
// the yard's, or the lane before it once picked up.
func (h *Handler) runLanes(ctx context.Context, c *laneChain, src laneHeld) ([]laneRun, error) {
	c.waiting = len(src.parts) == 0 && src.vin == "" && src.vehicle == nil && src.year == "" && len(src.facts) == 0
	runs := make([]laneRun, 0, len(c.order))
	for i, id := range c.order {
		s := c.specs[id]
		var run laneRun
		var err error
		from := 0
		if i >= 2 && c.pickup[id] {
			from = i - 1
		}
		if i == 0 {
			run, err = h.sourceLane(c, s, src)
		} else {
			run, err = h.lane(ctx, c, s, &runs[from])
		}
		if err != nil {
			return nil, err
		}
		if i > 0 {
			run.row, run.vocabs, run.picked = c.rowOf(&run)
		}
		if i >= 2 {
			before := runs[i-1].spec.Name
			run.view.Link = &linkView{Before: before, On: from > 0, Label: s.Name + " reads " + before}
			run.view.PickedUp = from > 0
		}
		v := &run.view
		v.ID, v.Name, v.Kind, v.Profile, v.Invented = s.ID, s.Name, s.Kind, s.Profile, s.Invented
		v.DOMID = "lane" + strconv.Itoa(i)
		v.Index, v.Of, v.First, v.Last = i+1, len(c.order), i == 0, i == len(c.order)-1
		// The yard's lane stays first: the first partner's lane moves
		// only later.
		v.Earlier, v.Later = "Move "+s.Name+" earlier", "Move "+s.Name+" later"
		if i > 1 {
			v.Earlier = "Move " + s.Name + " before " + c.specs[c.order[i-1]].Name
		}
		if i < len(c.order)-1 {
			v.Later = "Move " + s.Name + " after " + c.specs[c.order[i+1]].Name
		}
		v.API.ID = "api-" + v.DOMID
		if i > 0 {
			v.How = connection(v, runs[from].spec.Name, runs[0].spec.Name)
		}
		runs = append(runs, run)
	}
	return runs, nil
}

// sourceLane is the yard's lane: its fields to type or paste into, each
// with what it reads as.
func (h *Handler) sourceLane(c *laneChain, s *laneSpec, src laneHeld) (laneRun, error) {
	run := laneRun{spec: s, out: src}
	// Its row is the part as typed, before a VIN's decode gives a year.
	run.row, run.vocabs, _ = c.rowOf(&run)
	v := &run.view
	v.Source, v.DOMID = true, "lane0"
	v.API = laneAPI{Title: "Where " + s.Name + "'s values come from", Lede: "The yard's lane holds the part as you typed or pasted it, the row every partner's lane reads. What each value reads as is one translation to the spine, a GET each."}
	input := func(field, label, value string) *laneInput {
		in := laneInput{ID: v.DOMID + "-" + field, Name: fieldPrefix + field, Label: label, Value: value, Code: isCode(field)}
		if field == "year" {
			in.Mode = "numeric"
		}
		v.Inputs = append(v.Inputs, in)
		return &v.Inputs[len(v.Inputs)-1]
	}
	spineName := func(in *laneInput, q url.Values, what string) {
		tr, words := h.laneTranslate(q)
		switch {
		case words != "":
			in.Hint = words
		case tr.From.Status != contract.FromMapped:
			in.Hint = "Not in " + q.Get("from.vocabulary")
		default:
			in.Hint = "Reads as " + spineNames(tr)
		}
		v.API.Steps = append(v.API.Steps, translateStep(c.origin, "What its "+what+" reads as: GET /v1/translate", q, ".spine[] | {name, id, model, make}"))
	}
	// Every part field has its input: one the inventory reads through no
	// vocabulary is held as it was typed, a fact, so the lane still shows
	// it and its form still carries it.
	for _, row := range laneParts {
		i := slices.IndexFunc(s.Parts, func(v laneVocab) bool { return v.Row == row })
		if i < 0 {
			in := input(row, fieldLabel(row), src.facts[row])
			if in.Value != "" {
				in.Hint = "Read as written: no vocabulary is chosen for " + strings.ToLower(fieldLabel(row)) + "s"
			}
			continue
		}
		voc := s.Parts[i]
		e := src.part(voc.Name)
		val := ""
		if e != nil {
			val = e.Entry[voc.Fields[0]]
		}
		in := input(voc.Row, fieldLabel(voc.Row), val)
		if val != "" {
			spineName(in, entryQuery(voc.Name, e.Entry, ""), strings.ToLower(fieldLabel(voc.Row)))
		}
	}
	input("oe_number", fieldLabel("oe_number"), src.facts["oe_number"])
	vin := input("vin", fieldLabel("vin"), src.vin)
	vin.Wide = true
	if src.vin != "" {
		q := url.Values{"from.vin": {src.vin}}
		tr, words := h.laneTranslate(q)
		switch {
		case words != "":
			vin.Hint = words
		case tr.Vehicle != nil:
			vin.Hint = "Decodes to " + vinName(tr)
			if vinName(tr) == "" {
				vin.Hint = "Names no vehicle: its decode gives no make or model"
			}
			if y := tr.Vehicle.ModelYear; run.out.year == "" && y.Valid {
				run.out.year = strconv.Itoa(int(y.V))
			}
		}
		v.API.Steps = append(v.API.Steps, translateStep(c.origin, "The vehicle its VIN decodes to: GET /v1/translate", q, "{vehicle, spine: [.spine[] | {name, make, model}]}"))
	}
	input("year", "Year", src.year)
	if voc := s.Vehicles; voc != nil {
		for _, f := range voc.Fields {
			val := ""
			if src.vehicle != nil {
				val = src.vehicle.Entry[f]
			}
			input(f, vocabFieldLabel(f), val)
		}
		if e := src.vehicle; e != nil && len(e.Entry) == len(voc.Fields) {
			q := entryQuery(voc.Name, e.Entry, "")
			if src.year != "" {
				q.Set("model_year", src.year)
			}
			spineName(&v.Inputs[len(v.Inputs)-1], q, "vehicle")
		}
	}
	var facts []string
	for _, f := range laneFacts {
		x := src.facts[f]
		if x == "" || f == "oe_number" {
			continue
		}
		v.Hidden = append(v.Hidden, hiddenField{fieldPrefix + f, x})
		if f == "price" {
			if d, err := contract.AcceptancePrice(x); err == nil {
				x = wholeMoney(d)
			}
		}
		facts = append(facts, fieldLabel(f)+" "+x)
	}
	for _, l := range src.long {
		facts = append(facts, l+" too long to carry")
	}
	v.Facts = strings.Join(facts, " · ")
	return run, nil
}

// lane is partner lane s reading left: the yard's lane, or the lane
// before it once picked up. Its names are translated from left's, and its
// readiness is left's row judged against its profile: for the yard's, the
// row its card and the API judge, so the verdict is theirs.
func (h *Handler) lane(ctx context.Context, c *laneChain, s *laneSpec, left *laneRun) (laneRun, error) {
	in := left.out
	yard := left.spec.ID == yardLane
	run := laneRun{spec: s, out: laneHeld{facts: map[string]string{}}, waits: map[string]bool{}, gaps: map[string]bool{}}
	v := &run.view
	v.Reads = left.spec.Name
	v.API = laneAPI{Title: "Where " + s.Name + "'s values come from", Lede: "This lane reads the yard's, as " + s.Name + "'s card and the API do: each name is a translation of the yard's, and its readiness is the yard's fields judged against " + s.Name + "'s profile."}
	if !yard {
		v.API.Lede = "This lane is picked up from the lane before it, " + left.spec.Name + ": each name is a translation of that lane's, and its readiness is what reached it judged against " + s.Name + "'s profile, which its card does not count."
	}

	// Its part, in each part vocabulary it speaks.
	for _, t := range s.Parts {
		// Only a part on t's own spine translates into it: a request
		// across spines is refused (ADR 0010), so none is sent.
		var froms []fromName
		var across []string
		for _, e := range in.parts {
			sp := left.spec.partSpine(e.Vocab)
			if t.Spine != "" && sp != "" && sp != t.Spine {
				if !slices.Contains(across, sp) {
					across = append(across, sp)
				}
				continue
			}
			froms = append(froms, fromName{q: entryQuery(e.Vocab, e.Entry, t.Name), what: c.entryWords(left.spec, e), picked: e.Picked})
		}
		slot, got, isOpen, steps := h.slot(c, s, left.spec.Name, t, "part", in.part(t.Name), froms)
		if slot.Gap != "" && len(froms) == 0 && len(across) > 0 {
			slot.Why = left.spec.Name + " writes it on " + strings.Join(across, " and ") + "; " + t.Name + " maps onto " + t.Spine + ", and no list bridges them"
		}
		if slot.Gap != "" {
			slot.Why = cmp.Or(slot.Why, whyGap(left, "part"))
		}
		slot.field = "part_code"
		if t.Name == c.interchange {
			slot.field = "interchange"
		}
		v.Slots = append(v.Slots, slot)
		v.API.Steps = append(v.API.Steps, steps...)
		if got != nil {
			run.out.parts = append(run.out.parts, *got)
		}
		if isOpen {
			run.waits["part"] = true
		}
	}

	partAt := -1
	if s.UnreadParts != nil {
		slot := unreadSlot(s, s.UnreadParts, "part")
		if len(in.parts) == 0 && s.UnreadParts.Name != "" {
			// Nothing reached it: say why, not what its list lacks.
			slot.Gap, slot.Why = "Not reached", whyGap(left, "part")
		}
		v.Slots = append(v.Slots, slot)
		partAt = len(v.Slots) - 1
	}
	run.gaps["part"] = s.UnreadParts == nil && len(run.out.parts) == 0 && !run.waits["part"]

	// Its vehicle: from the VIN, which wins, else the vehicle read, in
	// its year when one is known.
	run.out.vin, run.out.year = in.vin, in.year
	if s.Vehicles != nil {
		var froms []fromName
		var carried *heldEntry
		switch {
		case in.vin != "":
			froms = []fromName{{q: url.Values{"from.vin": {in.vin}, "to": {s.Vehicles.Name}}, what: "VIN " + in.vin}}
		case in.vehicle != nil && in.vehicle.Vocab == s.Vehicles.Name:
			carried = in.vehicle
		case in.vehicle != nil:
			q := entryQuery(in.vehicle.Vocab, in.vehicle.Entry, s.Vehicles.Name)
			what := c.entryWords(left.spec, *in.vehicle)
			if in.year != "" {
				q.Set("model_year", in.year)
				what = in.year + " " + what
			}
			froms = []fromName{{q: q, what: what, picked: in.vehicle.Picked}}
		}
		slot, got, isOpen, steps := h.slot(c, s, left.spec.Name, *s.Vehicles, "vehicle", carried, froms)
		if slot.Gap != "" {
			slot.Why = cmp.Or(slot.Why, whyGap(left, "vehicle"))
			run.gaps["vehicle"] = true
		}
		slot.field = "vehicle"
		v.Slots = append(v.Slots, slot)
		v.API.Steps = append(v.API.Steps, steps...)
		run.out.vehicle = got
		if got != nil && run.out.year == "" {
			run.out.year = got.Year
		}
		if isOpen {
			run.waits["vehicle"] = true
		}
	}
	vehicleAt := -1
	if s.UnreadVehicles != nil {
		v.Slots = append(v.Slots, unreadSlot(s, s.UnreadVehicles, "vehicle"))
		vehicleAt = len(v.Slots) - 1
	}
	if run.out.year != "" {
		year := slotView{Kind: "year", Label: "Year", Value: run.out.year, Same: true}
		if in.year == "" {
			year.Same, year.From = false, "From its vehicle's one year"
		}
		v.Slots = append(v.Slots, year)
	}

	if c.waiting {
		// Nothing typed yet: there is no part to judge, so no rule holds
		// one back.
		v.State, v.StateText = "maybe", "Waiting for a part"
		maps.Copy(run.out.facts, in.facts)
		return run, nil
	}

	// Its readiness: the row it reads, judged against its profile.
	row, vocabs := left.row, left.vocabs
	v.OnPick = left.picked
	req := c.as(contract.AcceptanceRequest{Rows: []contract.AcceptanceRow{{Fields: row}}, Profiles: []string{s.ID}, Vocabularies: vocabs, Limit: contract.Value(int32(1))})
	if len(vocabs) == 0 {
		req.Vocabularies = nil
	}
	body, err := acceptanceJSON(req)
	if err != nil {
		return run, err
	}
	step := apiStep{Title: "Is it ready for " + s.Name + ": POST /v1/acceptance", Note: "The yard's fields as one row, judged against " + s.Name + "'s profile alone: the row " + s.Name + "'s card counts, with the same verdict."}
	if !yard {
		step.Note = "The fields of the lane before it, " + left.spec.Name + ", its names in that lane's words (a VIN, when one rides along, wins), as one row judged against " + s.Name + "'s profile alone."
	}
	step.Curl, step.MCP = postCommands(c.origin, "/v1/acceptance", "acceptance", body, ".rows[0].verdicts[0] | {verdict, reasons: [.reasons[] | {reason, field}], undecided: [.undecided[] | {reason, field, why}], not_carried}")
	if step.Body, err = indentText(body); err != nil {
		return run, err
	}
	step.Figures = []figure{{"Ready or not", ".rows[0].verdicts[0].verdict"}, {"What it needs", ".rows[0].verdicts[0].reasons[].field, .rows[0].verdicts[0].undecided[].field"}, {"Sent without", ".rows[0].verdicts[0].not_carried"}}
	// A stock row's own fields, the yard's as its lanes' link sends them,
	// are judged as its score judged them: the verdict the score kept,
	// which its card counts. The request beside it sends them again.
	var verdict contract.AcceptanceVerdict
	if j := c.keptAt(s.ID); yard && !left.picked && j >= 0 {
		verdict = c.kept.verdict(c.keptRow, j)
		if c.kept.selfNamed[c.keptRow] {
			step.Note += " " + selfNamedNote
		}
	} else {
		a, err := h.p.Acceptance(ctx, req)
		if err != nil {
			v.API.Steps = append(v.API.Steps, step)
			_, words, fault := refusal(err)
			if fault != nil {
				return run, fault
			}
			v.Problem = words
			// A slot on a spine or vPIC waits on that acceptance: the
			// refusal is why it holds nothing.
			if partAt >= 0 && s.UnreadParts.Kind != "" {
				v.Slots[partAt].Gap, v.Slots[partAt].Why = "Not read", words
			}
			if vehicleAt >= 0 && s.UnreadVehicles.Kind != "" {
				v.Slots[vehicleAt].Gap, v.Slots[vehicleAt].Why = "Not read", words
			}
			return run, nil
		}
		if len(a.Rows) != 1 || len(a.Rows[0].Verdicts) != 1 {
			return run, fmt.Errorf("acceptance of one row against %s answered %d rows", s.ID, len(a.Rows))
		}
		verdict = a.Rows[0].Verdicts[0]
	}
	// Each rule's reason code is the request's to show, never the lane's.
	for i, hit := range verdict.Reasons {
		step.Figures = append(step.Figures, figure{"After a fix: " + hit.Reason, fmt.Sprintf(".rows[0].verdicts[0].reasons[%d].reason", i)})
	}
	for i, hit := range verdict.Undecided {
		step.Figures = append(step.Figures, figure{"Can’t tell yet: " + hit.Reason, fmt.Sprintf(".rows[0].verdicts[0].undecided[%d].reason", i)})
	}
	v.API.Steps = append(v.API.Steps, step)
	// A file not loaded here names nothing: only a spine or vPIC fills.
	if partAt >= 0 && s.UnreadParts.Kind != "" {
		v.Slots[partAt].named(verdict.Part, s.UnreadParts.Name)
	}
	if vehicleAt >= 0 && s.UnreadVehicles.Kind != "" {
		v.Slots[vehicleAt].named(verdict.Vehicle, s.UnreadVehicles.words())
	}
	// Each rule leads with the field it needs, in this lane's words; a
	// rule that waits on a decode needs the VIN.
	need := func(field string) string {
		switch {
		case field == "part_code" && len(s.Parts) > 0:
			return s.Parts[0].label()
		case field == "vehicle" && s.Vehicles != nil:
			return "Vehicle"
		}
		return fieldLabel(field)
	}
	// In a lane picked up, a field the lane before never handed on, or a
	// name that waits on its pick, is no fix of the yard's: the rule says
	// what stopped it there, never the fix for a yard that has it.
	upstream := func(r *laneRule, field string) {
		if yard {
			return
		}
		// Only a name waits on a pick: a part's part code or interchange
		// number, a vehicle's entry; a grade, a price or a position never.
		subject := ""
		switch field {
		case "part_code", "interchange":
			subject = "part"
		case "vehicle":
			subject = "vehicle"
		}
		switch by, lost := left.lost[field]; {
		case lost:
			r.ruleWords = ruleWords{Fix: by + " sends no " + strings.ToLower(fieldLabel(field)) + ", so the yard’s never reaches " + s.Name + "."}
		case subject != "" && row[field] == "" && left.waits[subject]:
			r.ruleWords = ruleWords{Fix: "Waits on a pick in " + left.spec.Name + "."}
		}
	}
	for _, hit := range verdict.Reasons {
		r := laneRule{ruleWords: dropWords(hit.Reason, hit.Field, hit.Fix), Need: need(hit.Field)}
		upstream(&r, hit.Field)
		v.Rules = append(v.Rules, r)
	}
	for _, hit := range undecidedShown(verdict) {
		r := laneRule{ruleWords: undecidedWords(hit.Reason, hit.Fix, hit.Why, hit.Field), Need: need(hit.Field), Unknown: true}
		if f, _ := emptyField(hit); f == "vin" {
			r.Need = fieldLabel("vin")
		}
		upstream(&r, hit.Field)
		v.Rules = append(v.Rules, r)
	}
	v.State, v.StateText = verdictState(verdict.Verdict)
	// What a pick can do: never confirmed, it changes no verdict, so say
	// whether the part's own record naming it would, or why none can.
	if verdict.Verdict != contract.VerdictAccepted {
		for i := range v.Slots {
			if err := h.choiceNote(ctx, c, s, &v.Slots[i], row, vocabs); err != nil {
				return run, err
			}
		}
	}
	var without []string
	for k, x := range in.facts {
		if !slices.Contains(verdict.NotCarried, k) {
			run.out.facts[k] = x
		}
	}
	run.lost = map[string]string{}
	if !yard {
		maps.Copy(run.lost, left.lost)
	}
	for _, f := range verdict.NotCarried {
		run.lost[f] = s.Name
	}
	// Each field it drops says what it drops: the value the row it reads
	// holds, "Position (right)", so no fitment the yard has goes silently.
	for _, f := range verdict.NotCarried {
		x := row[f]
		if d, err := contract.AcceptancePrice(x); f == "price" && err == nil {
			x = wholeMoney(d)
		}
		without = append(without, fieldLabel(f)+" ("+x+")")
	}
	v.Without = strings.Join(without, ", ")
	return run, nil
}

// verdictState is a verdict's state on the page, its class and its one
// word: Ready, After a fix, Can't tell yet, as the cards, their legend
// and a vehicle's page say it.
func verdictState(verdict string) (class, words string) {
	switch verdict {
	case contract.VerdictAccepted:
		return "ok", "Ready"
	case contract.VerdictDropped:
		return "wait", "After a fix"
	}
	return "maybe", "Can’t tell yet"
}

// keptAt is partner id's place in the kept score's verdicts of the
// yard's row, -1 when the yard's fields are no row of a kept score.
func (c *laneChain) keptAt(id string) int {
	if c.kept == nil || c.keptRow < 0 {
		return -1
	}
	return slices.Index(c.kept.partners, id)
}

// rowOf is the row lane r hands a lane that reads it, its vocabularies,
// and whether a name in it rests on a pick: the yard's as typed, the
// row its card and the API judge; a partner's, its facts carried, its
// VIN and year, and its own names in its own words.
func (c *laneChain) rowOf(r *laneRun) (row, vocabs map[string]string, picked bool) {
	hd := r.out
	row, vocabs = map[string]string{}, map[string]string{}
	maps.Copy(row, hd.facts)
	if hd.vin != "" {
		row["vin"] = hd.vin
	}
	if hd.year != "" {
		row["year"] = hd.year
	}
	if e := hd.vehicle; e != nil {
		row["vehicle"], vocabs["vehicle"] = e.rowValue(), e.Vocab
		picked = e.Picked
	}
	for _, e := range hd.parts {
		field := "part_code"
		switch {
		case r.spec.ID == yardLane:
			field = r.spec.Parts[slices.IndexFunc(r.spec.Parts, func(v laneVocab) bool { return v.Name == e.Vocab })].Row
		case e.Vocab == c.interchange:
			field = "interchange"
		}
		if row[field] != "" || len(e.Entry) != 1 {
			continue
		}
		for _, x := range e.Entry {
			row[field], vocabs[field] = x, e.Vocab
		}
		picked = picked || e.Picked
	}
	return row, vocabs, picked
}

// choiceNote says, under slot's choice, what a pick can do for lane s,
// which row, as vocabs read it, does not make ready: a pick is never
// confirmed, so it changes no verdict; the part is ready once its own
// record names the right option, when some option would make it ready;
// else no pick makes it ready, and why. It asks the acceptance of row
// with each option in the choice's field, a row an option, a page of
// MaxAcceptanceLimit rows at a time, and stops at the first accepted.
func (h *Handler) choiceNote(ctx context.Context, c *laneChain, s *laneSpec, slot *slotView, row, vocabs map[string]string) error {
	ch := slot.Choice
	if ch == nil || len(slot.options) == 0 {
		return nil
	}
	vs := maps.Clone(vocabs)
	vs[slot.field] = slot.options[0].Vocab
	// every counts the rows each rule holds back, by reason, and decode
	// the rows that wait on a decode.
	every := map[string]int{}
	fix := map[string]string{}
	decode := 0
	for page := range slices.Chunk(slot.options, contract.MaxAcceptanceLimit) {
		rows := make([]contract.AcceptanceRow, len(page))
		for i, o := range page {
			with := maps.Clone(row)
			with[slot.field] = o.rowValue()
			rows[i] = contract.AcceptanceRow{Fields: with}
		}
		a, err := h.p.Acceptance(ctx, c.as(contract.AcceptanceRequest{Rows: rows, Profiles: []string{s.ID}, Vocabularies: vs, Limit: contract.Value(int32(len(rows)))}))
		if err != nil {
			_, _, fault := refusal(err)
			return fault
		}
		for _, r := range a.Rows {
			v := r.Verdicts[0]
			if v.Verdict == contract.VerdictAccepted {
				ch.Note, ch.NoteWhy = "A pick is not confirmed.", "It changes no verdict: the part is ready for "+s.Name+" once its own record names the right one."
				return nil
			}
			if slices.ContainsFunc(v.Undecided, func(hit contract.AcceptanceRuleHit) bool { return hit.Why == contract.UndecidedNoDecode }) {
				decode++
			}
			seen := map[string]bool{}
			for _, hit := range append(slices.Clone(v.Reasons), v.Undecided...) {
				if !seen[hit.Reason] {
					seen[hit.Reason] = true
					every[hit.Reason]++
					fix[hit.Reason] = hit.Fix
				}
			}
		}
	}
	n := len(slot.options)
	ch.Note = "No pick makes it ready."
	if decode == n {
		ch.NoteWhy = "Only the VIN’s decode tells the trim or engine " + s.Name + " needs: add the VIN."
		return nil
	}
	// A rule that holds back every option is the fix a pick cannot make.
	for _, reason := range slices.Sorted(maps.Keys(every)) {
		if every[reason] == n {
			ch.NoteWhy = "Whichever is picked, it needs this too: " + fix[reason]
			return nil
		}
	}
	ch.NoteWhy = "Whichever is picked, another of " + s.Name + "’s rules holds it back."
	return nil
}

// fromName is one name a slot can be translated from: its request, the
// name in words, and whether it rests on a pick.
type fromName struct {
	q      url.Values
	what   string
	picked bool
}

// slot is lane s's name in vocabulary t: carried as it was when the left
// lane, named left, holds it in t, else translated from the first of
// froms that t's spine knows. got is the name it holds, nil for none;
// open reports a choice not yet made.
func (h *Handler) slot(c *laneChain, s *laneSpec, left string, t laneVocab, kind string, carried *heldEntry, froms []fromName) (slot slotView, got *heldEntry, open bool, steps []apiStep) {
	slot = slotView{Kind: kind, Label: t.label()}
	defer func() {
		// A name that says what the value does adds nothing.
		if strings.EqualFold(slot.Name, slot.Value) {
			slot.Name = ""
		}
	}()
	if carried != nil {
		e := *carried
		slot.Value, slot.Name, slot.Same, slot.From, slot.Picked = entryText(t.Fields, e.Entry), e.Name, true, "the same list, "+t.Name, e.Picked
		slot.trail = []cxStep{{What: "Carried as it was from " + left, Value: slot.Value, Code: true, Detail: "The same list, " + t.Name + ", so nothing changes it"}}
		steps = append(steps, apiStep{Title: "Its " + strings.ToLower(t.label()) + ": carried as it was", Note: "The lane before it holds it in the same list, " + t.Name + ", so no request changes it."})
		return slot, &e, false, steps
	}
	if len(froms) == 0 {
		slot.Gap = "Not reached"
		return slot, nil, false, nil
	}
	var cands []contract.TranslatedEntry
	var tr contract.Translation
	var from fromName
	for _, f := range froms {
		got, words := h.laneTranslate(f.q)
		steps = append(steps, translateStep(c.origin, "Its "+strings.ToLower(t.label())+" from "+f.what+": GET /v1/translate", f.q, ".to[0].entries[].entry"))
		if words != "" {
			slot.Gap, slot.Why = "Not read", words
			continue
		}
		if got.From.Status != contract.FromMapped || len(got.To) == 0 {
			slot.Gap, slot.Why = "Not listed", "Nothing knows "+f.what
			continue
		}
		tr, from, cands = got, f, got.To[0].Entries
		break
	}
	if from.q == nil {
		return slot, nil, false, steps
	}
	slot.Gap, slot.Why = "", ""
	slot.From = "From " + from.what
	if len(cands) == 0 {
		slot.Gap, slot.Why = "Not listed", "No "+strings.ToLower(t.label())+" for "+from.what
		return slot, nil, false, steps
	}
	if tr.Vehicle != nil {
		slot.vin = true
		decoded := cmp.Or(vinName(tr), "No make or model")
		slot.trail = []cxStep{
			// The VIN is the source's: the first lane's, carried by every lane.
			{What: "Took its VIN from " + c.specs[c.order[0]].Name, Value: tr.From.VIN, Code: true, Detail: "A VIN rides along every lane and wins"},
			{What: "Decoded", Value: decoded, Detail: "On vPIC, data month " + tr.DataMonth},
		}
	} else {
		slot.trail = []cxStep{
			{What: "Took from " + left, Value: upperFirst(from.what), Detail: "In " + from.q.Get("from.vocabulary")},
			{What: "Read as", Value: spineNames(tr), Detail: "On " + spineWhere(tr)},
		}
		slot.mapped = spineMappings(tr, upperFirst(from.what))
	}
	defer func() {
		// The step that wrote it, once the choice is known.
		switch {
		case got != nil && slot.Choice != nil:
			slot.trail = append(slot.trail, cxStep{What: "Written as", Value: slot.Value, Code: true, Detail: "Your pick, one of " + strconv.Itoa(slot.Choice.N) + " in " + t.Name + ", not confirmed"})
		case got != nil:
			slot.trail = append(slot.trail, cxStep{What: "Written as", Value: slot.Value, Code: true, Detail: "In " + t.Name})
		default:
			slot.trail = append(slot.trail, cxStep{What: "Waits on a pick", Value: "One of " + strconv.Itoa(slot.Choice.N) + " " + slot.Choice.What, Gap: true})
			return
		}
		for _, e := range cands {
			if entryKey(t.Fields, e.Entry) == entryKey(t.Fields, got.Entry) {
				slot.mapped = append(slot.mapped, entryMappings(tr, e, slot.Value)...)
			}
		}
	}()
	entries := make([]heldEntry, len(cands))
	for i, e := range cands {
		entries[i] = heldEntry{Vocab: t.Name, Entry: e.Entry, Name: candidateName(e, tr), Year: entryYear(e), Picked: from.picked}
	}
	if len(entries) == 1 {
		slot.Value, slot.Name, slot.Picked = entryText(t.Fields, entries[0].Entry), entries[0].Name, from.picked
		return slot, &entries[0], false, steps
	}
	key := s.ID + "." + t.Name
	field := pickPrefix + key
	pick := c.picks.Get(field)
	// The slot's own: the yard's lane holds two part lists, each a choice.
	dom := strings.ReplaceAll(s.ID+"-"+t.Name, ".", "-") + "-" + kind
	ch := &choiceView{Field: field, What: pluralWords(strings.ToLower(t.label())), ListID: dom + "-opts", N: len(entries)}
	by, names := h.apart(t, entries)
	ch.By = by
	for i, e := range entries {
		chip := chipView{ID: fmt.Sprintf("%s-%d", dom, i), Value: entryKey(t.Fields, e.Entry), Text: entryText(t.Fields, e.Entry), Name: names[i]}
		if chip.Value == pick {
			chip.Checked, got = true, &entries[i]
			got.Picked = true
		}
		ch.Options = append(ch.Options, chip)
	}
	slot.options = entries
	if len(entries) > choiceFilterAt {
		// A long choice narrows on what is typed: on the server for a
		// form sent without a script, as landing.js does as it is typed.
		// The pick made stays in view, so the form still sends it.
		f := &choiceFilter{ID: dom + "-filter", Field: filterPrefix + key, Value: c.filters.Get(filterPrefix + key)}
		folded := strings.ToLower(f.Value)
		shown := 0
		for i := range ch.Options {
			o := &ch.Options[i]
			o.Hidden = !o.Checked && !o.matches(folded)
			if !o.Hidden {
				shown++
			}
		}
		f.Count = filterCount(shown, len(entries), f.Value != "")
		ch.Filter, ch.Open = f, f.Value != ""
	}
	for i, chip := range ch.Options {
		switch {
		case chip.Checked:
			ch.Top = &ch.Options[i]
		case len(ch.Behind) < 3:
			ch.Behind = append(ch.Behind, chip)
		}
	}
	ch.Picked = got != nil
	slot.Choice = ch
	if got != nil {
		slot.Value, slot.Name, slot.Picked = entryText(t.Fields, got.Entry), got.Name, true
	}
	return slot, got, got == nil, steps
}

// apart is what tells the options of a choice in t apart, in words, and
// each option's name with what sets it apart: what it reads as (its
// years, make and model, or part type) and each qualifier its entry's
// mappings hold, by its element's name ("Displacement (L) 3.5"). Only
// what differs among them is said; with nothing that does, by says so,
// and no pick can be told from another.
func (h *Handler) apart(t laneVocab, entries []heldEntry) (by string, names []string) {
	els := h.info().Elements
	facets := make([]map[string]string, len(entries))
	var keys []string
	for i, e := range entries {
		facets[i] = map[string]string{"": e.Name}
		l, err := h.listAll(contract.ListRequest{Of: t.Name, Where: e.Entry, Limit: 1})
		if err != nil { // a translation just reached this entry of t: unreachable
			panic(err)
		}
		for _, le := range l.Entries {
			ve, ok := le.(contract.VocabularyEntry)
			if !ok {
				continue
			}
			for _, m := range ve.Mappings {
				for _, id := range slices.Sorted(maps.Keys(m.Qualifiers)) {
					name := "Element " + id
					if n, err := strconv.ParseInt(id, 10, 32); err == nil {
						if el, ok := els.Find(int32(n)); ok {
							name = el.Variable
						}
					}
					var vs []string
					for _, q := range m.Qualifiers[id] {
						vs = append(vs, cmp.Or(q.Text, "#"+strconv.Itoa(int(q.Attribute))))
					}
					if !slices.Contains(keys, name) {
						keys = append(keys, name)
					}
					facets[i][name] = strings.Join(append(strings.Fields(facets[i][name]), vs...), " ")
				}
			}
		}
	}
	differs := func(k string) bool {
		return slices.ContainsFunc(facets, func(f map[string]string) bool { return f[k] != facets[0][k] })
	}
	var apart []string
	if differs("") {
		apart = append(apart, "what each reads as")
	}
	names = make([]string, len(entries))
	for i, e := range entries {
		var said []string
		if e.Name != "" {
			said = append(said, e.Name)
		}
		for _, k := range keys {
			if differs(k) && facets[i][k] != "" {
				said = append(said, k+" "+facets[i][k])
			}
		}
		names[i] = strings.Join(said, " · ")
	}
	for _, k := range keys {
		if differs(k) {
			apart = append(apart, k)
		}
	}
	if len(apart) == 0 {
		return "Nothing in " + t.Name + " tells them apart", names
	}
	return "Told apart by " + joinWords(apart), names
}

// joinWords is words joined as a sentence lists them: "a", "a and b",
// "a, b and c".
func joinWords(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

// whyGap is why nothing reached a lane's name of subject from left.
func whyGap(left *laneRun, subject string) string {
	switch {
	case left.waits[subject]:
		return "Waits on a pick in " + left.spec.Name
	case left.gaps[subject]:
		return "No " + subject + " reached " + left.spec.Name
	case subject == "part" && len(left.out.parts) == 0 && (left.out.facts["part_code"] != "" || left.out.facts["interchange"] != ""):
		return left.spec.Name + " names its part in no vocabulary"
	}
	u := left.spec.UnreadParts
	if subject == "vehicle" {
		u = left.spec.UnreadVehicles
	}
	if u != nil && u.Name != "" {
		return left.spec.Name + " writes it on " + u.words() + ", which no lane reads from"
	}
	return left.spec.Name + " names no " + subject
}

// entryWords is e, a name lane s holds, in words: "part code DEMO-ALT".
func (c *laneChain) entryWords(s *laneSpec, e heldEntry) string {
	for _, v := range append(slices.Clone(s.Parts), func() []laneVocab {
		if s.Vehicles != nil {
			return []laneVocab{*s.Vehicles}
		}
		return nil
	}()...) {
		if v.Name == e.Vocab {
			return strings.ToLower(v.label()) + " " + entryKey(v.Fields, e.Entry)
		}
	}
	return e.Vocab + " " + strings.Join(slices.Collect(maps.Values(e.Entry)), " ")
}

// plural is a label's plural, for a choice: "part terminology ids".
func pluralWords(s string) string {
	switch {
	case strings.HasSuffix(s, "y") && !strings.HasSuffix(s, "ey"):
		return s[:len(s)-1] + "ies"
	case strings.HasSuffix(s, "s"):
		return s
	case strings.Contains(s, " · "):
		return s + " pairs"
	}
	return s + "s"
}

// entryQuery is GET /v1/translate's query from vocabulary name's entry e,
// to vocabulary to ("" for the spine alone).
func entryQuery(name string, e map[string]string, to string) url.Values {
	q := url.Values{"from.vocabulary": {name}}
	for k, v := range e {
		q.Set("from.entry."+k, v)
	}
	if to != "" {
		q.Set("to", to)
	}
	return q
}

// laneTranslate answers the translation q spells, as GET /v1/translate
// would; words is its refusal, "" for none.
func (h *Handler) laneTranslate(q url.Values) (contract.Translation, string) {
	req, err := contract.ParseTranslateQuery(q)
	if err == nil {
		var tr contract.Translation
		if tr, err = h.p.Translate(req); err == nil {
			return tr, ""
		}
	}
	_, words, _ := refusal(err)
	return contract.Translation{}, cmp.Or(words, "nitrovin cannot read it")
}

// spineNames are the names a translation reaches on its spines, once
// each: the part types a part reads as, the make and model a vehicle does.
func spineNames(tr contract.Translation) string {
	if tr.Vehicle != nil || slices.ContainsFunc(tr.Spine, func(s contract.SpineEntry) bool { return s.Model != 0 || s.Make != 0 }) {
		var vias []contract.Via
		for _, s := range tr.Spine {
			vias = append(vias, s.Via...)
		}
		return vehicleName(tr.Spine, contract.Null[int32]{}, vias)
	}
	var names []string
	for _, s := range tr.Spine {
		if n := cmp.Or(s.Name, s.ID); n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	return strings.Join(names, ", ")
}

// vinName is the vehicle a VIN translation decodes to: its year, make and
// model.
func vinName(tr contract.Translation) string {
	return vehicleName(tr.Spine, tr.Vehicle.ModelYear, nil)
}

// vehicleName is a vehicle in words: the years (year, else vias'), then
// the make and model of spine.
func vehicleName(spine []contract.SpineEntry, year contract.Null[int32], vias []contract.Via) string {
	var mk, md string
	for _, s := range spine {
		switch {
		case s.Model != 0 && md == "":
			md = s.Name
		case s.Make != 0 && mk == "":
			mk = s.Name
		}
	}
	var out []string
	switch {
	case year.Valid:
		out = append(out, strconv.Itoa(int(year.V)))
	case len(vias) > 0:
		if y := viaYears(vias); y != "" {
			out = append(out, y)
		}
	}
	for _, s := range []string{mk, md} {
		if s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, " ")
}

// viaYears are the model years a mapping's vias hold, "" for none.
func viaYears(vias []contract.Via) string {
	for _, v := range vias {
		switch {
		case v.First.Valid && v.Last.Valid && v.First.V == v.Last.V:
			return strconv.Itoa(int(v.First.V))
		case v.First.Valid && v.Last.Valid:
			return strconv.Itoa(int(v.First.V)) + "–" + strconv.Itoa(int(v.Last.V))
		case v.First.Valid:
			return strconv.Itoa(int(v.First.V)) + " on"
		}
	}
	return ""
}

// entryYear is the one model year entry e's mappings hold, "" for none or
// several.
func entryYear(e contract.TranslatedEntry) string {
	year := ""
	for _, v := range e.Via {
		if !v.First.Valid || !v.Last.Valid || v.First.V != v.Last.V {
			return ""
		}
		y := strconv.Itoa(int(v.First.V))
		if year != "" && year != y {
			return ""
		}
		year = y
	}
	return year
}

// candidateName is what entry e of translation tr reads as: the spine
// entries its mappings reach.
func candidateName(e contract.TranslatedEntry, tr contract.Translation) string {
	var spine []contract.SpineEntry
	for _, via := range e.Via {
		for _, s := range tr.Spine {
			if s.SpineRef == via.SpineRef {
				spine = append(spine, s)
				if s.Under != nil {
					for _, u := range tr.Spine {
						if u.SpineRef == *s.Under {
							spine = append(spine, u)
						}
					}
				}
			}
		}
	}
	if slices.ContainsFunc(spine, func(s contract.SpineEntry) bool { return s.Model != 0 }) {
		return vehicleName(spine, contract.Null[int32]{}, e.Via)
	}
	var names []string
	for _, s := range spine {
		if n := cmp.Or(s.Name, s.ID); n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	return strings.Join(names, ", ")
}

// translateStep is GET /v1/translate of q as a request step, and the same
// call over MCP; path picks its figure out.
func translateStep(origin, title string, q url.Values, path string) apiStep {
	href := "/v1/translate?" + q.Encode()
	st := apiStep{Title: title, Href: href}
	st.Curl = "curl -s " + shellQuote(origin+href) + " |\n  jq " + shellQuote(path)
	args := map[string]any{}
	if vin := q.Get("from.vin"); vin != "" {
		args["from"] = vin
	} else {
		e := map[string]string{}
		for k, v := range q {
			if f, ok := strings.CutPrefix(k, "from.entry."); ok {
				e[f] = v[0]
			}
		}
		args["from"] = map[string]any{"vocabulary": q.Get("from.vocabulary"), "entry": e}
	}
	if to := q["to"]; len(to) > 0 {
		args["to"] = to
	}
	b, err := json.Marshal(args)
	if err != nil { // strings only: unreachable
		panic(err)
	}
	st.MCP = mcpCommand(origin, "translate", b, path)
	st.Figures = []figure{{"Its names", path}}
	return st
}

// postCommands are the shell pipelines that POST body to path and call
// the MCP tool with it, each picking jq out of the answer.
func postCommands(origin, path, tool string, body []byte, jq string) (curl, mcp string) {
	curl = "curl -s " + origin + path + " -H 'Content-Type: application/json' \\\n  -d '" + shellQuoted(string(body)) + "' |\n  jq " + shellQuote(jq)
	return curl, mcpCommand(origin, tool, body, jq)
}

// mcpCommand is the shell pipeline that calls MCP tool with args, a JSON
// object, and picks jq out of its answer.
func mcpCommand(origin, tool string, args []byte, jq string) string {
	return "echo '" + shellQuoted(string(args)) + "' |\n  jq -c '{jsonrpc: \"2.0\", id: 1, method: \"tools/call\", params: {name: \"" + tool + "\", arguments: .}}' |\n  curl -s " + origin + "/mcp -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' --data-binary @- |\n  jq " + shellQuote(".result.structuredContent | "+jq)
}

// lanesSection is GET /ui/landing/lanes: the landing's lanes section
// alone, for landing.js to swap in.
func (h *Handler) lanesSection(r *http.Request) (view, error) {
	q := r.URL.Query()
	in, err := h.inventoryInputsOf()
	if err != nil {
		return view{}, err
	}
	input, err := h.landingInputOf(q, in, nil)
	if err != nil {
		return view{}, err
	}
	if input == nil {
		return view{}, &pageError{Status: http.StatusNotFound, Message: "This nitrovin offers no inventory to score."}
	}
	if err := checkLaneValues(q); err != nil {
		return view{}, err
	}
	want, err := landingRow(q)
	if err != nil {
		return view{}, err
	}
	var row *contract.AcceptanceRowResult
	var profiles []contract.AcceptanceProfile
	if hasFields(q) {
		// The fields are the part: only the profiles are needed.
		a, err := h.p.Acceptance(r.Context(), contract.AcceptanceRequest{Rows: []contract.AcceptanceRow{}, Vocabularies: input.req.Vocabularies, Limit: contract.Value(int32(0))})
		if err != nil {
			return view{}, err
		}
		profiles = a.Profiles
	} else {
		// Back to a part opened by its row draws that row again. A stock
		// source's lanes read its kept score, never the source: Back to
		// a URL that scored it draws the lanes alone.
		input.score = false
		s, err := h.landingScore(r, input, want)
		if err != nil {
			return view{}, err
		}
		profiles, row = s.profiles, s.row
		// The first ready for every partner that reads the inventory,
		// as the landing picks it.
		specs, err := h.laneSpecs(input, s.profiles)
		if err != nil {
			return view{}, err
		}
		if at := pickHero(rowsWithout(s.rows, unreadPartners(specs, s.profiles)), -1); row == nil && at >= 0 {
			row = &s.rows[at]
		}
	}
	lv, loc, err := h.newLanes(r, q, input, profiles, row, lanesPath)
	if err != nil {
		return view{}, err
	}
	if loc != "" {
		return view{location: loc, status: http.StatusSeeOther}, nil
	}
	var b strings.Builder
	if err := tpl.ExecuteTemplate(&b, "lanes", lv); err != nil {
		return view{}, err
	}
	return view{raw: []byte(b.String()), rawType: "text/html; charset=utf-8"}, nil
}
