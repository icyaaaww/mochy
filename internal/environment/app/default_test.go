//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

const host kernel.MachineID = "m-host"

// withHost adds the server's own host to o1's machines, as the desktop
// registers it.
func withHost(h *harness) *harness {
	h.machines[host] = domain.MachineInfo{Machine: host, Owner: owner, Host: true}
	return h
}

// operate resolves branch b for a round and runs one operation on it.
func operate(t *testing.T, h *harness, b kernel.BranchID) error {
	t.Helper()
	ctx := context.Background()
	w, err := h.resolve.Do(ctx, b)
	if err != nil {
		return err
	}
	_, err = CallWorld(w).FS().Resolve(ctx, "x")
	return err
}

// focusedOn reports whether b has machine m mounted alone and focused.
func focusedOn(t *testing.T, h *harness, b kernel.BranchID, m kernel.MachineID) bool {
	s := h.branches.snap(t, b)
	return s.Focus.Machine == m && len(s.Mounts) == 1 && s.Mounts[0].Machine == m
}

// On the desktop, a branch with no focus works on this host, mounted and
// focused without asking, while the owner never chose a default.
func TestNoFocusWorksOnTheHost(t *testing.T) {
	h := withHost(newHarness(t))
	if err := operate(t, h, root); err != nil {
		t.Fatal(err)
	}
	if !focusedOn(t, h, root, host) {
		t.Fatalf("branch %+v; want the host mounted and focused", h.branches.snap(t, root))
	}
}

// Without a sandbox, an owner works on their only machine, mounted and
// focused without a card: with nowhere else to run, even an earlier choice
// of none or a revoked machine leaves the one machine in use.
func TestNoFocusWorksOnTheOnlyMachine(t *testing.T) {
	for name, set := range map[string]func(*harness){
		"never chosen": func(*harness) {},
		"chosen none":  func(h *harness) { h.defaults[owner] = "" },
		"chosen gone":  func(h *harness) { h.defaults[owner] = "m-gone" },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			set(h)
			if err := operate(t, h, root); err != nil {
				t.Fatalf("operate = %v; want the only machine used", err)
			}
			if !focusedOn(t, h, root, laptop) {
				t.Fatalf("branch %+v; want m1 mounted and focused", h.branches.snap(t, root))
			}
		})
	}
}

// A default the owner chose wins over the host.
func TestNoFocusWorksOnTheChosenDefault(t *testing.T) {
	h := withHost(newHarness(t))
	h.defaults[owner] = laptop
	if err := operate(t, h, root); err != nil {
		t.Fatal(err)
	}
	if !focusedOn(t, h, root, laptop) {
		t.Fatalf("branch %+v; want the chosen laptop", h.branches.snap(t, root))
	}
}

// With two or more machines and no usable default (none chosen, or one no
// longer the owner's), a branch with no focus has no focus.
func TestNoUsableDefaultAmongSeveralMachinesHasNoFocus(t *testing.T) {
	for name, def := range map[string]kernel.MachineID{"none chosen": "", "gone": "m-gone"} {
		t.Run(name, func(t *testing.T) {
			h := withHost(newHarness(t))
			h.defaults[owner] = def
			if err := operate(t, h, root); !errors.Is(err, domain.ErrNoFocus) {
				t.Fatalf("operate = %v; want ErrNoFocus", err)
			}
			if s := h.branches.snap(t, root); len(s.Mounts) != 0 {
				t.Fatalf("branch %+v; want nothing mounted", s)
			}
		})
	}
}

// An offline default is reported, not mounted, so it is picked up once it
// is back.
func TestOfflineDefaultIsNotMounted(t *testing.T) {
	h := withHost(newHarness(t))
	h.status.offline[host] = true
	var offline *ErrMachineOffline
	if err := operate(t, h, root); !errors.As(err, &offline) || offline.Machine != host {
		t.Fatalf("operate = %v; want ErrMachineOffline", err)
	}
	if s := h.branches.snap(t, root); len(s.Mounts) != 0 {
		t.Fatalf("branch %+v; want nothing mounted", s)
	}
	h.status.offline[host] = false
	if err := operate(t, h, root); err != nil || !focusedOn(t, h, root, host) {
		t.Fatalf("back online: %v, %+v; want the host", err, h.branches.snap(t, root))
	}
}

// A branch focused on a machine stays there: the default only fills in
// for no focus.
func TestFocusedBranchIgnoresTheDefault(t *testing.T) {
	ctx := context.Background()
	h := withHost(newHarness(t))
	if err := h.apply.Do(ctx, h.settle(root, laptop)); err != nil {
		t.Fatal(err)
	}
	if err := operate(t, h, root); err != nil || !focusedOn(t, h, root, laptop) {
		t.Fatalf("operate = %v, %+v; want the focused laptop kept", err, h.branches.snap(t, root))
	}
}

// A branch focused on a sandbox where no sandbox is configured, as when a
// conversation moved from a deployment with one, has no usable focus and
// works on the default.
func TestForeignSandboxFocusWorksOnTheDefault(t *testing.T) {
	ctx := context.Background()
	h := withHost(newHarness(t))
	e, v, err := h.branches.Get(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	e.FocusSandbox(domain.SandboxFocus{Key: "k", Handle: "h"})
	if _, err := h.branches.Save(ctx, e, v); err != nil {
		t.Fatal(err)
	}
	if err := operate(t, h, root); err != nil || !focusedOn(t, h, root, host) {
		t.Fatalf("operate = %v, %+v; want the host", err, h.branches.snap(t, root))
	}
}

// On a sandbox deployment a branch with no focus works in the sandbox,
// even with a default machine chosen: the default does not take its place.
func TestSandboxDeploymentKeepsTheSandbox(t *testing.T) {
	h := newSandboxHarness(t, true)
	h.defaults[owner] = laptop
	if err := operate(t, h.harness, root); err != nil {
		t.Fatal(err)
	}
	if s := h.branches.snap(t, root); s.Focus.Sandbox == (domain.SandboxFocus{}) || len(s.Mounts) != 0 {
		t.Fatalf("branch %+v; want the sandbox focused and no machine mounted", s)
	}
}

// use_environment switches to the owner's default without asking, and
// still asks for any other machine.
func TestUseDefaultNeedsNoApproval(t *testing.T) {
	r := newUseRig(t)
	r.defaults[owner] = "m2"
	out, err := r.do(laptop)
	if err != nil || out.Ask == nil {
		t.Fatalf("other machine = %+v, %v; want an approval asked", out, err)
	}
	out, err = r.do("m2")
	if err != nil || out.Ask != nil || !out.Mounted || out.Focused.Status.ID != "m2" {
		t.Fatalf("default = %+v, %v; want m2 mounted and focused, unasked", out, err)
	}
	if !focusedOn(t, r.harness, root, "m2") {
		t.Fatalf("branch %+v; want m2", r.branches.snap(t, root))
	}
}

// OwnerDefault.Get and Set read and update the owner's default machine:
// never chosen is the host when present, else the only machine without a
// sandbox; "" records a choice of none, and foreign, revoked or unknown
// machines are refused. Get names the host whatever the default, so a
// picker can offer it, and says whether a sandbox runs instead.
func TestOwnerDefault(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.machines["mx"] = domain.MachineInfo{Machine: "mx", Owner: "o2"}
	h.machines["mr"] = domain.MachineInfo{Machine: "mr", Owner: owner, Revoked: true}
	u := NewOwnerDefault(h.repos(), h.machines, SandboxPlan{}, h.clock)
	get := func(want DefaultView) {
		t.Helper()
		if got, err := u.Get(ctx, me); err != nil || got != want {
			t.Fatalf("Get = %+v, %v; want %+v", got, err, want)
		}
	}

	get(DefaultView{Machine: laptop})
	sandboxed := NewOwnerDefault(h.repos(), h.machines, SandboxPlan{Provider: "docker"}, h.clock)
	if got, err := sandboxed.Get(ctx, me); err != nil || got != (DefaultView{Sandbox: true}) {
		t.Fatalf("Get with a sandbox = %+v, %v; want no default", got, err)
	}
	withHost(h)
	get(DefaultView{Machine: host, Host: host})
	if err := u.Set(ctx, me, laptop); err != nil {
		t.Fatal(err)
	}
	get(DefaultView{Machine: laptop, Host: host})
	for _, bad := range []kernel.MachineID{"mx", "mr", "m-unknown"} {
		if err := u.Set(ctx, me, bad); !errors.Is(err, domain.ErrForeignOwner) {
			t.Fatalf("Set(%q) = %v; want ErrForeignOwner", bad, err)
		}
	}
	get(DefaultView{Machine: laptop, Host: host})
	if err := u.Set(ctx, me, ""); err != nil {
		t.Fatal(err)
	}
	get(DefaultView{Host: host})
	if err := u.Set(ctx, me, host); err != nil {
		t.Fatal(err)
	}
	get(DefaultView{Machine: host, Host: host})
	if err := u.Set(ctx, me, laptop); err != nil {
		t.Fatal(err)
	}
	h.machines["m2"] = domain.MachineInfo{Machine: "m2", Owner: owner}
	h.machines[laptop] = domain.MachineInfo{Machine: laptop, Owner: owner, Revoked: true}
	get(DefaultView{Host: host})
	delete(h.machines, "m2")
	get(DefaultView{Machine: host, Host: host})
}
