package app

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// AppendEntries appends to a branch inside the caller's Tx (claim, round
// commit, run end or an import batch). There is no owner check: only the
// attempt holding the branch's writer lease can append. ErrSeqConflict,
// ErrBranchDeleted and the store's ErrLeaseLost pass through.
type AppendEntries struct{}

func NewAppendEntries() AppendEntries { return AppendEntries{} }

func (AppendEntries) Do(ctx context.Context, r Repos, b kernel.BranchID, expected kernel.Seq, lease *kernel.LeaseRef, entries []wire.Entry) ([]wire.Committed, kernel.Seq, error) {
	br := r.Branches()
	v, err := br.WriteView(ctx, b)
	if err != nil {
		return nil, 0, err
	}
	return appendTo(ctx, r, v, expected, lease, entries, nil, nil, true)
}

// appendTo appends entries to v; at, when given, is the time each entry
// records, else they record the time of the write; nos, when given, are the
// nodes' message numbers, else the allocator's. title lets the first user
// turn name an untitled branch; a restore keeps the title as written.
func appendTo(ctx context.Context, r Repos, v domain.WriteView, expected kernel.Seq, lease *kernel.LeaseRef, entries []wire.Entry,
	at []time.Time, nos []int64, title bool) ([]wire.Committed, kernel.Seq, error) {
	br := r.Branches()
	points, err := segmentPoints(ctx, br, v, entries)
	if err != nil {
		return nil, 0, err
	}
	if _, _, _, err := v.Append(expected, lease, entries, points); err != nil {
		return nil, 0, err
	}
	if n := domain.CountNodes(entries); n > 0 && nos == nil {
		if nos, err = br.NextNos(ctx, n); err != nil {
			return nil, 0, err
		}
	}
	next, committed, facts, err := v.AppendNumbered(expected, lease, entries, points, nos)
	if err != nil {
		return nil, 0, err
	}
	if len(committed) == 0 {
		return nil, v.Head, nil
	}
	for i := range at {
		committed[i].At = at[i]
	}
	if err := br.Append(ctx, v.Branch, expected, lease, next, committed); err != nil {
		return nil, 0, err
	}
	if title && v.Kind == wire.BranchUser {
		if t, ok := domain.AutoTitle(committed); ok {
			set, err := r.Metas().AutoTitle(ctx, v.Branch, t)
			if err != nil {
				return nil, 0, err
			}
			if set {
				facts = append(facts, wire.TitleSet{Branch: v.Branch, Text: t.Text, Source: t.Source})
			}
		}
	}
	if err := r.Facts().Publish(ctx, facts...); err != nil {
		return nil, 0, err
	}
	return committed, next.Head, nil
}

// AppendSegment commits a compaction of b's path through node upTo after
// expected, inside the caller's Tx and under its lease, and returns the
// head and the message number of keep, the first node the compaction
// leaves raw. upTo must be a closed node on b's path before the head and
// past the segment in effect (domain.ErrSegmentRange otherwise); a node not
// committed is domain.ErrForkPointInvalid.
func AppendSegment(ctx context.Context, r Repos, b kernel.BranchID, expected kernel.Seq, lease *kernel.LeaseRef,
	upTo, keep kernel.NodeID, summary string) (kernel.Seq, int64, error) {
	br := r.Branches()
	end, err := br.Point(ctx, upTo)
	if err != nil {
		return 0, 0, err
	}
	kept, err := br.Point(ctx, keep)
	if err != nil {
		return 0, 0, err
	}
	_, head, err := NewAppendEntries().Do(ctx, r, b, expected, lease, []wire.Entry{wire.Segment{UpTo: end.Ref, Summary: summary}})
	return head, kept.No, err
}
