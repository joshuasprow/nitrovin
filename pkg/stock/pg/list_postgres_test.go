package pg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/nitrovin"
	"github.com/joshuasprow/nitrovin/pkg/stock"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

// listedRows is a shelf for the listing tests: three rows of one id (a
// relation's ids need not be unique), one row with no id and one with no
// location, and nvtest.gated, the same
// rows behind a gate: a query on it waits while another session holds
// advisory lock 441.
const listedRows = `DROP SCHEMA IF EXISTS nvtest CASCADE;
CREATE SCHEMA nvtest;
CREATE TABLE nvtest.listed (id text, location text, type text, number text, side text, part_type text,
  vehicle_make text, vehicle_model text, year smallint, fields jsonb, as_of timestamptz);
INSERT INTO nvtest.listed VALUES
  ('L-1', 'north', 'mirror', 'MR-1001', 'left', NULL, NULL, NULL, NULL, '{"price": 129.5}', '2026-11-01 08:00:00+00'),
  ('L-2', 'north', NULL, NULL, NULL, 'mirror', 'Dodge', 'Ram 1500', 2010, '{}', NULL),
  ('L-3', 'north', 'mirror', 'MR-1001', 'right', NULL, NULL, NULL, NULL, '{"n": 1}', NULL),
  ('L-3', 'south', 'mirror', 'MR-1001', 'right', NULL, NULL, NULL, NULL, '{"n": 2}', NULL),
  ('L-3', 'east', 'mirror', 'MR-1001', 'right', NULL, NULL, NULL, NULL, '{"n": 3}', NULL),
  ('L-4', 'north', 'engine', 'EN-57', NULL, NULL, NULL, NULL, NULL, '{}', NULL),
  ('L-5', 'north', 'engine', 'EN-57', NULL, NULL, NULL, NULL, NULL, '{}', NULL),
  ('L-6', 'north', 'engine', 'EN-57', NULL, NULL, NULL, NULL, NULL, '{}', NULL),
  (NULL, 'north', 'engine', 'EN-57', NULL, NULL, NULL, NULL, NULL, '{}', NULL),
  ('L-7', NULL, 'engine', 'EN-57', NULL, NULL, NULL, NULL, NULL, '{}', NULL);
CREATE FUNCTION nvtest.gate() RETURNS boolean LANGUAGE sql VOLATILE AS
  $$ SELECT pg_advisory_lock_shared(441); SELECT pg_advisory_unlock_shared(441) $$;
CREATE VIEW nvtest.gated AS SELECT * FROM nvtest.listed WHERE nvtest.gate()`

// settled waits until reading p reads no page: the page it reads ahead
// has been read.
func settled(t *testing.T, p stock.Pages) {
	t.Helper()
	r := p.(*pages)
	for i := 0; ; i++ {
		r.mu.Lock()
		reading := r.reading
		r.mu.Unlock()
		if !reading {
			return
		}
		if i == 300 {
			t.Fatal("the page read ahead was not read in 3 s")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// listed is a row as a listing test writes it: its id, location, how it
// matches, its part types and fields.
func listed(r stock.Row) string {
	return fmt.Sprintf("%s %s %s %v %s", r.ID, r.Location, r.Matched, r.PartTypes, r.Fields)
}

// TestListPostgres: a connector lists every row with an id and a
// location once, ids shared or not, a page of at most the limit at a
// time; each shelf row with its part types, as a lookup serves it
// otherwise. A reading sees the relation as it was when it opened,
// whatever changes meanwhile; the next reading sees the changes, and a
// third, of unchanged rows, reads them in the same order. A reading reads
// the page after the one it answered before it is asked for it. A page
// past the statement timeout ends the reading, unavailable, and gives its
// connection back; Close with a page under way returns at once, and the
// page gives its connection back when it ends; a Next whose context ends
// while its page is read answers at once, and the page, stopped, gives
// its connection back. With every reading the source allows open, one
// fewer than its connections, another reading is unavailable and a fit
// lookup still answers. A page that panics ends its reading and gives its
// connection and its turn back.
func TestListPostgres(t *testing.T) {
	conn, u := testDB(t)
	exec(t, conn, listedRows)
	t.Cleanup(func() { exec(t, conn, `DROP SCHEMA IF EXISTS nvtest CASCADE`) })
	ctx := context.Background()

	// read lists s three rows a page, calling between after the first
	// page: the rows, written by listed, and each page's size.
	read := func(t *testing.T, s *Source, between func()) ([]string, []int) {
		t.Helper()
		p, err := s.List(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		var out []string
		var sizes []int
		for {
			rows, _, err := p.Next(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) == 0 {
				return out, sizes
			}
			for _, r := range rows {
				out = append(out, listed(r))
			}
			sizes = append(sizes, len(rows))
			if len(sizes) == 1 && between != nil {
				between()
			}
		}
	}
	s := connector(t, "nvtest.listed", u.String(), "")
	// A reading closed before its caller asks past its last page says
	// nothing of how old the rows are (#499): not before the page read
	// ahead ends, nor once it has found the end unasked, as when the
	// caller fails scoring the last page.
	for _, limit := range []int{3, 100} {
		early, err := s.List(ctx, limit)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := early.Next(ctx); err != nil {
			t.Fatal(err)
		}
		settled(t, early)
		early.Close()
		if h := s.Health(); h.AsOf != "" {
			t.Errorf("as of %q after a reading of %d a page closed after its first; want none", h.AsOf, limit)
		}
	}
	want := []string{
		`L-1 north fitment [mirror] {"price": 129.5}`, `L-2 north vehicle [mirror] {}`,
		`L-3 north fitment [mirror] {"n": 1}`, `L-3 south fitment [mirror] {"n": 2}`, `L-3 east fitment [mirror] {"n": 3}`,
		`L-4 north fitment [engine] {}`, `L-5 north fitment [engine] {}`, `L-6 north fitment [engine] {}`,
	}
	changed := false
	got, sizes := read(t, s, func() {
		exec(t, conn, `DELETE FROM nvtest.listed WHERE id = 'L-5';
INSERT INTO nvtest.listed (id, location, type, number, fields) VALUES ('L-45', 'north', 'engine', 'EN-57', '{}');
UPDATE nvtest.listed SET fields = '{"price": 1}' WHERE id = 'L-4'`)
		changed = true
	})
	if !changed || !slices.Equal(got, want) || !slices.Equal(sizes, []int{3, 3, 2}) {
		t.Errorf("rows %q in pages of %v\nwant %q in pages of 3, 3, 2, as the reading opened on them", got, sizes, want)
	}
	want[5], want[6] = `L-4 north fitment [engine] {"price": 1}`, `L-45 north fitment [engine] {}`
	slices.Sort(want)
	got, _ = read(t, s, nil)
	if sorted := slices.Sorted(slices.Values(got)); !slices.Equal(sorted, want) {
		t.Errorf("the next reading's rows %q\nwant %q", sorted, want)
	}
	if again, _ := read(t, s, nil); !slices.Equal(again, got) {
		t.Errorf("a reading of unchanged rows %q\nwant the last reading's order %q", again, got)
	}
	// A reading of every row says how old they are in Health (#499): the
	// oldest row time, the latest such reading's.
	if h := s.Health(); h.AsOf != "2026-11-01T08:00:00Z" {
		t.Errorf("as of %q after a reading of every row; want L-1's, the one row time", h.AsOf)
	}
	exec(t, conn, `CREATE TABLE nvtest.aged AS SELECT * FROM nvtest.listed`)
	aged := connector(t, "nvtest.aged", u.String(), "")
	read(t, aged, nil)
	exec(t, conn, `UPDATE nvtest.aged SET as_of = '2026-12-01 08:00:00+00' WHERE id = 'L-1'`)
	if read(t, aged, nil); aged.Health().AsOf != "2026-12-01T08:00:00Z" {
		t.Errorf("as of %q after the next reading of every row, its one row newer; want that row's", aged.Health().AsOf)
	}
	p, err := s.List(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	rows, _, err := p.Next(ctx)
	p.Close()
	if err != nil || rows[0].AsOf != "2026-11-01T08:00:00Z" || rows[0].Fitment == nil || rows[0].Fitment.Side != vocab.SideLeft ||
		rows[1].Vehicle == nil || rows[1].Vehicle.Entry["model"] != "Ram 1500" || *rows[1].Year != 2010 || rows[1].Fitment != nil {
		t.Errorf("rows %+v, %v; want L-1 with its as_of and fitment, L-2 with its vehicle and year", rows, err)
	}

	gate := func(lock bool) {
		t.Helper()
		if lock {
			exec(t, conn, `SELECT pg_advisory_lock(441)`)
		} else {
			exec(t, conn, `SELECT pg_advisory_unlock(441)`)
		}
	}
	t.Run("statement timeout", func(t *testing.T) {
		s := connector(t, "nvtest.gated", u.String(), `,"statement_timeout_ms":300`)
		p, err := s.List(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		if rows, _, err := p.Next(ctx); err != nil || len(rows) != 3 {
			t.Fatalf("the first page: %d rows, %v", len(rows), err)
		}
		settled(t, p)
		gate(true)
		defer gate(false)
		// The second page was read ahead, before the gate closed; the
		// third, read ahead now, waits at the gate past the timeout.
		start := time.Now()
		if rows, _, err := p.Next(ctx); err != nil || len(rows) != 3 {
			t.Fatalf("the second page, read ahead: %d rows, %v", len(rows), err)
		}
		if took := time.Since(start); took > 100*time.Millisecond {
			t.Errorf("the second page, read ahead, took %v to answer", took)
		}
		_, _, err = p.Next(ctx)
		u, _ := errors.AsType[*stock.Unavailable](err)
		if want := "the query ran past its statement timeout, 300 ms"; u == nil || u.Reason != want {
			t.Errorf("the page past the timeout: %v; want unavailable, %q", err, want)
		}
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("the page took %v with a 300 ms statement timeout", took)
		}
		if _, _, again := p.Next(ctx); again != err {
			t.Errorf("a page after the failure: %v; want the failure again", again)
		}
		if n := s.pool.Stat().AcquiredConns(); n != 0 {
			t.Errorf("%d connections held after the reading failed; want none", n)
		}
	})

	t.Run("close", func(t *testing.T) {
		s := connector(t, "nvtest.gated", u.String(), `,"statement_timeout_ms":10000`)
		p, err := s.List(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		gate(true)
		done := make(chan error, 1)
		go func() {
			_, _, err := p.Next(ctx)
			done <- err
		}()
		for i := 0; ; i++ {
			var n int
			if err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE wait_event = 'advisory' AND query LIKE 'FETCH % FROM nitrovin_rows'`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n == 1 {
				break
			}
			if i == 40 {
				t.Fatal("the page never waited at the gate")
			}
			time.Sleep(50 * time.Millisecond)
		}
		start := time.Now()
		p.Close()
		if took := time.Since(start); took > 500*time.Millisecond {
			t.Errorf("Close took %v with a page under way", took)
		}
		gate(false)
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("the page: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("the page did not end 3 s after the gate opened")
		}
		if n := s.pool.Stat().AcquiredConns(); n != 0 {
			t.Errorf("%d connections held after the closed reading's page ended; want none", n)
		}
		if _, _, err := p.Next(ctx); err == nil {
			t.Error("a page after Close answered")
		}
	})

	t.Run("cancel", func(t *testing.T) {
		s := connector(t, "nvtest.gated", u.String(), `,"statement_timeout_ms":10000`)
		p, err := s.List(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		gate(true)
		defer gate(false)
		cctx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() {
			_, _, err := p.Next(cctx)
			done <- err
		}()
		for i := 0; ; i++ {
			var n int
			if err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE wait_event = 'advisory' AND query LIKE 'FETCH % FROM nitrovin_rows'`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n == 1 {
				break
			}
			if i == 40 {
				t.Fatal("the page never waited at the gate")
			}
			time.Sleep(50 * time.Millisecond)
		}
		cancel()
		select {
		case err := <-done:
			if u, _ := errors.AsType[*stock.Unavailable](err); u == nil || u.Reason != reasonCancelled {
				t.Errorf("the page whose context ended: %v; want unavailable, %q", err, reasonCancelled)
			}
		case <-time.After(time.Second):
			t.Fatal("the page did not answer 1 s after its context ended")
		}
		for i := 0; s.pool.Stat().AcquiredConns() != 0; i++ {
			if i == 300 {
				t.Fatal("the stopped page held its connection 3 s after its context ended, the gate still closed")
			}
			time.Sleep(10 * time.Millisecond)
		}
	})

	t.Run("lookups keep a connection", func(t *testing.T) {
		s := connector(t, "nvtest.listed", u.String(), `,"max_connections":3,"connect_timeout_ms":200,"statement_timeout_ms":200`)
		var open []stock.Pages
		defer func() {
			for _, p := range open {
				p.Close()
			}
		}()
		for range 2 {
			p, err := s.List(ctx, 3)
			if err != nil {
				t.Fatal(err)
			}
			open = append(open, p)
			if _, _, err := p.Next(ctx); err != nil {
				t.Fatal(err)
			}
		}
		third, err := s.List(ctx, 3)
		if third != nil {
			open = append(open, third)
		}
		un, _ := errors.AsType[*stock.Unavailable](err)
		if want := "all 2 of the readings of its rows it allows at once were open until this one's deadline"; un == nil || un.Reason != want {
			t.Errorf("a third reading of 3 connections: %v; want unavailable, %q", err, want)
		}
		if rs, _, err := s.ShelfByFitment(ctx, mirrorKey, stock.Page{Limit: 10}); err != nil || len(rs[0].Rows) != 1 || rs[0].Rows[0].ID != "L-1" {
			t.Errorf("a fit lookup with two readings open: %+v, %v; want L-1", rs, err)
		}
		open[0].Close()
		p, err := s.List(ctx, 3)
		if err != nil {
			t.Fatalf("a reading after one closed: %v", err)
		}
		open = append(open, p)
	})

	t.Run("a page that panics", func(t *testing.T) {
		s := connector(t, "nvtest.listed", u.String(), `,"max_connections":2,"connect_timeout_ms":200,"statement_timeout_ms":200`)
		p, err := s.List(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		p.(*pages).q = nil // scan reads the queries' vehicle columns first
		func() {
			defer func() {
				// The panic carries the stack of the read that panicked, though
				// it was read apart from Next: its faulting frame is scan.
				switch v := recover().(type) {
				case nil:
					t.Error("the page with no queries did not panic")
				case *contract.Panic:
					if !strings.Contains(string(v.Stack), "pkg/stock/pg.scan(") {
						t.Errorf("the panic's stack names no pg.scan, the frame that panicked:\n%s", v.Stack)
					}
				default:
					t.Errorf("the page panicked with %T %v; want a *contract.Panic with the read's stack", v, v)
				}
			}()
			_, _, _ = p.Next(ctx)
		}()
		_, _, err = p.Next(ctx)
		un, _ := errors.AsType[*stock.Unavailable](err)
		if un == nil || un.Reason != reasonBroken {
			t.Errorf("a page after the panic: %v; want unavailable, %q", err, reasonBroken)
		}
		// The one reading 2 connections allow, and its connection, are free.
		again, err := s.List(ctx, 3)
		if err != nil {
			t.Fatalf("a reading after the panic: %v", err)
		}
		defer again.Close()
		var n int
		for {
			rows, _, err := again.Next(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) == 0 {
				break
			}
			n += len(rows)
		}
		if n != 8 {
			t.Errorf("the reading after the panic listed %d rows; want 8", n)
		}
	})
}

// TestListPlansPostgres: through the security_barrier views of
// testdata/vocab/stock/live/views.sql, filled with 3,000 rows a table, as
// the role that reads them, a reading reads each table once, a page at a
// time: after each page the table's scans have returned no more of its
// rows than the pages listed, the shelf view's other shelf among them,
// and one page more. A query per page that sorts the view, as a keyset
// or an ordered query over a barrier view does, or one that counts its
// way to an offset, returns every row of the table at the first page.
func TestListPlansPostgres(t *testing.T) {
	conn, u := testDB(t)
	exec(t, conn, resetViews)
	views, err := os.ReadFile("../../../testdata/vocab/stock/live/views.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(t, conn, string(views))
	t.Cleanup(func() { exec(t, conn, resetViews) })
	exec(t, conn, `INSERT INTO parts.shelf (shelf, stock_id, bin, part_class, catalog_no, hand, attrs)
SELECT CASE WHEN g % 10 = 0 THEN 'annex' ELSE 'main' END, 'S-' || md5(g::text), 'bin-' || g % 40, 'class-' || g % 50, 'NO-' || g, 'left', jsonb_build_object('price', g)
FROM generate_series(1, 3000) g;
INSERT INTO yard.vehicles (stock_id, lot, vpic_make, vpic_model, vpic_year, make, model, model_year, attrs)
SELECT 'Y-' || md5(g::text), 'lot-' || g % 30, 474, 1000 + g % 200, 1990 + g % 35, 'Make', 'Model', 1990 + g % 35, '{}'
FROM generate_series(1, 3000) g;
ANALYZE parts.shelf, yard.vehicles`)
	ctx := context.Background()

	const fixtures = "../../../testdata/vocab"
	files, err := vocab.Open(fixtures+"/fitment", fixtures+"/stock/live")
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*vocab.File{}
	for _, f := range files {
		byName[f.Name] = f
	}
	reader := withUser(u, "nitrovin_stock", "stock-reader")
	for _, r := range []struct {
		source, table string
		listed        int // of the table's 3,000 rows
	}{
		{"shelf-stock", "parts.shelf", 2700},
		{"yard-stock", "yard.vehicles", 3000},
	} {
		t.Run(r.source, func(t *testing.T) {
			var table uint32
			if err := conn.QueryRow(ctx, `SELECT $1::regclass::oid`, r.table).Scan(&table); err != nil {
				t.Fatal(err)
			}
			s := New(stock.Declared{File: byName[r.source], Catalog: byName["parts-catalog"], Vehicles: byName["catalog-models"]}, reader)
			t.Cleanup(s.Close)
			const limit = 100
			p, err := s.List(ctx, limit)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			// read is how many of the table's rows the reading's scans
			// have returned, asked in the reading's own transaction.
			read := func() int {
				t.Helper()
				var n int
				if err := p.(*pages).conn.QueryRow(ctx, `SELECT pg_stat_get_xact_tuples_returned($1) + pg_stat_get_xact_tuples_fetched($1)`, table).Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n
			}
			listed := 0
			for {
				rows, _, err := p.Next(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if len(rows) == 0 {
					break
				}
				listed += len(rows)
				// The pages listed, the page read ahead, and one page more.
				settled(t, p)
				if n, most := read(), (listed+limit)*3000/r.listed+limit; n > most {
					t.Fatalf("after %d rows listed, the scans have returned %d of %s's rows; want at most %d", listed, n, r.table, most)
				}
			}
			if n := read(); listed != r.listed || n < listed || n > 3000+limit {
				t.Errorf("listed %d rows, the scans returned %d of %s's 3000; want %d listed and the table read once", listed, n, r.table, r.listed)
			}
		})
	}
}

// TestAcceptancePostgres: acceptance scores the connectors over the
// views of testdata/vocab/stock/live/views.sql, holding the rows of
// testdata/vocab/stock's shelf and yard, read as their role, exactly as
// it scores the same rows loaded as files: every verdict, every
// scoreboard, the same rows in the same order; each source block says
// kind live, its connector and relation, and no version or as_of.
func TestAcceptancePostgres(t *testing.T) {
	conn, u := testDB(t)
	exec(t, conn, resetViews)
	views, err := os.ReadFile("../../../testdata/vocab/stock/live/views.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(t, conn, string(views))
	t.Cleanup(func() { exec(t, conn, resetViews) })

	d, err := nitrovin.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	const fixtures = "../../../testdata/vocab"
	committed, err := vocab.Open(fixtures, fixtures+"/fitment", fixtures+"/stock")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, f := range committed {
		switch f.Name {
		case "shelf-stock":
			seed(t, conn, d, f, "main", dir)
		case "yard-stock":
			seed(t, conn, d, f, "", dir)
		}
	}
	scoring := []string{fixtures, fixtures + "/fitment", fixtures + "/profile", fixtures + "/acceptance"}
	live := open(t, d, map[string]string{"NITROVIN_STOCK_DSN": withUser(u, "nitrovin_stock", "stock-reader")}, append(scoring, fixtures+"/stock/live")...)
	t.Cleanup(live.Close)
	files := open(t, d, nil, append(scoring, dir)...)
	t.Cleanup(files.Close)

	req := contract.AcceptanceRequest{Stock: []string{"shelf-stock", "yard-stock"}, Vocabularies: map[string]string{"part_code": "listing", "interchange": "interchange"}, Now: fitNow}
	answer := func(tr *nitrovin.Translator) map[string]any {
		t.Helper()
		a, err := tr.Acceptance(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	a, b := answer(live), answer(files)
	for _, src := range a["sources"].([]any) {
		block := src.(map[string]any)
		if block["kind"] != "live" || block["connector"] != "postgres" || block["relation"] == nil || block["status"] != "available" || block["as_of"] != nil {
			t.Errorf("live source %v", block)
		}
		for _, k := range []string{"kind", "connector", "relation"} {
			delete(block, k)
		}
	}
	for _, src := range b["sources"].([]any) {
		block := src.(map[string]any)
		delete(block, "kind")
		delete(block, "as_of")   // a file's header time; the views keep no as_of
		delete(block, "version") // a file's own; a live source has none
	}
	for _, ans := range []map[string]any{a, b} {
		for _, p := range ans["profiles"].([]any) {
			for _, src := range p.(map[string]any)["sources"].([]any) {
				delete(src.(map[string]any), "kind")
			}
		}
	}
	if total := a["total"]; total != float64(9) {
		t.Errorf("live total %v; want the 9 rows of shelf-stock and yard-stock", total)
	}
	if !reflect.DeepEqual(a, b) {
		la, _ := json.Marshal(a)
		lb, _ := json.Marshal(b)
		t.Errorf("live\n%s\nfiles\n%s", la, lb)
	}
	var ids []string
	for _, r := range a["rows"].([]any) {
		ids = append(ids, r.(map[string]any)["id"].(string))
	}
	if !slices.Equal(ids, []string{"S-1", "S-2", "S-3", "S-4", "S-5", "Y-1", "Y-2", "Y-3", "Y-4"}) {
		t.Errorf("rows %q; want every row of each source once, in id order", ids)
	}
}

// TestAcceptanceByVINPostgres: a connector's header that says
// acceptance_vehicle vin (#466), over the rows of
// testdata/vocab/stock/vin's shelf in the view stock.shelf_stock, is
// scored as that file is: every verdict and scoreboard alike. Beside the
// same connector without the member, its row with no VIN and no vehicle
// field is unknown on the marketplace's unmapped-model, no-field, where
// the other reaches the row's catalog vehicle; its rows with a VIN or a
// vehicle field get every profile's verdict they do there.
func TestAcceptanceByVINPostgres(t *testing.T) {
	conn, u := testDB(t)
	exec(t, conn, resetViews)
	views, err := os.ReadFile("../../../testdata/vocab/stock/live/views.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(t, conn, string(views))
	t.Cleanup(func() { exec(t, conn, resetViews) })

	d, err := nitrovin.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	const fixtures = "../../../testdata/vocab"
	committed, err := vocab.Open(fixtures, fixtures+"/fitment", fixtures+"/stock/vin")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(committed, func(f *vocab.File) bool { return f.Name == "shelf-filed" })
	if i < 0 || committed[i].AcceptanceVehicle != vocab.AcceptanceVehicleVIN {
		t.Fatal("testdata/vocab/stock/vin has no shelf-filed saying acceptance_vehicle vin")
	}
	seed(t, conn, d, committed[i], "main", t.TempDir())
	connector := func(member string) string {
		dir := t.TempDir()
		header := `{"format":1,"kind":"stock","name":"shelf-filed","version":"2026.12.01","source":"shelf","catalog":"parts-catalog",` + member +
			`"connector":{"postgres":{"relation":"stock.shelf_stock","dsn_env":"NITROVIN_STOCK_DSN"}}}` + "\n"
		if err := os.WriteFile(filepath.Join(dir, "shelf-filed.jsonl"), []byte(header), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	scoring := []string{fixtures, fixtures + "/fitment", fixtures + "/profile", fixtures + "/acceptance"}
	env := map[string]string{"NITROVIN_STOCK_DSN": withUser(u, "nitrovin_stock", "stock-reader")}
	byVIN := open(t, d, env, append(scoring, connector(`"acceptance_vehicle":"vin",`))...)
	t.Cleanup(byVIN.Close)
	byCatalog := open(t, d, env, append(scoring, connector(""))...)
	t.Cleanup(byCatalog.Close)
	file := open(t, d, nil, append(scoring, fixtures+"/stock/vin")...)
	t.Cleanup(file.Close)

	req := contract.AcceptanceRequest{Stock: []string{"shelf-filed"}, Vocabularies: map[string]string{"part_code": "listing", "interchange": "interchange", "vehicle": "yard-vehicles"}, Now: fitNow}
	answer := func(tr *nitrovin.Translator) (map[string]any, map[string]string) {
		t.Helper()
		a, err := tr.Acceptance(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		verdicts := map[string]string{}
		for _, r := range a.Rows {
			b, err := json.Marshal(r.Verdicts)
			if err != nil {
				t.Fatal(err)
			}
			verdicts[r.ID] = string(b)
		}
		b, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		for _, src := range out["sources"].([]any) {
			block := src.(map[string]any)
			if block["status"] != "available" {
				t.Fatalf("source %v", block)
			}
			for _, k := range []string{"kind", "connector", "relation", "as_of", "version"} {
				delete(block, k)
			}
		}
		for _, p := range out["profiles"].([]any) {
			for _, src := range p.(map[string]any)["sources"].([]any) {
				delete(src.(map[string]any), "kind")
			}
		}
		return out, verdicts
	}
	live, vin := answer(byVIN)
	fromFile, _ := answer(file)
	if !reflect.DeepEqual(live, fromFile) {
		la, _ := json.Marshal(live)
		lb, _ := json.Marshal(fromFile)
		t.Errorf("live\n%s\nfile\n%s", la, lb)
	}
	_, catalog := answer(byCatalog)
	if len(vin) != 3 || len(catalog) != 3 {
		t.Fatalf("%d and %d rows scored; want shelf-filed's 3", len(vin), len(catalog))
	}
	const unknown = `{"reason":"unmapped-model","field":"vin","fix":"Map the vehicle's model in the fleet vocabulary.","why":"no-field"}`
	if !strings.Contains(vin["F-1"], unknown) || strings.Contains(catalog["F-1"], `"unmapped-model"`) {
		t.Errorf("F-1, no VIN, filed under a 2010 Ram: by VIN %s\nby catalog %s\nwant unmapped-model undecided, no-field, by VIN alone, and the catalog vehicle mapped", vin["F-1"], catalog["F-1"])
	}
	for _, id := range []string{"F-2", "F-3"} {
		if vin[id] != catalog[id] {
			t.Errorf("%s by VIN: %s\nwant what it is by its catalog vehicle: %s", id, vin[id], catalog[id])
		}
	}
}

// TestListFieldsPostgres: a reading of some of fields' members answers
// each row's fields as a whole reading does, less the other members: in
// the header's order, then jsonb's, each member's text as jsonb gives it,
// a member the row lacks absent, and an empty object for a row whose
// fields are null or no object. A view that builds fields builds it once
// a row, however many members are read.
func TestListFieldsPostgres(t *testing.T) {
	conn, u := testDB(t)
	exec(t, conn, `DROP SCHEMA IF EXISTS nvtest CASCADE;
CREATE SCHEMA nvtest;
CREATE TABLE nvtest.members (id text, location text, type text, number text, side text, part_type text,
  vehicle_make text, vehicle_model text, year smallint, fields jsonb);
INSERT INTO nvtest.members VALUES
  ('M-1', 'north', 'mirror', 'MR-1001', 'left', NULL, NULL, NULL, NULL,
   '{"vin": "1D7RV1GT5AS123456", "price": 129.50, "comments": "a long note", "q\"\\x": [1, {"b": null}], "grade": null, "zz": "Ünï \u0001"}'),
  ('M-2', 'north', 'mirror', 'MR-1001', 'right', NULL, NULL, NULL, NULL, '{"comments": "nothing read"}'),
  ('M-3', 'north', 'mirror', 'MR-1001', 'right', NULL, NULL, NULL, NULL, NULL),
  ('M-4', 'north', 'mirror', 'MR-1001', 'right', NULL, NULL, NULL, NULL, '[1, 2]'),
  ('M-5', 'north', 'mirror', 'MR-1001', 'right', NULL, NULL, NULL, NULL, '"text"');
CREATE FUNCTION nvtest.build(id text) RETURNS jsonb LANGUAGE plpgsql IMMUTABLE AS
  $$ BEGIN RAISE NOTICE 'built'; RETURN jsonb_build_object('price', 1, 'vin', id, 'comments', 'x'); END $$;
CREATE VIEW nvtest.built AS SELECT id, location, type, number, side, part_type, vehicle_make, vehicle_model, year,
  nvtest.build(id) AS fields FROM nvtest.members`)
	t.Cleanup(func() { exec(t, conn, `DROP SCHEMA IF EXISTS nvtest CASCADE`) })
	ctx := context.Background()

	dir := t.TempDir()
	header := `{"format":1,"kind":"stock","name":"shelf-live","version":"1","source":"shelf","catalog":"parts-catalog","fields":["price","vin"],"connector":{"postgres":{"relation":"nvtest.members","dsn_env":"DSN"}}}`
	if err := os.WriteFile(filepath.Join(dir, "shelf-live.jsonl"), []byte(header+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := vocab.Open("../../../testdata/vocab/fitment", dir)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*vocab.File{}
	for _, f := range files {
		byName[f.Name] = f
	}
	s := New(stock.Declared{File: byName["shelf-live"], Catalog: byName["parts-catalog"], Vehicles: byName["catalog-models"]}, u.String())
	t.Cleanup(s.Close)

	// fields lists s, of the members named, or whole for nil: each row's
	// id and fields.
	fields := func(names []string) []string {
		t.Helper()
		var p stock.Pages
		var err error
		if names == nil {
			p, err = s.List(ctx, 2)
		} else {
			p, err = s.ListFields(ctx, 2, names)
		}
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		var out []string
		for {
			rows, _, err := p.Next(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) == 0 {
				return out
			}
			for _, r := range rows {
				out = append(out, r.ID+" "+string(r.Fields))
			}
		}
	}
	whole := []string{
		`M-1 {"price": 129.50, "vin": "1D7RV1GT5AS123456", "zz": "Ünï \u0001", "q\"\\x": [1, {"b": null}], "grade": null, "comments": "a long note"}`,
		`M-2 {"comments": "nothing read"}`, `M-3 {}`, `M-4 {}`, `M-5 {}`,
	}
	if got := fields(nil); !slices.Equal(got, whole) {
		t.Fatalf("the whole reading: %q\nwant %q", got, whole)
	}
	want := []string{
		`M-1 {"price": 129.50, "vin": "1D7RV1GT5AS123456", "zz": "Ünï \u0001", "q\"\\x": [1, {"b": null}], "grade": null}`,
		`M-2 {}`, `M-3 {}`, `M-4 {}`, `M-5 {}`,
	}
	if got := fields([]string{"vin", "price", "absent", `q"\x`, "grade", "zz", "price", "nul\x00", "bad\xff"}); !slices.Equal(got, want) {
		t.Errorf("the reading of some members: %q\nwant %q", got, want)
	}
	if got, want := fields([]string{}), []string{`M-1 {}`, `M-2 {}`, `M-3 {}`, `M-4 {}`, `M-5 {}`}; !slices.Equal(got, want) {
		t.Errorf("the reading of no member: %q\nwant %q", got, want)
	}

	// The view's fields, built once a row: a reading of three of its
	// members builds them five times for five rows, a notice each.
	built := connector(t, "nvtest.built", u.String(), "")
	q, _, err := built.ready(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := pgx.ParseConfig(u.String())
	if err != nil {
		t.Fatal(err)
	}
	var notices atomic.Int32
	cfg.OnNotice = func(*pgconn.PgConn, *pgconn.Notice) { notices.Add(1) }
	nc, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close(ctx)
	rows, err := nc.Query(ctx, q.listOf([]string{"vin", "price", "comments"}), pgx.QueryExecModeSimpleProtocol)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for rows.Next() {
		n++
	}
	if err := rows.Err(); err != nil || n != 5 {
		t.Fatalf("the view's reading: %d rows, %v; want 5", n, err)
	}
	if got := notices.Load(); got != 5 {
		t.Errorf("the view built fields %d times for 5 rows; want once a row", got)
	}
}
