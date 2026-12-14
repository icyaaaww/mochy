package loop

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func entryNode(branch kernel.BranchID, seq kernel.Seq, id kernel.NodeID, role wire.Role, usage *wire.TokenUsage, parts ...wire.Part) wire.PathEntry {
	return wire.PathEntry{
		Ref: wire.NodeRef{Branch: branch, Seq: seq},
		Entry: wire.Node{
			ID:    id,
			Role:  role,
			Usage: usage,
			Parts: parts,
		},
	}
}

func TestEstimateContext(t *testing.T) {
	t.Run("no assistant usage returns false", func(t *testing.T) {
		entries := []wire.PathEntry{
			entryNode("b1", 1, "n1", wire.RoleUser, nil, wire.Text{Text: "hello"}),
			entryNode("b1", 2, "n2", wire.RoleAssistant, nil, wire.Text{Text: "hi"}),
		}
		if est, ok := EstimateContext(entries, nil, ""); ok || est != 0 {
			t.Fatalf("got (%d, %v), want (0, false)", est, ok)
		}
	})

	t.Run("anchors on latest usage plus delta bytes/4 and images", func(t *testing.T) {
		entries := []wire.PathEntry{
			entryNode("b1", 1, "n1", wire.RoleUser, nil, wire.Text{Text: "turn 1"}),
			entryNode("b1", 2, "n2", wire.RoleAssistant, &wire.TokenUsage{Input: 10_000, Output: 2_000}, wire.Text{Text: "reply 1"}),
			entryNode("b1", 3, "n3", wire.RoleUser, nil, wire.Text{Text: strings.Repeat("a", 400)}, wire.Image{Key: "img1"}),
			entryNode("b1", 4, "n4", wire.RoleTool, nil, wire.ToolResult{CallID: "c1", Content: strings.Repeat("b", 800)}),
		}
		est, ok := EstimateContext(entries, nil, "")
		// base 12_000 + (400 + 800)/4 = 300 + 1 image (1000) = 13_300
		if !ok || est != 13_300 {
			t.Fatalf("got (%d, %v), want (13300, true)", est, ok)
		}
	})

	t.Run("ignores superseded nodes", func(t *testing.T) {
		entries := []wire.PathEntry{
			entryNode("b1", 1, "n1", wire.RoleUser, nil, wire.Text{Text: "hi"}),
			entryNode("b1", 2, "n2", wire.RoleAssistant, &wire.TokenUsage{Input: 5000, Output: 500}, wire.Text{Text: "ok"}),
			{
				Ref: wire.NodeRef{Branch: "b1", Seq: 3},
				Entry: wire.Node{
					ID:         "n3",
					Role:       wire.RoleAssistant,
					Superseded: true,
					Usage:      &wire.TokenUsage{Input: 900_000, Output: 1000},
					Parts:      wire.Parts{wire.Text{Text: strings.Repeat("x", 10_000)}},
				},
			},
		}
		est, ok := EstimateContext(entries, nil, "")
		if !ok || est != 5500 {
			t.Fatalf("got (%d, %v), want (5500, true)", est, ok)
		}
	})

	t.Run("skips an image-only reply, which read only its prompt", func(t *testing.T) {
		pure := func(seq kernel.Seq, id kernel.NodeID, role wire.Role, usage *wire.TokenUsage, display string, parts ...wire.Part) wire.PathEntry {
			e := entryNode("b1", seq, id, role, usage, parts...)
			n := e.Entry.(wire.Node)
			n.Origin.Run, n.Display = "r_img", json.RawMessage(display)
			e.Entry = n
			return e
		}
		entries := []wire.PathEntry{
			entryNode("b1", 1, "n1", wire.RoleUser, nil, wire.Text{Text: "hi"}),
			entryNode("b1", 2, "n2", wire.RoleAssistant, &wire.TokenUsage{Input: 5000, Output: 500}, wire.Text{Text: "ok"}),
			pure(3, "n3", wire.RoleUser, nil, `{"pure_image":true}`, wire.Text{Text: strings.Repeat("p", 400)}),
			pure(4, "n4", wire.RoleAssistant, &wire.TokenUsage{Input: 12, Output: 100}, `{}`, wire.Image{Key: "out"}),
		}
		// 5500 + the image turn after it: 400/4 + one image.
		est, ok := EstimateContext(entries, nil, "")
		if !ok || est != 6600 {
			t.Fatalf("got (%d, %v), want (6600, true)", est, ok)
		}
	})

	t.Run("ignores pre-compaction usage on kept assistant tail", func(t *testing.T) {
		// Segment committed at b1:10 covers up_to b1:1, keeping assistant n2 (b1:2) raw.
		// n2 still has its pre-compaction 200K usage -> must NOT trigger repeat compaction!
		seg := &convdomain.SegmentView{
			ID:      "b1:10",
			UpTo:    wire.NodeRef{Branch: "b1", Seq: 1},
			Summary: "summary",
		}
		entries := []wire.PathEntry{
			entryNode("b1", 1, "n1", wire.RoleUser, nil, wire.Text{Text: "old"}),
			entryNode("b1", 2, "n2", wire.RoleAssistant, &wire.TokenUsage{Input: 200_000, Output: 5_000}, wire.Text{Text: "kept"}),
			entryNode("b1", 3, "n3", wire.RoleUser, nil, wire.Text{Text: "next"}),
		}
		if est, ok := EstimateContext(entries, seg, ""); ok || est != 0 {
			t.Fatalf("stale pre-compaction usage: got (%d, %v), want (0, false)", est, ok)
		}

		// Once a post-compaction epoch + assistant node commits (seq > 10), it anchors normally.
		entries = append(entries,
			wire.PathEntry{
				Ref:   wire.NodeRef{Branch: "b1", Seq: 11},
				Entry: wire.ContextEpochEntry{ContextEpoch: wire.ContextEpoch{SegmentID: "b1:10"}},
			},
			entryNode("b1", 12, "n4", wire.RoleAssistant, &wire.TokenUsage{Input: 15_000, Output: 1_000}, wire.Text{Text: "fresh"}),
			entryNode("b1", 13, "n5", wire.RoleUser, nil, wire.Text{Text: strings.Repeat("z", 400)}),
		)
		est, ok := EstimateContext(entries, seg, "")
		if !ok || est != 16_100 {
			t.Fatalf("post-compaction usage: got (%d, %v), want (16100, true)", est, ok)
		}
	})

	t.Run("forked child before segment ignores ancestor usage", func(t *testing.T) {
		// b1 forked from b0 at b0:5 and compacted up_to b0:4 at b1:6, keeping b0:5 raw.
		seg := &convdomain.SegmentView{
			ID:      "b1:6",
			UpTo:    wire.NodeRef{Branch: "b0", Seq: 4},
			Summary: "summary",
		}
		entries := []wire.PathEntry{
			entryNode("b0", 4, "n1", wire.RoleUser, nil, wire.Text{Text: "old"}),
			entryNode("b0", 5, "n2", wire.RoleAssistant, &wire.TokenUsage{Input: 180_000, Output: 2_000}, wire.Text{Text: "ancestor"}),
		}
		if est, ok := EstimateContext(entries, seg, ""); ok || est != 0 {
			t.Fatalf("ancestor usage before fork segment: got (%d, %v), want (0, false)", est, ok)
		}
	})
	t.Run("ignores off-path segment just like CompileContext", func(t *testing.T) {
		seg := &convdomain.SegmentView{
			ID:      "other:9",
			UpTo:    wire.NodeRef{Branch: "other", Seq: 8},
			Summary: "summary",
		}
		entries := []wire.PathEntry{
			entryNode("b1", 1, "n1", wire.RoleUser, nil, wire.Text{Text: "hi"}),
			entryNode("b1", 2, "n2", wire.RoleAssistant, &wire.TokenUsage{Input: 30_000, Output: 2_000}, wire.Text{Text: "ok"}),
		}
		est, ok := EstimateContext(entries, seg, "")
		if !ok || est != 32_000 {
			t.Fatalf("off-path segment: got (%d, %v), want (32000, true)", est, ok)
		}
	})
}

// The estimate counts what the next request shows beyond the anchored one.
// An epoch opened after the anchor replaces the snapshot that request
// showed, and the deltas before it, so it counts as the difference; a
// delta after the anchor with no epoch after it adds its text.
func TestEstimateContextCountsTheSnapshotOnce(t *testing.T) {
	epoch := func(seq kernel.Seq, text string) wire.PathEntry {
		return wire.PathEntry{Ref: wire.NodeRef{Branch: "b1", Seq: seq}, Entry: wire.ContextEpochEntry{Text: text}}
	}
	delta := func(seq kernel.Seq, text string) wire.PathEntry {
		return wire.PathEntry{Ref: wire.NodeRef{Branch: "b1", Seq: seq}, Entry: wire.ContextDeltaEntry{Text: text}}
	}
	skills := strings.Repeat("s", 80_000)
	head := []wire.PathEntry{
		entryNode("b1", 1, "n1", wire.RoleUser, nil, wire.Text{Text: "hi"}),
		epoch(2, skills),
		delta(3, strings.Repeat("d", 400)),
		entryNode("b1", 4, "n2", wire.RoleAssistant, &wire.TokenUsage{Input: 30_000, Output: 1_000}, wire.Text{Text: "ok"}),
	}
	next := entryNode("b1", 9, "n3", wire.RoleUser, nil, wire.Text{Text: strings.Repeat("u", 400)})
	for _, tc := range []struct {
		name string
		tail []wire.PathEntry
		want int
	}{
		{"delta after the anchor", []wire.PathEntry{delta(5, strings.Repeat("d", 800)), next}, 31_000 + 200 + 100},
		{"same snapshot rebaked", []wire.PathEntry{epoch(5, skills+strings.Repeat("d", 400)), next}, 31_000 + 100},
		{"rebake grows the snapshot", []wire.PathEntry{epoch(5, skills+strings.Repeat("g", 4_400)), next}, 31_000 + 1_000 + 100},
		{"rebake drops the skills", []wire.PathEntry{epoch(5, "env"), next}, 31_000 + (3+400-80_400)/4},
		{"rebake then a delta", []wire.PathEntry{epoch(5, skills), delta(6, strings.Repeat("d", 800)), next}, 31_000 - 100 + 200 + 100},
		{"superseded rebake", []wire.PathEntry{{Ref: wire.NodeRef{Branch: "b1", Seq: 5}, Entry: wire.Node{
			Role: wire.RoleInjection, Superseded: true, ContextEpoch: &wire.ContextEpoch{},
			Parts: wire.Parts{wire.Text{Text: "gone"}},
		}}, next}, 31_000 + 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			est, ok := EstimateContext(append(slices.Clone(head), tc.tail...), nil, "")
			if !ok || est != tc.want {
				t.Fatalf("got (%d, %v), want (%d, true)", est, ok, tc.want)
			}
		})
	}
}

// A Chat request shows no memory, so the memory an epoch froze counts
// toward the estimate only for an agent run.
func TestEstimateContextCountsMemoryOnlyWhereShown(t *testing.T) {
	skills := strings.Repeat("s", 80_000)
	epoch := func(seq kernel.Seq, memory ...string) wire.PathEntry {
		return wire.PathEntry{Ref: wire.NodeRef{Branch: "b1", Seq: seq}, Entry: wire.ContextEpochEntry{
			ContextEpoch: wire.ContextEpoch{MemoryFragments: memory}, Text: skills,
		}}
	}
	entries := []wire.PathEntry{
		entryNode("b1", 1, "n1", wire.RoleUser, nil, wire.Text{Text: "hi"}),
		epoch(2),
		entryNode("b1", 3, "n2", wire.RoleAssistant, &wire.TokenUsage{Input: 30_000, Output: 1_000}, wire.Text{Text: "ok"}),
		epoch(4, strings.Repeat("m", 8_000)),
		entryNode("b1", 5, "n3", wire.RoleUser, nil, wire.Text{Text: strings.Repeat("u", 400)}),
	}
	chat, ok := EstimateContext(entries, nil, wire.ModeChat)
	if !ok || chat != 31_000+100 {
		t.Fatalf("chat: got (%d, %v), want (%d, true)", chat, ok, 31_000+100)
	}
	agent, ok := EstimateContext(entries, nil, wire.ModeAgent)
	if !ok || agent < chat+2_000 {
		t.Fatalf("agent: got (%d, %v), want at least %d", agent, ok, chat+2_000)
	}
}

// Within one epoch, a switch between agent and chat changes what the next
// request shows: the anchored request counts its snapshot as the mode its
// reply records, the next one as its own.
func TestEstimateContextFollowsTheModeAcrossASwitch(t *testing.T) {
	ep := wire.PathEntry{Ref: wire.NodeRef{Branch: "b1", Seq: 2}, Entry: wire.ContextEpochEntry{
		ContextEpoch: wire.ContextEpoch{MemoryFragments: []string{strings.Repeat("m", 8_000)}}, Text: "env",
	}}
	at := func(mode string) []wire.PathEntry {
		reply := entryNode("b1", 3, "n2", wire.RoleAssistant, &wire.TokenUsage{Input: 30_000, Output: 1_000}, wire.Text{Text: "ok"})
		n := reply.Entry.(wire.Node)
		n.Origin.Mode = mode
		reply.Entry = n
		return []wire.PathEntry{
			entryNode("b1", 1, "n1", wire.RoleUser, nil, wire.Text{Text: "hi"}),
			ep, reply,
			entryNode("b1", 4, "n3", wire.RoleUser, nil, wire.Text{Text: strings.Repeat("u", 400)}),
		}
	}
	same, _ := EstimateContext(at(wire.ModeAgent), nil, wire.ModeAgent)
	if same != 31_000+100 {
		t.Fatalf("same mode: got %d, want %d", same, 31_000+100)
	}
	toAgent, _ := EstimateContext(at(wire.ModeChat), nil, wire.ModeAgent)
	toChat, _ := EstimateContext(at(wire.ModeAgent), nil, wire.ModeChat)
	if toAgent < same+2_000 || toChat > same-2_000 {
		t.Fatalf("chat to agent %d, agent to chat %d, want about %d plus and minus the memory", toAgent, toChat, same)
	}
}

func TestPlanProactiveCompactionAndNextStep(t *testing.T) {
	entries := []wire.PathEntry{
		entryNode("b1", 1, "n1", wire.RoleUser, nil, wire.Text{Text: "turn 1"}),
		entryNode("b1", 2, "n2", wire.RoleAssistant, &wire.TokenUsage{Input: 90_000, Output: 5_000}, wire.Text{Text: "reply 1"}),
		entryNode("b1", 3, "n3", wire.RoleUser, nil, wire.Text{Text: strings.Repeat("u", 20_000)}), // +5_000 -> 100_000
	}
	path := make([]PlanItem, len(entries))
	for i, e := range entries {
		path[i] = PlanItemOf(e)
	}

	if keep := PlanProactiveCompaction(entries, path, nil, 0, ""); keep != -1 {
		t.Fatalf("threshold 0 -> keep = %d, want -1", keep)
	}
	if keep := PlanProactiveCompaction(entries, path, nil, 100_001, ""); keep != -1 {
		t.Fatalf("below threshold -> keep = %d, want -1", keep)
	}
	if keep := PlanProactiveCompaction(entries, path, nil, 100_000, ""); keep != 1 {
		t.Fatalf("at threshold -> keep = %d, want 1", keep)
	}
}
