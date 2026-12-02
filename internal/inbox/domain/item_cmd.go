package domain

import (
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// Boundary is where a run claims input: its admission, which moves what
// waited for a new run into history in the admitting Tx, or a
// round boundary of the running attempt.
type Boundary string

const (
	Admission     Boundary = "admission"
	RoundBoundary Boundary = "round_boundary"
)

type ItemQueued struct {
	Item   ItemID
	Owner  kernel.OwnerID
	Branch kernel.BranchID
	Kind   ItemKind
	Mode   Mode
	Seq    Seq
}

type ItemPromoted struct {
	Item   ItemID
	Branch kernel.BranchID
}

type ItemWithdrawn struct {
	Item   ItemID
	Owner  kernel.OwnerID
	Branch kernel.BranchID
}

// ItemsClaimed lists one claim batch in Seq order.
type ItemsClaimed struct {
	Branch kernel.BranchID
	Run    kernel.RunID
	Items  []ItemID
}

func (it Item) ID() ItemID              { return it.id }
func (it Item) Owner() kernel.OwnerID   { return it.owner }
func (it Item) Branch() kernel.BranchID { return it.branch }
func (it Item) Kind() ItemKind          { return it.kind }
func (it Item) Mode() Mode              { return it.mode }
func (it Item) Content() Content        { return it.content }
func (it Item) Key() IdempotencyKey     { return it.key }
func (it Item) Seq() Seq                { return it.seq }
func (it Item) State() ItemState        { return it.state }
func (it Item) ClaimedBy() kernel.RunID { return it.claimedBy }
func (it Item) QueuedAt() time.Time     { return it.queuedAt }
func (it Item) RequestHash() []byte     { return cloneHash(it.requestHash) }
func (it Item) SentHash() []byte        { return cloneHash(it.sentHash) }
func (it Item) Config() []byte          { return cloneHash(it.config) }

func (it Item) Snapshot() ItemSnapshot {
	return ItemSnapshot{ID: it.id, Owner: it.owner, Branch: it.branch, Kind: it.kind,
		Mode: it.mode, Content: it.content, Key: it.key, Seq: it.seq, State: it.state,
		ClaimedBy: it.claimedBy, QueuedAt: it.queuedAt, RequestHash: cloneHash(it.requestHash),
		SentHash: cloneHash(it.sentHash), Config: cloneHash(it.config)}
}

// Queued is the ItemQueued of the Item as stored, carrying its final Mode
// and assigned Seq.
func (it Item) Queued() ItemQueued {
	return ItemQueued{Item: it.id, Owner: it.owner, Branch: it.branch, Kind: it.kind, Mode: it.mode, Seq: it.seq}
}

func (it Item) pendingErr() error {
	switch it.state {
	case StateClaimed:
		return fmt.Errorf("%w: %s", ErrItemClaimed, it.id)
	case StateWithdrawn:
		return fmt.Errorf("%w: %s", ErrItemWithdrawn, it.id)
	}
	return nil
}

// Promote turns a Pending Turn into SendNow. changed is false when it
// already was.
func (it *Item) Promote() (ItemPromoted, bool, error) {
	changed, err := it.setMode(SendNow)
	if err != nil || !changed {
		return ItemPromoted{}, false, err
	}
	return ItemPromoted{Item: it.id, Branch: it.branch}, true, nil
}

func (it *Item) setMode(m Mode) (bool, error) {
	if it.kind != Turn {
		return false, fmt.Errorf("%w: kind %s", ErrNotPromotable, it.kind)
	}
	if it.content.Isolated && m != Queued {
		return false, fmt.Errorf("%w: isolated turn stays queued", ErrNotPromotable)
	}
	if err := it.pendingErr(); err != nil {
		return false, err
	}
	if it.mode == m {
		return false, nil
	}
	it.mode = m
	return true, nil
}

// Withdraw cancels a Pending Item. changed is false when it already was
// withdrawn.
func (it *Item) Withdraw() (ItemWithdrawn, bool, error) {
	if it.state == StateWithdrawn {
		return ItemWithdrawn{}, false, nil
	}
	if err := it.pendingErr(); err != nil {
		return ItemWithdrawn{}, false, err
	}
	it.state = StateWithdrawn
	return ItemWithdrawn{Item: it.id, Owner: it.owner, Branch: it.branch}, true, nil
}

// Claim hands a Pending, Claimable Item to run.
func (it *Item) Claim(run kernel.RunID, at Boundary) error {
	if run == "" {
		return fmt.Errorf("%w: no run", ErrNotClaimable)
	}
	if err := it.pendingErr(); err != nil {
		return err
	}
	if !Claimable(*it, at) {
		return fmt.Errorf("%w: %s at %s", ErrNotClaimable, it.id, at)
	}
	it.state, it.claimedBy = StateClaimed, run
	return nil
}
