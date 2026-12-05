package loop

import (
	"slices"
	"strings"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// EntryKind is what an entry contributes to the context: an event shows
// where it happened; an epoch or a delta carries context state.
type EntryKind int

const (
	// EntryEvent is any entry that is not a context entry: a turn, or an
	// injection without an epoch or delta payload, such as a notice or a
	// hidden message migrated from the old backend.
	EntryEvent EntryKind = iota
	// EntryEpoch carries a ContextEpoch, native or as an older node.
	EntryEpoch
	// EntryDelta carries a ContextDelta, native or as an older node.
	EntryDelta
)

// PlanItem is what the plan needs of one timeline entry, a node or a
// context entry: Ref is its position; Kind what it contributes to the
// context; EmptyInjection marks an entry the model is shown nothing of (an
// injection node with empty Parts, or a context entry with empty Text, such
// as an empty-prose ContextEpoch or a SetInstructions-only ContextDelta),
// skipped rather than emitted as an empty user message; HasText marks
// non-blank text; Calls are the wire ids of an assistant's calls in order;
// Answers is the call a tool result answers. A context entry plans as an
// injection with no ID.
type PlanItem struct {
	Ref            wire.NodeRef
	ID             kernel.NodeID
	Role           wire.Role
	Kind           EntryKind
	Incomplete     bool
	Superseded     bool
	EmptyInjection bool
	HasText        bool
	Calls          []string
	Answers        string
}

// entryKind is what e contributes to the context.
func entryKind(e wire.Entry) EntryKind {
	if _, ok := wire.ContextEpochOf(e); ok {
		return EntryEpoch
	}
	if _, ok := wire.ContextDeltaOf(e); ok {
		return EntryDelta
	}
	return EntryEvent
}

// CurrentEpoch is the index on path of the epoch in effect, the one
// FoldContext folds: the last epoch not superseded; -1 for none.
func CurrentEpoch(path []PlanItem) int {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i].Kind == EntryEpoch && !path[i].Superseded {
			return i
		}
	}
	return -1
}

// PlanItemOf projects a committed timeline entry into a PlanItem without
// eino. HasText matches the text Content that msg.FromWire exposes on a
// message.
func PlanItemOf(e wire.PathEntry) PlanItem {
	n, ok := e.Entry.(wire.Node)
	if !ok {
		text := wire.ContextText(e.Entry)
		return PlanItem{Ref: e.Ref, Role: wire.RoleInjection, Kind: entryKind(e.Entry), EmptyInjection: text == "", HasText: strings.TrimSpace(text) != ""}
	}
	p := PlanItem{
		Ref:            e.Ref,
		ID:             n.ID,
		Role:           n.Role,
		Kind:           entryKind(n),
		Incomplete:     n.Incomplete,
		Superseded:     n.Superseded,
		EmptyInjection: n.Role == wire.RoleInjection && len(n.Parts) == 0,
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
