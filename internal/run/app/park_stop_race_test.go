package app_test

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loop "github.com/mochyai/mochy/internal/run/app/loop"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// A parent's park admits its children while a user stop cancels the
// parent on another pool. Whichever commits first, no child outlives the
// ended parent: each is either never admitted or ended cancelled by the
// parent's cascade.
func TestParkAdmitRacesParentStop(t *testing.T) {
	var redos storetest.Redos
	procs := pgProcesses(t, 2, &redos)
	r, peer := procs[0], procs[1]
	for i := range 50 {
		w := answered(t, r.fx, fmt.Sprintf("ps%d", i))
		park := delegationPark(t, w.Ref.Run, "a", "b", "c")
		r.drive = func(loop.DriveInput) (loop.DriveResult, error) { return park, nil }
		var attemptErr, stopErr error
		var wg sync.WaitGroup
		wg.Go(func() {
			_, attemptErr = r.attempts().RunAttempt(t.Context(), runapp.Attempt{Run: w.Ref.Run, Owner: owner, Lease: w.Ref.Lease})
		})
		wg.Go(func() {
			_, stopErr = peer.Exec.Cancel(t.Context(), execapp.CancelCmd{Owner: owner, ID: w.Exec, Reason: execdomain.UserStop})
		})
		wg.Wait()
		if attemptErr != nil || stopErr != nil {
			t.Fatalf("round %d: park %v, stop %v", i, attemptErr, stopErr)
		}
		if !r.run(t, w.Ref.Run).Ended() {
			if err := r.EndRun(t.Context(), endPlan(t, r.fx, w.Ref.Run, w.Ref.Lease, rundomain.Stopped())); err != nil {
				t.Fatal(err)
			}
		}
		wantChildrenCascaded(t, r, park, fmt.Sprintf("round %d", i))
	}
	if redos.Counts().Deadlock != 0 {
		t.Fatalf("deadlocks %+v", redos.Counts())
	}
}

// wantChildrenCascaded fails unless each child the park named is either
// never admitted or ended cancelled by its parent's end.
func wantChildrenCascaded(t *testing.T, r *rig, park loop.DriveResult, at string) {
	t.Helper()
	for _, d := range park.Outcome.Delegations {
		child, err := r.Runs.Get(t.Context(), kernel.RunOf(d.Exec))
		if errors.Is(err, rundomain.ErrRunNotFound) {
			continue
		}
		if err != nil || !child.Ended() || child.Outcome.Status != execdomain.Cancelled {
			t.Fatalf("%s: child %+v, %v", at, child, err)
		}
		if reason := execution(t, r.fx, d.Exec).CancelReason(); reason != execdomain.ParentCascade {
			t.Fatalf("%s: child cancel reason %s", at, reason)
		}
	}
}

// Both orders of the race above, one after the other: a park that commits
// before the stop leaves live children for the parent's end to cancel; a
// park after it admits none, or children born stopping.
func TestParentEndCancelsItsChildrenInEveryOrder(t *testing.T) {
	t.Parallel()
	for _, order := range []string{"park then stop", "stop then park"} {
		t.Run(order, func(t *testing.T) {
			matrix.Run(t, migrations, func(t *testing.T, db store.DB) {
				// The work hooks end the children a stopped parent voids.
				r := newRig(t, newDepsWired(t, db))
				w := answered(t, r.fx, "ordered")
				park := delegationPark(t, w.Ref.Run, "a", "b", "c")
				r.drive = func(loop.DriveInput) (loop.DriveResult, error) { return park, nil }
				attempt := func() {
					if _, err := r.attempts().RunAttempt(t.Context(), runapp.Attempt{Run: w.Ref.Run, Owner: owner, Lease: w.Ref.Lease}); err != nil {
						t.Fatalf("park: %v", err)
					}
				}
				stop := func() {
					if _, err := r.Exec.Cancel(t.Context(), execapp.CancelCmd{Owner: owner, ID: w.Exec, Reason: execdomain.UserStop}); err != nil {
						t.Fatalf("stop: %v", err)
					}
				}
				if order == "park then stop" {
					attempt()
					stop()
				} else {
					stop()
					attempt()
				}
				if !r.run(t, w.Ref.Run).Ended() {
					if err := r.EndRun(t.Context(), endPlan(t, r.fx, w.Ref.Run, w.Ref.Lease, rundomain.Stopped())); err != nil {
						t.Fatal(err)
					}
				}
				wantChildrenCascaded(t, r, park, order)
			})
		})
	}
}
