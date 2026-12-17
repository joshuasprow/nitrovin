//go:build !(js && wasm)

package ui

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// TestSeed (#448): the seed built in is the files `--vocab pkg/ui/demo
// --vocab pkg/ui/demo/seed` loads but the demo's catalog and stock, in
// that order, each read under "embedded:" and its path in the repository,
// with the repository's bytes, which SeedData gives; and they link
// alone. SeedData has no other file.
func TestSeed(t *testing.T) {
	onDisk, err := vocab.Open(demoDir, seedDir)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, f := range onDisk {
		if f.Kind != vocab.KindCatalog && f.Kind != vocab.KindStock {
			want = append(want, f.Name)
		}
	}
	seed, err := Seed()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range seed {
		got = append(got, f.Name)
		rel, ok := strings.CutPrefix(f.Path, "embedded:pkg/ui/")
		if !ok {
			t.Errorf("%s: path %q; want embedded:pkg/ui/…", f.Name, f.Path)
			continue
		}
		disk, err := os.ReadFile(filepath.FromSlash(rel))
		if err != nil {
			t.Fatal(err)
		}
		if b, ok := SeedData(f.Path); !ok || !bytes.Equal(b, disk) {
			t.Errorf("SeedData(%q): %d bytes, %v; want %s's %d", f.Path, len(b), ok, rel, len(disk))
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("Seed read %q; want %q", got, want)
	}
	if err := vocab.Link(seed); err != nil {
		t.Errorf("the seed does not link alone: %v", err)
	}
	for _, p := range []string{"embedded:pkg/ui/demo/demo-catalog.jsonl", "embedded:pkg/ui/demo/demo-shelf.jsonl", "embedded:pkg/ui/demo/seed/demo-yard.csv", "embedded:pkg/ui/demo/vpic/demo-vpic-catalog.jsonl", filepath.Join(seedDir, "demo-interchange.jsonl")} {
		if _, ok := SeedData(p); ok {
			t.Errorf("SeedData(%q) has bytes; want none", p)
		}
	}
}

// TestDemoPanelSeed (#448): beside a server with the seed built in, which
// holds the demo's spine, vocabularies and extension set with the demo's
// own bytes, the panel offers Load demo for the rest, its catalog and
// stock, and holds the demo once they are loaded, Remove demo naming only
// them. A browser that loaded the whole demo before its server had the
// seed holds four files the server now holds too, left out faulted: the
// panel offers a refresh that removes them, and holds the demo after it.
func TestDemoPanelSeed(t *testing.T) {
	d := embedded(t)
	s := seededServer(t, d)
	rest := []string{"demo-catalog", "demo-shelf", "demo-yard-stock"}
	l := openWith(t, s, newDisk())
	load := demoOffer(t, l, "Load demo")
	if got := loadNames(load); !slices.Equal(got, rest) || len(load.Remove) != 0 {
		t.Fatalf("Load demo beside the seed loads %q, removing %q; want %q", got, load.Remove, rest)
	}
	loadRest(t, l)
	if got := stored(l); !slices.Equal(got, rest) {
		t.Errorf("the browser holds %q; want %q", got, rest)
	}
	demoHeld(t, l, rest)

	// The demo loaded beside a server with no files, then the server
	// gains the seed.
	disk := newDisk()
	loadDemo(t, openWith(t, newDecoderServer(t, d), disk))
	lb := openWith(t, s, disk)
	var faulted []string
	for _, f := range lb.Files() {
		if f.Fault != "" {
			faulted = append(faulted, f.Name)
		}
	}
	if want := []string{"demo-classics", "demo-part-codes", "demo-part-types", "demo-vehicles"}; !slices.Equal(faulted, want) {
		t.Errorf("beside the seed, the browser's demo files left out faulted: %q; want the server's, %q", faulted, want)
	}
	load = demoOffer(t, lb, "Refresh demo")
	if got := loadNames(load); !slices.Equal(got, rest) || len(load.Remove) != len(theDemo().files) {
		t.Fatalf("Refresh demo beside the seed loads %q, removing %q; want %q, removing every demo file held", got, load.Remove, rest)
	}
	if err := lb.Remove(load.Remove, false); err != nil {
		t.Fatalf("removing the demo: %v", err)
	}
	loadRest(t, lb)
	if got := stored(lb); !slices.Equal(got, rest) {
		t.Errorf("after the refresh the browser holds %q; want %q", got, rest)
	}
	demoHeld(t, lb, rest)
}

// seededServer is a server with the seed built in, as `serve --seed`.
func seededServer(t *testing.T, d *nitrovin.Decoder) *decoderServer {
	t.Helper()
	s := newDecoderServer(t, d)
	seed, err := Seed()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range seed {
		b, _ := SeedData(f.Path)
		s.serve(t, f.Name, b)
	}
	return s
}

// demoOffer is what the panel's demo button, which says label, loads.
func demoOffer(t *testing.T, l *Library, label string) demoLoad {
	t.Helper()
	panel := demoPanelOf(t, l)
	m := regexp.MustCompile(`<button type="button" id="load-demo" data-demo="([^"]*)"[^>]*>` + label + `</button>`).FindStringSubmatch(panel)
	if m == nil {
		t.Fatalf("no %s in the panel beside the seed:\n%s", label, panel)
	}
	var load demoLoad
	if err := json.Unmarshal([]byte(htmlUnescape(m[1])), &load); err != nil {
		t.Fatal(err)
	}
	return load
}

func loadNames(load demoLoad) []string {
	var out []string
	for _, f := range load.Files {
		out = append(out, f.Name)
	}
	return out
}

// loadRest loads what Load demo loads beside the seed: the catalog
// compiled, then the stock.
func loadRest(t *testing.T, l *Library) {
	t.Helper()
	c := theDemo().catalog
	if _, err := l.Compile(bytes.NewReader(c.data), c.FileName, int64(len(c.data)), vocab.DirScratch(t.TempDir()), quiet); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Load(demoPicked("stock"), quiet); err != nil {
		t.Fatal(err)
	}
}

// demoHeld fails unless the panel holds the demo, Remove demo naming
// names alone.
func demoHeld(t *testing.T, l *Library, names []string) {
	t.Helper()
	panel := demoPanelOf(t, l)
	if !strings.Contains(panel, `id="remove-demo"`) || strings.Contains(panel, `id="load-demo"`) {
		t.Errorf("with the demo held beside the seed, the panel:\n%s", panel)
	}
	_, offer, _ := strings.Cut(panel, `<div class="offer demo">`)
	offer, _, _ = strings.Cut(offer, `id="remove-demo"`)
	var got []string
	for _, r := range regexp.MustCompile(`<input type="hidden" name="name" value="([^"]*)">`).FindAllStringSubmatch(offer, -1) {
		got = append(got, r[1])
	}
	if !slices.Equal(got, names) {
		t.Errorf("Remove demo names %q; want only the browser's, %q", got, names)
	}
}
