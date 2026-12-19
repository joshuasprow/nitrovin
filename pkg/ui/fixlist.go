package ui

import (
	"net/http"
	"net/url"
	"strconv"
)

// The page of one fix's parts (?fix=<id>, #489's Fix first): what a
// fix's count opens, every part it holds back or can't tell yet, by
// name, each with every partner's state, as a vehicle lists its parts.
// It reads the inventory's search index (search.go), which knows each
// part's verdicts' first fix (firstWords) for every row: a stock source
// once scored, the Demo Yard, a visitor's file.

// fixListPage is how many parts the page of a fix's parts shows at once.
const fixListPage = 100

// fixListView is the page of one fix's parts: the fix, its figures and
// partners as Fix first says them, a page of its parts, and where the
// pages before and after it are.
type fixListView struct {
	Label, Back string
	Fix         firstFix
	Items       []searchPart
	// N is how many parts the fix holds in all; First and Last the
	// place of this page's first and last, from 1.
	N, First, Last int
	Prev, Next     string
	Nav            landingNav
	footView
}

// fixList is GET /?…&fix=<id>: the page of the parts of fix id of the
// inventory's Fix first, its page q's page.
func (h *Handler) fixList(r *http.Request, q url.Values) (view, error) {
	input, err := h.searchInput(q)
	if err != nil {
		return view{}, err
	}
	sc, err := h.searchScopeOf(r, input)
	if err != nil {
		return view{}, err
	}
	if sc.first == nil {
		msg := "Nothing in " + input.Label + " needs a fix, so Fix first lists no parts."
		if sc.scoreHref != "" {
			msg = input.Label + " is not scored yet: score it, and Fix first lists each fix's parts."
		}
		return view{}, &pageError{Status: http.StatusNotFound, Message: msg}
	}
	id := q.Get(fixParam)
	f := sc.first.byID(id)
	if f == nil {
		return view{}, &pageError{Status: http.StatusNotFound, Message: "Fix first of " + input.Label + " holds no fix " + strconv.Quote(id) + " now: the inventory or its partners have changed since the link was made, so that fix is gone or holds other partners. Fix first lists the fixes it holds now."}
	}
	at := 0
	if p, err := strconv.Atoi(q.Get(vehiclePageParam)); err == nil && p > 1 {
		// A page past every part is the last: no index overflows.
		at = (min(p, len(sc.ix.docs)/fixListPage+2) - 1) * fixListPage
	}
	info := h.info()
	v := &fixListView{Label: input.Label, Back: input.href(-1) + "#" + id, Fix: *f, Nav: h.navOf(&info, input), footView: footOf(&info)}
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
		if v.N >= at && v.N < at+fixListPage {
			v.Items = append(v.Items, sc.part(d))
		}
		v.N++
	}
	if at >= v.N && v.N > 0 {
		// A page past the last: the last.
		at = (v.N - 1) / fixListPage * fixListPage
		return h.fixList(r, withPage(q, at/fixListPage+1))
	}
	// A part with a VIN and no vehicle of its own is named by its decode.
	var unnamed []map[string]string
	for _, p := range v.Items {
		if p.Vehicle == "" && p.VIN != "" {
			unnamed = append(unnamed, map[string]string{"vin": p.VIN})
		}
	}
	decoded := h.vinVehicles(unnamedVINs(unnamed))
	for i := range v.Items {
		if p := &v.Items[i]; p.Vehicle == "" {
			p.Vehicle = vehicleOf(map[string]string{"vin": p.VIN}, decoded)
		}
	}
	v.First, v.Last = at+1, at+len(v.Items)
	link := func(page int) string {
		return homePath + "?" + withPage(q, page).Encode()
	}
	if at > 0 {
		v.Prev = link(at / fixListPage)
	}
	if at+fixListPage < v.N {
		v.Next = link(at/fixListPage + 2)
	}
	return view{title: f.Fix + " · Fix first · " + input.Label, template: "fix-list", data: v, robots: true}, nil
}

// withPage is q with its page set to page, none for the first.
func withPage(q url.Values, page int) url.Values {
	out := url.Values{}
	for k, v := range q {
		out[k] = v
	}
	out.Del(vehiclePageParam)
	if page > 1 {
		out.Set(vehiclePageParam, strconv.Itoa(page))
	}
	return out
}
