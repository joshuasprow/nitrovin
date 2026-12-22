package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/ui"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// busyProblem fails t unless err is a #busy problem with a retry_after.
func busyProblem(t *testing.T, err error) {
	t.Helper()
	p, ok := errors.AsType[*contract.Problem](err)
	if !ok || p.Type != contract.Busy || p.Status != http.StatusServiceUnavailable || p.RetryAfter < 1 {
		t.Fatalf("want a #busy problem with retry_after, got %v", err)
	}
}

// waitQueued waits until g has n batches waiting.
func waitQueued(t *testing.T, g *admission, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for g.queued() != n {
		if time.Now().After(deadline) {
			t.Fatalf("%d batches wait, want %d", g.queued(), n)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestAdmissionQueuesFirstComeFirstServed(t *testing.T) {
	g := newAdmission(10, time.Minute)
	first, err := g.acquire(t.Context(), 6)
	if err != nil {
		t.Fatal(err)
	}
	admitted := make(chan int64, 2)
	take := func(n int64) {
		release, err := g.acquire(t.Context(), n)
		if err != nil {
			t.Error(err)
			return
		}
		admitted <- n
		release()
	}
	go take(6)
	waitQueued(t, g, 1)
	go take(3) // it fits beside the first, but waits behind the 6
	waitQueued(t, g, 2)
	select {
	case n := <-admitted:
		t.Fatalf("a batch of %d went ahead of the queue", n)
	case <-time.After(20 * time.Millisecond):
	}
	first()
	if a, b := <-admitted, <-admitted; a+b != 9 {
		t.Fatalf("admitted %d and %d, want 6 and 3", a, b)
	}
}

func TestAdmissionRefusesBusyAfterItsWait(t *testing.T) {
	g := newAdmission(10, 20*time.Millisecond)
	release, _ := g.acquire(t.Context(), 10)
	defer release()
	_, err := g.acquire(t.Context(), 1)
	busyProblem(t, err)
	if g.queued() != 0 {
		t.Fatalf("%d batches wait after the refusal", g.queued())
	}
}

func TestAdmissionRefusesAFullQueueAtOnce(t *testing.T) {
	g := newAdmission(1, time.Minute)
	release, _ := g.acquire(t.Context(), 1)
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for range admitQueue {
		go g.acquire(ctx, 1)
	}
	waitQueued(t, g, admitQueue)
	start := time.Now()
	_, err := g.acquire(t.Context(), 1)
	busyProblem(t, err)
	if took := time.Since(start); took > time.Second {
		t.Fatalf("a full queue made the batch wait %s", took)
	}
}

func TestAdmissionCancelledHeadLetsTheNextIn(t *testing.T) {
	g := newAdmission(10, time.Minute)
	first, _ := g.acquire(t.Context(), 5)
	ctx, cancel := context.WithCancel(t.Context())
	gone := make(chan error)
	go func() { _, err := g.acquire(ctx, 10); gone <- err }() // the head, too heavy for now
	waitQueued(t, g, 1)
	next := make(chan struct{})
	go func() { release, _ := g.acquire(t.Context(), 5); release(); close(next) }() // fits, but queued behind it
	waitQueued(t, g, 2)
	cancel()
	busyProblem(t, <-gone)
	select {
	case <-next:
	case <-time.After(5 * time.Second):
		t.Fatal("the batch behind a cancelled head was never admitted")
	}
	first()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.used != 0 || len(g.queue) != 0 {
		t.Fatalf("%d bytes held, %d batches waiting after every release", g.used, len(g.queue))
	}
}

func TestAdmissionRunsAnOversizedBatchAlone(t *testing.T) {
	g := newAdmission(10, time.Minute)
	release, err := g.acquire(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { r, _ := g.acquire(t.Context(), 1); r(); close(done) }()
	waitQueued(t, g, 1) // nothing runs beside it
	release()
	release() // a second release gives back nothing more
	<-done
	if g.used != 0 {
		t.Fatalf("%d bytes held after every release", g.used)
	}
}

func TestNilAdmissionAdmitsEverything(t *testing.T) {
	var g *admission
	release, err := g.acquire(t.Context(), math.MaxInt64)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if newAdmission(0, time.Second) != nil {
		t.Fatal("a budget of 0 bytes is an admission; want none")
	}
}

func TestParseBudget(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int64
	}{{"", -1}, {"auto", -1}, {"0", 0}, {"1024", 1024}, {"512MiB", 512 << 20}, {"2GiB", 2 << 30}, {"64KiB", 64 << 10}, {"10B", 10}} {
		if got, err := parseBudget(c.in); err != nil || got != c.want {
			t.Errorf("parseBudget(%q) = %d, %v; want %d", c.in, got, err, c.want)
		}
	}
	for _, in := range []string{"512M", "-1", "1.5GiB", "lots", "9999999TiB"} {
		if _, err := parseBudget(in); err == nil {
			t.Errorf("parseBudget(%q): no error", in)
		}
	}
}

func TestSetMemoryLimit(t *testing.T) {
	prev := debug.SetMemoryLimit(-1)
	t.Cleanup(func() { debug.SetMemoryLimit(prev) })
	dir := t.TempDir()
	memoryMax := filepath.Join(dir, "memory.max")
	noenv := func(string) string { return "" }

	if err := os.WriteFile(memoryMax, []byte("268435456\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	limit, from := setMemoryLimit(noenv, memoryMax)
	if want := int64(268435456 / 10 * 7); limit != want || debug.SetMemoryLimit(-1) != want {
		t.Errorf("a 256 MiB cgroup: limit %d (%s), runtime's %d; want %d", limit, from, debug.SetMemoryLimit(-1), want)
	}

	debug.SetMemoryLimit(180 << 20)
	if limit, from := setMemoryLimit(func(k string) string { return map[string]string{"GOMEMLIMIT": "180MiB"}[k] }, memoryMax); limit != 180<<20 || from != "GOMEMLIMIT" {
		t.Errorf("GOMEMLIMIT set: limit %d (%s); want GOMEMLIMIT's", limit, from)
	}

	debug.SetMemoryLimit(math.MaxInt64)
	for _, content := range []string{"max\n", ""} {
		os.WriteFile(memoryMax, []byte(content), 0o644)
		if limit, _ := setMemoryLimit(noenv, memoryMax); limit != math.MaxInt64 || debug.SetMemoryLimit(-1) != math.MaxInt64 {
			t.Errorf("memory.max %q: limit %d; want none", content, limit)
		}
	}
	if limit, _ := setMemoryLimit(noenv, filepath.Join(dir, "none")); limit != math.MaxInt64 {
		t.Errorf("no cgroup: limit %d; want none", limit)
	}
}

// stalledDecoder is a service whose batch decodes run until finish is
// closed, saying each start on started.
type stalledDecoder struct {
	decodeService
	started chan struct{}
	finish  chan struct{}
}

func (stalledDecoder) Release() string { return "" }

func (s stalledDecoder) DecodeEach(context.Context, []contract.Request, func(int, contract.Decode) error) error {
	s.started <- struct{}{}
	<-s.finish
	return nil
}

func TestAdmissionClientGoneLeavesTheQueue(t *testing.T) {
	d := stalledDecoder{faulty{}, make(chan struct{}, 2), make(chan struct{})}
	g := newAdmission(decodeBatchCost(make([]contract.Request, 1)), time.Minute)
	a, err := newAPI(d, log.New(io.Discard, "", 0), io.Discard, "", g)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a)
	defer srv.Close()
	defer close(d.finish) // before the server closes, which waits for the decode
	post := func(ctx context.Context) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/v1/decode", strings.NewReader(`[{"vin":"1HGCM82633A004352"}]`))
		if res, err := http.DefaultClient.Do(req); err == nil {
			res.Body.Close()
		}
	}
	go post(t.Context()) // admitted, decoding until finish
	<-d.started
	ctx, cancel := context.WithCancel(t.Context())
	go post(ctx)
	waitQueued(t, g, 1)
	cancel()
	waitQueued(t, g, 0)
}

// TestBatchesAreAdmitted fills the batch budget and expects #busy from
// every surface that runs a batch: each POST batch route and MCP's
// acceptance, on both listeners, and a page that scores. A new batch
// route that goes around the budget answers instead, and fails here.
func TestBatchesAreAdmitted(t *testing.T) {
	d, err := nitrovin.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	seed, err := ui.Seed()
	if err != nil {
		t.Fatal(err)
	}
	files, err := vocab.OpenWith(seed)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := nitrovin.NewTranslator(d, files...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	g := newAdmission(1<<40, time.Millisecond)
	full, _ := g.acquire(t.Context(), 1<<40)
	defer full()
	public, err := newAPI(loaded{d, tr}, log.New(io.Discard, "", 0), io.Discard, "", g)
	if err != nil {
		t.Fatal(err)
	}
	internal, err := public.internalAPI(io.Discard, nil)
	if err != nil {
		t.Fatal(err)
	}
	const vin = "1HGCM82633A004352"
	acceptance := `{"rows":[{"vin":"` + vin + `","part_code":"DEMO-ALT"}]}`
	cases := []struct{ name, target, body string }{
		{"decode", "/v1/decode", `[{"vin":"` + vin + `"}]`},
		{"translate", "/v1/translate", `[{"from":"` + vin + `"}]`},
		{"fit", "/v1/fit", `[{"from":"` + vin + `"}]`},
		{"fit stock_rows=once", "/v1/fit?stock_rows=once", `[{"from":"` + vin + `"}]`},
		{"acceptance", "/v1/acceptance", acceptance},
		{"mcp acceptance", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"acceptance","arguments":` + acceptance + `}}`},
	}
	for _, listener := range []struct {
		name string
		h    http.Handler
	}{{"public", public}, {"internal", internal}} {
		for _, c := range cases {
			r := httptest.NewRequest(http.MethodPost, "http://localhost"+c.target, strings.NewReader(c.body))
			r.Header = mcpHeader.Clone()
			w := httptest.NewRecorder()
			listener.h.ServeHTTP(w, r)
			body := w.Body.String()
			if c.target == "/mcp" {
				var res struct {
					Result struct {
						IsError bool
						Content []struct{ Text string }
					}
				}
				if err := json.Unmarshal([]byte(body), &res); err != nil || !res.Result.IsError || len(res.Result.Content) != 1 {
					t.Errorf("%s, %s: %d %s; want a #busy refusal", listener.name, c.name, w.Code, body)
					continue
				}
				body = res.Result.Content[0].Text
			} else if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "1" {
				t.Errorf("%s, %s: %d, Retry-After %q; want 503 and 1", listener.name, c.name, w.Code, w.Header().Get("Retry-After"))
			}
			var p contract.Problem
			if err := json.Unmarshal([]byte(body), &p); err != nil || p.Type != contract.Busy || p.RetryAfter != 1 {
				t.Errorf("%s, %s: %s; want #busy with retry_after 1", listener.name, c.name, body)
			}
		}
	}

	// The Demo Yard's landing scores it, and says in its page why it
	// cannot; once there is room it scores it: the refusal is not kept.
	page := func() (int, string) {
		w := httptest.NewRecorder()
		public.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://localhost/inventory?demo=demo-yard", nil))
		return w.Code, w.Body.String()
	}
	const busy = "the server is busy with other batches"
	if code, body := page(); code != http.StatusOK || !strings.Contains(body, busy) {
		t.Errorf("the Demo Yard with the batch budget full: %d, saying %q: %t; want 200 saying so", code, busy, strings.Contains(body, busy))
	}
	// The lanes' fragment refuses with the busy page, which says when to
	// ask again.
	w := httptest.NewRecorder()
	public.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://localhost/ui/landing/lanes?demo=demo-yard", nil))
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "1" {
		t.Errorf("the Demo Yard's lanes with the batch budget full: %d, Retry-After %q; want 503, 1", w.Code, w.Header().Get("Retry-After"))
	}
	full()
	if code, body := page(); code != http.StatusOK || strings.Contains(body, busy) {
		t.Errorf("the Demo Yard with room: %d, saying %q: %t; want 200, scored", code, busy, strings.Contains(body, busy))
	}
}

// TestBusyExposesRetryAfter: with --cors, a #busy refusal lets the
// calling page's script read its Retry-After.
func TestBusyExposesRetryAfter(t *testing.T) {
	g := newAdmission(1<<30, time.Millisecond)
	full, _ := g.acquire(t.Context(), 1<<30)
	defer full()
	a, err := newAPI(faulty{}, log.New(io.Discard, "", 0), io.Discard, "*", g)
	if err != nil {
		t.Fatal(err)
	}
	for target, body := range map[string]string{"/v1/decode": `[{"vin":"1HGCM82633A004352"}]`, "/v1/fit": `[{"from":"1HGCM82633A004352"}]`} {
		r := httptest.NewRequest(http.MethodPost, "http://localhost"+target, strings.NewReader(body))
		r.Header.Set("Origin", "https://elsewhere.example")
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		h := w.Header()
		if w.Code != http.StatusServiceUnavailable || h.Get("Retry-After") != "1" || h.Get("Access-Control-Expose-Headers") != "Retry-After" {
			t.Errorf("POST %s: %d, Retry-After %q, Access-Control-Expose-Headers %q; want 503, 1, Retry-After", target, w.Code, h.Get("Retry-After"), h.Get("Access-Control-Expose-Headers"))
		}
	}
}

// panickyFitter is a service whose batch fits panic.
type panickyFitter struct{ faulty }

func (panickyFitter) FitBatch(context.Context, []contract.FitRequest) ([]contract.Fit, error) {
	panic("injected fault")
}

// TestFitPanicGivesBackItsWeight: a fit batch that panics leaves the
// budget as it found it, and the next batch is admitted at once.
func TestFitPanicGivesBackItsWeight(t *testing.T) {
	g := newAdmission(1<<30, time.Minute)
	a, err := newAPI(panickyFitter{}, log.New(io.Discard, "", 0), io.Discard, "", g)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "http://localhost/v1/fit", strings.NewReader(`[{"from":"1HGCM82633A004352"}]`)))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("a panicking fit: %d; want 500", w.Code)
	}
	g.mu.Lock()
	used := g.used
	g.mu.Unlock()
	if used != 0 {
		t.Fatalf("%d bytes held after a fit panicked", used)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	release, err := g.acquire(ctx, 1<<30)
	if err != nil {
		t.Fatalf("the next batch after the panic: %v", err)
	}
	release()
}

// TestBodyTimeout: a body that does not arrive within the server's read
// timeout is answered 408 in plain text, not a malformed body.
func TestBodyTimeout(t *testing.T) {
	a, err := newAPI(faulty{}, log.New(io.Discard, "", 0), io.Discard, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(a)
	srv.Config.ReadTimeout = 200 * time.Millisecond
	srv.Start()
	defer srv.Close()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprint(conn, "POST /v1/decode HTTP/1.1\r\nHost: localhost\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n[{\"vin\":")
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusRequestTimeout || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/plain") {
		t.Errorf("a body cut short: %d %q %s; want 408 in plain text", res.StatusCode, res.Header.Get("Content-Type"), body)
	}
}

func TestBatchBudgetAuto(t *testing.T) {
	if n, from := batchBudget("auto", 1); n != 1 || !strings.Contains(from, "every batch runs alone") {
		t.Errorf("auto under a limit below the loaded data: %d (%s); want 1 byte, every batch alone", n, from)
	}
	if n, _ := batchBudget("auto", math.MaxInt64); n != 0 {
		t.Errorf("auto with no memory limit: %d; want none", n)
	}
	if n, _ := batchBudget("512MiB", 1); n != 512<<20 {
		t.Errorf("512MiB: %d", n)
	}
}

// TestBatchItemsCap (#465): with room for 2,000 VINs in flight, two
// 1,000-VIN decode batches run and a third waits, then is refused #busy
// with Retry-After, whatever room the batch budget has; the internal
// listener shares the cap.
func TestBatchItemsCap(t *testing.T) {
	d := stalledDecoder{faulty{}, make(chan struct{}, 2), make(chan struct{})}
	a, err := newAPI(d, log.New(io.Discard, "", 0), io.Discard, "", newAdmission(1<<40, time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	a.items = newAdmission(2000, 50*time.Millisecond)
	internal, err := a.internalAPI(io.Discard, nil)
	if err != nil {
		t.Fatal(err)
	}
	public, private := httptest.NewServer(a), httptest.NewServer(internal)
	defer public.Close()
	defer private.Close()
	defer close(d.finish) // before the servers close, which wait for the decodes
	body := batchOf(contract.MaxBatch, `{"vin":"1HGCM82633A004352"}`)
	post := func(url string) *http.Response {
		res, err := http.Post(url+"/v1/decode", "application/json", strings.NewReader(body))
		if err != nil {
			t.Error(err)
			return nil
		}
		return res
	}
	go post(public.URL) // admitted, decoding until finish
	<-d.started
	go post(private.URL)
	<-d.started
	start := time.Now()
	res := post(public.URL)
	if res == nil {
		return
	}
	defer res.Body.Close()
	var p contract.Problem
	if err := json.NewDecoder(res.Body).Decode(&p); err != nil || res.StatusCode != http.StatusServiceUnavailable || p.Type != contract.Busy || res.Header.Get("Retry-After") != "1" {
		t.Errorf("a third 1,000-VIN batch: %d, Retry-After %q, %+v; want 503 #busy, 1", res.StatusCode, res.Header.Get("Retry-After"), p)
	}
	if waited := time.Since(start); waited < 50*time.Millisecond {
		t.Errorf("a third 1,000-VIN batch refused after %s; want it to wait its 50ms first", waited)
	}
}
