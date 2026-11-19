package domain

import (
	"testing"
	"time"
)

// Port of the old state tests (03-business-tests-execution row 21): a
// lease expiry spends one retry; MaxAttempts 3 allows three retries, so the
// item dies when the 4th attempt is abandoned and is not claimed again.
func TestAbandonedSpendsRetriesUntilDead(t *testing.T) {
	it := newRunning(t) // 1st claim, gen 1
	for gen := int64(2); gen <= 4; gen++ {
		evs, err := it.TakeOver(lease(gen), "h", t0)
		if err != nil || it.State() != Running || len(evs) != 2 {
			t.Fatalf("takeover %d: state %v, %d events, err %v", gen, it.State(), len(evs), err)
		}
	}
	if it.No() != 4 || it.s.Failures != 3 {
		t.Fatalf("after 4 claims: No %d failures %d", it.No(), it.s.Failures)
	}
	evs, err := it.TakeOver(lease(5), "h", t0)
	if err != nil || it.State() != Dead || len(evs) != 2 {
		t.Fatalf("4th abandon: state %v, %d events, err %v; want Dead", it.State(), len(evs), err)
	}
	if _, err := it.Claim(lease(6), "h", t0); err != ErrTerminal {
		t.Fatalf("claim after Dead err %v, want ErrTerminal", err)
	}
}

// Yielded and Parked never spend a retry (row 21, second half).
func TestYieldAndParkKeepFailuresZero(t *testing.T) {
	for _, k := range []OutcomeKind{OutcomeYielded, OutcomeParked} {
		it := newRunning(t)
		for range 5 {
			endWith(t, it, Outcome{Kind: k})
			if it.State() == Parked {
				it.Wake(t0)
			}
			if _, err := it.Claim(lease(it.s.LastGen+1), "h", t0); err != nil {
				t.Fatalf("%v: claim: %v", k, err)
			}
		}
		if it.s.Failures != 0 || it.State() != Running {
			t.Fatalf("%v: failures %d state %v", k, it.s.Failures, it.State())
		}
	}
}

func TestFailedRetryAccounting(t *testing.T) {
	cases := []struct {
		name     string
		out      Outcome
		state    ItemState
		failures int
	}{
		{"non-retryable is dead at once", Outcome{Kind: OutcomeFailed}, Dead, 0},
		{"panic is dead at once", Outcome{Kind: OutcomeFailed, Class: "panic"}, Dead, 0},
		{"retryable counts", Outcome{Kind: OutcomeFailed, Retryable: true}, Scheduled, 1},
		{"timed out counts", Outcome{Kind: OutcomeTimedOut}, Scheduled, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			it := endWith(t, newRunning(t), c.out)
			if it.State() != c.state || it.s.Failures != c.failures {
				t.Fatalf("state %v failures %d, want %v %d", it.State(), it.s.Failures, c.state, c.failures)
			}
		})
	}
}

// Old RetryDelay: retry n waits in [base, 2*base] with base = Base*2^(n-1),
// both bounds capped at Cap; the draw is fixed by the item id.
func TestBackoffRange(t *testing.T) {
	p := BackoffPolicy{Base: time.Second, Cap: 10 * time.Second}
	for n := 1; n <= 4; n++ {
		lo := min(time.Second<<(n-1), p.Cap)
		hi := min(2*lo, p.Cap)
		for _, id := range []ItemID{"a", "b", "c", "item-42"} {
			d := Backoff(p, n, id)
			if d < lo || d > hi {
				t.Errorf("failures %d id %s: %v outside [%v, %v]", n, id, d, lo, hi)
			}
			if Backoff(p, n, id) != d {
				t.Errorf("failures %d id %s: not deterministic", n, id)
			}
		}
	}
	if d := Backoff(BackoffPolicy{Base: time.Second, Cap: time.Second}, 3, "x"); d != time.Second {
		t.Errorf("fixed interval %v", d)
	}
}
