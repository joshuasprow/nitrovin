// Package nitrovin decodes VINs the way NHTSA's vPIC does, against one month
// of its data: the Go module's entry point, and the one every surface (CLI,
// HTTP, stdio, MCP, C library) decodes through.
//
//	d, err := nitrovin.Embedded() // or nitrovin.Open("nitrovin-2026_09.artifact")
//	req, err := contract.ParseRequest([]byte(`{"vin": "1HGCM82633A004352"}`))
//	dec, err := d.Decode(req)
//	out, err := json.Marshal(dec) // a Decode of docs/api/decode.schema.json
//
// The wire types, request parsing and layouts are package contract's.
// The embedded data is the month this module's go.mod pins
// github.com/joshuasprow/nitrovin-data to; only a binary that calls Embedded
// links it, about 61 MB.
package nitrovin

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/joshuasprow/nitrovin-data/pkg/artifact"
	"github.com/joshuasprow/nitrovin-data/pkg/embedded"
	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/decoder"
)

// modulePath is this module's path, as build info records it.
const modulePath = "github.com/joshuasprow/nitrovin"

// Decoder decodes VINs against one loaded artifact. It is safe for
// concurrent use; two Decoders may hold two data months in one process.
type Decoder struct {
	info   contract.Info
	engine *decoder.Engine
	// artifact is the data, and month the vocab.Month on it a Translator
	// measures drift against, shared by every Translator.
	artifact *artifact.Artifact
	month    *month
}

// Embedded loads the artifact built into the binary, nitrovin-data's
// pkg/embedded: the data every surface but the C library decodes against
// when given no --data. Info's DataSource is contract.DataSourceEmbedded.
func Embedded() (*Decoder, error) {
	return Load(embedded.Artifact(), contract.DataSourceEmbedded)
}

// Open loads the artifact at path, as --data and NITROVIN_DATA do. Info's
// DataSource is its absolute path.
func Open(path string) (*Decoder, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	return Load(data, abs)
}

// Load decodes against artifact bytes data, which it keeps and never
// modifies. source is Info's DataSource: contract.DataSourceEmbedded, or the
// absolute path data was read from.
func Load(data []byte, source string) (*Decoder, error) {
	a, err := artifact.Open(data)
	if err != nil {
		return nil, err
	}
	info, err := contract.NewInfo(a, source, Version())
	if err != nil {
		return nil, err
	}
	return &Decoder{info: info, engine: decoder.NewEngine(a), artifact: a, month: newMonth(a, info.Elements)}, nil
}

// Info describes the decoder's build and data, GET /v1/info.
func (d *Decoder) Info() contract.Info { return d.info }

// Decode decodes one request. When req.Now is zero it reads the wall clock
// once; the engine never reads it. The error is a *contract.Problem: an
// InvalidRequest for a request Validate refuses, an Internal for a fault in
// nitrovin. A VIN is never an error; what is wrong with it is in the
// decode's error codes.
func (d *Decoder) Decode(req contract.Request) (contract.Decode, error) {
	if req.Now.IsZero() {
		req.Now = time.Now()
	}
	return d.decode(req)
}

// DecodeBatch decodes requests in order, reading the wall clock once for
// every request whose Now is zero, as the contract fixes for one HTTP
// request. It checks every request before it decodes any, so a refusal
// of any request comes before a fault of an earlier one; either is a
// *contract.Problem whose pointer names the request ("/3/vin"), and the
// first stops it.
func (d *Decoder) DecodeBatch(reqs []contract.Request) ([]contract.Decode, error) {
	return d.DecodeBatchContext(context.Background(), reqs)
}

// batchCheck is how many requests DecodeEach decodes between looks at
// its context.
const batchCheck = 64

// DecodeBatchContext is DecodeBatch, given up with ctx's error once ctx
// is done: a batch whose client hung up stops holding memory and CPU.
func (d *Decoder) DecodeBatchContext(ctx context.Context, reqs []contract.Request) ([]contract.Decode, error) {
	out := make([]contract.Decode, 0, len(reqs))
	err := d.DecodeEach(ctx, reqs, func(_ int, dec contract.Decode) error {
		out = append(out, dec)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DecodeEach decodes requests in order as DecodeBatchContext does, but
// hands each decode to each as it is made, with its index, instead of
// keeping them: it holds one decode at a time, so an answer can be
// written as it is decoded (#465). It checks every request before it
// decodes any, so a refusal, a *contract.Problem whose pointer names the
// request ("/3/vin"), comes before each is first called. It stops at the
// first fault, with a *contract.Problem whose pointer names the request,
// at ctx's error once ctx is done, which it looks at before every
// batchCheck (64) requests, or at an error each returns, with that error.
func (d *Decoder) DecodeEach(ctx context.Context, reqs []contract.Request, each func(i int, dec contract.Decode) error) error {
	for i := range reqs {
		if err := reqs[i].Validate(); err != nil {
			return atItem(i, err)
		}
	}
	now := time.Now()
	for i, req := range reqs {
		if i%batchCheck == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if req.Now.IsZero() {
			req.Now = now
		}
		dec, err := d.project(req)
		if err != nil {
			return atItem(i, err)
		}
		if err := each(i, dec); err != nil {
			return err
		}
	}
	return nil
}

// atItem is err as a *contract.Problem whose pointer names request i of
// a batch.
func atItem(i int, err error) *contract.Problem {
	p := *contract.AsProblem(err)
	p.Pointer = fmt.Sprintf("/%d%s", i, p.Pointer)
	return &p
}

func (d *Decoder) decode(req contract.Request) (contract.Decode, error) {
	if err := req.Validate(); err != nil {
		return contract.Decode{}, err
	}
	return d.project(req)
}

// project is decode of a request Validate has accepted.
func (d *Decoder) project(req contract.Request) (contract.Decode, error) {
	req.Now = req.Now.UTC().Truncate(time.Second)
	p, err := d.engine.Project(req.VIN, req.ModelYear, req.Now)
	if err != nil {
		return contract.Decode{}, contract.AsProblem(err)
	}
	dec, err := contract.NewDecode(p, req, &d.info)
	if err != nil {
		return contract.Decode{}, contract.AsProblem(err)
	}
	return dec, nil
}

// Version is the decoder version a decode carries: this module's version
// from the build info ("v1.2.0"), or "(devel)" when the build has none.
func Version() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "(devel)"
	}
	v := ""
	if bi.Main.Path == modulePath {
		v = bi.Main.Version
	} else {
		for _, m := range bi.Deps {
			if m.Path == modulePath {
				if m.Replace != nil {
					m = m.Replace
				}
				v = m.Version
				break
			}
		}
	}
	if v == "" {
		return "(devel)"
	}
	return v
}
