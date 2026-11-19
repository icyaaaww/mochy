package domain

import (
	"encoding/json"
	"errors"
	"fmt"
)

// Delivery is when the client asked a Turn to reach the model: Now and
// NextCall at the next round boundary of the running run (Now also takes
// over the conversation), RunEnd as a new run after it.
type Delivery string

const (
	DeliverNow      Delivery = "now"
	DeliverNextCall Delivery = "next_call"
	DeliverRunEnd   Delivery = "run_end"
)

var modeOf = map[Delivery]Mode{DeliverNow: SendNow, DeliverNextCall: NextCall, DeliverRunEnd: Queued}

// ModeOf is the Mode a Turn delivered d is stored with.
func ModeOf(d Delivery) (Mode, error) {
	m, ok := modeOf[d]
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrInvalidDelivery, d)
	}
	return m, nil
}

// Delivery is the item's delivery as the client sees it: now is a request,
// never a state, so a SendNow item reads next_call.
func (it Item) Delivery() Delivery {
	if it.mode == Queued {
		return DeliverRunEnd
	}
	return DeliverNextCall
}

// SetDelivery changes when a Pending Turn is delivered; changed is false
// when it already was. An item no longer pending is ErrNotPending.
func (it *Item) SetDelivery(d Delivery) (bool, error) {
	m, err := ModeOf(d)
	if err != nil {
		return false, err
	}
	changed, err := it.setMode(m)
	if errors.Is(err, ErrItemClaimed) || errors.Is(err, ErrItemWithdrawn) {
		return false, fmt.Errorf("%w: %w", ErrNotPending, err)
	}
	return changed, err
}

// The inbox bounds (old biz.InboxMax*): per branch at most MaxPending
// pending items holding MaxPendingBytes in all, MaxItemBytes per item, and
// a claim at one boundary takes at most ClaimBatch items.
const (
	MaxPending      = 32
	MaxPendingBytes = 32 << 20
	MaxItemBytes    = 16 << 20
	ClaimBatch      = 8
)

// Size is the item's stored payload: its content as stored plus its
// config.
func (it Item) Size() int {
	b, _ := json.Marshal(it.content) // Content always marshals
	return len(b) + len(it.config)
}

// CheckCapacity admits it into a branch whose pending items are pending.
func CheckCapacity(it Item, pending []Item) error {
	size := it.Size()
	if size > MaxItemBytes {
		return fmt.Errorf("%w: %d bytes", ErrItemTooLarge, size)
	}
	if len(pending) >= MaxPending {
		return fmt.Errorf("%w: %d pending", ErrInboxFull, len(pending))
	}
	total := size
	for _, p := range pending {
		total += p.Size()
	}
	if total > MaxPendingBytes {
		return fmt.Errorf("%w: %d pending bytes", ErrInboxFull, total)
	}
	return nil
}
