package kit

import (
	"context"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/kernel"
)

// BranchTrees reads a live branch's owner and tree, so the old read
// routes answer 403 for someone else's branch and find its tree;
// ErrNoBranch when there is no live branch.
type BranchTrees interface {
	BranchTree(ctx context.Context, b kernel.BranchID) (kernel.OwnerID, kernel.TreeID, error)
}

// Activity holds the list use cases the old /sessions/activity and
// /sessions/{id}/read routes call. Feed is nil when the process has no
// hint transport; the stream then answers 503.
type Activity struct {
	List   *actapp.GetList
	Feed   *actapp.FollowFeed
	Read   *actapp.MarkRead
	Unread *actapp.MarkUnread
	Ack    *actapp.AckRuns
}
