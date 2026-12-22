package ui

import (
	"net/http"
	"net/url"
	"strings"
)

// The pages before the landing (#456). Public links to them exist, so
// each still answers: a page whose content the landing holds now moves
// there for good (301), and a form or a page with no counterpart answers
// 410 Gone with a link to the landing. A 404 would read as a typo; a
// 410 says the page was there and went, and its error page links the
// landing.
//
//   - /?from.vin=… (the plate) and /ui/decode: the decoder, which `/` is
//     again (ADR 0034), on the VIN they named; /?from.fitment.number=…
//     (part-number mode), /ui/translate and /vocab: the landing (page.go's
//     oldLink).
//   - /ui/inventory?…: the landing on the same inventory (inventoryMoved),
//     and with no inventory named, the landing's own files.
//   - /ui/vocabularies and /ui/files, the Vocabularies dialog: the
//     landing's own files.
//   - /ui/vocabularies/<name>, a vocabulary's entries: gone. GET
//     /v1/vocabularies/<name> lists a server's file's entries.
//   - /ui/inventory/map, /ui/inventory/remove, /ui/files/remove and
//     /ui/files/catalog, forms and a download of the pages that are gone:
//     gone. worker.js answers these itself, so a link naming a file only
//     the browser holds never reaches the server.

const (
	inventoryPath    = "/ui/inventory"
	vocabulariesPath = "/ui/vocabularies"
	filesPath        = "/ui/files"
	swPath           = "/sw.js"
)

// decodeMovedPath is the oldest decode page's, which moves to the decoder.
const decodeMovedPath = "/ui/decode"

// movedPaths move to the decoder with the VIN they named, or to the
// landing (oldLink), and filesMoved to the landing's own files.
var (
	movedPaths = []string{decodeMovedPath, "/ui/translate", "/vocab"}
	filesMoved = []string{vocabulariesPath, filesPath}
	gonePaths  = []string{inventoryPath + "/map", inventoryPath + "/remove", filesPath + "/remove", filesPath + "/catalog"}
)

// pageRoutes are the routes: the decoder, the landing, its sections and
// forms, and the pages before it (above).
func (h *Handler) pageRoutes() {
	h.routes[homePath] = h.home
	h.routes[landingPath] = h.landingHome
	h.routes[landingRequestPath] = h.landingRequest
	h.routes[lanesPath] = h.lanesSection
	h.routes[searchPath] = h.searchFragment
	h.routes[yardRequestPath] = h.yardRequest
	h.routes[stockRequestPath] = h.stockRequest
	h.routes[vehiclePartsPath] = func(r *http.Request) (view, error) { return h.vehicleParts(r, r.URL.Query(), true) }
	h.routes[ownFilesPath] = h.ownFiles
	h.posts[ownFilesRemovePath] = h.removeFiles
	h.posts[inventoryMapPath] = h.inventoryMap
	h.posts[inventoryRemovePath] = h.inventoryRemove
	for _, p := range movedPaths {
		h.routes[p] = h.moved
	}
	for _, p := range filesMoved {
		h.routes[p] = func(*http.Request) (view, error) {
			return view{location: landingPath + "#" + filesID, status: http.StatusMovedPermanently}, nil
		}
	}
	h.routes[inventoryPath] = h.inventoryMoved
}

// isGone reports whether path is a page that is gone: a form or a
// download of the pages before the landing, or a vocabulary's entries.
func isGone(path string) bool {
	for _, p := range gonePaths {
		if path == p {
			return true
		}
	}
	return strings.HasPrefix(path, vocabulariesPath+"/")
}

// gone is a page that is gone, whatever the method.
func (h *Handler) gone(r *http.Request) *pageError {
	if name, ok := strings.CutPrefix(r.URL.Path, vocabulariesPath+"/"); ok && name != "" {
		return &pageError{Status: http.StatusGone, Words: "This list is no longer a page",
			Message: "Vocabulary entry lists are no longer pages. GET /v1/vocabularies/" + url.PathEscape(name) +
				" lists a file this server loaded; a file loaded in a browser stays there.",
			Back: landingPath, BackLabel: "Go to “" + landingName + "”"}
	}
	return &pageError{Status: http.StatusGone, Words: "This form has moved to Your own files",
		Message: "nitrovin's page loads, maps and removes your own files itself now, in Your own files.",
		Back:    landingPath + "#" + filesID, BackLabel: "Go to Your own files"}
}

// inventoryMoved is GET /ui/inventory: the landing on the inventory it
// named, a stock source's vehicle vocabulary under the landing's name
// for it, else the landing's own files.
func (h *Handler) inventoryMoved(r *http.Request) (view, error) {
	q := url.Values{}
	for k, vs := range r.URL.Query() {
		switch k {
		case "demo", "source", "file", "part_code", "interchange":
			q[k] = vs
		case "vehicle":
			q["vehicle_vocabulary"] = vs
		}
	}
	loc := landingPath + "#" + filesID
	if len(q) > 0 {
		loc = landingPath + "?" + q.Encode()
	}
	return view{location: loc, status: http.StatusMovedPermanently}, nil
}
