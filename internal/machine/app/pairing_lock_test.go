package app_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/testkit"
)

// afterLock holds the first transaction that takes one of the pairing locks
// open right after it has: the lock is released only by the commit.
type afterLock struct {
	app.Tx
	hold func()
}

func (tx afterLock) LockOwner(o kernel.OwnerID) (int, error) {
	n, err := tx.Tx.LockOwner(o)
	tx.hold()
	return n, err
}

func (tx afterLock) CreatePairing(p *domain.Pairing, now time.Time, max int) error {
	err := tx.Tx.CreatePairing(p, now, max)
	tx.hold()
	return err
}

// holdOnce makes the first call of hold, once armed, announce itself on held
// and wait for release; every other call passes.
type holdOnce struct {
	armed atomic.Bool
	taken atomic.Bool
	held  chan struct{}
	free  chan struct{}
	let   func()
}

func newHoldOnce(t *testing.T) *holdOnce {
	h := &holdOnce{held: make(chan struct{}), free: make(chan struct{})}
	h.let = sync.OnceFunc(func() { close(h.free) })
	t.Cleanup(h.let)
	return h
}

func (h *holdOnce) hold() {
	if h.armed.Load() && h.taken.CompareAndSwap(false, true) {
		close(h.held)
		<-h.free
	}
}

func (h *holdOnce) config(cfg *app.Config) {
	bind := cfg.Bind
	cfg.Bind = func(tx store.Tx) app.Tx { return afterLock{bind(tx), h.hold} }
}

// waitingOnLock counts the sessions of this database that wait for a row lock.
func waitingOnLock(t *testing.T, w *world) int {
	t.Helper()
	var n int
	err := w.sql.db.Read(t.Context(), func(_ context.Context, s store.Snapshot) error {
		return query.Of(s).QueryRow(`SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n)
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// queuedBehind returns once the call that done reports is waiting for the
// lock the held transaction has: it has not finished, and a session waits on
// a lock. A call that finishes first did not wait.
func queuedBehind(t *testing.T, w *world, done <-chan error, what string) {
	t.Helper()
	testkit.Eventually(t, what+" to queue on the lock", testkit.Patience, func() bool {
		select {
		case err := <-done:
			t.Fatalf("%s finished (%v) while the lock was held", what, err)
		default:
		}
		return waitingOnLock(t, w) > 0
	})
}

// The cap on open pairings is counted under a lock: a start that finds the
// table full is refused even when another process is still committing the
// start that filled it. On PG only: SQLite has one writer.
func TestOpenPairingCapHoldsAgainstAnotherProcess(t *testing.T) {
	t.Run("pg", func(t *testing.T) {
		w := pgWorld(t)
		cfg := app.PairingConfig{MaxOpen: 1}
		first := newHoldOnce(t)
		a := w.service("a", func(c *app.Config) { c.Pairing = cfg; first.config(c) })
		b := w.service("b", func(c *app.Config) { c.Pairing = cfg })
		first.armed.Store(true)

		keyA, keyB := newDaemonKey(t), newDaemonKey(t)
		aDone, bDone := make(chan error, 1), make(chan error, 1)
		go func() { _, err := a.StartPairing(t.Context(), keyA.pub, domain.Metadata{}, "ip-a"); aDone <- err }()
		<-first.held
		go func() { _, err := b.StartPairing(t.Context(), keyB.pub, domain.Metadata{}, "ip-b"); bDone <- err }()
		queuedBehind(t, w, bDone, "the second start")

		first.let()
		if err := <-aDone; err != nil {
			t.Fatalf("first start: %v", err)
		}
		if err := <-bDone; !errors.Is(err, app.ErrPairingsFull) {
			t.Fatalf("second start: %v, want ErrPairingsFull", err)
		}
		var open int
		if err := w.sql.db.Read(t.Context(), func(_ context.Context, s store.Snapshot) error {
			return query.Of(s).QueryRow(`SELECT count(*) FROM machine_pairings`).Scan(&open)
		}); err != nil || open != 1 {
			t.Fatalf("%d open pairings (%v), want the cap 1", open, err)
		}
	})
}

// An owner's machine limit is counted under the owner's lock: of two
// finalizes in two processes, the one that takes the lock second sees the
// machine the first created and is refused. On PG only.
func TestMachineLimitHoldsAgainstAnotherProcess(t *testing.T) {
	t.Run("pg", func(t *testing.T) {
		w := pgWorld(t)
		cfg := app.PairingConfig{MaxMachinesPerUser: 1}
		first := newHoldOnce(t)
		a := w.service("a", func(c *app.Config) { c.Pairing = cfg; first.config(c) })
		b := w.service("b", func(c *app.Config) { c.Pairing = cfg })
		setup := w.service("setup", nil)
		keys := []daemonKey{newDaemonKey(t), newDaemonKey(t)}
		ids := make([]domain.PairingID, len(keys))
		for i, k := range keys {
			sp := start(t, setup, k)
			ids[i] = sp.ID
			if err := setup.ApprovePairing(t.Context(), alice, "alice", app.PairRef{Code: string(sp.Code)}, ""); err != nil {
				t.Fatal(err)
			}
		}
		first.armed.Store(true)

		aDone, bDone := make(chan error, 1), make(chan error, 1)
		go func() {
			_, err := a.FinalizePairing(t.Context(), ids[0], keys[0].sign(ids[0], domain.PairActionFinalize))
			aDone <- err
		}()
		<-first.held
		go func() {
			_, err := b.FinalizePairing(t.Context(), ids[1], keys[1].sign(ids[1], domain.PairActionFinalize))
			bDone <- err
		}()
		queuedBehind(t, w, bDone, "the second finalize")

		first.let()
		if err := <-aDone; err != nil {
			t.Fatalf("first finalize: %v", err)
		}
		if err := <-bDone; !errors.Is(err, domain.ErrMachineLimit) {
			t.Fatalf("second finalize: %v, want ErrMachineLimit", err)
		}
		if ms, err := a.ListMachines(t.Context(), alice); err != nil || len(ms) != 1 {
			t.Fatalf("alice has %d machines (%v), want the limit 1", len(ms), err)
		}
	})
}
