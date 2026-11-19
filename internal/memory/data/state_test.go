package data_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	memorydata "github.com/mochyai/mochy/internal/memory/data"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit"
)

// lockedIn runs fn in a Tx under ctx holding o's user lock, as every caller
// of the state's writes does, and returns its error: a goroutine other than
// the test's reports through it instead of failing the test.
func lockedIn(ctx context.Context, db store.DB, o kernel.OwnerID, fn func(r app.StateRepo) error) error {
	return db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		r := memorydata.Binder(db)(tx).State
		if err := r.LockUser(o); err != nil {
			return err
		}
		return fn(r)
	})
}

// locked is lockedIn on the test goroutine.
func locked(t *testing.T, db store.DB, o kernel.OwnerID, fn func(r app.StateRepo) error) {
	t.Helper()
	must(t, "tx", lockedIn(t.Context(), db, o, fn))
}

// dueIn reports whether thread is due at watermark: it has none yet, or an
// older one.
func dueIn(ctx context.Context, db store.DB, o kernel.OwnerID, thread string, watermark int64) (bool, error) {
	var ok bool
	err := lockedIn(ctx, db, o, func(r app.StateRepo) error {
		w, found, err := r.Watermark(o, thread)
		ok = !found || w < watermark
		return err
	})
	return ok, err
}

func due(t *testing.T, db store.DB, o kernel.OwnerID, thread string, watermark int64) bool {
	t.Helper()
	ok, err := dueIn(t.Context(), db, o, thread, watermark)
	must(t, "tx", err)
	return ok
}

func seed(t *testing.T, db store.DB, o kernel.OwnerID, thread string, at int64) domain.Stage1Key {
	t.Helper()
	locked(t, db, o, func(r app.StateRepo) error {
		return r.CompleteStage1(o, thread, at, &domain.Stage1Result{Summary: "facts " + thread}, at)
	})
	return domain.Stage1Key{ThreadID: thread, SourceUpdatedAt: at}
}

// A stage-1 end records its watermark with or without output: the thread
// is due again only at a newer one, and an older end never moves it back.
// A later end without output removes the thread's earlier output.
func TestStage1WatermarkAndEmptyOutput(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		o := newOwner()
		if !due(t, db, o, "one", 100) {
			t.Fatal("a new thread is not due")
		}
		k := seed(t, db, o, "one", 100)
		locked(t, db, o, func(r app.StateRepo) error {
			got, ok, err := r.Output(o, k)
			if !ok || got.Summary != "facts one" {
				t.Fatal(got, ok)
			}
			return err
		})
		if due(t, db, o, "one", 100) || !due(t, db, o, "one", 101) {
			t.Fatal("the watermark of the output was not recorded")
		}
		locked(t, db, o, func(r app.StateRepo) error { return r.CompleteStage1(o, "one", 101, nil, 101) })
		locked(t, db, o, func(r app.StateRepo) error {
			if _, ok, _ := r.Output(o, k); ok {
				t.Fatal("an empty output kept the earlier one")
			}
			return r.MarkStage1(o, "one", 50)
		})
		if due(t, db, o, "one", 101) {
			t.Fatal("an older end moved the watermark back")
		}
	})
}

// PostgreSQL text refuses NUL, which a model's summary or slug may carry:
// it is stored as U+FFFD, and the watermark is recorded.
func TestNULIsStoredAsReplacementCharacter(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		o := newOwner()
		locked(t, db, o, func(r app.StateRepo) error {
			return r.CompleteStage1(o, "one", 100, &domain.Stage1Result{Summary: "facts\x00more", Slug: "slug\x00"}, 100)
		})
		locked(t, db, o, func(r app.StateRepo) error {
			got, _, err := r.Output(o, domain.Stage1Key{ThreadID: "one", SourceUpdatedAt: 100})
			if got.Summary != "facts�more" || got.Slug != "slug�" {
				t.Fatalf("%q %q", got.Summary, got.Slug)
			}
			return err
		})
		if due(t, db, o, "one", 100) {
			t.Fatal("the watermark of the output was not recorded")
		}
	})
}

// A consolidation marks the versions it selected, keeps the largest
// readiness count and paces the next one: the given cooldown, or the
// interval after a failed one. Only the last consolidation's outputs are
// selected.
func TestPhase2SnapshotCooldownAndReadiness(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		o := newOwner()
		a := seed(t, db, o, "a", 900)
		b := seed(t, db, o, "b", 910)
		seed(t, db, o, "a", 901)
		locked(t, db, o, func(r app.StateRepo) error {
			if nb, _ := r.NotBefore(o); nb != 0 {
				t.Fatal("a first consolidation waits", nb)
			}
			return r.CompletePhase2(o, []domain.Stage1Key{a, b}, domain.SuccessCooldown, 1000)
		})
		locked(t, db, o, func(r app.StateRepo) error {
			sa, _ := r.Selected(o, "a")
			sb, _ := r.Selected(o, "b")
			if sa || !sb {
				t.Fatal("the newer version of a was consumed", sa, sb)
			}
			if n, _ := r.MaxThreadCount(o); n != 2 {
				t.Fatal(n)
			}
			if nb, _ := r.NotBefore(o); nb != 1000+int64(domain.SuccessCooldown/time.Second) {
				t.Fatal("cooldown", nb)
			}
			if err := r.DelayPhase2(o, domain.RetryDelay, 2000); err != nil {
				return err
			}
			if nb, _ := r.NotBefore(o); nb != 2000+int64(domain.RetryDelay/time.Second) {
				t.Fatal("interval after failure", nb)
			}
			return r.CompletePhase2(o, []domain.Stage1Key{b}, 0, 3000)
		})
		locked(t, db, o, func(r app.StateRepo) error {
			if n, _ := r.MaxThreadCount(o); n != 2 {
				t.Fatal("the count must keep its maximum", n)
			}
			if s, _ := r.Selected(o, "missing"); s {
				t.Fatal("a missing output is selected")
			}
			return nil
		})
	})
}

// Selection takes outputs used or updated within the window by usage;
// prune removes the unused outside it but not the last consolidation's;
// clear lets every source be learned at once and drops the pacing and the
// count.
func TestSelectionRetentionReset(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		o := newOwner()
		now := int64(100 * 86400)
		a := seed(t, db, o, "a", now-10)
		seed(t, db, o, "b", now-5)
		seed(t, db, o, "old", now-31*86400)
		locked(t, db, o, func(r app.StateRepo) error { return r.RecordUsage(o, []string{"a"}, now) })
		cutoff := now - 30*86400
		locked(t, db, o, func(r app.StateRepo) error {
			keys, err := r.SelectKeys(o, cutoff, 10, 0)
			if len(keys) != 2 || keys[0].ThreadID != "a" || keys[1].ThreadID != "b" {
				t.Fatal("selection order", keys)
			}
			if page, _ := r.SelectKeys(o, cutoff, 1, 1); len(page) != 1 || page[0].ThreadID != "b" {
				t.Fatal("page", page)
			}
			return err
		})
		locked(t, db, o, func(r app.StateRepo) error {
			return r.CompletePhase2(o, []domain.Stage1Key{a}, domain.SuccessCooldown, now)
		})
		locked(t, db, o, func(r app.StateRepo) error {
			n, err := r.Prune(o, cutoff, 100)
			if n != 1 {
				t.Fatal("pruned", n)
			}
			if err := r.SaveBaseline(o, map[string][]byte{"x": []byte("y")}); err != nil {
				return err
			}
			return err
		})
		locked(t, db, o, func(r app.StateRepo) error { return r.Clear(o) })
		if !due(t, db, o, "a", a.SourceUpdatedAt) {
			t.Fatal("reset kept the watermark")
		}
		locked(t, db, o, func(r app.StateRepo) error {
			nb, _ := r.NotBefore(o)
			n, _ := r.MaxThreadCount(o)
			base, err := r.Baseline(o)
			e, _ := r.Epoch(o)
			if nb != 0 || n != 0 || base != nil || e != 1 {
				t.Fatal("reset kept", nb, n, base, e)
			}
			return err
		})
	})
}

// An owner without state reads as one: no consolidated threads, nothing
// to select, epoch zero, no baseline. Reading it writes nothing.
func TestReadsOfAnOwnerWithoutStateWriteNothing(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		o := newOwner()
		must(t, "read", db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
			r := memorydata.Binder(db)(tx).State
			n, _ := r.MaxThreadCount(o)
			keys, _ := r.SelectKeys(o, 0, 10, 0)
			e, _ := r.Epoch(o)
			base, err := r.Baseline(o)
			if n != 0 || len(keys) != 0 || e != 0 || base != nil {
				t.Fatal(n, keys, e, base)
			}
			return err
		}))
		must(t, "read", db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
			e, err := memorydata.Binder(db)(tx).State.Epoch(o)
			if e != 0 {
				t.Fatal("a read seeded the owner's row")
			}
			return err
		}))
	})
}

// Baselines keep any bytes, NUL and invalid UTF-8 included.
func TestBaselineRoundTrip(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		o := newOwner()
		files := map[string][]byte{"a.md": []byte("x\x00y\xff"), "b/c.md": []byte("")}
		locked(t, db, o, func(r app.StateRepo) error { return r.SaveBaseline(o, files) })
		locked(t, db, o, func(r app.StateRepo) error {
			got, err := r.Baseline(o)
			if string(got["a.md"]) != "x\x00y\xff" || len(got) != 2 {
				t.Fatalf("%q", got)
			}
			return err
		})
	})
}

// An owner's writes run one at a time: a write that takes the user lock
// while another Tx holds it waits, then sees what that Tx committed.
// Another owner's writes do not wait. It holds for an owner that has no
// progress row yet (the first writer's insert is the lock) and for one
// whose row exists (only the row lock makes the second writer wait).
func TestUserWritesRunOneAtATime(t *testing.T) {
	var lw storetest.LockWaits
	runMatrix(t, func(t *testing.T, db store.DB) {
		if db.Engine() != store.EnginePG {
			t.Skip("SQLite runs one writer at a time by construction")
		}
		for _, seeded := range []bool{false, true} {
			t.Run(map[bool]string{false: "new owner", true: "owner with a progress row"}[seeded], func(t *testing.T) {
				userWritesRunOneAtATime(t, db, &lw, seeded)
			})
		}
	}, matrix.Wrap(lw.Wrap))
}

func userWritesRunOneAtATime(t *testing.T, db store.DB, lw *storetest.LockWaits, seeded bool) {
	o, other := newOwner(), newOwner()
	if seeded {
		locked(t, db, o, func(app.StateRepo) error { return nil })
	}
	held, hold := make(chan struct{}), make(chan struct{})
	// InTx may run the closure again, and a failing assertion still frees
	// the holder.
	holding := sync.OnceFunc(func() { close(held) })
	release := sync.OnceFunc(func() { close(hold) })
	defer release()
	first := make(chan error, 1)
	go func() {
		first <- lockedIn(t.Context(), db, o, func(r app.StateRepo) error {
			holding()
			<-hold
			return r.MarkStage1(o, "thread", 5)
		})
	}()
	select {
	case <-held:
	case err := <-first:
		t.Fatalf("the first write ended before it held the lock: %v", err)
	}
	// Another owner's write goes through while o's lock is held.
	otherCtx, cancel := context.WithTimeout(t.Context(), testkit.Patience)
	defer cancel()
	if err := lockedIn(otherCtx, db, other, func(r app.StateRepo) error {
		return r.CompleteStage1(other, "thread", 5, &domain.Stage1Result{Summary: "facts"}, 5)
	}); err != nil {
		t.Fatalf("another owner's write while o's lock is held: %v", err)
	}
	type dueResult struct {
		due bool
		err error
	}
	second := make(chan dueResult, 1)
	go func() {
		ok, err := dueIn(lw.Watch(t.Context()), db, o, "thread", 5)
		second <- dueResult{ok, err}
	}()
	lw.Await(t, 1) // the second write is blocked on the user lock
	release()
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	got := <-second
	if got.err != nil {
		t.Fatal(got.err)
	}
	if got.due {
		t.Fatal("the second write did not see the first")
	}
}

// Every row of the pipeline state is its owner's: two owners with a thread
// of the same id (a primary key is per owner) keep separate outputs,
// watermarks, usage, selection, readiness count, pacing and baseline, and
// one owner's write, prune or clear changes none of the other's.
func TestStateRowsAreEachOwners(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		a, b := newOwner(), newOwner()
		seed(t, db, a, "shared", 100)
		seed(t, db, a, "only-a", 200)
		seed(t, db, b, "shared", 300)
		seed(t, db, b, "only-b", 400)
		seed(t, db, b, "only-a", 500) // b has a thread with the id of the one a prunes below
		locked(t, db, a, func(r app.StateRepo) error { return r.SaveBaseline(a, map[string][]byte{"x": []byte("a")}) })
		locked(t, db, b, func(r app.StateRepo) error { return r.SaveBaseline(b, map[string][]byte{"x": []byte("b")}) })

		keys := func(o kernel.OwnerID) (out []string) {
			locked(t, db, o, func(r app.StateRepo) error {
				ks, err := r.SelectKeys(o, 0, 10, 0)
				for _, k := range ks {
					out = append(out, fmt.Sprintf("%s@%d", k.ThreadID, k.SourceUpdatedAt))
				}
				return err
			})
			return out
		}
		each := func(o kernel.OwnerID, fn func(r app.StateRepo) error) { locked(t, db, o, fn) }
		wantKeys := func(what string, o kernel.OwnerID, want ...string) {
			t.Helper()
			if got := keys(o); !slices.Equal(got, want) {
				t.Fatalf("%s: outputs of %s = %v, want %v", what, o, got, want)
			}
		}

		wantKeys("seeded", a, "only-a@200", "shared@100")
		wantKeys("seeded", b, "only-a@500", "only-b@400", "shared@300")
		each(a, func(r app.StateRepo) error {
			if _, ok, err := r.Output(a, domain.Stage1Key{ThreadID: "shared", SourceUpdatedAt: 300}); ok || err != nil {
				t.Errorf("a reads b's output of the shared thread: %v, %v", ok, err)
			}
			if _, ok, err := r.Output(a, domain.Stage1Key{ThreadID: "shared", SourceUpdatedAt: 100}); !ok || err != nil {
				t.Errorf("a does not read its own output: %v, %v", ok, err)
			}
			if _, found, err := r.Watermark(a, "only-b"); found || err != nil {
				t.Errorf("a has a watermark of b's thread: %v, %v", found, err)
			}
			return nil
		})

		// a uses its shared thread: b's order, by usage, does not move.
		each(a, func(r app.StateRepo) error { return r.RecordUsage(a, []string{"shared"}, 1000) })
		wantKeys("after a's usage", a, "shared@100", "only-a@200")
		wantKeys("after a's usage", b, "only-a@500", "only-b@400", "shared@300")

		// a consolidates its shared thread and is paced; b is not.
		each(a, func(r app.StateRepo) error {
			return r.CompletePhase2(a, []domain.Stage1Key{{ThreadID: "shared", SourceUpdatedAt: 100}}, time.Hour, 5000)
		})
		each(a, func(r app.StateRepo) error {
			n, _ := r.MaxThreadCount(a)
			nb, _ := r.NotBefore(a)
			sel, err := r.Selected(a, "shared")
			if n != 1 || nb != 5000+3600 || !sel {
				t.Errorf("a after its consolidation: count %d, not before %d, selected %v", n, nb, sel)
			}
			return err
		})
		each(b, func(r app.StateRepo) error {
			n, _ := r.MaxThreadCount(b)
			nb, _ := r.NotBefore(b)
			sel, err := r.Selected(b, "shared")
			if n != 0 || nb != 0 || sel {
				t.Errorf("b moved by a's consolidation: count %d, not before %d, selected %v", n, nb, sel)
			}
			return err
		})

		// a prunes everything unselected and old: only a's only-a goes.
		each(a, func(r app.StateRepo) error {
			n, err := r.Prune(a, 1<<40, 10)
			if n != 1 {
				t.Errorf("a pruned %d outputs, want its unselected one", n)
			}
			return err
		})
		wantKeys("after a's prune", a, "shared@100")
		wantKeys("after a's prune", b, "only-a@500", "only-b@400", "shared@300")

		// a's stage-1 end of an older watermark moves no watermark of b.
		each(a, func(r app.StateRepo) error { return r.MarkStage1(a, "shared", 50) })
		each(b, func(r app.StateRepo) error {
			w, found, err := r.Watermark(b, "shared")
			if !found || w != 300 {
				t.Errorf("b's watermark of the shared thread = %d, %v; want 300", w, found)
			}
			return err
		})

		// a is cleared: its state is gone and its epoch moves; b's stays.
		var epochA, epochB int64
		each(a, func(r app.StateRepo) (err error) { epochA, err = r.Epoch(a); return err })
		each(b, func(r app.StateRepo) (err error) { epochB, err = r.Epoch(b); return err })
		each(a, func(r app.StateRepo) error { return r.Clear(a) })
		wantKeys("after a's clear", a)
		wantKeys("after a's clear", b, "only-a@500", "only-b@400", "shared@300")
		each(a, func(r app.StateRepo) error {
			e, _ := r.Epoch(a)
			base, err := r.Baseline(a)
			if e != epochA+1 || base != nil {
				t.Errorf("a after its clear: epoch %d (was %d), baseline %v", e, epochA, base)
			}
			return err
		})
		each(b, func(r app.StateRepo) error {
			e, _ := r.Epoch(b)
			base, err := r.Baseline(b)
			w, found, _ := r.Watermark(b, "only-b")
			if e != epochB || string(base["x"]) != "b" || !found || w != 400 {
				t.Errorf("b after a's clear: epoch %d (was %d), baseline %v, watermark %d/%v", e, epochB, base, w, found)
			}
			return err
		})
	})
}
