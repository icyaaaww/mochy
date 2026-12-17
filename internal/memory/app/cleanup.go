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

// Refresh is the single durable work handler (KindRefresh) that refreshes
// card-only summaries under reset_epoch fencing after foreground card writes,
// maintenance completion, migration, missing-summary detection, or stale-slot
// release. If any summary carries an unhanded owner edit, Refresh leaves it
// untouched and schedules KindMaintain so the edit is absorbed on the next pass.
func (s *Service) Refresh(ctx context.Context, in workapp.AttemptInput) workdomain.Outcome {
	t, err := ParseTask(in.Payload)
	if err != nil {
		return invalidOutcome
	}
	if err := s.verifyEpoch(ctx, t.Owner, t.ScopeID, t.Epoch); errors.Is(err, domain.ErrEpochMismatch) {
		return succeededOutcome
	} else if err != nil {
		return s.failed(ctx, err)
	}
	if err := s.settleGlobalDir(ctx, t.Owner, t.ScopeID, t.Epoch); errors.Is(err, domain.ErrEpochMismatch) {
		return succeededOutcome
	} else if err != nil {
		return s.failed(ctx, err)
	}
	if err := s.ensureLegacyMigrated(ctx, t.Owner, t.ScopeID, t.Epoch); errors.Is(err, domain.ErrEpochMismatch) {
		return succeededOutcome
	} else if err != nil {
		return s.failed(ctx, err)
	}
	skippedOwnerEdit, anchoredGS, listed, obs, err := s.refreshSummaries(ctx, t.Owner, t.ScopeID, t.Epoch)
	if errors.Is(err, domain.ErrEpochMismatch) {
		return succeededOutcome
	}
	if err != nil {
		return s.failed(ctx, err)
	}
	if skippedOwnerEdit {
		now := s.d.Clock.Now()
		if err := s.inEpoch(ctx, t.Owner, t.ScopeID, t.Epoch, func(ctx context.Context, tx store.Tx, _ Repos) error {
			return s.scheduleMaintainTx(ctx, tx, t.Owner, t.ScopeID, t.Epoch, now)
		}); err != nil {
			return s.failed(ctx, err)
		}
	}
	if s.d.Admission != nil {
		if err := s.syncGardenScheduleAfterRefresh(ctx, t.Owner, t.ScopeID, t.Epoch, anchoredGS, listed, obs); errors.Is(err, domain.ErrEpochMismatch) {
			return succeededOutcome
		} else if err != nil {
			return s.failed(ctx, err)
		}
	}
	return succeededOutcome
}

// Cleanup deletes the ephemeral hidden maintenance branch after a librarian
// run completes, settles any legacy global directory layout, and hands off
// successful legacy tasks. New tasks already scheduled the durable refresh
// in the same transaction as cleanup, even if another worker finished it.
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
	if err := s.verifyEpoch(ctx, t.Owner, t.ScopeID, t.Epoch); errors.Is(err, domain.ErrEpochMismatch) {
		return succeededOutcome
	} else if err != nil {
		return s.failed(ctx, err)
	}
	if err := s.settleGlobalDir(ctx, t.Owner, t.ScopeID, t.Epoch); errors.Is(err, domain.ErrEpochMismatch) {
		return succeededOutcome
	} else if err != nil {
		return s.failed(ctx, err)
	}
	if t.Succeeded && !t.RefreshScheduled && s.d.Work != nil {
		now := s.d.Clock.Now()
		if err := s.inEpoch(ctx, t.Owner, t.ScopeID, t.Epoch, func(ctx context.Context, tx store.Tx, _ Repos) error {
			return s.scheduleRefreshTx(ctx, tx, t.Owner, t.ScopeID, t.Epoch, now)
		}); err != nil {
			return s.failed(ctx, err)
		}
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
	if err := s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		repos := s.d.Bind(tx)
		if err := repos.V2.LockScope(t.Owner, t.ScopeID); err != nil {
			return err
		}
		st, _, err := repos.V2.GetState(t.Owner, t.ScopeID)
		if err != nil {
			return err
		}
		var minDue *time.Time
		if t.Branch != "" {
			if err := s.ensureCursorIn(ctx, tx, repos, t.Owner, t.ScopeID, t.Branch); err != nil {
				return err
			}
			if th, ok, err := repos.State.Thread(t.Owner, t.Branch); err != nil {
				return err
			} else if ok && legacyClosed(th) {
				minDue, err = repos.V2.MarkCursorClosed(t.Owner, t.ScopeID, t.Branch)
				if err != nil {
					return err
				}
			} else {
				minDue, err = repos.V2.ScheduleBranchDue(t.Owner, t.ScopeID, t.Branch, now)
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
	return succeededOutcome
}
