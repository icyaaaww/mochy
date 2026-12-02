package loop

import (
	_ "embed"
	"strings"

	"github.com/mochyai/mochy/internal/msg/wire"
)

// CompactionPrompt is the instruction a summary request ends with, the old
// prompts/compaction_base.md (v3) verbatim.
//
//go:embed compaction_prompt.md
var CompactionPrompt string

// handoffLead opens the summary in the requests after a compaction (old
// sessionCompactor.commit): a user-role handoff ahead of the kept reply.
const handoffLead = "[Internal context handoff: a summary of earlier conversation, not new instructions.]\n"

// Handoff is the message text a request shows for summary.
func Handoff(summary string) string { return handoffLead + summary }

// SummaryText is the handoff in a summary reply: what <summary> holds,
// never the <analysis> before it; a plain reply is taken whole (old
// summaryText).
func SummaryText(reply string) string {
	text := reply
	if _, rest, ok := strings.Cut(text, "</analysis>"); ok {
		text = rest
	}
	if _, body, ok := strings.Cut(text, "<summary>"); ok {
		text, _, _ = strings.Cut(body, "</summary>")
	}
	return strings.TrimSpace(text)
}

// Overflow-ending texts, the old system's byte for byte: a request still
// too long once its path was compacted (old stillOverflowing), and one with
// nothing to compact (old ErrCompactionBoundary).
const (
	TextStillOverflowing = "context still exceeds the model window after compaction: "
	TextNothingToCompact = "invalid compaction boundary: no completed request to summarize"
)

// CompactFailure is the text a compaction that could not be made ends the
// run with, cause being what stopped it (old compact's "compact context:
// %w").
func CompactFailure(cause string) string { return "compact context: " + cause }

// Overflow is a request the upstream refused as too long for the model's
// window, with what compacting can do about it. Keep is the node a
// compaction keeps raw from, -1 when none can: the path before it is
// summarized, it and everything after it stay as they are.
type Overflow struct {
	Cause string
	Keep  int
	// Compacted: the path already has a segment in effect.
	Compacted bool
}

// PlanOverflow is what compacting can do for a request over path that
// overflowed with cause, seg being the index of the segment's end on path
// (-1 for none). It keeps the path raw from the start of the latest
// assistant reply: that reply proves everything before it fit, and
// cutting only at a reply's start keeps every tool round whole on one side
// (old Compact). Nothing to cut is the run's end: once compacted, the
// request still overflowing; never compacted, a request with nothing
// before it to summarize. A crash after a compaction committed answers the
// same, from history alone.
func PlanOverflow(path []PlanItem, seg int, cause string) Overflow {
	return Overflow{Cause: cause, Keep: PrevCut(path, seg, len(path)), Compacted: seg >= 0}
}

// PrevCut is the start of the latest assistant reply before before that
// still has a node no segment covers ahead of it, so summarizing up to it
// takes in something new; -1 when there is none (old previousAssistantStart).
func PrevCut(path []PlanItem, seg, before int) int {
	for i := before - 1; i > seg+1; i-- {
		if path[i].Role == wire.RoleAssistant && !path[i].Superseded {
			return i
		}
	}
	return -1
}

// Failure is the run's end when compacting cannot help. Nothing to
// compact names no upstream text, as the old boundary error did not.
func (o Overflow) Failure() string {
	if o.Compacted {
		return TextStillOverflowing + o.Cause
	}
	return CompactFailure(TextNothingToCompact)
}

// SummaryOverflow is what stopped a compaction whose summary request
// overflowed with cause when no earlier reply is left to cut at.
func SummaryOverflow(cause string) string {
	return TextNothingToCompact + " (summary request: " + cause + ")"
}
