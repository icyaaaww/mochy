package app_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

func TestAdmissionStormPG(t *testing.T) {
	var redos storetest.Redos
	procs := pgProcesses(t, 4, &redos)
	r := procs[0]
	branches := make([]kernel.BranchID, 8)
	for i := range branches {
		branches[i] = r.idle(t, fmt.Sprintf("storm-%d", i)).Branch
	}
	stops := make([]*runapp.StopByKey, len(procs))
	for i, p := range procs {
		stops[i] = runapp.NewStopByKey(p.Runs, inboxapp.NewWithdrawItem(p.Stores.InboxDeps()).Do, p.Exec)
	}
	// stormOp is operation kind pair%6 of pair, on process p. Operations of
	// one pair share an admit key and run on different pools at once.
	stormOp := func(p *rig, stop *runapp.StopByKey, pair int) (runapp.AdmitOutput, error) {
		key := rundomain.AdmitKey(fmt.Sprintf("op-%d", pair))
		branch := branches[pair%len(branches)]
		in := runapp.SendInput{Branch: branch, Key: key, Message: text("turn " + string(key))}
		switch pair % 6 {
		case 0, 1:
			return p.admission().Send(t.Context(), p1, in)
		case 2:
			return p.sendNow().Do(t.Context(), p1, in)
		case 3:
			return p.admission().ContinueRun(t.Context(), p1, branch, key)
		case 4:
			return runapp.AdmitOutput{}, stop.Do(t.Context(), p1, rundomain.AdmitKey(fmt.Sprintf("op-%d", pair-3)))
		}
		return p.admission().Regenerate(t.Context(), p1, runapp.RegenerateInput{Branch: branch, Key: key})
	}
	const operations = 2000
	successes := make([]int, 6)
	lost := 0
	for batch := range operations / 40 {
		errs := make([]error, 40)
		var wg sync.WaitGroup
		for worker, p := range procs {
			wg.Go(func() {
				for j := worker; j < 40; j += len(procs) {
					_, errs[j] = stormOp(p, stops[worker], (batch*40+j)/2)
				}
			})
		}
		wg.Wait()
		for j, err := range errs {
			pair := (batch*40 + j) / 2
			switch {
			case err == nil:
				successes[pair%6]++
			case errors.Is(err, runapp.ErrAdmitKeyTaken):
				// A continue pair loses its one retry in this order (traced with a
				// probe in admit, 30 runs): the first pass finds the slot held by
				// another pair's run, a stop of that run frees it, and the second
				// pass races the twin on another pool for the key. The loser is a
				// 409 the client retries; the retry replays the winner.
				lost++
				out, err := stormOp(r, stops[0], pair)
				if err != nil || !out.Replayed {
					t.Fatalf("operation %d: retry after a lost key race: %+v, %v", batch*40+j, out, err)
				}
			case !errors.Is(err, rundomain.ErrRunCancelled) && !errors.Is(err, rundomain.ErrSlotBusy) && !errors.Is(err, rundomain.ErrNotContinuable) && !errors.Is(err, rundomain.ErrReceiptDelivered):
				t.Fatalf("operation %d: %v", batch*40+j, err)
			}
		}
		checkAdmissionUniqueness(t, r.DB)
		// Retire each burst before the next one. Every queued receipt is withdrawn
		// through its public use case, and every admitted run releases its writer.
		for _, branch := range branches {
			pending, err := r.Inbox.Queue(t.Context(), owner, branch)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range pending {
				if err := inboxapp.NewWithdrawItem(r.Stores.InboxDeps()).Do(t.Context(), p1, item.ID()); err != nil {
					t.Fatal(err)
				}
			}
		}
		active, err := r.Runs.ListActive(t.Context(), owner)
		if err != nil {
			t.Fatal(err)
		}
		for _, run := range active {
			lease := r.lease(t, run.ID)
			outcome := rundomain.Failed("internal_error")
			if run.Stopping() {
				outcome = rundomain.Stopped()
			}
			if err := r.EndRun(t.Context(), endPlan(t, r.fx, run.ID, lease, outcome)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if redos.Counts().Deadlock != 0 {
		t.Fatalf("deadlocks %d", redos.Counts().Deadlock)
	}
	for op, n := range successes {
		if n == 0 {
			t.Errorf("operation kind %d never succeeded", op)
		}
	}
	var pending, running, receipts int
	err := r.DB.Read(t.Context(), func(_ context.Context, s store.Snapshot) error {
		return query.Of(s).QueryRow(`SELECT
 (SELECT COUNT(*) FROM inbox_items WHERE state <> 'withdrawn'),
 (SELECT COUNT(*) FROM work_items WHERE state = ?),
 (SELECT COUNT(*) FROM inbox_items)`, int(workdomain.Running)).Scan(&pending, &running, &receipts)
	})
	if err != nil || pending != 0 || running != 0 || receipts == 0 {
		t.Fatalf("unfinished receipts=%d work=%d total receipts=%d: %v", pending, running, receipts, err)
	}
	t.Logf("2000 operations across four pools: successes %v; lost key races %d; withdrawn receipts %d", successes, lost, receipts)
}

func checkAdmissionUniqueness(t *testing.T, db store.DB) {
	t.Helper()
	var writers, keys int
	err := db.Read(t.Context(), func(_ context.Context, s store.Snapshot) error {
		return query.Of(s).QueryRow(`SELECT
 (SELECT COUNT(*) FROM (SELECT branch FROM execution_executions WHERE kind='run' AND state IN ('live','stopping') GROUP BY branch HAVING COUNT(*) > 1) b),
 (SELECT COUNT(*) FROM (SELECT owner,admit_key FROM execution_runs GROUP BY owner,admit_key HAVING COUNT(*) > 1) k)`).Scan(&writers, &keys)
	})
	if err != nil || writers != 0 || keys != 0 {
		t.Fatalf("duplicate writers=%d admit keys=%d: %v", writers, keys, err)
	}
}
