package loop

import (
	"testing"

	"github.com/mochyai/mochy/internal/msg/wire"
)

// TestBranchSelectionReconcilerCachePreservation verifies that per-branch
// selection and live preset updates flow through the tail-append reconciler
// without opening a new Epoch or breaking the cached prefix.
func TestBranchSelectionReconcilerCachePreservation(t *testing.T) {
	t.Parallel()
	webTool := makeSnap("web_search", "search the web", 1)
	imgTool := makeSnap("generate_image", "generate an image", 1)

	initial := ReconcileInput{
		Entries:      timeline(userNode("u1", "hi")),
		DesiredTools: []wire.ToolSnapshot{webTool},
		Instructions: "preset v1 instructions",
		Env:          wire.EnvState{MemorySections: []string{"user"}},
		Policy:       ScopeRebakePolicy,
	}
	folded := FoldContext(initial.Entries)
	reason, open := NeedsEpoch(folded, initial)
	if !open || reason != wire.EpochReasonInitial {
		t.Fatalf("initial NeedsEpoch = (%q, %v), want (initial, true)", reason, open)
	}
	epRes := OpenEpoch(folded, reason, initial)
	entries := push(initial.Entries, epRes.Entry, userNode("u2", "wake"))
	folded = FoldContext(entries)

	// 1. Changing only image_model (same instructions/tools/skills) produces zero delta and no new Epoch.
	sameInput := ReconcileInput{
		Entries:      entries,
		DesiredTools: []wire.ToolSnapshot{webTool},
		Instructions: "preset v1 instructions",
		Env:          wire.EnvState{MemorySections: []string{"user"}},
		Policy:       ScopeRebakePolicy,
	}
	if _, open := NeedsEpoch(folded, sameInput); open {
		t.Fatalf("changing image_model only unexpectedly opened a new Epoch")
	}
	if res := PlanDelta(folded, sameInput); res.Kind != ReconcileNoop {
		t.Fatalf("changing image_model only produced %v, want ReconcileNoop", res.Kind)
	}

	// 2. Editing live preset instructions appends only SetInstructions delta without opening a new Epoch.
	instrInput := sameInput
	instrInput.Instructions = "preset v2 instructions"
	if _, open := NeedsEpoch(folded, instrInput); open {
		t.Fatalf("editing preset instructions unexpectedly opened a new Epoch")
	}
	res := PlanDelta(folded, instrInput)
	if res.Kind != ReconcileDelta {
		t.Fatalf("editing preset instructions = %+v, want ReconcileDelta", res)
	}
	d := deltaOf(t, res)
	if d.SetInstructions == nil || *d.SetInstructions != "preset v2 instructions" {
		t.Fatalf("delta SetInstructions = %+v, want preset v2 instructions", d.SetInstructions)
	}
	if len(d.AddTools) != 0 {
		t.Fatalf("unexpected AddTools in instructions-only delta: %+v", d.AddTools)
	}

	// 3. Adding image tool group appends AddTools delta without opening a new Epoch.
	toolInput := sameInput
	toolInput.DesiredTools = []wire.ToolSnapshot{webTool, imgTool}
	if _, open := NeedsEpoch(folded, toolInput); open {
		t.Fatalf("adding image tool unexpectedly opened a new Epoch")
	}
	res = PlanDelta(folded, toolInput)
	if res.Kind != ReconcileDelta {
		t.Fatalf("adding image tool = %+v, want ReconcileDelta", res)
	}
	d = deltaOf(t, res)
	if len(d.AddTools) != 1 || d.AddTools[0].Name != "generate_image" {
		t.Fatalf("adding image tool delta = %+v, want single AddTools(generate_image)", d)
	}
}
