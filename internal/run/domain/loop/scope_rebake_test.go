package loop

import (
	"testing"

	"github.com/mochyai/mochy/internal/msg/wire"
)

const scopeChanged = "memory_scope_changed"

// A memory scope is the host-local scope plus the mounted cloud space: a
// change of either forces a re-bake, everything else leaves the Epoch alone.
func TestScopeRebakePolicyDecidesOnScopeChangeOnly(t *testing.T) {
	cs := func(avail bool, space, last, host string) wire.CloudSpaceState {
		return wire.CloudSpaceState{Available: avail, SpaceID: space, LastSpaceID: last, HostScope: host}
	}
	for _, tc := range []struct {
		name       string
		prev, live wire.CloudSpaceState
		want       bool
	}{
		{"unchanged host scope", cs(false, "", "", "h1"), cs(false, "", "", "h1"), false},
		{"unchanged space", cs(true, "A", "A", ""), cs(true, "A", "", ""), false},
		{"unchanged space and host scope", cs(true, "A", "A", "h1"), cs(true, "A", "", "h1"), false},
		{"nothing tracked", cs(false, "", "", ""), cs(false, "", "", ""), false},
		{"host scope appears", cs(false, "", "", ""), cs(false, "", "", "h1"), true},
		{"host scope switches", cs(false, "", "", "h1"), cs(false, "", "", "h2"), true},
		{"host scope disappears", cs(true, "A", "A", "h1"), cs(true, "A", "", ""), true},
		{"space switches", cs(true, "A", "A", ""), cs(true, "B", "", ""), true},
		{"space switches after offline", cs(false, "", "A", ""), cs(true, "B", "", ""), true},
		{"first space mounted", cs(false, "", "", ""), cs(true, "A", "", ""), false},
		{"space goes offline", cs(true, "A", "A", ""), cs(false, "", "", ""), false},
		{"same space back after offline", cs(false, "", "A", ""), cs(true, "A", "", ""), false},
		{"live space without identity", cs(true, "A", "A", ""), cs(true, "", "", ""), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reason, ok := ScopeRebakePolicy(RebakeInput{
				Folded: FoldedState{CloudSpace: tc.prev},
				Env:    wire.EnvState{CloudSpace: tc.live},
			})
			if ok != tc.want {
				t.Fatalf("ScopeRebakePolicy = (%q, %v), want ok=%v", reason, ok, tc.want)
			}
			if ok && reason != scopeChanged {
				t.Fatalf("reason = %q, want %q", reason, scopeChanged)
			}
			if !ok && reason != "" {
				t.Fatalf("no re-bake carries reason %q", reason)
			}
		})
	}
}

// Wired as the Reconciler's policy, a cloud space switch opens a new Epoch
// with the scope reason, while a turn in the unchanged scope stays inside the
// current Epoch.
func TestScopeRebakePolicyOpensEpochOnCloudSpaceSwitch(t *testing.T) {
	readSnap := snapOf("Read", "Read files", `{"type":"object"}`, 1)
	snaps := map[string]wire.ToolSnapshot{}
	envOf := func(space string) wire.EnvState {
		return wire.EnvState{CloudSpace: wire.CloudSpaceState{Available: true, SpaceID: space}}
	}
	in := func(es []wire.PathEntry, env wire.EnvState) ReconcileInput {
		return ReconcileInput{Entries: es, Snapshots: snaps, DesiredTools: []wire.ToolSnapshot{readSnap},
			Env: env, Policy: ScopeRebakePolicy}
	}

	es := timeline(wUser("u1", "read my memory"))
	first := reconcile(in(es, envOf("space-A")))
	if first.Kind != ReconcileEpoch || first.Reason != wire.EpochReasonInitial {
		t.Fatalf("first turn = kind %v reason %q, want initial Epoch", first.Kind, first.Reason)
	}
	es = commitReconcile(t, es, snaps, first)
	es = push(es, wAsst("a1", "ok"), wUser("u2", "again"))

	if same := reconcile(in(es, envOf("space-A"))); same.Kind == ReconcileEpoch {
		t.Fatalf("unchanged space re-baked with reason %q", same.Reason)
	}

	switched := reconcile(in(es, envOf("space-B")))
	if switched.Kind != ReconcileEpoch || switched.Reason != scopeChanged {
		t.Fatalf("space switch = kind %v reason %q, want Epoch %q", switched.Kind, switched.Reason, scopeChanged)
	}
	ep, ok := wire.ContextEpochOf(switched.Entry)
	if !ok || ep.Env.CloudSpace.SpaceID != "space-B" {
		t.Fatalf("re-baked Epoch space = (%q, %v), want space-B", ep.Env.CloudSpace.SpaceID, ok)
	}
	es = commitReconcile(t, es, snaps, switched)
	es = push(es, wAsst("a2", "ok"), wUser("u3", "and again"))

	if settled := reconcile(in(es, envOf("space-B"))); settled.Kind == ReconcileEpoch {
		t.Fatalf("turn after re-bake in the same space re-baked again with reason %q", settled.Reason)
	}
}

// A host-local scope is tracked even when no cloud tool is active, so a
// pure chat re-bakes when it changes and never re-bakes while it holds.
func TestScopeRebakePolicyOpensEpochOnHostScopeChange(t *testing.T) {
	snaps := map[string]wire.ToolSnapshot{}
	envOf := func(host string) wire.EnvState {
		return wire.EnvState{CloudSpace: wire.CloudSpaceState{HostScope: host}}
	}
	in := func(es []wire.PathEntry, env wire.EnvState) ReconcileInput {
		return ReconcileInput{Entries: es, Snapshots: snaps, Env: env, Policy: ScopeRebakePolicy}
	}

	es := timeline(wUser("u1", "hello"))
	first := reconcile(in(es, envOf("host-1")))
	if first.Kind != ReconcileEpoch {
		t.Fatalf("first turn = kind %v, want Epoch", first.Kind)
	}
	ep, ok := wire.ContextEpochOf(first.Entry)
	if !ok || ep.Env.CloudSpace.HostScope != "host-1" {
		t.Fatalf("Epoch host scope = (%q, %v), want host-1", ep.Env.CloudSpace.HostScope, ok)
	}
	es = commitReconcile(t, es, snaps, first)
	es = push(es, wAsst("a1", "hi"), wUser("u2", "more"))

	if same := reconcile(in(es, envOf("host-1"))); same.Kind == ReconcileEpoch {
		t.Fatalf("unchanged host scope re-baked with reason %q", same.Reason)
	}

	changed := reconcile(in(es, envOf("host-2")))
	if changed.Kind != ReconcileEpoch || changed.Reason != scopeChanged {
		t.Fatalf("host scope change = kind %v reason %q, want Epoch %q", changed.Kind, changed.Reason, scopeChanged)
	}
	es = commitReconcile(t, es, snaps, changed)
	es = push(es, wAsst("a2", "hi"), wUser("u3", "more"))

	if settled := reconcile(in(es, envOf("host-2"))); settled.Kind == ReconcileEpoch {
		t.Fatalf("turn after re-bake in the same host scope re-baked again with reason %q", settled.Reason)
	}
}
