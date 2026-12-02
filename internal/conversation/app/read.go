package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

const (
	defaultPage         = 100
	maxInstructionsPage = 800
)

// GetTreeMap returns the branch structure of an owner's tree.
type GetTreeMap struct {
	trees    TreeRepo
	branches BranchRepo
}

func NewGetTreeMap(t TreeRepo, b BranchRepo) GetTreeMap { return GetTreeMap{trees: t, branches: b} }

func (u GetTreeMap) Do(ctx context.Context, owner kernel.OwnerID, tree kernel.TreeID) (domain.TreeMap, error) {
	t, err := u.trees.Get(ctx, tree)
	if err != nil {
		return domain.TreeMap{}, err
	}
	if err := t.Authorize(owner); err != nil {
		return domain.TreeMap{}, err
	}
	m, _, err := u.branches.Map(ctx, tree)
	return m, err
}

// ReadHistory pages the raw history of a branch path backwards, segments
// and failures included and nothing hidden by segments. before is the
// entry the page ends before (zero = after the head); next is the cursor
// of the following older page, nil at the start. Genesis entries are
// structure, not history, and are left out.
type ReadHistory struct{ branches BranchRepo }

func NewReadHistory(b BranchRepo) ReadHistory { return ReadHistory{branches: b} }

func (u ReadHistory) Do(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID, before wire.NodeRef, limit int) ([]wire.PathEntry, *wire.NodeRef, error) {
	cursor, err := u.open(ctx, owner, b, before, false)
	if err != nil {
		return nil, nil, err
	}
	return cursor.Read(ctx, limit)
}

// HistoryCursor reads progressively older entries on one authorized path,
// within the snapshot that supplied its repository.
type HistoryCursor struct {
	branches BranchRepo
	path     domain.Path
	at       domain.PathOrd
}

// From includes the entry at the cursor. A zero cursor starts at the head.
func (u ReadHistory) From(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID, at wire.NodeRef) (*HistoryCursor, error) {
	return u.open(ctx, owner, b, at, true)
}

func (u ReadHistory) open(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID, at wire.NodeRef, inclusive bool) (*HistoryCursor, error) {
	v, err := u.branches.WriteView(ctx, b)
	if err != nil {
		return nil, err
	}
	if err := v.Authorize(owner); err != nil {
		return nil, err
	}
	if v.Deleted {
		return nil, domain.ErrBranchDeleted
	}
	pos := domain.PathOrd{Prefix: len(v.Path) - 1, Seq: v.Head}
	if at != (wire.NodeRef{}) {
		var ok bool
		if pos, ok = v.Path.Ord(at); !ok {
			return nil, ErrBadCursor
		}
		if !inclusive {
			pos.Seq--
		}
	}
	return &HistoryCursor{branches: u.branches, path: v.Path, at: pos}, nil
}

// Read returns one page in chronological order and advances past it. The
// returned reference is the exclusive cursor for a separately opened page.
func (c *HistoryCursor) Read(ctx context.Context, limit int) ([]wire.PathEntry, *wire.NodeRef, error) {
	if limit <= 0 {
		limit = defaultPage
	}
	out := []wire.PathEntry{}
	at := c.at
	for at.Prefix >= 0 {
		// Seq 1 is structural genesis. Skip it even at a page boundary so
		// the final page does not advertise an empty successor.
		if at.Seq < 2 {
			at.Prefix--
			if at.Prefix >= 0 {
				at.Seq = c.path[at.Prefix].UpTo
			}
			continue
		}
		if len(out) == limit {
			break
		}
		branch := c.path[at.Prefix].Branch
		lo := max(2, at.Seq-kernel.Seq(limit-len(out))+1)
		raw, err := c.branches.ReadRange(ctx, branch, lo, at.Seq)
		if err != nil {
			return nil, nil, err
		}
		for j, row := range slices.Backward(raw) {
			e, err := wire.Upcast(row)
			if err != nil {
				return nil, nil, err
			}
			out = append(out, wire.PathEntry{Ref: wire.NodeRef{Branch: branch, Seq: lo + kernel.Seq(j)}, Entry: e})
		}
		at.Seq = lo - 1
	}
	c.at = at
	slices.Reverse(out)
	if at.Prefix < 0 {
		return out, nil, nil
	}
	next := out[0].Ref
	return out, &next, nil
}

// InstructionsHash resolves the active Epoch/Delta instructions digest starting
// from the already-read newest page and continuing backwards through c only
// when newestPage holds no ContextEpoch. The pages read double in size from
// one default page up to maxInstructionsPage, bounding both total reads and
// peak per-batch memory.
func (c *HistoryCursor) InstructionsHash(ctx context.Context, newestPage []wire.PathEntry, hasMore bool) (string, error) {
	var scan domain.InstructionsHashScan
	scanPage := func(entries []wire.PathEntry) bool {
		for _, e := range slices.Backward(entries) {
			if scan.Step(e.Entry) {
				return true
			}
		}
		return false
	}
	if scanPage(newestPage) {
		return scan.Hash(), nil
	}
	for size := defaultPage; hasMore; size = min(size*2, maxInstructionsPage) {
		page, next, err := c.Read(ctx, size)
		if err != nil {
			return "", err
		}
		if scanPage(page) {
			return scan.Hash(), nil
		}
		hasMore = next != nil
	}
	return scan.Hash(), nil
}

// FoldBranch folds a branch path for trusted in-process callers (run's loop
// at attempt start, memory at extraction); there is no owner check.
type FoldBranch struct{ branches BranchRepo }

func NewFoldBranch(b BranchRepo) FoldBranch { return FoldBranch{branches: b} }

func (u FoldBranch) Do(ctx context.Context, b kernel.BranchID) (wire.PathView, error) {
	v, err := u.branches.WriteView(ctx, b)
	if err != nil {
		return wire.PathView{}, err
	}
	return foldPrefixes(ctx, u.branches, v.Path)
}

// foldPrefixes folds the prefixes of p with each node's No.
func foldPrefixes(ctx context.Context, br BranchRepo, p domain.Path) (wire.PathView, error) {
	logs := make([]domain.PrefixLog, len(p))
	for i, pr := range p {
		es, err := br.ReadLog(ctx, pr.Branch, 1, pr.UpTo)
		if err != nil {
			return wire.PathView{}, err
		}
		l := domain.PrefixLog{Prefix: pr, Raw: make([]wire.RawEntry, len(es)), Nos: make([]int64, len(es))}
		for j, e := range es {
			l.Raw[j], l.Nos[j] = e.Raw, e.No
		}
		logs[i] = l
	}
	return domain.FoldPath(logs)
}

// BranchStatusOf reads b's owner, tree and deleted mark from its write
// view; a purged branch is ErrBranchDeleted.
func BranchStatusOf(ctx context.Context, r Reads, b kernel.BranchID) (domain.BranchStatus, error) {
	v, err := r.Branches().WriteView(ctx, b)
	if err != nil {
		return domain.BranchStatus{}, err
	}
	return v.Status(), nil
}

// TreeOwnerOf returns tree's owner; a missing or deleted tree is
// ErrTreeNotFound.
func TreeOwnerOf(ctx context.Context, r Reads, tree kernel.TreeID) (kernel.OwnerID, error) {
	t, err := r.Trees().Get(ctx, tree)
	return t.Owner(), err
}

// LeafOf returns the last node on b's path.
func LeafOf(ctx context.Context, r Reads, b kernel.BranchID) (kernel.NodeID, error) {
	v, err := r.Branches().WriteView(ctx, b)
	if err != nil {
		return "", err
	}
	return v.Leaf, nil
}

// DanglingOf returns the positions of run's calls still open on b, sorted
// by (Path, Index). Path is the calling node and Index the call's ordinal
// among that node's calls, the position the loop derives exec ids from.
func DanglingOf(ctx context.Context, r Reads, b kernel.BranchID, run kernel.RunID) ([]kernel.Pos, error) {
	v, err := NewFoldBranch(r.Branches()).Do(ctx, b)
	if err != nil {
		return nil, err
	}
	var out []kernel.Pos
	for _, c := range v.OpenCalls {
		if c.Run != run {
			continue
		}
		p, ok := callPos(v.Entries, c)
		if !ok {
			return nil, fmt.Errorf("conversation: open call %q at %s has no calling node", c.CallID, wire.FormatRef(c.At))
		}
		out = append(out, p)
	}
	slices.SortFunc(out, comparePos)
	return out, nil
}

func callPos(entries []wire.PathEntry, c wire.OpenCall) (kernel.Pos, bool) {
	i := slices.IndexFunc(entries, func(e wire.PathEntry) bool { return e.Ref == c.At })
	if i < 0 {
		return kernel.Pos{}, false
	}
	n, ok := entries[i].Entry.(wire.Node)
	if !ok {
		return kernel.Pos{}, false
	}
	return nodeCallPos(n, c.CallID)
}

// nodeCallPos is call's Pos in n: n's id and the call's ordinal among n's
// ToolCall parts.
func nodeCallPos(n wire.Node, call string) (kernel.Pos, bool) {
	ord := 0
	for _, p := range n.Parts {
		tc, ok := p.(wire.ToolCall)
		if !ok {
			continue
		}
		if tc.CallID == call {
			return kernel.Pos{Path: string(n.ID), Index: ord}, true
		}
		ord++
	}
	return kernel.Pos{}, false
}

func comparePos(a, b kernel.Pos) int {
	return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Index, b.Index))
}

// SegmentOf is v's segment in effect, nil when there is none or its end is
// no entry of the path's timeline.
func SegmentOf(v wire.PathView) *domain.SegmentView {
	s := v.Segment
	if s == nil {
		return nil
	}
	for _, e := range v.Entries {
		if e.Ref == s.Segment.UpTo {
			return &domain.SegmentView{ID: wire.FormatRef(s.Ref), UpTo: e.Ref, Summary: s.Segment.Summary}
		}
	}
	return nil
}

// RecentBranches are an owner's sessions by their last activity: live user
// branches of live trees active within [from, to], newest first, at most
// limit, without except (the old sessions.updated_at read).
type RecentBranches struct{ trees TreeRepo }

func NewRecentBranches(t TreeRepo) RecentBranches { return RecentBranches{trees: t} }

func (u RecentBranches) Do(ctx context.Context, owner kernel.OwnerID, except kernel.BranchID, from, to time.Time, limit int) ([]domain.BranchActivity, error) {
	return u.trees.Recent(ctx, owner, except, from, to, limit)
}
