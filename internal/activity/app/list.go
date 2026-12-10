package app

import (
	"context"

	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

const (
	// DefaultPageLimit is the default tree page size for paginated list and
	// stream head snapshots.
	DefaultPageLimit = 50
	// MaxPageLimit caps the tree page size.
	MaxPageLimit = 200
)

// GetList reads the caller's list in one snapshot: whole (Do), paginated by
// tree keyset cursor (Page), or a single tree (Tree).
type GetList struct{ view ListView }

func NewGetList(v ListView) *GetList { return &GetList{view: v} }

func (q *GetList) Do(ctx context.Context, p kernel.Principal) (domain.Snapshot, error) {
	return q.view.All(ctx, p.Owner)
}

func (q *GetList) Page(ctx context.Context, p kernel.Principal, after *domain.TreeCursor, limit int) (domain.Snapshot, error) {
	return q.view.Page(ctx, p.Owner, after, limit)
}

func (q *GetList) Tree(ctx context.Context, p kernel.Principal, tree kernel.TreeID) ([]domain.TreeView, error) {
	return q.view.Trees(ctx, p.Owner, []kernel.TreeID{tree})
}

// Search matches the projected Title, LineTitle and Preview only, not message
// bodies, ordered by list order (pinned DESC, last_activity_at DESC, branch ASC).
type Search struct{ view ListView }

func NewSearch(v ListView) *Search { return &Search{view: v} }

func (q *Search) Do(ctx context.Context, p kernel.Principal, query string, limit int) ([]domain.ListItem, error) {
	return q.view.Search(ctx, p.Owner, query, limit)
}
