package storetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

var wakeCases = []testCase{
	{"ResyncOnExpiry", withTimedDB(resyncOnExpiry)},
	{"ResyncOnOverflow", withDB(resyncOnOverflow)},
	{"RestartTakeover", restartTakeover},
}

// resyncOnExpiry: a process commits a write, dies before it sends the Hint
// and its liveness row expires. A reader that re-reads only on a Hint
// still sees the write within one timer period of the expiry, through the
// Resync this process sends when it sees the row gone.
func resyncOnExpiry(t *testing.T, db store.DB) {
	topic, k := uniq("lost"), uniq("kv")
	ch := subscribe(t, db, topic)
	g := newGhost(t, db)
	expiry := time.Now().Add(LivenessTTL / 2)
	setExpiry(t, db, g.holder, expiry)
	mustTx(t, db, func(_ context.Context, tx store.Tx) error { return putKV(tx, k, "committed") })
	deadline := time.After(time.Until(expiry) + time.Second)
	for {
		select {
		case h := <-ch:
			if !h.IsResync() {
				continue
			}
			if early := time.Until(expiry); early > 100*time.Millisecond {
				t.Fatalf("Resync %v before the row expired", early)
			}
			kvIs(t, db, k, "committed")
			return
		case <-deadline:
			t.Fatal("no Resync within a second of the liveness row's expiry")
		}
	}
}

// resyncOnOverflow: a subscriber that does not read loses Hints once its
// buffer is full, and the last thing it finds is a Resync.
func resyncOnOverflow(t *testing.T, db store.DB) {
	topic := uniq("flood")
	ch := subscribe(t, db, topic)
	const n = 1000
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		for i := range n {
			if err := db.Hints().Publish(tx, topic, []byte{byte(i), byte(i >> 8)}); err != nil {
				return err
			}
		}
		return nil
	})
	var got []store.Hint
	for {
		select {
		case h := <-ch:
			got = append(got, h)
			continue
		case <-time.After(300 * time.Millisecond):
		}
		break
	}
	switch {
	case len(got) == 0 || len(got) >= n:
		t.Fatalf("received %d Hints of %d, want a full buffer", len(got), n)
	case !got[len(got)-1].IsResync():
		t.Fatalf("last of %d Hints is %+v, want a Resync", len(got), got[len(got)-1])
	}
}

// restartTakeover: a process that closes without Retire leaves its keys
// held. Reopening on SQLite (the state-directory lock rules out any other
// live process) takes them over within a second; on PG only once the old
// liveness row expires.
func restartTakeover(t *testing.T, open Open) {
	db := open(t, LivenessTTL)
	key := uniq("restart")
	// Still Held at Close, so no reconciliation lets the key go first.
	_, done := db.Process().Hold(context.Background(), key)
	t.Cleanup(done)
	var ref kernel.LeaseRef
	mustTx(t, db, func(_ context.Context, tx store.Tx) (err error) {
		ref, err = db.Leases().Acquire(tx, key)
		return err
	})
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open(t, LivenessTTL)
	start := time.Now()
	limit := time.Second
	if db.Engine() == store.EnginePG {
		limit = LivenessTTL + renewal
	}
	for {
		got, err := tryAcquire(t, db, key)
		if err == nil {
			took := time.Since(start)
			switch {
			case got.Gen != ref.Gen+1:
				t.Fatalf("gen after the restart = %d, want %d", got.Gen, ref.Gen+1)
			case db.Engine() == store.EnginePG && took < LivenessTTL/3:
				t.Fatalf("PG took over after %v, before the old row could expire", took)
			}
			return
		}
		if !errors.Is(err, store.ErrLeaseHeld) || time.Since(start) > limit {
			t.Fatalf("Acquire after the restart: %v after %v (limit %v)", err, time.Since(start), limit)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// tryAcquire Holds key for the rest of t and Acquires it in its own Tx.
func tryAcquire(t *testing.T, db store.DB, key string) (ref kernel.LeaseRef, err error) {
	_, done := db.Process().Hold(context.Background(), key)
	err = db.InTx(testCtx(t), func(_ context.Context, tx store.Tx) error {
		ref, err = db.Leases().Acquire(tx, key)
		return err
	})
	if err != nil {
		done()
	} else {
		t.Cleanup(done)
	}
	return ref, err
}
