package nitrovin

import (
	"context"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
)

// Translate answers one translate request (ADR 0012): from a VIN, a
// vocabulary entry or a spine entry, through exactly one spine, to the
// target vocabularies. A VIN, as from or as context, is decoded with the
// request's model year as its hint; its decode checks qualifiers and gives
// the year. When req.Now is zero it reads the wall clock once. Nothing to
// translate is never an error: the error is a *contract.Problem, an
// InvalidRequest for a request Validate refuses or that names a
// vocabulary, entry field or spine the loaded files lack, an Internal for
// a fault in nitrovin.
func (t *Translator) Translate(req contract.TranslateRequest) (contract.Translation, error) {
	return t.core.Translate(req)
}

// TranslateBatch translates requests in order, reading the wall clock once
// for every request whose Now is zero, as the contract fixes for one HTTP
// request. It stops at the first error, a *contract.Problem whose pointer
// names the request ("/3/to/0").
func (t *Translator) TranslateBatch(reqs []contract.TranslateRequest) ([]contract.Translation, error) {
	return t.core.TranslateBatch(reqs)
}

// List answers one list request (ADR 0012): the catalog without Of, else
// one page of vPIC's makes, a make's models or a model's values for an
// element (ADR 0015, Month's ModelValues), a vocabulary's entries with
// their mappings, a declared spine's entries or an extension set's
// extensions, or the loaded catalog's fitments (ADR 0018). The error is a
// *contract.Problem, an InvalidRequest for an Of nothing loaded has, a
// where field the listing lacks or a vPIC where it refuses, a limit out of
// range or an after it never gave.
func (t *Translator) List(req contract.ListRequest) (contract.List, error) {
	return t.core.List(req)
}

// ListAll is List over the vocabularies, extension sets and spines
// without the server-only rule (#440, contract.Translator.ListAll): what
// the server's own pages read for the names their answers carry. It
// never pages a catalog's lines.
func (t *Translator) ListAll(req contract.ListRequest) (contract.List, error) {
	return t.core.ListAll(req)
}

// Fit answers one fit request (ADR 0018) from the loaded catalog
// (contract.Fitter): from a vehicle, its part types with counts, with a
// part its candidates, with related the vehicles that share its
// fitments; from a fitment key, its vehicles. A VIN is decoded with the
// request's model year as its hint; its decode checks qualifiers and
// gives the year. When req.Now is zero it reads the wall clock once.
// Nothing to fit is never an error, no catalog loaded included: it is a
// status. The error is a *contract.Problem, an InvalidRequest for a
// malformed request, an Internal for a fault in nitrovin. ctx bounds its
// stock lookups: a stock source that has not answered when ctx ends is
// unavailable, and the rest of the answer stands. Every stock list of the
// answer is of the stock files as one ReloadStock left them (ADR 0029).
func (t *Translator) Fit(ctx context.Context, req contract.FitRequest) (contract.Fit, error) {
	return t.fitter().Fit(ctx, req)
}

// Stocked answers one stocked request (ADR 0028): the vehicles the loaded
// yard sources hold most of, each vPIC model once, the most yard rows
// first, each with a VIN of the yard's. No yard, or none that can name a
// vehicle, is never an error: the answer is empty and says what each
// source answered. The error is a *contract.Problem, an InvalidRequest
// for a malformed request. ctx bounds its lookups, as a fit's.
func (t *Translator) Stocked(ctx context.Context, req contract.StockedRequest) (contract.Stocked, error) {
	return t.fitter().Stocked(ctx, req)
}

// Acceptance scores rows against partner profiles (#428): the request's
// own rows and the stock sources it names, each row's verdict for every
// profile, and each profile's scoreboard of parts and list-price dollars
// accepted and dropped, with the drop reasons ranked by dollars. The
// error is a *contract.Problem, an InvalidRequest for a malformed request
// or one naming a profile, stock source or vocabulary nothing loaded has.
// ctx bounds a live source's reads. The stock files are read as one
// ReloadStock left them (ADR 0029).
func (t *Translator) Acceptance(ctx context.Context, req contract.AcceptanceRequest) (contract.Acceptance, error) {
	return t.fitter().Acceptance(ctx, req)
}

// AcceptanceEach is Acceptance scored once, each getting every row's
// result in order (contract.Fitter.AcceptanceEach): what a caller that
// needs every verdict reads instead of paging Acceptance.
func (t *Translator) AcceptanceEach(ctx context.Context, req contract.AcceptanceRequest, each func(contract.AcceptanceRowResult) error) (contract.Acceptance, error) {
	return t.fitter().AcceptanceEach(ctx, req, each)
}

// FitBatch fits requests in order, reading the wall clock once for every
// request whose Now is zero, as the contract fixes for one HTTP request.
// It stops at the first error, a *contract.Problem whose pointer names the
// request ("/3/part"). ctx bounds every fit's stock lookups, as Fit's.
// The whole batch answers from the stock files as one ReloadStock left
// them (ADR 0029).
func (t *Translator) FitBatch(ctx context.Context, reqs []contract.FitRequest) ([]contract.Fit, error) {
	return t.fitter().FitBatch(ctx, reqs)
}

// FitBatchRows is FitBatch with the batch's stock rows once (ADR 0018):
// every stock list's rows are indexes into one table of the batch's
// distinct rows (contract.Fitter.FitBatchRows).
func (t *Translator) FitBatchRows(ctx context.Context, reqs []contract.FitRequest) (contract.FitBatchRows, error) {
	return t.fitter().FitBatchRows(ctx, reqs)
}

// decode is the core's decoder: the engine, answering with the Decoder's
// data month and version.
func (t *Translator) decode(vin string, modelYear contract.Null[int32], now time.Time) (contract.VINDecode, error) {
	p, err := t.d.engine.Project(vin, modelYear, now)
	if err != nil {
		return contract.VINDecode{}, err
	}
	return contract.VINDecode{Projection: p, DataMonth: t.core.DataMonth, DecoderVersion: t.core.DecoderVersion}, nil
}
