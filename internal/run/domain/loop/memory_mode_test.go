package loop

import (
	"slices"
	"testing"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func compileIn(t *testing.T, es []wire.PathEntry, seg *convdomain.SegmentView, cut int, mode string) CompiledPlan {
	t.Helper()
	p, err := CompileContext(CompileInput{Entries: es, Segment: seg, Snapshots: map[string]wire.ToolSnapshot{}, Cut: cut, Mode: mode})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A chat run's snapshot leaves out the epoch's memory, whatever kind of
// epoch holds it and whichever request (a round or a summary) shows it;
// an agent run, mode unset included, shows it.
func TestChatSnapshotShowsNoMemory(t *testing.T) {
	legacy := wire.Node{ID: "le", Role: wire.RoleInjection, Parts: wire.Parts{wire.Text{Text: envText("legacy env")}},
		ContextEpoch: &wire.ContextEpoch{MemoryFragments: []string{"m1"}}}
	for _, tc := range []struct {
		name      string
		epoch     wire.Entry
		withMem   []string
		withoutMe []string
	}{
		{"native", wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{MemoryFragments: []string{"m1"}}, Text: envText("env")},
			[]string{envText("env\n\nm1")}, []string{envText("env")}},
		{"older node", legacy, []string{envText("legacy env\n\nm1")}, []string{envText("legacy env")}},
		{"memory alone", wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{MemoryFragments: []string{"m1"}}},
			[]string{envText("m1")}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			es := push(timeline(wUser("u1", "hi")), tc.epoch)
			es = push(es, wAsst("a1", "ok"))
			cut := len(es)
			es = push(es, wUser("u2", "more"))
			for _, mode := range []string{"", wire.ModeAgent} {
				if got := snapshotTexts(t, compileIn(t, es, nil, 0, mode).Snapshot); !slices.Equal(got, tc.withMem) {
					t.Fatalf("mode %q snapshot = %q, want %q", mode, got, tc.withMem)
				}
			}
			for _, cutAt := range []int{0, cut} {
				if got := snapshotTexts(t, compileIn(t, es, nil, cutAt, wire.ModeChat).Snapshot); !slices.Equal(got, tc.withoutMe) {
					t.Fatalf("chat snapshot (cut %d) = %q, want %q", cutAt, got, tc.withoutMe)
				}
			}
		})
	}
}

// The memory sections an epoch opens for are stored as a set and folded
// back; another set opens a new epoch, the same set in another order does
// not, and an epoch from before the sections loaded none.
func TestMemorySectionsRebakeOnAnotherSet(t *testing.T) {
	snaps := map[string]wire.ToolSnapshot{}
	in := func(es []wire.PathEntry, sections ...string) ReconcileInput {
		return ReconcileInput{Entries: es, Snapshots: snaps, Env: wire.EnvState{MemorySections: sections}, Policy: ScopeRebakePolicy}
	}
	es := timeline(wUser("u1", "hi"))
	first := reconcile(in(es, "work", "home", "work"))
	if first.Kind != ReconcileEpoch || !slices.Equal(epochOf(t, first).Env.MemorySections, []string{"home", "work"}) {
		t.Fatalf("first epoch sections = %v", epochOf(t, first).Env.MemorySections)
	}
	if !slices.Equal(first.Folded.MemorySections, []string{"home", "work"}) {
		t.Fatalf("folded with next = %v", first.Folded.MemorySections)
	}
	es = commitReconcile(t, es, snaps, first)
	if got := FoldContext(es).MemorySections; !slices.Equal(got, []string{"home", "work"}) {
		t.Fatalf("folded sections = %v", got)
	}
	es = push(es, wAsst("a1", "ok"), wUser("u2", "more"))
	if r := reconcile(in(es, "work", "home")); r.Kind == ReconcileEpoch {
		t.Fatalf("same set in another order re-baked: %q", r.Reason)
	}
	r := reconcile(in(es, "home"))
	if r.Kind != ReconcileEpoch || r.Reason != scopeChanged || !slices.Equal(epochOf(t, r).Env.MemorySections, []string{"home"}) {
		t.Fatalf("another set = kind %v reason %q", r.Kind, r.Reason)
	}
	es = commitReconcile(t, es, snaps, r)
	es = push(es, wAsst("a2", "ok"), wUser("u3", "again"))
	if r := reconcile(in(es)); r.Kind != ReconcileEpoch || r.Reason != scopeChanged || len(epochOf(t, r).Env.MemorySections) != 0 {
		t.Fatalf("clearing the set = kind %v reason %q", r.Kind, r.Reason)
	}

	old := push(timeline(wUser("u1", "hi")), wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{Layout: ContextLayout}, Text: envText("env")})
	old = push(old, wAsst("a1", "ok"), wUser("u2", "more"))
	if r := reconcile(in(old)); r.Kind == ReconcileEpoch {
		t.Fatalf("older epoch without sections re-baked: %q", r.Reason)
	}
	if r := reconcile(in(old, "work")); r.Kind != ReconcileEpoch || r.Reason != scopeChanged {
		t.Fatalf("older epoch with a set = kind %v reason %q", r.Kind, r.Reason)
	}
}

func TestScopeRebakePolicyComparesSectionSets(t *testing.T) {
	for _, tc := range []struct {
		name       string
		prev, live []string
		want       bool
	}{
		{"none", nil, nil, false},
		{"none and empty", nil, []string{}, false},
		{"same", []string{"home", "work"}, []string{"home", "work"}, false},
		{"same reordered", []string{"home", "work"}, []string{"work", "home"}, false},
		{"added", []string{"home"}, []string{"home", "work"}, true},
		{"removed", []string{"home", "work"}, []string{"work"}, true},
		{"replaced", []string{"home"}, []string{"work"}, true},
		{"first set", nil, []string{"work"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reason, ok := ScopeRebakePolicy(RebakeInput{
				Folded: FoldedState{MemorySections: tc.prev},
				Env:    wire.EnvState{MemorySections: tc.live},
			})
			if ok != tc.want || ok && reason != scopeChanged {
				t.Fatalf("ScopeRebakePolicy = (%q, %v), want ok=%v", reason, ok, tc.want)
			}
		})
	}
}

// A chat run keeps the epoch's memory, sections and guide alike, so
// switching an agent's branch to chat and back opens no new epoch; an
// agent run with another set, or that can write files where the epoch's
// agent could not, does.
func TestChatRunKeepsTheEpochsMemory(t *testing.T) {
	snaps := map[string]wire.ToolSnapshot{}
	in := func(es []wire.PathEntry, mode string, readOnly bool, own ...string) ReconcileInput {
		live, ro := LiveMemory(mode, FoldContext(es), own, readOnly)
		return ReconcileInput{Entries: es, Snapshots: snaps, Env: wire.EnvState{MemorySections: live, MemoryReadOnly: ro}, Policy: ScopeRebakePolicy}
	}
	es := timeline(wUser("u1", "hi"))
	es = commitReconcile(t, es, snaps, reconcile(in(es, wire.ModeAgent, false, "work")))
	es = push(es, wAsst("a1", "ok"), wUser("u2", "as a chat"))
	if r := reconcile(in(es, wire.ModeChat, true)); r.Kind == ReconcileEpoch {
		t.Fatalf("switch to chat re-baked: %q", r.Reason)
	}
	es = push(es, wAsst("a2", "ok"), wUser("u3", "as the agent"))
	if r := reconcile(in(es, wire.ModeAgent, false, "work")); r.Kind == ReconcileEpoch {
		t.Fatalf("switch back to the agent re-baked: %q", r.Reason)
	}
	if r := reconcile(in(es, "", false, "home")); r.Kind != ReconcileEpoch || r.Reason != scopeChanged {
		t.Fatalf("another agent's set = kind %v reason %q", r.Kind, r.Reason)
	}
	if r := reconcile(in(es, wire.ModeAgent, true, "work")); r.Kind != ReconcileEpoch || r.Reason != scopeChanged {
		t.Fatalf("an agent without file tools over a writable guide = kind %v reason %q", r.Kind, r.Reason)
	}
	if got, ro := LiveMemory(wire.ModeChat, FoldedState{}, []string{"x"}, true); len(got) != 0 || ro {
		t.Fatalf("chat run over an epoch without memory state holds %v, read-only %v", got, ro)
	}
}

// An epoch a chat run opens holds the guide of the agent before it, so
// the agent coming back keeps it; over a read-only guide, an agent that
// can write files opens a new epoch for its own.
func TestChatOpenedEpochHoldsTheAgentsGuide(t *testing.T) {
	snaps := map[string]wire.ToolSnapshot{}
	in := func(es []wire.PathEntry, mode string, readOnly bool, own ...string) ReconcileInput {
		live, ro := LiveMemory(mode, FoldContext(es), own, readOnly)
		return ReconcileInput{Entries: es, Snapshots: snaps, Env: wire.EnvState{MemorySections: live, MemoryReadOnly: ro}, Policy: ScopeRebakePolicy}
	}
	es := timeline(wUser("u1", "hi"))
	es = commitReconcile(t, es, snaps, reconcile(in(es, wire.ModeAgent, true)))
	if got := FoldContext(es); !got.MemoryReadOnly {
		t.Fatalf("read-only guide not folded back: %+v", got)
	}
	es = push(es, wAsst("a1", "ok"), wUser("u2", "as a chat"))
	if r := reconcile(in(es, wire.ModeChat, true)); r.Kind == ReconcileEpoch {
		t.Fatalf("switch to chat re-baked: %q", r.Reason)
	}
	es = push(es, wAsst("a2", "ok"), wUser("u3", "with file tools"))
	if r := reconcile(in(es, wire.ModeAgent, false)); r.Kind != ReconcileEpoch || r.Reason != scopeChanged {
		t.Fatalf("an agent that can write over a read-only guide = kind %v reason %q", r.Kind, r.Reason)
	}
}
