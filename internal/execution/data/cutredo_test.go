package data_test

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/execution/app"
	executiondata "github.com/mochyai/mochy/internal/execution/data"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// TestCloseRedoCutsChildAgain: Abandon and EndTree each end the live
// foreground subtree in the caller's Tx, cutting a child attempt's queued
// chunks. When InTx redoes that Tx, the redo cuts them again: they commit
// once, before the child's Seal.
func TestCloseRedoCutsChildAgain(t *testing.T) {
	t.Parallel()
	errBusy := fmt.Errorf("%w: busy at COMMIT", store.ErrRetryable)
	for _, c := range []struct {
		name  string
		close func(e *env, u app.Unit, root kernel.ExecID, work workdomain.ItemID, l kernel.LeaseRef) error
	}{
		{"Abandon", func(e *env, u app.Unit, _ kernel.ExecID, work workdomain.ItemID, l kernel.LeaseRef) error {
			return e.svc.Abandon(bg, u, app.AttemptEnd{Item: work, Lease: l, Final: true})
		}},
		{"EndTree", func(e *env, u app.Unit, root kernel.ExecID, _ workdomain.ItemID, l kernel.LeaseRef) error {
			return e.svc.EndTree(bg, u, root, l, domain.Outcome{Status: domain.Cancelled, Reason: string(domain.UserStop)}, domain.ResultRef{})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &storetest.CommitFault{}
			matrix.Run(t, []store.Migrations{executiondata.Migrations()}, func(t *testing.T, db store.DB) {
				e := newEnv(t, db) // its batcher's period is an hour: only a cut writes
				work := workdomain.ItemID(newID("w"))
				root, _ := startRoot(t, e, domain.KindTool, work)
				rx, _ := get(t, e, root)
				var rl kernel.LeaseRef
				must(t, "claim", do(t, e, func(u app.Unit) error {
					var err error
					rl, err = e.hold(t, rx.FenceKey(), u)
					return err
				}))
				child := newID("tool")
				_, cl, err := e.svc.Start(bg, app.StartCmd{ID: child, Kind: domain.KindTool, Parent: root,
					Delivery: domain.Foreground, Owner: "o1", Branch: rx.Placement().Branch, RootRun: rx.Placement().RootRun})
				must(t, "start child", err)
				a, err := e.svc.OpenAttempt(bg, child, *cl, 0, false, nil)
				must(t, "open child", err)
				must(t, "emit", e.svc.Emit(a, 1, payloads("queued")))

				runs := 0
				err = db.InTx(bg, func(_ context.Context, tx store.Tx) error {
					runs++
					if err := c.close(e, e.st.Bind(tx), root, work, rl); err != nil {
						return err
					}
					if runs == 1 {
						f.Arm(errBusy, false, nil)
					}
					return nil
				})
				if err != nil || runs != 2 {
					t.Fatalf("close: err %v after %d runs, want nil after 2", err, runs)
				}
				if x, _ := get(t, e, child); !x.IsEnded() || x.Outcome().Status != domain.Interrupted {
					t.Fatalf("child %s %+v, want ended interrupted", x.State(), x.Outcome())
				}
				var cs []domain.Chunk
				must(t, "read", do(t, e, func(u app.Unit) error {
					cs, err = u.Stream().ReadRange(bg, child, 1, 100)
					return err
				}))
				var data []string
				for _, ch := range cs {
					if ch.Kind == domain.ChunkData {
						data = append(data, string(ch.Payload))
					}
				}
				if !slices.Equal(data, []string{"queued"}) || cs[len(cs)-1].Kind != domain.ChunkSeal {
					t.Fatalf("child data %q, last %s; want the queued chunk once, then the Seal", data, cs[len(cs)-1].Kind)
				}
				<-a.Done()
			}, matrix.Fault(f))
		})
	}
}

// TestUnknownCommitCutReleasesHeld: when CutRoundIn's first COMMIT lands but
// returns ErrCommitUnknown, the retry sees the advanced head, runs the
// original Tx's OnCommit callbacks, and releases held chunks to LiveHub.
func TestUnknownCommitCutReleasesHeld(t *testing.T) {
	t.Parallel()
	f := &storetest.CommitFault{}
	matrix.Run(t, []store.Migrations{executiondata.Migrations()}, func(t *testing.T, db store.DB) {
		e := envWith(t, db, executiondata.BatchOptions{})
		id, l := startRun(t, e)
		a, err := e.svc.OpenAttempt(bg, id, l, 1, false, nil)
		must(t, "open", err)
		_, err = e.svc.EmitHeld(l, []byte("ask"))
		must(t, "hold", err)
		_, err = e.svc.EmitEvent(l, []byte("after"))
		must(t, "after", err)
		runs := 0
		err = e.svc.CutTx(bg, l, func() error {
			return db.InTx(bg, func(_ context.Context, tx store.Tx) error {
				runs++
				if err := e.svc.CutRoundIn(bg, e.st.Bind(tx), a); err != nil {
					return err
				}
				if runs == 1 {
					f.Arm(fmt.Errorf("%w: acknowledgement lost", store.ErrCommitUnknown), true, nil)
				}
				return nil
			}, store.Fenced(l))
		})
		must(t, "cut", err)
		if n := tail(t, e, id); n != 3 {
			t.Fatalf("durable tail %d, want 3", n)
		}
		_, err = e.svc.EmitEvent(l, []byte("next"))
		must(t, "next", err)
		if cs := e.svc.Hub().After(id, kernel.Cursor{}); len(cs) != 4 {
			t.Fatalf("live chunks %d after %d runs, want 4", len(cs), runs)
		}
	}, matrix.Fault(f))
}
