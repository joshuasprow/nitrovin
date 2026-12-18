package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// A visitor's inventory files in the browser (#429): each stored whole
// by its name, the file's own, beside the column map of its header
// (inventory.go). They are not vocabularies: no Set links them, and
// opening the Library reads none. A page reads one when it names it.

// InventoryRecord is one stored inventory file: its name, the file's,
// its size, its rows as read, when it was stored, and the key of its
// header, which its column map is kept by.
type InventoryRecord struct {
	Name   string    `json:"name"`
	Size   int       `json:"size"`
	Rows   int       `json:"rows"`
	Stored time.Time `json:"stored"`
	Key    string    `json:"key"`
}

// SizeText is the file's size in words; RowsText its rows.
func (r InventoryRecord) SizeText() string { return sizeText(r.Size) }
func (r InventoryRecord) RowsText() string { return count(r.Rows) }

// Href is the landing on the file.
func (r InventoryRecord) Href() string { return inventoryFileHref(r.Name) }

// InventoryDisk is where the browser keeps inventory files and their
// column maps, as the worker's script does (disk.js's
// "nitrovin-inventory"): apart from the vocabularies, so an older release
// opening those never meets them.
type InventoryDisk interface {
	// Inventories are the stored inventory files' records.
	Inventories() ([]InventoryRecord, error)
	// InventoryText is the stored file name's bytes; ok is false when
	// none is stored.
	InventoryText(name string) (text []byte, ok bool, err error)
	// PutInventory stores a file, replacing one of the same name, and
	// drops the replaced file's column map when no stored file has its
	// key any more.
	PutInventory(rec InventoryRecord, text []byte) error
	// RemoveInventory drops the file name, and the column map of its
	// header's key when no other stored file has that key.
	RemoveInventory(name string) error
	// ColumnMap is the column map kept by key, nil when none is.
	ColumnMap(key string) ([]byte, error)
	PutColumnMap(key string, m []byte) error
}

// LoadInventory reads data, a visitor's file picked as name, as an
// inventory (readInventory) and stores it, replacing a file of the same
// name. A file this page cannot read is refused in words, nothing
// stored.
func (l *Library) LoadInventory(name string, data []byte) (InventoryRecord, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "inventory.csv"
	}
	f, err := readInventory(name, data)
	if err != nil {
		return InventoryRecord{}, err
	}
	rec := InventoryRecord{Name: name, Size: len(data), Rows: len(f.Lines), Stored: l.now().UTC().Truncate(time.Second), Key: headerKey(f.Header)}
	if err := l.disk.PutInventory(rec, data); err != nil {
		return InventoryRecord{}, fmt.Errorf("storing %s in this browser: %w", name, err)
	}
	return rec, nil
}

// Inventories are the stored inventory files, by name.
func (l *Library) Inventories() ([]InventoryRecord, error) {
	recs, err := l.disk.Inventories()
	if err != nil {
		return nil, err
	}
	slices.SortFunc(recs, func(a, b InventoryRecord) int { return strings.Compare(a.Name, b.Name) })
	return recs, nil
}

// inventory is the stored file name, read, with its record.
func (l *Library) inventory(name string) (*inventoryFile, InventoryRecord, error) {
	recs, err := l.disk.Inventories()
	if err != nil {
		return nil, InventoryRecord{}, err
	}
	i := slices.IndexFunc(recs, func(r InventoryRecord) bool { return r.Name == name })
	text, ok, err := l.disk.InventoryText(name)
	if err != nil {
		return nil, InventoryRecord{}, err
	}
	if i < 0 || !ok {
		return nil, InventoryRecord{}, &pageError{Status: http.StatusNotFound, Message: "This browser holds no inventory file named " + name +
			". An inventory file stays in the browser it was loaded into: open this link there, or load the file again in Your own files, on /"}
	}
	f, err := readInventory(name, text)
	return f, recs[i], err
}

// RemoveInventory drops the stored file name, and its column map unless
// another stored file has its header.
func (l *Library) RemoveInventory(name string) error {
	if _, _, err := l.inventory(name); err != nil {
		return err
	}
	return l.disk.RemoveInventory(name)
}

// columnMapOf is the column map kept for key, nil when none is.
func (l *Library) columnMapOf(key string) (*columnMap, error) {
	b, err := l.disk.ColumnMap(key)
	if err != nil || b == nil {
		return nil, err
	}
	var m columnMap
	if err := json.Unmarshal(b, &m); err != nil {
		// A map this release cannot read is guessed again, as none.
		return nil, nil
	}
	return &m, nil
}

// putColumnMap keeps m for key.
func (l *Library) putColumnMap(key string, m columnMap) error {
	b, err := json.Marshal(m)
	if err != nil { // a columnMap marshals: unreachable
		panic(err)
	}
	return l.disk.PutColumnMap(key, b)
}

// guessVehicleVocabulary is the vehicle vocabulary among offered whose
// entries most of f's first rows name, by a column of the vehicle or the
// columns of its fields as guessColumns places them for it, "" when none
// names more than half of them. Of two that name as many, one no loaded
// profile speaks is the guess: a yard names its vehicles in its own words,
// and a partner's vocabulary that happens to spell them alike is not
// those.
func (l *Library) guessVehicleVocabulary(f *inventoryFile, offered []vehicleVocabulary) string {
	set := l.state.Load().set
	sample := f.Lines[:min(len(f.Lines), guessSample)]
	if set == nil || len(sample) == 0 {
		return ""
	}
	spoken := map[string]bool{}
	for _, p := range set.Profiles() {
		spoken[p.Profile.Vehicles.Name] = true
	}
	best, most, own := "", 0, false
	for _, p := range offered {
		v := set.File(p.Name)
		if v == nil {
			continue
		}
		columns, _ := guessColumns(f, p.Fields)
		n := 0
		for _, cells := range sample {
			entry := map[string]string{}
			for i, c := range cells[:min(len(cells), len(columns))] {
				if k, ok := vehicleFieldOf(columns[i]); ok {
					entry[k] = strings.TrimSpace(c)
				} else if columns[i] == "vehicle" && len(p.Fields) == 1 {
					entry[p.Fields[0]] = strings.TrimSpace(c)
				}
			}
			if _, ok := v.Entry(entry); ok {
				n++
			}
		}
		if n > most || n == most && !own && !spoken[p.Name] {
			best, most, own = p.Name, n, !spoken[p.Name]
		}
	}
	if most*2 <= len(sample) {
		return ""
	}
	return best
}

// guessVocabulary is the part vocabulary among offered whose entries most
// of the first values of f's column of field are, "" when no column holds
// field or no vocabulary has more than half of them.
func (l *Library) guessVocabulary(f *inventoryFile, columns []string, field string, offered []fieldVocabulary) string {
	i := slices.Index(columns, field)
	if i < 0 {
		return ""
	}
	values := f.values(i, guessSample)
	set := l.state.Load().set
	if set == nil || len(values) == 0 {
		return ""
	}
	best, most := "", 0
	for _, p := range offered {
		v := set.File(p.Name)
		if v == nil {
			continue
		}
		n := 0
		for _, s := range values {
			if _, ok := v.Entry(map[string]string{p.Field: s}); ok {
				n++
			}
		}
		if n > most {
			best, most = p.Name, n
		}
	}
	if most*2 <= len(values) {
		return ""
	}
	return best
}
