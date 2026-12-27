package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/zeebo/blake3"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/ui"
)

// openAPI is GET /v1/openapi.json: docs/api/openapi.yaml as JSON, with
// decode.schema.json's definitions bundled in as components.schemas.
// TestOpenAPIBundle rebuilds it from those two files and fails when this
// copy is stale; -update-openapi rewrites it:
//
//	go test ./cmd/nitrovin -run TestOpenAPIBundle -update-openapi
//
//go:embed openapi.json
var openAPI []byte

func init() {
	register(command{
		name:     "serve",
		synopsis: "[--addr ADDR] [--internal-addr ADDR] [--internal-hosts NAMES] [--cors ORIGIN] [--seed] [--story FILE]",
		summary:  "Serve the HTTP API (docs/api/openapi.yaml), MCP over Streamable HTTP at /mcp and a page for browsers at / on --addr, then :$PORT, then 127.0.0.1:8080, once the data has loaded.",
		setup: func(fs *flag.FlagSet) func(*env, []string) error {
			addr := fs.String("addr", "", "listen on `address` (default :$PORT when PORT is set, else 127.0.0.1:8080)")
			internal := fs.String("internal-addr", "", "also listen on `address` for the deployer's own callers, never browsers or guests: /v1, /mcp and /healthz, where list includes server-only files (default $NITROVIN_INTERNAL_ADDR, else none)")
			hosts := fs.String("internal-hosts", "", "the internal listener also answers a Host of these comma-separated `names`, beside localhost and loopback IPs, matched case-insensitively, the port ignored; any other is 403 (default $NITROVIN_INTERNAL_HOSTS, else none)")
			cors := fs.String("cors", "", "let browsers on `origin` (scheme://host[:port], or * for any) call /v1 and /mcp (default none)")
			batchMemory := fs.String("batch-memory", "", "the batch budget: the bytes batches (POST /v1/decode, /v1/translate, /v1/fit and /v1/acceptance, MCP's acceptance, the pages' scoring) hold at once, a `size` as GOMEMLIMIT spells one (512MiB); 0 for none; auto for half of what the soft memory limit (GOMEMLIMIT, else 7/10 of the cgroup's memory.max) leaves over the loaded data, none without a limit (default $NITROVIN_BATCH_MEMORY, else auto)")
			batchItems := fs.Int64("batch-items", defaultBatchItems, "how many VINs POST /v1/decode batches decode at once, beside the batch budget's bytes; one past it waits as for the budget, and 0 is no bound (default $NITROVIN_BATCH_ITEMS, else 8000)")
			batchWait := fs.Duration("batch-wait", 20*time.Second, "how long a batch waits for room in the batch budget before it is refused 503 #busy with Retry-After (default $NITROVIN_BATCH_WAIT, else 20s)")
			seed := fs.Bool("seed", false, "load the seed built in, as --vocab pkg/ui/demo/seed with the demo set's spine, vocabularies and extension set, and EPA's vocabulary when this binary carries it, after the files --vocab or $NITROVIN_VOCAB name; a file of theirs named like one of the seed's takes its place (default $NITROVIN_SEED, true or false)")
			story := fs.String("story", "", "serve the deployer's story page at /ui/story from `file`, a JSON object naming the member that runs this instance and what it asks its network (ADR 0033; default $NITROVIN_STORY, else no such page)")
			return func(e *env, args []string) error {
				if len(args) > 0 {
					return usageError("serve takes no arguments")
				}
				tale, err := readStory(flagOrEnv(fs, "story", *story, "NITROVIN_STORY", e.getenv))
				if err != nil {
					return usageError(err.Error())
				}
				if err := checkOrigin(*cors); err != nil {
					return usageError(err.Error())
				}
				from, err := seedOn(fs, *seed, e.getenv)
				if err != nil {
					return usageError(err.Error())
				}
				e.seed = from
				in := internalListener{
					addr:  flagOrEnv(fs, "internal-addr", *internal, "NITROVIN_INTERNAL_ADDR", e.getenv),
					hosts: hostNames(flagOrEnv(fs, "internal-hosts", *hosts, "NITROVIN_INTERNAL_HOSTS", e.getenv)),
				}
				wait := *batchWait
				if v := flagOrEnv(fs, "batch-wait", "", "NITROVIN_BATCH_WAIT", e.getenv); v != "" {
					if wait, err = time.ParseDuration(v); err != nil {
						return usageError("NITROVIN_BATCH_WAIT: " + err.Error())
					}
				}
				if wait < 0 {
					return usageError(fmt.Sprintf("--batch-wait %s: want a duration of 0 or more", wait))
				}
				items := *batchItems
				if v := flagOrEnv(fs, "batch-items", "", "NITROVIN_BATCH_ITEMS", e.getenv); v != "" {
					if items, err = strconv.ParseInt(v, 10, 64); err != nil {
						return usageError("NITROVIN_BATCH_ITEMS: " + err.Error())
					}
				}
				if items < 0 {
					return usageError(fmt.Sprintf("--batch-items %d: want 0 or more", items))
				}
				batch := batchLimits{memory: flagOrEnv(fs, "batch-memory", *batchMemory, "NITROVIN_BATCH_MEMORY", e.getenv), items: items, wait: wait}
				if _, err := parseBudget(batch.memory); err != nil {
					return usageError(err.Error())
				}
				return serve(e, listenAddr(*addr, e.getenv), in, *cors, batch, tale)
			}
		},
	})
}

// readStory is the deployer's story in the file at path (ui.ParseStory),
// nil when path is "". A file that cannot be read, or is no story,
// refuses to start: a page a deployer asked for is never silently absent.
func readStory(path string) (*ui.Story, error) {
	if path == "" {
		return nil, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("--story: %v", err)
	}
	s, err := ui.ParseStory(b)
	if err != nil {
		return nil, fmt.Errorf("--story %s: %v", path, err)
	}
	return &s, nil
}

// internalListener is serve's internal listener (#519, ADR 0032): its
// address, "" for none, and the Host names it allows beside localhost and
// loopback IPs (api.allowsHost), each as hostName gives it.
type internalListener struct {
	addr  string
	hosts []string
}

// flagOrEnv is the flag name's value when given, even empty, else the
// environment variable env's: --internal-addr and $NITROVIN_INTERNAL_ADDR,
// --internal-hosts and $NITROVIN_INTERNAL_HOSTS. A deploy sets the
// variable where a release before the flag may run the same command,
// which an unknown flag stops.
func flagOrEnv(fs *flag.FlagSet, name, flagged, env string, getenv func(string) string) string {
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == name })
	if given {
		return flagged
	}
	return getenv(env)
}

// hostNames is a comma-separated list of Host names, each as hostName
// gives it; an empty item names none.
func hostNames(list string) []string {
	var out []string
	for item := range strings.SplitSeq(list, ",") {
		if h := hostName(strings.TrimSpace(item)); h != "" {
			out = append(out, h)
		}
	}
	return out
}

// hostName is a Host header's name, or a listed one's: without its port
// or an IPv6 literal's brackets, lower-cased.
func hostName(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
}

// checkOrigin accepts --cors's value: empty (no CORS), *, or one origin as
// a browser sends it in Origin, scheme://host[:port] and nothing more.
func checkOrigin(origin string) error {
	if origin == "" || origin == "*" {
		return nil
	}
	// An origin is exactly scheme://host[:port]: anything else (a path, a
	// trailing slash, a query, user info) fails the round trip.
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Scheme+"://"+u.Host != origin {
		return fmt.Errorf("--cors %q: want * or an origin, scheme://host[:port]", origin)
	}
	return nil
}

// seedOn is what has serve load the seed (#448), "--seed" or
// "NITROVIN_SEED", "" for nothing: --seed when given, else
// $NITROVIN_SEED, a boolean as strconv.ParseBool reads it, else not. A
// deploy turns it on with the variable where a release before --seed may
// run the same command, which an unknown flag stops.
func seedOn(fs *flag.FlagSet, flagged bool, getenv func(string) string) (string, error) {
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == "seed" })
	if given {
		if flagged {
			return "--seed", nil
		}
		return "", nil
	}
	v := getenv("NITROVIN_SEED")
	if v == "" {
		return "", nil
	}
	on, err := strconv.ParseBool(v)
	if err != nil {
		return "", fmt.Errorf("NITROVIN_SEED=%q: want true or false", v)
	}
	if on {
		return "NITROVIN_SEED", nil
	}
	return "", nil
}

// listenAddr is the address serve listens on: --addr, then :$PORT, then
// 127.0.0.1:8080.
func listenAddr(addr string, getenv func(string) string) string {
	if addr != "" {
		return addr
	}
	if port := getenv("PORT"); port != "" {
		return ":" + port
	}
	return "127.0.0.1:8080"
}

// batchLimits are serve's --batch-memory, a size, 0 or auto (parseBudget),
// --batch-items, 0 for none, and --batch-wait (admission).
type batchLimits struct {
	memory string
	items  int64
	wait   time.Duration
}

// serve loads the data and the vocabularies beside it, then listens on
// addr and serves the API until SIGINT or SIGTERM, when it stops accepting
// and lets requests in flight finish. An internal address other than ""
// is a second listener, the internal listener (api.internal, ADR 0032),
// started and stopped with the first. While it serves it reads its stock
// files again, each when the file at its path changes and all of them on
// SIGHUP (watchStock, ADR 0029); nothing else it loaded is read again.
// Once it listens it scores each stock source for the pages, behind the
// listener, trying again one it could not read (scoreSources, #545,
// #554). A
// cors origin other than "" lets browsers there call /v1 and /mcp. With
// NITROVIN_POSTHOG_TOKEN set (newPostHog), its faults and log lines go
// to PostHog too, and so does the error it stops with. Its soft memory
// limit is GOMEMLIMIT's, else 7/10 of its cgroup's (setMemoryLimit), and
// its batches share the batch budget batch sets (admission, #465).
func serve(e *env, addr string, internal internalListener, cors string, batch batchLimits, story *ui.Story) (err error) {
	ph, err := newPostHog(e.getenv, e.stderr)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			ph.exception(fmt.Sprintf("%T", err), err.Error(), false, nil)
		}
		ph.close()
	}()
	limit, limitFrom := setMemoryLimit(e.getenv, cgroupMemoryMax)
	t, err := e.load()
	if err != nil {
		return err
	}
	d := loaded{t.Decoder(), t}
	logger := log.New(ph.logTo(e.stderr, severityError), "nitrovin: ", 0)
	budget, budgetFrom := batchBudget(batch.memory, limit)
	gate := newAdmission(budget, batch.wait)
	handler, err := newAPI(d, logger, ph.logTo(e.stderr, severityWarn), cors, gate)
	if err != nil {
		return err
	}
	handler.ph = ph
	handler.items = newAdmission(batch.items, batch.wait)
	if story != nil {
		handler.ui.WithStory(*story)
	}
	handlers := []http.Handler{handler}
	if internal.addr != "" {
		h, err := handler.internalAPI(ph.logTo(e.stderr, severityWarn), internal.hosts)
		if err != nil {
			return err
		}
		handlers = append(handlers, h)
	}
	var lns []net.Listener
	for _, a := range []string{addr, internal.addr}[:len(handlers)] {
		ln, err := net.Listen("tcp", a)
		if err != nil {
			for _, ln := range lns {
				ln.Close()
			}
			return err
		}
		lns = append(lns, ln)
	}
	srvs := make([]*http.Server, len(handlers))
	for i, h := range handlers {
		// A request has 30 s to send its headers and body, in 64 KiB of
		// headers at most; an answer has no deadline, as a batch may wait
		// its turn in the batch budget first.
		srvs[i] = &http.Server{
			Handler:           h,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       readTimeout,
			MaxHeaderBytes:    64 << 10,
			IdleTimeout:       2 * time.Minute,
			ErrorLog:          logger,
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	served := make(chan error, len(srvs))
	for i, srv := range srvs {
		go func() { served <- srv.Serve(lns[i]) }()
	}
	info := log.New(ph.logTo(e.stderr, severityInfo), "nitrovin: ", 0)
	where := "http://" + lns[0].Addr().String()
	if len(lns) > 1 {
		where += " and its internal listener on http://" + lns[1].Addr().String()
	}
	batches := "batch budget none (" + budgetFrom + ")"
	if gate != nil {
		batches = fmt.Sprintf("batch budget %s (%s), waiting at most %s", mib(budget), budgetFrom, batch.wait)
	}
	if batch.items > 0 {
		batches += fmt.Sprintf(", decode batches %d VINs at once", batch.items)
	} else {
		batches += ", decode batches unbounded in VINs"
	}
	info.Printf("serving data %s, memory limit %s (%s), %s, on %s", d.Decoder.Info().DataMonth, mib(limit), limitFrom, batches, where)

	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	ticker := time.NewTicker(stockPoll)
	defer ticker.Stop()
	warn := log.New(ph.logTo(e.stderr, severityWarn), "nitrovin: ", 0)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		watchStock(ctx, t, ticker.C, hup, reloadLog(info, warn))
	}()
	scored := make(chan struct{})
	go func() {
		defer close(scored)
		scoreSources(ctx, handler.ui, waitFor, info, warn)
	}()

	select {
	case err := <-served:
		stop()
		<-watched
		<-scored
		for _, srv := range srvs {
			srv.Close() // the other listener stops with the one that failed
		}
		return err
	case <-ctx.Done():
	}
	stop()
	<-watched // a reload in flight is logged before the logs close
	<-scored  // and the start-up score has stopped reading
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// Both listeners drain at once, each its own requests in flight.
	errs := make([]error, len(srvs))
	var wg sync.WaitGroup
	for i, srv := range srvs {
		wg.Go(func() { errs[i] = srv.Shutdown(ctx) })
	}
	wg.Wait()
	return errors.Join(errs...)
}

// scoreSources scores each stock source of pages, as serve starts
// (ui.Handler.ScoreSources, #545): every server behind a load balancer
// then holds each source's score, which the pages keep in memory, with
// nobody pressing Score it on each. It runs behind the listener, one
// source at a time, until ctx ends; each score is a line to info, and a
// source that could not be scored one line to warn, the server serving
// on and the source's page not scored yet. A source that was
// unavailable (a connector that is down, or whose query ran out of
// time) is tried again, wait passing a growing time between tries,
// until it is scored (#554): its line to warn says so, the tries that
// fail after it say nothing, and its score is its line to info.
func scoreSources(ctx context.Context, pages *ui.Handler, wait func(context.Context, time.Duration) error, info, warn *log.Logger) {
	pages.ScoreSources(ctx, wait, func(s ui.SourceScored) {
		switch {
		case s.Err != nil && s.Again:
			warn.Printf("did not score %s at start: %v; it is tried again until it is scored", s.Name, s.Err)
		case s.Err != nil:
			warn.Printf("did not score %s at start: %v", s.Name, s.Err)
		default:
			info.Printf("scored %s at start: %d rows, in %s", s.Name, s.Rows, s.Took.Round(time.Millisecond))
		}
	})
}

// waitFor returns nil once d has passed, or ctx's error once ctx ends,
// whichever comes first: the wait between serve's tries at a start-up
// score.
func waitFor(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// loaded is the decoder with the files loaded beside it: /v1/info lists
// them, /v1/translate, /v1/fit and /v1/vocabularies answer through them,
// and /ui/r publishes them with the data month's spine bundle.
type loaded struct {
	*nitrovin.Decoder
	*nitrovin.Translator
}

func (l loaded) Info() contract.Info { return l.Translator.Info() }

// Release is the data's release, as the pages name it: its decoder
// version, data month and artifact hash (ui.Release).
func (l loaded) Release() string { return ui.Release(l.LoadInfo()) }

// SpineBundle is the data month's spine bundle.
func (l loaded) SpineBundle() ([]byte, error) {
	var b bytes.Buffer
	err := l.Decoder.WriteSpineBundle(&b)
	return b.Bytes(), err
}

// File is loaded file name's bytes, read again from its path: they are
// not kept, and a browser asks for them once a release. A file of the
// seed's is the binary's own (ui.SeedData), as EPA's vocabulary is when
// --seed loaded it (epaSeedPath). Bytes that are not the ones
// loaded are refused, so the URL naming their blake3 never serves others.
func (l loaded) File(name string) ([]byte, error) {
	for _, f := range l.LoadInfo().Vocabularies {
		if f.Name != name {
			continue
		}
		data, ok := ui.SeedData(f.Path)
		if !ok && f.Path == epaSeedPath {
			data, ok = embeddedEPA(), true
		}
		if !ok {
			var err error
			if data, err = os.ReadFile(f.Path); err != nil {
				return nil, err
			}
		}
		if sum := blake3.Sum256(data); hex.EncodeToString(sum[:]) != f.Blake3 {
			return nil, fmt.Errorf("%s changed since nitrovin loaded it as %s: restart nitrovin serve to serve it", f.Path, name)
		}
		return data, nil
	}
	return nil, fmt.Errorf("no file named %s is loaded", name)
}

// pages is what the pages (pkg/ui) answer from on the server: the API's
// service. Its ListAll, the service's, is the pages' list without the
// server-only rule (#440), for the names a page's answer carries: the
// pages answer on the server, where those files are.
type pages struct {
	decodeService
}

// LoadInfo is Info without the drift a first Info measures (ADR 0015):
// what the pages read for the release and the files' names, so only the
// page that shows drift pays for it.
func (p pages) LoadInfo() contract.Info {
	if l, ok := p.decodeService.(interface{ LoadInfo() contract.Info }); ok {
		return l.LoadInfo()
	}
	return p.Info()
}

// decodeService is what the API answers with: loaded, or a fault injected
// in a test. It is the pages' ui.Backend too (pages).
type decodeService interface {
	Info() contract.Info
	// Release is the release answering, as ui.Release names it; "" when
	// there is none to name.
	Release() string
	Decode(contract.Request) (contract.Decode, error)
	// DecodeEach is nitrovin.Decoder's: every request checked first,
	// then each decode handed over as it is made, given up with ctx's
	// error once ctx is done.
	DecodeEach(ctx context.Context, reqs []contract.Request, each func(int, contract.Decode) error) error
	Translate(contract.TranslateRequest) (contract.Translation, error)
	TranslateBatch([]contract.TranslateRequest) ([]contract.Translation, error)
	List(contract.ListRequest) (contract.List, error)
	// ListAll is List without the server-only rule (#440, #443): the
	// pages' list, and the internal listener's (api.internal).
	ListAll(contract.ListRequest) (contract.List, error)
	Fit(context.Context, contract.FitRequest) (contract.Fit, error)
	FitBatch(context.Context, []contract.FitRequest) ([]contract.Fit, error)
	FitBatchRows(context.Context, []contract.FitRequest) (contract.FitBatchRows, error)
	Stocked(context.Context, contract.StockedRequest) (contract.Stocked, error)
	Acceptance(context.Context, contract.AcceptanceRequest) (contract.Acceptance, error)
	SpineBundle() ([]byte, error)
	File(name string) ([]byte, error)
}

// api serves the routes of docs/api/openapi.yaml, /mcp among them, and the
// pages for browsers (pkg/ui): the page at /, the Service Worker at
// /sw.js, everything under /ui, and /vocab, which moved to the page. Every refusal but the pages'
// and the MCP transport's is an RFC 9457 problem. Every response names the
// release answering (ui.ReleaseHeader), so a cache in front of several
// servers stores an answer only under its own release (#370). CORS headers
// are set only with a cors origin, and only under /v1/ and on /mcp.
type api struct {
	d   decodeService
	log *log.Logger
	// release is d's Release, named on every response
	// (ui.ReleaseHeader); "" names none.
	release string
	// mcp is `nitrovin mcp`'s server over Streamable HTTP, stateless.
	mcp http.Handler
	// ui serves the pages, their errors included.
	ui *ui.Handler
	// cors is the origin browsers may call /v1 and /mcp from, * for any;
	// "" sets no CORS header.
	cors string
	// ph receives every internal problem as a $exception; nil sends none.
	ph *postHog
	// internal makes this serve's internal listener (#519, ADR 0032), for
	// the deployer's own callers: list, on /v1 and MCP, is d's ListAll,
	// without the server-only rule, the pages (ui, nil here) are not
	// served, and only a Host it allows is answered (allowsHost). The
	// listener sets it, never a request.
	internal bool
	// hosts are the Host names the internal listener allows beside
	// localhost and loopback IPs, as hostName gives them.
	hosts map[string]bool
	// gate admits the batches of this API and of every listener sharing
	// it (admission); nil admits everything.
	gate *admission
	// items admits the VINs of POST /v1/decode in flight, shared as gate
	// is (--batch-items): a bound on the CPU decode batches take, which
	// gate's bytes no longer are once an answer is streamed; nil admits
	// everything.
	items *admission
}

// newAPI is the API answering with d. The MCP server's diagnostics go to
// stderr; cors is checkOrigin's.
func newAPI(d decodeService, log *log.Logger, stderr io.Writer, cors string, gate *admission) (*api, error) {
	handler, err := newMCPHandler(admitted{d, gate}, stderr, false)
	if err != nil {
		return nil, err
	}
	h := ui.New(pages{admitted{d, gate}}, log)
	if w := embeddedWorker(); w != nil {
		h.WithWorker(*w)
	}
	return &api{d: d, log: log, mcp: handler, ui: h, cors: cors, release: d.Release(), gate: gate}, nil
}

// internalAPI is a for serve's internal listener (api.internal): the same
// service, log and PostHog, no pages and no CORS, its MCP server's list
// without the server-only rule, answering only localhost, loopback IPs and
// hosts as Host (hostName's). Its MCP diagnostics go to stderr.
func (a *api) internalAPI(stderr io.Writer, hosts []string) (*api, error) {
	handler, err := newMCPHandler(admitted{a.d, a.gate}, stderr, true)
	if err != nil {
		return nil, err
	}
	allowed := make(map[string]bool, len(hosts))
	for _, h := range hosts {
		allowed[h] = true
	}
	return &api{d: a.d, log: a.log, release: a.release, mcp: handler, ph: a.ph, internal: true, hosts: allowed, gate: a.gate, items: a.items}, nil
}

// allowsHost reports whether the internal listener answers a request
// whose Host is host: localhost, a loopback IP or a listed name, the port
// ignored. Any other name may be a web page's own, pointed at the
// listener (DNS rebinding), on whatever address it binds.
func (a *api) allowsHost(host string) bool {
	h := hostName(host)
	if ip := net.ParseIP(h); h == "localhost" || ip != nil && ip.IsLoopback() {
		return true
	}
	return a.hosts[h]
}

// newMCPHandler is newMCPServer over Streamable HTTP. For the internal
// listener its list is d's ListAll, and the SDK's own Host check, which
// covers loopback binds alone, is off: api.allowsHost checks every
// request first, on any bind.
func newMCPHandler(d decodeService, stderr io.Writer, internal bool) (http.Handler, error) {
	server, err := newMCPServer(d, stderr, internal)
	if err != nil {
		return nil, err
	}
	// Stateless: every POST is a session of its own, so any instance
	// answers any request and no session outlives its request. JSON
	// responses: a decode is one message, never worth an event stream.
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		Stateless:                  true,
		JSONResponse:               true,
		MaxRequestBodyBytes:        contract.MaxBody,
		DisableLocalhostProtection: internal,
	}), nil
}

// corsAllowHeaders are the request headers a preflight allows: a POST's
// Content-Type, and the ones the MCP transport reads.
const corsAllowHeaders = "Accept, Content-Type, Last-Event-ID, Mcp-Protocol-Version, Mcp-Session-Id"

func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if v := recover(); v != nil {
			if v == http.ErrAbortHandler {
				panic(v)
			}
			a.log.Printf("panic serving %s %s: %v\n%s", r.Method, r.URL.EscapedPath(), v, contract.PanicStack(v))
			a.problem(w, contract.NewProblem(contract.Internal, "", fmt.Sprint("panic: ", v)))
		}
	}()
	if a.release != "" {
		w.Header().Set(ui.ReleaseHeader, a.release)
	}
	if a.internal && !a.allowsHost(r.Host) {
		a.problem(w, contract.NewProblem(contract.Forbidden, "", fmt.Sprintf("Host %q is not one this internal listener answers: localhost, a loopback IP or a name --internal-hosts lists", r.Host)))
		return
	}
	path := r.URL.EscapedPath()
	if path == "/" || path == "/inventory" || path == "/vocab" || path == "/sw.js" || path == "/ui" || strings.HasPrefix(path, "/ui/") {
		if a.internal {
			a.problem(w, contract.NewProblem(contract.NotFound, "", "no route "+path+": the internal listener serves no page"))
			return
		}
		a.ui.ServeHTTP(w, r)
		return
	}
	cors := a.cors != "" && (path == "/mcp" || strings.HasPrefix(path, "/v1/"))
	if cors {
		w.Header().Set("Access-Control-Allow-Origin", a.cors)
	}
	allow, handle := a.route(path)
	switch {
	case handle == nil && !a.internal && path != "/mcp" && !strings.HasPrefix(path, "/v1/") && strings.Contains(r.Header.Get("Accept"), "text/html"):
		// A browser that follows a bad link gets the page's 404, not
		// JSON: the API's paths answer a problem whatever is asked.
		a.ui.ServeHTTP(w, r)
	case handle == nil:
		a.problem(w, contract.NewProblem(contract.NotFound, "", "no route "+path))
	case cors && r.Method == http.MethodOptions:
		// A preflight: what a cross-origin request may carry here.
		h := w.Header()
		h.Set("Access-Control-Allow-Methods", allow)
		h.Set("Access-Control-Allow-Headers", corsAllowHeaders)
		h.Set("Access-Control-Max-Age", "86400")
		w.WriteHeader(http.StatusNoContent)
	case !allows(allow, r.Method):
		w.Header().Set("Allow", allow)
		a.problem(w, contract.NewProblem(contract.MethodNotAllowed, "", fmt.Sprintf("%s takes %s, not %s", path, allow, r.Method)))
	default:
		handle(w, r)
	}
}

// allows reports whether allow, a list as the Allow header gives it, holds
// method.
func allows(allow, method string) bool {
	for m := range strings.SplitSeq(allow, ", ") {
		if m == method {
			return true
		}
	}
	return false
}

// route maps an escaped path to the methods it takes, as the Allow header
// lists them, and its handler; a nil handler is no route. A VIN and a
// vocabulary name are one path segment each, so a VIN holding "/" is sent
// as %2F.
func (a *api) route(path string) (string, http.HandlerFunc) {
	switch path {
	case "/v1/decode":
		return http.MethodPost, a.decodeBatch
	case "/v1/translate":
		return "GET, POST", a.translate
	case "/v1/fit":
		return "GET, POST", a.fit
	case "/v1/stocked":
		return http.MethodGet, a.stocked
	case "/v1/acceptance":
		return http.MethodPost, a.acceptance
	case "/v1/vocabularies":
		return http.MethodGet, func(w http.ResponseWriter, r *http.Request) { a.list(w, r, "") }
	case "/v1/info":
		return http.MethodGet, a.info
	case "/v1/openapi.json":
		return http.MethodGet, a.openAPI
	case "/healthz":
		return http.MethodGet, a.health
	case "/mcp":
		return http.MethodPost, a.mcp.ServeHTTP
	}
	if vin, ok := strings.CutPrefix(path, "/v1/decode/"); ok && !strings.Contains(vin, "/") {
		return http.MethodGet, func(w http.ResponseWriter, r *http.Request) { a.decodeOne(w, r, vin) }
	}
	if rest, ok := strings.CutPrefix(path, "/v1/vocabularies/"); ok {
		if name, ok := strings.CutSuffix(rest, "/entries"); ok && name != "" && !strings.Contains(name, "/") {
			return http.MethodGet, func(w http.ResponseWriter, r *http.Request) { a.list(w, r, name) }
		}
	}
	return "", nil
}

// decodeOne is GET /v1/decode/{vin}; escapedVIN is the path segment.
func (a *api) decodeOne(w http.ResponseWriter, r *http.Request, escapedVIN string) {
	vin, err := url.PathUnescape(escapedVIN)
	if err != nil {
		a.problem(w, contract.NewProblem(contract.InvalidRequest, "/vin", err.Error()))
		return
	}
	query, ok := a.query(w, r)
	if !ok {
		return
	}
	req, err := contract.ParseQuery(vin, query)
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return
	}
	dec, err := a.d.Decode(req)
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return
	}
	a.ok(w, dec)
}

// decodeBatch is POST /v1/decode.
func (a *api) decodeBatch(w http.ResponseWriter, r *http.Request) {
	body, ok := a.body(w, r)
	if !ok {
		return
	}
	reqs, err := contract.ParseBatch(body)
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return
	}
	// Its items first, then its bytes: a batch never holds bytes while it
	// waits for items, so no two batches wait on each other.
	releaseItems, err := a.items.acquire(r.Context(), int64(len(reqs)))
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return
	}
	defer releaseItems()
	release, err := a.gate.acquire(r.Context(), decodeBatchCost(reqs))
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return
	}
	defer release() // after the answer is written: the stream holds it
	a.decodeStream(r.Context(), w, reqs)
}

// decodeFlush is the bytes of a POST /v1/decode answer held before they
// are sent: an answer this size or smaller goes whole, with its
// Content-Length; a larger one goes chunked, these bytes at a time.
const decodeFlush = 32 << 10

// decodeStream answers POST /v1/decode with reqs' decodes, each written
// as it is made (#465), so a batch holds one decode and decodeFlush bytes
// of answer at a time, never the whole answer. The bytes are what
// json.Marshal of the []contract.Decode writes. A refusal comes before
// any decode, so it is answered as ever. A fault or a panic is a 500
// until the first bytes are sent; after them the status is gone, so the
// fault is logged and the connection cut (http.ErrAbortHandler), and the
// client's body ends short of its closing ']'. So is it when ctx ends
// after them, its client gone. Each write has decodeWriteTimeout to
// reach the client, so one that stops reading gives back its weight.
func (a *api) decodeStream(ctx context.Context, w http.ResponseWriter, reqs []contract.Request) {
	out := &committer{w: w, rc: http.NewResponseController(w)}
	// The connection's next answer has no deadline: serve sets none.
	defer out.rc.SetWriteDeadline(time.Time{})
	buf := bufio.NewWriterSize(out, decodeFlush)
	defer func() {
		if !out.committed {
			return // a panic is ServeHTTP's 500 to answer
		}
		if v := recover(); v != nil {
			if v != http.ErrAbortHandler {
				a.log.Printf("panic serving POST /v1/decode after its first bytes: %v\n%s", v, contract.PanicStack(v))
				a.problemJSON(contract.NewProblem(contract.Internal, "", fmt.Sprint("panic: ", v)))
			}
			panic(http.ErrAbortHandler)
		}
	}()
	buf.WriteByte('[')
	err := a.d.DecodeEach(ctx, reqs, func(i int, dec contract.Decode) error {
		b, err := json.Marshal(dec)
		if err != nil {
			return err
		}
		if i > 0 {
			buf.WriteByte(',')
		}
		_, err = buf.Write(b)
		return err // a write error: the client is gone
	})
	switch {
	case ctx.Err() != nil || out.failed:
		// The client is gone: no one to answer, and an answer begun is
		// cut, never ended as if whole.
		if out.committed {
			panic(http.ErrAbortHandler)
		}
		return
	case err != nil && !out.committed:
		a.problem(w, contract.AsProblem(err))
		return
	case err != nil:
		a.problemJSON(contract.AsProblem(err)) // logged: the status is sent
		panic(http.ErrAbortHandler)
	}
	buf.WriteString("]\n")
	if !out.committed {
		w.Header().Set("Content-Length", strconv.Itoa(buf.Buffered()))
	}
	buf.Flush() // an error means the client is gone: no one is left to tell
}

// decodeWriteTimeout is how long each write of a decode batch's answer
// has to reach its client.
const decodeWriteTimeout = 30 * time.Second

// committer is a 200 application/json answer, its status and headers
// written before its first bytes, when committed turns true. failed is
// a write's error: the client is gone, or stopped reading for
// decodeWriteTimeout.
type committer struct {
	w         http.ResponseWriter
	rc        *http.ResponseController
	committed bool
	failed    bool
}

func (c *committer) Write(b []byte) (int, error) {
	if !c.committed {
		c.committed = true
		c.w.Header().Set("Content-Type", "application/json")
		c.w.WriteHeader(http.StatusOK)
	}
	c.rc.SetWriteDeadline(time.Now().Add(decodeWriteTimeout)) // a writer without deadlines (a test's) writes without one
	n, err := c.w.Write(b)
	c.failed = c.failed || err != nil
	return n, err
}

// translate is GET /v1/translate, one request as dotted query parameters,
// and POST /v1/translate, a batch.
func (a *api) translate(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		a.translateBatch(w, r)
		return
	}
	query, ok := a.query(w, r)
	if !ok {
		return
	}
	req, err := contract.ParseTranslateQuery(query)
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return
	}
	tr, err := a.d.Translate(req)
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return
	}
	a.ok(w, tr)
}

func (a *api) translateBatch(w http.ResponseWriter, r *http.Request) {
	body, ok := a.body(w, r)
	if !ok {
		return
	}
	reqs, err := contract.ParseTranslateBatch(body)
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return
	}
	release, err := a.gate.acquire(r.Context(), int64(len(reqs))*translateCost)
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return
	}
	defer release()
	trs, err := a.d.TranslateBatch(reqs)
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return
	}
	a.ok(w, trs)
}

// fit is GET /v1/fit, one request as dotted query parameters, and POST
// /v1/fit, a batch (ADR 0018), with its stock rows once given
// stock_rows=once. Its answers and refusals are compressed as the
// request's Accept-Encoding allows (encoded), and an answer's
// Server-Timing says how long the fit took (fit), its stock lookups,
// summed over every source (stock), and marshalling and compressing it
// (encode), in milliseconds.
func (a *api) fit(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Add("Vary", "Accept-Encoding")
	coding := contentCoding(r.Header.Get("Accept-Encoding"))
	var stock contract.StockTime
	start := time.Now()
	v, release, err := a.fitAnswer(contract.WithStockTime(r.Context(), &stock), r)
	defer release()
	if errors.Is(err, errBodyTimeout) {
		bodyTimedOut(w)
		return
	}
	took := time.Since(start)
	status, contentType := http.StatusOK, "application/json"
	var body []byte
	if err == nil {
		start = time.Now()
		if body, err = json.Marshal(v); err == nil {
			body, coding = encoded(coding, append(body, '\n'))
			h.Set("Server-Timing", fmt.Sprintf("fit;dur=%.1f, stock;dur=%.1f, encode;dur=%.1f", ms(took), ms(stock.Duration()), ms(time.Since(start))))
		}
	}
	if err != nil {
		p := contract.AsProblem(err)
		status, contentType = p.Status, "application/problem+json"
		retryAfter(h, p)
		body, coding = encoded(coding, a.problemJSON(p))
	}
	if coding != "" {
		h.Set("Content-Encoding", coding)
	}
	a.write(w, status, contentType, body)
}

// fitAnswer is r's fit, its stock lookups bounded by ctx: a GET's Fit, a
// POST's []Fit or, given stock_rows=once, its FitBatchRows.
// A batch's is admitted (api.gate) until release, which the caller calls
// once its answer is written; one that panics gives its weight back
// before the panic leaves.
func (a *api) fitAnswer(ctx context.Context, r *http.Request) (any, func(), error) {
	none := func() {}
	query, p := parseQuery(r)
	if p != nil {
		return nil, none, p
	}
	if r.Method == http.MethodPost {
		once, err := contract.ParseFitBatchQuery(query)
		if err != nil {
			return nil, none, err
		}
		body, err := readBody(r)
		if err != nil {
			return nil, none, err
		}
		reqs, err := contract.ParseFitBatch(body)
		if err != nil {
			return nil, none, err
		}
		release, err := a.gate.acquire(ctx, fitBatchCost(reqs))
		if err != nil {
			return nil, none, err
		}
		handed := false
		defer func() {
			if !handed {
				release()
			}
		}()
		var v any
		if once {
			v, err = a.d.FitBatchRows(ctx, reqs)
		} else {
			v, err = a.d.FitBatch(ctx, reqs)
		}
		handed = true
		return v, release, err
	}
	req, err := contract.ParseFitQuery(query)
	if err != nil {
		return nil, none, err
	}
	v, err := a.d.Fit(ctx, req)
	return v, none, err
}

// stocked is GET /v1/stocked: the vehicles the loaded yards hold most of,
// its lookups bounded by the request.
func (a *api) stocked(w http.ResponseWriter, r *http.Request) {
	query, ok := a.query(w, r)
	if !ok {
		return
	}
	req, err := contract.ParseStockedQuery(query)
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return
	}
	s, err := a.d.Stocked(r.Context(), req)
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return
	}
	a.ok(w, s)
}

// acceptance is POST /v1/acceptance: one acceptance request object, rows
// scored against profiles (#428), its stock reads bounded by the request.
func (a *api) acceptance(w http.ResponseWriter, r *http.Request) {
	body, ok := a.body(w, r)
	if !ok {
		return
	}
	if len(body) > contract.MaxBody {
		a.problem(w, contract.NewProblem(contract.TooLarge, "", fmt.Sprintf("the body is over %d bytes: score a larger inventory as a stock source", contract.MaxBody)))
		return
	}
	req, err := contract.ParseAcceptanceRequest(body)
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return
	}
	release, err := admitAcceptance(r.Context(), a.gate, a.d, req)
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return
	}
	defer release()
	acc, err := a.d.Acceptance(r.Context(), req)
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return
	}
	a.ok(w, acc)
}

// ms is d in milliseconds, as Server-Timing's dur.
func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

// list is GET /v1/vocabularies, the catalog, with escapedName "", and GET
// /v1/vocabularies/{name}/entries; escapedName is the path segment.
func (a *api) list(w http.ResponseWriter, r *http.Request, escapedName string) {
	of, err := url.PathUnescape(escapedName)
	if err != nil {
		a.problem(w, contract.NewProblem(contract.InvalidRequest, "/of", err.Error()))
		return
	}
	query, ok := a.query(w, r)
	if !ok {
		return
	}
	req, err := contract.ParseListQuery(of, query)
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return
	}
	list := a.d.List
	if a.internal {
		list = a.d.ListAll
	}
	l, err := list(req)
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return
	}
	a.ok(w, l)
}

// query is a GET's query; a malformed one is refused.
func (a *api) query(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	query, p := parseQuery(r)
	if p != nil {
		a.problem(w, p)
		return nil, false
	}
	return query, true
}

// parseQuery is r's query, or the refusal of a malformed one.
func parseQuery(r *http.Request) (url.Values, *contract.Problem) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, contract.NewProblem(contract.InvalidRequest, "", "the query string is malformed: "+err.Error())
	}
	return query, nil
}

// body is a POST's body (readBody). The request is the body alone, so any
// query parameter is refused.
func (a *api) body(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.URL.RawQuery != "" {
		a.problem(w, contract.NewProblem(contract.InvalidRequest, "", fmt.Sprintf("POST %s takes no query parameters", r.URL.EscapedPath())))
		return nil, false
	}
	body, err := readBody(r)
	if errors.Is(err, errBodyTimeout) {
		bodyTimedOut(w)
		return nil, false
	}
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return nil, false
	}
	return body, true
}

// readTimeout is how long a request has to send its headers and body
// (http.Server's ReadTimeout).
const readTimeout = 30 * time.Second

// errBodyTimeout is readBody's error for a body that did not arrive
// within readTimeout.
var errBodyTimeout = errors.New("the request's body did not arrive in time")

// readBody is a POST's body, up to one byte over contract.MaxBody, enough
// for the batch parsers to refuse it. The error is a *contract.Problem,
// or errBodyTimeout.
func readBody(r *http.Request) ([]byte, error) {
	if r.ContentLength > contract.MaxBody {
		return nil, contract.NewProblem(contract.TooLarge, "", fmt.Sprintf("the body is over %d bytes", contract.MaxBody))
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, contract.MaxBody+1))
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return nil, errBodyTimeout
	}
	if err != nil {
		return nil, contract.NewProblem(contract.MalformedJSON, "", "reading the body: "+err.Error())
	}
	return body, nil
}

// bodyTimedOut answers a request whose body did not arrive within
// readTimeout: 408 in plain text, as net/http answers the limits it
// enforces itself, and the connection closed.
func bodyTimedOut(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Connection", "close")
	h.Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusRequestTimeout)
	fmt.Fprintf(w, "408 Request Timeout: the request's body did not arrive within %s\n", readTimeout)
}

func (a *api) info(w http.ResponseWriter, _ *http.Request) { a.ok(w, a.d.Info()) }

func (a *api) openAPI(w http.ResponseWriter, _ *http.Request) {
	a.write(w, http.StatusOK, "application/json", openAPI)
}

func (a *api) health(w http.ResponseWriter, _ *http.Request) {
	a.write(w, http.StatusOK, "application/json", []byte(`{"status":"ok"}`+"\n"))
}

// ok writes v as a 200, compact, as the Go module marshals it.
func (a *api) ok(w http.ResponseWriter, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		a.problem(w, contract.AsProblem(err))
		return
	}
	a.write(w, http.StatusOK, "application/json", append(b, '\n'))
}

// problem writes p with its status (problemJSON).
func (a *api) problem(w http.ResponseWriter, p *contract.Problem) {
	retryAfter(w.Header(), p)
	a.write(w, p.Status, "application/problem+json", a.problemJSON(p))
}

// retryAfter sets p's Retry-After, a #busy problem's, in h, and exposes
// it to a cross-origin caller's script when h allows one, as the site's
// Worker does with its #restarting 503 (deploy/cloudflare).
func retryAfter(h http.Header, p *contract.Problem) {
	if p.RetryAfter <= 0 {
		return
	}
	h.Set("Retry-After", strconv.Itoa(p.RetryAfter))
	if h.Get("Access-Control-Allow-Origin") != "" {
		h.Set("Access-Control-Expose-Headers", "Retry-After")
	}
}

// problemJSON is p's body. An internal problem is a fault in nitrovin, so
// it is logged too, and sent to PostHog with the stack that raised it: a
// recovered panic's from the panic, else its caller's, the handler or
// problem writing it.
func (a *api) problemJSON(p *contract.Problem) []byte {
	if p.Status == http.StatusInternalServerError {
		a.log.Print(p)
		if a.ph != nil {
			frames, panicking := callerStack(1)
			typ := "internal"
			if panicking {
				typ = "panic"
			}
			a.ph.exception(typ, p.Detail, true, frames)
		}
	}
	b, err := json.Marshal(p)
	if err != nil { // a Problem is strings and an int: unreachable
		panic(err)
	}
	return append(b, '\n')
}

func (a *api) write(w http.ResponseWriter, status int, contentType string, body []byte) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	w.Write(body) // an error means the client is gone: no one is left to tell
}

// The compression of a fit route's bodies (ADR 0018's amendment of
// 2026-11-20 has the measurements): brotli at brotliQuality where the
// request's Accept-Encoding allows it, else gzip at gzipLevel, else none;
// and none for a body under compressMin bytes, which costs more in time
// than it saves.
const (
	brotliQuality = 4
	gzipLevel     = 6
	compressMin   = 1024
)

// The compressors, kept between bodies: each holds tables worth reusing.
var (
	brotliWriters = sync.Pool{New: func() any { return brotli.NewWriterLevel(nil, brotliQuality) }}
	gzipWriters   = sync.Pool{New: func() any {
		w, err := gzip.NewWriterLevel(nil, gzipLevel)
		if err != nil { // a valid level: unreachable
			panic(err)
		}
		return w
	}}
)

// contentCoding is the content coding of a fit route's body for accept,
// a request's Accept-Encoding (RFC 9110): "br" when it allows brotli,
// else "gzip" when it allows gzip, else "", none. A coding is allowed
// when the header lists it, or else *, with a q above 0.
func contentCoding(accept string) string {
	q := map[string]bool{}
	for item := range strings.SplitSeq(accept, ",") {
		name, params, _ := strings.Cut(item, ";")
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "x-gzip" {
			name = "gzip"
		}
		allowed := true
		for p := range strings.SplitSeq(params, ";") {
			if k, v, ok := strings.Cut(strings.TrimSpace(p), "="); ok && strings.EqualFold(strings.TrimSpace(k), "q") {
				f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
				allowed = err == nil && f > 0
			}
		}
		if _, seen := q[name]; !seen {
			q[name] = allowed
		}
	}
	for _, coding := range []string{"br", "gzip"} {
		if allowed, listed := q[coding]; allowed || !listed && q["*"] {
			return coding
		}
	}
	return ""
}

// encoded is body in coding, and the coding it is in: body itself, with
// "", when coding is "" or body is under compressMin bytes.
func encoded(coding string, body []byte) ([]byte, string) {
	if coding == "" || len(body) < compressMin {
		return body, ""
	}
	pool := &gzipWriters
	if coding == "br" {
		pool = &brotliWriters
	}
	w := pool.Get().(interface {
		io.WriteCloser
		Reset(io.Writer)
	})
	defer pool.Put(w)
	var buf bytes.Buffer
	w.Reset(&buf)
	if _, err := w.Write(body); err != nil { // a bytes.Buffer: unreachable
		panic(err)
	}
	if err := w.Close(); err != nil { // a bytes.Buffer: unreachable
		panic(err)
	}
	return buf.Bytes(), coding
}
