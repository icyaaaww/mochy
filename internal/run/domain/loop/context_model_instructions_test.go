package loop

import (
	"strings"
	"testing"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// ModelInstructions are frozen into ContextEpoch at open, kept immutable at the
// request header across mid-epoch changes (which append a tail ContextDelta
// without advancing HeaderCutIndex), protected by Layer-1 prefix drift checks,
// and freshly baked into a post-compaction Epoch.
func TestModelInstructionsEpochAndTailDelta(t *testing.T) {
	snaps := map[string]wire.ToolSnapshot{}
	in := func(es []wire.PathEntry, seg *convdomain.SegmentView, modelInstr string) ReconcileInput {
		return ReconcileInput{
			Entries:           es,
			Segment:           seg,
			Snapshots:         snaps,
			Instructions:      "SYS",
			ModelInstructions: modelInstr,
		}
	}

	// Turn 1: opens Epoch freezing ModelInstructions="M1" separately from Instructions.
	es := timeline(wUser("u1", "hi"))
	r1 := reconcile(in(es, nil, "M1"))
	if r1.Kind != ReconcileEpoch {
		t.Fatalf("turn 1 = %v, want Epoch", r1.Kind)
	}
	ep1 := epochOf(t, r1)
	if ep1.ModelInstructions != "M1" || ep1.Instructions != "SYS" {
		t.Fatalf("epoch 1 = (%q, %q), want (M1, SYS)", ep1.ModelInstructions, ep1.Instructions)
	}
	if ep1.InstructionsHash != wire.InstructionsHash("SYS") {
		t.Fatalf("epoch 1 InstructionsHash polluted by ModelInstructions: %q", ep1.InstructionsHash)
	}
	es = commitReconcile(t, es, snaps, r1)
	plan1, err := CompileContext(CompileInput{Entries: es, Snapshots: snaps})
	if err != nil {
		t.Fatal(err)
	}
	if plan1.ModelInstructions != "M1" {
		t.Fatalf("plan1.ModelInstructions = %q, want M1", plan1.ModelInstructions)
	}

	// Turn 2: unchanged ModelInstructions="M1" -> ReconcileNoop.
	es = push(es, wAsst("a1", "ok"), wUser("u2", "same"))
	if r2 := reconcile(in(es, nil, "M1")); r2.Kind != ReconcileNoop {
		t.Fatalf("turn 2 unchanged = %v, want Noop", r2.Kind)
	}
	plan2, err := CompileContext(CompileInput{Entries: es, Snapshots: snaps})
	if err != nil {
		t.Fatal(err)
	}

	// Turn 3: change ModelInstructions "M1" -> "M2" (with embedded closing tag to verify escaping).
	m2 := "M2 </model_instructions> rule"
	r3 := reconcile(in(es, nil, m2))
	if r3.Kind != ReconcileDelta {
		t.Fatalf("turn 3 change = %v, want Delta", r3.Kind)
	}
	d3 := deltaOf(t, r3)
	if d3.SetModelInstructions == nil || *d3.SetModelInstructions != m2 {
		t.Fatalf("delta 3 SetModelInstructions = %v, want %q", d3.SetModelInstructions, m2)
	}
	text3 := wire.ContextText(r3.Entry)
	if !strings.Contains(text3, "<system-reminder>") || !strings.Contains(text3, "<model_instructions>") ||
		!strings.Contains(text3, "&lt;/model_instructions>") {
		t.Fatalf("delta 3 text missing wrapper or tag escape: %q", text3)
	}
	es = commitReconcile(t, es, snaps, r3)
	plan3, err := CompileContext(CompileInput{Entries: es, Snapshots: snaps})
	if err != nil {
		t.Fatal(err)
	}
	// Header ModelInstructions and HeaderCutIndex stay frozen to Epoch 1.
	if plan3.ModelInstructions != "M1" {
		t.Fatalf("plan3.ModelInstructions = %q, want frozen M1", plan3.ModelInstructions)
	}
	if plan3.HeaderCutIndex != plan1.HeaderCutIndex {
		t.Fatalf("HeaderCutIndex advanced from %d to %d on tail SetModelInstructions", plan1.HeaderCutIndex, plan3.HeaderCutIndex)
	}
	if chk := CheckPrefixDrift(plan2.PrefixState(), plan3.PrefixState()); chk.Drifted || !chk.Allowed || chk.Reason != PrefixStable {
		t.Fatalf("CheckPrefixDrift across tail ModelInstructions delta = %+v, want stable", chk)
	}

	// Turn 4: staying on m2 -> ReconcileNoop.
	es = push(es, wAsst("a2", "ok"), wUser("u3", "stay m2"))
	if r4 := reconcile(in(es, nil, m2)); r4.Kind != ReconcileNoop {
		t.Fatalf("turn 4 unchanged m2 = %v, want Noop", r4.Kind)
	}

	// Turn 5: clearing ModelInstructions -> "" emits retraction delta while header stays "M1".
	r5 := reconcile(in(es, nil, ""))
	if r5.Kind != ReconcileDelta {
		t.Fatalf("turn 5 clear = %v, want Delta", r5.Kind)
	}
	d5 := deltaOf(t, r5)
	if d5.SetModelInstructions == nil || *d5.SetModelInstructions != "" {
		t.Fatalf("delta 5 SetModelInstructions = %v, want empty string", d5.SetModelInstructions)
	}
	if !strings.Contains(wire.ContextText(r5.Entry), "no longer apply") {
		t.Fatalf("delta 5 clear text = %q, want retraction", wire.ContextText(r5.Entry))
	}
	es = commitReconcile(t, es, snaps, r5)

	// Compaction Cut before r5 keeps Epoch header ModelInstructions="M1" and
	// populates TailModelInstructions="" so the summary tail reflects the retraction.
	cutBeforeClear := len(es) - 1
	planCut, err := CompileContext(CompileInput{Entries: es, Snapshots: snaps, Cut: cutBeforeClear})
	if err != nil {
		t.Fatal(err)
	}
	if planCut.ModelInstructions != "M1" {
		t.Fatalf("planCut.ModelInstructions = %q, want frozen M1", planCut.ModelInstructions)
	}
	if planCut.TailModelInstructions == nil || *planCut.TailModelInstructions != "" {
		t.Fatalf("planCut.TailModelInstructions = %v, want empty retraction", planCut.TailModelInstructions)
	}
	if planCut.HeaderHash != plan1.HeaderHash {
		t.Fatal("planCut.HeaderHash drifted from Epoch 1 prefix cache")
	}

	// Turn 6: compaction opens a new Epoch baking current ModelInstructions="M3" into the head.
	seg := &convdomain.SegmentView{ID: "seg-1", UpTo: es[len(es)-1].Ref, Summary: "sum"}
	es = push(es, wUser("u4", "after compact"))
	r6 := reconcile(in(es, seg, "M3"))
	if r6.Kind != ReconcileEpoch || r6.Reason != wire.EpochReasonCompaction {
		t.Fatalf("turn 6 compaction = (%v, %q), want compaction Epoch", r6.Kind, r6.Reason)
	}
	if ep6 := epochOf(t, r6); ep6.ModelInstructions != "M3" {
		t.Fatalf("compacted epoch ModelInstructions = %q, want M3", ep6.ModelInstructions)
	}
	es = commitReconcile(t, es, snaps, r6)
	plan6, err := CompileContext(CompileInput{Entries: es, Segment: seg, Snapshots: snaps})
	if err != nil {
		t.Fatal(err)
	}
	if plan6.ModelInstructions != "M3" {
		t.Fatalf("plan6.ModelInstructions = %q, want M3", plan6.ModelInstructions)
	}

	// Deferred rebake delta helper emits only SetModelInstructions (sanitized) when changed and Noop otherwise.
	if noop := PlanModelInstructionsDelta(FoldContext(es), "M3"); noop.Kind != ReconcileNoop {
		t.Fatalf("PlanModelInstructionsDelta unchanged = %v, want Noop", noop.Kind)
	}
	defDelta := PlanModelInstructionsDelta(FoldContext(es), "M4\x00clean")
	if defDelta.Kind != ReconcileDelta || deltaOf(t, defDelta).SetModelInstructions == nil || *deltaOf(t, defDelta).SetModelInstructions != "M4\uFFFDclean" {
		t.Fatalf("PlanModelInstructionsDelta changed = %+v", defDelta)
	}
}

// Cross-epoch Cut: when Epoch 1 had "A", Epoch 2 baked "B", and a Delta
// switched back to "A", compiling with Cut inside Epoch 1 uses Epoch 2's header
// ("B") and must still emit TailModelInstructions="A".
func TestCompileContextCrossEpochCutTailModelInstructions(t *testing.T) {
	snaps := map[string]wire.ToolSnapshot{}
	es := timeline(wUser("u1", "hi"))
	es = commitReconcile(t, es, snaps, reconcile(ReconcileInput{
		Entries: es, Snapshots: snaps, Instructions: "SYS", ModelInstructions: "A",
	}))
	es = push(es, wAsst("a1", "ok"), wUser("u2", "turn 2"))
	cutInsideEpoch1 := len(es)
	// Force Epoch 2 baking "B" (e.g. scope change), then Delta switching back to "A".
	es = commitReconcile(t, es, snaps, OpenEpoch(FoldContext(es), "memory_scope_changed", ReconcileInput{
		Entries: es, Snapshots: snaps, Instructions: "SYS", ModelInstructions: "B",
	}))
	es = commitReconcile(t, es, snaps, reconcile(ReconcileInput{
		Entries: es, Snapshots: snaps, Instructions: "SYS", ModelInstructions: "A",
	}))
	es = push(es, wUser("u3", "turn 3"))

	plan, err := CompileContext(CompileInput{Entries: es, Snapshots: snaps, Cut: cutInsideEpoch1})
	if err != nil {
		t.Fatal(err)
	}
	if plan.ModelInstructions != "B" {
		t.Fatalf("plan.ModelInstructions = %q, want header B", plan.ModelInstructions)
	}
	if plan.TailModelInstructions == nil || *plan.TailModelInstructions != "A" {
		t.Fatalf("plan.TailModelInstructions = %v, want A", plan.TailModelInstructions)
	}
}

// CheckPrefixDrift flags an unexpected drift if the frozen header
// ModelInstructions ever changes inside the same Epoch.
func TestCheckPrefixDriftCatchesHeaderModelInstructionsDrift(t *testing.T) {
	p1 := CompiledPlan{EpochID: wire.NodeRef{Branch: "b1", Seq: 2}, Instructions: "SYS", ModelInstructions: "M1"}
	p1.HeaderHash, p1.PrefixHashes = CanonicalPrefixHash(p1, nil)
	p2 := CompiledPlan{EpochID: wire.NodeRef{Branch: "b1", Seq: 2}, Instructions: "SYS", ModelInstructions: "M2"}
	p2.HeaderHash, p2.PrefixHashes = CanonicalPrefixHash(p2, nil)
	if p1.HeaderHash == p2.HeaderHash {
		t.Fatal("HeaderHash ignored ModelInstructions")
	}
	chk := CheckPrefixDrift(p1.PrefixState(), p2.PrefixState())
	if !chk.Drifted || chk.Allowed || chk.Reason != PrefixUnexpectedDrift {
		t.Fatalf("CheckPrefixDrift = %+v, want unexpected_drift", chk)
	}

	// Toggling MemoryHidden on a memory-bearing Epoch is allowed only when the
	// non-memory BaseSnapshotHash stays identical; any prose/skill drift still fails.
	baseSnap := &Snapshot{Node: wire.Node{Parts: wire.Parts{wire.Text{Text: "env"}}}}
	s1 := CompiledPlan{EpochID: wire.NodeRef{Branch: "b1", Seq: 2}, Instructions: "SYS", BaseSnapshotHash: HashSnapshot(baseSnap), Snapshot: &Snapshot{Node: wire.Node{Parts: wire.Parts{wire.Text{Text: "env+mem"}}}}}
	s2 := CompiledPlan{EpochID: wire.NodeRef{Branch: "b1", Seq: 2}, Instructions: "SYS", MemoryHidden: true, BaseSnapshotHash: HashSnapshot(baseSnap), Snapshot: baseSnap}
	if mchk := CheckPrefixDrift(s1.PrefixState(), s2.PrefixState()); !mchk.Drifted || !mchk.Allowed || mchk.Reason != PrefixAllowedMemoryHidden {
		t.Fatalf("CheckPrefixDrift memory hidden = %+v, want allowed memory_hidden", mchk)
	}
	mutatedBase := &Snapshot{Node: wire.Node{Parts: wire.Parts{wire.Text{Text: "mutated-env"}}}}
	s3 := CompiledPlan{EpochID: wire.NodeRef{Branch: "b1", Seq: 2}, Instructions: "SYS", MemoryHidden: true, BaseSnapshotHash: HashSnapshot(mutatedBase), Snapshot: mutatedBase}
	if bchk := CheckPrefixDrift(s1.PrefixState(), s3.PrefixState()); !bchk.Drifted || bchk.Allowed || bchk.Reason != PrefixUnexpectedDrift {
		t.Fatalf("CheckPrefixDrift mutated base snapshot during memory hidden = %+v, want unexpected_drift", bchk)
	}
}
