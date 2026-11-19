package domain

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

var t0 = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

func mine(m kernel.MachineID) MachineInfo { return MachineInfo{Machine: m, Owner: "o1"} }

// mounted returns a branch of o1 with m1 mounted and focused.
func mounted() *BranchEnv {
	e := NewBranchEnv("b1", "o1", "t1")
	if err := e.ApplyApproval(mine("m1"), t0); err != nil {
		panic(err)
	}
	return e
}

func TestNewBranchEnvHasNoFocus(t *testing.T) {
	e := NewBranchEnv("b1", "o1", "t1")
	if _, err := e.Target(); !errors.Is(err, ErrNoFocus) {
		t.Fatalf("Target = %v, want ErrNoFocus", err)
	}
	if len(e.Mounts()) != 0 {
		t.Fatalf("mounts = %v", e.Mounts())
	}
}

// A branch mounts one machine: mounting another replaces it and leaves the
// focus where it was, so a focus on the replaced one reports it unmounted.
func TestAttachApproved(t *testing.T) {
	tests := []struct {
		name        string
		info        MachineInfo
		wantChanged bool
		wantErr     error
		wantMounted kernel.MachineID
	}{
		{"another machine replaces it", MachineInfo{Machine: "m2", Owner: "o1"}, true, nil, "m2"},
		{"already mounted", MachineInfo{Machine: "m1", Owner: "o1"}, false, nil, "m1"},
		{"foreign owner", MachineInfo{Machine: "m2", Owner: "o2"}, false, ErrForeignOwner, "m1"},
		{"revoked", MachineInfo{Machine: "m2", Owner: "o1", Revoked: true}, false, ErrMachineRevoked, "m1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := mounted()
			changed, err := e.AttachApproved(tc.info, t0)
			if changed != tc.wantChanged || !errors.Is(err, tc.wantErr) {
				t.Fatalf("AttachApproved = %v, %v; want %v, %v", changed, err, tc.wantChanged, tc.wantErr)
			}
			if ms := e.Mounts(); len(ms) != 1 || ms[0].Machine != tc.wantMounted {
				t.Fatalf("mounts = %v, want only %s", ms, tc.wantMounted)
			}
			if e.Focus().Machine != "m1" {
				t.Fatalf("focus = %v, want m1 kept", e.Focus())
			}
		})
	}
}

// An agent-path approval mounts the machine, replacing the mounted one, and
// focuses it.
func TestApplyApprovalReplacesAndFocuses(t *testing.T) {
	e := NewBranchEnv("b1", "o1", "t1")
	if err := e.ApplyApproval(mine("m1"), t0); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.Target(); got != "m1" {
		t.Fatalf("target = %q, want m1", got)
	}
	if err := e.ApplyApproval(mine("m2"), t0); err != nil {
		t.Fatal(err)
	}
	if got, err := e.Target(); got != "m2" || err != nil || e.Mounted("m1") {
		t.Fatalf("target = %q, %v, mounts %v; want m2 alone", got, err, e.Mounts())
	}
	if err := e.ApplyApproval(MachineInfo{Machine: "m3", Owner: "o1", Revoked: true}, t0); !errors.Is(err, ErrMachineRevoked) {
		t.Fatalf("revoked ApplyApproval = %v", err)
	}
}

// Unmounting keeps the focus, so the next operation says the machine was
// unmounted; a revoked machine's focus falls back to None.
func TestRemovingFocusedMount(t *testing.T) {
	e := mounted()
	if err := e.Detach("m1"); err != nil {
		t.Fatal(err)
	}
	var unmounted *ErrMachineUnmounted
	if _, err := e.Target(); !errors.As(err, &unmounted) || unmounted.Machine != "m1" || e.Mounted("m1") {
		t.Fatalf("Target after detach = %v, mounts %v; want m1 unmounted", err, e.Mounts())
	}
	if e.Focus().Machine != "m1" {
		t.Fatalf("focus = %v, want m1 kept", e.Focus())
	}
	r := mounted()
	if !r.RevokeMachine("m1") {
		t.Fatal("RevokeMachine reported no change")
	}
	if !r.Focus().None() || r.Mounted("m1") {
		t.Fatalf("after revoke focus = %v, mounts = %v", r.Focus(), r.Mounts())
	}
}

func TestUnmountedMachineIsRejected(t *testing.T) {
	e := mounted()
	if err := e.Detach("m9"); !errors.Is(err, ErrMountNotActive) {
		t.Fatalf("Detach = %v", err)
	}
	if err := e.FocusMachine("m9"); !errors.Is(err, ErrMountNotActive) {
		t.Fatalf("FocusMachine = %v", err)
	}
	if e.RevokeMachine("m9") {
		t.Fatal("RevokeMachine of an unmounted machine reported a change")
	}
	if e.Focus().Machine != "m1" {
		t.Fatalf("focus = %v, want m1", e.Focus())
	}
}

func TestFocusMachineAndClear(t *testing.T) {
	e := NewBranchEnv("b1", "o1", "t1")
	if _, err := e.AttachApproved(mine("m2"), t0); err != nil {
		t.Fatal(err)
	}
	if err := e.FocusMachine("m2"); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.Target(); got != "m2" {
		t.Fatalf("target = %q, want m2", got)
	}
	e.ClearFocus()
	if _, err := e.Target(); !errors.Is(err, ErrNoFocus) {
		t.Fatalf("Target after clear = %v", err)
	}
	if !e.Mounted("m2") {
		t.Fatal("ClearFocus removed a mount")
	}
}

func TestInheritCopiesFocusAndMounts(t *testing.T) {
	parent := mounted()
	child := Inherit(parent, "b2")
	want := parent.Snapshot()
	want.Branch = "b2"
	if got := child.Snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("child = %+v, want %+v", got, want)
	}
	if err := child.Detach("m1"); err != nil {
		t.Fatal(err)
	}
	if !parent.Mounted("m1") {
		t.Fatal("child detach changed the parent")
	}
}

func TestSnapshotRoundTrip(t *testing.T) {
	e := mounted()
	s := e.Snapshot()
	if got := RestoreBranchEnv(s).Snapshot(); !reflect.DeepEqual(got, s) {
		t.Fatalf("restored = %+v, want %+v", got, s)
	}
	s.Mounts[0].Machine = "changed"
	if !e.Mounted("m1") {
		t.Fatal("snapshot aliases the aggregate's mounts")
	}
}
