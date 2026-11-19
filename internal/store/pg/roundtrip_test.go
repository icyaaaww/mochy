package pg_test

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// rtProxy forwards TCP to PG and counts the frontend's round trips: each
// Sync ('S') ends an extended-protocol exchange and each Query ('Q') is a
// simple-protocol one, so their sum is the waits for the server.
type rtProxy struct {
	ln     net.Listener
	target string
	syncs  atomic.Int64
	simple atomic.Int64
	parses atomic.Int64
	wg     sync.WaitGroup
}

func (p *rtProxy) trips() int64 { return p.syncs.Load() + p.simple.Load() }

func newRTProxy(t *testing.T, target string) *rtProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &rtProxy{ln: ln, target: target}
	go p.accept()
	t.Cleanup(func() { _ = ln.Close(); p.wg.Wait() })
	return p
}

func (p *rtProxy) accept() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		s, err := net.Dial("tcp", p.target)
		if err != nil {
			_ = c.Close()
			continue
		}
		p.wg.Add(2)
		go func() { defer p.wg.Done(); _, _ = io.Copy(c, s); _ = c.Close() }()
		go func() { defer p.wg.Done(); p.count(c, s); _ = s.Close() }()
	}
}

// count copies the frontend stream, reading the untyped startup message
// first and typed messages after it.
func (p *rtProxy) count(from net.Conn, to net.Conn) {
	var hdr [5]byte
	if _, err := io.ReadFull(from, hdr[:4]); err != nil {
		return
	}
	n := binary.BigEndian.Uint32(hdr[:4])
	body := make([]byte, n-4)
	if _, err := io.ReadFull(from, body); err != nil {
		return
	}
	if _, err := to.Write(append(hdr[:4:4], body...)); err != nil {
		return
	}
	for {
		if _, err := io.ReadFull(from, hdr[:]); err != nil {
			return
		}
		switch hdr[0] {
		case 'S':
			p.syncs.Add(1)
		case 'Q':
			p.simple.Add(1)
		case 'P':
			p.parses.Add(1)
		}
		body := make([]byte, binary.BigEndian.Uint32(hdr[1:])-4)
		if _, err := io.ReadFull(from, body); err != nil {
			return
		}
		if _, err := to.Write(append(hdr[:5:5], body...)); err != nil {
			return
		}
	}
}

// TestRoundTripsPerStatement measures what count_trace measured on the old
// server (memory reference_bun_pgx_three_rtt): the round trips per
// statement once a connection has seen it. Statements use placeholders,
// so pgx's statement cache hits: a repeated statement is one round trip
// (Bind/Execute/Sync on the cached prepared statement), plus one simple
// Query each for BEGIN and COMMIT. That is the old simple protocol's cost
// without replanning every call (perf#13), so store/pg stays on the
// extended protocol; a switch to simple protocol fails here.
func TestRoundTripsPerStatement(t *testing.T) {
	dsn := matrix.PGDatabase(t)
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	p := newRTProxy(t, u.Host)
	u.Host = p.ln.Addr().String()
	q := u.Query()
	// One pool connection besides the lock connection, and no renewal
	// within the test, so every counted trip is the workload's.
	q.Set("max_conns", "2")
	q.Set("liveness_ttl", "10m")
	u.RawQuery = q.Encode()
	db := open(t, u.String())
	mustTx(t, db, func(tx store.Tx) error {
		_, err := query.Of(tx).Exec(`CREATE TABLE rt (k text PRIMARY KEY, v bigint)`)
		return err
	})
	const stmts = 3
	work := func(i int) {
		t.Helper()
		err := db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
			x := query.Of(tx)
			if _, err := x.Exec(`INSERT INTO rt (k, v) VALUES (?, ?) ON CONFLICT (k) DO UPDATE SET v = rt.v + 1`, "k", i); err != nil {
				return err
			}
			var v int64
			if err := x.QueryRow(`SELECT v FROM rt WHERE k = ?`, "k").Scan(&v); err != nil {
				return err
			}
			_, err := x.Exec(`UPDATE rt SET v = ? WHERE k = ?`, v, "k")
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	trips0, parses0 := p.trips(), p.parses.Load()
	work(0)
	t.Logf("first run: %d round trips, %d parses for %d statements", p.trips()-trips0, p.parses.Load()-parses0, stmts)

	const runs = 20
	syncs0, simple0, parses0 := p.syncs.Load(), p.simple.Load(), p.parses.Load()
	for i := 1; i <= runs; i++ {
		work(i)
	}
	syncs, simple, parses := p.syncs.Load()-syncs0, p.simple.Load()-simple0, p.parses.Load()-parses0
	t.Logf("steady: %d extended + %d simple round trips, %d parses over %d runs of %d statements",
		syncs, simple, parses, runs, stmts)
	if syncs != runs*stmts || simple != runs*2 {
		t.Errorf("steady round trips = %d extended + %d simple, want %d + %d (one per statement on its prepared statement, plus BEGIN and COMMIT)",
			syncs, simple, runs*stmts, runs*2)
	}
	if parses != 0 {
		t.Errorf("steady parses = %d, want 0: the statement cache missed", parses)
	}
}
