package app

import (
	"context"
	"log/slog"
	"time"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/domain"
)

// RunStatus is a run's phase as its root execution shows it.
// Waiting is scheduling state and never shows here.
type RunStatus string

const (
	StatusRunning  RunStatus = "running"
	StatusStopping RunStatus = "stopping"
	StatusEnded    RunStatus = "ended"
)

// StatusOf is r's status: live is running, stopping is stopping, ended and
// delivered are ended.
func StatusOf(r domain.Record) RunStatus {
	switch {
	case r.Ended():
		return StatusEnded
	case r.Stopping():
		return StatusStopping
	}
	return StatusRunning
}

// RunView is a run as GetRun shows it; Outcome is set once it has ended.
type RunView struct {
	ID      kernel.RunID
	Tree    kernel.TreeID
	Branch  kernel.BranchID
	Status  RunStatus
	Outcome *execdomain.Outcome
	Kind    domain.RunKind
	Mode    agentdomain.Mode
	Lineage domain.Lineage
	// Exec is the root execution; clients stop the run through it.
	Exec kernel.ExecID
	// StartedAt is when the run was admitted; it never changes.
	StartedAt time.Time
	Config    domain.ConfigSnapshot
	AdmitKey  domain.AdmitKey
}

// Queries holds GetRun, ListActiveRuns and branch run lookups.
type Queries struct{ runs RunStore }

func NewQueries(runs RunStore) *Queries { return &Queries{runs: runs} }

// GetRun returns domain.ErrRunNotFound for another owner's or hidden run.
func (q *Queries) GetRun(ctx context.Context, p kernel.Principal, id kernel.RunID) (RunView, error) {
	r, err := q.runs.Get(ctx, id)
	if err != nil {
		return RunView{}, err
	}
	if r.Owner != p.Owner || RecordProps(ctx, nil, r).Hidden {
		return RunView{}, domain.ErrRunNotFound
	}
	return view(r), nil
}

// BranchRun returns the branch's active run, else its latest run, owned by p.
// Missing, hidden, or another owner's run returns domain.ErrRunNotFound.
func (q *Queries) BranchRun(ctx context.Context, p kernel.Principal, b kernel.BranchID) (RunView, error) {
	r, err := q.runs.Active(ctx, b)
	if err == nil && r == nil {
		r, err = q.runs.Last(ctx, b)
	}
	if err != nil {
		return RunView{}, err
	}
	if r == nil || r.Owner != p.Owner || RecordProps(ctx, nil, *r).Hidden {
		return RunView{}, domain.ErrRunNotFound
	}
	return view(*r), nil
}

// ActiveOnBranch returns the branch's active run owned by p, nil when the
// branch is idle, or domain.ErrRunNotFound when held by another owner or a
// hidden run.
func (q *Queries) ActiveOnBranch(ctx context.Context, p kernel.Principal, b kernel.BranchID) (*RunView, error) {
	r, err := q.runs.Active(ctx, b)
	if err != nil || r == nil {
		return nil, err
	}
	if r.Owner != p.Owner || RecordProps(ctx, nil, *r).Hidden {
		return nil, domain.ErrRunNotFound
	}
	v := view(*r)
	return &v, nil
}

// ListActiveRuns lists the owner's runs that have not ended, optionally
// within one tree.
func (q *Queries) ListActiveRuns(ctx context.Context, p kernel.Principal, tree *kernel.TreeID) ([]RunView, error) {
	rs, err := q.runs.ListActive(ctx, p.Owner)
	if err != nil {
		return nil, err
	}
	out := make([]RunView, 0, len(rs))
	for _, r := range rs {
		if RecordProps(ctx, nil, r).Hidden {
			continue
		}
		if tree == nil || r.Tree == *tree {
			out = append(out, view(r))
		}
	}
	return out, nil
}

// RecordProps decodes r's config snapshot and returns its RunProperties. An
// empty config body maps to the zero RunConfig; a corrupt non-empty body logs
// an error and falls back conservatively to the zero RunConfig.
func RecordProps(ctx context.Context, log *slog.Logger, r domain.Record) domain.RunProperties {
	var cfg agentdomain.RunConfig
	if len(r.Config.Body) > 0 {
		c, err := agentapp.DecodeRunConfig(r.Config.Body)
		if err != nil {
			if log == nil {
				log = slog.Default()
			}
			log.ErrorContext(ctx, "run: decode config snapshot for properties", "run", r.ID, "kind", r.Kind, "err", err)
		} else {
			cfg = c
		}
	}
	return domain.RunProps(r.Kind, cfg)
}

func view(r domain.Record) RunView {
	v := RunView{ID: r.ID, Tree: r.Tree, Branch: r.Branch, Status: StatusOf(r), Kind: r.Kind, Mode: r.Config.Mode,
		Lineage: r.Lineage, Exec: r.Exec(), StartedAt: r.AdmittedAt, Config: r.Config, AdmitKey: r.AdmitKey}
	if r.Ended() {
		o := r.Outcome
		v.Outcome = &o
	}
	return v
}
