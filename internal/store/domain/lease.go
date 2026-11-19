package domain

import "github.com/mochyai/mochy/internal/kernel"

// LivenessTopic is the Hint of a liveness row marked dead or replaced.
const LivenessTopic = "store.liveness"

// LeaseInfo is a key's holder, its Gen and whether the holder is alive.
// A released key has no Holder and is not Live.
type LeaseInfo struct {
	Holder string
	Ref    kernel.LeaseRef
	Live   bool
}

// LeaseState is the persisted key row (key, gen, holder). Gen 0 means the
// row is absent; an empty Holder means released.
type LeaseState struct {
	Key    string
	Holder string
	Gen    int64
}

// Lease is the fence aggregate of one key. Whether its holder is alive is
// not the key's property: callers pass it in from the liveness rows.
type Lease struct {
	s LeaseState
}

// NewLease returns the absent lease of key.
func NewLease(key string) *Lease { return &Lease{s: LeaseState{Key: key}} }

// RestoreLease rebuilds a lease from its persisted row.
func RestoreLease(s LeaseState) *Lease { return &Lease{s: s} }

// Snapshot returns the row to persist. After Forget it has Gen 0 and the
// row is deleted.
func (l *Lease) Snapshot() LeaseState { return l.s }

func (l *Lease) held() bool { return l.s.Gen > 0 && l.s.Holder != "" }

func (l *Lease) ref() kernel.LeaseRef { return kernel.LeaseRef{Key: l.s.Key, Gen: l.s.Gen} }

// Acquire takes the key for holder when it has no live holder; the gen
// moves on by one. holderLive reports whether the current holder's
// liveness row is alive. Otherwise it returns the soft ErrLeaseHeld.
func (l *Lease) Acquire(holder string, holderLive bool) (kernel.LeaseRef, error) {
	if l.held() && holderLive {
		return kernel.LeaseRef{}, ErrLeaseHeld
	}
	return l.Steal(holder), nil
}

// Steal moves the gen on and changes the holder whatever the state. It is
// only for the machine and egress connections.
func (l *Lease) Steal(holder string) kernel.LeaseRef {
	l.s.Gen++
	l.s.Holder = holder
	return l.ref()
}

// Check is the fence: ref must name the current gen of a held key.
// Liveness is not checked: until someone takes over, the holder is the
// only writer.
func (l *Lease) Check(ref kernel.LeaseRef) error {
	if !l.held() || ref.Key != l.s.Key || ref.Gen != l.s.Gen {
		return ErrLeaseLost
	}
	return nil
}

// Release frees the key; the gen is kept so the next Acquire moves on.
func (l *Lease) Release(ref kernel.LeaseRef) error {
	if err := l.Check(ref); err != nil {
		return err
	}
	l.s.Holder = ""
	return nil
}

// Forget deletes a key with no live holder; an absent one is a no-op.
func (l *Lease) Forget(holderLive bool) error {
	if l.held() && holderLive {
		return ErrLeaseHeld
	}
	l.s = LeaseState{Key: l.s.Key}
	return nil
}

// Info backs Leases.Get. An absent lease returns ErrNotFound.
func (l *Lease) Info(holderLive bool) (LeaseInfo, error) {
	if l.s.Gen == 0 {
		return LeaseInfo{}, ErrNotFound
	}
	return LeaseInfo{Holder: l.s.Holder, Ref: l.ref(), Live: l.held() && holderLive}, nil
}
