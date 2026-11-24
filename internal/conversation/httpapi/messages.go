package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/tool"
)

type contextStartJSON struct {
	No  int64  `json:"no"`
	UID string `json:"uid,omitempty"`
}

type siblingOptionJSON struct {
	No       int64           `json:"no"`
	BranchID kernel.BranchID `json:"branch_id"`
}

type siblingsJSON struct {
	Current int                 `json:"current"`
	Total   int                 `json:"total"`
	Options []siblingOptionJSON `json:"options"`
}

type messagePartJSON struct {
	T         string          `json:"t"`
	Text      string          `json:"text,omitempty"`
	Signature string          `json:"sig,omitempty"`
	Key       string          `json:"key,omitempty"`
	URL       string          `json:"url,omitempty"`
	Name      string          `json:"name,omitempty"`
	Mime      string          `json:"mime,omitempty"`
	Data      string          `json:"data,omitempty"`
	CallID    string          `json:"call,omitempty"`
	Args      string          `json:"args,omitempty"`
	Index     *int            `json:"idx,omitempty"`
	Status    wire.ToolStatus `json:"status,omitempty"`
	Spill     *tool.SpillRef  `json:"spill,omitempty"`
	File      *tool.FileState `json:"file,omitzero"`
}

// messageNodeJSON is wire.Node.Public() with image parts carrying their
// signed URL or inlined base64 bytes for display alongside the durable key,
// and View, what the server's rules say about showing the node.
type messageNodeJSON struct {
	ID           kernel.NodeID      `json:"id"`
	Role         wire.Role          `json:"role"`
	Parts        []messagePartJSON  `json:"parts,omitempty"`
	Origin       wire.Origin        `json:"origin,omitzero"`
	Annotations  wire.Annotations   `json:"annotations,omitzero"`
	Extras       wire.Extras        `json:"extras,omitzero"`
	Notices      []tool.FileNotice  `json:"notices,omitempty"`
	Incomplete   bool               `json:"incomplete,omitempty"`
	Superseded   bool               `json:"superseded,omitempty"`
	ClientID     string             `json:"client_id,omitempty"`
	ContinuesRun bool               `json:"continues_run,omitempty"`
	Usage        *wire.TokenUsage   `json:"usage,omitempty"`
	FinishReason string             `json:"finish_reason,omitempty"`
	ReasoningMs  int64              `json:"reasoning_ms,omitempty"`
	Timing       wire.ContentTiming `json:"timing,omitzero"`
	Display      json.RawMessage    `json:"display,omitempty"`
	// View is written even when empty: that is how a client tells a
	// server that sends it from one that does not.
	View nodeViewJSON `json:"view"`
}

// nodeViewJSON is how a client shows a node: UID is the id it knows the
// message by, Notice marks a delivered notice, shown as a notice and not
// as a message, and InboxSeq the inbox item a user node delivered.
type nodeViewJSON struct {
	UID      string `json:"uid,omitempty"`
	Notice   bool   `json:"notice,omitempty"`
	InboxSeq int64  `json:"inbox_seq,omitempty"`
}

type rowJSON struct {
	No           int64           `json:"no"`
	ParentNo     int64           `json:"parent_no"`
	BranchID     kernel.BranchID `json:"branch_id"`
	CreatedAt    string          `json:"created_at"`
	StartsBranch bool            `json:"starts_branch"`
	Siblings     *siblingsJSON   `json:"siblings,omitempty"`
	Node         messageNodeJSON `json:"node"`
}

type branchMessagesJSON struct {
	BranchID         kernel.BranchID   `json:"branch_id"`
	TreeID           kernel.TreeID     `json:"tree_id"`
	Messages         []rowJSON         `json:"messages"`
	ContextStart     *contextStartJSON `json:"context_start"`
	InstructionsHash string            `json:"instructions_hash,omitempty"`
}

type treeBranchMessagesJSON struct {
	BranchID kernel.BranchID `json:"branch_id"`
	Messages []rowJSON       `json:"messages"`
}

type treeMessagesJSON struct {
	TreeID   kernel.TreeID            `json:"tree_id"`
	Branches []treeBranchMessagesJSON `json:"branches"`
}

// branchMessages serves GET /branches/{id}/messages: the branch's visible path
// with sibling options, context start, and signed/inlined image parts.
// A foreign branch is 403; a missing, deleted or malformed id is 404.
func (h *handler) branchMessages(w http.ResponseWriter, r *http.Request) {
	o, ok := owner(w, r)
	if !ok {
		return
	}
	b, err := kernel.ParseID[kernel.BranchID](r.PathValue("id"))
	if err != nil {
		h.writeError(w, r, domain.ErrBranchNotFound)
		return
	}
	var (
		treeID kernel.TreeID
		hist   domain.History
	)
	err = h.reads.View(r.Context(), func(ctx context.Context, rd app.Reads) error {
		st, err := app.BranchStatusOf(ctx, rd, b)
		if err != nil {
			return err
		}
		if st.Deleted {
			return domain.ErrBranchDeleted
		}
		if st.Owner != o {
			return domain.ErrForbidden
		}
		treeID = st.Tree
		hist, err = app.NewReadBranchRows(rd.Branches()).Do(ctx, o, b)
		return err
	})
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	rows := h.encodeRows(r.Context(), o, hist.Rows)
	var cs *contextStartJSON
	if hist.ContextStart != 0 {
		cs = &contextStartJSON{No: hist.ContextStart}
		for _, row := range hist.Rows {
			if row.No == hist.ContextStart {
				cs.UID = wire.NodeUID(row.Node)
				break
			}
		}
	}
	writeJSON(w, http.StatusOK, branchMessagesJSON{
		BranchID:         b,
		TreeID:           treeID,
		Messages:         rows,
		ContextStart:     cs,
		InstructionsHash: hist.InstructionsHash,
	})
}

// treeMessages serves GET /trees/{id}/messages: every live branch's visible
// messages of the tree named by either a tree id or one of its branch ids,
// grouped by live branch in one round-trip.
func (h *handler) treeMessages(w http.ResponseWriter, r *http.Request) {
	o, ok := owner(w, r)
	if !ok {
		return
	}
	rawID, err := kernel.ParseID[kernel.TreeID](r.PathValue("id"))
	if err != nil {
		h.writeError(w, r, domain.ErrTreeNotFound)
		return
	}
	var (
		treeID kernel.TreeID
		rows   []domain.Row
	)
	err = h.reads.View(r.Context(), func(ctx context.Context, rd app.Reads) error {
		t, err := rd.Trees().Get(ctx, rawID)
		if err == nil {
			if t.Deleted() {
				return domain.ErrTreeDeleted
			}
			if t.Owner() != o {
				return domain.ErrForbidden
			}
			treeID = t.ID()
			rows, err = app.NewReadTreeRows(rd.Trees(), rd.Branches()).Do(ctx, o, t.ID())
			return err
		}
		if !errors.Is(err, domain.ErrTreeNotFound) {
			return err
		}
		b := kernel.BranchID(rawID)
		st, err := app.BranchStatusOf(ctx, rd, b)
		if err != nil {
			return err
		}
		if st.Deleted {
			return domain.ErrBranchDeleted
		}
		if st.Owner != o {
			return domain.ErrForbidden
		}
		treeID = st.Tree
		rows, err = app.NewReadBranchTreeRows(rd.Branches()).Do(ctx, o, b)
		return err
	})
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	encoded := h.encodeRows(r.Context(), o, rows)
	writeJSON(w, http.StatusOK, treeMessagesJSON{
		TreeID:   treeID,
		Branches: groupTreeBranches(encoded),
	})
}

func (h *handler) encodeRows(ctx context.Context, owner kernel.OwnerID, rows []domain.Row) []rowJSON {
	out := make([]rowJSON, len(rows))
	for i, row := range rows {
		out[i] = rowJSON{
			No:           row.No,
			ParentNo:     row.ParentNo,
			BranchID:     row.Branch,
			CreatedAt:    formatRowTime(row.At),
			StartsBranch: row.StartsBranch,
			Siblings:     siblingsOf(row.Siblings),
			Node:         h.encodeNode(ctx, owner, row.Node),
		}
	}
	return out
}

func (h *handler) encodeNode(ctx context.Context, owner kernel.OwnerID, n wire.Node) messageNodeJSON {
	pub := n.Public()
	var parts []messagePartJSON
	if len(pub.Parts) > 0 {
		parts = make([]messagePartJSON, 0, len(pub.Parts))
		for _, p := range pub.Parts {
			parts = append(parts, h.encodePart(ctx, owner, p))
		}
	}
	return messageNodeJSON{
		ID:           pub.ID,
		Role:         pub.Role,
		Parts:        parts,
		Origin:       pub.Origin,
		Annotations:  pub.Annotations,
		Extras:       pub.Extras,
		Notices:      pub.Notices,
		Incomplete:   pub.Incomplete,
		Superseded:   pub.Superseded,
		ClientID:     pub.ClientID,
		ContinuesRun: pub.ContinuesRun,
		Usage:        pub.Usage,
		FinishReason: pub.FinishReason,
		ReasoningMs:  pub.ReasoningMs,
		Timing:       pub.Timing,
		Display:      pub.Display,
		View:         viewOf(n),
	}
}

// viewOf is the view of n by the server's rules.
func viewOf(n wire.Node) nodeViewJSON {
	v := nodeViewJSON{UID: wire.NodeUID(n)}
	if n.Role == wire.RoleUser {
		v.Notice = wire.IsNotice(n.Display)
		if seq, ok := wire.InboxSeq(n.ClientID); ok {
			v.InboxSeq = seq
		}
	}
	return v
}

func (h *handler) encodePart(ctx context.Context, owner kernel.OwnerID, p wire.Part) messagePartJSON {
	switch v := p.(type) {
	case wire.Text:
		return messagePartJSON{T: "text", Text: v.Text}
	case wire.Reasoning:
		return messagePartJSON{T: "reasoning", Text: v.Text, Signature: v.Signature}
	case wire.Image:
		return h.encodeImagePart(ctx, owner, v)
	case wire.File:
		return messagePartJSON{T: "file", Key: v.Key, Name: v.Name, Mime: v.Mime}
	case wire.ToolCall:
		return messagePartJSON{T: "tool_call", CallID: v.CallID, Name: v.Name, Args: v.Args, Index: v.Index}
	case wire.ToolResult:
		return messagePartJSON{
			T:      "tool_result",
			CallID: v.CallID,
			Name:   v.Name,
			Status: v.Status,
			Text:   v.Content,
			Spill:  v.Spill,
			File:   v.File,
		}
	default:
		return messagePartJSON{}
	}
}

// encodeImagePart keeps the durable blob key and attaches either inline base64
// bytes (when the deployment does not serve public signed URLs) or a signed
// GET URL. An unreadable image falls back to a signed URL; an unsignable image
// keeps its key without url or data.
func (h *handler) encodeImagePart(ctx context.Context, owner kernel.OwnerID, img wire.Image) messagePartJSON {
	key := img.Key
	if stripped, ok := msg.BlobKey(key); ok {
		key = stripped
	}
	out := messagePartJSON{T: "image", Key: key, Mime: img.Mime, Data: img.Data}
	if key == "" || h.files == nil {
		return out
	}
	out.Data = ""
	data, err := h.files.HistoryBytes(ctx, owner, key)
	if err != nil {
		h.log.WarnContext(ctx, "conversation/httpapi: inline image", "key", key, "err", err)
	} else if data != nil {
		out.Data = base64.StdEncoding.EncodeToString(data)
		return out
	}
	signed, err := h.files.Sign(ctx, owner, key)
	if err != nil {
		h.log.WarnContext(ctx, "conversation/httpapi: sign image", "key", key, "err", err)
		return out
	}
	out.URL = signed.URL
	return out
}

func siblingsOf(s *domain.Siblings) *siblingsJSON {
	if s == nil {
		return nil
	}
	opts := make([]siblingOptionJSON, len(s.Options))
	for i, o := range s.Options {
		opts[i] = siblingOptionJSON{No: o.No, BranchID: o.Branch}
	}
	return &siblingsJSON{Current: s.Current, Total: s.Total, Options: opts}
}

func groupTreeBranches(rows []rowJSON) []treeBranchMessagesJSON {
	out := make([]treeBranchMessagesJSON, 0)
	idx := make(map[kernel.BranchID]int)
	for _, r := range rows {
		i, ok := idx[r.BranchID]
		if !ok {
			i = len(out)
			idx[r.BranchID] = i
			out = append(out, treeBranchMessagesJSON{BranchID: r.BranchID, Messages: []rowJSON{}})
		}
		out[i].Messages = append(out[i].Messages, r)
	}
	return out
}

func formatRowTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}
