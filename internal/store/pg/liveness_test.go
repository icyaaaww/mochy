package pg_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

func acquire(t *testing.T, db store.DB, key string) (kernel.LeaseRef, error) {
	t.Helper()
	_, done := db.Process().Hold(context.Background(), key)
	var ref kernel.LeaseRef
	err := db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
		var err error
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

// TestTwoProcessTakeover: two handles on one database are two processes.
// After A Retires and closes at once, as release does, B takes A's key at
// once and gets a Resync; after A
// crashes (Close without Retire), B gets a Resync when A's row expires and
// takes the key then.
func TestTwoProcessTakeover(t *testing.T) {
	dsn := matrix.PGDatabase(t) + "&liveness_ttl=2s"
	for _, retire := range []bool{true, false} {
		a, b := open(t, dsn), open(t, dsn)
		resync := b.Hints().Subscribe(t.Context(), "none")
		key := "k-" + a.Process().Holder()
		ref, err := acquire(t, a, key)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := acquire(t, b, key); !errors.Is(err, store.ErrLeaseHeld) {
			t.Fatalf("B's Acquire while A lives: %v", err)
		}
		start := time.Now()
		if retire {
			if err := a.Process().Retire(t.Context()); err != nil {
				t.Fatal(err)
			}
			_ = a.Close()
			select {
			case <-resync:
			case <-time.After(time.Second):
				t.Fatal("B got no Resync after A retired")
			}
		} else {
			_ = a.Close()
			// A sends nothing; B sees A's row expire and resyncs itself.
			select {
			case <-resync:
			case <-time.After(3 * time.Second):
				t.Fatal("B got no Resync after A's row expired")
			}
		}
		var got kernel.LeaseRef
		for {
			if got, err = acquire(t, b, key); err == nil {
				break
			}
			if !errors.Is(err, store.ErrLeaseHeld) || time.Since(start) > 4*time.Second {
				t.Fatalf("B's takeover (retire %v): %v after %v", retire, err, time.Since(start))
			}
			time.Sleep(50 * time.Millisecond)
		}
		took := time.Since(start)
		switch {
		case got.Gen != ref.Gen+1:
			t.Fatalf("B's gen = %d, want %d", got.Gen, ref.Gen+1)
		case retire && took > time.Second:
			t.Fatalf("takeover after Retire took %v, want under 1s", took)
		case !retire && took < time.Second:
			t.Fatalf("takeover after a crash took %v, before A's row could expire", took)
		}
		err = b.InTx(t.Context(), func(_ context.Context, tx store.Tx) error { return b.Leases().Check(tx, ref) })
		if !errors.Is(err, store.ErrLeaseLost) {
			t.Fatalf("A's old gen Check = %v, want ErrLeaseLost", err)
		}
	}
}

// TestCloseFlushesRetire: Close sends the Hints still queued. A's sender
// has just sent and sleeps through a long flush interval when A Retires
// and closes at once; B still gets the Resync well within its own renewal
// period (TTL/3 = 15s), so it came by NOTIFY.
func TestCloseFlushesRetire(t *testing.T) {
	dsn := matrix.PGDatabase(t)
	a, b := open(t, dsn+"&hint_flush=10s"), open(t, dsn)
	hints := b.Hints().Subscribe(t.Context(), "warm")
	mustTx(t, a, func(tx store.Tx) error { return a.Hints().Publish(tx, "warm", nil) })
	select {
	case h := <-hints:
		if h.Topic != "warm" {
			t.Fatalf("before Retire: got %+v, want warm", h)
		}
	case <-time.After(time.Second):
		t.Fatal("B got no warm Hint")
	}
	if err := a.Process().Retire(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case h := <-hints:
		if !h.IsResync() {
			t.Fatalf("after Retire: got %+v, want Resync", h)
		}
	case <-time.After(time.Second):
		t.Fatal("B got no Resync after A retired and closed")
	}
}
