package httpapi

import (
	"net/http"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/agui"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/run/domain"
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
}

func runOf(v app.RunView) runJSON {
	out := runJSON{ID: v.ID, Tree: v.Tree, Branch: v.Branch, Status: v.Status, Kind: v.Kind, Mode: v.Mode,
		Root: v.Lineage.Root, Parent: v.Lineage.Parent, RootBranch: v.Lineage.RootBranch, Exec: v.Exec}
	if v.Outcome != nil {
		out.Outcome = outcomeOf(*v.Outcome)
	}
	return out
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
			f = agui.FailureInternal
		}
		return &outcomeJSON{Kind: "failed", Failure: string(f)}
	}
	return &outcomeJSON{Kind: "completed"}
}

func (h *Handler) getRun(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id, err := pathID[kernel.RunID](r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	v, err := h.queries.GetRun(r.Context(), p, id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, runOf(v))
}

// listActive serves GET /runs/active?tree=<id>.
func (h *Handler) listActive(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var tree *kernel.TreeID
	if s := r.URL.Query().Get("tree"); s != "" {
		t, err := kernel.ParseID[kernel.TreeID](s)
		if err != nil {
			writeError(w, r, err)
			return
		}
		tree = &t
	}
	vs, err := h.queries.ListActiveRuns(r.Context(), p, tree)
	if err != nil {
		writeError(w, r, err)
		return
	}
	out := struct {
		Runs []runJSON `json:"runs"`
	}{Runs: make([]runJSON, len(vs))}
	for i, v := range vs {
		out.Runs[i] = runOf(v)
	}
	writeJSON(w, http.StatusOK, out)
}
