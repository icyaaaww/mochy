package domain

import "time"

// ReclaimKind is what the reclaim job does next with an object.
type ReclaimKind int

const (
	// Keep: the object is live; nothing to reclaim.
	Keep ReclaimKind = iota
	// RetryAt: still pending; look again at At.
	RetryAt
	// PersistExpired: the object just expired in memory; CAS-write it, then
	// delete the blob and the row.
	PersistExpired
	// DeleteBlobThenRow: expired or released; delete the blob, then the row.
	DeleteBlobThenRow
)

// ReclaimAction is the result of ReclaimStep.
type ReclaimAction struct {
	Kind ReclaimKind
	At   time.Time
}

// ReclaimStep is the reclaim decision table. A pending object past its
// ExpiresAt turns Expired in place.
func (o *Object) ReclaimStep(now time.Time) ReclaimAction {
	switch o.state {
	case Pending:
		if now.Before(o.expiresAt) {
			return ReclaimAction{Kind: RetryAt, At: o.expiresAt}
		}
		o.state = Expired
		return ReclaimAction{Kind: PersistExpired}
	case Expired, Released:
		return ReclaimAction{Kind: DeleteBlobThenRow}
	}
	return ReclaimAction{Kind: Keep}
}
