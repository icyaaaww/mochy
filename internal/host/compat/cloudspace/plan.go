package cloudspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
)

type folderRequest struct {
	Path string `json:"path"`
}

// createFolder makes the cleaned path a folder (old createFolder).
func (d *deps) createFolder(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req folderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	rel := filesdomain.CleanDir(req.Path)
	if rel == "" {
		fail(w, http.StatusBadRequest, "path is required")
		return
	}
	fp, err := filesdomain.ParsePath(rel)
	if err == nil {
		err = d.space.MakeFolder(r.Context(), p.Owner, fp)
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "failed to create folder: "+err.Error())
		return
	}
	kit.JSON(w, http.StatusCreated, folderOut(p.Owner, rel))
}

// deleteFolder removes everything below a folder (old deleteFolder).
func (d *deps) deleteFolder(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	rel, err := decodeKey(p.Owner, r.PathValue("id"))
	switch {
	case errors.Is(err, errBadID):
		fail(w, http.StatusBadRequest, err.Error())
		return
	case err != nil:
		fail(w, http.StatusForbidden, err.Error())
		return
	}
	dir, err := filesdomain.ParseDir(rel)
	if err == nil && dir.IsRoot() {
		err = filesdomain.ErrInvalidPath
	}
	if err == nil {
		err = d.space.DeleteTree(r.Context(), p.Owner, dir)
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "failed to delete some objects: "+err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// The old upload plan bounds: a JSON body of about 1000 entries with long
// paths, and an object key's length.
const (
	maxPlanBody = 2 << 20
	maxKeyBytes = 1024
)

type planFile struct {
	Rel         string `json:"rel"`
	Size        int64  `json:"size"`
	MD5         string `json:"md5,omitempty"`
	ContentType string `json:"content_type,omitempty"`
}

type planRequest struct {
	Path  string     `json:"path"`
	Files []planFile `json:"files"`
}

// The old entry statuses.
const (
	planUpload    = "upload"
	planUnchanged = "unchanged"
	planRejected  = "rejected"
)

type planEntry struct {
	Rel         string `json:"rel"`
	Status      string `json:"status"`
	S3Key       string `json:"s3_key,omitempty"`
	UploadURL   string `json:"upload_url,omitempty"`
	ContentType string `json:"content_type,omitempty"` // the PUT must send it as Content-Type
	Error       string `json:"error,omitempty"`
}

type planResponse struct {
	Files     []planEntry `json:"files"`
	ExpiresIn int         `json:"expires_in"`
}

// uploadPlan answers, for each file the browser means to upload, unchanged
// (the same size and MD5 is stored), rejected with why, or the URL to PUT
// it to (old uploadPlan). The PUT goes to this server with a signed grant,
// as the old client sends no SHA-256 for object storage to check.
func (d *deps) uploadPlan(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxPlanBody)
	var req planRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apiError(w, http.StatusBadRequest, "invalid_input", "invalid JSON body: "+err.Error())
		return
	}
	if len(req.Files) == 0 || len(req.Files) > filesdomain.MaxPlanItems {
		apiError(w, http.StatusBadRequest, "invalid_input", fmt.Sprintf("files must contain 1-%d entries", filesdomain.MaxPlanItems))
		return
	}
	base := strings.Trim(req.Path, "/")
	if base != "" {
		if _, err := filesdomain.ParsePath(base); err != nil {
			apiError(w, http.StatusBadRequest, "invalid_path", "invalid path")
			return
		}
	}
	out := make([]planEntry, len(req.Files))
	var items []filesdomain.ManifestItem
	var at []int
	for i, f := range req.Files {
		out[i] = planEntry{Rel: f.Rel, Status: planRejected}
		rel := f.Rel
		if base != "" {
			rel = base + "/" + f.Rel
		}
		_, pathErr := filesdomain.ParsePath(rel)
		sum, err := filesdomain.ParseMD5(f.MD5)
		switch {
		case pathErr != nil || strings.HasPrefix(f.Rel, "/"):
			out[i].Error = "invalid path"
		case f.Size < 0 || f.Size > d.maxSize:
			out[i].Error = fmt.Sprintf("file too large: max %d bytes", d.maxSize)
		case err != nil:
			out[i].Error = "md5 must be 32 hex characters"
		case len(keyOf(p.Owner, rel)) > maxKeyBytes:
			out[i].Error = "path too long"
		default:
			ct := f.ContentType
			if ct == "" {
				ct = "application/octet-stream"
			}
			items = append(items, filesdomain.ManifestItem{Path: rel, Size: f.Size, MD5: sum, MediaType: ct})
			at = append(at, i)
		}
	}
	if len(items) > 0 {
		plans, err := d.space.PlanServerUpload(r.Context(), p.Owner, items)
		if err != nil {
			d.log.ErrorContext(r.Context(), "compat/cloudspace: upload plan", "err", err)
			apiError(w, http.StatusInternalServerError, "storage_error", err.Error())
			return
		}
		for j, pl := range plans {
			out[at[j]] = planOut(p.Owner, req.Files[at[j]].Rel, items[j], pl)
		}
	}
	kit.JSON(w, http.StatusOK, planResponse{Files: out, ExpiresIn: int(d.space.GrantTTL() / time.Second)})
}

// planOut is one decided item as the old entry.
func planOut(owner kernel.OwnerID, rel string, it filesdomain.ManifestItem, pl filesapp.ServerPlan) planEntry {
	e := planEntry{Rel: rel, S3Key: keyOf(owner, it.Path)}
	switch pl.Item.Verdict {
	case filesdomain.Unchanged:
		e.Status = planUnchanged
	case filesdomain.Upload:
		e.Status, e.UploadURL, e.ContentType = planUpload, PutPath+pl.Grant, it.MediaType
	default:
		e.Status, e.S3Key, e.Error = planRejected, "", rejection(pl.Item.Reason)
	}
	return e
}

// rejection is the old error text of a refused item.
func rejection(err error) string {
	switch {
	case errors.Is(err, filesdomain.ErrTooLarge):
		return "file too large"
	case errors.Is(err, filesdomain.ErrProtectedPrefix), errors.Is(err, filesdomain.ErrNotFound):
		return "access denied"
	}
	return "invalid path"
}

// putGranted stores the body of an upload the plan granted, over whatever
// the path held.
func (d *deps) putGranted(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, d.maxSize)
	_, err := d.space.PutGranted(r.Context(), r.PathValue("grant"), r.Header.Get("Content-Type"), r.Body)
	switch {
	case errors.Is(err, filesapp.ErrBadGrant):
		http.Error(w, "invalid or expired upload URL", http.StatusForbidden)
	case errors.Is(err, filesdomain.ErrTooLarge), errors.As(err, new(*http.MaxBytesError)):
		http.Error(w, fmt.Sprintf("file too large: max %d bytes", d.maxSize), http.StatusRequestEntityTooLarge)
	case errors.Is(err, io.ErrUnexpectedEOF):
		// The client went away mid-body: nothing was stored, and it is not a fault here.
		http.Error(w, "incomplete upload", http.StatusBadRequest)
	case err != nil:
		d.log.ErrorContext(r.Context(), "compat/cloudspace: granted upload", "err", err)
		http.Error(w, "upload failed", http.StatusInternalServerError)
	default:
		w.WriteHeader(http.StatusOK)
	}
}
