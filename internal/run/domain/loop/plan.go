package loop

import (
	"slices"
	"strings"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// PlanItem is what the plan needs of one timeline entry, a node or a
// context entry: Ref is its position; EmptyInjection marks an entry the
// model is shown nothing of (an injection node with empty Parts, or a
// context entry with empty Text, such as an empty-prose ContextEpoch or a
// SetInstructions-only ContextDelta), skipped rather than emitted as an
// empty user message; EpochSegment is the compaction segment a ContextEpoch
// is bound to, empty for none; HasText marks non-blank text; Calls are the
// wire ids of an assistant's calls in order; Answers is the call a tool
// result answers. A context entry plans as an injection with no ID.
type PlanItem struct {
	Ref            wire.NodeRef
	ID             kernel.NodeID
	Role           wire.Role
	Incomplete     bool
	Superseded     bool
	EmptyInjection bool
	EpochSegment   string
	HasText        bool
	Calls          []string
	Answers        string
}

// PlanItemOf projects a committed timeline entry into a PlanItem without
// eino. HasText matches the text Content that msg.FromWire exposes on a
// message.
func PlanItemOf(e wire.PathEntry) PlanItem {
	n, ok := e.Entry.(wire.Node)
	if !ok {
		text := wire.ContextText(e.Entry)
		p := PlanItem{Ref: e.Ref, Role: wire.RoleInjection, EmptyInjection: text == "", HasText: strings.TrimSpace(text) != ""}
		if ep, ok := wire.ContextEpochOf(e.Entry); ok {
			p.EpochSegment = ep.SegmentID
		}
		return p
	}
	p := PlanItem{
		Ref:            e.Ref,
		ID:             n.ID,
		Role:           n.Role,
		Incomplete:     n.Incomplete,
		Superseded:     n.Superseded,
		EmptyInjection: n.Role == wire.RoleInjection && len(n.Parts) == 0,
	}
	if ep, ok := wire.ContextEpochOf(n); ok {
		p.EpochSegment = ep.SegmentID
	}
	switch n.Role {
	case wire.RoleAssistant:
		var body wire.Parts
		for _, part := range n.Parts {
			switch v := part.(type) {
			case wire.ToolCall:
				p.Calls = append(p.Calls, v.CallID)
			case wire.Text, wire.Reasoning, wire.Image:
				body = append(body, part)
			}
		}
		if _, text, ok := wire.SimpleAssistantBody(body); ok {
			p.HasText = strings.TrimSpace(text) != ""
		}
	case wire.RoleTool:
		if r, ok := n.Result(); ok {
			p.Answers = r.CallID
			p.HasText = strings.TrimSpace(r.Content) != ""
		}
	case wire.RoleUser, wire.RoleInjection:
		if len(n.Parts) == 1 {
			if t, ok := n.Parts[0].(wire.Text); ok {
				p.HasText = strings.TrimSpace(t.Text) != ""
			}
		}
	}
	return p
}

// ContextPlan is what one request shows the model: the summary of Segment
// (when set) in place of the nodes it covers, then the nodes at Visible.
// It only ever names committed entries.
type ContextPlan struct {
	Segment *convdomain.SegmentView
	Visible []int
}

// BuildPlan shows seg, the segment in effect, in place of the path through
// its end, then the rest. A segment whose end is not on path is ignored.
func BuildPlan(path []PlanItem, seg *convdomain.SegmentView) ContextPlan {
	start := 0
	if at := SegmentAt(path, seg); at >= 0 {
		start = at + 1
	} else {
		seg = nil
	}
	p := ContextPlan{Segment: seg}
	for i := start; i < len(path); i++ {
		if !path[i].Superseded {
			p.Visible = append(p.Visible, i)
		}
	}
	return p
}

// SegmentAt is the index of seg's end on path, -1 for none.
func SegmentAt(path []PlanItem, seg *convdomain.SegmentView) int {
	if seg == nil || seg.UpTo == (wire.NodeRef{}) {
		return -1
	}
	return slices.IndexFunc(path, func(n PlanItem) bool { return n.Ref == seg.UpTo })
}
