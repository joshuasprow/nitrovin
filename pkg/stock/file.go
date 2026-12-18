package stock

import (
	"cmp"
	"context"
	"slices"

	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// Decode is how a file source decodes a yard row's VIN: its vPIC model and
// model year (nil when none decodes), ok false when it decodes to no
// model.
type Decode func(vin string) (model int32, year *int, ok bool)

// FileSource is a stock file (a vocab.File of kind stock, linked) as a
// Source: its rows indexed, and its yard rows' VINs decoded, once when it
// is made (ADR 0019). It never changes and never fails: a file read again
// while nitrovin runs is another FileSource, served in this one's place
// (ADR 0029).
type FileSource struct {
	f *vocab.File

	byKey     map[vocab.FitmentKey][]int // shelf rows by their number
	byPart    map[string][]int           // shelf rows with no number by part type
	byModel   map[int32][]int            // yard rows by vPIC model
	byVehicle map[string][]int           // yard rows by catalog vehicle (vocab.VehicleKey)
	// years are the model years of the yard rows byModel holds, nil for a
	// row whose decode gives none.
	years map[int]*int
}

var (
	_ Source  = (*FileSource)(nil)
	_ Stocker = (*FileSource)(nil)
	_ Lister  = (*FileSource)(nil)
)

// NewFile is f, a linked stock file, as a Source. decode decodes its yard
// rows' VINs (nil: none can be). A yard row takes the first of its routes
// that gives a vPIC model and year: its precomputed decode, then its VIN.
// A VIN that decodes to no model, or to a model but no year when the row
// names its catalog vehicle and year, falls to that vehicle; a VIN that
// gives a model and no year, on a row naming no vehicle, matches the model
// in every year.
func NewFile(f *vocab.File, decode Decode) *FileSource {
	s := &FileSource{f: f, byKey: map[vocab.FitmentKey][]int{}, byPart: map[string][]int{}, byModel: map[int32][]int{}, byVehicle: map[string][]int{}, years: map[int]*int{}}
	for i := range f.Stock {
		r := &f.Stock[i]
		switch {
		case r.Key != nil:
			s.byKey[*r.Key] = append(s.byKey[*r.Key], i)
			continue
		case r.Part != nil:
			for _, t := range r.PartTypes {
				s.byPart[t] = append(s.byPart[t], i)
			}
			continue
		case r.Decoded != nil:
			s.byModel[r.Decoded.Model] = append(s.byModel[r.Decoded.Model], i)
			s.years[i] = new(r.Decoded.Year)
			continue
		case r.VIN != "" && decode != nil:
			if m, y, ok := decode(r.VIN); ok && (y != nil || r.Vehicle == nil) {
				s.byModel[m] = append(s.byModel[m], i)
				s.years[i] = y
				continue
			}
		}
		if r.Vehicle != nil {
			k := vocab.VehicleKey(r.Vehicle)
			s.byVehicle[k] = append(s.byVehicle[k], i)
		}
	}
	return s
}

// Info describes the file's source.
func (s *FileSource) Info() Info {
	unpriced := len(s.f.Fields) > 0 && !slices.Contains(s.f.Fields, "price")
	return Info{Name: s.f.Name, Holds: s.f.Holds, Kind: KindFile, Catalog: s.f.StockCatalog, Version: s.f.Version, Unpriced: unpriced, AcceptanceVehicle: s.f.AcceptanceVehicle}
}

// meta is the file's: its header's release and as_of.
func (s *FileSource) meta() Meta { return Meta{Release: s.f.Release, AsOf: s.f.AsOf} }

// ShelfByFitment answers the shelf rows of each list's keys.
func (s *FileSource) ShelfByFitment(_ context.Context, lists [][]vocab.FitmentKey, p Page) ([]Result, Meta, error) {
	return answer(s, lists, p, Shelf, func(keys []vocab.FitmentKey, add func(int, string)) {
		for _, k := range keys {
			for _, i := range s.byKey[k] {
				add(i, "")
			}
		}
	}), s.meta(), nil
}

// ShelfByVehicle answers the shelf rows with no number of each list's part
// types, vehicles and year.
func (s *FileSource) ShelfByVehicle(_ context.Context, lists []ShelfVehicle, p Page) ([]Result, Meta, error) {
	return answer(s, lists, p, Shelf, func(q ShelfVehicle, add func(int, string)) {
		keys := make([]string, len(q.Vehicles))
		for j := range q.Vehicles {
			keys[j] = vocab.VehicleKey(&q.Vehicles[j])
		}
		for _, t := range q.PartTypes {
			for _, i := range s.byPart[t] {
				r := &s.f.Stock[i]
				if slices.Contains(keys, vocab.VehicleKey(r.Vehicle)) && (q.Year == nil || *r.Year == *q.Year) {
					add(i, t)
				}
			}
		}
	}), s.meta(), nil
}

// Yard answers the yard rows of each list's vPIC models and catalog
// vehicles, in their years; a row whose decode gives no year is in every
// year of its model.
func (s *FileSource) Yard(_ context.Context, lists []YardQuery, p Page) ([]Result, Meta, error) {
	return answer(s, lists, p, Yard, func(q YardQuery, add func(int, string)) {
		for _, m := range q.Models {
			for _, i := range s.byModel[m.Model] {
				if y := s.years[i]; y == nil || within(*y, m.First, m.Last) {
					add(i, "")
				}
			}
		}
		for _, v := range q.Vehicles {
			for _, i := range s.byVehicle[vocab.VehicleKey(&v.Vehicle)] {
				if within(*s.f.Stock[i].Year, v.First, v.Last) {
					add(i, "")
				}
			}
		}
	}), s.meta(), nil
}

// Stocked answers the yard's best-stocked vehicles (Stocker).
func (s *FileSource) Stocked(_ context.Context, q StockedQuery) ([]StockedVehicle, Meta, error) {
	type key struct {
		model int32
		year  int
	}
	found := map[key]*StockedVehicle{}
	for model, rows := range s.byModel {
		for _, i := range rows {
			r, y := &s.f.Stock[i], s.years[i]
			if y == nil || len(q.Location) > 0 && !slices.Contains(q.Location, r.Location) {
				continue
			}
			k := key{model, *y}
			v := found[k]
			if v == nil {
				v = &StockedVehicle{Model: model, Year: *y}
				found[k] = v
			}
			v.Rows++
			if r.VIN != "" && (v.VIN == "" || r.VIN < v.VIN) {
				v.VIN = r.VIN
			}
		}
	}
	best := map[int32]*StockedVehicle{}
	for k, v := range found {
		if b := best[k.model]; v.VIN != "" && (b == nil || v.Rows > b.Rows || v.Rows == b.Rows && v.Year > b.Year) {
			best[k.model] = v
		}
	}
	out := []StockedVehicle{}
	for _, v := range best {
		out = append(out, *v)
	}
	slices.SortFunc(out, func(a, b StockedVehicle) int {
		return cmp.Or(cmp.Compare(b.Rows, a.Rows), cmp.Compare(a.Model, b.Model))
	})
	return out[:min(max(q.Limit, 0), len(out))], s.meta(), nil
}

// List lists the file's rows in file order (Lister), each with its part
// types when it is a shelf's. The file never changes, so every reading of
// it is of one moment.
func (s *FileSource) List(_ context.Context, limit int) (Pages, error) {
	return &filePages{s: s, limit: max(limit, 1)}, nil
}

// filePages is a reading of a FileSource: the rows after the first next.
type filePages struct {
	s           *FileSource
	limit, next int
}

func (p *filePages) Next(context.Context) ([]Row, Meta, error) {
	s := p.s
	lo := p.next
	hi := min(lo+p.limit, len(s.f.Stock))
	out := make([]Row, 0, hi-lo)
	for i := lo; i < hi; i++ {
		row := s.row(i, "")
		switch r := &s.f.Stock[i]; {
		case r.Key != nil:
			row.PartTypes = []string{r.Key.Type}
		case r.Part != nil:
			row.PartTypes = r.PartTypes
		}
		out = append(out, row)
	}
	p.next = hi
	return out, s.meta(), nil
}

func (*filePages) Close() {}

func within(y int, first, last *int) bool {
	return (first == nil || y >= *first) && (last == nil || y <= *last)
}

// answer answers each list of a lookup of what holds's rows, which find
// adds (with the part type it matched, for a shelf row with no number):
// each row once, in file order, at p's locations, p's page of them. A
// source holding the other kind answers every list empty.
func answer[Q any](s *FileSource, lists []Q, p Page, holds Holds, find func(Q, func(int, string))) []Result {
	out := make([]Result, len(lists))
	for li := range out {
		out[li].Rows = []Row{}
	}
	if s.f.Holds != holds {
		return out
	}
	for li, q := range lists {
		types := map[int]string{}
		var idx []int
		find(q, func(i int, t string) {
			if _, seen := types[i]; !seen {
				types[i] = t
				idx = append(idx, i)
			}
		})
		slices.Sort(idx)
		if len(p.Location) > 0 {
			idx = slices.DeleteFunc(idx, func(i int) bool { return !slices.Contains(p.Location, s.f.Stock[i].Location) })
		}
		out[li].Total = len(idx)
		lo := min(p.Offset, len(idx))
		hi := min(lo+max(p.Limit, 0), len(idx))
		for _, i := range idx[lo:hi] {
			out[li].Rows = append(out[li].Rows, s.row(i, types[i]))
		}
	}
	return out
}

// row is row i as a lookup returns it; partType is the part type it
// matched, for a shelf row with no number.
func (s *FileSource) row(i int, partType string) Row {
	r := &s.f.Stock[i]
	out := Row{ID: r.ID, Location: r.Location, Fitment: r.Key, PartType: partType, Vehicle: r.Vehicle, Year: r.Year, VIN: r.VIN, Decoded: r.Decoded, Fields: r.Fields}
	_, byModel := s.years[i]
	switch {
	case s.f.Holds == Shelf && r.Key != nil:
		out.Matched = MatchedFitment
	case s.f.Holds == Shelf:
		out.Matched = MatchedVehicle
	case byModel:
		out.Matched = MatchedVIN
	default:
		out.Matched = MatchedCatalogVehicle
	}
	return out
}
