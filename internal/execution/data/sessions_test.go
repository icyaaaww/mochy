package data_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execution/app"
	executiondata "github.com/mochyai/mochy/internal/execution/data"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// The background tasks a model's shell tools reach, and how far the model
// has read a command, on both engines.
func TestToolSessionsMatrix(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		fn   func(*testing.T, *runFx)
	}{
		{"ScopedByTree", testSessionsScopedByTree},
		{"ReadCursor", testReadCursor},
		{"CancelRequestedAt", testCancelRequestedAt},
	}
	matrix.Run(t, []store.Migrations{executiondata.Migrations()}, func(t *testing.T, db store.DB) {
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) { c.fn(t, newRunFx(t, db)) })
		}
	})
}

// background starts a tool execution of run in the background.
func (f *runFx) background(run app.RunRow, id, tool string) kernel.ExecID {
	f.t.Helper()
	x := f.tool(run, id, tool, "c-"+id)
	f.setRoot(x, `delivery = 'background', work_item = 'w-`+string(x)+`'`)
	err := f.db.InTx(f.t.Context(), func(ctx context.Context, tx store.Tx) error {
		return f.st.Bind(tx).Executions().SetHandle(ctx, x, []byte("{}"))
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return x
}

// A later run of the same conversation (a wake run, another turn) reaches
// a session an earlier run started, as the old tree-scoped lookup did;
// another tree or owner does not.
func testSessionsScopedByTree(t *testing.T, f *runFx) {
	ctx := t.Context()
	first := f.admit(f.row("o", "b", "k1"))
	sess := f.background(first, "s", "exec_command")
	fetch := f.background(first, "f", "WebFetch")
	ended := f.background(first, "e", "exec_command")
	f.setRoot(ended, `state = 'ended', outcome_status = 'completed', ended_at = started_at`)
	f.end(first)
	later := f.admit(f.row("o", "b", "k2"))
	te := app.NewToolExecs(f.svc)
	sc := app.ToolScope{Owner: later.Owner, RunExec: later.ID}

	got, err := te.BeginRead(ctx, sc, sess, "reader")
	if err != nil || got.View.ID != sess || got.Ended || string(got.Handle) != "{}" || got.Read.Reader != "reader" {
		t.Fatalf("BeginRead from a later run = %+v, %v", got, err)
	}
	if got, err := te.BeginRead(ctx, sc, ended, "reader"); err != nil || !got.Ended || got.Read.Reader != "" {
		t.Fatalf("BeginRead of an ended session = %+v, %v; want it as it is, unmarked", got, err)
	}
	running, err := te.Running(ctx, sc, "exec_command")
	if err != nil || len(running) != 1 || running[0].View.ID != sess || string(running[0].Handle) != "{}" || running[0].Read.Reader != "reader" {
		t.Fatalf("Running = %+v, %v; want only %s", running, err, sess)
	}
	if got, err := te.BeginRead(ctx, sc, fetch, "reader"); err != nil || got.View.Tool != "WebFetch" {
		t.Fatalf("BeginRead of another task = %+v, %v", got, err)
	}
	other := f.row("o", "elsewhere", "k3")
	other.Tree = kernel.TreeID(f.name("another-tree"))
	f.admit(other)
	for name, s := range map[string]app.ToolScope{
		"other owner": {Owner: "o2", RunExec: later.ID},
		"other tree":  {Owner: other.Owner, RunExec: other.ID},
	} {
		if got, err := te.Running(ctx, s, "exec_command"); err != nil || len(got) != 0 {
			t.Errorf("%s: Running = %+v, %v", name, got, err)
		}
		if _, err := te.BeginRead(ctx, s, sess, "reader"); !errors.Is(err, app.ErrTaskNotFound) {
			t.Errorf("%s: %v; want ErrTaskNotFound", name, err)
		}
	}
	if _, err := te.BeginRead(ctx, sc, "absent", "reader"); !errors.Is(err, app.ErrTaskNotFound) {
		t.Errorf("absent: %v", err)
	}
}

// A read commits how far it got, never backwards, and clears its mark;
// a read in flight holds WaitRead until its reader ends; a read that saw
// the exit makes the end one the model already read.
func testReadCursor(t *testing.T, f *runFx) {
	ctx := t.Context()
	run := f.admit(f.row("o", "b", "k"))
	sess := f.background(run, "s", "exec_command")
	reader := f.tool(run, "r", "write_stdin", "c-r")
	te := app.NewToolExecs(f.svc)
	sc := app.ToolScope{Owner: run.Owner, RunExec: run.ID}
	if _, err := te.BeginRead(ctx, sc, sess, reader); err != nil {
		t.Fatal(err)
	}
	if _, busy, err := te.ReadOf(ctx, sess); err != nil || !busy {
		t.Fatalf("ReadOf during a read: busy=%v, %v", busy, err)
	}
	record := func(offset int64, exit bool) {
		t.Helper()
		err := f.db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			return f.svc.RecordReadIn(ctx, f.st.Bind(tx), sess, reader, offset, exit)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	record(42, false)
	st, busy, err := te.ReadOf(ctx, sess)
	if err != nil || busy || st.Offset != 42 || st.Exit || st.StartedAt.IsZero() {
		t.Fatalf("after the read: %+v busy=%v, %v", st, busy, err)
	}
	record(7, false)
	if st, _, _ := te.ReadOf(ctx, sess); st.Offset != 42 {
		t.Fatalf("offset went back to %d", st.Offset)
	}

	// A reader that never commits holds WaitRead until it ends.
	if _, err := te.BeginRead(ctx, sc, sess, reader); err != nil {
		t.Fatal(err)
	}
	done := make(chan app.ReadState, 1)
	go func() {
		st, err := te.WaitRead(ctx, sess)
		if err != nil {
			t.Error(err)
		}
		done <- st
	}()
	select {
	case <-done:
		t.Fatal("WaitRead returned during a read")
	case <-time.After(300 * time.Millisecond):
	}
	f.setRoot(reader, `state = 'ended', outcome_status = 'cancelled', ended_at = started_at`)
	err = f.db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return f.db.Hints().Publish(tx, app.ExecTopic(reader), nil) // the hint the reader's end writes
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case st := <-done:
		if st.Offset != 42 {
			t.Fatalf("WaitRead = %+v", st)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("WaitRead still waits after its reader ended")
	}

	record(50, true)
	err = f.db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		e, err := f.svc.GetIn(ctx, f.st.Bind(tx), sess)
		if err == nil && !e.ResultShown(domain.Outcome{Status: domain.Completed}) {
			t.Error("an exit the model read is not shown")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A stop records when it was asked for, which the task view shows
// (old TaskView.CancelRequestedAt): a task still running shows stopping.
func testCancelRequestedAt(t *testing.T, f *runFx) {
	ctx := t.Context()
	run := f.admit(f.row("o", "b", "k"))
	id := f.background(run, "s", "exec_command")
	p := kernel.Principal{Owner: run.Owner}
	v, err := f.svc.Task(ctx, p, run.Tree, id)
	if err != nil || v.CancelRequestedAt != nil {
		t.Fatalf("before a stop: %+v, %v", v, err)
	}
	if _, err := f.svc.Cancel(ctx, app.CancelCmd{Owner: run.Owner, ID: id, Reason: domain.UserStop}); err != nil {
		t.Fatal(err)
	}
	v, err = f.svc.Task(ctx, p, run.Tree, id)
	if err != nil || v.Status != app.TaskRunning || v.CancelRequestedAt == nil || !v.CancelRequestedAt.Equal(runT0) {
		t.Fatalf("stopping task = %+v, %v; want running with cancel_requested_at %v", v, err, runT0)
	}
	b, _ := json.Marshal(v)
	var m map[string]any
	if json.Unmarshal(b, &m) != nil || m["cancel_requested_at"] == nil {
		t.Fatalf("JSON %s has no cancel_requested_at", b)
	}
}
