//go:build !(js && wasm)

package ui

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// The decoder (#527, ADR 0034): GET / is a box for a VIN, and GET
// /?vin=… the server's answer for it. Its reader has a VIN and needs
// the vehicle in another system's terms, and the page answers that
// reader's five questions and nothing else:
//
//  1. What is this? The box, and the vehicle the VIN names.
//  2. Is it right? The decode as vPIC reports it, and the data month.
//  3. What does translation mean? The same vehicle in each vehicle
//     vocabulary loaded, each saying where its words come from.
//  4. Can I use it myself? The request behind the page.
//  5. What about parts, or a whole inventory? One link to the landing.
//
// The decode is the Backend's, as GET /v1/decode/{vin}, and the table is
// one translation, as GET /v1/translate with a to for each vocabulary. A
// VIN that is mistyped or partial decodes, with error codes, and is no
// refusal: the page says each code in words. The page is one GET form
// and needs no script; the browser's module has no decoder and leaves
// `/` to the server (decoder_wasm.go, worker.js).

// decoderExamples are the empty page's example VINs, two of the Demo
// Yard's (demo/seed/demo-yard.csv), which decode on any data: one a
// vocabulary of the seed lists by engine and another spells its own way,
// and one two of them lack.
var decoderExamples = []string{"1FTEW1EG5FF100212", "5YJ3E1EA3JF100747"}

// The vPIC elements the decoder reads besides page.go's.
const (
	elementCylinders    = 9
	elementDisplacement = 13
	elementFuel         = 24
	elementEngineConfig = 64
	elementErrorText    = 191
)

// maxDecoderEntries is how many of a vocabulary's entries a row shows;
// the rest are counted.
const maxDecoderEntries = 3

// decoderView is the decoder page.
type decoderView struct {
	footView
	APIDocs string
	// VIN is the box's value, as typed.
	VIN string
	// Refusal is why the VIN was not decoded, "" when it was or none was
	// given.
	Refusal string
	// D is the decode, nil with no VIN or a refusal.
	D *decoderDecode
	// Rows are the vehicle in each vocabulary, vPIC's row first; none
	// with no decode.
	Rows []decoderRow
	// Examples are the empty page's.
	Examples []decoderExample
	// Month is the data month in words, MonthCode as the data names it.
	Month, MonthCode string
	// Curl is the request behind the page, as a command; Example says
	// it is the first example's.
	Curl    string
	Example bool
	// Landing is the landing's address.
	Landing string
}

type decoderExample struct {
	VIN, Name, Href string
}

// decoderDecode is a VIN's decode as the page says it.
type decoderDecode struct {
	// VIN is the VIN as decoded.
	VIN string
	// Name is the vehicle in words: year, make, model.
	Name string
	// Engine is vPIC's, "" when the decode gives none.
	Engine string
	// Facts are the decode, a row a fact.
	Facts []decoderFact
	// Status is what kind of VIN it was, in a sentence; Notes its error
	// codes in words, none for a clean decode.
	Status string
	Notes  []decoderNote
	// Suggested is the VIN vPIC suggests instead, with its link.
	Suggested, SuggestedHref string
}

type decoderFact struct {
	Label, Value string
}

type decoderNote struct {
	Words string
	Code  int
}

// decoderRow is the vehicle in one vocabulary.
type decoderRow struct {
	Name string
	// Source is where the vocabulary's words come from.
	Source  string
	Entries []decoderEntry
	// More counts the entries past the ones shown.
	More int
	// None is why there is no entry, Unsure what the decode could not
	// check of the ones there are.
	None, Unsure string
}

type decoderEntry struct {
	Fields []decoderFact
}

// decoder is GET / and GET /?vin=…: the empty box, or the decode of the
// VIN and its translation to every vehicle vocabulary loaded.
func (h *Handler) decoder(r *http.Request, q url.Values) (view, error) {
	if h.b == nil {
		// The browser's pages, which hold no decoder (decoder_wasm.go).
		return view{}, errNoDecoder
	}
	info := h.info()
	vocabs, err := h.decoderVocabularies(info)
	if err != nil {
		return view{}, err
	}
	paths := map[string]string{}
	for _, f := range info.Vocabularies {
		paths[f.Name] = f.Path
	}
	origin := requestOrigin(r)
	href := func(vin string) string { return homePath + "?" + url.Values{vinParam: {vin}}.Encode() }
	vin := strings.TrimSpace(q.Get(vinParam))
	v := &decoderView{footView: footOf(&info).on(homePath), APIDocs: apiDocs(&info), VIN: vin, Landing: landingPath, Month: monthWords(info.DataMonth), MonthCode: info.DataMonth}
	translation := func(vin string) url.Values {
		tq := url.Values{"from.vin": {vin}}
		for _, voc := range vocabs {
			tq.Add("to", voc.Name)
		}
		return tq
	}
	// The one request that answers the vehicle and every vocabulary's
	// entry; the engine and the error codes are /v1/decode's.
	curl := func(vin string) string {
		return "curl -s " + shellQuote(origin+"/v1/translate?"+translation(vin).Encode())
	}
	out := view{title: "VIN decoder", template: "decoder", data: v, plain: true}

	var tr contract.Translation
	if vin != "" {
		dec, words, status, err := h.decodeFor(vin)
		if err != nil {
			return view{}, err
		}
		if words == "" {
			var said string
			if tr, said = h.laneTranslate(translation(vin)); said != "" {
				words, status = said, http.StatusBadRequest
			}
		}
		if words != "" {
			v.Refusal, out.status = words, status
		} else {
			v.D = decoderDecodeOf(dec, tr, info.Elements, href)
			v.Curl = curl(vin)
		}
	}
	if v.D == nil {
		for _, ex := range decoderExamples {
			if etr, said := h.laneTranslate(url.Values{"from.vin": {ex}}); said == "" && etr.Vehicle != nil && vinName(etr) != "" {
				v.Examples = append(v.Examples, decoderExample{VIN: ex, Name: vinName(etr), Href: href(ex)})
			}
		}
		v.Curl, v.Example = curl(decoderExamples[0]), true
		return out, nil
	}

	// vPIC's own makes and models are the one vocabulary nitrovin
	// carries: its row is the decode's make and model.
	vpic := decoderRow{Name: vocab.Reserved, Source: wordsFrom(vocab.Reserved, "")}
	var e decoderEntry
	for _, s := range tr.Spine {
		switch {
		case s.Make != 0:
			e.Fields = slices.Insert(e.Fields, 0, decoderFact{"make", s.Name})
		case s.Model != 0:
			e.Fields = append(e.Fields, decoderFact{"model", s.Name})
		}
	}
	if len(e.Fields) > 0 {
		vpic.Entries = []decoderEntry{e}
	} else {
		vpic.None = "vPIC names no make or model for this VIN"
	}
	v.Rows = append(v.Rows, vpic)
	for i, voc := range vocabs {
		row := decoderRow{Name: voc.Name, Source: wordsFrom(voc.Name, paths[voc.Name])}
		if i < len(tr.To) {
			unsure := false
			for j, te := range tr.To[i].Entries {
				unsure = unsure || !te.Unconfirmed.IsZero()
				if j >= maxDecoderEntries {
					row.More++
					continue
				}
				var e decoderEntry
				for _, f := range voc.Fields {
					e.Fields = append(e.Fields, decoderFact{f, te.Entry[f]})
				}
				row.Entries = append(row.Entries, e)
			}
			switch {
			case len(row.Entries) == 0 && len(vpic.Entries) == 0:
				row.None = "No vehicle to look up"
			case len(row.Entries) == 0:
				row.None = "Not in this vocabulary"
			case unsure:
				row.Unsure = "The decode could not check which of these it is"
			}
		}
		v.Rows = append(v.Rows, row)
	}
	return out, nil
}

// decoderVocabularies are the vehicle vocabularies the decoder answers
// in, by name: every one loaded but those the server keeps to itself
// (server-only, #440, ADR 0032), which a public page neither names nor
// puts in the request it shows.
func (h *Handler) decoderVocabularies(info contract.Info) ([]vehicleVocabulary, error) {
	cat, err := h.catalog()
	if err != nil {
		return nil, err
	}
	kept := map[string]bool{}
	for _, f := range info.Vocabularies {
		if f.ServerOnly {
			kept[f.Name] = true
		}
	}
	return slices.DeleteFunc(vehicleChoices(cat), func(v vehicleVocabulary) bool { return kept[v.Name] }), nil
}

// epaSeedPath is the Path of EPA's vocabulary when the seed loads it
// from the binary: "embedded:" and the file's path in the repository.
const epaSeedPath = "embedded:cmd/nitrovin/sw/" + epaFileName

// wordsFrom is where the words of the vocabulary name, loaded from path,
// come from, as the decoder's table says it. In this order: vPIC is
// NHTSA's public data; EPA's vocabulary as the binary carries it is built
// from EPA's public file (cmd/nitrovin-epa); a file of the seed built in
// is invented (docs/vocabularies.md, "The seed"); any other file is the
// server's, and its header says nothing of where its words came from.
func wordsFrom(name, path string) string {
	switch {
	case name == vocab.Reserved:
		return "Public data, NHTSA’s vPIC"
	case path == epaSeedPath:
		return "Public data, EPA’s fuel economy data"
	case strings.HasPrefix(path, seedPrefix):
		return "Invented for the demo"
	}
	return "This server’s own file"
}

// decodeFor decodes vin as GET /v1/decode/{vin} does; words and status
// are a refusal the page says (a VIN too long), err a fault.
func (h *Handler) decodeFor(vin string) (dec contract.Decode, words string, status int, err error) {
	req, err := contract.ParseQuery(vin, nil)
	if err == nil {
		dec, err = h.b.Decode(req)
	}
	if err != nil {
		status, words, err = refusal(err)
		return contract.Decode{}, words, status, err
	}
	return dec, "", 0, nil
}

// monthWords is a data month (2026_11) in words (November 2026), itself
// when it is no month.
func monthWords(month string) string {
	t, err := time.Parse("2006_01", month)
	if err != nil {
		return month
	}
	return t.Format("January 2006")
}

// decoderDecodeOf is dec, and tr's names for its vehicle, as the page
// says them; href is the page on another VIN.
func decoderDecodeOf(dec contract.Decode, tr contract.Translation, elements contract.Elements, href func(string) string) *decoderDecode {
	get := func(id int32) string { return strings.TrimSpace(attribute(dec, elements, id)) }
	d := &decoderDecode{VIN: dec.VIN}
	var mk, md string
	for _, s := range tr.Spine {
		switch {
		case s.Model != 0 && md == "":
			md = s.Name
		case s.Make != 0 && mk == "":
			mk = s.Name
		}
	}
	year := ""
	if dec.ModelYear.Valid {
		year = strconv.Itoa(int(dec.ModelYear.V))
	}
	d.Name = strings.Join(slices.DeleteFunc([]string{year, mk, md}, func(s string) bool { return s == "" }), " ")
	if mk == "" && md == "" {
		d.Name = "No vehicle named"
	}

	var engine []string
	if l, err := strconv.ParseFloat(get(elementDisplacement), 64); err == nil && l > 0 {
		engine = append(engine, strconv.FormatFloat(l, 'f', 1, 64)+" L")
	}
	if c := get(elementCylinders); c != "" {
		engine = append(engine, c+" cylinders")
	}
	for _, id := range []int32{elementEngineConfig, elementFuel} {
		if s := get(id); s != "" {
			engine = append(engine, s)
		}
	}
	d.Engine = strings.Join(engine, ", ")
	for _, f := range []decoderFact{{"Year", year}, {"Make", mk}, {"Model", md}, {"Engine", d.Engine}} {
		if f.Value == "" {
			f.Value = "Not in the decode"
		}
		d.Facts = append(d.Facts, f)
	}

	// The characters vPIC's corrected VIN marks with "!" are the ones
	// that cannot be where they are.
	var invalid []int
	if dec.CorrectedVIN.Valid {
		for i, c := range dec.CorrectedVIN.V {
			if c == '!' {
				invalid = append(invalid, i+1)
			}
		}
		if s := dec.CorrectedVIN.V; !strings.Contains(s, "!") && s != dec.VIN {
			d.Suggested, d.SuggestedHref = s, href(s)
		}
	}
	given := 0
	for _, c := range dec.VIN {
		if c != '*' {
			given++
		}
	}
	partial := len(dec.VIN) < contract.MaxVINChars || given < len(dec.VIN)
	texts := vpicErrorTexts(get(elementErrorText))
	for _, code := range dec.ErrorCodes {
		var words string
		switch code {
		case 0:
			continue
		case 1:
			words = "Its check digit, position 9, does not match the other characters: one of them is probably mistyped."
			if want, ok := checkDigit(dec.VIN); ok {
				words = fmt.Sprintf("Its check digit, position 9, is %c where the other sixteen characters call for %c: one of them is probably mistyped.", dec.VIN[8], want)
			}
		case 6:
			words = "The decode reads only the characters given, and a * stands for any character."
		case 7:
			words = "vPIC lists no manufacturer for its first three characters, " + dec.WMI + "."
		case 11:
			words = "Position 10 is no model year code, so the year is not known."
			if len(dec.VIN) < 10 {
				words = "It stops before position 10, which carries the model year, so the year is not known."
			}
		case 400:
			var at []string
			never := false
			for _, p := range invalid {
				if p <= len(dec.VIN) {
					at = append(at, fmt.Sprintf("position %d is %c", p, dec.VIN[p-1]))
					never = never || strings.IndexByte("IOQ", dec.VIN[p-1]) >= 0
				}
			}
			words = "It holds a character that cannot be where it is"
			if len(at) > 0 {
				words += ": " + strings.Join(at, ", ")
			}
			words += "."
			if never {
				words += " The letters I, O and Q never appear in a VIN."
			}
		default:
			// A code the page has no words for: vPIC's own.
			words = texts[code]
		}
		if words != "" {
			d.Notes = append(d.Notes, decoderNote{Words: words, Code: code})
		}
	}
	switch {
	case partial:
		d.Status = fmt.Sprintf("A partial VIN, %d of %d characters: this is what they decode to.", given, contract.MaxVINChars)
	case mk == "" && md == "":
		d.Status = "vPIC names no vehicle for it, and says this of it:"
	case len(d.Notes) > 0:
		d.Status = "It decodes, and vPIC says this of it:"
	default:
		d.Status = "A whole VIN, and its check digit holds."
	}

	return d
}

// vpicErrorText matches each code of vPIC's error text, which lists them
// as "1 - …; 400 - …".
var vpicErrorText = regexp.MustCompile(`(?:^|; )(\d+) - `)

// vpicErrorTexts are vPIC's words for each error code of text, by code.
func vpicErrorTexts(text string) map[int]string {
	out := map[int]string{}
	at := vpicErrorText.FindAllStringSubmatchIndex(text, -1)
	for i, m := range at {
		end := len(text)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		if code, err := strconv.Atoi(text[m[2]:m[3]]); err == nil {
			out[code] = strings.TrimSpace(text[m[1]:end])
		}
	}
	return out
}

// checkDigit is the check digit the other sixteen characters of a whole
// VIN call for (49 CFR 565); false when vin is not seventeen characters
// a VIN uses.
func checkDigit(vin string) (byte, bool) {
	const values = "0123456789.ABCDEFGH..JKLMN.P.R..STUVWXYZ"
	weights := [17]int{8, 7, 6, 5, 4, 3, 2, 10, 0, 9, 8, 7, 6, 5, 4, 3, 2}
	if len(vin) != len(weights) {
		return 0, false
	}
	sum := 0
	for i := range len(vin) {
		if i == 8 {
			continue
		}
		at := strings.IndexByte(values, vin[i])
		if at < 0 || vin[i] == '.' {
			return 0, false
		}
		sum += at % 10 * weights[i]
	}
	if sum%11 == 10 {
		return 'X', true
	}
	return byte('0' + sum%11), true
}
