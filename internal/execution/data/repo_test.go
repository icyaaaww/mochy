package data_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

var bg = context.Background()

func startRoot(t *testing.T, e *env, kind domain.Kind, work workdomain.ItemID) (kernel.ExecID, *kernel.LeaseRef) {
	t.Helper()
	id := newID("root")
	_, lease, err := e.svc.Start(bg, app.StartCmd{ID: id, Kind: kind, Delivery: domain.Foreground, Work: work,
		Owner: "o1", Branch: "b-" + kernel.BranchID(id), RootRun: kernel.RunID("r-" + id)})
	must(t, "start", err)
	return id, lease
}

func get(t *testing.T, e *env, id kernel.ExecID) (*domain.Execution, app.Version) {
	t.Helper()
	var x *domain.Execution
	var v app.Version
	must(t, "get", do(t, e, func(u app.Unit) error {
		var err error
		x, v, err = u.Executions().Get(bg, id)
		return err
	}))
	return x, v
}

func testExecutionRepo(t *testing.T, e *env) {
	work := workdomain.ItemID(newID("w"))
	id, _ := startRoot(t, e, domain.KindRun, work)
	x, v := get(t, e, id)
	if v != 1 || x.Work() != work || x.FenceKey() != kernel.WriterKey(x.Placement().Branch) || x.Root() != id {
		t.Fatalf("round trip: %+v v%d", x.Snapshot(), v)
	}
	err := do(t, e, func(u app.Unit) error {
		return u.Executions().Create(bg, x, domain.ExecutionStarted{})
	})
	wantErr(t, "duplicate create", err, app.ErrExists)

	byWork := func() (*domain.Execution, error) {
		var got *domain.Execution
		err := do(t, e, func(u app.Unit) error {
			var err error
			got, _, err = u.Executions().ByWorkItem(bg, work)
			return err
		})
		return got, err
	}
	got, err := byWork()
	must(t, "by work item", err)
	if !reflect.DeepEqual(got.Snapshot(), x.Snapshot()) {
		t.Fatalf("by work item: %+v, want %+v", got.Snapshot(), x.Snapshot())
	}

	_, _, err = e.svc.Start(bg, app.StartCmd{ID: newID("root"), Kind: domain.KindRun, Delivery: domain.Foreground,
		Work: work, Owner: "o1", Branch: "b2", RootRun: "r2"})
	wantErr(t, "second execution on one work item", err, app.ErrExists)

	err = do(t, e, func(u app.Unit) error {
		x, v, err := u.Executions().Get(bg, id)
		if err != nil {
			return err
		}
		if err := u.Executions().Save(bg, x, v); err != nil {
			return err
		}
		return u.Executions().Save(bg, x, v)
	})
	wantErr(t, "stale save", err, app.ErrConflict)

	err = do(t, e, func(u app.Unit) error { _, _, err := u.Executions().Get(bg, "missing"); return err })
	wantErr(t, "missing", err, app.ErrNotFound)

	must(t, "set handle", do(t, e, func(u app.Unit) error { return u.Executions().SetHandle(bg, id, []byte("h1")) }))
	var st app.Settlement
	must(t, "settlement", do(t, e, func(u app.Unit) error {
		var err error
		st, err = u.Executions().Settlement(bg, id)
		return err
	}))
	if string(st.Handle) != "h1" || st.Ended != nil || st.Delivered {
		t.Fatalf("settlement: %+v", st)
	}
}

func testEnded(t *testing.T, e *env) {
	id, lease := startRoot(t, e, domain.KindTool, "")
	a, err := e.svc.OpenAttempt(bg, id, *lease, 0, false, nil)
	must(t, "open", err)
	must(t, "end", e.svc.End(bg, a, domain.Outcome{Status: domain.Completed}, domain.ResultRef{Inline: []byte("ok")}))
	st, err := e.svc.ReadResult(bg, id)
	must(t, "read result", err)
	if st.Ended == nil || string(st.Result.Inline) != "ok" || !st.Delivered {
		t.Fatalf("settlement after end: %+v", st)
	}
}
