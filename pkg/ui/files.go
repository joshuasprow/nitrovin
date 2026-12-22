package ui

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/joshuasprow/nitrovin/pkg/contract"
)

// The landing's own files (#456, ADR 0013): a visitor's inventory CSV
// and the profiles, vocabularies and catalog its partners need, loaded
// into the browser and kept there. The landing draws the section
// (#files): what it is for and where a file goes, and, with a worker on
// the server, the button that starts the browser's translator. files.js
// registers the worker, says what state it is in, and fills the section
// with the worker's panel (GET /ui/landing/files): the loaders, the
// inventories and files this browser keeps, each with Remove, and an
// inventory with Refresh, a newer export picked in its place. A file
// reaches the worker by postMessage, never by a request; the panel and
// its forms are the worker's alone, which the server answers by saying
// so.

const (
	// ownFilesPath is the worker's panel; ownFilesRemovePath the form
	// that removes the browser's files (name, repeated; all).
	ownFilesPath       = "/ui/landing/files"
	ownFilesRemovePath = "/ui/landing/files/remove"
	// filesID is the landing's own files section.
	filesID = "files"
)

// ownFilesView is the landing's own files section as the page draws it:
// the release the worker in control must be of, and whether the browser's
// worker drew the page, which a load then draws again.
type ownFilesView struct {
	Release   string
	InBrowser bool
}

// ownFilesOf is the landing's own files section of the handler, nil
// where no visitor's file can load: a server without the worker's
// module.
func (h *Handler) ownFilesOf(info contract.Info) *ownFilesView {
	if h.worker == nil && h.lib == nil {
		return nil
	}
	return &ownFilesView{Release: Release(info), InBrowser: h.lib != nil}
}

// fileRow is one file of the browser's: its name, what it is, where it
// is linked from, its drift from the data month, and why it is left out
// ("" when it links).
type fileRow struct {
	contract.CatalogEntry
	Drift []contract.DriftCount
	Fault string
	File  StoredFile
}

// What says what the row's file is, in words: "vocabulary of vehicles:
// make, model → vpic", "spine of parts"; "" for a file left out unread.
func (r fileRow) What() string {
	if r.Kind == "" {
		return ""
	}
	s := strings.ReplaceAll(r.Kind, "-", " ")
	if r.Subject != "" {
		s += " of " + r.Subject + "s"
	}
	switch {
	case len(r.Fields) > 0:
		s += ": " + strings.Join(r.Fields, ", ") + " → " + r.Spine
	case r.Spine != "":
		s += " → " + r.Spine
	}
	return s
}

// DriftText is the row's drift counted by kind: "1 make, 2 qualifier".
func (r fileRow) DriftText() string {
	var out []string
	for _, d := range r.Drift {
		out = append(out, strconv.Itoa(d.Count)+" "+d.Kind)
	}
	return strings.Join(out, ", ")
}

// DriftExamples are the row's drift examples, each with its line, and
// how many more of each kind there are.
func (r fileRow) DriftExamples() []string {
	var out []string
	for _, d := range r.Drift {
		for _, e := range d.Examples {
			out = append(out, "line "+strconv.Itoa(e.Line)+": "+e.Detail)
		}
		if more := d.Count - len(d.Examples); more > 0 {
			out = append(out, fmt.Sprintf("and %d more of kind %s", more, d.Kind))
		}
	}
	return out
}

// ownPanel is the worker's panel: the loaders, the offer of EPA's
// vocabulary, the inventories and files this browser keeps, the files
// the server holds, and the release.
type ownPanel struct {
	Inputs inventoryInputs
	Offer  *offerView
	Files  []fileRow
	// Server are the files the server loaded, each its name and kind.
	Server []StoredFile
	// ServerCatalog is the server's catalog, "" for none: while it has
	// one, the browser compiles none.
	ServerCatalog      string
	DataMonth, Release string
}

// offerView is the Offer as the panel shows it: whether the browser holds
// it already, and the version of it the browser holds otherwise, "" for
// none.
type offerView struct {
	*Offer
	Held     bool
	Replaces string
}

// panel is the worker's panel over what this browser holds now.
func (h *Handler) panel() (ownPanel, error) {
	cat, err := h.catalog()
	if err != nil {
		return ownPanel{}, err
	}
	in, err := h.inventoryInputsOf()
	if err != nil {
		return ownPanel{}, err
	}
	p := ownPanel{Inputs: in, Server: h.lib.Server(), ServerCatalog: h.lib.ServerCatalog().Name, DataMonth: h.lib.Month(), Release: Release(h.lib.Info())}
	byName := map[string]contract.CatalogEntry{}
	for _, c := range cat {
		byName[c.Name] = c
	}
	for _, f := range h.lib.Files() {
		r := fileRow{Drift: f.Drift, Fault: f.Fault, File: f}
		if c, ok := byName[f.Name]; ok && f.Fault == "" {
			r.CatalogEntry = c
		} else {
			r.CatalogEntry = contract.CatalogEntry{Name: f.Name, Kind: f.Kind, Version: f.Version}
		}
		p.Files = append(p.Files, r)
	}
	if o := h.offered(); o != nil {
		p.Offer = &offerView{Offer: o}
		for _, f := range h.lib.Files() {
			if f.Name == o.Name {
				p.Offer.Held = f.Blake3 == o.Blake3
				p.Offer.Replaces = f.Version
			}
		}
	}
	return p, nil
}

// ownFiles is GET /ui/landing/files: the worker's panel, which files.js
// puts in the landing's own files section.
func (h *Handler) ownFiles(*http.Request) (view, error) {
	if h.lib == nil {
		return view{}, &pageError{Status: http.StatusNotFound, Message: needsBrowser}
	}
	p, err := h.panel()
	if err != nil {
		return view{}, err
	}
	var b strings.Builder
	if err := tpl.ExecuteTemplate(&b, "own-panel", p); err != nil {
		return view{}, err
	}
	return view{raw: []byte(b.String()), rawType: "text/html; charset=utf-8"}, nil
}

// removeRefused is a remove the Library refused: what was asked, and the
// files that link to it, which Remove all drops too.
type removeRefused struct {
	*removeRefusal
	Back string
}

// All is every file Remove all takes, in words: "parts and listing".
func (r removeRefused) All() string {
	all := append(slices.Clone(r.Names), r.Dependants...)
	if len(all) == 1 {
		return all[0]
	}
	return strings.Join(all[:len(all)-1], ", ") + " and " + all[len(all)-1]
}

// removeFiles is POST /ui/landing/files/remove: the browser's files the
// form names (name, repeated) dropped, their dependants too with
// all=true, then the landing's own files. A refusal is a page of its own,
// naming the dependants and offering to remove all of them.
func (h *Handler) removeFiles(r *http.Request) (view, error) {
	if h.lib == nil {
		return view{}, &pageError{Status: http.StatusNotFound, Message: needsBrowser}
	}
	if err := r.ParseForm(); err != nil {
		return view{}, &pageError{Status: http.StatusBadRequest, Message: "The form could not be read: " + err.Error()}
	}
	err := h.lib.Remove(r.PostForm["name"], r.PostForm.Get("all") == "true")
	if refusal, ok := errors.AsType[*removeRefusal](err); ok {
		return view{title: "Remove " + strings.Join(refusal.Names, ", "), template: "own-refused", data: removeRefused{refusal, landingPath + "#" + filesID}, status: http.StatusConflict}, nil
	}
	if err != nil {
		return view{}, err
	}
	return view{location: landingPath + "#" + filesID, status: http.StatusSeeOther}, nil
}
