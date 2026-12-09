package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/resourceuri"
)

// An attachment:/<node_id>/<n> reference a model writes in its text shows
// the image it names only when that image is on the writer's own path
// (app.RowAttachments). The messages endpoints resolve them from the rows
// they already read; the resolve endpoint refreshes them on a branch once
// their URLs expire (app.Service.ResolveAttachments). Both answer with
// resolvedAttachmentJSON, keyed by the reference written lower case, and
// leave out what does not resolve.

// resolvedAttachmentJSON is what one reference shows: the stored image, its
// preview (Data only in history, within the response's inline budget), the
// original a scaled copy was made from, the key that merges every
// occurrence of the picture (wire.ImageOriginKey), and the seconds its URL
// still has.
type resolvedAttachmentJSON struct {
	Key       string `json:"key"`
	Mime      string `json:"mime"`
	URL       string `json:"url,omitempty"`
	Data      string `json:"data,omitempty"`
	SourceRef string `json:"source_ref,omitempty"`
	OriginKey string `json:"origin_key"`
	ExpiresIn *int   `json:"expires_in,omitempty"`
}

func (h *handler) resolved(ctx context.Context, owner kernel.OwnerID, img wire.Image, originKey string, inlineRemaining *int64) resolvedAttachmentJSON {
	p := h.preview(ctx, owner, img.Key, inlineRemaining)
	return resolvedAttachmentJSON{
		Key:       img.Key,
		Mime:      img.Mime,
		URL:       p.url,
		Data:      p.data,
		SourceRef: img.SourceRef.Format(),
		OriginKey: originKey,
		ExpiresIn: p.expiresIn,
	}
}

// resolvedByRef is found as a messages response shows it: keyed by the
// reference written lower case, nil when nothing resolved.
func (h *handler) resolvedByRef(ctx context.Context, owner kernel.OwnerID, found []app.ResolvedAttachment, inlineRemaining *int64) map[string]resolvedAttachmentJSON {
	if len(found) == 0 {
		return nil
	}
	out := make(map[string]resolvedAttachmentJSON, len(found))
	for _, a := range found {
		out[a.Ref.Format()] = h.resolved(ctx, owner, a.Image, a.OriginKey, inlineRemaining)
	}
	return out
}

// maxResolveRefs bounds the references of one resolve request; a client
// sends more in several.
const maxResolveRefs = 64

type resolveRequestJSON struct {
	Refs []string `json:"refs"`
}

type resolveResponseJSON struct {
	Resolved map[string]resolvedAttachmentJSON `json:"resolved"`
}

// resolveAttachments serves POST /branches/{id}/attachments/resolve: what
// each of 1..64 references resolves to on the branch's path, with a fresh
// URL. A reference that does not resolve, or is not an attachment
// reference at all, is left out. A foreign branch is 403; a missing,
// deleted or malformed one is 404.
func (h *handler) resolveAttachments(w http.ResponseWriter, r *http.Request) {
	o, ok := owner(w, r)
	if !ok {
		return
	}
	b, err := kernel.ParseID[kernel.BranchID](r.PathValue("id"))
	if err != nil {
		h.writeError(w, r, domain.ErrBranchNotFound)
		return
	}
	var req resolveRequestJSON
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		h.writeError(w, r, fmt.Errorf("%w: %v", errBadRequest, err))
		return
	}
	if len(req.Refs) == 0 || len(req.Refs) > maxResolveRefs {
		h.writeError(w, r, fmt.Errorf("%w: refs: want 1..%d, got %d", errBadRequest, maxResolveRefs, len(req.Refs)))
		return
	}
	found, err := h.reads.ResolveAttachments(r.Context(), o, b, attachmentRefs(req.Refs))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	if err := h.requireVisibleBranch(r.Context(), o, b); err != nil {
		h.writeError(w, r, err)
		return
	}
	out := resolveResponseJSON{Resolved: h.resolvedByRef(r.Context(), o, found, nil)}
	if out.Resolved == nil {
		out.Resolved = map[string]resolvedAttachmentJSON{}
	}
	writeJSON(w, http.StatusOK, out)
}

// attachmentRefs are the attachment references among raw, each once.
func attachmentRefs(raw []string) []resourceuri.AttachmentRef {
	var out []resourceuri.AttachmentRef
	seen := make(map[resourceuri.AttachmentRef]bool, len(raw))
	for _, s := range raw {
		p, err := resourceuri.Parse(s)
		if err != nil || p.Kind != resourceuri.KindAttachment || seen[p.Attachment] {
			continue
		}
		seen[p.Attachment] = true
		out = append(out, p.Attachment)
	}
	return out
}
