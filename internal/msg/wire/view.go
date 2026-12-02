package wire

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// Committed is an entry as it was appended. Closed marks a node after which
// no tool call is open; No is a node's global message number. At is the
// time the entry records when the writer names one (an import keeps its
// messages' times); zero is the time of the write.
type Committed struct {
	Ref    NodeRef
	Entry  Entry
	Closed bool
	No     int64
	At     time.Time
}

// PathEntry is one log entry on a branch path with its physical ref. From
// ReadHistory it is a raw stored entry (segments and failures included) and
// No is 0. In PathView.Entries it is the timeline a context is compiled
// from: nodes and context entries, No set on nodes only.
type PathEntry struct {
	Ref   NodeRef
	Entry Entry
	No    int64
}

// PathSegment is a segment on a path with the ref of its own entry.
type PathSegment struct {
	Ref     NodeRef
	Segment Segment
}

// OpenCall is a tool call on the path with no result yet.
type OpenCall struct {
	CallID string
	Name   string
	At     NodeRef
	Run    kernel.RunID
}

// PathView is a branch path folded from root to head: every node and
// context entry in path order, the segment in effect (the branch's last,
// which reaches furthest: each segment it commits reaches past the one
// before), nil when none, and the calls still open.
type PathView struct {
	Branch     kernel.BranchID
	Head       kernel.Seq
	LastClosed NodeRef
	Entries    []PathEntry
	Segment    *PathSegment
	OpenCalls  []OpenCall
}

// Apply folds a committed entry of the view's own branch into v, so a
// holder can keep its view current without folding the log again.
func (v PathView) Apply(c Committed) PathView {
	v.Head = c.Ref.Seq
	switch e := c.Entry.(type) {
	case Node:
		v.Entries = append(v.Entries, PathEntry{Ref: c.Ref, Entry: e, No: c.No})
		v.OpenCalls = settle(v.OpenCalls, c.Ref, e)
	case ContextEpochEntry, ContextDeltaEntry:
		v.Entries = append(v.Entries, PathEntry{Ref: c.Ref, Entry: e})
	case Segment:
		v.Segment = &PathSegment{Ref: c.Ref, Segment: e}
	}
	if c.Closed {
		v.LastClosed = c.Ref
	}
	return v
}

// settle opens the calls n makes and closes the ones it answers.
func settle(open []OpenCall, at NodeRef, n Node) []OpenCall {
	if n.Superseded {
		return open
	}
	for _, p := range n.Parts {
		switch p := p.(type) {
		case ToolCall:
			open = append(open, OpenCall{CallID: p.CallID, Name: p.Name, At: at, Run: n.Origin.Run})
		case ToolResult:
			for i, c := range open {
				if c.CallID == p.CallID {
					open = append(open[:i:i], open[i+1:]...)
					break
				}
			}
		}
	}
	if len(open) == 0 {
		return nil
	}
	return open
}
