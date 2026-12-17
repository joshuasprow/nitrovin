package main

import (
	"encoding/json"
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
}
