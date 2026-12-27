package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/stock/pg"
	"github.com/joshuasprow/nitrovin/pkg/ui"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// notScored is what a stock source's page says with no score kept.
const notScored = `<h2 id="score-h">Not scored yet</h2>`

// startScores are the lines serve writes of the scores it takes as it
// starts (scoreSources), which come after its first line whenever it
// loaded a stock source.
var startScores = regexp.MustCompile(`(?m)^nitrovin: (scored|did not score) \S+ at start: .*\n`)

// TestScoreAtStart (#545): serve's start-up score, run over the API's
// pages as serve runs it, leaves each stock source's bare address
// scored, with no request having asked, and says each score in one line.
// Over connectors whose database refuses connections it leaves the
// server answering and each source's page not scored yet, and says each
// failure once, with the source's own reason, that it is tried again
// (#554), and nothing of its DSN.
func TestScoreAtStart(t *testing.T) {
	fixtureData(t)
	d, err := nitrovin.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close() // nothing listens there now
	getenv := func(k string) string {
		if k == "NITROVIN_STOCK_DSN" {
			return "postgres://stockuser:hunter2@" + addr + "/stockdb?sslmode=disable"
		}
		return ""
	}
	sources := []string{"shelf-annex", "shelf-stock", "yard-stock"}
	for _, c := range []struct {
		name, stock string
		scored      bool
	}{
		{"stock files", stockFixture, true},
		{"connectors that are down", liveFixture, false},
	} {
		files, err := vocab.Open(fixture, fitmentFixture, c.stock, profileFixture, acceptanceFixture)
		if err != nil {
			t.Fatal(err)
		}
		tr, err := nitrovin.NewTranslatorWith(d, nitrovin.TranslatorConfig{Connect: pg.Connect(getenv)}, files...)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(tr.Close)
		a, err := newAPI(loaded{d, tr}, log.New(io.Discard, "", 0), io.Discard, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(a)
		defer srv.Close()
		page := func(source string) (int, string) {
			t.Helper()
			resp, err := http.Get(srv.URL + "/inventory?source=" + source)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, string(body)
		}
		if c.scored {
			// Before serve scores it, the page says so.
			if status, body := page("yard-stock"); status != http.StatusOK || !strings.Contains(body, notScored) {
				t.Fatalf("%s: yard-stock's page before the start-up score: %d, not scored yet %t", c.name, status, strings.Contains(body, notScored))
			}
		}

		var info, warn bytes.Buffer
		done := make(chan struct{})
		go func() {
			defer close(done)
			// The start-up score ends where it would wait to try again.
			wait := func(context.Context, time.Duration) error { return errors.New("no second try") }
			scoreSources(context.Background(), a.ui, wait, log.New(&info, "nitrovin: ", 0), log.New(&warn, "nitrovin: ", 0))
		}()
		<-done

		said, silent, line := info.String(), warn.String(), `scored %s at start: \d+ rows, in \S+`
		if !c.scored {
			said, silent, line = silent, said, `did not score %[1]s at start: %[1]s postgres unavailable: the database is unreachable; it is tried again until it is scored`
		}
		want := "^"
		for _, s := range sources {
			want += "nitrovin: " + strings.ReplaceAll(strings.ReplaceAll(line, "%[1]s", s), "%s", s) + "\n"
		}
		if !regexp.MustCompile(want+"$").MatchString(said) || silent != "" {
			t.Errorf("%s: the start-up score said\n%s\nand, to the other log,\n%s\nwant\n%s\nand nothing", c.name, said, silent, want)
		}
		showsNoSecret(t, c.name, said)
		for _, s := range sources {
			if status, body := page(s); status != http.StatusOK || strings.Contains(body, notScored) == c.scored {
				t.Errorf("%s: %s's page after the start-up score: %d, not scored yet %t; want 200 and %t", c.name, s, status, strings.Contains(body, notScored), !c.scored)
			}
		}
		resp, err := http.Get(srv.URL + "/v1/info")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: /v1/info after the start-up score: %d", c.name, resp.StatusCode)
		}
	}
}

// timedOutReads is the pages' backend whose every reading of stock
// source name finds it unavailable, its query out of time, while down
// is set.
type timedOutReads struct {
	ui.Backend
	name string
	down *atomic.Bool
}

func (b timedOutReads) Acceptance(ctx context.Context, req contract.AcceptanceRequest) (contract.Acceptance, error) {
	if b.down.Load() && slices.Equal(req.Stock, []string{b.name}) {
		return contract.Acceptance{Sources: []contract.AcceptanceSource{{Kind: "live", Name: b.name, Connector: "postgres", Status: contract.StockUnavailable, Reason: "the query ran past its statement timeout, 2000 ms"}}}, nil
	}
	return b.Backend.Acceptance(ctx, req)
}

// TestScoreAtStartAgain (#554): a stock source whose reading runs out of
// time as serve starts, and at three tries after, is scored by the
// fourth with no request having asked. serve says so in two lines: one
// warning at the first failure, with the source's reason and that it is
// tried again, and its score, after the scores of the sources beside
// it; the tries between say nothing. It waits 5 s, 10 s and 20 s
// between them, by the wait it is handed.
func TestScoreAtStartAgain(t *testing.T) {
	fixtureData(t)
	d, err := nitrovin.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	files, err := vocab.Open(fixture, fitmentFixture, stockFixture, profileFixture, acceptanceFixture)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nitrovin.NewTranslator(d, files...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	b := timedOutReads{Backend: pages{loaded{d, tr}}, name: "shelf-annex", down: new(atomic.Bool)}
	b.down.Store(true)
	h := ui.New(b, log.New(io.Discard, "", 0))

	var info, warn bytes.Buffer
	var waits []time.Duration
	scoreSources(context.Background(), h, func(_ context.Context, d time.Duration) error {
		if waits = append(waits, d); len(waits) == 3 {
			b.down.Store(false)
		}
		return nil
	}, log.New(&info, "nitrovin: ", 0), log.New(&warn, "nitrovin: ", 0))

	if want := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second}; !slices.Equal(waits, want) {
		t.Errorf("the waits between tries: %v; want %v", waits, want)
	}
	if got, want := warn.String(), "nitrovin: did not score shelf-annex at start: shelf-annex postgres unavailable: the query ran past its statement timeout, 2000 ms; it is tried again until it is scored\n"; got != want {
		t.Errorf("the warnings:\n%s\nwant, once,\n%s", got, want)
	}
	want := regexp.MustCompile(`^nitrovin: scored shelf-stock at start: \d+ rows, in \S+
nitrovin: scored yard-stock at start: \d+ rows, in \S+
nitrovin: scored shelf-annex at start: \d+ rows, in \S+
$`)
	if got := info.String(); !want.MatchString(got) {
		t.Errorf("the scores:\n%s\nwant\n%s", got, want)
	}
	if got := startScores.ReplaceAllString(info.String()+warn.String(), ""); got != "" {
		t.Errorf("lines startScores does not know:\n%s", got)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/inventory?source=shelf-annex", nil))
	if body := rec.Body.String(); rec.Code != http.StatusOK || strings.Contains(body, notScored) {
		t.Errorf("shelf-annex's page after the start-up score: %d, not scored yet %t; want 200 and scored", rec.Code, strings.Contains(body, notScored))
	}
}

// TestScoreAtStartWait (#554): serve's wait between tries ends with its
// context, however long is left of it, and otherwise once its time has
// passed.
func TestScoreAtStartWait(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := waitFor(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("a wait of an hour whose context ended: %v; want %v", err, context.Canceled)
	}
	if err := waitFor(context.Background(), 0); err != nil {
		t.Errorf("a wait of no time: %v; want nil", err)
	}
}

// TestServeScoreAtStart (#545): the built binary, serving stock files,
// scores each by itself behind its listener: a source's bare address,
// asked until it answers scored and never with score=1, does, and each
// score is one line on stderr.
func TestServeScoreAtStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stops the server with SIGINT")
	}
	fixtureData(t)
	srv := startServe(t, nil, "--vocab", fixture, "--vocab", fitmentFixture, "--vocab", stockFixture, "--vocab", profileFixture, "--vocab", acceptanceFixture, "--addr", "127.0.0.1:0")
	base := "http://127.0.0.1:" + srv.port
	for _, source := range []string{"yard-stock", "shelf-stock", "shelf-annex"} {
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			resp, err := client.Get(base + "/inventory?source=" + source)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("%s's page: %d\n%s", source, resp.StatusCode, body)
			}
			if !strings.Contains(string(body), notScored) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s's page never answered scored", source)
			}
		}
	}
	if err := srv.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	<-srv.done
	if err := srv.cmd.Wait(); err != nil {
		t.Errorf("serve after SIGINT: %v; want exit 0", err)
	}
	want := regexp.MustCompile(`^nitrovin: scored shelf-annex at start: \d+ rows, in \S+
nitrovin: scored shelf-stock at start: \d+ rows, in \S+
nitrovin: scored yard-stock at start: \d+ rows, in \S+
$`)
	if got := srv.stderr.String(); !want.MatchString(got) {
		t.Errorf("serve's stderr after its first line:\n%s\nwant\n%s", got, want)
	}
}
