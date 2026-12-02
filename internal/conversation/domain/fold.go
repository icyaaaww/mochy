package domain

import (
	"fmt"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// PathState is a folded path, the read-side state of a branch.
type PathState = wire.PathView

// PrefixLog is one prefix of a path with its raw entries, seqs 1..UpTo.
// Nos, when set, holds the message number of each entry (0 for non-nodes).
type PrefixLog struct {
	Prefix PrefixRef
	Raw    []wire.RawEntry
	Nos    []int64
}

// FoldPath folds the prefixes of a path in order. The segment comes only
// from the last branch, its own last Segment entry; ancestor logs
// contribute nodes and context entries only.
func FoldPath(prefixes []PrefixLog) (PathState, error) {
	var s PathState
	for i, p := range prefixes {
		last := i == len(prefixes)-1
		if kernel.Seq(len(p.Raw)) != p.Prefix.UpTo {
			return PathState{}, fmt.Errorf("%w: %s has %d entries, want %d",
				wire.ErrMalformedEntry, p.Prefix.Branch, len(p.Raw), p.Prefix.UpTo)
		}
		for j, raw := range p.Raw {
			e, err := wire.Upcast(raw)
			if err != nil {
				return PathState{}, err
			}
			ref := NodeRef{Branch: p.Prefix.Branch, Seq: kernel.Seq(j + 1)}
			if err := foldEntry(&s, ref, e, last); err != nil {
				return PathState{}, err
			}
			if _, ok := e.(wire.Node); ok && j < len(p.Nos) {
				s.Entries[len(s.Entries)-1].No = p.Nos[j]
			}
		}
	}
	if len(prefixes) > 0 {
		last := prefixes[len(prefixes)-1].Prefix
		s.Branch, s.Head = last.Branch, last.UpTo
	}
	return s, nil
}

func foldEntry(s *PathState, ref NodeRef, e wire.Entry, last bool) error {
	genesis := false
	switch e := e.(type) {
	case wire.Root:
		genesis = true
	case wire.Forked:
		genesis = true
		if last && len(s.OpenCalls) == 0 {
			s.LastClosed = e.At
		}
	case wire.Node:
		s.Entries = append(s.Entries, wire.PathEntry{Ref: ref, Entry: e})
		s.OpenCalls = settleCalls(s.OpenCalls, ref, e)
		if len(s.OpenCalls) == 0 {
			s.LastClosed = ref
		}
	case wire.ContextEpochEntry, wire.ContextDeltaEntry:
		s.Entries = append(s.Entries, wire.PathEntry{Ref: ref, Entry: e})
		if len(s.OpenCalls) == 0 {
			s.LastClosed = ref
		}
	case wire.Segment:
		if last {
			s.Segment = &wire.PathSegment{Ref: ref, Segment: e}
		}
	}
	if genesis != (ref.Seq == 1) {
		return fmt.Errorf("%w: %s at %v", wire.ErrMalformedEntry, e.Type().Kind, ref)
	}
	return nil
}

// CloseDangling settles every open call of a run other than current with an
// interrupted result: one tool node of current per call (see CloseOpen for
// the ids). It returns nil when there is nothing to close.
func CloseDangling(open []wire.OpenCall, current kernel.RunID, id kernel.NodeID) []wire.Node {
	var calls []wire.OpenCall
	for _, c := range open {
		if c.Run != current {
			calls = append(calls, c)
		}
	}
	return resultNodes(calls, wire.ToolInterrupted, current, id)
}

// CloseOpen settles every open call with status: one tool node of run per
// call, in call order, as the agent loop writes a result per message. The
// last node takes id, so a Failure after them can name it; the earlier ones
// take id-1, id-2 and so on. A failed or stopped run appends them before
// its Failure. It returns nil when nothing is open.
func CloseOpen(open []wire.OpenCall, status wire.ToolStatus, run kernel.RunID, id kernel.NodeID) []wire.Node {
	return resultNodes(open, status, run, id)
}

func resultNodes(calls []wire.OpenCall, status wire.ToolStatus, run kernel.RunID, id kernel.NodeID) []wire.Node {
	if len(calls) == 0 {
		return nil
	}
	out := make([]wire.Node, len(calls))
	for i, c := range calls {
		nid := id
		if i < len(calls)-1 {
			nid = kernel.NodeID(fmt.Sprintf("%s-%d", id, i+1))
		}
		out[i] = wire.Node{ID: nid, Role: wire.RoleTool, Origin: wire.Origin{Run: run},
			Parts: wire.Parts{wire.ToolResult{CallID: c.CallID, Name: c.Name, Status: status}}}
	}
	return out
}
