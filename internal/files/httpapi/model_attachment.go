package httpapi

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/mochyai/mochy/internal/files/domain"
)

func (d *deps) modelAttachment(w http.ResponseWriter, r *http.Request) {
	grant := r.URL.Query().Get("token")
	m, rg, body, err := d.keys.OpenModelAttachment(r.Context(), grant, r.Header.Get("Range"), r.Method == http.MethodHead)
	h := w.Header()
	if errors.Is(err, domain.ErrRange) {
		h.Set("Accept-Ranges", "bytes")
		h.Set("Content-Range", fmt.Sprintf("bytes */%d", m.Size))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	if err != nil {
		// Never echo or log the bearer token from query parameters.
		d.readError(w, r, err)
		return
	}
	if !m.Hash.IsZero() {
		etag := `"` + m.Hash.String() + `"`
		h.Set("ETag", etag)
		if match := strings.TrimSpace(r.Header.Get("If-None-Match")); match != "" && match == etag {
			if body != nil {
				_ = body.Close() // response is 304 Not Modified; body is not streamed
			}
			h.Set("Cache-Control", "private, no-store")
			h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Referrer-Policy", "no-referrer")
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	if rg.Status == http.StatusPartialContent {
		h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", rg.Offset, rg.Offset+rg.Length-1, m.Size))
	}
	setContentHeaders(h, modelContentType(m.MediaType), "attachment", m.Name, rg.Length)
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(rg.Status)
	if body != nil {
		defer body.Close()
		if _, err := io.CopyN(w, body, rg.Length); err != nil {
			d.log.WarnContext(r.Context(), "files/httpapi: signed read cut short", "path", r.URL.Path, "err", err)
		}
	}
}

// Uploaders control the declared type. Keep active documents and scripts
// from being interpreted as same-origin content, even as subresources.
func modelContentType(raw string) string {
	mt, _, err := mime.ParseMediaType(raw)
	if err == nil {
		if _, image := domain.ImageMediaType(mt); image || mt == "application/pdf" || mt == "text/plain" ||
			strings.HasPrefix(mt, "audio/") || strings.HasPrefix(mt, "video/") {
			return mt
		}
	}
	return "application/octet-stream"
}
