//go:build !(js && wasm)

package ui

import (
	"bytes"
	"os"
	"path/filepath"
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
