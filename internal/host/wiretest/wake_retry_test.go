package wiretest

import (
	"github.com/mochyai/mochy/internal/host/wire"
	"testing"
	"time"

	runapp "github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// TestWakeRetriesUntilStoreRecovers (17-added-restrictions P2 wake row):
// the old inbox wake loop retried a failed branch every 30s without limit
// (910e189 internal/service/inbox.go:282-310, :364-378;
// internal/data/inbox_repo.go:247). A run.wake that fails ten times in a
// row stays Scheduled no more than 30s out, and once the store recovers the
// next attempt wakes the branch.
func TestWakeRetriesUntilStoreRecovers(t *testing.T) {
	t.Parallel()
	matrix.Run(t, wire.Migrations(), func(t *testing.T, db store.DB) {
		f := &jobsFake{err: errBoom}
		r := newRig(t, db, f.jobs())
		payload, err := runapp.EncodeWake(runapp.WakeJob{Kind: runapp.WakeBranch, Owner: "o1", Branch: "b1"})
		if err != nil {
			t.Fatal(err)
		}
		id := r.enqueue(t, runapp.KindWake, payload)
		p := workapp.NewProcess(db.Process(), workapp.Options{})
		for n := 1; n <= 10; n++ {
			waitDone(t, r.run(t, p, id))
			s := r.item(t, id).Snapshot()
			if s.State != workdomain.Scheduled || s.Failures != n {
				t.Fatalf("after failure %d: state %v failures %d, want Scheduled with %d", n, s.State, s.Failures, n)
			}
			if wait := s.Due.Sub(r.clock.Now()); wait > 30*time.Second {
				t.Fatalf("after failure %d the retry waits %v, beyond the old 30s", n, wait)
			}
			r.clock.AdvanceTo(s.Due)
		}
		f.err = nil
		waitDone(t, r.run(t, p, id))
		if st := r.item(t, id).State(); st != workdomain.Succeeded {
			t.Fatalf("state after recovery %v, want Succeeded", st)
		}
		if got := f.calls[len(f.calls)-1]; got != "wake b1 "+string(id) {
			t.Errorf("last call %q, want the branch wake", got)
		}
	})
}
