//go:build darwin || linux

package app

import (
	"context"
	"errors"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"testing"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/store"
)

func TestResolveWithoutApprovalAwaits(t *testing.T) {
	for _, state := range []inboxdomain.ApprovalStatus{
		inboxdomain.ApprovalNone, inboxdomain.ApprovalPending, inboxdomain.ApprovalDenied, inboxdomain.ApprovalTimedOut,
		inboxdomain.ApprovalVoid,
	} {
		t.Run(string(state)+"_", func(t *testing.T) {
			h := newHarness(t)
			h.approve(root, laptop, state)
			_, err := h.resolve.Do(context.Background(), root)
			var awaiting *ErrAwaitingApproval
			if !errors.As(err, &awaiting) {
				t.Fatalf("Resolve = %v, want ErrAwaitingApproval", err)
			}
			want := domain.ApprovalSubject{Owner: owner, Branch: root, Machine: laptop}
			if awaiting.Subject != want {
				t.Fatalf("subject = %+v, want %+v", awaiting.Subject, want)
			}
			if s := h.branches.snap(t, root); len(s.Mounts) != 0 || !s.Focus.None() {
				t.Fatalf("branch changed without approval: %+v", s)
			}
		})
	}
}

func TestResolveAppliesGrantedApproval(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.approve(root, laptop, inboxdomain.ApprovalApproved)
	w, err := h.resolve.Do(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	s := h.branches.snap(t, root)
	if s.Focus.Machine != laptop || len(s.Mounts) != 1 || !s.Mounts[0].AttachedAt.Equal(t0) {
		t.Fatalf("branch = %+v, want m1 mounted at t0 and focused", s)
	}
	if w.Ref() != (execenv.Ref{}) {
		t.Fatal("Ref is set before any operation")
	}
	tg, err := w.FS().Resolve(ctx, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.FS().Write(ctx, tg, []byte("hi"), execenv.Any()); err != nil {
		t.Fatal(err)
	}
	got, _, err := w.FS().Read(ctx, tg, 0, 10)
	if err != nil || string(got) != "hi" {
		t.Fatalf("Read = %q, %v", got, err)
	}
	if w.Ref() == (execenv.Ref{}) {
		t.Fatal("Ref is zero after an operation")
	}
	if h.worlds.ensures != 1 {
		t.Fatalf("ensures = %d, want 1 for one focus", h.worlds.ensures)
	}
	saves := h.branches.saves
	if _, err := h.resolve.Do(ctx, root); err != nil {
		t.Fatal(err)
	}
	if h.branches.saves != saves {
		t.Fatal("resolving a focused branch wrote the row")
	}
}

func TestResolveProcessRunsInMachineWorld(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.approve(root, laptop, inboxdomain.ApprovalApproved)
	w, err := h.resolve.Do(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	cmd := execenv.Cmd{Argv: []string{"sh", "-c", "printf ok"}, Env: []string{"PATH=/bin:/usr/bin"}}
	if err := w.Process().Start(ctx, "k1", cmd); err != nil {
		t.Fatal(err)
	}
	if exit, err := w.Process().Wait(ctx, "k1"); err != nil || exit.Code != 0 {
		t.Fatalf("Wait = %+v, %v", exit, err)
	}
	c, err := w.Process().Read(ctx, "k1", 0, 100)
	if err != nil || string(c.Data) != "ok" {
		t.Fatalf("Read = %q, %v", c.Data, err)
	}
	if err := w.Process().Release(ctx, "k1"); err != nil {
		t.Fatal(err)
	}
}

func TestResolveNoFocus(t *testing.T) {
	tests := []struct {
		name     string
		machines fakeMachines
	}{
		{"no paired machine", fakeMachines{}},
		{"two paired machines", fakeMachines{
			"m1": {Machine: "m1", Owner: owner},
			"m2": {Machine: "m2", Owner: owner},
		}},
		{"only machine revoked", fakeMachines{"m1": {Machine: "m1", Owner: owner, Revoked: true}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.resolve.machines = tc.machines
			if _, err := h.resolve.Do(context.Background(), root); !errors.Is(err, domain.ErrNoFocus) {
				t.Fatalf("Resolve = %v, want ErrNoFocus", err)
			}
		})
	}
}

func TestResolveMissingBranch(t *testing.T) {
	h := newHarness(t)
	if _, err := h.resolve.Do(context.Background(), "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Resolve = %v, want ErrNotFound", err)
	}
}

func TestResolveRevokedMachineDropsMount(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.approve(root, laptop, inboxdomain.ApprovalApproved)
	w, err := h.resolve.Do(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	h.worlds.gone = true
	if _, err := w.FS().Resolve(ctx, "a.txt"); !errors.Is(err, domain.ErrNoFocus) {
		t.Fatalf("Resolve path = %v, want ErrNoFocus", err)
	}
	if s := h.branches.snap(t, root); len(s.Mounts) != 0 || !s.Focus.None() {
		t.Fatalf("branch = %+v, want the revoked mount dropped", s)
	}
}

// A call's environment is fixed when its first operation runs: a focus
// change mid-call cannot send its later writes to another world, and the
// next call sees the change. The round's world itself follows the focus.
func TestCallWorldKeepsItsEnvironment(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.approve(root, laptop, inboxdomain.ApprovalApproved)
	round, err := h.resolve.Do(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	call := CallWorld(round)
	tg, err := call.FS().Resolve(ctx, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := NewSetFocus(Repos{Branches: h.branches}).Do(ctx, me, root, domain.Focus{}); err != nil {
		t.Fatal(err)
	}
	if _, err := call.FS().Write(ctx, tg, []byte("hi"), execenv.Any()); err != nil {
		t.Fatalf("write after the focus changed mid-call = %v, want the call's own world", err)
	}
	if call.Ref() == (execenv.Ref{}) {
		t.Fatal("the call's Ref is zero after an operation")
	}
	var awaiting *ErrAwaitingApproval
	if _, err := CallWorld(round).FS().Resolve(ctx, "a.txt"); !errors.As(err, &awaiting) {
		t.Fatalf("next call after clearing focus = %v, want ErrAwaitingApproval", err)
	}
	if _, err := round.FS().Resolve(ctx, "a.txt"); !errors.As(err, &awaiting) {
		t.Fatalf("round world after clearing focus = %v, want ErrAwaitingApproval", err)
	}
	if w := CallWorld(nil); w != nil {
		t.Fatalf("CallWorld(nil) = %v", w)
	}
}

// After the user unmounts the focused machine, resolving still gives a
// world, and its every operation names the unmounted machine; nothing
// falls back to another environment, and a running call keeps its world.
func TestUnmountedFocusFailsEachOperation(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.approve(root, laptop, inboxdomain.ApprovalApproved)
	round, err := h.resolve.Do(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	running := CallWorld(round)
	if _, err := running.FS().Resolve(ctx, "a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := NewDetachMount(Repos{Branches: h.branches}).Do(ctx, me, root, laptop); err != nil {
		t.Fatal(err)
	}
	if _, err := running.FS().Resolve(ctx, "b.txt"); err != nil {
		t.Fatalf("running call after unmount = %v, want it unaffected", err)
	}
	w, err := h.resolve.Do(ctx, root)
	if err != nil {
		t.Fatalf("Resolve after unmount = %v, want a world", err)
	}
	var unmounted *domain.ErrMachineUnmounted
	if _, err := CallWorld(w).FS().Resolve(ctx, "a.txt"); !errors.As(err, &unmounted) || unmounted.Machine != laptop {
		t.Fatalf("operation after unmount = %v, want ErrMachineUnmounted(m1)", err)
	}
	if err := CallWorld(w).Process().Start(ctx, "k", execenv.Cmd{Argv: []string{"true"}}); !errors.As(err, &unmounted) {
		t.Fatalf("Start after unmount = %v, want ErrMachineUnmounted", err)
	}
	if s := h.branches.snap(t, root); s.Focus.Machine != laptop || len(s.Mounts) != 0 {
		t.Fatalf("branch = %+v, want the focus kept and nothing mounted", s)
	}
}

// The default-machine approval is asked with the same server card as
// use_environment's, so the old client can show and answer it; an offline
// machine fails without asking, and nothing is mounted.
func TestResolveDefaultMachineCard(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	_, err := h.resolve.Do(ctx, root)
	var awaiting *ErrAwaitingApproval
	if !errors.As(err, &awaiting) {
		t.Fatalf("Resolve = %v, want ErrAwaitingApproval", err)
	}
	in := awaiting.Intent()
	if in.Approval == nil || in.Approval.Question != "是否允许本会话使用你的电脑「m1」？" || in.Approval.Default != MountDeny ||
		in.Subject.Target != string(laptop) || in.Subject.Label != "m1" {
		t.Fatalf("intent = %+v", in)
	}
	h.status.offline[laptop] = true
	w, err := h.resolve.Do(ctx, root)
	if err != nil {
		t.Fatalf("Resolve offline = %v, want a world whose operations fail", err)
	}
	var offline *ErrMachineOffline
	if _, err := CallWorld(w).FS().Resolve(ctx, "a.txt"); !errors.As(err, &offline) || offline.Machine != laptop {
		t.Fatalf("operation offline = %v, want ErrMachineOffline", err)
	}
	if s := h.branches.snap(t, root); len(s.Mounts) != 0 {
		t.Fatalf("offline machine mounted: %+v", s)
	}
}
