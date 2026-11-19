package storetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

var hintCases = []testCase{
	{"HintAfterCommit", withDB(hintAfterCommit)},
	{"HintTooLarge", withDB(hintTooLarge)},
	{"NoAutoHint", withDB(noAutoHint)},
	{"HintResync", withDB(hintResync)},
	{"HintTopicFanout", withDB(hintTopicFanout)},
	{"HintSubscribeClose", withDB(hintSubscribeClose)},
}

// hintTopicFanout (old TestSharedListenerFanoutIsolationAndReconnect): two
// subscribers of one topic both get its Hint; one of another topic does not.
func hintTopicFanout(t *testing.T, db store.DB) {
	a, b := uniq("fa"), uniq("fb")
	ch1, ch2, other := subscribe(t, db, a), subscribe(t, db, a), subscribe(t, db, b)
	publish(t, db, a, "x")
	for i, ch := range []<-chan store.Hint{ch1, ch2} {
		if _, ok := recvHint(ch, a, "x", wait); !ok {
			t.Fatalf("subscriber %d missed the Hint", i+1)
		}
	}
	if hasHint(AwaitMarker(t, db, other, b), a, "x") {
		t.Fatal("a subscriber of another topic got the Hint")
	}
}

// hintSubscribeClose (old TestSharedListenerFanoutIsolationAndReconnect and
// TestSlowConsumerDisconnectAndPayloadLimit): a subscription closes when its
// ctx ends, at once when it is already done, and the others go on.
func hintSubscribeClose(t *testing.T, db store.DB) {
	topic := uniq("sc")
	done, cancel := context.WithCancel(testCtx(t))
	cancel()
	if !closes(db.Hints().Subscribe(done, topic)) {
		t.Fatal("subscription with a done ctx did not close")
	}
	ctx, stop := context.WithCancel(testCtx(t))
	ch := db.Hints().Subscribe(ctx, topic)
	kept := subscribe(t, db, topic)
	stop()
	if !closes(ch) {
		t.Fatal("subscription did not close when its ctx ended")
	}
	AwaitMarker(t, db, kept, topic)
}

// closes drains ch and reports whether it closes within wait.
func closes(ch <-chan store.Hint) bool {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return true
			}
		case <-timer.C:
			return false
		}
	}
}

// hintAfterCommit: no Hint before commit, one after, never after rollback.
func hintAfterCommit(t *testing.T, db store.DB) {
	topic := uniq("hac")
	ch := subscribe(t, db, topic)
	registered, commit, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	ctx := testCtx(t)
	go func() {
		done <- db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			err := db.Hints().Publish(tx, topic, []byte("committed"))
			close(registered)
			<-commit
			return err
		})
	}()
	<-registered
	if _, ok := recvHint(ch, topic, "committed", 300*time.Millisecond); ok {
		t.Fatal("Hint delivered before commit")
	}
	close(commit)
	if err := <-done; err != nil {
		t.Fatalf("InTx: %v", err)
	}
	if _, ok := recvHint(ch, topic, "committed", wait); !ok {
		t.Fatal("Hint not delivered after commit")
	}
	_ = db.InTx(testCtx(t), func(_ context.Context, tx store.Tx) error {
		if err := db.Hints().Publish(tx, topic, []byte("rolled-back")); err != nil {
			return err
		}
		return errBoom
	})
	if hasHint(AwaitMarker(t, db, ch, topic), topic, "rolled-back") {
		t.Fatal("rolled-back Hint delivered")
	}
}

// hintTooLarge: a payload over MaxHintBytes is refused.
func hintTooLarge(t *testing.T, db store.DB) {
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		if err := db.Hints().Publish(tx, "big", make([]byte, store.MaxHintBytes+1)); !errors.Is(err, store.ErrHintTooLarge) {
			t.Errorf("oversized: err = %v, want ErrHintTooLarge", err)
		}
		return db.Hints().Publish(tx, "big", make([]byte, store.MaxHintBytes))
	})
}

// noAutoHint: a commit that only creates and appends sends no
// Hint; only the owner's Publish wakes anyone (D-r1-2). The old automatic
// topics are spelled out: the store no longer names them.
func noAutoHint(t *testing.T, db store.DB) {
	marker := uniq("na")
	ch := subscribe(t, db, "log:"+logTable, "facts", marker)
	key := uniq("s")
	create(t, db, key, "", 0)
	if err := appendTx(t, db, key, 0, nil, 1); err != nil {
		t.Fatal(err)
	}
	for _, h := range AwaitMarker(t, db, ch, marker) {
		if h.Topic != marker {
			t.Errorf("automatic Hint %q %q", h.Topic, h.Payload)
		}
	}
}

// hintResync: after the listening connection is killed, subscribers get a
// Resync and later Hints still arrive. The listener is found as the
// backend of this database whose last statement was a LISTEN.
func hintResync(t *testing.T, db store.DB) {
	skipUnless(t, db, store.EnginePG, "the SQLite bus is in-process and has no connection to lose")
	topic := uniq("rs")
	ch := subscribe(t, db, topic)
	mustRead(t, db, func(q store.Snapshot) error {
		rows, err := query.Of(q).Query(`SELECT pg_terminate_backend(pid) FROM pg_stat_activity
			WHERE datname = current_database() AND pid <> pg_backend_pid() AND query ILIKE 'LISTEN%'`)
		if err != nil {
			return err
		}
		defer rows.Close()
		n := 0
		for rows.Next() {
			n++
		}
		if n == 0 {
			t.Error("no LISTEN connection found to terminate")
		}
		return rows.Err()
	})
	if _, ok := recvHint(ch, store.ResyncTopic, "", wait); !ok {
		t.Fatal("no Resync after the subscription connection was lost")
	}
	AwaitMarker(t, db, ch, topic)
}
