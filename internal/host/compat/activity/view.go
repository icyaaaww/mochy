package activity

import (
	"cmp"
	"slices"
	"time"

	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// TreeActivity is the old tree of the list (biz.TreeActivity): its
// branches replace the client's entries for the tree wholesale.
type TreeActivity struct {
	Deleted  bool             `json:"deleted,omitempty"`
	Version  kernel.Seq       `json:"version"`
	Branches []BranchActivity `json:"branches"`
}

// Run is the old ActivityRun. FinalMessageID is the run's last message,
// which the client waits to show before it acknowledges the run. The list
// knows it only for the latest run once it ended: the branch's path end,
// since only its runs write the branch. Any other run shows 0, which the
// client treats as nothing to wait for.
type Run struct {
	RunID          string              `json:"run_id"`
	SessionID      kernel.BranchID     `json:"session_id"`
	Status         actdomain.RunStatus `json:"status"`
	FinalMessageID int64               `json:"final_message_id"`
	// Stop is how a failed run stopped on its channels, the old
	// ActivityRun.Stop: the run_stopped value, which wire.RunStop is.
	Stop *wire.RunStop `json:"stop,omitempty"`
}

type Responder struct {
	Mode    string `json:"mode,omitempty"`
	Model   string `json:"model,omitempty"`
	AgentID string `json:"agent_id,omitempty"`
}

// Origin is the old BranchOrigin, set on an agent-started branch.
type Origin struct {
	Kind            string          `json:"kind"`
	ParentTreeID    kernel.TreeID   `json:"parent_tree_id,omitempty"`
	ParentSessionID kernel.BranchID `json:"parent_session_id,omitempty"`
	RootTreeID      kernel.TreeID   `json:"root_tree_id,omitempty"`
	Depth           int             `json:"depth,omitempty"`
	ToolCallID      string          `json:"spawned_by_tool_call_id,omitempty"`
	AgentID         string          `json:"spawned_by_agent_id,omitempty"`
	AgentName       string          `json:"spawned_by_agent_name,omitempty"`
	Task            string          `json:"task,omitempty"`
}

// originAgent is the old kind of an agent-started branch.
const originAgent = "agent"

// BranchActivity is one old list entry, fields in the old order.
type BranchActivity struct {
	SessionID    kernel.BranchID `json:"session_id"`
	TreeID       kernel.TreeID   `json:"tree_id"`
	Title        string          `json:"title"`
	LastMessage  string          `json:"last_message"`
	Pinned       bool            `json:"pinned"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
	Responders   []Responder     `json:"responders"`
	Origin       *Origin         `json:"origin,omitempty"`
	Group        string          `json:"group,omitempty"`
	Primary      bool            `json:"primary,omitempty"`
	PathEnd      int64           `json:"path_end,omitempty"`
	MarkedUnread bool            `json:"marked_unread,omitzero"`
	Running      bool            `json:"running"`
	HasUnread    bool            `json:"has_unread"`
	ActiveRun    *Run            `json:"active_run,omitempty"`
	LatestRun    *Run            `json:"latest_run,omitempty"`
	UnreadRuns   []Run           `json:"unread_runs"`
}

// names is the owner's model catalog the entries name responders from.
type names []modelapp.ModelEntry

// responder is the old Responder: the model that served the reply, as the
// old reply's model column held it; a reply that did not record one names
// the catalog model by its name (an unknown one by its id). A saved agent
// has its id; a built-in agent has none, as in the old history
// (compat/sessions).
func (n names) responder(r actdomain.Responder) Responder {
	out := Responder{Mode: r.Mode, Model: r.Upstream}
	if out.Model == "" {
		out.Model = r.Model
		if m := modelapp.FindModel(n, r.Model); m != nil {
			out.Model = m.Name
		}
	}
	if id := agentdomain.PresetID(r.Agent); id != "" && !agentdomain.IsBuiltinID(id) {
		out.AgentID = r.Agent
	}
	return out
}

// treeView lists the tree's branches oldest first, then by id: the old
// list read them in session-id order, which the client keeps; creation
// order is the stable order native ids can give.
func (n names) treeView(t actdomain.TreeView) TreeActivity {
	out := TreeActivity{Deleted: t.Deleted, Version: t.Version, Branches: make([]BranchActivity, len(t.Items))}
	for i, it := range t.Items {
		out.Branches[i] = n.branchView(it)
	}
	slices.SortStableFunc(out.Branches, func(a, b BranchActivity) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.SessionID, b.SessionID)
	})
	return out
}

func (n names) branchView(it actdomain.ListItem) BranchActivity {
	v := BranchActivity{SessionID: it.Branch, TreeID: it.Tree, Title: actdomain.DisplayTitle(it.Entry),
		LastMessage: it.Preview.Text, Pinned: it.Pinned, CreatedAt: it.CreatedAt, UpdatedAt: it.LastActivityAt,
		Responders: make([]Responder, len(it.Responders)), Group: it.Group, Primary: it.Primary,
		PathEnd: it.PathEnd, MarkedUnread: it.ManualUnread, Running: it.ActiveRunID != "", HasUnread: it.Unread,
		ActiveRun: runView(it.Branch, it.ActiveRun), LatestRun: runView(it.Branch, it.LatestRun),
		UnreadRuns: make([]Run, len(it.UnreadRuns))}
	for i, r := range it.Responders {
		v.Responders[i] = n.responder(r)
	}
	for i := range it.UnreadRuns {
		v.UnreadRuns[i] = *runView(it.Branch, &it.UnreadRuns[i])
	}
	if it.Origin == actdomain.OriginDelegation {
		v.Origin = &Origin{Kind: originAgent}
		if sp := it.Spawn; sp != nil {
			v.Origin = &Origin{Kind: originAgent, ParentTreeID: sp.ParentTree, ParentSessionID: sp.ParentBranch,
				RootTreeID: sp.RootTree, Depth: sp.Depth, ToolCallID: sp.ToolCall, AgentID: sp.AgentID,
				AgentName: sp.AgentName, Task: sp.Task}
		}
	}
	return v
}

// runView shows the client's runId, falling back to the native run id.
func runView(b kernel.BranchID, r *actdomain.RunView) *Run {
	if r == nil {
		return nil
	}
	id := r.ClientRun
	if id == "" {
		id = string(r.Run)
	}
	return &Run{RunID: id, SessionID: b, Status: r.Status, FinalMessageID: r.FinalNo, Stop: r.Stop}
}
