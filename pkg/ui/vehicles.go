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
// dashed ring can't tell yet. A make filter, a search and pages narrow
// them. A Demo Yard card opens its vehicle's page (?vehicle=<VIN>), its
// parts in every partner's language; a stock source's opens its VIN in
// the lanes, since the source is scored only when Score it asks.
//
// Every figure is one acceptance request's answer, scored as
// /v1/acceptance scores it: the vehicle's own rows for a vehicle's
// figures. Its request is one press away, a popover naming the request's
// body, served at yardRequestPath, the jq of the figure in the answer, and
// the same call over /v1 and over MCP.

const (
	// yardRequestPath serves an acceptance request's body as JSON: the
	// Demo Yard's (no parameter) or one vehicle's (vehicle=<key>).
	yardRequestPath  = "/ui/yard/request"
	vehicleParam     = "vehicle"
	vehicleMakeParam = "make"
	vehicleFindParam = "q"
	vehiclePageParam = "page"
	// noVIN keys the yard's rows that carry no VIN; no VIN has a hyphen.
	noVIN = "no-vin"
	// cardsPage is how many vehicles the landing shows at a time.
	cardsPage = 12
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

// readYard reads the Demo Yard as /ui/inventory?demo= reads it: its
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
// the whole yard's answer with every row, and each vehicle's own answer,
// by group key. Neither can change while the server runs: the yard is
// the build's, and the profiles and vocabularies are loaded once (ADR
// 0011).
type yardScored struct {
	answer contract.Acceptance
	groups map[string]contract.Acceptance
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
	s := &yardScored{answer: a, groups: make(map[string]contract.Acceptance, len(y.groups))}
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
	// Curl and MCP make the request over /v1 and over MCP, and pick the
	// figure out.
	Curl, MCP string
}

// yardFigs numbers a page's figures and writes their commands.
type yardFigs struct {
	origin string
	n      int
}

func (f *yardFigs) add(what, key, jq string, value any) *yardFig {
	f.n++
	v, err := compactJSON(value)
	if err != nil { // the answer's own values: unreachable
		panic(err)
	}
	fig := &yardFig{ID: "rq" + strconv.Itoa(f.n), What: what, JQ: jq, Value: v}
	fig.Body, fig.Curl, fig.MCP = f.commands(key, jq)
	return fig
}

// commands are the body's URL of key's request, and the shell pipelines
// that send it to /v1/acceptance and to /mcp's acceptance tool, and pick
// jq out of the answer.
func (f *yardFigs) commands(key, jq string) (body, curl, mcp string) {
	body = yardRequestPath + "?" + url.Values{vehicleParam: {key}}.Encode()
	get := "curl -s " + shellQuote(f.origin+body)
	curl = get + " |\n  curl -s -H 'Content-Type: application/json' --data-binary @- " + f.origin + "/v1/acceptance |\n  jq " + shellQuote(jq)
	mcp = get + " |\n  jq '{jsonrpc: \"2.0\", id: 1, method: \"tools/call\", params: {name: \"acceptance\", arguments: .}}' |\n" +
		"  curl -s -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' --data-binary @- " + f.origin + "/mcp |\n  jq " + shellQuote(".result.structuredContent | "+jq)
	return body, curl, mcp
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
// inventory's own fields, which its search keeps.
type vehiclesView struct {
	Hidden               []hiddenField
	Makes                []makeChip
	Make, Find, All      string
	Cards                []vehicleCard
	First, Last, Matched int
	Prev, Next           string
	NoVINs               int
	NoVINHref            string
}

// vehicleCard is one vehicle: its decoded name, its parts, and for each
// partner which of them are ready.
type vehicleCard struct {
	Key, VIN, Label, Body, Href string
	Parts                       int
	Partners                    []cardPartner
	// InLanes marks a card whose heading opens its VIN in the lanes, not
	// a vehicle's page: a stock source's.
	InLanes bool
}

// cardPartner is one partner's row of a card: a dot a part, in the
// vehicle's row order.
type cardPartner struct {
	Name         string
	Ready, Total int
	Dots         []string
	Fig          *yardFig
}

// makeChip is one make of the filter.
type makeChip struct {
	Name, Href string
	Count      int
	Current    bool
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

func vehicleHref(key string) string {
	return homePath + "?" + url.Values{vehicleParam: {key}}.Encode()
}

// vehiclesOffered reports whether the landing shows the Demo Yard's
// vehicles: the server holds it and scores it.
func (h *Handler) vehiclesOffered() bool {
	return h.b != nil && demoYardCSV != nil && h.demoYardOffered()
}

// vehicleSet is the vehicles a section draws: their groups, most rows
// first, and their VINs' decodes by group key; the query every link of
// the section keeps, the inventory's; what draws a group's card; and
// the vehicle page of the parts with no VIN, "" for none.
type vehicleSet struct {
	groups []yardGroup
	names  map[string]decodedName
	base   url.Values
	card   func(g *yardGroup) (vehicleCard, error)
	noVIN  string
}

// yardVehicles are the Demo Yard's vehicles, each card scored once.
func (h *Handler) yardVehicles(r *http.Request) (*vehicleSet, error) {
	y, err := h.theYard()
	if err != nil {
		return nil, err
	}
	figs := &yardFigs{origin: requestOrigin(r)}
	return &vehicleSet{groups: y.groups, names: y.names, base: url.Values{}, noVIN: vehicleHref(noVIN), card: func(g *yardGroup) (vehicleCard, error) {
		return h.card(r, y, y.names, figs, g)
	}}, nil
}

// stockVehicles are a scored stock source's vehicles: rows, the source's
// whole answer, grouped by VIN, the rows without one left out. Each card
// a page shows is its rows' own acceptance, their fields sent as rows
// through the source's vocabularies, and opens its VIN in the lanes.
func (h *Handler) stockVehicles(r *http.Request, input *landingInput, rows []contract.AcceptanceRowResult, specs []*laneSpec) (*vehicleSet, error) {
	set := &vehicleSet{base: url.Values{}}
	for k, v := range input.query {
		set.base[k] = v
	}
	set.base.Set(scoreParam, "1")
	at := map[string]int{}
	for i, row := range rows {
		vin := row.Fields["vin"]
		if vin == "" {
			continue
		}
		g, ok := at[vin]
		if !ok {
			g = len(set.groups)
			at[vin] = g
			set.groups = append(set.groups, yardGroup{Key: vin, VIN: vin})
		}
		set.groups[g].Rows = append(set.groups[g].Rows, i)
	}
	slices.SortStableFunc(set.groups, func(a, b yardGroup) int {
		if c := cmp.Compare(len(b.Rows), len(a.Rows)); c != 0 {
			return c
		}
		return strings.Compare(a.VIN, b.VIN)
	})
	var err error
	if set.names, err = h.decodeNames(set.groups); err != nil {
		return nil, err
	}
	origin := requestOrigin(r)
	set.card = func(g *yardGroup) (vehicleCard, error) {
		req := contract.AcceptanceRequest{Rows: make([]contract.AcceptanceRow, len(g.Rows)), Vocabularies: input.req.Vocabularies, Limit: contract.Value(int32(len(g.Rows)))}
		for i, ri := range g.Rows {
			req.Rows[i] = contract.AcceptanceRow{Fields: rows[ri].Fields}
		}
		a, err := h.p.Acceptance(r.Context(), req)
		if err != nil {
			return vehicleCard{}, err
		}
		body, err := acceptanceJSON(req)
		if err != nil {
			return vehicleCard{}, err
		}
		n := set.names[g.Key]
		c := vehicleCard{Key: g.Key, VIN: g.VIN, Label: n.Label, Body: n.Body, Href: input.fieldsHref(map[string]string{"vin": g.VIN}, specs) + "#part", Parts: len(g.Rows), InLanes: true}
		for i, p := range a.Profiles {
			cp := cardPartner{Name: p.Name, Ready: p.Parts.Accepted, Total: p.Parts.Total}
			for _, row := range a.Rows {
				cp.Dots = append(cp.Dots, row.Verdicts[i].Verdict)
			}
			jq := profileJQ(p.Name) + " | .parts | {accepted, total}"
			value, err := compactJSON(map[string]int{"accepted": p.Parts.Accepted, "total": p.Parts.Total})
			if err != nil { // the answer's own values: unreachable
				panic(err)
			}
			fig := &yardFig{ID: "rq-" + g.Key + "-" + strconv.Itoa(i), What: "Parts of this " + n.Label + " ready for " + p.Name, Inline: string(body), JQ: jq, Value: value}
			fig.Curl, fig.MCP = postCommands(origin, "/v1/acceptance", "acceptance", body, jq)
			cp.Fig = fig
			c.Partners = append(c.Partners, cp)
		}
		return c, nil
	}
	return set, nil
}

// newVehicles is the section of set's vehicles q asks: its make, search
// and page.
func (h *Handler) newVehicles(r *http.Request, q url.Values, set *vehicleSet) (*vehiclesView, error) {
	names := set.names
	// href is the section with v's make, search and page, the inventory's
	// own query kept.
	href := func(v url.Values) string {
		for k, vs := range set.base {
			v[k] = vs
		}
		if len(v) == 0 {
			return homePath + "#vehicles"
		}
		return homePath + "?" + v.Encode() + "#vehicles"
	}
	vv := &vehiclesView{Make: q.Get(vehicleMakeParam), Find: strings.TrimSpace(q.Get(vehicleFindParam)), All: href(url.Values{}), NoVINHref: set.noVIN}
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
		vv.Makes = append(vv.Makes, makeChip{Name: m, Count: makes[m], Href: href(url.Values{vehicleMakeParam: {m}}), Current: m == vv.Make})
	}

	var matched []yardGroup
	find := strings.ToUpper(vv.Find)
	for _, g := range set.groups {
		n := names[g.Key]
		if g.VIN == "" || vv.Make != "" && n.Make != vv.Make {
			continue
		}
		if find != "" && !strings.Contains(strings.ToUpper(g.VIN+" "+n.Label+" "+n.Body), find) {
			continue
		}
		matched = append(matched, g)
	}
	vv.Matched = len(matched)
	at := 0
	if p, err := strconv.Atoi(q.Get(vehiclePageParam)); err == nil && p > 1 {
		at = (p - 1) * cardsPage
	}
	at = min(at, max(0, (len(matched)-1)/cardsPage*cardsPage))
	shown := matched[at:min(at+cardsPage, len(matched))]
	vv.First, vv.Last = at+1, at+len(shown)
	link := func(n int) string {
		v := url.Values{}
		if vv.Make != "" {
			v.Set(vehicleMakeParam, vv.Make)
		}
		if vv.Find != "" {
			v.Set(vehicleFindParam, vv.Find)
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
		vv.Cards = append(vv.Cards, c)
	}
	return vv, nil
}

// card scores g's rows and draws its card.
func (h *Handler) card(r *http.Request, y *yardData, names map[string]decodedName, figs *yardFigs, g *yardGroup) (vehicleCard, error) {
	ys, err := h.theYardScore()
	if err != nil {
		return vehicleCard{}, err
	}
	a := ys.groups[g.Key]
	n := names[g.Key]
	c := vehicleCard{Key: g.Key, VIN: g.VIN, Label: n.Label, Body: n.Body, Href: vehicleHref(g.Key), Parts: len(g.Rows)}
	for i, p := range a.Profiles {
		cp := cardPartner{Name: p.Name, Ready: p.Parts.Accepted, Total: p.Parts.Total}
		for _, row := range a.Rows {
			cp.Dots = append(cp.Dots, row.Verdicts[i].Verdict)
		}
		what := "Parts of this " + n.Label + " ready for " + p.Name
		if g.VIN == "" {
			what = "Parts with no VIN ready for " + p.Name
		}
		cp.Fig = figs.add(what, g.Key, profileJQ(p.Name)+" | .parts | {accepted, total}", map[string]int{"accepted": p.Parts.Accepted, "total": p.Parts.Total})
		c.Partners = append(c.Partners, cp)
	}
	return c, nil
}

// vehicleView is one vehicle's page.
type vehicleView struct {
	Nav         landingNav
	Back        string
	Card        vehicleCard
	Decoded     decodedName
	DecodeHref  string
	Locations   string
	Partners    []partnerCol
	Parts       []partRow
	Fixes       []fixItem
	Undecided   []fixItem
	ReadyAll    int
	ReadyAllFig *yardFig
	Request     vehicleRequest
}

// landingNav is the landing's header links: the visitor's own files,
// where they can load, and the API's documentation.
type landingNav struct {
	Files   bool
	APIDocs string
}

// partnerCol is one partner's column: the vehicle in its language and its
// parts ready.
type partnerCol struct {
	Name         string
	Vehicle      []nameKV
	Ready, Total int
	Dollars      string
	Fig          *yardFig
}

// nameKV is one field of an entry in a partner's vocabulary.
type nameKV struct{ Key, Value string }

// partRow is one part of the vehicle: the yard's words, then each
// partner's. Href opens it in the landing's lanes (?row=).
type partRow struct {
	Word, Stock, Code, Interchange, Grade, Price, Side string
	Href                                               string
	Cells                                              []partCell
}

// partCell is one part for one partner: ready with its name there, not
// yet with what would make it ready, or undecided with why.
type partCell struct {
	Partner, Verdict string
	Names            []nameKV
	Fix, Why         string
	More             int
	Fig              *yardFig
}

// fixItem is one fix and, by partner, the parts it would make ready.
type fixItem struct {
	Fix          string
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
	Body      string
	JSON      template.HTML
	Curl, MCP string
}

// entriesKV are a verdict's names as fields, spine entries by name or id.
func entriesKV(n contract.AcceptanceNames) []nameKV {
	var out []nameKV
	for _, e := range n.Entries {
		for _, k := range slices.Sorted(maps.Keys(e)) {
			out = append(out, nameKV{strings.ReplaceAll(k, "_", " "), e[k]})
		}
	}
	for _, s := range n.Spine {
		v := cmp.Or(s.Name, s.ID)
		if v == "" && s.Model != 0 {
			v = "model " + strconv.Itoa(int(s.Model))
		}
		out = append(out, nameKV{"spine", v})
	}
	return out
}

// vehicle is GET /?vehicle=<key>: one vehicle's parts by partner.
func (h *Handler) vehicle(r *http.Request, key string) (view, error) {
	if !h.vehiclesOffered() {
		return view{}, &pageError{Status: http.StatusNotFound, Message: "This nitrovin holds no Demo Yard: nitrovin serve --seed does."}
	}
	y, err := h.theYard()
	if err != nil {
		return view{}, err
	}
	names := y.names
	g := y.group(key)
	if g == nil {
		return view{}, &pageError{Status: http.StatusNotFound, Message: "The Demo Yard holds no vehicle " + strconv.Quote(key) + "."}
	}
	figs := &yardFigs{origin: requestOrigin(r)}
	req := y.request(g)
	ys, err := h.theYardScore()
	if err != nil {
		return view{}, err
	}
	a := ys.groups[key]
	info := h.info()
	card, err := h.card(r, y, names, &yardFigs{origin: figs.origin}, g)
	if err != nil {
		return view{}, err
	}
	n := names[key]
	p := &vehicleView{Nav: landingNav{Files: h.worker != nil || h.lib != nil, APIDocs: apiDocs(&info)}, Back: homePath + "#vehicles", Card: card, Decoded: n}
	if g.VIN != "" {
		p.DecodeHref = "/v1/decode/" + url.PathEscape(g.VIN)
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
	for i, pr := range a.Profiles {
		col := partnerCol{Name: pr.Name, Ready: pr.Parts.Accepted, Total: pr.Parts.Total}
		var dollars *contract.Dollars
		if pr.Dollars != nil {
			col.Dollars = wholeMoney(pr.Dollars.Accepted) + " of " + wholeMoney(pr.Dollars.Total) + " list"
			dollars = &pr.Dollars.Accepted
		}
		col.Fig = figs.add("Parts of "+label+" ready for "+pr.Name+", and their list price", key,
			profileJQ(pr.Name)+" | {parts: .parts.accepted, of: .parts.total, dollars: .dollars.accepted}",
			map[string]any{"parts": pr.Parts.Accepted, "of": pr.Parts.Total, "dollars": dollars})
		// The vehicle in the partner's language: the first row that
		// reaches it.
		for _, row := range a.Rows {
			if kv := entriesKV(row.Verdicts[i].Vehicle); len(kv) > 0 {
				col.Vehicle = kv
				break
			}
		}
		p.Partners = append(p.Partners, col)
	}

	// Each part opens in the lanes, on the Demo Yard: the only inventory
	// a vehicle's page reads.
	yardInput := &landingInput{query: url.Values{"demo": {demoYard}}}
	type fixKey struct{ fix, partner string }
	fixes := map[fixKey]*fixPartner{}
	undecided := map[fixKey]*fixPartner{}
	var fixOrder, undOrder []fixKey
	for ri, row := range a.Rows {
		i := g.Rows[ri]
		pr := partRow{Word: cmp.Or(y.parts[i], "A part with no name"), Stock: row.Fields["stock_number"], Code: row.Fields["part_code"], Interchange: row.Fields["interchange"], Grade: row.Fields["grade"], Side: row.Fields["side"], Href: yardInput.href(i) + "#part"}
		if v, ok := row.Fields["price"]; ok {
			if d, err := contract.AcceptancePrice(v); err == nil {
				pr.Price = money(d)
			}
		}
		ready := true
		for vi, v := range row.Verdicts {
			cell := partCell{Partner: v.Profile, Verdict: v.Verdict}
			what := pr.Word
			if pr.Stock != "" {
				what += " (" + pr.Stock + ")"
			}
			switch v.Verdict {
			case contract.VerdictAccepted:
				cell.Names = entriesKV(v.Part)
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
				for _, hit := range v.Undecided {
					k := fixKey{hit.Fix, v.Profile}
					fp := undecided[k]
					if fp == nil {
						fp = &fixPartner{Name: v.Profile}
						undecided[k] = fp
						undOrder = append(undOrder, k)
					}
					fp.Ready++
					fp.Parts = append(fp.Parts, pr.Word)
				}
			}
			cell.Fig = figs.add(what+" for "+v.Profile, key, ".rows["+strconv.Itoa(ri)+"].verdicts["+strconv.Itoa(vi)+"] | {profile, verdict, part, reasons: [.reasons[].fix], undecided: [.undecided[].fix]}",
				verdictSummary(v))
			pr.Cells = append(pr.Cells, cell)
		}
		if ready {
			p.ReadyAll++
		}
		p.Parts = append(p.Parts, pr)
	}
	p.ReadyAllFig = figs.add("Parts of "+label+" ready for every partner", key,
		`[.rows[] | select(all(.verdicts[]; .verdict == "accepted"))] | length`, p.ReadyAll)

	group := func(m map[fixKey]*fixPartner, order []fixKey, und bool) []fixItem {
		var out []fixItem
		at := map[string]int{}
		for _, k := range order {
			fp := m[k]
			partner, fix := strconv.Quote(k.partner), strconv.Quote(k.fix)
			switch {
			case und:
				fp.Fig = figs.add("Parts of "+label+" "+k.partner+" cannot decide until this is done", key,
					`[.rows[].verdicts[] | select(.profile == `+partner+` and .verdict == "unknown" and any(.undecided[]; .fix == `+fix+`))] | length`, fp.Ready)
			default:
				if fp.Ready > 0 {
					fp.Fig = figs.add("Parts of "+label+" this fix alone would make ready for "+k.partner, key,
						`[.rows[].verdicts[] | select(.profile == `+partner+` and (.reasons | map(.fix)) == [`+fix+`] and .undecided == [])] | length`, fp.Ready)
				}
				if fp.Maybe > 0 {
					fp.MaybeFig = figs.add("Parts of "+label+" "+k.partner+" decides again once this alone is done: a rule it could not decide is left", key,
						`[.rows[].verdicts[] | select(.profile == `+partner+` and (.reasons | map(.fix)) == [`+fix+`] and .undecided != [])] | length`, fp.Maybe)
				}
				if fp.Behind > 0 {
					fp.BehindFig = figs.add("Parts of "+label+" that need this fix and another for "+k.partner, key,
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

	body, err := acceptanceJSON(req)
	if err != nil {
		return view{}, err
	}
	if p.Request.JSON, err = indentText(body); err != nil {
		return view{}, err
	}
	p.Request.Body, p.Request.Curl, p.Request.MCP = figs.commands(key, ".")
	title := n.Label
	if g.VIN == "" {
		title = "Parts with no VIN"
	}
	return view{title: title + " in the Demo Yard", template: "vehicle", data: p}, nil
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
	body, err := acceptanceJSON(y.request(g))
	if err != nil {
		return view{}, err
	}
	return view{raw: body, rawType: "application/json"}, nil
}
