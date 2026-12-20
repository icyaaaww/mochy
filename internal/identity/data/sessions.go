package data

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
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

// GetByIDPrefix reads the session whose hash starts with prefix via a primary
// key range scan, without modifying renewed_at.
func (k *Sessions) GetByIDPrefix(ctx context.Context, prefix [16]byte) (domain.Session, error) {
	var lo, hi [32]byte
	copy(lo[:16], prefix[:])
	copy(hi[:16], prefix[:])
	for i := 16; i < len(hi); i++ {
		hi[i] = 0xff
	}
	var s domain.Session
	err := k.db.Read(ctx, func(_ context.Context, rh store.Snapshot) error {
		return query.Of(rh).QueryRow(`SELECT issuer, subject, email, email_verified, created_at, renewed_at
			FROM identity_sessions WHERE hash >= ? AND hash <= ? LIMIT 1`, lo[:], hi[:]).Scan(
			&s.Ref.Issuer, &s.Ref.Subject, &s.Email, &s.EmailVerified, &s.Created, &s.Renewed)
	})
	if errors.Is(err, store.ErrNotFound) {
		return domain.Session{}, fmt.Errorf("identity/data: session: %w", app.ErrNotFound)
	}
	if err != nil {
		return domain.Session{}, fmt.Errorf("identity/data: read session by id: %w", err)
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

// liveBatchSize caps how many prefix ranges one Live query binds so parameter
// counts stay well under SQLite's bind limit.
const liveBatchSize = 64

type sessionKeyRange struct {
	lo, hi [32]byte
}

// Live returns the subset of sessionIDs that still have a non-expired row at
// now. Each valid 16-byte hex SessionID is queried via an indexed primary-key
// prefix range [prefix||00.., prefix||ff..] on both SQLite and PostgreSQL.
func (k *Sessions) Live(ctx context.Context, sessionIDs []string, now time.Time) (map[string]bool, error) {
	seen := make(map[string]struct{}, len(sessionIDs))
	ranges := make([]sessionKeyRange, 0, len(sessionIDs))
	for _, id := range sessionIDs {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		if len(id) != 32 {
			continue
		}
		prefix, err := hex.DecodeString(id)
		if err != nil || len(prefix) != 16 {
			continue
		}
		var r sessionKeyRange
		copy(r.lo[:16], prefix)
		copy(r.hi[:16], prefix)
		for i := 16; i < 32; i++ {
			r.hi[i] = 0xff
		}
		ranges = append(ranges, r)
	}
	live := make(map[string]bool, len(ranges))
	if len(ranges) == 0 {
		return live, nil
	}
	idleCutoff := now.Add(-domain.SessionIdle)
	maxCutoff := now.Add(-domain.SessionMax)
	err := k.db.Read(ctx, func(_ context.Context, rh store.Snapshot) error {
		clear(live)
		q := query.Of(rh)
		for start := 0; start < len(ranges); start += liveBatchSize {
			batch := ranges[start:min(start+liveBatchSize, len(ranges))]
			if err := scanLiveBatch(q, batch, idleCutoff, maxCutoff, live); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("identity/data: live sessions: %w", err)
	}
	return live, nil
}

func scanLiveBatch(q query.Q, batch []sessionKeyRange, idleCutoff, maxCutoff time.Time, live map[string]bool) error {
	// UNION ALL ensures SQLite without ANALYZE uses the primary-key prefix
	// range index for every branch instead of degrading to scanning
	// identity_sessions_renewed when an OR clause exceeds ~14 terms; PostgreSQL
	// likewise executes an Index Scan per branch.
	var b strings.Builder
	args := make([]any, 0, 4*len(batch))
	for i, r := range batch {
		if i > 0 {
			b.WriteString(` UNION ALL `)
		}
		b.WriteString(`SELECT hash FROM identity_sessions WHERE hash >= ? AND hash <= ? AND renewed_at > ? AND created_at > ?`)
		args = append(args, r.lo[:], r.hi[:], idleCutoff, maxCutoff)
	}
	rows, err := q.Query(b.String(), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		if len(raw) == 32 {
			var h [32]byte
			copy(h[:], raw)
			live[app.SessionID(h)] = true
		}
	}
	return rows.Err()
}
