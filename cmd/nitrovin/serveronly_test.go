package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/ui"
)

// serverOnlyFixture is testdata/vocab's vocabularies, extension set and
// spine copied to a directory, the part vocabulary listing and its spine
// parts marked server-only (#440).
func serverOnlyFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"classics", "fleet", "parts", "listing"} {
		b, err := os.ReadFile(filepath.Join(fixture, name+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		if name == "parts" || name == "listing" {
			head, rest, _ := strings.Cut(string(b), "\n")
			b = []byte(strings.TrimSuffix(head, "}") + `,"server_only":true}` + "\n" + rest)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".jsonl"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestServerOnly: a server-only file (#440) is in info with the mark,
// refused by list and left out of its catalog, still answers translate,
// and vocab check names it on stderr without a finding.
func TestServerOnly(t *testing.T) {
	fixtureData(t)
	dir := serverOnlyFixture(t)

	r := cli(t, nil, "", "--vocab", dir, "info")
	var info contract.Info
	if err := json.Unmarshal([]byte(r.stdout), &info); r.exit != 0 || err != nil {
		t.Fatalf("info: exit %d, %v, stderr %q", r.exit, err, r.stderr)
	}
	marked := map[string]bool{}
	for _, v := range info.Vocabularies {
		marked[v.Name] = v.ServerOnly
	}
	if len(marked) != 4 || !marked["parts"] || !marked["listing"] || marked["fleet"] || marked["classics"] {
		t.Errorf("info's server-only marks %v; want parts and listing alone", marked)
	}
	if !strings.Contains(r.stdout, `"server_only":true`) || strings.Count(r.stdout, `"server_only"`) != 2 {
		t.Errorf("info's bytes carry server_only otherwise than twice:\n%s", r.stdout)
	}

	for _, name := range []string{"listing", "parts"} {
		r = cli(t, nil, "", "--vocab", dir, "list", name)
		if p := problem(t, r); r.exit != 2 || r.stdout != "" || p.Type != contract.InvalidRequest || p.Pointer != "/of" || !strings.Contains(p.Detail, "server-only") {
			t.Errorf("list %s: exit %d, stdout %q, problem %+v; want #invalid-request at /of, server-only", name, r.exit, r.stdout, p)
		}
	}
	r = cli(t, nil, "", "--vocab", dir, "list")
	if r.exit != 0 || !strings.Contains(r.stdout, `"fleet"`) || strings.Contains(r.stdout, `"listing"`) || strings.Contains(r.stdout, `"parts"`) {
		t.Errorf("list's catalog: exit %d\n%s\nwant fleet, and neither listing nor parts", r.exit, r.stdout)
	}

	r = cli(t, nil, `{"from":{"vocabulary":"listing","entry":{"category":"Brake Parts"}}}`, "--vocab", dir, "translate", "-")
	if r.exit != 0 || !strings.Contains(r.stdout, `"brake-rotor"`) {
		t.Errorf("translate from the server-only listing: exit %d, stderr %q\n%s", r.exit, r.stderr, r.stdout)
	}

	r = cli(t, nil, "", "vocab", "check", dir)
	if r.exit != 0 || r.stdout != "" || strings.Count(r.stderr, "is server-only") != 2 || !strings.Contains(r.stderr, `spine "parts" is server-only`) {
		t.Errorf("vocab check: exit %d, stdout %q, stderr %q; want exit 0 and the two marked files named on stderr", r.exit, r.stdout, r.stderr)
	}
}

// TestServeServerOnly: serve keeps a server-only file off its file route
// (404) and its list routes (400), names it in /v1/info, and still
// translates through it, while the files beside it are published.
func TestServeServerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("signals")
	}
	fixtureData(t)
	s := startServe(t, nil, "--vocab", serverOnlyFixture(t), "--addr", "127.0.0.1:0")
	base := "http://127.0.0.1:" + s.port
	get := func(path string) (int, string) {
		t.Helper()
		res, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(b)
	}
	status, body := get("/v1/info")
	var info contract.Info
	if err := json.Unmarshal([]byte(body), &info); status != 200 || err != nil {
		t.Fatalf("/v1/info: %d %v", status, err)
	}
	for _, v := range info.Vocabularies {
		status, body := get(ui.FilePath(info, v))
		switch {
		case v.ServerOnly && (status != 404 || !strings.Contains(body, "server-only")):
			t.Errorf("%s, server-only, on the file route: %d\n%s", v.Name, status, body)
		case !v.ServerOnly && status != 200:
			t.Errorf("%s on the file route: %d\n%s", v.Name, status, body)
		}
	}
	if status, body := get("/v1/vocabularies/listing/entries"); status != 400 || !strings.Contains(body, "server-only") {
		t.Errorf("listing's entries: %d\n%s", status, body)
	}
	if status, body := get("/v1/translate?from.vocabulary=listing&from.entry.category=Brake%20Parts"); status != 200 || !strings.Contains(body, `"brake-rotor"`) {
		t.Errorf("translate through the server-only files: %d\n%s", status, body)
	}
	s.stop(t)

	// Part-number mode over a catalog whose spine and heading vocabulary
	// are server-only draws neither whole: its dialog searches, two
	// characters at least, ten part types at most.
	s = startServe(t, nil, "--vocab", serverOnlyCatalog(t), "--addr", "127.0.0.1:0")
	base = "http://127.0.0.1:" + s.port
	status, body = get("/?from.fitment.number=")
	if status != 200 || !strings.Contains(body, `name="part.find"`) {
		t.Fatalf("part mode's first page: %d\n%s", status, body)
	}
	for _, name := range []string{"Brake Rotor", "Engine", "Door Mirror", "Extra Part", `class="pthead"`, ">ENG<", ">FRT<", ">MIR<", ">ROT<"} {
		if strings.Contains(body, name) {
			t.Errorf("part mode's first page holds %q of the server-only files", name)
		}
	}
	status, body = get("/?from.fitment.number=&part.find=extra")
	if n := strings.Count(body, `<li data-part="extra-`); status != 200 || n == 0 || n > 10 {
		t.Errorf("searching part types for \"extra\": %d, %d part types; want 1 to 10\n%s", status, n, body)
	}
	if status, body = get("/?from.fitment.number=&part.find=e"); strings.Contains(body, `<li data-part=`) {
		t.Errorf("a one-character search answered part types: %d\n%s", status, body)
	}
	s.stop(t)
}

// serverOnlyCatalog is testdata/vocab/fitment copied to a directory, its
// spine part-types given twelve more part types and marked server-only
// with its heading vocabulary part-codes (#440).
func serverOnlyCatalog(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"catalog-models", "catalog", "part-codes", "part-types"} {
		b, err := os.ReadFile(filepath.Join(fitmentFixture, name+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		if name == "part-types" || name == "part-codes" {
			head, rest, _ := strings.Cut(string(b), "\n")
			b = []byte(strings.TrimSuffix(head, "}") + `,"server_only":true}` + "\n" + rest)
		}
		if name == "part-types" {
			for i := range 12 {
				b = append(b, fmt.Sprintf(`{"id":"extra-%02d","name":"Extra Part %02d"}`+"\n", i, i)...)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, name+".jsonl"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// markedCatalog is testdata/vocab/fitment copied to a directory, its
// catalog's header marked server-only (#443), the files it links not.
// With compiled set, the catalog is left out, for a compiled one beside.
func markedCatalog(t *testing.T, compiled bool) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"catalog-models", "catalog", "part-codes", "part-types"} {
		if name == "catalog" && compiled {
			continue
		}
		b, err := os.ReadFile(filepath.Join(fitmentFixture, name+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		if name == "catalog" {
			head, rest, _ := strings.Cut(string(b), "\n")
			b = []byte(strings.TrimSuffix(head, "}") + `,"server_only":true}` + "\n" + rest)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".jsonl"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestServerOnlyCatalog: a catalog marked server-only, the same catalog
// compiled, and an unmarked catalog on a server-only spine and heading
// vocabulary (#443) are each marked in info, refused by list on the CLI
// and stdio, and still answer fit.
func TestServerOnlyCatalog(t *testing.T) {
	compiled := filepath.Join(t.TempDir(), "catalog.compiled")
	if r := cli(t, nil, "", "vocab", "compile", "-o", compiled, markedCatalog(t, false)); r.exit != 0 {
		t.Fatalf("vocab compile: exit %d, stderr %q", r.exit, r.stderr)
	}
	for _, tc := range []struct {
		name  string
		vocab []string
	}{
		{"marked", []string{"--vocab", markedCatalog(t, false)}},
		{"compiled", []string{"--vocab", markedCatalog(t, true), "--vocab", compiled}},
		{"on a server-only spine", []string{"--vocab", serverOnlyCatalog(t)}},
	} {
		r := cli(t, nil, "", append(tc.vocab, "info")...)
		var info contract.Info
		if err := json.Unmarshal([]byte(r.stdout), &info); r.exit != 0 || err != nil {
			t.Fatalf("%s: info: exit %d, %v, stderr %q", tc.name, r.exit, err, r.stderr)
		}
		for _, v := range info.Vocabularies {
			if v.Kind == "catalog" && !v.ServerOnly {
				t.Errorf("%s: info's catalog %+v is not server-only", tc.name, v)
			}
		}
		r = cli(t, nil, "", append(tc.vocab, "list", "parts-catalog")...)
		if p := problem(t, r); r.exit != 2 || r.stdout != "" || p.Type != contract.InvalidRequest || p.Pointer != "/of" || !strings.Contains(p.Detail, "server-only") {
			t.Errorf("%s: list parts-catalog: exit %d, stdout %q, problem %+v; want #invalid-request at /of, server-only", tc.name, r.exit, r.stdout, p)
		}
		r = cli(t, nil, `{"id":1,"op":"list","of":"parts-catalog","where":{"type":"mirror"}}`+"\n", append(tc.vocab, "stdio")...)
		if !strings.Contains(r.stdout, "invalid-request") || !strings.Contains(r.stdout, "server-only") || strings.Contains(r.stdout, "MR-1001") {
			t.Errorf("%s: stdio list: exit %d, stdout %q; want a server-only refusal", tc.name, r.exit, r.stdout)
		}
		r = cli(t, nil, `{"from":{"fitment":{"type":"mirror","number":"MR-1001","side":"left"}}}`+"\n", append(tc.vocab, "fit", "-")...)
		if r.exit != 0 || !strings.Contains(r.stdout, "MR-1001") {
			t.Errorf("%s: fit from a fitment: exit %d, stderr %q\n%s", tc.name, r.exit, r.stderr, r.stdout)
		}
	}
}

// TestServeServerOnlyCatalog: serve refuses a server-only catalog's
// lines (#443) on /v1 and its entries page, marks it in /v1/info, and
// still fits from it.
func TestServeServerOnlyCatalog(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("signals")
	}
	s := startServe(t, nil, "--vocab", markedCatalog(t, false), "--addr", "127.0.0.1:0")
	base := "http://127.0.0.1:" + s.port
	get := func(path string) (int, string) {
		t.Helper()
		res, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(b)
	}
	if status, body := get("/v1/info"); status != 200 || !strings.Contains(body, `"server_only":true`) {
		t.Errorf("/v1/info: %d\n%s", status, body)
	}
	if status, body := get("/v1/vocabularies/parts-catalog/entries?where.type=mirror&limit=1"); status != 400 || !strings.Contains(body, "server-only") || strings.Contains(body, "MR-1001") {
		t.Errorf("the catalog's entries: %d\n%s", status, body)
	}
	if status, body := get("/ui/vocabularies/parts-catalog"); status == 200 || strings.Contains(body, "MR-1001") {
		t.Errorf("the catalog's entries page: %d\n%s", status, body)
	}
	if status, body := get("/v1/fit?from.fitment.type=mirror&from.fitment.number=MR-1001&from.fitment.side=left"); status != 200 || !strings.Contains(body, "MR-1001") {
		t.Errorf("fit from the server-only catalog: %d\n%s", status, body)
	}
	// The pages ask nothing of its lines: part mode searches, and the fit
	// card offers no way to them.
	if status, body := get("/?from.fitment.number="); status != 200 || !strings.Contains(body, `name="part.find"`) {
		t.Errorf("part mode over the server-only catalog: %d\n%s", status, body)
	}
	if status, body := get("/?from.vin=1HGCM82633A004352"); status != 200 || !strings.Contains(body, "parts-catalog has no") || strings.Contains(body, "/ui/vocabularies/parts-catalog") {
		t.Errorf("the fit card of a vehicle the server-only catalog lacks: %d\n%s", status, body)
	}
	s.stop(t)
}
