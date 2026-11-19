package storetest

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

var txCases = []testCase{
	{"TxRollback", withDB(txRollback)},
	{"TxOnCommit", withDB(txOnCommit)},
	{"TxDone", withDB(txDone)},
	{"TxNested", withDB(txNested)},
	{"TxAbortedParity", withDB(txAbortedParity)},
	{"SoftResultsKeepTx", withDB(softResultsKeepTx)},
	{"RetryableClassified", withDB(retryableClassified)},
	{"RejectedNotRedone", withDB(rejectedNotRedone)},
	{"LongTxBound", withDB(longTxBound)},
	{"LongReadBound", withTimedDB(longReadBound)},
	{"VersionCAS", withDB(versionCAS)},
	{"ReadSnapshotStable", withDB(readSnapshotStable)},
	{"CancelledReadsKeepCommitsVisible", withDB(cancelledReadsKeepCommitsVisible)},
}

var errBoom = errors.New("storetest: boom")

// txRollback: after fn errors, panics or its ctx is cancelled, no write,
// Hint, lease or OnCommit callback survives.
func txRollback(t *testing.T, db store.DB) {
	ends := map[string]func(cancel context.CancelFunc) error{
		"error":  func(context.CancelFunc) error { return errBoom },
		"panic":  func(context.CancelFunc) error { panic(errBoom) },
		"cancel": func(cancel context.CancelFunc) error { cancel(); return nil },
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			topic := uniq("rb")
			ch := subscribe(t, db, topic)
			key, lease := uniq("kv"), uniq("lease")
			hold(t, db, lease)
			var ran bool
			ctx, cancel := context.WithCancel(testCtx(t))
			defer cancel()
			err := runRecovered(func() error {
				return db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
					if err := writeAll(db, tx, key, lease, topic); err != nil {
						return err
					}
					tx.OnCommit(func() { ran = true })
					return end(cancel)
				})
			})
			if err == nil {
				t.Fatal("InTx returned nil after a failed fn")
			}
			kvMissing(t, db, key)
			if _, _, err := head(t, db, key); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("stream survived rollback: %v", err)
			}
			mustRead(t, db, func(q store.Snapshot) error {
				if got, err := db.Leases().Get(q, lease); err != nil || len(got) != 0 {
					t.Errorf("lease survived rollback: %v, %v", got, err)
				}
				return nil
			})
			if hasHint(AwaitMarker(t, db, ch, topic), topic, "x") {
				t.Fatal("rolled-back Hint delivered")
			}
			if ran {
				t.Fatal("OnCommit ran after rollback")
			}
		})
	}
}

func writeAll(db store.DB, tx store.Tx, key, lease, topic string) error {
	if err := putKV(tx, key, "v"); err != nil {
		return err
	}
	if _, err := db.Logs().Create(tx, logTable, key, "", events(1)); err != nil {
		return err
	}
	if _, err := db.Leases().Acquire(tx, lease); err != nil {
		return err
	}
	return db.Hints().Publish(tx, topic, []byte("x"))
}

// runRecovered turns a panic escaping InTx into an error: the contract
// fixes the rollback, not whether InTx re-panics.
func runRecovered(f func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errBoom
		}
	}()
	return f()
}

// txOnCommit: callbacks run once each, in order, after commit only.
func txOnCommit(t *testing.T, db store.DB) {
	var got []int
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		for i := range 3 {
			tx.OnCommit(func() { got = append(got, i) })
		}
		if len(got) != 0 {
			t.Error("OnCommit ran before commit")
		}
		return putKV(tx, uniq("kv"), "v")
	})
	if len(got) != 3 || got[0] != 0 || got[1] != 1 || got[2] != 2 {
		t.Fatalf("OnCommit order = %v, want [0 1 2]", got)
	}
	ran := false
	_ = db.InTx(testCtx(t), func(_ context.Context, tx store.Tx) error {
		tx.OnCommit(func() { ran = true })
		return errBoom
	})
	if ran {
		t.Fatal("OnCommit ran after rollback")
	}
}

// txDone: Done closes once the run of fn has ended, after its OnCommit
// callbacks when it committed, and stays open while fn runs even after
// its ctx was cancelled, since that run's COMMIT has not been decided.
func txDone(t *testing.T, db store.DB) {
	closed := func(tx store.Tx) bool {
		select {
		case <-tx.Done():
			return true
		default:
			return false
		}
	}
	var committed store.Tx
	var openAtCommit bool
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		committed = tx
		tx.OnCommit(func() { openAtCommit = !closed(tx) })
		return putKV(tx, uniq("kv"), "v")
	})
	if !openAtCommit || !closed(committed) {
		t.Fatalf("committed Tx: open in OnCommit %v, closed after InTx %v", openAtCommit, closed(committed))
	}
	ctx, cancel := context.WithCancel(testCtx(t))
	defer cancel()
	var rolled store.Tx
	var openAfterCancel bool
	_ = db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		rolled = tx
		cancel()
		openAfterCancel = !closed(tx)
		return ctx.Err()
	})
	if !openAfterCancel || !closed(rolled) {
		t.Fatalf("cancelled Tx: open while fn ran %v, closed after InTx %v", openAfterCancel, closed(rolled))
	}
}

// txNested: the marked ctx makes InTx and Read return ErrNestedTx at once.
func txNested(t *testing.T, db store.DB) {
	mustTx(t, db, func(ctx context.Context, tx store.Tx) error {
		start := time.Now()
		inner := db.InTx(ctx, func(context.Context, store.Tx) error { return nil })
		read := db.Read(ctx, func(context.Context, store.Snapshot) error { return nil })
		if !errors.Is(inner, store.ErrNestedTx) || !errors.Is(read, store.ErrNestedTx) {
			t.Errorf("nested InTx = %v, Read = %v; want ErrNestedTx", inner, read)
		}
		if d := time.Since(start); d > time.Second {
			t.Errorf("nested calls waited %v", d)
		}
		return putKV(tx, uniq("kv"), "v")
	})
}

// txAbortedParity: after a unique violation the next statement returns
// ErrTxAborted and the commit fails, on both engines.
func txAbortedParity(t *testing.T, db store.DB) {
	k, k2 := uniq("kv"), uniq("kv")
	mustTx(t, db, func(_ context.Context, tx store.Tx) error { return putKV(tx, k, "v") })
	err := db.InTx(testCtx(t), func(_ context.Context, tx store.Tx) error {
		if err := putKV(tx, k, "dup"); err == nil {
			t.Error("duplicate insert succeeded")
		}
		if err := putKV(tx, k2, "v"); !errors.Is(err, store.ErrTxAborted) {
			t.Errorf("statement after error: err = %v, want ErrTxAborted", err)
		}
		return nil
	})
	if !errors.Is(err, store.ErrTxAborted) {
		t.Fatalf("InTx = %v, want ErrTxAborted", err)
	}
	kvMissing(t, db, k2)
	kvIs(t, db, k, "v")
}

// softResultsKeepTx: soft results leave the Tx writable and committable.
func softResultsKeepTx(t *testing.T, db store.DB) {
	lease, stream, k := uniq("lease"), uniq("s"), uniq("kv")
	acquire(t, db, lease)
	create(t, db, stream, "", 1)
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		soft := map[string]error{}
		_, soft["ErrLeaseHeld"] = db.Leases().Acquire(tx, lease)
		soft["ErrLeaseHeld/Forget"] = db.Leases().Forget(tx, lease)
		r, err := query.Of(tx).Exec("UPDATE st_kv SET version = version + 1 WHERE k = ? AND version = ?", uniq("none"), 1)
		if err != nil {
			return err
		}
		soft["ErrVersionConflict"] = query.ExpectOne(r)
		_, soft["ErrStreamExists"] = db.Logs().Create(tx, logTable, stream, "", events(1))
		_, soft["ErrNotFound/Row"] = getKV(tx, uniq("none"))
		res := db.Logs().Append(tx, logTable, []store.AppendItem{{Key: stream, ExpectedSeq: 7, Events: events(1)}})
		soft["ErrSeqConflict/Batch"] = res[0].Err
		want := map[string]error{
			"ErrLeaseHeld": store.ErrLeaseHeld, "ErrLeaseHeld/Forget": store.ErrLeaseHeld,
			"ErrVersionConflict": store.ErrVersionConflict, "ErrStreamExists": store.ErrStreamExists,
			"ErrNotFound/Row":      store.ErrNotFound,
			"ErrSeqConflict/Batch": store.ErrSeqConflict,
		}
		for name, err := range soft {
			if !errors.Is(err, want[name]) {
				t.Errorf("%s: err = %v", name, err)
			}
		}
		return putKV(tx, k, "after-soft")
	})
	kvIs(t, db, k, "after-soft")
}

// retryableClassified: a lock timeout and a deadlock on PG are failures
// known not to have committed, so InTx redoes fn and commits; OnCommit
// runs once. SQLite BUSY needs a second process (provider test).
func retryableClassified(t *testing.T, db store.DB) {
	a, b := uniq("kv"), uniq("kv")
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		if err := putKV(tx, a, "v"); err != nil {
			return err
		}
		return putKV(tx, b, "v")
	})
	skipUnless(t, db, store.EnginePG, "SQLite BUSY needs a second process, which the state-directory lock forbids; the provider tests it")
	t.Run("lock_timeout", func(t *testing.T) {
		release := holdRow(t, db, a)
		runs, commits := 0, 0
		err := db.InTx(testCtx(t), func(_ context.Context, tx store.Tx) error {
			if runs++; runs == 2 {
				if err := release(); err != nil {
					return err
				}
			}
			tx.OnCommit(func() { commits++ })
			if _, err := query.Of(tx).Exec("SET LOCAL lock_timeout = '100ms'"); err != nil {
				return err
			}
			_, err := query.Of(tx).Exec("UPDATE st_kv SET v = 'x' WHERE k = ?", a)
			return err
		})
		if err != nil || runs != 2 || commits != 1 {
			t.Fatalf("lock timeout: err %v, runs %d, commits %d; want nil, 2, 1", err, runs, commits)
		}
	})
	t.Run("deadlock", func(t *testing.T) {
		var wg, firstLocked sync.WaitGroup
		errs, runs := make([]error, 2), make([]int, 2)
		order := [2][2]string{{a, b}, {b, a}}
		firstLocked.Add(2)
		ctx := testCtx(t)
		for i := range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[i] = db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
					runs[i]++
					_, err := query.Of(tx).Exec("UPDATE st_kv SET v = 'd' WHERE k = ?", order[i][0])
					if runs[i] == 1 {
						firstLocked.Done()
						firstLocked.Wait()
					}
					if err != nil {
						return err
					}
					_, err = query.Of(tx).Exec("UPDATE st_kv SET v = 'd' WHERE k = ?", order[i][1])
					return err
				})
			}()
		}
		wg.Wait()
		if errs[0] != nil || errs[1] != nil || runs[0]+runs[1] != 3 {
			t.Fatalf("deadlock: errs %v, runs %v; want both committed, one redone", errs, runs)
		}
	})
	t.Run("connection_lost", func(t *testing.T) {
		c := uniq("kv")
		runs, commits := 0, 0
		err := db.InTx(testCtx(t), func(_ context.Context, tx store.Tx) error {
			runs++
			tx.OnCommit(func() { commits++ })
			if err := putKV(tx, c, "reconnected"); err != nil {
				return err
			}
			if runs == 1 {
				var pid int64
				if err := query.Of(tx).QueryRow("SELECT pg_backend_pid()").Scan(&pid); err != nil {
					return err
				}
				mustRead(t, db, func(s store.Snapshot) error {
					var ok bool
					return query.Of(s).QueryRow("SELECT pg_terminate_backend(?)", pid).Scan(&ok)
				})
				_, err := getKV(tx, c)
				return err
			}
			return nil
		})
		if err != nil || runs != 2 || commits != 1 {
			t.Fatalf("connection lost: err %v, runs %d, commits %d; want nil, 2, 1", err, runs, commits)
		}
		kvIs(t, db, c, "reconnected")
	})
}

// Hold the row until the contender's first timeout. Report the holder's
// commit result before the contender retries against the released row.
func holdRow(t *testing.T, db store.DB, k string) func() error {
	t.Helper()
	locked, release := make(chan struct{}), make(chan struct{})
	signalLocked := sync.OnceFunc(func() { close(locked) })
	result := make(chan error, 1)
	ctx := testCtx(t)
	go func() {
		result <- db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			if _, err := query.Of(tx).Exec("UPDATE st_kv SET v = 'held' WHERE k = ?", k); err != nil {
				return err
			}
			signalLocked()
			<-release
			return nil
		})
	}()
	select {
	case <-locked:
	case err := <-result:
		t.Fatalf("lock holder: %v", err)
	}
	finish := sync.OnceValue(func() error { close(release); return <-result })
	t.Cleanup(func() {
		if err := finish(); err != nil {
			t.Errorf("release row lock: %v", err)
		}
	})
	return finish
}

// longTxBound: every Tx has a deadline; past it the Tx is aborted, later
// calls return ErrTxAborted and other writers move on.
func longTxBound(t *testing.T, db store.DB) {
	mustTx(t, db, func(ctx context.Context, tx store.Tx) error {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("Tx ctx has no deadline without a caller deadline")
		}
		return nil
	})
	k := uniq("kv")
	ctx, cancel := context.WithTimeout(testCtx(t), 300*time.Millisecond)
	defer cancel()
	err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := putKV(tx, k, "v"); err != nil {
			return err
		}
		<-ctx.Done()
		time.Sleep(100 * time.Millisecond)
		if _, err := query.Of(tx).Exec("UPDATE st_kv SET v = 'late' WHERE k = ?", k); !errors.Is(err, store.ErrTxAborted) {
			t.Errorf("statement after deadline: err = %v, want ErrTxAborted", err)
		}
		return nil
	})
	if err == nil {
		t.Fatal("InTx past its deadline returned nil")
	}
	kvMissing(t, db, k)
	k2 := uniq("kv")
	mustTx(t, db, func(_ context.Context, tx store.Tx) error { return putKV(tx, k2, "v") })
	kvIs(t, db, k2, "v")
}

// longReadBound: a Read with no deadline of its own gets the Tx deadline
// (LivenessTTL/4); a read held past it is aborted, Read returns the error
// and the next Read runs.
func longReadBound(t *testing.T, db store.DB) {
	k := uniq("kv")
	mustTx(t, db, func(_ context.Context, tx store.Tx) error { return putKV(tx, k, "v") })
	start := time.Now()
	err := db.Read(t.Context(), func(ctx context.Context, sn store.Snapshot) error {
		d, ok := ctx.Deadline()
		if !ok || d.After(start.Add(LivenessTTL/4+time.Second)) {
			t.Errorf("Read deadline %v (set %v), want within LivenessTTL/4", d, ok)
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
			t.Fatal("Read held past its deadline was not ended")
		}
		_, err := getKV(sn, k)
		if !errors.Is(err, store.ErrTxAborted) {
			t.Errorf("statement after deadline: err = %v, want ErrTxAborted", err)
		}
		return err
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Read past its deadline = %v, want DeadlineExceeded", err)
	}
	kvIs(t, db, k, "v")
}

// versionCAS: two writers with the same version, exactly one wins.
func versionCAS(t *testing.T, db store.DB) {
	k := uniq("kv")
	mustTx(t, db, func(_ context.Context, tx store.Tx) error { return putKV(tx, k, "v0") })
	var wg sync.WaitGroup
	errs := make([]error, 2)
	ctx := testCtx(t)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
				r, err := query.Of(tx).Exec("UPDATE st_kv SET v = ?, version = version + 1 WHERE k = ? AND version = ?", "w", k, 1)
				if err != nil {
					return err
				}
				return query.ExpectOne(r)
			})
		}()
	}
	wg.Wait()
	ok, conflict := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, store.ErrVersionConflict):
			conflict++
		default:
			t.Fatalf("unexpected err %v", err)
		}
	}
	if ok != 1 || conflict != 1 {
		t.Fatalf("ok=%d conflict=%d, want 1 and 1", ok, conflict)
	}
}

// readSnapshotStable: a write committed between two queries of one Read is
// not seen.
func readSnapshotStable(t *testing.T, db store.DB) {
	mustTx(t, db, func(_ context.Context, tx store.Tx) error { return putKV(tx, uniq("kv"), "v") })
	count := func(q store.Snapshot) int64 {
		var n int64
		if err := query.Of(q).QueryRow("SELECT count(*) FROM st_kv").Scan(&n); err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}
	mustRead(t, db, func(q store.Snapshot) error {
		first := count(q)
		mustTx(t, db, func(_ context.Context, tx store.Tx) error { return putKV(tx, uniq("kv"), "v") })
		if second := count(q); second != first {
			t.Errorf("snapshot moved: %d then %d", first, second)
		}
		return nil
	})
}
