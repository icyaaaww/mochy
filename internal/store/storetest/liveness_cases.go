package storetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// LivenessTTL is the shortened TTL for contracts that exercise timers
// (DSN liveness_ttl): the timer cases wait for one renewal, TTL/3.
const LivenessTTL = 6 * time.Second

// renewal is one renewal period plus slack.
const renewal = LivenessTTL/3 + time.Second

var livenessCases = []testCase{
	{"LivenessClockRealtime", withDB(livenessClockRealtime)},
	{"TakeoverAfterExpiry", withDB(takeoverAfterExpiry)},
	{"ExpiredHolderStillWrites", withDB(expiredHolderStillWrites)},
	{"ProcessExpiryFreesAll", withDB(processExpiryFreesAll)},
	{"ForeignLeasesDoNotStarve", withDB(foreignLeasesDoNotStarve)},
	{"AcquireOwnRowExpired", withDB(acquireOwnRowExpired)},
	{"ReconcileLeaked", withTimedDB(reconcileLeaked)},
	{"ReconcileKeepsHeld", withTimedDB(reconcileKeepsHeld)},
	{"SelfStopOwnRowExpired", withTimedDB(selfStopOwnRowExpired)},
	{"RetireMarksDead", withDB(retireMarksDead)},
	{"StartedAloneOnEmptyStorage", withDB(startedAloneOnEmptyStorage)},
	{"StartedBesideLivePeer", startedBesideLivePeer},
}

// livenessClockRealtime: inside one long Tx, a holder's liveness follows
// the realtime clock, not the Tx start time. The Tx polls until the row
// reads expired instead of sleeping a fixed time, so it lasts about
// livenessAhead and keeps a second of margin to the 1.5s Tx deadline; a
// provider judging by the Tx start time never reads it expired, and the
// poll fails at that deadline.
func livenessClockRealtime(t *testing.T, db store.DB) {
	const livenessAhead = 500 * time.Millisecond
	g := newGhost(t, db)
	key := uniq("lease")
	g.take(t, key)
	setExpiry(t, db, g.holder, time.Now().Add(livenessAhead))
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		if got, err := db.Leases().Get(tx, key); err != nil || len(got) != 1 || !got[0].Live {
			t.Errorf("fresh Get = %+v, %v", got, err)
		}
		for {
			got, err := db.Leases().Get(tx, key)
			if err != nil || len(got) != 1 {
				t.Errorf("Get past expiry in the same Tx = %+v, %v", got, err)
				break
			}
			if !got[0].Live {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		holders, _, err := db.Process().Live(tx)
		for _, h := range holders {
			if h == g.holder {
				t.Errorf("Live past expiry in the same Tx lists %s", h)
			}
		}
		return err
	})
}

// takeoverAfterExpiry: while A lives B's Acquire is ErrLeaseHeld and A
// writes; once A's liveness row expires B takes over and A's old gen is
// refused.
func takeoverAfterExpiry(t *testing.T, db store.DB) {
	stream, fk := uniq("s"), uniq("fk")
	create(t, db, stream, fk, 1)
	ref, g := liveKey(t, db, fk)
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		if _, err := acquireIn(t, db, tx, ref.Key); !errors.Is(err, store.ErrLeaseHeld) {
			t.Errorf("Acquire while A lives: err = %v", err)
		}
		return nil
	})
	if err := appendTx(t, db, stream, 1, &ref, 1); err != nil {
		t.Fatalf("A's append while alive: %v", err)
	}
	g.die(t)
	b := acquire(t, db, ref.Key)
	if b.Gen != ref.Gen+1 {
		t.Fatalf("B's gen = %d, want %d", b.Gen, ref.Gen+1)
	}
	if err := appendTx(t, db, stream, 2, &ref, 1); !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("A's append after the takeover: err = %v, want ErrLeaseLost", err)
	}
}

// expiredHolderStillWrites: A's liveness row expired but nobody took over,
// so A is still the only writer and its fenced append succeeds.
func expiredHolderStillWrites(t *testing.T, db store.DB) {
	stream, ref := fencedStream(t, db, false)
	if err := appendTx(t, db, stream, 1, &ref, 2); err != nil {
		t.Fatalf("append of an expired holder: %v", err)
	}
	wantSeqs(t, readRange(t, db, stream, 0, 0), 1, 3)
}

// processExpiryFreesAll: when a process's row expires every key it holds
// can be taken at once; before that none can.
func processExpiryFreesAll(t *testing.T, db store.DB) {
	g := newGhost(t, db)
	keys := []string{uniq("k"), uniq("k"), uniq("k")}
	for _, k := range keys {
		g.take(t, k)
		hold(t, db, k)
	}
	try := func() (n int) {
		mustTx(t, db, func(_ context.Context, tx store.Tx) error {
			n = 0
			for _, k := range keys {
				if _, err := db.Leases().Acquire(tx, k); err == nil {
					n++
				} else if !errors.Is(err, store.ErrLeaseHeld) {
					return err
				}
			}
			return nil
		})
		return n
	}
	if n := try(); n != 0 {
		t.Fatalf("took %d keys of a live process", n)
	}
	g.die(t)
	if n := try(); n != len(keys) {
		t.Fatalf("took %d of %d keys of a dead process", n, len(keys))
	}
}

// foreignLeasesDoNotStarve: many stale keys of dead processes leave Live
// listing exactly the live holders.
func foreignLeasesDoNotStarve(t *testing.T, db store.DB) {
	g := newGhost(t, db)
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		for range 200 {
			if _, err := query.Of(tx).Exec(`INSERT INTO store_leases (key, holder, gen) VALUES (?, ?, 1)`, uniq("exec"), g.holder); err != nil {
				return err
			}
		}
		return nil
	})
	g.die(t)
	live := newGhost(t, db)
	mustRead(t, db, func(q store.Snapshot) error {
		holders, next, err := db.Process().Live(q)
		if err != nil {
			return err
		}
		want := map[string]bool{db.Process().Holder(): true, live.holder: true}
		if len(holders) != 2 || !want[holders[0]] || !want[holders[1]] || next.IsZero() {
			t.Errorf("Live = %v, %v; want this process and %s", holders, next, live.holder)
		}
		return nil
	})
}

// acquireOwnRowExpired: with this process's own row expired (a lid closed
// past the TTL, not yet renewed), Acquire is ErrProcessStopped and the key
// is unchanged.
func acquireOwnRowExpired(t *testing.T, db store.DB) {
	key := uniq("lease")
	ref := deadKey(t, db, key)
	setExpiry(t, db, db.Process().Holder(), time.Now().Add(-time.Second))
	err := db.InTx(testCtx(t), func(_ context.Context, tx store.Tx) error {
		_, err := acquireIn(t, db, tx, key)
		return err
	})
	if !errors.Is(err, store.ErrProcessStopped) {
		t.Fatalf("err = %v, want ErrProcessStopped", err)
	}
	if info, _ := leaseInfo(t, db, key); info.Ref != ref {
		t.Fatalf("key moved to %+v", info.Ref)
	}
}

// reconcileLeaked: a key Acquired and then done without a release (an end
// Tx that failed, an import that broke off) is let go at the next renewal,
// and this process gets a Resync.
func reconcileLeaked(t *testing.T, db store.DB) {
	resync := subscribe(t, db, uniq("none"))
	key := uniq("lease")
	_, done := db.Process().Hold(testCtx(t), key)
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		_, err := db.Leases().Acquire(tx, key)
		return err
	})
	done()
	deadline := time.Now().Add(renewal)
	for {
		if info, _ := leaseInfo(t, db, key); info.Holder == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the leaked key was not let go within one renewal")
		}
		time.Sleep(50 * time.Millisecond)
	}
	select {
	case h := <-resync:
		if !h.IsResync() {
			t.Fatalf("got %+v, want a Resync", h)
		}
	case <-time.After(time.Second):
		t.Fatal("no Resync after the reconciliation")
	}
}

// reconcileKeepsHeld: a key still Held survives renewals unchanged.
func reconcileKeepsHeld(t *testing.T, db store.DB) {
	key := uniq("lease")
	ref := acquire(t, db, key)
	time.Sleep(renewal)
	if info, _ := leaseInfo(t, db, key); info.Ref != ref || !info.Live || info.Holder != db.Process().Holder() {
		t.Fatalf("held key after a renewal = %+v, want %+v", info, ref)
	}
}

// selfStopOwnRowExpired: a renewal that finds this process's row expired
// (a lid closed past the TTL) stops the identity: Held ctxs end with
// ErrProcessStopped, Acquire refuses and Alive is false. Once they are all
// done a new identity registers, Alive is true again and it takes the old
// keys over at the next gen.
func selfStopOwnRowExpired(t *testing.T, db store.DB) {
	key := uniq("lease")
	old := db.Process().Holder()
	if !db.Process().Alive() {
		t.Fatal("Alive is false on a registered process")
	}
	held, done := db.Process().Hold(context.Background(), key)
	var ref kernel.LeaseRef
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		var err error
		ref, err = db.Leases().Acquire(tx, key)
		return err
	})
	setExpiry(t, db, old, time.Now().Add(-time.Second))
	select {
	case <-held.Done():
	case <-time.After(renewal):
		done()
		t.Fatal("the held ctx survived a renewal that found the row expired")
	}
	if !errors.Is(context.Cause(held), store.ErrProcessStopped) {
		t.Fatalf("cause = %v, want ErrProcessStopped", context.Cause(held))
	}
	err := db.InTx(testCtx(t), func(_ context.Context, tx store.Tx) error {
		_, err := acquireIn(t, db, tx, uniq("other"))
		return err
	})
	if !errors.Is(err, store.ErrProcessStopped) {
		t.Fatalf("Acquire while stopped: err = %v, want ErrProcessStopped", err)
	}
	if db.Process().Alive() {
		t.Fatal("Alive is true while the identity is stopped")
	}
	done()
	deadline := time.Now().Add(2 * renewal)
	for {
		var got error
		var gen int64
		got = db.InTx(testCtx(t), func(_ context.Context, tx store.Tx) error {
			r, err := acquireIn(t, db, tx, key)
			gen = r.Gen
			return err
		})
		if got == nil {
			if gen != ref.Gen+1 || db.Process().Holder() == old || !db.Process().Alive() {
				t.Fatalf("after re-registering: gen %d (want %d), holder %s (old %s), alive %v",
					gen, ref.Gen+1, db.Process().Holder(), old, db.Process().Alive())
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no new identity took the key over: %v", got)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// retireMarksDead: after Retire this process's keys have no live holder,
// its Acquire is ErrProcessStopped and Alive is false; Held ctxs end.
func retireMarksDead(t *testing.T, db store.DB) {
	key := uniq("lease")
	held := hold(t, db, key)
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		_, err := db.Leases().Acquire(tx, key)
		return err
	})
	if err := db.Process().Retire(testCtx(t)); err != nil {
		t.Fatal(err)
	}
	<-held.Done()
	if !errors.Is(context.Cause(held), store.ErrProcessStopped) {
		t.Fatalf("held cause = %v", context.Cause(held))
	}
	if info, _ := leaseInfo(t, db, key); info.Live || info.Holder == "" {
		t.Fatalf("key after Retire = %+v, want held by a dead holder", info)
	}
	err := db.InTx(testCtx(t), func(_ context.Context, tx store.Tx) error {
		_, err := acquireIn(t, db, tx, uniq("other"))
		return err
	})
	if !errors.Is(err, store.ErrProcessStopped) {
		t.Fatalf("Acquire after Retire: err = %v", err)
	}
	if db.Process().Alive() {
		t.Fatal("Alive is true after Retire")
	}
}

// startedAloneOnEmptyStorage: a process opening storage nobody else uses
// started alone, and a peer appearing later does not change that.
func startedAloneOnEmptyStorage(t *testing.T, db store.DB) {
	if !db.Process().StartedAlone() {
		t.Fatal("StartedAlone is false on storage no other process uses")
	}
	newGhost(t, db)
	if !db.Process().StartedAlone() {
		t.Fatal("a later peer changed StartedAlone")
	}
}

// startedBesideLivePeer: reopening while another process's row is live.
// On PG that is a live peer, so the reopened process did not start alone;
// SQLite's state-directory lock proves the row an earlier boot's, which
// Open marks dead, so it started alone.
func startedBesideLivePeer(t *testing.T, open Open) {
	db := open(t, 0)
	g := newGhost(t, db)
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	db = open(t, 0)
	want := db.Engine() == store.EngineSQLite
	if got := db.Process().StartedAlone(); got != want {
		t.Fatalf("StartedAlone beside a live row = %v, want %v on %s", got, want, db.Engine())
	}
	mustRead(t, db, func(q store.Snapshot) error {
		holders, _, err := db.Process().Live(q)
		for _, h := range holders {
			if h == g.holder && want {
				t.Errorf("Live lists %s after an Open that started alone", h)
			}
		}
		return err
	})
}
