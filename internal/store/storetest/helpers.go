package storetest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

func putKV(q store.Snapshot, k, v string) error {
	_, err := query.Of(q).Exec("INSERT INTO st_kv (k, v, version) VALUES (?, ?, 1)", k, v)
	return err
}

func getKV(q store.Snapshot, k string) (string, error) {
	var v string
	err := query.Of(q).QueryRow("SELECT v FROM st_kv WHERE k = ?", k).Scan(&v)
	return v, err
}

// kvMissing fails unless k is absent.
func kvMissing(t *testing.T, db store.DB, k string) {
	t.Helper()
	mustRead(t, db, func(q store.Snapshot) error {
		if _, err := getKV(q, k); !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("kv %q: err = %v, want ErrNotFound", k, err)
		}
		return nil
	})
}

func kvIs(t *testing.T, db store.DB, k, want string) {
	t.Helper()
	mustRead(t, db, func(q store.Snapshot) error {
		v, err := getKV(q, k)
		if err != nil || v != want {
			return fmt.Errorf("kv %q = %q, %v; want %q", k, v, err, want)
		}
		return nil
	})
}

func events(n int) []store.Event {
	out := make([]store.Event, n)
	for i := range out {
		out[i] = store.Event{Type: "e", Ver: 1, Data: []byte{byte(i + 1)}}
	}
	return out
}

func readRange(t *testing.T, db store.DB, key string, after, upTo kernel.Seq) []store.Record {
	t.Helper()
	var recs []store.Record
	mustRead(t, db, func(q store.Snapshot) error {
		recs = recs[:0]
		for r, err := range db.Logs().Range(q, logTable, key, after, upTo) {
			if err != nil {
				return err
			}
			recs = append(recs, r)
		}
		return nil
	})
	return recs
}

// wantSeqs fails unless recs hold exactly seqs from..to in order; to =
// from-1 means none.
func wantSeqs(t *testing.T, recs []store.Record, from, to kernel.Seq) {
	t.Helper()
	if len(recs) != int(to-from+1) {
		t.Fatalf("got %d records, want seqs %d..%d", len(recs), from, to)
	}
	for i, r := range recs {
		if r.Seq != from+kernel.Seq(i) {
			t.Fatalf("record %d has seq %d, want %d", i, r.Seq, from+kernel.Seq(i))
		}
	}
}

func head(t *testing.T, db store.DB, key string) (kernel.Seq, string, error) {
	t.Helper()
	var h kernel.Seq
	var fk string
	var herr error
	mustRead(t, db, func(q store.Snapshot) error {
		h, fk, herr = db.Logs().Head(q, logTable, key)
		return nil
	})
	return h, fk, herr
}

func create(t *testing.T, db store.DB, key, fenceKey string, n int) {
	t.Helper()
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		_, err := db.Logs().Create(tx, logTable, key, fenceKey, events(n))
		return err
	})
}

// acquire takes key as this process and keeps it Held for the test.
func acquire(t *testing.T, db store.DB, key string, opts ...store.AcquireOption) kernel.LeaseRef {
	t.Helper()
	var ref kernel.LeaseRef
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		var err error
		ref, err = acquireIn(t, db, tx, key, opts...)
		return err
	})
	return ref
}

// appendTx appends in its own Tx, declared Fenced(*fence) when fence is
// set, and returns InTx's error.
func appendTx(t *testing.T, db store.DB, key string, expected kernel.Seq, fence *kernel.LeaseRef, n int) error {
	t.Helper()
	return db.InTx(testCtx(t), func(_ context.Context, tx store.Tx) error {
		return appendIn(db, tx, key, expected, events(n))
	}, fenced(fence)...)
}

// appendIn appends evs to one stream and returns the item's error.
func appendIn(db store.DB, tx store.Tx, key string, expected kernel.Seq, evs []store.Event) error {
	return db.Logs().Append(tx, logTable, []store.AppendItem{{Key: key, ExpectedSeq: expected, Events: evs}})[0].Err
}

// fenced declares *fence, or nothing when fence is nil.
func fenced(fence *kernel.LeaseRef) []store.TxOption {
	if fence == nil {
		return nil
	}
	return []store.TxOption{store.Fenced(*fence)}
}

// Subscribe subscribes to topics on db and returns the channel once it is
// known to be live. Hints.Subscribe may take a moment to attach (a PG
// LISTEN, a bus reconnect), so a Hint published right after it can be
// missed; Subscribe publishes a probe Hint on a topic of its own, in its
// own Tx, until the channel delivers one, so every Hint committed after
// Subscribe returns reaches the channel. It fails t when no probe arrives
// within 10s or ctx ends first, and must be called from the test
// goroutine. The channel closes when ctx ends and may still carry a late
// probe Hint, so a reader filters by topic.
//
//	ch := storetest.Subscribe(t, t.Context(), db, mydomain.PrefTopic)
//	// ... commit the change under test ...
//	for h := range ch {
//		if h.Topic == mydomain.PrefTopic { ...; break }
//	}
func Subscribe(t testing.TB, ctx context.Context, db store.DB, topics ...string) <-chan store.Hint {
	t.Helper()
	probe := uniq("probe")
	ch := db.Hints().Subscribe(ctx, append(topics, probe)...)
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		err := db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			return db.Hints().Publish(tx, probe, []byte("p"))
		})
		if err != nil {
			t.Fatalf("publish the subscription probe: %v", err)
		}
		if _, ok := recvHint(ch, probe, "p", 200*time.Millisecond); ok {
			return ch
		}
	}
	t.Fatalf("subscription to %v never delivered a probe Hint", topics)
	return nil
}

// subscribe is Subscribe bounded by the test's ctx.
func subscribe(t *testing.T, db store.DB, topics ...string) <-chan store.Hint {
	t.Helper()
	return Subscribe(t, testCtx(t), db, topics...)
}

func publish(t *testing.T, db store.DB, topic, payload string) {
	t.Helper()
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		return db.Hints().Publish(tx, topic, []byte(payload))
	})
}

// recvHint waits up to d for a Hint of topic and payload (any payload when
// payload is empty), dropping others. It returns every Hint seen before it.
func recvHint(ch <-chan store.Hint, topic, payload string, d time.Duration) ([]store.Hint, bool) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	var seen []store.Hint
	for {
		select {
		case h, ok := <-ch:
			if !ok {
				return seen, false
			}
			if h.Topic == topic && (payload == "" || bytes.Equal(h.Payload, []byte(payload))) {
				return seen, true
			}
			seen = append(seen, h)
		case <-timer.C:
			return seen, false
		}
	}
}

// AwaitMarker publishes a fresh marker on topic, which ch is subscribed
// to, and returns every Hint that arrived before it: anything committed
// before the call is in it, since a subscription hears Hints in commit
// order. The marker itself is left out.
func AwaitMarker(t *testing.T, db store.DB, ch <-chan store.Hint, topic string) []store.Hint {
	t.Helper()
	marker := uniq("m")
	publish(t, db, topic, marker)
	seen, ok := recvHint(ch, topic, marker, wait)
	if !ok {
		t.Fatalf("marker Hint on %q never arrived", topic)
	}
	return seen
}

func hasHint(hs []store.Hint, topic, payload string) bool {
	for _, h := range hs {
		if h.Topic == topic && string(h.Payload) == payload {
			return true
		}
	}
	return false
}
