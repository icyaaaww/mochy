package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// CloseRunIn ends run's part of b inside the caller's Tx: every call still
// open on b is settled with status, one tool node per call with the last
// one nodeID (domain.CloseOpen), then failure is appended when set, both in one append at expected under lease. closed
// holds the settled calls' positions, sorted as DanglingOf sorts them. With
// nothing to write it returns (nil, expected, nil).
func CloseRunIn(ctx context.Context, r Repos, b kernel.BranchID, run kernel.RunID, lease kernel.LeaseRef, expected kernel.Seq, status wire.ToolStatus, failure *wire.Failure, nodeID kernel.NodeID) ([]kernel.Pos, kernel.Seq, error) {
	v, err := r.Branches().WriteView(ctx, b)
	if err != nil {
		return nil, 0, err
	}
	return closeRun(ctx, r, v, expected, run, lease, status, failure, nodeID)
}

// CloseRunAt is CloseRunIn at v.Head for a caller that read v, b's
// WriteView, earlier in the same Tx.
func CloseRunAt(ctx context.Context, r Repos, v domain.WriteView, run kernel.RunID, lease kernel.LeaseRef, status wire.ToolStatus, failure *wire.Failure, nodeID kernel.NodeID) ([]kernel.Pos, kernel.Seq, error) {
	return closeRun(ctx, r, v, v.Head, run, lease, status, failure, nodeID)
}

func closeRun(ctx context.Context, r Repos, v domain.WriteView, expected kernel.Seq, run kernel.RunID, lease kernel.LeaseRef, status wire.ToolStatus, failure *wire.Failure, nodeID kernel.NodeID) ([]kernel.Pos, kernel.Seq, error) {
	closed, err := openPositions(ctx, r.Branches(), v.OpenCalls)
	if err != nil {
		return nil, 0, err
	}
	var entries []wire.Entry
	for _, n := range domain.CloseOpen(v.OpenCalls, status, run, nodeID) {
		entries = append(entries, n)
	}
	if failure != nil {
		entries = append(entries, *failure)
	}
	if len(entries) == 0 {
		return nil, expected, nil
	}
	_, head, err := appendTo(ctx, r, v, expected, &lease, entries, nil, nil, true)
	if err != nil {
		return nil, 0, err
	}
	return closed, head, nil
}

// openPositions resolves each open call's Pos from its calling node.
func openPositions(ctx context.Context, br BranchRepo, open []wire.OpenCall) ([]kernel.Pos, error) {
	nodes := make(map[wire.NodeRef]wire.Node)
	out := make([]kernel.Pos, 0, len(open))
	for _, c := range open {
		n, ok := nodes[c.At]
		if !ok {
			var err error
			if n, err = nodeAt(ctx, br, c.At); err != nil {
				return nil, err
			}
			nodes[c.At] = n
		}
		p, ok := nodeCallPos(n, c.CallID)
		if !ok {
			return nil, fmt.Errorf("conversation: open call %q at %s:%d has no calling node", c.CallID, c.At.Branch, c.At.Seq)
		}
		out = append(out, p)
	}
	slices.SortFunc(out, comparePos)
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func nodeAt(ctx context.Context, br BranchRepo, at wire.NodeRef) (wire.Node, error) {
	raw, err := br.ReadRange(ctx, at.Branch, at.Seq, at.Seq)
	if err != nil {
		return wire.Node{}, err
	}
	if len(raw) != 1 {
		return wire.Node{}, fmt.Errorf("conversation: no entry at %s:%d", at.Branch, at.Seq)
	}
	e, err := wire.Upcast(raw[0])
	if err != nil {
		return wire.Node{}, err
	}
	n, ok := e.(wire.Node)
	if !ok {
		return wire.Node{}, fmt.Errorf("conversation: entry at %s:%d is %T, not a node", at.Branch, at.Seq, e)
	}
	return n, nil
}
