package loop

import (
	"slices"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// PlanNode is what the plan needs of one path node: Run is its origin;
// Notices marks an injection that delivered file notices; HasText a
// non-blank text; Calls the wire ids of an assistant's calls, in order;
// Answers the call a tool result answers.
type PlanNode struct {
	ID         kernel.NodeID
	Role       wire.Role
	Run        kernel.RunID
	Incomplete bool
	Superseded bool
	Notices    bool
	HasText    bool
	Calls      []string
	Answers    string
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
