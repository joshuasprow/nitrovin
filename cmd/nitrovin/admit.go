package main

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"os"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/joshuasprow/nitrovin/pkg/contract"
)

// admission is serve's batch budget (#465): the bytes its batches may
// hold at once, across both listeners. A batch (POST /v1/decode,
// /v1/translate and /v1/fit, and an acceptance on any surface) is
// admitted with what it holds at its peak (the *Cost functions) and
// keeps it until its answer is written. Batches are admitted first come,
// first served: one that does not fit waits, behind at most admitQueue-1
// others, for at most wait, and is then refused #busy with a Retry-After.
// A batch heavier than the whole budget runs alone. A nil admission
// admits everything.
type admission struct {
	capacity int64
	wait     time.Duration

	mu    sync.Mutex
	used  int64
	queue []*admitWaiter
}

// admitWaiter is one batch in the queue: its weight, and ready, closed
// once it is admitted.
type admitWaiter struct {
	n     int64
	ready chan struct{}
}

// newAdmission is a budget of capacity bytes whose batches wait at most
// wait for room; capacity 0 is none, nil.
func newAdmission(capacity int64, wait time.Duration) *admission {
	if capacity <= 0 {
		return nil
	}
	return &admission{capacity: capacity, wait: wait}
}

// defaultBatchItems is --batch-items: eight 1,000-VIN decode batches in
// flight at once. A streamed decode batch weighs little in bytes, so the
// batch budget alone admits a hundred and more, and on a small share of a
// CPU each then takes minutes and the pages and single decodes wait behind
// them (#465).
const defaultBatchItems = 8000

// admitQueue is how many batches may wait at once. Each holds its parsed
// request while it waits, a few hundred KiB for 1,000 items.
const admitQueue = 32

// acquire admits n bytes of batch work, waiting while ctx lasts and at
// most g.wait. release gives them back; a second call gives back nothing
// more. The error is a #busy *contract.Problem: no room within the wait,
// the queue full, or ctx done while it waited, whose client is gone and
// whose refusal is never a fault of nitrovin's.
func (g *admission) acquire(ctx context.Context, n int64) (release func(), err error) {
	if g == nil {
		return func() {}, nil
	}
	n = min(max(n, 1), g.capacity)
	g.mu.Lock()
	if len(g.queue) == 0 && g.used+n <= g.capacity {
		g.used += n
		g.mu.Unlock()
		return g.releaser(n), nil
	}
	if len(g.queue) >= admitQueue {
		g.mu.Unlock()
		return nil, g.busy(fmt.Sprintf("%d batches are waiting already", admitQueue))
	}
	w := &admitWaiter{n: n, ready: make(chan struct{})}
	g.queue = append(g.queue, w)
	g.mu.Unlock()

	timer := time.NewTimer(g.wait)
	defer timer.Stop()
	select {
	case <-w.ready:
		return g.releaser(n), nil
	case <-ctx.Done():
		err = g.busy("the request ended while it waited")
	case <-timer.C:
		err = g.busy(fmt.Sprintf("no room for this one within %s", g.wait))
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	select {
	case <-w.ready: // admitted as it gave up: its bytes go to the next
		g.used -= n
	default:
		for i, q := range g.queue {
			if q == w {
				g.queue = append(g.queue[:i], g.queue[i+1:]...)
				break
			}
		}
	}
	g.grant() // w may have been the head, holding back the ones behind it
	return nil, err
}

// grant admits the waiting batches in order while the first fits. g.mu
// is held.
func (g *admission) grant() {
	for len(g.queue) > 0 && g.used+g.queue[0].n <= g.capacity {
		w := g.queue[0]
		g.queue = g.queue[1:]
		g.used += w.n
		close(w.ready)
	}
}

// releaser gives back n bytes, once.
func (g *admission) releaser(n int64) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			g.used -= n
			g.grant()
			g.mu.Unlock()
		})
	}
}

// busy is the #busy refusal saying why, its retry_after the wait.
func (g *admission) busy(why string) *contract.Problem {
	p := contract.NewProblem(contract.Busy, "", "the server is busy with other batches: "+why+"; send it again after retry_after seconds, or send smaller batches")
	p.RetryAfter = max(1, int(math.Ceil(g.wait.Seconds())))
	return p
}

// queued is how many batches wait.
func (g *admission) queued() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.queue)
}

// What one item of each kind of batch holds at its peak, its answer's
// bytes included, with a quarter over: a 1,000-item batch's peak live
// heap (GOGC=5, GODEBUG=gctrace=1) over the heap after load, the
// decoder's index built whole (about 21 MiB), on the data month's
// artifact with the seed and the demo set (pkg/ui/demo) loaded. A decode
// batch's answer is streamed (api.decodeStream), so it holds its
// requests, decodeFlush bytes of answer and the decode at hand: 64
// 1,000-item batches at once held 0.25 MiB each, plain, and 0.22 to 0.34
// MiB, full, whatever the shape (each held 10 and 38 MiB when its answer
// was marshalled whole); a translation 2 MiB, 6 MiB with five
// vocabularies in to; a fit 3 MiB, and 0.5 KiB more
// for each stock row it answers, up to its limit (a yard of 5,000 rows
// a fit's 1,000 items each matched: 54 MiB at limit 100); an acceptance
// of 1,000 to 10,000 rows 2 to 7 MiB, its answer 1.5 KiB a row, which
// MCP holds three times.
const (
	// decodeStreamCost is a decode batch's whatever its items: its
	// decodeFlush buffer, and the decode it is writing and that
	// decode's JSON, a full one's included; decodeCost and
	// fullDecodeCost an item of it, its request and what each decode
	// leaves until the next.
	decodeStreamCost = 64 << 10
	decodeCost       = 320
	fullDecodeCost   = 448
	translateCost    = 8 << 10
	fitCost          = 4 << 10
	fitRowCost       = 640
	// acceptanceRowCost is a row of the page an acceptance decodes and
	// scores at once; acceptanceMemoCost is contract's acceptanceMemo,
	// what it keeps across pages, whose decodes a page's rows may all
	// differ in; acceptanceAnswerCost a row of its answer.
	acceptanceRowCost    = 4 << 10
	acceptanceMemoCost   = 16 << 20
	acceptanceAnswerCost = 5 << 10
	// acceptanceStockRowCost is a row of a stock source an acceptance
	// names: a synthetic yard file of 100,000 rows, each its own VIN,
	// scored whole held 7 MiB over the heap after load (73 B a row), at
	// limit 100 and 1,000 alike.
	acceptanceStockRowCost = 96
	// fitCandidateRows is how many stock rows a candidate-shaped fit (one
	// naming a part) is weighed as answering for each of its limit's
	// candidates and each stock kind it asks for: a candidate is a
	// fitment, which may stand for several rows on the shelf and in the
	// yard. A bound, not a measurement.
	fitCandidateRows = 10
)

// decodeBatchCost is a POST /v1/decode's weight, held until its answer
// is written.
func decodeBatchCost(reqs []contract.Request) int64 {
	n := int64(decodeStreamCost)
	for _, r := range reqs {
		if r.Full {
			n += fullDecodeCost
		} else {
			n += decodeCost
		}
	}
	return n
}

// fitBatchCost is a POST /v1/fit's weight: each item's, and each stock
// row its page may answer: its limit's, for each stock kind it asks for,
// and fitCandidateRows of them for each candidate when it names a part.
func fitBatchCost(reqs []contract.FitRequest) int64 {
	var n int64
	for _, r := range reqs {
		n += fitCost
		if len(r.Stock) > 0 {
			rows := int64(cmp.Or(r.Limit, contract.DefaultListLimit)) * int64(len(r.Stock))
			if r.Part != nil {
				rows *= fitCandidateRows
			}
			n += rows * fitRowCost
		}
	}
	return n
}

// acceptanceCost is an acceptance's weight: the page of rows it scores
// at once (contract.MaxBatch, or its rows when they are fewer and it
// names no stock source), the memo it keeps when it reads more than a
// page, its answer's rows, and stockRows, the rows of the stock sources
// it names. It is held while the acceptance scores; what a caller keeps
// of it afterwards, as the pages keep a stock source's score, is outside
// the budget once it is given back.
func acceptanceCost(req contract.AcceptanceRequest, stockRows int64) int64 {
	page := int64(len(req.Rows))
	if len(req.Stock) > 0 || page > contract.MaxBatch {
		page = contract.MaxBatch
	}
	var memo int64
	if page == contract.MaxBatch {
		memo = acceptanceMemoCost
	}
	answer := int64(contract.DefaultAcceptanceLimit)
	if req.Limit.Valid {
		answer = int64(req.Limit.V)
	}
	if req.Each != nil {
		answer = 0
	}
	return page*acceptanceRowCost + memo + answer*acceptanceAnswerCost + stockRows*acceptanceStockRowCost
}

// stockRows is how many rows d's stock files named in names hold, as
// their latest load or reload counted them. A connector's are read at
// request time and counted nowhere, so they add nothing.
func stockRows(d decodeService, names []string) int64 {
	if len(names) == 0 {
		return 0
	}
	var n int64
	for _, f := range (pages{d}).LoadInfo().Vocabularies {
		if f.StockCounts != nil && f.Rows != nil && slices.Contains(names, f.Name) {
			n += int64(*f.Rows)
		}
	}
	return n
}

// admitAcceptance admits req's weight in g, d's stock sources counted.
func admitAcceptance(ctx context.Context, g *admission, d decodeService, req contract.AcceptanceRequest) (func(), error) {
	return g.acquire(ctx, acceptanceCost(req, stockRows(d, req.Stock)))
}

// admitted is the service the MCP server and the pages answer with: d,
// its acceptances admitted by g, so neither surface goes around the
// budget. The API's routes admit their batches themselves, to hold the
// bytes until the answer is written.
type admitted struct {
	decodeService
	g *admission
}

// LoadInfo is d's, as pages reads it: the wrapper must not hide it.
func (a admitted) LoadInfo() contract.Info { return pages{a.decodeService}.LoadInfo() }

func (a admitted) Acceptance(ctx context.Context, req contract.AcceptanceRequest) (contract.Acceptance, error) {
	release, err := admitAcceptance(ctx, a.g, a.decodeService, req)
	if err != nil {
		return contract.Acceptance{}, err
	}
	defer release()
	return a.decodeService.Acceptance(ctx, req)
}

// cgroupMemoryMax is the path of the process's cgroup v2 memory limit.
const cgroupMemoryMax = "/sys/fs/cgroup/memory.max"

// setMemoryLimit is serve's soft memory limit, in bytes, and where it
// came from: GOMEMLIMIT's when it is set (off included, math.MaxInt64);
// else, when memoryMax holds a cgroup v2 limit, seven tenths of it,
// which it sets (debug.SetMemoryLimit), so the runtime collects harder
// before the container is killed; else none, math.MaxInt64.
func setMemoryLimit(getenv func(string) string, memoryMax string) (int64, string) {
	if getenv("GOMEMLIMIT") != "" {
		return debug.SetMemoryLimit(-1), "GOMEMLIMIT"
	}
	b, err := os.ReadFile(memoryMax)
	if err != nil { // no cgroup v2: no limit to keep under
		return math.MaxInt64, "none"
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil || n <= 0 { // "max": the cgroup sets no limit
		return math.MaxInt64, "none"
	}
	limit := n / 10 * 7
	debug.SetMemoryLimit(limit)
	return limit, "7/10 of the cgroup's memory.max"
}

// batchBudget is the batch budget's bytes, and where they came from, for
// spec, as parseBudget reads it: its size, else, for auto, half of what
// limit, the soft memory limit, leaves over the live heap now, the loaded
// data's; none (0) without a limit. auto is measured once, at startup:
// what is kept later (stock files reloaded larger, the pages' kept
// scores) is not seen. With no room left over the loaded data, auto is 1
// byte, so every batch runs alone, never that memory is unbounded.
func batchBudget(spec string, limit int64) (int64, string) {
	n, err := parseBudget(spec)
	if err != nil { // serve's setup refused it: unreachable
		panic(err)
	}
	if n >= 0 {
		return n, "--batch-memory"
	}
	if limit == math.MaxInt64 {
		return 0, "auto, no memory limit"
	}
	runtime.GC()
	s := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(s)
	if n := (limit - int64(s[0].Value.Uint64())) / 2; n > 0 {
		return n, "auto"
	}
	return 1, "auto, no room over the loaded data: every batch runs alone"
}

// parseBudget reads --batch-memory: a size as GOMEMLIMIT spells one, a
// whole number of bytes with an optional B, KiB, MiB, GiB or TiB suffix;
// 0 for no budget; or "" or auto, -1.
func parseBudget(s string) (int64, error) {
	if s == "" || s == "auto" {
		return -1, nil
	}
	units := []struct {
		suffix string
		shift  uint
	}{{"TiB", 40}, {"GiB", 30}, {"MiB", 20}, {"KiB", 10}, {"B", 0}}
	num, shift := s, uint(0)
	for _, u := range units {
		if v, ok := strings.CutSuffix(s, u.suffix); ok {
			num, shift = v, u.shift
			break
		}
	}
	n, err := strconv.ParseInt(num, 10, 64)
	if err != nil || n < 0 || n > math.MaxInt64>>shift {
		return 0, fmt.Errorf("--batch-memory %q: want a size as GOMEMLIMIT spells one (512MiB), 0 or auto", s)
	}
	return n << shift, nil
}

// mib is n bytes in whole MiB, for the log.
func mib(n int64) string {
	if n == math.MaxInt64 {
		return "none"
	}
	return fmt.Sprintf("%d MiB", n>>20)
}
