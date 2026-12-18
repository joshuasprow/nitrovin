package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// Acceptance in the browser (#428): a visitor's inventory is scored here
// by the same code as on the server, and only its VINs travel, to the
// server's /v1/decode. Stock files do not load here (#456): stock is read
// on a server.

// batchItem is one item of a POST /v1/decode the browser sends: a VIN,
// every item of its decode asked for, at now when it is given.
type batchItem struct {
	VIN  string `json:"vin"`
	Full bool   `json:"full"`
	Now  string `json:"now,omitempty"`
}

// decodeBatch is vins' decodes by the server at now (zero: the server's
// clock), one POST /v1/decode, in order; name is what they are of, for
// the error's words.
func (l *Library) decodeBatch(name string, vins []string, now time.Time) ([]contract.VINDecode, error) {
	items := make([]batchItem, len(vins))
	for i, vin := range vins {
		items[i] = batchItem{VIN: vin, Full: true}
		if !now.IsZero() {
			items[i].Now = now.UTC().Format(time.RFC3339)
		}
	}
	body, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	status, answer, err := l.remote.Post("/v1/decode", body)
	if err != nil {
		return nil, &pageError{Status: http.StatusServiceUnavailable, Message: "Decoding the VINs of " + name +
			" needs this nitrovin's server, which could not be reached: this browser may be offline. Nothing was loaded; try again once it is reachable."}
	}
	if status != http.StatusOK {
		var p contract.Problem
		_ = json.Unmarshal(answer, &p)
		return nil, &pageError{Status: http.StatusBadGateway, Message: fmt.Sprintf("The server answered HTTP %d to decoding the VINs of %s: %s", status, name, p.Detail)}
	}
	var decs []serverDecode
	if err := json.Unmarshal(answer, &decs); err != nil || len(decs) != len(vins) {
		return nil, fmt.Errorf("reading the server's decodes of the VINs of %s: %d of %d (%v)", name, len(decs), len(vins), err)
	}
	out := make([]contract.VINDecode, len(decs))
	for i, d := range decs {
		if d.DataMonth != l.month.Name() {
			return nil, l.monthChanged(d.DataMonth)
		}
		out[i] = d.vinDecode()
	}
	return out, nil
}

// Acceptance answers as /v1/acceptance does (#428), scored here by the
// same code as on the server, from the profiles, vocabularies and stock
// files the browser holds: a visitor's rows never leave the browser.
// Only their VINs travel, to the server's /v1/decode, one request for
// each page of rows (at most contract.MaxBatch VINs); it refuses in words
// when the server cannot be reached.
func (l *Library) Acceptance(ctx context.Context, req contract.AcceptanceRequest) (contract.Acceptance, error) {
	f := l.fitter(l.state.Load())
	f.Decode = func(vin string, year contract.Null[int32], now time.Time) (contract.VINDecode, error) {
		d, _, err := l.decode(vin, year, now)
		return d, err
	}
	f.DecodeBatch = func(vins []string, now time.Time) ([]contract.VINDecode, error) {
		return l.decodeBatch("the inventory", vins, now)
	}
	return f.Acceptance(ctx, req)
}

// storedIndex is f's index to store; nil for a profile, which has none
// (vocab.WriteIndex): its text is read again at each start.
func storedIndex(f *vocab.File) ([]byte, error) {
	if f.Kind == vocab.KindProfile {
		return nil, nil
	}
	var idx bytes.Buffer
	if err := vocab.WriteIndex(&idx, f); err != nil {
		return nil, err
	}
	return idx.Bytes(), nil
}
