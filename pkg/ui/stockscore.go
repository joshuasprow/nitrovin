package ui

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
)

// A stock source's score (#456). A source may be a live connector, so the
// landing reads it whole only when Score it asks; the score is then kept,
// one a source and vocabulary choice, the newest winning, so that the
// page's plain links (a make, a page of vehicles, a vehicle's request)
// read the score kept and never the source. Score it again reads the
// source anew.

const (
	// stockRequestPath serves one vehicle's acceptance request of a kept
	// stock score as JSON: the source's query and vehicle=<VIN>.
	stockRequestPath = "/ui/stock/request"
	// maxKeptScores bounds the scores kept: past it, the oldest goes.
	maxKeptScores = 8
)

// keptScores are the stock scores kept, by their input's query; the zero
// value is empty and ready.
type keptScores struct {
	mu sync.Mutex
	by map[string]*stockScore
}

// stockScore is one score of a stock source: when it was taken and how
// long it took, the profiles' scoreboards, the first page of its rows,
// and its rows with a VIN by vehicle, compactly.
type stockScore struct {
	at       time.Time
	took     time.Duration
	profiles []contract.AcceptanceProfile
	total    int
	rows     []contract.AcceptanceRowResult
	fields   *fieldTable
	vehicles []stockVehicle
	byVIN    map[string]int
}

// stockVehicle is one VIN of a scored stock source: its rows' fields, as
// the source's field table holds them, which its card's request sends.
type stockVehicle struct {
	vin  string
	rows [][]string
}

// fieldTable holds rows' fields compactly: each row a slice of values in
// the order of keys, the field names as first seen, every value interned,
// so that the many rows sharing a make, a location or a code share it.
type fieldTable struct {
	keys   []string
	at     map[string]int
	intern map[string]string
}

func newFieldTable() *fieldTable {
	return &fieldTable{at: map[string]int{}, intern: map[string]string{}}
}

// row is f in the table's terms.
func (t *fieldTable) row(f map[string]string) []string {
	for k := range f {
		if _, ok := t.at[k]; !ok {
			t.at[k] = len(t.keys)
			t.keys = append(t.keys, k)
		}
	}
	out := make([]string, len(t.keys))
	for k, v := range f {
		s, ok := t.intern[v]
		if !ok {
			s = v
			t.intern[v] = v
		}
		out[t.at[k]] = s
	}
	return out
}

// fields is row as a row's fields again.
func (t *fieldTable) fields(row []string) map[string]string {
	f := make(map[string]string, len(row))
	for i, v := range row {
		if v != "" {
			f[t.keys[i]] = v
		}
	}
	return f
}

// get is the score kept for key, nil for none.
func (k *keptScores) get(key string) *stockScore {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.by[key]
}

// put keeps s for key, in place of the one before it; past
// maxKeptScores the oldest goes.
func (k *keptScores) put(key string, s *stockScore) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.by == nil {
		k.by = map[string]*stockScore{}
	}
	k.by[key] = s
	for len(k.by) > maxKeptScores {
		oldest := ""
		for key, s := range k.by {
			if oldest == "" || s.at.Before(k.by[oldest].at) {
				oldest = key
			}
		}
		delete(k.by, oldest)
	}
}

// scoreStock reads input's stock source whole, in one pass that hands
// back each row's verdicts as it is scored (contract.AcceptanceRequest's
// Each), and keeps the score: the first page of rows, which the fixes'
// examples and the other parts come from, and each VIN's rows' fields,
// which its card's request sends; never the whole answer. A source that
// failed part way keeps no rows.
func (h *Handler) scoreStock(r *http.Request, input *landingInput) (*stockScore, error) {
	start := h.now()
	s := &stockScore{fields: newFieldTable(), byVIN: map[string]int{}}
	req := input.req
	req.Limit = contract.Value(int32(0))
	req.Each = func(row contract.AcceptanceRowResult) error {
		if len(s.rows) < int(landingPage) {
			s.rows = append(s.rows, row)
		}
		if vin := row.Fields["vin"]; vin != "" {
			i, ok := s.byVIN[vin]
			if !ok {
				i = len(s.vehicles)
				s.byVIN[vin] = i
				s.vehicles = append(s.vehicles, stockVehicle{vin: vin})
			}
			s.vehicles[i].rows = append(s.vehicles[i].rows, s.fields.row(row.Fields))
		}
		return nil
	}
	a, err := h.p.Acceptance(r.Context(), req)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(a.Sources, func(src contract.AcceptanceSource) bool { return src.Status != contract.StockAvailable }) {
		s.rows, s.vehicles, s.byVIN = nil, nil, map[string]int{}
	}
	s.profiles, s.total, s.at, s.took = a.Profiles, a.Total, h.now(), h.now().Sub(start)
	h.kept.put(input.query.Encode(), s)
	return s, nil
}

// vehicleRequest is the acceptance request of vehicle i of s: its rows'
// fields, through input's vocabularies.
func (s *stockScore) vehicleRequest(input *landingInput, i int) contract.AcceptanceRequest {
	v := s.vehicles[i]
	req := contract.AcceptanceRequest{Rows: make([]contract.AcceptanceRow, len(v.rows)), Vocabularies: input.req.Vocabularies, Limit: contract.Value(int32(len(v.rows)))}
	for j, row := range v.rows {
		req.Rows[j] = contract.AcceptanceRow{Fields: s.fields.fields(row)}
	}
	return req
}

// stockRequest is GET /ui/stock/request: one vehicle's acceptance request
// body of a stock source's kept score, as JSON.
func (h *Handler) stockRequest(r *http.Request) (view, error) {
	q := r.URL.Query()
	vin := q.Get(vehicleParam)
	q.Del(vehicleParam)
	in, err := h.inventoryInputsOf()
	if err != nil {
		return view{}, err
	}
	if q.Get("source") == "" {
		return view{}, &pageError{Status: http.StatusNotFound, Message: "A vehicle's request names its stock source (source=)."}
	}
	input, err := h.landingSource(q, in)
	if err != nil {
		return view{}, err
	}
	s := h.kept.get(input.query.Encode())
	if s == nil {
		return view{}, &pageError{Status: http.StatusNotFound, Message: "No score of " + input.Label + " is kept: score it on the page first."}
	}
	i, ok := s.byVIN[vin]
	if !ok {
		return view{}, &pageError{Status: http.StatusNotFound, Message: fmt.Sprintf("The score of %s holds no vehicle %q.", input.Label, vin)}
	}
	body, err := acceptanceJSON(s.vehicleRequest(input, i))
	if err != nil {
		return view{}, err
	}
	return view{raw: body, rawType: "application/json"}, nil
}

// stockRequestHref is the URL of vehicle vin's request body in input's
// kept score.
func stockRequestHref(input *landingInput, vin string) string {
	q := url.Values{vehicleParam: {vin}}
	for k, v := range input.query {
		q[k] = v
	}
	return stockRequestPath + "?" + q.Encode()
}
