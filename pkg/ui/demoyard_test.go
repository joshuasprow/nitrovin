package ui

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// The Demo Yard and the seed vocabularies (#431): the inventory the
// showcase scores against its three seed profiles, and the partners'
// vocabularies those profiles speak. demoYardGen writes them all from the
// tables below with a fixed seed, so regenerating gives the same bytes;
// TestDemoYard holds the committed files to it:
//
//	go test ./pkg/ui -run 'TestDemoYard$' -update-demo-yard
//
// They live in demo/seed (seedDir), apart from the demo set; seed.go
// embeds them in the server's build alone.
//
// Every id in them is invented and starts DEMO- (TestDemoSynthetic). The
// vehicles are vPIC's own, which is public: each VIN is a stem of a vPIC
// pattern that decodes on the pinned data month, with an invented serial
// and its check digit (cmd/nitrovin's TestDemoYardVINs holds them).

// seedDir holds the seed: the Demo Yard and the partners' vocabularies,
// beside the demo set rather than in it, so that the demo's pages stay
// as they are; they load with it (`--vocab pkg/ui/demo --vocab
// pkg/ui/demo/seed`), on its spine.
var seedDir = filepath.Join(demoDir, "seed")

var updateDemoYard = flag.Bool("update-demo-yard", false, "regenerate the Demo Yard and the seed vocabularies in demo/ (#431)")

// demoYardRows is the Demo Yard's size.
const demoYardRows = 2000

// seedModel is one vehicle of the Demo Yard: its make as the yard writes
// it, vPIC's model name and id, how often the yard holds one, its body
// (t truck, s SUV or van, c car, e electric car), the platform its
// interchange numbers are shared across, and for each model year the VIN
// stem that decodes to it: positions 1–8, then 11.
type seedModel struct {
	make, model string
	vpic        int
	weight      int
	body        byte
	platform    string
	stems       map[int]string
}

// years are the model's years, in order.
func (m seedModel) years() []int {
	var ys []int
	for y := range m.stems {
		ys = append(ys, y)
	}
	slices.Sort(ys)
	return ys
}

// stemRange is one stem for every year from first to last.
func stemRange(stem string, first, last int, skip ...int) map[int]string {
	m := map[int]string{}
	for y := first; y <= last; y++ {
		if !slices.Contains(skip, y) {
			m[y] = stem
		}
	}
	return m
}

// joinStems merges stem maps.
func joinStems(ms ...map[int]string) map[int]string {
	out := map[int]string{}
	for _, m := range ms {
		for y, s := range m {
			out[y] = s
		}
	}
	return out
}

var seedModels = []seedModel{
	{"Ford", "F-150", 1801, 10, 't', "ford-f", joinStems(stemRange("1FTFW1ETF", 2011, 2014), stemRange("1FTEW1EGF", 2015, 2023), stemRange("1FTFW1ETF", 2024, 2024))},
	{"Chevrolet", "Silverado", 1850, 8, 't', "gm-truck", stemRange("1GCVKRECZ", 2010, 2018, 2012, 2013)},
	{"Ram", "1500", 13620, 7, 't', "ram", stemRange("1C6RR7LTS", 2013, 2024)},
	{"Toyota", "Camry", 2469, 8, 'c', "toyota-k", joinStems(stemRange("4T1BF1FKU", 2012, 2017), stemRange("4T1B11HKU", 2018, 2019))},
	{"Toyota", "Corolla", 2208, 6, 'c', "toyota-e", stemRange("2T1BURHEC", 2014, 2019)},
	{"Toyota", "RAV4", 2217, 6, 's', "toyota-k", joinStems(stemRange("2T3BFREVW", 2013, 2018), stemRange("2T3W1RFVW", 2019, 2024))},
	{"Honda", "Accord", 1861, 7, 'c', "honda-a", joinStems(stemRange("1HGCM826A", 2004, 2007), stemRange("2HGCP2E3A", 2010, 2012))},
	{"Honda", "Civic", 1863, 7, 'c', "honda-c", joinStems(stemRange("JHMEM215A", 2004, 2005), stemRange("1HGFA155A", 2006, 2009), stemRange("2HGFC2F5H", 2016, 2021))},
	{"Honda", "CR-V", 1865, 5, 's', "honda-c", stemRange("2HKRW2H5H", 2017, 2022)},
	{"Honda", "Odyssey", 1869, 4, 's', "honda-a", joinStems(stemRange("JHLRL382A", 2005, 2009), stemRange("JHLRL5H2A", 2011, 2020))},
	{"Honda", "Pilot", 1864, 3, 's', "honda-a", stemRange("SHSYF3H2A", 2010, 2015)},
	{"Nissan", "Altima", 1904, 6, 'c', "nissan-l", stemRange("1N4AL3APC", 2013, 2018)},
	{"Chevrolet", "Malibu", 1834, 5, 'c', "gm-car", stemRange("1G1ZD5STF", 2011, 2024, 2013, 2014, 2015)},
	{"Chevrolet", "Equinox", 1847, 5, 's', "gm-car", stemRange("1GNAL9AAZ", 2012, 2016)},
	{"Chevrolet", "Tahoe", 1852, 3, 't', "gm-truck", stemRange("1GNAC2AAR", 2011, 2015)},
	{"Jeep", "Grand Cherokee", 1949, 5, 's', "jeep-wk", stemRange("1C4RJFAGC", 2012, 2022)},
	{"Hyundai", "Sonata", 2459, 4, 'c', "hyundai-y", stemRange("5NPE24AFH", 2015, 2019)},
	{"Kia", "Soul", 2460, 3, 'c', "kia-ps", stemRange("KNDJP3A57", 2014, 2019)},
	{"Volkswagen", "Jetta", 3137, 3, 'c', "vw-a", stemRange("3VWDX7AJM", 2011, 2016, 2015)},
	{"Mazda", "Mazda3", 2074, 3, 'c', "mazda-bl", stemRange("JM1BL1SF1", 2010, 2013)},
	{"Toyota", "C-HR", 17213, 2, 's', "toyota-c", stemRange("NMTKHMBXR", 2018, 2022)},
	{"Tesla", "Model 3", 17834, 1, 'e', "tesla-3", stemRange("5YJ3E1EAF", 2017, 2024)},
	{"BMW", "328i", 1709, 2, 'c', "bmw-f3", stemRange("WBA3A5C5F", 2012, 2015)},
	{"BMW", "X3", 1719, 2, 's', "bmw-f25", stemRange("5UXWX7C5A", 2011, 2017)},
	{"Mercedes-Benz", "C-Class", 2085, 2, 'c', "mb-w205", stemRange("WDDWF8GAA", 2015, 2020)},
	{"Mercedes-Benz", "GLE-Class", 5886, 1, 's', "mb-v167", stemRange("4JGFB8KAA", 2021, 2024)},
	{"Audi", "Q7", 3679, 1, 's', "audi-4m", stemRange("WA1AXAF7A", 2020, 2024)},
	{"Acura", "TLX", 5354, 2, 'c', "acura-ub", joinStems(stemRange("JH4UB2F7A", 2015, 2018), stemRange("JH4UB1F5A", 2019, 2020))},
	{"Acura", "ILX", 2150, 1, 'c', "acura-de", stemRange("JH4DE1F3A", 2013, 2015)},
	{"Honda", "CR-Z", 2128, 1, 'c', "honda-z", stemRange("SHHZF1C4A", 2011, 2016)},
}

// seedPart is one part type the Demo Yard pulls: its id on
// demo-part-types (empty for a code the spine does not place), the
// yard's code for it in demo-yard-codes, the yard's description, its
// price range in dollars, whether it is sold by side, how often it is
// pulled, and the bodies it comes off.
type seedPart struct {
	id, code, desc string
	lo, hi         int
	sided          bool
	weight         int
	bodies         string
}

const (
	allBodies = "tsce"
	fuelled   = "tsc"
)

var seedParts = []seedPart{
	{"engine", "DEMO-ENG", "Engine Assembly", 450, 1500, false, 10, fuelled},
	{"transmission", "DEMO-TRN", "Transmission", 250, 900, false, 8, fuelled},
	{"alternator", "DEMO-ALT", "Alternator", 40, 110, false, 6, fuelled},
	{"starter", "DEMO-STR", "Starter Motor", 35, 90, false, 4, fuelled},
	{"radiator", "DEMO-RAD", "Radiator", 45, 120, false, 3, allBodies},
	{"ac-compressor", "DEMO-ACC", "A/C Compressor", 60, 180, false, 4, allBodies},
	{"power-steering-pump", "DEMO-PSP", "Power Steering Pump", 30, 80, false, 2, fuelled},
	{"ecm", "DEMO-ECM", "Engine Control Module", 50, 200, false, 3, fuelled},
	{"abs-module", "DEMO-ABS", "ABS Module", 60, 220, false, 2, allBodies},
	{"instrument-cluster", "DEMO-CLU", "Instrument Cluster", 40, 150, false, 2, allBodies},
	{"radio", "DEMO-AUD", "Radio", 25, 180, false, 3, allBodies},
	{"transfer-case", "DEMO-4X4", "Transfer Case", 200, 600, false, 2, "t"},
	{"rear-axle", "DEMO-AXL", "Rear Axle Assembly", 200, 600, false, 1, "t"},
	{"cv-axle", "DEMO-CVA", "CV Axle", 30, 80, true, 3, allBodies},
	{"strut-front", "DEMO-STF", "Strut, Front", 40, 120, true, 2, allBodies},
	{"brake-rotor-front", "DEMO-ROF", "Brake Rotor, Front", 20, 50, false, 2, allBodies},
	{"brake-rotor-rear", "DEMO-ROR", "Brake Rotor, Rear", 20, 45, false, 1, allBodies},
	{"headlamp", "DEMO-HLP", "Headlamp Assembly", 60, 250, true, 5, allBodies},
	{"fog-lamp", "DEMO-FOG", "Fog Lamp", 20, 60, true, 1, allBodies},
	{"tail-lamp", "DEMO-TLP", "Tail Lamp", 30, 120, true, 4, allBodies},
	{"mirror", "DEMO-MIR", "Door Mirror", 30, 140, true, 4, allBodies},
	{"window-regulator", "DEMO-WRG", "Window Regulator", 25, 70, true, 2, allBodies},
	{"door-front", "DEMO-DRF", "Door, Front", 120, 350, true, 4, allBodies},
	{"door-rear", "DEMO-DRR", "Door, Rear", 100, 300, true, 2, "sce"},
	{"fender", "DEMO-FND", "Fender", 60, 180, true, 3, allBodies},
	{"hood", "DEMO-HOD", "Hood", 80, 250, false, 3, allBodies},
	{"trunk-lid", "DEMO-TRK", "Trunk Lid", 70, 200, false, 1, "ce"},
	{"bumper-front", "DEMO-BPF", "Bumper, Front", 80, 250, false, 3, allBodies},
	{"bumper-rear", "DEMO-BPR", "Bumper, Rear", 70, 220, false, 2, allBodies},
	{"grille", "DEMO-GRL", "Grille", 30, 150, false, 2, allBodies},
	{"wheel", "DEMO-WHL", "Wheel", 40, 180, false, 4, allBodies},
	{"", "DEMO-SEAT", "Seat, Front", 50, 200, false, 2, allBodies},
}

// seedLocations are the Demo Yard's locations, each with its weight.
var seedLocations = []struct {
	id     string
	weight int
}{{"demo-north", 4}, {"demo-south", 3}, {"demo-east", 2}, {"demo-west", 1}}

// The built-in drops, in rows per thousand: what a yard system's export
// really lacks. A vehicle's VIN is missing, partial (its last eight
// characters, as a yard tags a car) or mistyped for every part of it.
const (
	permilleNoVIN          = 35
	permillePartialVIN     = 20
	permilleMistypedVIN    = 20
	permilleNoStockNumber  = 15
	permilleNoInterchange  = 110
	permilleNoVINNoIx      = 300 // of the rows whose vehicle has no VIN
	permilleNoPartCode     = 30
	permilleNoGrade        = 50
	permilleNoPrice        = 60
	permillePlaceholder    = 15  // a price of 99999, a yard system's stand-in for none
	permilleNoSide         = 150 // of the sided rows
	permilleNoOENumber     = 350
	permilleNoLocation     = 10
	permilleBothSides      = 400 // a sided part pulled from both sides
	newestInterchangeFirst = 2021
)

// Gaps in the partners' vocabularies, so that "unmapped" is a reason.
var (
	// interchangeLacks are the models the interchange receiver's vehicle
	// vocabulary has no entry for; and numbers for model years from
	// newestInterchangeFirst on come from a newer interchange release
	// than the one its part vocabulary maps.
	interchangeLacks = []string{"Model 3", "C-HR", "GLE-Class"}
	// acesLacks are the models the ACES-shaped receiver lists no base
	// vehicle for; and it lists none from acesLastYear on.
	acesLacks    = []string{"Soul", "CR-Z"}
	acesLastYear = 2022
	// acesByEngine are the models the ACES-shaped receiver lists by
	// engine, a base vehicle a year and engine, each its displacement in
	// vPIC's terms (Displacement (L), element 13). Only a VIN's decode
	// says which engine a part came off, so a row naming one of these
	// models without a VIN is undecided for it (no-decode, #430).
	acesByEngine = map[string][]string{"F-150": {"3.5", "5.0"}}
	// acesPartLacks are the part types it has no part terminology for.
	acesPartLacks = []string{"radio", "instrument-cluster"}
	// ymmLacks are the models the marketplace does not list.
	ymmLacks = []string{"328i", "CR-Z", "ILX"}
)

// ymmCategories are the marketplace's categories, each with the part
// types it files there; transfer-case and rear-axle are in none.
var ymmCategories = []struct {
	name string
	ids  []string
}{
	{"Body Panels", []string{"bumper-front", "bumper-rear", "door-front", "door-rear", "fender", "grille", "hood", "trunk-lid"}},
	{"Brakes & ABS", []string{"abs-module", "brake-rotor-front", "brake-rotor-rear"}},
	{"Charging & Starting", []string{"alternator", "starter"}},
	{"Engine Electronics", []string{"ecm"}},
	{"Engines", []string{"engine"}},
	{"Heating & Cooling", []string{"ac-compressor", "radiator"}},
	{"Interior & Electronics", []string{"instrument-cluster", "radio", "window-regulator"}},
	{"Lighting", []string{"fog-lamp", "headlamp", "tail-lamp"}},
	{"Mirrors", []string{"mirror"}},
	{"Steering & Suspension", []string{"cv-axle", "power-steering-pump", "strut-front"}},
	{"Transmissions", []string{"transmission"}},
	{"Wheels", []string{"wheel"}},
}

// interchangeNames are the interchange receiver's own spellings of a
// model, where they differ from vPIC's.
var interchangeNames = map[string]string{"F-150": "F150 Pickup", "Silverado": "Silverado 1500", "1500": "1500 Pickup", "Grand Cherokee": "Grand Cherokee 4dr", "Mazda3": "3", "328i": "3 Series"}

// ymmNames are the marketplace's spellings, where they differ.
var ymmNames = map[string]string{"Silverado": "Silverado 1500", "Mazda3": "Mazda 3", "C-Class": "C Class", "GLE-Class": "GLE", "Grand Cherokee": "Grand Cherokee"}

// seedVersion is every seed file's version.
const seedVersion = "2026.12-demo"

// rng is splitmix64, written out so that the bytes never depend on a
// library's generator.
type rng uint64

func (r *rng) next() uint64 {
	*r += 0x9e3779b97f4a7c15
	z := uint64(*r)
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (r *rng) intn(n int) int { return int(r.next() % uint64(n)) }

// permille reports true p times in a thousand.
func (r *rng) permille(p int) bool { return r.intn(1000) < p }

// pick returns an index drawn by weight.
func (r *rng) pick(weights []int) int {
	total := 0
	for _, w := range weights {
		total += w
	}
	n := r.intn(total)
	for i, w := range weights {
		if n < w {
			return i
		}
		n -= w
	}
	panic("pick: unreachable")
}

// The check digit (49 CFR 565.15): each character's value, each
// position's weight.
const vinWeights = "8765432X098765432" // X is 10; position 9, the digit itself, weighs 0

func vinValue(c byte) (int, bool) {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0'), true
	case c >= 'A' && c <= 'H':
		return int(c-'A') + 1, true
	case c >= 'J' && c <= 'N':
		return int(c-'J') + 1, true
	case c == 'P':
		return 7, true
	case c == 'R':
		return 9, true
	case c >= 'S' && c <= 'Z':
		return int(c-'S') + 2, true
	}
	return 0, false
}

// vinCheck is a VIN's check digit, position 9 (49 CFR 565.15).
func vinCheck(vin string) byte {
	sum := 0
	for i := range 17 {
		v, ok := vinValue(vin[i])
		if !ok {
			panic(fmt.Sprintf("vinCheck(%q): not a VIN character at %d", vin, i+1))
		}
		w := int(vinWeights[i] - '0')
		if vinWeights[i] == 'X' {
			w = 10
		}
		sum += v * w
	}
	if sum%11 == 10 {
		return 'X'
	}
	return byte('0' + sum%11)
}

// vinYear is a model year's VIN character, position 10.
func vinYear(y int) byte { return "ABCDEFGHJKLMNPRSTVWXY123456789"[(y-1980)%30] }

// seedVIN is the VIN of a stem, year and serial, its check digit set.
func seedVIN(stem string, year, serial int) string {
	b := []byte(fmt.Sprintf("%s0%c%c%06d", stem[:8], vinYear(year), stem[8], serial))
	b[8] = vinCheck(string(b))
	return string(b)
}

// mistype changes one digit of a VIN's serial to another, so that its
// check digit no longer holds and nothing else is wrong with it.
func mistype(vin string, r *rng) string {
	const chars = "0123456789"
	for {
		b := []byte(vin)
		i := 11 + r.intn(6)
		b[i] = chars[r.intn(len(chars))]
		if s := string(b); s != vin && vinCheck(s) != s[8] {
			return s
		}
	}
}

// ixKey names one interchange number: a part type off a platform in a
// four-year band, by side.
type ixKey struct {
	id, platform string
	band         int
	side         string
}

// band is a model year's four-year band.
func band(y int) int { return (y - 2001) / 4 }

// catalogNumbers are demo-catalog's numbers for a vPIC model, part type
// and side, each with its years, read through demo-vehicles' mappings, so
// a Demo Yard row of a catalog vehicle carries a number the catalog
// lists.
type catalogNumber struct {
	first, last int
	number      string
}

func readCatalogNumbers(t testing.TB) map[string][]catalogNumber {
	t.Helper()
	read := func(name string) *vocab.File {
		b, err := os.ReadFile(filepath.Join(demoDir, name+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		f, err := vocab.Read(name+".jsonl", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	vehicles := read("demo-vehicles")
	type vm struct{ model, first, last int }
	models := map[string][]vm{}
	for _, e := range vehicles.Entries {
		for _, m := range e.Mappings {
			if m.Model == 0 {
				continue
			}
			first, last := 0, 9999
			if m.First != nil {
				first = *m.First
			}
			if m.Last != nil {
				last = *m.Last
			}
			k := strings.ToLower(strings.Join(e.Fields, "|"))
			models[k] = append(models[k], vm{int(m.Model), first, last})
		}
	}
	// The catalog's lines, read raw: only fitments with applications.
	b, err := os.ReadFile(filepath.Join(demoDir, "demo-catalog.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]catalogNumber{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		var line struct {
			Fitment *struct {
				Type, Number, Side string
			}
			Applications []struct {
				Vehicle     struct{ Make, Model string }
				First, Last int
			}
		}
		if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
			t.Fatal(err)
		}
		if line.Fitment == nil {
			continue
		}
		for _, a := range line.Applications {
			for _, m := range models[strings.ToLower(a.Vehicle.Make)+"|"+strings.ToLower(a.Vehicle.Model)] {
				first, last := max(a.First, m.first), min(a.Last, m.last)
				if first > last {
					continue
				}
				sides := []string{line.Fitment.Side}
				if line.Fitment.Side == "both" {
					sides = []string{"left", "right"}
				}
				for _, s := range sides {
					k := fmt.Sprintf("%d|%s|%s", m.model, line.Fitment.Type, s)
					out[k] = append(out[k], catalogNumber{first, last, line.Fitment.Number})
				}
			}
		}
	}
	return out
}

// yardRow is one Demo Yard row, in its columns' order.
var demoYardHeader = []string{"Stock #", "Year", "Make", "Model", "Part", "Part Code", "Interchange", "OE #", "Grade", "Price", "Location", "Side", "VIN", "Date In"}

// demoYardGen writes the Demo Yard and the seed vocabularies: file name
// to bytes.
func demoYardGen(t testing.TB) map[string][]byte {
	t.Helper()
	catalog := readCatalogNumbers(t)
	r := rng(431)

	// Every interchange number the yard can carry, numbered in key order.
	keySet := map[ixKey]bool{}
	for _, m := range seedModels {
		for _, y := range m.years() {
			for _, p := range seedParts {
				if p.id == "" || !strings.ContainsRune(p.bodies, rune(m.body)) {
					continue
				}
				for _, s := range sidesOf(p) {
					keySet[ixKey{p.id, m.platform, band(y), s}] = true
				}
			}
		}
	}
	keys := make([]ixKey, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b ixKey) int {
		return strings.Compare(fmt.Sprintf("%s|%s|%02d|%s", a.id, a.platform, a.band, a.side), fmt.Sprintf("%s|%s|%02d|%s", b.id, b.platform, b.band, b.side))
	})
	ixNumber := map[ixKey]string{}
	for i, k := range keys {
		ixNumber[k] = fmt.Sprintf("DEMO-%05d", 10001+i)
	}
	// ixType is every number's part type; ixNewest marks a number of the
	// newer release.
	ixType, ixNewest := map[string]string{}, map[string]bool{}

	modelWeights := make([]int, len(seedModels))
	for i, m := range seedModels {
		modelWeights[i] = m.weight
	}
	locWeights := make([]int, len(seedLocations))
	for i, l := range seedLocations {
		locWeights[i] = l.weight
	}

	var yard bytes.Buffer
	w := csv.NewWriter(&yard)
	if err := w.Write(demoYardHeader); err != nil {
		t.Fatal(err)
	}
	rows := 0
	for v := 0; rows < demoYardRows; v++ {
		m := seedModels[r.pick(modelWeights)]
		ys := m.years()
		year := ys[r.intn(len(ys))]
		vin := seedVIN(m.stems[year], year, 100000+v*7+r.intn(7))
		switch n := r.intn(1000); {
		case n < permilleNoVIN:
			vin = ""
		case n < permilleNoVIN+permillePartialVIN:
			vin = vin[9:]
		case n < permilleNoVIN+permillePartialVIN+permilleMistypedVIN:
			vin = mistype(vin, &r)
		}
		loc := seedLocations[r.pick(locWeights)].id
		dateIn := fmt.Sprintf("2026-%02d-%02d", 8+r.intn(4), 1+r.intn(28))
		stock := 24001 + v

		// The parts pulled off it: two to seven types, each once, a sided
		// one sometimes from both sides.
		var fits []seedPart
		var weights []int
		for _, p := range seedParts {
			if strings.ContainsRune(p.bodies, rune(m.body)) {
				fits = append(fits, p)
				weights = append(weights, p.weight)
			}
		}
		n := 2 + r.intn(6)
		var pulled []seedPart
		for len(pulled) < n {
			p := fits[r.pick(weights)]
			if !slices.ContainsFunc(pulled, func(q seedPart) bool { return q.code == p.code }) {
				pulled = append(pulled, p)
			}
		}
		var lines []struct {
			p    seedPart
			side string
		}
		for _, p := range pulled {
			if !p.sided {
				lines = append(lines, struct {
					p    seedPart
					side string
				}{p, ""})
				continue
			}
			first := []string{"left", "right"}[r.intn(2)]
			lines = append(lines, struct {
				p    seedPart
				side string
			}{p, first})
			if r.permille(permilleBothSides) {
				lines = append(lines, struct {
					p    seedPart
					side string
				}{p, map[string]string{"left": "right", "right": "left"}[first]})
			}
		}

		for i, l := range lines {
			if rows == demoYardRows {
				break
			}
			rows++
			p := l.p
			stockNumber := fmt.Sprintf("DEMO-%d-%02d", stock, i+1)
			if r.permille(permilleNoStockNumber) {
				stockNumber = ""
			}
			ix := ""
			if p.id != "" {
				if cs := catalog[fmt.Sprintf("%d|%s|%s", m.vpic, p.id, l.side)]; len(cs) > 0 {
					var in []string
					for _, c := range cs {
						if c.first <= year && year <= c.last {
							in = append(in, c.number)
						}
					}
					if len(in) > 0 {
						ix = in[r.intn(len(in))]
					}
				}
				if ix == "" {
					ix = ixNumber[ixKey{p.id, m.platform, band(year), l.side}]
					if year >= newestInterchangeFirst {
						ixNewest[ix] = true
					}
				}
				ixType[ix] = p.id
			}
			noIx := permilleNoInterchange
			if vin == "" {
				noIx = permilleNoVINNoIx
			}
			if ix != "" && r.permille(noIx) {
				ix = ""
			}
			code := p.code
			if ix != "" && r.permille(permilleNoPartCode) {
				code = ""
			}
			oe := ""
			if !r.permille(permilleNoOENumber) {
				oe = fmt.Sprintf("DEMO-OE-%06d", (stock*7919+i*104729)%1000000)
			}
			grade := []string{"A", "A", "A", "B", "B", "B", "C"}[r.intn(7)]
			factor := map[string]int{"A": 100, "B": 80, "C": 60}[grade]
			if r.permille(permilleNoGrade) {
				grade = ""
			}
			price := fmt.Sprintf("%d.00", ((p.lo+r.intn(p.hi-p.lo+1))*factor/100+4)/5*5)
			if r.permille(permilleNoPrice) {
				price = ""
			} else if r.permille(permillePlaceholder) {
				price = "99999"
			}
			location := loc
			if r.permille(permilleNoLocation) {
				location = ""
			}
			side := l.side
			if side != "" && r.permille(permilleNoSide) {
				side = ""
			}
			if err := w.Write([]string{stockNumber, fmt.Sprint(year), m.make, m.model, p.desc, code, ix, oe, grade, price, location, side, vin, dateIn}); err != nil {
				t.Fatal(err)
			}
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		t.Fatal(err)
	}

	out := map[string][]byte{"demo-yard.csv": yard.Bytes()}
	jsonl := func(name string, lines ...any) {
		var b bytes.Buffer
		for _, l := range lines {
			j, err := json.Marshal(l)
			if err != nil {
				t.Fatal(err)
			}
			b.Write(j)
			b.WriteByte('\n')
		}
		out[name+".jsonl"] = b.Bytes()
	}
	// A mapping's origin says how it was set, so the lanes' connections
	// show every staff review: the yard's own lists and the ACES-shaped
	// receiver's part ids set by a person (curated); the interchange
	// numbers imported (seed); a vehicle list's names matched by a rule
	// (derived), but a renamed model or one listed by engine, which a
	// person placed; and the marketplace's categories, which say nothing.
	type mapping struct {
		Model      int                 `json:"model,omitempty"`
		ID         string              `json:"id,omitempty"`
		First      int                 `json:"first,omitempty"`
		Last       int                 `json:"last,omitempty"`
		Qualifiers map[string][]string `json:"qualifiers,omitempty"`
		Origin     string              `json:"origin,omitempty"`
	}
	// byPerson is the origin of a vehicle mapping: a person's where one
	// placed it (a renamed model, an engine), else a rule's.
	byPerson := func(ok bool) string {
		if ok {
			return "curated"
		}
		return "derived"
	}
	type entry struct {
		Entry    map[string]string `json:"entry"`
		Mappings []mapping         `json:"mappings"`
		Note     string            `json:"note,omitempty"`
	}
	header := func(name, subject string, fields []string) map[string]any {
		h := map[string]any{"format": 1, "kind": "vocabulary", "name": name, "version": seedVersion, "subject": subject, "fields": fields}
		if subject == "part" {
			h["spine"] = "demo-part-types"
		}
		return h
	}
	byName := slices.Clone(seedModels)
	slices.SortFunc(byName, func(a, b seedModel) int {
		return strings.Compare(a.make+"|"+a.model, b.make+"|"+b.model)
	})

	// The yard's own part codes, one for each part type it pulls, on the
	// demo set's spine.
	lines := []any{header("demo-yard-codes", "part", []string{"code"})}
	for _, p := range seedParts {
		e := entry{Entry: map[string]string{"code": p.code}, Mappings: []mapping{}}
		if p.id != "" {
			e.Mappings = []mapping{{ID: p.id, Origin: "curated"}}
		} else {
			e.Note = "demo: listed, not yet placed on the spine"
		}
		lines = append(lines, e)
	}
	jsonl("demo-yard-codes", lines...)

	// The yard's own makes and models, as its Make and Model columns
	// write them, each on its vPIC model: what a row without a VIN names
	// its vehicle by (#452).
	lines = []any{header("demo-yard-vehicles", "vehicle", []string{"make", "model"})}
	for _, m := range byName {
		lines = append(lines, entry{Entry: map[string]string{"make": m.make, "model": m.model}, Mappings: []mapping{{Model: m.vpic, Origin: "curated"}}})
	}
	jsonl("demo-yard-vehicles", lines...)

	// The interchange receiver.
	lines = []any{header("demo-interchange-vehicles", "vehicle", []string{"make", "model"})}
	for _, m := range byName {
		if slices.Contains(interchangeLacks, m.model) {
			continue
		}
		name := m.model
		n, ok := interchangeNames[m.model]
		if ok {
			name = n
		}
		lines = append(lines, entry{Entry: map[string]string{"make": strings.ToUpper(m.make), "model": strings.ToUpper(name)}, Mappings: []mapping{{Model: m.vpic, Origin: byPerson(ok)}}})
	}
	jsonl("demo-interchange-vehicles", lines...)
	numbers := make([]string, 0, len(ixType))
	for n := range ixType {
		if !ixNewest[n] {
			numbers = append(numbers, n)
		}
	}
	slices.Sort(numbers)
	lines = []any{header("demo-interchange-parts", "part", []string{"interchange"})}
	for _, n := range numbers {
		lines = append(lines, entry{Entry: map[string]string{"interchange": n}, Mappings: []mapping{{ID: ixType[n], Origin: "seed"}}})
	}
	jsonl("demo-interchange-parts", lines...)

	// The ACES-shaped receiver: invented ids, one base vehicle per model
	// and year, and per engine for the models it lists by engine.
	lines = []any{header("demo-aces-vehicles", "vehicle", []string{"base_vehicle_id"})}
	bv := 1001
	for _, m := range byName {
		for _, y := range m.years() {
			if slices.Contains(acesLacks, m.model) || y > acesLastYear {
				continue
			}
			engines, byEngine := acesByEngine[m.model]
			if !byEngine {
				engines = []string{""}
			}
			for _, e := range engines {
				mp := mapping{Model: m.vpic, First: y, Last: y, Origin: byPerson(byEngine)}
				note := fmt.Sprintf("demo: invented id, %s %s %d", m.make, m.model, y)
				if byEngine {
					mp.Qualifiers = map[string][]string{"13": {e}}
					note += ", " + e + " L engine"
				}
				lines = append(lines, entry{Entry: map[string]string{"base_vehicle_id": fmt.Sprintf("DEMO-BV-%04d", bv)}, Mappings: []mapping{mp}, Note: note})
				bv++
			}
		}
	}
	jsonl("demo-aces-vehicles", lines...)
	lines = []any{header("demo-aces-parts", "part", []string{"part_terminology_id"})}
	spine := seedSpine()
	for i, id := range spine {
		if slices.Contains(acesPartLacks, id) {
			continue
		}
		lines = append(lines, entry{Entry: map[string]string{"part_terminology_id": fmt.Sprintf("DEMO-PT-%04d", 101+i)}, Mappings: []mapping{{ID: id, Origin: "curated"}}, Note: "demo: invented id"})
	}
	jsonl("demo-aces-parts", lines...)

	// The marketplace.
	lines = []any{header("demo-ymm-vehicles", "vehicle", []string{"make", "model"})}
	for _, m := range byName {
		if slices.Contains(ymmLacks, m.model) {
			continue
		}
		name := m.model
		n, ok := ymmNames[m.model]
		if ok {
			name = n
		}
		lines = append(lines, entry{Entry: map[string]string{"make": m.make, "model": name}, Mappings: []mapping{{Model: m.vpic, Origin: byPerson(ok)}}})
	}
	jsonl("demo-ymm-vehicles", lines...)
	lines = []any{header("demo-ymm-categories", "part", []string{"category"})}
	for _, c := range ymmCategories {
		e := entry{Entry: map[string]string{"category": c.name}}
		for _, id := range c.ids {
			e.Mappings = append(e.Mappings, mapping{ID: id})
		}
		lines = append(lines, e)
	}
	jsonl("demo-ymm-categories", lines...)
	return out
}

// sidesOf are a part's sides: left and right for a sided one, else none.
func sidesOf(p seedPart) []string {
	if p.sided {
		return []string{"left", "right"}
	}
	return []string{""}
}

// seedSpine is the ids of the seed parts on demo-part-types, sorted.
func seedSpine() []string {
	var ids []string
	for _, p := range seedParts {
		if p.id != "" {
			ids = append(ids, p.id)
		}
	}
	slices.Sort(ids)
	return ids
}

// TestDemoYard holds the Demo Yard and the seed vocabularies to their
// generator, byte for byte, so they are never edited by hand; and holds
// the Demo Yard's built-in drops to what the seed profiles need: every
// one present in rows enough to rank.
func TestDemoYard(t *testing.T) {
	files := demoYardGen(t)
	for name, want := range files {
		path := filepath.Join(seedDir, name)
		if *updateDemoYard {
			if err := os.WriteFile(path, want, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from its generator; run go test ./pkg/ui -run 'TestDemoYard$' -update-demo-yard", path)
		}
	}

	// seed/ holds what the generator writes and the profiles, nothing
	// else, so a file it no longer writes does not linger.
	des, err := os.ReadDir(seedDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, de := range des {
		if _, ok := files[de.Name()]; !ok && !slices.Contains(seedProfiles, de.Name()) {
			t.Errorf("%s: no generator writes it and it is no seed profile", filepath.Join(seedDir, de.Name()))
		}
	}

	// Every seed vocabulary reads, and every part type the yard pulls is
	// demo-part-types'.
	for name, b := range files {
		if strings.HasSuffix(name, ".jsonl") {
			if _, err := vocab.Read(name, bytes.NewReader(b)); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
	spine, err := os.ReadFile(filepath.Join(demoDir, "demo-part-types.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	spineFile, err := vocab.Read("demo-part-types.jsonl", bytes.NewReader(spine))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, e := range spineFile.SpineEntries {
		ids = append(ids, e.ID)
	}
	slices.Sort(ids)
	if want := seedSpine(); !slices.Equal(ids, want) {
		t.Errorf("demo-part-types holds %q; the Demo Yard pulls %q", ids, want)
	}

	// demo-aces-shaped asks a side of exactly the parts the yard sells by
	// side.
	var sidedIDs []string
	for _, p := range seedParts {
		if p.sided {
			sidedIDs = append(sidedIDs, p.id)
		}
	}
	slices.Sort(sidedIDs)
	profile, err := os.ReadFile(filepath.Join(seedDir, "demo-aces-shaped.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var noSide []string
	found := false
	for _, line := range bytes.Split(bytes.TrimSpace(profile), []byte("\n"))[1:] {
		var r struct {
			Rule, Field string
			PartTypes   []string `json:"part_types"`
		}
		if err := json.Unmarshal(line, &r); err != nil {
			t.Fatal(err)
		}
		if r.Rule == "required" && r.Field == "side" {
			noSide, found = slices.Sorted(slices.Values(r.PartTypes)), true
		}
	}
	if !found || !slices.Equal(noSide, sidedIDs) {
		t.Errorf("demo-aces-shaped requires a side of %q; the Demo Yard sells %q by side", noSide, sidedIDs)
	}

	// The built-in drops.
	rows, err := csv.NewReader(bytes.NewReader(files["demo-yard.csv"])).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rows[0], demoYardHeader) || len(rows) != demoYardRows+1 {
		t.Fatalf("the Demo Yard has header %q and %d rows", rows[0], len(rows)-1)
	}
	col := func(name string) int { return slices.Index(demoYardHeader, name) }
	sided := map[string]bool{}
	for _, p := range seedParts {
		sided[p.desc] = p.sided
	}
	read := func(name string) *vocab.File {
		f, err := vocab.Read(name, bytes.NewReader(files[name+".jsonl"]))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	ixParts := map[string]bool{}
	for _, e := range read("demo-interchange-parts").Entries {
		ixParts[strings.ToUpper(e.Fields[0])] = true
	}
	count := map[string]int{}
	for _, row := range rows[1:] {
		get := func(name string) string { return row[col(name)] }
		vin := get("VIN")
		for cause, ok := range map[string]bool{
			"no stock number":               get("Stock #") == "",
			"no VIN":                        vin == "",
			"a partial VIN":                 vin != "" && len(vin) < 17,
			"a mistyped VIN":                len(vin) == 17 && vinCheck(vin) != vin[8],
			"no interchange":                get("Interchange") == "",
			"no VIN and no interchange":     vin == "" && get("Interchange") == "",
			"no part code":                  get("Part Code") == "",
			"only a part code":              get("Interchange") == "" && get("Part Code") != "",
			"only an interchange":           get("Interchange") != "" && get("Part Code") == "",
			"no grade":                      get("Grade") == "",
			"no price":                      get("Price") == "",
			"a placeholder price":           get("Price") == "99999",
			"no location":                   get("Location") == "",
			"a sided part with no side":     sided[get("Part")] && get("Side") == "",
			"a part the spine lacks":        get("Part Code") == "DEMO-SEAT",
			"an OE number":                  get("OE #") != "",
			"a newer interchange release":   get("Interchange") != "" && !ixParts[get("Interchange")],
			"a model the interchange lacks": slices.Contains(interchangeLacks, get("Model")),
			"a model the ACES-shape lacks":  slices.Contains(acesLacks, get("Model")),
			"a year the ACES-shape lacks":   atoi(t, get("Year")) > acesLastYear,
			"a part the ACES-shape lacks":   slices.ContainsFunc(acesPartLacks, func(id string) bool { return descOf(id) == get("Part") }),
			"a model the marketplace lacks": slices.Contains(ymmLacks, get("Model")),
			"a part the marketplace lacks":  get("Part") == descOf("transfer-case") || get("Part") == descOf("rear-axle"),
			"a catalog number":              strings.HasPrefix(get("Interchange"), "DEMO-") && len(get("Interchange")) == len("DEMO-0000"),
		} {
			if ok {
				count[cause]++
			}
		}
	}
	for cause, n := range count {
		t.Logf("%4d rows with %s", n, cause)
	}
	for _, cause := range []string{"no stock number", "no VIN", "a partial VIN", "a mistyped VIN", "no interchange", "no VIN and no interchange", "no part code", "only a part code", "only an interchange", "no grade", "no price", "a placeholder price", "no location", "a sided part with no side", "a part the spine lacks", "an OE number", "a newer interchange release", "a model the interchange lacks", "a model the ACES-shape lacks", "a year the ACES-shape lacks", "a part the ACES-shape lacks", "a model the marketplace lacks", "a part the marketplace lacks", "a catalog number"} {
		if count[cause] < 10 {
			t.Errorf("%d rows with %s; the seed profiles need at least 10 to rank", count[cause], cause)
		}
	}
	if n := count["no interchange"] + count["no price"] + count["no grade"]; n > demoYardRows/3 {
		t.Errorf("%d rows lack an interchange, a price or a grade; a yard that bad recognises nothing", n)
	}
}

// TestDemoSeedNotOffered: the demo set and the seed share no file name,
// so `serve --vocab pkg/ui/demo --vocab pkg/ui/demo/seed` loads them side
// by side, as `serve --seed` does.
func TestDemoSeedNotOffered(t *testing.T) {
	des, err := os.ReadDir(seedDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(des) == 0 || len(theDemo().files) == 0 {
		t.Fatalf("%d seed files, %d demo files", len(des), len(theDemo().files))
	}
	for _, f := range theDemo().files {
		for _, de := range des {
			if f.FileName == de.Name() || f.Name == strings.TrimSuffix(de.Name(), filepath.Ext(de.Name())) {
				t.Errorf("the demo set holds %s (%s), a seed file's name", f.Name, f.FileName)
			}
		}
	}
}

// seedProfiles are the seed's profiles, written by hand beside the
// generated files.
var seedProfiles = []string{"demo-aces-shaped.jsonl", "demo-interchange.jsonl", "demo-ymm-marketplace.jsonl"}

// descOf is the Demo Yard's description of a part type.
func descOf(id string) string {
	i := slices.IndexFunc(seedParts, func(p seedPart) bool { return p.id == id })
	return seedParts[i].desc
}

func atoi(t testing.TB, s string) int {
	t.Helper()
	var n int
	if _, err := fmt.Sscan(s, &n); err != nil {
		t.Fatal(err)
	}
	return n
}
