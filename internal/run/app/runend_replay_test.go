package app_test

import (
	"testing"
	"time"

	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// TestRunEndReplayStopsAttempt: a RunEnd redone after its COMMIT landed
// unseen (here committed by a second set of services on the same DB, so
// d's OnCommit never ran) finds the run Ended; the replay still stops d's
// live root attempt, which would otherwise keep its exec key.
func TestRunEndReplayStopsAttempt(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		w, in := claimed(t, d, "1", time.Minute)
		open(t, d, w)
		a, ok := d.Exec.Live(w.Ref.Lease)
		if !ok {
			t.Fatal("no live root attempt")
		}
		p := endPlan(t, d, w.Ref.Run, in.Lease, rundomain.Completed())
		if err := newDepsAs(t, d.DB, nil).EndRun(ctx, p); err != nil {
			t.Fatal(err)
		}
		if _, ok := d.Exec.Live(w.Ref.Lease); !ok {
			t.Fatal("the unseen commit stopped d's attempt; the test needs it live")
		}
		started := time.Now()
		if err := d.Stores.EndRun(ctx, p); err != nil {
			t.Fatalf("replay: %v", err)
		}
		select {
		case <-a.Done():
			t.Logf("stopped %v after replay", time.Since(started))
		case <-time.After(10 * time.Second):
			t.Fatal("the replay left the root attempt running")
		}
		if _, ok := d.Exec.Live(w.Ref.Lease); ok {
			t.Fatal("the root attempt is still registered")
		}
	})
}
