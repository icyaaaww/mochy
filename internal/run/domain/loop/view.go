package loop

import (
	"fmt"
	"slices"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// OpenCall is a committed call with no result yet.
type OpenCall struct {
	Key    CallKey
	WireID string
	Name   string
}

// AttemptView is folded from the committed entries of a branch path only,
// so every process that takes the branch over computes the same view.
type AttemptView struct {
	Run kernel.RunID
	// Committed counts the rounds of Run on the path.
	Committed int
	Open      []OpenCall
	// LastRole, LastRun and LastNode describe the last node; LastRole is
	// empty for an empty path.
	LastRole wire.Role
	LastRun  kernel.RunID
	LastNode kernel.NodeID
	// CutRun is the run of the last assistant node when that node is
	// incomplete and no user turn or injection followed it, only the
	// results closing its calls; empty otherwise.
	CutRun kernel.RunID
	// Started: a node of Run other than a user node is on the path. The
	// user nodes admission writes for Run come before its first boundary.
	Started bool
}

// CutShort reports that Run's own last round did not finish: its calls
// are never dispatched and the attempt ends there.
func (v AttemptView) CutShort() bool { return v.Run != "" && v.CutRun == v.Run }

// First reports the run's first boundary: nothing but Run's admitted
// input is on the path yet, whatever attempt reads it.
func (v AttemptView) First() bool { return v.Run != "" && !v.Started }

// Budget is the number of rounds Run may still commit.
func (v AttemptView) Budget() int { return max(0, MaxRounds-v.Committed) }

// Fold folds a path for run. Entries other than nodes do not change the view.
func Fold(run kernel.RunID, entries []wire.Entry) (AttemptView, error) {
	v := AttemptView{Run: run}
	for _, e := range entries {
		n, ok := e.(wire.Node)
		if !ok {
			continue
		}
		var err error
		if v, err = v.Apply(n); err != nil {
			return AttemptView{}, err
		}
	}
	return v, nil
}

// Apply folds one more committed node into v. A tool result must answer an
// open call, and no other node may follow while a call is open: the wire
// formats require every call to be followed by its result.
func (v AttemptView) Apply(n wire.Node) (AttemptView, error) {
	if n.Superseded {
		return v, nil
	}
	if n.Role != wire.RoleTool && len(v.Open) > 0 {
		return v, fmt.Errorf("%w: %s node %s after open call %s", ErrMalformedHistory, n.Role, n.ID, v.Open[0].WireID)
	}
	// ContextEpoch and ContextDelta are internal context-construction metadata
	// nodes: they still cannot appear while a tool call is open, but they do
	// not shift turn boundaries, failure anchors, or run-start detection.
	if n.ContextEpoch != nil || n.ContextDelta != nil {
		return v, nil
	}
	switch n.Role {
	case wire.RoleAssistant:
		if n.Origin.Run == v.Run && v.Run != "" {
			v.Committed++
		}
		v.Open = callsOf(n)
		v.CutRun = ""
		if n.Incomplete {
			v.CutRun = n.Origin.Run
		}
	case wire.RoleTool:
		open, err := answer(v.Open, n)
		if err != nil {
			return v, err
		}
		v.Open = open
	default:
		v.CutRun = ""
	}
	v.LastRole, v.LastRun, v.LastNode = n.Role, n.Origin.Run, n.ID
	v.Started = v.Started || v.Run != "" && n.Origin.Run == v.Run && n.Role != wire.RoleUser
	return v, nil
}

func callsOf(n wire.Node) []OpenCall {
	var open []OpenCall
	for _, p := range n.Parts {
		if c, ok := p.(wire.ToolCall); ok {
			key := CallKey{Node: n.ID, Ordinal: len(open)}
			open = append(open, OpenCall{Key: key, WireID: c.CallID, Name: c.Name})
		}
	}
	return open
}

func answer(open []OpenCall, n wire.Node) ([]OpenCall, error) {
	for _, p := range n.Parts {
		r, ok := p.(wire.ToolResult)
		if !ok {
			continue
		}
		i := slices.IndexFunc(open, func(c OpenCall) bool { return c.WireID == r.CallID })
		if i < 0 {
			return nil, fmt.Errorf("%w: result for %q in node %s answers no open call", ErrMalformedHistory, r.CallID, n.ID)
		}
		open = slices.Delete(slices.Clone(open), i, i+1)
	}
	if len(open) == 0 {
		return nil, nil
	}
	return open, nil
}

// OpenCall returns the open call k.
func (v AttemptView) OpenCall(k CallKey) (OpenCall, bool) {
	i := slices.IndexFunc(v.Open, func(c OpenCall) bool { return c.Key == k })
	if i < 0 {
		return OpenCall{}, false
	}
	return v.Open[i], true
}
