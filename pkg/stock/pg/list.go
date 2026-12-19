package pg

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/stock"
)

var _ stock.FieldLister = (*Source)(nil)

// reasonEnded is a page asked of a reading after its Close; reasonBroken
// a page whose read stopped with no answer, a panic in it.
const (
	reasonEnded  = "the reading of its rows was closed"
	reasonBroken = "a page of the reading of its rows broke off, which ended the reading"
)

// List opens a reading of the relation's every row (stock.Lister), at
// most limit rows a page, in the order the relation's plan reads them,
// each row as a lookup serves it, a shelf row with its part type or its
// fitment's. A row with a null id or location is never listed.
//
// The reading is a REPEATABLE READ, READ ONLY transaction on one
// connection, held until Close, and a cursor in it over the relation
// (ADR 0020). The cursor's snapshot is taken when it opens and every page
// reads it, so the rows a scoreboard sums are the relation's at one
// moment, whatever a sync changes meanwhile, and no row is read twice or
// missed. Each page is one FETCH under the statement timeout, bounded as
// a lookup is, reading on from where the last stopped: the reading reads
// the relation once, with no sort, and needs no index. Synchronized scans
// are off in it, and a cursor never runs in parallel, so two readings
// read unchanged rows in the same order while the relation's plan and
// physical layout are unchanged: an ANALYZE that re-plans a join, or a
// VACUUM FULL, CLUSTER or pg_repack that rewrites the relation, may
// change it. A page that fails ends the reading.
//
// The reading reads one page ahead: once Next has answered a page, the
// next one is read while the caller works on it, so the database and the
// caller take turns no more. At most one page is read at a time, and the
// reading holds at most that one beside the one it answered.
//
// The reading holds one of the source's connections until Close, and
// Close of the source waits for it. At most max(1, MaxConnections-1)
// readings are open at once, so that a lookup always has a connection
// of its own when there are two or more: a reading waits for its turn
// under ctx, bounded as a connection is, and answers unavailable when
// none comes.
func (s *Source) List(ctx context.Context, limit int) (stock.Pages, error) {
	return s.list(ctx, limit, nil)
}

// ListFields is List, each row's fields holding only its members named
// fields (stock.FieldLister): the reading selects each as a column of its
// own, not the whole object, so the members no caller reads are never
// sent (ADR 0020's amendment of 2026-12-18). A name with a NUL, or that
// is not UTF-8, names no member: jsonb holds none, and the database would
// refuse the query that asked for it.
func (s *Source) ListFields(ctx context.Context, limit int, fields []string) (stock.Pages, error) {
	// jsonb's order of keys, by length, then bytes: the object of a row's
	// members is the one jsonb would write of them.
	members := slices.SortedFunc(slices.Values(fields), func(a, b string) int {
		return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
	})
	members = slices.DeleteFunc(slices.Compact(members), func(m string) bool { return strings.IndexByte(m, 0) >= 0 || !utf8.ValidString(m) })
	if members == nil {
		members = []string{} // none: an empty object, not the whole one
	}
	return s.list(ctx, limit, members)
}

// list is List, of rows with only their fields' members named members
// when it is not nil, in jsonb's order (ListFields).
func (s *Source) list(ctx context.Context, limit int, members []string) (stock.Pages, error) {
	q, pool, err := s.ready(ctx)
	if err != nil {
		return nil, err
	}
	read := q.list
	if members != nil {
		read = q.listOf(members)
	}
	bctx, cancel := context.WithTimeout(ctx, s.c.ConnectTimeout+s.c.StatementTimeout)
	defer cancel()
	select {
	case s.readings <- struct{}{}:
	case <-bctx.Done():
		if ctx.Err() != nil {
			return nil, &stock.Unavailable{Reason: reasonCancelled}
		}
		return nil, &stock.Unavailable{Reason: fmt.Sprintf("all %d of the readings of its rows it allows at once were open until this one's deadline", cap(s.readings))}
	}
	conn, err := pool.Acquire(bctx)
	if err != nil {
		<-s.readings
		return nil, s.acquireFailed(ctx, pool, err)
	}
	// One round trip: with no arguments, Exec sends the statements as one
	// simple query.
	if _, err := conn.Exec(bctx, "BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY; SET LOCAL synchronize_seqscans = off; DECLARE nitrovin_rows NO SCROLL CURSOR FOR "+read); err != nil {
		conn.Release() // in a failed transaction, which the pool destroys
		<-s.readings
		return nil, s.unavailable(ctx, err)
	}
	rctx, stop := context.WithCancel(context.Background())
	return &pages{s: s, q: q, members: members, fetch: "FETCH " + strconv.Itoa(max(limit, 1)) + " FROM nitrovin_rows", ctx: rctx, cancel: stop, conn: conn}, nil
}

// pages is a reading of a Source's rows.
type pages struct {
	s *Source
	q *queries
	// members are the fields' members the reading selects, nil for the
	// whole object.
	members []string
	fetch   string
	// ctx is the reading's own, which a page is read under: a page read
	// ahead outlives the Next that started it. cancel stops the page
	// under way when the Next waiting for it stops waiting.
	ctx    context.Context
	cancel context.CancelFunc

	mu sync.Mutex
	// conn is the reading's, nil once it has ended.
	conn *pgxpool.Conn
	// next is the page being read, or read and not yet answered; nil
	// when there is none. reading is true while a page is read on conn,
	// and closed once Close is called: the page's read ends the reading
	// then.
	next            chan page
	reading, closed bool
	// done is true once a page has read the last row; err is the failure
	// that ended the reading.
	done bool
	err  error
	// oldest is the oldest row time read so far, written by the page
	// under way alone.
	oldest string
}

// page is one page read: its rows, or the failure, or the panic of the
// read, which the Next answering it panics with, carrying the stack of
// the read that panicked.
type page struct {
	rows  []stock.Row
	err   error
	panic *contract.Panic
}

// Next answers the next page: the one read ahead, when there is one,
// once it is read, and reads the one after it.
func (p *pages) Next(ctx context.Context) ([]stock.Row, stock.Meta, error) {
	p.mu.Lock()
	switch {
	case p.err != nil:
		defer p.mu.Unlock()
		return nil, stock.Meta{}, p.err
	case p.closed:
		p.mu.Unlock()
		return nil, stock.Meta{}, &stock.Unavailable{Reason: reasonEnded}
	case p.done && p.next == nil:
		p.mu.Unlock()
		return []stock.Row{}, stock.Meta{}, nil
	case p.next == nil:
		p.start()
	}
	next := p.next
	p.mu.Unlock()

	var got page
	select {
	case got = <-next:
	case <-ctx.Done():
		// The caller stopped waiting: the reading ends, its page under way
		// stopped, as a read under ctx would be.
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.err == nil {
			p.err = &stock.Unavailable{Reason: reasonCancelled}
		}
		p.cancel()
		if !p.reading {
			p.end()
		}
		return nil, stock.Meta{}, p.err
	}
	got.panic.Repanic()
	if got.err != nil {
		return nil, stock.Meta{}, got.err
	}
	if len(got.rows) == 0 {
		// The caller asks past the last page, done with every one before
		// it: the source's Health says how old the rows are. A page read
		// ahead that finds the end says nothing until it is asked for, so
		// a reading closed, or a caller that fails, before then changes
		// nothing.
		p.s.mu.Lock()
		p.s.asOf = p.oldest
		p.s.mu.Unlock()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.next = nil
	if len(got.rows) > 0 && !p.closed && p.err == nil {
		p.start()
	}
	return got.rows, stock.Meta{}, nil
}

// start reads the next page on conn, apart from its caller, which holds
// p.mu: its answer comes on p.next. However the read ends, a panic in it
// too, the page is read: a read that fails ends the reading, as does a
// Close meanwhile.
func (p *pages) start() {
	next := make(chan page, 1)
	p.next, p.reading = next, true
	go func() {
		got := page{err: &stock.Unavailable{Reason: reasonBroken}}
		defer func() {
			p.mu.Lock()
			p.reading = false
			switch {
			case got.err != nil:
				if p.err == nil {
					p.err = got.err
				}
				p.end()
			case p.closed, p.err != nil:
				p.end()
			case len(got.rows) == 0:
				p.done = true
			}
			p.mu.Unlock()
			next <- got
		}()
		// Deferred last, it runs first: the stack is the read's, still
		// unwound to the frame that panicked, for the Next that panics
		// again with it elsewhere.
		defer contract.Recover(&got.panic)
		got.rows, got.err = p.read()
	}()
}

// read fetches one page, bounded as a lookup is.
func (p *pages) read() ([]stock.Row, error) {
	s := p.s
	bctx, cancel := context.WithTimeout(p.ctx, s.c.ConnectTimeout+s.c.StatementTimeout)
	defer cancel()
	// FETCH names a cursor of this transaction alone, so it is never
	// prepared: sent as a simple query, its rows come as text.
	res, err := p.conn.Query(bctx, p.fetch, pgx.QueryExecModeSimpleProtocol)
	if err != nil {
		return nil, s.unavailable(p.ctx, err)
	}
	out := make([]stock.Result, 1)
	if _, err := scan(res, p.q, s.order, p.members, s.info.Holds, stock.MatchedVehicle, out); err != nil {
		return nil, s.unavailable(p.ctx, err)
	}
	rows := out[0].Rows
	for i := range rows {
		if t := rows[i].AsOf; t != "" && (p.oldest == "" || t < p.oldest) {
			p.oldest = t
		}
	}
	if s.info.Holds == stock.Shelf {
		// A numbered row matches by its fitment, whose type is its part
		// type; one with no number by its part type and vehicle.
		for i := range rows {
			r := &rows[i]
			switch {
			case r.Fitment != nil:
				r.Matched, r.PartTypes = stock.MatchedFitment, []string{r.Fitment.Type}
			case r.PartType != "":
				r.PartTypes = []string{r.PartType}
			}
			r.PartType = ""
		}
	}
	return rows, nil
}

// Close ends the reading: at once, or, while a page is read, when that
// read returns.
func (p *pages) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	if !p.reading {
		p.end()
	}
}

// end rolls the reading's transaction back, which closes its cursor, and
// gives its connection and its turn back. A rollback that fails leaves
// the connection in its transaction, and the pool destroys it rather than
// reuse it.
func (p *pages) end() {
	if p.conn == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), p.s.c.StatementTimeout)
	defer cancel()
	_, _ = p.conn.Exec(ctx, "ROLLBACK") // read only: nothing to keep, and the pool handles a failure
	p.conn.Release()
	p.conn = nil
	p.cancel()
	<-p.s.readings
}
