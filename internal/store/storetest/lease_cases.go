package storetest

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/domain"
	"github.com/mochyai/mochy/internal/store/query"
)

var leaseCases = []testCase{
	{"LeaseLifecycle", withDB(leaseLifecycle)},
	{"AcquireLiveHeld", withDB(acquireLiveHeld)},
	{"AcquireUnregistered", withDB(acquireUnregistered)},
	{"LeaseGetKeys", withDB(leaseGetKeys)},
	{"LeaseForgetHeld", withDB(leaseForgetHeld)},
	{"LeaseForgetIdempotent", withDB(leaseForgetIdempotent)},
	{"FailedAcquireNoLock", withDB(failedAcquireNoLock)},
	{"LeaseContention", withDB(leaseContention)},
	{"LeaseCheckLostKeepsTx", withDB(leaseCheckLostKeepsTx)},
	{"LeaseCheckBatch", withDB(leaseCheckBatch)},
	{"LeaseCheckBatchSkipsLocked", withDB(leaseCheckBatchSkipsLocked)},
}

func leaseInfo(t *testing.T, db store.DB, key string) (store.LeaseInfo, bool) {
	t.Helper()
	var got []store.LeaseInfo
	mustRead(t, db, func(q store.Snapshot) error {
		var err error
		got, err = db.Leases().Get(q, key)
		return err
	})
	if len(got) == 0 {
		return store.LeaseInfo{}, false
	}
	return got[0], true
}

// leaseLifecycle follows the domain Lease as the reference model: Acquire,
// Acquire of a key this process holds, Get, Release twice, Acquire again.
func leaseLifecycle(t *testing.T, db store.DB) {
	key := uniq("lease")
	me := db.Process().Holder()
	model := domain.NewLease(key)
	hold(t, db, key)
	var a kernel.LeaseRef
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		var err error
		a, err = db.Leases().Acquire(tx, key)
		if want, werr := model.Acquire(me, false); err != nil || werr != nil || a != want {
			t.Fatalf("acquire: %+v, %v; model %+v, %v", a, err, want, werr)
		}
		_, err = db.Leases().Acquire(tx, key)
		if _, werr := model.Acquire(me, true); !errors.Is(err, werr) || !errors.Is(err, store.ErrLeaseHeld) {
			t.Fatalf("acquire held: %v; model %v", err, werr)
		}
		return nil
	})
	if info, ok := leaseInfo(t, db, key); !ok || info != (store.LeaseInfo{Holder: me, Ref: a, Live: true}) {
		t.Fatalf("Get = %+v, %v", info, ok)
	}
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		for _, name := range []string{"release", "second release"} {
			if err, want := db.Leases().Release(tx, a), model.Release(a); !errors.Is(err, want) {
				t.Fatalf("%s: err = %v, model %v", name, err, want)
			}
		}
		return nil
	})
	if info, _ := leaseInfo(t, db, key); info != (store.LeaseInfo{Ref: a}) {
		t.Fatalf("Get after release = %+v", info)
	}
	b := acquire(t, db, key)
	if want, _ := model.Acquire(me, false); b != want || b.Gen <= a.Gen {
		t.Fatalf("acquire after release = %+v, model %+v", b, want)
	}
}

// acquireLiveHeld: Acquire of a key another live process holds changes
// nothing and does not disturb the holder's fenced appends (D-int-3).
func acquireLiveHeld(t *testing.T, db store.DB) {
	stream, ref := fencedStream(t, db, true)
	before, _ := leaseInfo(t, db, ref.Key)
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		if _, err := acquireIn(t, db, tx, ref.Key); !errors.Is(err, store.ErrLeaseHeld) {
			t.Errorf("err = %v, want ErrLeaseHeld", err)
		}
		return nil
	})
	if after, _ := leaseInfo(t, db, ref.Key); after != before || !after.Live {
		t.Fatalf("lease changed: %+v -> %+v", before, after)
	}
	if err := appendTx(t, db, stream, 1, &ref, 1); err != nil {
		t.Fatalf("holder's append: %v", err)
	}
}

// acquireUnregistered: Acquire of a key not Held first is ErrUnregistered.
func acquireUnregistered(t *testing.T, db store.DB) {
	key := uniq("lease")
	err := db.InTx(testCtx(t), func(_ context.Context, tx store.Tx) error {
		_, err := db.Leases().Acquire(tx, key)
		return err
	})
	if !errors.Is(err, store.ErrUnregistered) {
		t.Fatalf("err = %v, want ErrUnregistered", err)
	}
	if _, ok := leaseInfo(t, db, key); ok {
		t.Fatal("an unregistered Acquire wrote the key")
	}
}

// leaseGetKeys: of keys with a live holder, a dead holder, released and
// missing, Get returns the first three with Live true, false, false.
func leaseGetKeys(t *testing.T, db store.DB) {
	live, dead, rel, missing := uniq("l"), uniq("d"), uniq("r"), uniq("m")
	liveRef, g := liveKey(t, db, live)
	deadRef := deadKey(t, db, dead)
	r := acquire(t, db, rel)
	mustTx(t, db, func(_ context.Context, tx store.Tx) error { return db.Leases().Release(tx, r) })
	var got []store.LeaseInfo
	mustRead(t, db, func(q store.Snapshot) error {
		var err error
		got, err = db.Leases().Get(q, live, dead, rel, missing)
		return err
	})
	want := map[string]store.LeaseInfo{
		live: {Holder: g.holder, Ref: liveRef, Live: true},
		rel:  {Ref: r},
	}
	if len(got) != 3 {
		t.Fatalf("Get = %+v, want three keys", got)
	}
	for _, info := range got {
		switch info.Ref.Key {
		case dead:
			if info.Ref != deadRef || info.Live || info.Holder == "" {
				t.Errorf("dead key = %+v", info)
			}
		default:
			if info != want[info.Ref.Key] {
				t.Errorf("%s = %+v, want %+v", info.Ref.Key, info, want[info.Ref.Key])
			}
		}
	}
}

// leaseForgetHeld: Forget of a key with a live holder is the soft
// ErrLeaseHeld and leaves the row and the Tx intact.
func leaseForgetHeld(t *testing.T, db store.DB) {
	key, k := uniq("lease"), uniq("kv")
	ref := acquire(t, db, key)
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		if err := db.Leases().Forget(tx, key); !errors.Is(err, store.ErrLeaseHeld) {
			t.Errorf("err = %v, want ErrLeaseHeld", err)
		}
		return putKV(tx, k, "v")
	})
	kvIs(t, db, k, "v")
	if info, ok := leaseInfo(t, db, key); !ok || info.Ref != ref || !info.Live {
		t.Fatalf("lease after held Forget = %+v, %v", info, ok)
	}
}

func forget(t *testing.T, db store.DB, key string) {
	t.Helper()
	mustTx(t, db, func(_ context.Context, tx store.Tx) error { return db.Leases().Forget(tx, key) })
}

// leaseForgetIdempotent: Forget deletes released keys and keys whose
// holder died; a repeat is a no-op, and Get no longer returns them.
func leaseForgetIdempotent(t *testing.T, db store.DB) {
	rel, dead := uniq("r"), uniq("d")
	r := acquire(t, db, rel)
	mustTx(t, db, func(_ context.Context, tx store.Tx) error { return db.Leases().Release(tx, r) })
	deadKey(t, db, dead)
	for _, key := range []string{rel, dead} {
		forget(t, db, key)
		if info, ok := leaseInfo(t, db, key); ok {
			t.Fatalf("%s after Forget: %+v", key, info)
		}
		forget(t, db, key)
	}
}

// failedAcquireNoLock: B's failed Acquire, its Tx still open, blocks
// neither A's fenced append nor A's commit.
func failedAcquireNoLock(t *testing.T, db store.DB) {
	skipUnless(t, db, store.EnginePG, "SQLite's single writer serializes every write Tx by design")
	stream, ref := fencedStream(t, db, true)
	bErr, release, bDone := make(chan error, 1), make(chan struct{}), make(chan struct{})
	ctx := testCtx(t)
	hold(t, db, ref.Key)
	go func() {
		defer close(bDone)
		_ = db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			_, err := db.Leases().Acquire(tx, ref.Key)
			bErr <- err
			<-release
			return nil
		})
	}()
	defer func() { close(release); <-bDone }()
	if err := <-bErr; !errors.Is(err, store.ErrLeaseHeld) {
		t.Fatalf("B's Acquire: err = %v, want ErrLeaseHeld", err)
	}
	start := time.Now()
	mustTxOpts(t, db, []store.TxOption{store.Fenced(ref)}, func(_ context.Context, tx store.Tx) error {
		return appendIn(db, tx, stream, 1, events(1))
	})
	if d := time.Since(start); d > blocked {
		t.Fatalf("A waited %v behind B's failed Acquire", d)
	}
}

// leaseContention: of M concurrent Acquires of a key whose holder died,
// exactly one wins; the rest get ErrLeaseHeld once it commits.
func leaseContention(t *testing.T, db store.DB) {
	key := uniq("lease")
	deadKey(t, db, key)
	hold(t, db, key)
	errs := race(t, 5, func(ctx context.Context) error {
		return db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			_, err := db.Leases().Acquire(tx, key)
			return err
		})
	})
	exactlyOne(t, errs, store.ErrLeaseHeld)
}

// leaseCheckLostKeepsTx: Check of a lost ref is the soft ErrLeaseLost in
// each way a ref is lost; the same Tx still writes and commits (D-int-74).
func leaseCheckLostKeepsTx(t *testing.T, db store.DB) {
	lose := map[string]func(t *testing.T, key string) kernel.LeaseRef{
		"taken over": func(t *testing.T, key string) kernel.LeaseRef {
			ref := deadKey(t, db, key)
			acquire(t, db, key)
			return ref
		},
		"stolen": func(t *testing.T, key string) kernel.LeaseRef {
			ref, _ := liveKey(t, db, key)
			acquire(t, db, key, store.Steal())
			return ref
		},
		"released": func(t *testing.T, key string) kernel.LeaseRef {
			ref := acquire(t, db, key)
			mustTx(t, db, func(_ context.Context, tx store.Tx) error { return db.Leases().Release(tx, ref) })
			return ref
		},
	}
	for name, f := range lose {
		t.Run(name, func(t *testing.T) {
			key, k := uniq("lease"), uniq("kv")
			ref := f(t, key)
			mustTx(t, db, func(_ context.Context, tx store.Tx) error {
				if err := db.Leases().Check(tx, ref); !errors.Is(err, store.ErrLeaseLost) {
					t.Errorf("Check: err = %v, want ErrLeaseLost", err)
				}
				return putKV(tx, k, "after-check")
			})
			kvIs(t, db, k, "after-check")
		})
	}
}

// leaseCheckBatch: the batch read joins the rows it reads to the fence set
// and names no key busy when nothing holds a row; an absent key stays out
// and Check reports it lost.
func leaseCheckBatch(t *testing.T, db store.DB) {
	ref := acquire(t, db, uniq("lease"))
	absent := kernel.LeaseRef{Key: uniq("lease"), Gen: 1}
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		busy, err := db.Leases().CheckBatch(tx, ref, absent)
		if err != nil || len(busy) != 0 {
			t.Errorf("CheckBatch: busy %v, err %v; want none", busy, err)
		}
		if err := db.Leases().Check(tx, ref); err != nil {
			t.Errorf("Check of the row it read: %v", err)
		}
		if err := db.Leases().Check(tx, absent); !errors.Is(err, store.ErrLeaseLost) {
			t.Errorf("Check of the absent key: err = %v, want ErrLeaseLost", err)
		}
		return nil
	})
}

// leaseCheckBatchSkipsLocked: a lease row another transaction holds is
// named busy without waiting, and is read once that transaction ends.
func leaseCheckBatchSkipsLocked(t *testing.T, db store.DB) {
	skipUnless(t, db, store.EnginePG, "SQLite's single writer serializes every write Tx by design")
	ref := acquire(t, db, uniq("lease"))
	held, release := make(chan struct{}), make(chan struct{})
	markHeld := sync.OnceFunc(func() { close(held) })
	let := sync.OnceFunc(func() { close(release) })
	done := make(chan error, 1)
	ctx := testCtx(t)
	go func() {
		done <- db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			// A takeover updates the row; a share lock alone does not
			// conflict with the batch's share read.
			if _, err := query.Of(tx).Exec(`UPDATE store_leases SET gen = gen WHERE key = ?`, ref.Key); err != nil {
				return err
			}
			markHeld()
			<-release
			return nil
		})
	}()
	drained := false
	defer func() {
		let()
		if !drained {
			<-done
		}
	}()
	select {
	case <-held:
	case err := <-done:
		drained = true
		t.Fatalf("holder ended before it held the row: %v", err)
	}
	start := time.Now()
	var busy []string
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		var err error
		busy, err = db.Leases().CheckBatch(tx, ref)
		return err
	})
	if took := time.Since(start); took > blocked {
		t.Fatalf("CheckBatch waited %v on a held row", took)
	}
	if !slices.Equal(busy, []string{ref.Key}) {
		t.Fatalf("busy = %v, want [%s]", busy, ref.Key)
	}
	let()
	drained = true
	if err := <-done; err != nil {
		t.Fatalf("holder: %v", err)
	}
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		busy, err := db.Leases().CheckBatch(tx, ref)
		if err != nil || len(busy) != 0 {
			t.Errorf("after the holder ends: busy %v, err %v; want none", busy, err)
		}
		return nil
	})
}
