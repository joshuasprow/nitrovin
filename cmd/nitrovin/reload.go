package main

import (
	"context"
	"encoding/hex"
	"log"
	"os"
	"time"

	"github.com/zeebo/blake3"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
)

// stockPoll is how often serve looks at each stock file's path for a
// change (ADR 0029). A changed file is read once it has kept still for one
// more look, so a reload follows its file by one to two seconds.
const stockPoll = time.Second

// stamp is what a path held when it was looked at: enough to tell that it
// holds another file since, without reading it.
type stamp struct {
	// looked is false for no look at all, which is the same as nothing.
	looked bool
	// fi is nil when there was nothing to read at the path.
	fi os.FileInfo
}

func stampOf(path string) stamp {
	fi, err := os.Stat(path)
	if err != nil {
		fi = nil
	}
	return stamp{looked: true, fi: fi}
}

// same reports whether a and b are looks at one file, unchanged: the same
// file (a file renamed over it is another), size and modification time.
func (a stamp) same(b stamp) bool {
	switch {
	case !a.looked || !b.looked:
		return false
	case a.fi == nil || b.fi == nil:
		return a.fi == nil && b.fi == nil
	}
	return os.SameFile(a.fi, b.fi) && a.fi.Size() == b.fi.Size() && a.fi.ModTime().Equal(b.fi.ModTime())
}

// stockWatcher reads a Translator's stock files again as they change
// (ADR 0029). Every stock file with rows is watched, and nothing else: a
// connector's file has none, and vocabularies and the catalog load once
// (ADR 0011).
type stockWatcher struct {
	t     *nitrovin.Translator
	files []*watchedFile
}

type watchedFile struct {
	name, path string
	// read is the look the file last read was read after; last is the
	// latest look.
	read, last stamp
}

// newStockWatcher watches t's stock files. A file replaced between its
// load and the first look would be missed, so it starts by reading each
// file's bytes: one whose hash is not the loaded one counts as changed.
func newStockWatcher(t *nitrovin.Translator) *stockWatcher {
	w := &stockWatcher{t: t}
	for _, v := range t.LoadInfo().Vocabularies {
		if v.StockCounts == nil || v.Connector != "" {
			continue
		}
		f := &watchedFile{name: v.Name, path: v.Path, last: stampOf(v.Path)}
		if data, err := os.ReadFile(v.Path); err == nil {
			if sum := blake3.Sum256(data); hex.EncodeToString(sum[:]) == v.Blake3 {
				f.read = f.last
			}
		}
		w.files = append(w.files, f)
	}
	return w
}

// look looks at each file's path, and reads again each file whose look
// differs from the one it last read and equals the look before: a file
// still being written is read when it stops changing, not in the middle.
// A file replaced by a rename, as it should be, is whole at every look,
// and is read at the second. A file that was refused is read again when
// it changes, never before.
func (w *stockWatcher) look() []nitrovin.StockReloaded {
	var changed []string
	for _, f := range w.files {
		now := stampOf(f.path)
		if !now.same(f.read) && now.same(f.last) {
			f.read = now
			changed = append(changed, f.name)
		}
		f.last = now
	}
	if len(changed) == 0 {
		return nil
	}
	return w.t.ReloadStock(changed...)
}

// all reads every file again now, changed or not, settled or not.
func (w *stockWatcher) all() []nitrovin.StockReloaded {
	for _, f := range w.files {
		f.last = stampOf(f.path)
		f.read = f.last
	}
	return w.t.ReloadStock()
}

// watchStock reads t's stock files again until ctx ends (stockWatcher):
// each when the file at its path changes, looking on every tick, and all
// of them on every hup. report is called with what each reading came to,
// and for a hup with no file to read, with none.
func watchStock(ctx context.Context, t *nitrovin.Translator, tick <-chan time.Time, hup <-chan os.Signal, report func(hup bool, rs []nitrovin.StockReloaded)) {
	w := newStockWatcher(t)
	if len(w.files) == 0 {
		tick = nil // nothing to look at: only a hup is answered
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-hup:
			report(true, w.all())
		case <-tick:
			if rs := w.look(); len(rs) > 0 {
				report(false, rs)
			}
		}
	}
}

// reloadLog is watchStock's report as log lines (ADR 0029): each reload
// with the file now served (its version, rows and time), how long it
// took, and how many drift findings a swapped file has, which /v1/info
// lists; a refusal, with its reason, to warn.
func reloadLog(info, warn *log.Logger) func(hup bool, rs []nitrovin.StockReloaded) {
	return func(hup bool, rs []nitrovin.StockReloaded) {
		if hup && len(rs) == 0 {
			info.Print("SIGHUP: no stock file is loaded to read again; every other file loads once")
		}
		for _, r := range rs {
			took := r.Took.Round(time.Millisecond)
			switch r.Outcome {
			case contract.ReloadSwapped:
				info.Printf("reloaded %s from %s: version %s, %d rows, as of %s, %d drift findings, in %s", r.Name, r.Path, r.Version, r.Rows, r.AsOf, len(r.Drift), took)
			case contract.ReloadUnchanged:
				info.Printf("read %s again from %s: unchanged, version %s, %d rows, as of %s, in %s", r.Name, r.Path, r.Version, r.Rows, r.AsOf, took)
			default:
				warn.Printf("refused %s read again from %s, still serving version %s, %d rows, as of %s: %s", r.Name, r.Path, r.Version, r.Rows, r.AsOf, r.Reason)
			}
		}
	}
}
