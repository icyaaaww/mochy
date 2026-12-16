package loop

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/runevent"
)

func pathOf(roles ...wire.Role) []PlanItem {
	out := make([]PlanItem, len(roles))
	for i, r := range roles {
		out[i] = PlanItem{ID: kernel.NodeID(fmt.Sprint("n", i)), Role: r}
	}
	return out
}

const (
	u = wire.RoleUser
	a = wire.RoleAssistant
	r = wire.RoleTool
)

// Old TestPreviousAssistantStart: each cut is one completed request
// earlier, at an assistant's start; a prefix holding only the summary has
// nothing new to summarize.
func TestPrevCut(t *testing.T) {
	path := pathOf(u, a, r, a, u)
	var cuts []int
	for cut := len(path); ; {
		if cut = PrevCut(path, -1, cut); cut < 0 {
			break
		}
		cuts = append(cuts, cut)
	}
	if fmt.Sprint(cuts) != "[3 1]" {
		t.Fatalf("cuts = %v", cuts)
	}
	// The segment ends at n0; only it is before the reply at n1.
	if got := PrevCut(pathOf(u, a, u), 0, 3); got != -1 {
		t.Fatalf("cut after the segment's end = %d", got)
	}
	// The segment ends at n0 and n1 is raw before the reply at n2.
	if got := PrevCut(pathOf(u, u, a), 0, 3); got != 2 {
		t.Fatalf("cut = %d", got)
	}
}

// Compaction keeps the latest reply raw; nothing to cut ends the run, as
// a request still too long once compacted or one with nothing to summarize.
func TestPlanOverflow(t *testing.T) {
	cause := "context_length_exceeded"
	tests := []struct {
		name    string
		path    []PlanItem
		seg     int
		keep    int
		failure string
	}{
		{"tool result overflows: keep the call", pathOf(u, a, r), -1, 1, ""},
		{"long user turn: keep the reply before it", pathOf(u, a, u), -1, 1, ""},
		{"a first request alone", pathOf(u), -1, -1, "compact context: invalid compaction boundary: no completed request to summarize"},
		{"compacted and still too long", pathOf(u, a, u), 0, -1, TextStillOverflowing + cause},
		{"compacted, newer replies since", pathOf(u, a, r, a, u), 0, 3, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			o := PlanOverflow(tc.path, tc.seg, cause)
			if o.Keep != tc.keep || o.Keep < 0 && o.Failure() != tc.failure {
				t.Fatalf("overflow %+v, failure %q", o, o.Failure())
			}
		})
	}
	// The old system's texts byte for byte (old compact's "compact
	// context: %w" around the boundary error).
	if s := CompactFailure(SummaryOverflow(cause)); s != "compact context: invalid compaction boundary: no completed request to summarize (summary request: "+cause+")" {
		t.Fatalf("summary overflow %q", s)
	}
}

// An overflow compacts before anything else but a stop; with nothing to
// compact it fails the run as a context overflow with the text above.
func TestNextStepOverflow(t *testing.T) {
	v := AttemptView{Run: "r", LastRole: wire.RoleUser, LastRun: "r", LastNode: "u", Started: true}
	pending := []InputItem{{ID: "i", Seq: 1}}
	s := NextStep(v, StepInput{Overflow: &Overflow{Cause: "x", Keep: 3}, Pending: pending})
	if s.Kind != StepCompact || s.Keep != 3 {
		t.Fatalf("step %+v", s)
	}
	s = NextStep(v, StepInput{Overflow: &Overflow{Cause: "x", Keep: -1, Compacted: true}})
	if s.Kind != StepFinish || s.Outcome.Kind != OutcomeFailed || s.Outcome.Failure != runevent.FailureContextOverflow ||
		s.Outcome.Reason != TextStillOverflowing+"x" || s.Outcome.Anchor != "u" {
		t.Fatalf("step %+v", s)
	}
	s = NextStep(v, StepInput{Overflow: &Overflow{Cause: "x", Keep: -1}})
	if s.Outcome.Failure != runevent.FailureContextOverflow ||
		s.Outcome.Reason != "compact context: invalid compaction boundary: no completed request to summarize" {
		t.Fatalf("nothing to compact: %+v", s.Outcome)
	}
	if s := NextStep(v, StepInput{Overflow: &Overflow{Keep: 3}, StopRequested: true}); s.Kind != StepCancel {
		t.Fatalf("stop: %+v", s)
	}
}

// Old TestSummaryText.
func TestSummaryText(t *testing.T) {
	for _, tc := range []struct{ name, output, want string }{
		{"plain", "Handoff", "Handoff"},
		{"cc-wrapped", "<analysis>Do not carry this forward</analysis>\n<summary>Handoff</summary>", "Handoff"},
		{"unclosed-summary", "<summary>Handoff", "Handoff"},
		{"unwrapped-after-analysis", "<analysis>Notes</analysis>\nHandoff", "Handoff"},
		{"analysis-only", "<analysis>Notes</analysis>", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := SummaryText(tc.output); got != tc.want {
				t.Fatalf("summary = %q", got)
			}
		})
	}
	if !strings.HasPrefix(CompactionPrompt, "CRITICAL: Respond with TEXT ONLY.") {
		t.Fatalf("prompt starts %q", CompactionPrompt[:40])
	}
	h := Handoff("body")
	for _, want := range []string{
		"This session is being continued from a previous conversation",
		"\n\nSummary:\nbody\n",
		"Continue the conversation from where it left off without asking the user any further questions.",
		"The messages after this summary are the most recent messages from before compaction, kept verbatim.",
	} {
		if !strings.Contains(h, want) {
			t.Fatalf("Handoff missing %q: %s", want, h)
		}
	}
}
