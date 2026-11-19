package domain

import (
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

var t0 = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

var place = Placement{Owner: "o1", Branch: "b1", RootRun: "r1"}

// newRoot starts a Live root run with a work item.
func newRoot(t *testing.T) *Execution {
	t.Helper()
	e, _, err := Start("root", KindRun, nil, place, Foreground,
		Driver{Work: "w-root", FenceKey: kernel.WriterKey("b1")}, nil, Label{})
	if err != nil {
		t.Fatalf("Start root: %v", err)
	}
	return e
}

// newTool starts a foreground tool child of parent without a work item.
func newTool(t *testing.T, id kernel.ExecID, parent *Execution) *Execution {
	t.Helper()
	e, _, err := Start(id, KindTool, parent, parent.Placement(), Foreground,
		Driver{FenceKey: kernel.ExecFenceKey(id)}, nil, Label{})
	if err != nil {
		t.Fatalf("Start tool: %v", err)
	}
	return e
}

// opened returns the head of a stream with one GenStart of gen at round.
func opened(t *testing.T, e *Execution, gen int64, round int) (StreamHead, kernel.LeaseRef) {
	t.Helper()
	lease := kernel.LeaseRef{Key: e.FenceKey(), Gen: gen}
	g, err := BeginAttempt(e, Fold(nil, nil), lease, round)
	if err != nil {
		t.Fatalf("BeginAttempt: %v", err)
	}
	return Fold(nil, nil).Apply(g), lease
}

// endNow seals and ends e with o.
func endNow(t *testing.T, e *Execution, h StreamHead, lease kernel.LeaseRef, o Outcome) ExecutionEnded {
	t.Helper()
	s, err := Seal(h, e.FenceKey(), lease, o)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	ev, err := e.End(h.Apply(s), lease, o, ResultRef{Inline: []byte("ok")}, t0)
	if err != nil {
		t.Fatalf("End: %v", err)
	}
	return ev
}

func wantErr(t *testing.T, got, want error) {
	t.Helper()
	if want == nil && got != nil || want != nil && !errors.Is(got, want) {
		t.Fatalf("err = %v, want %v", got, want)
	}
}
