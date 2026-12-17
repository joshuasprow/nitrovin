package vocab

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestOpenWith (#448): extra files, read already, load after the files at
// paths and link with them. An extra named like a file at paths is left
// out, that file loading in its place; and a JSON Lines catalog at paths
// matches as a vocabulary only an extra holds does, case included.
func TestOpenWith(t *testing.T) {
	// otherSpine is partSpine's name, another version.
	otherSpine := file{"x.jsonl", lines(strings.Replace(spineHeader, `"version":"1"`, `"version":"extra"`, 1), `{"id":"pads"}`, `{"id":"rotor"}`)}
	if otherSpine.lines[0] == spineHeader {
		t.Fatalf("spineHeader %s has no version 1 to replace", spineHeader)
	}
	for _, tc := range []struct {
		name         string
		paths, extra []file
		// want is each file loaded, in order, as name@version, the path
		// file's version for a name both hold.
		want []string
		// exact says a catalog loads, its vehicles matched case-exact,
		// as its vehicle vocabulary, an extra, matches them.
		exact bool
	}{
		{
			name:  "an extra named like a file at paths is left out",
			paths: []file{partSpine},
			extra: []file{otherSpine, codesFile},
			want:  []string{"parts@1", "codes@1"},
		},
		{
			name:  "a catalog at paths matches case as an extra-only vocabulary does",
			paths: []file{partSpine, exactCatalog},
			extra: []file{exactCodes, exactParts},
			want:  []string{"parts@1", "cat@1", "codes@1", "system@1"},
			exact: true,
		},
	} {
		dir := t.TempDir()
		var paths []string
		for _, f := range tc.paths {
			p := filepath.Join(dir, f.name)
			if err := os.WriteFile(p, []byte(strings.Join(f.lines, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			paths = append(paths, p)
		}
		var extra []*File
		for _, f := range tc.extra {
			x, err := Read("extra:"+f.name, strings.NewReader(strings.Join(f.lines, "\n")+"\n"))
			if err != nil {
				t.Fatalf("%s: reading %s: %v", tc.name, f.name, err)
			}
			extra = append(extra, x)
		}
		files, err := OpenWith(extra, paths...)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		var got []string
		for _, f := range files {
			got = append(got, f.Name+"@"+f.Version)
			if fromPath := !strings.HasPrefix(f.Path, "extra:"); fromPath != slices.ContainsFunc(paths, func(p string) bool { return p == f.Path }) {
				t.Errorf("%s: %s loaded from %q", tc.name, f.Name, f.Path)
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: loaded %q; want %q", tc.name, got, tc.want)
		}
		if !tc.exact {
			continue
		}
		set, err := NewSet(month{}, files)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if info := set.Catalog().Info(); info.VehiclesCase != CaseExact || len(set.Catalog().Vehicles()) != 2 {
			t.Errorf("%s: the catalog's vehicles case %q, %d vehicles; want exact, OLD3 and old3", tc.name, info.VehiclesCase, len(set.Catalog().Vehicles()))
		}
	}
}
