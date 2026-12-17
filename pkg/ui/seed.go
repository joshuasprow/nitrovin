//go:build !(js && wasm)

package ui

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// The seed built in (#448): `nitrovin serve --seed` loads the seed's
// profiles and vocabularies (docs/vocabularies.md, "The seed"), and the
// demo set's spine, vocabularies and extension set they stand on, from the
// binary, so a server started with no files of its own offers the Demo
// Yard. The demo's catalog and stock stay out: a server with a catalog
// keeps a visitor's own catalog, and Load demo, out of the browser (one
// catalog per nitrovin), and the Demo Yard scores without one. Load demo
// then loads the rest of the demo beside them (demoServerHeld). The
// browser's module leaves the seed out: it is the server's.

//go:embed demo/seed/*.jsonl
var seedFS embed.FS

// seedEmbedDir is the seed's directory in the package, and in the repository
// pkg/ui/demo/seed.
const seedEmbedDir = demoDir + "/seed"

// seedPrefix starts the Path of every file Seed reads, the file's path
// in the repository following it: never an absolute path, which every
// file --vocab loads has.
const seedPrefix = "embedded:pkg/ui/"

// Seed reads the seed built in, each file anew: the demo set's spine,
// vocabularies and extension set, then the seed's profiles and
// vocabularies, each in name order, as `--vocab pkg/ui/demo --vocab
// pkg/ui/demo/seed` loads them but for the demo's catalog and stock.
// Each File's Path is "embedded:pkg/ui/demo/…", its file's path in the
// repository; SeedData has its bytes. The files are unlinked, for
// vocab.OpenWith.
func Seed() ([]*vocab.File, error) {
	var files []*vocab.File
	for _, f := range theDemo().files {
		if f.Kind == string(vocab.KindCatalog) || f.Kind == string(vocab.KindStock) {
			continue
		}
		vf, err := vocab.Read(seedPrefix+path.Join(demoDir, f.FileName), bytes.NewReader(f.data))
		if err != nil {
			return nil, err
		}
		files = append(files, vf)
	}
	des, err := fs.ReadDir(seedFS, seedEmbedDir)
	if err != nil {
		return nil, err
	}
	for _, de := range des {
		p := path.Join(seedEmbedDir, de.Name())
		b, err := fs.ReadFile(seedFS, p)
		if err != nil {
			return nil, err
		}
		vf, err := vocab.Read(seedPrefix+p, bytes.NewReader(b))
		if err != nil {
			return nil, fmt.Errorf("the seed's %s: %w", de.Name(), err)
		}
		files = append(files, vf)
	}
	return files, nil
}

// SeedData is the bytes of the file Seed reads as name, its Path; false
// when Seed reads none by that name.
func SeedData(name string) ([]byte, bool) {
	p, ok := strings.CutPrefix(name, seedPrefix)
	if !ok {
		return nil, false
	}
	if dir, file := path.Split(p); dir == demoDir+"/" {
		f := theDemo().file(strings.TrimSuffix(file, ".jsonl"))
		if f == nil || f.FileName != file || f.Kind == string(vocab.KindCatalog) || f.Kind == string(vocab.KindStock) {
			return nil, false
		}
		return f.data, true
	}
	b, err := fs.ReadFile(seedFS, p)
	if err != nil || path.Dir(p) != seedEmbedDir {
		return nil, false
	}
	return b, true
}
