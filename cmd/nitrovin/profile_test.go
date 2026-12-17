package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// profileFixture is testdata/vocab/profile: two synthetic profiles, one
// speaking testdata/vocab's fleet and listing, one vPIC and its spine.
var profileFixture = abs("../../testdata/vocab/profile")

// acceptanceFixture is testdata/vocab/acceptance: a synthetic interchange
// vocabulary on testdata/vocab's parts spine, the receiver's part numbers.
var acceptanceFixture = abs("../../testdata/vocab/acceptance")

// TestVocabCheckProfiles: `vocab check` validates profiles (#427). The
// fixture's are clean beside the vocabularies they speak, and `info`
// lists each with its name and version; a broken rule, or a vocabulary
// nothing loaded defines, is a fault at its file and line, and refuses
// loading; another version of a vocabulary spoken is drift, reported, and
// the profile loads.
func TestVocabCheckProfiles(t *testing.T) {
	fixtureData(t)
	if r := cli(t, nil, "", "vocab", "check", fixture, profileFixture); r.exit != 0 || r.stdout != "" || r.stderr != "" {
		t.Errorf("vocab check on the profiles: exit %d, stdout %q, stderr %q; want exit 0 and nothing", r.exit, r.stdout, r.stderr)
	}
	r := cli(t, nil, "", "--vocab", fixture, "--vocab", profileFixture, "info")
	var info contract.Info
	if err := json.Unmarshal([]byte(r.stdout), &info); r.exit != 0 || err != nil {
		t.Fatalf("info with the profiles: exit %d, %v, stderr %q", r.exit, err, r.stderr)
	}
	var got []string
	for _, v := range info.Vocabularies {
		if v.Kind == string(vocab.KindProfile) {
			got = append(got, v.Name+" "+v.Version)
		}
	}
	if want := []string{"marketplace 2026.12", "receiver 1"}; !slices.Equal(got, want) {
		t.Errorf("info's profiles %q; want %q", got, want)
	}

	dir := t.TempDir()
	write := func(name string, lines ...string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	header := `{"format":1,"kind":"profile","name":"partner","version":"1","vehicles":{"name":"fleet"},"parts":{"name":"listing"}}`
	price := `{"rule":"required","field":"price","reason":"no-price","fix":"Give the part a list price."}`
	for _, tc := range []struct {
		name   string
		lines  []string
		line   int
		detail string
	}{
		{"unknown rule kind", []string{header, price, `{"rule":"forbidden","field":"grade","reason":"no-grade","fix":"Grade it."}`}, 3, `/rule: unknown rule "forbidden": required, one-of, unmapped-vehicle, unmapped-part, not-carried or placeholder`},
		{"duplicate reason code", []string{header, price, `{"rule":"required","field":"grade","reason":"no-price","fix":"Grade it."}`}, 3, `/reason: duplicate reason "no-price": line 2 has it too`},
		{"vocabulary not loaded", []string{strings.Replace(header, `"fleet"`, `"trucks"`, 1), price}, 1, `/vehicles/name: vehicle vocabulary "trucks" is not loaded`},
	} {
		p := write(tc.name+".jsonl", tc.lines...)
		r := cli(t, nil, "", "vocab", "check", fixture, p)
		fs := findings(t, r.stdout)
		if r.exit != 1 || len(fs) != 2 || fs[0].File != p || fs[0].Line != tc.line || fs[0].Severity != vocab.SeverityFault || fs[0].Detail != tc.detail || fs[1].Severity != vocab.SeverityUnchecked {
			t.Errorf("%s: vocab check: exit %d, findings %+v; want exit 1, a fault at %s:%d, %q, and its unchecked line", tc.name, r.exit, fs, p, tc.line, tc.detail)
		}
		r = cli(t, nil, "", "--vocab", fixture, "--vocab", p, "info")
		if pr := problem(t, r); r.exit != 1 || r.stdout != "" || !strings.HasPrefix(pr.Detail, "--vocab: "+p+":"+strconv.Itoa(tc.line)+": ") {
			t.Errorf("%s: info: exit %d, stdout %q, problem %+v; want the file refused at its line", tc.name, r.exit, r.stdout, pr)
		}
	}

	// Another version of fleet: drift on stdout from vocab check, on
	// stderr at load, counted in info, and the profile is served.
	p := write("partner.jsonl", strings.Replace(header, `{"name":"fleet"}`, `{"name":"fleet","version":"2026.10"}`, 1), price)
	wantDrift := `/vehicles/version: the profile was written against "fleet" version "2026.10", and version "2026.11" is loaded`
	r = cli(t, nil, "", "vocab", "check", fixture, p)
	if fs := findings(t, r.stdout); r.exit != 1 || len(fs) != 1 || fs[0].File != p || fs[0].Line != 1 || fs[0].Severity != vocab.SeverityDrift || fs[0].Drift != vocab.DriftVocabularyVersion || fs[0].Detail != wantDrift {
		t.Errorf("vocab check on another version: exit %d, findings %+v; want one vocabulary-version drift at line 1, %q", r.exit, fs, wantDrift)
	}
	r = cli(t, nil, "", "--vocab", fixture, "--vocab", p, "info")
	if fs := findings(t, r.stderr); r.exit != 0 || len(fs) != 1 || fs[0].Drift != vocab.DriftVocabularyVersion {
		t.Fatalf("info with another version: exit %d, stderr %q; want exit 0 and the drift on stderr", r.exit, r.stderr)
	}
	info = contract.Info{}
	if err := json.Unmarshal([]byte(r.stdout), &info); err != nil {
		t.Fatal(err)
	}
	last := info.Vocabularies[len(info.Vocabularies)-1]
	if last.Name != "partner" || last.Kind != "profile" || len(last.Drift) != 1 || last.Drift[0].Kind != "vocabulary-version" || last.Drift[0].Count != 1 {
		t.Errorf("info's partner %+v; want a profile with one vocabulary-version drift", last)
	}
}
