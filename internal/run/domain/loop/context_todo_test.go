package loop

import (
	"strings"
	"testing"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

func TestContextEpochTodoGuidePresenceAndOrder(t *testing.T) {
	readSnap := snapOf(toolsdomain.ToolRead, "Read files", `{"type":"object"}`, 1)
	searchSnap := snapOf(toolsdomain.ToolWebSearch, "Web search", `{"type":"object"}`, 1)
	todoSnap := snapOf(toolsdomain.ToolUpdatePlan, "Task list", `{"type":"object"}`, 1)

	t.Run("included when update_plan is in DesiredTools and ordered after WebMonth before DisabledTools", func(t *testing.T) {
		snaps := map[string]wire.ToolSnapshot{}
		// Historical Bash call forces Bash into DisabledTools on this epoch.
		bashSnap := snapOf("Bash", "Run bash", `{"type":"object"}`, 1)
		es := timeline(
			wUser("u1", "start"),
			wAsst("a1", "", wire.ToolCall{CallID: "c0", Name: "Bash", Args: `{}`}),
			wTool("t0", "c0", "Bash", "ok"),
		)
		res := reconcile(ReconcileInput{
			Entries:      es,
			Snapshots:    snaps,
			DesiredTools: []wire.ToolSnapshot{readSnap, searchSnap, todoSnap},
			Instructions: "sys",
			Env:          wire.EnvState{WebMonth: "December 2026"},
			LookupFallback: func(name string) (wire.ToolSnapshot, bool) {
				if name == "Bash" {
					return bashSnap, true
				}
				return wire.ToolSnapshot{}, false
			},
		})
		if res.Kind != ReconcileEpoch {
			t.Fatalf("kind = %v, want ReconcileEpoch", res.Kind)
		}
		txt := wire.ContextText(res.Entry)
		if !strings.Contains(txt, todoEpochGuide) {
			t.Fatalf("epoch text missing todoEpochGuide:\n%s", txt)
		}
		monthIdx := strings.Index(txt, "Current month/year for time-sensitive web searches:")
		todoIdx := strings.Index(txt, todoEpochGuide)
		disabledIdx := strings.Index(txt, "The following declared tools are currently disabled or unavailable")
		untrustedIdx := strings.Index(txt, untrustedDataNote)
		ambientIdx := strings.Index(txt, ambientContextNote)
		if !(monthIdx >= 0 && monthIdx < todoIdx && todoIdx < disabledIdx && disabledIdx < untrustedIdx && untrustedIdx < ambientIdx) {
			t.Fatalf("unexpected section order (month=%d todo=%d disabled=%d untrusted=%d ambient=%d):\n%s",
				monthIdx, todoIdx, disabledIdx, untrustedIdx, ambientIdx, txt)
		}
		if strings.Contains(txt, "Active task list carried across context compaction") {
			t.Fatalf("uncompacted epoch must not include compaction carry section:\n%s", txt)
		}
	})

	t.Run("omitted when update_plan is absent from DesiredTools", func(t *testing.T) {
		snaps := map[string]wire.ToolSnapshot{}
		es := timeline(wUser("u1", "hello"))
		res := reconcile(ReconcileInput{
			Entries:      es,
			Snapshots:    snaps,
			DesiredTools: []wire.ToolSnapshot{readSnap},
			Instructions: "sys",
		})
		if res.Kind != ReconcileEpoch {
			t.Fatalf("kind = %v, want ReconcileEpoch", res.Kind)
		}
		if txt := wire.ContextText(res.Entry); strings.Contains(txt, todoEpochGuide) {
			t.Fatalf("epoch without update_plan must not include todoEpochGuide:\n%s", txt)
		}
	})

	t.Run("omitted when update_plan is only preserved as a disabled historical tool", func(t *testing.T) {
		snaps := map[string]wire.ToolSnapshot{}
		es := timeline(
			wUser("u1", "start"),
			wAsst("a1", "", wire.ToolCall{CallID: "c1", Name: toolsdomain.ToolUpdatePlan, Args: `{"todos":[{"content":"Plan","status":"in_progress"}]}`}),
			wTool("t1", "c1", toolsdomain.ToolUpdatePlan, "Plan shown (1 step; active: #1 Plan)."),
		)
		res := reconcile(ReconcileInput{
			Entries:      es,
			Snapshots:    snaps,
			DesiredTools: []wire.ToolSnapshot{readSnap},
			Instructions: "sys",
			LookupFallback: func(name string) (wire.ToolSnapshot, bool) {
				if name == toolsdomain.ToolUpdatePlan {
					return todoSnap, true
				}
				return wire.ToolSnapshot{}, false
			},
		})
		if res.Kind != ReconcileEpoch {
			t.Fatalf("kind = %v, want ReconcileEpoch", res.Kind)
		}
		if txt := wire.ContextText(res.Entry); strings.Contains(txt, todoEpochGuide) {
			t.Fatalf("epoch with disabled historical update_plan must not include todoEpochGuide:\n%s", txt)
		}
	})
}

func TestContextDeltaIncludesTodoGuideWhenAdded(t *testing.T) {
	readSnap := snapOf(toolsdomain.ToolRead, "Read files", `{"type":"object"}`, 1)
	todoSnap := snapOf(toolsdomain.ToolUpdatePlan, "Task list", `{"type":"object"}`, 1)
	snaps := map[string]wire.ToolSnapshot{}
	es := timeline(wUser("u1", "hi"))

	ep := reconcile(ReconcileInput{
		Entries:      es,
		Snapshots:    snaps,
		DesiredTools: []wire.ToolSnapshot{readSnap},
		Instructions: "sys",
	})
	if ep.Kind != ReconcileEpoch {
		t.Fatalf("initial kind = %v, want ReconcileEpoch", ep.Kind)
	}
	if strings.Contains(wire.ContextText(ep.Entry), todoEpochGuide) {
		t.Fatalf("initial epoch without update_plan should not carry todoEpochGuide")
	}
	es = commitReconcile(t, es, snaps, ep)

	// Adding update_plan via Delta emits todoEpochGuide once.
	added := reconcile(ReconcileInput{
		Entries:      es,
		Snapshots:    snaps,
		DesiredTools: []wire.ToolSnapshot{readSnap, todoSnap},
		Instructions: "sys",
	})
	if added.Kind != ReconcileDelta {
		t.Fatalf("add update_plan kind = %v, want ReconcileDelta", added.Kind)
	}
	deltaText := wire.ContextText(added.Entry)
	if !strings.Contains(deltaText, "Added tools now available: update_plan.") || !strings.Contains(deltaText, todoEpochGuide) {
		t.Fatalf("delta text missing Added tools or todoEpochGuide:\n%s", deltaText)
	}
	es = commitReconcile(t, es, snaps, added)

	// Subsequent steady-state round is a pure Noop and preserves Prefix Hash.
	p1, err := CompileContext(CompileInput{Entries: es, Snapshots: snaps})
	if err != nil {
		t.Fatal(err)
	}
	noop := reconcile(ReconcileInput{
		Entries:      es,
		Snapshots:    snaps,
		DesiredTools: []wire.ToolSnapshot{readSnap, todoSnap},
		Instructions: "sys",
	})
	if noop.Kind != ReconcileNoop {
		t.Fatalf("steady state kind = %v, want ReconcileNoop", noop.Kind)
	}
	es = push(es, wUser("u2", "continue"))
	p2, err := CompileContext(CompileInput{Entries: es, Snapshots: snaps})
	if err != nil {
		t.Fatal(err)
	}
	if chk := CheckPrefixDrift(p1.PrefixState(), p2.PrefixState()); !chk.Allowed {
		t.Fatalf("unexpected prefix drift after adding update_plan: %+v", chk)
	}
}

func TestPostCompactionEpochCarriesNumberedTodosAndStaysFrozen(t *testing.T) {
	readSnap := snapOf(toolsdomain.ToolRead, "Read files", `{"type":"object"}`, 1)
	todoSnap := snapOf(toolsdomain.ToolUpdatePlan, "Task list", `{"type":"object"}`, 1)
	snaps := map[string]wire.ToolSnapshot{}

	es := timeline(wUser("u1", "build feature"))
	ep1 := reconcile(ReconcileInput{
		Entries:      es,
		Snapshots:    snaps,
		DesiredTools: []wire.ToolSnapshot{readSnap, todoSnap},
		Instructions: "sys",
	})
	es = commitReconcile(t, es, snaps, ep1)

	// Model creates a 3-step plan, then advances step 1 -> step 2 before compaction.
	es = push(es,
		wAsst("a1", "", wire.ToolCall{CallID: "c1", Name: toolsdomain.ToolUpdatePlan, Args: `{"todos":[{"content":"Inspect code","status":"in_progress"},{"content":"Edit handler","status":"pending"},{"content":"Run tests","status":"pending"}]}`}),
		wTool("t1", "c1", toolsdomain.ToolUpdatePlan, "Plan shown (3 steps; active: #1 Inspect code)."),
		wAsst("a2", "", wire.ToolCall{CallID: "c2", Name: toolsdomain.ToolUpdatePlan, Args: `{"advance":true}`}),
		wTool("t2", "c2", toolsdomain.ToolUpdatePlan, "Step #1 completed; now on #2: Edit handler."),
		wAsst("a3", "working on step 2"),
	)

	seg := &convdomain.SegmentView{
		ID:      "seg-1",
		UpTo:    es[len(es)-1].Ref,
		Summary: "Inspected code; now editing handler.",
	}
	es = push(es, wUser("u2", "keep going"))

	ep2 := reconcile(ReconcileInput{
		Entries:      es,
		Segment:      seg,
		Snapshots:    snaps,
		DesiredTools: []wire.ToolSnapshot{readSnap, todoSnap},
		Instructions: "sys",
	})
	if ep2.Kind != ReconcileEpoch || ep2.Reason != wire.EpochReasonCompaction {
		t.Fatalf("post-compaction = (%v, %q), want (ReconcileEpoch, %q)", ep2.Kind, ep2.Reason, wire.EpochReasonCompaction)
	}
	wantCarry := todoEpochGuide +
		"\n\nActive task list carried across context compaction (1-based):\n" +
		"1. [completed] Inspect code\n" +
		"2. [in_progress] Edit handler\n" +
		"3. [pending] Run tests"
	gotText := wire.ContextText(ep2.Entry)
	if !strings.Contains(gotText, wantCarry) {
		t.Fatalf("post-compaction epoch text missing carried todos:\ngot:\n%s\nwant substring:\n%s", gotText, wantCarry)
	}
	es = commitReconcile(t, es, snaps, ep2)

	// Compile post-compaction round 1.
	p1, err := CompileContext(CompileInput{Entries: es, Segment: seg, Snapshots: snaps})
	if err != nil {
		t.Fatal(err)
	}

	// Next round updates todos via advance; epoch remains frozen (ReconcileNoop) and Prefix Hash stays clean.
	es = push(es,
		wAsst("a4", "", wire.ToolCall{CallID: "c3", Name: toolsdomain.ToolUpdatePlan, Args: `{"advance":true}`}),
		wTool("t3", "c3", toolsdomain.ToolUpdatePlan, "Step #2 completed; now on #3: Run tests."),
	)
	noop := reconcile(ReconcileInput{
		Entries:      es,
		Segment:      seg,
		Snapshots:    snaps,
		DesiredTools: []wire.ToolSnapshot{readSnap, todoSnap},
		Instructions: "sys",
	})
	if noop.Kind != ReconcileNoop {
		t.Fatalf("post-compaction steady round kind = %v, want ReconcileNoop", noop.Kind)
	}
	p2, err := CompileContext(CompileInput{Entries: es, Segment: seg, Snapshots: snaps})
	if err != nil {
		t.Fatal(err)
	}
	if chk := CheckPrefixDrift(p1.PrefixState(), p2.PrefixState()); !chk.Allowed {
		t.Fatalf("unexpected prefix drift across post-compaction todo update: %+v", chk)
	}

	// Complete step 3, then compact again: open list is empty so compaction epoch carries guide only.
	es = push(es,
		wAsst("a5", "", wire.ToolCall{CallID: "c4", Name: toolsdomain.ToolUpdatePlan, Args: `{"advance":true}`}),
		wTool("t4", "c4", toolsdomain.ToolUpdatePlan, "All 3 steps completed. Write your closing response to the user now."),
		wAsst("a6", "all done"),
	)
	seg2 := &convdomain.SegmentView{
		ID:      "seg-2",
		UpTo:    es[len(es)-1].Ref,
		Summary: "All steps completed.",
	}
	es = push(es, wUser("u3", "next task"))
	ep3 := reconcile(ReconcileInput{
		Entries:      es,
		Segment:      seg2,
		Snapshots:    snaps,
		DesiredTools: []wire.ToolSnapshot{readSnap, todoSnap},
		Instructions: "sys",
	})
	if ep3.Kind != ReconcileEpoch {
		t.Fatalf("second compaction kind = %v, want ReconcileEpoch", ep3.Kind)
	}
	ep3Text := wire.ContextText(ep3.Entry)
	if !strings.Contains(ep3Text, todoEpochGuide) {
		t.Fatalf("second compaction epoch missing todoEpochGuide:\n%s", ep3Text)
	}
	if strings.Contains(ep3Text, "Active task list carried across context compaction") {
		t.Fatalf("completed list must not be carried across compaction:\n%s", ep3Text)
	}
}

func TestPostCompactionEpochFoldsOnlyPreCompactionPrefix(t *testing.T) {
	readSnap := snapOf(toolsdomain.ToolRead, "Read files", `{"type":"object"}`, 1)
	todoSnap := snapOf(toolsdomain.ToolUpdatePlan, "Task list", `{"type":"object"}`, 1)

	t.Run("kept tail advance and completion do not distort pre-compaction carry", func(t *testing.T) {
		snaps := map[string]wire.ToolSnapshot{}
		es := timeline(wUser("u1", "build feature"))
		ep1 := reconcile(ReconcileInput{
			Entries:      es,
			Snapshots:    snaps,
			DesiredTools: []wire.ToolSnapshot{readSnap, todoSnap},
			Instructions: "sys",
		})
		es = commitReconcile(t, es, snaps, ep1)

		// Pre-compaction prefix establishes 2 steps with #1 in_progress.
		es = push(es,
			wAsst("a1", "", wire.ToolCall{CallID: "c1", Name: toolsdomain.ToolUpdatePlan, Args: `{"todos":[{"content":"Inspect","status":"in_progress"},{"content":"Verify","status":"pending"}]}`}),
			wTool("t1", "c1", toolsdomain.ToolUpdatePlan, "Plan shown (2 steps; active: #1 Inspect)."),
			wAsst("a2", "inspected"),
		)
		seg := &convdomain.SegmentView{
			ID:      "seg-tail-advance",
			UpTo:    es[len(es)-1].Ref,
			Summary: "Inspected code.",
		}

		// Kept tail after seg.UpTo advances #1 -> #2 and then completes #2.
		es = push(es,
			wUser("u2", "finish"),
			wAsst("a3", "", wire.ToolCall{CallID: "c2", Name: toolsdomain.ToolUpdatePlan, Args: `{"advance":true}`}),
			wTool("t2", "c2", toolsdomain.ToolUpdatePlan, "Step #1 completed; now on #2: Verify."),
			wAsst("a4", "", wire.ToolCall{CallID: "c3", Name: toolsdomain.ToolUpdatePlan, Args: `{"advance":true}`}),
			wTool("t3", "c3", toolsdomain.ToolUpdatePlan, "All 2 steps completed. Write your closing response to the user now."),
		)

		// Opening the compaction epoch must carry the pre-compaction state
		// (1: in_progress, 2: pending) before the kept tail, NOT the completed post-tail state.
		ep2 := reconcile(ReconcileInput{
			Entries:      es,
			Segment:      seg,
			Snapshots:    snaps,
			DesiredTools: []wire.ToolSnapshot{readSnap, todoSnap},
			Instructions: "sys",
		})
		if ep2.Kind != ReconcileEpoch || ep2.Reason != wire.EpochReasonCompaction {
			t.Fatalf("got (%v, %q), want compaction epoch", ep2.Kind, ep2.Reason)
		}
		wantCarry := "Active task list carried across context compaction (1-based):\n" +
			"1. [in_progress] Inspect\n" +
			"2. [pending] Verify"
		if txt := wire.ContextText(ep2.Entry); !strings.Contains(txt, wantCarry) {
			t.Fatalf("epoch text did not carry pre-compaction prefix:\ngot:\n%s\nwant substring:\n%s", txt, wantCarry)
		}
	})

	t.Run("brand-new plan in kept tail is not hoisted ahead of compaction handoff", func(t *testing.T) {
		snaps := map[string]wire.ToolSnapshot{}
		es := timeline(wUser("u1", "chat"), wAsst("a1", "hello"))
		seg := &convdomain.SegmentView{
			ID:      "seg-tail-new",
			UpTo:    es[len(es)-1].Ref,
			Summary: "Greeted user.",
		}
		// Plan is only created in the kept tail AFTER compaction boundary.
		es = push(es,
			wUser("u2", "now implement"),
			wAsst("a2", "", wire.ToolCall{CallID: "c1", Name: toolsdomain.ToolUpdatePlan, Args: `{"todos":[{"content":"Implement","status":"in_progress"}]}`}),
			wTool("t1", "c1", toolsdomain.ToolUpdatePlan, "Plan shown (1 step; active: #1 Implement)."),
		)
		ep := reconcile(ReconcileInput{
			Entries:      es,
			Segment:      seg,
			Snapshots:    snaps,
			DesiredTools: []wire.ToolSnapshot{readSnap, todoSnap},
			Instructions: "sys",
		})
		if ep.Kind != ReconcileEpoch {
			t.Fatalf("kind = %v, want ReconcileEpoch", ep.Kind)
		}
		txt := wire.ContextText(ep.Entry)
		if !strings.Contains(txt, todoEpochGuide) {
			t.Fatalf("epoch text missing todoEpochGuide:\n%s", txt)
		}
		if strings.Contains(txt, "Active task list carried across context compaction") {
			t.Fatalf("tail-only plan must not be carried in pre-tail compaction epoch:\n%s", txt)
		}
	})
}

func TestPlanRenameReplacesOldDeclarationWithHistory(t *testing.T) {
	old := snapOf("TodoWrite", "old", `{"type":"object"}`, 1)
	current := snapOf("update_plan", "current", `{"type":"object"}`, 1)
	snaps := map[string]wire.ToolSnapshot{}
	es := timeline(wUser("u1", "hi"))
	in := ReconcileInput{Entries: es, Snapshots: snaps, DesiredTools: []wire.ToolSnapshot{old}, Instructions: "sys"}
	es = commitReconcile(t, es, snaps, reconcile(in))
	in.Entries = append(es, timeline(wAsst("a1", "", wire.ToolCall{CallID: "c1", Name: old.Name, Args: `{"todos":[]}`}), wTool("t1", "c1", old.Name, "ok"))...)
	// Even a disabled plan must replay under the current declaration.
	disabled := in
	disabled.DesiredTools = nil
	disabled.LookupFallback = func(name string) (wire.ToolSnapshot, bool) {
		return current, name == current.Name
	}
	checkDisabled := func(in ReconcileInput) {
		t.Helper()
		got := OpenEpoch(FoldContext(in.Entries), wire.EpochReasonCompatVersion, in)
		if len(got.Folded.Tools) != 1 || got.Folded.Tools[0].Name != current.Name || !got.Folded.DisabledTools[current.Name] || len(got.Folded.ActiveTools()) != 0 {
			t.Fatalf("disabled plan: %+v, disabled: %v", got.Folded.Tools, got.Folded.DisabledTools)
		}
	}
	checkDisabled(disabled)
	in.DesiredTools = []wire.ToolSnapshot{current}
	migrated := reconcile(in)
	if migrated.Kind != ReconcileEpoch || len(migrated.Folded.Tools) != 1 || migrated.Folded.Tools[0].Name != current.Name || !strings.Contains(wire.ContextText(migrated.Entry), "update_plan(") {
		t.Fatalf("unexpected plan declarations: %+v, %s", migrated.Folded.Tools, wire.ContextText(migrated.Entry))
	}
	in.Entries = commitReconcile(t, in.Entries, snaps, migrated)
	disabled.Entries = append(in.Entries, timeline(wAsst("a2", "", wire.ToolCall{CallID: "c2", Name: current.Name, Args: `{"todos":[]}`}), wTool("t2", "c2", current.Name, "ok"))...)
	disabled.LookupFallback = nil
	checkDisabled(disabled)
	if got := reconcile(in); got.Kind != ReconcileNoop {
		t.Fatalf("migration repeated: %v", got.Kind)
	}
}
