package loop

import (
	"slices"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// TextAborted stands in for the result of a call that has none: the tool
// may have started before the run ended, so the model checks for itself.
const TextAborted = "Aborted. The tool may have partially executed."

// ShowKind is how one entry of a request shows a node.
type ShowKind int

const (
	// ShowNode shows the node as committed.
	ShowNode ShowKind = iota
	// ShowText shows only the text of an incomplete assistant node.
	ShowText
	// ShowAborted is a TextAborted result for the call Call of the node.
	ShowAborted
)

// Shown is one entry of a request: the path node at Index, shown as Kind.
type Shown struct {
	Kind  ShowKind
	Index int
	Call  int
}

// ModelContext is what one request shows the model after the snapshot, in
// order: the summary of Segment when set, then Body.
type ModelContext struct {
	Segment *convdomain.SegmentView
	Body    []Shown
}

// PlanModel plans the request over the committed path. It reads committed
// facts only, so an attempt rebuilt from the store sends what the one it
// replaces would have. epoch is the index of the current epoch on the full
// timeline (-1 for none), which may lie past a path cut short for a
// summary. The context state shows once, as the snapshot at the head of the
// request, so Body leaves out every epoch and every delta before the
// current epoch: their prose describes state the snapshot already shows or
// that no longer holds. Every other non-empty injection, a delta after the
// current epoch included, stays where it was committed: an injection never
// moves once shown, so the prompt prefix stays stable across runs, and the
// file notices visible injections delivered are not reported again.
// Injections with EmptyInjection set are skipped so no empty user message
// is emitted.
func PlanModel(path []PlanItem, seg *convdomain.SegmentView, epoch int) ModelContext {
	p := BuildPlan(path, seg)
	var rest []int
	for _, i := range p.Visible {
		n := path[i]
		switch {
		case n.Role == wire.RoleInjection && n.EmptyInjection,
			n.Kind == EntryEpoch,
			n.Kind == EntryDelta && i < epoch:
			continue
		}
		rest = append(rest, i)
	}
	return ModelContext{Segment: p.Segment, Body: normalise(path, rest)}
}

// epochShown reports whether an epoch bound to segment epochSeg ("" for none)
// shows on a request whose segment in effect is inEffect ("" for none): an
// epoch bound to another segment frames a compacted view this request does
// not show, as on a fork child that dropped the ancestor's segment.
func epochShown(epochSeg, inEffect string) bool {
	return epochSeg == "" || epochSeg == inEffect
}

// normalise is the request over the nodes at idx:
//   - an incomplete assistant whose next visible node (results and
//     injections skipped) is a user turn shows only its text, and nothing
//     when that is blank; any other incomplete assistant is dropped, so a
//     continue regenerates it, and its calls go with it;
//   - each call gets exactly one result, in call order: a call without one
//     gets TextAborted, and a result that answers no call of its round is
//     dropped. Parallel results commit as they finish, but the live request
//     listed them in call order and the rebuilt one must match it.
func normalise(path []PlanItem, idx []int) []Shown {
	var out []Shown
	round, open := -1, []int(nil) // the round's node and the result index of each call, -1 for none
	closeRound := func() {
		for c, r := range open {
			if r < 0 {
				out = append(out, Shown{Kind: ShowAborted, Index: round, Call: c})
			} else {
				out = append(out, Shown{Kind: ShowNode, Index: r})
			}
		}
		round, open = -1, nil
	}
	for k, i := range idx {
		n := path[i]
		switch {
		case n.Role == wire.RoleTool:
			if c := openCall(path, round, open, n.Answers); c >= 0 {
				open[c] = i
			}
		case n.Role == wire.RoleAssistant && n.Incomplete:
			closeRound()
			if n.HasText && repliedByUser(path, idx[k+1:]) {
				out = append(out, Shown{Kind: ShowText, Index: i})
			}
		case n.Role == wire.RoleAssistant:
			closeRound()
			out = append(out, Shown{Kind: ShowNode, Index: i})
			round, open = i, slices.Repeat([]int{-1}, len(n.Calls))
		default:
			closeRound()
			out = append(out, Shown{Kind: ShowNode, Index: i})
		}
	}
	closeRound()
	return out
}

// openCall is the first call of round with this wire id still waiting for
// its result; ids repeat when a client derived them from the tool name.
func openCall(path []PlanItem, round int, open []int, id string) int {
	if round < 0 || id == "" {
		return -1
	}
	for c, r := range open {
		if r < 0 && path[round].Calls[c] == id {
			return c
		}
	}
	return -1
}

// repliedByUser reports whether the first of idx that is neither a result
// nor an injection is a user turn.
func repliedByUser(path []PlanItem, idx []int) bool {
	for _, i := range idx {
		switch path[i].Role {
		case wire.RoleTool, wire.RoleInjection:
			continue
		}
		return path[i].Role == wire.RoleUser
	}
	return false
}
