package app

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// Deletion is what one branch deletion tombstoned: Branches, the deleted
// branch first, then the ones that went with it; TreeDeleted when the
// tree's last user branch went.
type Deletion struct {
	Tree        kernel.TreeID
	Branches    []kernel.BranchID
	TreeDeleted bool
}

// DeleteSite is what a delete read under b's row lock: b's tree and meta,
// and the tree's map.
type DeleteSite struct {
	branch kernel.BranchID
	tree   domain.Tree
	meta   domain.BranchMeta
	tm     domain.TreeMap
	epochs map[kernel.BranchID]int64
}

// Branches are every branch of the tree, delegates included, in id order.
func (s DeleteSite) Branches() []kernel.BranchID { return slices.Sorted(maps.Keys(s.tm.Rows)) }

// LockDeleteIn locks owner's branch b in r's Tx and reads what deleting it
// plans on. The caller reads which of Branches a run is writing after it:
// on PG that set then sees every Tx that held b's row (a fork from b) as
// committed. Errors as old: an unknown or deleted b is
// domain.ErrBranchNotFound, another owner's domain.ErrForbidden.
//
// The tree is locked first, before any branch row. A delete locks b and
// then the branches its plan takes along, and which they are depends on
// the tree: two deletes of one tree, each holding a row the other's plan
// reaches, would wait for each other. Taking turns on the tree rules that
// out; a fork, an append or a rename holds one branch row and never the
// tree, so they run beside it.
func LockDeleteIn(ctx context.Context, r Repos, owner kernel.OwnerID, b kernel.BranchID) (DeleteSite, error) {
	if err := r.Trees().LockOf(ctx, b); err != nil {
		return DeleteSite{}, err
	}
	t, m, err := deletable(ctx, r, owner, b)
	if err != nil {
		return DeleteSite{}, err
	}
	tm, epochs, err := r.Branches().Map(ctx, t.ID())
	if err != nil {
		return DeleteSite{}, err
	}
	return DeleteSite{branch: b, tree: t, meta: m, tm: tm, epochs: epochs}, nil
}

// DeleteBranchIn soft-deletes the branch s locked, in r's Tx (old
// DeleteBranch): the plan climbs by the leaf rule with running counting
// the runs (nil: none), and every tombstone is only marked deleted, its
// log, node index and meta kept until PurgeDeletedIn removes them after
// domain.Retention. It publishes a BranchDeleted per
// tombstone and TreeDeleted with the last user branch. A racing fork is
// ErrForkRace, which the caller reruns in a new Tx.
func DeleteBranchIn(ctx context.Context, r Repos, s DeleteSite, running map[kernel.BranchID]bool, at time.Time) (Deletion, error) {
	t, m := s.tree, s.meta
	plan, err := domain.PlanBranchDelete(s.tm, s.branch, func(x kernel.BranchID) bool { return running[x] })
	if err != nil {
		return Deletion{}, err
	}
	for _, x := range plan.Tombstones {
		if err := tombstone(ctx, r, x, m, s.epochs[x], at); err != nil {
			return Deletion{}, err
		}
	}
	facts := make([]wire.Fact, 0, len(plan.Events)+1)
	for _, ev := range plan.Events {
		facts = append(facts, ev)
	}
	if plan.DeleteTree {
		ev, err := t.Delete(at)
		if err != nil {
			return Deletion{}, err
		}
		ev.Branches = s.Branches()
		if err := r.Trees().MarkDeleted(ctx, t.ID(), at); err != nil {
			return Deletion{}, err
		}
		facts = append(facts, ev)
	}
	if err := r.Facts().Publish(ctx, facts...); err != nil {
		return Deletion{}, err
	}
	return Deletion{Tree: t.ID(), Branches: plan.Tombstones, TreeDeleted: plan.DeleteTree}, nil
}

// deletable loads b's tree and meta for a delete, mapping the errors to
// the old ones.
func deletable(ctx context.Context, r Repos, owner kernel.OwnerID, b kernel.BranchID) (domain.Tree, domain.BranchMeta, error) {
	v, err := r.Branches().WriteView(ctx, b)
	if err != nil {
		return domain.Tree{}, domain.BranchMeta{}, notFound(err)
	}
	if v.Deleted {
		return domain.Tree{}, domain.BranchMeta{}, domain.ErrBranchNotFound
	}
	if v.Owner != owner {
		return domain.Tree{}, domain.BranchMeta{}, domain.ErrForbidden
	}
	t, err := r.Trees().Get(ctx, v.Tree)
	if err != nil {
		return domain.Tree{}, domain.BranchMeta{}, notFound(err)
	}
	if t.Owner() != owner {
		return domain.Tree{}, domain.BranchMeta{}, domain.ErrForbidden
	}
	m, err := r.Metas().Get(ctx, b)
	if err != nil {
		return domain.Tree{}, domain.BranchMeta{}, notFound(err)
	}
	return t, m, notFound(domain.CheckWritable(t, m))
}

func notFound(err error) error {
	if errors.Is(err, domain.ErrBranchDeleted) || errors.Is(err, domain.ErrTreeDeleted) || errors.Is(err, domain.ErrTreeNotFound) {
		return domain.ErrBranchNotFound
	}
	return err
}

// tombstone marks x's meta and row deleted; m is the target's meta, read
// already. A branch without a meta has only its row. A branch taken along
// has its row locked before its meta is read, the order a rename or an
// append takes them in: the other way round, each would hold one and wait
// for the other.
func tombstone(ctx context.Context, r Repos, x kernel.BranchID, m domain.BranchMeta, epoch int64, at time.Time) error {
	if x != m.Branch() {
		if err := r.Branches().LockBranch(ctx, x); err != nil {
			return err
		}
		var err error
		m, err = r.Metas().Get(ctx, x)
		if errors.Is(err, domain.ErrBranchDeleted) {
			return r.Branches().MarkDeleted(ctx, x, epoch, at)
		}
		if err != nil {
			return err
		}
	}
	if err := m.Delete(at); err != nil && !errors.Is(err, domain.ErrBranchDeleted) {
		return err
	}
	if err := r.Metas().Save(ctx, m); err != nil {
		return err
	}
	return r.Branches().MarkDeleted(ctx, x, epoch, at)
}

// BranchGoneIn reports whether b was deleted, read in r's Tx; a branch
// with no row is gone too. Nothing on a deleted branch notifies anyone
// when it ends later (code:execution#81).
func BranchGoneIn(ctx context.Context, r Repos, b kernel.BranchID) (bool, error) {
	v, err := r.Branches().WriteView(ctx, b)
	if errors.Is(err, domain.ErrBranchDeleted) {
		return true, nil
	}
	return v.Deleted, err
}
