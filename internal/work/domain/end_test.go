package domain

import (
	"errors"
	"testing"
	"time"
)

func TestEndOutcomes(t *testing.T) {
	backoff1 := Backoff(testSpec().Backoff, 1, "i1")
	cases := []struct {
		name      string
		prep      func(it *Item)
		out       Outcome
		wantState ItemState
		wantDue   time.Time
		failures  int
	}{
		{"succeeded", nil, Outcome{Kind: OutcomeSucceeded}, Succeeded, t0, 0},
		{"succeeded next", nil, Outcome{Kind: OutcomeSucceeded, Next: ptr(at(time.Hour))}, Scheduled, at(time.Hour), 0},
		{"failed retryable", nil, Outcome{Kind: OutcomeFailed, Retryable: true}, Scheduled, at(backoff1), 1},
		{"failed not retryable", nil, Outcome{Kind: OutcomeFailed}, Dead, t0, 0},
		{"timed out", nil, Outcome{Kind: OutcomeTimedOut}, Scheduled, at(backoff1), 1},
		{"retries left", func(it *Item) { it.s.Failures = 2 }, Outcome{Kind: OutcomeTimedOut}, Scheduled, at(Backoff(testSpec().Backoff, 3, "i1")), 3},
		{"retries spent", func(it *Item) { it.s.Failures = 3 }, Outcome{Kind: OutcomeTimedOut}, Dead, t0, 4},
		{"yielded", nil, Outcome{Kind: OutcomeYielded}, Scheduled, t0, 0},
		{"yielded resets failures", func(it *Item) { it.s.Failures = 2 }, Outcome{Kind: OutcomeYielded}, Scheduled, t0, 0},
		{"parked", nil, Outcome{Kind: OutcomeParked}, Parked, t0, 0},
		{"parked with a deadline", nil, Outcome{Kind: OutcomeParked, Next: ptr(at(2 * time.Minute))}, Scheduled, at(2 * time.Minute), 0},
		{"cancelled", nil, Outcome{Kind: OutcomeCancelled}, Cancelled, t0, 0},
		{"parked after wake", wakeAt(at(time.Minute)), Outcome{Kind: OutcomeParked}, Scheduled, at(time.Minute), 0},
		{"succeeded after wake", wakeAt(at(time.Minute)), Outcome{Kind: OutcomeSucceeded}, Scheduled, at(time.Minute), 0},
		{"next earlier than rerun", wakeAt(at(time.Hour)), Outcome{Kind: OutcomeSucceeded, Next: ptr(at(time.Minute))}, Scheduled, at(time.Minute), 0},
		{"rerun earlier than next", wakeAt(at(time.Minute)), Outcome{Kind: OutcomeSucceeded, Next: ptr(at(time.Hour))}, Scheduled, at(time.Minute), 0},
		{"reschedule running", func(it *Item) { it.Reschedule(at(time.Hour)) }, Outcome{Kind: OutcomeParked}, Scheduled, at(time.Hour), 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			it := newRunning(t)
			if c.prep != nil {
				c.prep(it)
			}
			evs, err := it.End(lease(1), c.out, t0)
			if err != nil {
				t.Fatal(err)
			}
			if it.State() != c.wantState || it.s.Failures != c.failures {
				t.Fatalf("state %v failures %d, want %v %d", it.State(), it.s.Failures, c.wantState, c.failures)
			}
			if c.wantState == Scheduled && !it.Due().Equal(c.wantDue) {
				t.Fatalf("due %v, want %v", it.Due(), c.wantDue)
			}
			ended := evs[0].(AttemptEnded)
			if ended.Lease != lease(1) || ended.No != 1 || ended.NextState != c.wantState {
				t.Fatalf("ended %+v", ended)
			}
			term, terminated := evs[len(evs)-1].(ItemTerminated)
			if terminated != c.wantState.Terminal() {
				t.Fatalf("terminated event %v for %v", terminated, c.wantState)
			}
			if want := terminated && c.out.Kind == OutcomeTimedOut; term.TimedOut != want {
				t.Fatalf("terminated TimedOut %v, want %v", term.TimedOut, want)
			}
		})
	}
}

func wakeAt(when time.Time) func(*Item) {
	return func(it *Item) { it.Wake(when) }
}

func TestEndRejects(t *testing.T) {
	cases := []struct {
		name  string
		lease func() (int64, string)
		out   Outcome
		want  error
	}{
		{"zombie gen", func() (int64, string) { return 0, "work:i1" }, Outcome{Kind: OutcomeSucceeded}, ErrStaleAttempt},
		{"newer gen", func() (int64, string) { return 2, "work:i1" }, Outcome{Kind: OutcomeSucceeded}, ErrStaleAttempt},
		{"other key", func() (int64, string) { return 1, "work:x" }, Outcome{Kind: OutcomeSucceeded}, ErrFenceMismatch},
		{"abandoned", func() (int64, string) { return 1, "work:i1" }, Outcome{Kind: OutcomeAbandoned}, ErrInvalidOutcome},
		{"next with yielded", func() (int64, string) { return 1, "work:i1" }, Outcome{Kind: OutcomeYielded, Next: ptr(t0)}, ErrInvalidOutcome},
		{"unknown kind", func() (int64, string) { return 1, "work:i1" }, Outcome{}, ErrInvalidOutcome},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			it := newRunning(t)
			gen, key := c.lease()
			l := lease(gen)
			l.Key = key
			if _, err := it.End(l, c.out, t0); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if it.State() != Running {
				t.Fatalf("state changed to %v", it.State())
			}
		})
	}
}

func TestAttemptEndedByWork(t *testing.T) {
	cases := []struct {
		name string
		kind OutcomeKind
		next ItemState
		want bool
	}{
		{"handler success", OutcomeSucceeded, Succeeded, false},
		{"handler yield", OutcomeYielded, Scheduled, false},
		{"handler park", OutcomeParked, Parked, false},
		{"handler retryable failure", OutcomeFailed, Scheduled, false},
		{"handler cancel", OutcomeCancelled, Cancelled, false},
		{"takeover", OutcomeAbandoned, Scheduled, true},
		{"timeout", OutcomeTimedOut, Scheduled, true},
		{"budget spent", OutcomeFailed, Dead, true},
	}
	for _, c := range cases {
		e := AttemptEnded{Outcome: Outcome{Kind: c.kind}, NextState: c.next}
		if got := e.ByWork(); got != c.want {
			t.Errorf("%s: ByWork = %v, want %v", c.name, got, c.want)
		}
	}
}
