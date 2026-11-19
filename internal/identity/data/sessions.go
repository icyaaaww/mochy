package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/identity/app"
	"github.com/mochyai/mochy/internal/identity/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// Sessions implements app.SessionStore.
type Sessions struct{ db store.DB }

var _ app.SessionStore = (*Sessions)(nil)

func NewSessions(db store.DB) *Sessions { return &Sessions{db: db} }

// Create stores s and drops, in the same Tx, the sessions that ended by
// s.Created: idle since SessionIdle, or begun SessionMax ago.
func (k *Sessions) Create(ctx context.Context, hash [32]byte, s domain.Session) error {
	err := k.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		q := query.Of(tx)
		if _, err := q.Exec(`DELETE FROM identity_sessions WHERE renewed_at <= ? OR created_at <= ?`,
			s.Created.Add(-domain.SessionIdle), s.Created.Add(-domain.SessionMax)); err != nil {
			return err
		}
		_, err := q.Exec(`INSERT INTO identity_sessions (hash, issuer, subject, email, email_verified, created_at, renewed_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, hash[:], s.Ref.Issuer, s.Ref.Subject, s.Email, s.EmailVerified, s.Created, s.Renewed)
		return err
	})
	if err != nil {
		return fmt.Errorf("identity/data: create session: %w", err)
	}
	return nil
}

func (k *Sessions) Get(ctx context.Context, hash [32]byte) (domain.Session, error) {
	var s domain.Session
	err := k.db.Read(ctx, func(_ context.Context, rh store.Snapshot) error {
		return query.Of(rh).QueryRow(`SELECT issuer, subject, email, email_verified, created_at, renewed_at
			FROM identity_sessions WHERE hash = ?`, hash[:]).Scan(&s.Ref.Issuer, &s.Ref.Subject, &s.Email,
			&s.EmailVerified, &s.Created, &s.Renewed)
	})
	if errors.Is(err, store.ErrNotFound) {
		return domain.Session{}, fmt.Errorf("identity/data: session: %w", app.ErrNotFound)
	}
	if err != nil {
		return domain.Session{}, fmt.Errorf("identity/data: read session: %w", err)
	}
	return s, nil
}

// Renew writes at only over a renewal at least SessionRenewEvery older, so
// concurrent renewals of one session write once.
func (k *Sessions) Renew(ctx context.Context, hash [32]byte, at time.Time) error {
	err := k.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		_, err := query.Of(tx).Exec(`UPDATE identity_sessions SET renewed_at = ? WHERE hash = ? AND renewed_at <= ?`,
			at, hash[:], at.Add(-domain.SessionRenewEvery))
		return err
	})
	if err != nil {
		return fmt.Errorf("identity/data: renew session: %w", err)
	}
	return nil
}

// Delete removes the session and, when there was one, publishes
// identity.RevokedHint for it in the same Tx, so its open streams end.
func (k *Sessions) Delete(ctx context.Context, hash [32]byte) error {
	err := k.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		res, err := query.Of(tx).Exec(`DELETE FROM identity_sessions WHERE hash = ?`, hash[:])
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		return k.db.Hints().Publish(tx, identity.RevokedHint, []byte(app.SessionID(hash)))
	})
	if err != nil {
		return fmt.Errorf("identity/data: delete session: %w", err)
	}
	return nil
}
