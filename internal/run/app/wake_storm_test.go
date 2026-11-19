package app_test

import (
	"fmt"
	"sync"
	"testing"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store/storetest"
)

// One wake admission claims at most a batch, so each burst is one batch:
// four pools race to wake the branch and every input is claimed once.
func TestWakeStorm(t *testing.T) {
	const bursts, batch = 10, inboxdomain.ClaimBatch
	var redos storetest.Redos
	procs := pgProcesses(t, 4, &redos)
	r := procs[0]
	w := r.idle(t, "wake")
	before := r.runCount(t)
	seen := map[inboxdomain.ItemID]bool{}
	for burst := range bursts {
		var wg sync.WaitGroup
		errs := make([]error, batch)
		for worker, p := range procs {
			wg.Go(func() {
				for i := worker; i < len(errs); i += len(procs) {
					key := fmt.Sprintf("input-%d", burst*batch+i)
					if i < 5 {
						_, errs[i] = p.admission().Send(t.Context(), p1, runapp.SendInput{Branch: w.Branch, Key: rundomain.AdmitKey(key), Message: text(key), Queue: true})
					} else {
						errs[i] = p.enqueueNotice(w.Branch, key)
					}
				}
			})
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("input %d: %v", i, err)
			}
		}
		wakeErrs := make([]error, len(procs))
		for i, p := range procs {
			wg.Go(func() {
				wakeErrs[i] = p.wakes().WakeOnFacts(t.Context(), runapp.WakeJob{Kind: runapp.WakeBranch, Owner: owner, Branch: w.Branch}, fmt.Sprintf("wake-%d-%d", burst, i))
			})
		}
		wg.Wait()
		for _, err := range wakeErrs {
			if err != nil {
				t.Fatal(err)
			}
		}
		active, err := r.Runs.Active(t.Context(), w.Branch)
		if err != nil || active == nil || r.runCount(t) != before+burst+1 {
			t.Fatalf("wake run %+v: %v; admitted %d", active, err, r.runCount(t)-before)
		}
		claimed, err := r.Stores.Inbox.Claimed(t.Context(), active.ID)
		if err != nil || len(claimed) != batch {
			t.Fatalf("claimed %d, %v", len(claimed), err)
		}
		for _, it := range claimed {
			if seen[it.ID()] {
				t.Fatalf("claimed twice: %s", it.ID())
			}
			seen[it.ID()] = true
		}
		if pending, err := r.Inbox.Queue(t.Context(), owner, w.Branch); err != nil || len(pending) != 0 {
			t.Fatalf("pending %d, %v", len(pending), err)
		}
		checkAdmissionUniqueness(t, r.DB)
		lease := r.lease(t, active.ID)
		if err := r.EndRun(t.Context(), endPlan(t, r.fx, active.ID, lease, rundomain.Completed())); err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) != bursts*batch {
		t.Fatalf("claimed %d unique inputs", len(seen))
	}
	if redos.Counts().Deadlock != 0 {
		t.Fatalf("deadlocks %+v", redos.Counts())
	}
}
