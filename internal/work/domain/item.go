package domain

import (
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// Attempt is the snapshot of the attempt currently holding an item. Lease is
// its fence: Key is the item's FenceKey, Gen came from store.Leases.Acquire.
type Attempt struct {
	No             AttemptNo
	Lease          kernel.LeaseRef
	Holder         HolderID
	StartedAt      time.Time
	WaitGenAtClaim WaitGen
	Deadline       time.Time
}

// Item is a durable unit of work, claimable once due. It is the only write
// aggregate of work; the data layer guards it with a version CAS.
type Item struct {
	s ItemSnapshot
}

// ItemSnapshot is the persisted form of an Item. RerunAt is zero when no
// rerun is pending; Attempt is set exactly while Running; LastGen is the
// lease gen of the latest attempt and bounds the next claim. Spec is the
// kind's policy as of NewItem, without FenceKey.
type ItemSnapshot struct {
	ID       ItemID
	Kind     KindName
	Key      DedupeKey
	FenceKey string
	Payload  []byte
	State    ItemState
	Due      time.Time
	RerunAt  time.Time
	WaitGen  WaitGen
	Failures int
	No       AttemptNo
	LastGen  int64
	Attempt  *Attempt
	EndedAt  time.Time
	Spec     KindSpec
}

// NewItem creates a Scheduled item with AttemptNo 0, a fixed FenceKey and
// a copy of spec.
func NewItem(id ItemID, kind KindName, key DedupeKey, payload []byte, due time.Time, spec KindSpec) (*Item, ItemEnqueued, error) {
	if id == "" || kind == "" || len(payload) == 0 {
		return nil, ItemEnqueued{}, fmt.Errorf("%w: id, kind and payload are required", ErrInvalidItem)
	}
	if len(payload) > MaxPayload {
		return nil, ItemEnqueued{}, fmt.Errorf("%w: %d bytes", ErrPayloadTooLarge, len(payload))
	}
	if err := ValidateSpec(spec); err != nil {
		return nil, ItemEnqueued{}, err
	}
	fk, err := FenceKeyFor(spec, id, payload)
	if err != nil {
		return nil, ItemEnqueued{}, err
	}
	it := &Item{s: ItemSnapshot{
		ID: id, Kind: kind, Key: key, FenceKey: fk,
		Payload: append([]byte(nil), payload...), State: Scheduled, Due: due,
		Spec: policyOf(spec),
	}}
	return it, ItemEnqueued{ItemID: id, Kind: kind, Key: key, FenceKey: fk, Due: due}, nil
}

// RestoreItem rebuilds an Item from its persisted snapshot.
func RestoreItem(s ItemSnapshot) (*Item, error) {
	switch {
	case s.ID == "" || s.Kind == "" || s.FenceKey == "":
		return nil, fmt.Errorf("%w: missing identity", ErrInvalidItem)
	case s.State < Scheduled || s.State > Cancelled:
		return nil, fmt.Errorf("%w: state %d", ErrInvalidItem, int(s.State))
	case (s.State == Running) != (s.Attempt != nil):
		return nil, fmt.Errorf("%w: attempt set iff running", ErrInvalidItem)
	case s.Attempt != nil && (s.Attempt.No != s.No || s.Attempt.Lease.Key != s.FenceKey):
		return nil, fmt.Errorf("%w: attempt does not match item", ErrInvalidItem)
	}
	if err := ValidateSpec(s.Spec); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidItem, err)
	}
	s.Spec = policyOf(s.Spec)
	if s.Attempt != nil {
		a := *s.Attempt
		s.Attempt = &a
	}
	return &Item{s: s}, nil
}

// Snapshot returns the persisted form; the caller owns the copy.
func (it *Item) Snapshot() ItemSnapshot {
	s := it.s
	if s.Attempt != nil {
		a := it.attempt()
		s.Attempt = &a
	}
	return s
}

func (it *Item) ID() ItemID         { return it.s.ID }
func (it *Item) Kind() KindName     { return it.s.Kind }
func (it *Item) Key() DedupeKey     { return it.s.Key }
func (it *Item) FenceKey() string   { return it.s.FenceKey }
func (it *Item) Payload() []byte    { return it.s.Payload }
func (it *Item) State() ItemState   { return it.s.State }
func (it *Item) Due() time.Time     { return it.s.Due }
func (it *Item) No() AttemptNo      { return it.s.No }
func (it *Item) EndedAt() time.Time { return it.s.EndedAt }

// Attempt returns the current attempt; ok is false unless Running.
func (it *Item) Attempt() (a Attempt, ok bool) {
	if it.s.Attempt == nil {
		return Attempt{}, false
	}
	return it.attempt(), true
}

func (it *Item) attempt() Attempt { return *it.s.Attempt }

// Spec is the kind's policy the item was enqueued with.
func (it *Item) Spec() KindSpec { return it.s.Spec }

// PurgeAt is when a terminal item's retention ends; ok is false while the
// item is live or when its kind keeps it forever.
func (it *Item) PurgeAt() (time.Time, bool) {
	if !it.s.State.Terminal() || it.s.Spec.Retention == 0 {
		return time.Time{}, false
	}
	return it.s.EndedAt.Add(it.s.Spec.Retention), true
}

// Purgeable reports a terminal item past its retention.
func (it *Item) Purgeable(now time.Time) bool {
	at, ok := it.PurgeAt()
	return ok && !now.Before(at)
}

// policyOf is spec without FenceKey, which is used only by NewItem.
func policyOf(spec KindSpec) KindSpec {
	spec.FenceKey = nil
	return spec
}
