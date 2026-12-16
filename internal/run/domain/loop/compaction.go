package loop

import (
	_ "embed"
	"strings"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// CompactionPrompt is the instruction a summary request ends with.
//
//go:embed compaction_prompt.md
var CompactionPrompt string

const (
	// handoffLead opens the summary in the requests after a compaction: a
	// user-role continuation message ahead of the kept verbatim tail.
	handoffLead = "This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.\n\nSummary:\n"
	// handoffTail instructs the continuing run to resume directly without
	// asking follow-up questions or recapping, and notes that the messages
	// immediately following were kept verbatim without being seen by the
	// summarizer.
	handoffTail = "\nContinue the conversation from where it left off without asking the user any further questions. Resume directly — do not acknowledge the summary, do not recap what was happening, do not preface with \"I'll continue\" or similar. Pick up the last task as if the break never happened.\n\nThe messages after this summary are the most recent messages from before compaction, kept verbatim. The summary was written without seeing them, so something it says has not happened yet may already have happened in them."
)

// Handoff is the message text a request shows for summary.
func Handoff(summary string) string { return handoffLead + summary + handoffTail }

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
// upstream TokenUsage (Input + Output) and read the conversation: a
// pure-image run's reply measured only its own prompt. It then adds UTF-8 bytes / 4 (plus a flat
// allowance per image) for what the next request shows beyond the anchored
// one: the messages committed after the anchor, and the change in context
// state. An epoch opened after the anchor replaces the snapshot the anchored
// request showed, along with the deltas before it, so it counts as the
// difference, which may be negative. A chat request shows no memory, so each
// side counts the snapshot as its own mode shows it: the next request as
// mode, the anchored one as the mode its reply records.
//
// An active segment takes effect on the timeline at the first non-superseded
// ContextEpoch carrying SegmentID == activeSeg.ID (opened before the first
// post-compaction model call). ok is false when no post-segment epoch or
// post-segment assistant usage exists yet, so callers skip proactive
// compaction and rely on passive overflow instead of compacting repeatedly.
func EstimateContext(entries []wire.PathEntry, seg *convdomain.SegmentView, mode string) (int, bool) {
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
	anchorMode := ""
	pureImage := collectPureImageRuns(entries)
	for i := len(entries) - 1; i > minIdx; i-- {
		n, ok := entries[i].Entry.(wire.Node)
		if !ok || n.Superseded || n.Role != wire.RoleAssistant || n.Usage == nil || pureImage[n.Origin.Run] {
			continue
		}
		total := n.Usage.Input + n.Usage.Output
		if total <= 0 {
			continue
		}
		anchorIdx = i
		base = int(total)
		anchorMode = n.Origin.Mode
		break
	}
	if anchorIdx < 0 {
		return 0, false
	}
	now := shownContextSize(entries, mode != wire.ModeChat)
	then := shownContextSize(entries[:anchorIdx+1], anchorMode != wire.ModeChat)
	body := bodySize(entries[anchorIdx+1:])
	grown := estimateSize{
		bytes:  body.bytes + now.bytes - then.bytes,
		images: body.images + now.images - then.images,
	}
	return max(base+grown.tokens(), 0), true
}

// PlanProactiveCompaction returns the PrevCut keep index (> 0) when proactive
// compaction should run before the next model call (threshold > 0, real
// post-segment usage exists, estimate >= threshold, and a compactable prefix
// exists), or -1 otherwise.
func PlanProactiveCompaction(entries []wire.PathEntry, path []PlanItem, seg *convdomain.SegmentView, threshold int, mode string) int {
	if threshold <= 0 {
		return -1
	}
	est, ok := EstimateContext(entries, seg, mode)
	if !ok || est < threshold {
		return -1
	}
	return PrevCut(path, SegmentAt(path, seg), len(path))
}

// estimateSize is a coarse request size: UTF-8 bytes and images.
type estimateSize struct{ bytes, images int }

func (s estimateSize) tokens() int { return s.bytes/4 + s.images*imageEstimateTokens }

func (s *estimateSize) addEntry(e wire.Entry) {
	n, ok := e.(wire.Node)
	if !ok {
		s.bytes += len(wire.ContextText(e))
		return
	}
	for _, p := range n.Parts {
		switch v := p.(type) {
		case wire.Text:
			s.bytes += len(v.Text)
		case wire.Reasoning:
			s.bytes += len(v.Text)
		case wire.ToolCall:
			s.bytes += len(v.Name) + len(v.Args)
		case wire.ToolResult:
			s.bytes += len(v.Content)
		case wire.Image:
			s.images++
		case wire.File:
			s.bytes += len(v.Name)
		}
	}
}

// shownContextSize is the size of the context state a request over entries
// shows: the current epoch's snapshot and the deltas after it. Deltas
// before the current epoch, and every earlier epoch, no longer show.
// Without withMemory the snapshot's memory is left out, as a Chat request
// leaves it out.
func shownContextSize(entries []wire.PathEntry, withMemory bool) estimateSize {
	var s estimateSize
	epoch := -1
	for i := len(entries) - 1; i >= 0; i-- {
		if _, ok := wire.ContextEpochOf(entries[i].Entry); ok && !superseded(entries[i].Entry) {
			epoch = i
			break
		}
	}
	if epoch >= 0 {
		if snap := snapshotOf(epoch, entries[epoch].Entry, withMemory); snap != nil {
			s.addEntry(wire.Node{Parts: snap.Parts()})
		}
	}
	for _, e := range entries[epoch+1:] {
		if _, ok := wire.ContextDeltaOf(e.Entry); ok && !superseded(e.Entry) {
			s.addEntry(e.Entry)
		}
	}
	return s
}

// bodySize is the size of the messages in entries, context entries left
// out: shownContextSize accounts for those.
func bodySize(entries []wire.PathEntry) estimateSize {
	var s estimateSize
	for _, e := range entries {
		if superseded(e.Entry) || wire.IsContextEntry(e.Entry) {
			continue
		}
		s.addEntry(e.Entry)
	}
	return s
}
