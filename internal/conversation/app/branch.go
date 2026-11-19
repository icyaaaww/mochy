package app

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// OpenRoot creates a tree and its root branch inside the admission Tx. A
// replayed admission finds the stream and returns nil.
type OpenRoot struct{}

func NewOpenRoot() OpenRoot { return OpenRoot{} }

func (o OpenRoot) Do(ctx context.Context, r Repos, owner kernel.OwnerID, tree kernel.TreeID, root kernel.BranchID, at time.Time) error {
	return o.open(ctx, r, owner, tree, root, at, nil)
}

// Delegated opens the tree of a sub-agent that run, delegated by another
// run, starts in: a user tree of its own, titled title by the user's hand
// so its first message does not rename it, listed as a delegation.
func (o OpenRoot) Delegated(ctx context.Context, r Repos, owner kernel.OwnerID, tree kernel.TreeID, root kernel.BranchID,
	at time.Time, run kernel.RunID, title string) error {
	return o.open(ctx, r, owner, tree, root, at, &rootDelegation{run: run, title: title})
}

type rootDelegation struct {
	run   kernel.RunID
	title string
}

func (OpenRoot) open(ctx context.Context, r Repos, owner kernel.OwnerID, tree kernel.TreeID, root kernel.BranchID, at time.Time,
	d *rootDelegation) error {
	t := domain.NewTree(tree, owner, root, at)
	if _, err := r.Trees().Insert(ctx, t); err != nil {
		return err
	}
	genesis, v := domain.NewRootLog(owner, tree, root)
	row := domain.BranchRow{Tree: tree, Branch: root, Kind: wire.BranchUser, CreatedAt: at}
	existed, err := r.Branches().Genesis(ctx, row, genesis, v)
	if err != nil || existed {
		return err
	}
	fact := wire.BranchForked{Owner: owner, Tree: tree, Branch: root, Kind: wire.BranchUser, Origin: wire.ForkUser}
	var title *domain.Title
	if d != nil {
		fact.Origin, fact.Run = wire.ForkDelegation, d.run
		if d.title != "" {
			title = &domain.Title{Text: d.title, Source: wire.TitleUser}
		}
	}
	if err := r.Metas().Insert(ctx, domain.NewMeta(root, wire.BranchUser, title)); err != nil {
		return err
	}
	return r.Facts().Publish(ctx, fact)
}

// ForkInput names a fork: Child forks Parent at node At, or before the
// tree's first node when FromRoot is set (a root edit; At is unused).
type ForkInput struct {
	Owner    kernel.OwnerID
	Parent   kernel.BranchID
	At       kernel.NodeID
	FromRoot bool
	Kind     wire.BranchKind
	Child    kernel.BranchID
	Run      kernel.RunID
	Time     time.Time
}

// ForkBranch forks a branch inside the admission Tx. A replayed admission
// finds the child stream and returns replayed=true without writing.
type ForkBranch struct{}

func NewForkBranch() ForkBranch { return ForkBranch{} }

func (ForkBranch) Do(ctx context.Context, r Repos, in ForkInput) (wire.BranchForked, bool, error) {
	br := r.Branches()
	parent, err := br.WriteView(ctx, in.Parent)
	if err != nil {
		return wire.BranchForked{}, false, err
	}
	pmeta, err := writable(ctx, r, parent, in.Owner)
	if err != nil {
		return wire.BranchForked{}, false, err
	}
	site := domain.GenesisSite(parent.Path[0].Branch)
	if !in.FromRoot {
		p, err := br.Point(ctx, in.At)
		if err != nil {
			return wire.BranchForked{}, false, err
		}
		if site, err = forkSite(ctx, br, parent, p); err != nil {
			return wire.BranchForked{}, false, err
		}
	}
	genesis, v, fact, err := domain.Fork(parent, site, in.Kind, in.Child, in.Run)
	if err != nil {
		return wire.BranchForked{}, false, err
	}
	row := domain.BranchRow{Tree: parent.Tree, Branch: in.Child, Parent: in.Parent, ForkAt: site.At,
		Kind: in.Kind, CreatedAt: in.Time}
	existed, err := br.Genesis(ctx, row, genesis, v)
	if err != nil {
		return wire.BranchForked{}, false, err
	}
	if existed {
		return fact, true, nil
	}
	if err := br.BumpChildEpoch(ctx, in.Parent); err != nil {
		return wire.BranchForked{}, false, err
	}
	if err := r.Metas().Insert(ctx, domain.NewMeta(in.Child, in.Kind, pmeta.Title())); err != nil {
		return wire.BranchForked{}, false, err
	}
	return fact, false, r.Facts().Publish(ctx, fact)
}

// forkSite resolves p as a fork point on base's path. At an open point it
// folds the path up to p for the calls still open there.
func forkSite(ctx context.Context, br BranchRepo, base domain.WriteView, p NodePoint) (domain.ForkSite, error) {
	if p.Closed {
		return domain.ClosedSite(p.Ref, p.No), nil
	}
	cut, ok := domain.CutPath(base.Path, p.Ref)
	if !ok {
		return domain.ForkSite{}, domain.ErrForkPointInvalid
	}
	s, err := foldPrefixes(ctx, br, cut)
	if err != nil {
		return domain.ForkSite{}, err
	}
	return domain.ForkSite{At: p.Ref, No: p.No, Open: s.OpenCalls, LastClosed: s.LastClosed}, nil
}

// writable authorizes owner on v's tree and returns v's meta when both
// are writable.
func writable(ctx context.Context, r Repos, v domain.WriteView, owner kernel.OwnerID) (domain.BranchMeta, error) {
	if err := v.Authorize(owner); err != nil {
		return domain.BranchMeta{}, err
	}
	t, err := r.Trees().Get(ctx, v.Tree)
	if err != nil {
		return domain.BranchMeta{}, err
	}
	if err := t.Authorize(owner); err != nil {
		return domain.BranchMeta{}, err
	}
	m, err := r.Metas().Get(ctx, v.Branch)
	if err != nil {
		return domain.BranchMeta{}, err
	}
	return m, domain.CheckWritable(t, m)
}
