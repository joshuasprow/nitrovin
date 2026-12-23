package main

import (
	"bytes"
	"embed"
	"fmt"

	"github.com/joshuasprow/nitrovin/pkg/ui"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// swFiles holds the browser's Service Worker module (ADR 0013) when
// scripts/sw.sh built it into sw/ before this binary, and EPA's
// vocabulary when scripts/epa.sh fetched it there: release builds do both
// (.goreleaser.yaml). A build without the module, such as `go install`,
// serves the page without the visitor's own files, and says so; one without
// EPA's vocabulary offers no one-click load of it.
//
//go:embed all:sw
var swFiles embed.FS

// epaSeedPath is the Path of EPA's vocabulary as `serve --seed` loads it:
// "embedded:" and the file's path in the repository, as the seed's are.
const epaSeedPath = "embedded:cmd/nitrovin/sw/epa-vehicles.jsonl"

// embeddedEPA is EPA's vocabulary as this binary embeds it, nil when it
// has none.
func embeddedEPA() []byte {
	b, _ := swFiles.ReadFile("sw/epa-vehicles.jsonl")
	return b
}

// seedWithEPA is the seed with EPA's vocabulary after it, read from epa,
// the one public vocabulary a binary carries beside vPIC: left out when
// epa is empty (a build without it) or is of another data month than
// month, where it would only drift. Bytes that are no vocabulary are a
// fault: the build embedded them.
func seedWithEPA(seed []*vocab.File, epa []byte, month string) ([]*vocab.File, error) {
	if len(epa) == 0 {
		return seed, nil
	}
	f, err := vocab.Read(epaSeedPath, bytes.NewReader(epa))
	if err != nil {
		return nil, fmt.Errorf("EPA's vocabulary built in: %w", err)
	}
	if f.DataMonth != month {
		return seed, nil
	}
	return append(seed, f), nil
}

// embeddedWorker is the module this binary embeds, with EPA's vocabulary
// when it has it; nil when it has no module.
func embeddedWorker() *ui.Worker {
	module, err := swFiles.ReadFile("sw/sw.wasm")
	if err != nil {
		return nil
	}
	exec, err := swFiles.ReadFile("sw/wasm_exec.js")
	if err != nil {
		return nil
	}
	epa, _ := swFiles.ReadFile("sw/epa-vehicles.jsonl")
	return &ui.Worker{Module: module, Exec: exec, EPA: epa}
}
