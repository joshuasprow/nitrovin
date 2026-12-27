package ui

import (
	"context"
	"errors"
	"io"
	"log"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
)

// outage is what flakyReads answers a reading with in place of the
// source: the source unavailable for reason, else err, else a panic.
type outage struct {
	reason string
	err    error
}

// flakyReads answers every reading of stock source name with its
// outage, while it has one, and counts them in reads.
type flakyReads struct {
	served
	name  string
	out   *atomic.Pointer[outage]
	reads *atomic.Int32
}

func (s flakyReads) Acceptance(ctx context.Context, req contract.AcceptanceRequest) (contract.Acceptance, error) {
	if slices.Equal(req.Stock, []string{s.name}) {
		s.reads.Add(1)
		if o := s.out.Load(); o != nil {
			switch {
			case o.reason != "":
				return contract.Acceptance{Sources: []contract.AcceptanceSource{{Kind: "live", Name: s.name, Connector: "postgres", Status: contract.StockUnavailable, Reason: o.reason}}}, nil
			case o.err != nil:
				return contract.Acceptance{}, o.err
			}
			panic("the source's reading panics")
		}
	}
	return s.served.Acceptance(ctx, req)
}

// flakyServer is the seed's server whose stock source flakySource has
// the outage o, with a handler that never read it, and how many rows the
// source holds.
func flakyServer(t *testing.T, o outage) (*Handler, flakyReads, int) {
	t.Helper()
	d := embedded(t)
	_, tr := seedServer(t, d, true)
	b := flakyReads{served: served{tr}, name: flakySource, out: new(atomic.Pointer[outage]), reads: new(atomic.Int32)}
	b.out.Store(&o)
	want, err := tr.Acceptance(context.Background(), contract.AcceptanceRequest{Stock: []string{flakySource}, Limit: contract.Value(int32(0))})
	if err != nil {
		t.Fatal(err)
	}
	if want.Total == 0 {
		t.Fatalf("%s holds no rows", flakySource)
	}
	return New(b, log.New(io.Discard, "", 0)), b, want.Total
}

const (
	flakySource = "demo-yard-stock"
	// timedOut is a connector's reason for a query that ran out of time.
	timedOut = "the query ran past its statement timeout, 2000 ms"
)

// of are the reports of stock source name among all.
func of(all []SourceScored, name string) []SourceScored {
	var out []SourceScored
	for _, s := range all {
		if s.Name == name {
			out = append(out, s)
		}
	}
	return out
}

// TestScoreSourcesAgain (#554): a source that is unavailable when the
// server starts, and for eight tries after, is scored by the ninth with
// no request having asked: its bare address opens scored, under the key
// and with the vocabulary choice a server that read it at once keeps.
// The waits between tries start at 5 s, double and stop growing at
// 5 min, all of them asked of the wait handed in, none of the clock. It
// is reported twice: at its first failure, as tried again, and scored;
// the sources beside it are scored before the first wait.
func TestScoreSourcesAgain(t *testing.T) {
	h, b, rows := flakyServer(t, outage{reason: timedOut})
	var waits []time.Duration
	var got []SourceScored
	beside := -1
	h.ScoreSources(context.Background(), func(_ context.Context, d time.Duration) error {
		if waits = append(waits, d); len(waits) == 1 {
			beside = len(got)
		}
		if len(waits) == 8 {
			b.out.Store(nil)
		}
		return nil
	}, func(s SourceScored) { got = append(got, s) })

	s := time.Second
	if want := []time.Duration{5 * s, 10 * s, 20 * s, 40 * s, 80 * s, 160 * s, 300 * s, 300 * s}; !slices.Equal(waits, want) {
		t.Errorf("the waits between tries: %v; want %v", waits, want)
	}
	sources := mustInputs(t, h).Sources
	if len(sources) < 2 || beside != len(sources) {
		t.Errorf("%d of %d sources were reported before the first wait; want each, and two at least", beside, len(sources))
	}
	flaky := of(got, flakySource)
	if len(flaky) != 2 || len(got) != len(sources)+1 || got[len(got)-1].Name != flakySource {
		t.Fatalf("reported %+v; want every source once and %s once more, last", got, flakySource)
	}
	if f := flaky[0]; f.Err == nil || !f.Again || f.Err.Error() != flakySource+" postgres unavailable: "+timedOut {
		t.Errorf("its first report: %+v; want unavailable with its reason, and tried again", f)
	}
	if f := flaky[1]; f.Err != nil || f.Again || f.Rows != rows {
		t.Errorf("its last report: %+v; want its %d rows scored", f, rows)
	}
	for _, o := range got {
		if o.Name != flakySource && (o.Err != nil || o.Again || o.Rows == 0) {
			t.Errorf("the source beside it: %+v; want scored", o)
		}
	}
	key := sourceQuery(t, h, flakySource).Encode()
	once, _ := seedServer(t, embedded(t), true)
	if want := sourceQuery(t, once, flakySource).Encode(); key != want {
		t.Errorf("its score is kept under %s; a server that read it at once keeps %s", key, want)
	}
	kept := h.kept.get(key)
	if kept == nil || kept.unread != "" || kept.total != rows {
		t.Fatalf("the score kept under its bare address's key: %+v; want its %d rows", kept, rows)
	}
	if body := get(t, h, "/inventory?source="+flakySource); strings.Contains(body, notScored) || !strings.Contains(body, `<p class="fx-of">`+count(rows)+` `) {
		t.Errorf("its page, with no request having scored it: not scored yet %t; want its %s rows scored", strings.Contains(body, notScored), count(rows))
	}
	if h.kept.get(key) != kept {
		t.Error("a plain visit took another score")
	}
}

// TestScoreSourcesAgainEnds (#554): a context that ends while
// ScoreSources waits to try again ends it: it returns, having read
// nothing more and reported nothing more, as it does when the wait
// answers an error.
func TestScoreSourcesAgainEnds(t *testing.T) {
	h, b, _ := flakyServer(t, outage{reason: timedOut})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waiting, done := make(chan struct{}), make(chan struct{})
	var reported atomic.Int32
	go func() {
		defer close(done)
		h.ScoreSources(ctx, func(ctx context.Context, _ time.Duration) error {
			close(waiting)
			<-ctx.Done()
			return ctx.Err()
		}, func(SourceScored) { reported.Add(1) })
	}()
	<-waiting
	reads, reports := b.reads.Load(), reported.Load()
	cancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second): // a guard: never waited out when ScoreSources ends
		t.Fatal("ScoreSources did not return once its context ended in the wait")
	}
	if b.reads.Load() != reads || reported.Load() != reports {
		t.Errorf("after its context ended in the wait: %d readings and %d reports more; want none", b.reads.Load()-reads, reported.Load()-reports)
	}
	if h.kept.get(sourceQuery(t, h, flakySource).Encode()) != nil {
		t.Error("a score is kept of the source that was never read")
	}

	// A wait that answers an error ends it too, and one that lets the
	// time pass after the context ended reads nothing.
	for _, c := range []struct {
		name string
		wait func(context.CancelFunc) error
	}{
		{"the wait answers an error", func(context.CancelFunc) error { return errors.New("no wait") }},
		{"the context ends as the wait passes", func(cancel context.CancelFunc) error { cancel(); return nil }},
	} {
		h, b, _ := flakyServer(t, outage{reason: timedOut})
		ctx, cancel := context.WithCancel(context.Background())
		waits, reads := 0, int32(0)
		h.ScoreSources(ctx, func(context.Context, time.Duration) error {
			waits++
			reads = b.reads.Load()
			return c.wait(cancel)
		}, func(SourceScored) {})
		cancel()
		if waits != 1 || b.reads.Load() != reads {
			t.Errorf("%s: %d waits, %d readings after the first; want one wait and no reading", c.name, waits, b.reads.Load()-reads)
		}
	}
}

// TestScoreSourcesNotAgain (#554): what no later reading clears is not
// tried again: a source that cannot list its rows, a refusal and a
// panic are each reported once, as not tried again, with no wait asked
// for, and the sources beside are scored.
func TestScoreSourcesNotAgain(t *testing.T) {
	for _, c := range []struct {
		name string
		out  outage
		want string
	}{
		{"a source that cannot list its rows", outage{reason: contract.AcceptanceCannotList}, flakySource + " postgres unavailable: " + contract.AcceptanceCannotList},
		{"a refusal", outage{err: errors.New("refused: no such vocabulary")}, "refused: no such vocabulary"},
		{"a panic", outage{}, "panic: the source's reading panics"},
	} {
		h, b, _ := flakyServer(t, c.out)
		var got []SourceScored
		h.ScoreSources(context.Background(), func(context.Context, time.Duration) error {
			t.Errorf("%s: a wait to try again is asked for", c.name)
			return errors.New("no wait")
		}, func(s SourceScored) { got = append(got, s) })
		flaky := of(got, flakySource)
		if len(flaky) != 1 || flaky[0].Err == nil || flaky[0].Again || !strings.HasPrefix(flaky[0].Err.Error(), c.want) {
			t.Errorf("%s: reported %+v; want once, not tried again, with %q", c.name, flaky, c.want)
		}
		if sources := mustInputs(t, h).Sources; len(got) != len(sources) {
			t.Errorf("%s: %d reports of %d sources; want one each", c.name, len(got), len(sources))
		}
		for _, o := range got {
			if o.Name != flakySource && (o.Err != nil || o.Rows == 0) {
				t.Errorf("%s: the source beside it: %+v; want scored", c.name, o)
			}
		}
		reads := b.reads.Load()
		b.out.Store(nil)
		if key := sourceQuery(t, h, flakySource).Encode(); h.kept.get(key) != nil {
			t.Errorf("%s: a score is kept of the source", c.name)
		}
		if reads == 0 {
			t.Errorf("%s: the source was never read", c.name)
		}
	}
}

// TestScoreSourcesAgainAsked (#554): Score it, pressed while
// ScoreSources waits to try a source again, scores it; the try that
// follows finds that score kept under the source's bare address's key
// and reads nothing of the source: no second reading, no second report,
// and no wait after.
func TestScoreSourcesAgainAsked(t *testing.T) {
	h, b, rows := flakyServer(t, outage{reason: timedOut})
	var got []SourceScored
	waits, reads := 0, int32(0)
	var asked *stockScore
	h.ScoreSources(context.Background(), func(context.Context, time.Duration) error {
		if waits++; waits > 1 {
			return errors.New("no second wait")
		}
		b.out.Store(nil) // the source is back, and someone presses Score it
		if body := get(t, h, "/inventory?source="+flakySource+"&score=1"); strings.Contains(body, notScored) {
			t.Error("Score it, pressed in the wait, did not score the source")
		}
		asked = h.kept.get(sourceQuery(t, h, flakySource).Encode())
		reads = b.reads.Load()
		return nil
	}, func(s SourceScored) { got = append(got, s) })

	if waits != 1 {
		t.Errorf("%d waits; want one: the source a request scored is tried no more", waits)
	}
	if asked == nil || asked.unread != "" || asked.total != rows {
		t.Fatalf("the score Score it took in the wait: %+v; want its %d rows", asked, rows)
	}
	if n := b.reads.Load() - reads; n != 0 {
		t.Errorf("%d readings of the source after a request scored it; want none", n)
	}
	if kept := h.kept.get(sourceQuery(t, h, flakySource).Encode()); kept != asked {
		t.Errorf("the score kept is %p; want the one the request took, %p", kept, asked)
	}
	if flaky := of(got, flakySource); len(flaky) != 1 || flaky[0].Err == nil || !flaky[0].Again {
		t.Errorf("reported %+v; want its first failure alone", flaky)
	}
}
