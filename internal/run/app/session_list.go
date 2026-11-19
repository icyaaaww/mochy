package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/kernel"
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
	s := SessionSummary{ID: e.Branch, Tree: e.Tree, Parent: e.Parent, Title: e.Title, Preview: e.Preview, UpdatedAt: e.LastActivityAt, Pinned: e.Pinned, Pending: e.Pending, Run: e.LatestRun, Status: "idle", Background: w.Background}
	if w.Run != "" {
		s.Run = w.Run
		s.Status = "running"
		if e.Waiting {
			s.Status = "waiting_for_user"
		}
	}
	return s
}

type sessionCursor struct {
	Owner   kernel.OwnerID  `json:"owner"`
	Session kernel.BranchID `json:"session,omitempty"`
	Time    time.Time       `json:"at,omitzero"`
	ID      kernel.BranchID `json:"id,omitempty"`
	Ref     wire.NodeRef    `json:"ref,omitzero"`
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
	if err != nil || json.Unmarshal(data, &c) != nil || c.Owner != owner || c.Session != b || (b == "" && (c.ID == "" || c.Time.IsZero())) || (b != "" && (c.Ref.Branch == "" || c.Ref.Seq <= 0)) {
		return c, convapp.ErrBadCursor
	}
	return c, nil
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
