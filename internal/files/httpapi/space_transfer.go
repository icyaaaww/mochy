package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/mochyai/mochy/internal/files/domain"
)

type spaceCommitRequest struct {
	ObjectIDs []string `json:"object_ids"`
}

type spaceCommitResponse struct {
	Files []fileOut `json:"files"`
}

func flattenHeaders(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for k := range h {
		out[k] = h.Get(k)
	}
	return out
}

func transferMode(publicReachable bool, signedURL string) string {
	if publicReachable && !strings.HasPrefix(signedURL, "/api/blob/") {
		return "direct"
	}
	return "proxy"
}

func (d *deps) spaceCommitUpload(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxPlanBody)
	var req spaceCommitRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidInput, "invalid JSON body: "+err.Error())
		return
	}
	if len(req.ObjectIDs) == 0 || len(req.ObjectIDs) > domain.MaxPlanItems {
		writeError(w, http.StatusBadRequest, codeInvalidInput, fmt.Sprintf("1-%d object IDs are required", domain.MaxPlanItems))
		return
	}
	ids := make([]domain.ObjectID, 0, len(req.ObjectIDs))
	for _, raw := range req.ObjectIDs {
		id, err := domain.ParseObjectID(strings.TrimSpace(raw))
		if err != nil {
			writeError(w, http.StatusBadRequest, codeInvalidInput, "valid object_id is required")
			return
		}
		ids = append(ids, id)
	}
	views, err := d.space.CommitEntryUploads(r.Context(), p.Owner, ids)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		writeError(w, http.StatusNotFound, "object_not_found", "upload not found")
		return
	case errors.Is(err, domain.ErrObjectExpired):
		writeError(w, http.StatusGone, "upload_expired", "upload has expired")
		return
	case errors.Is(err, domain.ErrProtectedPrefix):
		writeError(w, http.StatusForbidden, "protected_prefix", err.Error())
		return
	case errors.Is(err, domain.ErrContentMismatch), errors.Is(err, domain.ErrObjectNotReady), errors.Is(err, domain.ErrObjectMisbound):
		writeError(w, http.StatusBadRequest, codeInvalidInput, err.Error())
		return
	case errors.Is(err, domain.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, codeTooLarge, err.Error())
		return
	case errors.Is(err, domain.ErrVersionConflict):
		writeError(w, http.StatusConflict, "version_conflict", err.Error())
		return
	case err != nil:
		d.log.ErrorContext(r.Context(), "files/httpapi: space commit upload", "err", err)
		writeError(w, http.StatusInternalServerError, codeUploadFailed, "failed to commit upload")
		return
	}
	files := make([]fileOut, len(views))
	for i, v := range views {
		files[i] = entryOut(p.Owner, v)
	}
	writeJSON(w, http.StatusOK, spaceCommitResponse{Files: files})
}
