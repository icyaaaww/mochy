package loop

import (
	_ "embed"
	"strings"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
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

// imageEstimateTokens is the coarse token estimate added for an image part
// committed after the latest upstream usage anchor.
const imageEstimateTokens = 1000

// EstimateContext estimates the prompt tokens for the next model request over
// entries under active segment seg. It anchors on the latest non-superseded
// assistant node committed strictly after seg took effect that carries real
// upstream TokenUsage (Input + Output), then adds UTF-8 bytes / 4 (plus a flat
// allowance per image) for entries committed after that anchor.
//
// An active segment takes effect on the timeline at the first non-superseded
// ContextEpoch carrying SegmentID == activeSeg.ID (opened before the first
// post-compaction model call). ok is false when no post-segment epoch or
// post-segment assistant usage exists yet, so callers skip proactive
// compaction and rely on passive overflow instead of compacting repeatedly.
func EstimateContext(entries []wire.PathEntry, seg *convdomain.SegmentView) (int, bool) {
	minIdx := -1
	if activeSeg, _ := activeSegmentOf(entries, seg); activeSeg != nil {
		epochIdx := -1
		for i, e := range entries {
			if superseded(e.Entry) {
				continue
			}
			if ep, ok := wire.ContextEpochOf(e.Entry); ok && ep.SegmentID == activeSeg.ID {
				epochIdx = i
				break
			}
		}
		if epochIdx < 0 {
			return 0, false
		}
		minIdx = epochIdx
	}

	anchorIdx := -1
	base := 0
	for i := len(entries) - 1; i > minIdx; i-- {
		n, ok := entries[i].Entry.(wire.Node)
		if !ok || n.Superseded || n.Role != wire.RoleAssistant || n.Usage == nil {
			continue
		}
		total := n.Usage.Input + n.Usage.Output
		if total <= 0 {
			continue
		}
		anchorIdx = i
		base = int(total)
		break
	}
	if anchorIdx < 0 {
		return 0, false
	}
	return base + estimateEntriesTokens(entries[anchorIdx+1:]), true
}

// PlanProactiveCompaction returns the PrevCut keep index (> 0) when proactive
// compaction should run before the next model call (threshold > 0, real
// post-segment usage exists, estimate >= threshold, and a compactable prefix
// exists), or -1 otherwise.
func PlanProactiveCompaction(entries []wire.PathEntry, path []PlanItem, seg *convdomain.SegmentView, threshold int) int {
	if threshold <= 0 {
		return -1
	}
	est, ok := EstimateContext(entries, seg)
	if !ok || est < threshold {
		return -1
	}
	return PrevCut(path, SegmentAt(path, seg), len(path))
}

func estimateEntriesTokens(entries []wire.PathEntry) int {
	bytes, images := 0, 0
	for _, e := range entries {
		if n, ok := e.Entry.(wire.Node); ok {
			if n.Superseded {
				continue
			}
			if wire.IsContextEntry(n) {
				if text := wire.ContextText(n); text != "" {
					bytes += len(text)
				}
				continue
			}
			for _, p := range n.Parts {
				switch v := p.(type) {
				case wire.Text:
					bytes += len(v.Text)
				case wire.Reasoning:
					bytes += len(v.Text)
				case wire.ToolCall:
					bytes += len(v.Name) + len(v.Args)
				case wire.ToolResult:
					bytes += len(v.Content)
				case wire.Image:
					images++
				case wire.File:
					bytes += len(v.Name)
				}
			}
			continue
		}
		if text := wire.ContextText(e.Entry); text != "" {
			bytes += len(text)
		}
	}
	return bytes/4 + images*imageEstimateTokens
}
