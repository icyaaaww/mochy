package app

import (
	"context"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/domain"
)

// TestLeaseLostKeepsTx: Check failing in each way a ref is lost (taken
// over, stolen, released) leaves the Tx writable and committable.
func TestLeaseLostKeepsTx(t *testing.T) {
	tests := []struct {
		name  string
		after func(f *fixture, ref kernel.LeaseRef)
	}{
		{name: "taken over", after: func(f *fixture, ref kernel.LeaseRef) {
			f.leases.set(domain.LeaseState{Key: ref.Key, Holder: "b", Gen: ref.Gen + 1})
		}},
		{name: "released", after: func(f *fixture, ref kernel.LeaseRef) {
			_, _ = f.leases.Release(nil, ref)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, store.EngineSQLite)
			ref := acquireT(t, f, "lease")
			tt.after(f, ref)
			err := f.db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
				if err := f.db.Leases().Check(tx, ref); !errors.Is(err, store.ErrLeaseLost) {
					t.Errorf("Check = %v, want ErrLeaseLost", err)
				}
				return put(tx, "k", "after-lost")
			})
			if v, _ := f.engine.get("k"); err != nil || v != "after-lost" {
				t.Fatalf("InTx = %v, k = %q; want commit", err, v)
			}
		})
	}
}

// acquireT Holds key for the test and Acquires it.
func acquireT(t *testing.T, f *fixture, key string, opts ...store.AcquireOption) kernel.LeaseRef {
	t.Helper()
	_, done := f.db.Process().Hold(context.Background(), key)
	t.Cleanup(done)
	var ref kernel.LeaseRef
	err := f.db.InTx(context.Background(), func(_ context.Context, tx store.Tx) (err error) {
		ref, err = f.db.Leases().Acquire(tx, key, opts...)
		return err
	})
	if err != nil {
		t.Fatalf("Acquire(%s): %v", key, err)
	}
	return ref
}

func TestLeaseSoftResults(t *testing.T) {
	f := newFixture(t, store.EngineSQLite)
	ref := acquireT(t, f, "lease")
	err := f.db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
		l := f.db.Leases()
		if _, err := l.Acquire(tx, "lease"); !errors.Is(err, store.ErrLeaseHeld) {
			t.Errorf("Acquire held = %v", err)
		}
		if err := l.Forget(tx, "lease"); !errors.Is(err, store.ErrLeaseHeld) {
			t.Errorf("Forget held = %v", err)
		}
		if err := l.Check(tx, kernel.LeaseRef{Key: "absent", Gen: 1}); !errors.Is(err, store.ErrLeaseLost) {
			t.Errorf("Check absent = %v", err)
		}
		if err := l.Release(tx, ref); err != nil {
			t.Errorf("Release = %v", err)
		}
		if err := l.Release(tx, ref); !errors.Is(err, store.ErrLeaseLost) {
			t.Errorf("second Release = %v", err)
		}
		return put(tx, "k", "v")
	})
	if _, ok := f.engine.get("k"); err != nil || !ok {
		t.Fatalf("InTx = %v, committed %v", err, ok)
	}
}

// TestAcquireTakesDeadHolders: a live holder blocks Acquire, a dead one
// does not, and Steal ignores liveness.
func TestAcquireTakesDeadHolders(t *testing.T) {
	f := newFixture(t, store.EngineSQLite)
	_ = f.procs.Register(nil, "other", 0)
	f.leases.set(domain.LeaseState{Key: "k", Holder: "other", Gen: 3})
	f.leases.set(domain.LeaseState{Key: "s", Holder: "other", Gen: 5})
	_, done := f.db.Process().Hold(context.Background(), "k")
	defer done()
	err := f.db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
		_, err := f.db.Leases().Acquire(tx, "k")
		return err
	})
	if !errors.Is(err, store.ErrLeaseHeld) {
		t.Fatalf("Acquire of a live holder's key = %v", err)
	}
	if got := acquireT(t, f, "s", store.Steal()); got.Gen != 6 {
		t.Fatalf("Steal gen = %d, want 6", got.Gen)
	}
	f.procs.kill("other")
	if got := acquireT(t, f, "k"); got.Gen != 4 {
		t.Fatalf("Acquire of a dead holder's key: gen %d, want 4", got.Gen)
	}
}

// TestAcquireUnregistered: Acquire needs a Hold of its key first.
func TestAcquireUnregistered(t *testing.T) {
	f := newFixture(t, store.EngineSQLite)
	err := f.db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
		_, err := f.db.Leases().Acquire(tx, "k")
		return err
	})
	if !errors.Is(err, store.ErrUnregistered) {
		t.Fatalf("err = %v, want ErrUnregistered", err)
	}
}
