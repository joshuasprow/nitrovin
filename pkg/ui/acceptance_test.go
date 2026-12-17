package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// TestLibraryAcceptance: a visitor's rows scored in the browser (#428)
// give the answer a server with the same files gives, byte for byte: the
// same code scores both. The rows never leave the browser: what reaches
// the server is one POST /v1/decode of their distinct VINs, nothing of a
// row but its VIN.
func TestLibraryAcceptance(t *testing.T) {
	d := embedded(t)
	names := []string{"classics", "parts", "fleet", "listing", "profile/marketplace", "profile/receiver", "acceptance/interchange"}
	s := newDecoderServer(t, d)
	l := openWith(t, s, newDisk())
	if _, err := l.Load(pick(t, names...), quiet); err != nil {
		t.Fatal(err)
	}
	var files []*vocab.File
	for _, n := range names {
		f, err := vocab.Read(n+".jsonl", bytes.NewReader(fixtureFile(t, n)))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	server, err := nitrovin.NewTranslator(d, files...)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	const ram = "1D7RV1GT5AS123456"
	req, err := contract.ParseAcceptanceRequest([]byte(`{"rows":[
		{"stock_number":"A1","vin":"` + ram + `","part_code":"Fenders","interchange":"IC-100","price":"129.50","side":"left","oe_number":"OE-1"},
		{"stock_number":"A2","vin":"` + ram + `","part_code":"Fenders","interchange":"IC-900","price":"99999"},
		{"stock_number":"A3","part_code":"Mystery Box","price":12},
		{"stock_number":"A4","vin":"1GCVKREC6EZ123456","part_code":"Brake Parts","interchange":"IC-200","price":"45.00"},
		{"stock_number":"A5","vin":"1GCVKREC6EZ1234","part_code":"Seats","price":"abc"}
	],"vocabularies":{"part_code":"listing","interchange":"interchange"},"limit":3,"now":"2026-12-01"}`))
	if err != nil {
		t.Fatal(err)
	}
	want, err := server.Acceptance(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	s.posts = nil
	got, err := l.Acceptance(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	wb, _ := json.Marshal(want)
	gb, _ := json.Marshal(got)
	if !bytes.Equal(gb, wb) {
		t.Errorf("the browser's acceptance\n%s\nwant the server's\n%s", gb, wb)
	}
	if want.Total != 5 || len(want.Profiles) != 2 {
		t.Errorf("the server scored %d rows against %d profiles; want 5 against 2", want.Total, len(want.Profiles))
	}
	if len(s.posts) != 1 {
		t.Fatalf("the browser posted %d times; want one batch of VINs", len(s.posts))
	}
	var items []map[string]any
	if err := json.Unmarshal(s.posts[0], &items); err != nil || len(items) != 3 {
		t.Fatalf("posted %s; want the three distinct VINs", s.posts[0])
	}
	for _, it := range items {
		for k := range it {
			if k != "vin" && k != "full" && k != "now" {
				t.Errorf("posted %v: a row's %s left the browser", it, k)
			}
		}
	}

	// A page of more VINs than a yard's decode batch is still one POST.
	var many strings.Builder
	many.WriteString(`{"rows":[`)
	for i := range 60 {
		if i > 0 {
			many.WriteByte(',')
		}
		fmt.Fprintf(&many, `{"vin":"1D7RV1GT5AS1%05d","price":"1"}`, i)
	}
	many.WriteString(`],"now":"2026-12-01"}`)
	req, err = contract.ParseAcceptanceRequest([]byte(many.String()))
	if err != nil {
		t.Fatal(err)
	}
	if want, err = server.Acceptance(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	s.posts = nil
	if got, err = l.Acceptance(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	wb, _ = json.Marshal(want)
	gb, _ = json.Marshal(got)
	if !bytes.Equal(gb, wb) || len(s.posts) != 1 {
		t.Errorf("60 distinct VINs: %d POSTs, the server's answer %t; want one POST and the server's answer", len(s.posts), bytes.Equal(gb, wb))
	}
	if json.Unmarshal(s.posts[0], &items) != nil || len(items) != 60 {
		t.Errorf("posted %d VINs; want all 60 in the one POST", len(items))
	}

	// Out of reach, the server's decode fails the request in words.
	s.decodesDown = true
	if _, err := l.Acceptance(context.Background(), req); err == nil {
		t.Error("the server out of reach: an answer; want the request refused")
	}
}
