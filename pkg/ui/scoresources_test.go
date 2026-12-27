package ui

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// notScored is what a stock source's landing says with no score kept.
const notScored = `<h2 id="score-h">Not scored yet</h2>`

// noSecondTry is a wait that ends ScoreSources where it would wait to
// try a source again.
func noSecondTry(context.Context, time.Duration) error { return errors.New("no second try") }

// scoreAtStart runs h's ScoreSources as a server does, behind its
// requests, and answers what it reported once it is done, without a
// second try.
func scoreAtStart(t *testing.T, h *Handler) []SourceScored {
	t.Helper()
	var out []SourceScored
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ScoreSources(context.Background(), noSecondTry, func(s SourceScored) { out = append(out, s) })
	}()
	<-done
	return out
}

// TestScoreSources (#545): a server that scored its stock sources as it
// started answers a source's bare address scored, with no request having
// asked (score=1): the score Score it takes of the same address, kept
// under the key that address reads, each source's reported with its
// rows. Before it, the page says the source is not scored yet.
func TestScoreSources(t *testing.T) {
	d := embedded(t)
	h, tr := seedServer(t, d, true)
	sources := mustInputs(t, h).Sources
	if len(sources) < 2 {
		t.Fatalf("the seed loads %d stock sources; want two at least", len(sources))
	}
	for _, src := range sources {
		if body := get(t, h, "/inventory?source="+src.Name); !strings.Contains(body, notScored) {
			t.Fatalf("%s, before the server scored it: its page does not say it is not scored yet", src.Name)
		}
	}

	got := scoreAtStart(t, h)
	if len(got) != len(sources) {
		t.Fatalf("ScoreSources reported %d sources; want %d: %+v", len(got), len(sources), got)
	}
	asked, _ := seedServer(t, d, true)
	for i, src := range sources {
		want, err := tr.Acceptance(context.Background(), contract.AcceptanceRequest{Stock: []string{src.Name}, Limit: contract.Value(int32(0))})
		if err != nil {
			t.Fatal(err)
		}
		if s := got[i]; s.Name != src.Name || s.Err != nil || s.Rows != want.Total || want.Total == 0 {
			t.Errorf("source %d: reported %+v; want %s with its %d rows and no error", i, s, src.Name, want.Total)
		}
		kept := h.kept.get(sourceQuery(t, h, src.Name).Encode())
		if kept == nil {
			t.Fatalf("%s: no score is kept under its bare address's key", src.Name)
		}
		status, _, body := response(t, h, "GET", "/inventory?source="+src.Name, nil)
		if status != http.StatusOK || strings.Contains(body, notScored) || !strings.Contains(body, `<p class="fx-of">`+count(want.Total)+` `) {
			t.Errorf("%s, once the server scored it: %d, not scored yet %t; want its %s rows scored", src.Name, status, strings.Contains(body, notScored), count(want.Total))
		}
		if h.kept.get(sourceQuery(t, h, src.Name).Encode()) != kept {
			t.Errorf("%s: a plain visit took another score", src.Name)
		}
		// It is the score Score it takes.
		if a, b := heldOf(body), heldOf(get(t, asked, "/inventory?source="+src.Name+"&score=1")); len(a) == 0 || !slices.Equal(a, b) {
			t.Errorf("%s: scored at start %+v; Score it scores %+v", src.Name, a, b)
		}
	}

	// A context that has ended scores nothing.
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	idle, _ := seedServer(t, d, true)
	idle.ScoreSources(ended, noSecondTry, func(s SourceScored) { t.Errorf("after its context ended, ScoreSources reported %+v", s) })
	if idle.kept.get(sourceQuery(t, idle, sources[0].Name).Encode()) != nil {
		t.Error("after its context ended, ScoreSources kept a score")
	}
}

// heldReads holds each whole reading of stock source name at its start,
// telling entered, until release closes; reads counts them.
type heldReads struct {
	served
	name    string
	armed   *atomic.Bool
	reads   *atomic.Int32
	entered chan struct{}
	release chan struct{}
}

func (s heldReads) Acceptance(ctx context.Context, req contract.AcceptanceRequest) (contract.Acceptance, error) {
	if s.armed.Load() && slices.Equal(req.Stock, []string{s.name}) {
		s.reads.Add(1)
		s.entered <- struct{}{}
		<-s.release
	}
	return s.served.Acceptance(ctx, req)
}

// TestScoreSourcesOneReading (#545): while the server's own score of a
// source is being read, a score asked for of the same source and choice
// reads nothing: it waits for that reading and is answered its score,
// the one kept. Score it afterwards reads the source anew.
func TestScoreSourcesOneReading(t *testing.T) {
	d := embedded(t)
	_, tr := seedServer(t, d, true)
	const name = "demo-yard-stock"
	b := heldReads{served: served{tr}, name: name, armed: new(atomic.Bool), reads: new(atomic.Int32), entered: make(chan struct{}), release: make(chan struct{})}
	h := New(b, log.New(io.Discard, "", 0))
	// What a visit guesses of the source is read before the score is.
	input, err := h.landingSource(map[string][]string{"source": {name}}, mustInputs(t, h))
	if err != nil {
		t.Fatal(err)
	}
	key := input.query.Encode()
	b.armed.Store(true)

	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ScoreSources(context.Background(), noSecondTry, func(SourceScored) {})
	}()
	<-b.entered // the server's own reading is under way
	f, mine := h.kept.fly(key)
	if mine {
		t.Fatal("a score asked for while the server's own is being read starts a second reading")
	}
	b.armed.Store(false) // every reading after it is read as it is
	// Score it, pressed meanwhile, is answered the score kept: the one
	// it waited for, or its own when it asks after that one landed.
	asked := make(chan *stockScore)
	go func() {
		s, err := h.scoreStock(context.Background(), input, true)
		if err != nil {
			t.Error(err)
		}
		asked <- s
	}()
	close(b.release)
	<-f.done
	if f.err != nil || f.s == nil || f.s.unread != "" {
		t.Fatalf("the reading waited for came to %+v, %v; want the source's score", f.s, f.err)
	}
	s := <-asked
	<-done
	kept := h.kept.get(key)
	if kept == nil || s != kept {
		t.Fatalf("the score asked for meanwhile is %p; want the one kept, %p", s, kept)
	}
	before := b.reads.Load()
	b.armed.Store(true)
	go func() { <-b.entered }()
	if body := get(t, h, "/inventory?source="+name+"&score=1"); strings.Contains(body, notScored) || h.kept.get(key) == kept || b.reads.Load() != before+1 {
		t.Errorf("Score it after the server's own score: %d readings more, the same score kept %t; want the source read once more", b.reads.Load()-before, h.kept.get(key) == kept)
	}
}

// TestScoreSourcesUnread (#545): a source that cannot be read when the
// server starts, a connector with nothing to connect to, is reported
// once with the source's own reason and keeps no score and no guess of
// its vocabulary choice; the server answers, its page as it was, not
// scored yet, and the source beside it is scored.
func TestScoreSourcesUnread(t *testing.T) {
	var paths []string
	for _, f := range seedFiles(t, false) {
		paths = append(paths, f.Path)
	}
	paths = append(paths, filepath.Join("testdata", "story", "fit"), filepath.Join("testdata", "story", "down"))
	files, err := vocab.Open(paths...)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nitrovin.NewTranslator(embedded(t), files...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	h := New(served{tr}, log.New(io.Discard, "", 0))

	got := scoreAtStart(t, h)
	var down, up []SourceScored
	for _, s := range got {
		if s.Name == "story-live" {
			down = append(down, s)
		} else {
			up = append(up, s)
		}
	}
	if len(down) != 1 || down[0].Err == nil || !strings.HasPrefix(down[0].Err.Error(), "story-live postgres unavailable: ") || down[0].Rows != 0 {
		t.Fatalf("the source that cannot be read: reported %+v; want once, unavailable with its reason", down)
	}
	if len(up) != 1 || up[0].Name != "story-shelf" || up[0].Err != nil || up[0].Rows == 0 {
		t.Errorf("the source beside it: reported %+v; want story-shelf scored", up)
	}
	if _, ok := h.choices.Load("story-live"); ok {
		t.Error("a vocabulary choice guessed of no rows is kept for the source that could not be read")
	}
	if h.kept.get(sourceQuery(t, h, "story-live").Encode()) != nil {
		t.Error("a score is kept of the source that could not be read")
	}
	status, _, body := response(t, h, "GET", "/inventory?source=story-live", nil)
	if status != http.StatusOK || !strings.Contains(body, notScored) || !strings.Contains(body, `>Score it</button>`) {
		t.Errorf("the page of the source that could not be read: %d; want 200, not scored yet, and Score it\n%s", status, body)
	}
	if body := get(t, h, "/inventory?source=story-shelf"); strings.Contains(body, notScored) {
		t.Error("the page of the source beside it is not scored")
	}
}
