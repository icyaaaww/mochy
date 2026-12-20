package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// PreviewsRepo stores environment_previews and environment_preview_tickets on
// both PostgreSQL and SQLite.
type PreviewsRepo struct {
	db store.DB
}

// NewPreviewsRepo constructs a PreviewsRepo backed by db.
func NewPreviewsRepo(db store.DB) *PreviewsRepo {
	return &PreviewsRepo{db: db}
}

const previewCols = `id, target_kind, world_id, machine_id, owner, port, initial_path, title, expires_at, revoked_at, created_at`

func scanPreview(row interface{ Scan(...any) error }) (domain.PreviewGrant, error) {
	var (
		g                          domain.PreviewGrant
		targetKind, machine, owner string
		port                       int64
		revokedAt                  *time.Time
	)
	if err := row.Scan(
		&g.ID, &targetKind, &g.WorldID, &machine, &owner, &port,
		&g.InitialPath, &g.Title, &g.ExpiresAt, &revokedAt, &g.CreatedAt,
	); err != nil {
		return domain.PreviewGrant{}, err
	}
	g.TargetKind = domain.TargetKind(targetKind)
	g.MachineID = kernel.MachineID(machine)
	g.Owner = kernel.OwnerID(owner)
	g.Port = uint16(port)
	g.ExpiresAt = g.ExpiresAt.UTC()
	g.RevokedAt = timeOf(revokedAt)
	g.CreatedAt = g.CreatedAt.UTC()
	return g, nil
}

// Open serializes the lookup and insert for an endpoint. PostgreSQL needs
// a transaction lock even when there is no existing grant to lock.
func (r *PreviewsRepo) Open(ctx context.Context, g domain.PreviewGrant) (domain.PreviewGrant, error) {
	var result domain.PreviewGrant
	err := r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		q := query.Of(tx)
		if r.db.Engine() == store.EnginePG {
			key := fmt.Sprintf("preview/%q/%q/%q/%d/%q", g.Owner, g.WorldID, g.MachineID, g.Port, g.InitialPath)
			if _, err := q.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", key); err != nil {
				return fmt.Errorf("lock preview endpoint: %w", err)
			}
		}
		grant, err := scanPreview(q.QueryRow(`SELECT `+previewCols+` FROM environment_previews
 WHERE owner = ? AND target_kind = ? AND world_id = ? AND machine_id = ? AND port = ? AND initial_path = ?
 AND revoked_at IS NULL AND expires_at > ? ORDER BY expires_at DESC, id LIMIT 1`,
			string(g.Owner), string(g.TargetKind), g.WorldID, string(g.MachineID), int64(g.Port), g.InitialPath, g.CreatedAt.UTC()))
		if errors.Is(err, store.ErrNotFound) {
			grant = g
			err = r.CreateIn(tx, g)
		}
		if err != nil {
			return fmt.Errorf("open preview: %w", err)
		}
		tx.OnCommit(func() { result = grant })
		return nil
	})
	return result, err
}

// Create persists a validated preview grant.
func (r *PreviewsRepo) Create(ctx context.Context, g domain.PreviewGrant) error {
	return r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		return r.CreateIn(tx, g)
	})
}

// CreateIn persists a validated preview grant inside tx.
func (r *PreviewsRepo) CreateIn(tx store.Tx, g domain.PreviewGrant) error {
	if err := g.Validate(); err != nil {
		return err
	}
	_, err := query.Of(tx).Exec(`INSERT INTO environment_previews (
	id, target_kind, world_id, machine_id, owner, port, initial_path, title, expires_at, revoked_at, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		g.ID, string(g.TargetKind), g.WorldID, string(g.MachineID), string(g.Owner),
		int64(g.Port), g.InitialPath, g.Title, g.ExpiresAt.UTC(), nullTime(g.RevokedAt), g.CreatedAt.UTC(),
	)
	if err != nil {
		return fmt.Errorf("environment: create preview %s: %w", g.ID, err)
	}
	return nil
}

// Get reads one preview grant by id, or returns store.ErrNotFound.
func (r *PreviewsRepo) Get(ctx context.Context, id string) (domain.PreviewGrant, error) {
	var got domain.PreviewGrant
	err := r.db.Read(ctx, func(_ context.Context, h store.Snapshot) error {
		var err error
		got, err = r.GetIn(h, id)
		return err
	})
	return got, err
}

// GetIn reads one preview grant by id on snapshot h.
func (r *PreviewsRepo) GetIn(h store.Snapshot, id string) (domain.PreviewGrant, error) {
	g, err := scanPreview(query.Of(h).QueryRow(`SELECT `+previewCols+` FROM environment_previews WHERE id = ?`, id))
	if err != nil {
		return domain.PreviewGrant{}, fmt.Errorf("environment: get preview %s: %w", id, err)
	}
	return g, nil
}

func listPreviews(q query.Q, sql string, args ...any) ([]domain.PreviewGrant, error) {
	rows, err := q.Query(sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.PreviewGrant
	for rows.Next() {
		g, err := scanPreview(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ListByWorld returns previews targeting worldID. When includeInactive is false,
// only non-revoked previews expiring strictly after now are returned.
func (r *PreviewsRepo) ListByWorld(ctx context.Context, worldID string, now time.Time, includeInactive bool) ([]domain.PreviewGrant, error) {
	var out []domain.PreviewGrant
	err := r.db.Read(ctx, func(_ context.Context, h store.Snapshot) error {
		var err error
		out, err = r.ListByWorldIn(h, worldID, now, includeInactive)
		return err
	})
	return out, err
}

// ListByWorldIn runs ListByWorld on snapshot h.
func (r *PreviewsRepo) ListByWorldIn(h store.Snapshot, worldID string, now time.Time, includeInactive bool) ([]domain.PreviewGrant, error) {
	sql := `SELECT ` + previewCols + ` FROM environment_previews WHERE world_id = ?`
	args := []any{worldID}
	if !includeInactive {
		sql += ` AND revoked_at IS NULL AND expires_at > ?`
		args = append(args, now.UTC())
	}
	sql += ` ORDER BY created_at DESC, id`
	out, err := listPreviews(query.Of(h), sql, args...)
	if err != nil {
		return nil, fmt.Errorf("environment: list previews by world %s: %w", worldID, err)
	}
	return out, nil
}

// ListByMachine lists active grants on a single computer owned by owner.
func (r *PreviewsRepo) ListByMachine(ctx context.Context, owner kernel.OwnerID, id kernel.MachineID, now time.Time) ([]domain.PreviewGrant, error) {
	var out []domain.PreviewGrant
	err := r.db.Read(ctx, func(_ context.Context, h store.Snapshot) error {
		var err error
		out, err = listPreviews(query.Of(h), `SELECT `+previewCols+` FROM environment_previews
 WHERE owner = ? AND target_kind = ? AND machine_id = ? AND revoked_at IS NULL AND expires_at > ?
 ORDER BY created_at DESC, id`, string(owner), string(domain.TargetLocalHost), string(id), now.UTC())
		return err
	})
	return out, err
}

// ListByOwner returns previews owned by owner. When includeInactive is false,
// only non-revoked previews expiring strictly after now are returned.
func (r *PreviewsRepo) ListByOwner(ctx context.Context, owner kernel.OwnerID, now time.Time, includeInactive bool) ([]domain.PreviewGrant, error) {
	var out []domain.PreviewGrant
	err := r.db.Read(ctx, func(_ context.Context, h store.Snapshot) error {
		var err error
		out, err = r.ListByOwnerIn(h, owner, now, includeInactive)
		return err
	})
	return out, err
}

// ListByOwnerIn runs ListByOwner on snapshot h.
func (r *PreviewsRepo) ListByOwnerIn(h store.Snapshot, owner kernel.OwnerID, now time.Time, includeInactive bool) ([]domain.PreviewGrant, error) {
	sql := `SELECT ` + previewCols + ` FROM environment_previews WHERE owner = ?`
	args := []any{string(owner)}
	if !includeInactive {
		sql += ` AND revoked_at IS NULL AND expires_at > ?`
		args = append(args, now.UTC())
	}
	sql += ` ORDER BY created_at DESC, id`
	out, err := listPreviews(query.Of(h), sql, args...)
	if err != nil {
		return nil, fmt.Errorf("environment: list previews by owner: %w", err)
	}
	return out, nil
}

// Revoke marks an active preview grant revoked at now if owned by owner.
func (r *PreviewsRepo) Revoke(ctx context.Context, id string, owner kernel.OwnerID, now time.Time) (bool, error) {
	var revoked bool
	err := r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		ok, err := r.RevokeIn(tx, id, owner, now)
		if err != nil {
			return err
		}
		tx.OnCommit(func() { revoked = ok })
		return nil
	})
	return revoked, err
}

// RevokeIn runs Revoke inside tx.
func (r *PreviewsRepo) RevokeIn(tx store.Tx, id string, owner kernel.OwnerID, now time.Time) (bool, error) {
	sql := `UPDATE environment_previews SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`
	args := []any{now.UTC(), id}
	if owner != "" {
		sql += ` AND owner = ?`
		args = append(args, string(owner))
	}
	res, err := query.Of(tx).Exec(sql, args...)
	if err != nil {
		return false, fmt.Errorf("environment: revoke preview %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("environment: revoke preview %s: %w", id, err)
	}
	return n == 1, nil
}

// RevokeByWorldIn revokes all active previews pinned to worldID inside tx.
func (r *PreviewsRepo) RevokeByWorldIn(tx store.Tx, worldID string, now time.Time) (int64, error) {
	res, err := query.Of(tx).Exec(
		`UPDATE environment_previews SET revoked_at = ? WHERE world_id = ? AND revoked_at IS NULL`,
		now.UTC(), worldID,
	)
	if err != nil {
		return 0, fmt.Errorf("environment: revoke previews by world %s: %w", worldID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("environment: revoke previews by world %s: %w", worldID, err)
	}
	return n, nil
}

// CreateTicket persists a single-use preview exchange ticket.
func (r *PreviewsRepo) CreateTicket(ctx context.Context, t domain.PreviewTicket) error {
	return r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		return r.CreateTicketIn(tx, t)
	})
}

// CreateTicketIn persists a single-use preview exchange ticket inside tx.
func (r *PreviewsRepo) CreateTicketIn(tx store.Tx, t domain.PreviewTicket) error {
	if t.Nonce == "" || t.PreviewID == "" || t.Owner == "" || t.ExpiresAt.IsZero() {
		return domain.ErrTicketInvalid
	}
	_, err := query.Of(tx).Exec(`INSERT INTO environment_preview_tickets (
	nonce, preview_id, owner, session_id, session_expires_at, expires_at, used_at
) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		t.Nonce, t.PreviewID, string(t.Owner), t.SessionID,
		nullTime(t.SessionExpiresAt), t.ExpiresAt.UTC(), nullTime(t.UsedAt),
	)
	if err != nil {
		return fmt.Errorf("environment: create preview ticket: %w", err)
	}
	return nil
}

// ConsumeTicket atomically marks an unused, unexpired ticket for previewID as
// used at now and returns it, or returns domain.ErrTicketInvalid.
func (r *PreviewsRepo) ConsumeTicket(ctx context.Context, nonce, previewID string, now time.Time) (domain.PreviewTicket, error) {
	var got domain.PreviewTicket
	err := r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		t, err := r.ConsumeTicketIn(tx, nonce, previewID, now)
		if err != nil {
			return err
		}
		tx.OnCommit(func() { got = t })
		return nil
	})
	return got, err
}

// ConsumeTicketIn atomically consumes a preview ticket inside tx.
func (r *PreviewsRepo) ConsumeTicketIn(tx store.Tx, nonce, previewID string, now time.Time) (domain.PreviewTicket, error) {
	ts := now.UTC()
	var (
		t                        domain.PreviewTicket
		owner                    string
		sessionExpiresAt, usedAt *time.Time
	)
	err := query.Of(tx).QueryRow(`UPDATE environment_preview_tickets
SET used_at = ?
WHERE nonce = ? AND preview_id = ? AND used_at IS NULL AND expires_at > ?
RETURNING nonce, preview_id, owner, session_id, session_expires_at, expires_at, used_at`,
		ts, nonce, previewID, ts,
	).Scan(&t.Nonce, &t.PreviewID, &owner, &t.SessionID, &sessionExpiresAt, &t.ExpiresAt, &usedAt)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return domain.PreviewTicket{}, domain.ErrTicketInvalid
		}
		return domain.PreviewTicket{}, fmt.Errorf("environment: consume preview ticket: %w", err)
	}
	t.Owner = kernel.OwnerID(owner)
	t.SessionExpiresAt = timeOf(sessionExpiresAt)
	t.ExpiresAt = t.ExpiresAt.UTC()
	t.UsedAt = timeOf(usedAt)
	return t, nil
}

// PurgeExpired removes up to limit expired tickets and up to limit expired or
// revoked previews older than before, returning total rows deleted.
func (r *PreviewsRepo) PurgeExpired(ctx context.Context, before time.Time, limit int) (int64, error) {
	var total int64
	err := r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		n, err := r.PurgeExpiredIn(tx, before, limit)
		if err != nil {
			return err
		}
		tx.OnCommit(func() { total = n })
		return nil
	})
	return total, err
}

// PurgeExpiredIn runs PurgeExpired inside tx.
func (r *PreviewsRepo) PurgeExpiredIn(tx store.Tx, before time.Time, limit int) (int64, error) {
	if limit <= 0 {
		limit = 500
	}
	q := query.Of(tx)
	cut := before.UTC()
	resTickets, err := q.Exec(
		`DELETE FROM environment_preview_tickets WHERE nonce IN (SELECT nonce FROM environment_preview_tickets WHERE expires_at < ? LIMIT ?)`,
		cut, int64(limit),
	)
	if err != nil {
		return 0, fmt.Errorf("environment: purge preview tickets: %w", err)
	}
	nTickets, err := resTickets.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("environment: purge preview tickets: %w", err)
	}
	resPreviews, err := q.Exec(
		`DELETE FROM environment_previews WHERE id IN (SELECT id FROM environment_previews WHERE expires_at < ? OR (revoked_at IS NOT NULL AND revoked_at < ?) LIMIT ?)`,
		cut, cut, int64(limit),
	)
	if err != nil {
		return 0, fmt.Errorf("environment: purge previews: %w", err)
	}
	nPreviews, err := resPreviews.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("environment: purge previews: %w", err)
	}
	return nTickets + nPreviews, nil
}
