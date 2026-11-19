package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/testkit"
)

// shortConfig renews every 100ms and stops after 200ms of failures.
var shortConfig = Config{MaxTxDuration: 75 * time.Millisecond, LivenessTTL: 300 * time.Millisecond}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	testkit.Eventually(t, what, testkit.Patience, cond)
}

func acquireErr(f *fixture, key string) error {
	return f.db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
		_, err := f.db.Leases().Acquire(tx, key)
		return err
	})
}

// TestSelfStop: renewals failing past 2/3 TTL, or a renewal finding the
// row dead, end the identity; a new one registers only after every Hold of
// the old one is done, and the old row goes in the same Tx.
func TestSelfStop(t *testing.T) {
	cause := map[string]func(f *fixture, holder string){
		"renewal failing": func(f *fixture, _ string) { f.procs.failRenew(errors.New("connection refused")) },
		"row expired":     func(f *fixture, holder string) { f.procs.kill(holder) },
	}
	for name, stop := range cause {
		t.Run(name, func(t *testing.T) {
			f := newFixtureConfig(t, store.EngineSQLite, shortConfig)
			old := f.db.Process().Holder()
			held, done := f.db.Process().Hold(context.Background(), "k")
			if err := acquireErr(f, "k"); err != nil {
				t.Fatal(err)
			}
			stop(f, old)
			select {
			case <-held.Done():
			case <-time.After(2 * time.Second):
				t.Fatal("the held ctx survived the self-stop")
			}
			if !errors.Is(context.Cause(held), store.ErrProcessStopped) {
				t.Fatalf("cause = %v", context.Cause(held))
			}
			f.procs.failRenew(nil)
			_, done2 := f.db.Process().Hold(context.Background(), "x")
			if err := acquireErr(f, "x"); !errors.Is(err, store.ErrProcessStopped) {
				t.Fatalf("Acquire while stopped = %v", err)
			}
			done2()
			time.Sleep(300 * time.Millisecond)
			if f.procs.alive(f.db.Process().Holder()) {
				t.Fatal("a new identity registered while the old one's Hold was still open")
			}
			// Read before done: done pokes the timer, which can register
			// and Resync before this goroutine runs again.
			before := f.bus.resynced()
			done()
			waitFor(t, "a new identity", func() bool { return f.procs.alive(f.db.Process().Holder()) })
			waitFor(t, "a Resync after re-registering", func() bool { return f.bus.resynced() > before })
			if f.db.Process().Holder() == old {
				t.Fatal("the identity was reused")
			}
			f.procs.mu.Lock()
			_, kept := f.procs.rows[old]
			f.procs.mu.Unlock()
			if kept {
				t.Fatal("the old row was not deleted on re-registering")
			}
		})
	}
}

// TestReconcile: at a renewal, keys this identity holds but no longer
// Holds are let go and a Resync follows; Held keys stay.
func TestReconcile(t *testing.T) {
	f := newFixtureConfig(t, store.EngineSQLite, shortConfig)
	kept := acquireT(t, f, "kept")
	_, done := f.db.Process().Hold(context.Background(), "leaked")
	if err := acquireErr(f, "leaked"); err != nil {
		t.Fatal(err)
	}
	done()
	waitFor(t, "the leaked key let go", func() bool {
		f.leases.mu.Lock()
		defer f.leases.mu.Unlock()
		return f.leases.rows["leaked"].Holder == ""
	})
	waitFor(t, "a Resync", func() bool { return f.bus.resynced() > 0 })
	f.leases.mu.Lock()
	s := f.leases.rows["kept"]
	f.leases.mu.Unlock()
	if s.Gen != kept.Gen || s.Holder != f.db.Process().Holder() {
		t.Fatalf("held key changed: %+v", s)
	}
}

// TestRetire: Retire marks the row dead, publishes the liveness Hint and
// refuses Acquire; the timer does not register again.
func TestRetire(t *testing.T) {
	f := newFixtureConfig(t, store.EngineSQLite, shortConfig)
	h := f.db.Process().Holder()
	held := func() context.Context {
		c, done := f.db.Process().Hold(context.Background(), "k")
		t.Cleanup(done)
		return c
	}()
	if err := f.db.Process().Retire(context.Background()); err != nil {
		t.Fatal(err)
	}
	<-held.Done()
	if f.procs.alive(h) || !errors.Is(context.Cause(held), store.ErrProcessStopped) {
		t.Fatalf("after Retire: alive %v, cause %v", f.procs.alive(h), context.Cause(held))
	}
	if err := acquireErr(f, "k"); !errors.Is(err, store.ErrProcessStopped) {
		t.Fatalf("Acquire after Retire = %v", err)
	}
	f.bus.mu.Lock()
	last := f.bus.published[len(f.bus.published)-1]
	f.bus.mu.Unlock()
	if len(last) != 1 || last[0].Topic != store.LivenessTopic {
		t.Fatalf("published %v, want the liveness Hint", last)
	}
	time.Sleep(300 * time.Millisecond)
	f.procs.mu.Lock()
	n := len(f.procs.rows)
	f.procs.mu.Unlock()
	if n != 1 {
		t.Fatalf("%d liveness rows after Retire, want only the dead one", n)
	}
}
