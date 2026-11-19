package loop_test

import (
	"context"
	runapp "github.com/mochyai/mochy/internal/run/app"
	"testing"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	loopdomain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// claim acquires run's run.attempt item as work's claim does; the lease is
// the branch's WriterKey, held for the test.
func claim(t *testing.T, d fx, run kernel.RunID) workapp.AttemptInput {
	t.Helper()
	it, _, err := d.Work.Get(ctx, workapp.RefKey(runapp.KindAttempt, workdomain.DedupeKey(run)))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := itemKinds(runapp.KindAttempt)
	held, done := d.DB.Process().Hold(ctx, it.FenceKey())
	t.Cleanup(done)
	in, err := d.Work.Acquire(held, it.ID(), time.Now(), s)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

// claimed admits run id and claims its attempt; w writes at the head.
func claimed(t *testing.T, d fx, id string) (loopapp.Write, workapp.AttemptInput) {
	t.Helper()
	p := admitNew(t, d, id)
	in := claim(t, d, p.Run.ID)
	return runWrite(t, d, p.Run.ID, in.Lease), in
}

// runWrite is the write of run's attempt under lease at its branch head,
// with the run's root execution, lineage and admit key as the attempt
// pushes them down.
func runWrite(t *testing.T, d fx, run kernel.RunID, lease kernel.LeaseRef) loopapp.Write {
	t.Helper()
	var r rundomain.Record
	err := d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		r, err = d.BindRuns(tx).Get(ctx, run)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	lin := r.Lineage
	return loopapp.Write{Ref: loopdomain.AttemptRef{Run: run, Lease: lease}, Owner: r.Owner, Tree: r.Tree,
		Branch: r.Branch, Exec: r.Exec(), RootRun: lin.Root, RootBranch: lin.RootBranch, AdmitKey: string(r.AdmitKey),
		Expected: head(t, d, r.Branch)}
}

// entries reads b's raw log after seq from.
func entries(t *testing.T, d fx, b kernel.BranchID, from kernel.Seq) []wire.Entry {
	t.Helper()
	var out []wire.Entry
	err := d.Stores.Loop().InTx(ctx, func(ctx context.Context, tx store.Tx, l *actapp.Listing) error {
		br := d.Conversation.Bind(tx, convapp.Listed{List: l, Clock: d.Clock}).Branches()
		v, err := br.WriteView(ctx, b)
		if err != nil || v.Head <= from {
			return err
		}
		raw, err := br.ReadRange(ctx, b, from+1, v.Head)
		for _, r := range raw {
			e, err := wire.Upcast(r)
			if err != nil {
				return err
			}
			out = append(out, e)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
