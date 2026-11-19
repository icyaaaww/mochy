package app

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/work/domain"
)

var (
	errConnRefused = errors.New("connection refused")
	errReadTimeout = context.DeadlineExceeded
)

// TestClaimRecoversFromTransientReadError: a claim round whose read or
// Acquire failed once is tried again by the loop itself, within
// kernel.ReadRetryCap, with no Hint and no Resync to prompt it (old
// system: TestFailedClaimRetries). Until the retry the item is untouched.
func TestClaimRecoversFromTransientReadError(t *testing.T) {
	for _, c := range []struct {
		name   string
		method string
		err    error
		orphan bool // the item is an orphan, which only a Resync's round reads
	}{
		{"candidates read", "Candidates", errReadTimeout, false},
		{"acquire", "Acquire", errConnRefused, false},
		{"orphans read", "Orphans", errConnRefused, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t, noop, 1)
				id := e.enqueue(t, "")
				want := domain.Scheduled
				if c.orphan {
					e.orphan(t, id)
					want = domain.Running
				}
				if !c.orphan {
					e.items.failNext(c.method, c.err)
				}
				runLoop(t, e, e.process("h1"))
				synctest.Wait()
				if c.orphan {
					e.items.failNext(c.method, c.err)
					e.hints.resync()
					synctest.Wait()
				}
				if s := e.items.item(id).State; s != want {
					t.Fatalf("state %v after the failed read, want %v", s, want)
				}
				e.idle(kernel.ReadRetryCap)
				if s := e.items.item(id).State; s != domain.Succeeded {
					t.Fatalf("state %v within %v of the failed read, no Hint or Resync since; want the loop to have tried again and claimed it",
						s, kernel.ReadRetryCap)
				}
			})
		})
	}
}

// TestClaimRetryBacksOff: reads that keep failing are retried at growing
// intervals that stop at kernel.ReadRetryCap, and the first success ends
// the retrying: the interval after a later failure starts over.
func TestClaimRetryBacksOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, noop, 1)
		const failures = 8
		errs := make([]error, failures)
		for i := range errs {
			errs[i] = errReadTimeout
		}
		e.items.failNext("Candidates", errs...)
		runLoop(t, e, e.process("h1"))
		retryGap := func() time.Duration {
			synctest.Wait()
			at, ok := e.clock.NextDeadline()
			if !ok {
				t.Fatal("the loop armed no retry after a failed read")
			}
			gap := at.Sub(e.clock.Now())
			e.clock.AdvanceTo(at)
			return gap
		}
		first := retryGap()
		prev := first
		for i := 1; i < failures; i++ {
			gap := retryGap()
			if gap < prev || gap > kernel.ReadRetryCap {
				t.Fatalf("retry %d waits %v after a wait of %v; want it non-decreasing and at most %v", i+1, gap, prev, kernel.ReadRetryCap)
			}
			prev = gap
		}
		if prev != kernel.ReadRetryCap {
			t.Fatalf("after %d failures the wait is %v, want the cap %v", failures, prev, kernel.ReadRetryCap)
		}
		if first >= kernel.ReadRetryCap {
			t.Fatalf("the first retry waits %v, want it shorter than the cap", first)
		}
		synctest.Wait()
		reads := e.reads()
		e.idle(time.Hour)
		if got := e.reads() - reads; got != 0 {
			t.Fatalf("%d reads in an hour after the reads recovered, want none: nothing polls", got)
		}
		e.items.failNext("Candidates", errReadTimeout)
		e.hints.ready(e.clock.Now())
		if again := retryGap(); again != first {
			t.Fatalf("a failure after a success waits %v, want the first wait %v again", again, first)
		}
	})
}
