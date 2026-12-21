package decoder

import (
	"os"
	"testing"
	"unsafe"

	"github.com/joshuasprow/nitrovin-data/pkg/artifact"
)

// indexBudget bounds the heap of an engine's pattern index and charsets,
// which it builds whole at load and holds while it lives: 2026_11's take
// 20.6 MiB. Compiling a key once for each VinSchema that holds it, as the
// lazily built index did, took 97 MiB for the pattern index and 13 MiB for
// the charsets.
const indexBudget = 24 << 20

// TestIndexBudget holds the engine's indexes under indexBudget, counting
// the memory behind every slice they keep. A matcher's like string is a
// view into the artifact and costs nothing; a regexp, which no key of the
// month needs, is not counted.
func TestIndexBudget(t *testing.T) {
	path := os.Getenv("NITROVIN_ARTIFACT")
	if path == "" {
		t.Skip("NITROVIN_ARTIFACT not set: no artifact to index")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	a, err := artifact.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	e := newEngine(a)
	x, c := e.patterns, e.charsets

	patterns := sliceBytes(x.matchers) + sliceBytes(x.likes) + sliceBytes(x.groups) +
		sliceBytes(x.rows) + sliceBytes(x.formula) + sliceBytes(x.groupsAt) + sliceBytes(x.formulaAt)
	for _, ms := range [][]keyMatcher{x.matchers, x.likes} {
		for i := range ms {
			patterns += sliceBytes(ms[i].sets)
		}
	}
	charsets := sliceBytes(c.sets) + sliceBytes(c.ids) + sliceBytes(c.at)
	if total := patterns + charsets; total > indexBudget {
		t.Errorf("the indexes take %.1f MiB (patterns %.1f, charsets %.1f), over the %.0f MiB budget",
			mib(total), mib(patterns), mib(charsets), mib(indexBudget))
	}
	t.Logf("%s: patterns %.1f MiB (%d matchers for %d key groups), charsets %.1f MiB (%d sets)",
		a.Month(), mib(patterns), len(x.matchers), len(x.groups)-1, mib(charsets), len(c.sets))
}

// sliceBytes is the memory s's backing array holds.
func sliceBytes[T any](s []T) int {
	var zero T
	return cap(s) * int(unsafe.Sizeof(zero))
}

func mib(n int) float64 { return float64(n) / (1 << 20) }
