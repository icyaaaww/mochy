package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"time"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/run/domain"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// DefaultFgWindow is how long a delegation stays in the foreground when the
// deployment sets no window.
const DefaultFgWindow = 2 * time.Minute

// SelectionSource identifies where a branch's effective RunSelection came from.
const (
	SelectionFromBranch = "branch"
	SelectionFromRun    = "run"
	SelectionFromLegacy = "legacy"
)

// Agents freezes the agent a selection chooses; agent's ResolveRunConfig
// satisfies it.
type Agents interface {
	ForRun(ctx context.Context, owner kernel.OwnerID, sel agentapp.RunSelection) (agentapp.RunConfig, error)
}

// BranchSelectionView is the branch's effective selection as read by
// GET /branches/{id}/agent-selection and branchSelection resolution.
// Version is always the stored branch row's CAS version (0 when no row exists).
type BranchSelectionView struct {
	Selection *agentapp.RunSelection
	Version   int64
	From      string
}

// Configs is the ConfigResolver of admission: an explicit selection freezes
// the agent it chooses; none (continue, wake, compact) resolves the newer of
// the branch's stored selection and its last run's recorded selection against
// live presets, falling back to last.Config on legacy snapshots or when the
// referenced preset/model is no longer available (revised M20). FgWindow, when
// zero, is DefaultFgWindow.
type Configs struct {
	Agents     Agents
	Selections *agentapp.BranchSelectionService
	Runs       interface {
		Last(ctx context.Context, b kernel.BranchID) (*domain.Record, error)
	}
	FgWindow time.Duration
	Log      *slog.Logger
}

func (c Configs) Resolve(ctx context.Context, o kernel.OwnerID, b kernel.BranchID, sel *AgentSelection) (domain.ConfigSnapshot, error) {
	if sel == nil {
		last, err := c.Runs.Last(ctx, b)
		if err != nil {
			return domain.ConfigSnapshot{}, err
		}
		// While a run is active on the branch, a selection-less request reuses
		// its frozen config directly so admission checks match the running
		// attempt without re-reading the catalog.
		if last != nil && !last.Ended() {
			return last.Config, nil
		}
		return c.ResolveWithLast(ctx, o, b, last)
	}
	return c.freeze(ctx, o, *sel)
}

// ResolveWithLast resolves a selection-less run (wake, continue, compact)
// reusing last without re-reading Runs.Last.
func (c Configs) ResolveWithLast(ctx context.Context, o kernel.OwnerID, b kernel.BranchID, last *domain.Record) (domain.ConfigSnapshot, error) {
	view, err := c.EffectiveSelection(ctx, o, b, last)
	if err != nil {
		return domain.ConfigSnapshot{}, err
	}
	if view.Selection == nil {
		if last == nil {
			return domain.ConfigSnapshot{}, fmt.Errorf("%w: branch %s has no run to reuse", agentdomain.ErrInvalidSpec, b)
		}
		return last.Config, nil
	}
	cfg, err := c.freeze(ctx, o, *view.Selection)
	if err != nil {
		if last != nil && isSelectionFallbackErr(ctx, err) {
			c.logger().WarnContext(ctx, "run: re-resolve branch selection failed; falling back to last run config",
				"branch", b, "from", view.From, "err", err)
			return last.Config, nil
		}
		return domain.ConfigSnapshot{}, err
	}
	return cfg, nil
}

// EffectiveSelection picks the newer of the branch's stored selection row and
// last's recorded selection. Version always reflects the stored branch row's
// CAS version (0 when absent) so the caller can issue a valid next PUT.
func (c Configs) EffectiveSelection(ctx context.Context, o kernel.OwnerID, b kernel.BranchID, last *domain.Record) (BranchSelectionView, error) {
	var row *agentapp.BranchSelection
	if c.Selections != nil {
		var err error
		if row, err = c.Selections.Get(ctx, o, b); err != nil {
			return BranchSelectionView{}, err
		}
	}
	var lastSel *agentapp.RunSelection
	if last != nil && len(last.Config.Body) > 0 {
		sel, err := agentapp.DecodeRunSelection(last.Config.Body)
		if err != nil {
			c.logger().WarnContext(ctx, "run: decode last run selection failed; treating as legacy",
				"branch", b, "run", last.ID, "err", err)
		} else {
			lastSel = sel
		}
	}
	var version int64
	if row != nil {
		version = row.Version
	}
	switch {
	case row != nil && lastSel != nil:
		if !row.UpdatedAt.Before(last.AdmittedAt) {
			cp := row.Selection.Clone()
			return BranchSelectionView{Selection: &cp, Version: version, From: SelectionFromBranch}, nil
		}
		return BranchSelectionView{Selection: lastSel, Version: version, From: SelectionFromRun}, nil
	case row != nil:
		cp := row.Selection.Clone()
		return BranchSelectionView{Selection: &cp, Version: version, From: SelectionFromBranch}, nil
	case lastSel != nil:
		return BranchSelectionView{Selection: lastSel, Version: version, From: SelectionFromRun}, nil
	default:
		return BranchSelectionView{Version: version, From: SelectionFromLegacy}, nil
	}
}

// GetSelection reads the branch's effective selection view for
// GET /branches/{id}/agent-selection.
func (c Configs) GetSelection(ctx context.Context, o kernel.OwnerID, b kernel.BranchID) (BranchSelectionView, error) {
	last, err := c.Runs.Last(ctx, b)
	if err != nil {
		return BranchSelectionView{}, err
	}
	return c.EffectiveSelection(ctx, o, b, last)
}

// PutSelection validates and saves the branch's declarative selection under
// version CAS.
func (c Configs) PutSelection(ctx context.Context, o kernel.OwnerID, b kernel.BranchID, sel AgentSelection, expectedVersion int64) (agentapp.BranchSelection, error) {
	if c.Selections == nil {
		return agentapp.BranchSelection{}, fmt.Errorf("%w: branch selection store is unavailable", agentdomain.ErrInvalidSpec)
	}
	return c.Selections.Put(ctx, o, b, sel, expectedVersion)
}

func (c Configs) freeze(ctx context.Context, o kernel.OwnerID, sel AgentSelection) (domain.ConfigSnapshot, error) {
	rc, err := c.Agents.ForRun(ctx, o, sel)
	if err != nil {
		return domain.ConfigSnapshot{}, err
	}
	hash := sha256.Sum256(rc.Body)
	fg := c.FgWindow
	if fg == 0 {
		fg = DefaultFgWindow
	}
	return domain.ConfigSnapshot{Body: rc.Body, Hash: hash[:], Mode: rc.Mode, FgWindow: fg}, nil
}

func (c Configs) logger() *slog.Logger {
	if c.Log != nil {
		return c.Log
	}
	return slog.Default()
}

// isSelectionFallbackErr reports errors caused by a deleted preset, removed
// model, revoked skill or unknown tool group during re-resolution, where
// wake/continue/compact should fall back to last.Config instead of failing.
func isSelectionFallbackErr(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	return errors.Is(err, agentdomain.ErrPresetNotFound) ||
		errors.Is(err, agentdomain.ErrDraftNotFound) ||
		errors.Is(err, agentdomain.ErrInvalidSpec) ||
		errors.Is(err, agentdomain.ErrModeConflict) ||
		errors.Is(err, agentdomain.ErrModelRequired) ||
		errors.Is(err, agentdomain.ErrUnknownSkill) ||
		errors.Is(err, modelapp.ErrNotFound) ||
		errors.Is(err, toolsdomain.ErrUnknownToolGroup)
}
