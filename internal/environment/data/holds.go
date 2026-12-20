package data

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/environment/app"
	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// StartStopResult aliases app.StartStopResult so WorldsRepo satisfies
// app.WorldsStore directly.
type StartStopResult = app.StartStopResult

// StartReclaimResult aliases app.StartReclaimResult so WorldsRepo satisfies
// app.WorldsStore directly.
type StartReclaimResult = app.StartReclaimResult

// AcquireHold acquires or refreshes a hold on worldID in its own transaction,
// following the canonical deadlock-free lock order (environment_worlds FIRST,
// environment_world_holds SECOND).
func (r *WorldsRepo) AcquireHold(ctx context.Context, worldID string, hold domain.Hold, now time.Time) (domain.World, error) {
	var got domain.World
	err := r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		w, err := r.AcquireHoldIn(tx, worldID, hold, now)
		if err != nil {
			return err
		}
		tx.OnCommit(func() { got = w })
		return nil
	})
	return got, err
}

// AcquireHoldIn acquires or refreshes hold inside tx without ever upgrading a
// FOR SHARE lock to UPDATE:
//
//	Statement 1: exclusive UPDATE environment_worlds ... RETURNING
//	Statement 2: conditional upsert into environment_world_holds guarding attempt_id
func (r *WorldsRepo) AcquireHoldIn(tx store.Tx, worldID string, hold domain.Hold, now time.Time) (domain.World, error) {
	return r.acquireHoldIn(tx, worldID, hold, nil, false, now)
}

// AcquireHoldReplacingDead behaves like AcquireHold and additionally replaces
// an existing process-bound hold whose holder is not in liveHolders.
func (r *WorldsRepo) AcquireHoldReplacingDead(ctx context.Context, worldID string, hold domain.Hold, liveHolders []string, now time.Time) (domain.World, error) {
	var got domain.World
	err := r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		w, err := r.AcquireHoldReplacingDeadIn(tx, worldID, hold, liveHolders, now)
		if err != nil {
			return err
		}
		tx.OnCommit(func() { got = w })
		return nil
	})
	return got, err
}

// AcquireHoldReplacingDeadIn behaves like AcquireHoldIn and additionally lets
// hold replace an existing process-bound hold whose holder is not in liveHolders
// (never overwriting a durable hold owned by a different attempt_id).
func (r *WorldsRepo) AcquireHoldReplacingDeadIn(tx store.Tx, worldID string, hold domain.Hold, liveHolders []string, now time.Time) (domain.World, error) {
	return r.acquireHoldIn(tx, worldID, hold, liveHolders, true, now)
}

func (r *WorldsRepo) acquireHoldIn(tx store.Tx, worldID string, hold domain.Hold, liveHolders []string, allowDeadReplace bool, now time.Time) (domain.World, error) {
	if hold.WorldID == "" {
		hold.WorldID = worldID
	}
	if hold.WorldID != worldID {
		return domain.World{}, fmt.Errorf("%w: hold world_id %q does not match %q", domain.ErrInvalidHold, hold.WorldID, worldID)
	}
	if err := hold.Validate(); err != nil {
		return domain.World{}, err
	}
	ts := now.UTC()
	if hold.CreatedAt.IsZero() {
		hold.CreatedAt = ts
	}
	q := query.Of(tx)

	// Statement 1: take the exclusive row lock on environment_worlds up front.
	// stopped_at is cleared only after provider.Ensure succeeds (via UpdateHandle)
	// so a failed wake never leaves a stopped container marked running.
	w, err := scanWorld(q.QueryRow(`UPDATE environment_worlds
SET last_active_at = CASE WHEN last_active_at < ? THEN ? ELSE last_active_at END,
	updated_at = ?
WHERE id = ? AND reclaimed_at IS NULL AND creating_by = '' AND stopping_by = '' AND reclaiming_by = ''
RETURNING `+worldCols,
		ts, ts, ts, worldID,
	))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			existing, getErr := r.GetIn(tx, worldID)
			if getErr != nil {
				return domain.World{}, getErr
			}
			if existing.Reclaimed() {
				return existing, domain.ErrWorldReclaimed
			}
			return existing, domain.ErrWorldBusy
		}
		return domain.World{}, fmt.Errorf("environment: acquire hold lock %s: %w", worldID, err)
	}

	// Statement 2: conditional upsert preventing a stale attempt_id from
	// overwriting an active newer attempt's hold.
	var (
		where string
		args  = []any{
			hold.WorldID, hold.HoldKey, string(hold.Kind), hold.PreventsSleep,
			hold.Holder, hold.AttemptID, hold.CreatedAt.UTC(),
		}
	)
	if !allowDeadReplace {
		where = `environment_world_holds.attempt_id = excluded.attempt_id`
	} else if len(liveHolders) == 0 {
		where = `environment_world_holds.attempt_id = excluded.attempt_id OR environment_world_holds.holder <> ''`
	} else {
		where = `environment_world_holds.attempt_id = excluded.attempt_id OR (environment_world_holds.holder <> '' AND environment_world_holds.holder NOT IN (` + placeholders(len(liveHolders)) + `))`
		for _, h := range liveHolders {
			args = append(args, h)
		}
	}

	res, err := q.Exec(`INSERT INTO environment_world_holds (
	world_id, hold_key, kind, prevents_sleep, holder, attempt_id, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (world_id, hold_key) DO UPDATE SET
	kind = excluded.kind,
	prevents_sleep = excluded.prevents_sleep,
	holder = excluded.holder,
	attempt_id = excluded.attempt_id,
	created_at = excluded.created_at
WHERE `+where, args...)
	if err != nil {
		return domain.World{}, fmt.Errorf("environment: acquire hold %s/%s: %w", worldID, hold.HoldKey, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return domain.World{}, fmt.Errorf("environment: acquire hold %s/%s: %w", worldID, hold.HoldKey, err)
	}
	if n == 0 {
		return w, fmt.Errorf("%w: hold %s owned by another attempt", domain.ErrWorldBusy, hold.HoldKey)
	}
	return w, nil
}

// ReleaseHold releases a hold in its own transaction using the exact same
// environment_worlds -> environment_world_holds lock order.
func (r *WorldsRepo) ReleaseHold(ctx context.Context, worldID, holdKey, attemptID string, now time.Time) (bool, error) {
	var released bool
	err := r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		ok, err := r.ReleaseHoldIn(tx, worldID, holdKey, attemptID, now)
		if err != nil {
			return err
		}
		tx.OnCommit(func() { released = ok })
		return nil
	})
	return released, err
}

// ReleaseHoldIn updates environment_worlds.last_active_at BEFORE deleting the
// matching (world_id, hold_key, attempt_id) row from environment_world_holds.
func (r *WorldsRepo) ReleaseHoldIn(tx store.Tx, worldID, holdKey, attemptID string, now time.Time) (bool, error) {
	q := query.Of(tx)
	ts := now.UTC()

	// Statement 1: canonical lock order (environment_worlds FIRST).
	if _, err := q.Exec(`UPDATE environment_worlds
SET last_active_at = CASE WHEN last_active_at < ? THEN ? ELSE last_active_at END,
	updated_at = ?
WHERE id = ?`,
		ts, ts, ts, worldID,
	); err != nil {
		return false, fmt.Errorf("environment: release hold touch %s: %w", worldID, err)
	}

	// Statement 2: delete only if attempt_id still matches.
	res, err := q.Exec(
		`DELETE FROM environment_world_holds WHERE world_id = ? AND hold_key = ? AND attempt_id = ?`,
		worldID, holdKey, attemptID,
	)
	if err != nil {
		return false, fmt.Errorf("environment: release hold %s/%s: %w", worldID, holdKey, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("environment: release hold %s/%s: %w", worldID, holdKey, err)
	}
	return n == 1, nil
}

// TryStartStop attempts to set stopping_by = holder on worldID if no
// prevents_sleep holds exist and (unless forceManual) the world is idle.
func (r *WorldsRepo) TryStartStop(ctx context.Context, worldID, holder string, cutoff time.Time, forceManual bool, now time.Time) (StartStopResult, error) {
	return r.TryStartStopExcluding(ctx, worldID, holder, "", cutoff, forceManual, now)
}

// TryStartStopExcluding behaves like TryStartStop while ignoring a specific
// hold key (used for self-run spec upgrades that exclude the caller's run hold).
func (r *WorldsRepo) TryStartStopExcluding(ctx context.Context, worldID, holder, excludeHoldKey string, cutoff time.Time, forceManual bool, now time.Time) (StartStopResult, error) {
	var out StartStopResult
	err := r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		res, err := r.TryStartStopExcludingIn(tx, worldID, holder, excludeHoldKey, cutoff, forceManual, now)
		if err != nil {
			return err
		}
		tx.OnCommit(func() { out = res })
		return nil
	})
	return out, err
}

// TryStartUpgradeFence acquires stopping_by = holder on either a running or
// already-stopped unfenced live world after checking prevents_sleep holds
// (excluding excludeHoldKey). AlreadyStopped indicates whether the world was
// already stopped before acquiring the fence.
func (r *WorldsRepo) TryStartUpgradeFence(ctx context.Context, worldID, holder, excludeHoldKey string, now time.Time) (StartStopResult, error) {
	var out StartStopResult
	err := r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		res, err := r.tryStartStopIn(tx, worldID, holder, excludeHoldKey, now, true, true, now)
		if err != nil {
			return err
		}
		tx.OnCommit(func() { out = res })
		return nil
	})
	return out, err
}

// TryStartStopIn runs the two-statement PG-safe stop fence protocol inside tx.
func (r *WorldsRepo) TryStartStopIn(tx store.Tx, worldID, holder string, cutoff time.Time, forceManual bool, now time.Time) (StartStopResult, error) {
	return r.TryStartStopExcludingIn(tx, worldID, holder, "", cutoff, forceManual, now)
}

// TryStartStopExcludingIn runs the two-statement stop fence protocol inside tx,
// excluding excludeHoldKey when non-empty.
//
//	Statement 1: SELECT ... FROM environment_worlds WHERE id = ? [FOR UPDATE]
//	Statement 2: separate fresh-snapshot SELECT kind FROM environment_world_holds
//	             WHERE world_id = ? AND prevents_sleep = true [AND hold_key <> ?]
//	Statement 3: UPDATE environment_worlds SET stopping_by = ?, stopping_at = ?
func (r *WorldsRepo) TryStartStopExcludingIn(tx store.Tx, worldID, holder, excludeHoldKey string, cutoff time.Time, forceManual bool, now time.Time) (StartStopResult, error) {
	return r.tryStartStopIn(tx, worldID, holder, excludeHoldKey, cutoff, forceManual, false, now)
}

func (r *WorldsRepo) tryStartStopIn(tx store.Tx, worldID, holder, excludeHoldKey string, cutoff time.Time, forceManual, allowStopped bool, now time.Time) (StartStopResult, error) {
	if holder == "" {
		return StartStopResult{}, fmt.Errorf("environment: TryStartStop requires non-empty holder")
	}
	q := query.Of(tx)

	// Statement 1: lock the world row FOR UPDATE on PG (SQLite holds BEGIN IMMEDIATE).
	w, err := scanWorld(q.QueryRow(
		`SELECT `+worldCols+` FROM environment_worlds WHERE id = ?`+query.Pick(r.engine, " FOR UPDATE", ""),
		worldID,
	))
	if err != nil {
		return StartStopResult{}, fmt.Errorf("environment: start stop lock %s: %w", worldID, err)
	}
	if w.Reclaimed() {
		return StartStopResult{World: w}, domain.ErrWorldReclaimed
	}
	wasStopped := w.Stopped()
	if wasStopped && !allowStopped {
		return StartStopResult{World: w, AlreadyStopped: true}, nil
	}
	if w.Fenced() {
		return StartStopResult{World: w, Busy: true}, nil
	}
	if !forceManual && !w.LastActiveAt.Before(cutoff.UTC()) {
		return StartStopResult{World: w}, nil
	}

	// Statement 2: separate SQL statement so PG READ COMMITTED takes a fresh
	// snapshot AFTER FOR UPDATE is acquired, seeing any hold committed right
	// before we won the row lock.
	holdSQL := `SELECT kind FROM environment_world_holds WHERE world_id = ? AND prevents_sleep = ?`
	holdArgs := []any{worldID, true}
	if excludeHoldKey != "" {
		holdSQL += ` AND hold_key <> ?`
		holdArgs = append(holdArgs, excludeHoldKey)
	}
	holdSQL += ` ORDER BY hold_key`
	rows, err := q.Query(holdSQL, holdArgs...)
	if err != nil {
		return StartStopResult{}, fmt.Errorf("environment: start stop check holds %s: %w", worldID, err)
	}
	defer rows.Close()
	var blocking []domain.HoldKind
	for rows.Next() {
		var kind string
		if err := rows.Scan(&kind); err != nil {
			return StartStopResult{}, fmt.Errorf("environment: start stop scan hold %s: %w", worldID, err)
		}
		blocking = append(blocking, domain.HoldKind(kind))
	}
	if err := rows.Err(); err != nil {
		return StartStopResult{}, fmt.Errorf("environment: start stop holds %s: %w", worldID, err)
	}
	if len(blocking) > 0 {
		return StartStopResult{World: w, Busy: true, BlockingHolds: blocking}, nil
	}

	// Statement 3: set stopping fence.
	ts := now.UTC().Truncate(time.Microsecond)
	if _, err := q.Exec(
		`UPDATE environment_worlds SET stopping_by = ?, stopping_at = ?, updated_at = ? WHERE id = ?`,
		holder, ts, ts, worldID,
	); err != nil {
		return StartStopResult{}, fmt.Errorf("environment: start stop fence %s: %w", worldID, err)
	}
	w.StoppingBy = holder
	w.StoppingAt = ts
	w.UpdatedAt = ts
	return StartStopResult{World: w, Started: true, AlreadyStopped: wasStopped}, nil
}

// TryStartReclaim attempts to set reclaiming_by = holder on an eligible
// non-persistent isolated world that has been stopped since before cutoff and
// carries zero holds of any kind (including monitor_clock).
func (r *WorldsRepo) TryStartReclaim(ctx context.Context, worldID, holder string, cutoff, now time.Time) (StartReclaimResult, error) {
	var out StartReclaimResult
	err := r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		res, err := r.TryStartReclaimIn(tx, worldID, holder, cutoff, now)
		if err != nil {
			return err
		}
		tx.OnCommit(func() { out = res })
		return nil
	})
	return out, err
}

// TryStartReclaimForDelete acquires reclaiming_by = holder on any live
// unfenced world with zero holds (of any kind) for manual Delete.
func (r *WorldsRepo) TryStartReclaimForDelete(ctx context.Context, worldID, holder string, now time.Time) (StartReclaimResult, error) {
	var out StartReclaimResult
	err := r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		res, err := r.tryStartReclaimIn(tx, worldID, holder, now, true, now)
		if err != nil {
			return err
		}
		tx.OnCommit(func() { out = res })
		return nil
	})
	return out, err
}

// TryStartReclaimIn runs the two-statement reclaim fence protocol inside tx.
func (r *WorldsRepo) TryStartReclaimIn(tx store.Tx, worldID, holder string, cutoff, now time.Time) (StartReclaimResult, error) {
	return r.tryStartReclaimIn(tx, worldID, holder, cutoff, false, now)
}

func (r *WorldsRepo) tryStartReclaimIn(tx store.Tx, worldID, holder string, cutoff time.Time, forceManual bool, now time.Time) (StartReclaimResult, error) {
	if holder == "" {
		return StartReclaimResult{}, fmt.Errorf("environment: TryStartReclaim requires non-empty holder")
	}
	q := query.Of(tx)

	// Statement 1: lock the world row FOR UPDATE on PG.
	w, err := scanWorld(q.QueryRow(
		`SELECT `+worldCols+` FROM environment_worlds WHERE id = ?`+query.Pick(r.engine, " FOR UPDATE", ""),
		worldID,
	))
	if err != nil {
		return StartReclaimResult{}, fmt.Errorf("environment: start reclaim lock %s: %w", worldID, err)
	}
	if w.Reclaimed() {
		return StartReclaimResult{World: w}, domain.ErrWorldReclaimed
	}
	if w.Fenced() {
		return StartReclaimResult{World: w, Busy: true}, nil
	}
	if !forceManual && (!w.CanAutoReclaim() || w.StoppedAt.IsZero() || !w.StoppedAt.Before(cutoff.UTC())) {
		return StartReclaimResult{World: w}, nil
	}

	// Statement 2: separate fresh-snapshot SQL checking ANY hold (including
	// monitor_clock where prevents_sleep = false).
	rows, err := q.Query(`SELECT kind FROM environment_world_holds WHERE world_id = ? ORDER BY hold_key`, worldID)
	if err != nil {
		return StartReclaimResult{}, fmt.Errorf("environment: start reclaim check holds %s: %w", worldID, err)
	}
	defer rows.Close()
	var blocking []domain.HoldKind
	for rows.Next() {
		var kind string
		if err := rows.Scan(&kind); err != nil {
			return StartReclaimResult{}, fmt.Errorf("environment: start reclaim scan hold %s: %w", worldID, err)
		}
		blocking = append(blocking, domain.HoldKind(kind))
	}
	if err := rows.Err(); err != nil {
		return StartReclaimResult{}, fmt.Errorf("environment: start reclaim holds %s: %w", worldID, err)
	}
	if len(blocking) > 0 {
		return StartReclaimResult{World: w, HasHolds: true, BlockingHolds: blocking}, nil
	}

	// Statement 3: set reclaiming fence.
	ts := now.UTC().Truncate(time.Microsecond)
	if _, err := q.Exec(
		`UPDATE environment_worlds SET reclaiming_by = ?, reclaiming_at = ?, updated_at = ? WHERE id = ?`,
		holder, ts, ts, worldID,
	); err != nil {
		return StartReclaimResult{}, fmt.Errorf("environment: start reclaim fence %s: %w", worldID, err)
	}
	w.ReclaimingBy = holder
	w.ReclaimingAt = ts
	w.UpdatedAt = ts
	return StartReclaimResult{World: w, Started: true}, nil
}

// ListProcessHolds returns all non-durable (holder <> ”) holds so callers can
// check liveness against process leases and conditionally delete dead holds
// without racing newly started processes.
func (r *WorldsRepo) ListProcessHolds(ctx context.Context) ([]domain.Hold, error) {
	var out []domain.Hold
	err := r.db.Read(ctx, func(_ context.Context, h store.Snapshot) error {
		rows, err := query.Of(h).Query(
			`SELECT world_id, hold_key, kind, prevents_sleep, holder, attempt_id, created_at FROM environment_world_holds WHERE holder <> '' ORDER BY world_id, hold_key`,
		)
		if err != nil {
			return fmt.Errorf("environment: list process holds: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var (
				hold domain.Hold
				kind string
			)
			if err := rows.Scan(&hold.WorldID, &hold.HoldKey, &kind, &hold.PreventsSleep, &hold.Holder, &hold.AttemptID, &hold.CreatedAt); err != nil {
				return fmt.Errorf("environment: scan process hold: %w", err)
			}
			hold.Kind = domain.HoldKind(kind)
			hold.CreatedAt = hold.CreatedAt.UTC()
			out = append(out, hold)
		}
		return rows.Err()
	})
	return out, err
}

// DeleteExactProcessHold deletes one specific process-bound hold only if its
// (world_id, hold_key, holder, attempt_id) still matches (never deleting
// durable holder=” holds or a newer holder's replacement).
func (r *WorldsRepo) DeleteExactProcessHold(ctx context.Context, worldID, holdKey, holder, attemptID string) (bool, error) {
	if holder == "" {
		return false, nil
	}
	var deleted bool
	err := r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		res, err := query.Of(tx).Exec(
			`DELETE FROM environment_world_holds WHERE world_id = ? AND hold_key = ? AND holder = ? AND attempt_id = ? AND holder <> ''`,
			worldID, holdKey, holder, attemptID,
		)
		if err != nil {
			return fmt.Errorf("environment: delete dead process hold %s/%s: %w", worldID, holdKey, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("environment: delete dead process hold %s/%s: %w", worldID, holdKey, err)
		}
		tx.OnCommit(func() { deleted = n == 1 })
		return nil
	})
	return deleted, err
}

// PruneDeadHolds removes process-bound holds whose holder is no longer in
// liveHolders. Durable holds (holder = ”) are NEVER deleted.
func (r *WorldsRepo) PruneDeadHolds(ctx context.Context, liveHolders []string) (int64, error) {
	var deleted int64
	err := r.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		n, err := r.PruneDeadHoldsIn(tx, liveHolders)
		if err != nil {
			return err
		}
		tx.OnCommit(func() { deleted = n })
		return nil
	})
	return deleted, err
}

// PruneDeadHoldsIn deletes dead process-bound holds inside tx while strictly
// preserving all durable (holder = ”) holds.
func (r *WorldsRepo) PruneDeadHoldsIn(tx store.Tx, liveHolders []string) (int64, error) {
	var (
		sql  string
		args []any
	)
	if len(liveHolders) == 0 {
		sql = `DELETE FROM environment_world_holds WHERE holder <> ''`
	} else {
		sql = `DELETE FROM environment_world_holds WHERE holder <> '' AND holder NOT IN (` + placeholders(len(liveHolders)) + `)`
		args = make([]any, 0, len(liveHolders))
		for _, h := range liveHolders {
			args = append(args, h)
		}
	}
	res, err := query.Of(tx).Exec(sql, args...)
	if err != nil {
		return 0, fmt.Errorf("environment: prune dead holds: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("environment: prune dead holds: %w", err)
	}
	return n, nil
}

// ListHolds returns all active holds on worldID ordered by hold_key.
func (r *WorldsRepo) ListHolds(ctx context.Context, worldID string) ([]domain.Hold, error) {
	var out []domain.Hold
	err := r.db.Read(ctx, func(_ context.Context, h store.Snapshot) error {
		var err error
		out, err = r.ListHoldsIn(h, worldID)
		return err
	})
	return out, err
}

// ListHoldsIn returns all active holds on worldID from snapshot h.
func (r *WorldsRepo) ListHoldsIn(h store.Snapshot, worldID string) ([]domain.Hold, error) {
	rows, err := query.Of(h).Query(
		`SELECT world_id, hold_key, kind, prevents_sleep, holder, attempt_id, created_at FROM environment_world_holds WHERE world_id = ? ORDER BY hold_key`,
		worldID,
	)
	if err != nil {
		return nil, fmt.Errorf("environment: list holds %s: %w", worldID, err)
	}
	defer rows.Close()
	var out []domain.Hold
	for rows.Next() {
		var (
			hold domain.Hold
			kind string
		)
		if err := rows.Scan(&hold.WorldID, &hold.HoldKey, &kind, &hold.PreventsSleep, &hold.Holder, &hold.AttemptID, &hold.CreatedAt); err != nil {
			return nil, fmt.Errorf("environment: scan hold %s: %w", worldID, err)
		}
		hold.Kind = domain.HoldKind(kind)
		hold.CreatedAt = hold.CreatedAt.UTC()
		out = append(out, hold)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("environment: list holds %s: %w", worldID, err)
	}
	return out, nil
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return "?" + strings.Repeat(", ?", n-1)
}
