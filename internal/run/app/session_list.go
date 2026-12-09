package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/redact"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
)

type SessionReads struct {
	DB           store.DB
	Activity     actapp.GetSessions
	Exec         *execapp.Service
	Inbox        *inboxapp.Service
	Conversation *convapp.Service
}

type SessionSummary struct {
	ID         kernel.BranchID `json:"id"`
	Title      string          `json:"title"`
	Status     string          `json:"status"`
	UpdatedAt  time.Time       `json:"updatedAt"`
	Preview    string          `json:"preview"`
	Tree       kernel.TreeID   `json:"tree_id"`
	Parent     kernel.BranchID `json:"parent_session_id,omitempty"`
	Run        kernel.RunID    `json:"run_id,omitempty"`
	Pending    int             `json:"pending_input_count"`
	Background bool            `json:"background_work_pending"`
	Pinned     bool            `json:"pinned"`
	PinIndex   int             `json:"pinnedIndex,omitempty"`
}

func summary(e actapp.SessionEntry, w execapp.SessionWork) SessionSummary {
	s := SessionSummary{ID: e.Branch, Tree: e.Tree, Parent: e.Parent, Title: redact.TruncatedPreview(e.Title), Preview: redact.TruncatedPreview(e.Preview), UpdatedAt: e.LastActivityAt, Pinned: e.Pinned, Pending: e.Pending, Run: e.LatestRun, Status: "idle", Background: w.Background}
	if w.Run != "" {
		s.Run = w.Run
		s.Status = "running"
		if e.Waiting {
			s.Status = "waiting_for_user"
		}
	}
	return s
}

type seqCursorPhase string

const (
	seqPhaseContext seqCursorPhase = "context"
	seqPhaseItems   seqCursorPhase = "items"
)

type seqRangeCursor struct {
	FrozenHead     kernel.Seq     `json:"frozen_head"`
	FromSeq        kernel.Seq     `json:"from_seq"`
	ToSeq          kernel.Seq     `json:"to_seq"`
	MaxChars       int            `json:"max_chars"`
	IncludeOutputs bool           `json:"include_outputs,omitempty"`
	IncludeContext bool           `json:"include_context,omitempty"`
	Phase          seqCursorPhase `json:"phase"`
	Seq            kernel.Seq     `json:"seq"`
	ItemIndex      int            `json:"item_index"`
	ByteOffset     int            `json:"byte_offset"`
	CharTarget     string         `json:"char_target,omitempty"`
}

type sessionCursor struct {
	Owner   kernel.OwnerID  `json:"owner"`
	Session kernel.BranchID `json:"session,omitempty"`
	Time    time.Time       `json:"at,omitzero"`
	ID      kernel.BranchID `json:"id,omitempty"`
	Ref     wire.NodeRef    `json:"ref,omitzero"`
	Range   *seqRangeCursor `json:"range,omitempty"`
}

func (c sessionCursor) encode() string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(raw string, owner kernel.OwnerID, b kernel.BranchID) (sessionCursor, error) {
	var c sessionCursor
	if raw == "" {
		return c, nil
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return c, convapp.ErrBadCursor
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, convapp.ErrBadCursor
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return c, convapp.ErrBadCursor
	}
	if c.Owner != owner || c.Session != b {
		return c, convapp.ErrBadCursor
	}
	if b == "" {
		if c.Range != nil || c.Ref != (wire.NodeRef{}) || c.ID == "" || c.Time.IsZero() {
			return c, convapp.ErrBadCursor
		}
		return c, nil
	}
	if c.Range != nil {
		if c.ID != "" || !c.Time.IsZero() || c.Ref != (wire.NodeRef{}) || !validSeqRangeCursor(*c.Range) {
			return c, convapp.ErrBadCursor
		}
		return c, nil
	}
	if c.ID != "" || !c.Time.IsZero() || c.Ref.Branch == "" || c.Ref.Seq <= 0 {
		return c, convapp.ErrBadCursor
	}
	return c, nil
}

func validSeqRangeCursor(r seqRangeCursor) bool {
	if r.FrozenHead < 1 || r.FromSeq < 2 || r.ToSeq > r.FrozenHead {
		return false
	}
	if r.MaxChars < 0 || r.MaxChars > 20000 {
		return false
	}
	if r.ItemIndex < 0 || r.ByteOffset < 0 {
		return false
	}
	if r.ByteOffset > 0 && r.CharTarget == "" {
		return false
	}
	switch r.Phase {
	case seqPhaseContext:
		if r.CharTarget != "" && r.CharTarget != "instructions" && r.CharTarget != "leading_context" {
			return false
		}
		return r.IncludeContext && r.Seq == 0 && r.ItemIndex == 0 && (r.ToSeq >= r.FromSeq || r.FromSeq > r.FrozenHead)
	case seqPhaseItems:
		switch r.CharTarget {
		case "", "text", "output", "arguments", "instructions", "question":
		default:
			return false
		}
		return r.ToSeq >= r.FromSeq && r.Seq >= r.FromSeq && r.Seq <= r.ToSeq
	default:
		return false
	}
}

type ListSessionOptions struct {
	Mode   string
	Limit  *int
	Cursor string
}

func (s SessionReads) List(ctx context.Context, o kernel.OwnerID, a ListSessionOptions) (map[string]any, error) {
	limit := 10
	if a.Limit != nil {
		limit = *a.Limit
	}
	history := a.Mode == "history"
	if limit < 1 || limit > 50 || (!history && (a.Cursor != "" || a.Mode != "" && a.Mode != "recent")) {
		return nil, errors.New("expected recent or history, limit 1–50, and a cursor only for history")
	}
	c, err := decodeCursor(a.Cursor, o, "")
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	err = s.DB.Read(ctx, func(_ context.Context, sn store.Snapshot) error {
		work, err := s.sessionWork(sn, o)
		if err != nil {
			return err
		}
		var rows []actapp.SessionEntry
		if history {
			rows, err = s.Activity.History(sn, o, c.Time, c.ID, limit+1)
			if err != nil {
				return err
			}
			out["nextCursor"] = nil
			if len(rows) > limit {
				rows = rows[:limit]
				last := rows[limit-1]
				out["nextCursor"] = sessionCursor{Owner: o, Time: last.LastActivityAt, ID: last.Branch}.encode()
			}
		} else {
			var pins []actapp.SessionEntry
			pins, rows, err = s.Activity.Recent(sn, o, slices.Collect(maps.Keys(work)), limit)
			if err != nil {
				return err
			}
			ps := make([]SessionSummary, len(pins))
			for i, e := range pins {
				ps[i] = summary(e, work[e.Branch])
				ps[i].PinIndex = i + 1
			}
			out["pinnedSessions"] = ps
		}
		items := make([]SessionSummary, len(rows))
		for i, e := range rows {
			items[i] = summary(e, work[e.Branch])
		}
		out["sessions"] = items
		return nil
	})
	return out, err
}

// RecentVisibleBranches returns up to limit non-hidden, non-deleted,
// non-delegated visible branches of o with last activity at or after from,
// ordered most-recent first.
func (s SessionReads) RecentVisibleBranches(ctx context.Context, o kernel.OwnerID, from time.Time, limit int) ([]kernel.BranchID, error) {
	if limit <= 0 {
		return nil, nil
	}
	var out []kernel.BranchID
	err := s.DB.Read(ctx, func(_ context.Context, sn store.Snapshot) error {
		out = nil
		var (
			curTime time.Time
			curID   kernel.BranchID
		)
		for len(out) < limit {
			batch := min(limit-len(out), 100)
			rows, err := s.Activity.NonDelegatedHistory(sn, o, curTime, curID, batch)
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				return nil
			}
			for _, e := range rows {
				if !from.IsZero() && e.LastActivityAt.Before(from) {
					return nil
				}
				out = append(out, e.Branch)
			}
			if len(rows) < batch {
				return nil
			}
			last := rows[len(rows)-1]
			curTime, curID = last.LastActivityAt, last.Branch
		}
		return nil
	})
	return out, err
}

func (s SessionReads) sessionWork(sn store.Snapshot, owner kernel.OwnerID) (map[kernel.BranchID]execapp.SessionWork, error) {
	wakes, err := s.pendingSessionWork(sn, owner, nil)
	if err != nil {
		return nil, err
	}
	return s.Exec.SessionWorkAt(sn, owner, wakes)
}

func (s SessionReads) pendingSessionWork(sn store.Snapshot, owner kernel.OwnerID, branches []kernel.BranchID) ([]kernel.BranchID, error) {
	ns, err := s.Inbox.NoticeStatesAt(sn, owner, branches, nil)
	if err != nil || len(ns) == 0 {
		return nil, err
	}
	var pending []kernel.BranchID
	for _, n := range ns {
		if n.Pending {
			pending = append(pending, n.Branch)
		}
	}
	rows, err := s.Exec.LatestRunsAt(sn, pending)
	if err != nil {
		return nil, err
	}
	var failed []kernel.RunID
	for _, row := range rows {
		r := recordOf(row)
		if r.Kind == domain.KindWake && domain.IsFailure(r.Outcome) {
			failed = append(failed, r.ID)
		}
	}
	if len(failed) > 0 {
		claimed, err := s.Inbox.NoticeStatesAt(sn, owner, nil, failed)
		if err != nil {
			return nil, err
		}
		ns = append(ns, claimed...)
	}
	return wakeBranches(rows, ns, nil), nil
}
