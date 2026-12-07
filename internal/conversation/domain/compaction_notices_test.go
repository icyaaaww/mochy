package domain

import (
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func TestBranchHistoryContextSummary(t *testing.T) {
	historyOf := func(f *treeFixture, b kernel.BranchID) History {
		t.Helper()
		h, err := BranchHistory(NewTreeMap("t", f.rows), f.logs, f.idx, b)
		if err != nil {
			t.Fatalf("BranchHistory(%s): %v", b, err)
		}
		return h
	}

	t.Run("branch own segment sets summary and latest segment wins", func(t *testing.T) {
		f := newTreeFixture(t)
		u1 := f.add("main", text("u1", "first"))
		a1 := f.add("main", wire.Node{ID: "a1", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "reply 1"}}})
		u2 := f.add("main", text("u2", "second"))
		f.add("main", wire.Node{ID: "a2", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "reply 2"}}})
		f.put("main", wire.Segment{UpTo: u1, Summary: "older summary"}, 0)
		f.put("main", wire.Segment{UpTo: a1, Summary: "active summary"}, 0)

		h := historyOf(f, "main")
		if h.ContextStart != f.nos["u2"] || h.ContextSummary != "active summary" {
			t.Fatalf("got start=%d summary=%q, want start=%d summary=%q", h.ContextStart, h.ContextSummary, f.nos["u2"], "active summary")
		}
		_ = u2
	})

	t.Run("empty summary stays empty and child fork drops ancestor segment", func(t *testing.T) {
		f := newTreeFixture(t)
		u1 := f.add("main", text("u1", "first"))
		f.add("main", wire.Node{ID: "a1", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "reply"}}})
		f.put("main", wire.Segment{UpTo: u1, Summary: ""}, 0)
		h := historyOf(f, "main")
		if h.ContextStart != f.nos["a1"] || h.ContextSummary != "" {
			t.Fatalf("empty summary: start=%d summary=%q", h.ContextStart, h.ContextSummary)
		}

		// Replace with non-empty summary on main, then fork child after a1.
		f.put("main", wire.Segment{UpTo: u1, Summary: "main summary"}, 0)
		forkAt := NodeRef{Branch: "main", Seq: kernel.Seq(len(f.logs["main"]))}
		f.branch("child", "main", forkAt, wire.BranchUser)
		f.add("child", text("u2", "child follow-up"))

		mainH := historyOf(f, "main")
		if mainH.ContextSummary != "main summary" {
			t.Fatalf("main summary = %q, want main summary", mainH.ContextSummary)
		}
		childH := historyOf(f, "child")
		if childH.ContextStart != 0 || childH.ContextSummary != "" {
			t.Fatalf("child inherited ancestor segment: start=%d summary=%q", childH.ContextStart, childH.ContextSummary)
		}
	})
}

func TestBranchHistorySkillUpdateNotices(t *testing.T) {
	historyOf := func(f *treeFixture, b kernel.BranchID) History {
		t.Helper()
		h, err := BranchHistory(NewTreeMap("t", f.rows), f.logs, f.idx, b)
		if err != nil {
			t.Fatalf("BranchHistory(%s): %v", b, err)
		}
		return h
	}

	t.Run("native and legacy deltas, superseded and non-skill ignored, tool anchor skipped", func(t *testing.T) {
		f := newTreeFixture(t)

		// Delta before any visible message gets AfterNo == 0.
		f.put("main", wire.ContextDeltaEntry{
			ContextDelta: wire.ContextDelta{
				SkillsAdded: []wire.SkillSummary{{Name: "zeta"}, {Name: "alpha"}},
			},
			Text: "<system-reminder>\nadded alpha, zeta\n</system-reminder>",
		}, 0)
		firstDeltaRef := NodeRef{Branch: "main", Seq: kernel.Seq(len(f.logs["main"]))}

		// Epoch with skills must NOT emit a notice.
		f.put("main", wire.ContextEpochEntry{
			ContextEpoch: wire.ContextEpoch{
				Env: wire.EnvState{Skills: []wire.SkillSummary{{Name: "alpha"}}},
			},
			Text: "<system-reminder>\nepoch\n</system-reminder>",
		}, 0)

		u1 := f.add("main", text("u1", "question"))
		f.add("main", wire.Node{ID: "a1", Role: wire.RoleAssistant, Parts: wire.Parts{
			wire.Text{Text: "calling tool"},
			wire.ToolCall{CallID: "c1", Name: "read", Args: "{}"},
		}})
		f.add("main", wire.Node{ID: "tr1", Role: wire.RoleTool, Parts: wire.Parts{
			wire.ToolResult{CallID: "c1", Name: "read", Status: wire.ToolOK, Content: "ok"},
		}})

		// Non-skill delta (instructions/tools only) must NOT emit a notice.
		instr := "new instructions"
		f.put("main", wire.ContextDeltaEntry{
			ContextDelta: wire.ContextDelta{SetInstructions: &instr, DisableTools: []string{"Bash"}},
			Text:         "<system-reminder>\ntools changed\n</system-reminder>",
		}, 0)

		// Mixed native delta right after a RoleTool must anchor to a1 (not tr1).
		f.put("main", wire.ContextDeltaEntry{
			ContextDelta: wire.ContextDelta{
				SkillsAdded:   []wire.SkillSummary{{Name: "gamma"}},
				SkillsUpdated: []wire.SkillSummary{{Name: "beta"}, {Name: "alpha"}},
				SkillsRemoved: []string{"zeta", "delta"},
			},
			Text: "<system-reminder>\nmixed skill change\n</system-reminder>",
		}, 0)
		mixedDeltaRef := NodeRef{Branch: "main", Seq: kernel.Seq(len(f.logs["main"]))}

		// Legacy RoleInjection superseded delta must be skipped.
		f.add("main", wire.Node{
			ID:         "legacy-sup",
			Role:       wire.RoleInjection,
			Superseded: true,
			Parts:      wire.Parts{wire.Text{Text: "superseded text"}},
			ContextDelta: &wire.ContextDelta{
				SkillsAdded: []wire.SkillSummary{{Name: "ignored"}},
			},
		})

		// Legacy non-superseded RoleInjection delta joins wire.Text parts verbatim.
		legacyRef := f.add("main", wire.Node{
			ID:    "legacy-live",
			Role:  wire.RoleInjection,
			Parts: wire.Parts{wire.Text{Text: "<system-reminder>\n"}, wire.Text{Text: "legacy removed\n</system-reminder>"}},
			ContextDelta: &wire.ContextDelta{
				SkillsRemoved: []string{"gamma"},
			},
		})

		// Compact after u1: pre-compaction notices remain projected with their original anchors.
		f.put("main", wire.Segment{UpTo: u1, Summary: "summary"}, 0)

		h := historyOf(f, "main")
		if len(h.ContextNotices) != 3 {
			t.Fatalf("got %d notices, want 3: %+v", len(h.ContextNotices), h.ContextNotices)
		}

		n0 := h.ContextNotices[0]
		if n0.ID != "ctx:"+wire.FormatRef(firstDeltaRef) || n0.AfterNo != 0 ||
			!reflect.DeepEqual(n0.Added, []string{"alpha", "zeta"}) ||
			len(n0.Updated) != 0 || len(n0.Removed) != 0 ||
			n0.Text != "<system-reminder>\nadded alpha, zeta\n</system-reminder>" {
			t.Fatalf("notice[0] = %+v", n0)
		}

		n1 := h.ContextNotices[1]
		if n1.ID != "ctx:"+wire.FormatRef(mixedDeltaRef) || n1.AfterNo != f.nos["a1"] ||
			!reflect.DeepEqual(n1.Added, []string{"gamma"}) ||
			!reflect.DeepEqual(n1.Updated, []string{"alpha", "beta"}) ||
			!reflect.DeepEqual(n1.Removed, []string{"delta", "zeta"}) ||
			n1.Text != "<system-reminder>\nmixed skill change\n</system-reminder>" {
			t.Fatalf("notice[1] = %+v, want AfterNo=%d", n1, f.nos["a1"])
		}

		n2 := h.ContextNotices[2]
		if n2.ID != "ctx:"+wire.FormatRef(legacyRef) || n2.AfterNo != f.nos["a1"] ||
			!reflect.DeepEqual(n2.Removed, []string{"gamma"}) ||
			n2.Text != "<system-reminder>\nlegacy removed\n</system-reminder>" {
			t.Fatalf("notice[2] = %+v", n2)
		}
	})

	t.Run("fork inherits ancestor skill deltas up to fork point", func(t *testing.T) {
		f := newTreeFixture(t)
		f.add("main", text("u1", "hi"))
		f.put("main", wire.ContextDeltaEntry{
			ContextDelta: wire.ContextDelta{SkillsAdded: []wire.SkillSummary{{Name: "anc"}}},
			Text:         "ancestor delta",
		}, 0)
		ancRef := NodeRef{Branch: "main", Seq: kernel.Seq(len(f.logs["main"]))}
		f.branch("child", "main", ancRef, wire.BranchUser)

		// Delta added on main AFTER the fork must not leak into child.
		f.put("main", wire.ContextDeltaEntry{
			ContextDelta: wire.ContextDelta{SkillsAdded: []wire.SkillSummary{{Name: "main-only"}}},
			Text:         "main only",
		}, 0)
		f.add("child", text("u2", "child msg"))

		childH := historyOf(f, "child")
		if len(childH.ContextNotices) != 1 || childH.ContextNotices[0].ID != "ctx:"+wire.FormatRef(ancRef) ||
			childH.ContextNotices[0].AfterNo != f.nos["u1"] {
			t.Fatalf("child notices = %+v", childH.ContextNotices)
		}
	})
}
