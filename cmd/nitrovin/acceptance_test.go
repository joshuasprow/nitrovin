package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
	"github.com/modelcontextprotocol/go-sdk/mcp"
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
		{"too many rows", "", []string{write("big.csv", "price\n"+strings.Repeat("1\n", contract.MaxAcceptanceRows+1))}, "more than 100000 rows"},
	} {
		r := run(c.stdin, c.args...)
		if r.exit != 2 || r.stdout != "" || !strings.Contains(r.stderr, c.detail) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want exit 2 and %q", c.name, r.exit, r.stdout, r.stderr, c.detail)
		}
	}
	// A row names its vehicle without a VIN (#452): a column of it, read
	// through --vehicle-vocabulary, scores as the request object does.
	vehicles := write("vehicles.csv", "vin,vehicle,year,part_code,interchange,price,side\n"+
		"1D7RV1GT5AS123456,,,Fenders,IC-100,129.50,left\n"+
		",make=DODGE&model=RAM+1500,2010,Fenders,IC-100,129.50,left\n"+
		",make=DODGE&model=RAM+1500,,Fenders,,129.50,left\n"+
		",make=FORD&model=MODEL+T,,Fenders,,129.50,\n")
	parsed, err = contract.ParseAcceptanceRequest([]byte(vehicleRequest()))
	if err != nil {
		t.Fatal(err)
	}
	want, err = tr.Acceptance(context.Background(), parsed)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, _ = json.Marshal(want)
	r = run("", "--part-code-vocabulary", "listing", "--interchange-vocabulary", "interchange", "--vehicle-vocabulary", "yard-vehicles", "--now", now, vehicles)
	var byCLI contract.Acceptance
	if r.exit != 0 || r.stdout != string(wantJSON)+"\n" || json.Unmarshal([]byte(r.stdout), &byCLI) != nil {
		t.Errorf("rows naming their vehicle: exit %d, stderr %q\nstdout %s\nwant   %s", r.exit, r.stderr, r.stdout, wantJSON)
	} else {
		checkVehicleRows(t, "the CLI", byCLI)
	}

	r = run("", "--profile", "nobody", csv)
	if p := problem(t, r); r.exit != 2 || r.stdout != "" || p.Pointer != "/profiles/0" {
		t.Errorf("an unknown profile: exit %d, stdout %q, problem %+v; want exit 2 and a refusal at /profiles/0", r.exit, r.stdout, p)
	}
}

// vehicleRequest is an acceptance request whose rows name a 2010 Ram by
// its VIN, by its make, model and year in the fixture's yard-vehicles, by
// its make and model alone, and a vehicle yard-vehicles lacks (#452).
// Every surface answers it as the Go module does: /v1
// (TestServeContract), stdio (TestStdioOps), MCP (TestMCPVocabSession),
// the CLI (TestAcceptanceCommand) and the C library
// (cmd/libnitrovin/testdata/vocab-requests.jsonl).
func vehicleRequest() string {
	return `{"rows":[` +
		`{"vin":"1D7RV1GT5AS123456","part_code":"Fenders","interchange":"IC-100","price":"129.50","side":"left"},` +
		`{"vehicle":"make=DODGE&model=RAM+1500","year":2010,"part_code":"Fenders","interchange":"IC-100","price":"129.50","side":"left"},` +
		`{"vehicle":"make=DODGE&model=RAM+1500","part_code":"Fenders","price":"129.50","side":"left"},` +
		`{"vehicle":"make=FORD&model=MODEL+T","part_code":"Fenders","price":"129.50"}],` +
		`"vocabularies":{"part_code":"listing","interchange":"interchange","vehicle":"yard-vehicles"},"now":"` + now + `"}`
}

// checkVehicleRows holds a surface's answer to vehicleRequest to #452's
// done-when: the row with only its vehicle and year reaches what the VIN
// does and scores as it does for every profile; without its year it
// reaches every year the entry maps to, the Ram's 2013 move to its own
// make among them; and a vehicle yard-vehicles lacks is the row's
// problem.
func checkVehicleRows(t *testing.T, surface string, a contract.Acceptance) {
	t.Helper()
	if len(a.Rows) != 4 {
		t.Fatalf("%s: %d rows; want vehicleRequest's 4", surface, len(a.Rows))
	}
	for i := range a.Profiles {
		vin, byVehicle := a.Rows[0].Verdicts[i], a.Rows[1].Verdicts[i]
		v0, _ := json.Marshal(vin)
		v1, _ := json.Marshal(byVehicle)
		if string(v0) != string(v1) {
			t.Errorf("%s, %s: the vehicle and year %s; want what the VIN does, %s", surface, a.Profiles[i].Name, v1, v0)
		}
	}
	if got, _ := json.Marshal(a.Rows[2].Verdicts[0].Vehicle); !strings.Contains(string(got), `{"make":"Ram","model":"Other"}`) || !strings.Contains(string(got), `{"make":"Dodge","model":"Ram 1500"}`) {
		t.Errorf("%s: the vehicle without its year reaches %s; want every year it maps to, Dodge's and Ram's", surface, got)
	}
	if p := a.Rows[3].Problems; len(p) != 1 || p[0].Pointer != "/vehicle" {
		t.Errorf("%s: a vehicle yard-vehicles lacks: problems %+v; want one at /vehicle", surface, p)
	}
}

// demoYardColumns map the Demo Yard's columns onto the row fields, as
// docs/vocabularies.md's seed section and the page's column map do: Make
// and Model each a field of demo-yard-vehicles' entries, which join as
// the row's vehicle. The others map to none.
var demoYardColumns = map[string]string{
	"Stock #": "stock_number", "VIN": "vin", "Year": "year", "Make": "vehicle.make", "Model": "vehicle.model",
	"Part Code": "part_code", "Interchange": "interchange", "OE #": "oe_number", "Grade": "grade", "Price": "price",
	"Location": "location", "Side": "side",
}

// demoYardCSV is the Demo Yard (pkg/ui/demo/seed/demo-yard.csv) with its
// columns mapped onto the row fields, Make and Model joined as one
// vehicle column, and the others dropped: the CSV `nitrovin acceptance`
// takes.
func demoYardCSV(t *testing.T) string {
	t.Helper()
	f, err := os.Open(filepath.Join(seedDir, "demo-yard.csv"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	lines, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var keep []int
	header := []string{"vehicle"}
	vehicle := map[string]int{}
	for i, h := range lines[0] {
		field, ok := demoYardColumns[h]
		if k, of := strings.CutPrefix(field, "vehicle."); of {
			vehicle[k] = i
		} else if ok {
			keep, header = append(keep, i), append(header, field)
		}
	}
	if len(keep)+len(vehicle) != len(demoYardColumns) {
		t.Fatalf("the Demo Yard's header %q lacks a mapped column", lines[0])
	}
	var b strings.Builder
	w := csv.NewWriter(&b)
	_ = w.Write(header)
	for _, line := range lines[1:] {
		cells := []string{contract.AcceptanceVehicleText([]string{"make", "model"}, map[string]string{"make": line[vehicle["make"]], "model": line[vehicle["model"]]})}
		for _, i := range keep {
			cells = append(cells, line[i])
		}
		_ = w.Write(cells)
	}
	w.Flush()
	return b.String()
}

// demoYardRequest is the Demo Yard's rows, from the CSV at rows
// (demoYardCSV), as one /v1/acceptance request object, read through the
// seed's vocabularies, every row listed.
func demoYardRequest(t *testing.T, rows string) *strings.Builder {
	t.Helper()
	parsed, err := readRowsCSV(rows)
	if err != nil {
		t.Fatal(err)
	}
	var req strings.Builder
	req.WriteString(`{"rows":[`)
	for i, row := range parsed {
		if i > 0 {
			req.WriteByte(',')
		}
		b, _ := json.Marshal(row.Fields)
		req.Write(b)
	}
	req.WriteString(`],"vocabularies":{"part_code":"demo-yard-codes","interchange":"demo-interchange-parts","vehicle":"demo-yard-vehicles"},"limit":0,"now":"` + now + `"}`)
	if req.Len() > contract.MaxBody {
		t.Fatalf("the Demo Yard's request is %d bytes, over /v1's %d", req.Len(), contract.MaxBody)
	}
	return &req
}

// TestDemoYardAcceptance scores the seed's Demo Yard against its three
// profiles (#428's done-when): /v1, MCP and the CLI give the same
// scoreboard, every dropped row has a reason, the primary reasons'
// dollars add up to the dropped total, each profile drops parts for four
// reasons or more (#431), and every profile drops the placeholder price
// 99999 for $0, never its value.
func TestDemoYardAcceptance(t *testing.T) {
	fixtureData(t)
	d, err := nitrovin.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	files, err := vocab.Open(demoDir, seedDir)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nitrovin.NewTranslator(d, files...)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	svc := loaded{d, tr}
	rows := filepath.Join(t.TempDir(), "demo-yard.csv")
	if err := os.WriteFile(rows, []byte(demoYardCSV(t)), 0o644); err != nil {
		t.Fatal(err)
	}

	// The CLI's scoreboard: the reference.
	r := cli(t, nil, "", "--vocab", demoDir, "--vocab", seedDir, "acceptance",
		"--part-code-vocabulary", "demo-yard-codes", "--interchange-vocabulary", "demo-interchange-parts", "--vehicle-vocabulary", "demo-yard-vehicles", "--limit", "0", "--now", now, rows)
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("nitrovin acceptance: exit %d, stderr %q", r.exit, r.stderr)
	}
	var byCLI contract.Acceptance
	if err := json.Unmarshal([]byte(r.stdout), &byCLI); err != nil {
		t.Fatal(err)
	}
	if byCLI.Total != 2000 || len(byCLI.Profiles) != 3 {
		t.Fatalf("the CLI scored %d rows against %d profiles; want 2,000 against 3", byCLI.Total, len(byCLI.Profiles))
	}

	// The same rows as one request object, on /v1 and MCP.
	req := demoYardRequest(t, rows)
	a, err := newAPI(svc, log.New(io.Discard, "", 0), io.Discard, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a)
	defer srv.Close()
	resp, err := http.Post(srv.URL+"/v1/acceptance", "application/json", strings.NewReader(req.String()))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var byV1 contract.Acceptance
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &byV1) != nil {
		t.Fatalf("POST /v1/acceptance: HTTP %d, %.300s", resp.StatusCode, body)
	}

	ctx := context.Background()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "nitrovin-test", Version: "v0.0.0"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "acceptance", Arguments: json.RawMessage(req.String())})
	if err != nil || res.IsError || len(res.Content) != 1 {
		t.Fatalf("the MCP tool acceptance: %+v, %v", res, err)
	}
	var byMCP contract.Acceptance
	if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &byMCP); err != nil {
		t.Fatal(err)
	}

	want, _ := json.Marshal(byCLI.Profiles)
	for _, c := range []struct {
		surface string
		got     contract.Acceptance
	}{{"/v1", byV1}, {"MCP", byMCP}} {
		if got, _ := json.Marshal(c.got.Profiles); string(got) != string(want) || c.got.Total != byCLI.Total {
			t.Errorf("%s's scoreboard differs from the CLI's:\n%s\nwant\n%s", c.surface, got, want)
		}
	}

	// Every row, two pages of the Go module's answer, against the sums.
	whole, err := contract.ParseAcceptanceRequest([]byte(req.String()))
	if err != nil {
		t.Fatal(err)
	}
	whole.Limit = contract.Value[int32](contract.MaxAcceptanceLimit)
	all := byCLI
	all.Rows = nil
	for {
		page, err := tr.Acceptance(ctx, whole)
		if err != nil {
			t.Fatal(err)
		}
		all.Rows = append(all.Rows, page.Rows...)
		if whole.After = page.Next; page.Next == "" {
			break
		}
	}
	checkScoreboard(t, all)
}

// checkScoreboard holds an answer whose page is every row to the
// contract's sums, each profile to four drop reasons or more, and a row
// priced 99999 to a placeholder-price drop counting $0 for every profile.
func checkScoreboard(t *testing.T, a contract.Acceptance) {
	t.Helper()
	if len(a.Rows) != a.Total {
		t.Fatalf("a page of %d of %d rows; want every row", len(a.Rows), a.Total)
	}
	for i, p := range a.Profiles {
		var dropped int
		var primary contract.Dollars
		for _, r := range p.Reasons {
			if r.Dollars != nil {
				primary += *r.Dollars
			}
		}
		var reasons []string
		for _, r := range p.Reasons {
			if r.Parts > 0 {
				reasons = append(reasons, r.Reason)
			}
		}
		placeholders := 0
		for _, row := range a.Rows {
			v := row.Verdicts[i]
			if v.Verdict == contract.VerdictDropped {
				dropped++
				if len(v.Reasons) == 0 {
					t.Errorf("%s drops row %d with no reason", p.Name, row.Row)
				}
			}
			if row.Fields["price"] == "99999" {
				placeholders++
				if v.Verdict != contract.VerdictDropped || v.Dollars == nil || *v.Dollars != 0 || !strings.Contains(hitReasons(v.Reasons), "placeholder-price") {
					t.Errorf("%s: row %d priced 99999 is %s for $%v with %q; want dropped as a placeholder price, for $0", p.Name, row.Row, v.Verdict, v.Dollars, hitReasons(v.Reasons))
				}
			}
		}
		if placeholders == 0 {
			t.Errorf("%s: no row priced 99999; the Demo Yard has 1%% of them", p.Name)
		}
		if dropped != p.Parts.Dropped || p.Dollars == nil || primary != p.Dollars.Dropped {
			t.Errorf("%s: %d rows dropped, parts %+v; primary reasons $%d, dollars %+v; want them to agree", p.Name, dropped, p.Parts, primary, p.Dollars)
		}
		if len(reasons) < 4 {
			t.Errorf("%s drops parts for %q; want four reasons or more", p.Name, reasons)
		}
		accepted, _ := json.Marshal(p.Dollars.Accepted)
		total, _ := json.Marshal(p.Dollars.Total)
		t.Logf("%s: %d of %d accepted, $%s of $%s; reasons %q", p.Name, p.Parts.Accepted, p.Parts.Total, accepted, total, reasons)
	}
}

// hitReasons are a verdict's reasons, space-separated.
func hitReasons(hs []contract.AcceptanceRuleHit) string {
	var out []string
	for _, h := range hs {
		out = append(out, h.Reason)
	}
	return strings.Join(out, " ")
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
