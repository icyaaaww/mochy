package domain

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

func TestSetDelivery(t *testing.T) {
	type setup func(t *testing.T) (e, parent *Execution)
	live := func(t *testing.T) (*Execution, *Execution) {
		root := newRoot(t)
		return newTool(t, "t1", root), root
	}
	tests := []struct {
		name        string
		setup       setup
		d           Delivery
		work        workdomain.ItemID
		want        error
		wantChanged bool
		wantHandoff bool
	}{
		{"fg to bg binds work", live, Background, "w1", nil, true, true},
		{"fg to fg is a no-op", live, Foreground, "", nil, false, false},
		{"bg needs a work item", live, Background, "", ErrWorkItemRequired, false, false},
		{"bg to fg is irreversible", func(t *testing.T) (*Execution, *Execution) {
			e, p := live(t)
			e.SetDelivery(p, Background, "w1")
			return e, p
		}, Foreground, "", ErrDeliveryIrreversible, false, false},
		{"bg again is idempotent", func(t *testing.T) (*Execution, *Execution) {
			e, p := live(t)
			e.SetDelivery(p, Background, "w1")
			return e, p
		}, Background, "w1", nil, false, false},
		{"other work item", func(t *testing.T) (*Execution, *Execution) {
			e, p := live(t)
			e.SetDelivery(p, Background, "w1")
			return e, p
		}, Background, "w2", ErrWorkItemBound, false, false},
		{"bound work without handoff", func(t *testing.T) (*Execution, *Execution) {
			root := newRoot(t)
			e, _, _ := Start("d1", KindRun, root, place, Foreground, Driver{Work: "wd", FenceKey: kernel.WriterKey("b2")}, nil, Label{})
			return e, root
		}, Background, "", nil, true, false},
		{"cancelling", func(t *testing.T) (*Execution, *Execution) {
			e, p := live(t)
			e.RequestCancel(UserStop, time.Time{})
			return e, p
		}, Background, "w1", ErrCancelRequested, false, false},
		{"ended", func(t *testing.T) (*Execution, *Execution) {
			e, p := live(t)
			h, l := opened(t, e, 1, 0)
			endNow(t, e, h, l, Outcome{Status: Completed})
			return e, p
		}, Background, "w1", ErrAlreadyEnded, false, false},
		{"parent ended", func(t *testing.T) (*Execution, *Execution) {
			e, p := live(t)
			h, l := opened(t, p, 1, 1)
			endNow(t, p, h, l, Outcome{Status: Completed})
			return e, p
		}, Background, "w1", ErrParentEnded, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e, p := tc.setup(t)
			ev, changed, err := e.SetDelivery(p, tc.d, tc.work)
			wantErr(t, err, tc.want)
			if changed != tc.wantChanged || ev.Handoff != tc.wantHandoff {
				t.Fatalf("changed = %v handoff = %v, want %v %v", changed, ev.Handoff, tc.wantChanged, tc.wantHandoff)
			}
			if changed && (e.Delivery() != Background || e.Work() == "") {
				t.Fatalf("delivery = %s work = %q", e.Delivery(), e.Work())
			}
		})
	}
}

func TestStateMachine(t *testing.T) {
	root := newRoot(t)
	e := newTool(t, "t1", root)
	if _, changed, _ := e.RequestCancel(UserStop, time.Time{}); !changed || e.State() != StateStopping {
		t.Fatalf("Live -> CancelRequested: state %s", e.State())
	}
	if _, changed, _ := e.RequestCancel(Superseded, time.Time{}); changed || e.CancelReason() != UserStop {
		t.Fatalf("second cancel changed = %v reason = %s", changed, e.CancelReason())
	}
	if _, err := e.ClaimDelivery(root, ToParent); err == nil {
		t.Fatal("claim before end accepted")
	}
	h, l := opened(t, e, 1, 0)
	if e.IsEnded() || e.State() != StateStopping {
		t.Fatalf("after opening stopping attempt: state %s", e.State())
	}
	endNow(t, e, h, l, Outcome{Status: Cancelled, Reason: string(UserStop)})
	if !e.IsEnded() || e.Outcome().Status != Cancelled {
		t.Fatalf("after ending cancelled execution: state %s outcome %+v", e.State(), e.Outcome())
	}
	if _, changed, _ := e.RequestCancel(UserStop, time.Time{}); changed {
		t.Fatal("cancel after end changed state")
	}
	if _, err := e.End(h, l, Outcome{Status: Completed}, ResultRef{}, t0); err == nil {
		t.Fatal("second End accepted")
	}
	if _, err := e.ClaimDelivery(root, ToNone); err == nil {
		t.Fatal("wrong route accepted")
	}
	if _, err := e.ClaimDelivery(root, ToParent); err != nil {
		t.Fatalf("ClaimDelivery: %v", err)
	}
	if _, ok := PurgeableAt(e); !ok {
		t.Fatal("delivered execution not purgeable")
	}
	_, err := e.ClaimDelivery(root, ToParent)
	wantErr(t, err, ErrAlreadyDelivered)
}

func TestEndFencing(t *testing.T) {
	e := newTool(t, "t1", newRoot(t))
	h, l := opened(t, e, 2, 0)
	s, _ := Seal(h, e.FenceKey(), l, Outcome{Status: Completed})
	sealed := h.Apply(s)
	tests := []struct {
		name  string
		lease kernel.LeaseRef
		head  StreamHead
		o     Outcome
		want  error
	}{
		{"wrong key", kernel.LeaseRef{Key: kernel.WriterKey("b1"), Gen: 2}, sealed, Outcome{Status: Completed}, ErrFenceMismatch},
		{"zombie gen", kernel.LeaseRef{Key: l.Key, Gen: 1}, sealed, Outcome{Status: Completed}, ErrStaleGen},
		{"unsealed", l, h, Outcome{Status: Completed}, ErrInvalidExecution},
		{"bad outcome", l, sealed, Outcome{Status: "meh"}, ErrInvalidOutcome},
		{"timed out is valid", l, sealed, Outcome{Status: TimedOut, FailureKind: "internal"}, nil},
		{"again", l, sealed, Outcome{Status: Completed}, ErrAlreadyEnded},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := e.End(tc.head, tc.lease, tc.o, ResultRef{}, t0)
			wantErr(t, err, tc.want)
		})
	}
}

// The model's own stop (ModelStop) shows the end it causes: that end is
// ResultShown, an end the stop did not cause is not, and KeepNotice turns a
// stop that could not show the end back into the user's, once.
func TestModelResultShownItsEnd(t *testing.T) {
	cancelled, completed := Outcome{Status: Cancelled}, Outcome{Status: Completed}
	for _, c := range []struct {
		name   string
		reason CancelReason
		keep   bool
		o      Outcome
		shows  bool
	}{
		{"model stop ends it", ModelStop, false, cancelled, true},
		{"model stop, the call failed first", ModelStop, false, Outcome{Status: Failed}, false},
		{"model stop kept for a notice", ModelStop, true, cancelled, false},
		{"user stop", UserStop, false, cancelled, false},
		{"no stop", "", false, completed, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newTool(t, "t1", newRoot(t))
			if c.reason != "" {
				if _, _, err := e.RequestCancel(c.reason, time.Time{}); err != nil {
					t.Fatal(err)
				}
			}
			if c.keep {
				if !e.KeepNotice() || e.CancelReason() != UserStop || e.KeepNotice() {
					t.Fatalf("KeepNotice: reason %s, want user_stop once", e.CancelReason())
				}
			}
			if got := e.ResultShown(c.o); got != c.shows {
				t.Fatalf("ResultShown = %v, want %v", got, c.shows)
			}
		})
	}
	if e := newTool(t, "t2", newRoot(t)); e.KeepNotice() {
		t.Fatal("KeepNotice changed an execution nobody stopped")
	}
	if err := ModelStop.Stop(); !errors.Is(err, ErrStopped) || StoppedBy(err) != ModelStop {
		t.Fatalf("ModelStop stops with %v, want a stop that says it was the model's", err)
	}
	if ModelStop.IsUserStop() {
		t.Fatal("ModelStop withdraws queued turns")
	}
}

// Every cancel reason's stop cause says which reason it was, wrapped and
// as a ctx cause, so an end that read no record still tells the user's
// stop from the others; anything that is not a stop says none.
func TestStoppedBy(t *testing.T) {
	for _, r := range []CancelReason{UserStop, ModelStop, Deleted, Superseded, ParentCascade} {
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(r.Stop())
		for _, err := range []error{r.Stop(), fmt.Errorf("x: %w", r.Stop()), context.Cause(ctx)} {
			if got := StoppedBy(err); got != r {
				t.Errorf("StoppedBy(%v) = %q, want %q", err, got, r)
			}
		}
	}
	for _, err := range []error{nil, context.Canceled, ErrStopped, errors.New("stopped (user)")} {
		if got := StoppedBy(err); got != "" {
			t.Errorf("StoppedBy(%v) = %q, want none", err, got)
		}
	}
}
