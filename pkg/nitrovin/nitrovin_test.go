package nitrovin

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
)

// TestVehicleSpecsRepeat (#165): on 3FMTK1R40PR037734 the procedure emits
// Other Battery Info (element 1) twice, from a pattern and from Vehicle
// Specs, which never counts element 1 as held. Both layouts decode it, as
// several values.
func TestVehicleSpecsRepeat(t *testing.T) {
	d := embeddedDecoder(t)
	now := time.Date(2026, 11, 8, 12, 30, 45, 0, time.UTC)
	want := []string{
		"Lithium Ion Phosphate Traction Battery",
		"Lithium iron phosphate battery (LFP) / Standard Range Battery, Rear Primary Drive Unit",
	}
	req := contract.Request{VIN: "3FMTK1R40PR037734", Now: now, Shape: contract.ShapeNitrovin}
	dec, err := d.Decode(req)
	if err != nil {
		t.Fatalf("shape nitrovin: %v", err)
	}
	a := dec.Attributes.(contract.NitrovinAttributes)["Other Battery Info"]
	if a.ElementID != 1 || !slices.Equal(a.Values, want) {
		t.Errorf("shape nitrovin: Other Battery Info %+v, want element 1 values %q", a, want)
	}
	req.Shape = contract.ShapeVPIC
	if dec, err = d.Decode(req); err != nil {
		t.Fatalf("shape vpic: %v", err)
	}
	if got, w := dec.Attributes.(contract.VpicAttributes)["BatteryInfo"], want[0]+", "+want[1]; got != w {
		t.Errorf("shape vpic: BatteryInfo %q, want %q", got, w)
	}
}

// TestDecodeBatchContext (#465): a batch whose context ends is given up
// with the context's error; one whose context lasts answers as
// DecodeBatch does.
func TestDecodeBatchContext(t *testing.T) {
	d := embeddedDecoder(t)
	now := time.Date(2026, 11, 8, 12, 30, 45, 0, time.UTC)
	reqs := make([]contract.Request, 3*batchCheck)
	for i := range reqs {
		reqs[i] = contract.Request{VIN: "1HGCM82633A004352", Now: now}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if decs, err := d.DecodeBatchContext(ctx, reqs); !errors.Is(err, context.Canceled) || decs != nil {
		t.Errorf("cancelled: %d decodes, %v; want none, context.Canceled", len(decs), err)
	}
	got, err := d.DecodeBatchContext(t.Context(), reqs)
	if err != nil {
		t.Fatal(err)
	}
	want, err := d.DecodeBatch(reqs)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Error("DecodeBatchContext answers otherwise than DecodeBatch")
	}
}

// TestDecodeEach (#465): a batch with an invalid request anywhere is
// refused, its pointer naming it, before any decode is handed over; a
// valid one hands over every decode in order, as DecodeBatch answers
// them; and an error each returns stops it with that error.
func TestDecodeEach(t *testing.T) {
	d := embeddedDecoder(t)
	now := time.Date(2026, 11, 8, 12, 30, 45, 0, time.UTC)
	reqs := []contract.Request{{VIN: "1HGCM82633A004352", Now: now}, {VIN: "5YJ3E1EA2JF000316", Full: true}, {VIN: "1HGCM82633A004352", Shape: contract.ShapeNitrovin}}
	bad := append(slices.Clone(reqs), contract.Request{VIN: ""})
	handed := 0
	err := d.DecodeEach(t.Context(), bad, func(int, contract.Decode) error { handed++; return nil })
	if p := contract.AsProblem(err); p.Type != contract.InvalidRequest || p.Pointer != "/3/vin" || handed != 0 {
		t.Errorf("an invalid last request: %v at %q after %d decodes; want #invalid-request at /3/vin before any", err, p.Pointer, handed)
	}
	var got []contract.Decode
	if err := d.DecodeEach(t.Context(), reqs, func(i int, dec contract.Decode) error {
		if i != len(got) {
			t.Errorf("decode %d handed over as %d", len(got), i)
		}
		got = append(got, dec)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want, err := d.DecodeBatch(reqs)
	if err != nil {
		t.Fatal(err)
	}
	// The clock is read once for the requests without one, each call.
	for i := range want {
		if reqs[i].Now.IsZero() {
			got[i].Now, want[i].Now = time.Time{}, time.Time{}
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Error("DecodeEach hands over otherwise than DecodeBatch answers")
	}
	stop := errors.New("stop")
	handed = 0
	if err := d.DecodeEach(t.Context(), reqs, func(int, contract.Decode) error { handed++; return stop }); err != stop || handed != 1 {
		t.Errorf("each failing: %v after %d decodes; want its error after 1", err, handed)
	}
}
