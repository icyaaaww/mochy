package data_test

import (
	"context"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execution/app"
	executiondata "github.com/mochyai/mochy/internal/execution/data"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/testkit"
)

// openedStream is a stream whose gen-1 GenStart committed and is
// registered with the batcher.
func openedStream(t *testing.T, e *env) (kernel.ExecID, kernel.LeaseRef) {
	t.Helper()
	id, l := newStream(t, e)
	must(t, "gen start", appendChunks(t, e, id, 0, l, genStart(1, l.Gen, 1)))
	e.st.Batcher().Opened(id, l, domain.KindTool)
	return id, l
}

func tail(t *testing.T, e *env, id kernel.ExecID) int64 {
	t.Helper()
	var h domain.StreamHead
	must(t, "head", do(t, e, func(u app.Unit) error {
		var err error
		h, err = u.Stream().Head(bg, id)
		return err
	}))
	return h.Tail
}

// result reads a Write's answer, failing when there is none yet.
func result(t *testing.T, what string, res <-chan error) error {
	t.Helper()
	select {
	case err := <-res:
		return err
	default:
		t.Fatalf("%s: no answer yet", what)
		return nil
	}
}

func pendingAnswer(t *testing.T, what string, res <-chan error) {
	t.Helper()
	select {
	case err := <-res:
		t.Fatalf("%s: answered %v before the flush", what, err)
	default:
	}
}

func testBatchNoGenStart(t *testing.T, e *env) {
	id, l := newStream(t, e)
	b := e.st.Batcher()
	wantErr(t, "never opened", result(t, "write", b.Write(id, l, []domain.Chunk{data(1, l.Gen, 1, "x")})), domain.ErrNoGenStart)
	b.Opened(id, l, domain.KindTool)
	next := kernel.LeaseRef{Key: l.Key, Gen: l.Gen + 1}
	wantErr(t, "unopened newer gen", result(t, "write", b.Write(id, next, []domain.Chunk{data(1, next.Gen, 1, "x")})), domain.ErrNoGenStart)
	b.Opened(id, next, domain.KindTool)
	wantErr(t, "older gen", result(t, "write", b.Write(id, l, []domain.Chunk{data(1, l.Gen, 1, "x")})), domain.ErrStaleGen)
}

func testBatchFlush(t *testing.T, e *env) {
	b := e.st.Batcher()
	a, la := openedStream(t, e)
	c, lc := openedStream(t, e)
	r1 := b.Write(a, la, []domain.Chunk{data(2, la.Gen, 1, "a1")})
	r2 := b.Write(a, la, []domain.Chunk{data(3, la.Gen, 1, "a2"), data(4, la.Gen, 1, "a3")})
	r3 := b.Write(c, lc, []domain.Chunk{data(2, lc.Gen, 1, "c1")})
	pendingAnswer(t, "a1", r1)
	must(t, "flush", b.Flush(bg))
	for _, r := range []<-chan error{r1, r2, r3} {
		must(t, "flushed write", result(t, "flushed write", r))
	}
	if ta, tc := tail(t, e, a), tail(t, e, c); ta != 4 || tc != 2 {
		t.Fatalf("tails %d %d, want 4 2", ta, tc)
	}
	r4 := b.Write(a, la, []domain.Chunk{data(5, la.Gen, 1, "a4")})
	must(t, "second flush", b.Flush(bg))
	must(t, "second write", result(t, "second write", r4))
}

// testStreamWakeSplit: SubscribeStream wakes own only for this Store's
// batcher flushes; a direct append, another process's flush and a Resync
// wake wake.
//
// Wakes reach the two channels in the order the Hints were sent, so each
// step acts twice: the second action is a sentinel behind the first. When
// the sentinel's wake has arrived, a stray wake of the first action on the
// other channel is already there, and one look settles it: no step waits
// for time to pass, and none leaves a late wake for the next.
func testStreamWakeSplit(t *testing.T, e *env) {
	id, l := openedStream(t, e)
	wake, own, stop := e.st.SubscribeStream(t.Context(), id)
	defer stop()
	next := func() int64 { return tail(t, e, id) + 1 }
	flush := func(b *executiondata.Batcher) func() {
		return func() {
			r := b.Write(id, l, []domain.Chunk{data(next(), l.Gen, 1, "x")})
			must(t, "flush", b.Flush(bg))
			must(t, "flushed write", result(t, "flushed write", r))
		}
	}
	direct := func() {
		seq := next() // read before the Tx: a second Tx inside it would wait for the first
		must(t, "direct append", do(t, e, func(u app.Unit) error {
			return u.Stream().Append(bg, id, seq-1, l, []domain.Chunk{data(seq, l.Gen, 1, "x")})
		}))
	}
	other, err := executiondata.New(e.db, executiondata.BatchOptions{Period: time.Hour})
	must(t, "other store", err)
	other.Batcher().Opened(id, l, domain.KindTool)

	// A subscription may open with a Resync of its own; the first own wake
	// comes after it, so it is taken by then.
	flush(e.st.Batcher())()
	recvWake(t, "the first own flush", own)
	drained(wake)

	for _, c := range []struct {
		name      string
		want, not <-chan struct{}
		act       func()
	}{
		{"own flush", own, wake, flush(e.st.Batcher())},
		{"direct append", wake, own, direct},
		{"other flush", wake, own, flush(other.Batcher())},
	} {
		c.act()
		recvWake(t, c.name, c.want)
		c.act()
		recvWake(t, c.name+" sentinel", c.want)
		if !drained(c.not) {
			t.Fatalf("%s: woke the other channel too", c.name)
		}
	}

	if e.db.Engine() != store.EnginePG {
		return // the SQLite bus is in-process and never resyncs
	}
	must(t, "kill the listener", e.db.Read(bg, func(_ context.Context, q store.Snapshot) error {
		rows, err := query.Of(q).Query(`SELECT pg_terminate_backend(pid) FROM pg_stat_activity
			WHERE datname = current_database() AND pid <> pg_backend_pid() AND query ILIKE 'LISTEN%'`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
		}
		return rows.Err()
	}))
	recvWake(t, "resync", wake)
	direct()
	recvWake(t, "resync sentinel", wake)
	if !drained(own) {
		t.Fatal("resync: woke the other channel too")
	}
}

// recvWake waits for a wake on ch.
func recvWake(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(testkit.Patience):
		t.Fatalf("%s: no wake", what)
	}
}

// drained takes a wake off ch if there is one, and reports whether there
// was none left after it.
func drained(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return false
	default:
		return true
	}
}

func testBatchZombie(t *testing.T, e *env) {
	b := e.st.Batcher()
	id, l := openedStream(t, e)
	takeover(t, e, l)
	r := b.Write(id, l, []domain.Chunk{data(2, l.Gen, 1, "z")})
	must(t, "flush", b.Flush(bg))
	wantErr(t, "zombie flush", result(t, "zombie", r), store.ErrLeaseLost)
	wantErr(t, "later write", result(t, "later", b.Write(id, l, []domain.Chunk{data(3, l.Gen, 1, "z")})), store.ErrLeaseLost)
	if n := tail(t, e, id); n != 1 {
		t.Fatalf("zombie wrote: tail %d", n)
	}
}

// testBatchZombieAlone (old TestAppendEventBatchFailsBadRunsAlone): one
// flush carries two streams, one taken over; its writer gets ErrLeaseLost
// and the other commits and moves its tail.
func testBatchZombieAlone(t *testing.T, e *env) {
	b := e.st.Batcher()
	lost, ll := openedStream(t, e)
	kept, kl := openedStream(t, e)
	takeover(t, e, ll)
	rLost := b.Write(lost, ll, []domain.Chunk{data(2, ll.Gen, 1, "z")})
	rKept := b.Write(kept, kl, []domain.Chunk{data(2, kl.Gen, 1, "k")})
	must(t, "flush", b.Flush(bg))
	wantErr(t, "lost stream", result(t, "lost", rLost), store.ErrLeaseLost)
	must(t, "kept stream", result(t, "kept", rKept))
	if n := tail(t, e, lost); n != 1 {
		t.Fatalf("lost stream wrote: tail %d", n)
	}
	if n := tail(t, e, kept); n != 2 {
		t.Fatalf("kept stream tail %d, want 2", n)
	}
}

// testBatchCutSettlesWithTx: a cut's writes are acknowledged by its Tx's
// commit; a Tx that ends without one puts them back, for the next cut of a
// redo or, with none, the next flush.
func testBatchCutSettlesWithTx(t *testing.T, e *env) {
	b := e.st.Batcher()
	id, l := openedStream(t, e)
	r1 := b.Write(id, l, []domain.Chunk{data(2, l.Gen, 1, "a")})
	var r2 <-chan error
	err := e.db.InTx(bg, func(_ context.Context, tx store.Tx) error {
		cs, expected, err := b.Cut(tx, id)
		must(t, "cut", err)
		if len(cs) != 1 || expected != 1 {
			t.Fatalf("cut %d chunks after %d", len(cs), expected)
		}
		_, _, err = b.Cut(tx, id)
		wantErr(t, "second cut", err, app.ErrCutOutstanding)
		r2 = b.Write(id, l, []domain.Chunk{data(3, l.Gen, 1, "b")})
		must(t, "flush behind a cut", b.Flush(bg))
		pendingAnswer(t, "write behind the cut", r2)
		return errRollback
	})
	wantErr(t, "rolled back", err, errRollback)
	pendingAnswer(t, "rolled-back cut", r1)

	// The next Tx, as a redo of the first, cuts the same writes again: the
	// rolled-back cut settles inline, without a flush in between.
	must(t, "redo", do(t, e, func(u app.Unit) error {
		cs, expected, err := b.Cut(u.Tx(), id)
		if err != nil {
			return err
		}
		if len(cs) != 2 || expected != 1 {
			t.Fatalf("redo cut %d chunks after %d, want 2 after 1", len(cs), expected)
		}
		return u.Stream().Append(bg, id, expected, l, cs)
	}))
	must(t, "r1", result(t, "r1", r1))
	must(t, "r2", result(t, "r2", r2))

	// With no later cut, the flush puts a rolled-back cut back and writes it.
	r3 := b.Write(id, l, []domain.Chunk{data(4, l.Gen, 1, "c")})
	err = e.db.InTx(bg, func(_ context.Context, tx store.Tx) error {
		if _, _, err := b.Cut(tx, id); err != nil {
			return err
		}
		return errRollback
	})
	wantErr(t, "rolled back again", err, errRollback)
	must(t, "flush after rollback", b.Flush(bg))
	must(t, "r3", result(t, "r3", r3))
	if n := tail(t, e, id); n != 4 {
		t.Fatalf("tail %d, want 4", n)
	}
}

// testBatchAdoptParentFence: an adopted child's writes go in the flush Tx
// while its parent holds its lease, and are refused once the parent lost
// it, with the parent's own writes.
func testBatchAdoptParentFence(t *testing.T, e *env) {
	st, err := executiondata.New(e.db, executiondata.BatchOptions{Period: time.Hour})
	must(t, "store", err)
	b := st.Batcher()
	parent, lp := openedStream(t, e)
	b.Opened(parent, lp, domain.KindTool)
	child, lc := newStream(t, e)
	must(t, "child gen start", appendChunks(t, e, child, 0, lc, genStart(1, lc.Gen, 1)))
	b.Opened(child, lc, domain.KindTool)
	b.Adopt(parent, child, lc)
	res := b.Write(child, lc, []domain.Chunk{data(2, lc.Gen, 1, "a")})
	must(t, "flush", b.Flush(bg))
	must(t, "child write", result(t, "child", res))
	takeover(t, e, lp)
	res = b.Write(child, lc, []domain.Chunk{data(3, lc.Gen, 1, "b")})
	must(t, "flush after parent lost", b.Flush(bg))
	wantErr(t, "child write after parent lost", result(t, "child", res), store.ErrLeaseLost)
	if n := tail(t, e, child); n != 2 {
		t.Fatalf("child tail %d, want 2: nothing after the parent lost its lease", n)
	}
	wantErr(t, "parent write", result(t, "parent", b.Write(parent, lp, []domain.Chunk{data(2, lp.Gen, 1, "x")})), store.ErrLeaseLost)
}
