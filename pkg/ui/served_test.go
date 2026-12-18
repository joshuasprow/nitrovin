package ui

import (
	"errors"
	"io"
	"log"
	"slices"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// served is `nitrovin serve` as its pages see it (cmd/nitrovin's pages):
// the embedded decoder and the files loaded beside it.
type served struct{ *nitrovin.Translator }

func (s served) Decode(req contract.Request) (contract.Decode, error) {
	return s.Decoder().Decode(req)
}
func (served) SpineBundle() ([]byte, error) { return nil, errors.New("no spine bundle in this test") }
func (served) File(string) ([]byte, error)  { return nil, errors.New("no files in this test") }

// demoPages is the server's pages over the demo set, its catalog among it
// when catalog is set.
func demoPages(t *testing.T, catalog bool) *Handler {
	t.Helper()
	return New(served{demoTranslator(t, embedded(t), catalog)}, log.New(io.Discard, "", 0))
}

// demoTranslator is `nitrovin serve --vocab pkg/ui/demo` over d, without
// the catalog and the stock that needs it unless catalog is set.
func demoTranslator(t *testing.T, d *nitrovin.Decoder, catalog bool) *nitrovin.Translator {
	t.Helper()
	files, err := vocab.Open(demoDir)
	if err != nil {
		t.Fatal(err)
	}
	if !catalog {
		files = slices.DeleteFunc(files, func(f *vocab.File) bool { return f.Kind == vocab.KindCatalog || f.Kind == vocab.KindStock })
	}
	tr, err := nitrovin.NewTranslator(d, files...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	return tr
}
