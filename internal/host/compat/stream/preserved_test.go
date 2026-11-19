package stream

import (
	"testing"

	"github.com/mochyai/mochy/internal/agui"
	"github.com/mochyai/mochy/internal/execution/domain"
)

func TestPreservedResetKeepsItsHistoryIdentity(t *testing.T) {
	for _, takeover := range []bool{false, true} {
		l := newLog(t).genStart(1, 1).openRound(1, "").
			ev(agui.NewReasoningStart("old"), agui.NewReasoningMessageContent("old:reasoning", "thought"),
				agui.NewToolCallStart("c", "read", "old"), agui.NewToolCallArgs("c", "{"))
		reset := agui.PreservedRound(1, "old")
		if takeover {
			l.gen = 2
			l.add(domain.Chunk{Kind: domain.ChunkGenStart, Kept: "old"})
		} else {
			l.ev(reset)
		}
		l.openRound(1, "old").ev(agui.NewTextMessageStart("new"), agui.NewTextMessageContent("new", "done"), agui.NewTextMessageEnd("new")).seal(completed)
		frames, aborted := serve(t, Fresh(), &follower{l: l})
		if aborted {
			t.Fatal("aborted")
		}
		var discarded int
		for _, f := range frames {
			if f.typ() == "TOOL_CALL_END" {
				t.Fatal("unexecuted call received end")
			}
			if !f.is(RoundDiscardName) {
				continue
			}
			discarded++
			v := f.ev["value"].(map[string]any)
			if v["message_id"] != "old" || v["preserved"] != true {
				t.Fatal(v)
			}
		}
		if discarded != 1 {
			t.Fatalf("preserved resets = %d", discarded)
		}
		if p := ResumeRound(l.head()); p.RoundAfter != "old" {
			t.Fatal(p)
		}
	}
}
