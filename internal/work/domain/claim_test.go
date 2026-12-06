package domain

import (
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

func TestClaim(t *testing.T) {
	cases := []struct {
		name  string
		lease kernel.LeaseRef
		now   time.Time
		want  error
	}{
		{"ok", lease(1), t0, nil},
		{"not due", lease(1), at(-time.Second), ErrNotDue},
		{"other key", kernel.LeaseRef{Key: "work:x", Gen: 1}, t0, ErrFenceMismatch},
		{"gen not above zero", lease(0), t0, ErrStaleAttempt},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			it := newScheduled(t)
			ev, err := it.Claim(c.lease, "h1", c.now)
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if err != nil {
				if it.State() != Scheduled || it.No() != 0 {
					t.Fatalf("failed claim changed item: %v No %d", it.State(), it.No())
				}
				return
			}
			a, _ := it.Attempt()
			if ev.No != 1 || a.No != 1 || a.Lease != c.lease || !a.Deadline.Equal(at(time.Minute)) || a.Holder != "h1" {
				t.Fatalf("attempt %+v event %+v", a, ev)
			}
		})
	}
}

func TestClaimNeedsGenAboveLastAttempt(t *testing.T) {
	it := endWith(t, newRunning(t), Outcome{Kind: OutcomeYielded})
	if _, err := it.Claim(lease(1), "h1", t0); !errors.Is(err, ErrStaleAttempt) {
		t.Fatalf("reused gen: %v", err)
	}
	ev, err := it.Claim(lease(7), "h1", t0)
	if err != nil || ev.No != 2 {
		t.Fatalf("claim 2: %+v %v", ev, err)
	}
}

func TestTakeOver(t *testing.T) {
	it := newRunning(t)
	if _, err := it.TakeOver(lease(1), "h2", t0); !errors.Is(err, ErrStaleAttempt) {
		t.Fatalf("same gen: %v", err)
	}
	evs, err := it.TakeOver(lease(2), "h2", t0)
	if err != nil {
		t.Fatal(err)
	}
	ended, started := evs[0].(AttemptEnded), evs[1].(AttemptStarted)
	if ended.Outcome.Kind != OutcomeAbandoned || ended.Lease != lease(1) || ended.No != 1 {
		t.Fatalf("ended %+v", ended)
	}
	if started.No != 2 || started.Lease != lease(2) || started.Holder != "h2" {
		t.Fatalf("started %+v", started)
	}
	if it.State() != Running || it.s.Failures != 1 {
		t.Fatalf("state %v failures %d", it.State(), it.s.Failures)
	}
	if _, err := it.End(lease(1), Outcome{Kind: OutcomeSucceeded}, t0); !errors.Is(err, ErrStaleAttempt) {
		t.Fatalf("old holder End: %v", err)
	}
	if _, err := it.TakeOver(lease(2), "h3", t0); !errors.Is(err, ErrStaleAttempt) {
		t.Fatalf("repeated takeover: %v", err)
	}
}

// A kind with no retry budget (MaxAttempts 0) is given up by the first
// takeover, and a non-retryable or retryable failure ends it the same;
// a success still succeeds.
func TestNoRetryBudget(t *testing.T) {
	for _, c := range []struct {
		name string
		end  func(*Item) error
		want ItemState
	}{
		{"takeover", func(it *Item) error { _, err := it.TakeOver(lease(2), "h2", t0); return err }, Dead},
		{"retryable failure", func(it *Item) error {
			_, err := it.End(lease(1), Outcome{Kind: OutcomeFailed, Retryable: true}, t0)
			return err
		}, Dead},
		{"success", func(it *Item) error { _, err := it.End(lease(1), Outcome{Kind: OutcomeSucceeded}, t0); return err }, Succeeded},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := testSpec()
			s.MaxAttempts = 0
			it, _, err := NewItem("i1", "k", "", []byte("p"), t0, s)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := it.Claim(lease(1), "h1", t0); err != nil {
				t.Fatal(err)
			}
			if err := c.end(it); err != nil || it.State() != c.want {
				t.Fatalf("state %v, %v; want %v", it.State(), err, c.want)
			}
		})
	}
}

func TestTakeOverSpendsBudget(t *testing.T) {
	it := newRunning(t)
	it.s.Failures = 3
	evs, err := it.TakeOver(lease(2), "h2", t0)
	if err != nil {
		t.Fatal(err)
	}
	if it.State() != Dead || len(evs) != 2 {
		t.Fatalf("state %v events %d", it.State(), len(evs))
	}
	if _, ok := evs[1].(ItemTerminated); !ok {
		t.Fatalf("second event %T", evs[1])
	}
}

// Progress committed by the attempt that took the item over clears the
// failure the takeover spent: with MaxAttempts 3, takeovers with progress
// between them never make the item Dead. Only the running attempt's lease
// records it.
func TestProgressClearsFailures(t *testing.T) {
	it := newRunning(t)
	for gen := int64(2); gen <= 6; gen++ {
		if _, err := it.TakeOver(lease(gen), "h", t0); err != nil {
			t.Fatal(err)
		}
		if _, err := it.Progress(lease(gen - 1)); !errors.Is(err, ErrStaleAttempt) {
			t.Fatalf("progress under the old lease: %v", err)
		}
		changed, err := it.Progress(lease(gen))
		if err != nil || !changed || it.s.Failures != 0 || it.State() != Running {
			t.Fatalf("takeover %d: changed %v, %v, failures %d, %v", gen, changed, err, it.s.Failures, it.State())
		}
	}
	if changed, err := it.Progress(lease(6)); err != nil || changed {
		t.Fatalf("progress with no failure: changed %v, %v", changed, err)
	}
	ended := endWith(t, newRunning(t), Outcome{Kind: OutcomeSucceeded})
	if _, err := ended.Progress(lease(1)); !errors.Is(err, ErrTerminal) {
		t.Fatalf("progress on an ended item: %v", err)
	}
}
