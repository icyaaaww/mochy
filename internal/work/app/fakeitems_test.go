package app

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/work/domain"
)

// fakeItems is an in-memory Items driven by the real domain commands. A
// key is held until End releases it or its holder dies (kill).
type fakeItems struct {
	mu     sync.Mutex
	spec   func(domain.KindName) (domain.KindSpec, error)
	clock  kernel.Clock
	items  map[domain.ItemID]*domain.Item
	logs   map[domain.ItemID][]domain.AttemptRecord
	leases map[string]*fakeLease
	ends   []endCall
	dead   map[domain.HolderID]bool
	// orphanOf is the identity Orphans answers for.
	orphanOf domain.HolderID
	purgeErr error
	// reads counts Candidates calls.
	reads int
	// faults are the errors the next calls of a method return, one each.
	faults map[string][]error
}

// failNext makes the next len(errs) calls of method (Candidates, Acquire
// or Orphans) fail, with errs[i] on call i, before they read or write.
func (f *fakeItems) failNext(method string, errs ...error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.faults == nil {
		f.faults = map[string][]error{}
	}
	f.faults[method] = append(f.faults[method], errs...)
}

// fault pops the error method's next call is to return. Caller holds f.mu.
func (f *fakeItems) fault(method string) error {
	q := f.faults[method]
	if len(q) == 0 {
		return nil
	}
	f.faults[method] = q[1:]
	return q[0]
}

type fakeLease struct {
	holder domain.HolderID
	gen    int64
	held   bool
}

// live reports a key held by a holder that has not died.
func (f *fakeItems) live(l *fakeLease) bool {
	return l != nil && l.held && !f.dead[l.holder]
}

type endCall struct {
	no    domain.AttemptNo
	lease kernel.LeaseRef
	out   domain.Outcome
	err   error
}

func newFakeItems(spec func(domain.KindName) (domain.KindSpec, error), clock kernel.Clock) *fakeItems {
	return &fakeItems{
		spec: spec, clock: clock, items: map[domain.ItemID]*domain.Item{},
		logs: map[domain.ItemID][]domain.AttemptRecord{}, leases: map[string]*fakeLease{},
		dead: map[domain.HolderID]bool{},
	}
}

func (f *fakeItems) EnqueueTx(_ context.Context, _ store.Tx, req EnqueueReq, id domain.ItemID, _ time.Time) (domain.ItemID, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if it := f.holderOfKey(req.Kind, req.Key); it != nil {
		return f.resubmit(it, req)
	}
	spec, err := f.spec(req.Kind)
	if err != nil {
		return "", false, err
	}
	it, _, err := domain.NewItem(id, req.Kind, req.Key, req.Payload, req.Due, spec)
	if err != nil {
		return "", false, err
	}
	f.items[id] = it
	return id, true, nil
}

func (f *fakeItems) liveByKey(kind domain.KindName, key domain.DedupeKey) *domain.Item {
	for _, it := range f.items {
		if key != "" && it.Kind() == kind && it.Key() == key && !it.State().Terminal() {
			return it
		}
	}
	return nil
}

// holderOfKey is the item holding {kind, key}, as the store's: the live
// one, or an ended one whose kind keeps the key.
func (f *fakeItems) holderOfKey(kind domain.KindName, key domain.DedupeKey) *domain.Item {
	for _, it := range f.items {
		if key != "" && it.Kind() == kind && it.Key() == key && (!it.State().Terminal() || it.Spec().KeepKey) {
			return it
		}
	}
	return nil
}

// resubmit is the store's: the holder Keeps the payload or is woken.
func (f *fakeItems) resubmit(it *domain.Item, req EnqueueReq) (domain.ItemID, bool, error) {
	kept, err := it.Keeps(req.Payload)
	if err != nil {
		return "", false, err
	}
	if !kept {
		_, err = it.Wake(req.Due)
	}
	return it.ID(), false, err
}

// resolve finds the item ref names; Queue has validated ref.
func (f *fakeItems) resolve(ref ItemRef) (*domain.Item, error) {
	it := f.items[ref.ID]
	if ref.ID == "" {
		it = f.liveByKey(ref.Kind, ref.Key)
	}
	if it == nil {
		return nil, ErrNotFound
	}
	return it, nil
}

func (f *fakeItems) WakeTx(_ context.Context, _ store.Tx, ref ItemRef, at, _ time.Time) error {
	return f.with(ref, func(it *domain.Item) error { _, err := it.Wake(at); return err })
}

func (f *fakeItems) RescheduleTx(_ context.Context, _ store.Tx, ref ItemRef, at, _ time.Time) error {
	return f.with(ref, func(it *domain.Item) error { _, err := it.Reschedule(at); return err })
}

func (f *fakeItems) VoidTx(_ context.Context, _ store.Tx, ref ItemRef, now time.Time) error {
	return f.with(ref, func(it *domain.Item) error { _, err := it.Void(now); return err })
}

func (f *fakeItems) LiveTx(ctx context.Context, _ store.Tx, kind domain.KindName, prefix string) ([]LiveItem, error) {
	return f.LiveAt(ctx, nil, kind, prefix)
}

func (f *fakeItems) LiveAt(_ context.Context, _ store.Snapshot, kind domain.KindName, prefix string) ([]LiveItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []LiveItem
	for _, it := range f.items {
		if it.Kind() == kind && !it.State().Terminal() && strings.HasPrefix(string(it.Key()), prefix) {
			out = append(out, LiveItem{ID: it.ID(), Key: it.Key(), Payload: it.Payload(), Running: it.State() == domain.Running, Started: it.No() > 0})
		}
	}
	return out, nil
}

func (f *fakeItems) LockLiveItemTx(_ context.Context, _ store.Tx, id domain.ItemID) (LiveItem, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	it, ok := f.items[id]
	if !ok || it.State().Terminal() {
		return LiveItem{}, false, nil
	}
	return LiveItem{ID: it.ID(), Key: it.Key(), Payload: it.Payload(), Running: it.State() == domain.Running, Started: it.No() > 0}, true, nil
}

func (f *fakeItems) with(ref ItemRef, cmd func(*domain.Item) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	it, err := f.resolve(ref)
	if err != nil {
		return err
	}
	return cmd(it)
}

// Candidates reads both halves and NextDue under one lock, as the store
// does in one snapshot.
func (f *fakeItems) Candidates(_ context.Context, kinds []domain.KindName, now time.Time, limit int) (Round, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if err := f.fault("Candidates"); err != nil {
		return Round{}, err
	}
	var r Round
	for _, it := range f.items {
		v, ok := domain.ClaimableOf(it)
		if !ok || !containsKind(kinds, v.Kind) {
			continue
		}
		l := f.leases[it.FenceKey()]
		switch {
		// Like the store: a Running item is a candidate only once its
		// holder died; an orphan of a live holder comes back via Orphans.
		case v.TakeOver() && (l == nil || f.dead[l.holder]):
			r.Takeovers = append(r.Takeovers, v)
		case !v.TakeOver() && !v.Due.After(now):
			r.Due = append(r.Due, v)
		case !v.TakeOver() && (!r.HasNext || v.Due.Before(r.NextDue)):
			r.NextDue, r.HasNext = v.Due, true
		}
	}
	r.Takeovers = r.Takeovers[:min(len(r.Takeovers), limit)]
	r.Due = r.Due[:min(len(r.Due), limit-len(r.Takeovers))]
	return r, nil
}

func containsKind(ks []domain.KindName, k domain.KindName) bool {
	for _, x := range ks {
		if x == k {
			return true
		}
	}
	return false
}
