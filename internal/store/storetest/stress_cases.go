package storetest

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

var stressCases = []testCase{
	{"LeaseStorm", withDB(leaseStorm)},
}

// keyLog is what the storm saw happen to one key: who each gen was issued
// to, which gens were let go, and the ref this process last got.
type keyLog struct {
	gens     map[int64]string
	released map[int64]bool
	mine     kernel.LeaseRef
}

// leaseStorm: workers Acquire, Release, Steal and Forget keys of one
// process while ghost processes, live and dead, take the same keys, all
// at once (the audit asked for 2 processes, 500 keys and 100k ops; the
// suite runs both engines in every package that embeds it, so the scale is
// smaller and the interleavings are the ones that matter). Forget touches
// only its own keys, whose row, and so whose gens, start again after it.
// On the others, when the storm ends: every successful take got a gen of
// its own and the gens are exactly 1..n, the row is the last one's, a
// sampler never saw a gen go back, and a refused Acquire left no lock:
// after the storm every key is taken once more in a Tx each.
func leaseStorm(t *testing.T, db store.DB) {
	const workers, ops, plain, forgettable = 4, 250, 24, 8
	me := db.Process().Holder()
	live := []ghost{newGhost(t, db), newGhost(t, db)}
	dead := []ghost{newGhost(t, db), newGhost(t, db)}
	for _, g := range dead {
		g.die(t)
	}
	ghosts := append(append([]ghost(nil), live...), dead...)
	liveHolder := map[string]bool{me: true, live[0].holder: true, live[1].holder: true}

	var keys, forgets []string
	logs := map[string]*keyLog{}
	for i := range plain + forgettable {
		k := uniq("storm")
		hold(t, db, k)
		keys = append(keys, k)
		if i >= plain {
			forgets = append(forgets, k)
			continue
		}
		logs[k] = &keyLog{gens: map[int64]string{}, released: map[int64]bool{}}
	}
	var mu sync.Mutex
	var taken, held, ghostTakes atomic.Int64
	ctx := testCtx(t)
	issued := func(k string, gen int64, holder string) {
		if l := logs[k]; l != nil {
			mu.Lock()
			defer mu.Unlock()
			if prev, dup := l.gens[gen]; dup {
				t.Errorf("key %s: gen %d issued to %s and to %s", k, gen, prev, holder)
			}
			l.gens[gen] = holder
		}
	}
	// unexpected fails the test for an error a storm op must not return.
	unexpected := func(op, k string, err error) {
		t.Errorf("%s of %s: %v", op, k, err)
	}
	// mustTake takes k and returns the ref, for steps that own the key at
	// that moment.
	mustTake := func(k string, opts ...store.AcquireOption) kernel.LeaseRef {
		var ref kernel.LeaseRef
		err := db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			var err error
			ref, err = db.Leases().Acquire(tx, k, opts...)
			return err
		})
		if err != nil {
			t.Fatalf("Acquire %s: %v", k, err)
		}
		return ref
	}
	acquire := func(k string, opts ...store.AcquireOption) {
		var ref kernel.LeaseRef
		err := db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			var err error
			ref, err = db.Leases().Acquire(tx, k, opts...)
			return err
		})
		switch {
		case err == nil:
			taken.Add(1)
			issued(k, ref.Gen, me)
			if l := logs[k]; l != nil {
				mu.Lock()
				l.mine = ref
				mu.Unlock()
			}
		case errors.Is(err, store.ErrLeaseHeld) && len(opts) == 0:
			held.Add(1)
		default:
			unexpected("Acquire", k, err)
		}
	}
	release := func(k string) {
		l := logs[k]
		mu.Lock()
		ref := l.mine
		mu.Unlock()
		if ref.Gen == 0 {
			return
		}
		err := db.InTx(ctx, func(_ context.Context, tx store.Tx) error { return db.Leases().Release(tx, ref) })
		switch {
		case err == nil:
			mu.Lock()
			l.released[ref.Gen] = true
			mu.Unlock()
		case errors.Is(err, store.ErrLeaseLost):
		default:
			unexpected("Release", k, err)
		}
	}
	ghostTake := func(k string, g ghost) {
		var gen int64
		err := db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			return query.Of(tx).QueryRow(`INSERT INTO store_leases (key, holder, gen) VALUES (?, ?, 1)
				ON CONFLICT (key) DO UPDATE SET gen = store_leases.gen + 1, holder = excluded.holder
				RETURNING gen`, k, g.holder).Scan(&gen)
		})
		if err != nil {
			unexpected("ghost take", k, err)
			return
		}
		ghostTakes.Add(1)
		issued(k, gen, g.holder)
	}
	forget := func(k string) {
		err := db.InTx(ctx, func(_ context.Context, tx store.Tx) error { return db.Leases().Forget(tx, k) })
		if err != nil && !errors.Is(err, store.ErrLeaseHeld) {
			unexpected("Forget", k, err)
		}
	}

	// The sampler reads every key again and again: a plain key's gen never
	// goes back.
	stopSampler, sampled := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(sampled)
		seen := map[string]int64{}
		for {
			select {
			case <-stopSampler:
				return
			default:
			}
			var infos []store.LeaseInfo
			err := db.Read(ctx, func(_ context.Context, q store.Snapshot) error {
				var err error
				infos, err = db.Leases().Get(q, keys[:plain]...)
				return err
			})
			if err != nil {
				t.Errorf("sampler: %v", err)
				return
			}
			seenHere := map[string]bool{}
			for _, in := range infos {
				if seenHere[in.Ref.Key] {
					t.Errorf("key %s: Get returned it twice", in.Ref.Key)
				}
				seenHere[in.Ref.Key] = true
				if in.Ref.Gen < seen[in.Ref.Key] {
					t.Errorf("key %s: gen read as %d after %d", in.Ref.Key, in.Ref.Gen, seen[in.Ref.Key])
				}
				seen[in.Ref.Key] = in.Ref.Gen
			}
		}
	}()

	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rng := rand.New(rand.NewPCG(uint64(w), 17))
			for range ops {
				k := keys[rng.IntN(plain)]
				switch r := rng.IntN(100); {
				case r < 40:
					acquire(k)
				case r < 60:
					release(k)
				case r < 80:
					ghostTake(k, ghosts[rng.IntN(len(ghosts))])
				case r < 90:
					acquire(k, store.Steal())
				default:
					fk := forgets[rng.IntN(len(forgets))]
					switch rng.IntN(3) {
					case 0:
						forget(fk)
					case 1:
						acquire(fk)
					default:
						ghostTake(fk, ghosts[rng.IntN(len(ghosts))])
					}
				}
			}
		}()
	}
	wg.Wait()
	close(stopSampler)
	<-sampled
	if taken.Load() == 0 || held.Load() == 0 || ghostTakes.Load() == 0 {
		t.Fatalf("the storm took %d keys, was refused %d times and had %d ghost takes, want some of each", taken.Load(), held.Load(), ghostTakes.Load())
	}

	var final []store.LeaseInfo
	mustRead(t, db, func(q store.Snapshot) error {
		var err error
		final, err = db.Leases().Get(q, keys[:plain]...)
		return err
	})
	byKey := map[string]store.LeaseInfo{}
	for _, in := range final {
		if _, dup := byKey[in.Ref.Key]; dup {
			t.Errorf("key %s: Get returned it twice", in.Ref.Key)
		}
		byKey[in.Ref.Key] = in
	}
	for _, k := range keys[:plain] {
		l, got := logs[k], byKey[k]
		n := int64(len(l.gens))
		for g := int64(1); g <= n; g++ {
			if l.gens[g] == "" {
				t.Errorf("key %s: gen %d never issued of %d, the gens are not 1..%d", k, g, n, n)
			}
		}
		want := store.LeaseInfo{Ref: kernel.LeaseRef{Key: k, Gen: n}, Holder: l.gens[n]}
		if l.released[n] {
			want.Holder = ""
		}
		want.Live = liveHolder[want.Holder]
		if n > 0 && got != want {
			t.Errorf("key %s ends as %+v, want %+v", k, got, want)
		}
	}
	for _, k := range keys {
		acquire(k, store.Steal()) // a lock left behind by a refused Acquire would hang this
	}
	// Forget leaves no orphan: take each forgettable key from whichever live
	// ghost still holds it, let it go, delete the freed row and take it
	// again plain. A row Forget left behind hands out a later gen; a lock it
	// left behind fails the last Acquire or hangs its Tx.
	for _, k := range forgets {
		ref := mustTake(k, store.Steal())
		mustTx(t, db, func(_ context.Context, tx store.Tx) error { return db.Leases().Release(tx, ref) })
		forget(k)
		if got := mustTake(k); got.Gen != 1 {
			t.Errorf("key %s: Acquire after Forget handed out gen %d, want 1", k, got.Gen)
		}
	}
}
