package data_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// testServiceEndTree: when a root ends, its live foreground children end
// in the same Tx: a tool whose driver is gone ends interrupted under its
// own exec key, a delegated run with a work item takes the stop path
// (stopping, its item voided). A tool whose exec key is still held fails
// that Tx and nothing ends; once the key is free the retry ends both.
func testServiceEndTree(t *testing.T, e *env) {
	root, rl := startRun(t, e)
	rx, _ := get(t, e, root)
	child := func(kind domain.Kind, work workdomain.ItemID) (kernel.ExecID, *kernel.LeaseRef) {
		id := newID(string(kind))
		// A delegated run writes a branch of its own; the others write the
		// root's.
		b := rx.Placement().Branch
		if kind == domain.KindRun {
			b += "-" + kernel.BranchID(id)
		}
		_, l, err := e.svc.Start(bg, app.StartCmd{ID: id, Kind: kind, Parent: root, Delivery: domain.Foreground,
			Work: work, Owner: "o1", Branch: b, RootRun: rx.Placement().RootRun})
		must(t, "start child", err)
		return id, l
	}
	tool, tl := child(domain.KindTool, "")
	deleg := workdomain.ItemID(newID("w"))
	run, _ := child(domain.KindRun, deleg)
	a, err := e.svc.OpenAttempt(bg, root, rl, 1, false, nil)
	must(t, "open root", err)

	err = e.svc.End(bg, a, domain.Outcome{Status: domain.Completed}, domain.ResultRef{})
	wantErr(t, "end with the tool's driver alive", err, app.ErrLeaseHeld)
	for _, id := range []kernel.ExecID{root, tool, run} {
		if x, _ := get(t, e, id); x.IsEnded() || x.State() == domain.StateStopping {
			t.Fatalf("%s %s after the failed end", id, x.State())
		}
	}
	must(t, "driver gone", do(t, e, func(u app.Unit) error { return e.db.Leases().Release(u.Tx(), *tl) }))
	must(t, "retry", e.svc.End(bg, a, domain.Outcome{Status: domain.Completed}, domain.ResultRef{}))
	if x, _ := get(t, e, tool); !x.IsEnded() || x.Outcome().Status != domain.Interrupted || x.Outcome().Reason != "run ended" {
		t.Fatalf("tool after the retry: %s %+v", x.State(), x.Outcome())
	}
	// The retry closed the tool's stream under a fresh gen of its exec key,
	// which is let go again.
	var toolChunks []domain.Chunk
	var leases []store.LeaseInfo
	must(t, "read the tool", do(t, e, func(u app.Unit) error {
		var err error
		if toolChunks, err = u.Stream().ReadRange(bg, tool, 1, 100); err != nil {
			return err
		}
		leases, err = e.db.Leases().Get(u.Tx(), kernel.ExecFenceKey(tool))
		return err
	}))
	if len(toolChunks) == 0 || toolChunks[0].Gen <= tl.Gen {
		t.Fatalf("tool closed under %+v, want a gen after %d", toolChunks, tl.Gen)
	}
	for _, l := range leases {
		if l.Live {
			t.Fatalf("the tool's exec key is still held after its end: %+v", l)
		}
	}
	if x, _ := get(t, e, run); x.State() != domain.StateStopping || x.CancelReason() != domain.ParentCascade {
		t.Fatalf("delegated run after the end: %s %s", x.State(), x.CancelReason())
	}
	e.work.mu.Lock()
	cancelled := slices.Clone(e.work.cancelled)
	e.work.mu.Unlock()
	if !slices.Equal(cancelled, []workdomain.ItemID{deleg}) {
		t.Fatalf("work voided %v, want [%s]", cancelled, deleg)
	}
}

// testServiceCancelIdempotent: a repeated cancel answers the same state,
// and once the execution ended its terminal outcome and the released exec
// key takes no more writes. app.TestCancelEndedIsIdempotent has the other
// half: an ended execution's cancel touches no work item.
func testServiceCancelIdempotent(t *testing.T, e *env) {
	id, lease := startRoot(t, e, domain.KindTool, "")
	cancel := func() app.CancelResult {
		res, err := e.svc.Cancel(bg, app.CancelCmd{Owner: "o1", ID: id, Reason: domain.UserStop})
		must(t, "cancel", err)
		return res
	}
	for range 2 {
		if res := cancel(); res.Early || res.State != domain.StateStopping {
			t.Fatalf("cancel: %+v", res)
		}
	}
	a, err := e.svc.OpenAttempt(bg, id, *lease, 0, false, nil)
	must(t, "open a cancelled execution", err)
	if !a.CancelRequested || a.Err() != nil {
		t.Fatalf("open stopping attempt: cancel=%v err=%v", a.CancelRequested, a.Err())
	}
	must(t, "end cancelled execution", e.svc.End(bg, a, domain.Outcome{Status: domain.Cancelled, Reason: string(domain.UserStop)}, domain.ResultRef{}))
	wantErr(t, "its attempt is closed", a.Err(), app.ErrAttemptClosed)
	if res := cancel(); res.State != domain.StateDelivered || res.Outcome.Status != domain.Cancelled {
		t.Fatalf("cancel after end: %+v", res)
	}
	err = appendChunks(t, e, id, 2, *lease, data(3, lease.Gen, 1, "x"))
	if !errors.Is(err, store.ErrLeaseLost) {
		t.Fatalf("append after the end released the exec key: %v", err)
	}
}
