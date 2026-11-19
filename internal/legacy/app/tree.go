package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// ErrTreeShape: the old tree is not one the old code could have written
// (a session whose messages do not chain, a fork point outside the tree).
var ErrTreeShape = errors.New("legacy: tree shape")

// textAborted is what a call left without a result reads as: the result
// the old system gave the model for it in every later request.
const textAborted = "Aborted. The tool may have partially executed."

// abortedPerMessage bounds the calls one message leaves without a result
// that the numbers of their results tell apart.
const abortedPerMessage = 1 << 10

// treeOf is the old tree as conversation restores it. Sessions are
// branches; a session forks the parent of its first message, or, while
// empty, its parent_message_id; the root is the oldest session forking
// nothing. Messages keep their ids as message numbers and their times. A
// call left without a result before the next message gets an
// interrupted result, the one the old system sent the model in its place.
func (c *converter) treeOf(ctx context.Context, t Tree, ms []Message) (convapp.RestoreTree, error) {
	out := convapp.RestoreTree{ID: kernel.TreeID(t.ID), Owner: c.owner, CreatedAt: t.CreatedAt, Title: t.Title}
	if _, err := kernel.ParseID[kernel.TreeID](t.ID); err != nil {
		return out, fmt.Errorf("%w: tree id %q", ErrTreeShape, t.ID)
	}
	bySession := map[string][]Message{}
	byID := map[int64]Message{}
	for _, m := range ms {
		bySession[m.Session] = append(bySession[m.Session], m)
		byID[m.ID] = m
	}
	sessions, err := order(t, bySession, byID)
	if err != nil {
		return out, err
	}
	pins := pinsOf(t, sessions, bySession)
	w := walk{opens: map[int64][]wire.OpenCall{}, nodes: map[int64]kernel.NodeID{}}
	for _, s := range sessions {
		if _, err := kernel.ParseID[kernel.BranchID](s.ID); err != nil {
			return out, fmt.Errorf("%w: session id %q", ErrTreeShape, s.ID)
		}
		b, err := c.branch(ctx, &w, s, bySession[s.ID], pins[s.ID])
		if err != nil {
			return out, err
		}
		out.Branches = append(out.Branches, b)
	}
	if root := sessions[0]; root.Origin == "agent" {
		out.Spawn = spawnOf(root)
	}
	return out, nil
}

// walk is what the branches restored so far leave for the later ones:
// each message's node and the calls still open after it. A message in
// nodes has been walked, skipped ones included.
type walk struct {
	opens map[int64][]wire.OpenCall
	nodes map[int64]kernel.NodeID
}

func (c *converter) branch(ctx context.Context, w *walk, s Session, ms []Message, pinned bool) (convapp.RestoreBranch, error) {
	b := convapp.RestoreBranch{ID: kernel.BranchID(s.ID), CreatedAt: s.CreatedAt, Pinned: pinned}
	var open []wire.OpenCall
	var last int64 // the message before the next one on this path
	if fork := forkOf(s, ms); fork != nil {
		// The old code forked at a message that already existed, so a
		// session ordered before the one holding its fork point is not a
		// tree it could have written. Reading it as the start would move
		// the fork point silently.
		at, walked := w.nodes[*fork]
		if !walked {
			return b, fmt.Errorf("%w: session %s forks message %d before it is walked", ErrTreeShape, s.ID, *fork)
		}
		b.At, open, last = at, w.opens[*fork], *fork
	}
	comp, err := c.compaction(ctx, s.ID)
	if err != nil {
		return b, err
	}
	for _, m := range ms {
		n, err := c.node(ctx, m)
		if errors.Is(err, errSkipped) {
			// A fork at a message history does not keep forks before it.
			w.nodes[m.ID], w.opens[m.ID] = w.nodes[last], open
			c.report.Skipped++
			continue
		}
		if err != nil {
			return b, fmt.Errorf("message %d: %w", m.ID, err)
		}
		if n.Role != wire.RoleTool && len(open) > 0 {
			b.Entries = append(b.Entries, aborted(open, m)...)
			c.report.AbortedCalls += len(open)
			open = nil
		}
		if n.Role == wire.RoleTool {
			if open, err = settle(open, &n); err != nil {
				return b, fmt.Errorf("message %d: %w", m.ID, err)
			}
		}
		if comp != nil && comp.keep == m.ID && last != 0 && len(w.opens[last]) == 0 {
			comp.upTo = w.nodes[last]
		}
		b.Entries = append(b.Entries, convapp.RestoreEntry{Node: n, No: m.ID, At: m.CreatedAt})
		open = append(open, calls(n)...)
		w.nodes[m.ID], w.opens[m.ID] = n.ID, open
		last = m.ID
		if comp != nil && comp.after == m.ID && comp.upTo != "" {
			b.Entries = append(b.Entries, convapp.RestoreEntry{UpTo: comp.upTo, Summary: comp.summary, At: m.CreatedAt})
			c.report.Compactions++
			comp = nil
		}
	}
	if comp != nil {
		// The compaction's ends are not where this branch can hold them;
		// the branch keeps its whole history and compacts again when a
		// run needs it.
		c.report.Uncompacted++
	}
	return b, nil
}

// order is the sessions in an order where each fork point is a message of
// an earlier one; the first is the root.
func order(t Tree, bySession map[string][]Message, byID map[int64]Message) ([]Session, error) {
	if len(t.Sessions) == 0 {
		return nil, fmt.Errorf("%w: tree %s has no session", ErrTreeShape, t.ID)
	}
	key := func(s Session) int64 {
		if f := forkOf(s, bySession[s.ID]); f != nil {
			return *f
		}
		return 0
	}
	ss := slices.Clone(t.Sessions)
	slices.SortStableFunc(ss, func(a, b Session) int {
		return cmp.Or(cmp.Compare(key(a), key(b)), a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	if key(ss[0]) != 0 {
		return nil, fmt.Errorf("%w: tree %s has no root session", ErrTreeShape, t.ID)
	}
	for _, s := range ss {
		ms := bySession[s.ID]
		for i, m := range ms {
			if i > 0 && (m.ParentID == nil || *m.ParentID != ms[i-1].ID) {
				return nil, fmt.Errorf("%w: session %s: message %d does not follow %d", ErrTreeShape, s.ID, m.ID, ms[i-1].ID)
			}
		}
		if f := forkOf(s, ms); f != nil {
			if p, ok := byID[*f]; !ok || p.Session == s.ID {
				return nil, fmt.Errorf("%w: session %s forks message %d outside the tree", ErrTreeShape, s.ID, *f)
			}
		}
	}
	return ss, nil
}

// forkOf is the message a session grows from: its first message's
// parent, or the recorded branch point while it has none. nil is the
// tree's start.
func forkOf(s Session, ms []Message) *int64 {
	if len(ms) > 0 {
		return ms[0].ParentID
	}
	return s.ParentMessageID
}

// pinsOf are the pinned sessions: their own pins, or, before branches had
// one, the tree's pin on the session holding its newest message, as the
// old backfill moved it.
func pinsOf(t Tree, ss []Session, bySession map[string][]Message) map[string]bool {
	out := map[string]bool{}
	if t.SessionPins {
		for _, s := range ss {
			out[s.ID] = s.Pinned
		}
		return out
	}
	newest, at := "", int64(0)
	for _, s := range ss {
		if ms := bySession[s.ID]; len(ms) > 0 && ms[len(ms)-1].ID > at {
			newest, at = s.ID, ms[len(ms)-1].ID
		}
	}
	if t.Pinned && newest != "" {
		out[newest] = true
	}
	return out
}

func calls(n wire.Node) []wire.OpenCall {
	if n.Superseded {
		return nil
	}
	var out []wire.OpenCall
	for _, p := range n.Parts {
		if tc, ok := p.(wire.ToolCall); ok {
			out = append(out, wire.OpenCall{CallID: tc.CallID, Name: tc.Name})
		}
	}
	return out
}

// settle names an unnamed result from its call and takes that call off open;
// a result of no open call is one history cannot hold.
func settle(open []wire.OpenCall, n *wire.Node) ([]wire.OpenCall, error) {
	r, ok := n.Parts[0].(wire.ToolResult)
	if !ok {
		return nil, fmt.Errorf("%w: tool message without a result", ErrTreeShape)
	}
	i := slices.IndexFunc(open, func(c wire.OpenCall) bool { return c.CallID == r.CallID })
	if i < 0 {
		return nil, fmt.Errorf("%w: tool result %q answers no open call", ErrTreeShape, r.CallID)
	}
	if r.Name == "" {
		r.Name = open[i].Name
		n.Parts[0] = r
	}
	return slices.Delete(slices.Clone(open), i, i+1), nil
}

// aborted are interrupted results of the calls open, at the time of the
// message next they precede, named after it. Their numbers are negative:
// no old message had one, so none is taken, and the branch's last message
// stays the old one, as every number the old system gave did.
func aborted(open []wire.OpenCall, next Message) []convapp.RestoreEntry {
	out := make([]convapp.RestoreEntry, len(open))
	for i, oc := range open {
		id := kernel.NodeID(fmt.Sprintf("m%d-aborted-%d", next.ID, i))
		out[i] = convapp.RestoreEntry{At: next.CreatedAt, No: -(next.ID*abortedPerMessage + int64(i) + 1), Node: wire.Node{ID: id, Role: wire.RoleTool,
			Parts: wire.Parts{wire.ToolResult{CallID: oc.CallID, Name: oc.Name, Status: wire.ToolInterrupted, Content: textAborted}}}}
	}
	return out
}

func spawnOf(s Session) *actdomain.Spawn {
	return &actdomain.Spawn{ParentTree: kernel.TreeID(s.ParentTree), ParentBranch: kernel.BranchID(s.ParentSession),
		RootTree: kernel.TreeID(s.RootTree), Depth: s.SpawnDepth, ToolCall: s.SpawnToolCall, AgentID: s.SpawnAgent,
		AgentName: s.SpawnAgentName, Task: s.Task}
}
