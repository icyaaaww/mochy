package app

import (
	"context"
	"errors"
	"time"

	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// ErrRestoreExists: the tree or one of its branches is already stored; a
// restore writes into an empty target only.
var ErrRestoreExists = errors.New("conversation: restored tree already exists")

// RestoreTree is a tree as another system wrote it, ids, message numbers
// and times kept. Branches are in an order where each fork point is a
// node of an earlier branch; the first is the root.
type RestoreTree struct {
	ID        kernel.TreeID
	Owner     kernel.OwnerID
	CreatedAt time.Time
	// Title is the tree's title as written; an empty one stays empty, as
	// the other system showed the tree untitled.
	Title    string
	Branches []RestoreBranch
	// Spawn marks a sub-agent's tree: its root is a delegation.
	Spawn *actdomain.Spawn
}

// RestoreBranch forks At, a node of an earlier branch, or before the
// tree's first node when At is empty; the root has no fork.
type RestoreBranch struct {
	ID        kernel.BranchID
	At        kernel.NodeID
	CreatedAt time.Time
	Pinned    bool
	Entries   []RestoreEntry
}

// RestoreEntry is a node with its message number and time, or, when
// UpTo is set, a compaction whose Summary stands in for the path through
// node UpTo. No 0 takes a fresh number.
type RestoreEntry struct {
	Node    wire.Node
	No      int64
	At      time.Time
	UpTo    kernel.NodeID
	Summary string
}

// restoreBatch bounds the entries one Tx appends.
const restoreBatch = 200

// Restore writes trees through the same appends a run's commits take, so a
// restored branch reads as a written one. Each Tx lists what it wrote at
// the time of its last entry, so the list orders restored branches by
// their own activity.
type Restore struct {
	deps  Deps
	holds Holds
}

func NewRestore(d Deps, h Holds) *Restore { return &Restore{deps: d, holds: h} }

// Reserve moves the message number allocator past no before any tree is
// restored, so a fresh number never repeats a kept one.
func (u *Restore) Reserve(ctx context.Context, no int64) error {
	return u.deps.inTx(ctx, func(r Repos) error { return r.Branches().ReserveNos(ctx, no) })
}

// Held is how many trees and import receipts the store holds, a deleted
// tree among them: what a restore would meet. A restore writes into a
// store where it is zero only.
func (u *Restore) Held(ctx context.Context) (int64, error) {
	var n int64
	err := u.deps.inTx(ctx, func(r Repos) error {
		n = 0
		trees, err := r.Trees().Count(ctx)
		if err != nil {
			return err
		}
		receipts, err := r.Imports().Count(ctx)
		n = trees + receipts
		return err
	})
	return n, err
}

// Receipt writes the receipt of an import another system made into a
// restored tree, so the import's key stays taken.
func (u *Restore) Receipt(ctx context.Context, rc domain.ImportReceipt) error {
	return u.deps.inTx(ctx, func(r Repos) error {
		ok, err := r.Imports().Insert(ctx, rc)
		if err == nil && !ok {
			err = ErrRestoreExists
		}
		return err
	})
}

// Do writes t: the tree, its root and title in one Tx, then each branch's
// fork and entries in Txs of restoreBatch entries.
func (u *Restore) Do(ctx context.Context, t RestoreTree) error {
	if len(t.Branches) == 0 {
		return errors.New("conversation: restored tree has no branch")
	}
	for i, b := range t.Branches {
		held, done := u.holds.Hold(ctx, kernel.WriterKey(b.ID))
		err := u.branch(held, t, i)
		done()
		if err != nil {
			return err
		}
	}
	return nil
}

func (u *Restore) branch(ctx context.Context, t RestoreTree, i int) error {
	b := t.Branches[i]
	var spawn *actdomain.Spawn
	if i == 0 {
		spawn = t.Spawn
	}
	err := u.deps.restoring(b.CreatedAt, spawn).inTx(ctx, func(r Repos) error {
		if i == 0 {
			return u.root(ctx, r, t, b)
		}
		return u.fork(ctx, r, t.Owner, t.Branches[0].ID, b)
	})
	if err != nil {
		return err
	}
	for rest := b.Entries; len(rest) > 0; {
		n := batchLen(rest)
		d := u.deps.restoring(rest[n-1].At, nil)
		if err := d.inTx(ctx, func(r Repos) error { return u.write(ctx, r, b.ID, rest[:n]) }); err != nil {
			return err
		}
		rest = rest[n:]
	}
	return nil
}

func (u *Restore) root(ctx context.Context, r Repos, t RestoreTree, b RestoreBranch) error {
	if ok, err := r.Trees().Insert(ctx, domain.NewTree(t.ID, t.Owner, b.ID, t.CreatedAt)); err != nil || !ok {
		return cmpErr(err, ErrRestoreExists)
	}
	genesis, v := domain.NewRootLog(t.Owner, t.ID, b.ID)
	row := domain.BranchRow{Tree: t.ID, Branch: b.ID, Kind: wire.BranchUser, CreatedAt: b.CreatedAt}
	if existed, err := r.Branches().Genesis(ctx, row, genesis, v); err != nil || existed {
		return cmpErr(err, ErrRestoreExists)
	}
	fact := wire.BranchForked{Owner: t.Owner, Tree: t.ID, Branch: b.ID, Kind: wire.BranchUser, Origin: wire.ForkUser}
	if t.Spawn != nil {
		fact.Origin = wire.ForkDelegation
	}
	facts := []wire.Fact{fact}
	m := domain.NewMeta(b.ID, wire.BranchUser, nil)
	if t.Title != "" {
		ev, err := m.SetTitle(domain.Title{Text: t.Title, Source: wire.TitleUser})
		if err != nil {
			return err
		}
		facts = append(facts, *ev)
	}
	return u.meta(ctx, r, m, b, facts)
}

func (u *Restore) fork(ctx context.Context, r Repos, owner kernel.OwnerID, root kernel.BranchID, b RestoreBranch) error {
	br := r.Branches()
	parentID, site := root, domain.GenesisSite(root)
	var p NodePoint
	if b.At != "" {
		var err error
		if p, err = br.Point(ctx, b.At); err != nil {
			return err
		}
		parentID = p.Ref.Branch
	}
	parent, err := br.WriteView(ctx, parentID)
	if err != nil {
		return err
	}
	if b.At != "" {
		if site, err = forkSite(ctx, br, parent, p); err != nil {
			return err
		}
	}
	pmeta, err := r.Metas().Get(ctx, parentID)
	if err != nil {
		return err
	}
	genesis, v, fact, err := domain.Fork(parent, site, wire.BranchUser, b.ID, "")
	if err != nil {
		return err
	}
	row := domain.BranchRow{Tree: parent.Tree, Branch: b.ID, Parent: parentID, ForkAt: site.At, Kind: wire.BranchUser, CreatedAt: b.CreatedAt}
	if existed, err := br.Genesis(ctx, row, genesis, v); err != nil || existed {
		return cmpErr(err, ErrRestoreExists)
	}
	if err := br.BumpChildEpoch(ctx, parentID); err != nil {
		return err
	}
	return u.meta(ctx, r, domain.NewMeta(b.ID, wire.BranchUser, pmeta.Title()), b, []wire.Fact{fact})
}

// meta stores m, pinned as b was, and publishes facts with its pin.
func (u *Restore) meta(ctx context.Context, r Repos, m domain.BranchMeta, b RestoreBranch, facts []wire.Fact) error {
	if b.Pinned {
		ev, err := m.SetPinned(true, b.CreatedAt)
		if err != nil {
			return err
		}
		facts = append(facts, *ev)
	}
	if err := r.Metas().Insert(ctx, m); err != nil {
		return err
	}
	return r.Facts().Publish(ctx, facts...)
}

// write appends es to b under its writer key, at their times and numbers.
func (u *Restore) write(ctx context.Context, r Repos, b kernel.BranchID, es []RestoreEntry) error {
	lease, err := r.Leases().Acquire(ctx, kernel.WriterKey(b))
	if err != nil {
		return err
	}
	v, err := r.Branches().WriteView(ctx, b)
	if err != nil {
		return err
	}
	entries, at, nos, err := u.entries(ctx, r, es)
	if err != nil {
		return err
	}
	if _, _, err := appendTo(ctx, r, v, v.Head, &lease, entries, at, nos, false); err != nil {
		return err
	}
	return r.Leases().Release(ctx, lease)
}

// entries are es as log entries, a compaction's end resolved to its place,
// and the nodes' numbers, a fresh one for each node that has none.
func (u *Restore) entries(ctx context.Context, r Repos, es []RestoreEntry) ([]wire.Entry, []time.Time, []int64, error) {
	out := make([]wire.Entry, len(es))
	at := make([]time.Time, len(es))
	var nos []int64
	for i, e := range es {
		at[i] = e.At
		if e.UpTo == "" {
			out[i] = e.Node
			nos = append(nos, e.No)
			continue
		}
		p, err := r.Branches().Point(ctx, e.UpTo)
		if err != nil {
			return nil, nil, nil, err
		}
		out[i] = wire.Segment{UpTo: p.Ref, Summary: e.Summary}
	}
	if n := count(nos, 0); n > 0 {
		fresh, err := r.Branches().NextNos(ctx, n)
		if err != nil {
			return nil, nil, nil, err
		}
		for i := range nos {
			if nos[i] == 0 {
				nos[i], fresh = fresh[0], fresh[1:]
			}
		}
	}
	return out, at, nos, nil
}

func count[T comparable](xs []T, x T) int {
	n := 0
	for _, y := range xs {
		if y == x {
			n++
		}
	}
	return n
}

// batchLen is how many of es the next Tx appends: at most restoreBatch,
// and a compaction alone, since its end must be stored before it.
func batchLen(es []RestoreEntry) int {
	for i, e := range es {
		switch {
		case e.UpTo != "" && i == 0:
			return 1
		case e.UpTo != "" || i == restoreBatch:
			return i
		}
	}
	return len(es)
}

func cmpErr(err, otherwise error) error {
	if err != nil {
		return err
	}
	return otherwise
}
