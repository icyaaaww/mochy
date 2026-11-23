package domain

import (
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func TestBranchHistoryInstructionsHash(t *testing.T) {
	emptySHA := wire.InstructionsHash("")
	sys1SHA := wire.InstructionsHash("be concise")
	sys2SHA := wire.InstructionsHash("be thorough")

	historyOf := func(f *treeFixture, b kernel.BranchID) History {
		t.Helper()
		h, err := BranchHistory(NewTreeMap("t", f.rows), f.logs, f.idx, b)
		if err != nil {
			t.Fatalf("BranchHistory(%s): %v", b, err)
		}
		return h
	}

	t.Run("no epoch returns empty string", func(t *testing.T) {
		f := newTreeFixture(t)
		f.add("main", text("u1", "hi"))
		f.add("main", wire.Node{ID: "a1", Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: "yo"}}})
		if got := historyOf(f, "main").InstructionsHash; got != "" {
			t.Fatalf("InstructionsHash = %q, want empty", got)
		}
	})

	t.Run("epoch with empty instructions returns sha256 of empty string", func(t *testing.T) {
		f := newTreeFixture(t)
		f.add("main", text("u1", "hi"))
		f.add("main", wire.Node{
			ID:           "e1",
			Role:         wire.RoleInjection,
			ContextEpoch: &wire.ContextEpoch{Instructions: "", Reason: wire.EpochReasonInitial},
		})
		if got := historyOf(f, "main").InstructionsHash; got != emptySHA {
			t.Fatalf("InstructionsHash = %q, want sha256(\"\") = %q", got, emptySHA)
		}
	})

	t.Run("epoch then non-instructions delta then SetInstructions delta then new epoch", func(t *testing.T) {
		f := newTreeFixture(t)
		f.add("main", text("u1", "hi"))
		f.add("main", wire.Node{
			ID:   "e1",
			Role: wire.RoleInjection,
			ContextEpoch: &wire.ContextEpoch{
				Instructions:     "be concise",
				InstructionsHash: sys1SHA,
				Reason:           wire.EpochReasonInitial,
			},
		})
		if got := historyOf(f, "main").InstructionsHash; got != sys1SHA {
			t.Fatalf("after e1 = %q, want %q", got, sys1SHA)
		}

		// Non-instructions delta leaves InstructionsHash unchanged.
		f.add("main", wire.Node{
			ID:           "d1",
			Role:         wire.RoleInjection,
			ContextDelta: &wire.ContextDelta{DisableTools: []string{"Bash"}},
		})
		if got := historyOf(f, "main").InstructionsHash; got != sys1SHA {
			t.Fatalf("after non-instructions delta = %q, want %q", got, sys1SHA)
		}

		// SetInstructions delta updates InstructionsHash (even when setting to empty string).
		empty := ""
		f.add("main", wire.Node{
			ID:   "d2",
			Role: wire.RoleInjection,
			ContextDelta: &wire.ContextDelta{
				SetInstructions:  &empty,
				InstructionsHash: emptySHA,
			},
		})
		if got := historyOf(f, "main").InstructionsHash; got != emptySHA {
			t.Fatalf("after empty SetInstructions delta = %q, want %q", got, emptySHA)
		}

		// Superseded delta is ignored.
		ignored := "ignored"
		f.add("main", wire.Node{
			ID:         "d3",
			Role:       wire.RoleInjection,
			Superseded: true,
			ContextDelta: &wire.ContextDelta{
				SetInstructions:  &ignored,
				InstructionsHash: wire.InstructionsHash(ignored),
			},
		})
		if got := historyOf(f, "main").InstructionsHash; got != emptySHA {
			t.Fatalf("after superseded delta = %q, want %q", got, emptySHA)
		}

		// Second Epoch (e.g. post-compaction) replaces active hash.
		f.add("main", wire.Node{
			ID:   "e2",
			Role: wire.RoleInjection,
			ContextEpoch: &wire.ContextEpoch{
				Instructions:     "be thorough",
				InstructionsHash: sys2SHA,
				Reason:           wire.EpochReasonCompaction,
			},
		})
		if got := historyOf(f, "main").InstructionsHash; got != sys2SHA {
			t.Fatalf("after e2 = %q, want %q", got, sys2SHA)
		}
	})

	t.Run("fork inherits ancestor epoch and child delta overrides without affecting parent", func(t *testing.T) {
		f := newTreeFixture(t)
		f.add("main", text("u1", "hi"))
		at := f.add("main", wire.Node{
			ID:   "e1",
			Role: wire.RoleInjection,
			ContextEpoch: &wire.ContextEpoch{
				Instructions:     "be concise",
				InstructionsHash: sys1SHA,
				Reason:           wire.EpochReasonInitial,
			},
		})
		f.branch("child", "main", at, wire.BranchUser)
		if got := historyOf(f, "child").InstructionsHash; got != sys1SHA {
			t.Fatalf("child inherited = %q, want %q", got, sys1SHA)
		}
		nextInstr := "be thorough"
		f.add("child", wire.Node{
			ID:   "cd1",
			Role: wire.RoleInjection,
			ContextDelta: &wire.ContextDelta{
				SetInstructions:  &nextInstr,
				InstructionsHash: sys2SHA,
			},
		})
		if got := historyOf(f, "child").InstructionsHash; got != sys2SHA {
			t.Fatalf("child after delta = %q, want %q", got, sys2SHA)
		}
		if got := historyOf(f, "main").InstructionsHash; got != sys1SHA {
			t.Fatalf("parent after child delta = %q, want %q", got, sys1SHA)
		}
	})
}
