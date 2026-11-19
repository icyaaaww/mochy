package storetest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/app"
)

// LockWaits tells a test when a write Tx it started is blocked on a lock
// another Tx holds, so the test releases the holder only once the waiter
// is really waiting, instead of sleeping and hoping it got there. Only Txs
// run under a ctx from Watch count; a lease renewal or a batcher blocked
// at the same time does not.
//
// On PG a watched Tx is waiting while its backend's pg_stat_activity row
// shows wait_event_type 'Lock' (a row, tuple, relation or advisory lock).
// On SQLite one process writes on its single connection under BEGIN
// IMMEDIATE, so a write Tx waits only to begin: a watched Tx is waiting
// from when it asks to begin until it has begun.
//
//	var lw storetest.LockWaits
//	matrix.Run(t, migs, func(t *testing.T, db store.DB) {
//		// the holder Tx locks the run row and waits for release
//		go holdRunRow(db, release)
//		go func() { ended <- svc.EndRun(lw.Watch(ctx), plan) }()
//		lw.Await(t, 1) // EndRun is blocked on the holder's lock
//		close(release)
//		if err := <-ended; err != nil { t.Fatal(err) }
//	}, matrix.Wrap(lw.Wrap))
type LockWaits struct {
	mu  sync.Mutex
	txs map[*waiter]struct{}
}

// waiter is one watched write Tx in flight: on PG from BEGIN, with its
// backend pid, until COMMIT or ROLLBACK; on SQLite while it waits to begin.
type waiter struct {
	engine app.Engine
	pid    int64
}

// watchKey marks a ctx Watch returned; the LockWaits in it tells two apart.
type watchKey struct{ w *LockWaits }

// pgLockWaiters lists the backends waiting on a heavyweight lock.
const pgLockWaiters = `SELECT pid FROM pg_stat_activity WHERE wait_event_type = 'Lock'`

// Wrap is the engine wrapper, for matrix.Wrap or a provider's OpenWrapped.
func (w *LockWaits) Wrap(e app.Engine) app.Engine { return lockEngine{e, w} }

// Watch returns ctx marked so the write Txs run under it count.
func (w *LockWaits) Watch(ctx context.Context) context.Context {
	return context.WithValue(ctx, watchKey{w}, true)
}

// Await waits until at least n watched Txs are waiting on a lock and
// fails t after 10s. Call it from the test goroutine.
func (w *LockWaits) Await(t testing.TB, n int) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for {
		got, err := w.waiting(t.Context())
		if err != nil {
			t.Fatalf("LockWaits: %v", err)
		}
		if got >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("LockWaits: %d watched Txs waiting on a lock after %v, want %d", got, wait, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Waiting reports how many watched Txs are waiting on a lock now.
func (w *LockWaits) Waiting(t testing.TB) int {
	t.Helper()
	n, err := w.waiting(t.Context())
	if err != nil {
		t.Fatalf("LockWaits: %v", err)
	}
	return n
}

func (w *LockWaits) waiting(ctx context.Context) (int, error) {
	w.mu.Lock()
	var pg app.Engine
	pids, n := map[int64]bool{}, 0
	for x := range w.txs {
		if x.engine.Engine() != store.EnginePG {
			n++
			continue
		}
		pg, pids[x.pid] = x.engine, true
	}
	w.mu.Unlock()
	if pg == nil {
		return n, nil
	}
	blocked, err := lockWaiters(ctx, pg)
	for _, pid := range blocked {
		if pids[pid] {
			n++
		}
	}
	return n, err
}

// lockWaiters reads pgLockWaiters in a Tx of its own: pg_stat_activity is
// a snapshot taken once per Tx.
func lockWaiters(ctx context.Context, e app.Engine) (pids []int64, err error) {
	tx, err := e.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, tx.Rollback()) }()
	rows, err := tx.Query(pgLockWaiters)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var pid int64
		if err := rows.Scan(&pid); err != nil {
			return nil, err
		}
		pids = append(pids, pid)
	}
	return pids, rows.Err()
}

func (w *LockWaits) add(x *waiter) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.txs == nil {
		w.txs = map[*waiter]struct{}{}
	}
	w.txs[x] = struct{}{}
}

func (w *LockWaits) remove(x *waiter) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.txs, x)
}

type lockEngine struct {
	inner app.Engine
	w     *LockWaits
}

func (e lockEngine) BeginRead(ctx context.Context) (app.EngineTx, error) {
	return e.inner.BeginRead(ctx)
}
func (e lockEngine) Engine() store.Engine { return e.inner.Engine() }
func (e lockEngine) Close() error         { return e.inner.Close() }

func (e lockEngine) Begin(ctx context.Context) (app.EngineTx, error) {
	if ctx.Value(watchKey{e.w}) == nil {
		return e.inner.Begin(ctx)
	}
	x := &waiter{engine: e.inner}
	if e.inner.Engine() != store.EnginePG {
		e.w.add(x)
		defer e.w.remove(x)
		return e.inner.Begin(ctx)
	}
	tx, err := e.inner.Begin(ctx)
	if err != nil {
		return nil, err
	}
	if err := tx.QueryRow("SELECT pg_backend_pid()").Scan(&x.pid); err != nil {
		return nil, errors.Join(fmt.Errorf("storetest: LockWaits backend pid: %w", err), tx.Rollback())
	}
	e.w.add(x)
	return watchedTx{tx, e.w, x}, nil
}

// watchedTx is a watched PG Tx; it leaves the set when it ends.
type watchedTx struct {
	app.EngineTx
	w *LockWaits
	x *waiter
}

func (t watchedTx) Commit() error {
	defer t.w.remove(t.x)
	return t.EngineTx.Commit()
}

func (t watchedTx) Rollback() error {
	defer t.w.remove(t.x)
	return t.EngineTx.Rollback()
}
