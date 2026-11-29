package httpapi

import (
	"context"
	"net/http"
	"time"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

type outcomeJSON struct {
	Kind    string `json:"kind"`
	Failure string `json:"failure,omitempty"`
}

type runJSON struct {
	ID         kernel.RunID     `json:"id"`
	Tree       kernel.TreeID    `json:"tree"`
	Branch     kernel.BranchID  `json:"branch"`
	Status     app.RunStatus    `json:"status"`
	Outcome    *outcomeJSON     `json:"outcome,omitempty"`
	Kind       domain.RunKind   `json:"kind"`
	Mode       agentdomain.Mode `json:"mode"`
	Root       kernel.RunID     `json:"root"`
	Parent     *kernel.RunID    `json:"parent,omitempty"`
	RootBranch kernel.BranchID  `json:"root_branch"`
	Exec       kernel.ExecID    `json:"exec"`
	StartedAt  time.Time        `json:"started_at,omitzero"`
	Model      string           `json:"model,omitempty"`
	AgentID    string           `json:"agent_id,omitempty"`
	AgentName  string           `json:"agent_name,omitempty"`
	AdmitKey   string           `json:"admit_key,omitempty"`
}

func (h *handler) runOf(ctx context.Context, models []modelapp.ModelEntry, v app.RunView) runJSON {
	out := runJSON{
		ID: v.ID, Tree: v.Tree, Branch: v.Branch, Status: v.Status, Kind: v.Kind, Mode: v.Mode,
		Root: v.Lineage.Root, Parent: v.Lineage.Parent, RootBranch: v.Lineage.RootBranch,
		Exec: v.Exec, StartedAt: v.StartedAt, AdmitKey: string(v.AdmitKey),
	}
	if v.Outcome != nil {
		out.Outcome = outcomeOf(*v.Outcome)
	}
	if len(v.Config.Body) > 0 {
		cfg, err := agentapp.DecodeRunConfig(v.Config.Body)
		if err != nil {
			h.log.WarnContext(ctx, "run/httpapi: decode run config", "run", v.ID, "err", err)
			return out
		}
		out.Model = string(cfg.Model)
		if m := modelapp.FindModel(models, string(cfg.Model)); m != nil {
			out.Model = m.Key
		}
		if cfg.Source.ID != "" && v.Mode != agentdomain.ModeChat && !agentdomain.IsBuiltinID(cfg.Source.ID) {
			out.AgentID = string(cfg.Source.ID)
			out.AgentName = cfg.Name
			if out.AgentName == "" {
				out.AgentName = out.AgentID
			}
		}
	}
	return out
}

func (h *handler) modelCatalog(ctx context.Context, owner kernel.OwnerID) []modelapp.ModelEntry {
	if h.models == nil {
		return nil
	}
	entries, err := h.models.List(ctx, owner)
	if err != nil {
		h.log.WarnContext(ctx, "run/httpapi: model list", "err", err)
	}
	return entries
}

// outcomeOf is a run's outcome in the API's kinds: a cancelled root is a
// stopped run, an exhausted budget a kind of its own with no failure, and
// any other failure failed with its kind, internal when it has none.
func outcomeOf(o execdomain.Outcome) *outcomeJSON {
	switch {
	case o.Status == execdomain.Cancelled:
		return &outcomeJSON{Kind: "stopped"}
	case domain.IsBudgetExhausted(o):
		return &outcomeJSON{Kind: "budget_exhausted"}
	case domain.IsFailure(o):
		f := o.FailureKind
		if f == "" {
			f = runevent.FailureInternal
		}
		return &outcomeJSON{Kind: "failed", Failure: string(f)}
	}
	return &outcomeJSON{Kind: "completed"}
}

func (h *handler) getRun(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id, err := pathID[kernel.RunID](r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	v, err := h.queries.GetRun(r.Context(), p, id)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h.runOf(r.Context(), h.modelCatalog(r.Context(), p.Owner), v))
}

// listActive serves GET /runs/active?tree=<id>.
func (h *handler) listActive(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var tree *kernel.TreeID
	if s := r.URL.Query().Get("tree"); s != "" {
		t, err := kernel.ParseID[kernel.TreeID](s)
		if err != nil {
			h.writeError(w, r, err)
			return
		}
		tree = &t
	}
	vs, err := h.queries.ListActiveRuns(r.Context(), p, tree)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	models := h.modelCatalog(r.Context(), p.Owner)
	out := struct {
		Runs []runJSON `json:"runs"`
	}{Runs: make([]runJSON, len(vs))}
	for i, v := range vs {
		out.Runs[i] = h.runOf(r.Context(), models, v)
	}
	writeJSON(w, http.StatusOK, out)
}
