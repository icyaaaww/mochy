package loop

import (
	"slices"
	"strings"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// PlanNode is what the plan needs of one path node: EmptyInjection marks an
// injection node carrying structured metadata only (empty Parts, such as an
// empty-prose ContextEpoch or SetInstructions-only ContextDelta) that must be
// skipped rather than emitted as an empty user message; EpochSegment is the
// compaction segment a ContextEpoch node is bound to, empty for none;
// HasText marks non-blank text; Calls are the wire ids of an assistant's
// calls in order; Answers is the call a tool result answers.
type PlanNode struct {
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

// PlanNodeOf projects a committed wire.Node into a PlanNode without eino.
// HasText matches the text Content that msg.FromWire exposes on a message.
func PlanNodeOf(n wire.Node) PlanNode {
	p := PlanNode{
		ID:             n.ID,
		Role:           n.Role,
		Incomplete:     n.Incomplete,
		Superseded:     n.Superseded,
		EmptyInjection: n.Role == wire.RoleInjection && len(n.Parts) == 0,
	}
	if n.ContextEpoch != nil {
		p.EpochSegment = n.ContextEpoch.SegmentID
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
// It only ever names committed nodes (C066).
type ContextPlan struct {
	Segment *convdomain.SegmentView
	Visible []int
}

// BuildPlan shows seg, the segment in effect, in place of the path through
// its end, then the rest. A segment whose end is not on path is ignored.
func BuildPlan(path []PlanNode, seg *convdomain.SegmentView) ContextPlan {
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
func SegmentAt(path []PlanNode, seg *convdomain.SegmentView) int {
	if seg == nil {
		return -1
	}
	return slices.IndexFunc(path, func(n PlanNode) bool { return n.ID == seg.UpTo })
}
