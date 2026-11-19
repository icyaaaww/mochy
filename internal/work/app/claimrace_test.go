package app

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mochyai/mochy/internal/work/domain"
)

// counting is a handler that succeeds and counts its runs.
func counting(n *atomic.Int32) Handler {
	return handlerFunc(func(context.Context, AttemptInput) domain.Outcome {
		n.Add(1)
		return domain.Outcome{Kind: domain.OutcomeSucceeded}
	})
}

// keyHeld reports whether the store still holds id's key.
func (f *fakeItems) keyHeld(id domain.ItemID) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.leases[f.items[id].FenceKey()]
	return l != nil && l.held
}

// TestUnknownClaimCommitIsTakenOverOnce: ClaimLocal's Tx committed but its
// outcome was reported unknown, so the Tx ended without OnCommit and no
// attempt started here. The item is Running under this identity with no
// attempt: an orphan. The Resync every unknown commit brings makes the claim
// loop take it over, and its handler runs once, not twice and not never.
func TestUnknownClaimCommitIsTakenOverOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var runs atomic.Int32
		e := newEnv(t, counting(&runs), 1)
		p := e.process("h1")
		runLoop(t, e, p)
		synctest.Wait()
		id := e.enqueue(t, "")
		tx := newClaimTx()
		if err := e.local(p).In(tx, localOf(e, id)); err != nil {
			t.Fatal(err)
		}
		tx.end(false) // landed in the database, reported unknown
		// The store's reconciliation lets go of the key of a Running item
		// whose holder has no attempt on it.
		e.items.mu.Lock()
		e.items.leases[e.items.items[id].FenceKey()].held = false
		e.items.orphanOf = "h1"
		e.items.mu.Unlock()
		synctest.Wait()
		if n, s := runs.Load(), e.items.item(id).State; n != 0 || s != domain.Running {
			t.Fatalf("before the Resync: %d runs, state %v; want an orphan nobody runs, Running", n, s)
		}
		e.hints.resync()
		synctest.Wait()
		if n, s := runs.Load(), e.items.item(id).State; n != 1 || s != domain.Succeeded {
			t.Fatalf("after the Resync: %d runs, state %v; want one run, Succeeded", n, s)
		}
		e.hints.resync()
		e.idle(time.Minute)
		if n := runs.Load(); n != 1 {
			t.Fatalf("handler ran %d times after the item succeeded, want 1", n)
		}
	})
}

// drainAfterAcquire begins the process's drain as soon as the Acquire it
// forwards has committed, before the claim's attempt registers.
type drainAfterAcquire struct {
	Items
	p *Process
}

func (d drainAfterAcquire) Acquire(ctx context.Context, id domain.ItemID, now time.Time, spec domain.KindSpec) (AttemptInput, error) {
	in, err := d.Items.Acquire(ctx, id, now, spec)
	if err == nil {
		(Drain{Process: d.p}).Do(ctx, time.Second)
	}
	return in, err
}

// TestDrainBetweenAcquireAndRegister (docs-3#46): a drain that begins after
// a claim's Acquire committed and before its attempt registered. The attempt
// yields without running the handler: the item is Scheduled again with no
// retry counted, and its key is let go. Both claim paths: the loop's and
// ClaimLocal's.
func TestDrainBetweenAcquireAndRegister(t *testing.T) {
	for _, c := range []struct {
		name  string
		claim func(t *testing.T, e *env, p *Process) domain.ItemID
	}{
		{"claim loop", func(t *testing.T, e *env, p *Process) domain.ItemID {
			id := e.enqueue(t, "")
			l := e.loop(p)
			l.Items = drainAfterAcquire{Items: e.items, p: p}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			l.Run(ctx) // returns once the drain stopped it and the attempt ended
			return id
		}},
		{"claim local", func(t *testing.T, e *env, p *Process) domain.ItemID {
			runLoop(t, e, p)
			synctest.Wait()
			id := e.enqueue(t, "") // after the loop's first round, which would claim it
			tx := newClaimTx()
			if err := e.local(p).In(tx, localOf(e, id)); err != nil {
				t.Fatal(err)
			}
			if forced := (Drain{Process: p}).Do(context.Background(), time.Second); forced != 0 {
				t.Fatalf("forced %d, want no attempt to wait for", forced)
			}
			tx.end(true)
			return id
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var runs atomic.Int32
				e := newEnv(t, counting(&runs), 1)
				p := e.process("h1")
				id := c.claim(t, e, p)
				synctest.Wait()
				s := e.items.item(id)
				if s.State != domain.Scheduled || s.Failures != 0 {
					t.Fatalf("item %v with %d failures; want Scheduled with no retry counted", s.State, s.Failures)
				}
				if runs.Load() != 0 {
					t.Fatal("the handler ran in a draining process")
				}
				if e.items.keyHeld(id) {
					t.Fatal("the key is still held after the claim yielded")
				}
				ends := e.items.endCalls()
				if len(ends) != 1 || ends[0].out.Kind != domain.OutcomeYielded || ends[0].err != nil {
					t.Fatalf("ends %+v, want one successful End(Yielded)", ends)
				}
			})
		})
	}
}
