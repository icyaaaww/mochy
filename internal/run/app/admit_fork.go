package app

import (
	"context"
	"errors"
	"fmt"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/run/domain"
)

// forkSite is where a forked run's branch starts: under Parent at node At,
// or before the tree's first node when FromRoot. Parent is also the branch
// whose environment the new branch inherits.
type forkSite struct {
	Parent   kernel.BranchID
	At       kernel.NodeID
	FromRoot bool
}

// fork forks the branch a Fork or Regenerate plan writes and returns the
// branch it inherits from.
func (s Stores) fork(ctx context.Context, l *actapp.Listing, conv convapp.Repos, p AdmissionPlan) (kernel.BranchID, error) {
	r := p.Run
	site, err := siteOf(ctx, conv, r.Owner, p.Tree, p.Target)
	if err != nil {
		return "", err
	}
	if !RecordProps(ctx, nil, *r).Hidden {
		v, err := conv.Branches().WriteView(ctx, site.Parent)
		if err != nil {
			return "", err
		}
		if !v.Deleted {
			visible, err := l.BranchVisible(ctx, r.Owner, site.Parent)
			if err != nil {
				return "", err
			}
			if !visible {
				return "", convdomain.ErrBranchNotFound
			}
		}
	}
	kind := wire.BranchUser
	if r.Lineage.Parent != nil {
		kind = wire.BranchDelegate
	}
	_, _, err = convapp.NewForkBranch().Do(ctx, conv, convapp.ForkInput{Owner: r.Owner,
		Parent: site.Parent, At: site.At, FromRoot: site.FromRoot, Kind: kind, Child: p.Branch, Run: r.ID,
		Time: s.Clock.Now()})
	if errors.Is(err, convdomain.ErrNoClosedForkPoint) {
		return "", fmt.Errorf("%w: branch %s has no closed point to fork", domain.ErrForbidden, site.Parent)
	}
	return site.Parent, err
}

// siteOf resolves the fork point of target t, which writes a new branch
// of tree. A node of another tree is domain.ErrForbidden; a root fork hangs
// under, and inherits from, the tree's last active branch.
func siteOf(ctx context.Context, conv convapp.Reads, owner kernel.OwnerID, tree kernel.TreeID, t domain.AdmitTarget) (forkSite, error) {
	br := conv.Branches()
	switch {
	case t.Kind == domain.TargetFork && t.Branch != "":
		// A sub-agent's fork: conversation forks a delegate branch at the
		// parent's last closed entry, before the turn whose call delegates.
		return forkSite{Parent: t.Branch}, nil
	case t.Kind == domain.TargetFork && t.FromRoot:
		b, err := convapp.LastActiveBranchIn(ctx, conv, owner, tree)
		return forkSite{Parent: b, FromRoot: true}, err
	case t.AtNo != 0:
		pt, err := br.PointByNo(ctx, t.AtNo)
		if err != nil {
			return forkSite{}, err
		}
		return inTree(ctx, br, tree, pt, t.Branch)
	case t.Kind == domain.TargetFork:
		pt, err := br.Point(ctx, t.FromNode)
		if err != nil {
			return forkSite{}, err
		}
		return inTree(ctx, br, tree, pt, t.Branch)
	}
	return lastUser(ctx, conv, owner, tree, t.Branch)
}

// inTree is the site of node pt of tree. Its own branch is the parent;
// once that branch is deleted, a live user branch whose path passes the
// node is, prefer first (old server: a fork needs only the message).
func inTree(ctx context.Context, br convapp.BranchRepo, tree kernel.TreeID, pt convapp.NodePoint, prefer kernel.BranchID) (forkSite, error) {
	v, err := br.WriteView(ctx, pt.Ref.Branch)
	if err != nil {
		return forkSite{}, err
	}
	if v.Tree != tree {
		return forkSite{}, fmt.Errorf("%w: node %s is not in tree %s", domain.ErrForbidden, pt.ID, tree)
	}
	site := forkSite{Parent: pt.Ref.Branch, At: pt.ID}
	if v.Deleted {
		site.Parent, err = livePast(ctx, br, tree, pt.Ref, prefer, site.Parent)
	}
	return site, err
}

// livePast is a live user branch of tree whose path passes ref: prefer
// when it is one, else the newest by convdomain.TreeMap.Newest; orElse
// when none is.
func livePast(ctx context.Context, br convapp.BranchRepo, tree kernel.TreeID, ref wire.NodeRef, prefer, orElse kernel.BranchID) (kernel.BranchID, error) {
	m, _, err := br.Map(ctx, tree)
	if err != nil {
		return "", err
	}
	past := convdomain.TreeMap{Tree: tree, Rows: map[kernel.BranchID]convdomain.MapRow{}}
	for b, row := range m.Rows {
		if row.Deleted || row.Kind != wire.BranchUser {
			continue
		}
		path, err := m.Path(b)
		if err != nil {
			return "", err
		}
		if _, ok := path.Ord(ref); ok {
			past.Rows[b] = row
		}
	}
	if _, ok := past.Rows[prefer]; ok {
		return prefer, nil
	}
	if b, ok := past.Newest(); ok {
		return b, nil
	}
	return orElse, nil
}

// lastUser is b's last visible user node, skipping notices (old
// lastUserMessageID); none is domain.ErrNoUserMessage. A node on an
// ancestor of b forks under its own branch, or under b once that is
// deleted (inTree).
func lastUser(ctx context.Context, conv convapp.Reads, owner kernel.OwnerID, tree kernel.TreeID, b kernel.BranchID) (forkSite, error) {
	h, err := convapp.NewReadBranchRows(conv.Branches()).Do(ctx, owner, b)
	if err != nil {
		return forkSite{}, err
	}
	for i := len(h.Rows) - 1; i >= 0; i-- {
		row := h.Rows[i]
		switch {
		case row.Node.Role != wire.RoleUser || wire.IsNotice(row.Node.Display):
		case row.Ref.Branch == b:
			return forkSite{Parent: b, At: row.Node.ID}, nil
		default:
			return inTree(ctx, conv.Branches(), tree, convapp.NodePoint{ID: row.Node.ID, Ref: row.Ref}, b)
		}
	}
	return forkSite{}, domain.ErrNoUserMessage
}

// genesis opens the root of a new tree or forks the branch the run
// writes; it returns the branch the new one inherits its environment
// from, empty for a new tree or an existing branch.
func (s Stores) genesis(ctx context.Context, l *actapp.Listing, conv convapp.Repos, p AdmissionPlan) (kernel.BranchID, error) {
	r := p.Run
	switch {
	case p.Target.Kind == domain.TargetExisting:
		return "", nil
	case p.Target.Kind == domain.TargetNewTree && p.Delegate != nil:
		return "", convapp.NewOpenRoot().Delegated(ctx, conv, r.Owner, p.Tree, p.Branch, s.Clock.Now(), r.ID, p.Delegate.Title)
	case p.Target.Kind == domain.TargetNewTree:
		return "", convapp.NewOpenRoot().Do(ctx, conv, r.Owner, p.Tree, p.Branch, s.Clock.Now())
	case p.Target.Forks():
		return s.fork(ctx, l, conv, p)
	}
	return "", fmt.Errorf("%w: target %q", domain.ErrInvalidRun, p.Target.Kind)
}
