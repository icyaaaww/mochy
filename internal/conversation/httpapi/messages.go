package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/resourceuri"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/tool"
)

type contextStartJSON struct {
	No      int64  `json:"no"`
	UID     string `json:"uid,omitempty"`
	Summary string `json:"summary,omitempty"`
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

// messagePartJSON is a part in its stored shape (wire.PartJSON), an image
// with its preview (a fetchable URL, or its bytes as Data) and its
// references written out: the stored source and quoted objects are never
// shown as they are stored.
type messagePartJSON struct {
	wire.PartJSON
	URL string `json:"url,omitempty"`
	// Ref is a stored image's own attachment reference, none for an image
	// kept only inline.
	Ref string `json:"ref,omitempty"`
	// SourceRef is the original a scaled copy was made from, QuotedRef the
	// image a user quoted.
	SourceRef string `json:"source_ref,omitempty"`
	QuotedRef string `json:"quoted_ref,omitempty"`
	// OriginKey merges every occurrence of one picture (wire.ImageOriginKey).
	OriginKey string `json:"origin_key,omitempty"`
	// Deleted is true when the user deleted the underlying file and revoked this attachment.
	Deleted bool `json:"deleted,omitempty"`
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
// as a message, InboxSeq the inbox item a user node delivered, and
// ResolvedAttachments what the attachment references in an assistant
// node's text show, by reference (app.RowAttachments).
type nodeViewJSON struct {
	UID                 string                            `json:"uid,omitempty"`
	Notice              bool                              `json:"notice,omitempty"`
	InboxSeq            int64                             `json:"inbox_seq,omitempty"`
	ResolvedAttachments map[string]resolvedAttachmentJSON `json:"resolved_attachments,omitempty"`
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

const (
	defaultMessagesLimit = 50
	maxMessagesLimit     = 200
)

type messagesPage struct {
	paged  bool
	limit  int
	before int64
}

// The part of the visible path preceding the tail page. The boundary
// stays fixed when older messages are prepended on the client.
type usageBeforeJSON struct {
	BeforeNo        int64 `json:"before_no"`
	Input           int64 `json:"input"`
	Output          int64 `json:"output"`
	CacheRead       int64 `json:"cache_read"`
	GeneratedImages int   `json:"generated_images,omitempty"`
	Rounds          int   `json:"rounds"`
}

func usageBefore(rows []domain.Row, start int) *usageBeforeJSON {
	if start == 0 {
		return nil
	}
	total := usageBeforeJSON{BeforeNo: rows[start].No}
	for i := range rows[:start] {
		node := &rows[i].Node
		u := node.Usage
		if node.Role != wire.RoleAssistant || u == nil || (u.Input <= 0 && u.Output <= 0 && u.GeneratedImages <= 0) {
			continue
		}
		total.Input += max(0, u.Input)
		total.Output += max(0, u.Output)
		total.CacheRead += max(0, u.CacheRead)
		total.GeneratedImages += max(0, u.GeneratedImages)
		total.Rounds++
	}
	if total.Rounds == 0 {
		return nil
	}
	return &total
}

type branchMessagesJSON struct {
	UsageBefore      *usageBeforeJSON         `json:"usage_before,omitempty"`
	BranchID         kernel.BranchID          `json:"branch_id"`
	TreeID           kernel.TreeID            `json:"tree_id"`
	Messages         []rowJSON                `json:"messages"`
	More             bool                     `json:"more,omitempty"`
	ContextStart     *contextStartJSON        `json:"context_start"`
	InstructionsHash string                   `json:"instructions_hash,omitempty"`
	EpochHasMemory   bool                     `json:"epoch_has_memory,omitempty"`
	ContextNotices   []runevent.ContextNotice `json:"context_notices,omitempty"`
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
// Optional query params limit (positive int, capped at 200) and before
// (positive message no) return a bottom-anchored window; when neither is given
// every row is returned and more is omitted. A foreign branch is 403; a
// missing, deleted or malformed id is 404; invalid query params are 400.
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
	page, err := parseMessagesPage(r)
	if err != nil {
		h.writeError(w, r, err)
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
	if err := h.requireVisibleBranch(r.Context(), o, b); err != nil {
		h.writeError(w, r, err)
		return
	}
	start, end, more := sliceRowWindow(hist.Rows, page)
	rows := h.encodeRowWindow(r.Context(), o, hist.Rows, start, end)
	var cs *contextStartJSON
	if hist.ContextStart != 0 {
		cs = &contextStartJSON{No: hist.ContextStart, Summary: hist.ContextSummary}
		for _, row := range hist.Rows {
			if row.No == hist.ContextStart {
				cs.UID = wire.NodeUID(row.Node)
				break
			}
		}
	}
	var prefix *usageBeforeJSON
	if page.before == 0 {
		prefix = usageBefore(hist.Rows, start)
	}
	writeJSON(w, http.StatusOK, branchMessagesJSON{
		UsageBefore:      prefix,
		BranchID:         b,
		TreeID:           treeID,
		Messages:         rows,
		More:             more,
		ContextStart:     cs,
		InstructionsHash: hist.InstructionsHash,
		EpochHasMemory:   hist.EpochHasMemory,
		ContextNotices:   encodeContextNotices(windowNotices(hist.ContextNotices, hist.Rows, start, end)),
	})
}

func parseMessagesPage(r *http.Request) (messagesPage, error) {
	q := r.URL.Query()
	var p messagesPage
	if q.Has("limit") {
		s := q.Get("limit")
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			return messagesPage{}, fmt.Errorf("%w: limit %q", errBadRequest, s)
		}
		if n > maxMessagesLimit {
			n = maxMessagesLimit
		}
		p.paged = true
		p.limit = n
	}
	if q.Has("before") {
		s := q.Get("before")
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n <= 0 {
			return messagesPage{}, fmt.Errorf("%w: before %q", errBadRequest, s)
		}
		p.paged = true
		p.before = n
	}
	if p.paged && p.limit == 0 {
		p.limit = defaultMessagesLimit
	}
	return p, nil
}

// sliceRowWindow returns the half-open index range [start, end) of rows
// selected by page and whether older rows exist before start.
// rows must be ordered by ascending Row.No.
func sliceRowWindow(rows []domain.Row, page messagesPage) (start, end int, more bool) {
	end = len(rows)
	if !page.paged {
		return 0, end, false
	}
	if page.before > 0 {
		end = sort.Search(len(rows), func(i int) bool { return rows[i].No >= page.before })
	}
	if end > page.limit {
		return end - page.limit, end, true
	}
	return 0, end, false
}

// windowNotices keeps the notices a client places inside rows[start:end]:
// a notice goes after the last row numbered at or below its AfterNo, so the
// first page also takes those before every row and the last page those after
// its last row. Pages then carry disjoint notices.
func windowNotices(ns []domain.SkillUpdateNotice, rows []domain.Row, start, end int) []domain.SkillUpdateNotice {
	if start == end && len(rows) > 0 {
		return nil
	}
	var out []domain.SkillUpdateNotice
	for _, n := range ns {
		if start > 0 && n.AfterNo < rows[start].No {
			continue
		}
		if end < len(rows) && n.AfterNo >= rows[end].No {
			continue
		}
		out = append(out, n)
	}
	return out
}

func encodeContextNotices(ns []domain.SkillUpdateNotice) []runevent.ContextNotice {
	if len(ns) == 0 {
		return nil
	}
	out := make([]runevent.ContextNotice, len(ns))
	for i, n := range ns {
		out[i] = runevent.ContextNotice{
			ID:        n.ID,
			Kind:      runevent.ContextNoticeSkillUpdate,
			AfterNo:   n.AfterNo,
			CreatedAt: formatRowTime(n.At),
			Skills: &runevent.SkillChanges{
				Added:   n.Added,
				Updated: n.Updated,
				Removed: n.Removed,
			},
			Text: n.Text,
		}
	}
	return out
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
	if err := h.requireVisibleTree(r.Context(), o, treeID); err != nil {
		h.writeError(w, r, err)
		return
	}
	encoded := h.encodeRows(r.Context(), o, rows)
	writeJSON(w, http.StatusOK, treeMessagesJSON{
		TreeID:   treeID,
		Branches: groupTreeBranches(encoded),
	})
}

// encodeRows is rows as history shows them, each assistant row with what
// the references in its text reach (app.RowAttachments).
func (h *handler) encodeRows(ctx context.Context, owner kernel.OwnerID, rows []domain.Row) []rowJSON {
	return h.encodeRowWindow(ctx, owner, rows, 0, len(rows))
}

// encodeRowWindow encodes rows[start:end] while resolving image origins and
// attachment references against the full rows slice.
func (h *handler) encodeRowWindow(ctx context.Context, owner kernel.OwnerID, rows []domain.Row, start, end int) []rowJSON {
	if start >= end {
		return []rowJSON{}
	}
	out := make([]rowJSON, end-start)
	remaining := h.maxInlineBytes
	entries := make([]wire.PathEntry, len(rows))
	for i, row := range rows {
		entries[i] = wire.PathEntry{Entry: row.Node}
	}
	origin := wire.OriginLookup(entries)
	reached := app.RowAttachments(rows)
	for i := start; i < end; i++ {
		row := rows[i]
		out[i-start] = rowJSON{
			No:           row.No,
			ParentNo:     row.ParentNo,
			BranchID:     row.Branch,
			CreatedAt:    formatRowTime(row.At),
			StartsBranch: row.StartsBranch,
			Siblings:     siblingsOf(row.Siblings),
			Node:         h.encodeNode(ctx, owner, row.Branch, row.Node, &remaining, origin),
		}
		out[i-start].Node.View.ResolvedAttachments = h.resolvedByRef(ctx, owner, row.Branch, reached[i], &remaining)
	}
	return out
}

// encodeNode is n as history shows it; origin finds the originals of its
// scaled copies among the rows shown with it.
func (h *handler) encodeNode(ctx context.Context, owner kernel.OwnerID, branch kernel.BranchID, n wire.Node, inlineRemaining *int64,
	origin func(resourceuri.AttachmentRef) (string, bool)) messageNodeJSON {
	pub := n.Public()
	var parts []messagePartJSON
	if len(pub.Parts) > 0 {
		parts = make([]messagePartJSON, 0, len(pub.Parts))
		attach := wire.AttachmentIndices(pub.Parts)
		for i, p := range pub.Parts {
			if f, ok := p.(wire.File); ok && f.Internal {
				continue
			}
			refID := ""
			if attach[i] >= 0 && branch != "" {
				refID = filesdomain.FormatConvRefID(branch, pub.ID, attach[i])
			}
			out := h.encodePart(ctx, owner, refID, p, inlineRemaining)
			switch pt := p.(type) {
			case wire.Image:
				imageRefs(&out, pub.ID, attach[i], pt, origin)
			case wire.File:
				if pt.Key != "" {
					out.Ref = resourceuri.FormatAttachment(pub.ID, attach[i])
				}
			}
			parts = append(parts, out)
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

// imageRefs writes out the references of img, attachment idx of node, in
// place of its stored ones. An image kept only inline has none.
func imageRefs(out *messagePartJSON, node kernel.NodeID, idx int, img wire.Image,
	origin func(resourceuri.AttachmentRef) (string, bool)) {
	out.Source, out.Quoted = resourceuri.AttachmentRef{}, resourceuri.AttachmentRef{}
	if img.Key == "" {
		return
	}
	out.Ref = resourceuri.FormatAttachment(node, idx)
	out.SourceRef = img.SourceRef.Format()
	out.QuotedRef = img.QuotedRef.Format()
	out.OriginKey = wire.ImageOriginKey(node, idx, img, origin)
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

// encodePart is p in its stored shape, an image with its preview. Part is a
// closed set: EncodePart fails only on a type this server does not know,
// which shows as an empty part.
func (h *handler) encodePart(ctx context.Context, owner kernel.OwnerID, refID string, p wire.Part, inlineRemaining *int64) messagePartJSON {
	j, err := wire.EncodePart(p)
	if err != nil {
		h.log.WarnContext(ctx, "conversation/httpapi: encode part", "err", err)
		return messagePartJSON{}
	}
	out := messagePartJSON{PartJSON: j}
	switch pt := p.(type) {
	case wire.Image:
		if pt.Key != "" && h.isAttachmentDeleted(ctx, owner, refID, filesdomain.FileID(pt.FileID), pt.Key) {
			out.Deleted = true
			return out
		}
		h.previewImage(ctx, owner, &out, inlineRemaining)
	case wire.File:
		if pt.Key != "" && h.isAttachmentDeleted(ctx, owner, refID, filesdomain.FileID(pt.FileID), pt.Key) {
			out.Deleted = true
		}
	}
	return out
}

func (h *handler) isAttachmentDeleted(ctx context.Context, owner kernel.OwnerID, refID string, fileID filesdomain.FileID, key string) bool {
	if h.files == nil || key == "" {
		return false
	}
	err := h.files.Refs().CheckRefLive(ctx, owner, refID, fileID, key)
	return errors.Is(err, filesdomain.ErrObjectDeleted)
}

// previewImage keeps the durable blob key and attaches its preview.
func (h *handler) previewImage(ctx context.Context, owner kernel.OwnerID, out *messagePartJSON, inlineRemaining *int64) {
	if out.Key == "" || h.files == nil {
		return
	}
	p := h.preview(ctx, owner, out.Key, inlineRemaining)
	out.Data, out.URL = p.data, p.url
}

// preview is how a client shows a stored image: its bytes, or a signed URL
// and the whole seconds it still has (none when the store does not say).
type preview struct {
	data, url string
	expiresIn *int
}

// preview inlines the image at key as base64 when the deployment does not
// serve public signed URLs and it fits the response's remaining inline
// budget (nil: inline nothing), and signs a GET URL otherwise. An unreadable
// or over-budget image falls back to a signed URL; an unsignable image has
// neither.
func (h *handler) preview(ctx context.Context, owner kernel.OwnerID, key string, inlineRemaining *int64) preview {
	if key == "" || h.files == nil {
		return preview{}
	}
	if inlineRemaining != nil && *inlineRemaining > 0 {
		data, err := h.files.HistoryBytesBounded(ctx, owner, key, *inlineRemaining)
		if err != nil {
			h.log.WarnContext(ctx, "conversation/httpapi: inline image", "key", key, "err", err)
		} else if data != nil {
			*inlineRemaining -= int64(len(data))
			return preview{data: base64.StdEncoding.EncodeToString(data)}
		}
	}
	signed, err := h.files.Sign(ctx, owner, key)
	if err != nil {
		h.log.WarnContext(ctx, "conversation/httpapi: sign image", "key", key, "err", err)
		return preview{}
	}
	p := preview{url: signed.URL}
	if h.clock != nil && !signed.ExpiresAt.IsZero() {
		left := int(max(0, signed.ExpiresAt.Sub(h.clock.Now()).Seconds()))
		p.expiresIn = &left
	}
	return p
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
