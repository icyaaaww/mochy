package domain

import (
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// WriteView is everything an append is checked against, kept with the
// branch row so a writer reads it in O(1). Fork points are closed, so the
// view needs nothing from ancestor logs. Segment is the branch's segment
// in effect, nil before its first.
type WriteView struct {
	Owner      kernel.OwnerID
	Tree       kernel.TreeID
	Branch     kernel.BranchID
	Kind       BranchKind
	Path       Path
	Head       kernel.Seq
	Leaf       kernel.NodeID
	LastClosed NodeRef
	OpenCalls  []wire.OpenCall
	Segment    *wire.PathSegment
	Deleted    bool
}

// BranchStatus is who owns a branch, its tree and its deleted mark.
type BranchStatus struct {
	Owner   kernel.OwnerID
	Tree    kernel.TreeID
	Deleted bool
}

// Status is v's BranchStatus.
func (v WriteView) Status() BranchStatus {
	return BranchStatus{Owner: v.Owner, Tree: v.Tree, Deleted: v.Deleted}
}

// NewRootLog returns the genesis of a root branch and the view after it.
func NewRootLog(owner kernel.OwnerID, tree kernel.TreeID, b kernel.BranchID) (wire.Entry, WriteView) {
	return wire.Root{}, WriteView{
		Owner: owner, Tree: tree, Branch: b, Kind: wire.BranchUser,
		Path: Path{{Branch: b, UpTo: 1}}, Head: 1,
	}
}

// ForkSite is a fork point as the caller resolved it: the entry At (the
// root's genesis for a fork from the root), the calls still open there and
// the last closed point at or before it. Numbered is the last node at or
// before At on the parent's path and No its number (the root's genesis and
// 0 when there is none): At itself unless At is a context entry. The
// BranchForked fact names Numbered, so a fact's At is always a message.
type ForkSite struct {
	At         NodeRef
	Numbered   NodeRef
	No         int64
	Open       []wire.OpenCall
	LastClosed NodeRef
}

// ClosedSite is a fork point at node at with no call open.
func ClosedSite(at NodeRef, no int64) ForkSite {
	return ForkSite{At: at, Numbered: at, No: no, LastClosed: at}
}

// GenesisSite is the fork point before the first node of the tree whose
// root branch is root; a fork there starts a sibling of the first node.
func GenesisSite(root kernel.BranchID) ForkSite { return ClosedSite(NodeRef{Branch: root, Seq: 1}, 0) }

// CutPath is p cut at r: the prefixes before r's and r's own up to r.
func CutPath(p Path, r NodeRef) (Path, bool) {
	ord, ok := p.Ord(r)
	if !ok {
		return nil, false
	}
	return append(p[:ord.Prefix:ord.Prefix].clone(), PrefixRef{Branch: r.Branch, UpTo: r.Seq}), true
}

// Fork checks that site is a legal fork point of parent and returns the
// child's genesis, its view and the BranchForked fact. Calls open at the
// site stay open on the child. A delegate branch forks exactly at the
// parent's LastClosed, which must be past the genesis: a sub-agent forks
// a conversation, not an empty path.
func Fork(parent WriteView, site ForkSite, kind BranchKind, child kernel.BranchID, run kernel.RunID) (wire.Entry, WriteView, wire.BranchForked, error) {
	if parent.Deleted {
		return nil, WriteView{}, wire.BranchForked{}, ErrBranchDeleted
	}
	if kind == wire.BranchDelegate {
		at := DelegateForkPoint(parent)
		if at.Branch == "" || at.Seq <= 1 {
			return nil, WriteView{}, wire.BranchForked{}, ErrNoClosedForkPoint
		}
		if site.At != at {
			return nil, WriteView{}, wire.BranchForked{}, ErrForkPointInvalid
		}
	}
	ord, ok := parent.Path.Ord(site.At)
	if !ok {
		return nil, WriteView{}, wire.BranchForked{}, ErrForkPointInvalid
	}
	genesis := wire.Forked{Parent: parent.Branch, At: site.At, Kind: kind, Run: run}
	v := forkView(parent, ord, child, genesis, site)
	origin := wire.ForkUser
	if kind == wire.BranchDelegate {
		origin = wire.ForkDelegation
	}
	fact := wire.BranchForked{Owner: parent.Owner, Tree: parent.Tree, Branch: child,
		Parent: parent.Branch, At: site.Numbered, AtNo: site.No, Kind: kind, Origin: origin, Run: run}
	return genesis, v, fact, nil
}

// ImportFork rebuilds the view of a branch whose exported genesis is f,
// forked from base, the imported branch holding f.At, at site (resolved
// for f.At). f.Parent may differ from base when the fork node lies on an
// ancestor of the parent.
func ImportFork(base WriteView, f wire.Forked, child kernel.BranchID, site ForkSite) (WriteView, error) {
	ord, ok := base.Path.Ord(f.At)
	if !ok || site.At != f.At {
		return WriteView{}, ErrForkPointInvalid
	}
	return forkView(base, ord, child, f, site), nil
}

func forkView(parent WriteView, ord PathOrd, child kernel.BranchID, f wire.Forked, site ForkSite) WriteView {
	path := append(parent.Path[:ord.Prefix:ord.Prefix].clone(),
		PrefixRef{Branch: f.At.Branch, UpTo: f.At.Seq}, PrefixRef{Branch: child, UpTo: 1})
	var open []wire.OpenCall
	if len(site.Open) > 0 {
		open = append(open, site.Open...)
	}
	return WriteView{
		Owner: parent.Owner, Tree: parent.Tree, Branch: child, Kind: f.Kind,
		Path: path, Head: 1, LastClosed: site.LastClosed, OpenCalls: open,
	}
}

// Authorize hides a branch of another owner as a missing tree.
func (v WriteView) Authorize(owner kernel.OwnerID) error {
	if v.Owner != owner {
		return ErrTreeNotFound
	}
	return nil
}

// DelegateForkPoint is where a delegate branch forks: the last closed
// entry, a node or a context entry.
func DelegateForkPoint(v WriteView) NodeRef { return v.LastClosed }
