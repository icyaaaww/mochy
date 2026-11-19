package domain

import (
	"errors"
	"math/rand/v2"
	"reflect"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// chooser answers pick(n) with a number below n: a seeded generator for the
// long walks, the fuzz input's bytes for the fuzzer.
type chooser func(n int) int

// walk drives one Item through random commands, Claim, TakeOver, End, Wake,
// Reschedule and Void, valid and refused alike, and holds it to the item
// invariants of 03-context-02-work.md after every step. The commands that
// the invariants about the cancel flag (7, 8) once covered no longer exist:
// work keeps no business cancel, so Void is the only way out of Scheduled
// but Claim.
type walk struct {
	t     *testing.T
	pick  chooser
	it    *Item
	now   time.Time
	gen   int64 // the highest gen handed to a command that took
	ended []AttemptNo
}

func newWalk(t *testing.T, pick chooser) *walk {
	t.Helper()
	it, _, err := NewItem("i1", "k", "dk", []byte("p"), t0, testSpec())
	if err != nil {
		t.Fatal(err)
	}
	return &walk{t: t, pick: pick, it: it, now: t0}
}

// when is a time around now, never zero.
func (w *walk) when() time.Time {
	return w.now.Add(time.Duration(w.pick(120)-30) * 10 * time.Second)
}

func (w *walk) outcome() Outcome {
	next := func() *time.Time { at := w.when(); return &at }
	switch w.pick(11) {
	case 0:
		return Outcome{Kind: OutcomeSucceeded}
	case 1:
		return Outcome{Kind: OutcomeSucceeded, Next: next()}
	case 2:
		return Outcome{Kind: OutcomeParked}
	case 3:
		return Outcome{Kind: OutcomeParked, Next: next()}
	case 4:
		return Outcome{Kind: OutcomeFailed, Retryable: true}
	case 5:
		return Outcome{Kind: OutcomeFailed}
	case 6:
		return Outcome{Kind: OutcomeYielded}
	case 7:
		return Outcome{Kind: OutcomeCancelled}
	case 8:
		return Outcome{Kind: OutcomeTimedOut}
	case 9:
		return Outcome{Kind: OutcomeYielded, Next: next()} // Next is for Succeeded and Parked
	}
	return Outcome{Kind: OutcomeAbandoned} // recorded only by a takeover
}

// run takes n steps.
func (w *walk) run(n int) {
	for range n {
		w.step()
	}
}

func (w *walk) step() {
	t := w.t
	t.Helper()
	before := w.it.Snapshot()
	w.now = w.now.Add(time.Duration(w.pick(60)) * time.Second)
	fence := before.FenceKey
	var (
		err, want error
		evs       []Event
		cmd       = w.pick(9)
		gen       int64
		out       Outcome
		at        time.Time
	)
	switch cmd {
	case 0, 1: // Claim; 1 with a gen that is not above the last attempt's
		gen = w.gen + 1
		if cmd == 1 {
			gen = before.LastGen
		}
		switch {
		case before.State.Terminal():
			want = ErrTerminal
		case before.State != Scheduled:
			want = ErrNotClaimable
		case before.Due.After(w.now):
			want = ErrNotDue
		case gen <= before.LastGen:
			want = ErrStaleAttempt
		}
		var ev AttemptStarted
		ev, err = w.it.Claim(kernel.LeaseRef{Key: fence, Gen: gen}, "h", w.now)
		if err == nil {
			evs = []Event{ev}
		}
	case 2, 3: // TakeOver; 3 with a gen that is not above the attempt's
		gen = w.gen + 1
		if cmd == 3 {
			gen = w.gen
		}
		switch {
		case before.State.Terminal():
			want = ErrTerminal
		case before.State != Running:
			want = ErrNotClaimable
		case gen <= before.Attempt.Lease.Gen:
			want = ErrStaleAttempt
		}
		evs, err = w.it.TakeOver(kernel.LeaseRef{Key: fence, Gen: gen}, "h", w.now)
	case 4, 5: // End; 5 under a lease that is not the attempt's
		l := kernel.LeaseRef{Key: fence, Gen: w.gen}
		if before.Attempt != nil {
			l = before.Attempt.Lease
		}
		if cmd == 5 {
			if w.pick(2) == 0 {
				l.Key = "other"
			} else {
				l.Gen++
			}
		}
		out = w.outcome()
		switch {
		case before.State.Terminal():
			want = ErrTerminal
		case before.State != Running:
			want = ErrStaleAttempt
		case l.Key != fence:
			want = ErrFenceMismatch
		case l.Gen != before.Attempt.Lease.Gen:
			want = ErrStaleAttempt
		case ValidateOutcome(out) != nil:
			want = ErrInvalidOutcome
		}
		evs, err = w.it.End(l, out, w.now)
	case 6:
		at = w.when()
		if before.State.Terminal() {
			want = ErrTerminal
		}
		_, err = w.it.Wake(at)
	case 7:
		at = w.when()
		if before.State.Terminal() {
			want = ErrTerminal
		}
		_, err = w.it.Reschedule(at)
	default:
		switch {
		case before.State.Terminal():
			want = ErrTerminal
		case before.State != Scheduled || before.No != 0:
			want = ErrNotVoidable
		}
		_, err = w.it.Void(w.now)
	}
	after := w.it.Snapshot()
	if !errors.Is(err, want) || (want == nil) != (err == nil) {
		t.Fatalf("command %d on a %v item (attempt %d): err = %v, want %v", cmd, before.State, before.No, err, want)
	}
	if err != nil {
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("command %d refused with %v but changed the item:\nbefore %+v\nafter  %+v", cmd, err, before, after)
		}
	} else {
		w.took(cmd, before, after, evs, gen, out, at)
	}
	w.holds(before, after)
}

// took checks what a command that succeeded did.
func (w *walk) took(cmd int, b, a ItemSnapshot, evs []Event, gen int64, out Outcome, at time.Time) {
	t := w.t
	t.Helper()
	for _, ev := range evs {
		if e, ok := ev.(AttemptEnded); ok {
			w.ended = append(w.ended, e.No)
		}
	}
	switch cmd {
	case 0, 1:
		w.gen = gen
		l := kernel.LeaseRef{Key: b.FenceKey, Gen: gen}
		if a.State != Running || a.No != b.No+1 || a.LastGen != gen || a.Attempt.Lease != l || a.Attempt.WaitGenAtClaim != a.WaitGen || !a.RerunAt.IsZero() {
			t.Fatalf("Claim: %+v, want attempt %d running under %+v", a, b.No+1, l)
		}
	case 2, 3:
		w.gen = gen
		ended, ok := evs[0].(AttemptEnded)
		if !ok || ended.Outcome.Kind != OutcomeAbandoned || ended.No != b.No || ended.Lease != b.Attempt.Lease {
			t.Fatalf("TakeOver recorded %+v, want attempt %d abandoned under its own lease %+v", evs[0], b.No, b.Attempt.Lease)
		}
		if a.Failures != b.Failures+1 {
			t.Fatalf("TakeOver: failures %d, want %d", a.Failures, b.Failures+1)
		}
		if dead := b.Failures+1 > b.Spec.MaxAttempts; dead != (a.State == Dead) || !dead && (a.State != Running || a.No != b.No+1 || a.Attempt.Lease.Gen != gen) {
			t.Fatalf("TakeOver with %d failures of %d: %v attempt %d, want Dead once the budget is spent, else attempt %d running", b.Failures, b.Spec.MaxAttempts, a.State, a.No, b.No+1)
		}
	case 4, 5:
		w.wantEnd(b, a, out)
	case 6: // Wake only moves times earlier
		if a.WaitGen != b.WaitGen+1 {
			t.Fatalf("Wake: WaitGen %d, want %d", a.WaitGen, b.WaitGen+1)
		}
		switch b.State {
		case Scheduled:
			if want := earlier(b.Due, at); !a.Due.Equal(want) || a.State != Scheduled {
				t.Fatalf("Wake of Scheduled: due %v, want min(%v, %v)", a.Due, b.Due, at)
			}
		case Parked:
			if a.State != Scheduled || !a.Due.Equal(at) {
				t.Fatalf("Wake of Parked: %v @ %v, want Scheduled @ %v", a.State, a.Due, at)
			}
		case Running:
			if want := earlier(b.RerunAt, at); !a.RerunAt.Equal(want) || a.State != Running {
				t.Fatalf("Wake of Running: rerun %v, want min(%v, %v)", a.RerunAt, b.RerunAt, at)
			}
		}
	case 7: // Reschedule sets the time exactly
		switch b.State {
		case Scheduled, Parked:
			if a.State != Scheduled || !a.Due.Equal(at) || a.WaitGen != b.WaitGen {
				t.Fatalf("Reschedule of %v: %v @ %v WaitGen %d, want Scheduled @ %v WaitGen %d", b.State, a.State, a.Due, a.WaitGen, at, b.WaitGen)
			}
		case Running:
			if a.State != Running || !a.RerunAt.Equal(at) || a.WaitGen != b.WaitGen+1 {
				t.Fatalf("Reschedule of Running: rerun %v WaitGen %d, want %v and %d", a.RerunAt, a.WaitGen, at, b.WaitGen+1)
			}
		}
	default:
		if a.State != Cancelled || !a.EndedAt.Equal(w.now) {
			t.Fatalf("Void: %v ended %v, want Cancelled now", a.State, a.EndedAt)
		}
	}
}

// wantEnd checks the state an End leaves: the retry budget, Backoff, Next
// and a rerun a Wake or Reschedule asked for during the attempt.
func (w *walk) wantEnd(b, a ItemSnapshot, out Outcome) {
	t := w.t
	t.Helper()
	spends := out.Kind == OutcomeTimedOut || out.Kind == OutcomeFailed && out.Retryable
	failures := b.Failures
	switch {
	case spends:
		failures++
	case out.Kind != OutcomeFailed:
		failures = 0
	}
	state, due := Scheduled, time.Time{}
	switch {
	case out.Kind == OutcomeCancelled:
		state = Cancelled
	case out.Kind == OutcomeFailed || out.Kind == OutcomeTimedOut:
		if !spends || failures > b.Spec.MaxAttempts {
			state = Dead
		} else {
			due = w.now.Add(Backoff(b.Spec.Backoff, failures, b.ID))
		}
	default:
		woken := b.WaitGen != b.Attempt.WaitGenAtClaim
		if out.Next != nil {
			due = *out.Next
		}
		if woken && (due.IsZero() || b.RerunAt.Before(due)) {
			due = b.RerunAt
		}
		switch {
		case !due.IsZero():
		case out.Kind == OutcomeSucceeded:
			state = Succeeded
		case out.Kind == OutcomeParked:
			state = Parked
		default:
			due = w.now // Yielded
		}
		if woken && (a.State == Parked || a.State == Succeeded) {
			t.Fatalf("a Wake or Reschedule during the attempt was lost: %v ended %v", out.Kind, a.State)
		}
	}
	if a.State != state || a.Failures != failures || state == Scheduled && !a.Due.Equal(due) {
		t.Fatalf("End %+v of attempt %d (failures %d, woken %v): %v @ %v failures %d, want %v @ %v failures %d",
			out, b.No, b.Failures, b.WaitGen != b.Attempt.WaitGenAtClaim, a.State, a.Due, a.Failures, state, due, failures)
	}
}

// holds is what stays true after every command, refused or not.
func (w *walk) holds(b, a ItemSnapshot) {
	t := w.t
	t.Helper()
	switch {
	case a.ID != b.ID || a.Kind != b.Kind || a.Key != b.Key || a.FenceKey != b.FenceKey || string(a.Payload) != string(b.Payload):
		t.Fatalf("identity changed: %+v -> %+v", b, a)
	case a.No < b.No || a.No > b.No+1 || a.LastGen < b.LastGen || a.WaitGen < b.WaitGen:
		t.Fatalf("a counter went back or jumped: No %d->%d LastGen %d->%d WaitGen %d->%d", b.No, a.No, b.LastGen, a.LastGen, b.WaitGen, a.WaitGen)
	case (a.State == Running) != (a.Attempt != nil):
		t.Fatalf("attempt set iff Running: %v with attempt %+v", a.State, a.Attempt)
	case a.Attempt != nil && (a.Attempt.No != a.No || a.Attempt.Lease.Key != a.FenceKey || a.Attempt.Lease.Gen != a.LastGen):
		t.Fatalf("attempt %+v does not match the item (No %d, gen %d)", a.Attempt, a.No, a.LastGen)
	case !a.State.Terminal() && a.Failures > a.Spec.MaxAttempts:
		t.Fatalf("%d failures of a budget of %d and still %v", a.Failures, a.Spec.MaxAttempts, a.State)
	case a.State.Terminal() && a.EndedAt.IsZero():
		t.Fatalf("%v without an end time", a.State)
	case b.State.Terminal() && !reflect.DeepEqual(a, b):
		t.Fatalf("terminal %v left or changed: %+v", b.State, a)
	}
	// Every attempt that started has ended once, in order, bar the one running.
	live := 0
	if a.State == Running {
		live = 1
	}
	if len(w.ended) != int(a.No)-live {
		t.Fatalf("%d attempts ended, attempt %d, running %v", len(w.ended), a.No, a.State == Running)
	}
	for i, no := range w.ended {
		if no != AttemptNo(i+1) {
			t.Fatalf("attempt log %v: entry %d is attempt %d", w.ended, i, no)
		}
	}
	back, err := RestoreItem(a)
	if err != nil || !reflect.DeepEqual(back.Snapshot(), a) {
		t.Fatalf("the persisted form does not restore: %v\n%+v\n%+v", err, a, back)
	}
}

// TestRandomCommandSequences (long-sequence half of the transitions table):
// 400 seeded walks of 80 commands.
func TestRandomCommandSequences(t *testing.T) {
	for seed := range uint64(400) {
		r := rand.New(rand.NewPCG(seed, 7))
		newWalk(t, r.IntN).run(80)
	}
}

// FuzzItemCommands drives the same walk from the fuzz input.
func FuzzItemCommands(f *testing.F) {
	f.Add([]byte{0, 0, 4, 2, 4, 4, 6, 7, 8})
	f.Add([]byte{0, 0, 0, 6, 0, 1, 0, 0, 4, 2, 0, 0, 3, 0, 5, 0, 0, 0, 4, 0, 6, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		i := 0
		pick := func(n int) int {
			if i >= len(data) {
				return 0
			}
			i++
			return int(data[i-1]) % n
		}
		newWalk(t, pick).run(min(len(data), 300))
	})
}
