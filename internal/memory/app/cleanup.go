package app

import (
	"context"
	"errors"
	"time"

	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// Cleanup deletes the ephemeral hidden maintenance branch after a librarian
// run completes, refreshes summaries/vectors on success, and prunes old read
// dedup entries.
func (s *Service) Cleanup(ctx context.Context, in workapp.AttemptInput) workdomain.Outcome {
	t, err := ParseTask(in.Payload)
	if err != nil {
		return invalidOutcome
	}
	if t.Branch != "" && s.d.DeleteBranch != nil {
		if _, err := s.d.DeleteBranch.Do(ctx, t.Owner, t.Branch); err != nil && !isGone(err) {
			return s.failed(ctx, err)
		}
	}
	if err := s.settleGlobalDir(ctx, t.Owner, t.ScopeID, t.Epoch); err != nil && !errors.Is(err, domain.ErrEpochMismatch) {
		return s.failed(ctx, err)
	}
	if t.Retract != "" {
		if err := s.RetractBranch(ctx, t.Owner, t.ScopeID, t.Retract, t.Epoch); err != nil && !errors.Is(err, domain.ErrEpochMismatch) {
			return s.failed(ctx, err)
		}
	}
	if t.Succeeded {
		if err := s.RefreshSummaries(ctx, t.Owner, t.ScopeID, t.Epoch); err != nil && !errors.Is(err, domain.ErrEpochMismatch) {
			s.d.Log.WarnContext(ctx, "memory: post-maintenance summary refresh", "owner", t.Owner, "err", err)
		}
		if err := s.SyncVectors(ctx, t.Owner, t.ScopeID); err != nil {
			s.d.Log.WarnContext(ctx, "memory: post-maintenance vector sync", "owner", t.Owner, "err", err)
		}
	}
	cutoff := s.d.Clock.Now().Add(-30 * 24 * time.Hour)
	if err := s.tx.do(ctx, func(r Repos) error {
		_, err := r.V2.PruneReadDedup(t.Owner, t.ScopeID, cutoff)
		return err
	}); err != nil {
		s.d.Log.WarnContext(ctx, "memory: prune read dedup", "owner", t.Owner, "err", err)
	}
	return succeededOutcome
}

// DrainLegacy hands off any queued legacy v1 work items (memory.generate,
// memory.stage1, memory.consolidate) into v2 memory_cursors + KindMaintain
// before completing them cleanly (zero lost backlog on upgrade).
func (s *Service) DrainLegacy(ctx context.Context, in workapp.AttemptInput) workdomain.Outcome {
	t, err := ParseTask(in.Payload)
	if err != nil {
		return invalidOutcome
	}
	now := s.d.Clock.Now()
	// A queued generate item still owes the check of its run's sources the
	// previous release made before learning from it.
	tainted := false
	if t.Branch != "" && t.Run != "" && s.cfg.DisableOnExternalContext {
		nodes, err := s.readRunNodes(ctx, t.Owner, t.Branch, t.Run)
		if err != nil && !isGone(err) {
			return s.failed(ctx, err)
		}
		tainted = hasExternalSources(nodes)
	}
	var epoch int64
	if err := s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		epoch = 0
		repos := s.d.Bind(tx)
		if err := repos.V2.LockScope(t.Owner, t.ScopeID); err != nil {
			return err
		}
		st, _, err := repos.V2.GetState(t.Owner, t.ScopeID)
		if err != nil {
			return err
		}
		epoch = st.ResetEpoch
		var minDue *time.Time
		if t.Branch != "" {
			if err := s.ensureCursorIn(ctx, tx, repos, t.Owner, t.ScopeID, t.Branch); err != nil {
				return err
			}
			if tainted {
				if err := repos.State.Pollute(t.Owner, t.Branch); err != nil {
					return err
				}
			}
			if th, ok, err := repos.State.Thread(t.Owner, t.Branch); err != nil {
				return err
			} else if tainted || ok && legacyGated(th) {
				minDue, err = repos.V2.MarkCursorTainted(t.Owner, t.ScopeID, t.Branch)
				if err != nil {
					return err
				}
			} else {
				minDue, err = repos.V2.ScheduleBranchDue(t.Owner, t.ScopeID, t.Branch, now, t.Model)
				if err != nil {
					return err
				}
			}
		} else {
			minDue = &now
		}
		if minDue != nil {
			return s.scheduleMaintainTx(ctx, tx, t.Owner, t.ScopeID, st.ResetEpoch, *minDue)
		}
		return nil
	}); err != nil {
		return s.failed(ctx, err)
	}
	if tainted {
		if err := s.RetractBranch(ctx, t.Owner, t.ScopeID, t.Branch, epoch); err != nil && !errors.Is(err, domain.ErrEpochMismatch) {
			return s.failed(ctx, err)
		}
	}
	return succeededOutcome
}
