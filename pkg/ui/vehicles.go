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

	"github.com/joshuasprow/nitrovin/pkg/contract"
)

// The landing's vehicles (#430, from the from-vehicle prototype): the
// Demo Yard's vehicles, or a stock source's once it is scored (#456),
// each VIN decoded, with a row of dots a partner, a dot a part, in the
// vehicle's row order on every row: filled ready, a ring not ready yet, a
// dashed ring can't tell yet. A make filter and pages narrow them; the
// header's Search finds one (search.go). A card opens its vehicle's page
// (?vehicle=<VIN>, and a stock source's query), its parts in every
// partner's language: a stock source's read from its kept score, since
// the source is scored only when Score it asks.
//
// Every figure is one acceptance request's answer, scored as
// /v1/acceptance scores it: the vehicle's own rows for a vehicle's
// figures. Its request is one press away, a popover naming the request's
// body, served at yardRequestPath (stockRequestPath for a stock
// source's), the jq of the figure in the answer, and a link to the same
// call over /v1 and over MCP on the vehicle's page.

const (
	// yardRequestPath serves an acceptance request's body as JSON: the
	// Demo Yard's (no parameter) or one vehicle's (vehicle=<key>).
	yardRequestPath  = "/ui/yard/request"
	vehicleParam     = "vehicle"
	vehicleMakeParam = "make"
	// vehicleFindParam was the section's own Find, gone with the search
	// palette (#493): a link with it moves (vehicleFindMoved).
	vehicleFindParam = "q"
	vehiclePageParam = "page"
	// noVIN keys the yard's rows that carry no VIN; no VIN has a hyphen.
	noVIN = "no-vin"
	// cardsPage is how many vehicles the landing shows at a time.
	cardsPage = 12
	// dotsCap is the most parts a card's row draws a dot each, its parts
	// list in the page; past it, the row is a bar and its counts, and the
	// list is fetched when it opens (vehiclePartsPath), a page at a time.
	dotsCap = 20
	// vehiclePartsPage is how many parts a page of a vehicle's parts
	// lists at once, its own page or its score's popover, as a fix's
	// parts page does (fixListPage); and how many rows of its table a
	// Demo Yard vehicle's page draws at once.
	vehiclePartsPage = 100
	// vehiclePartsPath answers one partner's parts of one vehicle, a page
	// of them, the list alone: what landing.js fetches into a score's
	// popover. GET /?…&vehicle=<key>&partner=<name> is the same list as
	// a page of its own, the score's link without a script.
	vehiclePartsPath = "/ui/vehicle/parts"
	partnerParam     = "partner"
)

// yardData is the Demo Yard read once: its rows as acceptance reads them,
// the yard's own word for each row's part (its Part column, which maps to
// no row field), its rows grouped by VIN, and each group's VIN decoded,
// by group key.
type yardData struct {
	rows   []contract.AcceptanceRow
	parts  []string
	groups []yardGroup
	names  map[string]decodedName
}

// yardGroup is one vehicle's rows: the rows of one VIN, or those of none
// (Key noVIN).
type yardGroup struct {
	Key, VIN string
	Rows     []int
}

// theYard is the Demo Yard, read once, on first need (Handler.yard). The
// browser's module holds none: the Demo Yard is the server's.
func (h *Handler) theYard() (*yardData, error) {
	if h.yard == nil {
		return nil, &pageError{Status: http.StatusNotFound, Message: "The Demo Yard is the server's: this browser holds none."}
	}
	return h.yard()
}

// readYard reads the Demo Yard as the landing scores it: its
// vehicles in the seed's vehicle vocabulary's fields. Its groups are by
// most rows, then by VIN, the rows without a VIN last; each VIN is
// decoded on the server's data month, which is fixed while it runs.
func (h *Handler) readYard() (*yardData, error) {
	cat, err := h.catalog()
	if err != nil {
		return nil, err
	}
	f, err := readInventory(demoYard+".csv", demoYardCSV)
	if err != nil { // the seed is the build's own
		return nil, err
	}
	vehicle := vehicleFields(demoYardVocabularies["vehicle"], vehicleChoices(cat))
	columns, _ := guessColumns(f, vehicle)
	rows, _ := f.rows(columns, vehicle)
	partCol := slices.IndexFunc(f.Header, func(h string) bool { return foldHeader(h) == "part" })
	y := &yardData{rows: rows, parts: make([]string, len(rows))}
	at := map[string]int{}
	for i, row := range rows {
		if partCol >= 0 && partCol < len(f.Lines[i]) {
			y.parts[i] = strings.TrimSpace(f.Lines[i][partCol])
		}
		vin := row.Fields["vin"]
		key := cmp.Or(vin, noVIN)
		g, ok := at[key]
		if !ok {
			g = len(y.groups)
			at[key] = g
			y.groups = append(y.groups, yardGroup{Key: key, VIN: vin})
		}
		y.groups[g].Rows = append(y.groups[g].Rows, i)
	}
	slices.SortStableFunc(y.groups, func(a, b yardGroup) int {
		if (a.VIN == "") != (b.VIN == "") {
			if a.VIN == "" {
				return 1
			}
			return -1
		}
		if c := cmp.Compare(len(b.Rows), len(a.Rows)); c != 0 {
			return c
		}
		return strings.Compare(a.VIN, b.VIN)
	})
	if y.names, err = h.decodeNames(y.groups); err != nil {
		return nil, err
	}
	return y, nil
}

// yardScored is the Demo Yard's acceptance, scored once (Handler.yardScore):
// the whole yard's answer with every row, each vehicle's own answer, by
// group key, and what Fix first reads of every row. None can change
// while the server runs: the yard is
// the build's, and the profiles and vocabularies are loaded once (ADR
// 0011).
type yardScored struct {
	answer   contract.Acceptance
	groups   map[string]contract.Acceptance
	unknown  unknownTally
	examples *exampleRows
}

// theYardScore is the Demo Yard scored, on first need.
func (h *Handler) theYardScore() (*yardScored, error) {
	if h.yardScore == nil {
		return nil, &pageError{Status: http.StatusNotFound, Message: "The Demo Yard is the server's: this browser holds none."}
	}
	return h.yardScore()
}

// scoreYard scores the Demo Yard: every row, a page at a time, and each
// vehicle's rows alone, the request its figures name (yardRequestPath).
func (h *Handler) scoreYard() (*yardScored, error) {
	y, err := h.theYard()
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	req := contract.AcceptanceRequest{Rows: y.rows, Vocabularies: demoYardVocabularies, Limit: contract.Value(landingPage)}
	a, err := h.p.Acceptance(ctx, req)
	if err != nil {
		return nil, err
	}
	for next := a.Next; next != ""; {
		req.After = next
		b, err := h.p.Acceptance(ctx, req)
		if err != nil {
			return nil, err
		}
		a.Rows, next = append(a.Rows, b.Rows...), b.Next
	}
	a.Next = ""
	s := &yardScored{answer: a, groups: make(map[string]contract.Acceptance, len(y.groups)), unknown: unknownTally{}, examples: &exampleRows{}}
	for _, r := range a.Rows {
		s.unknown.add(r)
		s.examples.add(r)
	}
	for i := range y.groups {
		g := &y.groups[i]
		if s.groups[g.Key], err = h.p.Acceptance(ctx, y.request(g)); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// group is the group keyed key, nil for none.
func (y *yardData) group(key string) *yardGroup {
	for i := range y.groups {
		if y.groups[i].Key == key {
			return &y.groups[i]
		}
	}
	return nil
}

// foundGroup is g narrowed to the parts a search of find finds, when g
// is the parts with no VIN and find is not blank: what a search's "N
// parts found with no VIN" opens. g itself otherwise.
func (h *Handler) foundGroup(g *yardGroup, find string) (*yardGroup, error) {
	if g.VIN != "" || strings.TrimSpace(find) == "" {
		return g, nil
	}
	ds, err := h.theDemoSearch()
	if err != nil {
		return nil, err
	}
	found := map[int]bool{}
	for _, d := range ds.ix.find(ds.ix.read(find)) {
		if d.vin == "" {
			found[int(d.row)] = true
		}
	}
	out := &yardGroup{Key: g.Key}
	for _, r := range g.Rows {
		if found[r] {
			out.Rows = append(out.Rows, r)
		}
	}
	return out, nil
}

// request is the acceptance request of g's rows, every row answered.
func (y *yardData) request(g *yardGroup) contract.AcceptanceRequest {
	rows := make([]contract.AcceptanceRow, len(g.Rows))
	for i, r := range g.Rows {
		rows[i] = y.rows[r]
	}
	return contract.AcceptanceRequest{Rows: rows, Vocabularies: demoYardVocabularies, Limit: contract.Value(int32(len(rows)))}
}

// yardFig is one figure with its request: the popover a press on it opens.
type yardFig struct {
	ID string
	// What says what the figure is, in words.
	What string
	// Body is the request body's URL, or Inline the body itself, short
	// enough to show; JQ picks the figure out of the answer; Value is
	// what it picks, as JSON.
	Body, Inline, JQ, Value string
	// Run is where the request's commands are, its vehicle page's #dev.
	Run string
	// Note is what the request says beside it, "" for nothing.
	Note string
}

// yardFigs numbers a page's figures. here marks a vehicle's own page,
// whose request's commands are its #dev section; find is the search
// its parts are narrowed to (foundGroup), "" for none; base is a stock
// source's query, whose kept score's vehicles the figures are, nil for
// the Demo Yard's.
type yardFigs struct {
	origin string
	n      int
	here   bool
	find   string
	base   url.Values
	// note is what each figure's request says beside it, "" for nothing
	// (selfNamedNote).
	note string
}

// yardRequestHref is the URL of the request body of vehicle key's
// parts, those a search of find finds when it is not "".
func yardRequestHref(key, find string) string {
	q := url.Values{vehicleParam: {key}}
	if find != "" {
		q.Set(searchParam, find)
	}
	return yardRequestPath + "?" + q.Encode()
}

// add is a figure of vehicle key's request: what it is, the jq that
// picks it and its value.
func (f *yardFigs) add(what, key, jq string, value any) *yardFig {
	f.n++
	v, err := compactJSON(value)
	if err != nil { // the answer's own values: unreachable
		panic(err)
	}
	fig := &yardFig{ID: "rq" + strconv.Itoa(f.n), What: what, Body: vehicleRequestHref(f.base, key, f.find), JQ: jq, Value: v, Run: vehicleHref(f.base, key) + "#dev", Note: f.note}
	if f.here {
		fig.Run = "#dev"
	}
	return fig
}

// vehicleRequestHref is the URL of the request body of vehicle key's
// parts: the Demo Yard's (base nil), those a search of find finds when
// it is not ""; else a stock source's kept score's, its query base.
func vehicleRequestHref(base url.Values, key, find string) string {
	if len(base) == 0 {
		return yardRequestHref(key, find)
	}
	return stockRequestPath + "?" + withVehicle(base, key).Encode()
}

// commands are the shell pipelines that fetch the request body at body,
// send it to /v1/acceptance and to /mcp's acceptance tool, and pick jq
// out of the answer.
func (f *yardFigs) commands(body, jq string) (curl, mcp string) {
	get := "curl -s " + shellQuote(f.origin+body)
	curl = get + " |\n  curl -s -H 'Content-Type: application/json' --data-binary @- " + f.origin + "/v1/acceptance |\n  jq " + shellQuote(jq)
	mcp = get + " |\n  jq '{jsonrpc: \"2.0\", id: 1, method: \"tools/call\", params: {name: \"acceptance\", arguments: .}}' |\n" +
		"  curl -s -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' --data-binary @- " + f.origin + "/mcp |\n  jq " + shellQuote(".result.structuredContent | "+jq)
	return curl, mcp
}

// compactJSON is v as compact JSON.
func compactJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

// profileJQ is the jq selecting profile p's scoreboard.
func profileJQ(p string) string {
	return ".profiles[] | select(.name == " + strconv.Quote(p) + ")"
}

// vehiclesView is the landing's vehicles section. Hidden are the
// inventory's own fields, which its make's form keeps; Makes the makes
// its one form's select offers, and Vehicles how many it offers in all;
// Lanes the partners by their lanes' numbers, the key to each card's rows.
type vehiclesView struct {
	// Noun is what the inventory's rows are, in words: in an inventory
	// of vehicles each card is one vehicle, its state a word a partner.
	Noun                 rowNoun
	Hidden               []hiddenField
	Makes                []makeChip
	Vehicles             int
	Lanes                []laneKey
	Make, All            string
	Cards                []vehicleCard
	First, Last, Matched int
	Prev, Next           string
	NoVINs               int
	NoVINHref            string
	// Barred is dotsCap when a card shown draws a bar in place of dots,
	// 0 when none does.
	Barred int
}

// vehicleCard is one vehicle: its decoded name, its parts, and for each
// partner which of them are ready.
type vehicleCard struct {
	Key, VIN, Label, Body, Href string
	Parts                       int
	Partners                    []cardPartner
}

// cardPartner is one partner's row of a card: a dot a part, in the
// vehicle's row order, up to dotsCap parts; a bar past it. Pos is its
// lane's number, the rows' order.
type cardPartner struct {
	Name         string
	Pos          int
	Ready, Total int
	// Dots are its parts, a dot each, which its score and dots open as a
	// list by name (PartsID); Fig is its request, behind { }.
	Dots    []partDot
	PartsID string
	Fig     *yardFig
	// Bar is drawn in place of the dots past dotsCap parts, nil within
	// it; then the score links to its parts' page (PartsHref), which
	// landing.js makes a button that opens the popover and fetches a
	// page of them into it (PartsFrag).
	Bar                  *barView
	PartsHref, PartsFrag string
	// Verdict, State and Why are a vehicle's state for the partner in an
	// inventory of vehicles (vehicleState), drawn in place of its dots.
	Verdict, State, Why string
}

// keptState is cp's state, a vehicle of an inventory of vehicles, for
// partner j of st, read from the verdicts st kept of the vehicle's rows,
// as the cards count them: Ready when every row is, else its first row
// after a fix, else its first it can't tell yet, with the fix, in the
// words a part's dot says it in (newDots).
func (cp *cardPartner) keptState(st *stockScore, rows []int32, j int) {
	w := len(st.partners)
	verdict, fix := contract.VerdictAccepted, ""
	for _, at := range rows {
		v, f := st.fixes.verdictOf(st.codes[int(at)*w+j])
		if v == contract.VerdictDropped && verdict != contract.VerdictDropped || v == contract.VerdictUnknown && verdict == contract.VerdictAccepted {
			verdict, fix = v, f
		}
	}
	cp.Verdict, cp.Why = verdict, fix
	switch verdict {
	case contract.VerdictAccepted:
		cp.State = "Ready"
	case contract.VerdictDropped:
		cp.State = "After a fix"
	default:
		cp.State = "Can't tell yet"
	}
}

// drawParts draws cp's parts: a dot each, named by name, up to
// dotsCap; past it, its bar alone (p's counts), and where its parts are
// listed, vehicle key's in the inventory query base names. rows are the
// vehicle's verdicts; i is p's place in each row's.
func (cp *cardPartner) drawParts(p contract.AcceptanceProfile, rows []contract.AcceptanceRowResult, i int, name func(ri int, r contract.AcceptanceRowResult) string, base url.Values, key string) {
	if p.Parts.Total <= dotsCap {
		cp.Dots = newDots(rows, i, name)
		return
	}
	cp.Bar = &barView{Total: p.Parts.Total, Ready: p.Parts.Accepted, Held: p.Parts.Dropped, Unknown: p.Parts.Unknown, HeldX: p.Parts.Accepted, UnknownX: p.Parts.Accepted + p.Parts.Dropped}
	q := vehiclePartsQuery(base, key, p.Name, 1)
	cp.PartsHref, cp.PartsFrag = landingPath+"?"+q, vehiclePartsPath+"?"+q
}

// PerPage is how many parts a page of a vehicle's parts lists.
func (cardPartner) PerPage() int { return vehiclePartsPage }

// vehiclePartsQuery is the query of page n of partner's parts of
// vehicle key, in the inventory base names.
func vehiclePartsQuery(base url.Values, key, partner string, n int) string {
	q := withVehicle(base, key)
	q.Set(partnerParam, partner)
	if n > 1 {
		q.Set(vehiclePageParam, strconv.Itoa(n))
	}
	return q.Encode()
}

// partDot is one part of a vehicle for one partner: its name, its
// verdict, the state in words and why, a fix or what is not known.
type partDot struct {
	Part, Verdict, State, Why string
}

// newDots are rows' parts for profile i, each named by name.
func newDots(rows []contract.AcceptanceRowResult, i int, name func(ri int, r contract.AcceptanceRowResult) string) []partDot {
	out := make([]partDot, 0, len(rows))
	for ri, r := range rows {
		v := r.Verdicts[i]
		d := partDot{Part: name(ri, r), Verdict: v.Verdict}
		switch v.Verdict {
		case contract.VerdictAccepted:
			d.State = "Ready"
		case contract.VerdictDropped:
			d.State, d.Why = "After a fix", v.Reasons[0].Fix
			if n := len(v.Reasons) - 1; n > 0 {
				d.Why += " (and " + strconv.Itoa(n) + " more)"
			}
		default:
			first := v.Undecided[0]
			w := undecidedWords(first.Reason, first.Fix, first.Why, first.Field)
			d.State, d.Why = "Can't tell yet", strings.TrimSpace(w.Fix+" "+w.Why)
		}
		out = append(out, d)
	}
	return out
}

// stockPartName names a stock source's parts of one vehicle (partName):
// each by its part code's part type (c), then its stock number.
func (c *codeNamer) stockPartName(_ int, r contract.AcceptanceRowResult) string {
	return partName(c.word(r.Fields["part_code"]), "", r.Fields)
}

// withoutPartners is a with the profiles skip names left out, of its
// scoreboards and of each row's verdicts alike.
func withoutPartners(a contract.Acceptance, skip map[string]string) contract.Acceptance {
	if len(skip) == 0 {
		return a
	}
	keep := func(p string) bool { _, ok := skip[p]; return !ok }
	out := a
	out.Profiles = nil
	for _, p := range a.Profiles {
		if keep(p.Name) {
			out.Profiles = append(out.Profiles, p)
		}
	}
	out.Rows = rowsWithout(a.Rows, skip)
	return out
}

// rowsWithout are rows with the verdicts of the profiles skip names left
// out, in their order; rows itself when skip names none.
func rowsWithout(rows []contract.AcceptanceRowResult, skip map[string]string) []contract.AcceptanceRowResult {
	if len(skip) == 0 {
		return rows
	}
	out := make([]contract.AcceptanceRowResult, len(rows))
	for i, r := range rows {
		r.Verdicts = slices.DeleteFunc(slices.Clone(r.Verdicts), func(v contract.AcceptanceVerdict) bool { _, ok := skip[v.Profile]; return ok })
		out[i] = r
	}
	return out
}

// makeChip is one make of the filter, the vehicles of it, and whether
// it is the one shown.
type makeChip struct {
	Name    string
	Count   int
	Current bool
}

// laneKey is a partner's lane number, as a card's row shows it.
type laneKey struct {
	Name string
	Pos  int
}

// decodedName is a VIN's decode as the landing names it.
type decodedName struct {
	Label, Make, Model, Body string
	Year                     int
}

// decodeNames decodes every VIN of groups, by key.
func (h *Handler) decodeNames(groups []yardGroup) (map[string]decodedName, error) {
	info := h.info()
	out := make(map[string]decodedName, len(groups))
	for _, g := range groups {
		if g.VIN == "" {
			out[g.Key] = decodedName{Label: "Parts with no VIN"}
			continue
		}
		req, err := contract.ParseQuery(g.VIN, nil)
		if err != nil {
			return nil, err
		}
		dec, err := h.b.Decode(req)
		if err != nil {
			return nil, err
		}
		get := func(id int32) string { return strings.TrimSpace(attribute(dec, info.Elements, id)) }
		n := decodedName{Make: get(elementMake), Model: get(elementModel), Body: get(elementBodyClass)}
		var label []string
		if dec.ModelYear.Valid {
			n.Year = int(dec.ModelYear.V)
			label = append(label, strconv.Itoa(n.Year))
		}
		for _, s := range []string{n.Make, n.Model} {
			if s != "" {
				label = append(label, s)
			}
		}
		n.Label = strings.Join(label, " ")
		if n.Label == "" {
			n.Label = "A VIN that names no vehicle"
			if len(g.VIN) < 17 {
				n.Label = "A partial VIN, " + strconv.Itoa(len(g.VIN)) + " of 17"
			}
		}
		out[g.Key] = n
	}
	return out, nil
}

// withVehicle is base, an inventory's query (nil for the Demo Yard),
// with vehicle key.
func withVehicle(base url.Values, key string) url.Values {
	q := url.Values{vehicleParam: {key}}
	for k, v := range base {
		q[k] = v
	}
	return q
}

// vehicleHref is vehicle key's page, of the inventory base names (nil
// for the Demo Yard).
func vehicleHref(base url.Values, key string) string {
	return landingPath + "?" + withVehicle(base, key).Encode()
}

// vehiclesOffered reports whether the landing shows the Demo Yard's
// vehicles: the server holds it and scores it.
func (h *Handler) vehiclesOffered() bool {
	return h.b != nil && demoYardCSV != nil && h.demoYardOffered()
}

// vehicleSet is the vehicles a section draws: their groups, most rows
// first, and their VINs' decodes by group key; the query every link of
// the section keeps, the inventory's; what draws a group's card; and
// the vehicle page of the parts with no VIN, "" for none; and the lanes'
// order, which orders each card's rows.
type vehicleSet struct {
	groups []yardGroup
	names  map[string]decodedName
	base   url.Values
	card   func(g *yardGroup) (vehicleCard, error)
	noVIN  string
	order  []string
	// noun is what the inventory's rows are, in words.
	noun rowNoun
	// skip are the partners that cannot read the inventory
	// (unreadPartners): no card has a row for them.
	skip map[string]string
}

// yardVehicles are the Demo Yard's vehicles, each card scored once.
func (h *Handler) yardVehicles(r *http.Request, skip map[string]string) (*vehicleSet, error) {
	y, err := h.theYard()
	if err != nil {
		return nil, err
	}
	figs := &yardFigs{origin: requestOrigin(r)}
	return &vehicleSet{groups: y.groups, names: y.names, base: url.Values{}, noVIN: vehicleHref(nil, noVIN), skip: skip, card: func(g *yardGroup) (vehicleCard, error) {
		return h.card(r, y, y.names, figs, g, skip)
	}}, nil
}

// stockVehicles are a scored stock source's vehicles, its rows with a
// VIN grouped by it, most rows first, read from its score st, never the
// source. Each card a page shows is its rows' own acceptance, their
// fields sent as rows through the source's vocabularies, which
// stockRequestPath serves; a card opens its vehicle's page, read from
// the same score (stockVehicle).
func (h *Handler) stockVehicles(r *http.Request, input *landingInput, st *stockScore, skip map[string]string) (*vehicleSet, error) {
	set := &vehicleSet{base: url.Values{}}
	for k, v := range input.query {
		set.base[k] = v
	}
	names, err := h.newCodeNamer(input.req.Vocabularies)
	if err != nil {
		return nil, err
	}
	for _, v := range st.vehicles {
		set.groups = append(set.groups, yardGroup{Key: v.vin, VIN: v.vin, Rows: make([]int, len(v.rows))})
	}
	slices.SortStableFunc(set.groups, func(a, b yardGroup) int {
		if c := cmp.Compare(len(b.Rows), len(a.Rows)); c != 0 {
			return c
		}
		return strings.Compare(a.VIN, b.VIN)
	})
	if set.names, err = h.decodeNames(set.groups); err != nil {
		return nil, err
	}
	if set.noun = input.Rows; set.noun.Vehicles() {
		slices.SortStableFunc(set.groups, func(a, b yardGroup) int { return compareVehicles(a, b, set.names) })
	}
	figs := &yardFigs{origin: requestOrigin(r), base: set.base}
	set.skip = skip
	set.card = func(g *yardGroup) (vehicleCard, error) {
		// Its figures are the verdicts the score kept; its request sends
		// the rows again, as the source's.
		rows := st.vehicles[st.byVIN[g.Key]].rows
		figs.note = ""
		if st.selfNamedOf(rows) {
			figs.note = selfNamedNote
		}
		if set.noun.Vehicles() {
			return keptCard(st, set.base, set.names[g.Key], figs, g, set.skip), nil
		}
		return stockCard(withoutPartners(st.answer(rows), set.skip), set.base, set.names[g.Key], figs, g, names), nil
	}
	return set, nil
}

// compareVehicles orders the vehicles of an inventory of vehicles by
// make, model and year as their VINs decode, then VIN; a partial VIN
// and a VIN that decodes no make after every vehicle named.
func compareVehicles(a, b yardGroup, names map[string]decodedName) int {
	na, nb := names[a.Key], names[b.Key]
	unnamed := func(g yardGroup, n decodedName) bool { return len(g.VIN) < 17 || n.Make == "" }
	return cmp.Or(
		cmp.Compare(boolInt(unnamed(a, na)), boolInt(unnamed(b, nb))),
		strings.Compare(strings.ToUpper(na.Make), strings.ToUpper(nb.Make)),
		strings.Compare(strings.ToUpper(na.Model), strings.ToUpper(nb.Model)),
		cmp.Compare(na.Year, nb.Year),
		strings.Compare(a.VIN, b.VIN),
	)
}

// boolInt is 1 for true, 0 for false.
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// keptCard draws the card of g, a vehicle of an inventory of vehicles
// named n, from the verdicts st kept of its rows, never scored again.
// Each partner's row is its state in a word (keptState), and its request
// the vehicle's rows sent as the source's (vehicleRequest), whose answer
// is the same verdicts.
func keptCard(st *stockScore, base url.Values, n decodedName, figs *yardFigs, g *yardGroup, skip map[string]string) vehicleCard {
	c := vehicleCard{Key: g.Key, VIN: g.VIN, Label: n.Label, Body: n.Body, Href: vehicleHref(base, g.Key), Parts: len(g.Rows)}
	rows := st.vehicles[st.byVIN[g.Key]].rows
	for j, name := range st.partners {
		if _, skipped := skip[name]; skipped {
			continue
		}
		cp := cardPartner{Name: name}
		cp.keptState(st, rows, j)
		for _, at := range rows {
			if v, _ := st.fixes.verdictOf(st.codes[int(at)*len(st.partners)+j]); v == contract.VerdictAccepted {
				cp.Ready++
			}
		}
		cp.Total = len(rows)
		cp.Fig = figs.add("This "+n.Label+", ready for "+name, g.Key, profileJQ(name)+" | .parts | {accepted, total}", map[string]int{"accepted": cp.Ready, "total": cp.Total})
		c.Partners = append(c.Partners, cp)
	}
	return c
}

// stockCard draws the card of g, a stock source's vehicle named n, from
// a, its rows' acceptance; base is the source's query, and names names
// its parts.
func stockCard(a contract.Acceptance, base url.Values, n decodedName, figs *yardFigs, g *yardGroup, names *codeNamer) vehicleCard {
	c := vehicleCard{Key: g.Key, VIN: g.VIN, Label: n.Label, Body: n.Body, Href: vehicleHref(base, g.Key), Parts: len(g.Rows)}
	for i, p := range a.Profiles {
		cp := cardPartner{Name: p.Name, Ready: p.Parts.Accepted, Total: p.Parts.Total}
		cp.drawParts(p, a.Rows, i, names.stockPartName, base, g.Key)
		cp.Fig = figs.add("Parts of this "+n.Label+" ready for "+p.Name, g.Key, profileJQ(p.Name)+" | .parts | {accepted, total}", map[string]int{"accepted": p.Parts.Accepted, "total": p.Parts.Total})
		cp.PartsID = cp.Fig.ID + "-parts"
		c.Partners = append(c.Partners, cp)
	}
	return c
}

// newVehicles is the section of set's vehicles q asks: its make and
// page.
func (h *Handler) newVehicles(r *http.Request, q url.Values, set *vehicleSet) (*vehiclesView, error) {
	names := set.names
	// href is the section with v's make and page, the inventory's own
	// query kept.
	href := func(v url.Values) string {
		for k, vs := range set.base {
			v[k] = vs
		}
		if len(v) == 0 {
			return landingPath + "#vehicles"
		}
		return landingPath + "?" + v.Encode() + "#vehicles"
	}
	vv := &vehiclesView{Noun: set.noun, Make: q.Get(vehicleMakeParam), All: href(url.Values{}), NoVINHref: set.noVIN}
	for k, vs := range set.base {
		vv.Hidden = append(vv.Hidden, hiddenField{k, vs[0]})
	}
	slices.SortFunc(vv.Hidden, func(a, b hiddenField) int { return strings.Compare(a.Name, b.Name) })
	for _, g := range set.groups {
		if g.VIN == "" && set.noVIN != "" {
			vv.NoVINs = len(g.Rows)
		}
	}

	// The makes, as the VINs decode, by most vehicles.
	makes := map[string]int{}
	for _, g := range set.groups {
		if g.VIN != "" {
			vv.Vehicles++
		}
		if n := names[g.Key]; g.VIN != "" && n.Make != "" {
			makes[n.Make]++
		}
	}
	for _, m := range slices.SortedFunc(maps.Keys(makes), func(a, b string) int {
		if c := cmp.Compare(makes[b], makes[a]); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	}) {
		vv.Makes = append(vv.Makes, makeChip{Name: m, Count: makes[m], Current: m == vv.Make})
	}
	// Each card's rows stand in the lanes' order, numbered as the lanes
	// are; the key names each number once.
	pos := func(name string) int { return slices.Index(set.order, name) + 1 }
	for _, id := range set.order {
		if _, skipped := set.skip[id]; id != yardLane && !skipped {
			vv.Lanes = append(vv.Lanes, laneKey{id, pos(id)})
		}
	}

	var matched []yardGroup
	for _, g := range set.groups {
		if g.VIN == "" || vv.Make != "" && names[g.Key].Make != vv.Make {
			continue
		}
		matched = append(matched, g)
	}
	vv.Matched = len(matched)
	at := 0
	if p, err := strconv.Atoi(q.Get(vehiclePageParam)); err == nil && p > 1 {
		// Clamped before it is multiplied: no page overflows.
		at = (min(p, len(matched)/cardsPage+2) - 1) * cardsPage
	}
	at = min(at, max(0, (len(matched)-1)/cardsPage*cardsPage))
	shown := matched[at:min(at+cardsPage, len(matched))]
	vv.First, vv.Last = at+1, at+len(shown)
	link := func(n int) string {
		v := url.Values{}
		if vv.Make != "" {
			v.Set(vehicleMakeParam, vv.Make)
		}
		if n > 1 {
			v.Set(vehiclePageParam, strconv.Itoa(n))
		}
		return href(v)
	}
	if at > 0 {
		vv.Prev = link(at / cardsPage)
	}
	if at+cardsPage < len(matched) {
		vv.Next = link(at/cardsPage + 2)
	}
	for i := range shown {
		c, err := set.card(&shown[i])
		if err != nil {
			return nil, err
		}
		for j := range c.Partners {
			c.Partners[j].Pos = pos(c.Partners[j].Name)
			if c.Partners[j].Bar != nil {
				vv.Barred = dotsCap
			}
		}
		slices.SortStableFunc(c.Partners, func(a, b cardPartner) int { return cmp.Compare(a.Pos, b.Pos) })
		vv.Cards = append(vv.Cards, c)
	}
	return vv, nil
}

// card scores g's rows and draws its card.
func (h *Handler) card(r *http.Request, y *yardData, names map[string]decodedName, figs *yardFigs, g *yardGroup, skip map[string]string) (vehicleCard, error) {
	ys, err := h.theYardScore()
	if err != nil {
		return vehicleCard{}, err
	}
	a := withoutPartners(ys.groups[g.Key], skip)
	n := names[g.Key]
	c := vehicleCard{Key: g.Key, VIN: g.VIN, Label: n.Label, Body: n.Body, Href: vehicleHref(nil, g.Key), Parts: len(g.Rows)}
	for i, p := range a.Profiles {
		cp := cardPartner{Name: p.Name, Ready: p.Parts.Accepted, Total: p.Parts.Total}
		cp.drawParts(p, a.Rows, i, y.partName(g), url.Values{}, g.Key)
		what := "Parts of this " + n.Label + " ready for " + p.Name
		if g.VIN == "" {
			what = "Parts with no VIN ready for " + p.Name
		}
		cp.Fig = figs.add(what, g.Key, profileJQ(p.Name)+" | .parts | {accepted, total}", map[string]int{"accepted": p.Parts.Accepted, "total": p.Parts.Total})
		cp.PartsID = cp.Fig.ID + "-parts"
		c.Partners = append(c.Partners, cp)
	}
	return c, nil
}

// partName names the parts of g's rows, by their place in g (partName):
// the yard's word for each, its vehicle when g is the parts with no VIN,
// each on a vehicle of its own, and its stock number.
func (y *yardData) partName(g *yardGroup) func(ri int, r contract.AcceptanceRowResult) string {
	return func(ri int, r contract.AcceptanceRowResult) string {
		vehicle := ""
		if g.VIN == "" {
			vehicle = cmp.Or(rowVehicle(r.Fields), noVehicle)
		}
		return partName(y.parts[g.Rows[ri]], vehicle, r.Fields)
	}
}

// vehicleView is one vehicle's page.
type vehicleView struct {
	// Noun is what the inventory's rows are, in words.
	Noun       rowNoun
	Nav        landingNav
	Back       string
	Card       vehicleCard
	Decoded    decodedName
	DecodeHref string
	Locations  string
	Partners   []partnerCol
	Parts      []partRow
	Fixes      []fixItem
	Undecided  []fixItem
	// UndecidedFrom is the first undecided item's number: the fixes and
	// the undecided items are numbered as one list.
	UndecidedFrom int
	ReadyAll      int
	ReadyAllFig   *yardFig
	// One is a page that holds one vehicle of an inventory of vehicles:
	// no count of one, each partner's state in a word (#521).
	One     bool
	Request vehicleRequest
	// Demo marks the Demo Yard's vehicle, every value of it invented.
	Demo bool
	// Found is the search the parts with no VIN are narrowed to, "" for
	// none; then All is the page of them all, and Of how many they are.
	Found, All string
	Of         int
	// First and Last are the place of the first and last part Parts
	// draws, from 1, vehiclePartsPage at a time; Prev and Next the pages
	// before and after it, "" for none.
	First, Last int
	Prev, Next  string
	footView
}

// landingNav is the landing's header links: the visitor's own files,
// where they can load, the API's documentation, and Search: the results
// page's link, and the palette's results (SearchFrag) over SearchOf, the
// inventory in words; "" where there is none to search.
type landingNav struct {
	Files                        bool
	APIDocs                      string
	Search, SearchFrag, SearchOf string
	// SearchHidden is the inventory's query, which the palette's form
	// sends with its words to the results page.
	SearchHidden []hiddenField
}

// partnerCol is one partner's column: the vehicle in its language and its
// parts ready.
type partnerCol struct {
	Name         string
	Vehicle      []nameKV
	Ready, Total int
	Dollars      string
	Fig          *yardFig
	// Verdict, State and Why are the partner's state for a page that
	// holds one vehicle (One), in the words its card says it in (#521).
	Verdict, State, Why string
}

// nameKV is one field of an entry in a partner's vocabulary.
type nameKV struct{ Key, Value string }

// partRow is one part of the vehicle: the yard's words, then each
// partner's. Href opens it in the landing's lanes (?row=). A part ready
// for every partner (AllReady) is one cell, its partners named in
// Partners.
type partRow struct {
	Word, Stock, Code, Interchange, Grade, Price, Side string
	// Vehicle is a part with no VIN's own vehicle, in words.
	Vehicle  string
	Href     string
	Cells    []partCell
	AllReady bool
	Partners string
}

// partCell is one part for one partner: ready with its name there, not
// yet with what would make it ready, or undecided with why. FixN is the
// number of its first fix in the page's list.
type partCell struct {
	Partner, Verdict string
	Names            []nameKV
	Fix, Why         string
	More, FixN       int
	Fig              *yardFig
}

// fixItem is one fix and, by partner, the parts it would make ready; N
// is its number, which the cells it holds back link to.
type fixItem struct {
	Fix          string
	N            int
	Total, Maybe int
	Partners     []fixPartner
}

// fixPartner is a fix's parts for one partner: those it alone holds back
// (Ready), those it alone holds back while a rule is undecided (Maybe),
// and those that need another fix too (Behind). Parts are the words of
// the first two.
type fixPartner struct {
	Name                     string
	Ready, Maybe, Behind     int
	Parts                    []string
	Fig, MaybeFig, BehindFig *yardFig
}

// vehicleRequest is the vehicle's request in full, for developers.
type vehicleRequest struct {
	// Note is what the request says beside it, "" for nothing.
	Note      string
	Body      string
	JSON      template.HTML
	Curl, MCP string
}

// entriesKV are a verdict's names as the lanes label them: a vocabulary
// entry's fields each by its label (vocabFieldLabel), a vehicle on vPIC
// as its make and model (an extension model's names as its lane says
// them, namesText), a part on a spine as its part type, by name or id.
func entriesKV(n contract.AcceptanceNames) []nameKV {
	var out []nameKV
	for _, e := range n.Entries {
		for _, k := range slices.Sorted(maps.Keys(e)) {
			out = append(out, nameKV{vocabFieldLabel(k), e[k]})
		}
	}
	if slices.ContainsFunc(n.Spine, func(s contract.SpineEntry) bool { return s.Spine == "" }) {
		v := cmp.Or(vehicleName(n.Spine, contract.Null[int32]{}, nil), namesText(contract.AcceptanceNames{Spine: n.Spine}))
		if i := slices.IndexFunc(n.Spine, func(s contract.SpineEntry) bool { return s.Model != 0 }); v == "" && i >= 0 {
			v = "model " + strconv.Itoa(int(n.Spine[i].Model))
		}
		return append(out, nameKV{"Vehicle on vPIC", v})
	}
	for _, s := range n.Spine {
		out = append(out, nameKV{"Part type", cmp.Or(s.Name, s.ID)})
	}
	return out
}

// vehicle is GET /?vehicle=<key>: one vehicle's parts by partner, the
// Demo Yard's, or with source=, a stock source's (stockVehicle).
func (h *Handler) vehicle(r *http.Request, q url.Values) (view, error) {
	if q.Get("source") != "" {
		return h.stockVehicle(r, q)
	}
	key := q.Get(vehicleParam)
	if !h.vehiclesOffered() {
		return view{}, &pageError{Status: http.StatusNotFound, Message: "This nitrovin holds no Demo Yard: nitrovin serve --seed does."}
	}
	y, err := h.theYard()
	if err != nil {
		return view{}, err
	}
	names := y.names
	all := y.group(key)
	if all == nil {
		return view{}, &pageError{Status: http.StatusNotFound, Message: "The Demo Yard holds no vehicle " + strconv.Quote(key) + "."}
	}
	// The parts with no VIN a search found are those alone, scored as
	// their own request.
	find := strings.TrimSpace(q.Get(searchParam))
	g, err := h.foundGroup(all, find)
	if err != nil {
		return view{}, err
	}
	if g == all {
		find = ""
	}
	figs := &yardFigs{origin: requestOrigin(r), here: true, find: find}
	req := y.request(g)
	ys, err := h.theYardScore()
	if err != nil {
		return view{}, err
	}
	answer := ys.groups[key]
	if find != "" {
		if answer, err = h.p.Acceptance(r.Context(), req); err != nil {
			return view{}, err
		}
	}
	// A partner that cannot read the yard is in no count of its own.
	demo, err := h.landingDemo(demoYard)
	if err != nil {
		return view{}, err
	}
	specs, err := h.laneSpecs(demo, ys.answer.Profiles)
	if err != nil {
		return view{}, err
	}
	skip := unreadPartners(specs, ys.answer.Profiles)
	a := withoutPartners(answer, skip)
	info := h.info()
	card, err := h.card(r, y, names, &yardFigs{origin: figs.origin}, all, skip)
	if err != nil {
		return view{}, err
	}
	card.Parts = len(g.Rows)
	n := names[key]
	p := &vehicleView{Nav: h.navOf(&info, demo), Back: landingPath + "#vehicles", Card: card, Decoded: n, Demo: true, footView: footOf(&info)}
	if find != "" {
		p.Found, p.All, p.Of = find, vehicleHref(nil, key), len(all.Rows)
	}
	locs := map[string]bool{}
	for _, i := range g.Rows {
		if l := y.rows[i].Fields["location"]; l != "" {
			locs[l] = true
		}
	}
	p.Locations = strings.Join(slices.Sorted(maps.Keys(locs)), ", ")
	label := n.Label
	if g.VIN == "" {
		label = "the parts with no VIN"
	}
	// Each part opens in the lanes, on the Demo Yard: the only inventory
	// its vehicles' pages read.
	yardInput := &landingInput{query: url.Values{"demo": {demoYard}}}
	parts := make([]vehiclePart, len(g.Rows))
	for ri, i := range g.Rows {
		parts[ri] = vehiclePart{word: partWord(y.parts[i], y.rows[i].Fields), href: yardInput.href(i) + "#part"}
	}
	if err := fillVehicle(p, q, a, skip, key, g.VIN, label, parts, figs, req); err != nil {
		return view{}, err
	}
	title := n.Label
	if g.VIN == "" {
		title = "Parts with no VIN"
	}
	return view{title: title + " in the Demo Yard", template: "vehicle", data: p}, nil
}

// stockVehicle is GET /?source=<name>&vehicle=<VIN>: a stock source's
// vehicle's page, as the Demo Yard's is drawn, read from its kept score:
// the vehicle's rows sent as its card sends them, never the source read.
// A source with no score kept has none, and says to score it first.
func (h *Handler) stockVehicle(r *http.Request, q url.Values) (view, error) {
	key := q.Get(vehicleParam)
	in, err := h.inventoryInputsOf()
	if err != nil {
		return view{}, err
	}
	input, err := h.landingSource(q, in)
	if err != nil {
		return view{}, err
	}
	st, i, err := h.keptVehicle(input, key)
	if err != nil {
		return view{}, err
	}
	// Its figures are its rows' verdicts as the score read them; its
	// request sends the rows again, as the source's (asRows).
	req := st.vehicleRequest(input, i)
	specs, err := h.laneSpecs(input, st.profiles)
	if err != nil {
		return view{}, err
	}
	skip := unreadPartners(specs, st.profiles)
	a := withoutPartners(st.answer(st.vehicles[i].rows), skip)
	note := ""
	if st.selfNamedOf(st.vehicles[i].rows) {
		note = selfNamedNote
	}
	names, err := h.decodeNames([]yardGroup{{Key: key, VIN: key}})
	if err != nil {
		return view{}, err
	}
	codes, err := h.newCodeNamer(input.req.Vocabularies)
	if err != nil {
		return view{}, err
	}
	n, v := names[key], st.vehicles[i]
	g := &yardGroup{Key: key, VIN: key, Rows: make([]int, len(v.rows))}
	info := h.info()
	p := &vehicleView{Noun: input.Rows, Nav: h.navOf(&info, input), Back: landingPath + "?" + input.query.Encode() + "#vehicles", Card: stockCard(a, input.query, n, &yardFigs{origin: requestOrigin(r), base: input.query, note: note}, g, codes), Decoded: n, footView: footOf(&info)}
	// Each part opens in the lanes by its fields, as the source's parts
	// do: a row of a source is never read again.
	parts := make([]vehiclePart, len(v.rows))
	for ri, at := range v.rows {
		f := st.linkFields(int(at))
		word := partWord(codes.word(f["part_code"]), f)
		if input.Rows.Vehicles() {
			// A row of an inventory of vehicles is this vehicle.
			word = cmp.Or(f["stock_number"], "This vehicle")
		}
		parts[ri] = vehiclePart{word: word, href: input.fieldsHref(f, specs) + "#part"}
	}
	figs := &yardFigs{origin: requestOrigin(r), here: true, base: input.query, note: note}
	if err := fillVehicle(p, q, a, skip, key, key, n.Label, parts, figs, req); err != nil {
		return view{}, err
	}
	p.Request.Note = note
	return view{title: n.Label + " in " + input.Label, template: "vehicle", data: p}, nil
}

// keptVehicle is vehicle key of input's kept score, and its place among
// the score's vehicles; a pageError when no score is kept, saying to
// score the source first, or when the score holds no such vehicle.
func (h *Handler) keptVehicle(input *landingInput, key string) (*stockScore, int, error) {
	st := h.kept.get(input.query.Encode())
	if st == nil {
		return nil, 0, &pageError{Status: http.StatusNotFound, Message: "No score of " + input.Label + " is kept: score it on the page first."}
	}
	i, ok := st.byVIN[key]
	if !ok {
		return nil, 0, &pageError{Status: http.StatusNotFound, Message: fmt.Sprintf("The score of %s holds no vehicle %q.", input.Label, key)}
	}
	return st, i, nil
}

// vehiclePart is one part as a vehicle's page names and opens it: its
// type in words (partWord), and its place in the lanes.
type vehiclePart struct{ word, href string }

// fillVehicle draws p, vehicle key's page (vin "" for the parts with no
// VIN), its figures saying it as label: a's partners and parts, part i
// a's row i as parts[i] names it, the fixes and what a partner can't
// tell yet, the page of its parts q asks, and req, the request every
// figure answers, which figs serve. a holds no partner skip names, whose
// verdicts req's answer still holds.
func fillVehicle(p *vehicleView, q url.Values, a contract.Acceptance, skip map[string]string, key, vin, label string, parts []vehiclePart, figs *yardFigs, req contract.AcceptanceRequest) error {
	// of is what the figures are of: the vehicle's parts, or the rows of
	// a vehicle of an inventory of vehicles.
	of, priced := "Parts of "+label, ", and their list price"
	if p.Noun.Vehicles() {
		of, priced = "Rows of "+label, ""
	}
	p.One = p.Noun.Vehicles() && p.Card.Parts == 1 && len(a.Rows) == 1
	if vin != "" {
		p.DecodeHref = "/v1/decode/" + url.PathEscape(vin)
	}
	for i, pr := range a.Profiles {
		col := partnerCol{Name: pr.Name, Ready: pr.Parts.Accepted, Total: pr.Parts.Total}
		if p.One {
			d := newDots(a.Rows, i, func(int, contract.AcceptanceRowResult) string { return "" })[0]
			col.Verdict, col.State, col.Why = d.Verdict, d.State, d.Why
		}
		var dollars *contract.Dollars
		if pr.Dollars != nil {
			col.Dollars = wholeMoney(pr.Dollars.Accepted) + " of " + wholeMoney(pr.Dollars.Total) + " list"
			dollars = &pr.Dollars.Accepted
		}
		col.Fig = figs.add(of+" ready for "+pr.Name+priced, key,
			profileJQ(pr.Name)+" | {parts: .parts.accepted, of: .parts.total, dollars: .dollars.accepted}",
			map[string]any{"parts": pr.Parts.Accepted, "of": pr.Parts.Total, "dollars": dollars})
		// The vehicle in the partner's language: the first row that
		// reaches it. Parts with no VIN are on many: each says its own.
		for _, row := range a.Rows {
			if vin == "" {
				break
			}
			if kv := entriesKV(row.Verdicts[i].Vehicle); len(kv) > 0 {
				col.Vehicle = kv
				break
			}
		}
		p.Partners = append(p.Partners, col)
	}

	type fixKey struct{ fix, partner string }
	fixes := map[fixKey]*fixPartner{}
	undecided := map[fixKey]*fixPartner{}
	// undPicks are, by undecided fix, the jq that picks its rules.
	undPicks := map[fixKey][]string{}
	var fixOrder, undOrder []fixKey
	for ri, row := range a.Rows {
		pr := partRow{Word: parts[ri].word, Stock: row.Fields["stock_number"], Code: row.Fields["part_code"], Interchange: row.Fields["interchange"], Grade: row.Fields["grade"], Side: row.Fields["side"], Href: parts[ri].href}
		if vin == "" {
			pr.Vehicle = cmp.Or(rowVehicle(row.Fields), noVehicle)
		}
		if v, ok := row.Fields["price"]; ok {
			if d, err := contract.AcceptancePrice(v); err == nil {
				pr.Price = money(d)
			}
		}
		ready := true
		for _, v := range row.Verdicts {
			cell := partCell{Partner: v.Profile, Verdict: v.Verdict}
			what := pr.Word
			if pr.Stock != "" {
				what += " (" + pr.Stock + ")"
			}
			switch v.Verdict {
			case contract.VerdictAccepted:
				cell.Names = entriesKV(v.Part)
				if vin == "" {
					// Its own vehicle, in the partner's words.
					cell.Names = append(entriesKV(v.Vehicle), cell.Names...)
				}
			case contract.VerdictDropped:
				ready = false
				cell.Fix, cell.More = v.Reasons[0].Fix, len(v.Reasons)-1
				for _, hit := range v.Reasons {
					k := fixKey{hit.Fix, v.Profile}
					fp := fixes[k]
					if fp == nil {
						fp = &fixPartner{Name: v.Profile}
						fixes[k] = fp
						fixOrder = append(fixOrder, k)
					}
					switch {
					case len(v.Reasons) > 1:
						fp.Behind++
					case len(v.Undecided) == 0:
						fp.Ready++
						fp.Parts = append(fp.Parts, pr.Word)
					default:
						fp.Maybe++
						fp.Parts = append(fp.Parts, pr.Word)
					}
				}
			case contract.VerdictUnknown:
				ready = false
				first := v.Undecided[0]
				w := undecidedWords(first.Reason, first.Fix, first.Why, first.Field)
				cell.Fix, cell.Why = w.Fix, w.Why
				for _, hit := range undecidedShown(v) {
					// A fix in the page's words, which the answer's
					// rules say by reason and why.
					k := fixKey{undecidedWords(hit.Reason, hit.Fix, hit.Why, hit.Field).Fix, v.Profile}
					fp := undecided[k]
					if fp == nil {
						fp = &fixPartner{Name: v.Profile}
						undecided[k] = fp
						undOrder = append(undOrder, k)
					}
					pick := "(.reason == " + strconv.Quote(hit.Reason) + " and (.why // \"\") == " + strconv.Quote(hit.Why) + ")"
					if !slices.Contains(undPicks[k], pick) {
						undPicks[k] = append(undPicks[k], pick)
					}
					fp.Ready++
					fp.Parts = append(fp.Parts, pr.Word)
				}
			}
			cell.Fig = figs.add(what+" for "+v.Profile, key, ".rows["+strconv.Itoa(ri)+"].verdicts[] | select(.profile == "+strconv.Quote(v.Profile)+") | {profile, verdict, part, reasons: [.reasons[].fix], undecided: [.undecided[].fix]}",
				verdictSummary(v))
			pr.Cells = append(pr.Cells, cell)
		}
		if ready {
			p.ReadyAll++
			// Ready for every partner: one cell says so.
			pr.AllReady = true
			names := make([]string, len(pr.Cells))
			for i, c := range pr.Cells {
				names[i] = c.Partner
			}
			pr.Partners = strings.Join(names, ", ")
		}
		p.Parts = append(p.Parts, pr)
	}
	every := `.verdicts[]`
	if len(skip) > 0 {
		// Only the partners that read the yard count.
		quoted := make([]string, len(a.Profiles))
		for i, pr := range a.Profiles {
			quoted[i] = strconv.Quote(pr.Name)
		}
		every = `.verdicts[] | select(.profile | IN(` + strings.Join(quoted, ", ") + `))`
	}
	p.ReadyAllFig = figs.add(of+" ready for every partner", key,
		`[.rows[] | select(all(`+every+`; .verdict == "accepted"))] | length`, p.ReadyAll)

	group := func(m map[fixKey]*fixPartner, order []fixKey, und bool) []fixItem {
		var out []fixItem
		at := map[string]int{}
		for _, k := range order {
			fp := m[k]
			partner, fix := strconv.Quote(k.partner), strconv.Quote(k.fix)
			switch {
			case und:
				fp.Fig = figs.add(of+" "+k.partner+" cannot decide until this is done", key,
					`[.rows[].verdicts[] | select(.profile == `+partner+` and .verdict == "unknown" and any(.undecided[]; `+strings.Join(undPicks[k], " or ")+`))] | length`, fp.Ready)
			default:
				if fp.Ready > 0 {
					fp.Fig = figs.add(of+" this fix alone would make ready for "+k.partner, key,
						`[.rows[].verdicts[] | select(.profile == `+partner+` and (.reasons | map(.fix)) == [`+fix+`] and .undecided == [])] | length`, fp.Ready)
				}
				if fp.Maybe > 0 {
					fp.MaybeFig = figs.add(of+" "+k.partner+" decides again once this alone is done: a rule it could not decide is left", key,
						`[.rows[].verdicts[] | select(.profile == `+partner+` and (.reasons | map(.fix)) == [`+fix+`] and .undecided != [])] | length`, fp.Maybe)
				}
				if fp.Behind > 0 {
					fp.BehindFig = figs.add(of+" that need this fix and another for "+k.partner, key,
						`[.rows[].verdicts[] | select(.profile == `+partner+` and any(.reasons[]; .fix == `+fix+`) and (.reasons | length) > 1)] | length`, fp.Behind)
				}
			}
			j, ok := at[k.fix]
			if !ok {
				j = len(out)
				at[k.fix] = j
				out = append(out, fixItem{Fix: k.fix})
			}
			out[j].Partners = append(out[j].Partners, *fp)
			out[j].Total += fp.Ready
			out[j].Maybe += fp.Maybe
		}
		slices.SortStableFunc(out, func(a, b fixItem) int {
			if c := cmp.Compare(b.Total, a.Total); c != 0 {
				return c
			}
			return cmp.Compare(b.Maybe, a.Maybe)
		})
		return out
	}
	p.Fixes = group(fixes, fixOrder, false)
	p.Undecided = group(undecided, undOrder, true)
	// The fixes and what a partner can't tell are numbered as one list,
	// and each cell a fix holds back links to its number.
	fixN, undN := map[string]int{}, map[string]int{}
	for i := range p.Fixes {
		p.Fixes[i].N = i + 1
		fixN[p.Fixes[i].Fix] = i + 1
	}
	p.UndecidedFrom = len(p.Fixes) + 1
	for i := range p.Undecided {
		p.Undecided[i].N = p.UndecidedFrom + i
		undN[p.Undecided[i].Fix] = p.UndecidedFrom + i
	}
	for i := range p.Parts {
		for j := range p.Parts[i].Cells {
			c := &p.Parts[i].Cells[j]
			switch c.Verdict {
			case contract.VerdictDropped:
				c.FixN = fixN[c.Fix]
			case contract.VerdictUnknown:
				c.FixN = undN[c.Fix]
			}
		}
	}
	// The table draws a page of the parts; the fixes stay the whole
	// vehicle's.
	at, end := pageOf(q, len(p.Parts), vehiclePartsPage)
	if at > 0 {
		p.Prev = landingPath + "?" + withPage(q, at/vehiclePartsPage).Encode() + "#parts"
	}
	if end < len(p.Parts) {
		p.Next = landingPath + "?" + withPage(q, at/vehiclePartsPage+2).Encode() + "#parts"
	}
	p.Parts, p.First, p.Last = p.Parts[at:end], at+1, end

	body, err := acceptanceJSON(req)
	if err != nil {
		return err
	}
	if p.Request.JSON, err = indentText(body); err != nil {
		return err
	}
	p.Request.Body = vehicleRequestHref(figs.base, key, figs.find)
	p.Request.Curl, p.Request.MCP = figs.commands(p.Request.Body, ".")
	return nil
}

// Facts are the part's yard facts in one run of words, so a screen
// reader hears them as one: its stock number, part code, interchange
// number, grade, side and price.
func (p partRow) Facts() string {
	grade := ""
	if p.Grade != "" {
		grade = "grade " + p.Grade
	}
	var out []string
	for _, f := range []string{p.Stock, p.Code, p.Interchange, grade, p.Side, p.Price} {
		if f != "" {
			out = append(out, f)
		}
	}
	return strings.Join(out, " · ")
}

// verdictSummary is a verdict as its figure's jq picks it out.
func verdictSummary(v contract.AcceptanceVerdict) any {
	fixes := func(hits []contract.AcceptanceRuleHit) []string {
		out := []string{}
		for _, h := range hits {
			out = append(out, h.Fix)
		}
		return out
	}
	return struct {
		Profile   string                   `json:"profile"`
		Verdict   string                   `json:"verdict"`
		Part      contract.AcceptanceNames `json:"part"`
		Reasons   []string                 `json:"reasons"`
		Undecided []string                 `json:"undecided"`
	}{v.Profile, v.Verdict, v.Part, fixes(v.Reasons), fixes(v.Undecided)}
}

// yardRequest is GET /ui/yard/request: one vehicle's acceptance request
// body, as JSON.
func (h *Handler) yardRequest(r *http.Request) (view, error) {
	if !h.vehiclesOffered() {
		return view{}, &pageError{Status: http.StatusNotFound, Message: "This nitrovin holds no Demo Yard: nitrovin serve --seed does."}
	}
	y, err := h.theYard()
	if err != nil {
		return view{}, err
	}
	key := r.URL.Query().Get(vehicleParam)
	g := y.group(key)
	if g == nil {
		return view{}, &pageError{Status: http.StatusNotFound, Message: fmt.Sprintf("The Demo Yard holds no vehicle %q.", key)}
	}
	if g, err = h.foundGroup(g, r.URL.Query().Get(searchParam)); err != nil {
		return view{}, err
	}
	body, err := acceptanceJSON(y.request(g))
	if err != nil {
		return view{}, err
	}
	return view{raw: body, rawType: "application/json"}, nil
}

// errFileVehicles answers a vehicle's page or parts asked of a visitor's
// file (file=): its landing draws no vehicles, and the Demo Yard's are
// no answer for it.
var errFileVehicles = &pageError{Status: http.StatusNotFound, Message: "A file of your own has no vehicles' pages: its parts are on its landing."}

// vehiclePartsView is one partner's parts of one vehicle, a page of
// them (vehicleParts): the vehicle, the partner's figure, the page's
// parts, where the pages before and after it are, as a page (Prev,
// Next) and as the list alone (PrevFrag, NextFrag), and the same list
// for the vehicle's other partners.
type vehiclePartsView struct {
	Label, VIN, Partner string
	Ready, Total        int
	Items               []partDot
	// N is how many parts the vehicle has; First and Last the place of
	// this page's first and last, from 1.
	N, First, Last                 int
	Prev, Next, PrevFrag, NextFrag string
	Others                         []partnerLink
	Back                           string
	// Body is the vehicle's request body, whose answer every figure and
	// state of the page is, and JQ what picks the partner's figure.
	Body, JQ string
	Nav      landingNav
	footView
}

// partnerLink is a partner's list of the same parts.
type partnerLink struct{ Name, Href string }

// vehicleParts is one partner's parts of one vehicle, each with its
// state and its fix or why, vehiclePartsPage at a time: GET
// /?…&vehicle=<key>&partner=<name>[&page=<n>], a page of its own, the
// link a score past dotsCap is without a script; and the same query at
// vehiclePartsPath (frag), the list alone, which landing.js fetches into
// the score's popover. A stock source's are its kept score's: the
// vehicle's rows sent as its card sends them, never the source read; a
// source with no score kept has none.
func (h *Handler) vehicleParts(r *http.Request, q url.Values, frag bool) (view, error) {
	if q.Has("file") {
		return view{}, errFileVehicles
	}
	key, partner := q.Get(vehicleParam), q.Get(partnerParam)
	info := h.info()
	v := &vehiclePartsView{Partner: partner, footView: footOf(&info)}
	var (
		a    contract.Acceptance
		name func(ri int, r contract.AcceptanceRowResult) string
		base url.Values
		// skip are the partners that cannot read the inventory, which
		// no card has a row for (unreadPartners).
		skip map[string]string
	)
	if q.Get("source") != "" {
		in, err := h.inventoryInputsOf()
		if err != nil {
			return view{}, err
		}
		input, err := h.landingSource(q, in)
		if err != nil {
			return view{}, err
		}
		st, i, err := h.keptVehicle(input, key)
		if err != nil {
			return view{}, err
		}
		a = st.answer(st.vehicles[i].rows)
		specs, err := h.laneSpecs(input, st.profiles)
		if err != nil {
			return view{}, err
		}
		skip = unreadPartners(specs, st.profiles)
		names, err := h.decodeNames([]yardGroup{{Key: key, VIN: key}})
		if err != nil {
			return view{}, err
		}
		codes, err := h.newCodeNamer(input.req.Vocabularies)
		if err != nil {
			return view{}, err
		}
		v.Label, v.VIN, v.Nav, v.Body = names[key].Label, key, h.navOf(&info, input), vehicleRequestHref(input.query, key, "")
		name, base = codes.stockPartName, input.query
	} else {
		if !h.vehiclesOffered() {
			return view{}, &pageError{Status: http.StatusNotFound, Message: "This nitrovin holds no Demo Yard: nitrovin serve --seed does."}
		}
		y, err := h.theYard()
		if err != nil {
			return view{}, err
		}
		g := y.group(key)
		if g == nil {
			return view{}, &pageError{Status: http.StatusNotFound, Message: "The Demo Yard holds no vehicle " + strconv.Quote(key) + "."}
		}
		ys, err := h.theYardScore()
		if err != nil {
			return view{}, err
		}
		demo, err := h.landingDemo(demoYard)
		if err != nil {
			return view{}, err
		}
		specs, err := h.laneSpecs(demo, ys.answer.Profiles)
		if err != nil {
			return view{}, err
		}
		skip = unreadPartners(specs, ys.answer.Profiles)
		a, name, base = ys.groups[key], y.partName(g), url.Values{}
		v.Label, v.VIN, v.Nav, v.Body = y.names[key].Label, g.VIN, h.navOf(&info, demo), vehicleRequestHref(nil, key, "")
	}
	a = withoutPartners(a, skip)
	pi := slices.IndexFunc(a.Profiles, func(p contract.AcceptanceProfile) bool { return p.Name == partner })
	if pi < 0 {
		return view{}, &pageError{Status: http.StatusNotFound, Message: "No partner " + strconv.Quote(partner) + " scores " + v.Label + "."}
	}
	p := a.Profiles[pi]
	v.Ready, v.Total, v.N, v.JQ = p.Parts.Accepted, p.Parts.Total, len(a.Rows), profileJQ(partner)+" | .parts | {accepted, total}"
	for _, o := range a.Profiles {
		if o.Name != partner {
			v.Others = append(v.Others, partnerLink{o.Name, landingPath + "?" + vehiclePartsQuery(base, key, o.Name, 1)})
		}
	}
	at, end := pageOf(q, v.N, vehiclePartsPage)
	v.Items = newDots(a.Rows[at:end], pi, func(ri int, r contract.AcceptanceRowResult) string { return name(at+ri, r) })
	v.First, v.Last = at+1, end
	link := func(n int) (string, string) {
		q := vehiclePartsQuery(base, key, partner, n)
		return landingPath + "?" + q, vehiclePartsPath + "?" + q
	}
	if at > 0 {
		v.Prev, v.PrevFrag = link(at / vehiclePartsPage)
	}
	if end < v.N {
		v.Next, v.NextFrag = link(at/vehiclePartsPage + 2)
	}
	v.Back = landingPath + "#vehicles"
	if len(base) > 0 {
		v.Back = landingPath + "?" + base.Encode() + "#vehicles"
	}
	if frag {
		var b strings.Builder
		if err := tpl.ExecuteTemplate(&b, "vparts-page", v); err != nil {
			return view{}, err
		}
		return view{raw: []byte(b.String()), rawType: "text/html; charset=utf-8"}, nil
	}
	return view{title: v.Label + " · its parts for " + partner, template: "vehicle-parts", data: v, robots: true}, nil
}

// pageOf is where the page q asks (vehiclePageParam) of n things, size
// a page, starts and ends: the first page for none, the last for one
// past it, clamped before it is multiplied, so no index overflows.
func pageOf(q url.Values, n, size int) (at, end int) {
	if p, err := strconv.Atoi(q.Get(vehiclePageParam)); err == nil && p > 1 {
		at = (min(p, n/size+2) - 1) * size
	}
	at = min(at, max(0, (n-1)/size*size))
	return at, min(at+size, n)
}
