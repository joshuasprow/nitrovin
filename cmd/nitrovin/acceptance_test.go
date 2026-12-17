package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// TestAcceptanceCommand: `nitrovin acceptance` scores a CSV whose header
// names the row fields, beside --stock sources, and with - one request
// object from stdin; each prints exactly the Go module's answer, so the
// CLI's scoreboard is /v1's and MCP's (TestServeContract,
// TestMCPVocabSession). A column outside the row fields, no rows, flags
// beside -, or a profile nothing loaded is refused with exit 2 and
// nothing on stdout.
func TestAcceptanceCommand(t *testing.T) {
	fixtureData(t)
	d, err := nitrovin.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	dirs := []string{fixture, fitmentFixture, stockFixture, orderStockFixture, profileFixture, acceptanceFixture}
	files, err := vocab.Open(dirs...)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nitrovin.NewTranslator(d, files...)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	var vocabArgs []string
	for _, dir := range dirs {
		vocabArgs = append(vocabArgs, "--vocab", dir)
	}
	run := func(stdin string, args ...string) result {
		t.Helper()
		return cli(t, nil, stdin, append(append(vocabArgs, "acceptance"), args...)...)
	}
	write := func(name, text string) string {
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	csv := write("rows.csv", "\ufeffstock_number,vin,part_code,interchange,price,side\n"+
		"A1,1D7RV1GT5AS123456,Fenders,IC-100,129.50,left\n"+
		"A2,,Mystery Box,, 12 ,\n"+
		"A3,1GCVKREC6EZ123456,Brake Parts,IC-200,45.00,,extra\n")
	want, err := tr.Acceptance(context.Background(), contract.AcceptanceRequest{
		Rows: []contract.AcceptanceRow{
			{Fields: map[string]string{"stock_number": "A1", "vin": "1D7RV1GT5AS123456", "part_code": "Fenders", "interchange": "IC-100", "price": "129.50", "side": "left"}},
			{Fields: map[string]string{"stock_number": "A2", "part_code": "Mystery Box", "price": "12"}},
			{Fields: map[string]string{"stock_number": "A3", "vin": "1GCVKREC6EZ123456", "part_code": "Brake Parts", "interchange": "IC-200", "price": "45.00"},
				Problems: []contract.AcceptanceProblem{{Detail: "the line has 7 cells; the header names 6 columns"}}},
		},
		Stock:        []string{"yard-order"},
		Profiles:     []string{"marketplace"},
		Vocabularies: map[string]string{"part_code": "listing", "interchange": "interchange"},
		Limit:        contract.Value[int32](2),
		Now:          mustNow(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, _ := json.Marshal(want)
	r := run("", "--profile", "marketplace", "--stock", "yard-order", "--part-code-vocabulary", "listing", "--interchange-vocabulary", "interchange", "--limit", "2", "--now", now, csv)
	if r.exit != 0 || r.stderr != "" || r.stdout != string(wantJSON)+"\n" {
		t.Errorf("a CSV: exit %d, stderr %q\nstdout %s\nwant   %s", r.exit, r.stderr, r.stdout, wantJSON)
	}

	req := `{"rows":[{"interchange":"IC-900","price":"99999"}],"stock":["shelf-stock"],"vocabularies":{"interchange":"interchange"},"now":"` + now + `"}`
	parsed, err := contract.ParseAcceptanceRequest([]byte(req))
	if err != nil {
		t.Fatal(err)
	}
	want, err = tr.Acceptance(context.Background(), parsed)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, _ = json.Marshal(want)
	if r := run(req, "-"); r.exit != 0 || r.stdout != string(wantJSON)+"\n" {
		t.Errorf("a request on stdin: exit %d, stderr %q, stdout %.300s", r.exit, r.stderr, r.stdout)
	}

	for _, c := range []struct {
		name, stdin string
		args        []string
		detail      string
	}{
		{"unknown column", "", []string{write("bad.csv", "stock_number,color\nA1,red\n")}, `column 2 is "color"`},
		{"no rows", "", nil, "acceptance needs rows"},
		{"flags beside -", "{}", []string{"--profile", "receiver", "-"}, "reads the whole request from stdin"},
	} {
		r := run(c.stdin, c.args...)
		if r.exit != 2 || r.stdout != "" || !strings.Contains(r.stderr, c.detail) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want exit 2 and %q", c.name, r.exit, r.stdout, r.stderr, c.detail)
		}
	}
	r = run("", "--profile", "nobody", csv)
	if p := problem(t, r); r.exit != 2 || r.stdout != "" || p.Pointer != "/profiles/0" {
		t.Errorf("an unknown profile: exit %d, stdout %q, problem %+v; want exit 2 and a refusal at /profiles/0", r.exit, r.stdout, p)
	}
}

// mustNow is the tests' clock, now.
func mustNow(t *testing.T) time.Time {
	t.Helper()
	c, err := contract.ParseNow(now)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
