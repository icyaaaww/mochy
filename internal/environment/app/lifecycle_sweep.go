package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/store"
)

// settleFence waits for a live fence holder or deterministically recovers a
// dead holder's fence. Own creating_by (when ownCreating == true) is left
// intact for finishCreation.
func (l *Lifecycle) settleFence(ctx context.Context, row domain.World, ownCreating bool) (domain.World, error) {
	holder := l.holderID()
	deadline := l.clock.Now().Add(fenceWaitLimit)
	for {
		switch {
		case !row.Fenced():
			return row, nil
		case ownCreating && row.CreatingBy == holder && row.StoppingBy == "" && row.ReclaimingBy == "":
			return row, nil
		}

		fenceHolder := row.CreatingBy
		if row.StoppingBy != "" {
			fenceHolder = row.StoppingBy
		} else if row.ReclaimingBy != "" {
			fenceHolder = row.ReclaimingBy
		}

		live, err := l.isHolderLive(ctx, fenceHolder)
		if err != nil {
			return domain.World{}, err
		}
		if live {
			if !l.clock.Now().Before(deadline) {
				return domain.World{}, domain.ErrWorldBusy
			}
			if err := l.waitWorldHint(ctx, row.ID); err != nil {
				return domain.World{}, err
			}
			row, err = l.worlds.Get(ctx, row.ID)
			if err != nil {
				return domain.World{}, err
			}
			continue
		}

		// Dead holder: recover deterministically without wall-clock guessing.
		if err := l.recoverDeadFence(ctx, row); err != nil {
			return domain.World{}, err
		}
		row, err = l.worlds.Get(ctx, row.ID)
		if err != nil {
			return domain.World{}, err
		}
	}
}

func (l *Lifecycle) waitWorldHint(ctx context.Context, worldID string) error {
	var ch <-chan store.Hint
	if l.db != nil && l.db.Hints() != nil {
		subCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		ch = l.db.Hints().Subscribe(subCtx, WorldHintTopic(worldID))
	}
	t := l.clock.NewTimer(fenceWaitPoll)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-ch:
		return nil
	case <-t.C():
		return nil
	}
}

// recoverDeadFence reconciles a fence whose owning process is dead.
func (l *Lifecycle) recoverDeadFence(ctx context.Context, row domain.World) error {
	switch {
	case row.CreatingBy != "":
		return l.recoverDeadCreating(ctx, row)
	case row.StoppingBy != "":
		return l.recoverDeadStopping(ctx, row)
	case row.ReclaimingBy != "":
		return l.recoverDeadReclaiming(ctx, row)
	}
	return nil
}

// recoverDeadCreating claims the dead creating_by fence via CAS takeover
// BEFORE inspecting or destroying any container, then checks for the .ready
// marker written after machine-id and helper install.
func (l *Lifecycle) recoverDeadCreating(ctx context.Context, row domain.World) error {
	myHolder := l.holderID()
	won, err := l.worlds.TakeoverFence(ctx, row.ID, "creating", row.CreatingBy, myHolder, l.clock.Now())
	if err != nil || !won {
		return err
	}
	row, err = l.worlds.Get(ctx, row.ID)
	if err != nil {
		return err
	}
	ref := execenv.Ref{Provider: l.plan.Provider, Handle: row.Handle}
	if ref.Handle == "" {
		ref.Handle = row.ContainerName
	}
	var (
		ready  bool
		handle string
	)
	if ref.Handle != "" && l.inv != nil {
		if desc, err := l.inv.Describe(ctx, ref); err == nil {
			handle = desc.Ref.Handle
			if w, openErr := l.provider.Open(ctx, desc.Ref); openErr == nil {
				if tgt, rErr := w.FS().Resolve(ctx, readyMarkerPath); rErr == nil {
					if _, sErr := w.FS().Stat(ctx, tgt); sErr == nil {
						ready = true
					}
				}
			}
			if !ready {
				if dErr := l.provider.Destroy(ctx, desc.Ref); dErr != nil && !errors.Is(dErr, execenv.ErrNotFound) {
					return dErr
				}
				handle = ""
			}
		} else if !errors.Is(err, execenv.ErrNotFound) {
			return err
		}
	}
	now := l.clock.Now()
	return l.inTxPublishWorld(ctx, row.ID, func(tx store.Tx) error {
		return l.worlds.ClearCreatingIn(tx, row.ID, myHolder, handle, row.ContainerName, row.DaemonID, now)
	})
}

// recoverDeadStopping claims the dead stopping_by fence via CAS takeover
// BEFORE touching any container, then handles recovery deterministically:
//   - Persistent volume worlds (volume_name != ”): destroy oldHandle (keeping
//     the named volume) and rotate container_name so any zombie Stop(oldHandle)
//     hits ErrNotFound and can never kill the recreated container.
//   - Non-volume worlds (volume_name == ”): re-issue idempotent Stop and keep
//     stopping_by locked until Describe confirms the container is no longer running.
func (l *Lifecycle) recoverDeadStopping(ctx context.Context, row domain.World) error {
	myHolder := l.holderID()
	won, err := l.worlds.TakeoverFence(ctx, row.ID, "stopping", row.StoppingBy, myHolder, l.clock.Now())
	if err != nil || !won {
		return err
	}
	row, err = l.worlds.Get(ctx, row.ID)
	if err != nil {
		return err
	}
	now := l.clock.Now()
	ref := execenv.Ref{Provider: l.plan.Provider, Handle: row.Handle}

	if row.VolumeName != "" {
		if ref.Handle != "" {
			if err := l.provider.Destroy(ctx, ref); err != nil && !errors.Is(err, execenv.ErrNotFound) {
				return err
			}
		}
		freshName := opaqueContainerName()
		return l.inTxPublishWorld(ctx, row.ID, func(tx store.Tx) error {
			if err := l.worlds.UpdateHandleIn(tx, row.ID, "", freshName, row.DaemonID, now); err != nil {
				return err
			}
			return l.worlds.MarkStoppedIn(tx, row.ID, myHolder, now)
		})
	}

	// Non-volume world: re-issue idempotent Stop and confirm not running.
	if ref.Handle != "" {
		if l.suspender != nil {
			if err := l.suspender.Stop(ctx, ref, l.stopGrace); err != nil && !errors.Is(err, execenv.ErrNotFound) {
				return err
			}
		}
		if l.inv != nil {
			desc, err := l.inv.Describe(ctx, ref)
			if err != nil && !errors.Is(err, execenv.ErrNotFound) {
				return err
			}
			if err == nil && desc.State == "running" {
				return domain.ErrWorldBusy
			}
		}
	}
	return l.inTxPublishWorld(ctx, row.ID, func(tx store.Tx) error {
		return l.worlds.MarkStoppedIn(tx, row.ID, myHolder, now)
	})
}

func (l *Lifecycle) recoverDeadReclaiming(ctx context.Context, row domain.World) error {
	myHolder := l.holderID()
	won, err := l.worlds.TakeoverFence(ctx, row.ID, "reclaiming", row.ReclaimingBy, myHolder, l.clock.Now())
	if err != nil || !won {
		return err
	}
	row, err = l.worlds.Get(ctx, row.ID)
	if err != nil {
		return err
	}
	ref := execenv.Ref{Provider: l.plan.Provider, Handle: row.Handle}
	if ref.Handle != "" {
		if err := l.provider.Destroy(ctx, ref); err != nil && !errors.Is(err, execenv.ErrNotFound) {
			return err
		}
		if l.inv != nil {
			if _, err := l.inv.Describe(ctx, ref); err == nil {
				return domain.ErrWorldBusy
			} else if !errors.Is(err, execenv.ErrNotFound) {
				return err
			}
		}
	}
	if row.VolumeName != "" && l.volCleaner != nil {
		if err := l.volCleaner.DeleteVolume(ctx, row.VolumeName); err != nil {
			return err
		}
	}
	now := l.clock.Now()
	return l.inTxPublishWorld(ctx, row.ID, func(tx store.Tx) error {
		if l.previews != nil {
			if _, err := l.previews.RevokeByWorldIn(tx, row.ID, now); err != nil {
				return err
			}
		}
		return l.worlds.MarkReclaimedIn(tx, row.ID, myHolder, now)
	})
}

// SweepStep executes one full periodic sweep cycle (called by environment/worker):
//  1. Prune dead process holds (durable holder == ” holds are untouched).
//  2. Reconcile stuck dead-holder fences (creating_by / stopping_by / reclaiming_by).
//  3. Hibernate idle running worlds.
//  4. Reclaim expired stopped non-persistent isolated worlds with zero holds.
//  5. Purge expired preview tickets and old revoked/expired previews.
func (l *Lifecycle) SweepStep(ctx context.Context) error {
	// 1. Prune dead process holds conditionally (list process holds first, then
	// check liveness and delete only matching (world_id, hold_key, holder,
	// attempt_id) so a newly started process is never raced).
	procHolds, err := l.worlds.ListProcessHolds(ctx)
	if err != nil {
		return fmt.Errorf("environment: sweep list process holds: %w", err)
	}
	if len(procHolds) > 0 {
		live, err := l.liveHolders(ctx)
		if err != nil {
			return fmt.Errorf("environment: sweep live holders: %w", err)
		}
		liveSet := make(map[string]struct{}, len(live))
		for _, h := range live {
			liveSet[h] = struct{}{}
		}
		for _, h := range procHolds {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if _, ok := liveSet[h.Holder]; ok {
				continue
			}
			if _, err := l.worlds.DeleteExactProcessHold(ctx, h.WorldID, h.HoldKey, h.Holder, h.AttemptID); err != nil {
				l.log.WarnContext(ctx, "environment: sweep delete dead hold failed",
					"world_id", h.WorldID, "hold_key", h.HoldKey, "holder", h.Holder, "err", err)
			}
		}
	}

	fenced, err := l.worlds.ListFenced(ctx, 100)
	if err != nil {
		return fmt.Errorf("environment: sweep list fenced: %w", err)
	}
	for _, w := range fenced {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		fh := w.CreatingBy
		if w.StoppingBy != "" {
			fh = w.StoppingBy
		} else if w.ReclaimingBy != "" {
			fh = w.ReclaimingBy
		}
		isLive, err := l.isHolderLive(ctx, fh)
		if err != nil {
			l.log.WarnContext(ctx, "environment: sweep check fence holder", "world_id", w.ID, "err", err)
			continue
		}
		if !isLive {
			if err := l.recoverDeadFence(ctx, w); err != nil {
				l.log.WarnContext(ctx, "environment: sweep recover dead fence", "world_id", w.ID, "err", err)
			}
		}
	}

	now := l.clock.Now()
	minIdle := min(l.idleSleep, l.isoIdleSleep)
	active, err := l.worlds.ListActiveForSweep(ctx, now.Add(-minIdle), 100)
	if err != nil {
		return fmt.Errorf("environment: sweep list active: %w", err)
	}
	for _, w := range active {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		cutoff := now.Add(-l.IdleSleepAfter(w))
		if !w.LastActiveAt.Before(cutoff) {
			continue
		}
		if _, err := l.stopWorld(ctx, w.ID, cutoff, false); err != nil && !errors.Is(err, domain.ErrWorldBusy) {
			l.log.WarnContext(ctx, "environment: sweep idle stop failed", "world_id", w.ID, "err", err)
		}
	}

	reclaimCutoff := now.Add(-l.isoReclaimAfter)
	reclaims, err := l.worlds.ListReclaimCandidates(ctx, reclaimCutoff, 100)
	if err != nil {
		return fmt.Errorf("environment: sweep list reclaim: %w", err)
	}
	for _, w := range reclaims {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := l.reclaimWorld(ctx, w.ID, reclaimCutoff, false); err != nil {
			l.log.WarnContext(ctx, "environment: sweep reclaim failed", "world_id", w.ID, "err", err)
		}
	}

	if l.previews != nil {
		if _, err := l.previews.PurgeExpired(ctx, now, 500); err != nil {
			l.log.WarnContext(ctx, "environment: sweep purge previews failed", "err", err)
		}
	}
	return nil
}
