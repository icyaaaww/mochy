package loop

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/mochyai/mochy/internal/kernel"
)

// DerivedIDPrefix marks a wire id minted from a CallKey; upstream ids never
// start with it in practice, and a collision only costs a rename.
const DerivedIDPrefix = "mochy_call_"

// Round is one model call, from Open to Seal or SealPartial. It records
// the wire id each streamed call was announced under, so the round commits
// every call under the id the stream showed.
type Round struct {
	node      kernel.NodeID
	sealed    bool
	announced map[int]string
	taken     map[string]bool
}

// Open starts the round whose assistant node will be node.
func Open(node kernel.NodeID) *Round { return &Round{node: node} }

// Node is the assistant node of the round.
func (r *Round) Node() kernel.NodeID { return r.node }

// CommittedCall is one call as RoundCommitted records it.
type CommittedCall struct {
	Key    CallKey
	WireID string
	Name   string
}

// RoundFacts is the payload of RoundCommitted. Calls are the shape's
// calls in order, under their wire ids. Incomplete marks a round that did not finish: none of its calls is
// dispatched. Finish is the provider's finish reason.
type RoundFacts struct {
	Node       kernel.NodeID
	Calls      []CommittedCall
	Stop       StopReason
	Finish     string
	Incomplete bool
	Usage      TokenUsage
}

// DerivedID is the wire id minted for k.
func DerivedID(k CallKey) string {
	return DerivedIDPrefix + string(k.Node) + "_" + strconv.Itoa(k.Ordinal)
}

// Announce is the wire id of the call at stream index of the round: the
// provider id when it is non-empty, not taken by another call of the round
// and not derived-looking, else DerivedID(node, index). The first call for
// an index decides; later calls return the same id.
func (r *Round) Announce(index int, providerID string) string {
	if id, ok := r.announced[index]; ok {
		return id
	}
	if r.announced == nil {
		r.announced, r.taken = map[int]string{}, map[string]bool{}
	}
	id := providerID
	if id == "" || r.taken[id] || strings.HasPrefix(id, DerivedIDPrefix) {
		id = DerivedID(CallKey{Node: r.node, Ordinal: index})
	}
	r.announced[index], r.taken[id] = id, true
	return id
}

// Seal closes the round. A round cut short by its finish reason (stop
// length or filtered) is incomplete and keeps every call, complete or not,
// for the record; under any other stop a call that names no tool is an
// error. Wire ids are those Announce gave each call's stream index.
func (r *Round) Seal(shape RoundShape, usage TokenUsage) (RoundFacts, error) {
	cut := shape.Stop == StopLength || shape.Stop == StopFiltered
	if !cut {
		for i, c := range shape.Calls {
			if !c.Complete {
				return RoundFacts{}, fmt.Errorf("%w: %s (call %d)", ErrIncompleteToolCall, c.Name, i)
			}
		}
	}
	if r.sealed {
		return RoundFacts{}, ErrRoundSealed
	}
	f := r.facts(shape, usage)
	f.Incomplete = cut
	if !cut && len(f.Calls) > 0 && f.Stop == StopEndTurn {
		f.Stop = StopToolUse
	}
	return f, nil
}

// SealPartial closes a round cut by a stop or a failed stream with what it
// showed: every call it started, complete or not, and the incomplete mark.
// It also applies to a round Seal closed whose commit then failed: the
// round is still uncommitted and keeps its node and wire ids.
func (r *Round) SealPartial(shape RoundShape, stop StopReason) RoundFacts {
	shape.Stop = stop
	f := r.facts(shape, TokenUsage{})
	f.Incomplete = true
	return f
}

// SealSplit closes an interrupted or length-truncated round into a reusable
// Keep round (under r.node, StopToolUse, Incomplete=false) and an optional
// folded Remnant round (under remnantNode, Incomplete=true). Both halves
// resolve each call's wire ID through r.Announce so live stream IDs are reused.
func (r *Round) SealSplit(keepShape, remnantShape RoundShape, usage TokenUsage, remnantNode kernel.NodeID) (keepFacts, remnantFacts RoundFacts, err error) {
	if r.sealed {
		return RoundFacts{}, RoundFacts{}, ErrRoundSealed
	}
	if len(keepShape.Calls) == 0 {
		return RoundFacts{}, RoundFacts{}, fmt.Errorf("%w: salvaged prefix has no tool calls", ErrIncompleteToolCall)
	}
	for i, c := range keepShape.Calls {
		if !c.Complete {
			return RoundFacts{}, RoundFacts{}, fmt.Errorf("%w: %s (call %d)", ErrIncompleteToolCall, c.Name, i)
		}
	}
	keepFacts = RoundFacts{Node: r.node, Stop: StopToolUse, Usage: usage}
	for i, c := range keepShape.Calls {
		key := CallKey{Node: r.node, Ordinal: i}
		keepFacts.Calls = append(keepFacts.Calls, CommittedCall{Key: key, WireID: r.Announce(c.Index, c.WireID), Name: c.Name})
	}
	if remnantNode != "" {
		remnantFacts = RoundFacts{Node: remnantNode, Stop: remnantShape.Stop, Finish: remnantShape.Finish, Incomplete: true}
		for i, c := range remnantShape.Calls {
			key := CallKey{Node: remnantNode, Ordinal: i}
			remnantFacts.Calls = append(remnantFacts.Calls, CommittedCall{Key: key, WireID: r.Announce(c.Index, c.WireID), Name: c.Name})
		}
	}
	r.sealed = true
	return keepFacts, remnantFacts, nil
}

func (r *Round) facts(shape RoundShape, usage TokenUsage) RoundFacts {
	f := RoundFacts{Node: r.node, Stop: shape.Stop, Finish: shape.Finish, Usage: usage}
	for i, c := range shape.Calls {
		key := CallKey{Node: r.node, Ordinal: i}
		f.Calls = append(f.Calls, CommittedCall{Key: key, WireID: r.Announce(c.Index, c.WireID), Name: c.Name})
	}
	r.sealed = true
	return f
}
