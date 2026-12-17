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
// them.
func TestDemoPanelSeed(t *testing.T) {
	d := embedded(t)
	s := newDecoderServer(t, d)
	seed, err := Seed()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range seed {
		b, _ := SeedData(f.Path)
		s.serve(t, f.Name, b)
	}
	l := openWith(t, s, newDisk())
	panel := demoPanelOf(t, l)
	m := regexp.MustCompile(`<button type="button" id="load-demo" data-demo="([^"]*)"[^>]*>Load demo</button>`).FindStringSubmatch(panel)
	if m == nil {
		t.Fatalf("no Load demo in the panel beside the seed:\n%s", panel)
	}
	var load demoLoad
	if err := json.Unmarshal([]byte(htmlUnescape(m[1])), &load); err != nil {
		t.Fatal(err)
	}
	var loads []string
	for _, f := range load.Files {
		loads = append(loads, f.Name)
	}
	rest := []string{"demo-catalog", "demo-shelf", "demo-yard-stock"}
	if !slices.Equal(loads, rest) || len(load.Remove) != 0 {
		t.Fatalf("Load demo beside the seed loads %q, removing %q; want %q", loads, load.Remove, rest)
	}

	c := theDemo().catalog
	if _, err := l.Compile(bytes.NewReader(c.data), c.FileName, int64(len(c.data)), vocab.DirScratch(t.TempDir()), quiet); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Load(demoPicked("stock"), quiet); err != nil {
		t.Fatal(err)
	}
	if got := stored(l); !slices.Equal(got, rest) {
		t.Errorf("the browser holds %q; want %q", got, rest)
	}
	panel = demoPanelOf(t, l)
	if !strings.Contains(panel, `id="remove-demo"`) || strings.Contains(panel, `id="load-demo"`) {
		t.Errorf("with the demo held beside the seed, the panel:\n%s", panel)
	}
	_, offer, _ := strings.Cut(panel, `<div class="offer demo">`)
	offer, _, _ = strings.Cut(offer, `id="remove-demo"`)
	removes := regexp.MustCompile(`<input type="hidden" name="name" value="([^"]*)">`).FindAllStringSubmatch(offer, -1)
	var names []string
	for _, r := range removes {
		names = append(names, r[1])
	}
	if !slices.Equal(names, rest) {
		t.Errorf("Remove demo names %q; want only the browser's, %q", names, rest)
	}
}
