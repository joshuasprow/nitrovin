package nitrovin

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/stock"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// stockView is the stock a request reads, whole (ADR 0029): a request
// takes one view and answers every stock list from it, so it sees the
// files of before a reload or of after it, never some of each. A view
// never changes once stored.
type stockView struct {
	// sources are contract.Fitter's Stock: every loaded source, in load
	// order.
	sources []stock.Source
	// reloaded are Info's entries of the stock files a reload has read,
	// each as it is served and with what its latest reload came to, by
	// its index in Info's vocabularies.
	reloaded map[int]contract.VocabularyFile
}

// stockFile is a stock file that reloads: every one but a connector's.
type stockFile struct {
	// index is its place in Info's vocabularies, source its source's in a
	// stockView's sources.
	index, source int
	// served is the file its source answers from now.
	served *vocab.File
}

// fitter is the core with the stock as it is now: what one request, or
// one batch, answers from.
func (t *Translator) fitter() contract.Fitter {
	f := t.core
	f.Stock = t.stock.Load().sources
	return f
}

// StockReloaded is what ReloadStock did with one stock file.
type StockReloaded struct {
	// Name is the source's, and Path where it was read from.
	Name, Path string
	// StockReload is what the reload came to: what Info says of the file
	// until its next.
	contract.StockReload
	// Version, AsOf and Rows are those of the file served after it: the
	// one read when it was swapped in, else the one kept.
	Version, AsOf string
	Rows          int
	// Drift is the drift of a file swapped in, in line order, which Info
	// counts; nil otherwise.
	Drift []vocab.Finding
	// Took is how long the reload took: reading, linking, indexing and
	// measuring drift.
	Took time.Duration
}

// ReloadStock reads again, from the path each was loaded from, the stock
// files named, or with no name every one, but for a connector's, which has
// no rows to read (ADR 0029). A name that is no such file's reads nothing.
// It answers one StockReloaded a file read, in load order. A file's path
// is its Path, as vocab.Open gives it: a file made by vocab.Read from no
// path has none to read, and is refused.
//
// A file whose bytes are those served is unchanged. Another is read,
// linked against the loaded vocabularies and catalog and indexed, its
// yard VINs decoded, as a file is at load; then it is served in place of
// the one before. A file with a fault, one that cannot be read, and one
// that names another source, holds the other kind or has become a
// connector's is refused: the one before stays served, and the refusal
// says why. Drift never refuses.
//
// Every file read by one call is swapped in at once. A request answers
// from the files of before the call or of after it, never some of each: a
// Fit, a batch and a Stocked each take the sources once. Requests are
// never held up: one in flight finishes on the files it began with.
// Concurrent calls run one at a time. Vocabularies, extension sets,
// spines and the catalog are never read again (ADR 0011).
func (t *Translator) ReloadStock(names ...string) []StockReloaded {
	t.reloading.Lock()
	defer t.reloading.Unlock()
	old := t.stock.Load()
	view := &stockView{sources: slices.Clone(old.sources), reloaded: maps.Clone(old.reloaded)}
	if view.reloaded == nil {
		view.reloaded = map[int]contract.VocabularyFile{}
	}
	var out []StockReloaded
	for _, sf := range t.files {
		if len(names) == 0 || slices.Contains(names, sf.served.Name) {
			out = append(out, t.reload(sf, view))
		}
	}
	if len(out) > 0 {
		t.stock.Store(view)
	}
	return out
}

// reload reads sf's file again into view, which is not yet served.
func (t *Translator) reload(sf *stockFile, view *stockView) StockReloaded {
	start := time.Now()
	out := StockReloaded{Name: sf.served.Name, Path: sf.served.Path}
	out.At = start.UTC().Truncate(time.Second)
	entry, ok := view.reloaded[sf.index]
	if !ok {
		entry = t.load.Vocabularies[sf.index] // a stock file's drift is all measured at load
	}
	switch f, err := t.readStock(sf.served); {
	case err != nil:
		out.Outcome, out.Reason = contract.ReloadRefused, err.Error()
	case f == nil:
		out.Outcome = contract.ReloadUnchanged
	default:
		out.Outcome = contract.ReloadSwapped
		out.Drift = t.core.Set.StockDrift(f)
		view.sources[sf.source] = stock.NewFile(f, t.core.Translator.StockDecode(start))
		entry = vocabularyFile(f, out.Drift)
		sf.served = f
	}
	counts := *entry.StockCounts
	counts.Reload = new(out.StockReload)
	entry.StockCounts = &counts
	view.reloaded[sf.index] = entry
	out.Version, out.AsOf, out.Rows = sf.served.Version, sf.served.AsOf, len(sf.served.Stock)
	out.Took = time.Since(start)
	return out
}

// readStock reads the file served was read from, and links it to take
// served's place: nil when its bytes are served's, and the error says why
// a file is refused.
func (t *Translator) readStock(served *vocab.File) (*vocab.File, error) {
	osf, err := os.Open(served.Path)
	if err != nil {
		if pe, ok := errors.AsType[*fs.PathError](err); ok {
			err = pe.Err // the path is named once
		}
		return nil, fmt.Errorf("%s: %v", served.Path, err)
	}
	defer osf.Close()
	f, err := vocab.Read(served.Path, osf)
	if err != nil {
		return nil, err
	}
	if f.Hash == served.Hash {
		return nil, nil
	}
	if err := t.core.Set.LinkStock(f, served); err != nil {
		return nil, err
	}
	return f, nil
}
