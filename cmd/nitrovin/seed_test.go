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

// TestSeedWithEPA (#527): the seed gains EPA's vocabulary, the one public
// vocabulary a binary carries beside vPIC, when the binary has it and it
// is of the data month served: under the path /v1/info then names. A
// build without it, and one whose EPA file is of another month, load the
// seed alone; embedded bytes that are no vocabulary are a fault.
func TestSeedWithEPA(t *testing.T) {
	seed, err := ui.Seed()
	if err != nil {
		t.Fatal(err)
	}
	epa := func(month string) []byte {
		return []byte(`{"format":1,"kind":"vocabulary","name":"epa-vehicles","version":"2026-11-03+` + month + `","data_month":"` + month + `","subject":"vehicle","fields":["make","model"]}` + "\n")
	}
	for _, c := range []struct {
		name  string
		epa   []byte
		added bool
		fault string
	}{
		{"a build without it", nil, false, ""},
		{"of the data month served", epa("2026_11"), true, ""},
		{"of another data month", epa("2026_10"), false, ""},
		{"no vocabulary", []byte("not json\n"), false, "EPA's vocabulary built in"},
	} {
		got, err := seedWithEPA(slices.Clone(seed), c.epa, "2026_11")
		if c.fault != "" {
			if err == nil || !strings.Contains(err.Error(), c.fault) {
				t.Errorf("%s: %v; want a fault with %q", c.name, err, c.fault)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if added := len(got) == len(seed)+1; added != c.added {
			t.Errorf("%s: %d files for the seed's %d; want EPA's added: %t", c.name, len(got), len(seed), c.added)
		} else if added && (got[len(got)-1].Name != "epa-vehicles" || got[len(got)-1].Path != epaSeedPath) {
			t.Errorf("%s: last file %s at %s; want epa-vehicles at %s", c.name, got[len(got)-1].Name, got[len(got)-1].Path, epaSeedPath)
		}
	}
}

// TestServeSeedEPA (#527): a binary that carries EPA's vocabulary
// (scripts/epa.sh, as a release build) loads it with --seed: /v1/info
// lists it under its embedded path, a VIN translates into it, its bytes
// are published as any loaded file's, and the start writes none of its
// drift. A build without it skips: it has nothing to load.
func TestServeSeedEPA(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stops the server with SIGINT")
	}
	if len(embeddedEPA()) == 0 {
		t.Skip("this build carries no EPA vocabulary: run scripts/epa.sh to fetch it into cmd/nitrovin/sw")
	}
	fixtureData(t)
	s := startServe(t, []string{"NITROVIN_SEED=", "NITROVIN_VOCAB="}, "--addr", "127.0.0.1:0", "--seed")
	base := "http://127.0.0.1:" + s.port
	get := func(target string) (int, []byte) {
		t.Helper()
		resp, err := http.Get(base + target)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	var info contract.Info
	if _, b := get("/v1/info"); json.Unmarshal(b, &info) != nil {
		t.Fatalf("/v1/info: %.200s", b)
	}
	i := slices.IndexFunc(info.Vocabularies, func(f contract.VocabularyFile) bool { return f.Name == "epa-vehicles" })
	if i < 0 || info.Vocabularies[i].Path != epaSeedPath {
		t.Fatalf("/v1/info lists no epa-vehicles at %s: %+v", epaSeedPath, info.Vocabularies)
	}
	if status, b := get(ui.FilePath(info, info.Vocabularies[i])); status != http.StatusOK || !bytes.Equal(b, embeddedEPA()) {
		t.Errorf("EPA's published file: %d, %d bytes; want 200 and the %d embedded", status, len(b), len(embeddedEPA()))
	}
	if status, b := get("/v1/translate?from.vin=1FTEW1EG5FF100212&to=epa-vehicles"); status != http.StatusOK || !bytes.Contains(b, []byte(`"make":"Ford"`)) {
		t.Errorf("a Ford's VIN into EPA's vocabulary: %d, %.300s", status, b)
	}
	// stop fails on anything written after the first line; startServe
	// skipped the drift before it, of which EPA's is none.
	s.stop(t)
}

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
		// This test is the seed's: EPA's vocabulary, which a build that
		// carries it loads too, is TestServeSeedEPA's.
		info.Vocabularies = slices.DeleteFunc(info.Vocabularies, func(f contract.VocabularyFile) bool { return f.Path == epaSeedPath })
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
		_, page := get("/inventory")
		status, _ = get("/inventory?demo=demo-yard")
		return strings.Contains(page, `<input type="hidden" name="demo" value="demo-yard">`), status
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
		t.Errorf("serve --seed: the landing offers the Demo Yard: %v, and scores it: HTTP %d; want true and 200", offered, status)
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
			t.Errorf("serve %q with %q: the landing offers the Demo Yard: %v, and scores it: HTTP %d; want false and 404", c.args, c.env, offered, status)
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
