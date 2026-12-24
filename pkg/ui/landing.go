package ui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/stock"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// The landing (#430, ADR 0031; at /inventory since ADR 0034): GET /inventory opens on one part of an inventory
// handed lane to lane, each lane a partner's language reading the lane to
// its left (lanes.go), then each partner's readiness over the whole
// inventory, each count opening what holds the rest back, then the
// inventory's vehicles, a dot a part (vehicles.go), then the visitor's
// own files (files.go). Every figure is one press from the request that
// answered it: a popover with the request on /v1 and on MCP, and each
// figure's path in the answer. The inventory is the Demo Yard, a stock
// source of the server's, or a visitor's file in the browser (demo,
// source, file). The page computes no totals: every count is the
// acceptance's own. A server with no inventory and no profile, in a
// browser that holds none, opens on what would give it one.

const (
	// landingRequestPath is the acceptance request a landing's scoreboard
	// answers, as JSON: the body to POST to /v1/acceptance.
	landingRequestPath = "/ui/landing/request.json"
	// landingRowParam names the part the landing opens on: its row in the
	// inventory, from 0.
	landingRowParam = "row"
	// landingPage is how many rows of the inventory the landing reads the
	// verdicts of, for the part it opens on and each fix's examples.
	landingPage = int32(contract.MaxAcceptanceLimit)
	// landingExamples is how many parts each fix names.
	landingExamples = 3
)

// landingKeys are the query keys the landing reads, and landingPrefixes
// those of its lanes' fields and choices: a query of none but these is
// the landing's, any other a link to a page that is gone (page.go).
// worker.js keeps the same lists.
var (
	landingKeys     = []string{"demo", "source", "file", "part_code", "interchange", landingRowParam, "vehicle_vocabulary", lanesParam, moveParam, "moved", pickupParam, linkParam, "linked", dropParam, "dropped", addParam, "added", vehicleParam, partnerParam, vehicleMakeParam, vehicleFindParam, searchParam, vehiclePageParam, scoreParam, fixParam}
	landingPrefixes = []string{fieldPrefix, pickPrefix, filterPrefix}
)

// isLanding reports whether q asks the landing: it names no key but the
// landing's.
func isLanding(q url.Values) bool {
	for k := range q {
		if !landingKey(k) {
			return false
		}
	}
	return true
}

// landingKey is whether the landing reads query key k.
func landingKey(k string) bool {
	return slices.Contains(landingKeys, k) || slices.ContainsFunc(landingPrefixes, func(p string) bool { return strings.HasPrefix(k, p) })
}

// landingInput is the inventory a landing scores: what it is, in words,
// the query that names it, and its acceptance request, scoreboards alone.
// local marks a visitor's file, which only this browser holds, and Map
// is its column map. score marks a stock source asked to be scored whole
// (scoreParam), which no link the page draws carries on.
type landingInput struct {
	Label    string
	Invented bool
	// Rows is what one of its rows is, in words (rowNounOf).
	Rows rowNoun
	// holds and unpriced are how a stock source scores its rows, as its
	// header says (ADR 0019): a request that sends them again as rows
	// sends both (asRows), so they score as the source scored them.
	holds    stock.Holds
	unpriced bool
	local    bool
	score    bool
	query    url.Values
	req      contract.AcceptanceRequest
	Map      *mapView
}

// asRows is req, whose rows are the inventory's, scored as the
// inventory scores its own: a stock source's with its holds and
// unpriced, a visitor's file's with its column map's unpriced.
func (in *landingInput) asRows(req contract.AcceptanceRequest) contract.AcceptanceRequest {
	req.Unpriced = in.req.Unpriced || in.unpriced
	if in.holds == stock.Yard {
		// A shelf's is the default, said by nothing.
		req.Holds = stock.Yard
	}
	return req
}

// rowNoun is what one row of an inventory is, in the words every count
// of the page says it in: a part, or a vehicle for an inventory whose
// rows are whole vehicles (ADR 0031, "A row is a part or a vehicle").
// The zero value is a part.
type rowNoun struct{ vehicles bool }

var (
	partRows    = rowNoun{}
	vehicleRows = rowNoun{vehicles: true}
)

// One is the noun for one row.
func (w rowNoun) One() string {
	if w.vehicles {
		return "vehicle"
	}
	return "part"
}

// Many is the noun for any other number of rows.
func (w rowNoun) Many() string { return w.One() + "s" }

// Title and Titles are One and Many as a heading starts them.
func (w rowNoun) Title() string  { return upperFirst(w.One()) }
func (w rowNoun) Titles() string { return upperFirst(w.Many()) }

// For is the noun after a count already in words (count): one vehicle
// says it singular; a count of parts says "parts", as the page always
// has.
func (w rowNoun) For(n string) string {
	if w.vehicles && n == "1" {
		return w.One()
	}
	return w.Many()
}

// Of is the noun for n rows.
func (w rowNoun) Of(n int) string {
	if n == 1 {
		return w.One()
	}
	return w.Many()
}

// N is n rows in words: "1 vehicle", "11,745 vehicles".
func (w rowNoun) N(n int) string { return count(n) + " " + w.Of(n) }

// Vehicles reports whether each row is a whole vehicle.
func (w rowNoun) Vehicles() bool { return w.vehicles }

// partFields are the row fields that name a part (vocab.RowFields): a
// row with any of them is a part.
var partFields = []string{"part_code", "interchange", "oe_number", "grade", "side"}

// rowNounOf is what the rows of an inventory with fields are: vehicles
// when none of fields names a part, else parts. A stock source's header
// says it first: a yard source holds whole vehicles (ADR 0019), a shelf
// parts; a yard source whose declared fields name a part holds parts,
// as a file whose column map maps one does. Rows that mix the two count
// as parts.
func rowNounOf(source string, fields []string) rowNoun {
	if source == "shelf" || slices.ContainsFunc(fields, func(f string) bool { return slices.Contains(partFields, f) }) {
		return partRows
	}
	return vehicleRows
}

// sourceRows is what f's rows are, a stock source's: as its header says
// (rowNounOf), else, for a yard source that declares no fields, as its
// first guessSample rows' fields say, read once and kept: the page says
// the same of the source scored or not, for as long as nitrovin runs.
func (h *Handler) sourceRows(f contract.VocabularyFile) (rowNoun, error) {
	sc := f.StockCounts
	if sc == nil || sc.Source != "yard" || len(sc.Fields) > 0 {
		if sc == nil {
			return partRows, nil
		}
		return rowNounOf(sc.Source, sc.Fields), nil
	}
	if keys, ok := h.rowFields.Load(f.Name); ok {
		return rowNounOf(sc.Source, keys.([]string)), nil
	}
	seen := map[string]bool{}
	n := 0
	_, err := h.p.Acceptance(context.Background(), contract.AcceptanceRequest{Stock: []string{f.Name}, Limit: contract.Value(int32(0)), Each: func(r contract.AcceptanceRowResult) error {
		for k := range r.Fields {
			seen[k] = true
		}
		if n++; n >= guessSample {
			return errSampled
		}
		return nil
	}})
	if err != nil && !errors.Is(err, errSampled) {
		return partRows, err
	}
	keys := slices.Sorted(maps.Keys(seen))
	h.rowFields.Store(f.Name, keys)
	return rowNounOf(sc.Source, keys), nil
}

// scoreParam asks a stock source's landing to score the source whole:
// the press of its Score it, never a plain visit (ADR 0031, "What a visit
// costs").
const scoreParam = "score"

// stock reports whether the input is a stock source of the server's,
// which the landing reads where it is loaded, not as rows.
func (in *landingInput) stock() bool { return in.req.Rows == nil }

// maxLaneValue is the most bytes a lane's field, a pick or a filter may
// hold: no vocabulary entry, VIN or price comes near it.
const maxLaneValue = 256

// landingRow is the row q opens on, -1 for none; a row that is not a
// number from 0 is refused, before anything is scored.
func landingRow(q url.Values) (int, error) {
	s := q.Get(landingRowParam)
	if s == "" {
		return -1, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, &pageError{Status: http.StatusBadRequest, Message: "row is a part's row in the inventory, from 0, not " + strconv.Quote(s) + "."}
	}
	return n, nil
}

// checkLaneValues refuses a lane's field, pick or filter longer than
// maxLaneValue.
func checkLaneValues(q url.Values) error {
	for k, vs := range q {
		if !slices.ContainsFunc(landingPrefixes, func(p string) bool { return strings.HasPrefix(k, p) }) {
			continue
		}
		for _, v := range vs {
			if len(v) > maxLaneValue {
				return &pageError{Status: http.StatusBadRequest, Message: fmt.Sprintf("%s holds %d bytes; a lane's value may hold %d at most.", k, len(v), maxLaneValue)}
			}
		}
	}
	return nil
}

// landingScored is what the landing reads of its inventory's acceptance:
// the profiles, and when scored the total and the rows it picks a part
// and its examples from, and row, the row asked for.
type landingScored struct {
	profiles []contract.AcceptanceProfile
	scored   bool
	total    int
	rows     []contract.AcceptanceRowResult
	row      *contract.AcceptanceRowResult
	// unknown are the parts each partner can't tell yet, over every row,
	// by the fix that would tell: Fix first's.
	unknown unknownTally
	// examples are the parts each fix names, over every row.
	examples *exampleRows
	// stock is a stock source's score, fresh or kept; nil for any other
	// inventory, and for a stock source not scored.
	stock *stockScore
}

// landingScore scores input for the landing, reading row want (-1: none)
// directly. The Demo Yard is scored once, while the server runs
// (yardScore); a visitor's file in the browser, at each load, a page of
// it, and its row want alone when that is past the page. A stock source
// may be a live connector, which a home page must not read whole on
// every visit: its landing is the lanes alone until Score it asks
// (input.score), which scores it whole in one pass and keeps the score
// (scoreStock); a plain visit then reads the score kept. Its parts open
// in the lanes by their fields, never by a row, which would read the
// source whole again.
func (h *Handler) landingScore(r *http.Request, input *landingInput, want int) (landingScored, error) {
	ctx := r.Context()
	notFound := func(total int) error {
		return &pageError{Status: http.StatusNotFound, Message: fmt.Sprintf("%s has no row %d: it holds %s.", input.Label, want, count(total))}
	}
	switch {
	case input.query.Get("demo") == demoYard:
		ys, err := h.theYardScore()
		if err != nil {
			return landingScored{}, err
		}
		s := landingScored{profiles: ys.answer.Profiles, scored: true, total: ys.answer.Total, rows: ys.answer.Rows, unknown: ys.unknown, examples: ys.examples}
		if want >= 0 {
			if want >= len(s.rows) {
				return landingScored{}, notFound(s.total)
			}
			s.row = &s.rows[want]
		}
		return s, nil
	case input.stock():
		if want >= 0 {
			return landingScored{}, &pageError{Status: http.StatusBadRequest, Message: "A stock source's landing opens on no row: its parts open in the lanes by their fields. Type or paste a part into the first lane, or score the source and open one of its parts."}
		}
		st := h.kept.get(input.query.Encode())
		if input.score {
			var err error
			if st, err = h.scoreStock(r, input); err != nil {
				return landingScored{}, err
			}
		}
		if st == nil {
			a, err := h.p.Acceptance(r.Context(), contract.AcceptanceRequest{Rows: []contract.AcceptanceRow{}, Vocabularies: input.req.Vocabularies, Limit: contract.Value(int32(0))})
			return landingScored{profiles: a.Profiles}, err
		}
		return landingScored{profiles: st.profiles, scored: true, total: st.total, rows: st.rows, unknown: st.unknown, examples: st.examples, stock: st}, nil
	}
	// Every row is read, for the parts a partner can't tell yet and the
	// parts each fix names; the first page is kept.
	s := landingScored{scored: true, unknown: unknownTally{}, examples: &exampleRows{}}
	page := input.req
	page.Limit = contract.Value(int32(0))
	page.Each = func(r contract.AcceptanceRowResult) error {
		s.unknown.add(r)
		s.examples.add(r)
		if len(s.rows) < int(landingPage) {
			s.rows = append(s.rows, r)
		}
		return nil
	}
	a, err := h.p.Acceptance(ctx, page)
	if err != nil {
		return landingScored{}, err
	}
	s.profiles, s.total = a.Profiles, a.Total
	switch {
	case want < 0:
	case want >= len(input.req.Rows):
		return landingScored{}, notFound(a.Total)
	case want < len(s.rows):
		s.row = &s.rows[want]
	default:
		one := input.req
		one.Rows, one.Limit = input.req.Rows[want:want+1], contract.Value(int32(1))
		b, err := h.p.Acceptance(ctx, one)
		if err != nil {
			return landingScored{}, err
		}
		if len(b.Rows) != 1 {
			return landingScored{}, fmt.Errorf("acceptance of row %d answered %d rows", want, len(b.Rows))
		}
		b.Rows[0].Row = want
		s.row = &b.Rows[0]
	}
	return s, nil
}

// now is the handler's clock.
func (h *Handler) now() time.Time {
	if h.clock != nil {
		return h.clock()
	}
	return time.Now()
}

// href is the landing for this input, opening on row (-1: its own pick).
func (in *landingInput) href(row int) string {
	q := url.Values{}
	for k, v := range in.query {
		q[k] = v
	}
	if row >= 0 {
		q.Set(landingRowParam, strconv.Itoa(row))
	}
	s := landingPath
	if e := q.Encode(); e != "" {
		s += "?" + e
	}
	return s
}

// landingChoice is an inventory the landing can score instead: Where it
// is read ("server", "browser", "" for the Demo Yard), drawn as an icon
// whose words, Hint, are its title and hidden text; Count its parts, ""
// when not known.
type landingChoice struct {
	Label, Hint, Href string
	Where, Count      string
	Current           bool
}

// inventedNote is the one place the landing says what is invented: the
// inventory, its partners or both, a pill beside the current inventory.
type inventedNote struct {
	Short, Long string
}

// landingView is the landing as its template draws it.
type landingView struct {
	Input   *landingInput
	Choices []landingChoice
	// OneChoice marks an inventory with no other to choose: its chip is
	// no link. Invented says what is invented, nil for nothing.
	OneChoice bool
	Invented  *inventedNote
	// Empty says how to give the server an inventory, when neither it nor
	// the browser holds one: the landing then holds nothing else but the
	// visitor's own files.
	Empty *emptyView
	Error string
	Total string
	// ListPrice is the inventory's list price in all, said once for every
	// card; "" when it carries no prices.
	ListPrice string
	Lanes     *lanesView
	Cards     []partnerCard
	// First is the one fix-first list across the cards' partners, nil
	// with none to make; Unread the partners that cannot read the
	// inventory, kept out of every count.
	First  *fixFirstView
	Unread []unreadCard
	// About is what the page says of the partners beside their cards.
	About *aboutView
	// Score is a stock source's Score it, and Scored what its score
	// found, nil for another inventory.
	Score  *scoreAsk
	Scored *scoredStock
	// Vehicles are the Demo Yard's, or a scored stock source's; nil for
	// another inventory.
	Vehicles *vehiclesView
	// Files is the visitor's own files' section, nil where none can load.
	Files *ownFilesView
	// Dev is the Developers popover: the scoreboard's request in full.
	Dev apiView
	Nav landingNav
	footView
}

// aboutView is what the page says of the partners beside their cards:
// that every one is invented (Invented), each one's profile note in its
// own words, and where what nitrovin costs is answered: License, the
// release's license; a deployer's service and a partner's fees are
// theirs to say.
type aboutView struct {
	Invented bool
	// Noun is what the inventory's rows are, in words.
	Noun    rowNoun
	Notes   []partnerNote
	License string
}

// partnerNote is a partner's profile note, as the page says it.
type partnerNote struct{ Name, Note string }

// footView is a page's foot: the pages a visitor can go to from any
// page (#543), and the release answering: its version, linked to its
// release when it is one, and its data month.
type footView struct {
	Pages                          []footLink
	Version, VersionURL, DataMonth string
}

// footLink is one page of the foot: Current marks the page the visitor
// is on, drawn as words, not a link.
type footLink struct {
	Label, Href string
	Current     bool
}

// footOf is the foot of a page info answers; none when info is nil. Its
// pages are the decoder, the inventory's page and the API's
// documentation: a deployer's story page is linked from no foot.
func footOf(info *contract.Info) footView {
	if info == nil {
		return footView{}
	}
	f := footView{Version: info.DecoderVersion, DataMonth: info.DataMonth, Pages: []footLink{
		{Label: homeName, Href: homePath},
		{Label: landingName, Href: landingPath},
		{Label: "API", Href: apiDocs(info)},
	}}
	if tag := releaseTagOf(info.DecoderVersion); tag != "" {
		f.VersionURL = repoURL + "/releases/tag/" + tag
	}
	return f
}

// on is f on the page at href: that page marked Current.
func (f footView) on(href string) footView {
	f.Pages = slices.Clone(f.Pages)
	for i := range f.Pages {
		f.Pages[i].Current = f.Pages[i].Href == href
	}
	return f
}

// emptyView is the landing of a server with no inventory: the commands
// that start one with an inventory, and Docs, where they are described.
// The visitor's own files are the section below it.
type emptyView struct {
	Docs string
}

// scoreAsk is a stock source's Score it: a GET form of the source, its
// vocabulary choice (Choice, the selects), the lanes' state, and
// scoreParam. Source is the source's name.
type scoreAsk struct {
	Hidden []hiddenField
	Choice *vocabChoice
	Source string
	// Noun is what the source's rows are, in words.
	Noun rowNoun
}

// scoredStock is when a stock source's score was taken and how long it
// took: When as a datetime, At in words (UTC), and Ago how long before
// this answer, which landing.js keeps up; Stale once it is old enough
// that the source may have changed (staleScore), said in words with or
// without a script.
type scoredStock struct {
	Took, When, At, Ago string
	// AsOf is when the source says its rows are as of, in words, and
	// AsOfWhen the same as a datetime; "" when it says none.
	AsOf, AsOfWhen string
	// AgeMS is its age in milliseconds as this answer measures it, which
	// landing.js counts up from, whatever the visitor's clock says.
	AgeMS int64
	Stale bool
	// Again is Score it again, the same form.
	Again *scoreAsk
}

// staleScore is how old a stock source's score is before the page says
// the source may have changed since; landing.js says the same.
const staleScore = 10 * time.Minute

// agoText is how long ago d was, in words: "just now", "4 min ago",
// "2 h ago", "3 days ago".
func agoText(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + " min ago"
	case d < 48*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + " h ago"
	}
	return strconv.Itoa(int(d/(24*time.Hour))) + " days ago"
}

// partnerCard is one partner's readiness over the whole inventory; a
// Placeholder holds only its partner, for a stock source not scored.
type partnerCard struct {
	ID, Name, Kind string
	Invented       bool
	Placeholder    bool
	// Note is the profile's note in words (noteWords), "" for none.
	Note string
	// Reviewed is the ready parts that rest on reviewed mappings alone,
	// and their dollars, in words, said beside the ready figure.
	Reviewed string
	// Show is the lanes with this partner's added, its "Show in lanes",
	// hidden while Shown, the partner having a lane.
	Show             string
	Shown            bool
	Ready, Total     string
	Held, Unknown    string
	UnknownN         int
	Bar              barView
	Dollars          string
	Fixes, Undecided []fixView
	NotCarried       []string
	API              apiView
	// Noun is what the inventory's rows are, in words.
	Noun rowNoun
}

// barView is a card's bar, in rows: ready, then held, then unknown. It
// is decoration: the card's figure and legend say what it draws.
type barView struct {
	Total, Ready, Held, Unknown, HeldX, UnknownX int
}

// fixView is one fix: the parts it is the first thing holding back.
type fixView struct {
	ruleWords
	Noun        rowNoun
	Parts, Also string
	Examples    []exampleLink
	parts       int
	dollars     contract.Dollars
}

// ruleWords is one rule of a profile in words, as the partner cards, the
// lanes and a vehicle's page all say it (the "rule" template): its fix,
// its reason code, and the field to fix for a rule that drops a part, or
// why it could not be decided for one that is undecided; a card adds
// the dollars it holds back.
type ruleWords struct {
	Fix, Reason, Field, Why, Dollars string
}

// Meta is what a fix says after its sentence, " · " between: the field,
// why it could not be decided, and its dollars. The reason code is the
// request popover's alone (#487).
func (r ruleWords) Meta() string {
	var out []string
	for _, s := range []string{r.Field, r.Why, r.Dollars} {
		if s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, " · ")
}

// dropWords is a rule that drops a part, in words.
func dropWords(reason, field, fix string) ruleWords {
	return ruleWords{Fix: fix, Reason: reason, Field: fieldLabel(field)}
}

// undecidedWords is a rule that could not be decided, in words: why is
// the hit's (contract.Undecided*), on field. A rule that waits on an
// empty field says the one fix, giving it (emptyFix), never the
// partner's words for a field that is there; a field missing needs no
// why, and a VIN missing says what only its decode tells.
func undecidedWords(reason, fix, why, field string) ruleWords {
	if f, ok := emptyField(contract.AcceptanceRuleHit{Field: field, Why: why}); ok {
		w := ruleWords{Fix: emptyFix(f), Reason: reason}
		if why == contract.UndecidedNoDecode {
			w.Why = whyText(why, field)
		}
		return w
	}
	return ruleWords{Fix: fix, Reason: reason, Why: whyText(why, field)}
}

// verdictWords are a verdict's rules in words: those that drop it, then
// those undecided, one fix for each empty field (undecidedShown).
func verdictWords(v contract.AcceptanceVerdict) []ruleWords {
	out := make([]ruleWords, 0, len(v.Reasons)+len(v.Undecided))
	for _, hit := range v.Reasons {
		out = append(out, dropWords(hit.Reason, hit.Field, hit.Fix))
	}
	for _, hit := range undecidedShown(v) {
		out = append(out, undecidedWords(hit.Reason, hit.Fix, hit.Why, hit.Field))
	}
	return out
}

// exampleLink is a part the landing opens on.
type exampleLink struct{ Label, Href string }

// apiView is one request popover: the request on /v1 and on MCP, and
// where each figure is in its answer; Docs is the API's documentation.
// A partner card's holds only its figures' paths.
type apiView struct {
	ID, Title, Lede string
	Docs            string
	// Body is the request's JSON when it is short enough to show, else
	// BodyHref is where it downloads.
	Body     template.HTML
	BodyHref string
	// Local marks a visitor's file: BodyHref is built in this browser,
	// and the commands send the request.json the visitor saved from it.
	Local bool
	// Figure is what the commands print, as the page shows it; "" for
	// none of the page's own.
	Figure  string
	Curl    string
	MCP     string
	Figures []figure
}

// figure is one figure of a view and its path in the answer (jq).
type figure struct{ What, Path string }

// landingInputOf is the inventory q names, else the first the handler
// offers: the Demo Yard, a stock source, a file this browser keeps; nil
// when it offers none and q names none. sent is a column map the visitor
// sent for q's file and was refused, nil for none.
func (h *Handler) landingInputOf(q url.Values, in inventoryInputs, sent *mapView) (*landingInput, error) {
	switch {
	case q.Has("file"):
		return h.landingFile(q.Get("file"), sent)
	case q.Has("source"):
		return h.landingSource(q, in)
	case q.Has("demo"):
		return h.landingDemo(q.Get("demo"))
	case in.DemoYard && h.yard != nil:
		return h.landingDemo(demoYard)
	case len(in.Files) > 0:
		// In the browser, a visitor's own file before a source the
		// browser cannot read.
		return h.landingFile(in.Files[0].Name, nil)
	case len(in.Sources) > 0:
		return h.landingSource(url.Values{"source": {in.Sources[0].Name}}, in)
	}
	return nil, nil
}

// landingDemo is the Demo Yard: its columns mapped as their headers say,
// its part codes, interchange numbers and vehicles read through the
// seed's vocabularies, against every profile loaded.
func (h *Handler) landingDemo(name string) (*landingInput, error) {
	if name != demoYard || !h.demoYardOffered() || h.yard == nil {
		msg := "This nitrovin offers no inventory named " + strconv.Quote(name) + "."
		if name == demoYard {
			msg = "The Demo Yard scores on a server that loaded the seed's profiles and vocabularies: nitrovin serve --seed. This one did not."
		}
		return nil, &pageError{Status: http.StatusNotFound, Message: msg}
	}
	y, err := h.theYard()
	if err != nil {
		return nil, err
	}
	rows := y.rows
	return &landingInput{
		Label: "the Demo Yard", Invented: true, Rows: partRows,
		query: url.Values{"demo": {demoYard}},
		req:   contract.AcceptanceRequest{Rows: rows, Vocabularies: demoYardVocabularies, Limit: contract.Value(int32(0))},
	}, nil
}

// landingSource is a stock source of the server's, its part codes and
// interchange numbers read through the vocabularies q names, scored
// whole when q asks (scoreParam).
func (h *Handler) landingSource(q url.Values, in inventoryInputs) (*landingInput, error) {
	name := q.Get("source")
	at := slices.IndexFunc(in.Sources, func(f contract.VocabularyFile) bool { return f.Name == name })
	if at < 0 {
		return nil, &pageError{Status: http.StatusNotFound, Message: "This nitrovin has no stock source named " + strconv.Quote(name) + "."}
	}
	src := in.Sources[at]
	rows, err := h.sourceRows(src)
	if err != nil {
		return nil, err
	}
	var holds stock.Holds
	unpriced := false
	if sc := src.StockCounts; sc != nil {
		// As stock.FileSource and the connector read their headers.
		holds, unpriced = stock.Holds(sc.Source), len(sc.Fields) > 0 && !slices.Contains(sc.Fields, "price")
	}
	choice := vocabChoice{PartCode: q.Get("part_code"), Interchange: q.Get("interchange"), Vehicle: q.Get("vehicle_vocabulary")}
	if !q.Has("part_code") && !q.Has("interchange") && !q.Has("vehicle_vocabulary") {
		// A link to the source alone opens on the choice its rows say.
		guess, err := h.sourceChoice(name)
		if err != nil {
			return nil, err
		}
		choice.PartCode, choice.Interchange, choice.Vehicle = guess.PartCode, guess.Interchange, guess.Vehicle
	}
	query := url.Values{"source": {name}}
	for k, v := range map[string]string{"part_code": choice.PartCode, "interchange": choice.Interchange, "vehicle_vocabulary": choice.Vehicle} {
		if v != "" {
			query.Set(k, v)
		}
	}
	return &landingInput{
		Label: "stock source " + name, Rows: rows, holds: holds, unpriced: unpriced,
		score: q.Get(scoreParam) != "",
		query: query,
		req:   contract.AcceptanceRequest{Stock: []string{name}, Vocabularies: choice.vocabularies(), Limit: contract.Value(int32(0))},
	}, nil
}

// landingFile is a visitor's file, the browser's, read with its kept
// column map, else a guess (fileMap), or with sent, a map refused.
func (h *Handler) landingFile(name string, sent *mapView) (*landingInput, error) {
	m, req, err := h.fileMap(name, sent)
	if err != nil {
		return nil, err
	}
	return &landingInput{
		Label: name, local: true, Rows: rowNounOf("", m.columns()),
		query: url.Values{"file": {name}},
		req:   req,
		Map:   m,
	}, nil
}

// landing is GET /: the inventory q names, else the first the handler
// offers, else what would give the server one.
func (h *Handler) landing(r *http.Request, q url.Values) (view, error) {
	return h.landingWith(r, q, nil)
}

// landingSent is the landing on a visitor's file name with sent, the
// column map the visitor sent, refused: it is drawn open with its
// problem, and nothing was kept.
func (h *Handler) landingSent(r *http.Request, name string, sent *mapView) (view, error) {
	v, err := h.landingWith(r, url.Values{"file": {name}}, sent)
	if err == nil && v.location == "" {
		v.status = http.StatusUnprocessableEntity
	}
	return v, err
}

func (h *Handler) landingWith(r *http.Request, q url.Values, sent *mapView) (view, error) {
	if q.Has(vehicleParam) {
		if q.Has("file") {
			return view{}, errFileVehicles
		}
		if q.Has(partnerParam) {
			return h.vehicleParts(r, q, false)
		}
		return h.vehicle(r, q)
	}
	if q.Has(vehicleFindParam) {
		return view{location: vehicleFindMoved(q), status: http.StatusMovedPermanently}, nil
	}
	if q.Has(searchParam) {
		return h.searchPage(r, q)
	}
	if q.Has(fixParam) {
		return h.fixList(r, q)
	}
	info := h.info()
	// What the query asks is checked before anything is scored.
	want, err := landingRow(q)
	if err != nil {
		return view{}, err
	}
	if err := checkLaneValues(q); err != nil {
		return view{}, err
	}
	in, err := h.inventoryInputsOf()
	if err != nil {
		return view{}, err
	}
	input, err := h.landingInputOf(q, in, sent)
	if err != nil {
		return view{}, err
	}
	lv := &landingView{Input: input, Nav: h.navOf(&info, input), Files: h.ownFilesOf(info), footView: footOf(&info).on(landingPath)}
	v := view{title: landingName, template: "landing", data: lv}
	if input == nil {
		ref := cmp.Or(releaseTagOf(info.DecoderVersion), "main")
		lv.Empty = &emptyView{Docs: repoURL + "/blob/" + ref + "/docs/vocabularies.md"}
		v.title = "No inventory yet"
		return v, nil
	}
	if lv.Choices, err = h.landingChoices(in, input); err != nil {
		return view{}, err
	}
	lv.OneChoice = len(lv.Choices) == 1 && lv.Files == nil
	if input.Invented {
		lv.Invented = &inventedNote{"Invented", "Every value in it is invented"}
	}

	if want >= 0 && hasFields(q) {
		// The fields are the part: the row only named where they came from.
		want = -1
	}
	if r.Method == http.MethodHead {
		// A HEAD reads no source whole: only Score it's GET does.
		input.score = false
	}
	s, err := h.landingScore(r, input, want)
	if pe := (*pageError)(nil); errors.As(err, &pe) {
		return view{}, err
	}
	if err != nil {
		_, words, fault := refusal(err)
		if fault != nil {
			return view{}, fault
		}
		lv.Error = words
		return v, nil
	}
	// "Invented" is said once: of the inventory, its partners, or both;
	// a lane and a card say it only when invented and real partners mix.
	invented := 0
	for _, p := range s.profiles {
		if _, ok := partnerKind(p.Note); ok {
			invented++
		}
	}
	mixedPartners := invented > 0 && invented < len(s.profiles)
	switch {
	case invented == 0 || mixedPartners:
	case input.Invented:
		lv.Invented = &inventedNote{"Invented", "Every value in it, and every partner here, is invented"}
	default:
		lv.Invented = &inventedNote{"Invented partners", "Every partner here is invented"}
	}
	if len(s.profiles) == 0 {
		lv.Error = "No partner's profile is loaded here, so nothing is scored. A profile loads as a vocabulary does: on a server with --vocab, or in this browser, in Your own files below."
		return v, nil
	}
	origin := requestOrigin(r)
	saved := savedRequest(input.req)
	body, err := acceptanceJSON(saved)
	if err != nil {
		return view{}, err
	}
	rq := scoreRequest{origin: origin, body: body}
	if !input.stock() {
		// A visitor's file's request.json is the worker's, built in this
		// browser: the link naming the file never reaches the server.
		rq.bodyHref, rq.local = landingRequestPath+"?"+input.query.Encode(), input.local
	}
	specs, err := h.laneSpecs(input, s.profiles)
	if err != nil {
		return view{}, err
	}
	unread := unreadPartners(specs, s.profiles)
	partHref := func(r contract.AcceptanceRowResult) string {
		if !input.stock() {
			return input.href(r.Row)
		}
		return input.fieldsHref(openFields(r), specs)
	}
	if input.stock() {
		cat, err := h.catalog()
		if err != nil {
			return view{}, err
		}
		choice := vocabChoice{PartCode: input.query.Get("part_code"), Interchange: input.query.Get("interchange"), Vehicle: input.query.Get("vehicle_vocabulary"),
			Offered: fieldVocabularies(cat), Vehicles: vehicleChoices(cat), Source: input.query.Get("source")}
		ask := &scoreAsk{Source: choice.Source, Choice: &choice, Noun: input.Rows, Hidden: []hiddenField{{"source", choice.Source}}}
		// The lanes as they stand go with it: their order, those picked
		// up, and the part typed into the yard's.
		for k, vs := range q {
			if (k == lanesParam || k == pickupParam || strings.HasPrefix(k, fieldPrefix)) && vs[0] != "" {
				ask.Hidden = append(ask.Hidden, hiddenField{k, vs[0]})
			}
		}
		slices.SortFunc(ask.Hidden, func(a, b hiddenField) int { return strings.Compare(a.Name, b.Name) })
		ask.Hidden = append(ask.Hidden, hiddenField{scoreParam, "1"})
		if s.scored {
			at, age := s.stock.at.UTC(), h.now().Sub(s.stock.at)
			lv.Scored = &scoredStock{Took: tookText(s.stock.took), When: at.Format(time.RFC3339), At: at.Format("15:04 UTC, 2 January 2006"), Ago: agoText(age), AgeMS: age.Milliseconds(), Stale: age >= staleScore, Again: ask}
			lv.Scored.AsOf, lv.Scored.AsOfWhen = asOfText(s.stock.asOf)
			// A score is no page for a search engine to keep, or to
			// follow from.
			v.robots = true
		} else {
			lv.Score = ask
			// Each partner's card holds its place until it is scored.
			for i, p := range s.profiles {
				kind, invented := partnerKind(p.Note)
				if why, ok := unread[p.Name]; ok {
					lv.Unread = append(lv.Unread, unreadCard{p.Name, kind, why})
					continue
				}
				lv.Cards = append(lv.Cards, partnerCard{ID: fmt.Sprintf("p%d", i), Name: p.Name, Kind: kind, Invented: invented, Placeholder: true, Note: noteWords(p.Note)})
			}
		}
	}
	// Every list of parts names a part the same way (partName); the
	// parts the fixes name are named at once.
	var name func(contract.AcceptanceRowResult) string
	if s.scored {
		word, err := h.partWords(input)
		if err != nil {
			return view{}, err
		}
		name = s.examples.namer(word)
		if input.Rows.Vehicles() {
			name = vehicleRowName
		}
		lv.Total = count(s.total)
		var read []contract.AcceptanceProfile
		var ids []string
		for i, p := range s.profiles {
			if why, ok := unread[p.Name]; ok {
				kind, _ := partnerKind(p.Note)
				lv.Unread = append(lv.Unread, unreadCard{p.Name, kind, why})
				continue
			}
			c := newPartnerCard(i, p, input.Rows, s.examples, s.unknown[p.Name], name, partHref, rq)
			lv.Cards = append(lv.Cards, c)
			read, ids = append(read, p), append(ids, c.ID)
		}
		lv.First = newFixFirst(read, ids, s.unknown)
		// Every partner's list price in all is the inventory's.
		if d := s.profiles[0].Dollars; d != nil {
			lv.ListPrice = wholeMoney(d.Total)
		}
	}
	// An invented partner's card names the real-world kind it stands in
	// for, which its lists make it (standIn); its profile's own words are
	// in About.
	for i := range lv.Cards {
		j := slices.IndexFunc(specs, func(sp *laneSpec) bool { return sp.ID == lv.Cards[i].Name })
		if j < 0 || !specs[j].Invented {
			continue
		}
		if k := standIn(specs[j]); k != "" {
			lv.Cards[i].Kind = "Stands in for " + k
		}
	}
	if len(lv.Cards) > 0 {
		ref := cmp.Or(releaseTagOf(info.DecoderVersion), "main")
		lv.About = &aboutView{Noun: input.Rows, Invented: invented == len(s.profiles), License: repoURL + "/blob/" + ref + "/LICENSE"}
	}
	if !mixedPartners {
		for i := range lv.Cards {
			lv.Cards[i].Invented = false
		}
	}
	// Developers holds the page's request once: every partner card's and
	// vehicle card's figures point here for its commands.
	lede := "Scoring the whole inventory is one acceptance request, the same on every surface: POST /v1/acceptance, the MCP tool acceptance, the CLI's nitrovin acceptance and the Go module's Fitter.Acceptance."
	if s.scored {
		lede = "Every partner's figures are one acceptance request over the whole inventory, the same on every surface: POST /v1/acceptance, the MCP tool acceptance, the CLI's nitrovin acceptance and the Go module's Fitter.Acceptance."
	}
	if input.local {
		lede += " This inventory is your file, scored in this browser: its rows and its name never reach the server. Its request.json is built here too, from your rows: save it, and the commands below send it when you run them."
	}
	lv.Dev = scoreAPI(searchDevID, "Developers", lede, rq, ".total")
	lv.Dev.Docs = apiDocs(&info)
	if s.scored {
		lv.Dev.Figures = []figure{{upperFirst(input.Rows.Many()) + " scored", ".total"}, {"Each partner's scoreboard", ".profiles[]"}, {"Each " + input.Rows.One() + "'s verdicts", ".rows[]"}}
		if page := int(saved.Limit.V); s.total > page {
			lv.Dev.Figures[2].What += ", the first " + count(page)
			lv.Dev.Figures = append(lv.Dev.Figures, figure{"Where the other " + count(s.total-page) + " start, sent back as after", ".next"})
		}
		lv.Dev.Figures = append(lv.Dev.Figures, figure{"The files every figure was computed from", ".vocabularies"})
	}

	switch {
	case input.query.Get("demo") == demoYard && h.vehiclesOffered():
		set, err := h.yardVehicles(r, unread)
		if err != nil {
			return view{}, err
		}
		set.order = allOrder(laneOrder(q.Get(lanesParam), specs), specs)
		if lv.Vehicles, err = h.newVehicles(r, q, set); err != nil {
			return view{}, err
		}
	case input.stock() && s.stock != nil && h.b != nil:
		set, err := h.stockVehicles(r, input, s.stock, unread)
		if err != nil {
			return view{}, err
		}
		set.order = allOrder(laneOrder(q.Get(lanesParam), specs), specs)
		if len(set.groups) > 0 {
			if lv.Vehicles, err = h.newVehicles(r, q, set); err != nil {
				return view{}, err
			}
		}
	}

	// The part the lanes open on: the row the query names, else the
	// first ready for every partner that reads the inventory; the other
	// part links pick by the same partners (rows, the page's rows with
	// theirs alone).
	row := s.row
	rows := rowsWithout(s.rows, unread)
	at := -1
	if row == nil && want < 0 {
		if at = pickHero(rows, -1); at >= 0 {
			row = &s.rows[at]
		}
	} else if row != nil {
		at = slices.IndexFunc(rows, func(r contract.AcceptanceRowResult) bool { return r.Row == row.Row })
	}
	lanes, loc, err := h.newLanes(r, q, input, s.profiles, row, landingPath)
	if err != nil {
		return view{}, err
	}
	if loc != "" {
		return view{location: loc, status: http.StatusSeeOther}, nil
	}
	lv.Lanes = lanes
	order := url.Values{lanesParam: {lanes.Order}}
	// The cards stand in the lanes' order, those with no lane after, so
	// a partner sits in the same place in both; landing.js keeps them in
	// step with a move. Their ids stay the profiles' (p0, p1, …), so a fix
	// list's fragment holds. Each card's Show in lanes adds its lane.
	ids := strings.Split(lanes.All, ",")
	slices.SortStableFunc(lv.Cards, func(a, b partnerCard) int {
		return cmp.Compare(slices.Index(ids, a.Name), slices.Index(ids, b.Name))
	})
	shown := strings.Split(lanes.Order, ",")
	for i := range lv.Cards {
		lv.Cards[i].Show = lanes.Href + "&" + url.Values{addParam: {lv.Cards[i].Name}}.Encode() + "#part"
		lv.Cards[i].Shown = slices.Contains(shown, lv.Cards[i].Name)
		if n := lv.Cards[i].Note; n != "" {
			lv.About.Notes = append(lv.About.Notes, partnerNote{lv.Cards[i].Name, n})
		}
	}
	// Fix first's fixes open their parts: a few by name, in the lanes'
	// order, and the page of them all.
	if lv.First != nil {
		lv.First.withParts(input, s.examples, name, func(r contract.AcceptanceRowResult) string {
			return partHref(r) + "&" + order.Encode() + "#part"
		})
	}
	// Each fix's example parts open in the lanes' order, as another part
	// does; landing.js keeps them in step with a move.
	for i := range lv.Cards {
		for _, fixes := range [][]fixView{lv.Cards[i].Fixes, lv.Cards[i].Undecided} {
			for j := range fixes {
				for k := range fixes[j].Examples {
					e := &fixes[j].Examples[k]
					e.Href = strings.TrimSuffix(e.Href, "#part") + "&" + order.Encode() + "#part"
				}
			}
		}
	}
	if row != nil && len(rows) > 0 {
		link := func(keep func(contract.AcceptanceRowResult) bool) string {
			if n := nextRow(rows, max(at, 0), keep); n >= 0 && rows[n].Row != row.Row {
				return partHref(rows[n]) + "&" + order.Encode() + "#part"
			}
			return ""
		}
		lanes.Next = link(withVIN(readyEverywhere))
		lanes.Mixed = link(withVIN(mixed))
		lanes.Decode = link(needsDecode)
	}
	return v, nil
}

// vehicleFindMoved is where a link to the vehicles' own Find (q=), gone
// with the search palette (#493), moves: its words a search of the same
// inventory, or, with none, the vehicles.
func vehicleFindMoved(q url.Values) string {
	to := url.Values{}
	for k, v := range q {
		to[k] = v
	}
	find := strings.TrimSpace(to.Get(vehicleFindParam))
	to.Del(vehicleFindParam)
	to.Del(vehiclePageParam)
	frag := "#vehicles"
	if find != "" {
		to.Del(vehicleMakeParam)
		to.Set(searchParam, find)
		frag = ""
	}
	loc := landingPath
	if e := to.Encode(); e != "" {
		loc += "?" + e
	}
	return loc + frag
}

// navOf is the header of a page on input (nil for none): Your own files
// where they load, the API's documentation, and Search over input.
func (h *Handler) navOf(info *contract.Info, input *landingInput) landingNav {
	n := landingNav{APIDocs: apiDocs(info), Files: h.worker != nil || h.lib != nil}
	n.Search, n.SearchFrag = searchNav(input)
	if input != nil {
		n.SearchOf = input.Label
		for k, vs := range input.query {
			n.SearchHidden = append(n.SearchHidden, hiddenField{k, vs[0]})
		}
		slices.SortFunc(n.SearchHidden, func(a, b hiddenField) int { return strings.Compare(a.Name, b.Name) })
	}
	return n
}

// fieldsHref is the landing for this input, a stock source, on the part
// whose fields are f, in the yard lane's words (specs' yard lane): a
// part of a source opens in the lanes by its fields, which reads nothing
// of the source.
func (in *landingInput) fieldsHref(f map[string]string, specs []*laneSpec) string {
	q := url.Values{}
	for k, v := range in.query {
		q[k] = v
	}
	fields, _ := carried(f)
	if i := slices.IndexFunc(specs, func(s *laneSpec) bool { return s.ID == yardLane }); i >= 0 {
		for k, v := range rowFields(fields, specs[i]) {
			q[k] = v
		}
	}
	return landingPath + "?" + q.Encode()
}

// openFields are the fields a stock row opens in the lanes with: its
// fields as acceptance read them (a VIN, grade or price among them,
// whether a column or a member of its fields held it), and the catalog
// vehicle and year it was judged by when no field of its own names them,
// so that a part without a VIN keeps its vehicle.
func openFields(r contract.AcceptanceRowResult) map[string]string {
	if (r.Vehicle == nil || r.Fields["vehicle"] != "") && (r.Year == nil || r.Fields["year"] != "") {
		return r.Fields
	}
	f := maps.Clone(r.Fields)
	if f == nil {
		f = map[string]string{}
	}
	if r.Vehicle != nil && f["vehicle"] == "" {
		v := url.Values{}
		for k, x := range r.Vehicle {
			v.Set(k, x)
		}
		f["vehicle"] = v.Encode()
	}
	if r.Year != nil && f["year"] == "" {
		f["year"] = strconv.Itoa(*r.Year)
	}
	return f
}

// asOfText is a source's as_of in words and as a datetime: a time as
// "15:04 UTC, 2 January 2006", a date as "2 January 2006"; one it cannot
// read as itself. "" for none.
func asOfText(s string) (words, when string) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC().Format("15:04 UTC, 2 January 2006"), t.UTC().Format(time.RFC3339)
	}
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		return t.Format("2 January 2006"), s
	}
	return s, ""
}

// tookText is d in words, to a tenth of a second: "1.2 s"; under one, in
// milliseconds: "340 ms".
func tookText(d time.Duration) string {
	if d < time.Second {
		return strconv.FormatInt(d.Milliseconds(), 10) + " ms"
	}
	return strconv.FormatFloat(d.Seconds(), 'f', 1, 64) + " s"
}

// landingOffered reports whether the server opens the landing on its own inventory:
// it loaded a profile, and the Demo Yard or a stock source to score.
// worker.js then sends the landing to the server (workerConfig.Landing),
// but for a visitor's file, which only the browser holds.
func (h *Handler) landingOffered() bool {
	files := h.serverFiles()
	if !slices.ContainsFunc(files, func(f contract.VocabularyFile) bool { return f.Kind == string(vocab.KindProfile) }) {
		return false
	}
	return h.demoYardOffered() && demoYardCSV != nil || slices.ContainsFunc(files, func(f contract.VocabularyFile) bool { return f.Kind == string(vocab.KindStock) })
}

// landingChoices are the inventories the landing offers, the current one
// marked. The Demo Yard is the server's: the browser offers it without
// its size, which only the server reads.
func (h *Handler) landingChoices(in inventoryInputs, cur *landingInput) ([]landingChoice, error) {
	var out []landingChoice
	if in.DemoYard {
		c := landingChoice{Label: "The Demo Yard", Href: landingPath + "?demo=" + demoYard, Current: cur.query.Get("demo") == demoYard}
		if h.yard != nil {
			y, err := h.theYard()
			if err != nil {
				return nil, err
			}
			c.Count = count(len(y.rows))
		}
		out = append(out, c)
	}
	for _, s := range in.Sources {
		out = append(out, landingChoice{Label: s.Name, Where: "server", Hint: "stock source on the server", Href: landingPath + "?" + url.Values{"source": {s.Name}}.Encode(), Current: cur.query.Get("source") == s.Name})
	}
	for _, f := range in.Files {
		out = append(out, landingChoice{Label: f.Name, Where: "browser", Hint: "your file, in this browser", Count: count(f.Rows), Href: landingPath + "?" + url.Values{"file": {f.Name}}.Encode(), Current: cur.query.Get("file") == f.Name})
	}
	return out, nil
}

// pickHero is the index in rows of the row numbered want, else, want -1,
// the first row with a VIN ready for every partner, else the first; -1
// for none.
func pickHero(rows []contract.AcceptanceRowResult, want int) int {
	if want >= 0 {
		return slices.IndexFunc(rows, func(r contract.AcceptanceRowResult) bool { return r.Row == want })
	}
	if i := slices.IndexFunc(rows, func(r contract.AcceptanceRowResult) bool { return r.Fields["vin"] != "" && readyEverywhere(r) }); i >= 0 {
		return i
	}
	if len(rows) == 0 {
		return -1
	}
	return 0
}

// readyEverywhere reports whether every partner accepts r.
func readyEverywhere(r contract.AcceptanceRowResult) bool {
	return !slices.ContainsFunc(r.Verdicts, func(v contract.AcceptanceVerdict) bool { return v.Verdict != contract.VerdictAccepted })
}

// mixed reports whether some partner accepts r and some does not.
func mixed(r contract.AcceptanceRowResult) bool {
	ready := slices.ContainsFunc(r.Verdicts, func(v contract.AcceptanceVerdict) bool { return v.Verdict == contract.VerdictAccepted })
	return ready && !readyEverywhere(r)
}

// withVIN holds where keep does, for a row with a VIN.
func withVIN(keep func(contract.AcceptanceRowResult) bool) func(contract.AcceptanceRowResult) bool {
	return func(r contract.AcceptanceRowResult) bool { return r.Fields["vin"] != "" && keep(r) }
}

// needsDecode reports whether a partner cannot judge r until its trim or
// engine is known (no-decode): a row without a VIN, whose vehicle that
// partner lists only by what a decode says.
func needsDecode(r contract.AcceptanceRowResult) bool {
	return slices.ContainsFunc(r.Verdicts, func(v contract.AcceptanceVerdict) bool {
		return slices.ContainsFunc(v.Undecided, func(hit contract.AcceptanceRuleHit) bool { return hit.Why == contract.UndecidedNoDecode })
	})
}

// nextRow is the index of the first row of rows after index i,
// wrapping, that keep holds; -1 for none.
func nextRow(rows []contract.AcceptanceRowResult, i int, keep func(contract.AcceptanceRowResult) bool) int {
	for k := 1; k < len(rows); k++ {
		if j := (i + k) % len(rows); keep(rows[j]) {
			return j
		}
	}
	return -1
}

// newPartnerCard is profile i's readiness, its fixes' examples from
// examples, the inventory's, each named by name and opening in the
// lanes at partHref. Its API call is the page's request (rq) as
// commands whose jq prints the card's figure, and each figure's path in
// the answer, the partner selected by name, never by its place in
// profiles.
func newPartnerCard(i int, p contract.AcceptanceProfile, w rowNoun, examples *exampleRows, unknown map[string]*unknownFix, name, partHref func(contract.AcceptanceRowResult) string, rq scoreRequest) partnerCard {
	kind, invented := partnerKind(p.Note)
	c := partnerCard{
		ID: fmt.Sprintf("p%d", i), Name: p.Name, Kind: kind, Invented: invented, Note: noteWords(p.Note), Noun: w,
		Ready: count(p.Parts.Accepted), Total: count(p.Parts.Total),
		Held: count(p.Parts.Dropped), Unknown: count(p.Parts.Unknown),
		UnknownN: p.Parts.Unknown,
		Bar:      barView{Total: max(p.Parts.Total, 1), Ready: p.Parts.Accepted, Held: p.Parts.Dropped, Unknown: p.Parts.Unknown, HeldX: p.Parts.Accepted, UnknownX: p.Parts.Accepted + p.Parts.Dropped},
	}
	at := profileJQ(p.Name) + " | "
	c.API = scoreAPI("api-"+c.ID, p.Name+"'s figures", "The page's one request, its answer picked down to this card's "+c.Ready+": the "+w.Many()+" ready for "+p.Name+".", rq, at+".parts.accepted")
	c.API.Figure = c.Ready
	c.API.Figures = []figure{
		{c.Ready + " ready", at + ".parts.accepted"},
		{"of " + c.Total + " " + w.Many(), at + ".parts.total"},
	}
	// A figure the card does not show is no row.
	if p.Parts.Dropped > 0 {
		c.API.Figures = append(c.API.Figures, figure{c.Held + " after a fix", at + ".parts.dropped"})
	}
	if p.Parts.Unknown > 0 {
		c.API.Figures = append(c.API.Figures, figure{c.Unknown + " can't tell yet", at + ".parts.unknown"})
	}
	if d := p.Dollars; d != nil {
		c.Dollars = wholeMoney(d.Accepted) + " ready"
		c.API.Figures = append(c.API.Figures, figure{wholeMoney(d.Accepted) + " ready", at + ".dollars.accepted"}, figure{wholeMoney(d.Total) + " in all", at + ".dollars.total"})
	}
	// Beside the ready figure, how much of it rests on reviewed mappings
	// alone (#500); a partner whose rules read no list has none to review,
	// and says so rather than repeat its ready figure.
	switch rv := p.Reviewed; {
	case rv == nil:
		c.Reviewed = "No mapping to review"
	default:
		c.Reviewed = count(rv.Parts) + " ready on reviewed mappings"
		c.API.Figures = append(c.API.Figures, figure{count(rv.Parts) + " on reviewed mappings", at + ".reviewed.parts"})
		if rv.Dollars != nil {
			c.Reviewed += ", " + wholeMoney(*rv.Dollars)
			c.API.Figures = append(c.API.Figures, figure{wholeMoney(*rv.Dollars) + " on reviewed mappings", at + ".reviewed.dollars"})
		}
	}
	c.API.Figures = append(c.API.Figures, figure{"Each " + w.One() + "'s verdict", ".rows[] | {row, verdict: (.verdicts[] | select(.profile == " + strconv.Quote(p.Name) + ") | .verdict)}"})
	// eg are the first parts whose verdict here is verdict, first fixed
	// by words (firstWords).
	eg := func(verdict, words string) []exampleLink {
		var out []exampleLink
		for _, r := range examples.of(firstKey{p.Name, verdict, words}) {
			out = append(out, exampleLink{name(r), partHref(r) + "#part"})
		}
		return out
	}
	for _, rs := range p.Reasons {
		if rs.Parts == 0 {
			continue
		}
		f := fixView{Noun: w, Parts: count(rs.Parts), ruleWords: dropWords(rs.Reason, rs.Field, rs.Fix), parts: rs.Parts}
		if rs.Dollars != nil && *rs.Dollars > 0 {
			f.Dollars = wholeMoney(*rs.Dollars) + " list price"
			f.dollars = *rs.Dollars
		}
		if rs.Also.Parts > 0 {
			f.Also = "It also holds back " + count(rs.Also.Parts) + " more, once their first fix is made."
		}
		f.Examples = eg(contract.VerdictDropped, rs.Fix)
		c.Fixes = append(c.Fixes, f)
	}
	// What it can't tell yet, by the fix that would tell (firstWords):
	// a field left empty is one fix, whichever rule waits on it.
	for _, words := range slices.Sorted(maps.Keys(unknown)) {
		u := unknown[words]
		f := fixView{Noun: w, Parts: count(u.parts), ruleWords: ruleWords{Fix: words, Reason: u.reason, Why: u.why}, parts: u.parts, dollars: u.dollars}
		f.Examples = eg(contract.VerdictUnknown, words)
		c.Undecided = append(c.Undecided, f)
	}
	// Biggest first: the most parts a fix is the first thing holding
	// back, then its dollars.
	for _, fixes := range [][]fixView{c.Fixes, c.Undecided} {
		slices.SortStableFunc(fixes, func(a, b fixView) int {
			if c := cmp.Compare(b.parts, a.parts); c != 0 {
				return c
			}
			return cmp.Compare(b.dollars, a.dollars)
		})
	}
	for _, f := range c.Fixes {
		c.API.Figures = append(c.API.Figures, figure{f.Parts + " after a fix: " + f.Reason, at + ".reasons[] | select(.reason == " + strconv.Quote(f.Reason) + ") | .parts"})
	}
	for _, rs := range p.Undecided {
		if rs.Parts > 0 {
			c.API.Figures = append(c.API.Figures, figure{count(rs.Parts) + " can't tell yet: " + rs.Reason, at + ".undecided[] | select(.reason == " + strconv.Quote(rs.Reason) + ") | .parts"})
		}
	}
	for _, nc := range p.NotCarried {
		if nc.Parts == 0 {
			continue
		}
		c.NotCarried = append(c.NotCarried, "Sends no "+strings.ToLower(fieldLabel(nc.Field))+": "+count(nc.Parts)+" ready "+w.Of(nc.Parts)+" have one.")
		c.API.Figures = append(c.API.Figures, figure{count(nc.Parts) + " ready with " + fieldLabel(nc.Field), at + ".not_carried[] | select(.reason == " + strconv.Quote(nc.Reason) + ") | .parts"})
	}
	return c
}

// unreadPartners are the partners that cannot read the inventory, by
// name, each with why in one line: a partner whose part list is on
// another spine than every list the yard's lane reads (specs[0]), so no
// part of the inventory translates into it (ADR 0010), and whose
// scoreboard (profiles) shows it: it has an unmapped-part rule that held
// parts back and accepted none. A partner with no such rule reads the
// inventory whatever spine its list is on. Nil when none.
func unreadPartners(specs []*laneSpec, profiles []contract.AcceptanceProfile) map[string]string {
	if len(specs) == 0 {
		return nil
	}
	yard := specs[0].partSpines()
	if len(yard) == 0 {
		return nil
	}
	var out map[string]string
	for _, s := range specs[1:] {
		theirs := s.partSpines()
		if len(theirs) == 0 || slices.ContainsFunc(theirs, func(sp string) bool { return slices.Contains(yard, sp) }) {
			continue
		}
		i := slices.IndexFunc(profiles, func(p contract.AcceptanceProfile) bool { return p.Name == s.ID })
		if i < 0 || !readsNone(profiles[i]) {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[s.ID] = "Its part list is on " + strings.Join(theirs, ", ") + "; this inventory's part lists are on " + strings.Join(yard, ", ") + ", so no part of it reaches that list."
	}
	return out
}

// readsNone reports whether p's scoreboard shows it reads none of the
// inventory: it scored parts, accepted none, and an unmapped-part rule
// held some back.
func readsNone(p contract.AcceptanceProfile) bool {
	if p.Parts.Total == 0 || p.Parts.Accepted > 0 {
		return false
	}
	return slices.ContainsFunc(append(slices.Clone(p.Reasons), p.Undecided...), func(r contract.AcceptanceReason) bool {
		return r.Rule == string(vocab.RuleUnmappedPart) && r.Parts+r.Also.Parts > 0
	})
}

// unreadCard is a partner that cannot read the inventory: its name, what
// it is, and why, in one line.
type unreadCard struct {
	Name, Kind, Why string
}

// firstTop is how many of the yard's fixes the scoreboards show, above
// the lanes; the whole list follows the lanes.
const firstTop = 3

// topFix is a fix the scoreboards show, and Owner, the partner that alone
// can make it; "" for the yard's own.
type topFix struct {
	firstFix
	Owner string
}

// Top are the fixes the scoreboards show: the yard's first, else, when
// every fix is a partner's, the first of the partners' by the dollars,
// then the parts, they unlock, each saying whose it is.
func (v *fixFirstView) Top() []topFix {
	var out []topFix
	for _, f := range v.Yard[:min(len(v.Yard), firstTop)] {
		out = append(out, topFix{firstFix: f})
	}
	if len(out) > 0 {
		return out
	}
	for _, p := range v.Partner {
		for _, f := range p.Fixes {
			out = append(out, topFix{firstFix: f, Owner: p.Name})
		}
	}
	slices.SortStableFunc(out, func(a, b topFix) int {
		return cmp.Or(cmp.Compare(b.dollars, a.dollars), cmp.Compare(b.parts, a.parts))
	})
	return out[:min(len(out), firstTop)]
}

// N is how many fixes the whole list holds, the yard's and the partners'.
func (v *fixFirstView) N() int {
	n := len(v.Yard)
	for _, p := range v.Partner {
		n += len(p.Fixes)
	}
	return n
}

// scoreRequest is the page's one acceptance request, as its commands
// send it: body inline, else fetched from bodyHref on origin. A visitor's
// file (local) is neither: its request.json is built in this browser at
// bodyHref (the worker answers it; it never reaches the server), saved
// by the visitor, and its commands send the saved file when the visitor
// runs them.
type scoreRequest struct {
	origin   string
	body     []byte
	bodyHref string
	local    bool
}

// commands are the shell pipelines sending the request to /v1/acceptance
// and to /mcp's acceptance tool, each picking path out of the answer.
func (q scoreRequest) commands(path string) (curl, mcp string) {
	post := "curl -s " + q.origin + "/v1/acceptance -H 'Content-Type: application/json'"
	toMCP := "jq -c '{jsonrpc: \"2.0\", id: 1, method: \"tools/call\", params: {name: \"acceptance\", arguments: .}}'"
	toMCPPost := "curl -s " + q.origin + "/mcp -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' --data-binary @- |\n  jq '.result.structuredContent | " + shellQuoted(path) + "'"
	pick := " |\n  jq '" + shellQuoted(path) + "'"
	switch {
	case q.local:
		return post + " --data-binary @request.json" + pick, toMCP + " request.json |\n  " + toMCPPost
	case q.bodyHref != "":
		get := "curl -s '" + q.origin + q.bodyHref + "' |\n  "
		return get + post + " --data-binary @-" + pick, get + toMCP + " |\n  " + toMCPPost
	}
	body := shellQuoted(string(q.body))
	return post + " \\\n  -d '" + body + "'" + pick, "echo '" + body + "' |\n  " + toMCP + " |\n  " + toMCPPost
}

// scoreAPI is a request popover for the page's request rq, whose
// commands pick path out of the answer: the request on /v1 and on MCP.
func scoreAPI(id, title, lede string, rq scoreRequest, path string) apiView {
	v := apiView{ID: id, Title: title, Lede: lede, BodyHref: rq.bodyHref, Local: rq.local}
	v.Curl, v.MCP = rq.commands(path)
	return v
}

// shellQuoted is s for inside single quotes.
func shellQuoted(s string) string { return strings.ReplaceAll(s, "'", `'\''`) }

// savedRequest is req, the inventory's, as the page's commands send it
// and its request.json holds it: answering the scoreboards and the rows
// they count, each with its verdicts, every row up to a page
// (MaxAcceptanceLimit; a stock source's first page), the rest after the
// answer's next.
func savedRequest(req contract.AcceptanceRequest) contract.AcceptanceRequest {
	n := contract.MaxAcceptanceLimit
	if len(req.Stock) == 0 {
		n = min(n, len(req.Rows))
	}
	req.Limit = contract.Value(int32(n))
	return req
}

// acceptanceJSON is req as the JSON body /v1/acceptance takes.
func acceptanceJSON(req contract.AcceptanceRequest) ([]byte, error) {
	type body struct {
		Rows         []map[string]string `json:"rows,omitempty"`
		Stock        []string            `json:"stock,omitempty"`
		Vocabularies map[string]string   `json:"vocabularies,omitempty"`
		Unpriced     bool                `json:"unpriced,omitempty"`
		Holds        string              `json:"holds,omitempty"`
		Limit        *int32              `json:"limit,omitempty"`
		After        string              `json:"after,omitempty"`
	}
	b := body{Stock: req.Stock, Vocabularies: req.Vocabularies, Unpriced: req.Unpriced, Holds: string(req.Holds), After: req.After}
	if req.Rows != nil {
		b.Rows = make([]map[string]string, len(req.Rows))
		for i, r := range req.Rows {
			b.Rows[i] = r.Fields
		}
	}
	if req.Limit.Valid {
		b.Limit = &req.Limit.V
	}
	return json.Marshal(b)
}

// landingRequest is GET /ui/landing/request.json: the scoreboard's
// acceptance request of the inventory the query names, the body to POST.
func (h *Handler) landingRequest(r *http.Request) (view, error) {
	in, err := h.inventoryInputsOf()
	if err != nil {
		return view{}, err
	}
	input, err := h.landingInputOf(r.URL.Query(), in, nil)
	if err != nil {
		return view{}, err
	}
	if input == nil {
		return view{}, &pageError{Status: http.StatusNotFound, Message: "This nitrovin offers no inventory to score."}
	}
	body, err := acceptanceJSON(savedRequest(input.req))
	if err != nil {
		return view{}, err
	}
	return view{raw: body, rawType: "application/json"}, nil
}

// partnerKind is what a profile's note says the partner is, the words
// before its first comma or semicolon, and whether the note marks it
// invented (a seed profile's "demo:").
func partnerKind(note string) (string, bool) {
	s, invented := strings.CutPrefix(note, "demo:")
	s = strings.TrimSpace(s)
	for _, p := range []string{"an invented ", "a ", "an "} {
		s = strings.TrimPrefix(s, p)
	}
	// The kind ends at the first comma or semicolon outside brackets.
	depth := 0
cut:
	for i, r := range s {
		switch r {
		case '(', '[':
			depth++
		case ')', ']':
			depth = max(0, depth-1)
		case ';', ',':
			if depth == 0 {
				s = s[:i]
				break cut
			}
		}
	}
	if s == "" {
		return "", invented
	}
	return strings.ToUpper(s[:1]) + s[1:], invented
}

// noteWords is a profile's note as the page says it: without the seed's
// "demo:" mark, its first letter a capital, ending in a full stop; "" for
// none.
func noteWords(note string) string {
	s := strings.TrimSpace(strings.TrimPrefix(note, "demo:"))
	if s == "" {
		return ""
	}
	if s = upperFirst(s); !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

// whyText is why a rule on field could not be decided, in words.
func whyText(why, field string) string {
	l := strings.ToLower(fieldLabel(field))
	switch why {
	case contract.UndecidedNoField:
		return "the part has no " + l + " to check"
	case contract.UndecidedNoRoute:
		return "its " + l + " is in no list this partner's files reach"
	case contract.UndecidedNoPartType:
		return "its part type is not known on this partner's list"
	case contract.UndecidedNoDecode:
		return "this partner tells its vehicles apart by trim or engine, which only a VIN's decode says"
	}
	return ""
}

// wholeMoney is d in dollars, cents only when it has some: $1,234.
func wholeMoney(d contract.Dollars) string {
	if d%100 == 0 {
		return "$" + count(int(d/100))
	}
	return money(d)
}
