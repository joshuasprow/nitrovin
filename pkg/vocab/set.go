package vocab

import (
	"cmp"
	"fmt"
	"slices"
	"sync"
)

// Set is files loaded together beside a data month, indexed to translate
// and list (ADR 0012), and the catalog loaded with them, if any, to fit
// (ADR 0017). It never changes once made and is safe for concurrent use.
type Set struct {
	month Month
	// files are the vocabularies, extension sets and spines; fitments is
	// the catalog, nil when none is loaded; stock the stock files;
	// profiles the profiles.
	files    []*File
	fitments *Catalog
	stock    []*File
	profiles []*File
	byName   map[string]*File
	// lists holds, per declared spine and extension set, its entries in
	// list order, built on first use.
	lists map[*File]func() []row
	// makes is vPIC's makes in list order, built on first use.
	makes func() []row
	// catalogExt reports, built on first use, whether the catalog's
	// vehicles name an extension of a server-only extension set (#443);
	// nil with no catalog.
	catalogExt func() bool
	// modelRows holds, per vPIC make id, its models in list order, built
	// on first use. It holds only makes that have models.
	modelRows sync.Map
	// qualifierElements are the elements the vocabularies' qualifiers
	// name, built on first use.
	qualifierElements func() []int32
	// conditioned are the files with a mapping bounded by model years or
	// qualified, built on first use.
	conditioned func() map[*File]bool
}

// sortedEntry is a vocabulary entry with its normalized fields, its list
// key.
type sortedEntry struct {
	entry *Entry
	key   []string
	// at is entry's index in its file's Entries.
	at int
}

// listOrder is a vocabulary's entries in list order, by their fields
// normalized as its Case has them: made once per file, since it is the
// file's alone.
func (f *File) listOrder() []sortedEntry {
	f.listOnce.Do(func() {
		// Every entry's key in one allocation, the normalized fields that
		// are not already normal in shared blocks.
		n := len(f.Fields)
		keys := make([]string, n*len(f.Entries))
		var text texts
		es := make([]sortedEntry, len(f.Entries))
		for i := range f.Entries {
			key := keys[i*n : (i+1)*n : (i+1)*n]
			for j, v := range f.Entries[i].Fields {
				key[j] = text.normalized(v, f.Case)
			}
			es[i] = sortedEntry{&f.Entries[i], key, i}
		}
		slices.SortFunc(es, func(a, b sortedEntry) int { return compareKeys(a.key, b.key) })
		f.listed = es
	})
	return f.listed
}

// NewSet links files (Link), refusing with Faults, and indexes them beside
// data month m.
func NewSet(m Month, files []*File) (*Set, error) {
	if err := Link(files); err != nil {
		return nil, err
	}
	s := &Set{month: m, byName: map[string]*File{}, lists: map[*File]func() []row{}}
	s.qualifierElements = sync.OnceValue(func() []int32 {
		var out []int32
		for _, f := range s.files {
			for i := range f.Entries {
				for _, mp := range f.Entries[i].Mappings {
					for _, q := range mp.Qualifiers {
						out = append(out, q.Element)
					}
				}
			}
		}
		slices.Sort(out)
		return slices.Compact(out)
	})
	s.conditioned = sync.OnceValue(func() map[*File]bool {
		out := map[*File]bool{}
		for _, f := range s.files {
			for i := range f.Entries {
				if slices.ContainsFunc(f.Entries[i].Mappings, func(mp Mapping) bool {
					return mp.First != nil || mp.Last != nil || len(mp.Qualifiers) > 0
				}) {
					out[f] = true
					break
				}
			}
		}
		return out
	})
	for _, f := range files {
		s.byName[f.Name] = f
		switch f.Kind {
		case KindCatalog:
			s.fitments = f.Catalog()
			s.catalogExt = sync.OnceValue(func() bool {
				for _, v := range s.fitments.Vehicles() {
					if v.Ext == "" {
						continue
					}
					if set, _ := splitExt(v.Ext); s.byName[set] != nil && s.byName[set].ServerOnly {
						return true
					}
				}
				return false
			})
			continue
		case KindStock:
			s.stock = append(s.stock, f)
			continue
		case KindProfile:
			s.profiles = append(s.profiles, f)
			continue
		}
		s.files = append(s.files, f)
		switch f.Kind {
		case KindVocabulary:
			f.listOrder()
		case KindSpine:
			s.lists[f] = sync.OnceValue(func() []row {
				var rows []row
				for _, e := range f.SpineEntries {
					rows = append(rows, row{key: []string{e.ID}, spine: Reached{Ref: Ref{Spine: f.Name, Target: Target{ID: e.ID}}, Name: e.Name}})
				}
				sortRows(rows)
				return rows
			})
		case KindExtensionSet:
			s.lists[f] = sync.OnceValue(func() []row {
				var rows []row
				for _, x := range f.Extensions {
					it := Reached{Ref: Ref{Target: Target{Ext: "ext:" + f.Name + "/" + x.ID}}}
					s.describe(&it)
					rows = append(rows, row{key: []string{x.ID}, spine: it})
				}
				sortRows(rows)
				return rows
			})
		}
	}
	s.makes = sync.OnceValue(func() []row {
		var rows []row
		for id, name := range m.Makes() {
			rows = append(rows, vpicRow(Ref{Target: Target{Make: id}}, id, name, nil))
		}
		sortRows(rows)
		return rows
	})
	return s, nil
}

// models is vPIC make mk's models in list order.
func (s *Set) models(mk int32) []row {
	if rows, ok := s.modelRows.Load(mk); ok {
		return rows.([]row)
	}
	under := &Ref{Target: Target{Make: mk}}
	var rows []row
	for id, name := range s.month.Models(mk) {
		r := vpicRow(Ref{Target: Target{Model: id}}, id, name, under)
		r.spine.Years = modelYears(s.month, id)
		rows = append(rows, r)
	}
	if rows == nil {
		return nil
	}
	sortRows(rows)
	got, _ := s.modelRows.LoadOrStore(mk, rows)
	return got.([]row)
}

// Month is the data month the files are indexed beside.
func (s *Set) Month() Month { return s.month }

// QualifierElements are the elements some qualifier of the set's
// vocabularies names, ascending: the only values of a decode Translate
// reads (#474). Two decodes of the same make, model and model year that
// agree on these elements' values translate alike.
func (s *Set) QualifierElements() []int32 { return s.qualifierElements() }

// Unconditioned reports whether the vocabulary, extension set or spine
// named name has no mapping bounded by model years or qualified: a
// translation from it, or to it, then reads neither the query's model
// year nor its decode, and answers alike for every vehicle. false when
// the set has no such file.
func (s *Set) Unconditioned(name string) bool {
	f := s.byName[name]
	return f != nil && f.Kind != KindCatalog && slices.Contains(s.files, f) && !s.conditioned()[f]
}

// Files are the vocabularies, extension sets and spines, in load order:
// what translate and list read. The catalog is Catalog's.
func (s *Set) Files() []*File { return s.files }

// Catalog is the catalog loaded with the files, nil when there is none.
// A fit (ADR 0018) translates a request's vehicle to the catalog's
// vehicle vocabulary through the Set, then asks the Catalog.
func (s *Set) Catalog() *Catalog { return s.fitments }

// Stock are the stock files loaded with the files, in load order
// (ADR 0019).
func (s *Set) Stock() []*File { return s.stock }

// Profiles are the profiles loaded with the files, in load order (#427).
func (s *Set) Profiles() []*File { return s.profiles }

// File is the loaded file named name, the catalog included, nil when
// nothing loaded has that name.
func (s *Set) File(name string) *File { return s.byName[name] }

// ServerOnly reports whether the loaded file named name is server-only:
// its header marks it (#440), or it is a catalog whose spine, vehicle
// vocabulary or filed-under vocabulary is marked, or whose vehicles name
// an extension of a marked extension set (#443), since its lines carry
// their ids, codes and names. false when nothing so named is loaded.
func (s *Set) ServerOnly(name string) bool {
	f := s.byName[name]
	switch {
	case f == nil:
		return false
	case f.ServerOnly:
		return true
	case f.Kind != KindCatalog:
		return false
	}
	for _, n := range []string{f.Spine, f.Vehicles, f.FiledUnder} {
		if g := s.byName[n]; g != nil && g.ServerOnly {
			return true
		}
	}
	return s.catalogExt != nil && s.fitments.File() == f && s.catalogExt()
}

// normalized is values, each normalized as c has it.
func normalized(values []string, c Case) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = c.Normalize(v)
	}
	return out
}

// compareKeys orders list keys: field by field, bytewise.
func compareKeys(a, b []string) int {
	for i := range min(len(a), len(b)) {
		if c := cmp.Compare(a[i], b[i]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a), len(b))
}

// spineOf is the spine a vocabulary routes through: its declared spine, or
// vPIC's for a vehicle vocabulary.
func spineOf(f *File) string {
	if f.Subject == SubjectPart {
		return f.Spine
	}
	return Reserved
}

// RequestError is a translate or list request the loaded files refuse
// (ADR 0012): an unknown vocabulary, entry fields other than the
// vocabulary's, a target on another spine. Pointer is a JSON Pointer into
// the request at the offending value.
type RequestError struct {
	Pointer string
	Detail  string
}

func (e *RequestError) Error() string { return e.Pointer + ": " + e.Detail }

func refuse(ptr, format string, a ...any) error {
	return &RequestError{ptr, fmt.Sprintf(format, a...)}
}

// vocabulary finds the loaded vocabulary name, refusing at ptr a name
// nothing loaded has, or one that is not a vocabulary.
func (s *Set) vocabulary(name, ptr string) (*File, error) {
	if name == Reserved {
		return nil, refuse(ptr, "%q is the vehicle spine, not a vocabulary", name)
	}
	f := s.byName[name]
	switch {
	case f == nil:
		return nil, refuse(ptr, "no vocabulary %q is loaded", name)
	case f.Kind != KindVocabulary:
		return nil, refuse(ptr, "%q is %s, not a vocabulary", name, f.Kind.noun())
	}
	return f, nil
}

// LinkStock links f, a stock file read on its own (Read), to take the
// place of old, a stock file s was made with or one that took its place
// since (ADR 0029): it resolves f's rows' parts and vehicles against s's
// files, as Link does those of a stock file loaded with them. f is
// refused, with Faults, when it is no stock file, is a connector's, names
// another source than old or holds the other kind, and for every fault
// Link finds in a stock file. s is not changed, and neither is old: the
// caller serves f in old's place.
func (s *Set) LinkStock(f, old *File) error {
	switch {
	case f.Kind != KindStock:
		return Faults{fault(f.Path, 1, "/kind: the file is %s now, not a stock source: only a stock file is read again", f.Kind.noun())}
	case f.Name != old.Name:
		return Faults{fault(f.Path, 1, "/name: the file names %q now, and was loaded as %q: a source keeps its name while nitrovin runs", f.Name, old.Name)}
	case f.Holds != old.Holds:
		return Faults{fault(f.Path, 1, "/source: the file holds a %s now, and was loaded holding a %s: a source keeps what it holds while nitrovin runs", f.Holds, old.Holds)}
	case f.Connector != nil:
		return Faults{fault(f.Path, 1, "/connector: the file is a connector's now, and was loaded with its rows: a source keeps how it is read while nitrovin runs")}
	}
	var catalog *File
	if s.fitments != nil {
		catalog = s.fitments.f
	}
	if faults := linkStock(f, s.byName, catalog); len(faults) > 0 {
		return faults
	}
	return nil
}

// StockDrift measures f, a stock file linked beside s's files (Link, or
// LinkStock), as Drift does a stock file among them: a shelf's orphan
// rows, and field names that look personal. Findings come in line order.
func (s *Set) StockDrift(f *File) []Finding {
	d := newDrifts(s.month, nil)
	d.f = f
	var c *Catalog
	if g := s.byName[f.StockCatalog]; g != nil {
		c = g.Catalog()
	}
	d.stock(c)
	return d.out
}
