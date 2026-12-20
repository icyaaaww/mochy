package cloudspace

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	envdomain "github.com/mochyai/mochy/internal/environment/domain"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
)

// fileOut is the old CloudFileResponse.
type fileOut struct {
	ID          string                `json:"id"`
	Name        string                `json:"name"`
	Path        string                `json:"path"`
	IsDir       bool                  `json:"is_dir"`
	Size        int64                 `json:"size"`
	ContentType string                `json:"content_type"`
	CreatedAt   string                `json:"created_at"`
	PreviewKind envdomain.PreviewKind `json:"preview_kind"`
	Previewable bool                  `json:"previewable"`
}

type listOut struct {
	Files       []fileOut `json:"files"`
	Total       int       `json:"total"`
	Limit       int       `json:"limit"`
	Offset      int       `json:"offset"`
	CurrentPath string    `json:"current_path"`
}

func dirOut(owner kernel.OwnerID, dir filesdomain.Path) fileOut {
	return fileOut{ID: encodeID(keyOf(owner, dir.String()+"/")), Name: dir.Base(), Path: dir.String() + "/", IsDir: true,
		PreviewKind: envdomain.PreviewUnsupported}
}

func entryOut(owner kernel.OwnerID, e filesdomain.EntryView) fileOut {
	pv := envdomain.PreviewFromName(e.Path.Base())
	return fileOut{ID: encodeID(keyOf(owner, e.Path.String())), Name: e.Path.Base(), Path: e.Path.String(), Size: e.Size,
		ContentType: pv.ContentType, CreatedAt: rfc3339(e.Modified), PreviewKind: pv.Kind, Previewable: pv.Previewable}
}

// intParam is the old parseIntParam: a missing, bad or negative value is def.
func intParam(r *http.Request, key string, def int) int {
	v, err := strconv.Atoi(r.URL.Query().Get(key))
	if err != nil || v < 0 {
		return def
	}
	return v
}

// listFiles is one directory, folders first and files newest first; with
// q, the files below it whose name holds q. A page is offset and limit.
func (d *deps) listFiles(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	limit := min(intParam(r, "limit", defaultPageSize), maxPageSize)
	offset := intParam(r, "offset", 0)
	current := browsePath(r.URL.Query().Get("path"))
	dir, err := filesdomain.ParseDir(current)
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	b, err := d.space.Browse(r.Context(), p.Owner, dir, r.URL.Query().Get("q"))
	if err != nil {
		d.log.ErrorContext(r.Context(), "compat/cloudspace: list", "err", err)
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	all := make([]fileOut, 0, len(b.Dirs)+len(b.Entries))
	for _, x := range b.Dirs {
		all = append(all, dirOut(p.Owner, x))
	}
	for _, e := range b.Entries {
		all = append(all, entryOut(p.Owner, e))
	}
	offset = min(offset, len(all))
	end := min(offset+limit, len(all))
	kit.JSON(w, http.StatusOK, listOut{Files: all[offset:end], Total: len(all), Limit: limit, Offset: offset, CurrentPath: current})
}

// uploadFile stores the multipart file field at the form's path under its
// cleaned name, over whatever was there (old uploadFile).
func (d *deps) uploadFile(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, d.maxSize)
	if err := r.ParseMultipartForm(d.maxSize); err != nil {
		if mbe := (*http.MaxBytesError)(nil); errors.As(err, &mbe) {
			fail(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("file too large: max %d bytes", d.maxSize))
			return
		}
		fail(w, http.StatusBadRequest, "failed to parse multipart form: "+err.Error())
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		fail(w, http.StatusBadRequest, "file field is required: "+err.Error())
		return
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		fail(w, http.StatusInternalServerError, "failed to read file: "+err.Error())
		return
	}
	name := filesdomain.CleanName(header.Filename)
	if name == "" {
		name = "uploaded_file"
	}
	rel := name
	if dir := filesdomain.CleanDir(r.FormValue("path")); dir != "" {
		rel = dir + "/" + name
	}
	ct := header.Header.Get("Content-Type")
	if ct == "" {
		ct = http.DetectContentType(data)
	}
	target, err := filesdomain.ParsePath(rel)
	if err == nil {
		_, err = d.space.Put(r.Context(), p.Owner, target, data, ct, nil)
	}
	if errors.Is(err, filesdomain.ErrTooLarge) {
		fail(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("file too large: max %d bytes", d.maxSize))
		return
	}
	if err != nil {
		d.log.ErrorContext(r.Context(), "compat/cloudspace: upload", "err", err)
		fail(w, http.StatusInternalServerError, "failed to upload to S3: "+err.Error())
		return
	}
	pv := envdomain.SniffStoredPreview(name, ct, data[:min(len(data), 512)])
	kit.JSON(w, http.StatusCreated, fileOut{ID: encodeID(keyOf(p.Owner, rel)), Name: name, Path: rel, Size: int64(len(data)),
		ContentType: pv.ContentType, CreatedAt: d.clock.Now().Format(time.RFC3339), PreviewKind: pv.Kind, Previewable: pv.Previewable})
}

// filePath decodes a file id the caller may use, answering the old
// errors itself; a folder's id is no file.
func (d *deps) filePath(w http.ResponseWriter, r *http.Request, p kernel.Principal) (filesdomain.Path, bool) {
	rel, err := decodeKey(p.Owner, r.PathValue("id"))
	switch {
	case errors.Is(err, errBadID):
		fail(w, http.StatusBadRequest, err.Error())
		return filesdomain.Path{}, false
	case err != nil:
		fail(w, http.StatusForbidden, err.Error())
		return filesdomain.Path{}, false
	}
	fp, err := filesdomain.ParsePath(rel)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return filesdomain.Path{}, false
	}
	return fp, true
}

func (d *deps) deleteFile(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	fp, ok := d.filePath(w, r, p)
	if !ok {
		return
	}
	q := r.URL.Query()
	force := q.Get("force") == "true" || q.Get("force") == "1"
	impactToken := strings.TrimSpace(q.Get("impact_token"))
	err := d.space.DeleteEntryWithImpact(r.Context(), p.Owner, fp, "", force, impactToken, nil)
	var conflict *filesdomain.DeleteConflictError
	switch {
	case errors.As(err, &conflict):
		writeDeleteConflict(w, conflict)
		return
	case errors.Is(err, filesdomain.ErrNotFound):
		fail(w, http.StatusNotFound, "file not found")
		return
	case err != nil:
		fail(w, http.StatusInternalServerError, "failed to delete from storage: "+err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d *deps) downloadURL(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	fp, ok := d.filePath(w, r, p)
	if !ok {
		return
	}
	s, _, err := d.space.URL(r.Context(), p.Owner, fp)
	switch {
	case errors.Is(err, filesdomain.ErrNotFound):
		fail(w, http.StatusNotFound, "file not found")
		return
	case err != nil:
		fail(w, http.StatusInternalServerError, "failed to generate download URL: "+err.Error())
		return
	}
	kit.JSON(w, http.StatusOK, map[string]any{"url": s.URL, "expires_in": int(s.ExpiresAt.Sub(d.clock.Now()) / time.Second)})
}

// sniffBytes is how much of a file the preview type is judged from.
const sniffBytes = 512

// fileContent serves a file to preview or download (download=1): its type
// sniffed from the first bytes, one byte range, nosniff. The entry is read
// to sniff and again to stream; a file replaced in between is 409.
func (d *deps) fileContent(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	rel, err := decodeKey(p.Owner, r.PathValue("id"))
	switch {
	case errors.Is(err, errBadID):
		apiError(w, http.StatusBadRequest, "invalid_path", err.Error())
		return
	case err != nil:
		apiError(w, http.StatusForbidden, "forbidden", "access denied")
		return
	}
	fp, err := filesdomain.ParsePath(rel)
	if err != nil {
		apiError(w, http.StatusUnsupportedMediaType, "unsupported_file_node", "folders cannot be previewed")
		return
	}
	v, err := d.space.Stat(r.Context(), p.Owner, fp)
	if err != nil {
		d.readError(w, err)
		return
	}
	sample, err := d.sample(r, p.Owner, fp, v)
	if err != nil {
		d.readError(w, err)
		return
	}
	pv := envdomain.SniffStoredPreview(fp.Base(), v.MediaType, sample)
	download := r.URL.Query().Get("download") == "1"
	if !pv.Previewable && !download {
		apiError(w, http.StatusUnsupportedMediaType, "unsupported_preview_type", "file type cannot be previewed")
		return
	}
	contentType := pv.ContentType
	if pv.Kind == envdomain.PreviewUnsupported {
		contentType = "application/octet-stream"
	}
	rg, err := kit.ParseRange(r.Header.Get("Range"), v.Size)
	if err != nil {
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", v.Size))
		apiError(w, http.StatusRequestedRangeNotSatisfiable, "range_not_satisfiable", "invalid or unsupported byte range")
		return
	}
	disposition := "inline"
	if download {
		disposition = "attachment"
	}
	h := w.Header()
	if rg.Length == 0 {
		setContentHeaders(h, contentType, disposition, fp.Base(), 0)
		w.WriteHeader(rg.Status)
		return
	}
	again, body, err := d.space.Read(r.Context(), p.Owner, fp, rg.Offset, rg.Length)
	if err != nil {
		d.readError(w, err)
		return
	}
	defer body.Close()
	if again.Token != v.Token {
		d.readError(w, errChanged)
		return
	}
	if rg.Status == http.StatusPartialContent {
		h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", rg.Offset, rg.Offset+rg.Length-1, v.Size))
	}
	setContentHeaders(h, contentType, disposition, fp.Base(), rg.Length)
	w.WriteHeader(rg.Status)
	if _, err := io.CopyN(w, body, rg.Length); err != nil {
		d.log.Warn("compat/cloudspace: content cut short", "err", err)
	}
}

// sample is the first bytes of the entry v, read from the object v names.
func (d *deps) sample(r *http.Request, owner kernel.OwnerID, fp filesdomain.Path, v filesdomain.EntryView) ([]byte, error) {
	if v.Size == 0 {
		return nil, nil
	}
	got, rc, err := d.space.Read(r.Context(), owner, fp, 0, min(v.Size, sniffBytes))
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	if got.Token != v.Token {
		return nil, errChanged
	}
	return io.ReadAll(rc)
}

var errChanged = errors.New("file changed while preparing preview; retry the request")

func setContentHeaders(h http.Header, contentType, disposition, name string, length int64) {
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.FormatInt(length, 10))
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
	h.Set("Accept-Ranges", "bytes")
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
}

// readError is the old writeCloudReadError.
func (d *deps) readError(w http.ResponseWriter, err error) {
	if errors.Is(err, errChanged) {
		apiError(w, http.StatusConflict, "file_changed", errChanged.Error())
		return
	}
	if errors.Is(err, filesdomain.ErrNotFound) {
		apiError(w, http.StatusNotFound, "file_not_found", "file not found")
		return
	}
	apiError(w, http.StatusInternalServerError, "storage_error", err.Error())
}

// folderOut is a folder made or found at rel.
func folderOut(owner kernel.OwnerID, rel string) fileOut {
	return fileOut{ID: encodeID(keyOf(owner, rel+"/")), Name: path.Base(rel), Path: rel + "/", IsDir: true,
		PreviewKind: envdomain.PreviewUnsupported}
}
