package domain

import (
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// previewRunes bounds CommittedNode.Preview.
const previewRunes = 200

// checkSegment: UpTo a resolved closed node on the path, strictly before
// the head and past the segment in effect, so the branch's last segment
// is always the one reaching furthest.
func (v WriteView) checkSegment(s wire.Segment, known map[NodeRef]bool) error {
	upTo, on := v.Path.Ord(s.UpTo)
	closed, resolved := known[s.UpTo]
	head := PathOrd{Prefix: len(v.Path) - 1, Seq: v.Head}
	if !on || !resolved || !closed || upTo.Compare(head) >= 0 {
		return ErrSegmentRange
	}
	if v.Segment != nil {
		if prev, ok := v.Path.Ord(v.Segment.Segment.UpTo); ok && upTo.Compare(prev) <= 0 {
			return ErrSegmentRange
		}
	}
	return nil
}

// apply folds one checked entry at ref into v.
func (v *WriteView) apply(ref NodeRef, e wire.Entry) wire.Committed {
	v.Head = ref.Seq
	v.Path[len(v.Path)-1].UpTo = ref.Seq
	c := wire.Committed{Ref: ref, Entry: e}
	switch e := e.(type) {
	case wire.Node:
		v.OpenCalls = settleCalls(v.OpenCalls, ref, e)
		v.Leaf = e.ID
		if len(v.OpenCalls) == 0 {
			c.Closed = true
			v.LastClosed = ref
		}
	case wire.ContextEpochEntry, wire.ContextDeltaEntry:
		// check admits a context entry only with no call open: it closes
		// the path without moving the leaf, which names a message.
		c.Closed = true
		v.LastClosed = ref
	case wire.Segment:
		v.Segment = &wire.PathSegment{Ref: ref, Segment: e}
	}
	return c
}

func (v WriteView) clone() WriteView {
	v.Path = v.Path.clone()
	v.OpenCalls = append([]wire.OpenCall(nil), v.OpenCalls...)
	return v
}

// settleCalls opens the calls n makes and closes the ones it answers.
func settleCalls(open []wire.OpenCall, at NodeRef, n wire.Node) []wire.OpenCall {
	if n.Superseded {
		return open
	}
	for _, p := range n.Parts {
		switch p := p.(type) {
		case wire.ToolCall:
			open = append(open, wire.OpenCall{CallID: p.CallID, Name: p.Name, At: at, Run: n.Origin.Run})
		case wire.ToolResult:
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

// messageFact is the MessageCommitted of the nodes in one append batch.
func messageFact(tree kernel.TreeID, b kernel.BranchID, cs []wire.Committed) (wire.MessageCommitted, bool) {
	m := wire.MessageCommitted{Tree: tree, Branch: b}
	seen := map[wire.SourceID]bool{}
	for _, c := range cs {
		n, ok := c.Entry.(wire.Node)
		if !ok {
			continue
		}
		if len(m.Nodes) == 0 {
			m.From = c.Ref.Seq
		}
		m.To = c.Ref.Seq
		visible := n.Role == wire.RoleUser || n.Role == wire.RoleAssistant
		m.Nodes = append(m.Nodes, wire.CommittedNode{Node: n.ID, No: c.No, Role: n.Role, Run: n.Origin.Run,
			Visible: visible, Preview: preview(n), Responder: responder(n), Turn: IsTurn(n)})
		for _, s := range n.Annotations.Sources {
			if !seen[s] {
				seen[s] = true
				m.Sources = append(m.Sources, s)
			}
		}
	}
	return m, len(m.Nodes) > 0
}

// IsTurn reports whether n is a visible user turn: a user node that is not
// a delivered notice. Injections are hidden and never turns.
func IsTurn(n wire.Node) bool { return n.Role == wire.RoleUser && !wire.IsNotice(n.Display) }

// responder is who answered with assistant node n: set when the run named
// a model or ran in agent mode (old rule, code:conversation#17).
func responder(n wire.Node) *wire.Responder {
	o := n.Origin
	if n.Role != wire.RoleAssistant || (o.Model == "" && o.Mode != wire.ModeAgent) {
		return nil
	}
	return &wire.Responder{Agent: o.Agent, Mode: o.Mode, Model: o.Model, Upstream: o.Upstream}
}

func preview(n wire.Node) string {
	var out []rune
	for _, p := range n.Parts {
		t, ok := p.(wire.Text)
		if !ok {
			continue
		}
		out = append(out, []rune(t.Text)...)
		if len(out) >= previewRunes {
			return string(out[:previewRunes])
		}
	}
	return string(out)
}
