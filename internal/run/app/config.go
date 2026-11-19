package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/domain"
)

// DefaultFgWindow is how long a delegation stays in the foreground when the
// deployment sets no window.
const DefaultFgWindow = 2 * time.Minute

// Agents freezes the agent a selection chooses; agent's ResolveRunConfig
// satisfies it.
type Agents interface {
	ForRun(ctx context.Context, owner kernel.OwnerID, sel agentapp.RunSelection) (agentapp.RunConfig, error)
}

// Configs is the ConfigResolver of admission: a selection freezes the
// agent it chooses; none (continue, wake) keeps the branch's last run's
// config (decision M20). FgWindow, when zero, is DefaultFgWindow.
type Configs struct {
	Agents Agents
	Runs   interface {
		Last(ctx context.Context, b kernel.BranchID) (*domain.Record, error)
	}
	FgWindow time.Duration
}

func (c Configs) Resolve(ctx context.Context, o kernel.OwnerID, b kernel.BranchID, sel *AgentSelection) (domain.ConfigSnapshot, error) {
	if sel == nil {
		last, err := c.Runs.Last(ctx, b)
		if err != nil {
			return domain.ConfigSnapshot{}, err
		}
		if last == nil {
			return domain.ConfigSnapshot{}, fmt.Errorf("%w: branch %s has no run to reuse", agentdomain.ErrInvalidSpec, b)
		}
		return last.Config, nil
	}
	rc, err := c.Agents.ForRun(ctx, o, *sel)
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
