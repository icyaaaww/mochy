package domain

import (
	"cmp"
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// ListItem is the published read model of a listed Entry.
type ListItem struct {
	Entry
	ManualUnread bool
	Unread       bool
	Responders   []Responder
	PathEnd      int64
	LatestRun    *RunView
	ActiveRun    *RunView
	UnreadRuns   []RunView
}

// NewListItem joins an Entry with its receipt; a missing receipt is the
// zero ReadReceipt.
func NewListItem(e Entry, r ReadReceipt) ListItem {
	return ListItem{Entry: e, ManualUnread: r.manualUnread, Unread: Unread(e, r), Responders: Responders(e),
		PathEnd: PathEnd(e), LatestRun: LatestRun(e), ActiveRun: ActiveRun(e), UnreadRuns: UnreadRuns(e, r)}
}

// Unread: manually marked, or a run ended past the read mark. A run that is
// open does not hide an older unread result (old has_unread), and marking
// read while it runs does not acknowledge its later end.
func Unread(e Entry, r ReadReceipt) bool {
	return r.manualUnread || e.LastEndedSeq > r.readSeq
}

// TreeView is one tree of the list at Version: every listed entry, in
// list order. Version rises with every list-visible change of the tree, in
// commit order, under the tree's row lock. A tree with no listed entry has
// an empty Items; Deleted marks a tree that is gone.
type TreeView struct {
	Tree    kernel.TreeID
	Version kernel.Seq
	Deleted bool
	Items   []ListItem
}

// TreeCursor is a keyset position in tree list order:
// (Pinned DESC, LastActivityAt DESC, Tree DESC).
type TreeCursor struct {
	Pinned         bool
	LastActivityAt time.Time
	Tree           kernel.TreeID
}

// TreeKey is a listed tree's place in tree list order: whether any entry is
// pinned, its latest activity, its id. v has at least one item.
func TreeKey(v TreeView) TreeCursor {
	k := TreeCursor{Tree: v.Tree}
	for _, it := range v.Items {
		k.Pinned = k.Pinned || it.Pinned
		if it.LastActivityAt.After(k.LastActivityAt) {
			k.LastActivityAt = it.LastActivityAt
		}
	}
	return k
}

// TimeKey is t in UTC as fixed-width text with every nanosecond digit and no
// fraction point ("2006-01-02T15:04:05" then nine digits, 28 bytes), so byte
// order is time order. The data layer builds the same text from a stored
// last_activity_at in SQL.
func TimeKey(t time.Time) string {
	key := t.UTC().Format("2006-01-02T15:04:05.000000000")
	return key[:19] + key[20:]
}

// Snapshot is an owner's list (whole, or one page when NextCursor is set
// or returned from Page), per tree with a listed entry.
type Snapshot struct {
	Trees      []TreeView
	NextCursor *TreeCursor
}

// TreeStamp is a tree's version, what a stream compares on Resync.
type TreeStamp struct {
	Tree    kernel.TreeID
	Version kernel.Seq
}

// Diff compares the versions a stream has seen with the stored ones:
// changed holds every tree whose version moved or that is new, removed
// every seen tree no longer stored. Both are sorted.
func Diff(seen map[kernel.TreeID]kernel.Seq, now []TreeStamp) (changed, removed []kernel.TreeID) {
	stored := make(map[kernel.TreeID]bool, len(now))
	for _, s := range now {
		stored[s.Tree] = true
		if v, ok := seen[s.Tree]; !ok || v != s.Version {
			changed = append(changed, s.Tree)
		}
	}
	for t := range seen {
		if !stored[t] {
			removed = append(removed, t)
		}
	}
	slices.Sort(changed)
	slices.Sort(removed)
	return changed, removed
}

// SortTrees orders trees by id, so equal views compare equal.
func SortTrees(ts []TreeView) {
	slices.SortFunc(ts, func(a, b TreeView) int { return cmp.Compare(a.Tree, b.Tree) })
}

// Order reports whether a sorts before b: pinned first, then LastActivityAt
// descending, then BranchID, so every device shows the same order.
func Order(a, b Entry) bool {
	if a.Pinned != b.Pinned {
		return a.Pinned
	}
	if !a.LastActivityAt.Equal(b.LastActivityAt) {
		return a.LastActivityAt.After(b.LastActivityAt)
	}
	return a.Branch < b.Branch
}

// CompareItems is Order as a slices.SortFunc comparison.
func CompareItems(a, b ListItem) int {
	switch {
	case Order(a.Entry, b.Entry):
		return -1
	case Order(b.Entry, a.Entry):
		return 1
	}
	return 0
}
