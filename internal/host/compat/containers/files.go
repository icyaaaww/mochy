package containers

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"

	envdomain "github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/host/compat/kit"
)

// The old listing limits: a page, and the children one listing reads.
const (
	defaultFileLimit = 100
	maxFileLimit     = 200
	maxDirectoryScan = 10000
)

// sniffBytes is how much of a file the preview type is judged from.
const sniffBytes = 512

type fileEntry struct {
	Name        string                `json:"name"`
	Path        string                `json:"path"`
	IsDir       bool                  `json:"is_dir"`
	Size        int64                 `json:"size"`
	ModifiedAt  string                `json:"modified_at"`
	ContentType string                `json:"content_type"`
	PreviewKind envdomain.PreviewKind `json:"preview_kind"`
	Previewable bool                  `json:"previewable"`
}

type fileList struct {
	CurrentPath string      `json:"current_path"`
	ParentPath  string      `json:"parent_path"`
	Entries     []fileEntry `json:"entries"`
	NextCursor  string      `json:"next_cursor"`
	Truncated   bool        `json:"truncated"`
}

func (d *deps) listFiles(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	requested := q.Get("path")
	if requested == "" {
		requested = "/"
	}
	limit := defaultFileLimit
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 {
		limit = min(n, maxFileLimit)
	}
	offset, err := decodeCursor(q.Get("cursor"))
	if err != nil {
		apiError(w, http.StatusBadRequest, "invalid_path", "invalid directory cursor")
		return
	}
	b, err := d.envs.Browser(r.Context(), p, r.PathValue("id"))
	if err != nil {
		d.fileError(w, err)
		return
	}
	entries, truncated, err := b.ListFiles(r.Context(), requested, maxDirectoryScan)
	if err != nil {
		d.fileError(w, err)
		return
	}
	slices.SortFunc(entries, func(a, b execenv.BrowseEntry) int {
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	offset = min(offset, len(entries))
	end := min(offset+limit, len(entries))
	page := make([]fileEntry, 0, end-offset)
	for _, e := range entries[offset:end] {
		pv := envdomain.Preview{Kind: envdomain.PreviewUnsupported, ContentType: "application/octet-stream"}
		if e.IsRegular {
			pv = envdomain.PreviewFromName(e.Name)
		}
		page = append(page, fileEntry{Name: e.Name, Path: e.Path, IsDir: e.IsDir, Size: e.Size, ModifiedAt: rfc3339(e.ModTime),
			ContentType: pv.ContentType, PreviewKind: pv.Kind, Previewable: pv.Previewable})
	}
	next := ""
	if end < len(entries) {
		next = base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(end)))
	}
	clean := path.Clean(requested)
	parent := ""
	if clean != "/" {
		parent = path.Dir(clean)
	}
	kit.JSON(w, http.StatusOK, fileList{CurrentPath: clean, ParentPath: parent, Entries: page, NextCursor: next, Truncated: truncated})
}

func decodeCursor(c string) (int, error) {
	if c == "" {
		return 0, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(string(b))
	if err != nil || n < 0 {
		return 0, errors.New("invalid cursor")
	}
	return n, nil
}

// fileContent serves a file for preview or download: its type sniffed from
// the first bytes, one byte range, nosniff. The file is opened twice, to
// sniff and to stream, and refused if it changed in between.
func (d *deps) fileContent(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	requested := r.URL.Query().Get("path")
	b, err := d.envs.Browser(r.Context(), p, r.PathValue("id"))
	if err != nil {
		d.fileError(w, err)
		return
	}
	first, err := b.OpenFile(r.Context(), requested)
	if err != nil {
		d.fileError(w, err)
		return
	}
	sample, readErr := io.ReadAll(io.LimitReader(first, sniffBytes))
	if closeErr := first.Close(); readErr != nil || closeErr != nil {
		apiError(w, http.StatusInternalServerError, "file_read_failed", "failed to inspect file content")
		return
	}
	pv := envdomain.SniffPreview(first.Entry.Name, sample)
	download := r.URL.Query().Get("download") == "1"
	if !pv.Previewable && !download {
		apiError(w, http.StatusUnsupportedMediaType, "unsupported_preview_type", "file type cannot be previewed")
		return
	}
	size := first.Entry.Size
	rg, err := kit.ParseRange(r.Header.Get("Range"), size)
	if err != nil {
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
		apiError(w, http.StatusRequestedRangeNotSatisfiable, "range_not_satisfiable", "invalid or unsupported byte range")
		return
	}
	if !download {
		media := pv.Kind == envdomain.PreviewImage || pv.Kind == envdomain.PreviewPDF
		if media && size > envdomain.MaxMediaPreviewBytes {
			apiError(w, http.StatusRequestEntityTooLarge, "preview_too_large", "media preview exceeds 50 MiB")
			return
		}
		if !media && rg.Length > envdomain.MaxTextPreviewBytes {
			apiError(w, http.StatusRequestEntityTooLarge, "preview_too_large", "text preview range exceeds 2 MiB")
			return
		}
	}
	f, err := b.OpenFile(r.Context(), requested)
	if err != nil {
		d.fileError(w, err)
		return
	}
	defer f.Close()
	if f.Entry.Size != size || !f.Entry.ModTime.Equal(first.Entry.ModTime) {
		apiError(w, http.StatusConflict, "file_changed", "file changed while preparing preview; retry the request")
		return
	}
	if rg.Offset > 0 {
		if _, err := io.CopyN(io.Discard, f, rg.Offset); err != nil {
			apiError(w, http.StatusInternalServerError, "file_read_failed", "file changed while reading")
			return
		}
	}
	contentType := pv.ContentType
	if pv.Kind == envdomain.PreviewUnsupported {
		contentType = "application/octet-stream"
	}
	disposition := "inline"
	if download {
		disposition = "attachment"
	}
	h := w.Header()
	if rg.Status == http.StatusPartialContent {
		h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", rg.Offset, rg.Offset+rg.Length-1, size))
	}
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.FormatInt(rg.Length, 10))
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": f.Entry.Name}))
	h.Set("Accept-Ranges", "bytes")
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(rg.Status)
	if _, err := io.CopyN(w, f, rg.Length); err != nil {
		d.log.Warn("compat: file content cut short", "err", err)
	}
}
