package data

import (
	"context"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// UpdateHandle updates the container handle (and optionally containerName /
// daemonID when non-empty) of a live world and marks it running (clearing
// stopped_at and advancing last_active_at).
func (r *WorldsRepo) UpdateHandle(ctx context.Context, id, handle, containerName, daemonID string, now time.Time) error {
	return r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		return r.UpdateHandleIn(tx, id, handle, containerName, daemonID, now)
	})
}

// UpdateHandleIn runs UpdateHandle inside tx.
func (r *WorldsRepo) UpdateHandleIn(tx store.Tx, id, handle, containerName, daemonID string, now time.Time) error {
	ts := now.UTC()
	res, err := query.Of(tx).Exec(`UPDATE environment_worlds
SET handle = CASE WHEN ? <> '' THEN ? ELSE handle END,
	container_name = CASE WHEN ? <> '' THEN ? ELSE container_name END,
	daemon_id = CASE WHEN ? <> '' THEN ? ELSE daemon_id END,
	last_active_at = CASE WHEN last_active_at < ? THEN ? ELSE last_active_at END,
	stopped_at = NULL,
	updated_at = ?
WHERE id = ? AND reclaimed_at IS NULL`,
		handle, handle, containerName, containerName, daemonID, daemonID, ts, ts, ts, id,
	)
	if err != nil {
		return fmt.Errorf("environment: update handle %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("environment: update handle %s: %w", id, err)
	}
	if n == 0 {
		return r.missingOrReclaimed(tx, id)
	}
	return nil
}

// UpdateSpec updates profile, capability tier, image, and startup command of a
// non-legacy live world. Legacy non-volume worlds return ErrLegacyNoVolumeUpgrade.
func (r *WorldsRepo) UpdateSpec(ctx context.Context, id string, profile domain.Profile, tier domain.CapabilityTier, image, startupCmd string, now time.Time) error {
	return r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		return r.UpdateSpecIn(tx, id, profile, tier, image, startupCmd, now)
	})
}

// UpdateSpecIn runs UpdateSpec inside tx.
func (r *WorldsRepo) UpdateSpecIn(tx store.Tx, id string, profile domain.Profile, tier domain.CapabilityTier, image, startupCmd string, now time.Time) error {
	if profile != "" && !profile.Valid() {
		return fmt.Errorf("%w: invalid profile %q", domain.ErrInvalidWorld, profile)
	}
	if tier != "" && !tier.Valid() {
		return fmt.Errorf("%w: invalid capability_tier %q", domain.ErrInvalidWorld, tier)
	}
	res, err := query.Of(tx).Exec(`UPDATE environment_worlds
SET profile = CASE WHEN ? <> '' THEN ? ELSE profile END,
	capability_tier = CASE WHEN ? <> '' THEN ? ELSE capability_tier END,
	image = CASE WHEN ? <> '' THEN ? ELSE image END,
	startup_cmd = ?,
	updated_at = ?
WHERE id = ? AND reclaimed_at IS NULL AND legacy_no_volume = ?`,
		string(profile), string(profile),
		string(tier), string(tier),
		image, image,
		startupCmd, now.UTC(), id, false,
	)
	if err != nil {
		return fmt.Errorf("environment: update spec %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("environment: update spec %s: %w", id, err)
	}
	if n == 1 {
		return nil
	}
	w, err := r.GetIn(tx, id)
	if err != nil {
		return err
	}
	if w.Reclaimed() {
		return domain.ErrWorldReclaimed
	}
	if !w.CanUpgradeSpec() {
		return domain.ErrLegacyNoVolumeUpgrade
	}
	return store.ErrVersionConflict
}

// Rename updates the display name of a live world.
func (r *WorldsRepo) Rename(ctx context.Context, id, name string, now time.Time) error {
	return r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		return r.RenameIn(tx, id, name, now)
	})
}

// RenameIn runs Rename inside tx.
func (r *WorldsRepo) RenameIn(tx store.Tx, id, name string, now time.Time) error {
	res, err := query.Of(tx).Exec(
		`UPDATE environment_worlds SET name = ?, updated_at = ? WHERE id = ? AND reclaimed_at IS NULL`,
		name, now.UTC(), id,
	)
	if err != nil {
		return fmt.Errorf("environment: rename world %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("environment: rename world %s: %w", id, err)
	}
	if n == 0 {
		return r.missingOrReclaimed(tx, id)
	}
	return nil
}

// TouchActive advances last_active_at monotonically on a live world.
func (r *WorldsRepo) TouchActive(ctx context.Context, id string, now time.Time) error {
	return r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		return r.TouchActiveIn(tx, id, now)
	})
}

// TouchActiveIn advances last_active_at inside tx.
func (r *WorldsRepo) TouchActiveIn(tx store.Tx, id string, now time.Time) error {
	ts := now.UTC()
	res, err := query.Of(tx).Exec(`UPDATE environment_worlds
SET last_active_at = CASE WHEN last_active_at < ? THEN ? ELSE last_active_at END,
	updated_at = ?
WHERE id = ? AND reclaimed_at IS NULL`,
		ts, ts, ts, id,
	)
	if err != nil {
		return fmt.Errorf("environment: touch active %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("environment: touch active %s: %w", id, err)
	}
	if n == 0 {
		return r.missingOrReclaimed(tx, id)
	}
	return nil
}

// ClearCreating clears the creating_by fence on a live world and records its
// handle, container name, and daemon ID. When holder is non-empty, the fence
// must match holder; when empty, clears unconditionally (dead-holder recovery).
func (r *WorldsRepo) ClearCreating(ctx context.Context, id, holder, handle, containerName, daemonID string, now time.Time) error {
	return r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		return r.ClearCreatingIn(tx, id, holder, handle, containerName, daemonID, now)
	})
}

// ClearCreatingIn runs ClearCreating inside tx.
func (r *WorldsRepo) ClearCreatingIn(tx store.Tx, id, holder, handle, containerName, daemonID string, now time.Time) error {
	ts := now.UTC()
	sql := `UPDATE environment_worlds
SET creating_by = '',
	creating_at = NULL,
	handle = CASE WHEN ? <> '' THEN ? ELSE handle END,
	container_name = CASE WHEN ? <> '' THEN ? ELSE container_name END,
	daemon_id = CASE WHEN ? <> '' THEN ? ELSE daemon_id END,
	last_active_at = CASE WHEN last_active_at < ? THEN ? ELSE last_active_at END,
	stopped_at = NULL,
	updated_at = ?
WHERE id = ? AND reclaimed_at IS NULL`
	args := []any{handle, handle, containerName, containerName, daemonID, daemonID, ts, ts, ts, id}
	if holder != "" {
		sql += ` AND creating_by = ?`
		args = append(args, holder)
	}
	res, err := query.Of(tx).Exec(sql, args...)
	if err != nil {
		return fmt.Errorf("environment: clear creating %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("environment: clear creating %s: %w", id, err)
	}
	if n == 0 {
		return r.missingOrFenceError(tx, id)
	}
	return nil
}

// MarkStopped finalizes a stop started by holder, clearing stopping_by and
// recording stopped_at.
func (r *WorldsRepo) MarkStopped(ctx context.Context, id, holder string, now time.Time) error {
	return r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		return r.MarkStoppedIn(tx, id, holder, now)
	})
}

// MarkStoppedIn runs MarkStopped inside tx.
func (r *WorldsRepo) MarkStoppedIn(tx store.Tx, id, holder string, now time.Time) error {
	ts := now.UTC()
	sql := `UPDATE environment_worlds SET stopping_by = '', stopping_at = NULL, stopped_at = ?, updated_at = ? WHERE id = ? AND reclaimed_at IS NULL`
	args := []any{ts, ts, id}
	if holder != "" {
		sql += ` AND stopping_by = ?`
		args = append(args, holder)
	}
	res, err := query.Of(tx).Exec(sql, args...)
	if err != nil {
		return fmt.Errorf("environment: mark stopped %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("environment: mark stopped %s: %w", id, err)
	}
	if n == 0 {
		return r.missingOrFenceError(tx, id)
	}
	return nil
}

// AbortStop clears stopping_by without marking the world stopped (for example
// after dead-holder volume recreate replaces the container).
func (r *WorldsRepo) AbortStop(ctx context.Context, id, holder string, now time.Time) error {
	return r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		return r.AbortStopIn(tx, id, holder, now)
	})
}

// AbortStopIn runs AbortStop inside tx.
func (r *WorldsRepo) AbortStopIn(tx store.Tx, id, holder string, now time.Time) error {
	ts := now.UTC()
	sql := `UPDATE environment_worlds SET stopping_by = '', stopping_at = NULL, updated_at = ? WHERE id = ? AND reclaimed_at IS NULL`
	args := []any{ts, id}
	if holder != "" {
		sql += ` AND stopping_by = ?`
		args = append(args, holder)
	}
	res, err := query.Of(tx).Exec(sql, args...)
	if err != nil {
		return fmt.Errorf("environment: abort stop %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("environment: abort stop %s: %w", id, err)
	}
	if n == 0 {
		return r.missingOrFenceError(tx, id)
	}
	return nil
}

// MarkReclaimed finalizes permanent reclamation of a world.
func (r *WorldsRepo) MarkReclaimed(ctx context.Context, id, holder string, now time.Time) error {
	return r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		return r.MarkReclaimedIn(tx, id, holder, now)
	})
}

// MarkReclaimedIn runs MarkReclaimed inside tx.
func (r *WorldsRepo) MarkReclaimedIn(tx store.Tx, id, holder string, now time.Time) error {
	ts := now.UTC()
	sql := `UPDATE environment_worlds SET reclaiming_by = '', reclaiming_at = NULL, reclaimed_at = ?, updated_at = ? WHERE id = ? AND reclaimed_at IS NULL`
	args := []any{ts, ts, id}
	if holder != "" {
		sql += ` AND reclaiming_by = ?`
		args = append(args, holder)
	}
	res, err := query.Of(tx).Exec(sql, args...)
	if err != nil {
		return fmt.Errorf("environment: mark reclaimed %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("environment: mark reclaimed %s: %w", id, err)
	}
	if n == 0 {
		return r.missingOrFenceError(tx, id)
	}
	return nil
}

// AbortReclaim clears reclaiming_by without marking the world reclaimed.
func (r *WorldsRepo) AbortReclaim(ctx context.Context, id, holder string, now time.Time) error {
	return r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		return r.AbortReclaimIn(tx, id, holder, now)
	})
}

// AbortReclaimIn runs AbortReclaim inside tx.
func (r *WorldsRepo) AbortReclaimIn(tx store.Tx, id, holder string, now time.Time) error {
	ts := now.UTC()
	sql := `UPDATE environment_worlds SET reclaiming_by = '', reclaiming_at = NULL, updated_at = ? WHERE id = ? AND reclaimed_at IS NULL`
	args := []any{ts, id}
	if holder != "" {
		sql += ` AND reclaiming_by = ?`
		args = append(args, holder)
	}
	res, err := query.Of(tx).Exec(sql, args...)
	if err != nil {
		return fmt.Errorf("environment: abort reclaim %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("environment: abort reclaim %s: %w", id, err)
	}
	if n == 0 {
		return r.missingOrFenceError(tx, id)
	}
	return nil
}

func (r *WorldsRepo) missingOrReclaimed(h store.Snapshot, id string) error {
	w, err := r.GetIn(h, id)
	if err != nil {
		return err
	}
	if w.Reclaimed() {
		return domain.ErrWorldReclaimed
	}
	return store.ErrVersionConflict
}

func (r *WorldsRepo) missingOrFenceError(h store.Snapshot, id string) error {
	w, err := r.GetIn(h, id)
	if err != nil {
		return err
	}
	if w.Reclaimed() {
		return domain.ErrWorldReclaimed
	}
	return domain.ErrWorldBusy
}

// TakeoverFence atomically transfers a dead holder's fence ("creating",
// "stopping", or "reclaiming") from fromHolder to toHolder under CAS so only
// one recovering instance executes external container/volume cleanup.
func (r *WorldsRepo) TakeoverFence(ctx context.Context, id, fenceKind, fromHolder, toHolder string, now time.Time) (bool, error) {
	if fromHolder == "" || toHolder == "" {
		return false, fmt.Errorf("environment: takeover fence %s requires non-empty holders", id)
	}
	var sqlStmt string
	switch fenceKind {
	case "creating":
		sqlStmt = `UPDATE environment_worlds SET creating_by = ?, creating_at = ?, updated_at = ? WHERE id = ? AND reclaimed_at IS NULL AND creating_by = ?`
	case "stopping":
		sqlStmt = `UPDATE environment_worlds SET stopping_by = ?, stopping_at = ?, updated_at = ? WHERE id = ? AND reclaimed_at IS NULL AND stopping_by = ?`
	case "reclaiming":
		sqlStmt = `UPDATE environment_worlds SET reclaiming_by = ?, reclaiming_at = ?, updated_at = ? WHERE id = ? AND reclaimed_at IS NULL AND reclaiming_by = ?`
	default:
		return false, fmt.Errorf("environment: unknown fence kind %q", fenceKind)
	}
	ts := now.UTC()
	var won bool
	err := r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		res, err := query.Of(tx).Exec(sqlStmt, toHolder, ts, ts, id, fromHolder)
		if err != nil {
			return fmt.Errorf("environment: takeover %s fence %s: %w", fenceKind, id, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("environment: takeover %s fence %s: %w", fenceKind, id, err)
		}
		tx.OnCommit(func() { won = n == 1 })
		return nil
	})
	return won, err
}
