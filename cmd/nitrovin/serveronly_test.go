package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
	s := startServe(t, []string{"NITROVIN_INTERNAL_ADDR="}, "--vocab", serverOnlyFixture(t), "--addr", "127.0.0.1:0")
	if s.internalPort != "" {
		t.Errorf("serve with no internal address: an internal listener on %s", s.internalPort)
	}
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
	s.stop(t)
}

// TestServeInternalListener: with --internal-addr (#519, ADR 0032) serve
// answers on two listeners over one server-only vocabulary, part-codes,
// and a catalog filed under it on a server-only spine. The public one is
// as without it: neither is listed, list refuses both on /v1 and MCP, and
// CORS is --cors's. The internal one lists both and pages their entries
// and the catalog's lines, on /v1 and MCP, with no CORS. Neither serves a
// server-only file on the file route, the internal one no page at all,
// and both answer /healthz. The internal one answers only localhost, a
// loopback IP or a name --internal-hosts lists as Host, any other a 403
// on every path, so a page rebinding its own name to it reads nothing;
// the public one answers any. NITROVIN_INTERNAL_ADDR and
// NITROVIN_INTERNAL_HOSTS do as the flags, and an empty --internal-addr
// keeps it shut.
func TestServeInternalListener(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("signals")
	}
	dir := serverOnlyCatalog(t)
	s := startServe(t, []string{"NITROVIN_INTERNAL_ADDR=", "NITROVIN_INTERNAL_HOSTS="}, "--vocab", dir, "--addr", "127.0.0.1:0", "--internal-addr", "127.0.0.1:0", "--internal-hosts", "Nitrovin-Internal.example:9999, svc.internal", "--cors", "*")
	if s.internalPort == "" || s.internalPort == s.port {
		t.Fatalf("serve --internal-addr: internal port %q, public %q; want a second port", s.internalPort, s.port)
	}
	public, internal := "http://127.0.0.1:"+s.port, "http://127.0.0.1:"+s.internalPort
	type answer struct {
		status int
		header http.Header
		body   string
	}
	// do sends a request with host as its Host, "" for url's.
	do := func(method, url, host, body string) answer {
		t.Helper()
		req, err := http.NewRequest(method, url, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if host != "" {
			req.Host = host
		}
		if method == http.MethodPost {
			req.Header = mcpHeader.Clone()
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return answer{res.StatusCode, res.Header, string(b)}
	}
	get := func(url string) answer { t.Helper(); return do(http.MethodGet, url, "", "") }
	mcpCall := func(base, host, args string) answer {
		t.Helper()
		return do(http.MethodPost, base+"/mcp", host, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list","arguments":`+args+`}}`)
	}
	// mcpList is MCP's list tool called with args: its result's text and
	// whether it is an error.
	mcpList := func(base, args string) (string, bool) {
		t.Helper()
		a := mcpCall(base, "", args)
		var res struct {
			Result struct {
				IsError bool
				Content []struct{ Text string }
			}
		}
		if err := json.Unmarshal([]byte(a.body), &res); a.status != 200 || err != nil || len(res.Result.Content) != 1 {
			t.Fatalf("%s/mcp list %s: %d, %v\n%s", base, args, a.status, err, a.body)
		}
		return res.Result.Content[0].Text, res.Result.IsError
	}
	named := func(body string) map[string]bool {
		t.Helper()
		var l struct{ Vocabularies []contract.FileVersion }
		if err := json.Unmarshal([]byte(body), &l); err != nil {
			t.Fatalf("a list: %v\n%s", err, body)
		}
		out := map[string]bool{}
		for _, v := range l.Vocabularies {
			out[v.Name] = true
		}
		return out
	}
	const lines = "/v1/vocabularies/parts-catalog/entries?where.type=mirror&limit=1"

	// The public listener: as without --internal-addr.
	a := get(public + "/v1/vocabularies")
	if got := named(a.body); a.status != 200 || got["part-codes"] || got["part-types"] || !got["catalog-models"] {
		t.Errorf("public catalog: %d, names %v; want catalog-models without part-codes or part-types", a.status, got)
	}
	if a.header.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("public catalog: Access-Control-Allow-Origin %q; want --cors's *", a.header.Get("Access-Control-Allow-Origin"))
	}
	for _, path := range []string{"/v1/vocabularies/part-codes/entries", lines} {
		if a := get(public + path); a.status != 400 || !strings.Contains(a.body, "server-only") || strings.Contains(a.body, "MR-1001") {
			t.Errorf("public %s: %d\n%s; want 400, server-only", path, a.status, a.body)
		}
	}
	if text, isError := mcpList(public, `{"of":"part-codes"}`); !isError || !strings.Contains(text, "server-only") {
		t.Errorf("public MCP list part-codes: error %v\n%s; want a server-only refusal", isError, text)
	}

	// The internal listener: list has no server-only rule.
	a = get(internal + "/v1/vocabularies")
	if got := named(a.body); a.status != 200 || !got["part-codes"] || !got["part-types"] || !got["catalog-models"] {
		t.Errorf("internal catalog: %d, names %v; want part-codes, part-types and catalog-models", a.status, got)
	}
	if !strings.Contains(a.body, `"name":"part-codes"`) {
		t.Errorf("internal catalog: no entry for part-codes\n%s", a.body)
	}
	if got := a.header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("internal catalog: Access-Control-Allow-Origin %q; want none whatever --cors says", got)
	}
	if a := get(internal + "/v1/vocabularies/part-codes/entries?where.code=MIR"); a.status != 200 || !strings.Contains(a.body, `"mirror"`) {
		t.Errorf("internal part-codes' entries: %d\n%s", a.status, a.body)
	}
	a = get(internal + lines)
	var page struct {
		Entries []json.RawMessage
		Next    string
	}
	if err := json.Unmarshal([]byte(a.body), &page); a.status != 200 || err != nil || len(page.Entries) != 1 || page.Next == "" {
		t.Fatalf("internal catalog lines, a page of one: %d, %v\n%s; want one line and a next", a.status, err, a.body)
	}
	b := get(internal + lines + "&after=" + url.QueryEscape(page.Next))
	if b.status != 200 || !strings.Contains(a.body+b.body, "MR-1001") || b.body == a.body {
		t.Errorf("internal catalog lines, the next page: %d\n%s\nafter\n%s", b.status, b.body, a.body)
	}
	if text, isError := mcpList(internal, `{"of":"part-codes","where":{"code":"MIR"}}`); isError || !strings.Contains(text, `"mirror"`) {
		t.Errorf("internal MCP list part-codes: error %v\n%s", isError, text)
	}
	if text, isError := mcpList(internal, `{"of":"parts-catalog","where":{"type":"mirror"}}`); isError || !strings.Contains(text, "MR-1001") {
		t.Errorf("internal MCP list parts-catalog: error %v\n%s", isError, text)
	}

	// Neither sends a server-only file; the internal one serves no page.
	var info contract.Info
	if a := get(public + "/v1/info"); a.status != 200 || json.Unmarshal([]byte(a.body), &info) != nil {
		t.Fatalf("/v1/info: %d\n%s", a.status, a.body)
	}
	for _, v := range info.Vocabularies {
		if !v.ServerOnly || v.Kind == "catalog" {
			continue
		}
		for _, base := range []string{public, internal} {
			if a := get(base + ui.FilePath(info, v)); a.status != 404 {
				t.Errorf("%s, server-only, on %s's file route: %d\n%s", v.Name, base, a.status, a.body)
			}
		}
	}
	for _, path := range []string{"/", "/inventory", "/sw.js", "/vocab", "/ui/vocabularies/part-codes"} {
		if a := get(internal + path); a.status != 404 || !strings.Contains(a.header.Get("Content-Type"), "problem+json") {
			t.Errorf("internal %s: %d %s; want a 404 problem", path, a.status, a.header.Get("Content-Type"))
		}
	}
	for _, base := range []string{public, internal} {
		if a := get(base + "/healthz"); a.status != 200 {
			t.Errorf("%s/healthz: %d\n%s", base, a.status, a.body)
		}
	}

	// Host: the internal listener answers only the names it allows.
	for _, host := range []string{"evil.example", "evil.example:" + s.internalPort, "localhost.evil.example", "svc.internal.evil.example"} {
		for _, a := range []answer{
			do(http.MethodGet, internal+"/v1/vocabularies", host, ""),
			do(http.MethodGet, internal+"/v1/vocabularies/part-codes/entries", host, ""),
			do(http.MethodGet, internal+"/healthz", host, ""),
			mcpCall(internal, host, `{"of":"part-codes"}`),
		} {
			var p contract.Problem
			if json.Unmarshal([]byte(a.body), &p); a.status != 403 || p.Type != contract.Forbidden || strings.Contains(a.body, "MIR") {
				t.Errorf("internal, Host %s: %d\n%s; want 403 #forbidden", host, a.status, a.body)
			}
		}
	}
	for _, host := range []string{"nitrovin-internal.example", "NITROVIN-INTERNAL.EXAMPLE:" + s.internalPort, "svc.internal:80", "localhost", "localhost:" + s.internalPort, "127.0.0.1", "127.0.0.2:" + s.internalPort, "[::1]:" + s.internalPort} {
		if a := do(http.MethodGet, internal+"/v1/vocabularies", host, ""); a.status != 200 || !named(a.body)["part-codes"] {
			t.Errorf("internal /v1/vocabularies, Host %s: %d\n%s; want 200 naming part-codes", host, a.status, a.body)
		}
		if a := mcpCall(internal, host, `{"of":"part-codes","where":{"code":"MIR"}}`); a.status != 200 || !strings.Contains(a.body, "mirror") || strings.Contains(a.body, `"isError":true`) {
			t.Errorf("internal /mcp list, Host %s: %d\n%s; want 200 listing part-codes", host, a.status, a.body)
		}
	}
	if a := do(http.MethodGet, public+"/v1/vocabularies", "evil.example", ""); a.status != 200 {
		t.Errorf("public /v1/vocabularies, Host evil.example: %d\n%s; want 200, no Host check", a.status, a.body)
	}
	s.stop(t)

	// NITROVIN_INTERNAL_ADDR opens it without the flag; --internal-addr ""
	// keeps it shut whatever the variable says.
	s = startServe(t, []string{"NITROVIN_INTERNAL_ADDR=127.0.0.1:0", "NITROVIN_INTERNAL_HOSTS=svc.internal"}, "--vocab", dir, "--addr", "127.0.0.1:0")
	if s.internalPort == "" {
		t.Error("NITROVIN_INTERNAL_ADDR: no internal listener")
	} else if a := do(http.MethodGet, "http://127.0.0.1:"+s.internalPort+"/v1/vocabularies", "svc.internal", ""); !named(a.body)["part-codes"] {
		t.Errorf("NITROVIN_INTERNAL_ADDR's listener, NITROVIN_INTERNAL_HOSTS's Host: %d, part-codes not listed\n%s", a.status, a.body)
	}
	s.stop(t)
	s = startServe(t, []string{"NITROVIN_INTERNAL_ADDR=127.0.0.1:0", "NITROVIN_INTERNAL_HOSTS="}, "--vocab", dir, "--addr", "127.0.0.1:0", "--internal-addr", "")
	if s.internalPort != "" {
		t.Errorf("--internal-addr \"\": an internal listener on %s; want none", s.internalPort)
	}
	s.stop(t)
}
