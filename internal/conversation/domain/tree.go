package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// Tree is a conversation tree: its owner, root branch and state. Branch
// structure lives in the TreeMap, so appends never touch the Tree row; an
// import's key is on its ImportReceipt.
type Tree struct {
	id        kernel.TreeID
	owner     kernel.OwnerID
	root      kernel.BranchID
	createdAt time.Time
	deleted   bool
}

// TreeSnapshot is the stored form of a Tree.
type TreeSnapshot struct {
	ID        kernel.TreeID
	Owner     kernel.OwnerID
	Root      kernel.BranchID
	CreatedAt time.Time
	Deleted   bool
}

// NewTree creates an Active tree whose root branch is root.
func NewTree(id kernel.TreeID, owner kernel.OwnerID, root kernel.BranchID, at time.Time) Tree {
	return Tree{id: id, owner: owner, root: root, createdAt: at}
}

// RestoreTree rebuilds a Tree from storage.
func RestoreTree(s TreeSnapshot) Tree {
	return Tree{id: s.ID, owner: s.Owner, root: s.Root, createdAt: s.CreatedAt, deleted: s.Deleted}
}

func (t Tree) Snapshot() TreeSnapshot {
	return TreeSnapshot{ID: t.id, Owner: t.owner, Root: t.root, CreatedAt: t.createdAt, Deleted: t.deleted}
}

func (t Tree) ID() kernel.TreeID     { return t.id }
func (t Tree) Owner() kernel.OwnerID { return t.owner }
func (t Tree) Root() kernel.BranchID { return t.root }
func (t Tree) CreatedAt() time.Time  { return t.createdAt }
func (t Tree) Deleted() bool         { return t.deleted }

// Authorize hides a tree of another owner as not found.
func (t Tree) Authorize(owner kernel.OwnerID) error {
	if t.owner != owner {
		return ErrTreeNotFound
	}
	return nil
}

// Delete moves the tree to its terminal state.
func (t *Tree) Delete(at time.Time) (wire.TreeDeleted, error) {
	if t.deleted {
		return wire.TreeDeleted{}, ErrTreeDeleted
	}
	t.deleted = true
	return wire.TreeDeleted{Tree: t.id, Owner: t.owner}, nil
}

// CheckWritable rejects appends, forks and meta changes on a deleted tree or
// branch.
func CheckWritable(t Tree, m BranchMeta) error {
	if t.deleted {
		return ErrTreeDeleted
	}
	if m.deleted {
		return ErrBranchDeleted
	}
	return nil
}
