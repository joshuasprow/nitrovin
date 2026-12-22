//go:build js && wasm

package ui

import (
	"net/http"
	"net/url"
)

// decoder is the decoder page (decoder.go), which the browser's module
// does not draw: a VIN's decode is the server's (ADR 0013), so worker.js
// leaves `/` to the network. Asked all the same, it says so.
func (h *Handler) decoder(*http.Request, url.Values) (view, error) {
	return view{}, errNoDecoder
}
