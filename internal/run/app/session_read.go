package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/redact"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
)

type ReadSessionOptions struct {
	Session               kernel.BranchID `json:"session_id"`
	Cursor                string          `json:"cursor,omitempty"`
	TurnLimit             *int            `json:"turnLimit,omitempty"`
	FromSeq               *int64          `json:"from_seq,omitempty"`
	ToSeq                 *int64          `json:"to_seq,omitempty"`
	IncludeOutputs        bool            `json:"includeOutputs,omitempty"`
	IncludeContext        bool            `json:"includeContext,omitempty"`
	MaxOutputCharsPerItem *int            `json:"maxOutputCharsPerItem,omitempty"`
}

type sessionTurn struct {
	ID          string           `json:"id"`
	Status      string           `json:"status"`
	Error       string           `json:"error,omitempty"`
	StartedAt   *time.Time       `json:"startedAt"`
	CompletedAt *time.Time       `json:"completedAt"`
	Duration    *int64           `json:"durationMs"`
	Items       []map[string]any `json:"items"`
	nodes       []wire.Node
	run         kernel.RunID
	branch      kernel.BranchID
}

func (s SessionReads) Read(ctx context.Context, o kernel.OwnerID, a ReadSessionOptions) (map[string]any, error) {
	n := 2000
	if a.MaxOutputCharsPerItem != nil {
		n = *a.MaxOutputCharsPerItem
	}
	if a.Session == "" || n < 0 || n > 20000 {
		return nil, errors.New("expected session_id and maxOutputCharsPerItem 0–20000")
	}
	if a.FromSeq != nil || a.ToSeq != nil {
		if a.FromSeq == nil || *a.FromSeq < 1 {
			return nil, errors.New("from_seq must be >= 1 when reading by sequence range")
		}
		if a.Cursor != "" || a.TurnLimit != nil {
			return nil, errors.New("from_seq/to_seq cannot be combined with cursor or turnLimit")
		}
		if a.ToSeq != nil && *a.ToSeq < 0 {
			return nil, errors.New("to_seq must be >= 0")
		}
		if a.ToSeq != nil && *a.ToSeq > 0 && *a.ToSeq < *a.FromSeq {
			return nil, errors.New("to_seq must be >= from_seq")
		}
		return s.readSeqRange(ctx, o, a, nil, n)
	}
	c, err := decodeCursor(a.Cursor, o, a.Session)
	if err != nil {
		return nil, err
	}
	if c.Range != nil {
		if a.TurnLimit != nil {
			return nil, errors.New("sequence-range cursor cannot be combined with turnLimit")
		}
		if a.MaxOutputCharsPerItem != nil && *a.MaxOutputCharsPerItem != c.Range.MaxChars {
			return nil, convapp.ErrBadCursor
		}
		return s.readSeqRange(ctx, o, a, c.Range, c.Range.MaxChars)
	}
	if a.IncludeContext {
		return nil, errors.New("includeContext is only supported when reading by sequence range")
	}
	limit := 1
	if a.TurnLimit != nil {
		limit = *a.TurnLimit
	}
	if limit < 1 || limit > 10 {
		return nil, errors.New("expected session_id, turnLimit 1–10 and maxOutputCharsPerItem 0–20000")
	}
	var result map[string]any
	err = s.DB.Read(ctx, func(ctx context.Context, sn store.Snapshot) error {
		entry, err := s.Activity.Branch(sn, o, a.Session)
		if err != nil {
			return err
		}
		if entry == nil {
			return convdomain.ErrBranchNotFound
		}
		work, branches, err := s.Exec.SessionBranchAt(sn, a.Session)
		if err != nil {
			return err
		}
		if !work.Background {
			wakes, err := s.pendingSessionWork(sn, o, branches)
			if err != nil {
				return err
			}
			work.Background = len(wakes) > 0
		}
		h := s.Conversation.HistoryAt(sn)
		turns, next, err := sessionHistory(ctx, h, o, a.Session, c.Ref, limit, work.Run)
		if err != nil {
			return err
		}
		for i := range turns {
			t := &turns[i]
			var chunks []execdomain.Chunk
			if t.run != "" {
				st, err := s.Exec.SessionTurnAt(sn, o, t.branch, t.run, t.branch == a.Session && t.run == work.Run)
				if err != nil {
					return err
				}
				t.Status, t.StartedAt, t.CompletedAt = st.Status, st.StartedAt, st.CompletedAt
				if t.branch == a.Session {
					t.Error = redact.Secrets(st.Error)
				}
				if t.StartedAt != nil && t.CompletedAt != nil {
					d := t.CompletedAt.Sub(*t.StartedAt).Milliseconds()
					t.Duration = &d
				}
				chunks = st.Progress
			}
			for _, node := range slices.Backward(t.nodes) {
				t.Items = append(t.Items, nodeItems(node, a.IncludeOutputs, n)...)
			}
			t.Items, err = appendProgress(t.Items, chunks, a.IncludeOutputs, n)
			if err != nil {
				return err
			}
			if t.branch == a.Session && t.run != "" && (t.Status == "running" || t.Status == "stopping" || work.Background) {
				tools, err := s.Exec.RunningSessionTools(sn, o, a.Session, t.run, a.IncludeOutputs, n)
				if err != nil {
					return err
				}
				attachTools(t.Items, tools, a.IncludeOutputs)
			}
		}
		var token *string
		if next != nil {
			v := sessionCursor{Owner: o, Session: a.Session, Ref: *next}.encode()
			token = &v
		}
		result = map[string]any{"schemaVersion": 1, "session": summary(*entry, work), "page": map[string]any{"order": "newest_first", "limit": limit, "nextCursor": token, "hasMore": next != nil}, "turns": turns}
		return nil
	})
	return result, err
}

// RangeProbe is the strongly-typed result of probing a branch's physical
// sequence window through the same visibility and item-projection rules used
// by ReadSession.
type RangeProbe struct {
	Tree     kernel.TreeID
	Head     kernel.Seq
	FromSeq  kernel.Seq
	ToSeq    kernel.Seq
	HasItems bool
}

// ProbeRange inspects [from..to] (clamped to [2..head]) on branch b for owner o
// in one read-only snapshot using the exact same activity visibility check and
// seqEntryItems projection as ReadSession, returning whether the range contains
// any readable conversation items without serializing page payloads.
func (s SessionReads) ProbeRange(ctx context.Context, o kernel.OwnerID, b kernel.BranchID, from, to kernel.Seq) (RangeProbe, error) {
	var out RangeProbe
	err := s.DB.Read(ctx, func(ctx context.Context, sn store.Snapshot) error {
		out = RangeProbe{}
		entry, err := s.Activity.Branch(sn, o, b)
		if err != nil {
			return err
		}
		if entry == nil {
			return convdomain.ErrBranchNotFound
		}
		br := s.Conversation.ReadBind(sn).Branches()
		v, err := br.WriteView(ctx, b)
		if err != nil {
			return err
		}
		if v.Authorize(o) != nil {
			return convdomain.ErrBranchNotFound
		}
		start := max(from, 2)
		end := v.Head
		if to > 0 && to < end {
			end = to
		}
		hasItems := false
		for cur := start; cur <= end && !hasItems; {
			chunkEnd := min(cur+seqReadPageSize-1, end)
			sl, err := br.ReadPhysicalRange(ctx, o, b, cur, chunkEnd)
			if err != nil {
				return err
			}
			if len(sl.Entries) == 0 {
				break
			}
			for _, e := range sl.Entries {
				if len(seqEntryItems(e, false, 0)) > 0 {
					hasItems = true
					break
				}
			}
			if sl.ToSeq >= end || sl.ToSeq >= sl.Head {
				break
			}
			cur = sl.ToSeq + 1
		}
		out = RangeProbe{
			Tree:     entry.Tree,
			Head:     v.Head,
			FromSeq:  start,
			ToSeq:    end,
			HasItems: hasItems,
		}
		return nil
	})
	return out, err
}

func sessionHistory(ctx context.Context, h convapp.ReadHistory, o kernel.OwnerID, b kernel.BranchID, before wire.NodeRef, limit int, active kernel.RunID) ([]sessionTurn, *wire.NodeRef, error) {
	turns := []sessionTurn{}
	add := func(id kernel.RunID, branch kernel.BranchID) {
		turns = append(turns, sessionTurn{ID: string(id), run: id, branch: branch, Status: "unknown", Items: []map[string]any{}})
	}
	if before.Branch == "" && active != "" {
		add(active, b)
	}
	cursor, err := h.From(ctx, o, b, before)
	if err != nil {
		return nil, nil, err
	}
	importedClosed := false
	for {
		entries, next, err := cursor.Read(ctx, 64)
		if err != nil {
			return nil, nil, err
		}
		for _, e := range slices.Backward(entries) {
			var id kernel.RunID
			var node *wire.Node
			var failure string
			switch v := e.Entry.(type) {
			case wire.Node:
				if v.Role == wire.RoleInjection || v.Superseded {
					continue
				}
				id, node = v.Origin.Run, &v
			case wire.Failure:
				id, failure = v.Run, v.Message
			default:
				continue
			}
			if len(turns) == 0 || turns[len(turns)-1].run != id || (id == "" && importedClosed) {
				if len(turns) == limit {
					return turns, &e.Ref, nil
				}
				add(id, e.Ref.Branch)
				importedClosed = false
			}
			t := &turns[len(turns)-1]
			if failure != "" {
				t.Status, t.Error = "failed", redact.Secrets(failure)
			}
			if node != nil {
				t.nodes = append(t.nodes, *node)
				if id == "" {
					t.ID = fmt.Sprintf("%s/%d", e.Ref.Branch, e.Ref.Seq)
					importedClosed = node.Role == wire.RoleUser
				}
			}
		}
		if next == nil {
			return turns, nil, nil
		}
	}
}
