package ui

import (
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// The scoreboard (#430, ADR 0030's amendment of 2026-12-17): an inventory
// scored, drawn as tags on a trunk. The inventory is a plate, what was
// given: its name struck large, its facts under it, and its keys, Load
// your own, Fix list · CSV and Calls. A trunk of pinstripe tape runs down
// from the plate, and each partner is a tag laid long tied to it by a
// stub, the partner that drops the most dollars first (the most parts,
// for an unpriced inventory). A partner's tag holds its name on label
// tape, its money in ink, and two keys of label tape at its trailing end:
// its fix list, and its calls (API · MCP · link). Under it hang its drop
// reasons, a small tag each, ranked by dollars, then the rules it could
// not decide and the fields it does not carry; the row wraps, so every
// reason is in view at every width.
//
// One board draws every input: the Demo Yard on / and on
// /ui/inventory?demo=demo-yard, a stock source, and a visitor's file,
// which the worker scores. Its fix list is /ui/fixes.csv with the same
// query as the inventory's page, the worker's alone for a file.

const (
	// boardPath is the Demo Yard's board alone, the HTML the worker puts
	// on the / it draws: the Demo Yard is the server's.
	boardPath = "/ui/board"
	// fixesPath is an inventory's fix list as CSV, by the inventory's
	// query (demo, source or file), and profile for one partner's.
	fixesPath = "/ui/fixes.csv"
)

// inventoryInput is one inventory as the board and its fix list read
// it: what the page calls it, its query, the request that scores it, and
// its own columns, nil for a stock source.
type inventoryInput struct {
	// Name is the plate's name; File the file's, "" for a stock source;
	// about the plate's first fact, "" for none.
	Name, File, about string
	query             url.Values
	invented          bool
	read              *inventoryRead
	req               contract.AcceptanceRequest
	header            []string
	lines             [][]string
	// cli is the inventory's files as the CLI's --vocab names them.
	cli string
}

// Href is the inventory's page.
func (in *inventoryInput) Href() string { return inventoryPath + "?" + in.query.Encode() }

// fixesHref is the inventory's fix list, profile's alone unless "".
func (in *inventoryInput) fixesHref(profile string) string {
	q := url.Values{}
	for k, v := range in.query {
		q[k] = v
	}
	if profile != "" {
		q.Set("profile", profile)
	}
	return fixesPath + "?" + q.Encode()
}

// demoInput is the Demo Yard as an inventory: its columns mapped as their
// headers say, its part codes and interchange numbers read through the
// seed's vocabularies.
func demoInput() (*inventoryInput, error) {
	f, err := readInventory(demoYard+".csv", demoYardCSV)
	if err != nil { // the seed is the build's own
		return nil, err
	}
	columns, _ := guessColumns(f)
	rows, read := f.rows(columns)
	return &inventoryInput{
		Name: "Demo Yard", File: demoYard + ".csv", about: demoYard + ".csv", query: url.Values{"demo": {demoYard}}, invented: true, read: &read,
		req:    contract.AcceptanceRequest{Rows: rows, Vocabularies: demoYardVocabularies, Limit: contract.Value(int32(0))},
		header: f.Header, lines: f.Lines, cli: "--vocab pkg/ui/demo --vocab pkg/ui/demo/seed",
	}, nil
}

// demoScore is the Demo Yard scored, once: its rows, the seed's
// vocabularies and the profiles are loaded once and never change while
// nitrovin runs.
type demoScore struct {
	in  *inventoryInput
	acc contract.Acceptance
}

// demoScored is the Demo Yard scored by the server, asked once
// (Handler.demo); an error when the server does not offer it.
func (h *Handler) demoScored() (*demoScore, error) {
	if !h.demoYardOffered() || demoYardCSV == nil || h.demo == nil {
		return nil, &pageError{Status: http.StatusNotFound, Message: "The Demo Yard scores on a server that loaded the seed's profiles and vocabularies: nitrovin serve --seed. This one did not."}
	}
	return h.demo()
}

// scoreDemo scores the Demo Yard, for Handler.demo.
func (h *Handler) scoreDemo() (*demoScore, error) {
	in, err := demoInput()
	if err != nil {
		return nil, err
	}
	acc, err := h.p.Acceptance(context.Background(), in.req)
	if err != nil {
		return nil, err
	}
	return &demoScore{in: in, acc: acc}, nil
}

// boardView is the scoreboard as the page draws it.
type boardView struct {
	Name string
	// Facts are the plate's facts, in order: the file, the rows, the
	// list price, what reading found, and whether it is invented.
	Facts   []string
	FixList string
	// Unpriced is an inventory whose dollars are absent.
	Unpriced bool
	Partners []*boardPartner
	// Calls are every partner's, with the answer's JSON.
	Calls boardCalls
}

// boardPartner is one partner's tag and the reasons hung under it.
type boardPartner struct {
	ID, Name, Version string
	Speaks            contract.AcceptanceSpeaks
	// Accepted and Dropped are the money in words: dollars of the total,
	// or parts of the total for an unpriced inventory.
	Accepted, Total, Dropped, Undecided string
	Parts                               contract.AcceptanceCounts
	Reasons                             []boardReason
	FixList                             string
	Calls                               boardCalls
	dropped                             int64
}

// PartsText is n parts, thousands separated.
func (boardPartner) PartsText(n int) string { return count(n) }

// Kinds of a reason tag.
const (
	reasonDropped    = "dropped"
	reasonUndecided  = "undecided"
	reasonNotCarried = "not-carried"
)

// boardReason is one tag under a partner: a drop reason, a rule it could
// not decide, or a field it does not carry.
type boardReason struct {
	Kind, Reason, Fix string
	// Money is the reason's dollars, "" for a not-carried field or an
	// unpriced inventory; Parts its parts.
	Money, Parts string
	// Also are the parts dropped first for another reason that this one
	// drops too.
	Also string
}

// boardCalls are the calls behind a board or a partner: its link, its
// /v1 request, its MCP call and its CLI command; Answer is the answer's
// JSON, on the board's own.
type boardCalls struct {
	ID, Title, Link, Origin string
	Request, MCP, CLI, Rows string
	Answer                  template.HTML
}

// newBoard is in's board, a its answer, the calls' links at origin.
func newBoard(origin string, in *inventoryInput, a contract.Acceptance) (*boardView, error) {
	b := &boardView{Name: in.Name, FixList: in.fixesHref(""), Unpriced: in.req.Unpriced}
	if in.about != "" {
		b.Facts = append(b.Facts, in.about)
	}
	for _, s := range a.Sources {
		if s.Kind == contract.AcceptanceRows {
			b.Facts = append(b.Facts, counted(s.Rows, "row read", "rows read"))
		} else {
			b.Facts = append(b.Facts, sourceText(s))
		}
	}
	if in.read != nil {
		b.Facts = append(b.Facts, in.read.found()...)
	}
	if len(a.Profiles) > 0 && a.Profiles[0].Dollars != nil {
		b.Facts = append(b.Facts, money(a.Profiles[0].Dollars.Total)+" list price")
	} else {
		b.Unpriced = true
		b.Facts = append(b.Facts, "no prices")
	}
	if in.invented {
		b.Facts = append(b.Facts, "every value invented")
	}
	answer, err := jsonText(a)
	if err != nil {
		return nil, err
	}
	b.Calls = in.calls(origin, "", "")
	b.Calls.ID, b.Calls.Title, b.Calls.Answer = "calls-board", "every partner", answer
	for _, p := range a.Profiles {
		bp := &boardPartner{ID: "partner-" + p.Name, Name: p.Name, Version: p.Version, Speaks: p.Vocabularies, Parts: p.Parts, FixList: in.fixesHref(p.Name)}
		bp.Calls = in.calls(origin, p.Name, "#"+bp.ID)
		bp.Calls.ID, bp.Calls.Title = "calls-"+bp.ID, p.Name
		if d := p.Dollars; d != nil && !b.Unpriced {
			bp.Accepted, bp.Total, bp.Dropped, bp.Undecided = money(d.Accepted), money(d.Total), money(d.Dropped), money(d.Unknown)
			bp.dropped = int64(d.Dropped)
		} else {
			bp.Accepted, bp.Total, bp.Dropped, bp.Undecided = count(p.Parts.Accepted), count(p.Parts.Total), counted(p.Parts.Dropped, "part", "parts"), counted(p.Parts.Unknown, "part", "parts")
			bp.dropped = int64(p.Parts.Dropped)
		}
		tag := func(kind string, r contract.AcceptanceReason) boardReason {
			t := boardReason{Kind: kind, Reason: r.Reason, Fix: r.Fix, Parts: count(r.Parts) + " parts"}
			if r.Parts == 1 {
				t.Parts = "1 part"
			}
			if r.Dollars != nil && !b.Unpriced {
				t.Money = money(*r.Dollars)
			}
			if r.Also.Parts > 0 {
				t.Also = "also on " + count(r.Also.Parts) + " dropped first for another reason"
			}
			return t
		}
		for _, r := range p.Reasons {
			bp.Reasons = append(bp.Reasons, tag(reasonDropped, r))
		}
		for _, r := range p.Undecided {
			if r.Parts > 0 {
				bp.Reasons = append(bp.Reasons, tag(reasonUndecided, r))
			}
		}
		for _, n := range p.NotCarried {
			if n.Parts > 0 {
				bp.Reasons = append(bp.Reasons, boardReason{Kind: reasonNotCarried, Reason: n.Reason, Fix: n.Fix, Parts: count(n.Parts) + " accepted parts"})
			}
		}
		b.Partners = append(b.Partners, bp)
	}
	// The partner that drops the most first; a tie keeps the profiles'
	// order, by name.
	slices.SortStableFunc(b.Partners, func(x, y *boardPartner) int { return cmp.Compare(y.dropped, x.dropped) })
	return b, nil
}

// shownRequest is a request as the calls show it: its first row alone.
type shownRequest struct {
	Rows         []map[string]string `json:"rows,omitempty"`
	Stock        []string            `json:"stock,omitempty"`
	Profiles     []string            `json:"profiles,omitempty"`
	Vocabularies map[string]string   `json:"vocabularies,omitempty"`
	Unpriced     bool                `json:"unpriced,omitempty"`
	Limit        int                 `json:"limit"`
}

// calls are in's calls at origin, for profile alone unless "", its link
// ending in anchor.
func (in *inventoryInput) calls(origin, profile, anchor string) boardCalls {
	shown := shownRequest{Stock: in.req.Stock, Vocabularies: in.req.Vocabularies, Unpriced: in.req.Unpriced}
	c := boardCalls{Link: origin + in.Href() + anchor, Origin: origin}
	if len(in.req.Rows) > 0 {
		shown.Rows = []map[string]string{in.req.Rows[0].Fields}
		c.Rows = "The rows are the " + count(len(in.req.Rows)) + " of " + cmp.Or(in.File, in.Name) + ", each an object of the fields its columns hold; the first is shown."
	}
	if profile != "" {
		shown.Profiles = []string{profile}
	}
	body, err := json.MarshalIndent(shown, "", "  ")
	if err != nil { // strings and maps of strings: unreachable
		panic(err)
	}
	c.Request = "curl -s " + origin + "/v1/acceptance \\\n  -H 'Content-Type: application/json' -d @- <<'EOF'\n" + string(body) + "\nEOF"
	c.MCP = "{\n  \"name\": \"acceptance\",\n  \"arguments\": " + strings.ReplaceAll(string(body), "\n", "\n  ") + "\n}"
	cli := "nitrovin " + cmp.Or(in.cli, "--vocab DIR") + " acceptance"
	if profile != "" {
		cli += " \\\n  --profile " + profile
	}
	for _, s := range in.req.Stock {
		cli += " \\\n  --stock " + s
	}
	for _, field := range []string{"part_code", "interchange"} {
		if v := in.req.Vocabularies[field]; v != "" {
			cli += " \\\n  --" + strings.ReplaceAll(field, "_", "-") + "-vocabulary " + v
		}
	}
	if in.req.Unpriced {
		cli += " \\\n  --unpriced"
	}
	cli += " \\\n  --limit 0"
	if len(in.req.Rows) > 0 {
		cli += " rows.csv"
	}
	c.CLI = cli
	return c
}

// boardHTML is b drawn.
func boardHTML(b *boardView) template.HTML {
	var out bytes.Buffer
	if err := tpl.ExecuteTemplate(&out, "board", b); err != nil {
		panic(err)
	}
	return template.HTML(out.String())
}

// homeBoard is the Demo Yard's board for /, "" where it is not offered.
// The worker asks the server for it (boardPath): the Demo Yard is the
// server's.
func (h *Handler) homeBoard(r *http.Request) (template.HTML, error) {
	if !h.demoYardOffered() {
		return "", nil
	}
	if h.lib != nil {
		// A server out of reach draws no board: the page is the plate.
		status, body, err := h.lib.remote.Get(boardPath)
		if err != nil || status != http.StatusOK {
			return "", nil
		}
		return template.HTML(body), nil
	}
	s, err := h.demoScored()
	if err != nil {
		return "", err
	}
	b, err := newBoard(requestOrigin(r), s.in, s.acc)
	if err != nil {
		return "", err
	}
	return boardHTML(b), nil
}

// board answers GET /ui/board: the Demo Yard's board alone, for the
// worker's /.
func (h *Handler) board(w http.ResponseWriter, r *http.Request) error {
	if h.lib != nil || !h.demoYardOffered() {
		return &pageError{Status: http.StatusNotFound, Message: "This nitrovin offers no Demo Yard."}
	}
	b, err := h.homeBoard(r)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, err = w.Write([]byte(b))
	return err
}

// inputOf is the inventory the query names: the Demo Yard (demo), a
// stock source (source, with its part vocabularies) or a visitor's file
// (file, the worker's), with the column map kept for it.
func (h *Handler) inputOf(q url.Values) (*inventoryInput, error) {
	switch {
	case q.Has("demo"):
		if q.Get("demo") != demoYard {
			return nil, &pageError{Status: http.StatusNotFound, Message: "This nitrovin offers no inventory named " + strconv.Quote(q.Get("demo")) + "."}
		}
		s, err := h.demoScored()
		if err != nil {
			return nil, err
		}
		return s.in, nil
	case q.Has("source"):
		cat, err := h.catalog()
		if err != nil {
			return nil, err
		}
		in, _, err := h.sourceInput(q, cat)
		return in, err
	case q.Has("file"):
		cat, err := h.catalog()
		if err != nil {
			return nil, err
		}
		in, _, err := h.fileInput(q.Get("file"), cat, nil)
		return in, err
	}
	return nil, &pageError{Status: http.StatusBadRequest, Message: "A fix list names its inventory: demo, source or file, as the inventory's page does."}
}

// fixes answers GET /ui/fixes.csv: the inventory's dropped rows, grouped
// by partner, the partner that drops the most first, then by the reason
// that drops each first, in the partner's ranking, each line its partner,
// reason and fix and then the row in the inventory's own columns: a file's
// as its export has them, a stock source's id and row fields.
func (h *Handler) fixes(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	in, err := h.inputOf(q)
	if err != nil {
		return err
	}
	req := in.req
	req.Limit = contract.Value(int32(contract.MaxAcceptanceLimit))
	if p := q.Get("profile"); p != "" {
		req.Profiles = []string{p}
	}
	type hit struct {
		partner, reason, fix string
		row                  contract.AcceptanceRowResult
	}
	var hits []hit
	var order []string
	var first contract.Acceptance
	for {
		a, err := h.p.Acceptance(r.Context(), req)
		if err != nil {
			return err
		}
		if req.After == "" {
			first = a
		}
		for _, row := range a.Rows {
			for _, v := range row.Verdicts {
				if v.Verdict == contract.VerdictDropped && len(v.Reasons) > 0 {
					hits = append(hits, hit{v.Profile, v.Reasons[0].Reason, v.Reasons[0].Fix, row})
				}
			}
		}
		if a.Next == "" {
			break
		}
		req.After = a.Next
	}
	b, err := newBoard("", in, first)
	if err != nil {
		return err
	}
	for _, p := range b.Partners {
		for _, rs := range p.Reasons {
			order = append(order, p.Name+"\x00"+rs.Reason)
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int {
		return slices.Index(order, a.partner+"\x00"+a.reason) - slices.Index(order, b.partner+"\x00"+b.reason)
	})
	header := in.header
	if header == nil {
		header = append([]string{"Source", "ID"}, vocab.RowFields...)
	}
	name := strings.TrimSuffix(cmp.Or(in.File, in.Name), ".csv")
	name = strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' {
			return c
		}
		return '_'
	}, name)
	if p := q.Get("profile"); p != "" {
		name += "-" + p
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`-fix-list.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write(append([]string{"Partner", "Reason", "Fix"}, header...))
	for _, x := range hits {
		line := []string{x.partner, x.reason, x.fix}
		if in.lines != nil && x.row.Source == "" {
			line = append(line, in.lines[x.row.Row]...)
		} else {
			line = append(line, x.row.Source, x.row.ID)
			for _, f := range vocab.RowFields {
				line = append(line, x.row.Fields[f])
			}
		}
		_ = cw.Write(line)
	}
	cw.Flush()
	return cw.Error()
}
