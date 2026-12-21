package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
)

// streamServer is the API on d, over HTTP, its log in logs.
func streamServer(t *testing.T, d decodeService) (url string, logs *bytes.Buffer) {
	t.Helper()
	logs = &bytes.Buffer{}
	a, err := newAPI(d, log.New(logs, "", 0), io.Discard, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)
	return srv.URL, logs
}

// streamBatch is a batch of n requests for the corpus's first VINs in
// turn, every third full, every fifth in the nitrovin shape, at one
// clock, and its body.
func streamBatch(t *testing.T, n int) ([]contract.Request, string) {
	t.Helper()
	vins := []string{"1HGCM82633A004352", "1FTFW1ET9DFC10312", "5YJ3E1EA2JF000316", "1G1ZD5STXJF123456", "1D7RV1GT5AS123456", "JH4KA7561PC008269"}
	reqs := make([]contract.Request, n)
	var body strings.Builder
	body.WriteByte('[')
	for i := range reqs {
		if i > 0 {
			body.WriteByte(',')
		}
		r := contract.Request{VIN: vins[i%len(vins)], Full: i%3 == 0, Now: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
		item := `{"vin":"` + r.VIN + `","now":"2026-12-01T00:00:00Z","full":` + strconv.FormatBool(r.Full)
		if i%5 == 0 {
			r.Shape = contract.ShapeNitrovin
			item += `,"shape":"nitrovin"`
		}
		body.WriteString(item + "}")
		reqs[i] = r
	}
	body.WriteByte(']')
	return reqs, body.String()
}

// streamService is the embedded data, no files loaded beside it.
func streamService(t *testing.T) loaded {
	t.Helper()
	d, err := nitrovin.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nitrovin.NewTranslator(d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	return loaded{d, tr}
}

// TestDecodeStreamBytes (#465): POST /v1/decode's streamed answer is the
// bytes json.Marshal of the whole []Decode writes, for a batch of plain
// and full decodes in both shapes. One over decodeFlush is chunked,
// without Content-Length; one within it is sent whole, with it.
func TestDecodeStreamBytes(t *testing.T) {
	d := streamService(t)
	url, _ := streamServer(t, d)
	for _, n := range []int{1, 2, 300} {
		reqs, body := streamBatch(t, n)
		decs, err := d.DecodeBatch(reqs)
		if err != nil {
			t.Fatal(err)
		}
		want, err := json.Marshal(decs)
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, '\n')
		res, err := http.Post(url+"/v1/decode", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatalf("%d decodes: %v", n, err)
		}
		if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%d decodes: %d %s; want 200 application/json", n, res.StatusCode, res.Header.Get("Content-Type"))
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%d decodes: %d bytes differ from json.Marshal's %d", n, len(got), len(want))
		}
		if len(want) <= decodeFlush {
			if res.ContentLength != int64(len(want)) {
				t.Errorf("%d decodes, %d bytes: Content-Length %d; want it", n, len(want), res.ContentLength)
			}
		} else if res.ContentLength != -1 || len(res.TransferEncoding) == 0 || res.TransferEncoding[0] != "chunked" {
			t.Errorf("%d decodes, %d bytes: Content-Length %d, Transfer-Encoding %v; want chunked", n, len(want), res.ContentLength, res.TransferEncoding)
		}
	}
}

// faultAfter decodes as d does, and then, at request at, fails as a
// fault in nitrovin would: an error, or a panic.
type faultAfter struct {
	loaded
	at    int
	panic bool
}

func (f faultAfter) DecodeEach(ctx context.Context, reqs []contract.Request, each func(int, contract.Decode) error) error {
	return f.Decoder.DecodeEach(ctx, reqs, func(i int, dec contract.Decode) error {
		if i == f.at {
			if f.panic {
				panic("injected fault")
			}
			return errors.New("injected fault")
		}
		return each(i, dec)
	})
}

// TestDecodeStreamFault (#465): a fault before the answer's first bytes
// are sent is a 500 #internal; one after them cuts the connection, so the
// client reads a 200 whose body ends short and does not parse, never one
// that does. Either way the fault is logged.
func TestDecodeStreamFault(t *testing.T) {
	d := streamService(t)
	_, body := streamBatch(t, 300)
	for _, c := range []struct {
		name  string
		at    int
		panic bool
		cut   bool
	}{
		{"an error first", 0, false, false},
		{"a panic first", 1, true, false},
		{"an error later", 200, false, true},
		{"a panic later", 200, true, true},
	} {
		url, logs := streamServer(t, faultAfter{d, c.at, c.panic})
		res, err := http.Post(url+"/v1/decode", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got, err := io.ReadAll(res.Body)
		res.Body.Close()
		if !c.cut {
			var p contract.Problem
			if res.StatusCode != http.StatusInternalServerError || err != nil || json.Unmarshal(got, &p) != nil || p.Type != contract.Internal {
				t.Errorf("%s: %d, %v, %.200s; want a 500 #internal problem", c.name, res.StatusCode, err, got)
			}
		} else {
			if res.StatusCode != http.StatusOK || err == nil || json.Valid(got) {
				t.Errorf("%s: %d, read error %v, %d bytes, JSON %t; want a 200 cut short, not JSON", c.name, res.StatusCode, err, len(got), json.Valid(got))
			}
			if !bytes.HasPrefix(got, []byte(`[{"vin":`)) {
				t.Errorf("%s: the body opens %.40q; want the first decodes", c.name, got)
			}
		}
		if !strings.Contains(logs.String(), "injected fault") {
			t.Errorf("%s: the log %q does not name the fault", c.name, logs.String())
		}
	}
}

// endAfter decodes as d does, and ends the request's context at request
// at, as a client hanging up mid-answer does.
type endAfter struct {
	loaded
	at     int
	cancel context.CancelFunc
}

func (e endAfter) DecodeEach(ctx context.Context, reqs []contract.Request, each func(int, contract.Decode) error) error {
	return e.Decoder.DecodeEach(ctx, reqs, func(i int, dec contract.Decode) error {
		if i == e.at {
			e.cancel()
			return ctx.Err()
		}
		return each(i, dec)
	})
}

// TestDecodeStreamClientGone (#465): a request whose context ends after
// its answer's first bytes are sent is cut (http.ErrAbortHandler), never
// ended as if whole; one whose context ends before is answered nothing.
func TestDecodeStreamClientGone(t *testing.T) {
	d := streamService(t)
	reqs, _ := streamBatch(t, 300)
	for _, c := range []struct {
		at  int
		cut bool
	}{{0, false}, {200, true}} {
		ctx, cancel := context.WithCancel(t.Context())
		a, err := newAPI(endAfter{d, c.at, cancel}, log.New(io.Discard, "", 0), io.Discard, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		v := func() (v any) {
			defer func() { v = recover() }()
			a.decodeStream(ctx, w, reqs)
			return nil
		}()
		if c.cut && v != http.ErrAbortHandler {
			t.Errorf("ended at %d: %v; want the answer cut with http.ErrAbortHandler", c.at, v)
		}
		if !c.cut && (v != nil || w.Body.Len() != 0) {
			t.Errorf("ended at %d: %v, %d bytes; want nothing answered", c.at, v, w.Body.Len())
		}
	}
}
