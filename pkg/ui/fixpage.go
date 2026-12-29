package ui

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strconv"
)

// Fix first, the page (#540, ADR 0031's amendment of 2026-12-24): what
// is held back from each partner, and why. It is told for the person who
// keeps a yard's inventory records, and answers that reader's questions
// in order:
//
//  1. How many of our parts aren't going out? Each partner's held back,
//     of the total (heldPartner).
//  2. How much of that is ours to fix? Beside it, what waits on the
//     yard's records and what waits on the partner.
//  3. Which of ours first? One list of the reasons in the yard's records,
//     the most parts first, with their dollars where the parts carry a
//     price; then those only a partner can clear, by partner.
//  4. Which parts does this reason cover? The first parts of the reason
//     that is open, each opening a dialog (partPop), and a link to all.
//  5. What do I change in our own system? The open reason's field.
//
// Its figures are Fix first's (fixfirst.go): a part is under the one fix
// that is first for it at each partner, so a partner's two figures add
// up to its held back.

// reasonParam names the reason the page opens, by its fix's id.
const reasonParam = "reason"

// The page's fragments: the partners' figures, the list of reasons and
// the reason open.
const (
	heldID    = "held"
	reasonsID = "reasons"
	reasonID  = "reason"
)

// fixPageParts is how many of the open reason's parts the page lists.
const fixPageParts = 8

// fixPage is Fix first's page over a scored inventory.
type fixPage struct {
	// Noun is what the inventory's rows are, in words.
	Noun     rowNoun
	Partners []heldPartner
	// Ours are the reasons in the yard's own records, the most parts
	// first; Theirs those only a partner can clear, by partner.
	Ours   []fixReason
	Theirs []fixTheirs
	// Open is the reason drawn open, nil when nothing is held back.
	Open *fixOpen
}

// heldPartner is one partner's row: its held back of the total, and how
// many of them wait on the yard's records and on the partner.
type heldPartner struct {
	Name, Kind string
	// Invented marks a partner its profile's note says is invented: its
	// row says so, in a pill.
	Invented                  bool
	Held, Total, Ours, Theirs string
}

// fixReason is one reason in the list: its fix, where the page opens it,
// and whether it is the one open.
type fixReason struct {
	firstFix
	Href string
	Open bool
}

// fixTheirs are the reasons only partner Name can clear, and its
// profile's note in words, "" for none.
type fixTheirs struct {
	Name, Note string
	Reasons    []fixReason
}

// fixOpen is the reason drawn open: Theirs when only a partner clears
// it, the first of its parts, how many it holds across the partners
// (each part once, the reason's own figure), and the page of them all.
type fixOpen struct {
	Reason fixReason
	Theirs bool
	Parts  []searchPart
	N, All string
}

// reasonHref is where input's page opens the reason id.
func reasonHref(input *landingInput, id string) string {
	q := url.Values{}
	for k, v := range input.query {
		q[k] = v
	}
	q.Set(reasonParam, id)
	return landingPath + "?" + q.Encode() + "#" + reasonID
}

// newFixPage is Fix first's page of first, the inventory's fix-first
// list, over partners, those that read it (each with its name, kind and
// total), whose profiles' notes are notes; want names the reason to
// open, "" for the largest in the yard's records.
func (h *Handler) newFixPage(r *http.Request, input *landingInput, first *fixFirstView, partners []heldPartner, notes map[string]string, want string) (*fixPage, error) {
	p := &fixPage{Noun: input.Rows}
	ours, theirs := map[string]int{}, map[string]int{}
	reason := func(f firstFix) fixReason { return fixReason{firstFix: f, Href: reasonHref(input, f.ID)} }
	if first != nil {
		for _, f := range first.Yard {
			for name, s := range f.by {
				ours[name] += s.parts
			}
			p.Ours = append(p.Ours, reason(f))
		}
		// One list, the most parts first: a reason about the price itself
		// holds parts with no dollars to rank by.
		slices.SortStableFunc(p.Ours, func(a, b fixReason) int { return cmp.Compare(b.parts, a.parts) })
		for _, pf := range first.Partner {
			t := fixTheirs{Name: pf.Name, Note: notes[pf.Name]}
			for _, f := range pf.Fixes {
				theirs[pf.Name] += f.by[pf.Name].parts
				t.Reasons = append(t.Reasons, reason(f))
			}
			p.Theirs = append(p.Theirs, t)
		}
	}
	for _, c := range partners {
		o, t := ours[c.Name], theirs[c.Name]
		c.Held, c.Ours, c.Theirs = count(o+t), count(o), count(t)
		p.Partners = append(p.Partners, c)
	}
	// The reason open: the one asked for, else the first of the yard's,
	// else the first of a partner's.
	var open *fixReason
	isTheirs := false
	for i := range p.Ours {
		if p.Ours[i].ID == want || open == nil && want == "" {
			open = &p.Ours[i]
		}
	}
	for i := range p.Theirs {
		for j := range p.Theirs[i].Reasons {
			if f := &p.Theirs[i].Reasons[j]; f.ID == want || open == nil && want == "" {
				open, isTheirs = f, true
			}
		}
	}
	if open == nil {
		if want != "" {
			return nil, &pageError{Status: http.StatusNotFound, Message: "Fix first of " + input.Label + " holds no reason " + strconv.Quote(want) + " now: the inventory or its partners have changed since the link was made. The page lists the reasons it holds now."}
		}
		return p, nil
	}
	open.Open = true
	sc, err := h.searchScopeOf(r, input)
	if err != nil {
		return nil, err
	}
	o := &fixOpen{Reason: *open, Theirs: isTheirs, All: open.List}
	if sc.first != nil {
		if f := sc.first.byID(open.ID); f != nil {
			parts, n := sc.fixParts(f, 0, fixPageParts)
			o.Parts, o.N = parts, count(n)
			for i := range o.Parts {
				o.Parts[i].pop("fp"+strconv.Itoa(i), open.field)
			}
		}
	}
	p.Open = o
	return p, nil
}

// fixParts are the parts f holds back or can't tell yet, each once
// across its partners: n of them from the at'th, and how many in all.
func (sc *searchScope) fixParts(f *firstFix, at, n int) ([]searchPart, int) {
	var out []searchPart
	total := 0
	ix := sc.ix
	for i := range ix.docs {
		d := &ix.docs[i]
		held := false
		for j, c := range ix.codesOf(d) {
			verdict, words := ix.fixes.verdictOf(c)
			if held = f.has(ix.partners[j], verdict, words); held {
				break
			}
		}
		if !held {
			continue
		}
		if total >= at && total < at+n {
			p := sc.part(d)
			p.Interchange = p.fields["interchange"]
			// A part whose vehicle the index names none of is said by
			// its VIN.
			if p.Vehicle == "" && !sc.input.Rows.Vehicles() {
				p.Vehicle = unnamedVehicle(p.VIN)
			}
			out = append(out, p)
		}
		total++
	}
	return out, total
}

// partField is one field of a part as its dialog says it: its label and
// what the part holds in it, "" for nothing.
type partField struct{ Label, Value string }

// pop gives p its dialog, id: the fields the part holds, in the page's
// order, and Change, the field named field as the part holds it now
// (the open reason's, "" for none), said first.
func (p *searchPart) pop(id, field string) {
	p.PopID = id
	for _, f := range inventoryFields {
		v := p.fields[f.Field]
		if f.Field == field {
			p.Change = &partField{f.Label, v}
			continue
		}
		if v != "" && !slices.Contains([]string{"stock_number", "vin", "vehicle", "year"}, f.Field) {
			p.Fields = append(p.Fields, partField{f.Label, v})
		}
	}
}
