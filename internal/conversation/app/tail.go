package app

import (
	"context"
	"slices"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// tailPage is how many entries TailOf reads per range; a tail is almost
// always in the first page.
const tailPage = 16

// TailOf reads b's path backwards, a page at a time, to its last visible
// node. Entries other than nodes (failures, segments) are skipped.
func TailOf(ctx context.Context, r Reads, b kernel.BranchID) (domain.Tail, error) {
	v, err := r.Branches().WriteView(ctx, b)
	if err != nil {
		return domain.Tail{}, err
	}
	for i := len(v.Path) - 1; i >= 0; i-- {
		pr := v.Path[i]
		for hi := pr.UpTo; hi >= 2; hi -= tailPage {
			lo := max(2, hi-tailPage+1)
			raw, err := r.Branches().ReadRange(ctx, pr.Branch, lo, hi)
			if err != nil {
				return domain.Tail{}, err
			}
			for j := len(raw) - 1; j >= 0; j-- {
				e, err := wire.Upcast(raw[j])
				if err != nil {
					return domain.Tail{}, err
				}
				if n, ok := e.(wire.Node); ok && n.Role != wire.RoleInjection {
					return domain.TailOf(n), nil
				}
			}
		}
	}
	return domain.Tail{Empty: true}, nil
}

// RecentSegmentNodes reads at most maxNodes non-superseded wire.Node entries
// from the tail of b's current Compaction Segment, oldest first, stopping at
// the active segment's UpTo boundary. It sizes each backward ReadRange step
// from the remaining nodes needed (with a small slack for non-node or
// superseded entries) so the common case completes in one query while keeping
// cost O(maxNodes) instead of folding the entire branch.
func RecentSegmentNodes(ctx context.Context, br BranchRepo, b kernel.BranchID, maxNodes int) ([]wire.Node, error) {
	if maxNodes <= 0 {
		return nil, nil
	}
	v, err := br.WriteView(ctx, b)
	if err != nil {
		return nil, err
	}
	var stop wire.NodeRef
	if v.Segment != nil {
		stop = v.Segment.Segment.UpTo
	}
	var rev []wire.Node
	for i := len(v.Path) - 1; i >= 0 && len(rev) < maxNodes; i-- {
		pr := v.Path[i]
		minSeq := kernel.Seq(2)
		hitStop := false
		if stop != (wire.NodeRef{}) && pr.Branch == stop.Branch {
			minSeq = stop.Seq + 1
			hitStop = true
		}
		for hi := pr.UpTo; hi >= minSeq && len(rev) < maxNodes; {
			step := max(tailPage, maxNodes-len(rev)+4)
			lo := max(minSeq, hi-kernel.Seq(step)+1)
			raw, err := br.ReadRange(ctx, pr.Branch, lo, hi)
			if err != nil {
				return nil, err
			}
			for j := len(raw) - 1; j >= 0 && len(rev) < maxNodes; j-- {
				e, err := wire.Upcast(raw[j])
				if err != nil {
					return nil, err
				}
				n, ok := e.(wire.Node)
				if !ok || n.Superseded {
					continue
				}
				rev = append(rev, n)
			}
			hi = lo - 1
		}
		if hitStop {
			break
		}
	}
	slices.Reverse(rev)
	return rev, nil
}
