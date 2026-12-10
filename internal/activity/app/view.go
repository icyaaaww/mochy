package app

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// The JSON shapes of the list, shared by activity/httpapi and activity/sse.

type ResponderJSON struct {
	Mode     string `json:"mode,omitempty"`
	Model    string `json:"model,omitempty"`
	Upstream string `json:"upstream,omitempty"`
	AgentID  string `json:"agent_id,omitempty"`
}

type RunJSON struct {
	RunID          string           `json:"run_id"`
	Status         domain.RunStatus `json:"status"`
	FinalMessageID int64            `json:"final_message_id"`
	Stop           *wire.RunStop    `json:"stop,omitempty"`
}

type OriginJSON struct {
	Kind         string `json:"kind"`
	ParentTree   string `json:"parent_tree_id,omitempty"`
	ParentBranch string `json:"parent_branch_id,omitempty"`
	RootTree     string `json:"root_tree_id,omitempty"`
	Depth        int    `json:"depth,omitempty"`
	ToolCall     string `json:"spawned_by_tool_call_id,omitempty"`
	AgentID      string `json:"spawned_by_agent_id,omitempty"`
	AgentName    string `json:"spawned_by_agent_name,omitempty"`
	Task         string `json:"task,omitempty"`
}

type ItemJSON struct {
	Branch      kernel.BranchID    `json:"branch_id"`
	Tree        kernel.TreeID      `json:"tree_id"`
	Title       string             `json:"title"`
	LastMessage string             `json:"last_message"`
	Pinned      bool               `json:"pinned"`
	CreatedAt   time.Time          `json:"created_at"`
	UpdatedAt   time.Time          `json:"updated_at"`
	Status      domain.EntryStatus `json:"status"`
	Responders  []ResponderJSON    `json:"responders"`
	Origin      *OriginJSON        `json:"origin,omitempty"`
	// Group and Primary place the entry in its tree's lines; both are
	// absent on a delegated entry, and Primary when false.
	Group        string     `json:"group,omitempty"`
	Primary      bool       `json:"primary,omitempty"`
	PathEnd      int64      `json:"path_end,omitempty"`
	MarkedUnread bool       `json:"marked_unread,omitzero"`
	Running      bool       `json:"running"`
	HasUnread    bool       `json:"has_unread"`
	ReadUpTo     kernel.Seq `json:"read_up_to"`
	ActiveRun    *RunJSON   `json:"active_run,omitempty"`
	LatestRun    *RunJSON   `json:"latest_run,omitempty"`
	UnreadRuns   []RunJSON  `json:"unread_runs"`
}

// TreeJSON is one tree whole: {deleted, unchanged, version, branches}.
// Branches is omitted only when Unchanged is true (nil slice); an emptied or
// deleted tree keeps an empty JSON array [].
type TreeJSON struct {
	Deleted   bool       `json:"deleted,omitempty"`
	Unchanged bool       `json:"unchanged,omitempty"`
	Version   kernel.Seq `json:"version"`
	Branches  []ItemJSON `json:"branches,omitzero"`
}

// TreesJSON is a snapshot, a page, or a trees frame holding each changed tree
// whole; a snapshot holds the trees with a listed entry.
type TreesJSON struct {
	Trees      map[kernel.TreeID]TreeJSON `json:"trees"`
	NextCursor string                     `json:"next_cursor,omitempty"`
}

type cursorWire struct {
	P *bool      `json:"p"`
	A *time.Time `json:"a"`
	T string     `json:"t"`
}

// EncodeCursor turns a keyset TreeCursor into an opaque URL-safe string.
func EncodeCursor(c *domain.TreeCursor) string {
	if c == nil {
		return ""
	}
	p := c.Pinned
	a := c.LastActivityAt.UTC()
	b, err := json.Marshal(cursorWire{P: &p, A: &a, T: string(c.Tree)})
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// ParseCursor decodes an opaque cursor from EncodeCursor; malformed input
// returns domain.ErrInvalidCursor.
func ParseCursor(raw string) (domain.TreeCursor, error) {
	if raw == "" {
		return domain.TreeCursor{}, domain.ErrInvalidCursor
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return domain.TreeCursor{}, errors.Join(domain.ErrInvalidCursor, err)
	}
	var w cursorWire
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&w); err != nil {
		return domain.TreeCursor{}, errors.Join(domain.ErrInvalidCursor, err)
	}
	if dec.More() || w.P == nil || w.A == nil || w.T == "" {
		return domain.TreeCursor{}, domain.ErrInvalidCursor
	}
	tree, err := kernel.ParseID[kernel.TreeID](w.T)
	if err != nil {
		return domain.TreeCursor{}, errors.Join(domain.ErrInvalidCursor, err)
	}
	return domain.TreeCursor{Pinned: *w.P, LastActivityAt: w.A.UTC(), Tree: tree}, nil
}

// SnapshotView encodes a Snapshot into TreesJSON. When an optional known map
// is supplied, trees whose Version matches known[tree] emit {version,
// unchanged: true} with Branches omitted.
func SnapshotView(s domain.Snapshot, known ...map[kernel.TreeID]kernel.Seq) TreesJSON {
	var k map[kernel.TreeID]kernel.Seq
	if len(known) > 0 {
		k = known[0]
	}
	out := make(map[kernel.TreeID]TreeJSON, len(s.Trees))
	for _, t := range s.Trees {
		if t.Version > 0 && k[t.Tree] == t.Version {
			out[t.Tree] = TreeJSON{Version: t.Version, Unchanged: true}
			continue
		}
		out[t.Tree] = TreeJSON{Deleted: t.Deleted, Version: t.Version, Branches: ItemsView(t.Items)}
	}
	return TreesJSON{Trees: out, NextCursor: EncodeCursor(s.NextCursor)}
}

func TreesView(ts []domain.TreeView) TreesJSON {
	out := make(map[kernel.TreeID]TreeJSON, len(ts))
	for _, t := range ts {
		out[t.Tree] = TreeJSON{Deleted: t.Deleted, Version: t.Version, Branches: ItemsView(t.Items)}
	}
	return TreesJSON{Trees: out}
}

func ItemsView(items []domain.ListItem) []ItemJSON {
	out := make([]ItemJSON, len(items))
	for i, it := range items {
		out[i] = ItemView(it)
	}
	return out
}

// ItemView is one entry. ReadUpTo is the LastEndedSeq a client sends back
// as upTo when it marks the entry read (D-act-16).
func ItemView(it domain.ListItem) ItemJSON {
	v := ItemJSON{Branch: it.Branch, Tree: it.Tree, Title: domain.DisplayTitle(it.Entry), LastMessage: it.Preview.Text,
		Pinned: it.Pinned, CreatedAt: it.CreatedAt, UpdatedAt: it.LastActivityAt, Status: domain.Status(it.Entry),
		Responders: make([]ResponderJSON, len(it.Responders)), Group: it.Group, Primary: it.Primary, PathEnd: it.PathEnd,
		MarkedUnread: it.ManualUnread, Running: it.ActiveRunID != "", HasUnread: it.Unread,
		ReadUpTo: it.LastEndedSeq, ActiveRun: runJSON(it.ActiveRun), LatestRun: runJSON(it.LatestRun),
		UnreadRuns: make([]RunJSON, len(it.UnreadRuns))}
	for i, r := range it.Responders {
		v.Responders[i] = ResponderJSON{Mode: r.Mode, Model: r.Model, Upstream: r.Upstream, AgentID: r.Agent}
	}
	for i, r := range it.UnreadRuns {
		v.UnreadRuns[i] = *runJSON(&r)
	}
	if it.Origin == domain.OriginDelegation || it.Spawn != nil {
		o := &OriginJSON{Kind: string(it.Origin)}
		if sp := it.Spawn; sp != nil {
			o.ParentTree, o.ParentBranch, o.RootTree = string(sp.ParentTree), string(sp.ParentBranch), string(sp.RootTree)
			o.Depth, o.ToolCall, o.AgentID, o.AgentName, o.Task = sp.Depth, sp.ToolCall, sp.AgentID, sp.AgentName, sp.Task
		}
		v.Origin = o
	}
	return v
}

// runJSON shows ClientRun, the id the client knows, falling back to Run.
func runJSON(r *domain.RunView) *RunJSON {
	if r == nil {
		return nil
	}
	id := r.ClientRun
	if id == "" {
		id = string(r.Run)
	}
	return &RunJSON{RunID: id, Status: r.Status, FinalMessageID: r.FinalNo, Stop: r.Stop}
}
