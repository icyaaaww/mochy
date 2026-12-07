package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
)

const (
	maxSeqReadEntries = 256
	// maxSeqReadBytes keeps final serialized JSON strictly under
	// toolsdomain.ResultLimit (30,000 B) so nextFromSeq is never spilled or
	// truncated away when a caller has no execution world.
	maxSeqReadBytes = 28_000
	seqReadPageSize = 64
)

type ReadSessionOptions struct {
	Session               kernel.BranchID `json:"session_id"`
	Cursor                string          `json:"cursor,omitempty"`
	TurnLimit             *int            `json:"turnLimit,omitempty"`
	FromSeq               *int64          `json:"from_seq,omitempty"`
	ToSeq                 *int64          `json:"to_seq,omitempty"`
	IncludeOutputs        bool            `json:"includeOutputs,omitempty"`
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
		return s.readSeqRange(ctx, o, a, n)
	}
	limit := 1
	if a.TurnLimit != nil {
		limit = *a.TurnLimit
	}
	if limit < 1 || limit > 10 {
		return nil, errors.New("expected session_id, turnLimit 1–10 and maxOutputCharsPerItem 0–20000")
	}
	c, err := decodeCursor(a.Cursor, o, a.Session)
	if err != nil {
		return nil, err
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
					t.Error = st.Error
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

func (s SessionReads) readSeqRange(ctx context.Context, o kernel.OwnerID, a ReadSessionOptions, maxChars int) (map[string]any, error) {
	var result map[string]any
	err := s.DB.Read(ctx, func(ctx context.Context, sn store.Snapshot) error {
		result = nil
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
		br := s.Conversation.ReadBind(sn).Branches()
		v, err := br.WriteView(ctx, a.Session)
		if err != nil {
			return err
		}
		if v.Authorize(o) != nil {
			return convdomain.ErrBranchNotFound
		}
		start := max(kernel.Seq(*a.FromSeq), 2)
		end := v.Head
		if a.ToSeq != nil && *a.ToSeq > 0 && kernel.Seq(*a.ToSeq) < end {
			end = kernel.Seq(*a.ToSeq)
		}

		sessSummary := summary(*entry, work)
		placeholderNext := int64(end + 1)
		envBytes := jsonByteLen(map[string]any{
			"schemaVersion": 1,
			"session":       sessSummary,
			"page": map[string]any{
				"order":       "oldest_first",
				"fromSeq":     int64(start),
				"toSeq":       int64(end),
				"headSeq":     int64(v.Head),
				"nextFromSeq": &placeholderNext,
				"hasMore":     true,
			},
			"items": []map[string]any{},
		})
		availBytes := max(maxSeqReadBytes-envBytes, 1024)

		items := []map[string]any{}
		usedBytes := 0
		scanned := 0
		lastSeq := start - 1
		var nextFromSeq *int64

		for cur := start; cur <= end && nextFromSeq == nil; {
			chunkEnd := min(cur+seqReadPageSize-1, end)
			sl, err := br.ReadPhysicalRange(ctx, o, a.Session, cur, chunkEnd)
			if err != nil {
				return err
			}
			if len(sl.Entries) == 0 {
				break
			}
			for _, e := range sl.Entries {
				scanned++
				entryItems := seqEntryItems(e, a.IncludeOutputs, maxChars)
				entryBytes := itemSliceBytes(entryItems)
				if len(items) > 0 && len(entryItems) > 0 && usedBytes+entryBytes > availBytes {
					ns := int64(e.Ref.Seq)
					nextFromSeq = &ns
					break
				}
				if len(items) == 0 && len(entryItems) > 0 && entryBytes > availBytes {
					clampEntryBytes(entryItems, availBytes)
					entryBytes = itemSliceBytes(entryItems)
				}
				items = append(items, entryItems...)
				usedBytes += entryBytes
				lastSeq = e.Ref.Seq
				if scanned >= maxSeqReadEntries && e.Ref.Seq < end {
					ns := int64(e.Ref.Seq + 1)
					nextFromSeq = &ns
					break
				}
			}
			if sl.ToSeq >= end || sl.ToSeq >= sl.Head {
				break
			}
			cur = sl.ToSeq + 1
		}

		result = map[string]any{
			"schemaVersion": 1,
			"session":       sessSummary,
			"page": map[string]any{
				"order":       "oldest_first",
				"fromSeq":     int64(start),
				"toSeq":       int64(max(lastSeq, 0)),
				"headSeq":     int64(v.Head),
				"nextFromSeq": nextFromSeq,
				"hasMore":     nextFromSeq != nil,
			},
			"items": items,
		}
		return nil
	})
	return result, err
}

func seqEntryItems(e convdomain.PhysicalEntry, includeOutputs bool, maxChars int) []map[string]any {
	node, ok := e.Entry.(wire.Node)
	if !ok || node.Superseded || node.Role == wire.RoleInjection || wire.IsContextEntry(node) {
		return nil
	}
	out := nodeItems(node, includeOutputs, maxChars)
	at := ""
	if !e.At.IsZero() {
		at = e.At.UTC().Format(time.RFC3339)
	}
	for _, m := range out {
		m["seq"] = int64(e.Ref.Seq)
		if at != "" {
			m["at"] = at
		}
	}
	return out
}

func jsonByteLen(v any) int {
	b, err := json.Marshal(v)
	if err != nil {
		return 0
	}
	return len(b)
}

func itemSliceBytes(items []map[string]any) int {
	if len(items) == 0 {
		return 0
	}
	// +1 accounts for the comma separator when appended to an existing slice.
	return jsonByteLen(items) + 1
}

// clampEntryBytes shrinks string payloads inside an oversized first entry so
// the page's final marshaled JSON never exceeds maxSeqReadBytes.
func clampEntryBytes(items []map[string]any, budget int) {
	fields := []string{"text", "output", "arguments"}
	for itemSliceBytes(items) > budget {
		var (
			bestItem map[string]any
			bestKey  string
			bestLen  int
		)
		for _, m := range items {
			for _, k := range fields {
				if s, ok := m[k].(string); ok && len(s) > bestLen {
					bestItem, bestKey, bestLen = m, k, len(s)
				}
			}
		}
		if bestItem == nil || bestLen == 0 {
			return
		}
		excess := itemSliceBytes(items) - budget
		s := bestItem[bestKey].(string)
		// Trim proportional UTF-8 runes (at least 1 rune per step).
		runes := []rune(s)
		drop := max(len(runes)*excess/max(len(s), 1), 1)
		if drop >= len(runes) {
			drop = len(runes) - 1
		}
		if drop <= 0 {
			if _, hasLen := bestItem[bestKey+"Length"]; !hasLen {
				bestItem[bestKey+"Length"] = utf8.RuneCountInString(s)
			}
			bestItem[bestKey] = ""
			bestItem[bestKey+"Truncated"] = true
			continue
		}
		keep := len(runes) - drop
		if _, hasLen := bestItem[bestKey+"Length"]; !hasLen {
			bestItem[bestKey+"Length"] = utf8.RuneCountInString(s)
		}
		bestItem[bestKey] = string(runes[:keep])
		bestItem[bestKey+"Truncated"] = true
	}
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
				t.Status, t.Error = "failed", failure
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
