package app

import (
	"context"
	"fmt"

	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// WithdrawItem cancels a caller's Pending Item. Errors: ErrNotFound,
// domain.ErrItemClaimed. Withdrawing twice is nil.
type WithdrawItem struct{ deps Deps }

func NewWithdrawItem(d Deps) *WithdrawItem { return &WithdrawItem{deps: d} }

func (c *WithdrawItem) Do(ctx context.Context, p kernel.Principal, id domain.ItemID) error {
	return c.deps.inTx(ctx, func(r Repos) error {
		it, ver, err := r.Items.Get(ctx, id)
		if err != nil {
			return err
		}
		if !domain.OwnedBy(it.Owner(), p.Owner) {
			return fmt.Errorf("%w: item %s", ErrNotFound, id)
		}
		e, changed, err := it.Withdraw()
		if err != nil || !changed {
			return err
		}
		if err := r.Items.Save(ctx, it, ver); err != nil {
			return err
		}
		return r.Facts.Publish(ctx, ItemWithdrawnV1{Item: e.Item, Owner: e.Owner, Branch: e.Branch})
	})
}

// WithdrawPendingTurnsIn withdraws every Pending Turn of b in the caller's
// Tx and publishes ItemWithdrawnV1 for each; it returns them withdrawn, in
// Seq order. TaskNotices are left pending. It is what a user stop does to
// the branch's queued input: the user stopped to rewrite it (memory-1#22).
func WithdrawPendingTurnsIn(ctx context.Context, r Repos, b kernel.BranchID) ([]domain.Item, error) {
	turns, err := r.Items.PendingTurns(ctx, b)
	if err != nil {
		return nil, err
	}
	return withdrawAll(ctx, r, turns)
}

// WithdrawBranchIn withdraws every Pending Item of a deleted branch, turns
// and notices alike, in the caller's Tx and publishes ItemWithdrawnV1 for
// each; it returns them withdrawn, in Seq order. A deleted branch is no
// leaf, so nothing it queued is delivered (old truncateSession;
// TestInboxDeleteSessionDropsPending).
func WithdrawBranchIn(ctx context.Context, r Repos, b kernel.BranchID) ([]domain.Item, error) {
	items, err := r.Items.Pending(ctx, b)
	if err != nil {
		return nil, err
	}
	return withdrawAll(ctx, r, items)
}

func withdrawAll(ctx context.Context, r Repos, vs []VersionedItem) ([]domain.Item, error) {
	var out []domain.Item
	for _, v := range vs {
		it := v.Item
		e, changed, err := it.Withdraw()
		if err != nil {
			return nil, err
		}
		if !changed {
			continue
		}
		if err := r.Items.Save(ctx, it, v.Version); err != nil {
			return nil, err
		}
		if err := r.Facts.Publish(ctx, ItemWithdrawnV1{Item: e.Item, Owner: e.Owner, Branch: e.Branch}); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, nil
}

// SetDelivery changes when the caller's Pending Turn is delivered and
// returns it. Errors: ErrNotFound, domain.ErrNotPending,
// domain.ErrInvalidDelivery, domain.ErrNotPromotable.
type SetDelivery struct{ deps Deps }

func NewSetDelivery(d Deps) *SetDelivery { return &SetDelivery{deps: d} }

func (c *SetDelivery) Do(ctx context.Context, p kernel.Principal, id domain.ItemID, d domain.Delivery) (domain.Item, error) {
	var out domain.Item
	err := c.deps.inTx(ctx, func(r Repos) error {
		it, ver, err := r.Items.Get(ctx, id)
		if err != nil {
			return err
		}
		if !domain.OwnedBy(it.Owner(), p.Owner) {
			return fmt.Errorf("%w: item %s", ErrNotFound, id)
		}
		changed, err := it.SetDelivery(d)
		if err != nil {
			return err
		}
		out = it
		if !changed {
			return nil
		}
		return r.Items.Save(ctx, it, ver)
	})
	return out, err
}

// ReserveSeq moves the item sequence allocator past seq so newly queued items
// never collide with restored delivery IDs (inbox_<seq>).
type ReserveSeq struct{ deps Deps }

func NewReserveSeq(d Deps) *ReserveSeq { return &ReserveSeq{deps: d} }

func (c *ReserveSeq) Do(ctx context.Context, seq domain.Seq) error {
	if seq <= 0 {
		return nil
	}
	return c.deps.inTx(ctx, func(r Repos) error {
		return r.Items.ReserveSeq(ctx, seq)
	})
}
