package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// stockDir is a directory of the test's own holding a copy of the
// fixture's yard-stock, the stock file a test writes again, and the
// file's path.
func stockDir(t *testing.T) (dir, path string) {
	t.Helper()
	dir = t.TempDir()
	b, err := os.ReadFile(filepath.Join(stockFixture, "yard-stock.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(dir, "yard-stock.jsonl")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, path
}

// replace puts lines at path by a rename, as a stock file should be
// replaced: whole whenever it is read.
func replace(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.WriteFile(path+".tmp", []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		t.Fatal(err)
	}
}

// yardFile is a yard-stock of version, its time the first of that month
// of 2026, holding one decoded 2010 Ram a row id.
func yardFile(version string, ids ...string) []string {
	lines := []string{`{"format":1,"kind":"stock","name":"yard-stock","version":"` + version + `","source":"yard","as_of":"2026-` + version + `-01T06:30:00Z"}`}
	for _, id := range ids {
		lines = append(lines, `{"id":"`+id+`","location":"north","decoded":{"make":476,"model":1938,"year":2010}}`)
	}
	return lines
}

// yardOf is the yard list of BR-2001, a 2010 Ram's front rotor, as tr
// answers it, and its source's time.
func yardOf(t *testing.T, tr *nitrovin.Translator) string {
	t.Helper()
	f, err := tr.Fit(context.Background(), contract.FitRequest{From: contract.FitFrom{Fitment: &contract.FitmentKey{Type: "brake-rotor-front", Number: "BR-2001"}}, Stock: []string{"yard"}})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range f.Yard.Rows {
		ids = append(ids, r.ID)
	}
	return strings.Join(ids, " ") + " as of " + f.Yard.Sources[0].AsOf
}

// outcomes writes what a look or a hup read: each file's outcome and the
// file served after it.
func outcomes(rs []nitrovin.StockReloaded) []string {
	var out []string
	for _, r := range rs {
		out = append(out, fmt.Sprintf("%s %s version %s, %d rows", r.Name, r.Outcome, r.Version, r.Rows))
	}
	return out
}

// looks looks n times, and fails the test if any look reads a file.
func looks(t *testing.T, w *stockWatcher, n int, when string) {
	t.Helper()
	for range n {
		if got := outcomes(w.look()); got != nil {
			t.Errorf("a look %s: %q; want nothing read", when, got)
		}
	}
}

// reloadOf is yard-stock's reload in tr's Info: "outcome", and a
// refusal's reason after the path.
func reloadOf(t *testing.T, tr *nitrovin.Translator, path string) string {
	t.Helper()
	for _, v := range tr.Info().Vocabularies {
		if v.Name != "yard-stock" {
			continue
		}
		if v.Reload == nil {
			return "none"
		}
		return strings.TrimSpace(v.Reload.Outcome + " " + strings.TrimPrefix(v.Reload.Reason, path))
	}
	t.Fatal("Info lists no yard-stock")
	return ""
}

// embeddedTranslator loads paths beside the embedded data.
func embeddedTranslator(t *testing.T, paths ...string) *nitrovin.Translator {
	t.Helper()
	d, err := nitrovin.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	files, err := vocab.Open(paths...)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nitrovin.NewTranslator(d, files...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	return tr
}

// TestWatchStock: serve's watcher reads a stock file again when the file
// at its path changes, and not before: a file renamed over it is served
// at the second look; a file written in two parts is read once, whole,
// when it has stopped changing; a faulting file is refused and the one
// before stays served, read again only when it changes; a file that is
// gone is refused, and served again when it is back. A hup reads every
// stock file at once, changed or not. Info says each outcome. A
// connector's file and a vocabulary are never read again.
func TestWatchStock(t *testing.T) {
	dir, path := stockDir(t)
	tr := embeddedTranslator(t, fixture, fitmentFixture, filepath.Join(liveFixture, "shelf-stock.jsonl"), dir)
	w := newStockWatcher(tr)

	looks(t, w, 3, "with nothing changed")
	if got, want := yardOf(t, tr)+", reload "+reloadOf(t, tr, path), "Y-1 Y-2 Y-3 as of 2026-11-01T06:30:00Z, reload none"; got != want {
		t.Fatalf("as loaded: %s; want %s", got, want)
	}

	replace(t, path, yardFile("12", "D-1", "D-2")...)
	looks(t, w, 1, "at a file just replaced, left to settle")
	if got, want := outcomes(w.look()), []string{"yard-stock swapped version 12, 2 rows"}; !slices.Equal(got, want) {
		t.Errorf("the second look after a change: %q; want %q", got, want)
	}
	if got, want := yardOf(t, tr)+", reload "+reloadOf(t, tr, path), "D-1 D-2 as of 2026-12-01T06:30:00Z, reload swapped"; got != want {
		t.Errorf("after the swap: %s; want %s", got, want)
	}
	looks(t, w, 3, "after the swap, with nothing changed")

	// Written in place, in two parts, with a look between and after each:
	// the first part alone is a whole file of one row, and is never served.
	whole := strings.Join(yardFile("10", "E-1", "E-2", "E-3"), "\n") + "\n"
	cut := strings.Index(whole, `{"id":"E-2"`)
	if err := os.WriteFile(path, []byte(whole[:cut]), 0o644); err != nil {
		t.Fatal(err)
	}
	looks(t, w, 1, "at a file half written")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err == nil {
		_, err = f.WriteString(whole[cut:])
	}
	if err == nil {
		err = f.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	looks(t, w, 1, "at a file just finished, left to settle")
	if got, want := outcomes(w.look()), []string{"yard-stock swapped version 10, 3 rows"}; !slices.Equal(got, want) {
		t.Errorf("a file written in two parts: %q; want %q, read once", got, want)
	}

	replace(t, path, append(yardFile("09", "F-1"), `{"id":"F-2","location":"north"}`)...)
	looks(t, w, 1, "at a faulting file, left to settle")
	if got, want := outcomes(w.look()), []string{"yard-stock refused version 10, 3 rows"}; !slices.Equal(got, want) {
		t.Errorf("a faulting file: %q; want %q", got, want)
	}
	if got, want := yardOf(t, tr)+", reload "+reloadOf(t, tr, path), "E-1 E-2 E-3 as of 2026-10-01T06:30:00Z, reload refused :3: names no vehicle: decoded, vin, or vehicle and year"; got != want {
		t.Errorf("after the refusal: %s; want %s", got, want)
	}
	looks(t, w, 3, "at a refused file that has not changed")

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	looks(t, w, 1, "at a file just gone, left to settle")
	if got, want := outcomes(w.look()), []string{"yard-stock refused version 10, 3 rows"}; !slices.Equal(got, want) {
		t.Errorf("a file that is gone: %q; want %q", got, want)
	}
	if got, want := reloadOf(t, tr, path), "refused : no such file or directory"; got != want {
		t.Errorf("Info's reload with the file gone: %s; want %s", got, want)
	}
	looks(t, w, 3, "with the file still gone")
	replace(t, path, yardFile("08", "G-1")...)
	looks(t, w, 1, "at a file just back, left to settle")
	if got, want := outcomes(w.look()), []string{"yard-stock swapped version 08, 1 rows"}; !slices.Equal(got, want) {
		t.Errorf("a file that is back: %q; want %q", got, want)
	}

	if got, want := outcomes(w.all()), []string{"yard-stock unchanged version 08, 1 rows"}; !slices.Equal(got, want) {
		t.Errorf("a hup with nothing changed: %q; want %q, and the connector's file and the vocabularies not read", got, want)
	}
	replace(t, path, yardFile("07", "H-1", "H-2")...)
	if got, want := outcomes(w.all()), []string{"yard-stock swapped version 07, 2 rows"}; !slices.Equal(got, want) {
		t.Errorf("a hup after a change: %q; want %q, with no look to settle", got, want)
	}
	looks(t, w, 3, "after a hup read the file")
	if got, want := yardOf(t, tr)+", reload "+reloadOf(t, tr, path), "H-1 H-2 as of 2026-07-01T06:30:00Z, reload swapped"; got != want {
		t.Errorf("at the end: %s; want %s", got, want)
	}
}

// TestWatchStockStart: a stock file replaced after it loaded and before
// the watcher's first look is read at that look: the watcher starts from
// the bytes that loaded, not from the file it first sees. With no stock
// file to read, a hup reads nothing and says so.
func TestWatchStockStart(t *testing.T) {
	dir, path := stockDir(t)
	tr := embeddedTranslator(t, fixture, fitmentFixture, dir)
	replace(t, path, yardFile("12", "D-1")...)
	w := newStockWatcher(tr)
	if got, want := outcomes(w.look()), []string{"yard-stock swapped version 12, 1 rows"}; !slices.Equal(got, want) {
		t.Errorf("a file replaced before the first look: %q; want %q", got, want)
	}

	none := newStockWatcher(embeddedTranslator(t, fixture, fitmentFixture, liveFixture))
	looks(t, none, 2, "with connectors and vocabularies alone")
	if got := none.all(); got != nil {
		t.Errorf("a hup with connectors and vocabularies alone: %+v; want nothing read", got)
	}
	var info, warn strings.Builder
	reloadLog(log.New(&info, "nitrovin: ", 0), log.New(&warn, "nitrovin: ", 0))(true, nil)
	if want := "nitrovin: SIGHUP: no stock file is loaded to read again; every other file loads once\n"; info.String() != want || warn.Len() != 0 {
		t.Errorf("a hup with nothing to read logs %q and warns %q; want %q", info.String(), warn.String(), want)
	}
}

// TestServeReload: the built binary, serving, reads a stock file again by
// itself when the file is replaced, and all of them on SIGHUP: /v1/info
// reports the file served and each reload's outcome, /v1/fit answers from
// the file served, a faulting file changes neither, and each reload is a
// line on stderr.
func TestServeReload(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("reloads on SIGHUP and stops with SIGINT")
	}
	dir, path := stockDir(t)
	srv := startServe(t, nil, "--vocab", fixture, "--vocab", fitmentFixture, "--vocab", dir, "--addr", "127.0.0.1:0")
	base := "http://127.0.0.1:" + srv.port
	get := func(target string) []byte {
		t.Helper()
		resp, err := client.Get(base + target)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("GET %s: %d %s, %v", target, resp.StatusCode, body, err)
		}
		return body
	}
	// yard is yard-stock's entry in /v1/info.
	type entry struct {
		Name, Version string
		Rows          int
		AsOf          string `json:"as_of"`
		Reload        *contract.StockReload
	}
	yard := func() entry {
		t.Helper()
		var info struct{ Vocabularies []entry }
		if err := json.Unmarshal(get("/v1/info"), &info); err != nil {
			t.Fatal(err)
		}
		for _, v := range info.Vocabularies {
			if v.Name == "yard-stock" {
				return v
			}
		}
		t.Fatal("/v1/info lists no yard-stock")
		return entry{}
	}
	// until polls /v1/info for yard-stock's reload to come to outcome.
	until := func(outcome string) entry {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
			if e := yard(); e.Reload != nil && e.Reload.Outcome == outcome {
				return e
			} else if time.Now().After(deadline) {
				t.Fatalf("yard-stock's reload never came to %s: %+v, reload %+v", outcome, e, e.Reload)
			}
		}
	}
	const fit = "/v1/fit?from.fitment.type=brake-rotor-front&from.fitment.number=BR-2001&stock=yard"
	ids := func() string {
		t.Helper()
		var f struct {
			Yard struct{ Rows []struct{ ID string } }
		}
		if err := json.Unmarshal(get(fit), &f); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range f.Yard.Rows {
			out = append(out, r.ID)
		}
		return strings.Join(out, " ")
	}

	if e := yard(); e.Reload != nil || e.Version != "2026.11.01" || e.Rows != 4 || ids() != "Y-1 Y-2 Y-3" {
		t.Fatalf("as loaded: %+v, reload %+v, yard %s", e, e.Reload, ids())
	}
	start := time.Now().UTC().Truncate(time.Second)
	replace(t, path, yardFile("12", "D-1", "D-2")...)
	e := until(contract.ReloadSwapped)
	if e.Version != "12" || e.Rows != 2 || e.AsOf != "2026-12-01T06:30:00Z" || e.Reload.Reason != "" || e.Reload.At.Before(start) || e.Reload.At.After(time.Now()) {
		t.Errorf("/v1/info after the file was replaced: %+v, reload %+v", e, e.Reload)
	}
	if got := ids(); got != "D-1 D-2" {
		t.Errorf("/v1/fit after the file was replaced: %s; want D-1 D-2", got)
	}

	// A faulting file, read at once on SIGHUP.
	replace(t, path, append(yardFile("11", "F-1"), `{"id":"F-1","location":"south","vin":"1D7RV1GT5AS123456"}`)...)
	if err := srv.cmd.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	e = until(contract.ReloadRefused)
	if want := path + `:3: /id: duplicate id "F-1": line 2 has it too`; e.Version != "12" || e.Rows != 2 || e.Reload.Reason != want {
		t.Errorf("/v1/info after a faulting file: %+v, reload %+v; want version 12 kept and reason %s", e, e.Reload, want)
	}
	if got := ids(); got != "D-1 D-2" {
		t.Errorf("/v1/fit after a faulting file: %s; want D-1 D-2 still", got)
	}

	if err := srv.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	<-srv.done
	if err := srv.cmd.Wait(); err != nil {
		t.Errorf("serve after SIGINT: %v; want exit 0", err)
	}
	quoted := regexp.QuoteMeta(path)
	want := regexp.MustCompile(`^nitrovin: reloaded yard-stock from ` + quoted + `: version 12, 2 rows, as of 2026-12-01T06:30:00Z, 0 drift findings, in [0-9.]+[µm]?s
(nitrovin: refused yard-stock read again from ` + quoted + `, still serving version 12, 2 rows, as of 2026-12-01T06:30:00Z: ` + quoted + `:3: /id: duplicate id "F-1": line 2 has it too
)+$`)
	if got := startScores.ReplaceAllString(srv.stderr.String(), ""); !want.MatchString(got) {
		t.Errorf("serve's stderr after its first line and its start-up scores:\n%s\nwant\n%s", got, want)
	}
}
