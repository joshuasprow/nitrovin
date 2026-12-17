package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/ui"
)

// TestServeSeed (#448): `serve --seed`, with no files of its own, loads
// the seed built in. /v1/info lists its files, each "embedded:" and the
// file's path in the repository, and publishes them; /v1/acceptance
// scores the Demo Yard as a server given the files by --vocab does. The
// seed's files also given by --vocab take its places, each name loaded
// once; $NITROVIN_SEED turns it on as the flag does, and --seed=false
// off. The page's Inventory offers the Demo Yard (#447) and scores it.
// Without the flag or the variable no seed profile shows, nor the Demo
// Yard, and a variable that is no boolean is a usage error.
func TestServeSeed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stops the server with SIGINT")
	}
	fixtureData(t)
	rows := filepath.Join(t.TempDir(), "demo-yard.csv")
	if err := os.WriteFile(rows, []byte(demoYardCSV(t)), 0o644); err != nil {
		t.Fatal(err)
	}
	req := demoYardRequest(t, rows).String()

	// What a server answers: /v1/info, and the Demo Yard's acceptance.
	ask := func(s *serving) (contract.Info, string) {
		t.Helper()
		base := "http://127.0.0.1:" + s.port
		resp, err := http.Get(base + "/v1/info")
		if err != nil {
			t.Fatal(err)
		}
		var info contract.Info
		err = json.NewDecoder(resp.Body).Decode(&info)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		resp, err = http.Post(base+"/v1/acceptance", "application/json", strings.NewReader(req))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return info, ""
		}
		return info, string(body)
	}
	serveWith := func(env []string, args ...string) (contract.Info, string, *serving) {
		t.Helper()
		s := startServe(t, append([]string{"NITROVIN_SEED=", "NITROVIN_VOCAB="}, env...), append([]string{"--addr", "127.0.0.1:0"}, args...)...)
		info, answer := ask(s)
		return info, answer, s
	}
	// The page's Demo Yard: offered in the Inventory section, and scored.
	demoYard := func(s *serving) (offered bool, status int) {
		t.Helper()
		get := func(target string) (int, string) {
			resp, err := http.Get("http://127.0.0.1:" + s.port + target)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			return resp.StatusCode, string(body)
		}
		_, page := get("/ui/inventory")
		status, _ = get("/ui/inventory?demo=demo-yard")
		return strings.Contains(page, `id="score-demo-yard"`), status
	}
	names := func(info contract.Info) []string {
		var out []string
		for _, f := range info.Vocabularies {
			out = append(out, f.Name)
		}
		return out
	}

	// The reference: the seed's files named on --vocab, the demo's with
	// its catalog and stock.
	_, byVocab, s := serveWith(nil, "--vocab", demoDir, "--vocab", seedDir)
	s.stop(t)
	var a contract.Acceptance
	if err := json.Unmarshal([]byte(byVocab), &a); err != nil || a.Total != 2000 || len(a.Profiles) != 3 {
		t.Fatalf("--vocab pkg/ui/demo --vocab pkg/ui/demo/seed: the Demo Yard's acceptance %.300s, %v; want 2,000 rows against 3 profiles", byVocab, err)
	}

	seed, err := ui.Seed()
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, f := range seed {
		want = append(want, f.Name)
	}
	info, bySeed, s := serveWith(nil, "--seed")
	if got := names(info); !slices.Equal(got, want) {
		t.Errorf("serve --seed loaded %q; want the seed built in, %q", got, want)
	}
	if bySeed != byVocab {
		t.Errorf("serve --seed: the Demo Yard's acceptance differs from --vocab's\nseed:  %.300s\nvocab: %.300s", bySeed, byVocab)
	}
	if offered, status := demoYard(s); !offered || status != http.StatusOK {
		t.Errorf("serve --seed: the Inventory section offers the Demo Yard: %v, and scores it: HTTP %d; want true and 200", offered, status)
	}
	// / opens on the Demo Yard scored (#430), and its fix list is served.
	for target, want := range map[string]string{"/": `<section class="board" id="board"`, "/ui/fixes.csv?demo=demo-yard": "Partner,Reason,Fix,Stock #,"} {
		resp, err := http.Get("http://127.0.0.1:" + s.port + target)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), want) {
			t.Errorf("serve --seed: GET %s: HTTP %d, lacking %s", target, resp.StatusCode, want)
		}
	}
	for _, f := range info.Vocabularies {
		rel, ok := strings.CutPrefix(f.Path, "embedded:pkg/ui/")
		if !ok {
			t.Errorf("serve --seed: %s's path %q; want embedded:pkg/ui/…", f.Name, f.Path)
			continue
		}
		disk, err := os.ReadFile(filepath.Join(demoDir, "..", rel))
		if err != nil {
			t.Fatal(err)
		}
		// Published as a file of the server's, with the repository's bytes.
		resp, err := http.Get("http://127.0.0.1:" + s.port + ui.FilePath(info, f))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !bytes.Equal(body, disk) {
			t.Errorf("serve --seed: GET %s: HTTP %d, %d bytes; want 200 and %s's %d", ui.FilePath(info, f), resp.StatusCode, len(body), rel, len(disk))
		}
	}
	s.stop(t)

	// The seed's own directory on --vocab as well: its files take the
	// seed's places, from their paths, once each.
	info, both, s := serveWith(nil, "--seed", "--vocab", seedDir)
	s.stop(t)
	if got := names(info); len(got) != len(want) || !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))) {
		t.Errorf("serve --seed --vocab pkg/ui/demo/seed loaded %q; want each of %q once", got, want)
	}
	for _, f := range info.Vocabularies {
		wantPath := filepath.Join(seedDir, f.Name+".jsonl")
		if _, err := os.Stat(wantPath); err != nil {
			wantPath = "embedded:pkg/ui/demo/" + f.Name + ".jsonl"
		}
		if f.Path != wantPath {
			t.Errorf("serve --seed --vocab pkg/ui/demo/seed: %s loaded from %q; want %q", f.Name, f.Path, wantPath)
		}
	}
	if both != byVocab {
		t.Errorf("serve --seed --vocab pkg/ui/demo/seed: the Demo Yard's acceptance differs from --vocab's: %.300s", both)
	}

	// The variable, as the deploy sets it.
	info, byEnv, s := serveWith([]string{"NITROVIN_SEED=true"})
	s.stop(t)
	if got := names(info); !slices.Equal(got, want) || byEnv != byVocab {
		t.Errorf("NITROVIN_SEED=true: loaded %q, the Demo Yard's acceptance %.300s; want the seed's, as --seed", got, byEnv)
	}

	// Off: no seed profile, and acceptance scores against none.
	for _, c := range []struct {
		env  []string
		args []string
	}{
		{nil, nil},
		{[]string{"NITROVIN_SEED=true"}, []string{"--seed=false"}},
	} {
		info, answer, s := serveWith(c.env, c.args...)
		offered, status := demoYard(s)
		s.stop(t)
		if offered || status != http.StatusNotFound {
			t.Errorf("serve %q with %q: the Inventory section offers the Demo Yard: %v, and scores it: HTTP %d; want false and 404", c.args, c.env, offered, status)
		}
		if len(info.Vocabularies) != 0 {
			t.Errorf("serve %q with %q: loaded %q; want nothing", c.args, c.env, names(info))
		}
		var a contract.Acceptance
		if answer != "" && (json.Unmarshal([]byte(answer), &a) != nil || len(a.Profiles) != 0) {
			t.Errorf("serve %q with %q: the Demo Yard scored against a profile: %.300s", c.args, c.env, answer)
		}
	}

	if r := cli(t, []string{"NITROVIN_SEED=maybe"}, "", "serve", "--addr", "127.0.0.1:0"); r.exit != 2 || r.stdout != "" || !strings.Contains(r.stderr, `NITROVIN_SEED="maybe": want true or false`) {
		t.Errorf("NITROVIN_SEED=maybe: exit %d, stdout %q, stderr %q; want exit 2 and the usage", r.exit, r.stdout, r.stderr)
	}

	// A file of yours the seed no longer links to stops serve, the fault
	// naming what loaded the seed: a demo-part-types with one id.
	spine, err := os.ReadFile(filepath.Join(demoDir, "demo-part-types.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	header, _, _ := strings.Cut(string(spine), "\n")
	short := filepath.Join(t.TempDir(), "demo-part-types.jsonl")
	if err := os.WriteFile(short, []byte(header+"\n"+`{"id":"engine"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		env  []string
		args []string
		from string
	}{
		{nil, []string{"--seed"}, "--vocab with --seed: "},
		{[]string{"NITROVIN_SEED=true"}, nil, "--vocab with NITROVIN_SEED: "},
	} {
		r := cli(t, c.env, "", append([]string{"serve", "--addr", "127.0.0.1:0", "--vocab", short}, c.args...)...)
		if r.exit != 1 || !strings.HasPrefix(problem(t, r).Detail, c.from) {
			t.Errorf("serve %q with %q and a short spine: exit %d, stderr %q; want exit 1 and a problem starting %q", c.args, c.env, r.exit, r.stderr, c.from)
		}
	}
}
