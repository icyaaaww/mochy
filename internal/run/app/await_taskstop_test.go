package app_test

import (
	"context"
	"testing"
	"time"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
)

// killedOnStop is a background call that runs until a stop reaches it,
// then answers as a killed command does, with its output so far; release,
// when set, holds that answer until it closes, as a kill the wait outlasts.
func killedOnStop(entered chan<- struct{}, release <-chan struct{}) toolrt.AwaitFunc {
	return func(ctx context.Context, _ toolrt.AwaitScope, _ tool.Deferred, _ toolrt.Emitter) (toolrt.Outcome, error) {
		close(entered)
		<-ctx.Done()
		if release != nil {
			<-release
		}
		return returns("Stopped by the user. Output so far:\nlistening on :3000\n", true)(ctx, toolrt.AwaitScope{}, tool.Deferred{}, nil)
	}
}

// runAwait runs exec's tools.await job with await in the background; the
// returned channel answers its error.
func runAwait(t *testing.T, d fx, w loopapp.Write, exec kernel.ExecID, lease kernel.LeaseRef, await toolrt.AwaitFunc) <-chan error {
	t.Helper()
	return runAwaitIn(t.Context(), t, d, w, exec, lease, await)
}

// runAwaitIn is runAwait with the job running under ctx, which a test
// marks (storetest.LockWaits.Watch) to see its Txs wait.
func runAwaitIn(ctx context.Context, t *testing.T, d fx, w loopapp.Write, exec kernel.ExecID, lease kernel.LeaseRef, await toolrt.AwaitFunc) <-chan error {
	t.Helper()
	d.Exec.StopWatch().Start(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- awaitJob(d.Stores, execapp.NewToolExecs(d.Exec), await, d.Exec).Run(ctx, awaitPayloadOf(w, exec), lease, nil)
	}()
	return done
}

// TaskStop on a background call kills it and answers with its final
// output, and the call's end then does not notify that end again (old
// TestStopTaskEndsSessionWithReceipt; the Seen rule of local_executions.go
// Finish). The client's cancel of a task is not the model reading its end:
// that end notifies. A TaskStop whose wait runs out answers running, and
// the end that comes later notifies.
func TestTaskStopShowsTheEndOnce(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		late    bool // the end comes after the stop's wait
		client  bool // the client's cancel, not the model's TaskStop
		notices int
	}{
		{"TaskStop shows the end", false, false, 0},
		{"client cancel", false, true, 1},
		{"TaskStop wait runs out", true, false, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			both(t, func(t *testing.T, d fx) {
				w, exec, in := awaiting(t, d)
				var release chan struct{}
				if c.late {
					release = make(chan struct{})
				}
				entered := make(chan struct{})
				done := runAwait(t, d, w, exec, in.Lease, killedOnStop(entered, release))
				// The stop reaches the call once it is in its await: a stop
				// between the job's stop read and its OpenAttempt fails that
				// attempt, which this test is not about.
				<-entered
				var shown execapp.TaskStopped
				var err error
				if c.client {
					shown.View, err = d.Exec.StopTask(ctx, kernel.Principal{Owner: owner}, w.Tree, exec)
				} else {
					shown, err = execapp.NewToolExecs(d.Exec).StopTask(ctx, execapp.ToolScope{Owner: owner, RunExec: w.Exec}, exec)
				}
				if err != nil {
					t.Fatal(err)
				}
				if c.late {
					if shown.View.Status != execapp.TaskRunning {
						t.Fatalf("stop answered %+v, want still running", shown.View)
					}
					close(release)
				} else if shown.View.Status != string(execdomain.Cancelled) {
					t.Fatalf("stop answered %+v, want cancelled", shown.View)
				}
				if !c.client && !c.late && shown.Result != "Stopped by the user. Output so far:\nlistening on :3000\n" {
					t.Fatalf("TaskStop showed %q, want the final output", shown.Result)
				}
				select {
				case err := <-done:
					if err != nil {
						t.Fatalf("the call's end: %v", err)
					}
				case <-time.After(10 * time.Second):
					t.Fatal("the call did not end")
				}
				e := execution(t, d, exec)
				if e.State() != execdomain.StateDelivered || e.Outcome().Status != execdomain.Cancelled {
					t.Fatalf("exec %s %+v, want delivered cancelled", e.State(), e.Outcome())
				}
				if ns := notices(t, d, w.Branch); len(ns) != c.notices {
					t.Fatalf("notices %+v, want %d", ns, c.notices)
				}
			})
		})
	}
}
