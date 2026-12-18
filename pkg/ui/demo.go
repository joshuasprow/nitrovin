package ui

import (
	"bytes"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// The demo set (#278): small, invented files that show fitment, stock and
// translation with no file of the visitor's own. demo/ holds them, each
// named demo-*: a part spine, a part vocabulary on it, a vehicle
// vocabulary of popular vPIC models, an extension set for vehicles vPIC
// lacks, a catalog of those vehicles, a shelf of another catalog release
// and a yard. Every number, location and stock row in them is invented and
// says so. `nitrovin serve --vocab pkg/ui/demo` serves the same files, and
// `nitrovin serve --seed` its spine, vocabularies and extension set, on
// which the seed's profiles and the Demo Yard stand (seed.go).
//
// demo/vpic holds a second catalog of the same vehicles, as vPIC's own
// makes, models and extensions (#350), for a server and the tests:
// `nitrovin serve` loads it in place of demo-catalog. It is not embedded.

//go:embed demo/*.jsonl
var demoFS embed.FS

// demoDir is the demo set's directory in the package, and in the
// repository pkg/ui/demo.
const demoDir = "demo"

// demoFile is one file of the demo set: its name (its header's), the file
// it is picked as, its kind, version and blake3 in hex, and its bytes.
type demoFile struct {
	Name, FileName, Kind, Version, Blake3 string
	data                                  []byte
}

// demoSet is the demo set: its files in name order, as --vocab loads a
// directory, its catalog among them.
type demoSet struct {
	files   []demoFile
	catalog demoFile
}

// theDemo is the demo set built in, read on first need. It is the
// package's own, so an error is a fault of the build.
var theDemo = sync.OnceValue(func() *demoSet {
	d, err := readDemo(demoFS)
	if err != nil {
		panic(err)
	}
	return d
})

// readDemo reads the demo set from fsys's demo directory: every *.jsonl
// file, each read alone (vocab.Read), and the list of requests.
func readDemo(fsys fs.FS) (*demoSet, error) {
	des, err := fs.ReadDir(fsys, demoDir)
	if err != nil {
		return nil, err
	}
	d := &demoSet{}
	for _, de := range des {
		if !strings.HasSuffix(de.Name(), ".jsonl") {
			continue
		}
		b, err := fs.ReadFile(fsys, path.Join(demoDir, de.Name()))
		if err != nil {
			return nil, err
		}
		f, err := vocab.Read(de.Name(), bytes.NewReader(b))
		if err != nil {
			return nil, fmt.Errorf("the demo set's %s: %w", de.Name(), err)
		}
		df := demoFile{Name: f.Name, FileName: de.Name(), Kind: string(f.Kind), Version: f.Version, Blake3: hex.EncodeToString(f.Hash[:]), data: b}
		d.files = append(d.files, df)
		if f.Kind == vocab.KindCatalog {
			d.catalog = df
		}
	}
	if d.catalog.Name == "" {
		return nil, fmt.Errorf("the demo set has no catalog")
	}
	return d, nil
}

// file is the demo's file named name, nil for none.
func (d *demoSet) file(name string) *demoFile {
	i := slices.IndexFunc(d.files, func(f demoFile) bool { return f.Name == name })
	if i < 0 {
		return nil
	}
	return &d.files[i]
}

// serverFiles are the server's files as the handler knows them: its own
// on the server; in the browser, the ones the server gave the worker, its
// catalog among them.
func (h *Handler) serverFiles() []contract.VocabularyFile {
	if h.lib != nil {
		return h.lib.info.Vocabularies
	}
	return h.info().Vocabularies
}
