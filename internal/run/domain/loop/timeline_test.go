package loop

import (
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// testBranch is the branch every test timeline is committed on.
const testBranch kernel.BranchID = "b"

// timeline is nodes committed in order on one branch, from seq 2 on (seq 1
// is the branch's root entry).
func timeline(nodes ...wire.Node) []wire.PathEntry {
	var es []wire.PathEntry
	for _, n := range nodes {
		es = push(es, n)
	}
	return es
}

// push commits entries after es: each takes the next seq, and a node the
// next message number, as PathView.Apply records them.
func push(es []wire.PathEntry, entries ...wire.Entry) []wire.PathEntry {
	seq, no := kernel.Seq(1), int64(0)
	for _, e := range es {
		seq = max(seq, e.Ref.Seq)
		no = max(no, e.No)
	}
	for _, e := range entries {
		seq++
		pe := wire.PathEntry{Ref: wire.NodeRef{Branch: testBranch, Seq: seq}, Entry: e}
		if _, ok := e.(wire.Node); ok {
			no++
			pe.No = no
		}
		es = append(es, pe)
	}
	return es
}

// refOf is the ref of the node with id on es.
func refOf(t *testing.T, es []wire.PathEntry, id kernel.NodeID) wire.NodeRef {
	t.Helper()
	for _, e := range es {
		if n, ok := e.Entry.(wire.Node); ok && n.ID == id {
			return e.Ref
		}
	}
	t.Fatalf("no node %q on the timeline", id)
	return wire.NodeRef{}
}

// lastRef is the ref of the entry committed last on es.
func lastRef(es []wire.PathEntry) wire.NodeRef {
	return es[len(es)-1].Ref
}

// idOf is the id of the node e holds, "" for a context entry.
func idOf(e wire.PathEntry) kernel.NodeID {
	if n, ok := e.Entry.(wire.Node); ok {
		return n.ID
	}
	return ""
}

// nodeAt is the node at es[i], failing when it holds another entry.
func nodeAt(t *testing.T, es []wire.PathEntry, i int) wire.Node {
	t.Helper()
	n, ok := es[i].Entry.(wire.Node)
	if !ok {
		t.Fatalf("entry %d is %T, want a node", i, es[i].Entry)
	}
	return n
}

// epochOf is the ContextEpochEntry r commits.
func epochOf(t *testing.T, r ReconcileResult) wire.ContextEpochEntry {
	t.Helper()
	e, ok := r.Entry.(wire.ContextEpochEntry)
	if !ok {
		t.Fatalf("reconcile entry = %T (kind %d), want a ContextEpochEntry", r.Entry, r.Kind)
	}
	return e
}

// deltaOf is the ContextDeltaEntry r commits.
func deltaOf(t *testing.T, r ReconcileResult) wire.ContextDeltaEntry {
	t.Helper()
	e, ok := r.Entry.(wire.ContextDeltaEntry)
	if !ok {
		t.Fatalf("reconcile entry = %T (kind %d), want a ContextDeltaEntry", r.Entry, r.Kind)
	}
	return e
}

// legacyNode is the context entry e in the form older history stored it:
// a RoleInjection node whose Parts hold the frozen text.
func legacyNode(t *testing.T, id kernel.NodeID, e wire.Entry) wire.Node {
	t.Helper()
	n := wire.Node{ID: id, Role: wire.RoleInjection}
	switch c := e.(type) {
	case wire.ContextEpochEntry:
		ep := c.ContextEpoch
		n.ContextEpoch, n.Parts = &ep, textParts(c.Text)
	case wire.ContextDeltaEntry:
		d := c.ContextDelta
		n.ContextDelta, n.Parts = &d, textParts(c.Text)
	default:
		t.Fatalf("legacyNode(%T): not a context entry", e)
	}
	return n
}

// reconcile folds in.Entries and decides the next context entry.
func reconcile(in ReconcileInput) ReconcileResult {
	folded := FoldContext(in.Entries)
	if reason, ok := NeedsEpoch(folded, in); ok {
		return OpenEpoch(folded, reason, in)
	}
	return PlanDelta(folded, in)
}

// commitReconcile stores res's new snapshots and commits its entry, when it
// has one, after es.
func commitReconcile(t *testing.T, es []wire.PathEntry, snaps map[string]wire.ToolSnapshot, res ReconcileResult) []wire.PathEntry {
	t.Helper()
	addSnaps(snaps, res.NewSnapshots...)
	if res.Entry == nil {
		return es
	}
	return push(es, res.Entry)
}

// withRefs gives the plan items the refs of a timeline committed in their
// order, as PlanItemOf would.
func withRefs(items []PlanItem) []PlanItem {
	for i := range items {
		items[i].Ref = wire.NodeRef{Branch: testBranch, Seq: kernel.Seq(i + 2)}
	}
	return items
}
