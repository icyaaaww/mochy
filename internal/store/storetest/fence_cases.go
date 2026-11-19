package storetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// blocked is how long a step must stay blocked to count as waiting.
const blocked = 200 * time.Millisecond

// takeover is how this process (B) replaces A, another process: Acquire
// after A died, or Steal while A lives.
type takeover struct {
	aLive bool
	take  func(t *testing.T, db store.DB, tx store.Tx, key string) (kernel.LeaseRef, error)
}

var (
	byAcquire = takeover{take: func(t *testing.T, db store.DB, tx store.Tx, key string) (kernel.LeaseRef, error) {
		return acquireIn(t, db, tx, key)
	}}
	bySteal = takeover{aLive: true, take: func(t *testing.T, db store.DB, tx store.Tx, key string) (kernel.LeaseRef, error) {
		return acquireIn(t, db, tx, key, store.Steal())
	}}
)

// fencedStream creates a stream fenced by a fresh key held at gen 1 by A,
// another process, alive or dead. A's writes use the returned ref.
func fencedStream(t *testing.T, db store.DB, aLive bool) (stream string, ref kernel.LeaseRef) {
	stream, fk := uniq("s"), uniq("fk")
	create(t, db, stream, fk, 1)
	if aLive {
		ref, _ = liveKey(t, db, fk)
		return stream, ref
	}
	return stream, deadKey(t, db, fk)
}

// interleaveAppendFirst: while A's fenced append is uncommitted, B's
// takeover waits; after A commits, B gets the next gen.
func interleaveAppendFirst(t *testing.T, db store.DB, tk takeover) {
	stream, ref := fencedStream(t, db, tk.aLive)
	appended, commit, aDone := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	ctx := testCtx(t)
	go func() {
		aDone <- db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			err := appendIn(db, tx, stream, 1, events(1))
			close(appended)
			if err != nil {
				return err
			}
			<-commit
			return nil
		}, store.Fenced(ref))
	}()
	<-appended
	bDone := make(chan kernel.LeaseRef, 1)
	go func() {
		var got kernel.LeaseRef
		_ = db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			var err error
			got, err = tk.take(t, db, tx, ref.Key)
			return err
		})
		bDone <- got
	}()
	select {
	case <-bDone:
		t.Fatal("takeover returned while a fenced append was in flight")
	case <-time.After(blocked):
	}
	close(commit)
	if err := <-aDone; err != nil {
		t.Fatalf("A's append: %v", err)
	}
	if got := <-bDone; got.Gen != ref.Gen+1 {
		t.Fatalf("B's gen = %d, want %d", got.Gen, ref.Gen+1)
	}
	wantSeqs(t, readRange(t, db, stream, 0, 0), 1, 2)
}

// interleaveTakeoverFirst: while B's takeover is uncommitted, A's Tx
// declared under the old ref waits at open; after B commits, A gets
// ErrLeaseLost and writes nothing.
func interleaveTakeoverFirst(t *testing.T, db store.DB, tk takeover) {
	stream, ref := fencedStream(t, db, tk.aLive)
	taken, commit, bDone := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	ctx := testCtx(t)
	go func() {
		bDone <- db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			_, err := tk.take(t, db, tx, ref.Key)
			close(taken)
			if err != nil {
				return err
			}
			<-commit
			return nil
		})
	}()
	<-taken
	aDone := make(chan error, 1)
	go func() {
		aDone <- db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			return appendIn(db, tx, stream, 1, events(1))
		}, store.Fenced(ref))
	}()
	select {
	case err := <-aDone:
		t.Fatalf("fenced append returned (%v) while a takeover was in flight", err)
	case <-time.After(blocked):
	}
	close(commit)
	if err := <-bDone; err != nil {
		t.Fatalf("B's takeover: %v", err)
	}
	if err := <-aDone; !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("A's append: err = %v, want ErrLeaseLost", err)
	}
	wantSeqs(t, readRange(t, db, stream, 0, 0), 1, 1)
}

var fenceCases = []testCase{
	{"FenceStale", withDB(fenceStale)},
	{"FenceInterleaveAppendFirst", withDB(func(t *testing.T, db store.DB) { interleaveAppendFirst(t, db, byAcquire) })},
	{"FenceInterleaveTakeoverFirst", withDB(func(t *testing.T, db store.DB) { interleaveTakeoverFirst(t, db, byAcquire) })},
	{"FenceRace", withDB(func(t *testing.T, db store.DB) { fenceRace(t, db, byAcquire) })},
	{"StealFencesOld", withDB(stealFencesOld)},
	{"StealInterleaveAppendFirst", withDB(func(t *testing.T, db store.DB) { interleaveAppendFirst(t, db, bySteal) })},
	{"StealInterleaveTakeoverFirst", withDB(func(t *testing.T, db store.DB) { interleaveTakeoverFirst(t, db, bySteal) })},
	{"StealRace", withDB(func(t *testing.T, db store.DB) { fenceRace(t, db, bySteal) })},
	{"FencedOpenChecksEveryRef", withDB(fencedOpenChecksEveryRef)},
	{"CheckedStaleRefGuardsNothing", withDB(checkedStaleRefGuardsNothing)},
}

// checkedStaleRefGuardsNothing: after a stale ref's Check fails, an append
// to its stream in the same Tx fails too and writes nothing; the current
// ref's Check then lets it through.
func checkedStaleRefGuardsNothing(t *testing.T, db store.DB) {
	stream, old := fencedStream(t, db, false)
	cur := acquire(t, db, old.Key)
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		if err := db.Leases().Check(tx, old); !errors.Is(err, store.ErrLeaseLost) {
			t.Errorf("stale Check: err = %v", err)
		}
		if err := appendIn(db, tx, stream, 1, events(1)); !errors.Is(err, store.ErrLeaseLost) {
			t.Errorf("append after a stale Check: err = %v, want ErrLeaseLost", err)
		}
		if err := db.Leases().Check(tx, old, cur); !errors.Is(err, store.ErrLeaseLost) {
			t.Errorf("Check(old, cur): err = %v, want ErrLeaseLost", err)
		}
		return appendIn(db, tx, stream, 1, events(1))
	})
	wantSeqs(t, readRange(t, db, stream, 0, 0), 1, 2)
}

// fencedOpenChecksEveryRef: a Tx declared under several refs does not run
// fn when any of them has moved, and runs it when none has (D-r3-4).
func fencedOpenChecksEveryRef(t *testing.T, db store.DB) {
	_, a := fencedStream(t, db, true)
	stream, b := fencedStream(t, db, false)
	ran := false
	body := func(context.Context, store.Tx) error { ran = true; return nil }
	if err := db.InTx(testCtx(t), body, store.Fenced(a), store.Fenced(b)); err != nil || !ran {
		t.Fatalf("both current: err = %v, ran %v", err, ran)
	}
	acquire(t, db, b.Key)
	ran = false
	if err := db.InTx(testCtx(t), body, store.Fenced(a, b)); !errors.Is(err, store.ErrLeaseLost) || ran {
		t.Fatalf("one moved: err = %v, ran %v; want ErrLeaseLost before fn", err, ran)
	}
	wantSeqs(t, readRange(t, db, stream, 0, 0), 1, 1)
}

// fenceStale: A holds gen 1 and dies, B takes over with gen 2, A's append
// then fails with ErrLeaseLost and writes nothing.
func fenceStale(t *testing.T, db store.DB) {
	stream, ref := fencedStream(t, db, false)
	b := acquire(t, db, ref.Key)
	if ref.Gen != 1 || b.Gen != 2 {
		t.Fatalf("gens = %d, %d; want 1, 2", ref.Gen, b.Gen)
	}
	if err := appendTx(t, db, stream, 1, &ref, 1); !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("stale append: err = %v, want ErrLeaseLost", err)
	}
	wantSeqs(t, readRange(t, db, stream, 0, 0), 1, 1)
	if err := appendTx(t, db, stream, 1, &b, 1); err != nil {
		t.Fatalf("new holder's append: %v", err)
	}
}

// fenceRace: A appends in a loop while B takes over; no record A wrote is
// committed after B's first record.
func fenceRace(t *testing.T, db store.DB, tk takeover) {
	for i := range 10 {
		fenceRaceRound(t, db, tk, i)
	}
}

func fenceRaceRound(t *testing.T, db store.DB, tk takeover, i int) {
	stream, ref := fencedStream(t, db, tk.aLive)
	ctx, cancel := context.WithCancel(testCtx(t))
	aDone := make(chan struct{})
	defer func() { cancel(); <-aDone }()
	go func() {
		defer close(aDone)
		for seq := kernel.Seq(1); ; seq++ {
			if err := appendTagged(ctx, db, stream, seq, &ref, "old"); err != nil {
				if ctx.Err() == nil && !errors.Is(err, store.ErrLeaseLost) {
					t.Errorf("round %d: old holder append: %v", i, err)
				}
				return
			}
		}
	}()
	time.Sleep(time.Duration(i%5) * 30 * time.Millisecond)
	var b kernel.LeaseRef
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		var err error
		b, err = tk.take(t, db, tx, ref.Key)
		return err
	})
	h, _, err := head(t, db, stream)
	if err != nil {
		t.Fatal(err)
	}
	if err := appendTagged(ctx, db, stream, h, &b, "new"); err != nil {
		t.Fatalf("round %d: new holder's append: %v", i, err)
	}
	<-aDone
	seenNew := false
	for _, r := range readRange(t, db, stream, 0, 0) {
		seenNew = seenNew || r.Type == "new"
		if seenNew && r.Type == "old" {
			t.Fatalf("round %d: seq %d written by the old gen after the takeover", i, r.Seq)
		}
	}
}

func appendTagged(ctx context.Context, db store.DB, stream string, expected kernel.Seq, fence *kernel.LeaseRef, tag string) error {
	return db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		return appendIn(db, tx, stream, expected, []store.Event{{Type: tag, Ver: 1}})
	}, fenced(fence)...)
}

// stealFencesOld: Steal of a key whose holder lives moves the gen on; the
// old gen's Append and Check return ErrLeaseLost.
func stealFencesOld(t *testing.T, db store.DB) {
	stream, ref := fencedStream(t, db, true)
	b := acquire(t, db, ref.Key, store.Steal())
	if b.Gen != ref.Gen+1 {
		t.Fatalf("stolen gen = %d, want %d", b.Gen, ref.Gen+1)
	}
	if err := appendTx(t, db, stream, 1, &ref, 1); !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("old gen append: err = %v", err)
	}
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		if err := db.Leases().Check(tx, ref); !errors.Is(err, store.ErrLeaseLost) {
			t.Errorf("old gen Check: err = %v", err)
		}
		return db.Leases().Check(tx, b)
	})
}
