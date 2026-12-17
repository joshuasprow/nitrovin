package ui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// The landing (#430, ADR 0031): GET / with no question of the plate's
// opens on one part of an inventory handed lane to lane, each lane a
// partner's language reading the lane to its left (lanes.go), then each
// partner's readiness over the whole inventory, each count opening what
// holds the rest back, then the Demo Yard's vehicles, a dot a part
// (vehicles.go). Every figure is one press from the request that answered
// it: a popover with the request on /v1 and on MCP, and each figure's
// path in the answer. The inventory is the Demo Yard, a stock source of
// the server's, or a visitor's file in the browser, chosen as
// /ui/inventory chooses it (demo, source, file). The page computes no
// totals: every count is the acceptance's own. The plate moves to
// /?from.vin= (ADR 0027 still draws it there).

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
// the landing's, any other the plate's. worker.js keeps the same lists.
var (
	landingKeys     = []string{"demo", "source", "file", "part_code", "interchange", landingRowParam, "vehicle_vocabulary", lanesParam, moveParam, "moved", vehicleParam, vehicleMakeParam, vehicleFindParam, vehiclePageParam}
	landingPrefixes = []string{fieldPrefix, pickPrefix, filterPrefix}
)

// isLanding reports whether q asks the landing: it names nothing the
// plate reads.
func isLanding(q url.Values) bool {
	for k := range q {
		if !slices.Contains(landingKeys, k) && !slices.ContainsFunc(landingPrefixes, func(p string) bool { return strings.HasPrefix(k, p) }) {
			return false
		}
	}
	return true
}

// landingInput is the inventory a landing scores: what it is, in words,
// the query that names it, and its acceptance request, scoreboards alone.
type landingInput struct {
	Label, What string
	Invented    bool
	query       url.Values
	req         contract.AcceptanceRequest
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
	s := homePath
	if e := q.Encode(); e != "" {
		s += "?" + e
	}
	return s
}

// landingChoice is an inventory the landing can score instead.
type landingChoice struct {
	Label, Hint, Href string
	Current           bool
}

// landingView is the landing as its template draws it.
type landingView struct {
	Input   *landingInput
	Choices []landingChoice
	// OwnFile is the page that loads a visitor's own CSV, "" where the
	// server has no worker to read one in the browser.
	OwnFile string
	Error   string
	Total   string
	Lanes   *lanesView
	Cards   []partnerCard
	// Vehicles are the Demo Yard's, nil for another inventory.
	Vehicles *vehiclesView
	// Dev is the Developers popover: the scoreboard's request in full.
	Dev apiView
	// PartMode and APIDocs are the links to the plate's part search and
	// the API's documentation.
	PartMode, APIDocs string
	// Version, VersionURL and DataMonth are the foot's.
	Version, VersionURL, DataMonth string
}

// partnerCard is one partner's readiness over the whole inventory.
type partnerCard struct {
	ID, Name, Kind   string
	Invented         bool
	Ready, Total     string
	Held, Unknown    string
	HeldN, UnknownN  int
	Bar              barView
	Dollars          string
	Fixes, Undecided []fixView
	NotCarried       []string
	API              apiView
}

// barView is a card's bar, in rows: ready, then held, then unknown.
type barView struct {
	Total, Ready, Held, Unknown, HeldX, UnknownX int
	Label                                        string
}

// fixView is one fix: the parts it is the first thing holding back.
type fixView struct {
	Parts, Fix, Field, Reason, Dollars, Also, Why string
	Examples                                      []exampleLink
}

// exampleLink is a part the landing opens on.
type exampleLink struct{ Label, Href string }

// apiView is one request popover: the request on /v1 and on MCP, and
// where each figure is in its answer.
type apiView struct {
	ID, Title, Lede string
	// Body is the request's JSON when it is short enough to show, else
	// BodyHref is where it downloads.
	Body     template.HTML
	BodyHref string
	Curl     string
	MCP      string
	Figures  []figure
	Links    []exampleLink
}

// figure is one figure of a view and its path in the answer (jq).
type figure struct{ What, Path string }

// landingInputOf is the inventory q names, else the first the handler
// offers: the Demo Yard, a stock source, a file this browser keeps; nil
// when it offers none and q names none.
func (h *Handler) landingInputOf(q url.Values, in inventoryInputs) (*landingInput, error) {
	switch {
	case q.Has("file"):
		return h.landingFile(q.Get("file"))
	case q.Has("source"):
		return h.landingSource(q, in)
	case q.Has("demo"):
		return h.landingDemo(q.Get("demo"))
	case in.DemoYard && demoYardCSV != nil:
		return h.landingDemo(demoYard)
	case len(in.Sources) > 0:
		return h.landingSource(url.Values{"source": {in.Sources[0].Name}}, in)
	case len(in.Files) > 0:
		return h.landingFile(in.Files[0].Name)
	}
	return nil, nil
}

// landingDemo is the Demo Yard, as /ui/inventory?demo= scores it.
func (h *Handler) landingDemo(name string) (*landingInput, error) {
	if name != demoYard || !h.demoYardOffered() || demoYardCSV == nil {
		return nil, &pageError{Status: http.StatusNotFound, Message: "This nitrovin offers no inventory named " + strconv.Quote(name) + "."}
	}
	y, err := h.theYard()
	if err != nil {
		return nil, err
	}
	rows := y.rows
	return &landingInput{
		Label: "the Demo Yard", What: "an invented yard's export of " + count(len(rows)) + " parts", Invented: true,
		query: url.Values{"demo": {demoYard}},
		req:   contract.AcceptanceRequest{Rows: rows, Vocabularies: demoYardVocabularies, Limit: contract.Value(int32(0))},
	}, nil
}

// landingSource is a stock source of the server's, its part codes and
// interchange numbers read through the vocabularies q names.
func (h *Handler) landingSource(q url.Values, in inventoryInputs) (*landingInput, error) {
	name := q.Get("source")
	if !slices.ContainsFunc(in.Sources, func(f contract.VocabularyFile) bool { return f.Name == name }) {
		return nil, &pageError{Status: http.StatusNotFound, Message: "This nitrovin has no stock source named " + strconv.Quote(name) + "."}
	}
	choice := vocabChoice{PartCode: q.Get("part_code"), Interchange: q.Get("interchange"), Vehicle: q.Get("vehicle_vocabulary")}
	query := url.Values{"source": {name}}
	for k, v := range map[string]string{"part_code": choice.PartCode, "interchange": choice.Interchange, "vehicle_vocabulary": choice.Vehicle} {
		if v != "" {
			query.Set(k, v)
		}
	}
	return &landingInput{
		Label: "stock source " + name, What: "scored where it is loaded, on this nitrovin's server",
		query: query,
		req:   contract.AcceptanceRequest{Stock: []string{name}, Vocabularies: choice.vocabularies(), Limit: contract.Value(int32(0))},
	}, nil
}

// landingFile is a visitor's file, the browser's, read with its kept
// column map, else the guess /ui/inventory makes.
func (h *Handler) landingFile(name string) (*landingInput, error) {
	if h.lib == nil {
		return nil, &pageError{Status: http.StatusNotFound, Message: "An inventory file you load is kept in your browser and read there, never uploaded: this server holds none. Open this link in the browser that holds " + name + ", with JavaScript."}
	}
	f, rec, err := h.lib.inventory(name)
	if err != nil {
		return nil, err
	}
	cat, err := h.catalog()
	if err != nil {
		return nil, err
	}
	offered, vehicles := fieldVocabularies(cat), vehicleChoices(cat)
	m, err := h.lib.columnMapOf(rec.Key)
	if err != nil {
		return nil, err
	}
	var columns []string
	var choice vocabChoice
	unpriced := false
	if m != nil && len(m.Columns) == len(f.Header) {
		columns, unpriced = m.Columns, m.Unpriced
		choice.PartCode, choice.Interchange, choice.Vehicle = m.Vocabularies["part_code"], m.Vocabularies["interchange"], m.Vocabularies["vehicle"]
	} else {
		choice.Vehicle = h.lib.guessVehicleVocabulary(f, vehicles)
		columns, _ = guessColumns(f, vehicleFields(choice.Vehicle, vehicles))
		choice.PartCode = h.lib.guessVocabulary(f, columns, "part_code", offered)
		choice.Interchange = h.lib.guessVocabulary(f, columns, "interchange", offered)
	}
	for _, c := range []*string{&choice.PartCode, &choice.Interchange} {
		if !slices.ContainsFunc(offered, func(p fieldVocabulary) bool { return p.Name == *c }) {
			*c = ""
		}
	}
	vehicle := vehicleFields(choice.Vehicle, vehicles)
	if vehicle == nil {
		choice.Vehicle = ""
	}
	rows, _ := f.rows(columns, vehicle)
	return &landingInput{
		Label: name, What: count(len(rows)) + " parts, kept in this browser",
		query: url.Values{"file": {name}},
		req:   contract.AcceptanceRequest{Rows: rows, Vocabularies: choice.vocabularies(), Unpriced: unpriced, Limit: contract.Value(int32(0))},
	}, nil
}

// landing is GET / asking nothing of the plate: ok is false when the
// handler has no inventory to open on, and the plate answers instead.
func (h *Handler) landing(r *http.Request, q url.Values) (v view, ok bool, err error) {
	if q.Has(vehicleParam) {
		v, err := h.vehicle(r, q.Get(vehicleParam))
		return v, true, err
	}
	info := h.info()
	if len(q) == 0 && !slices.ContainsFunc(info.Vocabularies, func(f contract.VocabularyFile) bool { return f.Kind == string(vocab.KindProfile) }) {
		// No partner to read the part in: the plate.
		return view{}, false, nil
	}
	in, err := h.inventoryInputsOf()
	if err != nil {
		return view{}, true, err
	}
	input, err := h.landingInputOf(q, in)
	if err != nil || input == nil {
		return view{}, err != nil, err
	}
	lv := &landingView{Input: input, PartMode: partModeHref, Version: info.DecoderVersion, DataMonth: info.DataMonth}
	lv.APIDocs = apiDocs(&info)
	if tag := releaseTagOf(info.DecoderVersion); tag != "" {
		lv.VersionURL = repoURL + "/releases/tag/" + tag
	}
	if lv.Choices, err = h.landingChoices(in, input); err != nil {
		return view{}, true, err
	}
	if in.Worker {
		lv.OwnFile = inventoryPath
	}
	v = view{title: "One inventory, every partner's language", template: "landing", data: lv, layout: "landing-page"}

	page := input.req
	page.Limit = contract.Value(landingPage)
	a, err := h.p.Acceptance(r.Context(), page)
	if err != nil {
		_, words, fault := refusal(err)
		if fault != nil {
			return view{}, true, fault
		}
		lv.Error = words
		return v, true, nil
	}
	if len(a.Profiles) == 0 {
		if len(q) == 0 {
			return view{}, false, nil
		}
		lv.Error = "No partner's profile is loaded here, so nothing is scored. A profile loads as a vocabulary does: on a server with --vocab, or in Vocabularies."
		return v, true, nil
	}
	lv.Total = count(a.Total)
	origin := requestOrigin(r)
	body, err := acceptanceJSON(input.req)
	if err != nil {
		return view{}, true, err
	}
	bodyHref := ""
	if input.req.Rows != nil {
		bodyHref = landingRequestPath + "?" + input.query.Encode()
	}
	for i, p := range a.Profiles {
		lv.Cards = append(lv.Cards, newPartnerCard(i, p, a.Rows, input, origin, body, bodyHref))
	}
	lv.Dev = scoreAPI("api-dev", "Every figure on this page", "Each partner's figures are one acceptance request over the whole inventory, the same on every surface: POST /v1/acceptance, the MCP tool acceptance, the CLI's nitrovin acceptance and the Go module's Fitter.Acceptance.", origin, body, bodyHref, ".total")
	lv.Dev.Figures = []figure{{"Parts scored", ".total"}, {"Each partner's scoreboard", ".profiles[]"}, {"The files every figure was computed from", ".vocabularies"}}

	if input.query.Get("demo") == demoYard && h.vehiclesOffered() {
		if lv.Vehicles, err = h.newVehicles(r, q); err != nil {
			return view{}, true, err
		}
	}

	// The part the lanes open on: the row the query names, else the
	// first ready for every partner.
	want := -1
	if s := q.Get(landingRowParam); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return view{}, true, &pageError{Status: http.StatusBadRequest, Message: "row is a part's row in the inventory, from 0, not " + strconv.Quote(s) + "."}
		}
		want = n
	}
	rows := a.Rows
	at := pickHero(rows, want)
	for next := a.Next; at < 0 && want >= 0 && next != ""; {
		more := page
		more.After = next
		b, err := h.p.Acceptance(r.Context(), more)
		if err != nil {
			return view{}, true, err
		}
		rows, next = b.Rows, b.Next
		at = pickHero(rows, want)
	}
	var row *contract.AcceptanceRowResult
	switch {
	case at >= 0:
		row = &rows[at]
	case want >= 0 && !hasFields(q):
		return view{}, true, &pageError{Status: http.StatusNotFound, Message: fmt.Sprintf("%s has no row %d: it holds %s.", input.Label, want, count(a.Total))}
	}
	lanes, loc, err := h.newLanes(r, q, input, a.Profiles, row, homePath)
	if err != nil {
		return view{}, true, err
	}
	if loc != "" {
		return view{location: loc, status: http.StatusSeeOther}, true, nil
	}
	lv.Lanes = lanes
	if at >= 0 {
		order := url.Values{lanesParam: {lanes.Order}}
		link := func(keep func(contract.AcceptanceRowResult) bool) string {
			if n := nextRow(rows, at, keep); n >= 0 && n != row.Row {
				return input.href(n) + "&" + order.Encode() + "#part"
			}
			return ""
		}
		lanes.Next = link(withVIN(readyEverywhere))
		lanes.Mixed = link(withVIN(mixed))
		lanes.Decode = link(needsDecode)
	}
	return v, true, nil
}

// landingOffered reports whether the server opens / on its own inventory:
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
		hint := "invented"
		if h.yard != nil {
			y, err := h.theYard()
			if err != nil {
				return nil, err
			}
			hint += ", " + count(len(y.rows)) + " parts"
		}
		out = append(out, landingChoice{Label: "The Demo Yard", Hint: hint, Href: homePath + "?demo=" + demoYard, Current: cur.query.Get("demo") == demoYard})
	}
	for _, s := range in.Sources {
		out = append(out, landingChoice{Label: s.Name, Hint: "stock source on the server", Href: homePath + "?" + url.Values{"source": {s.Name}}.Encode(), Current: cur.query.Get("source") == s.Name})
	}
	for _, f := range in.Files {
		out = append(out, landingChoice{Label: f.Name, Hint: "your file, in this browser", Href: homePath + "?" + url.Values{"file": {f.Name}}.Encode(), Current: cur.query.Get("file") == f.Name})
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

// nextRow is the first row of rows after index i, wrapping, that keep
// holds; -1 for none.
func nextRow(rows []contract.AcceptanceRowResult, i int, keep func(contract.AcceptanceRowResult) bool) int {
	for k := 1; k < len(rows); k++ {
		if j := (i + k) % len(rows); keep(rows[j]) {
			return rows[j].Row
		}
	}
	return -1
}

// newPartnerCard is profile i's readiness, its fixes' examples from
// rows, the page's verdicts.
func newPartnerCard(i int, p contract.AcceptanceProfile, rows []contract.AcceptanceRowResult, input *landingInput, origin string, body []byte, bodyHref string) partnerCard {
	kind, invented := partnerKind(p.Note)
	c := partnerCard{
		ID: fmt.Sprintf("p%d", i), Name: p.Name, Kind: kind, Invented: invented,
		Ready: count(p.Parts.Accepted), Total: count(p.Parts.Total),
		Held: count(p.Parts.Dropped), Unknown: count(p.Parts.Unknown),
		HeldN: p.Parts.Dropped, UnknownN: p.Parts.Unknown,
		Bar: barView{Total: max(p.Parts.Total, 1), Ready: p.Parts.Accepted, Held: p.Parts.Dropped, Unknown: p.Parts.Unknown, HeldX: p.Parts.Accepted, UnknownX: p.Parts.Accepted + p.Parts.Dropped},
	}
	c.Bar.Label = fmt.Sprintf("%s of %s parts ready, %s waiting on a fix, %s not judged yet", c.Ready, c.Total, c.Held, c.Unknown)
	at := fmt.Sprintf(".profiles[%d]", i)
	c.API = scoreAPI("api-"+c.ID, "Where "+p.Name+"'s figures come from", "One acceptance request over the whole inventory answers every figure on this card: its scoreboard for "+p.Name+".", origin, body, bodyHref, at+".parts.accepted")
	c.API.Figures = []figure{
		{c.Ready + " ready", at + ".parts.accepted"},
		{"of " + c.Total + " parts", at + ".parts.total"},
		{c.Held + " waiting on a fix", at + ".parts.dropped"},
		{c.Unknown + " not judged yet", at + ".parts.unknown"},
	}
	if d := p.Dollars; d != nil {
		c.Dollars = wholeMoney(d.Accepted) + " of " + wholeMoney(d.Total) + " list price is ready"
		c.API.Figures = append(c.API.Figures, figure{wholeMoney(d.Accepted) + " ready", at + ".dollars.accepted"}, figure{wholeMoney(d.Total) + " in all", at + ".dollars.total"})
	}
	examples := func(verdict, reason string, undecided bool) ([]exampleLink, string) {
		var out []exampleLink
		why := ""
		for _, r := range rows {
			if len(out) == landingExamples || i >= len(r.Verdicts) {
				break
			}
			v := r.Verdicts[i]
			hits := v.Reasons
			if undecided {
				hits = v.Undecided
			}
			if v.Verdict != verdict || len(hits) == 0 || hits[0].Reason != reason {
				continue
			}
			if why == "" {
				why = whyText(hits[0].Why, hits[0].Field)
			}
			label := cmp.Or(r.Fields["stock_number"], "row "+strconv.Itoa(r.Row))
			out = append(out, exampleLink{label, input.href(r.Row) + "#part"})
		}
		return out, why
	}
	for j, rs := range p.Reasons {
		if rs.Parts == 0 {
			continue
		}
		f := fixView{Parts: count(rs.Parts), Fix: rs.Fix, Field: fieldLabel(rs.Field), Reason: rs.Reason}
		if rs.Dollars != nil && *rs.Dollars > 0 {
			f.Dollars = wholeMoney(*rs.Dollars) + " list price"
		}
		if rs.Also.Parts > 0 {
			f.Also = "It also holds back " + count(rs.Also.Parts) + " more, once their first fix is made."
		}
		f.Examples, _ = examples(contract.VerdictDropped, rs.Reason, false)
		c.Fixes = append(c.Fixes, f)
		c.API.Figures = append(c.API.Figures, figure{f.Parts + " waiting on " + rs.Reason, fmt.Sprintf("%s.reasons[%d].parts", at, j)})
	}
	for j, rs := range p.Undecided {
		if rs.Parts == 0 {
			continue
		}
		f := fixView{Parts: count(rs.Parts), Fix: rs.Fix, Field: fieldLabel(rs.Field), Reason: rs.Reason}
		f.Examples, f.Why = examples(contract.VerdictUnknown, rs.Reason, true)
		c.Undecided = append(c.Undecided, f)
		c.API.Figures = append(c.API.Figures, figure{f.Parts + " not judged by " + rs.Reason, fmt.Sprintf("%s.undecided[%d].parts", at, j)})
	}
	for j, nc := range p.NotCarried {
		if nc.Parts == 0 {
			continue
		}
		c.NotCarried = append(c.NotCarried, "Sends no "+strings.ToLower(fieldLabel(nc.Field))+": "+count(nc.Parts)+" ready parts have one.")
		c.API.Figures = append(c.API.Figures, figure{count(nc.Parts) + " ready with " + fieldLabel(nc.Field), fmt.Sprintf("%s.not_carried[%d].parts", at, j)})
	}
	return c
}

// scoreAPI is a request popover for an acceptance request whose JSON is
// body, and whose answer's figure path names: the request on /v1 and on
// MCP. bodyHref, when not "", is where body downloads, too long to give
// inline.
func scoreAPI(id, title, lede, origin string, body []byte, bodyHref, path string) apiView {
	v := apiView{ID: id, Title: title, Lede: lede, BodyHref: bodyHref}
	post := "curl -s " + origin + "/v1/acceptance -H 'Content-Type: application/json'"
	mcp := "jq -c '{jsonrpc: \"2.0\", id: 1, method: \"tools/call\", params: {name: \"acceptance\", arguments: .}}' |\n  curl -s " + origin + "/mcp -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' --data-binary @- |\n  jq '.result.structuredContent | " + path + "'"
	if bodyHref != "" {
		get := "curl -s '" + origin + bodyHref + "' |\n  "
		v.Curl = get + post + " --data-binary @- |\n  jq '" + path + "'"
		v.MCP = get + mcp
		return v
	}
	v.Curl = post + " \\\n  -d '" + shellQuoted(string(body)) + "' |\n  jq '" + path + "'"
	v.MCP = "echo '" + shellQuoted(string(body)) + "' |\n  " + mcp
	return v
}

// shellQuoted is s for inside single quotes.
func shellQuoted(s string) string { return strings.ReplaceAll(s, "'", `'\''`) }

// acceptanceJSON is req as the JSON body /v1/acceptance takes.
func acceptanceJSON(req contract.AcceptanceRequest) ([]byte, error) {
	type body struct {
		Rows         []map[string]string `json:"rows,omitempty"`
		Stock        []string            `json:"stock,omitempty"`
		Vocabularies map[string]string   `json:"vocabularies,omitempty"`
		Unpriced     bool                `json:"unpriced,omitempty"`
		Limit        *int32              `json:"limit,omitempty"`
		After        string              `json:"after,omitempty"`
	}
	b := body{Stock: req.Stock, Vocabularies: req.Vocabularies, Unpriced: req.Unpriced, After: req.After}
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
	input, err := h.landingInputOf(r.URL.Query(), in)
	if err != nil {
		return view{}, err
	}
	if input == nil {
		return view{}, &pageError{Status: http.StatusNotFound, Message: "This nitrovin offers no inventory to score."}
	}
	body, err := acceptanceJSON(input.req)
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
	if i := strings.IndexAny(s, ";,"); i >= 0 {
		s = s[:i]
	}
	if s == "" {
		return "", invented
	}
	return strings.ToUpper(s[:1]) + s[1:], invented
}

// profileNote is the note of the profile named name.
func profileNote(ps []contract.AcceptanceProfile, name string) string {
	for _, p := range ps {
		if p.Name == name {
			return p.Note
		}
	}
	return ""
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
