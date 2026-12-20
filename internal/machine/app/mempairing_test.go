package app_test

import (
	"bytes"
	"context"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/store"
)

// pairingRow is a stored pairing; reads counts the lookups by any name.
type pairingRow struct {
	snap domain.PairingSnapshot
	ver  int64
}

func (s *state) At(store.Snapshot) app.Reader { return s }

func (r lockedReader) At(store.Snapshot) app.Reader { return r }

func (s *state) GetPairing(_ context.Context, id domain.PairingID) (*domain.Pairing, int64, error) {
	s.pairingReads++
	r, ok := s.pairings[id]
	if !ok {
		return nil, 0, app.ErrNotFound
	}
	return domain.RestorePairing(r.snap), r.ver, nil
}

func (s *state) pairingWhere(match func(domain.PairingSnapshot) bool) (*domain.Pairing, int64, error) {
	s.pairingReads++
	for _, r := range s.pairings {
		if match(r.snap) {
			return domain.RestorePairing(r.snap), r.ver, nil
		}
	}
	return nil, 0, app.ErrNotFound
}

func (s *state) PairingByCode(_ context.Context, c domain.PairingCode) (*domain.Pairing, int64, error) {
	return s.pairingWhere(func(p domain.PairingSnapshot) bool { return p.Code == c })
}

func (s *state) PairingByToken(_ context.Context, d domain.TokenDigest) (*domain.Pairing, int64, error) {
	return s.pairingWhere(func(p domain.PairingSnapshot) bool { return bytes.Equal(p.Token, d) })
}

func (r lockedReader) GetPairing(ctx context.Context, id domain.PairingID) (*domain.Pairing, int64, error) {
	st, done := r.with()
	defer done()
	return st.GetPairing(ctx, id)
}

func (r lockedReader) PairingByCode(ctx context.Context, c domain.PairingCode) (*domain.Pairing, int64, error) {
	st, done := r.with()
	defer done()
	return st.PairingByCode(ctx, c)
}

func (r lockedReader) PairingByToken(ctx context.Context, d domain.TokenDigest) (*domain.Pairing, int64, error) {
	st, done := r.with()
	defer done()
	return st.PairingByToken(ctx, d)
}

func (t *memTx) CreatePairing(p *domain.Pairing, now time.Time, max int) error {
	for id, r := range t.pairings {
		if !now.Before(r.snap.ExpiresAt) {
			delete(t.pairings, id)
		}
	}
	if len(t.pairings) >= max {
		return app.ErrPairingsFull
	}
	for _, r := range t.pairings {
		if r.snap.Code == p.Code() || r.snap.ID == p.ID() {
			return app.ErrConflict
		}
	}
	t.pairings[p.ID()] = pairingRow{snap: p.Snapshot(), ver: 1}
	return nil
}

func (t *memTx) SavePairing(p *domain.Pairing, ver int64) error {
	if r, ok := t.pairings[p.ID()]; !ok || r.ver != ver {
		return app.ErrConflict
	}
	t.pairings[p.ID()] = pairingRow{snap: p.Snapshot(), ver: ver + 1}
	return nil
}

func (t *memTx) DeletePairing(id domain.PairingID, ver int64) error {
	if r, ok := t.pairings[id]; !ok || r.ver != ver {
		return app.ErrConflict
	}
	delete(t.pairings, id)
	return nil
}

func (t *memTx) LockOwner(o kernel.OwnerID) (int, error) {
	n := 0
	for _, r := range t.machines {
		if r.snap.Owner == o && r.snap.Origin == domain.OriginPaired && r.snap.RevokedAt.IsZero() {
			n++
		}
	}
	return n, nil
}
