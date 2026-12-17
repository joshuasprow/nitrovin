package pg

import (
	"context"
	"strconv"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/joshuasprow/nitrovin/pkg/stock"
)

var _ stock.Lister = (*Source)(nil)

// reasonEnded is a page asked of a reading after its Close.
const reasonEnded = "the reading of its rows was closed"

// List opens a reading of the relation's every row (stock.Lister), at
// most limit rows a page, in the relation's own order, each row as a
// lookup serves it, a shelf row with its part type or its fitment's. A
// row with a null id or location is never listed.
//
// The reading is a REPEATABLE READ, READ ONLY transaction on one
// connection, held until Close, and a cursor in it over the relation
// (ADR 0020). The cursor's snapshot is taken when it opens and every page
// reads it, so the rows a scoreboard sums are the relation's at one
// moment, whatever a sync changes meanwhile, and no row is read twice or
// missed. Each page is one FETCH under the statement timeout, bounded as
// a lookup is, reading on from where the last stopped: the reading reads
// the relation once, with no sort, and needs no index. Synchronized scans
// are off in it, and a cursor never runs in parallel, so two readings of
// unchanged rows read them in the same order. A page that fails ends the
// reading. The reading holds one of the source's connections until
// Close, and Close of the source waits for it.
func (s *Source) List(ctx context.Context, limit int) (stock.Pages, error) {
	q, pool, err := s.ready(ctx)
	if err != nil {
		return nil, err
	}
	bctx, cancel := context.WithTimeout(ctx, s.c.ConnectTimeout+s.c.StatementTimeout)
	defer cancel()
	conn, err := pool.Acquire(bctx)
	if err != nil {
		return nil, s.acquireFailed(ctx, pool, err)
	}
	// One round trip: with no arguments, Exec sends the statements as one
	// simple query.
	if _, err := conn.Exec(bctx, "BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY; SET LOCAL synchronize_seqscans = off; DECLARE nitrovin_rows NO SCROLL CURSOR FOR "+q.list); err != nil {
		conn.Release() // in a failed transaction, which the pool destroys
		return nil, s.unavailable(ctx, err)
	}
	return &pages{s: s, q: q, fetch: "FETCH " + strconv.Itoa(max(limit, 1)) + " FROM nitrovin_rows", conn: conn}, nil
}

// pages is a reading of a Source's rows.
type pages struct {
	s     *Source
	q     *queries
	fetch string

	mu sync.Mutex
	// conn is the reading's, nil once it has ended.
	conn *pgxpool.Conn
	// busy is true while a page is read, and closed once Close is
	// called: the page's read ends the reading then.
	busy, closed bool
	// done is true once a page has read the last row; err is the failure
	// that ended the reading.
	done bool
	err  error
}

// Next answers the next page.
func (p *pages) Next(ctx context.Context) ([]stock.Row, stock.Meta, error) {
	p.mu.Lock()
	switch {
	case p.err != nil:
		defer p.mu.Unlock()
		return nil, stock.Meta{}, p.err
	case p.closed:
		p.mu.Unlock()
		return nil, stock.Meta{}, &stock.Unavailable{Reason: reasonEnded}
	case p.done:
		p.mu.Unlock()
		return []stock.Row{}, stock.Meta{}, nil
	}
	p.busy = true
	p.mu.Unlock()

	rows, err := p.read(ctx)

	p.mu.Lock()
	defer p.mu.Unlock()
	p.busy = false
	if err != nil {
		p.err = err
		p.end()
		return nil, stock.Meta{}, err
	}
	if p.closed {
		p.end()
	}
	p.done = len(rows) == 0
	return rows, stock.Meta{}, nil
}

// read fetches one page, bounded as a lookup is.
func (p *pages) read(ctx context.Context) ([]stock.Row, error) {
	s := p.s
	bctx, cancel := context.WithTimeout(ctx, s.c.ConnectTimeout+s.c.StatementTimeout)
	defer cancel()
	// FETCH names a cursor of this transaction alone, so it is never
	// prepared: sent as a simple query, its rows come as text.
	res, err := p.conn.Query(bctx, p.fetch, pgx.QueryExecModeSimpleProtocol)
	if err != nil {
		return nil, s.unavailable(ctx, err)
	}
	out := make([]stock.Result, 1)
	if _, err := scan(res, p.q, s.order, s.info.Holds, stock.MatchedVehicle, out); err != nil {
		return nil, s.unavailable(ctx, err)
	}
	rows := out[0].Rows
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
	if !p.busy {
		p.end()
	}
}

// end rolls the reading's transaction back, which closes its cursor, and
// gives its connection back. A rollback that fails leaves the connection
// in its transaction, and the pool destroys it rather than reuse it.
func (p *pages) end() {
	if p.conn == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), p.s.c.StatementTimeout)
	defer cancel()
	_, _ = p.conn.Exec(ctx, "ROLLBACK") // read only: nothing to keep, and the pool handles a failure
	p.conn.Release()
	p.conn = nil
}
