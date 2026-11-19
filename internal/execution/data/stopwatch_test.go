package data_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// testStopWatchPeer: a stop committed by another service on the same
// store (a peer process) reaches the watching attempt through StopTopic
// and the Stopping read, with the stop's reason; a watch of an execution
// that is not stopping is left alone.
func testStopWatchPeer(t *testing.T, e *env) {
	root, _ := startRoot(t, e, domain.KindRun, workdomain.ItemID(newID("w")))
	other, _ := startRoot(t, e, domain.KindRun, workdomain.ItemID(newID("w")))
	holder := newEnv(t, e.db).svc
	holder.StopWatch().Start(t.Context())
	actx, release := holder.StopWatch().Watch(t.Context(), root, "o1")
	defer release()
	octx, orelease := holder.StopWatch().Watch(t.Context(), other, "o1")
	defer orelease()

	_, err := e.svc.Cancel(bg, app.CancelCmd{Owner: "o1", ID: root, Reason: domain.Deleted})
	must(t, "peer cancel", err)
	select {
	case <-actx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the peer's stop did not reach the holder")
	}
	if got := context.Cause(actx); !errors.Is(got, domain.ErrStopped) || got.Error() != domain.Deleted.Stop().Error() {
		t.Fatalf("cause %v, want the deleted stop", got)
	}
	if octx.Err() != nil {
		t.Fatalf("a live execution's watch ended: %v", context.Cause(octx))
	}
	var stopping map[kernel.ExecID]domain.CancelReason
	must(t, "stopping", do(t, e, func(u app.Unit) error {
		var err error
		stopping, err = u.Executions().Stopping(bg, []kernel.ExecID{root, other, "absent"})
		return err
	}))
	if len(stopping) != 1 || stopping[root] != domain.Deleted {
		t.Fatalf("Stopping = %v, want only %s (deleted)", stopping, root)
	}
}
