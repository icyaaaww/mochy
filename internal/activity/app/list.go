package app

import (
	"context"
	"slices"

	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// GetList reads the caller's whole list in one snapshot; it is not paged
// (D-act-24).
type GetList struct{ view ListView }

func NewGetList(v ListView) *GetList { return &GetList{view: v} }

func (q *GetList) Do(ctx context.Context, p kernel.Principal) (domain.Snapshot, error) {
	return q.view.All(ctx, p.Owner)
}

// Search matches the projected Title and Preview only, not message bodies
// (D-act-22).
type Search struct{ view ListView }

func NewSearch(v ListView) *Search { return &Search{view: v} }

func (q *Search) Do(ctx context.Context, p kernel.Principal, query string, limit int) ([]domain.ListItem, error) {
	out, err := q.view.Search(ctx, p.Owner, query, limit)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, domain.CompareItems)
	return out, nil
}
