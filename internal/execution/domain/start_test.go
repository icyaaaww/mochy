package domain

import (
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

func TestStartRules(t *testing.T) {
	root := newRoot(t)
	ended := newTool(t, "ended", root)
	h, l := opened(t, ended, 1, 0)
	endNow(t, ended, h, l, Outcome{Status: Completed})
	cancelling := newRoot(t)
	cancelling.RequestCancel(UserStop, time.Time{})

	toolDrv := func(id kernel.ExecID) Driver { return Driver{FenceKey: kernel.ExecFenceKey(id)} }
	tests := []struct {
		name      string
		id        kernel.ExecID
		kind      Kind
		parent    *Execution
		at        Placement
		d         Delivery
		drv       Driver
		stop      *EarlyStop
		want      error
		wantState State
	}{
		{"fg tool under live parent", "t1", KindTool, root, place, Foreground, toolDrv("t1"), nil, nil, StateLive},
		{"parent ended", "t2", KindTool, ended, place, Foreground, toolDrv("t2"), nil, ErrParentEnded, ""},
		{"owner differs from parent", "t3", KindTool, root, Placement{Owner: "o2", RootRun: "r1"}, Foreground, toolDrv("t3"), nil, ErrPlacementMismatch, ""},
		{"root run differs from parent", "t4", KindTool, root, Placement{Owner: "o1", RootRun: "r9"}, Foreground, toolDrv("t4"), nil, ErrPlacementMismatch, ""},
		{"child may use its own branch", "t5", KindTool, root, Placement{Owner: "o1", Branch: "b2", RootRun: "r1"}, Foreground, toolDrv("t5"), nil, nil, StateLive},
		{"no work and wrong fence key", "t6", KindTool, root, place, Foreground, Driver{FenceKey: "exec:other"}, nil, ErrFenceKeyInvalid, ""},
		{"background without work", "t7", KindTool, root, place, Background, toolDrv("t7"), nil, ErrWorkItemRequired, ""},
		{"run without work", "r2", KindRun, nil, place, Foreground, toolDrv("r2"), nil, ErrWorkItemRequired, ""},
		{"delegated run without work", "d1", KindRun, root, place, Foreground, toolDrv("d1"), nil, ErrWorkItemRequired, ""},
		{"background with work", "t8", KindTool, root, place, Background, Driver{Work: "w8", FenceKey: kernel.ExecFenceKey("t8")}, nil, nil, StateLive},
		{"early stop creates cancelling", "r3", KindRun, nil, place, Foreground, Driver{Work: "w3", FenceKey: kernel.WriterKey("b1")}, &EarlyStop{Owner: "o1", ExecID: "r3", Reason: UserStop}, nil, StateStopping},
		{"early stop of another owner", "r4", KindRun, nil, place, Foreground, Driver{Work: "w4", FenceKey: kernel.WriterKey("b1")}, &EarlyStop{Owner: "o2", ExecID: "r4", Reason: UserStop}, ErrPlacementMismatch, ""},
		{"fg under cancelling parent", "t9", KindTool, cancelling, place, Foreground, toolDrv("t9"), nil, nil, StateStopping},
		{"bg under cancelling parent stays live", "t10", KindTool, cancelling, place, Background, Driver{Work: "w10", FenceKey: kernel.ExecFenceKey("t10")}, nil, nil, StateLive},
		{"missing owner", "t11", KindTool, nil, Placement{}, Foreground, toolDrv("t11"), nil, ErrInvalidExecution, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e, ev, err := Start(tc.id, tc.kind, tc.parent, tc.at, tc.d, tc.drv, tc.stop, Label{})
			wantErr(t, err, tc.want)
			if tc.want != nil {
				return
			}
			if e.State() != tc.wantState || ev.CancelRequested != (tc.wantState == StateStopping) {
				t.Fatalf("state = %s, event cancel = %v, want %s", e.State(), ev.CancelRequested, tc.wantState)
			}
			if tc.parent != nil && (e.Root() != tc.parent.Root() || e.Parent() != tc.parent.ID()) {
				t.Fatalf("lineage = %s/%s", e.Root(), e.Parent())
			}
			if _, err := Restore(e.Snapshot()); err != nil {
				t.Fatalf("Restore(Snapshot()) = %v", err)
			}
		})
	}
}

func TestFenceKeyOf(t *testing.T) {
	if got := FenceKeyOf(KindRun, "b1", "x"); got != kernel.WriterKey("b1") {
		t.Fatalf("run = %q", got)
	}
	if got := FenceKeyOf(KindRun, "b2", "x"); got != kernel.WriterKey("b2") {
		t.Fatalf("delegation = %q", got)
	}
	for _, k := range []Kind{KindTool, KindCommand} {
		if got := FenceKeyOf(k, "b1", "x"); got != kernel.ExecFenceKey("x") {
			t.Fatalf("%s = %q", k, got)
		}
	}
}

func TestRestoreRejectsInconsistentSnapshots(t *testing.T) {
	good := newTool(t, "t1", newRoot(t)).Snapshot()
	tests := []struct {
		name string
		mut  func(*Snapshot)
	}{
		{"root without parent must be self", func(s *Snapshot) { s.Parent = "" }},
		{"unknown state", func(s *Snapshot) { s.State = "zombie" }},
		{"background without work", func(s *Snapshot) { s.Delivery = Background }},
		{"ended without outcome", func(s *Snapshot) { s.State = StateEnded }},
		{"route without delivered", func(s *Snapshot) { s.Route = ToParent }},
		{"no work with writer key", func(s *Snapshot) { s.FenceKey = kernel.WriterKey("b1") }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := good
			tc.mut(&s)
			if _, err := Restore(s); err == nil {
				t.Fatal("Restore accepted an inconsistent snapshot")
			}
		})
	}
}
