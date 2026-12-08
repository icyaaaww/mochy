package app

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// ListQueue lists the caller's Pending Items on a branch in Seq order; a
// branch of someone else reads as empty.
type ListQueue struct{ reader Reader }

func NewListQueue(r Reader) *ListQueue { return &ListQueue{reader: r} }

func (q *ListQueue) Do(ctx context.Context, p kernel.Principal, b kernel.BranchID) ([]domain.Item, error) {
	return q.reader.Queue(ctx, p.Owner, b)
}

// PendingNotice looks up the caller's Pending TaskNotice on branch under key
// by its deterministic primary key; returns ok=false when absent, on another
// branch, not a TaskNotice, or no longer pending.
type PendingNotice struct{ reader Reader }

func NewPendingNotice(r Reader) *PendingNotice { return &PendingNotice{reader: r} }

func (q *PendingNotice) Do(ctx context.Context, p kernel.Principal, b kernel.BranchID, key domain.IdempotencyKey) (domain.Item, bool, error) {
	it, err := q.reader.ItemByID(ctx, p.Owner, domain.ItemIDFor(p.Owner, key))
	if errors.Is(err, ErrNotFound) {
		return domain.Item{}, false, nil
	}
	if err != nil {
		return domain.Item{}, false, err
	}
	if !domain.OwnedBy(it.Owner(), p.Owner) || it.Branch() != b || it.Kind() != domain.TaskNotice || it.State() != domain.StatePending {
		return domain.Item{}, false, nil
	}
	return it, true, nil
}

// ListTurns lists the caller's Turns on a branch for the client: with a
// key only the one queued under it, otherwise the pending ones and the
// latest settled ones. TaskNotices are never listed.
type ListTurns struct{ reader Reader }

func NewListTurns(r Reader) *ListTurns { return &ListTurns{reader: r} }

func (q *ListTurns) Do(ctx context.Context, p kernel.Principal, b kernel.BranchID, key domain.IdempotencyKey) ([]domain.Item, error) {
	return q.reader.Turns(ctx, p.Owner, b, key)
}

// ItemAt is the caller's item seq on a branch; ErrNotFound when there is
// none or it is someone else's.
type ItemAt struct{ reader Reader }

func NewItemAt(r Reader) *ItemAt { return &ItemAt{reader: r} }

func (q *ItemAt) Do(ctx context.Context, p kernel.Principal, b kernel.BranchID, seq domain.Seq) (domain.Item, error) {
	return q.reader.Item(ctx, p.Owner, b, seq)
}
