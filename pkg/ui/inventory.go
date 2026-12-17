package ui

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// The inventory (#429, ADR 0030): what the page scores through
// acceptance. Its inputs are a visitor's own CSV, the seed's Demo Yard and
// a deployer's stock sources, each offered in the Vocabularies dialog.
//
// A visitor's file stays in the browser, as a vocabulary does (ADR 0013):
// vocab.js hands it to the worker by postMessage, the worker reads it
// (readInventory) and keeps it in IndexedDB with the column map its
// headers last had, and /ui/inventory?file=<name> is the worker's alone:
// the column map, then the file scored by the browser's Library, the same
// code as the server's, whose only request is its VINs to /v1/decode. The
// column map is kept by the file's header, so a later export with the
// same header reuses it.
//
// The Demo Yard (?demo=demo-yard) and a stock source (?source=<name>) are
// the server's, so their links mean the same with JavaScript on or off:
// worker.js sends them to the server. The Demo Yard is offered where the
// server loaded the seed: its profiles, and the part vocabularies its
// part codes and interchange numbers are entries of.
//
// The scored answer shows here in its plainest form, a table a profile;
// the scoreboard (#430) replaces it.

const (
	inventoryPath       = "/ui/inventory"
	inventoryMapPath    = "/ui/inventory/map"
	inventoryRemovePath = "/ui/inventory/remove"
	// maxInventoryBytes and maxInventoryRows are the most a visitor's
	// file may hold: the page states them, vocab.js refuses a larger file
	// before reading it, and readInventory before parsing it, and stops
	// reading past the rows. A larger inventory is a stock source.
	maxInventoryBytes = 10_000_000
	maxInventoryRows  = 50_000
	// previewValues is how many of a column's first values the column map
	// shows beside its guess.
	previewValues = 3
	// guessSample is how many of a column's first values a guess from
	// values reads.
	guessSample = 50
)

// demoYard is the Demo Yard's name in a link (?demo=), and its file's.
const demoYard = "demo-yard"

// demoYardVocabularies are the part vocabularies the Demo Yard's part
// codes and interchange numbers are entries of (docs/vocabularies.md,
// "The seed"); a server offers the Demo Yard once it has loaded both.
var demoYardVocabularies = map[string]string{"part_code": "demo-yard-codes", "interchange": "demo-interchange-parts"}

// inventoryField is one row field a column can hold (vocab.RowFields),
// with the words the column map says it in.
type inventoryField struct {
	Field, Label string
}

// inventoryFields are the row fields, in vocab.RowFields' order.
var inventoryFields = []inventoryField{
	{"stock_number", "Stock number"},
	{"vin", "VIN"},
	{"part_code", "Part code"},
	{"interchange", "Interchange number"},
	{"oe_number", "OE number"},
	{"grade", "Grade"},
	{"price", "Price"},
	{"location", "Location"},
	{"side", "Side"},
}

// fieldLabel is field's words, "Ignore" for none.
func fieldLabel(field string) string {
	for _, f := range inventoryFields {
		if f.Field == field {
			return f.Label
		}
	}
	return "Ignore"
}

// headerFields are the common spellings of a column's header for each row
// field, folded (foldHeader): a header that folds to one of them is that
// field's column.
var headerFields = func() map[string]string {
	m := map[string]string{}
	for field, names := range map[string][]string{
		"stock_number": {"stock", "stockno", "stocknum", "stocknumber", "stockid", "sku", "tag", "tagno", "tagnumber", "itemnumber", "inventorynumber", "partstock"},
		"vin":          {"vin", "vinno", "vinnumber", "vehiclevin", "vin17"},
		"part_code":    {"partcode", "parttypecode", "ptcode", "code"},
		"interchange":  {"interchange", "interchangeno", "interchangenumber", "interchangenum", "ic", "icnumber", "icno"},
		"oe_number":    {"oe", "oeno", "oenumber", "oem", "oemno", "oemnumber", "oepartnumber", "oempartnumber", "partnumber", "partno", "mfrpartnumber"},
		"grade":        {"grade", "partgrade", "qualitygrade"},
		"price":        {"price", "listprice", "retail", "retailprice", "sellprice", "sellingprice", "saleprice", "askingprice"},
		"location":     {"location", "loc", "bin", "binlocation", "site", "branch", "store", "warehouse"},
		"side":         {"side", "lr", "leftright"},
	} {
		for _, n := range names {
			m[n] = field
		}
	}
	return m
}()

// foldHeader is h folded for headerFields: lower case, only its letters
// and digits, so "Stock #", "stock_no" and "STOCK NO." are "stock" and
// "stockno".
func foldHeader(h string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(h) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// The shapes a guess from values reads: a VIN of 17 characters, and money
// with cents.
var (
	vinShape   = regexp.MustCompile(`^[A-HJ-NPR-Z0-9]{17}$`)
	moneyShape = regexp.MustCompile(`^\$?[0-9]{1,3}(,?[0-9]{3})*\.[0-9]{2}$`)
)

// inventoryFile is an inventory file as read: its header, a cell list a
// line kept, and what reading skipped.
type inventoryFile struct {
	Header []string
	Lines  [][]string
	// Blank are the lines skipped as blank: empty, or every cell empty.
	Blank int
}

// readInventory reads data, the file name, as an inventory CSV: a header,
// then a row a line. It reads a byte-order mark, Windows line endings,
// quoted cells, and a comma, semicolon or tab between cells, whichever
// the header has most of; text that is not UTF-8 is read as Latin-1, as
// older yard systems export it. A blank line is skipped and counted. It
// refuses, in words that say which, a file over maxInventoryBytes before
// reading it, one that is empty, is no CSV, or has only a header, and one
// past maxInventoryRows.
func readInventory(name string, data []byte) (*inventoryFile, error) {
	refuse := func(format string, a ...any) error {
		return &pageError{Status: http.StatusUnprocessableEntity, Message: name + " " + fmt.Sprintf(format, a...)}
	}
	if len(data) > maxInventoryBytes {
		return nil, refuse("is %s; an inventory file here may be %s at most. Score a larger inventory as a stock source on a server.", sizeText(len(data)), sizeText(maxInventoryBytes))
	}
	data = bytes.TrimPrefix(data, []byte("\ufeff"))
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, refuse("is empty: export the inventory again, with its header and its rows.")
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return nil, refuse("is not a CSV: it holds binary data, as a spreadsheet's own file does. Export the inventory as CSV, its cells separated by commas, semicolons or tabs.")
	}
	if !utf8.Valid(data) {
		latin := make([]rune, len(data))
		for i, c := range data {
			latin[i] = rune(c)
		}
		data = []byte(string(latin))
	}
	comma := sniffComma(data)
	if comma == 0 {
		return nil, refuse("is not a CSV: its first line, the header, has no comma, semicolon or tab between columns. Export the inventory as CSV, its first line naming its columns.")
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma, r.FieldsPerRecord, r.LazyQuotes = comma, -1, true
	f := &inventoryFile{}
	line, off := 1, 0 // the line the next record would start on, at offset off
	for {
		cells, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, refuse("is not a CSV this page reads: %v.", err)
		}
		start, _ := r.FieldPos(0)
		skipped := start - line
		next := int(r.InputOffset())
		line += bytes.Count(data[off:next], []byte("\n"))
		off = next
		if f.Header == nil {
			f.Header = make([]string, len(cells))
			for i, c := range cells {
				if f.Header[i] = strings.TrimSpace(c); f.Header[i] == "" {
					f.Header[i] = "Column " + strconv.Itoa(i+1)
				}
			}
			continue
		}
		f.Blank += skipped
		if !slices.ContainsFunc(cells, func(c string) bool { return strings.TrimSpace(c) != "" }) {
			f.Blank++
			continue
		}
		if len(f.Lines) == maxInventoryRows {
			return nil, refuse("has more than %s rows; an inventory file here may have %s at most. Score a larger inventory as a stock source on a server.", count(maxInventoryRows), count(maxInventoryRows))
		}
		f.Lines = append(f.Lines, cells)
	}
	if len(f.Lines) == 0 {
		return nil, refuse("has only a header, no rows: export the inventory again, with its rows.")
	}
	return f, nil
}

// sniffComma is the separator the first line that is not blank has most
// of, outside quotes: a comma, a semicolon or a tab, the comma first on a
// tie; 0 when it has none.
func sniffComma(data []byte) rune {
	text := bytes.TrimLeft(data, "\r\n\t ")
	n := map[rune]int{}
	quoted := false
	for _, c := range string(text) {
		if c == '"' {
			quoted = !quoted
		}
		if c == '\n' && !quoted {
			break
		}
		if !quoted {
			n[c]++
		}
	}
	var best rune
	for _, c := range []rune{',', ';', '\t'} {
		if n[c] > n[best] {
			best = c
		}
	}
	return best
}

// count is n with thousands separated: 10,000.
func count(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// money is d in dollars, thousands separated: $1,234.50.
func money(d contract.Dollars) string {
	return "$" + count(int(d/100)) + fmt.Sprintf(".%02d", d%100)
}

// values are column i's first n distinct values that are not blank.
func (f *inventoryFile) values(i, n int) []string {
	var out []string
	for _, cells := range f.Lines {
		if i >= len(cells) {
			continue
		}
		if v := strings.TrimSpace(cells[i]); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
			if len(out) == n {
				break
			}
		}
	}
	return out
}

// How a column's field was decided, which the column map says beside it.
const (
	byHeader = "header"
	byValues = "values"
	bySaved  = "saved"
)

// guessColumns is a field a column of f, "" for one it ignores, and how
// each was decided: from its header (headerFields), else, for a field no
// header gave, from its values, a VIN's shape or money's; a column
// neither places is ignored, how "". A field is one column's: a second
// column it would fit is ignored.
func guessColumns(f *inventoryFile) (fields, how []string) {
	fields, how = make([]string, len(f.Header)), make([]string, len(f.Header))
	taken := map[string]bool{}
	for i, h := range f.Header {
		if field := headerFields[foldHeader(h)]; field != "" && !taken[field] {
			fields[i], how[i], taken[field] = field, byHeader, true
		}
	}
	for _, shape := range []struct {
		field string
		re    *regexp.Regexp
	}{{"vin", vinShape}, {"price", moneyShape}} {
		if taken[shape.field] {
			continue
		}
		for i := range f.Header {
			if fields[i] != "" || headerFields[foldHeader(f.Header[i])] != "" {
				continue
			}
			vs := f.values(i, guessSample)
			fit := 0
			for _, v := range vs {
				if shape.re.MatchString(strings.ToUpper(v)) {
					fit++
				}
			}
			if len(vs) > 0 && fit*5 >= len(vs)*4 {
				fields[i], how[i], taken[shape.field] = shape.field, byValues, true
				break
			}
		}
	}
	return fields, how
}

// columnMap is what a visitor's file means, kept in the browser by its
// header's key: a field a column ("" ignores it), the part vocabulary of
// the part codes and the interchange numbers, and whether it carries no
// price.
type columnMap struct {
	Columns      []string          `json:"columns"`
	Vocabularies map[string]string `json:"vocabularies,omitempty"`
	Unpriced     bool              `json:"unpriced,omitempty"`
	Saved        time.Time         `json:"saved"`
}

// headerKey is the key a column map is kept by: the header, as JSON, so
// that a later export with the same header finds it.
func headerKey(header []string) string {
	b, err := json.Marshal(header)
	if err != nil { // a []string marshals: unreachable
		panic(err)
	}
	return string(b)
}

// inventoryRead is what reading a file found besides its rows: the rows
// kept, the blank lines skipped, the rows kept whose number of cells is
// not the header's, and those whose price acceptance cannot read
// (contract.AcceptancePrice), each scored with its problem.
type inventoryRead struct {
	Rows, Blank, Ragged, BadPrice int
}

// Text is what reading found, in words: "2,000 rows read · 3 blank lines
// skipped".
func (r inventoryRead) Text() string {
	n := func(k int, one, many string) string {
		if k == 1 {
			return "1 " + one
		}
		return count(k) + " " + many
	}
	parts := []string{n(r.Rows, "row read", "rows read")}
	if r.Blank > 0 {
		parts = append(parts, n(r.Blank, "blank line skipped", "blank lines skipped"))
	}
	if r.Ragged > 0 {
		parts = append(parts, n(r.Ragged, "row kept whose number of cells is not the header's", "rows kept whose number of cells is not the header's"))
	}
	if r.BadPrice > 0 {
		parts = append(parts, n(r.BadPrice, "row kept whose price cannot be read", "rows kept whose price cannot be read"))
	}
	return strings.Join(parts, " · ")
}

// rows are f's lines as acceptance rows by columns, a field a column: each
// cell trimmed, a blank one absent, and a line of more or fewer cells
// than the header names kept with that problem. read counts what the
// rows hold that acceptance reports with them.
func (f *inventoryFile) rows(columns []string) ([]contract.AcceptanceRow, inventoryRead) {
	read := inventoryRead{Rows: len(f.Lines), Blank: f.Blank}
	price := slices.Index(columns, "price")
	out := make([]contract.AcceptanceRow, len(f.Lines))
	for n, cells := range f.Lines {
		row := contract.AcceptanceRow{Fields: map[string]string{}}
		for i, c := range cells[:min(len(cells), len(columns))] {
			if c = strings.TrimSpace(c); c != "" && columns[i] != "" {
				row.Fields[columns[i]] = c
			}
		}
		if len(cells) != len(f.Header) {
			read.Ragged++
			row.Problems = []contract.AcceptanceProblem{{Detail: fmt.Sprintf("the line has %d cells; the header names %d columns", len(cells), len(f.Header))}}
		}
		if price >= 0 {
			if p, ok := row.Fields["price"]; ok {
				if _, err := contract.AcceptancePrice(p); err != nil {
					read.BadPrice++
				}
			}
		}
		out[n] = row
	}
	return out, read
}

// fieldVocabulary is a loaded part vocabulary of one field, which a
// column of part codes or interchange numbers can be entries of.
type fieldVocabulary struct {
	Name, Field, Version string
}

// fieldVocabularies are the loaded part vocabularies of one field, by name.
func fieldVocabularies(cat []contract.CatalogEntry) []fieldVocabulary {
	var out []fieldVocabulary
	for _, c := range cat {
		if c.Kind == string(vocab.KindVocabulary) && c.Subject == string(vocab.SubjectPart) && len(c.Fields) == 1 {
			out = append(out, fieldVocabulary{Name: c.Name, Field: c.Fields[0], Version: c.Version})
		}
	}
	slices.SortFunc(out, func(a, b fieldVocabulary) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// The views.

// inventoryInputs are the inventory's inputs, as the Vocabularies dialog
// and /ui/inventory offer them: the Demo Yard, when the server can score
// it, the server's stock sources, and whether a visitor's own file can
// load here (the worker), with its limits.
type inventoryInputs struct {
	DemoYard bool
	Sources  []contract.VocabularyFile
	Worker   bool
	// Browser marks the inputs the worker draws, with a visitor's own
	// file's loader and Files, the ones this browser keeps.
	Browser bool
	Files   []InventoryRecord
}

// MaxBytes and MaxRows are a visitor's file's limits, as the page says
// them; MaxBytesValue is the first, as vocab.js checks it.
func (inventoryInputs) MaxBytes() string   { return sizeText(maxInventoryBytes) }
func (inventoryInputs) MaxRows() string    { return count(maxInventoryRows) }
func (inventoryInputs) MaxBytesValue() int { return maxInventoryBytes }

// inventoryView is /ui/inventory: the inputs alone, or one input and its
// scored answer; for a visitor's file, its column map first.
type inventoryView struct {
	Title string
	// Inputs is the page with no input chosen.
	Inputs *inventoryInputs
	// What says what is scored, in words.
	What string
	// Invented says every value of the input is invented.
	Invented bool
	// Read is what reading a file found, nil for a stock source.
	Read *inventoryRead
	// Map is a visitor's file's column map, Vocab a stock source's
	// choice of part vocabularies.
	Map   *mapView
	Vocab *vocabChoice
	// File is a visitor's file's name, which its Remove names.
	File string
	// Error is why nothing is scored, in words.
	Error string
	Score *scoreView
}

// mapView is a visitor's file's column map as the page draws it: a row a
// column, the fields no column holds, and the part vocabularies.
type mapView struct {
	File    string
	Columns []mapColumn
	// Unfilled are the fields no column holds.
	Unfilled []string
	Vocab    vocabChoice
	Unpriced bool
	// Saved is when the map was kept, zero for a guess.
	Saved time.Time
	// Problem is why a map sent was not kept, "" for none.
	Problem string
}

// mapColumn is one column: its position, header, first values, its field
// ("" ignores it) and how that was decided.
type mapColumn struct {
	Index         int
	Header        string
	Values        []string
	Field, How    string
	FieldsOffered []inventoryField
}

// HowText is how the column's field was decided, in words.
func (c mapColumn) HowText() string {
	switch {
	case c.How == bySaved:
		return "kept for this header"
	case c.How == byHeader:
		return "from its header"
	case c.How == byValues:
		return "from its values"
	case c.Field == "":
		return "not placed: ignored"
	}
	return "your choice"
}

// vocabChoice is the part vocabularies the rows' part codes and
// interchange numbers are entries of, and the loaded ones to choose
// among.
type vocabChoice struct {
	PartCode, Interchange string
	Offered               []fieldVocabulary
	// Source is the stock source the choice is for, "" for a file.
	Source string
}

// scoreView is an acceptance's answer as the page shows it, plainly: a
// table a profile.
type scoreView struct {
	Profiles []profileView
	// Sources are what was scored: the rows, or a stock source with its
	// version and as-of date.
	Sources []contract.AcceptanceSource
	// Request and Answer are the request, its rows left out, and the
	// answer's JSON, for an integrator.
	Request, Answer template.HTML
}

// profileView is one profile's scoreboard.
type profileView struct {
	contract.AcceptanceProfile
	Dollars *dollarsView
}

// dollarsView is a profile's dollars, in words.
type dollarsView struct {
	Total, Accepted, Dropped, Unknown string
}

// DollarsOf is d in words, "" when it is absent (an unpriced source).
func (profileView) DollarsOf(d *contract.Dollars) string {
	if d == nil {
		return ""
	}
	return money(*d)
}

// newScoreView is a's answer as the page shows it, req its request.
func newScoreView(req contract.AcceptanceRequest, a contract.Acceptance) (*scoreView, error) {
	v := &scoreView{Sources: a.Sources}
	for _, p := range a.Profiles {
		pv := profileView{AcceptanceProfile: p}
		if d := p.Dollars; d != nil {
			pv.Dollars = &dollarsView{Total: money(d.Total), Accepted: money(d.Accepted), Dropped: money(d.Dropped), Unknown: money(d.Unknown)}
		}
		v.Profiles = append(v.Profiles, pv)
	}
	shown := struct {
		Rows         string            `json:"rows,omitempty"`
		Stock        []string          `json:"stock,omitempty"`
		Vocabularies map[string]string `json:"vocabularies,omitempty"`
		Unpriced     bool              `json:"unpriced,omitempty"`
		Limit        int               `json:"limit"`
	}{Stock: req.Stock, Vocabularies: req.Vocabularies, Unpriced: req.Unpriced}
	if req.Rows != nil {
		shown.Rows = fmt.Sprintf("the %s rows above, each an object of the fields mapped", count(len(req.Rows)))
	}
	var err error
	if v.Request, err = jsonText(shown); err != nil {
		return nil, err
	}
	if v.Answer, err = jsonText(a); err != nil {
		return nil, err
	}
	return v, nil
}

// SourceText is a source of the answer in words.
func (scoreView) SourceText(s contract.AcceptanceSource) string {
	if s.Kind == contract.AcceptanceRows {
		return count(s.Rows) + " rows"
	}
	t := "stock source " + s.Name
	if s.Version != "" {
		t += " " + s.Version
	}
	if s.AsOf != "" {
		t += ", as of " + s.AsOf
	}
	if s.Status != contract.StockAvailable {
		t += ", " + s.Status
		if s.Reason != "" {
			t += ": " + s.Reason
		}
		return t
	}
	return t + ", " + count(s.Rows) + " rows"
}

// CountText is n with thousands separated.
func (scoreView) CountText(n int) string { return count(n) }

// inventoryInputsOf are the inputs the handler offers: in the browser,
// with the files it keeps.
func (h *Handler) inventoryInputsOf() (inventoryInputs, error) {
	in := inventoryInputs{DemoYard: h.demoYardOffered(), Worker: h.worker != nil || h.lib != nil, Browser: h.lib != nil}
	for _, f := range h.serverFiles() {
		if f.Kind == string(vocab.KindStock) {
			in.Sources = append(in.Sources, f)
		}
	}
	if h.lib != nil {
		var err error
		if in.Files, err = h.lib.Inventories(); err != nil {
			return inventoryInputs{}, err
		}
	}
	return in, nil
}

// demoYardOffered reports whether the server scores the Demo Yard: it
// loaded a profile, and both of the Demo Yard's part vocabularies
// (demoYardVocabularies). The browser's files do not count: the Demo
// Yard is the server's.
func (h *Handler) demoYardOffered() bool {
	files := h.serverFiles()
	if !slices.ContainsFunc(files, func(f contract.VocabularyFile) bool { return f.Kind == string(vocab.KindProfile) }) {
		return false
	}
	for _, name := range demoYardVocabularies {
		if !slices.ContainsFunc(files, func(f contract.VocabularyFile) bool { return f.Name == name }) {
			return false
		}
	}
	return true
}

// inventory is GET /ui/inventory: the inputs, or one scored.
func (h *Handler) inventory(r *http.Request) (view, error) {
	q := r.URL.Query()
	cat, err := h.catalog()
	if err != nil {
		return view{}, err
	}
	switch {
	case q.Has("file"):
		return h.inventoryFile(r, q.Get("file"), cat, nil)
	case q.Has("demo"):
		return h.inventoryDemo(r, q.Get("demo"))
	case q.Has("source"):
		return h.inventorySource(r, q, cat)
	}
	in, err := h.inventoryInputsOf()
	if err != nil {
		return view{}, err
	}
	return view{title: "Inventory", template: "inventory", data: &inventoryView{Title: "Inventory", Inputs: &in}, vocabDialog: true}, nil
}

// score answers req through the pages, as /v1/acceptance does: a
// refusal is the page's words, which the view says instead of a score.
func (h *Handler) score(r *http.Request, v *inventoryView, req contract.AcceptanceRequest) error {
	a, err := h.p.Acceptance(r.Context(), req)
	if err != nil {
		_, words, fault := refusal(err)
		if fault != nil {
			return fault
		}
		v.Error = words
		return nil
	}
	if len(a.Profiles) == 0 {
		v.Error = "No partner's profile is loaded here, so nothing is scored. A profile loads as a vocabulary does: on a server with --vocab, or in Vocabularies."
		return nil
	}
	v.Score, err = newScoreView(req, a)
	return err
}

// inventoryDemo is the Demo Yard scored: its columns mapped as their
// headers say, its part codes and interchange numbers read through the
// seed's vocabularies, against every profile loaded.
func (h *Handler) inventoryDemo(r *http.Request, name string) (view, error) {
	if name != demoYard || !h.demoYardOffered() || demoYardCSV == nil {
		msg := "This nitrovin offers no inventory named " + strconv.Quote(name) + "."
		if name == demoYard {
			msg = "The Demo Yard scores on a server that loaded the seed's profiles and vocabularies: nitrovin --vocab pkg/ui/demo --vocab pkg/ui/demo/seed serve. This one did not."
		}
		return view{}, &pageError{Status: http.StatusNotFound, Message: msg}
	}
	f, err := readInventory(demoYard+".csv", demoYardCSV)
	if err != nil { // the seed is the build's own
		return view{}, err
	}
	columns, _ := guessColumns(f)
	rows, read := f.rows(columns)
	v := &inventoryView{Title: "The Demo Yard", What: fmt.Sprintf("The Demo Yard, %s.csv: an invented yard's export of %s parts.", demoYard, count(len(rows))), Invented: true, Read: &read}
	if err := h.score(r, v, contract.AcceptanceRequest{Rows: rows, Vocabularies: demoYardVocabularies, Limit: contract.Value(int32(0))}); err != nil {
		return view{}, err
	}
	return view{title: v.Title, template: "inventory", data: v, vocabDialog: true}, nil
}

// inventorySource is a stock source of the server's scored, its part
// codes and interchange numbers read through the part vocabularies the
// query names.
func (h *Handler) inventorySource(r *http.Request, q url.Values, cat []contract.CatalogEntry) (view, error) {
	name := q.Get("source")
	in, err := h.inventoryInputsOf()
	if err != nil {
		return view{}, err
	}
	i := slices.IndexFunc(in.Sources, func(f contract.VocabularyFile) bool { return f.Name == name })
	if i < 0 {
		return view{}, &pageError{Status: http.StatusNotFound, Message: "This nitrovin has no stock source named " + strconv.Quote(name) + "."}
	}
	choice := vocabChoice{PartCode: q.Get("part_code"), Interchange: q.Get("interchange"), Offered: fieldVocabularies(cat), Source: name}
	v := &inventoryView{Title: "Stock source " + name, What: "Stock source " + name + ", scored where it is loaded, on this nitrovin's server.", Vocab: &choice}
	req := contract.AcceptanceRequest{Stock: []string{name}, Vocabularies: choice.vocabularies(), Limit: contract.Value(int32(0))}
	if err := h.score(r, v, req); err != nil {
		return view{}, err
	}
	return view{title: v.Title, template: "inventory", data: v, vocabDialog: true}, nil
}

// vocabularies is the choice as a request's: each field chosen, nil for
// none.
func (c vocabChoice) vocabularies() map[string]string {
	var out map[string]string
	for field, name := range map[string]string{"part_code": c.PartCode, "interchange": c.Interchange} {
		if name == "" {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[field] = name
	}
	return out
}

// inventoryFile is a visitor's file, the browser's: its column map,
// kept or guessed, then its rows scored. sent is a column map the visitor
// sent and was refused, which the page shows with its problem.
func (h *Handler) inventoryFile(r *http.Request, name string, cat []contract.CatalogEntry, sent *mapView) (view, error) {
	if h.lib == nil {
		return view{}, &pageError{Status: http.StatusNotFound, Message: "An inventory file you load is kept in your browser and read there, never uploaded: this server holds none. Open this link in the browser that holds " + name + ", with JavaScript."}
	}
	f, rec, err := h.lib.inventory(name)
	if err != nil {
		return view{}, err
	}
	offered := fieldVocabularies(cat)
	m, err := h.lib.columnMapOf(rec.Key)
	if err != nil {
		return view{}, err
	}
	mv := &mapView{File: name, Vocab: vocabChoice{Offered: offered}}
	columns, how := guessColumns(f)
	if m != nil && len(m.Columns) == len(f.Header) {
		columns, mv.Saved, mv.Unpriced = m.Columns, m.Saved, m.Unpriced
		for i := range how {
			how[i] = bySaved
		}
		mv.Vocab.PartCode, mv.Vocab.Interchange = m.Vocabularies["part_code"], m.Vocabularies["interchange"]
	} else {
		mv.Vocab.PartCode = h.lib.guessVocabulary(f, columns, "part_code", offered)
		mv.Vocab.Interchange = h.lib.guessVocabulary(f, columns, "interchange", offered)
	}
	// A kept choice of a vocabulary no longer loaded is no choice.
	for _, c := range []*string{&mv.Vocab.PartCode, &mv.Vocab.Interchange} {
		if !slices.ContainsFunc(offered, func(p fieldVocabulary) bool { return p.Name == *c }) {
			*c = ""
		}
	}
	if sent != nil {
		columns, mv.Vocab.PartCode, mv.Vocab.Interchange, mv.Unpriced, mv.Problem = sent.columns(), sent.Vocab.PartCode, sent.Vocab.Interchange, sent.Unpriced, sent.Problem
		mv.Saved = time.Time{}
		for i := range how {
			how[i] = ""
		}
	}
	for i, hdr := range f.Header {
		mv.Columns = append(mv.Columns, mapColumn{Index: i, Header: hdr, Values: f.values(i, previewValues), Field: columns[i], How: how[i], FieldsOffered: inventoryFields})
	}
	for _, fl := range inventoryFields {
		if !slices.Contains(columns, fl.Field) {
			mv.Unfilled = append(mv.Unfilled, fl.Label)
		}
	}
	rows, read := f.rows(columns)
	v := &inventoryView{Title: name, What: fmt.Sprintf("%s, %s, kept in this browser.", name, sizeText(rec.Size)), Read: &read, Map: mv, File: name}
	vw := view{title: v.Title, template: "inventory", data: v, vocabDialog: true}
	if sent != nil {
		vw.status = http.StatusUnprocessableEntity
		return vw, nil
	}
	req := contract.AcceptanceRequest{Rows: rows, Vocabularies: mv.Vocab.vocabularies(), Unpriced: mv.Unpriced, Limit: contract.Value(int32(0))}
	if err := h.score(r, v, req); err != nil {
		return view{}, err
	}
	return vw, nil
}

// columns are the fields of the map's columns, in order.
func (m *mapView) columns() []string {
	out := make([]string, len(m.Columns))
	for i, c := range m.Columns {
		out[i] = c.Field
	}
	return out
}

// inventoryMap is POST /ui/inventory/map: a visitor's column map for a
// file, kept for its header, then the file scored with it. A map that
// names a field twice, or an unknown one, is the column map again with
// the problem said, and nothing kept.
func (h *Handler) inventoryMap(r *http.Request) (view, error) {
	if h.lib == nil {
		return view{}, &pageError{Status: http.StatusNotFound, Message: needsBrowser}
	}
	if err := r.ParseForm(); err != nil {
		return view{}, &pageError{Status: http.StatusBadRequest, Message: "The form could not be read: " + err.Error()}
	}
	name := r.PostForm.Get("file")
	f, rec, err := h.lib.inventory(name)
	if err != nil {
		return view{}, err
	}
	cols := r.PostForm["column"]
	if len(cols) != len(f.Header) {
		return view{}, &pageError{Status: http.StatusBadRequest, Message: fmt.Sprintf("The form names %d columns; %s has %d. Reload its page and map it again.", len(cols), name, len(f.Header))}
	}
	cat, err := h.catalog()
	if err != nil {
		return view{}, err
	}
	sent := &mapView{Vocab: vocabChoice{PartCode: r.PostForm.Get("part_code"), Interchange: r.PostForm.Get("interchange")}, Unpriced: r.PostForm.Get("unpriced") == "true"}
	var problems []string
	seen := map[string]string{}
	for i, field := range cols {
		sent.Columns = append(sent.Columns, mapColumn{Field: field})
		switch {
		case field == "":
		case !slices.Contains(vocab.RowFields, field):
			problems = append(problems, fmt.Sprintf("%s is mapped to %q, which is no row field.", f.Header[i], field))
		case seen[field] != "":
			problems = append(problems, fmt.Sprintf("%s is chosen for two columns, %s and %s: choose it for one.", fieldLabel(field), seen[field], f.Header[i]))
		default:
			seen[field] = f.Header[i]
		}
	}
	offered := fieldVocabularies(cat)
	for _, c := range []string{sent.Vocab.PartCode, sent.Vocab.Interchange} {
		if c != "" && !slices.ContainsFunc(offered, func(p fieldVocabulary) bool { return p.Name == c }) {
			problems = append(problems, fmt.Sprintf("No part vocabulary of one field named %q is loaded.", c))
		}
	}
	if len(problems) > 0 {
		sent.Problem = strings.Join(problems, " ")
		return h.inventoryFile(r, name, cat, sent)
	}
	m := columnMap{Columns: cols, Vocabularies: sent.Vocab.vocabularies(), Unpriced: sent.Unpriced, Saved: h.lib.now().UTC().Truncate(time.Second)}
	if err := h.lib.putColumnMap(rec.Key, m); err != nil {
		return view{}, err
	}
	return view{location: inventoryFileHref(name), status: http.StatusSeeOther}, nil
}

// inventoryFileHref is a visitor's file's page.
func inventoryFileHref(name string) string {
	return inventoryPath + "?" + url.Values{"file": {name}}.Encode()
}

// inventoryRemove is POST /ui/inventory/remove: the visitor's file the
// form names, and its column map with it unless another file kept has
// its header, dropped from the browser. The panel, for htmx; else the page.
func (h *Handler) inventoryRemove(r *http.Request) (view, error) {
	if h.lib == nil {
		return view{}, &pageError{Status: http.StatusNotFound, Message: needsBrowser}
	}
	if err := r.ParseForm(); err != nil {
		return view{}, &pageError{Status: http.StatusBadRequest, Message: "The form could not be read: " + err.Error()}
	}
	if err := h.lib.RemoveInventory(r.PostForm.Get("file")); err != nil {
		return view{}, err
	}
	if !fragment(r) {
		return view{location: homePath, status: http.StatusSeeOther}, nil
	}
	return h.files(r)
}
